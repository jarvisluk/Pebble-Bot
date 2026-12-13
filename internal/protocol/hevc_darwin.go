//go:build darwin && cgo

package protocol

func hostSupportsDesktopWSHEVC() bool {
	return true
}
