package intranet

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

func TestProbeLocalHTTPPort_EarlyExitKeepAlive(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		resp      string
		wantTitle string
		wantHTTP  bool
	}{
		{
			name:      "html_keepalive",
			resp:      "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nConnection: keep-alive\r\n\r\n<!doctype html><html><head><title>Fast Local App</title></head><body>streaming...",
			wantTitle: "Fast Local App",
			wantHTTP:  true,
		},
		{
			name:      "json_keepalive",
			resp:      "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: keep-alive\r\n\r\n{\"ok\":true}",
			wantTitle: "",
			wantHTTP:  false,
		},
		{
			name:      "non_http_banner",
			resp:      "SSH-2.0-OpenSSH_9.6\r\n",
			wantTitle: "",
			wantHTTP:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			done := make(chan struct{})
			go func() {
				defer close(done)
				conn, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				defer conn.Close()
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte(tc.resp))
				// Intentionally hold connection open longer than ProbeLocalHTTPPort's 220ms deadline
				// to verify early-exit without waiting for deadline.
				select {
				case <-time.After(500 * time.Millisecond):
				case <-t.Context().Done():
				}
			}()

			port := ln.Addr().(*net.TCPAddr).Port
			start := time.Now()
			title, ok := ProbeLocalHTTPPort(context.Background(), port)
			elapsed := time.Since(start)
			if ok != tc.wantHTTP || title != tc.wantTitle {
				t.Fatalf("ProbeLocalHTTPPort(%d) = (%q, %v), want (%q, %v)", port, title, ok, tc.wantTitle, tc.wantHTTP)
			}
			if elapsed > 120*time.Millisecond {
				t.Fatalf("ProbeLocalHTTPPort took %v (expected early-exit < 120ms, not full 220ms timeout)", elapsed)
			}
			_ = ln.Close()
			<-done
		})
	}
}

func TestScanner_ConcurrentScanRaceSafe(t *testing.T) {
	s := NewScanner(func(port int) bool { return true })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.Scan(ctx, false)
		}()
	}
	wg.Wait()
	// Warm cache hit should return immediately.
	start := time.Now()
	_ = s.Scan(context.Background(), false)
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("warm cache Scan took %v", elapsed)
	}
	_ = fmt.Sprint(s)
}
