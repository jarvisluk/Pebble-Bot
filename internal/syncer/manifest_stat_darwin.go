//go:build darwin || freebsd || netbsd || openbsd

package syncer

import (
	"io/fs"
	"syscall"
)

func lstatWalkEntry(absPath string, _ fs.DirEntry) (isRegular bool, isSymlink bool, isExec bool, size int64, mtimeUnix int64, err error) {
	var st syscall.Stat_t
	if err = syscall.Lstat(absPath, &st); err != nil {
		return false, false, false, 0, 0, err
	}
	ft := st.Mode & syscall.S_IFMT
	return ft == syscall.S_IFREG, ft == syscall.S_IFLNK, st.Mode&0o111 != 0, st.Size, int64(st.Mtimespec.Sec), nil
}

func lstatDirMTimeNano(absPath string) (mtimeNano int64, isDir bool, err error) {
	var st syscall.Stat_t
	if err = syscall.Lstat(absPath, &st); err != nil {
		return 0, false, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return 0, false, nil
	}
	return st.Mtimespec.Nano(), true, nil
}
