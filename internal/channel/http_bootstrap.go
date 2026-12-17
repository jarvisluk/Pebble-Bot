package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	bootstrapSubCacheTTL      = 15 * time.Second
	bootstrapBgRefreshTimeout = 5 * time.Second
)

var (
	bootstrapSubHandlerTimeout  = 300 * time.Millisecond
	bootstrapColdSubHandlerWait = 12 * time.Millisecond
)

type bootstrapSubCacheEntry struct {
	val        json.RawMessage
	updatedAt  time.Time
	refreshing bool
	waitCh     chan struct{}
}

type bootstrapSubCache struct {
	mu            sync.Mutex
	entries       map[string]*bootstrapSubCacheEntry
	testOverrides map[string]func(http.ResponseWriter, *http.Request)
}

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

func (s *HTTPServer) invalidateBootstrapSubCache(keys ...string) {
	if s == nil {
		return
	}
	s.bootstrapCache.mu.Lock()
	defer s.bootstrapCache.mu.Unlock()
	if s.bootstrapCache.entries == nil {
		return
	}
	if len(keys) == 0 {
		for k := range s.bootstrapCache.entries {
			delete(s.bootstrapCache.entries, k)
		}
		return
	}
	for _, k := range keys {
		delete(s.bootstrapCache.entries, k)
	}
}

func (s *HTTPServer) resolveBootstrapSubHandler(key string, defaultFn func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	s.bootstrapCache.mu.Lock()
	override := s.bootstrapCache.testOverrides[key]
	s.bootstrapCache.mu.Unlock()
	if override != nil {
		return override
	}
	return defaultFn
}

func cloneDetachedBootstrapReq(ctx context.Context, baseReq *http.Request, path string) *http.Request {
	var subReq *http.Request
	if baseReq != nil {
		subReq = baseReq.Clone(ctx)
		subReq.Body = nil
		subReq.ContentLength = 0
		subReq.Method = http.MethodGet
		if subReq.URL != nil {
			subReq.URL.Path = path
			subReq.URL.RawQuery = ""
		}
	} else {
		subReq, _ = http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	}
	return subReq
}

func (s *HTTPServer) startBootstrapSubCacheRefreshLocked(key string, entry *bootstrapSubCacheEntry, fn func(http.ResponseWriter, *http.Request), baseReq *http.Request, path string) chan struct{} {
	if entry.refreshing && entry.waitCh != nil {
		return entry.waitCh
	}
	entry.refreshing = true
	ch := make(chan struct{})
	entry.waitCh = ch
	baseCtx := s.serverBaseContext()
	subReq := cloneDetachedBootstrapReq(baseCtx, baseReq, path)
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(baseCtx, bootstrapBgRefreshTimeout)
		defer cancel()
		req := subReq.WithContext(ctx)
		rec := newRawJSONCapture()
		fn(rec, req)
		var out json.RawMessage
		if rec.status == 0 || rec.status == http.StatusOK {
			trimmed := bytes.TrimSpace(rec.buf.Bytes())
			if len(trimmed) > 0 && json.Valid(trimmed) {
				out = make(json.RawMessage, len(trimmed))
				copy(out, trimmed)
			}
		}
		s.bootstrapCache.mu.Lock()
		if len(out) > 0 {
			entry.val = out
			entry.updatedAt = time.Now()
		}
		entry.refreshing = false
		if entry.waitCh == ch {
			entry.waitCh = nil
		}
		close(ch)
		s.bootstrapCache.mu.Unlock()
	}()
	return ch
}

// captureCachedBootstrapSubHandler returns a cached JSON snapshot immediately
// when warm (triggering a background stale-while-revalidate refresh if expired),
// or waits at most bootstrapColdSubHandlerWait on a cold cache miss so slow
// probes never stall /api/bootstrap.
func (s *HTTPServer) captureCachedBootstrapSubHandler(key string, fn func(http.ResponseWriter, *http.Request), baseReq *http.Request, path string) json.RawMessage {
	effectiveFn := s.resolveBootstrapSubHandler(key, fn)
	now := time.Now()
	s.bootstrapCache.mu.Lock()
	if s.bootstrapCache.entries == nil {
		s.bootstrapCache.entries = make(map[string]*bootstrapSubCacheEntry)
	}
	entry := s.bootstrapCache.entries[key]
	if entry != nil && len(entry.val) > 0 {
		val := entry.val
		if now.Sub(entry.updatedAt) >= bootstrapSubCacheTTL {
			s.startBootstrapSubCacheRefreshLocked(key, entry, effectiveFn, baseReq, path)
		}
		s.bootstrapCache.mu.Unlock()
		return val
	}
	if entry == nil {
		entry = &bootstrapSubCacheEntry{}
		s.bootstrapCache.entries[key] = entry
	}
	waitCh := s.startBootstrapSubCacheRefreshLocked(key, entry, effectiveFn, baseReq, path)
	s.bootstrapCache.mu.Unlock()

	waitBudget := bootstrapColdSubHandlerWait
	if waitBudget <= 0 {
		return nil
	}
	timer := time.NewTimer(waitBudget)
	defer timer.Stop()
	select {
	case <-waitCh:
		s.bootstrapCache.mu.Lock()
		val := entry.val
		s.bootstrapCache.mu.Unlock()
		return val
	case <-timer.C:
		return nil
	case <-baseReq.Context().Done():
		return nil
	}
}

func (s *HTTPServer) warmBootstrapCacheAsync(baseReq *http.Request) {
	if s == nil || s.hub == nil {
		return
	}
	detached := cloneDetachedBootstrapReq(s.serverBaseContext(), baseReq, "/api/bootstrap")
	detached = detached.WithContext(withAuthPrincipal(detached.Context(), authPrincipal{Kind: principalAdmin}))
	targets := []struct {
		key  string
		path string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{key: "settings", path: "/api/settings", fn: s.handleSettings},
		{key: "desktopTargets:remote", path: "/api/desktop/targets", fn: s.handleDesktopTargets},
		{key: "tailcat", path: "/api/tailcat", fn: s.handleTailcat},
		{key: "tailscale", path: "/api/tailscale", fn: s.handleTailscale},
		{key: "update", path: "/api/update", fn: s.handleUpdateStatus},
	}
	now := time.Now()
	s.bootstrapCache.mu.Lock()
	if s.bootstrapCache.entries == nil {
		s.bootstrapCache.entries = make(map[string]*bootstrapSubCacheEntry)
	}
	for _, t := range targets {
		entry := s.bootstrapCache.entries[t.key]
		if entry != nil && len(entry.val) > 0 && now.Sub(entry.updatedAt) < bootstrapSubCacheTTL {
			continue
		}
		if entry == nil {
			entry = &bootstrapSubCacheEntry{}
			s.bootstrapCache.entries[t.key] = entry
		}
		fn := t.fn
		if ov := s.bootstrapCache.testOverrides[t.key]; ov != nil {
			fn = ov
		}
		s.startBootstrapSubCacheRefreshLocked(t.key, entry, fn, detached, t.path)
	}
	s.bootstrapCache.mu.Unlock()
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

func (s *HTTPServer) buildBootstrapPayload(r *http.Request) (map[string]any, error) {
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
		return nil, err
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		for i := range sts {
			if s.hub.IsPrivateFor(sts[i].ID, p.BotID) {
				sts[i].LatestStage, sts[i].LiveTurn, sts[i].LastMessage = nil, nil, nil
			}
		}
	}
	sts = compactBotStatusPreviews(sts)

	tasksByBot := make(map[string][]state.BotTask, len(sts))
	ripplesByBot := make(map[string][]state.Ripple, len(sts))
	var botDataMu sync.Mutex

	desktopTargetsKey := "desktopTargets:remote"
	if s.isSameHostInteractiveClient(r) {
		desktopTargetsKey = "desktopTargets:sameHost"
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
	for _, b := range sts {
		if s.isBotPrivateForPrincipal(b.ID, p) {
			continue
		}
		botID := b.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			tl, tErr := s.hub.ListTasks(botID, state.TaskListFilter{Limit: tasksLimit})
			rl, rErr := s.hub.ListRipples(botID, state.RippleListFilter{Limit: ripplesLimit})
			if tErr == nil {
				if tl == nil {
					tl = []state.BotTask{}
				} else {
					tl = compactBootstrapTasks(tl)
				}
			}
			if rErr == nil && rl == nil {
				rl = []state.Ripple{}
			}
			botDataMu.Lock()
			if tErr == nil {
				tasksByBot[botID] = tl
			}
			if rErr == nil {
				ripplesByBot[botID] = rl
			}
			botDataMu.Unlock()
		}()
	}
	wg.Add(11)
	go func() {
		defer wg.Done()
		settingsRaw = s.captureCachedBootstrapSubHandler("settings", s.handleSettings, r, "/api/settings")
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
		desktopTargetsRaw = s.captureCachedBootstrapSubHandler(desktopTargetsKey, s.handleDesktopTargets, r, "/api/desktop/targets")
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
		tailcatRaw = s.captureCachedBootstrapSubHandler("tailcat", s.handleTailcat, r, "/api/tailcat")
	}()
	go func() {
		defer wg.Done()
		tailscaleRaw = s.captureCachedBootstrapSubHandler("tailscale", s.handleTailscale, r, "/api/tailscale")
	}()
	go func() {
		defer wg.Done()
		updateRaw = s.captureCachedBootstrapSubHandler("update", s.handleUpdateStatus, r, "/api/update")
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
							return resp, nil
						}
					}
				}
				resp["activeMessages"] = msgs
			}
		}
	}

	return resp, nil
}

const (
	bootstrapTerminalTaskTextLimit = 512
	botPreviewMessageTextLimit     = 300
)

func compactBotStatusPreviews(sts []hub.BotStatus) []hub.BotStatus {
	if len(sts) == 0 {
		return sts
	}
	out := make([]hub.BotStatus, len(sts))
	copy(out, sts)
	for i := range out {
		if out[i].LastMessage == nil {
			continue
		}
		cp := *out[i].LastMessage
		cp.Text = truncateRunesWithEllipsis(cp.Text, botPreviewMessageTextLimit)
		cp.Tools = nil
		cp.Card = nil
		cp.NextSteps = nil
		cp.Stage = nil
		cp.Rotation = nil
		out[i].LastMessage = &cp
	}
	return out
}

func isTerminalTaskStatus(status string) bool {
	switch status {
	case state.TaskStatusCompleted, state.TaskStatusFailed, state.TaskStatusCancelled:
		return true
	default:
		return false
	}
}

func truncateRunesWithEllipsis(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

// compactBootstrapTasks trims bulky historical fields (tools, long prompt/output,
// liveText) from terminal tasks in /api/bootstrap so mobile/cellular cold starts
// do not transfer hundreds of KB of archived task payloads. Active tasks remain
// untouched and full details are fetched on demand via /api/bots/{id}/tasks/{taskId}.
func compactBootstrapTasks(tasks []state.BotTask) []state.BotTask {
	if len(tasks) == 0 {
		return tasks
	}
	out := make([]state.BotTask, len(tasks))
	for i, t := range tasks {
		if isTerminalTaskStatus(t.Status) {
			t.Tools = nil
			t.LiveText = ""
			t.Prompt = truncateRunesWithEllipsis(t.Prompt, bootstrapTerminalTaskTextLimit)
			t.Output = truncateRunesWithEllipsis(t.Output, bootstrapTerminalTaskTextLimit)
		}
		out[i] = t
	}
	return out
}

func formatWeakSHA256ETag(sum [32]byte) string {
	var buf [36]byte // W/" + 32 hex chars + "
	buf[0], buf[1], buf[2] = 'W', '/', '"'
	hex.Encode(buf[3:35], sum[:16])
	buf[35] = '"'
	return string(buf[:])
}

func writeJSONWithETag(w http.ResponseWriter, r *http.Request, v any) {
	p := jsonBufPool.Get().(*pooledJSONEncoder)
	p.buf.Reset()
	err := p.enc.Encode(v)
	defer func() {
		if err == nil && p.buf.Cap() <= maxPooledJSONBufCap {
			p.buf.Reset()
			jsonBufPool.Put(p)
		}
	}()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	body := p.buf.Bytes()
	// Trim trailing newline added by json.Encoder to match json.Marshal byte-for-byte.
	if len(body) > 0 && body[len(body)-1] == '\n' {
		body = body[:len(body)-1]
	}
	etag := formatWeakSHA256ETag(sha256.Sum256(body))
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "no-cache")
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *HTTPServer) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	resp, err := s.buildBootstrapPayload(r)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSONWithETag(w, r, resp)
}
