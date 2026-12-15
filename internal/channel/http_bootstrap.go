package channel

import (
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var bootstrapSubHandlerTimeout = 300 * time.Millisecond

type rawJSONCapture struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func newRawJSONCapture() *rawJSONCapture {
	return &rawJSONCapture{header: make(http.Header)}
}

func (c *rawJSONCapture) Header() http.Header         { return c.header }
func (c *rawJSONCapture) WriteHeader(code int)        { c.status = code }
func (c *rawJSONCapture) Write(p []byte) (int, error) { return c.buf.Write(p) }

func captureSubHandlerJSON(fn func(http.ResponseWriter, *http.Request), baseReq *http.Request, path string) json.RawMessage {
	return captureSubHandlerJSONWithTimeout(fn, baseReq, path, bootstrapSubHandlerTimeout)
}

func captureSubHandlerJSONWithTimeout(fn func(http.ResponseWriter, *http.Request), baseReq *http.Request, path string, timeout time.Duration) json.RawMessage {
	ctx := baseReq.Context()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	subReq := baseReq.Clone(ctx)
	subReq.Method = http.MethodGet
	subReq.URL.Path = path
	subReq.URL.RawQuery = ""
	done := make(chan json.RawMessage, 1)
	go func() {
		rec := newRawJSONCapture()
		fn(rec, subReq)
		if rec.status != 0 && rec.status != http.StatusOK {
			done <- nil
			return
		}
		trimmed := bytes.TrimSpace(rec.buf.Bytes())
		if len(trimmed) == 0 || !json.Valid(trimmed) {
			done <- nil
			return
		}
		out := make(json.RawMessage, len(trimmed))
		copy(out, trimmed)
		done <- out
	}()
	select {
	case res := <-done:
		return res
	case <-ctx.Done():
		return nil
	}
}

func extractWrappedRawArray(raw json.RawMessage, field string) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	v := bytes.TrimSpace(m[field])
	if len(v) == 0 || string(v) == "null" {
		return json.RawMessage("[]")
	}
	return v
}

func (s *HTTPServer) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	q := r.URL.Query()
	activeBot := strings.TrimSpace(q.Get("activeBot"))
	activeBotAfterID := strings.TrimSpace(q.Get("activeBotAfterId"))
	activeBotEtag := strings.TrimSpace(q.Get("activeBotEtag"))
	messagesLimit := 200
	if raw := strings.TrimSpace(q.Get("messagesLimit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			messagesLimit = n
		}
	}
	tasksLimit := 50
	if raw := strings.TrimSpace(q.Get("tasksLimit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			tasksLimit = n
		}
	}
	ripplesLimit := 20
	if raw := strings.TrimSpace(q.Get("ripplesLimit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			ripplesLimit = n
		}
	}

	sts, err := s.hub.Status("")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		for i := range sts {
			if s.hub.IsPrivateFor(sts[i].ID, p.BotID) {
				sts[i].LatestStage, sts[i].LiveTurn, sts[i].LastMessage = nil, nil, nil
			}
		}
	}

	tasksByBot := make(map[string][]state.BotTask, len(sts))
	ripplesByBot := make(map[string][]state.Ripple, len(sts))
	for _, b := range sts {
		if s.isBotPrivateForPrincipal(b.ID, p) {
			continue
		}
		if tl, tErr := s.hub.ListTasks(b.ID, state.TaskListFilter{Limit: tasksLimit}); tErr == nil {
			if tl == nil {
				tl = []state.BotTask{}
			}
			tasksByBot[b.ID] = tl
		}
		if rl, rErr := s.hub.ListRipples(b.ID, state.RippleListFilter{Limit: ripplesLimit}); rErr == nil {
			if rl == nil {
				rl = []state.Ripple{}
			}
			ripplesByBot[b.ID] = rl
		}
	}

	var (
		settingsRaw       json.RawMessage
		nodesRaw          json.RawMessage
		takeoversRaw      json.RawMessage
		desktopTargetsRaw json.RawMessage
		questionsRaw      json.RawMessage
		secretsRaw        json.RawMessage
		approvalsRaw      json.RawMessage
		tailcatRaw        json.RawMessage
		tailscaleRaw      json.RawMessage
		updateRaw         json.RawMessage
		joinReqsRaw       json.RawMessage
	)

	var wg sync.WaitGroup
	wg.Add(11)
	go func() {
		defer wg.Done()
		settingsRaw = captureSubHandlerJSON(s.handleSettings, r, "/api/settings")
	}()
	go func() {
		defer wg.Done()
		nodesRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleNodes, r, "/api/nodes"), "nodes")
	}()
	go func() {
		defer wg.Done()
		takeoversRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleDesktopTakeovers, r, "/api/desktop/takeovers"), "items")
	}()
	go func() {
		defer wg.Done()
		desktopTargetsRaw = captureSubHandlerJSON(s.handleDesktopTargets, r, "/api/desktop/targets")
	}()
	go func() {
		defer wg.Done()
		questionsRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleQuestions, r, "/api/questions"), "items")
	}()
	go func() {
		defer wg.Done()
		secretsRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleSecretsList, r, "/api/secrets"), "items")
	}()
	go func() {
		defer wg.Done()
		approvalsRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleApprovals, r, "/api/approvals"), "items")
	}()
	go func() {
		defer wg.Done()
		tailcatRaw = captureSubHandlerJSON(s.handleTailcat, r, "/api/tailcat")
	}()
	go func() {
		defer wg.Done()
		tailscaleRaw = captureSubHandlerJSON(s.handleTailscale, r, "/api/tailscale")
	}()
	go func() {
		defer wg.Done()
		updateRaw = captureSubHandlerJSON(s.handleUpdateStatus, r, "/api/update")
	}()
	go func() {
		defer wg.Done()
		joinReqsRaw = extractWrappedRawArray(captureSubHandlerJSON(s.handleMeshJoinRequestsList, r, "/api/mesh/join-requests"), "requests")
	}()
	wg.Wait()

	resp := map[string]any{
		"bots":                sts,
		"server":              s.serverInfoForRequest(r),
		"botPreviewsIncluded": true,
		"tasksByBot":          tasksByBot,
		"ripplesByBot":        ripplesByBot,
	}
	if directLink := s.cachedDirectMeshLink(); directLink != "" {
		resp["directMeshLink"] = directLink
	}
	if p.Kind == principalAdmin || (p.Kind == principalDevice && !p.isRestrictedDeviceToken()) {
		if entryLinks := s.cachedMeshEntryLinks(); len(entryLinks) > 0 {
			resp["meshEntryLinks"] = entryLinks
		}
	}
	if len(settingsRaw) > 0 {
		resp["settings"] = settingsRaw
	}
	if len(nodesRaw) > 0 {
		resp["nodes"] = nodesRaw
	}
	if len(takeoversRaw) > 0 {
		resp["takeovers"] = takeoversRaw
	}
	if len(desktopTargetsRaw) > 0 {
		resp["desktopTargets"] = desktopTargetsRaw
	}
	if len(questionsRaw) > 0 {
		resp["questions"] = questionsRaw
	}
	if len(secretsRaw) > 0 {
		resp["secrets"] = secretsRaw
	}
	if len(approvalsRaw) > 0 {
		resp["approvals"] = approvalsRaw
	}
	if len(tailcatRaw) > 0 {
		resp["tailcat"] = tailcatRaw
	}
	if len(tailscaleRaw) > 0 {
		resp["tailscale"] = tailscaleRaw
	}
	if len(updateRaw) > 0 {
		resp["update"] = updateRaw
	}
	if len(joinReqsRaw) > 0 {
		resp["lanJoinRequests"] = joinReqsRaw
	}

	if activeBot != "" && !s.isBotPrivateForPrincipal(activeBot, p) {
		if epoch, ver, rewriteVer, verr := s.hub.MessagesVersions(activeBot); verr == nil {
			etag := formatMessagesETagWithRewrite(activeBot, epoch, ver, rewriteVer, messagesLimit)
			resp["activeBotId"] = activeBot
			resp["activeMessagesEtag"] = etag
			if activeBotEtag != "" && etagMatches(activeBotEtag, etag) {
				resp["activeMessagesNotModified"] = true
			} else if msgs, merr := s.hub.Messages(activeBot, messagesLimit); merr == nil {
				if activeBotAfterID != "" && activeBotEtag != "" {
					if prevEpoch, prevRW, ok := parseMessagesETagRewrite(activeBotEtag, activeBot); ok && prevEpoch == epoch && prevRW == rewriteVer {
						if tail, found := sliceMessagesAfterID(msgs, activeBotAfterID); found {
							resp["activeMessagesDelta"] = true
							resp["activeMessages"] = tail
							writeJSON(w, http.StatusOK, resp)
							return
						}
					}
				}
				resp["activeMessages"] = msgs
			}
		}
	}

	writeJSON(w, http.StatusOK, resp)
}
