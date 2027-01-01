package hub

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/secretstore"
	"bot-hub/internal/vault"
	"cmp"
	"context"
	"crypto/mldsa"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const ExternalAgentVirtualBotID = "_external"

func (h *Hub) EnsureVault() (*vault.Service, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("hub state store unavailable")
	}
	if !h.ownsStateDir {
		return nil, ErrHubInstanceLocked
	}
	h.vaultMu.Lock()
	defer h.vaultMu.Unlock()
	if h.vaultSvc != nil {
		return h.vaultSvc, nil
	}
	stDir := h.stateDir()
	var vaultDir, sshSockPath string
	if strings.TrimSpace(stDir) != "" {
		vaultDir = filepath.Join(stDir, "vault")
		if !isTempVaultPath(stDir) {
			if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
				sshSockPath = filepath.Join(home, ".pebble", "vault-ssh.sock")
			}
		}
	}
	svc, err := vault.NewService(vault.ServiceOptions{
		StateDir:           vaultDir,
		Store:              h.store,
		SSHSocketPath:      sshSockPath,
		RequireRuntimeLock: vaultDir != "",
		IdentityProvider: func() *mesh.Identity {
			h.meshMu.Lock()
			defer h.meshMu.Unlock()
			return h.meshIdentity
		},
		PeerPQKeyProvider: func(peer mesh.PeerID) *mldsa.PublicKey {
			mn := h.MeshNode()
			if mn == nil {
				return nil
			}
			pub, ok := mn.PeerPQPublicKey(peer)
			if !ok {
				return nil
			}
			return pub
		},
		HostIDProvider: h.HostID,
	})
	if err != nil {
		return nil, err
	}
	h.vaultSvc = svc
	return svc, nil
}
func (h *Hub) closeVault() {
	if h == nil {
		return
	}
	h.vaultMu.Lock()
	svc := h.vaultSvc
	h.vaultSvc = nil
	socks := h.vaultSSHSocks
	h.vaultSSHSocks = nil
	h.vaultMu.Unlock()
	for _, srv := range socks {
		if srv != nil {
			srv.Close()
		}
	}
	if svc != nil {
		svc.Close()
	}
}
func (h *Hub) revokeVaultSSHSocket(secretID string) int {
	if h == nil || secretID == "" {
		return 0
	}
	h.vaultMu.Lock()
	srv := h.vaultSSHSocks[secretID]
	if srv != nil {
		delete(h.vaultSSHSocks, secretID)
	}
	h.vaultMu.Unlock()
	if srv != nil {
		srv.Close()
		return 1
	}
	return 0
}
func (h *Hub) BroadcastVaultUpdated() {
	if h == nil {
		return
	}
	h.broadcast(Event{Type: "vault_updated", Payload: map[string]any{"updatedAt": time.Now().UTC().Format(time.RFC3339Nano)}})
	h.SyncSystemAlerts()
}
func (h *Hub) wasVaultItemRecentlyServed(botID, taskID, itemID string) bool {
	key := botID + "|" + taskID + "|" + itemID
	h.vaultMu.Lock()
	defer h.vaultMu.Unlock()
	if h.vaultAutoCache == nil {
		return false
	}
	ts, ok := h.vaultAutoCache[key]
	if !ok {
		return false
	}
	if time.Since(ts) > 90*time.Second {
		delete(h.vaultAutoCache, key)
		return false
	}
	return true
}
func (h *Hub) markVaultItemServed(botID, taskID, itemID string) {
	key, now := botID+"|"+taskID+"|"+itemID, time.Now()
	h.vaultMu.Lock()
	if h.vaultAutoCache == nil {
		h.vaultAutoCache = make(map[string]time.Time)
	}
	for k, ts := range h.vaultAutoCache {
		if now.Sub(ts) > 5*time.Minute {
			delete(h.vaultAutoCache, k)
		}
	}
	h.vaultAutoCache[key] = now
	h.vaultMu.Unlock()
}

type VaultCheckoutParams struct {
	ItemID        string `json:"itemId,omitempty"`
	Query         string `json:"query,omitempty"`
	Kind          string `json:"kind,omitempty"`
	URL           string `json:"url,omitempty"`
	NodeID        string `json:"nodeId,omitempty"`
	BotID         string `json:"botId,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	CallerProcess string `json:"callerProcess,omitempty"`
	CallerCwd     string `json:"callerCwd,omitempty"`
	TTLSec        int    `json:"ttlSec,omitempty"`
	TimeoutSec    int    `json:"timeoutSec,omitempty"`
	UseSSHAgent   bool   `json:"useSshAgent,omitempty"`
	ForcePrompt   bool   `json:"forcePrompt,omitempty"`
	Async         bool   `json:"async,omitempty"`
}
type VaultCheckoutOTP struct {
	OTPType      string `json:"otpType,omitempty"`
	Code         string `json:"code"`
	NextCode     string `json:"nextCode,omitempty"`
	RemainingSec int    `json:"remainingSec,omitempty"`
	Period       int    `json:"period,omitempty"`
	Counter      uint64 `json:"counter,omitempty"`
}

type VaultCheckoutResult struct {
	Status             string                 `json:"status"`
	Async              bool                   `json:"async,omitempty"`
	SecretID           string                 `json:"secretId,omitempty"`
	VaultItemID        string                 `json:"vaultItemId,omitempty"`
	Vault              *SecretVaultOutcome    `json:"vault,omitempty"`
	Title              string                 `json:"title,omitempty"`
	Kind               string                 `json:"kind,omitempty"`
	Subkind            string                 `json:"subkind,omitempty"`
	NodeID             string                 `json:"nodeId,omitempty"`
	File               string                 `json:"file,omitempty"`
	Files              map[string]string      `json:"files,omitempty"`
	SSHAuthSock        string                 `json:"sshAuthSock,omitempty"`
	SSHUser            string                 `json:"sshUser,omitempty"`
	SSHHost            string                 `json:"sshHost,omitempty"`
	SSHPort            int                    `json:"sshPort,omitempty"`
	SSHFingerprint     string                 `json:"sshFingerprint,omitempty"`
	OTP                *VaultCheckoutOTP      `json:"otp,omitempty"`
	Passkeys           []vault.PasskeySummary `json:"passkeys,omitempty"`
	RecoveryCodesCount int                    `json:"recoveryCodesCount,omitempty"`
	ExpiresAt          string                 `json:"expiresAt,omitempty"`
	Note               string                 `json:"note,omitempty"`
}

func (h *Hub) CheckoutVault(ctx context.Context, actorKind string, params VaultCheckoutParams) (VaultCheckoutResult, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return VaultCheckoutResult{}, err
	}
	if actorKind == "external_agent" && !svc.IsExternalAgentEnabled() {
		return VaultCheckoutResult{}, vault.ErrExternalDisabled
	}
	targetQuery := strings.TrimSpace(params.ItemID)
	if targetQuery == "" {
		targetQuery = strings.TrimSpace(params.URL)
	}
	if targetQuery == "" {
		targetQuery = strings.TrimSpace(params.Query)
	}
	nodeID, nodeName, err := h.resolveSecretNodeTarget(params.NodeID, params.TaskID)
	if err != nil {
		return VaultCheckoutResult{}, err
	}
	cands, err := svc.LoadItemForExecution(targetQuery, strings.TrimSpace(params.Kind), nodeID, params.BotID)
	if err != nil {
		return VaultCheckoutResult{}, err
	}
	if len(cands) > 0 {
		filteredCands := cands[:0]
		for _, c := range cands {
			if IsAPNsVaultRecord(c) {
				continue
			}
			filteredCands = append(filteredCands, c)
		}
		cands = filteredCands
		if len(cands) == 0 {
			return VaultCheckoutResult{}, vault.ErrItemNotFound
		}
	}
	actorLabel := strings.TrimSpace(params.BotID)
	if actorKind == "external_agent" {
		proc := strings.TrimSpace(params.CallerProcess)
		if proc == "" {
			proc = "external-agent"
		}
		if cwd := strings.TrimSpace(params.CallerCwd); cwd != "" {
			actorLabel = proc + " (" + filepath.Base(cwd) + ")"
		} else {
			actorLabel = proc
		}
	} else if actorLabel == "" {
		actorLabel = "owner"
	}
	if len(cands) > 1 && strings.TrimSpace(params.Kind) == "" {
		var logins []vault.StoredRecord
		allLoginOrPasskey := true
		for _, c := range cands {
			if c.Kind == vault.KindWebsiteLogin {
				logins = append(logins, c)
			} else if c.Kind != vault.KindPasskey {
				allLoginOrPasskey = false
			}
		}
		if allLoginOrPasskey && len(logins) == 1 {
			cands = logins
		}
	}
	if len(cands) == 1 && cands[0].AutoApprove && !params.ForcePrompt {
		out, err := h.materializeVaultCheckout(ctx, svc, cands[0], nodeID, actorKind, actorLabel, params)
		if err != nil {
			return VaultCheckoutResult{}, err
		}
		if botID := strings.TrimSpace(params.BotID); actorKind == "bot" && botID != "" && botID != ExternalAgentVirtualBotID {
			taskID := strings.TrimSpace(params.TaskID)
			taskAlias, taskTitle, rippleID := h.lookupTaskAttribution(taskID)
			recTitle := strings.TrimSpace(cands[0].Title)
			displayTitle := cmp.Or(recTitle, targetQuery, "Vault Credential")
			resolvedLabel := "Auto-reused Vault · " + displayTitle
			if displayTitle == "" {
				resolvedLabel = "Auto-reused Vault"
			}
			receiptID := cmp.Or(strings.TrimSpace(out.SecretID), newSecretID())
			secRes := SecretRequestResult{
				Status:      out.Status,
				SecretID:    out.SecretID,
				VaultItemID: out.VaultItemID,
				Vault:       out.Vault,
				NodeID:      out.NodeID,
				File:        out.File,
				Files:       out.Files,
				SSHAuthSock: out.SSHAuthSock,
				ExpiresAt:   out.ExpiresAt,
				Note:        out.Note,
			}
			h.appendSecretReceiptWithMeta(PendingSecretRequest{
				ID:        receiptID,
				BotID:     botID,
				BotName:   h.BotName(botID),
				TaskID:    taskID,
				TaskAlias: taskAlias,
				TaskTitle: taskTitle,
				RippleID:  rippleID,
				NodeID:    nodeID,
				NodeName:  nodeName,
				Label:     displayTitle,
			}, SecretStatusSaved, resolvedLabel, CardCodeVaultAutoReused, recTitle, &secRes)
		}
		return out, nil
	}
	botID := strings.TrimSpace(params.BotID)
	if botID == "" {
		botID = ExternalAgentVirtualBotID
	}
	explicitItemTarget := strings.TrimSpace(params.ItemID) != "" || isVaultItemID(strings.TrimSpace(params.Query))
	label := targetQuery
	if label == "" {
		if params.Kind == vault.KindSystemKey {
			label = "System Credential"
		} else {
			label = "Vault Credential"
		}
	}
	if len(cands) == 1 && (!params.ForcePrompt || explicitItemTarget) {
		label = cands[0].Title
	}
	preset := SecretPresetTerminal
	switch {
	case params.URL != "" || params.Kind == vault.KindWebsiteLogin || (len(cands) > 0 && cands[0].Kind == vault.KindWebsiteLogin):
		preset = SecretPresetWebsiteLogin
	case params.Kind == vault.KindPersonalInfo || (len(cands) > 0 && cands[0].Kind == vault.KindPersonalInfo):
		preset = SecretPresetPersonalInfo
	case params.Kind == vault.SubkindAPIEnv || (len(cands) > 0 && cands[0].Kind == vault.KindSystemKey && cands[0].Subkind == vault.SubkindAPIEnv):
		preset = SecretPresetAPIToken
	case params.Kind == vault.KindSSHKey || (len(cands) > 0 && cands[0].Kind == vault.KindSSHKey):
		preset = SecretPresetTerminal
	}
	var fields []SecretFieldInput
	var vaultItemID string
	var vaultMatchCands []vault.StoredRecord
	reqURL := strings.TrimSpace(params.URL)
	if len(cands) == 1 && (!params.ForcePrompt || explicitItemTarget) {
		vaultItemID = cands[0].ID
	}
	if len(cands) >= 1 && !params.ForcePrompt {
		if reqURL == "" && strings.TrimSpace(cands[0].URL) != "" {
			if norm, _, uErr := normalizeSecretURL(cands[0].URL); uErr == nil {
				reqURL = norm
			}
		}
		vaultMatchCands = cands
	} else if preset == SecretPresetWebsiteLogin {
		if reqURL == "" && (!params.ForcePrompt || explicitItemTarget) && len(cands) > 0 && strings.TrimSpace(cands[0].URL) != "" {
			if norm, _, uErr := normalizeSecretURL(cands[0].URL); uErr == nil {
				reqURL = norm
			}
		}
		tBool, fBool := true, false
		prefillUser := ""
		if !params.ForcePrompt || explicitItemTarget {
			for _, c := range cands {
				if u := strings.TrimSpace(c.Username); u != "" {
					prefillUser = u
					break
				}
			}
		}
		fields = []SecretFieldInput{{Name: "username", Label: "Username", Kind: "username", Secret: &fBool, Value: prefillUser, Required: &tBool}, {Name: "password", Label: "Password", Kind: "password", Secret: &tBool, Required: &tBool}}
	}
	var postProcess func(context.Context, SecretRequestResult) SecretRequestResult
	if params.Async && params.UseSSHAgent && (nodeID == "" || nodeID == "local") {
		postProcess = func(pCtx context.Context, secRes SecretRequestResult) SecretRequestResult {
			if secRes.Status != SecretStatusSaved || secRes.VaultItemID == "" {
				return secRes
			}
			rec, ok, gErr := h.store.GetVaultRecord(secRes.VaultItemID, false)
			if gErr != nil || !ok || rec.Kind != vault.KindSSHKey {
				return secRes
			}
			mat, mErr := h.materializeVaultCheckout(pCtx, svc, rec, nodeID, actorKind, actorLabel, params)
			if mErr != nil {
				return secRes
			}
			secRes.SecretID = cmp.Or(mat.SecretID, secRes.SecretID)
			secRes.SSHAuthSock = mat.SSHAuthSock
			if mat.ExpiresAt != "" {
				secRes.ExpiresAt = mat.ExpiresAt
			}
			return secRes
		}
	}
	secRes, err := h.RequestSecret(ctx, botID, SecretRequestParams{TaskID: params.TaskID, Label: label, Reason: "Requested by " + actorLabel, Preset: preset, NodeID: nodeID, URL: reqURL, Fields: fields, TTLSec: params.TTLSec, TimeoutSec: params.TimeoutSec, VaultItemID: vaultItemID, VaultMatchCandidates: vaultMatchCands, ForcePrompt: params.ForcePrompt, Async: params.Async, CallerLabel: actorLabel, AsyncPostProcess: postProcess})
	if err != nil {
		return VaultCheckoutResult{}, err
	}
	out := VaultCheckoutResult{Status: secRes.Status, Async: secRes.Async, SecretID: secRes.SecretID, VaultItemID: secRes.VaultItemID, Vault: secRes.Vault, NodeID: secRes.NodeID, File: secRes.File, Files: secRes.Files, SSHAuthSock: secRes.SSHAuthSock, ExpiresAt: secRes.ExpiresAt, Note: secRes.Note}
	if !secRes.Async && params.UseSSHAgent && secRes.Status == SecretStatusSaved && secRes.VaultItemID != "" && (nodeID == "" || nodeID == "local") {
		if rec, ok, gErr := h.store.GetVaultRecord(secRes.VaultItemID, false); gErr == nil && ok && rec.Kind == vault.KindSSHKey {
			return h.materializeVaultCheckout(ctx, svc, rec, nodeID, actorKind, actorLabel, params)
		}
	}
	return out, nil
}
func (h *Hub) materializeVaultCheckout(ctx context.Context, svc *vault.Service, rec vault.StoredRecord, nodeID, actorKind, actorLabel string, params VaultCheckoutParams) (VaultCheckoutResult, error) {
	sec, err := svc.DecryptRecord(rec)
	if err != nil {
		return VaultCheckoutResult{}, err
	}
	ttl, secID := secretstore.NormalizeTTL(time.Duration(params.TTLSec)*time.Second), newSecretID()
	out := VaultCheckoutResult{Status: SecretStatusSaved, SecretID: secID, VaultItemID: rec.ID, Vault: &SecretVaultOutcome{Outcome: VaultOutcomeReused, ItemID: rec.ID, Title: rec.Title}, Title: rec.Title, Kind: rec.Kind, Subkind: rec.Subkind, NodeID: nodeID}
	switch rec.Kind {
	case vault.KindSSHKey:
		out.SSHUser, out.SSHHost, out.SSHPort, out.SSHFingerprint = rec.Username, rec.SSHHost, rec.SSHPort, rec.SSHFingerprint
		if params.UseSSHAgent && (nodeID == "" || nodeID == "local") {
			srv, aErr := vault.StartSSHAgent("")
			if aErr != nil {
				return VaultCheckoutResult{}, aErr
			}
			if aErr := srv.AddPrivateKey(sec.PrivateKey, sec.Passphrase, rec.Title, uint32(ttl.Seconds())); aErr != nil {
				srv.Close()
				return VaultCheckoutResult{}, aErr
			}
			exp := time.Now().UTC().Add(ttl)
			h.vaultMu.Lock()
			if h.vaultSSHSocks == nil {
				h.vaultSSHSocks = make(map[string]*vault.SSHAgentServer)
			}
			h.vaultSSHSocks[secID] = srv
			h.vaultMu.Unlock()
			time.AfterFunc(ttl, func() { h.revokeVaultSSHSocket(secID) })
			out.SSHAuthSock = srv.SocketPath()
			out.ExpiresAt = exp.Format(time.RFC3339)
		} else {
			wRes, wErr := h.writeSecretToTarget(ctx, secID, params.BotID, nodeID, SecretDeliveryFile, ttl, sec.PrivateKey, nil)
			if wErr != nil {
				return VaultCheckoutResult{}, wErr
			}
			out.File, out.ExpiresAt = wRes.File, wRes.ExpiresAt
		}
	case vault.KindSystemKey:
		if rec.Subkind == vault.SubkindAPIEnv {
			wRes, wErr := h.writeSecretToTarget(ctx, secID, params.BotID, nodeID, SecretDeliveryFile, ttl, "", sec.Env)
			if wErr != nil {
				return VaultCheckoutResult{}, wErr
			}
			out.Files, out.ExpiresAt = wRes.Files, wRes.ExpiresAt
		} else {
			wRes, wErr := h.writeSecretToTarget(ctx, secID, params.BotID, nodeID, SecretDeliveryFile, ttl, sec.Password, nil)
			if wErr != nil {
				return VaultCheckoutResult{}, wErr
			}
			out.File, out.ExpiresAt = wRes.File, wRes.ExpiresAt
		}
	case vault.KindWebsiteLogin:
		vals := map[string]string{"username": resolveVaultRecordUsername(rec, sec), "password": sec.Password}
		if strings.TrimSpace(sec.TOTPSecret) != "" {
			otpType := sec.OTPType
			if otpType == "" {
				otpType = rec.OTPType
			}
			counter := sec.OTPCounter
			if rec.OTPCounter > counter {
				counter = rec.OTPCounter
			}
			if otpRes, tErr := vault.GenerateOTP(sec.TOTPSecret, otpType, counter, sec.OTPAlgorithm, sec.OTPDigits, sec.OTPPeriod, time.Now().UTC()); tErr == nil {
				vals["otp"] = otpRes.Code
				out.OTP = &VaultCheckoutOTP{
					OTPType:      otpRes.OTPType,
					Code:         otpRes.Code,
					NextCode:     otpRes.NextCode,
					RemainingSec: otpRes.RemainingSec,
					Period:       otpRes.Period,
					Counter:      otpRes.Counter,
				}
			}
		}
		out.RecoveryCodesCount = len(sec.RecoveryCodes)
		passkeyLookup := strings.TrimSpace(params.URL)
		if passkeyLookup == "" {
			passkeyLookup = strings.TrimSpace(rec.URL)
		}
		if passkeyLookup == "" && len(rec.Hosts) > 0 {
			passkeyLookup = rec.Hosts[0]
		}
		if pks := svc.ListMatchingPasskeys(passkeyLookup, params.BotID); len(pks) > 0 {
			out.Passkeys = pks
		}
		for k, v := range sec.CustomFields {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				vals[k] = v
			}
		}
		wRes, wErr := h.writeSecretToTarget(ctx, secID, params.BotID, nodeID, SecretDeliveryFile, ttl, "", vals)
		if wErr != nil {
			return VaultCheckoutResult{}, wErr
		}
		out.Files, out.ExpiresAt = wRes.Files, wRes.ExpiresAt
	case vault.KindPasskey:
		out.SecretID = ""
		out.Passkeys = []vault.PasskeySummary{{
			ID:           rec.ID,
			RPID:         rec.PasskeyRPID,
			CredentialID: rec.PasskeyCredentialID,
			Username:     rec.Username,
		}}
		out.Note = "Passkey signing runs in memory; call /api/vault/passkey/assert or use_vault_passkey to sign a WebAuthn assertion."
	case vault.KindPersonalInfo:
		vals := make(map[string]string, len(sec.CustomFields)+1)
		for k, v := range sec.CustomFields {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				vals[k] = v
			}
		}
		if strings.TrimSpace(sec.Note) != "" {
			if _, exists := vals["note"]; !exists {
				vals["note"] = sec.Note
			}
		}
		if len(vals) == 0 {
			return VaultCheckoutResult{}, errors.New("personal_info vault item has no fields to check out")
		}
		wRes, wErr := h.writeSecretToTarget(ctx, secID, params.BotID, nodeID, SecretDeliveryFile, ttl, "", vals)
		if wErr != nil {
			return VaultCheckoutResult{}, wErr
		}
		out.Files, out.ExpiresAt = wRes.Files, wRes.ExpiresAt
	}
	svc.RecordUsage(rec, actorKind, actorLabel, params.CallerCwd, "checkout")
	h.BroadcastVaultUpdated()
	return out, nil
}

func formatVaultActorLabel(actorKind, botID, callerProcess, callerCwd string) string {
	actorLabel := strings.TrimSpace(botID)
	if actorKind == "external_agent" {
		proc := strings.TrimSpace(callerProcess)
		if proc == "" {
			proc = "external-agent"
		}
		if cwd := strings.TrimSpace(callerCwd); cwd != "" {
			return proc + " (" + filepath.Base(cwd) + ")"
		}
		return proc
	}
	if actorLabel == "" {
		return "owner"
	}
	return actorLabel
}

func (h *Hub) AssertVaultPasskey(ctx context.Context, actorKind, botID, callerProcess, callerCwd string, isOwner bool, req vault.PasskeyAssertRequest) (vault.PasskeyAssertResponse, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return vault.PasskeyAssertResponse{}, err
	}
	if actorKind == "external_agent" && !svc.IsExternalAgentEnabled() {
		return vault.PasskeyAssertResponse{}, vault.ErrExternalDisabled
	}
	actorLabel := formatVaultActorLabel(actorKind, botID, callerProcess, callerCwd)
	res, err := svc.AssertPasskeyForCaller(req, strings.TrimSpace(botID), actorKind, actorLabel, callerCwd, isOwner)
	if err != nil {
		return vault.PasskeyAssertResponse{}, err
	}
	h.BroadcastVaultUpdated()
	return res, nil
}

func (h *Hub) GetVaultOTP(ctx context.Context, actorKind, botID, callerProcess, callerCwd string, isOwner bool, req vault.OTPRequest) (vault.OTPResult, error) {
	svc, err := h.EnsureVault()
	if err != nil {
		return vault.OTPResult{}, err
	}
	if actorKind == "external_agent" && !svc.IsExternalAgentEnabled() {
		return vault.OTPResult{}, vault.ErrExternalDisabled
	}
	actorLabel := formatVaultActorLabel(actorKind, botID, callerProcess, callerCwd)
	res, err := svc.GetOTP(req, strings.TrimSpace(botID), actorKind, actorLabel, callerCwd, isOwner)
	if err != nil {
		return vault.OTPResult{}, err
	}
	h.BroadcastVaultUpdated()
	return res, nil
}
func vaultRecordHost(c vault.StoredRecord) string {
	for _, h := range c.Hosts {
		if h = strings.TrimSpace(h); h != "" {
			return strings.ToLower(h)
		}
	}
	if u := strings.TrimSpace(c.URL); u != "" {
		if _, host, err := normalizeSecretURL(u); err == nil && host != "" {
			return host
		}
		if host := strings.TrimSpace(secretstore.ExtractHost(u)); host != "" {
			return strings.ToLower(host)
		}
	}
	if h := strings.TrimSpace(c.SSHHost); h != "" {
		return strings.ToLower(h)
	}
	if rp := strings.TrimSpace(c.PasskeyRPID); rp != "" {
		return strings.ToLower(rp)
	}
	return ""
}
func vaultRecordToApprovalCandidate(c vault.StoredRecord) VaultApprovalCandidate {
	return VaultApprovalCandidate{
		ItemID:   c.ID,
		Title:    c.Title,
		Kind:     c.Kind,
		Subkind:  c.Subkind,
		Host:     vaultRecordHost(c),
		URL:      strings.TrimSpace(c.URL),
		Username: strings.TrimSpace(c.Username),
		HasOTP:   c.HasTOTP,
	}
}
func resolveVaultRecordUsername(rec vault.StoredRecord, sec vault.SecretPayload) string {
	if u := strings.TrimSpace(rec.Username); u != "" {
		return u
	}
	if len(sec.CustomFields) == 0 {
		return ""
	}
	for _, key := range []string{"username", "email", "account", "user", "login", "login_id"} {
		if v := strings.TrimSpace(sec.CustomFields[key]); v != "" {
			return v
		}
		for ck, cv := range sec.CustomFields {
			if strings.EqualFold(strings.TrimSpace(ck), key) && strings.TrimSpace(cv) != "" {
				return strings.TrimSpace(cv)
			}
		}
	}
	return ""
}
func (h *Hub) mapVaultRecordToFields(rec vault.StoredRecord, sec vault.SecretPayload, specs []SecretFieldSpec) (single string, multi map[string]string, err error) {
	var totpCode string
	if strings.TrimSpace(sec.TOTPSecret) != "" {
		otpType := cmp.Or(sec.OTPType, rec.OTPType)
		counter := max(sec.OTPCounter, rec.OTPCounter)
		if otpRes, tErr := vault.GenerateOTP(sec.TOTPSecret, otpType, counter, sec.OTPAlgorithm, sec.OTPDigits, sec.OTPPeriod, time.Now().UTC()); tErr == nil {
			totpCode = otpRes.Code
		}
	}
	resolvedUser := resolveVaultRecordUsername(rec, sec)
	if len(specs) == 0 {
		switch rec.Kind {
		case vault.KindSSHKey:
			return sec.PrivateKey, nil, nil
		case vault.KindSystemKey:
			if rec.Subkind == vault.SubkindAPIEnv {
				if len(sec.Env) == 1 {
					for _, v := range sec.Env {
						return v, nil, nil
					}
				}
				return "", sec.Env, nil
			}
			return sec.Password, nil, nil
		case vault.KindWebsiteLogin:
			vals := make(map[string]string, len(sec.CustomFields)+3)
			if resolvedUser != "" {
				vals["username"] = resolvedUser
			}
			if sec.Password != "" {
				vals["password"] = sec.Password
			}
			if totpCode != "" {
				vals["otp"] = totpCode
			}
			for k, v := range sec.CustomFields {
				k = strings.TrimSpace(k)
				if k == "" || strings.TrimSpace(v) == "" {
					continue
				}
				if _, exists := vals[k]; !exists {
					vals[k] = v
				}
			}
			if len(vals) > 0 {
				return "", vals, nil
			}
		case vault.KindPersonalInfo:
			if len(sec.CustomFields) == 1 {
				for _, v := range sec.CustomFields {
					return v, nil, nil
				}
			}
			if len(sec.CustomFields) > 0 {
				return "", sec.CustomFields, nil
			}
			if strings.TrimSpace(sec.Note) != "" {
				return sec.Note, nil, nil
			}
		}
		return "", nil, errors.New("vault item has no matching secret value")
	}
	out := make(map[string]string, len(specs))
	for _, f := range specs {
		kind, nameLower := strings.ToLower(strings.TrimSpace(f.Kind)), strings.ToLower(strings.TrimSpace(f.Name))
		var val string
		switch {
		case kind == "username" || kind == "email" || isAccountSecretFieldSpec(f):
			val = resolvedUser
		case kind == "otp" || nameLower == "otp" || nameLower == "code" || nameLower == "totp":
			val = totpCode
		case kind == "password" || kind == "token":
			if rec.Kind == vault.KindSystemKey && rec.Subkind == vault.SubkindAPIEnv {
				if v, ok := sec.Env[f.Name]; ok {
					val = v
				} else if v, ok := sec.Env[strings.ToUpper(f.Name)]; ok {
					val = v
				} else if len(sec.Env) == 1 {
					for _, onlyVal := range sec.Env {
						val = onlyVal
					}
				}
			} else if rec.Kind == vault.KindSSHKey {
				val = sec.PrivateKey
			} else {
				val = sec.Password
			}
		default:
			if sec.CustomFields != nil {
				if v, ok := sec.CustomFields[f.Name]; ok {
					val = v
				} else if f.Label != "" {
					if v, ok := sec.CustomFields[f.Label]; ok {
						val = v
					}
				}
				if val == "" {
					for ck, cv := range sec.CustomFields {
						if strings.EqualFold(ck, f.Name) || (f.Label != "" && strings.EqualFold(ck, f.Label)) {
							val = cv
							break
						}
					}
				}
			}
			if val == "" && sec.Env != nil {
				if v, ok := sec.Env[f.Name]; ok {
					val = v
				} else if v, ok := sec.Env[strings.ToUpper(f.Name)]; ok {
					val = v
				}
			}
			if val == "" {
				if f.Secret {
					val = sec.Password
				} else {
					val = resolvedUser
				}
			}
		}
		if f.Required && strings.TrimSpace(val) == "" {
			return "", nil, fmt.Errorf("vault item %q missing required field %q", rec.Title, f.Name)
		}
		if val != "" {
			out[f.Name] = val
		}
	}
	return "", out, nil
}
func (h *Hub) buildUpsertInputFromSubmittedSecret(item PendingSecretRequest, params SecretRespondParams, updateItemID string) (vault.UpsertInput, bool, string) {
	preset := item.Preset
	if preset == SecretPresetOTP {
		return vault.UpsertInput{}, false, "otp secrets are not saved to vault"
	}
	in := vault.UpsertInput{ID: strings.TrimSpace(updateItemID), Title: strings.TrimSpace(item.Label), TargetNodeID: ""}
	if item.NodeID != "" && item.NodeID != "local" {
		in.TargetNodeID = item.NodeID
	}
	if preset == SecretPresetWebsiteLogin || item.URL != "" {
		in.Kind, in.URL = vault.KindWebsiteLogin, item.URL
		var user, pass, otp string
		var firstNonSecretName, firstNonSecretVal string
		extra := make(map[string]string)
		if len(item.Fields) > 0 {
			for _, f := range item.Fields {
				raw := params.Values[f.Name]
				v := strings.TrimSpace(raw)
				if v == "" {
					continue
				}
				kindLower := strings.ToLower(strings.TrimSpace(f.Kind))
				nameLower := strings.ToLower(strings.TrimSpace(f.Name))
				switch {
				case kindLower == "otp" || nameLower == "otp" || nameLower == "totp":
					if _, tErr := vault.ParseTOTPSecret(v); tErr == nil {
						otp = v
					}
				case kindLower == "username" || kindLower == "email" || isAccountSecretFieldSpec(f):
					if user == "" {
						user = v
					} else {
						extra[f.Name] = v
					}
				case kindLower == "password" || kindLower == "token" || isSecretFieldSensitive(f.Name, f.Kind, f.Secret):
					if pass == "" {
						pass = raw
					} else {
						extra[f.Name] = v
					}
				default:
					if !f.Secret && firstNonSecretName == "" {
						firstNonSecretName, firstNonSecretVal = f.Name, v
					}
					extra[f.Name] = v
				}
			}
			if user == "" && firstNonSecretName != "" {
				user = firstNonSecretVal
				delete(extra, firstNonSecretName)
			}
		} else {
			pass = params.Value
		}
		if strings.TrimSpace(pass) == "" {
			return vault.UpsertInput{}, false, "missing password value"
		}
		in.Username, in.Password = user, &pass
		if otp != "" {
			in.TOTPSecret = &otp
		}
		if len(extra) > 0 {
			in.CustomFields = extra
		}
		if item.Host != "" && (in.Title == "" || strings.EqualFold(in.Title, "login")) {
			in.Title = item.Host
		}
	} else if strings.Contains(params.Value, "-----BEGIN ") && strings.Contains(params.Value, "PRIVATE KEY-----") {
		in.Kind = vault.KindSSHKey
		priv := params.Value
		in.PrivateKey = &priv
	} else if preset == SecretPresetAPIToken {
		in.Kind, in.Subkind = vault.KindSystemKey, vault.SubkindAPIEnv
		envKey := sanitizeEnvKeyCandidate(item.Label)
		in.Env = map[string]string{envKey: strings.TrimSpace(params.Value)}
	} else if preset == SecretPresetPersonalInfo {
		in.Kind = vault.KindPersonalInfo
		fieldsMap := make(map[string]string)
		if len(item.Fields) > 0 {
			for _, f := range item.Fields {
				if v := strings.TrimSpace(params.Values[f.Name]); v != "" {
					key := strings.TrimSpace(f.Label)
					if key == "" {
						key = strings.TrimSpace(f.Name)
					}
					if key != "" {
						fieldsMap[key] = v
					}
				}
			}
		} else if v := strings.TrimSpace(params.Value); v != "" {
			key := strings.TrimSpace(item.Label)
			if key == "" {
				key = "Value"
			}
			fieldsMap[key] = v
		}
		if len(fieldsMap) == 0 {
			return vault.UpsertInput{}, false, "missing personal info fields"
		}
		in.CustomFields = fieldsMap
	} else {
		if in.Kind = vault.KindSystemKey; len(item.Fields) > 0 {
			envMap := make(map[string]string)
			for _, f := range item.Fields {
				if v := params.Values[f.Name]; strings.TrimSpace(v) != "" {
					envMap[sanitizeEnvKeyCandidate(f.Name)] = v
				}
			}
			if len(envMap) == 0 {
				return vault.UpsertInput{}, false, "missing secret fields"
			}
			in.Subkind, in.Env = vault.SubkindAPIEnv, envMap
		} else {
			if lblLower := strings.ToLower(item.Label + " " + item.Reason); strings.Contains(lblLower, "sudo") || strings.Contains(lblLower, "system") || strings.Contains(lblLower, "root") || strings.Contains(lblLower, "login password") {
				in.Subkind = vault.SubkindOSPassword
				pw := params.Value
				if in.Password = &pw; in.TargetNodeID == "" {
					in.TargetNodeID = h.HostID()
				}
			} else {
				in.Subkind = vault.SubkindAPIEnv
				envKey := sanitizeEnvKeyCandidate(item.Label)
				in.Env = map[string]string{envKey: strings.TrimSpace(params.Value)}
			}
		}
	}
	return in, true, ""
}

func vaultStringSlicesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func effectiveSystemKeySubkind(subkind string, hasEnv bool) string {
	s := strings.ToLower(strings.TrimSpace(subkind))
	if s != "" {
		return s
	}
	if hasEnv {
		return vault.SubkindAPIEnv
	}
	return vault.SubkindOSPassword
}

// resolveCompatibleUpdateVaultItemID verifies that an explicit updateItemID still
// refers to the same credential account/identity as the incoming submission.
// Returning "" forces normal duplicate detection or new-item creation instead of
// silently overwriting another account on the same domain.
func (h *Hub) resolveCompatibleUpdateVaultItemID(updateItemID string, in vault.UpsertInput) string {
	tid := strings.TrimSpace(updateItemID)
	if tid == "" || h == nil || h.store == nil {
		return ""
	}
	canonical := h.ResolveCanonicalVaultID(tid)
	rec, found, err := h.store.GetVaultRecord(canonical, false)
	if err != nil || !found {
		return ""
	}
	if rec.Kind != in.Kind {
		return ""
	}
	switch in.Kind {
	case vault.KindWebsiteLogin:
		exUser := vault.NormalizeUsername(rec.Username)
		inUser := vault.NormalizeUsername(in.Username)
		if exUser != "" && inUser != "" && exUser != inUser {
			return ""
		}
		exHosts := vault.NormalizeHostSet(rec.URL, rec.Hosts)
		inHosts := vault.NormalizeHostSet(in.URL, in.Hosts)
		if len(exHosts) > 0 && len(inHosts) > 0 && !vaultStringSlicesOverlap(exHosts, inHosts) {
			return ""
		}
	case vault.KindSystemKey:
		exSub := effectiveSystemKeySubkind(rec.Subkind, len(rec.EnvKeys) > 0)
		inSub := effectiveSystemKeySubkind(in.Subkind, len(in.Env) > 0)
		if exSub != inSub {
			return ""
		}
		exNode := vault.NormalizeNodeID(rec.TargetNodeID)
		inNode := vault.NormalizeNodeID(in.TargetNodeID)
		if exNode != "" && inNode != "" && exNode != inNode {
			return ""
		}
		if inSub == vault.SubkindOSPassword {
			exUser := vault.NormalizeUsername(rec.Username)
			inUser := vault.NormalizeUsername(in.Username)
			if exUser != "" && inUser != "" && exUser != inUser {
				return ""
			}
		}
	}
	return rec.ID
}

func (h *Hub) saveSubmittedSecretToVault(item PendingSecretRequest, params SecretRespondParams, updateItemID string) (string, string, string, string) {
	return h.saveSubmittedSecretToVaultWithAction(item, params, updateItemID, "", "")
}

func (h *Hub) saveSubmittedSecretToVaultWithAction(item PendingSecretRequest, params SecretRespondParams, updateItemID, conflictAction, conflictTargetID string) (string, string, string, string) {
	svc, err := h.EnsureVault()
	if err != nil {
		return "", "", VaultOutcomeFailed, err.Error()
	}
	in, ok, reason := h.buildUpsertInputFromSubmittedSecret(item, params, updateItemID)
	if !ok {
		return "", "", VaultOutcomeNotSaved, reason
	}
	if in.ID != "" {
		in.ID = h.resolveCompatibleUpdateVaultItemID(in.ID, in)
	}
	if in.ID != "" {
		saved, uErr := svc.UpsertItem(in)
		if uErr != nil {
			return "", "", VaultOutcomeFailed, uErr.Error()
		}
		h.BroadcastVaultUpdated()
		h.notifyLocalVaultSync()
		return saved.ID, saved.Title, VaultOutcomeSaved, ""
	}
	if conflictAction == "overwrite" || conflictAction == "merge_enrich" {
		saved, aErr := h.ApplyVaultPreWriteAction(in, conflictAction, conflictTargetID, "owner", "owner")
		if aErr != nil {
			return "", "", VaultOutcomeFailed, aErr.Error()
		}
		return saved.ID, saved.Title, VaultOutcomeSaved, ""
	}
	if conflictAction == "" && in.ID == "" && in.Kind == vault.KindWebsiteLogin && strings.TrimSpace(item.URL) != "" {
		wantHost := vault.NormalizeLoginHost(item.URL)
		if wantHost != "" {
			if existing, fErr := svc.LoadItemForExecution(item.URL, in.Kind, in.TargetNodeID, ""); fErr == nil {
				exactHostMatches := make([]vault.StoredRecord, 0, len(existing))
				for _, ex := range existing {
					for _, hst := range vault.NormalizeHostSet(ex.URL, ex.Hosts) {
						if hst == wantHost {
							exactHostMatches = append(exactHostMatches, ex)
							break
						}
					}
				}
				inUser := vault.NormalizeUsername(in.Username)
				inTitle := strings.TrimSpace(in.Title)
				if inUser != "" {
					for _, ex := range exactHostMatches {
						if vault.NormalizeUsername(ex.Username) == inUser {
							in.ID = ex.ID
							break
						}
					}
				} else {
					for _, ex := range exactHostMatches {
						if vault.NormalizeUsername(ex.Username) == "" && inTitle != "" && strings.EqualFold(strings.TrimSpace(ex.Title), inTitle) {
							in.ID = ex.ID
							break
						}
					}
					if in.ID == "" && len(exactHostMatches) == 1 && inTitle != "" && strings.EqualFold(strings.TrimSpace(exactHostMatches[0].Title), inTitle) {
						in.ID = exactHostMatches[0].ID
					}
				}
			}
		}
	}
	saved, err := svc.UpsertItem(in)
	if err != nil {
		return "", "", VaultOutcomeFailed, err.Error()
	}
	h.BroadcastVaultUpdated()
	h.notifyLocalVaultSync()
	return saved.ID, saved.Title, VaultOutcomeSaved, ""
}
func sanitizeEnvKeyCandidate(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	var b strings.Builder
	lastUnderscore := false
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9' && b.Len() > 0) {
			b.WriteByte(c)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "SECRET_VALUE"
	}
	return res
}
func isTempVaultPath(p string) bool {
	tmpDir, cleanPath := filepath.Clean(os.TempDir()), filepath.Clean(p)
	return strings.HasPrefix(cleanPath, tmpDir+string(os.PathSeparator)) || strings.HasPrefix(cleanPath, "/tmp/") || strings.HasPrefix(cleanPath, "/var/tmp/") || strings.HasPrefix(cleanPath, "/private/var/folders/")
}
func MirrorExternalAgentTokenToHome(tokPath string) {
	if strings.TrimSpace(tokPath) == "" {
		return
	}
	cleanTok := filepath.Clean(tokPath)
	if isTempVaultPath(cleanTok) {
		return
	}
	raw, err := os.ReadFile(cleanTok)
	if err != nil || len(raw) == 0 {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	dstDir := filepath.Join(home, ".pebble")
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return
	}
	if fi, err := os.Lstat(dstDir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return
	}
	_ = os.Chmod(dstDir, 0o700)
	dst := filepath.Join(dstDir, "agent-vault.token")
	if fi, err := os.Lstat(dst); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return
	}
	tmp, err := os.CreateTemp(dstDir, ".agent-vault-tok-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
	}
}
func (h *Hub) customHarnessEnvRefs(harnessKind string) []string {
	kind := strings.TrimSpace(harnessKind)
	if h == nil || kind == "" {
		return nil
	}
	h.lanesMu.RLock()
	var customList []config.CustomHarnessConfig
	if h.cfg != nil && len(h.cfg.CustomHarnesses) > 0 {
		customList = h.cfg.CustomHarnesses
	}
	h.lanesMu.RUnlock()
	for _, ch := range customList {
		if strings.TrimSpace(ch.ID) == kind && len(ch.EnvRefs) > 0 {
			return config.CloneEnvRefs(ch.EnvRefs)
		}
	}
	return nil
}

func (h *Hub) ResolveExecutionVaultEnv(bot config.BotConfig, extraRefs []string, taskID string) (map[string]string, []string) {
	resolved, missing, _ := h.ResolveExecutionVaultEnvForTarget(bot, extraRefs, taskID, h.HostID())
	return resolved, missing
}

func (h *Hub) ResolveExecutionVaultEnvForTarget(bot config.BotConfig, extraRefs []string, taskID, targetNodeID string) (map[string]string, []string, error) {
	if h == nil {
		return nil, nil, nil
	}
	customRefs := h.customHarnessEnvRefs(bot.Harness)
	rawLayers := [][]string{customRefs, bot.EnvRefs, extraRefs}
	layers := make([][]string, 0, len(rawLayers))
	allCombined := make([]string, 0, len(customRefs)+len(bot.EnvRefs)+len(extraRefs))
	seenAll := make(map[string]struct{}, len(customRefs)+len(bot.EnvRefs)+len(extraRefs))
	for _, rawLayer := range rawLayers {
		normLayer := make([]string, 0, len(rawLayer))
		seenLayer := make(map[string]struct{}, len(rawLayer))
		for _, raw := range rawLayer {
			r := strings.TrimSpace(raw)
			if r == "" {
				continue
			}
			if isVaultItemID(r) {
				r = h.ResolveCanonicalVaultID(r)
			}
			if _, dup := seenLayer[r]; !dup {
				seenLayer[r] = struct{}{}
				normLayer = append(normLayer, r)
			}
			if _, dup := seenAll[r]; !dup {
				seenAll[r] = struct{}{}
				allCombined = append(allCombined, r)
			}
		}
		layers = append(layers, normLayer)
	}
	if len(allCombined) == 0 {
		return nil, nil, nil
	}
	target := strings.TrimSpace(targetNodeID)
	if target == "" || strings.EqualFold(target, "local") {
		target = h.HostID()
	}
	svc, err := h.EnsureVault()
	if err != nil {
		return nil, allCombined, err
	}
	if svc == nil {
		return nil, allCombined, errors.New("vault service unavailable")
	}
	out := make(map[string]string)
	var allMissing []string
	seenMissing := make(map[string]struct{})
	auditTaskKey := taskID
	if auditTaskKey == "" {
		auditTaskKey = "env_inject"
	}
	recorded := false
	for _, layer := range layers {
		if len(layer) == 0 {
			continue
		}
		resolved, used, missing, rErr := svc.ResolveEnvRefs(layer, target, bot.ID)
		if rErr != nil {
			log.Printf("[vault] resolve envRefs for bot %s target=%s failed: %v", bot.ID, target, rErr)
			return nil, allCombined, rErr
		}
		for _, m := range missing {
			if _, dup := seenMissing[m]; !dup {
				seenMissing[m] = struct{}{}
				allMissing = append(allMissing, m)
			}
		}
		for k, v := range resolved {
			if config.IsBlockedVaultEnvKey(k) {
				continue
			}
			out[k] = v
		}
		for _, rec := range used {
			if !h.wasVaultItemRecentlyServed(bot.ID, auditTaskKey, rec.ID) {
				svc.RecordUsage(rec, "bot", bot.ID, bot.Workspace, "env_inject")
				h.markVaultItemServed(bot.ID, auditTaskKey, rec.ID)
				recorded = true
			}
		}
	}
	if len(allMissing) > 0 {
		log.Printf("[vault] bot %s target=%s missing or unauthorized envRefs: %s", bot.ID, target, strings.Join(allMissing, ", "))
	}
	if recorded {
		h.BroadcastVaultUpdated()
	}
	if len(out) == 0 {
		return nil, allMissing, nil
	}
	return out, allMissing, nil
}
func (h *Hub) injectVaultEnv(bot config.BotConfig, extraRefs []string, taskID string, dst map[string]string) []string {
	if h == nil || dst == nil {
		return nil
	}
	vaultEnv, _, _ := h.ResolveExecutionVaultEnvForTarget(bot, extraRefs, taskID, h.HostID())
	if len(vaultEnv) == 0 {
		return nil
	}
	var secrets []string
	for k, v := range vaultEnv {
		if config.IsBlockedVaultEnvKey(k) {
			continue
		}
		if _, hasLocalOverride := bot.Env[k]; hasLocalOverride {
			continue
		}
		if _, alreadySet := dst[k]; alreadySet {
			continue
		}
		dst[k] = v
		if v != "" {
			secrets = append(secrets, v)
		}
	}
	return secrets
}
