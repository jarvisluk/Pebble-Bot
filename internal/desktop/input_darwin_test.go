//go:build darwin && cgo

package desktop

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"
)

type recordedMouseOp struct {
	action                 int
	x, y                   float64
	button, clickCount     int
	eventNumber            int64
	deltaX, deltaY         int64
	flags                  uint64
}
type recordedScrollOp struct {
	dx, dy int32
	unit   int
	flags  uint64
}
type recordedKeyOp struct {
	keyCode uint16
	keyDown bool
	flags   uint64
}
type recordedFlagsOp struct {
	keyCode uint16
	flags   uint64
}
type recordedMediaOp struct {
	mediaKeyType int
	keyDown      bool
	flags        uint64
}

func withMockMacNativeOps(t *testing.T, trusted *bool) (*[]recordedMouseOp, *[]recordedScrollOp, *[]recordedKeyOp, *[][]uint16) {
	t.Helper()
	var mu sync.Mutex
	var mice []recordedMouseOp
	var scrolls []recordedScrollOp
	var keys []recordedKeyOp
	var uni [][]uint16
	macNativeOpsMu.Lock()
	orig := macNativeOps
	macNativeOps = macNativeInputOps{
		axTrusted: func() bool { return *trusted },
		postMouse: func(action int, x, y float64, button, clickCount int, eventNumber, deltaX, deltaY int64, flags uint64) error {
			mu.Lock()
			mice = append(mice, recordedMouseOp{action, x, y, button, clickCount, eventNumber, deltaX, deltaY, flags})
			mu.Unlock()
			return nil
		},
		postScroll: func(dx, dy int32, unit int, flags uint64) error {
			mu.Lock()
			scrolls = append(scrolls, recordedScrollOp{dx, dy, unit, flags})
			mu.Unlock()
			return nil
		},
		postKey: func(keyCode uint16, keyDown bool, flags uint64) error {
			mu.Lock()
			keys = append(keys, recordedKeyOp{keyCode, keyDown, flags})
			mu.Unlock()
			return nil
		},
		postUnicode: func(units []uint16) error {
			mu.Lock()
			cp := make([]uint16, len(units))
			copy(cp, units)
			uni = append(uni, cp)
			mu.Unlock()
			return nil
		},
	}
	macNativeOpsMu.Unlock()
	invalidateAccessibilityCache()
	resetMacInputState()
	t.Cleanup(func() {
		macNativeOpsMu.Lock()
		macNativeOps = orig
		macNativeOpsMu.Unlock()
		invalidateAccessibilityCache()
		resetMacInputState()
	})
	return &mice, &scrolls, &keys, &uni
}
func TestMacOSNativeInputAccessibilityPreflightAndCacheInvalidation(t *testing.T) {
	trusted := false
	mice, _, _, _ := withMockMacNativeOps(t, &trusted)
	x, y := 100.0, 200.0
	err := injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "click", X: &x, Y: &y})
	tbFailIf(t, !errors.Is(err, ErrAccessibilityDenied) || !IsAccessibilityDeniedError(err), "expected ErrAccessibilityDenied, got %v", err)
	tbLazyF(t, len(*mice) != 0, "expected 0 posted events when accessibility denied, got %d", func() []any { return []any{len(*mice)} })
	trusted = true
	invalidateAccessibilityCache()
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "click", X: &x, Y: &y, ClickCount: 2}), "unexpected error after accessibility granted: %v")
	tbLazyF(t, len(*mice) != 4 || (*mice)[2].clickCount != 2 || (*mice)[3].clickCount != 2, "expected 4 mouse events for clickCount=2, got %+v", func() []any { return []any{*mice} })
}
func TestMacOSNativeInputDragScrollSplitKeyAndUnicodeChunks(t *testing.T) {
	trusted := true
	mice, scrolls, keys, uni := withMockMacNativeOps(t, &trusted)
	eng := NewEngine()
	eng.host = nil
	eng.displayMetricsFn = func(context.Context) DisplayMetrics {
		return DisplayMetrics{LogicalX: 0, LogicalY: 0, LogicalWidth: 1000, LogicalHeight: 500}
	}
	nx1, ny1, nx2, ny2, nx3, ny3 := 0.1, 0.2, 0.5, 0.6, 0.8, 0.8
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "down", NX: &nx1, NY: &ny1, Button: "left"}), "down: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "move", NX: &nx2, NY: &ny2}), "drag move: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "up", NX: &nx2, NY: &ny2, Button: "left"}), "up: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "move", NX: &nx3, NY: &ny3}), "post-up move: %v")
	tbLazyF(t, len(*mice) != 4, "expected 4 mouse events, got %+v", func() []any { return []any{*mice} })
	tbFailIf(t, (*mice)[0].action != macMouseDown || (*mice)[0].x != 100 || (*mice)[0].y != 100, "unexpected down event: %+v", (*mice)[0])
	tbFailIf(t, (*mice)[1].action != macMouseDrag || (*mice)[1].button != macBtnLeft || (*mice)[1].x != 500 || (*mice)[1].y != 300, "expected LeftMouseDragged on move while held, got %+v", (*mice)[1])
	tbLazyF(t, (*mice)[2].action != macMouseUp || (*mice)[3].action != macMouseMove, "expected up then plain move, got %+v %+v", func() []any { return []any{(*mice)[2], (*mice)[3]} })
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "wheel", DX: 15, DY: -40}), "wheel dx/dy: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "scroll", DeltaX: 2, DeltaY: -3}), "scroll deltaX/deltaY: %v")
	tbLazyF(t, len(*scrolls) != 2 || (*scrolls)[0].dx != -15 || (*scrolls)[0].dy != 40 || (*scrolls)[1].dx != 48 || (*scrolls)[1].dy != -72, "unexpected scroll events: %+v", func() []any { return []any{*scrolls} })
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "keydown", Key: "Meta", Code: "MetaLeft"}), "meta down: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "keydown", Key: "c", Code: "KeyC"}), "c down: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "keyup", Key: "c", Code: "KeyC"}), "c up: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "keyup", Key: "Meta", Code: "MetaLeft"}), "meta up: %v")
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "key", Key: "Delete", Code: "Delete"}), "forward delete: %v")
	tbLazyF(t, len(*keys) != 6, "expected 6 key events, got %+v", func() []any { return []any{*keys} })
	tbFailIf(t, (*keys)[0].keyCode != 0x37 || !(*keys)[0].keyDown || (*keys)[0].flags&macFlagCommand == 0, "unexpected MetaLeft keydown: %+v", (*keys)[0])
	tbFailIf(t, (*keys)[1].keyCode != 0x08 || !(*keys)[1].keyDown || (*keys)[1].flags&macFlagCommand == 0, "expected KeyC keydown with held Command flag: %+v", (*keys)[1])
	tbFailIf(t, (*keys)[2].keyCode != 0x08 || (*keys)[2].keyDown, "expected KeyC keyup: %+v", (*keys)[2])
	tbFailIf(t, (*keys)[3].keyCode != 0x37 || (*keys)[3].keyDown || (*keys)[3].flags != 0, "expected MetaLeft keyup clearing flags: %+v", (*keys)[3])
	tbLazyF(t, (*keys)[4].keyCode != 0x75 || !(*keys)[4].keyDown || (*keys)[5].keyCode != 0x75 || (*keys)[5].keyDown, "expected ForwardDelete (0x75) down+up: %+v %+v", func() []any { return []any{(*keys)[4], (*keys)[5]} })
	payload := strings.Repeat("a", 19) + "\U0001F680\U0001F389" + strings.Repeat("b", 10)
	tbMustf(t, eng.SendInput(context.Background(), UnifiedInput{Kind: "text", Text: payload}), "text unicode: %v")
	tbLazyF(t, len(*uni) < 2, "expected multiple <=20 UTF-16 chunks, got %d", func() []any { return []any{len(*uni)} })
	var rebuilt []uint16
	for idx, ch := range *uni {
		tbFailIf(t, len(ch) == 0 || len(ch) > macUnicodeChunkMax, "chunk %d invalid length %d", idx, len(ch))
		last := ch[len(ch)-1]
		tbFailIf(t, last >= 0xD800 && last <= 0xDBFF, "chunk %d split a UTF-16 surrogate pair!", idx)
		rebuilt = append(rebuilt, ch...)
	}
	if got := string(utf16.Decode(rebuilt)); got != payload {
		t.Fatalf("decoded unicode chunks = %q, want %q", got, payload)
	}
}
func TestMacOSNativeTextSplitsNewlinesAndTabs(t *testing.T) {
	trusted := true
	_, _, keys, uni := withMockMacNativeOps(t, &trusted)
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "text", Text: "line1\r\nline2\t你好\nend"}), "text with control chars: %v")
	tbLazyF(t, len(*keys) != 6, "expected 6 key events (Return, Tab, Return down+up), got %+v", func() []any { return []any{*keys} })
	tbLazyF(t, (*keys)[0].keyCode != 0x24 || (*keys)[2].keyCode != 0x30 || (*keys)[4].keyCode != 0x24, "unexpected control keyCodes: %+v", func() []any { return []any{*keys} })
	var gotParts []string
	for _, ch := range *uni {
		gotParts = append(gotParts, string(utf16.Decode(ch)))
	}
	tbFailIf(t, strings.Join(gotParts, "|") != "line1|line2|你好|end", "unexpected unicode segments: %v", gotParts)
}
func TestResolveClipboardEnvEnsuresUTF8OnDarwin(t *testing.T) {
	env, hasUTF8 := ResolveClipboardEnv([]string{"LANG=C"}), false
	for _, kv := range env {
		if strings.HasPrefix(kv, "LC_CTYPE=") && strings.Contains(strings.ToUpper(kv), "UTF-8") {
			hasUTF8 = true
			break
		}
	}
	tbFailIf(t, !hasUTF8, "expected UTF-8 LC_CTYPE in darwin clipboard env, got %v", env)
}

func TestMacOSNativeInputDragDetailsAndSyntheticDragBeforeUp(t *testing.T) {
	trusted := true
	mice, scrolls, _, _ := withMockMacNativeOps(t, &trusted)

	x1, y1 := 100.0, 120.0
	x2, y2 := 160.0, 190.0
	x3, y3 := 210.0, 230.0
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "mouse_down", X: &x1, Y: &y1, Button: "left", ClickCount: 1}), "mouse_down: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "move", X: &x2, Y: &y2}), "drag move 1: %v")
	// Scrolling while dragging must NOT break drag state.
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "scroll", DX: 0, DY: -12}), "scroll while dragging: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "move", X: &x3, Y: &y3}), "drag move 2: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "mouse_up", X: &x3, Y: &y3, Button: "left"}), "mouse_up: %v")

	if len(*scrolls) != 1 {
		t.Fatalf("expected 1 scroll event, got %+v", *scrolls)
	}
	if len(*mice) != 4 {
		t.Fatalf("expected 4 mouse events (down, drag, drag, up), got %+v", *mice)
	}
	evNum := (*mice)[0].eventNumber
	if evNum == 0 {
		t.Fatalf("expected non-zero eventNumber on mouse down, got %+v", (*mice)[0])
	}
	for i, op := range *mice {
		if op.eventNumber != evNum {
			t.Fatalf("event[%d] eventNumber=%d, want %d (all=%+v)", i, op.eventNumber, evNum, *mice)
		}
	}
	if (*mice)[1].action != macMouseDrag || (*mice)[1].deltaX != 60 || (*mice)[1].deltaY != 70 {
		t.Fatalf("unexpected drag 1 op: %+v", (*mice)[1])
	}
	if (*mice)[2].action != macMouseDrag || (*mice)[2].deltaX != 50 || (*mice)[2].deltaY != 40 {
		t.Fatalf("unexpected drag 2 op after scroll: %+v", (*mice)[2])
	}
	if (*mice)[3].action != macMouseUp || (*mice)[3].clickCount != 1 {
		t.Fatalf("unexpected up op: %+v", (*mice)[3])
	}

	// If up lands at a different coordinate than down with no intermediate move, a synthetic drag is injected before up.
	*mice = nil
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "down", X: &x1, Y: &y1, Button: "left"}), "down 2: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "up", X: &x3, Y: &y3, Button: "left"}), "up 2: %v")
	if len(*mice) != 3 || (*mice)[0].action != macMouseDown || (*mice)[1].action != macMouseDrag || (*mice)[2].action != macMouseUp {
		t.Fatalf("expected down + synthetic drag + up, got %+v", *mice)
	}
	if (*mice)[1].x != x3 || (*mice)[1].y != y3 {
		t.Fatalf("expected synthetic drag at (%v,%v), got %+v", x3, y3, (*mice)[1])
	}

	// Atomic drag emits down -> intermediate drags -> up.
	*mice = nil
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "drag", FromX: &x1, FromY: &y1, ToX: &x3, ToY: &y3, Button: "left"}), "atomic drag: %v")
	if len(*mice) < 3 || (*mice)[0].action != macMouseDown || (*mice)[len(*mice)-1].action != macMouseUp {
		t.Fatalf("expected down + drag(s) + up for atomic drag, got %+v", *mice)
	}
	for i := 1; i < len(*mice)-1; i++ {
		if (*mice)[i].action != macMouseDrag {
			t.Fatalf("expected intermediate drag at index %d, got %+v", i, (*mice)[i])
		}
	}
}

func TestMacOSNativeInputButtonsTripleClickAndLineScroll(t *testing.T) {
	trusted := true
	mice, scrolls, _, _ := withMockMacNativeOps(t, &trusted)
	x, y := 200.0, 200.0

	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "triple_click", X: &x, Y: &y}), "triple_click: %v")
	if len(*mice) != 6 || (*mice)[4].clickCount != 3 || (*mice)[5].clickCount != 3 {
		t.Fatalf("expected 6 events with final clickCount=3 for triple_click, got %+v", *mice)
	}

	*mice = nil
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "middle_click", X: &x, Y: &y}), "middle_click: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "click", X: &x, Y: &y, Button: "back"}), "back click: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "click", X: &x, Y: &y, Button: "forward"}), "forward click: %v")
	if len(*mice) != 6 {
		t.Fatalf("expected 6 mouse ops, got %+v", *mice)
	}
	if (*mice)[0].button != macBtnMiddle || (*mice)[2].button != macBtnBack || (*mice)[4].button != macBtnForward {
		t.Fatalf("unexpected button mapping: %+v", *mice)
	}

	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "scroll", DeltaX: 1, DeltaY: -3, ScrollUnit: "line"}), "line scroll: %v")
	if len(*scrolls) != 1 || (*scrolls)[0].unit != macScrollUnitLine || (*scrolls)[0].dx != 1 || (*scrolls)[0].dy != -3 {
		t.Fatalf("unexpected line scroll op: %+v", *scrolls)
	}
}

func TestMacOSNativeInputBlurReleasesHeldAndMediaFlags(t *testing.T) {
	trusted := true
	mice, _, keys, _ := withMockMacNativeOps(t, &trusted)
	var mu sync.Mutex
	var flagsOps []recordedFlagsOp
	var mediaOps []recordedMediaOp
	macNativeOpsMu.Lock()
	macNativeOps.postFlagsChanged = func(keyCode uint16, flags uint64) error {
		mu.Lock()
		flagsOps = append(flagsOps, recordedFlagsOp{keyCode, flags})
		mu.Unlock()
		return nil
	}
	macNativeOps.postMediaKey = func(mediaKeyType int, keyDown bool, flags uint64) error {
		mu.Lock()
		mediaOps = append(mediaOps, recordedMediaOp{mediaKeyType, keyDown, flags})
		mu.Unlock()
		return nil
	}
	macNativeOpsMu.Unlock()

	x, y := 150.0, 150.0
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "down", X: &x, Y: &y, Button: "left"}), "down: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "key_down", Key: "Meta", Code: "MetaLeft"}), "meta down: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "key_down", Key: "a", Code: "KeyA"}), "key a down: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "key", Key: "F15", Code: "F15"}), "F15 key: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "key", Key: "AudioVolumeUp", Code: "AudioVolumeUp"}), "media key: %v")
	tbMustf(t, injectMacOSNativeInput(context.Background(), UnifiedInput{Kind: "blur"}), "blur: %v")

	if len(mediaOps) != 2 || !mediaOps[0].keyDown || mediaOps[1].keyDown {
		t.Fatalf("expected media key down+up, got %+v", mediaOps)
	}
	// Blur must release held left mouse button, held KeyA, and held MetaLeft via flagsChanged.
	if len(*mice) != 2 || (*mice)[1].action != macMouseUp || (*mice)[1].button != macBtnLeft {
		t.Fatalf("expected blur to release held mouse button, got %+v", *mice)
	}
	// keys: KeyA down, F15 down, F15 up, KeyA up (from blur)
	if len(*keys) != 4 || (*keys)[3].keyCode != 0x00 || (*keys)[3].keyDown {
		t.Fatalf("expected blur to release held KeyA, got %+v", *keys)
	}
	// flagsOps: MetaLeft down (with macFlagCommand), MetaLeft up (flags=0 from blur)
	if len(flagsOps) != 2 || flagsOps[0].flags&macFlagCommand == 0 || flagsOps[1].flags != 0 {
		t.Fatalf("expected flagsChanged down + blur release, got %+v", flagsOps)
	}
}
