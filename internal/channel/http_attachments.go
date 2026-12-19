package channel

import (
	"bot-hub/internal/hub"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (s *HTTPServer) tryForwardAttachmentToOrigin(w http.ResponseWriter, r *http.Request, botID, attID, method, endpointPath string) bool {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false
	}
	originHost, ok := s.hub.AttachmentOriginHost(botID, attID)
	if !ok {
		return false
	}
	peer, ok := s.findPeerHost(originHost)
	if !ok {
		log.Printf("[attach-route] peer host not found bot=%s att=%s origin=%s %s %s", botID, attID, originHost, method, endpointPath)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("origin host %q for attachment is unavailable", originHost), "code": "attachment_origin_unavailable"})
		return true
	}
	callCtx, cancel := context.WithTimeout(r.Context(), warmRouteAttachTimeout)
	defer cancel()
	cli, base, tok, cleanup, err := s.dialPeerHTTP(callCtx, peer, warmRouteAttachTimeout)
	if err != nil {
		log.Printf("[attach-route] dial failed bot=%s att=%s origin=%s: %v", botID, attID, peer.ID, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("failed to reach origin host %q for attachment", peer.ID), "code": "attachment_origin_unavailable"})
		return true
	}
	defer cleanup()
	req, err := http.NewRequestWithContext(callCtx, method, base+endpointPath, nil)
	if err != nil {
		log.Printf("[attach-route] build request failed bot=%s att=%s origin=%s: %v", botID, attID, peer.ID, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "failed to forward attachment request"})
		return true
	}
	req.Header.Set(headerPeerForwarded, "1")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := cli.Do(req)
	if err != nil {
		log.Printf("[attach-route] forward failed bot=%s att=%s origin=%s: %v", botID, attID, peer.ID, err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("origin host %q unreachable for attachment", peer.ID), "code": "attachment_origin_unavailable"})
		return true
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(headerWarmRoutedHost, peer.ID)
	w.WriteHeader(mapUpstreamStatusForClient(resp.StatusCode))
	_, _ = w.Write(raw)
	return true
}

func writeAttachmentErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, hub.ErrAttachmentNotFound), errors.Is(err, hub.ErrUploadNotFound):
		status = http.StatusNotFound
	case errors.Is(err, hub.ErrAttachmentTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, hub.ErrAttachmentCommitted), errors.Is(err, hub.ErrUploadOffsetInvalid):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
func (s *HTTPServer) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot attachments are private"})
		return
	}
	sessionID, limit := strings.TrimSpace(r.URL.Query().Get("sessionId")), 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.hub.ListBotAttachments(botID, sessionID, limit)
	if err != nil {
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": items})
}
func (s *HTTPServer) handleCheckAttachmentHash(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	var req struct {
		SHA256   string `json:"sha256"`
		Filename string `json:"filename"`
		Size     int64  `json:"size"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	res, err := s.hub.CheckInboundAttachmentByHash(r.Context(), botID, req.SHA256, req.Filename, req.Size)
	if err != nil {
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleDeleteStagedAttachment(w http.ResponseWriter, r *http.Request) {
	botID, attID := r.PathValue("id"), r.PathValue("attId")
	if err := s.hub.DeleteStagedAttachment(botID, attID); err != nil {
		if errors.Is(err, hub.ErrAttachmentNotFound) && s.tryForwardAttachmentToOrigin(w, r, botID, attID, http.MethodDelete, "/api/bots/"+url.PathEscape(botID)+"/attachments/"+url.PathEscape(attID)) {
			return
		}
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": attID})
}
func (s *HTTPServer) handleMaterializeAttachment(w http.ResponseWriter, r *http.Request) {
	botID, attID := r.PathValue("id"), r.PathValue("attId")
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot attachments are private"})
		return
	}
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if _, ok := s.hub.GetBot(botID); ok {
			if !s.requireCrossBotApproval(w, r, p, botID, "materialize_attachment", fmt.Sprintf("Materialize attachment on %q", botID), fmt.Sprintf("Bot %q requests permission to materialize attachment %q into bot %q workspace.", p.BotID, attID, botID), map[string]any{"attachmentId": attID}, true) {
				return
			}
		}
	}
	res, err := s.hub.MaterializeAttachmentByID(r.Context(), botID, attID)
	if err != nil {
		if errors.Is(err, hub.ErrAttachmentNotFound) && s.tryForwardAttachmentToOrigin(w, r, botID, attID, http.MethodPost, "/api/bots/"+url.PathEscape(botID)+"/attachments/"+url.PathEscape(attID)+"/materialize") {
			return
		}
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleInitChunkedUpload(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	var req struct {
		Filename string `json:"filename"`
		Size     int64  `json:"size"`
		SHA256   string `json:"sha256"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	sess, err := s.hub.InitChunkedUpload(botID, req.Filename, req.Size, req.SHA256)
	if err != nil {
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}
func (s *HTTPServer) handleAppendUploadChunk(w http.ResponseWriter, r *http.Request) {
	botID, uploadID := r.PathValue("id"), r.PathValue("uploadId")
	var offset int64
	if rawOff := strings.TrimSpace(r.URL.Query().Get("offset")); rawOff != "" {
		n, err := strconv.ParseInt(rawOff, 10, 64)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid offset"})
			return
		}
		offset = n
	} else if rawOff := strings.TrimSpace(r.Header.Get("X-Upload-Offset")); rawOff != "" {
		n, err := strconv.ParseInt(rawOff, 10, 64)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid offset"})
			return
		}
		offset = n
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	sess, err := s.hub.AppendUploadChunk(botID, uploadID, offset, r.Body)
	if err != nil {
		if errors.Is(err, hub.ErrUploadOffsetInvalid) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "receivedBytes": sess.ReceivedBytes})
			return
		}
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}
func (s *HTTPServer) handleCompleteChunkedUpload(w http.ResponseWriter, r *http.Request) {
	botID, uploadID := r.PathValue("id"), r.PathValue("uploadId")
	att, err := s.hub.CompleteChunkedUpload(r.Context(), botID, uploadID)
	if err != nil {
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, att)
}
func (s *HTTPServer) handleAbortChunkedUpload(w http.ResponseWriter, r *http.Request) {
	botID, uploadID := r.PathValue("id"), r.PathValue("uploadId")
	if err := s.hub.AbortChunkedUpload(botID, uploadID); err != nil {
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uploadId": uploadID})
}
