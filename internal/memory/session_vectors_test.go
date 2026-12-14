package memory

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionTurnVectorIndexAndSearch(t *testing.T) {
	t.Parallel()
	var embedCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embedCalls++
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		resp := struct {
			Data []item `json:"data"`
		}{}
		for i, txt := range req.Input {
			low := strings.ToLower(txt)
			vec := []float32{0.1, 0.1, 0.1, 0.9}
			if strings.Contains(low, "postgres") || strings.Contains(low, "migration") || strings.Contains(low, "database") {
				vec = []float32{0.95, 0.1, 0.05, 0.0}
			} else if strings.Contains(low, "swiftui") || strings.Contains(low, "sidebar") {
				vec = []float32{0.05, 0.95, 0.05, 0.0}
			}
			resp.Data = append(resp.Data, item{Index: i, Embedding: vec})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	st, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess, err := st.EnsureActiveSession("bot-a", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	m1, err := st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sess.ID,
		Turn:      1,
		Role:      "user",
		From:      "user",
		Text:      "How do we design the PostgreSQL schema migration with zero downtime?",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sess.ID,
		Turn:      1,
		Role:      "assistant",
		From:      "bot:bot-a",
		Text:      "Use expand-and-contract database migrations with dual writes.",
	})
	m2, err := st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sess.ID,
		Turn:      2,
		Role:      "user",
		From:      "user",
		Text:      "Let's refactor the SwiftUI sidebar navigation layout for iPadOS.",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sess.ID,
		Turn:      2,
		Role:      "assistant",
		From:      "bot:bot-a",
		Text:      "Use NavigationSplitView with native toolbar items.",
	})

	wsDir := filepath.Join(dir, "workspaces")
	ms, err := NewStore(wsDir, st, Config{
		Semantic: EmbeddingConfig{
			Enabled:  true,
			Provider: "openai",
			Model:    "test-embed-v1",
			BaseURL:  srv.URL,
			APIKey:   "test-key",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	n, err := ms.IndexSessionTurns(context.Background(), "bot-a", sess.ID, 16)
	if err != nil {
		t.Fatalf("IndexSessionTurns failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 indexed turns, got %d", n)
	}
	callsAfterFirst := embedCalls
	n2, err := ms.IndexSessionTurns(context.Background(), "bot-a", sess.ID, 16)
	if err != nil {
		t.Fatalf("second IndexSessionTurns failed: %v", err)
	}
	if n2 != 0 || embedCalls != callsAfterFirst {
		t.Fatalf("unchanged turns should be deduplicated by hash: n2=%d calls=%d/%d", n2, embedCalls, callsAfterFirst)
	}

	hits, err := ms.SearchHistoryVector(context.Background(), SessionVectorSearchOpts{
		Query:    "database migration strategy",
		BotID:    "bot-a",
		Limit:    3,
		MinScore: PreRecallMinScore(),
	})
	if err != nil {
		t.Fatalf("SearchHistoryVector failed: %v", err)
	}
	if len(hits) != 1 || hits[0].MessageID != m1.ID {
		t.Fatalf("expected top semantic hit %s, got %+v", m1.ID, hits)
	}

	excluded, err := ms.SearchHistoryVector(context.Background(), SessionVectorSearchOpts{
		Query:         "database migration strategy",
		BotID:         "bot-a",
		ExcludeMsgIDs: map[string]struct{}{m1.ID: {}},
		Limit:         3,
		MinScore:      PreRecallMinScore(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(excluded) != 0 {
		t.Fatalf("expected excluded msg %s to be filtered out, got %+v (m2=%s)", m1.ID, excluded, m2.ID)
	}
}

type stubEmbedRouter struct {
	calls int
	fn    func(inputs []string) [][]float32
}

func (r *stubEmbedRouter) Ready(model string) bool { return true }
func (r *stubEmbedRouter) Embed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	r.calls++
	return r.fn(inputs), nil
}

func TestSessionTurnVectorCacheParityAndInvalidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sessA, err := st.EnsureActiveSession("bot-a", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := st.EnsureActiveSession("bot-b", "claude", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}

	mA1, err := st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sessA.ID,
		Turn:      1,
		Role:      "user",
		From:      "user",
		Text:      "How do we design the PostgreSQL schema migration with zero downtime?",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sessA.ID,
		Turn:      1,
		Role:      "assistant",
		From:      "bot:bot-a",
		Text:      "Use expand-and-contract database migrations with dual writes.",
	})
	mB1, err := st.AppendMessage(state.ChatMessage{
		BotID:     "bot-b",
		SessionID: sessB.ID,
		Turn:      1,
		Role:      "user",
		From:      "user",
		Text:      "PostgreSQL migration runbook for read replicas and failover.",
	})
	if err != nil {
		t.Fatal(err)
	}

	router := &stubEmbedRouter{
		fn: func(inputs []string) [][]float32 {
			out := make([][]float32, len(inputs))
			for i, txt := range inputs {
				low := strings.ToLower(txt)
				switch {
				case strings.Contains(low, "postgres") || strings.Contains(low, "migration") || strings.Contains(low, "database"):
					out[i] = []float32{0.95, 0.1, 0.05, 0.0}
				case strings.Contains(low, "swiftui") || strings.Contains(low, "sidebar"):
					out[i] = []float32{0.05, 0.95, 0.05, 0.0}
				default:
					out[i] = []float32{0.1, 0.1, 0.1, 0.9}
				}
			}
			return out
		},
	}

	ms, err := NewStore(filepath.Join(dir, "workspaces"), st, Config{
		Semantic: EmbeddingConfig{
			Enabled:    true,
			Provider:   EmbedProviderLocal,
			LocalModel: "test-local-embed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ms.SetMeshEmbedRouter(router)

	n, err := ms.IndexSessionTurns(context.Background(), "", "", 32)
	if err != nil {
		t.Fatalf("IndexSessionTurns failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 indexed turns, got %d", n)
	}
	callsAfterFirst := router.calls
	if n2, err := ms.IndexSessionTurns(context.Background(), "", "", 32); err != nil || n2 != 0 || router.calls != callsAfterFirst {
		t.Fatalf("expected batched hash dedupe to skip all turns: n2=%d calls=%d/%d err=%v", n2, router.calls, callsAfterFirst, err)
	}

	filterCases := []SessionVectorSearchOpts{
		{Query: "database migration", BotID: "*", Limit: 5, MinScore: 0.5},
		{Query: "database migration", BotID: "bot-a", Limit: 5, MinScore: 0.5},
		{Query: "database migration", ExcludedBotIDs: []string{"bot-b"}, Limit: 5, MinScore: 0.5},
		{Query: "database migration", SessionID: sessB.ID, Limit: 5, MinScore: 0.5},
		{Query: "database migration", ExcludeSessionID: sessA.ID, Limit: 5, MinScore: 0.5},
		{Query: "database migration", ExcludeMsgIDs: map[string]struct{}{mA1.ID: {}}, Limit: 5, MinScore: 0.5},
	}
	qVec := []float32{0.95, 0.1, 0.05, 0.0}
	qNorm := vecNorm(qVec)
	for idx, tc := range filterCases {
		got, err := ms.SearchHistoryVector(context.Background(), tc)
		if err != nil {
			t.Fatalf("case %d SearchHistoryVector failed: %v", idx, err)
		}
		want, err := ms.searchHistoryVectorSQL(context.Background(), "test-local-embed", qVec, qNorm, tc, tc.Limit, tc.MinScore)
		if err != nil {
			t.Fatalf("case %d searchHistoryVectorSQL failed: %v", idx, err)
		}
		if len(got) != len(want) {
			t.Fatalf("case %d hit count mismatch: got=%d (%+v) want=%d (%+v)", idx, len(got), got, len(want), want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("case %d hit[%d] mismatch: got=%+v want=%+v", idx, i, got[i], want[i])
			}
		}
	}

	mA2, err := st.AppendMessage(state.ChatMessage{
		BotID:     "bot-a",
		SessionID: sessA.ID,
		Turn:      2,
		Role:      "user",
		From:      "user",
		Text:      "Refactor SwiftUI sidebar layout for macOS and iPadOS.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if n3, err := ms.IndexSessionTurns(context.Background(), "bot-a", sessA.ID, 16); err != nil || n3 != 1 {
		t.Fatalf("expected 1 newly indexed turn, got n3=%d err=%v (mB1=%s)", n3, err, mB1.ID)
	}
	swiftHits, err := ms.SearchHistoryVector(context.Background(), SessionVectorSearchOpts{
		Query:    "swiftui sidebar",
		BotID:    "bot-a",
		Limit:    3,
		MinScore: 0.7,
	})
	if err != nil {
		t.Fatalf("SearchHistoryVector after invalidation failed: %v", err)
	}
	if len(swiftHits) != 1 || swiftHits[0].MessageID != mA2.ID {
		t.Fatalf("expected newly indexed turn %s after cache invalidation, got %+v", mA2.ID, swiftHits)
	}
}

func TestVectorMathUnrolledAccuracy(t *testing.T) {
	t.Parallel()
	scalarNorm := func(v []float32) float64 {
		var s float64
		for _, x := range v {
			fx := float64(x)
			s += fx * fx
		}
		return math.Sqrt(s)
	}
	scalarCos := func(a, b []float32) float64 {
		var dot, na, nb float64
		for i := range a {
			fa, fb := float64(a[i]), float64(b[i])
			dot += fa * fb
			na += fa * fa
			nb += fb * fb
		}
		if na == 0 || nb == 0 {
			return 0
		}
		return dot / (math.Sqrt(na) * math.Sqrt(nb))
	}

	for _, n := range []int{1, 2, 3, 4, 5, 7, 15, 768, 1536} {
		a := make([]float32, n)
		b := make([]float32, n)
		for i := 0; i < n; i++ {
			a[i] = float32(math.Sin(float64(i)*0.13 + 0.5))
			b[i] = float32(math.Cos(float64(i)*0.17 - 0.3))
		}
		gotNorm := vecNorm(a)
		wantNorm := scalarNorm(a)
		if math.Abs(gotNorm-wantNorm) > 1e-11 {
			t.Fatalf("len=%d vecNorm mismatch: got=%.15f want=%.15f", n, gotNorm, wantNorm)
		}
		gotCos := CosineSimilarity(a, b)
		wantCos := scalarCos(a, b)
		if math.Abs(gotCos-wantCos) > 1e-11 {
			t.Fatalf("len=%d CosineSimilarity mismatch: got=%.15f want=%.15f", n, gotCos, wantCos)
		}
		gotWithNorms := cosineSimilarityWithNorms(a, gotNorm, b, vecNorm(b))
		if math.Abs(gotWithNorms-wantCos) > 1e-11 {
			t.Fatalf("len=%d cosineSimilarityWithNorms mismatch: got=%.15f want=%.15f", n, gotWithNorms, wantCos)
		}
	}
}

func BenchmarkSearchHistoryVectorCachedVsSQL(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	const (
		numTurns = 1000
		dims     = 768
		model    = "bench-embed-768"
	)
	qVec := make([]float32, dims)
	for i := 0; i < dims; i++ {
		qVec[i] = float32(math.Sin(float64(i) * 0.07))
	}
	qNorm := vecNorm(qVec)

	tx, err := st.DB().Begin()
	if err != nil {
		b.Fatal(err)
	}
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	vecBuf := make([]float32, dims)
	for i := 0; i < numTurns; i++ {
		for d := 0; d < dims; d++ {
			vecBuf[d] = float32(math.Sin(float64(d)*0.07 + float64(i%17)*0.11))
		}
		raw := EncodeFloat32s(vecBuf)
		ts := baseTime.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		botID := fmt.Sprintf("bot-%d", i%4)
		sessID := fmt.Sprintf("sess-%d", i%20)
		msgUID := fmt.Sprintf("msg-%04d", i)
		if _, err := tx.Exec(`
			INSERT INTO session_turn_embeddings(
				msg_uid, session_id, bot_id, turn, model, content_hash,
				excerpt, dims, vector, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, msgUID, sessID, botID, i+1, model, "hash", "bench turn excerpt", dims, raw, ts, ts); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	router := &stubEmbedRouter{
		fn: func(inputs []string) [][]float32 {
			out := make([][]float32, len(inputs))
			for i := range inputs {
				out[i] = qVec
			}
			return out
		},
	}
	ms, err := NewStore(filepath.Join(dir, "workspaces"), st, Config{
		Semantic: EmbeddingConfig{
			Enabled:    true,
			Provider:   EmbedProviderLocal,
			LocalModel: model,
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	ms.SetMeshEmbedRouter(router)

	opts := SessionVectorSearchOpts{
		Query:    "bench query",
		BotID:    "bot-0",
		Limit:    10,
		MinScore: 0.32,
	}
	ctx := context.Background()

	if _, err := ms.SearchHistoryVector(ctx, opts); err != nil {
		b.Fatal(err)
	}

	b.Run("SQLScanAndDecode", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hits, err := ms.searchHistoryVectorSQL(ctx, model, qVec, qNorm, opts, opts.Limit, opts.MinScore)
			if err != nil || len(hits) == 0 {
				b.Fatalf("unexpected result: len=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("InMemorySessionVecCache", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hits, err := ms.SearchHistoryVector(ctx, opts)
			if err != nil || len(hits) == 0 {
				b.Fatalf("unexpected result: len=%d err=%v", len(hits), err)
			}
		}
	})
}

func BenchmarkCosineSimilarityWithNorms768(b *testing.B) {
	const dims = 768
	a := make([]float32, dims)
	c := make([]float32, dims)
	for i := 0; i < dims; i++ {
		a[i] = float32(math.Sin(float64(i) * 0.13))
		c[i] = float32(math.Cos(float64(i) * 0.17))
	}
	na, nc := vecNorm(a), vecNorm(c)

	scalar := func(a []float32, normA float64, b []float32, normB float64) float64 {
		var dot float64
		for i := range a {
			dot += float64(a[i]) * float64(b[i])
		}
		return dot / (normA * normB)
	}

	var sink float64
	b.Run("ScalarLoop", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sink = scalar(a, na, c, nc)
		}
	})
	b.Run("Unrolled4Way", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			sink = cosineSimilarityWithNorms(a, na, c, nc)
		}
	})
	_ = sink
}
