//go:build !darwin || !cgo

package desktop

func NativeClipboardSupported() bool                            { return false }
func NativeClipboardChangeCount() (int64, bool)                 { return 0, false }
func NativeClipboardGetText(maxBytes int) (string, bool, error) { return "", false, nil }
func NativeClipboardSetText(text string) (bool, error)          { return false, nil }
