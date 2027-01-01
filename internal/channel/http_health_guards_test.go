package channel

import (
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"context"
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

func TestCheckMirrorTmpPackHealthIncludesTmpObjDirs(t *testing.T) {
	t.Parallel()
	mirrorsDir := t.TempDir()
	objDir := filepath.Join(mirrorsDir, "beta.git", "objects")
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 11; i++ {
		packSub := filepath.Join(objDir, fmt.Sprintf("tmp_objdir-incoming-%02d", i), "pack")
		if err := os.MkdirAll(packSub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(packSub, "tmp_pack_test"), []byte("payload-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := checkMirrorTmpPackHealth(mirrorsDir)
	if len(got) != 1 || got[0].Code != "mirror_tmp_pack_backlog" || got[0].Severity != healthSeverityWarn || got[0].TargetID != "beta.git" {
		t.Fatalf("expected warn issue for 11 tmp_objdir-incoming dirs, got %+v", got)
	}
	if !strings.Contains(got[0].Detail, "count=11") || !strings.Contains(got[0].Detail, fmt.Sprintf("bytes=%d", 11*len("payload-bytes"))) {
		t.Fatalf("expected count=11 and nested bytes in detail, got %q", got[0].Detail)
	}
}

func TestStandbyMirrorPeerBackoff(t *testing.T) {
	t.Parallel()
	s := &HTTPServer{}
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	peerID := "junrongs-mac-mini-local-5c08"

	if s.shouldSkipStandbyMirrorPeer(peerID, t0) {
		t.Fatal("expected initial standby mirror sync not skipped")
	}
	s.recordStandbyMirrorPeerResult(peerID, t0, context.DeadlineExceeded)
	if !s.shouldSkipStandbyMirrorPeer(peerID, t0.Add(time.Minute)) {
		t.Fatal("expected skip during 2m backoff after 1st failure")
	}
	if s.shouldSkipStandbyMirrorPeer(peerID, t0.Add(standbyMirrorFirstBackoff)) {
		t.Fatal("expected retry allowed after 2m backoff")
	}

	t1 := t0.Add(standbyMirrorFirstBackoff)
	s.recordStandbyMirrorPeerResult(peerID, t1, context.DeadlineExceeded)
	if !s.shouldSkipStandbyMirrorPeer(peerID, t1.Add(4*time.Minute)) {
		t.Fatal("expected skip during 5m backoff after 2nd failure")
	}
	t2 := t1.Add(standbyMirrorSecondBackoff)
	s.recordStandbyMirrorPeerResult(peerID, t2, context.DeadlineExceeded)
	if !s.shouldSkipStandbyMirrorPeer(peerID, t2.Add(14*time.Minute)) {
		t.Fatal("expected skip during 15m backoff after 3rd failure")
	}

	// Success immediately clears backoff.
	s.recordStandbyMirrorPeerResult(peerID, t2.Add(15*time.Minute), nil)
	if s.shouldSkipStandbyMirrorPeer(peerID, t2.Add(15*time.Minute+time.Second)) {
		t.Fatal("expected backoff cleared after success")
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
