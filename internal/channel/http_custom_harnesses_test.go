package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPCustomHarnessesLifecycleAndSync(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	fakeBin := filepath.Join(tmp, "my-custom-acp")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	type settingsResp struct {
		CustomHarnesses []config.CustomHarnessConfig `json:"customHarnesses"`
		Harnesses       []hub.HarnessInfo            `json:"harnesses"`
	}

	// 1. PUT reserved built-in ID must fail with 400.
	badBody, _ := json.Marshal(map[string]any{
		"customHarnesses": []config.CustomHarnessConfig{
			{ID: "copilot", Command: fakeBin},
		},
	})
	badReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(badBody))
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for reserved ID, got %d %s", badRec.Code, badRec.Body.String())
	}

	// 2. PUT valid custom harness adds it live to Hub, Registry, config.json, and GET /api/settings.
	addBody, _ := json.Marshal(map[string]any{
		"customHarnesses": []config.CustomHarnessConfig{
			{
				ID:            "my-acp",
				Label:         "My Custom ACP",
				Command:       fakeBin,
				Args:          []string{"--acp"},
				DefaultModels: []string{"custom-m1"},
				Summary:       "Local ACP agent",
			},
		},
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader(addBody))
	putReq.Host = "127.0.0.1:3789"
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/settings add failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var res settingsResp
	tbMust(t, json.Unmarshal(putRec.Body.Bytes(), &res))
	if len(res.CustomHarnesses) != 1 || res.CustomHarnesses[0].ID != "my-acp" {
		t.Fatalf("customHarnesses = %+v", res.CustomHarnesses)
	}
	var found *hub.HarnessInfo
	for i := range res.Harnesses {
		if res.Harnesses[i].ID == "my-acp" {
			found = &res.Harnesses[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("my-acp missing from harnesses list")
	}
	if !found.Custom || found.Category != "custom" || !found.Installed || found.AuthStatus != "ready" {
		t.Fatalf("unexpected custom HarnessInfo: %+v", *found)
	}

	// Verify persisted on disk.
	reloaded, _ := tbVal2(config.Load(tmp, ""))(t)
	if len(reloaded.CustomHarnesses) != 1 || reloaded.CustomHarnesses[0].ID != "my-acp" {
		t.Fatalf("expected customHarnesses persisted to config.json, got %+v", reloaded.CustomHarnesses)
	}

	// 3. GET /api/settings reflects it.
	getReq := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	getReq.Host = "127.0.0.1:3789"
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings failed: %d %s", getRec.Code, getRec.Body.String())
	}
	res = settingsResp{}
	tbMust(t, json.Unmarshal(getRec.Body.Bytes(), &res))
	if len(res.CustomHarnesses) != 1 || res.CustomHarnesses[0].ID != "my-acp" {
		t.Fatalf("GET customHarnesses = %+v", res.CustomHarnesses)
	}

	// 4. Remote mesh portable sync updates custom harnesses live into Registry.
	syncedList := []config.CustomHarnessConfig{
		{ID: "synced-acp", Label: "Synced ACP", Command: fakeBin, Args: []string{"acp"}},
	}
	applyRes, _, err := h.ApplyPortableBundleWithOptions(config.PortableBundle{
		Version:                  1,
		SettingsOnly:             true,
		CustomHarnesses:          &syncedList,
		CustomHarnessesUpdatedAt: "2099-01-01T00:00:00Z",
	}, config.PortableApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyPortableBundleWithOptions error: %v", err)
	}
	if !applyRes.Changed {
		t.Fatalf("expected portable sync Changed=true")
	}
	if _, err := reg.Get("synced-acp"); err != nil {
		t.Fatalf("expected synced-acp registered live in Registry after portable sync: %v", err)
	}
	if _, err := reg.Get("my-acp"); err == nil {
		t.Fatalf("expected my-acp removed from Registry after portable sync")
	}

	// 5. PUT empty list removes all custom harnesses.
	clearReq := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"customHarnesses":[]}`))
	clearReq.Host = "127.0.0.1:3789"
	clearRec := httptest.NewRecorder()
	mux.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("PUT clear customHarnesses failed: %d %s", clearRec.Code, clearRec.Body.String())
	}
	if _, err := reg.Get("synced-acp"); err == nil {
		t.Fatalf("expected synced-acp removed after clear")
	}
}
