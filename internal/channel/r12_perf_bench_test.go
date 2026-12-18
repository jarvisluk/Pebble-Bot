package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func BenchmarkR12_GuardMiddleware_LocalAPI(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		HTTP: config.HTTPConfig{
			Host:     "127.0.0.1",
			Port:     3789,
			APIToken: "tok-bench-1234567890",
		},
		Bots: []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)
	noop := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := srv.guard(noop)

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3789/api/health", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer tok-bench-1234567890")
	req.Header.Set(protocol.HeaderProtocol, currentProtocolHeaderVal)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkR12_HandleSyncDeltaGet_QueryFast(b *testing.B) {
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := &config.HubConfig{
		Bots: []config.BotConfig{{ID: "bot-1", Name: "Alpha", Workspace: dir}},
	}
	h := hub.New(cfg, st, nil, nil)
	srv := NewHTTPServer(h, cfg.HTTP)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/sync/delta?afterMsgId=10&afterRunAt=2026-12-01T00:00:00Z&afterAckAt=2026-12-01T00:00:00Z&afterSessionAt=2026-12-01T00:00:00Z&excludeOrigin=peer-a&limit=500",
		nil,
	)
	req.Header.Set(protocol.HeaderProtocol, currentProtocolHeaderVal)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		srv.handleSyncDeltaGet(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func BenchmarkR12_ValidCompactionBlockID(b *testing.B) {
	ids := []string{"cb_1734500000_abcd", "block-01_xyz", "bad/id", ""}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range ids {
			_ = isValidCompactionBlockID(id)
		}
	}
}

func TestR12_IsLoopbackRequestHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:3789", true},
		{"localhost", true},
		{"localhost:3789", true},
		{"::1", true},
		{"[::1]:3789", true},
		{"example.com", false},
		{"example.com:3789", false},
		{"127.0.0.1.evil.com:3789", false},
		{"localhost.evil.com:3789", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isLoopbackRequestHost(tc.host); got != tc.want {
			t.Errorf("isLoopbackRequestHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestR12_IsValidCompactionBlockID(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"cb_1734500000_abcd", true},
		{"block-01_XYZ", true},
		{"", false},
		{"bad/id", false},
		{"bad.id", false},
		{"bad id", false},
	}
	for _, tc := range cases {
		if got := isValidCompactionBlockID(tc.id); got != tc.want {
			t.Errorf("isValidCompactionBlockID(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestR12_ParseTagsFromRawQuery(t *testing.T) {
	got := parseTagsFromRawQuery("scope=all&tags=perf%2Cr12&limit=10&tags=a+b,+c")
	want := []string{"perf", "r12", "a b", "c"}
	if len(got) != len(want) {
		t.Fatalf("len=%d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %q, want %q", i, got[i], want[i])
		}
	}
	if empty := parseTagsFromRawQuery("scope=all&limit=10"); empty != nil {
		t.Fatalf("expected nil for missing tags, got %v", empty)
	}
}
