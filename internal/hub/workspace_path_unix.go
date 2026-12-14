//go:build darwin || freebsd || netbsd || openbsd

package hub

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

type cachedRealRoot struct {
	real      string
	dev       uint64
	ino       uint64
	mtimeNano int64
	isSymlink bool
	targetDev uint64
	targetIno uint64
}

var workspaceRootRealCache sync.Map

func statMtimeNano(st *syscall.Stat_t) int64 {
	return st.Mtimespec.Nano()
}

func resolveCachedRootReal(rootPath string) (string, bool) {
	var lst syscall.Stat_t
	if err := syscall.Lstat(rootPath, &lst); err != nil {
		workspaceRootRealCache.Delete(rootPath)
		return "", false
	}
	isSym := (lst.Mode & syscall.S_IFMT) == syscall.S_IFLNK
	var tst syscall.Stat_t
	if isSym {
		if err := syscall.Stat(rootPath, &tst); err != nil {
			workspaceRootRealCache.Delete(rootPath)
			return "", false
		}
	}
	if v, ok := workspaceRootRealCache.Load(rootPath); ok {
		entry := v.(*cachedRealRoot)
		if entry.dev == uint64(lst.Dev) &&
			entry.ino == uint64(lst.Ino) &&
			entry.mtimeNano == statMtimeNano(&lst) &&
			entry.isSymlink == isSym &&
			(!isSym || (entry.targetDev == uint64(tst.Dev) && entry.targetIno == uint64(tst.Ino))) {
			return entry.real, true
		}
	}
	real, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		workspaceRootRealCache.Delete(rootPath)
		return "", false
	}
	workspaceRootRealCache.Store(rootPath, &cachedRealRoot{
		real:      real,
		dev:       uint64(lst.Dev),
		ino:       uint64(lst.Ino),
		mtimeNano: statMtimeNano(&lst),
		isSymlink: isSym,
		targetDev: uint64(tst.Dev),
		targetIno: uint64(tst.Ino),
	})
	return real, true
}

// resolveRelFast verifies every segment of relSlash under an already-resolved rootReal
// using syscall.Lstat. Returns (resolved, ok, err):
//   - ok=true: every segment exists and is not a symlink; resolved is exact canonical path.
//   - err==ErrWorkspaceNotFound: a segment does not exist.
//   - ok=false, err==nil: encountered a symlink or unexpected stat error; caller should fall back to EvalSymlinks.
func resolveRelFast(rootReal, relSlash string) (string, bool, error) {
	if relSlash == "" {
		return rootReal, true, nil
	}
	full := rootReal + "/" + relSlash
	baseLen := len(rootReal)
	var st syscall.Stat_t
	for i := 0; i < len(relSlash); {
		slash := strings.IndexByte(relSlash[i:], '/')
		var end int
		if slash < 0 {
			end = len(relSlash)
		} else {
			end = i + slash
		}
		segPath := full[:baseLen+1+end]
		if err := syscall.Lstat(segPath, &st); err != nil {
			if err == syscall.ENOENT || err == syscall.ENOTDIR {
				return "", false, ErrWorkspaceNotFound
			}
			return "", false, nil
		}
		if (st.Mode & syscall.S_IFMT) == syscall.S_IFLNK {
			return "", false, nil
		}
		if slash < 0 {
			break
		}
		i = end + 1
	}
	return full, true, nil
}

var _ = os.ErrNotExist
