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
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", "", false
	}

	if isBareGitDir(abs) {
		c := resolveCommonDirFast(abs)
		return abs, c, true
	}

	cur := abs
	for {
		dotGit := filepath.Join(cur, ".git")
		fi, serr := os.Stat(dotGit)
		if serr == nil {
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
			if !filepath.IsAbs(target) {
				target = filepath.Join(cur, target)
			}
			target = filepath.Clean(target)
			if !hasGitHeadAndRefs(target) {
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
		if p != "" {
			normPrefixes = append(normPrefixes, p)
		}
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
		sc := bufio.NewScanner(f)
		buf := make([]byte, 0, 16*1024)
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
			if matchesPrefix(refName) {
				allRefs[refName] = oid
			}
		}
		_ = f.Close()
		if sc.Err() != nil {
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
		walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if strings.HasSuffix(name, ".lock") {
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
				if target != "" {
					symRefs[refName] = target
				}
				return nil
			}
			allRefs[refName] = val
			return nil
		})
		if walkErr != nil {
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
		if i > 0 {
			sb.WriteByte('\n')
		}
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
	raw, err := os.ReadFile(filepath.Join(commonDir, filepath.FromSlash(refName)))
	if err == nil {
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

	targetHeader := `[remote "` + remoteName + `"]`
	inSection := false
	sc := bufio.NewScanner(f)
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
	fastDirtyCacheTTL     = 5 * time.Second
	fastDirtyCacheMaxSize = 256
)

type fastDirtyCacheEntry struct {
	dirty      bool
	checkedAt  time.Time
	headRaw    string
	indexMTime int64
	indexSize  int64
}

var (
	fastDirtyCacheMu sync.Mutex
	fastDirtyCache   = make(map[string]fastDirtyCacheEntry)
)

func readHeadBranchFast(gitDir string) (branch string, headRaw string) {
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", ""
	}
	headRaw = strings.TrimSpace(string(raw))
	if strings.HasPrefix(headRaw, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(headRaw, "ref:"))
		if strings.HasPrefix(ref, "refs/heads/") {
			return strings.TrimPrefix(ref, "refs/heads/"), headRaw
		}
		return ref, headRaw
	}
	return "", headRaw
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

	var indexMTime, indexSize int64
	if fi, err := os.Stat(filepath.Join(gitDir, "index")); err == nil {
		indexMTime = fi.ModTime().UnixNano()
		indexSize = fi.Size()
	}

	cacheKey := filepath.Clean(cleanDir)
	now := time.Now()
	fastDirtyCacheMu.Lock()
	if ent, hit := fastDirtyCache[cacheKey]; hit &&
		now.Sub(ent.checkedAt) < fastDirtyCacheTTL &&
		ent.headRaw == headRaw &&
		ent.indexMTime == indexMTime &&
		ent.indexSize == indexSize {
		dirty = ent.dirty
		fastDirtyCacheMu.Unlock()
		return branch, dirty, true
	}
	fastDirtyCacheMu.Unlock()

	if st, err := runGitReadOnly(ctx, cleanDir, "status", "--porcelain", "--untracked-files=normal"); err == nil {
		dirty = strings.TrimSpace(st) != ""
		fastDirtyCacheMu.Lock()
		if len(fastDirtyCache) >= fastDirtyCacheMaxSize {
			clear(fastDirtyCache)
		}
		fastDirtyCache[cacheKey] = fastDirtyCacheEntry{
			dirty:      dirty,
			checkedAt:  time.Now(),
			headRaw:    headRaw,
			indexMTime: indexMTime,
			indexSize:  indexSize,
		}
		fastDirtyCacheMu.Unlock()
	}
	return branch, dirty, true
}
