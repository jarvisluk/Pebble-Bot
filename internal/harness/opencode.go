package harness

import (
	"bot-hub/internal/config"
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type OpenCodeHarness struct {
	binary, external, dbPath                        string
	httpClient                                      *http.Client
	modelsCache                                     ttlCache[[]string]
	killGrace, interruptWait                        time.Duration
	startMu, mu                                     sync.Mutex
	server                                          *ocServer
	isolated                                        map[*ocServer]struct{}
	isoPool                                         map[string]*ocServer
	reloadGen                                       uint64
	reloadCh                                        chan struct{}
	closed                                          bool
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
	resyncMu                 sync.Mutex
	resyncCh                 chan struct{}
	subsMu                   sync.Mutex
	subs                     map[string]*ocSub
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

var ocEventTypes = []string{"session.text.delta", "session.text.ended", "session.reasoning.delta", "session.tool.input.started", "session.step.ended", "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted", "permission.asked", "permission.replied", "form.created", "form.replied", "form.cancelled", "todo.updated", "session.todo.updated"}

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
			return filepath.Join(filepath.Dir(sf), "opencode.db")
		}
		if root := strings.TrimSpace(cfg.ProjectRoot); root != "" {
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
func (h *OpenCodeHarness) opencodeEnv(extra map[string]string) []string {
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
	base := augmentedEnv(nil)
	filtered := make([]string, 0, len(base)+len(merged))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_CONFIG", "BOT_HUB_CONFIG", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT":
			continue
		}
		filtered = append(filtered, kv)
	}
	for k, v := range merged {
		filtered = setEnvVar(filtered, k, v)
	}
	return filtered
}
func (h *OpenCodeHarness) requiresStrictIsolation(opts RunOptions) bool {
	return zzPick(opts.isTextOnly() || opts.mcpRole() != "" || strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.SystemPromptAppend) != "", true, false)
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
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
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
	zzIf(len(out) > 96, func() { out = out[:96] })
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
func buildIsolatedOpenCodeConfig(opts RunOptions) (tmpDir, cfgPath string, cfgJSON []byte, err error) {
	persistentDir := isPersistentOpenCodeTaskDir(opts)
	if persistentDir {
		tmpDir = OpenCodeTaskConfigDir(opencodeTaskIDFromOpts(opts))
		if err = os.MkdirAll(tmpDir, 0o700); err != nil {
			return "", "", nil, fmt.Errorf("create persistent opencode task dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			return "", "", nil, chmodErr
		}
	} else {
		tmpDir, err = os.MkdirTemp("", "pebble-oc-iso-*")
		if err != nil {
			return "", "", nil, fmt.Errorf("create isolated opencode dir: %w", err)
		}
		if chmodErr := os.Chmod(tmpDir, 0o700); chmodErr != nil {
			_ = os.RemoveAll(tmpDir)
			return "", "", nil, chmodErr
		}
	}
	cleanupOnErr := func() { zzIf(!persistentDir, func() { _ = os.RemoveAll(tmpDir) }) }
	doc, textOnly, isComputerUse, sysAppend, hasTaskID, loadedFromConfigWS := map[string]any{"$schema": "https://opencode.ai/config.json"}, opts.isTextOnly(), opts.isComputerUseRole(), strings.TrimSpace(opts.SystemPromptAppend), strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"]) != "" || strings.TrimSpace(opts.MCPEnv["PEBBLE_TASK_ID"]) != "", false
	if !textOnly && !isComputerUse {
		var raw []byte
		var rerr error
		zzIf(opts.Bot.Workspace != "", func() { raw, rerr = os.ReadFile(filepath.Join(opts.Bot.Workspace, "opencode.json")) })
		if (rerr != nil || len(raw) == 0) && isExternalWorkspace(opts) {
			raw, rerr = os.ReadFile(filepath.Join(opts.ConfigWorkspace, "opencode.json"))
			zzIf(rerr == nil && len(raw) > 0, func() { loadedFromConfigWS = true })
		}
		zzIf(rerr == nil && len(raw) > 0, func() { _ = json.Unmarshal(raw, &doc) })
	}
	const relPlatInstr, legacyRelPlatInstr = "_shared/" + config.PlatformInstructionsFilename, "_shared/" + config.LegacyPlatformInstructionsFilename
	platPath, hasPlatFile := strings.TrimSpace(opts.PlatformInstructionsPath), false
	if platPath != "" {
		if info, serr := os.Stat(platPath); serr == nil && !info.IsDir() {
			hasPlatFile = true
		}
	}
	externalOrIsolated := shouldAvoidWorkspaceMutation(opts)
	if !textOnly && (sysAppend != "" || hasTaskID) {
		if sysAppend != "" {
			instrPath, wantContent := filepath.Join(tmpDir, "instructions.md"), []byte(sysAppend+"\n")
			existing, rerr := os.ReadFile(instrPath)
			if rerr != nil || string(existing) != string(wantContent) {
				if werr := os.WriteFile(instrPath, wantContent, 0o600); werr != nil {
					cleanupOnErr()
					return "", "", nil, fmt.Errorf("write isolated opencode instructions: %w", werr)
				}
			}
			doc["instructions"] = []string{instrPath}
		} else {
			doc["instructions"] = []string{}
		}
	} else if !opts.ProbeMode && !textOnly && !isComputerUse && (loadedFromConfigWS || (externalOrIsolated && hasPlatFile)) {
		var nextInstr []string
		seenInstr := map[string]bool{}
		addInstr := func(p string) {
			p = strings.TrimSpace(p)
			if p == "" || seenInstr[p] {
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
		zzIf(hasPlatFile && externalOrIsolated, func() { addInstr(platPath) })
		zzIf(len(nextInstr) > 0, func() { doc["instructions"] = nextInstr })
	}
	mcpMap, _ := doc["mcp"].(map[string]any)
	zzIf(mcpMap == nil, func() { mcpMap = map[string]any{} })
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
		srvCfg := map[string]any{"type": "local", "command": opts.MCPCommand}
		if len(opts.MCPEnv) > 0 {
			envCopy := make(map[string]string, len(opts.MCPEnv))
			for k, v := range opts.MCPEnv {
				envCopy[k] = v
			}
			srvCfg["environment"] = envCopy
		}
		servers[config.MCPServerName] = srvCfg
	}
	mcpMap["servers"] = servers
	doc["mcp"] = mcpMap
	if !textOnly {
		if roDirs := normalizedReadOnlyPaths(opts.ReadOnlyPaths); len(roDirs) > 0 {
			permMap, _ := doc["permission"].(map[string]any)
			zzIf(permMap == nil && doc["permission"] == nil, func() { permMap = map[string]any{} })
			if permMap != nil {
				extDir, _ := permMap["external_directory"].(map[string]any)
				zzIf(extDir == nil && permMap["external_directory"] == nil, func() { extDir = map[string]any{} })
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
	cfgJSON, err = json.Marshal(doc)
	if err != nil {
		cleanupOnErr()
		return "", "", nil, err
	}
	cfgPath = filepath.Join(tmpDir, "opencode.json")
	if err := os.WriteFile(cfgPath, append(append([]byte(nil), cfgJSON...), '\n'), 0o600); err != nil {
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
func (h *OpenCodeHarness) SupportsCompact() bool { return true }
func (h *OpenCodeHarness) SupportsSteer() bool   { return true }
func (h *OpenCodeHarness) lookupModelContextWindow(provider, model, fallback string) int {
	var cands []string
	p, m := strings.TrimSpace(provider), strings.TrimSpace(model)
	zzIf(p != "" && m != "", func() { cands = append(cands, p+"/"+m) })
	zzIf(m != "", func() { cands = append(cands, m) })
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
	zzIf(h.closeCh == nil, func() { h.closeCh = make(chan struct{}) })
	zzIf(h.reloadCh == nil, func() { h.reloadCh = make(chan struct{}) })
	return h.closeCh, h.reloadCh, h.reloadGen
}
func (h *OpenCodeHarness) ensure(ctx context.Context) (*ocServer, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("opencode harness closed")
	}
	if h.server != nil {
		srv := h.server
		h.mu.Unlock()
		return srv, nil
	}
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("opencode harness closed")
	}
	if h.server != nil {
		srv := h.server
		h.mu.Unlock()
		return srv, nil
	}
	closeCh, reloadCh, startGen := h.ensureChannelsLocked()
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	base, pw := h.external, os.Getenv("OPENCODE_SERVER_PASSWORD")
	var cmd *exec.Cmd
	var exited chan struct{}
	if base == "" {
		port, err := freePort()
		if err != nil {
			return nil, err
		}
		pw = randHex(16)
		base = fmt.Sprintf("http://127.0.0.1:%d", port)
		bin, ok := h.resolveBinary()
		zzIf(!ok, func() { bin = h.binary })
		cmd = exec.Command(bin, "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
		cmd.Env = h.opencodeEnv(map[string]string{"OPENCODE_SERVER_PASSWORD": pw})
		configureProcessGroup(cmd)
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start opencode serve: %w", err)
		}
		exited = make(chan struct{})
	}
	srv := &ocServer{baseURL: base, password: pw, cmd: cmd, exited: exited, down: make(chan struct{}), resyncCh: make(chan struct{}), subs: make(map[string]*ocSub)}
	if cmd != nil {
		go func() {
			err := cmd.Wait()
			close(exited)
			srv.markDown()
			h.mu.Lock()
			if h.server == srv {
				log.Printf("[opencode] server exited: %v", err)
				h.resetLocked()
			}
			h.mu.Unlock()
		}()
	}
	cleanupFailedStart := func() {
		zzIf(srv.stopEv != nil, func() { srv.stopEv() })
		srv.markDown()
		zzIf(cmd != nil, func() { terminateProcessGroup(cmd, exited, 0) })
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
			return nil, errors.New("opencode harness closed")
		case <-reloadCh:
			return nil, errors.New("opencode harness reloaded during startup")
		default:
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if cmd != nil && srv.isDown() {
			return nil, errors.New("opencode server exited before becoming healthy")
		}
		return nil, err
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
		return nil, ctx.Err()
	case <-closeCh:
		cleanupFailedStart()
		return nil, errors.New("opencode harness closed")
	case <-reloadCh:
		cleanupFailedStart()
		return nil, errors.New("opencode harness reloaded during startup")
	case <-srv.down:
		cleanupFailedStart()
		return nil, errors.New("opencode server exited before event stream connected")
	case <-sseTimer.C:
		cleanupFailedStart()
		return nil, errors.New("opencode event stream did not connect")
	}
	h.mu.Lock()
	if h.closed || h.reloadGen != startGen || srv.isDown() {
		wasClosed, wasReloaded := h.closed, h.reloadGen != startGen
		h.mu.Unlock()
		cleanupFailedStart()
		if wasClosed {
			return nil, errors.New("opencode harness closed")
		}
		if wasReloaded {
			return nil, errors.New("opencode harness reloaded during startup")
		}
		return nil, errors.New("opencode server exited during startup")
	}
	h.server = srv
	h.mu.Unlock()
	zzIf(cmd != nil, func() { log.Printf("[opencode] server ready at %s (pid %d)", base, cmd.Process.Pid) })
	return srv, nil
}
func opencodeIsolatedPoolKey(opts RunOptions) string {
	h := sha256.New()
	writePart := func(k, v string) { _, _ = fmt.Fprintf(h, "%s=%d:%s\n", k, len(v), v) }
	writePart("ws", opts.Bot.Workspace)
	writePart("cfgws", opts.ConfigWorkspace)
	writePart("sys", strings.TrimSpace(opts.SystemPromptAppend))
	writePart("plat", strings.TrimSpace(opts.PlatformInstructionsPath))
	writePart("skip", fmt.Sprint(opts.SkipWorkspaceWrites))
	writePart("role", opts.mcpRole())
	writePart("task", opencodeTaskIDFromOpts(opts))
	writePart("env", poolEnvDigest(opts))
	for _, arg := range opts.MCPCommand {
		writePart("mcp", arg)
	}
	for _, dir := range normalizedReadOnlyPaths(opts.ReadOnlyPaths) {
		writePart("ro", dir)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func (h *OpenCodeHarness) acquireIsolatedServer(ctx context.Context, opts RunOptions) (*ocServer, func(), error) {
	if opts.Ephemeral || opts.NoPool || opts.isTextOnly() || strings.TrimSpace(opts.Bot.ID) == "" {
		return h.startIsolatedServer(ctx, opts)
	}
	poolKey := strings.TrimSpace(opts.Bot.ID)
	if taskID := opencodeTaskIDFromOpts(opts); taskID != "" {
		poolKey = "task:" + taskID
	}
	isoKey := opencodeIsolatedPoolKey(opts)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, errors.New("opencode harness closed")
	}
	if existing := h.isoPool[poolKey]; existing != nil && !existing.isDown() && existing.isoKey == isoKey {
		h.mu.Unlock()
		return existing, func() {}, nil
	}
	h.mu.Unlock()
	srv, release, err := h.startIsolatedServer(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	var replaced *ocServer
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		release()
		return nil, nil, errors.New("opencode harness closed")
	}
	zzIf(h.isoPool == nil, func() { h.isoPool = make(map[string]*ocServer) })
	if existing := h.isoPool[poolKey]; existing != nil && existing != srv {
		if !existing.isDown() && existing.isoKey == isoKey {
			h.mu.Unlock()
			release()
			return existing, func() {}, nil
		}
		replaced = existing
		delete(h.isolated, existing)
	}
	srv.poolKey, srv.isoKey = poolKey, isoKey
	h.isoPool[poolKey] = srv
	h.mu.Unlock()
	if replaced != nil {
		zzIf(replaced.stopEv != nil, func() { replaced.stopEv() })
		replaced.markDown()
		zzIf(replaced.cmd != nil, func() { terminateProcessGroup(replaced.cmd, replaced.exited, h.effectiveKillGrace()) })
		zzIf(replaced.tempDir != "", func() { _ = os.RemoveAll(replaced.tempDir) })
	}
	return srv, func() {}, nil
}
func (h *OpenCodeHarness) startIsolatedServer(ctx context.Context, opts RunOptions) (*ocServer, func(), error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, nil, errors.New("opencode harness closed")
	}
	zzIf(h.closeCh == nil, func() { h.closeCh = make(chan struct{}) })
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
	removeTmpDir := !isPersistentOpenCodeTaskDir(opts)
	port, err := freePort()
	if err != nil {
		zzIf(removeTmpDir, func() { _ = os.RemoveAll(tmpDir) })
		return nil, nil, err
	}
	pw, base, extra := randHex(16), fmt.Sprintf("http://127.0.0.1:%d", port), make(map[string]string, len(opts.Bot.Env)+len(opts.MCPEnv)+len(opts.ExtraEnv)+4)
	for k, v := range opts.Bot.Env {
		extra[k] = v
	}
	for k, v := range opts.MCPEnv {
		extra[k] = v
	}
	for k, v := range opts.ExtraEnv {
		extra[k] = v
	}
	extra["OPENCODE_SERVER_PASSWORD"], extra["OPENCODE_CONFIG"], extra["OPENCODE_CONFIG_CONTENT"] = pw, cfgPath, string(cfgJSON)
	zzIf(opts.Ephemeral || opts.isTextOnly(), func() { extra["OPENCODE_DB"] = filepath.Join(tmpDir, "opencode.db") })
	cmd := exec.Command(bin, "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
	zzIf(opts.Bot.Workspace != "", func() { cmd.Dir = opts.Bot.Workspace })
	cmd.Env = h.opencodeEnv(extra)
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		zzIf(removeTmpDir, func() { _ = os.RemoveAll(tmpDir) })
		return nil, nil, fmt.Errorf("start isolated opencode serve: %w", err)
	}
	exited, srvTmpDir := make(chan struct{}), ""
	zzIf(removeTmpDir, func() { srvTmpDir = tmpDir })
	srv := &ocServer{baseURL: base, password: pw, cmd: cmd, exited: exited, down: make(chan struct{}), tempDir: srvTmpDir, resyncCh: make(chan struct{}), subs: make(map[string]*ocSub)}
	go func() {
		_ = cmd.Wait()
		close(exited)
		srv.markDown()
		h.mu.Lock()
		delete(h.isolated, srv)
		zzIf(srv.poolKey != "" && h.isoPool[srv.poolKey] == srv, func() { delete(h.isoPool, srv.poolKey) })
		h.mu.Unlock()
	}()
	cleanupServer := func(grace time.Duration) {
		h.mu.Lock()
		delete(h.isolated, srv)
		h.mu.Unlock()
		zzIf(srv.stopEv != nil, func() { srv.stopEv() })
		srv.markDown()
		terminateProcessGroup(cmd, exited, grace)
		zzIf(srv.tempDir != "", func() { _ = os.RemoveAll(srv.tempDir) })
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cleanupServer(0)
		return nil, nil, errors.New("opencode harness closed")
	}
	zzIf(h.isolated == nil, func() { h.isolated = make(map[*ocServer]struct{}) })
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
		zzIf(h.server.stopEv != nil, func() { h.server.stopEv() })
		h.server.markDown()
		h.server = nil
	}
}
func (h *OpenCodeHarness) Close() {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		zzIf(h.closeCh != nil, func() { close(h.closeCh) })
	}
	srv := h.server
	h.resetLocked()
	var iso []*ocServer
	for s := range h.isolated {
		zzIf(s.stopEv != nil, func() { s.stopEv() })
		s.markDown()
		iso = append(iso, s)
		delete(h.isolated, s)
	}
	h.isoPool = make(map[string]*ocServer)
	h.mu.Unlock()
	grace := h.effectiveKillGrace()
	zzIf(srv != nil && srv.cmd != nil, func() { terminateProcessGroup(srv.cmd, srv.exited, grace) })
	for _, s := range iso {
		zzIf(s.cmd != nil, func() { terminateProcessGroup(s.cmd, s.exited, grace) })
		zzIf(s.tempDir != "", func() { _ = os.RemoveAll(s.tempDir) })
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
		zzIf(s.stopEv != nil, func() { s.stopEv() })
		s.markDown()
		pooledIso = append(pooledIso, s)
		delete(h.isolated, s)
		delete(h.isoPool, k)
	}
	h.mu.Unlock()
	grace := h.effectiveKillGrace()
	zzIf(srv != nil && srv.cmd != nil, func() { terminateProcessGroup(srv.cmd, srv.exited, grace) })
	for _, s := range pooledIso {
		zzIf(s.cmd != nil, func() { terminateProcessGroup(s.cmd, s.exited, grace) })
		zzIf(s.tempDir != "", func() { _ = os.RemoveAll(s.tempDir) })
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
	var once sync.Once
	connectedOnce := false
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.baseURL+"/api/event?"+q.Encode(), nil)
		req.SetBasicAuth(serverUser(), srv.password)
		resp, err := http.DefaultClient.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
			for sc.Scan() {
				line := sc.Text()
				if !strings.HasPrefix(line, "data:") {
					continue
				}
				var evt ocEvent
				if json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &evt) != nil {
					continue
				}
				if evt.Type == "server.connected" {
					zzIf(connectedOnce, func() { srv.notifyResync() })
					connectedOnce = true
					once.Do(func() { close(ready) })
					continue
				}
				srv.dispatch(evt)
			}
		}
		zzIf(resp != nil, func() { resp.Body.Close() })
		if ctx.Err() != nil {
			return
		}
		zzIf(connectedOnce, func() { srv.notifyResync() })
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
	zzIf(sid == "" && d.Form != nil, func() { sid = d.Form.SessionID })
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
	zzIf(s.subs == nil, func() { s.subs = make(map[string]*ocSub) })
	s.subs[sid] = sub
	s.subsMu.Unlock()
	return sub
}
func (s *ocServer) unsubscribe(sid string, sub *ocSub) {
	s.subsMu.Lock()
	zzIf(s.subs[sid] == sub, func() { delete(s.subs, sid) })
	s.subsMu.Unlock()
}
func (h *OpenCodeHarness) markPendingInterrupt(sid string) {
	h.subsMu.Lock()
	zzIf(h.pendingInterrupt == nil, func() { h.pendingInterrupt = make(map[string]time.Time) })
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
