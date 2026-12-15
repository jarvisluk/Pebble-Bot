package hub

import (
	"bot-hub/internal/project"
	"log"
	"strings"
	"time"
)

type projectUpstreamSyncState struct {
	lastFetch      time.Time
	nextRetryAt    time.Time
	consecFailures int
	fingerprint    string
	lastErr        string
	lastLogAt      time.Time
	suppressedLogs int
}

func projectUpstreamFingerprint(up *project.UpstreamConfig) string {
	if up == nil {
		return ""
	}
	return strings.TrimSpace(up.URL) + "\x00" + strings.TrimSpace(up.CredEnvVar)
}

func projectUpstreamBackoff(base time.Duration, consecFailures int) time.Duration {
	if base <= 0 {
		base = time.Duration(project.DefaultUpstreamIntervalSec) * time.Second
	}
	maxBackoff := time.Hour
	if base > maxBackoff {
		maxBackoff = base
	}
	d := base
	for i := 1; i < consecFailures && d < maxBackoff; i++ {
		if d > maxBackoff/2 {
			d = maxBackoff
			break
		}
		d *= 2
	}
	return d
}

func compactLogError(err error) string {
	if err == nil {
		return ""
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}

func (h *Hub) recordProjectUpstreamSuccess(projectID string, up *project.UpstreamConfig, now time.Time) int {
	fp := projectUpstreamFingerprint(up)
	h.projectsMu.Lock()
	defer h.projectsMu.Unlock()
	if h.projectUpstreamState == nil {
		h.projectUpstreamState = make(map[string]*projectUpstreamSyncState)
	}
	st, ok := h.projectUpstreamState[projectID]
	if !ok {
		h.projectUpstreamState[projectID] = &projectUpstreamSyncState{
			lastFetch:   now,
			fingerprint: fp,
		}
		return 0
	}
	prevFailures := st.consecFailures
	st.lastFetch = now
	st.fingerprint = fp
	st.consecFailures = 0
	st.nextRetryAt = time.Time{}
	st.lastErr = ""
	st.lastLogAt = time.Time{}
	st.suppressedLogs = 0
	return prevFailures
}

func (h *Hub) recordProjectUpstreamFailure(projectID, fp string, interval time.Duration, now time.Time, err error) {
	errMsg := compactLogError(err)

	h.projectsMu.Lock()
	if h.projectUpstreamState == nil {
		h.projectUpstreamState = make(map[string]*projectUpstreamSyncState)
	}
	st, ok := h.projectUpstreamState[projectID]
	if !ok {
		st = &projectUpstreamSyncState{fingerprint: fp}
		h.projectUpstreamState[projectID] = st
	}
	st.lastFetch = now
	st.fingerprint = fp
	st.consecFailures++
	backoff := projectUpstreamBackoff(interval, st.consecFailures)
	st.nextRetryAt = now.Add(backoff)

	shouldLog := st.consecFailures == 1 || errMsg != st.lastErr || st.lastLogAt.IsZero() || now.Sub(st.lastLogAt) >= time.Hour
	suppressed := 0
	if shouldLog {
		suppressed = st.suppressedLogs
		st.suppressedLogs = 0
		st.lastLogAt = now
	} else {
		st.suppressedLogs++
	}
	st.lastErr = errMsg
	h.projectsMu.Unlock()

	if !shouldLog {
		return
	}
	if suppressed > 0 {
		log.Printf("[projects] periodic upstream fetch failed for %q (%d identical failures suppressed, next retry in %s): %s", projectID, suppressed, backoff, errMsg)
		return
	}
	log.Printf("[projects] periodic upstream fetch failed for %q (next retry in %s): %s", projectID, backoff, errMsg)
}
