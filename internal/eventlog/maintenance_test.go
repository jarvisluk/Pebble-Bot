package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppendLocalBatchAndSubscribers(t *testing.T) {
	ctx := context.Background()
	log := openTestLog(t, newTestKey(t))

	subCh, unsub := log.Subscribe("msg:", 128)
	defer unsub()

	const count = 40
	inputs := make([]LocalEventInput, count)
	for i := 0; i < count; i++ {
		inputs[i] = LocalEventInput{
			StreamID: "msg:alpha",
			Kind:     "msg.appended",
			Payload:  []byte(fmt.Sprintf(`{"seq":%d}`, i)),
		}
	}

	events, err := log.AppendLocalBatch(ctx, inputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch: %v", err)
	}
	if len(events) != count {
		t.Fatalf("got %d events, want %d", len(events), count)
	}
	for i, ev := range events {
		if err := VerifyEvent(ev); err != nil {
			t.Fatalf("event %d failed VerifyEvent: %v", i, err)
		}
		if i > 0 && ev.HLC.Compare(events[i-1].HLC) <= 0 {
			t.Fatalf("event %d HLC %+v not strictly greater than %+v", i, ev.HLC, events[i-1].HLC)
		}
	}

	gotCount, err := log.CountEvents(ctx)
	if err != nil || gotCount != count {
		t.Fatalf("CountEvents = (%d, %v), want (%d, nil)", gotCount, err, count)
	}

	queried, err := log.QueryStream(ctx, "msg:alpha", HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream: %v", err)
	}
	if len(queried) != count {
		t.Fatalf("QueryStream len = %d, want %d", len(queried), count)
	}
	for i := 0; i < count; i++ {
		if queried[i].ID != events[i].ID {
			t.Fatalf("queried[%d].ID != events[%d].ID", i, i)
		}
		select {
		case subEv := <-subCh:
			if subEv.ID != events[i].ID {
				t.Fatalf("subEv[%d].ID != events[%d].ID", i, i)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for subscriber event %d", i)
		}
	}
}

func TestRunMaintenanceWALCheckpointAndTempBlobCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	log := openTestLog(t, newTestKey(t))

	// Write events and a committed blob.
	inputs := make([]LocalEventInput, 10)
	for i := range inputs {
		inputs[i] = LocalEventInput{
			StreamID: "msg:maint",
			Kind:     "msg.appended",
			Payload:  bytes.Repeat([]byte("a"), 256),
		}
	}
	if _, err := log.AppendLocalBatch(ctx, inputs); err != nil {
		t.Fatalf("AppendLocalBatch: %v", err)
	}

	srcFile := filepath.Join(t.TempDir(), "committed.bin")
	committedData := []byte("committed-blob-must-stay-intact")
	if err := os.WriteFile(srcFile, committedData, 0o644); err != nil {
		t.Fatalf("write committed src: %v", err)
	}
	blobRef, err := log.PutBlobFromFile(ctx, "application/octet-stream", srcFile)
	if err != nil {
		t.Fatalf("PutBlobFromFile: %v", err)
	}

	// Plant 2 stale (>1h) temp files and 1 fresh temp file.
	tmpDir := filepath.Join(log.BlobDir(), ".tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		t.Fatalf("mkdir .tmp: %v", err)
	}
	stale1 := filepath.Join(tmpDir, "blob-stale-1")
	stale2 := filepath.Join(log.BlobDir(), ".tmp-orphan-2")
	fresh := filepath.Join(tmpDir, "blob-fresh-1")
	for _, p := range []string{stale1, stale2, fresh} {
		if err := os.WriteFile(p, []byte("partial"), 0o600); err != nil {
			t.Fatalf("write temp %s: %v", p, err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{stale1, stale2} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}

	report, err := log.RunMaintenance(ctx)
	if err != nil {
		t.Fatalf("RunMaintenance (PASSIVE): %v", err)
	}
	if report.WALCheckpointMode != "PASSIVE" {
		t.Fatalf("WALCheckpointMode = %q, want PASSIVE", report.WALCheckpointMode)
	}
	if report.EventCount != 10 {
		t.Fatalf("EventCount = %d, want 10", report.EventCount)
	}
	if report.BlobCount != 1 {
		t.Fatalf("BlobCount = %d, want 1", report.BlobCount)
	}
	if report.DBBytes <= 0 {
		t.Fatalf("expected DBBytes > 0, got %d", report.DBBytes)
	}
	if report.OrphanBlobsCleaned != 2 {
		t.Fatalf("OrphanBlobsCleaned = %d, want 2", report.OrphanBlobsCleaned)
	}
	for _, p := range []string{stale1, stale2} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected stale temp file %s to be removed, err=%v", p, err)
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("expected fresh temp file %s to remain, err=%v", fresh, err)
	}
	if has, err := log.HasBlob(ctx, blobRef.Hash); err != nil || !has {
		t.Fatalf("committed blob should remain intact: has=%v err=%v", has, err)
	}

	// Grow WAL beyond 8 MiB threshold and verify TRUNCATE checkpoint.
	// Disable autocheckpoint temporarily so WAL grows past 8 MiB reliably.
	if _, err := log.db.ExecContext(ctx, "PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatalf("disable wal_autocheckpoint: %v", err)
	}
	largePayload := bytes.Repeat([]byte("W"), 256*1024) // 256 KiB per event
	bigBatch := make([]LocalEventInput, 40)             // ~10 MiB total
	for i := range bigBatch {
		bigBatch[i] = LocalEventInput{
			StreamID: "msg:wal-grow",
			Kind:     "msg.appended",
			Payload:  largePayload,
		}
	}
	if _, err := log.AppendLocalBatch(ctx, bigBatch); err != nil {
		t.Fatalf("AppendLocalBatch bigBatch: %v", err)
	}
	walInfo, err := os.Stat(log.DBPath() + "-wal")
	if err != nil {
		t.Fatalf("stat wal before truncate: %v", err)
	}
	if walInfo.Size() <= walTruncateThresholdBytes {
		t.Fatalf("expected WAL > %d bytes before truncate, got %d", walTruncateThresholdBytes, walInfo.Size())
	}

	truncReport, err := log.RunMaintenance(ctx)
	if err != nil {
		t.Fatalf("RunMaintenance (TRUNCATE): %v", err)
	}
	if truncReport.WALCheckpointMode != "TRUNCATE" {
		t.Fatalf("WALCheckpointMode = %q, want TRUNCATE", truncReport.WALCheckpointMode)
	}
	if truncReport.WALBytes >= walInfo.Size() {
		t.Fatalf("expected WAL to shrink after TRUNCATE: before=%d after=%d", walInfo.Size(), truncReport.WALBytes)
	}
	if truncReport.EventCount != 50 {
		t.Fatalf("EventCount = %d, want 50", truncReport.EventCount)
	}
}

func BenchmarkAppendLocalVsBatch(b *testing.B) {
	ctx := context.Background()
	payload := []byte(`{"id":"msg_1","botId":"alpha","role":"user","text":"hello world benchmark payload"}`)

	b.Run("PerEvent_64", func(b *testing.B) {
		dir := b.TempDir()
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			b.Fatalf("GenerateKey: %v", err)
		}
		log, err := Open(filepath.Join(dir, "eventlog.db"), priv)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		defer log.Close()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for j := 0; j < 64; j++ {
				if _, err := log.AppendLocal(ctx, "msg:alpha", "msg.appended", payload); err != nil {
					b.Fatalf("AppendLocal: %v", err)
				}
			}
		}
	})

	b.Run("Batch_64", func(b *testing.B) {
		dir := b.TempDir()
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			b.Fatalf("GenerateKey: %v", err)
		}
		log, err := Open(filepath.Join(dir, "eventlog.db"), priv)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		defer log.Close()
		items := make([]LocalEventInput, 64)
		for j := range items {
			items[j] = LocalEventInput{StreamID: "msg:alpha", Kind: "msg.appended", Payload: payload}
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := log.AppendLocalBatch(ctx, items); err != nil {
				b.Fatalf("AppendLocalBatch: %v", err)
			}
		}
	})
}
