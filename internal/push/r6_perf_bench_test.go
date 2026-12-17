package push

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func BenchmarkR6CompactPreviewPlainTool(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got := compactPreview("read_file", 64)
		if got != "read_file" {
			b.Fatalf("unexpected preview: %q", got)
		}
	}
}

func BenchmarkR6CompactPreviewMarkdown(b *testing.B) {
	src := "## Build Status\n**All tests passed** in `internal/state` with [full report](https://example.com/report).\n- Checked 42 files\n"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got := compactPreview(src, 120)
		if got == "" {
			b.Fatal("empty preview")
		}
	}
}

func BenchmarkR6DecodePayloadRawJSON(b *testing.B) {
	raw := json.RawMessage(`{"botId":"alpha","status":"running","tool":"bash","detail":"go test ./..."}`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var dst struct {
			BotID  string `json:"botId"`
			Status string `json:"status"`
			Tool   string `json:"tool"`
			Detail string `json:"detail"`
		}
		if !decodePayload(raw, &dst) || dst.BotID != "alpha" {
			b.Fatal("decode failed")
		}
	}
}

type slowMockSender struct {
	delay time.Duration
}

func (s slowMockSender) Mode() string { return "mock" }

func (s slowMockSender) Send(ctx context.Context, req SendRequest) error {
	select {
	case <-time.After(s.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func BenchmarkR6PushAlertMultiDevice(b *testing.B) {
	st, err := state.NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 4; i++ {
		if err := st.UpsertPushDevice(state.PushDevice{
			DeviceID:  fmt.Sprintf("dev_%d", i),
			Platform:  "ios",
			Env:       "production",
			BundleID:  "com.pebble.app",
			PushToken: fmt.Sprintf("tok_%d", i),
			Enabled:   true,
		}); err != nil {
			b.Fatal(err)
		}
	}
	mgr := &Manager{
		store:  st,
		sender: slowMockSender{delay: 10 * time.Millisecond},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.pushAlert(APSAlert{Title: "Alpha", Body: "Done"}, "active", "pebble://bot/alpha", "c1", "alpha", "bot", "done")
	}
}

func TestR6CompactPreviewFastPathAndMarkdown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"read_file", "read_file"},
		{"bash", "bash"},
		{"__bold__ and _italic_", "bold and italic"},
		{"## Heading\n**Done** with `code`", "Heading Done with code"},
	}
	for _, tc := range cases {
		if got := compactPreview(tc.in, 120); got != tc.want {
			t.Errorf("compactPreview(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
