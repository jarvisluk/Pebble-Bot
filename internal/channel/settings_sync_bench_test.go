package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type benchNode struct {
	name            string
	hub             *hub.Hub
	srv             *HTTPServer
	ts              *httptest.Server
	portablePosts   atomic.Int64
	portableBytes   atomic.Int64
	portableNoops   atomic.Int64
	portableApplied atomic.Int64
}

func setupBenchSyncNode(t *testing.T, name string, botCount int, peers []config.SyncPeerConfig, useDefaultDebounce bool) *benchNode {
	t.Helper()
	tmp := t.TempDir()
	bots := make([]config.BotConfig, 0, botCount)
	for i := 0; i < botCount; i++ {
		id := fmt.Sprintf("bot-%d", i+1)
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      fmt.Sprintf("Bot %d", i+1),
			Workspace: "./workspaces/" + id,
			Harness:   "opencode",
		})
	}
	autoSync := true
	rawCfgObj := map[string]any{
		"primaryBotId": "bot-1",
		"bots":         bots,
		"sync": map[string]any{
			"autoSync": autoSync,
			"peers":    peers,
		},
	}
	rawBytes, err := json.MarshalIndent(rawCfgObj, "", "  ")
	if err != nil {
		t.Fatalf("marshal cfg: %v", err)
	}
	cfgPath := filepath.Join(tmp, "bots.json")
	if err := os.WriteFile(cfgPath, rawBytes, 0o600); err != nil {
		t.Fatalf("write bots.json: %v", err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("%s config.Load: %v", name, err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("%s NewStore: %v", name, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	_ = store.GetOrCreateHostID(name)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(echoSyncHarness{kind: "opencode"})
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "bench-tok"})
	if !useDefaultDebounce {
		srv.fastSyncDebounceOverride = 5 * time.Millisecond
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	node := &benchNode{name: name, hub: h, srv: srv}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/sync/portable" {
			node.portablePosts.Add(1)
			if r.ContentLength > 0 {
				node.portableBytes.Add(r.ContentLength)
			}
			rec := &statusBodyRecorder{ResponseWriter: w, status: 200}
			srv.srv.Handler.ServeHTTP(rec, r)
			var resp struct {
				Changed bool `json:"changed"`
			}
			if json.Unmarshal(rec.buf.Bytes(), &resp) == nil {
				if resp.Changed {
					node.portableApplied.Add(1)
				} else {
					node.portableNoops.Add(1)
				}
			}
			return
		}
		srv.srv.Handler.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(wrapped)
	t.Cleanup(ts.Close)
	node.ts = ts
	return node
}

type statusBodyRecorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (r *statusBodyRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusBodyRecorder) Write(p []byte) (int, error) {
	r.buf.Write(p)
	return r.ResponseWriter.Write(p)
}

type latencyStats struct {
	count int
	min   time.Duration
	p50   time.Duration
	p95   time.Duration
	p99   time.Duration
	max   time.Duration
	mean  time.Duration
}

func calcStats(samples []time.Duration) latencyStats {
	if len(samples) == 0 {
		return latencyStats{}
	}
	cp := append([]time.Duration(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	var sum time.Duration
	for _, d := range cp {
		sum += d
	}
	pct := func(p float64) time.Duration {
		idx := int(float64(len(cp)-1) * p)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return cp[idx]
	}
	return latencyStats{
		count: len(cp),
		min:   cp[0],
		p50:   pct(0.50),
		p95:   pct(0.95),
		p99:   pct(0.99),
		max:   cp[len(cp)-1],
		mean:  sum / time.Duration(len(cp)),
	}
}

func (s latencyStats) String() string {
	return fmt.Sprintf("n=%d min=%v p50=%v p95=%v p99=%v max=%v mean=%v",
		s.count, s.min.Round(time.Microsecond), s.p50.Round(time.Microsecond),
		s.p95.Round(time.Microsecond), s.p99.Round(time.Microsecond),
		s.max.Round(time.Microsecond), s.mean.Round(time.Microsecond))
}

func waitSettingsCondition(t *testing.T, evCh <-chan hub.Event, timeout time.Duration, check func() bool) (time.Duration, bool) {
	t.Helper()
	start := time.Now()
	if check() {
		return 0, true
	}
	deadline := time.After(timeout)
	ticker := time.NewTicker(1 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-evCh:
			if check() {
				return time.Since(start), true
			}
		case <-ticker.C:
			if check() {
				return time.Since(start), true
			}
		case <-deadline:
			return time.Since(start), false
		}
	}
}

// Scenario 1: Single-shot E2E latency baseline + fine-grained stage breakdown
func TestBenchMeshSync_Scenario1_SingleShotBaseline(t *testing.T) {
	t.Parallel()
	const botCount = 5
	const iters = 20

	nodeB := setupBenchSyncNode(t, "bench-b", botCount, nil, true)
	nodeA := setupBenchSyncNode(t, "bench-a", botCount, []config.SyncPeerConfig{
		{ID: "bench-b", Label: "Bench B", URL: nodeB.ts.URL, Token: "bench-tok", Priority: 20},
	}, true)

	// Warm up HTTP connection pool once before measurement
	subID, evCh := nodeB.hub.Subscribe()
	defer nodeB.hub.Unsubscribe(subID)
	{
		ar := true
		if err := nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: &ar, MinRotateTokens: 20000}); err != nil {
			t.Fatalf("warmup SetSessionContextConfig: %v", err)
		}
		if _, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			return nodeB.hub.SessionContextConfig().MinRotateTokens == 20000
		}); !ok {
			t.Fatal("warmup did not converge")
		}
		time.Sleep(30 * time.Millisecond)
	}

	var (
		e2eSessionCtx   = make([]time.Duration, 0, iters)
		e2eSendMode     = make([]time.Duration, 0, iters)
		localWriteSC    = make([]time.Duration, 0, iters)
		localWriteSM    = make([]time.Duration, 0, iters)
		httpPutSettings = make([]time.Duration, 0, iters)
	)

	// 1A: 20 serial SetSessionContextConfig (direct Hub API -> fast peer sync -> Peer B)
	for i := 0; i < iters; i++ {
		targetTokens := 30000 + i*100
		ar := i%2 == 0
		t0 := time.Now()
		if err := nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{
			AutoRotate:      &ar,
			MinRotateTokens: targetTokens,
		}); err != nil {
			t.Fatalf("iter %d SetSessionContextConfig: %v", i, err)
		}
		localDur := time.Since(t0)
		localWriteSC = append(localWriteSC, localDur)

		_, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			return nodeB.hub.SessionContextConfig().MinRotateTokens == targetTokens
		})
		if !ok {
			t.Fatalf("iter %d timed out waiting for sessionContext=%d on nodeB", i, targetTokens)
		}
		e2eSessionCtx = append(e2eSessionCtx, time.Since(t0))
		// Ensure worker finishes idle before next serial shot
		time.Sleep(5 * time.Millisecond)
	}

	// 1B: 20 serial SetDefaultRunningSendMode
	for i := 0; i < iters; i++ {
		mode := config.RunningSendModeQueue
		if i%2 == 1 {
			mode = config.RunningSendModeSteer
		}
		t0 := time.Now()
		if err := nodeA.hub.SetDefaultRunningSendMode(mode); err != nil {
			t.Fatalf("iter %d SetDefaultRunningSendMode: %v", i, err)
		}
		localWriteSM = append(localWriteSM, time.Since(t0))
		_, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			return nodeB.hub.DefaultRunningSendMode() == mode
		})
		if !ok {
			t.Fatalf("iter %d timed out waiting for defaultRunningSendMode=%s on nodeB", i, mode)
		}
		e2eSendMode = append(e2eSendMode, time.Since(t0))
		time.Sleep(5 * time.Millisecond)
	}

	// 1C: 20 serial HTTP PUT /api/settings (measures full HTTP handler response including s.handleSettings!)
	httpCli := &http.Client{Timeout: 10 * time.Second}
	for i := 0; i < iters; i++ {
		targetTokens := 50000 + i*100
		body := fmt.Sprintf(`{"sessionContext":{"minRotateTokens":%d}}`, targetTokens)
		req, _ := http.NewRequest(http.MethodPut, nodeA.ts.URL+"/api/settings", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer bench-tok")
		req.Header.Set("Content-Type", "application/json")
		t0 := time.Now()
		resp, err := httpCli.Do(req)
		if err != nil {
			t.Fatalf("PUT /api/settings iter %d: %v", i, err)
		}
		_ = resp.Body.Close()
		httpPutSettings = append(httpPutSettings, time.Since(t0))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /api/settings status=%d", resp.StatusCode)
		}
		_, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			return nodeB.hub.SessionContextConfig().MinRotateTokens == targetTokens
		})
		if !ok {
			t.Fatalf("PUT iter %d timed out on nodeB", i)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 1D: Micro-stage breakdown (20 iterations each)
	var (
		stageExportBundle    = make([]time.Duration, 0, iters)
		stageJSONMarshal     = make([]time.Duration, 0, iters)
		stagePushHTTP        = make([]time.Duration, 0, iters)
		stageApplyChanged    = make([]time.Duration, 0, iters)
		stageApplyNoop       = make([]time.Duration, 0, iters)
		stageRebuildGlue     = make([]time.Duration, 0, iters)
		stageUpdateMetaSQL   = make([]time.Duration, 0, iters)
		stageUpdateRawDisk   = make([]time.Duration, 0, iters)
		payloadBytes         int
	)
	svcA := nodeA.srv.syncService()
	peerCfg := config.SyncPeerConfig{ID: "bench-b", Label: "Bench B", URL: nodeB.ts.URL, Token: "bench-tok"}
	cli, base, tok, cleanup, err := nodeA.srv.dialPeerHTTP(context.Background(), peerCfg, 5*time.Second)
	if err != nil {
		t.Fatalf("dialPeerHTTP: %v", err)
	}
	defer cleanup()

	for i := 0; i < iters; i++ {
		// ExportPortableBundle
		t0 := time.Now()
		bundle := nodeA.hub.ExportPortableBundle("bench-a")
		stageExportBundle = append(stageExportBundle, time.Since(t0))

		// JSON Marshal
		t1 := time.Now()
		raw, _ := json.Marshal(bundle)
		stageJSONMarshal = append(stageJSONMarshal, time.Since(t1))
		payloadBytes = len(raw)

		// PushPortableToPeer (no-op when unchanged)
		t2 := time.Now()
		_, _ = svcA.PushPortableToPeer(context.Background(), cli, base, tok)
		stagePushHTTP = append(stagePushHTTP, time.Since(t2))

		// Receiver ApplyPortableBundleWithOptions (changed == true)
		ar := i%2 == 0
		bundleChanged := bundle
		scCopy := *bundle.SessionContext
		scCopy.AutoRotate = &ar
		scCopy.MinRotateTokens = 70000 + i*100
		scCopy.UpdatedAt = time.Now().UTC().Add(time.Duration(i+1) * time.Second).Format(state.FixedWidthUTCFormat)
		bundleChanged.SessionContext = &scCopy
		t3 := time.Now()
		_, cfgSnap, aerr := nodeB.hub.ApplyPortableBundleWithOptions(bundleChanged, config.PortableApplyOptions{})
		if aerr != nil {
			t.Fatalf("ApplyPortableBundleWithOptions changed: %v", aerr)
		}
		stageApplyChanged = append(stageApplyChanged, time.Since(t3))

		// Receiver ApplyPortableBundleWithOptions (changed == false, exact same bundle re-applied)
		t4 := time.Now()
		resNoop, _, nerr := nodeB.hub.ApplyPortableBundleWithOptions(bundleChanged, config.PortableApplyOptions{})
		if nerr != nil {
			t.Fatalf("ApplyPortableBundleWithOptions noop: %v", nerr)
		}
		if resNoop.Changed {
			t.Fatalf("expected noop changed=false")
		}
		stageApplyNoop = append(stageApplyNoop, time.Since(t4))

		// RebuildWorkspaceGlue
		t5 := time.Now()
		if gerr := syncer.RebuildWorkspaceGlue(cfgSnap); gerr != nil {
			t.Fatalf("RebuildWorkspaceGlue: %v", gerr)
		}
		stageRebuildGlue = append(stageRebuildGlue, time.Since(t5))

		// Raw SQLite UpdatePortableMeta (no-op callback)
		t6 := time.Now()
		_, _ = nodeB.hub.Store().UpdatePortableMeta(func(st *state.PortableMetaState) error { return nil })
		stageUpdateMetaSQL = append(stageUpdateMetaSQL, time.Since(t6))

		// Raw config.UpdateRaw (bots.json read + unmarshal + marshal + fsync + rename)
		t7 := time.Now()
		_ = config.UpdateRaw(nodeA.hub.Config(), func(rawCfg *config.HubConfig) error { return nil })
		stageUpdateRawDisk = append(stageUpdateRawDisk, time.Since(t7))
	}

	t.Logf("=== SCENARIO 1: Single-Shot Baseline (bots=%d, defaultDebounce=15ms) ===", botCount)
	t.Logf("E2E SetSessionContextConfig (A->B):     %s", calcStats(e2eSessionCtx))
	t.Logf("E2E SetDefaultRunningSendMode (A->B):   %s", calcStats(e2eSendMode))
	t.Logf("Local write SetSessionContextConfig:    %s", calcStats(localWriteSC))
	t.Logf("Local write SetDefaultRunningSendMode:  %s", calcStats(localWriteSM))
	t.Logf("HTTP PUT /api/settings response time:   %s", calcStats(httpPutSettings))
	t.Logf("--- Stage Micro-Breakdown ---")
	t.Logf("PortableBundle JSON payload size:       %d bytes", payloadBytes)
	t.Logf("Sender config.UpdateRaw (fsync):        %s", calcStats(stageUpdateRawDisk))
	t.Logf("Sender ExportPortableBundle:            %s", calcStats(stageExportBundle))
	t.Logf("Sender JSON Marshal(bundle):            %s", calcStats(stageJSONMarshal))
	t.Logf("PushPortableToPeer (HTTP noop RTT):     %s", calcStats(stagePushHTTP))
	t.Logf("Receiver ApplyPortable (changed=true):  %s", calcStats(stageApplyChanged))
	t.Logf("Receiver ApplyPortable (changed=false): %s", calcStats(stageApplyNoop))
	t.Logf("Receiver RebuildWorkspaceGlue (5 bots): %s", calcStats(stageRebuildGlue))
	t.Logf("SQLite UpdatePortableMeta (1 tx):       %s", calcStats(stageUpdateMetaSQL))
	t.Logf("NodeB portable POST stats: total=%d applied=%d noops=%d bytes=%d",
		nodeB.portablePosts.Load(), nodeB.portableApplied.Load(), nodeB.portableNoops.Load(), nodeB.portableBytes.Load())
}

// Scenario 2: Single-peer high-frequency burst storm (100 rapid writes)
func TestBenchMeshSync_Scenario2_SinglePeerBurstStorm(t *testing.T) {
	t.Parallel()
	const botCount = 5
	const burstCount = 100

	nodeB := setupBenchSyncNode(t, "burst-b", botCount, nil, true)
	nodeA := setupBenchSyncNode(t, "burst-a", botCount, []config.SyncPeerConfig{
		{ID: "burst-b", Label: "Burst B", URL: nodeB.ts.URL, Token: "bench-tok", Priority: 20},
	}, true)

	subID, evCh := nodeB.hub.Subscribe()
	defer nodeB.hub.Unsubscribe(subID)

	nodeB.portablePosts.Store(0)
	nodeB.portableApplied.Store(0)
	nodeB.portableNoops.Store(0)
	nodeB.portableBytes.Store(0)

	var writeLatencies = make([]time.Duration, 0, burstCount)
	tStart := time.Now()
	for i := 0; i < burstCount; i++ {
		t0 := time.Now()
		ar := i%2 == 0
		if err := nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{
			AutoRotate:      &ar,
			MinRotateTokens: 10000 + i,
		}); err != nil {
			t.Fatalf("burst iter %d SetSessionContextConfig: %v", i, err)
		}
		writeLatencies = append(writeLatencies, time.Since(t0))
	}
	burstIssueDur := time.Since(tStart)

	finalTokens := 10000 + burstCount - 1
	finalAR := (burstCount-1)%2 == 0
	_, ok := waitSettingsCondition(t, evCh, 10*time.Second, func() bool {
		sc := nodeB.hub.SessionContextConfig()
		return sc.MinRotateTokens == finalTokens && sc.IsAutoRotate() == finalAR
	})
	totalConvergeDur := time.Since(tStart)
	if !ok {
		scA := nodeA.hub.SessionContextConfig()
		scB := nodeB.hub.SessionContextConfig()
		t.Fatalf("burst did not converge! A={tokens:%d ar:%v} B={tokens:%d ar:%v}",
			scA.MinRotateTokens, scA.IsAutoRotate(), scB.MinRotateTokens, scB.IsAutoRotate())
	}
	// Let any trailing push settle
	time.Sleep(100 * time.Millisecond)

	t.Logf("=== SCENARIO 2: Single-Peer Burst Storm (count=%d, bots=%d) ===", burstCount, botCount)
	t.Logf("Local 100 writes total:       %v (%.1f ops/sec)", burstIssueDur.Round(time.Millisecond), float64(burstCount)/burstIssueDur.Seconds())
	t.Logf("Local write latency:          %s", calcStats(writeLatencies))
	t.Logf("Total time to B convergence:  %v (tail after last write: %v)", totalConvergeDur.Round(time.Millisecond), (totalConvergeDur - burstIssueDur).Round(time.Millisecond))
	t.Logf("HTTP POSTs received by B:     total=%d applied=%d noops=%d totalBytes=%d",
		nodeB.portablePosts.Load(), nodeB.portableApplied.Load(), nodeB.portableNoops.Load(), nodeB.portableBytes.Load())
}

// Scenario 3: Dual-peer concurrent conflict storm (run with -race!)
func TestBenchMeshSync_Scenario3_DualPeerConflictStorm(t *testing.T) {
	t.Parallel()
	const botCount = 5
	const opsPerPeer = 30

	nodeA := setupBenchSyncNode(t, "peer-a", botCount, nil, true)
	nodeB := setupBenchSyncNode(t, "peer-b", botCount, nil, true)

	// Wire bidirectional peers
	if err := nodeA.hub.UpsertClusterPeer(config.SyncPeerConfig{
		ID: "peer-b", Label: "Peer B", URL: nodeB.ts.URL, Token: "bench-tok", Priority: 20,
	}); err != nil {
		t.Fatalf("wire A->B: %v", err)
	}
	if err := nodeB.hub.UpsertClusterPeer(config.SyncPeerConfig{
		ID: "peer-a", Label: "Peer A", URL: nodeA.ts.URL, Token: "bench-tok", Priority: 20,
	}); err != nil {
		t.Fatalf("wire B->A: %v", err)
	}

	nodeA.portablePosts.Store(0)
	nodeB.portablePosts.Store(0)
	nodeA.portableNoops.Store(0)
	nodeB.portableNoops.Store(0)

	var (
		wg         sync.WaitGroup
		errCountA  atomic.Int64
		errCountB  atomic.Int64
		sqliteBusy atomic.Int64
	)

	tStart := time.Now()
	wg.Add(2)
	// Peer A: modifies shared sessionContext + defaultRunningSendMode + pinnedBots
	go func() {
		defer wg.Done()
		for i := 0; i < opsPerPeer; i++ {
			ar := i%2 == 0
			if err := nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{
				AutoRotate:      &ar,
				MinRotateTokens: 20000 + i,
			}); err != nil {
				errCountA.Add(1)
			}
			mode := config.RunningSendModeQueue
			if i%2 == 1 {
				mode = config.RunningSendModeSteer
			}
			if err := nodeA.hub.SetDefaultRunningSendMode(mode); err != nil {
				errCountA.Add(1)
			}
			if _, _, err := nodeA.hub.SetPinnedBots([]string{"bot-2", "bot-1"}); err != nil {
				errCountA.Add(1)
			}
		}
	}()
	// Peer B: concurrently modifies shared sessionContext + defaultRunningSendMode + defaultPermissionMode
	go func() {
		defer wg.Done()
		for i := 0; i < opsPerPeer; i++ {
			ar := i%2 == 1
			if err := nodeB.hub.SetSessionContextConfig(&config.SessionContextConfig{
				AutoRotate:      &ar,
				MinRotateTokens: 40000 + i,
			}); err != nil {
				errCountB.Add(1)
			}
			mode := config.RunningSendModeSteer
			if i%2 == 1 {
				mode = config.RunningSendModeQueue
			}
			if err := nodeB.hub.SetDefaultRunningSendMode(mode); err != nil {
				errCountB.Add(1)
			}
			perm := config.PermissionModeAsk
			if i%2 == 1 {
				perm = config.PermissionModeAuto
			}
			if err := nodeB.hub.SetDefaultPermissionMode(perm); err != nil {
				errCountB.Add(1)
			}
		}
	}()
	wg.Wait()
	stormDur := time.Since(tStart)

	// Wait for convergence between A and B
	convStart := time.Now()
	converged := false
	deadline := time.After(5 * time.Second)
	for !converged {
		scA, scB := nodeA.hub.SessionContextConfig(), nodeB.hub.SessionContextConfig()
		pinA, _ := nodeA.hub.PinnedBotsSnapshot()
		pinB, _ := nodeB.hub.PinnedBotsSnapshot()
		if scA.MinRotateTokens == scB.MinRotateTokens &&
			scA.IsAutoRotate() == scB.IsAutoRotate() &&
			nodeA.hub.DefaultRunningSendMode() == nodeB.hub.DefaultRunningSendMode() &&
			nodeA.hub.DefaultPermissionMode() == nodeB.hub.DefaultPermissionMode() &&
			slices.Equal(pinA, pinB) {
			converged = true
			break
		}
		select {
		case <-deadline:
			t.Errorf("DUAL PEER DIVERGENCE! A={tokens:%d ar:%v send:%s perm:%s pin:%v} B={tokens:%d ar:%v send:%s perm:%s pin:%v}",
				scA.MinRotateTokens, scA.IsAutoRotate(), nodeA.hub.DefaultRunningSendMode(), nodeA.hub.DefaultPermissionMode(), pinA,
				scB.MinRotateTokens, scB.IsAutoRotate(), nodeB.hub.DefaultRunningSendMode(), nodeB.hub.DefaultPermissionMode(), pinB)
			converged = true // exit loop after recording error
		case <-time.After(5 * time.Millisecond):
		}
	}
	convDur := time.Since(convStart)

	// Part 3B: Direct SQLite UpdatePortableMeta concurrency probe (check SQLITE_BUSY under concurrent Export/Apply)
	var metaWG sync.WaitGroup
	for g := 0; g < 8; g++ {
		metaWG.Add(1)
		go func() {
			defer metaWG.Done()
			for j := 0; j < 20; j++ {
				if _, err := nodeA.hub.Store().UpdatePortableMeta(func(st *state.PortableMetaState) error {
					return nil
				}); err != nil {
					sqliteBusy.Add(1)
				}
			}
		}()
	}
	metaWG.Wait()

	// Part 3C: Exact same-nanosecond LWW tie-break test
	sameTS := time.Now().UTC().Add(10 * time.Second).Format(state.FixedWidthUTCFormat)
	cfg1 := &config.HubConfig{
		DefaultRunningSendMode:          config.RunningSendModeQueue,
		DefaultRunningSendModeUpdatedAt: sameTS,
	}
	cfg2 := &config.HubConfig{
		DefaultRunningSendMode:          config.RunningSendModeSteer,
		DefaultRunningSendModeUpdatedAt: sameTS,
	}
	res1, _ := config.ApplyPortableWithOptions(cfg1, config.PortableBundle{
		SourceHost:                      "peer-b",
		DefaultRunningSendMode:          config.RunningSendModeSteer,
		DefaultRunningSendModeUpdatedAt: sameTS,
	}, config.PortableApplyOptions{})
	res2, _ := config.ApplyPortableWithOptions(cfg2, config.PortableBundle{
		SourceHost:                      "peer-a",
		DefaultRunningSendMode:          config.RunningSendModeQueue,
		DefaultRunningSendModeUpdatedAt: sameTS,
	}, config.PortableApplyOptions{})
	sameNanoSplitBrain := cfg1.DefaultRunningSendMode != cfg2.DefaultRunningSendMode

	t.Logf("=== SCENARIO 3: Dual-Peer Conflict Storm (opsPerPeer=%d x 3 fields) ===", opsPerPeer)
	t.Logf("Storm duration:           %v | Convergence tail: %v", stormDur.Round(time.Millisecond), convDur.Round(time.Millisecond))
	t.Logf("Write errors:             A=%d B=%d", errCountA.Load(), errCountB.Load())
	t.Logf("Cross-peer POSTs:         A_recv=%d (noops=%d) | B_recv=%d (noops=%d)",
		nodeA.portablePosts.Load(), nodeA.portableNoops.Load(), nodeB.portablePosts.Load(), nodeB.portableNoops.Load())
	t.Logf("SQLite UpdatePortableMeta concurrent errors (8 goroutines x 20): %d", sqliteBusy.Load())
	t.Logf("Same-nanosecond LWW tie split-brain detected: %v (cfg1=%s changed=%v, cfg2=%s changed=%v)",
		sameNanoSplitBrain, cfg1.DefaultRunningSendMode, res1.Changed, cfg2.DefaultRunningSendMode, res2.Changed)
}

// Scenario 4: 3-Node Fanout (A -> B, C)
func TestBenchMeshSync_Scenario4_ThreeNodeFanout(t *testing.T) {
	t.Parallel()
	const botCount = 5
	const iters = 20

	nodeB := setupBenchSyncNode(t, "fanout-b", botCount, nil, true)
	nodeC := setupBenchSyncNode(t, "fanout-c", botCount, nil, true)
	nodeA := setupBenchSyncNode(t, "fanout-a", botCount, []config.SyncPeerConfig{
		{ID: "fanout-b", Label: "Fanout B", URL: nodeB.ts.URL, Token: "bench-tok", Priority: 20},
		{ID: "fanout-c", Label: "Fanout C", URL: nodeC.ts.URL, Token: "bench-tok", Priority: 20},
	}, true)

	subB, evChB := nodeB.hub.Subscribe()
	defer nodeB.hub.Unsubscribe(subB)
	subC, evChC := nodeC.hub.Subscribe()
	defer nodeC.hub.Unsubscribe(subC)

	// Warmup
	{
		ar := true
		_ = nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{AutoRotate: &ar, MinRotateTokens: 15000})
		waitSettingsCondition(t, evChB, 3*time.Second, func() bool { return nodeB.hub.SessionContextConfig().MinRotateTokens == 15000 })
		waitSettingsCondition(t, evChC, 3*time.Second, func() bool { return nodeC.hub.SessionContextConfig().MinRotateTokens == 15000 })
		time.Sleep(30 * time.Millisecond)
	}

	var (
		latB     = make([]time.Duration, 0, iters)
		latC     = make([]time.Duration, 0, iters)
		latFirst = make([]time.Duration, 0, iters)
		latAll   = make([]time.Duration, 0, iters)
	)

	for i := 0; i < iters; i++ {
		target := 60000 + i*100
		ar := i%2 == 0
		t0 := time.Now()
		if err := nodeA.hub.SetSessionContextConfig(&config.SessionContextConfig{
			AutoRotate:      &ar,
			MinRotateTokens: target,
		}); err != nil {
			t.Fatalf("fanout iter %d: %v", i, err)
		}
		var dB, dC time.Duration
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, ok := waitSettingsCondition(t, evChB, 3*time.Second, func() bool {
				return nodeB.hub.SessionContextConfig().MinRotateTokens == target
			}); !ok {
				t.Errorf("iter %d nodeB timeout", i)
			}
			dB = time.Since(t0)
		}()
		go func() {
			defer wg.Done()
			if _, ok := waitSettingsCondition(t, evChC, 3*time.Second, func() bool {
				return nodeC.hub.SessionContextConfig().MinRotateTokens == target
			}); !ok {
				t.Errorf("iter %d nodeC timeout", i)
			}
			dC = time.Since(t0)
		}()
		wg.Wait()
		latB = append(latB, dB)
		latC = append(latC, dC)
		if dB < dC {
			latFirst = append(latFirst, dB)
			latAll = append(latAll, dC)
		} else {
			latFirst = append(latFirst, dC)
			latAll = append(latAll, dB)
		}
		time.Sleep(5 * time.Millisecond)
	}

	t.Logf("=== SCENARIO 4: 3-Node Fanout A -> (B, C) (iters=%d, bots=%d) ===", iters, botCount)
	t.Logf("Node B E2E:          %s", calcStats(latB))
	t.Logf("Node C E2E:          %s", calcStats(latC))
	t.Logf("First peer reached:  %s", calcStats(latFirst))
	t.Logf("All peers reached:   %s", calcStats(latAll))
	t.Logf("POST counts:         B=%d (noops=%d) | C=%d (noops=%d)",
		nodeB.portablePosts.Load(), nodeB.portableNoops.Load(), nodeC.portablePosts.Load(), nodeC.portableNoops.Load())
}

// Scenario 5: Hot-path benchmark for Bot Model/Thinking/DesktopTarget + Global Defaults + Desktop Worker
func TestBenchMeshSync_Scenario5_ModelAndSettingsHotPath(t *testing.T) {
	t.Parallel()
	const botCount = 20
	const iters = 20

	nodeB := setupBenchSyncNode(t, "bench-b", botCount, nil, true)
	nodeA := setupBenchSyncNode(t, "bench-a", botCount, []config.SyncPeerConfig{
		{ID: "bench-b", Label: "Bench B", URL: nodeB.ts.URL, Token: "bench-tok", Priority: 20},
	}, true)

	subID, evCh := nodeB.hub.Subscribe()
	defer nodeB.hub.Unsubscribe(subID)

	// Warmup connection & caches
	{
		m := "openai/gpt-5.4"
		if _, err := nodeA.hub.UpdateBot("bot-1", hub.BotUpdate{
			Model:        &m,
			ModelOptions: map[string]string{"reasoningEffort": "medium"},
		}); err != nil {
			t.Fatalf("warmup UpdateBot: %v", err)
		}
		if _, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			sts, err := nodeB.hub.Status("bot-1")
			return err == nil && len(sts) == 1 && sts[0].Model == m && sts[0].ModelOptions["reasoningEffort"] == "medium"
		}); !ok {
			t.Fatal("warmup UpdateBot did not converge")
		}
		time.Sleep(20 * time.Millisecond) // archcheck:allow — benchmark cooldown after warmup
	}

	var (
		localBotUpdate      = make([]time.Duration, 0, iters)
		e2eBotUpdate        = make([]time.Duration, 0, iters)
		localDefHarness     = make([]time.Duration, 0, iters)
		localDefModels      = make([]time.Duration, 0, iters)
		localDeskWorker     = make([]time.Duration, 0, iters)
		e2eDefModels        = make([]time.Duration, 0, iters)
		e2eDeskWorker       = make([]time.Duration, 0, iters)
	)

	bytesBeforeBot := nodeB.portableBytes.Load()
	postsBeforeBot := nodeB.portablePosts.Load()
	efforts := []string{"low", "medium", "high", "max"}
	for i := 0; i < iters; i++ {
		effort := efforts[i%len(efforts)]
		model := fmt.Sprintf("openai/gpt-5.%d", i%5)
		dt := fmt.Sprintf("host:bench-a:virtual:slot-%d", i%3)
		t0 := time.Now()
		if _, err := nodeA.hub.UpdateBot("bot-1", hub.BotUpdate{
			Model:         &model,
			ModelOptions:  map[string]string{"reasoningEffort": effort},
			DesktopTarget: &dt,
		}); err != nil {
			t.Fatalf("iter %d UpdateBot: %v", i, err)
		}
		localBotUpdate = append(localBotUpdate, time.Since(t0))
		if _, ok := waitSettingsCondition(t, evCh, 3*time.Second, func() bool {
			sts, err := nodeB.hub.Status("bot-1")
			return err == nil && len(sts) == 1 && sts[0].Model == model && sts[0].ModelOptions["reasoningEffort"] == effort && sts[0].DesktopTarget == dt
		}); !ok {
			t.Fatalf("iter %d UpdateBot E2E timeout", i)
		}
		e2eBotUpdate = append(e2eBotUpdate, time.Since(t0))
		time.Sleep(5 * time.Millisecond) // archcheck:allow — benchmark inter-iteration cooldown past 2ms trailing window
	}
	botSyncBytes := nodeB.portableBytes.Load() - bytesBeforeBot
	botSyncPosts := nodeB.portablePosts.Load() - postsBeforeBot

	for i := 0; i < iters; i++ {
		hKind := "opencode"
		if i%2 == 1 {
			hKind = ""
		}
		t0 := time.Now()
		if err := nodeA.hub.SetDefaultHarness(hKind); err != nil {
			t.Fatalf("iter %d SetDefaultHarness: %v", i, err)
		}
		localDefHarness = append(localDefHarness, time.Since(t0))
		time.Sleep(5 * time.Millisecond) // archcheck:allow — benchmark inter-iteration cooldown past 2ms trailing window
	}

	for i := 0; i < iters; i++ {
		dm := fmt.Sprintf("openai/default-%d", i)
		t0 := time.Now()
		if err := nodeA.hub.SetDefaultModels(dm, map[string]string{"opencode": dm}); err != nil {
			t.Fatalf("iter %d SetDefaultModels: %v", i, err)
		}
		localDefModels = append(localDefModels, time.Since(t0))
		if _, ok := waitSettingsCondition(t, evCh, 500*time.Millisecond, func() bool {
			got, _ := nodeB.hub.DefaultModelsSnapshot()
			return got == dm
		}); ok {
			e2eDefModels = append(e2eDefModels, time.Since(t0))
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — benchmark inter-iteration cooldown past 2ms trailing window
	}

	for i := 0; i < iters; i++ {
		dm := fmt.Sprintf("openai/desk-%d", i)
		t0 := time.Now()
		if err := nodeA.hub.SetDesktopWorker("opencode", dm); err != nil {
			t.Fatalf("iter %d SetDesktopWorker: %v", i, err)
		}
		localDeskWorker = append(localDeskWorker, time.Since(t0))
		if _, ok := waitSettingsCondition(t, evCh, 500*time.Millisecond, func() bool {
			_, gotM := nodeB.hub.DesktopWorkerSnapshot()
			return gotM == dm
		}); ok {
			e2eDeskWorker = append(e2eDeskWorker, time.Since(t0))
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow — benchmark inter-iteration cooldown past 2ms trailing window
	}

	t.Logf("=== SCENARIO 5: Model/Thinking/DesktopTarget & Global Defaults (bots=%d, iters=%d) ===", botCount, iters)
	t.Logf("Local write UpdateBot (model+opt+dt):   %s", calcStats(localBotUpdate))
	t.Logf("E2E sync UpdateBot (A->B):              %s (posts=%d bytes=%d avgBytes=%d)",
		calcStats(e2eBotUpdate), botSyncPosts, botSyncBytes, botSyncBytes/max(botSyncPosts, 1))
	t.Logf("Local write SetDefaultHarness:          %s", calcStats(localDefHarness))
	t.Logf("Local write SetDefaultModels:           %s", calcStats(localDefModels))
	t.Logf("E2E sync SetDefaultModels (A->B):       %s", calcStats(e2eDefModels))
	t.Logf("Local write SetDesktopWorker:           %s", calcStats(localDeskWorker))
	t.Logf("E2E sync SetDesktopWorker (A->B):       %s", calcStats(e2eDeskWorker))
}
