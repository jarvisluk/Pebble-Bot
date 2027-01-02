package hub

import (
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"bot-hub/internal/vault"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	SystemAlertCodeProjectDiverged   = "project_diverged"
	SystemAlertCodeProjectSyncFailed = "project_sync_failed"
	SystemAlertCodeModelQuotaWarning = "model_quota_warning"
	SystemAlertCodeFileConflict      = "file_conflict"
	SystemAlertCodeVaultConflict     = "vault_conflict"
	SystemAlertCodeUpdateRollback    = "update_rollback"
)

const (
	SystemAlertSeverityWarning  = "warning"
	SystemAlertSeverityCritical = "critical"
)

const quotaAlertStaleWindow = 24 * time.Hour

// SystemAlertActionTarget describes the client navigation target that lets the
// user jump directly from the topbar reminder to resolve the exception.
type SystemAlertActionTarget struct {
	Kind     string `json:"kind"`
	Tab      string `json:"tab"`
	SubTab   string `json:"subTab,omitempty"`
	DeepLink string `json:"deepLink,omitempty"`
}

// SystemAlert is the unified structured representation of an active
// system-level exception across Web, Apple, and Android clients.
type SystemAlert struct {
	ID           string                  `json:"id"`
	Code         string                  `json:"code"`
	Severity     string                  `json:"severity"`
	Title        string                  `json:"title,omitempty"`
	Message      string                  `json:"message,omitempty"`
	OccurredAt   string                  `json:"occurredAt,omitempty"`
	Count        int                     `json:"count,omitempty"`
	Fingerprint  string                  `json:"fingerprint,omitempty"`
	Dismissible  bool                    `json:"dismissible,omitempty"`
	Meta         map[string]any          `json:"meta,omitempty"`
	ActionTarget SystemAlertActionTarget `json:"actionTarget"`
}

type systemAlertDispatchMark struct {
	Code        string
	Severity    string
	Fingerprint string
}

func systemAlertSeverityRank(sev string) int {
	if strings.EqualFold(strings.TrimSpace(sev), SystemAlertSeverityCritical) {
		return 2
	}
	return 1
}

func systemAlertCodeOrder(code string) int {
	switch code {
	case SystemAlertCodeUpdateRollback:
		return 1
	case SystemAlertCodeVaultConflict:
		return 2
	case SystemAlertCodeFileConflict:
		return 3
	case SystemAlertCodeModelQuotaWarning:
		return 4
	case SystemAlertCodeProjectDiverged:
		return 5
	case SystemAlertCodeProjectSyncFailed:
		return 6
	default:
		return 99
	}
}

func hashSystemAlertParts(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(strings.TrimSpace(p)))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// SetUpdateRollbackProvider registers the callback that supplies any active
// post-update crash rollback event so system alert aggregation can surface it
// on startup without tight coupling to channel's update manager.
func (h *Hub) SetUpdateRollbackProvider(fn func() *update.RollbackEvent) {
	if h == nil {
		return
	}
	h.systemAlertsMu.Lock()
	h.updateRollbackProvider = fn
	h.systemAlertsMu.Unlock()
	h.SyncSystemAlerts()
}

// HasUpdateRollbackProvider reports whether an update rollback provider is already wired.
func (h *Hub) HasUpdateRollbackProvider() bool {
	if h == nil {
		return false
	}
	h.systemAlertsMu.Lock()
	defer h.systemAlertsMu.Unlock()
	return h.updateRollbackProvider != nil
}

func (h *Hub) updateRollbackEvent() *update.RollbackEvent {
	if h == nil {
		return nil
	}
	h.systemAlertsMu.Lock()
	fn := h.updateRollbackProvider
	h.systemAlertsMu.Unlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func (h *Hub) peekVaultConflicts() []vault.SyncConflict {
	if h == nil {
		return nil
	}
	h.systemAlertsMu.Lock()
	testFn := h.vaultConflictsTestProvider
	h.systemAlertsMu.Unlock()
	if testFn != nil {
		return testFn()
	}
	h.vaultMu.Lock()
	svc := h.vaultSvc
	h.vaultMu.Unlock()
	if svc == nil {
		return nil
	}
	list, err := svc.ListConflicts(false)
	if err != nil || len(list) == 0 {
		return nil
	}
	return list
}

func (h *Hub) isSystemAlertDismissed(id, fingerprint string) bool {
	if h == nil || id == "" {
		return false
	}
	h.systemAlertsMu.Lock()
	defer h.systemAlertsMu.Unlock()
	if h.systemAlertsDismissed == nil {
		return false
	}
	dismissedFP, ok := h.systemAlertsDismissed[id]
	return ok && dismissedFP == fingerprint
}

// DismissSystemAlert acknowledges a dismissible system alert (such as an
// already-reviewed update rollback notice) for its current fingerprint and
// broadcasts the updated active alerts list.
func (h *Hub) DismissSystemAlert(alertID string) bool {
	if h == nil {
		return false
	}
	cleanID := strings.TrimSpace(alertID)
	if cleanID == "" {
		return false
	}
	alerts := h.ActiveSystemAlerts()
	var matched *SystemAlert
	for i := range alerts {
		if alerts[i].ID == cleanID && alerts[i].Dismissible {
			matched = &alerts[i]
			break
		}
	}
	if matched == nil {
		return false
	}
	h.systemAlertsMu.Lock()
	if h.systemAlertsDismissed == nil {
		h.systemAlertsDismissed = make(map[string]string)
	}
	h.systemAlertsDismissed[matched.ID] = matched.Fingerprint
	h.systemAlertsMu.Unlock()
	h.SyncSystemAlerts()
	return true
}

// ActiveSystemAlerts aggregates all currently active system-level exceptions
// across all 6 categories in deterministic severity/priority order.
func (h *Hub) ActiveSystemAlerts() []SystemAlert {
	if h == nil {
		return []SystemAlert{}
	}
	now := h.now().UTC()
	out := make([]SystemAlert, 0, 8)

	// 1. Project branch divergence + 2. Project upstream sync consecutive failures
	type upstreamSnapshot struct {
		projectID      string
		consecFailures int
		lastErr        string
		lastFetch      time.Time
	}
	var (
		divSnapshots      []ProjectDivergedEvent
		upstreamSnapshots []upstreamSnapshot
	)
	h.projectsMu.Lock()
	for projectID, div := range h.projectDivergenceStates {
		if len(div.Branches) == 0 {
			continue
		}
		cp := div
		cp.ProjectID = cmp.Or(strings.TrimSpace(div.ProjectID), strings.TrimSpace(projectID))
		cp.Branches = append([]string(nil), div.Branches...)
		cp.DivergedPeers = append([]string(nil), div.DivergedPeers...)
		divSnapshots = append(divSnapshots, cp)
	}
	for projectID, st := range h.projectUpstreamState {
		if st == nil || st.consecFailures < projectUpstreamAlertThreshold {
			continue
		}
		upstreamSnapshots = append(upstreamSnapshots, upstreamSnapshot{
			projectID:      projectID,
			consecFailures: st.consecFailures,
			lastErr:        st.lastErr,
			lastFetch:      st.lastFetch,
		})
	}
	h.projectsMu.Unlock()

	for _, div := range divSnapshots {
		projectID := strings.TrimSpace(div.ProjectID)
		name := cmp.Or(strings.TrimSpace(div.ProjectName), projectID)
		meta := map[string]any{
			"projectId":   projectID,
			"projectName": name,
			"branches":    div.Branches,
		}
		if len(div.DivergedPeers) > 0 {
			meta["divergedPeers"] = div.DivergedPeers
		}
		out = append(out, SystemAlert{
			ID:          SystemAlertCodeProjectDiverged + ":" + projectID,
			Code:        SystemAlertCodeProjectDiverged,
			Severity:    SystemAlertSeverityWarning,
			Title:       "Repo sync diverged: " + name,
			Message:     "Branches: " + strings.Join(div.Branches, ", "),
			OccurredAt:  div.DetectedAt,
			Count:       len(div.Branches),
			Fingerprint: cmp.Or(strings.TrimSpace(div.Fingerprint), hashSystemAlertParts(projectID, strings.Join(div.Branches, ","))),
			Meta:        meta,
			ActionTarget: SystemAlertActionTarget{
				Kind:     "settings",
				Tab:      "projects",
				DeepLink: "pebble://settings/projects",
			},
		})
	}
	for _, st := range upstreamSnapshots {
		projectID := st.projectID
		name := projectID
		if proj, ok := h.findProjectConfig(projectID); ok {
			name = cmp.Or(strings.TrimSpace(proj.Name), projectID)
		}
		sev := SystemAlertSeverityWarning
		if st.consecFailures >= 10 {
			sev = SystemAlertSeverityCritical
		}
		errMsg := strings.TrimSpace(st.lastErr)
		if len(errMsg) > 160 {
			errMsg = errMsg[:157] + "..."
		}
		occurred := ""
		if !st.lastFetch.IsZero() {
			occurred = st.lastFetch.UTC().Format(time.RFC3339)
		}
		meta := map[string]any{
			"projectId":   projectID,
			"projectName": name,
			"failures":    st.consecFailures,
		}
		if errMsg != "" {
			meta["error"] = errMsg
		}
		out = append(out, SystemAlert{
			ID:          SystemAlertCodeProjectSyncFailed + ":" + projectID,
			Code:        SystemAlertCodeProjectSyncFailed,
			Severity:    sev,
			Title:       "Upstream sync failing: " + name,
			Message:     cmp.Or(errMsg, fmt.Sprintf("%d consecutive failures", st.consecFailures)),
			OccurredAt:  occurred,
			Count:       st.consecFailures,
			Fingerprint: hashSystemAlertParts(projectID, sev, errMsg),
			Meta:        meta,
			ActionTarget: SystemAlertActionTarget{
				Kind:     "settings",
				Tab:      "projects",
				DeepLink: "pebble://settings/projects",
			},
		})
	}

	// 3. Model quota warnings (persisted warn/critical buckets + paused_quota tasks)
	hasCriticalQuota := false
	if h.store != nil {
		if states, err := h.store.ListActiveQuotaAlertStates(); err == nil {
			for _, st := range states {
				level := strings.ToLower(strings.TrimSpace(st.LastLevel))
				if level != quotaLevelWarn && level != quotaLevelCritical {
					continue
				}
				if strings.TrimSpace(st.CycleKey) != "" && strings.TrimSpace(st.ResetSentCycle) == strings.TrimSpace(st.CycleKey) {
					continue
				}
				if resetAt := strings.TrimSpace(st.LastResetAt); resetAt != "" {
					if ts, pErr := time.Parse(time.RFC3339Nano, resetAt); pErr == nil && !ts.After(now) {
						continue
					}
				}
				if obsAt := strings.TrimSpace(st.LastObservedAt); obsAt != "" {
					if ts, pErr := time.Parse(time.RFC3339Nano, obsAt); pErr == nil && now.Sub(ts) > quotaAlertStaleWindow {
						continue
					}
				}
				sev := SystemAlertSeverityWarning
				if level == quotaLevelCritical {
					sev = SystemAlertSeverityCritical
					hasCriticalQuota = true
				}
				remPct := int(math.Round(st.LastRemainingPct))
				if remPct < 0 {
					remPct = 0
				}
				if remPct > 100 {
					remPct = 100
				}
				harnessID := strings.TrimSpace(st.HarnessID)
				bucketID := strings.TrimSpace(st.BucketID)
				acctKey := strings.TrimSpace(st.AccountKey)
				label := cmp.Or(harnessID, acctKey, "Model")
				occurred := cmp.Or(strings.TrimSpace(st.CriticalSentAt), strings.TrimSpace(st.WarnSentAt), strings.TrimSpace(st.UpdatedAt))
				meta := map[string]any{
					"accountKey":       acctKey,
					"harnessId":        harnessID,
					"bucketId":         bucketID,
					"level":            level,
					"remainingPercent": remPct,
				}
				if strings.TrimSpace(st.LastResetAt) != "" {
					meta["resetAt"] = strings.TrimSpace(st.LastResetAt)
				}
				out = append(out, SystemAlert{
					ID:          SystemAlertCodeModelQuotaWarning + ":" + acctKey + ":" + bucketID,
					Code:        SystemAlertCodeModelQuotaWarning,
					Severity:    sev,
					Title:       fmt.Sprintf("Model quota low (%s)", label),
					Message:     fmt.Sprintf("%s %d%% remaining", cmp.Or(bucketID, label), remPct),
					OccurredAt:  occurred,
					Count:       remPct,
					Fingerprint: hashSystemAlertParts(acctKey, bucketID, level, st.CycleKey),
					Meta:        meta,
					ActionTarget: SystemAlertActionTarget{
						Kind:     "settings",
						Tab:      "models",
						SubTab:   "usage",
						DeepLink: "pebble://settings/quota",
					},
				})
			}
		}
		if !hasCriticalQuota {
			if pausedTasks, err := h.store.ListBotTasks("", state.TaskListFilter{
				Statuses: []string{state.TaskStatusPausedQuota},
				Limit:    20,
			}); err == nil && len(pausedTasks) > 0 {
				ids := make([]string, 0, len(pausedTasks))
				latest := ""
				for _, tk := range pausedTasks {
					ids = append(ids, tk.ID)
					if tk.UpdatedAt > latest {
						latest = tk.UpdatedAt
					}
				}
				sort.Strings(ids)
				out = append(out, SystemAlert{
					ID:          SystemAlertCodeModelQuotaWarning + ":paused_tasks",
					Code:        SystemAlertCodeModelQuotaWarning,
					Severity:    SystemAlertSeverityCritical,
					Title:       "Tasks paused due to model quota",
					Message:     fmt.Sprintf("%d task(s) paused waiting for quota", len(pausedTasks)),
					OccurredAt:  latest,
					Count:       len(pausedTasks),
					Fingerprint: hashSystemAlertParts(append([]string{"paused_quota"}, ids...)...),
					Meta: map[string]any{
						"level":       "critical",
						"pausedTasks": len(pausedTasks),
					},
					ActionTarget: SystemAlertActionTarget{
						Kind:     "settings",
						Tab:      "models",
						SubTab:   "usage",
						DeepLink: "pebble://settings/quota",
					},
				})
			}
		}
	}

	// 4. File sync conflicts
	if h.store != nil {
		if conflicts, err := h.store.ListSyncConflicts(false); err == nil && len(conflicts) > 0 {
			ids := make([]string, 0, len(conflicts))
			paths := make([]string, 0, min(len(conflicts), 3))
			latest := ""
			for _, cf := range conflicts {
				ids = append(ids, cf.ConflictID)
				if len(paths) < 3 && strings.TrimSpace(cf.Path) != "" {
					paths = append(paths, strings.TrimSpace(cf.Path))
				}
				if cf.CreatedAt > latest {
					latest = cf.CreatedAt
				}
			}
			sort.Strings(ids)
			sampleIDs := ids
			if len(sampleIDs) > 5 {
				sampleIDs = sampleIDs[:5]
			}
			out = append(out, SystemAlert{
				ID:          SystemAlertCodeFileConflict,
				Code:        SystemAlertCodeFileConflict,
				Severity:    SystemAlertSeverityWarning,
				Title:       fmt.Sprintf("%d file sync conflict(s)", len(conflicts)),
				Message:     strings.Join(paths, ", "),
				OccurredAt:  latest,
				Count:       len(conflicts),
				Fingerprint: hashSystemAlertParts(ids...),
				Meta: map[string]any{
					"count":       len(conflicts),
					"paths":       paths,
					"conflictIds": sampleIDs,
				},
				ActionTarget: SystemAlertActionTarget{
					Kind:     "settings",
					Tab:      "devices",
					SubTab:   "conflicts",
					DeepLink: "pebble://settings/devices?sub=conflicts",
				},
			})
		}
	}

	// 5. Vault sync conflicts
	if vConflicts := h.peekVaultConflicts(); len(vConflicts) > 0 {
		ids := make([]string, 0, len(vConflicts))
		titles := make([]string, 0, min(len(vConflicts), 3))
		latest := ""
		for _, cf := range vConflicts {
			ids = append(ids, cf.ConflictID)
			if len(titles) < 3 && strings.TrimSpace(cf.Title) != "" {
				titles = append(titles, strings.TrimSpace(cf.Title))
			}
			if cf.DetectedAt > latest {
				latest = cf.DetectedAt
			}
		}
		sort.Strings(ids)
		out = append(out, SystemAlert{
			ID:          SystemAlertCodeVaultConflict,
			Code:        SystemAlertCodeVaultConflict,
			Severity:    SystemAlertSeverityWarning,
			Title:       fmt.Sprintf("%d vault sync conflict(s)", len(vConflicts)),
			Message:     strings.Join(titles, ", "),
			OccurredAt:  latest,
			Count:       len(vConflicts),
			Fingerprint: hashSystemAlertParts(ids...),
			Meta: map[string]any{
				"count":  len(vConflicts),
				"titles": titles,
			},
			ActionTarget: SystemAlertActionTarget{
				Kind:     "settings",
				Tab:      "vault",
				SubTab:   "conflicts",
				DeepLink: "pebble://settings/vault?sub=conflicts",
			},
		})
	}

	// 6. New version startup crash auto-rollback
	if rb := h.updateRollbackEvent(); rb != nil && strings.TrimSpace(rb.FromVersion) != "" {
		fromVer := strings.TrimSpace(rb.FromVersion)
		toVer := strings.TrimSpace(rb.ToVersion)
		reason := strings.TrimSpace(rb.Reason)
		fp := hashSystemAlertParts(fromVer, toVer, reason)
		if !h.isSystemAlertDismissed(SystemAlertCodeUpdateRollback, fp) {
			out = append(out, SystemAlert{
				ID:          SystemAlertCodeUpdateRollback,
				Code:        SystemAlertCodeUpdateRollback,
				Severity:    SystemAlertSeverityCritical,
				Title:       fmt.Sprintf("Auto-rolled back from v%s to v%s", fromVer, cmp.Or(toVer, "previous")),
				Message:     cmp.Or(reason, "startup_health_check_failed"),
				OccurredAt:  strings.TrimSpace(rb.At),
				Count:       1,
				Fingerprint: fp,
				Dismissible: true,
				Meta: map[string]any{
					"fromVersion": fromVer,
					"toVersion":   toVer,
					"reason":      reason,
				},
				ActionTarget: SystemAlertActionTarget{
					Kind:     "settings",
					Tab:      "devices",
					SubTab:   "maintenance",
					DeepLink: "pebble://settings/devices?sub=maintenance",
				},
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		ri, rj := systemAlertSeverityRank(out[i].Severity), systemAlertSeverityRank(out[j].Severity)
		if ri != rj {
			return ri > rj
		}
		ci, cj := systemAlertCodeOrder(out[i].Code), systemAlertCodeOrder(out[j].Code)
		if ci != cj {
			return ci < cj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func buildSystemAlertPushPayload(a SystemAlert) (push.SystemAlertPushPayload, bool) {
	switch a.Code {
	case SystemAlertCodeFileConflict:
		count := a.Count
		if count <= 0 {
			if c, ok := a.Meta["count"].(int); ok && c > 0 {
				count = c
			} else {
				count = 1
			}
		}
		loc := &push.PushLoc{}
		title := fmt.Sprintf("%d file sync conflicts", count)
		if count == 1 {
			loc.TitleKey = push.LocKeySystemFileConflictTitleOne
			title = "1 file sync conflict"
		} else {
			loc.TitleKey = push.LocKeySystemFileConflictTitle
			loc.TitleArgs = []string{fmt.Sprintf("%d", count)}
		}
		body := "Review and resolve conflicting synced files."
		if paths, ok := a.Meta["paths"].([]string); ok && len(paths) > 0 {
			body = strings.Join(paths, ", ")
		} else {
			loc.BodyKey = push.LocKeySystemFileConflictBodyDefault
		}
		return push.SystemAlertPushPayload{
			Kind:       "system_file_conflict",
			Title:      title,
			Body:       body,
			Loc:        loc,
			Level:      "active",
			CollapseID: "system-file-conflict",
			DeepLink:   cmp.Or(a.ActionTarget.DeepLink, "pebble://settings/devices?sub=conflicts"),
			DedupKey:   "system_file_conflict:" + a.Fingerprint,
		}, true
	case SystemAlertCodeVaultConflict:
		count := a.Count
		if count <= 0 {
			if c, ok := a.Meta["count"].(int); ok && c > 0 {
				count = c
			} else {
				count = 1
			}
		}
		loc := &push.PushLoc{}
		title := fmt.Sprintf("%d Vault sync conflicts", count)
		if count == 1 {
			loc.TitleKey = push.LocKeySystemVaultConflictTitleOne
			title = "1 Vault sync conflict"
		} else {
			loc.TitleKey = push.LocKeySystemVaultConflictTitle
			loc.TitleArgs = []string{fmt.Sprintf("%d", count)}
		}
		body := "Review and resolve conflicting Vault entries."
		if titles, ok := a.Meta["titles"].([]string); ok && len(titles) > 0 {
			body = strings.Join(titles, ", ")
		} else {
			loc.BodyKey = push.LocKeySystemVaultConflictBodyDefault
		}
		return push.SystemAlertPushPayload{
			Kind:       "system_vault_conflict",
			Title:      title,
			Body:       body,
			Loc:        loc,
			Level:      "active",
			CollapseID: "system-vault-conflict",
			DeepLink:   cmp.Or(a.ActionTarget.DeepLink, "pebble://settings/vault?sub=conflicts"),
			DedupKey:   "system_vault_conflict:" + a.Fingerprint,
		}, true
	case SystemAlertCodeUpdateRollback:
		fromVer, _ := a.Meta["fromVersion"].(string)
		toVer, _ := a.Meta["toVersion"].(string)
		fromVer = strings.TrimSpace(fromVer)
		toVer = strings.TrimSpace(toVer)
		loc := &push.PushLoc{
			TitleKey: push.LocKeySystemUpdateRollbackTitle,
		}
		if toVer != "" {
			loc.BodyKey = push.LocKeySystemUpdateRollbackBody
			loc.BodyArgs = []string{toVer, fromVer}
		} else {
			loc.BodyKey = push.LocKeySystemUpdateRollbackBodyPrev
			loc.BodyArgs = []string{fromVer}
		}
		return push.SystemAlertPushPayload{
			Kind:       "system_update_rollback",
			Title:      "Update rolled back after startup crash",
			Body:       fmt.Sprintf("Restored v%s after v%s failed startup health checks.", cmp.Or(toVer, "previous"), fromVer),
			Loc:        loc,
			Level:      "time-sensitive",
			CollapseID: "system-update-rollback",
			DeepLink:   cmp.Or(a.ActionTarget.DeepLink, "pebble://settings/devices?sub=maintenance"),
			DedupKey:   "system_update_rollback:" + a.Fingerprint,
		}, true
	default:
		// project_diverged, project_sync_failed, and model_quota_warning already
		// dispatch their dedicated deduplicated mobile pushes in their own triggers.
		return push.SystemAlertPushPayload{}, false
	}
}

func systemAlertsDigest(alerts []SystemAlert) string {
	raw, err := json.Marshal(alerts)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// SyncSystemAlerts recomputes all active system-level alerts, dispatches a
// single deduplicated mobile push for any newly triggered or upgraded anomaly
// (clearing dedup state on recovery), and broadcasts a real-time SSE
// "system_alerts" event whenever the active alert list changes.
func (h *Hub) SyncSystemAlerts() []SystemAlert {
	if h == nil || h.isClosed() {
		return nil
	}
	alerts := h.ActiveSystemAlerts()
	digest := systemAlertsDigest(alerts)

	currentByID := make(map[string]SystemAlert, len(alerts))
	for _, a := range alerts {
		currentByID[a.ID] = a
	}

	var toPush []push.SystemAlertPushPayload
	var clearedPrefixes []string
	var shouldBroadcast bool

	h.systemAlertsMu.Lock()
	if h.systemAlertsDispatched == nil {
		h.systemAlertsDispatched = make(map[string]systemAlertDispatchMark)
	}
	// Clear recovered alerts so subsequent recurrences notify once again.
	for id, prev := range h.systemAlertsDispatched {
		if _, stillActive := currentByID[id]; !stillActive {
			delete(h.systemAlertsDispatched, id)
			switch prev.Code {
			case SystemAlertCodeFileConflict:
				clearedPrefixes = append(clearedPrefixes, "system_file_conflict:")
			case SystemAlertCodeVaultConflict:
				clearedPrefixes = append(clearedPrefixes, "system_vault_conflict:")
			case SystemAlertCodeUpdateRollback:
				clearedPrefixes = append(clearedPrefixes, "system_update_rollback:")
			}
		}
	}
	// Detect newly triggered or upgraded alerts.
	for _, a := range alerts {
		prev, seen := h.systemAlertsDispatched[a.ID]
		upgraded := !seen ||
			systemAlertSeverityRank(a.Severity) > systemAlertSeverityRank(prev.Severity) ||
			a.Fingerprint != prev.Fingerprint
		h.systemAlertsDispatched[a.ID] = systemAlertDispatchMark{
			Code:        a.Code,
			Severity:    a.Severity,
			Fingerprint: a.Fingerprint,
		}
		if upgraded {
			if pl, ok := buildSystemAlertPushPayload(a); ok {
				toPush = append(toPush, pl)
			}
		}
	}
	if digest != h.systemAlertsLastDigest {
		prevDigest := h.systemAlertsLastDigest
		h.systemAlertsLastDigest = digest
		if prevDigest != "" || len(alerts) > 0 {
			shouldBroadcast = true
		}
	}
	h.systemAlertsMu.Unlock()

	if h.push != nil {
		for _, prefix := range clearedPrefixes {
			h.push.ClearLocalFoldPrefix(prefix)
		}
		for _, pl := range toPush {
			h.push.NotifySystemAlert(pl)
		}
	}
	if shouldBroadcast {
		h.broadcast(Event{
			Type:    "system_alerts",
			Payload: map[string]any{"alerts": alerts},
		})
	}
	return alerts
}
