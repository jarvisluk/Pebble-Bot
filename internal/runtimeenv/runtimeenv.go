package runtimeenv

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	defaultBootstrapTimeout = 5 * time.Minute
	maxBootstrapOutputBytes = 16 * 1024
	binDetectCacheTTL       = 30 * time.Second
)

var defaultProbeBins = []string{
	"python3", "python", "uv", "pip3",
	"node", "npm", "pnpm", "bun",
	"ffmpeg", "ffprobe", "sox", "yt-dlp", "whisper",
	"git", "jq", "curl", "rg", "gh", "sqlite3",
	"docker", "go", "cargo", "rustc", "ruby",
}

var manifestFiles = []string{
	"pyproject.toml",
	"uv.lock",
	"requirements.txt",
	"requirements-dev.txt",
	"package.json",
	"package-lock.json",
	"pnpm-lock.yaml",
	"bun.lock",
	"bun.lockb",
	"Cargo.toml",
	"go.mod",
}

type BootstrapRequest struct {
	BotID         string
	Workdir       string
	SetupCommand  string
	ExtraEnv      map[string]string
	RedactSecrets []string
	Force         bool
	Timeout       time.Duration
}

type BootstrapResult struct {
	BotID       string `json:"botId,omitempty"`
	Ran         bool   `json:"ran"`
	Cached      bool   `json:"cached"`
	Skipped     bool   `json:"skipped,omitempty"`
	Command     string `json:"command,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Output      string `json:"output,omitempty"`
	DurationMs  int64  `json:"durationMs,omitempty"`
	CompletedAt string `json:"completedAt,omitempty"`
}

type PreflightRequest struct {
	BotID            string
	Workdir          string
	RequiresBins     []string
	SetupCommand     string
	EnvRefs          []string
	MissingEnvRefsFn func(refs []string) []string
}

type PortabilityIssue struct {
	Code     string `json:"code"`
	Field    string `json:"field"`
	Severity string `json:"severity"`
	Match    string `json:"match,omitempty"`
	Message  string `json:"message"`
}

type PreflightResult struct {
	Ready                 bool               `json:"ready"`
	MissingBins           []string           `json:"missingBins,omitempty"`
	MissingEnvRefs        []string           `json:"missingEnvRefs,omitempty"`
	PortabilityIssues     []PortabilityIssue `json:"portabilityIssues,omitempty"`
	BootstrapPending      bool               `json:"bootstrapPending,omitempty"`
	EffectiveSetupCommand string             `json:"effectiveSetupCommand,omitempty"`
	WorkspaceBinDirs      []string           `json:"workspaceBinDirs,omitempty"`
	CheckedAt             string             `json:"checkedAt"`
}

type bootstrapStamp struct {
	BotID       string `json:"botId"`
	Workdir     string `json:"workdir"`
	Command     string `json:"command"`
	Fingerprint string `json:"fingerprint"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	CompletedAt string `json:"completedAt"`
}

type cachedBootstrapStamp struct {
	size        int64
	modTimeNano int64
	stamp       bootstrapStamp
	valid       bool
}

type BootstrapManager struct {
	stateDir   string
	locksMu    sync.Mutex
	locks      map[string]*sync.Mutex
	stampMu    sync.RWMutex
	stampCache map[string]cachedBootstrapStamp
}

func NewBootstrapManager(stateDir string) *BootstrapManager {
	return &BootstrapManager{
		stateDir:   strings.TrimSpace(stateDir),
		locks:      make(map[string]*sync.Mutex),
		stampCache: make(map[string]cachedBootstrapStamp),
	}
}

func (m *BootstrapManager) lockFor(key string) *sync.Mutex {
	m.locksMu.Lock()
	defer m.locksMu.Unlock()
	if m.locks == nil {
		m.locks = make(map[string]*sync.Mutex)
	}
	mu := m.locks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		m.locks[key] = mu
	}
	return mu
}

func WorkspaceBinDirs(workdir string) []string {
	wd := strings.TrimSpace(workdir)
	if wd == "" {
		return nil
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{
			filepath.Join(wd, ".venv", "Scripts"),
			filepath.Join(wd, "venv", "Scripts"),
			filepath.Join(wd, "node_modules", ".bin"),
		}
	} else {
		candidates = []string{
			filepath.Join(wd, ".venv", "bin"),
			filepath.Join(wd, "venv", "bin"),
			filepath.Join(wd, "node_modules", ".bin"),
		}
	}
	out := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

func PrependPathEnv(env []string, dirs []string) []string {
	if len(dirs) == 0 {
		return env
	}
	cleanDirs := make([]string, 0, len(dirs))
	seen := make(map[string]struct{}, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if _, dup := seen[d]; dup {
			continue
		}
		seen[d] = struct{}{}
		cleanDirs = append(cleanDirs, d)
	}
	if len(cleanDirs) == 0 {
		return env
	}
	sep := string(os.PathListSeparator)
	pathIdx := -1
	curPath := ""
	for i, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			pathIdx = i
			curPath = entry[len("PATH="):]
			break
		}
		if runtime.GOOS == "windows" && len(entry) > 5 && strings.EqualFold(entry[:5], "PATH=") {
			pathIdx = i
			curPath = entry[5:]
			break
		}
	}
	if curPath != "" {
		for rest := curPath; ; {
			part, after, found := strings.Cut(rest, sep)
			part = strings.TrimSpace(part)
			if part != "" {
				if _, dup := seen[part]; !dup {
					seen[part] = struct{}{}
					cleanDirs = append(cleanDirs, part)
				}
			}
			if !found {
				break
			}
			rest = after
		}
	}
	nextVal := "PATH=" + strings.Join(cleanDirs, sep)
	if pathIdx >= 0 {
		out := append([]string(nil), env...)
		out[pathIdx] = nextVal
		return out
	}
	out := make([]string, len(env)+1)
	copy(out, env)
	out[len(env)] = nextVal
	return out
}

func LookPathWithWorkspace(bin, workdir string) (string, bool) {
	name := strings.TrimSpace(bin)
	if name == "" {
		return "", false
	}
	return lookPathWithDirs(name, WorkspaceBinDirs(workdir), os.Getenv("PATH"))
}

func lookPathWithDirs(name string, wsDirs []string, pathEnv string) (string, bool) {
	for _, dir := range wsDirs {
		cand := filepath.Join(dir, name)
		if isExecutableFile(cand) {
			return cand, true
		}
		if runtime.GOOS == "windows" {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				if isExecutableFile(cand + ext) {
					return cand + ext, true
				}
			}
		}
	}
	return cachedLookPath(name, pathEnv)
}

type lookPathEntry struct {
	path      string
	ok        bool
	checkedAt time.Time
}

const (
	maxBinCacheEntries          = 64
	maxLookPathCacheEntries     = 256
	maxManifestHashCacheEntries = 256
)

type lookPathKey struct {
	pathEnv string
	name    string
}

var (
	lookPathCacheMu sync.RWMutex
	lookPathCache   = make(map[lookPathKey]lookPathEntry)
)

func cachedLookPath(name, pathEnv string) (string, bool) {
	key := lookPathKey{pathEnv: pathEnv, name: name}
	now := time.Now()
	lookPathCacheMu.RLock()
	if ent, ok := lookPathCache[key]; ok && now.Sub(ent.checkedAt) < binDetectCacheTTL {
		lookPathCacheMu.RUnlock()
		return ent.path, ent.ok
	}
	lookPathCacheMu.RUnlock()

	p, err := exec.LookPath(name)
	found := err == nil && p != ""
	if !found {
		p = ""
	}
	lookPathCacheMu.Lock()
	if len(lookPathCache) >= maxLookPathCacheEntries {
		for k, v := range lookPathCache {
			if now.Sub(v.checkedAt) >= binDetectCacheTTL {
				delete(lookPathCache, k)
			}
		}
		if len(lookPathCache) >= maxLookPathCacheEntries {
			lookPathCache = make(map[lookPathKey]lookPathEntry, maxLookPathCacheEntries/2)
		}
	}
	lookPathCache[key] = lookPathEntry{path: p, ok: found, checkedAt: now}
	lookPathCacheMu.Unlock()
	return p, found
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

type binCacheEntry struct {
	at    time.Time
	found []string
}

type binDetectCall struct {
	wg    sync.WaitGroup
	found []string
}

type binCacheKey struct {
	workdir  string
	pathEnv  string
	candsKey string
}

var (
	binCacheMu             sync.RWMutex
	binCacheMap            = make(map[binCacheKey]binCacheEntry)
	binInFlight            = make(map[binCacheKey]*binDetectCall)
	sortedDefaultProbeBins []string
	defaultProbeBinsKey    string
)

func init() {
	seen := make(map[string]struct{}, len(defaultProbeBins))
	sortedDefaultProbeBins = make([]string, 0, len(defaultProbeBins))
	for _, b := range defaultProbeBins {
		if _, dup := seen[b]; !dup {
			seen[b] = struct{}{}
			sortedDefaultProbeBins = append(sortedDefaultProbeBins, b)
		}
	}
	sort.Strings(sortedDefaultProbeBins)
	defaultProbeBinsKey = strings.Join(sortedDefaultProbeBins, ",")
}

func DetectInstalledBins(extraCandidates []string, workdir string) []string {
	var cands []string
	var candsKey string
	if len(extraCandidates) == 0 {
		cands = sortedDefaultProbeBins
		candsKey = defaultProbeBinsKey
	} else {
		cands = make([]string, 0, len(sortedDefaultProbeBins)+len(extraCandidates))
		seen := make(map[string]struct{}, len(sortedDefaultProbeBins)+len(extraCandidates))
		for _, b := range sortedDefaultProbeBins {
			seen[b] = struct{}{}
			cands = append(cands, b)
		}
		added := false
		for _, b := range extraCandidates {
			b = strings.TrimSpace(b)
			if b == "" {
				continue
			}
			if _, dup := seen[b]; !dup {
				seen[b] = struct{}{}
				cands = append(cands, b)
				added = true
			}
		}
		if added {
			sort.Strings(cands)
			candsKey = strings.Join(cands, ",")
		} else {
			candsKey = defaultProbeBinsKey
		}
	}
	pathEnv := os.Getenv("PATH")
	cacheKey := binCacheKey{workdir: strings.TrimSpace(workdir), pathEnv: pathEnv, candsKey: candsKey}

	binCacheMu.RLock()
	if ent, ok := binCacheMap[cacheKey]; ok && time.Since(ent.at) < binDetectCacheTTL {
		out := append([]string(nil), ent.found...)
		binCacheMu.RUnlock()
		return out
	}
	binCacheMu.RUnlock()

	binCacheMu.Lock()
	if ent, ok := binCacheMap[cacheKey]; ok && time.Since(ent.at) < binDetectCacheTTL {
		out := append([]string(nil), ent.found...)
		binCacheMu.Unlock()
		return out
	}
	if call, ok := binInFlight[cacheKey]; ok {
		binCacheMu.Unlock()
		call.wg.Wait()
		return append([]string(nil), call.found...)
	}
	call := &binDetectCall{}
	call.wg.Add(1)
	binInFlight[cacheKey] = call
	binCacheMu.Unlock()

	wsDirs := WorkspaceBinDirs(workdir)
	found := make([]string, 0, len(cands))
	for _, b := range cands {
		if _, ok := lookPathWithDirs(b, wsDirs, pathEnv); ok {
			found = append(found, b)
		}
	}
	call.found = found

	now := time.Now()
	binCacheMu.Lock()
	delete(binInFlight, cacheKey)
	if len(binCacheMap) >= maxBinCacheEntries {
		for k, v := range binCacheMap {
			if now.Sub(v.at) >= binDetectCacheTTL {
				delete(binCacheMap, k)
			}
		}
		if len(binCacheMap) >= maxBinCacheEntries {
			binCacheMap = make(map[binCacheKey]binCacheEntry, maxBinCacheEntries/2)
		}
	}
	binCacheMap[cacheKey] = binCacheEntry{at: now, found: append([]string(nil), found...)}
	binCacheMu.Unlock()
	call.wg.Done()
	return found
}

func ResolveEffectiveSetupCommand(workdir, rawCmd string) string {
	cmd := strings.TrimSpace(rawCmd)
	if cmd == "" {
		return ""
	}
	if !strings.EqualFold(cmd, "auto") {
		return cmd
	}
	return ResolveAutoSetupCommand(workdir)
}

func ResolveAutoSetupCommand(workdir string) string {
	wd := strings.TrimSpace(workdir)
	if wd == "" {
		return ""
	}
	has := func(name string) bool {
		info, err := os.Stat(filepath.Join(wd, name))
		return err == nil && !info.IsDir()
	}
	uvChecked := false
	uvAvail := false
	hasUV := func() bool {
		if !uvChecked {
			uvChecked = true
			_, uvAvail = LookPathWithWorkspace("uv", wd)
		}
		return uvAvail
	}
	if has("uv.lock") && hasUV() {
		return "uv sync --frozen"
	}
	if has("pyproject.toml") {
		if hasUV() {
			return "uv sync"
		}
		if runtime.GOOS == "windows" {
			return "python -m venv .venv && .venv\\Scripts\\pip install -q -e ."
		}
		return "python3 -m venv .venv && .venv/bin/pip install -q -e ."
	}
	if has("requirements.txt") {
		if hasUV() {
			return "uv venv .venv && uv pip install --python .venv -r requirements.txt"
		}
		if runtime.GOOS == "windows" {
			return "python -m venv .venv && .venv\\Scripts\\pip install -q -r requirements.txt"
		}
		return "python3 -m venv .venv && .venv/bin/pip install -q -r requirements.txt"
	}
	if has("pnpm-lock.yaml") {
		return "pnpm install --frozen-lockfile"
	}
	if has("package-lock.json") {
		return "npm ci"
	}
	if has("package.json") {
		return "npm install"
	}
	return ""
}

type manifestHashEntry struct {
	size        int64
	modTimeNano int64
	sumHex      string
}

var (
	manifestHashMu    sync.RWMutex
	manifestHashCache = make(map[string]manifestHashEntry)
)

func cachedManifestSHA256Hex(fullPath string) (string, bool) {
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		return "", false
	}
	size, modNano := info.Size(), info.ModTime().UnixNano()
	manifestHashMu.RLock()
	if ent, ok := manifestHashCache[fullPath]; ok && ent.size == size && ent.modTimeNano == modNano {
		manifestHashMu.RUnlock()
		return ent.sumHex, true
	}
	manifestHashMu.RUnlock()

	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	sumHex := hex.EncodeToString(sum[:])

	manifestHashMu.Lock()
	if len(manifestHashCache) >= maxManifestHashCacheEntries {
		manifestHashCache = make(map[string]manifestHashEntry, maxManifestHashCacheEntries/2)
	}
	manifestHashCache[fullPath] = manifestHashEntry{size: size, modTimeNano: modNano, sumHex: sumHex}
	manifestHashMu.Unlock()
	return sumHex, true
}

func ComputeBootstrapFingerprint(workdir, effectiveCmd string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, runtime.GOOS)
	_, _ = io.WriteString(h, "/")
	_, _ = io.WriteString(h, runtime.GOARCH)
	_, _ = io.WriteString(h, "\ncmd:")
	_, _ = io.WriteString(h, strings.TrimSpace(effectiveCmd))
	_, _ = io.WriteString(h, "\n")
	wd := strings.TrimSpace(workdir)
	if wd != "" {
		for _, name := range manifestFiles {
			sumHex, ok := cachedManifestSHA256Hex(filepath.Join(wd, name))
			if !ok {
				continue
			}
			_, _ = io.WriteString(h, name)
			_, _ = io.WriteString(h, ":")
			_, _ = io.WriteString(h, sumHex)
			_, _ = io.WriteString(h, "\n")
		}
	}
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

func (m *BootstrapManager) stampPath(botID, workdir string) string {
	if m == nil || m.stateDir == "" {
		return ""
	}
	key := strings.TrimSpace(botID)
	if key == "" {
		sum := sha256.Sum256([]byte(strings.TrimSpace(workdir)))
		key = hex.EncodeToString(sum[:8])
	}
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, key)
	return filepath.Join(m.stateDir, "runtime_bootstrap", safe+".json")
}

func (m *BootstrapManager) readStamp(botID, workdir string) (*bootstrapStamp, bool) {
	path := m.stampPath(botID, workdir)
	if path == "" {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, false
	}
	size, modNano := info.Size(), info.ModTime().UnixNano()
	m.stampMu.RLock()
	if ent, ok := m.stampCache[path]; ok && ent.size == size && ent.modTimeNano == modNano {
		m.stampMu.RUnlock()
		if !ent.valid {
			return nil, false
		}
		cp := ent.stamp
		return &cp, true
	}
	m.stampMu.RUnlock()

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var st bootstrapStamp
	valid := json.Unmarshal(raw, &st) == nil
	m.stampMu.Lock()
	if m.stampCache == nil || len(m.stampCache) >= 128 {
		m.stampCache = make(map[string]cachedBootstrapStamp, 16)
	}
	m.stampCache[path] = cachedBootstrapStamp{size: size, modTimeNano: modNano, stamp: st, valid: valid}
	m.stampMu.Unlock()
	if !valid {
		return nil, false
	}
	return &st, true
}

func (m *BootstrapManager) writeStamp(st bootstrapStamp) error {
	path := m.stampPath(st.BotID, st.Workdir)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if info, serr := os.Stat(path); serr == nil {
		m.stampMu.Lock()
		if m.stampCache == nil {
			m.stampCache = make(map[string]cachedBootstrapStamp, 16)
		}
		m.stampCache[path] = cachedBootstrapStamp{
			size:        info.Size(),
			modTimeNano: info.ModTime().UnixNano(),
			stamp:       st,
			valid:       true,
		}
		m.stampMu.Unlock()
	}
	return nil
}

func expectedEnvDirMissing(workdir, effectiveCmd string) bool {
	wd := strings.TrimSpace(workdir)
	if wd == "" {
		return false
	}
	lower := strings.ToLower(effectiveCmd)
	if strings.Contains(lower, ".venv") || strings.Contains(lower, "uv sync") {
		if _, err := os.Stat(filepath.Join(wd, ".venv")); err != nil {
			return true
		}
	}
	if strings.Contains(lower, "npm ci") || strings.Contains(lower, "npm install") || strings.Contains(lower, "pnpm install") {
		if _, err := os.Stat(filepath.Join(wd, "node_modules")); err != nil {
			return true
		}
	}
	return false
}

func (m *BootstrapManager) IsPending(botID, workdir, rawSetupCmd string) bool {
	effective := ResolveEffectiveSetupCommand(workdir, rawSetupCmd)
	return m.isPendingEffective(botID, workdir, effective)
}

func (m *BootstrapManager) isPendingEffective(botID, workdir, effective string) bool {
	if effective == "" {
		return false
	}
	fp := ComputeBootstrapFingerprint(workdir, effective)
	st, ok := m.readStamp(botID, workdir)
	if !ok || st.Fingerprint != fp || st.OS != runtime.GOOS || st.Arch != runtime.GOARCH {
		return true
	}
	return expectedEnvDirMissing(workdir, effective)
}

func (m *BootstrapManager) EnsureReady(ctx context.Context, req BootstrapRequest) (BootstrapResult, error) {
	effective := ResolveEffectiveSetupCommand(req.Workdir, req.SetupCommand)
	if effective == "" {
		return BootstrapResult{BotID: req.BotID, Skipped: true}, nil
	}
	wd := strings.TrimSpace(req.Workdir)
	if wd == "" {
		return BootstrapResult{BotID: req.BotID}, errors.New("workspace directory is required for runtime bootstrap")
	}
	info, statErr := os.Stat(wd)
	if statErr != nil {
		return BootstrapResult{BotID: req.BotID}, fmt.Errorf("workspace directory %q is not accessible: %w", wd, statErr)
	}
	if !info.IsDir() {
		return BootstrapResult{BotID: req.BotID}, fmt.Errorf("workspace directory %q is not a directory", wd)
	}
	lockKey := strings.TrimSpace(req.BotID) + "|" + wd
	mu := m.lockFor(lockKey)
	mu.Lock()
	defer mu.Unlock()

	fp := ComputeBootstrapFingerprint(wd, effective)
	if !req.Force {
		if st, ok := m.readStamp(req.BotID, wd); ok && st.Fingerprint == fp && st.OS == runtime.GOOS && st.Arch == runtime.GOARCH && !expectedEnvDirMissing(wd, effective) {
			return BootstrapResult{
				BotID:       req.BotID,
				Cached:      true,
				Command:     effective,
				Fingerprint: fp,
				CompletedAt: st.CompletedAt,
			}, nil
		}
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultBootstrapTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "cmd", "/C", effective)
		procutil.HideWindowNoConsole(cmd)
	} else {
		cmd = exec.CommandContext(runCtx, "sh", "-c", effective)
	}
	cmd.Dir = wd
	env := PrependPathEnv(os.Environ(), WorkspaceBinDirs(wd))
	for k, v := range req.ExtraEnv {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		env = setOrReplaceEnv(env, k, v)
	}
	cmd.Env = env

	var outBuf bytes.Buffer
	limited := &boundedBuffer{buf: &outBuf, limit: maxBootstrapOutputBytes}
	cmd.Stdout = limited
	cmd.Stderr = limited

	started := time.Now()
	err := cmd.Run()
	durMs := time.Since(started).Milliseconds()
	output := RedactSecrets(strings.TrimSpace(outBuf.String()), req.RedactSecrets)
	res := BootstrapResult{
		BotID:       req.BotID,
		Ran:         true,
		Command:     effective,
		Fingerprint: fp,
		Output:      output,
		DurationMs:  durMs,
	}
	if err != nil {
		if output != "" {
			return res, fmt.Errorf("runtime bootstrap failed (%v): %s", err, truncateTail(output, 600))
		}
		return res, fmt.Errorf("runtime bootstrap failed: %w", err)
	}

	completedAt := time.Now().UTC().Format(time.RFC3339)
	res.CompletedAt = completedAt
	_ = m.writeStamp(bootstrapStamp{
		BotID:       req.BotID,
		Workdir:     wd,
		Command:     effective,
		Fingerprint: fp,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CompletedAt: completedAt,
	})
	InvalidateBinDetectCache()
	return res, nil
}

func (m *BootstrapManager) Preflight(req PreflightRequest) PreflightResult {
	wd := strings.TrimSpace(req.Workdir)
	wsDirs := WorkspaceBinDirs(wd)
	pathEnv := os.Getenv("PATH")
	effective := ResolveEffectiveSetupCommand(wd, req.SetupCommand)
	var missingBins []string
	seen := make(map[string]struct{}, len(req.RequiresBins))
	for _, b := range req.RequiresBins {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		if _, dup := seen[b]; dup {
			continue
		}
		seen[b] = struct{}{}
		if _, ok := lookPathWithDirs(b, wsDirs, pathEnv); !ok {
			missingBins = append(missingBins, b)
		}
	}
	var missingEnv []string
	if len(req.EnvRefs) > 0 && req.MissingEnvRefsFn != nil {
		missingEnv = req.MissingEnvRefsFn(req.EnvRefs)
	}
	pending := false
	if effective != "" {
		pending = m.isPendingEffective(req.BotID, wd, effective)
	}
	return PreflightResult{
		Ready:                 len(missingBins) == 0 && len(missingEnv) == 0 && !pending,
		MissingBins:           missingBins,
		MissingEnvRefs:        missingEnv,
		BootstrapPending:      pending,
		EffectiveSetupCommand: effective,
		WorkspaceBinDirs:      wsDirs,
		CheckedAt:             time.Now().UTC().Format(time.RFC3339),
	}
}

func InvalidateBinDetectCache() {
	binCacheMu.Lock()
	binCacheMap = make(map[binCacheKey]binCacheEntry)
	binCacheMu.Unlock()
	lookPathCacheMu.Lock()
	lookPathCache = make(map[lookPathKey]lookPathEntry)
	lookPathCacheMu.Unlock()
}

func RedactSecrets(text string, secrets []string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	out := text
	for _, s := range secrets {
		if len(s) >= 4 {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

func setOrReplaceEnv(env []string, key, val string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func truncateTail(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return "..." + s[len(s)-maxChars:]
}

type boundedBuffer struct {
	buf   *bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		rem := b.limit - b.buf.Len()
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}
