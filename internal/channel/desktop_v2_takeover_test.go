package channel

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestDesktopV2Control_MultiViewerSingleControllerTakeoverAndDisconnect(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"v2-takeover-tok"},"desktop":{"mode":"native"},"bots":[{"id":"a","name":"A"}]}`)

	inputCh := make(chan desktop.UnifiedInput, 16)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		displayMetrics: func(context.Context, string) desktop.DisplayMetrics {
			return desktop.DisplayMetrics{
				LogicalWidth: 1920, LogicalHeight: 1080,
				PixelWidth: 1920, PixelHeight: 1080,
			}
		},
		permissions: func(context.Context, string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "granted", Accessibility: "granted"}
		},
		sendInput: func(_ context.Context, _ string, ev desktop.UnifiedInput) error {
			inputCh <- ev
			return nil
		},
	}

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	dialOpts := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer v2-takeover-tok"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readJSONType := func(conn *websocket.Conn, wantType string) map[string]any {
		t.Helper()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read %s: %v", wantType, err)
			}
			var msg map[string]any
			if err := json.Unmarshal(data, &msg); err != nil {
				t.Fatalf("unmarshal %s: %v", wantType, err)
			}
			if typ, _ := msg["type"].(string); typ == wantType {
				return msg
			}
		}
	}

	c1, _, err := websocket.Dial(ctx, wsBase+"&clientId=viewer-a", dialOpts)
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	defer c1.CloseNow()
	hello1 := readJSONType(c1, "hello")
	if role, _ := hello1["role"].(string); role != string(desktop.ControlRoleController) {
		t.Fatalf("c1 hello role = %q, want controller", role)
	}

	// Second viewer connects in control mode -> automatically takes over; c1 demoted to view_only.
	c2, _, err := websocket.Dial(ctx, wsBase+"&clientId=viewer-b", dialOpts)
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer c2.CloseNow()
	hello2 := readJSONType(c2, "hello")
	if role, _ := hello2["role"].(string); role != string(desktop.ControlRoleController) {
		t.Fatalf("c2 hello role = %q, want controller", role)
	}
	demote1 := readJSONType(c1, "control_role")
	if role, _ := demote1["role"].(string); role != string(desktop.ControlRoleViewOnly) {
		t.Fatalf("c1 demote role = %q, want view_only", role)
	}
	if reason, _ := demote1["reason"].(string); reason != desktop.ControlReasonTakenOver {
		t.Fatalf("c1 demote reason = %q, want taken_over", reason)
	}

	// Demoted c1 HID is ignored; active c2 HID is delivered.
	if err := c1.Write(ctx, websocket.MessageText, []byte(`{"type":"click","x":0.2,"y":0.2}`)); err != nil {
		t.Fatalf("c1 click write: %v", err)
	}
	if err := c2.Write(ctx, websocket.MessageText, []byte(`{"type":"click","x":0.8,"y":0.8}`)); err != nil {
		t.Fatalf("c2 click write: %v", err)
	}
	select {
	case ev := <-inputCh:
		if ev.X == nil || *ev.X < 0.7 {
			t.Fatalf("received HID from demoted c1 (x=%v), want only c2 (x=0.8)", ev.X)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for c2 click")
	}

	// c1 requests takeover -> regains controller, c2 demoted to view_only.
	if err := c1.Write(ctx, websocket.MessageText, []byte(`{"type":"take_over_control"}`)); err != nil {
		t.Fatalf("c1 take_over_control write: %v", err)
	}
	promo1 := readJSONType(c1, "control_role")
	if role, _ := promo1["role"].(string); role != string(desktop.ControlRoleController) {
		t.Fatalf("c1 promo role = %q, want controller", role)
	}
	demote2 := readJSONType(c2, "control_role")
	if role, _ := demote2["role"].(string); role != string(desktop.ControlRoleViewOnly) {
		t.Fatalf("c2 demote role = %q, want view_only", role)
	}

	// Disconnect active controller c1 -> lease released cleanly and viewer count drops to 1.
	_ = c1.Close(websocket.StatusNormalClosure, "bye")
	sc := srv.desktopSessionCoord("main")
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		activeID, _ := sc.ActiveController()
		if activeID == "" && sc.ViewerCount() == 1 {
			break
		}
		<-ticker.C
	}
	if got, _ := sc.ActiveController(); got != "" {
		t.Fatalf("ActiveController after c1 disconnect = %q, want empty", got)
	}
	if got := sc.ViewerCount(); got != 1 {
		t.Fatalf("ViewerCount after c1 disconnect = %d, want 1", got)
	}
}
