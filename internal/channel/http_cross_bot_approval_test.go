package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCrossBotMemoryAndDryRunApprovalGuards(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "hub.db")))(t)
	defer store.Close()
	msgStore := tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	coordApprove := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode", CoordinatorCanApprove: &coordApprove},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "opencode"},
			{ID: "gamma", Name: "Gamma", Workspace: filepath.Join(tmp, "workspaces", "gamma"), Harness: "opencode"},
			{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "opencode", PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", CanApprove: true})
	defer h.RevokeScopedToken(alphaTok)

	// 1. Self-bot memory and global memory succeed without approval.
	if rec := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"alpha","title":"Self Note","text":"alpha own fact"}`); rec.Code != http.StatusOK {
		t.Fatalf("self memory save = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"global","title":"Shared Note","text":"global fact"}`); rec.Code != http.StatusOK {
		t.Fatalf("global memory save = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 2. Dry-run PATCH on another bot does not require approval.
	if rec := doReq(http.MethodPatch, "/api/bots/beta?dryRun=1", alphaTok, `{"description":"preview only"}`); rec.Code != http.StatusOK {
		t.Fatalf("dryRun PATCH /api/bots/beta = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 3. Private bot memory immediately returns 403 without creating an approval.
	if rec := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"secret","title":"Nope","text":"nope"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("private bot memory save = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if got := h.ListApprovals("alpha"); len(got) != 0 {
		t.Fatalf("expected no pending approval for private bot, got %+v", got)
	}

	// 4. Cross-bot memory save requires human approval; reject -> 403.
	done := make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:save_memory:beta", "reject")
		close(done)
	}()
	if rec := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"beta","title":"Denied","text":"denied fact"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "cross_bot_approval_denied") {
		t.Fatalf("rejected cross-bot memory save = %d %s, want 403 cross_bot_approval_denied", rec.Code, rec.Body.String())
	}
	<-done

	// 5. Cross-bot memory save with allow_always succeeds and caches ONLY for (alpha, save_memory, beta).
	done = make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:save_memory:beta", "allow_always")
		close(done)
	}()
	rec := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"beta","title":"Beta Fact","text":"beta approved fact"}`)
	<-done
	if rec.Code != http.StatusOK {
		t.Fatalf("approved cross-bot memory save = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var saveResp struct {
		ID string `json:"id"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &saveResp))
	if saveResp.ID == "" {
		t.Fatalf("expected saved memory id, got %s", rec.Body.String())
	}
	// Second save to beta reuses session allow without prompting.
	if rec2 := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"beta","title":"Beta Fact 2","text":"second beta fact"}`); rec2.Code != http.StatusOK {
		t.Fatalf("second session-allowed cross-bot memory save to beta = %d %s, want 200", rec2.Code, rec2.Body.String())
	}
	// Saving to gamma STILL prompts (allow_always is scoped to target bot beta).
	done = make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:save_memory:gamma", "reject")
		close(done)
	}()
	if recG := doReq(http.MethodPost, "/api/memory", alphaTok, `{"scope":"bot","botId":"gamma","title":"Gamma","text":"gamma fact"}`); recG.Code != http.StatusForbidden {
		t.Fatalf("cross-bot memory save to gamma should prompt independently, got %d %s", recG.Code, recG.Body.String())
	}
	<-done

	// 6. Patching and deleting beta's memory require their own approvals.
	done = make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:patch_memory:beta", "allow_once")
		close(done)
	}()
	if recP := doReq(http.MethodPatch, "/api/memory/"+saveResp.ID, alphaTok, `{"title":"Beta Fact Patched"}`); recP.Code != http.StatusOK {
		t.Fatalf("approved cross-bot memory patch = %d %s, want 200", recP.Code, recP.Body.String())
	}
	<-done

	done = make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:forget_memory:beta", "allow_once")
		close(done)
	}()
	if recD := doReq(http.MethodDelete, "/api/memory/"+saveResp.ID+"?hard=1", alphaTok, ""); recD.Code != http.StatusOK {
		t.Fatalf("approved cross-bot memory delete = %d %s, want 200", recD.Code, recD.Body.String())
	}
	<-done

	// 7. Writing beta's MEMORY.md index requires approval.
	done = make(chan struct{})
	go func() {
		waitAndReplyCrossBotApproval(t, h, "alpha", "cross_bot:write_memory_index:beta", "reject")
		close(done)
	}()
	if recIdx := doReq(http.MethodPut, "/api/memory/index", alphaTok, `{"scope":"bot","botId":"beta","content":"# Beta\n"}`); recIdx.Code != http.StatusForbidden {
		t.Fatalf("rejected cross-bot memory index write = %d %s, want 403", recIdx.Code, recIdx.Body.String())
	}
	<-done

	// 8. Coordinator bots CANNOT self-approve a cross-bot approval even with TaskID and CoordinatorCanApprove=true.
	taskTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_sub_1"})
	defer h.RevokeScopedToken(taskTok)
	coordErrCh := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, item := range h.ListApprovals("alpha") {
				if strings.HasPrefix(item.ToolName, "cross_bot:write_memory_index:beta") {
					_, cErr := h.ReplyApprovalAsCoordinator("alpha", item.ID, "allow_once", "", "")
					coordErrCh <- cErr
					_, _ = h.ReplyApproval(item.ID, "reject", "", "human denied")
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		coordErrCh <- errors.New("timed out waiting for cross_bot:write_memory_index:beta approval")
	}()
	if recB := doReq(http.MethodPut, "/api/memory/index", taskTok, `{"scope":"bot","botId":"beta","content":"# Beta\n"}`); recB.Code != http.StatusForbidden {
		t.Fatalf("denied cross-bot memory index write = %d %s, want 403", recB.Code, recB.Body.String())
	}
	if cErr := <-coordErrCh; !errors.Is(cErr, hub.ErrForbidden) {
		t.Fatalf("expected coordinator self-approval of cross-bot action to fail with ErrForbidden, got %v", cErr)
	}
}
