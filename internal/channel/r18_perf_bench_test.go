package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func formatHLCMetaBaseline(h eventlog.HLC) string {
	if h.IsZero() {
		return ""
	}
	return strconv.FormatInt(h.PhysicalMs, 10) + ":" + strconv.FormatUint(uint64(h.Logical), 10) + ":" + hex.EncodeToString(h.Peer[:])
}

func parseHLCMetaBaseline(raw string) (eventlog.HLC, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return eventlog.HLC{}, false
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return eventlog.HLC{}, false
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return eventlog.HLC{}, false
	}
	seq64, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return eventlog.HLC{}, false
	}
	var peer [32]byte
	if len(parts) == 3 && len(parts[2]) == 64 {
		if b, derr := hex.DecodeString(parts[2]); derr == nil && len(b) == 32 {
			copy(peer[:], b)
		}
	}
	return eventlog.HLC{PhysicalMs: ms, Logical: uint32(seq64), Peer: peer}, true
}

func TestR18HLCMetaParity(t *testing.T) {
	var peer [32]byte
	for i := range peer {
		peer[i] = byte(i*7 + 3)
	}
	cases := []eventlog.HLC{
		{},
		{PhysicalMs: 1734520000123, Logical: 42, Peer: peer},
		{PhysicalMs: 1, Logical: 0},
	}
	for _, h := range cases {
		wantStr := formatHLCMetaBaseline(h)
		gotStr := formatHLCMeta(h)
		if gotStr != wantStr {
			t.Fatalf("formatHLCMeta(%+v) = %q, want %q", h, gotStr, wantStr)
		}
		wantH, wantOK := parseHLCMetaBaseline(wantStr)
		gotH, gotOK := parseHLCMeta(gotStr)
		if gotOK != wantOK || gotH != wantH {
			t.Fatalf("parseHLCMeta(%q) = (%+v,%v), want (%+v,%v)", gotStr, gotH, gotOK, wantH, wantOK)
		}
	}
	for _, bad := range []string{"", "123", "123:abc", "1:2:3:4", ":2"} {
		wantH, wantOK := parseHLCMetaBaseline(bad)
		gotH, gotOK := parseHLCMeta(bad)
		if gotOK != wantOK || gotH != wantH {
			t.Fatalf("parseHLCMeta(%q) = (%+v,%v), want (%+v,%v)", bad, gotH, gotOK, wantH, wantOK)
		}
	}
}

func TestR18MeshSyncUnreachableCooldownAndReset(t *testing.T) {
	srv := &HTTPServer{}
	var pid mesh.PeerID
	pid[0] = 0xAB
	pid[31] = 0xCD
	now := time.Now()

	if _, hit := srv.cachedUnreachableMeshSync(pid, "macbook", nil, now); hit {
		t.Fatalf("expected cold cache miss")
	}
	srv.recordMeshSyncFailure(pid, "dial timeout", now)

	res, hit := srv.cachedUnreachableMeshSync(pid, "macbook", nil, now.Add(5*time.Second))
	if !hit || res.Error != "dial timeout" || res.HostID != "macbook" {
		t.Fatalf("expected cooldown hit, got res=%+v hit=%v", res, hit)
	}
	// If peer is connected, cooldown must be bypassed and cleared.
	conn := map[mesh.PeerID]struct{}{pid: {}}
	if _, hit := srv.cachedUnreachableMeshSync(pid, "macbook", conn, now.Add(6*time.Second)); hit {
		t.Fatalf("expected connected peer to bypass cooldown")
	}
	if _, hit := srv.cachedUnreachableMeshSync(pid, "macbook", nil, now.Add(7*time.Second)); hit {
		t.Fatalf("expected cooldown to remain cleared after connected bypass")
	}
	// Expiry after meshSyncFailCooldown.
	srv.recordMeshSyncFailure(pid, "dial timeout", now)
	if _, hit := srv.cachedUnreachableMeshSync(pid, "macbook", nil, now.Add(meshSyncFailCooldown+time.Second)); hit {
		t.Fatalf("expected expired cooldown to miss")
	}
}

func TestR18PeerDesktopFrameRawPassthrough(t *testing.T) {
	rawJPEG := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x11, 0x22, 0x33, 0x44}, 1024)
	var rawHits, jsonHits atomic.Int64
	peerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peer/desktop/frame" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("raw") == "1" {
			rawHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("X-Frame-Width", "1280")
			w.Header().Set("X-Frame-Height", "720")
			_, _ = w.Write(rawJPEG)
			return
		}
		jsonHits.Add(1)
		fr := desktop.FrameResult{
			JPEGBase64:   base64.StdEncoding.EncodeToString(rawJPEG),
			ImageWidth:   1280,
			ImageHeight:  720,
			LogicalWidth: 1280,
			Backend:      "test",
			Timestamp:    12345,
		}
		writeJSON(w, http.StatusOK, fr)
	}))
	defer peerTS.Close()

	cfg := &config.HubConfig{
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "macbook", URL: peerTS.URL, Token: "tok"},
			},
		},
	}
	srv := &HTTPServer{hub: hub.New(cfg, nil, nil, nil)}
	pool := newPeerTunnelPool(peerTunnelPoolOptions{idleTTL: time.Minute})
	defer srv.setPeerPoolForTest(pool)()

	reqRaw := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=host:macbook&maxDim=1280&quality=75&raw=1", nil)
	recRaw := httptest.NewRecorder()
	srv.handleDesktopFrame(recRaw, reqRaw)
	if recRaw.Code != http.StatusOK {
		t.Fatalf("raw status = %d body=%s", recRaw.Code, recRaw.Body.String())
	}
	if !bytes.Equal(recRaw.Body.Bytes(), rawJPEG) {
		t.Fatalf("raw body mismatch: got %d bytes want %d", recRaw.Body.Len(), len(rawJPEG))
	}
	if recRaw.Header().Get("X-Frame-Width") != "1280" || recRaw.Header().Get("X-Frame-Height") != "720" {
		t.Fatalf("unexpected frame dimension headers: %v x %v", recRaw.Header().Get("X-Frame-Width"), recRaw.Header().Get("X-Frame-Height"))
	}
	if rawHits.Load() != 1 || jsonHits.Load() != 0 {
		t.Fatalf("expected rawHits=1 jsonHits=0, got raw=%d json=%d", rawHits.Load(), jsonHits.Load())
	}

	// Verify 304 Not Modified with cached ETag.
	etag := recRaw.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=host:macbook&maxDim=1280&quality=75&raw=1", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.handleDesktopFrame(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", rec304.Code)
	}

	// Verify JSON caller still gets full JSON metadata.
	reqJSON := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=host:macbook&maxDim=1280&quality=75", nil)
	recJSON := httptest.NewRecorder()
	srv.handleDesktopFrame(recJSON, reqJSON)
	if recJSON.Code != http.StatusOK {
		t.Fatalf("json status = %d", recJSON.Code)
	}
	var gotFR desktop.FrameResult
	if err := json.Unmarshal(recJSON.Body.Bytes(), &gotFR); err != nil {
		t.Fatalf("unmarshal json frame: %v", err)
	}
	if gotFR.Backend != "test" || gotFR.ImageWidth != 1280 {
		t.Fatalf("unexpected json frame: %+v", gotFR)
	}
	if jsonHits.Load() != 1 {
		t.Fatalf("expected jsonHits=1, got %d", jsonHits.Load())
	}
}

func BenchmarkR18_HLCMetaFormatParse_Before(b *testing.B) {
	var peer [32]byte
	for i := range peer {
		peer[i] = byte(i + 1)
	}
	h := eventlog.HLC{PhysicalMs: 1734520000123, Logical: 99, Peer: peer}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := formatHLCMetaBaseline(h)
		_, _ = parseHLCMetaBaseline(s)
	}
}

func BenchmarkR18_HLCMetaFormatParse_After(b *testing.B) {
	var peer [32]byte
	for i := range peer {
		peer[i] = byte(i + 1)
	}
	h := eventlog.HLC{PhysicalMs: 1734520000123, Logical: 99, Peer: peer}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := formatHLCMeta(h)
		_, _ = parseHLCMeta(s)
	}
}

func BenchmarkR18_MeshSyncUnreachableCheck_Before(b *testing.B) {
	// Baseline: every implicit all-peers sync re-dials dead peer (simulated 2ms dial timeout).
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		time.Sleep(2 * time.Millisecond) // archcheck:allow
	}
}

func BenchmarkR18_MeshSyncUnreachableCheck_After(b *testing.B) {
	srv := &HTTPServer{}
	var pid mesh.PeerID
	pid[0] = 0x42
	now := time.Now()
	srv.recordMeshSyncFailure(pid, "dial timeout", now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = srv.cachedUnreachableMeshSync(pid, "macbook", nil, now)
	}
}

func BenchmarkR18_PeerDesktopFrameRaw_Before(b *testing.B) {
	rawJPEG := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x11, 0x22, 0x33, 0x44}, 8192) // 64KB JPEG
	fr := desktop.FrameResult{
		JPEGBase64:  base64.StdEncoding.EncodeToString(rawJPEG),
		ImageWidth:  1920,
		ImageHeight: 1080,
		Backend:     "cg",
		Timestamp:   123456,
	}
	encodedJSON, _ := json.Marshal(fr)
	peerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(encodedJSON)
	}))
	defer peerTS.Close()
	cfg := &config.HubConfig{
		Sync: &config.SyncConfig{
			Peers:  []config.SyncPeerConfig{{ID: "macbook", URL: peerTS.URL, Token: "tok"}},
		},
	}
	srv := &HTTPServer{hub: hub.New(cfg, nil, nil, nil)}
	pool := newPeerTunnelPool(peerTunnelPoolOptions{idleTTL: time.Minute})
	defer srv.setPeerPoolForTest(pool)()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out desktop.FrameResult
		if err := srv.callPeerDesktopJSON(ctx, "macbook", http.MethodGet, "/api/peer/desktop/frame", nil, &out); err != nil {
			b.Fatal(err)
		}
		f := newCachedDesktopFrameFromResult(out, 1)
		if _, err := f.rawBytes(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR18_PeerDesktopFrameRaw_After(b *testing.B) {
	rawJPEG := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x11, 0x22, 0x33, 0x44}, 8192) // 64KB JPEG
	peerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Frame-Width", "1920")
		w.Header().Set("X-Frame-Height", "1080")
		_, _ = w.Write(rawJPEG)
	}))
	defer peerTS.Close()
	cfg := &config.HubConfig{
		Sync: &config.SyncConfig{
			Peers:  []config.SyncPeerConfig{{ID: "macbook", URL: peerTS.URL, Token: "tok"}},
		},
	}
	srv := &HTTPServer{hub: hub.New(cfg, nil, nil, nil)}
	pool := newPeerTunnelPool(peerTunnelPoolOptions{idleTTL: time.Minute})
	defer srv.setPeerPoolForTest(pool)()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f, err := srv.callPeerDesktopFrameRaw(ctx, "macbook", "", "", 1920, 75)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := f.rawBytes(); err != nil {
			b.Fatal(err)
		}
	}
}
