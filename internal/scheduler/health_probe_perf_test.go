package scheduler

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeHealthzDirectClientReusesConnections(t *testing.T) {
	var newConns atomic.Int64
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	ts.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			newConns.Add(1)
		}
	}
	ts.Start()
	defer ts.Close()

	// Warm up one probe to establish the pooled keep-alive connection.
	if res := probeHealthzWithMeshStatus(context.Background(), ts.URL, nil, nil); res.status != probeOK {
		t.Fatalf("warmup probe status = %v, want probeOK", res.status)
	}
	for i := 0; i < 20; i++ {
		if res := probeHealthzWithMeshStatus(context.Background(), ts.URL, nil, nil); res.status != probeOK {
			t.Fatalf("probe #%d status = %v, want probeOK", i, res.status)
		}
	}
	if got := newConns.Load(); got != 1 {
		t.Fatalf("expected 1 TCP connection reused across 21 probes, got %d", got)
	}
}

func TestProbeHealthzDirectClientConcurrentAndCancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer ts.Close()

	var wg sync.WaitGroup
	errs := make(chan probeResult, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := probeHealthzWithMeshStatus(context.Background(), ts.URL, nil, nil)
			if res.status != probeOK {
				errs <- res
			}
		}()
	}
	wg.Wait()
	close(errs)
	for res := range errs {
		t.Fatalf("concurrent probe failed: %+v", res)
	}

	release := make(chan struct{})
	slowTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(release)
		slowTS.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := probeHealthzWithMeshStatus(ctx, slowTS.URL, nil, nil)
	elapsed := time.Since(start)
	if res.status != probeUnreachable {
		t.Fatalf("canceled probe status = %v, want probeUnreachable", res.status)
	}
	if elapsed > time.Second {
		t.Fatalf("canceled probe took %v, want prompt cancellation", elapsed)
	}
}

func BenchmarkProbeHealthzDirect_ReusedClient(b *testing.B) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer ts.Close()

	ctx := context.Background()
	if res := probeHealthzWithMeshStatus(ctx, ts.URL, nil, nil); res.status != probeOK {
		b.Fatalf("warmup failed: %+v", res)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if res := probeHealthzWithMeshStatus(ctx, ts.URL, nil, nil); res.status != probeOK {
			b.Fatalf("probe failed: %+v", res)
		}
	}
}

func BenchmarkProbeHealthzDirect_FreshClient(b *testing.B) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer ts.Close()

	healthURL := ts.URL + "/healthz"
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cli := &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			b.Fatalf("new req: %v", err)
		}
		resp, err := cli.Do(req)
		if err != nil {
			b.Fatalf("do req: %v", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("status=%d", resp.StatusCode)
		}
	}
}
