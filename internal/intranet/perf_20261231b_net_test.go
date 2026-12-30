package intranet

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
)

func TestForwardManagerSyncSnapshotNoRace(t *testing.T) {
	fm := NewForwardManager(func(ctx context.Context, target string, port int) (net.Conn, error) {
		return nil, errors.New("dial disabled")
	}, nil)
	defer fm.Close()

	enabled := false
	base := config.PortForwardConfig{
		ID:         "fw-race-1",
		Name:       "name-0",
		Target:     "peer-a",
		RemotePort: 8080,
		LocalPort:  18080,
		Enabled:    &enabled,
	}
	fm.SyncRules([]config.PortForwardConfig{base})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			r := base
			r.Name = fmt.Sprintf("name-%d", i&1)
			fm.SyncRules([]config.PortForwardConfig{r})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			_ = fm.Snapshot(nil)
		}
		close(stop)
	}()
	wg.Wait()
}

func TestSessionManagerOpenErrorHandlerNoRace(t *testing.T) {
	sm := NewSessionManager(func(ctx context.Context, target string, port int) (net.Conn, error) {
		return nil, errors.New("upstream unavailable")
	})
	defer sm.Close()

	sess, err := sm.OpenOrReuse("peer-a", "Device-0", 9090, "127.0.0.1", "127.0.0.1", "/")
	if err != nil {
		t.Fatalf("OpenOrReuse: %v", err)
	}

	sm.mu.Lock()
	active := sm.byID[sess.ID]
	sm.mu.Unlock()
	if active == nil {
		t.Fatal("missing active session")
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			name := "Device-A"
			if i&1 == 1 {
				name = "Device-B"
			}
			if _, err := sm.OpenOrReuse("peer-a", name, 9090, "127.0.0.1", "127.0.0.1", "/"); err != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		client := &http.Client{}
		for i := 0; i < 50; i++ {
			req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", active.localPort), nil)
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: active.token})
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
		}
		close(stop)
	}()
	wg.Wait()
}

func BenchmarkStripInternalCookies(b *testing.B) {
	cookieHeader := "theme=dark; __pebble_intranet_tok=0123456789abcdef0123456789abcdef; session=xyz123; bot_hub_token=secret999; lang=en; csrftoken=abc"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := &http.Request{Header: http.Header{"Cookie": {cookieHeader}}}
		stripInternalCookies(req)
	}
}

func BenchmarkForwardManagerSnapshot(b *testing.B) {
	fm := NewForwardManager(func(ctx context.Context, target string, port int) (net.Conn, error) {
		return nil, errors.New("disabled")
	}, nil)
	defer fm.Close()
	enabled := false
	rules := make([]config.PortForwardConfig, 16)
	for i := range rules {
		rules[i] = config.PortForwardConfig{
			ID:         fmt.Sprintf("fw-%d", i),
			Name:       fmt.Sprintf("Service %d", i),
			Target:     "peer-a",
			RemotePort: 8000 + i,
			LocalPort:  18000 + i,
			Enabled:    &enabled,
		}
	}
	fm.SyncRules(rules)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = fm.Snapshot(func(target string) string { return "Mac Mini" })
	}
}
