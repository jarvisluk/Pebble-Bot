package cachewindow

import "testing"

func TestAlignMidpointGeometric(t *testing.T) {
	t.Parallel()
	// Wide interval [120, 3960]: geometric midpoint ≈ 689s -> aligned down to 15s step = 675s (vs linear ~2040s).
	got := alignMidpoint(120, 3960, 15)
	if got != 675 {
		t.Fatalf("alignMidpoint(120, 3960, 15) = %d, want 675 (geometric)", got)
	}
	// Edge case: lo <= 0 falls back safely to linear midpoint without NaN/panic.
	if edge := alignMidpoint(0, 100, 1); edge != 50 {
		t.Fatalf("alignMidpoint(0, 100, 1) = %d, want 50", edge)
	}
	// Edge case: hi <= lo returns raw linear safely.
	if edge := alignMidpoint(300, 300, 15); edge != 300 {
		t.Fatalf("alignMidpoint(300, 300, 15) = %d, want 300", edge)
	}
}
