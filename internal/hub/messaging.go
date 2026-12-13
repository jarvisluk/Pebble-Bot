package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type SendOptions struct {
	Source    string
	FromBotID string
	Hop       int
	MediaIDs  []string
	Stage     *state.StageRef
	OnText    func(chunk string)
	OnToolUse func(toolName string)

	autoCompact bool
	displayText string
}

func isInternalSystemWakeupSource(opts SendOptions) bool {
	if opts.FromBotID != "" {
		return false
	}
	if opts.autoCompact {
		return true
	}
	src := strings.TrimSpace(opts.Source)
	return src == "ripple" || strings.HasPrefix(src, "ripple:") ||
		src == "task" || strings.HasPrefix(src, "task:") ||
		src == "routine" || strings.HasPrefix(src, "routine:") ||
		src == "system" || strings.HasPrefix(src, "system:") ||
		src == "card" || strings.HasPrefix(src, "card:") ||
		src == "terminal" || strings.HasPrefix(src, "terminal:")
}

var askCmdRe = regexp.MustCompile(`(?s)^/ask\s+([a-zA-Z0-9_-]+)\s+(.+)$`)

var rippleCmdRe = regexp.MustCompile(`(?s)^/ripple(?:\s+(.+))?$`)

var mentionBotRe = regexp.MustCompile(`(?s)^@([A-Za-z0-9_.-]+)\s+(.+)$`)

type callerTaskIDCtxKey struct{}

type callerBotIDCtxKey struct{}

func WithCallerTaskID(ctx context.Context, taskID string) context.Context {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ctx
	}
	return context.WithValue(ctx, callerTaskIDCtxKey{}, taskID)
}

func callerTaskIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(callerTaskIDCtxKey{}).(string)
	return strings.TrimSpace(v)
}

func WithCallerBotID(ctx context.Context, botID string) context.Context {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return ctx
	}
	return context.WithValue(ctx, callerBotIDCtxKey{}, botID)
}

func callerBotIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(callerBotIDCtxKey{}).(string)
	return strings.TrimSpace(v)
}

func (h *Hub) recordTaskHop(botID, taskID string, hop int) {
	botID = strings.TrimSpace(botID)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.hopsMu.Lock()
	if h.taskHops == nil {
		h.taskHops = make(map[string]int)
	}
	h.taskHops[taskID] = hop
	if botID != "" {
		if h.botTaskHops == nil {
			h.botTaskHops = make(map[string]map[string]int)
		}
		if h.botTaskHops[botID] == nil {
			h.botTaskHops[botID] = make(map[string]int)
		}
		h.botTaskHops[botID][taskID] = hop
	}
	h.hopsMu.Unlock()
}

func (h *Hub) clearTaskHop(botID, taskID string) {
	botID = strings.TrimSpace(botID)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return
	}
	h.hopsMu.Lock()
	delete(h.taskHops, taskID)
	if botID != "" {
		if m := h.botTaskHops[botID]; m != nil {
			delete(m, taskID)
			if len(m) == 0 {
				delete(h.botTaskHops, botID)
			}
		}
	}
	h.hopsMu.Unlock()
}

func (h *Hub) effectiveCallerHop(fromBotID, callerTaskID string, suppliedHop int) int {
	hop := suppliedHop
	fromBotID = strings.TrimSpace(fromBotID)
	callerTaskID = strings.TrimSpace(callerTaskID)
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	if callerTaskID != "" {
		if th, ok := h.taskHops[callerTaskID]; ok && th > hop {
			hop = th
		}
	}
	if fromBotID != "" {
		if active, ok := h.hops[fromBotID]; ok && active > hop {
			hop = active
		}
		if callerTaskID == "" {
			for _, th := range h.botTaskHops[fromBotID] {
				if th > hop {
					hop = th
				}
			}
		}
	}
	return hop
}

func (h *Hub) enterSyncCall(fromBotID, toBotID string) error {
	fromBotID = strings.TrimSpace(fromBotID)
	toBotID = strings.TrimSpace(toBotID)
	if fromBotID == "" || toBotID == "" {
		return nil
	}
	h.hopsMu.Lock()
	defer h.hopsMu.Unlock()
	visited := map[string]bool{toBotID: true}
	queue := []string{toBotID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for next, cnt := range h.activeSyncCalls[cur] {
			if cnt <= 0 {
				continue
			}
			if next == fromBotID {
				return fmt.Errorf("synchronous bot-to-bot cycle detected (%s <-> %s); use async=true to avoid deadlock", fromBotID, toBotID)
			}
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	if h.activeSyncCalls == nil {
		h.activeSyncCalls = make(map[string]map[string]int)
	}
	if h.activeSyncCalls[fromBotID] == nil {
		h.activeSyncCalls[fromBotID] = make(map[string]int)
	}
	h.activeSyncCalls[fromBotID][toBotID]++
	return nil
}

func (h *Hub) leaveSyncCall(fromBotID, toBotID string) {
	fromBotID = strings.TrimSpace(fromBotID)
	toBotID = strings.TrimSpace(toBotID)
	if fromBotID == "" || toBotID == "" {
		return
	}
	h.hopsMu.Lock()
	if m := h.activeSyncCalls[fromBotID]; m != nil {
		m[toBotID]--
		if m[toBotID] <= 0 {
			delete(m, toBotID)
		}
		if len(m) == 0 {
			delete(h.activeSyncCalls, fromBotID)
		}
	}
	h.hopsMu.Unlock()
}

func (h *Hub) appendMessage(msg state.ChatMessage) state.ChatMessage {
	if strings.TrimSpace(msg.OriginHost) == "" {
		msg.OriginHost = h.HostID()
	}
	var (
		saved state.ChatMessage
		err   error
	)
	if h.store != nil {
		saved, err = h.store.AppendMessage(msg)
		if err == nil {
			h.onSessionMessageAppended(saved)
			if bridge := h.EventLogBridge(); bridge != nil {
				evCtx, evCancel := context.WithTimeout(context.Background(), 2*time.Second)
				_, _ = bridge.RecordMessage(evCtx, saved)
				if len(saved.Media) > 0 {
					if mediaDir := h.MediaDir(); mediaDir != "" {
						for _, m := range saved.Media {
							_, _, _ = bridge.RecordMediaBlob(evCtx, mediaDir, m)
						}
					}
				}
				evCancel()
			}
		}
	} else if h.messages != nil {
		saved, err = h.messages.Append(msg)
	} else {
		return msg
	}
	if err != nil {
		return msg
	}
	h.broadcast(Event{
		Type:    "message",
		BotID:   saved.BotID,
		Payload: saved,
	})
	return saved
}

func (h *Hub) updateMessageMeta(msgID string, tools []string, durationMs int64, costUSD float64, inTok, outTok int, cacheToks ...int) {
	if msgID == "" || h.store == nil {
		return
	}
	updated, ok, err := h.store.UpdateMessageMeta(msgID, tools, durationMs, costUSD, inTok, outTok, cacheToks...)
	if err != nil || !ok {
		return
	}
	h.broadcast(Event{
		Type:    "message_updated",
		BotID:   updated.BotID,
		Payload: updated,
	})
}

func (h *Hub) updateMessageTurnMeta(msgID string, meta state.MessageTurnMeta) {
	if msgID == "" || h.store == nil {
		return
	}
	updated, ok, err := h.store.UpdateMessageTurnMeta(msgID, meta)
	if err != nil || !ok {
		return
	}
	h.broadcast(Event{
		Type:    "message_updated",
		BotID:   updated.BotID,
		Payload: updated,
	})
}

func (h *Hub) appendInternalMessage(msg state.ChatMessage) state.ChatMessage {
	msg.Role = "internal"
	if h.store != nil {
		if saved, err := h.store.AppendMessage(msg); err == nil {
			return saved
		}
		return msg
	}
	if h.messages != nil {
		if saved, err := h.messages.Append(msg); err == nil {
			return saved
		}
	}
	return msg
}

func (h *Hub) CollabMessages(botID, peerID string, limit int) ([]state.ChatMessage, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found", botID)
	}
	if strings.TrimSpace(peerID) == "" {
		return nil, fmt.Errorf("peerId is required")
	}
	if h.store != nil {
		return h.store.ListCollabMessages(botID, peerID, limit)
	}
	if h.messages == nil {
		return []state.ChatMessage{}, nil
	}
	return h.messages.ListCollab(botID, peerID, limit)
}

func (h *Hub) SendOutboundMessage(botID, text string, images []OutboundImage, files ...OutboundFile) (state.ChatMessage, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return state.ChatMessage{}, fmt.Errorf("bot %q not found", botID)
	}

	if strings.TrimSpace(text) == "" && len(images) == 0 && len(files) == 0 {
		return state.ChatMessage{}, fmt.Errorf("text, images, or files is required")
	}

	var media []state.MessageMedia
	for _, img := range images {
		m, err := h.SaveOutboundImage(laneBot.Workspace, img)
		if err != nil {
			return state.ChatMessage{}, err
		}
		media = append(media, m)
	}
	for _, f := range files {
		m, err := h.SaveOutboundFile(laneBot.Workspace, f)
		if err != nil {
			return state.ChatMessage{}, err
		}
		media = append(media, m)
	}

	lane.turnMu.Lock()
	sessID := lane.activeSessionID
	turn := lane.activeTurn
	lane.turnMu.Unlock()

	if sessID == "" && h.store != nil {
		if sess, err := h.store.EnsureActiveSession(botID, laneBot.Harness, laneBot.Model); err == nil {
			h.onActiveSessionEnsured(botID, sess, laneBot.Harness, laneBot.Model)
			sessID = sess.ID
			turn = sess.TurnCount
		}
	}

	saved := h.appendMessage(state.ChatMessage{
		BotID:     botID,
		SessionID: sessID,
		Turn:      turn,
		Role:      "assistant",
		From:      "bot:" + botID,
		Text:      text,
		Media:     media,
	})
	lane.turnMu.Lock()
	lane.turnLastMsgID = saved.ID
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		lane.turnSentTexts = append(lane.turnSentTexts, trimmed)
	}
	lane.turnMu.Unlock()
	lane.turnSentCount.Add(1)
	return saved, nil
}

func (h *Hub) Messages(botID string, limit int) ([]state.ChatMessage, error) {
	h.lanesMu.RLock()
	_, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found", botID)
	}
	if h.store != nil {
		return h.store.ListMessages(botID, limit)
	}
	if h.messages == nil {
		return []state.ChatMessage{}, nil
	}
	return h.messages.List(botID, limit)
}

func (h *Hub) handleInstantInput(botID, input string, opts SendOptions) (*harness.TurnResult, bool, error) {
	if input == "" && len(opts.MediaIDs) == 0 {
		rec, _ := h.store.Get(botID)
		return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID}, true, nil
	}

	switch input {
	case "/status":
		sts, err := h.Status(botID)
		if err != nil {
			return nil, true, err
		}
		st := sts[0]
		sessID := "(not started yet)"
		turns := 0
		cost := 0.0
		if st.Session != nil {
			sessID = st.Session.SessionID
			turns = st.Session.TurnCount
			cost = st.Session.TotalCostUSD
		}
		stateStr := "idle"
		if st.Busy {
			stateStr = "busy"
		}
		modelStr := st.Model
		if modelStr == "" {
			modelStr = "(opencode default)"
		}
		projLine := ""
		if st.ProjectTarget != "" {
			projLine = fmt.Sprintf("\nProject: %s", st.ProjectTarget)
		}
		text := fmt.Sprintf(
			"Bot: %s (%s)\nWorkspace: %s%s\nModel: %s\nSession: %s\nTurns: %d | Cost: $%.4f\nQueue: %s (pending: %d)",
			st.Name, st.ID, st.Workspace, projLine, modelStr, sessID, turns, cost, stateStr, st.Queued,
		)
		return &harness.TurnResult{BotID: botID, SessionID: sessID, Text: text}, true, nil

	case "/reset":
		prev, existed, err := h.ResetSession(botID)
		if err != nil {
			return nil, true, err
		}
		text := "No active session to reset."
		if existed {
			text = fmt.Sprintf("Session reset (previous: %s). Workspace & memory/ are preserved.", prev.SessionID)
		}
		return &harness.TurnResult{BotID: botID, Text: text}, true, nil

	case "/bots":
		sts, _ := h.Status("")
		var lines []string
		for _, st := range sts {
			tag := "new"
			if st.Session != nil {
				tag = fmt.Sprintf("turns=%d", st.Session.TurnCount)
			}
			desc := st.Description
			if desc == "" {
				desc = "no description"
			}
			lines = append(lines, fmt.Sprintf("- %s (%s): %s [%s]", st.ID, st.Name, desc, tag))
		}
		rec, _ := h.store.Get(botID)
		return &harness.TurnResult{
			BotID:     botID,
			SessionID: rec.SessionID,
			Text:      strings.Join(lines, "\n"),
		}, true, nil
	}

	if input == "/mode" || strings.HasPrefix(input, "/mode ") || strings.HasPrefix(input, "/mode\t") {
		arg := strings.TrimSpace(strings.TrimPrefix(input, "/mode"))
		bot, ok := h.GetBot(botID)
		if !ok {
			return nil, true, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		runner, err := h.registry.Get(bot.Harness)
		if err != nil {
			return nil, true, err
		}
		caps := harness.CapabilitiesOf(runner)
		rec, _ := h.store.Get(botID)
		if arg == "" {
			text := fmt.Sprintf("Current permission mode: %s\nAvailable modes: %s", bot.EffectivePermissionMode(), strings.Join(caps.Modes, ", "))
			return &harness.TurnResult{BotID: botID, SessionID: rec.SessionID, Text: text}, true, nil
		}
		norm, err := config.NormalizePermissionMode(arg)
		if err != nil || norm == "" {
			return nil, true, fmt.Errorf("invalid permission mode %q (available: %s)", arg, strings.Join(caps.Modes, ", "))
		}
		st, err := h.UpdateBot(botID, BotUpdate{PermissionMode: &norm})
		if err != nil {
			return nil, true, err
		}
		return &harness.TurnResult{
			BotID:     botID,
			SessionID: rec.SessionID,
			Text:      fmt.Sprintf("Switched %s permission mode to %s.", st.Name, st.PermissionMode),
		}, true, nil
	}

	if input == "/project" || strings.HasPrefix(input, "/project ") || strings.HasPrefix(input, "/project\t") {
		arg := strings.TrimSpace(strings.TrimPrefix(input, "/project"))
		bot, ok := h.GetBot(botID)
		if !ok {
			return nil, true, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
		}
		rec, _ := h.store.Get(botID)
		if arg == "" {
			cur := bot.ProjectTarget
			if cur == "" {
				cur = "(none)"
			}
			var lines []string
			lines = append(lines, fmt.Sprintf("Focused project: %s", cur))
			projs, _ := h.ListProjects(context.Background())
			if len(projs) == 0 {
				lines = append(lines, "Registered projects: (none)")
			} else {
				lines = append(lines, "Registered projects:")
				for _, pv := range projs {
					var mountDescs []string
					for _, m := range pv.Mounts {
						stateLabel := "offline"
						if m.Online {
							stateLabel = "online"
						}
						mountDescs = append(mountDescs, fmt.Sprintf("%s (%s)", m.NodeID, stateLabel))
					}
					if len(mountDescs) > 0 {
						lines = append(lines, fmt.Sprintf("- %s: %s", pv.Config.ID, strings.Join(mountDescs, ", ")))
					} else {
						lines = append(lines, fmt.Sprintf("- %s (no mounts)", pv.Config.ID))
					}
				}
			}
			lines = append(lines, "Usage: /project <projectId>[@<nodeId>] | /project off")
			return &harness.TurnResult{
				BotID:     botID,
				SessionID: rec.SessionID,
				Text:      strings.Join(lines, "\n"),
			}, true, nil
		}
		if strings.EqualFold(arg, "off") || strings.EqualFold(arg, "clear") || strings.EqualFold(arg, "none") {
			empty := ""
			st, err := h.UpdateBot(botID, BotUpdate{ProjectTarget: &empty})
			if err != nil {
				return nil, true, err
			}
			return &harness.TurnResult{
				BotID:     botID,
				SessionID: rec.SessionID,
				Text:      fmt.Sprintf("Cleared focused project for %s.", st.Name),
			}, true, nil
		}
		fields := strings.Fields(arg)
		targetExpr := arg
		if len(fields) == 2 && !strings.Contains(fields[0], "@") {
			targetExpr = fields[0] + "@" + fields[1]
		} else if len(fields) > 2 {
			return nil, true, errors.New("usage: /project <projectId>[@<nodeId>] | /project off")
		}
		norm, err := config.NormalizeProjectTarget(targetExpr)
		if err != nil {
			return nil, true, err
		}
		projID, nodeID := config.ParseProjectTarget(norm)
		if !h.ProjectExists(projID) {
			cfgs := h.snapshotProjectConfigs()
			if len(cfgs) == 0 {
				return nil, true, fmt.Errorf("project %q not found (no projects registered)", projID)
			}
			ids := make([]string, 0, len(cfgs))
			for _, c := range cfgs {
				ids = append(ids, c.ID)
			}
			return nil, true, fmt.Errorf("project %q not found (available: %s)", projID, strings.Join(ids, ", "))
		}
		if nodeID != "" && !h.isLocalNodeTarget(nodeID) {
			knownNode := false
			if h.nodes != nil {
				if _, found := h.nodes.Get(nodeID); found {
					knownNode = true
				}
			}
			if !knownNode && !h.knownProjectNodes(projID)[nodeID] {
				return nil, true, fmt.Errorf("node %q is not known for project %q", nodeID, projID)
			}
		}
		st, err := h.UpdateBot(botID, BotUpdate{ProjectTarget: &norm})
		if err != nil {
			return nil, true, err
		}
		return &harness.TurnResult{
			BotID:     botID,
			SessionID: rec.SessionID,
			Text:      fmt.Sprintf("Focused %s on project %s. Project rules and context will be injected on the next turn.", st.Name, st.ProjectTarget),
		}, true, nil
	}

	if input == "/ripple" {
		var sessID string
		if h.store != nil {
			if rec, ok := h.store.Get(botID); ok {
				sessID = rec.SessionID
			}
		}
		return &harness.TurnResult{
			BotID:     botID,
			SessionID: sessID,
			Text:      h.formatBotRipplesStatus(botID),
		}, true, nil
	}

	return nil, false, nil
}

func (h *Hub) validateMessageBotTarget(fromBotID, toBotID string, hop int) error {
	if fromBotID == toBotID {
		return fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	hop = h.effectiveCallerHop(fromBotID, "", hop)
	if hop >= MaxBotHopDepth {
		return fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return fmt.Errorf("target bot %q not found: %w", toBotID, ErrBotNotFound)
	}
	return nil
}

func (h *Hub) HandleInput(ctx context.Context, botID, rawInput string, opts SendOptions) (*harness.TurnResult, error) {
	input := strings.TrimSpace(rawInput)
	if res, handled, err := h.handleInstantInput(botID, input, opts); handled {
		return res, err
	}

	if m := rippleCmdRe.FindStringSubmatch(input); len(m) == 2 && strings.TrimSpace(m[1]) != "" {
		goal := strings.TrimSpace(m[1])
		r, err := h.CreateRipple(ctx, RippleCreateRequest{
			BotID: botID,
			Goal:  goal,
		})
		if err != nil {
			return nil, err
		}
		sendOpts := opts
		sendOpts.displayText = input
		return h.Send(ctx, botID, buildCoordinatorDirectivePrompt(*r, goal), sendOpts)
	}

	if m := askCmdRe.FindStringSubmatch(input); len(m) == 3 {
		targetID := m[1]
		forwarded := m[2]
		res, err := h.MessageBot(ctx, botID, targetID, forwarded, opts.Hop)
		if err != nil {
			return nil, err
		}
		res.Text = fmt.Sprintf("[%s]\n%s", targetID, res.Text)
		return res, nil
	}

	if m := mentionBotRe.FindStringSubmatch(input); len(m) == 3 {
		targetID := m[1]
		forwarded := m[2]
		if targetID != botID {
			if _, exists := h.GetBot(targetID); exists {
				res, err := h.MessageBot(ctx, botID, targetID, forwarded, opts.Hop)
				if err != nil {
					return nil, err
				}
				res.Text = fmt.Sprintf("[%s]\n%s", targetID, res.Text)
				return res, nil
			}
		}
		if member, ok := h.findActiveRippleMember(botID, targetID); ok {
			if _, err := h.SendToTask(ctx, member.ID, forwarded); err != nil {
				return nil, err
			}
			rec, _ := h.store.Get(botID)
			return &harness.TurnResult{
				BotID:     botID,
				SessionID: rec.SessionID,
				Text:      fmt.Sprintf("Sent directly to @%s (%s).", member.Alias, member.ID),
			}, nil
		}
	}

	return h.Send(ctx, botID, input, opts)
}

func (h *Hub) HandleInputAsync(botID, rawInput string, opts SendOptions) (*harness.TurnResult, string, bool, error) {
	input := strings.TrimSpace(rawInput)
	if res, handled, err := h.handleInstantInput(botID, input, opts); handled {
		return res, "", false, err
	}

	dispatchAsk := func(targetID, forwarded string) error {
		if err := h.validateMessageBotTarget(botID, targetID, opts.Hop); err != nil {
			return err
		}
		if !h.tryAddBG() {
			return ErrHubClosed
		}
		go func() {
			defer h.bgWG.Done()
			if _, err := h.MessageBot(h.TurnContext(), botID, targetID, forwarded, opts.Hop); err != nil && !errors.Is(err, context.Canceled) {
				if _, ok := h.GetBot(botID); ok {
					var sessID string
					var turnNum int
					if h.store != nil {
						if rec, ok := h.store.Get(botID); ok {
							sessID = rec.ID
							turnNum = rec.TurnCount + 1
						}
					}
					h.appendMessage(state.ChatMessage{
						BotID:     botID,
						SessionID: sessID,
						Turn:      turnNum,
						Role:      "system",
						From:      "error",
						Text:      fmt.Sprintf("Execution failed: %v", err),
					})
				}
			}
		}()
		return nil
	}

	if m := rippleCmdRe.FindStringSubmatch(input); len(m) == 2 && strings.TrimSpace(m[1]) != "" {
		goal := strings.TrimSpace(m[1])
		r, err := h.CreateRipple(h.TurnContext(), RippleCreateRequest{
			BotID: botID,
			Goal:  goal,
		})
		if err != nil {
			return nil, "", false, err
		}
		sendOpts := opts
		sendOpts.displayText = input
		msgID, err := h.SendAsync(botID, buildCoordinatorDirectivePrompt(*r, goal), sendOpts)
		if err != nil {
			return nil, "", false, err
		}
		return nil, msgID, true, nil
	}

	if m := askCmdRe.FindStringSubmatch(input); len(m) == 3 {
		if err := dispatchAsk(m[1], m[2]); err != nil {
			return nil, "", false, err
		}
		return nil, "", true, nil
	}

	if m := mentionBotRe.FindStringSubmatch(input); len(m) == 3 {
		targetID := m[1]
		forwarded := m[2]
		if targetID != botID {
			if _, exists := h.GetBot(targetID); exists {
				if err := dispatchAsk(targetID, forwarded); err != nil {
					return nil, "", false, err
				}
				return nil, "", true, nil
			}
		}
		if member, ok := h.findActiveRippleMember(botID, targetID); ok {
			if _, err := h.SendToTask(h.TurnContext(), member.ID, forwarded); err != nil {
				return nil, "", false, err
			}
			rec, _ := h.store.Get(botID)
			return &harness.TurnResult{
				BotID:     botID,
				SessionID: rec.SessionID,
				Text:      fmt.Sprintf("Sent directly to @%s (%s).", member.Alias, member.ID),
			}, "", false, nil
		}
	}

	msgID, err := h.SendAsync(botID, input, opts)
	if err != nil {
		return nil, "", false, err
	}
	return nil, msgID, true, nil
}

func (h *Hub) MessageBot(ctx context.Context, fromBotID, toBotID, message string, hop int) (*harness.TurnResult, error) {
	if fromBotID == toBotID {
		return nil, fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	hop = h.effectiveCallerHop(fromBotID, callerTaskIDFromContext(ctx), hop)
	if hop >= MaxBotHopDepth {
		return nil, fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return nil, fmt.Errorf("target bot %q not found", toBotID)
	}
	if err := h.enterSyncCall(fromBotID, toBotID); err != nil {
		return nil, err
	}
	defer h.leaveSyncCall(fromBotID, toBotID)

	var fromSessID string
	var fromTurn int
	if fromBotID != "" {
		if _, ok := h.GetBot(fromBotID); ok {
			if h.store != nil {
				if rec, ok := h.store.Get(fromBotID); ok {
					fromSessID = rec.ID
					fromTurn = rec.TurnCount + 1
				}
			}
			h.appendMessage(state.ChatMessage{
				BotID:     fromBotID,
				SessionID: fromSessID,
				Turn:      fromTurn,
				Role:      "bot_out",
				From:      "bot:" + fromBotID,
				To:        "bot:" + toBotID,
				Text:      message,
			})
		}
	}

	wrappedPrompt := fmt.Sprintf("[Message from bot:%s]\n%s", fromBotID, message)
	res, err := h.Send(ctx, toBotID, wrappedPrompt, SendOptions{
		Source:    "bot:" + fromBotID,
		FromBotID: fromBotID,
		Hop:       hop + 1,
	})
	if err != nil {
		return nil, err
	}

	if fromBotID != "" {
		if _, ok := h.GetBot(fromBotID); ok {
			h.appendMessage(state.ChatMessage{
				BotID:      fromBotID,
				SessionID:  fromSessID,
				Turn:       fromTurn,
				Role:       "bot_in",
				From:       "bot:" + toBotID,
				To:         "bot:" + fromBotID,
				Text:       res.Text,
				DurationMs: res.DurationMs,
				CostUSD:    res.Usage.CostUSD,
			})
		}
	}

	return res, nil
}

func (h *Hub) MessageBotAsync(ctx context.Context, fromBotID, toBotID, message string, hop int) (*state.BotTask, error) {
	return h.MessageBotAsyncWithDelivery(ctx, fromBotID, toBotID, message, hop, state.TaskReplyDeliveryRecord)
}

func (h *Hub) MessageBotAsyncWithDelivery(ctx context.Context, fromBotID, toBotID, message string, hop int, replyDelivery string) (*state.BotTask, error) {
	if fromBotID == toBotID {
		return nil, fmt.Errorf("bot %q cannot message itself", fromBotID)
	}
	hop = h.effectiveCallerHop(fromBotID, callerTaskIDFromContext(ctx), hop)
	if hop >= MaxBotHopDepth {
		return nil, fmt.Errorf("bot-to-bot hop limit reached (%d); refusing to avoid runaway loop", MaxBotHopDepth)
	}
	if _, ok := h.GetBot(toBotID); !ok {
		return nil, fmt.Errorf("target bot %q not found", toBotID)
	}

	replyMode := strings.ToLower(strings.TrimSpace(replyDelivery))
	if replyMode == "" {
		replyMode = state.TaskReplyDeliveryRecord
	}
	switch replyMode {
	case state.TaskReplyDeliveryRecord, state.TaskReplyDeliveryWake:
	default:
		return nil, fmt.Errorf("invalid replyDelivery %q (expected record or wake)", replyDelivery)
	}

	var fromSessID string
	var fromTurn int
	if fromBotID != "" {
		if _, ok := h.GetBot(fromBotID); ok {
			if h.store != nil {
				if rec, ok := h.store.Get(fromBotID); ok {
					fromSessID = rec.ID
					fromTurn = rec.TurnCount + 1
				}
			}
			h.appendMessage(state.ChatMessage{
				BotID:     fromBotID,
				SessionID: fromSessID,
				Turn:      fromTurn,
				Role:      "bot_out",
				From:      "bot:" + fromBotID,
				To:        "bot:" + toBotID,
				Text:      message,
			})
		}
		var toSessID string
		var toTurn int
		if h.store != nil {
			if rec, ok := h.store.Get(toBotID); ok {
				toSessID = rec.ID
				toTurn = rec.TurnCount
			}
		}
		h.appendMessage(state.ChatMessage{
			BotID:     toBotID,
			SessionID: toSessID,
			Turn:      toTurn,
			Role:      "bot_in",
			From:      "bot:" + fromBotID,
			To:        "bot:" + toBotID,
			Text:      message,
		})
	}

	wrappedPrompt := fmt.Sprintf("[Message from bot:%s]\n%s", fromBotID, message)
	return h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:         toBotID,
		CallerBotID:   fromBotID,
		Kind:          state.TaskKindWorker,
		Title:         fmt.Sprintf("Message from %s", fromBotID),
		Prompt:        wrappedPrompt,
		Delivery:      state.TaskDeliverySilent,
		ReplyToBotID:  strings.TrimSpace(fromBotID),
		ReplyDelivery: replyMode,
		Hop:           hop + 1,
	})
}

func (h *Hub) enqueueTurnJob(ctx context.Context, botID, prompt string, opts SendOptions, withResp, blocking bool) (*botLane, turnJob, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if blocking {
		select {
		case <-ctx.Done():
			return nil, turnJob{}, "", ctx.Err()
		default:
		}
	}
	fromActive := opts.FromBotID != "" && h.isBotActiveForDrain(opts.FromBotID)
	if h.IsDraining() && opts.Hop == 0 && !fromActive {
		return nil, turnJob{}, "", ErrHubDraining
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	laneBot := config.BotConfig{}
	if ok {
		laneBot = lane.bot
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, turnJob{}, "", fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}

	select {
	case <-lane.stopCh:
		return nil, turnJob{}, "", ErrHubClosed
	default:
	}
	if lane.slots != nil {
		if blocking {
			select {
			case lane.slots <- struct{}{}:
			case <-ctx.Done():
				return nil, turnJob{}, "", ctx.Err()
			case <-lane.stopCh:
				return nil, turnJob{}, "", ErrHubClosed
			}
		} else {
			select {
			case lane.slots <- struct{}{}:
			case <-lane.stopCh:
				return nil, turnJob{}, "", ErrHubClosed
			default:
				return nil, turnJob{}, "", fmt.Errorf("bot %q: %w", botID, ErrBotQueueFull)
			}
		}
	}
	releaseSlot := func() {
		if lane.slots != nil {
			select {
			case <-lane.slots:
			default:
			}
		}
	}

	fromActive = opts.FromBotID != "" && h.isBotActiveForDrain(opts.FromBotID)

	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, turnJob{}, "", ErrHubClosed
	}
	if blocking && ctx.Err() != nil {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, turnJob{}, "", ctx.Err()
	}
	if h.IsDraining() && opts.Hop == 0 && !fromActive {
		lane.enqueueMu.Unlock()
		releaseSlot()
		return nil, turnJob{}, "", ErrHubDraining
	}

	role := "user"
	from := opts.Source
	to := ""
	if from == "" {
		from = "user"
	}
	if opts.FromBotID != "" {
		role = "bot_in"
		from = "bot:" + opts.FromBotID
		to = "bot:" + botID
	}

	var queuedSessID string
	var queuedTurn int
	if h.store != nil {
		if sess, err := h.store.EnsureActiveSession(botID, laneBot.Harness, laneBot.Model); err == nil {
			h.onActiveSessionEnsured(botID, sess, laneBot.Harness, laneBot.Model)
			queuedSessID = sess.ID
			queuedTurn = sess.TurnCount + 1
		}
	}
	var media []state.MessageMedia
	var atts []harness.Attachment
	if len(opts.MediaIDs) > 0 {
		h.inboundAttsMu.Lock()
		for _, id := range opts.MediaIDs {
			if entry, ok := h.inboundAtts[id]; ok {
				media = append(media, entry.media)
				atts = append(atts, entry.att)
			}
		}
		h.inboundAttsMu.Unlock()
	}

	persistedText := prompt
	if strings.TrimSpace(opts.displayText) != "" {
		persistedText = opts.displayText
	}

	var userMsg state.ChatMessage
	internalWakeup := isInternalSystemWakeupSource(opts)
	if internalWakeup {
		userMsg = h.appendInternalMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: queuedSessID,
			Turn:      queuedTurn,
			From:      from,
			To:        to,
			Text:      persistedText,
			Media:     media,
		})
	} else {
		userMsg = h.appendMessage(state.ChatMessage{
			BotID:     botID,
			SessionID: queuedSessID,
			Turn:      queuedTurn,
			Role:      role,
			From:      from,
			To:        to,
			Text:      persistedText,
			Media:     media,
		})
	}

	jobUserMsgID := userMsg.ID
	if internalWakeup {
		jobUserMsgID = ""
	}
	countsAsUserQueued := !internalWakeup && !isAutoCompactSource(opts) && opts.FromBotID == ""
	job := turnJob{
		ctx:                ctx,
		prompt:             prompt,
		attachments:        atts,
		opts:               opts,
		userMsgID:          jobUserMsgID,
		queuedSessionID:    queuedSessID,
		queuedTurn:         queuedTurn,
		countsAsUserQueued: countsAsUserQueued,
	}
	if withResp {
		job.respCh = make(chan turnResponse, 1)
	}
	lane.queued.Add(1)
	if countsAsUserQueued {
		lane.queuedUser.Add(1)
	}
	lane.ch <- job
	lane.enqueueMu.Unlock()

	h.emitStatus(lane)
	h.notifyDrainState()
	return lane, job, userMsg.ID, nil
}

func (h *Hub) Send(ctx context.Context, botID, prompt string, opts SendOptions) (*harness.TurnResult, error) {
	lane, job, _, err := h.enqueueTurnJob(ctx, botID, prompt, opts, true, true)
	if err != nil {
		return nil, err
	}

	select {
	case resp := <-job.respCh:
		return resp.res, resp.err
	case <-lane.stopped:
		select {
		case resp := <-job.respCh:
			return resp.res, resp.err
		default:
			return nil, ErrHubClosed
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var ErrBotQueueFull = errors.New("bot message queue is full")

func (h *Hub) SendAsync(botID, prompt string, opts SendOptions) (string, error) {
	_, _, msgID, err := h.enqueueTurnJob(h.TurnContext(), botID, prompt, opts, false, false)
	if err != nil {
		return "", err
	}
	return msgID, nil
}

func (h *Hub) Interrupt(botID string) (bool, error) {
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	h.lanesMu.RUnlock()
	if !ok {
		return false, fmt.Errorf("bot %q not found", botID)
	}
	lane.cancelMu.Lock()
	cancel := lane.cancel
	lane.cancelMu.Unlock()
	interrupted := false
	if cancel != nil {
		cancel(errTurnUserStopped)
		interrupted = true
	}
	if h.cancelDesktopTasksByBot(botID) > 0 {
		interrupted = true
	}
	if interrupted {
		if h.desktop != nil {
			h.desktop.CancelTakeoversByBot(botID)
		}
		h.cancelMainSessionApprovalsByBot(botID)
		h.cancelMainSessionQuestionsByBot(botID)
	}
	return interrupted, nil
}

func (h *Hub) cancelMainSessionApprovalsByBot(botID string) int {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return 0
	}
	h.approvalsMu.Lock()
	var cancelled []*pendingApprovalEntry
	for id, entry := range h.approvals {
		if entry.item.BotID == botID && strings.TrimSpace(entry.item.TaskID) == "" {
			delete(h.approvals, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listApprovalsLocked("")
	h.approvalsMu.Unlock()

	for _, entry := range cancelled {
		select {
		case entry.ch <- harness.PermissionResponse{Decision: "cancelled", Reason: "cancelled"}:
		default:
		}
	}
	if len(cancelled) > 0 {
		h.broadcastApprovals(items)
	}
	return len(cancelled)
}

func (h *Hub) cancelMainSessionQuestionsByBot(botID string) int {
	botID = strings.TrimSpace(botID)
	if botID == "" {
		return 0
	}
	h.questionsMu.Lock()
	var cancelled []*pendingQuestionEntry
	for id, entry := range h.questions {
		if entry.item.BotID == botID && strings.TrimSpace(entry.item.TaskID) == "" {
			delete(h.questions, id)
			cancelled = append(cancelled, entry)
		}
	}
	items := h.listQuestionsLocked("")
	h.questionsMu.Unlock()

	for _, entry := range cancelled {
		select {
		case entry.ch <- harness.QuestionResponse{Cancelled: true}:
		default:
		}
	}
	if len(cancelled) > 0 {
		h.broadcastQuestions(items)
	}
	return len(cancelled)
}
