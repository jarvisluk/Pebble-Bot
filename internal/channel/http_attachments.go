package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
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

func classifyAttachmentHTTPStatus(err error) (int, string, string) {
	if err == nil {
		return http.StatusOK, "", ""
	}
	var maxBytesErr *http.MaxBytesError
	switch {
	case errors.Is(err, hub.ErrBotNotFound):
		return http.StatusNotFound, "bot_not_found", err.Error()
	case errors.Is(err, hub.ErrAttachmentNotFound):
		return http.StatusNotFound, "attachment_not_found", err.Error()
	case errors.Is(err, hub.ErrAttachmentExpired):
		return http.StatusGone, protocol.ErrCodeAttachmentExpired, err.Error()
	case errors.Is(err, hub.ErrUploadNotFound):
		return http.StatusNotFound, "upload_not_found", err.Error()
	case errors.Is(err, hub.ErrAttachmentTooLarge), errors.As(err, &maxBytesErr):
		return http.StatusRequestEntityTooLarge, "attachment_too_large", "attachment exceeds maximum allowed size"
	case errors.Is(err, hub.ErrAttachmentCommitted):
		return http.StatusConflict, "attachment_committed", err.Error()
	case errors.Is(err, hub.ErrUploadOffsetInvalid):
		return http.StatusConflict, "upload_offset_mismatch", err.Error()
	case errors.Is(err, hub.ErrUploadHashMismatch):
		return http.StatusConflict, "upload_hash_mismatch", err.Error()
	case errors.Is(err, hub.ErrAttachmentStorageFailed):
		return http.StatusInternalServerError, "attachment_storage_failed", "failed to persist attachment"
	case errors.Is(err, hub.ErrUploadTimeout), isReadTimeoutErr(err):
		return http.StatusRequestTimeout, "upload_timeout", "upload timed out while receiving file data; please retry"
	case errors.Is(err, hub.ErrUploadInterrupted), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, context.Canceled), errors.Is(err, net.ErrClosed), errors.Is(err, http.ErrBodyReadAfterClose):
		return http.StatusRequestTimeout, "upload_interrupted", "upload connection interrupted before completion; please retry"
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "no recent network activity") || strings.Contains(lower, "deadline exceeded") {
		return http.StatusRequestTimeout, "upload_timeout", "upload timed out while receiving file data; please retry"
	}
	if strings.Contains(lower, "unexpected eof") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "broken pipe") || strings.Contains(lower, "stream reset") || strings.Contains(lower, "stream canceled") || strings.Contains(lower, "stream closed") || strings.Contains(lower, "canceled by remote") {
		return http.StatusRequestTimeout, "upload_interrupted", "upload connection interrupted before completion; please retry"
	}
	return http.StatusBadRequest, "upload_invalid", err.Error()
}

func requestTransportLabel(r *http.Request) string {
	if r == nil {
		return "direct"
	}
	if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok {
		if pm.Scheme != "" && pm.TransportClass != "" {
			return pm.Scheme + "/" + string(pm.TransportClass)
		}
		if pm.Scheme != "" {
			return pm.Scheme
		}
	}
	return "direct"
}

func writeAttachmentErr(w http.ResponseWriter, err error) {
	status, code, msg := classifyAttachmentHTTPStatus(err)
	payload := map[string]any{"error": msg}
	if code != "" {
		payload["code"] = code
	}
	var expErr *hub.AttachmentExpiredError
	if errors.As(err, &expErr) && len(expErr.MissingIDs) > 0 {
		payload["missingMediaIds"] = expErr.MissingIDs
	}
	writeJSON(w, status, payload)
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
	sess, err := s.hub.AppendUploadChunkWithLength(botID, uploadID, offset, r.ContentLength, r.Body)
	if err != nil {
		if errors.Is(err, hub.ErrUploadOffsetInvalid) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "upload_offset_mismatch", "receivedBytes": sess.ReceivedBytes})
			return
		}
		status, code, _ := classifyAttachmentHTTPStatus(err)
		log.Printf("[attach-upload] chunk append failed bot=%s upload=%s offset=%d contentLen=%d transport=%s status=%d code=%s err=%v", botID, uploadID, offset, r.ContentLength, requestTransportLabel(r), status, code, err)
		writeAttachmentErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}
func (s *HTTPServer) handleCompleteChunkedUpload(w http.ResponseWriter, r *http.Request) {
	botID, uploadID := r.PathValue("id"), r.PathValue("uploadId")
	att, err := s.hub.CompleteChunkedUpload(r.Context(), botID, uploadID)
	if err != nil {
		status, code, _ := classifyAttachmentHTTPStatus(err)
		log.Printf("[attach-upload] chunk complete failed bot=%s upload=%s transport=%s status=%d code=%s err=%v", botID, uploadID, requestTransportLabel(r), status, code, err)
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
