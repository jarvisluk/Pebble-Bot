package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimePreflightBootstrapAndWorkloadsHTTP(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "echo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "admin-tok"},
		Bots: []config.BotConfig{{
			ID:           "echo",
			Name:         "Echo",
			Harness:      "claude",
			Workspace:    ws,
			RequiresBins: []string{"sh", "definitely_missing_bin_pebble_xyz"},
			SetupCommand: "printf ready > .bootstrapped",
			Schedules: []config.ScheduleConfig{{
				ID:           "digest",
				Name:         "Live Digest",
				EveryMinutes: 15,
				Prompt:       "summarize",
				WorkloadKey:  "live-rec",
				RequiresBins: []string{"sh"},
			}},
		}},
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "claude"})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := NewHTTPServer(h, cfg.HTTP)
	defer func() { _ = s.Shutdown(t.Context()) }()
	ts := httptest.NewServer(s.srv.Handler)
	defer ts.Close()

	doJSON := func(method, path, tok string, body any) (*http.Response, map[string]any) {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "echo"})
	defer h.RevokeScopedToken(scopedTok)

	resp, out := doJSON(http.MethodGet, "/api/bots/echo/preflight", scopedTok, nil)
	if resp.StatusCode != http.StatusOK || out["ready"] != false {
		t.Fatalf("expected bot preflight ready=false, got status=%d body=%v", resp.StatusCode, out)
	}

	resp, out = doJSON(http.MethodPost, "/api/bots/echo/bootstrap", scopedTok, map[string]any{"force": true})
	if resp.StatusCode != http.StatusOK || out["ran"] != true {
		t.Fatalf("expected bot bootstrap ran=true, got status=%d body=%v", resp.StatusCode, out)
	}
	if _, err := os.Stat(filepath.Join(ws, ".bootstrapped")); err != nil {
		t.Fatalf("expected .bootstrapped marker file: %v", err)
	}

	resp, out = doJSON(http.MethodPost, "/api/workloads/claim", scopedTok, map[string]any{
		"key":     "live-rec",
		"ttlSec":  300,
		"summary": "recording stream",
	})
	if resp.StatusCode != http.StatusOK || out["key"] != "live-rec" || out["botId"] != "echo" {
		t.Fatalf("expected workload claim ok, got status=%d body=%v", resp.StatusCode, out)
	}

	resp, out = doJSON(http.MethodGet, "/api/bots/echo/routines", "admin-tok", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected routines list 200, got %d", resp.StatusCode)
	}
	routines, _ := out["routines"].([]any)
	if len(routines) != 1 {
		t.Fatalf("expected 1 routine, got %v", out)
	}
	r0, _ := routines[0].(map[string]any)
	if r0["workloadKey"] != "live-rec" {
		t.Fatalf("expected workloadKey on routine DTO: %v", r0)
	}
	aw, _ := r0["activeWorkload"].(map[string]any)
	if aw == nil || aw["key"] != "live-rec" {
		t.Fatalf("expected activeWorkload on routine DTO: %v", r0)
	}

	resp, out = doJSON(http.MethodGet, "/api/bots/echo/routines/digest/preflight", scopedTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected routine preflight 200, got %d body=%v", resp.StatusCode, out)
	}

	resp, out = doJSON(http.MethodGet, "/api/workloads?botId=echo", scopedTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected workloads list 200, got %d", resp.StatusCode)
	}
	if list, _ := out["workloads"].([]any); len(list) != 1 {
		t.Fatalf("expected 1 active workload, got %v", out)
	}

	resp, out = doJSON(http.MethodPost, "/api/workloads/release", scopedTok, map[string]any{"key": "live-rec"})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("expected workload release ok, got status=%d body=%v", resp.StatusCode, out)
	}

	resp, out = doJSON(http.MethodGet, "/api/workloads?botId=echo", scopedTok, nil)
	if list, _ := out["workloads"].([]any); len(list) != 0 {
		t.Fatalf("expected 0 active workloads after release, got %v", out)
	}
}
