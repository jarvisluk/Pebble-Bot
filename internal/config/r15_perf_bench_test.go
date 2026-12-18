package config

import (
	"bot-hub/internal/project"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func boolPtrR15(v bool) *bool { return &v }
func intPtrR15(v int) *int    { return &v }

func makeR15BenchConfigAndBundle(numBots, numProjects int) (*HubConfig, PortableBundle) {
	cfg := &HubConfig{
		PrimaryBotID:   "bot-0",
		DefaultHarness: "codex",
		DefaultModel:   "gpt-5",
		Memory: &MemoryConfig{
			Enabled:          boolPtrR15(true),
			Coexistence:      MemoryCoexistenceAuto,
			SnapshotMaxChars: 8000,
			Dream:            &MemoryDreamConfig{Enabled: boolPtrR15(true), DailyAt: "04:00", Model: "gpt-5-mini", MinNewMessages: 5},
			Embedding:        &MemoryEmbedConfig{Enabled: true, Provider: "local", LocalModel: "bge-small", IdleTimeoutSec: 300},
			UpdatedAt:        "2026-12-18T01:00:00Z",
		},
		SessionContext: &SessionContextConfig{
			AutoRotate:           boolPtrR15(true),
			HarnessAutoRotate:    map[string]bool{"codex": true, "claude": false},
			PreExpiryWarmCompact: boolPtrR15(true),
			RecentMessages:       intPtrR15(12),
			HarnessDefaultTTLSec: map[string]int{"codex": 300, "claude": 300},
			UpdatedAt:            "2026-12-18T01:00:00Z",
		},
	}
	for i := 0; i < numProjects; i++ {
		cfg.Projects = append(cfg.Projects, project.ProjectConfig{
			ID:            fmt.Sprintf("proj-%d", i),
			Name:          fmt.Sprintf("Project %d", i),
			DefaultBranch: "main",
			BackupPeers:   []string{"peer-a", "peer-b"},
			Relay:         project.RelayConfig{Mode: "git", URL: "https://relay.example.com/repo.git", RefNamespace: "refs/pebble"},
			Upstream:      &project.UpstreamConfig{URL: "https://github.com/org/repo.git", MirrorFetch: boolPtrR15(true), IntervalSec: 300},
			Sync:          project.SyncPolicy{AutoPush: boolPtrR15(true), AutoFetch: boolPtrR15(true), IntervalSec: 60, AutoFastForward: "ff-only"},
			UpdatedAt:     "2026-12-18T01:00:00Z",
		})
	}
	for i := 0; i < numBots; i++ {
		cfg.Bots = append(cfg.Bots, BotConfig{
			ID:              fmt.Sprintf("bot-%d", i),
			Name:            fmt.Sprintf("Bot %d", i),
			Description:     "Benchmark assistant",
			Harness:         "codex",
			Model:           "gpt-5",
			AllowedProjects: []string{"proj-0", "proj-1"},
			EnvRefs:         []string{"OPENAI_API_KEY", "GH_TOKEN"},
			RequiresBins:    []string{"git", "rg"},
			TimeoutSec:      DefaultBotTimeoutSec,
			TimeoutInherited: true,
			SessionContext: &SessionContextConfig{
				AutoRotate:           boolPtrR15(true),
				HarnessAutoRotate:    map[string]bool{"codex": true},
				HarnessDefaultTTLSec: map[string]int{"codex": 300},
			},
			Schedules: []ScheduleConfig{
				{
					ID:           "daily-check",
					Name:         "Daily Check",
					DailyAt:      "09:00",
					Prompt:       "Summarize status",
					EnvRefs:      []string{"GH_TOKEN"},
					RequiresBins: []string{"git"},
					Enabled:      boolPtrR15(true),
				},
			},
		})
	}
	bundle := ExportPortable(cfg, "remote-host")
	return cfg, bundle
}

func TestR15_PortableComparators_Parity(t *testing.T) {
	cfg, _ := makeR15BenchConfigAndBundle(2, 2)

	// memoryConfigEqual
	mCopy := *cfg.Memory
	dCopy := *cfg.Memory.Dream
	eCopy := *cfg.Memory.Embedding
	mCopy.Dream = &dCopy
	mCopy.Embedding = &eCopy
	if memoryConfigEqual(cfg.Memory, &mCopy) != reflect.DeepEqual(cfg.Memory, &mCopy) {
		t.Fatal("memoryConfigEqual parity mismatch on equal")
	}
	eCopy.Model = "different"
	if memoryConfigEqual(cfg.Memory, &mCopy) != reflect.DeepEqual(cfg.Memory, &mCopy) {
		t.Fatal("memoryConfigEqual parity mismatch on diff")
	}

	// sessionContextEqual
	sc1 := ExportPortableSessionContext(cfg.SessionContext)
	sc2 := ExportPortableSessionContext(cfg.SessionContext)
	if sessionContextEqual(sc1, sc2) != reflect.DeepEqual(sc1, sc2) {
		t.Fatal("sessionContextEqual parity mismatch on equal")
	}
	sc2.HarnessDefaultTTLSec["codex"] = 600
	if sessionContextEqual(sc1, sc2) != reflect.DeepEqual(sc1, sc2) {
		t.Fatal("sessionContextEqual parity mismatch on diff")
	}

	// schedulesEqual
	s1 := cfg.Bots[0].Schedules
	s2 := append([]ScheduleConfig(nil), s1...)
	if schedulesEqual(s1, s2) != reflect.DeepEqual(s1, s2) {
		t.Fatal("schedulesEqual parity mismatch on equal")
	}
	s2[0].Prompt = "changed"
	if schedulesEqual(s1, s2) != reflect.DeepEqual(s1, s2) {
		t.Fatal("schedulesEqual parity mismatch on diff")
	}

	// projectConfigEqual
	p1 := cfg.Projects[0]
	p2 := CloneProjectConfig(p1)
	if projectConfigEqual(p1, p2) != reflect.DeepEqual(p1, p2) {
		t.Fatal("projectConfigEqual parity mismatch on equal")
	}
	p2.Upstream.IntervalSec = 999
	if projectConfigEqual(p1, p2) != reflect.DeepEqual(p1, p2) {
		t.Fatal("projectConfigEqual parity mismatch on diff")
	}
}

func sanitizePortableStringListBaseline(in []string, valid func(string) bool, maxLen int) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || !valid(v) {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v], out = struct{}{}, append(out, v)
		if maxLen > 0 && len(out) >= maxLen {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func BenchmarkR15_SanitizePortableStringList_Baseline(b *testing.B) {
	in := []string{"OPENAI_API_KEY", "GH_TOKEN", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := sanitizePortableStringListBaseline(in, IsValidVaultEnvRef, 0)
		if len(out) != 3 {
			b.Fatalf("len=%d", len(out))
		}
	}
}

func BenchmarkR15_SanitizePortableStringList_Optimized(b *testing.B) {
	in := []string{"OPENAI_API_KEY", "GH_TOKEN", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := sanitizePortableStringList(in, IsValidVaultEnvRef, 0)
		if len(out) != 3 {
			b.Fatalf("len=%d", len(out))
		}
	}
}

func BenchmarkR15_PortableComparators_Baseline(b *testing.B) {
	cfg, _ := makeR15BenchConfigAndBundle(2, 2)
	sc1 := ExportPortableSessionContext(cfg.SessionContext)
	sc2 := ExportPortableSessionContext(cfg.SessionContext)
	s1 := cfg.Bots[0].Schedules
	s2 := append([]ScheduleConfig(nil), s1...)
	p1 := cfg.Projects[0]
	p2 := CloneProjectConfig(p1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !reflect.DeepEqual(sc1, sc2) || !reflect.DeepEqual(s1, s2) || !reflect.DeepEqual(p1, p2) {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkR15_PortableComparators_Optimized(b *testing.B) {
	cfg, _ := makeR15BenchConfigAndBundle(2, 2)
	sc1 := ExportPortableSessionContext(cfg.SessionContext)
	sc2 := ExportPortableSessionContext(cfg.SessionContext)
	s1 := cfg.Bots[0].Schedules
	s2 := append([]ScheduleConfig(nil), s1...)
	p1 := cfg.Projects[0]
	p2 := CloneProjectConfig(p1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !sessionContextEqual(sc1, sc2) || !schedulesEqual(s1, s2) || !projectConfigEqual(p1, p2) {
			b.Fatal("mismatch")
		}
	}
}

func BenchmarkR15_ApplyPortableWithOptions_Noop10Bots(b *testing.B) {
	cfg, bundle := makeR15BenchConfigAndBundle(10, 4)
	opts := PortableApplyOptions{SkipDiskPersist: true, LocalHost: "local-host"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := ApplyPortableWithOptions(cfg, bundle, opts)
		if err != nil || res.Changed {
			b.Fatalf("err=%v changed=%v", err, res.Changed)
		}
	}
}
