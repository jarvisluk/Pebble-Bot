package desktophost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRemoteProxyOriginGuardAndRewrite(t *testing.T) {
	t.Parallel()

	var upstreamHits atomic.Int32
	var seenHost atomic.Value
	var seenOrigin atomic.Value
	var seenOriginPresent atomic.Bool

	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		seenHost.Store(r.Host)
		seenOrigin.Store(r.Header.Get("Origin"))
		seenOriginPresent.Store(len(r.Header.Values("Origin")) > 0)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstreamSrv.Close()

	upstreamURL, err := url.Parse(upstreamSrv.URL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	handler := newRemoteProxyHandler(upstreamURL, http.DefaultTransport, nil)

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/meta", nil)
	req.Host = "127.0.0.1:3790"
	req.Header.Set("Origin", "http://127.0.0.1:3790")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid loopback Origin status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := seenOrigin.Load().(string); got != upstreamURL.Scheme+"://"+upstreamURL.Host {
		t.Fatalf("rewritten upstream Origin = %q, want %q", got, upstreamURL.Scheme+"://"+upstreamURL.Host)
	}
	if got := seenHost.Load().(string); got != upstreamURL.Host {
		t.Fatalf("upstream Host = %q, want %q", got, upstreamURL.Host)
	}

	reqNative := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/meta", nil)
	reqNative.Host = "127.0.0.1:3790"
	recNative := httptest.NewRecorder()
	handler.ServeHTTP(recNative, reqNative)
	if recNative.Code != http.StatusOK {
		t.Fatalf("empty Origin status = %d, want 200 (body=%s)", recNative.Code, recNative.Body.String())
	}
	if seenOriginPresent.Load() {
		t.Fatalf("expected no synthetic Origin header when client omitted Origin, got %q", seenOrigin.Load().(string))
	}

	hitsBeforeReject := upstreamHits.Load()
	rejectedOrigins := []struct {
		name   string
		origin string
	}{
		{"evil_https", "https://evil.example"},
		{"evil_http", "http://evil.example:3790"},
		{"wrong_loopback_port", "http://127.0.0.1:9999"},
		{"javascript_scheme", "javascript:alert(1)"},
		{"ws_scheme", "ws://127.0.0.1:3790"},
		{"file_scheme", "file://127.0.0.1:3790"},
		{"null_origin", "null"},
		{"userinfo_trick", "http://evil@127.0.0.1:3790"},
	}
	for _, tc := range rejectedOrigins {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/desktop/v2/video/ws", nil)
			r.Host = "127.0.0.1:3790"
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("origin %q status = %d, want 403 (body=%s)", tc.origin, w.Code, w.Body.String())
			}
			var errBody map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil {
				t.Fatalf("decode 403 body %q: %v", w.Body.String(), err)
			}
			if errBody["error"] != "cross-origin request rejected" {
				t.Fatalf("error = %q, want %q", errBody["error"], "cross-origin request rejected")
			}
		})
	}
	if got := upstreamHits.Load(); got != hitsBeforeReject {
		t.Fatalf("rejected cross-origin requests reached upstream: hits increased from %d to %d", hitsBeforeReject, got)
	}

	rRebind := httptest.NewRequest(http.MethodGet, "http://evil.example/api/meta", nil)
	rRebind.Host = "evil.example"
	wRebind := httptest.NewRecorder()
	handler.ServeHTTP(wRebind, rRebind)
	if wRebind.Code != http.StatusForbidden || !strings.Contains(wRebind.Body.String(), "invalid host") {
		t.Fatalf("DNS rebinding status = %d body=%s, want 403 invalid host", wRebind.Code, wRebind.Body.String())
	}

	rLocalNode := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3790/api/local-node", nil)
	rLocalNode.Host = "127.0.0.1:3790"
	wLocalNode := httptest.NewRecorder()
	handler.ServeHTTP(wLocalNode, rLocalNode)
	if wLocalNode.Code != http.StatusForbidden {
		t.Fatalf("/api/local-node status = %d, want 403", wLocalNode.Code)
	}
}

func TestRemoteProxyWebSocketOriginCSWSH(t *testing.T) {
	t.Parallel()

	var lastUpstreamOrigin atomic.Value
	upstreamWS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		lastUpstreamOrigin.Store(origin)
		if origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"cross-origin request rejected"}`))
				return
			}
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		typ, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), typ, msg)
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}))
	defer upstreamWS.Close()

	upstreamURL, err := url.Parse(upstreamWS.URL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	proxySrv := httptest.NewServer(newRemoteProxyHandler(upstreamURL, http.DefaultTransport, nil))
	defer proxySrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatalf("parse proxy url: %v", err)
	}
	wsEndpoint := "ws://" + proxyURL.Host + "/api/desktop/v2/video/ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, resp, err := websocket.Dial(ctx, wsEndpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"http://" + proxyURL.Host}},
	})
	if err != nil {
		t.Fatalf("same-origin WS dial failed (resp=%v): %v", resp, err)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatalf("ws write: %v", err)
	}
	_, got, err := conn.Read(ctx)
	if err != nil || string(got) != "ping" {
		t.Fatalf("ws echo = %q, err=%v", string(got), err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "ok")
	if upOrigin := lastUpstreamOrigin.Load().(string); upOrigin != upstreamURL.Scheme+"://"+upstreamURL.Host {
		t.Fatalf("upstream WS saw Origin=%q, want %q", upOrigin, upstreamURL.Scheme+"://"+upstreamURL.Host)
	}

	connNative, respNative, err := websocket.Dial(ctx, wsEndpoint, nil)
	if err != nil {
		t.Fatalf("native WS dial without Origin failed (resp=%v): %v", respNative, err)
	}
	_ = connNative.Close(websocket.StatusNormalClosure, "ok")
	if upOrigin := lastUpstreamOrigin.Load().(string); upOrigin != "" {
		t.Fatalf("upstream WS saw synthetic Origin=%q for native client, want empty", upOrigin)
	}

	_, respEvil, err := websocket.Dial(ctx, wsEndpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil {
		t.Fatal("expected CSWSH WS dial to fail")
	}
	if respEvil == nil || respEvil.StatusCode != http.StatusForbidden {
		t.Fatalf("CSWSH WS status = %v, want 403", respEvil)
	}
}

func TestRemoteProxyTailcatUpstreamNilPreservesOriginSemantics(t *testing.T) {
	t.Parallel()

	var seenOrigin string
	var seenOriginPresent bool
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		seenOrigin = r.Header.Get("Origin")
		seenOriginPresent = len(r.Header.Values("Origin")) > 0
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		return rec.Result(), nil
	})
	h := newRemoteProxyHandler(nil, rt, nil)

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/meta", nil)
	req.Host = "127.0.0.1:3790"
	req.Header.Set("Origin", "http://127.0.0.1:3790")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || seenOrigin != "http://127.0.0.1:3790" {
		t.Fatalf("tailcat valid Origin: status=%d seenOrigin=%q", rec.Code, seenOrigin)
	}

	reqEmpty := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/meta", nil)
	reqEmpty.Host = "127.0.0.1:3790"
	recEmpty := httptest.NewRecorder()
	h.ServeHTTP(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusOK || seenOriginPresent {
		t.Fatalf("tailcat empty Origin: status=%d seenOriginPresent=%v", recEmpty.Code, seenOriginPresent)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/meta", nil)
	reqBad.Host = "127.0.0.1:3790"
	reqBad.Header.Set("Origin", "https://evil.example")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("tailcat cross-origin status = %d, want 403", recBad.Code)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestRemoteProxyInjectsDesktopClientIdentityHeaders(t *testing.T) {
	var seenHostID, seenNodeID string
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		seenHostID = r.Header.Get("X-Pebble-Client-Host-Id")
		seenNodeID = r.Header.Get("X-Pebble-Client-Node-Id")
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		return rec.Result(), nil
	})
	h := newRemoteProxyHandlerWithIdentity(nil, rt, nil, func() (string, string) {
		return "macbook-host", "macbook-node"
	})

	reqBrowser := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/desktop/targets", nil)
	reqBrowser.Host = "127.0.0.1:3790"
	reqBrowser.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")
	recBrowser := httptest.NewRecorder()
	h.ServeHTTP(recBrowser, reqBrowser)
	if recBrowser.Code != http.StatusOK || seenHostID != "macbook-host" || seenNodeID != "macbook-node" {
		t.Fatalf("desktop browser proxy headers: code=%d host=%q node=%q", recBrowser.Code, seenHostID, seenNodeID)
	}

	reqNative := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/desktop/targets", nil)
	reqNative.Host = "127.0.0.1:3790"
	reqNative.Header.Set("X-Pebble-Client-Host-Id", "custom-host")
	reqNative.Header.Set("X-Pebble-Client-Node-Id", "custom-node")
	recNative := httptest.NewRecorder()
	h.ServeHTTP(recNative, reqNative)
	if seenHostID != "custom-host" || seenNodeID != "custom-node" {
		t.Fatalf("proxy must preserve explicit client headers, got host=%q node=%q", seenHostID, seenNodeID)
	}

	reqMobile := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3790/api/desktop/targets", nil)
	reqMobile.Host = "127.0.0.1:3790"
	reqMobile.Header.Set("X-Pebble-Client", "ios")
	recMobile := httptest.NewRecorder()
	h.ServeHTTP(recMobile, reqMobile)
	if seenHostID != "" || seenNodeID != "" {
		t.Fatalf("mobile request must not get desktop identity injected, got host=%q node=%q", seenHostID, seenNodeID)
	}
}
