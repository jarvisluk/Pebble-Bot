package project

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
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

var packedRefsBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 0, 16*1024)
		return &buf
	},
}

type refsDirCheck struct {
	path      string
	exists    bool
	mtimeNano int64
}

type refsFileCheck struct {
	path      string
	info      os.FileInfo
	mtimeNano int64
	size      int64
}

type refsDigestStatTracker struct {
	headPath     string
	headMTime    int64
	headSize     int64
	packedPath   string
	packedInfo   os.FileInfo
	packedExists bool
	packedMTime  int64
	packedSize   int64
	dirChecks    []refsDirCheck
	fileChecks   []refsFileCheck
	trackable    bool
}

func (t *refsDigestStatTracker) isValid() bool {
	if t == nil || !t.trackable {
		return false
	}
	if t.headPath != "" {
		fi, err := os.Stat(t.headPath)
		if err != nil || fi.IsDir() || fi.ModTime().UnixNano() != t.headMTime || fi.Size() != t.headSize {
			return false
		}
	}
	if fi, err := os.Stat(t.packedPath); err != nil {
		if !os.IsNotExist(err) || t.packedExists {
			return false
		}
	} else {
		if !t.packedExists || (t.packedInfo != nil && !os.SameFile(t.packedInfo, fi)) || fi.ModTime().UnixNano() != t.packedMTime || fi.Size() != t.packedSize {
			return false
		}
	}
	for i := range t.dirChecks {
		dc := &t.dirChecks[i]
		fi, err := os.Stat(dc.path)
		if err != nil {
			if !os.IsNotExist(err) || dc.exists {
				return false
			}
			continue
		}
		if !dc.exists || !fi.IsDir() || fi.ModTime().UnixNano() != dc.mtimeNano {
			return false
		}
	}
	for i := range t.fileChecks {
		fc := &t.fileChecks[i]
		fi, err := os.Stat(fc.path)
		if err != nil || fi.IsDir() || !os.SameFile(fc.info, fi) || fi.ModTime().UnixNano() != fc.mtimeNano || fi.Size() != fc.size {
			return false
		}
	}
	return true
}

func computeRefsDigestFast(dir string, prefixes []string) (digest string, ok bool) {
	_, commonDir, found := resolveGitDirsFast(dir)
	if !found {
		return "", false
	}
	d, ok, _ := computeRefsDigestCommonDir(commonDir, prefixes, false)
	return d, ok
}

func computeRefsDigestBareTracked(mirrorPath string, prefixes []string) (digest string, ok bool, tracker *refsDigestStatTracker) {
	headPath := filepath.Join(mirrorPath, "HEAD")
	headInfo, err := os.Stat(headPath)
	if err != nil || headInfo.IsDir() {
		return "", false, nil
	}
	commonDir := resolveCommonDirFast(mirrorPath)
	d, ok, tr := computeRefsDigestCommonDir(commonDir, prefixes, true)
	if tr != nil {
		tr.headPath = headPath
		tr.headMTime = headInfo.ModTime().UnixNano()
		tr.headSize = headInfo.Size()
	}
	return d, ok, tr
}

const maxTrackedLooseRefFiles = 2048

func readSmallFileTrimmed(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	var stackBuf [128]byte
	n, rerr := f.Read(stackBuf[:])
	if rerr != nil && rerr != io.EOF {
		_ = f.Close()
		return "", rerr
	}
	if n == len(stackBuf) {
		rest, rerr2 := io.ReadAll(f)
		_ = f.Close()
		if rerr2 != nil {
			return "", rerr2
		}
		full := make([]byte, n+len(rest))
		copy(full, stackBuf[:n])
		copy(full[n:], rest)
		return strings.TrimSpace(string(full)), nil
	}
	_ = f.Close()
	return string(bytes.TrimSpace(stackBuf[:n])), nil
}

func matchesAnyPrefixBytes(refName []byte, normPrefixes []string) bool {
	for _, p := range normPrefixes {
		if len(refName) == len(p) {
			if string(refName) == p {
				return true
			}
		} else if len(refName) > len(p) && refName[len(p)] == '/' && string(refName[:len(p)]) == p {
			return true
		}
	}
	return false
}

func readRefsByPrefixFast(dir string, prefixes []string) (map[string]string, bool) {
	_, commonDir, found := resolveGitDirsFast(dir)
	if !found {
		return nil, false
	}
	refs, ok, _ := readRefsByPrefixCommonDir(commonDir, prefixes, false)
	return refs, ok
}

func resolveMirrorObjectSHA(mirrorPath, ref string) (string, bool) {
	if isHexSHA(ref) {
		return strings.ToLower(ref), true
	}
	if hasReftable(mirrorPath) {
		return "", false
	}
	return resolveRefSHAFast(mirrorPath, ref)
}

func readRefsByPrefixCommonDir(commonDir string, prefixes []string, trackStats bool) (allRefs map[string]string, ok bool, tracker *refsDigestStatTracker) {
	if _, err := os.Stat(filepath.Join(commonDir, "reftable")); err == nil {
		return nil, false, nil
	}
	normPrefixes := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		p = strings.Trim(strings.TrimSpace(p), "/")
		zzIf(p != "", func() { normPrefixes = append(normPrefixes, p) })
	}
	if len(normPrefixes) == 0 {
		return nil, true, nil
	}
	if trackStats {
		tracker = &refsDigestStatTracker{
			packedPath: filepath.Join(commonDir, "packed-refs"),
			trackable:  true,
		}
	}
	allRefs = make(map[string]string, 32)
	packedPath := filepath.Join(commonDir, "packed-refs")
	if f, err := os.Open(packedPath); err == nil {
		if tracker != nil {
			if fi, serr := f.Stat(); serr == nil {
				tracker.packedExists = true
				tracker.packedInfo = fi
				tracker.packedMTime = fi.ModTime().UnixNano()
				tracker.packedSize = fi.Size()
			} else {
				tracker.trackable = false
			}
		}
		bufPtr := packedRefsBufPool.Get().(*[]byte)
		sc := bufio.NewScanner(f)
		sc.Buffer((*bufPtr)[:0], 1024*1024)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 || line[0] == '#' || line[0] == '^' {
				continue
			}
			sp := bytes.IndexByte(line, ' ')
			if sp <= 0 || sp+1 >= len(line) {
				continue
			}
			refNameBytes := line[sp+1:]
			if matchesAnyPrefixBytes(refNameBytes, normPrefixes) {
				allRefs[string(refNameBytes)] = string(line[:sp])
			}
		}
		scanErr := sc.Err()
		packedRefsBufPool.Put(bufPtr)
		_ = f.Close()
		if scanErr != nil {
			return nil, false, nil
		}
	} else if !os.IsNotExist(err) && tracker != nil {
		tracker.trackable = false
	}
	var symRefs map[string]string
	for _, prefix := range normPrefixes {
		root := filepath.Join(commonDir, filepath.FromSlash(prefix))
		rootInfo, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				if tracker != nil {
					tracker.dirChecks = append(tracker.dirChecks, refsDirCheck{path: root, exists: false})
				}
				continue
			}
			return nil, false, nil
		}
		if tracker != nil && rootInfo.IsDir() {
			tracker.dirChecks = append(tracker.dirChecks, refsDirCheck{path: root, exists: true, mtimeNano: rootInfo.ModTime().UnixNano()})
		}
		rootPrefixLen := len(root)
		if walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				if tracker != nil && p != root {
					if fi, ierr := d.Info(); ierr == nil {
						tracker.dirChecks = append(tracker.dirChecks, refsDirCheck{path: p, exists: true, mtimeNano: fi.ModTime().UnixNano()})
					} else {
						tracker.trackable = false
					}
				}
				return nil
			}
			if name := d.Name(); strings.HasSuffix(name, ".lock") {
				return nil
			}
			var refName string
			if len(p) > rootPrefixLen+1 && p[:rootPrefixLen] == root && p[rootPrefixLen] == os.PathSeparator {
				tail := p[rootPrefixLen+1:]
				if os.PathSeparator != '/' {
					tail = filepath.ToSlash(tail)
				}
				refName = prefix + "/" + tail
			} else if p == root {
				refName = prefix
			} else {
				rel, rerr := filepath.Rel(commonDir, p)
				if rerr != nil {
					return rerr
				}
				refName = filepath.ToSlash(rel)
			}
			if tracker != nil && tracker.trackable {
				if len(tracker.fileChecks) >= maxTrackedLooseRefFiles {
					tracker.trackable = false
				} else if fi, ierr := d.Info(); ierr == nil {
					tracker.fileChecks = append(tracker.fileChecks, refsFileCheck{path: p, info: fi, mtimeNano: fi.ModTime().UnixNano(), size: fi.Size()})
				} else {
					tracker.trackable = false
				}
			}
			val, rerr := readSmallFileTrimmed(p)
			if rerr != nil {
				if os.IsNotExist(rerr) {
					return nil
				}
				return rerr
			}
			if val == "" {
				return nil
			}
			if strings.HasPrefix(val, "ref:") {
				target := strings.TrimSpace(strings.TrimPrefix(val, "ref:"))
				if target != "" {
					if symRefs == nil {
						symRefs = make(map[string]string, 2)
					}
					symRefs[refName] = target
				}
				return nil
			}
			allRefs[refName] = val
			return nil
		}); walkErr != nil {
			return nil, false, nil
		}
	}
	if len(symRefs) > 0 {
		for refName, target := range symRefs {
			oid, resolved := resolveLooseOrPackedRefTracked(commonDir, allRefs, target, 5, tracker)
			if !resolved {
				return nil, false, nil
			}
			allRefs[refName] = oid
		}
	}
	return allRefs, true, tracker
}

func computeRefsDigestCommonDir(commonDir string, prefixes []string, trackStats bool) (digest string, ok bool, tracker *refsDigestStatTracker) {
	allRefs, ok, tracker := readRefsByPrefixCommonDir(commonDir, prefixes, trackStats)
	if !ok || len(allRefs) == 0 {
		return "", ok, tracker
	}
	names := make([]string, 0, len(allRefs))
	for k := range allRefs {
		names = append(names, k)
	}
	sort.Strings(names)
	h := sha256.New()
	var scratch [512]byte
	buf := scratch[:0]
	for i, name := range names {
		oid := allRefs[name]
		need := len(name) + 1 + len(oid) + 1
		if len(buf)+need > cap(buf) && len(buf) > 0 {
			_, _ = h.Write(buf)
			buf = buf[:0]
		}
		if i > 0 {
			buf = append(buf, '\n')
		}
		buf = append(buf, name...)
		buf = append(buf, ' ')
		buf = append(buf, oid...)
	}
	if len(buf) > 0 {
		_, _ = h.Write(buf)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:]), true, tracker
}
func resolveLooseOrPackedRefTracked(commonDir string, known map[string]string, refName string, depth int, tracker *refsDigestStatTracker) (string, bool) {
	if depth <= 0 || refName == "" {
		return "", false
	}
	if oid, ok := known[refName]; ok && oid != "" {
		return oid, true
	}
	targetPath := filepath.Join(commonDir, filepath.FromSlash(refName))
	if tracker != nil && tracker.trackable {
		if fi, serr := os.Stat(targetPath); serr == nil && !fi.IsDir() {
			if len(tracker.fileChecks) >= maxTrackedLooseRefFiles {
				tracker.trackable = false
			} else {
				tracker.fileChecks = append(tracker.fileChecks, refsFileCheck{path: targetPath, info: fi, mtimeNano: fi.ModTime().UnixNano(), size: fi.Size()})
			}
		} else {
			tracker.trackable = false
		}
	}
	if val, err := readSmallFileTrimmed(targetPath); err == nil {
		if strings.HasPrefix(val, "ref:") {
			return resolveLooseOrPackedRefTracked(commonDir, known, strings.TrimSpace(strings.TrimPrefix(val, "ref:")), depth-1, tracker)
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
	u, found, ok := readRemoteURLFromCommonDir(commonDir, remoteName)
	return u, ok && found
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
	fastDirtyCacheMu         sync.RWMutex
	fastDirtyCache           = make(map[string]fastDirtyCacheEntry)
	fastDirtyRefreshInFlight = make(map[string]bool)
	fastDirtyColdInFlight    = make(map[string]*fastDirtyColdWaiter)
)

func readHeadBranchFast(gitDir string) (branch string, headRaw string) {
	headRaw, err := readSmallFileTrimmed(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", ""
	}
	if strings.HasPrefix(headRaw, "ref:") {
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
	fastDirtyCacheMu.RLock()
	if ent, hit := fastDirtyCache[cacheKey]; hit {
		age := now.Sub(ent.checkedAt)
		if age < fastDirtyCacheFreshTTL && ent.headRaw == headRaw && ent.indexMTime == indexMTime && ent.indexSize == indexSize {
			dirty = ent.dirty
			fastDirtyCacheMu.RUnlock()
			return branch, dirty, true
		}
	}
	fastDirtyCacheMu.RUnlock()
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
			if len(line) >= 8 && strings.EqualFold(line[:8], "[include") {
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
	if val, err := readSmallFileTrimmed(filepath.Join(commonDir, filepath.FromSlash(refName))); err == nil {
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
	bufPtr := packedRefsBufPool.Get().(*[]byte)
	sc := bufio.NewScanner(f)
	sc.Buffer((*bufPtr)[:0], 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] == '#' || line[0] == '^' {
			continue
		}
		sp := bytes.IndexByte(line, ' ')
		if sp <= 0 || sp+1 >= len(line) {
			continue
		}
		if len(line)-(sp+1) == len(refName) && string(line[sp+1:]) == refName {
			oid := string(line[:sp])
			packedRefsBufPool.Put(bufPtr)
			return oid, "", true
		}
	}
	packedRefsBufPool.Put(bufPtr)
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
	seen := make(map[string]struct{}, 32)
	if f, err := os.Open(filepath.Join(commonDir, "packed-refs")); err == nil {
		bufPtr := packedRefsBufPool.Get().(*[]byte)
		sc := bufio.NewScanner(f)
		sc.Buffer((*bufPtr)[:0], 1024*1024)
		normPrefixLen := len(normPrefix)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 || line[0] == '#' || line[0] == '^' {
				continue
			}
			sp := bytes.IndexByte(line, ' ')
			if sp <= 0 || sp+1 >= len(line) {
				continue
			}
			nameBytes := line[sp+1:]
			if len(nameBytes) >= normPrefixLen && string(nameBytes[:normPrefixLen]) == normPrefix &&
				(len(nameBytes) == normPrefixLen || nameBytes[normPrefixLen] == '/') {
				seen[string(nameBytes)] = struct{}{}
			}
		}
		scanErr := sc.Err()
		packedRefsBufPool.Put(bufPtr)
		_ = f.Close()
		if scanErr != nil {
			return nil, false
		}
	}
	root := filepath.Join(commonDir, filepath.FromSlash(normPrefix))
	if _, err := os.Stat(root); err == nil {
		rootPrefixLen := len(root)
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
			var refName string
			if len(p) > rootPrefixLen+1 && p[:rootPrefixLen] == root && p[rootPrefixLen] == os.PathSeparator {
				tail := p[rootPrefixLen+1:]
				if os.PathSeparator != '/' {
					tail = filepath.ToSlash(tail)
				}
				refName = normPrefix + "/" + tail
			} else if p == root {
				refName = normPrefix
			} else {
				rel, rerr := filepath.Rel(commonDir, p)
				if rerr != nil {
					return rerr
				}
				refName = filepath.ToSlash(rel)
			}
			seen[refName] = struct{}{}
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
