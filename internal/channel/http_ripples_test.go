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
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	th := &taskHTTPHarness{
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "r_sess_" + opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"],
				Text:      "completed turn",
			}, nil
		},
	}
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. POST /api/bots/ops/ripples -> 201
	rec := doJSON(http.MethodPost, "/api/bots/ops/ripples", `{"title":"API Audit","goal":"Audit routes in parallel"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create ripple status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created state.Ripple
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("unmarshal created ripple: %v body=%s", err, rec.Body.String())
	}

	// 2. POST /api/ripples/{id}/members -> 201
	mRec := doJSON(http.MethodPost, "/api/ripples/"+created.ID+"/members", `{"alias":"auditor","role":"worker","brief":"Audit auth routes"}`)
	if mRec.Code != http.StatusCreated {
		t.Fatalf("add member status=%d body=%s", mRec.Code, mRec.Body.String())
	}

	// Wait until member reaches waiting.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gRec := doJSON(http.MethodGet, "/api/ripples/"+created.ID, "")
		var cur state.Ripple
		_ = json.Unmarshal(gRec.Body.Bytes(), &cur)
		if cur.WaitingCount >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 3. POST /api/ripples/{id}/posts -> 201
	pRec := doJSON(http.MethodPost, "/api/ripples/"+created.ID+"/posts", `{"authorKind":"user","authorAlias":"user","body":"@auditor also check rate limits"}`)
	if pRec.Code != http.StatusCreated {
		t.Fatalf("post board status=%d body=%s", pRec.Code, pRec.Body.String())
	}

	// 4. GET /api/ripples/{id}/posts?member=auditor -> 200
	lpRec := doJSON(http.MethodGet, "/api/ripples/"+created.ID+"/posts?member=auditor", "")
	if lpRec.Code != http.StatusOK {
		t.Fatalf("list posts status=%d body=%s", lpRec.Code, lpRec.Body.String())
	}
	var postsDoc struct {
		Posts []state.RipplePost `json:"posts"`
	}
	if err := json.Unmarshal(lpRec.Body.Bytes(), &postsDoc); err != nil || len(postsDoc.Posts) < 2 {
		t.Fatalf("expected >=2 posts mentioning/from auditor, got %+v err=%v", postsDoc.Posts, err)
	}

	// 5. GET /api/bots/ops/ripples -> 200
	listRec := doJSON(http.MethodGet, "/api/bots/ops/ripples", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list bot ripples status=%d", listRec.Code)
	}

	// 6. PATCH /api/ripples/{id} close -> 200
	closeRec := doJSON(http.MethodPatch, "/api/ripples/"+created.ID, `{"status":"completed","summary":"Audit complete"}`)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("close ripple status=%d body=%s", closeRec.Code, closeRec.Body.String())
	}
	var closed state.Ripple
	_ = json.Unmarshal(closeRec.Body.Bytes(), &closed)
	if closed.Status != state.RippleStatusCompleted {
		t.Fatalf("expected completed ripple, got %s", closed.Status)
	}
}

func TestHTTPRippleScopedTokenIsolation(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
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
			{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "workspaces", "secret"), Harness: "opencode", PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: "master-secret",
		DeviceTokens: []config.DeviceTokenConfig{
			{ID: "mcp-dev", Token: "mcp-dev-tok", Scopes: []string{"mcp"}},
		},
	})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	alphaTok := h.GetOrIssueBotToken("alpha")
	cuTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_cu", DeviceID: "remote-1", Role: "computer_use"})
	defer h.RevokeScopedToken(cuTok)

	// 1. Scoped bot alpha can create, read, add members, post, and close its own ripple.
	crRec := doReq(http.MethodPost, "/api/bots/alpha/ripples", alphaTok, `{"title":"Own","goal":"Work","openStage":false}`)
	if crRec.Code != http.StatusCreated {
		t.Fatalf("alpha create own ripple = %d (%s), want 201", crRec.Code, crRec.Body.String())
	}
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
	if mRec.Code != http.StatusCreated {
		t.Fatalf("alpha add member = %d (%s), want 201", mRec.Code, mRec.Body.String())
	}
	var mDoc struct {
		Members []state.BotTask `json:"members"`
	}
	_ = json.Unmarshal(mRec.Body.Bytes(), &mDoc)
	if len(mDoc.Members) != 1 {
		t.Fatalf("expected 1 member, got %d", len(mDoc.Members))
	}

	// Worker scoped token cannot spoof coordinator authorship or AuthorAlias on board posts.
	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: mDoc.Members[0].ID})
	defer h.RevokeScopedToken(workerTok)
	wpRec := doReq(http.MethodPost, "/api/ripples/"+alphaRipple.ID+"/posts", workerTok, `{"authorKind":"coordinator","authorAlias":"coordinator","body":"@all spoof attempt"}`)
	if wpRec.Code != http.StatusCreated {
		t.Fatalf("worker post = %d (%s), want 201", wpRec.Code, wpRec.Body.String())
	}
	var wp state.RipplePost
	_ = json.Unmarshal(wpRec.Body.Bytes(), &wp)
	if wp.AuthorKind != state.RippleAuthorWorker || wp.AuthorID != mDoc.Members[0].ID || wp.AuthorAlias != "w1" {
		t.Fatalf("expected forced worker authorship & alias w1, got kind=%q id=%q alias=%q", wp.AuthorKind, wp.AuthorID, wp.AuthorAlias)
	}
	for _, m := range wp.Mentions {
		if m == "all" {
			t.Fatalf("worker post must not retain @all mention: %+v", wp.Mentions)
		}
	}

	// Worker scoped token cannot post to a different Ripple owned by the same bot.
	alphaRipple2Rec := doReq(http.MethodPost, "/api/bots/alpha/ripples", alphaTok, `{"title":"Second","goal":"Other work","openStage":false}`)
	if alphaRipple2Rec.Code != http.StatusCreated {
		t.Fatalf("alpha create second ripple = %d", alphaRipple2Rec.Code)
	}
	var alphaRipple2 state.Ripple
	_ = json.Unmarshal(alphaRipple2Rec.Body.Bytes(), &alphaRipple2)
	if rec := doReq(http.MethodPost, "/api/ripples/"+alphaRipple2.ID+"/posts", workerTok, `{"body":"cross-ripple hijack"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("worker post to foreign ripple = %d (%s), want 403", rec.Code, rec.Body.String())
	}

	// Worker scoped token (TaskID != "") is strictly blocked from all coordinator-only Ripple, Task, and Worktree mutations.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/bots/alpha/ripples", `{"goal":"nope"}`},
		{http.MethodPatch, "/api/ripples/" + alphaRipple.ID, `{"status":"completed"}`},
		{http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members", `{"alias":"w2","brief":"nope"}`},
		{http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/model", `{"model":"m"}`},
		{http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/land", `{}`},
		{http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/members/w1/retire", `{}`},
		{http.MethodPatch, "/api/tasks/" + mDoc.Members[0].ID, `{"model":"m"}`},
		{http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/land", `{}`},
		{http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/rollback", `{}`},
		{http.MethodPost, "/api/tasks/" + mDoc.Members[0].ID + "/cancel", `{}`},
		{http.MethodGet, "/api/worktrees", ""},
		{http.MethodPost, "/api/worktrees/prune", `{}`},
		{http.MethodDelete, "/api/worktrees/" + mDoc.Members[0].ID, ""},
	} {
		if rec := doReq(tc.method, tc.path, workerTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("worker %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 2. computer_use scoped token is strictly blocked from all ripple routes.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/bots/alpha/ripples", ""},
		{http.MethodPost, "/api/bots/alpha/ripples", `{"goal":"nope"}`},
		{http.MethodGet, "/api/ripples/" + alphaRipple.ID, ""},
		{http.MethodPost, "/api/ripples/" + alphaRipple.ID + "/posts", `{"body":"nope"}`},
	} {
		if rec := doReq(tc.method, tc.path, cuTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("computer_use %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. Scoped bot alpha cannot create or mutate ripples belonging to beta or read private secret's ripples.
	if rec := doReq(http.MethodPost, "/api/bots/beta/ripples", alphaTok, `{"goal":"hijack"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("alpha create beta ripple = %d, want 403", rec.Code)
	}
	betaRippleRec := doReq(http.MethodPost, "/api/bots/beta/ripples", "master-secret", `{"title":"Beta","goal":"Work","openStage":false}`)
	var betaRipple state.Ripple
	_ = json.Unmarshal(betaRippleRec.Body.Bytes(), &betaRipple)
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPatch, "/api/ripples/" + betaRipple.ID, `{"status":"cancelled"}`},
		{http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members", `{"alias":"x","brief":"y"}`},
		{http.MethodPost, "/api/ripples/" + betaRipple.ID + "/posts", `{"body":"pwn"}`},
		{http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/retire", `{}`},
		{http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/land", `{}`},
		{http.MethodPost, "/api/ripples/" + betaRipple.ID + "/members/x/model", `{"model":"m"}`},
	} {
		if rec := doReq(tc.method, tc.path, alphaTok, tc.body); rec.Code != http.StatusForbidden {
			t.Fatalf("alpha %s %s = %d (%s), want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	secretRippleRec := doReq(http.MethodPost, "/api/bots/secret/ripples", "master-secret", `{"title":"Secret","goal":"Private","openStage":false}`)
	var secretRipple state.Ripple
	_ = json.Unmarshal(secretRippleRec.Body.Bytes(), &secretRipple)
	for _, p := range []string{
		"/api/bots/secret/ripples",
		"/api/ripples/" + secretRipple.ID,
		"/api/ripples/" + secretRipple.ID + "/posts",
	} {
		if rec := doReq(http.MethodGet, p, alphaTok, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("alpha GET private %s = %d (%s), want 403", p, rec.Code, rec.Body.String())
		}
		if rec := doReq(http.MethodGet, p, "mcp-dev-tok", ""); rec.Code != http.StatusForbidden {
			t.Fatalf("mcp device token GET private %s = %d (%s), want 403", p, rec.Code, rec.Body.String())
		}
	}

	// 4. Cross-bot GET /api/ripples filters out private bots for restricted device & scoped tokens.
	allMasterRec := doReq(http.MethodGet, "/api/ripples", "master-secret", "")
	if allMasterRec.Code != http.StatusOK || !strings.Contains(allMasterRec.Body.String(), secretRipple.ID) {
		t.Fatalf("master GET /api/ripples = %d body=%s", allMasterRec.Code, allMasterRec.Body.String())
	}
	allDevRec := doReq(http.MethodGet, "/api/ripples", "mcp-dev-tok", "")
	if allDevRec.Code != http.StatusOK || !strings.Contains(allDevRec.Body.String(), alphaRipple.ID) || strings.Contains(allDevRec.Body.String(), secretRipple.ID) {
		t.Fatalf("mcp device GET /api/ripples leaked or omitted ripples: status=%d body=%s", allDevRec.Code, allDevRec.Body.String())
	}
	allAlphaRec := doReq(http.MethodGet, "/api/ripples", alphaTok, "")
	if allAlphaRec.Code != http.StatusOK || !strings.Contains(allAlphaRec.Body.String(), alphaRipple.ID) || strings.Contains(allAlphaRec.Body.String(), secretRipple.ID) {
		t.Fatalf("scoped alpha GET /api/ripples status=%d body=%s", allAlphaRec.Code, allAlphaRec.Body.String())
	}
}
