package channel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bot-hub/internal/cluster"
)

func TestIsLoopbackBindHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"", true},
		{"127.0.0.1", true},
		{"localhost", true},
		{"::1", true},
		{"[::1]", true},
		{"0.0.0.0", false},
		{"::", false},
		{"192.168.31.86", false},
	}
	for _, tc := range cases {
		if got := isLoopbackBindHost(tc.host); got != tc.want {
			t.Fatalf("isLoopbackBindHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestHandleHostInfoAndMeshPeersCompat(t *testing.T) {
	allowTrue := true
	srv := &HTTPServer{
		fleetPeerObs: map[string]cluster.PeerObservation{
			"predator-a0c1": {
				HostID:           "predator-a0c1",
				OS:               "linux",
				Arch:             "amd64",
				Online:           true,
				AllowPeerView:    &allowTrue,
				AllowPeerControl: &allowTrue,
				LastSeenAt:       time.Now().UTC(),
			},
			"luks-macbook-pro-local-4693": {
				HostID:           "luks-macbook-pro-local-4693",
				OS:               "darwin",
				Arch:             "arm64",
				Online:           true,
				AllowPeerView:    &allowTrue,
				AllowPeerControl: &allowTrue,
				LastSeenAt:       time.Now().UTC(),
			},
		},
	}

	recInfo := httptest.NewRecorder()
	srv.handleHostInfo(recInfo, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	if recInfo.Code != http.StatusOK {
		t.Fatalf("GET /api/info status = %d, want 200", recInfo.Code)
	}
	var infoBody map[string]any
	if err := json.Unmarshal(recInfo.Body.Bytes(), &infoBody); err != nil {
		t.Fatalf("unmarshal /api/info: %v", err)
	}
	if linked, _ := infoBody["pebbleLinked"].(bool); !linked {
		t.Fatalf("expected pebbleLinked=true, got %+v", infoBody)
	}

	recPeers := httptest.NewRecorder()
	srv.handleMeshPeersList(recPeers, httptest.NewRequest(http.MethodGet, "/api/mesh/peers", nil))
	if recPeers.Code != http.StatusOK {
		t.Fatalf("GET /api/mesh/peers status = %d, want 200", recPeers.Code)
	}
	var peersBody struct {
		Peers []meshPeerCompatItem `json:"peers"`
	}
	if err := json.Unmarshal(recPeers.Body.Bytes(), &peersBody); err != nil {
		t.Fatalf("unmarshal /api/mesh/peers: %v", err)
	}
	if len(peersBody.Peers) < 2 {
		t.Fatalf("expected at least 2 observed mesh peers, got %d: %+v", len(peersBody.Peers), peersBody.Peers)
	}
	foundMBP := false
	for _, p := range peersBody.Peers {
		if p.ID == "luks-macbook-pro-local-4693" {
			foundMBP = true
			if p.DesktopTarget != "host:luks-macbook-pro-local-4693" {
				t.Fatalf("unexpected desktopTarget: %q", p.DesktopTarget)
			}
		}
	}
	if !foundMBP {
		t.Fatalf("expected luks-macbook-pro-local-4693 in peers, got %+v", peersBody.Peers)
	}
}
