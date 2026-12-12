package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestParseX11Display(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		net     string
		addr    string
		num     string
		screen  int
		wantErr bool
	}{
		{in: ":0", net: "unix", addr: "/tmp/.X11-unix/X0", num: "0", screen: 0},
		{in: ":0.1", net: "unix", addr: "/tmp/.X11-unix/X0", num: "0", screen: 1},
		{in: "unix/:42", net: "unix", addr: "/tmp/.X11-unix/X42", num: "42", screen: 0},
		{in: "localhost:10.0", net: "tcp", addr: "localhost:6010", num: "10", screen: 0},
		{in: "/tmp/.X11-unix/X7", net: "unix", addr: "/tmp/.X11-unix/X7", num: "7", screen: 0},
		{in: "", wantErr: true},
		{in: "invalid", wantErr: true},
		{in: ":abc", wantErr: true},
	}
	for _, tc := range cases {
		got, err := parseX11Display(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("parseX11Display(%q) expected error, got %+v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("parseX11Display(%q) unexpected error: %v", tc.in, err)
		}
		if got.Network != tc.net || got.Address != tc.addr || got.DisplayNum != tc.num || got.ScreenNum != tc.screen {
			t.Fatalf("parseX11Display(%q) = %+v, want (%s, %s, %s, %d)", tc.in, got, tc.net, tc.addr, tc.num, tc.screen)
		}
	}
}

func TestXAuthorityRoundTrip(t *testing.T) {
	t.Parallel()
	cookie0 := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	cookie99 := []byte{16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
	raw := append(encodeXAuthority("ubuntu-box", ":0", cookie0), encodeXAuthority("ubuntu-box", ":99", cookie99)...)

	entries := parseXAuthorityEntries(raw)
	if len(entries) != 4 {
		t.Fatalf("expected 4 xauth entries, got %d", len(entries))
	}

	proto, got0 := selectXAuthorityCookie(entries, "ubuntu-box", "0")
	if proto != xauthProtoName || !bytes.Equal(got0, cookie0) {
		t.Fatalf("display 0 cookie mismatch: proto=%q cookie=%x", proto, got0)
	}
	proto99, got99 := selectXAuthorityCookie(entries, "other-host", ":99.0")
	if proto99 != xauthProtoName || !bytes.Equal(got99, cookie99) {
		t.Fatalf("display 99 wild cookie mismatch: proto=%q cookie=%x", proto99, got99)
	}
	if _, gotMissing := selectXAuthorityCookie(entries, "ubuntu-box", "5"); len(gotMissing) != 0 {
		t.Fatalf("expected empty cookie for unrelated display :5, got %x", gotMissing)
	}
}

type recordedFakeInput struct {
	eventType uint8
	detail    uint8
	root      uint32
	rootX     int16
	rootY     int16
}

type mockX11Server struct {
	mu           sync.Mutex
	wantCookie   []byte
	xtestOpcode  uint8
	rootWindow   uint32
	width        uint16
	height       uint16
	minKeycode   uint8
	maxKeycode   uint8
	keymap       map[uint8][2]uint32 // keycode -> [col0, col1]
	sendMappingN bool                // emit unsolicited MappingNotify before GetGeometry reply
	recorded     []recordedFakeInput
}

func (m *mockX11Server) serve(conn net.Conn) {
	defer conn.Close()

	// 1. Read connection setup request.
	var hdr [12]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return
	}
	nameLen := int(binary.LittleEndian.Uint16(hdr[6:8]))
	dataLen := int(binary.LittleEndian.Uint16(hdr[8:10]))
	authName := make([]byte, nameLen+x11Pad4(nameLen))
	if _, err := io.ReadFull(conn, authName); err != nil {
		return
	}
	authData := make([]byte, dataLen+x11Pad4(dataLen))
	if _, err := io.ReadFull(conn, authData); err != nil {
		return
	}
	if len(m.wantCookie) > 0 && !bytes.Equal(authData[:dataLen], m.wantCookie) {
		reason := "Invalid MIT-MAGIC-COOKIE-1 key"
		pad := x11Pad4(len(reason))
		reply := make([]byte, 8+len(reason)+pad)
		reply[0] = 0
		reply[1] = uint8(len(reason))
		binary.LittleEndian.PutUint16(reply[2:4], 11)
		binary.LittleEndian.PutUint16(reply[6:8], uint16((len(reason)+pad)/4))
		copy(reply[8:], reason)
		_, _ = conn.Write(reply)
		return
	}

	// Build minimal valid Setup Success reply (vendor="mock", 0 formats, 1 screen with 0 depths).
	vendor := "mock"
	body := make([]byte, 32+len(vendor)+40)
	binary.LittleEndian.PutUint16(body[16:18], uint16(len(vendor)))
	body[20] = 1 // numScreens
	body[21] = 0 // numFormats
	body[26] = m.minKeycode
	body[27] = m.maxKeycode
	copy(body[32:], vendor)
	scOff := 32 + len(vendor)
	binary.LittleEndian.PutUint32(body[scOff:scOff+4], m.rootWindow)
	binary.LittleEndian.PutUint16(body[scOff+20:scOff+22], m.width)
	binary.LittleEndian.PutUint16(body[scOff+22:scOff+24], m.height)
	body[scOff+39] = 0 // allowedDepthsLen

	var setupReplyHdr [8]byte
	setupReplyHdr[0] = 1 // Success
	binary.LittleEndian.PutUint16(setupReplyHdr[2:4], 11)
	binary.LittleEndian.PutUint16(setupReplyHdr[6:8], uint16(len(body)/4))
	if _, err := conn.Write(setupReplyHdr[:]); err != nil {
		return
	}
	if _, err := conn.Write(body); err != nil {
		return
	}

	// 2. Request loop.
	var seq uint16
	for {
		var reqHdr [4]byte
		if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
			return
		}
		seq++
		opcode := reqHdr[0]
		reqWords := int(binary.LittleEndian.Uint16(reqHdr[2:4]))
		var reqBody []byte
		if reqWords > 1 {
			reqBody = make([]byte, (reqWords-1)*4)
			if _, err := io.ReadFull(conn, reqBody); err != nil {
				return
			}
		}

		switch opcode {
		case x11OpcodeQueryExtension:
			var rep [32]byte
			rep[0] = 1
			binary.LittleEndian.PutUint16(rep[2:4], seq)
			nameN := int(binary.LittleEndian.Uint16(reqBody[0:2]))
			extName := string(reqBody[4 : 4+nameN])
			if extName == "XTEST" {
				rep[8] = 1
				rep[9] = m.xtestOpcode
			}
			_, _ = conn.Write(rep[:])

		case x11OpcodeGetKeyboardMapping:
			firstKC := reqBody[0]
			count := int(reqBody[1])
			per := 2
			extra := make([]byte, count*per*4)
			for i := 0; i < count; i++ {
				kc := uint8(int(firstKC) + i)
				syms := m.keymap[kc]
				binary.LittleEndian.PutUint32(extra[i*per*4:i*per*4+4], syms[0])
				binary.LittleEndian.PutUint32(extra[i*per*4+4:i*per*4+8], syms[1])
			}
			var rep [32]byte
			rep[0] = 1
			rep[1] = uint8(per)
			binary.LittleEndian.PutUint16(rep[2:4], seq)
			binary.LittleEndian.PutUint32(rep[4:8], uint32(len(extra)/4))
			_, _ = conn.Write(rep[:])
			_, _ = conn.Write(extra)

		case x11OpcodeGetGeometry:
			if m.sendMappingN {
				// Emit an unsolicited 32-byte MappingNotify event (type 34) first to verify skipping.
				var ev [32]byte
				ev[0] = 34
				_, _ = conn.Write(ev[:])
			}
			var rep [32]byte
			rep[0] = 1
			rep[1] = 24
			binary.LittleEndian.PutUint16(rep[2:4], seq)
			binary.LittleEndian.PutUint32(rep[8:12], m.rootWindow)
			binary.LittleEndian.PutUint16(rep[16:18], m.width)
			binary.LittleEndian.PutUint16(rep[18:20], m.height)
			_, _ = conn.Write(rep[:])

		case x11OpcodeGetInputFocus:
			var rep [32]byte
			rep[0] = 1
			binary.LittleEndian.PutUint16(rep[2:4], seq)
			binary.LittleEndian.PutUint32(rep[8:12], m.rootWindow)
			_, _ = conn.Write(rep[:])

		case m.xtestOpcode:
			// reqHdr[1] == xtestMinorFakeInput (2)
			ev := recordedFakeInput{
				eventType: reqBody[0],
				detail:    reqBody[1],
				root:      binary.LittleEndian.Uint32(reqBody[8:12]),
				rootX:     int16(binary.LittleEndian.Uint16(reqBody[20:22])),
				rootY:     int16(binary.LittleEndian.Uint16(reqBody[22:24])),
			}
			m.mu.Lock()
			m.recorded = append(m.recorded, ev)
			m.mu.Unlock()
		}
	}
}

func (m *mockX11Server) takeRecorded() []recordedFakeInput {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]recordedFakeInput(nil), m.recorded...)
	m.recorded = nil
	return out
}

func TestX11SessionEndToEndInjectionAndGeometry(t *testing.T) {
	t.Parallel()
	cookie := []byte("0123456789abcdef")
	srv := &mockX11Server{
		wantCookie:   cookie,
		xtestOpcode:  132,
		rootWindow:   0x00000240,
		width:        1920,
		height:       1080,
		minKeycode:   8,
		maxKeycode:   64,
		sendMappingN: true,
		keymap: map[uint8][2]uint32{
			10: {'1', '!'},
			31: {'i', 'I'},
			36: {xkReturn, 0},
			37: {xkControlL, 0},
			43: {'h', 0}, // col1=0 tests automatic lowercase->uppercase Shift inference
			50: {xkShiftL, 0},
			54: {'c', 'C'},
			55: {'v', 'V'},
		},
	}

	cConn, sConn := net.Pipe()
	go srv.serve(sConn)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sess, err := newX11Session(ctx, cConn, xauthProtoName, cookie, 0)
	if err != nil {
		t.Fatalf("newX11Session failed: %v", err)
	}
	defer sess.Close()

	// 1. Dimensions via GetGeometry (skipping unsolicited MappingNotify).
	w, h, err := sess.Dimensions(ctx)
	if err != nil || w != 1920 || h != 1080 {
		t.Fatalf("Dimensions = (%d, %d, %v), want (1920, 1080, nil)", w, h, err)
	}

	// 2. Drag sequence: down -> move -> up.
	x1, y1 := 100.4, 200.6
	x2, y2 := 350.0, 420.0
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "down", X: &x1, Y: &y1, Button: "left"}); err != nil {
		t.Fatalf("down failed: %v", err)
	}
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "move", X: &x2, Y: &y2}); err != nil {
		t.Fatalf("move failed: %v", err)
	}
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "up", X: &x2, Y: &y2, Button: "left"}); err != nil {
		t.Fatalf("up failed: %v", err)
	}
	got := srv.takeRecorded()
	wantDrag := []recordedFakeInput{
		{eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 100, rootY: 201},
		{eventType: x11EventButtonPress, detail: 1},
		{eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 350, rootY: 420},
		{eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 350, rootY: 420},
		{eventType: x11EventButtonRelease, detail: 1},
	}
	if len(got) != len(wantDrag) {
		t.Fatalf("drag events count=%d, want %d: %+v", len(got), len(wantDrag), got)
	}
	for i := range wantDrag {
		if got[i] != wantDrag[i] {
			t.Fatalf("drag event[%d] = %+v, want %+v", i, got[i], wantDrag[i])
		}
	}

	// 3. Scroll down (positive DY -> button 5) and scroll up (negative DY -> button 4).
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "wheel", DY: 80}); err != nil {
		t.Fatalf("wheel down failed: %v", err)
	}
	got = srv.takeRecorded()
	if len(got) != 4 || got[0].eventType != x11EventButtonPress || got[0].detail != 5 || got[3].eventType != x11EventButtonRelease || got[3].detail != 5 {
		t.Fatalf("unexpected wheel down events: %+v", got)
	}

	// 4. Implicit-modifier keydown/keyup (macOS style: keydown(c, ctrl:true) without separate Control down).
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "c", Code: "KeyC", Ctrl: true}); err != nil {
		t.Fatalf("keydown ctrl+c failed: %v", err)
	}
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "c", Code: "KeyC", Ctrl: true}); err != nil {
		t.Fatalf("keyup ctrl+c failed: %v", err)
	}
	got = srv.takeRecorded()
	wantImplicit := []recordedFakeInput{
		{eventType: x11EventKeyPress, detail: 37},   // Control_L
		{eventType: x11EventKeyPress, detail: 54},   // c
		{eventType: x11EventKeyRelease, detail: 54}, // c
		{eventType: x11EventKeyRelease, detail: 37}, // Control_L
	}
	if len(got) != len(wantImplicit) {
		t.Fatalf("implicit ctrl+c len=%d, want %d: %+v", len(got), len(wantImplicit), got)
	}
	for i := range wantImplicit {
		if got[i] != wantImplicit[i] {
			t.Fatalf("implicit ctrl+c[%d] = %+v, want %+v", i, got[i], wantImplicit[i])
		}
	}

	// 5. Explicit-modifier keydown/keyup (Web style: Control stays held until explicit Control keyup).
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "Control"})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "c", Ctrl: true})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "c", Ctrl: true})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "Control"})
	got = srv.takeRecorded()
	if len(got) != len(wantImplicit) {
		t.Fatalf("explicit ctrl+c len=%d, want %d: %+v", len(got), len(wantImplicit), got)
	}
	for i := range wantImplicit {
		if got[i] != wantImplicit[i] {
			t.Fatalf("explicit ctrl+c[%d] = %+v, want %+v", i, got[i], wantImplicit[i])
		}
	}

	// 6. ASCII text typing ("Hi!") uses Shift for 'H' (inferred) and '!' (col1), no Shift for 'i'.
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "text", Text: "Hi!"}); err != nil {
		t.Fatalf("ASCII text failed: %v", err)
	}
	got = srv.takeRecorded()
	wantText := []recordedFakeInput{
		{eventType: x11EventKeyPress, detail: 50},   // Shift_L
		{eventType: x11EventKeyPress, detail: 43},   // h -> H
		{eventType: x11EventKeyRelease, detail: 43}, // h
		{eventType: x11EventKeyRelease, detail: 50}, // Shift_L
		{eventType: x11EventKeyPress, detail: 31},   // i
		{eventType: x11EventKeyRelease, detail: 31}, // i
		{eventType: x11EventKeyPress, detail: 50},   // Shift_L
		{eventType: x11EventKeyPress, detail: 10},   // 1 -> !
		{eventType: x11EventKeyRelease, detail: 10}, // 1
		{eventType: x11EventKeyRelease, detail: 50}, // Shift_L
	}
	if len(got) != len(wantText) {
		t.Fatalf("ASCII text len=%d, want %d: %+v", len(got), len(wantText), got)
	}
	for i := range wantText {
		if got[i] != wantText[i] {
			t.Fatalf("ASCII text[%d] = %+v, want %+v", i, got[i], wantText[i])
		}
	}

	// 7. Non-ASCII text signals clipboard paste fallback without typing partial chars.
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "text", Text: "hi\u4f60\u597d"}); !errors.Is(err, errX11NeedsClipboard) {
		t.Fatalf("expected errX11NeedsClipboard for non-ASCII text, got %v", err)
	}
	if extra := srv.takeRecorded(); len(extra) != 0 {
		t.Fatalf("non-ASCII text should not emit partial keystrokes, got %+v", extra)
	}
}
