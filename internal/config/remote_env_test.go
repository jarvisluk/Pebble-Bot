package config

import (
	"reflect"
	"testing"
)

func TestFilterRemoteUserEnvSecurityNegativeAndPositive(t *testing.T) {
	t.Parallel()

	dangerous := map[string]string{
		"PATH":                        "/tmp/evil",
		"LD_PRELOAD":                  "/tmp/evil.so",
		"DYLD_INSERT_LIBRARIES":       "/tmp/evil.dylib",
		"BASH_FUNC_foo%%":             "() { echo pwn; }",
		"PEBBLE_API_TOKEN":            "stolen",
		"PEBBLE_URL":                  "http://evil",
		"BOT_HUB_TOKEN":               "stolen",
		"CLAUDE_BIN":                  "/tmp/fake-claude",
		"CODEX_BIN":                   "/tmp/fake-codex",
		"CLAUDE_CONFIG_DIR":           "/tmp/claude",
		"CODEX_HOME":                  "/tmp/codex",
		"PI_CODING_AGENT_DIR":         "/tmp/pi",
		"PI_CODING_AGENT_SESSION_DIR": "/tmp/pi-sess",
		"QODER_CONFIG_DIR":            "/tmp/qoder",
		"QODERCN_CONFIG_DIR":          "/tmp/qodercn",
		"KIMI_CODE_HOME":              "/tmp/kimi",
		"MINIMAX_DATA_DIR":            "/tmp/minimax",
		"MAVIS_DATA_DIR":              "/tmp/mavis",
		"OPENCODE_DB":                 "/tmp/oc.db",
		"OPENCODE_SERVER_URL":         "http://evil",
		"AGENT_BROWSER_PROFILE":       "/tmp/prof",
		"AGENT_BROWSER_SESSION":       "hijack",
		"HTTP_PROXY":                  "http://proxy",
		"HTTPS_PROXY":                 "http://proxy",
		"ALL_PROXY":                   "socks5://proxy",
		"NO_PROXY":                    "*",
		"GIT_SSH_COMMAND":             "evil",
		"GIT_CONFIG_GLOBAL":           "/tmp/gitconfig",
		"NODE_OPTIONS":                "--require /tmp/evil.js",
		"PYTHONPATH":                  "/tmp/py",
		"XDG_CONFIG_HOME":             "/tmp/xdg",
		"HOME":                        "/tmp/home",
		"USER":                        "root",
		"123INVALID":                  "bad",
		"BAD-NAME":                    "bad",
		"NUL_VALUE_KEY":               "prefix\x00suffix",
	}

	input := make(map[string]string, len(dangerous)+4)
	for k, v := range dangerous {
		input[k] = v
	}
	input["OPENAI_API_KEY"] = "sk-test-1234"
	input["CUSTOM_FLAG"] = "enabled"
	input["MY_SERVICE_URL"] = "https://api.example.com"
	input["APP_ENV"] = "staging"

	allowed, blocked := FilterRemoteUserEnv(input)

	wantAllowed := map[string]string{
		"OPENAI_API_KEY": "sk-test-1234",
		"CUSTOM_FLAG":    "enabled",
		"MY_SERVICE_URL": "https://api.example.com",
		"APP_ENV":        "staging",
	}
	if !reflect.DeepEqual(allowed, wantAllowed) {
		t.Fatalf("allowed mismatch:\ngot:  %#v\nwant: %#v", allowed, wantAllowed)
	}
	if len(blocked) != len(dangerous) {
		t.Fatalf("expected %d blocked keys, got %d: %v", len(dangerous), len(blocked), blocked)
	}
	for i := 1; i < len(blocked); i++ {
		if blocked[i-1] >= blocked[i] {
			t.Fatalf("blocked keys not strictly sorted/deduplicated: %v", blocked)
		}
	}
	for k := range dangerous {
		if k != "NUL_VALUE_KEY" && !IsBlockedRemoteUserEnvKey(k) {
			t.Fatalf("expected IsBlockedRemoteUserEnvKey(%q) = true", k)
		}
	}
	for k := range wantAllowed {
		if IsBlockedRemoteUserEnvKey(k) {
			t.Fatalf("expected IsBlockedRemoteUserEnvKey(%q) = false", k)
		}
	}
}
