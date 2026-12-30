package channel

import (
	"bot-hub/internal/hub"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type botReadPutRequest struct {
	LastReadMsgID string `json:"lastReadMsgId,omitempty"`
	LastReadAt    string `json:"lastReadAt,omitempty"`
	Unread        bool   `json:"unread,omitempty"`
}

func (s *HTTPServer) handleBotReadPut(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := r.PathValue("id")
	if s.isBotPrivateForPrincipal(botID, authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot messages are private"})
		return
	}
	var req botReadPutRequest
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	payload, err := s.hub.MarkBotRead(botID, req.LastReadMsgID, req.LastReadAt, req.Unread)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, payload)
}
