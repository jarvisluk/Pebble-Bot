package stress

import (
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func syntheticDeterministicVec(text string, dims int) []float32 {
	vec, lower := make([]float32, dims), strings.ToLower(text)
	runes := []rune(lower)
	if len(runes) < 3 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(lower))
		vec[int(h.Sum32())%dims] = 1.0
		return vec
	}
	step := 1
	tbIf(len(runes) > 300, func() { step = len(runes) / 300 })
	for i := 0; i+3 <= len(runes); i += step {
		h := fnv.New32a()
		_, _ = h.Write([]byte(string(runes[i : i+3])))
		sum := h.Sum32()
		if idx := int(sum % uint32(dims)); (sum>>31)&1 == 0 {
			vec[idx] += 1.0
		} else {
			vec[idx] -= 1.0
		}
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	if norm == 0 {
		vec[0] = 1.0
		return vec
	}
	inv := float32(1.0 / math.Sqrt(norm))
	for i := range vec {
		vec[i] *= inv
	}
	return vec
}

type mockEmbedServer struct {
	srv                    *httptest.Server
	batchDelay             time.Duration
	dims                   int
	batchCalls, queryCalls atomic.Int64
	inSlowBatch            atomic.Int32
}

func startMockEmbedServer(batchDelay time.Duration, dims int) *mockEmbedServer {
	m := &mockEmbedServer{batchDelay: batchDelay, dims: dims}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if len(req.Input) > 1 {
			m.batchCalls.Add(1)
			m.inSlowBatch.Add(1)
			timer := time.NewTimer(m.batchDelay)
			select {
			case <-r.Context().Done():
				timer.Stop()
				m.inSlowBatch.Add(-1)
				return
			case <-timer.C:
			}
			m.inSlowBatch.Add(-1)
		} else {
			m.queryCalls.Add(1)
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i, txt := range req.Input {
			data[i] = item{Index: i, Embedding: syntheticDeterministicVec(txt, m.dims)}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	return m
}
func (m *mockEmbedServer) Close() { m.srv.Close() }
func seedMemoryCorpus(t testing.TB, wsDir string, totalDocs, conflictDecoys int, botIDs []string) {
	t.Helper()
	tbMust(t, os.MkdirAll(filepath.Join(wsDir, "_shared", "memory", "items"), 0o755))
	tbMust(t, os.MkdirAll(filepath.Join(wsDir, "_shared", "memory", "daily"), 0o755))
	_ = os.WriteFile(filepath.Join(wsDir, "_shared", "USER.md"), []byte("# User Profile\nPrefer concise technical answers and reproducible benchmarks.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "_shared", "memory", "MEMORY.md"), []byte("# Global Memory\n- Prefer SQLite WAL mode with bounded transactions.\n- Run race detector before release.\n"), 0o644)
	for _, b := range botIDs {
		tbMust(t, os.MkdirAll(filepath.Join(wsDir, b, "memory", "items"), 0o755))
		tbMust(t, os.MkdirAll(filepath.Join(wsDir, b, "memory", "daily"), 0o755))
		_ = os.WriteFile(filepath.Join(wsDir, b, "memory", "MEMORY.md"), []byte(fmt.Sprintf("# %s Memory\n- Owns subsystem %s reliability.\n", b, b)), 0o644)
	}
	enTopics := []string{"sqlite wal concurrency checkpoint tuning and fts5 trigram tokenization", "websocket reconnect grace period and remote node rpc framing protocol", "sse event fanout slow client ring buffer replay and backpressure", "hybrid memory retrieval bm25 recency decay cosine similarity rrf mmr", "prompt cache window probing token savings and context rotation", "scoped session token hash lookup expiration pruning and role isolation"}
	cjkTopics, fillerEn, fillerCJK, nowISO := []string{"\u5206\u5e03\u5f0f\u8bb0\u5fc6\u68c0\u7d22\u5f15\u64ce\u4e0e\u5411\u91cf\u6df7\u5408\u6392\u5e8f\u7b56\u7565", "\u5e76\u53d1\u5199\u5165\u573a\u666f\u4e0b\u7684\u7d22\u5f15\u4e00\u81f4\u6027\u4e0e\u51b2\u7a81\u6587\u4ef6\u8fc7\u6ee4", "\u591a\u673a\u5668\u4eba\u534f\u4f5c\u94fe\u8def\u73af\u8def\u68c0\u6d4b\u4e0e\u4f18\u96c5\u5173\u673a", "\u672c\u5730\u5d4c\u5165\u6a21\u578b\u5f02\u6b65\u56de\u586b\u4e0d\u963b\u585e\u5b9e\u65f6\u67e5\u8be2"}, strings.Repeat("Operational note: keep lock scope minimal and never hold store mutex across network I/O. ", 18), strings.Repeat("\u7cfb\u7edf\u7ea6\u675f\uff1a\u65e0\u9501\u7f51\u7edc\u5d4c\u5165\u4e0e\u589e\u91cf\u78c1\u76d8\u540c\u6b65\u4fdd\u8bc1\u4f4e\u5ef6\u8fdf\u3002", 24), time.Now().UTC().Format(time.RFC3339)
	for i := range totalDocs {
		scope, botID, baseDir := memory.ScopeGlobal, "", filepath.Join(wsDir, "_shared", "memory", "items")
		if i%3 != 0 {
			scope, botID = memory.ScopeBot, botIDs[i%len(botIDs)]
			baseDir = filepath.Join(wsDir, botID, "memory", "items")
		}
		docID, isCJK := fmt.Sprintf("mem_seed_%04d", i), i%3 == 2
		var title, body string
		if isCJK {
			topic := cjkTopics[i%len(cjkTopics)]
			title, body = fmt.Sprintf("%s #%d", topic, i), fmt.Sprintf("## \u6458\u8981 %d\n%s\n\n## \u8be6\u60c5\n%s\n\n## \u5173\u952e\u8bcd\nseed_doc_%04d %s\n", i, topic, fillerCJK, i, enTopics[i%len(enTopics)])
		} else {
			topic := enTopics[i%len(enTopics)]
			title, body = fmt.Sprintf("Note %04d: %s", i, topic), fmt.Sprintf("## Summary %d\n%s\n\n## Details\n%s\n\n## Reference\nseed_doc_%04d %s\n", i, topic, fillerEn, i, topic)
		}
		md := fmt.Sprintf("---\nid: %s\nscope: %s\nbot_id: %s\nkind: fact\ntitle: %q\nstatus: active\nconfidence: 0.85\ntags:\n  - stress\n  - topic-%d\ncreated_at: %s\nupdated_at: %s\n---\n\n%s", docID, scope, botID, title, i%6, nowISO, nowISO, body)
		tbMust(t, os.WriteFile(filepath.Join(baseDir, fmt.Sprintf("doc-%04d.md", i)), []byte(md), 0o644))
	}
	for i := range conflictDecoys {
		targetDir := filepath.Join(wsDir, "_shared", "memory", "items")
		tbIf(i%2 == 1, func() { targetDir = filepath.Join(wsDir, botIDs[i%len(botIDs)], "memory", "items") })
		name, content := fmt.Sprintf("item-%03d.conflict-peer-%d.md", i, 1700000000+i), fmt.Sprintf("---\nid: mem_decoy_%03d\nkind: fact\ntitle: \"Conflict Decoy %d\"\nstatus: active\n---\n\nCONFLICT_DECOY_SENTINEL should never be indexed or returned in search.\n", i, i)
		tbMust(t, os.WriteFile(filepath.Join(targetDir, name), []byte(content), 0o644))
	}
}
func TestMemoryHybridSearchAndSlowEmbeddingStress(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	heavy, totalDocs, conflictDecoys, readerWorkers, writerWorkers, runDur, batchDelay := isHeavy(), 140, 16, 10, 3, 2*time.Second, 30*time.Millisecond
	if heavy {
		totalDocs, conflictDecoys, readerWorkers, writerWorkers, runDur, batchDelay = 400, 40, 20, 4, 5*time.Second, 50*time.Millisecond
	}
	baseGoroutines, memBefore, tmp := goroutineBaseline(), readMemSnap(), t.TempDir()
	wsDir, botIDs := filepath.Join(tmp, "workspaces"), []string{"mem-bot-1", "mem-bot-2", "mem-bot-3", "mem-bot-4"}
	seedMemoryCorpus(t, wsDir, totalDocs, conflictDecoys, botIDs)
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	defer func() { _ = store.Close() }()
	embedSrv := startMockEmbedServer(batchDelay, 64)
	defer embedSrv.Close()
	memStore, err := memory.NewStore(wsDir, store, memory.Config{Coexistence: memory.CoexistenceIsolated, Semantic: memory.EmbeddingConfig{Enabled: true, Provider: "custom", BaseURL: embedSrv.srv.URL, Model: "stress-embed-64d", Dimensions: 64, TimeoutSec: 15}, SnapshotMaxChars: 6000})
	tbMust(t, err)
	ctx, syncStart := context.Background(), time.Now()
	initStats, err := memStore.SyncFromDisk(ctx)
	tbFailIf(t, err != nil, "initial SyncFromDisk: %v", err)
	initSyncDur := time.Since(syncStart)
	decoyResp, err := memStore.Search(ctx, memory.SearchOpts{Scope: memory.ScopeAll, Query: "CONFLICT_DECOY_SENTINEL", Limit: 20})
	tbFailIf(t, err != nil, "decoy search: %v", err)
	for _, it := range decoyResp.Items {
		if strings.Contains(it.Path, ".conflict-") || strings.HasPrefix(it.ID, "mem_decoy_") || strings.Contains(it.Text, "CONFLICT_DECOY_SENTINEL") || strings.Contains(it.Title, "CONFLICT_DECOY_SENTINEL") {
			t.Fatalf("conflict decoy leaked into search index: id=%s path=%s", it.ID, it.Path)
		}
	}
	queries := []string{"sqlite wal concurrency", "websocket reconnect grace", "hybrid memory retrieval cosine", "scoped session token", "\u5206\u5e03\u5f0f\u8bb0\u5fc6\u68c0\u7d22", "\u5e76\u53d1\u5199\u5165\u573a\u666f", "\u591a\u673a\u5668\u4eba\u534f\u4f5c", "\u672c\u5730\u5d4c\u5165\u6a21\u578b", "prompt cache window", "sse fanout backpressure"}
	var searchLat, snapshotLat, saveLat, syncLat = newLatencyRecorder(2000), newLatencyRecorder(500), newLatencyRecorder(500), newLatencyRecorder(500)
	var searchOps, snapshotOps, saveOps, syncOps, embedBatchesDone, embeddedChunksTotal, readsDuringEmbed, opErrs, sqliteBusyErrs atomic.Int64
	var firstErrMu sync.Mutex
	var firstErrs []string
	recordErr := func(op string, err error) {
		if err == nil {
			return
		}
		tbIf(isSQLiteBusyErr(err), func() { sqliteBusyErrs.Add(1) })
		opErrs.Add(1)
		firstErrMu.Lock()
		tbIf(len(firstErrs) < 8, func() { firstErrs = append(firstErrs, fmt.Sprintf("%s: %v", op, err)) })
		firstErrMu.Unlock()
	}
	stressCtx, cancelStress := context.WithTimeout(ctx, runDur)
	defer cancelStress()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for stressCtx.Err() == nil {
			n, err := memStore.SyncEmbeddings(stressCtx)
			tbIf(err != nil && stressCtx.Err() == nil, func() { recordErr("SyncEmbeddings", err) })
			if n > 0 {
				embeddedChunksTotal.Add(int64(n))
				embedBatchesDone.Add(1)
			}
			select {
			case <-stressCtx.Done():
				return
			case <-time.After(25 * time.Millisecond):
			}
		}
	}()
	for r := range readerWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(worker+11)*3571, uint64(worker+97)*65537))
			for iter := 0; stressCtx.Err() == nil; iter++ {
				botID := botIDs[(worker+iter)%len(botIDs)]
				if iter%5 == 0 {
					t0 := time.Now()
					snap, err := memStore.BuildSnapshot(stressCtx, memory.SnapshotOpts{BotID: botID, Coexistence: memory.CoexistenceIsolated, MaxChars: 4000})
					dur := time.Since(t0)
					if stressCtx.Err() != nil {
						return
					}
					if err != nil {
						recordErr("BuildSnapshot", err)
					} else {
						snapshotLat.Record(dur)
						snapshotOps.Add(1)
						tbIf(embedSrv.inSlowBatch.Load() > 0, func() { readsDuringEmbed.Add(1) })
						tbIf(snap == "", func() { recordErr("BuildSnapshot", fmt.Errorf("empty snapshot for %s", botID)) })
					}
					continue
				}
				q, t0 := queries[rng.IntN(len(queries))], time.Now()
				resp, err := memStore.Search(stressCtx, memory.SearchOpts{Scope: memory.ScopeAll, BotID: botID, Query: q, Limit: 15})
				dur := time.Since(t0)
				if stressCtx.Err() != nil {
					return
				}
				if err != nil {
					recordErr("Search", err)
				} else {
					searchLat.Record(dur)
					searchOps.Add(1)
					tbIf(embedSrv.inSlowBatch.Load() > 0, func() { readsDuringEmbed.Add(1) })
					tbIf(resp == nil || !resp.Available, func() { recordErr("Search", fmt.Errorf("unavailable search response")) })
				}
			}
		}(r)
	}
	for w := range writerWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iter := 0; stressCtx.Err() == nil; iter++ {
				botID := botIDs[(worker+iter)%len(botIDs)]
				if iter%3 == 0 {
					t0 := time.Now()
					_, err := memStore.SyncFromDisk(stressCtx)
					dur := time.Since(t0)
					if stressCtx.Err() != nil {
						return
					}
					if err != nil {
						recordErr("SyncFromDisk", err)
					} else {
						syncLat.Record(dur)
						syncOps.Add(1)
					}
					continue
				}
				t0 := time.Now()
				_, err := memStore.Save(stressCtx, memory.SaveReq{Scope: memory.ScopeBot, BotID: botID, Kind: memory.KindFact, Title: fmt.Sprintf("Live Stress Fact w%d-%d", worker, iter), Text: fmt.Sprintf("Live concurrent write %d-%d verifying unlocked embedding and hybrid retrieval (\u5e76\u53d1\u5199\u5165\u9a8c\u8bc1).", worker, iter), Tags: []string{"live-stress"}})
				dur := time.Since(t0)
				if stressCtx.Err() != nil {
					return
				}
				if err != nil {
					recordErr("Save", err)
				} else {
					saveLat.Record(dur)
					saveOps.Add(1)
				}
			}
		}(w)
	}
	wallStart := time.Now()
	wg.Wait()
	wallDur := time.Since(wallStart)
	var persistedEmbeds int64
	_ = store.DB().QueryRow(`SELECT COUNT(*) FROM memory_embeddings`).Scan(&persistedEmbeds)
	memStore.Close()
	embedSrv.Close()
	_ = store.Close()
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	memAfter, totalOps, sSum := readMemSnap(), searchOps.Load()+snapshotOps.Load()+saveOps.Load()+syncOps.Load(), searchLat.Summary()
	t.Logf("[Memory Hybrid + Slow Embed Stress] heavy=%v initDocs=%d decoys=%d initSync=%s (scanned=%d indexed=%d chunks=%d) elapsed=%s", heavy, totalDocs, conflictDecoys, initSyncDur.Round(time.Millisecond), initStats.Scanned, initStats.Indexed, initStats.Chunks, wallDur.Round(time.Millisecond))
	t.Logf("  Throughput: %d total ops (%.1f ops/s) | Search=%d Snapshot=%d Save=%d Sync=%d", totalOps, float64(totalOps)/wallDur.Seconds(), searchOps.Load(), snapshotOps.Load(), saveOps.Load(), syncOps.Load())
	t.Logf("  Search latency:   %s", sSum)
	t.Logf("  Snapshot latency: %s", snapshotLat.Summary())
	t.Logf("  Save latency:     %s", saveLat.Summary())
	t.Logf("  SyncFromDisk lat: %s", syncLat.Summary())
	t.Logf("  Slow Embedder: batchDelay=%s batchCalls=%d queryCalls=%d syncRetChunks=%d persistedEmbeds=%d readsCompletedDuringSlowBatch=%d", batchDelay, embedSrv.batchCalls.Load(), embedSrv.queryCalls.Load(), embeddedChunksTotal.Load(), persistedEmbeds, readsDuringEmbed.Load())
	t.Logf("  Errors: total=%d sqliteBusy=%d | goroutines=%d (delta=%+d) | heap=%s->%s (totalAlloc +%s)", opErrs.Load(), sqliteBusyErrs.Load(), finalGoroutines, goroutineDelta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))
	tbLazyErrF(t, opErrs.Load() > 0, "memory stress errors = %d (sqliteBusy=%d): %s", func() []any { return []any{opErrs.Load(), sqliteBusyErrs.Load(), strings.Join(firstErrs, " | ")} })
	tbErrIf(t, searchOps.Load() == 0, "no Search operations completed")
	tbErrIf(t, embedSrv.batchCalls.Load() == 0, "expected slow embedding batches to run during stress test")
	tbErrIf(t, readsDuringEmbed.Load() == 0, "expected concurrent Search/BuildSnapshot reads to complete DURING slow embedding batches (got 0 overlap)")
	tbErrIf(t, goroutineDelta > 8, "goroutine leak suspected after Memory Store.Close(): base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
}
