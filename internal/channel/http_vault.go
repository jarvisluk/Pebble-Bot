package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func requireVaultOwnerPrincipal(w http.ResponseWriter, r *http.Request) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped || p.Kind == principalExternalAgent {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "vault management and plaintext reveal are restricted to owners",
			"code":  "vault_forbidden",
		})
		return false
	}
	return true
}

func (s *HTTPServer) ensureVaultWithMirror() (*vault.Service, error) {
	if s == nil || s.hub == nil {
		return nil, errors.New("hub unavailable")
	}
	svc, err := s.hub.EnsureVault()
	if err != nil {
		return nil, err
	}
	hub.MirrorExternalAgentTokenToHome(svc.ExternalAgentTokenPath())
	return svc, nil
}

func (s *HTTPServer) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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
	var in vault.UpsertInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	in.ID = ""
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
		req.BotID = p.BotID
		if p.TaskID != "" && req.TaskID == "" {
			req.TaskID = p.TaskID
		}
		if strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
			req.UseSSHAgent = false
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
	if !req.DryRun && (res.Added > 0 || res.Updated > 0) {
		s.hub.BroadcastVaultUpdated()
		s.triggerAsyncVaultSync()
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleVaultExport(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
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

func (s *HTTPServer) handleSyncVaultGet(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	q := r.URL.Query()
	after := q.Get("after")
	var recPub *vault.HybridKEMPublic
	if xB64, pqB64 := q.Get("x25519"), q.Get("mlkem1024"); xB64 != "" && pqB64 != "" {
		recPub = &vault.HybridKEMPublic{
			Suite:        vault.PQCSuiteV1,
			X25519B64:    xB64,
			MLKEM1024B64: pqB64,
		}
	}
	var hasKeys []string
	if rawKeys := strings.TrimSpace(q.Get("hasKeys")); rawKeys != "" {
		hasKeys = strings.Split(rawKeys, ",")
	}
	bundle, err := svc.BuildSyncBundle(after, recPub, q.Get("peerId"), hasKeys)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}

func (s *HTTPServer) handleSyncVaultPost(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var incoming vault.SyncBundle
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	importedKeys, mergedItems, err := svc.ApplySyncBundle(incoming)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if importedKeys > 0 || mergedItems > 0 {
		s.hub.BroadcastVaultUpdated()
	}
	reply, err := svc.BuildSyncBundle("", &incoming.KEMPublic.KEMPublic, incoming.PeerID, incoming.KeyIDs)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "importedKeys": importedKeys, "mergedItems": mergedItems})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"importedKeys": importedKeys,
		"mergedItems":  mergedItems,
		"bundle":       reply,
	})
}

func (s *HTTPServer) syncPeerVault(ctx context.Context, cli *http.Client, base, tok, direction string) bool {
	if s == nil || s.hub == nil || cli == nil {
		return false
	}
	svc, err := s.hub.EnsureVault()
	if err != nil {
		return false
	}
	localPub := svc.Keyring().KEMPublic()
	localKeys := strings.Join(svc.Keyring().KeyIDs(), ",")
	localPeerID := ""
	if mn := s.hub.MeshNode(); mn != nil {
		localPeerID = mn.PeerID().String()
	}

	okAny := false
	if direction == "pull" || direction == "both" || direction == "" {
		v := url.Values{}
		v.Set("x25519", localPub.X25519B64)
		v.Set("mlkem1024", localPub.MLKEM1024B64)
		if localKeys != "" {
			v.Set("hasKeys", localKeys)
		}
		if localPeerID != "" {
			v.Set("peerId", localPeerID)
		}
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/sync/vault?"+v.Encode(), nil)
		if rErr == nil {
			if tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			if resp, dErr := cli.Do(req); dErr == nil {
				var remoteBundle vault.SyncBundle
				decErr := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&remoteBundle)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK && decErr == nil {
					kCount, mCount, aErr := svc.ApplySyncBundle(remoteBundle)
					if aErr == nil {
						okAny = true
						if kCount > 0 || mCount > 0 {
							s.hub.BroadcastVaultUpdated()
						}
						if direction == "push" || direction == "both" || direction == "" {
							pushBundle, bErr := svc.BuildSyncBundle("", &remoteBundle.KEMPublic.KEMPublic, remoteBundle.PeerID, remoteBundle.KeyIDs)
							if bErr == nil {
								if rawPush, mErr := json.Marshal(pushBundle); mErr == nil {
									pReq, prErr := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/sync/vault", bytes.NewReader(rawPush))
									if prErr == nil {
										pReq.Header.Set("Content-Type", "application/json")
										if tok != "" {
											pReq.Header.Set("Authorization", "Bearer "+tok)
										}
										if pResp, pdErr := cli.Do(pReq); pdErr == nil {
											_ = pResp.Body.Close()
										}
									}
								}
							}
						}
						return okAny
					}
				}
			}
		}
	}

	if direction == "push" {
		pushBundle, bErr := svc.BuildSyncBundle("", nil, "", nil)
		if bErr == nil {
			if rawPush, mErr := json.Marshal(pushBundle); mErr == nil {
				pReq, prErr := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/sync/vault", bytes.NewReader(rawPush))
				if prErr == nil {
					pReq.Header.Set("Content-Type", "application/json")
					if tok != "" {
						pReq.Header.Set("Authorization", "Bearer "+tok)
					}
					if pResp, pdErr := cli.Do(pReq); pdErr == nil {
						var postReply struct {
							Bundle *vault.SyncBundle `json:"bundle"`
						}
						_ = json.NewDecoder(io.LimitReader(pResp.Body, 16<<20)).Decode(&postReply)
						_ = pResp.Body.Close()
						if pResp.StatusCode == http.StatusOK {
							okAny = true
							if postReply.Bundle != nil {
								if kCount, mCount, aErr := svc.ApplySyncBundle(*postReply.Bundle); aErr == nil && (kCount > 0 || mCount > 0) {
									s.hub.BroadcastVaultUpdated()
								}
							}
						}
					}
				}
			}
		}
	}
	return okAny
}

func (s *HTTPServer) triggerAsyncVaultSync() {
	if s == nil || len(s.configuredPeerHosts()) == 0 {
		return
	}
	baseCtx := s.serverBaseContext()
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
		defer cancel()
		for _, p := range s.configuredPeerHosts() {
			if ctx.Err() != nil {
				return
			}
			cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, p, 10*time.Second)
			if err != nil {
				continue
			}
			_ = s.syncPeerVault(ctx, cli, base, tok, "both")
			cleanup()
		}
	}()
}
