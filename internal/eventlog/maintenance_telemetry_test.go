package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
)

func TestEventLogMaintenanceTelemetrySnapshot(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	dir := t.TempDir()
	evLog, err := Open(filepath.Join(dir, "eventlog.db"), priv)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer evLog.Close()

	if _, err := evLog.AppendLocal(context.Background(), "s1", "test.kind", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("AppendLocal: %v", err)
	}
	rep, err := evLog.RunMaintenance(context.Background())
	if err != nil {
		t.Fatalf("RunMaintenance: %v", err)
	}
	if rep.CompletedAt == "" || rep.WALCheckpointMode == "" {
		t.Fatalf("expected CompletedAt and WALCheckpointMode populated: %+v", rep)
	}

	snap := evLog.TelemetrySnapshot()
	if snap.RunCount != 1 || snap.ErrorCount != 0 {
		t.Fatalf("unexpected TelemetrySnapshot run/error counts: %+v", snap)
	}
	if snap.EventCount != 1 || snap.CurrentDBBytes <= 0 {
		t.Fatalf("unexpected TelemetrySnapshot db stats: %+v", snap)
	}
	if snap.LastMaintenance.CompletedAt == "" {
		t.Fatalf("expected LastMaintenance retained: %+v", snap)
	}
}
