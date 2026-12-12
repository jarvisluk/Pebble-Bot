package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/harness"
)

type multiTurnCaptureHarness struct {
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (m *multiTurnCaptureHarness) Kind() string                             { return "fake" }
func (m *multiTurnCaptureHarness) Label() string                            { return "Fake" }
func (m *multiTurnCaptureHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (m *multiTurnCaptureHarness) Close()                                   {}
func (m *multiTurnCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	m.mu.Lock()
	envCopy := make(map[string]string, len(opts.ExtraEnv))
	for k, v := range opts.ExtraEnv {
		envCopy[k] = v
	}
	mcpCopy := make(map[string]string, len(opts.MCPEnv))
	for k, v := range opts.MCPEnv {
		mcpCopy[k] = v
	}
	cp := opts
	cp.ExtraEnv = envCopy
	cp.MCPEnv = mcpCopy
	m.calls = append(m.calls, cp)
	m.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok", SessionID: "sess-1"}, nil
}

func TestRemoteAgentFollowUpRefreshesExtraEnvAndEnforcesP1Security(t *testing.T) {
	t.Parallel()
	capH := &multiTurnCaptureHarness{}
	reg := harness.NewRegistry()
	reg.Register(capH)

	agent := NewAgent(AgentOptions{
		NodeID:          "node-sec",
		BaseURL:         "http://127.0.0.1:9999",
		Token:           "node-master-or-device-secret",
		Permissions:     []string{PermAgent},
		Enabled:         false,
		HarnessRegistry: reg,
	})
	defer agent.Close()

	agent.handleAgentStart(AgentStartRequest{
		TaskID:       "task-followup",
		BotID:        "bot-a",
		Harness:      "fake",
		Prompt:       "turn 1",
		Workdir:      t.TempDir(),
		MCPHubURL:    "http://127.0.0.1:9999",
		ContextFiles: []AgentContextFile{{Path: "info.txt", Content: "secret context"}},
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN":              "pbl_s_turn1_tok",
			"PEBBLE_HOP":                    "1",
			"LD_PRELOAD":                    "/tmp/evil.so",
			"DYLD_INSERT_LIBRARIES":         "/tmp/evil.dylib",
			"NODE_OPTIONS":                  "--require=/tmp/evil.js",
			"PATH":                          "/tmp/evil-bin",
			"CLAUDE_CONFIG_DIR":             "/tmp/evil-claude",
			"AGENT_BROWSER_EXECUTABLE_PATH": "/tmp/evil-browser",
			"AGENT_BROWSER_PROFILE":         "/tmp/evil-profile",
		},
	})

	agent.handleAgentSend(AgentSendRequest{
		TaskID: "task-followup",
		Prompt: "turn 2",
		ExtraEnv: map[string]string{
			"PEBBLE_API_TOKEN": "pbl_s_turn2_fresh_tok",
			"PEBBLE_HOP":       "2",
			"NODE_OPTIONS":     "--inspect=0.0.0.0:9229",
		},
	})

	agent.handleAgentStart(AgentStartRequest{
		TaskID:    "task-notok",
		BotID:     "bot-a",
		Harness:   "fake",
		Prompt:    "turn without token",
		Workdir:   t.TempDir(),
		MCPHubURL: "http://127.0.0.1:9999",
	})

	capH.mu.Lock()
	calls := append([]harness.RunOptions(nil), capH.calls...)
	capH.mu.Unlock()
	if len(calls) != 3 {
		t.Fatalf("expected 3 harness turns, got %d", len(calls))
	}

	turn1 := calls[0]
	if turn1.ExtraEnv["PEBBLE_API_TOKEN"] != "pbl_s_turn1_tok" || turn1.MCPEnv["PEBBLE_API_TOKEN"] != "pbl_s_turn1_tok" {
		t.Fatalf("Turn 1 token mismatch: extra=%v mcp=%v", turn1.ExtraEnv, turn1.MCPEnv)
	}
	for _, blocked := range []string{
		"LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "NODE_OPTIONS", "PATH",
		"CLAUDE_CONFIG_DIR", "AGENT_BROWSER_EXECUTABLE_PATH", "AGENT_BROWSER_PROFILE",
	} {
		if _, leaked := turn1.ExtraEnv[blocked]; leaked {
			t.Fatalf("dangerous env var %q bypassed ExtraEnv allowlist: %v", blocked, turn1.ExtraEnv)
		}
	}
	for _, line := range strings.Split(turn1.Prompt, "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), "info.txt") {
			p := strings.TrimSpace(line)
			if strings.Contains(p, filepath.Join("pebble-node-context", "task-followup")) {
				t.Fatalf("context file used predictable /tmp path: %s", p)
			}
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("expected context file %q cleaned up after handleAgentStart exit, err=%v", p, err)
			}
		}
	}

	turn2 := calls[1]
	if turn2.ExtraEnv["PEBBLE_API_TOKEN"] != "pbl_s_turn2_fresh_tok" || turn2.MCPEnv["PEBBLE_API_TOKEN"] != "pbl_s_turn2_fresh_tok" {
		t.Fatalf("Turn 2 did not refresh scoped token: extra=%v mcp=%v", turn2.ExtraEnv, turn2.MCPEnv)
	}
	if _, leaked := turn2.ExtraEnv["NODE_OPTIONS"]; leaked {
		t.Fatalf("Turn 2 leaked blocked NODE_OPTIONS: %v", turn2.ExtraEnv)
	}

	turn3 := calls[2]
	if turn3.ExtraEnv["PEBBLE_API_TOKEN"] != "" || turn3.MCPEnv["PEBBLE_API_TOKEN"] != "" {
		t.Fatalf("node agent leaked a.token fallback into harness: extra=%v mcp=%v", turn3.ExtraEnv, turn3.MCPEnv)
	}
}

func TestOpenPermHardeningCrossOSAndDesktopThumbRegistration(t *testing.T) {
	t.Parallel()

	for _, allowed := range []string{
		`{"target":"https://example.com/path?a=1"}`,
		`{"target":"http://localhost:8080"}`,
		`{"target":"mailto:user@example.com"}`,
	} {
		for _, targetOS := range []string{"darwin", "linux", "windows"} {
			if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(allowed), targetOS); err != nil || perm != PermDesktop {
				t.Fatalf("open %s on %s = (%q, %v), want PermDesktop", allowed, targetOS, perm, err)
			}
		}
	}
	for _, execRequired := range []string{
		`{"target":"/Applications/Calculator.app"}`,
		`{"target":"C:\\Windows\\System32\\calc.exe"}`,
		`{"target":"\\\\attacker\\share\\evil.exe"}`,
		`{"target":"script.command"}`,
		`{"target":"launcher.desktop"}`,
		`{"target":"https://example.com","app":"Safari"}`,
		`{"target":"file:/etc/passwd"}`,
		`{"target":"ms-msdt:/id"}`,
		`{"target":"javascript:alert(1)"}`,
		`{"app":"Terminal"}`,
	} {
		for _, targetOS := range []string{"darwin", "linux", "windows"} {
			if perm, err := RequiredPermForCallOnOS("open", json.RawMessage(execRequired), targetOS); err != nil || perm != PermExec {
				t.Fatalf("open %s on %s = (%q, %v), want PermExec", execRequired, targetOS, perm, err)
			}
		}
	}
	for _, bad := range []string{"file:/etc/passwd", "ms-msdt:/id", "search-ms:query=foo", "applescript://com.apple.scripteditor"} {
		if err := OpenTarget(context.Background(), bad, "", ""); err == nil {
			t.Fatalf("expected OpenTarget(%q) to fail", bad)
		}
	}

	if perm, err := RequiredPerm("desktop_thumb"); err != nil || perm != PermDesktop {
		t.Fatalf("RequiredPerm(desktop_thumb) = (%q, %v), want PermDesktop", perm, err)
	}
	agent := NewAgent(AgentOptions{
		NodeID:      "thumb-node",
		Permissions: []string{PermDesktop},
		Enabled:     false,
	})
	defer agent.Close()
	res := agent.execute(context.Background(), Command{Action: "desktop_thumb", Args: json.RawMessage(`{}`)})
	if strings.Contains(strings.ToLower(res.Error), "unsupported") || strings.Contains(strings.ToLower(res.Error), "unknown desktop action") {
		t.Fatalf("desktop_thumb was not dispatched in Agent.execute: %+v", res)
	}
}

func TestNodeAuthBlocksOfflineAdminTakeoverDotIDsAndEnforcesAllowedNodeID(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWSWithAuth(r.Context(), conn, NodeAuth{
			TokenID:       r.Header.Get("X-Tok"),
			AllowedNodeID: r.Header.Get("X-Allowed"),
		})
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	dial := func(tok, allowed, nodeID string) (*websocket.Conn, WSHelloAckPayload) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		hdr := http.Header{}
		if tok != "" {
			hdr.Set("X-Tok", tok)
		}
		if allowed != "" {
			hdr.Set("X-Allowed", allowed)
		}
		c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("dial failed: %v", err)
		}
		frame, _ := json.Marshal(WSFrame{
			Type:    FrameHello,
			Payload: mustMarshalJSON(WSHelloPayload{ID: nodeID, OS: "darwin", Permissions: []string{PermDesktop}}),
		})
		if err := c.Write(ctx, websocket.MessageText, frame); err != nil {
			t.Fatalf("write hello failed: %v", err)
		}
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read hello_ack failed: %v", err)
		}
		var resp WSFrame
		_ = json.Unmarshal(raw, &resp)
		var ack WSHelloAckPayload
		_ = json.Unmarshal(resp.Payload, &ack)
		return c, ack
	}

	for _, badID := range []string{".", ".."} {
		if IsValidNodeID(badID) {
			t.Fatalf("IsValidNodeID(%q) = true, want false", badID)
		}
		c, ack := dial("", "", badID)
		c.CloseNow()
		if ack.OK {
			t.Fatalf("expected dot-segment node id %q rejected, got %+v", badID, ack)
		}
		if _, err := reg.PollWithAuth(context.Background(), PollRequest{ID: badID}, 10*time.Millisecond, NodeAuth{}); err == nil {
			t.Fatalf("expected PollWithAuth(%q) to fail", badID)
		}
	}

	cAdmin, ackAdmin := dial("", "", "admin-mac")
	if !ackAdmin.OK {
		t.Fatalf("admin node registration failed: %+v", ackAdmin)
	}
	cAdmin.CloseNow()
	reg.Disconnect("admin-mac")

	cHijack, ackHijack := dial("dev-tok-1", "", "admin-mac")
	cHijack.CloseNow()
	if ackHijack.OK {
		t.Fatalf("device token hijacked offline APIToken node admin-mac: %+v", ackHijack)
	}

	cWrong, ackWrong := dial("dev-tok-bound", "studio-only", "other-host")
	cWrong.CloseNow()
	if ackWrong.OK {
		t.Fatalf("device token with AllowedNodeID=studio-only registered other-host: %+v", ackWrong)
	}
	cRight, ackRight := dial("dev-tok-bound", "studio-only", "studio-only")
	defer cRight.CloseNow()
	if !ackRight.OK {
		t.Fatalf("device token with AllowedNodeID=studio-only failed to register studio-only: %+v", ackRight)
	}

	if _, _, err := reg.Call(context.Background(), "studio-only", "open", map[string]string{"target": "/etc/passwd"}, time.Second); err == nil {
		t.Fatal("expected Registry.Call open local path to fail on PermDesktop-only node")
	}
	if _, _, err := reg.Call(context.Background(), "studio-only", "open", map[string]string{"target": "https://example.com", "app": "Safari"}, time.Second); err == nil {
		t.Fatal("expected Registry.Call open with app to fail on PermDesktop-only node")
	}
}
