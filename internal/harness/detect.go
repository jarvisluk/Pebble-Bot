package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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

var lookPathFunc, runAuthCheckFunc, extraBinDirsFunc = exec.LookPath, defaultRunAuthCheck, defaultExtraBinDirs

var (
	defaultLookPathPtr     = reflect.ValueOf(exec.LookPath).Pointer()
	defaultExtraBinDirsPtr = reflect.ValueOf(defaultExtraBinDirs).Pointer()
)

type extraBinDirsCacheEntry struct {
	home    string
	dirs    []string
	joined  string
	fetched time.Time
}

type binPathCacheKey struct {
	bin     string
	pathEnv string
	homeEnv string
}

type binPathCacheEntry struct {
	path    string
	found   bool
	fetched time.Time
}

var (
	extraBinDirsMu    sync.RWMutex
	extraBinDirsEntry extraBinDirsCacheEntry

	binPathCacheMu sync.RWMutex
	binPathCache   = make(map[binPathCacheKey]binPathCacheEntry)
)

func defaultRunAuthCheck(ctx context.Context, bin string, args ...string) (int, string, error) {
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = augmentedEnv(nil)
	configureContextCommand(cmd)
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
	"opencode":  {Binary: "opencode", Command: "curl -fsSL https://opencode.ai/install | bash", URL: "https://opencode.ai", CanAutoInstall: true, RequiresLogin: false, Category: "recommended", Summary: "No login · Built-in free models"},
	"codebuddy": {Binary: "codebuddy", Command: "npm install -g @tencent-ai/codebuddy-code", URL: "https://www.codebuddy.ai", CanAutoInstall: true, RequiresLogin: true, Category: "recommended", Summary: "WeChat QR · Direct in China"},
	"qoder":     {Binary: "qoderclicn", Binaries: []string{"qodercli", "qoderclicn", "qoder", "qodercn"}, Command: "curl -fsSL https://qoder.com.cn/install | bash", URL: "https://qoder.com", CanAutoInstall: true, RequiresLogin: true, Category: "recommended", Summary: "Direct in China · No Node required"},
	"codex":     {Binary: "codex", Command: "npm install -g @openai/codex", URL: "https://developers.openai.com/codex/cli", CanAutoInstall: true, RequiresLogin: true, Category: "recommended", Summary: "ChatGPT subscription"},
	"claude":    {Binary: "claude", Command: "curl -fsSL https://claude.ai/install.sh | bash", URL: "https://docs.anthropic.com/en/docs/claude-code", CanAutoInstall: true, RequiresLogin: true, Category: "recommended", Summary: "Claude subscription"},
	"grok":      {Binary: "grok", Command: "curl -fsSL https://x.ai/cli/install.sh | bash", URL: "https://x.ai", CanAutoInstall: true, RequiresLogin: true, Category: "recommended", Summary: "SuperGrok / X subscription"},
	"trae":      {Binary: "traecli", Command: "", URL: "https://www.trae.cn", CanAutoInstall: false, RequiresLogin: true, Category: "advanced", Summary: "ByteDance Trae ACP"},
	"pi":        {Binary: "pi", Command: "npm install -g @earendil-works/pi-coding-agent", URL: "https://pi.dev", CanAutoInstall: true, RequiresLogin: false, Category: "advanced", Summary: "Lightweight CLI agent"},
	"dsh":       {Binary: "dsh", Command: "npm install -g @deepseek-ai/dsh", URL: "https://github.com/deepseek-ai/deepseek-harness", CanAutoInstall: true, RequiresLogin: false, Category: "advanced", Summary: "DeepSeek CLI"},
	"agy":       {Binary: "agy", Command: "", CanAutoInstall: false, RequiresLogin: false, Category: "advanced", Summary: "Antigravity CLI"},
	"copilot":   {Binary: "copilot", Command: "npm install -g @github/copilot", URL: "https://docs.github.com/en/copilot/how-tos/use-copilot-agents/use-copilot-cli", CanAutoInstall: true, RequiresLogin: true, Category: "advanced", Summary: "GitHub Copilot subscription"},
	"kimi":      {Binary: "kimi", Command: "curl -fsSL https://code.kimi.com/kimi-code/install.sh | bash", URL: "https://www.kimi.com/code", CanAutoInstall: true, RequiresLogin: true, Category: "advanced", Summary: "Moonshot Kimi Code ACP"},
	"qwen":      {Binary: "qwen", Command: "npm install -g @qwen-code/qwen-code", URL: "https://github.com/QwenLM/qwen-code", CanAutoInstall: true, RequiresLogin: true, Category: "advanced", Summary: "Alibaba Qwen Code ACP"},
	"minimax":   {Binary: "mcode", Binaries: []string{"mcode", "minimax-code", "minimax"}, Command: "curl -fsSL https://filecdn.minimax.chat/public/install.sh | bash", URL: "https://github.com/MiniMax-AI/minimax-code", CanAutoInstall: true, RequiresLogin: true, Category: "advanced", Summary: "MiniMax Code ACP"},
}

func isBashCurlAutoInstallTarget(kind string) bool {
	switch kind {
	case "opencode", "qoder", "claude", "grok", "kimi", "minimax":
		return true
	default:
		return false
	}
}

func harnessInstallMetaForOS(kind, goos string) HarnessInstallInfo {
	if info, ok := harnessInstallMeta[kind]; ok {
		if goos == "windows" && isBashCurlAutoInstallTarget(kind) {
			info.CanAutoInstall = false
		}
		return info
	}
	return HarnessInstallInfo{Binary: kind, Category: "advanced"}
}

func HarnessInstallMeta(kind string) HarnessInstallInfo {
	return harnessInstallMetaForOS(kind, runtime.GOOS)
}
func defaultExtraBinDirs() []string {
	dirs, _ := defaultExtraBinDirsCached()
	return dirs
}

func defaultExtraBinDirsCached() ([]string, string) {
	home, _ := os.UserHomeDir()
	now := time.Now()
	extraBinDirsMu.RLock()
	if extraBinDirsEntry.fetched != (time.Time{}) && extraBinDirsEntry.home == home && now.Sub(extraBinDirsEntry.fetched) < detectCacheTTL {
		dirs, joined := extraBinDirsEntry.dirs, extraBinDirsEntry.joined
		extraBinDirsMu.RUnlock()
		return dirs, joined
	}
	extraBinDirsMu.RUnlock()

	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".qoder", "bin"),
			filepath.Join(home, ".qoder-cn", "bin"),
			filepath.Join(home, ".grok", "bin"),
			filepath.Join(home, ".copilot", "bin"),
			filepath.Join(home, ".kimi", "bin"),
			filepath.Join(home, ".qwen", "bin"),
			filepath.Join(home, ".minimax-code", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".fnm", "current", "bin"),
			filepath.Join(home, ".asdf", "shims"),
			filepath.Join(home, ".mise", "shims"),
			filepath.Join(home, ".bun", "bin"),
		)
		if nvmBins, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil && len(nvmBins) > 0 {
			sort.Sort(sort.Reverse(sort.StringSlice(nvmBins)))
			dirs = append(dirs, nvmBins...)
		}
	}
	dirs = append(dirs, platformExtraBinDirs()...)
	dirs = dirs[:len(dirs):len(dirs)]
	joined := strings.Join(dirs, string(os.PathListSeparator))

	extraBinDirsMu.Lock()
	extraBinDirsEntry = extraBinDirsCacheEntry{home: home, dirs: dirs, joined: joined, fetched: now}
	extraBinDirsMu.Unlock()
	return dirs, joined
}
func findBinary(bin string) (string, bool) {
	if bin == "" {
		return "", false
	}
	useCache := reflect.ValueOf(lookPathFunc).Pointer() == defaultLookPathPtr &&
		reflect.ValueOf(extraBinDirsFunc).Pointer() == defaultExtraBinDirsPtr
	var key binPathCacheKey
	if useCache {
		key = binPathCacheKey{bin: bin, pathEnv: os.Getenv("PATH"), homeEnv: os.Getenv("HOME")}
		binPathCacheMu.RLock()
		if ent, ok := binPathCache[key]; ok && time.Since(ent.fetched) < detectCacheTTL {
			binPathCacheMu.RUnlock()
			return ent.path, ent.found
		}
		binPathCacheMu.RUnlock()
	}
	path, found := findBinaryUncached(bin)
	if useCache {
		binPathCacheMu.Lock()
		binPathCache[key] = binPathCacheEntry{path: path, found: found, fetched: time.Now()}
		binPathCacheMu.Unlock()
	}
	return path, found
}
func findBinaryUncached(bin string) (string, bool) {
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
	case "copilot":
		return "COPILOT_BIN"
	case "kimi":
		return "KIMI_BIN"
	case "qwen":
		return "QWEN_BIN"
	case "minimax":
		return "MINIMAX_BIN"
	default:
		return ""
	}
}

type detectCacheEntry struct {
	installed                         bool
	binPath, envVal, pathEnv, homeEnv string
	fetched                           time.Time
}

type DetectCacheStatsSnapshot struct {
	Hits          int64 `json:"hits"`
	Misses        int64 `json:"misses"`
	Invalidations int64 `json:"invalidations"`
}

const detectCacheTTL = 30 * time.Second

var detectCacheMu sync.RWMutex
var detectCache = make(map[string]detectCacheEntry)
var (
	detectCacheHits          atomic.Int64
	detectCacheMisses        atomic.Int64
	detectCacheInvalidations atomic.Int64
)

func DetectCacheStats() DetectCacheStatsSnapshot {
	return DetectCacheStatsSnapshot{
		Hits:          detectCacheHits.Load(),
		Misses:        detectCacheMisses.Load(),
		Invalidations: detectCacheInvalidations.Load(),
	}
}

func ResetDetectCacheStatsForTest() {
	detectCacheHits.Store(0)
	detectCacheMisses.Store(0)
	detectCacheInvalidations.Store(0)
}

func InvalidateDetectCache() {
	detectCacheMu.Lock()
	clear(detectCache)
	detectCacheMu.Unlock()
	extraBinDirsMu.Lock()
	extraBinDirsEntry = extraBinDirsCacheEntry{}
	extraBinDirsMu.Unlock()
	binPathCacheMu.Lock()
	clear(binPathCache)
	binPathCacheMu.Unlock()
	detectCacheInvalidations.Add(1)
}
func DetectHarnessCached(kind string) (installed bool, binPath string) {
	envVal := ""
	if envKey := harnessBinEnvKey(kind); envKey != "" {
		envVal = strings.TrimSpace(os.Getenv(envKey))
	}
	pathEnv, homeEnv := os.Getenv("PATH"), os.Getenv("HOME")
	detectCacheMu.RLock()
	ent, ok := detectCache[kind]
	detectCacheMu.RUnlock()
	if ok && ent.envVal == envVal && ent.pathEnv == pathEnv && ent.homeEnv == homeEnv && time.Since(ent.fetched) < detectCacheTTL {
		detectCacheHits.Add(1)
		return ent.installed, ent.binPath
	}
	detectCacheMisses.Add(1)
	installed, binPath = DetectHarness(kind)
	detectCacheMu.Lock()
	detectCache[kind] = detectCacheEntry{installed: installed, binPath: binPath, envVal: envVal, pathEnv: pathEnv, homeEnv: homeEnv, fetched: time.Now()}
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
	for _, kind := range []string{"opencode", "codebuddy", "qoder", "codex", "claude", "grok", "trae", "pi", "dsh", "agy", "copilot", "kimi", "qwen", "minimax"} {
		if ok, _ := DetectHarness(kind); ok {
			return kind
		}
	}
	return ""
}

type authCacheEntry struct {
	status, detail string
	fetched        time.Time
	ttl            time.Duration
}
type authInflightCall struct {
	done           chan struct{}
	status, detail string
	sync           bool
	gen            uint64
}

var authCacheMu sync.Mutex
var authCache, authInflight = make(map[string]authCacheEntry), make(map[string]*authInflightCall)
var authCacheGen uint64
var authSyncAll bool
var authSyncDone = make(map[string]bool)
var authColdWaitTimeout = 50 * time.Millisecond

const authCacheTTL, authUnknownCacheTTL = 5 * time.Minute, 15 * time.Second

func InvalidateAuthCache() {
	authCacheMu.Lock()
	authCacheGen++
	clear(authCache)
	clear(authInflight)
	authSyncAll = true
	clear(authSyncDone)
	authCacheMu.Unlock()
	InvalidateDetectCache()
}
func isTransientAuthCheckErr(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}
func startAuthProbeLocked(kind string, syncProbe bool, timeout time.Duration) *authInflightCall {
	call := &authInflightCall{done: make(chan struct{}), sync: syncProbe, gen: authCacheGen}
	authInflight[kind] = call
	go func() {
		bgCtx, bgCancel := context.WithTimeout(context.Background(), timeout)
		defer bgCancel()
		st, det := DetectHarnessAuth(bgCtx, kind)
		call.status, call.detail = st, det
		authCacheMu.Lock()
		if authInflight[kind] == call {
			delete(authInflight, kind)
		}
		if call.gen == authCacheGen {
			ttl := zzPick(st == "unknown", authUnknownCacheTTL, authCacheTTL)
			authCache[kind] = authCacheEntry{status: st, detail: det, fetched: time.Now(), ttl: ttl}
		}
		close(call.done)
		authCacheMu.Unlock()
	}()
	return call
}
func DetectHarnessAuthCached(ctx context.Context, kind string) (string, string) {
	authCacheMu.Lock()
	if ent, ok := authCache[kind]; ok {
		if time.Since(ent.fetched) < ent.ttl {
			authCacheMu.Unlock()
			return ent.status, ent.detail
		}
		// Stale-while-revalidate: serve the last known non-unknown status immediately
		// and refresh asynchronously so periodic TTL expiry never stalls HTTP APIs.
		if ent.status != "unknown" {
			if _, inflight := authInflight[kind]; !inflight {
				startAuthProbeLocked(kind, false, 5*time.Second)
			}
			authCacheMu.Unlock()
			return ent.status, ent.detail
		}
	}
	syncProbe := authSyncAll && !authSyncDone[kind]
	call, inflight := authInflight[kind]
	if !inflight {
		if syncProbe {
			authSyncDone[kind] = true
		}
		call = startAuthProbeLocked(kind, syncProbe, 5*time.Second)
	} else if syncProbe {
		call.sync = true
		authSyncDone[kind] = true
	}
	waitSync := syncProbe || call.sync
	authCacheMu.Unlock()

	if waitSync {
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

	// Cold-boot / non-invalidated cache miss: wait briefly so fast env/file checks
	// resolve immediately, but avoid stalling foreground HTTP callers behind slow
	// subprocess auth probes (e.g. `claude auth status`). The detached probe
	// finishes in the background and populates authCache for subsequent requests.
	waitCap := authColdWaitTimeout
	if waitCap <= 0 {
		select {
		case <-call.done:
			return call.status, call.detail
		default:
			return "unknown", "Checking authentication..."
		}
	}
	timer := time.NewTimer(waitCap)
	defer timer.Stop()
	if ctx != nil {
		select {
		case <-call.done:
			return call.status, call.detail
		case <-ctx.Done():
			return "unknown", "Auth check timed out"
		case <-timer.C:
			return "unknown", "Checking authentication..."
		}
	}
	select {
	case <-call.done:
		return call.status, call.detail
	case <-timer.C:
		return "unknown", "Checking authentication..."
	}
}
func DetectHarnessAuth(ctx context.Context, kind string) (status string, detail string) {
	if meta := HarnessInstallMeta(kind); !meta.RequiresLogin {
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
			if low := strings.ToLower(out); !strings.Contains(low, "not logged in") {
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
		var qoderDirs []string
		if d := strings.TrimSpace(os.Getenv("QODER_CONFIG_DIR")); d != "" {
			qoderDirs = append(qoderDirs, d)
		} else if home != "" {
			qoderDirs = append(qoderDirs, filepath.Join(home, ".qoder"))
		}
		if d := strings.TrimSpace(os.Getenv("QODERCN_CONFIG_DIR")); d != "" {
			qoderDirs = append(qoderDirs, d)
		} else if home != "" {
			qoderDirs = append(qoderDirs, filepath.Join(home, ".qoder-cn"))
		}
		for _, dir := range qoderDirs {
			if dirHasAuthFile(dir) {
				return "ready", "Signed in"
			}
		}
		if code, out, err := runAuthCheckFunc(ctx, binPath, "status", "-o", "json"); err == nil && code == 0 {
			if loggedIn, ok := qoderStatusOutputLoggedIn(out); ok {
				if loggedIn {
					return "ready", "Signed in"
				}
				return "needs_login", "Sign in to Qoder account"
			}
		} else if isTransientAuthCheckErr(ctx, err) {
			return "unknown", "Auth check timed out"
		}
		if code, out, err := runAuthCheckFunc(ctx, binPath, "auth", "status"); err == nil && code == 0 {
			if low := strings.ToLower(out); !strings.Contains(low, "not logged in") && !strings.Contains(low, "unauthenticated") {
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
	case "trae":
		if home != "" && dirHasAuthFile(filepath.Join(home, ".trae")) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to Trae account"
	case "copilot":
		if strings.TrimSpace(os.Getenv("COPILOT_GITHUB_TOKEN")) != "" || strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) != "" || strings.TrimSpace(os.Getenv("GH_TOKEN")) != "" {
			return "ready", "API Key"
		}
		if strings.TrimSpace(os.Getenv("COPILOT_PROVIDERS_CONFIG")) != "" || strings.TrimSpace(os.Getenv("COPILOT_PROVIDER_API_KEY")) != "" || strings.TrimSpace(os.Getenv("COPILOT_PROVIDER_TYPE")) != "" {
			return "ready", "BYOK"
		}
		if home != "" && dirHasAuthFile(filepath.Join(home, ".copilot")) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to GitHub Copilot"
	case "kimi":
		if strings.TrimSpace(os.Getenv("KIMI_API_KEY")) != "" || strings.TrimSpace(os.Getenv("MOONSHOT_API_KEY")) != "" {
			return "ready", "API Key"
		}
		kimiDir := strings.TrimSpace(os.Getenv("KIMI_CODE_HOME"))
		if kimiDir == "" && home != "" {
			kimiDir = filepath.Join(home, ".kimi")
		}
		if kimiDir != "" && (dirHasAuthFile(kimiDir) || nonEmptyFile(filepath.Join(kimiDir, "config.toml")) || nonEmptyFile(filepath.Join(kimiDir, "config.json"))) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to Kimi account"
	case "qwen":
		if strings.TrimSpace(os.Getenv("QWEN_API_KEY")) != "" || strings.TrimSpace(os.Getenv("DASHSCOPE_API_KEY")) != "" || strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) != "" {
			return "ready", "API Key"
		}
		if home != "" && (dirHasAuthFile(filepath.Join(home, ".qwen")) || nonEmptyFile(filepath.Join(home, ".qwen", "oauth_creds.json"))) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to Qwen account"
	case "minimax":
		if strings.TrimSpace(os.Getenv("MINIMAX_API_KEY")) != "" || strings.TrimSpace(os.Getenv("MCODE_PROVIDER_API_KEY")) != "" {
			return "ready", "API Key"
		}
		dataDir := strings.TrimSpace(os.Getenv("MINIMAX_DATA_DIR"))
		if dataDir == "" {
			dataDir = strings.TrimSpace(os.Getenv("MAVIS_DATA_DIR"))
		}
		if dataDir == "" && home != "" {
			dataDir = filepath.Join(home, ".minimax")
		}
		if dataDir != "" && dirHasAuthFile(dataDir) {
			return "ready", "Signed in"
		}
		return "needs_login", "Sign in to MiniMax account"
	default:
		return "ready", ""
	}
}
func qoderStatusOutputLoggedIn(out string) (loggedIn bool, ok bool) {
	trimmed := strings.TrimSpace(out)
	if start := strings.IndexByte(trimmed, '{'); start >= 0 {
		if end := strings.LastIndexByte(trimmed, '}'); end > start {
			var parsed struct {
				LoggedIn      *bool `json:"logged_in"`
				LoggedInCamel *bool `json:"loggedIn"`
			}
			if json.Unmarshal([]byte(trimmed[start:end+1]), &parsed) == nil {
				if parsed.LoggedIn != nil {
					return *parsed.LoggedIn, true
				}
				if parsed.LoggedInCamel != nil {
					return *parsed.LoggedInCamel, true
				}
			}
		}
	}
	return false, false
}
func claudeAuthOutputLoggedIn(out string) bool {
	if trimmed := strings.TrimSpace(out); strings.HasPrefix(trimmed, "{") {
		var parsed struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(trimmed), &parsed) == nil && parsed.LoggedIn != nil {
			return *parsed.LoggedIn
		}
	}
	if low := strings.ToLower(out); strings.Contains(low, "not logged in") || strings.Contains(low, `"loggedin":false`) || strings.Contains(low, `"loggedin": false`) {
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
		if name := strings.ToLower(e.Name()); strings.Contains(name, "auth") || strings.Contains(name, "cred") || strings.Contains(name, "token") || strings.Contains(name, "session") {
			if nonEmptyFile(filepath.Join(dir, e.Name())) {
				return true
			}
		}
	}
	return false
}
