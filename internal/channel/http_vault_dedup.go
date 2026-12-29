package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func writeVaultDedupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, vault.ErrCrossKindMerge):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "vault_cross_kind_merge"})
	case errors.Is(err, vault.ErrProtectedItemCannotBeLoser),
		errors.Is(err, vault.ErrMultipleProtectedItems),
		errors.Is(err, hub.ErrVaultSystemManagedProtected):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "vault_system_managed_protected"})
	case errors.Is(err, vault.ErrUnresolvedConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "vault_unresolved_conflict"})
	case errors.Is(err, vault.ErrClockSkewTooLarge):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "vault_clock_skew"})
	case errors.Is(err, vault.ErrItemNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_item_not_found"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	}
}

func (s *HTTPServer) handleVaultDedupScan(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if _, err := s.ensureVaultWithMirror(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req hub.VaultDedupScanRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if req.Kind == "" {
		req.Kind = r.URL.Query().Get("kind")
	}
	res, err := s.hub.ScanVaultDuplicates(req)
	if err != nil {
		writeVaultDedupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleVaultDedupPreview(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if _, err := s.ensureVaultWithMirror(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req hub.VaultDedupPreviewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if req.RevealSecrets {
		if p := authPrincipalFromRequest(r); p.IsChief {
			writeForbidden(w, "vault_forbidden", "vault plaintext reveal requires owner authentication")
			return
		}
	}
	res, err := s.hub.PreviewVaultMerge(req)
	if err != nil {
		writeVaultDedupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleVaultDedupMerge(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	if _, err := s.ensureVaultWithMirror(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var req hub.VaultDedupMergeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	res, err := s.hub.MergeVaultItems(req, "owner", "owner")
	if err != nil {
		writeVaultDedupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleVaultDedupIgnoresList(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	ignores, err := svc.ListIgnoredPairs()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if ignores == nil {
		ignores = []vault.DedupIgnorePayload{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ignores": ignores})
}

func (s *HTTPServer) handleVaultDedupIgnoresAdd(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var body struct {
		ItemIDs        []string `json:"itemIds"`
		MatchKeyDigest string   `json:"matchKeyDigest,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	count, err := svc.IgnoreDuplicateGroup(body.ItemIDs, body.MatchKeyDigest)
	if err != nil {
		writeVaultDedupError(w, err)
		return
	}
	s.hub.BroadcastVaultUpdated()
	s.triggerAsyncVaultSync()
	ignores, _ := svc.ListIgnoredPairs()
	if ignores == nil {
		ignores = []vault.DedupIgnorePayload{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignoredPairs": count, "ignores": ignores})
}

func (s *HTTPServer) handleVaultDedupIgnoresDelete(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	var body struct {
		ItemIDs []string `json:"itemIds,omitempty"`
		ItemIDA string   `json:"itemIdA,omitempty"`
		ItemIDB string   `json:"itemIdB,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	a := strings.TrimSpace(body.ItemIDA)
	b := strings.TrimSpace(body.ItemIDB)
	if a == "" {
		a = strings.TrimSpace(r.URL.Query().Get("a"))
	}
	if b == "" {
		b = strings.TrimSpace(r.URL.Query().Get("b"))
	}

	var pairs [][2]string
	if a != "" && b != "" {
		pairs = append(pairs, [2]string{a, b})
	} else if len(body.ItemIDs) >= 2 {
		for i := 0; i < len(body.ItemIDs); i++ {
			for j := i + 1; j < len(body.ItemIDs); j++ {
				idA, idB := strings.TrimSpace(body.ItemIDs[i]), strings.TrimSpace(body.ItemIDs[j])
				if idA != "" && idB != "" && idA != idB {
					pairs = append(pairs, [2]string{idA, idB})
				}
			}
		}
	}
	if len(pairs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "at least two distinct itemIds (or query params a & b) are required"})
		return
	}
	removed := 0
	for _, pair := range pairs {
		if uErr := svc.UnignoreDuplicatePair(pair[0], pair[1]); uErr != nil {
			if errors.Is(uErr, vault.ErrItemNotFound) && len(pairs) > 1 {
				continue
			}
			writeVaultDedupError(w, uErr)
			return
		}
		removed++
	}
	if removed == 0 {
		writeVaultDedupError(w, vault.ErrItemNotFound)
		return
	}
	s.hub.BroadcastVaultUpdated()
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

func (s *HTTPServer) handleVaultCheckDuplicate(w http.ResponseWriter, r *http.Request) {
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
		RevealDiff bool `json:"revealDiff,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if body.RevealDiff {
		if p := authPrincipalFromRequest(r); p.IsChief {
			writeForbidden(w, "vault_forbidden", "vault plaintext reveal requires owner authentication")
			return
		}
	}
	res, err := svc.CheckDuplicateBeforeWrite(body.UpsertInput, body.RevealDiff)
	if err != nil {
		writeVaultDedupError(w, err)
		return
	}
	if res.Candidates == nil {
		res.Candidates = []vault.PreWriteCandidate{}
	}
	writeJSON(w, http.StatusOK, res)
}
