package hub

import (
	"bot-hub/internal/harness"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeLocalPeerHarnessesSingleflightAndCancelIsolation(t *testing.T) {
	origDetect := detectHarnessFunc
	origAuth := detectHarnessAuthFunc
	defer func() {
		detectHarnessFunc = origDetect
		detectHarnessAuthFunc = origAuth
	}()

	reg := harness.NewDefaultRegistry(nil)
	h := &Hub{registry: reg}

	var authCalls atomic.Int64
	gate := make(chan struct{})
	started := make(chan struct{}, 1)

	detectHarnessFunc = func(kind string) (bool, string) {
		return kind == "claude", "/usr/bin/claude"
	}
	detectHarnessAuthFunc = func(ctx context.Context, kind string) (string, string) {
		authCalls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		if ctx.Err() != nil {
			return "unknown", "cancelled"
		}
		return "ready", "ok"
	}

	shortCtx, shortCancel := context.WithCancel(context.Background())
	shortDone := make(chan []string, 1)
	go func() {
		caps := h.probeLocalPeerHarnesses(shortCtx)
		if caps == nil {
			shortDone <- nil
			return
		}
		var out []string
		for _, c := range caps {
			if c.Kind == "claude" {
				out = append(out, c.AuthStatus)
			}
		}
		shortDone <- out
	}()

	<-started

	const followers = 4
	var wg sync.WaitGroup
	results := make([][]string, followers)
	for i := 0; i < followers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			caps := h.probeLocalPeerHarnesses(context.Background())
			for _, c := range caps {
				if c.Kind == "claude" {
					results[idx] = append(results[idx], c.AuthStatus)
				}
			}
		}(i)
	}

	// Cancel the first caller while the shared probe is still in flight.
	shortCancel()
	if got := <-shortDone; got != nil {
		t.Fatalf("expected cancelled caller to return nil before cache populated, got %v", got)
	}

	// Allow the singleflight probe to finish.
	close(gate)
	wg.Wait()

	if calls := authCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 singleflight auth probe call, got %d", calls)
	}
	for i, res := range results {
		if len(res) != 1 || res[0] != "ready" {
			t.Fatalf("follower %d expected claude auth=ready, got %v", i, res)
		}
	}

	// Subsequent call must hit cache and not re-probe.
	caps := h.probeLocalPeerHarnesses(context.Background())
	if calls := authCalls.Load(); calls != 1 {
		t.Fatalf("expected cache hit without re-probe, got %d calls", calls)
	}
	foundReady := false
	for _, c := range caps {
		if c.Kind == "claude" && c.AuthStatus == "ready" {
			foundReady = true
		}
	}
	if !foundReady {
		t.Fatalf("expected cached claude auth=ready, got %+v", caps)
	}
}

func TestWorkspaceInstructionsDigestCacheAndFreshness(t *testing.T) {
	dir := t.TempDir()
	agentsPath := filepath.Join(dir, "AGENTS.md")
	claudePath := filepath.Join(dir, "CLAUDE.md")

	if err := os.WriteFile(agentsPath, []byte("rule-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte("claude-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Second)
	if err := os.Chtimes(agentsPath, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(claudePath, old, old); err != nil {
		t.Fatal(err)
	}

	d1 := workspaceInstructionsDigest(dir)
	d2 := workspaceInstructionsDigest(dir)
	if d1 == "" || d1 != d2 {
		t.Fatalf("expected stable non-empty digest, got d1=%q d2=%q", d1, d2)
	}

	// Modify AGENTS.md with same length and recent mtime (within 2s guard).
	if err := os.WriteFile(agentsPath, []byte("rule-2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d3 := workspaceInstructionsDigest(dir)
	if d3 == d1 {
		t.Fatalf("expected digest to change immediately after edit, still %q", d3)
	}
}

func BenchmarkWorkspaceInstructionsDigest(b *testing.B) {
	dir := b.TempDir()
	payload := make([]byte, 16*1024)
	for i := range payload {
		payload[i] = byte('a' + (i % 26))
	}
	agentsPath := filepath.Join(dir, "AGENTS.md")
	claudePath := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(agentsPath, payload, 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(claudePath, payload, 0o644); err != nil {
		b.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Second)
	_ = os.Chtimes(agentsPath, old, old)
	_ = os.Chtimes(claudePath, old, old)

	b.Run("uncached_read_sha256", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			h := sha256.New()
			for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
				raw, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					continue
				}
				_, _ = h.Write([]byte(name))
				_, _ = h.Write([]byte{0})
				_, _ = h.Write(raw)
				_, _ = h.Write([]byte{0})
			}
			_ = hex.EncodeToString(h.Sum(nil))
		}
	})

	// Warm cache.
	_ = workspaceInstructionsDigest(dir)
	b.Run("cached_stat_guard", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = workspaceInstructionsDigest(dir)
		}
	})
}
