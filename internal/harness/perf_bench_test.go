package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProviderFileCacheInvalidatesOnEdit(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "claude-cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(cfgDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	envMap := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}
	if got := claudeProviderFromEnvWithWorkspace("", envMap); got != "bedrock" {
		t.Fatalf("initial claude provider = %q, want bedrock", got)
	}
	// Update file with a new mtime and verify cache immediately reflects the edit.
	if err := os.WriteFile(settingsPath, []byte(`{"env":{"CLAUDE_CODE_USE_VERTEX":"1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(settingsPath, future, future)
	if got := claudeProviderFromEnvWithWorkspace("", envMap); got != "vertex" {
		t.Fatalf("updated claude provider = %q, want vertex", got)
	}

	codexDir := filepath.Join(tmp, "codex-cfg")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tomlPath := filepath.Join(codexDir, "config.toml")
	if err := os.WriteFile(tomlPath, []byte("model_provider = \"alpha\"\n[model_providers.alpha]\nbase_url = \"https://alpha.example.com/v1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	codexEnv := map[string]string{"CODEX_HOME": codexDir}
	if got := codexProviderFromEnv(codexEnv); got != "alpha.example.com" {
		t.Fatalf("initial codex provider = %q, want alpha.example.com", got)
	}
	if err := os.WriteFile(tomlPath, []byte("model_provider = \"beta\"\n[model_providers.beta]\nbase_url = \"https://beta.example.com/v1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tomlPath, future, future)
	if got := codexProviderFromEnv(codexEnv); got != "beta.example.com" {
		t.Fatalf("updated codex provider = %q, want beta.example.com", got)
	}
}

func TestExtractACPChunkTextAndToolDisplayNameEquivalence(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"type":"text","text":"hello"}`, "hello"},
		{`  {"type":"text","text":"spaced"}`, "spaced"},
		{`{"type":"image","text":"ignored"}`, ""},
		{`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`, "ab"},
		{`  [{"type":"text","text":"single-item"}]`, "single-item"},
		{``, ""},
	}
	for _, tc := range cases {
		if got := extractACPChunkText(json.RawMessage(tc.raw)); got != tc.want {
			t.Fatalf("extractACPChunkText(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if got := (acpSessionUpdate{Title: "read_file"}).toolDisplayName(); got != "read_file" {
		t.Fatalf("toolDisplayName single = %q", got)
	}
	if got := (acpSessionUpdate{Title: "  run\t\nshell   command  "}).toolDisplayName(); got != "run shell command" {
		t.Fatalf("toolDisplayName collapsed = %q", got)
	}
	if got := (acpSessionUpdate{Title: "   ", ToolName: "bash"}).toolDisplayName(); got != "bash" {
		t.Fatalf("toolDisplayName fallback = %q", got)
	}
}

func TestClassifyErrorPreFilterEquivalence(t *testing.T) {
	if got := ClassifyError(errors.New("HTTP/2 429"), "").Kind; got != ErrorKindUsageLimit {
		t.Fatalf("429 kind = %q, want usage_limit", got)
	}
	if got := ClassifyError(errors.New("status: 529 overloaded"), "").Kind; got != ErrorKindUsageLimit {
		t.Fatalf("529 kind = %q, want usage_limit", got)
	}
	if got := ClassifyError(errors.New("upstream [503]"), "").Kind; got != ErrorKindTransient {
		t.Fatalf("503 kind = %q, want transient", got)
	}
	if got := ClassifyError(errors.New("compile error: undefined foo"), "line 12").Kind; got != ErrorKindRuntime {
		t.Fatalf("runtime kind = %q, want runtime_error", got)
	}
}

func TestLookupModelPricingNormalizationEquivalence(t *testing.T) {
	p1, ok1 := LookupModelPricing("claude-opus-4.6")
	p2, ok2 := LookupModelPricing("anthropic/claude-opus-4-6-20260521-thinking")
	if !ok1 || !ok2 || p1 != p2 {
		t.Fatalf("pricing mismatch: (%v,%v) vs (%v,%v)", p1, ok1, p2, ok2)
	}
}

func BenchmarkResolveBinaryFor(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = resolveBinaryFor("CLAUDE_BIN", "claude", "")
	}
}

func BenchmarkAugmentedEnv(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = augmentedEnv(nil)
	}
}

func BenchmarkClaudeProviderFromEnvWithWorkspace(b *testing.B) {
	tmp := b.TempDir()
	cfgDir := filepath.Join(tmp, "claude-cfg")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wsDir, ".claude"), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com"}}`), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".claude", "settings.json"), []byte(`{"env":{"CLAUDE_CODE_USE_BEDROCK":"0"}}`), 0o600); err != nil {
		b.Fatal(err)
	}
	envMap := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = claudeProviderFromEnvWithWorkspace(wsDir, envMap)
	}
}

func BenchmarkCodexProviderFromEnv(b *testing.B) {
	tmp := b.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "config.toml"), []byte("model_provider = \"custom\"\n[model_providers.custom]\nbase_url = \"https://api.example.com/v1\"\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	envMap := map[string]string{"CODEX_HOME": tmp}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = codexProviderFromEnv(envMap)
	}
}

func BenchmarkClassifyError_Runtime(b *testing.B) {
	err := errors.New("exit status 1: unexpected syntax error while compiling module foo/bar.go")
	stderr := "build failed at line 42: undefined identifier processRequest in package service"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ClassifyError(err, stderr)
	}
}

func BenchmarkClassifyError_HTTP429(b *testing.B) {
	err := errors.New("request failed")
	stderr := `{"error":{"code":429,"message":"Too many requests, please retry later"}}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ClassifyError(err, stderr)
	}
}

func BenchmarkLookupModelPricing_Canonical(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = LookupModelPricing("claude-opus-4.6")
	}
}

func BenchmarkLookupModelPricing_AliasAndSuffix(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = LookupModelPricing("anthropic/claude-opus-4-6-20260521-thinking")
	}
}

func BenchmarkExtractACPChunkText_Array(b *testing.B) {
	raw := json.RawMessage(`[{"type":"text","text":"Hello, "},{"type":"text","text":"world!"}]`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = extractACPChunkText(raw)
	}
}

func BenchmarkExtractACPChunkText_Object(b *testing.B) {
	raw := json.RawMessage(`{"type":"text","text":"Streaming token chunk"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = extractACPChunkText(raw)
	}
}

func BenchmarkACPToolDisplayName(b *testing.B) {
	u := acpSessionUpdate{Title: "read_file", ToolName: "read_file", Kind: "tool"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = u.toolDisplayName()
	}
}
