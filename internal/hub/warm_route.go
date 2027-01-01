package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultBotStickyHostTTLSec = 3 * 3600

	botHostAffinityStreamPrefix = "bot:host_affinity:"
	botHostAffinityEventKind    = "bot.host_affinity.updated"
)

type WarmCacheRoute struct {
	TargetHostID    string   `json:"targetHostId,omitempty"`
	SessionID       string   `json:"sessionId,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	IdleSec         int      `json:"idleSec,omitempty"`
	WarmTTLSec      int      `json:"warmTtlSec,omitempty"`
	StickyTTLSec    int      `json:"stickyTtlSec,omitempty"`
	StickyHostID    string   `json:"stickyHostId,omitempty"`
	FallbackHostIDs []string `json:"fallbackHostIds,omitempty"`
}

type ExecutionRouteOptions struct {
	TargetHostOverride string
	IsHostOffline      func(hostID string) bool
}

// InternalWarmWakeForwarder attempts to forward an internal background wakeup
// (task stall self-check, task completion wake, ripple wake, routine notify,
// deferred wakeup, etc.) to the bot's warm/sticky remote execution host so
// internal wakes never pull warm sessions back to non-owner hosts and shatter
// prompt cache.
//
// Return values:
//   - handled == true: the wake was accepted by (or ambiguously transmitted to)
//     a remote warm host; the caller must NOT execute it locally.
//   - handled == false: no remote warm host was eligible or reachable before
//     transmit; the caller should fall back to local execution.
type InternalWarmWakeForwarder func(ctx context.Context, botID, prompt string, opts SendOptions, async bool) (*harness.TurnResult, SendReceipt, bool, error)

func (h *Hub) SetInternalWarmWakeForwarder(fn InternalWarmWakeForwarder) {
	if h == nil {
		return
	}
	h.syncHookMu.Lock()
	h.internalWarmWakeForwarder = fn
	h.syncHookMu.Unlock()
}

func (h *Hub) tryForwardInternalWarmWake(ctx context.Context, botID, prompt string, opts SendOptions, async bool) (*harness.TurnResult, SendReceipt, bool, error) {
	if h == nil || h.isClosed() {
		return nil, SendReceipt{}, false, nil
	}
	if h.IsDraining() && opts.Hop == 0 {
		return nil, SendReceipt{}, false, nil
	}
	h.syncHookMu.RLock()
	fn := h.internalWarmWakeForwarder
	h.syncHookMu.RUnlock()
	if fn == nil {
		return nil, SendReceipt{}, false, nil
	}
	if ctx == nil {
		ctx = h.TurnContext()
	}
	return fn(ctx, botID, prompt, opts, async)
}

func (h *Hub) IsLocalBotActive(botID string) bool {
	return h.isLocalBotActive(botID)
}

func (h *Hub) RemoteLiveBotHost(botID string) (string, bool) {
	if h == nil {
		return "", false
	}
	st, ok := h.lookupRemoteBotLive(botID)
	if !ok {
		return "", false
	}
	host := strings.TrimSpace(st.OriginHost)
	selfHost := strings.TrimSpace(h.HostID())
	if host == "" || (selfHost != "" && strings.EqualFold(host, selfHost)) {
		return "", false
	}
	return host, true
}

func (h *Hub) recordBotHostAffinityToEventLog(rec state.BotHostAffinity) {
	if h == nil || strings.TrimSpace(rec.BotID) == "" {
		return
	}
	evLog := h.EventLog()
	if evLog == nil {
		return
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = evLog.AppendLocal(ctx, botHostAffinityStreamPrefix+strings.TrimSpace(rec.BotID), botHostAffinityEventKind, raw)
}

type botHostAffinityCursorEntry struct {
	evLog    *eventlog.Log
	evGen    uint64
	hasEvGen bool
	cursor   eventlog.HLC
	best     state.BotHostAffinity
	found    bool
}

func (h *Hub) invalidateBotHostAffinityCache(botID string) {
	if h == nil {
		return
	}
	h.botHostAffinityMu.Lock()
	h.botHostAffinityGen++
	if botID == "" {
		clear(h.botHostAffinityCache)
	} else {
		delete(h.botHostAffinityCache, botID)
	}
	h.botHostAffinityMu.Unlock()
}

func (h *Hub) latestEventLogBotHostAffinity(botID string) (state.BotHostAffinity, bool) {
	if h == nil {
		return state.BotHostAffinity{}, false
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return state.BotHostAffinity{}, false
	}
	evLog := h.EventLog()
	if evLog == nil {
		return state.BotHostAffinity{}, false
	}
	evGen := evLog.LocalAppendGen()
	h.botHostAffinityMu.Lock()
	gen := h.botHostAffinityGen
	entry := h.botHostAffinityCache[botID]
	if entry.evLog != evLog {
		entry = botHostAffinityCursorEntry{evLog: evLog}
	} else if entry.hasEvGen && entry.evGen == evGen {
		best, found := entry.best, entry.found
		h.botHostAffinityMu.Unlock()
		return best, found
	}
	cursor := entry.cursor
	best := entry.best
	found := entry.found
	h.botHostAffinityMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := evLog.QueryStream(ctx, botHostAffinityStreamPrefix+botID, cursor, 0)
	if err != nil {
		return best, found
	}
	maxHLC := cursor
	for _, ev := range events {
		if ev.HLC.Compare(maxHLC) > 0 {
			maxHLC = ev.HLC
		}
		var rec state.BotHostAffinity
		if json.Unmarshal(ev.Payload, &rec) != nil {
			continue
		}
		rec.BotID = strings.TrimSpace(rec.BotID)
		if rec.BotID == "" {
			rec.BotID = botID
		}
		rec.HostID = strings.TrimSpace(rec.HostID)
		rec.Source = strings.TrimSpace(rec.Source)
		rec.UpdatedAt = state.NormalizeTimestampUTC(rec.UpdatedAt)
		rec.LastRunAt = state.NormalizeTimestampUTC(rec.LastRunAt)
		if !found || rec.UpdatedAt >= best.UpdatedAt {
			best, found = rec, true
		}
	}
	h.botHostAffinityMu.Lock()
	if h.botHostAffinityGen == gen {
		if h.botHostAffinityCache == nil {
			h.botHostAffinityCache = make(map[string]botHostAffinityCursorEntry)
		}
		if cur := h.botHostAffinityCache[botID]; cur.evLog != evLog || maxHLC.Compare(cur.cursor) >= 0 {
			h.botHostAffinityCache[botID] = botHostAffinityCursorEntry{
				evLog:    evLog,
				evGen:    evGen,
				hasEvGen: true,
				cursor:   maxHLC,
				best:     best,
				found:    found,
			}
		}
	}
	h.botHostAffinityMu.Unlock()
	return best, found
}

func (h *Hub) RecordBotExecutionHost(botID, hostID, source string) {
	if h == nil || h.store == nil {
		return
	}
	botID = strings.TrimSpace(botID)
	hostID = strings.TrimSpace(hostID)
	if botID == "" {
		return
	}
	if source == "" {
		source = state.BotHostAffinitySourceTurn
	}
	nowUTC := h.now().UTC().Format(state.FixedWidthUTCFormat)
	rec := state.BotHostAffinity{
		BotID:     botID,
		HostID:    hostID,
		LastRunAt: nowUTC,
		Source:    source,
		UpdatedAt: nowUTC,
	}
	if hostID == "" {
		rec.LastRunAt = ""
	}
	if applied, err := h.store.UpsertBotHostAffinity(rec); err == nil && applied {
		h.recordBotHostAffinityToEventLog(rec)
		h.notifyLocalSyncChange("eventlog", "")
	}
}

func (h *Hub) SetBotManualExecutionHost(botID, rawHostID string) (state.BotHostAffinity, error) {
	if h == nil || h.store == nil {
		return state.BotHostAffinity{}, ErrHubClosed
	}
	botID = strings.TrimSpace(botID)
	if _, exists := h.GetBot(botID); !exists {
		return state.BotHostAffinity{}, ErrBotNotFound
	}
	target := strings.TrimSpace(rawHostID)
	nowUTC := h.now().UTC().Format(state.FixedWidthUTCFormat)
	var rec state.BotHostAffinity
	if target == "" || strings.EqualFold(target, "auto") || strings.EqualFold(target, "reset") {
		rec = state.BotHostAffinity{
			BotID:     botID,
			HostID:    "",
			LastRunAt: "",
			Source:    state.BotHostAffinitySourceManualReset,
			UpdatedAt: nowUTC,
		}
	} else {
		if strings.EqualFold(target, "local") {
			target = strings.TrimSpace(h.HostID())
		}
		rec = state.BotHostAffinity{
			BotID:     botID,
			HostID:    target,
			LastRunAt: nowUTC,
			Source:    state.BotHostAffinitySourceManual,
			UpdatedAt: nowUTC,
		}
	}
	if _, err := h.store.UpsertBotHostAffinity(rec); err != nil {
		return state.BotHostAffinity{}, err
	}
	h.recordBotHostAffinityToEventLog(rec)
	h.notifyLocalSyncChange("eventlog", "")
	return rec, nil
}

func (h *Hub) BotExecutionHostSnapshot(botID string) (state.BotHostAffinity, bool) {
	if h == nil || h.store == nil {
		return state.BotHostAffinity{}, false
	}
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return state.BotHostAffinity{}, false
	}
	sess, hasSess := h.store.Get(botID)
	bot, hasBot := h.GetBot(botID)
	return h.botExecutionHostSnapshotWithContext(botID, bot, hasBot, sess, hasSess)
}

func (h *Hub) botExecutionHostSnapshotWithContext(botID string, bot config.BotConfig, hasBot bool, sess state.SessionRecord, hasSess bool) (state.BotHostAffinity, bool) {
	var best state.BotHostAffinity
	found := false
	if dbRec, ok, err := h.store.GetBotHostAffinity(botID); err == nil && ok {
		best, found = dbRec, true
	}
	if evRec, ok := h.latestEventLogBotHostAffinity(botID); ok {
		if !found || evRec.UpdatedAt > best.UpdatedAt {
			best, found = evRec, true
			_, _ = h.store.UpsertBotHostAffinity(evRec)
		}
	}

	msgHost, msgAt := "", ""
	if hasSess && sess.ID != "" && sess.TurnCount > 0 {
		if lh, la, ok := h.store.LatestSessionWarmHost(sess.ID); ok {
			msgHost, msgAt = lh, la
		}
	}
	if msgHost == "" {
		if lh, la, ok := h.store.LatestBotExecutionHost(botID); ok {
			msgHost, msgAt = lh, la
		}
	}
	if msgHost != "" && msgAt != "" {
		if !found || msgAt > best.UpdatedAt {
			best = state.BotHostAffinity{
				BotID:     botID,
				HostID:    msgHost,
				LastRunAt: msgAt,
				Source:    state.BotHostAffinitySourceTurn,
				UpdatedAt: msgAt,
			}
			found = true
		}
	}

	if hasBot && hasSess && sess.ID != "" {
		selfHost := strings.TrimSpace(h.HostID())
		if ownerHost := strings.TrimSpace(sess.OwnerHost); ownerHost != "" {
			ownerTouch := state.NormalizeTimestampUTC(sess.LastActiveAt)
			if ownerTouch == "" {
				ownerTouch = state.NormalizeTimestampUTC(sess.CreatedAt)
			}
			if ownerTouch != "" && (!found || ownerTouch > best.UpdatedAt) {
				best = state.BotHostAffinity{
					BotID:     botID,
					HostID:    ownerHost,
					LastRunAt: ownerTouch,
					Source:    state.BotHostAffinitySourceTurn,
					UpdatedAt: ownerTouch,
				}
				found = true
			}
		}
		localTouch := ""
		if bot.Harness != "" {
			if binding, hasBinding, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness); err == nil && hasBinding {
				bHost := strings.TrimSpace(binding.HostID)
				if bHost != "" {
					bTouch := state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
					if bTouch == "" {
						bTouch = state.NormalizeTimestampUTC(binding.UpdatedAt)
					}
					if bTouch != "" && (!found || bTouch > best.UpdatedAt) {
						best = state.BotHostAffinity{
							BotID:     botID,
							HostID:    bHost,
							LastRunAt: bTouch,
							Source:    state.BotHostAffinitySourceTurn,
							UpdatedAt: bTouch,
						}
						found = true
					}
				}
				if (bHost == "" || selfHost == "" || strings.EqualFold(bHost, selfHost)) &&
					strings.TrimSpace(binding.RuntimeSessionID) != "" && strings.TrimSpace(binding.LastCacheTouchAt) != "" {
					localTouch = state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
				}
			}
		}
		if localTouch == "" && strings.TrimSpace(sess.RuntimeSessionID) != "" && strings.TrimSpace(sess.LastCacheTouchAt) != "" {
			if sess.Harness == "" || strings.EqualFold(sess.Harness, bot.Harness) {
				localTouch = state.NormalizeTimestampUTC(sess.LastCacheTouchAt)
			}
		}
		if localTouch != "" && selfHost != "" {
			if !found || localTouch > best.UpdatedAt {
				best = state.BotHostAffinity{
					BotID:     botID,
					HostID:    selfHost,
					LastRunAt: localTouch,
					Source:    state.BotHostAffinitySourceTurn,
					UpdatedAt: localTouch,
				}
				found = true
			}
		}
	}

	if !found {
		return state.BotHostAffinity{}, false
	}
	if best.Source == state.BotHostAffinitySourceManualReset || best.HostID == "" {
		return best, false
	}
	return best, true
}

func sliceContainsFoldTrimmed(list []string, target string) bool {
	for _, raw := range list {
		if k := strings.TrimSpace(raw); k != "" && strings.EqualFold(k, target) {
			return true
		}
	}
	return false
}

func priorityRemoteHostsBeforeSelf(sched MeshDeviceSchedule, selfHost, excludeHost string, isClientOnly bool, isHostOffline func(string) bool) []string {
	if len(sched.DeviceOrder) == 0 {
		return nil
	}
	selfKey := strings.TrimSpace(selfHost)
	excludeKey := strings.TrimSpace(excludeHost)
	useOnDemandMap := len(sched.OnDemandDevices) > 8
	var onDemand map[string]struct{}
	if useOnDemandMap {
		onDemand = make(map[string]struct{}, len(sched.OnDemandDevices))
		for _, raw := range sched.OnDemandDevices {
			if k := strings.ToLower(strings.TrimSpace(raw)); k != "" {
				onDemand[k] = struct{}{}
			}
		}
	}
	useSeenMap := len(sched.DeviceOrder) > 8
	var seen map[string]struct{}
	if useSeenMap {
		seen = make(map[string]struct{}, len(sched.DeviceOrder))
	}
	var out []string
	for _, raw := range sched.DeviceOrder {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if useSeenMap {
			k := strings.ToLower(id)
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			if useOnDemandMap {
				if _, skip := onDemand[k]; skip {
					continue
				}
			} else if sliceContainsFoldTrimmed(sched.OnDemandDevices, id) {
				continue
			}
		} else {
			if sliceContainsFoldTrimmed(out, id) {
				continue
			}
			if useOnDemandMap {
				if _, skip := onDemand[strings.ToLower(id)]; skip {
					continue
				}
			} else if sliceContainsFoldTrimmed(sched.OnDemandDevices, id) {
				continue
			}
		}
		if selfKey != "" && strings.EqualFold(id, selfKey) {
			if !isClientOnly {
				break
			}
			continue
		}
		if excludeKey != "" && strings.EqualFold(id, excludeKey) {
			continue
		}
		if isHostOffline != nil && isHostOffline(id) {
			continue
		}
		if out == nil {
			out = make([]string, 0, len(sched.DeviceOrder))
		}
		out = append(out, id)
	}
	return out
}

func (h *Hub) ResolveWarmCacheRoute(botID string) WarmCacheRoute {
	return h.ResolveExecutionRoute(botID, ExecutionRouteOptions{})
}

func (h *Hub) ResolveExecutionRoute(botID string, opts ExecutionRouteOptions) WarmCacheRoute {
	_, _, route, _ := h.resolveBotHostView(botID, opts, false)
	return route
}

// ResolveBotHostView computes affinity, route, and schedule snapshots once for callers
// such as GET /api/bots/{id}/host that need all three together.
func (h *Hub) ResolveBotHostView(botID string, opts ExecutionRouteOptions) (state.BotHostAffinity, bool, WarmCacheRoute, MeshDeviceSchedule) {
	return h.resolveBotHostView(botID, opts, true)
}

func (h *Hub) resolveBotHostView(botID string, opts ExecutionRouteOptions, includeAffinity bool) (state.BotHostAffinity, bool, WarmCacheRoute, MeshDeviceSchedule) {
	if h == nil || h.store == nil {
		return state.BotHostAffinity{}, false, WarmCacheRoute{}, MeshDeviceSchedule{}
	}
	bot, exists := h.GetBot(botID)
	if !exists {
		return state.BotHostAffinity{}, false, WarmCacheRoute{}, MeshDeviceSchedule{}
	}
	var (
		affinity  state.BotHostAffinity
		hasSticky bool
		sess      state.SessionRecord
		hasSess   bool
		sessLoaded bool
	)
	loadSess := func() {
		if !sessLoaded {
			sess, hasSess = h.store.Get(botID)
			sessLoaded = true
		}
	}
	if includeAffinity {
		loadSess()
		affinity, hasSticky = h.botExecutionHostSnapshotWithContext(botID, bot, true, sess, hasSess)
	}
	sched := h.MeshDeviceScheduleSnapshot()
	if h.isLocalBotActive(botID) {
		return affinity, hasSticky, WarmCacheRoute{Reason: "local_active", StickyTTLSec: DefaultBotStickyHostTTLSec}, sched
	}
	if remoteHost, ok := h.RemoteLiveBotHost(botID); ok {
		return affinity, hasSticky, WarmCacheRoute{
			TargetHostID: remoteHost,
			Reason:       "remote_live",
			StickyTTLSec: DefaultBotStickyHostTTLSec,
		}, sched
	}

	selfHost := strings.TrimSpace(h.HostID())
	isClientOnly := h.IsLocalPeerClientOnly()
	stickyTTLSec := DefaultBotStickyHostTTLSec
	loadSess()
	sessID := ""
	if hasSess {
		sessID = sess.ID
	}

	allocateByPriority := func(reason, excludeHost string, idleSec int) WarmCacheRoute {
		cands := priorityRemoteHostsBeforeSelf(sched, selfHost, excludeHost, isClientOnly, opts.IsHostOffline)
		if len(cands) == 0 {
			return WarmCacheRoute{
				SessionID:    sessID,
				Reason:       reason,
				IdleSec:      idleSec,
				StickyTTLSec: stickyTTLSec,
			}
		}
		return WarmCacheRoute{
			TargetHostID:    cands[0],
			SessionID:       sessID,
			Reason:          reason,
			IdleSec:         idleSec,
			StickyTTLSec:    stickyTTLSec,
			FallbackHostIDs: cands[1:],
		}
	}

	if override := strings.TrimSpace(opts.TargetHostOverride); override != "" {
		if strings.EqualFold(override, "auto") || strings.EqualFold(override, "reset") {
			_, _ = h.SetBotManualExecutionHost(botID, "auto")
			return affinity, hasSticky, allocateByPriority("manual_rebalance", "", 0), sched
		}
		if strings.EqualFold(override, "local") || (selfHost != "" && strings.EqualFold(override, selfHost)) {
			_, _ = h.SetBotManualExecutionHost(botID, selfHost)
			return affinity, hasSticky, WarmCacheRoute{
				SessionID:    sessID,
				Reason:       "manual_local",
				StickyTTLSec: stickyTTLSec,
				StickyHostID: selfHost,
			}, sched
		}
		_, _ = h.SetBotManualExecutionHost(botID, override)
		if opts.IsHostOffline != nil && opts.IsHostOffline(override) {
			return affinity, hasSticky, allocateByPriority("manual_offline_priority", override, 0), sched
		}
		return affinity, hasSticky, WarmCacheRoute{
			TargetHostID:    override,
			SessionID:       sessID,
			Reason:          "manual_switch",
			StickyTTLSec:    stickyTTLSec,
			StickyHostID:    override,
			FallbackHostIDs: priorityRemoteHostsBeforeSelf(sched, selfHost, override, isClientOnly, opts.IsHostOffline),
		}, sched
	}

	if !includeAffinity {
		affinity, hasSticky = h.botExecutionHostSnapshotWithContext(botID, bot, true, sess, hasSess)
	}
	if !hasSticky || strings.TrimSpace(affinity.HostID) == "" {
		return affinity, hasSticky, allocateByPriority("device_order_priority", "", 0), sched
	}

	lastHost := strings.TrimSpace(affinity.HostID)
	tsStr := strings.TrimSpace(affinity.LastRunAt)
	if tsStr == "" {
		tsStr = strings.TrimSpace(affinity.UpdatedAt)
	}
	lastExecTime, ok := parseTimestamp(tsStr)
	if !ok {
		return affinity, hasSticky, allocateByPriority("device_order_priority", "", 0), sched
	}
	idleSec := int(h.now().Sub(lastExecTime).Seconds())
	if idleSec < 0 {
		idleSec = 0
	}
	if idleSec >= stickyTTLSec {
		return affinity, hasSticky, allocateByPriority("sticky_expired_priority", "", idleSec), sched
	}

	if selfHost != "" && strings.EqualFold(lastHost, selfHost) {
		return affinity, hasSticky, WarmCacheRoute{
			SessionID:    sessID,
			Reason:       "sticky_local",
			IdleSec:      idleSec,
			StickyTTLSec: stickyTTLSec,
			StickyHostID: selfHost,
		}, sched
	}

	if opts.IsHostOffline != nil && opts.IsHostOffline(lastHost) {
		r := allocateByPriority("sticky_offline_priority", lastHost, idleSec)
		r.StickyHostID = lastHost
		return affinity, hasSticky, r, sched
	}

	warmTTLSec := 0
	reason := "sticky_host"
	if affinity.Source == state.BotHostAffinitySourceManual {
		reason = "manual_sticky"
	} else if hasSess && sess.ID != "" {
		h.lanesMu.RLock()
		sc := bot.EffectiveSessionContext(h.cfg)
		h.lanesMu.RUnlock()

		target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
		var prof cachewindow.Profile
		if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
			prof = stateProfileToCacheWindow(sp)
		}
		if prof.Status != cachewindow.StatusUnsupported && !(prof.UpperBoundSec > 0 && idleSec >= prof.UpperBoundSec) {
			resolved := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
				Target:             target,
				Profile:            prof,
				SessionCacheTTLSec: sess.LastCacheTTLSec,
				ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
				FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
			})
			warmTTLSec = resolved.TTLSec
			if resolved.TTLSec > 0 && idleSec < resolved.TTLSec {
				reason = "warm_cache"
			}
		}
	}

	return affinity, hasSticky, WarmCacheRoute{
		TargetHostID:    lastHost,
		SessionID:       sessID,
		Reason:          reason,
		IdleSec:         idleSec,
		WarmTTLSec:      warmTTLSec,
		StickyTTLSec:    stickyTTLSec,
		StickyHostID:    lastHost,
		FallbackHostIDs: priorityRemoteHostsBeforeSelf(sched, selfHost, lastHost, isClientOnly, opts.IsHostOffline),
	}, sched
}

func (h *Hub) ReadInboundAttachmentForForward(botID, mediaID string) (filename, filePath string, ok bool) {
	if h == nil {
		return "", "", false
	}
	id := strings.TrimSpace(mediaID)
	if id == "" {
		return "", "", false
	}
	h.inboundAttsMu.Lock()
	entry, inMem := h.inboundAtts[id]
	h.inboundAttsMu.Unlock()
	if inMem && strings.TrimSpace(entry.att.Path) != "" {
		if st, err := os.Stat(entry.att.Path); err == nil && !st.IsDir() {
			name := strings.TrimSpace(entry.att.Name)
			if name == "" {
				name = filepath.Base(entry.att.Path)
			}
			return name, entry.att.Path, true
		}
	}
	if h.store != nil {
		if rec, found, err := h.store.GetAttachment(id); err == nil && found && rec.Status != state.AttachmentStatusDeleted {
			if rec.BotID != "" && botID != "" && rec.BotID != botID {
				return "", "", false
			}
			storagePath := filepath.Join(h.mediaDir, rec.StorageMediaID())
			if st, serr := os.Stat(storagePath); serr == nil && !st.IsDir() {
				name := strings.TrimSpace(rec.Filename)
				if name == "" {
					name = filepath.Base(storagePath)
				}
				return name, storagePath, true
			}
		}
	}
	return "", "", false
}
