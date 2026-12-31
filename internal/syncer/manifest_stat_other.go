//go:build !darwin && !freebsd && !netbsd && !openbsd && !linux

package syncer

import (
	"io/fs"
	"os"
)

func lstatWalkEntry(absPath string, d fs.DirEntry) (isRegular bool, isSymlink bool, isExec bool, size int64, mtimeUnix int64, err error) {
	var fi fs.FileInfo
	if d != nil {
		fi, err = d.Info()
	} else {
		fi, err = os.Lstat(absPath)
	}
	if err != nil {
		return false, false, false, 0, 0, err
	}
	mode := fi.Mode()
	return mode.IsRegular(), mode&os.ModeSymlink != 0, mode&0o111 != 0, fi.Size(), fi.ModTime().Unix(), nil
}

func lstatDirMTimeNano(absPath string) (mtimeNano int64, isDir bool, err error) {
	fi, err := os.Lstat(absPath)
	if err != nil {
		return 0, false, err
	}
	if !fi.IsDir() {
		return 0, false, nil
	}
	return fi.ModTime().UnixNano(), true, nil
}
