package main

import (
	"bot-hub/internal/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStartTunnelRaceConnectsToFastestLiveMeshNode(t *testing.T) {
	t.Cleanup(stopTunnelInternal)

	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbMust(t, err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"node":"live-b"}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadLink := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadLink, Token: "race-tok"},
			{Link: srvTr.Link(), Token: "race-tok"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       500,
		DirectOnly:      true,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "race-tok")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "" || resp.Token != "race-tok", "unexpected race resp: %+v", resp)
	tbFailIf(t, !strings.Contains(resp.MatchedLink, srvTr.PeerID().String()), "expected winner matchedLink to be live peer, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 1200*time.Millisecond, "multi-node race should beat dead primary quickly, took %v", elapsed)

	req, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	req.Header.Set("Authorization", "Bearer race-tok")
	httpResp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	tbMust(t, err)
	defer httpResp.Body.Close()
	body, _ := io.ReadAll(httpResp.Body)
	tbFailIf(t, httpResp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"live-b"`), "unexpected proxied response: %d %q", httpResp.StatusCode, string(body))
}

func TestStartTunnelRaceStaggersIntoFallbackWhenDirectDead(t *testing.T) {
	origTC := tunnelConnectFn
	t.Cleanup(func() {
		tunnelConnectFn = origTC
		stopTunnelInternal()
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = ln.Close() }()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"via":"tailcat-fallback"}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	tunnelConnectFn = func(_ context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
		addr := ln.Addr().String()
		return func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", addr)
		}, func() error { return nil }, nil
	}

	deadID, err := mesh.GenerateIdentity()
	tbMust(t, err)
	deadMesh := mesh.FormatPeerLink(deadID.PeerID, "192.0.2.1:4789")
	tcLink := makeValidTailcatTestLink(t, "")

	spec := tunnelRaceSpec{
		Candidates: []tunnelRaceCandidate{
			{Link: deadMesh, Token: "fb-tok"},
			{Link: tcLink, Token: "fb-tok"},
		},
		DirectTimeoutMs: 1500,
		StaggerMs:       150,
		DirectOnly:      false,
	}
	specBytes, err := json.Marshal(spec)
	tbMust(t, err)

	start := time.Now()
	raw := startTunnelJSON(string(specBytes), "fb-tok")
	elapsed := time.Since(start)

	var resp tunnelResp
	tbMust(t, json.Unmarshal([]byte(raw), &resp))
	tbFailIf(t, resp.Error != "" || resp.URL == "", "unexpected fallback race resp: %+v", resp)
	tbFailIf(t, resp.MatchedLink != tcLink, "expected tailcat fallback winner, got %q", resp.MatchedLink)
	tbFailIf(t, elapsed > 1000*time.Millisecond, "staggered fallback took too long: %v", elapsed)
}
