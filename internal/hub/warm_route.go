package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"strings"
)

type WarmCacheRoute struct {
	TargetHostID string
	SessionID    string
	Reason       string
	IdleSec      int
	WarmTTLSec   int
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

func (h *Hub) ResolveWarmCacheRoute(botID string) WarmCacheRoute {
	if h == nil || h.store == nil {
		return WarmCacheRoute{}
	}
	bot, exists := h.GetBot(botID)
	if !exists {
		return WarmCacheRoute{}
	}
	if h.isLocalBotActive(botID) {
		return WarmCacheRoute{}
	}
	if remoteHost, ok := h.RemoteLiveBotHost(botID); ok {
		return WarmCacheRoute{
			TargetHostID: remoteHost,
			Reason:       "remote_live",
		}
	}

	sess, ok := h.store.Get(botID)
	if !ok || sess.ID == "" || sess.TurnCount <= 0 {
		return WarmCacheRoute{}
	}

	lastHost, lastExecAt, ok := h.store.LatestSessionWarmHost(sess.ID)
	if !ok || lastHost == "" {
		return WarmCacheRoute{}
	}
	selfHost := strings.TrimSpace(h.HostID())
	if selfHost != "" && strings.EqualFold(lastHost, selfHost) {
		return WarmCacheRoute{}
	}

	localTouch := ""
	if bot.Harness != "" {
		if binding, hasBinding, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness); err == nil && hasBinding {
			if strings.TrimSpace(binding.RuntimeSessionID) != "" && strings.TrimSpace(binding.LastCacheTouchAt) != "" {
				localTouch = state.NormalizeTimestampUTC(binding.LastCacheTouchAt)
			}
		}
	}
	if localTouch == "" && strings.TrimSpace(sess.RuntimeSessionID) != "" && strings.TrimSpace(sess.LastCacheTouchAt) != "" {
		if sess.Harness == "" || strings.EqualFold(sess.Harness, bot.Harness) {
			localTouch = state.NormalizeTimestampUTC(sess.LastCacheTouchAt)
		}
	}
	if localTouch != "" && localTouch >= lastExecAt {
		return WarmCacheRoute{}
	}

	lastExecTime, ok := parseTimestamp(lastExecAt)
	if !ok {
		return WarmCacheRoute{}
	}
	idleSec := int(h.now().Sub(lastExecTime).Seconds())
	if idleSec < 0 {
		idleSec = 0
	}

	h.lanesMu.RLock()
	sc := bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()

	target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
	var prof cachewindow.Profile
	if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
		prof = stateProfileToCacheWindow(sp)
	}
	if prof.Status == cachewindow.StatusUnsupported {
		return WarmCacheRoute{}
	}
	if prof.UpperBoundSec > 0 && idleSec >= prof.UpperBoundSec {
		return WarmCacheRoute{}
	}

	resolved := cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
		Target:             target,
		Profile:            prof,
		SessionCacheTTLSec: sess.LastCacheTTLSec,
		ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
		FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
	})
	if resolved.TTLSec <= 0 || idleSec >= resolved.TTLSec {
		return WarmCacheRoute{}
	}

	return WarmCacheRoute{
		TargetHostID: lastHost,
		SessionID:    sess.ID,
		Reason:       "warm_cache",
		IdleSec:      idleSec,
		WarmTTLSec:   resolved.TTLSec,
	}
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
