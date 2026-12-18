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
	initialized bool
}

func (idx *idIndex) load(sorted [][32]byte) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	copied := make([][32]byte, len(sorted))
	copy(copied, sorted)
	idx.ids = copied
	idx.fullFP = computeFingerprint16(copied)
	idx.initialized = true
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

func (idx *idIndex) add(id [32]byte) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized {
		return
	}
	i := searchIDIndex(idx.ids, id)
	if i < len(idx.ids) && idx.ids[i] == id {
		return
	}
	idx.ids = append(idx.ids, [32]byte{})
	copy(idx.ids[i+1:], idx.ids[i:])
	idx.ids[i] = id
	xorFingerprint16(&idx.fullFP, id)
}
func (idx *idIndex) addBatch(ids [][32]byte) {
	if len(ids) == 0 {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized {
		return
	}
	if len(ids) == 1 {
		id := ids[0]
		i := searchIDIndex(idx.ids, id)
		if i < len(idx.ids) && idx.ids[i] == id {
			return
		}
		idx.ids = append(idx.ids, [32]byte{})
		copy(idx.ids[i+1:], idx.ids[i:])
		idx.ids[i] = id
		for j := 0; j < 16; j++ {
			idx.fullFP[j] ^= id[j]
		}
		return
	}
	toAdd := make([][32]byte, 0, len(ids))
	for _, id := range ids {
		if i := searchIDIndex(idx.ids, id); i < len(idx.ids) && idx.ids[i] == id {
			continue
		}
		toAdd = append(toAdd, id)
	}
	if len(toAdd) == 0 {
		return
	}
	slices.SortFunc(toAdd, func(a, b [32]byte) int {
		return bytes.Compare(a[:], b[:])
	})
	dedup := toAdd[:0]
	for _, id := range toAdd {
		if len(dedup) == 0 || dedup[len(dedup)-1] != id {
			dedup = append(dedup, id)
		}
	}
	merged := make([][32]byte, 0, len(idx.ids)+len(dedup))
	a, b := 0, 0
	for a < len(idx.ids) && b < len(dedup) {
		if bytes.Compare(idx.ids[a][:], dedup[b][:]) < 0 {
			merged = append(merged, idx.ids[a])
			a++
		} else {
			merged = append(merged, dedup[b])
			b++
		}
	}
	merged = append(merged, idx.ids[a:]...)
	merged = append(merged, dedup[b:]...)
	idx.ids = merged
	for _, id := range dedup {
		for j := 0; j < 16; j++ {
			idx.fullFP[j] ^= id[j]
		}
	}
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
func (idx *idIndex) fullFingerprint() (uint64, [16]byte, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if !idx.initialized {
		return 0, [16]byte{}, false
	}
	return uint64(len(idx.ids)), idx.fullFP, true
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
	lo, hi := idx.rangeBoundsLocked(lower, upper)
	slice := idx.ids[lo:hi]
	return uint64(len(slice)), computeFingerprint16(slice), true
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
