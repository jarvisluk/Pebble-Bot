package config

import (
	"bot-hub/internal/vault"
	"sort"
	"strings"
)

// IsBlockedRemoteUserEnvKey reports whether key must never be injected as a
// user-supplied or Vault-supplied environment variable on a remote node.
// It combines POSIX/vault validation, Pebble control-plane protection,
// shell/loader/interpreter/proxy/git injection guards, and harness hijack guards.
func IsBlockedRemoteUserEnvKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || trimmed != key {
		return true
	}
	if err := vault.ValidateEnvVarName(trimmed); err != nil {
		return true
	}
	if IsBlockedVaultEnvKey(trimmed) {
		return true
	}
	u := cleanUpperASCII(trimmed)
	if u == "" {
		return true
	}
	for _, pfx := range []string{
		"PEBBLE_",
		"BOT_HUB_",
		"LD_",
		"DYLD_",
		"BASH_FUNC_",
		"PERL5",
		"PYTHON",
		"RUBY",
		"GIT_SSH",
		"GIT_CONFIG_",
		"SSL_CERT_",
		"AGENT_BROWSER_",
		"OPENCODE_SERVER_",
	} {
		if strings.HasPrefix(u, pfx) {
			return true
		}
	}
	if strings.HasSuffix(u, "_BIN") {
		return true
	}
	switch u {
	case "PATH", "HOME", "USER", "SHELL", "IFS", "ENV", "BASH_ENV",
		"ZDOTDIR", "PROMPT_COMMAND", "PS0", "PS1", "PS2", "PS3", "PS4",
		"FPATH", "CDPATH", "SHELLOPTS", "BASHOPTS",
		"NODE_OPTIONS", "NODE_PATH", "NODE_EXTRA_CA_CERTS",
		"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS",
		"GOFLAGS", "NPM_CONFIG_USERCONFIG", "PIP_CONFIG_FILE",
		"GIT_EXEC_PATH", "GIT_EXTERNAL_DIFF",
		"SSH_AUTH_SOCK", "SSH_ASKPASS",
		"EDITOR", "VISUAL", "PAGER",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"OPENSSL_CONF",
		"OPENCODE_DB",
		"CLAUDE_CONFIG_DIR",
		"CODEX_HOME",
		"PI_CODING_AGENT_DIR",
		"PI_CODING_AGENT_SESSION_DIR",
		"QODER_CONFIG_DIR",
		"QODERCN_CONFIG_DIR",
		"KIMI_CODE_HOME",
		"MINIMAX_DATA_DIR",
		"MAVIS_DATA_DIR",
		"XDG_CONFIG_HOME",
		"XDG_DATA_HOME",
		"APPDATA",
		"LOCALAPPDATA":
		return true
	}
	return false
}

// FilterRemoteUserEnv separates allowed remote user environment variables from
// keys rejected by IsBlockedRemoteUserEnvKey or invalid values (e.g. NUL bytes).
// Returned blocked keys are sorted and deduplicated; values are never logged or returned.
func FilterRemoteUserEnv(in map[string]string) (allowed map[string]string, blocked []string) {
	if len(in) == 0 {
		return nil, nil
	}
	allowed = make(map[string]string, len(in))
	blockedSeen := make(map[string]struct{})
	for k, v := range in {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if IsBlockedRemoteUserEnvKey(k) || vault.ValidateEnvValue(v) != nil {
			if _, dup := blockedSeen[k]; !dup {
				blockedSeen[k] = struct{}{}
				blocked = append(blocked, k)
			}
			continue
		}
		allowed[k] = v
	}
	if len(blocked) > 1 {
		sort.Strings(blocked)
	}
	if len(allowed) == 0 {
		return nil, blocked
	}
	return allowed, blocked
}
