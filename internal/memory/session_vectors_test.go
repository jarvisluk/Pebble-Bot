package memory

import (
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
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
