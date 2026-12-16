package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type perfDiagTurnSpec struct {
	provider        string
	model           string
	text            string
	usage           harness.Usage
	timing          *harness.TurnTiming
	poolColdReason  string
	poolEvictDetail string
	sessionID       string
	err             error
	onRun           func(opts harness.RunOptions)
}

type perfDiagTestHarness struct {
	kind       string
	mu         sync.Mutex
	nextSpecs  []perfDiagTurnSpec
	sessionSeq atomic.Int64
}

func (p *perfDiagTestHarness) Kind() string                                 { return p.kind }
func (p *perfDiagTestHarness) Label() string                                { return p.kind }
func (p *perfDiagTestHarness) Models(context.Context) ([]string, error)     { return nil, nil }
func (p *perfDiagTestHarness) Close()                                       {}
func (p *perfDiagTestHarness) CleanupSession(context.Context, string) error { return nil }
func (p *perfDiagTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	p.mu.Lock()
	var spec perfDiagTurnSpec
	if len(p.nextSpecs) > 0 {
		spec, p.nextSpecs = p.nextSpecs[0], p.nextSpecs[1:]
	}
	p.mu.Unlock()
	if spec.onRun != nil {
		spec.onRun(opts)
	}
	if spec.err != nil {
		return nil, spec.err
	}
	sid := cmp.Or(spec.sessionID, opts.SessionID)
	if sid == "" {
		sid = fmt.Sprintf("rt_perf_%d", p.sessionSeq.Add(1))
	}
	return &harness.TurnResult{
		BotID:           opts.Bot.ID,
		SessionID:       sid,
		Provider:        cmp.Or(spec.provider, "anthropic"),
		Model:           cmp.Or(spec.model, opts.Bot.Model),
		Text:            cmp.Or(spec.text, "ok"),
		Usage:           spec.usage,
		PoolColdReason:  spec.poolColdReason,
		PoolEvictDetail: spec.poolEvictDetail,
		Timing:          spec.timing,
	}, nil
}

func newPerfDiagTestHub(t *testing.T, hImpl harness.Harness, bots []config.BotConfig, sc *config.SessionContextConfig, bg *config.BackgroundModelConfig) (*Hub, *time.Time, *sync.Mutex) {
	t.Helper()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "pebble.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		_ = st.Close()
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(hImpl)
	for i := range bots {
		if bots[i].Workspace == "" {
			bots[i].Workspace = filepath.Join(tmp, "ws", bots[i].ID)
		}
		if bots[i].Harness == "" {
			bots[i].Harness = hImpl.Kind()
		}
	}
	cfg := &config.HubConfig{
		StateFile:       filepath.Join(tmp, "pebble.db"),
		Bots:            bots,
		SessionContext:  sc,
		BackgroundModel: bg,
	}
	h := New(cfg, st, msgStore, reg)
	var clockMu sync.Mutex
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	t.Cleanup(func() {
		h.Close()
		_ = st.Close()
	})
	return h, &now, &clockMu
}

func findDiagEntries(h *Hub, category, msgPrefix string) []diaglog.Entry {
	res := h.DiagLogs().Query(diaglog.QueryFilter{Category: category, Limit: 100})
	var out []diaglog.Entry
	for _, e := range res.Entries {
		if strings.HasPrefix(e.Message, msgPrefix) {
			out = append(out, e)
		}
	}
	return out
}

func TestTurnPerfEnrichedFieldsAndPauseWaitWarnSuppression(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	h, now, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, nil)

	// Turn 1: wall clock 70s, but pauseWaitMs is 65s -> activeTotalMs is 5s (< 60s), so level must be "info".
	usage1 := harness.Usage{ContextWindowTokens: 200000}
	usage1.RecordStep(1000, 200, 9000, 0)
	usage1.RecordStep(1500, 100, 9500, 0)
	th.nextSpecs = []perfDiagTurnSpec{
		{
			model: "claude-sonnet-4-6",
			usage: usage1,
			timing: &harness.TurnTiming{
				PoolReused:     true,
				AcquireSpawnMs: 12,
				HandshakeMs:    34,
				SessionOpenMs:  56,
				ToolCalls:      3,
				ToolMs:         250,
				PauseWaitMs:    65000,
			},
			onRun: func(opts harness.RunOptions) {
				clockMu.Lock()
				*now = now.Add(50 * time.Millisecond)
				clockMu.Unlock()
				if opts.OnToolUse != nil {
					opts.OnToolUse("bash")
				}
				if opts.OnText != nil {
					opts.OnText("hello")
				}
				clockMu.Lock()
				*now = now.Add(70*time.Second - 50*time.Millisecond)
				clockMu.Unlock()
			},
		},
		// Turn 2: wall clock 70s, pauseWaitMs is 0 -> activeTotalMs is 70s (>= 60s), so level must be "warn".
		{
			model: "claude-sonnet-4-6",
			usage: usage1,
			timing: &harness.TurnTiming{
				PoolReused: false,
			},
			onRun: func(opts harness.RunOptions) {
				clockMu.Lock()
				*now = now.Add(50 * time.Millisecond)
				clockMu.Unlock()
				if opts.OnText != nil {
					opts.OnText("slow")
				}
				clockMu.Lock()
				*now = now.Add(70*time.Second - 50*time.Millisecond)
				clockMu.Unlock()
			},
		},
	}

	if _, err := h.Send(context.Background(), "coder", "hello", SendOptions{}); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	perfs := findDiagEntries(h, "perf", "turn_perf ")
	if len(perfs) != 1 {
		t.Fatalf("expected 1 turn_perf entry, got %d: %+v", len(perfs), perfs)
	}
	e1 := perfs[0]
	if e1.Level != "info" {
		t.Fatalf("expected turn_perf level=info when pauseWaitMs suppresses slow-turn warn, got %q (fields=%+v)", e1.Level, e1.Fields)
	}
	for k, want := range map[string]string{
		"botId":          "coder",
		"harness":        "claude",
		"turn":           "1",
		"usedRunnerd":    "false",
		"steps":          "2",
		"toolCalls":      "3",
		"cacheHitRate":   "0.9000",
		"coldReason":     "new_session",
		"poolReused":     "true",
		"acquireSpawnMs": "12",
		"handshakeMs":    "34",
		"sessionOpenMs":  "56",
		"toolMs":         "250",
		"pauseWaitMs":    "65000",
	} {
		if got := e1.Fields[k]; got != want {
			t.Errorf("turn_perf[%s] = %q, want %q", k, got, want)
		}
	}
	if e1.Fields["runId"] == "" || e1.Fields["sessionId"] == "" {
		t.Errorf("expected non-empty runId and sessionId in turn_perf: %+v", e1.Fields)
	}

	if _, err := h.Send(context.Background(), "coder", "slow turn", SendOptions{}); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	perfs = findDiagEntries(h, "perf", "turn_perf ")
	if len(perfs) != 2 {
		t.Fatalf("expected 2 turn_perf entries, got %d", len(perfs))
	}
	// Query returns newest-first; find the turn=2 entry.
	var e2 *diaglog.Entry
	for i := range perfs {
		if perfs[i].Fields["turn"] == "2" {
			e2 = &perfs[i]
			break
		}
	}
	if e2 == nil {
		t.Fatalf("turn 2 turn_perf not found in %+v", perfs)
	}
	if e2.Level != "warn" {
		t.Fatalf("expected turn_perf level=warn for 70s active turn without pauseWaitMs, got %q", e2.Level)
	}
}

func TestCacheDiagCorrelatedFieldsAndReasons(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	autoRotate := true
	sc := &config.SessionContextConfig{
		AutoRotate: &autoRotate,
	}
	h, now, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, sc, nil)

	u1 := harness.Usage{ContextWindowTokens: 200000}
	u1.RecordStepWithCacheTTL(500, 100, 0, 5000, 5000)

	u2 := harness.Usage{ContextWindowTokens: 200000}
	u2.RecordStep(5500, 100, 0, 5500)

	th.nextSpecs = []perfDiagTurnSpec{
		{
			model: "claude-sonnet-4-6",
			usage: u1,
		},
		{
			model:           "claude-sonnet-4-6",
			usage:           u2,
			poolColdReason:  "provider_ttl_expired",
			poolEvictDetail: "upstream_cache_expired",
		},
	}

	if _, err := h.Send(context.Background(), "coder", "turn 1", SendOptions{}); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	cacheDiags := findDiagEntries(h, "cache", "cache_diag")
	if len(cacheDiags) != 1 {
		t.Fatalf("expected 1 cache_diag after turn 1, got %d", len(cacheDiags))
	}
	cd1 := cacheDiags[0]
	perfs := findDiagEntries(h, "perf", "turn_perf ")
	if len(perfs) != 1 || cd1.Fields["runId"] != perfs[0].Fields["runId"] {
		t.Fatalf("expected cache_diag runId (%q) to match turn_perf runId (%+v)", cd1.Fields["runId"], perfs)
	}
	if cd1.Level != "info" {
		t.Errorf("expected turn 1 cache_diag level=info, got %q", cd1.Level)
	}
	for k, want := range map[string]string{
		"handoffKind":               "none",
		"firstStepInputTokens":      "5500",
		"firstStepCacheReadTokens":  "0",
		"firstStepCacheWriteTokens": "5000",
		"cacheWrite1hTokens":        "5000",
		"passiveRecorded":           "false",
		"passiveSkipReason":         "first_turn",
		"rotateDecision":            "none",
		"effectiveTtlSec":           "3600",
	} {
		if got := cd1.Fields[k]; got != want {
			t.Errorf("turn 1 cache_diag[%s] = %q, want %q", k, got, want)
		}
	}

	// Add a pending routine receipt to verify prefixFlags includes "receipts", and advance clock 120s.
	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID:       "coder",
		RoutineID:   "r1",
		RoutineName: "Daily Check",
		Trigger:     "schedule",
		Delivery:    "receipt",
		Status:      "ok",
		Output:      "all green",
	}); err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}
	clockMu.Lock()
	*now = now.Add(120 * time.Second)
	clockMu.Unlock()

	if _, err := h.Send(context.Background(), "coder", "turn 2 with more context", SendOptions{}); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	cacheDiags = findDiagEntries(h, "cache", "cache_diag")
	var cd2 *diaglog.Entry
	for i := range cacheDiags {
		if cacheDiags[i].Fields["turn"] == "2" {
			cd2 = &cacheDiags[i]
			break
		}
	}
	if cd2 == nil {
		t.Fatalf("turn 2 cache_diag not found in %+v", cacheDiags)
	}
	if cd2.Level != "warn" {
		t.Errorf("expected turn 2 cache_diag level=warn for provider_ttl_expired, got %q", cd2.Level)
	}
	if cd2.Fields["coldReason"] != "provider_ttl_expired" {
		t.Errorf("coldReason = %q, want provider_ttl_expired", cd2.Fields["coldReason"])
	}
	if cd2.Fields["poolEvictDetail"] != "upstream_cache_expired" {
		t.Errorf("poolEvictDetail = %q, want upstream_cache_expired", cd2.Fields["poolEvictDetail"])
	}
	if cd2.Fields["idleSec"] != "120" {
		t.Errorf("idleSec = %q, want 120", cd2.Fields["idleSec"])
	}
	if !strings.Contains(cd2.Fields["prefixFlags"], "receipts") {
		t.Errorf("expected prefixFlags to contain receipts, got %q", cd2.Fields["prefixFlags"])
	}
	if cd2.Fields["passiveRecorded"] != "true" {
		t.Errorf("expected passiveRecorded=true, got %q (skipReason=%q)", cd2.Fields["passiveRecorded"], cd2.Fields["passiveSkipReason"])
	}
	if !strings.HasPrefix(cd2.Fields["rotateDecision"], "skip:") {
		t.Errorf("expected rotateDecision to start with skip:, got %q", cd2.Fields["rotateDecision"])
	}

	// Verify cold_turn was also forwarded to diaglog.
	coldEntries := findDiagEntries(h, "cache", "cold_turn ")
	if len(coldEntries) != 1 || coldEntries[0].Level != "warn" || coldEntries[0].Fields["coldReason"] != "provider_ttl_expired" {
		t.Fatalf("expected 1 warn cold_turn entry, got %+v", coldEntries)
	}
}

func TestContextBuildPerfThresholdEmission(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	h, _, _ := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, nil)

	// Fast context build (< 150ms): no context_build_perf entry should be emitted.
	th.nextSpecs = []perfDiagTurnSpec{{model: "claude-sonnet-4-6"}}
	if _, err := h.Send(context.Background(), "coder", "fast build", SendOptions{}); err != nil {
		t.Fatalf("Send fast: %v", err)
	}
	if got := findDiagEntries(h, "perf", "context_build_perf"); len(got) != 0 {
		t.Fatalf("expected 0 context_build_perf entries for fast build, got %+v", got)
	}

	// Slow context build (>= 150ms): advance clock by 40ms on each h.now() call so contextBuildMs >= 150.
	base := time.Date(2026, 4, 1, 11, 0, 0, 0, time.UTC)
	var tick atomic.Int64
	h.setNowFunc(func() time.Time {
		n := tick.Add(1)
		return base.Add(time.Duration(n) * 40 * time.Millisecond)
	})
	th.nextSpecs = []perfDiagTurnSpec{{model: "claude-sonnet-4-6"}}
	if _, err := h.Send(context.Background(), "coder", "slow build", SendOptions{}); err != nil {
		t.Fatalf("Send slow: %v", err)
	}
	entries := findDiagEntries(h, "perf", "context_build_perf")
	if len(entries) != 1 {
		t.Fatalf("expected 1 context_build_perf entry, got %d: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.Level != "warn" {
		t.Errorf("expected level=warn, got %q", e.Level)
	}
	for _, key := range []string{"runId", "botId", "harness", "contextBuildMs", "sessionDbMs", "memSnapMs", "changedFilesMs", "projCtxMs", "attachMs"} {
		if _, ok := e.Fields[key]; !ok {
			t.Errorf("missing expected field %q in context_build_perf: %+v", key, e.Fields)
		}
	}
}

func TestTaskTurnPerfAndBgModelPerf(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	bgCfg := &config.BackgroundModelConfig{
		Provider: config.BackgroundModelProviderHarness,
		Harness:  "claude",
		Model:    "claude-haiku-4-5",
	}
	h, now, clockMu := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, bgCfg)

	// 1. Background task turn perf (ok + error).
	taskUsage := harness.Usage{}
	taskUsage.RecordStep(200, 50, 800, 0)
	taskUsage.RecordStep(100, 40, 900, 0)
	th.nextSpecs = []perfDiagTurnSpec{
		{
			model: "claude-sonnet-4-6",
			usage: taskUsage,
			timing: &harness.TurnTiming{
				PoolReused:     true,
				AcquireSpawnMs: 18,
				ToolCalls:      2,
			},
			onRun: func(opts harness.RunOptions) {
				clockMu.Lock()
				*now = now.Add(25 * time.Millisecond)
				clockMu.Unlock()
				if opts.OnToolUse != nil {
					opts.OnToolUse("read_file")
				}
				if opts.OnText != nil {
					opts.OnText("done")
				}
				clockMu.Lock()
				*now = now.Add(75 * time.Millisecond)
				clockMu.Unlock()
			},
		},
		{
			err: errors.New("boom"),
		},
	}

	task := &state.BotTask{
		ID:          "tsk_perf_1",
		BotID:       "coder",
		Kind:        state.TaskKindWorker,
		Harness:     "claude",
		Model:       "claude-sonnet-4-6",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 1,
	}
	if _, err := h.store.CreateBotTask(*task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if _, err := h.executeBotTaskTurn(context.Background(), task, "do work", nil, TaskSpawnRequest{BotID: "coder"}, 0, false, 1, nil); err != nil {
		t.Fatalf("executeBotTaskTurn ok: %v", err)
	}
	if _, err := h.executeBotTaskTurn(context.Background(), task, "fail work", nil, TaskSpawnRequest{BotID: "coder"}, 0, true, 2, nil); err == nil {
		t.Fatalf("expected executeBotTaskTurn error")
	}

	taskPerfs := findDiagEntries(h, "perf", "task_turn_perf ")
	if len(taskPerfs) != 2 {
		t.Fatalf("expected 2 task_turn_perf entries, got %d: %+v", len(taskPerfs), taskPerfs)
	}
	var okEntry, errEntry *diaglog.Entry
	for i := range taskPerfs {
		switch taskPerfs[i].Fields["status"] {
		case "ok":
			okEntry = &taskPerfs[i]
		case "error":
			errEntry = &taskPerfs[i]
		}
	}
	if okEntry == nil || errEntry == nil {
		t.Fatalf("expected both ok and error task_turn_perf entries, got %+v", taskPerfs)
	}
	for k, want := range map[string]string{
		"taskId":         "tsk_perf_1",
		"botId":          "coder",
		"harness":        "claude",
		"model":          "claude-sonnet-4-6",
		"durationMs":     "100",
		"ttftMs":         "25",
		"usedRunnerd":    "false",
		"steps":          "2",
		"toolCalls":      "2",
		"cacheHitRate":   "0.8000",
		"poolReused":     "true",
		"acquireSpawnMs": "18",
	} {
		if got := okEntry.Fields[k]; got != want {
			t.Errorf("task_turn_perf ok[%s] = %q, want %q", k, got, want)
		}
	}
	if errEntry.Level != "warn" {
		t.Errorf("expected error task_turn_perf level=warn, got %q", errEntry.Level)
	}

	// 2. Background model perf (ok + error).
	bgUsage := harness.Usage{InputTokens: 320, OutputTokens: 45}
	th.nextSpecs = []perfDiagTurnSpec{
		{model: "claude-haiku-4-5", text: "OK", usage: bgUsage},
		{err: errors.New("bg failed")},
	}
	if _, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskTest, BotID: "coder", Prompt: "ping"}); err != nil {
		t.Fatalf("RunBackgroundTask ok: %v", err)
	}
	if _, err := h.RunBackgroundTask(context.Background(), BackgroundRunOptions{Kind: BgTaskSessionFlush, BotID: "coder", Prompt: "flush"}); err == nil {
		t.Fatalf("expected RunBackgroundTask error")
	}

	bgPerfs := findDiagEntries(h, "perf", "bg_model_perf ")
	if len(bgPerfs) != 2 {
		t.Fatalf("expected 2 bg_model_perf entries, got %d: %+v", len(bgPerfs), bgPerfs)
	}
	var bgOK, bgErr *diaglog.Entry
	for i := range bgPerfs {
		switch bgPerfs[i].Fields["status"] {
		case "ok":
			bgOK = &bgPerfs[i]
		case "error":
			bgErr = &bgPerfs[i]
		}
	}
	if bgOK == nil || bgErr == nil {
		t.Fatalf("expected both ok and error bg_model_perf entries, got %+v", bgPerfs)
	}
	for k, want := range map[string]string{
		"kind":         string(BgTaskTest),
		"provider":     config.BackgroundModelProviderHarness,
		"harness":      "claude",
		"model":        "claude-haiku-4-5",
		"botId":        "coder",
		"inputTokens":  "320",
		"outputTokens": "45",
	} {
		if got := bgOK.Fields[k]; got != want {
			t.Errorf("bg_model_perf ok[%s] = %q, want %q", k, got, want)
		}
	}
	if bgErr.Level != "warn" || bgErr.Fields["kind"] != string(BgTaskSessionFlush) {
		t.Errorf("unexpected bg_model_perf error entry: %+v", bgErr)
	}
}

func TestBotStatusCacheStats(t *testing.T) {
	th := &perfDiagTestHarness{kind: "claude"}
	h, _, _ := newPerfDiagTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil, nil)

	if got := h.BotStatusCacheStats(); got != (BotStatusCacheStatsSnapshot{}) {
		t.Fatalf("initial stats = %+v, want all zeroes", got)
	}

	if _, err := h.Status("coder"); err != nil {
		t.Fatalf("Status 1: %v", err)
	}
	if got := h.BotStatusCacheStats(); got.Misses != 1 || got.Hits != 0 || got.Invalidations != 0 || got.FullInvalidations != 0 {
		t.Fatalf("after 1st Status(): %+v", got)
	}

	if _, err := h.Status("coder"); err != nil {
		t.Fatalf("Status 2: %v", err)
	}
	if got := h.BotStatusCacheStats(); got.Misses != 1 || got.Hits != 1 {
		t.Fatalf("after 2nd Status(): %+v", got)
	}

	h.InvalidateBotStatusCache("coder")
	if got := h.BotStatusCacheStats(); got.Invalidations != 1 || got.FullInvalidations != 0 {
		t.Fatalf("after single invalidate: %+v", got)
	}

	if _, err := h.Status("coder"); err != nil {
		t.Fatalf("Status 3: %v", err)
	}
	if got := h.BotStatusCacheStats(); got.Misses != 2 || got.Hits != 1 {
		t.Fatalf("after reload Status(): %+v", got)
	}

	h.InvalidateBotStatusCache("")
	if got := h.BotStatusCacheStats(); got.Invalidations != 2 || got.FullInvalidations != 1 {
		t.Fatalf("after full invalidate: %+v", got)
	}
}
