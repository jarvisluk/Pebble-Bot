package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHTTPDreamBackfillAndGlobalRuleCardActions(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()

	wsDir := filepath.Join(tmp, "workspaces")
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(wsDir, "_shared"),
		Bots: []config.BotConfig{
			{ID: "dev", Name: "Dev", Harness: "dreamhttp", ProjectTarget: "pebble", Workspace: filepath.Join(wsDir, "dev")},
		},
		Projects: []project.ProjectConfig{{ID: "pebble"}},
	}
	reg := harness.NewRegistry()
	reg.Register(dreamHTTPTestHarness{})
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler
	doPost := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	ctx := context.Background()

	// Seed a candidate global rule and an active global rule for revert/demote tests.
	highConf := 0.90
	_, err = h.Memory().Save(ctx, memory.SaveReq{
		Scope: memory.ScopeGlobal, Kind: memory.KindRule, Status: memory.StatusCandidate,
		Title: "HTTP Candidate Rule", Text: "Promote on candidate cleanup.",
		Confidence: &highConf, SourceAuthor: memory.AuthorDream, EvidenceBots: []string{"dev"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. POST /api/memory/dream with days=14, clearCandidates=true, dryRun=true.
	rec := doPost("/api/memory/dream", `{"days":14,"clearCandidates":true,"dryRun":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/memory/dream dryRun status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dryResp struct {
		OK               bool `json:"ok"`
		DryRun           bool `json:"dryRun"`
		CandidateCleanup struct {
			Promoted int `json:"promoted"`
		} `json:"candidateCleanup"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dryResp); err != nil {
		t.Fatalf("unmarshal dryRun response: %v", err)
	}
	if !dryResp.OK || !dryResp.DryRun || dryResp.CandidateCleanup.Promoted != 1 {
		t.Fatalf("unexpected dryRun response: %+v", dryResp)
	}

	// 2. POST /api/memory/dream real cleanup + flushNotices -> delivers morning card.
	rec2 := doPost("/api/memory/dream", `{"days":14,"clearCandidates":true,"flushNotices":true}`)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /api/memory/dream real status=%d body=%s", rec2.Code, rec2.Body.String())
	}

	msgs, err := st.ListMessages("dev", 10)
	if err != nil {
		t.Fatal(err)
	}
	var card *state.ChatCard
	for _, m := range msgs {
		if m.Role == "card" && m.Card != nil && m.Card.Code == hub.CardCodeDreamGlobalRule {
			card = m.Card
		}
	}
	if card == nil || len(card.Items) != 1 {
		t.Fatalf("expected flushed per-item dream_global_rule card in dev chat, got msgs=%+v", msgs)
	}

	// 3. Respond to card via HTTP POST /api/cards/{id}/respond with itemId + actionId=demote -> migrates to project pebble!
	respRec := doPost("/api/cards/"+card.ID+"/respond", `{"itemId":"`+card.Items[0].ID+`","actionId":"demote"}`)
	if respRec.Code != http.StatusOK {
		t.Fatalf("POST /api/cards/%s/respond status=%d body=%s", card.ID, respRec.Code, respRec.Body.String())
	}

	projItems, err := h.Memory().Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "pebble", Status: memory.StatusActive, Query: "HTTP Candidate Rule"})
	if err != nil || len(projItems.Items) != 1 {
		t.Fatalf("expected demoted rule in project pebble, got %+v err=%v", projItems, err)
	}
	globItems, err := h.Memory().Search(ctx, memory.SearchOpts{Scope: memory.ScopeGlobal, Status: memory.StatusActive, Query: "HTTP Candidate Rule"})
	if err != nil || len(globItems.Items) != 0 {
		t.Fatalf("expected global copy removed after demote, got %+v err=%v", globItems, err)
	}
}
