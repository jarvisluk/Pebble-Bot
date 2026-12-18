package hub

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR14_ParseRippleMentions_NoMention(b *testing.B) {
	body := "Finished refactoring the HTTP handler and all unit tests pass cleanly with zero warnings."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := parseRippleMentions(body, nil)
		if len(got) != 0 {
			b.Fatalf("unexpected %v", got)
		}
	}
}

func BenchmarkR14_ParseRippleMentions_WithMentions(b *testing.B) {
	body := "Hey @alice and @bob-2, please review `foo@bar.com` and ping @charlie_3 when ready!"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := parseRippleMentions(body, nil)
		if len(got) != 3 {
			b.Fatalf("unexpected %v", got)
		}
	}
}

func BenchmarkR14_ValidateRippleAlias(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := validateRippleAlias("worker_01"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14_ResolveMediaFile(b *testing.B) {
	dir := b.TempDir()
	id := "med_1734567890123_deadbeef.png"
	if err := os.WriteFile(filepath.Join(dir, id), []byte("pngdata"), 0o644); err != nil {
		b.Fatal(err)
	}
	h := &Hub{mediaDir: dir}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := h.ResolveMediaFile(id); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR14_ResolveMediaFile_InvalidID(b *testing.B) {
	h := &Hub{mediaDir: b.TempDir()}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := h.ResolveMediaFile("../etc/passwd"); err == nil {
			b.Fatal("expected error")
		}
	}
}

func BenchmarkR14_ParseMsgCommands_PlainText(b *testing.B) {
	input := "Please review the pull request and check if all tests pass."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := parseRippleCmd(input); ok {
			b.Fatal("unexpected ripple")
		}
		if _, _, ok := parseAskCmd(input); ok {
			b.Fatal("unexpected ask")
		}
		if _, _, ok := parseMentionBot(input); ok {
			b.Fatal("unexpected mention")
		}
	}
}

func TestR14_ZeroRegexParsersParity(t *testing.T) {
	if goal, ok := parseRippleCmd("/ripple   ship perf fixes\nnow"); !ok || goal != "ship perf fixes\nnow" {
		t.Fatalf("parseRippleCmd failed: %q %v", goal, ok)
	}
	if _, ok := parseRippleCmd("/ripple   "); ok {
		t.Fatal("empty ripple should not match")
	}
	if id, msg, ok := parseAskCmd("/ask bot_1 hello\nworld"); !ok || id != "bot_1" || msg != "hello\nworld" {
		t.Fatalf("parseAskCmd failed: %q %q %v", id, msg, ok)
	}
	if id, msg, ok := parseMentionBot("@agent.v2 check this"); !ok || id != "agent.v2" || msg != "check this" {
		t.Fatalf("parseMentionBot failed: %q %q %v", id, msg, ok)
	}
	if !isValidMediaID("med_1734567890123_deadbeef.png") || isValidMediaID("../med_1_ab.png") || isValidMediaID("med_1_GG.png") {
		t.Fatal("isValidMediaID mismatch")
	}
	if !isSafeFileExt(".png") || isSafeFileExt(".PNG") || isSafeFileExt(".toolongextension123") {
		t.Fatal("isSafeFileExt mismatch")
	}
	if got, ok := extractPebbleCompactTag("prefix <pebble_compact_summary>  {\"topic\":\"a\"}  </pebble_compact_summary> suffix"); !ok || got != `{"topic":"a"}` {
		t.Fatalf("extractPebbleCompactTag failed: %q %v", got, ok)
	}
}
