package pebbleapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestR11_QueryPathBuilderMatchesURLValues(t *testing.T) {
	qb := newQueryPathBuilder("/api/memory")
	qb.Add("botId", "bot-1")
	qb.AddBoolOne("compact", true)
	qb.AddInt("limit", 25)
	qb.Add("query", "sqlite index & 中文")
	qb.AddJoined("tags", []string{"perf", "r11/db", "a b"})

	q := url.Values{}
	q.Set("botId", "bot-1")
	q.Set("compact", "1")
	q.Set("limit", "25")
	q.Set("query", "sqlite index & 中文")
	q.Set("tags", strings.Join([]string{"perf", "r11/db", "a b"}, ","))
	want := "/api/memory?" + q.Encode()

	if got := qb.String(); got != want {
		t.Fatalf("queryPathBuilder mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func BenchmarkR11_QueryPathBuilder(b *testing.B) {
	tags := []string{"perf", "sqlite", "r11"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		qb := newQueryPathBuilder("/api/memory")
		qb.Add("botId", "bot-1")
		qb.Add("callerBotId", "bot-1")
		qb.AddBoolOne("compact", true)
		qb.AddBoolOne("includeSessions", true)
		qb.Add("kind", "fact")
		qb.AddInt("limit", 20)
		qb.Add("projectId", "proj-1")
		qb.Add("query", "sqlite index")
		qb.Add("scope", "all")
		qb.Add("status", "active")
		qb.AddJoined("tags", tags)
		if s := qb.String(); len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR11_SearchMemory(b *testing.B) {
	body := []byte(`{"items":[{"id":"m1","title":"Perf Notes"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok", BotID: "bot-1", ProjectID: "proj-1"})
	ctx := context.Background()
	req := MemorySearchRequest{
		Query:           "sqlite index",
		Scope:           "all",
		Kind:            "fact",
		Tags:            []string{"perf", "sqlite", "r11"},
		Status:          "active",
		IncludeSessions: true,
		Compact:         true,
		Limit:           20,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.SearchMemory(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("SearchMemory: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR11_RecallSession(b *testing.B) {
	body := []byte(`{"session":{"sessionId":"s1"},"messages":[]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok", BotID: "bot-1"})
	ctx := context.Background()
	req := SessionRecallRequest{
		SessionID: "sess-123",
		BotID:     "bot-1",
		Tail:      20,
		Limit:     50,
		Query:     "benchmark",
		MaxChars:  4000,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.RecallSession(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("RecallSession: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR11_HTTPStatusError_Error(b *testing.B) {
	e := &HTTPStatusError{
		StatusCode: 409,
		Message:    "merge conflict",
		Code:       "land_conflict",
		Branch:     "feat/r11",
		Conflicts:  []string{"internal/state/db.go", "internal/channel/http.go"},
		Files:      []string{"README.md"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s := e.Error(); len(s) == 0 {
			b.Fatal("empty error")
		}
	}
}

func BenchmarkR11_PrettyJSON(b *testing.B) {
	raw := []byte(`{"items":[` + strings.Repeat(`{"id":"item-1","title":"Pebble Perf","tags":["a","b","c"]},`, 40) + `{"id":"end"}]}`)
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PrettyJSON(raw); len(out) == 0 {
			b.Fatal("empty pretty json")
		}
	}
}
