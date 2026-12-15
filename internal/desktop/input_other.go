//go:build !darwin || !cgo

package desktop

import (
	"context"
	"errors"
	"runtime"
)

func invalidateAccessibilityCache()                               {}
func focusedElementEditableNative(_ context.Context) (bool, bool) { return false, false }
func injectMacOSNativeInput(ctx context.Context, ev UnifiedInput) error {
	if runtime.GOOS == "darwin" {
		return injectMacOSInput(ctx, ev)
	}
	return errors.New("native macOS input unavailable on this platform")
}
