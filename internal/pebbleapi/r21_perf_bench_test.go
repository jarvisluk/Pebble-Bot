package pebbleapi

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR21_ReadLegacyMCPConfigs_Hit(b *testing.B) {
	dir := b.TempDir()
	raw := `{"mcp":{"servers":{"pebble":{"command":["pebble","mcp","--hub-url","http://127.0.0.1:9999","--bot-id","bot-1"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_test123"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(raw), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		opt, ok := readLegacyMCPConfigs(dir)
		if !ok || opt.BotID != "bot-1" {
			b.Fatalf("unexpected result: ok=%v opt=%+v", ok, opt)
		}
	}
}

func TestR21_ReadLegacyMCPConfigsCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	if _, ok := readLegacyMCPConfigs(dir); ok {
		t.Fatal("expected miss on empty dir")
	}
	p := filepath.Join(dir, "opencode.json")
	raw1 := `{"mcp":{"servers":{"pebble":{"command":["pebble","mcp","--hub-url","http://127.0.0.1:9999","--bot-id","bot-1"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_1"}}}}}`
	if err := os.WriteFile(p, []byte(raw1), 0o600); err != nil {
		t.Fatal(err)
	}
	opt1, ok := readLegacyMCPConfigs(dir)
	if !ok || opt1.BotID != "bot-1" || opt1.Token != "pbl_s_1" {
		t.Fatalf("unexpected opt1: ok=%v %+v", ok, opt1)
	}
	// Update file with different content & size so cache must invalidate.
	raw2 := `{"mcp":{"servers":{"pebble":{"command":["pebble","mcp","--hub-url","http://127.0.0.1:8888","--bot-id","bot-two"],"environment":{"PEBBLE_API_TOKEN":"pbl_s_222"}}}}}`
	if err := os.WriteFile(p, []byte(raw2), 0o600); err != nil {
		t.Fatal(err)
	}
	opt2, ok := readLegacyMCPConfigs(dir)
	if !ok || opt2.BotID != "bot-two" || opt2.Token != "pbl_s_222" {
		t.Fatalf("cache did not invalidate on update: ok=%v %+v", ok, opt2)
	}
	// Remove file so cache must invalidate to miss.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := readLegacyMCPConfigs(dir); ok {
		t.Fatal("cache did not invalidate on remove")
	}
}
