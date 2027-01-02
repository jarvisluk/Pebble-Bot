package push

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

var botPaletteColors = []string{"#d9774b", "#e0a23a", "#7fa14a", "#7aaa98", "#5b8bb5", "#9a7bc0", "#c4605e"}

func fnv1aUTF16(s string) uint32 {
	var h uint32 = 2166136261
	for _, r := range s {
		if r <= 0xFFFF {
			h = (h ^ uint32(r)) * 16777619
		} else {
			r1, r2 := utf16.EncodeRune(r)
			h = (h ^ uint32(r1)) * 16777619
			h = (h ^ uint32(r2)) * 16777619
		}
	}
	return h
}
func normalizeBotColorHex(raw string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if len(clean) != 7 || clean[0] != '#' {
		return ""
	}
	for i := 1; i < 7; i++ {
		if c := clean[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return clean
}
func resolveBotColorHex(botID string, index int, custom string) string {
	if hexColor := normalizeBotColorHex(custom); hexColor != "" {
		return hexColor
	}
	if index >= 0 {
		return botPaletteColors[index%len(botPaletteColors)]
	}
	seed := cmp.Or(strings.TrimSpace(botID), "?")
	return botPaletteColors[int(fnv1aUTF16(seed)%uint32(len(botPaletteColors)))]
}
func resolveSubBotColorHex(seed, parentColor string) string {
	cleanSeed := cmp.Or(strings.TrimSpace(seed), "?")
	idx := int(fnv1aUTF16(cleanSeed) % uint32(len(botPaletteColors)))
	if botPaletteColors[idx] == normalizeBotColorHex(parentColor) {
		idx = (idx + 1) % len(botPaletteColors)
	}
	return botPaletteColors[idx]
}
func normalizeBotAvatarForPush(raw string) string {
	av, err := config.NormalizeBotAvatar(raw)
	return zzPick(err != nil || av == "", "blob", av)
}

const (
	toolThrottleInterval        = 3 * time.Second
	alertMinRunDuration         = 5 * time.Second
	dismissAfterSeconds         = 300
	recentlyEndedTakeoverTTL    = 5 * time.Minute
	eventQueueSize              = 256
	defaultSyncedPushGraceDelay = 1500 * time.Millisecond
	syncedMessagePushMaxAge     = 2 * time.Minute
	taskAuthAlertFoldWindow     = 10 * time.Minute
)

type botRunState struct {
	BotID, BotName                                               string
	StartedAt                                                    time.Time
	StepCount                                                    int
	LastTool, ActiveCloneTaskID, LastCloneTool, LastReplyPreview string
	RecentTools                                                  []string
	LastPushAt                                                   time.Time
	Queued                                                       int
	MainBusy, Busy                                               bool
}

const maxRecentTools = 5

func appendRecentTool(list []string, tool string) []string {
	t := compactPreview(tool, 32)
	if t == "" || len(list) > 0 && list[len(list)-1] == t {
		return list
	}
	if len(list) == maxRecentTools {
		copy(list, list[1:])
		list[maxRecentTools-1] = t
		return list
	}
	list = append(list, t)
	if len(list) > maxRecentTools {
		n := copy(list, list[len(list)-maxRecentTools:])
		clear(list[n:])
		list = list[:n]
	}
	return list
}
func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

type activeCloneInfo struct {
	TaskID, Alias, Title, Status, LastTool string
	Order                                  int
}
type activeTakeoverEntry struct {
	ID, Target, TargetName, OriginHostID string
	BotID, BotName, BotAvatar, BotColor  string
	TaskID, TaskLabel, Reason            string
	ReasonIsDefault                      bool
	SubBots                              []LiveActivitySubBotItem
	AliasKeys                            []string
	StartedAt                            time.Time
}
type DispatchGuardFunc func(ctx context.Context) bool
type AlertDedupFunc func(ctx context.Context, dedupKey string, window time.Duration) bool
type AlertDedupReleaseFunc func(ctx context.Context, dedupKey string)
type TokenClearedFunc func(deviceID, field, activityKey, expectedToken string)
type ActivePresenceCheckFunc func(botID string) (anyFocused bool, focusedDeviceIDs map[string]struct{})
type BadgeCountFunc func() int

type syncedPushTimerEntry struct {
	gen   uint64
	timer *time.Timer
}

type Manager struct {
	store                                                                              *state.Store
	sender                                                                             Sender
	mu                                                                                 sync.Mutex
	dispatchGuard                                                                      DispatchGuardFunc
	alertDedup                                                                         AlertDedupFunc
	alertDedupRelease                                                                  AlertDedupReleaseFunc
	onTokenCleared                                                                     TokenClearedFunc
	activePresenceCheck                                                                ActivePresenceCheckFunc
	badgeCountFunc                                                                     BadgeCountFunc
	diagLog                                                                            DiagLogFunc
	categories                                                                         config.PushCategoriesConfig
	beforeDispatch                                                                     func(ctx context.Context)
	botRuns                                                                            map[string]*botRunState
	activeClones                                                                       map[string]map[string]*activeCloneInfo
	cloneOrderSeq                                                                      int
	activeTakeover                                                                     map[string]*activeTakeoverEntry
	recentlyEndedTakeovers                                                             map[string]time.Time
	recentlyClearedTakeoverTasks                                                       map[string]time.Time
	recentlyEndedUnifiedAt                                                             time.Time
	lastUnifiedPhase                                                                   string
	pendingTakeoverTimers                                                              map[string]*syncedPushTimerEntry
	knownQuestions, knownApprovals, knownSecrets, activeApprovalBots, mainApprovalBots map[string]bool
	approvalSummary, botNames                                                          map[string]string
	taskApprovals                                                                      map[string]map[string]string
	recentTaskDoneAt                                                                   map[string]time.Time
	recentFoldedAlerts                                                                 map[string]time.Time
	nowFunc                                                                            func() time.Time
	botProfiles                                                                        map[string]BotProfile
	botLookup                                                                          BotLookupFunc
	taskLookup                                                                         TaskLookupFunc
	hostLookup                                                                         HostLookupFunc
	selfHostID                                                                         string
	botActivityAlive                                                                   bool
	lastBotPushAt                                                                      time.Time
	lastStartSentAt                                                                    map[string]time.Time
	deviceDeliveredSeq                                                                 map[string]uint64
	botStateSeq                                                                        uint64
	lastAPNsTimestamp                                                                  int64
	startDebounceDelay, idleEndDelay, toolThrottleDelay                                time.Duration
	alertSendTimeout, alertRetryBaseDelay, syncedPushGraceDelay                        time.Duration
	alertMaxAttempts                                                                   int
	startTimer                                                                         *time.Timer
	startTimerGen                                                                      uint64
	pendingStart                                                                       bool
	toolFlushTimer                                                                     *time.Timer
	toolFlushTimerGen                                                                  uint64
	pendingToolFlush                                                                   bool
	endTimer                                                                           *time.Timer
	endTimerGen                                                                        uint64
	endRetryTimer                                                                      *time.Timer
	endRetryTimerGen                                                                   uint64
	endRetryBaseDelay                                                                  time.Duration
	endRetryMaxAttempts                                                                int
	lastPushError                                                                      *PushErrorStatus
	syncedTimers                                                                       map[string]*syncedPushTimerEntry
	syncedTimerSeq                                                                     uint64
	pendingCompleted                                                                   *LiveActivityContentState
	pendingCompletedAttrs                                                              *LiveActivityAttributes
	eventCh                                                                            chan rawEvent
	timerCh                                                                            chan func()
	stopCh                                                                             chan struct{}
	stopOnce                                                                           sync.Once
	workerStarted                                                                      bool
	closed                                                                             bool
	ctx                                                                                context.Context
	cancel                                                                             context.CancelFunc
	wg                                                                                 sync.WaitGroup
}
type rawEvent struct {
	Type, BotID string
	Payload     any
	ForceAlert  bool
	Synced      bool
}

func NewManager(cfg *config.HubConfig, store *state.Store) *Manager {
	var sender Sender
	var initErrProvider string
	var initErr error
	if cfg != nil && cfg.Push.IsEnabled() {
		apnsCfg := cfg.Push.APNs
		if apns, err := NewAPNsSender(APNsSenderOptions{KeyPath: apnsCfg.KeyPath, KeyPEM: apnsCfg.KeyPEM, KeyID: apnsCfg.KeyID, TeamID: apnsCfg.TeamID, DefaultBundle: apnsCfg.BundleID, DefaultEnv: apnsCfg.DefaultEnv}); err == nil {
			sender = apns
		} else if !errors.Is(err, ErrNotConfigured) {
			log.Printf("push: apns init error: %v", err)
			initErrProvider, initErr = "apns", err
		} else if relay, err := NewRelaySender(cfg.Push.RelayURL, nil); err == nil {
			sender = relay
		} else if !errors.Is(err, ErrNotConfigured) {
			log.Printf("push: relay init error: %v", err)
			initErrProvider, initErr = "relay", err
		}
	}
	m := NewManagerWithSender(store, sender)
	if initErr != nil {
		m.RecordInitError(initErrProvider, initErr)
	}
	if cfg != nil {
		m.SetCategories(cfg.Push.Categories)
	}
	if store != nil {
		if raw := strings.TrimSpace(store.GetMeta("push_categories_v1")); raw != "" {
			var persisted config.PushCategoriesConfig
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				m.SetCategories(persisted)
			}
		}
	}
	if cfg != nil && len(cfg.Bots) > 0 {
		m.mu.Lock()
		for i, b := range cfg.Bots {
			id := strings.TrimSpace(b.ID)
			if id == "" {
				continue
			}
			name := cmp.Or(strings.TrimSpace(b.Name), id)
			m.botNames[id], m.botProfiles[id] = name, BotProfile{ID: id, Name: name, Avatar: b.Avatar, Color: b.Color, Index: i}
		}
		m.mu.Unlock()
	}
	return m
}
func NewManagerWithSender(store *state.Store, sender Sender) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{store: store, sender: sender, botRuns: make(map[string]*botRunState), activeClones: make(map[string]map[string]*activeCloneInfo), activeTakeover: make(map[string]*activeTakeoverEntry), recentlyEndedTakeovers: make(map[string]time.Time), recentlyClearedTakeoverTasks: make(map[string]time.Time), pendingTakeoverTimers: make(map[string]*syncedPushTimerEntry), knownQuestions: make(map[string]bool), knownApprovals: make(map[string]bool), knownSecrets: make(map[string]bool), activeApprovalBots: make(map[string]bool), mainApprovalBots: make(map[string]bool), approvalSummary: make(map[string]string), taskApprovals: make(map[string]map[string]string), botNames: make(map[string]string), recentTaskDoneAt: make(map[string]time.Time), botProfiles: make(map[string]BotProfile), lastStartSentAt: make(map[string]time.Time), deviceDeliveredSeq: make(map[string]uint64), startDebounceDelay: defaultStartDebounceDelay, idleEndDelay: defaultIdleEndDelay, toolThrottleDelay: toolThrottleInterval, eventCh: make(chan rawEvent, eventQueueSize), timerCh: make(chan func(), 32), stopCh: make(chan struct{}), ctx: ctx, cancel: cancel}
	if sender != nil {
		m.workerStarted = true
		m.wg.Add(1)
		go m.worker()
	}
	return m
}

func (m *Manager) activeSender() Sender {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	s := m.sender
	m.mu.Unlock()
	return s
}

// SetSender hot-swaps the underlying push sender (e.g. when APNs credentials
// are synced via encrypted Vault to a surviving always-on primary host) and
// lazily starts the push event worker if it was not yet running.
func (m *Manager) SetSender(sender Sender) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.sender = sender
	if sender != nil {
		m.lastPushError = nil
	}
	startWorker := sender != nil && !m.workerStarted
	if startWorker {
		m.workerStarted = true
		m.wg.Add(1)
	}
	m.mu.Unlock()
	if startWorker {
		go m.worker()
	}
}
func (m *Manager) SetBotLookup(fn BotLookupFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.botLookup = fn
	m.mu.Unlock()
}
func (m *Manager) SetTaskLookup(fn TaskLookupFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.taskLookup = fn
	m.mu.Unlock()
}
func (m *Manager) SetHostLookup(fn HostLookupFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.hostLookup = fn
	m.mu.Unlock()
}
func (m *Manager) resolveHostLabel(raw string) string {
	clean := strings.TrimSpace(raw)
	clean = strings.TrimPrefix(clean, "host:")
	clean = strings.TrimPrefix(clean, "node:")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return ""
	}
	m.mu.Lock()
	fn := m.hostLookup
	m.mu.Unlock()
	if fn != nil {
		if resolved := strings.TrimSpace(fn(clean)); resolved != "" {
			return resolved
		}
	}
	return clean
}
func (m *Manager) SetSelfHostID(hostID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.selfHostID = strings.TrimSpace(hostID)
	m.mu.Unlock()
}
func (m *Manager) SetDispatchGuard(fn DispatchGuardFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.dispatchGuard = fn
	m.mu.Unlock()
}
func (m *Manager) SetAlertDedup(fn AlertDedupFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.alertDedup = fn
	m.mu.Unlock()
}
func (m *Manager) SetAlertDedupRelease(fn AlertDedupReleaseFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.alertDedupRelease = fn
	m.mu.Unlock()
}
func (m *Manager) SetOnTokenCleared(fn TokenClearedFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onTokenCleared = fn
	m.mu.Unlock()
}
func (m *Manager) SetActivePresenceCheck(fn ActivePresenceCheckFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.activePresenceCheck = fn
	m.mu.Unlock()
}
func (m *Manager) SetBadgeCountFunc(fn BadgeCountFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.badgeCountFunc = fn
	m.mu.Unlock()
}
func (m *Manager) checkActivePresence(botID string) (bool, map[string]struct{}) {
	if m == nil || strings.TrimSpace(botID) == "" {
		return false, nil
	}
	m.mu.Lock()
	fn := m.activePresenceCheck
	m.mu.Unlock()
	if fn == nil {
		return false, nil
	}
	return fn(strings.TrimSpace(botID))
}
func (m *Manager) computeAlertBadge() int {
	badge := 1
	if m == nil {
		return badge
	}
	m.mu.Lock()
	fn := m.badgeCountFunc
	m.mu.Unlock()
	if fn != nil {
		if n := fn(); n > 0 {
			badge = n
		}
	}
	return badge
}
func (m *Manager) SetDiagLogger(fn DiagLogFunc) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.diagLog = fn
	m.mu.Unlock()
}
func (m *Manager) emitDiag(level, category, msg string, fields map[string]string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	fn := m.diagLog
	m.mu.Unlock()
	if fn != nil {
		fn(level, category, msg, fields)
	}
}
func (m *Manager) IsConfigured() bool {
	return m.activeSender() != nil
}
func (m *Manager) SetCategories(cats config.PushCategoriesConfig) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.categories = cats
	m.mu.Unlock()
}
func (m *Manager) isKindEnabled(kind string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	cats := m.categories
	m.mu.Unlock()
	return cats.IsKindEnabled(kind)
}
func (m *Manager) SetBeforeDispatch(fn func(ctx context.Context)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.beforeDispatch = fn
	m.mu.Unlock()
}
func (m *Manager) shouldDispatch(ctx context.Context) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	guard, before := m.dispatchGuard, m.beforeDispatch
	m.mu.Unlock()
	if guard != nil && !guard(ctx) {
		return false
	}
	if before != nil {
		before(ctx)
	}
	return true
}
func (m *Manager) claimAlertDedup(ctx context.Context, key string, window time.Duration) bool {
	if m == nil || strings.TrimSpace(key) == "" {
		return true
	}
	m.mu.Lock()
	fn := m.alertDedup
	m.mu.Unlock()
	if fn == nil {
		return true
	}
	return fn(ctx, key, window)
}
func (m *Manager) releaseAlertDedup(ctx context.Context, key string) {
	if m == nil || strings.TrimSpace(key) == "" {
		return
	}
	m.mu.Lock()
	fn := m.alertDedupRelease
	m.mu.Unlock()
	if fn != nil {
		fn(ctx, key)
	}
}
func (m *Manager) resolveBotProfile(botID, fallbackName string) BotProfile {
	cleanID := strings.TrimSpace(botID)
	if cleanID == "" {
		return BotProfile{Index: -1}
	}
	m.mu.Lock()
	lookup := m.botLookup
	cached, hasCached := m.botProfiles[cleanID]
	cachedName := m.botNames[cleanID]
	m.mu.Unlock()
	prof := BotProfile{ID: cleanID, Index: -1}
	if lookup != nil {
		if live, ok := lookup(cleanID); ok {
			prof = live
			prof.ID = cmp.Or(prof.ID, cleanID)
		} else if hasCached {
			prof = cached
		}
	} else if hasCached {
		prof = cached
	}
	if strings.TrimSpace(prof.Name) == "" {
		if strings.TrimSpace(cachedName) != "" {
			prof.Name = strings.TrimSpace(cachedName)
		} else if strings.TrimSpace(fallbackName) != "" {
			prof.Name = strings.TrimSpace(fallbackName)
		} else {
			prof.Name = cleanID
		}
	}
	prof.Avatar = normalizeBotAvatarForPush(prof.Avatar)
	prof.Color = resolveBotColorHex(cleanID, prof.Index, prof.Color)
	return prof
}
func (m *Manager) parentContext() context.Context {
	if m != nil && m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.cancelStartTimerLocked()
		m.cancelToolFlushLocked()
		m.cancelEndTimerLocked()
		m.cancelEndRetryTimerLocked()
		m.cancelSyncedTimersLocked()
		m.mu.Unlock()
		if m.cancel != nil {
			m.cancel()
		}
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
	m.wg.Wait()
}
func (m *Manager) resolveTaskLabel(botID, taskID string) string {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return ""
	}
	bid := strings.TrimSpace(botID)
	m.mu.Lock()
	var cached *activeCloneInfo
	if bid != "" {
		if clones := m.activeClones[bid]; clones != nil {
			cached = clones[tid]
		}
	}
	if cached == nil {
		for _, clones := range m.activeClones {
			if info := clones[tid]; info != nil {
				cached = info
				break
			}
		}
	}
	lookup := m.taskLookup
	m.mu.Unlock()
	if lbl := cloneDisplayName(cached); lbl != "" {
		return lbl
	}
	if lookup != nil {
		if prof, ok := lookup(tid); ok {
			if lbl := cloneDisplayName(&activeCloneInfo{TaskID: tid, Alias: prof.Alias, Title: prof.Title}); lbl != "" {
				return lbl
			}
		}
	}
	return compactPreview(tid, 24)
}
func (m *Manager) cancelSyncedTimersLocked() {
	for k, ent := range m.syncedTimers {
		if ent != nil && ent.timer != nil {
			ent.timer.Stop()
		}
		delete(m.syncedTimers, k)
	}
	for k, ent := range m.pendingTakeoverTimers {
		if ent != nil && ent.timer != nil {
			ent.timer.Stop()
		}
		delete(m.pendingTakeoverTimers, k)
	}
}
func pushProviderFromSender(sender Sender) string {
	if sender == nil {
		return "push"
	}
	switch strings.ToLower(strings.TrimSpace(sender.Mode())) {
	case "direct":
		return "apns"
	case "relay":
		return "relay"
	default:
		return strings.TrimSpace(sender.Mode())
	}
}

func classifyPushError(sender Sender, err error) (code, provider, message string) {
	provider = pushProviderFromSender(sender)
	var de *DeliveryError
	if errors.As(err, &de) && de != nil {
		code = cmp.Or(strings.TrimSpace(de.Code), "push_send_failed")
		provider = cmp.Or(strings.TrimSpace(de.Provider), provider)
		message = compactPreview(cmp.Or(strings.TrimSpace(de.Message), err.Error()), 240)
		return code, provider, message
	}
	raw := strings.TrimSpace(err.Error())
	low := strings.ToLower(raw)
	msg := compactPreview(cmp.Or(sanitizeUserFacingErrorSummary(raw), raw), 240)
	if provider == "apns" {
		switch {
		case strings.Contains(low, "expiredprovidertoken") || strings.Contains(low, "invalidprovidertoken") || strings.Contains(low, "invalidprovidercertificate") || strings.Contains(low, "private key") || strings.Contains(low, "pem") || strings.Contains(low, "p8") || strings.Contains(low, "keypath") || strings.Contains(low, "ecdsa") || strings.Contains(low, "status=403") || strings.Contains(low, "status=401") || strings.Contains(low, "badcertificate"):
			return "apns_auth_invalid", provider, msg
		case strings.Contains(low, "status=429"):
			return "apns_rate_limited", provider, msg
		case strings.Contains(low, "status=500") || strings.Contains(low, "status=503"):
			return "apns_unavailable", provider, msg
		}
	}
	if provider == "relay" {
		switch {
		case strings.Contains(low, "status=401") || strings.Contains(low, "status=403"):
			return "relay_auth_failed", provider, msg
		case errors.Is(err, ErrTransient) || strings.Contains(low, "status=503") || strings.Contains(low, "status=502") || strings.Contains(low, "status=504") || strings.Contains(low, "status=429") || strings.Contains(low, "timeout") || strings.Contains(low, "deadline") || strings.Contains(low, "connection refused") || strings.Contains(low, "no such host") || strings.Contains(low, "eof"):
			return "relay_unavailable", provider, msg
		default:
			return "relay_error", provider, msg
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "network_error", provider, msg
	}
	if isRetryablePushError(err) {
		return "network_error", provider, msg
	}
	return "push_send_failed", provider, msg
}

// RecordInitError stores a structured push initialization error (e.g. malformed
// APNs .p8 key or invalid relay URL) so Settings can surface why push is degraded.
func (m *Manager) RecordInitError(provider string, err error) {
	if m == nil || err == nil {
		return
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	code := "push_config_invalid"
	switch prov {
	case "apns":
		code = "apns_auth_invalid"
	case "relay":
		code = "relay_config_invalid"
	default:
		prov = cmp.Or(prov, "push")
	}
	entry := &PushErrorStatus{
		Code:       code,
		Message:    compactPreview(err.Error(), 240),
		Provider:   prov,
		OccurredAt: m.now().UTC().Format(time.RFC3339),
	}
	m.mu.Lock()
	m.lastPushError = entry
	m.mu.Unlock()
}

func (m *Manager) recordPushError(sender Sender, err error) {
	if m == nil || err == nil {
		return
	}
	if errors.Is(err, ErrInvalidToken) || errors.Is(err, context.Canceled) || errors.Is(err, ErrUnsupportedPlatform) {
		return
	}
	code, provider, message := classifyPushError(sender, err)
	entry := &PushErrorStatus{
		Code:       code,
		Message:    message,
		Provider:   provider,
		OccurredAt: m.now().UTC().Format(time.RFC3339),
	}
	m.mu.Lock()
	m.lastPushError = entry
	m.mu.Unlock()
}

func (m *Manager) clearLastPushError() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.lastPushError = nil
	m.mu.Unlock()
}

func (m *Manager) Status() Status {
	mode, configured := "disabled", false
	if sender := m.activeSender(); sender != nil {
		mode = sender.Mode()
		configured = true
	}
	count := 0
	if m != nil && m.store != nil {
		if list, err := m.store.ListPushDevices(); err == nil {
			count = len(list)
		}
	}
	var lastErr *PushErrorStatus
	if m != nil {
		m.mu.Lock()
		if m.lastPushError != nil {
			cp := *m.lastPushError
			lastErr = &cp
		}
		m.mu.Unlock()
	}
	return Status{Configured: configured, Mode: mode, DeviceCount: count, LastPushError: lastErr}
}

func isPushRelevantEvent(evtType string) bool {
	switch evtType {
	case "bot_status", "bot_created", "bot_deleted", "tool_use", "task_created", "task_updated", "task_completed", "task_tool_use", "task_paused_quota", "message", "takeover", "questions", "approvals", "secret_requests", "routine_run", "project_diverged", "project_sync_failed", "mesh_join_request", "remote_host_offline", "primary_host_offline_alert", "system_alert":
		return true
	default:
		return false
	}
}
func isAlertBearingEvent(evtType string) bool {
	switch evtType {
	case "message", "takeover", "questions", "approvals", "secret_requests", "routine_run", "project_diverged", "project_sync_failed", "task_paused_quota", "mesh_join_request", "task_completed", "primary_host_offline_alert", "system_alert":
		return true
	default:
		return false
	}
}
func (m *Manager) enqueueRawEvent(evt rawEvent) {
	if m == nil || m.activeSender() == nil || !isPushRelevantEvent(evt.Type) {
		return
	}
	select {
	case m.eventCh <- evt:
	default:
		if isAlertBearingEvent(evt.Type) {
			log.Printf("[push] event queue full; dropped alert event type=%s bot=%s", evt.Type, evt.BotID)
			m.emitDiag("warn", "push", "push_event_dropped", map[string]string{
				"type":  evt.Type,
				"botId": evt.BotID,
			})
		}
	}
}
func (m *Manager) EnqueueEvent(evtType, botID string, payload any) {
	m.enqueueRawEvent(rawEvent{Type: evtType, BotID: botID, Payload: payload})
}
func (m *Manager) EnqueueMessage(botID string, payload any, forceAlert bool) {
	m.enqueueRawEvent(rawEvent{Type: "message", BotID: botID, Payload: payload, ForceAlert: forceAlert})
}
func (m *Manager) EnqueueSyncedMessage(botID string, payload any) {
	m.enqueueRawEvent(rawEvent{Type: "message", BotID: botID, Payload: payload, Synced: true})
}
func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.stopCh:
			return
		case evt := <-m.eventCh:
			if m.ctx.Err() != nil {
				return
			}
			m.processEvent(evt)
		case fn := <-m.timerCh:
			if m.ctx.Err() != nil {
				return
			}
			if fn != nil {
				fn()
			}
		}
	}
}
func (m *Manager) now() time.Time {
	if m != nil && m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}
func (m *Manager) processEvent(evt rawEvent) {
	switch evt.Type {
	case "bot_status":
		m.handleBotStatus(evt.BotID, evt.Payload)
	case "bot_created":
		m.handleBotCreated(evt.BotID, evt.Payload)
	case "bot_deleted":
		m.handleBotDeleted(evt.BotID, evt.Payload)
	case "tool_use":
		m.handleToolUse(evt.BotID, evt.Payload)
	case "task_created", "task_updated", "task_completed":
		m.handleTaskLifecycle(evt.Type, evt.BotID, evt.Payload)
	case "task_tool_use":
		m.handleTaskToolUse(evt.BotID, evt.Payload)
	case "message":
		m.handleMessage(evt.BotID, evt.Payload, evt.ForceAlert, evt.Synced)
	case "takeover":
		m.handleTakeover(evt.Payload)
	case "questions":
		m.handleQuestions(evt.Payload)
	case "approvals":
		m.handleApprovals(evt.Payload)
	case "secret_requests":
		m.handleSecrets(evt.Payload)
	case "routine_run":
		m.handleRoutineRun(evt.BotID, evt.Payload)
	case "project_diverged":
		m.handleProjectDiverged(evt.Payload)
	case "project_sync_failed":
		m.handleProjectSyncFailed(evt.Payload)
	case "task_paused_quota":
		m.handleTaskPausedQuota(evt.BotID, evt.Payload)
	case "mesh_join_request":
		m.handleMeshJoinRequest(evt.Payload)
	case "remote_host_offline":
		m.handleRemoteHostOffline(evt.Payload)
	case "primary_host_offline_alert":
		m.handlePrimaryHostOfflineAlert(evt.Payload)
	case "system_alert":
		m.handleSystemAlertPush(evt.Payload)
	}
}

// NotifySystemAlert enqueues a single deduplicated mobile push for a
// system-level exception (file conflict, vault conflict, auto-rollback, etc.).
func (m *Manager) NotifySystemAlert(payload SystemAlertPushPayload) {
	if m == nil || m.activeSender() == nil {
		return
	}
	if strings.TrimSpace(payload.Kind) == "" || strings.TrimSpace(payload.Title) == "" {
		return
	}
	m.enqueueRawEvent(rawEvent{
		Type:    "system_alert",
		Payload: payload,
	})
}

// ClearLocalFoldPrefix clears local fold dedup keys matching prefix so that
// after an anomaly recovers and clears, a future recurrence can notify again.
func (m *Manager) ClearLocalFoldPrefix(prefix string) {
	if m == nil {
		return
	}
	clean := strings.TrimSpace(prefix)
	if clean == "" {
		return
	}
	m.mu.Lock()
	for k := range m.recentFoldedAlerts {
		if strings.HasPrefix(k, clean) {
			delete(m.recentFoldedAlerts, k)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) handleSystemAlertPush(payload any) {
	var p SystemAlertPushPayload
	switch v := payload.(type) {
	case SystemAlertPushPayload:
		p = v
	case *SystemAlertPushPayload:
		if v != nil {
			p = *v
		}
	default:
		if !decodePayload(payload, &p) {
			return
		}
	}
	kind := strings.TrimSpace(p.Kind)
	title := compactPreview(strings.TrimSpace(p.Title), 64)
	body := compactPreview(strings.TrimSpace(p.Body), 160)
	if kind == "" || title == "" {
		return
	}
	level := strings.TrimSpace(p.Level)
	if level == "" {
		level = "active"
	}
	collapseID := strings.TrimSpace(p.CollapseID)
	if collapseID == "" {
		collapseID = strings.ReplaceAll(kind, "_", "-")
	}
	deepLink := strings.TrimSpace(p.DeepLink)
	if deepLink == "" {
		deepLink = "pebble://settings/devices"
	}
	dedupKey := strings.TrimSpace(p.DedupKey)
	if dedupKey == "" {
		dedupKey = kind + ":" + buildAlertDedupKey(kind, "", "", "", APSAlert{Title: title, Body: body})
	}
	if !m.tryClaimLocalFoldWindow(dedupKey, projectDivergedDedupWindow) {
		return
	}
	m.pushAlertWithOptionsAndLoc(
		APSAlert{
			Title: title,
			Body:  body,
		},
		p.Loc,
		level,
		collapseID,
		deepLink,
		"",
		"",
		kind,
		dedupKey,
		projectDivergedDedupWindow,
	)
}

type primaryHostOfflineAlertPayload struct {
	HostID       string    `json:"hostId"`
	HostName     string    `json:"hostName"`
	OfflineSince time.Time `json:"offlineSince"`
}

// NotifyPrimaryHostOfflineAlert dispatches a single human-friendly, cross-host
// deduplicated phone notification when an always-on primary host has been
// unreachable for longer than the offline alert threshold (>2m).
func (m *Manager) NotifyPrimaryHostOfflineAlert(hostID, hostName string, offlineSince time.Time) {
	if m == nil || m.activeSender() == nil {
		return
	}
	m.enqueueRawEvent(rawEvent{
		Type: "primary_host_offline_alert",
		Payload: primaryHostOfflineAlertPayload{
			HostID:       strings.TrimSpace(hostID),
			HostName:     strings.TrimSpace(hostName),
			OfflineSince: offlineSince.UTC(),
		},
	})
}

func (m *Manager) handlePrimaryHostOfflineAlert(payload any) {
	var p primaryHostOfflineAlertPayload
	switch v := payload.(type) {
	case primaryHostOfflineAlertPayload:
		p = v
	case *primaryHostOfflineAlertPayload:
		if v != nil {
			p = *v
		}
	default:
		if !decodePayload(payload, &p) {
			return
		}
	}
	canonicalHostID := strings.ToLower(strings.TrimSpace(p.HostID))
	if canonicalHostID == "" {
		return
	}
	displayHost := strings.TrimSpace(p.HostName)
	if displayHost == "" {
		displayHost = m.resolveHostLabel(p.HostID)
	}
	if displayHost == "" {
		displayHost = strings.TrimSpace(p.HostID)
	}
	if displayHost == "" {
		displayHost = "Primary host"
	}
	// Sanitize displayHost to never expose internal task/ripple IDs or RPC error codes.
	displayHost = compactPreview(displayHost, 48)
	ts := p.OfflineSince
	if ts.IsZero() {
		ts = m.now().UTC()
	}
	bucket := ts.UTC().Truncate(5 * time.Minute).Unix()
	dedupKey := fmt.Sprintf("primary_host_offline:%s:%d", canonicalHostID, bucket)
	collapseID := "primary-host-offline-" + canonicalHostID
	alert := APSAlert{
		Title: displayHost + " is offline",
		Body:  displayHost + " has been unreachable for over 2 minutes. Active tasks were paused safely on online hosts.",
	}
	loc := &PushLoc{
		TitleKey:  LocKeyPrimaryHostOfflineTitle,
		TitleArgs: []string{displayHost},
		BodyKey:   LocKeyPrimaryHostOfflineBody,
		BodyArgs:  []string{displayHost},
	}
	m.pushAlertWithOptionsAndLoc(
		alert,
		loc,
		"time-sensitive",
		collapseID,
		"pebble://settings/remote",
		"",
		canonicalHostID,
		"system_primary_host_offline",
		dedupKey,
		30*time.Minute,
	)
}
func isActiveCloneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case state.TaskStatusRunning, state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}
func isBlockedCloneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case state.TaskStatusWaitingApproval, state.TaskStatusWaitingQuestion, state.TaskStatusWaitingSecret, state.TaskStatusWaitingTakeover:
		return true
	default:
		return false
	}
}
func countBlockedClones(clones map[string]*activeCloneInfo, taskApprs map[string]string) int {
	n := 0
	for id, info := range clones {
		if info == nil {
			continue
		}
		if isBlockedCloneStatus(info.Status) || (taskApprs != nil && strings.TrimSpace(taskApprs[id]) != "") {
			n++
		}
	}
	return n
}
func cloneDisplayName(info *activeCloneInfo) string {
	if info == nil {
		return ""
	}
	if alias := strings.TrimPrefix(strings.TrimSpace(info.Alias), "@"); alias != "" {
		return "@" + compactPreview(alias, 24)
	}
	if title := compactPreview(info.Title, 32); title != "" {
		return title
	}
	return ""
}
func formatActiveClonesStatus(clones map[string]*activeCloneInfo, activeTaskID, latestTool string) string {
	n := len(clones)
	if n <= 0 {
		return "Running"
	}
	if latestTool != "" {
		label := cloneDisplayName(clones[activeTaskID])
		if n == 1 {
			if label != "" {
				return compactPreview(fmt.Sprintf("%s: Running %s", label, latestTool), 64)
			}
			return compactPreview(fmt.Sprintf("Running %s", latestTool), 64)
		}
		if label != "" {
			return compactPreview(fmt.Sprintf("%d sub-bots · %s: %s", n, label, latestTool), 64)
		}
		return compactPreview(fmt.Sprintf("%d sub-bots · Running %s", n, latestTool), 64)
	}
	if n == 1 {
		var only *activeCloneInfo
		for _, info := range clones {
			only = info
			break
		}
		if only != nil && only.LastTool != "" {
			return formatActiveClonesStatus(clones, only.TaskID, only.LastTool)
		}
		if label := cloneDisplayName(only); label != "" {
			return compactPreview(fmt.Sprintf("1 sub-bot working (%s)", label), 64)
		}
		return "1 sub-bot working"
	}
	return fmt.Sprintf("%d sub-bots working", n)
}
func (m *Manager) handleBotCreated(botID string, payload any) {
	var st struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
		Color  string `json:"color"`
	}
	if !decodePayload(payload, &st) {
		return
	}
	botID = cmp.Or(botID, st.ID)
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	name := cmp.Or(strings.TrimSpace(st.Name), botID)
	m.mu.Lock()
	m.botNames[botID] = name
	prev, ok := m.botProfiles[botID]
	idx := -1
	if ok {
		idx = prev.Index
	}
	m.botProfiles[botID] = BotProfile{ID: botID, Name: name, Avatar: st.Avatar, Color: st.Color, Index: idx}
	m.mu.Unlock()
}
func (m *Manager) handleBotDeleted(botID string, payload any) {
	if botID == "" {
		var p struct {
			ID    string `json:"id"`
			BotID string `json:"botId"`
		}
		if decodePayload(payload, &p) {
			if p.ID != "" {
				botID = p.ID
			} else {
				botID = p.BotID
			}
		}
	}
	if botID = strings.TrimSpace(botID); botID == "" {
		return
	}
	now := m.now()
	m.mu.Lock()
	var wasBusy bool
	var name string
	var startedAt time.Time
	var steps int
	var clearedTakeovers []*activeTakeoverEntry
	if run := m.botRuns[botID]; run != nil && run.Busy {
		wasBusy, name, startedAt, steps = true, run.BotName, run.StartedAt, run.StepCount
	}
	if name == "" {
		name = m.botNames[botID]
	}
	for target, entry := range m.activeTakeover {
		if entry != nil && entry.BotID == botID {
			m.cancelPendingTakeoverTimerLocked(target)
			delete(m.activeTakeover, target)
			clearedTakeovers = append(clearedTakeovers, entry)
			if m.recentlyEndedTakeovers == nil {
				m.recentlyEndedTakeovers = make(map[string]time.Time)
			}
			for _, k := range entry.AliasKeys {
				m.recentlyEndedTakeovers[k] = now
			}
		}
	}
	delete(m.botNames, botID)
	delete(m.botProfiles, botID)
	delete(m.botRuns, botID)
	delete(m.activeClones, botID)
	delete(m.activeApprovalBots, botID)
	delete(m.mainApprovalBots, botID)
	delete(m.approvalSummary, botID)
	delete(m.taskApprovals, botID)
	delete(m.recentTaskDoneAt, botID)
	if wasBusy || len(clearedTakeovers) > 0 {
		m.botStateSeq++
	}
	m.mu.Unlock()
	for _, prev := range clearedTakeovers {
		m.pushDesktopTakeoverEnd(prev)
	}
	if wasBusy || len(clearedTakeovers) > 0 {
		m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{
			allowStart:         false,
			immediateEndIfIdle: len(clearedTakeovers) > 0,
			finishedBotID:      botID,
			finishedName:       name,
			finishedStartedAt:  startedAt,
			finishedSteps:      steps,
		})
	}
}
func (m *Manager) handleBotStatus(botID string, payload any) {
	var st struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Avatar  string `json:"avatar"`
		Color   string `json:"color"`
		Status  string `json:"status"`
		Busy    bool   `json:"busy"`
		IsBusy  bool   `json:"isBusy"`
		Running bool   `json:"running"`
		Queued  int    `json:"queued"`
	}
	if ev, ok := payload.(BotStatusEvent); ok {
		st.ID, st.Name, st.Avatar, st.Color, st.Status, st.Busy, st.IsBusy, st.Running, st.Queued = ev.PushBotStatus()
	} else if !decodePayload(payload, &st) {
		return
	}
	if botID = cmp.Or(botID, st.ID); botID == "" {
		return
	}
	name, queued := cmp.Or(strings.TrimSpace(st.Name), botID), st.Queued
	queued = max(queued, 0)
	busy, now := st.Busy || st.IsBusy || st.Running || strings.EqualFold(st.Status, "busy") || strings.EqualFold(st.Status, "running"), m.now()
	m.mu.Lock()
	m.botNames[botID] = name
	prev, hadPrev := m.botProfiles[botID]
	idx := -1
	if hadPrev {
		idx = prev.Index
	}
	m.botProfiles[botID] = BotProfile{ID: botID, Name: name, Avatar: st.Avatar, Color: st.Color, Index: idx}
	run, exists := m.botRuns[botID]
	if busy {
		if !exists || !run.Busy {
			run = &botRunState{BotID: botID, BotName: name, StartedAt: now, StepCount: 0, LastPushAt: now, Queued: queued, MainBusy: true, Busy: true}
			m.botRuns[botID] = run
			m.botStateSeq++
			m.mu.Unlock()
			m.syncUnifiedBotActivity(true, "", "", time.Time{}, 0, "")
			return
		}
		wasMainBusy := run.MainBusy
		run.BotName = name
		queuedChanged := run.Queued != queued
		run.Queued, run.MainBusy = queued, true
		if !wasMainBusy {
			run.LastTool = ""
		}
		inApproval := m.activeApprovalBots[botID]
		if !wasMainBusy && !inApproval {
			run.LastPushAt = now
			m.botStateSeq++
			m.mu.Unlock()
			m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
			return
		}
		if queuedChanged && !inApproval {
			m.botStateSeq++
			m.mu.Unlock()
			m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
			return
		}
		m.mu.Unlock()
		return
	}
	if exists && run.Busy {
		wasMainBusy := run.MainBusy
		run.BotName, run.MainBusy, run.LastTool = name, false, ""
		if clones := m.activeClones[botID]; len(clones) > 0 {
			if wasMainBusy && !m.activeApprovalBots[botID] {
				run.LastPushAt = now
				m.botStateSeq++
				m.mu.Unlock()
				m.syncUnifiedBotActivity(true, "", "", time.Time{}, 0, "")
				return
			}
			m.mu.Unlock()
			return
		}
		run.Busy, run.Queued, run.RecentTools, run.ActiveCloneTaskID, run.LastCloneTool = false, 0, nil, "", ""
		startedAt, steps, replyPreview := run.StartedAt, run.StepCount, run.LastReplyPreview
		run.LastReplyPreview = ""
		m.botStateSeq++
		m.mu.Unlock()
		m.syncUnifiedBotActivity(false, botID, name, startedAt, steps, replyPreview)
		return
	}
	m.mu.Unlock()
}
func (m *Manager) handleTaskLifecycle(evtType, botID string, payload any) {
	var t struct {
		ID           string `json:"id"`
		TaskID       string `json:"taskId"`
		BotID        string `json:"botId"`
		Kind         string `json:"kind"`
		ReplyToBotID string `json:"replyToBotId"`
		Status       string `json:"status"`
		Alias        string `json:"alias"`
		Title        string `json:"title"`
		Delivery     string `json:"delivery"`
		DeviceID     string `json:"deviceId"`
		OriginHost   string `json:"originHost"`
		Harness      string `json:"harness"`
		Output       string `json:"output"`
		Error        string `json:"error"`
	}
	switch p := payload.(type) {
	case state.BotTask:
		t.ID, t.BotID, t.Kind, t.ReplyToBotID, t.Status, t.Alias, t.Title, t.Delivery, t.DeviceID, t.OriginHost, t.Harness, t.Output, t.Error = p.ID, p.BotID, p.Kind, p.ReplyToBotID, p.Status, p.Alias, p.Title, p.Delivery, p.DeviceID, p.OriginHost, p.Harness, p.Output, p.Error
	case *state.BotTask:
		if p == nil {
			return
		}
		t.ID, t.BotID, t.Kind, t.ReplyToBotID, t.Status, t.Alias, t.Title, t.Delivery, t.DeviceID, t.OriginHost, t.Harness, t.Output, t.Error = p.ID, p.BotID, p.Kind, p.ReplyToBotID, p.Status, p.Alias, p.Title, p.Delivery, p.DeviceID, p.OriginHost, p.Harness, p.Output, p.Error
	default:
		if !decodePayload(payload, &t) {
			return
		}
	}
	taskID := strings.TrimSpace(t.ID)
	zzSet(taskID == "", &taskID, strings.TrimSpace(t.TaskID))
	botID = strings.TrimSpace(botID)
	zzSet(botID == "", &botID, strings.TrimSpace(t.BotID))
	if botID == "" || taskID == "" {
		return
	}
	status := strings.ToLower(strings.TrimSpace(t.Status))
	delivery := strings.ToLower(strings.TrimSpace(t.Delivery))
	if strings.TrimSpace(t.ReplyToBotID) != "" {
		if evtType == "task_completed" {
			taskLabel := cloneDisplayName(&activeCloneInfo{TaskID: taskID, Alias: strings.TrimSpace(t.Alias), Title: strings.TrimSpace(t.Title)})
			taskBody := compactPreview(t.Output, 120)
			if status == state.TaskStatusFailed {
				taskBody = strings.TrimSpace(t.Error)
			}
			m.maybeAlertTaskCompleted(botID, taskID, taskLabel, t.Kind, t.ReplyToBotID, status, delivery, t.DeviceID, t.OriginHost, t.Harness, taskBody)
		}
		return
	}
	active := false
	if evtType != "task_completed" {
		zzSet(status == "" && evtType == "task_created", &status, state.TaskStatusQueued)
		active = isActiveCloneStatus(status)
	}
	now := m.now()
	m.mu.Lock()
	if m.activeClones == nil {
		m.activeClones = make(map[string]map[string]*activeCloneInfo)
	}
	name := cmp.Or(m.botNames[botID], botID)
	clones := m.activeClones[botID]
	if prevCount := len(clones); active {
		if clones == nil {
			clones = make(map[string]*activeCloneInfo)
			m.activeClones[botID] = clones
		}
		info, ok := clones[taskID]
		if !ok {
			m.cloneOrderSeq++
			info = &activeCloneInfo{TaskID: taskID, Order: m.cloneOrderSeq}
			clones[taskID] = info
		}
		if status != "" {
			info.Status = status
		}
		if alias := strings.TrimSpace(t.Alias); alias != "" {
			info.Alias = alias
		}
		if title := strings.TrimSpace(t.Title); title != "" {
			info.Title = title
		}
		newCount := len(clones)
		run, exists := m.botRuns[botID]
		if !exists || !run.Busy {
			run = &botRunState{BotID: botID, BotName: name, StartedAt: now, StepCount: 0, LastPushAt: now, MainBusy: false, Busy: true}
			m.botRuns[botID] = run
			m.botStateSeq++
			m.mu.Unlock()
			m.syncUnifiedBotActivity(true, "", "", time.Time{}, 0, "")
			return
		}
		m.botStateSeq++
		if !run.MainBusy && newCount != prevCount && !m.activeApprovalBots[botID] {
			run.LastPushAt = now
			m.mu.Unlock()
			m.syncUnifiedBotActivity(newCount > prevCount, "", "", time.Time{}, 0, "")
			return
		}
		if run.MainBusy && !m.activeApprovalBots[botID] {
			m.scheduleToolFlushForRemainingLocked(now, run)
		}
		m.mu.Unlock()
		return
	}
	if evtType == "task_completed" {
		if m.recentTaskDoneAt == nil {
			m.recentTaskDoneAt = make(map[string]time.Time)
		}
		m.recentTaskDoneAt[botID] = now
	}
	var removedInfo *activeCloneInfo
	var existed bool
	if clones != nil {
		removedInfo, existed = clones[taskID]
	}
	if existed {
		delete(clones, taskID)
	}
	remaining := len(clones)
	if clones != nil && remaining == 0 {
		delete(m.activeClones, botID)
	}
	taskLabel := cloneDisplayName(&activeCloneInfo{TaskID: taskID, Alias: strings.TrimSpace(t.Alias), Title: strings.TrimSpace(t.Title)})
	if taskLabel == "" && removedInfo != nil {
		taskLabel = cloneDisplayName(removedInfo)
	}
	taskBody := compactPreview(t.Output, 120)
	if status == state.TaskStatusFailed {
		taskBody = compactPreview(t.Error, 120)
	}
	taskSummary := taskBody
	if taskSummary != "" && taskLabel != "" {
		taskSummary = compactPreview(fmt.Sprintf("%s: %s", taskLabel, taskSummary), 90)
	}
	var shouldSyncEnd, shouldSyncRemaining, immediateEndIfIdle bool
	var startedAt time.Time
	var steps int
	var replyPreview string
	var clearedTakeovers []*activeTakeoverEntry
	for target, entry := range m.activeTakeover {
		if entry != nil && entry.TaskID == taskID {
			m.cancelPendingTakeoverTimerLocked(target)
			delete(m.activeTakeover, target)
			clearedTakeovers = append(clearedTakeovers, entry)
			if m.recentlyEndedTakeovers == nil {
				m.recentlyEndedTakeovers = make(map[string]time.Time)
			}
			for _, k := range entry.AliasKeys {
				m.recentlyEndedTakeovers[k] = now
			}
		}
	}
	var wasRecentlyClearedTakeover bool
	if clearedAt, ok := m.recentlyClearedTakeoverTasks[taskID]; ok {
		delete(m.recentlyClearedTakeoverTasks, taskID)
		if now.Sub(clearedAt) <= 30*time.Second {
			wasRecentlyClearedTakeover = true
		}
	}
	if len(clearedTakeovers) > 0 || wasRecentlyClearedTakeover || status == state.TaskStatusCancelled || (removedInfo != nil && removedInfo.Status == state.TaskStatusWaitingTakeover) {
		immediateEndIfIdle = true
	}
	if existed || len(clearedTakeovers) > 0 {
		if botApprs := m.taskApprovals[botID]; botApprs != nil {
			delete(botApprs, taskID)
			if len(botApprs) == 0 {
				delete(m.taskApprovals, botID)
			}
		}
		if run, exists := m.botRuns[botID]; exists && run.Busy {
			m.botStateSeq++
			if !run.MainBusy {
				if run.ActiveCloneTaskID == taskID {
					run.ActiveCloneTaskID, run.LastCloneTool = "", ""
				}
				if remaining == 0 {
					run.Busy, run.Queued, run.RecentTools, run.ActiveCloneTaskID, run.LastCloneTool = false, 0, nil, "", ""
					startedAt, steps, replyPreview = run.StartedAt, run.StepCount, cmp.Or(taskSummary, run.LastReplyPreview)
					run.LastReplyPreview = ""
					shouldSyncEnd = true
				} else if !m.activeApprovalBots[botID] {
					run.LastPushAt = now
					shouldSyncRemaining = true
				}
			} else if len(clearedTakeovers) > 0 {
				run.LastPushAt = now
				shouldSyncRemaining = true
			} else if !m.activeApprovalBots[botID] {
				m.scheduleToolFlushForRemainingLocked(now, run)
			}
		} else if len(clearedTakeovers) > 0 {
			m.botStateSeq++
			startedAt = clearedTakeovers[0].StartedAt
			shouldSyncEnd = true
		}
	}
	m.mu.Unlock()
	for _, prev := range clearedTakeovers {
		m.pushDesktopTakeoverEnd(prev)
	}
	if shouldSyncEnd {
		m.syncUnifiedBotActivityWithOptions(unifiedSyncOptions{
			allowStart:         false,
			immediateEndIfIdle: immediateEndIfIdle,
			finishedBotID:      botID,
			finishedName:       name,
			finishedStartedAt:  startedAt,
			finishedSteps:      steps,
			finishedSummary:    replyPreview,
		})
	} else if shouldSyncRemaining {
		m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
	}
	if evtType == "task_completed" {
		rawBody := taskBody
		if status == state.TaskStatusFailed {
			rawBody = strings.TrimSpace(t.Error)
		}
		m.maybeAlertTaskCompleted(botID, taskID, taskLabel, t.Kind, t.ReplyToBotID, status, delivery, t.DeviceID, t.OriginHost, t.Harness, rawBody)
	}
}
func isPushNoReplyText(s string) bool {
	clean := strings.Trim(strings.TrimSpace(s), " \t\r\n`*_\"'.。!") // i18n:allow-cjk
	return strings.EqualFold(clean, "NO_REPLY")
}

func (m *Manager) tryClaimLocalFoldWindow(key string, window time.Duration) bool {
	if m == nil || key == "" || window <= 0 {
		return true
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recentFoldedAlerts == nil {
		m.recentFoldedAlerts = make(map[string]time.Time)
	}
	if prev, ok := m.recentFoldedAlerts[key]; ok && now.Sub(prev) < window {
		return false
	}
	if len(m.recentFoldedAlerts) > 128 {
		for k, ts := range m.recentFoldedAlerts {
			if now.Sub(ts) >= window {
				delete(m.recentFoldedAlerts, k)
			}
		}
	}
	m.recentFoldedAlerts[key] = now
	return true
}

func (m *Manager) releaseLocalFoldWindow(key string) {
	if m == nil || key == "" {
		return
	}
	m.mu.Lock()
	delete(m.recentFoldedAlerts, key)
	m.mu.Unlock()
}

func inferHarnessLabelFromError(harnessName, rawErr string) string {
	if h := strings.TrimSpace(harnessName); h != "" {
		return h
	}
	low := strings.ToLower(strings.TrimSpace(rawErr))
	for _, cand := range []string{"agy", "claude", "codex", "opencode", "dsh", "pi"} {
		if strings.HasPrefix(low, cand+" ") || strings.Contains(low, " "+cand+" ") || strings.Contains(low, cand+":") {
			return cand
		}
	}
	return "Agent"
}

func normalizeAlertHostLabel(deviceID, originHost, selfHostID string) (key string, label string) {
	dev := strings.TrimSpace(deviceID)
	if dev == "" || strings.EqualFold(dev, "local") {
		dev = cmp.Or(strings.TrimSpace(originHost), strings.TrimSpace(selfHostID), "local")
	}
	dev = strings.TrimPrefix(dev, "host:")
	dev = strings.TrimPrefix(dev, "node:")
	key = strings.ToLower(strings.TrimSpace(dev))
	if key == "" {
		key = "local"
	}
	label = strings.TrimSpace(dev)
	if label == "" || strings.EqualFold(label, "local") {
		label = "this host"
	}
	return key, label
}

func (m *Manager) pushFoldedAuthRequiredAlert(botID, deviceID, originHost, harnessName, rawErr string) {
	m.mu.Lock()
	selfHost := m.selfHostID
	m.mu.Unlock()
	hostKey, hostLabel := normalizeAlertHostLabel(deviceID, originHost, selfHost)
	harnessLabel := inferHarnessLabelFromError(harnessName, rawErr)
	harnessKey := strings.ToLower(strings.TrimSpace(harnessLabel))
	foldKey := "auth_expired:" + hostKey + ":" + harnessKey
	if !m.tryClaimLocalFoldWindow(foldKey, taskAuthAlertFoldWindow) {
		return
	}
	botName := m.resolveBotProfile(botID, "").Name
	title := fmt.Sprintf("%s · Re-authentication required", botName)
	loc := &PushLoc{
		TitleKey:  LocKeyAuthExpiredTitleBot,
		TitleArgs: []string{botName},
		BodyKey:   LocKeyAuthExpiredBodyLocal,
		BodyArgs:  []string{harnessLabel, botName},
	}
	if hostLabel != "this host" {
		if resolved := compactPreview(m.resolveHostLabel(hostLabel), 48); resolved != "" {
			hostLabel = resolved
		}
		title = fmt.Sprintf("%s · Sign-in required", hostLabel)
		loc = &PushLoc{
			TitleKey:  LocKeyAuthExpiredTitleHost,
			TitleArgs: []string{hostLabel},
			BodyKey:   LocKeyAuthExpiredBodyHost,
			BodyArgs:  []string{harnessLabel, hostLabel, botName},
		}
	}
	body := fmt.Sprintf("%s login expired on %s, affecting background tasks for %s. Please sign in again.", harnessLabel, hostLabel, botName)
	collapseID := "auth-expired-" + hostKey + "-" + harnessKey
	m.pushAlertWithOptionsAndLoc(
		APSAlert{Title: title, Body: body},
		loc,
		"time-sensitive",
		collapseID,
		"pebble://bot/"+url.PathEscape(botID),
		botID,
		"",
		"task_failed",
		foldKey,
		taskAuthAlertFoldWindow,
	)
}

var (
	reUserFacingJSONRPC    = regexp.MustCompile(`(?i)\(?-32\d{3}\)?|\bjson-?rpc\b|\brpc\s+error\b|\bacp\s+session/new\s+error\b|\bexit\s+status\s+\d+\b`)
	reUserFacingInternalID = regexp.MustCompile(`\b(?:tsk|rpl)_[A-Za-z0-9_]+\b`)
)

func sanitizeUserFacingErrorSummaryWithLoc(rawErr string) (string, string) {
	trimmed := strings.TrimSpace(rawErr)
	if trimmed == "" {
		return "Task failed", LocKeyTaskFailedBodyDefault
	}
	cls := harness.ClassifyError(errors.New(trimmed), "")
	switch cls.Kind {
	case harness.ErrorKindAuthRequired:
		return "Sign-in or authorization expired. Please re-authenticate.", LocKeyErrorAuthRequired
	case harness.ErrorKindUsageLimit:
		return "Model quota or rate limit reached.", LocKeyErrorUsageLimit
	case harness.ErrorKindTimeout:
		return "Request timed out.", LocKeyErrorTimeout
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "remote device offline") || strings.Contains(low, "went offline") || strings.Contains(low, "node offline") {
		return "Execution host went offline.", LocKeyErrorHostOffline
	}
	if strings.Contains(low, "dependency task") || strings.Contains(low, "tsk_") {
		return "Waiting on an interrupted upstream task.", LocKeyErrorUpstreamTask
	}
	cleaned := reUserFacingInternalID.ReplaceAllString(trimmed, "background task")
	cleaned = reUserFacingJSONRPC.ReplaceAllString(cleaned, "")
	cleaned = strings.ReplaceAll(cleaned, "()", "")
	cleaned = strings.TrimSpace(strings.Trim(cleaned, ":-;, "))
	if cleaned == "" {
		return "Task failed", LocKeyTaskFailedBodyDefault
	}
	return compactPreview(cleaned, 120), ""
}

func sanitizeUserFacingErrorSummary(rawErr string) string {
	text, _ := sanitizeUserFacingErrorSummaryWithLoc(rawErr)
	return text
}

func (m *Manager) maybeAlertTaskCompleted(botID, taskID, taskLabel, taskKind, replyToBotID, status, delivery, deviceID, originHost, harnessName, body string) {
	if strings.EqualFold(strings.TrimSpace(taskKind), state.TaskKindRoutine) {
		return
	}
	// Product Rule: ordinary wake/receipt background sub-task failures are
	// digested by the main Bot internally and must NOT bypass it to spam the
	// user's phone lock screen. However:
	// 1. User-actionable auth-expired failures trigger a strongly folded alert.
	// 2. Standalone silent-delivery sub-tasks (which push on completion) must not
	//    invert behavior by staying silent on failure — push a sanitized failure
	//    alert for them too.
	if status == state.TaskStatusFailed {
		if harness.ClassifyError(errors.New(strings.TrimSpace(body)), "").Kind == harness.ErrorKindAuthRequired {
			m.pushFoldedAuthRequiredAlert(botID, deviceID, originHost, harnessName, body)
			return
		}
		if delivery == state.TaskDeliverySilent && strings.TrimSpace(replyToBotID) == "" {
			title := m.resolveBotProfile(botID, "").Name
			if taskLabel != "" {
				title = fmt.Sprintf("%s · %s", title, taskLabel)
			}
			errBody, errLocKey := sanitizeUserFacingErrorSummaryWithLoc(body)
			var loc *PushLoc
			if errLocKey != "" {
				loc = &PushLoc{BodyKey: errLocKey}
			}
			m.pushAlertWithLoc(APSAlert{Title: title, Body: errBody}, loc, "active", "task-"+taskID, "pebble://bot/"+url.PathEscape(botID), botID, "", "task_failed")
		}
		return
	}
	shouldNotifySilentDone := status == state.TaskStatusCompleted && delivery == state.TaskDeliverySilent && strings.TrimSpace(replyToBotID) == "" && !isPushNoReplyText(body)
	if !shouldNotifySilentDone {
		return
	}
	title := m.resolveBotProfile(botID, "").Name
	if taskLabel != "" {
		title = fmt.Sprintf("%s · %s", title, taskLabel)
	}
	preview := compactPreview(body, 120)
	var loc *PushLoc
	if preview == "" {
		preview = "Task completed"
		loc = &PushLoc{BodyKey: LocKeyTaskCompletedBodyDefault}
	}
	m.pushAlertWithLoc(APSAlert{Title: title, Body: preview}, loc, "active", "task-"+taskID, "pebble://bot/"+url.PathEscape(botID), botID, "", "task_completed")
}
func (m *Manager) handleTaskToolUse(botID string, payload any) {
	var p struct {
		BotID     string `json:"botId"`
		TaskID    string `json:"taskId"`
		Tool      string `json:"tool"`
		Alias     string `json:"alias"`
		TaskAlias string `json:"taskAlias"`
		Title     string `json:"title"`
	}
	if ev, ok := payload.(TaskToolUseEvent); ok {
		p.BotID, p.TaskID, p.Tool, p.Alias, p.TaskAlias, p.Title = ev.PushTaskToolUse()
	} else if !decodePayload(payload, &p) {
		return
	}
	botID = strings.TrimSpace(botID)
	zzSet(botID == "", &botID, strings.TrimSpace(p.BotID))
	taskID, toolName := strings.TrimSpace(p.TaskID), compactPreview(p.Tool, 64)
	if botID == "" || toolName == "" {
		return
	}
	now := m.now()
	m.mu.Lock()
	clones := m.activeClones[botID]
	if len(clones) == 0 {
		m.mu.Unlock()
		return
	}
	if taskID != "" {
		info, ok := clones[taskID]
		if !ok {
			m.mu.Unlock()
			return
		}
		if info.LastTool = toolName; info.Alias == "" {
			if alias := strings.TrimSpace(p.Alias); alias != "" {
				info.Alias = alias
			} else if alias := strings.TrimSpace(p.TaskAlias); alias != "" {
				info.Alias = alias
			}
		}
		if info.Title == "" && strings.TrimSpace(p.Title) != "" {
			info.Title = strings.TrimSpace(p.Title)
		}
	}
	name := m.botNames[botID]
	name = cmp.Or(name, botID)
	run, exists := m.botRuns[botID]
	if !exists || !run.Busy {
		run = &botRunState{BotID: botID, BotName: name, StartedAt: now, MainBusy: false, Busy: true}
		m.botRuns[botID] = run
	}
	run.StepCount++
	run.ActiveCloneTaskID, run.LastCloneTool = taskID, toolName
	if !run.MainBusy {
		run.LastTool = toolName
	}
	run.RecentTools = appendRecentTool(run.RecentTools, toolName)
	m.botStateSeq++
	if m.activeApprovalBots[botID] {
		m.mu.Unlock()
		return
	}
	if throttle := m.effectiveToolThrottleLocked(); now.Sub(m.lastBotPushAt) < throttle || now.Sub(run.LastPushAt) < throttle {
		m.scheduleToolFlushForRemainingLocked(now, run)
		m.mu.Unlock()
		return
	}
	run.LastPushAt = now
	m.cancelToolFlushLocked()
	m.mu.Unlock()
	m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
}
func (m *Manager) handleToolUse(botID string, payload any) {
	var p struct {
		BotID string `json:"botId"`
		Tool  string `json:"tool"`
	}
	if ev, ok := payload.(ToolUseEvent); ok {
		p.BotID, p.Tool = ev.PushToolUse()
	} else if !decodePayload(payload, &p) {
		return
	}
	if botID = cmp.Or(botID, p.BotID); botID == "" {
		return
	}
	toolName := compactPreview(p.Tool, 64)
	if toolName == "" {
		return
	}
	now := m.now()
	m.mu.Lock()
	name := m.botNames[botID]
	name = cmp.Or(name, botID)
	run, exists := m.botRuns[botID]
	if !exists || !run.Busy {
		run = &botRunState{BotID: botID, BotName: name, StartedAt: now, MainBusy: true, Busy: true}
		m.botRuns[botID] = run
	} else {
		run.MainBusy = true
	}
	run.StepCount++
	run.LastTool = toolName
	m.botStateSeq++
	if run.RecentTools = appendRecentTool(run.RecentTools, toolName); m.activeApprovalBots[botID] {
		m.mu.Unlock()
		return
	}
	if throttle := m.effectiveToolThrottleLocked(); now.Sub(m.lastBotPushAt) < throttle || now.Sub(run.LastPushAt) < throttle {
		m.scheduleToolFlushForRemainingLocked(now, run)
		m.mu.Unlock()
		return
	}
	run.LastPushAt = now
	m.cancelToolFlushLocked()
	m.mu.Unlock()
	m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
}
type pushMessagePayload struct {
	ID         string          `json:"id"`
	BotID      string          `json:"botId"`
	Role       string          `json:"role"`
	From       string          `json:"from"`
	Text       string          `json:"text"`
	Card       *state.ChatCard `json:"card,omitempty"`
	DurationMs int64           `json:"durationMs"`
	Tools      []string        `json:"tools"`
	Stage      *state.StageRef `json:"stage"`
	CreatedAt  string          `json:"createdAt"`
}

func isBlockingInteractiveCard(card *state.ChatCard) bool {
	if card == nil {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(card.Status))
	if status != "" && status != state.ChatCardStatusPending {
		return false
	}
	code := strings.ToLower(strings.TrimSpace(card.Code))
	switch code {
	case "takeover_progress":
		// Takeovers already dispatch dedicated takeover push + Live Activity.
		return false
	case "task_stalled", "task_recovery_confirm", "task_recovery_offline",
		"stale_schedule_confirm", "stale_wakeup_confirm",
		"vault_save_proposal", "vault_save_overwrite":
		return true
	}
	kind := strings.ToLower(strings.TrimSpace(card.Kind))
	switch kind {
	case "info", "secret_receipt":
		return false
	case "confirm", "choice", "config", "settings":
		return true
	default:
		return false
	}
}

func isUrgentBlockingCardCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "task_stalled", "task_recovery_confirm", "task_recovery_offline":
		return true
	default:
		return false
	}
}

func hasSendMessageTool(tools []string) bool {
	for _, raw := range tools {
		s := strings.ToLower(strings.TrimSpace(raw))
		if idx := strings.LastIndex(s, "×"); idx > 0 {
			s = strings.TrimSpace(s[:idx])
		}
		if s == "send_message" ||
			strings.HasSuffix(s, " send_message") ||
			strings.HasSuffix(s, ":send_message") ||
			strings.HasSuffix(s, "__send_message") ||
			strings.HasSuffix(s, "/send_message") ||
			strings.HasSuffix(s, ".send_message") {
			return true
		}
	}
	return false
}

func (m *Manager) effectiveSyncedPushGraceDelay() time.Duration {
	if m == nil {
		return 0
	}
	if m.syncedPushGraceDelay < 0 {
		return 0
	}
	if m.syncedPushGraceDelay > 0 {
		return m.syncedPushGraceDelay
	}
	return defaultSyncedPushGraceDelay
}

func (m *Manager) handleMessage(botID string, payload any, forceAlert, synced bool) {
	var msg pushMessagePayload
	if !decodePayload(payload, &msg) {
		return
	}
	botID = cmp.Or(botID, msg.BotID)
	if botID == "" {
		return
	}
	isAssistant := strings.EqualFold(msg.Role, "assistant")
	isBlockingCard := strings.EqualFold(msg.Role, "card") && isBlockingInteractiveCard(msg.Card)
	if !isAssistant && !isBlockingCard {
		return
	}
	if synced {
		if tsStr := strings.TrimSpace(msg.CreatedAt); tsStr != "" {
			ts, err := time.Parse(time.RFC3339Nano, tsStr)
			if err != nil {
				ts, err = time.Parse(time.RFC3339, tsStr)
			}
			if err == nil {
				age := m.now().Sub(ts)
				if age > syncedMessagePushMaxAge || age < -syncedMessagePushMaxAge {
					return
				}
			}
		}
		if delay := m.effectiveSyncedPushGraceDelay(); delay > 0 {
			m.scheduleSyncedMessageAlert(botID, msg, forceAlert, delay)
			return
		}
	}
	if isBlockingCard {
		m.deliverCardAlert(botID, msg)
		return
	}
	m.deliverMessageAlert(botID, msg, forceAlert)
}

func (m *Manager) scheduleSyncedMessageAlert(botID string, msg pushMessagePayload, forceAlert bool, delay time.Duration) {
	key := cmp.Or(strings.TrimSpace(msg.ID), botID+":"+compactPreview(msg.Text, 64))
	m.mu.Lock()
	if m.ctx != nil && m.ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if m.syncedTimers == nil {
		m.syncedTimers = make(map[string]*syncedPushTimerEntry)
	}
	if prev := m.syncedTimers[key]; prev != nil && prev.timer != nil {
		prev.timer.Stop()
	}
	m.syncedTimerSeq++
	gen := m.syncedTimerSeq
	var ent *syncedPushTimerEntry
	ent = &syncedPushTimerEntry{
		gen: gen,
		timer: time.AfterFunc(delay, func() {
			m.enqueueTimerAction(func() {
				m.mu.Lock()
				if cur := m.syncedTimers[key]; cur == nil || cur.gen != gen {
					m.mu.Unlock()
					return
				}
				delete(m.syncedTimers, key)
				m.mu.Unlock()
				if strings.EqualFold(msg.Role, "card") && isBlockingInteractiveCard(msg.Card) {
					m.deliverCardAlert(botID, msg)
					return
				}
				m.deliverMessageAlert(botID, msg, forceAlert)
			})
		}),
	}
	m.syncedTimers[key] = ent
	m.mu.Unlock()
}

func (m *Manager) deliverCardAlert(botID string, msg pushMessagePayload) {
	if msg.Card == nil {
		return
	}
	card := msg.Card
	name := cmp.Or(strings.TrimSpace(m.resolveBotProfile(botID, "").Name), "Bot")
	taskID := strings.TrimSpace(card.TaskID)
	taskLabel := cloneDisplayName(&activeCloneInfo{
		TaskID: taskID,
		Alias:  strings.TrimSpace(card.TaskAlias),
		Title:  strings.TrimSpace(card.TaskTitle),
	})
	if taskLabel == "" && taskID != "" {
		taskLabel = m.resolveTaskLabel(botID, taskID)
	}
	badge := compactPreview(card.Badge, 40)
	subtitle := ""
	switch {
	case taskLabel != "" && badge != "":
		subtitle = compactPreview(taskLabel+" · "+badge, 80)
	case taskLabel != "":
		subtitle = compactPreview(taskLabel, 80)
	case badge != "":
		subtitle = badge
	}
	body := compactPreview(card.Title, 120)
	if body == "" {
		body = compactPreview(card.Description, 120)
	}
	if body == "" {
		body = compactPreview(msg.Text, 120)
	}
	var loc *PushLoc
	if body == "" {
		body = "Action required"
		loc = &PushLoc{BodyKey: LocKeyCardBodyDefault}
	}

	level := "active"
	if isUrgentBlockingCardCode(card.Code) {
		level = "time-sensitive"
	}
	cardID := cmp.Or(strings.TrimSpace(card.ID), strings.TrimSpace(msg.ID))
	collapseID := "card-" + cmp.Or(cardID, botID)
	if len(collapseID) > 64 {
		collapseID = "card-" + botID
	}
	dedupKey := ""
	dedupWindow := alertDedupWindow
	if cardID != "" {
		dedupKey = "card:" + cardID
		dedupWindow = botMessageDedupWindow
	}
	m.pushAlertInternalWithLoc(
		APSAlert{Title: name, Subtitle: subtitle, Body: body},
		loc,
		level,
		collapseID,
		"pebble://bot/"+url.PathEscape(botID),
		botID,
		"",
		"card",
		dedupKey,
		dedupWindow,
		taskID,
		taskLabel,
	)
}

func (m *Manager) deliverMessageAlert(botID string, msg pushMessagePayload, forceAlert bool) {
	now, preview := m.now(), compactPreview(msg.Text, 120)
	m.mu.Lock()
	run := m.botRuns[botID]
	var dur time.Duration
	if run != nil {
		if dur = now.Sub(run.StartedAt); preview != "" {
			run.LastReplyPreview = compactPreview(preview, 90)
		}
	}
	if dur <= 0 && msg.DurationMs > 0 {
		dur = time.Duration(msg.DurationMs) * time.Millisecond
	}
	recentTaskWake := false
	if doneAt, ok := m.recentTaskDoneAt[botID]; ok {
		if now.Sub(doneAt) <= 60*time.Second {
			recentTaskWake = true
		} else {
			delete(m.recentTaskDoneAt, botID)
		}
	}
	m.mu.Unlock()
	name, from := m.resolveBotProfile(botID, "").Name, strings.ToLower(strings.TrimSpace(msg.From))
	isAutomatedReceipt := strings.HasPrefix(from, "routine:") || strings.HasPrefix(from, "task:") || strings.HasPrefix(from, "schedule") || strings.HasPrefix(from, "webhook")
	isTaskStage := msg.Stage != nil && strings.EqualFold(strings.TrimSpace(msg.Stage.Kind), "task")
	isExplicitSend := forceAlert || hasSendMessageTool(msg.Tools)
	if dur < alertMinRunDuration && !isAutomatedReceipt && !recentTaskWake && !isTaskStage && !isExplicitSend {
		return
	}
	var loc *PushLoc
	if preview == "" {
		preview = "New reply"
		loc = &PushLoc{BodyKey: LocKeyBotMessageBodyDefault}
	}
	dedupKey := ""
	dedupWindow := alertDedupWindow
	if cleanID := strings.TrimSpace(msg.ID); cleanID != "" {
		dedupKey = "bot_message:" + cleanID
		dedupWindow = botMessageDedupWindow
	}
	m.pushAlertWithOptionsAndLoc(APSAlert{Title: name, Body: preview}, loc, "active", "bot-"+botID, "pebble://bot/"+url.PathEscape(botID), botID, "", "bot_message", dedupKey, dedupWindow)
}
func (m *Manager) handleRoutineRun(botID string, payload any) {
	var run struct {
		BotID       string `json:"botId"`
		RoutineID   string `json:"routineId"`
		RoutineName string `json:"routineName"`
		Harness     string `json:"harness"`
		Status      string `json:"status"`
		Error       string `json:"error"`
	}
	if !decodePayload(payload, &run) {
		return
	}
	if botID = cmp.Or(botID, run.BotID); botID == "" || !strings.EqualFold(strings.TrimSpace(run.Status), "error") {
		return
	}
	if harness.ClassifyError(errors.New(strings.TrimSpace(run.Error)), "").Kind == harness.ErrorKindAuthRequired {
		m.pushFoldedAuthRequiredAlert(botID, "", "", run.Harness, run.Error)
		return
	}
	name, rtName := m.resolveBotProfile(botID, "").Name, strings.TrimSpace(run.RoutineName)
	zzSet(rtName == "", &rtName, strings.TrimSpace(run.RoutineID))
	errText, errLocKey := sanitizeUserFacingErrorSummaryWithLoc(run.Error)
	title := name
	if rtName != "" {
		title = fmt.Sprintf("%s · %s", name, rtName)
	}
	body := errText
	var loc *PushLoc
	if strings.TrimSpace(run.Error) == "" || errLocKey == LocKeyTaskFailedBodyDefault {
		body = "Routine failed"
		loc = &PushLoc{BodyKey: LocKeyRoutineErrorBodyDefault}
	} else if errLocKey != "" {
		loc = &PushLoc{BodyKey: errLocKey}
	}
	collapse := "routine-" + botID
	if run.RoutineID != "" {
		collapse += "-" + run.RoutineID
	}
	m.pushAlertWithLoc(APSAlert{Title: title, Body: body}, loc, "active", collapse, "pebble://bot/"+url.PathEscape(botID), botID, "", "routine_error")
}
