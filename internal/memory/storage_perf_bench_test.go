package memory

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func seedBenchEmbeddings(tb testing.TB, st *state.Store, nDocs, dims int, model string) ([]float32, string) {
	tb.Helper()
	tx, err := st.DB().Begin()
	if err != nil {
		tb.Fatalf("begin tx: %v", err)
	}
	docStmt, err := tx.Prepare(`
		INSERT INTO memory_docs(doc_id, path, scope, bot_id, doc_type, kind, title, body, tags_json, status, created_at, updated_at)
		VALUES (?, ?, 'bot', 'alpha', 'item', 'fact', ?, 'benchmark body', '["perf"]', 'active', ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare doc stmt: %v", err)
	}
	defer docStmt.Close()
	chunkStmt, err := tx.Prepare(`
		INSERT INTO memory_chunks(chunk_id, doc_id, chunk_index, text, sha256)
		VALUES (?, ?, 0, 'benchmark chunk text', 'sha')
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare chunk stmt: %v", err)
	}
	defer chunkStmt.Close()
	embStmt, err := tx.Prepare(`
		INSERT INTO memory_embeddings(chunk_id, model, dim, vec, updated_at)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare emb stmt: %v", err)
	}
	defer embStmt.Close()
	sessEmbStmt, err := tx.Prepare(`
		INSERT INTO session_turn_embeddings(msg_uid, session_id, bot_id, turn, model, content_hash, excerpt, dims, vector, created_at, updated_at)
		VALUES (?, ?, 'alpha', ?, ?, 'hash', 'benchmark excerpt', ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		tb.Fatalf("prepare sess emb stmt: %v", err)
	}
	defer sessEmbStmt.Close()

	qVec := make([]float32, dims)
	vec := make([]float32, dims)
	for j := 0; j < dims; j++ {
		qVec[j] = float32(math.Sin(float64(j + 1)))
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < nDocs; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		for j := 0; j < dims; j++ {
			vec[j] = float32(math.Sin(float64(j+1) + float64(i)*0.01))
		}
		raw := EncodeFloat32s(vec)
		docID := fmt.Sprintf("doc_%05d", i)
		chunkID := fmt.Sprintf("chk_%05d", i)
		if _, err := docStmt.Exec(docID, "/bench/"+docID+".md", docID, ts, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("insert doc %d: %v", i, err)
		}
		if _, err := chunkStmt.Exec(chunkID, docID); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("insert chunk %d: %v", i, err)
		}
		if _, err := embStmt.Exec(chunkID, model, dims, raw, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("insert emb %d: %v", i, err)
		}
		if _, err := sessEmbStmt.Exec(fmt.Sprintf("msg_%05d", i), "sess_bench", i+1, model, dims, raw, ts, ts); err != nil {
			_ = tx.Rollback()
			tb.Fatalf("insert sess emb %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatalf("commit tx: %v", err)
	}
	return qVec, model
}

func newBenchMemoryStore(tb testing.TB, nDocs, dims int) (*state.Store, *Store, []float32, string) {
	tb.Helper()
	dbPath := filepath.Join(tb.TempDir(), "hub.db")
	st, err := state.NewStore(dbPath)
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	qVec, model := seedBenchEmbeddings(tb, st, nDocs, dims, "bench-embed-v1")
	ms, err := NewStore(tb.TempDir(), st, Config{})
	if err != nil {
		tb.Fatalf("memory.NewStore: %v", err)
	}
	return st, ms, qVec, model
}

func BenchmarkStorage_LoadVecCacheFromDB(b *testing.B) {
	_, ms, _, model := newBenchMemoryStore(b, 500, 384)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := ms.loadVecCacheFromDB(ctx, model)
		if err != nil || snap == nil || len(snap.chunks) != 500 {
			b.Fatalf("unexpected loadVecCacheFromDB: err=%v snap=%v", err, snap)
		}
	}
}

func BenchmarkStorage_LoadSessionVecCacheFromDB(b *testing.B) {
	_, ms, _, model := newBenchMemoryStore(b, 500, 384)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := ms.loadSessionVecCacheFromDB(ctx, model)
		if err != nil || snap == nil || len(snap.entries) != 500 {
			b.Fatalf("unexpected loadSessionVecCacheFromDB: err=%v snap=%v", err, snap)
		}
	}
}

func BenchmarkStorage_SearchHistoryVectorSQL(b *testing.B) {
	_, ms, qVec, model := newBenchMemoryStore(b, 500, 384)
	qNorm := vecNorm(qVec)
	ctx := context.Background()
	opts := SessionVectorSearchOpts{Limit: 10, MinScore: 0.32}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := ms.searchHistoryVectorSQL(ctx, model, qVec, qNorm, opts, 10, 0.32)
		if err != nil || len(hits) == 0 {
			b.Fatalf("unexpected searchHistoryVectorSQL: err=%v len=%d", err, len(hits))
		}
	}
}

func BenchmarkStorage_EmbedCustomTruncateCheck(b *testing.B) {
	client := NewRoutedEmbeddingClient(
		EmbeddingConfig{Enabled: true, Model: "bench-embed-v1"},
		func() bool { return true },
		func(_ context.Context, _ string, inputs []string) ([][]float32, error) {
			out := make([][]float32, len(inputs))
			return out, nil
		},
	)
	inputs := make([]string, 32)
	longASCII := strings.Repeat("hello world benchmark text ", 60)
	for i := range inputs {
		inputs[i] = longASCII
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.Embed(ctx, inputs); err != nil {
			b.Fatalf("Embed: %v", err)
		}
	}
}
