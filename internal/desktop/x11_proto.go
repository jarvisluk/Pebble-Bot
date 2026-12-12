package desktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"unicode"
)

// Pure-Go X11 wire protocol & XTest 2.2 encoding/decoding helpers.
// Kept platform-independent so wire codecs, Xauthority parsing, and keysym
// mapping can be unit-tested on any OS (macOS, Linux, Windows).

const (
	x11OpcodeGetGeometry        = 14
	x11OpcodeGetInputFocus      = 43
	x11OpcodeQueryExtension     = 98
	x11OpcodeGetKeyboardMapping = 101

	xtestMinorFakeInput = 2

	x11EventKeyPress      = 2
	x11EventKeyRelease    = 3
	x11EventButtonPress   = 4
	x11EventButtonRelease = 5
	x11EventMotionNotify  = 6
)

type x11DisplayTarget struct {
	Network    string // "unix" or "tcp"
	Address    string // "/tmp/.X11-unix/X0" or "host:6000"
	DisplayNum string // "0"
	ScreenNum  int
}

func parseX11Display(disp string) (x11DisplayTarget, error) {
	s := strings.TrimSpace(disp)
	if s == "" {
		return x11DisplayTarget{}, errors.New("empty X11 DISPLAY")
	}
	if strings.HasPrefix(s, "/") {
		base := s
		if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
			base = base[idx+1:]
		}
		num := strings.TrimPrefix(base, "X")
		return x11DisplayTarget{
			Network:    "unix",
			Address:    s,
			DisplayNum: num,
			ScreenNum:  0,
		}, nil
	}
	colon := strings.LastIndexByte(s, ':')
	if colon < 0 {
		return x11DisplayTarget{}, fmt.Errorf("invalid X11 DISPLAY %q", disp)
	}
	host := strings.TrimSpace(s[:colon])
	rest := strings.TrimSpace(s[colon+1:])
	if rest == "" {
		return x11DisplayTarget{}, fmt.Errorf("missing display number in DISPLAY %q", disp)
	}
	numStr := rest
	screenNum := 0
	if dot := strings.IndexByte(rest, '.'); dot >= 0 {
		numStr = rest[:dot]
		if sc, err := strconv.Atoi(rest[dot+1:]); err == nil && sc >= 0 {
			screenNum = sc
		}
	}
	num, err := strconv.Atoi(numStr)
	if err != nil || num < 0 {
		return x11DisplayTarget{}, fmt.Errorf("invalid display number in DISPLAY %q", disp)
	}
	if host == "" || host == "unix" || strings.HasPrefix(host, "unix/") {
		return x11DisplayTarget{
			Network:    "unix",
			Address:    fmt.Sprintf("/tmp/.X11-unix/X%d", num),
			DisplayNum: strconv.Itoa(num),
			ScreenNum:  screenNum,
		}, nil
	}
	return x11DisplayTarget{
		Network:    "tcp",
		Address:    net.JoinHostPort(host, strconv.Itoa(6000+num)),
		DisplayNum: strconv.Itoa(num),
		ScreenNum:  screenNum,
	}, nil
}

type xauthEntry struct {
	Family  uint16
	Address string
	Number  string
	Name    string
	Data    []byte
}

func parseXAuthorityEntries(raw []byte) []xauthEntry {
	var out []xauthEntry
	r := bytes.NewReader(raw)
	readStr := func() ([]byte, bool) {
		var n uint16
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			return nil, false
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, false
		}
		return buf, true
	}
	for r.Len() >= 2 {
		var family uint16
		if err := binary.Read(r, binary.BigEndian, &family); err != nil {
			break
		}
		addr, ok := readStr()
		if !ok {
			break
		}
		num, ok := readStr()
		if !ok {
			break
		}
		name, ok := readStr()
		if !ok {
			break
		}
		data, ok := readStr()
		if !ok {
			break
		}
		out = append(out, xauthEntry{
			Family:  family,
			Address: string(addr),
			Number:  string(num),
			Name:    string(name),
			Data:    data,
		})
	}
	return out
}

func selectXAuthorityCookie(entries []xauthEntry, hostname, displayNum string) (proto string, cookie []byte) {
	num := strings.TrimPrefix(strings.TrimSpace(displayNum), ":")
	if dot := strings.IndexByte(num, '.'); dot >= 0 {
		num = num[:dot]
	}
	host := strings.TrimSpace(hostname)

	var fallback *xauthEntry
	for i := range entries {
		e := &entries[i]
		if e.Name != xauthProtoName || len(e.Data) == 0 {
			continue
		}
		if e.Number != "" && num != "" && e.Number != num {
			continue
		}
		if e.Family == xauthFamilyWild || (e.Family == xauthFamilyLocal && host != "" && e.Address == host) {
			return e.Name, append([]byte(nil), e.Data...)
		}
		if fallback == nil {
			fallback = e
		}
	}
	if fallback != nil {
		return fallback.Name, append([]byte(nil), fallback.Data...)
	}
	return "", nil
}

func readXAuthorityFileCookie(path, hostname, displayNum string) (proto string, cookie []byte) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return "", nil
	}
	return selectXAuthorityCookie(parseXAuthorityEntries(raw), hostname, displayNum)
}

func x11Pad4(n int) int {
	return (4 - (n % 4)) % 4
}

func encodeX11SetupRequest(authProto string, authData []byte) []byte {
	nameLen := len(authProto)
	dataLen := len(authData)
	namePad := x11Pad4(nameLen)
	dataPad := x11Pad4(dataLen)
	buf := make([]byte, 12+nameLen+namePad+dataLen+dataPad)
	buf[0] = 'l' // little-endian
	binary.LittleEndian.PutUint16(buf[2:4], 11)
	binary.LittleEndian.PutUint16(buf[4:6], 0)
	binary.LittleEndian.PutUint16(buf[6:8], uint16(nameLen))
	binary.LittleEndian.PutUint16(buf[8:10], uint16(dataLen))
	off := 12
	copy(buf[off:], authProto)
	off += nameLen + namePad
	copy(buf[off:], authData)
	return buf
}

type x11SetupInfo struct {
	RootWindow uint32
	Width      int
	Height     int
	MinKeycode uint8
	MaxKeycode uint8
}

func parseX11SetupReply(header [8]byte, body []byte, screenNum int) (x11SetupInfo, error) {
	status := header[0]
	if status != 1 {
		reasonLen := int(header[1])
		if reasonLen > len(body) {
			reasonLen = len(body)
		}
		reason := strings.TrimSpace(string(body[:reasonLen]))
		if reason == "" {
			reason = fmt.Sprintf("X11 setup rejected (status=%d)", status)
		}
		return x11SetupInfo{}, errors.New(reason)
	}
	if len(body) < 32 {
		return x11SetupInfo{}, errors.New("X11 setup reply too short")
	}
	vendorLen := int(binary.LittleEndian.Uint16(body[16:18]))
	numScreens := int(body[20])
	numFormats := int(body[21])
	minKeycode := body[26]
	maxKeycode := body[27]

	off := 32 + vendorLen + x11Pad4(vendorLen) + numFormats*8
	if numScreens <= 0 {
		return x11SetupInfo{}, errors.New("X11 server reported zero screens")
	}
	if screenNum < 0 || screenNum >= numScreens {
		screenNum = 0
	}

	var chosen x11SetupInfo
	chosen.MinKeycode = minKeycode
	chosen.MaxKeycode = maxKeycode
	for s := 0; s < numScreens; s++ {
		if off+40 > len(body) {
			return x11SetupInfo{}, errors.New("X11 setup reply truncated inside screen list")
		}
		root := binary.LittleEndian.Uint32(body[off : off+4])
		w := int(binary.LittleEndian.Uint16(body[off+20 : off+22]))
		h := int(binary.LittleEndian.Uint16(body[off+22 : off+24]))
		allowedDepths := int(body[off+39])
		if s == screenNum {
			chosen.RootWindow = root
			chosen.Width = w
			chosen.Height = h
			return chosen, nil
		}
		off += 40
		for d := 0; d < allowedDepths; d++ {
			if off+8 > len(body) {
				return x11SetupInfo{}, errors.New("X11 setup reply truncated inside depth list")
			}
			numVisuals := int(binary.LittleEndian.Uint16(body[off+2 : off+4]))
			off += 8 + numVisuals*24
		}
	}
	return x11SetupInfo{}, errors.New("X11 requested screen not found")
}

func encodeX11QueryExtension(name string) []byte {
	n := len(name)
	pad := x11Pad4(n)
	total := 8 + n + pad
	buf := make([]byte, total)
	buf[0] = x11OpcodeQueryExtension
	binary.LittleEndian.PutUint16(buf[2:4], uint16(total/4))
	binary.LittleEndian.PutUint16(buf[4:6], uint16(n))
	copy(buf[8:], name)
	return buf
}

func encodeX11GetKeyboardMapping(firstKeycode, count uint8) []byte {
	buf := make([]byte, 8)
	buf[0] = x11OpcodeGetKeyboardMapping
	binary.LittleEndian.PutUint16(buf[2:4], 2)
	buf[4] = firstKeycode
	buf[5] = count
	return buf
}

func encodeX11GetGeometry(drawable uint32) []byte {
	buf := make([]byte, 8)
	buf[0] = x11OpcodeGetGeometry
	binary.LittleEndian.PutUint16(buf[2:4], 2)
	binary.LittleEndian.PutUint32(buf[4:8], drawable)
	return buf
}

func encodeX11GetInputFocus() []byte {
	buf := make([]byte, 4)
	buf[0] = x11OpcodeGetInputFocus
	binary.LittleEndian.PutUint16(buf[2:4], 1)
	return buf
}

func encodeXTestFakeInput(xtestOpcode, eventType, detail uint8, root uint32, rootX, rootY int16) []byte {
	var buf [36]byte
	buf[0] = xtestOpcode
	buf[1] = xtestMinorFakeInput
	binary.LittleEndian.PutUint16(buf[2:4], 9) // 36 / 4
	buf[4] = eventType
	buf[5] = detail
	// bytes 8..11: time = CurrentTime (0)
	binary.LittleEndian.PutUint32(buf[12:16], root)
	binary.LittleEndian.PutUint16(buf[24:26], uint16(rootX))
	binary.LittleEndian.PutUint16(buf[26:28], uint16(rootY))
	return buf[:]
}

type x11KeyBinding struct {
	Keycode    uint8
	NeedsShift bool
}

// buildX11KeysymTable parses a GetKeyboardMapping reply payload into a map of
// keysym -> (keycode, needsShift). Column 0 (unshifted) takes precedence over
// column 1 (shifted).
func buildX11KeysymTable(minKeycode, keysymsPerKeycode uint8, body []byte) map[uint32]x11KeyBinding {
	out := make(map[uint32]x11KeyBinding, 256)
	per := int(keysymsPerKeycode)
	if per <= 0 {
		return out
	}
	totalSyms := len(body) / 4
	numKeycodes := totalSyms / per
	for i := 0; i < numKeycodes; i++ {
		kc := uint8(int(minKeycode) + i)
		base := i * per * 4
		col0 := binary.LittleEndian.Uint32(body[base : base+4])
		var col1 uint32
		if per >= 2 {
			col1 = binary.LittleEndian.Uint32(body[base+4 : base+8])
		}
		if col0 != 0 {
			if _, exists := out[col0]; !exists {
				out[col0] = x11KeyBinding{Keycode: kc, NeedsShift: false}
			}
		}
		// Per X11 core protocol §5: if column 1 is NoSymbol and column 0 is a
		// lowercase ASCII letter, Shift produces its uppercase counterpart.
		if col1 == 0 && col0 >= 'a' && col0 <= 'z' {
			col1 = col0 - ('a' - 'A')
		}
		if col1 != 0 && col1 != col0 {
			if _, exists := out[col1]; !exists {
				out[col1] = x11KeyBinding{Keycode: kc, NeedsShift: true}
			}
		}
	}
	return out
}

const (
	xkBackSpace = 0xFF08
	xkTab       = 0xFF09
	xkReturn    = 0xFF0D
	xkEscape    = 0xFF1B
	xkHome      = 0xFF50
	xkLeft      = 0xFF51
	xkUp        = 0xFF52
	xkRight     = 0xFF53
	xkDown      = 0xFF54
	xkPageUp    = 0xFF55
	xkPageDown  = 0xFF56
	xkEnd       = 0xFF57
	xkInsert    = 0xFF63
	xkDelete    = 0xFFFF

	xkF1  = 0xFFBE
	xkF2  = 0xFFBF
	xkF3  = 0xFFC0
	xkF4  = 0xFFC1
	xkF5  = 0xFFC2
	xkF6  = 0xFFC3
	xkF7  = 0xFFC4
	xkF8  = 0xFFC5
	xkF9  = 0xFFC6
	xkF10 = 0xFFC7
	xkF11 = 0xFFC8
	xkF12 = 0xFFC9

	xkShiftL   = 0xFFE1
	xkShiftR   = 0xFFE2
	xkControlL = 0xFFE3
	xkControlR = 0xFFE4
	xkCapsLock = 0xFFE5
	xkAltL     = 0xFFE9
	xkAltR     = 0xFFEA
	xkSuperL   = 0xFFEB
	xkSuperR   = 0xFFEC
)

func isX11ModifierKeysym(sym uint32) bool {
	switch sym {
	case xkShiftL, xkShiftR, xkControlL, xkControlR, xkAltL, xkAltR, xkSuperL, xkSuperR:
		return true
	default:
		return false
	}
}

// resolveX11KeyEvent maps a UnifiedInput key/code/modifiers (including combo
// strings like "ctrl+c" or "cmd+v") into an X11 keysym plus explicit modifiers.
func resolveX11KeyEvent(ev UnifiedInput) (sym uint32, mods keyModifiers, ok bool) {
	mods = keyModifiers{
		Shift: ev.Shift,
		Ctrl:  ev.Ctrl,
		Alt:   ev.Alt,
		Meta:  ev.Meta,
	}

	rawKey := strings.TrimSpace(ev.Key)
	rawCode := strings.TrimSpace(ev.Code)

	// Preserve literal space (" ") before TrimSpace strips it.
	if ev.Key == " " {
		return 0x0020, mods, true
	}

	// Parse shortcut combos like "ctrl+shift+c" or "cmd+v".
	if strings.Contains(rawKey, "+") && len(rawKey) > 1 {
		parts := strings.Split(rawKey, "+")
		var keyPart string
		for _, p := range parts {
			tok := strings.TrimSpace(p)
			if tok == "" {
				continue
			}
			switch strings.ToLower(tok) {
			case "ctrl", "control":
				mods.Ctrl = true
			case "alt", "option", "opt":
				mods.Alt = true
			case "shift":
				mods.Shift = true
			case "meta", "cmd", "command", "super", "win":
				mods.Meta = true
			default:
				keyPart = tok
			}
		}
		if keyPart != "" {
			if s, found := lookupX11Keysym(keyPart); found {
				return s, mods, true
			}
		}
	}

	if rawKey != "" {
		if s, found := lookupX11Keysym(rawKey); found {
			return s, mods, true
		}
	}
	if rawCode != "" {
		if s, found := lookupX11CodeKeysym(rawCode); found {
			return s, mods, true
		}
		if s, found := lookupX11Keysym(rawCode); found {
			return s, mods, true
		}
	}
	return 0, mods, false
}

func lookupX11Keysym(name string) (uint32, bool) {
	if name == " " {
		return 0x0020, true
	}
	runes := []rune(name)
	if len(runes) == 1 {
		r := runes[0]
		if r >= 0x20 && r <= 0x7E {
			return uint32(r), true
		}
		if r == '\n' || r == '\r' {
			return xkReturn, true
		}
		if r == '\t' {
			return xkTab, true
		}
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "enter", "return":
		return xkReturn, true
	case "tab":
		return xkTab, true
	case "backspace":
		return xkBackSpace, true
	case "delete", "del":
		return xkDelete, true
	case "escape", "esc":
		return xkEscape, true
	case "space", "spacebar":
		return 0x0020, true
	case "arrowup", "up":
		return xkUp, true
	case "arrowdown", "down":
		return xkDown, true
	case "arrowleft", "left":
		return xkLeft, true
	case "arrowright", "right":
		return xkRight, true
	case "home":
		return xkHome, true
	case "end":
		return xkEnd, true
	case "pageup", "pgup":
		return xkPageUp, true
	case "pagedown", "pgdn":
		return xkPageDown, true
	case "insert", "ins":
		return xkInsert, true
	case "capslock":
		return xkCapsLock, true
	case "shift", "shiftleft":
		return xkShiftL, true
	case "shiftright":
		return xkShiftR, true
	case "control", "ctrl", "controlleft":
		return xkControlL, true
	case "controlright":
		return xkControlR, true
	case "alt", "option", "altleft":
		return xkAltL, true
	case "altright", "altgraph":
		return xkAltR, true
	case "meta", "super", "cmd", "command", "metaleft", "osleft":
		return xkSuperL, true
	case "metaright", "osright":
		return xkSuperR, true
	case "f1":
		return xkF1, true
	case "f2":
		return xkF2, true
	case "f3":
		return xkF3, true
	case "f4":
		return xkF4, true
	case "f5":
		return xkF5, true
	case "f6":
		return xkF6, true
	case "f7":
		return xkF7, true
	case "f8":
		return xkF8, true
	case "f9":
		return xkF9, true
	case "f10":
		return xkF10, true
	case "f11":
		return xkF11, true
	case "f12":
		return xkF12, true
	}
	return 0, false
}

func lookupX11CodeKeysym(code string) (uint32, bool) {
	c := strings.TrimSpace(code)
	if len(c) == 4 && strings.HasPrefix(c, "Key") {
		ch := unicode.ToLower(rune(c[3]))
		if ch >= 'a' && ch <= 'z' {
			return uint32(ch), true
		}
	}
	if len(c) == 6 && strings.HasPrefix(c, "Digit") && c[5] >= '0' && c[5] <= '9' {
		return uint32(c[5]), true
	}
	switch c {
	case "Space":
		return 0x0020, true
	case "Minus":
		return '-', true
	case "Equal":
		return '=', true
	case "BracketLeft":
		return '[', true
	case "BracketRight":
		return ']', true
	case "Backslash":
		return '\\', true
	case "Semicolon":
		return ';', true
	case "Quote":
		return '\'', true
	case "Backquote":
		return '`', true
	case "Comma":
		return ',', true
	case "Period":
		return '.', true
	case "Slash":
		return '/', true
	case "NumpadEnter":
		return xkReturn, true
	}
	return 0, false
}
