package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestHandleDesktopFrameFallbackRefusesLockedAndAsleepWithoutLocalCapture(t *testing.T) {
	cases := []struct {
		name     string
		code     string
		wantHTTP int
	}{
		{name: "screen_locked", code: ErrCodeScreenLocked, wantHTTP: http.StatusServiceUnavailable},
		{name: "display_asleep", code: ErrCodeDisplayAsleep, wantHTTP: http.StatusServiceUnavailable},
		{name: "screen_recording_denied", code: ErrCodeScreenRecordingDenied, wantHTTP: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			InvalidateRemoteDesktopFallbackCache()
			t.Cleanup(InvalidateRemoteDesktopFallbackCache)
			t.Setenv("PEBBLE_REMOTE_DESKTOP_TOKEN_FILE", filepath.Join(t.TempDir(), "local-session.token"))

			origListPerms := listDesktopPermissionsFunc
			listDesktopPermissionsFunc = func(context.Context) (*desktop.PermissionsResponse, error) {
				return &desktop.PermissionsResponse{
					Platform: "darwin",
					Items: []desktop.PermissionItem{
						{ID: "screen_recording", Status: "denied"},
						{ID: "accessibility", Status: "granted"},
					},
				}, nil
			}
			t.Cleanup(func() { listDesktopPermissionsFunc = origListPerms })

			var frameHits atomic.Int32
			prd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/info":
					writeJSON(w, http.StatusOK, map[string]any{
						"permissions": map[string]bool{"screenRecording": true, "accessibility": true},
					})
				case "/api/desktop/frame":
					frameHits.Add(1)
					writeJSON(w, tc.wantHTTP, map[string]any{
						"error": "sidecar refused: " + tc.code,
						"code":  tc.code,
					})
				default:
					http.NotFound(w, r)
				}
			}))
			defer prd.Close()

			t.Setenv("PEBBLE_REMOTE_DESKTOP_URL", prd.URL)
			srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
			defer srv.Shutdown(t.Context())

			req := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=local&maxDim=640&quality=62", nil)
			rec := httptest.NewRecorder()
			srv.handleDesktopFrame(rec, req)

			if rec.Code != tc.wantHTTP {
				t.Fatalf("expected HTTP %d, got %d body=%s", tc.wantHTTP, rec.Code, rec.Body.String())
			}
			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response json: %v (body=%s)", err, rec.Body.String())
			}
			if body.Code != tc.code {
				t.Fatalf("expected code=%q, got %q (body=%s)", tc.code, body.Code, rec.Body.String())
			}
			if frameHits.Load() != 1 {
				t.Fatalf("expected sidecar /api/desktop/frame called once, got %d", frameHits.Load())
			}
		})
	}
}

func TestWriteDesktopFrameErrorMapsLockedAndAsleep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err      error
		wantHTTP int
		wantCode string
	}{
		{err: desktop.ErrScreenLocked, wantHTTP: http.StatusServiceUnavailable, wantCode: ErrCodeScreenLocked},
		{err: fmt.Errorf("wrapped: %w", desktop.ErrDisplayAsleep), wantHTTP: http.StatusServiceUnavailable, wantCode: ErrCodeDisplayAsleep},
		{err: desktop.ErrScreenRecordingDenied, wantHTTP: http.StatusForbidden, wantCode: ErrCodeScreenRecordingDenied},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writeDesktopFrameError(rec, tc.err)
		if rec.Code != tc.wantHTTP {
			t.Fatalf("err=%v: expected status %d, got %d", tc.err, tc.wantHTTP, rec.Code)
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode json: %v", err)
		}
		if body.Code != tc.wantCode {
			t.Fatalf("err=%v: expected code %q, got %q", tc.err, tc.wantCode, body.Code)
		}
	}
}

func TestFetchGridThumbPreservesLockedAndAsleepStates(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		err       error
		wantState string
	}{
		{name: "locked", err: desktop.ErrScreenLocked, wantState: "locked"},
		{name: "asleep", err: desktop.ErrDisplayAsleep, wantState: "asleep"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1", Port: 3789})
			defer srv.Shutdown(t.Context())
			srv.v2LocalHooks = &desktopV2LocalHooks{
				frame: func(context.Context, string, int, int) (*desktop.FrameResult, error) {
					return nil, tc.err
				},
			}
			_, _, stateStr, _, err := srv.fetchGridThumb(t.Context(), srv.selfHostID(), "local", 640, 62, "")
			if err != nil {
				t.Fatalf("expected nil error for state %q, got %v", tc.wantState, err)
			}
			if stateStr != tc.wantState {
				t.Fatalf("expected state=%q, got %q", tc.wantState, stateStr)
			}
		})
	}
}

func TestFetchPeerGridThumbAndStillJPEGPreserveLockedAndAsleep(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		payload   map[string]any
		wantState string
		wantCode  string
		wantErr   bool
	}{
		{
			name:      "thumb_200_locked",
			status:    http.StatusOK,
			payload:   map[string]any{"locked": true, "asleep": false, "code": ErrCodeScreenLocked, "error": desktop.ErrScreenLocked.Error()},
			wantState: "locked",
			wantCode:  ErrCodeScreenLocked,
		},
		{
			name:      "thumb_200_asleep",
			status:    http.StatusOK,
			payload:   map[string]any{"asleep": true, "powerState": "asleep", "code": ErrCodeDisplayAsleep, "error": desktop.ErrDisplayAsleep.Error()},
			wantState: "asleep",
			wantCode:  ErrCodeDisplayAsleep,
		},
		{
			name:      "thumb_503_locked",
			status:    http.StatusServiceUnavailable,
			payload:   map[string]any{"code": ErrCodeScreenLocked, "error": desktop.ErrScreenLocked.Error()},
			wantState: "locked",
			wantCode:  ErrCodeScreenLocked,
			wantErr:   true,
		},
		{
			name:      "thumb_503_asleep",
			status:    http.StatusServiceUnavailable,
			payload:   map[string]any{"code": ErrCodeDisplayAsleep, "error": desktop.ErrDisplayAsleep.Error()},
			wantState: "asleep",
			wantCode:  ErrCodeDisplayAsleep,
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/peer/desktop/thumb" {
					http.NotFound(w, r)
					return
				}
				writeJSON(w, tc.status, tc.payload)
			}))
			defer peerSrv.Close()

			srv, _ := newTestServer(t, fmt.Sprintf(`{
				"http": {"host": "127.0.0.1", "port": 0},
				"bots": [{"id": "a", "name": "A"}],
				"sync": {"peers": [{"id": "peer-mac", "label": "Peer Mac", "url": %q}]}
			}`, peerSrv.URL))

			_, _, stateStr, _, err := srv.fetchPeerGridThumb(t.Context(), "peer-mac", "", 640, 62, "")
			if (err != nil) != tc.wantErr {
				t.Fatalf("fetchPeerGridThumb err=%v wantErr=%v", err, tc.wantErr)
			}
			if stateStr != tc.wantState {
				t.Fatalf("fetchPeerGridThumb state=%q want %q", stateStr, tc.wantState)
			}

			still, serr := srv.fetchPeerStillJPEGV2(t.Context(), "peer-mac", "", 640, 62, "")
			if (serr != nil) != tc.wantErr {
				t.Fatalf("fetchPeerStillJPEGV2 err=%v wantErr=%v", serr, tc.wantErr)
			}
			if still.State != tc.wantState || still.Code != tc.wantCode {
				t.Fatalf("fetchPeerStillJPEGV2 got state=%q code=%q, want state=%q code=%q", still.State, still.Code, tc.wantState, tc.wantCode)
			}
		})
	}
}
