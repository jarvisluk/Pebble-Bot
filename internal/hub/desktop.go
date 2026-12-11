package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	DesktopTaskModeDesktop = "desktop"
	DesktopTaskModeBrowser = "browser"
)

// NormalizeDesktopTaskMode validates and normalizes a desktop_task execution mode.
func NormalizeDesktopTaskMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", DesktopTaskModeDesktop:
		return DesktopTaskModeDesktop, nil
	case DesktopTaskModeBrowser:
		return DesktopTaskModeBrowser, nil
	default:
		return "", fmt.Errorf("invalid mode %q (expected desktop or browser)", raw)
	}
}

type DesktopTaskRequest struct {
	BotID      string `json:"botId"`
	Target     string `json:"nodeId,omitempty"`
	Mode       string `json:"mode,omitempty"` // "desktop" (default) | "browser"
	Goal       string `json:"goal"`
	App        string `json:"app,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
}

const (
	defaultDesktopTargetTTL     = 30 * time.Minute
	defaultCUWorkdirCleanupWait = 3 * time.Second
)

// cuWorkdirCleanupWaitNs overrides defaultCUWorkdirCleanupWait in tests when > 0.
var cuWorkdirCleanupWaitNs atomic.Int64

// ActiveDesktopTarget describes which desktop is currently active for screen sharing
// and default computer-use tasks.
type ActiveDesktopTarget struct {
	Target    string `json:"target"`
	Name      string `json:"name,omitempty"`
	Temporary bool   `json:"temporary"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

func (h *Hub) findRemoteDesktopNode(target string) (node.NodeInfo, bool) {
	if h.nodes == nil {
		return node.NodeInfo{}, false
	}
	for _, n := range h.nodes.List() {
		if n.ID != target || !n.Connected {
			continue
		}
		for _, p := range n.Permissions {
			if p == node.PermDesktop {
				return n, true
			}
		}
	}
	return node.NodeInfo{}, false
}

func (h *Hub) resetActiveDesktopTargetLocked() ActiveDesktopTarget {
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
		h.activeDesktopTimer = nil
	}
	h.activeDesktopTarget = "local"
	h.activeDesktopExpires = time.Time{}
	return ActiveDesktopTarget{Target: "local", Temporary: false}
}

func formatVirtualTargetName(hostName, slot string) string {
	if slot == "" {
		return hostName
	}
	if hostName == "" || hostName == "local" {
		return "Virtual Screen · " + slot
	}
	return hostName + " · Virtual Screen " + slot
}

// ActiveDesktopTarget returns the currently active desktop target, falling back to
// "local" if a temporary remote target has expired, disconnected, or lost desktop permission.
func (h *Hub) ActiveDesktopTarget() ActiveDesktopTarget {
	h.desktopTargetMu.Lock()
	cur := strings.TrimSpace(h.activeDesktopTarget)
	exp := h.activeDesktopExpires
	spec := desktop.ParseTarget(cur)
	if spec.IsLocal() && !spec.IsVirtualSlot() {
		h.desktopTargetMu.Unlock()
		return ActiveDesktopTarget{Target: "local", Temporary: false}
	}
	if spec.IsLocal() && spec.IsVirtualSlot() {
		supported := h.localDeskPool != nil && h.localDeskPool.VirtualSupported()
		if supported {
			h.desktopTargetMu.Unlock()
			return ActiveDesktopTarget{
				Target:    spec.Raw,
				Name:      formatVirtualTargetName("local", spec.VirtualSlot),
				Temporary: false,
			}
		}
		snap := h.resetActiveDesktopTargetLocked()
		h.desktopTargetMu.Unlock()
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap
	}
	expired := !exp.IsZero() && !time.Now().Before(exp)
	h.desktopTargetMu.Unlock()

	if !expired {
		if n, ok := h.findRemoteDesktopNode(spec.NodeID); ok && (!spec.IsVirtualSlot() || n.HasCapability(protocol.CapNodeVirtualSlots)) {
			return ActiveDesktopTarget{
				Target:    spec.Raw,
				Name:      formatVirtualTargetName(n.Name, spec.VirtualSlot),
				Temporary: true,
				ExpiresAt: exp.UTC().Format(time.RFC3339),
			}
		}
	}

	h.desktopTargetMu.Lock()
	changed := h.activeDesktopTarget == cur
	snap := ActiveDesktopTarget{Target: "local", Temporary: false}
	if changed {
		snap = h.resetActiveDesktopTargetLocked()
	} else {
		curNow := strings.TrimSpace(h.activeDesktopTarget)
		specNow := desktop.ParseTarget(curNow)
		if specNow.IsLocal() && specNow.IsVirtualSlot() {
			if h.localDeskPool != nil && h.localDeskPool.VirtualSupported() {
				h.desktopTargetMu.Unlock()
				return ActiveDesktopTarget{
					Target:    specNow.Raw,
					Name:      formatVirtualTargetName("local", specNow.VirtualSlot),
					Temporary: false,
				}
			}
		} else if !specNow.IsLocal() {
			expNow := h.activeDesktopExpires
			h.desktopTargetMu.Unlock()
			if n, ok := h.findRemoteDesktopNode(specNow.NodeID); ok && (!specNow.IsVirtualSlot() || n.HasCapability(protocol.CapNodeVirtualSlots)) {
				return ActiveDesktopTarget{
					Target:    specNow.Raw,
					Name:      formatVirtualTargetName(n.Name, specNow.VirtualSlot),
					Temporary: true,
					ExpiresAt: expNow.UTC().Format(time.RFC3339),
				}
			}
			return ActiveDesktopTarget{Target: "local", Temporary: false}
		}
	}
	h.desktopTargetMu.Unlock()
	if changed {
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
	}
	return snap
}

// SetActiveDesktopTarget switches the active desktop target to "local", a local virtual slot,
// or a connected remote node (with optional virtual slot). Non-local targets expire after ttl.
func (h *Hub) SetActiveDesktopTarget(target string, ttl time.Duration) (ActiveDesktopTarget, error) {
	spec := desktop.ParseTarget(target)
	selfHostID := h.HostID()
	if spec.IsLocalFor(selfHostID) && !spec.IsVirtualSlot() {
		h.desktopTargetMu.Lock()
		snap := h.resetActiveDesktopTargetLocked()
		h.desktopTargetMu.Unlock()
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap, nil
	}
	if spec.IsLocalFor(selfHostID) && spec.IsVirtualSlot() {
		if h.localDeskPool == nil || !h.localDeskPool.VirtualSupported() {
			return ActiveDesktopTarget{}, errors.New("this host does not support dedicated virtual screens (Linux only)")
		}
		h.desktopTargetMu.Lock()
		if h.activeDesktopTimer != nil {
			h.activeDesktopTimer.Stop()
			h.activeDesktopTimer = nil
		}
		h.activeDesktopTarget = spec.Raw
		h.activeDesktopExpires = time.Time{}
		h.desktopTargetMu.Unlock()
		snap := ActiveDesktopTarget{
			Target:    spec.Raw,
			Name:      formatVirtualTargetName("local", spec.VirtualSlot),
			Temporary: false,
		}
		h.broadcast(Event{Type: "desktop_target", Payload: snap})
		return snap, nil
	}
	n, ok := h.findRemoteDesktopNode(spec.NodeID)
	if !ok {
		return ActiveDesktopTarget{}, fmt.Errorf("remote desktop target %q unavailable", spec.NodeID)
	}
	if spec.IsVirtualSlot() && !n.HasCapability(protocol.CapNodeVirtualSlots) {
		if n.OS != "linux" {
			return ActiveDesktopTarget{}, fmt.Errorf("remote node %q (%s) does not support virtual screens", spec.NodeID, n.OS)
		}
		return ActiveDesktopTarget{}, fmt.Errorf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details: %w", spec.NodeID, ErrNodeUpgradeRequired)
	}
	if ttl <= 0 {
		ttl = defaultDesktopTargetTTL
	}
	exp := time.Now().Add(ttl)

	h.desktopTargetMu.Lock()
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
	}
	h.activeDesktopTarget = spec.Raw
	h.activeDesktopExpires = exp
	h.activeDesktopTimer = time.AfterFunc(ttl, h.reconcileActiveDesktopTarget)
	h.desktopTargetMu.Unlock()

	snap := ActiveDesktopTarget{
		Target:    spec.Raw,
		Name:      formatVirtualTargetName(n.Name, spec.VirtualSlot),
		Temporary: true,
		ExpiresAt: exp.UTC().Format(time.RFC3339),
	}
	h.broadcast(Event{Type: "desktop_target", Payload: snap})
	return snap, nil
}

func (h *Hub) reconcileActiveDesktopTarget() {
	h.closeMu.Lock()
	closed := h.closed
	h.closeMu.Unlock()
	if closed {
		return
	}
	_ = h.ActiveDesktopTarget()
}

func (h *Hub) touchActiveDesktopTarget(target string) {
	spec := desktop.ParseTarget(target)
	if spec.IsLocal() {
		return
	}
	h.desktopTargetMu.Lock()
	curSpec := desktop.ParseTarget(h.activeDesktopTarget)
	if curSpec.IsLocal() || curSpec.HostKey() != spec.HostKey() {
		h.desktopTargetMu.Unlock()
		return
	}
	exp := time.Now().Add(defaultDesktopTargetTTL)
	if h.activeDesktopTimer != nil {
		h.activeDesktopTimer.Stop()
	}
	h.activeDesktopExpires = exp
	h.activeDesktopTimer = time.AfterFunc(defaultDesktopTargetTTL, h.reconcileActiveDesktopTarget)
	h.desktopTargetMu.Unlock()

	if n, ok := h.findRemoteDesktopNode(curSpec.NodeID); ok {
		h.broadcast(Event{
			Type: "desktop_target",
			Payload: ActiveDesktopTarget{
				Target:    curSpec.Raw,
				Name:      formatVirtualTargetName(n.Name, curSpec.VirtualSlot),
				Temporary: true,
				ExpiresAt: exp.UTC().Format(time.RFC3339),
			},
		})
	}
}

// ResolveBotDesktopTarget resolves the desktop target for a bot task or takeover.
// Priority: explicitTarget > bot's bound DesktopTarget > global ActiveDesktopTarget.
// Bound remote targets never fall back silently to local when offline.
func (h *Hub) ResolveBotDesktopTarget(botID, explicitTarget string) (string, error) {
	raw := strings.TrimSpace(explicitTarget)
	boundFromBot := false
	if raw == "" && strings.TrimSpace(botID) != "" {
		if bot, ok := h.GetBot(botID); ok && strings.TrimSpace(bot.DesktopTarget) != "" {
			raw = bot.DesktopTarget
			boundFromBot = true
		}
	}
	if raw == "" {
		return h.ActiveDesktopTarget().Target, nil
	}

	spec := desktop.ParseTarget(raw)
	if spec.IsLocalFor(h.HostID()) {
		if spec.IsVirtualSlot() && (h.localDeskPool == nil || !h.localDeskPool.VirtualSupported()) {
			return "", errors.New("this host does not support dedicated virtual screens (Linux only)")
		}
		return spec.Raw, nil
	}

	n, ok := h.findRemoteDesktopNode(spec.NodeID)
	if !ok {
		if boundFromBot {
			return "", fmt.Errorf("bot %q bound desktop node %q is offline or desktop permission is disabled: %w", botID, spec.NodeID, ErrBoundDesktopOffline)
		}
		return "", fmt.Errorf("remote desktop target %q unavailable: %w", spec.NodeID, ErrBoundDesktopOffline)
	}
	if spec.IsVirtualSlot() && !n.HasCapability(protocol.CapNodeVirtualSlots) {
		if n.OS != "linux" {
			return "", fmt.Errorf("remote node %q (%s) does not support virtual screens", spec.NodeID, n.OS)
		}
		return "", fmt.Errorf("remote node %q is outdated and does not support dedicated virtual screens; upgrade the node or bind its main desktop in Bot Details: %w", spec.NodeID, ErrNodeUpgradeRequired)
	}
	return spec.Raw, nil
}

// BrowserProfileDir returns the persistent isolated browser profile directory for botID.
func (h *Hub) BrowserProfileDir(botID string) string {
	base := ""
	if h.cfg != nil && strings.TrimSpace(h.cfg.StateFile) != "" {
		base = filepath.Dir(h.cfg.StateFile)
	} else if h.cfg != nil && strings.TrimSpace(h.cfg.ProjectRoot) != "" {
		base = filepath.Join(h.cfg.ProjectRoot, "state")
	} else {
		base = os.TempDir()
	}
	return filepath.Join(base, "browsers", botID)
}

func (h *Hub) botBrowserEnv(bot config.BotConfig) map[string]string {
	env := make(map[string]string)
	if strings.TrimSpace(bot.Env["AGENT_BROWSER_SESSION"]) == "" {
		env["AGENT_BROWSER_SESSION"] = "bot-" + bot.ID
	}
	if bot.EffectiveBrowserMode() == "isolated" && strings.TrimSpace(bot.Env["AGENT_BROWSER_PROFILE"]) == "" {
		dir := h.BrowserProfileDir(bot.ID)
		if err := os.MkdirAll(dir, 0o700); err == nil {
			env["AGENT_BROWSER_PROFILE"] = dir
		}
	}
	if strings.TrimSpace(bot.DesktopTarget) != "" && h.localDeskPool != nil {
		spec := desktop.ParseTarget(bot.DesktopTarget)
		if spec.IsLocalFor(h.HostID()) && spec.IsVirtualSlot() {
			for _, kv := range h.localDeskPool.SlotEnv(spec.VirtualSlot) {
				if k, v, ok := strings.Cut(kv, "="); ok && v != "" {
					if _, exists := bot.Env[k]; !exists {
						env[k] = v
					}
				}
			}
		}
	}
	return env
}

// GetBotBrowserInfo returns browser isolation settings and bound remote target details for node_exec forwarding.
func (h *Hub) GetBotBrowserInfo(botID string) (session string, isolated bool, boundNodeID string, boundSlot string) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return "", false, "", ""
	}
	session = strings.TrimSpace(bot.Env["AGENT_BROWSER_SESSION"])
	if session == "" {
		session = "bot-" + bot.ID
	}
	isolated = bot.EffectiveBrowserMode() == "isolated"
	if strings.TrimSpace(bot.DesktopTarget) != "" {
		spec := desktop.ParseTarget(bot.DesktopTarget)
		if !spec.IsLocalFor(h.HostID()) {
			boundNodeID = spec.NodeID
			boundSlot = spec.VirtualSlot
		}
	}
	return session, isolated, boundNodeID, boundSlot
}

func closeBotBrowserSession(botID string) {
	if strings.TrimSpace(botID) == "" {
		return
	}
	closeBrowserSession("bot-" + botID)
}

func (h *Hub) closeBrowserSession(session string) {
	if h != nil && h.closeBrowserSessionFn != nil {
		h.closeBrowserSessionFn(session)
		return
	}
	closeBrowserSession(session)
}

func closeBrowserSession(session string) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	bin, err := exec.LookPath("agent-browser")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, bin, "--session", session, "close").Run()
}

func newTaskBrowserSession(botID string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("bot-%s-%s", strings.TrimSpace(botID), hex.EncodeToString(b[:]))
}

// ActiveDesktopTaskBot returns the bot ID currently running a computer-use worker on target, if any.
func (h *Hub) ActiveDesktopTaskBot(target string) string {
	selfHostID := h.HostID()
	key := desktop.CanonicalTarget(target, selfHostID)
	spec := desktop.ParseTarget(target)
	h.desktopTaskMu.Lock()
	defer h.desktopTaskMu.Unlock()
	if id := h.activeDesktopTasks[key]; id != "" {
		return id
	}
	if !spec.IsLocalFor(selfHostID) && strings.TrimSpace(target) != "" {
		return h.activeDesktopTasks["_default"]
	}
	return ""
}

// RunDesktopTask executes a multi-step GUI (mode="desktop") or background web/browser
// (mode="browser") goal in an isolated ephemeral computer-use worker using the
// configured lightweight desktop model/harness.
func (h *Hub) RunDesktopTask(ctx context.Context, req DesktopTaskRequest) (*harness.TurnResult, error) {
	botID := strings.TrimSpace(req.BotID)
	if botID == "" {
		return nil, fmt.Errorf("botId is required: %w", ErrBotNotFound)
	}
	if _, ok := h.GetBot(botID); !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return nil, errors.New("goal is required")
	}
	mode, err := NormalizeDesktopTaskMode(req.Mode)
	if err != nil {
		return nil, err
	}
	isBrowserMode := mode == DesktopTaskModeBrowser

	target, err := h.ResolveBotDesktopTarget(botID, req.Target)
	if err != nil {
		return nil, err
	}
	selfHostID := h.HostID()
	spec := desktop.ParseTarget(target)
	isLocalTarget := spec.IsLocalFor(selfHostID)

	var taskEnv map[string]string
	var browserSession string
	var activeTaskID string
	if isBrowserMode {
		browserSession = newTaskBrowserSession(botID)
		taskEnv = map[string]string{
			"AGENT_BROWSER_SESSION": browserSession,
		}
		if isLocalTarget {
			defer func(sess string) {
				go h.closeBrowserSession(sess)
			}(browserSession)
		}
	} else {
		lockKey := desktop.CanonicalTarget(target, selfHostID)
		if !isLocalTarget {
			h.touchActiveDesktopTarget(spec.HostKey())
		}

		h.desktopTaskMu.Lock()
		if holder := h.activeDesktopTasks[lockKey]; holder != "" {
			h.desktopTaskMu.Unlock()
			return nil, fmt.Errorf("%w (%s, held by bot %q)", ErrDesktopTaskBusy, target, holder)
		}
		h.activeDesktopTasks[lockKey] = botID
		h.desktopTaskMu.Unlock()
		if h.desktop != nil {
			h.desktop.BeginAITask(target, botID, h.BotName(botID), "", selfHostID)
		}
		defer func() {
			if h.desktop != nil {
				h.desktop.EndAITask(target, activeTaskID)
			}
			h.desktopTaskMu.Lock()
			if h.activeDesktopTasks[lockKey] == botID {
				delete(h.activeDesktopTasks, lockKey)
			}
			h.desktopTaskMu.Unlock()
		}()

		if isLocalTarget && h.localDeskPool != nil {
			eng, err := h.localDeskPool.ForSlot(spec.VirtualSlot)
			if err != nil {
				return nil, err
			}
			release := eng.AcquireTaskLease()
			defer release()
			if err := eng.PrepareForTask(ctx); err != nil && spec.IsVirtualSlot() {
				return nil, err
			}
			if envs := eng.Env(); len(envs) > 0 {
				taskEnv = make(map[string]string, len(envs))
				for _, kv := range envs {
					if k, v, ok := strings.Cut(kv, "="); ok {
						taskEnv[k] = v
					}
				}
			}
		}
	}

	// Isolate computer-use workers in a clean scratch directory so untrusted web/UI
	// content cannot accidentally read or mutate files in the bot's main workspace.
	cuWorkdir, err := os.MkdirTemp("", "pebble-cu-*")
	if err != nil {
		return nil, fmt.Errorf("create computer-use workdir: %w", err)
	}
	defer func() {
		h.cleanupDesktopWorkdir(activeTaskID, cuWorkdir)
	}()

	deskHarness, deskModel := h.DesktopWorkerSnapshot()
	var lines []string
	if isBrowserMode {
		lines = append(lines,
			"[Computer Use Worker · Browser]",
			fmt.Sprintf("Target: %s", target),
		)
		if browserSession != "" {
			lines = append(lines, fmt.Sprintf("Browser session: %s", browserSession))
		}
		if app := strings.TrimSpace(req.App); app != "" {
			lines = append(lines, fmt.Sprintf("Target app: %s", app))
		}
		lines = append(lines,
			"Tools & Rules:",
			"- Complete this web/browser task using `agent-browser` (locally or via `node_exec` on remote targets). Keep `--session $AGENT_BROWSER_SESSION` if invoking inside a shared-server harness.",
			"- Prefer headless `agent-browser` for background/read-only work, or `agent-browser --auto-connect --pin-tab` when reusing existing logged-in Chromium tabs without stealing focus.",
			"- Save tokens: prefer compact interactive snapshots (`agent-browser snapshot -i -c`) and targeted text extraction (`agent-browser get text|url|title`) over raw HTML dumps or unnecessary screenshots.",
			"- Do not lock or disturb the user's visible desktop. If human login/QR/2FA/CAPTCHA/payment takeover is required, report that clearly so the caller can escalate to a visible `desktop` task.",
			"- Never call `desktop_task` recursively. Only `node_exec`, `node_file`, and `request_takeover` are permitted in this worker.",
			"- Return a concise factual summary of what was found or done.",
			"",
			"Goal:",
			goal,
		)
	} else {
		lines = append(lines,
			"[Computer Use Worker · Desktop]",
			fmt.Sprintf("Target desktop: %s", target),
		)
		if app := strings.TrimSpace(req.App); app != "" {
			lines = append(lines, fmt.Sprintf("Target app: %s", app))
		}
		lines = append(lines,
			"Tools & Rules:",
			"- Operate ONLY on the visible desktop using `agent-desktop` (GUI apps via accessibility-tree `snapshot` + `@ref`) or `agent-browser` (visible browser: `--auto-connect --pin-tab` in attach/auto mode, or `--headed` when isolated/takeover needed; never launch headless browsers). On remote targets, run commands via `node_exec`.",
			"- Save tokens: prefer compact snapshots (`agent-desktop snapshot`, `agent-browser snapshot -i -c`) over full-page HTML or repeated full-resolution screenshots; only take a screenshot when visual layout verification is actually needed.",
			"- Inspect the current UI state before clicking/typing; verify the final state after acting.",
			"- If login/QR/2FA/CAPTCHA/payment confirmation is required, call `request_takeover(reason=...)` and wait for the human to finish.",
			"- Never call `desktop_task` recursively. Only `node_exec`, `node_file`, and `request_takeover` are permitted in this worker.",
			"- Return a concise factual summary of what was done and observed.",
			"",
			"Goal:",
			goal,
		)
	}

	title := firstLineSummary(goal, 80)
	if app := strings.TrimSpace(req.App); app != "" {
		title = app + ": " + title
	} else if isBrowserMode {
		title = "Browser: " + title
	}
	task, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:           botID,
		Kind:            state.TaskKindDesktop,
		Title:           title,
		Prompt:          strings.Join(lines, "\n"),
		DeviceID:        target,
		Workdir:         cuWorkdir,
		Harness:         deskHarness,
		Model:           deskModel,
		PermissionMode:  config.PermissionModeAuto,
		Delivery:        state.TaskDeliverySilent,
		MCPRole:         "computer_use",
		TimeoutSec:      req.TimeoutSec,
		ExtraEnv:        taskEnv,
		ManagedDelivery: true,
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			prefix := "desktop:"
			if isBrowserMode {
				prefix = "browser:"
			}
			tool := prefix + toolName
			h.emitLiveToolStepByBot(botID, tool)
		},
	})
	if err != nil {
		return nil, err
	}
	activeTaskID = task.ID
	if !isBrowserMode && h.desktop != nil {
		h.desktop.BeginAITask(target, botID, h.BotName(botID), task.ID, selfHostID)
	}

	finished, waitErr := h.WaitTask(ctx, task.ID)
	if waitErr != nil {
		_, _ = h.CancelTask(task.ID)
		return &harness.TurnResult{BotID: botID, Provider: task.Harness, Model: task.Model}, waitErr
	}
	res := &harness.TurnResult{
		BotID:      botID,
		SessionID:  finished.RuntimeSessionID,
		Provider:   finished.Harness,
		Model:      finished.Model,
		Text:       finished.Output,
		Tools:      finished.Tools,
		DurationMs: finished.DurationMs,
		Usage: harness.Usage{
			CostUSD:      finished.CostUSD,
			InputTokens:  finished.InputTokens,
			OutputTokens: finished.OutputTokens,
		},
	}
	switch finished.Status {
	case state.TaskStatusCancelled:
		return res, context.Canceled
	case state.TaskStatusFailed:
		return res, errors.New(finished.Error)
	default:
		return res, nil
	}
}

func (h *Hub) cleanupDesktopWorkdir(taskID, dir string) {
	if dir == "" {
		return
	}
	if taskID != "" {
		wait := defaultCUWorkdirCleanupWait
		if override := cuWorkdirCleanupWaitNs.Load(); override > 0 {
			wait = time.Duration(override)
		}
		h.waitTaskRunStopped(taskID, wait)
		h.tasksMu.Lock()
		stillRunning := h.taskRuns[taskID]
		h.tasksMu.Unlock()
		if stillRunning != nil {
			doneCh := stillRunning.done
			cleanup := func() {
				<-doneCh
				_ = os.RemoveAll(dir)
			}
			if !h.GoBackground(cleanup) {
				go cleanup()
			}
			return
		}
	}
	_ = os.RemoveAll(dir)
}
