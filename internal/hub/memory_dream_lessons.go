package hub

import (
	"bot-hub/internal/state"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	dreamMaxTaskLessons            = 16
	dreamMaxRoutineLessons         = 10
	dreamBackfillMaxTaskLessons    = 32
	dreamBackfillMaxRoutineLessons = 20
	dreamTaskLessonMaxRunes        = 450
	dreamRoutineLessonMaxRunes     = 350
	dreamMaxLessonsTotalRunes      = 6000
	dreamBackfillLessonsTotalRunes = 12000
	dreamMaxTaskScanRows           = 200
	dreamMaxRoutineScanRows        = 200
	dreamMaxRipplePostScanRows     = 120
)

var dreamTroubleshootingSignalsASCII = []string{
	"root cause", "root-cause", "pitfall", "gotcha", "postmortem", "workaround",
	"regression", "rework", "rollback", "deadlock", "data race", "race condition",
	"timed out", "timeout", "permission denied", "access denied", "panic:",
	"mismatch", "blocked by", "failed to", "fix:", "fixed ", "bugfix",
	"lesson:", "anti-recurrence", "guardrail", "conflict", "crash", "exit status",
	"cannot ", "unable to ", "err:", "error:", "exception", "rejected",
}

// Internal signal-matching tokens for filtering troubleshooting lessons written in Chinese (not user-facing copy).
var dreamTroubleshootingSignalsCJK = []string{ // i18n:allow-cjk
	"根因", "踩坑", "避坑", "返工", "教训", "防复发", "回滚", "报错", "失败", "超时", "竞态", "死锁", "回归", "冲突", "拦截", "异常", "排查", "修复", "原因", // i18n:allow-cjk
}

var dreamNoiseExactOutputs = map[string]bool{
	"":               true,
	"no_reply":       true,
	"noop":           true,
	"none":           true,
	"ok":             true,
	"healthy":        true,
	"all healthy":    true,
	"all clear":      true,
	"no issues":      true,
	"no changes":     true,
	"nothing to do":  true,
	"status: ok":     true,
	"check passed":   true,
	"looks good":     true,
}

func isNoisyRoutineOrTaskText(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	low := strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
	if dreamNoiseExactOutputs[low] {
		return true
	}
	if strings.HasPrefix(low, "no_reply") && len(low) <= 24 {
		return true
	}
	return false
}

func hasTroubleshootingSignal(raw string) bool {
	if isNoisyRoutineOrTaskText(raw) {
		return false
	}
	low := strings.ToLower(raw)
	for _, kw := range dreamTroubleshootingSignalsASCII {
		if strings.Contains(low, kw) {
			return true
		}
	}
	for _, kw := range dreamTroubleshootingSignalsCJK {
		if strings.Contains(raw, kw) {
			return true
		}
	}
	return false
}

// extractPitfallExcerpt pulls the highest-signal lines (errors, root causes,
// fixes, rework reasons) instead of blindly keeping boilerplate preamble.
func extractPitfallExcerpt(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxRunes <= 0 {
		return ""
	}
	norm := strings.ReplaceAll(trimmed, "\r\n", "\n")
	rawLines := strings.Split(norm, "\n")
	var signalLines []string
	var fallbackLines []string
	inCodeBlock := false
	for _, line := range rawLines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			inCodeBlock = !inCodeBlock
			continue
		}
		if t == "" || inCodeBlock {
			continue
		}
		cleaned := strings.Join(strings.Fields(t), " ")
		if cleaned == "" {
			continue
		}
		if hasTroubleshootingSignal(cleaned) {
			signalLines = append(signalLines, cleaned)
		} else if len(fallbackLines) < 3 {
			fallbackLines = append(fallbackLines, cleaned)
		}
	}
	chosen := signalLines
	if len(chosen) == 0 {
		chosen = fallbackLines
	}
	if len(chosen) == 0 {
		return truncateRunes(strings.Join(strings.Fields(trimmed), " "), maxRunes)
	}
	return truncateRunes(strings.Join(chosen, " | "), maxRunes)
}

func normalizeDedupSignalKey(s string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	return truncateRunes(joined, 96)
}

func (h *Hub) collectTaskErrorEventNote(taskID string) string {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ""
	}
	return h.collectTaskErrorEventNotesBatch([]string{taskID})[taskID]
}

const dreamErrorEventBatchSize = 200

func (h *Hub) collectTaskErrorEventNotesBatch(taskIDs []string) map[string]string {
	if h == nil || h.store == nil || h.store.DB() == nil || len(taskIDs) == 0 {
		return nil
	}
	seenIDs := make(map[string]struct{}, len(taskIDs))
	uniqueIDs := make([]string, 0, len(taskIDs))
	for _, id := range taskIDs {
		tid := strings.TrimSpace(id)
		if tid == "" {
			continue
		}
		if _, ok := seenIDs[tid]; ok {
			continue
		}
		seenIDs[tid] = struct{}{}
		uniqueIDs = append(uniqueIDs, tid)
	}
	if len(uniqueIDs) == 0 {
		return nil
	}

	notesByTask := make(map[string][]string, len(uniqueIDs))
	seenRows := make(map[string]int, len(uniqueIDs))
	for start := 0; start < len(uniqueIDs); start += dreamErrorEventBatchSize {
		end := start + dreamErrorEventBatchSize
		if end > len(uniqueIDs) {
			end = len(uniqueIDs)
		}
		chunk := uniqueIDs[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(chunk)+2)
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, state.TaskEventError, state.TaskEventPermissionClamped)

		rows, err := h.store.DB().Query(`
			SELECT task_id, event_type, payload_json
			FROM bot_task_events
			WHERE task_id IN (`+placeholders+`) AND event_type IN (?, ?)
			ORDER BY task_id, seq DESC
		`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var tid, evType, payloadJSON string
			if rows.Scan(&tid, &evType, &payloadJSON) != nil {
				continue
			}
			if seenRows[tid] >= 3 {
				continue
			}
			seenRows[tid]++
			msg := extractEventPayloadSummary(payloadJSON)
			if msg != "" {
				notesByTask[tid] = append(notesByTask[tid], evType+":"+msg)
			}
		}
		_ = rows.Close()
	}

	out := make(map[string]string, len(notesByTask))
	for tid, notes := range notesByTask {
		if len(notes) > 0 {
			out[tid] = truncateRunes(strings.Join(notes, "; "), 180)
		}
	}
	return out
}

func extractEventPayloadSummary(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "{}" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return truncateRunes(s, 140)
	}
	for _, k := range []string{"error", "reason", "message", "summary", "text"} {
		if v, ok := m[k]; ok {
			if str, ok := v.(string); ok && strings.TrimSpace(str) != "" {
				return truncateRunes(strings.Join(strings.Fields(str), " "), 140)
			}
		}
	}
	return ""
}

// collectDreamTaskLessons gathers strictly filtered troubleshooting/rework/pitfall
// lessons from sub-bot workers and Ripple runs since sinceUTC.
// When projectID is non-empty, results are scoped strictly to that project.
func (h *Hub) collectDreamTaskLessons(botID, projectID, sinceUTC string, maxItems, totalBudgetRunes int) (lessons []string, latestAt string) {
	if h == nil || h.store == nil || h.store.DB() == nil {
		return nil, sinceUTC
	}
	botID = strings.TrimSpace(botID)
	projectID = strings.TrimSpace(projectID)
	sinceUTC = strings.TrimSpace(sinceUTC)
	if maxItems <= 0 {
		maxItems = dreamMaxTaskLessons
	}
	if totalBudgetRunes <= 0 {
		totalBudgetRunes = dreamMaxLessonsTotalRunes
	}

	where := []string{
		"(status IN ('completed', 'failed', 'cancelled') OR TRIM(error) != '' OR TRIM(stalled_at) != '' OR TRIM(recovery_state) != '' OR TRIM(permission_clamp_json) != '')",
	}
	var args []any
	if botID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	if projectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, projectID)
	}
	if sinceUTC != "" {
		where = append(where, "COALESCE(NULLIF(finished_at, ''), created_at) > ?")
		args = append(args, sinceUTC)
	}
	args = append(args, dreamMaxTaskScanRows)

	isIncremental := sinceUTC != ""
	orderClause := "ORDER BY ts DESC, id DESC"
	if isIncremental {
		orderClause = "ORDER BY ts ASC, id ASC"
	}

	rows, err := h.store.DB().Query(`
		SELECT id, bot_id, kind, title, status, project_id, ripple_id, alias, role,
		       output, error, stalled_at, recovery_state, recovery_summary, permission_clamp_json,
		       COALESCE(NULLIF(finished_at, ''), created_at) AS ts
		FROM bot_tasks
		WHERE `+strings.Join(where, " AND ")+`
		`+orderClause+`
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, sinceUTC
	}
	type taskRow struct {
		id, botID, kind, title, status, projectID, rippleID, alias, role string
		output, errStr, stalledAt, recoveryState, recoverySummary        string
		permClampJSON, ts                                                string
	}
	var scanned []taskRow
	for rows.Next() {
		var r taskRow
		if rows.Scan(
			&r.id, &r.botID, &r.kind, &r.title, &r.status, &r.projectID, &r.rippleID, &r.alias, &r.role,
			&r.output, &r.errStr, &r.stalledAt, &r.recoveryState, &r.recoverySummary, &r.permClampJSON, &r.ts,
		) == nil {
			scanned = append(scanned, r)
		}
	}
	_ = rows.Close()

	taskIDs := make([]string, 0, len(scanned))
	for _, r := range scanned {
		taskIDs = append(taskIDs, r.id)
	}
	eventNotesByTask := h.collectTaskErrorEventNotesBatch(taskIDs)

	latestAt = sinceUTC
	usedRunes := 0
	seenKeys := make(map[string]bool)
	seenRipples := make(map[string]bool)
	taskOverflowed := false

	for _, r := range scanned {
		if isIncremental && (len(lessons) >= maxItems || usedRunes >= totalBudgetRunes) {
			taskOverflowed = true
			break
		}
		if !isIncremental && r.ts > latestAt {
			latestAt = r.ts
		}
		if r.rippleID != "" {
			seenRipples[r.rippleID] = true
		}
		if !isIncremental && (len(lessons) >= maxItems || usedRunes >= totalBudgetRunes) {
			continue
		}
		isHardIssue := r.status == state.TaskStatusFailed ||
			strings.TrimSpace(r.errStr) != "" ||
			strings.TrimSpace(r.stalledAt) != "" ||
			strings.TrimSpace(r.recoveryState) != "" ||
			strings.TrimSpace(r.recoverySummary) != "" ||
			strings.TrimSpace(r.permClampJSON) != ""
		eventNote := eventNotesByTask[r.id]
		hasOutSignal := hasTroubleshootingSignal(r.output) || hasTroubleshootingSignal(r.title)
		if !isHardIssue && eventNote == "" && !hasOutSignal {
			if isIncremental && r.ts > latestAt {
				latestAt = r.ts
			}
			continue
		}

		var parts []string
		if e := strings.TrimSpace(r.errStr); e != "" {
			parts = append(parts, "error="+truncateRunes(strings.Join(strings.Fields(e), " "), 180))
		}
		if rs := strings.TrimSpace(r.recoverySummary); rs != "" {
			parts = append(parts, "recovery="+truncateRunes(strings.Join(strings.Fields(rs), " "), 140))
		} else if st := strings.TrimSpace(r.recoveryState); st != "" {
			parts = append(parts, "recovery="+st)
		}
		if r.stalledAt != "" {
			parts = append(parts, "stalled=true")
		}
		if pc := extractEventPayloadSummary(r.permClampJSON); pc != "" {
			parts = append(parts, "permission_clamped="+pc)
		}
		if eventNote != "" {
			parts = append(parts, "events="+eventNote)
		}
		if ex := extractPitfallExcerpt(r.output, 260); ex != "" && !isNoisyRoutineOrTaskText(ex) {
			parts = append(parts, "summary="+ex)
		}
		if len(parts) == 0 {
			if isIncremental && r.ts > latestAt {
				latestAt = r.ts
			}
			continue
		}

		kindLabel := r.kind
		if kindLabel == "" {
			kindLabel = "worker"
		}
		if r.rippleID != "" {
			kindLabel = "ripple"
			if r.alias != "" {
				kindLabel += ":" + r.alias
			}
		}
		meta := []string{kindLabel, "status=" + r.status}
		if r.projectID != "" {
			meta = append(meta, "project="+r.projectID)
		}
		title := truncateRunes(strings.Join(strings.Fields(r.title), " "), 80)
		entry := fmt.Sprintf("[%s] (%s) %s — %s", r.ts, strings.Join(meta, ", "), title, strings.Join(parts, " | "))
		entry = truncateRunes(entry, dreamTaskLessonMaxRunes)

		dedupKey := normalizeDedupSignalKey(r.projectID + "|" + title + "|" + r.errStr + "|" + strings.Join(parts, " "))
		if dedupKey != "" && seenKeys[dedupKey] {
			if isIncremental && r.ts > latestAt {
				latestAt = r.ts
			}
			continue
		}
		seenKeys[dedupKey] = true

		entryLen := len([]rune(entry))
		if usedRunes+entryLen > totalBudgetRunes {
			if isIncremental {
				if len(lessons) > 0 {
					taskOverflowed = true
					break
				}
				// Livelock guard: advance cursor past a single oversized row.
				if r.ts > latestAt {
					latestAt = r.ts
				}
			}
			continue
		}
		lessons = append(lessons, entry)
		usedRunes += entryLen
		if isIncremental && r.ts > latestAt {
			latestAt = r.ts
		}
	}

	// Also inspect high-signal Ripple posts (review/decision/blocker/error) for recent ripples.
	if !taskOverflowed && len(lessons) < maxItems && usedRunes < totalBudgetRunes {
		rippleLessons, rippleLatest := h.collectDreamRipplePostLessons(botID, projectID, sinceUTC, maxItems-len(lessons), totalBudgetRunes-usedRunes, seenKeys)
		if rippleLatest > latestAt {
			latestAt = rippleLatest
		}
		lessons = append(lessons, rippleLessons...)
	}

	return lessons, latestAt
}

func (h *Hub) collectDreamRipplePostLessons(botID, projectID, sinceUTC string, maxItems, budgetRunes int, seenKeys map[string]bool) ([]string, string) {
	if h == nil || h.store == nil || h.store.DB() == nil || maxItems <= 0 || budgetRunes <= 0 {
		return nil, sinceUTC
	}
	where := []string{"TRIM(p.body) != ''"}
	var args []any
	if botID != "" {
		where = append(where, "p.bot_id = ?")
		args = append(args, botID)
	}
	if projectID != "" {
		where = append(where, "r.project_id = ?")
		args = append(args, projectID)
	}
	sinceUTC = strings.TrimSpace(sinceUTC)
	if sinceUTC != "" {
		where = append(where, "p.created_at > ?")
		args = append(args, sinceUTC)
	}
	args = append(args, dreamMaxRipplePostScanRows)

	isIncremental := sinceUTC != ""
	orderClause := "ORDER BY p.created_at DESC, p.seq DESC"
	if isIncremental {
		orderClause = "ORDER BY p.created_at ASC, p.seq ASC"
	}

	rows, err := h.store.DB().Query(`
		SELECT p.ripple_id, r.project_id, r.title, p.author_alias, p.kind, p.body, p.created_at
		FROM ripple_posts p
		JOIN ripples r ON r.id = p.ripple_id
		WHERE `+strings.Join(where, " AND ")+`
		`+orderClause+`
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, sinceUTC
	}
	defer rows.Close()

	latestAt := sinceUTC
	usedRunes := 0
	var out []string
	for rows.Next() {
		if isIncremental && (len(out) >= maxItems || usedRunes >= budgetRunes) {
			break
		}
		var rippleID, projID, rTitle, author, kind, body, createdAt string
		if rows.Scan(&rippleID, &projID, &rTitle, &author, &kind, &body, &createdAt) != nil {
			continue
		}
		if !isIncremental && createdAt > latestAt {
			latestAt = createdAt
		}
		if !isIncremental && (len(out) >= maxItems || usedRunes >= budgetRunes) {
			continue
		}
		if !hasTroubleshootingSignal(body) {
			if isIncremental && createdAt > latestAt {
				latestAt = createdAt
			}
			continue
		}
		ex := extractPitfallExcerpt(body, 280)
		if ex == "" || isNoisyRoutineOrTaskText(ex) {
			if isIncremental && createdAt > latestAt {
				latestAt = createdAt
			}
			continue
		}
		meta := []string{"ripple_post:" + kind}
		if projID != "" {
			meta = append(meta, "project="+projID)
		}
		if author != "" {
			meta = append(meta, "@"+author)
		}
		entry := fmt.Sprintf("[%s] (%s) %s — %s", createdAt, strings.Join(meta, ", "), truncateRunes(strings.Join(strings.Fields(rTitle), " "), 64), ex)
		entry = truncateRunes(entry, dreamTaskLessonMaxRunes)
		dedupKey := normalizeDedupSignalKey(projID + "|" + ex)
		if dedupKey != "" && seenKeys[dedupKey] {
			if isIncremental && createdAt > latestAt {
				latestAt = createdAt
			}
			continue
		}
		seenKeys[dedupKey] = true
		entryLen := len([]rune(entry))
		if usedRunes+entryLen > budgetRunes {
			if isIncremental {
				if len(out) > 0 {
					break
				}
				// Livelock guard: advance cursor past a single oversized row.
				if createdAt > latestAt {
					latestAt = createdAt
				}
			}
			continue
		}
		out = append(out, entry)
		usedRunes += entryLen
		if isIncremental && createdAt > latestAt {
			latestAt = createdAt
		}
	}
	return out, latestAt
}

// collectDreamRoutineLessons gathers filtered failure/incident/troubleshooting lessons
// from scheduled routine runs since sinceUTC, collapsing repeated identical errors.
func (h *Hub) collectDreamRoutineLessons(botID, sinceUTC string, maxItems, totalBudgetRunes int) (lessons []string, latestAt string) {
	if h == nil || h.store == nil || h.store.DB() == nil {
		return nil, sinceUTC
	}
	botID = strings.TrimSpace(botID)
	sinceUTC = strings.TrimSpace(sinceUTC)
	if maxItems <= 0 {
		maxItems = dreamMaxRoutineLessons
	}
	if totalBudgetRunes <= 0 {
		totalBudgetRunes = dreamMaxLessonsTotalRunes / 2
	}

	where := []string{"bot_id != '_system'", "routine_id != 'memory_dream'"}
	var args []any
	if botID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	if sinceUTC != "" {
		where = append(where, "started_at > ?")
		args = append(args, sinceUTC)
	}
	args = append(args, dreamMaxRoutineScanRows)

	rows, err := h.store.DB().Query(`
		SELECT routine_id, routine_name, status, output, error, started_at
		FROM routine_runs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY started_at DESC, rowid DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, sinceUTC
	}
	defer rows.Close()

	type aggEntry struct {
		routineLabel string
		status       string
		errText      string
		excerpt      string
		latestTS     string
		count        int
	}
	var order []string
	grouped := make(map[string]*aggEntry)
	latestAt = sinceUTC

	for rows.Next() {
		var rid, rname, status, output, errStr, startedAt string
		if rows.Scan(&rid, &rname, &status, &output, &errStr, &startedAt) != nil {
			continue
		}
		if startedAt > latestAt {
			latestAt = startedAt
		}
		isErrorRun := !strings.EqualFold(strings.TrimSpace(status), "ok") || strings.TrimSpace(errStr) != ""
		if !isErrorRun && !hasTroubleshootingSignal(output) {
			continue
		}
		errClean := truncateRunes(strings.Join(strings.Fields(strings.TrimSpace(errStr)), " "), 180)
		ex := extractPitfallExcerpt(output, 220)
		if errClean == "" && (ex == "" || isNoisyRoutineOrTaskText(ex)) {
			continue
		}
		label := strings.TrimSpace(rname)
		if label == "" {
			label = strings.TrimSpace(rid)
		}
		key := rid + "|" + strings.ToLower(strings.TrimSpace(status)) + "|" + normalizeDedupSignalKey(firstNonEmpty(errClean, ex))
		if existing, ok := grouped[key]; ok {
			existing.count++
			if startedAt > existing.latestTS {
				existing.latestTS = startedAt
			}
			continue
		}
		grouped[key] = &aggEntry{
			routineLabel: label,
			status:       status,
			errText:      errClean,
			excerpt:      ex,
			latestTS:     startedAt,
			count:        1,
		}
		order = append(order, key)
	}

	usedRunes := 0
	for _, key := range order {
		if len(lessons) >= maxItems || usedRunes >= totalBudgetRunes {
			break
		}
		g := grouped[key]
		var parts []string
		if g.errText != "" {
			parts = append(parts, "error="+g.errText)
		}
		if g.excerpt != "" && g.excerpt != g.errText {
			parts = append(parts, "detail="+g.excerpt)
		}
		countSuffix := ""
		if g.count > 1 {
			countSuffix = fmt.Sprintf(", x%d", g.count)
		}
		entry := fmt.Sprintf("[%s] routine %q (status=%s%s) — %s", g.latestTS, g.routineLabel, g.status, countSuffix, strings.Join(parts, " | "))
		entry = truncateRunes(entry, dreamRoutineLessonMaxRunes)
		entryLen := len([]rune(entry))
		if usedRunes+entryLen > totalBudgetRunes {
			continue
		}
		lessons = append(lessons, entry)
		usedRunes += entryLen
	}
	return lessons, latestAt
}
