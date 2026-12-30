package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func ParseDreamPlan(raw string) (*DreamPlan, error) {
	cleaned := extractJSONPayload(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("%w: empty dream plan output", ErrInvalidRequest)
	}
	var plan DreamPlan
	if err := json.Unmarshal([]byte(cleaned), &plan); err != nil {
		return nil, fmt.Errorf("%w: parse dream plan json: %v", ErrInvalidRequest, err)
	}
	for i := range plan.Operations {
		act := strings.ToUpper(strings.TrimSpace(plan.Operations[i].Action))
		switch act {
		case DreamActionAdd, DreamActionUpdate, DreamActionSupersede, DreamActionArchive, DreamActionNoop:
			plan.Operations[i].Action = act
		default:
			return nil, fmt.Errorf("%w: unsupported dream action %q", ErrInvalidRequest, plan.Operations[i].Action)
		}
	}
	return &plan, nil
}
func (s *Store) RebuildIndex(ctx context.Context, scope, botID string) (*IndexDoc, error) {
	return s.RebuildIndexFor(ctx, scope, botID, "")
}
func (s *Store) RebuildIndexFor(ctx context.Context, scope, botID, projectID string) (*IndexDoc, error) {
	if err := s.ensureSynced(ctx); err != nil {
		return nil, err
	}
	absPath, relPath, maxLines, maxBytes, err := s.indexPathAndLimit(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	normScope, _ := NormalizeScopeWithProject(scope, botID, projectID)
	items, err := s.listActiveItemsForIndex(ctx, normScope, botID, projectID)
	if err != nil {
		return nil, err
	}
	content := renderCuratedIndex(normScope, botID, projectID, items, maxLines, maxBytes)
	if err := s.writeAndSyncItem(ctx, absPath, content); err != nil {
		return nil, err
	}
	return &IndexDoc{Path: relPath, Content: content, Lines: countNonEmptyOrLines(content), MaxLines: maxLines}, nil
}
func BuildFlushPrompt(botID, reason, recentTranscript string) string {
	var b strings.Builder
	b.WriteString("Session context is about to rotate")
	zzIf(strings.TrimSpace(reason) != "", func() { b.WriteString(" (" + strings.TrimSpace(reason) + ")") })
	b.WriteString(".\n")
	zzIf(strings.TrimSpace(botID) != "", func() { b.WriteString("Bot: " + strings.TrimSpace(botID) + "\n") })
	b.WriteString("Extract concise, durable working notes (decisions, open blockers, user preferences, file paths, next steps) to append to today's daily log.\n")
	b.WriteString("Rules: never include plaintext secrets/keys/tokens; reply with NOOP if nothing is worth preserving.\n")
	if strings.TrimSpace(recentTranscript) != "" {
		b.WriteString("\nRecent context:\n")
		b.WriteString(truncateRunes(strings.TrimSpace(recentTranscript), 4000))
		b.WriteByte('\n')
	}
	return b.String()
}
func (s *Store) ApplyFlushNote(ctx context.Context, scope, botID, note string, now time.Time) (*SaveResult, error) {
	trimmed := strings.TrimSpace(note)
	if trimmed == "" || strings.EqualFold(trimmed, "NOOP") || strings.EqualFold(trimmed, "NONE") {
		return nil, nil
	}
	zzIf(now.IsZero(), func() { now = s.now() })
	return s.Save(ctx, SaveReq{Scope: scope, BotID: botID, Title: "Session Flush", Text: trimmed, SourceAuthor: AuthorAgent, Daily: true, Date: now.UTC().Format("2006-01-02")})
}
func dreamOwnsItem(normScope, botID string, fm Frontmatter) bool {
	if normScope == ScopeGlobal {
		return fm.Scope == ScopeGlobal && fm.BotID == ""
	}
	return fm.Scope == ScopeBot && fm.BotID == botID
}
func (s *Store) listActiveItemsForIndex(ctx context.Context, scope, botID, projectID string) ([]Item, error) {
	if s.readerDB() == nil {
		return nil, nil
	}
	where, args := []string{"doc_type = ?", "scope = ?", "status = ?"}, []any{DocTypeItem, scope, StatusActive}
	zzIf(scope == ScopeBot, func() { where, args = append(where, "bot_id = ?"), append(args, botID) })
	zzIf(scope == ScopeProject, func() { where, args = append(where, "project_id = ?"), append(args, projectID) })
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT `+docSelectCols+`
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY pin DESC, updated_at DESC, doc_id ASC
	`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		it, _, err := itemFromDocRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}
func indexPriorityTier(kind string, tags []string) int {
	switch NormalizeKind(kind) {
	case KindRule:
		return 0
	case KindLesson:
		return 1
	}
	if HasPitfallTag(tags) {
		return 2
	}
	switch NormalizeKind(kind) {
	case KindPreference:
		return 3
	case KindProfile:
		return 4
	case KindProcedure:
		return 5
	case KindFact:
		return 6
	case KindReference:
		return 7
	case KindDecision:
		return 8
	default:
		return 9
	}
}
func sortItemsForIndexPriority(items []Item) []Item {
	n := len(items)
	if n <= 1 {
		return append([]Item(nil), items...)
	}
	type rankedIndex struct {
		idx  int
		tier uint8
	}
	order := make([]rankedIndex, n)
	for i := range items {
		order[i] = rankedIndex{
			idx:  i,
			tier: uint8(indexPriorityTier(items[i].Kind, items[i].Tags)),
		}
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		ia, ib := &items[a.idx], &items[b.idx]
		if ia.Pin != ib.Pin {
			return ia.Pin
		}
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if ia.UpdatedAt != ib.UpdatedAt {
			return ia.UpdatedAt > ib.UpdatedAt
		}
		return ia.ID < ib.ID
	})
	sorted := make([]Item, n)
	for i, r := range order {
		sorted[i] = items[r.idx]
	}
	return sorted
}
func renderCuratedIndex(scope, botID, projectID string, items []Item, maxLines, maxBytes int) string {
	header := "# Global Memory Index"
	if scope == ScopeBot {
		header = "# Memory Index (" + botID + ")"
	} else if scope == ScopeProject {
		header = "# Project Memory Index (" + projectID + ")"
	}
	lines, sorted := []string{header, ""}, sortItemsForIndexPriority(items)
	usedBytes := len(header) + 2
	for _, it := range sorted {
		if len(lines) >= maxLines {
			break
		}
		pinPrefix := zzPick(it.Pin, "[pinned] ", "")
		bullet := fmt.Sprintf("- %s[%s] %s (`items/%s`, id: %s)", pinPrefix, it.Kind, truncateRunes(it.Title, 84), filepath.Base(it.Path), it.ID)
		if maxBytes > 0 && usedBytes+len(bullet)+1 > maxBytes {
			break
		}
		lines = append(lines, bullet)
		usedBytes += len(bullet) + 1
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}
func (s *Store) appendDreamDiary(ctx context.Context, scope, botID, summary string, ops []string, res *DreamApplyResult, now time.Time) (string, error) {
	return s.AppendDreamDiaryFor(ctx, scope, botID, "", summary, ops, res, now)
}
func (s *Store) AppendDreamDiaryFor(ctx context.Context, scope, botID, projectID, summary string, ops []string, res *DreamApplyResult, now time.Time) (string, error) {
	memDir, err := s.memoryDir(scope, botID, projectID)
	if err != nil {
		return "", err
	}
	dateStr := now.Format("2006-01-02")
	absPath := filepath.Join(memDir, "dreams", dateStr+".md")
	relPath, _ := filepath.Rel(s.workspacesDir, absPath)
	relPath = filepath.ToSlash(relPath)
	var entry strings.Builder
	entry.WriteString(fmt.Sprintf("## Dream Run %s\n\n", now.Format("15:04:05Z")))
	zzIf(strings.TrimSpace(summary) != "", func() { entry.WriteString("Summary: " + strings.TrimSpace(summary) + "\n\n") })
	entry.WriteString(fmt.Sprintf("Stats: added=%d updated=%d superseded=%d archived=%d reinforced=%d promoted=%d expired=%d pruned=%d skipped=%d blocked=%d\n", res.Added, res.Updated, res.Superseded, res.Archived, res.Reinforced, res.Promoted, res.Expired, res.Pruned, res.Skipped, res.Blocked))
	zzIf(len(ops) > 0, func() { entry.WriteString("\nOperations:\n" + strings.Join(ops, "\n") + "\n") })
	if len(res.Warnings) > 0 {
		entry.WriteString("\nWarnings:\n")
		for _, w := range res.Warnings {
			entry.WriteString("- " + w + "\n")
		}
	}
	s.mu.Lock()
	var existing string
	if safeAbs, _, safeErr := s.resolveSafeReadPath(relPath, scope, botID, projectID); safeErr != nil {
		s.mu.Unlock()
		return "", safeErr
	} else if raw, err := os.ReadFile(safeAbs); err == nil {
		existing = strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	next := fmt.Sprintf("# Dream Audit Diary %s\n\n%s", dateStr, entry.String())
	zzIf(strings.TrimSpace(existing) != "", func() { next = strings.TrimRight(existing, "\n") + "\n\n" + entry.String() })
	wErr := AtomicWriteFile(absPath, []byte(next), 0o644)
	zzIf(wErr == nil, func() { wErr = s.syncSingleFileLocked(ctx, absPath) })
	s.mu.Unlock()
	if wErr != nil {
		return "", wErr
	}
	return relPath, nil
}
func extractJSONPayload(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if json.Valid([]byte(s)) {
		return s
	}
	if start := strings.IndexByte(s, '{'); start >= 0 {
		if end := strings.LastIndexByte(s, '}'); end > start {
			if cand := strings.TrimSpace(s[start : end+1]); json.Valid([]byte(cand)) {
				return cand
			}
		}
	}
	if idx := strings.Index(s, "```"); idx >= 0 {
		rest := s[idx+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.LastIndex(rest, "```"); end >= 0 {
			s = strings.TrimSpace(rest[:end])
		}
	}
	start := strings.IndexByte(s, '{')
	if end := strings.LastIndexByte(s, '}'); start >= 0 && end > start {
		return strings.TrimSpace(s[start : end+1])
	}
	return s
}
func mergeTags(base, extra []string) []string {
	merged := make([]string, 0, len(base)+len(extra))
	merged = append(merged, base...)
	merged = append(merged, extra...)
	return NormalizeTags(merged)
}
