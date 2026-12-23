package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPConfigSnapshotsEndpointsAndAuth(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		ConfigPath:     filepath.Join(dir, "bots.json"),
		PrimaryBotID:   "pebble",
		DefaultHarness: "agy",
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     3789,
			APIToken: "master-tok",
		},
		ConfigHistory: &config.ConfigHistoryConfig{
			Enabled: &enabled,
			RepoDir: filepath.Join(dir, "history"),
		},
		Bots: []config.BotConfig{
			{ID: "pebble", Name: "Pebble", Harness: "agy", Workspace: filepath.Join(dir, "ws", "pebble")},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatalf("SaveLocal: %v", err)
	}
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer store.Close()

	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	h.FlushConfigSnapshots(t.Context())

	doReq := func(method, target, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// Admin can list snapshots.
	rec := doReq(http.MethodGet, "/api/config/snapshots?limit=10", "master-tok", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/config/snapshots = %d (%s)", rec.Code, rec.Body.String())
	}
	var listResp hub.ConfigSnapshotStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if !listResp.Enabled || len(listResp.Items) == 0 {
		t.Fatalf("expected enabled snapshots with bootstrap commit, got %+v", listResp)
	}
	rev := listResp.Items[0].Rev

	// Diff against HEAD should succeed with no changes.
	rec = doReq(http.MethodGet, "/api/config/snapshots/"+rev+"/diff", "master-tok", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET diff = %d (%s)", rec.Code, rec.Body.String())
	}
	var diffResp hub.ConfigSnapshotDiff
	if err := json.Unmarshal(rec.Body.Bytes(), &diffResp); err != nil {
		t.Fatalf("decode diff response: %v", err)
	}
	if diffResp.HasChanges {
		t.Fatalf("expected no changes vs HEAD, got %+v", diffResp)
	}

	// Dry-run rollback should succeed.
	rec = doReq(http.MethodPost, "/api/config/snapshots/"+rev+"/rollback", "master-tok", `{"dryRun":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST rollback dryRun = %d (%s)", rec.Code, rec.Body.String())
	}

	// Sub-task scoped token must be denied.
	subTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "pebble", TaskID: "tsk_1", IsChief: true})
	rec = doReq(http.MethodGet, "/api/config/snapshots", subTok, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("sub-task GET /api/config/snapshots = %d (%s), want 403", rec.Code, rec.Body.String())
	}
}
