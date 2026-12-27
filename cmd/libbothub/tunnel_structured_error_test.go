package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbeRaceOutcomeOnce_StructuredHeadersAndTunnelResp(t *testing.T) {
	t.Run("peer_token_mismatch_from_headers", func(t *testing.T) {
		var sawTargetPeer string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawTargetPeer = r.Header.Get("X-Pebble-Target-Peer")
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-Error-Code", errCodePeerTokenMismatch)
			w.Header().Set("X-Pebble-Peer-Id", "12d3koowsiblingpeer")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"token mismatch","code":"peer_token_mismatch","peerId":"12d3koowsiblingpeer","retryable":true}`))
		}))
		defer srv.Close()

		out := raceDialOutcome{
			dial: func(ctx context.Context) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			},
			token:        "primary-tok",
			matchedLink:  "pebble://mesh/12d3koowsiblingpeer@127.0.0.1:4433",
			targetPeerID: "12d3koowprimarypeer",
		}
		err := probeRaceOutcomeOnce(context.Background(), out, "/api/health", 2*time.Second)
		if err == nil {
			t.Fatal("expected error")
		}
		if sawTargetPeer != "12d3koowprimarypeer" {
			t.Fatalf("X-Pebble-Target-Peer = %q, want 12d3koowprimarypeer", sawTargetPeer)
		}
		var pe *raceProbeError
		if !errors.As(err, &pe) {
			t.Fatalf("expected *raceProbeError, got %T: %v", err, err)
		}
		if pe.Code != errCodePeerTokenMismatch || pe.PeerID != "12d3koowsiblingpeer" || !pe.Retryable || pe.HTTPStatus != 401 {
			t.Fatalf("unexpected structured error: %+v", pe)
		}
		if !strings.Contains(pe.Error(), "race health probe unauthorized status 401") {
			t.Fatalf("legacy error text must be preserved, got %q", pe.Error())
		}

		resp := tunnelRespFromError(sanitizeRaceProbeError(err, 2*time.Second))
		b, _ := json.Marshal(resp)
		var decoded tunnelResp
		if uerr := json.Unmarshal(b, &decoded); uerr != nil {
			t.Fatalf("unmarshal: %v", uerr)
		}
		if decoded.ErrorCode != errCodePeerTokenMismatch || decoded.PeerID != "12d3koowsiblingpeer" || !decoded.Retryable || decoded.HTTPStatus != 401 {
			t.Fatalf("unexpected tunnelResp: %+v", decoded)
		}
	})

	t.Run("auth_revoked_from_headers", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-Error-Code", errCodeAuthRevoked)
			w.Header().Set("X-Pebble-Peer-Id", "12d3koowprimarypeer")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"revoked","code":"auth_revoked","peerId":"12d3koowprimarypeer","retryable":false}`))
		}))
		defer srv.Close()

		out := raceDialOutcome{
			dial: func(ctx context.Context) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			},
			token:        "revoked-tok",
			matchedLink:  "pebble://mesh/12d3koowprimarypeer@127.0.0.1:4433",
			targetPeerID: "12d3koowprimarypeer",
		}
		err := probeRaceOutcomeOnce(context.Background(), out, "/api/health", 2*time.Second)
		resp := tunnelRespFromError(sanitizeRaceProbeError(err, 2*time.Second))
		if resp.ErrorCode != errCodeAuthRevoked || resp.Retryable || resp.HTTPStatus != 401 || resp.PeerID != "12d3koowprimarypeer" {
			t.Fatalf("unexpected auth_revoked tunnelResp: %+v", resp)
		}
	})

	t.Run("legacy_401_symmetric_prefix_match_stays_auth_revoked", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Pebble-Peer-Id", "12d3koow")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
		}))
		defer srv.Close()

		out := raceDialOutcome{
			dial: func(ctx context.Context) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			},
			token:        "revoked-tok",
			matchedLink:  "pebble://mesh/12d3koowprimarypeer@127.0.0.1:4433",
			targetPeerID: "12d3koowprimarypeer",
		}
		err := probeRaceOutcomeOnce(context.Background(), out, "/api/health", 2*time.Second)
		resp := tunnelRespFromError(sanitizeRaceProbeError(err, 2*time.Second))
		if resp.ErrorCode != errCodeAuthRevoked || resp.Retryable {
			t.Fatalf("symmetric prefix match must stay auth_revoked, got %+v", resp)
		}
	})
}
