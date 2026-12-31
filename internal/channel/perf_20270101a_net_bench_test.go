package channel

import (
	"bot-hub/internal/config"
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func BenchmarkPerf20270101a_PeerProxyQueryAndBody(b *testing.B) {
	upstreamResp := bytes.Repeat([]byte(`{"id":"m1","text":"hello world"},`), 512)
	req := httptest.NewRequest(http.MethodGet, "/api/bots/bot1/messages?limit=50&before=100&includeMeta=1", nil)
	req.Header.Set(headerTargetHost, "peer-bench")
	base := "http://peer-bench.local:3789"
	rawQuery := req.URL.RawQuery
	cl := int64(len(upstreamResp))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		upstreamURL := buildPeerProxyUpstreamURL(base, req.URL.Path, rawQuery, nil)
		if upstreamURL == "" {
			b.Fatal("empty url")
		}
		body, pb, tooLarge, err := readBoundedPeerBodyPooled(bytes.NewReader(upstreamResp), cl, maxPeerProxyRespBytes)
		if err != nil || tooLarge || len(body) != len(upstreamResp) {
			b.Fatalf("read failed: len=%d tooLarge=%v err=%v", len(body), tooLarge, err)
		}
		putPeerProxyBodyBuf(pb)
	}
}

func BenchmarkPerf20270101a_LiveSyncBackoffFilter(b *testing.B) {
	peers := []config.SyncPeerConfig{
		{ID: "p1"}, {ID: "p2"}, {ID: "p3"}, {ID: "p4"},
		{ID: "p5"}, {ID: "p6"}, {ID: "p7"}, {ID: "p8"},
	}
	srv := &HTTPServer{
		liveSyncPeerBackoff: map[string]time.Time{
			"p3": time.Now().Add(time.Minute),
			"p7": time.Now().Add(-time.Minute),
		},
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf [8]config.SyncPeerConfig
		eligible := append(buf[:0], peers...)
		eligible = srv.filterUnbackedOffLiveSyncPeers(eligible, now)
		if len(eligible) != 7 {
			b.Fatalf("eligible = %d, want 7", len(eligible))
		}
	}
}

func TestPerf20270101a_BuildPeerProxyUpstreamURL(t *testing.T) {
	t.Parallel()
	if got := buildPeerProxyUpstreamURL("http://peer:3789", "/api/x", "limit=50&before=10", nil); got != "http://peer:3789/api/x?limit=50&before=10" {
		t.Fatalf("passthrough = %q", got)
	}
	if got := buildPeerProxyUpstreamURL("http://peer:3789/", "/api/x", "", nil); got != "http://peer:3789/api/x" {
		t.Fatalf("trimmed = %q", got)
	}
	if got := buildPeerProxyUpstreamURL("http://peer:3789", "/api/x", "peerId=abc&limit=10", nil); got != "http://peer:3789/api/x?limit=10" {
		t.Fatalf("strip peerId = %q", got)
	}
	ov := url.Values{"limit": {"5"}}
	if got := buildPeerProxyUpstreamURL("http://peer:3789", "/api/x", "peerId=abc&limit=10", ov); got != "http://peer:3789/api/x?limit=5" {
		t.Fatalf("override = %q", got)
	}
}

func TestPerf20270101a_ReadBoundedPeerBodyPooled(t *testing.T) {
	t.Parallel()
	src := bytes.Repeat([]byte("a"), 1024)
	got, pb, tooLarge, err := readBoundedPeerBodyPooled(bytes.NewReader(src), int64(len(src)), 2048)
	defer putPeerProxyBodyBuf(pb)
	if err != nil || tooLarge || !bytes.Equal(got, src) {
		t.Fatalf("unexpected result: len=%d tooLarge=%v err=%v", len(got), tooLarge, err)
	}
	_, pb2, tooLarge2, err2 := readBoundedPeerBodyPooled(bytes.NewReader(src), -1, 512)
	putPeerProxyBodyBuf(pb2)
	if err2 != nil || !tooLarge2 {
		t.Fatalf("expected tooLarge=true, err=%v tooLarge=%v", err2, tooLarge2)
	}
}

func TestPerf20270101a_FilterUnbackedOffLiveSyncPeers(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := &HTTPServer{
		liveSyncPeerBackoff: map[string]time.Time{
			"p2": now.Add(time.Minute),
			"p4": now.Add(-time.Second),
		},
	}
	peers := []config.SyncPeerConfig{{ID: "p1"}, {ID: "p2"}, {ID: "p3"}, {ID: "p4"}}
	got := srv.filterUnbackedOffLiveSyncPeers(peers, now)
	if len(got) != 3 || got[0].ID != "p1" || got[1].ID != "p3" || got[2].ID != "p4" {
		t.Fatalf("got = %+v, want p1,p3,p4", got)
	}
}
