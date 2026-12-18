package pebbleapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR13_ListAttachments_QueryPath(b *testing.B) {
	body := []byte(`{"attachments":[{"id":"att-1","botId":"bot-1","filename":"a.png"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ListAttachments(ctx, "bot-1", "sess-42", 50)
		if err != nil || len(out) == 0 {
			b.Fatalf("ListAttachments: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR13_ListWorktrees_QueryPath(b *testing.B) {
	body := []byte(`{"worktrees":[{"id":"wt-1","status":"active"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()
	req := WorktreeListRequest{BotID: "bot-1", RepoRoot: "/tmp/repo", Status: "active"}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ListWorktrees(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("ListWorktrees: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR13_ReadTerminal_QueryPath(b *testing.B) {
	body := []byte(`{"output":"ok\n"}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadTerminal(ctx, "term-1", 200)
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadTerminal: err=%v len=%d", err, len(out))
		}
	}
}
