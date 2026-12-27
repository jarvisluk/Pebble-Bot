package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

type stubModelsHarness struct {
	kind   string
	models []string
}

func (s stubModelsHarness) Kind() string  { return s.kind }
func (s stubModelsHarness) Label() string { return s.kind }
func (s stubModelsHarness) RunTurn(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{}, nil
}
func (s stubModelsHarness) Models(context.Context) ([]string, error) { return s.models, nil }
func (s stubModelsHarness) Close()                                   {}
func newTestHarnessServer(t *testing.T, hList ...harness.Harness) (*HTTPServer, *hub.Hub) {
	t.Helper()
	tmp := t.TempDir()
	store, _ := state.NewStore(filepath.Join(tmp, "sessions.json"))
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	for _, h := range hList {
		reg.Register(h)
	}
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Sync: &config.SyncConfig{}, Bots: []config.BotConfig{{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "a"), Harness: "opencode"}}}
	hb := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(hb.Close)
	srv := NewHTTPServer(hb, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, hb
}
func TestPeerHarnessesForwardingAndLoopGuard(t *testing.T) {
	t.Parallel()
	peerSrv, peerHub := newTestHarnessServer(t, stubModelsHarness{kind: "claude", models: []string{"claude-sonnet-4-6", "claude-opus-4-6"}})
	peerHTTP := httptest.NewServer(peerSrv.srv.Handler)
	defer peerHTTP.Close()
	peerHostID := peerHub.HostID()
	localSrv, localHub := newTestHarnessServer(t, stubModelsHarness{kind: "opencode", models: []string{"opencode-free"}}, stubModelsHarness{kind: "claude", models: nil})
	localHub.Config().Sync.Peers = []config.SyncPeerConfig{{ID: peerHostID, Label: "Mac mini", URL: peerHTTP.URL, Priority: 10}, {ID: "peer-offline", Label: "Predator", URL: "http://127.0.0.1:1", Priority: 20}}
	localSrv.fleetObsMu.Lock()
	tbIf(localSrv.fleetPeerObs == nil, func() { localSrv.fleetPeerObs = make(map[string]cluster.PeerObservation) })
	localSrv.fleetPeerObs[peerHostID], localSrv.fleetPeerObs["peer-offline"] = cluster.PeerObservation{Online: true, Harnesses: []string{"claude"}}, cluster.PeerObservation{Online: false}
	localSrv.fleetObsMu.Unlock()
	req := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId="+peerHostID, nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(rec, req)
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/harnesses?peerId=%s failed: %d %s", func() []any { return []any{peerHostID, rec.Code, rec.Body.String()} })
	var got peerHarnessesResponse
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &got))
	tbFailIf(t, got.PeerID != peerHostID || len(got.Harnesses) != 1 || got.Harnesses[0].ID != "claude", "unexpected remote harnesses response: %+v", got)
	loopReq := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId="+peerHostID, nil)
	loopReq.Host = "127.0.0.1:3789"
	loopReq.Header.Set(headerPeerForwarded, "1")
	loopRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(loopRec, loopReq)
	tbLazyF(t, loopRec.Code != http.StatusBadRequest, "expected 400 for forwarded loop, got %d %s", func() []any { return []any{loopRec.Code, loopRec.Body.String()} })
	unknownReq := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId=unknown-node", nil)
	unknownReq.Host = "127.0.0.1:3789"
	unknownRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(unknownRec, unknownReq)
	tbLazyF(t, unknownRec.Code != http.StatusBadRequest, "expected 400 for unsupported peer, got %d %s", func() []any { return []any{unknownRec.Code, unknownRec.Body.String()} })
	modelsReq := httptest.NewRequest(http.MethodGet, "/api/models?harness=claude", nil)
	modelsReq.Host = "127.0.0.1:3789"
	modelsRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(modelsRec, modelsReq)
	tbLazyF(t, modelsRec.Code != http.StatusOK, "GET /api/models?harness=claude failed: %d %s", func() []any { return []any{modelsRec.Code, modelsRec.Body.String()} })
	var modelsBody struct {
		Models []string `json:"models"`
	}
	tbMust(t, json.Unmarshal(modelsRec.Body.Bytes(), &modelsBody))
	tbLazyF(t, len(modelsBody.Models) != 2 || modelsBody.Models[0] != "claude-sonnet-4-6", "expected peer fallback models, got %+v", func() []any { return []any{modelsBody.Models} })
}
func TestHarnessInstallAllStatusAndUnsupportedHarness(t *testing.T) {
	peerSrv, peerHub := newTestHarnessServer(t, stubModelsHarness{kind: "codex"})
	peerHTTP := httptest.NewServer(peerSrv.srv.Handler)
	defer peerHTTP.Close()
	peerHostID := peerHub.HostID()
	localSrv, localHub := newTestHarnessServer(t, stubModelsHarness{kind: "codex"})
	localHub.Config().Sync.Peers = []config.SyncPeerConfig{{ID: peerHostID, Label: "Mac mini", URL: peerHTTP.URL, Priority: 10}, {ID: "peer-offline", Label: "Predator", URL: "http://127.0.0.1:1", Priority: 20}}
	localSrv.fleetObsMu.Lock()
	tbIf(localSrv.fleetPeerObs == nil, func() { localSrv.fleetPeerObs = make(map[string]cluster.PeerObservation) })
	localSrv.fleetPeerObs[peerHostID], localSrv.fleetPeerObs["peer-offline"] = cluster.PeerObservation{Online: true}, cluster.PeerObservation{Online: false}
	localSrv.fleetObsMu.Unlock()
	badReq := httptest.NewRequest(http.MethodPost, "/api/harnesses/trae/install-all", nil)
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(badRec, badReq)
	tbLazyF(t, badRec.Code != http.StatusBadRequest, "expected 400 for non-auto-install harness, got %d %s", func() []any { return []any{badRec.Code, badRec.Body.String()} })
	statusReq := httptest.NewRequest(http.MethodGet, "/api/harnesses/codex/install-all", nil)
	statusReq.Host = "127.0.0.1:3789"
	statusRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(statusRec, statusReq)
	tbLazyF(t, statusRec.Code != http.StatusOK, "GET /api/harnesses/codex/install-all failed: %d %s", func() []any { return []any{statusRec.Code, statusRec.Body.String()} })
	var batch BatchHarnessInstallStatus
	tbMust(t, json.Unmarshal(statusRec.Body.Bytes(), &batch))
	tbFailIf(t, batch.Target != "codex" || len(batch.Results) != 3, "expected 3 peer results, got %+v", batch)
	byID := map[string]PeerHarnessInstallResult{}
	for _, r := range batch.Results {
		byID[r.PeerID] = r
	}
	tbFailIf(t, byID["peer-offline"].State != "offline", "expected peer-offline state=offline, got %+v", byID["peer-offline"])
	tbFailIf(t, byID[peerHostID].State != "idle" && byID[peerHostID].State != "already_installed", "unexpected peer-mini state: %+v", byID[peerHostID])
}
