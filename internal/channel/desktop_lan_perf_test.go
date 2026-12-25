package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopTargetsPeerOnlineReflectsClusterAndMesh(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{"priority":10,"peers":[{"id":"mac-mini","label":"Mac mini","url":"http://127.0.0.1:19999","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	getPeerOnline := func() (machineOnline, targetOnline bool) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/desktop/targets", nil)
		srv.handleDesktopTargets(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/desktop/targets status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Machines []map[string]any `json:"machines"`
			Targets  []map[string]any `json:"targets"`
		}
		tbMust(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		for _, m := range resp.Machines {
			if m["hostId"] == "mac-mini" {
				machineOnline, _ = m["online"].(bool)
			}
		}
		for _, tgt := range resp.Targets {
			if tgt["hostId"] == "mac-mini" {
				targetOnline, _ = tgt["online"].(bool)
			}
		}
		return machineOnline, targetOnline
	}

	// Unprobed and not connected on mesh -> offline.
	if mOn, tOn := getPeerOnline(); mOn || tOn {
		t.Fatalf("expected unprobed peer offline, got machineOnline=%v targetOnline=%v", mOn, tOn)
	}

	// Explicitly observed offline -> offline.
	srv.fleetObsMu.Lock()
	srv.fleetPeerObs = map[string]cluster.PeerObservation{
		"mac-mini": {HostID: "mac-mini", Online: false},
	}
	srv.fleetObsMu.Unlock()
	if mOn, tOn := getPeerOnline(); mOn || tOn {
		t.Fatalf("expected offline observed peer offline, got machineOnline=%v targetOnline=%v", mOn, tOn)
	}

	// Observed online -> online.
	srv.fleetObsMu.Lock()
	srv.fleetPeerObs["mac-mini"] = cluster.PeerObservation{HostID: "mac-mini", Online: true}
	srv.fleetObsMu.Unlock()
	if mOn, tOn := getPeerOnline(); !mOn || !tOn {
		t.Fatalf("expected online observed peer online, got machineOnline=%v targetOnline=%v", mOn, tOn)
	}
}

type nonNetConnStream struct {
	bytes.Buffer
}

func (s *nonNetConnStream) Close() error { return nil }

func TestDesktopTransportFromMeshStreamFallsBackToNodePeerRemoteAddr(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	idA, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)

	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeA.Close() }()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeB.Close() }()

	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	if _, err := nodeA.DialPeer(ctx, idB.PeerID); err != nil {
		t.Fatalf("DialPeer: %v", err)
	}

	got := desktopTransportFromMeshStream(&nonNetConnStream{}, nodeA, idB.PeerID)
	if got != desktop.TransportLAN {
		t.Fatalf("desktopTransportFromMeshStream = %q, want %q", got, desktop.TransportLAN)
	}
}

func TestPeerTunnelEntryDoesNotEvictOnSingleTransientTimeout(t *testing.T) {
	t.Parallel()
	entry := &peerTunnelEntry{}

	if shouldEvictPeerEntry(entry, context.Canceled) {
		t.Fatal("should not evict on context.Canceled")
	}
	if shouldEvictPeerEntry(entry, context.DeadlineExceeded) {
		t.Fatal("should not evict on 1st transient timeout")
	}
	if shouldEvictPeerEntry(entry, context.DeadlineExceeded) {
		t.Fatal("should not evict on 2nd transient timeout")
	}
	if !shouldEvictPeerEntry(entry, context.DeadlineExceeded) {
		t.Fatal("expected eviction on 3rd consecutive timeout")
	}

	// Success resets consecutive timeout counter.
	if shouldEvictPeerEntry(entry, nil) {
		t.Fatal("should not evict on nil error")
	}
	if shouldEvictPeerEntry(entry, context.DeadlineExceeded) {
		t.Fatal("should not evict on 1st timeout after reset")
	}

	// Real transport error evicts immediately.
	if !shouldEvictPeerEntry(entry, io.EOF) {
		t.Fatal("expected immediate eviction on io.EOF")
	}
}

func TestStillJPEGV2LoopToleratesStartupTransientError(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"host":"127.0.0.1","port":0},"bots":[{"id":"ops","name":"Ops"}]}`)

	var calls atomic.Int32
	tinyJPEG := []byte{0xFF, 0xD8, 0xFF, 0xD9}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		pw := newPriorityWSWriter(conn, srv.v2VideoWriteDeadline())
		srv.serveStillJPEGV2Loop(
			ctx,
			cancel,
			conn,
			"host:mac-mini",
			"medium",
			1280,
			720,
			"peer/v2-jpeg-fallback",
			desktop.TransportLAN,
			V2FlagRemoteFallback,
			func(v any) error { return pw.WriteJSON(ctx, v) },
			func(sctx context.Context, p []byte) (time.Duration, error) { return pw.WriteBinary(sctx, p) },
			func(fctx context.Context, maxDim, quality int, ifNoneMatch string) (v2RemoteFrame, error) {
				n := calls.Add(1)
				if n == 1 {
					return v2RemoteFrame{State: "offline", Code: ErrCodeTargetOffline, Transient: true}, errors.New("temporary dial blip")
				}
				return v2RemoteFrame{
					JPEG:          tinyJPEG,
					Hash:          "h1",
					State:         "live",
					ImageWidth:    1280,
					ImageHeight:   720,
					LogicalWidth:  1280,
					LogicalHeight: 720,
				}, nil
			},
		)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	c, _, err := websocket.Dial(ctx, wsURL, nil)
	tbMust(t, err)
	defer c.CloseNow()

	for {
		typ, data, rerr := c.Read(ctx)
		tbMust(t, rerr)
		if typ == websocket.MessageText {
			var m map[string]any
			tbMust(t, json.Unmarshal(data, &m))
			if m["type"] == "target_state" && m["state"] == "offline" {
				t.Fatalf("unexpected startup offline target_state on single transient error: %s", string(data))
			}
			if m["type"] == "video_ready" {
				break
			}
		}
	}
	if calls.Load() < 2 {
		t.Fatalf("expected at least 2 fetch attempts, got %d", calls.Load())
	}
}

func TestDesktopMeshBridgeSessionIDPreventsStaleStopAndDropsCongestedDeltas(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	fakeHub := desktop.NewStreamHub(func(ctx context.Context, preset, codec string, onMeta func(desktop.H264Meta) error, _ func(desktop.StreamControl), _ func(desktop.H264Chunk) error) error {
		_ = onMeta(desktop.H264Meta{Width: 1280, Height: 720, LogicalWidth: 1280, LogicalHeight: 720, FPS: 30, BitrateKbps: 2500, Preset: preset, Codec: codec, Backend: "fake-mesh-session"})
		<-ctx.Done()
		return ctx.Err()
	})
	defer fakeHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{streamHub: fakeHub}

	bridge := srv.DesktopMeshBridge()
	tbFailNowIf(t, bridge == nil, "expected desktop mesh bridge")

	viewerID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	peer := viewerID.PeerID
	h.RegisterDeviceMeshPeer("lan-viewer", peer)

	// Verify session ID prevents stale viewer stop from killing a newer session.
	err = bridge.StartVideoStream(peer, 0, "h264", "high", MeshVideoStreamOptions{
		TransportClass: desktop.TransportLAN,
		SessionID:      "sess-1",
	})
	tbMust(t, err)
	err = bridge.StartVideoStream(peer, 0, "h264", "high", MeshVideoStreamOptions{
		TransportClass: desktop.TransportLAN,
		SessionID:      "sess-2",
	})
	tbMust(t, err)

	bridge.StopVideoStreamSession(peer, 0, "sess-1")
	if st := bridge.Stats(); st.ActiveVideoStreams != 1 {
		t.Fatalf("stale stop killed active stream: active=%d, want 1", st.ActiveVideoStreams)
	}

	bridge.StopVideoStreamSession(peer, 0, "sess-2")
	if st := bridge.Stats(); st.ActiveVideoStreams != 0 {
		t.Fatalf("matching session stop did not stop stream: active=%d, want 0", st.ActiveVideoStreams)
	}

	// Verify subscriber buffer is capped at 8 and drops stale deltas until next keyframe.
	ch, unsub := bridge.SubscribeVideoFrames(peer, 0)
	defer unsub()
	if cap(ch) != meshVideoSubscriberBuffer {
		t.Fatalf("subscriber buffer cap = %d, want %d", cap(ch), meshVideoSubscriberBuffer)
	}
	for i := uint32(1); i <= 10; i++ {
		hdr := mesh.DatagramHeader{
			Kind:        mesh.DatagramVideoNALU,
			DisplaySlot: 0,
			FrameID:     i,
			FragIdx:     0,
			FragTotal:   1,
		}
		bridge.handleInboundVideoNALU(peer, hdr, []byte{byte(i)})
	}
	// Send a keyframe after congestion; it must be delivered and clear needKey.
	keyHdr := mesh.DatagramHeader{
		Kind:        mesh.DatagramVideoNALU,
		Flags:       mesh.DatagramFlagKeyframe,
		DisplaySlot: 0,
		FrameID:     11,
		FragIdx:     0,
		FragTotal:   1,
	}
	bridge.handleInboundVideoNALU(peer, keyHdr, []byte{0xAA})

	select {
	case got := <-ch:
		if !got.Keyframe || got.FrameID != 11 {
			t.Fatalf("expected keyframe 11 after congestion drop, got frameID=%d keyframe=%v", got.FrameID, got.Keyframe)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for keyframe after congestion")
	}
}

type countingDeadlineWriter struct {
	bytes.Buffer
	writeDeadlineCalls int
}

func (w *countingDeadlineWriter) SetReadDeadline(time.Time) error  { return nil }
func (w *countingDeadlineWriter) SetWriteDeadline(time.Time) error { w.writeDeadlineCalls++; return nil }

func TestWriteMeshVideoFrameRawSetsDeadlineOnce(t *testing.T) {
	t.Parallel()
	w := &countingDeadlineWriter{}
	if err := writeMeshVideoFrameRaw(w, w, time.Second, meshVideoStreamMsgBinary, []byte("hello")); err != nil {
		t.Fatalf("writeMeshVideoFrameRaw: %v", err)
	}
	if w.writeDeadlineCalls != 1 {
		t.Fatalf("SetWriteDeadline calls = %d, want 1", w.writeDeadlineCalls)
	}
}
