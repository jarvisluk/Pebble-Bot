package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMapUpstreamStatusForClient(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		{http.StatusOK, http.StatusOK},
		{http.StatusBadRequest, http.StatusBadRequest},
		{http.StatusUnauthorized, http.StatusBadGateway},
		{http.StatusProxyAuthRequired, http.StatusBadGateway},
		{http.StatusForbidden, http.StatusForbidden},
		{http.StatusNotFound, http.StatusNotFound},
		{http.StatusInternalServerError, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		if got := mapUpstreamStatusForClient(tc.in); got != tc.want {
			t.Fatalf("mapUpstreamStatusForClient(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestWritePeerHTTPErrorMapsUpstreamAuthToBadGateway(t *testing.T) {
	for _, authStatus := range []int{http.StatusUnauthorized, http.StatusProxyAuthRequired} {
		rec := httptest.NewRecorder()
		writePeerHTTPError(rec, &peerHTTPError{Status: authStatus, Code: "unauthorized", Msg: "invalid peer token"})
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status %d -> rec.Code = %d, want 502", authStatus, rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if body["code"] != ErrCodePeerUnauthorized {
			t.Fatalf("status %d -> code = %v, want %q", authStatus, body["code"], ErrCodePeerUnauthorized)
		}
	}

	recForbidden := httptest.NewRecorder()
	writePeerHTTPError(recForbidden, &peerHTTPError{Status: http.StatusForbidden, Code: "peer_view_disabled", Msg: "disabled"})
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("403 -> rec.Code = %d, want 403", recForbidden.Code)
	}
}

func TestMeshPeerForwardersNeverLeak401ToClient(t *testing.T) {
	for _, upstreamStatus := range []int{http.StatusUnauthorized, http.StatusProxyAuthRequired} {
		t.Run(fmt.Sprintf("upstream_%d", upstreamStatus), func(t *testing.T) {
			peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, upstreamStatus, map[string]any{"error": "peer token mismatch"})
			}))
			defer peerSrv.Close()

			s, _ := newTestServer(t, fmt.Sprintf(`{
				"http": {"host": "127.0.0.1", "port": 0},
				"bots": [{"id": "a", "name": "A"}],
				"sync": {
					"peers": [
						{"id": "peer-a", "label": "Peer A", "url": %q, "token": "bad-peer-token"}
					]
				}
			}`, peerSrv.URL))

			assertBadGatewayPeerUnauthorized := func(name string, rec *httptest.ResponseRecorder) {
				t.Helper()
				if rec.Code != http.StatusBadGateway {
					t.Fatalf("%s: status = %d, want 502 (body=%s)", name, rec.Code, rec.Body.String())
				}
				var payload map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("%s: invalid json body %q: %v", name, rec.Body.String(), err)
				}
				if payload["code"] != ErrCodePeerUnauthorized {
					t.Fatalf("%s: code = %v, want %q (body=%s)", name, payload["code"], ErrCodePeerUnauthorized, rec.Body.String())
				}
			}

			// 1. desktop_v2_files.go: proxyPeerDesktopV2FileRequest
			recFiles := httptest.NewRecorder()
			reqFiles := httptest.NewRequest(http.MethodGet, "/api/desktop/v2/files/list?target=peer:peer-a", nil)
			s.proxyPeerDesktopV2FileRequest(recFiles, reqFiles, desktop.ParseTarget("peer:peer-a"), "/api/peer/desktop/v2/files/list", 5*time.Second, false)
			assertBadGatewayPeerUnauthorized("desktop_v2_files", recFiles)

			// 2. desktop.go: handleDesktopPermissions
			recPerms := httptest.NewRecorder()
			reqPerms := httptest.NewRequest(http.MethodGet, "/api/desktop/permissions?target=peer:peer-a", nil)
			s.handleDesktopPermissions(recPerms, reqPerms)
			assertBadGatewayPeerUnauthorized("desktop_permissions", recPerms)

			// 3. desktop.go: handleDesktopPermissionRequest
			recPermReq := httptest.NewRecorder()
			reqPermReq := httptest.NewRequest(http.MethodPost, "/api/desktop/permissions/request", strings.NewReader(`{"target":"peer:peer-a","permission":"screen_recording"}`))
			s.handleDesktopPermissionRequest(recPermReq, reqPermReq)
			assertBadGatewayPeerUnauthorized("desktop_permission_request", recPermReq)

			// 4. desktop_stream.go: handleDesktopFrame
			recFrame := httptest.NewRecorder()
			reqFrame := httptest.NewRequest(http.MethodGet, "/api/desktop/frame?target=peer:peer-a", nil)
			s.handleDesktopFrame(recFrame, reqFrame)
			assertBadGatewayPeerUnauthorized("desktop_frame", recFrame)

			// 5. desktop_stream.go: handleDesktopInput
			recInput := httptest.NewRecorder()
			reqInput := httptest.NewRequest(http.MethodPost, "/api/desktop/input", strings.NewReader(`{"target":"peer:peer-a","kind":"move","x":0.5,"y":0.5}`))
			s.handleDesktopInput(recInput, reqInput)
			assertBadGatewayPeerUnauthorized("desktop_input", recInput)

			// 6. http_routines.go: forwardRoutineRunToPeer
			recRoutine := httptest.NewRecorder()
			reqRoutine := httptest.NewRequest(http.MethodPost, "/api/bots/a/routines/r1/run", nil)
			peerCfg := config.SyncPeerConfig{ID: "peer-a", URL: peerSrv.URL, Token: "bad-peer-token"}
			if handled := s.forwardRoutineRunToPeer(recRoutine, reqRoutine, peerCfg, "peer-a", "a", "r1", config.RoutineFailoverPrimaryOnly); !handled {
				t.Fatalf("forwardRoutineRunToPeer returned handled=false, want true")
			}
			assertBadGatewayPeerUnauthorized("http_routines", recRoutine)

			// 7. peer_harnesses.go: writePeerProxyError
			recHarness := httptest.NewRecorder()
			writePeerProxyError(recHarness, &peerHTTPError{Status: upstreamStatus, Msg: "unauthorized"})
			assertBadGatewayPeerUnauthorized("peer_harnesses", recHarness)
		})
	}
}
