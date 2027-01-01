package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxBotMsgHTTPCacheEntries = 64

type statusResponse struct {
	Bots                []hub.BotStatus     `json:"bots"`
	Server              protocol.ServerInfo `json:"server"`
	BotPreviewsIncluded bool                `json:"botPreviewsIncluded"`
}
type botRosterResponse struct {
	Bots      []hub.BotRosterEntry `json:"bots"`
	Count     int                  `json:"count"`
	SelfBotID string               `json:"selfBotId,omitempty"`
}

func redactPrivateBotStatus(st hub.BotStatus) hub.BotStatus {
	return hub.BotStatus{
		ID:              st.ID,
		Name:            st.Name,
		Tag:             st.Tag,
		Description:     st.Description,
		Avatar:          st.Avatar,
		Color:           st.Color,
		IsPrimary:       st.IsPrimary,
		PrivateSessions: st.PrivateSessions,
	}
}

func (s *HTTPServer) handleListBots(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("view")), "roster") {
		bots := s.hub.BotRoster()
		resp := botRosterResponse{Bots: bots, Count: len(bots)}
		if p.Kind == principalScoped && p.BotID != "" {
			resp.SelfBotID = p.BotID
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	sts, err := s.hub.Status("")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if p.Kind == principalScoped {
		for i := range sts {
			if s.hub.IsPrivateFor(sts[i].ID, p.BotID) {
				sts[i] = redactPrivateBotStatus(sts[i])
			}
		}
	}
	sts = compactBotStatusPreviews(sts)
	writeJSON(w, http.StatusOK, statusResponse{Bots: sts, Server: s.serverInfoForRequest(r), BotPreviewsIncluded: true})
}
func (s *HTTPServer) handleCreateBot(w http.ResponseWriter, r *http.Request) {
	var req hub.CreateBotRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.IsChief {
		if !p.CanManageBots || p.TaskID != "" {
			writeForbidden(w, "chief_or_admin_required", "creating bots requires Chief (Primary Bot) or admin/owner privileges")
			return
		}
		if req.CoordinatorCanApprove != nil && *req.CoordinatorCanApprove && !p.CanApprove {
			writeForbidden(w, "approval_permission_required", "cannot grant coordinatorCanApprove without coordinator approval permission")
			return
		}
		if len(p.AllowedProjects) > 0 {
			if len(req.AllowedProjects) == 0 {
				req.AllowedProjects = config.CloneAllowedProjects(p.AllowedProjects)
			} else {
				for _, pid := range req.AllowedProjects {
					if !p.canAccessProject(pid) {
						writeForbidden(w, "project_scope_exceeded", "allowedProjects exceeds caller project scope")
						return
					}
				}
			}
			if pt := strings.TrimSpace(req.ProjectTarget); pt != "" {
				if pid, _ := config.ParseProjectTarget(pt); pid != "" && !p.canAccessProject(pid) {
					writeForbidden(w, "project_scope_exceeded", "projectTarget exceeds caller project scope")
					return
				}
			}
		}
	}
	if queryBool(r, "validate") {
		vctx, vcancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer vcancel()
		if err := s.hub.ValidateCreateBot(vctx, req, true); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	st, err := s.hub.CreateBot(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, st)
}
func (s *HTTPServer) handleBotDetail(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot details are private"})
		return
	}
	detail, err := s.hub.GetBotDetail(botID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if ifNoneMatch == etag {
		return true
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for part := range strings.SplitSeq(ifNoneMatch, ",") {
		if cand := strings.TrimSpace(part); cand == "*" || strings.TrimPrefix(cand, "W/") == target {
			return true
		}
	}
	return false
}
func formatMessagesETag(botID, epoch string, ver uint64, limit int) string {
	return formatMessagesETagWithRewrite(botID, epoch, ver, 0, limit)
}
func formatMessagesETagWithRewrite(botID, epoch string, ver, rewriteVer uint64, limit int) string {
	var buf [160]byte
	b := append(buf[:0], `"m-`...)
	b = append(b, botID...)
	b = append(b, '-')
	b = append(b, epoch...)
	b = append(b, '-')
	b = strconv.AppendUint(b, ver, 10)
	b = append(b, "-r"...)
	b = strconv.AppendUint(b, rewriteVer, 10)
	b = append(b, '-')
	b = strconv.AppendInt(b, int64(limit), 10)
	b = append(b, '"')
	return string(b)
}
func parseMessagesETagRewrite(ifNoneMatch, botID string) (epoch string, rewriteVer uint64, ok bool) {
	if ifNoneMatch == "" || botID == "" {
		return "", 0, false
	}
	prefix := `"m-` + botID + `-`
	for part := range strings.SplitSeq(ifNoneMatch, ",") {
		cand := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if !strings.HasPrefix(cand, prefix) || !strings.HasSuffix(cand, `"`) {
			continue
		}
		rest := cand[len(prefix) : len(cand)-1]
		lastDash := strings.LastIndexByte(rest, '-')
		if lastDash <= 0 {
			continue
		}
		rest = rest[:lastDash]
		rDash := strings.LastIndex(rest, "-r")
		if rDash <= 0 {
			continue
		}
		rv, err := strconv.ParseUint(rest[rDash+2:], 10, 64)
		if err != nil {
			continue
		}
		beforeR := rest[:rDash]
		verDash := strings.LastIndexByte(beforeR, '-')
		if verDash <= 0 {
			continue
		}
		return beforeR[:verDash], rv, true
	}
	return "", 0, false
}
func sliceMessagesAfterID(msgs []state.ChatMessage, afterID string) ([]state.ChatMessage, bool) {
	if afterID == "" {
		return nil, false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].ID == afterID {
			tail := msgs[i+1:]
			if tail == nil {
				tail = []state.ChatMessage{}
			}
			return tail, true
		}
	}
	return nil, false
}
type botMessagesResponse struct {
	Messages      []state.ChatMessage `json:"messages"`
	HasMoreBefore bool                `json:"hasMoreBefore"`
	HasMoreAfter  bool                `json:"hasMoreAfter"`
	OldestID      string              `json:"oldestId,omitempty"`
	NewestID      string              `json:"newestId,omitempty"`
}

type botMessagesDeltaResponse struct {
	Delta    bool                `json:"delta"`
	AfterID  string              `json:"afterId"`
	Messages []state.ChatMessage `json:"messages"`
}

func (s *HTTPServer) handleBotMessages(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot messages are private"})
		return
	}
	limit := 200
	hasExplicitLimit := false
	var afterID, beforeID, direction, aroundID string
	var aroundBefore, aroundAfter int
	if rawQ := r.URL.RawQuery; rawQ != "" {
		if lv := queryParamFast(rawQ, "limit"); lv != "" {
			if n, err := strconv.Atoi(lv); err == nil && n > 0 {
				limit = n
				hasExplicitLimit = true
			}
		}
		afterID = strings.TrimSpace(queryParamFast(rawQ, "afterId"))
		beforeID = strings.TrimSpace(queryParamFast(rawQ, "beforeId"))
		direction = strings.TrimSpace(queryParamFast(rawQ, "direction"))
		aroundID = strings.TrimSpace(queryParamFast(rawQ, "aroundId"))
		if bv := queryParamFast(rawQ, "before"); bv != "" {
			if n, err := strconv.Atoi(bv); err == nil && n > 0 {
				aroundBefore = n
			}
		}
		if av := queryParamFast(rawQ, "after"); av != "" {
			if n, err := strconv.Atoi(av); err == nil && n > 0 {
				aroundAfter = n
			}
		}
	}
	isCursorPage := aroundID != "" || beforeID != "" || (afterID != "" && strings.EqualFold(direction, "after"))
	if isCursorPage {
		pageLimit := 0
		if hasExplicitLimit {
			pageLimit = limit
		}
		page, err := s.hub.MessagesPage(botID, state.MessagePageOptions{
			Limit:     pageLimit,
			BeforeID:  beforeID,
			AfterID:   afterID,
			Direction: direction,
			AroundID:  aroundID,
			Before:    aroundBefore,
			After:     aroundAfter,
		})
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		w.Header()[canonicalHeaderCacheControl] = headerValNoCache
		writeJSON(w, http.StatusOK, page)
		return
	}
	epoch, ver, rewriteVer, err := s.hub.MessagesVersions(botID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	ckey := botMsgHTTPCacheKey{botID: botID, limit: limit}
	s.botMsgHTTPMu.Lock()
	ent, cached := s.botMsgHTTPCache[ckey]
	cacheHit := cached && ent.epoch == epoch && ent.ver == ver && ent.rewriteVer == rewriteVer && ent.etag != ""
	if cacheHit {
		s.botMsgHTTPSeq++
		ent.lastAccess = s.botMsgHTTPSeq
		s.botMsgHTTPCache[ckey] = ent
	}
	s.botMsgHTTPMu.Unlock()
	var etag string
	var etagVal []string
	if cacheHit {
		etag, etagVal = ent.etag, ent.etagVal
	} else {
		etag = formatMessagesETagWithRewrite(botID, epoch, ver, rewriteVer, limit)
		etagVal = []string{etag}
	}
	h := w.Header()
	h[canonicalHeaderETag] = etagVal
	h[canonicalHeaderCacheControl] = headerValNoCache
	var inm string
	if vals := r.Header[canonicalHeaderIfNoneMatch]; len(vals) > 0 {
		inm = vals[0]
	}
	if inm != "" && etagMatches(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if afterID != "" && inm != "" {
		if prevEpoch, prevRewrite, ok := parseMessagesETagRewrite(inm, botID); ok && prevEpoch == epoch && prevRewrite == rewriteVer {
			msgs, err := s.hub.Messages(botID, limit)
			if err != nil {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
				return
			}
			if tail, found := sliceMessagesAfterID(msgs, afterID); found {
				writeJSON(w, http.StatusOK, botMessagesDeltaResponse{Delta: true, AfterID: afterID, Messages: tail})
				return
			}
		}
	}
	if !cacheHit {
		page, err := s.hub.MessagesPage(botID, state.MessagePageOptions{Limit: limit})
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		p := jsonBufPool.Get().(*pooledJSONEncoder)
		p.buf.Reset()
		encErr := p.enc.Encode(botMessagesResponse{
			Messages:      page.Messages,
			HasMoreBefore: page.HasMoreBefore,
			HasMoreAfter:  page.HasMoreAfter,
			OldestID:      page.OldestID,
			NewestID:      page.NewestID,
		})
		if encErr != nil {
			if p.buf.Cap() <= maxPooledJSONBufCap {
				p.buf.Reset()
				jsonBufPool.Put(p)
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": encErr.Error()})
			return
		}
		rawBytes := make([]byte, p.buf.Len())
		copy(rawBytes, p.buf.Bytes())
		if p.buf.Cap() <= maxPooledJSONBufCap {
			p.buf.Reset()
			jsonBufPool.Put(p)
		}
		var gzBytes []byte
		if len(rawBytes) >= gzipMinBytes {
			var gzBuf bytes.Buffer
			gzBuf.Grow(len(rawBytes)/4 + 128)
			gzw := gzipWriterPool.Get().(*gzip.Writer)
			gzw.Reset(&gzBuf)
			_, _ = gzw.Write(rawBytes)
			_ = gzw.Close()
			gzw.Reset(io.Discard)
			gzipWriterPool.Put(gzw)
			gzBytes = gzBuf.Bytes()
		}
		ent = botMsgHTTPCacheEntry{
			epoch:       epoch,
			ver:         ver,
			rewriteVer:  rewriteVer,
			etag:        etag,
			etagVal:     etagVal,
			weakETagVal: []string{"W/" + etag},
			raw:         rawBytes,
			gz:          gzBytes,
		}
		if _, curVer, curRW, vErr := s.hub.MessagesVersions(botID); vErr == nil && curVer == ver && curRW == rewriteVer {
			s.botMsgHTTPMu.Lock()
			if s.botMsgHTTPCache == nil {
				s.botMsgHTTPCache = make(map[botMsgHTTPCacheKey]botMsgHTTPCacheEntry, 16)
			} else if _, exists := s.botMsgHTTPCache[ckey]; !exists && len(s.botMsgHTTPCache) >= maxBotMsgHTTPCacheEntries {
				var (
					lruKey    botMsgHTTPCacheKey
					lruAccess uint64
					found     bool
				)
				for k, cur := range s.botMsgHTTPCache {
					if !found || cur.lastAccess < lruAccess {
						lruKey, lruAccess, found = k, cur.lastAccess, true
					}
				}
				if found {
					delete(s.botMsgHTTPCache, lruKey)
				}
			}
			s.botMsgHTTPSeq++
			ent.lastAccess = s.botMsgHTTPSeq
			s.botMsgHTTPCache[ckey] = ent
			s.botMsgHTTPMu.Unlock()
		}
	}
	h[canonicalHeaderContentType] = headerValJSON
	if gw, ok := w.(*gzipResponseWriter); ok && len(ent.gz) > 0 && !gw.wroteHeader && len(h[canonicalHeaderContentEncoding]) == 0 {
		gw.wroteHeader, gw.decided = true, true
		addVaryAcceptEncoding(h)
		h[canonicalHeaderContentEncoding] = headerValGzip
		h[canonicalHeaderETag] = ent.weakETagVal
		gw.ResponseWriter.WriteHeader(http.StatusOK)
		_, _ = gw.ResponseWriter.Write(ent.gz)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ent.raw)
}
func (s *HTTPServer) handleBotCollabMessages(w http.ResponseWriter, r *http.Request) {
	botID, peerID := r.PathValue("id"), r.PathValue("peerId")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && (s.hub.IsPrivateFor(botID, p.BotID) || s.hub.IsPrivateFor(peerID, p.BotID)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot collaboration messages are private"})
		return
	}
	limit := 200
	if q := queryParamFast(r.URL.RawQuery, "limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			limit = n
		}
	}
	msgs, err := s.hub.CollabMessages(botID, peerID, limit)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

type outboundMessageReq struct {
	Text   string              `json:"text"`
	Images []hub.OutboundImage `json:"images,omitempty"`
	Files  []hub.OutboundFile  `json:"files,omitempty"`
}

func (s *HTTPServer) handleOutboundMessage(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot send outbound messages as another bot"})
		return
	}
	var req outboundMessageReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	var (
		msg state.ChatMessage
		err error
	)
	if p.Kind == principalScoped && strings.TrimSpace(p.TaskID) != "" {
		msg, err = s.hub.SendOutboundMessageForTask(botID, p.TaskID, req.Text, req.Images, req.Files...)
	} else if p.Kind == principalScoped && strings.EqualFold(strings.TrimSpace(p.Role), "watch_probe") {
		msg, err = s.hub.SendOutboundMessageDetached(botID, req.Text, req.Images, req.Files...)
	} else {
		msg, err = s.hub.SendOutboundMessage(botID, req.Text, req.Images, req.Files...)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrWorkspacePathBlocked) || errors.Is(err, hub.ErrSubBotOutboundForbidden) {
			status = http.StatusForbidden
		} else if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

type messageReq struct {
	Message       string                      `json:"message"`
	FromBotID     string                      `json:"fromBotId,omitempty"`
	FromTaskID    string                      `json:"fromTaskId,omitempty"`
	Hop           int                         `json:"hop,omitempty"`
	Source        string                      `json:"source,omitempty"`
	MediaIDs      []string                    `json:"mediaIds,omitempty"`
	Async         bool                        `json:"async,omitempty"`
	NotifyUser    bool                        `json:"notifyUser,omitempty"`
	Audience      string                      `json:"audience,omitempty"`
	Mode          string                      `json:"mode,omitempty"`
	ReplyDelivery string                      `json:"replyDelivery,omitempty"`
	TargetHostID  string                      `json:"targetHostId,omitempty"`
	ClientMsgID    string                      `json:"clientMsgId,omitempty"`
	ReplyTo        *state.MessageReplyTo       `json:"replyTo,omitempty"`
	ForwardedFrom  *state.MessageForwardedFrom `json:"forwardedFrom,omitempty"`
	TaskID         string                      `json:"taskId,omitempty"`
	Stage          *state.StageRef             `json:"stage,omitempty"`
	ModelFallback  *state.ModelFallbackInfo    `json:"modelFallback,omitempty"`
	InternalWakeup bool                        `json:"internalWakeup,omitempty"`
}

type forwardMessageReq struct {
	TargetBotID  string   `json:"targetBotId"`
	Note         string   `json:"note,omitempty"`
	MediaIDs     []string `json:"mediaIds,omitempty"`
	Source       string   `json:"source,omitempty"`
	Async        *bool    `json:"async,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	TargetHostID string   `json:"targetHostId,omitempty"`
	ClientMsgID  string   `json:"clientMsgId,omitempty"`
}

type forwardMessagesReq struct {
	MessageIDs   []string `json:"messageIds"`
	TargetBotID  string   `json:"targetBotId"`
	Note         string   `json:"note,omitempty"`
	MediaIDs     []string `json:"mediaIds,omitempty"`
	Source       string   `json:"source,omitempty"`
	Async        *bool    `json:"async,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	TargetHostID string   `json:"targetHostId,omitempty"`
	ClientMsgID  string   `json:"clientMsgId,omitempty"`
}

func runDetached[T any](h *hub.Hub, reqCtx, workCtx context.Context, fn func(context.Context) (T, error)) (res T, err error, disconnected bool) {
	type result struct {
		val T
		err error
	}
	done := make(chan result, 1)
	if run := func() {
		v, e := fn(workCtx)
		done <- result{val: v, err: e}
	}; h != nil {
		if !h.GoBackground(run) {
			var zero T
			return zero, hub.ErrHubClosed, false
		}
	} else {
		go run()
	}
	select {
	case out := <-done:
		return out.val, out.err, false
	case <-reqCtx.Done():
		var zero T
		return zero, nil, true
	}
}
func runDetachedWithTimeout[T any](h *hub.Hub, reqCtx, baseCtx context.Context, timeout time.Duration, fn func(context.Context) (T, error)) (T, error, bool) {
	return runDetached(
		h, reqCtx, baseCtx,
		func(ctx context.Context) (T, error) {
			tctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return fn(tctx)
		},
	)
}
func (s *HTTPServer) handleMessage(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	var req messageReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeDecodeMessageBodyErr(w, err)
		return
	}
	if strings.TrimSpace(req.Message) == "" && len(req.MediaIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "message or mediaIds is required", "code": "message_required"})
		return
	}
	if strings.TrimSpace(req.ClientMsgID) == "" {
		if idemKey := strings.TrimSpace(r.Header.Get(HeaderIdempotencyKey)); idemKey != "" {
			req.ClientMsgID = idemKey
		}
	}
	clientMsgID, err := hub.NormalizeClientMsgID(req.ClientMsgID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	req.ClientMsgID = clientMsgID
	callerTaskID := strings.TrimSpace(req.FromTaskID)
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && p.BotID != "" {
		if req.FromBotID = p.BotID; p.TaskID != "" {
			callerTaskID = p.TaskID
		}
	} else if p.IsChief && p.BotID != "" && strings.TrimSpace(req.FromBotID) == "" {
		req.FromBotID = p.BotID
	}
	if req.FromBotID != "" {
		if p.Kind == principalScoped || s.hub.HasActiveCallerHop(req.FromBotID, callerTaskID) {
			req.Hop = 0
		}
		workCtx := s.hub.TurnContext()
		if callerTaskID != "" {
			workCtx = hub.WithCallerTaskID(workCtx, callerTaskID)
		}
		msgOpts := hub.MessageBotOptions{NotifyUser: req.NotifyUser, Audience: req.Audience, ReplyDelivery: req.ReplyDelivery, ClientMsgID: req.ClientMsgID}
		if strings.EqualFold(strings.TrimSpace(req.Mode), hub.DeliveryModeSteer) {
			receipt, err := s.hub.MessageBotSteerWithOptions(workCtx, req.FromBotID, botID, req.Message, req.Hop, msgOpts)
			if err != nil {
				if errors.Is(err, hub.ErrHubDraining) {
					writeHubErr(w, err)
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			payload := map[string]any{"async": true, "accepted": true, "appliedMode": receipt.AppliedMode, "targetLoad": s.hub.BotLoadHealthSnapshot(botID)}
			if receipt.MessageID != "" {
				payload["messageId"] = receipt.MessageID
			}
			if receipt.QueueItemID != 0 {
				payload["queueItemId"] = receipt.QueueItemID
			}
			writeJSON(w, http.StatusAccepted, payload)
			return
		}
		if req.Async {
			task, err := s.hub.MessageBotAsyncWithOptions(workCtx, req.FromBotID, botID, req.Message, req.Hop, msgOpts)
			if err != nil {
				if errors.Is(err, hub.ErrHubDraining) {
					writeHubErr(w, err)
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"async": true, "task": task, "targetLoad": s.hub.BotLoadHealthSnapshot(botID)})
			return
		}
		res, err, disconnected := runDetached(s.hub, r.Context(), workCtx, func(ctx context.Context) (*harness.TurnResult, error) {
			return s.hub.MessageBotWithOptions(ctx, req.FromBotID, botID, req.Message, req.Hop, msgOpts)
		})
		if disconnected {
			return
		}
		if err != nil {
			if errors.Is(err, hub.ErrHubDraining) {
				writeHubErr(w, err)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		loadSnap := s.hub.BotLoadHealthSnapshot(botID)
		writeJSON(w, http.StatusOK, struct {
			*harness.TurnResult
			TargetLoad hub.BotLoadHealth `json:"targetLoad"`
		}{TurnResult: res, TargetLoad: loadSnap})
		return
	}
	src := req.Source
	if src = cmp.Or(src, "web"); strings.TrimSpace(src) == "auto_compact" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source"})
		return
	}
	req.Source = src
	forwarded, placementOutcome := s.tryForwardWarmBotMessageWithOutcome(w, r, botID, req)
	if forwarded {
		return
	}
	opts := hub.SendOptions{
		Source:           src,
		MediaIDs:         req.MediaIDs,
		DeliveryMode:     req.Mode,
		ClientMsgID:      req.ClientMsgID,
		ReplyTo:          req.ReplyTo,
		ForwardedFrom:    req.ForwardedFrom,
		SkipWarmRoute:    true,
		PlacementOutcome: placementOutcome,
	}
	trustedPeerInternalWake := req.InternalWakeup && isPeerForwardedRequest(r) && canPrincipalProxyPeer(p)
	if trustedPeerInternalWake {
		opts.Hop = req.Hop
		opts.TaskID = strings.TrimSpace(req.TaskID)
		opts.Stage = req.Stage
		opts.ModelFallback = state.CloneModelFallbackInfo(req.ModelFallback)
	}
	if req.Async {
		var (
			res      *harness.TurnResult
			receipt  hub.SendReceipt
			accepted bool
			err      error
		)
		if trustedPeerInternalWake {
			receipt, err = s.hub.SendAsyncWithReceipt(botID, req.Message, opts)
			accepted = err == nil
		} else {
			res, receipt, accepted, err = s.hub.HandleInputAsyncWithReceipt(botID, req.Message, opts)
		}
		if err != nil {
			if errors.Is(err, hub.ErrHubDraining) {
				writeHubErr(w, err)
				return
			}
			if errors.Is(err, hub.ErrAttachmentExpired) {
				writeAttachmentErr(w, err)
				return
			}
			status, code := http.StatusBadRequest, ""
			if errors.Is(err, hub.ErrBotNotFound) {
				status, code = http.StatusNotFound, "bot_not_found"
			} else if errors.Is(err, hub.ErrBotQueueFull) {
				status, code = http.StatusTooManyRequests, "bot_queue_full"
			} else if errors.Is(err, hub.ErrInvalidClientMsgID) {
				code = "invalid_client_msg_id"
			}
			payload := map[string]any{"error": err.Error()}
			if code != "" {
				payload["code"] = code
			}
			writeJSON(w, status, payload)
			return
		}
		if accepted {
			payload := map[string]any{"async": true, "accepted": true}
			if receipt.MessageID != "" {
				payload["messageId"] = receipt.MessageID
			}
			if cid := cmp.Or(receipt.ClientMsgID, req.ClientMsgID); cid != "" {
				payload["clientMsgId"] = cid
			}
			if receipt.AppliedMode != "" {
				payload["appliedMode"] = receipt.AppliedMode
			}
			if receipt.QueueItemID != 0 {
				payload["queueItemId"] = receipt.QueueItemID
			}
			if receipt.Deduplicated {
				payload["deduplicated"] = true
			}
			writeJSON(w, http.StatusAccepted, payload)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	res, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*harness.TurnResult, error) {
		if trustedPeerInternalWake {
			return s.hub.Send(ctx, botID, req.Message, opts)
		}
		return s.hub.HandleInput(ctx, botID, req.Message, opts)
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrHubDraining) {
			writeHubErr(w, err)
			return
		}
		if errors.Is(err, hub.ErrAttachmentExpired) {
			writeAttachmentErr(w, err)
			return
		}
		status, code := http.StatusBadGateway, ""
		if errors.Is(err, hub.ErrBotNotFound) {
			status, code = http.StatusNotFound, "bot_not_found"
		} else if errors.Is(err, hub.ErrInvalidClientMsgID) {
			status, code = http.StatusBadRequest, "invalid_client_msg_id"
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, status, payload)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func isForbiddenForwardSource(src string) bool {
	s := strings.TrimSpace(src)
	if s == "" {
		return false
	}
	return hub.IsInternalSystemWakeupSource(hub.SendOptions{Source: s})
}

func (s *HTTPServer) writePrepareForwardErr(w http.ResponseWriter, err error) {
	if errors.Is(err, hub.ErrAttachmentExpired) {
		writeAttachmentErr(w, err)
		return
	}
	status := http.StatusBadRequest
	code := ""
	switch {
	case errors.Is(err, hub.ErrBotNotFound):
		status, code = http.StatusNotFound, "bot_not_found"
	case errors.Is(err, hub.ErrMessageNotFound):
		status, code = http.StatusNotFound, "message_not_found"
	case errors.Is(err, hub.ErrMessageNotForwardable):
		status, code = http.StatusBadRequest, "message_not_forwardable"
	case errors.Is(err, hub.ErrForwardSameBot):
		status, code = http.StatusBadRequest, "forward_same_bot"
	case errors.Is(err, hub.ErrForwardAttachmentNotFound):
		status, code = http.StatusGone, "attachment_unavailable"
	case errors.Is(err, hub.ErrInvalidClientMsgID):
		status, code = http.StatusBadRequest, "invalid_client_msg_id"
	case errors.Is(err, hub.ErrMergedForwardLimit):
		status, code = http.StatusBadRequest, "forward_limit_exceeded"
	}
	payload := map[string]any{"error": err.Error()}
	if code != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}

func (s *HTTPServer) executePreparedForwardHTTP(w http.ResponseWriter, r *http.Request, targetBotID, targetHostID string, asyncMode bool, prep *hub.PreparedForwardMessage) {
	warmReq := messageReq{
		Message:       prep.DisplayText,
		Source:        prep.Source,
		MediaIDs:      prep.MediaIDs,
		Async:         asyncMode,
		Mode:          prep.Mode,
		TargetHostID:  targetHostID,
		ClientMsgID:   prep.ClientMsgID,
		ForwardedFrom: prep.ForwardedFrom,
	}
	if s.tryForwardWarmBotMessage(w, r, targetBotID, warmReq) {
		prep.CleanupStaged(s.hub)
		return
	}
	if asyncMode {
		res, receipt, accepted, err := s.hub.ExecutePreparedForwardAsync(prep)
		if err != nil {
			if errors.Is(err, hub.ErrHubDraining) {
				writeHubErr(w, err)
				return
			}
			if errors.Is(err, hub.ErrAttachmentExpired) {
				writeAttachmentErr(w, err)
				return
			}
			status, code := http.StatusBadRequest, ""
			if errors.Is(err, hub.ErrBotNotFound) {
				status, code = http.StatusNotFound, "bot_not_found"
			} else if errors.Is(err, hub.ErrBotQueueFull) {
				status, code = http.StatusTooManyRequests, "bot_queue_full"
			} else if errors.Is(err, hub.ErrInvalidClientMsgID) {
				code = "invalid_client_msg_id"
			}
			payload := map[string]any{"error": err.Error()}
			if code != "" {
				payload["code"] = code
			}
			writeJSON(w, status, payload)
			return
		}
		if accepted {
			payload := map[string]any{
				"ok":            true,
				"async":         true,
				"accepted":      true,
				"targetBotId":   targetBotID,
				"forwardedFrom": prep.ForwardedFrom,
				"mediaCount":    len(prep.MediaIDs),
			}
			if receipt.MessageID != "" {
				payload["messageId"] = receipt.MessageID
			}
			if cid := cmp.Or(receipt.ClientMsgID, prep.ClientMsgID); cid != "" {
				payload["clientMsgId"] = cid
			}
			if receipt.AppliedMode != "" {
				payload["appliedMode"] = receipt.AppliedMode
			}
			if receipt.QueueItemID != 0 {
				payload["queueItemId"] = receipt.QueueItemID
			}
			if receipt.Deduplicated {
				payload["deduplicated"] = true
			}
			writeJSON(w, http.StatusAccepted, payload)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"targetBotId":   targetBotID,
			"forwardedFrom": prep.ForwardedFrom,
			"mediaCount":    len(prep.MediaIDs),
			"result":        res,
		})
		return
	}
	res, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*harness.TurnResult, error) {
		return s.hub.ExecutePreparedForward(ctx, prep)
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrHubDraining) {
			writeHubErr(w, err)
			return
		}
		if errors.Is(err, hub.ErrAttachmentExpired) {
			writeAttachmentErr(w, err)
			return
		}
		status := http.StatusBadGateway
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"targetBotId":   targetBotID,
		"forwardedFrom": prep.ForwardedFrom,
		"mediaCount":    len(prep.MediaIDs),
		"result":        res,
	})
}

func (s *HTTPServer) handleForwardMessage(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.Kind == principalExternalAgent {
		writeForbidden(w, "forward_forbidden", "message forwarding requires user authorization")
		return
	}
	sourceBotID := strings.TrimSpace(r.PathValue("id"))
	msgID := strings.TrimSpace(r.PathValue("msgId"))
	var req forwardMessageReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	targetBotID := strings.TrimSpace(req.TargetBotID)
	if targetBotID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetBotId is required"})
		return
	}
	src := cmp.Or(strings.TrimSpace(req.Source), "web")
	if isForbiddenForwardSource(src) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source"})
		return
	}
	if strings.TrimSpace(req.ClientMsgID) == "" {
		if idemKey := strings.TrimSpace(r.Header.Get(HeaderIdempotencyKey)); idemKey != "" {
			req.ClientMsgID = idemKey
		}
	}
	asyncMode := true
	if req.Async != nil {
		asyncMode = *req.Async
	}
	prep, err := s.hub.PrepareForwardMessage(r.Context(), hub.ForwardMessageRequest{
		SourceBotID: sourceBotID,
		MessageID:   msgID,
		TargetBotID: targetBotID,
		Note:        req.Note,
		MediaIDs:    req.MediaIDs,
		Source:      src,
		Mode:        req.Mode,
		ClientMsgID: req.ClientMsgID,
	})
	if err != nil {
		s.writePrepareForwardErr(w, err)
		return
	}
	s.executePreparedForwardHTTP(w, r, targetBotID, req.TargetHostID, asyncMode, prep)
}

func (s *HTTPServer) handleForwardMessages(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped || p.Kind == principalExternalAgent {
		writeForbidden(w, "forward_forbidden", "message forwarding requires user authorization")
		return
	}
	sourceBotID := strings.TrimSpace(r.PathValue("id"))
	var req forwardMessagesReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	targetBotID := strings.TrimSpace(req.TargetBotID)
	if targetBotID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetBotId is required"})
		return
	}
	if len(req.MessageIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "messageIds is required"})
		return
	}
	src := cmp.Or(strings.TrimSpace(req.Source), "web")
	if isForbiddenForwardSource(src) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source"})
		return
	}
	if strings.TrimSpace(req.ClientMsgID) == "" {
		if idemKey := strings.TrimSpace(r.Header.Get(HeaderIdempotencyKey)); idemKey != "" {
			req.ClientMsgID = idemKey
		}
	}
	asyncMode := true
	if req.Async != nil {
		asyncMode = *req.Async
	}
	prep, err := s.hub.PrepareMergedForwardMessage(r.Context(), hub.ForwardMessagesRequest{
		SourceBotID: sourceBotID,
		MessageIDs:  req.MessageIDs,
		TargetBotID: targetBotID,
		Note:        req.Note,
		MediaIDs:    req.MediaIDs,
		Source:      src,
		Mode:        req.Mode,
		ClientMsgID: req.ClientMsgID,
	})
	if err != nil {
		s.writePrepareForwardErr(w, err)
		return
	}
	s.executePreparedForwardHTTP(w, r, targetBotID, req.TargetHostID, asyncMode, prep)
}
func (s *HTTPServer) handleBotCommands(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot commands are private"})
		return
	}
	cmds, etag, err := s.hub.ListBotCommandsWithETag(r.Context(), botID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if cmds == nil {
		cmds = []harness.SlashCommand{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": cmds})
}
func (s *HTTPServer) handleBotMentions(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workspace mentions are private"})
		return
	}
	q, limit := r.URL.Query().Get("q"), 30
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	items, err := s.hub.ListBotMentions(r.Context(), botID, q, limit)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = []hub.MentionCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *HTTPServer) handleValidateBot(w http.ResponseWriter, r *http.Request) {
	var upd hub.BotUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&upd); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	botID, strict := r.PathValue("id"), queryBool(r, "strict")
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && s.hub.IsPrivateFor(botID, p.BotID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot validate a private bot"})
		return
	}
	vctx, vcancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer vcancel()
	preview, err := s.hub.ValidateBotUpdate(vctx, botID, upd, strict)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, preview)
}
func summarizeBotUpdateFields(upd hub.BotUpdate) []string {
	var buf [28]string
	n := 0
	if upd.AllowedProjects != nil {
		buf[n] = "allowedProjects"
		n++
	}
	if upd.Avatar != nil {
		buf[n] = "avatar"
		n++
	}
	if upd.BrowserMode != nil {
		buf[n] = "browserMode"
		n++
	}
	if upd.ClearCoordinatorCanApprove {
		buf[n] = "clearCoordinatorCanApprove"
		n++
	}
	if upd.ClearSessionContext {
		buf[n] = "clearSessionContext"
		n++
	}
	if upd.Color != nil {
		buf[n] = "color"
		n++
	}
	if upd.CoordinatorCanApprove != nil {
		buf[n] = "coordinatorCanApprove"
		n++
	}
	if upd.Description != nil {
		buf[n] = "description"
		n++
	}
	if upd.DesktopTarget != nil {
		buf[n] = "desktopTarget"
		n++
	}
	if upd.EnvRefs != nil {
		buf[n] = "envRefs"
		n++
	}
	if upd.Harness != nil {
		buf[n] = "harness"
		n++
	}
	if upd.Instructions != nil {
		buf[n] = "instructions"
		n++
	}
	if upd.Model != nil {
		buf[n] = "model"
		n++
	}
	if upd.ModelOptions != nil {
		buf[n] = "modelOptions"
		n++
	}
	if upd.Name != nil {
		buf[n] = "name"
		n++
	}
	if upd.PermissionMode != nil {
		buf[n] = "permissionMode"
		n++
	}
	if upd.PrivateSessions != nil {
		buf[n] = "privateSessions"
		n++
	}
	if upd.ProjectTarget != nil {
		buf[n] = "projectTarget"
		n++
	}
	if upd.RequiresBins != nil {
		buf[n] = "requiresBins"
		n++
	}
	if upd.SessionContext != nil {
		buf[n] = "sessionContext"
		n++
	}
	if upd.SetupCommand != nil {
		buf[n] = "setupCommand"
		n++
	}
	if upd.SubagentHarness != nil {
		buf[n] = "subagentHarness"
		n++
	}
	if upd.SubagentModel != nil {
		buf[n] = "subagentModel"
		n++
	}
	if upd.Tag != nil {
		buf[n] = "tag"
		n++
	}
	if upd.WorkspaceSandbox != nil {
		buf[n] = "workspaceSandbox"
		n++
	}
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, buf[:n])
	return out
}
func (s *HTTPServer) handleUpdateBot(w http.ResponseWriter, r *http.Request) {
	var upd hub.BotUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&upd); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	botID := r.PathValue("id")
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped || p.IsChief {
		if p.TaskID != "" || p.BotID == "" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "updating bots is restricted to coordinator sessions"})
			return
		}
		if !p.IsChief {
			if targetBot, ok := s.hub.GetBot(botID); ok && targetBot.PrivateSessions && botID != p.BotID {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot modify a private bot"})
				return
			}
		}
		if (upd.CoordinatorCanApprove != nil && *upd.CoordinatorCanApprove && !p.CanApprove) || (upd.ClearCoordinatorCanApprove && s.hub.CoordinatorCanApprove() && !p.CanApprove) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot grant coordinatorCanApprove without coordinator approval permission"})
			return
		}
		if len(p.AllowedProjects) > 0 {
			if upd.AllowedProjects != nil {
				if len(upd.AllowedProjects) == 0 {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot clear allowedProjects outside caller project scope"})
					return
				}
				for _, pid := range upd.AllowedProjects {
					if !p.canAccessProject(pid) {
						writeJSON(w, http.StatusForbidden, map[string]any{"error": "allowedProjects exceeds caller project scope"})
						return
					}
				}
			}
			if upd.ProjectTarget != nil {
				if pt := strings.TrimSpace(*upd.ProjectTarget); pt != "" {
					if pid, _ := config.ParseProjectTarget(pt); pid != "" && !p.canAccessProject(pid) {
						writeJSON(w, http.StatusForbidden, map[string]any{"error": "projectTarget exceeds caller project scope"})
						return
					}
				}
			}
		}
	}
	validate, dryRun := queryBool(r, "validate"), queryBool(r, "dryRun")
	if validate || dryRun {
		vctx, vcancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer vcancel()
		preview, err := s.hub.ValidateBotUpdate(vctx, botID, upd, validate)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, hub.ErrBotNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		if dryRun {
			writeJSON(w, http.StatusOK, preview)
			return
		}
	}
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if targetBot, ok := s.hub.GetBot(botID); ok {
			fields := summarizeBotUpdateFields(upd)
			targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
			summary := fmt.Sprintf("Bot %q requests permission to update settings on bot %q.", p.BotID, targetName)
			if len(fields) > 0 {
				summary = fmt.Sprintf("Bot %q requests permission to update settings (%s) on bot %q.", p.BotID, strings.Join(fields, ", "), targetName)
			}
			if !s.requireCrossBotApproval(w, r, p, botID, "update_bot", fmt.Sprintf("Update bot %q", targetName), summary, map[string]any{"fields": fields}, true) {
				return
			}
		}
	}
	st, err := s.hub.UpdateBot(botID, upd)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	botID, actor := r.PathValue("id"), "admin"
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if !p.CanManageBots || p.TaskID != "" {
			writeForbidden(w, "chief_or_admin_required", "deleting bots requires Chief (Primary Bot) or admin/owner privileges")
			return
		}
		if targetBot, ok := s.hub.GetBot(botID); ok {
			if targetBot.PrivateSessions && botID != p.BotID {
				writeForbidden(w, "private_bot_forbidden", "cannot delete a private bot with a non-Chief scoped token")
				return
			}
			if botID != p.BotID && !s.hub.IsPrimaryBot(botID) {
				targetName := cmp.Or(strings.TrimSpace(targetBot.Name), botID)
				if !s.requireCrossBotApproval(w, r, p, botID, "delete_bot", fmt.Sprintf("Delete bot %q", targetName), fmt.Sprintf("Bot %q requests permission to move bot %q to trash.", p.BotID, targetName), nil, false) {
					return
				}
			}
		}
		if p.BotID != "" {
			actor = "bot:" + p.BotID
		}
	} else if p.IsChief && p.BotID != "" {
		actor = "bot:" + p.BotID
	}
	if err := s.hub.DeleteBotWithActor(botID, actor); err != nil {
		status, code := http.StatusBadRequest, ""
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, hub.ErrCannotDeletePrimaryBot) {
			code = "cannot_delete_primary_bot"
		}
		resp := map[string]any{"error": err.Error()}
		if code != "" {
			resp["code"] = code
		}
		writeJSON(w, status, resp)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "trashed": true, "retentionDays": 7})
}
func (s *HTTPServer) handleListTrashedBots(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped && (!p.CanManageBots || p.TaskID != "") {
		writeForbidden(w, "chief_or_admin_required", "listing bot trash requires Chief (Primary Bot) or admin/owner privileges")
		return
	}
	items, err := s.hub.ListTrashedBots()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if p.Kind == principalScoped {
		filtered := make([]hub.TrashedBotSummary, 0, len(items))
		for _, item := range items {
			if item.PrivateSessions && item.ID != p.BotID {
				continue
			}
			filtered = append(filtered, item)
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"bots": items, "retentionDays": 7})
}
func (s *HTTPServer) handleRestoreTrashedBot(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if !p.CanManageBots || p.TaskID != "" {
			writeForbidden(w, "chief_or_admin_required", "restoring trashed bots requires Chief (Primary Bot) or admin/owner privileges")
			return
		}
		if sum, _, ok, err := s.hub.GetTrashedBot(botID); err == nil && ok {
			if sum.PrivateSessions && botID != p.BotID {
				writeForbidden(w, "private_bot_forbidden", "cannot restore a private bot with a non-Chief scoped token")
				return
			}
			if botID != p.BotID {
				targetName := cmp.Or(strings.TrimSpace(sum.Name), botID)
				if !s.requireCrossBotApproval(w, r, p, botID, "restore_bot", fmt.Sprintf("Restore bot %q", targetName), fmt.Sprintf("Bot %q requests permission to restore bot %q from trash.", p.BotID, targetName), nil, false) {
					return
				}
			}
		}
	}
	st, err := s.hub.RestoreTrashedBot(botID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrTrashedBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handlePurgeTrashedBot(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeForbidden(w, "chief_or_admin_required", "permanently deleting trashed bots requires Chief (Primary Bot) or admin/owner privileges")
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if err := s.hub.PurgeTrashedBot(botID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrTrashedBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "purged": true})
}
func (s *HTTPServer) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, "/api/bots/"+url.PathEscape(botID)+"/interrupt", nil) {
		return
	}
	ok, err := s.hub.Interrupt(botID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"interrupted": ok})
}
func (s *HTTPServer) handleClearComposerPrediction(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped token cannot clear another bot's composer prediction"})
		return
	}
	epoch, err := s.hub.DismissComposerPrediction(botID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "botId": botID, "epoch": epoch})
}
func (s *HTTPServer) handleTriggerComposerPrediction(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped token cannot trigger another bot's composer prediction"})
		return
	}
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if isPeerForwardedRequest(r) {
		if target, err := s.hub.ResolveBackgroundModelTarget(botID, nil); err == nil && target.Configured && target.Provider == config.BackgroundModelProviderHarness && strings.TrimSpace(target.Harness) != "" {
			if installed, ready := s.hub.LocalBackgroundHarnessReady(r.Context(), target.Harness); !installed || !ready {
				writeJSON(w, http.StatusOK, hub.ComposerPredictionTriggerResult{Status: "skipped", Reason: "harness_unavailable"})
				return
			}
		}
	} else {
		pf, err := s.hub.PreflightComposerPrediction(botID, req.SessionID)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, hub.ErrBotNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]any{"error": err.Error()})
			return
		}
		if pf.Done {
			writeJSON(w, http.StatusOK, pf.Result)
			return
		}
		if fwdRes, handled := s.tryForwardComposerPredictionTrigger(r.Context(), r, botID, req.SessionID, pf); handled {
			writeJSON(w, http.StatusOK, fwdRes)
			return
		}
	}
	res, err := s.hub.TriggerComposerPrediction(botID, req.SessionID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) ensureBotQueueAccess(w http.ResponseWriter, r *http.Request, botID string) bool {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped token cannot manage another bot's queue"})
		return false
	}
	return true
}
func (s *HTTPServer) handleBotQueueDelete(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if !s.ensureBotQueueAccess(w, r, botID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodDelete, fmt.Sprintf("/api/bots/%s/queue/%d", url.PathEscape(botID), itemID), nil) {
		return
	}
	if err := s.hub.DeleteBotQueueItem(botID, itemID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrBotNotFound) || errors.Is(err, hub.ErrQueueItemNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleBotQueueUpdate(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if !s.ensureBotQueueAccess(w, r, botID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeDecodeMessageBodyErr(w, err)
		return
	}
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPatch, fmt.Sprintf("/api/bots/%s/queue/%d", url.PathEscape(botID), itemID), body) {
		return
	}
	item, err := s.hub.UpdateBotQueueItem(botID, itemID, body.Text)
	if err != nil {
		status, code := http.StatusBadRequest, ""
		if errors.Is(err, hub.ErrBotNotFound) || errors.Is(err, hub.ErrQueueItemNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, hub.ErrQueueItemNotEditable) {
			status, code = http.StatusForbidden, "queue_item_not_editable"
		}
		resp := map[string]any{"error": err.Error()}
		if code != "" {
			resp["code"] = code
		}
		writeJSON(w, status, resp)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}
func (s *HTTPServer) handleBotQueueSteer(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if !s.ensureBotQueueAccess(w, r, botID) {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid queue item id"})
		return
	}
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, fmt.Sprintf("/api/bots/%s/queue/%d/steer", url.PathEscape(botID), itemID), nil) {
		return
	}
	receipt, err := s.hub.SteerBotQueueItem(r.Context(), botID, itemID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrBotNotFound) || errors.Is(err, hub.ErrQueueItemNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	payload := map[string]any{"ok": true, "appliedMode": receipt.AppliedMode}
	if receipt.MessageID != "" {
		payload["messageId"] = receipt.MessageID
	}
	if receipt.QueueItemID != 0 {
		payload["queueItemId"] = receipt.QueueItemID
	}
	writeJSON(w, http.StatusOK, payload)
}
func (s *HTTPServer) handleBotQueueResume(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if !s.ensureBotQueueAccess(w, r, botID) {
		return
	}
	if s.tryForwardRemoteLiveBotControl(w, r, botID, http.MethodPost, fmt.Sprintf("/api/bots/%s/queue/resume", url.PathEscape(botID)), nil) {
		return
	}
	if err := s.hub.ResumeBotQueue(botID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleWebhook(w http.ResponseWriter, r *http.Request) {
	expectedSecret := s.webhookSecret()
	if expectedSecret == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "webhook secret must be configured before accepting webhook requests", "code": "webhook_secret_required"})
		return
	}
	got := r.Header.Get("X-Webhook-Secret")
	if got == "" {
		got = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(expectedSecret)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid webhook secret"})
		return
	}
	botID := r.PathValue("id")
	var payload map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}
	pretty, _ := json.MarshalIndent(payload, "", "  ")
	prompt := fmt.Sprintf("[Webhook Event]\n```json\n%s\n```", string(pretty))
	res, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*harness.TurnResult, error) {
		return s.hub.Send(ctx, botID, prompt, hub.SendOptions{Source: "webhook"})
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrHubDraining) {
			writeHubErr(w, err)
			return
		}
		status := http.StatusBadGateway
		if errors.Is(err, hub.ErrBotNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
