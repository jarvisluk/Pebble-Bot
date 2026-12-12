package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	DefaultProjectContextMaxChars = 16000
	MaxProjectContextMaxChars     = 64000
	maxContextSingleFileBytes     = 64 * 1024
	maxContextHeadBytes           = 4096
	maxContextDirEntries          = 128
)

const (
	ContextKindAgentsMD   = "agents_md"
	ContextKindClaudeMD   = "claude_md"
	ContextKindGeminiMD   = "gemini_md"
	ContextKindCopilot    = "copilot"
	ContextKindRule       = "rule"
	ContextKindCursorRule = "cursor_rule"
)

const (
	ContextSourceLocal  = "local"
	ContextSourceNode   = "node"
	ContextSourceMirror = "mirror"
)

type ContextOptions struct {
	ProjectID   string
	NodeID      string
	WorkspaceID string
	MaxChars    int
}

type ContextInstruction struct {
	Path      string   `json:"path"`
	Kind      string   `json:"kind"`
	Content   string   `json:"content"`
	Truncated bool     `json:"truncated,omitempty"`
	Bytes     int      `json:"bytes,omitempty"`
	SHA256    string   `json:"sha256,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
}

type ContextEntry struct {
	Path        string   `json:"path"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Kind        string   `json:"kind"`
	Trigger     string   `json:"trigger,omitempty"`
	Globs       []string `json:"globs,omitempty"`
}

type ProjectContext struct {
	ProjectID     string               `json:"projectId,omitempty"`
	NodeID        string               `json:"nodeId,omitempty"`
	WorkspaceID   string               `json:"workspaceId,omitempty"`
	RootPath      string               `json:"rootPath,omitempty"`
	Source        string               `json:"source"`
	Ref           string               `json:"ref,omitempty"`
	CurrentBranch string               `json:"currentBranch,omitempty"`
	Dirty         bool                 `json:"dirty,omitempty"`
	Digest        string               `json:"digest"`
	Instructions  []ContextInstruction `json:"instructions,omitempty"`
	Skills        []ContextEntry       `json:"skills,omitempty"`
	Rules         []ContextEntry       `json:"rules,omitempty"`
	Agents        []ContextEntry       `json:"agents,omitempty"`
	Commands      []ContextEntry       `json:"commands,omitempty"`
	Docs          []ContextEntry       `json:"docs,omitempty"`
	Truncated     bool                 `json:"truncated,omitempty"`
}

func (c *ProjectContext) IsEmpty() bool {
	if c == nil {
		return true
	}
	return len(c.Instructions) == 0 &&
		len(c.Skills) == 0 &&
		len(c.Rules) == 0 &&
		len(c.Agents) == 0 &&
		len(c.Commands) == 0 &&
		len(c.Docs) == 0
}

type contextFileSource interface {
	readFile(ctx context.Context, rel string, maxBytes int) ([]byte, bool, bool)
	listFiles(ctx context.Context, relDir string, maxDepth int) []string
}

type fsContextSource struct {
	rootReal string
}

func newFSContextSource(dir string) (*fsContextSource, error) {
	cleaned := strings.TrimSpace(dir)
	if cleaned == "" {
		return nil, fmt.Errorf("project directory is required")
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a directory", cleaned)
	}
	return &fsContextSource{rootReal: evalCleanPath(cleaned)}, nil
}

func isSafeContextRelPath(rel string) (string, bool) {
	p := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "./")
	p = path.Clean(p)
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "" {
			return "", false
		}
	}
	return p, true
}

func isWithinCleanRoot(rootReal, targetReal string) bool {
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func (s *fsContextSource) readFile(_ context.Context, rel string, maxBytes int) ([]byte, bool, bool) {
	norm, ok := isSafeContextRelPath(rel)
	if !ok {
		return nil, false, false
	}
	full := filepath.Join(s.rootReal, filepath.FromSlash(norm))
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return nil, false, false
	}
	resolved = filepath.Clean(resolved)
	if !isWithinCleanRoot(s.rootReal, resolved) {
		return nil, false, false
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() {
		return nil, false, false
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, false, false
	}
	defer f.Close()
	if maxBytes <= 0 {
		maxBytes = maxContextSingleFileBytes
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, false, false
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	if isBinaryContextBytes(data) {
		return nil, false, false
	}
	return data, truncated, true
}

func (s *fsContextSource) listFiles(_ context.Context, relDir string, maxDepth int) []string {
	norm, ok := isSafeContextRelPath(relDir)
	if !ok {
		return nil
	}
	baseFull := filepath.Join(s.rootReal, filepath.FromSlash(norm))
	resolvedBase, err := filepath.EvalSymlinks(baseFull)
	if err != nil {
		return nil
	}
	resolvedBase = filepath.Clean(resolvedBase)
	if !isWithinCleanRoot(s.rootReal, resolvedBase) {
		return nil
	}
	info, err := os.Stat(resolvedBase)
	if err != nil || !info.IsDir() {
		return nil
	}

	var out []string
	var walk func(curAbs, curRel string, depth int)
	walk = func(curAbs, curRel string, depth int) {
		if depth > maxDepth || len(out) >= maxContextDirEntries {
			return
		}
		entries, err := os.ReadDir(curAbs)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if len(out) >= maxContextDirEntries {
				return
			}
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			childRel := curRel + "/" + name
			childAbs := filepath.Join(curAbs, name)
			resolved, rerr := filepath.EvalSymlinks(childAbs)
			if rerr != nil {
				continue
			}
			resolved = filepath.Clean(resolved)
			if !isWithinCleanRoot(s.rootReal, resolved) {
				continue
			}
			st, serr := os.Stat(resolved)
			if serr != nil {
				continue
			}
			if st.IsDir() {
				if depth < maxDepth {
					walk(resolved, childRel, depth+1)
				}
				continue
			}
			out = append(out, childRel)
		}
	}
	walk(resolvedBase, norm, 0)
	sort.Strings(out)
	return out
}

type mirrorContextSource struct {
	mirrorPath string
	ref        string
}

func (s *mirrorContextSource) readFile(ctx context.Context, rel string, maxBytes int) ([]byte, bool, bool) {
	norm, ok := isSafeContextRelPath(rel)
	if !ok {
		return nil, false, false
	}
	if maxBytes <= 0 {
		maxBytes = maxContextSingleFileBytes
	}
	raw, truncated, err := runGitRaw(ctx, s.mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, maxBytes, "cat-file", "-p", s.ref+":"+norm)
	if err != nil {
		return nil, false, false
	}
	if isBinaryContextBytes(raw) {
		return nil, false, false
	}
	return raw, truncated, true
}

func (s *mirrorContextSource) listFiles(ctx context.Context, relDir string, maxDepth int) []string {
	norm, ok := isSafeContextRelPath(relDir)
	if !ok {
		return nil
	}
	outStr, err := runGitReadOnly(ctx, s.mirrorPath, "ls-tree", "-r", "--name-only", s.ref, "--", norm)
	if err != nil || strings.TrimSpace(outStr) == "" {
		return nil
	}
	prefix := norm + "/"
	var out []string
	for _, line := range strings.Split(outStr, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || !strings.HasPrefix(p, prefix) {
			continue
		}
		tail := strings.TrimPrefix(p, prefix)
		depth := strings.Count(tail, "/")
		if depth > maxDepth {
			continue
		}
		skipHidden := false
		for _, seg := range strings.Split(tail, "/") {
			if strings.HasPrefix(seg, ".") {
				skipHidden = true
				break
			}
		}
		if skipHidden {
			continue
		}
		out = append(out, p)
		if len(out) >= maxContextDirEntries {
			break
		}
	}
	sort.Strings(out)
	return out
}

func isBinaryContextBytes(b []byte) bool {
	sample := b
	if len(sample) > 512 {
		sample = sample[:512]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

func effectiveContextMaxChars(raw int) int {
	if raw <= 0 {
		return DefaultProjectContextMaxChars
	}
	if raw > MaxProjectContextMaxChars {
		return MaxProjectContextMaxChars
	}
	return raw
}

func CollectProjectContext(ctx context.Context, dir string, opts ContextOptions) (*ProjectContext, error) {
	src, err := newFSContextSource(dir)
	if err != nil {
		return nil, err
	}
	res := collectProjectContextFromSource(ctx, src, opts)
	res.RootPath = src.rootReal
	res.Source = ContextSourceLocal
	if probe, perr := ProbeRepo(ctx, src.rootReal); perr == nil && probe != nil && probe.IsGit {
		res.CurrentBranch = probe.CurrentBranch
		res.Dirty = probe.Dirty
	}
	return res, nil
}

func (m *MirrorManager) CollectProjectContextFromMirror(ctx context.Context, projectID, ref string, opts ContextOptions) (*ProjectContext, error) {
	if err := ValidateProjectID(projectID); err != nil {
		return nil, err
	}
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	if !m.MirrorExists(projectID) {
		return nil, newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
	}
	resolvedRef := strings.TrimSpace(ref)
	if resolvedRef != "" {
		if err := ValidateRefName(resolvedRef); err != nil {
			return nil, err
		}
		if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", resolvedRef+"^{commit}"); err != nil {
			return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("ref %q not found in mirror", resolvedRef), err)
		}
	} else {
		var rErr error
		resolvedRef, rErr = m.resolveDefaultContextRef(ctx, mirrorPath, opts.NodeID)
		if rErr != nil {
			return nil, rErr
		}
	}

	src := &mirrorContextSource{mirrorPath: mirrorPath, ref: resolvedRef}
	if opts.ProjectID == "" {
		opts.ProjectID = projectID
	}
	res := collectProjectContextFromSource(ctx, src, opts)
	res.Source = ContextSourceMirror
	res.Ref = resolvedRef
	if idx := strings.LastIndex(resolvedRef, "/heads/"); idx >= 0 {
		res.CurrentBranch = resolvedRef[idx+len("/heads/"):]
	}
	return res, nil
}

func (m *MirrorManager) resolveDefaultContextRef(ctx context.Context, mirrorPath, preferredNodeID string) (string, error) {
	preferredNodeID = strings.TrimSpace(preferredNodeID)
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--sort=-committerdate", "--format=%(refname)", "refs/")
	if err != nil {
		return "", err
	}
	var (
		nodePreferredMain string
		nodePreferredAny  string
		anyNodeMain       string
		anyNodeRef        string
		upstreamMain      string
		upstreamAny       string
		headAny           string
	)
	for _, rawLine := range strings.Split(out, "\n") {
		ref := strings.TrimSpace(rawLine)
		if ref == "" || strings.Contains(ref, "/tags/") {
			continue
		}
		isMain := strings.HasSuffix(ref, "/heads/main") || strings.HasSuffix(ref, "/heads/master")
		if preferredNodeID != "" && strings.Contains(ref, "/"+preferredNodeID+"/heads/") {
			if isMain && nodePreferredMain == "" {
				nodePreferredMain = ref
			}
			if nodePreferredAny == "" {
				nodePreferredAny = ref
			}
		}
		if strings.HasPrefix(ref, UpstreamRefsPrefix+"/heads/") {
			if isMain && upstreamMain == "" {
				upstreamMain = ref
			}
			if upstreamAny == "" {
				upstreamAny = ref
			}
		} else if strings.Contains(ref, "/heads/") {
			if isMain && anyNodeMain == "" {
				anyNodeMain = ref
			}
			if anyNodeRef == "" {
				anyNodeRef = ref
			}
		} else if headAny == "" {
			headAny = ref
		}
	}
	for _, cand := range []string{
		nodePreferredMain,
		nodePreferredAny,
		anyNodeMain,
		anyNodeRef,
		upstreamMain,
		upstreamAny,
		headAny,
	} {
		if cand != "" {
			return cand, nil
		}
	}
	return "", newError(ErrCodeInvalidRef, "mirror has no commits or refs available", nil)
}

type parsedFrontmatter struct {
	name        string
	description string
	trigger     string
	alwaysApply *bool
	globs       []string
	body        string
}

func parseContextFrontmatter(content string) parsedFrontmatter {
	s := strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(s, "---") {
		return parsedFrontmatter{body: strings.TrimSpace(s)}
	}
	rest := s[3:]
	switch {
	case strings.HasPrefix(rest, "\r\n"):
		rest = rest[2:]
	case strings.HasPrefix(rest, "\n"):
		rest = rest[1:]
	default:
		return parsedFrontmatter{body: strings.TrimSpace(s)}
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return parsedFrontmatter{body: strings.TrimSpace(s)}
	}
	block := rest[:end]
	after := rest[end+4:]
	after = strings.TrimPrefix(after, "\r")
	after = strings.TrimPrefix(after, "\n")

	fm := parsedFrontmatter{body: strings.TrimSpace(after)}
	inListKey := ""
	for _, rawLine := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && (inListKey == "globs" || inListKey == "paths") {
			val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`)
			if val != "" {
				fm.globs = append(fm.globs, val)
			}
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			inListKey = ""
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		inListKey = ""
		switch key {
		case "name":
			fm.name = strings.Trim(val, `"'`)
		case "description":
			fm.description = strings.Trim(val, `"'`)
		case "trigger":
			fm.trigger = strings.ToLower(strings.Trim(val, `"'`))
		case "alwaysapply", "always_apply":
			low := strings.ToLower(strings.Trim(val, `"'`))
			if low == "true" || low == "yes" || low == "1" {
				t := true
				fm.alwaysApply = &t
			} else if low == "false" || low == "no" || low == "0" {
				f := false
				fm.alwaysApply = &f
			}
		case "globs", "paths":
			if val == "" {
				inListKey = key
				continue
			}
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(val, "["), "]"))
			for _, part := range strings.Split(inner, ",") {
				item := strings.Trim(strings.TrimSpace(part), `"'`)
				if item != "" {
					fm.globs = append(fm.globs, item)
				}
			}
		}
	}
	return fm
}

func parseTOMLBasicMeta(content string) (name, desc string) {
	s := strings.TrimPrefix(content, "\ufeff")
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if i := strings.Index(val, "#"); i >= 0 && !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
			val = strings.TrimSpace(val[:i])
		}
		val = strings.Trim(val, `"'`)
		switch key {
		case "name":
			name = val
		case "description":
			desc = val
		}
	}
	return name, desc
}

func extractFirstHeading(content string) string {
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") {
			h := strings.TrimSpace(strings.TrimLeft(t, "#"))
			if h != "" {
				return truncateContextRunes(h, 120)
			}
		}
	}
	return ""
}

func parseAtImports(content string) (imports []string, remaining string) {
	var kept []string
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "@") && !strings.ContainsAny(trimmed, " \t") && len(trimmed) > 1 {
			target := strings.TrimPrefix(trimmed[1:], "./")
			target = path.Clean(strings.ReplaceAll(target, "\\", "/"))
			if target != "" && !strings.HasPrefix(target, "../") && !strings.HasPrefix(target, "/") {
				if !seen[target] {
					seen[target] = true
					imports = append(imports, target)
				}
				continue
			}
		}
		kept = append(kept, rawLine)
	}
	return imports, strings.TrimSpace(strings.Join(kept, "\n"))
}

func sha256ShortHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func truncateContextRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " \t\n\r") + "…"
}

func isPebbleManagedRepoFile(rel string) bool {
	lower := strings.ToLower(path.Clean(strings.ReplaceAll(rel, "\\", "/")))
	switch lower {
	case ".agents/rules/pebble.md", ".agents/rules/bot-hub.md":
		return true
	}
	for _, marker := range []string{
		".agents/skills/pebble-setup/",
		".agents/skills/pebble-ripple/",
		".claude/skills/pebble-setup/",
		".claude/skills/pebble-ripple/",
	} {
		if strings.HasPrefix(lower, marker) {
			return true
		}
	}
	return false
}

func collectProjectContextFromSource(ctx context.Context, src contextFileSource, opts ContextOptions) *ProjectContext {
	maxChars := effectiveContextMaxChars(opts.MaxChars)
	res := &ProjectContext{
		ProjectID:   strings.TrimSpace(opts.ProjectID),
		NodeID:      strings.TrimSpace(opts.NodeID),
		WorkspaceID: strings.TrimSpace(opts.WorkspaceID),
	}

	remainingBudget := maxChars
	instrIdxByPath := make(map[string]int)
	instrIdxByHash := make(map[string]int)

	addInstruction := func(relPath, kind, body string, rawBytes int, fileTruncated bool) int {
		trimmed := strings.TrimSpace(body)
		if trimmed == "" {
			return -1
		}
		hash := sha256ShortHex(trimmed)
		if existingIdx, dup := instrIdxByHash[hash]; dup {
			if res.Instructions[existingIdx].Path != relPath && !containsString(res.Instructions[existingIdx].Aliases, relPath) {
				res.Instructions[existingIdx].Aliases = append(res.Instructions[existingIdx].Aliases, relPath)
			}
			return existingIdx
		}
		if remainingBudget <= 0 {
			res.Truncated = true
			return -1
		}
		trunc := fileTruncated
		kept := trimmed
		rc := utf8.RuneCountInString(kept)
		if rc > remainingBudget {
			kept = truncateContextRunes(kept, remainingBudget)
			trunc = true
			res.Truncated = true
			remainingBudget = 0
		} else {
			remainingBudget -= rc
		}
		idx := len(res.Instructions)
		res.Instructions = append(res.Instructions, ContextInstruction{
			Path:      relPath,
			Kind:      kind,
			Content:   kept,
			Truncated: trunc,
			Bytes:     rawBytes,
			SHA256:    hash,
		})
		instrIdxByPath[relPath] = idx
		instrIdxByHash[hash] = idx
		return idx
	}

	// 1. Root instruction files (deterministic order).
	rootSpecs := []struct {
		rel  string
		kind string
	}{
		{"AGENTS.md", ContextKindAgentsMD},
		{"CLAUDE.md", ContextKindClaudeMD},
		{"GEMINI.md", ContextKindGeminiMD},
		{".github/copilot-instructions.md", ContextKindCopilot},
	}
	for _, sp := range rootSpecs {
		raw, fileTrunc, ok := src.readFile(ctx, sp.rel, maxContextSingleFileBytes)
		if !ok {
			continue
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			continue
		}
		imports, stripped := parseAtImports(text)
		matchedImported := false
		for _, imp := range imports {
			if idx, exists := instrIdxByPath[imp]; exists {
				matchedImported = true
				if !containsString(res.Instructions[idx].Aliases, sp.rel) {
					res.Instructions[idx].Aliases = append(res.Instructions[idx].Aliases, sp.rel)
				}
			}
		}
		if matchedImported {
			// Skip pure alias files (e.g. CLAUDE.md containing only @AGENTS.md).
			if stripped == "" {
				continue
			}
			text = stripped
		}
		addInstruction(sp.rel, sp.kind, text, len(raw), fileTrunc)
	}

	// 2. Rules directories (.agents/rules, .claude/rules, .cursor/rules).
	ruleDirs := []struct {
		dir      string
		kind     string
		cursorFM bool
	}{
		{".agents/rules", ContextKindRule, false},
		{".claude/rules", ContextKindRule, false},
		{".cursor/rules", ContextKindCursorRule, true},
	}
	for _, rd := range ruleDirs {
		for _, rel := range src.listFiles(ctx, rd.dir, 2) {
			if isPebbleManagedRepoFile(rel) {
				continue
			}
			ext := strings.ToLower(path.Ext(rel))
			if ext != ".md" && ext != ".mdc" {
				continue
			}
			raw, fileTrunc, ok := src.readFile(ctx, rel, maxContextSingleFileBytes)
			if !ok {
				continue
			}
			fm := parseContextFrontmatter(string(raw))
			alwaysOn := false
			if rd.cursorFM {
				alwaysOn = fm.alwaysApply != nil && *fm.alwaysApply
			} else if rd.dir == ".agents/rules" {
				alwaysOn = fm.trigger == "always_on" || (fm.trigger == "" && len(fm.globs) == 0)
			} else {
				// .claude/rules: always on unless scoped by paths/globs.
				alwaysOn = len(fm.globs) == 0 && (fm.trigger == "" || fm.trigger == "always_on")
			}
			if alwaysOn {
				body := fm.body
				if body == "" {
					body = strings.TrimSpace(string(raw))
				}
				addInstruction(rel, rd.kind, body, len(raw), fileTrunc)
			} else {
				name := fm.name
				if name == "" {
					name = strings.TrimSuffix(path.Base(rel), path.Ext(rel))
				}
				desc := fm.description
				if desc == "" {
					desc = extractFirstHeading(fm.body)
				}
				trigger := fm.trigger
				if trigger == "" && len(fm.globs) > 0 {
					trigger = "glob"
				}
				res.Rules = append(res.Rules, ContextEntry{
					Path:        rel,
					Name:        name,
					Description: truncateContextRunes(desc, 200),
					Kind:        "rule",
					Trigger:     trigger,
					Globs:       fm.globs,
				})
			}
		}
	}

	// 3. Skills index (frontmatter only — progressive disclosure).
	seenSkills := make(map[string]bool)
	for _, skillRoot := range []string{".agents/skills", ".claude/skills", ".codex/skills", ".pi/skills"} {
		for _, rel := range src.listFiles(ctx, skillRoot, 2) {
			if isPebbleManagedRepoFile(rel) || !strings.EqualFold(path.Base(rel), "SKILL.md") {
				continue
			}
			raw, _, ok := src.readFile(ctx, rel, maxContextHeadBytes)
			if !ok {
				continue
			}
			fm := parseContextFrontmatter(string(raw))
			name := fm.name
			if name == "" {
				name = path.Base(path.Dir(rel))
			}
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" || seenSkills[key] {
				continue
			}
			seenSkills[key] = true
			desc := fm.description
			if desc == "" {
				desc = extractFirstHeading(fm.body)
			}
			res.Skills = append(res.Skills, ContextEntry{
				Path:        rel,
				Name:        name,
				Description: truncateContextRunes(desc, 200),
				Kind:        "skill",
			})
		}
	}

	// 4. Custom subagents index.
	seenAgents := make(map[string]bool)
	for _, agentRoot := range []string{".agents/agents", ".claude/agents", ".codex/agents", ".pi/agents"} {
		for _, rel := range src.listFiles(ctx, agentRoot, 1) {
			ext := strings.ToLower(path.Ext(rel))
			if ext != ".md" && ext != ".toml" {
				continue
			}
			raw, _, ok := src.readFile(ctx, rel, maxContextHeadBytes)
			if !ok {
				continue
			}
			var name, desc string
			if ext == ".md" {
				fm := parseContextFrontmatter(string(raw))
				name, desc = fm.name, fm.description
				if desc == "" {
					desc = extractFirstHeading(fm.body)
				}
			} else {
				name, desc = parseTOMLBasicMeta(string(raw))
			}
			if name == "" {
				name = strings.TrimSuffix(path.Base(rel), path.Ext(rel))
			}
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" || seenAgents[key] {
				continue
			}
			seenAgents[key] = true
			res.Agents = append(res.Agents, ContextEntry{
				Path:        rel,
				Name:        name,
				Description: truncateContextRunes(desc, 200),
				Kind:        "agent",
			})
		}
	}

	// 5. Project commands / workflows index.
	seenCmds := make(map[string]bool)
	for _, cmdRoot := range []string{".claude/commands", ".agents/workflows", ".codex/prompts", ".pi/prompts"} {
		for _, rel := range src.listFiles(ctx, cmdRoot, 1) {
			if !strings.EqualFold(path.Ext(rel), ".md") {
				continue
			}
			raw, _, ok := src.readFile(ctx, rel, maxContextHeadBytes)
			if !ok {
				continue
			}
			fm := parseContextFrontmatter(string(raw))
			name := fm.name
			if name == "" {
				name = strings.TrimSuffix(path.Base(rel), path.Ext(rel))
			}
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" || seenCmds[key] {
				continue
			}
			seenCmds[key] = true
			desc := fm.description
			if desc == "" {
				desc = extractFirstHeading(fm.body)
			}
			res.Commands = append(res.Commands, ContextEntry{
				Path:        rel,
				Name:        name,
				Description: truncateContextRunes(desc, 200),
				Kind:        "command",
			})
		}
	}

	// 6. Key reference docs pointers (headers/paths only — never full bodies).
	for _, docPath := range []string{"README.md", "DESIGN.md", "ARCHITECTURE.md", "CONTRIBUTING.md"} {
		if raw, _, ok := src.readFile(ctx, docPath, maxContextHeadBytes); ok {
			res.Docs = append(res.Docs, ContextEntry{
				Path:        docPath,
				Name:        docPath,
				Description: extractFirstHeading(string(raw)),
				Kind:        "doc",
			})
		}
	}
	for _, rel := range src.listFiles(ctx, "docs/rules", 1) {
		if !strings.EqualFold(path.Ext(rel), ".md") {
			continue
		}
		if raw, _, ok := src.readFile(ctx, rel, maxContextHeadBytes); ok {
			res.Docs = append(res.Docs, ContextEntry{
				Path:        rel,
				Name:        path.Base(rel),
				Description: extractFirstHeading(string(raw)),
				Kind:        "doc",
			})
		}
	}

	res.Digest = computeProjectContextDigest(res)
	return res
}

func computeProjectContextDigest(c *ProjectContext) string {
	h := sha256.New()
	write := func(s string) {
		_, _ = io.WriteString(h, s)
		_, _ = h.Write([]byte{0})
	}
	for _, inst := range c.Instructions {
		write("I:" + inst.Path + ":" + inst.Kind + ":" + inst.SHA256 + ":" + strings.Join(inst.Aliases, ","))
	}
	for _, e := range c.Skills {
		write("S:" + e.Path + ":" + e.Name + ":" + e.Description)
	}
	for _, e := range c.Rules {
		write("R:" + e.Path + ":" + e.Name + ":" + e.Trigger + ":" + strings.Join(e.Globs, ","))
	}
	for _, e := range c.Agents {
		write("A:" + e.Path + ":" + e.Name + ":" + e.Description)
	}
	for _, e := range c.Commands {
		write("C:" + e.Path + ":" + e.Name + ":" + e.Description)
	}
	for _, e := range c.Docs {
		write("D:" + e.Path + ":" + e.Description)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func hasPathPrefix(rel string, prefixes ...string) bool {
	p := strings.ToLower(path.Clean(strings.ReplaceAll(rel, "\\", "/")))
	for _, pref := range prefixes {
		if strings.HasPrefix(p, strings.ToLower(pref)) {
			return true
		}
	}
	return false
}

// isInstructionNativelyLoaded reports whether harnessKind automatically loads
// inst when launched with cwd == projectRoot (without Pebble mutating the repo).
func isInstructionNativelyLoaded(harnessKind string, inst ContextInstruction, all []ContextInstruction) bool {
	hk := strings.ToLower(strings.TrimSpace(harnessKind))
	switch hk {
	case "claude":
		if inst.Kind == ContextKindClaudeMD {
			return true
		}
		if inst.Kind == ContextKindAgentsMD && containsString(inst.Aliases, "CLAUDE.md") {
			return true
		}
		return hasPathPrefix(inst.Path, ".claude/rules/")
	case "codex":
		return inst.Kind == ContextKindAgentsMD
	case "agy":
		return inst.Kind == ContextKindAgentsMD || hasPathPrefix(inst.Path, ".agents/rules/")
	case "opencode":
		if inst.Kind == ContextKindAgentsMD {
			return true
		}
		// OpenCode falls back to CLAUDE.md when AGENTS.md is absent.
		if inst.Kind == ContextKindClaudeMD {
			for _, other := range all {
				if other.Kind == ContextKindAgentsMD {
					return false
				}
			}
			return true
		}
		return false
	case "pi":
		if inst.Kind == ContextKindAgentsMD {
			return true
		}
		if inst.Kind == ContextKindClaudeMD {
			for _, other := range all {
				if other.Kind == ContextKindAgentsMD {
					return false
				}
			}
			return true
		}
		return false
	default:
		return false
	}
}

func isEntryNativelyLoaded(harnessKind string, entry ContextEntry) bool {
	hk := strings.ToLower(strings.TrimSpace(harnessKind))
	switch hk {
	case "claude":
		return hasPathPrefix(entry.Path, ".claude/")
	case "codex":
		return hasPathPrefix(entry.Path, ".codex/", ".agents/skills/")
	case "agy":
		return hasPathPrefix(entry.Path, ".agents/")
	case "opencode":
		return hasPathPrefix(entry.Path, ".agents/skills/", ".opencode/")
	case "pi":
		return hasPathPrefix(entry.Path, ".pi/", ".agents/skills/")
	default:
		return false
	}
}

// FormatForCoordinator renders full project instructions and progressive-disclosure
// indexes for a Coordinator / Main Bot session whose cwd is NOT the target project.
func (c *ProjectContext) FormatForCoordinator() string {
	if c == nil || c.IsEmpty() {
		return ""
	}
	return c.formatMarkdown(c.Instructions, c.Skills, c.Rules, c.Agents, c.Commands, c.Docs, "[Project Context]")
}

// FormatSupplementalForHarness renders ONLY project instructions and indexes that
// harnessKind does NOT natively auto-load when launched with cwd == projectRoot.
// Returns "" when the harness already loads everything natively.
func (c *ProjectContext) FormatSupplementalForHarness(harnessKind string) string {
	if c == nil || c.IsEmpty() {
		return ""
	}
	var (
		insts  []ContextInstruction
		skills []ContextEntry
		rules  []ContextEntry
		agents []ContextEntry
	)
	for _, inst := range c.Instructions {
		if !isInstructionNativelyLoaded(harnessKind, inst, c.Instructions) {
			insts = append(insts, inst)
		}
	}
	for _, s := range c.Skills {
		if !isEntryNativelyLoaded(harnessKind, s) {
			skills = append(skills, s)
		}
	}
	for _, r := range c.Rules {
		if !isEntryNativelyLoaded(harnessKind, r) {
			rules = append(rules, r)
		}
	}
	for _, a := range c.Agents {
		if !isEntryNativelyLoaded(harnessKind, a) {
			agents = append(agents, a)
		}
	}
	if len(insts) == 0 && len(skills) == 0 && len(rules) == 0 && len(agents) == 0 {
		return ""
	}
	return c.formatMarkdown(insts, skills, rules, agents, nil, nil, "[Supplemental Project Context]")
}

func (c *ProjectContext) formatMarkdown(
	insts []ContextInstruction,
	skills []ContextEntry,
	rules []ContextEntry,
	agents []ContextEntry,
	commands []ContextEntry,
	docs []ContextEntry,
	title string,
) string {
	var b strings.Builder
	b.WriteString(title)
	b.WriteByte('\n')

	var meta []string
	if c.ProjectID != "" {
		meta = append(meta, "project="+c.ProjectID)
	}
	if c.NodeID != "" {
		meta = append(meta, "node="+c.NodeID)
	}
	if c.RootPath != "" {
		meta = append(meta, "path="+c.RootPath)
	}
	if c.CurrentBranch != "" {
		br := c.CurrentBranch
		if c.Dirty {
			br += " (dirty)"
		}
		meta = append(meta, "branch="+br)
	}
	if c.Source != "" {
		src := c.Source
		if c.Ref != "" {
			src += ":" + c.Ref
		}
		meta = append(meta, "source="+src)
	}
	if len(meta) > 0 {
		b.WriteString(strings.Join(meta, " | "))
		b.WriteByte('\n')
	}

	for _, inst := range insts {
		b.WriteString("\n### ")
		b.WriteString(inst.Path)
		if len(inst.Aliases) > 0 {
			b.WriteString(" (aliases: ")
			b.WriteString(strings.Join(inst.Aliases, ", "))
			b.WriteByte(')')
		}
		if inst.Truncated {
			b.WriteString(" [truncated]")
		}
		b.WriteString("\n")
		b.WriteString(inst.Content)
		b.WriteByte('\n')
	}

	writeEntries := func(heading string, entries []ContextEntry) {
		if len(entries) == 0 {
			return
		}
		b.WriteString("\n### ")
		b.WriteString(heading)
		b.WriteByte('\n')
		for _, e := range entries {
			b.WriteString("- `")
			b.WriteString(e.Path)
			b.WriteByte('`')
			if e.Name != "" && !strings.EqualFold(e.Name, e.Path) && !strings.EqualFold(e.Name, path.Base(e.Path)) {
				b.WriteString(" (")
				b.WriteString(e.Name)
				b.WriteByte(')')
			}
			if len(e.Globs) > 0 {
				b.WriteString(" [globs: ")
				b.WriteString(strings.Join(e.Globs, ", "))
				b.WriteByte(']')
			} else if e.Trigger != "" && e.Trigger != "always_on" {
				b.WriteString(" [")
				b.WriteString(e.Trigger)
				b.WriteByte(']')
			}
			if e.Description != "" {
				b.WriteString(": ")
				b.WriteString(e.Description)
			}
			b.WriteByte('\n')
		}
	}

	writeEntries("Project Skills (read SKILL.md on demand)", skills)
	writeEntries("Conditional Project Rules (read when matching files/tasks)", rules)
	writeEntries("Project Subagents", agents)
	writeEntries("Project Commands / Workflows", commands)
	writeEntries("Project Reference Docs (read on demand)", docs)

	return strings.TrimSpace(b.String())
}
