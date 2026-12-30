package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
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

func makeLeaseEventPayload(t *testing.T, taskID, owner string, epoch uint64, active bool, updatedAt time.Time) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"lease": map[string]any{
			"taskId":     taskID,
			"ownerPeer":  owner,
			"epoch":      epoch,
			"acquiredAt": updatedAt.Add(-time.Minute).UTC().Format(time.RFC3339Nano),
			"expiresAt":  updatedAt.Add(30 * time.Second).UTC().Format(time.RFC3339Nano),
			"active":     active,
		},
		"updatedAt": updatedAt.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatalf("marshal lease payload: %v", err)
	}
	return raw
}

func TestCompactDurableLeasesPreservesIntegrityAndPreventsResurrection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	oldBase := time.Now().UTC().Add(-2 * time.Hour)
	var oldClkMu sync.Mutex
	oldNow := oldBase
	oldClockFn := func() time.Time {
		oldClkMu.Lock()
		defer oldClkMu.Unlock()
		oldNow = oldNow.Add(10 * time.Millisecond)
		return oldNow
	}

	privA := newTestKey(t)
	privB := newTestKey(t)
	logA, err := Open(filepath.Join(t.TempDir(), "logA.db"), privA, WithClockNowFunc(oldClockFn))
	if err != nil {
		t.Fatalf("Open logA: %v", err)
	}
	defer logA.Close()
	logB, err := Open(filepath.Join(t.TempDir(), "logB.db"), privB)
	if err != nil {
		t.Fatalf("Open logB: %v", err)
	}
	defer logB.Close()

	// 1. Write 20 non-lease events across msg/task/step streams.
	nonLeaseInputs := make([]LocalEventInput, 0, 20)
	for i := 0; i < 10; i++ {
		nonLeaseInputs = append(nonLeaseInputs,
			LocalEventInput{StreamID: "msg:alpha", Kind: "msg.appended", Payload: []byte(fmt.Sprintf(`{"n":%d}`, i))},
			LocalEventInput{StreamID: "task:old-task", Kind: "durable.step", Payload: []byte(fmt.Sprintf(`{"step":%d}`, i))},
		)
	}
	nonLeaseEvs, err := logA.AppendLocalBatch(ctx, nonLeaseInputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch non-lease: %v", err)
	}

	// 2. Write 600 historical durable.lease events for task:old-task:
	// 598 epoch-1 heartbeats, 1 epoch-2 active takeover, 1 epoch-2 release (winner).
	leaseInputs := make([]LocalEventInput, 0, 600)
	for i := 0; i < 598; i++ {
		leaseInputs = append(leaseInputs, LocalEventInput{
			StreamID: "task:old-task",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "old-task", "peer-a", 1, true, oldBase.Add(time.Duration(i)*time.Second)),
		})
	}
	leaseInputs = append(leaseInputs,
		LocalEventInput{
			StreamID: "task:old-task",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "old-task", "peer-b", 2, true, oldBase.Add(600*time.Second)),
		},
		LocalEventInput{
			StreamID: "task:old-task",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "old-task", "peer-b", 2, false, oldBase.Add(605*time.Second)),
		},
	)
	oldLeaseEvs, err := logA.AppendLocalBatch(ctx, leaseInputs)
	if err != nil {
		t.Fatalf("AppendLocalBatch old leases: %v", err)
	}
	expectedWinnerID := oldLeaseEvs[len(oldLeaseEvs)-1].ID

	// 3. Write 2 unknown-schema durable.lease events (must be retained untouched).
	unknownInputs := []LocalEventInput{
		{StreamID: "task:unknown-fmt", Kind: DurableLeaseEventKind, Payload: []byte(`{"futureFormat":1}`)},
		{StreamID: "task:unknown-fmt", Kind: DurableLeaseEventKind, Payload: []byte(`{"futureFormat":2}`)},
	}
	if _, err := logA.AppendLocalBatch(ctx, unknownInputs); err != nil {
		t.Fatalf("AppendLocalBatch unknown leases: %v", err)
	}

	// 4. Write 5 fresh durable.lease events near "now" (protected by MinAge).
	nowWall := time.Now().UTC()
	oldClkMu.Lock()
	oldNow = nowWall.Add(-10 * time.Second)
	oldClkMu.Unlock()
	freshInputs := make([]LocalEventInput, 5)
	for i := range freshInputs {
		freshInputs[i] = LocalEventInput{
			StreamID: "task:fresh-task",
			Kind:     DurableLeaseEventKind,
			Payload:  makeLeaseEventPayload(t, "fresh-task", "peer-a", 1, true, nowWall.Add(time.Duration(i)*time.Millisecond)),
		}
	}
	if _, err := logA.AppendLocalBatch(ctx, freshInputs); err != nil {
		t.Fatalf("AppendLocalBatch fresh leases: %v", err)
	}

	// Seed logB directly with ALL 600 historical oldLeaseEvs via raw insert to
	// simulate an older un-compacted peer that still holds every historical heartbeat.
	if err := seedRawEventsForTest(ctx, logB, oldLeaseEvs); err != nil {
		t.Fatalf("seedRawEventsForTest logB: %v", err)
	}

	// 5. Run compaction with concurrent non-lease appends to validate race safety.
	var appendWG sync.WaitGroup
	appendWG.Add(1)
	go func() {
		defer appendWG.Done()
		for i := 0; i < 15; i++ {
			_, _ = logA.AppendLocal(ctx, "msg:concurrent", "msg.appended", []byte(fmt.Sprintf(`{"c":%d}`, i)))
		}
	}()

	compactRep, err := logA.CompactDurableLeases(ctx, CompactDurableLeasesOptions{
		MinAge:           5 * time.Minute,
		Now:              nowWall,
		Vacuum:           true,
		VacuumMinDeleted: 100,
	})
	appendWG.Wait()
	if err != nil {
		t.Fatalf("CompactDurableLeases(MinAge=5m): %v", err)
	}
	if compactRep.EventsDeleted != 599 {
		t.Fatalf("EventsDeleted = %d, want 599", compactRep.EventsDeleted)
	}
	if !compactRep.Vacuumed {
		t.Fatalf("expected Vacuumed=true after deleting %d rows", compactRep.EventsDeleted)
	}

	// Verify task:old-task retained all 10 durable.step events + ONLY the 1 winning durable.lease.
	oldTaskEvs, err := logA.QueryStream(ctx, "task:old-task", HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream(task:old-task): %v", err)
	}
	var oldSteps, oldLeases int
	var gotWinnerID [32]byte
	for _, ev := range oldTaskEvs {
		if verr := VerifyEvent(ev); verr != nil {
			t.Fatalf("retained event %x failed VerifyEvent: %v", ev.ID[:4], verr)
		}
		switch ev.Kind {
		case "durable.step":
			oldSteps++
		case DurableLeaseEventKind:
			oldLeases++
			gotWinnerID = ev.ID
		}
	}
	if oldSteps != 10 || oldLeases != 1 || gotWinnerID != expectedWinnerID {
		t.Fatalf("task:old-task after compact: steps=%d leases=%d winnerMatch=%v", oldSteps, oldLeases, gotWinnerID == expectedWinnerID)
	}

	// Fresh task events were protected by MinAge=5m.
	freshEvs, err := logA.QueryStream(ctx, "task:fresh-task", HLC{}, 0)
	if err != nil || len(freshEvs) != 5 {
		t.Fatalf("expected 5 protected fresh lease events, got %d err=%v", len(freshEvs), err)
	}
	// Unknown-schema lease events were preserved untouched.
	unkEvs, err := logA.QueryStream(ctx, "task:unknown-fmt", HLC{}, 0)
	if err != nil || len(unkEvs) != 2 {
		t.Fatalf("expected 2 unknown-format lease events retained, got %d err=%v", len(unkEvs), err)
	}

	// Compact with MinAge=0 compacts fresh-task down to 1 too.
	rep2, err := logA.CompactDurableLeases(ctx, CompactDurableLeasesOptions{MinAge: 0})
	if err != nil || rep2.EventsDeleted != 4 {
		t.Fatalf("CompactDurableLeases(MinAge=0): rep=%+v err=%v", rep2, err)
	}

	// Verify ALL remaining events in logA pass VerifyEvent and match CountEvents / ListEventIDs.
	allRemaining, err := logA.QueryAll(ctx, HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryAll after compact+vacuum: %v", err)
	}
	for _, ev := range allRemaining {
		if verr := VerifyEvent(ev); verr != nil {
			t.Fatalf("event %x (%s/%s) failed VerifyEvent: %v", ev.ID[:4], ev.StreamID, ev.Kind, verr)
		}
	}
	cnt, err := logA.CountEvents(ctx)
	if err != nil || int(cnt) != len(allRemaining) {
		t.Fatalf("CountEvents=%d != len(QueryAll)=%d (err=%v)", cnt, len(allRemaining), err)
	}
	ids, err := logA.ListEventIDs(ctx)
	if err != nil || len(ids) != len(allRemaining) {
		t.Fatalf("ListEventIDs=%d != len(QueryAll)=%d (err=%v)", len(ids), len(allRemaining), err)
	}
	// Verify prepared readDB GetEvent still works after VACUUM.
	if gotEv, found, gerr := logA.GetEvent(ctx, nonLeaseEvs[0].ID); gerr != nil || !found || gotEv.ID != nonLeaseEvs[0].ID {
		t.Fatalf("GetEvent after VACUUM failed: found=%v err=%v", found, gerr)
	}

	// 6. Reconcile compacted logA against un-compacted logB (600 old lease events):
	// superseded lease events must NOT be resurrected into logA.
	reconcileLogsPair := func(a, b *Log) (ReconcileStats, ReconcileStats) {
		c1, c2 := net.Pipe()
		defer c1.Close()
		defer c2.Close()
		rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
		defer rcancel()
		type res struct {
			st  ReconcileStats
			err error
		}
		ch := make(chan res, 1)
		go func() {
			st, rerr := b.Reconcile(rctx, c2, a.PeerID())
			ch <- res{st: st, err: rerr}
		}()
		stA, errA := a.Reconcile(rctx, c1, b.PeerID())
		resB := <-ch
		if errA != nil || resB.err != nil {
			t.Fatalf("Reconcile failed: errA=%v errB=%v", errA, resB.err)
		}
		return stA, resB.st
	}

	reconcileLogsPair(logA, logB)
	afterSyncEvs, err := logA.QueryStream(ctx, "task:old-task", HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream after sync: %v", err)
	}
	leaseCountAfterSync := 0
	for _, ev := range afterSyncEvs {
		if ev.Kind == DurableLeaseEventKind {
			leaseCountAfterSync++
		}
	}
	if leaseCountAfterSync != 1 {
		t.Fatalf("superseded durable.lease events resurrected during reconcile: got %d, want 1", leaseCountAfterSync)
	}

	// 7. Once logB also compacts, both peers converge to identical fingerprints (0 sent, 0 received).
	if _, err := logB.CompactDurableLeases(ctx, CompactDurableLeasesOptions{MinAge: 0}); err != nil {
		t.Fatalf("logB.CompactDurableLeases: %v", err)
	}
	stA2, stB2 := reconcileLogsPair(logA, logB)
	if stA2.Sent != 0 || stA2.Received != 0 || stB2.Sent != 0 || stB2.Received != 0 {
		t.Fatalf("expected 0 delta after both peers compacted, got stA=%+v stB=%+v", stA2, stB2)
	}
}

func seedRawEventsForTest(ctx context.Context, l *Log, events []Event) error {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO events(event_id, stream_id, hlc_ms, hlc_seq, author_peer, kind, payload, sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	ids := make([][32]byte, 0, len(events))
	for _, ev := range events {
		res, execErr := stmt.ExecContext(ctx, ev.ID[:], ev.StreamID, ev.HLC.PhysicalMs, ev.HLC.Logical, ev.AuthorPeer[:], ev.Kind, ev.Payload, ev.Sig)
		if execErr != nil {
			return execErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			ids = append(ids, ev.ID)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if len(ids) > 0 {
		l.eventCount.Add(int64(len(ids)))
		l.idIdx.addBatch(ids)
	}
	return nil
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
