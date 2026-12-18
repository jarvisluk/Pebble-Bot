package channel

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
)

var meshUpgradeJSONContentType = []string{"application/json"}

func (s *HTTPServer) handleMeshUpgradeStatus(w http.ResponseWriter, _ *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub is not initialized", "code": "hub_unavailable"})
		return
	}
	raw, err := s.hub.MeshUpgradeStatusJSON()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to build mesh upgrade status", "code": "mesh_upgrade_status_failed"})
		return
	}
	w.Header()["Content-Type"] = meshUpgradeJSONContentType
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *HTTPServer) handleMeshPeerCard(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub is not initialized", "code": "hub_unavailable"})
		return
	}
	var card upgrade.PeerCard
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&card); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid peer card JSON payload", "code": "invalid_peer_card_json"})
		return
	}
	updated, canonicalURL, upgradedPeers, err := s.hub.ApplyPeerCard(card)
	if err != nil {
		status, code := upgrade.HTTPStatusForError(err)
		writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"updated":       updated,
		"peerId":        strings.ToLower(strings.TrimSpace(card.PeerID)),
		"cardSeq":       card.CardSeq,
		"canonicalUrl":  canonicalURL,
		"upgradedPeers": upgradedPeers,
	})
}
