package channel

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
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
	readAckAndFocus := func(wantID uint64, wantEditable *bool) (V2InputAckMsg, *bool) {
		t.Helper()
		var gotAck *V2InputAckMsg
		var gotEditable *bool
		for gotAck == nil || (wantEditable != nil && gotEditable == nil) {
			_, raw, rerr := conn.Read(ctx)
			tbFailIf(t, rerr != nil, "read msg %d: %v", wantID, rerr)
			var probe struct {
				Type     string `json:"type"`
				ID       uint64 `json:"id"`
				Editable *bool  `json:"editable"`
			}
			if json.Unmarshal(raw, &probe) != nil || probe.ID != wantID {
				continue
			}
			switch probe.Type {
			case "input_ack":
				var ack V2InputAckMsg
				if json.Unmarshal(raw, &ack) == nil {
					gotAck = &ack
				}
			case "focus_editable":
				if probe.Editable != nil {
					v := *probe.Editable
					gotEditable = &v
				}
			}
		}
		return *gotAck, gotEditable
	}
	editableState.Store(true)
	nx, ny := 0.5, 0.5
	req1, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 1, Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1}})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req1), "write click: %v")
	wantTrue := true
	ack1, edit1 := readAckAndFocus(1, &wantTrue)
	tbFailIf(t, !ack1.OK || ack1.Editable != nil, "expected ack1 ok=true without inline editable, got %+v", ack1)
	tbFailIf(t, edit1 == nil || !*edit1, "expected async focus_editable=true for id=1, got %v", edit1)
	editableState.Store(false)
	req2, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 2, Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1}})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req2), "write click 2: %v")
	wantFalse := false
	ack2, edit2 := readAckAndFocus(2, &wantFalse)
	tbFailIf(t, !ack2.OK || ack2.Editable != nil, "expected ack2 ok=true without inline editable, got %+v", ack2)
	tbFailIf(t, edit2 == nil || *edit2, "expected async focus_editable=false for id=2, got %v", edit2)
	beforeKey := probeCalls.Load()
	req3, _ := json.Marshal(V2ControlClientMsg{Type: "input", ID: 3, Event: &V2InputEvent{Kind: "key", Key: "Escape", Code: "Escape"}})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, req3), "write key: %v")
	ack3, _ := readAckAndFocus(3, nil)
	tbFailIf(t, !ack3.OK || ack3.Editable != nil, "expected key ack to omit editable, got %+v", ack3)
	tbFailIf(t, probeCalls.Load() != beforeKey, "expected key event not to trigger editable probe")
}
