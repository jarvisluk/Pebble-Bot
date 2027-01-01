package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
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
	mu               sync.Mutex
	entries          map[string]*bootstrapSubCacheEntry
	testOverrides    map[string]func(http.ResponseWriter, *http.Request)
	beforeStatusHook func(attempt int)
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

func (s *HTTPServer) peekCachedBootstrapSubHandler(key string, fn func(http.ResponseWriter, *http.Request), baseReq *http.Request, path string) (json.RawMessage, bool) {
	now := time.Now()
	s.bootstrapCache.mu.Lock()
	entry := s.bootstrapCache.entries[key]
	if entry != nil && len(entry.val) > 0 {
		val := entry.val
		if now.Sub(entry.updatedAt) >= bootstrapSubCacheTTL {
			effectiveFn := fn
			if ov := s.bootstrapCache.testOverrides[key]; ov != nil {
				effectiveFn = ov
			}
			s.startBootstrapSubCacheRefreshLocked(key, entry, effectiveFn, baseReq, path)
		}
		s.bootstrapCache.mu.Unlock()
		return val, true
	}
	s.bootstrapCache.mu.Unlock()
	return nil, false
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

// PrewarmBootstrapSubCaches asynchronously warms the 5 cached /api/bootstrap
// sub-handler snapshots (settings, desktopTargets:remote, tailcat, tailscale,
// update) so the first client cold-start hits warm caches instead of waiting.
func (s *HTTPServer) PrewarmBootstrapSubCaches() {
	s.warmBootstrapCacheAsync(nil)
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

type bootstrapResponse struct {
	Bots                      []hub.BotStatus            `json:"bots"`
	Server                    protocol.ServerInfo        `json:"server"`
	BotPreviewsIncluded       bool                       `json:"botPreviewsIncluded"`
	TasksByBot                map[string][]state.BotTask `json:"tasksByBot"`
	RipplesByBot              map[string][]state.Ripple  `json:"ripplesByBot"`
	DirectMeshLink            string                     `json:"directMeshLink,omitempty"`
	MeshEntryLinks            []string                   `json:"meshEntryLinks,omitempty"`
	CanUpgradeDeviceToken     bool                       `json:"canUpgradeDeviceToken,omitempty"`
	Settings                  json.RawMessage            `json:"settings,omitempty"`
	Nodes                     []node.NodeInfo            `json:"nodes"`
	Takeovers                 []desktop.TakeoverRequest  `json:"takeovers"`
	DesktopTargets            json.RawMessage            `json:"desktopTargets,omitempty"`
	Questions                 []hub.PendingQuestion      `json:"questions"`
	Secrets                   []hub.PendingSecretRequest `json:"secrets"`
	Approvals                 []hub.PendingApproval      `json:"approvals"`
	Tailcat                   json.RawMessage            `json:"tailcat,omitempty"`
	Tailscale                 json.RawMessage            `json:"tailscale,omitempty"`
	Update                    json.RawMessage            `json:"update,omitempty"`
	LANJoinRequests           []lanJoinRequestView       `json:"lanJoinRequests"`
	SystemAlerts              []hub.SystemAlert          `json:"systemAlerts,omitempty"`
	ActiveBotID                 string                     `json:"activeBotId,omitempty"`
	ActiveMessagesEtag          string                     `json:"activeMessagesEtag,omitempty"`
	ActiveMessagesNotModified   bool                       `json:"activeMessagesNotModified,omitempty"`
	ActiveMessagesDelta         bool                       `json:"activeMessagesDelta,omitempty"`
	ActiveMessagesHasMoreBefore bool                       `json:"activeMessagesHasMoreBefore,omitempty"`
	ActiveMessages              *[]state.ChatMessage       `json:"activeMessages,omitempty"`
	EventSeq                  uint64                     `json:"eventSeq,omitempty"`
	EventCursor               string                     `json:"eventCursor,omitempty"`
}

const maxBootstrapStatusCursorAttempts = 3

func (s *HTTPServer) captureBootstrapStatusAndCursor() ([]hub.BotStatus, uint64, string, error) {
	s.bootstrapCache.mu.Lock()
	hook := s.bootstrapCache.beforeStatusHook
	s.bootstrapCache.mu.Unlock()

	var (
		sts         []hub.BotStatus
		err         error
		eventSeq    uint64
		eventCursor string
	)
	for attempt := 0; attempt < maxBootstrapStatusCursorAttempts; attempt++ {
		_, seqBefore, curBefore := s.hub.CurrentSSECursor()
		if hook != nil {
			hook(attempt)
		}
		sts, err = s.hub.Status("")
		if err != nil {
			return nil, 0, "", err
		}
		_, seqAfter, curAfter := s.hub.CurrentSSECursor()
		if seqBefore == seqAfter {
			return sts, seqAfter, curAfter, nil
		}
		// An SSE event landed while Status("") ran. Retry so the snapshot and cursor
		// align on a clean boundary; if streaming keeps advancing through the final
		// attempt, anchor to seqBefore so no post-snapshot event is ever dropped
		// (any overlapping turn_chunk is deduplicated via monotonic UTF-16 offsets).
		eventSeq, eventCursor = seqBefore, curBefore
	}
	return sts, eventSeq, eventCursor, nil
}

func (s *HTTPServer) buildBootstrapPayload(r *http.Request) (*bootstrapResponse, error) {
	rawQ := ""
	if r != nil && r.URL != nil {
		rawQ = r.URL.RawQuery
	}
	var activeBot, activeBotAfterID, activeBotEtag string
	messagesLimit := 200
	tasksLimit := 50
	ripplesLimit := 20
	if rawQ != "" {
		activeBot = strings.TrimSpace(queryParamFast(rawQ, "activeBot"))
		activeBotAfterID = strings.TrimSpace(queryParamFast(rawQ, "activeBotAfterId"))
		activeBotEtag = strings.TrimSpace(queryParamFast(rawQ, "activeBotEtag"))
		if raw := strings.TrimSpace(queryParamFast(rawQ, "messagesLimit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				messagesLimit = n
			}
		}
		if raw := strings.TrimSpace(queryParamFast(rawQ, "tasksLimit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				tasksLimit = n
			}
		}
		if raw := strings.TrimSpace(queryParamFast(rawQ, "ripplesLimit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				ripplesLimit = n
			}
		}
	}

	sts, eventSeq, eventCursor, err := s.captureBootstrapStatusAndCursor()
	if err != nil {
		return nil, err
	}
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		for i := range sts {
			if s.hub.IsPrivateFor(sts[i].ID, p.BotID) {
				sts[i].LatestStage, sts[i].LiveTurn, sts[i].LastMessage, sts[i].ComposerPrediction = nil, nil, nil, nil
				sts[i].UnreadCount, sts[i].LastReadAt, sts[i].LastReadMsgID, sts[i].FirstUnreadMsgID, sts[i].ManualUnread = 0, "", "", "", false
			}
		}
	}
	sts = compactBotStatusPreviews(sts)

	tasksByBot := make(map[string][]state.BotTask, len(sts))
	ripplesByBot := make(map[string][]state.Ripple, len(sts))

	visibleBots := make([]string, 0, len(sts))
	for _, b := range sts {
		if !s.isBotPrivateForPrincipal(b.ID, p) {
			visibleBots = append(visibleBots, b.ID)
		}
	}

	var wg sync.WaitGroup
	if len(visibleBots) == 1 {
		botID := visibleBots[0]
		if tl, tErr := s.hub.ListTasks(botID, state.TaskListFilter{Limit: tasksLimit}); tErr == nil {
			if tl == nil {
				tl = []state.BotTask{}
			} else {
				tl = compactBootstrapTasks(tl)
			}
			tasksByBot[botID] = tl
		}
		if rl, rErr := s.hub.ListRipples(botID, state.RippleListFilter{Limit: ripplesLimit}); rErr == nil {
			if rl == nil {
				rl = []state.Ripple{}
			}
			ripplesByBot[botID] = rl
		}
	} else if len(visibleBots) > 1 {
		var botDataMu sync.Mutex
		for _, botID := range visibleBots {
			botID := botID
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
	}

	sameHost := s.isSameHostInteractiveClient(r)
	desktopTargetsKey := "desktopTargets:remote"
	if sameHost {
		desktopTargetsKey = "desktopTargets:sameHost"
	}

	var (
		settingsRaw       json.RawMessage
		desktopTargetsRaw json.RawMessage
		tailcatRaw        json.RawMessage
		tailscaleRaw      json.RawMessage
		updateRaw         json.RawMessage
	)
	if v, ok := s.peekCachedBootstrapSubHandler("settings", s.handleSettings, r, "/api/settings"); ok {
		settingsRaw = v
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			settingsRaw = s.captureCachedBootstrapSubHandler("settings", s.handleSettings, r, "/api/settings")
		}()
	}
	if v, ok := s.peekCachedBootstrapSubHandler(desktopTargetsKey, s.handleDesktopTargets, r, "/api/desktop/targets"); ok {
		desktopTargetsRaw = v
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			desktopTargetsRaw = s.captureCachedBootstrapSubHandler(desktopTargetsKey, s.handleDesktopTargets, r, "/api/desktop/targets")
		}()
	}
	if v, ok := s.peekCachedBootstrapSubHandler("tailcat", s.handleTailcat, r, "/api/tailcat"); ok {
		tailcatRaw = v
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tailcatRaw = s.captureCachedBootstrapSubHandler("tailcat", s.handleTailcat, r, "/api/tailcat")
		}()
	}
	if v, ok := s.peekCachedBootstrapSubHandler("tailscale", s.handleTailscale, r, "/api/tailscale"); ok {
		tailscaleRaw = v
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tailscaleRaw = s.captureCachedBootstrapSubHandler("tailscale", s.handleTailscale, r, "/api/tailscale")
		}()
	}
	if u := s.peekUpdateManager(); u != nil && update.IsApplyingState(u.Status().State) {
		updateRaw = captureSubHandlerJSON(s.resolveBootstrapSubHandler("update", s.handleUpdateStatus), r, "/api/update")
	} else if v, ok := s.peekCachedBootstrapSubHandler("update", s.handleUpdateStatus, r, "/api/update"); ok {
		updateRaw = v
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			updateRaw = s.captureCachedBootstrapSubHandler("update", s.handleUpdateStatus, r, "/api/update")
		}()
	}

	var (
		activeBotRespID             string
		activeMessagesEtag          string
		activeMessagesNotMod        bool
		activeMessagesDelta         bool
		activeMessagesHasMoreBefore bool
		activeMessages              *[]state.ChatMessage
	)
	if activeBot != "" && !s.isBotPrivateForPrincipal(activeBot, p) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if epoch, ver, rewriteVer, verr := s.hub.MessagesVersions(activeBot); verr == nil {
				etag := formatMessagesETagWithRewrite(activeBot, epoch, ver, rewriteVer, messagesLimit)
				activeBotRespID = activeBot
				activeMessagesEtag = etag
				if activeBotEtag != "" && etagMatches(activeBotEtag, etag) {
					activeMessagesNotMod = true
					return
				}
				if page, merr := s.hub.MessagesPage(activeBot, state.MessagePageOptions{Limit: messagesLimit}); merr == nil {
					activeMessagesHasMoreBefore = page.HasMoreBefore
					msgs := page.Messages
					if activeBotAfterID != "" && activeBotEtag != "" {
						if prevEpoch, prevRW, ok := parseMessagesETagRewrite(activeBotEtag, activeBot); ok && prevEpoch == epoch && prevRW == rewriteVer {
							if tail, found := sliceMessagesAfterID(msgs, activeBotAfterID); found {
								activeMessagesDelta = true
								activeMessages = &tail
								return
							}
						}
					}
					activeMessages = &msgs
				}
			}
		}()
	}

	nodes := s.nodes().List()
	if nodes == nil {
		nodes = []node.NodeInfo{}
	}
	takeovers := s.listTakeoversMerged()
	if takeovers == nil {
		takeovers = []desktop.TakeoverRequest{}
	}
	questions := s.listQuestionsForPrincipal("", p)
	secrets := s.listSecretsForPrincipal("", p)
	approvals := s.listApprovalsForPrincipal("", p)
	joinReqs := s.listPendingMeshJoinRequests()

	wg.Wait()

	resp := &bootstrapResponse{
		Bots:                      sts,
		Server:                    s.serverInfoForSameHost(sameHost),
		BotPreviewsIncluded:       true,
		TasksByBot:                tasksByBot,
		RipplesByBot:              ripplesByBot,
		DirectMeshLink:            s.cachedDirectMeshLink(),
		Settings:                  settingsRaw,
		Nodes:                     nodes,
		Takeovers:                 takeovers,
		DesktopTargets:            desktopTargetsRaw,
		Questions:                 questions,
		Secrets:                   secrets,
		Approvals:                 approvals,
		Tailcat:                   tailcatRaw,
		Tailscale:                 tailscaleRaw,
		Update:                    updateRaw,
		LANJoinRequests:           joinReqs,
		SystemAlerts:              s.activeSystemAlerts(),
		ActiveBotID:                 activeBotRespID,
		ActiveMessagesEtag:          activeMessagesEtag,
		ActiveMessagesNotModified:   activeMessagesNotMod,
		ActiveMessagesDelta:         activeMessagesDelta,
		ActiveMessagesHasMoreBefore: activeMessagesHasMoreBefore,
		ActiveMessages:              activeMessages,
		EventSeq:                  eventSeq,
		EventCursor:               eventCursor,
	}
	if p.Kind == principalAdmin || (p.Kind == principalDevice && !p.isRestrictedDeviceToken()) {
		if entryLinks := s.cachedMeshEntryLinks(); len(entryLinks) > 0 {
			resp.MeshEntryLinks = entryLinks
		}
	}
	if p.Kind == principalAdmin && !p.IsChief && s.hub != nil && s.loadAuthTokenIndex().apiToken != "" && extractBearerOrCookieToken(r) != "" {
		resp.CanUpgradeDeviceToken = true
	}

	return resp, nil
}

const (
	bootstrapTerminalTaskTextLimit = 512
	botPreviewMessageTextLimit     = 300
)

func botPreviewNeedsCompaction(m *state.ChatMessage) bool {
	return m != nil && (len(m.Text) > botPreviewMessageTextLimit ||
		m.Tools != nil ||
		m.Card != nil ||
		m.NextSteps != nil ||
		m.Stage != nil ||
		m.Rotation != nil)
}

func compactBotStatusPreviews(sts []hub.BotStatus) []hub.BotStatus {
	if len(sts) == 0 {
		return sts
	}
	needsCompact := false
	for i := range sts {
		if botPreviewNeedsCompaction(sts[i].LastMessage) {
			needsCompact = true
			break
		}
	}
	if !needsCompact {
		return sts
	}
	out := make([]hub.BotStatus, len(sts))
	copy(out, sts)
	for i := range out {
		if !botPreviewNeedsCompaction(out[i].LastMessage) {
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
	if maxRunes <= 0 || len(s) <= maxRunes {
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
	needsCompact := false
	for i := range tasks {
		if isTerminalTaskStatus(tasks[i].Status) {
			needsCompact = true
			break
		}
	}
	if !needsCompact {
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
	if err != nil {
		if p.buf.Cap() <= maxPooledJSONBufCap {
			p.buf.Reset()
			jsonBufPool.Put(p)
		}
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
	h[canonicalHeaderETag] = []string{etag}
	h[canonicalHeaderCacheControl] = headerValNoCache
	var inm string
	if r != nil {
		if vals := r.Header[canonicalHeaderIfNoneMatch]; len(vals) > 0 {
			inm = vals[0]
		}
	}
	if inm != "" && etagMatches(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		if p.buf.Cap() <= maxPooledJSONBufCap {
			p.buf.Reset()
			jsonBufPool.Put(p)
		}
		return
	}
	h[canonicalHeaderContentType] = headerValJSON
	h[canonicalHeaderContentLength] = []string{strconv.Itoa(len(body))}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	if p.buf.Cap() <= maxPooledJSONBufCap {
		p.buf.Reset()
		jsonBufPool.Put(p)
	}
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
