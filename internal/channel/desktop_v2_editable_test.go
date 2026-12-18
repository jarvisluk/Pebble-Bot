package channel

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"github.com/jarvisluk/pebble-kit/desktop/v2wire"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestV2InputEventToUnifiedPreservesClickCount(t *testing.T) {
	nx, ny := 0.25, 0.75
	ev, metrics := V2InputEvent{Kind: "double_click", NX: &nx, NY: &ny, Button: "left", ClickCount: 2}, V2DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: 1000, LogicalHeight: 800}
	u := v2InputEventToUnified(ev, metrics)
	tbFailIf(t, u.ClickCount != 2, "expected ClickCount=2, got %d", u.ClickCount)
	tbFailIf(t, u.X == nil || *u.X != 250 || u.Y == nil || *u.Y != 600, "unexpected resolved coordinates: x=%v y=%v", u.X, u.Y)
}
func TestDesktopV2ControlInputAckEditableHint(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-edit-tok"},"bots":[{"id":"a","name":"A"}]}`)
	var editableState atomic.Bool
	var probeCalls atomic.Int32
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(ctx context.Context, slot string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{LogicalWidth: 1440, LogicalHeight: 900, PixelWidth: 1440, PixelHeight: 900}
		},
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error { return nil },
		focusedEditable: func(ctx context.Context, slot string) (bool, bool) {
			probeCalls.Add(1)
			return editableState.Load(), true
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-edit-tok"}}})
	tbFailIf(t, err != nil, "dial control ws: %v", err)
	defer conn.CloseNow()
	_, helloRaw, err := conn.Read(ctx)
	tbFailIf(t, err != nil, "read hello: %v", err)
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(helloRaw, &hello); err != nil || hello.Type != "hello" {
		t.Fatalf("unexpected hello: %s (%v)", string(helloRaw), err)
	}
	readAck := func(wantID uint64) V2InputAckMsg {
		t.Helper()
		for {
			_, raw, rerr := conn.Read(ctx)
			tbFailIf(t, rerr != nil, "read ack %d: %v", wantID, rerr)
			var ack V2InputAckMsg
			if json.Unmarshal(raw, &ack) == nil && ack.Type == "input_ack" && ack.ID == wantID {
				return ack
			}
		}
	}
	readFocusEditable := func(wantID uint64) V2FocusEditableMsg {
		t.Helper()
		for {
			_, raw, rerr := conn.Read(ctx)
			tbFailIf(t, rerr != nil, "read focus_editable %d: %v", wantID, rerr)
			var fe V2FocusEditableMsg
			if json.Unmarshal(raw, &fe) == nil && fe.Type == v2wire.MsgTypeFocusEditable && fe.ID == wantID {
				return fe
			}
		}
	}
	editableState.Store(true)
	nx, ny := 0.5, 0.5
	req1, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 1, Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1}})
	t0 := time.Now()
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req1), "write click: %v")
	ack1 := readAck(1)
	tbFailIf(t, !ack1.OK || ack1.Editable != nil, "expected immediate ack1 ok=true without blocking on editable probe, got %+v", ack1)
	tbFailIf(t, time.Since(t0) > 100*time.Millisecond, "expected immediate input_ack (<100ms), got %v", time.Since(t0))
	fe1 := readFocusEditable(1)
	tbFailIf(t, !fe1.Editable, "expected async focus_editable=true, got %+v", fe1)

	editableState.Store(false)
	req2, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 2, Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1}})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req2), "write click 2: %v")
	ack2 := readAck(2)
	tbFailIf(t, !ack2.OK || ack2.Editable != nil, "expected immediate ack2 ok=true, got %+v", ack2)
	fe2 := readFocusEditable(2)
	tbFailIf(t, fe2.Editable, "expected async focus_editable=false, got %+v", fe2)

	beforeKey := probeCalls.Load()
	req3, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 3, Event: &V2InputEvent{Kind: "key", Key: "Escape", Code: "Escape"}})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req3), "write key: %v")
	ack3 := readAck(3)
	tbFailIf(t, !ack3.OK || ack3.Editable != nil, "expected key ack to omit editable, got %+v", ack3)
	tbFailIf(t, probeCalls.Load() != beforeKey, "expected key event not to trigger editable probe")
}
