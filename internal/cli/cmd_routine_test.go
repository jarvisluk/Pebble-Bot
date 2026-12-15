package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestRoutineCLICreateUpsertUpdateFlags(t *testing.T) {
	type capturedReq struct {
		Method, Path, Query string
		Body                map[string]any
	}
	var mu sync.Mutex
	var reqs []capturedReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		reqs = append(reqs, capturedReq{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"r1","ok":true}`))
	}))
	defer srv.Close()
	t.Setenv("PEBBLE_URL", srv.URL)
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_API_TOKEN", "tok-test")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	var out, errBuf bytes.Buffer
	code := runCommand(context.Background(), []string{"routine", "create", "--id", "disk-watch", "--name", "Disk Watch", "--every-minutes", "10", "--run-at", "2026-12-13 02:30", "--timezone", "Asia/Shanghai", "--watch-command", "df -h", "--watch-timeout-sec", "45", "--permission-mode", "plan", "--target-device", "predator-a0c1", "--failover-policy", "primary_only", "--on-error", "triage", "--env-refs", "SILICONFLOW_API_KEY,vlt_abcdef12", "--harness", "codex", "--model", "o3", "--prompt", "check disk"}, t.TempDir(), &out, &errBuf)
	tbLazyF(t, code != 0, "routine create failed: code=%d stderr=%s", func() []any { return []any{code, errBuf.String()} })
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"routine", "upsert", "--name", "Once Reminder", "--run-at", "2026-12-13T02:30:00+08:00", "--timezone", "Asia/Shanghai", "--watch-command", "echo check", "--watch-timeout-sec", "20", "--harness", "claude", "--model", "claude-sonnet-4-5", "--prompt", "remind"}, t.TempDir(), &out, &errBuf)
	tbLazyF(t, code != 0, "routine upsert failed: code=%d stderr=%s", func() []any { return []any{code, errBuf.String()} })
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"routine", "update", "--id", "disk-watch", "--timezone", "UTC", "--watch-command", "uptime", "--watch-timeout-sec", "60", "--run-at", "2026-12-14 09:00", "--target-device", "", "--failover-policy", "auto", "--harness", "", "--model", "", "--clear-webhook-secret", "--enabled=false"}, t.TempDir(), &out, &errBuf)
	tbLazyF(t, code != 0, "routine update failed: code=%d stderr=%s", func() []any { return []any{code, errBuf.String()} })
	out.Reset()
	errBuf.Reset()
	code = runCommand(context.Background(), []string{"routine", "update", "--id", "disk-watch"}, t.TempDir(), &out, &errBuf)
	tbLazyF(t, code == 0 || !strings.Contains(errBuf.String(), "at least one field flag"), "expected error on empty routine update, got code=%d stderr=%s", func() []any { return []any{code, errBuf.String()} })
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(reqs) != 3, "expected 3 captured HTTP requests, got %d", len(reqs))
	r0 := reqs[0]
	tbFailIf(t, r0.Method != http.MethodPost || r0.Path != "/api/bots/ops/routines" || r0.Query != "", "unexpected create request: %+v", r0)
	tbFailIf(t, r0.Body["runAt"] != "2026-12-13 02:30" || r0.Body["timezone"] != "Asia/Shanghai" || r0.Body["watchCommand"] != "df -h" || r0.Body["watchTimeoutSec"] != float64(45) || r0.Body["permissionMode"] != "plan" || r0.Body["targetDevice"] != "predator-a0c1" || r0.Body["failoverPolicy"] != "primary_only" || r0.Body["onError"] != "triage" || r0.Body["harness"] != "codex" || r0.Body["model"] != "o3", "unexpected create payload: %+v", r0.Body)
	if envRefsRaw, ok := r0.Body["envRefs"].([]any); !ok || len(envRefsRaw) != 2 || envRefsRaw[0] != "SILICONFLOW_API_KEY" || envRefsRaw[1] != "vlt_abcdef12" {
		t.Fatalf("unexpected create envRefs payload: %+v", r0.Body["envRefs"])
	}
	r1 := reqs[1]
	tbFailIf(t, r1.Method != http.MethodPost || r1.Path != "/api/bots/ops/routines" || r1.Query != "upsert=1", "unexpected upsert request: %+v", r1)
	tbFailIf(t, r1.Body["runAt"] != "2026-12-13T02:30:00+08:00" || r1.Body["timezone"] != "Asia/Shanghai" || r1.Body["watchCommand"] != "echo check" || r1.Body["watchTimeoutSec"] != float64(20) || r1.Body["harness"] != "claude" || r1.Body["model"] != "claude-sonnet-4-5", "unexpected upsert payload: %+v", r1.Body)
	r2 := reqs[2]
	tbFailIf(t, r2.Method != http.MethodPatch || r2.Path != "/api/bots/ops/routines/disk-watch", "unexpected update request: %+v", r2)
	tbFailIf(t, r2.Body["timezone"] != "UTC" || r2.Body["watchCommand"] != "uptime" || r2.Body["watchTimeoutSec"] != float64(60) || r2.Body["runAt"] != "2026-12-14 09:00" || r2.Body["targetDevice"] != "" || r2.Body["failoverPolicy"] != "auto" || r2.Body["harness"] != "" || r2.Body["model"] != "" || r2.Body["clearWebhookSecret"] != true || r2.Body["enabled"] != false, "unexpected update payload: %+v", r2.Body)
	if _, hasID := r2.Body["id"]; hasID {
		t.Fatalf("update PATCH payload should not include id field: %+v", r2.Body)
	}
}
