package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenCodeQuestionCardFlow(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var replies []map[string]any
	var cancels []string
	var evCh, prompted = make(chan string, 16), make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			tbIf(flusher != nil, func() { flusher.Flush() })
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					tbIf(flusher != nil, func() { flusher.Flush() })
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			select {
			case prompted <- struct{}{}:
			default:
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/form/frm_1/reply":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			replies = append(replies, body)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_1","text":"选择了茶"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_1"}}`
		case r.Method == http.MethodDelete && r.URL.Path == "/api/session/ses_1/form/frm_cancel":
			mu.Lock()
			cancels = append(cancels, r.URL.RawQuery)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_1","text":"已跳过"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_1"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	go func() {
		<-prompted
		evCh <- `{"type":"form.created","data":{"form":{"id":"frm_1","sessionID":"ses_1","title":"Questions","fields":[{"key":"q0","title":"饮品","description":"茶还是咖啡？","type":"string","options":[{"value":"tea","label":"茶"},{"value":"coffee","label":"咖啡"}],"custom":true}]}}}`
	}()
	var gotReq QuestionRequest
	res, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "b1", Workspace: t.TempDir()}, Prompt: "ask",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			gotReq = req
			return QuestionResponse{Answers: map[string]any{"q0": "tea"}}, nil
		},
	})
	tbFailIf(t, err != nil, "RunTurn reply failed: %v", err)
	tbFailIf(t, res.Text != "选择了茶", "unexpected text: %q", res.Text)
	tbFailIf(t, gotReq.ID != "frm_1" || len(gotReq.Fields) != 1 || gotReq.Fields[0].Key != "q0", "unexpected QuestionRequest: %+v", gotReq)
	mu.Lock()
	if len(replies) != 1 || replies[0]["answer"].(map[string]any)["q0"] != "tea" {
		mu.Unlock()
		t.Fatalf("unexpected reply payload: %+v", replies)
	}
	mu.Unlock()
	go func() {
		<-prompted
		evCh <- `{"type":"form.created","data":{"form":{"id":"frm_cancel","sessionID":"ses_1","title":"Questions","fields":[{"key":"q0","title":"饮品","type":"string"}]}}}`
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res2 := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: t.TempDir()}, Prompt: "ask unattended"}))(t, "RunTurn unattended failed: %v")
	tbFailIf(t, res2.Text != "已跳过", "unexpected text: %q", res2.Text)
	mu.Lock()
	if len(cancels) != 1 || cancels[0] != "message=non-interactive" {
		mu.Unlock()
		t.Fatalf("expected cancel query message=non-interactive, got %+v", cancels)
	}
	mu.Unlock()
}
func TestOpenCodeSlashCommandAndCompactAndFiles(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var mu sync.Mutex
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = w.Write([]byte("data: " + msg + "\n\n"))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_cmd"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/command":
			_, _ = w.Write([]byte(`{"data":[{"name":"review","description":"Code review"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/skill":
			_, _ = w.Write([]byte(`{"data":[{"name":"pdf","description":"PDF skill"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_cmd/command":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			hits = append(hits, "command:"+fmt.Sprint(body["name"]))
			mu.Unlock()
			if body["name"] == "unknown" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"command not found"}`))
				return
			}
			w.WriteHeader(http.StatusNoContent)
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_cmd","text":"cmd ok"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_cmd"}}`
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_cmd/prompt":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			files, _ := body["files"].([]any)
			mu.Lock()
			hits = append(hits, fmt.Sprintf("prompt:%v:files=%d", body["text"], len(files)))
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_cmd","text":"prompt ok"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_cmd"}}`
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_cmd/compact":
			mu.Lock()
			hits = append(hits, "compact")
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_cmd"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "b1", Workspace: t.TempDir()}
	cmds, err := h.ListCommands(ctx, bot)
	tbFailIf(t, err != nil || len(cmds) < 3, "expected compact+review+pdf commands, got %+v err=%v", cmds, err)
	resReview := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "/review src/main.go"}))(t, "command RunTurn failed: %v")
	tbMustf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: resReview.SessionID, Prompt: "/unknown fallback", Attachments: []Attachment{{ID: "a1", Kind: "file", Name: "doc.txt", Path: "/tmp/doc.txt", WorkspacePath: ".uploads/doc.txt"}}})), "fallback RunTurn failed: %v")
	resCompact := tbVal(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: resReview.SessionID, Prompt: "/compact"}))(t, "compact RunTurn failed: %v")
	tbFailIf(t, resCompact.Text == "", "expected non-empty compact result text")
	mu.Lock()
	joined := strings.Join(hits, "|")
	mu.Unlock()
	tbFailIf(t, !strings.Contains(joined, "command:review") || !strings.Contains(joined, "command:unknown") || !strings.Contains(joined, "files=1") || !strings.Contains(joined, "compact"), "unexpected hit sequence: %s", joined)
}
func TestOpenCodeCompactRejectsMissingOrGoneSession(t *testing.T) {
	t.Parallel()
	var sessionCreateCount, getStatus, modelStatus, compactStatus atomic.Int32
	getStatus.Store(http.StatusOK)
	modelStatus.Store(http.StatusOK)
	compactStatus.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			sessionCreateCount.Add(1)
			_, _ = w.Write([]byte(`{"id":"ses_unexpected"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_gone":
			w.WriteHeader(int(getStatus.Load()))
			tbIf(getStatus.Load() == http.StatusOK, func() { _, _ = w.Write([]byte(`{"id":"ses_gone"}`)) })
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_gone/model":
			w.WriteHeader(int(modelStatus.Load()))
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_gone/compact":
			w.WriteHeader(int(compactStatus.Load()))
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "b1", Workspace: t.TempDir(), Model: "openai/gpt-5"}
	tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "/compact"})) == nil, "expected error when compacting with empty SessionID")
	getStatus.Store(http.StatusNotFound)
	tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"})) == nil, "expected error when session lookup returns 404 for /compact")
	getStatus.Store(http.StatusOK)
	modelStatus.Store(http.StatusNotFound)
	tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"})) == nil, "expected error when /model returns 404 for /compact")
	modelStatus.Store(http.StatusOK)
	compactStatus.Store(http.StatusNotFound)
	tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"})) == nil, "expected error when /compact endpoint returns 404")
	tbGotEq(t, sessionCreateCount.Load(), 0, "/compact must never create a new empty session, got %d POST /api/session calls")
	if _, stillCached := h.applied.Load("ses_gone"); stillCached {
		t.Fatal("expected h.applied[ses_gone] evicted after 404")
	}
}
func TestOpenCodeListCommandsSkipsColdStart(t *testing.T) {
	tmp := t.TempDir()
	marker, fakeOC := filepath.Join(tmp, "started"), filepath.Join(tmp, "opencode")
	tbMust(t, os.WriteFile(fakeOC, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755))
	t.Setenv("OPENCODE_BIN", fakeOC)
	h := NewOpenCodeHarness("")
	defer h.Close()
	cmds, err := h.ListCommands(context.Background(), config.BotConfig{ID: "b1", Workspace: tmp})
	tbFailIf(t, err != nil, "ListCommands failed: %v", err)
	tbFailIf(t, len(cmds) == 0 || cmds[0].Name != "compact", "expected builtin compact command, got %+v", cmds)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("ListCommands must not cold-start opencode serve when unstarted")
	}
}
func TestOpenCodeSkipsPreflightAndRecoversOn404(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var sessionGetCount, sessionCreateCount atomic.Int32
	var dropFirstSession atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = w.Write([]byte("data: " + msg + "\n\n"))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			n := sessionCreateCount.Add(1)
			_, _ = fmt.Fprintf(w, `{"data":{"id":"ses_%d"}}`, n)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			sessionGetCount.Add(1)
			_, _ = w.Write([]byte(`{"data":{"id":"ses_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/prompt":
			if dropFirstSession.Load() {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"session not found"}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_1","text":"ok1"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_1"}}`
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_2/prompt":
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_2","text":"recovered"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_2"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	bot := config.BotConfig{ID: "b1", Workspace: t.TempDir()}
	res1 := tbVal(h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "first"}))(t)
	tbMust(t, tbDrop1(h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"})))
	tbGotEq(t, sessionGetCount.Load(), 0, "expected 0 preflight GET /api/session calls for known session, got %d")
	dropFirstSession.Store(true)
	_, err3 := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "third"})
	tbFailIf(t, !errors.Is(err3, ErrSessionResumeUnavailable), "expected ErrSessionResumeUnavailable on 404, got %v", err3)
	tbGotEq(t, sessionCreateCount.Load(), 1, "404 must not silently create a new session, got %d creates")
}
func TestOpenCodeListCommandsAndAgentsArrayAndLocalFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(ws, ".opencode", "agents"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(ws, ".opencode", "agents", "local-ag.md"), []byte("---\ndescription: 本地代理\n---\n"), 0o644))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		case "/api/command":
			_, _ = w.Write([]byte(`[{"name":"arr-cmd","description":"数组命令"}]`))
		case "/api/skill":
			_, _ = w.Write([]byte(`[{"name":"arr-skill","description":"数组技能"}]`))
		case "/api/agent":
			_, _ = w.Write([]byte(`[{"name":"build","description":"构建"},{"name":"hidden-ag","hidden":true}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bot := config.BotConfig{ID: "b1", Workspace: ws}
	cmds := tbVal(h.ListCommands(ctx, bot))(t)
	assertHasCommand(t, cmds, "arr-cmd")
	assertHasCommand(t, cmds, "arr-skill")
	assertHasCommand(t, cmds, "review")
	agents := tbVal(h.ListAgents(ctx, bot))(t)
	assertHasAgent(t, agents, "build")
	assertHasAgent(t, agents, "local-ag")
	for _, a := range agents {
		tbFailIf(t, a.Name == "hidden-ag", "hidden agent should be filtered: %+v", agents)
	}
}
func TestOpenCodePermissionFlowAndAgentSwitch(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var mu sync.Mutex
	var permReplies, agentPosts []map[string]any
	var promptCount int
	var prompted = make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			tbIf(flusher != nil, func() { flusher.Flush() })
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					tbIf(flusher != nil, func() { flusher.Flush() })
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_p1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_p1/agent":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			agentPosts = append(agentPosts, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_p1/prompt":
			mu.Lock()
			promptCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			prompted <- struct{}{}
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/session/ses_p1/permission/") && strings.HasSuffix(r.URL.Path, "/reply"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			permReplies = append(permReplies, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_p1","text":"perm handled"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_p1"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	go func() {
		<-prompted
		evCh <- `{"type":"permission.asked","data":{"id":"p1","sessionID":"ses_p1","action":"bash","resources":["ls"],"metadata":{"apiKey":"topsecret"},"message":"List files"}}`
	}()
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModePlan}, Prompt: "plan",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			t.Fatalf("plan mode should auto-reject bash without prompting, got %+v", req)
			return PermissionResponse{}, nil
		},
	}); err != nil {
		t.Fatalf("turn 1 error: %v", err)
	}
	go func() {
		<-prompted
		evCh <- `{"type":"permission.asked","data":{"id":"p1b","sessionID":"ses_p1","action":"bash","resources":["ls"],"metadata":{"apiKey":"topsecret"},"message":"List files"}}`
	}()
	if _, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModeAsk}, SessionID: "ses_p1", Prompt: "ask allow",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			tbFailIf(t, req.Kind != "shell" || req.RawInput["apiKey"] != "[REDACTED]", "unexpected perm req: %+v", req)
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("turn 2 error: %v", err)
	}
	permCancelled, permEntered := make(chan struct{}), make(chan struct{})
	go func() {
		<-prompted
		evCh <- `{"type":"permission.asked","data":{"id":"p2","sessionID":"ses_p1","action":"write","resources":["/tmp/x"]}}`
		<-permEntered
		evCh <- `{"type":"permission.replied","data":{"sessionID":"ses_p1","requestID":"p2","reply":"once"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_p1","text":"external reply"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_p1"}}`
	}()
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot: config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModeAsk}, SessionID: "ses_p1", Prompt: "ask",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permEntered)
			<-pCtx.Done()
			close(permCancelled)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	tbFailIf(t, err != nil, "turn 3 error: %v", err)
	tbFailIf(t, res3.Text != "external reply", "unexpected turn 3 text: %q", res3.Text)
	select {
	case <-permCancelled:
	case <-time.After(time.Second):
		t.Fatal("permission.replied did not cancel pending OnPermission")
	}
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(permReplies) != 2 || permReplies[0]["decision"] != "reject" || permReplies[1]["decision"] != "once", "unexpected permission replies: %+v", permReplies)
	tbFailIf(t, len(agentPosts) != 1 || agentPosts[0]["agent"] != "build", "expected agent switch back to build, got %+v", agentPosts)
}
func TestOpenCodeModelsCLIAndMissingBinary(t *testing.T) {
	tmp := t.TempDir()
	fakeOC, script := filepath.Join(tmp, "opencode"), "#!/bin/sh\n"+"if [ \"$1\" = \"models\" ]; then\n"+"  printf 'https://ignore.example.com/url\\n'\n"+"  printf 'openai/gpt-5\\n'\n"+"  printf 'anthropic/claude-sonnet-4\\n'\n"+"  exit 0\n"+"fi\n"+"exit 1\n"
	tbMust(t, os.WriteFile(fakeOC, []byte(script), 0o755))
	t.Setenv("OPENCODE_BIN", fakeOC)
	h := NewOpenCodeHarness("")
	defer h.Close()
	models := tbVal(h.Models(context.Background()))(t, "expected CLI models without error, got %v")
	tbFailIf(t, len(models) != 2 || models[0] != "openai/gpt-5" || models[1] != "anthropic/claude-sonnet-4", "unexpected parsed opencode models: %#v", models)
	t.Setenv("OPENCODE_BIN", filepath.Join(tmp, "missing-opencode"))
	hMissing := NewOpenCodeHarness("")
	defer hMissing.Close()
	modelsMissing := tbVal(hMissing.Models(context.Background()))(t, "expected nil error when opencode binary is missing, got %v")
	tbFailIf(t, len(modelsMissing) != 0, "expected empty models when opencode binary is missing, got %#v", modelsMissing)
}
func TestOpenCodeModelsPrefersStandaloneAndFallsBack(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	logFile := filepath.Join(tmp, "invocations.log")
	v2Bin := filepath.Join(tmp, "opencode-v2")
	v2Script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + fmt.Sprintf("%q", logFile) + "\n" +
		"if [ \"$1\" = \"models\" ] && [ \"$2\" = \"--standalone\" ]; then\n" +
		"  printf 'openai/gpt-5\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	tbMust(t, os.WriteFile(v2Bin, []byte(v2Script), 0o755))
	h2 := NewOpenCodeHarness("")
	h2.binary = v2Bin
	defer h2.Close()
	models2 := tbVal(h2.Models(context.Background()))(t, "v2 Models failed: %v")
	tbFailIf(t, len(models2) != 1 || models2[0] != "openai/gpt-5", "unexpected v2 models: %#v", models2)
	calls2 := strings.Split(strings.TrimSpace(string(tbVal(os.ReadFile(logFile))(t))), "\n")
	tbFailIf(t, len(calls2) != 1 || calls2[0] != "models --standalone", "expected single standalone call, got %#v", calls2)

	logFileV1 := filepath.Join(tmp, "invocations-v1.log")
	v1Bin := filepath.Join(tmp, "opencode-v1")
	v1Script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + fmt.Sprintf("%q", logFileV1) + "\n" +
		"if [ \"$1\" = \"models\" ] && [ \"$2\" = \"--standalone\" ]; then\n" +
		"  echo 'unknown flag: --standalone' >&2\n" +
		"  exit 2\n" +
		"fi\n" +
		"if [ \"$1\" = \"models\" ] && [ -z \"$2\" ]; then\n" +
		"  printf 'anthropic/claude-sonnet-4\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	tbMust(t, os.WriteFile(v1Bin, []byte(v1Script), 0o755))
	h1 := NewOpenCodeHarness("")
	h1.binary = v1Bin
	defer h1.Close()
	models1 := tbVal(h1.Models(context.Background()))(t, "v1 Models fallback failed: %v")
	tbFailIf(t, len(models1) != 1 || models1[0] != "anthropic/claude-sonnet-4", "unexpected v1 models: %#v", models1)
	calls1 := strings.Split(strings.TrimSpace(string(tbVal(os.ReadFile(logFileV1))(t))), "\n")
	tbFailIf(t, len(calls1) != 2 || calls1[0] != "models --standalone" || calls1[1] != "models", "expected standalone then fallback calls, got %#v", calls1)
}
func envLookup(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return strings.TrimPrefix(entry, prefix), true
		}
	}
	return "", false
}
func TestResolveOpenCodeDBPath(t *testing.T) {
	t.Parallel()
	if got, want := resolveOpenCodeDBPath(&config.HubConfig{StateFile: "/tmp/hub/state/hub.db"}), filepath.Join("/tmp/hub/state", "opencode.db"); got != want {
		t.Fatalf("StateFile resolved %q, want %q", got, want)
	}
	if got, want := resolveOpenCodeDBPath(&config.HubConfig{ProjectRoot: "/tmp/hub2"}), filepath.Join("/tmp/hub2", "state", "opencode.db"); got != want {
		t.Fatalf("ProjectRoot resolved %q, want %q", got, want)
	}
	for _, cfg := range []*config.HubConfig{nil, {}} {
		got := resolveOpenCodeDBPath(cfg)
		tbFailIf(t, !strings.HasSuffix(got, filepath.Join("pebble", "opencode.db")), "fallback path %q should end with pebble/opencode.db", got)
		tbFailIf(t, strings.Contains(got, filepath.Join(".local", "share", "opencode")), "fallback path %q must not point inside user shared opencode dir", got)
	}
}
func TestOpenCodeIsolatesDBEnvInModelsAndServe(t *testing.T) {
	tmp := t.TempDir()
	dbPath, captureFile := filepath.Join(tmp, "nested", "state", "opencode.db"), filepath.Join(tmp, "captured.env")
	fakeOC, script := filepath.Join(tmp, "opencode"), "#!/bin/sh\n"+"if [ \"$1\" = \"models\" ]; then\n"+"  printf '%s|%s\\n' \"$OPENCODE_DB\" \"$OPENCODE_DISABLE_CHANNEL_DB\" > "+fmt.Sprintf("%q", captureFile)+"\n"+"  printf 'anthropic/claude-sonnet-4\\n'\n"+"  exit 0\n"+"fi\n"+"exit 1\n"
	tbMust(t, os.WriteFile(fakeOC, []byte(script), 0o755))
	t.Setenv("OPENCODE_BIN", fakeOC)
	t.Setenv("OPENCODE_DB", "")
	t.Setenv("OPENCODE_DISABLE_CHANNEL_DB", "")
	h := NewOpenCodeHarnessWithDB("", dbPath)
	defer h.Close()
	models := tbVal(h.Models(context.Background()))(t, "Models failed: %v")
	tbFailIf(t, len(models) != 1 || models[0] != "anthropic/claude-sonnet-4", "unexpected models: %#v", models)
	raw := tbVal(os.ReadFile(captureFile))(t, "read capture file: %v")
	if got, want := strings.TrimSpace(string(raw)), dbPath+"|1"; got != want {
		t.Fatalf("models env captured %q, want %q", got, want)
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Dir(dbPath))), "expected isolated DB parent dir to exist: %v")
	serveEnv := h.opencodeEnv(map[string]string{"OPENCODE_SERVER_PASSWORD": "secret"})
	if got, ok := envLookup(serveEnv, "OPENCODE_DB"); !ok || got != dbPath {
		t.Fatalf("serve env OPENCODE_DB = (%q, %v), want %q", got, ok, dbPath)
	}
	if got, ok := envLookup(serveEnv, "OPENCODE_DISABLE_CHANNEL_DB"); !ok || got != "1" {
		t.Fatalf("serve env OPENCODE_DISABLE_CHANNEL_DB = (%q, %v), want 1", got, ok)
	}
	if got, ok := envLookup(serveEnv, "OPENCODE_SERVER_PASSWORD"); !ok || got != "secret" {
		t.Fatalf("serve env OPENCODE_SERVER_PASSWORD = (%q, %v), want secret", got, ok)
	}
	customDB := filepath.Join(tmp, "custom.db")
	t.Setenv("OPENCODE_DB", customDB)
	t.Setenv("OPENCODE_DISABLE_CHANNEL_DB", "0")
	overrideEnv := h.opencodeEnv(nil)
	if got, _ := envLookup(overrideEnv, "OPENCODE_DB"); got != customDB {
		t.Fatalf("explicit OPENCODE_DB overridden to %q, want %q", got, customDB)
	}
	if got, _ := envLookup(overrideEnv, "OPENCODE_DISABLE_CHANNEL_DB"); got != "0" {
		t.Fatalf("explicit OPENCODE_DISABLE_CHANNEL_DB overridden to %q, want 0", got)
	}
}
func TestOpenCodeCloseAndReloadWakeActiveRunTurn(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"close", "reload"} {
		action := action
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			prompted := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/info":
					_, _ = w.Write([]byte(`{"ok":true}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/event":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
					if f, ok := w.(http.Flusher); ok {
						f.Flush()
					}
					<-r.Context().Done()
				case r.Method == http.MethodPost && r.URL.Path == "/api/session":
					_, _ = w.Write([]byte(`{"data":{"id":"ses_hang"}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_hang/prompt":
					_, _ = w.Write([]byte(`{}`))
					select {
					case prompted <- struct{}{}:
					default:
					}
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			h := NewOpenCodeHarness(srv.URL)
			defer h.Close()
			done := make(chan error, 1)
			go func() {
				_, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "oc-wake", Workspace: t.TempDir()}, Prompt: "stay open"})
				done <- err
			}()
			select {
			case <-prompted:
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for prompt")
			}
			if action == "close" {
				h.Close()
			} else {
				h.Reload()
			}
			select {
			case err := <-done:
				tbFailIf(t, err == nil || !strings.Contains(err.Error(), "stopped"), "expected server stopped error on %s, got %v", action, err)
			case <-time.After(2 * time.Second):
				t.Fatalf("RunTurn hung after %s()", action)
			}
		})
	}
}
func TestOpenCodeSSEReconnectRecoversCompletedTurn(t *testing.T) {
	t.Parallel()
	var dropSSE, prompted = make(chan struct{}), make(chan struct{}, 1)
	var sseCalls atomic.Int32
	var doneFlag atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			call := sseCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			if call == 1 {
				<-prompted
				_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_drop\",\"text\":\"partial before drop\"}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				doneFlag.Store(true)
				<-dropSSE
				return
			}
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_drop"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_drop/prompt":
			_, _ = w.Write([]byte(`{}`))
			select {
			case prompted <- struct{}{}:
			default:
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_drop":
			if doneFlag.Load() {
				_, _ = w.Write([]byte(`{"data":{"id":"ses_drop","status":"idle"}}`))
			} else {
				_, _ = w.Write([]byte(`{"data":{"id":"ses_drop","status":"running"}}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	close(dropSSE)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-drop", Workspace: t.TempDir()}, Prompt: "drop sse"}))(t, "expected status re-check on SSE drop to recover turn, got err: %v")
	tbFailIf(t, res.Text != "partial before drop", "res.Text = %q, want 'partial before drop'", res.Text)
}
func TestOpenCodeLateInterruptedDoesNotAbortNextTurn(t *testing.T) {
	t.Parallel()
	evCh, promptNum, interruptSeen, turn2Prompted := make(chan string, 16), atomic.Int32{}, atomic.Bool{}, make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					tbIf(flusher != nil, func() { flusher.Flush() })
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_late"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_late/prompt":
			n := promptNum.Add(1)
			if _, _ = w.Write([]byte(`{}`)); n == 1 {
				evCh <- `{"type":"session.text.delta","data":{"sessionID":"ses_late","delta":"starting"}}`
			} else {
				turn2Prompted <- struct{}{}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_late/interrupt":
			interruptSeen.Store(true)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	h.interruptWait = 40 * time.Millisecond
	defer h.Close()
	bot := config.BotConfig{ID: "oc-late", Workspace: t.TempDir()}
	ctx1, cancel1 := context.WithCancel(context.Background())
	res1, err1 := h.RunTurn(ctx1, RunOptions{Bot: bot, Prompt: "first", OnText: func(string) { cancel1() }})
	tbFailIf(t, err1 == nil || !strings.Contains(err1.Error(), "interrupted"), "turn 1 expected interrupted error, got %v", err1)
	tbFailNowIf(t, !interruptSeen.Load(), "expected Turn 1 cancellation to POST /interrupt")
	go func() {
		<-turn2Prompted
		evCh <- `{"type":"session.execution.interrupted","data":{"sessionID":"ses_late"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_late","text":"turn2 ok"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_late"}}`
	}()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res2 := tbVal(h.RunTurn(ctx2, RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"}))(t, "late interrupted from Turn 1 aborted Turn 2: %v")
	tbFailIf(t, res2.Text != "turn2 ok", "Turn 2 text = %q, want 'turn2 ok'", res2.Text)
}
func TestOpenCodeEnsureDoesNotBlockCloseAndEscalatesSIGKILL(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix shell signal test") })
	t.Parallel()
	acquireShellSlot(t)
	t.Run("close interrupts ensure without blocking on h.mu", func(t *testing.T) {
		tmp := t.TempDir()
		fakeOC := filepath.Join(tmp, "opencode-hang")
		tbMust(t, os.WriteFile(fakeOC, []byte("#!/bin/sh\nsleep 30\n"), 0o755))
		h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "oc.db"))
		h.binary = fakeOC
		ensureDone := make(chan error, 1)
		go func() {
			_, err := h.ensure(context.Background())
			ensureDone <- err
		}()
		time.Sleep(150 * time.Millisecond)
		closeDone := make(chan struct{})
		go func() {
			h.Close()
			close(closeDone)
		}()
		select {
		case <-closeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Close() blocked while ensure() was starting")
		}
		select {
		case err := <-ensureDone:
			tbFailNowIf(t, err == nil, "expected ensure() to fail after Close()")
		case <-time.After(2 * time.Second):
			t.Fatal("ensure() did not exit promptly after Close()")
		}
	})
	t.Run("SIGKILL escalation when child ignores SIGTERM", func(t *testing.T) {
		cmd := exec.Command("/bin/sh", "-c", `trap '' TERM; echo READY; sleep 30`)
		configureProcessGroup(cmd)
		stdout := tbVal(cmd.StdoutPipe())(t)
		tbMust(t, cmd.Start())
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		ready := make(chan struct{})
		go func() {
			buf := make([]byte, 16)
			_, _ = stdout.Read(buf)
			close(ready)
		}()
		select {
		case <-ready:
		case <-time.After(2 * time.Second):
			_ = killProcessGroup(cmd)
			t.Fatal("child did not install TERM trap")
		}
		start := time.Now()
		terminateProcessGroup(cmd, exited, 80*time.Millisecond)
		tbLazyF(t, time.Since(start) > 2*time.Second, "terminateProcessGroup took too long: %v", func() []any { return []any{time.Since(start)} })
		select {
		case <-exited:
		default:
			t.Fatal("expected SIGTERM-ignoring process to be killed via SIGKILL escalation")
		}
	})
}
func TestOpenCodeSanitizesEnvAndIsolatesScopedServerConfig(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	mainOC, mainOCPath := `{"$schema":"https://opencode.ai/config.json","mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-bot-token"}},"custom":{"type":"local","command":["custom-mcp"]}}}}`, filepath.Join(ws, "opencode.json")
	tbMust(t, os.WriteFile(mainOCPath, []byte(mainOC), 0o600))
	t.Setenv("PEBBLE_API_TOKEN", "master-admin-secret")
	t.Setenv("BOT_HUB_API_TOKEN", "legacy-admin-secret")
	t.Setenv("PEBBLE_CONFIG", "/etc/pebble/bots.json")
	t.Setenv("OPENCODE_CONFIG", "/tmp/injected.json")
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"injected":true}`)
	h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "oc.db"))
	defer h.Close()
	env := h.opencodeEnv(map[string]string{"OPENCODE_SERVER_PASSWORD": "pw"})
	for _, forbidden := range []string{"PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_CONFIG", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT"} {
		if v, ok := envLookup(env, forbidden); ok {
			t.Fatalf("opencodeEnv leaked inherited %s=%q", forbidden, v)
		}
	}
	isoOpts := RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_only", "PEBBLE_MCP_ROLE": "computer_use"}, ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_only", "PEBBLE_MCP_ROLE": "computer_use"}}
	tbFailNowIf(t, !h.needsIsolatedServer(isoOpts), "expected computer_use ephemeral turn to require isolated opencode serve")
	tbFailNowIf(t, h.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}}), "normal main-lane turn should reuse shared opencode serve")
	isoDir, cfgPath, cfgJSON, err := buildIsolatedOpenCodeConfig(isoOpts)
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig failed: %v", err)
	defer os.RemoveAll(isoDir)
	afterMain, err := os.ReadFile(mainOCPath)
	tbMust(t, err)
	tbFailIf(t, string(afterMain) != mainOC, "buildIsolatedOpenCodeConfig modified main opencode.json:\n%s", afterMain)
	if info, err := os.Stat(cfgPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on isolated opencode.json, got %v err=%v", info.Mode().Perm(), err)
	}
	tbFailIf(t, strings.Contains(string(cfgJSON), "main-bot-token") || strings.Contains(string(cfgJSON), "master-admin-secret"), "isolated opencode.json leaked main/master token:\n%s", cfgJSON)
	tbFailIf(t, strings.Contains(string(cfgJSON), "custom-mcp"), "computer_use isolated opencode.json should not expose unrelated user MCP servers:\n%s", cfgJSON)
	tbFailIf(t, !strings.Contains(string(cfgJSON), `"PEBBLE_API_TOKEN":"pbl_s_cu_only"`) || !strings.Contains(string(cfgJSON), `"PEBBLE_MCP_ROLE":"computer_use"`), "isolated opencode.json missing scoped computer_use MCPEnv:\n%s", cfgJSON)
}
func TestOpenCodeCustomEnvRoutesToIsolatedServer(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))

	for _, tc := range []struct {
		name     string
		external string
	}{
		{name: "local", external: ""},
		{name: "external", external: "http://127.0.0.1:4096"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewOpenCodeHarnessWithDB(tc.external, filepath.Join(tmp, tc.name+".db"))
			defer h.Close()

			defaultOpts := RunOptions{Bot: config.BotConfig{ID: "b-default", Workspace: ws}}
			tbFailNowIf(t, h.needsIsolatedServer(defaultOpts), "default main-lane turn should reuse shared opencode serve")

			baselineOpts := RunOptions{
				Bot: config.BotConfig{ID: "b-base", Workspace: ws},
				ExtraEnv: map[string]string{
					"PEBBLE_URL":                     "http://127.0.0.1:3789",
					"PEBBLE_BOT_ID":                  "b-base",
					"PEBBLE_HOP":                     "0",
					"PEBBLE_CONFIG":                  "/tmp/bots.json",
					"PEBBLE_API_TOKEN":               "tok-base",
					"PEBBLE_PROJECT_TARGET":          "proj-a",
					"PEBBLE_COORDINATOR_CAN_APPROVE": "1",
					"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1",
					"AGENT_BROWSER_SESSION":          "bot-b-base",
					"AGENT_BROWSER_PROFILE":          "/tmp/profile",
					"DISABLE_AUTO_COMPACT":           "1",
				},
			}
			tbFailNowIf(t, h.needsIsolatedServer(baselineOpts), "main-lane turn with only baseline ExtraEnv should reuse shared opencode serve")

			botEnvA := RunOptions{Bot: config.BotConfig{ID: "b-custom", Workspace: ws, Env: map[string]string{"OPENAI_API_KEY": "key-a"}}}
			botEnvB := RunOptions{Bot: config.BotConfig{ID: "b-custom", Workspace: ws, Env: map[string]string{"OPENAI_API_KEY": "key-b"}}}
			tbFailNowIf(t, !h.needsIsolatedServer(botEnvA), "main-lane turn with Bot.Env must use isolated opencode serve")
			tbFailNowIf(t, opencodeIsolatedPoolKey(botEnvA) == opencodeIsolatedPoolKey(botEnvB), "differing Bot.Env values must not collide in isoPool")

			extraEnvA := RunOptions{Bot: config.BotConfig{ID: "b-vault", Workspace: ws}, ExtraEnv: map[string]string{"PEBBLE_URL": "http://127.0.0.1:3789", "CUSTOM_API_KEY": "val-a"}}
			extraEnvB := RunOptions{Bot: config.BotConfig{ID: "b-vault", Workspace: ws}, ExtraEnv: map[string]string{"PEBBLE_URL": "http://127.0.0.1:3789", "CUSTOM_API_KEY": "val-b"}}
			tbFailNowIf(t, !h.needsIsolatedServer(extraEnvA), "main-lane turn with custom ExtraEnv must use isolated opencode serve")
			tbFailNowIf(t, opencodeIsolatedPoolKey(extraEnvA) == opencodeIsolatedPoolKey(extraEnvB), "differing custom ExtraEnv values must not collide in isoPool")
		})
	}
}
func TestOpenCodeIsolatedConfigInheritsConfigWorkspaceAndInstructions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgWS, extWS := filepath.Join(tmp, "bot-home"), filepath.Join(tmp, "ext-worktree")
	tbMust(t, os.MkdirAll(cfgWS, 0o755))
	tbMust(t, os.MkdirAll(extWS, 0o755))
	customDoc := filepath.Join(cfgWS, "custom-guide.md")
	tbMust(t, os.WriteFile(customDoc, []byte("# Custom Guide\n"), 0o644))
	platPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\n"), 0o644))
	homeOC, homeOCPath := `{"$schema":"https://opencode.ai/config.json","instructions":["_shared/PEBBLE.md","custom-guide.md"],"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-home-token"}},"github":{"type":"local","command":["gh-mcp"]}}}}`, filepath.Join(cfgWS, "opencode.json")
	tbMust(t, os.WriteFile(homeOCPath, []byte(homeOC), 0o600))
	h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "oc.db"))
	defer h.Close()
	opts := RunOptions{Bot: config.BotConfig{ID: "b-ext", Workspace: extWS}, ConfigWorkspace: cfgWS, PlatformInstructionsPath: platPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b-ext"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_ext_tok", "PEBBLE_RIPPLE_ID": "rip-oc"}}
	tbFailNowIf(t, !h.needsIsolatedServer(opts), "expected external ConfigWorkspace turn to require isolated opencode serve")
	isoDir, cfgPath, cfgJSON, err := buildIsolatedOpenCodeConfig(opts)
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig failed: %v", err)
	defer os.RemoveAll(isoDir)
	if _, err := os.Stat(filepath.Join(extWS, "opencode.json")); !os.IsNotExist(err) {
		t.Fatalf("external worktree should not have opencode.json written (err=%v)", err)
	}
	if afterHome, err := os.ReadFile(homeOCPath); err != nil || string(afterHome) != homeOC {
		t.Fatalf("ConfigWorkspace/opencode.json was modified: err=%v content=%s", err, afterHome)
	}
	if info, err := os.Stat(cfgPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on isolated opencode.json, got %v err=%v", info.Mode().Perm(), err)
	}
	var doc struct {
		Instructions []string `json:"instructions"`
		MCP          struct {
			Servers map[string]map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(cfgJSON, &doc); err != nil {
		t.Fatalf("unmarshal isolated opencode.json: %v\n%s", err, cfgJSON)
	}
	tbFailIf(t, doc.MCP.Servers["github"] == nil || doc.MCP.Servers["pebble"] == nil, "expected github and pebble servers inherited/scoped: %s", cfgJSON)
	tbFailIf(t, strings.Contains(string(cfgJSON), "main-home-token"), "isolated opencode.json leaked main-home-token:\n%s", cfgJSON)
	tbFailIf(t, !strings.Contains(string(cfgJSON), "pbl_s_ext_tok") || !strings.Contains(string(cfgJSON), "rip-oc"), "isolated opencode.json missing scoped MCPEnv:\n%s", cfgJSON)
	var hasPlat, hasCustom bool
	for _, instr := range doc.Instructions {
		tbIf(instr == platPath, func() { hasPlat = true })
		tbIf(instr == customDoc, func() { hasCustom = true })
		tbLazyF(t, instr == "_shared/PEBBLE.md", "relative _shared/PEBBLE.md should be replaced by absolute PlatformInstructionsPath: %+v", func() []any { return []any{doc.Instructions} })
	}
	tbLazyF(t, !hasPlat || !hasCustom, "expected instructions to include %q and %q, got %+v", func() []any { return []any{platPath, customDoc, doc.Instructions} })
	bareWS := filepath.Join(tmp, "bare-worktree")
	tbMust(t, os.MkdirAll(bareWS, 0o755))
	isoDir2, _, cfgJSON2, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "b-bare", Workspace: bareWS}, NoPool: true, PlatformInstructionsPath: platPath, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b-bare"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_bare_tok"}})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig bare failed: %v", err)
	defer os.RemoveAll(isoDir2)
	var doc2 struct {
		Instructions []string `json:"instructions"`
	}
	tbMust(t, json.Unmarshal(cfgJSON2, &doc2))
	tbLazyF(t, len(doc2.Instructions) != 1 || doc2.Instructions[0] != platPath, "expected bare isolated instructions=[%q], got %+v", func() []any { return []any{platPath, doc2.Instructions} })
}
func TestHelperOpenCodeServer(t *testing.T) {
	if os.Getenv("PEBBLE_TEST_OC_HELPER") != "1" {
		return
	}
	var port string
	for i := 0; i < len(os.Args); i++ {
		tbIf(os.Args[i] == "--port" && i+1 < len(os.Args), func() { port = os.Args[i+1] })
	}
	tbIf(port == "", func() { os.Exit(2) })
	if capture := os.Getenv("PEBBLE_TEST_OC_CAPTURE"); capture != "" {
		rec := map[string]any{"pid": os.Getpid(), "pebble_api_token": os.Getenv("PEBBLE_API_TOKEN"), "pebble_mcp_role": os.Getenv("PEBBLE_MCP_ROLE"), "opencode_config": os.Getenv("OPENCODE_CONFIG"), "opencode_content": os.Getenv("OPENCODE_CONFIG_CONTENT")}
		b, _ := json.Marshal(rec)
		if f, err := os.OpenFile(capture, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
	evCh, mux := make(chan string, 16), http.NewServeMux()
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"ok":true}`)) })
	mux.HandleFunc("/api/event", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
		tbIf(flusher != nil, func() { flusher.Flush() })
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-evCh:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
				tbIf(flusher != nil, func() { flusher.Flush() })
			}
		}
	})
	mux.HandleFunc("/api/session", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":{"id":"ses_iso"}}`)) })
	mux.HandleFunc("/api/session/ses_iso/prompt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"executionID":"exec-iso"}}`))
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_iso","executionID":"exec-iso","text":"isolated ok"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_iso","executionID":"exec-iso"}}`
	})
	mux.HandleFunc("/api/session/ses_iso", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
	os.Exit(0)
}
func TestOpenCodeIsolatedServerEndToEnd(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	mainOC, mainOCPath := `{"$schema":"https://opencode.ai/config.json","mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-bot-token"}}}}}`, filepath.Join(ws, "opencode.json")
	tbMust(t, os.WriteFile(mainOCPath, []byte(mainOC), 0o600))
	captureFile := filepath.Join(tmp, "capture.jsonl")
	testBin, err := os.Executable()
	tbMust(t, err)
	wrapper, sh := filepath.Join(tmp, "fake-opencode"), fmt.Sprintf("#!/bin/sh\nexport PEBBLE_TEST_OC_HELPER=1\nexport PEBBLE_TEST_OC_CAPTURE=%q\nexec %q -test.run='^TestHelperOpenCodeServer$' -- \"$@\"\n", captureFile, testBin)
	tbMust(t, os.WriteFile(wrapper, []byte(sh), 0o755))
	t.Setenv("PEBBLE_API_TOKEN", "master-token-must-not-leak")
	t.Setenv("OPENCODE_BIN", wrapper)
	h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "shared.db"))
	h.killGrace = 100 * time.Millisecond
	defer h.Close()
	resMain, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Prompt: "main"})
	tbFailIf(t, err != nil || resMain.Text != "isolated ok", "main RunTurn failed: res=%+v err=%v", resMain, err)
	resCU, err := h.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, Prompt: "desktop task", MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_scoped", "PEBBLE_MCP_ROLE": "computer_use"}, ExtraEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_scoped", "PEBBLE_MCP_ROLE": "computer_use"}})
	tbFailIf(t, err != nil || resCU.Text != "isolated ok", "computer_use RunTurn failed: res=%+v err=%v", resCU, err)
	raw, err := os.ReadFile(captureFile)
	tbFailIf(t, err != nil, "read capture file: %v", err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	tbFailIf(t, len(lines) != 2, "expected 2 separate opencode serve launches (shared + isolated), got %d:\n%s", len(lines), raw)
	var rec1, rec2 map[string]any
	tbMust(t, json.Unmarshal([]byte(lines[0]), &rec1))
	tbMust(t, json.Unmarshal([]byte(lines[1]), &rec2))
	tbFailIf(t, rec1["pid"] == rec2["pid"], "expected isolated server to have a distinct PID from shared server: %v", rec1["pid"])
	tbFailIf(t, rec1["pebble_api_token"] != "", "shared opencode serve leaked inherited PEBBLE_API_TOKEN=%q", rec1["pebble_api_token"])
	tbFailIf(t, rec2["pebble_api_token"] != "pbl_s_cu_scoped" || rec2["pebble_mcp_role"] != "computer_use", "isolated opencode serve missing scoped env: %+v", rec2)
	isoCfgPath, _ := rec2["opencode_config"].(string)
	tbFailIf(t, isoCfgPath == "" || isoCfgPath == mainOCPath, "expected separate temp OPENCODE_CONFIG path, got %q", isoCfgPath)
	if _, err := os.Stat(filepath.Dir(isoCfgPath)); !os.IsNotExist(err) {
		t.Fatalf("expected isolated temp config dir %q cleaned up after turn, stat err=%v", filepath.Dir(isoCfgPath), err)
	}
	afterMain, _ := os.ReadFile(mainOCPath)
	tbFailIf(t, string(afterMain) != mainOC, "isolated turn modified main opencode.json:\n%s", afterMain)
}
func TestOpenCodeWaitAckFiltersByExecutionID(t *testing.T) {
	t.Parallel()
	evCh, promptNum, turn2Prompted := make(chan string, 16), atomic.Int32{}, make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			tbIf(flusher != nil, func() { flusher.Flush() })
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					tbIf(flusher != nil, func() { flusher.Flush() })
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_ack"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_ack/prompt":
			if n := promptNum.Add(1); n == 1 {
				_, _ = w.Write([]byte(`{"data":{"executionID":"exec-1"}}`))
				evCh <- `{"type":"session.text.delta","data":{"sessionID":"ses_ack","executionID":"exec-1","delta":"working"}}`
			} else {
				_, _ = w.Write([]byte(`{"data":{"executionID":"exec-2"}}`))
				turn2Prompted <- struct{}{}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_ack/interrupt":
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.execution.interrupted","data":{"sessionID":"ses_ack","executionID":"exec-0"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	h.interruptWait = 60 * time.Millisecond
	defer h.Close()
	bot := config.BotConfig{ID: "oc-ack", Workspace: t.TempDir()}
	ctx1, cancel1 := context.WithCancel(context.Background())
	res1, err1 := h.RunTurn(ctx1, RunOptions{Bot: bot, Prompt: "first", OnText: func(string) { cancel1() }})
	tbFailIf(t, err1 == nil || !strings.Contains(err1.Error(), "interrupted"), "Turn 1 expected interrupted error, got %v", err1)
	h.subsMu.Lock()
	_, armed := h.pendingInterrupt[res1.SessionID]
	h.subsMu.Unlock()
	tbFailNowIf(t, !armed, "stale exec-0 interrupted event prematurely cleared pendingInterrupt during waitAck")
	go func() {
		<-turn2Prompted
		evCh <- `{"type":"session.execution.interrupted","data":{"sessionID":"ses_ack"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_ack","executionID":"exec-2","text":"turn2 survived"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_ack","executionID":"exec-2"}}`
	}()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res2, err2 := h.RunTurn(ctx2, RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"})
	tbFailIf(t, err2 != nil || res2.Text != "turn2 survived", "Turn 2 failed after stale waitAck interrupt: res=%+v err=%v", res2, err2)
}
func TestOpenCodeResyncIdleRequiresActivityAndFetchesFinalMessage(t *testing.T) {
	t.Parallel()
	t.Run("idle before turn activity keeps waiting instead of returning empty", func(t *testing.T) {
		t.Parallel()
		dropSSE, prompted := make(chan struct{}), make(chan struct{}, 1)
		var sseCalls, statusChecks atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				call := sseCalls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				if call == 1 {
					<-prompted
					<-dropSSE
					return
				}
				deadline := time.Now().Add(3 * time.Second)
				for statusChecks.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_early_idle\",\"text\":\"real answer\"}}\n\n"))
				_, _ = w.Write([]byte("data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"ses_early_idle\"}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				<-r.Context().Done()
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_early_idle"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_early_idle/prompt":
				_, _ = w.Write([]byte(`{"data":{"executionID":"exec-early"}}`))
				prompted <- struct{}{}
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_early_idle":
				statusChecks.Add(1)
				_, _ = w.Write([]byte(`{"data":{"id":"ses_early_idle","status":"idle"}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_early_idle/message":
				_, _ = w.Write([]byte(`{"data":[{"info":{"role":"assistant","executionID":"exec-old"},"parts":[{"type":"text","text":"stale old reply"}]}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		close(dropSSE)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-early-idle", Workspace: t.TempDir()}, Prompt: "hi"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Text != "real answer", "res.Text = %q, want 'real answer'", res.Text)
	})
	t.Run("idle after dropped text.ended recovers full assistant message and usage", func(t *testing.T) {
		t.Parallel()
		dropSSE, prompted := make(chan struct{}), make(chan struct{}, 1)
		var sseCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				call := sseCalls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				if call == 1 {
					<-prompted
					_, _ = w.Write([]byte("data: {\"type\":\"session.text.delta\",\"data\":{\"sessionID\":\"ses_fetch\",\"executionID\":\"exec-f1\",\"delta\":\"partial\"}}\n\n"))
					tbIf(flusher != nil, func() { flusher.Flush() })
					<-dropSSE
					return
				}
				<-r.Context().Done()
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_fetch"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_fetch/prompt":
				_, _ = w.Write([]byte(`{"data":{"executionID":"exec-f1"}}`))
				prompted <- struct{}{}
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_fetch":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_fetch","status":"idle"}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_fetch/message":
				_, _ = w.Write([]byte(`{"data":[{"info":{"role":"assistant","executionID":"exec-f1","providerID":"anthropic","modelID":"claude-sonnet-4","cost":0.02,"tokens":{"input":120,"output":45,"cache":{"read":30,"write":10}}},"parts":[{"type":"text","text":"complete recovered message"}]}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		close(dropSSE)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res := tbVal(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-fetch", Workspace: t.TempDir()}, Prompt: "drop mid turn"}))(t, "RunTurn failed: %v")
		tbFailIf(t, res.Text != "complete recovered message", "res.Text = %q, want 'complete recovered message'", res.Text)
		tbFailIf(t, res.Usage.InputTokens != 120 || res.Usage.OutputTokens != 45 || res.Usage.CacheReadTokens != 30, "expected recovered usage, got %+v", res.Usage)
	})
	t.Run("idle after dropped SSE with no text and missing message endpoint fails closed", func(t *testing.T) {
		t.Parallel()
		dropSSE, prompted := make(chan struct{}), make(chan struct{}, 1)
		var sseCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				call := sseCalls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				if call == 1 {
					<-prompted
					_, _ = w.Write([]byte("data: {\"type\":\"session.tool.input.started\",\"data\":{\"sessionID\":\"ses_empty\",\"name\":\"bash\"}}\n\n"))
					tbIf(flusher != nil, func() { flusher.Flush() })
					<-dropSSE
					return
				}
				<-r.Context().Done()
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_empty"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_empty/prompt":
				_, _ = w.Write([]byte(`{}`))
				prompted <- struct{}{}
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_empty":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_empty","status":"idle"}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		close(dropSSE)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tbFailNowIf(t, tbDrop1(h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-empty", Workspace: t.TempDir()}, Prompt: "drop with no text"})) == nil, "expected error when SSE dropped with no recovered final output, got nil")
	})
}
func TestOpenCodeAgentSwitchErrorAndFormRepliedNestedID(t *testing.T) {
	t.Parallel()
	t.Run("non-404 /agent error propagates and is not cached in appliedAgent", func(t *testing.T) {
		t.Parallel()
		var agentCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				<-r.Context().Done()
			case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_ag":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_ag"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_ag/agent":
				agentCalls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"agent switch boom"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-ag", Workspace: t.TempDir(), Agent: "plan"}, SessionID: "ses_ag", Prompt: "hi"})
		tbFailIf(t, err == nil || !strings.Contains(err.Error(), "switch agent"), "expected /agent 500 error to propagate, got %v", err)
		tbLazyF(t, agentCalls.Load() != 1, "expected 1 /agent call, got %d", func() []any { return []any{agentCalls.Load()} })
		if cached, ok := h.appliedAgent.Load("ses_ag"); ok && cached != "" {
			t.Fatalf("failed agent switch must not cache appliedAgent, got %q", cached)
		}
	})
	t.Run("form.replied with nested form.id cancels active form handler", func(t *testing.T) {
		t.Parallel()
		prompted, formStarted, formCancelled := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				<-prompted
				_, _ = w.Write([]byte("data: {\"type\":\"form.created\",\"data\":{\"sessionID\":\"ses_frm\",\"form\":{\"id\":\"frm_nested_1\",\"title\":\"Confirm\",\"fields\":[{\"key\":\"ok\",\"title\":\"Proceed?\",\"type\":\"confirm\"}]}}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				select {
				case <-formStarted:
				case <-r.Context().Done():
					return
				case <-time.After(2 * time.Second):
				}
				_, _ = w.Write([]byte("data: {\"type\":\"form.replied\",\"data\":{\"sessionID\":\"ses_frm\",\"form\":{\"id\":\"frm_nested_1\"}}}\n\n"))
				_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_frm\",\"text\":\"done\"}}\n\n"))
				_, _ = w.Write([]byte("data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"ses_frm\"}}\n\n"))
				tbIf(flusher != nil, func() { flusher.Flush() })
				<-r.Context().Done()
			case r.Method == http.MethodPost && r.URL.Path == "/api/session":
				_, _ = w.Write([]byte(`{"data":{"id":"ses_frm"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_frm/prompt":
				_, _ = w.Write([]byte(`{}`))
				prompted <- struct{}{}
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		h := NewOpenCodeHarness(srv.URL)
		defer h.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := h.RunTurn(ctx, RunOptions{
			Bot: config.BotConfig{ID: "oc-frm", Workspace: t.TempDir()}, Prompt: "ask form",
			OnQuestion: func(qctx context.Context, req QuestionRequest) (QuestionResponse, error) {
				select {
				case formStarted <- struct{}{}:
				default:
				}
				<-qctx.Done()
				select {
				case formCancelled <- struct{}{}:
				default:
				}
				return QuestionResponse{}, qctx.Err()
			},
		})
		tbFailIf(t, err != nil || res.Text != "done", "RunTurn failed: res=%+v err=%v", res, err)
		select {
		case <-formCancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("form.replied with nested form.id did not cancel active OnQuestion context")
		}
	})
}
func TestOpenCodeExternalServerIsolationBoundary(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	tbMust(t, os.MkdirAll(ws, 0o755))
	var extHits atomic.Int32
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		extHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer extSrv.Close()
	hNoBin := NewOpenCodeHarness(extSrv.URL)
	hNoBin.binary = filepath.Join(tmp, "nonexistent-opencode")
	t.Setenv("OPENCODE_BIN", hNoBin.binary)
	defer hNoBin.Close()
	tbFailNowIf(t, hNoBin.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}}), "plain main-lane turn should reuse external opencode server")
	tbFailNowIf(t, hNoBin.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true}), "plain NoPool turn without role/task/probe/text-only should reuse external opencode server")
	strictCases := []struct {
		name string
		opts RunOptions
	}{{"computer_use", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}}}, {"probe", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true, ProbeMode: true}}, {"text_only", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, NoPool: true, TextOnly: true}}, {"task_id", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true, ExtraEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_1"}}}}
	for _, tc := range strictCases {
		tbLazyF(t, !hNoBin.needsIsolatedServer(tc.opts), "%s must require isolated server even with external URL", func() []any { return []any{tc.name} })
		if _, err := hNoBin.RunTurn(context.Background(), tc.opts); err == nil || !strings.Contains(err.Error(), "cannot enforce isolated") {
			t.Fatalf("%s without local opencode binary must fail closed, got err=%v", tc.name, err)
		}
	}
	tbLazyF(t, extHits.Load() != 0, "strict isolated turns bypassed isolation and hit external server %d times", func() []any { return []any{extHits.Load()} })
	captureFile := filepath.Join(tmp, "capture-ext-iso.jsonl")
	testBin, err := os.Executable()
	tbMust(t, err)
	wrapper, sh := filepath.Join(tmp, "fake-opencode"), fmt.Sprintf("#!/bin/sh\nexport PEBBLE_TEST_OC_HELPER=1\nexport PEBBLE_TEST_OC_CAPTURE=%q\nexec %q -test.run='^TestHelperOpenCodeServer$' -- \"$@\"\n", captureFile, testBin)
	tbMust(t, os.WriteFile(wrapper, []byte(sh), 0o755))
	t.Setenv("OPENCODE_BIN", wrapper)
	hWithBin := NewOpenCodeHarness(extSrv.URL)
	hWithBin.killGrace = 100 * time.Millisecond
	defer hWithBin.Close()
	res, err := hWithBin.RunTurn(context.Background(), RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, NoPool: true, TextOnly: true, Prompt: "summarize", MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}})
	tbFailIf(t, err != nil || res.Text != "isolated ok", "TextOnly isolated server turn failed: res=%+v err=%v", res, err)
	tbLazyF(t, extHits.Load() != 0, "TextOnly turn hit external server %d times instead of isolated local server", func() []any { return []any{extHits.Load()} })
	raw := tbVal(os.ReadFile(captureFile))(t, "read capture file: %v")
	tbFailIf(t, !strings.Contains(string(raw), `\"servers\":{}`), "expected empty MCP servers in TextOnly isolated opencode config, got:\n%s", raw)
}
func TestOpenCodeIsolatedSubtaskSystemPromptAppendStripsParentPEBBLE(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgWS, worktreeWS := filepath.Join(tmp, "bot-home"), filepath.Join(tmp, "worktree-1")
	tbMust(t, os.MkdirAll(cfgWS, 0o755))
	tbMust(t, os.MkdirAll(worktreeWS, 0o755))
	platPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\nYou are always the Coordinator.\n"), 0o644))
	homeOC := `{"$schema":"https://opencode.ai/config.json","instructions":["_shared/PEBBLE.md","parent-extra.md"],"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"parent-token"}},"github":{"type":"local","command":["gh-mcp"]}}}}`
	tbMust(t, os.WriteFile(filepath.Join(cfgWS, "opencode.json"), []byte(homeOC), 0o600))
	h := NewOpenCodeHarness("http://127.0.0.1:9999")
	defer h.Close()
	subPrompt := "# Pebble Sub-bot Worker Guide\n- Execute only the assigned slice."
	subOpts := RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: worktreeWS}, ConfigWorkspace: cfgWS, PlatformInstructionsPath: platPath, SystemPromptAppend: subPrompt, MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "pbl_s_sub", "PEBBLE_TASK_ID": "tsk_sub_1"}, ExtraEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_sub_1"}}
	tbFailNowIf(t, !h.requiresStrictIsolation(subOpts) || !h.needsIsolatedServer(subOpts), "expected subtask with SystemPromptAppend/PEBBLE_TASK_ID to require strict isolation")
	tbFailNowIf(t, !h.requiresStrictIsolation(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: cfgWS}, SystemPromptAppend: subPrompt}), "expected SystemPromptAppend alone to require strict isolation")
	tbFailNowIf(t, !h.requiresStrictIsolation(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: cfgWS}, MCPEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_mcp"}}), "expected MCPEnv PEBBLE_TASK_ID to require strict isolation")
	isoDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(subOpts)
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig subtask failed: %v", err)
	defer os.RemoveAll(isoDir)
	var doc struct {
		Instructions []string `json:"instructions"`
		MCP          struct {
			Servers map[string]map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(cfgJSON, &doc); err != nil {
		t.Fatalf("unmarshal subtask opencode.json: %v\n%s", err, cfgJSON)
	}
	tbLazyF(t, len(doc.Instructions) != 1, "expected exactly 1 isolated instruction file, got %+v", func() []any { return []any{doc.Instructions} })
	wantInstrPath := filepath.Join(isoDir, "instructions.md")
	tbFailIf(t, doc.Instructions[0] != wantInstrPath, "instructions[0] = %q, want %q", doc.Instructions[0], wantInstrPath)
	instrRaw, err := os.ReadFile(wantInstrPath)
	tbFailIf(t, err != nil, "read isolated instructions.md: %v", err)
	tbFailIf(t, strings.TrimSpace(string(instrRaw)) != subPrompt, "instructions.md content = %q, want %q", string(instrRaw), subPrompt)
	tbFailIf(t, strings.Contains(string(cfgJSON), "PEBBLE.md") || strings.Contains(string(cfgJSON), "parent-extra.md"), "subtask opencode.json must strip parent instructions, got:\n%s", cfgJSON)
	tbFailIf(t, doc.MCP.Servers["github"] == nil || doc.MCP.Servers["pebble"] == nil, "expected non-pebble MCP servers preserved alongside scoped pebble server: %s", cfgJSON)
	isoDir2, _, cfgJSON2, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: worktreeWS}, ConfigWorkspace: cfgWS, PlatformInstructionsPath: platPath, MCPEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_no_prompt"}})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig task-only failed: %v", err)
	defer os.RemoveAll(isoDir2)
	var doc2 struct {
		Instructions []string `json:"instructions"`
	}
	tbMust(t, json.Unmarshal(cfgJSON2, &doc2))
	tbFailIf(t, doc2.Instructions == nil || len(doc2.Instructions) != 0, "expected explicit empty instructions array for task without SystemPromptAppend, got %#v (%s)", doc2.Instructions, cfgJSON2)
	tbFailIf(t, strings.Contains(string(cfgJSON2), "PEBBLE.md") || strings.Contains(string(cfgJSON2), "parent-extra.md"), "task-only opencode.json leaked parent instructions:\n%s", cfgJSON2)
	isoDir3, _, cfgJSON3, err := buildIsolatedOpenCodeConfig(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: cfgWS}, TextOnly: true, SystemPromptAppend: "MUST_NOT_WRITE"})
	tbFailIf(t, err != nil, "buildIsolatedOpenCodeConfig textOnly failed: %v", err)
	defer os.RemoveAll(isoDir3)
	if _, statErr := os.Stat(filepath.Join(isoDir3, "instructions.md")); !os.IsNotExist(statErr) {
		t.Fatalf("TextOnly mode must not write instructions.md, stat err=%v", statErr)
	}
	tbFailIf(t, strings.Contains(string(cfgJSON3), "instructions.md"), "TextOnly opencode.json unexpectedly referenced instructions.md:\n%s", cfgJSON3)
}
func TestOpenCodePersistentTaskConfigDirIsDeterministicAndCleanable(t *testing.T) {
	t.Parallel()
	ws, taskID := t.TempDir(), "tsk_persist_cache_test_99"
	defer CleanupOpenCodeTaskConfig(taskID)
	opts := RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, SystemPromptAppend: "Scoped worker instructions", ExtraEnv: map[string]string{"PEBBLE_TASK_ID": taskID}}
	dir1, cfg1, raw1, err := buildIsolatedOpenCodeConfig(opts)
	tbFailIf(t, err != nil, "first buildIsolatedOpenCodeConfig: %v", err)
	dir2, cfg2, raw2, err := buildIsolatedOpenCodeConfig(opts)
	tbFailIf(t, err != nil, "second buildIsolatedOpenCodeConfig: %v", err)
	tbFailIf(t, dir1 != dir2 || cfg1 != cfg2 || string(raw1) != string(raw2), "persistent task config must be deterministic across turns: dir1=%q dir2=%q", dir1, dir2)
	tbLazyF(t, dir1 != OpenCodeTaskConfigDir(taskID), "dir1=%q, want OpenCodeTaskConfigDir=%q", func() []any { return []any{dir1, OpenCodeTaskConfigDir(taskID)} })
	tbFailIf(t, !isPersistentOpenCodeTaskDir(opts), "expected persistent task dir flag true")
	tbFailIf(t, isPersistentOpenCodeTaskDir(RunOptions{Bot: opts.Bot, Ephemeral: true, ExtraEnv: opts.ExtraEnv}), "ephemeral runs must not use persistent task dir")
	CleanupOpenCodeTaskConfig(taskID)
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected CleanupOpenCodeTaskConfig to remove %q, stat err=%v", dir1, err)
	}
}
func TestOpenCodeEmptyFormFallbackAndCancelledPerm(t *testing.T) {
	t.Parallel()
	prompted := make(chan struct{}, 1)
	var permReplyBody, formReplyBody string
	var mu sync.Mutex
	permReplied := make(chan struct{}, 1)
	formReplied := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			<-prompted
			_, _ = w.Write([]byte("data: {\"type\":\"permission.asked\",\"data\":{\"id\":\"p_cancel\",\"sessionID\":\"ses_fb\",\"action\":\"bash\",\"resources\":[\"ls\"]}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			<-permReplied
			_, _ = w.Write([]byte("data: {\"type\":\"form.created\",\"data\":{\"sessionID\":\"ses_fb\",\"form\":{\"id\":\"frm_empty\",\"title\":\"Enter deploy tag\",\"fields\":[]}}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			<-formReplied
			_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_fb\",\"text\":\"all-good\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"ses_fb\"}}\n\n"))
			tbIf(flusher != nil, func() { flusher.Flush() })
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_fb"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_fb/prompt":
			_, _ = w.Write([]byte(`{}`))
			prompted <- struct{}{}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_fb/permission/p_cancel/reply":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			permReplyBody = string(b)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			permReplied <- struct{}{}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_fb/form/frm_empty/reply":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			formReplyBody = string(b)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			formReplied <- struct{}{}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	var gotQ QuestionRequest
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := h.RunTurn(ctx, RunOptions{
		Bot: config.BotConfig{ID: "oc-fb", Workspace: t.TempDir(), PermissionMode: config.PermissionModeAsk}, Prompt: "go",
		OnPermission: func(_ context.Context, _ PermissionRequest) (PermissionResponse, error) {
			return PermissionResponse{Decision: "cancelled", Reason: "card expired"}, nil
		},
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			gotQ = req
			return QuestionResponse{Answers: map[string]any{"answer": "v2.0"}}, nil
		},
	})
	tbFailIf(t, err != nil || res.Text != "all-good", "RunTurn failed: res=%+v err=%v", res, err)
	tbFailIf(t, len(gotQ.Fields) != 1 || gotQ.Fields[0].Title != "Enter deploy tag" || gotQ.Fields[0].Type != "text", "unexpected fallback QuestionRequest: %+v", gotQ)
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, !strings.Contains(permReplyBody, "transient interruption"), "expected transient interruption message in permission reply, got: %s", permReplyBody)
	tbFailIf(t, !strings.Contains(formReplyBody, `"v2.0"`), "expected fallback form answer in reply, got: %s", formReplyBody)
}

func TestOpenCodeToolSuccessEventAndSSETypes(t *testing.T) {
	t.Parallel()
	hasSuccess, hasFailed := false, false
	for _, et := range ocEventTypes {
		if et == "session.tool.success" {
			hasSuccess = true
		}
		if et == "session.tool.failed" {
			hasFailed = true
		}
	}
	tbFailIf(t, !hasSuccess, "ocEventTypes missing session.tool.success: %v", ocEventTypes)
	tbFailIf(t, !hasFailed, "ocEventTypes missing session.tool.failed: %v", ocEventTypes)

	var gotTypes []string
	var mu sync.Mutex
	prompted := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			mu.Lock()
			gotTypes = append([]string(nil), r.URL.Query()["types"]...)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-prompted:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte("data: {\"type\":\"session.tool.input.started\",\"data\":{\"sessionID\":\"ses-tool-ok\",\"executionID\":\"exec-1\",\"id\":\"call-1\",\"name\":\"bash\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"session.tool.success\",\"data\":{\"sessionID\":\"ses-tool-ok\",\"executionID\":\"exec-1\",\"id\":\"call-1\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses-tool-ok\",\"executionID\":\"exec-1\",\"text\":\"tool done\"}}\n\n"))
			_, _ = w.Write([]byte("data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"ses-tool-ok\",\"executionID\":\"exec-1\"}}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses-tool-ok"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses-tool-ok/prompt":
			_, _ = w.Write([]byte(`{"data":{"executionID":"exec-1"}}`))
			select {
			case prompted <- struct{}{}:
			default:
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := h.RunTurn(ctx, RunOptions{Bot: config.BotConfig{ID: "oc-tool", Workspace: t.TempDir()}, Prompt: "run tool"})
	tbFailIf(t, err != nil, "RunTurn failed: %v", err)
	tbFailIf(t, res.Text != "tool done" || len(res.Tools) != 1 || res.Tools[0] != "bash", "unexpected result: %+v", res)
	mu.Lock()
	typesJoined := strings.Join(gotTypes, ",")
	mu.Unlock()
	tbFailIf(t, !strings.Contains(typesJoined, "session.tool.success"), "SSE types query missing session.tool.success: %q", typesJoined)
	tbFailIf(t, !strings.Contains(typesJoined, "session.tool.failed"), "SSE types query missing session.tool.failed: %q", typesJoined)
}

func TestOpenCodeListCommandsExcludesShareUnshare(t *testing.T) {
	t.Parallel()
	h := NewOpenCodeHarness("")
	cmds, err := h.ListCommands(context.Background(), config.BotConfig{ID: "oc-cmd", Workspace: t.TempDir()})
	tbFailIf(t, err != nil, "ListCommands failed: %v", err)
	for _, c := range cmds {
		tbFailIf(t, c.Name == "share" || c.Name == "unshare", "retired builtin %q must not be present in OpenCode commands", c.Name)
	}
	assertHasCommand(t, cmds, "compact")
	assertHasCommand(t, cmds, "models")
}

func TestOpenCodeModelsEmptyRetryAndNoCachePoisoning(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	calls := 0
	returnModelsAfter := 2 // 1st call empty, 2nd call (retry) returns models
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		case "/api/model":
			mu.Lock()
			calls++
			c := calls
			threshold := returnModelsAfter
			mu.Unlock()
			if c < threshold {
				_, _ = w.Write([]byte(`{"data":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5","providerID":"openai","contextWindow":200000}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Case 1: Empty on first call, populated on single retry within Models().
	h1 := NewOpenCodeHarness(srv.URL)
	h1.modelRetryDelay = time.Millisecond
	defer h1.Close()
	models1, err := h1.Models(context.Background())
	tbFailIf(t, err != nil, "Models() retry failed: %v", err)
	tbFailIf(t, len(models1) != 1 || models1[0] != "openai/gpt-5", "expected retried model list, got %v", models1)

	// Case 2: Empty on both initial attempts must NOT poison cache; subsequent call succeeds once ready.
	mu.Lock()
	calls = 0
	returnModelsAfter = 3
	mu.Unlock()
	h2 := NewOpenCodeHarness(srv.URL)
	h2.modelRetryDelay = time.Millisecond
	defer h2.Close()
	emptyModels, err := h2.Models(context.Background())
	tbFailIf(t, err != nil, "first Models() call errored: %v", err)
	tbFailIf(t, len(emptyModels) != 0, "expected empty models before plugins load, got %v", emptyModels)
	_, poisoned := h2.modelsCache.peek()
	tbFailIf(t, poisoned, "empty model list must not poison modelsCache")
	readyModels, err := h2.Models(context.Background())
	tbFailIf(t, err != nil, "second Models() call errored: %v", err)
	tbFailIf(t, len(readyModels) != 1 || readyModels[0] != "openai/gpt-5", "expected models on subsequent call, got %v", readyModels)
}

func TestOpenCodeEventLoopUnfilteredFallbackOn400(t *testing.T) {
	t.Parallel()
	for _, et := range ocEventTypes {
		tbFailIf(t, et == "todo.updated" || et == "session.todo.updated", "ocEventTypes must omit unsupported OpenCode v2.4.0 event type %q", et)
	}
	var filteredCalls, unfilteredCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/event" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(r.URL.Query()["types"]) > 0 {
			filteredCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"_tag":"InvalidRequestError","kind":"Query","message":"unsupported event type"}`))
			return
		}
		unfilteredCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
		tbIf(flusher != nil, func() { flusher.Flush() })
		<-r.Context().Done()
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()
	ocSrv := &ocServer{baseURL: srv.URL, password: "pw", down: make(chan struct{}), resyncCh: make(chan struct{}), subs: make(map[string]*ocSub)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	go h.eventLoop(ctx, ocSrv, ready)

	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatalf("eventLoop did not fall back to unfiltered /api/event after HTTP 400 (filtered=%d unfiltered=%d)", filteredCalls.Load(), unfilteredCalls.Load())
	}
	tbFailIf(t, filteredCalls.Load() != 1, "expected 1 filtered attempt before fallback, got %d", filteredCalls.Load())
	tbFailIf(t, unfilteredCalls.Load() < 1, "expected unfiltered /api/event fallback attempt")
}

func TestOpenCodeInjectsPebbleMCPTimeout(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	tmpDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot:        config.BotConfig{ID: "oc-to", Workspace: ws},
		MCPCommand: []string{"pebble", "mcp", "--bot-id", "oc-to"},
	})
	tbMustf(t, err, "buildIsolatedOpenCodeConfig: %v")
	defer os.RemoveAll(tmpDir)
	var doc struct {
		MCP struct {
			Servers map[string]map[string]any `json:"servers"`
		} `json:"mcp"`
	}
	tbMustf(t, json.Unmarshal(cfgJSON, &doc), "unmarshal opencode config: %v", string(cfgJSON))
	pebbleSrv := doc.MCP.Servers["pebble"]
	if pebbleSrv == nil {
		t.Fatalf("expected pebble MCP server in opencode config: %s", cfgJSON)
	}
	tbFailIf(t, pebbleSrv["timeout"] != float64(86400000), "expected pebble MCP timeout=86400000, got %#v", pebbleSrv["timeout"])
}



