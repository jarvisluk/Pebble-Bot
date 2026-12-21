package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/desktop"
	"github.com/coder/websocket"
)

func TestV2ControlHelloImmediatelyReportsPermissionDenied(t *testing.T) {
	srv, _ := newTestServer(t, `{"http":{"apiToken":"ctrl-tok"},"bots":[{"id":"a","name":"A"}]}`)
	clipRelease := make(chan struct{})
	defer close(clipRelease)
	srv.v2LocalHooks = &desktopV2LocalHooks{
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "denied", Accessibility: "granted"}
		},
		clipboardGet: func(ctx context.Context, slot string) (string, error) {
			select {
			case <-clipRelease:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			return "slow-clip", nil
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/control/ws?target=local"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer ctrl-tok"}}})
	if err != nil {
		t.Fatalf("dial control ws: %v", err)
	}
	defer conn.CloseNow()

	mt, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if mt != websocket.MessageText {
		t.Fatalf("expected text hello, got %v", mt)
	}
	var hello V2ControlHelloMsg
	if err := json.Unmarshal(raw, &hello); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	if hello.Type != "hello" {
		t.Fatalf("expected type=hello, got %q", hello.Type)
	}
	wantState := "permission_denied"
	if eng, err := srv.localDeskPool().ForSlot(""); err == nil {
		if vst := eng.VirtualStatus(); vst.Virtual && vst.PowerState != "" && vst.PowerState != desktop.PowerRunning {
			wantState = string(vst.PowerState)
		}
	}
	if hello.TargetState != wantState {
		t.Fatalf("expected targetState=%q when Screen Recording is denied, got %q", wantState, hello.TargetState)
	}
	if hello.Permissions.ScreenRecording != "denied" {
		t.Fatalf("expected permissions.screenRecording=denied, got %q", hello.Permissions.ScreenRecording)
	}

	// Verify ping responds immediately even while clipboard seeding runs asynchronously.
	pingStart := time.Now()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping","ts":12345}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_, pongRaw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if elapsed := time.Since(pingStart); elapsed > 500*time.Millisecond {
		t.Fatalf("expected ping/pong to not block on clipboard seed (<500ms), took %v", elapsed)
	}
	var pong V2PongMsg
	if err := json.Unmarshal(pongRaw, &pong); err != nil || pong.Type != "pong" || pong.TS < pingStart.UnixMilli()-1000 || pong.TS > time.Now().UnixMilli()+1000 {
		t.Fatalf("unexpected pong: %s (err=%v)", string(pongRaw), err)
	}
}

func TestV2AudioFastFailsWhenScreenRecordingDenied(t *testing.T) {
	srv, _ := newTestServer(t, `{"http":{"apiToken":"audio-tok"},"bots":[{"id":"a","name":"A"}]}`)
	started := make(chan struct{}, 1)
	hub := desktop.NewAudioHub(func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	})
	defer hub.Close()
	srv.v2LocalHooks = &desktopV2LocalHooks{
		audioHub: hub,
		permissions: func(ctx context.Context, slot string) V2PermissionsState {
			return V2PermissionsState{ScreenRecording: "denied", Accessibility: "granted"}
		},
	}
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/desktop/v2/audio/ws?target=local"
	start := time.Now()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer audio-tok"}}})
	if err != nil {
		t.Fatalf("dial audio ws: %v", err)
	}
	defer conn.CloseNow()

	mt, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read error msg: %v", err)
	}
	if mt != websocket.MessageText {
		t.Fatalf("expected text error message, got %v", mt)
	}
	var errMsg V2ErrorMsg
	if err := json.Unmarshal(raw, &errMsg); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if errMsg.Code != ErrCodeScreenRecordingDenied {
		t.Fatalf("expected code=%q, got %q (raw=%s)", ErrCodeScreenRecordingDenied, errMsg.Code, string(raw))
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("expected audio WS fast-fail (<500ms), took %v", elapsed)
	}
	select {
	case <-started:
		t.Fatalf("expected AudioHub capture to NOT start when Screen Recording is denied")
	default:
	}
}
