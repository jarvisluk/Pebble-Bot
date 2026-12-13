package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
)

func TestV2InputEventToUnifiedPreservesClickCount(t *testing.T) {
	nx, ny := 0.25, 0.75
	ev := V2InputEvent{
		Kind:       "double_click",
		NX:         &nx,
		NY:         &ny,
		Button:     "left",
		ClickCount: 2,
	}
	metrics := V2DisplayMetrics{
		LogicalX:      0,
		LogicalY:      0,
		LogicalWidth:  1000,
		LogicalHeight: 800,
	}
	u := ev.ToUnifiedInput(metrics)
	if u.ClickCount != 2 {
		t.Fatalf("expected ClickCount=2, got %d", u.ClickCount)
	}
	if u.X == nil || *u.X != 250 || u.Y == nil || *u.Y != 600 {
		t.Fatalf("unexpected resolved coordinates: x=%v y=%v", u.X, u.Y)
	}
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
		sendInput: func(ctx context.Context, slot string, ev desktop.UnifiedInput) error {
			return nil
		},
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

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-edit-tok"}},
	})
	if err != nil {
		t.Fatalf("dial control ws: %v", err)
	}
	defer conn.CloseNow()

	_, helloRaw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hello: %v", err)
	}
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(helloRaw, &hello); err != nil || hello.Type != "hello" {
		t.Fatalf("unexpected hello: %s (%v)", string(helloRaw), err)
	}

	readAck := func(wantID uint64) V2InputAckMsg {
		t.Helper()
		for {
			_, raw, rerr := conn.Read(ctx)
			if rerr != nil {
				t.Fatalf("read ack %d: %v", wantID, rerr)
			}
			var ack V2InputAckMsg
			if json.Unmarshal(raw, &ack) == nil && ack.Type == "input_ack" && ack.ID == wantID {
				return ack
			}
		}
	}

	editableState.Store(true)
	nx, ny := 0.5, 0.5
	req1, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    1,
		Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1},
	})
	if err := conn.Write(ctx, websocket.MessageText, req1); err != nil {
		t.Fatalf("write click: %v", err)
	}
	ack1 := readAck(1)
	if !ack1.OK || ack1.Editable == nil || !*ack1.Editable {
		t.Fatalf("expected ack1 ok=true editable=true, got %+v", ack1)
	}

	editableState.Store(false)
	req2, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    2,
		Event: &V2InputEvent{Kind: "click", NX: &nx, NY: &ny, Button: "left", ClickCount: 1},
	})
	if err := conn.Write(ctx, websocket.MessageText, req2); err != nil {
		t.Fatalf("write click 2: %v", err)
	}
	ack2 := readAck(2)
	if !ack2.OK || ack2.Editable == nil || *ack2.Editable {
		t.Fatalf("expected ack2 ok=true editable=false, got %+v", ack2)
	}

	beforeKey := probeCalls.Load()
	req3, _ := json.Marshal(V2ControlClientMsg{
		Type:  "input",
		ID:    3,
		Event: &V2InputEvent{Kind: "key", Key: "Escape", Code: "Escape"},
	})
	if err := conn.Write(ctx, websocket.MessageText, req3); err != nil {
		t.Fatalf("write key: %v", err)
	}
	ack3 := readAck(3)
	if !ack3.OK || ack3.Editable != nil {
		t.Fatalf("expected key ack to omit editable, got %+v", ack3)
	}
	if probeCalls.Load() != beforeKey {
		t.Fatalf("expected key event not to trigger editable probe")
	}
}
