package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"sync"
	"time"
)

type x11Session struct {
	mu               sync.Mutex
	conn             net.Conn
	seq              uint16
	rootWindow       uint32
	width, height    int
	xtestOpcode      uint8
	keymap           map[uint32]x11KeyBinding
	moveCount        uint32
	explicitHeldMods map[uint8]bool
	tempModsForKey   map[uint8][]uint8
	heldButtons      map[uint8]bool
	heldKeys         map[uint8]bool
	closed           bool
}

func newX11Session(ctx context.Context, conn net.Conn, authProto string, authData []byte, screenNum int) (*x11Session, error) {
	if conn == nil {
		return nil, errors.New("nil X11 connection")
	}
	s := &x11Session{conn: conn, explicitHeldMods: make(map[uint8]bool), tempModsForKey: make(map[uint8][]uint8), heldButtons: make(map[uint8]bool), heldKeys: make(map[uint8]bool)}
	if err := s.handshakeLocked(ctx, authProto, authData, screenNum); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}
func (s *x11Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.closed = true; s.conn != nil {
		return s.conn.Close()
	}
	return nil
}
func (s *x11Session) setDeadlineLocked(ctx context.Context, fallback time.Duration) {
	if s.conn == nil {
		return
	}
	dl := time.Now().Add(fallback)
	if ctx != nil {
		if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(dl) {
			dl = ctxDL
		}
	}
	_ = s.conn.SetDeadline(dl)
}
func (s *x11Session) writeAllLocked(b []byte) error {
	for len(b) > 0 {
		n, err := s.conn.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}
func (s *x11Session) sendReqLocked(req []byte) (uint16, error) {
	s.seq++
	if err := s.writeAllLocked(req); err != nil {
		return 0, err
	}
	return s.seq, nil
}
func (s *x11Session) readReplyLocked(wantSeq uint16) ([32]byte, []byte, error) {
	var hdr [32]byte
	for {
		if _, err := io.ReadFull(s.conn, hdr[:]); err != nil {
			return hdr, nil, err
		}
		pktType := hdr[0]
		switch pktType {
		case 0:
			errCode, errSeq, minor, major := hdr[1], binary.LittleEndian.Uint16(hdr[2:4]), binary.LittleEndian.Uint16(hdr[8:10]), hdr[10]
			return hdr, nil, fmt.Errorf("X11 error code=%d major=%d minor=%d seq=%d", errCode, major, minor, errSeq)
		case 1:
			extraWords := binary.LittleEndian.Uint32(hdr[4:8])
			if extraWords > 1<<20 {
				return hdr, nil, fmt.Errorf("X11 reply too large (%d words)", extraWords)
			}
			var extra []byte
			if extraWords > 0 {
				extra = make([]byte, extraWords*4)
				if _, err := io.ReadFull(s.conn, extra); err != nil {
					return hdr, nil, err
				}
			}
			if gotSeq := binary.LittleEndian.Uint16(hdr[2:4]); gotSeq == wantSeq {
				return hdr, extra, nil
			}
		case 35:
			extraWords := binary.LittleEndian.Uint32(hdr[4:8])
			if extraWords > 1<<20 {
				return hdr, nil, fmt.Errorf("X11 generic event too large (%d words)", extraWords)
			}
			if extraWords > 0 {
				if _, err := io.CopyN(io.Discard, s.conn, int64(extraWords)*4); err != nil {
					return hdr, nil, err
				}
			}
		default:
			continue
		}
	}
}
func (s *x11Session) handshakeLocked(ctx context.Context, authProto string, authData []byte, screenNum int) error {
	s.setDeadlineLocked(ctx, 2*time.Second)
	setupReq := encodeX11SetupRequest(authProto, authData)
	if err := s.writeAllLocked(setupReq); err != nil {
		return fmt.Errorf("X11 setup write failed: %w", err)
	}
	var setupHdr [8]byte
	if _, err := io.ReadFull(s.conn, setupHdr[:]); err != nil {
		return fmt.Errorf("X11 setup reply read failed: %w", err)
	}
	addWords := int(binary.LittleEndian.Uint16(setupHdr[6:8]))
	if addWords > 1<<18 {
		return fmt.Errorf("X11 setup reply too large (%d words)", addWords)
	}
	body := make([]byte, addWords*4)
	if len(body) > 0 {
		if _, err := io.ReadFull(s.conn, body); err != nil {
			return fmt.Errorf("X11 setup body read failed: %w", err)
		}
	}
	info, err := parseX11SetupReply(setupHdr, body, screenNum)
	if err != nil {
		return err
	}
	s.rootWindow, s.width, s.height = info.RootWindow, info.Width, info.Height
	qSeq, err := s.sendReqLocked(encodeX11QueryExtension("XTEST"))
	if err != nil {
		return fmt.Errorf("X11 QueryExtension(XTEST) write failed: %w", err)
	}
	qHdr, _, err := s.readReplyLocked(qSeq)
	if err != nil {
		return fmt.Errorf("X11 QueryExtension(XTEST) failed: %w", err)
	}
	if qHdr[8] == 0 {
		return errors.New("X11 server does not support XTEST extension")
	}
	if s.xtestOpcode = qHdr[9]; info.MaxKeycode >= info.MinKeycode && info.MinKeycode >= 8 {
		count := info.MaxKeycode - info.MinKeycode + 1
		kSeq, err := s.sendReqLocked(encodeX11GetKeyboardMapping(info.MinKeycode, count))
		if err != nil {
			return fmt.Errorf("X11 GetKeyboardMapping write failed: %w", err)
		}
		kHdr, kBody, err := s.readReplyLocked(kSeq)
		if err != nil {
			return fmt.Errorf("X11 GetKeyboardMapping failed: %w", err)
		}
		s.keymap = buildX11KeysymTable(info.MinKeycode, kHdr[1], kBody)
	} else {
		s.keymap = make(map[uint32]x11KeyBinding)
	}
	return nil
}
func (s *x11Session) Dimensions(ctx context.Context) (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, 0, errors.New("X11 session closed")
	}
	s.setDeadlineLocked(ctx, 1500*time.Millisecond)
	seq, err := s.sendReqLocked(encodeX11GetGeometry(s.rootWindow))
	if err != nil {
		return 0, 0, err
	}
	hdr, _, err := s.readReplyLocked(seq)
	if err != nil {
		return 0, 0, err
	}
	w := int(binary.LittleEndian.Uint16(hdr[16:18]))
	if h := int(binary.LittleEndian.Uint16(hdr[18:20])); w > 0 && h > 0 {
		s.width, s.height = w, h
		return w, h, nil
	}
	if s.width > 0 && s.height > 0 {
		return s.width, s.height, nil
	}
	return 0, 0, errors.New("X11 returned empty root geometry")
}
func (s *x11Session) syncLocked() error {
	seq, err := s.sendReqLocked(encodeX11GetInputFocus())
	if err != nil {
		return err
	}
	_, _, err = s.readReplyLocked(seq)
	return err
}
func (s *x11Session) fakeInputLocked(eventType, detail uint8, root uint32, rootX, rootY int16) error {
	_, err := s.sendReqLocked(encodeXTestFakeInput(s.xtestOpcode, eventType, detail, root, rootX, rootY))
	return err
}
func clampInt16Coord(v float64) int16 {
	r := math.Round(v)
	if r < 0 {
		return 0
	}
	if r > math.MaxInt16 {
		return math.MaxInt16
	}
	return int16(r)
}
func x11ButtonDetail(btn string) (uint8, error) {
	switch normalizeMouseButton(btn) {
	case "left":
		return 1, nil
	case "middle":
		return 2, nil
	case "right":
		return 3, nil
	case "back":
		return 8, nil
	case "forward":
		return 9, nil
	default:
		return 0, fmt.Errorf("unsupported mouse button %q", btn)
	}
}
func (s *x11Session) moveIfPresentLocked(ev UnifiedInput) error {
	if ev.X == nil || ev.Y == nil {
		return nil
	}
	return s.fakeInputLocked(x11EventMotionNotify, 0, s.rootWindow, clampInt16Coord(*ev.X), clampInt16Coord(*ev.Y))
}
func (s *x11Session) lookupModKeycodeLocked(sym uint32) (uint8, bool) {
	if b, ok := s.keymap[sym]; ok && b.Keycode != 0 {
		return b.Keycode, true
	}
	return 0, false
}
func (s *x11Session) neededModifierKeycodesLocked(mods keyModifiers, needsShift bool) []uint8 {
	var out []uint8
	add := func(sym uint32) {
		if kc, ok := s.lookupModKeycodeLocked(sym); ok && !s.explicitHeldMods[kc] {
			out = append(out, kc)
		}
	}
	zzIf(mods.Ctrl, func() { add(xkControlL) })
	zzIf(mods.Alt, func() { add(xkAltL) })
	zzIf(mods.Meta, func() { add(xkSuperL) })
	if mods.Shift || needsShift {
		shiftHeld := false
		if kcL, ok := s.lookupModKeycodeLocked(xkShiftL); ok && s.explicitHeldMods[kcL] {
			shiftHeld = true
		}
		if kcR, ok := s.lookupModKeycodeLocked(xkShiftR); ok && s.explicitHeldMods[kcR] {
			shiftHeld = true
		}
		zzIf(!shiftHeld, func() { add(xkShiftL) })
	}
	return out
}
func (s *x11Session) tapKeyLocked(kc uint8, tempMods []uint8) error {
	for _, mk := range tempMods {
		if err := s.fakeInputLocked(x11EventKeyPress, mk, 0, 0, 0); err != nil {
			return err
		}
	}
	if err := s.fakeInputLocked(x11EventKeyPress, kc, 0, 0, 0); err != nil {
		return err
	}
	if err := s.fakeInputLocked(x11EventKeyRelease, kc, 0, 0, 0); err != nil {
		return err
	}
	for i := len(tempMods) - 1; i >= 0; i-- {
		if err := s.fakeInputLocked(x11EventKeyRelease, tempMods[i], 0, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

var errX11NeedsClipboard = errors.New("text requires clipboard paste on X11")

func (s *x11Session) InjectInput(ctx context.Context, ev UnifiedInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("X11 session closed")
	}
	s.setDeadlineLocked(ctx, 2*time.Second)
	kind := normalizeInputKind(ev.Kind)
	switch kind {
	case "blur", "release_all":
		for btn := range s.heldButtons {
			_ = s.fakeInputLocked(x11EventButtonRelease, btn, 0, 0, 0)
			delete(s.heldButtons, btn)
		}
		for kc := range s.heldKeys {
			_ = s.fakeInputLocked(x11EventKeyRelease, kc, 0, 0, 0)
			delete(s.heldKeys, kc)
		}
		for kc, tmods := range s.tempModsForKey {
			for i := len(tmods) - 1; i >= 0; i-- {
				_ = s.fakeInputLocked(x11EventKeyRelease, tmods[i], 0, 0, 0)
			}
			delete(s.tempModsForKey, kc)
		}
		for mk := range s.explicitHeldMods {
			_ = s.fakeInputLocked(x11EventKeyRelease, mk, 0, 0, 0)
			delete(s.explicitHeldMods, mk)
		}
		return s.syncLocked()
	case "move":
		if ev.X == nil || ev.Y == nil {
			return nil
		}
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		s.moveCount++
		if s.moveCount%32 == 0 {
			return s.syncLocked()
		}
		return nil
	case "down":
		btn, err := x11ButtonDetail(ev.Button)
		if err != nil {
			return err
		}
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonPress, btn, 0, 0, 0); err != nil {
			return err
		}
		s.heldButtons[btn] = true
		return s.syncLocked()
	case "up":
		btn, err := x11ButtonDetail(ev.Button)
		if err != nil {
			return err
		}
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonRelease, btn, 0, 0, 0); err != nil {
			return err
		}
		delete(s.heldButtons, btn)
		return s.syncLocked()
	case "click":
		btn, err := x11ButtonDetail(ev.Button)
		if err != nil {
			return err
		}
		count := ev.ClickCount
		zzIf(count <= 0, func() { count = 1 })
		count = min(count, 4)
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		for i := 0; i < count; i++ {
			if err := s.fakeInputLocked(x11EventButtonPress, btn, 0, 0, 0); err != nil {
				return err
			}
			if err := s.fakeInputLocked(x11EventButtonRelease, btn, 0, 0, 0); err != nil {
				return err
			}
		}
		return s.syncLocked()
	case "double_click":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		for i := 0; i < 2; i++ {
			if err := s.fakeInputLocked(x11EventButtonPress, 1, 0, 0, 0); err != nil {
				return err
			}
			if err := s.fakeInputLocked(x11EventButtonRelease, 1, 0, 0, 0); err != nil {
				return err
			}
		}
		return s.syncLocked()
	case "triple_click":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if err := s.fakeInputLocked(x11EventButtonPress, 1, 0, 0, 0); err != nil {
				return err
			}
			if err := s.fakeInputLocked(x11EventButtonRelease, 1, 0, 0, 0); err != nil {
				return err
			}
		}
		return s.syncLocked()
	case "right_click":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonPress, 3, 0, 0, 0); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonRelease, 3, 0, 0, 0); err != nil {
			return err
		}
		return s.syncLocked()
	case "middle_click":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonPress, 2, 0, 0, 0); err != nil {
			return err
		}
		if err := s.fakeInputLocked(x11EventButtonRelease, 2, 0, 0, 0); err != nil {
			return err
		}
		return s.syncLocked()
	case "drag":
		btn, err := x11ButtonDetail(ev.Button)
		if err != nil {
			return err
		}
		sx, sy := ev.FromX, ev.FromY
		ex, ey := ev.ToX, ev.ToY
		if ex == nil || ey == nil {
			ex, ey = ev.X, ev.Y
		}
		if sx != nil && sy != nil {
			if err := s.fakeInputLocked(x11EventMotionNotify, 0, s.rootWindow, clampInt16Coord(*sx), clampInt16Coord(*sy)); err != nil {
				return err
			}
		}
		if err := s.fakeInputLocked(x11EventButtonPress, btn, 0, 0, 0); err != nil {
			return err
		}
		if ex != nil && ey != nil {
			if sx != nil && sy != nil {
				mx, my := (*sx+*ex)/2, (*sy+*ey)/2
				if err := s.fakeInputLocked(x11EventMotionNotify, 0, s.rootWindow, clampInt16Coord(mx), clampInt16Coord(my)); err != nil {
					return err
				}
			}
			if err := s.fakeInputLocked(x11EventMotionNotify, 0, s.rootWindow, clampInt16Coord(*ex), clampInt16Coord(*ey)); err != nil {
				return err
			}
		}
		if err := s.fakeInputLocked(x11EventButtonRelease, btn, 0, 0, 0); err != nil {
			return err
		}
		return s.syncLocked()
	case "wheel", "scroll":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		dy := ev.DY
		zzIf(dy == 0 && ev.DeltaY != 0, func() { dy = -ev.DeltaY * 40 })
		dx := ev.DX
		zzIf(dx == 0 && ev.DeltaX != 0, func() { dx = -ev.DeltaX * 40 })
		clickWheel := func(btn uint8, delta float64) error {
			steps := int(math.Round(math.Abs(delta) / 40))
			steps = max(steps, 1)
			steps = min(steps, 10)
			for i := 0; i < steps; i++ {
				if err := s.fakeInputLocked(x11EventButtonPress, btn, 0, 0, 0); err != nil {
					return err
				}
				if err := s.fakeInputLocked(x11EventButtonRelease, btn, 0, 0, 0); err != nil {
					return err
				}
			}
			return nil
		}
		if dy > 0 {
			if err := clickWheel(5, dy); err != nil {
				return err
			}
		} else if dy < 0 {
			if err := clickWheel(4, dy); err != nil {
				return err
			}
		}
		if dx > 0 {
			if err := clickWheel(7, dx); err != nil {
				return err
			}
		} else if dx < 0 {
			if err := clickWheel(6, dx); err != nil {
				return err
			}
		}
		return s.syncLocked()
	case "keydown":
		sym, mods, ok := resolveX11KeyEvent(ev)
		if !ok {
			return nil
		}
		binding, ok := s.keymap[sym]
		if !ok || binding.Keycode == 0 {
			return nil
		}
		if isX11ModifierKeysym(sym) {
			s.explicitHeldMods[binding.Keycode] = true
			if err := s.fakeInputLocked(x11EventKeyPress, binding.Keycode, 0, 0, 0); err != nil {
				return err
			}
			return s.syncLocked()
		}
		tempMods := s.neededModifierKeycodesLocked(mods, binding.NeedsShift)
		for _, mk := range tempMods {
			if err := s.fakeInputLocked(x11EventKeyPress, mk, 0, 0, 0); err != nil {
				return err
			}
		}
		zzIf(len(tempMods) > 0, func() { s.tempModsForKey[binding.Keycode] = tempMods })
		s.heldKeys[binding.Keycode] = true
		if err := s.fakeInputLocked(x11EventKeyPress, binding.Keycode, 0, 0, 0); err != nil {
			return err
		}
		return s.syncLocked()
	case "keyup":
		sym, _, ok := resolveX11KeyEvent(ev)
		if !ok {
			return nil
		}
		binding, ok := s.keymap[sym]
		if !ok || binding.Keycode == 0 {
			return nil
		}
		if isX11ModifierKeysym(sym) {
			delete(s.explicitHeldMods, binding.Keycode)
			if err := s.fakeInputLocked(x11EventKeyRelease, binding.Keycode, 0, 0, 0); err != nil {
				return err
			}
			return s.syncLocked()
		}
		delete(s.heldKeys, binding.Keycode)
		if err := s.fakeInputLocked(x11EventKeyRelease, binding.Keycode, 0, 0, 0); err != nil {
			return err
		}
		if tempMods, had := s.tempModsForKey[binding.Keycode]; had {
			delete(s.tempModsForKey, binding.Keycode)
			for i := len(tempMods) - 1; i >= 0; i-- {
				if !s.explicitHeldMods[tempMods[i]] {
					if err := s.fakeInputLocked(x11EventKeyRelease, tempMods[i], 0, 0, 0); err != nil {
						return err
					}
				}
			}
		}
		return s.syncLocked()
	case "key", "shortcut":
		sym, mods, ok := resolveX11KeyEvent(ev)
		if !ok {
			return nil
		}
		binding, ok := s.keymap[sym]
		if !ok || binding.Keycode == 0 {
			return nil
		}
		tempMods := s.neededModifierKeycodesLocked(mods, binding.NeedsShift)
		if err := s.tapKeyLocked(binding.Keycode, tempMods); err != nil {
			return err
		}
		return s.syncLocked()
	case "type", "text":
		if ev.Text == "" {
			return nil
		}
		type step struct {
			kc         uint8
			needsShift bool
		}
		var steps []step
		for _, r := range ev.Text {
			var sym uint32
			switch {
			case r >= 0x20 && r <= 0x7E:
				sym = uint32(r)
			case r == '\n' || r == '\r':
				sym = xkReturn
			case r == '\t':
				sym = xkTab
			default:
				return errX11NeedsClipboard
			}
			b, ok := s.keymap[sym]
			if !ok || b.Keycode == 0 {
				return errX11NeedsClipboard
			}
			steps = append(steps, step{kc: b.Keycode, needsShift: b.NeedsShift})
		}
		for _, st := range steps {
			tempMods := s.neededModifierKeycodesLocked(keyModifiers{}, st.needsShift)
			if err := s.tapKeyLocked(st.kc, tempMods); err != nil {
				return err
			}
		}
		return s.syncLocked()
	default:
		return fmt.Errorf("unsupported input event kind %q", ev.Kind)
	}
}
func (s *x11Session) PasteCtrlV(ctx context.Context) error {
	return s.InjectInput(ctx, UnifiedInput{Kind: "key", Key: "v", Ctrl: true})
}
