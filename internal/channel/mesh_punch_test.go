package channel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

func TestIsPunchableWANAddr(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"[240e:390:1234:5678::1]:4433", true},
		{"[2408:8207:abcd::2]:12345", true},
		{"1.1.1.1:4433", true},
		{"127.0.0.1:4433", false},
		{"[::1]:4433", false},
		{"192.168.1.10:4433", false},
		{"10.0.0.5:4433", false},
		{"172.16.0.5:4433", false},
		{"100.64.0.1:4433", false},
		{"[fe80::1]:4433", false},
		{"[fc00::1]:4433", false},
		{"[ff02::1]:4433", false},
		{"0.0.0.0:4433", false},
		{"[::]:4433", false},
		{"[240e:390::1]:0", false},
		{"not-an-addr", false},
	}
	for _, tc := range cases {
		ua, ok := isPunchableWANAddr(tc.raw)
		if ok != tc.want {
			t.Fatalf("isPunchableWANAddr(%q) ok=%v (addr=%v), want %v", tc.raw, ok, ua, tc.want)
		}
		if ok && ua == nil {
			t.Fatalf("isPunchableWANAddr(%q) returned nil UDPAddr", tc.raw)
		}
	}
}

func TestHandleMeshPunchRefreshesEndpointsAndFiltersAddrs(t *testing.T) {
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
	srv.directMeshLinkMu.Lock()
	srv.directMeshLinkVal = "pebble://mesh/stale"
	srv.directMeshLinkExp = time.Now().Add(time.Minute)
	srv.meshEntryLinksVal = []string{"pebble://mesh/stale"}
	srv.meshEntryLinksExp = time.Now().Add(time.Minute)
	srv.directMeshLinkMu.Unlock()

	restrictedReq := httptest.NewRequest(http.MethodPost, "/api/mesh/punch", bytes.NewReader([]byte(`{}`)))
	restrictedReq = restrictedReq.WithContext(withAuthPrincipal(restrictedReq.Context(), authPrincipal{
		Kind:   principalDevice,
		Scopes: []string{"desktop"},
	}))
	restrictedRec := httptest.NewRecorder()
	srv.handleMeshPunch(restrictedRec, restrictedReq)
	if restrictedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for restricted device token, got %d body=%s", restrictedRec.Code, restrictedRec.Body.String())
	}

	body := `{"udpAddrs":["192.168.1.2:4433","127.0.0.1:4433","100.64.0.1:4433","[fe80::1]:4433","bad"],"refresh":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/mesh/punch", bytes.NewReader([]byte(body)))
	req = req.WithContext(withAuthPrincipal(req.Context(), authPrincipal{Kind: principalAdmin}))
	rec := httptest.NewRecorder()
	srv.handleMeshPunch(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK             bool     `json:"ok"`
		Punched        []string `json:"punched"`
		Skipped        int      `json:"skipped"`
		ListenAddrs    []string `json:"listenAddrs"`
		DirectMeshLink string   `json:"directMeshLink"`
		MeshEntryLinks []string `json:"meshEntryLinks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.OK {
		t.Fatalf("expected ok=true, got body=%s", rec.Body.String())
	}
	if len(resp.Punched) != 0 {
		t.Fatalf("expected 0 punched for non-WAN addrs, got %v", resp.Punched)
	}
	if resp.Skipped != 5 {
		t.Fatalf("expected skipped=5, got %d", resp.Skipped)
	}
	if resp.DirectMeshLink == "pebble://mesh/stale" {
		t.Fatalf("expected stale directMeshLink cache to be invalidated")
	}
	if len(resp.ListenAddrs) == 0 {
		t.Fatalf("expected non-empty listenAddrs")
	}
}
