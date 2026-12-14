//go:build darwin && cgo

package desktop

import "testing"

func TestNativeClipboardSupportedAndChangeCount(t *testing.T) {
	if !NativeClipboardSupported() {
		t.Fatal("expected NativeClipboardSupported to be true on darwin+cgo")
	}
	if cc, ok := NativeClipboardChangeCount(); ok && cc < 0 {
		t.Fatalf("expected non-negative changeCount, got %d", cc)
	}
}
