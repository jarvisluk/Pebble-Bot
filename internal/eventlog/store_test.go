package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return priv
}

func openTestLog(t *testing.T, priv ed25519.PrivateKey, opts ...Option) *Log {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "events.db")
	log, err := Open(dbPath, priv, opts...)
	if err != nil {
		t.Fatalf("Open(%s): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = log.Close() })
	return log
}

func TestStoreWALModeAndRestartMonotonicity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "eventlog.db")
	priv := newTestKey(t)

	fixedNow := time.UnixMilli(1700000010000).UTC()
	log1, err := Open(dbPath, priv, WithClockNowFunc(func() time.Time { return fixedNow }))
	if err != nil {
		t.Fatalf("Open log1: %v", err)
	}

	var mode string
	if err := log1.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("expected WAL journal mode, got %q", mode)
	}

	ev1, err := log1.AppendLocal(ctx, "stream:1", "test.one", []byte("a"))
	if err != nil {
		t.Fatalf("AppendLocal ev1: %v", err)
	}
	ev2, err := log1.AppendLocal(ctx, "stream:1", "test.two", []byte("b"))
	if err != nil {
		t.Fatalf("AppendLocal ev2: %v", err)
	}
	if err := log1.Close(); err != nil {
		t.Fatalf("Close log1: %v", err)
	}

	// Reopen with wall clock slightly behind previous persisted events.
	earlierNow := fixedNow.Add(-10 * time.Second)
	log2, err := Open(dbPath, priv, WithClockNowFunc(func() time.Time { return earlierNow }))
	if err != nil {
		t.Fatalf("Open log2: %v", err)
	}
	defer log2.Close()

	ev3, err := log2.AppendLocal(ctx, "stream:1", "test.three", []byte("c"))
	if err != nil {
		t.Fatalf("AppendLocal ev3: %v", err)
	}
	if !ev2.HLC.Before(ev3.HLC) || !ev1.HLC.Before(ev2.HLC) {
		t.Fatalf("restart broke HLC monotonicity: ev1=%v ev2=%v ev3=%v", ev1.HLC, ev2.HLC, ev3.HLC)
	}
}

func TestStoreSignatureVerificationIdempotencyAndDrift(t *testing.T) {
	ctx := context.Background()
	base := time.UnixMilli(1700000000000).UTC()
	privA := newTestKey(t)
	privB := newTestKey(t)

	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base }))
	logB := openTestLog(t, privB, WithClockNowFunc(func() time.Time { return base }))

	subCh, unsub := logA.Subscribe("chat:", 16)
	defer unsub()

	// Append local event on B and verify nil vs []byte{} canonical determinism.
	evB, err := logB.AppendLocal(ctx, "chat:bot1", "msg.appended", nil)
	if err != nil {
		t.Fatalf("AppendLocal B: %v", err)
	}
	evBEmptyCopy := evB
	evBEmptyCopy.Payload = []byte{}
	if err := VerifyEvent(evBEmptyCopy); err != nil {
		t.Fatalf("nil vs empty payload broke canonical hash: %v", err)
	}

	// Valid remote event is accepted on A and notifies subscribers once.
	inserted, err := logA.Append(ctx, evB)
	if err != nil || !inserted {
		t.Fatalf("expected insert=true, err=nil; got insert=%v err=%v", inserted, err)
	}
	select {
	case got := <-subCh:
		if got.ID != evB.ID {
			t.Fatalf("subscriber got wrong event id")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscriber notification")
	}

	// Re-appending the same event is echo-proof (idempotent no-op, no subscriber notification).
	insertedAgain, err := logA.Append(ctx, evB)
	if err != nil || insertedAgain {
		t.Fatalf("expected duplicate insert=false, err=nil; got insert=%v err=%v", insertedAgain, err)
	}
	select {
	case extra := <-subCh:
		t.Fatalf("duplicate event must not notify subscribers, got %v", extra.IDHex())
	default:
	}

	// Tampered payload rejected with ErrInvalidEventID.
	tamperedPayload := evB
	tamperedPayload.Payload = []byte("tampered")
	if _, err := logA.Append(ctx, tamperedPayload); !errors.Is(err, ErrInvalidEventID) {
		t.Fatalf("expected ErrInvalidEventID for tampered payload, got %v", err)
	}

	// Recomputed ID with wrong signature rejected with ErrInvalidSignature.
	forged := evB
	forged.Payload = []byte("forged")
	forgedID, err := forged.ComputeID()
	if err != nil {
		t.Fatalf("ComputeID: %v", err)
	}
	forged.ID = forgedID
	if _, err := logA.Append(ctx, forged); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for forged signature, got %v", err)
	}

	// Remote event from far future rejected with ErrClockDriftExceeded.
	futureHLC := HLC{PhysicalMs: base.Add(2 * time.Minute).UnixMilli(), Logical: 0}
	futureEv, err := SignEvent(privB, "chat:bot1", futureHLC, "msg.appended", []byte("future"))
	if err != nil {
		t.Fatalf("SignEvent future: %v", err)
	}
	if _, err := logA.Append(ctx, futureEv); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded, got %v", err)
	}
	if _, ok, _ := logA.GetEvent(ctx, futureEv.ID); ok {
		t.Fatal("drift-rejected event must not be persisted")
	}
}

func TestQueryStreamStrictHLCOrderNeverInsertionOrder(t *testing.T) {
	ctx := context.Background()
	base := time.UnixMilli(1700000000000).UTC()
	privA := newTestKey(t)
	privB := newTestKey(t)

	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base }))

	// Create events at different HLC times, plus an exact (hlc_ms, hlc_seq) tie between A and B.
	eLate, err := SignEvent(privA, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 300, Logical: 0}, "msg.appended", []byte("late"))
	if err != nil {
		t.Fatalf("sign eLate: %v", err)
	}
	eMidA, err := SignEvent(privA, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 200, Logical: 0}, "msg.appended", []byte("midA"))
	if err != nil {
		t.Fatalf("sign eMidA: %v", err)
	}
	eMidB, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 200, Logical: 0}, "msg.appended", []byte("midB"))
	if err != nil {
		t.Fatalf("sign eMidB: %v", err)
	}
	eEarly, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 100, Logical: 0}, "msg.appended", []byte("early"))
	if err != nil {
		t.Fatalf("sign eEarly: %v", err)
	}

	// Deliberately insert in reverse chronological order: late -> midB -> midA -> early.
	for _, ev := range []Event{eLate, eMidB, eMidA, eEarly} {
		if _, err := logA.Append(ctx, ev); err != nil {
			t.Fatalf("Append %s: %v", string(ev.Payload), err)
		}
	}

	got, err := logA.QueryStream(ctx, "chat:room", HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("expected 4 events, got %d", len(got))
	}
	if got[0].ID != eEarly.ID {
		t.Fatalf("first event should be eEarly, got %s", string(got[0].Payload))
	}
	if got[3].ID != eLate.ID {
		t.Fatalf("last event should be eLate, got %s", string(got[3].Payload))
	}
	// Verify tie-breaking strictly by event_id ascending for equal (hlc_ms, hlc_seq).
	if string(got[1].ID[:]) >= string(got[2].ID[:]) {
		t.Fatalf("expected tie ordered by event_id ASC: %x vs %x", got[1].ID[:4], got[2].ID[:4])
	}

	// Verify exact keyset pagination via QueryStreamAfterCursor never skips tied events.
	var paged []Event
	var cursor StreamCursor
	for {
		batch, err := logA.QueryStreamAfterCursor(ctx, "chat:room", cursor, 1)
		if err != nil {
			t.Fatalf("QueryStreamAfterCursor: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		paged = append(paged, batch...)
		cursor = batch[len(batch)-1].Cursor()
	}
	if len(paged) != len(got) {
		t.Fatalf("paged count=%d, want %d", len(paged), len(got))
	}
	for i := range got {
		if paged[i].ID != got[i].ID {
			t.Fatalf("paged[%d] mismatch: got %x want %x", i, paged[i].ID[:4], got[i].ID[:4])
		}
	}

	// Verify QueryStream with afterHLC and limit returns strictly newer events in HLC order.
	afterEarly, err := logA.QueryStream(ctx, "chat:room", eEarly.HLC, 2)
	if err != nil {
		t.Fatalf("QueryStream afterHLC: %v", err)
	}
	if len(afterEarly) != 2 {
		t.Fatalf("expected 2 events after eEarly with limit 2, got %d", len(afterEarly))
	}
	for _, ev := range afterEarly {
		if !ev.HLC.After(eEarly.HLC) {
			t.Fatalf("returned event %v is not strictly after %v", ev.HLC, eEarly.HLC)
		}
	}

	// Verify AppendBatch is atomic on drift violation (neither DB nor clock mutated).
	clockBefore := logA.Clock().Last()
	validEv, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 400}, "msg.appended", []byte("ok"))
	if err != nil {
		t.Fatalf("sign validEv: %v", err)
	}
	badDriftEv, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.Add(5 * time.Minute).UnixMilli()}, "msg.appended", []byte("drift"))
	if err != nil {
		t.Fatalf("sign badDriftEv: %v", err)
	}
	if _, err := logA.AppendBatch(ctx, []Event{validEv, badDriftEv}); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded from AppendBatch, got %v", err)
	}
	if _, ok, _ := logA.GetEvent(ctx, validEv.ID); ok {
		t.Fatal("failed AppendBatch must not persist earlier events in the batch")
	}
	if !logA.Clock().Last().Equal(clockBefore) {
		t.Fatalf("failed AppendBatch must not mutate clock: got %v want %v", logA.Clock().Last(), clockBefore)
	}
}
