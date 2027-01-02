package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv := tbVal2(ed25519.GenerateKey(rand.Reader))(t, "generate ed25519 key: %v")
	return priv
}
func openTestLog(t *testing.T, priv ed25519.PrivateKey, opts ...Option) *Log {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "events.db")
	log, err := Open(dbPath, priv, opts...)
	tbFailIf(t, err != nil, "Open(%s): %v", dbPath, err)
	t.Cleanup(func() { _ = log.Close() })
	return log
}
func TestStoreWALModeAndRestartMonotonicity(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	dbPath, priv, fixedNow := filepath.Join(dir, "eventlog.db"), newTestKey(t), time.UnixMilli(1700000010000).UTC()
	log1 := tbVal(Open(dbPath, priv, WithClockNowFunc(func() time.Time { return fixedNow })))(t, "Open log1: %v")
	var mode string
	tbMustf(t, log1.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode), "query journal_mode: %v")
	tbFailIf(t, !strings.EqualFold(mode, "wal"), "expected WAL journal mode, got %q", mode)
	ev1, ev2 := tbVal(log1.AppendLocal(ctx, "stream:1", "test.one", []byte("a")))(t, "AppendLocal ev1: %v"), tbVal(log1.AppendLocal(ctx, "stream:1", "test.two", []byte("b")))(t, "AppendLocal ev2: %v")
	tbMustf(t, log1.Close(), "Close log1: %v")
	earlierNow := fixedNow.Add(-10 * time.Second)
	log2 := tbVal(Open(dbPath, priv, WithClockNowFunc(func() time.Time { return earlierNow })))(t, "Open log2: %v")
	defer log2.Close()
	if ev3 := tbVal(log2.AppendLocal(ctx, "stream:1", "test.three", []byte("c")))(t, "AppendLocal ev3: %v"); !ev2.HLC.Before(ev3.HLC) || !ev1.HLC.Before(ev2.HLC) {
		t.Fatalf("restart broke HLC monotonicity: ev1=%v ev2=%v ev3=%v", ev1.HLC, ev2.HLC, ev3.HLC)
	}
}
func TestStoreSignatureVerificationIdempotencyAndDrift(t *testing.T) {
	ctx, base, privA, privB := context.Background(), time.UnixMilli(1700000000000).UTC(), newTestKey(t), newTestKey(t)
	logA, logB := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base })), openTestLog(t, privB, WithClockNowFunc(func() time.Time { return base }))
	subCh, unsub := logA.Subscribe("chat:", 16)
	defer unsub()
	evB, err := logB.AppendLocal(ctx, "chat:bot1", "msg.appended", nil)
	tbFailIf(t, err != nil, "AppendLocal B: %v", err)
	evBEmptyCopy := evB
	evBEmptyCopy.Payload = []byte{}
	tbMustf(t, VerifyEvent(evBEmptyCopy), "nil vs empty payload broke canonical hash: %v")
	inserted, err := logA.Append(ctx, evB)
	tbFailIf(t, err != nil || !inserted, "expected insert=true, err=nil; got insert=%v err=%v", inserted, err)
	select {
	case got := <-subCh:
		tbFailIf(t, got.ID != evB.ID, "subscriber got wrong event id")
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscriber notification")
	}
	insertedAgain, err := logA.Append(ctx, evB)
	tbFailIf(t, err != nil || insertedAgain, "expected duplicate insert=false, err=nil; got insert=%v err=%v", insertedAgain, err)
	select {
	case extra := <-subCh:
		t.Fatalf("duplicate event must not notify subscribers, got %v", extra.IDHex())
	default:
	}
	tamperedPayload := evB
	tamperedPayload.Payload = []byte("tampered")
	if _, err := logA.Append(ctx, tamperedPayload); !errors.Is(err, ErrInvalidEventID) {
		t.Fatalf("expected ErrInvalidEventID for tampered payload, got %v", err)
	}
	forged := evB
	forged.Payload = []byte("forged")
	forgedID, err := forged.ComputeID()
	tbFailIf(t, err != nil, "ComputeID: %v", err)
	forged.ID = forgedID
	if _, err := logA.Append(ctx, forged); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for forged signature, got %v", err)
	}
	futureHLC := HLC{PhysicalMs: base.Add(2 * time.Minute).UnixMilli(), Logical: 0}
	futureEv, err := SignEvent(privB, "chat:bot1", futureHLC, "msg.appended", []byte("future"))
	tbFailIf(t, err != nil, "SignEvent future: %v", err)
	if _, err := logA.Append(ctx, futureEv); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded, got %v", err)
	}
	if _, ok, _ := logA.GetEvent(ctx, futureEv.ID); ok {
		t.Fatal("drift-rejected event must not be persisted")
	}
}
func TestQueryStreamStrictHLCOrderNeverInsertionOrder(t *testing.T) {
	ctx, base, privA, privB := context.Background(), time.UnixMilli(1700000000000).UTC(), newTestKey(t), newTestKey(t)
	tbIf(bytes.Compare(privA.Public().(ed25519.PublicKey), privB.Public().(ed25519.PublicKey)) > 0, func() { privA, privB = privB, privA })
	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base }))
	eLate, err := SignEvent(privA, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 300, Logical: 0}, "msg.appended", []byte("late"))
	tbFailIf(t, err != nil, "sign eLate: %v", err)
	var eMidLow, eMidHigh Event
	for attempt := 0; attempt < 256; attempt++ {
		if cand := tbVal(SignEvent(privA, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 200, Logical: 0}, "msg.appended", []byte(fmt.Sprintf("midLow-%d", attempt))))(t, "sign eMidLow: %v"); cand.ID[0] >= 0x80 {
			eMidLow = cand
			break
		}
	}
	tbFailNowIf(t, eMidLow.ID == [32]byte{}, "failed to construct high-byte eMidLow for HLC tie test")
	for attempt := 0; attempt < 256; attempt++ {
		if cand := tbVal(SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 200, Logical: 0}, "msg.appended", []byte(fmt.Sprintf("midHigh-%d", attempt))))(t, "sign eMidHigh: %v"); bytes.Compare(cand.ID[:], eMidLow.ID[:]) < 0 {
			eMidHigh = cand
			break
		}
	}
	tbFailNowIf(t, eMidHigh.ID == [32]byte{}, "failed to construct adversarial event_id inversion for HLC tie test")
	eEarly, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 100, Logical: 0}, "msg.appended", []byte("early"))
	tbFailIf(t, err != nil, "sign eEarly: %v", err)
	for _, ev := range []Event{eLate, eMidHigh, eMidLow, eEarly} {
		if _, err := logA.Append(ctx, ev); err != nil {
			t.Fatalf("Append %s: %v", string(ev.Payload), err)
		}
	}
	got, err := logA.QueryStream(ctx, "chat:room", HLC{}, 0)
	tbFailIf(t, err != nil, "QueryStream: %v", err)
	wantOrder := []Event{eEarly, eMidLow, eMidHigh, eLate}
	tbFailIf(t, len(got) != len(wantOrder), "expected %d events, got %d", len(wantOrder), len(got))
	for i := range wantOrder {
		tbLazyF(t, got[i].ID != wantOrder[i].ID, "order[%d] mismatch: got %q want %q", func() []any { return []any{i, string(got[i].Payload), string(wantOrder[i].Payload)} })
	}
	var hlcPaged []Event
	var afterHLC HLC
	for {
		batch := tbVal(logA.QueryStream(ctx, "chat:room", afterHLC, 1))(t, "QueryStream paged: %v")
		if len(batch) == 0 {
			break
		}
		hlcPaged, afterHLC = append(hlcPaged, batch...), batch[len(batch)-1].HLC
	}
	tbFailIf(t, len(hlcPaged) != len(wantOrder), "QueryStream HLC-paged count=%d, want %d", len(hlcPaged), len(wantOrder))
	for i := range wantOrder {
		tbLazyF(t, hlcPaged[i].ID != wantOrder[i].ID, "QueryStream HLC-paged[%d] mismatch: got %q want %q", func() []any { return []any{i, string(hlcPaged[i].Payload), string(wantOrder[i].Payload)} })
	}
	var allPaged []Event
	afterHLC = HLC{}
	for {
		batch := tbVal(logA.QueryAll(ctx, afterHLC, 1))(t, "QueryAll paged: %v")
		if len(batch) == 0 {
			break
		}
		allPaged, afterHLC = append(allPaged, batch...), batch[len(batch)-1].HLC
	}
	tbFailIf(t, len(allPaged) != len(wantOrder), "QueryAll HLC-paged count=%d, want %d", len(allPaged), len(wantOrder))
	for i := range wantOrder {
		tbLazyF(t, allPaged[i].ID != wantOrder[i].ID, "QueryAll HLC-paged[%d] mismatch: got %q want %q", func() []any { return []any{i, string(allPaged[i].Payload), string(wantOrder[i].Payload)} })
	}
	var paged []Event
	var cursor StreamCursor
	for {
		batch := tbVal(logA.QueryStreamAfterCursor(ctx, "chat:room", cursor, 1))(t, "QueryStreamAfterCursor: %v")
		if len(batch) == 0 {
			break
		}
		paged = append(paged, batch...)
		cursor = batch[len(batch)-1].Cursor()
	}
	tbFailIf(t, len(paged) != len(got), "paged count=%d, want %d", len(paged), len(got))
	for i := range got {
		tbLazyF(t, paged[i].ID != got[i].ID, "paged[%d] mismatch: got %x want %x", func() []any { return []any{i, paged[i].ID[:4], got[i].ID[:4]} })
	}
	afterEarly, err := logA.QueryStream(ctx, "chat:room", eEarly.HLC, 2)
	tbFailIf(t, err != nil, "QueryStream afterHLC: %v", err)
	tbFailIf(t, len(afterEarly) != 2, "expected 2 events after eEarly with limit 2, got %d", len(afterEarly))
	for _, ev := range afterEarly {
		tbLazyF(t, !ev.HLC.After(eEarly.HLC), "returned event %v is not strictly after %v", func() []any { return []any{ev.HLC, eEarly.HLC} })
	}
	clockBefore := logA.Clock().Last()
	validEv, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.UnixMilli() + 400}, "msg.appended", []byte("ok"))
	tbFailIf(t, err != nil, "sign validEv: %v", err)
	badDriftEv, err := SignEvent(privB, "chat:room", HLC{PhysicalMs: base.Add(5 * time.Minute).UnixMilli()}, "msg.appended", []byte("drift"))
	tbFailIf(t, err != nil, "sign badDriftEv: %v", err)
	if _, err := logA.AppendBatch(ctx, []Event{validEv, badDriftEv}); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded from AppendBatch, got %v", err)
	}
	if _, ok, _ := logA.GetEvent(ctx, validEv.ID); ok {
		t.Fatal("failed AppendBatch must not persist earlier events in the batch")
	}
	tbLazyF(t, !logA.Clock().Last().Equal(clockBefore), "failed AppendBatch must not mutate clock: got %v want %v", func() []any { return []any{logA.Clock().Last(), clockBefore} })
}

func TestCommitBatchNotIdxReadyDedupAndIntraBatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	priv := newTestKey(t)
	l := openTestLog(t, priv)

	// Seed 2 existing events.
	dup1 := makeBenchEvent(l, "unit-dup-1", 1700000000000, 1)
	dup2 := makeBenchEvent(l, "unit-dup-2", 1700000000000, 2)
	for _, ev := range []Event{dup1, dup2} {
		ins, err := l.insertEventDirect(ctx, ev, false)
		tbFailIf(t, err != nil || !ins, "seed insertEventDirect failed: ins=%v err=%v", ins, err)
	}

	// Fresh events + an intra-batch duplicate.
	fresh1 := makeBenchEvent(l, "unit-fresh-1", 1700000000100, 3)
	fresh2 := makeBenchEvent(l, "unit-fresh-2", 1700000000100, 4)

	batch := []*appendGCItem{
		{ev: dup1, done: make(chan struct{})},
		{ev: fresh1, done: make(chan struct{})},
		{ev: fresh1, done: make(chan struct{})}, // intra-batch duplicate
		{ev: dup2, done: make(chan struct{})},
		{ev: fresh2, done: make(chan struct{})},
	}

	// Force !idxReady fallback path.
	l.idIdx.mu.Lock()
	l.idIdx.initialized = false
	l.idIdx.mu.Unlock()

	l.appendGC.commitBatch(batch)

	wantInserted := []bool{false, true, false, false, true}
	for i, want := range wantInserted {
		tbFailIf(t, batch[i].err != nil, "batch[%d] unexpected err: %v", i, batch[i].err)
		tbFailIf(t, batch[i].inserted != want, "batch[%d].inserted = %v, want %v", i, batch[i].inserted, want)
	}

	var total int
	tbMust(t, l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&total))
	tbFailIf(t, total != 4, "events count = %d, want 4", total)
}
