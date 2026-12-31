package hub

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"bot-hub/internal/terminal"
	"context"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"os"
	"strings"
	"sync"
	"time"
)

type CreateTerminalRequest struct {
	TaskID         string `json:"taskId,omitempty"`
	Title          string `json:"title,omitempty"`
	Target         string `json:"target,omitempty"`
	Cwd            string `json:"cwd,omitempty"`
	Cols           uint16 `json:"cols,omitempty"`
	Rows           uint16 `json:"rows,omitempty"`
	InitialCommand string `json:"command,omitempty"`
}
type RunInTerminalRequest struct {
	TerminalID string `json:"terminalId,omitempty"`
	TaskID     string `json:"taskId,omitempty"`
	Target     string `json:"target,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
	Cols       uint16 `json:"cols,omitempty"`
	Rows       uint16 `json:"rows,omitempty"`
	Command    string `json:"command"`
}
type HandbackTerminalRequest struct {
	Selection string `json:"selection,omitempty"`
	Note      string `json:"note,omitempty"`
}
type HandbackTerminalResult struct {
	TerminalID string `json:"terminalId"`
	BotID      string `json:"botId"`
	TaskID     string `json:"taskId,omitempty"`
	LineCount  int    `json:"lineCount"`
	Truncated  bool   `json:"truncated,omitempty"`
	WokeBot    bool   `json:"wokeBot"`
}

func (h *Hub) Terminals() *terminal.Manager {
	h.terminalsOnce.Do(func() {
		h.terminals = terminal.NewManager(func(eventType, botID string, info terminal.SessionInfo) {
			h.broadcast(Event{Type: eventType, BotID: botID, Payload: info})
		})
	})
	return h.terminals
}
func (h *Hub) CleanupTerminalsForOfflineHost(hostID string) int {
	if h == nil || h.terminals == nil || strings.TrimSpace(hostID) == "" {
		return 0
	}
	disconnected, closed := h.terminals.CleanupOfflineHost(hostID)
	return len(disconnected) + len(closed)
}
func (h *Hub) resolveTerminalCwd(botID, taskID, requested string) (string, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return "", ErrBotNotFound
	}
	if cwd := strings.TrimSpace(requested); cwd != "" {
		if st, err := os.Stat(cwd); err == nil && st.IsDir() {
			return cwd, nil
		}
	}
	if tid := strings.TrimSpace(taskID); tid != "" {
		if task, err := h.GetTask(tid); err == nil && task != nil && task.BotID == botID {
			if wt := strings.TrimSpace(task.WorktreePath); wt != "" {
				if st, err := os.Stat(wt); err == nil && st.IsDir() {
					return wt, nil
				}
			}
		}
	}
	if ws := strings.TrimSpace(bot.Workspace); ws != "" {
		if st, err := os.Stat(ws); err == nil && st.IsDir() {
			return ws, nil
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home, nil
	}
	return "", nil
}
func (h *Hub) SetRemoteTerminalHook(fn func(ctx context.Context, botID string, req CreateTerminalRequest) (*terminal.OpenResult, error)) {
	if h == nil {
		return
	}
	h.remoteTerminalMu.Lock()
	h.remoteTerminalHook = fn
	h.remoteTerminalMu.Unlock()
}
func (h *Hub) isLocalTerminalTarget(raw string) bool {
	t := strings.TrimSpace(raw)
	if t == "" || strings.EqualFold(t, "local") {
		return true
	}
	if selfID := strings.TrimSpace(h.HostID()); selfID != "" {
		if strings.EqualFold(t, selfID) || strings.EqualFold(t, "host:"+selfID) {
			return true
		}
	}
	if nodeID := strings.TrimSpace(h.NodeSettings().ID); nodeID != "" {
		if strings.EqualFold(t, nodeID) || strings.EqualFold(t, "host:"+nodeID) {
			return true
		}
	}
	if mn := h.MeshNode(); mn != nil {
		if parsed, err := mesh.ParsePeerID(t); err == nil && parsed == mn.PeerID() {
			return true
		}
	}
	return false
}
func (h *Hub) localTerminalHostName() string {
	if h != nil {
		if name := strings.TrimSpace(h.NodeSettings().Name); name != "" {
			return name
		}
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	if id := strings.TrimSpace(h.HostID()); id != "" {
		return id
	}
	return ""
}

type meshSSHBackend struct {
	client    *mesh.SSHClient
	shell     *mesh.ShellSession
	closeOnce sync.Once
}

func (b *meshSSHBackend) Read(p []byte) (int, error)     { return b.shell.Stdout().Read(p) }
func (b *meshSSHBackend) Write(p []byte) (int, error)    { return b.shell.Stdin().Write(p) }
func (b *meshSSHBackend) Resize(cols, rows uint16) error { return b.shell.Resize(int(cols), int(rows)) }
func (b *meshSSHBackend) Wait() (int, error) {
	err := b.shell.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), err
	}
	return 0, terminal.NewDisconnectError("host_offline", err)
}
func (b *meshSSHBackend) Close() error {
	var err error
	b.closeOnce.Do(func() {
		if b.shell != nil {
			err = b.shell.Close()
		}
		if b.client != nil {
			if cerr := b.client.Close(); err == nil {
				err = cerr
			}
		}
	})
	return err
}
func (h *Hub) openMeshSSHTerminal(ctx context.Context, target string, opts terminal.CreateOptions) (*terminal.OpenResult, error) {
	mn := h.MeshNode()
	if mn == nil {
		return nil, fmt.Errorf("terminal target %q is not reachable: mesh is not running", target)
	}
	peerID, ok := h.ResolveDeviceMeshPeer(target)
	if !ok || peerID.IsZero() {
		return nil, fmt.Errorf("terminal target %q is not available", target)
	}
	if h.isMeshPeerRevoked(peerID) {
		return nil, fmt.Errorf("terminal target %q is revoked", target)
	}
	client, err := mesh.DialSSH(ctx, mn, peerID, mesh.SSHDialOptions{User: "pebble", Workspace: strings.TrimSpace(opts.Cwd), Timeout: 15 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("connect terminal to %s: %w", target, err)
	}
	shell, err := client.OpenShell(ctx, mesh.ShellOptions{Term: "xterm-256color", Width: int(opts.Cols), Height: int(opts.Rows), PTY: true})
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("open remote shell on %s: %w", target, err)
	}
	targetName, cleanID := target, strings.TrimPrefix(strings.TrimPrefix(target, "host:"), "node:")
	if h.nodes != nil {
		if info, found := h.nodes.Get(cleanID); found && strings.TrimSpace(info.Name) != "" {
			targetName = strings.TrimSpace(info.Name)
		}
	}
	return &terminal.OpenResult{Backend: &meshSSHBackend{client: client, shell: shell}, Target: target, TargetName: targetName, Cwd: strings.TrimSpace(opts.Cwd), Shell: "mesh-ssh", Title: targetName}, nil
}
func (h *Hub) CreateTerminal(botID string, req CreateTerminalRequest) (terminal.SessionInfo, error) {
	target := strings.TrimSpace(req.Target)
	if h.isLocalTerminalTarget(target) {
		cwd, err := h.resolveTerminalCwd(botID, req.TaskID, req.Cwd)
		if err != nil {
			return terminal.SessionInfo{}, err
		}
		canonicalTarget := "local"
		if selfID := strings.TrimSpace(h.HostID()); selfID != "" {
			canonicalTarget = "host:" + selfID
		}
		var hubURL, cfgPath string
		if cfg := h.Config(); cfg != nil {
			hubURL = strings.TrimRight(strings.TrimSpace(cfg.HTTP.BaseURL()), "/")
			cfgPath = strings.TrimSpace(cfg.ConfigPath)
		}
		sess, err := h.Terminals().Create(terminal.CreateOptions{BotID: botID, TaskID: strings.TrimSpace(req.TaskID), Title: strings.TrimSpace(req.Title), Target: canonicalTarget, TargetName: h.localTerminalHostName(), Cwd: cwd, HubURL: hubURL, ConfigPath: cfgPath, Cols: req.Cols, Rows: req.Rows, InitialCommand: req.InitialCommand})
		if err != nil {
			return terminal.SessionInfo{}, err
		}
		return sess.Info(), nil
	}
	if _, ok := h.GetBot(botID); !ok {
		return terminal.SessionInfo{}, ErrBotNotFound
	}
	h.remoteTerminalMu.RLock()
	hook := h.remoteTerminalHook
	h.remoteTerminalMu.RUnlock()
	sess, err := h.Terminals().Create(terminal.CreateOptions{
		BotID: botID, TaskID: strings.TrimSpace(req.TaskID), Title: strings.TrimSpace(req.Title), Target: target, Cwd: strings.TrimSpace(req.Cwd), Cols: req.Cols, Rows: req.Rows, InitialCommand: req.InitialCommand,
		RemoteOpener: func(ctx context.Context, opts terminal.CreateOptions) (*terminal.OpenResult, error) {
			var hookErr error
			if hook != nil {
				res, err := hook(ctx, botID, req)
				if err == nil && res != nil && res.Backend != nil {
					return res, nil
				}
				hookErr = err
			}
			if h.HasRemoteMeshPeer(target) {
				res, err := h.openMeshSSHTerminal(ctx, target, opts)
				if err == nil {
					return res, nil
				}
				if hookErr != nil {
					return nil, hookErr
				}
				return nil, err
			}
			if hookErr != nil {
				return nil, hookErr
			}
			return nil, fmt.Errorf("terminal target %q is not available", target)
		},
	})
	if err != nil {
		return terminal.SessionInfo{}, err
	}
	return sess.Info(), nil
}
func (h *Hub) RunCommandInTerminal(botID string, req RunInTerminalRequest) (terminal.SessionInfo, error) {
	if _, ok := h.GetBot(botID); !ok {
		return terminal.SessionInfo{}, ErrBotNotFound
	}
	if cmd := strings.TrimSpace(req.Command); cmd == "" {
		return terminal.SessionInfo{}, fmt.Errorf("command is required")
	}
	mgr := h.Terminals()
	if tid := strings.TrimSpace(req.TerminalID); tid != "" {
		if sess, ok := mgr.Get(tid); ok && sess.BotID() == botID && sess.IsRunning() {
			if err := sess.ExecCommand(req.Command); err != nil {
				return terminal.SessionInfo{}, err
			}
			return sess.Info(), nil
		}
	}
	if sess, ok := mgr.FindReusable(botID, req.TaskID, req.Target); ok {
		if err := sess.ExecCommand(req.Command); err != nil {
			return terminal.SessionInfo{}, err
		}
		return sess.Info(), nil
	}
	return h.CreateTerminal(botID, CreateTerminalRequest{TaskID: req.TaskID, Target: req.Target, Cwd: req.Cwd, Cols: req.Cols, Rows: req.Rows, InitialCommand: req.Command})
}
func (h *Hub) HandbackTerminal(ctx context.Context, termID string, req HandbackTerminalRequest) (*HandbackTerminalResult, error) {
	sess, ok := h.Terminals().Get(termID)
	if !ok {
		return nil, terminal.ErrSessionNotFound
	}
	info := sess.Info()
	text, lineCount, truncated := sess.ConsumeHandback(req.Selection, 80, 4096)
	var sb strings.Builder
	fmt.Fprintf(&sb, "[User handed back terminal output from Stage terminal %s (%s, cwd: %s, status: %s)]", info.ID, info.Target, info.Cwd, info.Status)
	if note := strings.TrimSpace(req.Note); note != "" {
		sb.WriteString("\nUser note: ")
		sb.WriteString(note)
	}
	if text != "" {
		sb.WriteString("\n```text\n")
		sb.WriteString(text)
		sb.WriteString("\n```")
		if truncated {
			fmt.Fprintf(&sb, "\n[output truncated; inspect full tail via `pebble terminal read %s`]", info.ID)
		}
	} else {
		sb.WriteString("\n(no visible terminal output captured)")
	}
	wakePrompt, res := sb.String(), &HandbackTerminalResult{TerminalID: info.ID, BotID: info.BotID, TaskID: info.TaskID, LineCount: lineCount, Truncated: truncated}
	if info.TaskID != "" {
		if _, err := h.SendToTask(ctx, info.TaskID, wakePrompt); err != nil {
			return nil, err
		}
		res.WokeBot = true
		return res, nil
	}
	sessID, turnNum := h.currentMessageTurnContext(info.BotID)
	subtitle := info.Target
	if lineCount > 0 {
		subtitle = fmt.Sprintf("%s · %d lines", info.Target, lineCount)
	}
	h.appendBoundaryMessageAndCheckpoint(info.BotID, state.ChatMessage{BotID: info.BotID, SessionID: sessID, Turn: turnNum, Role: "stage", From: "terminal:" + info.ID, Text: info.Title, Stage: &state.StageRef{ID: "terminal:" + info.ID, Kind: "terminal", Title: info.Title, Subtitle: subtitle, Target: info.Target, TerminalID: info.ID}})
	if _, err := h.SendAsync(info.BotID, wakePrompt, SendOptions{Source: "terminal:" + info.ID}); err != nil {
		return nil, err
	}
	res.WokeBot = true
	return res, nil
}
func (h *Hub) peekTerminalContext(botID, taskID string) (string, map[string]int64) {
	if h == nil || h.terminals == nil {
		return "", nil
	}
	return h.terminals.PeekDeltas(botID, taskID, 4096)
}
func (h *Hub) commitTerminalContext(cursors map[string]int64) {
	if h == nil || h.terminals == nil || len(cursors) == 0 {
		return
	}
	h.terminals.CommitDeltas(cursors)
}
