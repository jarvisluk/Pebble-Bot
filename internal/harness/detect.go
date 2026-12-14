package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type HarnessInstallInfo struct {
	Binary         string   `json:"binary"`
	Binaries       []string `json:"binaries,omitempty"`
	Command        string   `json:"command"`
	URL            string   `json:"url"`
	CanAutoInstall bool     `json:"canAutoInstall,omitempty"`
	RequiresLogin  bool     `json:"requiresLogin,omitempty"`
	Category       string   `json:"category,omitempty"`
	Summary        string   `json:"summary,omitempty"`
}

var (
	lookPathFunc     = exec.LookPath
	runAuthCheckFunc = defaultRunAuthCheck
	extraBinDirsFunc = defaultExtraBinDirs
)

func defaultRunAuthCheck(ctx context.Context, bin string, args ...string) (int, string, error) {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = augmentedEnv(nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if cctx.Err() != nil {
			return 1, string(out), cctx.Err()
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), string(out), err
		}
		return 1, string(out), err
	}
	return 0, string(out), nil
}

var harnessInstallMeta = map[string]HarnessInstallInfo{
	"opencode": {
		Binary:         "opencode",
		Command:        "curl -fsSL https://opencode.ai/install | bash",
		URL:            "https://opencode.ai",
		CanAutoInstall: true,
		RequiresLogin:  false,
		Category:       "recommended",
		Summary:        "No login · Built-in free models",
	},
	"codebuddy": {
		Binary:         "codebuddy",
		Command:        "npm install -g @tencent-ai/codebuddy-code",
		URL:            "https://www.codebuddy.ai",
		CanAutoInstall: true,
		RequiresLogin:  true,
		Category:       "recommended",
		Summary:        "WeChat QR · Direct in China",
	},
	"qoder": {
		Binary:         "qoderclicn",
		Binaries:       []string{"qoderclicn", "qoder"},
		Command:        "curl -fsSL https://qoder.com.cn/install | bash",
		URL:            "https://qoder.com",
		CanAutoInstall: true,
		RequiresLogin:  true,
		Category:       "recommended",
		Summary:        "Direct in China · No Node required",
	},
	"codex": {
		Binary:         "codex",
		Command:        "npm install -g @openai/codex",
		URL:            "https://developers.openai.com/codex/cli",
		CanAutoInstall: true,
		RequiresLogin:  true,
		Category:       "recommended",
		Summary:        "ChatGPT subscription",
	},
	"claude": {
		Binary:         "claude",
		Command:        "curl -fsSL https://claude.ai/install.sh | bash",
		URL:            "https://docs.anthropic.com/en/docs/claude-code",
		CanAutoInstall: true,
		RequiresLogin:  true,
		Category:       "recommended",
		Summary:        "Claude subscription",
	},
	"grok": {
		Binary:         "grok",
		Command:        "curl -fsSL https://x.ai/cli/install.sh | bash",
		URL:            "https://x.ai",
		CanAutoInstall: true,
		RequiresLogin:  true,
		Category:       "recommended",
		Summary:        "SuperGrok / X subscription",
	},
	"trae": {
		Binary:         "traecli",
		Command:        "",
		URL:            "https://www.trae.cn",
		CanAutoInstall: false,
		RequiresLogin:  false,
		Category:       "advanced",
		Summary:        "ByteDance Trae ACP",
	},
	"pi": {
		Binary:         "pi",
		Command:        "npm install -g @mariozechner/pi-coding-agent",
		URL:            "https://github.com/badlogic/pi-mono",
		CanAutoInstall: true,
		RequiresLogin:  false,
		Category:       "advanced",
		Summary:        "Lightweight CLI agent",
	},
	"dsh": {
		Binary:         "dsh",
		Command:        "",
		URL:            "https://github.com/deepseek-ai/deepseek-harness",
		CanAutoInstall: false,
		RequiresLogin:  false,
		Category:       "advanced",
		Summary:        "DeepSeek CLI",
	},
	"agy": {
		Binary:         "agy",
		Command:        "",
		CanAutoInstall: false,
		RequiresLogin:  false,
		Category:       "advanced",
		Summary:        "Antigravity CLI",
	},
}

func HarnessInstallMeta(kind string) HarnessInstallInfo {
	if info, ok := harnessInstallMeta[kind]; ok {
		return info
	}
	return HarnessInstallInfo{Binary: kind, Category: "advanced"}
}

func defaultExtraBinDirs() []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".qoder", "bin"),
			filepath.Join(home, ".grok", "bin"),
		)
	}
	dirs = append(dirs, platformExtraBinDirs()...)
	return dirs
}

func findBinary(bin string) (string, bool) {
	if bin == "" {
		return "", false
	}
	if p, err := lookPathFunc(bin); err == nil && p != "" {
		return p, true
	}
	names := binaryCandidateNames(bin)
	for _, dir := range extraBinDirsFunc() {
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, true
			}
		}
	}
	return "", false
}

func resolveBinaryFor(envKey, defaultName, configured string) (string, bool) {
	if envKey != "" {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			if info, err := os.Stat(v); err == nil && !info.IsDir() {
				return v, true
			}
			if p, ok := findBinary(v); ok {
				return p, true
			}
			return "", false
		}
	}
	if configured != "" && configured != defaultName {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured, true
		}
		if !filepath.IsAbs(configured) {
			if p, ok := findBinary(configured); ok {
				return p, true
			}
		}
	}
	return findBinary(defaultName)
}

func harnessBinEnvKey(kind string) string {
	switch kind {
	case "opencode":
		return "OPENCODE_BIN"
	case "claude":
		return "CLAUDE_BIN"
	case "codex":
		return "CODEX_BIN"
	case "pi":
		return "PI_BIN"
	case "dsh":
		return "DSH_BIN"
	case "agy":
		return "AGY_BIN"
	case "codebuddy":
		return "CODEBUDDY_BIN"
	case "qoder":
		return "QODER_BIN"
	case "trae":
		return "TRAE_BIN"
	case "grok":
		return "GROK_BIN"
	default:
		return ""
	}
}

type detectCacheEntry struct {
	installed bool
	binPath   string
	envSig    string
	fetched   time.Time
}

const detectCacheTTL = 30 * time.Second

var (
	detectCacheMu sync.Mutex
	detectCache   = make(map[string]detectCacheEntry)
)

func InvalidateDetectCache() {
	detectCacheMu.Lock()
	clear(detectCache)
	detectCacheMu.Unlock()
}

func detectCacheEnvSig(kind string) string {
	envVal := ""
	if envKey := harnessBinEnvKey(kind); envKey != "" {
		envVal = strings.TrimSpace(os.Getenv(envKey))
	}
	return envVal + "\x00" + os.Getenv("PATH") + "\x00" + os.Getenv("HOME")
}

func DetectHarnessCached(kind string) (installed bool, binPath string) {
	sig := detectCacheEnvSig(kind)
	detectCacheMu.Lock()
	if ent, ok := detectCache[kind]; ok && ent.envSig == sig && time.Since(ent.fetched) < detectCacheTTL {
		detectCacheMu.Unlock()
		return ent.installed, ent.binPath
	}
	detectCacheMu.Unlock()

	installed, binPath = DetectHarness(kind)

	detectCacheMu.Lock()
	detectCache[kind] = detectCacheEntry{
		installed: installed,
		binPath:   binPath,
		envSig:    sig,
		fetched:   time.Now(),
	}
	detectCacheMu.Unlock()
	return installed, binPath
}

func DetectHarness(kind string) (installed bool, binPath string) {
	if envKey := harnessBinEnvKey(kind); envKey != "" && strings.TrimSpace(os.Getenv(envKey)) != "" {
		if p, ok := resolveBinaryFor(envKey, "", ""); ok {
			return true, p
		}
		return false, ""
	}
	meta := HarnessInstallMeta(kind)
	candidates := meta.Binaries
	if len(candidates) == 0 && meta.Binary != "" {
		candidates = []string{meta.Binary}
	}
	for _, bin := range candidates {
		if p, ok := findBinary(bin); ok {
			return true, p
		}
	}
	return false, ""
}

func PreferredInstalledHarness() string {
	for _, kind := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy"} {
		if ok, _ := DetectHarness(kind); ok {
			return kind
		}
	}
	return ""
}

type authCacheEntry struct {
	status  string
	detail  string
	fetched time.Time
	ttl     time.Duration
}

type authInflightCall struct {
	done   chan struct{}
	status string
	detail string
}

var (
	authCacheMu  sync.Mutex
	authCache    = make(map[string]authCacheEntry)
	authInflight = make(map[string]*authInflightCall)
)

const (
	authCacheTTL        = 30 * time.Second
	authUnknownCacheTTL = 15 * time.Second
)

func InvalidateAuthCache() {
	authCacheMu.Lock()
	clear(authCache)
	authCacheMu.Unlock()
	InvalidateDetectCache()
}

func isTransientAuthCheckErr(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func DetectHarnessAuthCached(ctx context.Context, kind string) (string, string) {
	authCacheMu.Lock()
	if ent, ok := authCache[kind]; ok && time.Since(ent.fetched) < ent.ttl {
		authCacheMu.Unlock()
		return ent.status, ent.detail
	}
	if call, ok := authInflight[kind]; ok {
		authCacheMu.Unlock()
		if ctx != nil {
			select {
			case <-call.done:
				return call.status, call.detail
			case <-ctx.Done():
				return "unknown", "Auth check timed out"
			}
		}
		<-call.done
		return call.status, call.detail
	}
	call := &authInflightCall{done: make(chan struct{})}
	authInflight[kind] = call
	authCacheMu.Unlock()

	probeCtx := context.Background()
	if ctx != nil {
		if deadline, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			probeCtx, cancel = context.WithDeadline(context.Background(), deadline)
			defer cancel()
		}
	}

	status, detail := DetectHarnessAuth(probeCtx, kind)
	call.status = status
	call.detail = detail

	authCacheMu.Lock()
	delete(authInflight, kind)
	if ctx == nil || ctx.Err() == nil {
		ttl := authCacheTTL
		if status == "unknown" {
			ttl = authUnknownCacheTTL
		}
		authCache[kind] = authCacheEntry{status: status, detail: detail, fetched: time.Now(), ttl: ttl}
	}
	close(call.done)
	authCacheMu.Unlock()
	return status, detail
}

func DetectHarnessAuth(ctx context.Context, kind string) (status string, detail string) {
	meta := HarnessInstallMeta(kind)
	if !meta.RequiresLogin {
		return "ready", ""
	}
	installed, binPath := DetectHarness(kind)
	if !installed {
		return "unknown", "not installed"
	}

	home, _ := os.UserHomeDir()
	switch kind {
	case "claude":
		if strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if cfgDir := claudeConfigDir(); cfgDir != "" && nonEmptyFile(filepath.Join(cfgDir, ".credentials.json")) {
			return "ready", "Signed in"
		}
		if code, out, err := runAuthCheckFunc(ctx, binPath, "auth", "status"); err == nil && code == 0 {
			if claudeAuthOutputLoggedIn(out) {
				return "ready", "Signed in"
			}
		} else if isTransientAuthCheckErr(ctx, err) {
			return "unknown", "Auth check timed out"
		}
		return "needs_login", "Sign in to Claude account"

	case "codex":
		if strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if cfgDir := codexConfigDir(); cfgDir != "" && nonEmptyFile(filepath.Join(cfgDir, "auth.json")) {
			return "ready", "Signed in"
		}
		if code, out, err := runAuthCheckFunc(ctx, binPath, "login", "status"); err == nil && code == 0 {
			low := strings.ToLower(out)
			if !strings.Contains(low, "not logged in") {
				return "ready", "Signed in"
			}
		} else if isTransientAuthCheckErr(ctx, err) {
			return "unknown", "Auth check timed out"
		}
		return "needs_login", "Sign in to ChatGPT account"

	case "codebuddy":
		if strings.TrimSpace(os.Getenv("CODEBUDDY_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if home != "" && dirHasAuthFile(filepath.Join(home, ".codebuddy")) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in with WeChat or account"

	case "qoder":
		if strings.TrimSpace(os.Getenv("QODER_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if home != "" && dirHasAuthFile(filepath.Join(home, ".qoder")) {
			return "ready", "Signed in"
		}
		if code, out, err := runAuthCheckFunc(ctx, binPath, "auth", "status"); err == nil && code == 0 {
			low := strings.ToLower(out)
			if !strings.Contains(low, "not logged in") && !strings.Contains(low, "unauthenticated") {
				return "ready", "Signed in"
			}
		} else if isTransientAuthCheckErr(ctx, err) {
			return "unknown", "Auth check timed out"
		}
		return "needs_login", "Sign in to Qoder account"

	case "grok":
		if strings.TrimSpace(os.Getenv("XAI_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if home != "" && nonEmptyFile(filepath.Join(home, ".grok", "auth.json")) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to xAI / X account"

	default:
		return "ready", ""
	}
}

func claudeAuthOutputLoggedIn(out string) bool {
	trimmed := strings.TrimSpace(out)
	if strings.HasPrefix(trimmed, "{") {
		var parsed struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(trimmed), &parsed) == nil && parsed.LoggedIn != nil {
			return *parsed.LoggedIn
		}
	}
	low := strings.ToLower(out)
	if strings.Contains(low, "not logged in") ||
		strings.Contains(low, `"loggedin":false`) ||
		strings.Contains(low, `"loggedin": false`) {
		return false
	}
	return true
}

func nonEmptyFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 2
}

func dirHasAuthFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.Contains(name, "auth") || strings.Contains(name, "cred") || strings.Contains(name, "token") || strings.Contains(name, "session") {
			if nonEmptyFile(filepath.Join(dir, e.Name())) {
				return true
			}
		}
	}
	return false
}
