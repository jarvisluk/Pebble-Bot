package channel

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
)

func (s *HTTPServer) handleMeshUpgradeStatus(w http.ResponseWriter, _ *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "hub is not initialized",
			"code":  "hub_unavailable",
		})
		return
	}
	report, err := s.hub.MeshUpgradeStatus()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "failed to build mesh upgrade status",
			"code":  "mesh_upgrade_status_failed",
		})
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *HTTPServer) handleMeshPeerCard(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "hub is not initialized",
			"code":  "hub_unavailable",
		})
		return
	}
	var card upgrade.PeerCard
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&card); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "invalid peer card JSON payload",
			"code":  "invalid_peer_card_json",
		})
		return
	}
	updated, canonicalURL, upgradedPeers, err := s.hub.ApplyPeerCard(card)
	if err != nil {
		status := http.StatusBadRequest
		code := "invalid_peer_card"
		switch {
		case errors.Is(err, upgrade.ErrUntrustedPeerCard):
			status = http.StatusForbidden
			code = "untrusted_peer_card"
		case errors.Is(err, upgrade.ErrStalePeerCard):
			status = http.StatusConflict
			code = "stale_peer_card"
		case errors.Is(err, upgrade.ErrSecurityDowngrade):
			status = http.StatusConflict
			code = "security_downgrade_rejected"
		case errors.Is(err, upgrade.ErrProtocolDowngrade):
			status = http.StatusConflict
			code = "protocol_downgrade_rejected"
		case errors.Is(err, upgrade.ErrBadCardSignature):
			status = http.StatusBadRequest
			code = "invalid_peer_card_signature"
		}
		writeJSON(w, status, map[string]any{
			"error": err.Error(),
			"code":  code,
		})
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
