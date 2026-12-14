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
	eng.srDenied = true
	eng.srChecked = time.Now()
	eng.permMu.Unlock()

	resp, err := ListPermissions(context.Background())
	if err != nil {
		t.Fatalf("ListPermissions() error = %v", err)
	}
	if resp == nil || len(resp.Items) == 0 {
		t.Fatalf("expected non-empty ListPermissions list, got %+v", resp)
	}

	resp, err = eng.Permissions(context.Background())
	if err != nil {
		t.Fatalf("Permissions() error = %v", err)
	}
	if resp == nil || len(resp.Items) == 0 {
		t.Fatalf("expected non-empty permissions list, got %+v", resp)
	}
	eng.permMu.Lock()
	cleared := !eng.srDenied && eng.srChecked.IsZero()
	eng.permMu.Unlock()
	if !cleared {
		t.Fatalf("expected Permissions() to clear cached srDenied/srChecked")
	}

	var hasSR bool
	for _, it := range resp.Items {
		if it.ID == "screen_recording" {
			hasSR = true
		}
		if runtime.GOOS == "darwin" && it.ID == "input_monitoring" {
			t.Fatalf("did not expect redundant input_monitoring in darwin permissions list")
		}
		switch it.Status {
		case "granted", "denied", "not_determined", "unsupported":
		default:
			t.Fatalf("unexpected permission status %q for %q", it.Status, it.ID)
		}
	}
	if !hasSR {
		t.Fatalf("expected screen_recording in permissions list")
	}

	var probeBuf bytes.Buffer
	if code := RunPermissionProbe(&probeBuf); code != 0 || probeBuf.Len() == 0 {
		t.Fatalf("RunPermissionProbe() code=%d out=%q", code, probeBuf.String())
	}

	if _, err := eng.RequestPermission(context.Background(), "nonexistent_perm", false); err == nil {
		t.Fatalf("expected error for unknown permission id")
	}
	if _, err := RequestSystemPermission(context.Background(), "nonexistent_perm", false); err == nil {
		t.Fatalf("expected error for unknown standalone permission id")
	}
}
