package harness

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func acpPromptBlocks(opts RunOptions, includeImages bool) []map[string]any {
	caps := MediaCapabilities{ImageDelivery: ImageDeliveryNone}
	if includeImages {
		caps = MediaCapabilities{ImageDelivery: ImageDeliveryInlineBase64, MaxInlineImageBytes: defaultMaxInlineImageBytes, MaxImageDimension: defaultMaxImageDimension, MaxImagesPerTurn: defaultMaxImagesPerTurn}
	}
	return acpPromptBlocksWithCaps(opts, caps)
}
func acpPromptBlocksWithCaps(opts RunOptions, caps MediaCapabilities) []map[string]any {
	return acpPromptBlocksWithAgentCaps(opts, caps, acpAgentCapabilities{})
}
func isAudioAttachment(att Attachment) bool {
	if strings.EqualFold(strings.TrimSpace(att.Kind), "audio") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.MimeType)), "audio/")
}
func acpPromptBlocksWithAgentCaps(opts RunOptions, caps MediaCapabilities, agentCaps acpAgentCapabilities) []map[string]any {
	var blocks []map[string]any
	if allowImage := caps.ImageDelivery == ImageDeliveryInlineBase64 && (agentCaps.PromptImage == nil || *agentCaps.PromptImage); allowImage {
		for _, img := range readImageAttachmentsWithCaps(opts.Attachments, caps) {
			blocks = append(blocks, map[string]any{"type": "image", "data": img.DataB64, "mimeType": img.MimeType})
		}
	}
	inlinedAudio := make(map[int]bool)
	if agentCaps.PromptAudio {
		for i, att := range opts.Attachments {
			if !isAudioAttachment(att) || strings.TrimSpace(att.Path) == "" {
				continue
			}
			info, err := os.Stat(att.Path)
			if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > acpMaxInlineAudioSize {
				continue
			}
			raw, err := os.ReadFile(att.Path)
			if err != nil || len(raw) == 0 {
				continue
			}
			mime := strings.TrimSpace(att.MimeType)
			mime = cmp.Or(mime, "audio/mpeg")
			blocks = append(blocks, map[string]any{"type": "audio", "data": base64.StdEncoding.EncodeToString(raw), "mimeType": mime})
			inlinedAudio[i] = true
		}
	}
	if agentCaps.EmbeddedContext {
		for i, att := range opts.Attachments {
			if att.Kind == "image" || inlinedAudio[i] {
				continue
			}
			filePath := strings.TrimSpace(att.WorkspacePath)
			if filePath == "" {
				filePath = strings.TrimSpace(att.Path)
			}
			if filePath == "" {
				continue
			}
			if abs, err := filepath.Abs(filePath); err == nil {
				filePath = abs
			}
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = filepath.Base(filePath)
			}
			link := map[string]any{"type": "resource_link", "uri": (&url.URL{Scheme: "file", Path: filepath.ToSlash(filePath)}).String(), "name": name}
			if mt := strings.TrimSpace(att.MimeType); mt != "" {
				link["mimeType"] = mt
			}
			blocks = append(blocks, link)
		}
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": AppendAttachmentContextWithCaps(opts.Prompt, opts.Attachments, caps)})
	return blocks
}


type acpAvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input"`
}

func parseACPCommands(raw []acpAvailableCommand) []SlashCommand {
	list := make([]SlashCommand, 0, len(raw))
	for _, c := range raw {
		hint := ""
		if c.Input != nil {
			hint = c.Input.Hint
		}
		list = append(list, SlashCommand{Name: c.Name, Description: c.Description, ArgumentHint: hint, Source: "harness"})
	}
	return list
}

type acpCommandCache struct {
	mu       sync.Mutex
	commands map[string][]SlashCommand
}

func (c *acpCommandCache) get(botID string) []SlashCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.commands == nil {
		return nil
	}
	return append([]SlashCommand(nil), c.commands[botID]...)
}
func (c *acpCommandCache) set(botID string, cmds []SlashCommand) {
	if botID == "" {
		return
	}
	c.mu.Lock()
	if c.commands == nil {
		c.commands = make(map[string][]SlashCommand)
	}
	c.commands[botID] = cmds
	c.mu.Unlock()
}
var (
	acpAvailableCommandsUpdateBytes = []byte("available_commands_update")
	acpUnicodeEscapeBytes           = []byte(`\u`)
)

func (c *acpCommandCache) captureNotification(botID string, msg rpcMessage) {
	if msg.Method != "session/update" {
		return
	}
	if !bytes.Contains(msg.Params, acpAvailableCommandsUpdateBytes) && !bytes.Contains(msg.Params, acpUnicodeEscapeBytes) {
		return
	}
	if params, ok := parseACPSessionUpdate(msg); ok && params.Update.SessionUpdate == "available_commands_update" {
		c.set(botID, parseACPCommands(params.Update.AvailableCommands))
	}
}

type acpSessionUpdateParams struct {
	SessionID string           `json:"sessionId"`
	Update    acpSessionUpdate `json:"update"`
}
type acpPlanEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}
type acpCostPayload struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

func acpCostUSD(c *acpCostPayload) float64 {
	if c == nil || c.Amount <= 0 {
		return 0
	}
	if cur := strings.TrimSpace(c.Currency); cur != "" && !strings.EqualFold(cur, "USD") {
		return 0
	}
	return c.Amount
}

// acpConfigValue is an alias for string so callers using either string or acpConfigValue remain compatible.
type acpConfigValue = string

func unmarshalACPConfigValue(data []byte) (string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, acpJSONNullBytes) {
		return "", nil
	}
	switch trimmed[0] {
	case '"':
		// Fast path for simple unescaped ASCII JSON strings.
		if len(trimmed) >= 2 && trimmed[len(trimmed)-1] == '"' {
			inner := trimmed[1 : len(trimmed)-1]
			simple := true
			for i := 0; i < len(inner); i++ {
				b := inner[i]
				if b < 0x20 || b == '\\' || b == '"' || b >= 0x80 {
					simple = false
					break
				}
			}
			if simple {
				return string(inner), nil
			}
		}
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s, nil
		}
	case 't':
		if bytes.Equal(trimmed, acpJSONTrueBytes) {
			return "true", nil
		}
	case 'f':
		if bytes.Equal(trimmed, acpJSONFalseBytes) {
			return "false", nil
		}
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var num json.Number
		if json.Unmarshal(trimmed, &num) == nil {
			return num.String(), nil
		}
	}
	return "", fmt.Errorf("unsupported acp config value: %s", string(trimmed))
}

type acpConfigOptionEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	Type         string `json:"type,omitempty"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value   string `json:"value"`
		Name    string `json:"name"`
		Options []struct {
			Value string `json:"value"`
			Name  string `json:"name"`
		} `json:"options"`
	} `json:"options"`
}

func (e *acpConfigOptionEntry) UnmarshalJSON(data []byte) error {
	type alias acpConfigOptionEntry
	aux := &struct {
		CurrentValue json.RawMessage `json:"currentValue"`
		*alias
	}{
		alias: (*alias)(e),
	}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	cv, err := unmarshalACPConfigValue(aux.CurrentValue)
	if err != nil {
		return err
	}
	e.CurrentValue = cv
	return nil
}

func (e acpConfigOptionEntry) CurrentValueString() string {
	return strings.TrimSpace(e.CurrentValue)
}
type acpSessionUpdateMeta struct {
	Antigravity *struct {
		TurnUsage *acpUsagePayload `json:"turnUsage"`
	} `json:"antigravity"`
}
type acpSessionUpdate struct {
	SessionUpdate     string                 `json:"sessionUpdate"`
	MessageID         string                 `json:"messageId"`
	ToolCallID        string                 `json:"toolCallId"`
	Status            string                 `json:"status"`
	State             string                 `json:"state"`
	StopReason        string                 `json:"stopReason"`
	Error             *rpcError              `json:"error"`
	Title             string                 `json:"title"`
	Name              string                 `json:"name"`
	Kind              string                 `json:"kind"`
	ToolName          string                 `json:"toolName"`
	Content           json.RawMessage        `json:"content"`
	Entries           []acpPlanEntry         `json:"entries"`
	Used              int                    `json:"used"`
	Size              int                    `json:"size"`
	Cost              *acpCostPayload        `json:"cost"`
	CurrentModeID     string                 `json:"currentModeId"`
	ConfigOptions     []acpConfigOptionEntry `json:"configOptions"`
	Meta              *acpSessionUpdateMeta  `json:"_meta"`
	AvailableCommands []acpAvailableCommand  `json:"availableCommands"`
}

func (u acpSessionUpdate) turnUsage() *acpUsagePayload {
	if u.Meta != nil && u.Meta.Antigravity != nil && u.Meta.Antigravity.TurnUsage != nil {
		return u.Meta.Antigravity.TurnUsage
	}
	return nil
}
func isACPTerminalToolStatus(status string) bool {
	s := strings.TrimSpace(status)
	switch len(s) {
	case 4:
		return strings.EqualFold(s, "done")
	case 5:
		return strings.EqualFold(s, "error")
	case 6:
		return strings.EqualFold(s, "failed")
	case 8:
		return strings.EqualFold(s, "canceled")
	case 9:
		return strings.EqualFold(s, "completed") || strings.EqualFold(s, "cancelled")
	default:
		return false
	}
}
func parseACPSessionUpdate(msg rpcMessage) (acpSessionUpdateParams, bool) {
	if msg.Method != "session/update" {
		return acpSessionUpdateParams{}, false
	}
	var params acpSessionUpdateParams
	if json.Unmarshal(msg.Params, &params) != nil {
		return acpSessionUpdateParams{}, false
	}
	return params, true
}
const acpToolDisplayNameMaxRunes = 120

func truncateACPToolDisplayName(s string) string {
	if len(s) <= acpToolDisplayNameMaxRunes {
		return s
	}
	count := 0
	cut := 0
	for i := range s {
		if count == acpToolDisplayNameMaxRunes-1 {
			cut = i
		}
		if count == acpToolDisplayNameMaxRunes {
			return s[:cut] + "…"
		}
		count++
	}
	return s
}

func NormalizeToolDisplayName(raw string) string {
	return truncateACPToolDisplayName(compactWhitespaceField(raw))
}
func (u acpSessionUpdate) toolDisplayName() string {
	if s := compactWhitespaceField(u.Title); s != "" {
		return truncateACPToolDisplayName(s)
	}
	if s := compactWhitespaceField(u.Name); s != "" {
		return truncateACPToolDisplayName(s)
	}
	if s := compactWhitespaceField(u.ToolName); s != "" {
		return truncateACPToolDisplayName(s)
	}
	return truncateACPToolDisplayName(compactWhitespaceField(u.Kind))
}
func compactWhitespaceField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Fast path: already compact single-spaced ASCII without tabs/newlines/double-spaces.
	needsCollapse := false
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= 0x80 || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			needsCollapse = true
			break
		}
		if c == ' ' {
			if prevSpace {
				needsCollapse = true
				break
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if !needsCollapse {
		return trimmed
	}
	return strings.Join(strings.Fields(trimmed), " ")
}
func buildACPPlanProgress(entries []acpPlanEntry) (PlanProgress, bool) {
	if len(entries) == 0 {
		return PlanProgress{}, false
	}
	done, current, firstPending := 0, "", ""
	for _, e := range entries {
		st, label := strings.TrimSpace(e.Status), strings.TrimSpace(e.Content)
		switch {
		case (len(st) == 9 && strings.EqualFold(st, "completed")) || (len(st) == 4 && strings.EqualFold(st, "done")):
			done++
		case (len(st) == 11 && strings.EqualFold(st, "in_progress")) || (len(st) == 10 && strings.EqualFold(st, "inprogress")) || (len(st) == 6 && strings.EqualFold(st, "active")):
			if current == "" && label != "" {
				current = label
			}
		default:
			if firstPending == "" && label != "" {
				firstPending = label
			}
		}
	}
	if current = cmp.Or(current, firstPending); current == "" {
		current = strings.TrimSpace(entries[len(entries)-1].Content)
	}
	return PlanProgress{Done: done, Total: len(entries), Current: current}, true
}
func extractACPChunkText(raw json.RawMessage) string {
	// Skip leading ASCII whitespace to dispatch directly on '{' vs '[' without a failed unmarshal.
	i := 0
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
		i++
	}
	if i >= len(raw) {
		return ""
	}
	trimmed := raw[i:]
	switch trimmed[0] {
	case '{':
		if txt, ok := decodeFastACPContentObject(trimmed); ok {
			return txt
		}
		var single struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &single) == nil && single.Text != "" {
			if single.Type == "" || single.Type == "text" {
				return single.Text
			}
		}
		return ""
	case '[':
		if txt, ok := decodeFastACPContentArray(trimmed); ok {
			return txt
		}
		var list []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &list) == nil {
			if len(list) == 1 {
				if list[0].Text != "" && (list[0].Type == "" || list[0].Type == "text") {
					return list[0].Text
				}
				return ""
			}
			var sb strings.Builder
			for _, item := range list {
				if item.Text != "" && (item.Type == "" || item.Type == "text") {
					sb.WriteString(item.Text)
				}
			}
			return sb.String()
		}
	}
	return ""
}

type acpUsageTracker struct {
	firstContextUsed, contextUsed, contextSize int
	costUSD                                    float64
	prevTurnUsage                              *acpUsagePayload
	firstStep, lastStep                        *StepUsage
	steps                                      int
	sawInputInclCache                          bool
}

func (t *acpUsageTracker) applyUsageUpdate(u acpSessionUpdate) {
	if u.Used > 0 {
		if t.firstContextUsed == 0 {
			t.firstContextUsed = u.Used
		}
		t.contextUsed = u.Used
	}
	if u.Size > 0 {
		t.contextSize = u.Size
	}
	if c := acpCostUSD(u.Cost); c > 0 {
		t.costUSD = c
	}
	tu := u.turnUsage()
	if tu == nil {
		return
	}
	if c := tu.effectiveCostUSD(); c > 0 {
		t.costUSD = c
	}
	cacheWrite := tu.CachedWriteTokens
	if cacheWrite == 0 && tu.CacheCreationTokens > 0 {
		cacheWrite = tu.CacheCreationTokens
	}
	cacheWrite1h := tu.effectiveCacheWrite1h()
	if acpInputIncludesCache(tu.TotalTokens, tu.InputTokens, tu.OutputTokens, tu.CachedReadTokens, cacheWrite, tu.ThoughtTokens) {
		t.sawInputInclCache = true
	}
	dIn, dOut, dRead, dWrite, dWrite1h := tu.InputTokens, tu.OutputTokens, tu.CachedReadTokens, cacheWrite, cacheWrite1h
	if prev := t.prevTurnUsage; prev != nil {
		prevWrite := prev.CachedWriteTokens
		if prevWrite == 0 && prev.CacheCreationTokens > 0 {
			prevWrite = prev.CacheCreationTokens
		}
		prevWrite1h := prev.effectiveCacheWrite1h()
		if tu.InputTokens >= prev.InputTokens && tu.OutputTokens >= prev.OutputTokens && tu.CachedReadTokens >= prev.CachedReadTokens && cacheWrite >= prevWrite {
			dIn, dOut, dRead, dWrite = tu.InputTokens-prev.InputTokens, tu.OutputTokens-prev.OutputTokens, tu.CachedReadTokens-prev.CachedReadTokens, cacheWrite-prevWrite
			if cacheWrite1h >= prevWrite1h {
				dWrite1h = cacheWrite1h - prevWrite1h
			}
		}
	}
	cp := *tu
	if t.prevTurnUsage = &cp; dIn <= 0 && dRead <= 0 && dWrite <= 0 {
		return
	}
	step := StepUsage{InputTokens: dIn, OutputTokens: dOut, CacheReadTokens: dRead, CacheWriteTokens: dWrite, CacheWrite1hTokens: dWrite1h}
	if t.firstStep == nil {
		first := step
		t.firstStep = &first
	}
	last := step
	t.lastStep = &last
	t.steps++
}
func (t *acpUsageTracker) toUsage(r acpPromptResult, sawTools bool) Usage {
	return t.toUsageForModel(r, sawTools, "", "")
}
func (t *acpUsageTracker) toUsageForModel(r acpPromptResult, sawTools bool, provider, model string) Usage {
	usage := r.toUsageForModel(t.contextUsed, t.contextSize, sawTools, provider, model)
	if usage.CostUSD == 0 && t.costUSD > 0 {
		usage.CostUSD = t.costUSD
	}
	if t.firstContextUsed > 0 {
		usage.FirstContextUsedTokens = t.firstContextUsed
	}
	if r.Usage == nil && t.prevTurnUsage != nil {
		usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens = t.prevTurnUsage.InputTokens, t.prevTurnUsage.OutputTokens, t.prevTurnUsage.CachedReadTokens, t.prevTurnUsage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && t.prevTurnUsage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = t.prevTurnUsage.CacheCreationTokens
		}
		usage.CacheWrite1hTokens = t.prevTurnUsage.effectiveCacheWrite1h()
		if usage.CostUSD == 0 {
			usage.CostUSD = t.prevTurnUsage.effectiveCostUSD()
		}
		usage.InputIncludesCache = acpInputIncludesCacheWithModel(provider, model, t.prevTurnUsage.TotalTokens, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, t.prevTurnUsage.ThoughtTokens)
	}
	if !usage.InputIncludesCache && t.sawInputInclCache && (r.Usage == nil || r.Usage.TotalTokens <= 0 || (usage.CacheReadTokens == 0 && usage.CacheWriteTokens == 0)) {
		usage.InputIncludesCache = true
	}
	if t.firstStep != nil {
		first := *t.firstStep
		usage.FirstStep = &first
		last := *t.lastStep
		usage.LastStep, usage.Steps, usage.AggregatedOnly = &last, t.steps, false
	}
	return usage
}

type acpTurnAccumulator struct {
	opts                   RunOptions
	onCommands             func([]SlashCommand)
	onModeChange           func(modeID string)
	onConfigOptions        func(opts []acpConfigOptionEntry)
	onSessionInfo          func(title string)
	textTracker            stepTextTracker
	tools                  []string
	seenToolIDs            map[string]bool
	openTools              map[string]string
	lastUpdateKind         string
	lastEventAt            time.Time
	eventCount             int
	usage                  acpUsageTracker
	v2State                string
	v2SawActive, v2Settled bool
	v2StopReason           string
	v2Err                  *rpcError
	lastMsgID              string
	steerTracker           steerReadTracker
	timing                 *turnTimingTracker
}

func (a *acpTurnAccumulator) beginSteerWait() {
	if a == nil {
		return
	}
	var openIDs []string
	if len(a.openTools) > 0 {
		openIDs = make([]string, 0, len(a.openTools))
		for id := range a.openTools {
			openIDs = append(openIDs, id)
		}
	}
	a.steerTracker.begin(openIDs, a.lastMsgID)
}

func (a *acpTurnAccumulator) handleNotification(msg rpcMessage) {
	params, ok := parseACPSessionUpdate(msg)
	if !ok {
		return
	}
	a.applyUpdate(params.Update)
}
func (a *acpTurnAccumulator) applyFastChunk(kind string, isThought bool, messageID, chunk string) {
	a.eventCount++
	a.lastEventAt = time.Now()
	if kind != "" {
		a.lastUpdateKind = kind
	}
	if mid := strings.TrimSpace(messageID); mid != "" {
		a.lastMsgID = mid
	}
	if chunk == "" {
		return
	}
	a.timing.markFirstEvent()
	a.steerTracker.onAgentActivity(messageID, a.opts.OnSteerConsumed)
	if !isThought {
		if a.textTracker.appendChunk(messageID, chunk) && a.opts.OnTextBreak != nil {
			a.opts.OnTextBreak()
		}
		if a.opts.OnText != nil {
			a.opts.OnText(chunk)
		}
		return
	}
	if a.textTracker.hasCurrentText() && (messageID == "" || a.textTracker.curID == "" || messageID != a.textTracker.curID) {
		a.textTracker.markBoundary()
	}
	if a.opts.OnThought != nil {
		a.opts.OnThought(chunk)
	}
}
func (a *acpTurnAccumulator) applyUpdate(u acpSessionUpdate) {
	a.eventCount++
	a.lastEventAt = time.Now()
	if kind := strings.TrimSpace(u.SessionUpdate); kind != "" {
		a.lastUpdateKind = kind
	}
	switch u.SessionUpdate {
	case "available_commands_update":
		if a.onCommands != nil {
			a.onCommands(parseACPCommands(u.AvailableCommands))
		}
	case "current_mode_update":
		if modeID := strings.TrimSpace(u.CurrentModeID); modeID != "" && a.onModeChange != nil {
			a.onModeChange(modeID)
		}
	case "config_option_update":
		if len(u.ConfigOptions) > 0 && a.onConfigOptions != nil {
			a.onConfigOptions(u.ConfigOptions)
		}
	case "session_info_update":
		if title := strings.TrimSpace(u.Title); title != "" && a.onSessionInfo != nil {
			a.onSessionInfo(title)
		}
	case "usage_update":
		a.usage.applyUsageUpdate(u)
		a.steerTracker.markStepBoundary()
		if a.opts.OnUsage != nil && a.usage.contextUsed > 0 {
			a.opts.OnUsage(a.usage.contextUsed, a.usage.contextSize)
		}
	case "user_message_chunk", "user_message":
		a.steerTracker.confirmConsumed(a.opts.OnSteerConsumed)
	case "state_update":
		st := strings.ToLower(strings.TrimSpace(u.State))
		if st != "" {
			a.v2State = st
		}
		switch st {
		case "running", "requires_action":
			a.v2SawActive = true
			a.v2Settled = false
		case "idle":
			a.v2Settled = true
			if sr := strings.TrimSpace(u.StopReason); sr != "" {
				a.v2StopReason = sr
			}
			if u.Error != nil {
				cp := *u.Error
				a.v2Err = &cp
			}
		}
	case "agent_message_chunk", "agent_message":
		if mid := strings.TrimSpace(u.MessageID); mid != "" {
			a.lastMsgID = mid
		}
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			a.timing.markFirstEvent()
			a.steerTracker.onAgentActivity(u.MessageID, a.opts.OnSteerConsumed)
			if a.textTracker.appendChunk(u.MessageID, chunk) && a.opts.OnTextBreak != nil {
				a.opts.OnTextBreak()
			}
			if a.opts.OnText != nil {
				a.opts.OnText(chunk)
			}
		}
	case "agent_thought_chunk", "agent_thought":
		if mid := strings.TrimSpace(u.MessageID); mid != "" {
			a.lastMsgID = mid
		}
		if chunk := extractACPChunkText(u.Content); chunk != "" {
			a.timing.markFirstEvent()
			a.steerTracker.onAgentActivity(u.MessageID, a.opts.OnSteerConsumed)
			if a.textTracker.hasCurrentText() && (u.MessageID == "" || a.textTracker.curID == "" || u.MessageID != a.textTracker.curID) {
				a.textTracker.markBoundary()
			}
			if a.opts.OnThought != nil {
				a.opts.OnThought(chunk)
			}
		}
	case "plan", "plan_update":
		if a.opts.OnPlan != nil {
			if progress, ok := buildACPPlanProgress(u.Entries); ok {
				a.opts.OnPlan(progress)
			}
		}
	case "tool_call", "tool_call_update":
		if u.SessionUpdate == "tool_call" || (isACPTerminalToolStatus(u.Status) && a.textTracker.hasCurrentText()) {
			a.textTracker.markBoundary()
		}
		toolName := u.toolDisplayName()
		terminalTool := isACPTerminalToolStatus(u.Status)
		if u.ToolCallID != "" {
			if terminalTool {
				delete(a.openTools, u.ToolCallID)
				a.steerTracker.markToolClosed(u.ToolCallID)
			} else if u.SessionUpdate == "tool_call" || u.Status != "" {
				if a.openTools == nil {
					a.openTools = make(map[string]string)
				}
				label := toolName
				label = cmp.Or(label, u.ToolCallID)
				a.openTools[u.ToolCallID] = label
			}
		} else if terminalTool {
			a.steerTracker.markToolClosed("")
		}
		if toolName != "" {
			alreadySeen := false
			if u.ToolCallID != "" {
				if a.seenToolIDs == nil {
					a.seenToolIDs = make(map[string]bool)
				}
				if a.seenToolIDs[u.ToolCallID] {
					alreadySeen = true
				} else {
					a.seenToolIDs[u.ToolCallID] = true
				}
			}
			if !alreadySeen {
				a.timing.onToolStart(u.ToolCallID)
				a.steerTracker.onAgentActivity("", a.opts.OnSteerConsumed)
				a.textTracker.markBoundary()
				if a.tools = append(a.tools, toolName); a.opts.OnToolUse != nil {
					a.opts.OnToolUse(toolName)
				}
			}
		}
		if terminalTool {
			a.timing.onToolEnd(u.ToolCallID)
		}
		if a.opts.OnToolState != nil {
			activeTool := ""
			if len(a.openTools) > 0 {
				if !terminalTool && toolName != "" {
					activeTool = toolName
				} else {
					for _, name := range a.openTools {
						if strings.TrimSpace(name) != "" {
							activeTool = name
							break
						}
					}
				}
			}
			a.opts.OnToolState(len(a.openTools), activeTool)
		}
	}
}
func isSilentSentinelText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	clean := strings.Trim(trimmed, " \t\r\n`\"'.")
	return strings.EqualFold(clean, "NO_REPLY")
}
func (a *acpTurnAccumulator) isSettledSilentReply() bool {
	if a == nil || !a.opts.Ephemeral {
		return false
	}
	return len(a.openTools) == 0 && isSilentSentinelText(a.text())
}
func (a *acpTurnAccumulator) openToolSummary() string {
	if a == nil || len(a.openTools) == 0 {
		return "none"
	}
	names := make([]string, 0, len(a.openTools))
	for id, name := range a.openTools {
		if strings.TrimSpace(name) != "" {
			names = append(names, name)
		} else {
			names = append(names, id)
		}
	}
	sort.Strings(names)
	if len(names) > 4 {
		names = append(names[:4], fmt.Sprintf("+%d", len(names)-4))
	}
	return strings.Join(names, ",")
}
func (a *acpTurnAccumulator) diagnosticSummary(now time.Time) string {
	if a == nil {
		return "events=0"
	}
	lastKind := a.lastUpdateKind
	lastKind = cmp.Or(lastKind, "none")
	ageStr := "n/a"
	if !a.lastEventAt.IsZero() {
		ageStr = now.Sub(a.lastEventAt).Round(time.Millisecond).String()
	}
	txt := strings.TrimSpace(a.text())
	tail := txt
	if len(tail) > 80 {
		tail = "..." + tail[len(tail)-80:]
	}
	tail = strings.Join(strings.Fields(tail), " ")
	return fmt.Sprintf("events=%d lastUpdate=%s lastEventAge=%s openTools=[%s] tools=%d textBytes=%d textTail=%q", a.eventCount, lastKind, ageStr, a.openToolSummary(), len(a.tools), len(txt), tail)
}

func logACPPromptDiagnostic(prefix, reason, botID, sessionID string, started time.Time, acc *acpTurnAccumulator, stderrDetail, extraLogTail string) {
	prefix = cmp.Or(prefix, "acp")
	now := time.Now()
	elapsed, diag, stderr, extra := now.Sub(started).Round(time.Millisecond), acc.diagnosticSummary(now), redactACPLogText(strings.Join(strings.Fields(stderrDetail), " "), 400), redactACPLogText(extraLogTail, 1500)
	switch {
	case stderr != "" && extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q agyLogTail=%q", prefix, reason, botID, sessionID, elapsed, diag, stderr, extra)
	case stderr != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s stderr=%q", prefix, reason, botID, sessionID, elapsed, diag, stderr)
	case extra != "":
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s agyLogTail=%q", prefix, reason, botID, sessionID, elapsed, diag, extra)
	default:
		log.Printf("[%s] prompt %s bot=%q session=%q elapsed=%s %s", prefix, reason, botID, sessionID, elapsed, diag)
	}
}
func (a *acpTurnAccumulator) markBoundary() {
	a.textTracker.markBoundary()
}
func (a *acpTurnAccumulator) text() string {
	return a.textTracker.finalText()
}
func (a *acpTurnAccumulator) partialResult(botID, sessionID string) *TurnResult {
	return &TurnResult{BotID: botID, SessionID: sessionID, Text: a.text(), Tools: a.tools}
}

type acpUsagePayload struct {
	TotalTokens         int `json:"totalTokens"`
	InputTokens         int `json:"inputTokens"`
	OutputTokens        int `json:"outputTokens"`
	ThoughtTokens       int `json:"thoughtTokens"`
	CachedReadTokens    int `json:"cachedReadTokens"`
	CachedWriteTokens   int `json:"cachedWriteTokens"`
	CacheCreationTokens int `json:"cacheCreationTokens"`
	CacheWrite1hTokens  int `json:"cacheWrite1hTokens"`
	Ephemeral1hTokens   int `json:"ephemeral_1h_input_tokens"`
	CacheCreation       *struct {
		Ephemeral5m int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation,omitempty"`
	CostUSD float64         `json:"costUsd"`
	Cost    *acpCostPayload `json:"cost"`
}

func (u *acpUsagePayload) effectiveCacheWrite1h() int {
	if u == nil {
		return 0
	}
	cw := u.CachedWriteTokens
	if cw == 0 && u.CacheCreationTokens > 0 {
		cw = u.CacheCreationTokens
	}
	var cc1h int
	if u.CacheCreation != nil {
		cc1h = u.CacheCreation.Ephemeral1h
	}
	return clampCacheWrite1h(cw, u.CacheWrite1hTokens, u.Ephemeral1hTokens, cc1h)
}
func (u *acpUsagePayload) effectiveCostUSD() float64 {
	if u == nil {
		return 0
	}
	if u.CostUSD > 0 {
		return u.CostUSD
	}
	return acpCostUSD(u.Cost)
}

type acpPromptResult struct {
	StopReason string           `json:"stopReason"`
	Usage      *acpUsagePayload `json:"usage"`
	Cost       *acpCostPayload  `json:"cost"`
}

func parseACPPromptResult(raw json.RawMessage) acpPromptResult {
	var out acpPromptResult
	_ = json.Unmarshal(raw, &out)
	return out
}
func (r acpPromptResult) toUsage(contextUsed, contextSize int, sawTools bool) Usage {
	return r.toUsageForModel(contextUsed, contextSize, sawTools, "", "")
}
func (r acpPromptResult) toUsageForModel(contextUsed, contextSize int, sawTools bool, provider, model string) Usage {
	var usage Usage
	if r.Usage != nil {
		usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens = r.Usage.InputTokens, r.Usage.OutputTokens, r.Usage.CachedReadTokens, r.Usage.CachedWriteTokens
		if usage.CacheWriteTokens == 0 && r.Usage.CacheCreationTokens > 0 {
			usage.CacheWriteTokens = r.Usage.CacheCreationTokens
		}
		usage.CacheWrite1hTokens = r.Usage.effectiveCacheWrite1h()
		usage.CostUSD = r.Usage.effectiveCostUSD()
		usage.InputIncludesCache = acpInputIncludesCacheWithModel(provider, model, r.Usage.TotalTokens, usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, usage.CacheWriteTokens, r.Usage.ThoughtTokens)
	}
	if usage.CostUSD == 0 {
		usage.CostUSD = acpCostUSD(r.Cost)
	}
	if contextUsed > 0 {
		usage.ContextUsedTokens = contextUsed
	}
	if contextSize > 0 {
		usage.ContextWindowTokens = contextSize
	}
	if sawTools && usage.FirstStep == nil {
		usage.AggregatedOnly = true
	}
	return usage
}

func mergeACPUsage(dst, src *acpUsagePayload) *acpUsagePayload {
	if src == nil {
		return dst
	}
	if dst == nil {
		cp := *src
		if src.Cost != nil {
			costCopy := *src.Cost
			cp.Cost = &costCopy
		}
		return &cp
	}
	dst.TotalTokens += src.TotalTokens
	dst.InputTokens += src.InputTokens
	dst.OutputTokens += src.OutputTokens
	dst.ThoughtTokens += src.ThoughtTokens
	dst.CachedReadTokens += src.CachedReadTokens
	dst.CachedWriteTokens += src.CachedWriteTokens
	dst.CacheCreationTokens += src.CacheCreationTokens
	dstCost, srcCost := dst.effectiveCostUSD(), src.effectiveCostUSD()
	if dstCost+srcCost > 0 {
		dst.CostUSD = dstCost + srcCost
	}
	return dst
}
func mergeACPCost(dst, src *acpCostPayload) *acpCostPayload {
	srcUSD := acpCostUSD(src)
	if srcUSD <= 0 {
		return dst
	}
	dstUSD := acpCostUSD(dst)
	return &acpCostPayload{Amount: dstUSD + srcUSD, Currency: "USD"}
}

// acpPromptLoopConfig parameterizes runACPPromptLoop for both single-session
// acpClient (acp, agy) and multi-session dshConn.
type acpPromptLoopConfig struct {
	Mux            *rpcMux
	SessionID      string
	LogPrefix      string
	IsV2           bool
	AgentCaps      acpAgentCapabilities
	Caps           MediaCapabilities
	PromptBlocks   []map[string]any
	Acc            *acpTurnAccumulator
	TurnState      *acpTurnState
	ActiveReqs     *atomic.Int32
	SteerCh        <-chan SteerRequest
	Updates        *rpcMuxEventQueue
	CancelWait     time.Duration
	AsyncSend      bool
	OnCancel       func()
	OnSilentSettle func()
	OnCancelExpiry func(pending []int64)
}

var acpSteerProbeWindow = 150 * time.Millisecond

type acpPendingSteer struct {
	reqID        int64
	prevLatestID int64
	resultCh     chan error
	accepted     bool
	deadline     time.Time
}

// runACPPromptLoop executes an ACP session/prompt turn with mid-turn steering,
// silent-settle detection, and cancel-ack / cancelDeadline handling over rpcMux.
func runACPPromptLoop(ctx context.Context, cfg acpPromptLoopConfig) (acpPromptResult, error) {
	respCh := make(chan rpcResponse, 64)
	reqID, err := cfg.Mux.AllocRequestWithChan(respCh, "session/prompt")
	if err != nil {
		return acpPromptResult{}, err
	}
	pending := map[int64]bool{reqID: true}
	latestID := reqID
	steerByID := make(map[int64]*acpPendingSteer)
	failUnresolvedSteers := func(steerErr error) {
		for _, ps := range steerByID {
			if ps == nil || ps.accepted || ps.resultCh == nil {
				continue
			}
			select {
			case ps.resultCh <- steerErr:
			default:
			}
			ps.resultCh = nil
		}
	}
	defer func() {
		failUnresolvedSteers(ErrSteerTurnInactive)
		for id := range pending {
			cfg.Mux.CancelRequest(id)
		}
	}()

	promptParams := map[string]any{"sessionId": cfg.SessionID, "prompt": cfg.PromptBlocks}
	if cfg.IsV2 {
		promptParams["idempotencyKey"] = newUUID()
	}
	var sendErrCh chan error
	if cfg.AsyncSend {
		sendErrCh = make(chan error, 1)
		go func() {
			if sendErr := sendRPCRequest(cfg.Mux.proc, reqID, "session/prompt", promptParams); sendErr != nil {
				cfg.Mux.CancelRequest(reqID)
				sendErrCh <- sendErr
			}
		}()
	} else {
		if sendErr := sendRPCRequest(cfg.Mux.proc, reqID, "session/prompt", promptParams); sendErr != nil {
			cfg.Mux.CancelRequest(reqID)
			return acpPromptResult{}, sendErr
		}
	}

	var combined acpPromptResult
	cancelled := false
	var cancelTimer *time.Timer
	var cancelDeadline <-chan time.Time
	stopCancelTimer := func() {
		if cancelTimer != nil {
			if !cancelTimer.Stop() {
				select {
				case <-cancelTimer.C:
				default:
				}
			}
			cancelTimer = nil
			cancelDeadline = nil
		}
	}
	defer stopCancelTimer()

	var (
		settleTimer *time.Timer
		settleCh    <-chan time.Time
	)
	stopSettle := func() {
		if settleTimer != nil {
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer, settleCh = nil, nil
		}
	}
	defer stopSettle()

	activeReqs := func() int32 {
		if cfg.ActiveReqs == nil {
			return 0
		}
		return cfg.ActiveReqs.Load()
	}

	refreshSettle := func() {
		canSettle := (!cfg.IsV2 && len(pending) == 1) || (cfg.IsV2 && len(pending) == 0 && (cfg.Acc == nil || !cfg.Acc.v2Settled))
		if cancelled || acpSilentSettleGrace <= 0 || !canSettle || activeReqs() > 0 || !cfg.Acc.isSettledSilentReply() {
			stopSettle()
			return
		}
		if settleTimer == nil {
			settleTimer = time.NewTimer(acpSilentSettleGrace)
			settleCh = settleTimer.C
		} else {
			if !settleTimer.Stop() {
				select {
				case <-settleTimer.C:
				default:
				}
			}
			settleTimer.Reset(acpSilentSettleGrace)
			settleCh = settleTimer.C
		}
	}

	drainUpdates := func() {
		if cfg.Updates == nil || cfg.Acc == nil {
			return
		}
		drained := cfg.Updates.drain()
		if len(drained) > 0 {
			TouchTurnTimeout(ctx)
		}
		for _, ev := range drained {
			switch {
			case ev.Fast != nil:
				cfg.Acc.applyFastChunk(ev.Fast.Kind, ev.Fast.IsThought, ev.Fast.MessageID, ev.Fast.Text)
			case ev.Update != nil:
				cfg.Acc.applyUpdate(*ev.Update)
			case ev.Msg != nil:
				cfg.Acc.handleNotification(*ev.Msg)
			}
		}
	}

	turnDone := func() bool {
		if len(pending) > 0 {
			return false
		}
		if !cfg.IsV2 {
			return true
		}
		return (cfg.Acc != nil && cfg.Acc.v2Settled) || cancelled
	}

	var (
		steerProbeTimer *time.Timer
		steerProbeCh    <-chan time.Time
	)
	stopSteerProbe := func() {
		if steerProbeTimer != nil {
			if !steerProbeTimer.Stop() {
				select {
				case <-steerProbeTimer.C:
				default:
				}
			}
			steerProbeTimer, steerProbeCh = nil, nil
		}
	}
	defer stopSteerProbe()

	refreshSteerProbe := func() {
		var earliest time.Time
		for _, ps := range steerByID {
			if ps == nil || ps.accepted {
				continue
			}
			if earliest.IsZero() || ps.deadline.Before(earliest) {
				earliest = ps.deadline
			}
		}
		if earliest.IsZero() {
			stopSteerProbe()
			return
		}
		wait := time.Until(earliest)
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		if steerProbeTimer == nil {
			steerProbeTimer = time.NewTimer(wait)
			steerProbeCh = steerProbeTimer.C
		} else {
			if !steerProbeTimer.Stop() {
				select {
				case <-steerProbeTimer.C:
				default:
				}
			}
			steerProbeTimer.Reset(wait)
			steerProbeCh = steerProbeTimer.C
		}
	}

	acceptSteer := func(ps *acpPendingSteer) {
		if ps == nil || ps.accepted {
			return
		}
		ps.accepted = true
		if pending[ps.reqID] || cfg.IsV2 {
			latestID = ps.reqID
		}
		if cfg.Acc != nil {
			cfg.Acc.markBoundary()
			cfg.Acc.beginSteerWait()
			if cfg.IsV2 {
				cfg.Acc.v2Settled = false
			}
		}
		stopSettle()
		if ps.resultCh != nil {
			select {
			case ps.resultCh <- nil:
			default:
			}
			ps.resultCh = nil
		}
	}

	acceptAllPendingSteers := func() {
		if len(steerByID) == 0 {
			return
		}
		var ordered []*acpPendingSteer
		for _, ps := range steerByID {
			if ps != nil && !ps.accepted {
				ordered = append(ordered, ps)
			}
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].reqID < ordered[j].reqID })
		for _, ps := range ordered {
			acceptSteer(ps)
		}
		refreshSteerProbe()
	}

	restoreLatestID := func(rejectedID, prevID int64) {
		if latestID != rejectedID {
			return
		}
		if pending[prevID] {
			latestID = prevID
			return
		}
		var maxID int64
		for id := range pending {
			if id > maxID {
				maxID = id
			}
		}
		if maxID > 0 {
			latestID = maxID
		}
	}

	handleResp := func(r rpcResponse) (bool, acpPromptResult, error) {
		drainUpdates()
		delete(pending, r.ID)
		ps, isSteer := steerByID[r.ID]
		if r.Err != nil {
			stopSettle()
			if cancelled {
				failUnresolvedSteers(ErrSteerTurnInactive)
				stopSteerProbe()
				if len(pending) == 0 {
					if cfg.Mux.proc.alive() {
						combined.StopReason = "cancelled"
					}
					return true, combined, ctx.Err()
				}
				return false, acpPromptResult{}, nil
			}
			originalStillRunning := len(pending) > 0 || (cfg.IsV2 && cfg.Acc != nil && !cfg.Acc.v2Settled)
			if isSteer && originalStillRunning {
				delete(steerByID, r.ID)
				if ps != nil {
					if !ps.accepted && ps.resultCh != nil {
						select {
						case ps.resultCh <- r.Err:
						default:
						}
						ps.resultCh = nil
					}
					restoreLatestID(r.ID, ps.prevLatestID)
				}
				refreshSteerProbe()
				return false, acpPromptResult{}, nil
			}
			if r.ID == latestID || len(pending) == 0 {
				failUnresolvedSteers(r.Err)
				stopSteerProbe()
				return true, acpPromptResult{}, r.Err
			}
			acceptAllPendingSteers()
			if cfg.Acc != nil {
				cfg.Acc.steerTracker.markPriorPromptCompleted()
			}
			return false, acpPromptResult{}, nil
		}
		if isSteer {
			acceptSteer(ps)
			refreshSteerProbe()
		} else if len(steerByID) > 0 {
			acceptAllPendingSteers()
		}
		pr := parseACPPromptResult(r.Result)
		combined.Usage = mergeACPUsage(combined.Usage, pr.Usage)
		combined.Cost = mergeACPCost(combined.Cost, pr.Cost)
		if !cfg.IsV2 {
			stopSettle()
			if r.ID == latestID || len(pending) == 0 {
				combined.StopReason = pr.StopReason
			} else if cfg.Acc != nil {
				cfg.Acc.steerTracker.markPriorPromptCompleted()
			}
		} else {
			refreshSettle()
		}
		return false, acpPromptResult{}, nil
	}

	steerCh := cfg.SteerCh
	var updatesNotify <-chan struct{}
	if cfg.Updates != nil {
		updatesNotify = cfg.Updates.notify
	}

	for !turnDone() {
		select {
		case <-ctxDone(ctx, cancelled):
			cancelled = true
			stopSettle()
			if cfg.TurnState != nil {
				cfg.TurnState.cancelAllPerms()
			}
			if cfg.OnCancel != nil {
				cfg.OnCancel()
			}
			if cfg.SessionID != "" && cfg.Mux.proc.alive() && sendACPCancel(cfg.Mux.proc, cfg.SessionID) == nil {
				wait := cfg.CancelWait
				if wait <= 0 {
					wait = acpCancelAckTimeout
				}
				cancelTimer = time.NewTimer(wait)
				cancelDeadline = cancelTimer.C
			} else {
				return acpPromptResult{}, ctx.Err()
			}

		case <-cancelDeadline:
			cancelTimer = nil
			cancelDeadline = nil
			rem := make([]int64, 0, len(pending))
			for id := range pending {
				rem = append(rem, id)
				cfg.Mux.CancelRequest(id)
				delete(pending, id)
			}
			if cfg.OnCancelExpiry != nil {
				cfg.OnCancelExpiry(rem)
			}
			return acpPromptResult{}, ctx.Err()

		case <-settleCh:
			settleTimer = nil
			settleCh = nil
			canSettle := (!cfg.IsV2 && len(pending) == 1) || (cfg.IsV2 && len(pending) == 0 && (cfg.Acc == nil || !cfg.Acc.v2Settled))
			if !cancelled && canSettle && activeReqs() == 0 && cfg.Acc.isSettledSilentReply() {
				if cfg.TurnState != nil {
					cfg.TurnState.cancelAllPerms()
				}
				if cfg.OnSilentSettle != nil {
					cfg.OnSilentSettle()
				}
				if cfg.SessionID != "" && cfg.Mux.proc.alive() {
					_ = sendACPCancel(cfg.Mux.proc, cfg.SessionID)
				}
				for id := range pending {
					cfg.Mux.CancelRequest(id)
					delete(pending, id)
				}
				if cfg.Acc != nil {
					cfg.Acc.v2Settled = true
				}
				combined.StopReason = acpStopReasonSilentSettle
				return combined, nil
			}
			refreshSettle()

		case <-steerProbeCh:
			steerProbeTimer = nil
			steerProbeCh = nil
			now := time.Now()
			var ready []*acpPendingSteer
			for _, ps := range steerByID {
				if ps != nil && !ps.accepted && !now.Before(ps.deadline) {
					ready = append(ready, ps)
				}
			}
			sort.Slice(ready, func(i, j int) bool { return ready[i].reqID < ready[j].reqID })
			for _, ps := range ready {
				acceptSteer(ps)
			}
			refreshSteerProbe()

		case req, ok := <-steerCh:
			if !ok {
				steerCh = nil
				continue
			}
			if cancelled || cfg.SessionID == "" || !cfg.Mux.proc.alive() {
				if req.ResultCh != nil {
					select {
					case req.ResultCh <- ErrSteerTurnInactive:
					default:
					}
				}
				continue
			}
			steerID, allocErr := cfg.Mux.AllocRequestWithChan(respCh, "session/prompt")
			var sendErr error
			if allocErr != nil {
				sendErr = allocErr
			} else {
				steerBlocks := acpPromptBlocksWithAgentCaps(RunOptions{Prompt: req.Prompt, Attachments: req.Attachments}, cfg.Caps, cfg.AgentCaps)
				steerParams := map[string]any{"sessionId": cfg.SessionID, "prompt": steerBlocks}
				if cfg.IsV2 {
					steerParams["idempotencyKey"] = newUUID()
				}
				if sendErr = sendRPCRequest(cfg.Mux.proc, steerID, "session/prompt", steerParams); sendErr != nil {
					cfg.Mux.CancelRequest(steerID)
				} else {
					pending[steerID] = true
					ps := &acpPendingSteer{
						reqID:        steerID,
						prevLatestID: latestID,
						resultCh:     req.ResultCh,
						deadline:     time.Now().Add(acpSteerProbeWindow),
					}
					steerByID[steerID] = ps
					if acpSteerProbeWindow <= 0 {
						acceptSteer(ps)
					} else {
						refreshSteerProbe()
					}
					continue
				}
			}
			if req.ResultCh != nil {
				select {
				case req.ResultCh <- sendErr:
				default:
				}
			}

		case <-updatesNotify:
			drainUpdates()
			refreshSettle()

		case sendErr := <-sendErrCh:
			return acpPromptResult{}, sendErr

		case r := <-respCh:
			if retNow, res, err := handleResp(r); retNow {
				return res, err
			}

		case <-cfg.Mux.Done():
			for {
				select {
				case r := <-respCh:
					if retNow, res, err := handleResp(r); retNow {
						return res, err
					}
				default:
					goto drainedOnMuxDone
				}
			}
		drainedOnMuxDone:
			drainUpdates()
			if turnDone() {
				continue
			}
			stopSettle()
			if cancelled {
				return combined, ctx.Err()
			}
			return acpPromptResult{}, cfg.Mux.ExitErr()
		}
	}

	drainUpdates()
	if cancelled {
		if cfg.Mux.proc.alive() && combined.StopReason == "" {
			combined.StopReason = "cancelled"
		}
		return combined, ctx.Err()
	}
	if cfg.IsV2 && cfg.Acc != nil {
		if cfg.Acc.v2Err != nil {
			return acpPromptResult{}, &acpRPCError{
				prefix:  cfg.LogPrefix,
				method:  "session/prompt",
				code:    cfg.Acc.v2Err.Code,
				message: cfg.Acc.v2Err.Message,
				data:    cfg.Acc.v2Err.Data,
			}
		}
		if combined.StopReason == "" {
			if cfg.Acc.v2StopReason != "" {
				combined.StopReason = cfg.Acc.v2StopReason
			} else {
				combined.StopReason = "end_turn"
			}
		}
	}
	return combined, nil
}
