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
	"path/filepath"
	"testing"
	"time"
)

func TestSecretsHTTPAndAuthBoundaries(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())
	mux, cuToken, req := s.srv.Handler, h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops", Role: "computer_use", DeviceID: "local"}), httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bots/ops/secrets", bytes.NewBufferString(`{"label":"Bad ref","delivery":"secretRef"}`))
	req.Header.Set("Authorization", "Bearer "+cuToken)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	tbLazyF(t, w.Code != http.StatusBadRequest, "expected computer_use delivery=secretRef rejected with 400, got %d: %s", func() []any { return []any{w.Code, w.Body.String()} })
	reqCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bots/ops/secrets", bytes.NewBufferString(`{"label":"Portal Login","preset":"website_login","url":"https://portal.example.com/login"}`))
		r.Header.Set("Authorization", "Bearer "+cuToken)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		reqCh <- rec
	}()
	var secID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/secrets?botId=ops", nil)
		r.Header.Set("Authorization", "Bearer admin-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		var body struct {
			Items []hub.PendingSecretRequest `json:"items"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &body) == nil && len(body.Items) == 1 {
			secID = body.Items[0].ID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailNowIf(t, secID == "", "expected pending secret via GET /api/secrets")
	rForbidden := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+secID+"/respond", bytes.NewBufferString(`{"action":"submit","value":"injected"}`))
	rForbidden.Header.Set("Authorization", "Bearer "+cuToken)
	wForbidden := httptest.NewRecorder()
	mux.ServeHTTP(wForbidden, rForbidden)
	tbLazyF(t, wForbidden.Code != http.StatusForbidden, "expected scoped token respond rejected with 403, got %d: %s", func() []any { return []any{wForbidden.Code, wForbidden.Body.String()} })
	rOK := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/secrets/"+secID+"/respond", bytes.NewBufferString(`{"action":"submit","value":"real-pass-99"}`))
	rOK.Header.Set("Authorization", "Bearer admin-tok")
	wOK := httptest.NewRecorder()
	mux.ServeHTTP(wOK, rOK)
	tbLazyF(t, wOK.Code != http.StatusOK, "expected admin respond 200, got %d: %s", func() []any { return []any{wOK.Code, wOK.Body.String()} })
	resRec := <-reqCh
	tbLazyF(t, resRec.Code != http.StatusOK, "expected POST /api/bots/ops/secrets 200, got %d: %s", func() []any { return []any{resRec.Code, resRec.Body.String()} })
	var result hub.SecretRequestResult
	tbMustf(t, json.Unmarshal(resRec.Body.Bytes(), &result), "decode result: %v")
	tbFailIf(t, result.Status != hub.SecretStatusSaved || result.File == "", "unexpected secret result: %+v", result)
	rRevoke := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1/api/secrets/"+result.SecretID, nil)
	rRevoke.Header.Set("Authorization", "Bearer "+cuToken)
	wRevoke := httptest.NewRecorder()
	mux.ServeHTTP(wRevoke, rRevoke)
	tbLazyF(t, wRevoke.Code != http.StatusOK, "expected computer_use revoke 200, got %d: %s", func() []any { return []any{wRevoke.Code, wRevoke.Body.String()} })
}
