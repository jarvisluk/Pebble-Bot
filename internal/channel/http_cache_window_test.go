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
	store, msgStore, probeH, reg := tbVal(state.NewStore(filepath.Join(tmp, "pebble.db")))(t), tbVal(state.NewMessageStore(filepath.Join(tmp, "messages")))(t), &blockingProbeHarness{kind: "claude", started: make(chan struct{}, 4)}, harness.NewRegistry()
	reg.Register(probeH)
	reg.Register(compactNoopHarness{noopHarness{kind: "opencode"}})
	reg.Register(compactNoopHarness{noopHarness{kind: "agy"}})
	reg.Register(compactNoopHarness{noopHarness{kind: "codex"}})
	reg.Register(noopHarness{kind: "dsh"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "pebble.db"), MessagesDir: filepath.Join(tmp, "messages"), DefaultHarness: "claude", Bots: []config.BotConfig{{ID: "pub", Name: "Public", Workspace: filepath.Join(tmp, "pub"), Harness: "claude", Model: "claude-sonnet-4-5"}, {ID: "priv", Name: "Private", Workspace: filepath.Join(tmp, "priv"), Harness: "claude", PrivateSessions: true}}}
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
	rec := doReq(http.MethodGet, "/api/settings", "")
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/settings: %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var settingsResp struct {
		SessionContext   *config.SessionContextConfig `json:"sessionContext"`
		ShowContextStats *bool                        `json:"showContextStats"`
		Harnesses        []hub.HarnessInfo            `json:"harnesses"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &settingsResp))
	if settingsResp.SessionContext == nil || settingsResp.SessionContext.IsAutoRotate() || settingsResp.SessionContext.ShouldShowContextStats() || settingsResp.SessionContext.ShowContextStats == nil || settingsResp.ShowContextStats == nil || *settingsResp.ShowContextStats || settingsResp.SessionContext.IsAutoCompact() || settingsResp.SessionContext.HasExplicitContextWindow() || settingsResp.SessionContext.ContextWindowTokens != 0 || settingsResp.SessionContext.EffectiveContextWindowTokens() != config.DefaultSessionContextWindowTokens ||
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
	tbFailIf(t, !compactByID["agy"] || !compactByID["codex"] || compactByID["dsh"], "unexpected supportsCompact flags: %+v", compactByID)
	if bad := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"recentMessages":200}}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range recentMessages, got %d %s", bad.Code, bad.Body.String())
	}
	if badWin := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"contextWindowTokens":1000}}`); badWin.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range contextWindowTokens, got %d %s", badWin.Code, badWin.Body.String())
	}
	if badPct := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactThresholdPct":40}}`); badPct.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range autoCompactThresholdPct, got %d %s", badPct.Code, badPct.Body.String())
	}
	if badHarness := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactHarnesses":["agy","dsh"]}}`); badHarness.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported compact harness dsh, got %d %s", badHarness.Code, badHarness.Body.String())
	}
	upd := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoRotate":true,"recentMessages":20,"minRotateTokens":32000,"fallbackTtlSec":600,"showContextStats":true,"contextWindowTokens":250000,"autoCompact":true,"autoCompactThresholdPct":80,"autoCompactHarnesses":["agy","codex"]}}`)
	tbLazyF(t, upd.Code != http.StatusOK, "PUT /api/settings: %d %s", func() []any { return []any{upd.Code, upd.Body.String()} })
	tbMust(t, json.Unmarshal(upd.Body.Bytes(), &settingsResp))
	if !settingsResp.SessionContext.IsAutoRotate() || !settingsResp.SessionContext.ShouldShowContextStats() || settingsResp.ShowContextStats == nil || !*settingsResp.ShowContextStats || !settingsResp.SessionContext.IsAutoCompact() || settingsResp.SessionContext.ContextWindowTokens != 250000 || settingsResp.SessionContext.EffectiveContextWindowTokens() != 250000 || settingsResp.SessionContext.EffectiveAutoCompactThresholdPct() != 80 || len(settingsResp.SessionContext.EffectiveAutoCompactHarnesses()) != 2 || settingsResp.SessionContext.EffectiveRecentMessages() != 20 || settingsResp.SessionContext.EffectiveMinRotateTokens() != 32000 || settingsResp.SessionContext.EffectiveFallbackTTLSec() != 600 {
		t.Fatalf("unexpected updated sessionContext: %+v", settingsResp.SessionContext)
	}
	updEmptyH := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"autoCompactHarnesses":[]}}`)
	tbLazyF(t, updEmptyH.Code != http.StatusOK, "PUT empty autoCompactHarnesses: %d %s", func() []any { return []any{updEmptyH.Code, updEmptyH.Body.String()} })
	settingsResp.SessionContext = nil
	tbMust(t, json.Unmarshal(updEmptyH.Body.Bytes(), &settingsResp))
	tbFailIf(t, settingsResp.SessionContext == nil || len(settingsResp.SessionContext.EffectiveAutoCompactHarnesses()) != 0 || settingsResp.SessionContext.ContextWindowTokens != 250000, "expected empty autoCompactHarnesses and preserved contextWindowTokens=250000, got %+v", settingsResp.SessionContext)
	updResetWin := doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"contextWindowTokens":0}}`)
	tbLazyF(t, updResetWin.Code != http.StatusOK, "PUT contextWindowTokens=0: %d %s", func() []any { return []any{updResetWin.Code, updResetWin.Body.String()} })
	settingsResp.SessionContext = nil
	tbMust(t, json.Unmarshal(updResetWin.Body.Bytes(), &settingsResp))
	tbFailIf(t, settingsResp.SessionContext == nil || settingsResp.SessionContext.ContextWindowTokens != 0 || settingsResp.SessionContext.HasExplicitContextWindow(), "expected contextWindowTokens reset to 0 (auto), got %+v", settingsResp.SessionContext)
	updTop := doReq(http.MethodPut, "/api/settings", `{"showContextStats":false}`)
	tbLazyF(t, updTop.Code != http.StatusOK, "PUT top-level showContextStats: %d %s", func() []any { return []any{updTop.Code, updTop.Body.String()} })
	tbMust(t, json.Unmarshal(updTop.Body.Bytes(), &settingsResp))
	tbLazyF(t, settingsResp.SessionContext.ShouldShowContextStats() || *settingsResp.ShowContextStats, "expected showContextStats=false after top-level PUT, got %+v", func() []any { return []any{settingsResp.SessionContext} })
	patchBot := doReq(http.MethodPatch, "/api/bots/pub", `{"sessionContext":{"recentMessages":8}}`)
	tbLazyF(t, patchBot.Code != http.StatusOK, "PATCH /api/bots/pub: %d %s", func() []any { return []any{patchBot.Code, patchBot.Body.String()} })
	var botResp hub.BotStatus
	tbMust(t, json.Unmarshal(patchBot.Body.Bytes(), &botResp))
	tbFailIf(t, botResp.SessionContext == nil || botResp.SessionContext.RecentMessages == nil || *botResp.SessionContext.RecentMessages != 8, "expected bot sessionContext.recentMessages=8, got %+v", botResp.SessionContext)
	clearBot := doReq(http.MethodPatch, "/api/bots/pub", `{"clearSessionContext":true}`)
	tbLazyF(t, clearBot.Code != http.StatusOK, "PATCH clearSessionContext: %d %s", func() []any { return []any{clearBot.Code, clearBot.Body.String()} })
	botResp = hub.BotStatus{}
	tbMust(t, json.Unmarshal(clearBot.Body.Bytes(), &botResp))
	tbFailIf(t, botResp.SessionContext != nil, "expected cleared bot sessionContext, got %+v", botResp.SessionContext)
	pubSess, _ := store.EnsureActiveSession("pub", "claude", "claude-sonnet-4-5")
	privSess, _ := store.EnsureActiveSession("priv", "claude", "claude-sonnet-4-5")
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "pub", SessionID: pubSess.ID, Turn: 1, Role: "user", Text: "Deploy kubernetes manifest"})
	_, _ = store.AppendMessage(state.ChatMessage{BotID: "priv", SessionID: privSess.ID, Turn: 1, Role: "user", Text: "Deploy secret vault key"})
	histOK := doReq(http.MethodGet, "/api/bots/pub/history?query=Deploy&callerBotId=pub", "")
	tbLazyF(t, histOK.Code != http.StatusOK, "GET /api/bots/pub/history: %d %s", func() []any { return []any{histOK.Code, histOK.Body.String()} })
	var histRes state.HistorySearchResult
	tbMust(t, json.Unmarshal(histOK.Body.Bytes(), &histRes))
	tbFailIf(t, histRes.Total != 1 || len(histRes.Hits) != 1 || histRes.Hits[0].BotID != "pub", "unexpected pub history result: %+v", histRes)
	if histForbid := doReq(http.MethodGet, "/api/bots/priv/history?query=Deploy&callerBotId=pub", ""); histForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 searching private bot history from pub, got %d %s", histForbid.Code, histForbid.Body.String())
	}
	histAll := doReq(http.MethodGet, "/api/history?botId=*&query=Deploy&callerBotId=pub", "")
	tbLazyF(t, histAll.Code != http.StatusOK, "GET /api/history: %d %s", func() []any { return []any{histAll.Code, histAll.Body.String()} })
	histRes = state.HistorySearchResult{}
	tbMust(t, json.Unmarshal(histAll.Body.Bytes(), &histRes))
	tbFailIf(t, histRes.Total != 1 || histRes.Hits[0].BotID != "pub", "expected wildcard history search to exclude private bot, got %+v", histRes)
	tbMust(t, store.UpsertCacheWindowProfile(state.CacheWindowProfile{ProfileKey: "claude::anthropic::claude-sonnet-4-5", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Status: "probed", LowerBoundSec: 285, UpperBoundSec: 315, EstimatedTTLSec: 300, Confidence: 0.95, SampleCount: 5}))
	listRec := doReq(http.MethodGet, "/api/cache-windows", "")
	tbLazyF(t, listRec.Code != http.StatusOK, "GET /api/cache-windows: %d %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	var cwResp hub.CacheWindowsResponse
	tbMust(t, json.Unmarshal(listRec.Body.Bytes(), &cwResp))
	tbFailIf(t, len(cwResp.Profiles) != 1 || cwResp.Profiles[0].ProfileKey != "claude::anthropic::claude-sonnet-4-5", "unexpected cache-windows list: %+v", cwResp)
	if probeRec := doReq(http.MethodPost, "/api/cache-windows/probe", `{"harness":"claude","model":"claude-sonnet-4-5"}`); probeRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for probe start, got %d %s", probeRec.Code, probeRec.Body.String())
	}
	select {
	case <-probeH.started:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not start runner")
	}
	if dupRec := doReq(http.MethodPost, "/api/cache-windows/probe", `{"harness":"claude","model":"claude-sonnet-4-5"}`); dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate probe, got %d %s", dupRec.Code, dupRec.Body.String())
	}
	if cancelRec := doReq(http.MethodPost, "/api/cache-windows/probe/cancel", `{"profileKey":"claude::anthropic::claude-sonnet-4-5"}`); cancelRec.Code != http.StatusOK {
		t.Fatalf("POST cancel: %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	if delRec := doReq(http.MethodPost, "/api/cache-windows/profile/delete", `{"profileKey":"claude::anthropic::claude-sonnet-4-5"}`); delRec.Code != http.StatusOK {
		t.Fatalf("POST delete: %d %s", delRec.Code, delRec.Body.String())
	}
	listAfter := doReq(http.MethodGet, "/api/cache-windows", "")
	cwResp = hub.CacheWindowsResponse{}
	tbMust(t, json.Unmarshal(listAfter.Body.Bytes(), &cwResp))
	tbLazyF(t, len(cwResp.Profiles) != 0, "expected 0 profiles after delete, got %+v", func() []any { return []any{cwResp.Profiles} })
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(state.CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-5", BotID: "pub", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "passive", IdleSec: 90, Hit: true})))
	tbMust(t, tbDrop1(store.AppendCacheWindowObservation(state.CacheWindowObservation{ProfileKey: "claude::anthropic::claude-sonnet-4-5", BotID: "other", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-5", Source: "passive", IdleSec: 90, Hit: false})))
	tbMust(t, tbDrop1(store.InsertContextRotation(state.ContextRotationRecord{BotID: "pub", OldSessionID: "ses_old", NewSessionID: "ses_new", PrevContextTokens: 45000, EstSeedTokens: 12000})))
	tbMust(t, tbDrop1(store.CompleteContextRotationByNewSession("ses_new", 13000)))
	if badStats := doReq(http.MethodGet, "/api/context-stats?days=abc", ""); badStats.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid days, got %d %s", badStats.Code, badStats.Body.String())
	}
	statsRec := doReq(http.MethodGet, "/api/context-stats?botId=pub&days=30&limit=10", "")
	tbLazyF(t, statsRec.Code != http.StatusOK, "GET /api/context-stats: %d %s", func() []any { return []any{statsRec.Code, statsRec.Body.String()} })
	var statsResp state.ContextStatsSummary
	tbMust(t, json.Unmarshal(statsRec.Body.Bytes(), &statsResp))
	tbFailIf(t, statsResp.BotID != "pub" || statsResp.Days != 30 || statsResp.CacheHitCount != 1 || statsResp.CacheEvalCount != 1 || statsResp.TotalCacheHitRate != 1.0 || statsResp.RotationCount != 1 || statsResp.TotalSavedTokens != 32000 || len(statsResp.RecentRotations) != 1, "unexpected context-stats response: %+v", statsResp)
}
