package channel

import (
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckMirrorTmpPackHealth(t *testing.T) {
	t.Parallel()
	mirrorsDir := t.TempDir()
	packDir := filepath.Join(mirrorsDir, "alpha.git", "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := os.WriteFile(filepath.Join(packDir, fmt.Sprintf("tmp_pack_%02d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := checkMirrorTmpPackHealth(mirrorsDir); len(got) != 0 {
		t.Fatalf("expected no issue at exact threshold (10), got %+v", got)
	}
	if err := os.WriteFile(filepath.Join(packDir, "tmp_pack_10"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := checkMirrorTmpPackHealth(mirrorsDir)
	if len(got) != 1 || got[0].Code != "mirror_tmp_pack_backlog" || got[0].Severity != healthSeverityWarn || got[0].TargetID != "alpha.git" {
		t.Fatalf("unexpected warn issue: %+v", got)
	}
	for i := 11; i < 51; i++ {
		if err := os.WriteFile(filepath.Join(packDir, fmt.Sprintf("tmp_pack_%02d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got = checkMirrorTmpPackHealth(mirrorsDir)
	if len(got) != 1 || got[0].Severity != healthSeverityError {
		t.Fatalf("expected error severity above 50 files, got %+v", got)
	}
}

func TestCheckRunnerVersionHealth(t *testing.T) {
	t.Parallel()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	stateDir := t.TempDir()
	writeMeta := func(m runnerd.Meta) {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(runnerd.MetaPath(stateDir), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Missing meta file -> no issue.
	if got := checkRunnerVersionHealth(stateDir, "0.3.258", now, authPrincipal{}); len(got) != 0 {
		t.Fatalf("expected no issue when meta missing, got %+v", got)
	}
	// Matching version -> no issue.
	writeMeta(runnerd.Meta{PID: 123, Version: "0.3.258", StartedAt: now.Add(-10 * time.Minute).Format(time.RFC3339)})
	if got := checkRunnerVersionHealth(stateDir, "0.3.258", now, authPrincipal{}); len(got) != 0 {
		t.Fatalf("expected no issue when versions match, got %+v", got)
	}
	// Mismatch within grace period -> no issue.
	writeMeta(runnerd.Meta{PID: 123, Version: "0.3.250", StartedAt: now.Add(-15 * time.Second).Format(time.RFC3339)})
	if got := checkRunnerVersionHealth(stateDir, "0.3.258", now, authPrincipal{}); len(got) != 0 {
		t.Fatalf("expected no issue within grace period, got %+v", got)
	}
	// Persistent mismatch -> warn issue.
	writeMeta(runnerd.Meta{PID: 456, Version: "0.3.250", StartedAt: now.Add(-5 * time.Minute).Format(time.RFC3339)})
	got := checkRunnerVersionHealth(stateDir, "0.3.258", now, authPrincipal{})
	if len(got) != 1 || got[0].Code != "runner_version_mismatch" || got[0].Severity != healthSeverityWarn || !strings.Contains(got[0].Message, "0.3.250") || !strings.Contains(got[0].Message, "0.3.258") {
		t.Fatalf("unexpected mismatch issue: %+v", got)
	}
}

func TestCheckDetachedInFlightRunsHealth(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	// Insert one stalled detached run, one non-detached run, and one fresh detached run.
	if err := store.UpsertInFlightRun(state.InFlightRun{
		RunID:          "run-detached-stale",
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		RunnerDetached: true,
		LastSeq:        7,
		Status:         state.InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertInFlightRun(state.InFlightRun{
		RunID:          "run-attached",
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "ops",
		BotID:          "ops",
		RunnerDetached: false,
		LastSeq:        3,
		Status:         state.InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	// Evaluate with now 20 minutes in the future so stale detached run triggers (stuckSec=900).
	future := now.Add(20 * time.Minute)
	got := checkDetachedInFlightRunsHealth(store, future, 15*time.Minute, 900, authPrincipal{}, nil)
	if len(got) != 1 || got[0].Code != "inflight_detached_stalled" || got[0].TargetID != "run-detached-stale" || got[0].Severity != healthSeverityError {
		t.Fatalf("unexpected detached inflight issues: %+v", got)
	}
	// Fresh evaluation (now + 10s) -> no issue.
	if fresh := checkDetachedInFlightRunsHealth(store, now.Add(10*time.Second), 15*time.Minute, 900, authPrincipal{}, nil); len(fresh) != 0 {
		t.Fatalf("expected no issue for fresh detached run, got %+v", fresh)
	}
}
