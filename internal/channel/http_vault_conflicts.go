package channel

import (
	"bot-hub/internal/vault"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func parsePeerIDForVaultSync(raw string) (mesh.PeerID, error) {
	return mesh.ParsePeerID(strings.TrimSpace(raw))
}

func parseVaultConflictRevealQuery(r *http.Request) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("reveal")))
	return v == "1" || v == "true" || v == "yes"
}

func (s *HTTPServer) handleVaultListConflicts(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	reveal := parseVaultConflictRevealQuery(r)
	if reveal {
		if p := authPrincipalFromRequest(r); p.IsChief {
			writeForbidden(w, "vault_forbidden", "vault plaintext reveal requires owner authentication")
			return
		}
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	conflicts, err := svc.ListConflicts(reveal)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if conflicts == nil {
		conflicts = []vault.SyncConflict{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"conflicts":            conflicts,
		"pendingConflictCount": len(conflicts),
	})
}

func (s *HTTPServer) handleVaultGetConflict(w http.ResponseWriter, r *http.Request) {
	if !requireVaultOwnerPrincipal(w, r) {
		return
	}
	reveal := parseVaultConflictRevealQuery(r)
	if reveal {
		if p := authPrincipalFromRequest(r); p.IsChief {
			writeForbidden(w, "vault_forbidden", "vault plaintext reveal requires owner authentication")
			return
		}
	}
	svc, err := s.ensureVaultWithMirror()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing conflict id"})
		return
	}
	conflict, err := svc.GetConflict(id, reveal)
	if err != nil {
		if errors.Is(err, vault.ErrConflictNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_conflict_not_found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflict": conflict})
}

func (s *HTTPServer) handleVaultResolveConflict(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing conflict id"})
		return
	}
	var req vault.ResolveConflictRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	req.ConflictID = id
	res, err := svc.ResolveConflict(req)
	if err != nil {
		switch {
		case errors.Is(err, vault.ErrConflictNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error(), "code": "vault_conflict_not_found"})
		case errors.Is(err, vault.ErrInvalidInput):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_input"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	count, _ := svc.ConflictCount()
	if s.hub != nil {
		s.hub.BroadcastVaultUpdated()
	}
	s.triggerAsyncVaultSync()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"result":               res,
		"pendingConflictCount": count,
	})
}
