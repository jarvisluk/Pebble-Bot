package pebbleapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR12_ListTasks_QueryPath(b *testing.B) {
	body := []byte(`{"tasks":[{"id":"tsk-1","status":"running"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()
	req := TaskListRequest{BotID: "bot-1", Kind: "worker", Status: "running", RippleID: "rip-42", Limit: 50}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ListTasks(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("ListTasks: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR12_ReadTask(b *testing.B) {
	taskBody := []byte(`{"id":"tsk-1","botId":"bot-1","status":"running","title":"Bench"}`)
	evBody := []byte(`{"events":[{"seq":1,"eventType":"status","payload":{"state":"running"}}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/tasks/tsk-1/events" {
			_, _ = w.Write(evBody)
			return
		}
		_, _ = w.Write(taskBody)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()
	req := TaskReadRequest{TaskID: "tsk-1", AfterSeq: 10, Limit: 50, IncludeChunks: false}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadTask(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadTask: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR12_ListRipples_QueryPath(b *testing.B) {
	body := []byte(`{"ripples":[{"id":"rip-1","status":"active"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()
	req := RippleListRequest{BotID: "bot-1", Status: "active", Limit: 25, All: true}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ListRipples(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("ListRipples: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR12_GetProjectContext_QueryPath(b *testing.B) {
	body := []byte(`{"projectId":"proj-1","summary":"ok"}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	b.Cleanup(ts.Close)

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok-bench", BotID: "bot-1"})
	ctx := context.Background()
	req := ProjectContextRequest{ProjectID: "proj-1", NodeID: "node-a", WorkspaceID: "ws-1", Path: "internal/state", Ref: "main", MaxChars: 4000}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.GetProjectContext(ctx, req)
		if err != nil || len(out) == 0 {
			b.Fatalf("GetProjectContext: err=%v len=%d", err, len(out))
		}
	}
}

func TestR12_QueryPathBuilder_AddInt64(t *testing.T) {
	qb := newQueryPathBuilder("/api/tasks/tsk-1/events")
	qb.AddInt64("afterSeq", 9876543210)
	qb.AddBoolOne("excludeChunks", true)
	qb.AddInt("limit", 50)
	want := "/api/tasks/tsk-1/events?afterSeq=9876543210&excludeChunks=1&limit=50"
	if got := qb.String(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
