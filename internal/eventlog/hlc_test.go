package eventlog

import (
	"bytes"
	"database/sql"
	"errors"
	"math"
	"sort"
	"sync"
	"testing"
	"time"
)

func testPeer(b byte) [32]byte {
	var p [32]byte
	for i := range p {
		p[i] = b
	}
	return p
}
func TestHLCTotalOrderAndSortableEncoding(t *testing.T) {
	peerA, peerB, peerFF := testPeer(0x01), testPeer(0x02), testPeer(0xFF)
	samples := []HLC{{PhysicalMs: math.MinInt64, Logical: 0, Peer: peerA}, {PhysicalMs: -1000, Logical: 0, Peer: peerA}, {PhysicalMs: -1, Logical: math.MaxUint32, Peer: peerFF}, {PhysicalMs: 0, Logical: 0, Peer: [32]byte{}}, {PhysicalMs: 0, Logical: 0, Peer: peerA}, {PhysicalMs: 0, Logical: 1, Peer: peerA}, {PhysicalMs: 1700000000000, Logical: 0, Peer: peerA}, {PhysicalMs: 1700000000000, Logical: 0, Peer: peerB}, {PhysicalMs: 1700000000000, Logical: 1, Peer: peerA}, {PhysicalMs: math.MaxInt64, Logical: math.MaxUint32, Peer: peerFF}}
	for i := 0; i < len(samples); i++ {
		encA := samples[i].EncodeBytes()
		dec, err := DecodeHLCBytes(encA[:])
		tbFailIf(t, err != nil, "DecodeHLCBytes(%d): %v", i, err)
		tbLazyF(t, !dec.Equal(samples[i]), "roundtrip mismatch at %d: got %+v, want %+v", func() []any { return []any{i, dec, samples[i]} })
		bin, err := samples[i].MarshalBinary()
		tbFailIf(t, err != nil, "MarshalBinary(%d): %v", i, err)
		var unm HLC
		tbMustf(t, unm.UnmarshalBinary(bin), "UnmarshalBinary(%d): %v", i)
		tbFailIf(t, !unm.Equal(samples[i]), "binary roundtrip mismatch at %d", i)
		hexStr := samples[i].EncodeSortableHex()
		decHex, err := DecodeHLCHex(hexStr)
		tbFailIf(t, err != nil || !decHex.Equal(samples[i]), "hex roundtrip failed at %d: err=%v dec=%+v", i, err, decHex)
		for j := 0; j < len(samples); j++ {
			encB, wantCmp := samples[j].EncodeBytes(), samples[i].Compare(samples[j])
			gotBytesCmp := bytes.Compare(encA[:], encB[:])
			tbFailIf(t, (wantCmp < 0 && gotBytesCmp >= 0) || (wantCmp > 0 && gotBytesCmp <= 0) || (wantCmp == 0 && gotBytesCmp != 0), "byte order mismatch between %d and %d: Compare=%d bytes.Compare=%d", i, j, wantCmp, gotBytesCmp)
			tbFailIf(t, i < j && !samples[i].Before(samples[j]), "expected samples[%d] < samples[%d]", i, j)
			tbFailIf(t, i > j && !samples[i].After(samples[j]), "expected samples[%d] > samples[%d]", i, j)
		}
	}
	db, err := sql.Open("sqlite", ":memory:")
	tbFailIf(t, err != nil, "open sqlite: %v", err)
	defer db.Close()
	tbMustf(t, tbDrop1(db.Exec(`CREATE TABLE t(k BLOB PRIMARY KEY)`)), "create table: %v")
	for i := len(samples) - 1; i >= 0; i-- {
		enc := samples[i].EncodeBytes()
		if _, err := db.Exec(`INSERT INTO t(k) VALUES (?)`, enc[:]); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	rows := tbVal(db.Query(`SELECT k FROM t ORDER BY k ASC`))(t, "query: %v")
	defer rows.Close()
	idx := 0
	for rows.Next() {
		var raw []byte
		tbMustf(t, rows.Scan(&raw), "scan: %v")
		if got := tbVal(DecodeHLCBytes(raw))(t, "decode: %v"); !got.Equal(samples[idx]) {
			t.Fatalf("sqlite order mismatch at %d: got %+v, want %+v", idx, got, samples[idx])
		}
		idx++
	}
	tbFailIf(t, idx != len(samples), "expected %d rows, got %d", len(samples), idx)
}
func TestClockMonotonicAndLogicalRollover(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	var mu sync.Mutex
	clk := NewClock(
		testPeer(0x11),
		WithNowFunc(func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}),
	)
	h1, h2 := clk.Now(), clk.Now()
	mu.Lock()
	now = now.Add(-5 * time.Second)
	mu.Unlock()
	h3 := clk.Now()
	tbFailIf(t, !h1.Before(h2) || !h2.Before(h3), "clock not strictly monotonic: h1=%v h2=%v h3=%v", h1, h2, h3)
	tbFailIf(t, h2.Logical != 1 || h3.Logical != 2 || h3.PhysicalMs != 1700000000000, "unexpected logical ticks on stalled/backward clock: h2=%+v h3=%+v", h2, h3)
	mu.Lock()
	now = time.UnixMilli(1700000001000).UTC()
	mu.Unlock()
	h4 := clk.Now()
	tbFailIf(t, h4.PhysicalMs != 1700000001000 || h4.Logical != 0, "expected logical reset on physical advance, got %+v", h4)
	clkRoll := NewClock(testPeer(0x22), WithNowFunc(func() time.Time { return time.UnixMilli(5000) }), WithInitialHLC(HLC{PhysicalMs: 5000, Logical: math.MaxUint32}))
	hr := clkRoll.Now()
	tbFailIf(t, hr.PhysicalMs != 5001 || hr.Logical != 0, "expected rollover to (5001, 0), got (%d, %d)", hr.PhysicalMs, hr.Logical)
}
func TestClockObserveAndDriftBound(t *testing.T) {
	base := time.UnixMilli(1700000000000).UTC()
	clk := NewClock(testPeer(0xAA), WithNowFunc(func() time.Time { return base }), WithMaxDrift(60*time.Second))
	local1, remoteOK := clk.Now(), HLC{PhysicalMs: base.Add(30 * time.Second).UnixMilli(), Logical: 7, Peer: testPeer(0xBB)}
	merged, err := clk.Observe(remoteOK)
	tbFailIf(t, err != nil, "Observe within drift failed: %v", err)
	tbFailIf(t, !merged.After(local1) || !merged.After(remoteOK), "merged %v not strictly after local1 %v and remote %v", merged, local1, remoteOK)
	tbFailIf(t, merged.PhysicalMs != remoteOK.PhysicalMs || merged.Logical != 8, "unexpected merged HLC: %+v", merged)
	remoteEdge := HLC{PhysicalMs: base.Add(60 * time.Second).UnixMilli(), Logical: 0, Peer: testPeer(0xBB)}
	tbMustf(t, tbDrop1(clk.Observe(remoteEdge)), "Observe at exact max drift should succeed: %v")
	beforeReject, remoteTooFar := clk.Last(), HLC{PhysicalMs: base.Add(60*time.Second + time.Millisecond).UnixMilli(), Logical: 0, Peer: testPeer(0xBB)}
	if _, err := clk.Observe(remoteTooFar); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded, got %v", err)
	}
	tbLazyF(t, !clk.Last().Equal(beforeReject), "rejected Observe mutated clock state: got %v, want %v", func() []any { return []any{clk.Last(), beforeReject} })
	extreme := HLC{PhysicalMs: math.MaxInt64, Logical: 0, Peer: testPeer(0xCC)}
	if _, err := clk.Observe(extreme); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded for MaxInt64, got %v", err)
	}
}
func TestClockConcurrentMonotonicity(t *testing.T) {
	clk := NewClock(testPeer(0x33))
	const workers = 8
	const perWorker = 200
	results := make([][]HLC, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			local := make([]HLC, perWorker)
			for i := 0; i < perWorker; i++ {
				local[i] = clk.Now()
			}
			results[w] = local
		}()
	}
	wg.Wait()
	all := make([]HLC, 0, workers*perWorker)
	for _, r := range results {
		all = append(all, r...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Before(all[j]) })
	for i := 1; i < len(all); i++ {
		tbLazyF(t, !all[i-1].Before(all[i]), "duplicate or out-of-order HLC at %d: %v vs %v", func() []any { return []any{i, all[i-1], all[i]} })
	}
}
