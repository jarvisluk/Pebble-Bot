package channel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/state"
)

// MobileSyncFixture describes a repeatable message-sync benchmark fixture (F1–F4).
type MobileSyncFixture struct {
	Name        string
	Messages    int
	Bots        int
	Attachments bool
	BurstChunks int
	ChunkRateHz int
}

var mobileSyncFixtures = struct {
	F1 MobileSyncFixture
	F2 MobileSyncFixture
	F3 MobileSyncFixture
	F4 MobileSyncFixture
}{
	F1: MobileSyncFixture{Name: "F1_100msgs", Messages: 100, Bots: 1},
	F2: MobileSyncFixture{Name: "F2_500msgs", Messages: 500, Bots: 1},
	F3: MobileSyncFixture{Name: "F3_2000msgs_attachments_multibot", Messages: 2000, Bots: 4, Attachments: true},
	F4: MobileSyncFixture{Name: "F4_200chunks_s_burst", BurstChunks: 256, ChunkRateHz: 200},
}

func mobileSyncPercentiles(samples []time.Duration) (p50, p95, p99 time.Duration) {
	if len(samples) == 0 {
		return 0, 0, 0
	}
	cp := make([]time.Duration, len(samples))
	copy(cp, samples)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	pick := func(q float64) time.Duration {
		idx := int(float64(len(cp)-1) * q)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return cp[idx]
	}
	return pick(0.50), pick(0.95), pick(0.99)
}

func makeBenchMessages(f MobileSyncFixture) []state.ChatMessage {
	msgs := make([]state.ChatMessage, 0, f.Messages)
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for i := 0; i < f.Messages; i++ {
		botIdx := i % f.Bots
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		text := fmt.Sprintf("[%s] message #%d for bot-%d with realistic sync payload length for mobile JSON decode and delta-sync benchmarking.", f.Name, i, botIdx)
		if f.Attachments && i%10 == 0 {
			text += " [attachment: image/png 256KB ref=att_" + fmt.Sprintf("%04d", i) + "]"
		}
		msgs = append(msgs, state.ChatMessage{
			ID:        fmt.Sprintf("msg_%s_%04d", f.Name, i),
			BotID:     fmt.Sprintf("bot-%d", botIdx),
			Role:      role,
			Text:      text,
			CreatedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		})
	}
	return msgs
}

// TestMobileSyncBenchmarksAndGates executes S0, S3, S4, S5 and F1-F3 JSON encode/decode
// plus P2 non-flaky regression gates and prints machine-readable stats.
func TestMobileSyncBenchmarksAndGates(t *testing.T) {
	t.Parallel()
	// --- F1, F2, F3 JSON payload encode/decode P50/P95/P99 ---
	for _, fx := range []MobileSyncFixture{mobileSyncFixtures.F1, mobileSyncFixtures.F2, mobileSyncFixtures.F3} {
		msgs := makeBenchMessages(fx)
		payload, err := json.Marshal(msgs)
		if err != nil {
			t.Fatalf("%s marshal failed: %v", fx.Name, err)
		}
		const iters = 25
		encSamples := make([]time.Duration, iters)
		decSamples := make([]time.Duration, iters)
		for i := 0; i < iters; i++ {
			t0 := time.Now()
			b, err := json.Marshal(msgs)
			encSamples[i] = time.Since(t0)
			if err != nil || len(b) == 0 {
				t.Fatalf("%s enc failed: %v", fx.Name, err)
			}
			var out []state.ChatMessage
			t1 := time.Now()
			err = json.Unmarshal(b, &out)
			decSamples[i] = time.Since(t1)
			if err != nil || len(out) != len(msgs) {
				t.Fatalf("%s dec failed: %v got=%d want=%d", fx.Name, err, len(out), len(msgs))
			}
		}
		ep50, ep95, ep99 := mobileSyncPercentiles(encSamples)
		dp50, dp95, dp99 := mobileSyncPercentiles(decSamples)
		t.Logf("FIXTURE=%s msgs=%d bots=%d bytes=%d enc_p50=%.3fms enc_p95=%.3fms enc_p99=%.3fms dec_p50=%.3fms dec_p95=%.3fms dec_p99=%.3fms",
			fx.Name, fx.Messages, fx.Bots, len(payload),
			float64(ep50.Microseconds())/1000.0, float64(ep95.Microseconds())/1000.0, float64(ep99.Microseconds())/1000.0,
			float64(dp50.Microseconds())/1000.0, float64(dp95.Microseconds())/1000.0, float64(dp99.Microseconds())/1000.0)
	}

	rawCfg := `{
  "primaryBotId": "alpha",
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "opencode"}
  ]
}`
	_, srv, _ := setupLiveSyncNode(t, "bench-hub", rawCfg, nil)
	srv.healthCacheTTL = 2 * time.Second

	// --- S0: /api/health?checkHarnesses=0 handler latency ---
	s0Samples := make([]time.Duration, 50)
	for i := 0; i < len(s0Samples); i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/health?checkHarnesses=0", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer sync-tok")
		rec := httptest.NewRecorder()
		t0 := time.Now()
		srv.srv.Handler.ServeHTTP(rec, req)
		s0Samples[i] = time.Since(t0)
		if rec.Code != http.StatusOK {
			t.Fatalf("S0 /api/health returned %d body=%s", rec.Code, rec.Body.String())
		}
	}
	s0p50, s0p95, s0p99 := mobileSyncPercentiles(s0Samples)
	t.Logf("SCENARIO=S0_health_handler p50=%.3fms p95=%.3fms p99=%.3fms",
		float64(s0p50.Microseconds())/1000.0, float64(s0p95.Microseconds())/1000.0, float64(s0p99.Microseconds())/1000.0)
	// P2 gate: cached /api/health?checkHarnesses=0 handler must stay under 50ms P99.
	if s0p99 > 50*time.Millisecond {
		t.Fatalf("P2 GATE FAIL: S0 /api/health P99=%v exceeded 50ms", s0p99)
	}

	// --- S3: 40 chunks/s steady queue (zero drops expected) ---
	resetLiveSyncDroppedChunks()
	var s3Queue []liveSyncEvent
	s3Samples := make([]time.Duration, 40)
	for i := 0; i < 40; i++ {
		ev := liveSyncEvent{
			Type:    "turn_chunk",
			BotID:   "alpha",
			Payload: json.RawMessage(fmt.Sprintf(`{"seq":%d,"delta":"chunk"}`, i)),
		}
		t0 := time.Now()
		s3Queue = appendLiveSyncEvent(s3Queue, ev)
		s3Samples[i] = time.Since(t0)
	}
	s3Dropped := LiveSyncDroppedChunks()
	s3p50, s3p95, s3p99 := mobileSyncPercentiles(s3Samples)
	t.Logf("SCENARIO=S3_40chunks_s queued=%d dropped_chunks=%d p50=%.4fms p95=%.4fms p99=%.4fms",
		len(s3Queue), s3Dropped,
		float64(s3p50.Microseconds())/1000.0, float64(s3p95.Microseconds())/1000.0, float64(s3p99.Microseconds())/1000.0)
	if s3Dropped != 0 {
		t.Fatalf("P2 GATE FAIL: S3 expected 0 dropped_chunks, got %d", s3Dropped)
	}

	// --- S4: F4 >128 burst stream (256 chunks @ 200Hz equivalent) drop & reconcile ---
	resetLiveSyncDroppedChunks()
	var s4Queue []liveSyncEvent
	s4Samples := make([]time.Duration, mobileSyncFixtures.F4.BurstChunks)
	for i := 0; i < mobileSyncFixtures.F4.BurstChunks; i++ {
		ev := liveSyncEvent{
			Type:    "turn_chunk",
			BotID:   "alpha",
			Payload: json.RawMessage(fmt.Sprintf(`{"seq":%d,"delta":"burst-chunk-payload"}`, i)),
		}
		t0 := time.Now()
		s4Queue = appendLiveSyncEvent(s4Queue, ev)
		s4Samples[i] = time.Since(t0)
	}
	s4Dropped := LiveSyncDroppedChunks()
	expectedDropped := uint64(0)
	if mobileSyncFixtures.F4.BurstChunks > liveSyncMaxQueuedEvents {
		expectedDropped = uint64(mobileSyncFixtures.F4.BurstChunks - liveSyncMaxQueuedEvents)
	}
	s4p50, s4p95, s4p99 := mobileSyncPercentiles(s4Samples)
	t.Logf("SCENARIO=S4_burst_256 queued=%d max=%d dropped_chunks=%d expected_dropped=%d drop_rate=%.2f%% p50=%.4fms p95=%.4fms p99=%.4fms",
		len(s4Queue), liveSyncMaxQueuedEvents, s4Dropped, expectedDropped,
		float64(s4Dropped)/float64(mobileSyncFixtures.F4.BurstChunks)*100.0,
		float64(s4p50.Microseconds())/1000.0, float64(s4p95.Microseconds())/1000.0, float64(s4p99.Microseconds())/1000.0)
	expectedLen := mobileSyncFixtures.F4.BurstChunks
	if expectedLen > liveSyncMaxQueuedEvents {
		expectedLen = liveSyncMaxQueuedEvents
	}
	if s4Dropped != expectedDropped || len(s4Queue) != expectedLen {
		t.Fatalf("P2 GATE FAIL: S4 expected dropped=%d queued=%d, got dropped=%d queued=%d",
			expectedDropped, expectedLen, s4Dropped, len(s4Queue))
	}

	// --- S5: Dual-Hub bot_read_at convergence & idempotency (no double notifyLocalSyncChange) ---
	stA, err := state.NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	if err != nil {
		t.Fatalf("open hubA: %v", err)
	}
	defer func() { _ = stA.Close() }()
	stB, err := state.NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	if err != nil {
		t.Fatalf("open hubB: %v", err)
	}
	defer func() { _ = stB.Close() }()

	readAt := time.Now().UTC().Format(time.RFC3339Nano)
	msg, err := stA.AppendMessage(state.ChatMessage{
		ID:        "msg_s5_convergence_1",
		BotID:     "alpha",
		Role:      "user",
		Text:      "dual-hub bot_read_at convergence test",
		CreatedAt: readAt,
	})
	if err != nil {
		t.Fatalf("append msgA: %v", err)
	}
	if _, err := stB.AppendMessage(state.ChatMessage{
		ID:        msg.ID,
		BotID:     msg.BotID,
		Role:      msg.Role,
		Text:      msg.Text,
		CreatedAt: msg.CreatedAt,
	}); err != nil {
		t.Fatalf("append msgB: %v", err)
	}
	t0 := time.Now()
	updA, err := stA.MarkMessagesBotRead([]string{msg.ID}, readAt)
	if err != nil || len(updA) != 1 {
		t.Fatalf("mark read A failed: len=%d err=%v", len(updA), err)
	}
	updB, err := stB.MarkMessagesBotRead([]string{msg.ID}, readAt)
	convDur := time.Since(t0)
	if err != nil || len(updB) != 1 {
		t.Fatalf("mark read B failed: len=%d err=%v", len(updB), err)
	}
	dupA, err := stA.MarkMessagesBotRead([]string{msg.ID}, readAt)
	if err != nil || len(dupA) != 0 {
		t.Fatalf("P2 GATE FAIL: duplicate MarkMessagesBotRead A must return 0 rows, got len=%d err=%v", len(dupA), err)
	}
	dupB, err := stB.MarkMessagesBotRead([]string{msg.ID}, readAt)
	if err != nil || len(dupB) != 0 {
		t.Fatalf("P2 GATE FAIL: duplicate MarkMessagesBotRead B must return 0 rows, got len=%d err=%v", len(dupB), err)
	}
	t.Logf("SCENARIO=S5_bot_read_at_convergence dur=%.3fms idempotent_A=%v idempotent_B=%v",
		float64(convDur.Microseconds())/1000.0, len(dupA) == 0, len(dupB) == 0)

	// Measure handleSyncLivePost decode+apply latency under 4 concurrent workers.
	batchBody, _ := json.Marshal(liveSyncBatch{
		OriginHost: "remote-peer-bench",
		SentAt:     time.Now().UnixMilli(),
		Events: []liveSyncEvent{
			{Type: "turn_chunk", BotID: "alpha", Payload: json.RawMessage(`{"delta":"ok"}`)},
		},
	})
	var mu sync.Mutex
	postSamples := make([]time.Duration, 0, 40)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				req := httptest.NewRequest(http.MethodPost, "/api/sync/live", bytes.NewReader(batchBody))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer sync-tok")
				rec := httptest.NewRecorder()
				st := time.Now()
				srv.srv.Handler.ServeHTTP(rec, req)
				el := time.Since(st)
				mu.Lock()
				postSamples = append(postSamples, el)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	pp50, pp95, pp99 := mobileSyncPercentiles(postSamples)
	t.Logf("SCENARIO=S5_sync_live_post_4workers n=%d p50=%.3fms p95=%.3fms p99=%.3fms",
		len(postSamples),
		float64(pp50.Microseconds())/1000.0, float64(pp95.Microseconds())/1000.0, float64(pp99.Microseconds())/1000.0)
}

func BenchmarkLiveSyncQueueAppend(b *testing.B) {
	ev := liveSyncEvent{
		Type:    "turn_chunk",
		BotID:   "alpha",
		Payload: json.RawMessage(`{"delta":"benchmark chunk payload"}`),
	}
	var q []liveSyncEvent
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q = appendLiveSyncEvent(q, ev)
	}
}

func BenchmarkFixtureF3Unmarshal2000(b *testing.B) {
	data, err := json.Marshal(makeBenchMessages(mobileSyncFixtures.F3))
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out []state.ChatMessage
		if err := json.Unmarshal(data, &out); err != nil {
			b.Fatal(err)
		}
	}
}
