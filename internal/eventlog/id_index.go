package eventlog

import (
	"bytes"
	"encoding/binary"
	"slices"
	"sync"
)

func xorFingerprint16(fp *[16]byte, id [32]byte) {
	lo := binary.LittleEndian.Uint64(fp[0:8]) ^ binary.LittleEndian.Uint64(id[0:8])
	hi := binary.LittleEndian.Uint64(fp[8:16]) ^ binary.LittleEndian.Uint64(id[8:16])
	binary.LittleEndian.PutUint64(fp[0:8], lo)
	binary.LittleEndian.PutUint64(fp[8:16], hi)
}

type idIndex struct {
	mu          sync.RWMutex
	ids         [][32]byte
	fullFP      [16]byte
	prefixLo    []uint64
	prefixHi    []uint64
	prefixValid bool
	initialized bool
}

func (idx *idIndex) rebuildPrefixLocked() {
	n := len(idx.ids)
	if cap(idx.prefixLo) < n+1 {
		idx.prefixLo = make([]uint64, n+1)
		idx.prefixHi = make([]uint64, n+1)
	} else {
		idx.prefixLo = idx.prefixLo[:n+1]
		idx.prefixHi = idx.prefixHi[:n+1]
	}
	var lo, hi uint64
	idx.prefixLo[0] = 0
	idx.prefixHi[0] = 0
	for i := range idx.ids {
		lo ^= binary.LittleEndian.Uint64(idx.ids[i][0:8])
		hi ^= binary.LittleEndian.Uint64(idx.ids[i][8:16])
		idx.prefixLo[i+1] = lo
		idx.prefixHi[i+1] = hi
	}
	binary.LittleEndian.PutUint64(idx.fullFP[0:8], lo)
	binary.LittleEndian.PutUint64(idx.fullFP[8:16], hi)
	idx.prefixValid = true
}

func (idx *idIndex) fingerprintSpanLocked(lo, hi int) [16]byte {
	if !idx.prefixValid {
		return computeFingerprint16(idx.ids[lo:hi])
	}
	var fp [16]byte
	binary.LittleEndian.PutUint64(fp[0:8], idx.prefixLo[hi]^idx.prefixLo[lo])
	binary.LittleEndian.PutUint64(fp[8:16], idx.prefixHi[hi]^idx.prefixHi[lo])
	return fp
}

func (idx *idIndex) ensurePrefixRLocked() {
	if idx.prefixValid || !idx.initialized {
		return
	}
	idx.mu.RUnlock()
	idx.mu.Lock()
	if idx.initialized && !idx.prefixValid {
		idx.rebuildPrefixLocked()
	}
	idx.mu.Unlock()
	idx.mu.RLock()
}

func (idx *idIndex) ensurePrefix() {
	if idx == nil {
		return
	}
	idx.mu.RLock()
	need := idx.initialized && !idx.prefixValid
	idx.mu.RUnlock()
	if !need {
		return
	}
	idx.mu.Lock()
	if idx.initialized && !idx.prefixValid {
		idx.rebuildPrefixLocked()
	}
	idx.mu.Unlock()
}

func (idx *idIndex) len() int {
	if idx == nil {
		return 0
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return 0
	}
	return len(idx.ids)
}

func (idx *idIndex) load(sorted [][32]byte) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	copied := make([][32]byte, len(sorted))
	copy(copied, sorted)
	idx.ids = copied
	idx.initialized = true
	idx.rebuildPrefixLocked()
}

func searchIDIndex(ids [][32]byte, target [32]byte) int {
	lo, hi := 0, len(ids)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if bytes.Compare(ids[mid][:], target[:]) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func searchIDIndexBytes(ids [][32]byte, target []byte) int {
	lo, hi := 0, len(ids)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if bytes.Compare(ids[mid][:], target) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (idx *idIndex) addLocked(id [32]byte) {
	i := searchIDIndex(idx.ids, id)
	if i < len(idx.ids) && idx.ids[i] == id {
		return
	}
	idx.ids = append(idx.ids, [32]byte{})
	copy(idx.ids[i+1:], idx.ids[i:])
	idx.ids[i] = id
	xorFingerprint16(&idx.fullFP, id)
	idx.prefixValid = false
}

func (idx *idIndex) add(id [32]byte) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized {
		return
	}
	idx.addLocked(id)
}

func (idx *idIndex) addBatch(ids [][32]byte) {
	if len(ids) == 0 {
		return
	}
	if len(ids) == 1 {
		idx.mu.Lock()
		if idx.initialized {
			idx.addLocked(ids[0])
		}
		idx.mu.Unlock()
		return
	}

	// Fast exit before allocating/sorting if the index has not been loaded yet.
	idx.mu.RLock()
	ready := idx.initialized
	idx.mu.RUnlock()
	if !ready {
		return
	}

	// Pre-sort and deduplicate outside idx.mu.Lock() without mutating caller's slice.
	strictlySorted := true
	for i := 1; i < len(ids); i++ {
		if bytes.Compare(ids[i-1][:], ids[i][:]) >= 0 {
			strictlySorted = false
			break
		}
	}
	var dedup [][32]byte
	var sortStack [defaultAppendGCMaxBatch][32]byte
	if strictlySorted {
		dedup = ids
	} else {
		var tmp [][32]byte
		if len(ids) <= defaultAppendGCMaxBatch {
			tmp = sortStack[:len(ids)]
		} else {
			tmp = make([][32]byte, len(ids))
		}
		copy(tmp, ids)
		slices.SortFunc(tmp, func(a, b [32]byte) int {
			return bytes.Compare(a[:], b[:])
		})
		dedup = tmp[:0]
		for _, id := range tmp {
			if len(dedup) == 0 || dedup[len(dedup)-1] != id {
				dedup = append(dedup, id)
			}
		}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized {
		return
	}

	oldLen := len(idx.ids)
	// Fast path: all new IDs are strictly after the current tail.
	if oldLen == 0 || bytes.Compare(dedup[0][:], idx.ids[oldLen-1][:]) > 0 {
		idx.appendUniqueTailLocked(dedup)
		for _, id := range dedup {
			xorFingerprint16(&idx.fullFP, id)
		}
		idx.prefixValid = false
		return
	}

	var toAddStack [defaultAppendGCMaxBatch][32]byte
	var toAdd [][32]byte
	if len(dedup) <= defaultAppendGCMaxBatch {
		toAdd = toAddStack[:0]
	} else {
		toAdd = make([][32]byte, 0, len(dedup))
	}
	lo := 0
	for k, id := range dedup {
		if lo >= oldLen {
			toAdd = append(toAdd, dedup[k:]...)
			break
		}
		p := lo + searchIDIndex(idx.ids[lo:oldLen], id)
		if p < oldLen && idx.ids[p] == id {
			lo = p + 1
			continue
		}
		lo = p
		toAdd = append(toAdd, id)
	}
	if len(toAdd) == 0 {
		return
	}

	if bytes.Compare(toAdd[0][:], idx.ids[oldLen-1][:]) > 0 {
		idx.appendUniqueTailLocked(toAdd)
	} else if newLen := oldLen + len(toAdd); cap(idx.ids) >= newLen {
		// In-place backward merge reuses existing capacity without allocating.
		idx.ids = idx.ids[:newLen]
		a := oldLen - 1
		b := len(toAdd) - 1
		w := newLen - 1
		for b >= 0 {
			if a >= 0 && bytes.Compare(idx.ids[a][:], toAdd[b][:]) > 0 {
				idx.ids[w] = idx.ids[a]
				a--
			} else {
				idx.ids[w] = toAdd[b]
				b--
			}
			w--
		}
	} else {
		newCap := cap(idx.ids) * 2
		if newCap < newLen {
			newCap = newLen
		}
		merged := make([][32]byte, 0, newCap)
		a, b := 0, 0
		for a < oldLen && b < len(toAdd) {
			if bytes.Compare(idx.ids[a][:], toAdd[b][:]) < 0 {
				merged = append(merged, idx.ids[a])
				a++
			} else {
				merged = append(merged, toAdd[b])
				b++
			}
		}
		merged = append(merged, idx.ids[a:]...)
		merged = append(merged, toAdd[b:]...)
		idx.ids = merged
	}
	for _, id := range toAdd {
		xorFingerprint16(&idx.fullFP, id)
	}
	idx.prefixValid = false
}

func (idx *idIndex) appendUniqueTailLocked(tail [][32]byte) {
	newLen := len(idx.ids) + len(tail)
	if cap(idx.ids) < newLen {
		newCap := cap(idx.ids) * 2
		if newCap < newLen {
			newCap = newLen
		}
		grown := make([][32]byte, newLen, newCap)
		copy(grown, idx.ids)
		copy(grown[len(idx.ids):], tail)
		idx.ids = grown
		return
	}
	idx.ids = append(idx.ids, tail...)
}

func (idx *idIndex) removeBatch(ids [][32]byte) {
	if len(ids) == 0 {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized || len(idx.ids) == 0 {
		return
	}
	if len(ids) <= 32 && len(ids)*32 < len(idx.ids) {
		var posBuf [32]int
		pos := posBuf[:0]
		for _, id := range ids {
			if i := searchIDIndex(idx.ids, id); i < len(idx.ids) && idx.ids[i] == id {
				pos = append(pos, i)
			}
		}
		if len(pos) == 0 {
			return
		}
		slices.Sort(pos)
		// Deduplicate positions in case ids contained duplicates.
		uniquePos := pos[:0]
		for _, p := range pos {
			if len(uniquePos) == 0 || uniquePos[len(uniquePos)-1] != p {
				uniquePos = append(uniquePos, p)
			}
		}
		for _, p := range uniquePos {
			xorFingerprint16(&idx.fullFP, idx.ids[p])
		}
		write := uniquePos[0]
		for i, p := range uniquePos {
			srcStart := p + 1
			srcEnd := len(idx.ids)
			if i+1 < len(uniquePos) {
				srcEnd = uniquePos[i+1]
			}
			if srcEnd > srcStart {
				write += copy(idx.ids[write:], idx.ids[srcStart:srcEnd])
			}
		}
		if cap(idx.ids) > 1024 && write*4 < cap(idx.ids) {
			shrunk := make([][32]byte, write)
			copy(shrunk, idx.ids[:write])
			idx.ids = shrunk
			idx.prefixLo = nil
			idx.prefixHi = nil
		} else {
			clear(idx.ids[write:])
			idx.ids = idx.ids[:write]
		}
		idx.prefixValid = false
		return
	}
	rmSet := make(map[[32]byte]struct{}, len(ids))
	for _, id := range ids {
		rmSet[id] = struct{}{}
	}
	kept := idx.ids[:0]
	removed := 0
	for _, id := range idx.ids {
		if _, drop := rmSet[id]; drop {
			xorFingerprint16(&idx.fullFP, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	if removed == 0 {
		return
	}
	if cap(idx.ids) > 1024 && len(kept)*4 < cap(idx.ids) {
		shrunk := make([][32]byte, len(kept))
		copy(shrunk, kept)
		idx.ids = shrunk
		idx.prefixLo = nil
		idx.prefixHi = nil
	} else {
		clear(idx.ids[len(kept):])
		idx.ids = kept
	}
	idx.prefixValid = false
}

func (idx *idIndex) rangeBoundsLocked(lower, upper []byte) (int, int) {
	lo := 0
	if len(lower) == 32 {
		lo = searchIDIndexBytes(idx.ids, lower)
	}
	hi := len(idx.ids)
	if len(upper) == 32 {
		hi = searchIDIndexBytes(idx.ids, upper)
	}
	if hi < lo {
		hi = lo
	}
	return lo, hi
}

func (idx *idIndex) rangeFingerprint(lower, upper []byte) (uint64, [16]byte, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return 0, [16]byte{}, false
	}
	if len(lower) == 0 && len(upper) == 0 {
		return uint64(len(idx.ids)), idx.fullFP, true
	}
	idx.ensurePrefixRLocked()
	lo, hi := idx.rangeBoundsLocked(lower, upper)
	return uint64(hi - lo), idx.fingerprintSpanLocked(lo, hi), true
}

// splitOrListRange resolves a Negentropy range in O(log N + factor) without
// copying the range's IDs when count exceeds threshold.
func (idx *idIndex) splitOrListRange(lower, upper []byte, threshold, factor int) (uint64, [][32]byte, []RangeFingerprint, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return 0, nil, nil, false
	}
	idx.ensurePrefixRLocked()
	lo, hi := idx.rangeBoundsLocked(lower, upper)
	n := hi - lo
	if n == 0 {
		return 0, nil, nil, true
	}
	if n <= threshold {
		out := make([][32]byte, n)
		copy(out, idx.ids[lo:hi])
		return uint64(n), out, nil, true
	}
	if factor < 2 {
		factor = 2
	}
	if n < factor {
		factor = n
	}
	ranges := make([]RangeFingerprint, 0, factor)
	splitBounds := make([][32]byte, factor-1)
	splitIdx := 0
	curLower := cloneBound(lower)
	startIdx := 0
	for b := 0; b < factor; b++ {
		var endIdx int
		var nextUpper []byte
		if b == factor-1 {
			endIdx = n
			nextUpper = cloneBound(upper)
		} else {
			endIdx = (n * (b + 1)) / factor
			if endIdx <= startIdx {
				endIdx = startIdx + 1
			}
			if endIdx >= n {
				endIdx = n
				nextUpper = cloneBound(upper)
			} else {
				splitBounds[splitIdx] = idx.ids[lo+endIdx]
				nextUpper = splitBounds[splitIdx][:]
				splitIdx++
			}
		}
		ranges = append(ranges, RangeFingerprint{
			LowerKey:      curLower,
			UpperKey:      nextUpper,
			Count:         uint64(endIdx - startIdx),
			Fingerprint16: idx.fingerprintSpanLocked(lo+startIdx, lo+endIdx),
		})
		if endIdx >= n {
			break
		}
		curLower = nextUpper
		startIdx = endIdx
	}
	return uint64(n), nil, ranges, true
}

func (idx *idIndex) contains(id [32]byte) (bool, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return false, false
	}
	i := searchIDIndex(idx.ids, id)
	return i < len(idx.ids) && idx.ids[i] == id, true
}

// containsBatchInto checks membership of each id in ids under a single read lock,
// writing results into exists (which must have len(exists) >= len(ids)).
// Returns false when the index is not yet initialized.
func (idx *idIndex) containsBatchInto(ids [][32]byte, exists []bool) bool {
	if len(ids) == 0 {
		return true
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return false
	}
	for i, id := range ids {
		p := searchIDIndex(idx.ids, id)
		exists[i] = p < len(idx.ids) && idx.ids[p] == id
	}
	return true
}

// matchExisting returns the subset of ids present in idx under a single read lock.
func (idx *idIndex) matchExisting(ids [][32]byte) [][32]byte {
	if len(ids) == 0 {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized || len(idx.ids) == 0 {
		return nil
	}
	var matched [][32]byte
	for _, id := range ids {
		if i := searchIDIndex(idx.ids, id); i < len(idx.ids) && idx.ids[i] == id {
			matched = append(matched, id)
		}
	}
	return matched
}

// filterOutExisting splits sortedAscIDs into (nonOverlapping, overlapping)
// against idx under a single read lock using an O(N+M) two-pointer sweep.
func (idx *idIndex) filterOutExisting(sortedAscIDs [][32]byte) ([][32]byte, [][32]byte) {
	if len(sortedAscIDs) == 0 {
		return sortedAscIDs, nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized || len(idx.ids) == 0 {
		return sortedAscIDs, nil
	}
	var overlap [][32]byte
	write := 0
	j := 0
	n := len(idx.ids)
	for i := range sortedAscIDs {
		id := sortedAscIDs[i]
		for j < n && bytes.Compare(idx.ids[j][:], id[:]) < 0 {
			j++
		}
		if j < n && idx.ids[j] == id {
			overlap = append(overlap, id)
			continue
		}
		sortedAscIDs[write] = id
		write++
	}
	return sortedAscIDs[:write], overlap
}

func (idx *idIndex) filterNew(events []Event) ([]Event, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return nil, false
	}
	if len(events) == 0 {
		return nil, true
	}
	if len(events) == 1 {
		ev := events[0]
		if i := searchIDIndex(idx.ids, ev.ID); i < len(idx.ids) && idx.ids[i] == ev.ID {
			return nil, true
		}
		return []Event{ev}, true
	}
	out := make([]Event, 0, len(events))
	seen := make(map[[32]byte]struct{}, len(events))
	for _, ev := range events {
		if _, dup := seen[ev.ID]; dup {
			continue
		}
		if i := searchIDIndex(idx.ids, ev.ID); i < len(idx.ids) && idx.ids[i] == ev.ID {
			continue
		}
		seen[ev.ID] = struct{}{}
		out = append(out, ev)
	}
	return out, true
}

func (idx *idIndex) listInRange(lower, upper []byte) ([][32]byte, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return nil, false
	}
	lo, hi := idx.rangeBoundsLocked(lower, upper)
	if lo >= hi {
		return nil, true
	}
	out := make([][32]byte, hi-lo)
	copy(out, idx.ids[lo:hi])
	return out, true
}

// combinedRangeFingerprint computes the Negentropy count and XOR fingerprint
// across two disjoint sorted ID sets (live events + peer-suppressed IDs).
// When sup is nil or empty, this is identical to live.rangeFingerprint with
// zero extra overhead.
func combinedRangeFingerprint(live, sup *idIndex, lower, upper []byte) (uint64, [16]byte, bool) {
	c1, fp1, ok1 := live.rangeFingerprint(lower, upper)
	if !ok1 {
		return 0, [16]byte{}, false
	}
	if sup == nil || sup.len() == 0 {
		return c1, fp1, true
	}
	c2, fp2, ok2 := sup.rangeFingerprint(lower, upper)
	if !ok2 || c2 == 0 {
		return c1, fp1, true
	}
	return c1 + c2, xorFP16(fp1, fp2), true
}

// combinedSplitOrListRange resolves a Negentropy range across disjoint live and
// peer-suppressed ID indices in O(factor * log N) without copying IDs when
// count exceeds threshold. Lock order is always live.mu before sup.mu.
func combinedSplitOrListRange(live, sup *idIndex, lower, upper []byte, threshold, factor int) (uint64, [][32]byte, []RangeFingerprint, bool) {
	if sup == nil || sup.len() == 0 {
		return live.splitOrListRange(lower, upper, threshold, factor)
	}
	live.ensurePrefix()
	sup.ensurePrefix()

	live.mu.RLock()
	defer live.mu.RUnlock()
	if !live.initialized {
		return 0, nil, nil, false
	}
	sup.mu.RLock()
	defer sup.mu.RUnlock()

	lo1, hi1 := live.rangeBoundsLocked(lower, upper)
	n1 := hi1 - lo1
	var lo2, hi2, n2 int
	if sup.initialized {
		lo2, hi2 = sup.rangeBoundsLocked(lower, upper)
		n2 = hi2 - lo2
	}
	n := n1 + n2
	if n == 0 {
		return 0, nil, nil, true
	}
	if n <= threshold {
		merged := mergeSortedUniqueIDs(live.ids[lo1:hi1], sup.ids[lo2:hi2])
		return uint64(len(merged)), merged, nil, true
	}
	if factor < 2 {
		factor = 2
	}
	if n < factor {
		factor = n
	}

	a := live.ids[lo1:hi1]
	bSlice := sup.ids[lo2:hi2]
	ranges := make([]RangeFingerprint, 0, factor)
	splitBounds := make([][32]byte, factor-1)
	splitIdx := 0
	curLower := cloneBound(lower)
	cur1, cur2 := lo1, lo2
	startIdx := 0

	for b := 0; b < factor; b++ {
		var endIdx int
		var nextUpper []byte
		var next1, next2 int
		if b == factor-1 {
			endIdx = n
			nextUpper = cloneBound(upper)
			next1, next2 = hi1, hi2
		} else {
			endIdx = (n * (b + 1)) / factor
			if endIdx <= startIdx {
				endIdx = startIdx + 1
			}
			if endIdx >= n {
				endIdx = n
				nextUpper = cloneBound(upper)
				next1, next2 = hi1, hi2
			} else {
				splitKey := selectKthTwoSorted(a, bSlice, endIdx)
				if len(curLower) == 32 && bytes.Compare(splitKey[:], curLower) <= 0 {
					// Degenerate guard: fall back to ending the split cleanly.
					endIdx = n
					nextUpper = cloneBound(upper)
					next1, next2 = hi1, hi2
				} else {
					splitBounds[splitIdx] = splitKey
					nextUpper = splitBounds[splitIdx][:]
					splitIdx++
					next1 = lo1 + searchIDIndex(a, splitKey)
					next2 = lo2 + searchIDIndex(bSlice, splitKey)
				}
			}
		}
		cnt := uint64((next1 - cur1) + (next2 - cur2))
		fp := xorFP16(live.fingerprintSpanLocked(cur1, next1), sup.fingerprintSpanLocked(cur2, next2))
		ranges = append(ranges, RangeFingerprint{
			LowerKey:      curLower,
			UpperKey:      nextUpper,
			Count:         cnt,
			Fingerprint16: fp,
		})
		if endIdx >= n || (next1 >= hi1 && next2 >= hi2) {
			break
		}
		curLower = nextUpper
		cur1, cur2 = next1, next2
		startIdx = endIdx
	}
	return uint64(n), nil, ranges, true
}
