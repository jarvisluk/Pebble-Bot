package desktop

import (
	"context"
	"io"
	"runtime"
	"strings"
	"time"
)

type PermissionItem struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Status          string `json:"status"`
	CanPrompt       bool   `json:"canPrompt"`
	CanOpenSettings bool   `json:"canOpenSettings"`
	NeedsRestart    bool   `json:"needsRestart,omitempty"`
}

type PermissionsResponse struct {
	Target       string           `json:"target,omitempty"`
	Platform     string           `json:"platform"`
	Items        []PermissionItem `json:"items"`
	NeedsRestart bool             `json:"needsRestart,omitempty"`
	Translocated bool             `json:"translocated,omitempty"`
	BundlePath   string           `json:"bundlePath,omitempty"`
}

type PermissionRequestOptions struct {
	ID           string
	OpenSettings bool
	Reset        bool
}

type PermissionRequestResult struct {
	OK             bool             `json:"ok"`
	Prompted       bool             `json:"prompted,omitempty"`
	OpenedSettings bool             `json:"openedSettings,omitempty"`
	Reset          bool             `json:"reset,omitempty"`
	NeedsRestart   bool             `json:"needsRestart,omitempty"`
	Item           PermissionItem   `json:"item"`
	Items          []PermissionItem `json:"items"`
}

func (e *Engine) resetPermissionCache() {
	invalidateAccessibilityCache()
	invalidatePermissionProbeCache()
	if e == nil {
		return
	}
	e.permMu.Lock()
	e.srDenied = false
	e.srChecked = time.Time{}
	e.permMu.Unlock()
}

func ListPermissions(ctx context.Context) (*PermissionsResponse, error) {
	invalidateAccessibilityCache()
	resp := platformPermissionsResponse(ctx)
	if resp == nil {
		resp = &PermissionsResponse{}
	}
	if resp.Platform == "" {
		resp.Platform = runtime.GOOS
	}
	if resp.Items == nil {
		resp.Items = []PermissionItem{}
	}
	for _, it := range resp.Items {
		if it.NeedsRestart {
			resp.NeedsRestart = true
			break
		}
	}
	return resp, nil
}

func RequestSystemPermission(ctx context.Context, id string, openSettings bool) (*PermissionRequestResult, error) {
	return RequestSystemPermissionWithOptions(ctx, PermissionRequestOptions{
		ID:           id,
		OpenSettings: openSettings,
	})
}

func RequestSystemPermissionWithOptions(ctx context.Context, opts PermissionRequestOptions) (*PermissionRequestResult, error) {
	invalidateAccessibilityCache()
	invalidatePermissionProbeCache()
	opts.ID = strings.TrimSpace(opts.ID)
	res, err := requestPlatformPermission(ctx, opts)
	invalidateAccessibilityCache()
	invalidatePermissionProbeCache()
	if err != nil {
		return nil, err
	}
	if res != nil {
		if res.Items == nil {
			res.Items = []PermissionItem{}
		}
		for _, it := range res.Items {
			if it.NeedsRestart {
				res.NeedsRestart = true
				break
			}
		}
	}
	return res, nil
}

func RunPermissionProbe(out io.Writer) int {
	return runPlatformPermissionProbe(out)
}

func (e *Engine) Permissions(ctx context.Context) (*PermissionsResponse, error) {
	if e != nil {
		e.resetPermissionCache()
	}
	return ListPermissions(ctx)
}

func (e *Engine) RequestPermission(ctx context.Context, id string, openSettings bool) (*PermissionRequestResult, error) {
	return e.RequestPermissionWithOptions(ctx, PermissionRequestOptions{
		ID:           id,
		OpenSettings: openSettings,
	})
}

func (e *Engine) RequestPermissionWithOptions(ctx context.Context, opts PermissionRequestOptions) (*PermissionRequestResult, error) {
	if e != nil {
		e.resetPermissionCache()
	}
	res, err := RequestSystemPermissionWithOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	if e != nil {
		e.resetPermissionCache()
	}
	return res, nil
}
