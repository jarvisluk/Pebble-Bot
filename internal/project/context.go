package project

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const DefaultProjectContextMaxChars, MaxProjectContextMaxChars, maxContextSingleFileBytes, maxContextHeadBytes, maxContextDirEntries = 16000, 64000, 64 * 1024, 4096, 128
const maxInlineRulesTotalRunes = 1200
const localContextCacheTTL = 5 * time.Second
const maxLocalContextCacheSize = 64
const ContextKindAgentsMD, ContextKindClaudeMD, ContextKindGeminiMD, ContextKindCopilot, ContextKindRule, ContextKindCursorRule = "agents_md", "claude_md", "gemini_md", "copilot", "rule", "cursor_rule"
const ContextSourceLocal, ContextSourceNode, ContextSourceMirror = "local", "node", "mirror"

type ContextOptions struct {
	ProjectID, NodeID, WorkspaceID string
	MaxChars                       int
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
	SHA256      string   `json:"sha256,omitempty"`
	Inline      bool     `json:"inline,omitempty"`
	inlineBody  string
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
	SyncRelation  string               `json:"syncRelation,omitempty"`
	DivergedPeers []string             `json:"divergedPeers,omitempty"`
	WIPPeers      []string             `json:"wipPeers,omitempty"`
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
	return len(c.Instructions) == 0 && len(c.Skills) == 0 && len(c.Rules) == 0 && len(c.Agents) == 0 && len(c.Commands) == 0 && len(c.Docs) == 0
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
	p := strings.TrimSpace(rel)
	if p == "" {
		return "", false
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	p = strings.TrimPrefix(p, "./")
	if p == "" || p[0] == '/' {
		return "", false
	}
	needsClean := p[len(p)-1] == '/'
	for start := 0; start < len(p); {
		end := strings.IndexByte(p[start:], '/')
		var seg string
		if end < 0 {
			seg = p[start:]
			start = len(p)
		} else {
			seg = p[start : start+end]
			start += end + 1
		}
		if seg == ".." {
			return "", false
		}
		if seg == "" || seg == "." {
			needsClean = true
		}
	}
	if !needsClean {
		return p, true
	}
	if p = path.Clean(p); p == "" || p == "." || p == ".." || p[0] == '/' || strings.HasPrefix(p, "../") {
		return "", false
	}
	for start := 0; start < len(p); {
		end := strings.IndexByte(p[start:], '/')
		var seg string
		if end < 0 {
			seg = p[start:]
			start = len(p)
		} else {
			seg = p[start : start+end]
			start += end + 1
		}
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
	resolved := full
	if strings.IndexByte(norm, '/') < 0 {
		// s.rootReal is already symlink-free; a single Lstat verifies a top-level entry is not a symlink.
		linfo, lerr := os.Lstat(full)
		if lerr != nil {
			return nil, false, false
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			r, err := filepath.EvalSymlinks(full)
			if err != nil {
				return nil, false, false
			}
			if resolved = filepath.Clean(r); !isWithinCleanRoot(s.rootReal, resolved) {
				return nil, false, false
			}
			info, err := os.Stat(resolved)
			if err != nil || info.IsDir() {
				return nil, false, false
			}
		} else if linfo.IsDir() {
			return nil, false, false
		}
	} else {
		r, err := filepath.EvalSymlinks(full)
		if err != nil {
			return nil, false, false
		}
		if resolved = filepath.Clean(r); !isWithinCleanRoot(s.rootReal, resolved) {
			return nil, false, false
		}
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			return nil, false, false
		}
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
	if resolvedBase = filepath.Clean(resolvedBase); !isWithinCleanRoot(s.rootReal, resolvedBase) {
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
			childRel, childAbs := curRel+"/"+name, filepath.Join(curAbs, name)
			// curAbs is already symlink-free and inside s.rootReal; non-symlink entries
			// (regular files and subdirectories) need neither EvalSymlinks nor Stat.
			if typ := ent.Type(); typ != 0 && typ&os.ModeSymlink == 0 {
				if ent.IsDir() {
					if depth < maxDepth {
						walk(childAbs, childRel, depth+1)
					}
					continue
				}
				if typ.IsRegular() {
					out = append(out, childRel)
					continue
				}
			}
			resolved, rerr := filepath.EvalSymlinks(childAbs)
			if rerr != nil {
				continue
			}
			if resolved = filepath.Clean(resolved); !isWithinCleanRoot(s.rootReal, resolved) {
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
	mirrorPath, ref string

	treeLoaded bool
	files      map[string]string
	paths      []string

	batchCmd    *exec.Cmd
	batchIn     io.WriteCloser
	batchOut    *bufio.Reader
	batchFailed bool
}

func (s *mirrorContextSource) close() {
	if s.batchIn != nil {
		_ = s.batchIn.Close()
		s.batchIn = nil
	}
	if s.batchCmd != nil {
		_ = s.batchCmd.Wait()
		s.batchCmd = nil
	}
	s.batchOut = nil
}

func (s *mirrorContextSource) ensureTree(ctx context.Context) {
	if s.treeLoaded {
		return
	}
	s.treeLoaded = true
	raw, _, err := runGitRaw(ctx, s.mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, 8*1024*1024, "ls-tree", "-r", "-z", s.ref)
	if err != nil || len(raw) == 0 {
		return
	}
	s.files = make(map[string]string, 64)
	for len(raw) > 0 {
		var entry []byte
		if nul := bytes.IndexByte(raw, 0); nul >= 0 {
			entry = raw[:nul]
			raw = raw[nul+1:]
		} else {
			entry = raw
			raw = nil
		}
		if len(entry) == 0 {
			continue
		}
		tab := bytes.IndexByte(entry, '\t')
		if tab <= 0 || tab+1 >= len(entry) {
			continue
		}
		meta := string(entry[:tab])
		p := string(entry[tab+1:])
		// meta format: "<mode> <type> <oid>"
		fields := strings.Fields(meta)
		if len(fields) < 3 || fields[1] != "blob" {
			continue
		}
		s.files[p] = fields[2]
		s.paths = append(s.paths, p)
	}
	sort.Strings(s.paths)
}

func (s *mirrorContextSource) readBlobBatch(ctx context.Context, oid string, maxBytes int) ([]byte, bool, bool) {
	if s.batchFailed {
		return nil, false, false
	}
	if s.batchCmd == nil {
		if ctx == nil {
			ctx = context.Background()
		}
		cmd := exec.CommandContext(ctx, "git", buildSafeGitArgs(s.mirrorPath, "cat-file", "--batch")...)
		cmd.Env = mergeGitEnv([]string{"GIT_OPTIONAL_LOCKS=0"})
		stdin, err := cmd.StdinPipe()
		if err != nil {
			s.batchFailed = true
			return nil, false, false
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			s.batchFailed = true
			return nil, false, false
		}
		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			s.batchFailed = true
			return nil, false, false
		}
		s.batchCmd = cmd
		s.batchIn = stdin
		s.batchOut = bufio.NewReaderSize(stdout, 32*1024)
	}
	if _, err := io.WriteString(s.batchIn, oid+"\n"); err != nil {
		s.close()
		s.batchFailed = true
		return nil, false, false
	}
	hdrLine, err := s.batchOut.ReadString('\n')
	if err != nil {
		s.close()
		s.batchFailed = true
		return nil, false, false
	}
	hdr := strings.TrimRight(hdrLine, "\r\n")
	parts := strings.Fields(hdr)
	if len(parts) < 3 || parts[1] == "missing" {
		return nil, false, false
	}
	size, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || size < 0 {
		s.close()
		s.batchFailed = true
		return nil, false, false
	}
	toRead := size
	truncated := false
	if maxBytes > 0 && toRead > int64(maxBytes) {
		toRead = int64(maxBytes)
		truncated = true
	}
	buf := make([]byte, toRead)
	if _, err := io.ReadFull(s.batchOut, buf); err != nil {
		s.close()
		s.batchFailed = true
		return nil, false, false
	}
	// Drain any remaining bytes beyond maxBytes plus the trailing newline.
	drain := (size - toRead) + 1
	if drain > 0 {
		if _, err := io.CopyN(io.Discard, s.batchOut, drain); err != nil {
			s.close()
			s.batchFailed = true
			return nil, false, false
		}
	}
	if isBinaryContextBytes(buf) {
		return nil, false, false
	}
	return buf, truncated, true
}

func (s *mirrorContextSource) readFile(ctx context.Context, rel string, maxBytes int) ([]byte, bool, bool) {
	norm, ok := isSafeContextRelPath(rel)
	if !ok {
		return nil, false, false
	}
	if maxBytes <= 0 {
		maxBytes = maxContextSingleFileBytes
	}
	s.ensureTree(ctx)
	if len(s.files) > 0 {
		oid, exists := s.files[norm]
		if !exists {
			return nil, false, false
		}
		if raw, truncated, ok := s.readBlobBatch(ctx, oid, maxBytes); ok {
			return raw, truncated, true
		}
		if s.batchFailed {
			raw, truncated, err := runGitRaw(ctx, s.mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, maxBytes, "cat-file", "-p", oid)
			if err != nil || isBinaryContextBytes(raw) {
				return nil, false, false
			}
			return raw, truncated, true
		}
		return nil, false, false
	}
	raw, truncated, err := runGitRaw(ctx, s.mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, maxBytes, "cat-file", "-p", s.ref+":"+norm)
	if err != nil || isBinaryContextBytes(raw) {
		return nil, false, false
	}
	return raw, truncated, true
}
func (s *mirrorContextSource) listFiles(ctx context.Context, relDir string, maxDepth int) []string {
	norm, ok := isSafeContextRelPath(relDir)
	if !ok {
		return nil
	}
	s.ensureTree(ctx)
	prefix := norm + "/"
	var out []string
	// Binary search the sorted paths slice for the prefix range.
	start := sort.SearchStrings(s.paths, prefix)
	for i := start; i < len(s.paths); i++ {
		p := s.paths[i]
		if !strings.HasPrefix(p, prefix) {
			break
		}
		tail := strings.TrimPrefix(p, prefix)
		if depth := strings.Count(tail, "/"); depth > maxDepth {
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
		if out = append(out, p); len(out) >= maxContextDirEntries {
			break
		}
	}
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
	return zzPick(raw > MaxProjectContextMaxChars, MaxProjectContextMaxChars, raw)
}
type localContextCacheKey struct {
	rootReal    string
	projectID   string
	nodeID      string
	workspaceID string
	maxChars    int
}

type localContextCacheEntry struct {
	headMtime  time.Time
	indexMtime time.Time
	filesFP    string
	expiresAt  time.Time
	ctx        *ProjectContext
}

var (
	localCtxCacheMu sync.RWMutex
	localCtxCache   = make(map[localContextCacheKey]localContextCacheEntry)
)

func statLocalContextFilesFingerprint(rootReal string, pctx *ProjectContext) string {
	var b strings.Builder
	seen := make(map[string]struct{}, 16)
	add := func(rel string) {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			return
		}
		if _, dup := seen[rel]; dup {
			return
		}
		seen[rel] = struct{}{}
		b.WriteString(rel)
		b.WriteByte('=')
		if fi, err := os.Stat(filepath.Join(rootReal, filepath.FromSlash(rel))); err == nil {
			b.WriteString(strconv.FormatInt(fi.Size(), 10))
			b.WriteByte(':')
			b.WriteString(strconv.FormatInt(fi.ModTime().UnixNano(), 10))
		} else {
			b.WriteByte('-')
		}
		b.WriteByte(';')
	}
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md", ".github/copilot-instructions.md"} {
		add(rel)
	}
	if pctx != nil {
		for _, inst := range pctx.Instructions {
			add(inst.Path)
			for _, alias := range inst.Aliases {
				add(alias)
			}
		}
		for _, rule := range pctx.Rules {
			add(rule.Path)
		}
	}
	return b.String()
}

func statLocalGitFingerprints(rootReal string) (headMtime, indexMtime time.Time, ok bool) {
	headInfo, err := os.Stat(filepath.Join(rootReal, ".git", "HEAD"))
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	headMtime = headInfo.ModTime()
	if idxInfo, ierr := os.Stat(filepath.Join(rootReal, ".git", "index")); ierr == nil {
		indexMtime = idxInfo.ModTime()
	}
	return headMtime, indexMtime, true
}

func CollectProjectContext(ctx context.Context, dir string, opts ContextOptions) (*ProjectContext, error) {
	src, err := newFSContextSource(dir)
	if err != nil {
		return nil, err
	}
	maxChars := effectiveContextMaxChars(opts.MaxChars)
	headMtime, indexMtime, hasGitFP := statLocalGitFingerprints(src.rootReal)
	ck := localContextCacheKey{
		rootReal:    src.rootReal,
		projectID:   strings.TrimSpace(opts.ProjectID),
		nodeID:      strings.TrimSpace(opts.NodeID),
		workspaceID: strings.TrimSpace(opts.WorkspaceID),
		maxChars:    maxChars,
	}
	if hasGitFP {
		localCtxCacheMu.RLock()
		ent, hit := localCtxCache[ck]
		localCtxCacheMu.RUnlock()
		if hit && ent.ctx != nil && time.Now().Before(ent.expiresAt) && ent.headMtime.Equal(headMtime) && ent.indexMtime.Equal(indexMtime) && statLocalContextFilesFingerprint(src.rootReal, ent.ctx) == ent.filesFP {
			return cloneProjectContext(ent.ctx), nil
		}
	}
	res := collectProjectContextFromSource(ctx, src, opts)
	res.RootPath, res.Source = src.rootReal, ContextSourceLocal
	if _, _, _, insideWT, ok := resolveWorktreeFast(src.rootReal); ok {
		if insideWT {
			branch, dirty, isGit := FastProbeBranchAndDirty(ctx, src.rootReal)
			if isGit {
				res.CurrentBranch, res.Dirty = branch, dirty
				if branch != "" {
					if latest, lerr := ResolveLatestBranchRef(ctx, src.rootReal, branch, opts.NodeID, false); lerr == nil && latest != nil && latest.Relation != RefRelationNoRemote {
						res.SyncRelation = latest.Relation
						res.DivergedPeers = latest.DivergedPeers
					}
					res.WIPPeers = collectRemoteWIPPeers(ctx, src.rootReal, branch, opts.NodeID)
				}
			}
		}
	} else if probe, perr := ProbeRepo(ctx, src.rootReal); perr == nil && probe != nil && probe.IsGit {
		res.CurrentBranch, res.Dirty = probe.CurrentBranch, probe.Dirty
		if probe.CurrentBranch != "" {
			if latest, lerr := ResolveLatestBranchRef(ctx, src.rootReal, probe.CurrentBranch, opts.NodeID, false); lerr == nil && latest != nil && latest.Relation != RefRelationNoRemote {
				res.SyncRelation = latest.Relation
				res.DivergedPeers = latest.DivergedPeers
			}
			res.WIPPeers = collectRemoteWIPPeers(ctx, src.rootReal, probe.CurrentBranch, opts.NodeID)
		}
	}
	if hasGitFP {
		localCtxCacheMu.Lock()
		if len(localCtxCache) >= maxLocalContextCacheSize {
			clear(localCtxCache)
		}
		localCtxCache[ck] = localContextCacheEntry{
			headMtime:  headMtime,
			indexMtime: indexMtime,
			filesFP:    statLocalContextFilesFingerprint(src.rootReal, res),
			expiresAt:  time.Now().Add(localContextCacheTTL),
			ctx:        cloneProjectContext(res),
		}
		localCtxCacheMu.Unlock()
	}
	return res, nil
}
func cloneContextEntries(in []ContextEntry) []ContextEntry {
	if len(in) == 0 {
		return nil
	}
	out := make([]ContextEntry, len(in))
	for i, e := range in {
		if len(e.Globs) > 0 {
			e.Globs = append([]string(nil), e.Globs...)
		}
		out[i] = e
	}
	return out
}

func cloneProjectContext(src *ProjectContext) *ProjectContext {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.DivergedPeers) > 0 {
		cp.DivergedPeers = append([]string(nil), src.DivergedPeers...)
	}
	if len(src.WIPPeers) > 0 {
		cp.WIPPeers = append([]string(nil), src.WIPPeers...)
	}
	if len(src.Instructions) > 0 {
		cp.Instructions = make([]ContextInstruction, len(src.Instructions))
		for i, inst := range src.Instructions {
			if len(inst.Aliases) > 0 {
				inst.Aliases = append([]string(nil), inst.Aliases...)
			}
			cp.Instructions[i] = inst
		}
	}
	cp.Skills = cloneContextEntries(src.Skills)
	cp.Rules = cloneContextEntries(src.Rules)
	cp.Agents = cloneContextEntries(src.Agents)
	cp.Commands = cloneContextEntries(src.Commands)
	cp.Docs = cloneContextEntries(src.Docs)
	return &cp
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
	explicitRef := resolvedRef != ""
	if explicitRef {
		if err := ValidateRefName(resolvedRef); err != nil {
			return nil, err
		}
	} else {
		var rErr error
		if resolvedRef, rErr = m.resolveDefaultContextRef(ctx, projectID, mirrorPath, opts.NodeID); rErr != nil {
			return nil, rErr
		}
	}
	if opts.ProjectID == "" {
		opts.ProjectID = projectID
	}
	maxChars := effectiveContextMaxChars(opts.MaxChars)
	commitSHA, shaOK := resolveMirrorObjectSHA(mirrorPath, resolvedRef)
	var res *ProjectContext
	if shaOK {
		ck := mirrorContextCacheKey{projectID: projectID, commitSHA: commitSHA, maxChars: maxChars}
		m.readCacheMu.RLock()
		cached := m.contextCache[ck]
		m.readCacheMu.RUnlock()
		if cached != nil {
			res = cloneProjectContext(cached)
			res.ProjectID = opts.ProjectID
			res.NodeID = strings.TrimSpace(opts.NodeID)
			res.WorkspaceID = strings.TrimSpace(opts.WorkspaceID)
		}
	}
	if res == nil {
		if explicitRef {
			if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", resolvedRef+"^{commit}"); err != nil {
				return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("ref %q not found in mirror", resolvedRef), err)
			}
		}
		src := &mirrorContextSource{mirrorPath: mirrorPath, ref: resolvedRef}
		defer src.close()
		res = collectProjectContextFromSource(ctx, src, opts)
		if shaOK {
			ck := mirrorContextCacheKey{projectID: projectID, commitSHA: commitSHA, maxChars: maxChars}
			cachedCopy := cloneProjectContext(res)
			cachedCopy.ProjectID, cachedCopy.NodeID, cachedCopy.WorkspaceID = "", "", ""
			m.readCacheMu.Lock()
			if m.contextCache == nil {
				m.contextCache = make(map[mirrorContextCacheKey]*ProjectContext)
			}
			if len(m.contextCache) >= maxMirrorInspectCacheSize {
				clear(m.contextCache)
			}
			m.contextCache[ck] = cachedCopy
			m.readCacheMu.Unlock()
		}
	}
	res.Source, res.Ref = ContextSourceMirror, resolvedRef
	if idx := strings.LastIndex(resolvedRef, "/heads/"); idx >= 0 {
		res.CurrentBranch = resolvedRef[idx+len("/heads/"):]
	} else if idx := strings.LastIndex(resolvedRef, "/wip/"); idx >= 0 {
		res.CurrentBranch = resolvedRef[idx+len("/wip/"):]
	}
	if res.CurrentBranch != "" {
		if st, serr := m.InspectMirror(ctx, projectID); serr == nil && st != nil {
			for _, comp := range st.Comparisons {
				if comp.Branch == res.CurrentBranch {
					if comp.Diverged {
						res.SyncRelation = RefRelationDiverged
						res.DivergedPeers = append([]string(nil), comp.DivergedPeers...)
					}
					if len(comp.WIPPeers) > 0 {
						res.WIPPeers = append([]string(nil), comp.WIPPeers...)
					}
					break
				}
			}
		}
	}
	return res, nil
}
func (m *MirrorManager) resolveDefaultContextRef(ctx context.Context, projectID, mirrorPath, preferredNodeID string) (string, error) {
	preferredNodeID = strings.TrimSpace(preferredNodeID)
	fp, fpOK := m.mirrorRefsDigestTracked(projectID, mirrorPath, "*", true)
	if fpOK && fp != "" {
		ck := mirrorDefaultRefCacheKey{projectID: projectID, preferredNodeID: preferredNodeID}
		m.readCacheMu.RLock()
		ent, hit := m.defaultRefCache[ck]
		m.readCacheMu.RUnlock()
		if hit && ent.fingerprint == fp && ent.ref != "" {
			return ent.ref, nil
		}
	}
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--sort=-committerdate", "--format=%(refname)", "refs/")
	if err != nil {
		return "", err
	}
	var nodePreferredMain, nodePreferredAny, anyNodeMain, anyNodeRef, upstreamMain, upstreamAny, headAny string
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
	for _, cand := range []string{nodePreferredMain, nodePreferredAny, anyNodeMain, anyNodeRef, upstreamMain, upstreamAny, headAny} {
		if cand != "" {
			if fpOK && fp != "" {
				ck := mirrorDefaultRefCacheKey{projectID: projectID, preferredNodeID: preferredNodeID}
				m.readCacheMu.Lock()
				if m.defaultRefCache == nil {
					m.defaultRefCache = make(map[mirrorDefaultRefCacheKey]cachedMirrorDefaultRef)
				}
				if len(m.defaultRefCache) >= maxMirrorInspectCacheSize {
					clear(m.defaultRefCache)
				}
				m.defaultRefCache[ck] = cachedMirrorDefaultRef{fingerprint: fp, ref: cand}
				m.readCacheMu.Unlock()
			}
			return cand, nil
		}
	}
	return "", newError(ErrCodeInvalidRef, "mirror has no commits or refs available", nil)
}

type parsedFrontmatter struct {
	name, description, trigger string
	alwaysApply                *bool
	inline                     bool
	globs                      []string
	body                       string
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
	block, after := rest[:end], rest[end+4:]
	after = strings.TrimPrefix(after, "\r")
	after = strings.TrimPrefix(after, "\n")
	fm, inListKey := parsedFrontmatter{body: strings.TrimSpace(after)}, ""
	for _, rawLine := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && (inListKey == "globs" || inListKey == "paths") {
			if val := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'`); val != "" {
				fm.globs = append(fm.globs, val)
			}
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			inListKey = ""
			continue
		}
		key, val := strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		inListKey = ""
		switch key {
		case "name":
			fm.name = strings.Trim(val, `"'`)
		case "description":
			fm.description = strings.Trim(val, `"'`)
		case "trigger":
			fm.trigger = strings.ToLower(strings.Trim(val, `"'`))
		case "alwaysapply", "always_apply":
			if low := strings.ToLower(strings.Trim(val, `"'`)); low == "true" || low == "yes" || low == "1" {
				t := true
				fm.alwaysApply = &t
			} else if low == "false" || low == "no" || low == "0" {
				f := false
				fm.alwaysApply = &f
			}
		case "inline":
			low := strings.ToLower(strings.Trim(val, `"'`))
			fm.inline = low == "true" || low == "yes" || low == "1"
		case "globs", "paths":
			if val == "" {
				inListKey = key
				continue
			}
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(val, "["), "]"))
			for _, part := range strings.Split(inner, ",") {
				if item := strings.Trim(strings.TrimSpace(part), `"'`); item != "" {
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
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, val := strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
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
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") {
			if h := strings.TrimSpace(strings.TrimLeft(t, "#")); h != "" {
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
		if trimmed := strings.TrimSpace(rawLine); strings.HasPrefix(trimmed, "@") && !strings.ContainsAny(trimmed, " \t") && len(trimmed) > 1 {
			target := strings.TrimPrefix(trimmed[1:], "./")
			if target = path.Clean(strings.ReplaceAll(target, "\\", "/")); target != "" && !strings.HasPrefix(target, "../") && !strings.HasPrefix(target, "/") {
				if !seen[target] {
					seen[target], imports = true, append(imports, target)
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
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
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
	for _, marker := range []string{".agents/skills/pebble-setup/", ".agents/skills/pebble-ripple/", ".claude/skills/pebble-setup/", ".claude/skills/pebble-ripple/"} {
		if strings.HasPrefix(lower, marker) {
			return true
		}
	}
	return false
}
func collectProjectContextFromSource(ctx context.Context, src contextFileSource, opts ContextOptions) *ProjectContext {
	maxChars, res := effectiveContextMaxChars(opts.MaxChars), &ProjectContext{ProjectID: strings.TrimSpace(opts.ProjectID), NodeID: strings.TrimSpace(opts.NodeID), WorkspaceID: strings.TrimSpace(opts.WorkspaceID)}
	remainingBudget, instrIdxByPath, instrIdxByHash := maxChars, make(map[string]int), make(map[string]int)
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
		trunc, kept := fileTruncated, trimmed
		if rc := utf8.RuneCountInString(kept); rc > remainingBudget {
			kept = truncateContextRunes(kept, remainingBudget)
			trunc, res.Truncated, remainingBudget = true, true, 0
		} else {
			remainingBudget -= rc
		}
		idx := len(res.Instructions)
		res.Instructions, instrIdxByPath[relPath], instrIdxByHash[hash] = append(res.Instructions, ContextInstruction{Path: relPath, Kind: kind, Content: kept, Truncated: trunc, Bytes: rawBytes, SHA256: hash}), idx, idx
		return idx
	}
	rootSpecs := []struct {
		rel, kind string
	}{{"AGENTS.md", ContextKindAgentsMD}, {"CLAUDE.md", ContextKindClaudeMD}, {"GEMINI.md", ContextKindGeminiMD}, {".github/copilot-instructions.md", ContextKindCopilot}}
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
				if matchedImported = true; !containsString(res.Instructions[idx].Aliases, sp.rel) {
					res.Instructions[idx].Aliases = append(res.Instructions[idx].Aliases, sp.rel)
				}
			}
		}
		if matchedImported {
			if stripped == "" {
				continue
			}
			text = stripped
		}
		addInstruction(sp.rel, sp.kind, text, len(raw), fileTrunc)
	}
	ruleDirs := []struct {
		dir, kind string
		cursorFM  bool
	}{{".agents/rules", ContextKindRule, false}, {".claude/rules", ContextKindRule, false}, {".cursor/rules", ContextKindCursorRule, true}}
	for _, rd := range ruleDirs {
		for _, rel := range src.listFiles(ctx, rd.dir, 2) {
			if isPebbleManagedRepoFile(rel) {
				continue
			}
			if ext := strings.ToLower(path.Ext(rel)); ext != ".md" && ext != ".mdc" {
				continue
			}
			raw, fileTrunc, ok := src.readFile(ctx, rel, maxContextSingleFileBytes)
			if !ok {
				continue
			}
			fm, alwaysOn := parseContextFrontmatter(string(raw)), false
			if rd.cursorFM {
				alwaysOn = fm.alwaysApply != nil && *fm.alwaysApply
			} else if rd.dir == ".agents/rules" {
				alwaysOn = fm.trigger == "always_on" || (fm.trigger == "" && len(fm.globs) == 0)
			} else {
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
				entry := ContextEntry{Path: rel, Name: name, Description: truncateContextRunes(desc, 200), Kind: "rule", Trigger: trigger, Globs: fm.globs, SHA256: sha256ShortHex(string(raw)), Inline: fm.inline}
				if fm.inline {
					entry.inlineBody = fm.body
				}
				res.Rules = append(res.Rules, entry)
			}
		}
	}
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
			res.Skills = append(res.Skills, ContextEntry{Path: rel, Name: name, Description: truncateContextRunes(desc, 200), Kind: "skill"})
		}
	}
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
			res.Agents = append(res.Agents, ContextEntry{Path: rel, Name: name, Description: truncateContextRunes(desc, 200), Kind: "agent"})
		}
	}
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
			res.Commands = append(res.Commands, ContextEntry{Path: rel, Name: name, Description: truncateContextRunes(desc, 200), Kind: "command"})
		}
	}
	for _, docPath := range []string{"README.md", "DESIGN.md", "ARCHITECTURE.md", "CONTRIBUTING.md"} {
		if raw, _, ok := src.readFile(ctx, docPath, maxContextHeadBytes); ok {
			res.Docs = append(res.Docs, ContextEntry{Path: docPath, Name: docPath, Description: extractFirstHeading(string(raw)), Kind: "doc"})
		}
	}
	for _, rel := range src.listFiles(ctx, "docs/rules", 1) {
		if !strings.EqualFold(path.Ext(rel), ".md") {
			continue
		}
		if raw, _, ok := src.readFile(ctx, rel, maxContextSingleFileBytes); ok {
			fm := parseContextFrontmatter(string(raw))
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
			entry := ContextEntry{Path: rel, Name: name, Description: truncateContextRunes(desc, 200), Kind: "rule", Trigger: trigger, Globs: fm.globs, SHA256: sha256ShortHex(string(raw)), Inline: fm.inline}
			if fm.inline {
				entry.inlineBody = fm.body
			}
			res.Rules = append(res.Rules, entry)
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
		write("R:" + e.Path + ":" + e.Name + ":" + e.Trigger + ":" + strings.Join(e.Globs, ",") + ":" + e.SHA256)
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
type HarnessCapability struct {
	NativeInstructionKinds    []string
	NativeAgentsWhenAliasedBy string
	NativeClaudeWithoutAgents bool
	NativeInstructionPrefixes []string
	NativeEntryPrefixes       []string
}

var harnessCapabilities = map[string]HarnessCapability{
	"claude": {
		NativeInstructionKinds:    []string{ContextKindClaudeMD},
		NativeAgentsWhenAliasedBy: "CLAUDE.md",
		NativeInstructionPrefixes: []string{".claude/rules/"},
		NativeEntryPrefixes:       []string{".claude/"},
	},
	"codex": {
		NativeInstructionKinds: []string{ContextKindAgentsMD},
		NativeEntryPrefixes:    []string{".codex/", ".agents/skills/"},
	},
	"agy": {
		NativeInstructionKinds:    []string{ContextKindAgentsMD},
		NativeInstructionPrefixes: []string{".agents/rules/"},
		NativeEntryPrefixes:       []string{".agents/"},
	},
	"opencode": {
		NativeInstructionKinds:    []string{ContextKindAgentsMD},
		NativeClaudeWithoutAgents: true,
		NativeEntryPrefixes:       []string{".agents/skills/", ".opencode/"},
	},
	"pi": {
		NativeInstructionKinds:    []string{ContextKindAgentsMD},
		NativeClaudeWithoutAgents: true,
		NativeEntryPrefixes:       []string{".pi/", ".agents/skills/"},
	},
}

func LookupHarnessCapability(harnessKind string) HarnessCapability {
	return harnessCapabilities[strings.ToLower(strings.TrimSpace(harnessKind))]
}

func isInstructionNativelyLoaded(harnessKind string, inst ContextInstruction, all []ContextInstruction) bool {
	cap := LookupHarnessCapability(harnessKind)
	if containsString(cap.NativeInstructionKinds, inst.Kind) {
		return true
	}
	if cap.NativeAgentsWhenAliasedBy != "" && inst.Kind == ContextKindAgentsMD && containsString(inst.Aliases, cap.NativeAgentsWhenAliasedBy) {
		return true
	}
	if cap.NativeClaudeWithoutAgents && inst.Kind == ContextKindClaudeMD {
		for _, other := range all {
			if other.Kind == ContextKindAgentsMD {
				return false
			}
		}
		return true
	}
	if len(cap.NativeInstructionPrefixes) > 0 {
		return hasPathPrefix(inst.Path, cap.NativeInstructionPrefixes...)
	}
	return false
}
func isEntryNativelyLoaded(harnessKind string, entry ContextEntry) bool {
	cap := LookupHarnessCapability(harnessKind)
	if len(cap.NativeEntryPrefixes) == 0 {
		return false
	}
	return hasPathPrefix(entry.Path, cap.NativeEntryPrefixes...)
}
func (c *ProjectContext) FormatForCoordinator() string {
	if c == nil || c.IsEmpty() {
		return ""
	}
	return c.formatMarkdown(c.Instructions, c.Skills, c.Rules, c.Agents, c.Commands, c.Docs, "[Project Context]")
}
func (c *ProjectContext) FormatForTurn(mode, harnessKind string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "coordinator", "full":
		return c.FormatForCoordinator()
	case "supplemental", "worker", "task":
		return c.FormatSupplementalForHarness(harnessKind)
	default:
		if strings.TrimSpace(harnessKind) != "" {
			return c.FormatSupplementalForHarness(harnessKind)
		}
		return c.FormatForCoordinator()
	}
}
func (c *ProjectContext) FormatSupplementalForHarness(harnessKind string) string {
	if c == nil || c.IsEmpty() {
		return ""
	}
	var insts []ContextInstruction
	var skills, rules, agents []ContextEntry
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
func (c *ProjectContext) formatMarkdown(insts []ContextInstruction, skills, rules, agents, commands, docs []ContextEntry, title string) string {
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
	if c.SyncRelation != "" && c.SyncRelation != RefRelationNoRemote {
		meta = append(meta, "sync="+c.SyncRelation)
	}
	if len(c.DivergedPeers) > 0 {
		meta = append(meta, "diverged_peers="+strings.Join(c.DivergedPeers, ","))
	}
	if len(c.WIPPeers) > 0 {
		meta = append(meta, "wip_peers="+strings.Join(c.WIPPeers, ","))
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
	inlineBudget := maxInlineRulesTotalRunes
	writeEntries := func(heading string, entries []ContextEntry, allowInline bool) {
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
			if allowInline && e.Inline && inlineBudget > 0 {
				if body := strings.TrimSpace(e.inlineBody); body != "" {
					if rc := utf8.RuneCountInString(body); rc > inlineBudget {
						body = truncateContextRunes(body, inlineBudget)
						inlineBudget = 0
					} else {
						inlineBudget -= rc
					}
					for _, line := range strings.Split(body, "\n") {
						b.WriteString("  ")
						b.WriteString(line)
						b.WriteByte('\n')
					}
				}
			}
		}
	}
	writeEntries("Project Skills (read SKILL.md on demand)", skills, false)
	writeEntries("Conditional Project Rules (read when matching files/tasks)", rules, true)
	writeEntries("Project Subagents", agents, false)
	writeEntries("Project Commands / Workflows", commands, false)
	writeEntries("Project Reference Docs (read on demand)", docs, false)
	return strings.TrimSpace(b.String())
}
