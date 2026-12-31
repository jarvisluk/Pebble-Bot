package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/protocol"
	"io"
	"net/http"
	"strings"
	"testing"
)

type capturePeerTransport struct {
	lastReq *http.Request
	resp    *http.Response
}

func (c *capturePeerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.lastReq = req
	return c.resp, nil
}

func (c *capturePeerTransport) CloseIdleConnections() {}

func TestPerf31e_PeerRoundTripper_NoCloneWhenHeadersPreset(t *testing.T) {
	tr := &capturePeerTransport{
		resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		},
	}
	rt := &peerRoundTripper{entry: &peerTunnelEntry{transport: tr}}

	req, err := http.NewRequest(http.MethodPost, "http://mesh.local/api/sync/live", nil)
	if err != nil {
		t.Fatal(err)
	}
	setPeerProtocolHeaders(req.Header)
	if _, err := rt.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if tr.lastReq != req {
		t.Fatalf("expected zero-clone fast path when protocol headers are preset")
	}
	if got := tr.lastReq.Header.Get(protocol.HeaderProtocol); got != currentProtocolHeaderVal {
		t.Fatalf("protocol header = %q, want %q", got, currentProtocolHeaderVal)
	}
	if got := tr.lastReq.Header.Get(protocol.HeaderVersion); got != protocol.AppVersion {
		t.Fatalf("version header = %q, want %q", got, protocol.AppVersion)
	}

	reqMissing, err := http.NewRequest(http.MethodPost, "http://mesh.local/api/bots/b1/message", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RoundTrip(reqMissing); err != nil {
		t.Fatal(err)
	}
	if tr.lastReq == reqMissing {
		t.Fatalf("expected clone when protocol headers are missing")
	}
	if got := tr.lastReq.Header.Get(protocol.HeaderProtocol); got != currentProtocolHeaderVal {
		t.Fatalf("cloned protocol header = %q, want %q", got, currentProtocolHeaderVal)
	}
	if got := tr.lastReq.Header.Get(protocol.HeaderVersion); got != protocol.AppVersion {
		t.Fatalf("cloned version header = %q, want %q", got, protocol.AppVersion)
	}
}

func TestPerf31e_IncompatiblePeerIDs(t *testing.T) {
	srv := &HTTPServer{
		fleetPeerObs: map[string]cluster.PeerObservation{
			"peer-a": {HostID: "peer-a", Online: true},
			"peer-b": {HostID: "peer-b", Online: true, Incompatible: false},
		},
	}
	peers := []config.SyncPeerConfig{{ID: "peer-a"}, {ID: "peer-b"}}
	if got := srv.incompatiblePeerIDs(peers); got != nil {
		t.Fatalf("expected nil map when all peers compatible, got %v", got)
	}
	srv.fleetPeerObs["peer-b"] = cluster.PeerObservation{HostID: "peer-b", Incompatible: true}
	got := srv.incompatiblePeerIDs(peers)
	if !got["peer-b"] || got["peer-a"] || len(got) != 1 {
		t.Fatalf("unexpected incompatible map: %v", got)
	}
}

type noopPeerTransport struct {
	resp *http.Response
}

func (n *noopPeerTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return n.resp, nil
}

func (n *noopPeerTransport) CloseIdleConnections() {}

func BenchmarkPerf31e_PeerRoundTripper(b *testing.B) {
	tr := &noopPeerTransport{
		resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		},
	}
	rt := &peerRoundTripper{
		entry: &peerTunnelEntry{
			transport: tr,
		},
	}

	b.Run("warm_route_no_proto_headers", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req, _ := http.NewRequest(http.MethodPost, "http://mesh.local/api/bots/b1/message", nil)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(headerPeerForwarded, "1")
			req.Header.Set(HeaderIdempotencyKey, "cid-123")
			req.Header.Set("Authorization", "Bearer tok")
			_, _ = rt.RoundTrip(req)
		}
	})

	b.Run("live_sync_version_only", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req, _ := http.NewRequest(http.MethodPost, "http://mesh.local/api/sync/live", nil)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer tok")
			req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
			_, _ = rt.RoundTrip(req)
		}
	})

	b.Run("preset_canonical_proto_headers", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req, _ := http.NewRequest(http.MethodPost, "http://mesh.local/api/sync/live", nil)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer tok")
			req.Header[canonicalHeaderProtocol] = headerValProtocol
			req.Header[canonicalHeaderVersion] = headerValVersion
			_, _ = rt.RoundTrip(req)
		}
	})
}

func BenchmarkPerf31e_FleetPeerObsFilter(b *testing.B) {
	srv := &HTTPServer{
		fleetPeerObs: map[string]cluster.PeerObservation{
			"peer-a": {HostID: "peer-a", Online: true},
			"peer-b": {HostID: "peer-b", Online: true},
			"peer-c": {HostID: "peer-c", Online: true},
			"peer-d": {HostID: "peer-d", Online: true},
			"peer-e": {HostID: "peer-e", Online: true},
			"peer-f": {HostID: "peer-f", Online: true},
		},
	}
	peers := []config.SyncPeerConfig{
		{ID: "peer-a"},
		{ID: "peer-b"},
		{ID: "peer-c"},
		{ID: "peer-d"},
	}

	b.Run("clone_full_map", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			srv.fleetObsMu.Lock()
			obsSnap := make(map[string]cluster.PeerObservation, len(srv.fleetPeerObs))
			for k, v := range srv.fleetPeerObs {
				obsSnap[k] = v
			}
			srv.fleetObsMu.Unlock()
			var skip int
			for _, p := range peers {
				if obs, ok := obsSnap[p.ID]; ok && obs.Incompatible {
					skip++
				}
			}
			_ = skip
		}
	})

	b.Run("lazy_incompatible_map", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var incompatible map[string]bool
			srv.fleetObsMu.Lock()
			if len(srv.fleetPeerObs) > 0 {
				for _, p := range peers {
					if obs, ok := srv.fleetPeerObs[p.ID]; ok && obs.Incompatible {
						if incompatible == nil {
							incompatible = make(map[string]bool, 1)
						}
						incompatible[p.ID] = true
					}
				}
			}
			srv.fleetObsMu.Unlock()
			var skip int
			for _, p := range peers {
				if incompatible[p.ID] {
					skip++
				}
			}
			_ = skip
		}
	})
}
