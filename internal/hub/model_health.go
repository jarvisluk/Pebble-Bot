package hub

import (
	"bot-hub/internal/harness"
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	ModelFailureKindAuth      = "auth"
	ModelFailureKindQuota     = "quota_429"
	ModelFailureKindCrash     = "crash"
	ModelFailureKindTransient = "transient"

	defaultModelFailureWindow  = 15 * time.Minute
	maxModelFailureEvents      = 2048
	concentratedFailThreshold  = 3
	concentratedScopeThreshold = 2
)

type modelFailureEvent struct {
	At      time.Time
	Harness string
	Model   string
	Kind    string
	BotID   string
	TaskID  string
}

type TaskRetryCrashStats struct {
	AutoRetries     int `json:"autoRetries"`
	CrashRecoveries int `json:"crashRecoveries"`
}

type ModelFailureWindowSummary struct {
	WindowMinutes       int            `json:"windowMinutes"`
	Harness             string         `json:"harness,omitempty"`
	Model               string         `json:"model,omitempty"`
	SameModelFailures   int            `json:"sameModelFailures"`
	SameModelTasks      int            `json:"sameModelTasks"`
	SameModelBots       int            `json:"sameModelBots"`
	SameHarnessFailures int            `json:"sameHarnessFailures"`
	SameHarnessTasks    int            `json:"sameHarnessTasks"`
	SameHarnessBots     int            `json:"sameHarnessBots"`
	ByKind              map[string]int `json:"byKind,omitempty"`
	ModelByKind         map[string]int `json:"modelByKind,omitempty"`
	Concentrated        bool           `json:"concentrated"`
	Recommendation      string         `json:"recommendation,omitempty"`
}

func ClassifyModelFailureKind(err error, isCrash bool) string {
	if isCrash {
		return ModelFailureKindCrash
	}
	if err == nil {
		return ""
	}
	var ce harness.ClassifiedError
	if errors.As(err, &ce) && ce.Kind != harness.ErrorKindNone {
		switch ce.Kind {
		case harness.ErrorKindAuthRequired:
			return ModelFailureKindAuth
		case harness.ErrorKindUsageLimit:
			return ModelFailureKindQuota
		case harness.ErrorKindTransient, harness.ErrorKindTimeout:
			return ModelFailureKindTransient
		}
		return ""
	}
	switch harness.ClassifyError(err, "").Kind {
	case harness.ErrorKindAuthRequired:
		return ModelFailureKindAuth
	case harness.ErrorKindUsageLimit:
		return ModelFailureKindQuota
	case harness.ErrorKindTransient, harness.ErrorKindTimeout:
		return ModelFailureKindTransient
	default:
		return ""
	}
}

func (h *Hub) RecordModelHarnessFailure(harnessKey, model, kind, botID, taskID string) {
	if h == nil {
		return
	}
	hk := strings.ToLower(strings.TrimSpace(harnessKey))
	m := strings.ToLower(strings.TrimSpace(model))
	k := strings.TrimSpace(kind)
	if (hk == "" && m == "") || k == "" {
		return
	}
	now := h.now().UTC()
	cutoff := now.Add(-defaultModelFailureWindow)

	h.modelFailuresMu.Lock()
	defer h.modelFailuresMu.Unlock()
	h.pruneModelFailuresLocked(cutoff)
	if len(h.modelFailures) >= maxModelFailureEvents {
		copy(h.modelFailures, h.modelFailures[1:])
		h.modelFailures = h.modelFailures[:len(h.modelFailures)-1]
	}
	h.modelFailures = append(h.modelFailures, modelFailureEvent{
		At:      now,
		Harness: hk,
		Model:   m,
		Kind:    k,
		BotID:   strings.TrimSpace(botID),
		TaskID:  strings.TrimSpace(taskID),
	})
}

func (h *Hub) pruneModelFailuresLocked(cutoff time.Time) {
	if len(h.modelFailures) == 0 {
		return
	}
	keep := 0
	for keep < len(h.modelFailures) && h.modelFailures[keep].At.Before(cutoff) {
		keep++
	}
	if keep == 0 {
		return
	}
	if keep >= len(h.modelFailures) {
		h.modelFailures = h.modelFailures[:0]
		return
	}
	copy(h.modelFailures, h.modelFailures[keep:])
	h.modelFailures = h.modelFailures[:len(h.modelFailures)-keep]
}

func (h *Hub) QueryModelHarnessFailureWindow(harnessKey, model string) ModelFailureWindowSummary {
	hk := strings.ToLower(strings.TrimSpace(harnessKey))
	m := strings.ToLower(strings.TrimSpace(model))
	out := ModelFailureWindowSummary{
		WindowMinutes: int(defaultModelFailureWindow / time.Minute),
		Harness:       strings.TrimSpace(harnessKey),
		Model:         strings.TrimSpace(model),
		ByKind:        make(map[string]int),
		ModelByKind:   make(map[string]int),
	}
	if h == nil || (hk == "" && m == "") {
		return out
	}
	now := h.now().UTC()
	cutoff := now.Add(-defaultModelFailureWindow)

	h.modelFailuresMu.Lock()
	h.pruneModelFailuresLocked(cutoff)
	events := make([]modelFailureEvent, len(h.modelFailures))
	copy(events, h.modelFailures)
	h.modelFailuresMu.Unlock()

	harnessTasks := make(map[string]struct{})
	harnessBots := make(map[string]struct{})
	modelTasks := make(map[string]struct{})
	modelBots := make(map[string]struct{})

	for _, ev := range events {
		if ev.At.Before(cutoff) {
			continue
		}
		if hk != "" && ev.Harness == hk {
			out.SameHarnessFailures++
			out.ByKind[ev.Kind]++
			if ev.TaskID != "" {
				harnessTasks[ev.TaskID] = struct{}{}
			}
			if ev.BotID != "" {
				harnessBots[ev.BotID] = struct{}{}
			}
		}
		if m != "" && ev.Model == m && (hk == "" || ev.Harness == hk) {
			out.SameModelFailures++
			out.ModelByKind[ev.Kind]++
			if ev.TaskID != "" {
				modelTasks[ev.TaskID] = struct{}{}
			}
			if ev.BotID != "" {
				modelBots[ev.BotID] = struct{}{}
			}
		}
	}
	out.SameHarnessTasks = len(harnessTasks)
	out.SameHarnessBots = len(harnessBots)
	out.SameModelTasks = len(modelTasks)
	out.SameModelBots = len(modelBots)

	modelConcentrated := m != "" && (out.SameModelFailures >= concentratedFailThreshold ||
		out.SameModelTasks >= concentratedScopeThreshold ||
		out.SameModelBots >= concentratedScopeThreshold ||
		out.ModelByKind[ModelFailureKindAuth] >= concentratedScopeThreshold)
	harnessConcentrated := hk != "" && (out.SameHarnessFailures >= concentratedFailThreshold ||
		out.SameHarnessTasks >= concentratedScopeThreshold ||
		out.SameHarnessBots >= concentratedScopeThreshold ||
		out.ByKind[ModelFailureKindAuth] >= concentratedScopeThreshold)

	if modelConcentrated || harnessConcentrated {
		out.Concentrated = true
		target := strings.TrimSpace(harnessKey)
		if strings.TrimSpace(model) != "" {
			if target != "" {
				target += "/" + strings.TrimSpace(model)
			} else {
				target = strings.TrimSpace(model)
			}
		}
		target = cmp.Or(target, "this model/harness")
		out.Recommendation = fmt.Sprintf("Concentrated failures detected on %s in the last %dm: switch to a fallback model/harness or pause new dispatches to it.", target, out.WindowMinutes)
	}
	return out
}

func (h *Hub) RecordTaskAutoRetry(taskID string) int {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return 0
	}
	h.tasksMu.Lock()
	st := h.taskStateLocked(strings.TrimSpace(taskID))
	st.autoRetryCount++
	cnt := st.autoRetryCount
	h.tasksMu.Unlock()
	return cnt
}

func (h *Hub) RecordTaskCrashRecovery(taskID string, floorCount int) int {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return max(floorCount, 0)
	}
	h.tasksMu.Lock()
	st := h.taskStateLocked(strings.TrimSpace(taskID))
	st.crashRecoveryCount++
	if floorCount > st.crashRecoveryCount {
		st.crashRecoveryCount = floorCount
	}
	cnt := st.crashRecoveryCount
	h.tasksMu.Unlock()
	return cnt
}

func (h *Hub) seedTaskCrashRecovery(taskID string, count int) {
	if h == nil || strings.TrimSpace(taskID) == "" || count <= 0 {
		return
	}
	h.tasksMu.Lock()
	st := h.taskStateLocked(strings.TrimSpace(taskID))
	if count > st.crashRecoveryCount {
		st.crashRecoveryCount = count
	}
	h.tasksMu.Unlock()
}

func (h *Hub) TaskRetryCrashSnapshot(taskID string) TaskRetryCrashStats {
	if h == nil || strings.TrimSpace(taskID) == "" {
		return TaskRetryCrashStats{}
	}
	h.tasksMu.RLock()
	st := h.getTaskStateLocked(strings.TrimSpace(taskID))
	var out TaskRetryCrashStats
	if st != nil {
		out.AutoRetries = st.autoRetryCount
		out.CrashRecoveries = st.crashRecoveryCount
	}
	h.tasksMu.RUnlock()
	return out
}

func formatFailureKindBreakdown(byKind map[string]int) string {
	if len(byKind) == 0 {
		return ""
	}
	order := []string{ModelFailureKindAuth, ModelFailureKindQuota, ModelFailureKindCrash, ModelFailureKindTransient}
	var parts []string
	for _, k := range order {
		if n := byKind[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", k, n))
		}
	}
	return strings.Join(parts, ", ")
}

func (h *Hub) FormatModelHarnessFailureContext(harnessKey, model, taskID string, err error, isCrash bool) string {
	stats := h.TaskRetryCrashSnapshot(taskID)
	return h.FormatModelHarnessFailureContextWithCounts(harnessKey, model, stats.AutoRetries, stats.CrashRecoveries, taskID != "", err, isCrash)
}

func (h *Hub) FormatModelHarnessFailureContextWithCounts(harnessKey, model string, autoRetries, crashRecoveries int, hasTask bool, err error, isCrash bool) string {
	if h == nil {
		return ""
	}
	kind := ClassifyModelFailureKind(err, isCrash)
	summary := h.QueryModelHarnessFailureWindow(harnessKey, model)
	if kind == "" && autoRetries == 0 && crashRecoveries == 0 && summary.SameHarnessFailures == 0 && summary.SameModelFailures == 0 {
		return ""
	}
	var lines []string
	if hasTask || autoRetries > 0 || crashRecoveries > 0 {
		lines = append(lines, fmt.Sprintf("Task recovery history: autoRetries=%d, crashRecoveries=%d", autoRetries, crashRecoveries))
	}
	if summary.SameHarnessFailures > 0 || summary.SameModelFailures > 0 {
		var scopeParts []string
		if strings.TrimSpace(model) != "" && summary.SameModelFailures > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("model %s: %d failure(s) across %d task(s), %d bot(s)",
				strings.TrimSpace(model), summary.SameModelFailures, summary.SameModelTasks, summary.SameModelBots))
		}
		if strings.TrimSpace(harnessKey) != "" && summary.SameHarnessFailures > 0 {
			scopeParts = append(scopeParts, fmt.Sprintf("harness %s: %d failure(s) across %d task(s), %d bot(s)",
				strings.TrimSpace(harnessKey), summary.SameHarnessFailures, summary.SameHarnessTasks, summary.SameHarnessBots))
		}
		line := fmt.Sprintf("Last %dm global failures: %s", summary.WindowMinutes, strings.Join(scopeParts, "; "))
		if bd := formatFailureKindBreakdown(summary.ByKind); bd != "" {
			line += fmt.Sprintf(" [%s]", bd)
		} else if bd := formatFailureKindBreakdown(summary.ModelByKind); bd != "" {
			line += fmt.Sprintf(" [%s]", bd)
		}
		lines = append(lines, line)
	}
	if summary.Concentrated && summary.Recommendation != "" {
		lines = append(lines, "Recommendation: "+summary.Recommendation)
	}
	return strings.Join(lines, "\n")
}
