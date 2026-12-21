package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	desktopv2 "github.com/jarvisluk/pebble-kit/desktop/v2"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
)

func TestSpeedtestEndpointPingDownlinkUplinkAndReport(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0, APIToken: "speedtest-secret"})
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	client := ts.Client()
	auth := "Bearer speedtest-secret"

	// 1. Auth required
	unauthReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/speedtest?ping=1", nil)
	unauthResp, err := client.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth GET failed: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauthResp.StatusCode)
	}

	// 2. Ping RTT probe
	pingReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/speedtest?ping=1", nil)
	pingReq.Header.Set("Authorization", auth)
	pingResp, err := client.Do(pingReq)
	if err != nil {
		t.Fatalf("ping GET failed: %v", err)
	}
	var pingBody struct {
		OK         bool   `json:"ok"`
		ServerTsMs int64  `json:"serverTsMs"`
		HostID     string `json:"hostId"`
	}
	_ = json.NewDecoder(pingResp.Body).Decode(&pingBody)
	pingResp.Body.Close()
	if pingResp.StatusCode != http.StatusOK || !pingBody.OK || pingBody.ServerTsMs <= 0 {
		t.Fatalf("unexpected ping response: status=%d body=%+v", pingResp.StatusCode, pingBody)
	}
	if cc := pingResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}

	// 3. Downlink bytes probe (64 KiB)
	dlReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/speedtest?bytes=65536", nil)
	dlReq.Header.Set("Authorization", auth)
	dlResp, err := client.Do(dlReq)
	if err != nil {
		t.Fatalf("downlink GET failed: %v", err)
	}
	dlData, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || len(dlData) != 65536 {
		t.Fatalf("downlink status=%d len=%d, want 200 and 65536", dlResp.StatusCode, len(dlData))
	}

	// 4. Downlink bytes cap at 4 MiB
	capReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/speedtest?bytes=99999999", nil)
	capReq.Header.Set("Authorization", auth)
	capResp, err := client.Do(capReq)
	if err != nil {
		t.Fatalf("capped downlink GET failed: %v", err)
	}
	capN, _ := io.Copy(io.Discard, capResp.Body)
	capResp.Body.Close()
	if capResp.StatusCode != http.StatusOK || capN != maxSpeedtestBytes {
		t.Fatalf("capped downlink status=%d bytes=%d, want 200 and %d", capResp.StatusCode, capN, maxSpeedtestBytes)
	}

	// 5. Invalid bytes returns 400
	badReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/debug/speedtest?bytes=-10", nil)
	badReq.Header.Set("Authorization", auth)
	badResp, err := client.Do(badReq)
	if err != nil {
		t.Fatalf("invalid bytes GET failed: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid bytes status=%d, want 400", badResp.StatusCode)
	}

	// 6. Raw uplink probe
	upPayload := bytes.Repeat([]byte{0x5a}, 128<<10)
	upReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/debug/speedtest", bytes.NewReader(upPayload))
	upReq.Header.Set("Authorization", auth)
	upReq.Header.Set("Content-Type", "application/octet-stream")
	upResp, err := client.Do(upReq)
	if err != nil {
		t.Fatalf("uplink POST failed: %v", err)
	}
	var upBody struct {
		OK            bool    `json:"ok"`
		BytesReceived int64   `json:"bytesReceived"`
		DurationMs    int64   `json:"durationMs"`
		UplinkMbps    float64 `json:"uplinkMbps"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&upBody)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || !upBody.OK || upBody.BytesReceived != int64(len(upPayload)) {
		t.Fatalf("unexpected uplink response: status=%d body=%+v", upResp.StatusCode, upBody)
	}

	// 7. Oversized raw uplink returns 413
	bigPayload := make([]byte, maxSpeedtestBytes+1024)
	bigReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/debug/speedtest", bytes.NewReader(bigPayload))
	bigReq.Header.Set("Authorization", auth)
	bigReq.Header.Set("Content-Type", "application/octet-stream")
	bigResp, err := client.Do(bigReq)
	if err != nil {
		t.Fatalf("oversized uplink POST failed: %v", err)
	}
	bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized uplink status=%d, want 413", bigResp.StatusCode)
	}

	// 8. JSON speedtest report logs desktop_speedtest under category=perf
	repJSON := `{"source":"ios","sourceId":"iphone-1","target":"local","transport":"tailscale","rttMs":280.5,"jitterMs":18.2,"downlinkMbps":42.5,"uplinkMbps":19.3,"probeBytes":1048576,"durationMs":850,"status":"ok"}`
	repReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/debug/speedtest", strings.NewReader(repJSON))
	repReq.Header.Set("Authorization", auth)
	repReq.Header.Set("Content-Type", "application/json")
	repResp, err := client.Do(repReq)
	if err != nil {
		t.Fatalf("report POST failed: %v", err)
	}
	repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK {
		t.Fatalf("report status=%d, want 200", repResp.StatusCode)
	}

	res := srv.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Limit: 50})
	var found bool
	for _, e := range res.Entries {
		if strings.HasPrefix(e.Message, "desktop_speedtest ") {
			found = true
			if e.Level != "warn" {
				t.Fatalf("expected warn level for rttMs=280.5, got %q", e.Level)
			}
			if e.Fields["transport"] != "tailscale" || e.Fields["downlinkMbps"] != "42.50" || e.Fields["uplinkMbps"] != "19.30" {
				t.Fatalf("unexpected speedtest fields: %+v", e.Fields)
			}
		}
	}
	if !found {
		t.Fatalf("desktop_speedtest perf entry not found in diaglog: %+v", res.Entries)
	}
}

func TestDesktopTelemetryEventsAndQoS(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0})

	// 1. QoS adaptation telemetry via QoSController -> logDesktopQoSAdapt
	now := time.Now()
	qos := desktop.NewQoSController(desktop.QoSOptions{
		RequestedPreset: "auto",
		Transport:       desktop.TransportWAN,
		Now:             func() time.Time { return now },
	})
	_ = qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: 40, DecodedFPS: 30})
	now = now.Add(2 * time.Second)
	act := qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: 420, DecodedFPS: 20, DroppedFrames: 5, QueueDepth: 5})
	if !act.BitrateChanged {
		t.Fatalf("expected QoS bitrate backoff on congestion, got %+v", act)
	}
	srv.logDesktopQoSAdapt("local", desktop.TransportWAN, act)

	// 2. Encode slow telemetry
	srv.logDesktopEncodeSlow(145, 3, 2, 1, act.NewBitrateKbps, 30, "h264")

	// 3. Input RTT telemetry via inputDispatcher
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	doneCh := make(chan struct{}, 1)
	disp := newInputDispatcher(ctx, func(_ context.Context, _ desktop.UnifiedInput) error {
		time.Sleep(135 * time.Millisecond)
		return nil
	}, func(_ uint64, _ bool, _ error) {
		select {
		case doneCh <- struct{}{}:
		default:
		}
	})
	disp.SetSlowInputHook(func(ev desktop.UnifiedInput, rttMs int64, queueDepth int, err error) {
		srv.logDesktopInputRTT("local", ev.Kind, rttMs, queueDepth, err)
	})
	if !disp.Enqueue(1, desktop.UnifiedInput{Kind: "click"}) {
		t.Fatalf("failed to enqueue click")
	}
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for slow input dispatch")
	}
	disp.Close()

	// 4. Still JPEG v2 loop emits desktop_session_open, desktop_capture_first_frame, desktop_session_close
	sampleJPEG := makeValidTestJPEG(t)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		sctx, scancel := context.WithCancel(r.Context())
		defer scancel()
		pw := newPriorityWSWriter(conn, 2*time.Second)
		srv.serveStillJPEGV2Loop(sctx, scancel, conn, "local", "medium", 1280, 720, "local/v2-jpeg", desktop.TransportLAN, 0,
			func(v any) error { return pw.WriteJSON(sctx, v) },
			func(bctx context.Context, p []byte) (time.Duration, error) { return pw.WriteBinary(bctx, p) },
			func(_ context.Context, _, _ int, _ string) (v2RemoteFrame, error) {
				return v2RemoteFrame{JPEG: sampleJPEG, Hash: "h1", State: "live", ImageWidth: 16, ImageHeight: 16, LogicalWidth: 16, LogicalHeight: 16}, nil
			},
		)
	}))
	defer wsSrv.Close()
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer dialCancel()
	wsConn, _, err := websocket.Dial(dialCtx, "ws"+strings.TrimPrefix(wsSrv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	// Read ready + first binary frame then close.
	for i := 0; i < 2; i++ {
		if _, _, rerr := wsConn.Read(dialCtx); rerr != nil {
			t.Fatalf("ws read %d failed: %v", i, rerr)
		}
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")

	// 5. Audio perf telemetry via local audio WS with mock AudioHub
	audioHub := desktop.NewAudioHub(func(actx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		onFrame(1000, make([]byte, 320))
		<-actx.Done()
		return actx.Err()
	})
	defer audioHub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{audioHub: audioHub}
	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		srv.serveLocalDesktopV2AudioWS(r.Context(), conn, "")
	}))
	defer audioSrv.Close()
	aConn, _, err := websocket.Dial(dialCtx, "ws"+strings.TrimPrefix(audioSrv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("audio ws dial failed: %v", err)
	}
	if _, _, rerr := aConn.Read(dialCtx); rerr != nil {
		t.Fatalf("audio frame read failed: %v", rerr)
	}
	_ = aConn.Close(websocket.StatusNormalClosure, "done")

	// Wait briefly for deferred close logs to flush.
	deadline := time.Now().Add(2 * time.Second)
	wantPrefixes := []string{
		"desktop_session_open ",
		"desktop_session_close ",
		"desktop_capture_first_frame ",
		"desktop_qos_adapt ",
		"desktop_encode_slow ",
		"desktop_input_rtt ",
		"desktop_audio_perf ",
	}
	for time.Now().Before(deadline) {
		entries := srv.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Limit: 100}).Entries
		seen := make(map[string]bool, len(wantPrefixes))
		for _, e := range entries {
			for _, p := range wantPrefixes {
				if strings.HasPrefix(e.Message, p) {
					seen[p] = true
				}
			}
		}
		if len(seen) == len(wantPrefixes) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	entries := srv.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Limit: 100}).Entries
	t.Fatalf("missing expected desktop telemetry events; got %d perf entries: %+v", len(entries), entries)
}

func TestDesktopTelemetryTraceAndSummary(t *testing.T) {
	t.Parallel()
	srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 0})
	const traceID = "ds_a1b2c3d4"

	now := time.Now()
	qos := desktop.NewQoSController(desktop.QoSOptions{
		RequestedPreset: "auto",
		Transport:       desktop.TransportWAN,
		Now:             func() time.Time { return now },
	})
	_ = qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: 40, DecodedFPS: 30})
	now = now.Add(2 * time.Second)
	act := qos.OnClientFeedback(desktop.QoSFeedback{RTTMs: 420, DecodedFPS: 20, DroppedFrames: 5, QueueDepth: 5})

	srv.logDesktopSessionOpenTrace(traceID, 120, "local", "v2_local", desktop.TransportLAN, "h264", "medium", 60, "ok", "", "SCK", "true")
	srv.logDesktopSessionCloseTrace(traceID, 5000, "local", "closed", 300, 102400, 2)
	srv.logDesktopCaptureFirstFrameTrace(traceID, 85, "sck/h264", "h264", 1280, 720, 60, 4500)
	srv.logDesktopQoSAdaptTrace(traceID, "local", desktop.TransportWAN, act)
	srv.logDesktopWSWriteSlowTrace(traceID, 130, 1, 2, 1, 4500, 60, "h264")
	srv.logDesktopInputRTTTrace(traceID, "local", "click", 140, 0, nil)

	entries := srv.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Query: traceID, Limit: 50}).Entries
	seen := make(map[string]map[string]string)
	for _, e := range entries {
		for _, prefix := range []string{
			"desktop_session_open ",
			"desktop_session_close ",
			"desktop_capture_first_frame ",
			"desktop_qos_adapt ",
			"desktop_ws_write_slow ",
			"desktop_input_rtt ",
		} {
			if strings.HasPrefix(e.Message, prefix) {
				seen[prefix] = e.Fields
			}
		}
	}
	for _, prefix := range []string{
		"desktop_session_open ",
		"desktop_session_close ",
		"desktop_capture_first_frame ",
		"desktop_qos_adapt ",
		"desktop_ws_write_slow ",
		"desktop_input_rtt ",
	} {
		f, ok := seen[prefix]
		if !ok {
			t.Fatalf("missing %q with traceId=%s", prefix, traceID)
		}
		if f["traceId"] != traceID {
			t.Fatalf("%q traceId=%q, want %q", prefix, f["traceId"], traceID)
		}
	}
	if seen["desktop_session_open "]["capture"] != "SCK" || seen["desktop_session_open "]["hw"] != "true" {
		t.Fatalf("unexpected open pipeline fields: %+v", seen["desktop_session_open "])
	}
	if seen["desktop_ws_write_slow "]["wsWriteMs"] != "130" {
		t.Fatalf("expected wsWriteMs=130, got %+v", seen["desktop_ws_write_slow "])
	}
	if _, hasEncodeMs := seen["desktop_ws_write_slow "]["encodeMs"]; hasEncodeMs {
		t.Fatalf("unexpected encodeMs field on desktop_ws_write_slow: %+v", seen["desktop_ws_write_slow "])
	}

	req := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws?net=cellular", nil)
	req.RemoteAddr = "192.168.1.10:50000"
	if got := classifyTransportClass(req); got != desktop.TransportCellular {
		t.Fatalf("classifyTransportClass(cellular query) = %q, want cellular", got)
	}
	reqHdr := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/video/ws", nil)
	reqHdr.RemoteAddr = "192.168.1.10:50000"
	reqHdr.Header.Set(desktopv2.HeaderClientTransportClass, string(desktop.TransportTailscale))
	if got := classifyTransportClass(reqHdr); got != desktop.TransportTailscale {
		t.Fatalf("classifyTransportClass(header hint) = %q, want tailscale", got)
	}

	keyWire, err := v2wire.EncodeFrame(v2wire.FrameHeader{MsgType: V2MsgVideoFrame, Codec: V2CodecH264, Flags: V2FlagKey, Width: 16, Height: 16}, []byte{0})
	if err != nil {
		t.Fatalf("encode key frame: %v", err)
	}
	idleWire, err := v2wire.EncodeFrame(v2wire.FrameHeader{MsgType: V2MsgVideoFrame, Codec: V2CodecH264, Flags: V2FlagIdleHeartbeat, Width: 16, Height: 16}, []byte{0})
	if err != nil {
		t.Fatalf("encode idle frame: %v", err)
	}
	if actv, idle, key := classifyWireVideoFrame(keyWire); !actv || idle || !key {
		t.Fatalf("classifyWireVideoFrame(key) = (%v,%v,%v), want (true,false,true)", actv, idle, key)
	}
	if actv, idle, key := classifyWireVideoFrame(idleWire); actv || !idle || key {
		t.Fatalf("classifyWireVideoFrame(idle) = (%v,%v,%v), want (false,true,false)", actv, idle, key)
	}

	sampleJPEG := makeValidTestJPEG(t)
	const jpegTraceID = "ds_feed1234"
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		sctx, scancel := context.WithCancel(r.Context())
		defer scancel()
		pw := newPriorityWSWriter(conn, 2*time.Second)
		tr := newDesktopConnectTrace(jpegTraceID, "node:test", desktop.TransportLAN)
		srv.serveStillJPEGV2LoopWithTrace(sctx, scancel, conn, "node:test", "medium", 1280, 720, "node/v2-jpeg", desktop.TransportLAN, 0,
			func(v any) error { return pw.WriteJSON(sctx, v) },
			func(bctx context.Context, p []byte) (time.Duration, error) { return pw.WriteBinary(bctx, p) },
			tr,
			func(_ context.Context, _, _ int, _ string) (v2RemoteFrame, error) {
				return v2RemoteFrame{JPEG: sampleJPEG, Hash: "h1", State: "live", ImageWidth: 16, ImageHeight: 16, LogicalWidth: 16, LogicalHeight: 16}, nil
			},
		)
	}))
	defer wsSrv.Close()
	dctx, dcancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer dcancel()
	wsConn, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, _, rerr := wsConn.Read(dctx); rerr != nil {
			t.Fatalf("ws read %d failed: %v", i, rerr)
		}
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")

	deadline := time.Now().Add(2 * time.Second)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	var summaries []diaglog.Entry
	for time.Now().Before(deadline) {
		summaries = nil
		for _, e := range srv.diagLogs().Query(diaglog.QueryFilter{Category: "perf", Query: jpegTraceID, Limit: 50}).Entries {
			if e.Message == "desktop_session_summary" {
				summaries = append(summaries, e)
			}
		}
		if len(summaries) > 0 {
			break
		}
		<-tick.C
	}
	if len(summaries) != 1 {
		t.Fatalf("expected exactly 1 desktop_session_summary for %s, got %d: %+v", jpegTraceID, len(summaries), summaries)
	}
	sf := summaries[0].Fields
	if sf["side"] != "server" || sf["traceId"] != jpegTraceID || len(sf) > v2wire.MaxSessionSummaryFields {
		t.Fatalf("unexpected desktop_session_summary fields (%d): %+v", len(sf), sf)
	}
}
