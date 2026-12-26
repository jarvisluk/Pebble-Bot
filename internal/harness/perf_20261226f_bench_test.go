package harness

import "testing"

func BenchmarkProbeLegacyStreamJSON_NonEvent(b *testing.B) {
	line := []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := probeLegacyStreamJSON(line); err != nil {
			b.Fatalf("unexpected error: %v", err)
		}
	}
}

func BenchmarkProbeLegacyStreamJSON_Event(b *testing.B) {
	line := []byte(`{"event":"turn_started","sessionId":"s-123"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := probeLegacyStreamJSON(line); err == nil {
			b.Fatalf("expected legacy stream json error")
		}
	}
}
