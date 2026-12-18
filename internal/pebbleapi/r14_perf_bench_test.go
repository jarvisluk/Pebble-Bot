package pebbleapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func BenchmarkR14_NewClient(b *testing.B) {
	opts := Options{
		HubURL: "http://127.0.0.1:3789",
		Token:  "tok_bench_12345",
		BotID:  "alpha",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := NewClient(opts)
		if c.HubURL() == "" {
			b.Fatal("empty hubURL")
		}
	}
}

func BenchmarkR14_ReadTask(b *testing.B) {
	taskPayload := []byte(`{"id":"tsk_1","botId":"alpha","status":"running","title":"Bench Task","prompt":"do work","output":"partial output"}`)
	eventsPayload := []byte(`{"events":[{"seq":1,"eventType":"status","payload":{"status":"running"}},{"seq":2,"eventType":"tool_use","payload":{"tool":"bash"}}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tasks/tsk_1":
			_, _ = w.Write(taskPayload)
		case "/api/tasks/tsk_1/events":
			_, _ = w.Write(eventsPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok_bench"})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadTask(ctx, TaskReadRequest{TaskID: "tsk_1", Limit: 50})
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadTask: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR14_ReadRipple(b *testing.B) {
	ripplePayload := []byte(`{"id":"rpl_1","botId":"alpha","status":"active","title":"Bench Ripple","goal":"test"}`)
	postsPayload := []byte(`{"posts":[{"seq":1,"authorAlias":"w1","body":"hello"},{"seq":2,"authorAlias":"w2","body":"world"}]}`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/ripples/rpl_1":
			_, _ = w.Write(ripplePayload)
		case "/api/ripples/rpl_1/posts":
			_, _ = w.Write(postsPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "tok_bench"})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadRipple(ctx, RippleReadRequest{RippleID: "rpl_1", Limit: 50})
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadRipple: err=%v len=%d", err, len(out))
		}
	}
}

func TestR14_ReadTaskAndRippleParity(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tasks/tsk_1":
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"running"}`))
		case "/api/tasks/tsk_1/events":
			_, _ = w.Write([]byte(`{"events":[{"seq":1}]}`))
		case "/api/ripples/rpl_1":
			_, _ = w.Write([]byte(`{"id":"rpl_1","status":"active"}`))
		case "/api/ripples/rpl_1/posts":
			_, _ = w.Write([]byte(`{"posts":[{"seq":7}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c1 := NewClient(Options{HubURL: ts.URL, Token: "tok"})
	c2 := NewClient(Options{HubURL: ts.URL, Token: "tok"})
	c1.httpClient.Timeout = 5 * time.Second
	if c2.httpClient.Timeout == 5*time.Second {
		t.Fatalf("per-client Timeout mutation leaked across clients")
	}

	rawTask, err := c1.ReadTask(context.Background(), TaskReadRequest{TaskID: "tsk_1"})
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	var td struct {
		Task   struct{ ID string `json:"id"` } `json:"task"`
		Events []struct{ Seq int `json:"seq"` } `json:"events"`
	}
	if err := json.Unmarshal(rawTask, &td); err != nil {
		t.Fatalf("unmarshal ReadTask: %v (raw=%s)", err, string(rawTask))
	}
	if td.Task.ID != "tsk_1" || len(td.Events) != 1 || td.Events[0].Seq != 1 {
		t.Fatalf("unexpected ReadTask decoded: %+v", td)
	}

	rawRipple, err := c1.ReadRipple(context.Background(), RippleReadRequest{RippleID: "rpl_1"})
	if err != nil {
		t.Fatalf("ReadRipple: %v", err)
	}
	var rd struct {
		Ripple struct{ ID string `json:"id"` } `json:"ripple"`
		Posts  []struct{ Seq int `json:"seq"` } `json:"posts"`
	}
	if err := json.Unmarshal(rawRipple, &rd); err != nil {
		t.Fatalf("unmarshal ReadRipple: %v (raw=%s)", err, string(rawRipple))
	}
	if rd.Ripple.ID != "rpl_1" || len(rd.Posts) != 1 || rd.Posts[0].Seq != 7 {
		t.Fatalf("unexpected ReadRipple decoded: %+v", rd)
	}
}
