package harness

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

const approvalTurnMinTimeoutSec, idleExtendMinTimeoutSec, maxTurnTimeoutCapSec = 900, 60, 7200

func EffectivePermissionMode(opts RunOptions) string {
	if pm, err := config.NormalizePermissionMode(opts.PermissionMode); err == nil && pm != "" {
		return pm
	}
	return opts.Bot.EffectivePermissionMode()
}
func (c PermissionCapabilities) SupportsMode(mode string) bool {
	for _, m := range c.Modes {
		if m == mode {
			return true
		}
	}
	return false
}
func StandardPermissionOptions(allowAlways bool) []PermissionOption {
	opts := []PermissionOption{{ID: "allow_once", Kind: "allow_once", Label: "Allow once"}}
	if allowAlways {
		opts = append(opts, PermissionOption{ID: "allow_always", Kind: "allow_always", Label: "Allow for session"})
	}
	opts = append(opts, PermissionOption{ID: "reject", Kind: "reject", Label: "Deny"})
	return opts
}
func effectiveTurnTimeoutSec(timeoutSec int, opts RunOptions) int {
	if timeoutSec <= 0 {
		return 0
	}
	needsInteractiveFloor := opts.OnQuestion != nil || (opts.OnPermission != nil && EffectivePermissionMode(opts) != config.PermissionModeAuto)
	zzSet(needsInteractiveFloor && timeoutSec < approvalTurnMinTimeoutSec, &timeoutSec, approvalTurnMinTimeoutSec)
	return timeoutSec
}
func withTurnTimeout(ctx context.Context, timeoutSec int, opts RunOptions) (context.Context, context.CancelFunc) {
	opts.Bot.TimeoutSec = timeoutSec
	turnCtx, _, cancel := prepareTurnTimeout(ctx, opts)
	return turnCtx, cancel
}
// NewTurnTimeout creates a pausable turn timeout context matching harness turn
// semantics: short timeouts (< 60s, typically tests or explicit short caps)
// stay fixed budgets via NewPausableTimeout, while standard timeouts (>= 60s)
// use NewIdlePausableTimeout so actively progressing turns extend up to
// max(4*timeout, 2h) via TouchTurnTimeout.
func NewTurnTimeout(ctx context.Context, timeoutSec int) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeoutSec <= 0 {
		return context.WithCancel(ctx)
	}
	idleBudget := time.Duration(timeoutSec) * time.Second
	if timeoutSec < idleExtendMinTimeoutSec {
		return NewPausableTimeout(ctx, idleBudget)
	}
	maxBudget := idleBudget * 4
	if capDur := time.Duration(maxTurnTimeoutCapSec) * time.Second; maxBudget < capDur {
		maxBudget = capDur
	}
	return NewIdlePausableTimeout(ctx, idleBudget, maxBudget)
}

func prepareTurnTimeout(ctx context.Context, opts RunOptions) (context.Context, RunOptions, context.CancelFunc) {
	eff := effectiveTurnTimeoutSec(opts.Bot.TimeoutSec, opts)
	if eff <= 0 {
		return ctx, opts, func() {}
	}
	opts.Bot.TimeoutSec = eff
	if eff < idleExtendMinTimeoutSec {
		turnCtx, cancel := NewTurnTimeout(ctx, eff)
		return turnCtx, opts, cancel
	}
	turnCtx, cancel := NewTurnTimeout(ctx, eff)
	touch, origText := func() { TouchTurnTimeout(turnCtx) }, opts.OnText
	opts.OnText = func(chunk string) {
		touch()
		if origText != nil {
			origText(chunk)
		}
	}
	origThought := opts.OnThought
	opts.OnThought = func(chunk string) {
		touch()
		if origThought != nil {
			origThought(chunk)
		}
	}
	origTool := opts.OnToolUse
	opts.OnToolUse = func(toolName string) {
		touch()
		if origTool != nil {
			origTool(toolName)
		}
	}
	origToolState := opts.OnToolState
	opts.OnToolState = func(openCount int, activeTool string) {
		touch()
		if origToolState != nil {
			origToolState(openCount, activeTool)
		}
	}
	origPlan := opts.OnPlan
	opts.OnPlan = func(plan PlanProgress) {
		touch()
		if origPlan != nil {
			origPlan(plan)
		}
	}
	origUsage := opts.OnUsage
	opts.OnUsage = func(usedTokens, windowTokens int) {
		touch()
		if origUsage != nil {
			origUsage(usedTokens, windowTokens)
		}
	}
	return turnCtx, opts, cancel
}
type poolDigestScope uint8

const (
	poolDigestBase poolDigestScope = 1 << iota
	poolDigestIncludeWindow
	poolDigestIncludeMCP
)

type poolEnvFingerprint struct {
	Digest string
	Keys   map[string][32]byte
}

func isHopEnvKey(key string) bool {
	return key == "PEBBLE_HOP" || key == "BOT_HUB_HOP"
}

func isTransientPoolEnvKey(key string) bool {
	return isHopEnvKey(key) || key == "PEBBLE_PROJECT_TARGET"
}

var (
	sha256LiteralOne  = sha256.Sum256([]byte("1"))
	sha256LiteralZero = sha256.Sum256([]byte("0"))
)

func sha256String(s string) [32]byte {
	if len(s) == 0 {
		return sha256.Sum256(nil)
	}
	return sha256.Sum256(unsafe.Slice(unsafe.StringData(s), len(s)))
}

func computePoolEnvFingerprint(opts RunOptions, scope poolDigestScope) poolEnvFingerprint {
	capHint := len(opts.Bot.Env) + len(opts.ExtraEnv) + 3
	if scope&poolDigestIncludeMCP != 0 {
		capHint += len(opts.MCPEnv)
	}
	fpKeys := make(map[string][32]byte, capHint)
	var stackKeys [24]string
	keys := stackKeys[:0]
	var stackBuf [512]byte
	buf := stackBuf[:0]
	type fpKeyEntry struct {
		start, end int
		digest     [32]byte
	}
	var stackEntries [24]fpKeyEntry
	entries := stackEntries[:0]
	var stackKeyBuf [256]byte
	keyBuf := stackKeyBuf[:0]

	writeMap := func(tag string, m map[string]string, skipTransient bool) {
		buf = append(buf, tag...)
		buf = append(buf, 0)
		if len(m) == 0 {
			buf = append(buf, 0)
			return
		}
		keys = keys[:0]
		for k := range m {
			if k == "" || (skipTransient && isTransientPoolEnvKey(k)) {
				continue
			}
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			v := m[k]
			start := len(keyBuf)
			keyBuf = append(keyBuf, tag...)
			keyBuf = append(keyBuf, ':')
			keyBuf = append(keyBuf, k...)
			entries = append(entries, fpKeyEntry{start: start, end: len(keyBuf), digest: sha256String(v)})
			buf = strconv.AppendInt(buf, int64(len(k)), 10)
			buf = append(buf, ':')
			buf = append(buf, k...)
			buf = append(buf, '=')
			buf = strconv.AppendInt(buf, int64(len(v)), 10)
			buf = append(buf, ':')
			buf = append(buf, v...)
			buf = append(buf, 0)
		}
		buf = append(buf, 0)
	}
	writeMap("bot", opts.Bot.Env, false)
	writeMap("extra", opts.ExtraEnv, true)
	if scope&poolDigestIncludeMCP != 0 {
		writeMap("mcp", opts.MCPEnv, true)
	}
	if len(entries) > 0 {
		allKeys := string(keyBuf)
		for _, e := range entries {
			fpKeys[allKeys[e.start:e.end]] = e.digest
		}
	}
	if opts.WorkspaceSandbox {
		fpKeys["workspace_sandbox"] = sha256LiteralOne
		buf = append(buf, "workspace_sandbox\x001\x00"...)
	} else {
		fpKeys["workspace_sandbox"] = sha256LiteralZero
		buf = append(buf, "workspace_sandbox\x000\x00"...)
	}
	if opts.InheritHostConfig {
		fpKeys["inherit_host_config"] = sha256LiteralOne
		buf = append(buf, "inherit_host_config\x001\x00"...)
	} else {
		fpKeys["inherit_host_config"] = sha256LiteralZero
		buf = append(buf, "inherit_host_config\x000\x00"...)
	}
	if scope&poolDigestIncludeWindow != 0 {
		var cwBuf [24]byte
		cwBytes := strconv.AppendInt(cwBuf[:0], int64(opts.ContextWindowTokens), 10)
		var cpBuf [24]byte
		cpBytes := strconv.AppendInt(cpBuf[:0], int64(opts.AutoCompactThresholdPct), 10)
		fpKeys["context_window"] = sha256.Sum256(cwBytes)
		fpKeys["compact_pct"] = sha256.Sum256(cpBytes)
		buf = append(buf, "context_window\x00"...)
		buf = append(buf, cwBytes...)
		buf = append(buf, "\x00compact_pct\x00"...)
		buf = append(buf, cpBytes...)
		buf = append(buf, 0)
	}
	sum := sha256.Sum256(buf)
	var hexBuf [64]byte
	hex.Encode(hexBuf[:], sum[:])
	return poolEnvFingerprint{
		Digest: string(hexBuf[:]),
		Keys:   fpKeys,
	}
}

func diffPoolEnvFingerprint(old, cur poolEnvFingerprint) []string {
	var changed []string
	for k, v := range cur.Keys {
		if ov, ok := old.Keys[k]; !ok || ov != v {
			changed = append(changed, k)
		}
	}
	for k := range old.Keys {
		if _, ok := cur.Keys[k]; !ok {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}

func isMCPOnlyPoolEnvDiff(diff []string) bool {
	if len(diff) == 0 {
		return false
	}
	for _, k := range diff {
		if !strings.HasPrefix(k, "mcp:") {
			return false
		}
	}
	return true
}

// isDefaultContextWindowConvergence reports whether a pool env fingerprint diff
// is solely the first-turn natural convergence from the default fallback window
// (0 or config.DefaultSessionContextWindowTokens, i.e. 200000) to a model's
// actual reported window (< 200000).
func isDefaultContextWindowConvergence(oldFP, curFP poolEnvFingerprint, procWindow, reqWindow int, alreadyConverged bool) (bool, []string) {
	diff := diffPoolEnvFingerprint(oldFP, curFP)
	if len(diff) != 1 || diff[0] != "context_window" {
		return false, diff
	}
	if alreadyConverged {
		return false, diff
	}
	isDefaultStart := procWindow == 0 || procWindow == config.DefaultSessionContextWindowTokens
	isRealSmallerWindow := reqWindow > 0 && reqWindow < config.DefaultSessionContextWindowTokens
	return isDefaultStart && isRealSmallerWindow, diff
}

func poolEnvDigest(opts RunOptions) string {
	return computePoolEnvFingerprint(opts, poolDigestBase|poolDigestIncludeWindow|poolDigestIncludeMCP).Digest
}

func ensureTurnTiming(res *TurnResult) *TurnTiming {
	if res == nil {
		return nil
	}
	if res.Timing == nil {
		res.Timing = &TurnTiming{}
	}
	return res.Timing
}

type turnTimingTracker struct {
	started       time.Time
	firstEventMs  int64
	hasFirstEvent bool
	toolCalls     int
	toolMs        int64
	openTools     map[string]time.Time
	openToolNames map[string]string
	anonToolStart []time.Time
	anonToolNames []string
	onToolState   func(openCount int, activeTool string)
}

func newTurnTimingTracker(started time.Time) *turnTimingTracker {
	return &turnTimingTracker{started: started}
}

func (t *turnTimingTracker) setOnToolState(fn func(openCount int, activeTool string)) {
	if t == nil {
		return
	}
	t.onToolState = fn
}

func (t *turnTimingTracker) openCount() int {
	if t == nil {
		return 0
	}
	return len(t.openTools) + len(t.anonToolStart)
}

func (t *turnTimingTracker) emitToolState(preferred string) {
	if t == nil || t.onToolState == nil {
		return
	}
	cnt := t.openCount()
	active := strings.TrimSpace(preferred)
	if cnt == 0 {
		active = ""
	} else if active == "" {
		if n := len(t.anonToolNames); n > 0 {
			active = t.anonToolNames[n-1]
		}
		if active == "" {
			for _, name := range t.openToolNames {
				if name != "" {
					active = name
					break
				}
			}
		}
	}
	t.onToolState(cnt, active)
}

func (t *turnTimingTracker) onToolUpdate(name string) {
	if t == nil {
		return
	}
	t.emitToolState(name)
}

func (t *turnTimingTracker) markFirstEvent() {
	if t == nil || t.hasFirstEvent {
		return
	}
	t.hasFirstEvent = true
	if !t.started.IsZero() {
		ms := time.Since(t.started).Milliseconds()
		if ms < 0 {
			ms = 0
		}
		t.firstEventMs = ms
	}
}

func (t *turnTimingTracker) onToolStart(id string) {
	t.onToolStartNamed(id, "")
}

func (t *turnTimingTracker) onToolStartNamed(id, name string) {
	if t == nil {
		return
	}
	t.markFirstEvent()
	t.toolCalls++
	now := time.Now()
	name = strings.TrimSpace(name)
	if id = strings.TrimSpace(id); id != "" {
		if t.openTools == nil {
			t.openTools = make(map[string]time.Time)
		}
		if _, exists := t.openTools[id]; !exists {
			t.openTools[id] = now
		}
		if name != "" {
			if t.openToolNames == nil {
				t.openToolNames = make(map[string]string)
			}
			t.openToolNames[id] = name
		}
		t.emitToolState(name)
		return
	}
	t.anonToolStart = append(t.anonToolStart, now)
	t.anonToolNames = append(t.anonToolNames, name)
	t.emitToolState(name)
}

func (t *turnTimingTracker) onToolEnd(id string) {
	if t == nil {
		return
	}
	now := time.Now()
	if id = strings.TrimSpace(id); id != "" {
		if start, ok := t.openTools[id]; ok {
			delete(t.openTools, id)
			delete(t.openToolNames, id)
			if ms := now.Sub(start).Milliseconds(); ms > 0 {
				t.toolMs += ms
			}
			t.emitToolState("")
		}
		return
	}
	if n := len(t.anonToolStart); n > 0 {
		start := t.anonToolStart[0]
		t.anonToolStart = t.anonToolStart[1:]
		if len(t.anonToolNames) > 0 {
			t.anonToolNames = t.anonToolNames[1:]
		}
		if ms := now.Sub(start).Milliseconds(); ms > 0 {
			t.toolMs += ms
		}
		t.emitToolState("")
	}
}

func (t *turnTimingTracker) closeAllOpenTools() {
	if t == nil || t.openCount() == 0 {
		return
	}
	now := time.Now()
	for id, start := range t.openTools {
		delete(t.openTools, id)
		delete(t.openToolNames, id)
		if ms := now.Sub(start).Milliseconds(); ms > 0 {
			t.toolMs += ms
		}
	}
	for _, start := range t.anonToolStart {
		if ms := now.Sub(start).Milliseconds(); ms > 0 {
			t.toolMs += ms
		}
	}
	t.anonToolStart = nil
	t.anonToolNames = nil
	t.emitToolState("")
}

func (t *turnTimingTracker) applyTo(ctx context.Context, res *TurnResult) {
	if res == nil {
		return
	}
	tm := ensureTurnTiming(res)
	if t != nil {
		if t.hasFirstEvent {
			tm.FirstEventMs = t.firstEventMs
		}
		if t.toolCalls > 0 {
			tm.ToolCalls = t.toolCalls
		}
		if t.toolMs > 0 {
			tm.ToolMs = t.toolMs
		}
	}
	if paused := TurnTimeoutPausedMs(ctx); paused > 0 {
		tm.PauseWaitMs = paused
	}
}

func applyPoolAcquireInfo(res *TurnResult, sessionID string, info poolAcquireInfo) {
	if res == nil {
		return
	}
	tm := ensureTurnTiming(res)
	tm.PoolReused = info.Reused
	tm.AcquireSpawnMs = info.AcquireSpawnMs
	if sessionID != "" {
		res.PoolReused = info.Reused
	}
	if sessionID == "" || info.Reused {
		return
	}
	if info.ColdReason != "" {
		res.PoolColdReason = info.ColdReason
	}
	if info.EvictDetail != "" {
		res.PoolEvictDetail = info.EvictDetail
	}
}
func ResolveApprovalDecision(ctx context.Context, opts RunOptions, req PermissionRequest) PermissionResponse {
	mode := EffectivePermissionMode(opts)
	if req.Kind == "" {
		req.Kind = ClassifyToolKind(req.ToolName)
	}
	switch mode {
	case config.PermissionModeAuto:
		return PermissionResponse{Decision: "allow_once"}
	case config.PermissionModePlan:
		if IsReadOnlyTool(req.Kind, req.ToolName) {
			return PermissionResponse{Decision: "allow_once"}
		}
		if !strings.EqualFold(req.ToolName, "ExitPlanMode") {
			return PermissionResponse{Decision: "reject", Reason: "Plan mode only allows read-only analysis"}
		}
	}
	if opts.OnPermission == nil {
		if IsReadOnlyTool(req.Kind, req.ToolName) {
			return PermissionResponse{Decision: "allow_once"}
		}
		return PermissionResponse{Decision: "reject", Reason: "Unattended run with non-auto permission mode; action auto-rejected"}
	}
	if req.Title == "" || req.Summary == "" {
		t, s := SummarizeToolCall(req.ToolName, req.RawInput)
		req.Title = cmp.Or(req.Title, t)
		req.Summary = cmp.Or(req.Summary, s)
	}
	if req.RawInput = SanitizePermissionInput(req.RawInput); len(req.Options) == 0 {
		req.Options = StandardPermissionOptions(true)
	}
	resp, err := opts.OnPermission(ctx, req)
	if err != nil || ctx.Err() != nil {
		return PermissionResponse{Decision: "cancelled", Reason: "approval interrupted"}
	}
	switch resp.Decision {
	case "allow_once", "allow_always", "reject", "cancelled":
		return resp
	default:
		return PermissionResponse{Decision: "reject", Reason: resp.Reason}
	}
}
func NormalizeToolKind(rawKind, toolName string) string {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	switch k {
	case "shell", "execute", "command", "bash", "terminal", "command_execution":
		return "shell"
	case "write", "edit", "delete", "move", "patch", "file_change", "filechange", "external_directory":
		return "write"
	case "read", "search", "think", "list", "glob", "grep":
		return "read"
	case "network", "fetch", "web":
		return "network"
	case "mcp":
		return "mcp"
	}
	return ClassifyToolKind(toolName)
}
func ClassifyToolKind(toolName string) string {
	n := strings.ToLower(strings.TrimSpace(toolName))
	if n == "" {
		return "other"
	}
	if strings.HasPrefix(n, "mcp") || strings.Contains(n, "__") {
		return "mcp"
	}
	switch {
	case n == "bash" || n == "shell" || n == "exec" || n == "execute" || n == "run_command" || n == "command_execution" || n == "terminal" || strings.Contains(n, "command") && !strings.Contains(n, "status"):
		return "shell"
	case n == "fetch" || n == "webfetch" || n == "web_fetch" || n == "websearch" || n == "web_search" || n == "read_url_content" || n == "search_web" || n == "google_search" || n == "x_search" || n == "url_context" || strings.HasPrefix(n, "browser"):
		return "network"
	case n == "read" || n == "read_file" || n == "view_file" || n == "view_file_outline" || n == "view_code_item" || n == "glob" || n == "grep" || n == "grep_search" || n == "find_by_name" || n == "list_dir" || n == "ls" || n == "command_status" || n == "read_terminal" || n == "recall_session" || n == "search_history" || n == "todoread" || n == "todo_read":
		return "read"
	case n == "write" || n == "write_file" || n == "write_to_file" || n == "edit" || n == "edit_file" || n == "multi_edit" || n == "replace_file_content" || n == "multi_replace_file_content" || n == "apply_patch" || n == "notebook_edit" || n == "notebookedit" || n == "create_file" || n == "delete_file" || n == "remove_file" || n == "file_change" || n == "filechange" || n == "mkdir" || n == "patch":
		return "write"
	default:
		return "other"
	}
}
func isReadOnlyMCPTool(toolName string) bool {
	n := strings.ToLower(strings.TrimSpace(toolName))
	if n == "" {
		return false
	}
	base := n
	if idx := strings.LastIndex(base, "__"); idx >= 0 {
		base = base[idx+2:]
	} else if idx := strings.LastIndex(base, "."); idx >= 0 {
		base = base[idx+1:]
	} else if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	switch base {
	case "recall_memory", "read_memory", "recall_session", "search_history", "list_attachments", "list_intranet_services", "task_status", "task_read", "task_diff", "ripple_read", "ripple_status", "tool_search",
		"web_search", "web_fetch", "webfetch", "websearch", "search_web", "read_url_content", "google_search", "x_search", "url_context",
		"vault_list", "list_vault_items", "desktop_targets", "desktop_focus", "bot_list",
		"send_card", "secret_request", "request_secret", "desktop_takeover", "request_takeover", "askuserquestion":
		return true
	default:
		return false
	}
}
func IsReadOnlyTool(kind, toolName string) bool {
	if isReadOnlyMCPTool(toolName) {
		return true
	}
	if kind == "" {
		kind = ClassifyToolKind(toolName)
	}
	return kind == "read"
}
func extractInputPaths(input map[string]any) []string {
	if len(input) == 0 {
		return nil
	}
	var out []string
	for _, key := range []string{"file_path", "filePath", "TargetFile", "target_file", "path", "Path", "directory", "DirectoryPath", "SearchPath", "grantRoot"} {
		if v, ok := input[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	}
	for _, arrKey := range []string{"resources", "paths", "files"} {
		if raw, ok := input[arrKey]; ok {
			switch items := raw.(type) {
			case []string:
				out = append(out, items...)
			case []any:
				for _, item := range items {
					if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, s)
					} else if m, ok := item.(map[string]any); ok {
						if p, _ := m["path"].(string); strings.TrimSpace(p) != "" {
							out = append(out, p)
						}
					}
				}
			}
		}
	}
	return out
}
func isCallToolWrapper(toolName string) bool {
	n := strings.ToLower(strings.TrimSpace(toolName))
	if n == "call_tool" {
		return true
	}
	return strings.HasSuffix(n, "__call_tool")
}

// UnpackCallToolApproval safely unwraps a `call_tool` invocation into a specific
// 4-tuple approval scope key (nodeId, server, identity, remoteTool) and redacted summary.
// Malformed inputs safely fall back without panicking.
func UnpackCallToolApproval(toolName string, input map[string]any) (scopeKey, summary string) {
	base := cmp.Or(strings.TrimSpace(toolName), "call_tool")
	if len(input) == 0 {
		return base, ""
	}
	strField := func(keys ...string) string {
		for _, k := range keys {
			if raw, ok := input[k]; ok && raw != nil {
				if s, ok := raw.(string); ok {
					if t := strings.TrimSpace(s); t != "" {
						return t
					}
				}
			}
		}
		return ""
	}
	target := strField("name", "toolName", "tool")
	if target == "" {
		return base, ""
	}
	nodeID := cmp.Or(strField("nodeId", "node_id"), "local")
	server := strField("serverId", "server_id", "serverName", "server_name")
	identity := cmp.Or(strField("identityId", "identity_id", "identityLabel", "identity_label"), "default")
	remoteTool := target
	if strings.HasPrefix(target, "ext__") {
		rest := target[len("ext__"):]
		if first := strings.Index(rest, "__"); first >= 0 {
			last := strings.LastIndex(rest, "__")
			if server == "" {
				server = rest[:first]
			}
			remoteTool = rest[last+2:]
			if last > first && identity == "default" {
				middle := rest[:last]
				prev := strings.LastIndex(middle, "__")
				identity = middle[prev+2:]
			}
		}
	}
	if server == "" {
		server = "pebble"
	}
	scopeKey = fmt.Sprintf("call_tool:%s:%s:%s:%s", strings.ToLower(nodeID), strings.ToLower(server), strings.ToLower(identity), strings.ToLower(remoteTool))
	var argsPart string
	if rawArgs, ok := input["arguments"]; ok && rawArgs != nil {
		if m, ok := rawArgs.(map[string]any); ok && len(m) > 0 {
			if b, err := json.Marshal(SanitizePermissionInput(m)); err == nil {
				argsPart = " " + truncatePermString(string(b), 400)
			}
		} else if s, ok := rawArgs.(string); ok && strings.TrimSpace(s) != "" {
			argsPart = " " + truncatePermString(strings.TrimSpace(s), 400)
		}
	}
	summary = truncatePermString(fmt.Sprintf("%s/%s (%s) -> %s%s", nodeID, server, identity, remoteTool, argsPart), 1000)
	return scopeKey, summary
}

func SummarizeToolCall(toolName string, input map[string]any) (title, summary string) {
	if title = cmp.Or(strings.TrimSpace(toolName), "tool"); len(input) == 0 {
		return title, ""
	}
	if isCallToolWrapper(title) {
		if scopeKey, unpacked := UnpackCallToolApproval(title, input); unpacked != "" {
			return scopeKey, unpacked
		}
	}
	for _, key := range []string{"command", "CommandLine", "cmd", "script", "file_path", "filePath", "TargetFile", "target_file", "path", "Path", "url", "Url", "uri", "directory", "DirectoryPath", "goal", "reason", "query", "Query", "pattern"} {
		if v, ok := input[key]; ok {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && v != nil {
				return title, truncatePermString(s, 1000)
			}
		}
	}
	if paths := extractInputPaths(input); len(paths) > 0 {
		return title, truncatePermString(strings.Join(paths, ", "), 1000)
	}
	if b, err := json.Marshal(SanitizePermissionInput(input)); err == nil {
		if s := strings.TrimSpace(string(b)); s != "{}" {
			return title, truncatePermString(s, 600)
		}
	}
	return title, ""
}
func SanitizePermissionInput(raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	return sanitizeMap(raw, 0)
}
func sanitizeMap(m map[string]any, depth int) map[string]any {
	if len(m) == 0 {
		return nil
	}
	if depth >= 4 {
		return map[string]any{"_truncated": true}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, min(len(keys), 32))
	for i, k := range keys {
		if i >= 32 {
			out["_moreKeys"] = len(keys) - 32
			break
		}
		if isSensitiveKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = sanitizeValue(m[k], depth+1)
	}
	return out
}
func sanitizeValue(v any, depth int) any {
	switch val := v.(type) {
	case nil, bool, int, int64, float64:
		return val
	case string:
		return truncatePermString(val, 4096)
	case map[string]any:
		return sanitizeMap(val, depth)
	case []string:
		limit := min(len(val), 32)
		out := make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, truncatePermString(val[i], 1024))
		}
		return out
	case []any:
		limit := min(len(val), 32)
		out := make([]any, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, sanitizeValue(val[i], depth+1))
		}
		return out
	default:
		return truncatePermString(fmt.Sprint(val), 1024)
	}
}
func isSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, pat := range []string{"token", "secret", "password", "passwd", "apikey", "api_key", "authorization", "cookie", "credential", "private_key", "privatekey"} {
		if strings.Contains(k, pat) {
			return true
		}
	}
	return false
}
func truncatePermString(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	cutAt := maxRunes
	if maxRunes > 16 {
		cutAt = maxRunes - 12
	}
	count := 0
	cut := 0
	for i := range s {
		if count == cutAt {
			cut = i
		}
		if count == maxRunes {
			if maxRunes <= 16 {
				return s[:i]
			}
			return s[:cut] + "…(truncated)"
		}
		count++
	}
	return s
}
