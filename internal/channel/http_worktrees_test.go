package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initChannelTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	tbMust(t, os.MkdirAll(dir, 0o755))
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@local", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@local")
		out, err := cmd.CombinedOutput()
		tbFailIf(t, err != nil, "git %v: %v\n%s", args, err, string(out))
	}
	run("init", "-b", "main")
	tbMust(t, os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("v1\n"), 0o644))
	run("add", "shared.txt")
	run("commit", "--no-verify", "-m", "init")
}
func TestHTTPWorktreesAndStructured409Conflicts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	alphaWS, betaWS := filepath.Join(tmp, "workspaces", "alpha"), filepath.Join(tmp, "workspaces", "beta")
	initChannelTestGitRepo(t, alphaWS)
	initChannelTestGitRepo(t, betaWS)
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] {
			case "editor":
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "shared.txt"), []byte("worker-change\n"), 0o644)
			}
			if strings.Contains(opts.Prompt, "write-dirty") {
				_ = os.WriteFile(filepath.Join(opts.Bot.Workspace, "dirty-task.txt"), []byte("dirty\n"), 0o644)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: alphaWS, Harness: "opencode"}, {ID: "beta", Name: "Beta", Workspace: betaWS, Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	crRec := doReq(http.MethodPost, "/api/bots/alpha/ripples", "master-secret", `{"title":"Conflict Test","goal":"Test diff, 409 retire, 409 land","openStage":false}`)
	tbLazyF(t, crRec.Code != http.StatusCreated, "create ripple = %d %s", func() []any { return []any{crRec.Code, crRec.Body.String()} })
	var rip state.Ripple
	_ = json.Unmarshal(crRec.Body.Bytes(), &rip)
	mRec := doReq(http.MethodPost, "/api/ripples/"+rip.ID+"/members", "master-secret", `{"alias":"editor","role":"worker","isolation":"worktree","brief":"edit shared.txt"}`)
	tbLazyF(t, mRec.Code != http.StatusCreated, "add member = %d %s", func() []any { return []any{mRec.Code, mRec.Body.String()} })
	var mDoc struct {
		Members []state.BotTask `json:"members"`
	}
	_ = json.Unmarshal(mRec.Body.Bytes(), &mDoc)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if tk, _ := h.GetTask(mDoc.Members[0].ID); tk != nil && tk.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if diffRec := doReq(http.MethodGet, "/api/ripples/"+rip.ID+"/members/editor/diff", "master-secret", ""); diffRec.Code != http.StatusOK || !strings.Contains(diffRec.Body.String(), "shared.txt") {
		t.Fatalf("GET member diff = %d %s", diffRec.Code, diffRec.Body.String())
	}
	retireRec := doReq(http.MethodPost, "/api/ripples/"+rip.ID+"/members/editor/retire", "master-secret", `{"force":false}`)
	tbLazyF(t, retireRec.Code != http.StatusConflict, "retire unlanded = %d %s, want 409", func() []any { return []any{retireRec.Code, retireRec.Body.String()} })
	var retireErr struct {
		Code   string   `json:"code"`
		Alias  string   `json:"alias"`
		Branch string   `json:"branch"`
		Files  []string `json:"files"`
	}
	if err := json.Unmarshal(retireRec.Body.Bytes(), &retireErr); err != nil || retireErr.Code != "worktree_unlanded_changes" || retireErr.Alias != "editor" || len(retireErr.Files) != 1 || retireErr.Files[0] != "shared.txt" {
		t.Fatalf("unexpected 409 retire payload: %s", retireRec.Body.String())
	}
	tbMust(t, os.WriteFile(filepath.Join(alphaWS, "shared.txt"), []byte("main-diverged\n"), 0o644))
	if landTaskRec := doReq(http.MethodPost, "/api/tasks/"+mDoc.Members[0].ID+"/land", "master-secret", `{}`); landTaskRec.Code != http.StatusConflict || !strings.Contains(landTaskRec.Body.String(), `"code":"land_conflict"`) || !strings.Contains(landTaskRec.Body.String(), `"shared.txt"`) {
		t.Fatalf("expected 409 land_conflict on task land, got %d %s", landTaskRec.Code, landTaskRec.Body.String())
	}
	if landRipRec := doReq(http.MethodPost, "/api/ripples/"+rip.ID+"/members/editor/land", "master-secret", `{}`); landRipRec.Code != http.StatusConflict || !strings.Contains(landRipRec.Body.String(), `"code":"land_conflict"`) {
		t.Fatalf("expected 409 land_conflict on ripple land, got %d %s", landRipRec.Code, landRipRec.Body.String())
	}
	dirtySpawn := doReq(http.MethodPost, "/api/bots/alpha/tasks", "master-secret", `{"prompt":"write-dirty","isolation":"worktree","delivery":"silent"}`)
	var dirtyTask state.BotTask
	_ = json.Unmarshal(dirtySpawn.Body.Bytes(), &dirtyTask)
	_, _ = h.WaitTask(context.Background(), dirtyTask.ID)
	betaSpawn := doReq(http.MethodPost, "/api/bots/beta/tasks", "master-secret", `{"prompt":"clean-beta","isolation":"worktree","delivery":"silent"}`)
	var betaTask state.BotTask
	_ = json.Unmarshal(betaSpawn.Body.Bytes(), &betaTask)
	_, _ = h.WaitTask(context.Background(), betaTask.ID)
	if out, err := exec.Command("git", "-C", alphaWS, "branch", "pebble/orphan-test").CombinedOutput(); err != nil {
		t.Fatalf("create orphan branch: %v %s", err, string(out))
	}
	listRec := doReq(http.MethodGet, "/api/worktrees", "master-secret", "")
	tbLazyF(t, listRec.Code != http.StatusOK, "GET /api/worktrees = %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	var listDoc struct {
		Worktrees []hub.WorktreeEntry `json:"worktrees"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listDoc)
	var orphanBranchID string
	foundDirty := false
	for _, e := range listDoc.Worktrees {
		tbIf(e.ID == dirtyTask.ID, func() { foundDirty = true })
		tbIf(strings.HasPrefix(e.ID, "orphan:branch:") && strings.HasSuffix(e.ID, ":pebble/orphan-test"), func() { orphanBranchID = e.ID })
	}
	tbLazyF(t, !foundDirty || orphanBranchID == "", "expected dirtyTask and orphan:branch:...:pebble/orphan-test in worktrees list, got %+v", func() []any { return []any{listDoc.Worktrees} })
	alphaTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	if alphaListRec := doReq(http.MethodGet, "/api/worktrees", alphaTok, ""); alphaListRec.Code != http.StatusOK || strings.Contains(alphaListRec.Body.String(), betaTask.ID) || !strings.Contains(alphaListRec.Body.String(), dirtyTask.ID) {
		t.Fatalf("alpha scoped GET /api/worktrees = %d %s", alphaListRec.Code, alphaListRec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/worktrees/"+betaTask.ID, alphaTok, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("alpha DELETE beta worktree = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/worktrees/prune", alphaTok, `{"botId":"beta"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("alpha prune beta = %d, want 403", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/nodes/_default/call", alphaTok, `{"action":"worktree_prepare","args":{}}`); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped bot direct worktree_prepare RPC = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if delDirtyRec := doReq(http.MethodDelete, "/api/worktrees/"+dirtyTask.ID, alphaTok, ""); delDirtyRec.Code != http.StatusConflict || !strings.Contains(delDirtyRec.Body.String(), `"code":"worktree_dirty"`) {
		t.Fatalf("DELETE dirty without force = %d %s, want 409 worktree_dirty", delDirtyRec.Code, delDirtyRec.Body.String())
	}
	if delDirtyForceRec := doReq(http.MethodDelete, "/api/worktrees/"+dirtyTask.ID+"?force=1", alphaTok, ""); delDirtyForceRec.Code != http.StatusOK {
		t.Fatalf("DELETE dirty with force = %d %s, want 200", delDirtyForceRec.Code, delDirtyForceRec.Body.String())
	}
	if delOrphanRec := doReq(http.MethodDelete, "/api/worktrees/"+orphanBranchID, "master-secret", ""); delOrphanRec.Code != http.StatusOK {
		t.Fatalf("DELETE orphan branch %q = %d %s, want 200", orphanBranchID, delOrphanRec.Code, delOrphanRec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/worktrees/does-not-exist", "master-secret", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing worktree = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if dryPrune := doReq(http.MethodPost, "/api/worktrees/prune", "master-secret", `{"botId":"beta","dryRun":true}`); dryPrune.Code != http.StatusOK || !strings.Contains(dryPrune.Body.String(), betaTask.ID) {
		t.Fatalf("dry-run prune = %d %s", dryPrune.Code, dryPrune.Body.String())
	}
	if realPrune := doReq(http.MethodPost, "/api/worktrees/prune", "master-secret", `{"botId":"beta"}`); realPrune.Code != http.StatusOK || !strings.Contains(realPrune.Body.String(), betaTask.ID) {
		t.Fatalf("real prune = %d %s", realPrune.Code, realPrune.Body.String())
	}
}
