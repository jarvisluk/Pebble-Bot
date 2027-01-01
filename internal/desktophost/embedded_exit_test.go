package desktophost

import (
	"bot-hub/internal/config"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedLocalServiceUnexpectedExitUpdatesStatusAndNotifies(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := EnsureConfig(dir); err != nil {
		t.Fatalf("EnsureConfig: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()

	cfg, _, err := config.Load(dir, "")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		raw.HTTP.Host = "127.0.0.1"
		raw.HTTP.Port = addr.Port
		raw.HTTP.APIToken = "tok-embedded-crash"
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw: %v", err)
	}

	crashCh := make(chan error, 1)
	snapsCh := make(chan Snapshot, 16)
	h := New(dir, Hooks{
		ServeLocal: func(ctx context.Context, _ string) error {
			l, lerr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", addr.Port))
			if lerr != nil {
				return lerr
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Pebble-PID", fmt.Sprintf("%d", os.Getpid()))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"protocolVersion":1}`))
			})
			mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})
			srv := &http.Server{Handler: mux}
			go func() { _ = srv.Serve(l) }()
			select {
			case <-ctx.Done():
				_ = srv.Close()
				return ctx.Err()
			case crashErr := <-crashCh:
				_ = srv.Close()
				return crashErr
			}
		},
		OnChange: func(s Snapshot) {
			select {
			case snapsCh <- s:
			default:
			}
		},
	})
	defer h.Halt()

	h.Start(Prefs{Mode: "local"})
	snap := h.Snapshot()
	if snap.ActiveURL == "" || snap.StatusState != "" {
		t.Fatalf("expected active local service after Start, got %+v", snap)
	}

	// Simulate unexpected mid-run crash of embedded Go service.
	crashCh <- errors.New("embedded hub panic")

	deadline := time.After(3 * time.Second)
	for {
		select {
		case s := <-snapsCh:
			if s.StatusState == "error" && s.ActiveURL == "" && strings.Contains(s.StatusError, "embedded hub panic") {
				cur := h.Snapshot()
				if cur.ActiveURL != "" || cur.ActiveToken != "" || cur.StatusState != "error" {
					t.Fatalf("unexpected current snapshot after crash: %+v", cur)
				}
				// Verify desktop.json still exists (not wiped).
				if _, err := os.Stat(filepath.Join(dir, "desktop.json")); err != nil {
					t.Fatalf("expected desktop.json preserved: %v", err)
				}
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for error snapshot after embedded crash; current=%+v", h.Snapshot())
		}
	}
}
