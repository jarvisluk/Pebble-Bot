package syncer

import (
	"bot-hub/internal/config"
	"fmt"
	"testing"
)

func BenchmarkR12_ManifestJSONBytes(b *testing.B) {
	files := make([]FileEntry, 500)
	for i := range files {
		files[i] = FileEntry{
			Path:        fmt.Sprintf("workspaces/bot-alpha/src/file_%04d.go", i),
			Size:        int64(1024 + i*17),
			ModTimeUnix: 1770000000 + int64(i),
			SHA256:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			VC:          VectorClock{"mac-mini": uint64(i%5 + 1), "macbook": uint64(i%3 + 1)},
			UpdatedBy:   "mac-mini",
			UpdatedAt:   "2026-12-18T02:00:00Z",
		}
	}
	m := &Manifest{
		HostID:      "mac-mini",
		GeneratedAt: "2026-12-18T02:00:00Z",
		Files:       files,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap := &ManifestSnapshot{Manifest: m}
		raw, err := snap.JSONBytes()
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR12_DiffPortableBot(b *testing.B) {
	enabled := true
	scheds := []config.ScheduleConfig{
		{ID: "daily", Name: "Daily", DailyAt: "09:00", Prompt: "Check status", Enabled: &enabled, EnvRefs: []string{"API_KEY"}, RequiresBins: []string{"git"}},
		{ID: "hourly", Name: "Hourly", EveryMinutes: 60, Prompt: "Sync", Enabled: &enabled},
	}
	h := "claude"
	mod := "sonnet"
	local := config.BotConfig{
		ID:              "bot-alpha",
		Name:            "Alpha",
		Description:     "Main bot",
		Harness:         "claude",
		Model:           "sonnet",
		AllowedProjects: []string{"proj-a", "proj-b"},
		Schedules:       scheds,
	}
	remote := config.PortableBotConfig{
		ID:              "bot-alpha",
		Name:            "Alpha",
		Description:     "Main bot",
		Harness:         &h,
		Model:           &mod,
		AllowedProjects: []string{"proj-a", "proj-b"},
		Schedules:       scheds,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		diffs := diffPortableBot(local, remote)
		if len(diffs) != 0 {
			b.Fatalf("unexpected diffs: %v", diffs)
		}
	}
}
