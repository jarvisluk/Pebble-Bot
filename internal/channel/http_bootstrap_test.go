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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func setFastBootstrapTestOverrides(srv *HTTPServer) {
	now := time.Now()
	okJSON := json.RawMessage(`{"ok":true}`)
	targetsJSON := json.RawMessage(`{"targets":[]}`)
	srv.bootstrapCache.mu.Lock()
	srv.bootstrapCache.testOverrides = map[string]func(http.ResponseWriter, *http.Request){
		"settings":                func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) },
		"tailcat":                 func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) },
		"tailscale":               func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) },
		"update":                  func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"ok": true}) },
		"desktopTargets:sameHost": func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"targets": []any{}}) },
		"desktopTargets:remote":   func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, map[string]any{"targets": []any{}}) },
	}
	srv.bootstrapCache.entries = map[string]*bootstrapSubCacheEntry{
		"settings":                {val: okJSON, updatedAt: now},
		"tailcat":                 {val: okJSON, updatedAt: now},
		"tailscale":               {val: okJSON, updatedAt: now},
		"update":                  {val: okJSON, updatedAt: now},
		"desktopTargets:sameHost": {val: targetsJSON, updatedAt: now},
		"desktopTargets:remote":   {val: targetsJSON, updatedAt: now},
	}
	srv.bootstrapCache.mu.Unlock()
}

func TestBootstrapAndIncrementalMessagesDelta(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-test-tok"
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	m1, err := store.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "user", From: "me", Text: "first"})
	tbMust(t, err)
	m2, err := store.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "assistant", From: "alpha", Text: "second"})
	tbMust(t, err)

	doReq := func(target, inm string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if inm != "" {
			req.Header.Set("If-None-Match", inm)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	recBoot := doReq("/api/bootstrap?activeBot=alpha&messagesLimit=200", "")
	if recBoot.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d body=%s", recBoot.Code, recBoot.Body.String())
	}
	var boot struct {
		Bots                      []map[string]any             `json:"bots"`
		BotPreviewsIncluded       bool                         `json:"botPreviewsIncluded"`
		TasksByBot                map[string][]json.RawMessage `json:"tasksByBot"`
		RipplesByBot              map[string][]json.RawMessage `json:"ripplesByBot"`
		Settings                  map[string]any               `json:"settings"`
		ActiveBotID               string                       `json:"activeBotId"`
		ActiveMessages            []state.ChatMessage          `json:"activeMessages"`
		ActiveMessagesEtag        string                       `json:"activeMessagesEtag"`
		ActiveMessagesNotModified bool                         `json:"activeMessagesNotModified"`
		ActiveMessagesDelta       bool                         `json:"activeMessagesDelta"`
	}
	if err := json.Unmarshal(recBoot.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if len(boot.Bots) != 1 || !boot.BotPreviewsIncluded || boot.Settings == nil {
		t.Fatalf("unexpected bootstrap payload: bots=%d previews=%v settings=%v", len(boot.Bots), boot.BotPreviewsIncluded, boot.Settings != nil)
	}
	if boot.ActiveBotID != "alpha" || len(boot.ActiveMessages) != 2 || boot.ActiveMessagesEtag == "" {
		t.Fatalf("unexpected active messages: id=%q count=%d etag=%q", boot.ActiveBotID, len(boot.ActiveMessages), boot.ActiveMessagesEtag)
	}

	recBoot304 := doReq("/api/bootstrap?activeBot=alpha&messagesLimit=200&activeBotEtag="+url.QueryEscape(boot.ActiveMessagesEtag), "")
	if recBoot304.Code != http.StatusOK {
		t.Fatalf("bootstrap not-modified status = %d", recBoot304.Code)
	}
	var boot304 struct {
		ActiveMessages            []state.ChatMessage `json:"activeMessages"`
		ActiveMessagesNotModified bool                `json:"activeMessagesNotModified"`
	}
	_ = json.Unmarshal(recBoot304.Body.Bytes(), &boot304)
	if !boot304.ActiveMessagesNotModified || len(boot304.ActiveMessages) != 0 {
		t.Fatalf("expected activeMessagesNotModified=true and 0 msgs, got %+v", boot304)
	}

	m3, err := store.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "user", From: "me", Text: "third"})
	tbMust(t, err)

	recDelta := doReq("/api/bots/alpha/messages?limit=200&afterId="+url.QueryEscape(m2.ID), "W/"+boot.ActiveMessagesEtag)
	if recDelta.Code != http.StatusOK {
		t.Fatalf("delta messages status = %d", recDelta.Code)
	}
	var deltaResp struct {
		Delta    bool                `json:"delta"`
		AfterID  string              `json:"afterId"`
		Messages []state.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(recDelta.Body.Bytes(), &deltaResp); err != nil {
		t.Fatalf("decode delta: %v", err)
	}
	if !deltaResp.Delta || deltaResp.AfterID != m2.ID || len(deltaResp.Messages) != 1 || deltaResp.Messages[0].ID != m3.ID {
		t.Fatalf("expected delta with only m3, got %+v", deltaResp)
	}
	etagAfterM3 := recDelta.Header().Get("ETag")

	if _, _, err := store.UpdateMessageTurnMeta(m1.ID, state.MessageTurnMeta{DurationMs: 123}); err != nil {
		t.Fatalf("UpdateMessageTurnMeta: %v", err)
	}
	recRewrite := doReq("/api/bots/alpha/messages?limit=200&afterId="+url.QueryEscape(m3.ID), etagAfterM3)
	if recRewrite.Code != http.StatusOK {
		t.Fatalf("post-rewrite messages status = %d", recRewrite.Code)
	}
	var fullResp struct {
		Delta    bool                `json:"delta"`
		Messages []state.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(recRewrite.Body.Bytes(), &fullResp); err != nil {
		t.Fatalf("decode post-rewrite: %v", err)
	}
	if fullResp.Delta || len(fullResp.Messages) != 3 {
		t.Fatalf("expected full 3-message response after rewrite, got delta=%v count=%d", fullResp.Delta, len(fullResp.Messages))
	}
	etagAfterFull := recRewrite.Header().Get("ETag")

	// Inserting an out-of-order created_at message earlier than m3 must also bump rewriteVer
	// so ?afterId=m3 returns the full list instead of silently dropping the backfilled message.
	mBackfill, err := store.AppendMessage(state.ChatMessage{
		BotID:     "alpha",
		Role:      "stage",
		From:      "stage",
		Text:      "backfilled",
		CreatedAt: "2020-01-01T00:00:00.000000000Z",
	})
	tbMust(t, err)
	recBackfill := doReq("/api/bots/alpha/messages?limit=200&afterId="+url.QueryEscape(m3.ID), etagAfterFull)
	if recBackfill.Code != http.StatusOK {
		t.Fatalf("post-backfill messages status = %d", recBackfill.Code)
	}
	var backfillResp struct {
		Delta    bool                `json:"delta"`
		Messages []state.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(recBackfill.Body.Bytes(), &backfillResp); err != nil {
		t.Fatalf("decode post-backfill: %v", err)
	}
	if backfillResp.Delta || len(backfillResp.Messages) != 4 || backfillResp.Messages[0].ID != mBackfill.ID {
		t.Fatalf("expected full 4-message response starting with backfilled msg, got delta=%v count=%d first=%v", backfillResp.Delta, len(backfillResp.Messages), backfillResp.Messages)
	}
}

func TestCaptureSubHandlerJSONTimeoutDoesNotBlock(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)

	start := time.Now()
	slowDone := make(chan struct{})
	res := captureSubHandlerJSONWithTimeout(func(w http.ResponseWriter, r *http.Request) {
		defer close(slowDone)
		select {
		case <-time.After(400 * time.Millisecond):
			writeJSON(w, http.StatusOK, map[string]any{"slow": true})
		case <-r.Context().Done():
			time.Sleep(150 * time.Millisecond)
			writeJSON(w, http.StatusOK, map[string]any{"late": true})
		}
	}, req, "/api/slow", 40*time.Millisecond)
	elapsed := time.Since(start)
	if res != nil {
		t.Fatalf("expected nil on timed-out sub-handler, got %s", string(res))
	}
	if elapsed >= 200*time.Millisecond {
		t.Fatalf("sub-handler timeout blocked too long: %v", elapsed)
	}
	<-slowDone

	fast := captureSubHandlerJSONWithTimeout(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}, req, "/api/fast", 200*time.Millisecond)
	if len(fast) == 0 {
		t.Fatalf("expected valid JSON from fast sub-handler")
	}
}

func TestBootstrapIncludesDirectMeshLink(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-mesh-tok"
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	srv.directMeshLinkMu.Lock()
	srv.directMeshLinkVal = "mesh://testpeer@192.168.1.10:4789?addr=%5B2409%3A%3A1%5D%3A4789"
	srv.directMeshLinkExp = time.Now().Add(time.Minute)
	srv.directMeshLinkMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d", rec.Code)
	}
	var payload struct {
		DirectMeshLink string `json:"directMeshLink"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.DirectMeshLink != "mesh://testpeer@192.168.1.10:4789?addr=%5B2409%3A%3A1%5D%3A4789" {
		t.Fatalf("unexpected directMeshLink: %q", payload.DirectMeshLink)
	}
}

func TestBootstrapIncludesClusterMeshEntryLinksWithoutTokens(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-cluster-tok"
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "peer-a", URL: "mesh://1111111111111111111111111111111111111111111111111111111111111111@192.168.1.20:4789?addr=%5B2409%3A%3A20%5D%3A4789#token=secret-must-strip", Token: "secret-peer-tok"},
			},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d", rec.Code)
	}
	var payload struct {
		MeshEntryLinks []string `json:"meshEntryLinks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.MeshEntryLinks) == 0 {
		t.Fatalf("expected non-empty meshEntryLinks")
	}
	for _, l := range payload.MeshEntryLinks {
		if url.QueryEscape(l) == "" || len(l) == 0 {
			t.Fatalf("empty entry link")
		}
		if contains := (len(l) >= 6 && (func() bool {
			for i := 0; i+6 <= len(l); i++ {
				if l[i:i+6] == "secret" || l[i:i+6] == "#token" {
					return true
				}
			}
			return false
		}())); contains {
			t.Fatalf("meshEntryLinks leaked secret/token: %q", l)
		}
	}
}

func TestBootstrapFastReturnWhenSlowSubHandlersCold(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-fast-tok"
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	unblock := make(chan struct{})
	srv.bootstrapCache.mu.Lock()
	delete(srv.bootstrapCache.entries, "tailscale")
	delete(srv.bootstrapCache.entries, "update")
	srv.bootstrapCache.testOverrides["tailscale"] = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "state": "disabled", "warmed": true})
		case <-r.Context().Done():
		}
	}
	srv.bootstrapCache.testOverrides["update"] = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
			writeJSON(w, http.StatusOK, map[string]any{"state": "idle", "warmed": true})
		case <-r.Context().Done():
		}
	}
	srv.bootstrapCache.mu.Unlock()

	doBoot := func() (*httptest.ResponseRecorder, time.Duration) {
		req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		start := time.Now()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec, time.Since(start)
	}

	rec1, elapsed1 := doBoot()
	if rec1.Code != http.StatusOK {
		t.Fatalf("cold bootstrap status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	if elapsed1 >= 250*time.Millisecond {
		t.Fatalf("expected cold /api/bootstrap to complete in <250ms even with slow tailscale/update, took %v", elapsed1)
	}

	// Unblock background refresh and verify subsequent call returns cached values immediately.
	close(unblock)
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec2, elapsed2 := doBoot()
		if rec2.Code != http.StatusOK {
			t.Fatalf("warm bootstrap status=%d", rec2.Code)
		}
		var body struct {
			Tailscale map[string]any `json:"tailscale"`
			Update    map[string]any `json:"update"`
		}
		if err := json.Unmarshal(rec2.Body.Bytes(), &body); err == nil && body.Tailscale != nil && body.Update != nil {
			if elapsed2 >= 50*time.Millisecond {
				t.Fatalf("expected warm /api/bootstrap to complete in <50ms, took %v", elapsed2)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for background bootstrap sub-handler cache to warm")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBootstrapETagNotModifiedAndTerminalTaskCompaction(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-etag-tok"
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	longPrompt := strings.Repeat("你", 900)
	longOutput := strings.Repeat("a", 900)
	doneTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		Title:    "finished task",
		Prompt:   longPrompt,
		Status:   state.TaskStatusCompleted,
		DeviceID: "local",
		Delivery: state.TaskDeliveryWake,
		Output:   longOutput,
		LiveText: "should be stripped",
		Tools:    []string{"read_file", "run_command", "edit_file"},
	})
	tbMust(t, err)
	activeTask, err := store.CreateBotTask(state.BotTask{
		BotID:    "alpha",
		Kind:     state.TaskKindWorker,
		Title:    "running task",
		Prompt:   longPrompt,
		Status:   state.TaskStatusRunning,
		DeviceID: "local",
		Delivery: state.TaskDeliveryWake,
		Output:   longOutput,
		LiveText: "keep live text",
		Tools:    []string{"read_file", "run_command"},
	})
	tbMust(t, err)

	longMsg := strings.Repeat("字", 600)
	_, err = store.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		From:  "alpha",
		Text:  longMsg,
		Tools: []string{"read_file", "edit_file"},
	})
	tbMust(t, err)

	doReq := func(target, inm string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if inm != "" {
			req.Header.Set("If-None-Match", inm)
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	rec1 := doReq("/api/bootstrap", "")
	if rec1.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header on /api/bootstrap")
	}

	var boot struct {
		TasksByBot map[string][]state.BotTask `json:"tasksByBot"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	byID := make(map[string]state.BotTask)
	for _, tk := range boot.TasksByBot["alpha"] {
		byID[tk.ID] = tk
	}
	gotDone := byID[doneTask.ID]
	if len(gotDone.Tools) != 0 || gotDone.LiveText != "" {
		t.Fatalf("expected terminal task tools/liveText stripped, got tools=%v liveText=%q", gotDone.Tools, gotDone.LiveText)
	}
	if utf8.RuneCountInString(gotDone.Prompt) != bootstrapTerminalTaskTextLimit+1 || !strings.HasSuffix(gotDone.Prompt, "…") {
		t.Fatalf("expected terminal prompt truncated to %d+1 runes, got %d", bootstrapTerminalTaskTextLimit, utf8.RuneCountInString(gotDone.Prompt))
	}
	if utf8.RuneCountInString(gotDone.Output) != bootstrapTerminalTaskTextLimit+1 || !strings.HasSuffix(gotDone.Output, "…") {
		t.Fatalf("expected terminal output truncated to %d+1 runes, got %d", bootstrapTerminalTaskTextLimit, utf8.RuneCountInString(gotDone.Output))
	}

	gotActive := byID[activeTask.ID]
	if len(gotActive.Tools) != 2 || utf8.RuneCountInString(gotActive.Prompt) != 900 || utf8.RuneCountInString(gotActive.Output) != 900 {
		t.Fatalf("expected running task untouched, got tools=%v promptRunes=%d outputRunes=%d", gotActive.Tools, utf8.RuneCountInString(gotActive.Prompt), utf8.RuneCountInString(gotActive.Output))
	}

	// Second request with matching ETag returns 304 Not Modified with empty body.
	rec304 := doReq("/api/bootstrap", etag)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body on matching If-None-Match, got status=%d len=%d", rec304.Code, rec304.Body.Len())
	}

	// /api/projects also supports ETag + 304 Not Modified.
	recProj := doReq("/api/projects", "")
	if recProj.Code != http.StatusOK || recProj.Header().Get("ETag") == "" {
		t.Fatalf("expected 200 with ETag on /api/projects, got status=%d etag=%q", recProj.Code, recProj.Header().Get("ETag"))
	}
	recProj304 := doReq("/api/projects", recProj.Header().Get("ETag"))
	if recProj304.Code != http.StatusNotModified || recProj304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body on /api/projects, got status=%d len=%d", recProj304.Code, recProj304.Body.Len())
	}

	// /api/sync/manifest supports ETag + 304 Not Modified independent of GeneratedAt.
	tbMust(t, os.WriteFile(filepath.Join(ws, "note.md"), []byte("hello"), 0o644))
	recMan1 := doReq("/api/sync/manifest?media=1", "")
	if recMan1.Code != http.StatusOK || recMan1.Header().Get("ETag") == "" {
		t.Fatalf("expected 200 with ETag on /api/sync/manifest, got status=%d etag=%q", recMan1.Code, recMan1.Header().Get("ETag"))
	}
	manEtag := recMan1.Header().Get("ETag")
	srv.syncService().InvalidateManifestCache() // force fresh rebuild with new GeneratedAt
	recMan304 := doReq("/api/sync/manifest?media=1", manEtag)
	if recMan304.Code != http.StatusNotModified || recMan304.Body.Len() != 0 {
		t.Fatalf("expected 304 empty body on /api/sync/manifest after rebuild, got status=%d len=%d", recMan304.Code, recMan304.Body.Len())
	}

	// Compact lastMessage preview on /api/bots without mutating full chat history.
	recBots := doReq("/api/bots", "")
	if recBots.Code != http.StatusOK {
		t.Fatalf("GET /api/bots status=%d", recBots.Code)
	}
	var botsResp struct {
		Bots []struct {
			ID          string             `json:"id"`
			LastMessage *state.ChatMessage `json:"lastMessage"`
		} `json:"bots"`
	}
	tbMust(t, json.Unmarshal(recBots.Body.Bytes(), &botsResp))
	if len(botsResp.Bots) != 1 || botsResp.Bots[0].LastMessage == nil {
		t.Fatalf("expected alpha lastMessage preview")
	}
	lm := botsResp.Bots[0].LastMessage
	if utf8.RuneCountInString(lm.Text) != botPreviewMessageTextLimit+1 || !strings.HasSuffix(lm.Text, "…") || len(lm.Tools) != 0 {
		t.Fatalf("expected compacted lastMessage preview (300+1 runes, no tools), got runes=%d tools=%v", utf8.RuneCountInString(lm.Text), lm.Tools)
	}
}

func TestBootstrapConcurrentWithUpdateManagerInit(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-updater-race-tok"
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_ = srv.updateManager()
	}()
	go func() {
		defer wg.Done()
		<-start
		req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("bootstrap status=%d body=%s", rec.Code, rec.Body.String())
		}
	}()
	close(start)
	wg.Wait()
}
