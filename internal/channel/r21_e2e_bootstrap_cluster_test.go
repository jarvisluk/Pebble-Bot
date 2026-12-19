package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func r21PercentileDuration(samples []time.Duration, pct int) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(samples))
	copy(cp, samples)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := (len(cp)*pct + 99) / 100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func TestR21E2EClusterStatusColdStartFastFallback(t *testing.T) {
	t.Parallel()

	const (
		callers   = 16
		fullDelay = 120 * time.Millisecond
	)

	// BEFORE: GetOrRefreshSlow blocks all 16 concurrent cold callers synchronously on fullFn.
	var beforeCache cluster.StatusCache
	var beforeFullCalls atomic.Int32
	beforeFull := func(prev any) any {
		n := beforeFullCalls.Add(1)
		time.Sleep(fullDelay) // archcheck:allow — simulate slow peer/mesh probe in BEFORE baseline
		return fmt.Sprintf("full-%d", n)
	}
	beforeStore := func(prev any) any {
		return "store-fast"
	}

	beforeLat := make([]time.Duration, callers)
	var beforeWG sync.WaitGroup
	for i := 0; i < callers; i++ {
		beforeWG.Add(1)
		go func(idx int) {
			defer beforeWG.Done()
			start := time.Now()
			v, _, _, _ := beforeCache.GetOrRefreshSlow(context.Background(), context.Background(), 0, 100, beforeFull, beforeStore)
			beforeLat[idx] = time.Since(start)
			if v == nil {
				t.Errorf("before caller %d got nil", idx)
			}
		}(i)
	}
	beforeWG.Wait()
	bP50 := r21PercentileDuration(beforeLat, 50)
	bP95 := r21PercentileDuration(beforeLat, 95)
	bP99 := r21PercentileDuration(beforeLat, 99)

	// AFTER: GetOrRefreshSlowWithColdFallback returns store-backed snapshot immediately
	// and triggers fullFn asynchronously in the background.
	var afterCache cluster.StatusCache
	var afterFullCalls atomic.Int32
	var afterStoreCalls atomic.Int32
	afterFullDone := make(chan struct{})
	var closeOnce sync.Once
	afterFull := func(prev any) any {
		n := afterFullCalls.Add(1)
		time.Sleep(fullDelay) // archcheck:allow — simulate slow peer/mesh probe in AFTER async refresh
		closeOnce.Do(func() { close(afterFullDone) })
		return fmt.Sprintf("full-%d", n)
	}
	afterStore := func(prev any) any {
		n := afterStoreCalls.Add(1)
		return fmt.Sprintf("store-%d", n)
	}

	afterLat := make([]time.Duration, callers)
	afterVals := make([]any, callers)
	var afterWG sync.WaitGroup
	for i := 0; i < callers; i++ {
		afterWG.Add(1)
		go func(idx int) {
			defer afterWG.Done()
			start := time.Now()
			v, _, _, _ := afterCache.GetOrRefreshSlowWithColdFallback(context.Background(), context.Background(), 0, 100, afterFull, afterStore)
			afterLat[idx] = time.Since(start)
			afterVals[idx] = v
		}(i)
	}
	afterWG.Wait()
	aP50 := r21PercentileDuration(afterLat, 50)
	aP95 := r21PercentileDuration(afterLat, 95)
	aP99 := r21PercentileDuration(afterLat, 99)

	t.Logf("R21 E2E cluster/status cold start (%d callers, fullFn=%v): BEFORE P50=%v P95=%v P99=%v | AFTER P50=%v P95=%v P99=%v | storeCalls=%d fullCalls=%d",
		callers, fullDelay, bP50, bP95, bP99, aP50, aP95, aP99, afterStoreCalls.Load(), afterFullCalls.Load())

	for i, v := range afterVals {
		if v == nil {
			t.Fatalf("after caller %d returned nil", i)
		}
	}
	if afterStoreCalls.Load() != 1 {
		t.Fatalf("expected 1 singleflight storeFn call on cold start, got %d", afterStoreCalls.Load())
	}
	if aP95 >= fullDelay/2 {
		t.Fatalf("expected AFTER cold-start P95 < %v, got %v", fullDelay/2, aP95)
	}

	// Wait for background full refresh to complete and verify cache promotion.
	select {
	case <-afterFullDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for async full refresh")
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		v, updatedAt, _, _ := afterCache.GetOrRefreshSlowWithColdFallback(context.Background(), context.Background(), 0, 100, afterFull, afterStore)
		if s, ok := v.(string); ok && s == "full-1" && !updatedAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cache was not promoted to full-1 after async refresh, got %v", v)
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — poll cache promotion
	}
}

func TestR21E2EBootstrapParallelActiveBotAndPrewarm(t *testing.T) {
	t.Parallel()
	const (
		tok            = "r21-bootstrap-tok"
		botCount       = 8
		subHandlerWait = 40 * time.Millisecond
		iters          = 10
	)

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})

	bots := make([]config.BotConfig, botCount)
	for i := 0; i < botCount; i++ {
		id := fmt.Sprintf("bot-%d", i)
		ws := filepath.Join(tmp, "workspaces", id)
		tbMust(t, os.MkdirAll(ws, 0o755))
		bots[i] = config.BotConfig{ID: id, Name: fmt.Sprintf("Bot %d", i), Workspace: ws, Harness: "mock", Model: "m1"}
	}

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots:        bots,
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	for i := 0; i < 20; i++ {
		_, err := store.AppendMessage(state.ChatMessage{
			BotID: "bot-0",
			Role:  "user",
			From:  "me",
			Text:  fmt.Sprintf("hello message %d", i),
		})
		tbMust(t, err)
	}

	makeSlowOverride := func(payload map[string]any) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(subHandlerWait) // archcheck:allow — simulate 40ms cold bootstrap sub-handler
			writeJSON(w, http.StatusOK, payload)
		}
	}

	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	srv.bootstrapCache.mu.Lock()
	srv.bootstrapCache.testOverrides = map[string]func(http.ResponseWriter, *http.Request){
		"settings":                makeSlowOverride(map[string]any{"ok": true}),
		"tailcat":                 makeSlowOverride(map[string]any{"ok": true}),
		"tailscale":               makeSlowOverride(map[string]any{"enabled": false}),
		"update":                  makeSlowOverride(map[string]any{"state": "idle"}),
		"desktopTargets:sameHost": makeSlowOverride(map[string]any{"targets": []any{}}),
		"desktopTargets:remote":   makeSlowOverride(map[string]any{"targets": []any{}}),
	}
	srv.bootstrapCache.mu.Unlock()

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	cli := ts.Client()

	doBootstrap := func() (time.Duration, int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/bootstrap?activeBot=bot-0&messagesLimit=50", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		start := time.Now()
		resp, reqErr := cli.Do(req)
		elapsed := time.Since(start)
		if reqErr != nil {
			t.Fatalf("bootstrap request failed: %v", reqErr)
		}
		defer resp.Body.Close()
		var raw json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
			t.Fatalf("decode bootstrap body: %v", err)
		}
		return elapsed, resp.StatusCode, raw
	}

	// BEFORE: cold subhandlers (no prewarm) — first request pays cold wait budget.
	coldElapsed, coldStatus, _ := doBootstrap()
	if coldStatus != http.StatusOK {
		t.Fatalf("cold bootstrap status = %d", coldStatus)
	}

	// Simulate fresh cold start for AFTER with PrewarmBootstrapSubCaches().
	srv.invalidateBootstrapSubCache()
	srv.PrewarmBootstrapSubCaches()

	// Wait until all 5 remote subcaches are warmed by PrewarmBootstrapSubCaches.
	deadline := time.Now().Add(2 * time.Second)
	for {
		srv.bootstrapCache.mu.Lock()
		warmed := 0
		for _, k := range []string{"settings", "desktopTargets:remote", "tailcat", "tailscale", "update"} {
			if e := srv.bootstrapCache.entries[k]; e != nil && len(e.val) > 0 {
				warmed++
			}
		}
		srv.bootstrapCache.mu.Unlock()
		if warmed == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for PrewarmBootstrapSubCaches (warmed=%d/5)", warmed)
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — wait for async prewarm
	}

	afterLat := make([]time.Duration, iters)
	for i := 0; i < iters; i++ {
		elapsed, status, body := doBootstrap()
		if status != http.StatusOK {
			t.Fatalf("warm bootstrap iter %d status = %d", i, status)
		}
		afterLat[i] = elapsed
		if i == 0 {
			var parsed struct {
				Bots           []map[string]any    `json:"bots"`
				ActiveBotID    string              `json:"activeBotId"`
				ActiveMessages []state.ChatMessage `json:"activeMessages"`
				Settings       map[string]any      `json:"settings"`
				Tailscale      map[string]any      `json:"tailscale"`
				Update         map[string]any      `json:"update"`
			}
			if err := json.Unmarshal(body, &parsed); err != nil {
				t.Fatalf("unmarshal warm bootstrap: %v", err)
			}
			if len(parsed.Bots) != botCount || parsed.ActiveBotID != "bot-0" || len(parsed.ActiveMessages) != 20 {
				t.Fatalf("unexpected payload: bots=%d activeBotId=%q msgs=%d", len(parsed.Bots), parsed.ActiveBotID, len(parsed.ActiveMessages))
			}
			if parsed.Settings == nil || parsed.Tailscale == nil || parsed.Update == nil {
				t.Fatalf("expected prewarmed subhandlers present in payload")
			}
		}
	}
	aP50 := r21PercentileDuration(afterLat, 50)
	aP95 := r21PercentileDuration(afterLat, 95)
	aP99 := r21PercentileDuration(afterLat, 99)

	t.Logf("R21 E2E /api/bootstrap (%d bots, activeBot=bot-0, 20 msgs, subHandler=%v): BEFORE cold=%v | AFTER prewarmed P50=%v P95=%v P99=%v",
		botCount, subHandlerWait, coldElapsed, aP50, aP95, aP99)

	if aP95 >= coldElapsed {
		t.Fatalf("expected prewarmed bootstrap P95 (%v) faster than cold (%v)", aP95, coldElapsed)
	}
}
