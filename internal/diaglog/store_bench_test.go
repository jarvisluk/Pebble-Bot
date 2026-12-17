package diaglog

import (
	"path/filepath"
	"testing"
)

func BenchmarkDiagLogAppend_Single(b *testing.B) {
	dir := b.TempDir()
	st := NewStore(filepath.Join(dir, "debug-logs.jsonl"), DefaultCapacity)
	defer st.Close()
	// Pre-fill to DefaultCapacity so ring eviction is exercised on every iteration.
	seed := Entry{
		Level:      "info",
		Source:     "hub",
		SourceID:   "host-1",
		SourceName: "HostOne",
		Category:   "turn_perf",
		Message:    "completed turn stream with cached prompt prefix",
		Fields: map[string]string{
			"sessionKey":  "sess-123456",
			"inputTokens": "4096",
			"ttftMs":      "185",
			"totalMs":     "1240",
		},
	}
	for i := 0; i < DefaultCapacity; i++ {
		st.Append(seed)
	}
	st.Flush()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.Append(seed)
	}
	b.StopTimer()
	st.Flush()
}

func BenchmarkDiagLogAppend_Parallel(b *testing.B) {
	dir := b.TempDir()
	st := NewStore(filepath.Join(dir, "debug-logs.jsonl"), DefaultCapacity)
	defer st.Close()
	seed := Entry{
		Level:      "info",
		Source:     "hub",
		SourceID:   "host-1",
		SourceName: "HostOne",
		Category:   "turn_perf",
		Message:    "completed turn stream with cached prompt prefix",
		Fields: map[string]string{
			"sessionKey":  "sess-123456",
			"inputTokens": "4096",
			"ttftMs":      "185",
			"totalMs":     "1240",
		},
	}
	for i := 0; i < DefaultCapacity; i++ {
		st.Append(seed)
	}
	st.Flush()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			st.Append(seed)
		}
	})
	b.StopTimer()
	st.Flush()
}
