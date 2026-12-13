package hub

import (
	"context"
	"fmt"
	"os"
	"strings"

	"bot-hub/internal/state"
	"bot-hub/internal/terminal"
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
			h.broadcast(Event{
				Type:    eventType,
				BotID:   botID,
				Payload: info,
			})
		})
	})
	return h.terminals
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

func (h *Hub) CreateTerminal(botID string, req CreateTerminalRequest) (terminal.SessionInfo, error) {
	cwd, err := h.resolveTerminalCwd(botID, req.TaskID, req.Cwd)
	if err != nil {
		return terminal.SessionInfo{}, err
	}
	sess, err := h.Terminals().Create(terminal.CreateOptions{
		BotID:          botID,
		TaskID:         strings.TrimSpace(req.TaskID),
		Title:          strings.TrimSpace(req.Title),
		Target:         strings.TrimSpace(req.Target),
		Cwd:            cwd,
		Cols:           req.Cols,
		Rows:           req.Rows,
		InitialCommand: req.InitialCommand,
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
	cmd := strings.TrimSpace(req.Command)
	if cmd == "" {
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
	return h.CreateTerminal(botID, CreateTerminalRequest{
		TaskID:         req.TaskID,
		Target:         req.Target,
		Cwd:            req.Cwd,
		Cols:           req.Cols,
		Rows:           req.Rows,
		InitialCommand: req.Command,
	})
}

func (h *Hub) HandbackTerminal(ctx context.Context, termID string, req HandbackTerminalRequest) (*HandbackTerminalResult, error) {
	sess, ok := h.Terminals().Get(termID)
	if !ok {
		return nil, terminal.ErrSessionNotFound
	}
	info := sess.Info()
	text, lineCount, truncated := sess.ConsumeHandback(req.Selection, 80, 4096)

	var sb strings.Builder
	fmt.Fprintf(&sb, "[User handed back terminal output from Stage terminal %s (%s, cwd: %s, status: %s)]",
		info.ID, info.Target, info.Cwd, info.Status)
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
	wakePrompt := sb.String()

	res := &HandbackTerminalResult{
		TerminalID: info.ID,
		BotID:      info.BotID,
		TaskID:     info.TaskID,
		LineCount:  lineCount,
		Truncated:  truncated,
	}

	if info.TaskID != "" {
		if _, err := h.SendToTask(ctx, info.TaskID, wakePrompt); err != nil {
			return nil, err
		}
		res.WokeBot = true
		return res, nil
	}

	var sessID string
	var turnNum int
	if h.store != nil {
		if rec, ok := h.store.Get(info.BotID); ok {
			sessID = rec.SessionID
			turnNum = rec.TurnCount
		}
	}
	subtitle := info.Target
	if lineCount > 0 {
		subtitle = fmt.Sprintf("%s · %d lines", info.Target, lineCount)
	}
	h.appendMessage(state.ChatMessage{
		BotID:     info.BotID,
		SessionID: sessID,
		Turn:      turnNum,
		Role:      "stage",
		From:      "terminal:" + info.ID,
		Text:      info.Title,
		Stage: &state.StageRef{
			ID:         "terminal:" + info.ID,
			Kind:       "terminal",
			Title:      info.Title,
			Subtitle:   subtitle,
			Target:     info.Target,
			TerminalID: info.ID,
		},
	})

	if _, err := h.SendAsync(info.BotID, wakePrompt, SendOptions{
		Source: "terminal:" + info.ID,
	}); err != nil {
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
