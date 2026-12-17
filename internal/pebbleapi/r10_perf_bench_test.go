package pebbleapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkR10_ReadRipple(b *testing.B) {
	rippleJSON := `{"id":"rip-1","botId":"bot-1","title":"Perf Audit","status":"active","members":[{"alias":"spec1","role":"engineer","status":"running"}]}`
	var postsBuf strings.Builder
	postsBuf.WriteString(`{"posts":[`)
	for i := 0; i < 30; i++ {
		if i > 0 {
			postsBuf.WriteByte(',')
		}
		fmt.Fprintf(&postsBuf, `{"seq":%d,"authorAlias":"spec1","kind":"update","body":"Completed benchmark pass %d with zero regressions and verified latency improvements."}`, i+1, i+1)
	}
	postsBuf.WriteString(`]}`)
	postsJSON := []byte(postsBuf.String())
	rippleBytes := []byte(rippleJSON)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/posts") {
			_, _ = w.Write(postsJSON)
			return
		}
		_, _ = w.Write(rippleBytes)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok"})
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(rippleBytes) + len(postsJSON)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadRipple(ctx, RippleReadRequest{RippleID: "rip-1", Limit: 30})
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadRipple failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR10_ReadTask(b *testing.B) {
	taskBytes := []byte(`{"id":"task-1","botId":"bot-1","title":"Audit","status":"running"}`)
	var evBuf strings.Builder
	evBuf.WriteString(`{"events":[`)
	for i := 0; i < 30; i++ {
		if i > 0 {
			evBuf.WriteByte(',')
		}
		fmt.Fprintf(&evBuf, `{"seq":%d,"type":"tool","summary":"Checked file %d"}`, i+1, i+1)
	}
	evBuf.WriteString(`]}`)
	evBytes := []byte(evBuf.String())

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/events") {
			_, _ = w.Write(evBytes)
			return
		}
		_, _ = w.Write(taskBytes)
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok"})
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(taskBytes) + len(evBytes)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.ReadTask(ctx, TaskReadRequest{TaskID: "task-1", Limit: 30})
		if err != nil || len(out) == 0 {
			b.Fatalf("ReadTask failed: err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR10_AppendValidateDryRunQuery(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = AppendValidateDryRunQuery("/api/bots", false, false)
		_ = AppendValidateDryRunQuery("/api/bots", true, false)
		_ = AppendValidateDryRunQuery("/api/bots", false, true)
		_ = AppendValidateDryRunQuery("/api/bots", true, true)
	}
}

func BenchmarkR10_TokenAndAuthHeader(b *testing.B) {
	cli := NewClient(Options{HubURL: "http://127.0.0.1:3789", Token: "bench-tok-123456"})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tok, hdr := cli.tokenAndAuthHeaderForRequest(http.MethodGet, "/api/bots")
		if tok == "" || hdr == "" {
			b.Fatal("empty token")
		}
	}
}

func BenchmarkR10_DoJSON_ChunkedResponse(b *testing.B) {
	chunk := []byte(`{"item":"` + strings.Repeat("x", 200) + `"},`)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fl, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"items":[`))
		if fl != nil {
			fl.Flush()
		}
		for i := 0; i < 64; i++ {
			_, _ = w.Write(chunk)
		}
		_, _ = w.Write([]byte(`{}` + `]}`))
	}))
	defer ts.Close()

	cli := NewClient(Options{HubURL: ts.URL, Token: "bench-tok"})
	ctx := context.Background()
	b.ReportAllocs()
	b.SetBytes(int64(len(chunk)*64 + 14))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := cli.DoJSON(ctx, http.MethodGet, "/api/bots", nil)
		if err != nil || len(out) == 0 {
			b.Fatalf("DoJSON failed: err=%v len=%d", err, len(out))
		}
	}
}
