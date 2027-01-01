package update

import (
	"context"
	"testing"
)

func TestApplyStatsTracking(t *testing.T) {
	ResetApplyStats()
	m := NewManager(Options{StateDir: t.TempDir(), CurrentVersion: "0.3.270", CurrentBuild: 663})

	// RestartNow when idle should increment calls & errors.
	if _, err := m.RestartNow(); err == nil {
		t.Fatalf("expected error from RestartNow while idle")
	}

	// StartApply with invalid channel should increment StartCalls & StartErrors.
	if _, err := m.StartApply(context.Background(), ApplyOptions{Channel: "invalid"}); err == nil {
		t.Fatalf("expected error for invalid channel")
	}

	// failApply and cancelApplyCleanup should increment their counters.
	m.mu.Lock()
	m.applyID = 1
	id := m.applyID
	m.mu.Unlock()
	m.failApply(id, context.DeadlineExceeded, false)
	m.cancelApplyCleanup(id, false)

	st := GetApplyStats()
	if st.RestartNowCalls != 1 || st.RestartNowErrors != 1 {
		t.Fatalf("unexpected RestartNow stats: %+v", st)
	}
	if st.StartCalls != 1 || st.StartErrors != 1 || st.StartSuccess != 0 {
		t.Fatalf("unexpected StartApply stats: %+v", st)
	}
	if st.ApplyErrors != 1 || st.ApplyCancelled != 1 {
		t.Fatalf("unexpected apply outcome stats: %+v", st)
	}
	if st.TotalDurationNs < 0 || st.LastDurationNs < 0 {
		t.Fatalf("expected non-negative duration metrics: %+v", st)
	}
}
