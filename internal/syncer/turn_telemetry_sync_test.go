package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSyncerPullAndPushTurnTelemetryWithOriginAntiEcho(t *testing.T) {
	t.Parallel()
	dirA := t.TempDir()
	dirB := t.TempDir()

	storeA, err := state.NewStore(filepath.Join(dirA, "a.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()
	if err := storeA.SetMeta("sync_host_id", "host-a"); err != nil {
		t.Fatalf("SetMeta A: %v", err)
	}

	storeB, err := state.NewStore(filepath.Join(dirB, "b.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()
	if err := storeB.SetMeta("sync_host_id", "host-b"); err != nil {
		t.Fatalf("SetMeta B: %v", err)
	}

	now := time.Now().UTC()
	ts1 := now.Add(-5 * time.Minute).Format(state.FixedWidthUTCFormat)
	ts2 := now.Add(-4 * time.Minute).Format(state.FixedWidthUTCFormat)

	// Host B has one local turn_telemetry row and one row originally from host-a (must not echo back).
	if err := storeB.UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_b_1", Turn: 2, BotID: "coder", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		InputTokens: 1500, CacheReadTokens: 18500, ContextTokens: 20000, FirstStepContextTokens: 20000,
		CacheHitRate: 0.925, PassiveHit: 1, IdleSec: 50, OriginHost: "host-b", CreatedAt: ts1,
	}); err != nil {
		t.Fatalf("UpsertTurnTelemetry B local: %v", err)
	}
	if err := storeB.UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_from_a", Turn: 2, BotID: "coder", Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
		ContextTokens: 20000, CacheHitRate: 0.50, PassiveHit: 0, IdleSec: 500, OriginHost: "host-a", CreatedAt: ts2,
	}); err != nil {
		t.Fatalf("UpsertTurnTelemetry B from A: %v", err)
	}

	// Host A has one local turn_telemetry row to push to Host B.
	if err := storeA.UpsertTurnTelemetry(state.TurnTelemetryRow{
		SessionID: "ses_a_1", Turn: 2, BotID: "coder", Harness: "agy", Provider: "google", Model: "gemini-4-neon-medium",
		InputTokens: 2000, CacheReadTokens: 28000, ContextTokens: 30000, FirstStepContextTokens: 30000,
		CacheHitRate: 0.9333, PassiveHit: 1, IdleSec: 40, OriginHost: "host-a", CreatedAt: ts2,
	}); err != nil {
		t.Fatalf("UpsertTurnTelemetry A local: %v", err)
	}

	// Peer HTTP server backed by storeB.
	var receivedPushes []state.SyncDelta
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		excludeOrigin := strings.TrimSpace(q.Get("excludeOrigin"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 1000
		}
		var tel []state.TurnTelemetryRow
		var nextTel string
		if q.Has("afterTelemetryAt") {
			var err error
			tel, nextTel, err = storeB.ExportTurnTelemetrySinceExcludingOrigin(q.Get("afterTelemetryAt"), limit, excludeOrigin)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(state.SyncDelta{
			TurnTelemetry:       tel,
			NextTelemetryCursor: nextTel,
		})
	})
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		var d state.SyncDelta
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		receivedPushes = append(receivedPushes, d)
		res, err := storeB.ImportSyncDelta(d)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":                  true,
			"messagesInserted":    res.Messages.Affected,
			"routineRunsInserted": res.RoutineRunsInserted,
			"sessionsSynced":      res.SessionsSynced,
			"turnTelemetrySynced": res.TurnTelemetrySynced,
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svcA := NewWithStore(&config.HubConfig{ProjectRoot: dirA}, storeA)
	cacheProfileCallbacks := 0
	svcA.SetOnCacheWindowProfilesUpdatedFunc(func() {
		cacheProfileCallbacks++
	})

	// 1. Pull from Host B into Host A: receives only host-b row (ses_b_1), NOT echoed ses_from_a,
	//    hydrates Host A's cache_window_profiles, and fires the invalidation callback.
	if _, _, _, _, err := svcA.pullDelta(context.Background(), srv.Client(), srv.URL, "", "host-b"); err != nil {
		t.Fatalf("pullDelta: %v", err)
	}
	var cntA int
	if err := storeA.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry WHERE session_id = 'ses_b_1'`).Scan(&cntA); err != nil || cntA != 1 {
		t.Fatalf("expected ses_b_1 pulled into Host A, cnt=%d err=%v", cntA, err)
	}
	var echoedCnt int
	if err := storeA.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry WHERE session_id = 'ses_from_a'`).Scan(&echoedCnt); err != nil || echoedCnt != 0 {
		t.Fatalf("expected host-a row NOT echoed back on pull, cnt=%d err=%v", echoedCnt, err)
	}
	if cacheProfileCallbacks != 1 {
		t.Fatalf("expected onCacheWindowProfilesUpdated callback once after pullDelta, got %d", cacheProfileCallbacks)
	}
	if profA, found, err := storeA.GetCacheWindowProfile("claude::anthropic::claude-sonnet-4-6"); err != nil || !found || profA.LowerBoundSec < 50 {
		t.Fatalf("expected Host A claude profile hydrated on pull, found=%v prof=%+v err=%v", found, profA, err)
	}

	// 2. Push from Host A into Host B: pushes only host-a row (ses_a_1), NOT echoed ses_b_1,
	//    and hydrates Host B's agy cache_window_profile.
	if _, _, _, err := svcA.pushDelta(context.Background(), srv.Client(), srv.URL, "", "host-b"); err != nil {
		t.Fatalf("pushDelta: %v", err)
	}
	if len(receivedPushes) != 1 || len(receivedPushes[0].TurnTelemetry) != 1 || receivedPushes[0].TurnTelemetry[0].SessionID != "ses_a_1" {
		t.Fatalf("expected 1 pushed turn_telemetry row (ses_a_1) with anti-echo for host-b, got %+v", receivedPushes)
	}
	var cntB int
	if err := storeB.DB().QueryRow(`SELECT COUNT(*) FROM turn_telemetry WHERE session_id = 'ses_a_1'`).Scan(&cntB); err != nil || cntB != 1 {
		t.Fatalf("expected ses_a_1 imported into Host B, cnt=%d err=%v", cntB, err)
	}
	if profB, found, err := storeB.GetCacheWindowProfile("agy::google::gemini-4-neon-medium"); err != nil || !found || profB.LowerBoundSec < 40 {
		t.Fatalf("expected Host B agy profile hydrated on push, found=%v prof=%+v err=%v", found, profB, err)
	}

	// 3. Second push is a no-op because cursor advanced past both ses_b_1 and ses_a_1.
	receivedPushes = nil
	if _, _, _, err := svcA.pushDelta(context.Background(), srv.Client(), srv.URL, "", "host-b"); err != nil {
		t.Fatalf("second pushDelta: %v", err)
	}
	if len(receivedPushes) != 0 {
		t.Fatalf("expected second pushDelta to send 0 requests, got %d", len(receivedPushes))
	}
}
