package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/runtimeenv"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
)

func r17BaselineBuildWatchEnv(bot config.BotConfig, hubURL, masterToken, scopedToken string, vaultEnv ...map[string]string) []string {
	merged, trimmedMaster := make(map[string]string), strings.TrimSpace(masterToken)
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		if _, blocked := watchBlockedHostEnvKeys[strings.ToUpper(k)]; blocked {
			continue
		}
		if len(trimmedMaster) >= 8 && v == trimmedMaster {
			continue
		}
		merged[k] = v
	}
	if len(vaultEnv) > 0 {
		for k, v := range vaultEnv[0] {
			if k == "" || config.IsBlockedVaultEnvKey(k) {
				continue
			}
			merged[k] = v
		}
	}
	for k, v := range bot.Env {
		if k == "" {
			continue
		}
		merged[k] = v
	}
	if merged["PEBBLE_BOT_ID"] = bot.ID; strings.TrimSpace(hubURL) != "" {
		merged["PEBBLE_URL"] = strings.TrimSpace(hubURL)
	}
	if strings.TrimSpace(scopedToken) != "" {
		merged["PEBBLE_API_TOKEN"] = strings.TrimSpace(scopedToken)
	} else {
		delete(merged, "PEBBLE_API_TOKEN")
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	if dirs := runtimeenv.WorkspaceBinDirs(bot.Workspace); len(dirs) > 0 {
		out = runtimeenv.PrependPathEnv(out, dirs)
	}
	return out
}

func TestR17BuildWatchEnvParity(t *testing.T) {
	t.Parallel()
	bot := config.BotConfig{
		ID:  "watch-bot",
		Env: map[string]string{"CUSTOM_A": "1", "CUSTOM_B": "two"},
	}
	vault := map[string]string{"API_KEY": "secret-val", "PEBBLE_API_TOKEN": "blocked"}
	want := r17BaselineBuildWatchEnv(bot, "http://127.0.0.1:8080", "master-secret-1234", "scoped-tok", vault)
	got := buildWatchEnv(bot, "http://127.0.0.1:8080", "master-secret-1234", "scoped-tok", vault)
	if !slices.Equal(got, want) {
		t.Fatalf("buildWatchEnv parity mismatch:\ngot len=%d want len=%d", len(got), len(want))
	}
}

func BenchmarkR17BuildWatchEnv_Baseline(b *testing.B) {
	bot := config.BotConfig{
		ID:  "watch-bot",
		Env: map[string]string{"CUSTOM_A": "1", "CUSTOM_B": "two"},
	}
	vault := map[string]string{"API_KEY": "secret-val"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := r17BaselineBuildWatchEnv(bot, "http://127.0.0.1:8080", "master-secret-1234", "scoped-tok", vault)
		if len(out) == 0 {
			b.Fatal("empty env")
		}
	}
}

func BenchmarkR17BuildWatchEnv_Optimized(b *testing.B) {
	bot := config.BotConfig{
		ID:  "watch-bot",
		Env: map[string]string{"CUSTOM_A": "1", "CUSTOM_B": "two"},
	}
	vault := map[string]string{"API_KEY": "secret-val"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := buildWatchEnv(bot, "http://127.0.0.1:8080", "master-secret-1234", "scoped-tok", vault)
		if len(out) == 0 {
			b.Fatal("empty env")
		}
	}
}
