package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type wakeMCPFakeHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (f *wakeMCPFakeHarness) Kind() string                             { return f.kind }
func (f *wakeMCPFakeHarness) Label() string                            { return f.kind }
func (f *wakeMCPFakeHarness) Models(context.Context) ([]string, error) { return []string{"m"}, nil }
func (f *wakeMCPFakeHarness) Close()                                   {}
func (f *wakeMCPFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return f.fn(ctx, opts)
}

func TestWakeTurnMCPCallToolAndDirectOutboundDedup(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsOps, sharedDir := filepath.Join(tmp, "workspaces", "ops"), filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{wsOps, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	var (
		mu       sync.Mutex
		apiURL   string
		token    string
		scenario string
	)
	runMCPCall := func(ctx context.Context, rpcLine string) error {
		mu.Lock()
		u, tok := apiURL, token
		mu.Unlock()
		srv := mcp.NewServerWithOptions(mcp.ServerOptions{
			HubURL:    u,
			Token:     tok,
			SelfBotID: "ops",
			Toolset:   mcp.ToolsetSlim,
		})
		var out bytes.Buffer
		if err := srv.ServeStdio(ctx, strings.NewReader(rpcLine+"\n"), &out); err != nil {
			return err
		}
		if strings.Contains(out.String(), `"isError":true`) {
			return fmt.Errorf("mcp call returned error: %s", out.String())
		}
		return nil
	}

	fh := &wakeMCPFakeHarness{
		kind: "wakemcpfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sc := scenario
			mu.Unlock()
			switch sc {
			case "direct_send_message":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__send_message")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"MCP direct update"}}}`); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Closing internal note"}, nil
			case "direct_send_message_then_tool_then_final":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__send_message")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"Checking service via MCP..."}}}`); err != nil {
					return nil, err
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("bash")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "MCP final finding: disk 92% full."}, nil
			case "proxy_send_card":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__call_tool")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"send_card","arguments":{"kind":"confirm","title":"Approve prod rollout?"}}}}`); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Card sent via call_tool"}, nil
			case "proxy_send_card_then_tool_then_final":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__call_tool")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"send_card","arguments":{"kind":"confirm","title":"Approve secondary check?"}}}}`); err != nil {
					return nil, err
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Post-card audit: logs clean."}, nil
			case "send_message_then_tool_then_proxy_send_card_no_dup":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__send_message")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_message","arguments":{"text":"Inspecting rollout..."}}}`); err != nil {
					return nil, err
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__call_tool")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"send_card","arguments":{"kind":"confirm","title":"Confirm final step?"}}}}`); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Card dispatched, ending turn."}, nil
			case "proxy_request_secret":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__call_tool")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"request_secret","arguments":{"label":"Deploy Token","preset":"api_token"}}}}`); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Secret requested via call_tool"}, nil
			case "proxy_request_takeover":
				if opts.OnToolUse != nil {
					opts.OnToolUse("mcp__pebble__call_tool")
				}
				if err := runMCPCall(ctx, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"request_takeover","arguments":{"reason":"Complete 2FA on screen"}}}}`); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Takeover requested via call_tool"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_mcp", Text: "Auto-delivered plain reply"}, nil
			}
		},
	}

	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: fh.Kind(),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: fh.Kind()},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	httpSrv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "admin-secret"})
	defer httpSrv.Shutdown(context.Background())
	ts := httptest.NewServer(httpSrv.srv.Handler)
	defer ts.Close()

	mu.Lock()
	apiURL = ts.URL
	token = h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "main"})
	mu.Unlock()

	countAssistants := func() []state.ChatMessage {
		msgs, err := h.Messages("ops", 100)
		tbMust(t, err)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "assistant" {
				out = append(out, m)
			}
		}
		return out
	}

	run := func(sc, src string) {
		t.Helper()
		mu.Lock()
		scenario = sc
		mu.Unlock()
		_, err := h.Send(context.Background(), "ops", "wake:"+sc, hub.SendOptions{Source: src})
		tbMustf(t, err, "scenario %s failed: %v", sc)
	}

	// 1. Direct MCP send_message + closing text -> 1 assistant message only.
	run("direct_send_message", "task:tsk_m1")
	asst := countAssistants()
	tbFailIf(t, len(asst) != 1 || asst[0].Text != "MCP direct update", "direct MCP send_message duplicated: %+v", asst)

	// 2. Deferred call_tool(send_card) + closing text -> 0 new assistant messages.
	run("proxy_send_card", "system:wakeup")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 1, "call_tool(send_card) must not emit duplicate assistant message: %+v", asst)

	// 3. Deferred call_tool(request_secret) + closing text -> 0 new assistant messages.
	run("proxy_request_secret", "task:tsk_m2")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 1, "call_tool(request_secret) must not emit duplicate assistant message: %+v", asst)

	// 4. Deferred call_tool(request_takeover) + closing text -> 0 new assistant messages.
	run("proxy_request_takeover", "ripple:rpl_m1")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 1, "call_tool(request_takeover) must not emit duplicate assistant message: %+v", asst)

	// 5. No outbound tool called -> plain text auto-delivered.
	run("plain_fallback", "task:tsk_m3")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 2 || asst[1].Text != "Auto-delivered plain reply", "expected auto-delivered fallback message: %+v", asst)

	// 6. Direct MCP send_message + subsequent tool -> final plain text delivered!
	run("direct_send_message_then_tool_then_final", "task:tsk_m4")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 4 || asst[2].Text != "Checking service via MCP..." || asst[3].Text != "MCP final finding: disk 92% full.",
		"expected mid-turn MCP send_message + final finding after tool call: %+v", asst)

	// 7. Deferred call_tool(send_card) + subsequent tool -> final plain text delivered!
	run("proxy_send_card_then_tool_then_final", "system:wakeup")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 5 || asst[4].Text != "Post-card audit: logs clean.",
		"expected final text after call_tool(send_card) + subsequent tool: %+v", asst)

	// 8. Mid-turn send_message + tool + call_tool(send_card) (no tool after card) -> trailing text suppressed!
	run("send_message_then_tool_then_proxy_send_card_no_dup", "ripple:rpl_m2")
	asst = countAssistants()
	tbFailIf(t, len(asst) != 6 || asst[5].Text != "Inspecting rollout...",
		"expected trailing text suppressed when call_tool(send_card) is the last outbound: %+v", asst)
}
