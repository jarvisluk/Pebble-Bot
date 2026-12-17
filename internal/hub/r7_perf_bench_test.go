package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"path/filepath"
	"testing"
)

func BenchmarkR7HubHostID(b *testing.B) {
	tmp := b.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	h := &Hub{cfg: &config.HubConfig{}, store: st}
	_ = h.HostID()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if id := h.HostID(); id == "" {
			b.Fatal("expected non-empty host id")
		}
	}
}

func BenchmarkR7ExtractThoughtSummary(b *testing.B) {
	raw := "## Investigating latency\r\n- Checked **SQLite WAL** lock contention\r\n- Audited __scheduler__ cron parsing\r\n\r\n> Next step: run **go test -bench** on all hot paths\r\n• Verify zero behavioral regressions\r\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := extractThoughtSummary(raw)
		if out == "" {
			b.Fatal("expected summary")
		}
	}
}

func TestR7ExtractThoughtSummaryEquivalence(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   \n\n  ", ""},
		{"# **Plan**\r\n- Check __files__\r\n\r\n> Next step", "Plan\nCheck files\n\nNext step"},
		{"a\n   \nb", "a\nb"},
		{"a\n\n\nb", "a\n\nb"},
		{"• item 1\n* item 2\n", "item 1\nitem 2"},
		{"a*__*b", "a**b"},
	}
	for _, tc := range cases {
		if got := extractThoughtSummary(tc.raw); got != tc.want {
			t.Errorf("extractThoughtSummary(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
