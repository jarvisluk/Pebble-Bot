//go:build darwin

package update

import (
	"os"

	"golang.org/x/sys/unix"
)

// cloneFileOrDir uses APFS clonefile(2) for zero-copy instant staging of a file
// or an entire .app bundle directory on the same APFS volume.
func cloneFileOrDir(src, dst string) error {
	return unix.Clonefile(src, dst, 0)
}

// isDirWritableFast checks directory writability via access(2) without creating
// and unlinking a probe file on every call. Root falls back to the probe check
// because access(W_OK) can succeed on read-only mounts for euid 0.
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
