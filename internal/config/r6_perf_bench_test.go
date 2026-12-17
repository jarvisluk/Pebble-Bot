package config

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR6ReadAPIToken(b *testing.B) {
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	raw := `{"http":{"apiToken":"tok_bench_1234567890"},"bots":[{"id":"alpha","name":"Alpha","harness":"claude","model":"sonnet"}]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tok := ReadAPIToken(cfgPath)
		if tok != "tok_bench_1234567890" {
			b.Fatalf("unexpected token: %q", tok)
		}
	}
}

func BenchmarkR6HasDesktopModel(b *testing.B) {
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	raw := `{"desktopModel":"openai/gpt-5.4","bots":[]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !HasDesktopModel(cfgPath) {
			b.Fatal("expected true")
		}
	}
}

func BenchmarkR6PebbleSetupSkillText(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s := PebbleSetupSkillText()
		if len(s) == 0 {
			b.Fatal("empty skill text")
		}
	}
}

func TestR6RawTokenDocCacheInvalidation(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"tok_one"},"desktopModel":"openai/gpt-5.4"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadAPIToken(cfgPath); got != "tok_one" {
		t.Fatalf("got %q want tok_one", got)
	}
	if !HasDesktopModel(cfgPath) {
		t.Fatal("expected HasDesktopModel=true")
	}
	if err := os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"tok_two_updated"},"desktopModel":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadAPIToken(cfgPath); got != "tok_two_updated" {
		t.Fatalf("got %q want tok_two_updated", got)
	}
	if HasDesktopModel(cfgPath) {
		t.Fatal("expected HasDesktopModel=false after update")
	}
}
