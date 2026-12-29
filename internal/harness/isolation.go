package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	agyAppDataDir          = "pebble-acp"
	agyUnifiedOAuthToken   = "antigravity-oauth-token-unified"
	agyUnifiedOAuthSession = "antigravity-oauth-token-unified-session"
	agyLegacyOAuthToken    = "antigravity-oauth-token"
)

var isolationMu sync.Mutex

type isolatedDirHandle struct {
	dir, tempDir string
}

func (h isolatedDirHandle) cleanup() {
	if h.tempDir != "" {
		_ = os.RemoveAll(h.tempDir)
	}
}
func isFilesystemRootPath(p string) bool {
	if p = strings.TrimSpace(p); p == "" {
		return false
	}
	clean := filepath.Clean(p)
	return filepath.Dir(clean) == clean
}
func ResolveHarnessStateRoot(cfg *config.HubConfig) string {
	return resolveHarnessStateRoot(cfg)
}
func resolveHarnessStateRoot(cfg *config.HubConfig) string {
	if cfg != nil {
		if sf := strings.TrimSpace(cfg.StateFile); sf != "" {
			if dir := filepath.Dir(sf); !isFilesystemRootPath(dir) {
				return filepath.Join(dir, "harnesses")
			}
		}
		if root := strings.TrimSpace(cfg.ProjectRoot); root != "" && !isFilesystemRootPath(root) {
			return filepath.Join(root, "state", "harnesses")
		}
	}
	return defaultHarnessStateRoot()
}
func defaultHarnessStateRoot() string {
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "pebble", "harnesses")
	}
	return filepath.Join(os.TempDir(), "pebble", "harnesses")
}
func defaultHarnessStateDir(kind string) string {
	return filepath.Join(defaultHarnessStateRoot(), kind)
}
func effectiveHarnessStateDir(configured, kind string) string {
	if p := strings.TrimSpace(configured); p != "" {
		return p
	}
	return defaultHarnessStateDir(kind)
}
func isEphemeralStrictIsolation(opts RunOptions) bool {
	return opts.isTextOnly() || opts.isComputerUseRole() || opts.Ephemeral
}
func isStrictHarnessIsolation(opts RunOptions) bool {
	return !opts.InheritHostConfig || isEphemeralStrictIsolation(opts)
}
func hostUserHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(home)
}
func lookupConfigDirOverride(keys []string, opts RunOptions) string {
	for _, k := range keys {
		if v := lookupEnvMaps(k, opts.ExtraEnv, opts.Bot.Env); v != "" {
			return v
		}
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
func writeFileIfChanged(path string, data []byte, perm os.FileMode) error {
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pebble-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
func removeSymlinkIfPresent(dst string) {
	if fi, err := os.Lstat(dst); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(dst)
	}
}
func ensureSymlinkOrCopy(src, dst string) {
	info, err := os.Stat(src)
	if err != nil {
		removeSymlinkIfPresent(dst)
		return
	}
	if fi, lerr := os.Lstat(dst); lerr == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if cur, rerr := os.Readlink(dst); rerr == nil && cur == src {
				return
			}
			_ = os.Remove(dst)
		} else {
			return
		}
	}
	if err := os.Symlink(src, dst); err == nil {
		return
	}
	if !info.IsDir() {
		if raw, rerr := os.ReadFile(src); rerr == nil {
			_ = writeFileIfChanged(dst, raw, info.Mode().Perm())
		}
	}
}
const authHostFPSidecarSuffix = ".pebble-host-fp"

func fileContentFP(path string) string {
	h := sha256.New()
	if !hashAuthPath(h, path) {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
func removeManagedAuthFile(dst string) {
	sidecar := dst + authHostFPSidecarSuffix
	if _, err := os.Stat(sidecar); err == nil {
		_ = os.Remove(dst)
		_ = os.Remove(sidecar)
		return
	}
	removeSymlinkIfPresent(dst)
}
func syncAuthFile(src, dst string) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		removeManagedAuthFile(dst)
		return
	}
	sidecar := dst + authHostFPSidecarSuffix
	srcFP := ""
	if !srcInfo.IsDir() {
		srcFP = fileContentFP(src)
	}
	if dstInfo, lerr := os.Lstat(dst); lerr == nil {
		if dstInfo.Mode()&os.ModeSymlink != 0 {
			if cur, rerr := os.Readlink(dst); rerr == nil && cur == src {
				if srcFP != "" {
					_ = writeFileIfChanged(sidecar, []byte(srcFP), 0o600)
				}
				return
			}
			_ = os.Remove(dst)
		} else if !srcInfo.IsDir() && !dstInfo.IsDir() {
			lastHostFP := ""
			if raw, rerr := os.ReadFile(sidecar); rerr == nil {
				lastHostFP = strings.TrimSpace(string(raw))
			}
			// CLIs atomically replace symlinked OAuth files with regular files on token refresh.
			// Replace the isolated regular file if the host auth content changed since Pebble last synced it
			// (handles host re-login even when an already-running proc refreshes dst later), or if src is newer.
			if (lastHostFP != "" && srcFP != "" && lastHostFP != srcFP) || srcInfo.ModTime().After(dstInfo.ModTime()) {
				_ = os.Remove(dst)
			} else {
				return
			}
		} else {
			return
		}
	}
	if err := os.Symlink(src, dst); err == nil {
		if srcFP != "" {
			_ = writeFileIfChanged(sidecar, []byte(srcFP), 0o600)
		}
		return
	}
	if !srcInfo.IsDir() {
		if raw, rerr := os.ReadFile(src); rerr == nil {
			if writeFileIfChanged(dst, raw, 0o600) == nil && srcFP != "" {
				_ = writeFileIfChanged(sidecar, []byte(srcFP), 0o600)
			}
		}
	}
}
func findAgyHostAuthDir(hostGemini string) (string, bool) {
	if hostGemini == "" {
		return "", false
	}
	candidates := []string{filepath.Join(hostGemini, "antigravity-cli"), filepath.Join(hostGemini, "antigravity")}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, agyUnifiedOAuthToken)); err == nil {
			return dir, true
		}
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, agyLegacyOAuthToken)); err == nil {
			return dir, false
		}
	}
	return "", false
}
func syncAgyHostAuth(hostGemini, appDir string) {
	srcDir, isUnified := findAgyHostAuthDir(hostGemini)
	if srcDir == "" {
		for _, name := range []string{agyUnifiedOAuthToken, agyUnifiedOAuthSession, agyLegacyOAuthToken} {
			removeManagedAuthFile(filepath.Join(appDir, name))
		}
		return
	}
	if isUnified {
		// Remove any stale legacy OAuth token (even if agy previously turned the symlink into a regular file)
		// so agy acp cannot stay pinned to a logged-out legacy account.
		_ = os.Remove(filepath.Join(appDir, agyLegacyOAuthToken))
		_ = os.Remove(filepath.Join(appDir, agyLegacyOAuthToken+authHostFPSidecarSuffix))
		syncAuthFile(filepath.Join(srcDir, agyUnifiedOAuthToken), filepath.Join(appDir, agyUnifiedOAuthToken))
		sessSrc := filepath.Join(srcDir, agyUnifiedOAuthSession)
		sessDst := filepath.Join(appDir, agyUnifiedOAuthSession)
		if _, err := os.Stat(sessSrc); err == nil {
			syncAuthFile(sessSrc, sessDst)
		} else {
			_ = os.Remove(sessDst)
			_ = os.Remove(sessDst + authHostFPSidecarSuffix)
		}
		return
	}
	_ = os.Remove(filepath.Join(appDir, agyUnifiedOAuthToken))
	_ = os.Remove(filepath.Join(appDir, agyUnifiedOAuthToken+authHostFPSidecarSuffix))
	_ = os.Remove(filepath.Join(appDir, agyUnifiedOAuthSession))
	_ = os.Remove(filepath.Join(appDir, agyUnifiedOAuthSession+authHostFPSidecarSuffix))
	syncAuthFile(filepath.Join(srcDir, agyLegacyOAuthToken), filepath.Join(appDir, agyLegacyOAuthToken))
}
func agyHostAuthFingerprint(opts RunOptions) string {
	hostGemini := ""
	if !isEphemeralStrictIsolation(opts) {
		hostGemini = lookupConfigDirOverride([]string{"PEBBLE_AGY_GEMINI_DIR", "AGY_GEMINI_DIR"}, opts)
	}
	if hostGemini == "" {
		home := hostUserHomeDir()
		if home == "" {
			return ""
		}
		hostGemini = filepath.Join(home, ".gemini")
	}
	srcDir, isUnified := findAgyHostAuthDir(hostGemini)
	if srcDir == "" {
		return ""
	}
	h := sha256.New()
	_, _ = io.WriteString(h, srcDir)
	if isUnified {
		_, _ = io.WriteString(h, "|unified|")
		for _, name := range []string{agyUnifiedOAuthToken, agyUnifiedOAuthSession} {
			if raw, err := os.ReadFile(filepath.Join(srcDir, name)); err == nil {
				_, _ = io.WriteString(h, name+"=")
				_, _ = h.Write(raw)
				_, _ = io.WriteString(h, "\n")
			}
		}
	} else {
		_, _ = io.WriteString(h, "|legacy|")
		if raw, err := os.ReadFile(filepath.Join(srcDir, agyLegacyOAuthToken)); err == nil {
			_, _ = h.Write(raw)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
func hashAuthPath(h io.Writer, path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	const maxAuthFileBytes = 512 * 1024
	if !info.IsDir() {
		if info.Size() > maxAuthFileBytes {
			return false
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return false
		}
		_, _ = io.WriteString(h, path+"\x00")
		_, _ = h.Write(raw)
		_, _ = io.WriteString(h, "\n")
		return true
	}
	var files []string
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if len(files) == 0 {
		return false
	}
	sort.Strings(files)
	hashed := false
	for _, f := range files {
		fi, serr := os.Stat(f)
		if serr != nil || fi.IsDir() || fi.Size() > maxAuthFileBytes {
			continue
		}
		raw, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}
		_, _ = io.WriteString(h, f+"\x00")
		_, _ = h.Write(raw)
		_, _ = io.WriteString(h, "\n")
		hashed = true
	}
	return hashed
}
func codexHostAuthDir(opts RunOptions) string {
	if explicit := lookupConfigDirOverride([]string{"CODEX_HOME"}, opts); explicit != "" {
		return explicit
	}
	if home := hostUserHomeDir(); home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}
func codexHostAuthFingerprint(opts RunOptions) string {
	hostDir := codexHostAuthDir(opts)
	if hostDir == "" {
		return ""
	}
	h := sha256.New()
	if !hashAuthPath(h, filepath.Join(hostDir, "auth.json")) {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
func qoderHostAuthDir(binary string, opts RunOptions) string {
	isCN := isQoderCNBinary(binary)
	overrideKeys := []string{"QODER_CONFIG_DIR"}
	if isCN {
		overrideKeys = []string{"QODERCN_CONFIG_DIR", "QODER_CONFIG_DIR"}
	}
	if explicit := lookupConfigDirOverride(overrideKeys, opts); explicit != "" {
		return explicit
	}
	home := hostUserHomeDir()
	if home == "" {
		return ""
	}
	if isCN {
		cnDir := filepath.Join(home, ".qoder-cn")
		intlDir := filepath.Join(home, ".qoder")
		if _, err := os.Stat(cnDir); err == nil {
			return cnDir
		}
		if _, err := os.Stat(intlDir); err == nil {
			return intlDir
		}
		return cnDir
	}
	return filepath.Join(home, ".qoder")
}
func qoderHostAuthFingerprint(binary string, opts RunOptions) string {
	hostDir := qoderHostAuthDir(binary, opts)
	if hostDir == "" {
		return ""
	}
	h := sha256.New()
	if !hashAuthPath(h, filepath.Join(hostDir, ".auth")) {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
func isCustomACPAuthFilename(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "auth.json", ".auth", "credentials.json", ".credentials.json", "credentials", "oauth_creds.json", "oauth.json", "oauth_token.json", "oauth-token.json", "token.json", "tokens.json", ".token":
		return true
	default:
		return false
	}
}
func dirAuthFilesFingerprint(hostDir string) string {
	dir := strings.TrimSpace(hostDir)
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		low := strings.ToLower(ent.Name())
		if strings.HasSuffix(low, authHostFPSidecarSuffix) {
			continue
		}
		if isCustomACPAuthFilename(ent.Name()) {
			names = append(names, ent.Name())
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	h := sha256.New()
	hashed := false
	for _, name := range names {
		if hashAuthPath(h, filepath.Join(dir, name)) {
			hashed = true
		}
	}
	if !hashed {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
func customACPHostAuthFingerprint(configDir string) string {
	cfgName := strings.TrimSpace(configDir)
	if cfgName == "" {
		return ""
	}
	home := hostUserHomeDir()
	if home == "" {
		return ""
	}
	return dirAuthFilesFingerprint(filepath.Join(home, cfgName))
}
func piHostAuthFingerprint(baseAgentDir string) string {
	return dirAuthFilesFingerprint(baseAgentDir)
}
func taskIDFromOpts(opts RunOptions) string {
	if id := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]); id != "" {
		return id
	}
	return strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"])
}
func sanitizeTaskKey(taskID string) string {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(taskID))
	for _, r := range taskID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if len(out) > 96 {
		out = out[:96]
	}
	return out
}
func computerUseTaskIsolatedDir(kind, configuredStateDir, taskID string) string {
	key := sanitizeTaskKey(taskID)
	if key == "" {
		return ""
	}
	return filepath.Join(effectiveHarnessStateDir(configuredStateDir, kind), "cu-tasks", key)
}
func CleanupTaskIsolatedState(stateRoot, taskID string) {
	key := sanitizeTaskKey(taskID)
	if key == "" {
		return
	}
	root := strings.TrimSpace(stateRoot)
	if root == "" {
		root = defaultHarnessStateRoot()
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, ent.Name(), "cu-tasks", key))
	}
}
func allocIsolatedDir(kind, configuredStateDir string, opts RunOptions, strict bool) (isolatedDirHandle, error) {
	if opts.ProbeMode && strings.TrimSpace(opts.Bot.Workspace) != "" {
		dir := filepath.Join(opts.Bot.Workspace, ".pebble-probe-"+kind)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return isolatedDirHandle{}, fmt.Errorf("create %s probe dir: %w", kind, err)
		}
		return isolatedDirHandle{dir: dir, tempDir: dir}, nil
	}
	if strict {
		if opts.isComputerUseRole() && !opts.Ephemeral {
			if taskID := taskIDFromOpts(opts); taskID != "" {
				if dir := computerUseTaskIsolatedDir(kind, configuredStateDir, taskID); dir != "" {
					if err := os.MkdirAll(dir, 0o700); err != nil {
						return isolatedDirHandle{}, fmt.Errorf("create %s computer_use task dir: %w", kind, err)
					}
					if err := os.Chmod(dir, 0o700); err != nil {
						return isolatedDirHandle{}, err
					}
					return isolatedDirHandle{dir: dir}, nil
				}
			}
		}
		dir, err := os.MkdirTemp("", "pebble-"+kind+"-iso-*")
		if err != nil {
			return isolatedDirHandle{}, fmt.Errorf("create isolated %s dir: %w", kind, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return isolatedDirHandle{}, err
		}
		return isolatedDirHandle{dir: dir, tempDir: dir}, nil
	}
	dir := effectiveHarnessStateDir(configuredStateDir, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return isolatedDirHandle{}, fmt.Errorf("create %s state dir: %w", kind, err)
	}
	return isolatedDirHandle{dir: dir}, nil
}
func prepareAgyGeminiDir(stateDir string, opts RunOptions) (isolatedDirHandle, error) {
	ephemeralStrict, strict := isEphemeralStrictIsolation(opts), isStrictHarnessIsolation(opts)
	if !ephemeralStrict {
		if override := lookupConfigDirOverride([]string{"PEBBLE_AGY_GEMINI_DIR", "AGY_GEMINI_DIR"}, opts); override != "" {
			return isolatedDirHandle{dir: override}, nil
		}
	}
	h, err := allocIsolatedDir("agy", stateDir, opts, ephemeralStrict)
	if err != nil {
		return isolatedDirHandle{}, err
	}
	isolationMu.Lock()
	defer isolationMu.Unlock()
	cfgDir, appDir := filepath.Join(h.dir, "config"), filepath.Join(h.dir, agyAppDataDir)
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		h.cleanup()
		return isolatedDirHandle{}, err
	}
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		h.cleanup()
		return isolatedDirHandle{}, err
	}
	hostGemini := ""
	if home := hostUserHomeDir(); home != "" {
		hostGemini = filepath.Join(home, ".gemini")
	}
	sameAsHost := hostGemini != "" && filepath.Clean(hostGemini) == filepath.Clean(h.dir)
	if hostGemini != "" && !sameAsHost {
		syncAgyHostAuth(hostGemini, appDir)
	}
	cfgJSONPath, mcpPath := filepath.Join(cfgDir, "config.json"), filepath.Join(cfgDir, "mcp_config.json")
	if ephemeralStrict {
		if err := writeFileIfChanged(cfgJSONPath, []byte("{}\n"), 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
		removeSymlinkIfPresent(mcpPath)
		if err := writeFileIfChanged(mcpPath, []byte("{\"mcpServers\":{}}\n"), 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
		for _, name := range []string{"GEMINI.md", "skills", "agents"} {
			removeSymlinkIfPresent(filepath.Join(cfgDir, name))
		}
		return h, nil
	}
	if strict {
		if err := writeFileIfChanged(cfgJSONPath, []byte("{}\n"), 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
		for _, name := range []string{"GEMINI.md", "skills", "agents"} {
			removeSymlinkIfPresent(filepath.Join(cfgDir, name))
		}
	} else {
		var hostCfgJSON []byte
		if hostGemini != "" && !sameAsHost {
			hostCfg := filepath.Join(hostGemini, "config")
			for _, name := range []string{"GEMINI.md", "skills", "agents"} {
				ensureSymlinkOrCopy(filepath.Join(hostCfg, name), filepath.Join(cfgDir, name))
			}
			hostCfgJSON, _ = os.ReadFile(filepath.Join(hostCfg, "config.json"))
		}
		existingCfgJSON, _ := os.ReadFile(cfgJSONPath)
		merged := mergeAgyConfigJSON(existingCfgJSON, hostCfgJSON)
		if err := writeFileIfChanged(cfgJSONPath, merged, 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
	}
	// Always keep config/mcp_config.json empty so agy acp never asynchronously loads
	// host profile MCP servers after Turn 1 starts. When strict isolation is OFF,
	// host MCP servers are passed synchronously and sorted by name via ACP mcpServers.
	removeSymlinkIfPresent(mcpPath)
	_ = writeFileIfChanged(mcpPath, []byte("{\"mcpServers\":{}}\n"), 0o600)
	if hostGemini != "" && !sameAsHost {
		if !opts.ProbeMode && strings.TrimSpace(opts.SessionID) != "" {
			migrateLegacyAgySessionLocked(hostGemini, h.dir, appDir, opts.SessionID)
		}
	}
	return h, nil
}
func isSafeSessionFileID(sid string) bool {
	if sid = strings.TrimSpace(sid); sid == "" || sid == "." || sid == ".." {
		return false
	}
	if strings.ContainsAny(sid, `/\`) {
		return false
	}
	return filepath.Base(sid) == sid
}
func agySessionFilesExist(appDir, sid string) bool {
	if sid = strings.TrimSpace(sid); strings.TrimSpace(appDir) == "" || !isSafeSessionFileID(sid) {
		return false
	}
	convDir := filepath.Join(appDir, "conversations")
	for _, ext := range []string{".db", ".pb"} {
		if info, err := os.Stat(filepath.Join(convDir, sid+ext)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}
func findLegacyAgySessionDir(hostGemini, targetDir, sid string) string {
	if sid = strings.TrimSpace(sid); strings.TrimSpace(hostGemini) == "" || !isSafeSessionFileID(sid) {
		return ""
	}
	if strings.TrimSpace(targetDir) != "" && filepath.Clean(hostGemini) == filepath.Clean(targetDir) {
		return ""
	}
	for _, sub := range []string{"antigravity-cli", "antigravity"} {
		if candidate := filepath.Join(hostGemini, sub); agySessionFilesExist(candidate, sid) {
			return candidate
		}
	}
	return ""
}
func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".pebble-mig-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
func copyDirBestEffort(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	for _, ent := range entries {
		if ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		srcPath, dstPath := filepath.Join(srcDir, ent.Name()), filepath.Join(dstDir, ent.Name())
		if ent.IsDir() {
			if err := copyDirBestEffort(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if !ent.Type().IsRegular() {
			continue
		}
		if _, err := os.Lstat(dstPath); os.IsNotExist(err) {
			if err := copyFileAtomic(srcPath, dstPath, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}
func migrateLegacyAgySessionLocked(hostGemini, targetGeminiDir, appDir, sid string) bool {
	if sid = strings.TrimSpace(sid); !isSafeSessionFileID(sid) || agySessionFilesExist(appDir, sid) {
		return false
	}
	srcAppDir := findLegacyAgySessionDir(hostGemini, targetGeminiDir, sid)
	if srcAppDir == "" {
		return false
	}
	srcConvDir, dstConvDir, dbCopied := filepath.Join(srcAppDir, "conversations"), filepath.Join(appDir, "conversations"), false
	dbSrc, dbDst := filepath.Join(srcConvDir, sid+".db"), filepath.Join(dstConvDir, sid+".db")
	if info, err := os.Stat(dbSrc); err == nil && !info.IsDir() {
		if _, lerr := os.Lstat(dbDst); os.IsNotExist(lerr) {
			zzSet(copyFileAtomic(dbSrc, dbDst, 0o600) == nil, &dbCopied, true)
		}
	}
	if dbCopied {
		for _, suffix := range []string{".db-wal", ".db-shm"} {
			sideSrc, sideDst := filepath.Join(srcConvDir, sid+suffix), filepath.Join(dstConvDir, sid+suffix)
			if info, err := os.Stat(sideSrc); err == nil && !info.IsDir() {
				if _, lerr := os.Lstat(sideDst); os.IsNotExist(lerr) {
					_ = copyFileAtomic(sideSrc, sideDst, 0o600)
				}
			}
		}
	}
	pbCopied, pbSrc, pbDst := false, filepath.Join(srcConvDir, sid+".pb"), filepath.Join(dstConvDir, sid+".pb")
	if info, err := os.Stat(pbSrc); err == nil && !info.IsDir() {
		if _, lerr := os.Lstat(pbDst); os.IsNotExist(lerr) {
			zzSet(copyFileAtomic(pbSrc, pbDst, 0o600) == nil, &pbCopied, true)
		}
	}
	if !dbCopied && !pbCopied {
		_ = os.Remove(dbDst)
		_ = os.Remove(pbDst)
		return false
	}
	annSrc, annDst := filepath.Join(srcAppDir, "annotations", sid+".pbtxt"), filepath.Join(appDir, "annotations", sid+".pbtxt")
	if info, err := os.Stat(annSrc); err == nil && !info.IsDir() {
		if _, lerr := os.Lstat(annDst); os.IsNotExist(lerr) {
			_ = copyFileAtomic(annSrc, annDst, 0o600)
		}
	}
	brainSrc, brainDst := filepath.Join(srcAppDir, "brain", sid), filepath.Join(appDir, "brain", sid)
	if info, err := os.Stat(brainSrc); err == nil && info.IsDir() {
		_ = copyDirBestEffort(brainSrc, brainDst)
	}
	log.Printf("[agy] migrated legacy session %s into isolated state dir", sid)
	return true
}
func prepareCodexHome(stateDir string, opts RunOptions) (isolatedDirHandle, error) {
	ephemeralStrict, strict, explicit := isEphemeralStrictIsolation(opts), isStrictHarnessIsolation(opts), lookupConfigDirOverride([]string{"CODEX_HOME"}, opts)
	if !ephemeralStrict && explicit != "" {
		return isolatedDirHandle{dir: explicit}, nil
	}
	hostDir := explicit
	if hostDir == "" {
		if home := hostUserHomeDir(); home != "" {
			hostDir = filepath.Join(home, ".codex")
		}
	}
	h, err := allocIsolatedDir("codex", stateDir, opts, ephemeralStrict)
	if err != nil {
		return isolatedDirHandle{}, err
	}
	isolationMu.Lock()
	defer isolationMu.Unlock()
	if sameAsHost := hostDir != "" && filepath.Clean(hostDir) == filepath.Clean(h.dir); hostDir != "" && !sameAsHost {
		syncAuthFile(filepath.Join(hostDir, "auth.json"), filepath.Join(h.dir, "auth.json"))
		if raw, rerr := os.ReadFile(filepath.Join(hostDir, "config.toml")); rerr == nil {
			filtered := filterCodexConfigTOML(string(raw), !strict)
			if err := writeFileIfChanged(filepath.Join(h.dir, "config.toml"), []byte(filtered), 0o600); err != nil {
				h.cleanup()
				return isolatedDirHandle{}, err
			}
		} else if ephemeralStrict {
			_ = writeFileIfChanged(filepath.Join(h.dir, "config.toml"), []byte(""), 0o600)
		}
		if !strict {
			for _, name := range []string{"skills", "agents", "prompts"} {
				ensureSymlinkOrCopy(filepath.Join(hostDir, name), filepath.Join(h.dir, name))
			}
		} else {
			for _, name := range []string{"skills", "agents", "prompts"} {
				removeSymlinkIfPresent(filepath.Join(h.dir, name))
			}
		}
	}
	return h, nil
}
func codexSectionName(trimmedLine string) (string, bool) {
	if !strings.HasPrefix(trimmedLine, "[") {
		return "", false
	}
	end := strings.LastIndex(trimmedLine, "]")
	if end <= 0 {
		return "", false
	}
	if after := strings.TrimSpace(trimmedLine[end+1:]); after != "" && !strings.HasPrefix(after, "#") {
		return "", false
	}
	inner := strings.TrimSpace(trimmedLine[1:end])
	if strings.HasPrefix(inner, "[") && strings.HasSuffix(inner, "]") {
		inner = strings.TrimSpace(inner[1 : len(inner)-1])
	}
	return inner, inner != ""
}
func codexSectionParts(section string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(section); i++ {
		c := section[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '.' {
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts
}
func codexKeepSection(section string, includeUserMCP bool) (keep bool, filterFeatures bool) {
	parts := codexSectionParts(section)
	if len(parts) == 0 || parts[0] == "" {
		return false, false
	}
	root := strings.ToLower(parts[0])
	switch root {
	case "model_providers", "profiles", "web_search":
		return true, false
	case "tools":
		if len(parts) >= 2 && strings.ToLower(parts[1]) == "web_search" {
			return true, false
		}
		return false, false
	case "features":
		return true, true
	case "mcp_servers":
		if !includeUserMCP {
			return false, false
		}
		if len(parts) >= 2 {
			if srv := strings.ToLower(parts[1]); srv == config.MCPServerName || srv == config.LegacyMCPServerName {
				return false, false
			}
		}
		return true, false
	case "tui", "projects", "hooks", "plugins", "memories", "memory", "apps", "history", "notice", "sandbox_workspace_write":
		return false, false
	default:
		return false, false
	}
}
func isStrippedCodexKey(sectionRoot, line string) bool {
	k, _, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	key := strings.ToLower(strings.Trim(strings.TrimSpace(k), `"'`))
	if sectionRoot == "" {
		switch key {
		case "hooks", "codex_hooks", "notify":
			return true
		}
		return false
	}
	if sectionRoot == "features" {
		switch key {
		case "codex_hooks", "hooks", "plugins", "memories", "memory", "apps":
			return true
		}
	}
	return false
}
func tomlBracketDelta(s string) int {
	delta := 0
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if quote == '"' {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
			}
			zzSet(c == quote, &quote, 0)
			continue
		}
		if c == '#' {
			break
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		switch c {
		case '[', '{':
			delta++
		case ']', '}':
			delta--
		}
	}
	return delta
}
func filterCodexConfigTOML(raw string, includeUserMCP bool) string {
	src := strings.TrimPrefix(raw, "\ufeff")
	lines := strings.Split(src, "\n")
	var out []string
	var pendingHeader string
	var sectionLines []string
	inSection, keepCur, filterFeat, skipDepth := false, true, false, 0
	flushSection := func() {
		if !inSection {
			return
		}
		if keepCur && len(sectionLines) > 0 {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			out = append(out, pendingHeader)
			out = append(out, sectionLines...)
		}
		pendingHeader, sectionLines = "", nil
	}
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if skipDepth > 0 {
			skipDepth += tomlBracketDelta(trimmed)
			skipDepth = max(skipDepth, 0)
			continue
		}
		if sec, isHeader := codexSectionName(trimmed); isHeader {
			flushSection()
			inSection, pendingHeader = true, line
			keepCur, filterFeat = codexKeepSection(sec, includeUserMCP)
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !inSection {
			if isStrippedCodexKey("", trimmed) {
				if d := tomlBracketDelta(trimmed); d > 0 {
					skipDepth = d
				}
				continue
			}
			out = append(out, line)
			continue
		}
		if !keepCur {
			continue
		}
		if filterFeat && isStrippedCodexKey("features", trimmed) {
			if d := tomlBracketDelta(trimmed); d > 0 {
				skipDepth = d
			}
			continue
		}
		sectionLines = append(sectionLines, line)
	}
	flushSection()
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}
func tomlStringArray(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = strconv.Quote(item)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
func codexMCPConfigArgs(opts RunOptions) ([]string, []string) {
	if opts.isTextOnly() || len(opts.MCPCommand) == 0 {
		return nil, nil
	}
	prefix := "mcp_servers." + config.MCPServerName
	args := []string{"-c", prefix + ".command=" + strconv.Quote(opts.MCPCommand[0]), "-c", prefix + ".args=" + tomlStringArray(opts.MCPCommand[1:]), "-c", prefix + ".tool_timeout_sec=86400"}
	mcpEnv := effectiveMCPEnv(opts)
	if len(mcpEnv) == 0 {
		return args, nil
	}
	keys := make([]string, 0, len(mcpEnv))
	for k := range mcpEnv {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		args = append(args, "-c", prefix+".env_vars="+tomlStringArray(keys))
	}
	return args, keys
}
func parseAgyHostACPServers(raw []byte) []any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil
	}
	rawMCP, ok := doc["mcpServers"].(map[string]any)
	if !ok || len(rawMCP) == 0 {
		return nil
	}
	names := make([]string, 0, len(rawMCP))
	for k := range rawMCP {
		if k == "" || k == config.MCPServerName || k == config.LegacyMCPServerName {
			continue
		}
		names = append(names, k)
	}
	sort.Strings(names)
	toKVList := func(v any) []map[string]string {
		m, ok := v.(map[string]any)
		if !ok || len(m) == 0 {
			return []map[string]string{}
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			if k != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := make([]map[string]string, 0, len(keys))
		for _, k := range keys {
			if s, ok := m[k].(string); ok {
				out = append(out, map[string]string{"name": k, "value": s})
			}
		}
		return out
	}
	out := make([]any, 0, len(names))
	for _, name := range names {
		cfg, ok := rawMCP[name].(map[string]any)
		if !ok {
			continue
		}
		if disabled, _ := cfg["disabled"].(bool); disabled {
			continue
		}
		if cmd, _ := cfg["command"].(string); strings.TrimSpace(cmd) != "" {
			args := []string{}
			if rawArgs, ok := cfg["args"].([]any); ok {
				args = make([]string, 0, len(rawArgs))
				for _, a := range rawArgs {
					if s, ok := a.(string); ok {
						args = append(args, s)
					}
				}
			}
			out = append(out, map[string]any{
				"name":    name,
				"command": strings.TrimSpace(cmd),
				"args":    args,
				"env":     toKVList(cfg["env"]),
			})
			continue
		}
		serverURL, _ := cfg["serverUrl"].(string)
		if strings.TrimSpace(serverURL) == "" {
			serverURL, _ = cfg["url"].(string)
		}
		if serverURL = strings.TrimSpace(serverURL); serverURL != "" {
			srvType := "http"
			if t, _ := cfg["type"].(string); strings.EqualFold(strings.TrimSpace(t), "sse") {
				srvType = "sse"
			}
			out = append(out, map[string]any{
				"type":    srvType,
				"name":    name,
				"url":     serverURL,
				"headers": toKVList(cfg["headers"]),
			})
		}
	}
	return out
}
func loadAgyHostACPServers(opts RunOptions) []any {
	if opts.isTextOnly() || isStrictHarnessIsolation(opts) {
		return nil
	}
	home := hostUserHomeDir()
	if home == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, ".gemini", "config", "mcp_config.json"))
	if err != nil {
		return nil
	}
	return parseAgyHostACPServers(raw)
}
func isBlockedSettingsJSONKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "hooks", "codex_hooks", "plugins", "enabledplugins", "memories", "memory", "apps", "projects", "notify", "unsafe", "permissions",
		"auth", "oauth", "token", "tokens", "credentials", "credential", "api_key", "apikey", "secret", "secrets", "password":
		return true
	default:
		return false
	}
}
func mergeAgyConfigJSON(existingRaw, hostRaw []byte) []byte {
	dst := map[string]any{}
	if len(bytes.TrimSpace(existingRaw)) > 0 {
		var existing map[string]any
		if json.Unmarshal(existingRaw, &existing) == nil {
			for k, v := range existing {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "mcpservers" || lk == "mcp_servers" || lk == "mcp" || isBlockedSettingsJSONKey(k) {
					continue
				}
				dst[k] = v
			}
		}
	}
	if len(bytes.TrimSpace(hostRaw)) > 0 {
		var host map[string]any
		if json.Unmarshal(hostRaw, &host) == nil {
			for k, v := range host {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "mcpservers" || lk == "mcp_servers" || lk == "mcp" || isBlockedSettingsJSONKey(k) {
					continue
				}
				dst[k] = v
			}
		}
	}
	b, err := json.MarshalIndent(dst, "", "  ")
	if err != nil {
		return []byte("{}\n")
	}
	return append(b, '\n')
}
func filterQoderSettingsJSON(raw []byte, includeUserMCP bool) []byte {
	if !includeUserMCP || len(bytes.TrimSpace(raw)) == 0 {
		return []byte("{}\n")
	}
	var src map[string]any
	if json.Unmarshal(raw, &src) != nil {
		return []byte("{}\n")
	}
	dst := map[string]any{}
	for k, v := range src {
		if k == "mcpServers" {
			if rawMCP, ok := v.(map[string]any); ok && len(rawMCP) > 0 {
				filtered := make(map[string]any, len(rawMCP))
				for mk, mv := range rawMCP {
					if mk == config.MCPServerName || mk == config.LegacyMCPServerName {
						continue
					}
					filtered[mk] = mv
				}
				if len(filtered) > 0 {
					dst["mcpServers"] = filtered
				}
			}
			continue
		}
		if strings.EqualFold(k, "mcp_servers") || isBlockedSettingsJSONKey(k) {
			continue
		}
		dst[k] = v
	}
	b, err := json.MarshalIndent(dst, "", "  ")
	if err != nil {
		return []byte("{}\n")
	}
	return append(b, '\n')
}
func isQoderCNBinary(binary string) bool {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(binary)))
	base = strings.TrimSuffix(base, ".exe")
	return base == "qoderclicn" || base == "qodercn"
}
func prepareQoderConfigDir(stateDir string, opts RunOptions) (isolatedDirHandle, error) {
	return prepareQoderConfigDirForBinary(stateDir, "", opts)
}
func prepareQoderConfigDirForBinary(stateDir, binary string, opts RunOptions) (isolatedDirHandle, error) {
	ephemeralStrict, strict := isEphemeralStrictIsolation(opts), isStrictHarnessIsolation(opts)
	isCN := isQoderCNBinary(binary)
	overrideKeys := []string{"QODER_CONFIG_DIR"}
	if isCN {
		overrideKeys = []string{"QODERCN_CONFIG_DIR", "QODER_CONFIG_DIR"}
	}
	explicit := lookupConfigDirOverride(overrideKeys, opts)
	if !ephemeralStrict && explicit != "" {
		return isolatedDirHandle{dir: explicit}, nil
	}
	h, err := allocIsolatedDir("qoder", stateDir, opts, ephemeralStrict)
	if err != nil {
		return isolatedDirHandle{}, err
	}
	isolationMu.Lock()
	defer isolationMu.Unlock()
	hostDir := explicit
	if hostDir == "" {
		if home := hostUserHomeDir(); home != "" {
			if isCN {
				cnDir := filepath.Join(home, ".qoder-cn")
				intlDir := filepath.Join(home, ".qoder")
				if _, err := os.Stat(cnDir); err == nil {
					hostDir = cnDir
				} else if _, err := os.Stat(intlDir); err == nil {
					hostDir = intlDir
				} else {
					hostDir = cnDir
				}
			} else {
				hostDir = filepath.Join(home, ".qoder")
			}
		}
	}
	if sameAsHost := hostDir != "" && filepath.Clean(hostDir) == filepath.Clean(h.dir); hostDir != "" && !sameAsHost {
		syncAuthFile(filepath.Join(hostDir, ".auth"), filepath.Join(h.dir, ".auth"))
		ensureSymlinkOrCopy(filepath.Join(hostDir, ".models"), filepath.Join(h.dir, ".models"))
		if strict {
			for _, name := range []string{"skills", "agents", "AGENTS.md"} {
				removeSymlinkIfPresent(filepath.Join(h.dir, name))
			}
			if err := writeFileIfChanged(filepath.Join(h.dir, "settings.json"), []byte("{}\n"), 0o600); err != nil {
				h.cleanup()
				return isolatedDirHandle{}, err
			}
			return h, nil
		}
		for _, name := range []string{"skills", "agents", "AGENTS.md"} {
			ensureSymlinkOrCopy(filepath.Join(hostDir, name), filepath.Join(h.dir, name))
		}
		hostSettings, _ := os.ReadFile(filepath.Join(hostDir, "settings.json"))
		if err := writeFileIfChanged(filepath.Join(h.dir, "settings.json"), filterQoderSettingsJSON(hostSettings, true), 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
		return h, nil
	} else if ephemeralStrict {
		if err := writeFileIfChanged(filepath.Join(h.dir, "settings.json"), []byte("{}\n"), 0o600); err != nil {
			h.cleanup()
			return isolatedDirHandle{}, err
		}
	}
	return h, nil
}
func prepareCustomACPConfigDir(kind, stateDir, configDir string, opts RunOptions) (isolatedDirHandle, error) {
	ephemeralStrict := isEphemeralStrictIsolation(opts)
	h, err := allocIsolatedDir(kind, stateDir, opts, ephemeralStrict)
	if err != nil {
		return isolatedDirHandle{}, err
	}
	cfgName := strings.TrimSpace(configDir)
	if cfgName == "" || ephemeralStrict {
		return h, nil
	}
	isolationMu.Lock()
	defer isolationMu.Unlock()
	home := hostUserHomeDir()
	if home == "" {
		return h, nil
	}
	hostDir := filepath.Join(home, cfgName)
	if filepath.Clean(hostDir) == filepath.Clean(h.dir) {
		return h, nil
	}
	entries, err := os.ReadDir(hostDir)
	if err != nil {
		return h, nil
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if isCustomACPAuthFilename(ent.Name()) {
			syncAuthFile(filepath.Join(hostDir, ent.Name()), filepath.Join(h.dir, ent.Name()))
		}
	}
	return h, nil
}
