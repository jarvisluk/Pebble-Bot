package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

func TestIntranetCrossPeerWSConnectAndForwards(t *testing.T) {
	t.Parallel()

	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamLn.Close()
	upstreamPort := upstreamLn.Addr().(*net.TCPAddr).Port

	upstreamSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, "<html><head><title>Mini Studio</title></head><body>hello-from-mini:%s</body></html>", r.URL.Path)
		}),
	}
	defer upstreamSrv.Close()
	go func() { _ = upstreamSrv.Serve(upstreamLn) }()

	enabled := true
	tmpA := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeA.Close()
	cfgA := &config.HubConfig{
		ProjectRoot: tmpA,
		SharedDir:   filepath.Join(tmpA, "shared"),
		StateFile:   filepath.Join(tmpA, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node:        &config.NodeConfig{ID: "macbook", Name: "MacBook Pro"},
		Bots:        []config.BotConfig{{ID: "dev", Name: "Dev", ProjectTarget: "host:mac-mini"}},
	}
	hubA := hub.New(cfgA, storeA, nil, harness.NewRegistry())
	defer hubA.Close()
	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1", Port: 13789, APIToken: "tok-a"})
	defer srvA.Shutdown(context.Background())

	tmpB := t.TempDir()
	storeB, err := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()
	cfgB := &config.HubConfig{
		ProjectRoot: tmpB,
		SharedDir:   filepath.Join(tmpB, "shared"),
		StateFile:   filepath.Join(tmpB, "sessions.json"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node:        &config.NodeConfig{ID: "mac-mini", Name: "Mac mini"},
	}
	hubB := hub.New(cfgB, storeB, nil, harness.NewRegistry())
	defer hubB.Close()
	srvB := NewHTTPServer(hubB, config.HTTPConfig{Host: "127.0.0.1", Port: 23789, APIToken: "tok-b"})
	defer srvB.Shutdown(context.Background())

	if err := hubA.StartMesh(); err != nil {
		t.Fatal(err)
	}
	if err := hubB.StartMesh(); err != nil {
		t.Fatal(err)
	}

	hubA.RegisterDeviceMeshPeer("mac-mini", hubB.MeshNode().PeerID(), hubB.MeshNode().LocalAddr().String())
	hubB.MeshNode().AddPeer(hubA.MeshNode().PeerID(), hubA.MeshNode().LocalAddr().String())

	stageURL := (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("localhost", strconv.Itoa(upstreamPort)),
		Path:   "/app",
	}).String()
	stageOut, err := hubA.OpenBotStage("dev", hub.StageOpenPayload{
		Kind:  "browser",
		Title: "Mini Studio",
		URL:   stageURL,
	})
	if err != nil {
		t.Fatalf("OpenBotStage browser: %v", err)
	}
	if stageOut.Target != "host:mac-mini" {
		t.Fatalf("expected browser stage target resolved to bot's projectTarget host:mac-mini, got %q", stageOut.Target)
	}

	tsA := httptest.NewServer(srvA.srv.Handler)
	defer tsA.Close()

	wsURL := "ws" + strings.TrimPrefix(tsA.URL, "http") + fmt.Sprintf("/api/intranet/connect?target=host:mac-mini&port=%d", upstreamPort)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer tok-a"}},
	})
	if err != nil {
		t.Fatalf("websocket.Dial intranet connect: %v", err)
	}
	rawHTTP := fmt.Sprintf("GET /mobile-check HTTP/1.1\r\nHost: localhost:%d\r\nConnection: close\r\n\r\n", upstreamPort)
	if err := wsConn.Write(ctx, websocket.MessageBinary, []byte(rawHTTP)); err != nil {
		t.Fatalf("ws write: %v", err)
	}
	var respBuf bytes.Buffer
	for {
		_, data, rerr := wsConn.Read(ctx)
		if len(data) > 0 {
			respBuf.Write(data)
		}
		if rerr != nil {
			break
		}
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "")
	if !strings.Contains(respBuf.String(), "hello-from-mini:/mobile-check") {
		t.Fatalf("unexpected WS raw TCP response: %q", respBuf.String())
	}

	freeLn, _ := net.Listen("tcp", "127.0.0.1:0")
	freeLocalPort := freeLn.Addr().(*net.TCPAddr).Port
	_ = freeLn.Close()

	fwdBody, _ := json.Marshal(map[string]any{
		"name":       "Mini Studio",
		"target":     "host:mac-mini",
		"remotePort": upstreamPort,
		"localPort":  freeLocalPort,
	})
	reqFwd, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/intranet/forwards", bytes.NewReader(fwdBody))
	reqFwd.Header.Set("Authorization", "Bearer tok-a")
	reqFwd.Header.Set("Content-Type", "application/json")
	respFwd, err := http.DefaultClient.Do(reqFwd)
	if err != nil {
		t.Fatal(err)
	}
	defer respFwd.Body.Close()
	if respFwd.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(respFwd.Body)
		t.Fatalf("create forward failed: %d %s", respFwd.StatusCode, string(raw))
	}

	extURL := (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(freeLocalPort)),
		Path:   "/external-browser",
	}).String()
	extResp, err := http.Get(extURL)
	if err != nil {
		t.Fatalf("external browser forward get: %v", err)
	}
	extBytes, _ := io.ReadAll(extResp.Body)
	extResp.Body.Close()
	if !strings.Contains(string(extBytes), "hello-from-mini:/external-browser") {
		t.Fatalf("unexpected external browser forward body: %q", string(extBytes))
	}

	scopedTok := hubA.IssueScopedToken(hub.ScopedTokenClaims{BotID: "dev", Role: "coordinator"})
	reqBotRead, _ := http.NewRequest(http.MethodGet, tsA.URL+"/api/intranet/services", nil)
	reqBotRead.Header.Set("Authorization", "Bearer "+scopedTok)
	respBotRead, err := http.DefaultClient.Do(reqBotRead)
	if err != nil {
		t.Fatal(err)
	}
	respBotRead.Body.Close()
	if respBotRead.StatusCode != http.StatusOK {
		t.Fatalf("expected scoped bot token to read /api/intranet/services, got %d", respBotRead.StatusCode)
	}

	reqBotWrite, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/intranet/forwards", bytes.NewReader(fwdBody))
	reqBotWrite.Header.Set("Authorization", "Bearer "+scopedTok)
	respBotWrite, err := http.DefaultClient.Do(reqBotWrite)
	if err != nil {
		t.Fatal(err)
	}
	respBotWrite.Body.Close()
	if respBotWrite.StatusCode != http.StatusForbidden {
		t.Fatalf("expected scoped bot token to be denied on /api/intranet/forwards, got %d", respBotWrite.StatusCode)
	}
}
