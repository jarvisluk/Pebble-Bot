package eventlog

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
)

func makeBenchEvent(l *Log, tag string, hlcMs int64, hlcSeq uint32) Event {
	id := sha256.Sum256([]byte(tag))
	ev := Event{
		ID:         id,
		StreamID:   "bench-stream",
		HLC:        HLC{PhysicalMs: hlcMs, Logical: hlcSeq},
		AuthorPeer: l.peerID,
		Kind:       "bench.note",
		Payload:    []byte(`{"ok":true}`),
		Sig:        make([]byte, 64),
	}
	return ev
}

func BenchmarkCommitBatchNotIdxReady100Dupes(b *testing.B) {
	l := openR21EventLog(b)
	ctx := context.Background()
	const batchSize = 100
	baseBatch := make([]*appendGCItem, batchSize)
	for i := 0; i < batchSize; i++ {
		ev := makeBenchEvent(l, fmt.Sprintf("dup-%03d", i), 1700000000000, uint32(i+1))
		if ins, err := l.insertEventDirect(ctx, ev, false); err != nil || !ins {
			b.Fatalf("seed insertEventDirect(%d): ins=%v err=%v", i, ins, err)
		}
		baseBatch[i] = &appendGCItem{ev: ev, done: make(chan struct{})}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for iter := 0; iter < b.N; iter++ {
		l.idIdx.mu.Lock()
		l.idIdx.initialized = false
		l.idIdx.mu.Unlock()

		for i := range baseBatch {
			baseBatch[i].inserted = false
			baseBatch[i].err = nil
		}
		l.appendGC.commitBatch(baseBatch)
		for i := range baseBatch {
			if baseBatch[i].err != nil {
				b.Fatalf("commitBatch err[%d]: %v", i, baseBatch[i].err)
			}
			if baseBatch[i].inserted {
				b.Fatalf("expected duplicate at %d not inserted", i)
			}
		}
	}
}

func BenchmarkCommitBatchNotIdxReady100Mixed(b *testing.B) {
	l := openR21EventLog(b)
	ctx := context.Background()
	const batchSize = 100
	const dupeCount = 50
	dupes := make([]Event, dupeCount)
	for i := 0; i < dupeCount; i++ {
		ev := makeBenchEvent(l, fmt.Sprintf("mix-dup-%03d", i), 1700000000000, uint32(i+1))
		if ins, err := l.insertEventDirect(ctx, ev, false); err != nil || !ins {
			b.Fatalf("seed insertEventDirect(%d): ins=%v err=%v", i, ins, err)
		}
		dupes[i] = ev
	}
	batch := make([]*appendGCItem, batchSize)
	seq := 0

	b.ReportAllocs()
	b.ResetTimer()
	for iter := 0; iter < b.N; iter++ {
		seq++
		l.idIdx.mu.Lock()
		l.idIdx.initialized = false
		l.idIdx.mu.Unlock()

		for i := 0; i < dupeCount; i++ {
			batch[i] = &appendGCItem{ev: dupes[i], done: make(chan struct{})}
		}
		for i := dupeCount; i < batchSize; i++ {
			ev := makeBenchEvent(l, fmt.Sprintf("mix-new-%d-%03d", seq, i), 1700000001000+int64(seq), uint32(i+1))
			batch[i] = &appendGCItem{ev: ev, done: make(chan struct{})}
		}
		l.appendGC.commitBatch(batch)
		for i := 0; i < batchSize; i++ {
			if batch[i].err != nil {
				b.Fatalf("commitBatch err[%d]: %v", i, batch[i].err)
			}
			if i < dupeCount && batch[i].inserted {
				b.Fatalf("expected dup[%d] skipped", i)
			}
			if i >= dupeCount && !batch[i].inserted {
				b.Fatalf("expected new[%d] inserted (seq=%d bN=%d id=%x err=%v)", i, seq, b.N, batch[i].ev.ID[:4], batch[i].err)
			}
		}
	}
}
