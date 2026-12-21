package channel

import (
	"bot-hub/internal/memory"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (s *HTTPServer) handleMemoryImportPreview(w http.ResponseWriter, r *http.Request) {
	var body memory.PortableImportReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := s.hub.MemoryImportPreview(ctx, body)
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleMemoryImportCommit(w http.ResponseWriter, r *http.Request) {
	var body memory.PortableImportReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	res, err, disconnected := runDetachedWithTimeout(s.hub, r.Context(), s.hub.TurnContext(), 1*time.Minute, func(ctx context.Context) (*memory.PortableImportCommitResult, error) {
		return s.hub.MemoryImportCommit(ctx, body)
	})
	if disconnected {
		return
	}
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	if res != nil && res.Imported > 0 {
		s.invalidateManifestAndTriggerFileSync()
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleMemoryImportRollback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SnapshotID string `json:"snapshotId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.hub.MemoryImportRollback(ctx, strings.TrimSpace(body.SnapshotID))
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	s.invalidateManifestAndTriggerFileSync()
	writeJSON(w, http.StatusOK, res)
}
