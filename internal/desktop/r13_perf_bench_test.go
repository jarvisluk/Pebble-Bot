package desktop

import (
	"bytes"
	"testing"
)

func TestR13InputHelpersAndEmuPrev(t *testing.T) {
	if k, c := normalizeWebKey("K"); k != "k" || c != "KeyK" {
		t.Fatalf("normalizeWebKey(K) = (%q, %q)", k, c)
	}
	if k, c := normalizeWebKey("5"); k != "5" || c != "Digit5" {
		t.Fatalf("normalizeWebKey(5) = (%q, %q)", k, c)
	}
	if k, c := normalizeWebKey(" "); k != " " || c != "Space" {
		t.Fatalf("normalizeWebKey(space) = (%q, %q)", k, c)
	}
	if k, c := normalizeWebKey("PageDown"); k != "PageDown" || c != "PageDown" {
		t.Fatalf("normalizeWebKey(PageDown) = (%q, %q)", k, c)
	}
	parts, main1, mods1 := parseKeyCombo("Cmd+Shift+K")
	main2, mods2 := parseKeyComboMain("Cmd+Shift+K")
	if len(parts) != 3 || main1 != "K" || main2 != "K" || mods1 != mods2 || !mods1.Meta || !mods1.Shift {
		t.Fatalf("parseKeyCombo mismatch: parts=%v main1=%q main2=%q mods1=%+v mods2=%+v", parts, main1, main2, mods1, mods2)
	}
	clean := []byte{0x01, 0x02, 0x00, 0x00, 0x04}
	if !bytes.Equal(removeEmulationPrevention(clean), clean) {
		t.Fatal("clean emulation prevention mismatch")
	}
	dirty := []byte{0x00, 0x00, 0x03, 0x01, 0xAA, 0x00, 0x00, 0x03, 0x00}
	want := []byte{0x00, 0x00, 0x01, 0xAA, 0x00, 0x00, 0x00}
	if got := removeEmulationPrevention(dirty); !bytes.Equal(got, want) {
		t.Fatalf("dirty emulation prevention got=%x want=%x", got, want)
	}
}

func BenchmarkR13AnnexBSplitterPush(b *testing.B) {
	// Construct a realistic 64KB Annex-B access unit (SPS + PPS + IDR + P-frame)
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9, 0x40, 0x78, 0x02, 0x27, 0xE5, 0xC0, 0x44, 0x00, 0x00, 0x03, 0x00, 0x04}
	pps := []byte{0x68, 0xEB, 0xE3, 0xCB, 0x22, 0xC0}
	idr := make([]byte, 32*1024)
	idr[0] = 0x65
	idr[1] = 0x88
	for i := 2; i < len(idr); i++ {
		idr[i] = byte((i*31 + 7) | 1)
	}
	pframe := make([]byte, 32*1024)
	pframe[0] = 0x41
	pframe[1] = 0x9A
	for i := 2; i < len(pframe); i++ {
		pframe[i] = byte((i*17 + 13) | 1)
	}

	var stream []byte
	stream = append(stream, 0, 0, 0, 1)
	stream = append(stream, sps...)
	stream = append(stream, 0, 0, 0, 1)
	stream = append(stream, pps...)
	stream = append(stream, 0, 0, 0, 1)
	stream = append(stream, idr...)
	stream = append(stream, 0, 0, 0, 1)
	stream = append(stream, pframe...)
	stream = append(stream, 0, 0, 0, 1, 0x09, 0x10) // AUD to flush

	var sp AnnexBSplitter
	emit := func(c H264Chunk) error {
		return nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sp.Push(stream, emit); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR13RemoveEmulationPreventionClean(b *testing.B) {
	nal := make([]byte, 128)
	for i := range nal {
		nal[i] = byte((i*13 + 5) | 1)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := removeEmulationPrevention(nal)
		if len(out) != len(nal) {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkR13NormalizeWebKey(b *testing.B) {
	keys := []string{"a", "K", "5", "Enter", "ArrowUp", "Escape", "space"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k, c := normalizeWebKey(keys[i%len(keys)])
		if k == "" || c == "" {
			b.Fatal("empty key")
		}
	}
}

func BenchmarkR13ParseKeyCombo(b *testing.B) {
	combos := []string{"Cmd+Shift+K", "Ctrl+Alt+Delete", "Meta+c"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, mainKey, _ := parseKeyCombo(combos[i%len(combos)])
		if mainKey == "" {
			b.Fatal("empty mainKey")
		}
	}
}

func BenchmarkR13ToBotHostEventsMoveAndShortcut(b *testing.B) {
	x, y := 640.0, 360.0
	moveEv := UnifiedInput{Kind: "move", X: &x, Y: &y}
	keyEv := UnifiedInput{Kind: "shortcut", Key: "Cmd+Shift+K"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			evts, ok := toBotHostEvents(moveEv)
			if !ok || len(evts) == 0 {
				b.Fatal("move failed")
			}
		} else {
			evts, ok := toBotHostEvents(keyEv)
			if !ok || len(evts) != 2 {
				b.Fatal("shortcut failed")
			}
		}
	}
}

func BenchmarkR13CoordinatorScreenStateParallel(b *testing.B) {
	c := NewCoordinator(nil, nil)
	c.BeginAITask("local", "bot-1", "Bot 1", "task-1", "host-1")
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			st := c.ScreenState("local")
			if st.Owner != OwnerAI {
				b.Fatal("unexpected owner")
			}
			if err := c.AllowManualInput("local", "client-1"); err != nil {
				b.Fatal(err)
			}
		}
	})
}
