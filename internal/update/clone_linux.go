//go:build linux

package update

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

var errCloneUnsupported = errors.New("clonefile unsupported on this platform")

func cloneFileOrDir(src, dst string) error {
	return errCloneUnsupported
}

func isDirWritableFast(dir string) (bool, bool) {
	if os.Geteuid() == 0 {
		return false, false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false, true
	}
	return unix.Access(dir, unix.W_OK) == nil, true
}
