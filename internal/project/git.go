package project

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// gitAuthConfig supplies ephemeral, non-persisted credentials for a single git invocation.
type gitAuthConfig struct {
	BearerToken string
	CredEnvVar  string
}

type gitExecEnv struct {
	extraEnv []string
	secrets  []string
	cleanup  func()
}

// prepareGitAuth builds process-scoped environment variables for ephemeral authentication
// without ever writing tokens to .git/config or passing secrets via CLI arguments.
func prepareGitAuth(auth gitAuthConfig) (*gitExecEnv, error) {
	env := &gitExecEnv{
		cleanup: func() {},
	}

	var cfgPairs [][2]string
	if rawTok := strings.TrimSpace(auth.BearerToken); rawTok != "" {
		if strings.ContainsAny(rawTok, "\r\n\x00") {
			return nil, newError(ErrCodeInvalidConfig, "bearer token contains invalid newline or control characters", nil)
		}
		cfgPairs = append(cfgPairs, [2]string{"http.extraHeader", "Authorization: Bearer " + rawTok})
		env.secrets = append(env.secrets, rawTok)
	}

	if envName := strings.TrimSpace(auth.CredEnvVar); envName != "" {
		if err := ValidateCredEnvVar(envName); err != nil {
			return nil, err
		}
		if rawVal := strings.TrimSpace(os.Getenv(envName)); rawVal != "" {
			if strings.ContainsAny(rawVal, "\r\n\x00") {
				return nil, newError(ErrCodeInvalidConfig, "credential env value contains invalid newline or control characters", nil)
			}
			user := "x-access-token"
			pass := rawVal
			if u, p, ok := strings.Cut(rawVal, ":"); ok && u != "" && p != "" {
				user = u
				pass = p
				env.secrets = append(env.secrets, rawVal, p)
				if !isGenericGitUsername(u) {
					env.secrets = append(env.secrets, u)
				}
			} else {
				env.secrets = append(env.secrets, rawVal)
			}

			tmpDir, err := os.MkdirTemp("", "pebble-askpass-*")
			if err != nil {
				return nil, fmt.Errorf("create askpass dir: %w", err)
			}
			_ = os.Chmod(tmpDir, 0o700)

			// Use an injection-safe POSIX shell script on all platforms (Git for Windows executes
			// #!/bin/sh scripts via its bundled POSIX sh, avoiding cmd.exe %VAR% injection).
			scriptPath := filepath.Join(tmpDir, "askpass.sh")
			scriptBody := "#!/bin/sh\n" +
				"case \"$1\" in\n" +
				"  *Username*|*username*) printf '%s\\n' \"$PEBBLE_GIT_ASKPASS_USER\" ;;\n" +
				"  *) printf '%s\\n' \"$PEBBLE_GIT_ASKPASS_PASS\" ;;\n" +
				"esac\n"
			if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o700); err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, fmt.Errorf("write askpass script: %w", err)
			}

			askpassEnvPath := scriptPath
			if runtime.GOOS == "windows" {
				askpassEnvPath = filepath.ToSlash(scriptPath)
			}

			// Disable credential.helper only when an explicit credential env var is active
			// so git uses GIT_ASKPASS immediately instead of prompting system keychains.
			cfgPairs = append(cfgPairs, [2]string{"credential.helper", ""})
			env.extraEnv = append(env.extraEnv,
				"GIT_ASKPASS="+askpassEnvPath,
				"PEBBLE_GIT_ASKPASS_USER="+user,
				"PEBBLE_GIT_ASKPASS_PASS="+pass,
			)
			env.cleanup = func() {
				_ = os.RemoveAll(tmpDir)
			}
		}
	}

	if len(cfgPairs) > 0 {
		env.extraEnv = append(env.extraEnv, "GIT_CONFIG_COUNT="+strconv.Itoa(len(cfgPairs)))
		for i, kv := range cfgPairs {
			env.extraEnv = append(env.extraEnv,
				fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]),
				fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]),
			)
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
		if len(sec) >= 4 {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	return out
}

func buildSafeGitArgs(dir string, args ...string) []string {
	full := make([]string, 0, len(args)+10)
	full = append(full,
		"-c", "core.quotepath=false",
		"-c", "core.hooksPath="+os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
	)
	if strings.TrimSpace(dir) != "" {
		full = append(full, "-C", dir)
	}
	full = append(full, args...)
	return full
}

func mergeGitEnv(extraEnv []string) []string {
	base := os.Environ()
	filtered := make([]string, 0, len(base)+len(extraEnv)+2)
	// Strip ambient Git environment variables that can hijack repo paths, inject config,
	// execute external diff helpers, or leak Authorization headers into curl traces.
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "GIT_DIR", k == "GIT_WORK_TREE", k == "GIT_INDEX_FILE", k == "GIT_OBJECT_DIRECTORY",
			k == "GIT_ALTERNATE_OBJECT_DIRECTORIES", k == "GIT_TERMINAL_PROMPT",
			k == "GIT_CONFIG_COUNT", k == "GIT_CONFIG_PARAMETERS", k == "GIT_EXTERNAL_DIFF",
			k == "GIT_CURL_VERBOSE", k == "GIT_TRACE_CURL", k == "GIT_TRACE_CURL_NO_DATA",
			strings.HasPrefix(k, "GIT_CONFIG_KEY_"), strings.HasPrefix(k, "GIT_CONFIG_VALUE_"):
			continue
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered, "GIT_TERMINAL_PROMPT=0")
	filtered = append(filtered, extraEnv...)
	return filtered
}

func runGit(ctx context.Context, dir string, extraEnv []string, secrets []string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "git", buildSafeGitArgs(dir, args...)...)
	cmd.Env = mergeGitEnv(extraEnv)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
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
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
			return len(p), nil
		}
		_, _ = w.buf.Write(p[:rem])
	}
	if !w.truncated {
		w.truncated = true
		if w.onExceed != nil {
			w.onExceed()
		}
	}
	return len(p), nil
}

// runGitRaw executes git without trimming newlines and caps stdout at maxBytes.
func runGitRaw(ctx context.Context, dir string, extraEnv []string, maxBytes int, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "git", buildSafeGitArgs(dir, args...)...)
	cmd.Env = mergeGitEnv(extraEnv)
	out := &boundedGitWriter{
		limit:    maxBytes,
		onExceed: cancel,
	}
	var stderr bytes.Buffer
	cmd.Stdout = out
	cmd.Stderr = &stderr
	err := cmd.Run()

	out.mu.Lock()
	data := append([]byte(nil), out.buf.Bytes()...)
	truncated := out.truncated
	out.mu.Unlock()

	if truncated {
		return data, true, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		if msg == "" {
			msg = err.Error()
		}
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
