package project

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func seedLargeBareMirrorForR19(t *testing.T, mgr *MirrorManager, projectID string, numBranches, numTags int) (mirrorPath, headSHA string) {
	t.Helper()
	ctx := context.Background()
	mirrorPath, err := mgr.EnsureMirror(ctx, projectID)
	tbMust(t, err)

	// Create a real commit in a temp working repo and push it into the bare mirror.
	workRepo := initTestRepo(t, map[string]string{"README.md": "# R19 SmartHTTP Cache Scale Test\n"})
	headSHA = strings.TrimSpace(testRunGit(t, workRepo, "rev-parse", "HEAD"))
	testRunGit(t, workRepo, "push", mirrorPath, "HEAD:refs/heads/main")

	// Bulk-create refs via `git update-ref --stdin` to match production copy-strategy.git (~100-200KB info/refs).
	var stdinBuf bytes.Buffer
	for i := 0; i < numBranches; i++ {
		fmt.Fprintf(&stdinBuf, "create refs/nodes/node-%02d/heads/feature/r19-strategy-branch-%04d %s\n", i%12, i, headSHA)
	}
	for i := 0; i < numTags; i++ {
		fmt.Fprintf(&stdinBuf, "create refs/tags/release-2026-12-%04d %s\n", i, headSHA)
	}
	cmd := exec.Command("git", "-C", mirrorPath, "update-ref", "--stdin")
	cmd.Stdin = &stdinBuf
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bulk update-ref failed: %v\n%s", err, string(out))
	}

	// Pack refs like a real production bare mirror, then add a handful of loose refs
	// to mirror realistic mixed packed+loose state.
	testRunGit(t, mirrorPath, "pack-refs", "--all")
	var looseBuf bytes.Buffer
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&looseBuf, "create refs/nodes/node-live/heads/active-wip-%02d %s\n", i, headSHA)
	}
	cmd2 := exec.Command("git", "-C", mirrorPath, "update-ref", "--stdin")
	cmd2.Stdin = &looseBuf
	if out, err := cmd2.CombinedOutput(); err != nil {
		t.Fatalf("loose update-ref failed: %v\n%s", err, string(out))
	}
	return mirrorPath, headSHA
}

type latencyStats struct {
	p50 time.Duration
	p95 time.Duration
	p99 time.Duration
	max time.Duration
}

func computeLatencyStats(samples []time.Duration) latencyStats {
	cp := append([]time.Duration(nil), samples...)
	slices.Sort(cp)
	pct := func(p float64) time.Duration {
		if len(cp) == 0 {
			return 0
		}
		idx := int(float64(len(cp)-1) * p)
		return cp[idx]
	}
	return latencyStats{
		p50: pct(0.50),
		p95: pct(0.95),
		p99: pct(0.99),
		max: cp[len(cp)-1],
	}
}

func doInfoRefsHTTP(t *testing.T, client *http.Client, url, acceptEncoding, gitProtocol, ifNoneMatch string) (status int, rawWire []byte, etag, contentEncoding string, elapsed time.Duration) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	tbMust(t, err)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	if gitProtocol != "" {
		req.Header.Set("Git-Protocol", gitProtocol)
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	start := time.Now()
	resp, err := client.Do(req)
	tbMust(t, err)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	elapsed = time.Since(start)
	tbMust(t, err)
	return resp.StatusCode, body, resp.Header.Get("ETag"), resp.Header.Get("Content-Encoding"), elapsed
}

func gunzipBytes(t *testing.T, gz []byte) []byte {
	t.Helper()
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	tbMust(t, err)
	defer gr.Close()
	out, err := io.ReadAll(gr)
	tbMust(t, err)
	return out
}

func TestR19SmartHTTPInfoRefsCacheCorrectnessAndInvalidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, headSHA := seedLargeBareMirrorForR19(t, mgr, "copy-strategy", 900, 400)

	cachedHandler := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	baselineHandler := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	baselineHandler.infoRefsCache = nil

	cachedSrv := httptest.NewServer(cachedHandler)
	t.Cleanup(cachedSrv.Close)
	baselineSrv := httptest.NewServer(baselineHandler)
	t.Cleanup(baselineSrv.Close)

	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	cachedURL := cachedSrv.URL + "/api/git/copy-strategy.git/info/refs?service=git-upload-pack"
	baselineURL := baselineSrv.URL + "/api/git/copy-strategy.git/info/refs?service=git-upload-pack"

	// 1. Byte-for-byte parity (raw and gzip) + ETag / 304 Not Modified.
	stBase, baseBody, _, _, _ := doInfoRefsHTTP(t, client, baselineURL, "identity", "", "")
	tbFailIf(t, stBase != http.StatusOK, "baseline status=%d", stBase)
	tbFailIf(t, len(baseBody) < 100*1024, "expected >100KB advertisement, got %d bytes", len(baseBody))

	stRaw, rawBody, etag1, encRaw, _ := doInfoRefsHTTP(t, client, cachedURL, "identity", "", "")
	tbFailIf(t, stRaw != http.StatusOK, "cached raw status=%d", stRaw)
	tbFailIf(t, encRaw != "", "expected empty Content-Encoding for identity, got %q", encRaw)
	tbFailIf(t, etag1 == "", "expected non-empty ETag")
	tbFailIf(t, !bytes.Equal(rawBody, baseBody), "cached raw body diverged from baseline")

	stGz, gzBody, etagGz, encGz, _ := doInfoRefsHTTP(t, client, cachedURL, "gzip", "", "")
	tbFailIf(t, stGz != http.StatusOK, "cached gzip status=%d", stGz)
	tbFailIf(t, encGz != "gzip", "expected Content-Encoding=gzip, got %q", encGz)
	tbFailIf(t, etagGz != etag1, "expected matching ETag for gzip, got %q vs %q", etagGz, etag1)
	tbFailIf(t, len(gzBody) >= len(rawBody), "expected gzip payload (%d) < raw (%d)", len(gzBody), len(rawBody))
	tbFailIf(t, !bytes.Equal(gunzipBytes(t, gzBody), baseBody), "decompressed gzip body diverged from baseline")

	// 304 Not Modified on matching ETag (both strong and weak).
	st304, body304, _, _, _ := doInfoRefsHTTP(t, client, cachedURL, "gzip", "", etag1)
	tbFailIf(t, st304 != http.StatusNotModified, "expected 304 Not Modified, got %d", st304)
	tbFailIf(t, len(body304) != 0, "expected empty body for 304, got %d bytes", len(body304))

	st304Weak, _, _, _, _ := doInfoRefsHTTP(t, client, cachedURL, "gzip", "", "W/"+etag1)
	tbFailIf(t, st304Weak != http.StatusNotModified, "expected 304 for weak ETag, got %d", st304Weak)

	// 2. Protocol v2 isolation: separate cache key from v1.
	stV2, v2Body, _, _, _ := doInfoRefsHTTP(t, client, cachedURL, "identity", "version=2", "")
	tbFailIf(t, stV2 != http.StatusOK, "v2 status=%d", stV2)
	tbFailIf(t, !bytes.Contains(v2Body, []byte("version 2")), "expected version 2 advertisement")
	tbFailIf(t, bytes.Equal(v2Body, rawBody), "v2 and v1 advertisements should differ")

	// 3. git-receive-pack MUST NEVER be cached.
	recvURL := cachedSrv.URL + "/api/git/copy-strategy.git/info/refs?service=git-receive-pack"
	stRecv, recvBody, _, _, _ := doInfoRefsHTTP(t, client, recvURL, "identity", "", "")
	tbFailIf(t, stRecv != http.StatusOK, "receive-pack info/refs status=%d", stRecv)
	tbFailIf(t, !bytes.Contains(recvBody, []byte("# service=git-receive-pack")), "missing receive-pack header")
	cachedHandler.infoRefsCache.mu.Lock()
	for k := range cachedHandler.infoRefsCache.entries {
		if k.service == "git-receive-pack" {
			cachedHandler.infoRefsCache.mu.Unlock()
			t.Fatal("git-receive-pack must never be stored in infoRefsCache")
		}
	}
	cachedHandler.infoRefsCache.mu.Unlock()

	// 4. Direct external `git update-ref` invalidation (zero subprocess on hit, immediate detect on mutation).
	newRef := "refs/heads/r19-direct-external-branch"
	testRunGit(t, mirrorPath, "update-ref", newRef, headSHA)
	stAfterExt, bodyAfterExt, etagAfterExt, _, _ := doInfoRefsHTTP(t, client, cachedURL, "identity", "", "")
	tbFailIf(t, stAfterExt != http.StatusOK, "status after external update-ref=%d", stAfterExt)
	tbFailIf(t, !bytes.Contains(bodyAfterExt, []byte(newRef)), "cache served stale refs after external git update-ref")
	tbFailIf(t, etagAfterExt == etag1, "ETag did not change after external git update-ref")

	// 5. Real `git push` via `git-receive-pack` invalidation.
	workRepo := initTestRepo(t, map[string]string{"push.txt": "r19-push\n"})
	writeAndCommit(t, workRepo, "push2.txt", "second\n", "second commit")
	pushRes, err := PushNodeRefs(ctx, PushOptions{
		Dir:       workRepo,
		NodeID:    "node-push-r19",
		RemoteURL: cachedSrv.URL + "/api/git/copy-strategy.git",
	})
	tbMustf(t, err, "PushNodeRefs failed: %v")
	tbFailIf(t, !pushRes.Pushed, "expected Pushed=true")

	stAfterPush, bodyAfterPush, etagAfterPush, _, _ := doInfoRefsHTTP(t, client, cachedURL, "identity", "", "")
	tbFailIf(t, stAfterPush != http.StatusOK, "status after push=%d", stAfterPush)
	tbFailIf(t, !bytes.Contains(bodyAfterPush, []byte("refs/nodes/node-push-r19/heads/main")), "cache served stale refs after git-receive-pack push")
	tbFailIf(t, etagAfterPush == etagAfterExt, "ETag did not change after git-receive-pack push")

	// 6. Real `git ls-remote` client compatibility against cached endpoint.
	lsOut := testRunGit(t, "", "ls-remote", cachedSrv.URL+"/api/git/copy-strategy.git", "refs/nodes/node-push-r19/heads/main")
	tbFailIf(t, !strings.Contains(lsOut, "refs/nodes/node-push-r19/heads/main"), "git ls-remote failed against cached SmartHTTP: %q", lsOut)
}

func TestR19InfoRefsCacheSingleflightAndMaxBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	mirrorPath, err := mgr.EnsureMirror(ctx, "sf-repo")
	tbMust(t, err)

	cache := newInfoRefsCache(4)
	var loadCalls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	const concurrency = 16
	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ent, e := cache.GetOrLoad(ctx, mirrorPath, "git-upload-pack", "", nil, func(context.Context) ([]byte, error) {
				if loadCalls.Add(1) == 1 {
					started <- struct{}{}
				}
				<-release
				return []byte("001e# service=git-upload-pack\n0000"), nil
			})
			if e != nil {
				errs <- e
				return
			}
			if ent == nil || len(ent.raw) == 0 {
				errs <- fmt.Errorf("empty entry")
			}
		}()
	}
	<-started
	time.Sleep(25 * time.Millisecond) // archcheck:allow
	close(release)
	wg.Wait()
	close(errs)
	for e := range errs {
		tbMust(t, e)
	}
	tbFailIf(t, loadCalls.Load() != 1, "expected singleflight to coalesce 16 concurrent cold requests into 1 load, got %d", loadCalls.Load())

	// Verify bounded cache eviction (maxEntries = 4).
	for i := 0; i < 10; i++ {
		proto := fmt.Sprintf("version=%d", i%3)
		_, err := mgr.EnsureMirror(ctx, fmt.Sprintf("bound-%d", i))
		tbMust(t, err)
		mp, err := mgr.MirrorPath(fmt.Sprintf("bound-%d", i))
		tbMust(t, err)
		_, err = cache.GetOrLoad(ctx, mp, "git-upload-pack", proto, nil, func(context.Context) ([]byte, error) {
			return []byte(fmt.Sprintf("payload-%d", i)), nil
		})
		tbMust(t, err)
	}
	cache.mu.Lock()
	size := len(cache.entries)
	cache.mu.Unlock()
	tbFailIf(t, size > 4, "cache exceeded maxEntries=4: got %d", size)
}

func TestR19E2ESmartHTTPInfoRefsBenchmark(t *testing.T) {
	t.Parallel()
	mgr := NewMirrorManagerFromStateDir(t.TempDir())
	// 1,200 branches + 500 tags + 20 loose refs = 1,721 refs (~175KB raw advertisement, matching copy-strategy.git).
	seedLargeBareMirrorForR19(t, mgr, "copy-strategy", 1200, 500)

	baselineHandler := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})
	baselineHandler.infoRefsCache = nil
	cachedHandler := NewSmartHTTPHandler(SmartHTTPOptions{Mirrors: mgr, PathPrefix: "/api/git/"})

	baselineSrv := httptest.NewServer(baselineHandler)
	t.Cleanup(baselineSrv.Close)
	cachedSrv := httptest.NewServer(cachedHandler)
	t.Cleanup(cachedSrv.Close)

	client := &http.Client{
		Transport: &http.Transport{
			DisableCompression:  true,
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
		},
	}

	baselineURL := baselineSrv.URL + "/api/git/copy-strategy.git/info/refs?service=git-upload-pack"
	cachedURL := cachedSrv.URL + "/api/git/copy-strategy.git/info/refs?service=git-upload-pack"

	// Warm the cache once (raw + gzip).
	_, rawBody, etag, _, _ := doInfoRefsHTTP(t, client, cachedURL, "identity", "", "")
	_, gzBody, _, _, _ := doInfoRefsHTTP(t, client, cachedURL, "gzip", "", "")

	const seqN = 30
	runSeq := func(url, acceptEnc, ifNoneMatch string) latencyStats {
		samples := make([]time.Duration, 0, seqN)
		for i := 0; i < seqN; i++ {
			st, _, _, _, d := doInfoRefsHTTP(t, client, url, acceptEnc, "", ifNoneMatch)
			if ifNoneMatch != "" {
				tbFailIf(t, st != http.StatusNotModified, "expected 304, got %d", st)
			} else {
				tbFailIf(t, st != http.StatusOK, "expected 200, got %d", st)
			}
			samples = append(samples, d)
		}
		return computeLatencyStats(samples)
	}

	const concWorkers = 16
	const concPerWorker = 5
	runConc := func(url, acceptEnc string) (latencyStats, time.Duration) {
		samples := make([]time.Duration, concWorkers*concPerWorker)
		var wg sync.WaitGroup
		start := time.Now()
		for w := 0; w < concWorkers; w++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for j := 0; j < concPerWorker; j++ {
					st, _, _, _, d := doInfoRefsHTTP(t, client, url, acceptEnc, "", "")
					if st != http.StatusOK {
						t.Errorf("concurrent GET status=%d", st)
					}
					samples[worker*concPerWorker+j] = d
				}
			}(w)
		}
		wg.Wait()
		return computeLatencyStats(samples), time.Since(start)
	}

	seqBase := runSeq(baselineURL, "identity", "")
	seqCachedRaw := runSeq(cachedURL, "identity", "")
	seqCachedGz := runSeq(cachedURL, "gzip", "")
	seqCached304 := runSeq(cachedURL, "gzip", etag)

	concBase, concBaseWall := runConc(baselineURL, "identity")
	concCachedRaw, concCachedRawWall := runConc(cachedURL, "identity")
	concCachedGz, concCachedGzWall := runConc(cachedURL, "gzip")

	t.Logf("R19 E2E SmartHTTP info/refs (1,721 refs): raw=%d B, gzip=%d B (%.1f%% reduction)",
		len(rawBody), len(gzBody), 100.0*(1.0-float64(len(gzBody))/float64(len(rawBody))))
	t.Logf("Sequential (%d reqs):", seqN)
	t.Logf("  Baseline (uncached git): P50=%v  P95=%v  P99=%v  Max=%v", seqBase.p50, seqBase.p95, seqBase.p99, seqBase.max)
	t.Logf("  Cached (raw):            P50=%v  P95=%v  P99=%v  Max=%v  (%.1fx P50 speedup)",
		seqCachedRaw.p50, seqCachedRaw.p95, seqCachedRaw.p99, seqCachedRaw.max, float64(seqBase.p50)/float64(max(seqCachedRaw.p50, 1)))
	t.Logf("  Cached (gzip):           P50=%v  P95=%v  P99=%v  Max=%v  (%.1fx P50 speedup)",
		seqCachedGz.p50, seqCachedGz.p95, seqCachedGz.p99, seqCachedGz.max, float64(seqBase.p50)/float64(max(seqCachedGz.p50, 1)))
	t.Logf("  Cached (304 ETag):       P50=%v  P95=%v  P99=%v  Max=%v  (%.1fx P50 speedup)",
		seqCached304.p50, seqCached304.p95, seqCached304.p99, seqCached304.max, float64(seqBase.p50)/float64(max(seqCached304.p50, 1)))
	t.Logf("Concurrent (%d goroutines x %d = %d reqs):", concWorkers, concPerWorker, concWorkers*concPerWorker)
	t.Logf("  Baseline (uncached git): P50=%v  P95=%v  P99=%v  Wall=%v", concBase.p50, concBase.p95, concBase.p99, concBaseWall)
	t.Logf("  Cached (raw):            P50=%v  P95=%v  P99=%v  Wall=%v  (%.1fx P50 speedup, %.1fx throughput)",
		concCachedRaw.p50, concCachedRaw.p95, concCachedRaw.p99, concCachedRawWall,
		float64(concBase.p50)/float64(max(concCachedRaw.p50, 1)), float64(concBaseWall)/float64(max(concCachedRawWall, 1)))
	t.Logf("  Cached (gzip):           P50=%v  P95=%v  P99=%v  Wall=%v  (%.1fx P50 speedup, %.1fx throughput)",
		concCachedGz.p50, concCachedGz.p95, concCachedGz.p99, concCachedGzWall,
		float64(concBase.p50)/float64(max(concCachedGz.p50, 1)), float64(concBaseWall)/float64(max(concCachedGzWall, 1)))

	// Sanity assertion: warm cache must be substantially faster than spawning git per request.
	if seqCachedGz.p50 >= seqBase.p50 {
		t.Fatalf("expected cached gzip P50 (%v) < baseline P50 (%v)", seqCachedGz.p50, seqBase.p50)
	}
	if concCachedGz.p50 >= concBase.p50 {
		t.Fatalf("expected concurrent cached gzip P50 (%v) < baseline P50 (%v)", concCachedGz.p50, concBase.p50)
	}
}
