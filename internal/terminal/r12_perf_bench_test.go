package terminal

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkR12_RedactSecrets_PrivateKey(b *testing.B) {
	keyBlock := "prefix log line\n" +
		"-----BEGIN RSA PRIVATE KEY-----\n" +
		strings.Repeat("MIIEpAIBAAKCAQEA7V5k9s8d7f6g5h4j3k2l1m0n9b8v7c6x5z4a3s2d1f0g\n", 16) +
		"-----END RSA PRIVATE KEY-----\n" +
		"suffix log line with normal output\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RedactSecrets(keyBlock)
	}
}

func BenchmarkR12_Manager_ListAndFindReusable(b *testing.B) {
	m := &Manager{
		sessions:  make(map[string]*Session, 16),
		maxPerBot: 32,
	}
	now := time.Now().UTC()
	for i := 0; i < 16; i++ {
		id := fmt.Sprintf("term_%02d", i)
		m.sessions[id] = &Session{
			id:             id,
			botID:          "bot-1",
			taskID:         "task-1",
			target:         "local",
			status:         StatusRunning,
			createdAt:      now.Add(-time.Duration(16-i) * time.Second),
			createdAtStr:   now.Add(-time.Duration(16-i) * time.Second).Format(time.RFC3339),
			lastActivityAt: now.Add(-time.Duration(16-i) * time.Second),
			replay:         newByteRing(1024),
			transcript:     newByteRing(1024),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.List("bot-1")
		_, _ = m.FindReusable("bot-1", "task-1", "local")
	}
}
