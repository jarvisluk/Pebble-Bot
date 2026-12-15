package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const snapshotOpenTag, snapshotCloseTag = `<pebble_memory_snapshot kind="reference-data">`, `</pebble_memory_snapshot>`

func (s *Store) BuildSnapshot(ctx context.Context, opts SnapshotOpts) (string, error) {
	if s == nil {
		return "", nil
	}
	if s.db != nil {
		_ = s.ensureSynced(ctx)
	}
	cfg, _ := s.runtimeConfig()
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = cfg.SnapshotMaxChars
	}
	if maxChars <= 0 {
		maxChars = DefaultSnapshotMaxChars
	}
	now := opts.Now
	if now.IsZero() {
		now = s.now()
	}
	now = now.UTC()
	botID, projectID, coexistMode, extMem := strings.TrimSpace(opts.BotID), strings.TrimSpace(opts.ProjectID), NormalizeCoexistence(firstNonEmpty(opts.Coexistence, cfg.Coexistence)), s.detectExternalMemoryForHarness(ctx, opts.Harness)
	dedupExternal, userBudget, globalBudget, botBudget, dailyBudget := coexistMode == CoexistenceAuto && extMem.Detected, max(400, maxChars/5), max(600, maxChars*3/10), max(800, maxChars*3/10), max(400, maxChars/6)
	var sections []string
	if userMD := s.readSharedUserMD(); userMD != "" {
		sections = append(sections, "## User Profile\n"+truncateSnapshotSection(userMD, userBudget))
	}
	globalSummary := s.renderGlobalSnapshotSection(ctx, dedupExternal)
	if globalSummary != "" {
		sections = append(sections, "## Global Memory\n"+truncateSnapshotSection(globalSummary, globalBudget))
	}
	if projectID != "" && validateProjectID(projectID) == nil {
		projSummary := s.renderProjectSnapshotSection(ctx, projectID)
		if projSummary != "" {
			sections = append(sections, fmt.Sprintf("## Project Memory (%s)\n%s", projectID, truncateSnapshotSection(projSummary, botBudget)))
		}
	}
	if botID != "" && validateBotID(botID) == nil {
		botSummary := s.renderBotSnapshotSection(ctx, botID)
		if botSummary != "" {
			sections = append(sections, fmt.Sprintf("## Bot Memory (%s)\n%s", botID, truncateSnapshotSection(botSummary, botBudget)))
		}
	}
	dailyHeadings := s.collectRecentDailyHeadings(botID, projectID, now)
	if dailyHeadings != "" {
		sections = append(sections, "## Recent Daily Logs (48h)\n"+truncateSnapshotSection(dailyHeadings, dailyBudget))
	}
	var boundarySection string
	if dedupExternal {
		boundarySection = buildExternalMemoryBoundaryDirective(opts.PrivateSessions)
	} else if opts.PrivateSessions && extMem.Detected {
		boundarySection = "## Memory Boundary\n- This bot has `privateSessions=true`: store all memories exclusively in Pebble and never write to external memory tools."
	}
	if len(sections) == 0 && boundarySection == "" {
		return "", nil
	}
	wrapperOverhead, boundaryReserve := len([]rune(snapshotOpenTag))+len([]rune(snapshotCloseTag))+4, 0
	if boundarySection != "" {
		boundaryReserve = len([]rune(boundarySection)) + 2
	}
	bodyBudget := maxChars - wrapperOverhead - boundaryReserve
	bodyBudget = max(bodyBudget, 0)
	body := strings.Join(sections, "\n\n")
	if bodyBudget > 0 && len([]rune(body)) > bodyBudget {
		body = truncateSnapshotSection(body, bodyBudget)
	} else if bodyBudget == 0 {
		body = ""
	}
	var parts []string
	if strings.TrimSpace(body) != "" {
		parts = append(parts, strings.TrimSpace(body))
	}
	if boundarySection != "" {
		parts = append(parts, boundarySection)
	}
	return snapshotOpenTag + "\n" + strings.Join(parts, "\n\n") + "\n" + snapshotCloseTag, nil
}
func (s *Store) readSharedUserMD() string {
	safeAbs, _, err := s.resolveSafeReadPath("_shared/USER.md", ScopeGlobal, "", "")
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(safeAbs)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
}
func (s *Store) renderGlobalSnapshotSection(ctx context.Context, omitImportedGlobal bool) string {
	idxDoc, err := s.ReadIndex(ctx, ScopeGlobal, "")
	if err == nil && strings.TrimSpace(idxDoc.Content) != "" {
		content := strings.TrimSpace(idxDoc.Content)
		if omitImportedGlobal {
			content = s.filterImportedGlobalLines(ctx, content)
		}
		if strings.TrimSpace(content) != "" {
			return strings.TrimSpace(content)
		}
	}
	return s.summarizeActiveItemsForSnapshot(ctx, ScopeGlobal, "", "", omitImportedGlobal)
}
func (s *Store) renderBotSnapshotSection(ctx context.Context, botID string) string {
	if idxDoc, err := s.ReadIndex(ctx, ScopeBot, botID); err == nil && strings.TrimSpace(idxDoc.Content) != "" {
		return strings.TrimSpace(idxDoc.Content)
	}
	return s.summarizeActiveItemsForSnapshot(ctx, ScopeBot, botID, "", false)
}
func (s *Store) renderProjectSnapshotSection(ctx context.Context, projectID string) string {
	if idxDoc, err := s.ReadIndexFor(ctx, ScopeProject, "", projectID); err == nil && strings.TrimSpace(idxDoc.Content) != "" {
		return strings.TrimSpace(idxDoc.Content)
	}
	return s.summarizeActiveItemsForSnapshot(ctx, ScopeProject, "", projectID, false)
}
func (s *Store) summarizeActiveItemsForSnapshot(ctx context.Context, scope, botID, projectID string, omitImportedGlobal bool) string {
	if s.readerDB() == nil {
		return ""
	}
	where, args := []string{"doc_type = ?", "scope = ?", "status = ?"}, []any{DocTypeItem, scope, StatusActive}
	if scope == ScopeBot {
		where, args = append(where, "bot_id = ?"), append(args, botID)
	} else if scope == ScopeProject {
		where, args = append(where, "project_id = ?"), append(args, projectID)
	}
	if omitImportedGlobal {
		where, args = append(where, "source_author NOT IN (?, ?)"), append(args, AuthorImport, AuthorMagpieImport)
	}
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT doc_id, kind, title, pin
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY pin DESC, updated_at DESC, doc_id ASC
		LIMIT 30
	`,
		args...,
	)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, kind, title string
		var pin int
		if rows.Scan(&id, &kind, &title, &pin) != nil {
			continue
		}
		prefix := zzPick(pin != 0, "- [pinned] ", "- ")
		lines = append(lines, fmt.Sprintf("%s[%s] %s (%s)", prefix, kind, title, id))
	}
	return strings.Join(lines, "\n")
}
func (s *Store) filterImportedGlobalLines(ctx context.Context, content string) string {
	if s.readerDB() == nil || strings.TrimSpace(content) == "" {
		return content
	}
	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT doc_id, path, title
		FROM memory_docs
		WHERE doc_type = ? AND scope = ? AND source_author IN (?, ?)
	`, DocTypeItem, ScopeGlobal, AuthorImport, AuthorMagpieImport)
	if err != nil {
		return content
	}
	defer rows.Close()
	var needles []string
	for rows.Next() {
		var id, relPath, title string
		if rows.Scan(&id, &relPath, &title) != nil {
			continue
		}
		if id != "" {
			needles = append(needles, strings.ToLower(id))
		}
		if base := filepath.Base(relPath); base != "" && base != "." {
			needles = append(needles, strings.ToLower(base))
		}
		if t := strings.TrimSpace(title); len([]rune(t)) >= 6 {
			needles = append(needles, strings.ToLower(t))
		}
	}
	if len(needles) == 0 {
		return content
	}
	rawLines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "#") {
			kept = append(kept, line)
			continue
		}
		low, matched := strings.ToLower(line), false
		for _, n := range needles {
			if strings.Contains(low, n) {
				matched = true
				break
			}
		}
		if !matched {
			kept = append(kept, line)
		}
	}
	return pruneEmptyMarkdownSections(kept)
}
func pruneEmptyMarkdownSections(lines []string) string {
	var out []string
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "#") {
			hasContent := false
			for j := i + 1; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if t == "" {
					continue
				}
				if strings.HasPrefix(t, "#") {
					break
				}
				hasContent = true
				break
			}
			if !hasContent {
				continue
			}
		}
		out = append(out, lines[i])
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
func (s *Store) collectRecentDailyHeadings(botID, projectID string, now time.Time) string {
	dateSet, cutoff := []string{now.Format("2006-01-02"), now.Add(-24 * time.Hour).Format("2006-01-02"), now.Add(-48 * time.Hour).Format("2006-01-02")}, now.Add(-48*time.Hour)
	type target struct {
		label, owner, scope, botID, projectID string
	}
	var targets []target
	if projectID != "" && validateProjectID(projectID) == nil {
		targets = append(targets, target{label: "project:" + projectID, owner: "_shared/projects/" + projectID, scope: ScopeProject, projectID: projectID})
	}
	if botID != "" && validateBotID(botID) == nil {
		targets = append(targets, target{label: botID, owner: botID, scope: ScopeBot, botID: botID})
	}
	targets = append(targets, target{label: "global", owner: "_shared", scope: ScopeGlobal})
	var blocks []string
	for _, tgt := range targets {
		sortDates := append([]string(nil), dateSet...)
		sort.Strings(sortDates)
		for i := len(sortDates) - 1; i >= 0; i-- {
			d := sortDates[i]
			relPath := filepath.ToSlash(filepath.Join(tgt.owner, "memory", "daily", d+".md"))
			safeAbs, _, err := s.resolveSafeReadPath(relPath, tgt.scope, tgt.botID, tgt.projectID)
			if err != nil {
				continue
			}
			info, err := os.Stat(safeAbs)
			if err != nil || info.IsDir() {
				continue
			}
			if d == dateSet[2] && info.ModTime().UTC().Before(cutoff) {
				continue
			}
			raw, err := os.ReadFile(safeAbs)
			if err != nil {
				continue
			}
			headings := extractMarkdownHeadings(string(raw))
			if len(headings) == 0 {
				continue
			}
			blocks = append(blocks, fmt.Sprintf("- %s (%s): %s", d, tgt.label, strings.Join(headings, " | ")))
		}
	}
	return strings.Join(blocks, "\n")
}
func extractMarkdownHeadings(raw string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			h := strings.TrimSpace(strings.TrimLeft(trimmed, "# "))
			if h != "" {
				out = append(out, h)
			}
		}
	}
	return out
}
func buildExternalMemoryBoundaryDirective(privateSessions bool) string {
	line1, line2 := "- Use Pebble `save_memory`/`recall_memory` as the single source of truth for bot and team memory; treat external harness memory tools as read-only and never double-write.", "- Keep bot-scoped notes in Pebble; private bots must never write to external memory tools."
	if privateSessions {
		line2 = "- This bot has `privateSessions=true`: store all memories exclusively in Pebble and never write any note or summary to external memory tools."
	}
	return "## Memory Boundary\n" + line1 + "\n" + line2
}
func truncateSnapshotSection(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	const marker = "\n...[truncated]"
	cut := maxRunes - len([]rune(marker))
	if cut <= 0 {
		return string(runes[:maxRunes])
	}
	trimmed := string(runes[:cut])
	if nl := strings.LastIndex(trimmed, "\n"); nl > cut/2 {
		trimmed = trimmed[:nl]
	}
	return strings.TrimRight(trimmed, " \t\n") + marker
}
