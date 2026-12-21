package mcp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
)

const (
	defaultDocSearchTokens = 1000
	minDocSearchTokens     = 200
	maxDocSearchTokens     = 4000
	defaultDocSearchLimit  = 5
	maxDocSearchLimit      = 12
)

func docSearchToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "doc_search",
			"description": "Search docs/rules/*.md (or scope='all') and return ~1k-token snippets on demand.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Keywords or phrase to search (supports English and CJK).",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"rules", "all"},
						"description": "Optional doc scope: 'rules' (default, docs/rules/*.md) or 'all' (includes AGENTS.md, DESIGN.md, README.md).",
					},
					"doc": map[string]any{
						"type":        "string",
						"description": "Optional doc basename or repo-relative .md path filter (e.g. 'orchestration-and-context.md' or 'docs/rules/native-clients.md').",
					},
					"maxTokens": map[string]any{
						"type":        "integer",
						"description": "Approximate output token budget for returned snippets (default 1000, range 200-4000).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of ranked snippets to return (default 5, range 1-12).",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

func (s *Server) callDocSearchTool(name string, rawArgs json.RawMessage) (string, bool, bool) {
	if name != "doc_search" {
		return "", false, false
	}
	var args struct {
		Query     string `json:"query"`
		Scope     string `json:"scope"`
		Doc       string `json:"doc"`
		MaxTokens int    `json:"maxTokens"`
		Limit     int    `json:"limit"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true, true
		}
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return "query is required", true, true
	}
	scope := strings.ToLower(strings.TrimSpace(args.Scope))
	if scope == "" {
		scope = "rules"
	}
	if scope != "rules" && scope != "all" {
		return fmt.Sprintf("invalid scope %q (must be 'rules' or 'all')", args.Scope), true, true
	}
	maxTokens := args.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultDocSearchTokens
	}
	if maxTokens < minDocSearchTokens {
		maxTokens = minDocSearchTokens
	}
	if maxTokens > maxDocSearchTokens {
		maxTokens = maxDocSearchTokens
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultDocSearchLimit
	}
	if limit > maxDocSearchLimit {
		limit = maxDocSearchLimit
	}
	root := resolveDocSearchRoot(s.workspaceDir)
	if root == "" {
		return "no docs/rules directory found in workspace or current directory", true, true
	}
	docFilter := strings.TrimSpace(args.Doc)
	if docFilter != "" {
		if err := validateDocFilter(docFilter); err != nil {
			return err.Error(), true, true
		}
	}
	text, err := searchRuleDocs(root, query, scope, docFilter, maxTokens, limit)
	if err != nil {
		return err.Error(), true, true
	}
	return text, false, true
}

func resolveDocSearchRoot(workspaceDir string) string {
	candidates := make([]string, 0, 2)
	if ws := strings.TrimSpace(workspaceDir); ws != "" {
		candidates = append(candidates, ws)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = append(candidates, wd)
	}
	for _, start := range candidates {
		dir, err := filepath.Abs(start)
		if err != nil {
			continue
		}
		for {
			info, err := os.Stat(filepath.Join(dir, "docs", "rules"))
			if err == nil && info.IsDir() {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func validateDocFilter(docFilter string) error {
	if filepath.IsAbs(docFilter) {
		return fmt.Errorf("doc filter must be a relative path or filename")
	}
	cleaned := filepath.ToSlash(filepath.Clean(docFilter))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return fmt.Errorf("doc filter must not traverse outside repository root")
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		return fmt.Errorf("doc filter must target a .md file")
	}
	return nil
}

type docSection struct {
	Path      string
	Heading   string
	StartLine int
	EndLine   int
	Body      string
}

type scoredDocSection struct {
	docSection
	Score int
}

func estimateDocTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}

func collectDocFiles(root, scope, docFilter string) ([]string, error) {
	rulesDir := filepath.Join(root, "docs", "rules")
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		return nil, fmt.Errorf("read docs/rules: %w", err)
	}
	files := make([]string, 0, len(entries)+3)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		files = append(files, filepath.ToSlash(filepath.Join("docs", "rules", e.Name())))
	}
	slices.Sort(files)
	if scope == "all" {
		for _, extra := range []string{"AGENTS.md", "DESIGN.md", "README.md"} {
			if _, err := os.Stat(filepath.Join(root, extra)); err == nil {
				files = append(files, extra)
			}
		}
	}
	if docFilter == "" {
		return files, nil
	}
	normFilter := strings.ToLower(filepath.ToSlash(filepath.Clean(docFilter)))
	filtered := make([]string, 0, 2)
	for _, f := range files {
		lf := strings.ToLower(f)
		if lf == normFilter || strings.ToLower(filepath.Base(f)) == normFilter {
			filtered = append(filtered, f)
		}
	}
	if len(filtered) == 0 {
		return nil, fmt.Errorf("no doc matching %q in scope %q", docFilter, scope)
	}
	return filtered, nil
}

func parseMarkdownSections(relPath, content string) []docSection {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var sections []docSection
	var headingStack [3]string
	curHeading := filepath.Base(relPath)
	curStart := 1
	var buf []string
	inFence := false

	flush := func(endLine int) {
		body := strings.TrimSpace(strings.Join(buf, "\n"))
		if body == "" {
			return
		}
		sections = append(sections, docSection{
			Path:      relPath,
			Heading:   curHeading,
			StartLine: curStart,
			EndLine:   endLine,
			Body:      body,
		})
	}

	for i, line := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			buf = append(buf, line)
			continue
		}
		if !inFence && strings.HasPrefix(trimmed, "#") {
			level := 0
			for level < len(trimmed) && trimmed[level] == '#' {
				level++
			}
			if level >= 1 && level <= 3 && level < len(trimmed) && trimmed[level] == ' ' {
				flush(lineNo - 1)
				title := strings.TrimSpace(trimmed[level:])
				headingStack[level-1] = title
				for j := level; j < len(headingStack); j++ {
					headingStack[j] = ""
				}
				parts := make([]string, 0, 3)
				for _, h := range headingStack {
					if h != "" {
						parts = append(parts, h)
					}
				}
				curHeading = strings.Join(parts, " > ")
				curStart = lineNo
				buf = buf[:0]
				buf = append(buf, line)
				continue
			}
		}
		buf = append(buf, line)
	}
	flush(len(lines))
	return sections
}

func tokenizeDocQuery(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	seen := make(map[string]struct{}, 16)
	var tokens []string
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	var asciiBuf strings.Builder
	var cjkRun []rune
	flushASCII := func() {
		if asciiBuf.Len() > 0 {
			tok := asciiBuf.String()
			asciiBuf.Reset()
			if len(tok) >= 2 || unicode.IsDigit(rune(tok[0])) {
				add(tok)
			}
		}
	}
	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		if len(cjkRun) == 1 {
			add(string(cjkRun))
		} else {
			for i := 0; i < len(cjkRun)-1; i++ {
				add(string(cjkRun[i : i+2]))
			}
			if len(cjkRun) <= 6 {
				add(string(cjkRun))
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range q {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.'):
			flushCJK()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()

	if len(tokens) == 0 {
		add(q)
	}
	return tokens
}

func scoreDocSection(sec docSection, lowerPhrase string, tokens []string) int {
	lPath := strings.ToLower(sec.Path)
	lHead := strings.ToLower(sec.Heading)
	lBody := strings.ToLower(sec.Body)

	score := 0
	if lowerPhrase != "" {
		if strings.Contains(lHead, lowerPhrase) {
			score += 20
		}
		if strings.Contains(lPath, lowerPhrase) {
			score += 12
		}
		if strings.Contains(lBody, lowerPhrase) {
			score += 10
		}
	}

	distinctHits := 0
	for _, tok := range tokens {
		hit := false
		if strings.Contains(lHead, tok) {
			score += 5
			hit = true
		}
		if strings.Contains(lPath, tok) {
			score += 4
			hit = true
		}
		if c := strings.Count(lBody, tok); c > 0 {
			score += min(c, 4)
			hit = true
		}
		if hit {
			distinctHits++
		}
	}
	if distinctHits > 1 {
		score += distinctHits * 3
	}
	return score
}

func truncateToTokenBudget(text string, maxTokens int) (string, bool) {
	if maxTokens <= 0 {
		return "", true
	}
	maxBytes := maxTokens * 4
	if len(text) <= maxBytes {
		return text, false
	}
	const suffix = "\n...[truncated; narrow with doc=... or raise maxTokens]"
	target := maxBytes - len(suffix)
	if target <= 0 {
		return "", true
	}
	lines := strings.Split(text, "\n")
	var out strings.Builder
	for _, line := range lines {
		addLen := len(line)
		if out.Len() > 0 {
			addLen++
		}
		if out.Len()+addLen > target {
			break
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
	}
	if out.Len() == 0 {
		cut := target
		for cut > 0 && cut < len(text) && (text[cut]&0xC0) == 0x80 {
			cut--
		}
		out.WriteString(text[:cut])
	}
	out.WriteString(suffix)
	return out.String(), true
}

const (
	docSearchCacheMaxRoots   = 16
	docSearchCacheMaxQueries = 64
)

type docFileStatSig struct {
	abs       string
	size      int64
	mtimeNano int64
}

type indexedDocSection struct {
	docSection
	lPath string
	lHead string
	lBody string
}

type docSearchQueryKey struct {
	query     string
	docFilter string
	maxTokens int
	limit     int
}

type docSearchIndexKey struct {
	root  string
	scope string
}

type docSearchIndexEntry struct {
	rulesDir          string
	rulesDirMtimeNano int64
	sigs              []docFileStatSig
	files             []string
	sections          []indexedDocSection
	queryCache        map[docSearchQueryKey]string
}

var (
	docSearchCacheMu sync.RWMutex
	docSearchCache   = make(map[docSearchIndexKey]*docSearchIndexEntry)
)

func invalidateDocSearchCache() {
	docSearchCacheMu.Lock()
	clear(docSearchCache)
	docSearchCacheMu.Unlock()
}

func docSearchEntryValid(ent *docSearchIndexEntry) bool {
	if ent == nil {
		return false
	}
	dirInfo, err := os.Stat(ent.rulesDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.ModTime().UnixNano() != ent.rulesDirMtimeNano {
		return false
	}
	for i := range ent.sigs {
		sig := &ent.sigs[i]
		fi, err := os.Stat(sig.abs)
		if sig.size < 0 {
			if err == nil {
				return false
			}
			continue
		}
		if err != nil || fi.IsDir() || fi.Size() != sig.size || fi.ModTime().UnixNano() != sig.mtimeNano {
			return false
		}
	}
	return true
}

func buildDocSearchIndexEntry(root, scope string) (*docSearchIndexEntry, error) {
	rulesDir := filepath.Join(root, "docs", "rules")
	dirInfo, err := os.Stat(rulesDir)
	if err != nil {
		return nil, fmt.Errorf("read docs/rules: %w", err)
	}
	files, err := collectDocFiles(root, scope, "")
	if err != nil {
		return nil, err
	}
	sigs := make([]docFileStatSig, 0, len(files)+3)
	var sections []indexedDocSection
	for _, rel := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		fi, serr := os.Stat(abs)
		if serr != nil {
			continue
		}
		raw, rerr := os.ReadFile(abs)
		if rerr != nil {
			continue
		}
		sigs = append(sigs, docFileStatSig{
			abs:       abs,
			size:      fi.Size(),
			mtimeNano: fi.ModTime().UnixNano(),
		})
		for _, sec := range parseMarkdownSections(rel, string(raw)) {
			sections = append(sections, indexedDocSection{
				docSection: sec,
				lPath:      strings.ToLower(sec.Path),
				lHead:      strings.ToLower(sec.Heading),
				lBody:      strings.ToLower(sec.Body),
			})
		}
	}
	if scope == "all" {
		for _, extra := range []string{"AGENTS.md", "DESIGN.md", "README.md"} {
			found := false
			for _, f := range files {
				if f == extra {
					found = true
					break
				}
			}
			if !found {
				sigs = append(sigs, docFileStatSig{abs: filepath.Join(root, extra), size: -1})
			}
		}
	}
	return &docSearchIndexEntry{
		rulesDir:          rulesDir,
		rulesDirMtimeNano: dirInfo.ModTime().UnixNano(),
		sigs:              sigs,
		files:             files,
		sections:          sections,
		queryCache:        make(map[docSearchQueryKey]string, 8),
	}, nil
}

func scoreIndexedDocSection(sec *indexedDocSection, lowerPhrase string, tokens []string) int {
	score := 0
	if lowerPhrase != "" {
		if strings.Contains(sec.lHead, lowerPhrase) {
			score += 20
		}
		if strings.Contains(sec.lPath, lowerPhrase) {
			score += 12
		}
		if strings.Contains(sec.lBody, lowerPhrase) {
			score += 10
		}
	}
	distinctHits := 0
	for _, tok := range tokens {
		hit := false
		if strings.Contains(sec.lHead, tok) {
			score += 5
			hit = true
		}
		if strings.Contains(sec.lPath, tok) {
			score += 4
			hit = true
		}
		if c := strings.Count(sec.lBody, tok); c > 0 {
			score += min(c, 4)
			hit = true
		}
		if hit {
			distinctHits++
		}
	}
	if distinctHits > 1 {
		score += distinctHits * 3
	}
	return score
}

func searchRuleDocs(root, query, scope, docFilter string, maxTokens, limit int) (string, error) {
	idxKey := docSearchIndexKey{root: filepath.Clean(root), scope: scope}
	qKey := docSearchQueryKey{
		query:     query,
		docFilter: docFilter,
		maxTokens: maxTokens,
		limit:     limit,
	}

	docSearchCacheMu.RLock()
	ent := docSearchCache[idxKey]
	cachedRes, hasQueryHit := "", false
	if ent != nil {
		cachedRes, hasQueryHit = ent.queryCache[qKey]
	}
	docSearchCacheMu.RUnlock()

	if ent != nil && docSearchEntryValid(ent) {
		if hasQueryHit {
			return cachedRes, nil
		}
	} else {
		rebuilt, err := buildDocSearchIndexEntry(idxKey.root, scope)
		if err != nil {
			return "", err
		}
		docSearchCacheMu.Lock()
		if len(docSearchCache) >= docSearchCacheMaxRoots {
			clear(docSearchCache)
		}
		docSearchCache[idxKey] = rebuilt
		docSearchCacheMu.Unlock()
		ent = rebuilt
	}

	var allowedSet map[string]struct{}
	docCount := len(ent.files)
	if docFilter != "" {
		normFilter := strings.ToLower(filepath.ToSlash(filepath.Clean(docFilter)))
		for _, f := range ent.files {
			lf := strings.ToLower(f)
			if lf == normFilter || strings.ToLower(filepath.Base(f)) == normFilter {
				if allowedSet == nil {
					allowedSet = make(map[string]struct{}, 2)
				}
				allowedSet[f] = struct{}{}
			}
		}
		if len(allowedSet) == 0 {
			return "", fmt.Errorf("no doc matching %q in scope %q", docFilter, scope)
		}
		docCount = len(allowedSet)
	}

	lowerPhrase := strings.ToLower(strings.TrimSpace(query))
	tokens := tokenizeDocQuery(query)

	var matches []scoredDocSection
	for i := range ent.sections {
		sec := &ent.sections[i]
		if allowedSet != nil {
			if _, ok := allowedSet[sec.Path]; !ok {
				continue
			}
		}
		if sc := scoreIndexedDocSection(sec, lowerPhrase, tokens); sc > 0 {
			matches = append(matches, scoredDocSection{docSection: sec.docSection, Score: sc})
		}
	}
	var outStr string
	if len(matches) == 0 {
		outStr = fmt.Sprintf("No matching sections found for %q (scope=%s, docs=%d).", query, scope, docCount)
	} else {
		slices.SortFunc(matches, func(a, b scoredDocSection) int {
			if c := cmp.Compare(b.Score, a.Score); c != 0 {
				return c
			}
			if c := cmp.Compare(a.Path, b.Path); c != 0 {
				return c
			}
			return cmp.Compare(a.StartLine, b.StartLine)
		})

		// Reserve small budget for summary header and optional omitted footer.
		const overheadReserveTokens = 48
		remaining := maxTokens - overheadReserveTokens
		if remaining < 60 {
			remaining = maxTokens
		}

		var blocks []string
		usedTokens := 0
		for i, m := range matches {
			if len(blocks) >= limit {
				break
			}
			header := fmt.Sprintf("## [%s:%d-%d] %s", m.Path, m.StartLine, m.EndLine, m.Heading)
			headerTokens := estimateDocTokens(header) + 2
			if remaining <= headerTokens+16 {
				break
			}
			bodyBudget := remaining - headerTokens
			snippet, truncated := truncateToTokenBudget(m.Body, bodyBudget)
			if snippet == "" {
				if i == 0 {
					continue
				}
				break
			}
			block := header + "\n" + snippet
			bt := estimateDocTokens(block)
			blocks = append(blocks, block)
			usedTokens += bt
			remaining -= bt
			if truncated && remaining < 80 {
				break
			}
		}

		omitted := len(matches) - len(blocks)
		var out strings.Builder
		fmt.Fprintf(&out, "doc_search: %q (scope=%s, matched=%d, returned=%d, ~%d/%d tok)\n\n", query, scope, len(matches), len(blocks), usedTokens, maxTokens)
		out.WriteString(strings.Join(blocks, "\n\n"))
		if omitted > 0 {
			fmt.Fprintf(&out, "\n\n[%d more matching section(s) omitted; narrow with doc=... or more specific query]", omitted)
		}
		outStr = out.String()
	}

	docSearchCacheMu.Lock()
	if cur := docSearchCache[idxKey]; cur == ent {
		if len(cur.queryCache) >= docSearchCacheMaxQueries {
			clear(cur.queryCache)
		}
		cur.queryCache[qKey] = outStr
	}
	docSearchCacheMu.Unlock()
	return outStr, nil
}
