package channel

import (
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopTargetsMachinesControlAndGridWS(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{"priority":10,"peers":[{"id":"mac-mini","label":"Mac mini","url":"http://127.0.0.1:19999","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux, req := srv.srv.Handler, httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/desktop/targets = %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var dirResp struct {
		ClusterActiveHostID string           `json:"clusterActiveHostId"`
		Machines            []map[string]any `json:"machines"`
		Targets             []map[string]any `json:"targets"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &dirResp))
	tbFailIf(t, dirResp.ClusterActiveHostID == "" || len(dirResp.Machines) < 2, "expected active host + peer host in machines[], got %+v", dirResp)
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	if r1 := doJSON(http.MethodPost, "/api/desktop/control/claim", `{"target":"local","clientId":"c1","clientName":"MacBook"}`); r1.Code != http.StatusOK {
		t.Fatalf("claim c1 = %d: %s", r1.Code, r1.Body.String())
	}
	if r2 := doJSON(http.MethodPost, "/api/desktop/control/claim", `{"target":"local","clientId":"c2","clientName":"iPad"}`); r2.Code != http.StatusConflict || !strings.Contains(r2.Body.String(), `"control_held"`) {
		t.Fatalf("expected 409 control_held for c2, got %d: %s", r2.Code, r2.Body.String())
	}
	if r3 := doJSON(http.MethodPost, "/api/desktop/control/claim", `{"target":"local","clientId":"c2","clientName":"iPad","force":true}`); r3.Code != http.StatusOK {
		t.Fatalf("force claim c2 = %d: %s", r3.Code, r3.Body.String())
	}
	if r4 := doJSON(http.MethodPost, "/api/desktop/control/release", `{"target":"local","clientId":"c2"}`); r4.Code != http.StatusOK {
		t.Fatalf("release c2 = %d: %s", r4.Code, r4.Body.String())
	}
	ts := httptest.NewServer(mux)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/grid/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _ := tbVal2(websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer tok"}}}))(t, "dial grid ws: %v")
	defer conn.CloseNow()
	tbMustf(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"subscribe","targets":["local"],"maxDim":480,"maxFps":1}`)), "write subscribe: %v")
	_, msg := tbVal2(conn.Read(ctx))(t, "read subscribed ack: %v")
	tbFailIf(t, !strings.Contains(string(msg), `"subscribed"`), "expected subscribed ack, got %s", string(msg))
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"pause"}`))
	_ = conn.Close(websocket.StatusNormalClosure, "done")
}
func TestClusterStatusReorderRemoveAndSyncConflicts(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{"priority":10,"peers":[{"id":"mac-mini","label":"Mac mini","url":"http://127.0.0.1:19999","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux := srv.srv.Handler
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	if stRec := doReq(http.MethodGet, "/api/cluster/status", ""); stRec.Code != http.StatusOK || !strings.Contains(stRec.Body.String(), `"Mac mini"`) {
		t.Fatalf("GET /api/cluster/status = %d: %s", stRec.Code, stRec.Body.String())
	}
	if roRec := doReq(http.MethodPost, "/api/cluster/hosts/reorder", `{"hostIds":["mac-mini","`+h.HostID()+`"]}`); roRec.Code != http.StatusOK {
		t.Fatalf("reorder = %d: %s", roRec.Code, roRec.Body.String())
	}
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return ErrOwnerAuthCancelled })
	if rmFail := doReq(http.MethodPost, "/api/cluster/hosts/remove", `{"hostId":"mac-mini","confirmLocalAuth":true}`); rmFail.Code != http.StatusForbidden || !strings.Contains(rmFail.Body.String(), `"owner_auth_cancelled"`) {
		t.Fatalf("expected 403 owner_auth_cancelled even when confirmLocalAuth=true, got %d: %s", rmFail.Code, rmFail.Body.String())
	}
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	if rmOK := doReq(http.MethodPost, "/api/cluster/hosts/remove", `{"hostId":"mac-mini"}`); rmOK.Code != http.StatusOK {
		t.Fatalf("remove with verified owner auth = %d: %s", rmOK.Code, rmOK.Body.String())
	}
	wsDir := filepath.Join(h.Config().ProjectRoot, "workspaces", "ops")
	_ = os.MkdirAll(wsDir, 0o755)
	_ = os.WriteFile(filepath.Join(wsDir, "plan.md"), []byte("local version"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "plan.conflict-mac-mini.md"), []byte("remote version"), 0o644)
	rec, err := h.Store().RecordSyncConflict(state.SyncConflict{Path: "workspaces/ops/plan.md", LocalHost: h.HostID(), RemoteHost: "mac-mini", WinnerSHA: "aaa", ConflictSHA: "bbb", ConflictPath: "workspaces/ops/plan.conflict-mac-mini.md"})
	tbMust(t, err)
	if listRec := doReq(http.MethodGet, "/api/sync/conflicts?diff=1", ""); listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "remote version") {
		t.Fatalf("GET /api/sync/conflicts = %d: %s", listRec.Code, listRec.Body.String())
	}
	if resRec := doReq(http.MethodPost, "/api/sync/conflicts/"+rec.ConflictID+"/resolve", `{"action":"keep_conflict"}`); resRec.Code != http.StatusOK {
		t.Fatalf("resolve conflict = %d: %s", resRec.Code, resRec.Body.String())
	}
	gotBytes, err := os.ReadFile(filepath.Join(wsDir, "plan.md"))
	tbFailIf(t, err != nil || string(gotBytes) != "remote version", "expected plan.md overwritten with remote version, got %q err=%v", string(gotBytes), err)
	if _, err := os.Stat(filepath.Join(wsDir, "plan.conflict-mac-mini.md")); !os.IsNotExist(err) {
		t.Fatalf("expected conflict copy deleted after keep_conflict")
	}
}
func TestDesktopViewerFocusAPI(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{
		"http":{"apiToken":"tok"},
		"bots":[{"id":"alpha","name":"Alpha"},{"id":"beta","name":"Beta"}]
	}`)
	mux := srv.srv.Handler
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	if rec := doReq(http.MethodGet, "/api/desktop/viewer?botId=alpha", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"viewerFocus":null`) {
		t.Fatalf("initial viewer focus = %d: %s", rec.Code, rec.Body.String())
	}
	if set1 := doReq(http.MethodPost, "/api/desktop/viewer", `{"clientId":"c1","botId":"alpha","mode":"single","target":"host:macbook-air","name":"MacBook Air"}`); set1.Code != http.StatusOK || !strings.Contains(set1.Body.String(), `"target":"host:macbook-air"`) {
		t.Fatalf("set viewer focus = %d: %s", set1.Code, set1.Body.String())
	}
	if set2 := doReq(http.MethodPost, "/api/desktop/viewer", `{"clientId":"c2","botId":"beta","mode":"grid","targets":["local","host:macbook-air"]}`); set2.Code != http.StatusOK || !strings.Contains(set2.Body.String(), `"mode":"grid"`) {
		t.Fatalf("set grid viewer focus = %d: %s", set2.Code, set2.Body.String())
	}
	if alphaRec := doReq(http.MethodGet, "/api/desktop/targets?botId=alpha", ""); alphaRec.Code != http.StatusOK || !strings.Contains(alphaRec.Body.String(), `"target":"host:macbook-air"`) {
		t.Fatalf("targets?botId=alpha = %d: %s", alphaRec.Code, alphaRec.Body.String())
	}
	if betaRec := doReq(http.MethodGet, "/api/desktop/viewer?botId=beta", ""); betaRec.Code != http.StatusOK || !strings.Contains(betaRec.Body.String(), `"mode":"grid"`) {
		t.Fatalf("viewer?botId=beta = %d: %s", betaRec.Code, betaRec.Body.String())
	}
	_ = doReq(http.MethodPost, "/api/desktop/viewer", `{"clientId":"c1","clear":true}`)
	_ = doReq(http.MethodPost, "/api/desktop/viewer", `{"clientId":"c2","clear":true}`)
	if cleared := doReq(http.MethodGet, "/api/desktop/viewer?botId=alpha", ""); cleared.Code != http.StatusOK || !strings.Contains(cleared.Body.String(), `"viewerFocus":null`) {
		t.Fatalf("expected cleared viewer focus null, got %d: %s", cleared.Code, cleared.Body.String())
	}
}
