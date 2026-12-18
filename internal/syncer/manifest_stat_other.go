//go:build !darwin && !freebsd && !netbsd && !openbsd && !linux

package syncer

import (
	"io/fs"
	"os"
)

func lstatWalkEntry(_ string, d fs.DirEntry) (isRegular bool, isSymlink bool, size int64, mtimeUnix int64, err error) {
	fi, err := d.Info()
	if err != nil {
		return false, false, 0, 0, err
	}
	mode := fi.Mode()
	return mode.IsRegular(), mode&os.ModeSymlink != 0, fi.Size(), fi.ModTime().Unix(), nil
}
