package hub

import (
	"bot-hub/internal/project"
	"cmp"
	"log"
	"strings"
	"time"
)

const projectUpstreamAlertThreshold = 3

type projectUpstreamSyncState struct {
	lastFetch        time.Time
	lastBatteryDefer time.Time
	nextRetryAt      time.Time
	consecFailures   int
	fingerprint      string
	lastErr          string
	alertedErr       string
	lastLogAt        time.Time
	suppressedLogs   int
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
	if h.projectUpstreamState == nil {
		h.projectUpstreamState = make(map[string]*projectUpstreamSyncState)
	}
	st, ok := h.projectUpstreamState[projectID]
	if !ok {
		h.projectUpstreamState[projectID] = &projectUpstreamSyncState{
			lastFetch:   now,
			fingerprint: fp,
		}
		h.projectsMu.Unlock()
		return 0
	}
	prevFailures := st.consecFailures
	st.lastFetch = now
	st.fingerprint = fp
	st.consecFailures = 0
	st.nextRetryAt = time.Time{}
	st.lastErr = ""
	st.alertedErr = ""
	st.lastLogAt = time.Time{}
	st.suppressedLogs = 0
	h.projectsMu.Unlock()
	if prevFailures >= projectUpstreamAlertThreshold {
		h.SyncSystemAlerts()
	}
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
	consec := st.consecFailures
	backoff := projectUpstreamBackoff(interval, consec)
	st.nextRetryAt = now.Add(backoff)

	shouldAlert := consec >= projectUpstreamAlertThreshold && st.alertedErr != errMsg
	if shouldAlert {
		st.alertedErr = errMsg
	}

	shouldLog := consec == 1 || errMsg != st.lastErr || st.lastLogAt.IsZero() || now.Sub(st.lastLogAt) >= time.Hour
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

	if shouldAlert && !h.isClosed() {
		projectName := projectID
		if proj, ok := h.findProjectConfig(projectID); ok {
			projectName = cmp.Or(strings.TrimSpace(proj.Name), projectID)
		}
		h.broadcast(Event{
			Type: "project_sync_failed",
			Payload: map[string]any{
				"projectId":   projectID,
				"projectName": projectName,
				"failures":    consec,
				"error":       errMsg,
			},
		})
	}
	if consec >= projectUpstreamAlertThreshold && !h.isClosed() {
		h.SyncSystemAlerts()
	}

	if !shouldLog {
		return
	}
	if suppressed > 0 {
		log.Printf("[projects] periodic upstream fetch failed for %q (%d identical failures suppressed, next retry in %s): %s", projectID, suppressed, backoff, errMsg)
		return
	}
	log.Printf("[projects] periodic upstream fetch failed for %q (next retry in %s): %s", projectID, backoff, errMsg)
}
