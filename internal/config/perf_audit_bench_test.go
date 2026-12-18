package config

import (
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkAuditPlatformInstructionsText(b *testing.B) {
	b.ReportAllocs()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = PlatformInstructionsText()
	}
	if len(sink) == 0 {
		b.Fatal("empty platform instructions")
	}
}

func BenchmarkAuditExpandEnv_NoRef(b *testing.B) {
	inputs := []string{
		"anthropic/claude-sonnet-4-5",
		"http://127.0.0.1:3789/api/v1/health",
		"sk-ant-plain-non-env-value-0123456789",
		"",
	}
	b.ReportAllocs()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = ExpandEnv(inputs[i&3])
	}
	_ = sink
}

func BenchmarkAuditExpandEnv_WithRef(b *testing.B) {
	b.Setenv("AUDIT_TEST_TOKEN", "secret-token-value-12345")
	b.Setenv("AUDIT_TEST_HOST", "hub.internal")
	input := "https://${AUDIT_TEST_HOST}:3789/auth?token=${AUDIT_TEST_TOKEN}"
	b.ReportAllocs()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = ExpandEnv(input)
	}
	if sink != "https://hub.internal:3789/auth?token=secret-token-value-12345" {
		b.Fatalf("unexpected ExpandEnv output: %q", sink)
	}
}

func BenchmarkAuditReadAPIToken_EnvRef(b *testing.B) {
	root := b.TempDir()
	cfgDir := filepath.Join(root, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		b.Fatal(err)
	}
	envContent := "PEBBLE_API_TOKEN=tok_audit_env_ref_987654\nOTHER_KEY=foo\nANOTHER_KEY=bar\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(envContent), 0o600); err != nil {
		b.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgContent := `{"http":{"host":"127.0.0.1","port":3789,"apiToken":"${PEBBLE_API_TOKEN}"}}`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		b.Fatal(err)
	}
	b.Setenv("PEBBLE_API_TOKEN", "tok_audit_env_ref_987654")
	// Warm up once
	if got := ReadAPIToken(cfgPath); got != "tok_audit_env_ref_987654" {
		b.Fatalf("unexpected token: %q", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ReadAPIToken(cfgPath); got != "tok_audit_env_ref_987654" {
			b.Fatalf("unexpected token: %q", got)
		}
	}
}

func BenchmarkAuditNormalizeCustomHarnesses(b *testing.B) {
	reserved := map[string]bool{"claude": true, "codex": true, "opencode": true}
	input := []CustomHarnessConfig{
		{
			ID:            "my-custom-agent",
			Label:         "My Custom Agent",
			Command:       "custom-cli",
			Args:          []string{"--mode", "agent", "--quiet"},
			Env:           map[string]string{"CUSTOM_API_KEY": "${CUSTOM_API_KEY}", "CUSTOM_REGION": "us-west-2", "LOG_LEVEL": "info"},
			ConfigDirFlag: "--config-dir",
			ConfigDir:     "custom-agent",
			DefaultModels: []string{"custom/fast", "custom/pro"},
		},
		{
			ID:            "local_llama_2",
			Label:         "Local Llama",
			Command:       "/usr/local/bin/llama-cli",
			Args:          []string{"--ctx-size", "32768"},
			Env:           map[string]string{"LLAMA_THREADS": "8", "LLAMA_CACHE": "1"},
			DefaultModels: []string{"llama-3.3-70b"},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := NormalizeCustomHarnesses(input, reserved)
		if err != nil || len(out) != 2 {
			b.Fatalf("unexpected error=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkAuditReadWorkspaceContext(b *testing.B) {
	ws := b.TempDir()
	bot := &BotConfig{ID: "assistant", Workspace: ws}
	cfg := &HubConfig{
		HTTP:       HTTPConfig{Host: "127.0.0.1", Port: 3789},
		ConfigPath: "/tmp/config/bots.json",
	}
	if err := EnsureWorkspaceContext(bot, cfg); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctx, ok := ReadWorkspaceContext(ws)
		if !ok || ctx.BotID != "assistant" {
			b.Fatalf("unexpected context: ok=%v ctx=%+v", ok, ctx)
		}
	}
}
