package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func legacySanitizeScheduleDeviceIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key], out = true, append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func legacySanitizePinnedBots(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id], out = true, append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func legacyFilterPinnedBots(in []string, activeBots []BotConfig) []string {
	sanitized := legacySanitizePinnedBots(in)
	if len(sanitized) == 0 {
		return nil
	}
	active := make(map[string]bool, len(activeBots))
	for _, b := range activeBots {
		if id := strings.TrimSpace(b.ID); id != "" {
			active[id] = true
		}
	}
	out := make([]string, 0, len(sanitized))
	for _, id := range sanitized {
		if active[id] {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func TestR17PortableSmallSliceParity(t *testing.T) {
	devs := []string{" MacMini ", "macbook", "MACMINI", "", "iPhone"}
	if got, want := sanitizeScheduleDeviceIDs(devs), legacySanitizeScheduleDeviceIDs(devs); !slices.Equal(got, want) {
		t.Fatalf("sanitizeScheduleDeviceIDs mismatch: got %v, want %v", got, want)
	}
	pinned := []string{" bot-a ", "bot-b", "bot-a", "missing", ""}
	active := []BotConfig{{ID: "bot-a"}, {ID: "bot-b"}, {ID: "bot-c"}}
	if got, want := SanitizePinnedBots(pinned), legacySanitizePinnedBots(pinned); !slices.Equal(got, want) {
		t.Fatalf("SanitizePinnedBots mismatch: got %v, want %v", got, want)
	}
	if got, want := FilterPinnedBots(pinned, active), legacyFilterPinnedBots(pinned, active); !slices.Equal(got, want) {
		t.Fatalf("FilterPinnedBots mismatch: got %v, want %v", got, want)
	}
}

func TestR17UpdateRawSkipsUnchangedDiskWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	cfg := &HubConfig{
		ProjectRoot: dir,
		ConfigPath:  cfgPath,
		Bots:        []BotConfig{{ID: "main", Name: "Main"}},
	}
	if _, err := SaveLocal(cfg); err != nil {
		t.Fatalf("initial SaveLocal failed: %v", err)
	}
	beforeInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	// No-op UpdateRaw should skip rewriting & fsyncing the file.
	if err := UpdateRaw(cfg, func(raw *HubConfig) error { return nil }); err != nil {
		t.Fatalf("no-op UpdateRaw failed: %v", err)
	}
	afterInfo, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat after no-op failed: %v", err)
	}
	if !os.SameFile(beforeInfo, afterInfo) {
		t.Fatal("expected no-op UpdateRaw to keep exact same inode without rewriting file")
	}
	// Real mutation must still write atomically.
	if err := UpdateRaw(cfg, func(raw *HubConfig) error {
		raw.DefaultHarness = "claude"
		return nil
	}); err != nil {
		t.Fatalf("mutating UpdateRaw failed: %v", err)
	}
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(rawBytes), `"claude"`) {
		t.Fatalf("expected updated config on disk, got err=%v body=%s", err, string(rawBytes))
	}
}

func BenchmarkR17FilterPinnedBots_Before(b *testing.B) {
	pinned := []string{"bot-1", "bot-2", "bot-3", "bot-2"}
	active := []BotConfig{{ID: "bot-1"}, {ID: "bot-2"}, {ID: "bot-3"}, {ID: "bot-4"}, {ID: "bot-5"}, {ID: "bot-6"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(legacyFilterPinnedBots(pinned, active)) != 3 {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkR17FilterPinnedBots_After(b *testing.B) {
	pinned := []string{"bot-1", "bot-2", "bot-3", "bot-2"}
	active := []BotConfig{{ID: "bot-1"}, {ID: "bot-2"}, {ID: "bot-3"}, {ID: "bot-4"}, {ID: "bot-5"}, {ID: "bot-6"}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(FilterPinnedBots(pinned, active)) != 3 {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkR17SanitizeScheduleDeviceIDs_Before(b *testing.B) {
	devs := []string{"MacMini", "MacBook", "macmini", "iPhone"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(legacySanitizeScheduleDeviceIDs(devs)) != 3 {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkR17SanitizeScheduleDeviceIDs_After(b *testing.B) {
	devs := []string{"MacMini", "MacBook", "macmini", "iPhone"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(sanitizeScheduleDeviceIDs(devs)) != 3 {
			b.Fatal("unexpected len")
		}
	}
}

func BenchmarkR17UpdateRawNoOp_Before(b *testing.B) {
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	cfg := &HubConfig{
		ProjectRoot: dir,
		ConfigPath:  cfgPath,
		Bots:        []BotConfig{{ID: "main", Name: "Main"}, {ID: "worker", Name: "Worker"}},
	}
	if _, err := SaveLocal(cfg); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := writeConfigLockedWithSync(cfg, cfgPath, *cfg, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR17UpdateRawNoOp_After(b *testing.B) {
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "config", "bots.json")
	cfg := &HubConfig{
		ProjectRoot: dir,
		ConfigPath:  cfgPath,
		Bots:        []BotConfig{{ID: "main", Name: "Main"}, {ID: "worker", Name: "Worker"}},
	}
	if _, err := SaveLocal(cfg); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := UpdateRaw(cfg, func(raw *HubConfig) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}
