package channel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkPerf20261229cAcceptsGzip(b *testing.B) {
	headers := []string{
		"gzip, deflate, br",
		"gzip, deflate, br, zstd",
		"br, gzip;q=0.9, *;q=0.1",
		"gzip;q=0, br",
		"deflate, br",
	}
	var sink bool
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = acceptsGzip(headers[i%len(headers)])
	}
	_ = sink
}

func BenchmarkPerf20261229cShouldSkipGzipRequest(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/api/bots?limit=50", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	var sink bool
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = shouldSkipGzipRequest(req)
	}
	_ = sink
}

func BenchmarkPerf20261229cExtractTargetPeerID_Empty(b *testing.B) {
	s := &HTTPServer{}
	req := httptest.NewRequest(http.MethodGet, "/api/status?fresh=1&view=summary", nil)
	var sink string
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = s.extractTargetPeerID(req)
	}
	_ = sink
}

func BenchmarkPerf20261229cExtractTargetPeerID_Query(b *testing.B) {
	s := &HTTPServer{}
	req := httptest.NewRequest(http.MethodGet, "/api/status?fresh=1&peerId=peer-mac-mini-01&view=summary", nil)
	var sink string
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = s.extractTargetPeerID(req)
	}
	_ = sink
}

func BenchmarkPerf20261229cAppendLiveSyncEvent_Overflow(b *testing.B) {
	queue := make([]liveSyncEvent, 0, liveSyncMaxQueuedEvents)
	for i := 0; i < liveSyncMaxQueuedEvents; i++ {
		queue = append(queue, liveSyncEvent{
			Type:    "task_status",
			BotID:   "bot-1",
			Payload: json.RawMessage(`{"status":"running"}`),
		})
	}
	ev := liveSyncEvent{
		Type:    "task_status",
		BotID:   "bot-1",
		Payload: json.RawMessage(`{"status":"running"}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		queue = appendLiveSyncEvent(queue, ev)
	}
	_ = queue
}
