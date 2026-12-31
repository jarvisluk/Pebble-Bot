package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/pairing"
)

func requireVaultOwnerPrincipal(w http.ResponseWriter, r *http.Request) bool {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.Kind == principalExternalAgent {
		writeForbidden(w, "vault_forbidden", "vault management and plaintext reveal are restricted to owners (bot/external agent tokens are not permitted)")
		return false
	}
	return true
}
var (
	mirroredVaultTokenPaths sync.Map
	syncVaultPostBufPool    = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 8192)) },
	}
)

func (s *HTTPServer) ensureVault() (*vault.Service, error) {
	if s == nil || s.hub == nil {
		return nil, errors.New("hub unavailable")
	}
	return s.hub.EnsureVault()
}

func (s *HTTPServer) ensureVaultWithMirror() (*vault.Service, error) {
	svc, err := s.ensureVault()
	if err != nil {
		return nil, err
	}
	if tokPath := svc.ExternalAgentTokenPath(); tokPath != "" {
		if _, loaded := mirroredVaultTokenPaths.LoadOrStore(tokPath, struct{}{}); !loaded {
			hub.MirrorExternalAgentTokenToHome(tokPath)
		}
	}
	return svc, nil
}
func (s *HTTPServer) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	st, err := svc.Status()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleVaultConfig(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{ForwardOwnerPIN: true}) {
		return
	}
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var body struct {
		ExternalAgentEnabled *bool `json:"externalAgentEnabled,omitempty"`
		SSHAgentSockEnabled  *bool `json:"sshAgentSockEnabled,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	curStatus, statusErr := svc.Status()
	configChanged := statusErr != nil ||
		(body.ExternalAgentEnabled != nil && *body.ExternalAgentEnabled != curStatus.ExternalAgentEnabled) ||
		(body.SSHAgentSockEnabled != nil && *body.SSHAgentSockEnabled != curStatus.SSHAgentSockEnabled)
	if configChanged {
		if err := s.verifyOwnerAuth(r, pairing.OwnerAuthRequest{
			Action: ownerAuthActionVaultConfig,
			Reason: "Update Vault bridge security settings",
		}); err != nil {
			writeOwnerAuthError(w, err)
			return
		}
	}
	st, err := svc.SetConfig(body.ExternalAgentEnabled, body.SSHAgentSockEnabled)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	hub.MirrorExternalAgentTokenToHome(svc.ExternalAgentTokenPath())
	s.hub.BroadcastVaultUpdated()
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleVaultInstallAgent(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var body struct {
		HomeDir   string `json:"homeDir,omitempty"`
		PebbleBin string `json:"pebbleBin,omitempty"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	}
	res, err := svc.InstallExternalAgentIntegration(body.HomeDir, body.PebbleBin, "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hub.BroadcastVaultUpdated()
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVaultListItems(w http.ResponseWriter, r *http.Request) {
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalExternalAgent && !svc.IsExternalAgentEnabled() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": vault.ErrExternalDisabled.Error(), "code": "external_agent_disabled"})
		return
	}
	callerBot := ""
	if p.Kind == principalScoped {
		callerBot = p.BotID
	}
	kind := r.URL.Query().Get("kind")
	q := r.URL.Query().Get("q")
	items, err := svc.ListItems(kind, q, callerBot)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = []vault.ItemSummary{}
	}
	if len(items) > 0 {
		visible := make([]vault.ItemSummary, 0, len(items))
		for _, it := range items {
			if hub.IsAPNsVaultSummary(it) {
				continue
			}
			visible = append(visible, it)
		}
		items = visible
	}
	resp := map[string]any{"items": items}
	if p.Kind != principalScoped && p.Kind != principalExternalAgent {
		protectedIDs, refCounts := s.hub.VaultListDedupMetadata()
		delete(protectedIDs, hub.VaultAPNsCredentialsItemID)
		delete(refCounts, hub.VaultAPNsCredentialsItemID)
		resp["protectedItemIds"] = protectedIDs
		resp["boundRefCounts"] = refCounts
	}
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleVaultCreateItem(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var body struct {
		vault.UpsertInput
		CheckDuplicate bool   `json:"checkDuplicate,omitempty"`
		DedupMode      string `json:"dedupMode,omitempty"`
		DedupTargetID  string `json:"dedupTargetId,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	in := body.UpsertInput
	in.ID = ""
	dedupMode, modeErr := hub.NormalizeVaultConflictAction(body.DedupMode)
	if modeErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": modeErr.Error()})
		return
	}
	if body.CheckDuplicate && dedupMode == "" {
		checkRes, cErr := svc.CheckDuplicateBeforeWrite(in, false)
		if cErr != nil {
			writeVaultDedupError(w, cErr)
			return
		}
		if checkRes.HasDuplicate && len(checkRes.Candidates) > 0 {
			if checkRes.MatchStatus == vault.MatchStatusIdentical {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reused": true, "item": checkRes.Candidates[0].Existing})
				return
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":              "vault_duplicate_detected",
				"error":             "A matching credential already exists in Vault",
				"matchStatus":       checkRes.MatchStatus,
				"recommendedAction": checkRes.RecommendedAction,
				"candidates":        checkRes.Candidates,
			})
			return
		}
	}
	if dedupMode == "overwrite" || dedupMode == "merge_enrich" {
		item, aErr := s.hub.ApplyVaultPreWriteAction(in, dedupMode, body.DedupTargetID, "owner", "owner")
		if aErr != nil {
			writeVaultDedupError(w, aErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "dedupMode": dedupMode})
		return
	}
	item, err := svc.UpsertItem(in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.hub.BroadcastVaultUpdated()
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "item": item})
}
func (s *HTTPServer) handleVaultUpdateItem(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing vault item id"})
		return
	}
	if _, found, gErr := s.hub.Store().GetVaultRecord(id, false); gErr != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": vault.ErrItemNotFound.Error(), "code": "vault_item_not_found"})
		return
	}
	var in vault.UpsertInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	in.ID = id
	item, err := svc.UpsertItem(in)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.hub.BroadcastVaultUpdated()
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
}
func (s *HTTPServer) handleVaultDeleteItem(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing vault item id"})
		return
	}
	if err := svc.DeleteItem(id); err != nil {
		if errors.Is(err, vault.ErrItemNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_item_not_found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.hub.BroadcastVaultUpdated()
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleVaultRevealItem(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if p := authPrincipalFromRequest(r); p.IsChief {
		writeForbidden(w, "vault_forbidden", "vault plaintext reveal requires owner authentication")
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing vault item id"})
		return
	}
	if strings.EqualFold(id, hub.VaultAPNsCredentialsItemID) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": vault.ErrItemNotFound.Error(), "code": "vault_item_not_found"})
		return
	}
	rev, err := svc.RevealItem(id)
	if err != nil {
		if errors.Is(err, vault.ErrItemNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_item_not_found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rev)
}
func (s *HTTPServer) handleVaultCheckout(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var req hub.VaultCheckoutParams
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p := authPrincipalFromRequest(r)
	actorKind := "owner"
	switch p.Kind {
	case principalScoped:
		actorKind = "bot"
		if req.BotID = p.BotID; p.TaskID != "" && req.TaskID == "" {
			req.TaskID = p.TaskID
		}
		if strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			req.UseSSHAgent = false
			nodeID, ok := s.enforceComputerUseDeviceNodeID(p, req.NodeID)
			if !ok {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "computer_use worker cannot check out vault items for a different device"})
				return
			}
			req.NodeID = nodeID
		}
	case principalExternalAgent:
		actorKind = "external_agent"
		req.BotID = ""
	}
	res, err := s.hub.CheckoutVault(r.Context(), actorKind, req)
	if err != nil {
		if errors.Is(err, vault.ErrExternalDisabled) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "external_agent_disabled"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVaultPasskeyAssert(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		vault.PasskeyAssertRequest
		CallerProcess string `json:"callerProcess,omitempty"`
		CallerCwd     string `json:"callerCwd,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p := authPrincipalFromRequest(r)
	actorKind := "owner"
	botID := ""
	isOwner := true
	switch p.Kind {
	case principalScoped:
		actorKind = "bot"
		botID = p.BotID
		isOwner = false
	case principalExternalAgent:
		actorKind = "external_agent"
		isOwner = false
	}
	res, err := s.hub.AssertVaultPasskey(r.Context(), actorKind, botID, body.CallerProcess, body.CallerCwd, isOwner, body.PasskeyAssertRequest)
	if err != nil {
		switch {
		case errors.Is(err, vault.ErrExternalDisabled):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "external_agent_disabled"})
		case errors.Is(err, vault.ErrPermissionDenied), errors.Is(err, vault.ErrAutoApproveDenied):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "vault_forbidden"})
		case errors.Is(err, vault.ErrPasskeyNotFound), errors.Is(err, vault.ErrItemNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_passkey_not_found"})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVaultOTP(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		vault.OTPRequest
		CallerProcess string `json:"callerProcess,omitempty"`
		CallerCwd     string `json:"callerCwd,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p := authPrincipalFromRequest(r)
	actorKind := "owner"
	botID := ""
	isOwner := true
	switch p.Kind {
	case principalScoped:
		actorKind = "bot"
		botID = p.BotID
		isOwner = false
	case principalExternalAgent:
		actorKind = "external_agent"
		isOwner = false
	}
	res, err := s.hub.GetVaultOTP(r.Context(), actorKind, botID, body.CallerProcess, body.CallerCwd, isOwner, body.OTPRequest)
	if err != nil {
		switch {
		case errors.Is(err, vault.ErrExternalDisabled):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "external_agent_disabled"})
		case errors.Is(err, vault.ErrPermissionDenied), errors.Is(err, vault.ErrAutoApproveDenied):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "vault_forbidden"})
		case errors.Is(err, vault.ErrItemNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_item_not_found"})
		case errors.Is(err, vault.ErrOTPNotConfigured):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "vault_otp_not_configured"})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	if res.OTPType == vault.OTPTypeHOTP && body.AdvanceCounter {
		s.triggerAsyncVaultSync()
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVaultImport(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req vault.ImportRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	res, err := svc.Import(req)
	if err != nil {
		code := "vault_import_failed"
		if errors.Is(err, vault.ErrPassphraseNeeded) {
			code = "passphrase_required"
		} else if errors.Is(err, vault.ErrClusterKeyNeeded) {
			code = "cluster_key_mismatch"
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": code})
		return
	}
	if !req.DryRun && (res.Added > 0 || res.Updated > 0 || res.Enriched > 0) {
		s.hub.BroadcastVaultUpdated()
		s.triggerAsyncVaultSync()
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleVaultExport(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if err := s.verifyOwnerAuth(r, pairing.OwnerAuthRequest{
		Action: ownerAuthActionVaultExport,
		Reason: "Export vault credentials",
	}); err != nil {
		writeOwnerAuthError(w, err)
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req vault.ExportRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	res, err := svc.Export(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) isPeerAlwaysOnPrimaryForVault(peerID, hostHint string) bool {
	if s == nil || s.hub == nil {
		return false
	}
	for _, candidate := range []string{strings.TrimSpace(hostHint), strings.TrimSpace(peerID)} {
		if candidate == "" {
			continue
		}
		if s.hub.IsPeerAlwaysOnPrimary(candidate) {
			return true
		}
		// Resolve mesh PeerID -> configured host ID.
		for _, p := range s.configuredPeerHosts() {
			if strings.EqualFold(strings.TrimSpace(p.ID), candidate) {
				if s.hub.IsPeerAlwaysOnPrimary(p.ID) {
					return true
				}
			}
		}
	}
	if pidStr := strings.TrimSpace(peerID); pidStr != "" {
		if pid, err := parsePeerIDForVaultSync(pidStr); err == nil {
			if peerCfg, ok := s.findConfiguredPeerByMeshID(pid); ok && strings.TrimSpace(peerCfg.ID) != "" {
				return s.hub.IsPeerAlwaysOnPrimary(peerCfg.ID)
			}
		}
	}
	return false
}

func (s *HTTPServer) handleSyncVaultGet(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVault()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	rawQ := r.URL.RawQuery
	after := queryParamFast(rawQ, "after")
	var recPub *vault.HybridKEMPublic
	if xB64, pqB64 := queryParamFast(rawQ, "x25519"), queryParamFast(rawQ, "mlkem1024"); xB64 != "" && pqB64 != "" {
		recPub = &vault.HybridKEMPublic{Suite: vault.PQCSuiteV1, X25519B64: xB64, MLKEM1024B64: pqB64}
	}
	var hasKeys []string
	if rawKeys := strings.TrimSpace(queryParamFast(rawQ, "hasKeys")); rawKeys != "" {
		hasKeys = strings.Split(rawKeys, ",")
	}
	var wantAuthors []string
	if rawWant := strings.TrimSpace(queryParamFast(rawQ, "wantAuthors")); rawWant != "" {
		wantAuthors = strings.Split(rawWant, ",")
	}
	reqPeerID := queryParamFast(rawQ, "peerId")
	reqHostID := queryParamFast(rawQ, "hostId")
	bundle, err := svc.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		AfterUpdatedAt:   after,
		RecipientPub:     recPub,
		RecipientPeerID:  reqPeerID,
		RecipientHasKeys: hasKeys,
		WantAuthorPeers:  wantAuthors,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	bundle = hub.FilterVaultSyncBundleForPeer(bundle, s.isPeerAlwaysOnPrimaryForVault(reqPeerID, reqHostID))
	writeJSON(w, http.StatusOK, bundle)
}
const (
	syncVaultGzipMinBytes = 2048
	syncVaultPeerTimeout  = 10 * time.Second
)

type syncVaultPostReply struct {
	OK           bool              `json:"ok"`
	ImportedKeys int               `json:"importedKeys"`
	MergedItems  int               `json:"mergedItems"`
	Bundle       *vault.SyncBundle `json:"bundle,omitempty"`
}

func peerHasAllVaultKeys(localKeys, remoteKeys []string) bool {
	if len(localKeys) == 0 {
		return true
	}
	if len(remoteKeys) == 0 {
		return false
	}
	if len(remoteKeys) <= 8 {
		for _, lk := range localKeys {
			found := false
			for _, rk := range remoteKeys {
				if rk == lk {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	have := make(map[string]struct{}, len(remoteKeys))
	for _, rk := range remoteKeys {
		have[rk] = struct{}{}
	}
	for _, lk := range localKeys {
		if _, ok := have[lk]; !ok {
			return false
		}
	}
	return true
}

func encodeVaultPostBody(raw []byte) ([]byte, bool) {
	if len(raw) < syncVaultGzipMinBytes {
		return raw, false
	}
	var compressed bytes.Buffer
	compressed.Grow(len(raw) / 2)
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(&compressed)
	_, wErr := gz.Write(raw)
	cErr := gz.Close()
	gz.Reset(io.Discard)
	gzipWriterPool.Put(gz)
	if wErr != nil || cErr != nil || compressed.Len() >= len(raw) {
		return raw, false
	}
	return compressed.Bytes(), true
}

func newVaultPostRequest(ctx context.Context, targetURL, tok string, raw []byte) (*http.Request, error) {
	bodyBytes, gzipped := encodeVaultPostBody(raw)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if gzipped {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req, nil
}

func drainAndCloseResponseBody(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

func decodeVaultJSONResponse(resp *http.Response, dst any) error {
	defer drainAndCloseResponseBody(resp)
	var src io.Reader = io.LimitReader(resp.Body, 16<<20)
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip") {
		var gz *gzip.Reader
		var err error
		if pooled := gzipReaderPool.Get(); pooled != nil {
			gz = pooled.(*gzip.Reader)
			if err = gz.Reset(src); err != nil {
				gzipReaderPool.Put(gz)
			}
		} else {
			gz, err = gzip.NewReader(src)
		}
		if err != nil {
			return err
		}
		defer func() {
			_ = gz.Close()
			gzipReaderPool.Put(gz)
		}()
		src = io.LimitReader(gz, 16<<20)
	}
	return json.NewDecoder(src).Decode(dst)
}

func (s *HTTPServer) handleSyncVaultPost(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVault()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	buf := syncVaultPostBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= 512<<10 {
			buf.Reset()
			syncVaultPostBufPool.Put(buf)
		}
	}()
	if r.ContentLength > 0 && r.ContentLength <= 16<<20 {
		buf.Grow(int(r.ContentLength))
	}
	clearDeadline := setBodyReadDeadline(w, syncVaultBodyTimeout)
	var bodyReader io.Reader = http.MaxBytesReader(w, r.Body, 16<<20)
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		var gz *gzip.Reader
		var gzErr error
		if pooled := gzipReaderPool.Get(); pooled != nil {
			gz = pooled.(*gzip.Reader)
			if gzErr = gz.Reset(bodyReader); gzErr != nil {
				gzipReaderPool.Put(gz)
			}
		} else {
			gz, gzErr = gzip.NewReader(bodyReader)
		}
		if gzErr != nil {
			clearDeadline()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid gzip request body"})
			return
		}
		defer func() {
			_ = gz.Close()
			gzipReaderPool.Put(gz)
		}()
		bodyReader = io.LimitReader(gz, 16<<20)
	}
	_, readErr := buf.ReadFrom(bodyReader)
	if readErr != nil {
		w.Header().Set("Connection", "close")
		if isReadTimeoutErr(readErr) {
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "vault sync body read timeout"})
			return
		}
		clearDeadline()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	clearDeadline()
	var incoming vault.SyncBundle
	if err := json.Unmarshal(buf.Bytes(), &incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	incoming = hub.FilterVaultSyncBundleForPeer(incoming, s.hub != nil && s.hub.IsLocalAlwaysOnPrimary())
	var (
		importedKeys int
		mergedItems  int
		applyRes     vault.ApplySyncResult
	)
	peerNeedsGrants := !peerHasAllVaultKeys(svc.Keyring().KeyIDs(), incoming.KeyIDs)
	if len(incoming.Records) > 0 || len(incoming.Grants) > 0 || len(incoming.AuthorCredentials) > 0 || peerNeedsGrants {
		applyRes, err = svc.ApplySyncBundleDetailed(incoming)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		importedKeys = applyRes.ImportedKeys
		mergedItems = applyRes.MergedItems + applyRes.ReplayedRecords
		if importedKeys > 0 || mergedItems > 0 || applyRes.ConflictsDetected > 0 {
			s.onVaultSyncApplied()
		}
	}
	var recPub *vault.HybridKEMPublic
	if peerNeedsGrants {
		recPub = &incoming.KEMPublic.KEMPublic
	}
	reply, err := svc.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		AfterUpdatedAt:   strings.TrimSpace(incoming.After),
		RecipientPub:     recPub,
		RecipientPeerID:  incoming.PeerID,
		RecipientHasKeys: incoming.KeyIDs,
		WantAuthorPeers:  incoming.WantAuthorPeers,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, syncVaultPostReply{OK: true, ImportedKeys: importedKeys, MergedItems: mergedItems})
		return
	}
	reply = hub.FilterVaultSyncBundleForPeer(reply, s.isPeerAlwaysOnPrimaryForVault(incoming.PeerID, incoming.HostID))
	writeJSON(w, http.StatusOK, syncVaultPostReply{OK: true, ImportedKeys: importedKeys, MergedItems: mergedItems, Bundle: &reply})
}
func vaultPeerCursorTag(base, peerID, hostID string) string {
	raw := strings.TrimSpace(peerID)
	if raw == "" {
		raw = strings.TrimSpace(hostID)
	}
	if raw == "" {
		raw = strings.TrimSpace(base)
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
func maxVaultRecordUpdatedAt(records []vault.StoredRecord, current string) string {
	best := strings.TrimSpace(current)
	for _, r := range records {
		if u := strings.TrimSpace(r.UpdatedAt); u != "" && u > best {
			best = u
		}
	}
	return best
}
func (s *HTTPServer) maybeGrantMissingVaultKeys(ctx context.Context, cli *http.Client, base, tok string, svc *vault.Service, remoteBundle vault.SyncBundle, afterCursor string) {
	if svc == nil || len(svc.Keyring().KeyIDs()) == 0 {
		return
	}
	if strings.TrimSpace(remoteBundle.KEMPublic.KEMPublic.X25519B64) == "" || strings.TrimSpace(remoteBundle.KEMPublic.KEMPublic.MLKEM1024B64) == "" {
		return
	}
	hasRemoteKey := make(map[string]bool, len(remoteBundle.KeyIDs))
	for _, k := range remoteBundle.KeyIDs {
		hasRemoteKey[k] = true
	}
	needGrant := false
	for _, k := range svc.Keyring().KeyIDs() {
		if !hasRemoteKey[k] {
			needGrant = true
			break
		}
	}
	if !needGrant {
		return
	}
	grantBundle, gErr := svc.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		AfterUpdatedAt:   afterCursor,
		RecipientPub:     &remoteBundle.KEMPublic.KEMPublic,
		RecipientPeerID:  remoteBundle.PeerID,
		RecipientHasKeys: remoteBundle.KeyIDs,
		WantAuthorPeers:  remoteBundle.WantAuthorPeers,
	})
	if gErr != nil || len(grantBundle.Grants) == 0 {
		return
	}
	grantBundle = hub.FilterVaultSyncBundleForPeer(grantBundle, s.isPeerAlwaysOnPrimaryForVault(remoteBundle.PeerID, remoteBundle.HostID))
	rawGrant, gmErr := json.Marshal(grantBundle)
	if gmErr != nil {
		return
	}
	gReq, grErr := newVaultPostRequest(ctx, base+"/api/sync/vault", tok, rawGrant)
	if grErr != nil {
		return
	}
	if gResp, gdErr := cli.Do(gReq); gdErr == nil {
		drainAndCloseResponseBody(gResp)
	}
}
func (s *HTTPServer) syncPeerVault(ctx context.Context, cli *http.Client, base, tok, direction string, peerHint ...string) bool {
	if s == nil || s.hub == nil || cli == nil {
		return false
	}
	vctx, cancel := context.WithTimeout(ctx, syncVaultPeerTimeout)
	defer cancel()
	svc, err := s.hub.EnsureVault()
	if err != nil {
		return false
	}
	store := s.hub.Store()
	hint := ""
	if len(peerHint) > 0 {
		hint = strings.TrimSpace(peerHint[0])
	}
	peerTag := vaultPeerCursorTag(base, hint, "")
	pullCursorKey := "sync_cursor:vault_pull:" + peerTag
	pushCursorKey := "sync_cursor:vault_push:" + peerTag
	pullAfter := ""
	pushAfter := ""
	if store != nil {
		pullAfter = strings.TrimSpace(store.GetMeta(pullCursorKey))
		pushAfter = strings.TrimSpace(store.GetMeta(pushCursorKey))
	}
	localKeyIDs := svc.Keyring().KeyIDs()
	localKeys := strings.Join(localKeyIDs, ",")
	localPeerID := ""
	if mn := s.hub.MeshNode(); mn != nil {
		localPeerID = mn.PeerID().String()
	}
	peerIsAlwaysOn := s.isPeerAlwaysOnPrimaryForVault("", hint)
	localIsAlwaysOn := s.hub.IsLocalAlwaysOnPrimary()
	missingAuthors, _ := svc.MissingAuthorPeers()
	if direction == "both" || direction == "" {
		if pushBundle, bErr := svc.BuildSyncBundleWithOptions(vault.SyncBundleOptions{AfterUpdatedAt: pushAfter}); bErr == nil {
			pushBundle = hub.FilterVaultSyncBundleForPeer(pushBundle, peerIsAlwaysOn)
			// Lightweight cursor-based GET fast path when nothing changed locally
			// and we have already completed initial pull pairing with this peer.
			if len(pushBundle.Records) == 0 && len(pushBundle.Grants) == 0 && len(missingAuthors) == 0 && pullAfter != "" {
				v := url.Values{}
				v.Set("after", pullAfter)
				if localKeys != "" {
					v.Set("hasKeys", localKeys)
				}
				if localPeerID != "" {
					v.Set("peerId", localPeerID)
				}
				if selfID := strings.TrimSpace(s.selfHostID()); selfID != "" {
					v.Set("hostId", selfID)
				}
				if gReq, grErr := http.NewRequestWithContext(vctx, http.MethodGet, base+"/api/sync/vault?"+v.Encode(), nil); grErr == nil {
					if tok != "" {
						gReq.Header.Set("Authorization", "Bearer "+tok)
					}
					if gResp, gdErr := cli.Do(gReq); gdErr == nil {
						var remoteBundle vault.SyncBundle
						decErr := decodeVaultJSONResponse(gResp, &remoteBundle)
						if gResp.StatusCode == http.StatusOK && decErr == nil {
							// If peer advertises a vault key we do not yet possess,
							// fall through to POST with our KEMPublic so the peer can grant it.
							if peerHasAllVaultKeys(remoteBundle.KeyIDs, localKeyIDs) {
								remoteBundle = hub.FilterVaultSyncBundleForPeer(remoteBundle, localIsAlwaysOn)
								if len(remoteBundle.Records) > 0 || len(remoteBundle.Grants) > 0 || len(remoteBundle.AuthorCredentials) > 0 {
									if res, aErr := svc.ApplySyncBundleDetailed(remoteBundle); aErr == nil {
										if res.ImportedKeys > 0 || res.MergedItems > 0 || res.ReplayedRecords > 0 || res.ConflictsDetected > 0 {
											s.onVaultSyncApplied()
										}
										if store != nil {
											if nextPull := maxVaultRecordUpdatedAt(remoteBundle.Records, pullAfter); nextPull > pullAfter {
												_ = store.SetMeta(pullCursorKey, nextPull)
											}
										}
									}
								}
								s.maybeGrantMissingVaultKeys(vctx, cli, base, tok, svc, remoteBundle, pushAfter)
								return true
							}
						}
					}
				}
			}
			pushBundle.After = pullAfter
			pushBundle.WantAuthorPeers = missingAuthors
			if rawPush, mErr := json.Marshal(pushBundle); mErr == nil {
				if pReq, prErr := newVaultPostRequest(vctx, base+"/api/sync/vault", tok, rawPush); prErr == nil {
					if pResp, pdErr := cli.Do(pReq); pdErr == nil {
						var postReply struct {
							Bundle *vault.SyncBundle `json:"bundle"`
						}
						decErr := decodeVaultJSONResponse(pResp, &postReply)
						if pResp.StatusCode == http.StatusOK && decErr == nil {
							metaUpdates := make(map[string]string, 2)
							nextPush := maxVaultRecordUpdatedAt(pushBundle.Records, pushAfter)
							if nextPush > pushAfter {
								metaUpdates[pushCursorKey] = nextPush
							}
							if postReply.Bundle != nil {
								remoteBundle := hub.FilterVaultSyncBundleForPeer(*postReply.Bundle, localIsAlwaysOn)
								applyOK := true
								if len(remoteBundle.Records) > 0 || len(remoteBundle.Grants) > 0 || len(remoteBundle.AuthorCredentials) > 0 {
									if res, aErr := svc.ApplySyncBundleDetailed(remoteBundle); aErr == nil {
										if res.ImportedKeys > 0 || res.MergedItems > 0 || res.ReplayedRecords > 0 || res.ConflictsDetected > 0 {
											s.onVaultSyncApplied()
										}
										if nextPull := maxVaultRecordUpdatedAt(remoteBundle.Records, pullAfter); nextPull > pullAfter {
											metaUpdates[pullCursorKey] = nextPull
										}
									} else {
										applyOK = false
									}
								}
								if applyOK {
									s.maybeGrantMissingVaultKeys(vctx, cli, base, tok, svc, remoteBundle, nextPush)
								}
							}
							if store != nil && len(metaUpdates) > 0 {
								_ = store.SetMetaBatch(metaUpdates)
							}
							return true
						}
					}
				}
			}
		}
	}
	okAny := false
	if direction == "pull" {
		localPub := svc.Keyring().KEMPublic()
		v := url.Values{}
		v.Set("x25519", localPub.X25519B64)
		v.Set("mlkem1024", localPub.MLKEM1024B64)
		if localKeys != "" {
			v.Set("hasKeys", localKeys)
		}
		if localPeerID != "" {
			v.Set("peerId", localPeerID)
		}
		if selfID := strings.TrimSpace(s.selfHostID()); selfID != "" {
			v.Set("hostId", selfID)
		}
		if len(missingAuthors) > 0 {
			v.Set("wantAuthors", strings.Join(missingAuthors, ","))
		}
		if pullAfter != "" {
			v.Set("after", pullAfter)
		}
		if req, rErr := http.NewRequestWithContext(vctx, http.MethodGet, base+"/api/sync/vault?"+v.Encode(), nil); rErr == nil {
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			if resp, dErr := cli.Do(req); dErr == nil {
				var remoteBundle vault.SyncBundle
				decErr := decodeVaultJSONResponse(resp, &remoteBundle)
				if resp.StatusCode == http.StatusOK && decErr == nil {
					remoteBundle = hub.FilterVaultSyncBundleForPeer(remoteBundle, localIsAlwaysOn)
					if len(remoteBundle.Records) == 0 && len(remoteBundle.Grants) == 0 && len(remoteBundle.AuthorCredentials) == 0 {
						return true
					}
					if res, aErr := svc.ApplySyncBundleDetailed(remoteBundle); aErr == nil {
						if okAny = true; res.ImportedKeys > 0 || res.MergedItems > 0 || res.ReplayedRecords > 0 || res.ConflictsDetected > 0 {
							s.onVaultSyncApplied()
						}
						if store != nil {
							if nextPull := maxVaultRecordUpdatedAt(remoteBundle.Records, pullAfter); nextPull > pullAfter {
								_ = store.SetMeta(pullCursorKey, nextPull)
							}
						}
						return okAny
					}
				}
			}
		}
	}
	if direction == "push" {
		if pushBundle, bErr := svc.BuildSyncBundleWithOptions(vault.SyncBundleOptions{AfterUpdatedAt: pushAfter}); bErr == nil {
			pushBundle = hub.FilterVaultSyncBundleForPeer(pushBundle, peerIsAlwaysOn)
			if len(pushBundle.Records) == 0 && len(pushBundle.Grants) == 0 && len(missingAuthors) == 0 && pushAfter != "" {
				return true
			}
			pushBundle.After = pullAfter
			pushBundle.WantAuthorPeers = missingAuthors
			if rawPush, mErr := json.Marshal(pushBundle); mErr == nil {
				if pReq, prErr := newVaultPostRequest(vctx, base+"/api/sync/vault", tok, rawPush); prErr == nil {
					if pResp, pdErr := cli.Do(pReq); pdErr == nil {
						var postReply struct {
							Bundle *vault.SyncBundle `json:"bundle"`
						}
						_ = decodeVaultJSONResponse(pResp, &postReply)
						if pResp.StatusCode == http.StatusOK {
							okAny = true
							metaUpdates := make(map[string]string, 2)
							nextPush := maxVaultRecordUpdatedAt(pushBundle.Records, pushAfter)
							if nextPush > pushAfter {
								metaUpdates[pushCursorKey] = nextPush
							}
							if postReply.Bundle != nil {
								remoteBundle := hub.FilterVaultSyncBundleForPeer(*postReply.Bundle, localIsAlwaysOn)
								if len(remoteBundle.Records) > 0 || len(remoteBundle.Grants) > 0 || len(remoteBundle.AuthorCredentials) > 0 {
									if res, aErr := svc.ApplySyncBundleDetailed(remoteBundle); aErr == nil && (res.ImportedKeys > 0 || res.MergedItems > 0 || res.ReplayedRecords > 0 || res.ConflictsDetected > 0) {
										s.onVaultSyncApplied()
									}
									if nextPull := maxVaultRecordUpdatedAt(remoteBundle.Records, pullAfter); nextPull > pullAfter {
										metaUpdates[pullCursorKey] = nextPull
									}
								}
								s.maybeGrantMissingVaultKeys(vctx, cli, base, tok, svc, remoteBundle, nextPush)
							}
							if store != nil && len(metaUpdates) > 0 {
								_ = store.SetMetaBatch(metaUpdates)
							}
						}
					}
				}
			}
		}
	}
	return okAny
}
func (s *HTTPServer) onVaultSyncApplied() {
	if s == nil || s.hub == nil {
		return
	}
	s.hub.ReloadAPNsSenderFromVault()
	s.hub.BroadcastVaultUpdated()
	s.hub.RefreshMemoryEngineAfterVaultSync()
}

func (s *HTTPServer) triggerAsyncVaultSync() {
	if s == nil {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	baseCtx := s.serverBaseContext()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, peer := range peers {
			wg.Add(1)
			go func(p config.SyncPeerConfig) {
				defer wg.Done()
				if ctx.Err() != nil {
					return
				}
				cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, p, 10*time.Second)
				if err != nil {
					log.Printf("[vault-sync] dial failed peer=%s: %v", p.ID, err)
					return
				}
				defer cleanup()
				if !s.syncPeerVault(ctx, cli, base, tok, "both", p.ID) {
					log.Printf("[vault-sync] sync returned unsuccessful peer=%s", p.ID)
				}
			}(peer)
		}
		wg.Wait()
	}()
}

func (s *HTTPServer) handleBotVaultSaveProposal(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if botID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing bot id"})
		return
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalExternalAgent {
		writeForbidden(w, "vault_forbidden", "external agent tokens cannot propose vault saves")
		return
	}
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot propose vault saves for another bot"})
		return
	}
	var req hub.VaultSaveProposalRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p.Kind == principalScoped && strings.TrimSpace(p.TaskID) != "" {
		req.TaskID = strings.TrimSpace(p.TaskID)
	}
	res, err := s.hub.ProposeVaultSave(r.Context(), botID, req)
	if err != nil {
		switch {
		case errors.Is(err, hub.ErrBotNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		case errors.Is(err, vault.ErrItemNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_item_not_found"})
		case errors.Is(err, hub.ErrVaultSystemManagedProtected):
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "vault_system_managed_protected"})
		case errors.Is(err, hub.ErrVaultProposalInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "vault_proposal_invalid"})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
