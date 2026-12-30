package channel

import (
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSyncDeltaTurnTelemetryHTTPGetAndPost(t *testing.T) {
	t.Parallel()
	srvA, hA := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"tok-a"},"bots":[{"id":"alpha","name":"Alpha","harness":"claude"}]}`)
	srvB, hB := newTestServer(t, `{"http":{"host":"127.0.0.1","port":3790,"apiToken":"tok-b"},"bots":[{"id":"alpha","name":"Alpha","harness":"claude"}]}`)

	now := time.Now().UTC()
	ts1 := now.Add(-5 * time.Minute).Format(state.FixedWidthUTCFormat)
	ts2 := now.Add(-4 * time.Minute).Format(state.FixedWidthUTCFormat)

	// Host A has one local turn_telemetry row and one echoed row from host-b.
	tbMust(t, hA.Store().UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_sync_1", Turn: 1, BotID: "alpha", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		FirstStepContextTokens: 18500, ContextTokens: 18500, CacheHitRate: 0.0, PassiveHit: -1, IdleSec: -1,
		PromptVarEstTokens: 500, OriginHost: "host-a", CreatedAt: ts1,
	}))
	tbMust(t, hA.Store().UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_sync_1", Turn: 2, BotID: "alpha", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		FirstStepContextTokens: 22000, ContextTokens: 22000, CacheReadTokens: 19800, CacheHitRate: 0.90, PassiveHit: 1, IdleSec: 45,
		OriginHost: "host-a", CreatedAt: ts2,
	}))
	tbMust(t, hA.Store().UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_from_b", Turn: 2, BotID: "alpha", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		ContextTokens: 25000, CacheHitRate: 0.80, PassiveHit: 1, IdleSec: 30,
		OriginHost: "host-b", CreatedAt: ts2,
	}))

	// 1. Old peer GET without afterTelemetryAt must not receive turnTelemetry.
	reqOld := httptest.NewRequest(http.MethodGet, "/api/sync/delta?afterMsgId=0&excludeOrigin=host-b", nil)
	reqOld.Host = "127.0.0.1:3789"
	reqOld.Header.Set("Authorization", "Bearer tok-a")
	recOld := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recOld, reqOld)
	tbFailIf(t, recOld.Code != http.StatusOK, "old GET status=%d body=%s", recOld.Code, recOld.Body.String())
	var deltaOld state.SyncDelta
	tbMust(t, json.Unmarshal(recOld.Body.Bytes(), &deltaOld))
	tbFailIf(t, len(deltaOld.TurnTelemetry) != 0 || deltaOld.NextTelemetryCursor != "", "expected empty telemetry for old peer, got %+v", deltaOld)

	// 2. New peer GET with afterTelemetryAt=&excludeOrigin=host-b receives only host-a rows.
	reqNew := httptest.NewRequest(http.MethodGet, "/api/sync/delta?afterMsgId=0&afterTelemetryAt=&excludeOrigin=host-b", nil)
	reqNew.Host = "127.0.0.1:3789"
	reqNew.Header.Set("Authorization", "Bearer tok-a")
	recNew := httptest.NewRecorder()
	srvA.srv.Handler.ServeHTTP(recNew, reqNew)
	tbFailIf(t, recNew.Code != http.StatusOK, "new GET status=%d body=%s", recNew.Code, recNew.Body.String())
	var deltaNew state.SyncDelta
	tbMust(t, json.Unmarshal(recNew.Body.Bytes(), &deltaNew))
	tbFailIf(t, len(deltaNew.TurnTelemetry) != 2 || deltaNew.NextTelemetryCursor == "", "expected 2 host-a telemetry rows, got %+v", deltaNew)
	for _, r := range deltaNew.TurnTelemetry {
		tbFailIf(t, r.OriginHost == "host-b", "anti-echo failed: received host-b row %+v", r)
	}

	// 3. POST delta into Host B -> single-tx ImportSyncDelta updates Host B stats & EmpiricalColdStartBaseTokens.
	body, err := json.Marshal(deltaNew)
	tbMust(t, err)
	reqPost := httptest.NewRequest(http.MethodPost, "/api/sync/delta", bytes.NewReader(body))
	reqPost.Host = "127.0.0.1:3790"
	reqPost.Header.Set("Authorization", "Bearer tok-b")
	recPost := httptest.NewRecorder()
	srvB.srv.Handler.ServeHTTP(recPost, reqPost)
	tbFailIf(t, recPost.Code != http.StatusOK, "POST status=%d body=%s", recPost.Code, recPost.Body.String())
	var postResp map[string]any
	tbMust(t, json.Unmarshal(recPost.Body.Bytes(), &postResp))
	if got, _ := postResp["turnTelemetrySynced"].(float64); int(got) != 2 {
		t.Fatalf("expected turnTelemetrySynced=2, got %+v", postResp)
	}
	if got, _ := postResp["cacheWindowProfilesUpdated"].(float64); int(got) != 1 {
		t.Fatalf("expected cacheWindowProfilesUpdated=1, got %+v", postResp)
	}

	profB, foundProfB, err := hB.Store().GetCacheWindowProfile("claude::anthropic::claude-sonnet-4-6")
	tbFailIf(t, err != nil || !foundProfB, "expected Host B cache window profile hydrated via POST /api/sync/delta: found=%v err=%v", foundProfB, err)
	tbFailIf(t, profB.LowerBoundSec < 45 || profB.SampleCount != 1, "unexpected Host B hydrated profile: %+v", profB)

	statsB, err := hB.Store().GetContextStats("alpha", 7, 10)
	tbMust(t, err)
	tbFailIf(t, statsB.CacheEvalCount != 1 || statsB.CacheHitCount != 1 || statsB.TotalCacheHitRate != 1.0,
		"unexpected synced stats on Host B: %+v", statsB)
	if base := hB.Store().EmpiricalColdStartBaseTokens("alpha", "claude"); base != 18000 {
		t.Fatalf("expected synced EmpiricalColdStartBaseTokens=18000 (18500-500), got %d", base)
	}
}
