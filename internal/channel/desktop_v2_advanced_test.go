package channel

import (
	"bot-hub/internal/desktop"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var testMinimalPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}

func TestDesktopV2FilesUploadListDownloadAndSecurity(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"files-tok"},"bots":[{"id":"a","name":"A"}]}`)
	transferDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	srv.v2LocalHooks = &desktopV2LocalHooks{transferDir: transferDir}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	authHeader := "Bearer files-tok"

	// 1. Auth guard check (unauthenticated rejected).
	unauthResp, err := http.Get(ts.URL + "/api/desktop/v2/files/list?target=local")
	if err != nil {
		t.Fatalf("unauth list: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthResp.StatusCode)
	}

	// 2. Multipart upload.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "report.txt")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write([]byte("hello multipart"))
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/desktop/v2/files/upload?target=local", &mpBuf)
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("multipart upload: %v", err)
	}
	var up1 struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&up1)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !up1.OK || up1.Name != "report.txt" || up1.Size != 15 {
		t.Fatalf("unexpected multipart upload response: status=%d body=%+v", resp.StatusCode, up1)
	}

	// 3. Raw upload with colliding name -> auto-deduplicated to "report (1).txt".
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/desktop/v2/files/upload?target=local", strings.NewReader("second copy"))
	req2.Header.Set("Authorization", authHeader)
	req2.Header.Set("X-Filename", "report.txt")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("raw upload: %v", err)
	}
	var up2 struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&up2)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !up2.OK || up2.Name != "report (1).txt" || up2.Size != 11 {
		t.Fatalf("unexpected dedup upload response: status=%d body=%+v", resp2.StatusCode, up2)
	}

	// 4. Reject path traversal filenames on upload.
	for _, badName := range []string{"../evil.txt", "a/b.txt", "..", ".", ""} {
		badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/desktop/v2/files/upload?target=local", strings.NewReader("x"))
		badReq.Header.Set("Authorization", authHeader)
		if badName != "" {
			badReq.Header.Set("X-Filename", badName)
		}
		badResp, rerr := http.DefaultClient.Do(badReq)
		if rerr != nil {
			t.Fatalf("bad upload %q: %v", badName, rerr)
		}
		badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad filename %q, got %d", badName, badResp.StatusCode)
		}
	}

	// 5. List files.
	listReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/desktop/v2/files/list?target=local", nil)
	listReq.Header.Set("Authorization", authHeader)
	listResp, err := http.DefaultClient.Do(listReq)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var listBody struct {
		OK    bool                 `json:"ok"`
		Dir   string               `json:"dir"`
		Files []v2TransferFileInfo `json:"files"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK || !listBody.OK || len(listBody.Files) != 2 {
		t.Fatalf("unexpected list response: status=%d body=%+v", listResp.StatusCode, listBody)
	}

	// 6. Download valid file with Content-Disposition: attachment.
	dlReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/desktop/v2/files/download?target=local&name="+url.QueryEscape("report.txt"), nil)
	dlReq.Header.Set("Authorization", authHeader)
	dlResp, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || string(dlBytes) != "hello multipart" {
		t.Fatalf("unexpected download: status=%d body=%q", dlResp.StatusCode, string(dlBytes))
	}
	if cd := dlResp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "report.txt") {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}

	// 7. Symlink escape and path traversal blocked on download.
	symlinkPath := filepath.Join(transferDir, "escape.txt")
	if err := os.Symlink(outsideSecret, symlinkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	for _, bad := range []string{"../secret.txt", "escape.txt", ".."} {
		tReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/desktop/v2/files/download?target=local&name="+url.QueryEscape(bad), nil)
		tReq.Header.Set("Authorization", authHeader)
		tResp, terr := http.DefaultClient.Do(tReq)
		if terr != nil {
			t.Fatalf("traversal test %q: %v", bad, terr)
		}
		tResp.Body.Close()
		if tResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for traversal/symlink %q, got %d", bad, tResp.StatusCode)
		}
	}
}

func TestDesktopV2AudioWSStreamingAndUnavailable(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"audio-tok"},"bots":[{"id":"a","name":"A"}]}`)
	hub := desktop.NewAudioHub(func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		var pts uint64 = 42000
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				onFrame(pts, []byte{0xaa, 0xbb, 0xcc, 0xdd})
				pts += 20000
			}
		}
	})
	defer hub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{audioHub: hub}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/audio/ws?target=local"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer audio-tok"}}})
	if err != nil {
		t.Fatalf("dial audio ws: %v", err)
	}
	msgType, raw, err := conn.Read(ctx)
	conn.CloseNow()
	if err != nil {
		t.Fatalf("read audio frame: %v", err)
	}
	if msgType != websocket.MessageBinary {
		t.Fatalf("expected binary audio frame, got %v", msgType)
	}
	f, err := desktop.DecodeV2AudioFrame(raw)
	if err != nil {
		t.Fatalf("decode audio frame: %v", err)
	}
	if f.Version != 0x02 || f.Codec != 0x01 || f.Channels != 1 || f.SampleRate != 24000 || !bytes.Equal(f.PCM16LE, []byte{0xaa, 0xbb, 0xcc, 0xdd}) {
		t.Fatalf("unexpected audio frame: %+v", f)
	}

	// Unavailable audio sends structured JSON error with code=audio_unavailable.
	srv2, _ := newTestServer(t, `{"http":{"apiToken":"audio-tok"},"bots":[{"id":"a","name":"A"}]}`)
	unavailHub := desktop.NewAudioHub(func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		return desktop.ErrAudioUnavailable
	})
	defer unavailHub.Close()
	srv2.v2LocalHooks = &desktopV2LocalHooks{audioHub: unavailHub}
	ts2 := httptest.NewServer(srv2.srv.Handler)
	defer ts2.Close()

	ctx2, cancel2 := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel2()
	wsURL2 := "ws" + strings.TrimPrefix(ts2.URL, "http") + "/api/desktop/v2/audio/ws?target=local"
	conn2, _, err := websocket.Dial(ctx2, wsURL2, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer audio-tok"}}})
	if err != nil {
		t.Fatalf("dial unavailable audio ws: %v", err)
	}
	defer conn2.CloseNow()
	mt2, raw2, err := conn2.Read(ctx2)
	if err != nil {
		t.Fatalf("read error msg: %v", err)
	}
	if mt2 != websocket.MessageText {
		t.Fatalf("expected text error message, got %v", mt2)
	}
	var errMsg V2ErrorMsg
	if err := json.Unmarshal(raw2, &errMsg); err != nil || errMsg.Type != "error" || errMsg.Code != ErrCodeAudioUnavailable {
		t.Fatalf("unexpected audio error message: %s (%v)", string(raw2), err)
	}
}

func TestDesktopV2ControlAdvancedInteractions(t *testing.T) {
	oldCursorInterval := v2CursorPollInterval
	oldClipInterval := v2ClipboardWatchIntervalPoll
	v2CursorPollInterval = 25 * time.Millisecond
	v2ClipboardWatchIntervalPoll = 30 * time.Millisecond
	t.Cleanup(func() {
		v2CursorPollInterval = oldCursorInterval
		v2ClipboardWatchIntervalPoll = oldClipInterval
	})

	srv, _ := newTestServer(t, `{"http":{"apiToken":"adv-tok"},"bots":[{"id":"a","name":"A"}]}`)

	var mu sync.Mutex
	activeDisp := "disp-1"
	cursorSeq := []string{"default", "default", "pointer", "pointer", "text"}
	cursorIdx := 0
	var clipText string
	var clipPNG []byte
	var receivedInputs []desktop.UnifiedInput
	curtainOn := false
	var curtainHistory []bool
	var lockCalled atomic.Int32
	var wakeCalled atomic.Int32
	const secretOSPassword = "vault-super-secret-os-pass"

	makeMetrics := func(dispID string) desktop.DisplayMetrics {
		if dispID == "disp-2" {
			return desktop.DisplayMetrics{
				LogicalX: 1440, LogicalY: 0, LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 3840, PixelHeight: 2160,
				ActiveDisplayID: "disp-2",
				Displays: []desktop.DisplayInfo{
					{ID: "disp-1", Index: 0, Name: "Built-in", Width: 2880, Height: 1800, LogicalWidth: 1440, LogicalHeight: 900, Primary: true, Active: false},
					{ID: "disp-2", Index: 1, Name: "External", Width: 3840, Height: 2160, LogicalWidth: 1920, LogicalHeight: 1080, LogicalX: 1440, Active: true},
				},
			}
		}
		return desktop.DisplayMetrics{
			LogicalX: 0, LogicalY: 0, LogicalWidth: 1440, LogicalHeight: 900, PixelWidth: 2880, PixelHeight: 1800,
			ActiveDisplayID: "disp-1",
			Displays: []desktop.DisplayInfo{
				{ID: "disp-1", Index: 0, Name: "Built-in", Width: 2880, Height: 1800, LogicalWidth: 1440, LogicalHeight: 900, Primary: true, Active: true},
				{ID: "disp-2", Index: 1, Name: "External", Width: 3840, Height: 2160, LogicalWidth: 1920, LogicalHeight: 1080, LogicalX: 1440, Active: false},
			},
		}
	}

	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(ctx context.Context, slot string) desktop.DisplayMetrics {
			mu.Lock()
			defer mu.Unlock()
			return makeMetrics(activeDisp)
		},
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error {
			mu.Lock()
			receivedInputs = append(receivedInputs, ev)
			mu.Unlock()
			return nil
		},
		cursorShape: func() (string, bool) {
			mu.Lock()
			defer mu.Unlock()
			if cursorIdx >= len(cursorSeq) {
				return cursorSeq[len(cursorSeq)-1], true
			}
			s := cursorSeq[cursorIdx]
			cursorIdx++
			return s, true
		},
		clipboardGet: func(ctx context.Context, slot string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			return clipText, nil
		},
		clipboardSet: func(ctx context.Context, slot, text string) error {
			mu.Lock()
			clipText = text
			mu.Unlock()
			return nil
		},
		clipboardGetPNG: func(ctx context.Context, slot string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]byte(nil), clipPNG...), nil
		},
		clipboardSetPNG: func(ctx context.Context, slot string, pngData []byte) error {
			mu.Lock()
			clipPNG = append([]byte(nil), pngData...)
			mu.Unlock()
			return nil
		},
		switchDisplay: func(ctx context.Context, slot, displayID string) (desktop.DisplayMetrics, error) {
			mu.Lock()
			activeDisp = displayID
			mu.Unlock()
			return makeMetrics(displayID), nil
		},
		resizeDisplay: func(ctx context.Context, slot string, width, height int, scale float64) (desktop.DisplayMetrics, bool, error) {
			return desktop.DisplayMetrics{LogicalWidth: float64(width), LogicalHeight: float64(height), PixelWidth: width, PixelHeight: height, ActiveDisplayID: activeDisp}, true, nil
		},
		setCurtain: func(ctx context.Context, slot string, enabled bool) error {
			mu.Lock()
			curtainOn = enabled
			curtainHistory = append(curtainHistory, enabled)
			mu.Unlock()
			return nil
		},
		curtainActive: func(slot string) bool {
			mu.Lock()
			defer mu.Unlock()
			return curtainOn
		},
		lockScreen: func(ctx context.Context) error {
			lockCalled.Add(1)
			return nil
		},
		wakeDisplay: func(ctx context.Context) error {
			wakeCalled.Add(1)
			return nil
		},
		osPassword: func() string { return secretOSPassword },
	}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer adv-tok"}}})
	if err != nil {
		t.Fatalf("dial control ws: %v", err)
	}

	// Collect incoming messages in background so tests never deadlock.
	msgCh := make(chan []byte, 64)
	go func() {
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				close(msgCh)
				return
			}
			// Security invariant: Vault password must NEVER appear on the wire!
			if bytes.Contains(raw, []byte(secretOSPassword)) {
				t.Errorf("SECURITY VIOLATION: OS password leaked over control/ws: %s", string(raw))
			}
			msgCh <- append([]byte(nil), raw...)
		}
	}()

	waitMsg := func(desc string, match func([]byte) bool) []byte {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case raw, ok := <-msgCh:
				if !ok {
					t.Fatalf("ws closed while waiting for %s", desc)
				}
				if match(raw) {
					return raw
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", desc)
			}
		}
	}

	sendMsg := func(v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatalf("write ws: %v", err)
		}
	}

	// 1. Hello contains Displays and ActiveDisplayID.
	helloRaw := waitMsg("hello", func(b []byte) bool {
		var m V2ControlHelloMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "hello"
	})
	var hello V2ControlHelloMsg
	_ = json.Unmarshal(helloRaw, &hello)
	if hello.ActiveDisplayID != "disp-1" || len(hello.Displays) != 2 {
		t.Fatalf("expected displays in hello, got %+v", hello)
	}

	// 2. Cursor shape emits on change.
	waitMsg("cursor_shape text", func(b []byte) bool {
		var m V2CursorShapeMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "cursor_shape" && m.Shape == "text"
	})

	// 3. Switch display broadcasts display_metrics + input_ack.
	sendMsg(V2ControlClientMsg{Type: "switch_display", ID: 10, DisplayID: "disp-2"})
	waitMsg("display_metrics disp-2", func(b []byte) bool {
		var m V2DisplayMetricsMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "display_metrics" && m.ActiveDisplayID == "disp-2"
	})
	waitMsg("switch_display ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 10 && m.OK
	})

	// 4. Image clipboard set (valid PNG) + invalid PNG rejection + auto-clipboard push.
	sendMsg(V2ControlClientMsg{Type: "clipboard_set", ID: 11, MIME: "image/png", ImageBase64: base64.StdEncoding.EncodeToString(testMinimalPNG)})
	waitMsg("clipboard_set png ack", func(b []byte) bool {
		var m V2ClipboardDataMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "clipboard_data" && m.ID == 11 && m.OK && m.MIME == "image/png"
	})
	sendMsg(V2ControlClientMsg{Type: "clipboard_set", ID: 12, MIME: "image/png", ImageBase64: base64.StdEncoding.EncodeToString([]byte("not-a-png"))})
	waitMsg("clipboard_set invalid png", func(b []byte) bool {
		var m V2ClipboardDataMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "clipboard_data" && m.ID == 12 && !m.OK
	})

	// Simulate remote host copying a new PNG -> auto-pushed with auto=true.
	newPNG := append(append([]byte(nil), testMinimalPNG...), 0x42)
	mu.Lock()
	clipPNG = newPNG
	mu.Unlock()
	waitMsg("auto clipboard png", func(b []byte) bool {
		var m V2ClipboardDataMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "clipboard_data" && m.Auto && m.MIME == "image/png" && m.ImageBase64 == base64.StdEncoding.EncodeToString(newPNG)
	})

	// 5. Dynamic resize_display.
	sendMsg(V2ControlClientMsg{Type: "resize_display", ID: 13, Width: 1600, Height: 900, Scale: 2})
	waitMsg("resize_display ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 13 && m.OK
	})

	// 6. Relative mouse, gesture, and stylus inputs.
	sendMsg(V2ControlClientMsg{Type: "input", ID: 14, Event: &V2InputEvent{Kind: "gesture", Gesture: "mission_control"}})
	waitMsg("gesture ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 14 && m.OK
	})

	// 7. Curtain enable + session_options lockOnDisconnect + wake_unlock.
	tTrue := true
	sendMsg(V2ControlClientMsg{Type: "curtain", ID: 15, Enabled: &tTrue})
	waitMsg("screen_state curtainActive", func(b []byte) bool {
		var m V2ScreenStateMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "screen_state" && m.CurtainActive
	})
	waitMsg("curtain ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 15 && m.OK
	})

	sendMsg(V2ControlClientMsg{Type: "session_options", ID: 16, LockOnDisconnect: &tTrue})
	waitMsg("session_options ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 16 && m.OK
	})

	sendMsg(V2ControlClientMsg{Type: "wake_unlock", ID: 17})
	waitMsg("wake_unlock ack", func(b []byte) bool {
		var m V2InputAckMsg
		return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 17 && m.OK
	})
	if wakeCalled.Load() != 1 {
		t.Fatalf("expected wakeDisplay called once, got %d", wakeCalled.Load())
	}
	mu.Lock()
	foundPW, foundEnter := false, false
	for _, ev := range receivedInputs {
		if ev.Kind == "text" && ev.Text == secretOSPassword {
			foundPW = true
		}
		if ev.Kind == "key" && ev.Key == "Enter" {
			foundEnter = true
		}
	}
	mu.Unlock()
	if !foundPW || !foundEnter {
		t.Fatalf("expected wake_unlock to inject OS password + Enter, foundPW=%v foundEnter=%v", foundPW, foundEnter)
	}

	// 8. Disconnect -> curtain auto-restored to false AND lockScreen triggered!
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		restored := !curtainOn && len(curtainHistory) >= 2 && !curtainHistory[len(curtainHistory)-1]
		mu.Unlock()
		if restored && lockCalled.Load() == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	t.Fatalf("expected curtain auto-restore and lockScreen on disconnect; curtainOn=%v history=%v lockCalls=%d", curtainOn, curtainHistory, lockCalled.Load())
	mu.Unlock()
}

func TestDesktopV2ControlSecurityGuardsAndRelativeCoalescing(t *testing.T) {
	t.Parallel()

	// 1. Relative mouse delta coalescing in inputDispatcher.
	block := make(chan struct{})
	var mu sync.Mutex
	var got []desktop.UnifiedInput
	disp := newInputDispatcher(context.Background(), func(ctx context.Context, ev desktop.UnifiedInput) error {
		if ev.Kind == "click" {
			<-block
		}
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
		return nil
	}, nil)
	defer disp.Close()

	// Block the dispatcher worker on a discrete click so subsequent relative moves coalesce.
	disp.Enqueue(1, desktop.UnifiedInput{Kind: "click", Button: "left"})
	time.Sleep(15 * time.Millisecond)
	disp.Enqueue(2, desktop.UnifiedInput{Kind: "move", Relative: true, DX: 10, DY: -4})
	disp.Enqueue(3, desktop.UnifiedInput{Kind: "move", Relative: true, DX: 7, DY: 9})
	close(block)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(got) < 2 {
		mu.Unlock()
		t.Fatalf("expected click + coalesced relative move, got %+v", got)
	}
	rel := got[len(got)-1]
	mu.Unlock()
	if !rel.Relative || rel.DX != 17 || rel.DY != 5 {
		t.Fatalf("expected coalesced relative move DX=17 DY=5, got %+v", rel)
	}

	// 2. streamInputDisabled blocks switch_display, resize_display, curtain, wake_unlock.
	srv, _ := newTestServer(t, `{"http":{"apiToken":"sec-tok"},"bots":[{"id":"a","name":"A"}]}`)
	eng, err := srv.localDeskPool().ForSlot("")
	if err != nil {
		t.Fatalf("ForSlot: %v", err)
	}
	_ = eng.SetStreamInput(context.Background(), false)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(ctx context.Context, slot string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1280, LogicalHeight: 720, PixelWidth: 1280, PixelHeight: 720}
		},
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
	}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer sec-tok"}}})
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.CloseNow()
	_, _, _ = conn.Read(ctx) // hello

	tTrue := true
	cmds := []V2ControlClientMsg{
		{Type: "switch_display", ID: 1, DisplayID: "disp-2"},
		{Type: "resize_display", ID: 2, Width: 1024, Height: 768, Scale: 1},
		{Type: "curtain", ID: 3, Enabled: &tTrue},
		{Type: "wake_unlock", ID: 4},
		{Type: "type_text", ID: 5, Text: "hello"},
		{Type: "release_all", ID: 6},
	}
	for _, cmd := range cmds {
		b, _ := json.Marshal(cmd)
		if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatalf("write %s: %v", cmd.Type, err)
		}
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				t.Fatalf("read ack for %s: %v", cmd.Type, rerr)
			}
			var ack V2InputAckMsg
			if json.Unmarshal(raw, &ack) == nil && ack.Type == "input_ack" && ack.ID == cmd.ID {
				if ack.OK || ack.Code != ErrCodeInputDisabled {
					t.Fatalf("%s: expected input_disabled, got %+v", cmd.Type, ack)
				}
				break
			}
		}
	}
}

func TestDesktopV2FilesPeerProxyParity(t *testing.T) {
	t.Parallel()
	peerTransferDir := t.TempDir()
	peerSrv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "peer-files-tok"},
		"desktop": {"allowPeerView": true, "allowPeerControl": true},
		"bots": [{"id": "p", "name": "P"}]
	}`)
	peerSrv.v2LocalHooks = &desktopV2LocalHooks{transferDir: peerTransferDir}
	peerTS := httptest.NewServer(peerSrv.srv.Handler)
	defer peerTS.Close()

	roPeerSrv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "ro-peer-tok"},
		"desktop": {"allowPeerView": true, "allowPeerControl": false},
		"bots": [{"id": "r", "name": "R"}]
	}`)
	roPeerSrv.v2LocalHooks = &desktopV2LocalHooks{transferDir: t.TempDir()}
	roPeerTS := httptest.NewServer(roPeerSrv.srv.Handler)
	defer roPeerTS.Close()

	activeSrv, _ := newTestServer(t, fmt.Sprintf(`{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "active-files-tok"},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "mac-mini", "label": "Mac Mini", "url": %q, "token": "peer-files-tok"},
				{"id": "mac-ro", "label": "Mac RO", "url": %q, "token": "ro-peer-tok"}
			]
		}
	}`, peerTS.URL, roPeerTS.URL))
	activeTS := httptest.NewServer(activeSrv.srv.Handler)
	defer activeTS.Close()

	authHeader := "Bearer active-files-tok"

	// 1. Multipart upload via ?target=peer:mac-mini -> proxies to /api/peer/desktop/v2/files/upload.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "proxied.txt")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write([]byte("proxied multipart body"))
	_ = mw.Close()

	upReq, _ := http.NewRequest(http.MethodPost, activeTS.URL+"/api/desktop/v2/files/upload?target=peer:mac-mini", &mpBuf)
	upReq.Header.Set("Authorization", authHeader)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("peer multipart upload: %v", err)
	}
	var upBody struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&upBody)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || !upBody.OK || upBody.Name != "proxied.txt" || upBody.Size != 22 {
		t.Fatalf("unexpected peer multipart upload: status=%d body=%+v", upResp.StatusCode, upBody)
	}

	// 2. Raw upload via ?target=host:mac-mini with X-Filename header.
	rawReq, _ := http.NewRequest(http.MethodPost, activeTS.URL+"/api/desktop/v2/files/upload?target=host:mac-mini", strings.NewReader("raw-peer-data"))
	rawReq.Header.Set("Authorization", authHeader)
	rawReq.Header.Set("X-Filename", "raw.bin")
	rawReq.Header.Set("Content-Type", "application/octet-stream")
	rawResp, err := http.DefaultClient.Do(rawReq)
	if err != nil {
		t.Fatalf("peer raw upload: %v", err)
	}
	rawResp.Body.Close()
	if rawResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for peer raw upload, got %d", rawResp.StatusCode)
	}

	// 3. List via ?target=peer:mac-mini returns both uploaded files on peer.
	listReq, _ := http.NewRequest(http.MethodGet, activeTS.URL+"/api/desktop/v2/files/list?target=peer:mac-mini", nil)
	listReq.Header.Set("Authorization", authHeader)
	listResp, err := http.DefaultClient.Do(listReq)
	if err != nil {
		t.Fatalf("peer list: %v", err)
	}
	var listBody struct {
		OK    bool                 `json:"ok"`
		Files []v2TransferFileInfo `json:"files"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK || !listBody.OK || len(listBody.Files) != 2 {
		t.Fatalf("unexpected peer list: status=%d body=%+v", listResp.StatusCode, listBody)
	}

	// 4. Download via ?target=peer:mac-mini preserves Content-Disposition & X-Content-Type-Options.
	dlReq, _ := http.NewRequest(http.MethodGet, activeTS.URL+"/api/desktop/v2/files/download?target=peer:mac-mini&name="+url.QueryEscape("proxied.txt"), nil)
	dlReq.Header.Set("Authorization", authHeader)
	dlResp, err := http.DefaultClient.Do(dlReq)
	if err != nil {
		t.Fatalf("peer download: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || string(dlBytes) != "proxied multipart body" {
		t.Fatalf("unexpected peer download: status=%d body=%q", dlResp.StatusCode, string(dlBytes))
	}
	if cd := dlResp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, "proxied.txt") {
		t.Fatalf("unexpected proxied Content-Disposition: %q", cd)
	}
	if xcto := dlResp.Header.Get("X-Content-Type-Options"); xcto != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", xcto)
	}

	// 5. Read-only peer (allowPeerControl=false) rejects upload with 403 peer_control_disabled while allowing list.
	roUpReq, _ := http.NewRequest(http.MethodPost, activeTS.URL+"/api/desktop/v2/files/upload?target=peer:mac-ro", strings.NewReader("denied"))
	roUpReq.Header.Set("Authorization", authHeader)
	roUpReq.Header.Set("X-Filename", "denied.txt")
	roUpResp, err := http.DefaultClient.Do(roUpReq)
	if err != nil {
		t.Fatalf("ro peer upload: %v", err)
	}
	var roErr struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(roUpResp.Body).Decode(&roErr)
	roUpResp.Body.Close()
	if roUpResp.StatusCode != http.StatusForbidden || roErr.Code != ErrCodePeerControlDisabled {
		t.Fatalf("expected 403 peer_control_disabled, got status=%d code=%q", roUpResp.StatusCode, roErr.Code)
	}
}

func TestDesktopV2ControlTypeTextReleaseAllRefreshStreamAndPeerProxy(t *testing.T) {
	oldCursorInterval := v2CursorPollInterval
	v2CursorPollInterval = 25 * time.Millisecond
	t.Cleanup(func() { v2CursorPollInterval = oldCursorInterval })

	var mu sync.Mutex
	var typedTexts []string
	var releaseAllCalls atomic.Int32
	var refreshStreamCalls atomic.Int32
	activeDisp := "disp-1"
	curtainOn := false

	makeMetrics := func(dispID string) desktop.DisplayMetrics {
		return desktop.DisplayMetrics{
			LogicalWidth: 1920, LogicalHeight: 1080, PixelWidth: 1920, PixelHeight: 1080,
			ActiveDisplayID: dispID,
			Displays: []desktop.DisplayInfo{
				{ID: "disp-1", Index: 0, Name: "Primary", Width: 1920, Height: 1080, LogicalWidth: 1920, LogicalHeight: 1080, Primary: true, Active: dispID == "disp-1"},
				{ID: "disp-2", Index: 1, Name: "Secondary", Width: 2560, Height: 1440, LogicalWidth: 2560, LogicalHeight: 1440, Active: dispID == "disp-2"},
			},
		}
	}

	peerSrv, _ := newTestServer(t, `{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "peer-ctrl-tok"},
		"desktop": {"allowPeerView": true, "allowPeerControl": true},
		"bots": [{"id": "p", "name": "P"}]
	}`)
	peerSrv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(ctx context.Context, slot string) desktop.DisplayMetrics {
			mu.Lock()
			defer mu.Unlock()
			return makeMetrics(activeDisp)
		},
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error {
			if ev.Kind == "text" {
				mu.Lock()
				typedTexts = append(typedTexts, ev.Text)
				mu.Unlock()
			}
			return nil
		},
		releaseAll: func(ctx context.Context, slot string) error {
			releaseAllCalls.Add(1)
			return nil
		},
		refreshStream: func(slot string) {
			refreshStreamCalls.Add(1)
		},
		cursorShape: func() (string, bool) {
			return "pointer", true
		},
		switchDisplay: func(ctx context.Context, slot, displayID string) (desktop.DisplayMetrics, error) {
			mu.Lock()
			activeDisp = displayID
			mu.Unlock()
			return makeMetrics(displayID), nil
		},
		resizeDisplay: func(ctx context.Context, slot string, width, height int, scale float64) (desktop.DisplayMetrics, bool, error) {
			return desktop.DisplayMetrics{LogicalWidth: float64(width), LogicalHeight: float64(height), PixelWidth: width, PixelHeight: height, ActiveDisplayID: activeDisp}, true, nil
		},
		setCurtain: func(ctx context.Context, slot string, enabled bool) error {
			mu.Lock()
			curtainOn = enabled
			mu.Unlock()
			return nil
		},
		curtainActive: func(slot string) bool {
			mu.Lock()
			defer mu.Unlock()
			return curtainOn
		},
	}
	peerTS := httptest.NewServer(peerSrv.srv.Handler)
	defer peerTS.Close()

	activeSrv, _ := newTestServer(t, fmt.Sprintf(`{
		"http": {"host": "127.0.0.1", "port": 0, "apiToken": "active-ctrl-tok"},
		"bots": [{"id": "a", "name": "A"}],
		"sync": {
			"peers": [
				{"id": "mac-mini", "label": "Mac Mini", "url": %q, "token": "peer-ctrl-tok"}
			]
		}
	}`, peerTS.URL))
	activeTS := httptest.NewServer(activeSrv.srv.Handler)
	defer activeTS.Close()

	runControlSuite := func(t *testing.T, wsURL, bearer string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + bearer}}})
		if err != nil {
			t.Fatalf("dial %s: %v", wsURL, err)
		}
		defer conn.CloseNow()

		msgCh := make(chan []byte, 64)
		go func() {
			for {
				_, raw, rerr := conn.Read(ctx)
				if rerr != nil {
					close(msgCh)
					return
				}
				msgCh <- append([]byte(nil), raw...)
			}
		}()

		waitMsg := func(desc string, match func([]byte) bool) []byte {
			t.Helper()
			deadline := time.After(3 * time.Second)
			for {
				select {
				case raw, ok := <-msgCh:
					if !ok {
						t.Fatalf("ws closed while waiting for %s", desc)
					}
					if match(raw) {
						return raw
					}
				case <-deadline:
					t.Fatalf("timed out waiting for %s", desc)
				}
			}
		}
		sendMsg := func(v any) {
			t.Helper()
			b, _ := json.Marshal(v)
			if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
				t.Fatalf("write ws: %v", err)
			}
		}

		// Hello + server-to-client cursor_shape push.
		waitMsg("hello", func(b []byte) bool {
			var m V2ControlHelloMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "hello" && len(m.Displays) == 2
		})
		waitMsg("cursor_shape pointer", func(b []byte) bool {
			var m V2CursorShapeMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "cursor_shape" && m.Shape == "pointer"
		})

		// type_text: valid UTF-8 accepted.
		sendMsg(V2ControlClientMsg{Type: "type_text", ID: 101, Text: "Hello caf\u00e9 \U0001F680"})
		waitMsg("type_text ok", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 101 && m.OK
		})

		// type_text: empty rejected with invalid_input.
		sendMsg(V2ControlClientMsg{Type: "type_text", ID: 102, Text: ""})
		waitMsg("type_text empty rejected", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 102 && !m.OK && m.Code == "invalid_input"
		})

		// type_text: >4096 runes rejected with invalid_input.
		sendMsg(V2ControlClientMsg{Type: "type_text", ID: 103, Text: strings.Repeat("a", 4097)})
		waitMsg("type_text too long rejected", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 103 && !m.OK && m.Code == "invalid_input"
		})

		// release_all: calls ReleaseAll and replies ok.
		beforeRel := releaseAllCalls.Load()
		sendMsg(V2ControlClientMsg{Type: "release_all", ID: 104})
		waitMsg("release_all ok", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 104 && m.OK
		})
		if releaseAllCalls.Load() != beforeRel+1 {
			t.Fatalf("expected releaseAll called once, got delta %d", releaseAllCalls.Load()-beforeRel)
		}

		// refresh_stream: triggers RestartAll and replies ok.
		beforeRef := refreshStreamCalls.Load()
		sendMsg(V2ControlClientMsg{Type: "refresh_stream", ID: 105})
		waitMsg("refresh_stream ok", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 105 && m.OK
		})
		for deadline := time.Now().Add(2 * time.Second); refreshStreamCalls.Load() != beforeRef+1 && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond) // archcheck:allow bounded polling for async RestartAll goroutine // archcheck:allow bounded poll for async refreshStream
		}
		if refreshStreamCalls.Load() != beforeRef+1 {
			t.Fatalf("expected refreshStream called once, got delta %d", refreshStreamCalls.Load()-beforeRef)
		}

		// switch_display + curtain forwarded cleanly.
		sendMsg(V2ControlClientMsg{Type: "switch_display", ID: 106, DisplayID: "disp-2"})
		waitMsg("display_metrics disp-2", func(b []byte) bool {
			var m V2DisplayMetricsMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "display_metrics" && m.ActiveDisplayID == "disp-2"
		})
		waitMsg("switch_display ok", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 106 && m.OK
		})

		tTrue := true
		sendMsg(V2ControlClientMsg{Type: "curtain", ID: 107, Enabled: &tTrue})
		waitMsg("screen_state curtainActive", func(b []byte) bool {
			var m V2ScreenStateMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "screen_state" && m.CurtainActive
		})
		waitMsg("curtain ok", func(b []byte) bool {
			var m V2InputAckMsg
			return json.Unmarshal(b, &m) == nil && m.Type == "input_ack" && m.ID == 107 && m.OK
		})
	}

	t.Run("local", func(t *testing.T) {
		wsURL := "ws" + strings.TrimPrefix(peerTS.URL, "http") + "/api/desktop/v2/control/ws?target=local"
		runControlSuite(t, wsURL, "peer-ctrl-tok")
	})

	t.Run("peer_proxy", func(t *testing.T) {
		mu.Lock()
		activeDisp = "disp-1"
		curtainOn = false
		mu.Unlock()
		wsURL := "ws" + strings.TrimPrefix(activeTS.URL, "http") + "/api/desktop/v2/control/ws?target=peer:mac-mini"
		runControlSuite(t, wsURL, "active-ctrl-tok")
	})

	mu.Lock()
	gotTyped := len(typedTexts)
	mu.Unlock()
	if gotTyped != 2 {
		t.Fatalf("expected 2 typed text invocations (local + peer proxy), got %d", gotTyped)
	}
}
