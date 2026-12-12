package memory

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHybridSearchCJKAndEnglishAndSessionFusion(t *testing.T) {
	t.Parallel()
	ms, st, _ := newTestStore(t, Config{})
	ctx := context.Background()

	_, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal,
		Kind:  KindPreference,
		Title: "Espresso Café Setup",
		Text:  "Prefer pour-over coffee at the corner café near the office.",
		Tags:  []string{"lifestyle", "coffee"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cjkLong, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "dev",
		Kind:  KindProcedure,
		Title: "数据库连接池调优",
		Text:  "生产环境 PostgreSQL 连接池上限设置为 50，避免空闲连接耗尽内存。",
		Tags:  []string{"postgres", "perf"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cjkShort, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "dev",
		Kind:  KindFact,
		Title: "缓存策略",
		Text:  "热点元数据本地缓存 TTL 设为 30 秒。",
		Tags:  []string{"cache"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ms.Save(ctx, SaveReq{
		Scope: ScopeBot,
		BotID: "secret-bot",
		Kind:  KindFact,
		Title: "Private Cache Note",
		Text:  "机密缓存配置仅 secret-bot 可见。",
	})
	if err != nil {
		t.Fatal(err)
	}

	resEn, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "cafe", Compact: true})
	if err != nil || len(resEn.Items) == 0 || !strings.Contains(resEn.Items[0].Title, "Café") {
		t.Fatalf("expected unicode61 diacritic match for 'cafe', got %+v err=%v", resEn, err)
	}
	if resEn.Items[0].Text != "" || resEn.Items[0].Snippet == "" {
		t.Fatalf("expected Compact L1 hit to omit Text and populate Snippet: %+v", resEn.Items[0])
	}

	resTri, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "dev", Query: "数据库连接池"})
	if err != nil || len(resTri.Items) == 0 || resTri.Items[0].ID != cjkLong.Item.ID {
		t.Fatalf("expected trigram CJK match %s, got %+v err=%v", cjkLong.Item.ID, resTri, err)
	}

	resShort, err := ms.Search(ctx, SearchOpts{
		Scope:          ScopeAll,
		ExcludedBotIDs: []string{"secret-bot"},
		Query:          "缓存",
	})
	if err != nil || len(resShort.Items) == 0 {
		t.Fatalf("expected short-CJK LIKE fallback match for '缓存', got %+v err=%v", resShort, err)
	}
	for _, it := range resShort.Items {
		if it.BotID == "secret-bot" {
			t.Fatalf("excluded bot leaked into search results: %+v", it)
		}
	}
	if resShort.Items[0].ID != cjkShort.Item.ID {
		t.Fatalf("expected %s top hit, got %s", cjkShort.Item.ID, resShort.Items[0].ID)
	}

	resTag, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "dev", Query: "连接池", Tags: []string{"postgres"}})
	if err != nil || len(resTag.Items) != 1 || resTag.Items[0].ID != cjkLong.Item.ID {
		t.Fatalf("expected tag-filtered hit, got %+v err=%v", resTag, err)
	}

	if _, err := st.AppendMessage(state.ChatMessage{
		BotID: "dev", SessionID: "ses_pub", Role: "assistant", Text: "Resolved Kubernetes ingress timeout issue yesterday.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(state.ChatMessage{
		BotID: "secret-bot", SessionID: "ses_priv", Role: "assistant", Text: "Secret Kubernetes ingress credentials discussion.",
	}); err != nil {
		t.Fatal(err)
	}

	resSess, err := ms.Search(ctx, SearchOpts{
		Scope:           ScopeAll,
		ExcludedBotIDs:  []string{"secret-bot"},
		Query:           "Kubernetes ingress",
		IncludeSessions: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	foundPubSess := false
	for _, it := range resSess.Items {
		if it.BotID == "secret-bot" {
			t.Fatalf("private session leaked despite ExcludedBotIDs: %+v", it)
		}
		if it.Origin == OriginSession && it.SourceSession == "ses_pub" {
			foundPubSess = true
		}
	}
	if !foundPubSess {
		t.Fatalf("expected public session hit tagged Origin=session, got %+v", resSess.Items)
	}
}

func TestRecencyDecayExemptionsAndFrequencyBoost(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-240 * 24 * time.Hour)

	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()

	ms.clock = func() time.Time { return oldTime }
	oldEp, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops", Kind: KindEpisode,
		Title: "Deployment checklist run", Text: "Deployment checklist verification note for cluster.",
	})
	if err != nil {
		t.Fatal(err)
	}
	oldRule, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "ops", Kind: KindRule,
		Title: "Deployment checklist rule", Text: "Deployment checklist verification rule for cluster.",
	})
	if err != nil {
		t.Fatal(err)
	}

	ms.clock = func() time.Time { return now }
	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "ops", Query: "Deployment checklist verification"})
	if err != nil || len(res.Items) < 2 {
		t.Fatalf("expected 2 results, got %+v err=%v", res, err)
	}
	if res.Items[0].ID != oldRule.Item.ID {
		t.Fatalf("expected recency-exempt rule (%s) to outrank old episode (%s), got order %s, %s",
			oldRule.Item.ID, oldEp.Item.ID, res.Items[0].ID, res.Items[1].ID)
	}
}

func TestTier1SemanticSearchAndGracefulFallback(t *testing.T) {
	t.Parallel()
	failMode := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		type emb struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		out := make([]emb, len(req.Input))
		for i, text := range req.Input {
			low := strings.ToLower(text)
			switch {
			case strings.Contains(low, "automobile") || strings.Contains(low, "vehicle") || strings.Contains(low, "car"):
				out[i] = emb{Index: i, Embedding: []float32{0.95, 0.05, 0.0}}
			case strings.Contains(low, "kubernetes") || strings.Contains(low, "pod"):
				out[i] = emb{Index: i, Embedding: []float32{0.0, 0.95, 0.05}}
			default:
				out[i] = emb{Index: i, Embedding: []float32{0.0, 0.0, 1.0}}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out})
	}))
	defer srv.Close()

	cfg := Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			APIKey:  "test-secret-emb-key-12345",
			Model:   "mock-embed-v1",
		},
	}
	ms, _, _ := newTestStore(t, cfg)
	ctx := context.Background()

	carDoc, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindFact,
		Title: "Garage Vehicle",
		Text:  "The electric automobile charges overnight in the garage.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindFact,
		Title: "Cluster Runtime",
		Text:  "Kubernetes pod autoscaling triggers at 70 percent CPU.",
	}); err != nil {
		t.Fatal(err)
	}

	embedded, err := ms.SyncEmbeddings(ctx)
	if err != nil || embedded < 2 {
		t.Fatalf("SyncEmbeddings failed: embedded=%d err=%v", embedded, err)
	}

	res, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "car"})
	if err != nil || len(res.Items) == 0 || res.Items[0].ID != carDoc.Item.ID {
		t.Fatalf("expected Tier 1 semantic match %s for 'car', got %+v err=%v", carDoc.Item.ID, res, err)
	}

	status, err := ms.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	statusBytes, _ := json.Marshal(status)
	if strings.Contains(string(statusBytes), "test-secret-emb-key-12345") {
		t.Fatalf("StatusSummary leaked plaintext embedding APIKey: %s", string(statusBytes))
	}
	if !status.Config.SemanticHasKey || status.Semantic == nil || !status.Semantic.Active {
		t.Fatalf("expected active semantic status with SemanticHasKey=true, got %+v", status)
	}

	failMode = true
	resFallback, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Query: "Kubernetes"})
	if err != nil || len(resFallback.Items) == 0 {
		t.Fatalf("expected Tier 0 fallback hit when embedding endpoint fails, got %+v err=%v", resFallback, err)
	}
	if resFallback.Semantic == nil || resFallback.Semantic.Error == "" {
		t.Fatalf("expected semantic error surfaced without failing search: %+v", resFallback.Semantic)
	}
}

func TestSyncEmbeddingsDoesNotBlockConcurrentSearchGetOrPatch(t *testing.T) {
	t.Parallel()
	batchEntered := make(chan struct{})
	releaseBatch := make(chan struct{})
	var enterOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req.Input) > 1 {
			enterOnce.Do(func() { close(batchEntered) })
			<-releaseBatch
		}
		type emb struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		out := make([]emb, len(req.Input))
		for i := range req.Input {
			out[i] = emb{Index: i, Embedding: []float32{0.8, 0.2, 0.0}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out})
	}))
	defer srv.Close()

	ms, st, _ := newTestStore(t, Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			Model:   "mock-slow-embed",
		},
	})
	ctx := context.Background()

	doc1, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "bot1", Kind: KindFact,
		Title: "Alpha Original", Text: "Original body for alpha document.",
	})
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "bot2", Kind: KindFact,
		Title: "Beta Static", Text: "Static beta memory for concurrent read test.",
	})
	if err != nil {
		t.Fatal(err)
	}

	syncDone := make(chan error, 1)
	go func() {
		_, sErr := ms.SyncEmbeddings(ctx)
		syncDone <- sErr
	}()

	select {
	case <-batchEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SyncEmbeddings to enter Embed")
	}

	opDone := make(chan error, 1)
	go func() {
		if _, gErr := ms.Get(ctx, GetOpts{ID: doc2.Item.ID}); gErr != nil {
			opDone <- fmt.Errorf("concurrent Get failed: %w", gErr)
			return
		}
		if res, sErr := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "bot2", Query: "beta"}); sErr != nil || len(res.Items) == 0 {
			opDone <- fmt.Errorf("concurrent Search failed: res=%+v err=%v", res, sErr)
			return
		}
		updated := "Updated body for alpha document while embed was in flight."
		if _, pErr := ms.Patch(ctx, doc1.Item.ID, PatchReq{Text: &updated}); pErr != nil {
			opDone <- fmt.Errorf("concurrent Patch failed: %w", pErr)
			return
		}
		opDone <- nil
	}()

	select {
	case opErr := <-opDone:
		if opErr != nil {
			close(releaseBatch)
			t.Fatal(opErr)
		}
	case <-time.After(2 * time.Second):
		close(releaseBatch)
		t.Fatal("concurrent Get/Search/Patch blocked while SyncEmbeddings was waiting on slow Embed")
	}

	close(releaseBatch)
	select {
	case sErr := <-syncDone:
		if sErr != nil {
			t.Fatalf("SyncEmbeddings failed: %v", sErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SyncEmbeddings to finish")
	}

	var doc2EmbCnt, doc1EmbCnt int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM memory_embeddings e JOIN memory_chunks c ON c.chunk_id = e.chunk_id WHERE c.doc_id = ?`, doc2.Item.ID).Scan(&doc2EmbCnt)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM memory_embeddings e JOIN memory_chunks c ON c.chunk_id = e.chunk_id WHERE c.doc_id = ?`, doc1.Item.ID).Scan(&doc1EmbCnt)
	if doc2EmbCnt != 1 {
		t.Fatalf("expected unchanged doc2 to have 1 embedding, got %d", doc2EmbCnt)
	}
	if doc1EmbCnt != 0 {
		t.Fatalf("expected concurrently mutated doc1 to reject stale embedding write, got %d", doc1EmbCnt)
	}
}

func TestChunkMarkdownSplitsOversizedLinesAndSyncEmbeddingsBatchFallback(t *testing.T) {
	t.Parallel()

	longJSON := `{"payload":"` + strings.Repeat("abcdef0123456789", 220) + `"}`
	jsonChunks := chunkMarkdown("doc_json", longJSON, 1)
	if len(jsonChunks) < 4 {
		t.Fatalf("expected oversized single-line JSON to split into >= 4 chunks, got %d", len(jsonChunks))
	}
	var rebuilt strings.Builder
	for _, ch := range jsonChunks {
		if n := len([]rune(ch.text)); n == 0 || n > 800 {
			t.Fatalf("chunk %s rune len = %d, want 1..800", ch.chunkID, n)
		}
		rebuilt.WriteString(ch.text)
	}
	if rebuilt.String() != longJSON {
		t.Fatalf("split chunks lost content: got len %d want %d", len(rebuilt.String()), len(longJSON))
	}

	longCJK := strings.Repeat("记忆系统分块测试", 320)
	cjkChunks := chunkMarkdown("doc_cjk", longCJK, 1)
	if len(cjkChunks) < 4 {
		t.Fatalf("expected oversized single-line CJK to split into >= 4 chunks, got %d", len(cjkChunks))
	}
	for _, ch := range cjkChunks {
		if n := len([]rune(ch.text)); n == 0 || n > 800 {
			t.Fatalf("CJK chunk %s rune len = %d, want 1..800", ch.chunkID, n)
		}
	}

	longHeading := "# " + strings.Repeat("H", 2000)
	headChunks := chunkMarkdown("doc_head", longHeading, 1)
	if len(headChunks) < 3 {
		t.Fatalf("expected oversized heading line to split into >= 3 chunks, got %d", len(headChunks))
	}
	for _, ch := range headChunks {
		if n := len([]rune(ch.text)); n == 0 || n > 800 {
			t.Fatalf("heading chunk %s rune len = %d, want 1..800", ch.chunkID, n)
		}
		if len([]rune(ch.heading)) > 200 {
			t.Fatalf("expected heading metadata capped <= 200 runes, got %d", len([]rune(ch.heading)))
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, in := range req.Input {
			if strings.Contains(in, "POISON_CHUNK") {
				http.Error(w, "token limit exceeded", http.StatusBadRequest)
				return
			}
		}
		type emb struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		out := make([]emb, len(req.Input))
		for i := range req.Input {
			out[i] = emb{Index: i, Embedding: []float32{0.3, 0.7, 0.1}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": out})
	}))
	defer srv.Close()

	ms, st, _ := newTestStore(t, Config{
		Semantic: EmbeddingConfig{
			Enabled: true,
			BaseURL: srv.URL,
			Model:   "mock-fallback-v1",
		},
	})
	ctx := context.Background()

	const totalDocs = 35
	for i := 0; i < totalDocs; i++ {
		body := fmt.Sprintf("Valid memory item number %02d for batch fallback testing.", i)
		if i == 1 {
			body = "POISON_CHUNK triggers HTTP 400 from embedding backend."
		}
		if _, err := ms.Save(ctx, SaveReq{
			Scope: ScopeGlobal, Kind: KindFact,
			Title: fmt.Sprintf("Item %02d", i),
			Text:  body,
		}); err != nil {
			t.Fatal(err)
		}
	}

	embedded, err := ms.SyncEmbeddings(ctx)
	if err == nil {
		t.Fatal("expected SyncEmbeddings to report error from the single poisoned chunk")
	}
	if embedded != totalDocs-1 {
		t.Fatalf("expected %d healthy chunks embedded across both batches despite 1 poisoned chunk, got %d", totalDocs-1, embedded)
	}
	if dbEmbs := fmtDocCountQuery(st.DB(), ctx, "memory_embeddings"); dbEmbs != totalDocs-1 {
		t.Fatalf("expected %d embeddings persisted in SQLite, got %d", totalDocs-1, dbEmbs)
	}
}
