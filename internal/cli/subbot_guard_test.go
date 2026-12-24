package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSubBotTaskPreflightGuards(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PEBBLE_TASK_ID", "tsk_sub_1")
	t.Setenv("PEBBLE_BOT_ID", "forge")
	t.Setenv("PEBBLE_URL", srv.URL)
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_test_token")

	cases := [][]string{
		{"session", "rotate"},
		{"session", "reset"},
		{"bot", "bootstrap"},
		{"update", "apply"},
	}

	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := runCommand(context.Background(), args, t.TempDir(), &out, &errBuf)
			if code == 0 {
				t.Fatalf("expected non-zero exit code for %v with PEBBLE_TASK_ID set (stdout=%q stderr=%q)", args, out.String(), errBuf.String())
			}
			if !strings.Contains(errBuf.String(), "sub-bot task") {
				t.Fatalf("expected sub-bot task error for %v, got stderr=%q", args, errBuf.String())
			}
		})
	}

	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP requests when PEBBLE_TASK_ID is set, got %d", got)
	}
}
