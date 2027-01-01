package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func makePerf20270101dID(seed uint64, salt byte) [32]byte {
	var buf [9]byte
	buf[0] = salt
	binary.LittleEndian.PutUint64(buf[1:], seed)
	return sha256.Sum256(buf[:])
}

func assertIDIndexInvariants(t *testing.T, idx *idIndex, wantLen int) {
	t.Helper()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		t.Fatalf("expected index initialized")
	}
	if len(idx.ids) != wantLen {
		t.Fatalf("len(idx.ids) = %d, want %d", len(idx.ids), wantLen)
	}
	for i := 1; i < len(idx.ids); i++ {
		if bytes.Compare(idx.ids[i-1][:], idx.ids[i][:]) >= 0 {
			t.Fatalf("idx.ids not strictly sorted at %d", i)
		}
	}
	wantFP := computeFingerprint16(idx.ids)
	if idx.fullFP != wantFP {
		t.Fatalf("fullFP mismatch: got %x, want %x", idx.fullFP, wantFP)
	}
}

func TestPerf20270101d_IDIndexAddBatchSemantics(t *testing.T) {
	// Uninitialized index must ignore addBatch.
	var uninit idIndex
	uninit.addBatch([][32]byte{makePerf20270101dID(1, 1), makePerf20270101dID(2, 1)})
	if uninit.len() != 0 {
		t.Fatalf("uninitialized index modified: len=%d", uninit.len())
	}

	// Base sorted index.
	var base [][32]byte
	for i := uint64(0); i < 64; i++ {
		var id [32]byte
		binary.BigEndian.PutUint64(id[24:], i*4+10) // values 10, 14, 18, ...
		base = append(base, id)
	}
	var idx idIndex
	idx.load(base)

	// Empty and single-element batches.
	idx.addBatch(nil)
	assertIDIndexInvariants(t, &idx, 64)

	var single [32]byte
	binary.BigEndian.PutUint64(single[24:], 5)
	idx.addBatch([][32]byte{single})
	assertIDIndexInvariants(t, &idx, 65)

	// Unordered batch with internal duplicates and existing elements.
	batch := make([][32]byte, 0, 10)
	for _, v := range []uint64{10, 12, 12, 1, 200, 14, 300, 15, 300, 10} {
		var id [32]byte
		binary.BigEndian.PutUint64(id[24:], v)
		batch = append(batch, id)
	}
	batchOrig := slices.Clone(batch)
	idx.addBatch(batch)
	// Caller slice must not be mutated.
	if !slices.Equal(batch, batchOrig) {
		t.Fatalf("addBatch mutated caller slice")
	}
	// New unique values added: 1, 12, 15, 200, 300 => 65 + 5 = 70.
	assertIDIndexInvariants(t, &idx, 70)

	// All-duplicate batch should be a no-op.
	idx.addBatch(batch)
	assertIDIndexInvariants(t, &idx, 70)

	// Tail append fast path (strictly greater than max=300).
	tail := make([][32]byte, 0, 16)
	for v := uint64(400); v < 416; v++ {
		var id [32]byte
		binary.BigEndian.PutUint64(id[24:], v)
		tail = append(tail, id)
	}
	idx.addBatch(tail)
	assertIDIndexInvariants(t, &idx, 86)

	// In-place merge path when spare capacity exists.
	// Grow capacity intentionally by appending, then insert strictly in-between.
	// Note: 250 is already present in base (60*4+10), so only 2, 3, 13, 19 are new.
	var midBatch [][32]byte
	for _, v := range []uint64{2, 3, 13, 19, 250} {
		var id [32]byte
		binary.BigEndian.PutUint64(id[24:], v)
		midBatch = append(midBatch, id)
	}
	idx.addBatch(midBatch)
	assertIDIndexInvariants(t, &idx, 90)

	// Verify contains for every inserted ID.
	for _, id := range append(append(slices.Clone(base), single), append(batch, append(tail, midBatch...)...)...) {
		found, ready := idx.contains(id)
		if !ready || !found {
			t.Fatalf("missing id %x (found=%v ready=%v)", id, found, ready)
		}
	}
}

func TestPerf20270101d_IDIndexAddBatchConcurrent(t *testing.T) {
	var idx idIndex
	idx.load(nil)

	const workers = 6
	const batchesPerWorker = 40
	const batchSize = 32

	var writerWG sync.WaitGroup
	var readerWG sync.WaitGroup
	stop := make(chan struct{})
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		probe := makePerf20270101dID(1, 0)
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = idx.contains(probe)
				_, _, _ = idx.rangeFingerprint(nil, nil)
			}
		}
	}()

	writerWG.Add(workers)
	for w := 0; w < workers; w++ {
		go func(worker int) {
			defer writerWG.Done()
			for b := 0; b < batchesPerWorker; b++ {
				batch := make([][32]byte, batchSize)
				for i := 0; i < batchSize; i++ {
					batch[i] = makePerf20270101dID(uint64(worker*10000+b*batchSize+i), 0xAA)
				}
				idx.addBatch(batch)
			}
		}(w)
	}
	writerWG.Wait()
	close(stop)
	readerWG.Wait()

	assertIDIndexInvariants(t, &idx, workers*batchesPerWorker*batchSize)
}

func TestPerf20270101d_GroupCommitBatchSemantics(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Open(filepath.Join(t.TempDir(), "eventlog.db"), priv)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	// Seed one existing event.
	seed, err := l.AppendLocal(context.Background(), "sys:gc", "sys.test", []byte(`{"n":0}`))
	if err != nil {
		t.Fatal(err)
	}

	makeItem := func(ev Event) *appendGCItem {
		return &appendGCItem{ev: ev, done: make(chan struct{})}
	}

	ev1, err := signEventWithPeer(l.privKey, l.peerID, "sys:gc", l.clock.Now(), "sys.test", []byte(`{"n":1}`))
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := signEventWithPeer(l.privKey, l.peerID, "sys:gc", l.clock.Now(), "sys.test", []byte(`{"n":2}`))
	if err != nil {
		t.Fatal(err)
	}

	// Batch containing: existing event, new event, duplicate of new event in same batch, second new event.
	batch := []*appendGCItem{
		makeItem(seed),
		makeItem(ev1),
		makeItem(ev1),
		makeItem(ev2),
	}
	l.appendGC.commitBatch(batch)

	if batch[0].err != nil || batch[0].inserted {
		t.Fatalf("seed item: inserted=%v err=%v", batch[0].inserted, batch[0].err)
	}
	if batch[1].err != nil || !batch[1].inserted {
		t.Fatalf("ev1 first: inserted=%v err=%v", batch[1].inserted, batch[1].err)
	}
	if batch[2].err != nil || batch[2].inserted {
		t.Fatalf("ev1 dup: inserted=%v err=%v", batch[2].inserted, batch[2].err)
	}
	if batch[3].err != nil || !batch[3].inserted {
		t.Fatalf("ev2: inserted=%v err=%v", batch[3].inserted, batch[3].err)
	}
	for _, id := range [][32]byte{seed.ID, ev1.ID, ev2.ID} {
		found, ready := l.idIdx.contains(id)
		if !ready || !found {
			t.Fatalf("idIdx missing %x (found=%v ready=%v)", id, found, ready)
		}
	}

	// Exercise uninitialized idIdx fallback path (must check SQLite and still stay accurate).
	l.idIdx.mu.Lock()
	l.idIdx.initialized = false
	l.idIdx.mu.Unlock()

	ev3, err := signEventWithPeer(l.privKey, l.peerID, "sys:gc", l.clock.Now(), "sys.test", []byte(`{"n":3}`))
	if err != nil {
		t.Fatal(err)
	}
	batchUninit := []*appendGCItem{
		makeItem(ev1), // already in SQLite
		makeItem(ev3), // new
	}
	l.appendGC.commitBatch(batchUninit)
	if batchUninit[0].err != nil || batchUninit[0].inserted {
		t.Fatalf("uninit ev1: inserted=%v err=%v", batchUninit[0].inserted, batchUninit[0].err)
	}
	if batchUninit[1].err != nil || !batchUninit[1].inserted {
		t.Fatalf("uninit ev3: inserted=%v err=%v", batchUninit[1].inserted, batchUninit[1].err)
	}
}

func BenchmarkPerf20270101d_IDIndex_AddBatch_SteadyRandom_64(b *testing.B) {
	const baseLen = 4096
	const batchLen = 64
	const roundsBeforeReset = 64

	base := make([][32]byte, baseLen)
	for i := range base {
		base[i] = makePerf20270101dID(uint64(i), 0x01)
	}
	slices.SortFunc(base, func(a, c [32]byte) int {
		return bytes.Compare(a[:], c[:])
	})

	batches := make([][][32]byte, roundsBeforeReset)
	for r := range batches {
		batch := make([][32]byte, batchLen)
		for i := range batch {
			batch[i] = makePerf20270101dID(uint64(1_000_000+r*batchLen+i), 0x02)
		}
		batches[r] = batch
	}

	var idx idIndex
	idx.load(base)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := i % roundsBeforeReset
		if r == 0 && i > 0 {
			b.StopTimer()
			idx.load(base)
			b.StartTimer()
		}
		idx.addBatch(batches[r])
	}
}

func BenchmarkPerf20270101d_IDIndex_AddBatch_SteadyTail_64(b *testing.B) {
	const baseLen = 4096
	const batchLen = 64
	const roundsBeforeReset = 64

	base := make([][32]byte, baseLen)
	for i := range base {
		binary.BigEndian.PutUint64(base[i][24:], uint64(i))
	}

	batches := make([][][32]byte, roundsBeforeReset)
	for r := range batches {
		batch := make([][32]byte, batchLen)
		for i := range batch {
			binary.BigEndian.PutUint64(batch[i][24:], uint64(baseLen+r*batchLen+i))
		}
		batches[r] = batch
	}

	var idx idIndex
	idx.load(base)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := i % roundsBeforeReset
		if r == 0 && i > 0 {
			b.StopTimer()
			idx.load(base)
			b.StartTimer()
		}
		idx.addBatch(batches[r])
	}
}

func BenchmarkPerf20270101d_GroupCommit_CommitBatch_32(b *testing.B) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	l, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()

	const batchSize = 32
	payload := []byte(`{"ok":true,"kind":"bench"}`)
	batch := make([]*appendGCItem, batchSize)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for j := 0; j < batchSize; j++ {
			ev, err := signEventWithPeer(l.privKey, l.peerID, "sys:bench", l.clock.Now(), "sys.bench", payload)
			if err != nil {
				b.Fatal(err)
			}
			batch[j] = &appendGCItem{ev: ev, done: make(chan struct{})}
		}
		b.StartTimer()
		l.appendGC.commitBatch(batch)
	}
}
