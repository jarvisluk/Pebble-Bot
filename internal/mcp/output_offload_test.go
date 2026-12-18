package mcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMaybeOffloadToolOutputAppliesOnlyToHeavyTools(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	large := strings.Repeat("A", 8000)

	// Non-heavy tool must not be offloaded.
	gotNonHeavy := maybeOffloadToolOutput("send_message", large, ws, defaultOffloadThresholdBytes)
	if gotNonHeavy != large {
		t.Fatalf("expected non-heavy tool output untouched, got len=%d", len(gotNonHeavy))
	}
	if _, err := os.Stat(filepath.Join(ws, ".pebble", "tool-outputs")); !os.IsNotExist(err) {
		t.Fatalf("expected no tool-outputs directory created for non-heavy tool")
	}

	// All heavy tools must offload when above threshold.
	heavyTools := []string{
		"node_exec",
		"node_file",
		"task_read",
		"ripple_read",
		"desktop_task",
		"recall_session",
		"search_history",
		"expand_compact",
		"expand_compacted_block",
	}
	for _, tool := range heavyTools {
		toolWS := t.TempDir()
		payload := "HEAD_MARKER_" + strings.Repeat("x", 7000) + "_TAIL_MARKER"
		got := maybeOffloadToolOutput(tool, payload, toolWS, 0)
		if got == payload {
			t.Fatalf("expected %s output to be offloaded", tool)
		}
		if !strings.HasPrefix(got, "HEAD_MARKER_") {
			t.Fatalf("expected %s preview to preserve head", tool)
		}
		if !strings.HasSuffix(got, "_TAIL_MARKER") {
			t.Fatalf("expected %s preview to preserve tail", tool)
		}
		if !strings.Contains(got, "... [truncated ") || !strings.Contains(got, "full output saved to ") {
			t.Fatalf("expected truncation notice in %s preview, got: %s", tool, got)
		}

		entries, err := os.ReadDir(filepath.Join(toolWS, ".pebble", "tool-outputs"))
		if err != nil {
			t.Fatalf("ReadDir for %s: %v", tool, err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected 1 offloaded file for %s, got %d", tool, len(entries))
		}
		if !strings.HasPrefix(entries[0].Name(), tool+"_") || !strings.HasSuffix(entries[0].Name(), ".txt") {
			t.Fatalf("unexpected offloaded filename for %s: %s", tool, entries[0].Name())
		}
		savedPath := filepath.Join(toolWS, ".pebble", "tool-outputs", entries[0].Name())
		if !strings.Contains(got, savedPath) {
			t.Fatalf("expected preview to reference saved path %s, got: %s", savedPath, got)
		}
		savedBytes, err := os.ReadFile(savedPath)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", savedPath, err)
		}
		if string(savedBytes) != payload {
			t.Fatalf("saved output mismatch for %s: len=%d want=%d", tool, len(savedBytes), len(payload))
		}
	}
}

func TestMaybeOffloadToolOutputBelowThresholdAndFallbacks(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	// Exactly at threshold should NOT offload.
	atThreshold := strings.Repeat("b", defaultOffloadThresholdBytes)
	if got := maybeOffloadToolOutput("node_exec", atThreshold, ws, defaultOffloadThresholdBytes); got != atThreshold {
		t.Fatalf("expected output at threshold not to offload")
	}

	// Empty workspaceDir safely falls back to original output.
	large := strings.Repeat("c", defaultOffloadThresholdBytes+500)
	if got := maybeOffloadToolOutput("node_exec", large, "", defaultOffloadThresholdBytes); got != large {
		t.Fatalf("expected empty workspaceDir fallback to return original output")
	}

	// Unwritable path (file blocking .pebble directory) safely falls back to original output.
	blockedWS := t.TempDir()
	if err := os.WriteFile(filepath.Join(blockedWS, ".pebble"), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	if got := maybeOffloadToolOutput("node_exec", large, blockedWS, defaultOffloadThresholdBytes); got != large {
		t.Fatalf("expected unwritable workspaceDir fallback to return original output")
	}
}

func TestMaybeOffloadToolOutputUTF8BoundarySafety(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	// 4-byte UTF-8 emojis ensure byte slicing must respect rune boundaries.
	payload := strings.Repeat("\U0001F680", 2000) // 8000 bytes
	got := maybeOffloadToolOutput("search_history", payload, ws, defaultOffloadThresholdBytes)
	if got == payload {
		t.Fatalf("expected large UTF-8 payload to offload")
	}
	if !utf8.ValidString(got) {
		t.Fatalf("offloaded preview contains invalid UTF-8")
	}
}

func TestServerCallToolOffloadsHeavySuccessOnly(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	largeText := "BEGIN_" + strings.Repeat("Z", 7500) + "_END"

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/compaction-blocks/cmp_big/expand":
			_, _ = w.Write([]byte(`{"blockId":"cmp_big","mode":"inline","messages":[{"role":"user","text":"` + largeText + `"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/ops/compaction-blocks/cmp_err/expand":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"` + largeText + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"expand_compact","arguments":{"blockId":"cmp_big","mode":"inline"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"expand_compact","arguments":{"blockId":"cmp_err","mode":"inline"}}}`,
		"",
	}, "\n")

	var out bytes.Buffer
	srv := NewServerWithOptions(ServerOptions{HubURL: api.URL, SelfBotID: "ops", Cwd: ws, Toolset: ToolsetCore})
	if err := srv.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	byID, _ := responsesByID(t, out.String())

	// Success response should be offloaded.
	if strings.Contains(byID["1"], `"isError":true`) {
		t.Fatalf("expected call 1 to succeed, got: %s", byID["1"])
	}
	if !strings.Contains(byID["1"], "full output saved to ") || !strings.Contains(byID["1"], ".pebble/tool-outputs/expand_compact_") {
		t.Fatalf("expected call 1 to be offloaded to .pebble/tool-outputs, got: %s", byID["1"])
	}

	// Error response must NOT be offloaded.
	if !strings.Contains(byID["2"], `"isError":true`) {
		t.Fatalf("expected call 2 to return isError=true, got: %s", byID["2"])
	}
	if strings.Contains(byID["2"], "full output saved to ") {
		t.Fatalf("expected error response not to be offloaded, got: %s", byID["2"])
	}
}
