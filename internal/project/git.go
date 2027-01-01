package project

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

type gitAuthConfig struct {
	BearerToken, CredEnvVar, ForceHTTPURL string
}

func httpInsteadOfOverride(rawURL string) (string, string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", "", false
	}
	prefix := scheme + "://" + u.Host + "/"
	return "url." + prefix + ".insteadOf", prefix, true
}

func isLikelySSHRewriteError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"port 22",
		"permission denied (publickey)",
		"host key verification failed",
		"ssh:",
		"kex_exchange_identification",
		"ssh_exchange_identification",
		"banner exchange",
		"closed by remote host",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

type gitExecEnv struct {
	extraEnv, secrets []string
	cleanup           func()
}

func prepareGitAuth(auth gitAuthConfig) (*gitExecEnv, error) {
	env := &gitExecEnv{cleanup: func() {}}
	var cfgPairs [][2]string
	if rawTok := strings.TrimSpace(auth.BearerToken); rawTok != "" {
		if strings.ContainsAny(rawTok, "\r\n\x00") {
			return nil, newError(ErrCodeInvalidConfig, "bearer token contains invalid newline or control characters", nil)
		}
		cfgPairs, env.secrets = append(cfgPairs, [2]string{"http.extraHeader", "Authorization: Bearer " + rawTok}), append(env.secrets, rawTok)
	}
	if envName := strings.TrimSpace(auth.CredEnvVar); envName != "" {
		if err := ValidateCredEnvVar(envName); err != nil {
			return nil, err
		}
		if rawVal := strings.TrimSpace(os.Getenv(envName)); rawVal != "" {
			if strings.ContainsAny(rawVal, "\r\n\x00") {
				return nil, newError(ErrCodeInvalidConfig, "credential env value contains invalid newline or control characters", nil)
			}
			user, pass := "x-access-token", rawVal
			if u, p, ok := strings.Cut(rawVal, ":"); ok && u != "" && p != "" {
				user, pass, env.secrets = u, p, append(env.secrets, rawVal, p)
				zzIf(!isGenericGitUsername(u), func() { env.secrets = append(env.secrets, u) })
			} else {
				env.secrets = append(env.secrets, rawVal)
			}
			tmpDir, err := os.MkdirTemp("", "pebble-askpass-*")
			if err != nil {
				return nil, fmt.Errorf("create askpass dir: %w", err)
			}
			_ = os.Chmod(tmpDir, 0o700)
			scriptPath, scriptBody := filepath.Join(tmpDir, "askpass.sh"), "#!/bin/sh\n"+"case \"$1\" in\n"+"  *Username*|*username*) printf '%s\\n' \"$PEBBLE_GIT_ASKPASS_USER\" ;;\n"+"  *) printf '%s\\n' \"$PEBBLE_GIT_ASKPASS_PASS\" ;;\n"+"esac\n"
			if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o700); err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, fmt.Errorf("write askpass script: %w", err)
			}
			askpassEnvPath := scriptPath
			zzIf(runtime.GOOS == "windows", func() { askpassEnvPath = filepath.ToSlash(scriptPath) })
			cfgPairs, env.extraEnv = append(cfgPairs, [2]string{"credential.helper", ""}), append(env.extraEnv, "GIT_ASKPASS="+askpassEnvPath, "PEBBLE_GIT_ASKPASS_USER="+user, "PEBBLE_GIT_ASKPASS_PASS="+pass)
			env.cleanup = func() { _ = os.RemoveAll(tmpDir) }
		}
	}
	if k, v, ok := httpInsteadOfOverride(auth.ForceHTTPURL); ok {
		cfgPairs = append(cfgPairs, [2]string{k, v})
	}
	if len(cfgPairs) > 0 {
		env.extraEnv = append(env.extraEnv, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfgPairs)))
		for i, kv := range cfgPairs {
			env.extraEnv = append(env.extraEnv, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
		}
	}
	return env, nil
}
func isGenericGitUsername(u string) bool {
	switch strings.ToLower(strings.TrimSpace(u)) {
	case "git", "x-access-token", "oauth2", "x-oauth-basic", "token", "user", "username":
		return true
	default:
		return false
	}
}
func redactSecrets(s string, secrets []string) string {
	out := s
	for _, sec := range secrets {
		zzIf(len(sec) >= 4, func() { out = strings.ReplaceAll(out, sec, "[REDACTED]") })
	}
	return out
}
func buildSafeGitArgs(dir string, args ...string) []string {
	full := make([]string, 0, len(args)+10)
	full = append(full, "-c", "core.quotepath=false", "-c", "core.hooksPath="+os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never")
	zzIf(strings.TrimSpace(dir) != "", func() { full = append(full, "-C", dir) })
	full = append(full, args...)
	return full
}
func mergeGitEnv(extraEnv []string) []string {
	base := os.Environ()
	filtered := make([]string, 0, len(base)+len(extraEnv)+2)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "GIT_DIR", k == "GIT_WORK_TREE", k == "GIT_INDEX_FILE", k == "GIT_OBJECT_DIRECTORY", k == "GIT_ALTERNATE_OBJECT_DIRECTORIES", k == "GIT_TERMINAL_PROMPT", k == "GIT_CONFIG_COUNT", k == "GIT_CONFIG_PARAMETERS", k == "GIT_EXTERNAL_DIFF", k == "GIT_CURL_VERBOSE", k == "GIT_TRACE_CURL", k == "GIT_TRACE_CURL_NO_DATA", strings.HasPrefix(k, "GIT_CONFIG_KEY_"), strings.HasPrefix(k, "GIT_CONFIG_VALUE_"):
			continue
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered, "GIT_TERMINAL_PROMPT=0")
	filtered = append(filtered, extraEnv...)
	return filtered
}
func runGit(ctx context.Context, dir string, extraEnv, secrets []string, args ...string) (string, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	cmd := exec.CommandContext(ctx, "git", buildSafeGitArgs(dir, args...)...)
	procutil.HideWindowNoConsole(cmd)
	ConfigureGitProcessGroup(cmd)
	cmd.Env = mergeGitEnv(extraEnv)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if cmd.Process != nil {
			WaitGitProcessGroupExit(cmd.Process.Pid, 2*time.Second)
		}
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = strings.TrimSpace(stdout.String()) })
		zzIf(msg == "", func() { msg = err.Error() })
		msg = redactSecrets(msg, secrets)
		return "", newError(ErrCodeGitCommandFailed, fmt.Sprintf("git %s: %s", redactSecrets(strings.Join(args, " "), secrets), msg), err)
	}
	return strings.TrimRight(stdout.String(), "\r\n"), nil
}
func runGitReadOnly(ctx context.Context, dir string, args ...string) (string, error) {
	return runGit(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, nil, args...)
}

type boundedGitWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
	onExceed  func()
}

func (w *boundedGitWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.limit <= 0 {
		return w.buf.Write(p)
	}
	if rem := w.limit - w.buf.Len(); rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
			return len(p), nil
		}
		_, _ = w.buf.Write(p[:rem])
	}
	if !w.truncated {
		w.truncated = true
		zzIf(w.onExceed != nil, func() { w.onExceed() })
	}
	return len(p), nil
}
func runGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "git", buildSafeGitArgs(dir, args...)...)
	procutil.HideWindowNoConsole(cmd)
	ConfigureGitProcessGroup(cmd)
	cmd.Env = mergeGitEnv(extraEnv)
	out := &boundedGitWriter{limit: maxBytes, onExceed: cancel}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &stderr
	err := cmd.Run()
	out.mu.Lock()
	data, truncated := out.buf.Bytes(), out.truncated
	out.mu.Unlock()
	if truncated {
		return data, true, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		zzIf(msg == "", func() { msg = strings.TrimSpace(string(data)) })
		zzIf(msg == "", func() { msg = err.Error() })
		return nil, false, newError(ErrCodeGitCommandFailed, fmt.Sprintf("git %s: %s", strings.Join(args, " "), msg), err)
	}
	return data, false, nil
}
func evalCleanPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(abs)
}
