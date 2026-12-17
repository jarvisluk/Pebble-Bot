package project

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func resolveGitDirsFast(dir string) (gitDir, commonDir string, ok bool) {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return "", "", false
	}
	abs, err := filepath.Abs(clean)
	if err != nil {
		return "", "", false
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", "", false
	}
	if isBareGitDir(abs) {
		c := resolveCommonDirFast(abs)
		return abs, c, true
	}
	cur := abs
	for {
		dotGit := filepath.Join(cur, ".git")
		if fi, serr := os.Stat(dotGit); serr == nil {
			if fi.IsDir() {
				if !hasGitHeadAndRefs(dotGit) {
					return "", "", false
				}
				return dotGit, resolveCommonDirFast(dotGit), true
			}
			raw, rerr := os.ReadFile(dotGit)
			if rerr != nil {
				return "", "", false
			}
			line := strings.TrimSpace(string(raw))
			if !strings.HasPrefix(line, "gitdir:") {
				return "", "", false
			}
			target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
			if target == "" {
				return "", "", false
			}
			zzIf(!filepath.IsAbs(target), func() { target = filepath.Join(cur, target) })
			if target = filepath.Clean(target); !hasGitHeadAndRefs(target) {
				return "", "", false
			}
			return target, resolveCommonDirFast(target), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", false
		}
		cur = parent
	}
}
func hasGitHeadAndRefs(dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || fi.IsDir() {
		return false
	}
	return true
}
func isBareGitDir(dir string) bool {
	if !hasGitHeadAndRefs(dir) {
		return false
	}
	if fi, err := os.Stat(filepath.Join(dir, "objects")); err != nil || !fi.IsDir() {
		return false
	}
	if fi, err := os.Stat(filepath.Join(dir, "refs")); err != nil || !fi.IsDir() {
		return false
	}
	return true
}
func resolveCommonDirFast(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	rel := strings.TrimSpace(string(raw))
	if rel == "" {
		return gitDir
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Clean(filepath.Join(gitDir, rel))
}
func computeRefsDigestFast(dir string, prefixes []string) (digest string, ok bool) {
	_, commonDir, found := resolveGitDirsFast(dir)
	if !found {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(commonDir, "reftable")); err == nil {
		return "", false
	}
	normPrefixes := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		p = strings.Trim(strings.TrimSpace(p), "/")
		zzIf(p != "", func() { normPrefixes = append(normPrefixes, p) })
	}
	if len(normPrefixes) == 0 {
		return "", true
	}
	matchesPrefix := func(refName string) bool {
		for _, p := range normPrefixes {
			if refName == p || strings.HasPrefix(refName, p+"/") {
				return true
			}
		}
		return false
	}
	allRefs := make(map[string]string, 32)
	if f, err := os.Open(filepath.Join(commonDir, "packed-refs")); err == nil {
		sc, buf := bufio.NewScanner(f), make([]byte, 0, 16*1024)
		sc.Buffer(buf, 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' || line[0] == '^' {
				continue
			}
			oid, refName, hasSpace := strings.Cut(line, " ")
			if !hasSpace || oid == "" || refName == "" {
				continue
			}
			zzIf(matchesPrefix(refName), func() { allRefs[refName] = oid })
		}
		if _ = f.Close(); sc.Err() != nil {
			return "", false
		}
	}
	symRefs := make(map[string]string)
	for _, prefix := range normPrefixes {
		root := filepath.Join(commonDir, filepath.FromSlash(prefix))
		if _, err := os.Stat(root); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", false
		}
		if walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			if name := d.Name(); strings.HasSuffix(name, ".lock") {
				return nil
			}
			rel, rerr := filepath.Rel(commonDir, path)
			if rerr != nil {
				return rerr
			}
			refName := filepath.ToSlash(rel)
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				if os.IsNotExist(rerr) {
					return nil
				}
				return rerr
			}
			val := strings.TrimSpace(string(raw))
			if val == "" {
				return nil
			}
			if strings.HasPrefix(val, "ref:") {
				target := strings.TrimSpace(strings.TrimPrefix(val, "ref:"))
				zzIf(target != "", func() { symRefs[refName] = target })
				return nil
			}
			allRefs[refName] = val
			return nil
		}); walkErr != nil {
			return "", false
		}
	}
	if len(symRefs) > 0 {
		for refName, target := range symRefs {
			oid, resolved := resolveLooseOrPackedRef(commonDir, allRefs, target, 5)
			if !resolved {
				return "", false
			}
			allRefs[refName] = oid
		}
	}
	if len(allRefs) == 0 {
		return "", true
	}
	names := make([]string, 0, len(allRefs))
	for k := range allRefs {
		names = append(names, k)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.Grow(len(names) * 64)
	for i, name := range names {
		zzIf(i > 0, func() { sb.WriteByte('\n') })
		sb.WriteString(name)
		sb.WriteByte(' ')
		sb.WriteString(allRefs[name])
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:]), true
}
func resolveLooseOrPackedRef(commonDir string, known map[string]string, refName string, depth int) (string, bool) {
	if depth <= 0 || refName == "" {
		return "", false
	}
	if oid, ok := known[refName]; ok && oid != "" {
		return oid, true
	}
	if raw, err := os.ReadFile(filepath.Join(commonDir, filepath.FromSlash(refName))); err == nil {
		val := strings.TrimSpace(string(raw))
		if strings.HasPrefix(val, "ref:") {
			return resolveLooseOrPackedRef(commonDir, known, strings.TrimSpace(strings.TrimPrefix(val, "ref:")), depth-1)
		}
		if val != "" {
			return val, true
		}
	}
	return "", false
}
func readRemoteURLFast(dir, remoteName string) (string, bool) {
	_, commonDir, ok := resolveGitDirsFast(dir)
	if !ok {
		return "", false
	}
	f, err := os.Open(filepath.Join(commonDir, "config"))
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	targetHeader, inSection, sc := `[remote "`+remoteName+`"]`, false, bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			inSection = line == targetHeader
			continue
		}
		if !inSection {
			continue
		}
		k, v, hasEq := strings.Cut(line, "=")
		if !hasEq {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "url") {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

const (
	fastDirtyCacheFreshTTL  = 15 * time.Second
	fastDirtyCacheStaleTTL  = 5 * time.Minute
	fastDirtyRefreshTimeout = 5 * time.Second
	fastDirtyCacheMaxSize   = 256
)

type fastDirtyCacheEntry struct {
	dirty                 bool
	checkedAt             time.Time
	headRaw               string
	indexMTime, indexSize int64
}

type fastDirtyColdWaiter struct {
	done  chan struct{}
	dirty bool
}

var (
	fastDirtyCacheMu         sync.Mutex
	fastDirtyCache           = make(map[string]fastDirtyCacheEntry)
	fastDirtyRefreshInFlight = make(map[string]bool)
	fastDirtyColdInFlight    = make(map[string]*fastDirtyColdWaiter)
)

func readHeadBranchFast(gitDir string) (branch string, headRaw string) {
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", ""
	}
	if headRaw = strings.TrimSpace(string(raw)); strings.HasPrefix(headRaw, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(headRaw, "ref:"))
		if strings.HasPrefix(ref, "refs/heads/") {
			return strings.TrimPrefix(ref, "refs/heads/"), headRaw
		}
		return ref, headRaw
	}
	return "", headRaw
}
func statGitIndexFast(gitDir string) (mtime, size int64) {
	if fi, err := os.Stat(filepath.Join(gitDir, "index")); err == nil {
		return fi.ModTime().UnixNano(), fi.Size()
	}
	return 0, 0
}
func refreshFastDirtyCache(cacheKey, cleanDir, gitDir string) {
	defer func() {
		fastDirtyCacheMu.Lock()
		delete(fastDirtyRefreshInFlight, cacheKey)
		fastDirtyCacheMu.Unlock()
	}()
	bgCtx, cancel := context.WithTimeout(context.Background(), fastDirtyRefreshTimeout)
	defer cancel()
	_, headRaw := readHeadBranchFast(gitDir)
	indexMTime, indexSize := statGitIndexFast(gitDir)
	st, err := runGitReadOnly(bgCtx, cleanDir, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return
	}
	dirty := strings.TrimSpace(st) != ""
	fastDirtyCacheMu.Lock()
	zzIf(len(fastDirtyCache) >= fastDirtyCacheMaxSize, func() { clear(fastDirtyCache) })
	fastDirtyCache[cacheKey] = fastDirtyCacheEntry{dirty: dirty, checkedAt: time.Now(), headRaw: headRaw, indexMTime: indexMTime, indexSize: indexSize}
	fastDirtyCacheMu.Unlock()
}
func FastProbeBranchAndDirty(ctx context.Context, dir string) (branch string, dirty bool, isGit bool) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return "", false, false
	}
	gitDir, _, ok := resolveGitDirsFast(cleanDir)
	if !ok {
		return "", false, false
	}
	branch, headRaw := readHeadBranchFast(gitDir)
	indexMTime, indexSize := statGitIndexFast(gitDir)
	cacheKey, now := filepath.Clean(cleanDir), time.Now()
	fastDirtyCacheMu.Lock()
	if ent, hit := fastDirtyCache[cacheKey]; hit {
		age := now.Sub(ent.checkedAt)
		if age < fastDirtyCacheFreshTTL && ent.headRaw == headRaw && ent.indexMTime == indexMTime && ent.indexSize == indexSize {
			dirty = ent.dirty
			fastDirtyCacheMu.Unlock()
			return branch, dirty, true
		}
		if age < fastDirtyCacheStaleTTL {
			dirty = ent.dirty
			shouldRefresh := !fastDirtyRefreshInFlight[cacheKey]
			if shouldRefresh {
				fastDirtyRefreshInFlight[cacheKey] = true
			}
			fastDirtyCacheMu.Unlock()
			if shouldRefresh {
				go refreshFastDirtyCache(cacheKey, cleanDir, gitDir)
			}
			return branch, dirty, true
		}
	}
	if wait, pending := fastDirtyColdInFlight[cacheKey]; pending {
		fastDirtyCacheMu.Unlock()
		select {
		case <-wait.done:
			return branch, wait.dirty, true
		case <-ctx.Done():
			return branch, false, true
		}
	}
	wait := &fastDirtyColdWaiter{done: make(chan struct{})}
	fastDirtyColdInFlight[cacheKey] = wait
	fastDirtyCacheMu.Unlock()

	st, err := runGitReadOnly(ctx, cleanDir, "status", "--porcelain", "--untracked-files=normal")
	if err == nil {
		dirty = strings.TrimSpace(st) != ""
		wait.dirty = dirty
	}
	fastDirtyCacheMu.Lock()
	if err == nil {
		zzIf(len(fastDirtyCache) >= fastDirtyCacheMaxSize, func() { clear(fastDirtyCache) })
		fastDirtyCache[cacheKey] = fastDirtyCacheEntry{dirty: dirty, checkedAt: time.Now(), headRaw: headRaw, indexMTime: indexMTime, indexSize: indexSize}
	}
	delete(fastDirtyColdInFlight, cacheKey)
	close(wait.done)
	fastDirtyCacheMu.Unlock()
	return branch, dirty, true
}

func resolveWorktreeFast(dir string) (repoRoot, gitDir, commonDir string, isInsideWorkTree, ok bool) {
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return "", "", "", false, false
	}
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return "", "", "", false, false
	}
	abs := evalCleanPath(clean)
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", "", "", false, false
	}
	cur := abs
	for {
		if filepath.Base(cur) == ".git" || isBareGitDir(cur) {
			return "", "", "", false, true
		}
		dotGit := filepath.Join(cur, ".git")
		if fi, serr := os.Stat(dotGit); serr == nil {
			if fi.IsDir() {
				if !hasGitHeadAndRefs(dotGit) {
					return "", "", "", false, false
				}
				gd := evalCleanPath(dotGit)
				cd := evalCleanPath(resolveCommonDirFast(gd))
				return cur, gd, cd, true, true
			}
			raw, rerr := os.ReadFile(dotGit)
			if rerr != nil {
				return "", "", "", false, false
			}
			line := strings.TrimSpace(string(raw))
			if !strings.HasPrefix(line, "gitdir:") {
				return "", "", "", false, false
			}
			target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
			if target == "" {
				return "", "", "", false, false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(cur, target)
			}
			target = filepath.Clean(target)
			if !hasGitHeadAndRefs(target) {
				return "", "", "", false, false
			}
			gd := evalCleanPath(target)
			cd := evalCleanPath(resolveCommonDirFast(gd))
			return cur, gd, cd, true, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", "", false, true
		}
		cur = parent
	}
}

func hasReftable(commonDir string) bool {
	_, err := os.Stat(filepath.Join(commonDir, "reftable"))
	return err == nil
}

func isHexSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func readRemoteURLFromCommonDir(commonDir, remoteName string) (url string, found bool, ok bool) {
	f, err := os.Open(filepath.Join(commonDir, "config"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, true
		}
		return "", false, false
	}
	defer func() { _ = f.Close() }()
	targetHeader := `[remote "` + remoteName + `"]`
	inSection := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			low := strings.ToLower(line)
			if strings.HasPrefix(low, "[include") {
				return "", false, false
			}
			inSection = line == targetHeader
			continue
		}
		if !inSection {
			continue
		}
		k, v, hasEq := strings.Cut(line, "=")
		if !hasEq {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "url") {
			url = strings.TrimSpace(v)
			found = true
		}
	}
	if sc.Err() != nil {
		return "", false, false
	}
	return url, found, true
}

func resolveRefValueFast(commonDir, refName string) (sha string, symTarget string, found bool) {
	if refName == "" {
		return "", "", false
	}
	if raw, err := os.ReadFile(filepath.Join(commonDir, filepath.FromSlash(refName))); err == nil {
		val := strings.TrimSpace(string(raw))
		if strings.HasPrefix(val, "ref:") {
			return "", strings.TrimSpace(strings.TrimPrefix(val, "ref:")), true
		}
		if val != "" {
			return val, "", true
		}
	}
	f, err := os.Open(filepath.Join(commonDir, "packed-refs"))
	if err != nil {
		return "", "", false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 16*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		oid, name, hasSpace := strings.Cut(line, " ")
		if hasSpace && name == refName && oid != "" {
			return oid, "", true
		}
	}
	return "", "", false
}

func resolveRefSHAFast(commonDir, refName string) (string, bool) {
	cur := refName
	for depth := 0; depth < 6; depth++ {
		sha, sym, found := resolveRefValueFast(commonDir, cur)
		if !found {
			return "", false
		}
		if sha != "" {
			if isHexSHA(sha) {
				return sha, true
			}
			return "", false
		}
		if sym == "" {
			return "", false
		}
		cur = sym
	}
	return "", false
}

func readHeadStateFast(gitDir, commonDir string) (branch, headSHA string, ok bool) {
	if hasReftable(commonDir) {
		return "", "", false
	}
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", "", false
	}
	headRaw := strings.TrimSpace(string(raw))
	if strings.HasPrefix(headRaw, "ref:") {
		target := strings.TrimSpace(strings.TrimPrefix(headRaw, "ref:"))
		if target == "" {
			return "", "", false
		}
		if strings.HasPrefix(target, "refs/heads/") {
			branch = strings.TrimPrefix(target, "refs/heads/")
		} else if strings.HasPrefix(target, "refs/remotes/") {
			branch = strings.TrimPrefix(target, "refs/remotes/")
		} else if strings.HasPrefix(target, "refs/tags/") {
			branch = strings.TrimPrefix(target, "refs/tags/")
		} else {
			branch = target
		}
		if sha, resolved := resolveRefSHAFast(commonDir, target); resolved {
			headSHA = sha
		}
		return branch, headSHA, true
	}
	if isHexSHA(headRaw) {
		return "", headRaw, true
	}
	return "", "", false
}

func detectLocalDefaultBranchFast(commonDir, currentBranch string) (string, bool) {
	if hasReftable(commonDir) {
		return "", false
	}
	if _, sym, found := resolveRefValueFast(commonDir, "refs/remotes/origin/HEAD"); found && sym != "" {
		if b := strings.TrimPrefix(sym, "refs/remotes/origin/"); b != "" && b != sym {
			return b, true
		}
		if b := strings.TrimPrefix(sym, "origin/"); b != "" && b != sym {
			return b, true
		}
	}
	if _, sym, found := resolveRefValueFast(commonDir, LocalUpstreamTrackingBase+"/HEAD"); found && sym != "" {
		if b := strings.TrimPrefix(sym, LocalUpstreamTrackingBase+"/heads/"); b != "" && b != sym {
			return b, true
		}
	}
	for _, cand := range []string{"main", "master"} {
		if _, ok := resolveRefSHAFast(commonDir, "refs/heads/"+cand); ok {
			return cand, true
		}
	}
	return currentBranch, true
}

func listRefNamesUnderPrefixFast(commonDir, prefix string) ([]string, bool) {
	if hasReftable(commonDir) {
		return nil, false
	}
	normPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	if normPrefix == "" {
		return nil, false
	}
	seen := make(map[string]struct{})
	prefixSlash := normPrefix + "/"
	if f, err := os.Open(filepath.Join(commonDir, "packed-refs")); err == nil {
		sc := bufio.NewScanner(f)
		buf := make([]byte, 0, 16*1024)
		sc.Buffer(buf, 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || line[0] == '#' || line[0] == '^' {
				continue
			}
			_, name, hasSpace := strings.Cut(line, " ")
			if hasSpace && (name == normPrefix || strings.HasPrefix(name, prefixSlash)) {
				seen[name] = struct{}{}
			}
		}
		_ = f.Close()
		if sc.Err() != nil {
			return nil, false
		}
	}
	root := filepath.Join(commonDir, filepath.FromSlash(normPrefix))
	if _, err := os.Stat(root); err == nil {
		walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() || strings.HasSuffix(d.Name(), ".lock") {
				return nil
			}
			rel, rerr := filepath.Rel(commonDir, p)
			if rerr != nil {
				return rerr
			}
			seen[filepath.ToSlash(rel)] = struct{}{}
			return nil
		})
		if walkErr != nil {
			return nil, false
		}
	} else if !os.IsNotExist(err) {
		return nil, false
	}
	if len(seen) == 0 {
		return nil, true
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, true
}

type rootCommitCacheKey struct {
	commonDir  string
	headSHA    string
	refsDigest string
}

type rootCommitCacheEntry struct {
	rootCommit  string
	rootCommits []string
}

type rootCommitWaiter struct {
	done        chan struct{}
	rootCommit  string
	rootCommits []string
}

const rootCommitCacheMaxSize = 1024

var (
	rootCommitCacheMu       sync.Mutex
	rootCommitCache         = make(map[rootCommitCacheKey]rootCommitCacheEntry)
	rootCommitCacheInFlight = make(map[rootCommitCacheKey]*rootCommitWaiter)
)

func resolveRootCommitsCached(ctx context.Context, repoRoot, commonDir, headSHA string) (string, []string) {
	refsDigest, digestOK := computeRefsDigestFast(repoRoot, []string{"refs"})
	if headSHA == "" && digestOK && refsDigest == "" {
		return "", nil
	}
	if !digestOK {
		return computeRootCommits(ctx, repoRoot, headSHA)
	}
	key := rootCommitCacheKey{commonDir: commonDir, headSHA: headSHA, refsDigest: refsDigest}
	rootCommitCacheMu.Lock()
	if cached, ok := rootCommitCache[key]; ok {
		rootCommitCacheMu.Unlock()
		return cached.rootCommit, append([]string(nil), cached.rootCommits...)
	}
	if waiter, pending := rootCommitCacheInFlight[key]; pending {
		rootCommitCacheMu.Unlock()
		select {
		case <-waiter.done:
			return waiter.rootCommit, append([]string(nil), waiter.rootCommits...)
		case <-ctx.Done():
			return "", nil
		}
	}
	waiter := &rootCommitWaiter{done: make(chan struct{})}
	rootCommitCacheInFlight[key] = waiter
	rootCommitCacheMu.Unlock()

	root, allRoots := computeRootCommits(ctx, repoRoot, headSHA)
	waiter.rootCommit = root
	waiter.rootCommits = allRoots
	rootCommitCacheMu.Lock()
	if root != "" || len(allRoots) > 0 {
		if len(rootCommitCache) >= rootCommitCacheMaxSize {
			clear(rootCommitCache)
		}
		rootCommitCache[key] = rootCommitCacheEntry{rootCommit: root, rootCommits: allRoots}
	}
	delete(rootCommitCacheInFlight, key)
	close(waiter.done)
	rootCommitCacheMu.Unlock()
	return root, append([]string(nil), allRoots...)
}

func computeRootCommits(ctx context.Context, repoRoot, headSHA string) (string, []string) {
	var allArgs []string
	if headSHA != "" {
		allArgs = []string{"rev-list", "--max-parents=0", "--all", headSHA, "--"}
	} else {
		allArgs = []string{"rev-list", "--max-parents=0", "--all"}
	}
	var allRoots []string
	seen := make(map[string]struct{})
	addRoot := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		low := strings.ToLower(s)
		if _, ok := seen[low]; ok {
			return
		}
		seen[low] = struct{}{}
		allRoots = append(allRoots, s)
	}
	if out, err := runGitReadOnly(ctx, repoRoot, allArgs...); err == nil {
		for _, f := range strings.Fields(out) {
			addRoot(f)
		}
	}
	var root string
	if headSHA != "" {
		if len(allRoots) == 1 {
			root = allRoots[0]
		} else {
			if roots, err := runGitReadOnly(ctx, repoRoot, "rev-list", "--max-parents=0", "--first-parent", headSHA, "--"); err == nil {
				root = lastNonEmptyLine(roots)
			}
			if root == "" {
				if roots, err := runGitReadOnly(ctx, repoRoot, "rev-list", "--max-parents=0", headSHA, "--"); err == nil {
					root = lastNonEmptyLine(roots)
				}
			}
			addRoot(root)
		}
	}
	return root, allRoots
}
