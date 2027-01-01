package harness

import (
	"bot-hub/internal/config"
	"bot-hub/internal/runtimeenv"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type OpenCodeHarness struct {
	binary, external, dbPath                        string
	httpClient                                      *http.Client
	modelsCache                                     ttlCache[[]string]
	modelRetryDelay                                 time.Duration
	killGrace, interruptWait, steerTimeout          time.Duration
	startMu, mu                                     sync.Mutex
	server                                          *ocServer
	isolated                                        map[*ocServer]struct{}
	isoPool                                         map[string]*ocServer
	isoIdleTTL                                      *time.Duration
	isoReapInterval                                 time.Duration
	stopIsoReaper                                   chan struct{}
	reloadGen                                       uint64
	reloadCh                                        chan struct{}
	closed                                          bool
	inheritHostConfig                               atomic.Bool
	closeCh                                         chan struct{}
	subsMu                                          sync.Mutex
	pendingInterrupt                                map[string]time.Time
	applied, appliedAgent, sessionSrv, modelWindows sync.Map
}
type ocSub struct {
	events chan ocEvent
	resync chan struct{}
}
type ocServer struct {
	baseURL, password        string
	cmd                      *exec.Cmd
	exited                   chan struct{}
	stopEv                   context.CancelFunc
	down                     chan struct{}
	downOnce                 sync.Once
	tempDir, poolKey, isoKey string
	readOnlyPaths            map[string]struct{}
	envFP                    poolEnvFingerprint
	inUse                    int
	lastUsed                 time.Time
	resyncMu                 sync.Mutex
	resyncCh                 chan struct{}
	subsMu                   sync.Mutex
	subs                     map[string]*ocSub
}

func (s *ocServer) coversReadOnlyPaths(paths []string) bool {
	for _, dir := range paths {
		if dir = strings.TrimSpace(dir); dir == "" {
			continue
		}
		if _, ok := s.readOnlyPaths[dir]; !ok {
			return false
		}
	}
	return true
}

func (s *ocServer) markDown() { s.downOnce.Do(func() { close(s.down) }) }
func (s *ocServer) isDown() bool {
	select {
	case <-s.down:
		return true
	default:
		return false
	}
}
func (s *ocServer) resyncChan() <-chan struct{} {
	s.resyncMu.Lock()
	ch := s.resyncCh
	s.resyncMu.Unlock()
	return ch
}
func (s *ocServer) notifyResync() {
	s.resyncMu.Lock()
	close(s.resyncCh)
	s.resyncCh = make(chan struct{})
	s.resyncMu.Unlock()
}

type ocEvent struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// OpenCode v2.4.0 validates /api/event?types=... strictly and rejects todo.updated/session.todo.updated with HTTP 400.
var ocEventTypes = []string{"session.text.delta", "session.text.ended", "session.reasoning.delta", "session.tool.input.started", "session.tool.success", "session.tool.failed", "session.step.ended", "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted", "permission.asked", "permission.replied", "form.created", "form.replied", "form.cancelled"}

func NewOpenCodeHarness(externalURL string) *OpenCodeHarness {
	return NewOpenCodeHarnessWithDB(externalURL, "")
}
func NewOpenCodeHarnessWithDB(externalURL, dbPath string) *OpenCodeHarness {
	binary := os.Getenv("OPENCODE_BIN")
	binary = cmp.Or(binary, "opencode")
	return &OpenCodeHarness{binary: binary, external: strings.TrimRight(externalURL, "/"), dbPath: strings.TrimSpace(dbPath), httpClient: &http.Client{Timeout: 60 * time.Second}, modelsCache: ttlCache[[]string]{ttl: time.Minute}, isolated: make(map[*ocServer]struct{}), isoPool: make(map[string]*ocServer), reloadCh: make(chan struct{}), closeCh: make(chan struct{}), pendingInterrupt: make(map[string]time.Time)}
}
func resolveOpenCodeDBPath(cfg *config.HubConfig) string {
	if cfg != nil {
		if sf := strings.TrimSpace(cfg.StateFile); sf != "" {
			if dir := filepath.Dir(sf); !isFilesystemRootPath(dir) {
				return filepath.Join(dir, "opencode.db")
			}
		}
		if root := strings.TrimSpace(cfg.ProjectRoot); root != "" && !isFilesystemRootPath(root) {
			return filepath.Join(root, "state", "opencode.db")
		}
	}
	return defaultIsolatedOpenCodeDBPath()
}
func defaultIsolatedOpenCodeDBPath() string {
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "pebble", "opencode.db")
	}
	return filepath.Join(os.TempDir(), "pebble", "opencode.db")
}
func (h *OpenCodeHarness) effectiveDBPath() string {
	if p := strings.TrimSpace(h.dbPath); p != "" {
		return p
	}
	return defaultIsolatedOpenCodeDBPath()
}
func (h *OpenCodeHarness) HasRuntimeSession(bot config.BotConfig, sessionID string) bool {
	if h == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	if _, ok := h.applied.Load(sid); ok {
		return true
	}
	var srv *ocServer
	if raw, ok := h.sessionSrv.Load(sid); ok {
		if s, _ := raw.(*ocServer); s != nil && !s.isDown() {
			srv = s
		}
	}
	if srv == nil {
		h.mu.Lock()
		if h.server != nil && !h.server.isDown() {
			srv = h.server
		}
		h.mu.Unlock()
	}
	if srv != nil && srv.baseURL != "" {
		api := ocAPI{base: srv.baseURL, pw: srv.password, client: h.httpClient}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		code, err := api.do(ctx, http.MethodGet, "/api/session/"+sid, nil, nil)
		cancel()
		if err == nil && code >= 200 && code < 300 {
			return true
		}
		if code == http.StatusNotFound {
			return false
		}
	}
	dbPath := strings.TrimSpace(bot.Env["OPENCODE_DB"])
	if dbPath == "" {
		dbPath = strings.TrimSpace(os.Getenv("OPENCODE_DB"))
	}
	if dbPath == "" {
		dbPath = h.effectiveDBPath()
	}
	if dbPath == "" {
		return true
	}
	info, err := os.Stat(dbPath)
	if err != nil || info.IsDir() {
		return true
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_busy_timeout=500")
	if err != nil {
		return true
	}
	defer func() { _ = db.Close() }()
	var found int
	qerr := db.QueryRow("SELECT 1 FROM session WHERE id = ? LIMIT 1", sid).Scan(&found)
	if qerr == nil {
		return true
	}
	if errors.Is(qerr, sql.ErrNoRows) {
		return false
	}
	return true
}
// SetStrictIsolation updates whether the shared OpenCode server isolates XDG_CONFIG_HOME
// from the host user profile. Flipping the flag reloads the shared server so the change
// takes effect immediately.
func (h *OpenCodeHarness) SetStrictIsolation(strict bool) {
	inherit := !strict
	if h.inheritHostConfig.Swap(inherit) != inherit {
		h.Reload()
	}
}
func (h *OpenCodeHarness) opencodeEnv(extra map[string]string) []string {
	return h.opencodeEnvFor(extra, !h.inheritHostConfig.Load())
}
func (h *OpenCodeHarness) opencodeEnvFor(extra map[string]string, strict bool) []string {
	merged := make(map[string]string, len(extra)+2)
	for k, v := range extra {
		merged[k] = v
	}
	if _, ok := merged["OPENCODE_DB"]; !ok && strings.TrimSpace(os.Getenv("OPENCODE_DB")) == "" {
		dbPath := h.effectiveDBPath()
		_ = os.MkdirAll(filepath.Dir(dbPath), 0o755)
		merged["OPENCODE_DB"] = dbPath
	}
	if _, ok := merged["OPENCODE_DISABLE_CHANNEL_DB"]; !ok && strings.TrimSpace(os.Getenv("OPENCODE_DISABLE_CHANNEL_DB")) == "" {
		merged["OPENCODE_DISABLE_CHANNEL_DB"] = "1"
	}
	if strict {
		if _, ok := merged["XDG_CONFIG_HOME"]; !ok {
			xdgDir := filepath.Join(filepath.Dir(h.effectiveDBPath()), "harnesses", "opencode", "xdg-config")
			if err := os.MkdirAll(filepath.Join(xdgDir, "opencode"), 0o700); err == nil {
				if home := hostUserHomeDir(); home != "" {
					syncAuthFile(filepath.Join(home, ".config", "opencode", "auth.json"), filepath.Join(xdgDir, "opencode", "auth.json"))
				}
				merged["XDG_CONFIG_HOME"] = xdgDir
			}
		}
	}
	base := augmentedEnv(nil)
	filtered := make([]string, 0, len(base)+len(merged))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_CONFIG", "BOT_HUB_CONFIG", "PEBBLE_HOP", "BOT_HUB_HOP", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT":
			continue
		}
		filtered = append(filtered, kv)
	}
	for k, v := range merged {
		filtered = setEnvVar(filtered, k, v)
	}
	return filtered
}
func isBaselineOpenCodeExtraEnvKey(key string) bool {
	switch key {
	case "PEBBLE_URL", "PEBBLE_BOT_ID", "PEBBLE_HOP", "PEBBLE_CONFIG",
		"PEBBLE_API_TOKEN", "PEBBLE_PROJECT_TARGET",
		"PEBBLE_COORDINATOR_CAN_APPROVE",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY",
		"AGENT_BROWSER_SESSION", "AGENT_BROWSER_PROFILE",
		"DISABLE_AUTO_COMPACT":
		return true
	}
	return false
}
func hasCustomOpenCodeEnv(opts RunOptions) bool {
	for k := range opts.Bot.Env {
		if strings.TrimSpace(k) != "" {
			return true
		}
	}
	for k := range opts.ExtraEnv {
		if k = strings.TrimSpace(k); k != "" && !isBaselineOpenCodeExtraEnvKey(k) {
			return true
		}
	}
	return false
}
func (h *OpenCodeHarness) requiresStrictIsolation(opts RunOptions) bool {
	if opts.isTextOnly() || hasCustomOpenCodeEnv(opts) {
		return true
	}
	return opts.mcpRole() != "" || strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.SystemPromptAppend) != ""
}
func (h *OpenCodeHarness) needsIsolatedServer(opts RunOptions) bool {
	if h.requiresStrictIsolation(opts) {
		return true
	}
	if h.external != "" {
		return false
	}
	return opts.Ephemeral || opts.NoPool || opts.SkipWorkspaceWrites || isExternalWorkspace(opts) || strings.TrimSpace(opts.SystemPromptAppend) != ""
}
func opencodeTaskIDFromOpts(opts RunOptions) string {
	if id := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]); id != "" {
		return id
	}
	return strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"])
}
func sanitizeOpenCodeTaskKey(taskID string) string {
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
func OpenCodeTaskConfigDir(taskID string) string {
	key := sanitizeOpenCodeTaskKey(taskID)
	if key == "" {
		return ""
	}
	return filepath.Join(os.TempDir(), "pebble-oc-tasks", key)
}
func CleanupOpenCodeTaskConfig(taskID string) {
	dir := OpenCodeTaskConfigDir(taskID)
	if dir == "" {
		return
	}
	_ = os.RemoveAll(dir)
}
func isPersistentOpenCodeTaskDir(opts RunOptions) bool {
	return opencodeTaskIDFromOpts(opts) != "" && !opts.Ephemeral && !opts.ProbeMode && !opts.isTextOnly()
}
func isPersistentOpenCodeIsoDir(opts RunOptions) bool {
	return !opts.Ephemeral && !opts.ProbeMode && !opts.isTextOnly()
}
type ocIsoDirCacheEntry struct {
	botID, botWS, cfgWS, sysAppend, tmpDir string
	isCU                                   bool
	out                                    string
}

var ocIsoDirCache [64]atomic.Pointer[ocIsoDirCacheEntry]

func fastHashHarnessStr(h uint32, s string) uint32 {
	n := len(s)
	h ^= uint32(n)
	h *= 16777619
	if n > 0 {
		h ^= uint32(s[0]) | (uint32(s[n>>1]) << 8) | (uint32(s[n-1]) << 16)
		h *= 16777619
	}
	return h
}

func openCodeDeterministicIsoConfigDir(opts RunOptions) string {
	isCU := opts.isComputerUseRole()
	tmpDir := os.TempDir()
	var kh uint32 = 2166136261
	if isCU {
		kh ^= 1
		kh *= 16777619
	}
	kh = fastHashHarnessStr(kh, opts.Bot.ID)
	kh = fastHashHarnessStr(kh, opts.Bot.Workspace)
	kh = fastHashHarnessStr(kh, opts.ConfigWorkspace)
	kh = fastHashHarnessStr(kh, opts.SystemPromptAppend)
	kh = fastHashHarnessStr(kh, tmpDir)
	slot := kh & 63
	if e := ocIsoDirCache[slot].Load(); e != nil &&
		e.isCU == isCU &&
		e.botID == opts.Bot.ID &&
		e.botWS == opts.Bot.Workspace &&
		e.cfgWS == opts.ConfigWorkspace &&
		e.sysAppend == opts.SystemPromptAppend &&
		e.tmpDir == tmpDir {
		return e.out
	}
	botID := strings.TrimSpace(opts.Bot.ID)
	botWS := filepath.Clean(strings.TrimSpace(opts.Bot.Workspace))
	cfgWS := filepath.Clean(strings.TrimSpace(opts.ConfigWorkspace))
	sysAppend := strings.TrimSpace(opts.SystemPromptAppend)
	var stackBuf [256]byte
	buf := stackBuf[:0]
	buf = append(buf, botID...)
	buf = append(buf, 0)
	buf = append(buf, botWS...)
	buf = append(buf, 0)
	buf = append(buf, cfgWS...)
	buf = append(buf, 0)
	if isCU {
		buf = append(buf, "true"...)
	} else {
		buf = append(buf, "false"...)
	}
	buf = append(buf, 0)
	buf = append(buf, sysAppend...)
	sum := sha256.Sum256(buf)
	var hexBuf [16]byte
	hex.Encode(hexBuf[:], sum[:8])
	out := filepath.Join(tmpDir, "pebble-oc-iso", string(hexBuf[:]))
	ocIsoDirCache[slot].Store(&ocIsoDirCacheEntry{
		botID:     opts.Bot.ID,
		botWS:     opts.Bot.Workspace,
		cfgWS:     opts.ConfigWorkspace,
		sysAppend: opts.SystemPromptAppend,
		tmpDir:    tmpDir,
		isCU:      isCU,
		out:       out,
	})
	return out
}
func buildIsolatedOpenCodeConfig(opts RunOptions) (tmpDir, cfgPath string, cfgJSON []byte, err error) {
	persistentDir := isPersistentOpenCodeIsoDir(opts)
	if isPersistentOpenCodeTaskDir(opts) {
		tmpDir = OpenCodeTaskConfigDir(opencodeTaskIDFromOpts(opts))
		if err = os.MkdirAll(tmpDir, 0o700); err != nil {
			return "", "", nil, fmt.Errorf("create persistent opencode task dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			return "", "", nil, chmodErr
		}
	} else if persistentDir {
		tmpDir = openCodeDeterministicIsoConfigDir(opts)
		if err = os.MkdirAll(tmpDir, 0o700); err != nil {
			return "", "", nil, fmt.Errorf("create deterministic isolated opencode dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			return "", "", nil, chmodErr
		}
	} else {
		if tmpDir, err = os.MkdirTemp("", "pebble-oc-iso-*"); err != nil {
			return "", "", nil, fmt.Errorf("create isolated opencode dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", "", nil, chmodErr
		}
	}
	cleanupOnErr := func() {
		if !persistentDir {
			_ = os.RemoveAll(tmpDir)
		}
	}
	doc, textOnly, isComputerUse, sysAppend, hasTaskID, loadedFromConfigWS := map[string]any{"$schema": "https://opencode.ai/config.json"}, opts.isTextOnly(), opts.isComputerUseRole(), strings.TrimSpace(opts.SystemPromptAppend), strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"]) != "", false
	if !textOnly && !isComputerUse {
		var raw []byte
		var rerr error
		if opts.Bot.Workspace != "" {
			raw, rerr = os.ReadFile(filepath.Join(opts.Bot.Workspace, "opencode.json"))
		}
		if (rerr != nil || len(raw) == 0) && isExternalWorkspace(opts) {
			raw, rerr = os.ReadFile(filepath.Join(opts.ConfigWorkspace, "opencode.json"))
			zzSet(rerr == nil && len(raw) > 0, &loadedFromConfigWS, true)
		}
		if rerr == nil && len(raw) > 0 {
			_ = json.Unmarshal(raw, &doc)
		}
	}
	const relPlatInstr, legacyRelPlatInstr, relUserInstr = "_shared/" + config.PlatformInstructionsFilename, "_shared/" + config.LegacyPlatformInstructionsFilename, "_shared/" + config.SharedUserMDFilename
	platPath, hasPlatFile := strings.TrimSpace(opts.PlatformInstructionsPath), false
	userMDPath, hasUserMDFile := "", false
	if platPath != "" {
		if info, serr := os.Stat(platPath); serr == nil && !info.IsDir() {
			hasPlatFile = true
		}
		candUser := filepath.Join(filepath.Dir(platPath), config.SharedUserMDFilename)
		if rawUser, uerr := os.ReadFile(candUser); uerr == nil && strings.TrimSpace(string(rawUser)) != "" {
			userMDPath, hasUserMDFile = candUser, true
		}
	}
	if externalOrIsolated := shouldAvoidWorkspaceMutation(opts); !textOnly && (sysAppend != "" || hasTaskID) {
		if sysAppend != "" {
			instrPath, wantContent := filepath.Join(tmpDir, "instructions.md"), []byte(sysAppend+"\n")
			if werr := writeFileIfChanged(instrPath, wantContent, 0o600); werr != nil {
				cleanupOnErr()
				return "", "", nil, fmt.Errorf("write isolated opencode instructions: %w", werr)
			}
			doc["instructions"] = []string{instrPath}
		} else {
			doc["instructions"] = []string{}
		}
	} else if !opts.ProbeMode && !textOnly && !isComputerUse && (loadedFromConfigWS || (externalOrIsolated && (hasPlatFile || hasUserMDFile))) {
		var nextInstr []string
		seenInstr := map[string]bool{}
		addInstr := func(p string) {
			if p = strings.TrimSpace(p); p == "" || seenInstr[p] {
				return
			}
			seenInstr[p], nextInstr = true, append(nextInstr, p)
		}
		if rawList, ok := doc["instructions"].([]any); ok {
			for _, item := range rawList {
				s, ok := item.(string)
				if !ok {
					continue
				}
				trimmed := strings.TrimSpace(s)
				if trimmed == "" || trimmed == legacyRelPlatInstr {
					continue
				}
				if trimmed == relPlatInstr && hasPlatFile && externalOrIsolated {
					addInstr(platPath)
					continue
				}
				if trimmed == relUserInstr && externalOrIsolated {
					if hasUserMDFile {
						addInstr(userMDPath)
					}
					continue
				}
				if loadedFromConfigWS && !filepath.IsAbs(trimmed) && opts.Bot.Workspace != "" {
					if _, serr := os.Stat(filepath.Join(opts.Bot.Workspace, trimmed)); os.IsNotExist(serr) {
						cand := filepath.Join(opts.ConfigWorkspace, trimmed)
						if info, cerr := os.Stat(cand); cerr == nil && !info.IsDir() {
							addInstr(cand)
							continue
						}
					}
				}
				addInstr(trimmed)
			}
		}
		if hasPlatFile && externalOrIsolated {
			addInstr(platPath)
		}
		if hasUserMDFile && externalOrIsolated {
			addInstr(userMDPath)
		}
		if len(nextInstr) > 0 {
			doc["instructions"] = nextInstr
		}
	}
	mcpMap, _ := doc["mcp"].(map[string]any)
	zzSet(mcpMap == nil, &mcpMap, map[string]any{})
	delete(mcpMap, config.LegacyMCPServerName)
	delete(mcpMap, config.MCPServerName)
	servers := map[string]any{}
	if !textOnly && !isComputerUse {
		if existing, ok := mcpMap["servers"].(map[string]any); ok {
			for k, v := range existing {
				if k == config.MCPServerName || k == config.LegacyMCPServerName {
					continue
				}
				servers[k] = v
			}
		}
	}
	if !textOnly && len(opts.MCPCommand) > 0 {
		srvCfg := map[string]any{"type": "local", "command": opts.MCPCommand, "timeout": 86400000}
		if mcpEnv := effectiveMCPEnv(opts); len(mcpEnv) > 0 {
			envCopy := make(map[string]string, len(mcpEnv))
			for k, v := range mcpEnv {
				envCopy[k] = v
			}
			srvCfg["environment"] = envCopy
		}
		servers[config.MCPServerName] = srvCfg
	}
	mcpMap["servers"] = servers
	if doc["mcp"] = mcpMap; !textOnly {
		if roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths); len(roDirs) > 0 {
			permMap, _ := doc["permission"].(map[string]any)
			zzSet(permMap == nil && doc["permission"] == nil, &permMap, map[string]any{})
			if permMap != nil {
				extDir, _ := permMap["external_directory"].(map[string]any)
				zzSet(extDir == nil && permMap["external_directory"] == nil, &extDir, map[string]any{})
				if extDir != nil {
					for _, dir := range roDirs {
						if _, exists := extDir[dir]; !exists {
							extDir[dir] = "allow"
						}
					}
					permMap["external_directory"] = extDir
					doc["permission"] = permMap
				}
			}
		}
	}
	if cfgJSON, err = json.Marshal(doc); err != nil {
		cleanupOnErr()
		return "", "", nil, err
	}
	cfgPath = filepath.Join(tmpDir, "opencode.json")
	if err := writeFileIfChanged(cfgPath, append(append([]byte(nil), cfgJSON...), '\n'), 0o600); err != nil {
		cleanupOnErr()
		return "", "", nil, err
	}
	return tmpDir, cfgPath, cfgJSON, nil
}
func (h *OpenCodeHarness) apiClient(base, pw string) *ocAPI {
	return &ocAPI{base: base, pw: pw, client: h.httpClient}
}
func (h *OpenCodeHarness) Kind() string  { return "opencode" }
func (h *OpenCodeHarness) Label() string { return "OpenCode" }
func (h *OpenCodeHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk, config.PermissionModePlan}, InteractiveApproval: true, SupportsAllowAlways: true}
}
func (h *OpenCodeHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	return []ModelOptionDescriptor{
		{
			ID:    ModelOptionIDEffort,
			Kind:  ModelOptionKindSelect,
			Label: "Thinking level",
			Options: []OptionChoice{
				{Value: "low", Label: "Low"},
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
				{Value: "xhigh", Label: "Extra High"},
				{Value: "max", Label: "Max"},
			},
		},
	}
}
func (h *OpenCodeHarness) SupportsCompact() bool { return true }
func (h *OpenCodeHarness) SupportsSteer() bool   { return true }
func (h *OpenCodeHarness) lookupModelContextWindow(provider, model, fallback string) int {
	var cands []string
	p, m := strings.TrimSpace(provider), strings.TrimSpace(model)
	if p != "" && m != "" {
		cands = append(cands, p+"/"+m)
	}
	if m != "" {
		cands = append(cands, m)
	}
	if f := strings.TrimSpace(fallback); f != "" {
		cands = append(cands, f)
		if _, id, ok := strings.Cut(f, "/"); ok && strings.TrimSpace(id) != "" {
			cands = append(cands, strings.TrimSpace(id))
		}
	}
	for _, key := range cands {
		if v, ok := h.modelWindows.Load(key); ok {
			if cw, ok := v.(int); ok && cw > 0 {
				return cw
			}
		}
	}
	return 0
}
func (h *OpenCodeHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryFileURI, MaxInlineImageBytes: 8 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
func (h *OpenCodeHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("OPENCODE_BIN", "opencode", h.binary)
}
func (h *OpenCodeHarness) effectiveKillGrace() time.Duration {
	if h.killGrace > 0 {
		return h.killGrace
	}
	return 2 * time.Second
}
func (h *OpenCodeHarness) effectiveInterruptWait() time.Duration {
	if h.interruptWait > 0 {
		return h.interruptWait
	}
	return 500 * time.Millisecond
}
func (h *OpenCodeHarness) ensureChannelsLocked() (closeCh, reloadCh <-chan struct{}, gen uint64) {
	if h.closeCh == nil {
		h.closeCh = make(chan struct{})
	}
	if h.reloadCh == nil {
		h.reloadCh = make(chan struct{})
	}
	return h.closeCh, h.reloadCh, h.reloadGen
}
func (h *OpenCodeHarness) ensure(ctx context.Context) (*ocServer, error) {
	srv, _, err := h.ensureObserved(ctx)
	return srv, err
}
func (h *OpenCodeHarness) ensureObserved(ctx context.Context) (*ocServer, poolAcquireInfo, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, poolAcquireInfo{}, errors.New("opencode harness closed")
	}
	if h.server != nil {
		srv := h.server
		h.mu.Unlock()
		return srv, poolAcquireInfo{Reused: true}, nil
	}
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, poolAcquireInfo{}, err
	}
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, poolAcquireInfo{}, errors.New("opencode harness closed")
	}
	if h.server != nil {
		srv := h.server
		h.mu.Unlock()
		return srv, poolAcquireInfo{Reused: true}, nil
	}
	closeCh, reloadCh, startGen := h.ensureChannelsLocked()
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, poolAcquireInfo{}, err
	}
	spawnStart := time.Now()
	base, pw := h.external, os.Getenv("OPENCODE_SERVER_PASSWORD")
	var cmd *exec.Cmd
	var exited chan struct{}
	if base == "" {
		port, err := freePort()
		if err != nil {
			return nil, poolAcquireInfo{}, err
		}
		pw = randHex(16)
		base = fmt.Sprintf("http://127.0.0.1:%d", port)
		bin, ok := h.resolveBinary()
		if !ok {
			bin = h.binary
		}
		env := h.opencodeEnv(map[string]string{"OPENCODE_SERVER_PASSWORD": pw})
		cmd, err = startCmdRetryBusy(func() *exec.Cmd {
			c := exec.Command(bin, "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
			c.Env = env
			configureProcessGroup(c)
			return c
		})
		if err != nil {
			return nil, poolAcquireInfo{}, fmt.Errorf("start opencode serve: %w", err)
		}
		exited = make(chan struct{})
	}
	srv := &ocServer{baseURL: base, password: pw, cmd: cmd, exited: exited, down: make(chan struct{}), resyncCh: make(chan struct{}), subs: make(map[string]*ocSub)}
	if cmd != nil {
		doneProc := func(error) {}
		if cmd.Process != nil {
			doneProc = runtimeenv.RegisterManagedProcess("harness", "opencode", cmd.Process.Pid)
		}
		go func() {
			err := cmd.Wait()
			h.mu.Lock()
			intentional := h.closed || h.server != srv
			if h.server == srv {
				log.Printf("[opencode] server exited: %v", err)
				h.resetLocked()
			}
			h.mu.Unlock()
			if intentional {
				doneProc(nil)
			} else {
				doneProc(err)
			}
			close(exited)
			srv.markDown()
		}()
	}
	cleanupFailedStart := func() {
		if srv.stopEv != nil {
			srv.stopEv()
		}
		srv.markDown()
		if cmd != nil {
			terminateProcessGroup(cmd, exited, 0)
		}
	}
	healthCtx, cancelHealth := context.WithCancel(ctx)
	go func() {
		select {
		case <-srv.down:
			cancelHealth()
		case <-closeCh:
			cancelHealth()
		case <-reloadCh:
			cancelHealth()
		case <-healthCtx.Done():
		}
	}()
	err := waitHealthy(healthCtx, base, pw)
	cancelHealth()
	if err != nil {
		cleanupFailedStart()
		select {
		case <-closeCh:
			return nil, poolAcquireInfo{}, errors.New("opencode harness closed")
		case <-reloadCh:
			return nil, poolAcquireInfo{}, errors.New("opencode harness reloaded during startup")
		default:
		}
		if ctx.Err() != nil {
			return nil, poolAcquireInfo{}, ctx.Err()
		}
		if cmd != nil && srv.isDown() {
			return nil, poolAcquireInfo{}, errors.New("opencode server exited before becoming healthy")
		}
		return nil, poolAcquireInfo{}, err
	}
	evCtx, cancelEv := context.WithCancel(context.Background())
	srv.stopEv = cancelEv
	ready := make(chan struct{})
	go h.eventLoop(evCtx, srv, ready)
	sseTimer := time.NewTimer(15 * time.Second)
	defer sseTimer.Stop()
	select {
	case <-ready:
	case <-ctx.Done():
		cleanupFailedStart()
		return nil, poolAcquireInfo{}, ctx.Err()
	case <-closeCh:
		cleanupFailedStart()
		return nil, poolAcquireInfo{}, errors.New("opencode harness closed")
	case <-reloadCh:
		cleanupFailedStart()
		return nil, poolAcquireInfo{}, errors.New("opencode harness reloaded during startup")
	case <-srv.down:
		cleanupFailedStart()
		return nil, poolAcquireInfo{}, errors.New("opencode server exited before event stream connected")
	case <-sseTimer.C:
		cleanupFailedStart()
		return nil, poolAcquireInfo{}, errors.New("opencode event stream did not connect")
	}
	h.mu.Lock()
	if h.closed || h.reloadGen != startGen || srv.isDown() {
		wasClosed, wasReloaded := h.closed, h.reloadGen != startGen
		h.mu.Unlock()
		cleanupFailedStart()
		if wasClosed {
			return nil, poolAcquireInfo{}, errors.New("opencode harness closed")
		}
		if wasReloaded {
			return nil, poolAcquireInfo{}, errors.New("opencode harness reloaded during startup")
		}
		return nil, poolAcquireInfo{}, errors.New("opencode server exited during startup")
	}
	h.server = srv
	h.mu.Unlock()
	if cmd != nil {
		log.Printf("[opencode] server ready at %s (pid %d)", base, cmd.Process.Pid)
	}
	return srv, poolAcquireInfo{Reused: false, AcquireSpawnMs: time.Since(spawnStart).Milliseconds()}, nil
}
func opencodeIsolatedPoolKey(opts RunOptions) string {
	h := sha256.New()
	var lenBuf [20]byte
	writePart := func(k, v string) {
		writeHashString(h, k)
		_, _ = h.Write([]byte{'='})
		_, _ = h.Write(strconv.AppendInt(lenBuf[:0], int64(len(v)), 10))
		_, _ = h.Write([]byte{':'})
		writeHashString(h, v)
		_, _ = h.Write([]byte{'\n'})
	}
	writePart("ws", opts.Bot.Workspace)
	writePart("cfgws", opts.ConfigWorkspace)
	writePart("sys", strings.TrimSpace(opts.SystemPromptAppend))
	writePart("plat", strings.TrimSpace(opts.PlatformInstructionsPath))
	if opts.SkipWorkspaceWrites {
		writePart("skip", "true")
	} else {
		writePart("skip", "false")
	}
	writePart("role", opts.mcpRole())
	writePart("task", opencodeTaskIDFromOpts(opts))
	writePart("env", computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP).Digest)
	for _, arg := range opts.MCPCommand {
		writePart("mcp", arg)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var out [sha256.Size * 2]byte
	hex.Encode(out[:], sum[:])
	return string(out[:])
}
func (h *OpenCodeHarness) effectiveIsoIdleTTL() time.Duration {
	if h.isoIdleTTL != nil {
		return *h.isoIdleTTL
	}
	return configuredProcIdleTTL()
}
func (h *OpenCodeHarness) effectiveIsoReapInterval() time.Duration {
	if h.isoReapInterval > 0 {
		return h.isoReapInterval
	}
	return defaultProcReapInterval
}
func (h *OpenCodeHarness) ensureIsoReaperLocked() {
	if h.stopIsoReaper != nil || h.closed {
		return
	}
	if ttl := h.effectiveIsoIdleTTL(); ttl <= 0 {
		return
	}
	interval, stop := h.effectiveIsoReapInterval(), make(chan struct{})
	h.stopIsoReaper = stop
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				h.reapIdleIsolated(now)
			}
		}
	}()
}
func (h *OpenCodeHarness) reapIdleIsolated(now time.Time) {
	ttl := h.effectiveIsoIdleTTL()
	if ttl <= 0 {
		return
	}
	var toKill []*ocServer
	h.mu.Lock()
	for k, s := range h.isoPool {
		if s == nil {
			delete(h.isoPool, k)
			continue
		}
		if s.inUse == 0 && (s.isDown() || now.Sub(s.lastUsed) >= ttl) {
			if s.stopEv != nil {
				s.stopEv()
			}
			s.markDown()
			delete(h.isoPool, k)
			delete(h.isolated, s)
			toKill = append(toKill, s)
		}
	}
	h.mu.Unlock()
	grace := h.effectiveKillGrace()
	for _, s := range toKill {
		if s.cmd != nil {
			terminateProcessGroup(s.cmd, s.exited, grace)
		}
		if s.tempDir != "" {
			_ = os.RemoveAll(s.tempDir)
		}
	}
}
func (h *OpenCodeHarness) isoPoolReleaseFunc(srv *ocServer) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			if srv.inUse > 0 {
				srv.inUse--
			}
			srv.lastUsed = time.Now()
			h.mu.Unlock()
		})
	}
}
func (h *OpenCodeHarness) acquireIsolatedServer(ctx context.Context, opts RunOptions) (*ocServer, func(), poolAcquireInfo, error) {
	if opts.Ephemeral || opts.NoPool || opts.isTextOnly() || strings.TrimSpace(opts.Bot.ID) == "" {
		spawnStart := time.Now()
		srv, release, err := h.startIsolatedServer(ctx, opts)
		return srv, release, poolAcquireInfo{Reused: false, AcquireSpawnMs: time.Since(spawnStart).Milliseconds()}, err
	}
	poolKey := strings.TrimSpace(opts.Bot.ID)
	if taskID := opencodeTaskIDFromOpts(opts); taskID != "" {
		poolKey = "task:" + taskID
	}
	envFP := computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeMCP)
	isoKey := opencodeIsolatedPoolKey(opts)
	var info poolAcquireInfo
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, info, errors.New("opencode harness closed")
	}
	if existing := h.isoPool[poolKey]; existing != nil && !existing.isDown() && existing.isoKey == isoKey && existing.coversReadOnlyPaths(opts.ReadOnlyPaths) {
		existing.inUse++
		existing.lastUsed = time.Now()
		h.ensureIsoReaperLocked()
		h.mu.Unlock()
		return existing, h.isoPoolReleaseFunc(existing), poolAcquireInfo{Reused: true}, nil
	} else if existing != nil {
		reason, detail := "iso_key_changed", ""
		if existing.isDown() {
			reason = "proc_dead"
		} else if existing.envFP.Digest != envFP.Digest {
			reason = "pool_env_digest_changed"
			detail = strings.Join(diffPoolEnvFingerprint(existing.envFP, envFP), ",")
		} else if !existing.coversReadOnlyPaths(opts.ReadOnlyPaths) {
			reason = "read_only_paths_changed"
		}
		info.ColdReason, info.EvictDetail = reason, detail
		log.Printf("[harness] pool evict key=%s reason=%s detail=%s", poolKey, reason, detail)
	}
	h.mu.Unlock()
	spawnStart := time.Now()
	srv, release, err := h.startIsolatedServer(ctx, opts)
	info.AcquireSpawnMs = time.Since(spawnStart).Milliseconds()
	if err != nil {
		return nil, nil, info, err
	}
	roSet := make(map[string]struct{}, len(opts.ReadOnlyPaths))
	for _, dir := range normalizedReadOnlyPaths(opts.ReadOnlyPaths) {
		roSet[dir] = struct{}{}
	}
	var replaced *ocServer
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		release()
		return nil, nil, info, errors.New("opencode harness closed")
	}
	if h.isoPool == nil {
		h.isoPool = make(map[string]*ocServer)
	}
	if existing := h.isoPool[poolKey]; existing != nil && existing != srv {
		if !existing.isDown() && existing.isoKey == isoKey && existing.coversReadOnlyPaths(opts.ReadOnlyPaths) {
			existing.inUse++
			existing.lastUsed = time.Now()
			h.ensureIsoReaperLocked()
			h.mu.Unlock()
			release()
			return existing, h.isoPoolReleaseFunc(existing), poolAcquireInfo{Reused: true}, nil
		}
		replaced = existing
		delete(h.isolated, existing)
	}
	srv.poolKey, srv.isoKey, srv.readOnlyPaths, srv.envFP = poolKey, isoKey, roSet, envFP
	srv.inUse = 1
	srv.lastUsed = time.Now()
	h.isoPool[poolKey] = srv
	h.ensureIsoReaperLocked()
	h.mu.Unlock()
	if replaced != nil {
		if replaced.stopEv != nil {
			replaced.stopEv()
		}
		replaced.markDown()
		if replaced.cmd != nil {
			terminateProcessGroup(replaced.cmd, replaced.exited, h.effectiveKillGrace())
		}
		if replaced.tempDir != "" {
			_ = os.RemoveAll(replaced.tempDir)
		}
	}
	return srv, h.isoPoolReleaseFunc(srv), info, nil
}
func (h *OpenCodeHarness) startIsolatedServer(ctx context.Context, opts RunOptions) (*ocServer, func(), error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, errors.New("opencode harness closed")
	}
	if h.closeCh == nil {
		h.closeCh = make(chan struct{})
	}
	closeCh := h.closeCh
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	bin, ok := h.resolveBinary()
	if !ok {
		if h.external != "" {
			return nil, nil, errors.New("opencode external server cannot enforce isolated role/task/probe/text-only mode without a local opencode binary")
		}
		bin = h.binary
	}
	tmpDir, cfgPath, cfgJSON, err := buildIsolatedOpenCodeConfig(opts)
	if err != nil {
		return nil, nil, err
	}
	removeTmpDir := !isPersistentOpenCodeIsoDir(opts)
	port, err := freePort()
	if err != nil {
		if removeTmpDir {
			_ = os.RemoveAll(tmpDir)
		}
		return nil, nil, err
	}
	pooled := !opts.Ephemeral && !opts.NoPool
	pw, base, extra := randHex(16), fmt.Sprintf("http://127.0.0.1:%d", port), make(map[string]string, len(opts.Bot.Env)+len(opts.MCPEnv)+len(opts.ExtraEnv)+4)
	for k, v := range opts.Bot.Env {
		if pooled && isHopEnvKey(k) {
			continue
		}
		extra[k] = v
	}
	for k, v := range opts.MCPEnv {
		if pooled && isHopEnvKey(k) {
			continue
		}
		extra[k] = v
	}
	for k, v := range opts.ExtraEnv {
		if pooled && isHopEnvKey(k) {
			continue
		}
		extra[k] = v
	}
	extra["OPENCODE_SERVER_PASSWORD"], extra["OPENCODE_CONFIG"], extra["OPENCODE_CONFIG_CONTENT"] = pw, cfgPath, string(cfgJSON)
	if opts.Ephemeral || opts.isTextOnly() {
		extra["OPENCODE_DB"] = filepath.Join(tmpDir, "opencode.db")
	}
	env := h.opencodeEnvFor(extra, isStrictHarnessIsolation(opts))
	if dirs := runtimeenv.WorkspaceBinDirs(opts.Bot.Workspace); len(dirs) > 0 {
		env = runtimeenv.PrependPathEnv(env, dirs)
	}
	cmd, err := startCmdRetryBusy(func() *exec.Cmd {
		c := exec.Command(bin, "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
		if opts.Bot.Workspace != "" {
			c.Dir = opts.Bot.Workspace
		}
		c.Env = env
		configureProcessGroup(c)
		return c
	})
	if err != nil {
		if removeTmpDir {
			_ = os.RemoveAll(tmpDir)
		}
		return nil, nil, fmt.Errorf("start isolated opencode serve: %w", err)
	}
	exited, srvTmpDir := make(chan struct{}), ""
	zzSet(removeTmpDir, &srvTmpDir, tmpDir)
	srv := &ocServer{baseURL: base, password: pw, cmd: cmd, exited: exited, down: make(chan struct{}), tempDir: srvTmpDir, resyncCh: make(chan struct{}), subs: make(map[string]*ocSub)}
	doneProc := func(error) {}
	if cmd != nil && cmd.Process != nil {
		doneProc = runtimeenv.RegisterManagedProcess("harness", "opencode-iso", cmd.Process.Pid)
	}
	go func() {
		waitErr := cmd.Wait()
		h.mu.Lock()
		_, stillTracked := h.isolated[srv]
		delete(h.isolated, srv)
		if srv.poolKey != "" && h.isoPool[srv.poolKey] == srv {
			delete(h.isoPool, srv.poolKey)
		}
		intentional := h.closed || !stillTracked
		h.mu.Unlock()
		if intentional {
			doneProc(nil)
		} else {
			doneProc(waitErr)
		}
		close(exited)
		srv.markDown()
	}()
	cleanupServer := func(grace time.Duration) {
		h.mu.Lock()
		delete(h.isolated, srv)
		h.mu.Unlock()
		if srv.stopEv != nil {
			srv.stopEv()
		}
		srv.markDown()
		terminateProcessGroup(cmd, exited, grace)
		if srv.tempDir != "" {
			_ = os.RemoveAll(srv.tempDir)
		}
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cleanupServer(0)
		return nil, nil, errors.New("opencode harness closed")
	}
	if h.isolated == nil {
		h.isolated = make(map[*ocServer]struct{})
	}
	h.isolated[srv] = struct{}{}
	h.mu.Unlock()
	healthCtx, cancelHealth := context.WithCancel(ctx)
	go func() {
		select {
		case <-srv.down:
			cancelHealth()
		case <-closeCh:
			cancelHealth()
		case <-healthCtx.Done():
		}
	}()
	err = waitHealthy(healthCtx, base, pw)
	cancelHealth()
	if err != nil {
		cleanupServer(0)
		select {
		case <-closeCh:
			return nil, nil, errors.New("opencode harness closed")
		default:
		}
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if srv.isDown() {
			return nil, nil, errors.New("isolated opencode server exited before becoming healthy")
		}
		return nil, nil, err
	}
	evCtx, cancelEv := context.WithCancel(context.Background())
	srv.stopEv = cancelEv
	ready := make(chan struct{})
	go h.eventLoop(evCtx, srv, ready)
	sseTimer := time.NewTimer(15 * time.Second)
	defer sseTimer.Stop()
	select {
	case <-ready:
	case <-ctx.Done():
		cleanupServer(0)
		return nil, nil, ctx.Err()
	case <-closeCh:
		cleanupServer(0)
		return nil, nil, errors.New("opencode harness closed")
	case <-srv.down:
		cleanupServer(0)
		return nil, nil, errors.New("isolated opencode server exited before event stream connected")
	case <-sseTimer.C:
		cleanupServer(0)
		return nil, nil, errors.New("isolated opencode event stream did not connect")
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { cleanupServer(h.effectiveKillGrace()) }) }
	return srv, release, nil
}
func (h *OpenCodeHarness) resetLocked() {
	if h.server != nil {
		if h.server.stopEv != nil {
			h.server.stopEv()
		}
		h.server.markDown()
		h.server = nil
	}
}
func (h *OpenCodeHarness) Close() {
	h.mu.Lock()
	if !h.closed {
		if h.closed = true; h.closeCh != nil {
			close(h.closeCh)
		}
	}
	if h.stopIsoReaper != nil {
		close(h.stopIsoReaper)
		h.stopIsoReaper = nil
	}
	srv := h.server
	h.resetLocked()
	var iso []*ocServer
	for s := range h.isolated {
		if s.stopEv != nil {
			s.stopEv()
		}
		s.markDown()
		iso = append(iso, s)
		delete(h.isolated, s)
	}
	h.isoPool = make(map[string]*ocServer)
	h.mu.Unlock()
	grace := h.effectiveKillGrace()
	if srv != nil && srv.cmd != nil {
		terminateProcessGroup(srv.cmd, srv.exited, grace)
	}
	for _, s := range iso {
		if s.cmd != nil {
			terminateProcessGroup(s.cmd, s.exited, grace)
		}
		if s.tempDir != "" {
			_ = os.RemoveAll(s.tempDir)
		}
	}
}
func (h *OpenCodeHarness) Reload() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.reloadGen++
	if h.reloadCh != nil {
		close(h.reloadCh)
		h.reloadCh = make(chan struct{})
	}
	srv := h.server
	h.resetLocked()
	var pooledIso []*ocServer
	for k, s := range h.isoPool {
		if s.stopEv != nil {
			s.stopEv()
		}
		s.markDown()
		pooledIso = append(pooledIso, s)
		delete(h.isolated, s)
		delete(h.isoPool, k)
	}
	h.mu.Unlock()
	grace := h.effectiveKillGrace()
	if srv != nil && srv.cmd != nil {
		terminateProcessGroup(srv.cmd, srv.exited, grace)
	}
	for _, s := range pooledIso {
		if s.cmd != nil {
			terminateProcessGroup(s.cmd, s.exited, grace)
		}
		if s.tempDir != "" {
			_ = os.RemoveAll(s.tempDir)
		}
	}
	h.modelsCache.invalidate()
	h.modelWindows.Range(func(k, _ any) bool {
		h.modelWindows.Delete(k)
		return true
	})
	h.applied.Range(func(k, _ any) bool {
		h.applied.Delete(k)
		return true
	})
	h.appliedAgent.Range(func(k, _ any) bool {
		h.appliedAgent.Delete(k)
		return true
	})
	h.sessionSrv.Range(func(k, _ any) bool {
		h.sessionSrv.Delete(k)
		return true
	})
}
func (h *OpenCodeHarness) eventLoop(ctx context.Context, srv *ocServer, ready chan struct{}) {
	q := url.Values{}
	for _, t := range ocEventTypes {
		q.Add("types", t)
	}
	encodedQuery := q.Encode()
	useFilter := encodedQuery != ""
	var once sync.Once
	connectedOnce := false
	for ctx.Err() == nil {
		evURL := srv.baseURL + "/api/event"
		if useFilter {
			evURL += "?" + encodedQuery
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, evURL, nil)
		req.SetBasicAuth(serverUser(), srv.password)
		resp, err := http.DefaultClient.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
			dataPrefix := []byte("data:")
			for sc.Scan() {
				line := sc.Bytes()
				if !bytes.HasPrefix(line, dataPrefix) {
					continue
				}
				var evt ocEvent
				if json.Unmarshal(bytes.TrimSpace(line[5:]), &evt) != nil {
					continue
				}
				if evt.Type == "server.connected" {
					if connectedOnce {
						srv.notifyResync()
					}
					connectedOnce = true
					once.Do(func() { close(ready) })
					continue
				}
				srv.dispatch(evt)
			}
		} else if err == nil && resp != nil {
			status := resp.StatusCode
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			snippet := strings.TrimSpace(string(b))
			resp.Body.Close()
			resp = nil
			if useFilter && status == http.StatusBadRequest {
				log.Printf("[opencode] /api/event rejected types filter (HTTP %d: %s); retrying unfiltered", status, snippet)
				useFilter = false
				continue
			}
			if !connectedOnce {
				log.Printf("[opencode] /api/event returned HTTP %d: %s", status, snippet)
			}
		}
		if resp != nil {
			resp.Body.Close()
		}
		if ctx.Err() != nil {
			return
		}
		if connectedOnce {
			srv.notifyResync()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func (s *ocServer) dispatch(evt ocEvent) {
	var d struct {
		SessionID string `json:"sessionID"`
		Form      *struct {
			SessionID string `json:"sessionID"`
		} `json:"form"`
	}
	if json.Unmarshal(evt.Data, &d) != nil {
		return
	}
	sid := d.SessionID
	if sid == "" && d.Form != nil {
		sid = d.Form.SessionID
	}
	if sid == "" {
		return
	}
	s.subsMu.Lock()
	sub := s.subs[sid]
	s.subsMu.Unlock()
	if sub == nil {
		return
	}
	select {
	case sub.events <- evt:
	default:
		log.Printf("[opencode] dropped %s for %s (consumer lagging)", evt.Type, sid)
		select {
		case sub.resync <- struct{}{}:
		default:
		}
	}
}
func (s *ocServer) subscribe(sid string) *ocSub {
	sub := &ocSub{events: make(chan ocEvent, 1024), resync: make(chan struct{}, 1)}
	s.subsMu.Lock()
	if s.subs == nil {
		s.subs = make(map[string]*ocSub)
	}
	s.subs[sid] = sub
	s.subsMu.Unlock()
	return sub
}
func (s *ocServer) unsubscribe(sid string, sub *ocSub) {
	s.subsMu.Lock()
	if s.subs[sid] == sub {
		delete(s.subs, sid)
	}
	s.subsMu.Unlock()
}
func (h *OpenCodeHarness) markPendingInterrupt(sid string) {
	h.subsMu.Lock()
	if h.pendingInterrupt == nil {
		h.pendingInterrupt = make(map[string]time.Time)
	}
	h.pendingInterrupt[sid] = time.Now()
	h.subsMu.Unlock()
}
func (h *OpenCodeHarness) clearPendingInterrupt(sid string) {
	h.subsMu.Lock()
	delete(h.pendingInterrupt, sid)
	h.subsMu.Unlock()
}
func (h *OpenCodeHarness) consumePendingInterrupt(sid string) bool {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	ts, ok := h.pendingInterrupt[sid]
	if !ok {
		return false
	}
	delete(h.pendingInterrupt, sid)
	return time.Since(ts) <= 10*time.Second
}
