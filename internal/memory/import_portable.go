package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	PortableImportStrategyAppend = "append"
	PortableImportStrategyMerge  = "merge"
	maxPortableImportItems       = 200
	importSnapshotsRelDir        = "_shared/memory/.import-snapshots"
)

var (
	reCodeFenceBlock = regexp.MustCompile("(?s)```(?:json|yaml|markdown|md|text)?\\s*\\n?(.*?)\\n?```")
	reBulletWithKind = regexp.MustCompile(`^[-*•]\s*\[([A-Za-z_ -]+)\]\s*(.+)$`)
	reSafeSnapshotID = regexp.MustCompile(`^imp_[a-z0-9_-]{8,64}$`)
	reSafeSourceSlug = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// PortableImportReq represents a request to preview or commit third-party memory imports.
type PortableImportReq struct {
	Raw      string `json:"raw"`
	Source   string `json:"source,omitempty"`
	Strategy string `json:"strategy,omitempty"`
	Scope    string `json:"scope,omitempty"`
	BotID    string `json:"botId,omitempty"`
}

// PortableImportCandidate is a single parsed and classified import item.
type PortableImportCandidate struct {
	Index       int      `json:"index"`
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Text        string   `json:"text"`
	Why         string   `json:"why,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Action      string   `json:"action"` // "add" | "duplicate" | "blocked" | "merge_skip"
	Reason      string   `json:"reason,omitempty"`
	SecretKind  string   `json:"secretKind,omitempty"`
	SecretField string   `json:"secretField,omitempty"`
	MatchesID   string   `json:"matchesId,omitempty"`
	MatchesPin  bool     `json:"matchesPin,omitempty"`
}

// PortableImportDiffCounts summarizes the preview/commit breakdown.
type PortableImportDiffCounts struct {
	Parsed    int `json:"parsed"`
	Add       int `json:"add"`
	Duplicate int `json:"duplicate"`
	Blocked   int `json:"blocked"`
	MergeSkip int `json:"mergeSkip,omitempty"`
}

// PortableImportPreviewResult is returned by PreviewPortableImport.
type PortableImportPreviewResult struct {
	OK           bool                      `json:"ok"`
	Source       string                    `json:"source"`
	Strategy     string                    `json:"strategy"`
	Scope        string                    `json:"scope"`
	BotID        string                    `json:"botId,omitempty"`
	ParseMode    string                    `json:"parseMode"`
	Warnings     []string                  `json:"warnings,omitempty"`
	Counts       PortableImportDiffCounts  `json:"counts"`
	Items        []PortableImportCandidate `json:"items"`
	ProtectedRef bool                      `json:"protectedRef"`
}

// PortableImportCommitResult is returned by CommitPortableImport.
type PortableImportCommitResult struct {
	OK             bool                      `json:"ok"`
	SnapshotID     string                    `json:"snapshotId,omitempty"`
	Source         string                    `json:"source"`
	Strategy       string                    `json:"strategy"`
	StrategyUsed   string                    `json:"strategyUsed"`
	FallbackUsed   bool                      `json:"fallbackUsed,omitempty"`
	FallbackReason string                    `json:"fallbackReason,omitempty"`
	Scope          string                    `json:"scope"`
	BotID          string                    `json:"botId,omitempty"`
	Imported       int                       `json:"imported"`
	Skipped        int                       `json:"skipped"`
	Blocked        int                       `json:"blocked"`
	Items          []Item                    `json:"items,omitempty"`
	Warnings       []string                  `json:"warnings,omitempty"`
	Counts         PortableImportDiffCounts  `json:"counts"`
	PreviewItems   []PortableImportCandidate `json:"previewItems,omitempty"`
}

// PortableImportRollbackResult is returned by RollbackPortableImport.
type PortableImportRollbackResult struct {
	OK         bool   `json:"ok"`
	SnapshotID string `json:"snapshotId"`
	Removed    int    `json:"removed"`
}

// PortableImportSnapshot persists the pre-write manifest so imports can be cleanly rolled back.
type PortableImportSnapshot struct {
	SnapshotID   string            `json:"snapshotId"`
	CreatedAt    string            `json:"createdAt"`
	Source       string            `json:"source"`
	StrategyUsed string            `json:"strategyUsed"`
	Scope        string            `json:"scope"`
	BotID        string            `json:"botId,omitempty"`
	CreatedFiles []string          `json:"createdFiles"`
	Previous     map[string]string `json:"previous,omitempty"`
	RolledBackAt string            `json:"rolledBackAt,omitempty"`
}

// ExistingMemorySummary is a compact, non-secret summary used as read-only context for LLM merge.
type ExistingMemorySummary struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Pin   bool   `json:"pin,omitempty"`
}

// NormalizeImportSource returns a canonical lowercase tag slug for imported:<source>.
func NormalizeImportSource(src string) string {
	s := strings.ToLower(strings.TrimSpace(src))
	switch s {
	case "", "other", "unknown", "agent":
		return "other"
	case "chatgpt", "openai", "gpt":
		return "chatgpt"
	case "claude", "anthropic":
		return "claude"
	case "gemini", "google":
		return "gemini"
	}
	s = reSafeSourceSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if s == "" {
		return "other"
	}
	if len(s) > 24 {
		s = s[:24]
	}
	return s
}

// NormalizeImportStrategy returns "append" (default) or "merge".
func NormalizeImportStrategy(strategy string) string {
	if strings.EqualFold(strings.TrimSpace(strategy), PortableImportStrategyMerge) {
		return PortableImportStrategyMerge
	}
	return PortableImportStrategyAppend
}

func resolveImportScopeAndBot(scope, botID string) (string, string, error) {
	sc, err := NormalizeScope(scope, botID)
	if err != nil {
		return "", "", err
	}
	switch sc {
	case ScopeGlobal, ScopeAll:
		return ScopeGlobal, "", nil
	case ScopeBot:
		bid := strings.TrimSpace(botID)
		if err := validateBotID(bid); err != nil {
			return "", "", err
		}
		return ScopeBot, bid, nil
	default:
		return "", "", fmt.Errorf("%w: portable import supports global or bot scope only", ErrInvalidScope)
	}
}

func ensureImportTags(tags []string, source string) []string {
	forcedTag := "imported:" + NormalizeImportSource(source)
	merged := make([]string, 0, len(tags)+1)
	merged = append(merged, tags...)
	merged = append(merged, forcedTag)
	return NormalizeTags(merged)
}

func stripCodeFences(raw string) []string {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), "\r\n", "\n")
	if norm == "" {
		return nil
	}
	matches := reCodeFenceBlock.FindAllStringSubmatch(norm, -1)
	if len(matches) == 0 {
		return []string{norm}
	}
	out := make([]string, 0, len(matches)+1)
	for _, m := range matches {
		if inner := strings.TrimSpace(m[1]); inner != "" {
			out = append(out, inner)
		}
	}
	out = append(out, norm)
	return out
}

func extractJSONSlice(s string) string {
	s = strings.TrimSpace(s)
	arrStart, arrEnd := strings.IndexByte(s, '['), strings.LastIndexByte(s, ']')
	objStart, objEnd := strings.IndexByte(s, '{'), strings.LastIndexByte(s, '}')
	if objStart >= 0 && objEnd > objStart && (arrStart < 0 || objStart < arrStart) {
		return s[objStart : objEnd+1]
	}
	if arrStart >= 0 && arrEnd > arrStart {
		return s[arrStart : arrEnd+1]
	}
	return ""
}

type rawPortableJSONItem struct {
	Kind    string   `json:"kind"`
	Type    string   `json:"type"`
	Title   string   `json:"title"`
	Text    string   `json:"text"`
	Content string   `json:"content"`
	Body    string   `json:"body"`
	Why     string   `json:"why"`
	Reason  string   `json:"reason"`
	Tags    []string `json:"tags"`
}

func (r rawPortableJSONItem) toCandidate(idx int, source string) (PortableImportCandidate, bool) {
	text := strings.TrimSpace(firstNonEmpty(r.Text, r.Content, r.Body))
	title := strings.TrimSpace(r.Title)
	if text == "" && title == "" {
		return PortableImportCandidate{}, false
	}
	if text == "" {
		text = title
	}
	return PortableImportCandidate{
		Index:  idx,
		Kind:   NormalizeKind(firstNonEmpty(r.Kind, r.Type)),
		Title:  DeriveTitle(title, text),
		Text:   text,
		Why:    strings.TrimSpace(firstNonEmpty(r.Why, r.Reason)),
		Tags:   ensureImportTags(r.Tags, source),
		Action: "add",
	}, true
}

func tryParseJSONPortable(block, source string) ([]PortableImportCandidate, bool) {
	slice := extractJSONSlice(block)
	if slice == "" {
		return nil, false
	}
	var arr []rawPortableJSONItem
	if err := json.Unmarshal([]byte(slice), &arr); err == nil && len(arr) > 0 {
		out := make([]PortableImportCandidate, 0, len(arr))
		for _, raw := range arr {
			if c, ok := raw.toCandidate(len(out), source); ok {
				out = append(out, c)
			}
		}
		if len(out) > 0 {
			return out, true
		}
	}
	var wrapper struct {
		Items    []rawPortableJSONItem `json:"items"`
		Memories []rawPortableJSONItem `json:"memories"`
		Data     []rawPortableJSONItem `json:"data"`
	}
	if err := json.Unmarshal([]byte(slice), &wrapper); err == nil {
		list := wrapper.Items
		if len(list) == 0 {
			list = wrapper.Memories
		}
		if len(list) == 0 {
			list = wrapper.Data
		}
		if len(list) > 0 {
			out := make([]PortableImportCandidate, 0, len(list))
			for _, raw := range list {
				if c, ok := raw.toCandidate(len(out), source); ok {
					out = append(out, c)
				}
			}
			if len(out) > 0 {
				return out, true
			}
		}
	}
	return nil, false
}

func isChatterLine(line string) bool {
	low := strings.ToLower(strings.TrimSpace(line))
	if low == "" {
		return true
	}
	prefixes := []string{
		"sure!", "sure,", "here are", "here is", "below is", "below are",
		"certainly", "of course", "happy to help", "hope this helps",
		"let me know", "好的", "当然", "以下是", "下面是我", "希望这对你", // i18n:allow-cjk
		"如果你需要", "如需调整", "note:", "说明：", "备注：", // i18n:allow-cjk
	}
	for _, p := range prefixes {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

func parseMarkdownPortable(raw, source string) []PortableImportCandidate {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []PortableImportCandidate
	currentKind := KindFact
	currentTitle := ""
	var buf []string

	flush := func() {
		body := strings.TrimSpace(strings.Join(buf, "\n"))
		buf = buf[:0]
		if body == "" && currentTitle == "" {
			return
		}
		if body == "" {
			body = currentTitle
		}
		out = append(out, PortableImportCandidate{
			Index:  len(out),
			Kind:   NormalizeKind(currentKind),
			Title:  DeriveTitle(currentTitle, body),
			Text:   body,
			Tags:   ensureImportTags(nil, source),
			Action: "add",
		})
		currentTitle = ""
	}

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") {
			continue
		}
		if strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") {
			flush()
			heading := strings.TrimSpace(strings.TrimLeft(line, "# "))
			if m := reBulletWithKind.FindStringSubmatch("- " + heading); len(m) == 3 {
				currentKind = NormalizeKind(m[1])
				currentTitle = strings.TrimSpace(m[2])
			} else {
				currentKind = NormalizeKind(heading)
				if currentKind == KindFact && !strings.EqualFold(heading, KindFact) {
					currentTitle = heading
				}
			}
			continue
		}
		if m := reBulletWithKind.FindStringSubmatch(line); len(m) == 3 {
			flush()
			rest := strings.TrimSpace(m[2])
			title, body := "", rest
			if sep := strings.IndexAny(rest, ":："); sep > 0 && sep < 64 { // i18n:allow-cjk
				title = strings.TrimSpace(rest[:sep])
				body = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(rest[sep:], ":"), "：")) // i18n:allow-cjk
			}
			out = append(out, PortableImportCandidate{
				Index:  len(out),
				Kind:   NormalizeKind(m[1]),
				Title:  DeriveTitle(title, body),
				Text:   cmp.Or(body, rest),
				Tags:   ensureImportTags(nil, source),
				Action: "add",
			})
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "• ") {
			if len(buf) > 0 && currentTitle == "" {
				flush()
			}
			itemText := strings.TrimSpace(strings.TrimLeft(line, "-*• "))
			if itemText != "" && !isChatterLine(itemText) {
				if currentTitle != "" {
					buf = append(buf, "- "+itemText)
				} else {
					title, body := "", itemText
					if sep := strings.IndexAny(itemText, ":："); sep > 0 && sep < 64 { // i18n:allow-cjk
						title = strings.TrimSpace(itemText[:sep])
						body = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(itemText[sep:], ":"), "：")) // i18n:allow-cjk
					}
					out = append(out, PortableImportCandidate{
						Index:  len(out),
						Kind:   NormalizeKind(currentKind),
						Title:  DeriveTitle(title, body),
						Text:   cmp.Or(body, itemText),
						Tags:   ensureImportTags(nil, source),
						Action: "add",
					})
				}
			}
			continue
		}
		if isChatterLine(line) {
			continue
		}
		buf = append(buf, line)
	}
	flush()
	return out
}

// ParsePortableMemoryInput parses third-party agent output into structured candidates.
// It strips conversational chatter and Markdown code fences and tolerates JSON or Markdown formats.
func ParsePortableMemoryInput(raw, source string) (items []PortableImportCandidate, parseMode string, warnings []string) {
	normSrc := NormalizeImportSource(source)
	blocks := stripCodeFences(raw)
	if len(blocks) == 0 {
		return nil, "empty", nil
	}
	for _, b := range blocks {
		if parsed, ok := tryParseJSONPortable(b, normSrc); ok {
			items = parsed
			parseMode = "json"
			break
		}
	}
	if len(items) == 0 {
		items = parseMarkdownPortable(blocks[0], normSrc)
		if len(items) > 0 {
			parseMode = "markdown"
			warnings = append(warnings, "parsed_from_markdown_fallback")
		} else {
			parseMode = "none"
		}
	}
	if len(items) > maxPortableImportItems {
		items = items[:maxPortableImportItems]
		warnings = append(warnings, fmt.Sprintf("truncated_to_%d_items", maxPortableImportItems))
	}
	return items, parseMode, warnings
}

func (s *Store) loadExistingDedupInfo(ctx context.Context, targetScope, targetBot string) (ids map[string]bool, fps map[string]string, pinnedFPs map[string]bool) {
	ids, fps, pinnedFPs = map[string]bool{}, map[string]string{}, map[string]bool{}
	if s.db == nil {
		return ids, fps, pinnedFPs
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT doc_id, scope, bot_id, title, body, pin
		FROM memory_docs
		WHERE doc_type = ?
	`, DocTypeItem)
	if err != nil {
		return ids, fps, pinnedFPs
	}
	defer rows.Close()
	for rows.Next() {
		var id, sc, bid, title, body string
		var pin int
		if rows.Scan(&id, &sc, &bid, &title, &body, &pin) != nil {
			continue
		}
		ids[id] = true
		fp := Fingerprint(sc, bid, title, body)
		fps[fp] = id
		if pin != 0 {
			pinnedFPs[fp] = true
		}
		if targetScope == ScopeGlobal && sc == ScopeGlobal && bid == "" {
			fps[fp] = id
		}
	}
	return ids, fps, pinnedFPs
}

func isProtectedTargetRef(title, text string) bool {
	combined := strings.ToLower(title + "\n" + text)
	return strings.Contains(combined, "_shared/user.md")
}

// ClassifyPortableCandidates runs SecretGuard, protected-file checks, and idempotent dedup.
func (s *Store) ClassifyPortableCandidates(ctx context.Context, items []PortableImportCandidate, scope, botID, source string) ([]PortableImportCandidate, PortableImportDiffCounts) {
	_, existingFPs, pinnedFPs := s.loadExistingDedupInfo(ctx, scope, botID)
	seenFPs := make(map[string]bool, len(items))
	out := make([]PortableImportCandidate, 0, len(items))
	var counts PortableImportDiffCounts
	for i, c := range items {
		c.Index = i
		c.Kind = NormalizeKind(c.Kind)
		c.Title = DeriveTitle(c.Title, c.Text)
		c.Tags = ensureImportTags(c.Tags, source)
		counts.Parsed++

		if isProtectedTargetRef(c.Title, c.Text) {
			c.Action = "blocked"
			c.Reason = "protected_user_md"
			c.SecretKind = "protected_file"
			counts.Blocked++
			out = append(out, c)
			continue
		}

		if err := CheckFields(map[string]string{
			"title": c.Title,
			"text":  c.Text,
			"why":   c.Why,
			"tags":  strings.Join(c.Tags, " "),
		}); err != nil {
			var secErr *SecretError
			c.Action = "blocked"
			c.Reason = "secret_detected"
			if errors.As(err, &secErr) {
				c.SecretKind = secErr.Kind
				c.SecretField = secErr.Field
			} else {
				c.SecretKind = "secret"
			}
			counts.Blocked++
			out = append(out, c)
			continue
		}

		fp := Fingerprint(scope, botID, c.Title, c.Text)
		if matchID, exists := existingFPs[fp]; exists {
			c.Action = "duplicate"
			c.Reason = "duplicate_existing"
			c.MatchesID = matchID
			c.MatchesPin = pinnedFPs[fp]
			counts.Duplicate++
			out = append(out, c)
			continue
		}
		if seenFPs[fp] {
			c.Action = "duplicate"
			c.Reason = "duplicate_in_batch"
			counts.Duplicate++
			out = append(out, c)
			continue
		}
		seenFPs[fp] = true
		c.Action = "add"
		counts.Add++
		out = append(out, c)
	}
	return out, counts
}

// ListExistingMemorySummaries returns compact read-only memory summaries for LLM merge context.
func (s *Store) ListExistingMemorySummaries(ctx context.Context, scope, botID string, limit int) ([]ExistingMemorySummary, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 80 {
		limit = 40
	}
	if _, err := s.SyncFromDisk(ctx); err != nil {
		return nil, err
	}
	where := []string{"doc_type = ?", "status = ?", "scope = ?"}
	args := []any{DocTypeItem, StatusActive, scope}
	if scope == ScopeBot {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT doc_id, kind, title, body, pin
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY pin DESC, updated_at DESC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExistingMemorySummary
	for rows.Next() {
		var it ExistingMemorySummary
		var pin int
		if rows.Scan(&it.ID, &it.Kind, &it.Title, &it.Text, &pin) != nil {
			continue
		}
		it.Pin = pin != 0
		it.Text = truncateRunes(strings.TrimSpace(it.Text), 240)
		out = append(out, it)
	}
	return out, nil
}

// PreviewPortableImport parses, runs SecretGuard, and computes idempotent diff without writing files.
func (s *Store) PreviewPortableImport(ctx context.Context, req PortableImportReq) (*PortableImportPreviewResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.Raw) == "" {
		return nil, fmt.Errorf("%w: import content is empty", ErrInvalidRequest)
	}
	scope, botID, err := resolveImportScopeAndBot(req.Scope, req.BotID)
	if err != nil {
		return nil, err
	}
	if _, err := s.SyncFromDisk(ctx); err != nil {
		return nil, err
	}
	source := NormalizeImportSource(req.Source)
	strategy := NormalizeImportStrategy(req.Strategy)
	parsed, parseMode, warnings := ParsePortableMemoryInput(req.Raw, source)
	classified, counts := s.ClassifyPortableCandidates(ctx, parsed, scope, botID, source)
	return &PortableImportPreviewResult{
		OK:           true,
		Source:       source,
		Strategy:     strategy,
		Scope:        scope,
		BotID:        botID,
		ParseMode:    parseMode,
		Warnings:     warnings,
		Counts:       counts,
		Items:        classified,
		ProtectedRef: true,
	}, nil
}

func (s *Store) snapshotsDir() string {
	return filepath.Join(s.workspacesDir, filepath.FromSlash(importSnapshotsRelDir))
}

func (s *Store) writeImportSnapshot(snap PortableImportSnapshot) error {
	dir := s.snapshotsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(filepath.Join(dir, snap.SnapshotID+".json"), raw, 0o600)
}

// CommitPortableImport writes only new non-duplicate, non-secret imported items after saving a rollback snapshot.
// It NEVER overwrites existing memories, pin=true items, or _shared/USER.md.
func (s *Store) CommitPortableImport(
	ctx context.Context,
	req PortableImportReq,
	prepared []PortableImportCandidate,
	strategyUsed string,
	fallbackUsed bool,
	fallbackReason string,
	warnings []string,
) (*PortableImportCommitResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	scope, botID, err := resolveImportScopeAndBot(req.Scope, req.BotID)
	if err != nil {
		return nil, err
	}
	if _, err := s.SyncFromDisk(ctx); err != nil {
		return nil, err
	}
	source := NormalizeImportSource(req.Source)
	reqStrategy := NormalizeImportStrategy(req.Strategy)
	strategyUsed = NormalizeImportStrategy(cmp.Or(strategyUsed, reqStrategy))

	classified, counts := s.ClassifyPortableCandidates(ctx, prepared, scope, botID, source)
	res := &PortableImportCommitResult{
		OK:             true,
		Source:         source,
		Strategy:       reqStrategy,
		StrategyUsed:   strategyUsed,
		FallbackUsed:   fallbackUsed,
		FallbackReason: fallbackReason,
		Scope:          scope,
		BotID:          botID,
		Skipped:        counts.Duplicate,
		Blocked:        counts.Blocked,
		Warnings:       warnings,
		Counts:         counts,
		PreviewItems:   classified,
	}

	var toWrite []PortableImportCandidate
	for _, c := range classified {
		if c.Action == "add" {
			toWrite = append(toWrite, c)
		}
	}
	if len(toWrite) == 0 {
		return res, nil
	}

	targetDir, err := s.memoryDir(scope, botID, "")
	if err != nil {
		return nil, err
	}
	nowISO := s.now().UTC().Format(time.RFC3339)
	snapshotID := fmt.Sprintf("imp_%s_%s", s.now().UTC().Format("20060102t150405"), randomShortID(4))
	snap := PortableImportSnapshot{
		SnapshotID:   snapshotID,
		CreatedAt:    nowISO,
		Source:       source,
		StrategyUsed: strategyUsed,
		Scope:        scope,
		BotID:        botID,
		CreatedFiles: make([]string, 0, len(toWrite)),
	}
	// Persist the manifest before the first write so rollback works even on partial failure.
	if err := s.writeImportSnapshot(snap); err != nil {
		return nil, err
	}

	existingIDs, existingFPs, _ := s.loadExistingDedupInfo(ctx, scope, botID)
	for _, c := range toWrite {
		if err := ctx.Err(); err != nil {
			_ = s.writeImportSnapshot(snap)
			return nil, err
		}
		fp := Fingerprint(scope, botID, c.Title, c.Text)
		if _, dup := existingFPs[fp]; dup {
			res.Skipped++
			continue
		}
		detID := "imp_" + source + "_" + sha256Hex([]byte(scope+"|"+botID+"|"+fp))[:12]
		if existingIDs[detID] {
			res.Skipped++
			continue
		}
		// Safety red line: always force source_author="import", pin=false, and imported:<source> tag.
		outFM := Frontmatter{
			ID:           detID,
			Scope:        scope,
			BotID:        botID,
			Kind:         NormalizeKind(c.Kind),
			Title:        DeriveTitle(c.Title, c.Text),
			Status:       StatusActive,
			Confidence:   DefaultConfidence,
			Pin:          false,
			Tags:         ensureImportTags(c.Tags, source),
			CreatedAt:    nowISO,
			UpdatedAt:    nowISO,
			SourceAuthor: AuthorImport,
			Why:          strings.TrimSpace(c.Why),
		}
		fileHash := sha256Hex([]byte(detID))[:8]
		fileName := fmt.Sprintf("%s-%s.md", Slugify(outFM.Title), fileHash)
		absPath := filepath.Join(targetDir, "items", fileName)
		if _, statErr := os.Stat(absPath); statErr == nil {
			// Never overwrite an existing file on disk.
			res.Skipped++
			continue
		}
		relPath, _ := filepath.Rel(s.workspacesDir, absPath)
		relPath = filepath.ToSlash(relPath)

		rendered := RenderMarkdownItem(outFM, c.Text)
		s.mu.Lock()
		wErr := AtomicWriteFile(absPath, []byte(rendered), 0o644)
		if wErr == nil {
			wErr = s.syncSingleFileLocked(ctx, absPath)
		}
		s.mu.Unlock()
		if wErr != nil {
			_ = s.writeImportSnapshot(snap)
			return nil, wErr
		}
		existingIDs[detID] = true
		existingFPs[fp] = detID
		snap.CreatedFiles = append(snap.CreatedFiles, relPath)
		res.Imported++
		res.Items = append(res.Items, itemFromFrontmatter(outFM, relPath, c.Text, OriginMemory))
	}

	if err := s.writeImportSnapshot(snap); err != nil {
		return nil, err
	}
	res.SnapshotID = snapshotID
	return res, nil
}

// RollbackPortableImport removes files created by a previous import snapshot and re-syncs the store.
func (s *Store) RollbackPortableImport(ctx context.Context, snapshotID string) (*PortableImportRollbackResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	snapshotID = strings.TrimSpace(snapshotID)
	if !reSafeSnapshotID.MatchString(snapshotID) {
		return nil, fmt.Errorf("%w: invalid snapshotId", ErrInvalidRequest)
	}
	snapPath := filepath.Join(s.snapshotsDir(), snapshotID+".json")
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var snap PortableImportSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("corrupt import snapshot: %w", err)
	}
	removed := 0
	s.mu.Lock()
	for _, rel := range snap.CreatedFiles {
		cleaned := filepath.ToSlash(filepath.Clean(rel))
		if strings.Contains(cleaned, "..") || !strings.Contains(cleaned, "/memory/items/") || strings.EqualFold(cleaned, "_shared/USER.md") {
			continue
		}
		absPath := filepath.Join(s.workspacesDir, filepath.FromSlash(cleaned))
		if !isWithinDir(s.workspacesDir, absPath) {
			continue
		}
		if rmErr := os.Remove(absPath); rmErr == nil {
			removed++
		} else if !os.IsNotExist(rmErr) {
			s.mu.Unlock()
			return nil, rmErr
		}
	}
	s.mu.Unlock()
	if _, err := s.SyncFromDisk(ctx); err != nil {
		return nil, err
	}
	snap.RolledBackAt = s.now().UTC().Format(time.RFC3339)
	_ = s.writeImportSnapshot(snap)
	return &PortableImportRollbackResult{
		OK:         true,
		SnapshotID: snapshotID,
		Removed:    removed,
	}, nil
}
