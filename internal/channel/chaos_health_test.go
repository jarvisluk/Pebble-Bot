package channel

import (
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChaosHealthDetectsTmpPackAndZombieDetached(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// Seed tmp_pack backlog above warn threshold (10).
	mirrorsDir := filepath.Join(tmp, "mirrors")
	packDir := filepath.Join(mirrorsDir, "chaos.git", "objects", "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := os.WriteFile(filepath.Join(packDir, fmt.Sprintf("tmp_pack_%02d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tmpIssues := checkMirrorTmpPackHealth(mirrorsDir)
	if len(tmpIssues) != 1 || tmpIssues[0].Code != "mirror_tmp_pack_backlog" || tmpIssues[0].TargetID != "chaos.git" {
		t.Fatalf("expected mirror_tmp_pack_backlog for chaos.git, got %+v", tmpIssues)
	}

	// Seed zombie runner_detached=1 run.
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	zombieID := "turn:chaos:zombie-health"
	if err := store.UpsertInFlightRun(state.InFlightRun{
		RunID:          zombieID,
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "chaos",
		BotID:          "chaos",
		RunnerDetached: true,
		LastSeq:        5,
		Status:         state.InFlightStatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	detachedIssues := checkDetachedInFlightRunsHealth(store, now.Add(20*time.Minute), 15*time.Minute, 900, authPrincipal{}, nil)
	if len(detachedIssues) != 1 || detachedIssues[0].Code != "inflight_detached_stalled" || detachedIssues[0].TargetID != zombieID {
		t.Fatalf("expected inflight_detached_stalled for %s, got %+v", zombieID, detachedIssues)
	}

	// Cleaning both artifacts clears both health findings.
	for i := 0; i < 12; i++ {
		_ = os.Remove(filepath.Join(packDir, fmt.Sprintf("tmp_pack_%02d", i)))
	}
	if err := store.DeleteInFlightRun(zombieID); err != nil {
		t.Fatal(err)
	}
	if got := checkMirrorTmpPackHealth(mirrorsDir); len(got) != 0 {
		t.Fatalf("expected 0 tmp_pack issues after cleanup, got %+v", got)
	}
	if got := checkDetachedInFlightRunsHealth(store, now.Add(20*time.Minute), 15*time.Minute, 900, authPrincipal{}, nil); len(got) != 0 {
		t.Fatalf("expected 0 detached issues after cleanup, got %+v", got)
	}
}
