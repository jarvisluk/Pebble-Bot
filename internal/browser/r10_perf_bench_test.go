package browser

import (
	"testing"
)

func BenchmarkR10FormatAXTree500Nodes(b *testing.B) {
	nodes := makeBenchAXTree(500)
	opts := SnapshotOptions{MaxNodes: 250}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tree, refs := formatAXTree(nodes, "Pebble Dashboard", "https://example.com/app", opts)
		if len(tree) == 0 || len(refs) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR10TruncateStrASCII(b *testing.B) {
	short := "Submit Order Button"
	long := "This is a very long accessibility label that exceeds one hundred and twenty characters and therefore requires clean UTF-8 truncation at the boundary"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if truncateStr(short, 120) == "" || truncateStr(long, 120) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR10ParseCDPKeyCombo(b *testing.B) {
	combos := []string{"Cmd+Shift+K", "Ctrl+Alt+Enter", "Escape", "Meta+a", "Shift+Tab"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k, _, _, _, _ := parseCDPKeyCombo(combos[i%len(combos)])
		if k == "" {
			b.Fatal("empty key")
		}
	}
}

func TestR10TruncateStrAndKeyComboParity(t *testing.T) {
	t.Parallel()
	if got := truncateStr("hello", 10); got != "hello" {
		t.Fatalf("truncateStr short = %q", got)
	}
	if got := truncateStr("abcdef", 4); got != "abc…" {
		t.Fatalf("truncateStr ascii = %q, want %q", got, "abc…")
	}
	if got := truncateStr("你好世界测试", 4); got != "你好世…" {
		t.Fatalf("truncateStr utf8 = %q, want %q", got, "你好世…")
	}
	if got := truncateStr("你好世界", 4); got != "你好世界" {
		t.Fatalf("truncateStr utf8 exact = %q", got)
	}

	k, code, vk, mods, txt := parseCDPKeyCombo("Cmd+Shift+k")
	if k != "k" || code != "KeyK" || vk != 'K' || mods != (4|8) || txt != "k" {
		t.Fatalf("parseCDPKeyCombo(Cmd+Shift+k) = (%q,%q,%d,%d,%q)", k, code, vk, mods, txt)
	}
	k, code, vk, mods, txt = parseCDPKeyCombo("Ctrl+Alt+Enter")
	if k != "Enter" || code != "Enter" || vk != 13 || mods != (2|1) || txt != "\r" {
		t.Fatalf("parseCDPKeyCombo(Ctrl+Alt+Enter) = (%q,%q,%d,%d,%q)", k, code, vk, mods, txt)
	}
	k, code, vk, mods, txt = parseCDPKeyCombo("5")
	if k != "5" || code != "Digit5" || vk != '5' || mods != 0 || txt != "5" {
		t.Fatalf("parseCDPKeyCombo(5) = (%q,%q,%d,%d,%q)", k, code, vk, mods, txt)
	}
}
