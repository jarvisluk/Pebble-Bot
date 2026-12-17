package pebbleapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkR8_DoJSON_GET(b *testing.B) {
	body := []byte(`{"ok":true,"items":[{"id":"alpha","name":"Alpha","status":"idle"},{"id":"beta","name":"Beta","status":"running"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok"})
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.DoJSON(ctx, http.MethodGet, "/api/bots", nil)
		if err != nil || len(out) == 0 {
			b.Fatalf("DoJSON GET failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR8_DoJSON_POST(b *testing.B) {
	respBody := []byte(`{"ok":true,"id":"msg-12345"}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBody)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok"})
	ctx := context.Background()
	payload := map[string]any{
		"botId":   "alpha",
		"content": strings.Repeat("hello world ", 64),
		"source":  "bench",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.DoJSON(ctx, http.MethodPost, "/api/bots/alpha/notes", payload)
		if err != nil || len(out) == 0 {
			b.Fatalf("DoJSON POST failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR8_IsLongRunningEndpoint_WithWaitQuery(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !isLongRunningEndpoint(http.MethodGet, "/api/tasks/t1?limit=50&wait=1&format=json") {
			b.Fatal("expected true")
		}
		if isLongRunningEndpoint(http.MethodGet, "/api/tasks/t1?limit=50&wait=0&format=json") {
			b.Fatal("expected false")
		}
	}
}
