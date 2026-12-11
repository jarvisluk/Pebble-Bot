package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

type blockingProbeHarness struct {
	kind    string
	started chan struct{}
}

func (b *blockingProbeHarness) Kind() string                             { return b.kind }
func (b *blockingProbeHarness) Label() string                            { return b.kind }
func (b *blockingProbeHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (b *blockingProbeHarness) Close()                                   {}
func (b *blockingProbeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type compactNoopHarness struct{ noopHarness }

func (compactNoopHarness) SupportsCompact() bool { return true }

func TestSettingsSessionContextBotPatchHistoryAndCacheWindowsEndpoints(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	if err != nil {
		t.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatal(err)
	}
	probeH := &blockingProbeHarness{kind: "claude", started: make(chan struct{}, 4)}
	reg := harness.NewRegistry()
	reg.Register(probeH)
	reg.Register(compactNoopHarness{noopHarness{kind: "opencode"}})
	reg.Register(compactNoopHarness{noopHarness{kind: "agy"}})
	reg.Register(compactNoopHarness{noopHarness{kind: "codex"}})
	reg.Register(noopHarness{kind: "dsh"})

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "pebble.db"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		DefaultHarness: "claude",
		Bots: []config.BotConfig{
			{ID: "pub", Name: "Public", Workspace: filepath.Join(tmp, "pub"), Harness: "claude", Model: "claude-sonnet-4-5"},
			{ID: "priv", Name: "Private", Workspace: filepath.Join(tmp, "priv"), Harness: "claude", PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	// 1. GET /api/settings returns resolved sessionContext defaults.
	rec := doReq(http.MethodGet, "/api/settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings: %d %s", rec.Code, rec.Body.String())
	}
	var settingsResp struct {
		SessionContext   *config.SessionContextConfig `json:"sessionContext"`
		ShowContextStats *bool                        `json:"showContextStats"`
		Harnesses        []hub.HarnessInfo            `json:"harnesses"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.SessionContext == nil || settingsResp.SessionContext.IsAutoRotate() ||
		settingsResp.SessionContext.ShouldShowContextStats() ||
		settingsResp.SessionContext.ShowContextStats == nil ||
		settingsResp.ShowContextStats == nil || *settingsResp.ShowContextStats ||
		settingsResp.SessionContext.IsAutoCompact() ||
		settingsResp.SessionContext.HasExplicitContextWindow() ||
		settingsResp.SessionContext.ContextWindowTokens != 0 ||
		settingsResp.SessionContext.EffectiveContextWindowTokens() != config.DefaultSessionContextWindowTokens ||
		settingsResp.SessionContext.EffectiveAutoCompactThresholdPct() != config.DefaultSessionAutoCompactThreshold ||
		len(settingsResp.SessionContext.EffectiveAutoCompactHarnesses()) != 1 ||
		settingsResp.SessionContext.EffectiveAutoCompactHarnesses()[0] != "agy" ||
		settingsResp.SessionContext.EffectiveRecentMessages() != 16 ||
		settingsResp.SessionContext.EffectiveMinRotateTokens() != 24000 ||
		settingsResp.SessionContext.EffectiveFallbackTTLSec() != 300 {
		t.Fatalf("unexpected default sessionContext: %+v topShow=%v", settingsResp.SessionContext, settingsResp.ShowContextStats)
	}
	compactByID := map[string]bool{}
	for _, hi := range settingsResp.Harnesses {
		compactByID[hi.ID] = hi.SupportsCompact
	}
	if !compactByID["agy"] || !compactByID["codex"] || compactByID["dsh"] {
		t.Fatalf("unexpected supportsCompact flags: %+v", compactByID)
	}

	// 2. PUT /api/settings updates sessionContext and validates bounds & supportsCompact.
	bad := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"recentMessages":200}}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range recentMessages, got %d %s", bad.Code, bad.Body.String())
	}
	badWin := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"contextWindowTokens":1000}}`)
	if badWin.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range contextWindowTokens, got %d %s", badWin.Code, badWin.Body.String())
	}
	badPct := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactThresholdPct":40}}`)
	if badPct.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range autoCompactThresholdPct, got %d %s", badPct.Code, badPct.Body.String())
	}
	badHarness := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactHarnesses":["agy","dsh"]}}`)
	if badHarness.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported compact harness dsh, got %d %s", badHarness.Code, badHarness.Body.String())
	}
	upd := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoRotate":true,"recentMessages":20,"minRotateTokens":32000,"fallbackTtlSec":600,"showContextStats":true,"contextWindowTokens":250000,"autoCompact":true,"autoCompactThresholdPct":80,"autoCompactHarnesses":["agy","codex"]}}`)
	if upd.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings: %d %s", upd.Code, upd.Body.String())
	}
	if err := json.Unmarshal(upd.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if !settingsResp.SessionContext.IsAutoRotate() || !settingsResp.SessionContext.ShouldShowContextStats() ||
		settingsResp.ShowContextStats == nil || !*settingsResp.ShowContextStats ||
		!settingsResp.SessionContext.IsAutoCompact() ||
		settingsResp.SessionContext.ContextWindowTokens != 250000 ||
		settingsResp.SessionContext.EffectiveContextWindowTokens() != 250000 ||
		settingsResp.SessionContext.EffectiveAutoCompactThresholdPct() != 80 ||
		len(settingsResp.SessionContext.EffectiveAutoCompactHarnesses()) != 2 ||
		settingsResp.SessionContext.EffectiveRecentMessages() != 20 ||
		settingsResp.SessionContext.EffectiveMinRotateTokens() != 32000 || settingsResp.SessionContext.EffectiveFallbackTTLSec() != 600 {
		t.Fatalf("unexpected updated sessionContext: %+v", settingsResp.SessionContext)
	}
	// Explicit empty autoCompactHarnesses must persist as [] and omitting contextWindowTokens preserves 250000.
	updEmptyH := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactHarnesses":[]}}`)
	if updEmptyH.Code != http.StatusOK {
		t.Fatalf("PUT empty autoCompactHarnesses: %d %s", updEmptyH.Code, updEmptyH.Body.String())
	}
	settingsResp.SessionContext = nil
	if err := json.Unmarshal(updEmptyH.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.SessionContext == nil || len(settingsResp.SessionContext.EffectiveAutoCompactHarnesses()) != 0 ||
		settingsResp.SessionContext.ContextWindowTokens != 250000 {
		t.Fatalf("expected empty autoCompactHarnesses and preserved contextWindowTokens=250000, got %+v", settingsResp.SessionContext)
	}
	// Explicit contextWindowTokens: 0 resets back to auto (0).
	updResetWin := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"contextWindowTokens":0}}`)
	if updResetWin.Code != http.StatusOK {
		t.Fatalf("PUT contextWindowTokens=0: %d %s", updResetWin.Code, updResetWin.Body.String())
	}
	settingsResp.SessionContext = nil
	if err := json.Unmarshal(updResetWin.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.SessionContext == nil || settingsResp.SessionContext.ContextWindowTokens != 0 || settingsResp.SessionContext.HasExplicitContextWindow() {
		t.Fatalf("expected contextWindowTokens reset to 0 (auto), got %+v", settingsResp.SessionContext)
	}
	// Top-level showContextStats in PUT /api/settings also round-trips cleanly.
	updTop := doReq(http.MethodPut, "/api/settings", `{"showContextStats":false}`)
	if updTop.Code != http.StatusOK {
		t.Fatalf("PUT top-level showContextStats: %d %s", updTop.Code, updTop.Body.String())
	}
	if err := json.Unmarshal(updTop.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	if settingsResp.SessionContext.ShouldShowContextStats() || *settingsResp.ShowContextStats {
		t.Fatalf("expected showContextStats=false after top-level PUT, got %+v", settingsResp.SessionContext)
	}

	// 3. PATCH /api/bots/{id} sets and clears per-bot sessionContext.
	patchBot := doReq(http.MethodPatch, "/api/bots/pub", `{"sessionContext":{"recentMessages":8}}`)
	if patchBot.Code != http.StatusOK {
		t.Fatalf("PATCH /api/bots/pub: %d %s", patchBot.Code, patchBot.Body.String())
	}
	var botResp hub.BotStatus
	if err := json.Unmarshal(patchBot.Body.Bytes(), &botResp); err != nil {
		t.Fatal(err)
	}
	if botResp.SessionContext == nil || botResp.SessionContext.RecentMessages == nil || *botResp.SessionContext.RecentMessages != 8 {
		t.Fatalf("expected bot sessionContext.recentMessages=8, got %+v", botResp.SessionContext)
	}
	clearBot := doReq(http.MethodPatch, "/api/bots/pub", `{"clearSessionContext":true}`)
	if clearBot.Code != http.StatusOK {
		t.Fatalf("PATCH clearSessionContext: %d %s", clearBot.Code, clearBot.Body.String())
	}
	botResp = hub.BotStatus{}
	if err := json.Unmarshal(clearBot.Body.Bytes(), &botResp); err != nil {
		t.Fatal(err)
	}
	if botResp.SessionContext != nil {
		t.Fatalf("expected cleared bot sessionContext, got %+v", botResp.SessionContext)
	}

	// 4. History search routes + PrivateSessions enforcement.
	pubSess, _ := store.EnsureActiveSession("pub", "claude", "claude-sonnet-4-5")
	privSess, _ := store.EnsureActiveSession("priv", "claude", "claude-sonnet-4-5")
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "pub", SessionID: pubSess.ID, Turn: 1, Role: "user", Text: "Deploy kubernetes manifest"})
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "priv", SessionID: privSess.ID, Turn: 1, Role: "user", Text: "Deploy secret vault key"})

	histOK := doReq(http.MethodGet, "/api/bots/pub/history?query=Deploy&callerBotId=pub", "")
	if histOK.Code != http.StatusOK {
		t.Fatalf("GET /api/bots/pub/history: %d %s", histOK.Code, histOK.Body.String())
	}
	var histRes state.HistorySearchResult
	if err := json.Unmarshal(histOK.Body.Bytes(), &histRes); err != nil {
		t.Fatal(err)
	}
	if histRes.Total != 1 || len(histRes.Hits) != 1 || histRes.Hits[0].BotID != "pub" {
		t.Fatalf("unexpected pub history result: %+v", histRes)
	}

	histForbid := doReq(http.MethodGet, "/api/bots/priv/history?query=Deploy&callerBotId=pub", "")
	if histForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 searching private bot history from pub, got %d %s", histForbid.Code, histForbid.Body.String())
	}

	histAll := doReq(http.MethodGet, "/api/history?botId=*&query=Deploy&callerBotId=pub", "")
	if histAll.Code != http.StatusOK {
		t.Fatalf("GET /api/history: %d %s", histAll.Code, histAll.Body.String())
	}
	histRes = state.HistorySearchResult{}
	if err := json.Unmarshal(histAll.Body.Bytes(), &histRes); err != nil {
		t.Fatal(err)
	}
	if histRes.Total != 1 || histRes.Hits[0].BotID != "pub" {
		t.Fatalf("expected wildcard history search to exclude private bot, got %+v", histRes)
	}

	// 5. Cache windows endpoints: list, start (202), conflict (409), cancel, delete.
	if err := store.UpsertCacheWindowProfile(state.CacheWindowProfile{
		ProfileKey:      "claude::anthropic::claude-sonnet-4-5",
		Harness:         "claude",
		Provider:        "anthropic",
		Model:           "claude-sonnet-4-5",
		Status:          "probed",
		LowerBoundSec:   285,
		UpperBoundSec:   315,
		EstimatedTTLSec: 300,
		Confidence:      0.95,
		SampleCount:     5,
	}); err != nil {
		t.Fatal(err)
	}

	listRec := doReq(http.MethodGet, "/api/cache-windows", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/cache-windows: %d %s", listRec.Code, listRec.Body.String())
	}
	var cwResp hub.CacheWindowsResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &cwResp); err != nil {
		t.Fatal(err)
	}
	if len(cwResp.Profiles) != 1 || cwResp.Profiles[0].ProfileKey != "claude::anthropic::claude-sonnet-4-5" {
		t.Fatalf("unexpected cache-windows list: %+v", cwResp)
	}

	probeRec := doReq(http.MethodPost, "/api/cache-windows/probe", `{"harness":"claude","model":"claude-sonnet-4-5"}`)
	if probeRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for probe start, got %d %s", probeRec.Code, probeRec.Body.String())
	}
	select {
	case <-probeH.started:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not start runner")
	}

	dupRec := doReq(http.MethodPost, "/api/cache-windows/probe", `{"harness":"claude","model":"claude-sonnet-4-5"}`)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate probe, got %d %s", dupRec.Code, dupRec.Body.String())
	}

	cancelRec := doReq(http.MethodPost, "/api/cache-windows/probe/cancel", `{"profileKey":"claude::anthropic::claude-sonnet-4-5"}`)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("POST cancel: %d %s", cancelRec.Code, cancelRec.Body.String())
	}

	delRec := doReq(http.MethodPost, "/api/cache-windows/profile/delete", `{"profileKey":"claude::anthropic::claude-sonnet-4-5"}`)
	if delRec.Code != http.StatusOK {
		t.Fatalf("POST delete: %d %s", delRec.Code, delRec.Body.String())
	}

	listAfter := doReq(http.MethodGet, "/api/cache-windows", "")
	cwResp = hub.CacheWindowsResponse{}
	if err := json.Unmarshal(listAfter.Body.Bytes(), &cwResp); err != nil {
		t.Fatal(err)
	}
	if len(cwResp.Profiles) != 0 {
		t.Fatalf("expected 0 profiles after delete, got %+v", cwResp.Profiles)
	}

	// 6. GET /api/context-stats returns rotation & per-bot passive cache hit rate telemetry.
	if _, err := store.AppendCacheWindowObservation(state.CacheWindowObservation{
		ProfileKey: "claude::anthropic::claude-sonnet-4-5",
		BotID:      "pub",
		Harness:    "claude",
		Provider:   "anthropic",
		Model:      "claude-sonnet-4-5",
		Source:     "passive",
		IdleSec:    90,
		Hit:        true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendCacheWindowObservation(state.CacheWindowObservation{
		ProfileKey: "claude::anthropic::claude-sonnet-4-5",
		BotID:      "other",
		Harness:    "claude",
		Provider:   "anthropic",
		Model:      "claude-sonnet-4-5",
		Source:     "passive",
		IdleSec:    90,
		Hit:        false,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InsertContextRotation(state.ContextRotationRecord{
		BotID:             "pub",
		OldSessionID:      "ses_old",
		NewSessionID:      "ses_new",
		PrevContextTokens: 45000,
		EstSeedTokens:     12000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompleteContextRotationByNewSession("ses_new", 13000); err != nil {
		t.Fatal(err)
	}

	badStats := doReq(http.MethodGet, "/api/context-stats?days=abc", "")
	if badStats.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid days, got %d %s", badStats.Code, badStats.Body.String())
	}
	statsRec := doReq(http.MethodGet, "/api/context-stats?botId=pub&days=30&limit=10", "")
	if statsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/context-stats: %d %s", statsRec.Code, statsRec.Body.String())
	}
	var statsResp state.ContextStatsSummary
	if err := json.Unmarshal(statsRec.Body.Bytes(), &statsResp); err != nil {
		t.Fatal(err)
	}
	if statsResp.BotID != "pub" || statsResp.Days != 30 || statsResp.CacheHitCount != 1 || statsResp.CacheEvalCount != 1 ||
		statsResp.TotalCacheHitRate != 1.0 || statsResp.RotationCount != 1 || statsResp.TotalSavedTokens != 32000 ||
		len(statsResp.RecentRotations) != 1 {
		t.Fatalf("unexpected context-stats response: %+v", statsResp)
	}
}
