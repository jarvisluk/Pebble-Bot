package browser

import (
	"testing"
)

func BenchmarkR12_SessionFilePath_Sanitize(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = sessionFilePath("/tmp/pebble-browser", "my session/tab:1@work")
	}
}
