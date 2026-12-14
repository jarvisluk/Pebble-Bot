package pebbleapi

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestBotClientRetriesDialRefusedDuringHubRestart(t *testing.T) {
	origBackoffs := dialRetryBackoffs
	dialRetryBackoffs = []time.Duration{
		20 * time.Millisecond,
		30 * time.Millisecond,
		50 * time.Millisecond,
		80 * time.Millisecond,
		100 * time.Millisecond,
	}
	t.Cleanup(func() { dialRetryBackoffs = origBackoffs })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	srvErrCh := make(chan error, 1)
	go func() {
		time.Sleep(60 * time.Millisecond)
		rebound, lerr := net.Listen("tcp", addr)
		if lerr != nil {
			srvErrCh <- lerr
			return
		}
		srv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}),
		}
		t.Cleanup(func() { _ = srv.Close() })
		srvErrCh <- nil
		_ = srv.Serve(rebound)
	}()

	botClient := NewClient(Options{
		HubURL: "http://" + addr,
		BotID:  "forge",
		Token:  "pbl_scoped_test",
	})
	body, err := botClient.DoJSON(context.Background(), http.MethodPost, "/api/test", map[string]string{"a": "b"})
	if err != nil {
		t.Fatalf("expected bot client to succeed after hub rebound, got: %v", err)
	}
	if string(body) != `{"ok":true}` {
		t.Fatalf("unexpected body: %s", string(body))
	}
	if srvErr := <-srvErrCh; srvErr != nil {
		t.Fatalf("rebound listener failed: %v", srvErr)
	}
}
