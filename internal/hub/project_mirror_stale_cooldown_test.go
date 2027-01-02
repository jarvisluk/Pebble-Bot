package hub

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStaleMirrorSyncCooldownAndLogThrottle(t *testing.T) {
	t.Parallel()
	h := &Hub{}
	peer := "http://10.0.0.2:3789"
	proj := "pebble"
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	if h.shouldSuppressStaleMirrorSync(peer, proj, "local1", "peer1", t0) {
		t.Fatalf("expected no suppression before first rejection")
	}
	if !h.recordStaleMirrorRejection(peer, proj, "local1", "peer1", t0) {
		t.Fatalf("expected first rejection to log warning")
	}
	if h.recordStaleMirrorRejection(peer, proj, "local1", "peer1", t0.Add(time.Minute)) {
		t.Fatalf("expected duplicate rejection within cooldown to suppress warning")
	}
	if !h.shouldSuppressStaleMirrorSync(peer, proj, "local1", "peer1", t0.Add(time.Minute)) {
		t.Fatalf("expected sync to be suppressed for identical (localDigest, peerDigest) within cooldown")
	}
	// Changing either digest must immediately lift suppression.
	if h.shouldSuppressStaleMirrorSync(peer, proj, "local2", "peer1", t0.Add(time.Minute)) {
		t.Fatalf("expected localDigest change to lift suppression")
	}
	if !h.recordStaleMirrorRejection(peer, proj, "local1", "peer2", t0.Add(time.Minute)) {
		t.Fatalf("expected peerDigest change to log warning")
	}
	// After cooldown elapses, retry is allowed.
	if h.shouldSuppressStaleMirrorSync(peer, proj, "local1", "peer2", t0.Add(staleMirrorSyncCooldown+2*time.Minute)) {
		t.Fatalf("expected suppression to expire after cooldown")
	}
	// Explicit clear lifts suppression immediately.
	h.recordStaleMirrorRejection(peer, proj, "local3", "peer3", t0)
	h.clearStaleMirrorSuppression(peer, proj)
	if h.shouldSuppressStaleMirrorSync(peer, proj, "local3", "peer3", t0.Add(time.Second)) {
		t.Fatalf("expected clearStaleMirrorSuppression to remove suppression")
	}
}

func TestCleanOrphanMirrorStagingRefs(t *testing.T) {
	t.Parallel()
	mp := t.TempDir()
	keepFile := filepath.Join(mp, "refs", "heads", "main")
	orphan1 := filepath.Join(mp, "refs", "pebble-staging", "s1", "heads", "main")
	orphan2 := filepath.Join(mp, "refs", "pebble-staging", "s2", "upstream", "heads", "main")
	for _, p := range []string{keepFile, orphan1, orphan2} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("abc\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	removed := cleanOrphanMirrorStagingRefs(mp)
	if removed != 2 {
		t.Fatalf("removed=%d, want 2", removed)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected refs/heads/main to be preserved, got %v", err)
	}
	for _, p := range []string{orphan1, orphan2} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected orphan %s to be deleted, err=%v", p, err)
		}
	}
}
