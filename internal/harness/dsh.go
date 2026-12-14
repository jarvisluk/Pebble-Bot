package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
)

type DshHarness struct {
	binary     string
	cancelWait time.Duration
	startMu    sync.Mutex

	mu           sync.Mutex
	closed       bool
	closeCh      chan struct{}
	reloadCh     chan struct{}
	reloadGen    uint64
	conn         *dshConn
	models       []string
	sessionToBot map[string]string
	commands     acpCommandCache
}

type dshUpdateQueue struct {
	mu     sync.Mutex
	items  []acpSessionUpdate
	notify chan struct{}
}

func newDshUpdateQueue() *dshUpdateQueue {
	return &dshUpdateQueue{notify: make(chan struct{}, 1)}
}

func (q *dshUpdateQueue) push(u acpSessionUpdate) {
	q.mu.Lock()
	q.items = append(q.items, u)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *dshUpdateQueue) drain() []acpSessionUpdate {
	q.mu.Lock()
	items := q.items
	q.items = nil
	q.mu.Unlock()
	return items
}

type dshConn struct {
	proc *lineProc

	mu          sync.Mutex
	seq         int
	pending     map[int]chan acpResponse
	subs        map[string]*dshUpdateQueue
	open        map[string]*dshSession
	pendingCmds map[string][]SlashCommand
	closed      bool
	exitErr     error
}

func newDshConn(p *lineProc) *dshConn {
	return &dshConn{
		proc:        p,
		pending:     make(map[int]chan acpResponse),
		subs:        make(map[string]*dshUpdateQueue),
		open:        make(map[string]*dshSession),
		pendingCmds: make(map[string][]SlashCommand),
	}
}

type dshSession struct {
	acpTurnState
	mu       sync.Mutex
	model    string
	turnLock chan struct{}
}

func newDshSession() *dshSession {
	return &dshSession{
		turnLock: make(chan struct{}, 1),
	}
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

type acpResponse struct {
	Result json.RawMessage
	Err    error
}

type acpConfigOption struct {
	ID      string `json:"id"`
	Options []struct {
		Options []struct {
			Value string `json:"value"`
		} `json:"options"`
	} `json:"options"`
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

func (h *DshHarness) Kind() string  { return "dsh" }
func (h *DshHarness) Label() string { return "DeepSeek Harness" }

func (h *DshHarness) PermissionCapabilities() PermissionCapabilities {
	return acpPermissionCapabilities()
}

func (h *DshHarness) MediaCapabilities() MediaCapabilities {
	return MediaCapabilities{
		ImageDelivery:       ImageDeliveryInlineBase64,
		MaxInlineImageBytes: 4 << 20,
		MaxImageDimension:   2048,
		MaxImagesPerTurn:    20,
	}
}

func (h *DshHarness) ListCommands(_ context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{
		{Name: "clear", Description: "Clear session history", Source: "harness"},
		{Name: "help", Description: "Show available commands", Source: "harness"},
	}
	cached := h.commands.get(bot.ID)
	return mergeSlashCommands(cached, builtins, scanSharedSkills(bot.Workspace)), nil
}

func (h *DshHarness) Models(context.Context) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.models) > 0 {
		return append([]string(nil), h.models...), nil
	}
	return []string{"deepseek-account/deepseek-flash", "deepseek-account/deepseek-v4-pro", "deepseek-official/deepseek-v4-flash"}, nil
}

func (h *DshHarness) ModelDisplayNames(context.Context) map[string]string {
	return map[string]string{
		"deepseek-account/deepseek-flash":     "DeepSeek Flash",
		"deepseek-account/deepseek-v4-pro":    "DeepSeek V4 Pro",
		"deepseek-official/deepseek-v4-flash": "DeepSeek V4 Flash",
	}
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

func (h *DshHarness) Close() {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		if h.closeCh != nil {
			close(h.closeCh)
		}
	}
	c := h.conn
	h.conn = nil
	h.sessionToBot = nil
	h.mu.Unlock()
	if c != nil {
		c.proc.kill()
	}
}

func (h *DshHarness) Reload() {
	h.mu.Lock()
	h.reloadGen++
	if h.reloadCh != nil {
		close(h.reloadCh)
		h.reloadCh = make(chan struct{})
	}
	c := h.conn
	h.conn = nil
	h.models = nil
	h.sessionToBot = nil
	h.mu.Unlock()
	if c != nil {
		c.proc.kill()
	}
}

func (h *DshHarness) hasOpenSession(sid string) bool {
	h.mu.Lock()
	c := h.conn
	h.mu.Unlock()
	if c == nil {
		return false
	}
	c.mu.Lock()
	_, ok := c.open[sid]
	c.mu.Unlock()
	return ok
}

func (h *DshHarness) ensure(ctx context.Context) (*dshConn, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, fmt.Errorf("dsh harness closed")
	}
	if c := h.conn; c != nil && c.proc.alive() {
		h.mu.Unlock()
		return c, nil
	}
	h.mu.Unlock()

	h.startMu.Lock()
	defer h.startMu.Unlock()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, fmt.Errorf("dsh harness closed")
	}
	if c := h.conn; c != nil && c.proc.alive() {
		h.mu.Unlock()
		return c, nil
	}
	closeCh, reloadCh, startGen := h.ensureChannelsLocked()
	h.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cmd := exec.Command(h.effectiveBinary(), "--profile", "acp")
	cmd.Env = augmentedEnv(nil)
	p, err := startLineProc(cmd)
	if err != nil {
		return nil, err
	}
	c := newDshConn(p)
	go h.readLoop(c)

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
	_, err = c.request(initCtx, "initialize", acpInitializeParams())
	cancelInit()
	if err != nil {
		p.kill()
		select {
		case <-closeCh:
			return nil, fmt.Errorf("dsh harness closed")
		case <-reloadCh:
			return nil, fmt.Errorf("dsh harness reloaded during initialize")
		default:
		}
		return nil, fmt.Errorf("dsh acp initialize: %w", err)
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		p.kill()
		return nil, fmt.Errorf("dsh harness closed")
	}
	if h.reloadGen != startGen {
		h.mu.Unlock()
		p.kill()
		return nil, fmt.Errorf("dsh harness reloaded during initialize")
	}
	if !p.alive() {
		h.mu.Unlock()
		p.kill()
		return nil, fmt.Errorf("dsh acp exited during initialize: %s", p.exitDetail())
	}
	h.conn = c
	h.mu.Unlock()
	return c, nil
}

func (h *DshHarness) readLoop(c *dshConn) {
	for line := range c.proc.lines {
		var msg rpcMessage
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		switch {
		case msg.Method == "session/update":
			params, ok := parseACPSessionUpdate(msg)
			if !ok {
				continue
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
				q.push(params.Update)
			}
		case msg.Method == "session/request_permission":
			go h.answerPermission(c, msg)
		case msg.Method != "":
			if msg.isRequest() {
				sendRPCMethodNotSupported(c.proc, msg.ID)
			}
		default:
			var id int
			if json.Unmarshal(msg.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch == nil {
				continue
			}
			res := acpResponse{Result: msg.Result}
			if msg.Error != nil {
				res.Err = &acpRPCError{code: msg.Error.Code, message: msg.Error.Message}
			}
			ch <- res
		}
	}
	exitErr := fmt.Errorf("dsh exited: %s", c.proc.exitDetail())
	c.mu.Lock()
	c.closed = true
	c.exitErr = exitErr
	for id, ch := range c.pending {
		ch <- acpResponse{Err: exitErr}
		delete(c.pending, id)
	}
	var closedSIDs []string
	for sid, s := range c.open {
		s.cancelAllPerms()
		closedSIDs = append(closedSIDs, sid)
	}
	c.pendingCmds = nil
	c.mu.Unlock()

	h.mu.Lock()
	if h.conn == c {
		h.conn = nil
		for _, sid := range closedSIDs {
			delete(h.sessionToBot, sid)
		}
	}
	h.mu.Unlock()
}

func (h *DshHarness) answerPermission(c *dshConn, msg rpcMessage) {
	rawID := append(json.RawMessage(nil), msg.ID...)
	sessID, req, acpOpts := buildACPPermissionRequest(msg.Params)

	c.mu.Lock()
	s := c.open[sessID]
	c.mu.Unlock()

	var resp PermissionResponse
	if s == nil {
		resp = PermissionResponse{Decision: "reject"}
	} else {
		resp = s.resolvePermission(strings.TrimSpace(string(rawID)), req)
	}
	sendACPPermissionResult(c.proc, rawID, buildACPPermissionOutcome(resp, acpOpts))
}

func (c *dshConn) allocRequest() (int, chan acpResponse, error) {
	ch := make(chan acpResponse, 1)
	c.mu.Lock()
	if c.closed {
		err := c.exitErr
		c.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("dsh exited: %s", c.proc.exitDetail())
		}
		return 0, nil, err
	}
	c.seq++
	id := c.seq
	c.pending[id] = ch
	c.mu.Unlock()
	return id, ch, nil
}

func (c *dshConn) cancelRequest(id int) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *dshConn) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, ch, err := c.allocRequest()
	if err != nil {
		return nil, err
	}
	if err := sendRPCRequest(c.proc, id, method, params); err != nil {
		c.cancelRequest(id)
		return nil, err
	}
	select {
	case res := <-ch:
		return res.Result, res.Err
	case <-ctx.Done():
		c.cancelRequest(id)
		return nil, ctx.Err()
	}
}

func (h *DshHarness) openSession(ctx context.Context, c *dshConn, opts RunOptions) (string, *dshSession, error) {
	sid := opts.SessionID
	if opts.Ephemeral {
		sid = ""
	}
	c.mu.Lock()
	s := c.open[sid]
	c.mu.Unlock()
	if sid != "" && s != nil {
		return sid, s, nil
	}
	params := map[string]any{"cwd": opts.Bot.Workspace, "mcpServers": acpMCPServers(opts)}
	var raw json.RawMessage
	var err error
	if sid != "" {
		params["sessionId"] = sid
		raw, err = c.request(ctx, "session/resume", params)
		if err != nil {
			fallback, retErr := classifyACPResumeError(sid, err)
			if !fallback {
				return "", nil, retErr
			}
			log.Printf("[dsh] session/resume unsupported for %s (bot %s), starting a new session: %v", sid, opts.Bot.ID, err)
			delete(params, "sessionId")
			sid = ""
		}
	}
	if sid == "" {
		raw, err = c.request(ctx, "session/new", params)
		if err != nil {
			return "", nil, fmt.Errorf("dsh session/new: %w", err)
		}
	}
	var res struct {
		SessionID     string            `json:"sessionId"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	_ = json.Unmarshal(raw, &res)
	if res.SessionID != "" {
		sid = res.SessionID
	}
	s = newDshSession()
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
	h.mu.Unlock()
	if len(earlyCmds) > 0 {
		h.commands.set(opts.Bot.ID, earlyCmds)
	}
	return sid, s, nil
}

func acpModels(opts []acpConfigOption) []string {
	var out []string
	for _, o := range opts {
		if o.ID != "model" {
			continue
		}
		for _, g := range o.Options {
			for _, v := range g.Options {
				var pm []string
				if json.Unmarshal([]byte(v.Value), &pm) == nil && len(pm) == 2 {
					out = append(out, pm[0]+"/"+pm[1])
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
	bot := opts.Bot
	ctx, cancel := withTurnTimeout(ctx, bot.TimeoutSec, opts)
	defer cancel()
	c, err := h.ensure(ctx)
	if err != nil {
		return nil, err
	}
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
	partial := &TurnResult{
		BotID:     bot.ID,
		SessionID: sid,
		Provider:  initProv,
		Model:     initModel,
	}

	if err := s.acquireTurn(ctx); err != nil {
		return nil, ctxErr(ctx, bot.ID, bot.TimeoutSec)
	}
	defer s.releaseTurn()

	s.mu.Lock()
	curModel := s.model
	s.mu.Unlock()
	if bot.Model != "" && curModel != bot.Model {
		provider, id := splitModel(bot.Model)
		value, _ := json.Marshal([]string{provider, id})
		if _, err := c.request(ctx, "session/set_config_option", map[string]any{"sessionId": sid, "configId": "model", "value": string(value)}); err != nil {
			return partial, fmt.Errorf("dsh model %q: %w", bot.Model, err)
		}
		s.mu.Lock()
		s.model = bot.Model
		s.mu.Unlock()
	}

	s.setTurn(ctx, opts)
	defer s.clearTurn()

	updates := newDshUpdateQueue()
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

	reqID, respCh, err := c.allocRequest()
	if err != nil {
		return partial, fmt.Errorf("dsh failed for bot %q: %w", bot.ID, err)
	}
	defer c.cancelRequest(reqID)

	promptParams := map[string]any{
		"sessionId": sid,
		"prompt":    acpPromptBlocksWithCaps(opts, h.MediaCapabilities()),
	}
	sendErrCh := make(chan error, 1)
	go func() {
		if sendErr := sendRPCRequest(c.proc, reqID, "session/prompt", promptParams); sendErr != nil {
			c.cancelRequest(reqID)
			sendErrCh <- sendErr
		}
	}()

	var textTracker stepTextTracker
	var contextUsed, contextSize int
	cancelled := false
	sawToolCall := false
	seenToolIDs := make(map[string]bool)
	applyUpdate := func(u acpSessionUpdate) {
		switch u.SessionUpdate {
		case "usage_update":
			if u.Used > 0 {
				contextUsed = u.Used
			}
			if u.Size > 0 {
				contextSize = u.Size
			}
		case "agent_message_chunk":
			if chunk := extractACPChunkText(u.Content); chunk != "" {
				if textTracker.appendChunk(u.MessageID, chunk) && opts.OnTextBreak != nil {
					opts.OnTextBreak()
				}
				if opts.OnText != nil {
					opts.OnText(chunk)
				}
			}
		case "agent_thought_chunk":
			if chunk := extractACPChunkText(u.Content); chunk != "" {
				if textTracker.hasCurrentText() && (u.MessageID == "" || textTracker.curID == "" || u.MessageID != textTracker.curID) {
					textTracker.markBoundary()
				}
				if opts.OnThought != nil {
					opts.OnThought(chunk)
				}
			}
		case "tool_call", "tool_call_update":
			sawToolCall = true
			if u.SessionUpdate == "tool_call" || (isACPTerminalToolStatus(u.Status) && textTracker.hasCurrentText()) {
				textTracker.markBoundary()
			}
			toolName := u.toolDisplayName()
			if toolName == "" {
				return
			}
			if u.ToolCallID != "" {
				if seenToolIDs[u.ToolCallID] {
					return
				}
				seenToolIDs[u.ToolCallID] = true
			}
			textTracker.markBoundary()
			if opts.OnToolUse != nil {
				opts.OnToolUse(toolName)
			}
		}
	}
	var cancelDeadline <-chan time.Time
	for {
		select {
		case <-ctxDone(ctx, cancelled):
			cancelled = true
			s.cancelAllPerms()
			sendACPCancel(c.proc, sid)
			cancelDeadline = time.After(h.effectiveCancelWait())
		case <-cancelDeadline:
			c.mu.Lock()
			delete(c.pending, reqID)
			delete(c.open, sid)
			if c.subs[sid] == updates {
				delete(c.subs, sid)
			}
			otherActive := len(c.pending) > 0 || len(c.subs) > 0
			connClosed := c.closed
			c.mu.Unlock()

			h.mu.Lock()
			delete(h.sessionToBot, sid)
			killProc := !otherActive || connClosed || !c.proc.alive()
			if killProc && h.conn == c {
				h.conn = nil
			}
			h.mu.Unlock()
			if killProc {
				c.proc.kill()
			}
			partial.Text = textTracker.finalText()
			return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
		case <-updates.notify:
			for _, u := range updates.drain() {
				applyUpdate(u)
			}
		case sendErr := <-sendErrCh:
			partial.Text = textTracker.finalText()
			return partial, fmt.Errorf("dsh failed for bot %q: %w", bot.ID, sendErr)
		case r := <-respCh:
			for _, u := range updates.drain() {
				applyUpdate(u)
			}
			if r.Err != nil {
				partial.Text = textTracker.finalText()
				return partial, fmt.Errorf("dsh failed for bot %q: %w", bot.ID, r.Err)
			}
			res := parseACPPromptResult(r.Result)
			if cancelled || res.StopReason == "cancelled" {
				partial.Text = textTracker.finalText()
				return partial, ctxErr(ctx, bot.ID, bot.TimeoutSec)
			}
			text := textTracker.finalText()
			if res.StopReason == "refusal" && text == "" {
				return partial, fmt.Errorf("dsh refused the prompt for bot %q", bot.ID)
			}
			usage := res.toUsage(contextUsed, contextSize, sawToolCall)
			return finish(partial, text, usage, started), nil
		}
	}
}

func (h *DshHarness) CleanupSession(_ context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	h.mu.Lock()
	c := h.conn
	delete(h.sessionToBot, sessionID)
	h.mu.Unlock()
	if c != nil {
		c.mu.Lock()
		delete(c.open, sessionID)
		c.mu.Unlock()
	}
	return nil
}
