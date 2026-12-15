package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type dreamHTTPTestHarness struct{}

func (dreamHTTPTestHarness) Kind() string                             { return "dreamhttp" }
func (dreamHTTPTestHarness) Label() string                            { return "DreamHTTP" }
func (dreamHTTPTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (dreamHTTPTestHarness) Close()                                   {}
func (dreamHTTPTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: `{"summary":"http dream ok","operations":[{"action":"NOOP"}]}`}, nil
}
func TestHTTPMemoryEndpointsAndSettingsRedaction(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	rawCfg := `{
  "memory": {
    "coexistence": "auto",
    "embedding": {
      "enabled": true,
      "baseUrl": "https://api.example.com/v1",
      "apiKey": "${HTTP_TEST_EMBED_KEY}",
      "model": "text-embedding-3-small"
    }
  },
  "bots": [
    {"id": "a", "name": "Private A", "harness": "dreamhttp", "privateSessions": true},
    {"id": "b", "name": "Public B", "harness": "dreamhttp"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(rawCfg), 0o600))
	t.Setenv("HTTP_TEST_EMBED_KEY", "sk-http-real-secret-999")
	cfg, _ := tbVal2(config.Load(tmp, cfgPath))(t)
	store, reg := tbVal(state.NewStore(cfg.StateFile))(t), harness.NewRegistry()
	reg.Register(dreamHTTPTestHarness{})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if secRec := do(http.MethodPost, "/api/memory", `{"scope":"bot","botId":"a","text":"my key is ghp_1234567890abcdefghijklmnopqrstuvwxyz"}`); secRec.Code != http.StatusBadRequest || !strings.Contains(secRec.Body.String(), `"secret_detected"`) {
		t.Fatalf("expected 400 secret_detected, got %d %s", secRec.Code, secRec.Body.String())
	}
	save1 := do(http.MethodPost, "/api/memory", `{"scope":"bot","botId":"a","kind":"rule","title":"Deploy rule","text":"Run tests before deploy","tags":["ops","ci"],"pin":true}`)
	tbLazyF(t, save1.Code != http.StatusOK, "POST /api/memory failed: %d %s", func() []any { return []any{save1.Code, save1.Body.String()} })
	var saved1 struct {
		OK   bool   `json:"ok"`
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	_ = json.Unmarshal(save1.Body.Bytes(), &saved1)
	tbLazyF(t, !saved1.OK || saved1.ID == "" || saved1.Path == "", "unexpected save1 response: %s", func() []any { return []any{save1.Body.String()} })
	save2 := do(http.MethodPost, "/api/memory", `{"scope":"bot","botId":"a","kind":"rule","title":"Deploy rule v2","text":"Run full race tests before deploy","supersedes":"`+saved1.ID+`"}`)
	tbLazyF(t, save2.Code != http.StatusOK, "POST /api/memory supersedes failed: %d %s", func() []any { return []any{save2.Code, save2.Body.String()} })
	var saved2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(save2.Body.Bytes(), &saved2)
	if getOld := do(http.MethodGet, "/api/memory/"+saved1.ID, ""); getOld.Code != http.StatusOK || !strings.Contains(getOld.Body.String(), `"status":"superseded"`) {
		t.Fatalf("expected superseded status on old item: %d %s", getOld.Code, getOld.Body.String())
	}
	if forbGet := do(http.MethodGet, "/api/memory/"+saved2.ID+"?callerBotId=b", ""); forbGet.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for caller b reading private bot a, got %d %s", forbGet.Code, forbGet.Body.String())
	}
	if forbSearch := do(http.MethodGet, "/api/memory?scope=bot&botId=a&callerBotId=b", ""); forbSearch.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for caller b searching private bot a, got %d %s", forbSearch.Code, forbSearch.Body.String())
	}
	if patchRec := do(http.MethodPatch, "/api/memory/"+saved2.ID, `{"title":"Deploy rule final","pin":true}`); patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), "Deploy rule final") {
		t.Fatalf("PATCH /api/memory/{id} failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	if searchRec := do(http.MethodGet, "/api/memory?scope=bot&botId=a&query=race&compact=1", ""); searchRec.Code != http.StatusOK || !strings.Contains(searchRec.Body.String(), `"backend":"pebble"`) || !strings.Contains(searchRec.Body.String(), saved2.ID) {
		t.Fatalf("GET /api/memory search failed: %d %s", searchRec.Code, searchRec.Body.String())
	}
	if putIdx := do(http.MethodPut, "/api/memory/index", `{"scope":"global","content":"# Global\n- Line 2\n- Line 3\n"}`); putIdx.Code != http.StatusOK || !strings.Contains(putIdx.Body.String(), `"lines":3`) || !strings.Contains(putIdx.Body.String(), `"content":`) {
		t.Fatalf("PUT /api/memory/index failed: %d %s", putIdx.Code, putIdx.Body.String())
	}
	if getIdx := do(http.MethodGet, "/api/memory/index?scope=global", ""); getIdx.Code != http.StatusOK || !strings.Contains(getIdx.Body.String(), "Line 2") {
		t.Fatalf("GET /api/memory/index failed: %d %s", getIdx.Code, getIdx.Body.String())
	}
	if sliceRec := do(http.MethodGet, "/api/memory/_?path=_shared/memory/MEMORY.md&startLine=2&endLine=2", ""); sliceRec.Code != http.StatusOK || !strings.Contains(sliceRec.Body.String(), "Line 2") || strings.Contains(sliceRec.Body.String(), "Line 3") {
		t.Fatalf("GET /api/memory/_ line slice failed: %d %s", sliceRec.Code, sliceRec.Body.String())
	}
	if stRec := do(http.MethodGet, "/api/memory/status", ""); stRec.Code != http.StatusOK || strings.Contains(stRec.Body.String(), "sk-http-real-secret-999") || !strings.Contains(stRec.Body.String(), `"backend":"pebble"`) || !strings.Contains(stRec.Body.String(), `"hasApiKey":true`) {
		t.Fatalf("GET /api/memory/status failed or leaked secret: %d %s", stRec.Code, stRec.Body.String())
	}
	if setRec := do(http.MethodGet, "/api/settings", ""); setRec.Code != http.StatusOK || strings.Contains(setRec.Body.String(), "sk-http-real-secret-999") || !strings.Contains(setRec.Body.String(), `"memory":`) {
		t.Fatalf("GET /api/settings failed or leaked secret: %d %s", setRec.Code, setRec.Body.String())
	}
	if putSet := do(http.MethodPut, "/api/settings", `{"memory":{"coexistence":"isolated","dream":{"dailyAt":"04:30"},"embedding":{"enabled":true,"apiKey":"***"}}}`); putSet.Code != http.StatusOK || !strings.Contains(putSet.Body.String(), `"coexistence":"isolated"`) || !strings.Contains(putSet.Body.String(), `"dailyAt":"04:30"`) {
		t.Fatalf("PUT /api/settings memory failed: %d %s", putSet.Code, putSet.Body.String())
	}
	diskCfg, _ := os.ReadFile(cfgPath)
	tbFailIf(t, strings.Contains(string(diskCfg), "sk-http-real-secret-999") || !strings.Contains(string(diskCfg), "${HTTP_TEST_EMBED_KEY}"), "expected ${HTTP_TEST_EMBED_KEY} preserved on disk:\n%s", string(diskCfg))
	if dreamRec := do(http.MethodPost, "/api/memory/dream", `{"botId":"a"}`); dreamRec.Code != http.StatusOK || !strings.Contains(dreamRec.Body.String(), `"http dream ok"`) {
		t.Fatalf("POST /api/memory/dream failed: %d %s", dreamRec.Code, dreamRec.Body.String())
	}
	if forbSt := do(http.MethodGet, "/api/memory/status?botId=a&callerBotId=b", ""); forbSt.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for caller b fetching private bot a status, got %d %s", forbSt.Code, forbSt.Body.String())
	}
	if filtSt := do(http.MethodGet, "/api/memory/status?callerBotId=b", ""); filtSt.Code != http.StatusOK || strings.Contains(filtSt.Body.String(), "http dream ok") || strings.Contains(filtSt.Body.String(), `"botId":"a"`) {
		t.Fatalf("private bot a dream leaked into unfiltered status for caller b: %d %s", filtSt.Code, filtSt.Body.String())
	}
	if reindexRec := do(http.MethodPost, "/api/memory/reindex", `{}`); reindexRec.Code != http.StatusOK || !strings.Contains(reindexRec.Body.String(), `"docsIndexed":`) || !strings.Contains(reindexRec.Body.String(), `"chunksIndexed":`) {
		t.Fatalf("POST /api/memory/reindex failed: %d %s", reindexRec.Code, reindexRec.Body.String())
	}
	if impRec := do(http.MethodPost, "/api/memory/import/magpie", `{"mode":"bots_only","botId":"a"}`); impRec.Code != http.StatusOK || !strings.Contains(impRec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /api/memory/import/magpie failed: %d %s", impRec.Code, impRec.Body.String())
	}
	if delRec := do(http.MethodDelete, "/api/memory/"+saved2.ID+"?dismiss=1&reason=done", ""); delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), `"dismissed":true`) {
		t.Fatalf("DELETE /api/memory/{id} failed: %d %s", delRec.Code, delRec.Body.String())
	}
	if leRec := do(http.MethodGet, "/api/memory/local-embed", ""); leRec.Code != http.StatusOK || !strings.Contains(leRec.Body.String(), "embeddinggemma-300m") || !strings.Contains(leRec.Body.String(), "qwen3-embedding-0.6b") {
		t.Fatalf("GET /api/memory/local-embed unexpected: %d %s", leRec.Code, leRec.Body.String())
	}
	if badInstall := do(http.MethodPost, "/api/memory/local-embed/install", `{"modelId":"no-such-model"}`); badInstall.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown local embed model, got %d %s", badInstall.Code, badInstall.Body.String())
	}
	if stopRec := do(http.MethodPost, "/api/memory/local-embed/stop", `{}`); stopRec.Code != http.StatusOK {
		t.Fatalf("POST /api/memory/local-embed/stop failed: %d %s", stopRec.Code, stopRec.Body.String())
	}
	if cancelRec := do(http.MethodPost, "/api/memory/local-embed/cancel", `{}`); cancelRec.Code != http.StatusOK {
		t.Fatalf("POST /api/memory/local-embed/cancel failed: %d %s", cancelRec.Code, cancelRec.Body.String())
	}
}
