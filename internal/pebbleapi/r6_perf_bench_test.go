package pebbleapi

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkR6IsLongRunningEndpoint(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if isLongRunningEndpoint("GET", "/api/messages?botId=alpha&limit=200&cursor=999") {
			b.Fatal("expected false")
		}
	}
}

func BenchmarkR6ReadLocalExternalAgentToken(b *testing.B) {
	home := b.TempDir()
	b.Setenv("HOME", home)
	dir := filepath.Join(home, ".pebble")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-vault.token"), []byte("tok_secret_external_agent_12345\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tok := readLocalExternalAgentToken()
		if tok != "tok_secret_external_agent_12345" {
			b.Fatalf("unexpected token: %q", tok)
		}
	}
}
