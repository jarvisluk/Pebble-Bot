//go:build !darwin || !cgo

package desktop

func NativeCursorShapeSupported() bool { return false }
func NativeCursorShape() (string, bool) {
	return "", false
}
