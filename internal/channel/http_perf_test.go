package channel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkWriteJSONWithGzip(b *testing.B) {
	type item struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Status  string   `json:"status"`
		Tags    []string `json:"tags"`
		Summary string   `json:"summary"`
	}
	payload := make([]item, 40)
	for i := range payload {
		payload[i] = item{
			ID:      "bot-perf-bench",
			Name:    "Pebble Worker",
			Status:  "ready",
			Tags:    []string{"go", "swift", "kotlin", "web"},
			Summary: "Benchmarking pooled JSON encoding through gzipResponseWriter middleware.",
		}
	}

	pooledHandler := withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, payload)
	}))
	directHandler := withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(payload)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
	req.Header.Set("Accept-Encoding", "gzip")

	b.Run("DirectEncoder", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			directHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})

	b.Run("PooledBufferWriteJSON", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			pooledHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}
