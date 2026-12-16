package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMessageNextStepEndpoint(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	ws, sharedDir := filepath.Join(tmp, "workspaces", "ops"), filepath.Join(tmp, "workspaces", "_shared")
	for _, d := range []string{ws, sharedDir} {
		tbMust(t, os.MkdirAll(d, 0o755))
	}
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	fh, reg := &httpCardFakeHarness{kind: "agy", models: []string{"gemini-pro"}}, harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      sharedDir,
		StateFile:      filepath.Join(tmp, "sessions.json"),
		MessagesDir:    filepath.Join(tmp, "messages"),
		ConfigPath:     filepath.Join(tmp, "bots.json"),
		DefaultHarness: "agy",
		DefaultModel:   "gemini-pro",
		Bots:           []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: ws, Harness: "agy", Model: "gemini-pro"}},
	}
	tbMust(t, tbDrop1(config.SaveLocal(cfg)))
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"})
	defer srv.Shutdown(t.Context())

	scopedOps := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "main"})
	doReq := func(path, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	saved, err := store.AppendMessage(state.ChatMessage{
		BotID: "ops",
		Role:  "assistant",
		Text:  "Ready to proceed.",
		NextSteps: &state.NextStepCard{
			Title: "Next step",
			Options: []state.NextStepOption{
				{ID: "a", Label: "Deploy staging", Prompt: "Deploy to staging", Style: "primary"},
				{ID: "b", Label: "Run smoke test", Prompt: "Run smoke test", Style: "secondary"},
			},
		},
	})
	tbMust(t, err)

	// Scoped token must be rejected with 403.
	if rec := doReq("/api/messages/"+saved.ID+"/next-step", `{"optionId":"a"}`, "Bearer "+scopedOps); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for scoped token, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Missing message -> 404.
	if rec := doReq("/api/messages/msg_missing/next-step", `{"optionId":"a"}`, "Bearer admin-secret"); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing message, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Invalid option -> 400.
	if rec := doReq("/api/messages/"+saved.ID+"/next-step", `{"optionId":"z"}`, "Bearer admin-secret"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid option, got %d body=%s", rec.Code, rec.Body.String())
	}
	// Valid selection -> 200.
	rec := doReq("/api/messages/"+saved.ID+"/next-step", `{"optionId":"a","source":"web"}`, "Bearer admin-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Message state.ChatMessage `json:"message"`
		WokeBot bool              `json:"wokeBot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.WokeBot || resp.Message.NextSteps == nil || resp.Message.NextSteps.SelectedOptionID != "a" || resp.Message.NextSteps.SelectedLabel != "Deploy staging" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	// Double-click -> 409.
	if dup := doReq("/api/messages/"+saved.ID+"/next-step", `{"optionId":"b"}`, "Bearer admin-secret"); dup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on double-click, got %d body=%s", dup.Code, dup.Body.String())
	}
}
