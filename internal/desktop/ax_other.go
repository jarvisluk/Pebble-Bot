//go:build (!darwin || !cgo) && !linux && !windows

package desktop

import (
	"context"
	"fmt"
	"runtime"
)

func axUnsupportedErr() error {
	return fmt.Errorf("native AX desktop automation is not yet implemented on %s", runtime.GOOS)
}
func platformAXListApps(_ context.Context) ([]AXAppInfo, error) { return nil, axUnsupportedErr() }
func platformAXListWindows(_ context.Context, _ string) ([]AXWindowInfo, error) {
	return nil, axUnsupportedErr()
}
func platformAXSnapshotTree(_ context.Context, _ AXSnapshotOptions) (*AXNode, string, int, uint32, error) {
	return nil, "", 0, 0, axUnsupportedErr()
}
func platformAXPerformAction(_ context.Context, _ int, _ []int, _ string) error {
	return axUnsupportedErr()
}
func platformAXSetValue(_ context.Context, _ int, _ []int, _ string) error { return axUnsupportedErr() }
func platformAXFocusElement(_ context.Context, _ int, _ []int) error       { return axUnsupportedErr() }
func platformAXClickPoint(_ context.Context, _, _ float64, _ int) error    { return axUnsupportedErr() }
func platformAXTypeText(_ context.Context, _ string) error                 { return axUnsupportedErr() }
func platformAXPressKey(_ context.Context, _ string) error                 { return axUnsupportedErr() }
func platformAXScrollPoint(_ context.Context, _, _ float64, _, _ int) error {
	return axUnsupportedErr()
}
func platformAXLaunchApp(_ context.Context, _ string, _ int) error { return axUnsupportedErr() }
func platformAXCloseApp(_ context.Context, _ string) error         { return axUnsupportedErr() }
func platformAXScreenshot(_ context.Context, _ string, _ uint32, _ string) (*AXScreenshotResult, error) {
	return nil, axUnsupportedErr()
}
