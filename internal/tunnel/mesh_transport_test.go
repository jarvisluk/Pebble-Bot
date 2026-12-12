package tunnel

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/mesh"
)

func TestMeshTransportListenDialAndServeForward(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	revokedID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("revoked identity: %v", err)
	}
	manifest := mesh.NewClusterManifest(revokedID.PeerID)

	srvTransport, err := NewMeshTransport(MeshTransportOptions{
		ListenAddr: "127.0.0.1:0",
		Manifest:   manifest,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport server: %v", err)
	}
	defer func() { _ = srvTransport.Close() }()

	ln, err := srvTransport.Listen()
	if err != nil {
		t.Fatalf("MeshTransport.Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "mesh-http-ok:"+r.URL.Query().Get("n"))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = httpSrv.Shutdown(sctx)
		scancel()
	}()

	link := srvTransport.Link()
	parsedPeer, parsedAddr, err := ParseMeshLink(link)
	if err != nil || parsedPeer == nil || *parsedPeer != srvTransport.PeerID() || parsedAddr == "" {
		t.Fatalf("ParseMeshLink(%q) = (%v, %q, %v)", link, parsedPeer, parsedAddr, err)
	}

	// 1. Direct HTTP client over MeshTransport.Dial.
	cliTransport, err := NewMeshTransport(MeshTransportOptions{
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("NewMeshTransport client: %v", err)
	}
	defer func() { _ = cliTransport.Close() }()

	httpClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return cliTransport.Dial(dctx, link)
			},
		},
	}
	resp, err := httpClient.Get("http://mesh.local/health?n=direct")
	if err != nil {
		t.Fatalf("HTTP GET over MeshTransport: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "mesh-http-ok:direct" {
		t.Fatalf("HTTP response = (%d, %q), want (200, mesh-http-ok:direct)", resp.StatusCode, string(body))
	}

	// 2. TCP proxy forwarding via existing tunnel.ServeForward + MeshTransport.DialFunc.
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("tcp listen: %v", err)
	}
	defer func() { _ = tcpLn.Close() }()

	fwdCtx, fwdCancel := context.WithCancel(ctx)
	fwdDone := make(chan error, 1)
	go func() {
		fwdDone <- ServeForward(fwdCtx, tcpLn, cliTransport.DialFunc(link))
	}()

	fwdResp, err := http.Get("http://" + tcpLn.Addr().String() + "/health?n=forward")
	if err != nil {
		t.Fatalf("HTTP GET via ServeForward: %v", err)
	}
	fwdBody, _ := io.ReadAll(fwdResp.Body)
	_ = fwdResp.Body.Close()
	if fwdResp.StatusCode != http.StatusOK || string(fwdBody) != "mesh-http-ok:forward" {
		t.Fatalf("ServeForward response = (%d, %q), want (200, mesh-http-ok:forward)", fwdResp.StatusCode, string(fwdBody))
	}

	fwdCancel()
	_ = tcpLn.Close()
	<-fwdDone

	// 3. Revoked peer transport is rejected by server mTLS VerifyPeerCertificate.
	revokedTransport, err := NewMeshTransport(MeshTransportOptions{
		Identity:   revokedID,
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("NewMeshTransport revoked: %v", err)
	}
	defer func() { _ = revokedTransport.Close() }()

	revokedHTTP := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return revokedTransport.Dial(dctx, link)
			},
		},
	}
	if resp, err := revokedHTTP.Get("http://mesh.local/health?n=revoked"); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected revoked peer HTTP request over MeshTransport to fail, got status %d", resp.StatusCode)
	} else if !strings.Contains(err.Error(), "CRYPTO_ERROR") && !strings.Contains(err.Error(), "certificate") && !strings.Contains(err.Error(), "revoked") {
		t.Logf("revoked peer rejected with: %v", err)
	}
}
