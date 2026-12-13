//go:build !windows

package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTerminalRunWSPassiveSyncHandbackAndAuth(t *testing.T) {
	tmp := t.TempDir()
	wsSlate := filepath.Join(tmp, "workspaces", "slate")
	wsOther := filepath.Join(tmp, "workspaces", "other")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsSlate, wsOther, sharedDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}

	fake := &httpCardFakeHarness{kind: "codex", models: []string{"codex/test"}}
	reg := harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{
		ConfigPath:   filepath.Join(tmp, "bots.json"),
		DefaultModel: "codex/test",
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     3789,
			APIToken: "admin-secret",
		},
		Bots: []config.BotConfig{
			{ID: "slate", Name: "Slate", Harness: "codex", Model: "codex/test", Workspace: wsSlate},
			{ID: "other", Name: "Other", Harness: "codex", Model: "codex/test", Workspace: wsOther},
		},
	}

	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := doReq(http.MethodPost, "/api/bots/slate/terminals/run", "admin-secret", `{"command":"echo FIRST_RUN_MARKER"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run terminal status = %d", resp.StatusCode)
	}
	var runOut struct {
		Terminal struct {
			ID     string `json:"id"`
			BotID  string `json:"botId"`
			Status string `json:"status"`
		} `json:"terminal"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&runOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	termID := runOut.Terminal.ID
	if termID == "" || runOut.Terminal.BotID != "slate" {
		t.Fatalf("unexpected terminal info: %+v", runOut.Terminal)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/terminals/" + termID + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer admin-secret"}},
	})
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	readUntil := func(needle string) {
		t.Helper()
		var acc strings.Builder
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
			_, data, err := conn.Read(rctx)
			rcancel()
			if err != nil {
				t.Fatalf("ws read waiting for %q failed: %v (got %q)", needle, err, acc.String())
			}
			var frame terminalWSServerMsg
			if json.Unmarshal(data, &frame) == nil && frame.Type == "output" {
				raw, _ := base64.StdEncoding.DecodeString(frame.Data)
				acc.Write(raw)
				if strings.Contains(acc.String(), needle) {
					return
				}
			}
		}
		t.Fatalf("timed out waiting for %q; got %q", needle, acc.String())
	}

	readUntil("FIRST_RUN_MARKER")

	inputFrame, _ := json.Marshal(terminalWSClientMsg{Type: "input", Data: "echo SECONDARY_INPUT_OK\n"})
	if err := conn.Write(ctx, websocket.MessageText, inputFrame); err != nil {
		t.Fatalf("ws write failed: %v", err)
	}
	readUntil("SECONDARY_INPUT_OK")

	msgResp := doReq(http.MethodPost, "/api/bots/slate/message", "admin-secret", `{"message":"done"}`)
	if msgResp.StatusCode != http.StatusOK {
		t.Fatalf("message status = %d", msgResp.StatusCode)
	}
	msgResp.Body.Close()

	fake.mu.Lock()
	if len(fake.calls) == 0 {
		fake.mu.Unlock()
		t.Fatal("expected harness call after user message")
	}
	firstPrompt := fake.calls[0].Prompt
	fake.mu.Unlock()

	if !strings.Contains(firstPrompt, "SECONDARY_INPUT_OK") {
		t.Fatalf("expected passive terminal output injected into prompt, got %q", firstPrompt)
	}

	execResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/exec", "admin-secret", `{"command":"echo HANDBACK_STEP_OK"}`)
	if execResp.StatusCode != http.StatusOK {
		t.Fatalf("exec status = %d", execResp.StatusCode)
	}
	execResp.Body.Close()
	readUntil("HANDBACK_STEP_OK")

	hbResp := doReq(http.MethodPost, "/api/terminals/"+termID+"/handback", "admin-secret", `{}`)
	if hbResp.StatusCode != http.StatusOK {
		t.Fatalf("handback status = %d", hbResp.StatusCode)
	}
	hbResp.Body.Close()

	deadline := time.Now().Add(5 * time.Second)
	var handbackPrompt string
	for time.Now().Before(deadline) {
		fake.mu.Lock()
		if len(fake.calls) >= 2 {
			handbackPrompt = fake.calls[1].Prompt
			fake.mu.Unlock()
			break
		}
		fake.mu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(handbackPrompt, "HANDBACK_STEP_OK") {
		t.Fatalf("expected handback prompt to contain HANDBACK_STEP_OK, got %q", handbackPrompt)
	}

	scopedSlate := h.GetOrIssueBotToken("slate")
	scopedOther := h.GetOrIssueBotToken("other")

	rListOwn := doReq(http.MethodGet, "/api/bots/slate/terminals", scopedSlate, "")
	if rListOwn.StatusCode != http.StatusOK {
		t.Fatalf("scoped own list status = %d", rListOwn.StatusCode)
	}
	rListOwn.Body.Close()

	rOutOwn := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedSlate, "")
	if rOutOwn.StatusCode != http.StatusOK {
		t.Fatalf("scoped own output status = %d", rOutOwn.StatusCode)
	}
	rOutOwn.Body.Close()

	rOutOther := doReq(http.MethodGet, "/api/terminals/"+termID+"/output", scopedOther, "")
	if rOutOther.StatusCode != http.StatusForbidden {
		t.Fatalf("scoped cross-bot output status = %d, want 403", rOutOther.StatusCode)
	}
	rOutOther.Body.Close()

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/bots/slate/terminals", `{}`},
		{http.MethodPost, "/api/bots/slate/terminals/run", `{"command":"id"}`},
		{http.MethodPost, "/api/terminals/" + termID + "/exec", `{"command":"id"}`},
		{http.MethodPost, "/api/terminals/" + termID + "/handback", `{}`},
		{http.MethodDelete, "/api/terminals/" + termID, ""},
	} {
		r := doReq(tc.method, tc.path, scopedSlate, tc.body)
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("scoped %s %s status = %d, want 403", tc.method, tc.path, r.StatusCode)
		}
		r.Body.Close()
	}

	delResp := doReq(http.MethodDelete, "/api/terminals/"+termID, "admin-secret", "")
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", delResp.StatusCode)
	}
	delResp.Body.Close()
}
