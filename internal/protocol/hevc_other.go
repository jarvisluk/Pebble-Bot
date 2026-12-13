//go:build (!darwin || !cgo) && !linux

package protocol

func hostSupportsDesktopWSHEVC() bool {
	return false
}
