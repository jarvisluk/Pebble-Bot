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
		in, net, addr, num string
		screen             int
		wantErr            bool
	}{{in: ":0", net: "unix", addr: "/tmp/.X11-unix/X0", num: "0", screen: 0}, {in: ":0.1", net: "unix", addr: "/tmp/.X11-unix/X0", num: "0", screen: 1}, {in: "unix/:42", net: "unix", addr: "/tmp/.X11-unix/X42", num: "42", screen: 0}, {in: "localhost:10.0", net: "tcp", addr: "localhost:6010", num: "10", screen: 0}, {in: "/tmp/.X11-unix/X7", net: "unix", addr: "/tmp/.X11-unix/X7", num: "7", screen: 0}, {in: "", wantErr: true}, {in: "invalid", wantErr: true}, {in: ":abc", wantErr: true}}
	for _, tc := range cases {
		got, err := parseX11Display(tc.in)
		if tc.wantErr {
			tbLazyF(t, err == nil, "parseX11Display(%q) expected error, got %+v", func() []any { return []any{tc.in, got} })
			continue
		}
		tbLazyF(t, err != nil, "parseX11Display(%q) unexpected error: %v", func() []any { return []any{tc.in, err} })
		tbFailIf(t, got.Network != tc.net || got.Address != tc.addr || got.DisplayNum != tc.num || got.ScreenNum != tc.screen, "parseX11Display(%q) = %+v, want (%s, %s, %s, %d)", tc.in, got, tc.net, tc.addr, tc.num, tc.screen)
	}
}
func TestXAuthorityRoundTrip(t *testing.T) {
	t.Parallel()
	cookie0, cookie99 := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, []byte{16, 15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1}
	raw := append(encodeXAuthority("ubuntu-box", ":0", cookie0), encodeXAuthority("ubuntu-box", ":99", cookie99)...)
	entries := parseXAuthorityEntries(raw)
	tbFailIf(t, len(entries) != 4, "expected 4 xauth entries, got %d", len(entries))
	proto, got0 := selectXAuthorityCookie(entries, "ubuntu-box", "0")
	tbFailIf(t, proto != xauthProtoName || !bytes.Equal(got0, cookie0), "display 0 cookie mismatch: proto=%q cookie=%x", proto, got0)
	proto99, got99 := selectXAuthorityCookie(entries, "other-host", ":99.0")
	tbFailIf(t, proto99 != xauthProtoName || !bytes.Equal(got99, cookie99), "display 99 wild cookie mismatch: proto=%q cookie=%x", proto99, got99)
	if _, gotMissing := selectXAuthorityCookie(entries, "ubuntu-box", "5"); len(gotMissing) != 0 {
		t.Fatalf("expected empty cookie for unrelated display :5, got %x", gotMissing)
	}
}

type recordedFakeInput struct {
	eventType, detail uint8
	root              uint32
	rootX, rootY      int16
}
type mockX11Server struct {
	mu                     sync.Mutex
	wantCookie             []byte
	xtestOpcode            uint8
	rootWindow             uint32
	width, height          uint16
	minKeycode, maxKeycode uint8
	keymap                 map[uint8][2]uint32
	sendMappingN           bool
	recorded               []recordedFakeInput
}

func (m *mockX11Server) serve(conn net.Conn) {
	defer conn.Close()
	var hdr [12]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return
	}
	nameLen, dataLen := int(binary.LittleEndian.Uint16(hdr[6:8])), int(binary.LittleEndian.Uint16(hdr[8:10]))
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
	vendor := "mock"
	body := make([]byte, 32+len(vendor)+40)
	binary.LittleEndian.PutUint16(body[16:18], uint16(len(vendor)))
	body[20], body[21], body[26], body[27] = 1, 0, m.minKeycode, m.maxKeycode
	copy(body[32:], vendor)
	scOff := 32 + len(vendor)
	binary.LittleEndian.PutUint32(body[scOff:scOff+4], m.rootWindow)
	binary.LittleEndian.PutUint16(body[scOff+20:scOff+22], m.width)
	binary.LittleEndian.PutUint16(body[scOff+22:scOff+24], m.height)
	body[scOff+39] = 0
	var setupReplyHdr [8]byte
	setupReplyHdr[0] = 1
	binary.LittleEndian.PutUint16(setupReplyHdr[2:4], 11)
	binary.LittleEndian.PutUint16(setupReplyHdr[6:8], uint16(len(body)/4))
	if _, err := conn.Write(setupReplyHdr[:]); err != nil {
		return
	}
	if _, err := conn.Write(body); err != nil {
		return
	}
	var seq uint16
	for {
		var reqHdr [4]byte
		if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
			return
		}
		seq++
		opcode, reqWords := reqHdr[0], int(binary.LittleEndian.Uint16(reqHdr[2:4]))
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
				rep[8], rep[9] = 1, m.xtestOpcode
			}
			_, _ = conn.Write(rep[:])
		case x11OpcodeGetKeyboardMapping:
			firstKC, count, per := reqBody[0], int(reqBody[1]), 2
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
				var ev [32]byte
				ev[0] = 34
				_, _ = conn.Write(ev[:])
			}
			var rep [32]byte
			rep[0], rep[1] = 1, 24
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
			ev := recordedFakeInput{eventType: reqBody[0], detail: reqBody[1], root: binary.LittleEndian.Uint32(reqBody[8:12]), rootX: int16(binary.LittleEndian.Uint16(reqBody[20:22])), rootY: int16(binary.LittleEndian.Uint16(reqBody[22:24]))}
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
	srv := &mockX11Server{wantCookie: cookie, xtestOpcode: 132, rootWindow: 0x00000240, width: 1920, height: 1080, minKeycode: 8, maxKeycode: 64, sendMappingN: true, keymap: map[uint8][2]uint32{10: {'1', '!'}, 31: {'i', 'I'}, 36: {xkReturn, 0}, 37: {xkControlL, 0}, 43: {'h', 0}, 50: {xkShiftL, 0}, 54: {'c', 'C'}, 55: {'v', 'V'}}}
	cConn, sConn := net.Pipe()
	go srv.serve(sConn)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sess, err := newX11Session(ctx, cConn, xauthProtoName, cookie, 0)
	tbFailIf(t, err != nil, "newX11Session failed: %v", err)
	defer sess.Close()
	w, h, err := sess.Dimensions(ctx)
	tbFailIf(t, err != nil || w != 1920 || h != 1080, "Dimensions = (%d, %d, %v), want (1920, 1080, nil)", w, h, err)
	x1, y1, x2, y2 := 100.4, 200.6, 350.0, 420.0
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "down", X: &x1, Y: &y1, Button: "left"}), "down failed: %v")
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "move", X: &x2, Y: &y2}), "move failed: %v")
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "up", X: &x2, Y: &y2, Button: "left"}), "up failed: %v")
	got, wantDrag := srv.takeRecorded(), []recordedFakeInput{{eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 100, rootY: 201}, {eventType: x11EventButtonPress, detail: 1}, {eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 350, rootY: 420}, {eventType: x11EventMotionNotify, detail: 0, root: 0x240, rootX: 350, rootY: 420}, {eventType: x11EventButtonRelease, detail: 1}}
	tbFailIf(t, len(got) != len(wantDrag), "drag events count=%d, want %d: %+v", len(got), len(wantDrag), got)
	for i := range wantDrag {
		tbFailIf(t, got[i] != wantDrag[i], "drag event[%d] = %+v, want %+v", i, got[i], wantDrag[i])
	}
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "wheel", DY: 80}), "wheel down failed: %v")
	got = srv.takeRecorded()
	tbFailIf(t, len(got) != 4 || got[0].eventType != x11EventButtonPress || got[0].detail != 5 || got[3].eventType != x11EventButtonRelease || got[3].detail != 5, "unexpected wheel down events: %+v", got)
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "c", Code: "KeyC", Ctrl: true}), "keydown ctrl+c failed: %v")
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "c", Code: "KeyC", Ctrl: true}), "keyup ctrl+c failed: %v")
	got = srv.takeRecorded()
	wantImplicit := []recordedFakeInput{{eventType: x11EventKeyPress, detail: 37}, {eventType: x11EventKeyPress, detail: 54}, {eventType: x11EventKeyRelease, detail: 54}, {eventType: x11EventKeyRelease, detail: 37}}
	tbFailIf(t, len(got) != len(wantImplicit), "implicit ctrl+c len=%d, want %d: %+v", len(got), len(wantImplicit), got)
	for i := range wantImplicit {
		tbFailIf(t, got[i] != wantImplicit[i], "implicit ctrl+c[%d] = %+v, want %+v", i, got[i], wantImplicit[i])
	}
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "Control"})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keydown", Key: "c", Ctrl: true})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "c", Ctrl: true})
	_ = sess.InjectInput(ctx, UnifiedInput{Kind: "keyup", Key: "Control"})
	got = srv.takeRecorded()
	tbFailIf(t, len(got) != len(wantImplicit), "explicit ctrl+c len=%d, want %d: %+v", len(got), len(wantImplicit), got)
	for i := range wantImplicit {
		tbFailIf(t, got[i] != wantImplicit[i], "explicit ctrl+c[%d] = %+v, want %+v", i, got[i], wantImplicit[i])
	}
	tbMustf(t, sess.InjectInput(ctx, UnifiedInput{Kind: "text", Text: "Hi!"}), "ASCII text failed: %v")
	got = srv.takeRecorded()
	wantText := []recordedFakeInput{{eventType: x11EventKeyPress, detail: 50}, {eventType: x11EventKeyPress, detail: 43}, {eventType: x11EventKeyRelease, detail: 43}, {eventType: x11EventKeyRelease, detail: 50}, {eventType: x11EventKeyPress, detail: 31}, {eventType: x11EventKeyRelease, detail: 31}, {eventType: x11EventKeyPress, detail: 50}, {eventType: x11EventKeyPress, detail: 10}, {eventType: x11EventKeyRelease, detail: 10}, {eventType: x11EventKeyRelease, detail: 50}}
	tbFailIf(t, len(got) != len(wantText), "ASCII text len=%d, want %d: %+v", len(got), len(wantText), got)
	for i := range wantText {
		tbFailIf(t, got[i] != wantText[i], "ASCII text[%d] = %+v, want %+v", i, got[i], wantText[i])
	}
	if err := sess.InjectInput(ctx, UnifiedInput{Kind: "text", Text: "hi\u4f60\u597d"}); !errors.Is(err, errX11NeedsClipboard) {
		t.Fatalf("expected errX11NeedsClipboard for non-ASCII text, got %v", err)
	}
	if extra := srv.takeRecorded(); len(extra) != 0 {
		t.Fatalf("non-ASCII text should not emit partial keystrokes, got %+v", extra)
	}
}
