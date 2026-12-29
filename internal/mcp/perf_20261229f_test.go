package mcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestPerf20261229f_ParseRPCInt64ID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{raw: `1`, want: 1, ok: true},
		{raw: ` 42 `, want: 42, ok: true},
		{raw: `0`, want: 0, ok: true},
		{raw: `-7`, want: -7, ok: true},
		{raw: `"abc"`, want: 0, ok: false},
		{raw: ``, want: 0, ok: false},
		{raw: `null`, want: 0, ok: false},
	}
	for _, tc := range cases {
		got, ok := parseRPCInt64ID(json.RawMessage(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseRPCInt64ID(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPerf20261229f_ExtractJSONFromHTTPBody(t *testing.T) {
	t.Parallel()
	plain := []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	if got := string(extractJSONFromHTTPBody(plain, "application/json")); got != string(plain) {
		t.Fatalf("plain mismatch: %q", got)
	}

	sse := []byte("event: progress\r\ndata: {\"step\":1}\r\n\r\nevent: message\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"ok\":true}}\r\n\r\n")
	want := `{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`
	if got := string(extractJSONFromHTTPBody(sse, "text/event-stream; charset=utf-8")); got != want {
		t.Fatalf("sse mismatch: got %q want %q", got, want)
	}
}

func TestPerf20261229f_AllowsServerConfigCompiled(t *testing.T) {
	t.Parallel()
	p := NewDefaultAllowAggregatorPolicy(nil, []string{
		"blocked_srv",
		"danger:*",
		"http:0123456789abcdef",
	})
	if !p.AllowsServerConfig("github_work", "github", "http:fedcba9876543210") {
		t.Fatal("expected github allowed")
	}
	if p.AllowsServerConfig("blocked_srv", "other", "") {
		t.Fatal("expected blocked_srv denied")
	}
	if p.AllowsServerConfig("other", "danger", "") {
		t.Fatal("expected danger denied")
	}
	if p.AllowsServerConfig("other", "other", "http:0123456789abcdef") {
		t.Fatal("expected endpointKey denied")
	}
	if p.AllowsServerConfig("pebble", "pebble", "") {
		t.Fatal("expected self server denied")
	}
	if p.AllowsServerConfig("   ", "", "") {
		t.Fatal("expected empty IDs denied")
	}

	denyAll := NewDefaultAllowAggregatorPolicy(nil, []string{"*"})
	if denyAll.AllowsServerConfig("github", "github", "") {
		t.Fatal("expected deny-all to block github")
	}

	allowOnly := NewStrictDenyAggregatorPolicy([]string{"github"}, nil)
	if !allowOnly.AllowsServerConfig("github", "github", "") {
		t.Fatal("expected github allowed in allowlist mode")
	}
	if allowOnly.AllowsServerConfig("slack", "slack", "") {
		t.Fatal("expected slack denied in allowlist mode")
	}
}

func TestPerf20261229f_AggregatorEnsureListedRespectsClose(t *testing.T) {
	t.Parallel()
	agg := makeBenchAggregator(2, 3)
	if err := agg.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := agg.ensureListed(context.Background()); len(got) != 0 {
		t.Fatalf("expected nil/empty entries after Close, got %d", len(got))
	}
}

func TestPerf20261229f_CatalogCacheGetReadOnlyAndDefCopy(t *testing.T) {
	t.Parallel()
	cc := NewCatalogCache(5 * time.Second)
	now := time.Now()
	cc.nowFn = func() time.Time { return now }
	cc.Set([]RemoteMCPToolEntry{{NodeID: "n1", ServerID: "s1", ToolName: "t1", Online: true}})

	ro, ok := cc.getReadOnly()
	if !ok || len(ro) != 1 || ro[0].ToolName != "t1" {
		t.Fatalf("unexpected getReadOnly: ok=%v ro=%+v", ok, ro)
	}
	cp, ok := cc.Get()
	if !ok || len(cp) != 1 {
		t.Fatalf("unexpected Get: ok=%v cp=%+v", ok, cp)
	}
	cp[0].ToolName = "mutated"
	ro2, ok := cc.getReadOnly()
	if !ok || ro2[0].ToolName != "t1" {
		t.Fatalf("Get mutation leaked into cache: %+v", ro2)
	}

	now = now.Add(6 * time.Second)
	if _, ok := cc.getReadOnly(); ok {
		t.Fatal("expected cache entry expired")
	}
}
