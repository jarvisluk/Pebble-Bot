//go:build !darwin && !linux

package update

import "errors"

var errCloneUnsupported = errors.New("clonefile unsupported on this platform")

func cloneFileOrDir(src, dst string) error {
	return errCloneUnsupported
}

func isDirWritableFast(dir string) (bool, bool) {
	return false, false
}
