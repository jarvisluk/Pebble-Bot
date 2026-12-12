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
	peerA := testPeer(0x01)
	peerB := testPeer(0x02)
	peerFF := testPeer(0xFF)

	samples := []HLC{
		{PhysicalMs: math.MinInt64, Logical: 0, Peer: peerA},
		{PhysicalMs: -1000, Logical: 0, Peer: peerA},
		{PhysicalMs: -1, Logical: math.MaxUint32, Peer: peerFF},
		{PhysicalMs: 0, Logical: 0, Peer: [32]byte{}},
		{PhysicalMs: 0, Logical: 0, Peer: peerA},
		{PhysicalMs: 0, Logical: 1, Peer: peerA},
		{PhysicalMs: 1700000000000, Logical: 0, Peer: peerA},
		{PhysicalMs: 1700000000000, Logical: 0, Peer: peerB},
		{PhysicalMs: 1700000000000, Logical: 1, Peer: peerA},
		{PhysicalMs: math.MaxInt64, Logical: math.MaxUint32, Peer: peerFF},
	}

	for i := 0; i < len(samples); i++ {
		encA := samples[i].EncodeBytes()
		dec, err := DecodeHLCBytes(encA[:])
		if err != nil {
			t.Fatalf("DecodeHLCBytes(%d): %v", i, err)
		}
		if !dec.Equal(samples[i]) {
			t.Fatalf("roundtrip mismatch at %d: got %+v, want %+v", i, dec, samples[i])
		}

		bin, err := samples[i].MarshalBinary()
		if err != nil {
			t.Fatalf("MarshalBinary(%d): %v", i, err)
		}
		var unm HLC
		if err := unm.UnmarshalBinary(bin); err != nil {
			t.Fatalf("UnmarshalBinary(%d): %v", i, err)
		}
		if !unm.Equal(samples[i]) {
			t.Fatalf("binary roundtrip mismatch at %d", i)
		}

		hexStr := samples[i].EncodeSortableHex()
		decHex, err := DecodeHLCHex(hexStr)
		if err != nil || !decHex.Equal(samples[i]) {
			t.Fatalf("hex roundtrip failed at %d: err=%v dec=%+v", i, err, decHex)
		}

		for j := 0; j < len(samples); j++ {
			encB := samples[j].EncodeBytes()
			wantCmp := samples[i].Compare(samples[j])
			gotBytesCmp := bytes.Compare(encA[:], encB[:])
			if (wantCmp < 0 && gotBytesCmp >= 0) ||
				(wantCmp > 0 && gotBytesCmp <= 0) ||
				(wantCmp == 0 && gotBytesCmp != 0) {
				t.Fatalf("byte order mismatch between %d and %d: Compare=%d bytes.Compare=%d", i, j, wantCmp, gotBytesCmp)
			}
			if i < j && !samples[i].Before(samples[j]) {
				t.Fatalf("expected samples[%d] < samples[%d]", i, j)
			}
			if i > j && !samples[i].After(samples[j]) {
				t.Fatalf("expected samples[%d] > samples[%d]", i, j)
			}
		}
	}

	// Verify SQLite BLOB sorting matches HLC.Compare identically.
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t(k BLOB PRIMARY KEY)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	for i := len(samples) - 1; i >= 0; i-- {
		enc := samples[i].EncodeBytes()
		if _, err := db.Exec(`INSERT INTO t(k) VALUES (?)`, enc[:]); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	rows, err := db.Query(`SELECT k FROM t ORDER BY k ASC`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	idx := 0
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got, err := DecodeHLCBytes(raw)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !got.Equal(samples[idx]) {
			t.Fatalf("sqlite order mismatch at %d: got %+v, want %+v", idx, got, samples[idx])
		}
		idx++
	}
	if idx != len(samples) {
		t.Fatalf("expected %d rows, got %d", len(samples), idx)
	}
}

func TestClockMonotonicAndLogicalRollover(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	var mu sync.Mutex
	clk := NewClock(testPeer(0x11), WithNowFunc(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}))

	h1 := clk.Now()
	h2 := clk.Now()
	// Wall clock jumps backwards by 5 seconds.
	mu.Lock()
	now = now.Add(-5 * time.Second)
	mu.Unlock()
	h3 := clk.Now()

	if !h1.Before(h2) || !h2.Before(h3) {
		t.Fatalf("clock not strictly monotonic: h1=%v h2=%v h3=%v", h1, h2, h3)
	}
	if h2.Logical != 1 || h3.Logical != 2 || h3.PhysicalMs != 1700000000000 {
		t.Fatalf("unexpected logical ticks on stalled/backward clock: h2=%+v h3=%+v", h2, h3)
	}

	// Wall clock advances past last physical time -> logical resets to 0.
	mu.Lock()
	now = time.UnixMilli(1700000001000).UTC()
	mu.Unlock()
	h4 := clk.Now()
	if h4.PhysicalMs != 1700000001000 || h4.Logical != 0 {
		t.Fatalf("expected logical reset on physical advance, got %+v", h4)
	}

	// Logical MaxUint32 rollover increments PhysicalMs without wrapping backward.
	clkRoll := NewClock(
		testPeer(0x22),
		WithNowFunc(func() time.Time { return time.UnixMilli(5000) }),
		WithInitialHLC(HLC{PhysicalMs: 5000, Logical: math.MaxUint32}),
	)
	hr := clkRoll.Now()
	if hr.PhysicalMs != 5001 || hr.Logical != 0 {
		t.Fatalf("expected rollover to (5001, 0), got (%d, %d)", hr.PhysicalMs, hr.Logical)
	}
}

func TestClockObserveAndDriftBound(t *testing.T) {
	base := time.UnixMilli(1700000000000).UTC()
	clk := NewClock(
		testPeer(0xAA),
		WithNowFunc(func() time.Time { return base }),
		WithMaxDrift(60*time.Second),
	)

	local1 := clk.Now()

	// Remote within max drift (+30s) merges cleanly and advances local clock past remote.
	remoteOK := HLC{PhysicalMs: base.Add(30 * time.Second).UnixMilli(), Logical: 7, Peer: testPeer(0xBB)}
	merged, err := clk.Observe(remoteOK)
	if err != nil {
		t.Fatalf("Observe within drift failed: %v", err)
	}
	if !merged.After(local1) || !merged.After(remoteOK) {
		t.Fatalf("merged %v not strictly after local1 %v and remote %v", merged, local1, remoteOK)
	}
	if merged.PhysicalMs != remoteOK.PhysicalMs || merged.Logical != 8 {
		t.Fatalf("unexpected merged HLC: %+v", merged)
	}

	// Remote at exact boundary (+60s) is accepted.
	remoteEdge := HLC{PhysicalMs: base.Add(60 * time.Second).UnixMilli(), Logical: 0, Peer: testPeer(0xBB)}
	if _, err := clk.Observe(remoteEdge); err != nil {
		t.Fatalf("Observe at exact max drift should succeed: %v", err)
	}

	// Remote exceeding max drift (+60s + 1ms) is rejected without mutating clock.
	beforeReject := clk.Last()
	remoteTooFar := HLC{PhysicalMs: base.Add(60*time.Second + time.Millisecond).UnixMilli(), Logical: 0, Peer: testPeer(0xBB)}
	if _, err := clk.Observe(remoteTooFar); !errors.Is(err, ErrClockDriftExceeded) {
		t.Fatalf("expected ErrClockDriftExceeded, got %v", err)
	}
	if !clk.Last().Equal(beforeReject) {
		t.Fatalf("rejected Observe mutated clock state: got %v, want %v", clk.Last(), beforeReject)
	}

	// Extreme MaxInt64 future timestamp must not overflow signed arithmetic.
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
		if !all[i-1].Before(all[i]) {
			t.Fatalf("duplicate or out-of-order HLC at %d: %v vs %v", i, all[i-1], all[i])
		}
	}
}
