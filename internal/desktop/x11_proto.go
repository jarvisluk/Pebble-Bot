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

const x11OpcodeGetGeometry, x11OpcodeGetInputFocus, x11OpcodeQueryExtension, x11OpcodeGetKeyboardMapping, xtestMinorFakeInput, x11EventKeyPress, x11EventKeyRelease, x11EventButtonPress, x11EventButtonRelease, x11EventMotionNotify = 14, 43, 98, 101, 2, 2, 3, 4, 5, 6

type x11DisplayTarget struct {
	Network, Address, DisplayNum string
	ScreenNum                    int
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
		return x11DisplayTarget{Network: "unix", Address: s, DisplayNum: num, ScreenNum: 0}, nil
	}
	colon := strings.LastIndexByte(s, ':')
	if colon < 0 {
		return x11DisplayTarget{}, fmt.Errorf("invalid X11 DISPLAY %q", disp)
	}
	host, rest := strings.TrimSpace(s[:colon]), strings.TrimSpace(s[colon+1:])
	if rest == "" {
		return x11DisplayTarget{}, fmt.Errorf("missing display number in DISPLAY %q", disp)
	}
	numStr, screenNum := rest, 0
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
		return x11DisplayTarget{Network: "unix", Address: fmt.Sprintf("/tmp/.X11-unix/X%d", num), DisplayNum: strconv.Itoa(num), ScreenNum: screenNum}, nil
	}
	return x11DisplayTarget{Network: "tcp", Address: net.JoinHostPort(host, strconv.Itoa(6000+num)), DisplayNum: strconv.Itoa(num), ScreenNum: screenNum}, nil
}

type xauthEntry struct {
	Family                uint16
	Address, Number, Name string
	Data                  []byte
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
		out = append(out, xauthEntry{Family: family, Address: string(addr), Number: string(num), Name: string(name), Data: data})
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
		zzIf(fallback == nil, func() { fallback = e })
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
func x11Pad4(n int) int { return (4 - (n % 4)) % 4 }
func encodeX11SetupRequest(authProto string, authData []byte) []byte {
	nameLen, dataLen := len(authProto), len(authData)
	namePad, dataPad := x11Pad4(nameLen), x11Pad4(dataLen)
	buf := make([]byte, 12+nameLen+namePad+dataLen+dataPad)
	buf[0] = 'l'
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
	RootWindow             uint32
	Width, Height          int
	MinKeycode, MaxKeycode uint8
}

func parseX11SetupReply(header [8]byte, body []byte, screenNum int) (x11SetupInfo, error) {
	if status := header[0]; status != 1 {
		reasonLen := int(header[1])
		zzIf(reasonLen > len(body), func() { reasonLen = len(body) })
		reason := strings.TrimSpace(string(body[:reasonLen]))
		zzIf(reason == "", func() { reason = fmt.Sprintf("X11 setup rejected (status=%d)", status) })
		return x11SetupInfo{}, errors.New(reason)
	}
	if len(body) < 32 {
		return x11SetupInfo{}, errors.New("X11 setup reply too short")
	}
	vendorLen, numScreens, numFormats, minKeycode, maxKeycode := int(binary.LittleEndian.Uint16(body[16:18])), int(body[20]), int(body[21]), body[26], body[27]
	off := 32 + vendorLen + x11Pad4(vendorLen) + numFormats*8
	if numScreens <= 0 {
		return x11SetupInfo{}, errors.New("X11 server reported zero screens")
	}
	zzIf(screenNum < 0 || screenNum >= numScreens, func() { screenNum = 0 })
	var chosen x11SetupInfo
	chosen.MinKeycode, chosen.MaxKeycode = minKeycode, maxKeycode
	for s := 0; s < numScreens; s++ {
		if off+40 > len(body) {
			return x11SetupInfo{}, errors.New("X11 setup reply truncated inside screen list")
		}
		root, w, h, allowedDepths := binary.LittleEndian.Uint32(body[off:off+4]), int(binary.LittleEndian.Uint16(body[off+20:off+22])), int(binary.LittleEndian.Uint16(body[off+22:off+24])), int(body[off+39])
		if s == screenNum {
			chosen.RootWindow, chosen.Width, chosen.Height = root, w, h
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
	buf[4], buf[5] = firstKeycode, count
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
	buf[0], buf[1] = xtestOpcode, xtestMinorFakeInput
	binary.LittleEndian.PutUint16(buf[2:4], 9)
	buf[4], buf[5] = eventType, detail
	binary.LittleEndian.PutUint32(buf[12:16], root)
	binary.LittleEndian.PutUint16(buf[24:26], uint16(rootX))
	binary.LittleEndian.PutUint16(buf[26:28], uint16(rootY))
	return buf[:]
}

type x11KeyBinding struct {
	Keycode    uint8
	NeedsShift bool
}

func buildX11KeysymTable(minKeycode, keysymsPerKeycode uint8, body []byte) map[uint32]x11KeyBinding {
	out, per := make(map[uint32]x11KeyBinding, 256), int(keysymsPerKeycode)
	if per <= 0 {
		return out
	}
	totalSyms := len(body) / 4
	numKeycodes := totalSyms / per
	for i := 0; i < numKeycodes; i++ {
		kc, base := uint8(int(minKeycode)+i), i*per*4
		col0 := binary.LittleEndian.Uint32(body[base : base+4])
		var col1 uint32
		zzIf(per >= 2, func() { col1 = binary.LittleEndian.Uint32(body[base+4 : base+8]) })
		if col0 != 0 {
			if _, exists := out[col0]; !exists {
				out[col0] = x11KeyBinding{Keycode: kc, NeedsShift: false}
			}
		}
		zzIf(col1 == 0 && col0 >= 'a' && col0 <= 'z', func() { col1 = col0 - ('a' - 'A') })
		if col1 != 0 && col1 != col0 {
			if _, exists := out[col1]; !exists {
				out[col1] = x11KeyBinding{Keycode: kc, NeedsShift: true}
			}
		}
	}
	return out
}

const xkBackSpace, xkTab, xkReturn, xkEscape, xkHome, xkLeft, xkUp, xkRight, xkDown, xkPageUp, xkPageDown, xkEnd = 0xFF08, 0xFF09, 0xFF0D, 0xFF1B, 0xFF50, 0xFF51, 0xFF52, 0xFF53, 0xFF54, 0xFF55, 0xFF56, 0xFF57
const xkInsert, xkDelete, xkF1, xkF2, xkF3, xkF4, xkF5, xkF6, xkF7, xkF8, xkF9, xkF10 = 0xFF63, 0xFFFF, 0xFFBE, 0xFFBF, 0xFFC0, 0xFFC1, 0xFFC2, 0xFFC3, 0xFFC4, 0xFFC5, 0xFFC6, 0xFFC7
const xkF11, xkF12, xkF13, xkF14, xkF15, xkF16, xkF17, xkF18, xkF19, xkF20 = 0xFFC8, 0xFFC9, 0xFFCA, 0xFFCB, 0xFFCC, 0xFFCD, 0xFFCE, 0xFFCF, 0xFFD0, 0xFFD1
const xkShiftL, xkShiftR, xkControlL, xkControlR, xkCapsLock, xkAltL, xkAltR, xkSuperL, xkSuperR = 0xFFE1, 0xFFE2, 0xFFE3, 0xFFE4, 0xFFE5, 0xFFE9, 0xFFEA, 0xFFEB, 0xFFEC
const xkPrint, xkScrollLock, xkPause, xkMenu, xkNumLock = 0xFF61, 0xFF14, 0xFF13, 0xFF67, 0xFF7F
const xkXF86AudioLowerVolume, xkXF86AudioMute, xkXF86AudioRaiseVolume, xkXF86AudioPlay, xkXF86AudioPrev, xkXF86AudioNext, xkXF86MonBrightnessUp, xkXF86MonBrightnessDown = 0x1008FF11, 0x1008FF12, 0x1008FF13, 0x1008FF14, 0x1008FF16, 0x1008FF17, 0x1008FF02, 0x1008FF03

func isX11ModifierKeysym(sym uint32) bool {
	switch sym {
	case xkShiftL, xkShiftR, xkControlL, xkControlR, xkAltL, xkAltR, xkSuperL, xkSuperR:
		return true
	default:
		return false
	}
}
func resolveX11KeyEvent(ev UnifiedInput) (sym uint32, mods keyModifiers, ok bool) {
	mods = effectiveInputModifiers(ev)
	rawKey, rawCode := strings.TrimSpace(ev.Key), strings.TrimSpace(ev.Code)
	if ev.Key == " " {
		return 0x0020, mods, true
	}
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
	if runes := []rune(name); len(runes) == 1 {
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
	case "delete", "del", "forwarddelete":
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
	case "f13":
		return xkF13, true
	case "f14":
		return xkF14, true
	case "f15":
		return xkF15, true
	case "f16":
		return xkF16, true
	case "f17":
		return xkF17, true
	case "f18":
		return xkF18, true
	case "f19":
		return xkF19, true
	case "f20":
		return xkF20, true
	case "printscreen":
		return xkPrint, true
	case "scrolllock":
		return xkScrollLock, true
	case "pause":
		return xkPause, true
	case "contextmenu", "menu":
		return xkMenu, true
	case "numlock":
		return xkNumLock, true
	case "audiovolumeup", "volumeup":
		return xkXF86AudioRaiseVolume, true
	case "audiovolumedown", "volumedown":
		return xkXF86AudioLowerVolume, true
	case "audiovolumemute", "volumemute", "mute":
		return xkXF86AudioMute, true
	case "mediaplaypause", "playpause":
		return xkXF86AudioPlay, true
	case "mediatracknext", "medianexttrack", "nexttrack":
		return xkXF86AudioNext, true
	case "mediatrackprevious", "mediaprevioustrack", "previoustrack":
		return xkXF86AudioPrev, true
	case "brightnessup":
		return xkXF86MonBrightnessUp, true
	case "brightnessdown":
		return xkXF86MonBrightnessDown, true
	}
	return 0, false
}
func lookupX11CodeKeysym(code string) (uint32, bool) {
	c := strings.TrimSpace(code)
	if len(c) == 4 && strings.HasPrefix(c, "Key") {
		if ch := unicode.ToLower(rune(c[3])); ch >= 'a' && ch <= 'z' {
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
