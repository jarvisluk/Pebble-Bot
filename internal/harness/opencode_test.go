package harness

import (
	"context"
	"encoding/json"
	"fmt"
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

	"bot-hub/internal/config"
)

func TestOpenCodeQuestionCardFlow(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		replies  []map[string]any
		cancels  []string
		evCh     = make(chan string, 16)
		prompted = make(chan struct{}, 1)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))

		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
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
		Bot:    config.BotConfig{ID: "b1", Workspace: t.TempDir()},
		Prompt: "ask",
		OnQuestion: func(_ context.Context, req QuestionRequest) (QuestionResponse, error) {
			gotReq = req
			return QuestionResponse{Answers: map[string]any{"q0": "tea"}}, nil
		},
	})
	if err != nil {
		t.Fatalf("RunTurn reply failed: %v", err)
	}
	if res.Text != "选择了茶" {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	if gotReq.ID != "frm_1" || len(gotReq.Fields) != 1 || gotReq.Fields[0].Key != "q0" {
		t.Fatalf("unexpected QuestionRequest: %+v", gotReq)
	}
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
	res2, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: t.TempDir()},
		Prompt: "ask unattended",
	})
	if err != nil {
		t.Fatalf("RunTurn unattended failed: %v", err)
	}
	if res2.Text != "已跳过" {
		t.Fatalf("unexpected text: %q", res2.Text)
	}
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
	if err != nil || len(cmds) < 3 {
		t.Fatalf("expected compact+review+pdf commands, got %+v err=%v", cmds, err)
	}

	resReview, err := h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "/review src/main.go"})
	if err != nil {
		t.Fatalf("command RunTurn failed: %v", err)
	}
	if _, err := h.RunTurn(ctx, RunOptions{
		Bot:         bot,
		SessionID:   resReview.SessionID,
		Prompt:      "/unknown fallback",
		Attachments: []Attachment{{ID: "a1", Kind: "file", Name: "doc.txt", Path: "/tmp/doc.txt", WorkspacePath: ".uploads/doc.txt"}},
	}); err != nil {
		t.Fatalf("fallback RunTurn failed: %v", err)
	}
	resCompact, err := h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: resReview.SessionID, Prompt: "/compact"})
	if err != nil {
		t.Fatalf("compact RunTurn failed: %v", err)
	}
	if resCompact.Text == "" {
		t.Fatalf("expected non-empty compact result text")
	}

	mu.Lock()
	joined := strings.Join(hits, "|")
	mu.Unlock()
	if !strings.Contains(joined, "command:review") || !strings.Contains(joined, "command:unknown") || !strings.Contains(joined, "files=1") || !strings.Contains(joined, "compact") {
		t.Fatalf("unexpected hit sequence: %s", joined)
	}
}

func TestOpenCodeCompactRejectsMissingOrGoneSession(t *testing.T) {
	t.Parallel()
	var sessionCreateCount atomic.Int32
	var getStatus atomic.Int32
	var modelStatus atomic.Int32
	var compactStatus atomic.Int32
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
			if getStatus.Load() == http.StatusOK {
				_, _ = w.Write([]byte(`{"id":"ses_gone"}`))
			}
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

	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, Prompt: "/compact"}); err == nil {
		t.Fatal("expected error when compacting with empty SessionID")
	}

	getStatus.Store(http.StatusNotFound)
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"}); err == nil {
		t.Fatal("expected error when session lookup returns 404 for /compact")
	}

	getStatus.Store(http.StatusOK)
	modelStatus.Store(http.StatusNotFound)
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"}); err == nil {
		t.Fatal("expected error when /model returns 404 for /compact")
	}

	modelStatus.Store(http.StatusOK)
	compactStatus.Store(http.StatusNotFound)
	if _, err := h.RunTurn(ctx, RunOptions{Bot: bot, SessionID: "ses_gone", Prompt: "/compact"}); err == nil {
		t.Fatal("expected error when /compact endpoint returns 404")
	}

	if got := sessionCreateCount.Load(); got != 0 {
		t.Fatalf("/compact must never create a new empty session, got %d POST /api/session calls", got)
	}
	if _, stillCached := h.applied.Load("ses_gone"); stillCached {
		t.Fatal("expected h.applied[ses_gone] evicted after 404")
	}
}

func TestOpenCodeListCommandsSkipsColdStart(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "started")
	fakeOC := filepath.Join(tmp, "opencode")
	if err := os.WriteFile(fakeOC, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_BIN", fakeOC)

	h := NewOpenCodeHarness("")
	defer h.Close()

	cmds, err := h.ListCommands(context.Background(), config.BotConfig{ID: "b1", Workspace: tmp})
	if err != nil {
		t.Fatalf("ListCommands failed: %v", err)
	}
	if len(cmds) == 0 || cmds[0].Name != "compact" {
		t.Fatalf("expected builtin compact command, got %+v", cmds)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("ListCommands must not cold-start opencode serve when unstarted")
	}
}

func TestOpenCodeSkipsPreflightAndRecoversOn404(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var sessionGetCount atomic.Int32
	var sessionCreateCount atomic.Int32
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
	res1, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"}); err != nil {
		t.Fatal(err)
	}
	if got := sessionGetCount.Load(); got != 0 {
		t.Fatalf("expected 0 preflight GET /api/session calls for known session, got %d", got)
	}

	dropFirstSession.Store(true)
	res3, err := h.RunTurn(context.Background(), RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "third"})
	if err != nil {
		t.Fatalf("expected 404 recovery to succeed, got %v", err)
	}
	if res3.SessionID != "ses_2" || res3.Text != "recovered" {
		t.Fatalf("unexpected recovery result: %+v", res3)
	}
}

func TestOpenCodeListCommandsAndAgentsArrayAndLocalFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".opencode", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".opencode", "agents", "local-ag.md"), []byte("---\ndescription: 本地代理\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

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
	cmds, err := h.ListCommands(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasCommand(t, cmds, "arr-cmd")
	assertHasCommand(t, cmds, "arr-skill")
	assertHasCommand(t, cmds, "review")

	agents, err := h.ListAgents(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	assertHasAgent(t, agents, "build")
	assertHasAgent(t, agents, "local-ag")
	for _, a := range agents {
		if a.Name == "hidden-ag" {
			t.Fatalf("hidden agent should be filtered: %+v", agents)
		}
	}
}

func TestOpenCodePermissionFlowAndAgentSwitch(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	var (
		mu          sync.Mutex
		permReplies []map[string]any
		agentPosts  []map[string]any
		promptCount int
		prompted    = make(chan struct{}, 4)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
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
		Bot:    config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModePlan},
		Prompt: "plan",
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
		Bot:       config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModeAsk},
		SessionID: "ses_p1",
		Prompt:    "ask allow",
		OnPermission: func(_ context.Context, req PermissionRequest) (PermissionResponse, error) {
			if req.Kind != "shell" || req.RawInput["apiKey"] != "[REDACTED]" {
				t.Fatalf("unexpected perm req: %+v", req)
			}
			return PermissionResponse{Decision: "allow_once"}, nil
		},
	}); err != nil {
		t.Fatalf("turn 2 error: %v", err)
	}

	permCancelled := make(chan struct{})
	permEntered := make(chan struct{})
	go func() {
		<-prompted
		evCh <- `{"type":"permission.asked","data":{"id":"p2","sessionID":"ses_p1","action":"write","resources":["/tmp/x"]}}`
		<-permEntered
		evCh <- `{"type":"permission.replied","data":{"sessionID":"ses_p1","requestID":"p2","reply":"once"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_p1","text":"external reply"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_p1"}}`
	}()
	res3, err := h.RunTurn(context.Background(), RunOptions{
		Bot:       config.BotConfig{ID: "b1", Workspace: t.TempDir(), PermissionMode: config.PermissionModeAsk},
		SessionID: "ses_p1",
		Prompt:    "ask",
		OnPermission: func(pCtx context.Context, _ PermissionRequest) (PermissionResponse, error) {
			close(permEntered)
			<-pCtx.Done()
			close(permCancelled)
			return PermissionResponse{Decision: "cancelled"}, pCtx.Err()
		},
	})
	if err != nil {
		t.Fatalf("turn 3 error: %v", err)
	}
	if res3.Text != "external reply" {
		t.Fatalf("unexpected turn 3 text: %q", res3.Text)
	}
	select {
	case <-permCancelled:
	case <-time.After(time.Second):
		t.Fatal("permission.replied did not cancel pending OnPermission")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(permReplies) != 2 || permReplies[0]["decision"] != "reject" || permReplies[1]["decision"] != "once" {
		t.Fatalf("unexpected permission replies: %+v", permReplies)
	}
	if len(agentPosts) != 1 || agentPosts[0]["agent"] != "build" {
		t.Fatalf("expected agent switch back to build, got %+v", agentPosts)
	}
}

func TestOpenCodeModelsCLIAndMissingBinary(t *testing.T) {
	tmp := t.TempDir()
	fakeOC := filepath.Join(tmp, "opencode")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"models\" ]; then\n" +
		"  printf 'https://ignore.example.com/url\\n'\n" +
		"  printf 'openai/gpt-5\\n'\n" +
		"  printf 'anthropic/claude-sonnet-4\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(fakeOC, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OPENCODE_BIN", fakeOC)
	h := NewOpenCodeHarness("")
	defer h.Close()

	models, err := h.Models(context.Background())
	if err != nil {
		t.Fatalf("expected CLI models without error, got %v", err)
	}
	if len(models) != 2 || models[0] != "openai/gpt-5" || models[1] != "anthropic/claude-sonnet-4" {
		t.Fatalf("unexpected parsed opencode models: %#v", models)
	}

	t.Setenv("OPENCODE_BIN", filepath.Join(tmp, "missing-opencode"))
	hMissing := NewOpenCodeHarness("")
	defer hMissing.Close()
	modelsMissing, err := hMissing.Models(context.Background())
	if err != nil {
		t.Fatalf("expected nil error when opencode binary is missing, got %v", err)
	}
	if len(modelsMissing) != 0 {
		t.Fatalf("expected empty models when opencode binary is missing, got %#v", modelsMissing)
	}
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
		if !strings.HasSuffix(got, filepath.Join("pebble", "opencode.db")) {
			t.Fatalf("fallback path %q should end with pebble/opencode.db", got)
		}
		if strings.Contains(got, filepath.Join(".local", "share", "opencode")) {
			t.Fatalf("fallback path %q must not point inside user shared opencode dir", got)
		}
	}
}

func TestOpenCodeIsolatesDBEnvInModelsAndServe(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "nested", "state", "opencode.db")
	captureFile := filepath.Join(tmp, "captured.env")
	fakeOC := filepath.Join(tmp, "opencode")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"models\" ]; then\n" +
		"  printf '%s|%s\\n' \"$OPENCODE_DB\" \"$OPENCODE_DISABLE_CHANNEL_DB\" > " + fmt.Sprintf("%q", captureFile) + "\n" +
		"  printf 'anthropic/claude-sonnet-4\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	if err := os.WriteFile(fakeOC, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OPENCODE_BIN", fakeOC)
	t.Setenv("OPENCODE_DB", "")
	t.Setenv("OPENCODE_DISABLE_CHANNEL_DB", "")

	h := NewOpenCodeHarnessWithDB("", dbPath)
	defer h.Close()

	models, err := h.Models(context.Background())
	if err != nil {
		t.Fatalf("Models failed: %v", err)
	}
	if len(models) != 1 || models[0] != "anthropic/claude-sonnet-4" {
		t.Fatalf("unexpected models: %#v", models)
	}
	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	if got, want := strings.TrimSpace(string(raw)), dbPath+"|1"; got != want {
		t.Fatalf("models env captured %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Dir(dbPath)); err != nil {
		t.Fatalf("expected isolated DB parent dir to exist: %v", err)
	}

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
				_, err := h.RunTurn(context.Background(), RunOptions{
					Bot:    config.BotConfig{ID: "oc-wake", Workspace: t.TempDir()},
					Prompt: "stay open",
				})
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
				if err == nil || !strings.Contains(err.Error(), "stopped") {
					t.Fatalf("expected server stopped error on %s, got %v", action, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("RunTurn hung after %s()", action)
			}
		})
	}
}

func TestOpenCodeSSEReconnectRecoversCompletedTurn(t *testing.T) {
	t.Parallel()
	var (
		dropSSE  = make(chan struct{})
		prompted = make(chan struct{}, 1)
		sseCalls atomic.Int32
		doneFlag atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			call := sseCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			if call == 1 {
				<-prompted
				_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_drop\",\"text\":\"partial before drop\"}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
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

	go func() {
		time.Sleep(150 * time.Millisecond)
		doneFlag.Store(true)
		close(dropSSE)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "oc-drop", Workspace: t.TempDir()},
		Prompt: "drop sse",
	})
	if err != nil {
		t.Fatalf("expected status re-check on SSE drop to recover turn, got err: %v", err)
	}
	if res.Text != "partial before drop" {
		t.Fatalf("res.Text = %q, want 'partial before drop'", res.Text)
	}
}

func TestOpenCodeLateInterruptedDoesNotAbortNextTurn(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	promptNum := atomic.Int32{}
	interruptSeen := atomic.Bool{}
	turn2Prompted := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_late"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_late/prompt":
			n := promptNum.Add(1)
			_, _ = w.Write([]byte(`{}`))
			if n == 1 {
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
	res1, err1 := h.RunTurn(ctx1, RunOptions{
		Bot:    bot,
		Prompt: "first",
		OnText: func(string) { cancel1() },
	})
	if err1 == nil || !strings.Contains(err1.Error(), "interrupted") {
		t.Fatalf("turn 1 expected interrupted error, got %v", err1)
	}
	if !interruptSeen.Load() {
		t.Fatal("expected Turn 1 cancellation to POST /interrupt")
	}

	go func() {
		<-turn2Prompted
		evCh <- `{"type":"session.execution.interrupted","data":{"sessionID":"ses_late"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_late","text":"turn2 ok"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_late"}}`
	}()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res2, err2 := h.RunTurn(ctx2, RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"})
	if err2 != nil {
		t.Fatalf("late interrupted from Turn 1 aborted Turn 2: %v", err2)
	}
	if res2.Text != "turn2 ok" {
		t.Fatalf("Turn 2 text = %q, want 'turn2 ok'", res2.Text)
	}
}

func TestOpenCodeEnsureDoesNotBlockCloseAndEscalatesSIGKILL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell signal test")
	}
	t.Parallel()
	acquireShellSlot(t)

	t.Run("close interrupts ensure without blocking on h.mu", func(t *testing.T) {
		tmp := t.TempDir()
		fakeOC := filepath.Join(tmp, "opencode-hang")
		if err := os.WriteFile(fakeOC, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
			t.Fatal(err)
		}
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
			if err == nil {
				t.Fatal("expected ensure() to fail after Close()")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ensure() did not exit promptly after Close()")
		}
	})

	t.Run("SIGKILL escalation when child ignores SIGTERM", func(t *testing.T) {
		cmd := exec.Command("/bin/sh", "-c", `trap '' TERM; sleep 30`)
		configureProcessGroup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		time.Sleep(100 * time.Millisecond)

		start := time.Now()
		terminateProcessGroup(cmd, exited, 80*time.Millisecond)
		if time.Since(start) > 2*time.Second {
			t.Fatalf("terminateProcessGroup took too long: %v", time.Since(start))
		}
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
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	mainOC := `{"$schema":"https://opencode.ai/config.json","mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-bot-token"}},"custom":{"type":"local","command":["custom-mcp"]}}}}`
	mainOCPath := filepath.Join(ws, "opencode.json")
	if err := os.WriteFile(mainOCPath, []byte(mainOC), 0o600); err != nil {
		t.Fatal(err)
	}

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

	isoOpts := RunOptions{
		Bot:        config.BotConfig{ID: "b1", Workspace: ws},
		Ephemeral:  true,
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_only", "PEBBLE_MCP_ROLE": "computer_use"},
		ExtraEnv:   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_only", "PEBBLE_MCP_ROLE": "computer_use"},
	}
	if !h.needsIsolatedServer(isoOpts) {
		t.Fatal("expected computer_use ephemeral turn to require isolated opencode serve")
	}
	if h.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}}) {
		t.Fatal("normal main-lane turn should reuse shared opencode serve")
	}

	isoDir, cfgPath, cfgJSON, err := buildIsolatedOpenCodeConfig(isoOpts)
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig failed: %v", err)
	}
	defer os.RemoveAll(isoDir)

	afterMain, err := os.ReadFile(mainOCPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterMain) != mainOC {
		t.Fatalf("buildIsolatedOpenCodeConfig modified main opencode.json:\n%s", afterMain)
	}
	info, err := os.Stat(cfgPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on isolated opencode.json, got %v err=%v", info.Mode().Perm(), err)
	}
	if strings.Contains(string(cfgJSON), "main-bot-token") || strings.Contains(string(cfgJSON), "master-admin-secret") {
		t.Fatalf("isolated opencode.json leaked main/master token:\n%s", cfgJSON)
	}
	if strings.Contains(string(cfgJSON), "custom-mcp") {
		t.Fatalf("computer_use isolated opencode.json should not expose unrelated user MCP servers:\n%s", cfgJSON)
	}
	if !strings.Contains(string(cfgJSON), `"PEBBLE_API_TOKEN":"pbl_s_cu_only"`) || !strings.Contains(string(cfgJSON), `"PEBBLE_MCP_ROLE":"computer_use"`) {
		t.Fatalf("isolated opencode.json missing scoped computer_use MCPEnv:\n%s", cfgJSON)
	}
}

func TestOpenCodeIsolatedConfigInheritsConfigWorkspaceAndInstructions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgWS := filepath.Join(tmp, "bot-home")
	extWS := filepath.Join(tmp, "ext-worktree")
	if err := os.MkdirAll(cfgWS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(extWS, 0o755); err != nil {
		t.Fatal(err)
	}
	customDoc := filepath.Join(cfgWS, "custom-guide.md")
	if err := os.WriteFile(customDoc, []byte("# Custom Guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	platPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(platPath, []byte("# Pebble Platform Guide\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	homeOC := `{"$schema":"https://opencode.ai/config.json","instructions":["_shared/PEBBLE.md","custom-guide.md"],"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-home-token"}},"github":{"type":"local","command":["gh-mcp"]}}}}`
	homeOCPath := filepath.Join(cfgWS, "opencode.json")
	if err := os.WriteFile(homeOCPath, []byte(homeOC), 0o600); err != nil {
		t.Fatal(err)
	}

	h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "oc.db"))
	defer h.Close()

	opts := RunOptions{
		Bot:                      config.BotConfig{ID: "b-ext", Workspace: extWS},
		ConfigWorkspace:          cfgWS,
		PlatformInstructionsPath: platPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b-ext"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_ext_tok", "PEBBLE_RIPPLE_ID": "rip-oc"},
	}
	if !h.needsIsolatedServer(opts) {
		t.Fatal("expected external ConfigWorkspace turn to require isolated opencode serve")
	}

	isoDir, cfgPath, cfgJSON, err := buildIsolatedOpenCodeConfig(opts)
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig failed: %v", err)
	}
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
	if doc.MCP.Servers["github"] == nil || doc.MCP.Servers["pebble"] == nil {
		t.Fatalf("expected github and pebble servers inherited/scoped: %s", cfgJSON)
	}
	if strings.Contains(string(cfgJSON), "main-home-token") {
		t.Fatalf("isolated opencode.json leaked main-home-token:\n%s", cfgJSON)
	}
	if !strings.Contains(string(cfgJSON), "pbl_s_ext_tok") || !strings.Contains(string(cfgJSON), "rip-oc") {
		t.Fatalf("isolated opencode.json missing scoped MCPEnv:\n%s", cfgJSON)
	}
	var hasPlat, hasCustom bool
	for _, instr := range doc.Instructions {
		if instr == platPath {
			hasPlat = true
		}
		if instr == customDoc {
			hasCustom = true
		}
		if instr == "_shared/PEBBLE.md" {
			t.Fatalf("relative _shared/PEBBLE.md should be replaced by absolute PlatformInstructionsPath: %+v", doc.Instructions)
		}
	}
	if !hasPlat || !hasCustom {
		t.Fatalf("expected instructions to include %q and %q, got %+v", platPath, customDoc, doc.Instructions)
	}

	bareWS := filepath.Join(tmp, "bare-worktree")
	if err := os.MkdirAll(bareWS, 0o755); err != nil {
		t.Fatal(err)
	}
	isoDir2, _, cfgJSON2, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot:                      config.BotConfig{ID: "b-bare", Workspace: bareWS},
		NoPool:                   true,
		PlatformInstructionsPath: platPath,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b-bare"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_bare_tok"},
	})
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig bare failed: %v", err)
	}
	defer os.RemoveAll(isoDir2)
	var doc2 struct {
		Instructions []string `json:"instructions"`
	}
	if err := json.Unmarshal(cfgJSON2, &doc2); err != nil {
		t.Fatal(err)
	}
	if len(doc2.Instructions) != 1 || doc2.Instructions[0] != platPath {
		t.Fatalf("expected bare isolated instructions=[%q], got %+v", platPath, doc2.Instructions)
	}
}

func TestHelperOpenCodeServer(t *testing.T) {
	if os.Getenv("PEBBLE_TEST_OC_HELPER") != "1" {
		return
	}
	var port string
	for i := 0; i < len(os.Args); i++ {
		if os.Args[i] == "--port" && i+1 < len(os.Args) {
			port = os.Args[i+1]
		}
	}
	if port == "" {
		os.Exit(2)
	}
	if capture := os.Getenv("PEBBLE_TEST_OC_CAPTURE"); capture != "" {
		rec := map[string]any{
			"pid":              os.Getpid(),
			"pebble_api_token": os.Getenv("PEBBLE_API_TOKEN"),
			"pebble_mcp_role":  os.Getenv("PEBBLE_MCP_ROLE"),
			"opencode_config":  os.Getenv("OPENCODE_CONFIG"),
			"opencode_content": os.Getenv("OPENCODE_CONFIG_CONTENT"),
		}
		b, _ := json.Marshal(rec)
		f, err := os.OpenFile(capture, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
	evCh := make(chan string, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/api/event", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-evCh:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	})
	mux.HandleFunc("/api/session", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"id":"ses_iso"}}`))
	})
	mux.HandleFunc("/api/session/ses_iso/prompt", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"executionID":"exec-iso"}}`))
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_iso","executionID":"exec-iso","text":"isolated ok"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_iso","executionID":"exec-iso"}}`
	})
	mux.HandleFunc("/api/session/ses_iso", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
	os.Exit(0)
}

func TestOpenCodeIsolatedServerEndToEnd(t *testing.T) {
	acquireShellSlot(t)
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	mainOC := `{"$schema":"https://opencode.ai/config.json","mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"main-bot-token"}}}}}`
	mainOCPath := filepath.Join(ws, "opencode.json")
	if err := os.WriteFile(mainOCPath, []byte(mainOC), 0o600); err != nil {
		t.Fatal(err)
	}

	captureFile := filepath.Join(tmp, "capture.jsonl")
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(tmp, "fake-opencode")
	sh := fmt.Sprintf("#!/bin/sh\nexport PEBBLE_TEST_OC_HELPER=1\nexport PEBBLE_TEST_OC_CAPTURE=%q\nexec %q -test.run='^TestHelperOpenCodeServer$' -- \"$@\"\n", captureFile, testBin)
	if err := os.WriteFile(wrapper, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PEBBLE_API_TOKEN", "master-token-must-not-leak")
	t.Setenv("OPENCODE_BIN", wrapper)
	h := NewOpenCodeHarnessWithDB("", filepath.Join(tmp, "shared.db"))
	h.killGrace = 100 * time.Millisecond
	defer h.Close()

	resMain, err := h.RunTurn(context.Background(), RunOptions{
		Bot:    config.BotConfig{ID: "b1", Workspace: ws},
		Prompt: "main",
	})
	if err != nil || resMain.Text != "isolated ok" {
		t.Fatalf("main RunTurn failed: res=%+v err=%v", resMain, err)
	}

	resCU, err := h.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "b1", Workspace: ws},
		Ephemeral:  true,
		Prompt:     "desktop task",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_scoped", "PEBBLE_MCP_ROLE": "computer_use"},
		ExtraEnv:   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_cu_scoped", "PEBBLE_MCP_ROLE": "computer_use"},
	})
	if err != nil || resCU.Text != "isolated ok" {
		t.Fatalf("computer_use RunTurn failed: res=%+v err=%v", resCU, err)
	}

	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 separate opencode serve launches (shared + isolated), got %d:\n%s", len(lines), raw)
	}
	var rec1, rec2 map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &rec2); err != nil {
		t.Fatal(err)
	}
	if rec1["pid"] == rec2["pid"] {
		t.Fatalf("expected isolated server to have a distinct PID from shared server: %v", rec1["pid"])
	}
	if rec1["pebble_api_token"] != "" {
		t.Fatalf("shared opencode serve leaked inherited PEBBLE_API_TOKEN=%q", rec1["pebble_api_token"])
	}
	if rec2["pebble_api_token"] != "pbl_s_cu_scoped" || rec2["pebble_mcp_role"] != "computer_use" {
		t.Fatalf("isolated opencode serve missing scoped env: %+v", rec2)
	}
	isoCfgPath, _ := rec2["opencode_config"].(string)
	if isoCfgPath == "" || isoCfgPath == mainOCPath {
		t.Fatalf("expected separate temp OPENCODE_CONFIG path, got %q", isoCfgPath)
	}
	if _, err := os.Stat(filepath.Dir(isoCfgPath)); !os.IsNotExist(err) {
		t.Fatalf("expected isolated temp config dir %q cleaned up after turn, stat err=%v", filepath.Dir(isoCfgPath), err)
	}
	afterMain, _ := os.ReadFile(mainOCPath)
	if string(afterMain) != mainOC {
		t.Fatalf("isolated turn modified main opencode.json:\n%s", afterMain)
	}
}

func TestOpenCodeWaitAckFiltersByExecutionID(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	promptNum := atomic.Int32{}
	turn2Prompted := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_ack"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_ack/prompt":
			n := promptNum.Add(1)
			if n == 1 {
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
	res1, err1 := h.RunTurn(ctx1, RunOptions{
		Bot:    bot,
		Prompt: "first",
		OnText: func(string) { cancel1() },
	})
	if err1 == nil || !strings.Contains(err1.Error(), "interrupted") {
		t.Fatalf("Turn 1 expected interrupted error, got %v", err1)
	}

	h.subsMu.Lock()
	_, armed := h.pendingInterrupt[res1.SessionID]
	h.subsMu.Unlock()
	if !armed {
		t.Fatal("stale exec-0 interrupted event prematurely cleared pendingInterrupt during waitAck")
	}

	go func() {
		<-turn2Prompted
		evCh <- `{"type":"session.execution.interrupted","data":{"sessionID":"ses_ack"}}`
		evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_ack","executionID":"exec-2","text":"turn2 survived"}}`
		evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_ack","executionID":"exec-2"}}`
	}()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	res2, err2 := h.RunTurn(ctx2, RunOptions{Bot: bot, SessionID: res1.SessionID, Prompt: "second"})
	if err2 != nil || res2.Text != "turn2 survived" {
		t.Fatalf("Turn 2 failed after stale waitAck interrupt: res=%+v err=%v", res2, err2)
	}
}

func TestOpenCodeResyncIdleRequiresActivityAndFetchesFinalMessage(t *testing.T) {
	t.Parallel()

	t.Run("idle before turn activity keeps waiting instead of returning empty", func(t *testing.T) {
		t.Parallel()
		dropSSE := make(chan struct{})
		prompted := make(chan struct{}, 1)
		var sseCalls atomic.Int32
		var statusChecks atomic.Int32

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				call := sseCalls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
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
				if flusher != nil {
					flusher.Flush()
				}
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

		go func() {
			time.Sleep(80 * time.Millisecond)
			close(dropSSE)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := h.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "oc-early-idle", Workspace: t.TempDir()},
			Prompt: "hi",
		})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if res.Text != "real answer" {
			t.Fatalf("res.Text = %q, want 'real answer'", res.Text)
		}
	})

	t.Run("idle after dropped text.ended recovers full assistant message and usage", func(t *testing.T) {
		t.Parallel()
		dropSSE := make(chan struct{})
		prompted := make(chan struct{}, 1)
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
				if flusher != nil {
					flusher.Flush()
				}
				if call == 1 {
					<-prompted
					_, _ = w.Write([]byte("data: {\"type\":\"session.text.delta\",\"data\":{\"sessionID\":\"ses_fetch\",\"executionID\":\"exec-f1\",\"delta\":\"partial\"}}\n\n"))
					if flusher != nil {
						flusher.Flush()
					}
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

		go func() {
			time.Sleep(100 * time.Millisecond)
			close(dropSSE)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := h.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "oc-fetch", Workspace: t.TempDir()},
			Prompt: "drop mid turn",
		})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if res.Text != "complete recovered message" {
			t.Fatalf("res.Text = %q, want 'complete recovered message'", res.Text)
		}
		if res.Usage.InputTokens != 120 || res.Usage.OutputTokens != 45 || res.Usage.CacheReadTokens != 30 {
			t.Fatalf("expected recovered usage, got %+v", res.Usage)
		}
	})

	t.Run("idle after dropped SSE with no text and missing message endpoint fails closed", func(t *testing.T) {
		t.Parallel()
		dropSSE := make(chan struct{})
		prompted := make(chan struct{}, 1)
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
				if flusher != nil {
					flusher.Flush()
				}
				if call == 1 {
					<-prompted
					_, _ = w.Write([]byte("data: {\"type\":\"session.tool.input.started\",\"data\":{\"sessionID\":\"ses_empty\",\"name\":\"bash\"}}\n\n"))
					if flusher != nil {
						flusher.Flush()
					}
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

		go func() {
			time.Sleep(100 * time.Millisecond)
			close(dropSSE)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := h.RunTurn(ctx, RunOptions{
			Bot:    config.BotConfig{ID: "oc-empty", Workspace: t.TempDir()},
			Prompt: "drop with no text",
		}); err == nil {
			t.Fatal("expected error when SSE dropped with no recovered final output, got nil")
		}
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
				if flusher != nil {
					flusher.Flush()
				}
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
		_, err := h.RunTurn(ctx, RunOptions{
			Bot:       config.BotConfig{ID: "oc-ag", Workspace: t.TempDir(), Agent: "plan"},
			SessionID: "ses_ag",
			Prompt:    "hi",
		})
		if err == nil || !strings.Contains(err.Error(), "switch agent") {
			t.Fatalf("expected /agent 500 error to propagate, got %v", err)
		}
		if agentCalls.Load() != 1 {
			t.Fatalf("expected 1 /agent call, got %d", agentCalls.Load())
		}
		if cached, ok := h.appliedAgent.Load("ses_ag"); ok && cached != "" {
			t.Fatalf("failed agent switch must not cache appliedAgent, got %q", cached)
		}
	})

	t.Run("form.replied with nested form.id cancels active form handler", func(t *testing.T) {
		t.Parallel()
		prompted := make(chan struct{}, 1)
		formCancelled := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/info":
				_, _ = w.Write([]byte(`{"ok":true}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				<-prompted
				_, _ = w.Write([]byte("data: {\"type\":\"form.created\",\"data\":{\"sessionID\":\"ses_frm\",\"form\":{\"id\":\"frm_nested_1\",\"title\":\"Confirm\",\"fields\":[{\"key\":\"ok\",\"title\":\"Proceed?\",\"type\":\"confirm\"}]}}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(40 * time.Millisecond)
				_, _ = w.Write([]byte("data: {\"type\":\"form.replied\",\"data\":{\"sessionID\":\"ses_frm\",\"form\":{\"id\":\"frm_nested_1\"}}}\n\n"))
				_, _ = w.Write([]byte("data: {\"type\":\"session.text.ended\",\"data\":{\"sessionID\":\"ses_frm\",\"text\":\"done\"}}\n\n"))
				_, _ = w.Write([]byte("data: {\"type\":\"session.execution.succeeded\",\"data\":{\"sessionID\":\"ses_frm\"}}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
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
			Bot:    config.BotConfig{ID: "oc-frm", Workspace: t.TempDir()},
			Prompt: "ask form",
			OnQuestion: func(qctx context.Context, req QuestionRequest) (QuestionResponse, error) {
				<-qctx.Done()
				select {
				case formCancelled <- struct{}{}:
				default:
				}
				return QuestionResponse{}, qctx.Err()
			},
		})
		if err != nil || res.Text != "done" {
			t.Fatalf("RunTurn failed: res=%+v err=%v", res, err)
		}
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
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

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

	if hNoBin.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}}) {
		t.Fatal("plain main-lane turn should reuse external opencode server")
	}
	if hNoBin.needsIsolatedServer(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true}) {
		t.Fatal("plain NoPool turn without role/task/probe/text-only should reuse external opencode server")
	}
	strictCases := []struct {
		name string
		opts RunOptions
	}{
		{"computer_use", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, MCPEnv: map[string]string{"PEBBLE_MCP_ROLE": "computer_use"}}},
		{"probe", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true, ProbeMode: true}},
		{"text_only", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, Ephemeral: true, NoPool: true, TextOnly: true}},
		{"task_id", RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: ws}, NoPool: true, ExtraEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_1"}}},
	}
	for _, tc := range strictCases {
		if !hNoBin.needsIsolatedServer(tc.opts) {
			t.Fatalf("%s must require isolated server even with external URL", tc.name)
		}
		if _, err := hNoBin.RunTurn(context.Background(), tc.opts); err == nil || !strings.Contains(err.Error(), "cannot enforce isolated") {
			t.Fatalf("%s without local opencode binary must fail closed, got err=%v", tc.name, err)
		}
	}
	if extHits.Load() != 0 {
		t.Fatalf("strict isolated turns bypassed isolation and hit external server %d times", extHits.Load())
	}

	captureFile := filepath.Join(tmp, "capture-ext-iso.jsonl")
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(tmp, "fake-opencode")
	sh := fmt.Sprintf("#!/bin/sh\nexport PEBBLE_TEST_OC_HELPER=1\nexport PEBBLE_TEST_OC_CAPTURE=%q\nexec %q -test.run='^TestHelperOpenCodeServer$' -- \"$@\"\n", captureFile, testBin)
	if err := os.WriteFile(wrapper, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_BIN", wrapper)
	hWithBin := NewOpenCodeHarness(extSrv.URL)
	hWithBin.killGrace = 100 * time.Millisecond
	defer hWithBin.Close()

	res, err := hWithBin.RunTurn(context.Background(), RunOptions{
		Bot:        config.BotConfig{ID: "b1", Workspace: ws},
		Ephemeral:  true,
		NoPool:     true,
		TextOnly:   true,
		Prompt:     "summarize",
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
	})
	if err != nil || res.Text != "isolated ok" {
		t.Fatalf("TextOnly isolated server turn failed: res=%+v err=%v", res, err)
	}
	if extHits.Load() != 0 {
		t.Fatalf("TextOnly turn hit external server %d times instead of isolated local server", extHits.Load())
	}
	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read capture file: %v", err)
	}
	if !strings.Contains(string(raw), `\"servers\":{}`) {
		t.Fatalf("expected empty MCP servers in TextOnly isolated opencode config, got:\n%s", raw)
	}
}

func TestOpenCodeIsolatedSubtaskSystemPromptAppendStripsParentPEBBLE(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	cfgWS := filepath.Join(tmp, "bot-home")
	worktreeWS := filepath.Join(tmp, "worktree-1")
	if err := os.MkdirAll(cfgWS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktreeWS, 0o755); err != nil {
		t.Fatal(err)
	}
	platPath := filepath.Join(tmp, "PEBBLE.md")
	if err := os.WriteFile(platPath, []byte("# Pebble Platform Guide\nYou are always the Coordinator.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	homeOC := `{"$schema":"https://opencode.ai/config.json","instructions":["_shared/PEBBLE.md","parent-extra.md"],"mcp":{"servers":{"pebble":{"type":"local","command":["pebble","mcp"],"environment":{"PEBBLE_API_TOKEN":"parent-token"}},"github":{"type":"local","command":["gh-mcp"]}}}}`
	if err := os.WriteFile(filepath.Join(cfgWS, "opencode.json"), []byte(homeOC), 0o600); err != nil {
		t.Fatal(err)
	}

	h := NewOpenCodeHarness("http://127.0.0.1:9999")
	defer h.Close()

	subPrompt := "# Pebble Sub-bot Worker Guide\n- Execute only the assigned slice."
	subOpts := RunOptions{
		Bot:                      config.BotConfig{ID: "b1", Workspace: worktreeWS},
		ConfigWorkspace:          cfgWS,
		PlatformInstructionsPath: platPath,
		SystemPromptAppend:       subPrompt,
		MCPCommand:               []string{"/usr/local/bin/pebble", "mcp", "--bot-id", "b1"},
		MCPEnv:                   map[string]string{"PEBBLE_API_TOKEN": "pbl_s_sub", "PEBBLE_TASK_ID": "tsk_sub_1"},
		ExtraEnv:                 map[string]string{"PEBBLE_TASK_ID": "tsk_sub_1"},
	}
	if !h.requiresStrictIsolation(subOpts) || !h.needsIsolatedServer(subOpts) {
		t.Fatal("expected subtask with SystemPromptAppend/PEBBLE_TASK_ID to require strict isolation")
	}
	if !h.requiresStrictIsolation(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: cfgWS}, SystemPromptAppend: subPrompt}) {
		t.Fatal("expected SystemPromptAppend alone to require strict isolation")
	}
	if !h.requiresStrictIsolation(RunOptions{Bot: config.BotConfig{ID: "b1", Workspace: cfgWS}, MCPEnv: map[string]string{"PEBBLE_TASK_ID": "tsk_mcp"}}) {
		t.Fatal("expected MCPEnv PEBBLE_TASK_ID to require strict isolation")
	}

	isoDir, _, cfgJSON, err := buildIsolatedOpenCodeConfig(subOpts)
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig subtask failed: %v", err)
	}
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
	if len(doc.Instructions) != 1 {
		t.Fatalf("expected exactly 1 isolated instruction file, got %+v", doc.Instructions)
	}
	wantInstrPath := filepath.Join(isoDir, "instructions.md")
	if doc.Instructions[0] != wantInstrPath {
		t.Fatalf("instructions[0] = %q, want %q", doc.Instructions[0], wantInstrPath)
	}
	instrRaw, err := os.ReadFile(wantInstrPath)
	if err != nil {
		t.Fatalf("read isolated instructions.md: %v", err)
	}
	if strings.TrimSpace(string(instrRaw)) != subPrompt {
		t.Fatalf("instructions.md content = %q, want %q", string(instrRaw), subPrompt)
	}
	if strings.Contains(string(cfgJSON), "PEBBLE.md") || strings.Contains(string(cfgJSON), "parent-extra.md") {
		t.Fatalf("subtask opencode.json must strip parent instructions, got:\n%s", cfgJSON)
	}
	if doc.MCP.Servers["github"] == nil || doc.MCP.Servers["pebble"] == nil {
		t.Fatalf("expected non-pebble MCP servers preserved alongside scoped pebble server: %s", cfgJSON)
	}

	// Subtask with PEBBLE_TASK_ID and empty SystemPromptAppend must still strip parent PEBBLE.md.
	isoDir2, _, cfgJSON2, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot:                      config.BotConfig{ID: "b1", Workspace: worktreeWS},
		ConfigWorkspace:          cfgWS,
		PlatformInstructionsPath: platPath,
		MCPEnv:                   map[string]string{"PEBBLE_TASK_ID": "tsk_no_prompt"},
	})
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig task-only failed: %v", err)
	}
	defer os.RemoveAll(isoDir2)
	var doc2 struct {
		Instructions []string `json:"instructions"`
	}
	if err := json.Unmarshal(cfgJSON2, &doc2); err != nil {
		t.Fatal(err)
	}
	if doc2.Instructions == nil || len(doc2.Instructions) != 0 {
		t.Fatalf("expected explicit empty instructions array for task without SystemPromptAppend, got %#v (%s)", doc2.Instructions, cfgJSON2)
	}
	if strings.Contains(string(cfgJSON2), "PEBBLE.md") || strings.Contains(string(cfgJSON2), "parent-extra.md") {
		t.Fatalf("task-only opencode.json leaked parent instructions:\n%s", cfgJSON2)
	}

	// TextOnly mode must never write or attach SystemPromptAppend.
	isoDir3, _, cfgJSON3, err := buildIsolatedOpenCodeConfig(RunOptions{
		Bot:                config.BotConfig{ID: "b1", Workspace: cfgWS},
		TextOnly:           true,
		SystemPromptAppend: "MUST_NOT_WRITE",
	})
	if err != nil {
		t.Fatalf("buildIsolatedOpenCodeConfig textOnly failed: %v", err)
	}
	defer os.RemoveAll(isoDir3)
	if _, statErr := os.Stat(filepath.Join(isoDir3, "instructions.md")); !os.IsNotExist(statErr) {
		t.Fatalf("TextOnly mode must not write instructions.md, stat err=%v", statErr)
	}
	if strings.Contains(string(cfgJSON3), "instructions.md") {
		t.Fatalf("TextOnly opencode.json unexpectedly referenced instructions.md:\n%s", cfgJSON3)
	}
}

func TestOpenCodePersistentTaskConfigDirIsDeterministicAndCleanable(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	taskID := "tsk_persist_cache_test_99"
	defer CleanupOpenCodeTaskConfig(taskID)

	opts := RunOptions{
		Bot:                config.BotConfig{ID: "b1", Workspace: ws},
		SystemPromptAppend: "Scoped worker instructions",
		ExtraEnv:           map[string]string{"PEBBLE_TASK_ID": taskID},
	}
	dir1, cfg1, raw1, err := buildIsolatedOpenCodeConfig(opts)
	if err != nil {
		t.Fatalf("first buildIsolatedOpenCodeConfig: %v", err)
	}
	dir2, cfg2, raw2, err := buildIsolatedOpenCodeConfig(opts)
	if err != nil {
		t.Fatalf("second buildIsolatedOpenCodeConfig: %v", err)
	}
	if dir1 != dir2 || cfg1 != cfg2 || string(raw1) != string(raw2) {
		t.Fatalf("persistent task config must be deterministic across turns: dir1=%q dir2=%q", dir1, dir2)
	}
	if dir1 != OpenCodeTaskConfigDir(taskID) {
		t.Fatalf("dir1=%q, want OpenCodeTaskConfigDir=%q", dir1, OpenCodeTaskConfigDir(taskID))
	}
	if !isPersistentOpenCodeTaskDir(opts) {
		t.Fatalf("expected persistent task dir flag true")
	}
	if isPersistentOpenCodeTaskDir(RunOptions{Bot: opts.Bot, Ephemeral: true, ExtraEnv: opts.ExtraEnv}) {
		t.Fatalf("ephemeral runs must not use persistent task dir")
	}
	CleanupOpenCodeTaskConfig(taskID)
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected CleanupOpenCodeTaskConfig to remove %q, stat err=%v", dir1, err)
	}
}
