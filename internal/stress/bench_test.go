package stress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func setupBenchHub(b *testing.B, botCount int) (*hub.Hub, []string, string) {
	b.Helper()
	tmp := b.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, "shared-guide.md"), []byte("# Shared\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		b.Fatal(err)
	}

	bots := make([]config.BotConfig, 0, botCount)
	botIDs := make([]string, 0, botCount)
	for i := range botCount {
		id := fmt.Sprintf("bench-bot-%d", i+1)
		wsDir := filepath.Join(tmp, "workspaces", id)
		nested := filepath.Join(wsDir, "src", "pkg", "core")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			_ = store.Close()
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nested, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
			_ = store.Close()
			b.Fatal(err)
		}
		_ = os.Symlink(sharedDir, filepath.Join(wsDir, "_shared"))
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      fmt.Sprintf("Bench Bot %d", i+1),
			Workspace: wsDir,
			Harness:   "stress-mock",
		})
		botIDs = append(botIDs, id)
	}
	reg := harness.NewRegistry()
	reg.Register(&stressMockHarness{kind: "stress-mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "state", "messages"),
		Bots:        bots,
	}
	h := hub.New(cfg, store, msgStore, reg)
	b.Cleanup(func() { h.Close() })
	return h, botIDs, tmp
}

func BenchmarkScopedTokenLookup(b *testing.B) {
	h, botIDs, _ := setupBenchHub(b, 4)
	tokens := make([]string, 256)
	for i := range tokens {
		tokens[i] = h.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:     botIDs[i%len(botIDs)],
			TaskID:    fmt.Sprintf("tsk_%d", i),
			ExpiresAt: time.Now().Add(time.Hour),
		})
	}

	b.Run("Serial", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, ok := h.LookupScopedToken(tokens[i%len(tokens)]); !ok {
				b.Fatal("expected valid token")
			}
		}
	})

	b.Run("Parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				if _, ok := h.LookupScopedToken(tokens[i%len(tokens)]); !ok {
					b.Fatal("expected valid token")
				}
				i++
			}
		})
	})
}

func BenchmarkScopedTokenIssueAndRevoke(b *testing.B) {
	h, botIDs, _ := setupBenchHub(b, 4)
	for i := range 128 {
		h.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:     botIDs[i%len(botIDs)],
			ExpiresAt: time.Now().Add(time.Hour),
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tok := h.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:     botIDs[i%len(botIDs)],
			ExpiresAt: time.Now().Add(time.Hour),
		})
		h.RevokeScopedToken(tok)
	}
}

func BenchmarkStateStoreAppendMessage(b *testing.B) {
	store, err := state.NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	sess, err := store.EnsureActiveSession("bench-bot", "stress-mock", "stress-fast-1")
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.AppendMessage(state.ChatMessage{
			BotID:     "bench-bot",
			SessionID: sess.ID,
			Turn:      i + 1,
			Role:      "user",
			From:      "user",
			Text:      "Benchmark payload verifying SQLite WAL insert + FTS5 trigram trigger overhead.",
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStateStoreFTS5Search(b *testing.B) {
	store, err := state.NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	sess, err := store.EnsureActiveSession("bench-bot", "stress-mock", "stress-fast-1")
	if err != nil {
		b.Fatal(err)
	}

	bodies := []string{
		"SQLite WAL concurrency benchmark with FTS5 trigram tokenization and session indexing.",
		"WebSocket RPC framing protocol with disconnect grace period and capability negotiation.",
		"\u5206\u5e03\u5f0f\u4efb\u52a1\u8c03\u5ea6\u4e0e\u4e2d\u6587\u4e09\u5143\u7ec4\u5168\u6587\u68c0\u7d22\u6027\u80fd\u57fa\u51c6",
		"Prompt cache window calibration reduced token latency across long coding sessions.",
	}
	for i := range 2000 {
		if _, err := store.AppendMessage(state.ChatMessage{
			BotID:     "bench-bot",
			SessionID: sess.ID,
			Turn:      i + 1,
			Role:      "assistant",
			Text:      fmt.Sprintf("[%d] %s", i, bodies[i%len(bodies)]),
		}); err != nil {
			b.Fatal(err)
		}
	}

	b.Run("English", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := store.SearchHistory(state.HistorySearchOptions{
				Query: "trigram tokenization",
				Limit: 20,
			})
			if err != nil || res.Total == 0 {
				b.Fatalf("search failed: err=%v res=%+v", err, res)
			}
		}
	})

	b.Run("CJK", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			res, err := store.SearchHistory(state.HistorySearchOptions{
				Query: "\u5168\u6587\u68c0\u7d22",
				Limit: 20,
			})
			if err != nil || res.Total == 0 {
				b.Fatalf("cjk search failed: err=%v res=%+v", err, res)
			}
		}
	})
}

func BenchmarkMemoryStoreHybridSearch(b *testing.B) {
	tmp := b.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	botIDs := []string{"bm-bot-1", "bm-bot-2", "bm-bot-3"}
	seedMemoryCorpus(b, wsDir, 300, 15, botIDs)

	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	embedSrv := startMockEmbedServer(0, 64)
	b.Cleanup(embedSrv.Close)

	memStore, err := memory.NewStore(wsDir, store, memory.Config{
		Coexistence: memory.CoexistenceIsolated,
		Semantic: memory.EmbeddingConfig{
			Enabled:    true,
			Provider:   "custom",
			BaseURL:    embedSrv.srv.URL,
			Model:      "bench-embed-64d",
			Dimensions: 64,
			TimeoutSec: 10,
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(memStore.Close)

	ctx := context.Background()
	if _, err := memStore.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}
	if _, err := memStore.SyncEmbeddings(ctx); err != nil {
		b.Fatal(err)
	}

	if _, err := memStore.Search(ctx, memory.SearchOpts{
		Scope: memory.ScopeAll,
		Query: "sqlite wal concurrency",
		Limit: 15,
	}); err != nil {
		b.Fatal(err)
	}

	b.Run("HybridCachedQuery", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp, err := memStore.Search(ctx, memory.SearchOpts{
				Scope: memory.ScopeAll,
				Query: "sqlite wal concurrency",
				Limit: 15,
			})
			if err != nil || len(resp.Items) == 0 {
				b.Fatalf("hybrid search failed: err=%v len=%d", err, len(resp.Items))
			}
		}
	})

	b.Run("CJKHybrid", func(b *testing.B) {
		_, _ = memStore.Search(ctx, memory.SearchOpts{
			Scope: memory.ScopeAll,
			Query: "\u5206\u5e03\u5f0f\u8bb0\u5fc6\u68c0\u7d22",
			Limit: 15,
		})
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp, err := memStore.Search(ctx, memory.SearchOpts{
				Scope: memory.ScopeAll,
				Query: "\u5206\u5e03\u5f0f\u8bb0\u5fc6\u68c0\u7d22",
				Limit: 15,
			})
			if err != nil || len(resp.Items) == 0 {
				b.Fatalf("cjk hybrid search failed: err=%v", err)
			}
		}
	})
}

func BenchmarkResolveWorkspacePath(b *testing.B) {
	h, botIDs, _ := setupBenchHub(b, 2)
	botID := botIDs[0]

	b.Run("ValidNested", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, _, _, err := h.ResolveWorkspacePath(botID, "src/pkg/core/notes.md"); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("SharedSymlink", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, _, shared, err := h.ResolveWorkspacePath(botID, "_shared/shared-guide.md"); err != nil || !shared {
				b.Fatalf("shared resolve failed: shared=%v err=%v", shared, err)
			}
		}
	})

	b.Run("BlockedTraversal", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, _, _, err := h.ResolveWorkspacePath(botID, "../../.env"); err == nil {
				b.Fatal("expected blocked error")
			}
		}
	})
}

func BenchmarkSSEEventFanout(b *testing.B) {
	for _, subCount := range []int{10, 50, 100} {
		b.Run(fmt.Sprintf("Subs_%d", subCount), func(b *testing.B) {
			h, botIDs, _ := setupBenchHub(b, 2)
			ids := make([]uint64, subCount)
			var wg sync.WaitGroup
			for i := range subCount {
				id, ch := h.Subscribe()
				ids[i] = id
				wg.Add(1)
				go func(c <-chan hub.Event) {
					defer wg.Done()
					for range c {
					}
				}(ch)
			}
			b.Cleanup(func() {
				for _, id := range ids {
					h.Unsubscribe(id)
				}
				wg.Wait()
			})

			payload := map[string]any{"status": "running", "turn": 42}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				h.BroadcastEvent("bench_event", botIDs[0], payload)
			}
			b.StopTimer()
		})
	}
}
