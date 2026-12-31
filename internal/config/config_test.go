package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSaveLocalKeepsEnvRefs(t *testing.T) {
	root := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(root, "config"), 0o755))
	raw := `{"http":{"webhookSecret":"${T_SECRET}"},"bots":[{"id":"a","workspace":"./workspaces/a","env":{"T_KEY":"${T_TOKEN}"}}]}`
	tbMust(t, os.WriteFile(filepath.Join(root, "config", "bots.example.json"), []byte(raw), 0o644))
	t.Setenv("T_SECRET", "plain-secret")
	t.Setenv("T_TOKEN", "plain-token")
	cfg, _ := tbVal2(Load(root, ""))(t)
	tbFailIf(t, cfg.Bots[0].Env["T_KEY"] != "plain-token", "env not expanded in memory")
	b := BotConfig{ID: "b"}
	NormalizeBot(&b, cfg)
	cfg.Bots = append(cfg.Bots, b)
	target := tbVal(SaveLocal(cfg))(t)
	out, _ := os.ReadFile(target)
	s := string(out)
	tbFailIf(t, strings.Contains(s, "plain-secret") || strings.Contains(s, "plain-token"), "secrets persisted in plaintext:\n%s", s)
	tbFailIf(t, !strings.Contains(s, "${T_TOKEN}") || !strings.Contains(s, `"id": "b"`) || !strings.Contains(s, "./workspaces/b"), "unexpected saved config:\n%s", s)
}
func TestDefaultModelFor(t *testing.T) {
	cases := []struct {
		name, defaultModel string
		perHarness         map[string]string
		harness, want      string
	}{
		{"empty", "", nil, "opencode", ""}, {"provider/model on opencode", "anthropic/claude-sonnet-4-5", nil, "opencode", "anthropic/claude-sonnet-4-5"}, {"provider/model on pi", "anthropic/claude-sonnet-4-5", nil, "pi", "anthropic/claude-sonnet-4-5"}, {"provider/model ignored on claude", "anthropic/claude-sonnet-4-5", nil, "claude", ""}, {"provider/model ignored on dsh", "anthropic/claude-sonnet-4-5", nil, "dsh", ""}, {"bare alias on claude", "sonnet", nil, "claude", "sonnet"}, {"bare alias on dsh", "sonnet", nil, "dsh", "sonnet"}, {"bare alias on opencode", "sonnet", nil, "opencode", "sonnet"},
		{"per harness override wins", "sonnet", map[string]string{"claude": "opus"}, "claude", "opus"},
	}
	for _, tc := range cases {
		cfg := &HubConfig{DefaultModel: tc.defaultModel, DefaultModels: tc.perHarness}
		if got := cfg.DefaultModelFor(tc.harness); got != tc.want {
			t.Errorf("%s: DefaultModelFor(%q) = %q, want %q", tc.name, tc.harness, got, tc.want)
		}
	}
}
func TestLegacyMagpieFieldsIgnoredOnLoad(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	raw, cfgPath := `{"modelAccess":"magpie","magpieWebUrl":"https://magpie.example.com","bots":[{"id":"a"}]}`, filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	if cfg, _ := tbVal2(Load(root, cfgPath))(t, "expected legacy magpie fields to load cleanly, got error: %v"); len(cfg.Bots) != 1 || cfg.Bots[0].ID != "a" {
		t.Fatalf("unexpected bots: %+v", cfg.Bots)
	}
}
func TestNormalizeBotDefaultHarness(t *testing.T) {
	root := t.TempDir()
	cfg, b1 := &HubConfig{ProjectRoot: root}, BotConfig{ID: "a"}
	NormalizeBot(&b1, cfg)
	tbFailIf(t, b1.Harness != "opencode", "expected fallback harness opencode, got %q", b1.Harness)
	cfg.DefaultHarness = "agy"
	b2 := BotConfig{ID: "b"}
	NormalizeBot(&b2, cfg)
	tbFailIf(t, b2.Harness != "agy", "expected configured default harness agy, got %q", b2.Harness)
}
func TestAPITokenHelpers(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"${TEST_BOT_HUB_TOK}"},"bots":[{"id":"a"}]}`), 0o600))
	t.Setenv("TEST_BOT_HUB_TOK", "resolved-secret")
	if ref := RawAPITokenEnvRef(cfgPath); ref != "${TEST_BOT_HUB_TOK}" {
		t.Fatalf("RawAPITokenEnvRef = %q", ref)
	}
	if got := ReadAPIToken(cfgPath); got != "resolved-secret" {
		t.Fatalf("ReadAPIToken = %q", got)
	}
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"apiToken":"literal-tok"},"bots":[{"id":"a"}]}`), 0o600))
	if ref := RawAPITokenEnvRef(cfgPath); ref != "" {
		t.Fatalf("expected empty env ref for literal token, got %q", ref)
	}
	if got := ReadAPIToken(cfgPath); got != "literal-tok" {
		t.Fatalf("ReadAPIToken literal = %q", got)
	}
}
func TestPlatformInstructionsAndOpenCodeSync(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	raw := `{"bots":[{"id":"ops","name":"Ops","privateSessions":true}]}`
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(raw), 0o600))
	cfg, _, err := Load(root, "")
	tbMust(t, err)
	tbFailNowIf(t, !cfg.Bots[0].PrivateSessions, "expected PrivateSessions=true")
	pebbleMD, err := os.ReadFile(filepath.Join(cfg.SharedDir, PlatformInstructionsFilename))
	tbFailIf(t, err != nil, "expected _shared/PEBBLE.md: %v", err)
	if !strings.Contains(string(pebbleMD), "recall_session") || !strings.Contains(string(pebbleMD), "search_history(") || !strings.Contains(string(pebbleMD), "recall_memory") || !strings.Contains(string(pebbleMD), "save_memory") || !strings.Contains(string(pebbleMD), "expand_compact") || !strings.Contains(string(pebbleMD), "desktop_task") || !strings.Contains(string(pebbleMD), "wakeup_schedule") || !strings.Contains(string(pebbleMD), "task_land") ||
		!strings.Contains(string(pebbleMD), "request_takeover") || !strings.Contains(string(pebbleMD), "request_secret") || !strings.Contains(string(pebbleMD), "pebble task") ||
		!strings.Contains(string(pebbleMD), "discover_tools") || !strings.Contains(string(pebbleMD), "call_tool") ||
		!strings.Contains(string(pebbleMD), "pebble-setup") || strings.Contains(strings.ToLower(string(pebbleMD)), "magpie") || strings.Contains(string(pebbleMD), "node_desktop") {
		t.Fatalf("unexpected PEBBLE.md content:\n%s", pebbleMD)
	}
	if len(pebbleMD) > 2200 {
		t.Fatalf("PEBBLE.md grew to %d bytes (slim budget <= 2200):\n%s", len(pebbleMD), pebbleMD)
	}
	ctxPath := filepath.Join(cfg.Bots[0].Workspace, WorkspaceContextDir, WorkspaceContextFile)
	ctxInfo, err := os.Stat(ctxPath)
	tbFailIf(t, err != nil, "expected .pebble/context.json: %v", err)
	if runtime.GOOS != "windows" && ctxInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on .pebble/context.json, got %o", ctxInfo.Mode().Perm())
	}
	wsCtx, ok := ReadWorkspaceContext(cfg.Bots[0].Workspace)
	tbFailIf(t, !ok || wsCtx.Version != WorkspaceContextVersion || wsCtx.BotID != "ops" || wsCtx.HubURL != "http://127.0.0.1:3789", "unexpected workspace context: ok=%v ctx=%+v", ok, wsCtx)
	for _, dir := range []string{filepath.Join(cfg.SharedDir, "memory", "items"), filepath.Join(cfg.Bots[0].Workspace, "memory", "items"), filepath.Join(cfg.Bots[0].Workspace, "memory", "daily"), filepath.Join(cfg.Bots[0].Workspace, "memory", "dreams")} {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			t.Fatalf("expected memory dir %s to exist: %v", dir, err)
		}
	}
	skillRaw, err := os.ReadFile(filepath.Join(cfg.Bots[0].Workspace, ".agents", "skills", PebbleSetupSkillName, "SKILL.md"))
	tbFailIf(t, err != nil, "expected workspace pebble-setup SKILL.md: %v", err)
	tbFailIf(t, !strings.Contains(string(skillRaw), "name: pebble-setup"), "unexpected skill content:\n%s", skillRaw)
	agentsMD := tbVal(os.ReadFile(filepath.Join(cfg.Bots[0].Workspace, "AGENTS.md")))(t)
	tbFailIf(t, strings.Contains(string(agentsMD), "list_nodes"), "AGENTS.md should not embed platform MCP list:\n%s", agentsMD)
	ocRaw := tbVal(os.ReadFile(filepath.Join(cfg.Bots[0].Workspace, "opencode.json")))(t)
	tbFailIf(t, !strings.Contains(string(ocRaw), `"_shared/PEBBLE.md"`) || !strings.Contains(string(ocRaw), `"pebble"`), "expected _shared/PEBBLE.md and pebble server in opencode.json:\n%s", ocRaw)
}
func TestEnsureStarterConfig(t *testing.T) {
	root := t.TempDir()
	path, created, err := EnsureStarterConfig(root, "claude")
	tbMust(t, err)
	tbFailNowIf(t, !created, "expected created=true on first call")
	cfg, loadedPath := tbVal2(Load(root, ""))(t)
	tbFailIf(t, loadedPath != path, "loadedPath = %q, want %q", loadedPath, path)
	if len(cfg.Bots) != 1 || cfg.Bots[0].ID != "assistant" || cfg.Bots[0].Harness != "claude" {
		t.Fatalf("unexpected starter bots: %+v", cfg.Bots)
	}
	path2, created2 := tbVal2(EnsureStarterConfig(root, "pi"))(t)
	tbFailIf(t, created2 || path2 != path, "second call = (%q, %v), want (%q, false)", path2, created2, path)
}
func TestScheduleConfigNormalizationAndValidation(t *testing.T) {
	t.Setenv("TEST_ROUTINE_MODEL", "openai/gpt-4o-mini")
	t.Setenv("TEST_API_SECRET", "top-secret-token")
	root := t.TempDir()
	cfg, bot := &HubConfig{ProjectRoot: root}, BotConfig{ID: "assistant", Model: "${TEST_API_SECRET}", Env: map[string]string{"LEAK": "${TEST_API_SECRET}"}, Schedules: []ScheduleConfig{{Name: "Morning Brief", DailyAt: "09:00", Prompt: "summarize todo", Harness: "  codex  ", Model: "${TEST_ROUTINE_MODEL}", WebhookSecret: "${TEST_API_SECRET}", WebhookURL: "https://example.com/${TEST_API_SECRET}"}, {Name: "晨间简报", EveryMinutes: 30, Prompt: "check inbox", MainDelivery: "notify"}, {Name: "晚间简报", EveryMinutes: 60, Prompt: "evening check", MainDelivery: "none"}}}
	NormalizeBot(&bot, cfg)
	tbFailIf(t, bot.Model != "${TEST_API_SECRET}", "NormalizeBot must not expand bot.Model env var, got %q", bot.Model)
	tbFailIf(t, bot.Env["LEAK"] != "${TEST_API_SECRET}", "NormalizeBot must not expand bot.Env env var, got %q", bot.Env["LEAK"])
	tbFailIf(t, bot.Schedules[0].ID != "morning-brief", "expected slugified ID morning-brief, got %q", bot.Schedules[0].ID)
	tbFailIf(t, bot.Schedules[0].Harness != "codex", "NormalizeSchedules must trim Harness, got %q", bot.Schedules[0].Harness)
	tbFailIf(t, bot.Schedules[0].Model != "${TEST_ROUTINE_MODEL}", "NormalizeSchedules must not expand Model, got %q", bot.Schedules[0].Model)
	tbFailIf(t, bot.Schedules[0].WebhookSecret != "${TEST_API_SECRET}" || bot.Schedules[0].WebhookURL != "https://example.com/${TEST_API_SECRET}", "NormalizeSchedules must not expand WebhookSecret/WebhookURL, got %q / %q", bot.Schedules[0].WebhookSecret, bot.Schedules[0].WebhookURL)
	tbFailIf(t, bot.Schedules[0].MainDelivery != RoutineDeliveryReceipt, "expected default MainDelivery receipt, got %q", bot.Schedules[0].MainDelivery)
	if bot.Schedules[1].ID != "routine" || bot.Schedules[2].ID != "routine-2" {
		t.Fatalf("expected deduplicated fallback IDs routine and routine-2, got %q and %q", bot.Schedules[1].ID, bot.Schedules[2].ID)
	}
	for i, s := range bot.Schedules {
		tbMustf(t, s.Validate(), "schedule %d unexpectedly invalid: %v", i)
	}
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	diskCfg, cfgPath := `{"bots":[{"id":"assistant","schedules":[{"name":"Morning Brief","dailyAt":"09:00","prompt":"hi","model":"${TEST_ROUTINE_MODEL}"}]}]}`, filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(diskCfg), 0o600))
	loaded, _, err := Load(root, cfgPath)
	tbMust(t, err)
	tbFailIf(t, loaded.Bots[0].Schedules[0].Model != "openai/gpt-4o-mini", "Load should expand disk schedule Model, got %q", loaded.Bots[0].Schedules[0].Model)
	invalid := []ScheduleConfig{{Name: "", EveryMinutes: 10, Prompt: "x"}, {Name: "a", EveryMinutes: 10, Prompt: ""}, {ID: "bad id!", Name: "a", EveryMinutes: 10, Prompt: "x"}, {Name: "a", Prompt: "x"}, {Name: "a", DailyAt: "25:00", Prompt: "x"}, {Name: "a", Cron: "not a cron", Prompt: "x"}, {Name: "a", WebhookTrigger: true, WebhookURL: "ftp://bad.example/hook", Prompt: "x"}, {Name: "a", EveryMinutes: 5, MainDelivery: "bogus", Prompt: "x"}, {Name: "a", EveryMinutes: 5, Model: "bad model", Prompt: "x"}}
	for i, s := range invalid {
		if err := s.Validate(); err == nil {
			t.Fatalf("invalid case %d (%+v) should have failed Validate", i, s)
		}
	}
	validCronAndWebhook := []ScheduleConfig{{Name: "five", Cron: "0 9 * * 1-5", Prompt: "x"}, {Name: "six-sec", Cron: "*/15 * * * * *", Prompt: "x"}, {Name: "every-sec", Cron: "@every 30s", Prompt: "x"}, {Name: "hook-only", WebhookTrigger: true, WebhookURL: "https://hooks.example.com/notify", Prompt: "x"}, {Name: "once-rfc3339", RunAt: "2026-12-13T02:30:00+08:00", Prompt: "remind"}, {Name: "once-local", RunAt: "2026-12-13 02:30", Timezone: "Asia/Shanghai", Prompt: "remind"}, {Name: "once-iso-local", RunAt: "2026-12-13T02:30", Timezone: "America/New_York", Prompt: "remind"}, {Name: "watch-valid", EveryMinutes: 5, WatchCommand: "echo ${HOME}", WatchTimeoutSec: 45, Prompt: "check"}}
	for i, s := range validCronAndWebhook {
		tbMustf(t, s.Validate(), "valid case %d (%+v) unexpectedly failed: %v", i, s)
	}
	extraInvalid := []ScheduleConfig{{Name: "bad-tz", DailyAt: "09:00", Timezone: "Mars/Olympus", Prompt: "x"}, {Name: "bad-runat", RunAt: "tomorrow morning", Prompt: "x"}, {Name: "neg-watch-timeout", EveryMinutes: 5, WatchCommand: "echo hi", WatchTimeoutSec: -1, Prompt: "x"}, {Name: "over-watch-timeout", EveryMinutes: 5, WatchCommand: "echo hi", WatchTimeoutSec: 301, Prompt: "x"}}
	for i, s := range extraInvalid {
		if err := s.Validate(); err == nil {
			t.Fatalf("extra invalid case %d (%+v) should have failed Validate", i, s)
		}
	}
	if got := (ScheduleConfig{}).EffectiveWatchTimeoutSec(); got != DefaultRoutineWatchTimeoutSec {
		t.Fatalf("default EffectiveWatchTimeoutSec = %d, want %d", got, DefaultRoutineWatchTimeoutSec)
	}
	if got := (ScheduleConfig{WatchTimeoutSec: 12}).EffectiveWatchTimeoutSec(); got != 12 {
		t.Fatalf("explicit EffectiveWatchTimeoutSec = %d, want 12", got)
	}
	if got := (ScheduleConfig{WatchTimeoutSec: 999}).EffectiveWatchTimeoutSec(); got != MaxRoutineWatchTimeoutSec {
		t.Fatalf("clamped EffectiveWatchTimeoutSec = %d, want %d", got, MaxRoutineWatchTimeoutSec)
	}
	shLoc, err := ResolveLocation("Asia/Shanghai")
	tbMust(t, err)
	tLocal, err := ParseRunAt("2026-12-13 02:30", shLoc)
	tbMust(t, err)
	tRFC := tbVal(ParseRunAt("2026-12-13T02:30:00+08:00", shLoc))(t)
	tbFailIf(t, !tLocal.Equal(tRFC), "ParseRunAt local (%v) != RFC3339 (%v)", tLocal, tRFC)
	watchCfgPath, watchCfg := filepath.Join(cfgDir, "watch.json"), `{"bots":[{"id":"ops","schedules":[{"name":"Watch Env","everyMinutes":5,"watchCommand":"echo ${TEST_API_SECRET}","watchTimeoutSec":15,"timezone":"Asia/Shanghai","prompt":"check"}]}]}`
	tbMust(t, os.WriteFile(watchCfgPath, []byte(watchCfg), 0o600))
	loadedWatch, _ := tbVal2(Load(root, watchCfgPath))(t)
	gotWatch := loadedWatch.Bots[0].Schedules[0]
	tbFailIf(t, gotWatch.WatchCommand != "echo ${TEST_API_SECRET}" || gotWatch.WatchTimeoutSec != 15 || gotWatch.Timezone != "Asia/Shanghai", "unexpected loaded watch schedule: %+v", gotWatch)
}
func TestDesktopWorkerConfigAndHasDesktopModel(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	t.Setenv("TEST_DESK_MODEL", "anthropic/claude-haiku-4-5")
	cfgPath := filepath.Join(cfgDir, "bots.json")
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"desktopHarness":"opencode","desktopModel":"${TEST_DESK_MODEL}","bots":[{"id":"a"}]}`), 0o600))
	cfg, _ := tbVal2(Load(root, cfgPath))(t)
	tbFailIf(t, cfg.DesktopHarness != "opencode" || cfg.DesktopModel != "anthropic/claude-haiku-4-5", "unexpected desktop worker config: harness=%q model=%q", cfg.DesktopHarness, cfg.DesktopModel)
	tbFailNowIf(t, !HasDesktopModel(cfgPath), "expected HasDesktopModel=true")
	emptyPath := filepath.Join(cfgDir, "empty.json")
	tbMust(t, os.WriteFile(emptyPath, []byte(`{"bots":[{"id":"a"}]}`), 0o600))
	tbFailNowIf(t, HasDesktopModel(emptyPath), "expected HasDesktopModel=false when unset")
}
func TestDesktopConfigDefaults(t *testing.T) {
	var d DesktopConfig
	if d.EffectiveMode() != "auto" {
		t.Fatalf("expected default mode auto, got %q", d.EffectiveMode())
	}
	if d.EffectiveResolution() != "1440x900" {
		t.Fatalf("expected default resolution 1440x900, got %q", d.EffectiveResolution())
	}
	if d.EffectiveIdleFreezeMinutes() != 5 || d.EffectiveIdleStopMinutes() != 30 {
		t.Fatalf("unexpected default idle timers: freeze=%d stop=%d", d.EffectiveIdleFreezeMinutes(), d.EffectiveIdleStopMinutes())
	}
	tbFailNowIf(t, !d.ShouldStopOnlyWhenNoWindows(), "expected ShouldStopOnlyWhenNoWindows=true by default")
	disabled := false
	d = DesktopConfig{Mode: "virtual", Resolution: "1920x1080", IdleFreezeMinutes: -1, IdleStopMinutes: 10, StopOnlyWhenNoWindows: &disabled}
	tbFailIf(t, d.EffectiveMode() != "virtual" || d.EffectiveResolution() != "1920x1080" || d.EffectiveIdleFreezeMinutes() != 0 || d.EffectiveIdleStopMinutes() != 10 || d.ShouldStopOnlyWhenNoWindows(), "unexpected custom DesktopConfig values: %+v", d)
}
func TestBotAvatarAndColorValidation(t *testing.T) {
	for _, av := range []string{"", "blob", "pebble-1", "pebble-7", " CAT ", "sprout"} {
		got, err := NormalizeBotAvatar(av)
		tbFailIf(t, err != nil, "NormalizeBotAvatar(%q) unexpected error: %v", av, err)
		tbFailIf(t, av == " CAT " && got != "pebble-2", "expected pebble-2, got %q", got)
		tbFailIf(t, av == "sprout" && got != "pebble-7", "expected pebble-7, got %q", got)
	}
	tbFailNowIf(t, tbDrop1(NormalizeBotAvatar("robot")) == nil, "expected invalid avatar to fail")
	if got, err := NormalizeBotAvatar(" Pebble:K3F9A2QZ "); err != nil || got != "pebble:k3f9a2qz" {
		t.Fatalf("generated avatar = %q, %v", got, err)
	}
	for _, bad := range []string{"pebble:abc", "pebble:abc!def", "pebble:" + strings.Repeat("a", 25)} {
		if _, err := NormalizeBotAvatar(bad); err == nil {
			t.Fatalf("expected %q to fail", bad)
		}
	}
	for i := 0; i < 20; i++ {
		av := RandomBotAvatar()
		if got, err := NormalizeBotAvatar(av); err != nil || got != av {
			t.Fatalf("RandomBotAvatar() = %q is not valid: %q, %v", av, got, err)
		}
	}
	for _, c := range []string{"", " #D9774B ", "#10b981"} {
		got, err := NormalizeBotColor(c)
		tbFailIf(t, err != nil, "NormalizeBotColor(%q) unexpected error: %v", c, err)
		tbFailIf(t, c == " #D9774B " && got != "#d9774b", "expected #d9774b, got %q", got)
	}
	for _, bad := range []string{"red", "#fff", "#12345g"} {
		if _, err := NormalizeBotColor(bad); err == nil {
			t.Fatalf("expected invalid color %q to fail", bad)
		}
	}
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	badCfg := filepath.Join(cfgDir, "bad.json")
	tbMust(t, os.WriteFile(badCfg, []byte(`{"bots":[{"id":"a","avatar":"nope"}]}`), 0o600))
	tbFailNowIf(t, tbDrop2(Load(root, badCfg)) == nil, "expected Load to fail on invalid bot avatar")
	for _, tc := range []struct {
		in, want string
	}{
		{"", ""}, {"  Architect  ", "Architect"}, {"AI   Ops", "AI Ops"}, {"\u67b6\u6784\u5e08", "\u67b6\u6784\u5e08"}, {"1234567890123456", "1234567890123456"},
	} {
		if got, err := NormalizeBotTag(tc.in); err != nil || got != tc.want {
			t.Fatalf("NormalizeBotTag(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"12345678901234567", "line1\nline2", "tab\there"} {
		if _, err := NormalizeBotTag(bad); err == nil {
			t.Fatalf("expected invalid tag %q to fail", bad)
		}
	}
}
func TestBotDesktopTargetAndBrowserModeValidation(t *testing.T) {
	validTargets := []struct {
		in, want string
	}{
		{"", ""}, {" LOCAL ", "local"}, {"virtual:bot1", "virtual:bot1"}, {"local:virtual:bot_2", "virtual:bot_2"}, {"macbook-1", "macbook-1"}, {"linux-node.local:virtual:slot_a", "linux-node.local:virtual:slot_a"}, {"host:mac-mini", "host:mac-mini"}, {"HOST:macbook:virtual:pebble", "host:macbook:virtual:pebble"},
	}
	for _, tc := range validTargets {
		got, err := NormalizeDesktopTarget(tc.in)
		if err != nil {
			t.Fatalf("NormalizeDesktopTarget(%q) unexpected error: %v", tc.in, err)
		}
		tbFailIf(t, got != tc.want, "NormalizeDesktopTarget(%q) = %q, want %q", tc.in, got, tc.want)
	}
	for _, bad := range []string{"virtual:", "virtual:bad slot", "local:virtual:bad/slot", "node:other", "node:virtual:"} {
		if _, err := NormalizeDesktopTarget(bad); err == nil {
			t.Fatalf("expected NormalizeDesktopTarget(%q) to fail", bad)
		}
	}
	for _, tc := range []struct {
		in, want string
	}{
		{"", ""}, {"AUTO", ""}, {" isolated ", "isolated"}, {"Attach", "attach"},
	} {
		got, err := NormalizeBrowserMode(tc.in)
		if err != nil {
			t.Fatalf("NormalizeBrowserMode(%q) unexpected error: %v", tc.in, err)
		}
		tbFailIf(t, got != tc.want, "NormalizeBrowserMode(%q) = %q, want %q", tc.in, got, tc.want)
	}
	tbFailNowIf(t, tbDrop1(NormalizeBrowserMode("invalid")) == nil, "expected invalid browserMode to fail")
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath, raw := filepath.Join(cfgDir, "bots.json"), `{"bots":[{"id":"a","desktopTarget":"local:virtual:a","browserMode":"isolated"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	cfg, _ := tbVal2(Load(root, cfgPath))(t)
	tbFailIf(t, cfg.Bots[0].DesktopTarget != "virtual:a" || cfg.Bots[0].BrowserMode != "isolated" || cfg.Bots[0].EffectiveBrowserMode() != "isolated", "unexpected loaded bot config: %+v", cfg.Bots[0])
}
func TestPermissionModeValidationAndCompatibility(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"", ""}, {" AUTO ", "auto"}, {"Edit", "ask"}, {"edit", "ask"}, {"ASK", "ask"}, {"plan", "plan"},
	} {
		if got, err := NormalizePermissionMode(tc.in); err != nil || got != tc.want {
			t.Fatalf("NormalizePermissionMode(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	tbFailNowIf(t, tbDrop1(NormalizePermissionMode("yolo")) == nil, "expected invalid permissionMode to fail")
	falseVal, trueVal := false, true
	if got := (BotConfig{}).EffectivePermissionMode(); got != PermissionModeAuto {
		t.Fatalf("default EffectivePermissionMode = %q, want auto", got)
	}
	if got := (BotConfig{AutoApprove: &falseVal}).EffectivePermissionMode(); got != PermissionModeAsk {
		t.Fatalf("legacy autoApprove=false EffectivePermissionMode = %q, want ask", got)
	}
	tbFailNowIf(t, !(BotConfig{AutoApprove: &trueVal}).ShouldAutoApprove(), "expected autoApprove=true ShouldAutoApprove() == true")
	tbFailNowIf(t, (BotConfig{AutoApprove: &falseVal, PermissionMode: PermissionModePlan}).EffectivePermissionMode() != PermissionModePlan, "explicit permissionMode must override legacy autoApprove")
	if got := (BotConfig{PermissionMode: "edit"}).EffectivePermissionMode(); got != PermissionModeAsk {
		t.Fatalf("legacy edit EffectivePermissionMode = %q, want ask", got)
	}
	tbFailNowIf(t, (BotConfig{PermissionMode: "edit"}).ShouldAutoApprove(), "legacy edit mode must not return ShouldAutoApprove() == true")
	tbFailNowIf(t, tbDrop1(NormalizeRoutinePermissionMode("ask")) == nil, "routine permissionMode should reject ask")
	if got, err := NormalizeRoutinePermissionMode("PLAN"); err != nil || got != PermissionModePlan {
		t.Fatalf("NormalizeRoutinePermissionMode(PLAN) = (%q, %v)", got, err)
	}
	rootPerm := t.TempDir()
	cfgDirPerm := filepath.Join(rootPerm, "config")
	tbMust(t, os.MkdirAll(cfgDirPerm, 0o755))
	cfgPathPerm, rawPerm := filepath.Join(cfgDirPerm, "bots.json"), `{"defaultPermissionMode":"edit","bots":[{"id":"a"},{"id":"b","autoApprove":false},{"id":"c","permissionMode":"plan","schedules":[{"name":"s1","everyMinutes":10,"prompt":"check","permissionMode":"auto"}]}]}`
	tbMust(t, os.WriteFile(cfgPathPerm, []byte(rawPerm), 0o600))
	cfgPerm, _ := tbVal2(Load(rootPerm, cfgPathPerm))(t)
	tbFailIf(t, cfgPerm.DefaultPermissionMode != PermissionModeAsk, "legacy defaultPermissionMode=edit should normalize to ask, got %q", cfgPerm.DefaultPermissionMode)
	if cfgPerm.Bots[0].EffectivePermissionMode() != PermissionModeAsk {
		t.Fatalf("bot a should inherit normalized defaultPermissionMode=ask, got %q", cfgPerm.Bots[0].EffectivePermissionMode())
	}
	if cfgPerm.Bots[1].EffectivePermissionMode() != PermissionModeAsk {
		t.Fatalf("bot b with legacy autoApprove=false should resolve to ask, got %q", cfgPerm.Bots[1].EffectivePermissionMode())
	}
	if cfgPerm.Bots[2].EffectivePermissionMode() != PermissionModePlan || cfgPerm.Bots[2].Schedules[0].PermissionMode != PermissionModeAuto {
		t.Fatalf("bot c config mismatch: %+v", cfgPerm.Bots[2])
	}
}
func TestWorkspaceSkillProvisioningAndValidateModelID(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath, raw := filepath.Join(cfgDir, "bots.json"), `{"bots":[{"id":"oc","harness":"opencode"},{"id":"cl","harness":"claude"}]}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	cfg, _, err := Load(root, cfgPath)
	tbMust(t, err)
	for _, b := range cfg.Bots {
		sharedSkill := filepath.Join(b.Workspace, ".agents", "skills", PebbleSetupSkillName, "SKILL.md")
		data, err := os.ReadFile(sharedSkill)
		if err != nil {
			t.Fatalf("missing shared skill for bot %s: %v", b.ID, err)
		}
		if string(data) != PebbleSetupSkillText() {
			t.Fatalf("skill mismatch for bot %s", b.ID)
		}
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(cfg.Bots[1].Workspace, ".claude", "skills", PebbleSetupSkillName, "SKILL.md"))), "expected .claude skill for claude bot: %v")
	if _, err := os.Stat(filepath.Join(cfg.Bots[0].Workspace, ".claude", "skills", PebbleSetupSkillName, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("did not expect .claude skill for opencode bot, got err=%v", err)
	}
	skillText := PebbleSetupSkillText()
	tbFailIf(t, !strings.HasPrefix(skillText, "---\nname: pebble-setup\ndescription: ") || strings.Contains(skillText, "node_desktop"), "invalid pebble-setup SKILL.md frontmatter or stale reference")
	for _, valid := range []string{"", "sonnet", "openai/gpt-4o-mini", "anthropic/claude-sonnet-4-5"} {
		tbMustf(t, ValidateModelID(valid), "ValidateModelID(%q) unexpected error: %v", valid)
	}
	for _, invalid := range []string{"bad model", "bad\nmodel", "bad\tmodel", "bad\x00model", strings.Repeat("a", 257)} {
		if err := ValidateModelID(invalid); err == nil {
			t.Fatalf("expected ValidateModelID(%q) to fail", invalid)
		}
	}
}
func TestLegacyMigrationLookupEnvAndResolveBinary(t *testing.T) {
	t.Setenv("PEBBLE_TEST_KEY", "")
	t.Setenv("BOT_HUB_TEST_KEY", "legacy-val")
	if got := LookupEnv("PEBBLE_TEST_KEY", "BOT_HUB_TEST_KEY"); got != "legacy-val" {
		t.Fatalf("LookupEnv fallback = %q, want legacy-val", got)
	}
	t.Setenv("PEBBLE_TEST_KEY", "new-val")
	if got := LookupEnv("PEBBLE_TEST_KEY", "BOT_HUB_TEST_KEY"); got != "new-val" {
		t.Fatalf("LookupEnv primary = %q, want new-val", got)
	}
	binRoot := t.TempDir()
	binDir := filepath.Join(binRoot, "bin")
	tbMust(t, os.MkdirAll(binDir, 0o755))
	legacyBin := filepath.Join(binDir, "bot-hub")
	tbMust(t, os.WriteFile(legacyBin, []byte("#!/bin/sh\n"), 0o755))
	if got := ResolvePebbleBinary(binRoot); got != legacyBin {
		t.Fatalf("ResolvePebbleBinary fallback = %q, want %q", got, legacyBin)
	}
	pebbleBin := filepath.Join(binDir, "pebble")
	tbMust(t, os.WriteFile(pebbleBin, []byte("#!/bin/sh\n"), 0o755))
	if got := ResolvePebbleBinary(binRoot); got != pebbleBin {
		t.Fatalf("ResolvePebbleBinary primary = %q, want %q", got, pebbleBin)
	}
	root := t.TempDir()
	cfgDir, sharedDir, ws := filepath.Join(root, "config"), filepath.Join(root, "workspaces", "_shared"), filepath.Join(root, "workspaces", "ops")
	for _, dir := range []string{cfgDir, sharedDir, ws} {
		tbMust(t, os.MkdirAll(dir, 0o755))
	}
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(`{"http":{"apiToken":"tok-mig"},"bots":[{"id":"ops","name":"Ops"}]}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(sharedDir, LegacyPlatformInstructionsFilename), []byte("<!-- Managed by bot-hub; old -->\n# Bot Hub Platform Guide\n"), 0o644))
	legacyOC := `{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "bot-hub": { "type": "local" },
    "servers": {
      "bot-hub": { "type": "local", "command": ["/old/bot-hub", "mcp"], "environment": {"BOT_HUB_API_TOKEN": "tok-old"} },
      "custom": { "type": "local", "command": ["echo", "keep"] }
    }
  },
  "instructions": ["_shared/BOT_HUB.md", "custom.md"]
}`
	tbMust(t, os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(legacyOC), 0o600))
	tbMust(t, tbDrop2(Load(root, "")))
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(sharedDir, PlatformInstructionsFilename))), "expected _shared/PEBBLE.md created: %v")
	if _, err := os.Stat(filepath.Join(sharedDir, LegacyPlatformInstructionsFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected managed legacy _shared/BOT_HUB.md cleaned up, got err=%v", err)
	}
	ocRaw := tbVal(os.ReadFile(filepath.Join(ws, "opencode.json")))(t)
	var ocDoc struct {
		MCP struct {
			Servers map[string]struct {
				Environment map[string]string `json:"environment"`
			} `json:"servers"`
		} `json:"mcp"`
		Instructions []string `json:"instructions"`
	}
	tbMust(t, json.Unmarshal(ocRaw, &ocDoc))
	tbFailIf(t, ocDoc.MCP.Servers["bot-hub"].Environment != nil, "expected legacy bot-hub server removed from opencode.json:\n%s", ocRaw)
	if _, hasLegacy := ocDoc.MCP.Servers["bot-hub"]; hasLegacy {
		t.Fatalf("expected legacy bot-hub key deleted from opencode.json:\n%s", ocRaw)
	}
	if _, hasPebble := ocDoc.MCP.Servers["pebble"]; !hasPebble {
		t.Fatalf("expected pebble server in opencode.json:\n%s", ocRaw)
	}
	if gotTok := ocDoc.MCP.Servers["pebble"].Environment["PEBBLE_API_TOKEN"]; gotTok != "" {
		t.Fatalf("opencode.json must NOT contain master apiToken on config.Load, got %q:\n%s", gotTok, ocRaw)
	}
	wsCtx, ok := ReadWorkspaceContext(ws)
	tbFailIf(t, !ok || wsCtx.BotID != "ops" || wsCtx.APIToken != "", "expected .pebble/context.json without master apiToken, got ok=%v ctx=%+v", ok, wsCtx)
	tbMust(t, EnsureOpenCodeMCPConfig(&BotConfig{ID: "ops", Workspace: ws}, &HubConfig{ProjectRoot: root, HTTP: HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok-mig"}}, "tok-mig"))
	ocRawMasterAttempt, _ := os.ReadFile(filepath.Join(ws, "opencode.json"))
	tbFailIf(t, strings.Contains(string(ocRawMasterAttempt), "tok-mig"), "EnsureOpenCodeMCPConfig must refuse non-scoped master token:\n%s", ocRawMasterAttempt)
	tbMust(t, EnsureOpenCodeMCPConfig(&BotConfig{ID: "ops", Workspace: ws}, &HubConfig{ProjectRoot: root, HTTP: HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "tok-mig"}}, ScopedTokenPrefix+"botscoped123"))
	ocRawScoped, _ := os.ReadFile(filepath.Join(ws, "opencode.json"))
	tbFailIf(t, !strings.Contains(string(ocRawScoped), ScopedTokenPrefix+"botscoped123") || strings.Contains(string(ocRawScoped), "tok-mig"), "expected hub-issued scoped token in opencode.json without master token:\n%s", ocRawScoped)
	if _, hasCustom := ocDoc.MCP.Servers["custom"]; !hasCustom {
		t.Fatalf("expected custom server preserved in opencode.json:\n%s", ocRaw)
	}
	if instrJoined := strings.Join(ocDoc.Instructions, ","); strings.Contains(instrJoined, "_shared/BOT_HUB.md") || !strings.Contains(instrJoined, "_shared/PEBBLE.md") || !strings.Contains(instrJoined, "custom.md") {
		t.Fatalf("unexpected migrated instructions: %v", ocDoc.Instructions)
	}
}
func TestDeviceTokensAndNodeConfigLoad(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	t.Setenv("DEV_TOK_ENV", "expanded-dev-tok")
	raw := `{
		"http": {
			"apiToken": "admin-tok",
			"deviceTokens": [
				{"id": "dev-1", "name": "Studio", "token": "${DEV_TOK_ENV}", "scopes": ["node:agent"]}
			]
		},
		"node": {
			"enabled": true,
			"id": "studio",
			"maxPermissionMode": "EDIT",
			"workspaces": [
				{"id": "repo", "name": "Repo", "path": "./repos/app", "isGit": true, "defaultBranch": "main"}
			]
		},
		"bots": [{"id": "a"}]
	}`
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(raw), 0o600))
	cfg, _ := tbVal2(Load(root, ""))(t, "Load failed: %v")
	if len(cfg.HTTP.DeviceTokens) != 1 || cfg.HTTP.DeviceTokens[0].Token != "expanded-dev-tok" {
		t.Fatalf("unexpected deviceTokens: %+v", cfg.HTTP.DeviceTokens)
	}
	tbFailIf(t, cfg.Node == nil || cfg.Node.MaxPermissionMode != PermissionModeAsk, "unexpected node config (expected legacy EDIT -> ask): %+v", cfg.Node)
	if wantPath := filepath.Join(root, "repos", "app"); len(cfg.Node.Workspaces) != 1 || cfg.Node.Workspaces[0].Path != wantPath {
		t.Fatalf("unexpected node workspaces: %+v (want path %q)", cfg.Node.Workspaces, wantPath)
	}
	badRaw := `{"node": {"maxPermissionMode": "superuser"}, "bots": [{"id": "a"}]}`
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(badRaw), 0o600))
	tbFailNowIf(t, tbDrop2(Load(root, "")) == nil, "expected invalid node.maxPermissionMode to fail Load")
}
func TestNodePriorityTierAndWeightConfigLoad(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	var nilNode *NodeConfig
	if nilNode.EffectivePriorityTier() != PeerPriorityStandard || nilNode.EffectivePriorityWeight() != 60 {
		t.Fatalf("unexpected nil NodeConfig priority defaults: tier=%q weight=%d", nilNode.EffectivePriorityTier(), nilNode.EffectivePriorityWeight())
	}
	raw := `{
		"node": {
			"enabled": true,
			"id": "workstation-1",
			"priorityTier": "PRIMARY",
			"priorityWeight": 120
		},
		"bots": [{"id": "a"}]
	}`
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(raw), 0o600))
	cfg, _, err := Load(root, "")
	tbFailIf(t, err != nil, "Load failed: %v", err)
	tbFailIf(t, cfg.Node.PriorityTier != PeerPriorityPrimary || cfg.Node.EffectivePriorityTier() != PeerPriorityPrimary || cfg.Node.EffectivePriorityWeight() != 120, "unexpected node priority config: %+v", cfg.Node)
	clientOnlyRaw := `{
		"node": {
			"id": "phone-1",
			"priorityTier": "client_only",
			"priorityWeight": 50
		},
		"bots": [{"id": "a"}]
	}`
	tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(clientOnlyRaw), 0o600))
	cfg, _, err = Load(root, "")
	tbFailIf(t, err != nil, "Load client_only failed: %v", err)
	if cfg.Node.EffectivePriorityTier() != PeerPriorityClientOnly || cfg.Node.EffectivePriorityWeight() != 0 {
		t.Fatalf("client_only must always yield weight 0, got tier=%q weight=%d", cfg.Node.EffectivePriorityTier(), cfg.Node.EffectivePriorityWeight())
	}
	for _, bad := range []string{`{"node": {"priorityTier": "supercomputer"}, "bots": [{"id": "a"}]}`, `{"node": {"priorityWeight": -5}, "bots": [{"id": "a"}]}`, `{"node": {"priorityWeight": 5000}, "bots": [{"id": "a"}]}`} {
		tbMust(t, os.WriteFile(filepath.Join(cfgDir, "bots.json"), []byte(bad), 0o600))
		if _, _, err := Load(root, ""); err == nil {
			t.Fatalf("expected invalid node priority config %s to fail Load", bad)
		}
	}
}
func TestWorkspaceAntiSelfLimitationAndBalancedCoordinatorGuide(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "workspaces", "designer")
	tbMust(t, os.MkdirAll(ws, 0o755))
	cfg, bot := &HubConfig{ProjectRoot: root, SharedDir: filepath.Join(root, "workspaces", "_shared"), HTTP: HTTPConfig{Host: "127.0.0.1", Port: 3789}}, &BotConfig{ID: "designer", Name: "UI Designer", Description: "Visual design and UX reviews.", Workspace: ws}
	tbMustf(t, EnsureWorkspaceWithToken(bot, cfg, "", ""), "EnsureWorkspaceWithToken failed: %v")
	agentsRaw := tbVal(os.ReadFile(filepath.Join(ws, "AGENTS.md")))(t, "read AGENTS.md: %v")
	agentsStr := string(agentsRaw)
	tbFailIf(t, !strings.Contains(agentsStr, "use your available tools across domains") || !strings.Contains(agentsStr, "Pebble's interactive tools"), "default AGENTS.md missing cross-domain escalation rule:\n%s", agentsStr)
	plat := PlatformInstructionsText()
	tbFailIf(t, !strings.Contains(plat, "pebble task spawn --delivery wake") || !strings.Contains(plat, "pebble ripple") || !strings.Contains(plat, "--role reviewer") || !strings.Contains(plat, "isolated worktrees") || !strings.Contains(plat, "Resolve blockers or propose concrete options") || !strings.Contains(plat, `defaults to `+"`"+`delivery="wake"`+"`"), "PlatformInstructionsText missing tiered coordinator guidance:\n%s", plat)
	tbFailIf(t, !strings.Contains(plat, "IM Reply Style") || !strings.Contains(plat, "plain-language outcome") || !strings.Contains(plat, "2-4 short conversational lines") || !strings.Contains(plat, "Omit internal IDs") || !strings.Contains(plat, "sparingly"), "PlatformInstructionsText missing human-readable IM reply style guidance:\n%s", plat)
	tbFailIf(t, !strings.Contains(plat, "Real Task Dispatch & Default Landing") || !strings.Contains(plat, "1 normal feature/fix = 1 sub-task") || !strings.Contains(plat, "NEVER split by backend/Web/Apple/Android+merge") || !strings.Contains(plat, "NEVER stop at a memory memo or verbal Wave plan") || !strings.Contains(plat, "`dependsOn`") || !strings.Contains(plat, "task land --land-to-main --remove-worktree") || !strings.Contains(plat, "ripple start --land-to-main") || !strings.Contains(plat, "ripple close --cleanup-worktrees"), "PlatformInstructionsText missing min-granularity, anti-drop, or default landing rules:\n%s", plat)
	tbFailIf(t, len(plat) > 2200, "PlatformInstructionsText exceeded 2200-byte slim budget: got %d bytes", len(plat))
}
func TestBotDefaultTimeoutAndInheritedPersistence(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "config", "bots.json")
	cfg := &HubConfig{ProjectRoot: root, ConfigPath: cfgPath, SharedDir: filepath.Join(root, "workspaces", "_shared"), StateFile: filepath.Join(root, "state", "sessions.json"), Bots: []BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(root, "workspaces", "forge")}, {ID: "custom", Name: "Custom", Workspace: filepath.Join(root, "workspaces", "custom"), TimeoutSec: 600}}}
	NormalizeBot(&cfg.Bots[0], cfg)
	NormalizeBot(&cfg.Bots[1], cfg)
	tbFailIf(t, cfg.Bots[0].TimeoutSec != DefaultBotTimeoutSec || !cfg.Bots[0].TimeoutInherited, "expected default timeout %d (inherited=true), got %d (inherited=%v)", DefaultBotTimeoutSec, cfg.Bots[0].TimeoutSec, cfg.Bots[0].TimeoutInherited)
	tbFailIf(t, cfg.Bots[1].TimeoutSec != 600 || cfg.Bots[1].TimeoutInherited, "expected custom timeout 600 (inherited=false), got %d (inherited=%v)", cfg.Bots[1].TimeoutSec, cfg.Bots[1].TimeoutInherited)
	tbMustf(t, tbDrop1(SaveLocal(cfg)), "SaveLocal failed: %v")
	raw := tbVal(os.ReadFile(cfgPath))(t, "read saved bots.json: %v")
	var saved struct {
		Bots []struct {
			ID         string `json:"id"`
			TimeoutSec int    `json:"timeoutSec"`
		} `json:"bots"`
	}
	tbMustf(t, json.Unmarshal(raw, &saved), "unmarshal saved bots.json: %v")
	if len(saved.Bots) != 2 {
		t.Fatalf("saved bots len = %d, want 2", len(saved.Bots))
	}
	tbFailIf(t, saved.Bots[0].TimeoutSec != 0, "inherited timeout must not be persisted to bots.json, got %d", saved.Bots[0].TimeoutSec)
	tbFailIf(t, saved.Bots[1].TimeoutSec != 600, "explicit timeout must be persisted to bots.json, got %d", saved.Bots[1].TimeoutSec)
}

func TestEnsureOpenCodeMCPConfigPreservesScopedTokenOnEmptyReload(t *testing.T) {
	root := t.TempDir()
	ws := filepath.Join(root, "workspaces", "ops")
	tbMust(t, os.MkdirAll(ws, 0o755))
	cfg := &HubConfig{ProjectRoot: root, HTTP: HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "master-secret"}}
	bot := &BotConfig{ID: "ops", Workspace: ws}
	ocPath := filepath.Join(ws, "opencode.json")

	// Write a valid scoped token first.
	tok1 := ScopedTokenPrefix + "stable_tok_1"
	tbMust(t, EnsureOpenCodeMCPConfig(bot, cfg, tok1))
	beforeInfo, err := os.Stat(ocPath)
	tbMust(t, err)
	beforeRaw, err := os.ReadFile(ocPath)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(beforeRaw), tok1), "expected scoped token written:\n%s", beforeRaw)

	// Calling with empty scopedToken (as config.Load does) must preserve the valid pbl_s_* token without rewriting.
	tbMust(t, EnsureOpenCodeMCPConfig(bot, cfg, ""))
	afterInfo, err := os.Stat(ocPath)
	tbMust(t, err)
	afterRaw, err := os.ReadFile(ocPath)
	tbMust(t, err)
	tbFailIf(t, string(afterRaw) != string(beforeRaw), "EnsureOpenCodeMCPConfig with empty token mutated opencode.json:\nbefore:\n%s\nafter:\n%s", beforeRaw, afterRaw)
	tbFailIf(t, !os.SameFile(beforeInfo, afterInfo), "EnsureOpenCodeMCPConfig rewrote opencode.json unnecessarily when scoped token was already valid")

	// Pre-existing PEBBLE_API_TOKEN_FILE must also be preserved on empty reload, while non-scoped master tokens are stripped.
	rawWithFileAndMaster := `{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "pebble": {
        "type": "local",
        "command": ["pebble", "mcp"],
        "environment": {
          "PEBBLE_API_TOKEN": "master-secret",
          "PEBBLE_API_TOKEN_FILE": "/tmp/bot.token"
        }
      }
    }
  },
  "instructions": ["_shared/PEBBLE.md"]
}
`
	tbMust(t, os.WriteFile(ocPath, []byte(rawWithFileAndMaster), 0o600))
	tbMust(t, EnsureOpenCodeMCPConfig(bot, cfg, ""))
	cleanedRaw, err := os.ReadFile(ocPath)
	tbMust(t, err)
	tbFailIf(t, strings.Contains(string(cleanedRaw), "master-secret"), "EnsureOpenCodeMCPConfig must still strip non-scoped master token:\n%s", cleanedRaw)
	tbFailIf(t, !strings.Contains(string(cleanedRaw), `"/tmp/bot.token"`), "EnsureOpenCodeMCPConfig must preserve PEBBLE_API_TOKEN_FILE:\n%s", cleanedRaw)
}

func TestMeshConfigEffectiveListenAddr(t *testing.T) {
	var nilCfg *MeshConfig
	cases := []struct {
		name string
		cfg  *MeshConfig
		want string
	}{
		{name: "nil", cfg: nilCfg, want: ":4433"},
		{name: "empty", cfg: &MeshConfig{}, want: ":4433"},
		{name: "whitespace", cfg: &MeshConfig{ListenAddr: "   "}, want: ":4433"},
		{name: "explicit", cfg: &MeshConfig{ListenAddr: "127.0.0.1:14433"}, want: "127.0.0.1:14433"},
		{name: "explicit-zero", cfg: &MeshConfig{ListenAddr: ":0"}, want: ":0"},
	}
	for _, tc := range cases {
		if got := tc.cfg.EffectiveListenAddr(); got != tc.want {
			t.Fatalf("%s: EffectiveListenAddr() = %q, want %q", tc.name, got, tc.want)
		}
	}
}


