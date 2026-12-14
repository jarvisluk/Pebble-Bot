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

func (s stubModelsHarness) Kind() string                                            { return s.kind }
func (s stubModelsHarness) Label() string                                           { return s.kind }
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
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Sync:        &config.SyncConfig{},
		Bots: []config.BotConfig{
			{ID: "a", Name: "A", Workspace: filepath.Join(tmp, "a"), Harness: "opencode"},
		},
	}
	hb := hub.New(cfg, store, msgStore, reg)
	t.Cleanup(hb.Close)
	srv := NewHTTPServer(hb, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, hb
}

func TestPeerHarnessesForwardingAndLoopGuard(t *testing.T) {
	peerSrv, peerHub := newTestHarnessServer(t, stubModelsHarness{
		kind:   "claude",
		models: []string{"claude-sonnet-4-6", "claude-opus-4-6"},
	})
	peerHTTP := httptest.NewServer(peerSrv.srv.Handler)
	defer peerHTTP.Close()
	peerHostID := peerHub.HostID()

	localSrv, localHub := newTestHarnessServer(t,
		stubModelsHarness{kind: "opencode", models: []string{"opencode-free"}},
		stubModelsHarness{kind: "claude", models: nil},
	)
	localHub.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: peerHostID, Label: "Mac mini", URL: peerHTTP.URL, Priority: 10},
		{ID: "peer-offline", Label: "Predator", URL: "http://127.0.0.1:1", Priority: 20},
	}
	localSrv.fleetObsMu.Lock()
	if localSrv.fleetPeerObs == nil {
		localSrv.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	localSrv.fleetPeerObs[peerHostID] = cluster.PeerObservation{
		Online:    true,
		Harnesses: []string{"claude"},
	}
	localSrv.fleetPeerObs["peer-offline"] = cluster.PeerObservation{
		Online: false,
	}
	localSrv.fleetObsMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId="+peerHostID, nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/harnesses?peerId=%s failed: %d %s", peerHostID, rec.Code, rec.Body.String())
	}
	var got peerHarnessesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.PeerID != peerHostID || len(got.Harnesses) != 1 || got.Harnesses[0].ID != "claude" {
		t.Fatalf("unexpected remote harnesses response: %+v", got)
	}

	loopReq := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId="+peerHostID, nil)
	loopReq.Host = "127.0.0.1:3789"
	loopReq.Header.Set(headerPeerForwarded, "1")
	loopRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(loopRec, loopReq)
	if loopRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for forwarded loop, got %d %s", loopRec.Code, loopRec.Body.String())
	}

	unknownReq := httptest.NewRequest(http.MethodGet, "/api/harnesses?peerId=unknown-node", nil)
	unknownReq.Host = "127.0.0.1:3789"
	unknownRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported peer, got %d %s", unknownRec.Code, unknownRec.Body.String())
	}

	modelsReq := httptest.NewRequest(http.MethodGet, "/api/models?harness=claude", nil)
	modelsReq.Host = "127.0.0.1:3789"
	modelsRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(modelsRec, modelsReq)
	if modelsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/models?harness=claude failed: %d %s", modelsRec.Code, modelsRec.Body.String())
	}
	var modelsBody struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(modelsRec.Body.Bytes(), &modelsBody); err != nil {
		t.Fatal(err)
	}
	if len(modelsBody.Models) != 2 || modelsBody.Models[0] != "claude-sonnet-4-6" {
		t.Fatalf("expected peer fallback models, got %+v", modelsBody.Models)
	}
}

func TestHarnessInstallAllStatusAndUnsupportedHarness(t *testing.T) {
	peerSrv, peerHub := newTestHarnessServer(t, stubModelsHarness{kind: "codex"})
	peerHTTP := httptest.NewServer(peerSrv.srv.Handler)
	defer peerHTTP.Close()
	peerHostID := peerHub.HostID()

	localSrv, localHub := newTestHarnessServer(t, stubModelsHarness{kind: "codex"})
	localHub.Config().Sync.Peers = []config.SyncPeerConfig{
		{ID: peerHostID, Label: "Mac mini", URL: peerHTTP.URL, Priority: 10},
		{ID: "peer-offline", Label: "Predator", URL: "http://127.0.0.1:1", Priority: 20},
	}
	localSrv.fleetObsMu.Lock()
	if localSrv.fleetPeerObs == nil {
		localSrv.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	localSrv.fleetPeerObs[peerHostID] = cluster.PeerObservation{Online: true}
	localSrv.fleetPeerObs["peer-offline"] = cluster.PeerObservation{Online: false}
	localSrv.fleetObsMu.Unlock()

	badReq := httptest.NewRequest(http.MethodPost, "/api/harnesses/trae/install-all", nil)
	badReq.Host = "127.0.0.1:3789"
	badRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-auto-install harness, got %d %s", badRec.Code, badRec.Body.String())
	}

	statusReq := httptest.NewRequest(http.MethodGet, "/api/harnesses/codex/install-all", nil)
	statusReq.Host = "127.0.0.1:3789"
	statusRec := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /api/harnesses/codex/install-all failed: %d %s", statusRec.Code, statusRec.Body.String())
	}
	var batch BatchHarnessInstallStatus
	if err := json.Unmarshal(statusRec.Body.Bytes(), &batch); err != nil {
		t.Fatal(err)
	}
	if batch.Target != "codex" || len(batch.Results) != 3 {
		t.Fatalf("expected 3 peer results, got %+v", batch)
	}
	byID := map[string]PeerHarnessInstallResult{}
	for _, r := range batch.Results {
		byID[r.PeerID] = r
	}
	if byID["peer-offline"].State != "offline" {
		t.Fatalf("expected peer-offline state=offline, got %+v", byID["peer-offline"])
	}
	if byID[peerHostID].State != "idle" && byID[peerHostID].State != "already_installed" {
		t.Fatalf("unexpected peer-mini state: %+v", byID[peerHostID])
	}
}
