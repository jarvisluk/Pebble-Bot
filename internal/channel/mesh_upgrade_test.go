package channel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/upgrade"
)

func TestHTTPMeshUpgradeStatusAndPeerCardEndpoints(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	enabled := true
	store, err := state.NewStore(filepath.Join(stateDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := hub.New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(stateDir, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}, store, nil, harness.NewRegistry())
	defer h.Close()

	srv := &HTTPServer{hub: h}

	// 1. GET /api/mesh/upgrade-status
	rec := httptest.NewRecorder()
	srv.handleMeshUpgradeStatus(rec, httptest.NewRequest(http.MethodGet, "/api/mesh/upgrade-status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh/upgrade-status status=%d body=%s", rec.Code, rec.Body.String())
	}
	var report upgrade.UpgradeStatusReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.SchemaVersion != upgrade.CurrentSchemaVersion {
		t.Fatalf("expected schemaVersion=%d, got %d", upgrade.CurrentSchemaVersion, report.SchemaVersion)
	}
	if report.LocalCard == nil || report.LocalCard.PeerID == "" {
		t.Fatalf("expected non-nil LocalCard, got %+v", report.LocalCard)
	}

	// 2. POST /api/mesh/peer-card with untrusted peer -> 403
	strangerID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	strangerCard, err := upgrade.BuildPeerCardFromIdentity(strangerID, upgrade.PeerCardBuildOptions{
		DeviceName: "stranger",
		CardSeq:    1,
		Endpoints:  []string{"192.168.1.99:4433"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawStranger, _ := json.Marshal(strangerCard)
	recForbidden := httptest.NewRecorder()
	srv.handleMeshPeerCard(recForbidden, httptest.NewRequest(http.MethodPost, "/api/mesh/peer-card", bytes.NewReader(rawStranger)))
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted peer card, got %d body=%s", recForbidden.Code, recForbidden.Body.String())
	}

	// 3. POST /api/mesh/peer-card with local self card -> 200, invalidates cached status immediately, then replay -> 409
	rawSelf, _ := json.Marshal(report.LocalCard)
	recOK := httptest.NewRecorder()
	srv.handleMeshPeerCard(recOK, httptest.NewRequest(http.MethodPost, "/api/mesh/peer-card", bytes.NewReader(rawSelf)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for self peer card, got %d body=%s", recOK.Code, recOK.Body.String())
	}
	recAfter := httptest.NewRecorder()
	srv.handleMeshUpgradeStatus(recAfter, httptest.NewRequest(http.MethodGet, "/api/mesh/upgrade-status", nil))
	if recAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh/upgrade-status after ApplyPeerCard status=%d", recAfter.Code)
	}
	var reportAfter upgrade.UpgradeStatusReport
	if err := json.Unmarshal(recAfter.Body.Bytes(), &reportAfter); err != nil {
		t.Fatalf("decode reportAfter: %v", err)
	}
	if len(reportAfter.PeerCards) != 1 {
		t.Fatalf("expected cache invalidated with 1 PeerCard immediately after ApplyPeerCard, got %d", len(reportAfter.PeerCards))
	}
	recReplay := httptest.NewRecorder()
	srv.handleMeshPeerCard(recReplay, httptest.NewRequest(http.MethodPost, "/api/mesh/peer-card", bytes.NewReader(rawSelf)))
	if recReplay.Code != http.StatusConflict {
		t.Fatalf("expected 409 for replayed peer card, got %d body=%s", recReplay.Code, recReplay.Body.String())
	}
}
