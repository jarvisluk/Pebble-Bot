//go:build !darwin || !cgo

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strings"
)

func invalidatePermissionProbeCache() {}

func nativeScreenRecordingGranted() (granted bool, supported bool) {
	return false, false
}

func runPlatformPermissionProbe(out io.Writer) int {
	_ = json.NewEncoder(out).Encode(map[string]any{
		"screenRecording": false,
		"accessibility":   false,
		"automation":      -1744,
	})
	return 0
}

func platformPermissions(_ context.Context) []PermissionItem {
	return []PermissionItem{
		{
			ID:              "screen_recording",
			Name:            "Screen Recording",
			Description:     "Capture this device's desktop screen for live remote desktop preview.",
			Status:          "unsupported",
			CanPrompt:       false,
			CanOpenSettings: false,
		},
		{
			ID:              "accessibility",
			Name:            "Accessibility",
			Description:     "Control mouse, scroll, keyboard shortcuts, and desktop windows remotely.",
			Status:          "unsupported",
			CanPrompt:       false,
			CanOpenSettings: false,
		},
	}
}

func platformPermissionsResponse(ctx context.Context) *PermissionsResponse {
	return &PermissionsResponse{
		Platform: runtime.GOOS,
		Items:    platformPermissions(ctx),
	}
}

func requestPlatformPermission(ctx context.Context, opts PermissionRequestOptions) (*PermissionRequestResult, error) {
	id := strings.TrimSpace(opts.ID)
	items := platformPermissions(ctx)
	if strings.EqualFold(id, "all") {
		return &PermissionRequestResult{
			OK:    false,
			Items: items,
		}, nil
	}
	for _, it := range items {
		if strings.EqualFold(it.ID, id) {
			return &PermissionRequestResult{
				OK:    false,
				Item:  it,
				Items: items,
			}, nil
		}
	}
	return nil, fmt.Errorf("unknown permission id %q", id)
}
