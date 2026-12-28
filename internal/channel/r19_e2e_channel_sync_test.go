package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func percentileDuration(samples []time.Duration, pct float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := append([]time.Duration(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func newR19SyncWorkspaceServer(t *testing.T, workspaceFiles, memoryFiles int) (*HTTPServer, *hub.Hub, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	wsAlpha := filepath.Join(tmp, "workspaces", "alpha")
	sharedMem := filepath.Join(tmp, "workspaces", "_shared", "memory")
	if err := os.MkdirAll(wsAlpha, 0o755); err != nil {
		t.Fatalf("MkdirAll wsAlpha: %v", err)
	}
	if err := os.MkdirAll(sharedMem, 0o755); err != nil {
		t.Fatalf("MkdirAll sharedMem: %v", err)
	}
	for i := 0; i < workspaceFiles; i++ {
		sub := filepath.Join(wsAlpha, fmt.Sprintf("dir_%02d", i%10))
		_ = os.MkdirAll(sub, 0o755)
		content := fmt.Sprintf("# Workspace doc %04d\n\n%s\n", i, strings.Repeat("realistic sync workspace content line\n", 12))
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("doc_%04d.md", i)), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile workspace: %v", err)
		}
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: wsAlpha, Harness: "opencode"}},
	}
	h := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	for i := 0; i < memoryFiles; i++ {
		_, err := h.MemorySave(context.Background(), "", hub.MemorySaveRequest{
			SaveReq: memory.SaveReq{
				Scope: memory.ScopeGlobal,
				Kind:  memory.KindFact,
				Title: fmt.Sprintf("Seed Memory %03d", i),
				Text:  fmt.Sprintf("Seed memory body %03d with searchable terms %s", i, strings.Repeat("pebble sync ", 10)),
			},
		})
		if err != nil {
			t.Fatalf("MemorySave seed %d: %v", i, err)
		}
	}
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "r19-tok"})
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Shutdown(context.Background())
	})
	return srv, h, ts
}

func TestR19E2EPutSyncFileBurstLatencyAndPrewarmCoalescing(t *testing.T) {
	// Not parallel: asserts burst wall-clock latency thresholds that flake under CPU contention.
	srv, _, ts := newR19SyncWorkspaceServer(t, 400, 30)
	cli := ts.Client()

	// Warm initial manifest so baseline state matches a live hub.
	warmReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/sync/manifest?media=1", nil)
	warmReq.Header.Set("Authorization", "Bearer r19-tok")
	warmResp, err := cli.Do(warmReq)
	if err != nil {
		t.Fatalf("warm manifest GET: %v", err)
	}
	_, _ = io.Copy(io.Discard, warmResp.Body)
	_ = warmResp.Body.Close()
	if warmResp.StatusCode != http.StatusOK {
		t.Fatalf("warm manifest status=%d", warmResp.StatusCode)
	}

	st := srv.syncManifestCacheState()
	prewarmBefore := st.prewarmRuns.Load()
	memSyncBefore := st.memSyncRuns.Load()

	const (
		totalPuts = 20
		workers   = 8
	)
	type putJob struct {
		rel     string
		payload []byte
	}
	jobs := make([]putJob, 0, totalPuts)
	for i := 0; i < totalPuts; i++ {
		if i%2 == 0 {
			rel := fmt.Sprintf("workspaces/_shared/memory/r19_burst_%02d.md", i)
			body := fmt.Sprintf("---\nid: r19_burst_%02d\ntitle: Burst Memory %02d\nkind: fact\nscope: global\n---\n\nSynced memory payload %02d\n", i, i, i)
			jobs = append(jobs, putJob{rel: rel, payload: []byte(body)})
		} else {
			rel := fmt.Sprintf("workspaces/alpha/r19_burst_%02d.md", i)
			body := fmt.Sprintf("# Burst Doc %02d\n\n%s\n", i, strings.Repeat("burst file payload ", 30))
			jobs = append(jobs, putJob{rel: rel, payload: []byte(body)})
		}
	}

	latencies := make([]time.Duration, totalPuts)
	var errCount atomic.Int64
	jobCh := make(chan int, totalPuts)
	for i := 0; i < totalPuts; i++ {
		jobCh <- i
	}
	close(jobCh)

	burstStart := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobCh {
				j := jobs[idx]
				sum := sha256.Sum256(j.payload)
				u := fmt.Sprintf("%s/api/sync/file?path=%s&host=peer-r19&sha256=%s&vc=%s",
					ts.URL,
					url.QueryEscape(j.rel),
					hex.EncodeToString(sum[:]),
					url.QueryEscape(`{"peer-r19":1}`),
				)
				t0 := time.Now()
				req, rErr := http.NewRequest(http.MethodPut, u, bytes.NewReader(j.payload))
				if rErr != nil {
					errCount.Add(1)
					continue
				}
				req.Header.Set("Authorization", "Bearer r19-tok")
				resp, dErr := cli.Do(req)
				if dErr != nil {
					errCount.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				latencies[idx] = time.Since(t0)
				if resp.StatusCode != http.StatusOK {
					errCount.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	burstElapsed := time.Since(burstStart)
	if errCount.Load() != 0 {
		t.Fatalf("PUT burst had %d errors", errCount.Load())
	}

	// Wait for debounce window + background memory sync to settle.
	// PatchManifestEntry skips prewarm when the manifest cache is already warm,
	// so wait only on memSyncRuns and assert prewarmDelta <= 1 below.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st.memSyncRuns.Load()-memSyncBefore >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow
	}
	// Give a small extra grace period to confirm no duplicate prewarms fire.
	time.Sleep(150 * time.Millisecond) // archcheck:allow

	prewarmDelta := st.prewarmRuns.Load() - prewarmBefore
	memSyncDelta := st.memSyncRuns.Load() - memSyncBefore
	if prewarmDelta > 1 {
		t.Fatalf("expected 20 PUT burst to coalesce to at most 1 manifest prewarm, got %d", prewarmDelta)
	}
	if memSyncDelta != 1 {
		t.Fatalf("expected 10 memory PUTs in burst to coalesce to 1 async SyncMemoryFromDisk, got %d", memSyncDelta)
	}

	// Measure warm manifest GET after burst settles.
	mStart := time.Now()
	mReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/sync/manifest?media=1", nil)
	mReq.Header.Set("Authorization", "Bearer r19-tok")
	mResp, err := cli.Do(mReq)
	if err != nil {
		t.Fatalf("post-burst manifest GET: %v", err)
	}
	_, _ = io.Copy(io.Discard, mResp.Body)
	_ = mResp.Body.Close()
	manifestElapsed := time.Since(mStart)
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("post-burst manifest status=%d", mResp.StatusCode)
	}

	p50 := percentileDuration(latencies, 0.50)
	p95 := percentileDuration(latencies, 0.95)
	p99 := percentileDuration(latencies, 0.99)
	t.Logf("E2E PUT burst (N=%d, workers=%d): total=%v P50=%v P95=%v P99=%v postBurstManifestGET=%v prewarmRuns=%d memSyncRuns=%d",
		totalPuts, workers, burstElapsed, p50, p95, p99, manifestElapsed, prewarmDelta, memSyncDelta)
}

func TestR19E2EVaultSyncGzipAndEmptyDeltaFastPath(t *testing.T) {
	t.Parallel()
	h1, s1, mux1, _ := newVaultTestServer(t)
	h2, s2, _, _ := newVaultTestServer(t)
	pairVaultTestPeers(t, h1, h2)

	svc1, err := h1.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault h1: %v", err)
	}
	for i := 0; i < 20; i++ {
		pw := fmt.Sprintf("secret-password-%02d-%s", i, strings.Repeat("x", 48))
		_, err := svc1.UpsertItem(vault.UpsertInput{
			Kind:     vault.KindWebsiteLogin,
			Title:    fmt.Sprintf("Service %02d", i),
			URL:      fmt.Sprintf("https://service-%02d.example.com/login", i),
			Username: fmt.Sprintf("user-%02d", i),
			Password: &pw,
		})
		if err != nil {
			t.Fatalf("UpsertItem %d: %v", i, err)
		}
	}

	var (
		postCount    atomic.Int64
		getCount     atomic.Int64
		gzipReqCount atomic.Int64
		reqBytes     atomic.Int64
	)
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sync/vault" {
			if r.Method == http.MethodPost {
				postCount.Add(1)
				if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
					gzipReqCount.Add(1)
				}
				body, _ := io.ReadAll(r.Body)
				reqBytes.Add(int64(len(body)))
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
			} else if r.Method == http.MethodGet {
				getCount.Add(1)
			}
		}
		mux1.ServeHTTP(w, r)
	})
	srv1 := httptest.NewServer(wrapped)
	defer srv1.Close()

	// 1. Initial full sync (peer 2 pulls all 20 items + KEM grant via gzipped POST).
	t0 := time.Now()
	if !s2.syncPeerVault(t.Context(), srv1.Client(), srv1.URL, "admin-tok", "both", "peer-1") {
		t.Fatal("initial syncPeerVault failed")
	}
	initialElapsed := time.Since(t0)
	if gzipReqCount.Load() < 1 {
		t.Fatalf("expected initial POST /api/sync/vault >= 2048B to use Content-Encoding: gzip, got gzipReqCount=%d", gzipReqCount.Load())
	}

	svc2, err := h2.EnsureVault()
	if err != nil {
		t.Fatalf("EnsureVault h2: %v", err)
	}
	items2, err := svc2.ListItems("", "", "")
	if err != nil || len(items2) != 20 {
		t.Fatalf("expected 20 synced vault items on peer 2, got len=%d err=%v", len(items2), err)
	}

	// 2. Push a new item from peer 2 to peer 1 and verify gzipped POST + decryption on peer 1.
	pwNew := "peer2-pushed-secret-value-" + strings.Repeat("z", 64)
	created2, err := svc2.UpsertItem(vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    "Peer2 Pushed Login",
		URL:      "https://peer2.example.com",
		Username: "peer2user",
		Password: &pwNew,
	})
	if err != nil {
		t.Fatalf("UpsertItem on peer 2: %v", err)
	}
	gzipBeforePush := gzipReqCount.Load()
	if !s2.syncPeerVault(t.Context(), srv1.Client(), srv1.URL, "admin-tok", "both", "peer-1") {
		t.Fatal("delta push syncPeerVault failed")
	}
	if gzipReqCount.Load() <= gzipBeforePush {
		t.Fatalf("expected delta push POST /api/sync/vault to be gzip-compressed")
	}
	rev1, err := svc1.RevealItem(created2.ID)
	if err != nil || rev1.Secret.Password != pwNew {
		t.Fatalf("peer 1 failed to decrypt peer 2 pushed item: err=%v got=%q", err, rev1.Secret.Password)
	}

	// 3. Verify handleSyncVaultPost direct gzip + empty-delta fast path (without middleware).
	emptyBundle, err := svc2.BuildSyncBundle("9999-12-31T23:59:59Z", nil, "", nil)
	if err != nil {
		t.Fatalf("BuildSyncBundle empty: %v", err)
	}
	emptyBundle.After = "9999-12-31T23:59:59Z"
	rawEmpty, err := json.Marshal(emptyBundle)
	if err != nil {
		t.Fatalf("Marshal emptyBundle: %v", err)
	}
	directReq, err := newVaultPostRequest(t.Context(), "http://127.0.0.1/api/sync/vault", "admin-tok", rawEmpty)
	if err != nil {
		t.Fatalf("newVaultPostRequest: %v", err)
	}
	directRec := httptest.NewRecorder()
	s1.handleSyncVaultPost(directRec, directReq)
	if directRec.Code != http.StatusOK {
		t.Fatalf("direct gzipped handleSyncVaultPost status=%d body=%s", directRec.Code, directRec.Body.String())
	}

	// 4. Steady-state empty-delta syncs (20 rounds) — should use lightweight cursor GET (0 POST bytes).
	const rounds = 20
	latencies := make([]time.Duration, rounds)
	postBefore := postCount.Load()
	getBefore := getCount.Load()
	gzipBefore := gzipReqCount.Load()
	bytesBefore := reqBytes.Load()
	for i := 0; i < rounds; i++ {
		r0 := time.Now()
		if !s2.syncPeerVault(t.Context(), srv1.Client(), srv1.URL, "admin-tok", "both", "peer-1") {
			t.Fatalf("steady-state syncPeerVault round %d failed", i)
		}
		latencies[i] = time.Since(r0)
	}
	steadyPosts := postCount.Load() - postBefore
	steadyGets := getCount.Load() - getBefore
	steadyBytes := reqBytes.Load() - bytesBefore
	if steadyPosts != 0 || steadyGets != rounds {
		t.Fatalf("expected steady-state empty-delta sync to use %d lightweight GETs and 0 POSTs, got gets=%d posts=%d", rounds, steadyGets, steadyPosts)
	}
	p50 := percentileDuration(latencies, 0.50)
	p95 := percentileDuration(latencies, 0.95)
	p99 := percentileDuration(latencies, 0.99)
	t.Logf("E2E Vault sync: initial=%v steady(N=%d) P50=%v P95=%v P99=%v posts=%d gets=%d gzipReqs=%d totalPostReqBytes=%d",
		initialElapsed, rounds, p50, p95, p99,
		steadyPosts, steadyGets,
		gzipReqCount.Load()-gzipBefore,
		steadyBytes,
	)
}
