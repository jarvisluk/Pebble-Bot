package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func setupR13PortableBenchHub(b *testing.B, botCount int) (*Hub, config.PortableBundle) {
	b.Helper()
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	var botsJSON string
	for i := 0; i < botCount; i++ {
		if i > 0 {
			botsJSON += ","
		}
		botsJSON += fmt.Sprintf(
			`{"id":"bot-%02d","name":"Bot %02d","harness":"fake","model":"m1","schedules":[{"id":"sched-1","name":"Daily","dailyAt":"09:00","prompt":"check"}]}`,
			i, i,
		)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"primaryBotId":"bot-00","bots":[`+botsJSON+`]}`), 0o600); err != nil {
		b.Fatal(err)
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		b.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	h := New(cfg, st, nil, reg)
	b.Cleanup(func() { h.Close() })
	bundle := h.ExportPortableBundle("peer-remote")
	return h, bundle
}

func BenchmarkR13_ExportPortableBundle_16Bots(b *testing.B) {
	h, _ := setupR13PortableBenchHub(b, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bundle := h.ExportPortableBundle("self")
		if len(bundle.Bots) != 16 {
			b.Fatalf("expected 16 bots, got %d", len(bundle.Bots))
		}
	}
}

func BenchmarkR13_ApplyPortableBundle_NoOp_16Bots(b *testing.B) {
	h, bundle := setupR13PortableBenchHub(b, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, _, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
		if err != nil {
			b.Fatal(err)
		}
		if res.Changed {
			b.Fatal("expected no-op portable apply")
		}
	}
}
