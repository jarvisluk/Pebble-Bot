package memory

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"bot-hub/internal/state"
)

func setupR17SimilarBenchStore(tb testing.TB, docCount int) *Store {
	tb.Helper()
	root := tb.TempDir()
	wsDir := filepath.Join(root, "workspaces")
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	ms, err := NewStore(wsDir, st, Config{})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(ms.Close)

	itemsDir := filepath.Join(wsDir, "bot-00", "memory", "items")
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < docCount; i++ {
		id := fmt.Sprintf("mem_sim_%03d", i)
		title := fmt.Sprintf("Deployment pipeline architecture notes %d", i)
		body := fmt.Sprintf("Service mesh configuration, SQLite WAL tuning, and rollout checklist for cluster node %d with automated health probes.", i)
		if i%10 == 0 {
			title = fmt.Sprintf("系统架构与部署规范 %d", i)
			body = fmt.Sprintf("多节点同步策略、增量事件日志与向量检索缓存配置说明第 %d 版。", i)
		}
		content := fmt.Sprintf("---\nid: %s\nscope: bot\nbot_id: bot-00\nkind: fact\ntitle: %s\nstatus: active\nconfidence: 0.9\n---\n\n%s\n", id, title, body)
		if err := os.WriteFile(filepath.Join(itemsDir, id+".md"), []byte(content), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	if _, err := ms.SyncFromDisk(context.Background()); err != nil {
		tb.Fatal(err)
	}
	// Warm searchCache.
	if _, err := ms.getOrLoadSearchCache(context.Background()); err != nil {
		tb.Fatal(err)
	}
	return ms
}

func r17BaselineStringNgramFindSimilar(snap *searchCacheSnapshot, scope, botID, projectID, title, text string, limit int) []Item {
	postings := make(map[string][]int32, len(snap.docs)*8)
	docLens := make([]int, len(snap.docs))
	for i := range snap.docs {
		m := &snap.docs[i].meta
		if m.docType != DocTypeItem || m.status != StatusActive {
			continue
		}
		grams := textNgrams(snap.docs[i].item.Title + " " + snap.docs[i].item.Text)
		docLens[i] = len(grams)
		for g := range grams {
			postings[g] = append(postings[g], int32(i))
		}
	}
	targetGrams := textNgrams(title + " " + text)
	counts := make(map[int32]int, 32)
	for g := range targetGrams {
		for _, dIdx := range postings[g] {
			if matchesSimilarScope(&snap.docs[dIdx].meta, scope, botID, projectID) {
				counts[dIdx]++
			}
		}
	}
	type scored struct {
		item Item
		sim  float64
	}
	var hits []scored
	for dIdx, inter := range counts {
		union := len(targetGrams) + docLens[dIdx] - inter
		if union <= 0 {
			continue
		}
		if sim := float64(inter) / float64(union); sim >= 0.45 {
			it := snap.docs[dIdx].item
			it.Score = math.Round(sim*1000) / 1000
			hits = append(hits, scored{item: it, sim: sim})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].sim > hits[j].sim })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Item, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func TestR17HashNgramFindSimilarParity(t *testing.T) {
	ms := setupR17SimilarBenchStore(t, 60)
	ctx := context.Background()
	snap, err := ms.getOrLoadSearchCache(ctx)
	if err != nil || snap == nil {
		t.Fatalf("getOrLoadSearchCache: %v", err)
	}

	cases := []struct {
		title, text string
	}{
		{"Deployment pipeline architecture notes 5", "Service mesh configuration, SQLite WAL tuning, and rollout checklist for cluster node 5 with automated health probes."},
		{"系统架构与部署规范 10", "多节点同步策略、增量事件日志与向量检索缓存配置说明第 10 版。"},
	}
	for _, tc := range cases {
		want := r17BaselineStringNgramFindSimilar(snap, ScopeBot, "bot-00", "", tc.title, tc.text, 5)
		got, err := ms.FindSimilar(ctx, ScopeBot, "bot-00", tc.title, tc.text, 5)
		if err != nil {
			t.Fatalf("FindSimilar err: %v", err)
		}
		if len(got) != len(want) || len(got) == 0 {
			t.Fatalf("len mismatch for %q: got=%d want=%d", tc.title, len(got), len(want))
		}
		if got[0].ID != want[0].ID || got[0].Score != want[0].Score {
			t.Fatalf("top hit mismatch for %q: got=(%s, %.3f) want=(%s, %.3f)", tc.title, got[0].ID, got[0].Score, want[0].ID, want[0].Score)
		}
	}
}

func BenchmarkR17FindSimilarIndexAndQuery_BaselineStringMap(b *testing.B) {
	ms := setupR17SimilarBenchStore(b, 120)
	snap, _ := ms.getOrLoadSearchCache(context.Background())
	title := "Deployment pipeline architecture notes 15"
	text := "Service mesh configuration, SQLite WAL tuning, and rollout checklist for cluster node 15 with automated health probes."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits := r17BaselineStringNgramFindSimilar(snap, ScopeBot, "bot-00", "", title, text, 5)
		if len(hits) == 0 {
			b.Fatal("expected hits")
		}
	}
}

func BenchmarkR17FindSimilarIndexAndQuery_OptimizedHashMap(b *testing.B) {
	ms := setupR17SimilarBenchStore(b, 120)
	snap, _ := ms.getOrLoadSearchCache(context.Background())
	title := "Deployment pipeline architecture notes 15"
	text := "Service mesh configuration, SQLite WAL tuning, and rollout checklist for cluster node 15 with automated health probes."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		targetHashes := textNgramHashes(title + " " + text)
		hits := snap.findSimilar(ScopeBot, "bot-00", "", targetHashes, 5)
		if len(hits) == 0 {
			b.Fatal("expected hits")
		}
	}
}
