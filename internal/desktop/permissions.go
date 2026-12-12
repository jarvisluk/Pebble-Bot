package desktop

import (
	"context"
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
}

type PermissionsResponse struct {
	Target   string           `json:"target,omitempty"`
	Platform string           `json:"platform"`
	Items    []PermissionItem `json:"items"`
}

type PermissionRequestResult struct {
	OK             bool             `json:"ok"`
	Prompted       bool             `json:"prompted,omitempty"`
	OpenedSettings bool             `json:"openedSettings,omitempty"`
	Item           PermissionItem   `json:"item"`
	Items          []PermissionItem `json:"items"`
}

func (e *Engine) resetPermissionCache() {
	invalidateAccessibilityCache()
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
	items := platformPermissions(ctx)
	if items == nil {
		items = []PermissionItem{}
	}
	return &PermissionsResponse{
		Platform: runtime.GOOS,
		Items:    items,
	}, nil
}

func RequestSystemPermission(ctx context.Context, id string, openSettings bool) (*PermissionRequestResult, error) {
	invalidateAccessibilityCache()
	id = strings.TrimSpace(id)
	res, err := requestPlatformPermission(ctx, id, openSettings)
	invalidateAccessibilityCache()
	if err != nil {
		return nil, err
	}
	if res != nil && res.Items == nil {
		res.Items = []PermissionItem{}
	}
	return res, nil
}

func (e *Engine) Permissions(ctx context.Context) (*PermissionsResponse, error) {
	if e != nil {
		e.resetPermissionCache()
	}
	return ListPermissions(ctx)
}

func (e *Engine) RequestPermission(ctx context.Context, id string, openSettings bool) (*PermissionRequestResult, error) {
	if e != nil {
		e.resetPermissionCache()
	}
	res, err := RequestSystemPermission(ctx, id, openSettings)
	if err != nil {
		return nil, err
	}
	if e != nil {
		e.resetPermissionCache()
	}
	return res, nil
}
