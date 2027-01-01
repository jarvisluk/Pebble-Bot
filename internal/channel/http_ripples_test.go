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
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTTPRippleEndToEnd(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	th := &taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "r_sess_" + opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"], Text: "completed turn"}, nil
		},
	}
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	rec := doJSON(http.MethodPost, "/api/bots/ops/ripples", `{"title":"API Audit","goal":"Audit routes in parallel"}`)
	tbLazyF(t, rec.Code != http.StatusCreated, "create ripple status=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var created state.Ripple
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("unmarshal created ripple: %v body=%s", err, rec.Body.String())
	}
	if mRec := doJSON(http.MethodPost, "/api/ripples/"+created.ID+"/members", `{"alias":"auditor","role":"worker","brief":"Audit auth routes"}`); mRec.Code != http.StatusCreated {
		t.Fatalf("add member status=%d body=%s", mRec.Code, mRec.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gRec := doJSON(http.MethodGet, "/api/ripples/"+created.ID, "")
		var cur state.Ripple
		if _ = json.Unmarshal(gRec.Body.Bytes(), &cur); cur.WaitingCount >= 1 || cur.RetiredCount >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pRec := doJSON(http.MethodPost, "/api/ripples/"+created.ID+"/posts", `{"authorKind":"user","authorAlias":"user","body":"@auditor also check rate limits"}`); pRec.Code != http.StatusCreated {
		t.Fatalf("post board status=%d body=%s", pRec.Code, pRec.Body.String())
	}
	lpRec := doJSON(http.MethodGet, "/api/ripples/"+created.ID+"/posts?member=auditor", "")
	tbLazyF(t, lpRec.Code != http.StatusOK, "list posts status=%d body=%s", func() []any { return []any{lpRec.Code, lpRec.Body.String()} })
	var postsDoc struct {
		Posts []state.RipplePost `json:"posts"`
	}
	if err := json.Unmarshal(lpRec.Body.Bytes(), &postsDoc); err != nil || len(postsDoc.Posts) < 2 {
		t.Fatalf("expected >=2 posts mentioning/from auditor, got %+v err=%v", postsDoc.Posts, err)
	}
	listRec := doJSON(http.MethodGet, "/api/bots/ops/ripples", "")
	tbFailIf(t, listRec.Code != http.StatusOK, "list bot ripples status=%d", listRec.Code)
	closeRec := doJSON(http.MethodPatch, "/api/ripples/"+created.ID, `{"status":"completed","summary":"Audit complete"}`)
	tbLazyF(t, closeRec.Code != http.StatusOK, "close ripple status=%d body=%s", func() []any { return []any{closeRec.Code, closeRec.Body.String()} })
	var closed state.Ripple
	_ = json.Unmarshal(closeRec.Body.Bytes(), &closed)
	tbFailIf(t, closed.Status != state.RippleStatusCompleted, "expected completed ripple, got %s", closed.Status)
}
func TestHTTPRippleScopedTokenIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode"}, {ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "opencode"}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret", DeviceTokens: []config.DeviceTokenConfig{{ID: "mcp-dev", Token: "mcp-dev-tok", Scopes: []string{"mcp"}}}})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(tok != "", func() { req.Header.Set("Authorization", "Bearer "+tok) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	alphaTok, cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"}), h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_cu", DeviceID: "remote-1", Role: "computer_use"})
	defer h.RevokeScopedToken(cuTok)
	crRec := doReq(http.MethodPost, "/api/bots/alpha/ripples", alphaTok, `{"title":"Own","goal":"Work","openStage":false}`)
	tbLazyF(t, crRec.Code != http.StatusCreated, "alpha create own ripple = %d (%s), want 201", func() []any { return []any{crRec.Code, crRec.Body.String()} })
	var alphaRipple state.Ripple
	if err := json.Unmarshal(crRec.Body.Bytes(), &alphaRipple); err != nil || alphaRipple.ID == "" {
		t.Fatalf("decode alpha ripple: %v %s", err, crRec.Body.String())
	}
	if rec := doReq(http.MethodGet, "/api/bots/alpha/ripples", alphaTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("alpha list own ripples = %d, want 200", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/ripples/"+alphaRipple.ID, alphaTok, ""); rec.Code != http.StatusOK {
		t.Fatalf("alpha get own ripple = %d, want 200", rec.Code)
	}
	mRec := doReq(http.MethodPost, "/api/ripples/"+alphaRipple.ID+"/members", alphaTok, `{"alias":"w1","role":"worker","brief":"Do slice"}`)
	tbLazyF(t, mRec.Code != http.StatusCreated, "alpha add member = %d (%s), want 201", func() []any { return []any{mRec.Code, mRec.Body.String()} })
	var mDoc struct {
		Members []state.BotTask `json:"members"`
	}
	_ = json.Unmarshal(mRec.Body.Bytes(), &mDoc)
	tbLazyF(t, len(mDoc.Members) != 1, "expected 1 member, got %d", func() []any { return []any{len(mDoc.Members)} })
	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: mDoc.Members[0].ID})
	defer h.RevokeScopedToken(workerTok)
	wpRec := doReq(http.MethodPost, "/api/ripples/"+alphaRipple.ID+"/posts", workerTok, `{"authorKind":"coordinator","authorAlias":"coordinator","body":"@all spoof attempt"}`)
	tbLazyF(t, wpRec.Code != http.StatusCreated, "worker post = %d (%s), want 201", func() []any { return []any{wpRec.Code, wpRec.Body.String()} })
	var wp state.RipplePost
	_ = json.Unmarshal(wpRec.Body.Bytes(), &wp)
	tbFailIf(t, wp.AuthorKind != state.RippleAuthorWorker || wp.AuthorID != mDoc.Members[0].ID || wp.AuthorAlias != "w1", "expected forced worker authorship & alias w1, got kind=%q id=%q alias=%q", wp.AuthorKind, wp.AuthorID, wp.AuthorAlias)
	for _, m := range wp.Mentions {
		tbLazyF(t, m == "all", "worker post must not retain @all mention: %+v", func() []any { return []any{wp.Mentions} })
	}
	alphaRipple2Rec := doReq(http.MethodPost, "/api/bots/alpha/ripples", alphaTok, `{"title":"Second","goal":"Other work","openStage":false}`)
	tbFailIf(t, alphaRipple2Rec.Code != http.StatusCreated, "alpha create second ripple = %d", alphaRipple2Rec.Code)
	var alphaRipple2 state.Ripple
	_ = json.Unmarshal(alphaRipple2Rec.Body.Bytes(), &alphaRipple2)
	if rec := doReq(http.MethodPost, "/api/ripples/"+alphaRipple2.ID+"/posts", workerTok, `{"body":"cross-ripple hijack"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("worker post to foreign ripple = %d (%s), want 403", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		method, path, body string
	}{{http.MethodPost, "/api/bots/alpha/ripples", `{"goal":"nope"}`}, {http.MethodPatch, "/api/ripples/" + alphaRipple.ID, `{"status":"completed"}`}, {http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members", `{"alias":"w2","brief":"nope"}`}, {http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/model", `{"model":"m"}`}, {http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/land", `{}`}, {http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/retire", `{}`}, {http.MethodPatch, "/api/tasks/" + mDoc.Members[0].ID, `{"model":"m"}`}, {http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/land", `{}`}, {http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/rollback", `{}`}, {http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/cancel", `{}`}, {http.MethodGet, "/api/worktrees", ""}, {http.MethodPost, "/api/worktrees/prune", `{}`}, {http.MethodDelete, "/api/worktrees/" + mDoc.Members[0].ID, ""}} {
		if rec := doReq(tc.method, tc.path, workerTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("worker %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	for _, tc := range []struct {
		method, path, body string
	}{{http.MethodGet, "/api/bots/alpha/ripples", ""}, {http.MethodPost, "/api/bots/alpha/ripples", `{"goal":"nope"}`}, {http.MethodGet, "/api/ripples/" + alphaRipple.ID, ""}, {http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/posts", `{"body":"nope"}`}} {
		if rec := doReq(tc.method, tc.path, cuTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if rec := doReq(http.MethodPost, "/api/bots/beta/ripples", alphaTok, `{"goal":"hijack"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("alpha create beta ripple = %d, want 403", rec.Code)
	}
	betaRippleRec := doReq(http.MethodPost, "/api/bots/beta/ripples", "master-secret", `{"title":"Beta","goal":"Work","openStage":false}`)
	var betaRipple state.Ripple
	_ = json.Unmarshal(betaRippleRec.Body.Bytes(), &betaRipple)
	for _, tc := range []struct {
		method, path, body string
	}{{http.MethodPatch, "/api/ripples/" + betaRipple.ID, `{"status":"cancelled"}`}, {http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members", `{"alias":"x","brief":"y"}`}, {http.MethodPost, "/api/ripples/" + betaRipple.ID + "/posts", `{"body":"pwn"}`}, {http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/retire", `{}`}, {http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/land", `{}`}, {http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/model", `{"model":"m"}`}} {
		if rec := doReq(tc.method, tc.path, alphaTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("alpha %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	secretRippleRec := doReq(http.MethodPost, "/api/bots/secret/ripples", "master-secret", `{"title":"Secret","goal":"Private","openStage":false}`)
	var secretRipple state.Ripple
	_ = json.Unmarshal(secretRippleRec.Body.Bytes(), &secretRipple)
	for _, p := range []string{"/api/bots/secret/ripples", "/api/ripples/" + secretRipple.ID, "/api/ripples/" + secretRipple.ID + "/posts"} {
		if rec := doReq(http.MethodGet, p, alphaTok, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("alpha GET private %s = %d (%s), want 403", p, rec.Code, rec.Body.String())
		}
		if rec := doReq(http.MethodGet, p, "mcp-dev-tok", ""); rec.Code != http.StatusForbidden {
			t.Fatalf("mcp device token GET private %s = %d (%s), want 403", p, rec.Code, rec.Body.String())
		}
	}
	if allMasterRec := doReq(http.MethodGet, "/api/ripples", "master-secret", ""); allMasterRec.Code != http.StatusOK || !strings.Contains(allMasterRec.Body.String(), secretRipple.ID) {
		t.Fatalf("master GET /api/ripples = %d body=%s", allMasterRec.Code, allMasterRec.Body.String())
	}
	if allDevRec := doReq(http.MethodGet, "/api/ripples", "mcp-dev-tok", ""); allDevRec.Code != http.StatusOK || !strings.Contains(allDevRec.Body.String(), alphaRipple.ID) || strings.Contains(allDevRec.Body.String(), secretRipple.ID) {
		t.Fatalf("mcp device GET /api/ripples leaked or omitted ripples: status=%d body=%s", allDevRec.Code, allDevRec.Body.String())
	}
	if allAlphaRec := doReq(http.MethodGet, "/api/ripples", alphaTok, ""); allAlphaRec.Code != http.StatusOK || !strings.Contains(allAlphaRec.Body.String(), alphaRipple.ID) || strings.Contains(allAlphaRec.Body.String(), secretRipple.ID) {
		t.Fatalf("scoped alpha GET /api/ripples status=%d body=%s", allAlphaRec.Code, allAlphaRec.Body.String())
	}
}

func TestHTTPRippleOneStepBatchStartAndPreValidation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	gateA := make(chan struct{})
	reg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "a" {
				select {
				case <-gateA:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"], Text: "done:" + opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]}, nil
		},
	})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	// Pre-validation failure (cycle) must reject without creating a half-baked ripple.
	badRec := doJSON(http.MethodPost, "/api/bots/ops/ripples", `{"title":"Bad","goal":"Cycle","openStage":false,"members":[{"alias":"x","brief":"x","dependsOn":["y"]},{"alias":"y","brief":"y","dependsOn":["x"]}]}`)
	tbFailIf(t, badRec.Code == http.StatusCreated, "expected cycle batch start rejected, got %d body=%s", badRec.Code, badRec.Body.String())
	listAfterBad := doJSON(http.MethodGet, "/api/bots/ops/ripples", "")
	var listDoc struct {
		Ripples []state.Ripple `json:"ripples"`
	}
	tbMust(t, json.Unmarshal(listAfterBad.Body.Bytes(), &listDoc))
	tbFailIf(t, len(listDoc.Ripples) != 0, "expected 0 ripples persisted after failed pre-validation, got %d", len(listDoc.Ripples))

	// Valid one-step batch start with dependency (declared out of order: b before a).
	okRec := doJSON(http.MethodPost, "/api/bots/ops/ripples", `{"title":"Pipeline","goal":"A then B","openStage":false,"members":[{"alias":"b","brief":"step b","dependsOn":["a"]},{"alias":"a","brief":"step a"}]}`)
	tbLazyF(t, okRec.Code != http.StatusCreated, "one-step batch ripple start status=%d body=%s", func() []any { return []any{okRec.Code, okRec.Body.String()} })
	var created state.Ripple
	tbMust(t, json.Unmarshal(okRec.Body.Bytes(), &created))
	tbFailIf(t, len(created.Members) != 2, "expected 2 spawned members, got %d", len(created.Members))
	tbFailIf(t, created.WaitingDepsCount != 1, "expected waitingDepsCount=1 while @a is gated, got %d", created.WaitingDepsCount)
	var memberB state.BotTask
	for _, m := range created.Members {
		if m.Alias == "b" {
			memberB = m
		}
	}
	tbFailIf(t, memberB.Status != state.TaskStatusQueued || memberB.CurrentAction != "waiting_deps" || len(memberB.DependsOnAliases) != 1 || memberB.DependsOnAliases[0] != "a" || len(memberB.WaitingOnDeps) != 1 || memberB.WaitingOnDeps[0] != "a", "unexpected waiting memberB view: %+v", memberB)

	close(gateA)
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		gRec := doJSON(http.MethodGet, "/api/ripples/"+created.ID, "")
		var cur state.Ripple
		if _ = json.Unmarshal(gRec.Body.Bytes(), &cur); cur.RetiredCount == 2 {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for @a -> @b auto-relay to complete")
		case <-ticker.C:
		}
	}
}

func TestHTTPCrossBotRippleStartPermissions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "ok"}, nil
		},
	})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "opencode"},
			{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "master-secret"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doReq := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Create tasks directly in store to test token eligibility boundaries.
	crossBotWorker := state.BotTask{ID: "tsk_cb_worker", BotID: "alpha", Kind: state.TaskKindWorker, ReplyToBotID: "beta", Status: state.TaskStatusRunning, Prompt: "handle handoff"}
	plainWorker := state.BotTask{ID: "tsk_plain_worker", BotID: "alpha", Kind: state.TaskKindWorker, Status: state.TaskStatusRunning, Prompt: "plain work"}
	rippleMember := state.BotTask{ID: "tsk_rpl_member", BotID: "alpha", Kind: state.TaskKindWorker, ReplyToBotID: "beta", RippleID: "rpl_existing", Status: state.TaskStatusRunning, Prompt: "inside ripple"}
	for _, tk := range []state.BotTask{crossBotWorker, plainWorker, rippleMember} {
		_, err := store.CreateBotTask(tk)
		tbMust(t, err)
	}

	cbTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: crossBotWorker.ID, TaskKind: state.TaskKindWorker})
	defer h.RevokeScopedToken(cbTok)
	plainTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: plainWorker.ID, TaskKind: state.TaskKindWorker})
	defer h.RevokeScopedToken(plainTok)
	memberTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: rippleMember.ID, TaskKind: state.TaskKindWorker})
	defer h.RevokeScopedToken(memberTok)
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: crossBotWorker.ID, TaskKind: state.TaskKindWorker, Role: "computer_use", DeviceID: "remote-1"})
	defer h.RevokeScopedToken(cuTok)

	// 1. Cross-bot handoff worker can start a Ripple on its own bot.
	okRec := doReq(http.MethodPost, "/api/bots/alpha/ripples", cbTok, `{"title":"CB Ripple","goal":"Parallel slices","openStage":false}`)
	tbFailIf(t, okRec.Code != http.StatusCreated, "cross-bot worker POST /api/bots/alpha/ripples = %d (%s), want 201", okRec.Code, okRec.Body.String())

	// 2. Cross-bot worker cannot start a Ripple on another bot.
	if rec := doReq(http.MethodPost, "/api/bots/beta/ripples", cbTok, `{"title":"Hijack","goal":"No","openStage":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-bot worker POST /api/bots/beta/ripples = %d (%s), want 403", rec.Code, rec.Body.String())
	}

	// 3. Ordinary leaf worker is rejected.
	if rec := doReq(http.MethodPost, "/api/bots/alpha/ripples", plainTok, `{"title":"Nope","goal":"No","openStage":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("plain worker POST /api/bots/alpha/ripples = %d (%s), want 403", rec.Code, rec.Body.String())
	}

	// 4. Worker already inside a Ripple is rejected (prevents recursion).
	if rec := doReq(http.MethodPost, "/api/bots/alpha/ripples", memberTok, `{"title":"Nested","goal":"No","openStage":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("ripple member POST /api/bots/alpha/ripples = %d (%s), want 403", rec.Code, rec.Body.String())
	}

	// 5. computer_use role is rejected even on cross-bot task ID.
	if rec := doReq(http.MethodPost, "/api/bots/alpha/ripples", cuTok, `{"title":"CU","goal":"No","openStage":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("computer_use POST /api/bots/alpha/ripples = %d (%s), want 403", rec.Code, rec.Body.String())
	}
}
