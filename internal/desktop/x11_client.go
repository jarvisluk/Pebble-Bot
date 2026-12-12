package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

// x11Session is a persistent pure-Go X11 + XTest client over a single net.Conn.
// It injects pointer/keyboard events in <1ms without spawning subprocesses and
// queries root-window dimensions directly via GetGeometry.
type x11Session struct {
	mu sync.Mutex

	conn        net.Conn
	seq         uint16
	rootWindow  uint32
	width       int
	height      int
	xtestOpcode uint8
	keymap      map[uint32]x11KeyBinding
	moveCount   uint32

	explicitHeldMods map[uint8]bool
	tempModsForKey   map[uint8][]uint8
	heldButtons      map[uint8]bool
	closed           bool
}

func newX11Session(ctx context.Context, conn net.Conn, authProto string, authData []byte, screenNum int) (*x11Session, error) {
	if conn == nil {
		return nil, errors.New("nil X11 connection")
	}
	s := &x11Session{
		conn:             conn,
		explicitHeldMods: make(map[uint8]bool),
		tempModsForKey:   make(map[uint8][]uint8),
		heldButtons:      make(map[uint8]bool),
	}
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
	s.closed = true
	if s.conn != nil {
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

// readReplyLocked drains X11 packets until the reply matching wantSeq arrives
// (or an error packet is returned). Any unsolicited events are safely skipped.
func (s *x11Session) readReplyLocked(wantSeq uint16) ([32]byte, []byte, error) {
	var hdr [32]byte
	for {
		if _, err := io.ReadFull(s.conn, hdr[:]); err != nil {
			return hdr, nil, err
		}
		pktType := hdr[0]
		switch pktType {
		case 0: // X11 Error (always 32 bytes)
			errCode := hdr[1]
			errSeq := binary.LittleEndian.Uint16(hdr[2:4])
			minor := binary.LittleEndian.Uint16(hdr[8:10])
			major := hdr[10]
			return hdr, nil, fmt.Errorf("X11 error code=%d major=%d minor=%d seq=%d", errCode, major, minor, errSeq)

		case 1: // X11 Reply (32 bytes + extraLen*4)
			extraWords := binary.LittleEndian.Uint32(hdr[4:8])
			if extraWords > 1<<20 { // sanity guard: >4 MiB reply
				return hdr, nil, fmt.Errorf("X11 reply too large (%d words)", extraWords)
			}
			var extra []byte
			if extraWords > 0 {
				extra = make([]byte, extraWords*4)
				if _, err := io.ReadFull(s.conn, extra); err != nil {
					return hdr, nil, err
				}
			}
			gotSeq := binary.LittleEndian.Uint16(hdr[2:4])
			if gotSeq == wantSeq {
				return hdr, extra, nil
			}
			// Stale reply for an earlier sequence number: keep reading.

		case 35: // GenericEvent (XGE): 32 bytes + extraLen*4
			extraWords := binary.LittleEndian.Uint32(hdr[4:8])
			if extraWords > 1<<20 {
				return hdr, nil, fmt.Errorf("X11 generic event too large (%d words)", extraWords)
			}
			if extraWords > 0 {
				if _, err := io.CopyN(io.Discard, s.conn, int64(extraWords)*4); err != nil {
					return hdr, nil, err
				}
			}

		default: // Standard 32-byte X11 event (e.g. MappingNotify)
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
	s.rootWindow = info.RootWindow
	s.width = info.Width
	s.height = info.Height

	// Query XTEST extension opcode.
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
	s.xtestOpcode = qHdr[9]

	// Load keyboard mapping so keysyms resolve cleanly to hardware keycodes.
	if info.MaxKeycode >= info.MinKeycode && info.MinKeycode >= 8 {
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

// Dimensions returns the current root window width & height via GetGeometry.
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
	h := int(binary.LittleEndian.Uint16(hdr[18:20]))
	if w > 0 && h > 0 {
		s.width = w
		s.height = h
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
	switch strings.ToLower(strings.TrimSpace(btn)) {
	case "", "left":
		return 1, nil
	case "middle", "center":
		return 2, nil
	case "right":
		return 3, nil
	default:
		return 0, fmt.Errorf("unsupported mouse button %q", btn)
	}
}

func (s *x11Session) moveIfPresentLocked(ev UnifiedInput) error {
	if ev.X == nil || ev.Y == nil {
		return nil
	}
	return s.fakeInputLocked(
		x11EventMotionNotify,
		0, // detail=0 -> absolute root coordinates
		s.rootWindow,
		clampInt16Coord(*ev.X),
		clampInt16Coord(*ev.Y),
	)
}

func (s *x11Session) lookupModKeycodeLocked(sym uint32) (uint8, bool) {
	b, ok := s.keymap[sym]
	if ok && b.Keycode != 0 {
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
	if mods.Ctrl {
		add(xkControlL)
	}
	if mods.Alt {
		add(xkAltL)
	}
	if mods.Meta {
		add(xkSuperL)
	}
	if mods.Shift || needsShift {
		// Respect either Shift_L or Shift_R already being held explicitly.
		shiftHeld := false
		if kcL, ok := s.lookupModKeycodeLocked(xkShiftL); ok && s.explicitHeldMods[kcL] {
			shiftHeld = true
		}
		if kcR, ok := s.lookupModKeycodeLocked(xkShiftR); ok && s.explicitHeldMods[kcR] {
			shiftHeld = true
		}
		if !shiftHeld {
			add(xkShiftL)
		}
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

// errX11NeedsClipboard signals that a text event contains characters not
// directly typable through the current X11 keyboard layout (e.g. CJK/emoji)
// and should be pasted via clipboard + Ctrl+V.
var errX11NeedsClipboard = errors.New("text requires clipboard paste on X11")

// InjectInput sends a single UnifiedInput event over the persistent X11 XTest
// connection. Returns errX11NeedsClipboard for non-ASCII / unmapped text.
func (s *x11Session) InjectInput(ctx context.Context, ev UnifiedInput) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("X11 session closed")
	}
	s.setDeadlineLocked(ctx, 2*time.Second)

	kind := strings.ToLower(strings.TrimSpace(ev.Kind))
	switch kind {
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
		if count <= 0 {
			count = 1
		}
		if count > 4 {
			count = 4
		}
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

	case "wheel", "scroll":
		if err := s.moveIfPresentLocked(ev); err != nil {
			return err
		}
		dy := ev.DY
		if dy == 0 && ev.DeltaY != 0 {
			dy = -ev.DeltaY * 40
		}
		dx := ev.DX
		if dx == 0 && ev.DeltaX != 0 {
			dx = -ev.DeltaX * 40
		}
		clickWheel := func(btn uint8, delta float64) error {
			steps := int(math.Round(math.Abs(delta) / 40))
			if steps < 1 {
				steps = 1
			}
			if steps > 10 {
				steps = 10
			}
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
			if err := clickWheel(5, dy); err != nil { // X11 button 5 = scroll down
				return err
			}
		} else if dy < 0 {
			if err := clickWheel(4, dy); err != nil { // X11 button 4 = scroll up
				return err
			}
		}
		if dx > 0 {
			if err := clickWheel(7, dx); err != nil { // X11 button 7 = scroll right
				return err
			}
		} else if dx < 0 {
			if err := clickWheel(6, dx); err != nil { // X11 button 6 = scroll left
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
		if len(tempMods) > 0 {
			s.tempModsForKey[binding.Keycode] = tempMods
		}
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

	case "key":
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
		// Pre-check that every rune maps directly to an X11 keycode before
		// typing partial characters; non-ASCII text falls back to clipboard paste.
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

// PasteCtrlV injects Ctrl+V via XTest after the caller populates the clipboard.
func (s *x11Session) PasteCtrlV(ctx context.Context) error {
	return s.InjectInput(ctx, UnifiedInput{Kind: "key", Key: "v", Ctrl: true})
}
