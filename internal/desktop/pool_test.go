package desktop

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestEnginePoolPeekSlotAndNilSafety(t *testing.T) {
	t.Parallel()
	var nilPool *EnginePool
	tbFailNowIf(t, nilPool.Default() != nil || nilPool.VirtualSupported() || nilPool.PeekSlot("a") != nil || nilPool.SlotEnv("a") != nil || nilPool.ListSlots() != nil, "expected nil EnginePool accessors to return zero values")
	tbFailNowIf(t, tbDrop1(nilPool.ForSlot("a")) == nil, "expected error from nilPool.ForSlot")
	nilPool.SetHasTakeover(nil)
	nilPool.RemoveSlot("a")
	nilPool.Close()
	var factoryCalls atomic.Int32
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		factoryCalls.Add(1)
		return &mockVirtualBackend{probe: ProbeInfo{VirtualSupported: true, VirtualReady: true}}
	})
	defer pool.Close()
	tbGotEq(t, factoryCalls.Load(), 1, "initial factory calls = %d, want 1")
	tbFailNowIf(t, pool.PeekSlot("") != pool.Default(), "PeekSlot(\"\") should return Default()")
	for _, slot := range []string{"nonexistent", "bot-1", "bad/slot"} {
		if got := pool.PeekSlot(slot); got != nil {
			t.Fatalf("PeekSlot(%q) = %v, want nil", slot, got)
		}
	}
	tbGotEq(t, factoryCalls.Load(), 1, "PeekSlot triggered backend factory (%d calls)")
	if slots := pool.ListSlots(); len(slots) != 0 {
		t.Fatalf("expected 0 slots after PeekSlot, got %+v", slots)
	}
	eng := tbVal(pool.ForSlot("worker_1"))(t, "ForSlot(worker_1): %v")
	tbFailNowIf(t, pool.PeekSlot("worker_1") != eng, "PeekSlot should return the existing slot engine")
}
func TestEnginePoolSlotValidationCapAndClose(t *testing.T) {
	t.Parallel()
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		return &mockVirtualBackend{probe: ProbeInfo{VirtualSupported: true, VirtualReady: true}}
	})
	pool.maxSlots = 3
	defer pool.Close()
	invalidNames := []string{"../escape", "bad slot", "a/b", "a:b", "slot$1", strings.Repeat("a", 65)}
	for _, bad := range invalidNames {
		if _, err := pool.ForSlot(bad); err == nil {
			t.Errorf("ForSlot(%q) succeeded, expected validation error", bad)
		}
	}
	e1, err := pool.ForSlot("slot-1")
	tbFailIf(t, err != nil, "ForSlot(slot-1): %v", err)
	tbMustf(t, tbDrop1(pool.ForSlot("slot-2")), "ForSlot(slot-2): %v")
	tbMustf(t, tbDrop1(pool.ForSlot("slot-3")), "ForSlot(slot-3): %v")
	again, err := pool.ForSlot("slot-1")
	tbFailIf(t, err != nil || again != e1, "expected existing slot-1 at cap, got (%v, %v)", again, err)
	if _, err := pool.ForSlot("slot-4"); !errors.Is(err, ErrMaxVirtualSlots) {
		t.Fatalf("ForSlot(slot-4) err = %v, want ErrMaxVirtualSlots", err)
	}
	pool.RemoveSlot("slot-2")
	tbFailNowIf(t, pool.PeekSlot("slot-2") != nil, "expected slot-2 removed")
	tbMustf(t, tbDrop1(pool.ForSlot("slot-4")), "ForSlot(slot-4) after RemoveSlot: %v")
	pool.Close()
	tbFailNowIf(t, tbDrop1(pool.ForSlot("slot-5")) == nil, "expected error from ForSlot after Close")
}
func TestEnginePoolConcurrentCapEnforcement(t *testing.T) {
	t.Parallel()
	pool := NewEnginePoolWithFactory(VirtualConfig{}, func() virtualBackend {
		return &mockVirtualBackend{probe: ProbeInfo{VirtualSupported: true, VirtualReady: true}}
	})
	pool.maxSlots = 4
	defer pool.Close()
	pool.SetHasTakeover(func(target string) bool { return false })
	var wg sync.WaitGroup
	var okCount atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			slot := fmt.Sprintf("s-%d", idx)
			if _, err := pool.ForSlot(slot); err == nil {
				okCount.Add(1)
			}
			_ = pool.PeekSlot(slot)
			_ = pool.ListSlots()
		}(i)
	}
	wg.Wait()
	tbGotEq(t, len(pool.ListSlots()), 4, "expected exactly 4 active slots at cap, got %d")
	tbGotEq(t, okCount.Load(), 4, "expected exactly 4 successful unique slot creations, got %d")
}
