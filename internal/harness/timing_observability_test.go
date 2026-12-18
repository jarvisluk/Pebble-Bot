package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProcPoolAcquireSpawnMs(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()

	p1, rel1, info1, err := pool.acquireObserved("bot-timing", nil, func() (*fakePoolProc, error) {
		time.Sleep(20 * time.Millisecond)
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatalf("cold acquireObserved failed: %v", err)
	}
	if info1.Reused {
		t.Fatalf("expected cold acquire Reused=false")
	}
	if info1.AcquireSpawnMs < 10 {
		t.Fatalf("expected cold AcquireSpawnMs >= 10ms, got %d", info1.AcquireSpawnMs)
	}
	rel1()

	p2, rel2, info2, err := pool.acquireObserved("bot-timing", nil, func() (*fakePoolProc, error) {
		t.Fatal("start should not be called on warm reuse")
		return nil, nil
	})
	if err != nil {
		t.Fatalf("warm acquireObserved failed: %v", err)
	}
	defer rel2()
	if p2 != p1 {
		t.Fatalf("expected same pooled process on warm reuse")
	}
	if !info2.Reused {
		t.Fatalf("expected warm acquire Reused=true")
	}
	if info2.AcquireSpawnMs != 0 {
		t.Fatalf("expected warm AcquireSpawnMs=0, got %d", info2.AcquireSpawnMs)
	}

	_, relU, infoU, err := pool.acquireUnpooledObserved(func() (*fakePoolProc, error) {
		time.Sleep(20 * time.Millisecond)
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatalf("acquireUnpooledObserved failed: %v", err)
	}
	defer relU()
	if infoU.Reused {
		t.Fatalf("expected unpooled acquire Reused=false")
	}
	if infoU.AcquireSpawnMs < 10 {
		t.Fatalf("expected unpooled AcquireSpawnMs >= 10ms, got %d", infoU.AcquireSpawnMs)
	}
}

func TestTurnTimeoutPausedMs(t *testing.T) {
	t.Parallel()
	if got := TurnTimeoutPausedMs(context.Background()); got != 0 {
		t.Fatalf("expected 0 paused ms on plain context, got %d", got)
	}

	t.Run("pause_group_with_nested_pauses", func(t *testing.T) {
		t.Parallel()
		ctx, group := WithTurnTimeoutPauseGroup(context.Background())
		turnCtx, cancel := NewPausableTimeout(ctx, 5*time.Second)
		defer cancel()

		if got := TurnTimeoutPausedMs(turnCtx); got != 0 {
			t.Fatalf("expected 0 paused ms before pause, got %d", got)
		}

		resume1 := PauseTurnTimeout(turnCtx)
		resume2 := PauseTurnTimeout(turnCtx)
		time.Sleep(20 * time.Millisecond)
		inFlight := TurnTimeoutPausedMs(turnCtx)
		if inFlight < 10 {
			t.Fatalf("expected in-flight paused ms >= 10, got %d", inFlight)
		}
		resume2()
		time.Sleep(10 * time.Millisecond)
		resume1()
		// Double-calling resume must be a no-op.
		resume1()

		after := TurnTimeoutPausedMs(turnCtx)
		if after < 20 {
			t.Fatalf("expected cumulative paused ms >= 20, got %d", after)
		}
		if group.PausedDuration() < 20*time.Millisecond {
			t.Fatalf("expected group PausedDuration >= 20ms, got %v", group.PausedDuration())
		}
	})

	t.Run("standalone_pausable_deadline", func(t *testing.T) {
		t.Parallel()
		turnCtx, cancel := NewPausableTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resume := PauseTurnTimeout(turnCtx)
		time.Sleep(20 * time.Millisecond)
		resume()

		if got := TurnTimeoutPausedMs(turnCtx); got < 10 {
			t.Fatalf("expected standalone paused ms >= 10, got %d", got)
		}
	})
}

func TestTurnTimingTrackerAndJSONRoundTrip(t *testing.T) {
	t.Parallel()
	ctx, _ := WithTurnTimeoutPauseGroup(context.Background())
	turnCtx, cancel := NewPausableTimeout(ctx, 5*time.Second)
	defer cancel()

	tracker := newTurnTimingTracker(time.Now().Add(-15 * time.Millisecond))
	tracker.markFirstEvent()
	tracker.onToolStart("call-1")
	time.Sleep(15 * time.Millisecond)
	tracker.onToolEnd("call-1")
	tracker.onToolStart("")
	time.Sleep(15 * time.Millisecond)
	tracker.onToolEnd("")

	resume := PauseTurnTimeout(turnCtx)
	time.Sleep(20 * time.Millisecond)
	resume()

	res := &TurnResult{Text: "ok", SessionID: "ses-1"}
	applyPoolAcquireInfo(res, "ses-1", poolAcquireInfo{
		Reused:         false,
		AcquireSpawnMs: 42,
		ColdReason:     "pool_env_digest_changed",
		EvictDetail:    "EXTRA:FOO",
	})
	tracker.applyTo(turnCtx, res)
	res.Timing.HandshakeMs = 11
	res.Timing.SessionOpenMs = 7

	if res.PoolColdReason != "pool_env_digest_changed" || res.PoolEvictDetail != "EXTRA:FOO" {
		t.Fatalf("expected pool cold reason/detail propagated, got %q / %q", res.PoolColdReason, res.PoolEvictDetail)
	}
	if res.Timing == nil {
		t.Fatal("expected non-nil Timing")
	}
	if res.Timing.PoolReused || res.Timing.AcquireSpawnMs != 42 {
		t.Fatalf("unexpected pool timing: %+v", res.Timing)
	}
	if res.Timing.FirstEventMs < 10 {
		t.Fatalf("expected FirstEventMs >= 10, got %d", res.Timing.FirstEventMs)
	}
	if res.Timing.ToolCalls != 2 || res.Timing.ToolMs < 20 {
		t.Fatalf("expected ToolCalls=2 and ToolMs>=20, got %+v", res.Timing)
	}
	if res.Timing.PauseWaitMs < 10 {
		t.Fatalf("expected PauseWaitMs >= 10, got %d", res.Timing.PauseWaitMs)
	}

	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("json.Marshal TurnResult failed: %v", err)
	}
	var decoded TurnResult
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal TurnResult failed: %v", err)
	}
	if decoded.Timing == nil || *decoded.Timing != *res.Timing {
		t.Fatalf("Timing JSON round-trip mismatch: got %+v want %+v", decoded.Timing, res.Timing)
	}
}

func TestACPHarnessTurnTimingColdVsWarm(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test requires unix")
	}
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "fake-acp.sh")
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"acp-ses-1"}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-ses-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"read_file","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-ses-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"acp-ses-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello from acp"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
      ;;
  esac
done
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake acp script: %v", err)
	}

	h := NewACPHarness(ACPOptions{
		Kind:     "test-acp",
		Label:    "Test ACP",
		Binaries: []string{scriptPath},
	})
	defer h.Close()

	ws := t.TempDir()
	opts := RunOptions{
		Bot:    config.BotConfig{ID: "acp-bot", Workspace: ws, TimeoutSec: 15},
		Prompt: "hi",
	}

	res1, err := h.RunTurn(context.Background(), opts)
	if err != nil {
		t.Fatalf("cold ACP RunTurn failed: %v", err)
	}
	if res1.Text != "hello from acp" {
		t.Fatalf("unexpected text: %q", res1.Text)
	}
	if res1.Timing == nil {
		t.Fatal("expected non-nil Timing on cold ACP turn")
	}
	if res1.Timing.PoolReused {
		t.Fatalf("expected cold ACP turn PoolReused=false")
	}
	if res1.Timing.ToolCalls != 1 {
		t.Fatalf("expected cold ACP turn ToolCalls=1, got %d", res1.Timing.ToolCalls)
	}

	opts.SessionID = res1.SessionID
	res2, err := h.RunTurn(context.Background(), opts)
	if err != nil {
		t.Fatalf("warm ACP RunTurn failed: %v", err)
	}
	if res2.Timing == nil {
		t.Fatal("expected non-nil Timing on warm ACP turn")
	}
	if !res2.Timing.PoolReused {
		t.Fatalf("expected warm ACP turn PoolReused=true, got %+v", res2.Timing)
	}
	if res2.Timing.AcquireSpawnMs != 0 {
		t.Fatalf("expected warm ACP turn AcquireSpawnMs=0, got %d", res2.Timing.AcquireSpawnMs)
	}
	if res2.Timing.HandshakeMs != 0 {
		t.Fatalf("expected warm ACP turn HandshakeMs=0, got %d", res2.Timing.HandshakeMs)
	}
	if res2.Timing.ToolCalls != 1 {
		t.Fatalf("expected warm ACP turn ToolCalls=1, got %d", res2.Timing.ToolCalls)
	}
}

func TestOpenCodeTurnTimingAndIsolatedPoolEvictionPropagation(t *testing.T) {
	t.Parallel()
	evCh := make(chan string, 16)
	prompted := make(chan struct{}, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprintf(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			for {
				select {
				case <-r.Context().Done():
					return
				case msg := <-evCh:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
					if flusher != nil {
						flusher.Flush()
					}
				}
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"id":"ses_timing_1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_timing_1/prompt":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			select {
			case prompted <- struct{}{}:
			default:
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_timing_1/form/frm_t1/reply":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			evCh <- `{"type":"session.tool.input.started","data":{"sessionID":"ses_timing_1","id":"c1","name":"read"}}`
			evCh <- `{"type":"session.tool.completed","data":{"sessionID":"ses_timing_1","id":"c1","name":"read"}}`
			evCh <- `{"type":"session.text.ended","data":{"sessionID":"ses_timing_1","text":"done"}}`
			evCh <- `{"type":"session.execution.succeeded","data":{"sessionID":"ses_timing_1"}}`
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	h := NewOpenCodeHarness(srv.URL)
	defer h.Close()

	go func() {
		<-prompted
		evCh <- `{"type":"form.created","data":{"form":{"id":"frm_t1","sessionID":"ses_timing_1","title":"Check","fields":[{"key":"q0","title":"Choice","type":"string"}]}}}`
	}()

	ctx, _ := WithTurnTimeoutPauseGroup(context.Background())
	ws := t.TempDir()
	res, err := h.RunTurn(ctx, RunOptions{
		Bot:    config.BotConfig{ID: "oc-timing-bot", Workspace: ws, TimeoutSec: 30},
		Prompt: "run",
		OnQuestion: func(qCtx context.Context, _ QuestionRequest) (QuestionResponse, error) {
			resume := PauseTurnTimeout(qCtx)
			defer resume()
			time.Sleep(20 * time.Millisecond)
			return QuestionResponse{Answers: map[string]any{"q0": "yes"}}, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenCode RunTurn failed: %v", err)
	}
	if res.Timing == nil {
		t.Fatal("expected non-nil Timing on OpenCode turn")
	}
	if res.Timing.ToolCalls != 1 {
		t.Fatalf("expected ToolCalls=1, got %d", res.Timing.ToolCalls)
	}
	if res.Timing.PauseWaitMs < 10 {
		t.Fatalf("expected PauseWaitMs >= 10 from OnQuestion pause, got %d", res.Timing.PauseWaitMs)
	}

	// Verify isoPool warm reuse and eviction reason/detail reporting.
	isoHarness := NewOpenCodeHarness("")
	defer isoHarness.Close()

	baseOpts := RunOptions{
		Bot:      config.BotConfig{ID: "oc-iso-bot", Workspace: ws, TimeoutSec: 10},
		ExtraEnv: map[string]string{"FOO": "v1"},
		MCPEnv:   map[string]string{"PEBBLE_ROLE": "worker"},
	}
	cachedSrv := &ocServer{
		baseURL:  srv.URL,
		down:     make(chan struct{}),
		resyncCh: make(chan struct{}),
		subs:     make(map[string]*ocSub),
		poolKey:  "oc-iso-bot",
		isoKey:   opencodeIsolatedPoolKey(baseOpts),
		envFP:    computePoolEnvFingerprint(baseOpts, poolDigestBase|poolDigestIncludeMCP),
	}
	isoHarness.mu.Lock()
	isoHarness.isoPool = map[string]*ocServer{"oc-iso-bot": cachedSrv}
	isoHarness.mu.Unlock()

	gotSrv, rel, infoWarm, err := isoHarness.acquireIsolatedServer(context.Background(), baseOpts)
	if err != nil {
		t.Fatalf("warm acquireIsolatedServer failed: %v", err)
	}
	rel()
	if gotSrv != cachedSrv || !infoWarm.Reused || infoWarm.AcquireSpawnMs != 0 {
		t.Fatalf("expected warm isoPool reuse, got info=%+v", infoWarm)
	}

	// Trigger env digest eviction with a cancelled context so startIsolatedServer exits
	// immediately while acquireIsolatedServer still populates ColdReason + EvictDetail.
	changedOpts := baseOpts
	changedOpts.ExtraEnv = map[string]string{"FOO": "v2"}
	cancelCtx, cancelEvict := context.WithCancel(context.Background())
	cancelEvict()
	_, _, infoEvict, err := isoHarness.acquireIsolatedServer(cancelCtx, changedOpts)
	if err == nil {
		t.Fatal("expected error starting isolated server with cancelled context after eviction")
	}
	if infoEvict.Reused {
		t.Fatalf("expected evicted acquire Reused=false")
	}
	if infoEvict.ColdReason != "pool_env_digest_changed" {
		t.Fatalf("expected ColdReason=pool_env_digest_changed, got %q", infoEvict.ColdReason)
	}
	if !strings.Contains(infoEvict.EvictDetail, "FOO") {
		t.Fatalf("expected EvictDetail to reference FOO, got %q", infoEvict.EvictDetail)
	}

	// Verify applyPoolAcquireInfo propagates the evicted isoPool info into TurnResult.
	evictRes := &TurnResult{SessionID: "ses_prev"}
	applyPoolAcquireInfo(evictRes, "ses_prev", infoEvict)
	if evictRes.PoolColdReason != "pool_env_digest_changed" || !strings.Contains(evictRes.PoolEvictDetail, "FOO") {
		t.Fatalf("expected TurnResult to carry OpenCode eviction reason/detail, got %q / %q", evictRes.PoolColdReason, evictRes.PoolEvictDetail)
	}
	if evictRes.Timing == nil || evictRes.Timing.PoolReused {
		t.Fatalf("expected TurnResult.Timing with PoolReused=false, got %+v", evictRes.Timing)
	}
}

func TestNetGenerationDurationMs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		totalMs int64
		timing  *TurnTiming
		want    int64
	}{
		{
			name:    "zero total returns 0",
			totalMs: 0,
			timing:  &TurnTiming{ToolMs: 100},
			want:    0,
		},
		{
			name:    "negative total returns 0",
			totalMs: -500,
			timing:  &TurnTiming{},
			want:    0,
		},
		{
			name:    "nil timing returns total",
			totalMs: 4200,
			timing:  nil,
			want:    4200,
		},
		{
			name:    "zero overhead returns total",
			totalMs: 30,
			timing:  &TurnTiming{PoolReused: true},
			want:    30,
		},
		{
			name:    "subtracts tool pause and warm session open",
			totalMs: 12000,
			timing: &TurnTiming{
				PoolReused:    true,
				SessionOpenMs: 200,
				ToolMs:        7000,
				PauseWaitMs:   1800,
			},
			want: 3000,
		},
		{
			name:    "cold spawn does not double count handshake and session open",
			totalMs: 10000,
			timing: &TurnTiming{
				AcquireSpawnMs: 1200,
				HandshakeMs:    400,
				SessionOpenMs:  500,
				ToolMs:         5000,
			},
			want: 3800,
		},
		{
			name:    "handshake plus session open exceeds spawn uses larger",
			totalMs: 10000,
			timing: &TurnTiming{
				AcquireSpawnMs: 600,
				HandshakeMs:    400,
				SessionOpenMs:  500,
				ToolMs:         4000,
			},
			want: 5100,
		},
		{
			name:    "pause overlapping inside tool call uses max(tool, pause)",
			totalMs: 68000,
			timing: &TurnTiming{
				ToolMs:      62000,
				PauseWaitMs: 60000,
			},
			want: 6000,
		},
		{
			name:    "parallel tools summing past total clamps safely to 0",
			totalMs: 10000,
			timing: &TurnTiming{
				ToolMs: 14000,
			},
			want: 0,
		},
		{
			name:    "tiny jitter sliver under 50ms clamps safely to 0",
			totalMs: 10000,
			timing: &TurnTiming{
				ToolMs: 9970,
			},
			want: 0,
		},
		{
			name:    "negative timing fields are sanitized",
			totalMs: 5000,
			timing: &TurnTiming{
				AcquireSpawnMs: -100,
				HandshakeMs:    -50,
				SessionOpenMs:  -20,
				ToolMs:         2000,
				PauseWaitMs:    -10,
			},
			want: 3000,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NetGenerationDurationMs(tc.totalMs, tc.timing); got != tc.want {
				t.Fatalf("NetGenerationDurationMs(%d, %+v) = %d, want %d", tc.totalMs, tc.timing, got, tc.want)
			}
		})
	}
	var nilRes *TurnResult
	if got := nilRes.GenerationDurationMs(); got != 0 {
		t.Fatalf("nil TurnResult.GenerationDurationMs() = %d, want 0", got)
	}
	res := &TurnResult{DurationMs: 8000, Timing: &TurnTiming{ToolMs: 5000, PauseWaitMs: 1000}}
	if got := res.GenerationDurationMs(); got != 2000 {
		t.Fatalf("TurnResult.GenerationDurationMs() = %d, want 2000", got)
	}
}
