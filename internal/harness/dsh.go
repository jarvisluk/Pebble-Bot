package harness

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type DshHarness struct {
	binary     string
	cancelWait time.Duration
	startMu,
	mu sync.Mutex
	closed bool
	closeCh,
	reloadCh chan struct{}
	reloadGen    uint64
	conn         *dshConn
	conns        map[string]*dshConn
	models            []string
	optionDescriptors []ModelOptionDescriptor
	thoughtConfigID   string
	sessionToBot      map[string]string
	commands          acpCommandCache
}
type dshConn struct {
	proc        *lineProc
	mux         *rpcMux
	envKey      string
	agentCaps   acpAgentCapabilities
	mu          sync.Mutex
	subs        map[string]*rpcMuxEventQueue
	open        map[string]*dshSession
	pendingCmds map[string][]SlashCommand
}

func (h *DshHarness) newConn(p *lineProc) *dshConn {
	c := &dshConn{
		proc:        p,
		subs:        make(map[string]*rpcMuxEventQueue),
		open:        make(map[string]*dshSession),
		pendingCmds: make(map[string][]SlashCommand),
	}
	c.mux = newRPCMux(
		p,
		"dsh",
		func(msg rpcMessage) {
			dispatchACPServerRequest(c.proc, msg, func(sessID string) (acpServerReqTarget, bool) {
				c.mu.Lock()
				s := c.open[sessID]
				q := c.subs[sessID]
				c.mu.Unlock()
				if s == nil {
					return acpServerReqTarget{}, false
				}
				return acpServerReqTarget{
					State:      &s.acpTurnState,
					Workspace:  s.workspace,
					ActiveReqs: &s.activeReqs,
					OnReqChange: func() {
						q.signal()
					},
				}, true
			})
		},
		func(msg rpcMessage) {
			if msg.Method != "session/update" {
				return
			}
			params, ok := parseACPSessionUpdate(msg)
			if !ok {
				return
			}
			h.mu.Lock()
			botID := h.sessionToBot[params.SessionID]
			h.mu.Unlock()
			c.mu.Lock()
			q := c.subs[params.SessionID]
			if params.Update.SessionUpdate == "available_commands_update" && botID == "" && params.SessionID != "" {
				if c.pendingCmds == nil {
					c.pendingCmds = make(map[string][]SlashCommand)
				}
				if len(c.pendingCmds) < 64 {
					c.pendingCmds[params.SessionID] = parseACPCommands(params.Update.AvailableCommands)
				}
			}
			c.mu.Unlock()
			if params.Update.SessionUpdate == "available_commands_update" && botID != "" {
				h.commands.set(botID, parseACPCommands(params.Update.AvailableCommands))
			}
			if q != nil {
				u := params.Update
				q.push(rpcMuxEvent{Update: &u})
			}
		},
		func(error) {
			c.mu.Lock()
			var closedSIDs []string
			for sid, s := range c.open {
				s.cancelAllPerms()
				closedSIDs = append(closedSIDs, sid)
			}
			c.pendingCmds = nil
			c.mu.Unlock()
			h.mu.Lock()
			if h.detachConnLocked(c) {
				for _, sid := range closedSIDs {
					delete(h.sessionToBot, sid)
				}
			}
			h.mu.Unlock()
		},
	)
	return c
}

func (c *dshConn) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.mux.Call(ctx, method, params)
}

type dshSession struct {
	acpTurnState
	mu sync.Mutex
	workspace,
	model string
	availableModes    map[string]bool
	appliedMode       string
	appliedOptions    map[string]string
	mcpDigest         string
	bypassSession     bool
	needsInstructions bool
	turnLock          chan struct{}
	activeReqs        atomic.Int32
}

func newDshSession(workspace string) *dshSession {
	return &dshSession{workspace: workspace, availableModes: make(map[string]bool), appliedOptions: make(map[string]string), turnLock: make(chan struct{}, 1)}
}
func (s *dshSession) acquireTurn(ctx context.Context) error {
	if s.turnLock == nil {
		return nil
	}
	select {
	case s.turnLock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *dshSession) releaseTurn() {
	if s.turnLock == nil {
		return
	}
	select {
	case <-s.turnLock:
	default:
	}
}

func NewDshHarness() *DshHarness {
	return &DshHarness{binary: envOr("DSH_BIN", "dsh")}
}
func (h *DshHarness) resolveBinary() (string, bool) {
	return resolveBinaryFor("DSH_BIN", "dsh", h.binary)
}
func (h *DshHarness) effectiveBinary() string {
	if bin, ok := h.resolveBinary(); ok {
		return bin
	}
	if strings.TrimSpace(h.binary) != "" {
		return h.binary
	}
	return envOr("DSH_BIN", "dsh")
}
func (h *DshHarness) Kind() string        { return "dsh" }
func (h *DshHarness) Label() string       { return "DeepSeek Harness" }
func (h *DshHarness) SupportsSteer() bool { return true }
func (h *DshHarness) PermissionCapabilities() PermissionCapabilities {
	return PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk}, InteractiveApproval: true, SupportsAllowAlways: true}
}
func (h *DshHarness) ModelOptionDescriptors() []ModelOptionDescriptor {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.optionDescriptors) == 0 {
		return nil
	}
	return append([]ModelOptionDescriptor(nil), h.optionDescriptors...)
}
func (h *DshHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: 4 << 20, MaxImageDimension: 2048, MaxImagesPerTurn: 20}
}
func (h *DshHarness) ListCommands(_ context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "clear", Description: "Clear session history", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}}
	cached := h.commands.get(bot.ID)
	return mergeSlashCommands(cached, builtins, scanSharedSkills(bot.Workspace)), nil
}
func (h *DshHarness) LiveModels(context.Context) ([]string, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.models) > 0 {
		return append([]string(nil), h.models...), true, nil
	}
	return nil, false, nil
}
func (h *DshHarness) Models(context.Context) ([]string, error) {
	if live, ok, _ := h.LiveModels(context.Background()); ok {
		return live, nil
	}
	return []string{"deepseek-account/deepseek-flash", "deepseek-account/deepseek-v4-pro", "deepseek-official/deepseek-flash", "deepseek-official/deepseek-v4-flash"}, nil
}
func (h *DshHarness) ModelDisplayNames(context.Context) map[string]string {
	return map[string]string{"deepseek-account/deepseek-flash": "DeepSeek Flash", "deepseek-account/deepseek-v4-pro": "DeepSeek V4 Pro", "deepseek-official/deepseek-flash": "DeepSeek Flash", "deepseek-official/deepseek-v4-flash": "DeepSeek V4 Flash"}
}
func (h *DshHarness) effectiveCancelWait() time.Duration {
	if h.cancelWait > 0 {
		return h.cancelWait
	}
	return 15 * time.Second
}
func (h *DshHarness) ensureChannelsLocked() (closeCh, reloadCh <-chan struct{}, gen uint64) {
	if h.closeCh == nil {
		h.closeCh = make(chan struct{})
	}
	if h.reloadCh == nil {
		h.reloadCh = make(chan struct{})
	}
	return h.closeCh, h.reloadCh, h.reloadGen
}
func (h *DshHarness) collectAllConnsLocked() []*dshConn {
	seen := make(map[*dshConn]struct{})
	var out []*dshConn
	if h.conn != nil {
		seen[h.conn] = struct{}{}
		out = append(out, h.conn)
	}
	for _, c := range h.conns {
		if c != nil {
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				out = append(out, c)
			}
		}
	}
	return out
}
func (h *DshHarness) detachConnLocked(c *dshConn) bool {
	removed := false
	if h.conn == c {
		h.conn = nil
		removed = true
	}
	if h.conns != nil && h.conns[c.envKey] == c {
		delete(h.conns, c.envKey)
		removed = true
	}
	return removed
}
func (h *DshHarness) Close() {
	h.mu.Lock()
	if !h.closed {
		if h.closed = true; h.closeCh != nil {
			close(h.closeCh)
		}
	}
	conns := h.collectAllConnsLocked()
	h.conn = nil
	h.conns = nil
	h.sessionToBot = nil
	h.mu.Unlock()
	for _, c := range conns {
		c.proc.kill()
		c.proc.waitDone(lineProcKillWait)
	}
}
func (h *DshHarness) Reload() {
	h.mu.Lock()
	h.reloadGen++
	if h.reloadCh != nil {
		close(h.reloadCh)
		h.reloadCh = make(chan struct{})
	}
	conns := h.collectAllConnsLocked()
	h.conn = nil
	h.conns = nil
	h.models = nil
	h.sessionToBot = nil
	h.mu.Unlock()
	for _, c := range conns {
		c.proc.kill()
	}
}
func (h *DshHarness) hasOpenSession(sid string) bool {
	h.mu.Lock()
	conns := h.collectAllConnsLocked()
	h.mu.Unlock()
	for _, c := range conns {
		c.mu.Lock()
		_, ok := c.open[sid]
		c.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}
func (h *DshHarness) ensure(ctx context.Context) (*dshConn, error) {
	c, _, _, err := h.ensureObserved(ctx, RunOptions{})
	return c, err
}
func (h *DshHarness) ensureObserved(ctx context.Context, opts RunOptions) (*dshConn, poolAcquireInfo, int64, error) {
	envKey := computePoolEnvFingerprint(opts, poolDigestBase).Digest
	lookupConnLocked := func() *dshConn {
		if h.conns != nil {
			if c := h.conns[envKey]; c != nil && c.proc.alive() {
				return c
			}
		}
		if h.conn != nil && h.conn.envKey == envKey && h.conn.proc.alive() {
			return h.conn
		}
		return nil
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness closed")
	}
	if c := lookupConnLocked(); c != nil {
		h.mu.Unlock()
		return c, poolAcquireInfo{Reused: true}, 0, nil
	}
	h.mu.Unlock()
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness closed")
	}
	if c := lookupConnLocked(); c != nil {
		h.mu.Unlock()
		return c, poolAcquireInfo{Reused: true}, 0, nil
	}
	closeCh, reloadCh, startGen := h.ensureChannelsLocked()
	h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, poolAcquireInfo{}, 0, err
	}
	spawnStart := time.Now()
	cmd := exec.Command(h.effectiveBinary(), "--profile", "acp")
	cmd.Env = procEnv(cmd, opts)
	p, err := startLineProc(cmd)
	if err != nil {
		return nil, poolAcquireInfo{}, 0, err
	}
	c := h.newConn(p)
	c.envKey = envKey
	c.mux.Start()
	initCtx, cancelInit := context.WithCancel(ctx)
	go func() {
		select {
		case <-closeCh:
			cancelInit()
		case <-reloadCh:
			cancelInit()
		case <-initCtx.Done():
		}
	}()
	initStart := time.Now()
	initRaw, err := c.request(initCtx, "initialize", acpInitializeParams())
	if err != nil && isACPProtocolVersionMismatchError(err) && initCtx.Err() == nil {
		initRaw, err = c.request(initCtx, "initialize", acpInitializeParamsV1())
	}
	handshakeMs := time.Since(initStart).Milliseconds()
	cancelInit()
	if err != nil {
		p.kill()
		select {
		case <-closeCh:
			return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness closed")
		case <-reloadCh:
			return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness reloaded during initialize")
		default:
		}
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh acp initialize: %w", err)
	}
	c.agentCaps = parseACPInitializeResult(initRaw)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		p.kill()
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness closed")
	}
	if h.reloadGen != startGen {
		h.mu.Unlock()
		p.kill()
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh harness reloaded during initialize")
	}
	if !p.alive() {
		h.mu.Unlock()
		p.kill()
		return nil, poolAcquireInfo{}, 0, fmt.Errorf("dsh acp exited during initialize: %s", p.exitDetail())
	}
	if h.conns == nil {
		h.conns = make(map[string]*dshConn)
	}
	h.conns[envKey] = c
	if h.conn == nil || h.conn.envKey == envKey {
		h.conn = c
	}
	h.mu.Unlock()
	return c, poolAcquireInfo{Reused: false, AcquireSpawnMs: time.Since(spawnStart).Milliseconds()}, handshakeMs, nil
}
func (h *DshHarness) openSession(ctx context.Context, c *dshConn, opts RunOptions) (string, *dshSession, error) {
	sid := opts.SessionID
	if opts.Ephemeral {
		sid = ""
	}
	mcpDigest := computePoolEnvFingerprint(opts, poolDigestIncludeMCP).Digest
	c.mu.Lock()
	s := c.open[sid]
	if sid != "" && s != nil && s.mcpDigest != mcpDigest {
		delete(c.open, sid)
		s = nil
	}
	c.mu.Unlock()
	if sid != "" && s != nil {
		return sid, s, nil
	}
	params := map[string]any{"cwd": opts.Bot.Workspace, "mcpServers": acpMCPServers(opts)}
	var raw json.RawMessage
	var err error
	resumed := false
	if sid != "" {
		params["sessionId"] = sid
		skipResume := c.agentCaps.SessionResume != nil && !*c.agentCaps.SessionResume
		if skipResume && !c.agentCaps.LoadSession {
			return "", nil, WrapSessionResumeUnavailable("dsh", sid, "method_unsupported", nil)
		}
		loaded := false
		if !skipResume {
			if raw, err = c.request(ctx, "session/resume", params); err == nil {
				loaded = true
			} else if !(isACPMethodUnsupported(err) && c.agentCaps.LoadSession) {
				if fallback, retErr := classifyACPResumeErrorFor("dsh", sid, err); !fallback {
					return "", nil, retErr
				}
			}
		}
		if !loaded && c.agentCaps.LoadSession {
			if raw, err = c.request(ctx, "session/load", params); err == nil {
				loaded = true
			} else {
				if fallback, retErr := classifyACPResumeErrorFor("dsh", sid, err); !fallback {
					return "", nil, retErr
				}
			}
		} else if !loaded {
			return "", nil, WrapSessionResumeUnavailable("dsh", sid, "method_unsupported", err)
		}
		if !loaded {
			return "", nil, WrapSessionResumeUnavailable("dsh", sid, "method_unsupported", err)
		}
		resumed = true
	}
	if sid == "" {
		if raw, err = c.request(ctx, "session/new", params); err != nil {
			return "", nil, fmt.Errorf("dsh session/new: %w", err)
		}
	}
	var res struct {
		SessionID string `json:"sessionId"`
		Modes     *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID string `json:"id"`
			} `json:"availableModes"`
		} `json:"modes"`
		ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
	}
	if _ = json.Unmarshal(raw, &res); res.SessionID != "" {
		sid = res.SessionID
	}
	s = newDshSession(opts.Bot.Workspace)
	s.mcpDigest = mcpDigest
	s.needsInstructions = !resumed
	if res.Modes != nil {
		s.appliedMode = strings.TrimSpace(res.Modes.CurrentModeID)
		s.bypassSession = isACPBypassMode(s.appliedMode)
		for _, m := range res.Modes.AvailableModes {
			if m.ID != "" {
				s.availableModes[m.ID] = true
			}
		}
	}
	for _, opt := range res.ConfigOptions {
		id := strings.TrimSpace(opt.ID)
		val := strings.TrimSpace(opt.CurrentValue)
		if (id == "mode" || strings.EqualFold(strings.TrimSpace(opt.Category), "mode")) && s.appliedMode == "" && val != "" {
			s.appliedMode = val
			s.bypassSession = isACPBypassMode(val)
		}
		if (id == "model" || strings.EqualFold(strings.TrimSpace(opt.Category), "model")) && s.model == "" && val != "" {
			s.model = decodeDshModelValue(val)
		}
		if id != "" && val != "" {
			s.appliedOptions[id] = val
		}
	}
	descs, thoughtID := extractACPOptionDescriptors(res.ConfigOptions)
	c.mu.Lock()
	if existing := c.open[sid]; existing != nil {
		s = existing
	} else {
		c.open[sid] = s
	}
	earlyCmds := c.pendingCmds[sid]
	delete(c.pendingCmds, sid)
	c.mu.Unlock()
	h.mu.Lock()
	if h.sessionToBot == nil {
		h.sessionToBot = make(map[string]string)
	}
	h.sessionToBot[sid] = opts.Bot.ID
	if m := acpModels(res.ConfigOptions); len(m) > 0 {
		h.models = m
	}
	if len(descs) > 0 {
		h.optionDescriptors = descs
		if thoughtID != "" {
			h.thoughtConfigID = thoughtID
		}
	}
	h.mu.Unlock()
	if len(earlyCmds) > 0 {
		h.commands.set(opts.Bot.ID, earlyCmds)
	}
	return sid, s, nil
}
func (h *DshHarness) applyConfigOptionEntries(s *dshSession, entries []acpConfigOptionEntry, replaceDescriptors bool) {
	if len(entries) == 0 {
		return
	}
	s.mu.Lock()
	if replaceDescriptors || s.appliedOptions == nil {
		s.appliedOptions = make(map[string]string, len(entries))
	}
	for _, opt := range entries {
		id := strings.TrimSpace(opt.ID)
		cat := strings.ToLower(strings.TrimSpace(opt.Category))
		val := strings.TrimSpace(opt.CurrentValue)
		if (id == "mode" || cat == "mode") && val != "" {
			s.appliedMode = val
			s.bypassSession = isACPBypassMode(val)
		}
		if (id == "model" || cat == "model") && val != "" {
			s.model = decodeDshModelValue(val)
		}
		if id != "" && val != "" {
			s.appliedOptions[id] = val
		}
	}
	s.mu.Unlock()
	descs, thoughtID := extractACPOptionDescriptors(entries)
	models := acpModels(entries)
	h.mu.Lock()
	if len(models) > 0 {
		h.models = models
	}
	if len(descs) > 0 {
		h.optionDescriptors = descs
		if thoughtID != "" || replaceDescriptors {
			h.thoughtConfigID = thoughtID
		}
	} else if thoughtID != "" {
		h.thoughtConfigID = thoughtID
	} else if replaceDescriptors {
		h.optionDescriptors = nil
		h.thoughtConfigID = ""
	}
	h.mu.Unlock()
}
func decodeDshModelValue(val string) string {
	if val = strings.TrimSpace(val); val == "" {
		return ""
	}
	var pm []string
	if json.Unmarshal([]byte(val), &pm) == nil && len(pm) == 2 {
		return pm[0] + "/" + pm[1]
	}
	return val
}
func sameDshModelID(applied, requested string) bool {
	applied = strings.TrimSpace(applied)
	if requested = strings.TrimSpace(requested); applied == "" || requested == "" {
		return false
	}
	if strings.EqualFold(applied, requested) {
		return true
	}
	if reqProv, _ := splitProviderModel(requested); reqProv != "" {
		return false
	}
	return sameACPModelID(applied, requested)
}
func acpModels(opts []acpConfigOptionEntry) []string {
	var out []string
	for _, o := range opts {
		if o.ID != "model" && !strings.EqualFold(strings.TrimSpace(o.Category), "model") {
			continue
		}
		for _, g := range o.Options {
			if v := decodeDshModelValue(g.Value); v != "" {
				out = append(out, v)
			}
			for _, v := range g.Options {
				if decoded := decodeDshModelValue(v.Value); decoded != "" {
					out = append(out, decoded)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}
func (h *DshHarness) RunTurn(ctx context.Context, opts RunOptions) (*TurnResult, error) {
	started := time.Now()
	opts = prependFirstTurnSystemPrompt(opts)
	ctx, opts, cancel := prepareTurnTimeout(ctx, opts)
	defer cancel()
	bot := opts.Bot
	c, acqInfo, handshakeMs, err := h.ensureObserved(ctx, opts)
	if err != nil {
		return nil, err
	}
	sessionOpenStart := time.Now()
	sid, s, err := h.openSession(ctx, c, opts)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("dsh session %q unavailable", sid)
	}
	if opts.Ephemeral && sid != "" {
		defer func(ephemeralSID string) {
			c.mu.Lock()
			delete(c.open, ephemeralSID)
			c.mu.Unlock()
			h.mu.Lock()
			delete(h.sessionToBot, ephemeralSID)
			h.mu.Unlock()
		}(sid)
	}
	initProv, initModel := splitProviderModel(bot.Model)
	if initProv == "" {
		initProv = "deepseek"
	}
	partial := &TurnResult{BotID: bot.ID, SessionID: sid, Provider: initProv, Model: initModel}
	applyPoolAcquireInfo(partial, opts.SessionID, acqInfo)
	if handshakeMs > 0 {
		ensureTurnTiming(partial).HandshakeMs = handshakeMs
	}
	if err := s.acquireTurn(ctx); err != nil {
		return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	defer s.releaseTurn()
	mode := EffectivePermissionMode(opts)
	s.mu.Lock()
	availModes := s.availableModes
	curAppliedMode := s.appliedMode
	s.mu.Unlock()
	if targetMode := pickACPMode(availModes, mode); mode != config.PermissionModeAuto {
		if targetMode == "" {
			if mode == config.PermissionModePlan || isACPBypassMode(curAppliedMode) {
				return partial, fmt.Errorf("dsh does not support permission mode %q", mode)
			}
		} else if targetMode != curAppliedMode {
			if _, err := c.request(ctx, "session/set_mode", map[string]any{"sessionId": sid, "modeId": targetMode}); err != nil {
				return partial, fmt.Errorf("dsh set mode %q: %w", targetMode, err)
			}
			s.mu.Lock()
			s.appliedMode = targetMode
			s.bypassSession = isACPBypassMode(targetMode)
			s.mu.Unlock()
		}
	} else if targetMode != "" && targetMode != curAppliedMode {
		if _, err := c.request(ctx, "session/set_mode", map[string]any{"sessionId": sid, "modeId": targetMode}); err != nil {
			return partial, fmt.Errorf("dsh set mode %q: %w", targetMode, err)
		}
		s.mu.Lock()
		s.appliedMode = targetMode
		s.bypassSession = isACPBypassMode(targetMode)
		s.mu.Unlock()
	}
	s.mu.Lock()
	curModel := s.model
	s.mu.Unlock()
	if reqModel := strings.TrimSpace(bot.Model); reqModel != "" && !strings.EqualFold(reqModel, "default") {
		h.mu.Lock()
		availModels := append([]string(nil), h.models...)
		h.mu.Unlock()
		resolved := ResolveModel(reqModel, ResolveModelOptions{
			Available:    availModels,
			CurrentModel: curModel,
			Fallback:     ModelFallbackKeepCurrent,
			SameID:       sameDshModelID,
			LogPrefix:    "dsh",
		})
		if !resolved.KeepSessionDefault && !sameDshModelID(curModel, resolved.ModelID) {
			reqModel = resolved.ModelID
			provider, id := splitModel(reqModel)
			value, _ := json.Marshal([]string{provider, id})
			rawCfg, err := c.request(ctx, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "model", "value": string(value)})
			if err != nil {
				var stderr string
				if c.proc != nil && c.proc.stderr != nil {
					stderr = strings.TrimSpace(c.proc.stderr.String())
				}
				enriched := enrichACPSetModelError("dsh", bot.ID, reqModel, err, len(availModels) == 0, false, stderr, "", opts.RedactSecrets)
				var catErr *acpTransientCatalogError
				if errors.As(enriched, &catErr) {
					return partial, enriched
				}
				return partial, fmt.Errorf("dsh model %q: %w", reqModel, enriched)
			}
			var cfgRes struct {
				ConfigOptions []acpConfigOptionEntry `json:"configOptions"`
			}
			if err := json.Unmarshal(rawCfg, &cfgRes); err == nil && len(cfgRes.ConfigOptions) > 0 {
				h.applyConfigOptionEntries(s, cfgRes.ConfigOptions, true)
			}
			s.mu.Lock()
			s.model = reqModel
			s.mu.Unlock()
		}
	}
	if len(bot.ModelOptions) > 0 {
		h.mu.Lock()
		descs := append([]ModelOptionDescriptor(nil), h.optionDescriptors...)
		thoughtID := h.thoughtConfigID
		h.mu.Unlock()
		advertised := make(map[string]bool, len(descs))
		for _, d := range descs {
			advertised[d.ID] = true
		}
		optKeys := make([]string, 0, len(bot.ModelOptions))
		for k := range bot.ModelOptions {
			optKeys = append(optKeys, k)
		}
		sort.Strings(optKeys)
		for _, k := range optKeys {
			v := bot.ModelOptions[k]
			key, val := strings.TrimSpace(k), strings.TrimSpace(v)
			if key == "" || val == "" {
				continue
			}
			targetID := ""
			if advertised[key] {
				targetID = key
			} else if IsThinkingOptionID(key) && thoughtID != "" {
				targetID = thoughtID
			}
			if targetID == "" {
				continue
			}
			s.mu.Lock()
			already := strings.EqualFold(s.appliedOptions[targetID], val)
			s.mu.Unlock()
			if already {
				continue
			}
			if _, err := c.request(ctx, "session/set_config_option", map[string]any{"sessionId": sid, "configId": targetID, "value": val}); err != nil {
				if !isACPMethodUnsupported(err) {
					return partial, fmt.Errorf("dsh set option %s=%q: %w", targetID, val, err)
				}
				continue
			}
			s.mu.Lock()
			s.appliedOptions[targetID] = val
			s.mu.Unlock()
		}
	}
	if sessionOpenMs := time.Since(sessionOpenStart).Milliseconds(); sessionOpenMs > 0 {
		ensureTurnTiming(partial).SessionOpenMs = sessionOpenMs
	}
	s.setTurn(ctx, opts)
	defer s.clearTurn()
	updates := newRPCMuxEventQueue()
	c.mu.Lock()
	c.subs[sid] = updates
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.subs[sid] == updates {
			delete(c.subs, sid)
		}
		c.mu.Unlock()
	}()
	promptOpts := opts
	s.mu.Lock()
	needsInst := s.needsInstructions
	s.needsInstructions = false
	s.mu.Unlock()
	if needsInst && !strings.Contains(promptOpts.Prompt, "[Pebble Platform Instructions]\n") {
		if inst := resolveACPInstructions(opts); inst != "" {
			promptOpts.Prompt = prependPlatformInstructions(promptOpts.Prompt, inst)
		}
	}
	caps := h.MediaCapabilities()
	steerCh := opts.SteerCh
	if opts.isTextOnly() || IsCompactCommand(opts.Prompt) {
		steerCh = nil
	}
	acc := &acpTurnAccumulator{
		opts:   opts,
		timing: newTurnTimingTracker(started),
		onModeChange: func(modeID string) {
			s.mu.Lock()
			s.appliedMode = modeID
			s.bypassSession = isACPBypassMode(modeID)
			s.mu.Unlock()
		},
		onConfigOptions: func(cfgOpts []acpConfigOptionEntry) {
			h.applyConfigOptionEntries(s, cfgOpts, false)
		},
	}
	combined, err := runACPPromptLoop(ctx, acpPromptLoopConfig{
		Mux:          c.mux,
		SessionID:    sid,
		LogPrefix:    "dsh",
		IsV2:         c.agentCaps.ProtocolVersion >= 2,
		AgentCaps:    c.agentCaps,
		Caps:         caps,
		PromptBlocks: acpPromptBlocksWithAgentCaps(promptOpts, caps, c.agentCaps),
		Acc:          acc,
		TurnState:    &s.acpTurnState,
		ActiveReqs:   &s.activeReqs,
		SteerCh:      steerCh,
		Updates:      updates,
		CancelWait:   h.effectiveCancelWait(),
		AsyncSend:    true,
		OnCancel: func() {
			logACPPromptDiagnostic("dsh", "cancelled", bot.ID, sid, started, acc, c.proc.stderr.String(), "")
		},
		OnSilentSettle: func() {
			logACPPromptDiagnostic("dsh", "silent_settle", bot.ID, sid, started, acc, c.proc.stderr.String(), "")
		},
		OnCancelExpiry: func(_ []int64) {
			c.mu.Lock()
			delete(c.open, sid)
			if c.subs[sid] == updates {
				delete(c.subs, sid)
			}
			otherActive := c.mux.HasPending() || len(c.subs) > 0
			connClosed := c.mux.Closed()
			c.mu.Unlock()
			h.mu.Lock()
			delete(h.sessionToBot, sid)
			killProc := !otherActive || connClosed || !c.proc.alive()
			if killProc {
				h.detachConnLocked(c)
			}
			h.mu.Unlock()
			if killProc {
				c.proc.kill()
			}
		},
	})
	acc.timing.applyTo(ctx, partial)
	partial.Tools = acc.tools
	if err != nil {
		partial.Text = acc.text()
		if ctx.Err() != nil {
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		}
		return partial, fmt.Errorf("dsh failed for bot %q: %w", bot.ID, err)
	}
	if combined.StopReason == "cancelled" {
		partial.Text = acc.text()
		return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	text := acc.text()
	if combined.StopReason == "refusal" && text == "" {
		return partial, fmt.Errorf("dsh refused the prompt for bot %q", bot.ID)
	}
	s.mu.Lock()
	resolvedModel := strings.TrimSpace(s.model)
	s.mu.Unlock()
	if resolvedModel != "" {
		prov, mod := splitProviderModel(resolvedModel)
		if prov != "" {
			partial.Provider = prov
		}
		if mod != "" {
			partial.Model = mod
		}
	}
	usage := acc.usage.toUsageForModel(combined, len(acc.tools) > 0, partial.Provider, partial.Model)
	return finish(partial, text, usage, started), nil
}
func (h *DshHarness) CleanupSession(ctx context.Context, sessionID string) error {
	if sessionID = strings.TrimSpace(sessionID); sessionID == "" {
		return nil
	}
	h.mu.Lock()
	conns := h.collectAllConnsLocked()
	delete(h.sessionToBot, sessionID)
	h.mu.Unlock()
	for _, c := range conns {
		c.mu.Lock()
		_, hasOpen := c.open[sessionID]
		c.mu.Unlock()
		if !hasOpen {
			continue
		}
		if c.agentCaps.SessionClose && c.proc.alive() {
			if ctx == nil {
				ctx = context.Background()
			}
			closeCtx, cancel := context.WithTimeout(ctx, acpCloseRPCTimeout)
			_, _ = c.request(closeCtx, "session/close", map[string]any{"sessionId": sessionID})
			cancel()
		}
		c.mu.Lock()
		delete(c.open, sessionID)
		c.mu.Unlock()
	}
	return nil
}

var (
	_ Harness        = (*DshHarness)(nil)
	_ SteerCapable   = (*DshHarness)(nil)
	_ SessionCleaner = (*DshHarness)(nil)
)
