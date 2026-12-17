package desktop

import (
	"bytes"
	"context"
	"runtime"
	"testing"
	"time"
)

func TestEnginePermissionsListAndUnknownRequest(t *testing.T) {
	t.Parallel()
	eng := NewEngine()
	defer eng.Close()
	eng.permMu.Lock()
	eng.srDenied, eng.srChecked = true, time.Now()
	eng.permMu.Unlock()
	resp, err := ListPermissions(context.Background())
	tbFailIf(t, err != nil, "ListPermissions() error = %v", err)
	tbFailIf(t, resp == nil || len(resp.Items) == 0, "expected non-empty ListPermissions list, got %+v", resp)
	resp, err = eng.Permissions(context.Background())
	tbFailIf(t, err != nil, "Permissions() error = %v", err)
	tbFailIf(t, resp == nil || len(resp.Items) == 0, "expected non-empty permissions list, got %+v", resp)
	eng.permMu.Lock()
	preserved := eng.srDenied && !eng.srChecked.IsZero()
	eng.permMu.Unlock()
	tbFailIf(t, !preserved, "expected Permissions() to preserve cached srDenied/srChecked")
	eng.resetPermissionCache()
	eng.permMu.Lock()
	cleared := !eng.srDenied && eng.srChecked.IsZero()
	eng.permMu.Unlock()
	tbFailIf(t, !cleared, "expected resetPermissionCache() to clear cached srDenied/srChecked")
	var hasSR bool
	for _, it := range resp.Items {
		tbIf(it.ID == "screen_recording", func() { hasSR = true })
		tbFailIf(t, runtime.GOOS == "darwin" && it.ID == "input_monitoring", "did not expect redundant input_monitoring in darwin permissions list")
		switch it.Status {
		case "granted", "denied", "not_determined", "unsupported":
		default:
			t.Fatalf("unexpected permission status %q for %q", it.Status, it.ID)
		}
	}
	tbFailIf(t, !hasSR, "expected screen_recording in permissions list")
	var probeBuf bytes.Buffer
	if code := RunPermissionProbe(&probeBuf); code != 0 || probeBuf.Len() == 0 {
		t.Fatalf("RunPermissionProbe() code=%d out=%q", code, probeBuf.String())
	}
	tbFailIf(t, tbDrop1(eng.RequestPermission(context.Background(), "nonexistent_perm", false)) == nil, "expected error for unknown permission id")
	tbFailIf(t, tbDrop1(RequestSystemPermission(context.Background(), "nonexistent_perm", false)) == nil, "expected error for unknown standalone permission id")
}
