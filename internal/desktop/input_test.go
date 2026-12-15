package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func TestEngineSendInputEnforcesStreamInputDisabledGlobally(t *testing.T) {
	t.Parallel()
	eng := NewEngine()
	eng.host = nil
	tbFailNowIf(t, !eng.StreamInputEnabled(), "expected StreamInputEnabled() == true by default")
	tbMustf(t, eng.SetStreamInput(context.Background(), false), "SetStreamInput(false): %v")
	tbFailNowIf(t, eng.StreamInputEnabled(), "expected StreamInputEnabled() == false")
	err := eng.SendInput(context.Background(), UnifiedInput{Kind: "click"})
	tbFailIf(t, !errors.Is(err, ErrInputDisabled) || !IsInputDisabledError(err), "SendInput while disabled = %v, want ErrInputDisabled", err)
}
func TestResolveInputCoordinatesNXNYAndClamping(t *testing.T) {
	t.Parallel()
	metrics := DisplayMetrics{LogicalX: -1440, LogicalY: 100, LogicalWidth: 1440, LogicalHeight: 900, PixelWidth: 2880, PixelHeight: 1800}
	metricsFn, nx, ny := func(context.Context) DisplayMetrics { return metrics }, 0.5, 0.25
	ev := resolveInputCoordinates(context.Background(), UnifiedInput{Kind: "click", NX: &nx, NY: &ny}, metricsFn)
	tbFailNowIf(t, ev.X == nil || ev.Y == nil, "expected resolved X/Y pointers")
	tbLazyF(t, math.Abs(*ev.X-(-720)) > 0.01 || math.Abs(*ev.Y-325) > 0.01, "resolved (x,y) = (%.2f, %.2f), want (-720.00, 325.00)", func() []any { return []any{*ev.X, *ev.Y} })
	nx2, ny2 := 1.5, -0.2
	if ev2 := resolveInputCoordinates(context.Background(), UnifiedInput{Kind: "move", NX: &nx2, NY: &ny2}, metricsFn); math.Abs(*ev2.X-0) > 0.01 || math.Abs(*ev2.Y-100) > 0.01 {
		t.Fatalf("clamped NX/NY (x,y) = (%.2f, %.2f), want (0.00, 100.00)", *ev2.X, *ev2.Y)
	}
	rawX, rawY := 5000.0, -50.0
	if ev3 := resolveInputCoordinates(context.Background(), UnifiedInput{Kind: "move", X: &rawX, Y: &rawY}, metricsFn); math.Abs(*ev3.X-0) > 0.01 || math.Abs(*ev3.Y-100) > 0.01 {
		t.Fatalf("clamped X/Y = (%.2f, %.2f), want (0.00, 100.00)", *ev3.X, *ev3.Y)
	}
	tbFailNowIf(t, rawX != 5000.0 || rawY != -50.0, "resolveInputCoordinates mutated caller X/Y pointers")
}
func TestUnifiedInputJSONAndDeltaX(t *testing.T) {
	t.Parallel()
	nx, ny := 0.512, 0.341
	in := UnifiedInput{Kind: "wheel", NX: &nx, NY: &ny, ClickCount: 2, DeltaX: 3.5, DeltaY: -2.0, Code: "KeyA"}
	raw := tbVal(json.Marshal(in))(t, "Marshal: %v")
	var out UnifiedInput
	tbMustf(t, json.Unmarshal(raw, &out), "Unmarshal: %v")
	tbFailIf(t, out.NX == nil || out.NY == nil || *out.NX != nx || *out.NY != ny || out.ClickCount != 2 || out.DeltaX != 3.5 || out.DeltaY != -2.0 || out.Code != "KeyA", "round-trip mismatch: %+v", out)
	evs, ok := toBotHostEvents(UnifiedInput{Kind: "wheel", DeltaX: 2, DeltaY: -3})
	tbFailIf(t, !ok || len(evs) != 1 || evs[0]["dx"] != -48.0 || evs[0]["dy"] != 72.0, "toBotHostEvents wheel with DeltaX = (%v, %+v)", ok, evs)
}
func TestMacOSKeyCodeFullTable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		key, code string
		wantKC    int
		wantShf   bool
	}{{"a", "KeyA", 0x00, false}, {"z", "KeyZ", 0x06, false}, {"0", "Digit0", 0x1D, false}, {"1", "Digit1", 0x12, false}, {"9", "Digit9", 0x19, false}, {"F1", "F1", 0x7A, false}, {"F5", "F5", 0x60, false}, {"F12", "F12", 0x6F, false}, {"Delete", "Delete", 0x75, false}, {"ForwardDelete", "", 0x75, false}, {"Backspace", "Backspace", 0x33, false}, {"-", "Minus", 0x1B, false}, {"=", "Equal", 0x18, false}, {"[", "BracketLeft", 0x21, false}, {"]", "BracketRight", 0x1E, false}, {";", "Semicolon", 0x29, false}, {"'", "Quote", 0x27, false}, {"\\", "Backslash", 0x2A, false}, {",", "Comma", 0x2B, false}, {".", "Period", 0x2F, false}, {"/", "Slash", 0x2C, false}, {"`", "Backquote", 0x32, false}, {"!", "", 0x12, true}, {"@", "", 0x13, true}, {"{", "", 0x21, true}, {"Meta", "MetaLeft", 0x37, false}, {"Meta", "MetaRight", 0x36, false}, {"Shift", "ShiftLeft", 0x38, false}, {"Shift", "ShiftRight", 0x3C, false}, {"Alt", "AltLeft", 0x3A, false}, {"Alt", "AltRight", 0x3D, false}, {"Control", "ControlLeft", 0x3B, false}, {"Control", "ControlRight", 0x3E, false}, {"CapsLock", "CapsLock", 0x39, false}}
	for _, tc := range cases {
		kc, shf, ok := macOSKeyCodeDetailed(tc.key, tc.code)
		tbLazyErrF(t, !ok || kc != tc.wantKC || shf != tc.wantShf, "macOSKeyCodeDetailed(%q, %q) = (0x%X, %v, %v), want (0x%X, %v, true)", func() []any { return []any{tc.key, tc.code, kc, shf, ok, tc.wantKC, tc.wantShf} })
	}
}
