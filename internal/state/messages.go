package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type MessageMedia struct {
	ID            string `json:"id"`
	Kind          string `json:"kind,omitempty"`
	URL           string `json:"url"`
	MimeType      string `json:"mimeType,omitempty"`
	Name          string `json:"name,omitempty"`
	Alt           string `json:"alt,omitempty"`
	Size          int64  `json:"size,omitempty"`
	WorkspacePath string `json:"workspacePath,omitempty"`
	BlobHash      string `json:"blobHash,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
}
type StageRef struct {
	ID          string         `json:"id,omitempty"`
	Kind        string         `json:"kind"`
	Title       string         `json:"title,omitempty"`
	Subtitle    string         `json:"subtitle,omitempty"`
	Path        string         `json:"path,omitempty"`
	URL         string         `json:"url,omitempty"`
	ResourceURI string         `json:"resourceUri,omitempty"`
	Target      string         `json:"target,omitempty"`
	TaskID      string         `json:"taskId,omitempty"`
	RippleID    string         `json:"rippleId,omitempty"`
	TerminalID  string         `json:"terminalId,omitempty"`
	Closable    *bool          `json:"closable,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
	CreatedAt   string         `json:"createdAt,omitempty"`
}

const (
	ChatCardStatusPending   = "pending"
	ChatCardStatusConfirmed = "confirmed"
	ChatCardStatusDismissed = "dismissed"
	ChatCardStatusFailed    = "failed"

	CardResolveReasonResumed     = "resumed"
	CardResolveReasonCompleted   = "completed"
	CardResolveReasonFailed      = "failed"
	CardResolveReasonAutoAborted = "auto_aborted"
	CardResolveReasonKeepWaiting = "keep_waiting"
	CardResolveReasonStop        = "stop"
	CardResolveReasonRedispatch  = "redispatch"
	CardResolveReasonResume      = "resume"
	CardResolveReasonCancelled   = "cancelled"
	CardResolveReasonExited      = "exited"
)

type ChatCardField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Mono  bool   `json:"mono,omitempty"`
}
type ChatCardOption struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	Badge       string         `json:"badge,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
}
type ChatCardChoice struct {
	Value    string `json:"value"`
	LabelKey string `json:"labelKey,omitempty"`
	Label    string `json:"label,omitempty"`
}
type ChatCardSetting struct {
	Key          string           `json:"key"`
	Scope        string           `json:"scope,omitempty"`
	Target       string           `json:"target,omitempty"`
	TargetName   string           `json:"targetName,omitempty"`
	Control      string           `json:"control,omitempty"`
	LabelKey     string           `json:"labelKey,omitempty"`
	Label        string           `json:"label,omitempty"`
	HarnessKey   string           `json:"harnessKey,omitempty"`
	Harness      string           `json:"harness,omitempty"`
	AllowEmpty   bool             `json:"allowEmpty,omitempty"`
	Min          *int             `json:"min,omitempty"`
	Max          *int             `json:"max,omitempty"`
	Unit         string           `json:"unit,omitempty"`
	Choices      []ChatCardChoice `json:"choices,omitempty"`
	CurrentValue any              `json:"currentValue,omitempty"`
	HasCurrent   bool             `json:"hasCurrent,omitempty"`
	Value        any              `json:"value,omitempty"`
	Applied      any              `json:"applied,omitempty"`
}
type ChatCardAction struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Style   string         `json:"style,omitempty"`
	Kind    string         `json:"kind,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}
type ChatCardItem struct {
	ID                 string           `json:"id"`
	Title              string           `json:"title"`
	Description        string           `json:"description,omitempty"`
	Badge              string           `json:"badge,omitempty"`
	Actions            []ChatCardAction `json:"actions,omitempty"`
	Status             string           `json:"status,omitempty"`
	ResolvedActionID   string           `json:"resolvedActionId,omitempty"`
	ResolvedActionKind string           `json:"resolvedActionKind,omitempty"`
	ResolvedLabel      string           `json:"resolvedLabel,omitempty"`
	ResultSummary      string           `json:"resultSummary,omitempty"`
	ErrorText          string           `json:"errorText,omitempty"`
	ResolvedAt         string           `json:"resolvedAt,omitempty"`
}
type ChatCard struct {
	ID               string            `json:"id"`
	Kind             string            `json:"kind,omitempty"`
	Code             string            `json:"code,omitempty"`
	Badge            string            `json:"badge,omitempty"`
	Title            string            `json:"title"`
	Description      string            `json:"description,omitempty"`
	Scope            string            `json:"scope,omitempty"`
	TargetHostID     string            `json:"targetHostId,omitempty"`
	TargetHostName   string            `json:"targetHostName,omitempty"`
	Fields           []ChatCardField   `json:"fields,omitempty"`
	Settings         []ChatCardSetting `json:"settings,omitempty"`
	Options          []ChatCardOption  `json:"options,omitempty"`
	Items            []ChatCardItem    `json:"items,omitempty"`
	SelectedOption   string            `json:"selectedOption,omitempty"`
	Actions          []ChatCardAction  `json:"actions,omitempty"`
	Status           string            `json:"status"`
	Revision         int               `json:"revision,omitempty"`
	ResolvedActionID string            `json:"resolvedActionId,omitempty"`
	ResolvedLabel    string            `json:"resolvedLabel,omitempty"`
	ResolvedReason   string            `json:"resolvedReason,omitempty"`
	ResultSummary    string            `json:"resultSummary,omitempty"`
	ErrorText        string            `json:"errorText,omitempty"`
	ResolvedAt       string            `json:"resolvedAt,omitempty"`
	WakeOnResolve    bool              `json:"wakeOnResolve,omitempty"`
	ContinuePrompt   string            `json:"continuePrompt,omitempty"`
	TaskID           string            `json:"taskId,omitempty"`
	TaskAlias        string            `json:"taskAlias,omitempty"`
	TaskTitle        string            `json:"taskTitle,omitempty"`
	TaskRequestSeq   int               `json:"taskRequestSeq,omitempty"`
	RippleID         string            `json:"rippleId,omitempty"`
}
type NextStepOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Prompt      string `json:"prompt"`
	Style       string `json:"style,omitempty"` // "primary" | "secondary"
}
type NextStepCard struct {
	Title            string           `json:"title,omitempty"`
	Options          []NextStepOption `json:"options"`
	SelectedOptionID string           `json:"selectedOptionId,omitempty"`
	SelectedLabel    string           `json:"selectedLabel,omitempty"`
	SelectedAt       string           `json:"selectedAt,omitempty"`
}
type MessageReplyTo struct {
	MessageID  string `json:"messageId"`
	Role       string `json:"role,omitempty"`
	SenderName string `json:"senderName,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
	Quote      string `json:"quote,omitempty"`
}
type ForwardedMessageItem struct {
	MessageID  string   `json:"messageId,omitempty"`
	Role       string   `json:"role,omitempty"`
	SenderName string   `json:"senderName,omitempty"`
	CreatedAt  string   `json:"createdAt,omitempty"`
	Text       string   `json:"text,omitempty"`
	MediaIDs   []string `json:"mediaIds,omitempty"`
}
type MessageForwardedFrom struct {
	BotID      string                 `json:"botId"`
	BotName    string                 `json:"botName,omitempty"`
	MessageID  string                 `json:"messageId,omitempty"`
	Role       string                 `json:"role,omitempty"`
	SenderName string                 `json:"senderName,omitempty"`
	CreatedAt  string                 `json:"createdAt,omitempty"`
	Text       string                 `json:"text,omitempty"`
	MediaIDs   []string               `json:"mediaIds,omitempty"`
	Comment    string                 `json:"comment,omitempty"`
	HasPayload bool                   `json:"hasPayload,omitempty"`
	Merged     bool                   `json:"merged,omitempty"`
	Items      []ForwardedMessageItem `json:"items,omitempty"`
}

func (f *MessageForwardedFrom) IsMerged() bool {
	return f != nil && (f.Merged || len(f.Items) > 0)
}

type ModelFallbackInfo struct {
	FromHarness     string `json:"fromHarness,omitempty"`
	FromModel       string `json:"fromModel,omitempty"`
	FromDisplayName string `json:"fromDisplayName,omitempty"`
	ToHarness       string `json:"toHarness,omitempty"`
	ToModel         string `json:"toModel,omitempty"`
	ToDisplayName   string `json:"toDisplayName,omitempty"`
	Tier            string `json:"tier,omitempty"`
	RoutineName     string `json:"routineName,omitempty"`
}

func (f *ModelFallbackInfo) HasContent() bool {
	if f == nil {
		return false
	}
	return strings.TrimSpace(f.FromModel) != "" ||
		strings.TrimSpace(f.FromDisplayName) != "" ||
		strings.TrimSpace(f.ToModel) != "" ||
		strings.TrimSpace(f.ToDisplayName) != "" ||
		strings.TrimSpace(f.FromHarness) != "" ||
		strings.TrimSpace(f.ToHarness) != "" ||
		strings.TrimSpace(f.Tier) != ""
}

func CloneModelFallbackInfo(in *ModelFallbackInfo) *ModelFallbackInfo {
	if in == nil || !in.HasContent() {
		return nil
	}
	cp := *in
	return &cp
}

const (
	NoticeSessionReset                 = "session_reset"
	NoticeSessionResetNone             = "session_reset_none"
	NoticeSessionCleared               = "session_cleared"
	NoticeSessionClearedNone           = "session_cleared_none"
	NoticeSessionErrorArchived         = "session_error_archived"
	NoticeTurnStopped                  = "turn_stopped"
	NoticeNoResponse                   = "no_response"
	NoticeExecutionInterruptedShutdown = "execution_interrupted_shutdown"
	NoticeHarnessSwitched              = "harness_switched"
	NoticeModeSwitched                 = "mode_switched"
	NoticeApprovalAllowedOnce          = "approval_allowed_once"
	NoticeApprovalAllowedSession       = "approval_allowed_session"
	NoticeApprovalRejected             = "approval_rejected"
	NoticeUpdateApprovalSuperseded     = "update_approval_superseded"
	NoticeUpdateApprovalExpired        = "update_approval_expired"
	NoticeUpdateApprovalCancelled      = "update_approval_cancelled"
	NoticeUpdateApplyCancelled         = "update_apply_cancelled"
	NoticeBackgroundTasksCompleted     = "background_tasks_completed"
	NoticeTaskFailed                   = "task_failed"
	NoticeTaskCancelled                = "task_cancelled"
	NoticeRoutineFailed                = "routine_failed"

	TaskReasonWaitingDeps             = "waiting_deps"
	TaskReasonWaitingDepOffline       = "waiting_dep_offline"
	TaskReasonHostOffline             = "host_offline"
	TaskReasonClusterRestartReconcile = "cluster_restart_reconcile"
	TaskReasonQuotaPaused             = "quota_paused"
	TaskReasonCancelledByUser         = "cancelled_by_user"
	TaskReasonCancelledStalled        = "cancelled_stalled"
	TaskReasonAutoStoppedSilent       = "auto_stopped_silent"
	TaskReasonFencedOrphan            = "fenced_orphan"
	TaskReasonDepFailed               = "dep_failed"
	TaskReasonDepCancelled            = "dep_cancelled"
	TaskReasonDepNotFound             = "dep_not_found"
	TaskReasonInterruptedShutdown     = "interrupted_shutdown"
	TaskReasonSecretTimeout           = "secret_timeout"
	TaskReasonSecretCancelled         = "secret_cancelled"
	TaskReasonTakeoverExited          = "takeover_exited"
	TaskReasonCardCancelled           = "card_cancelled"
)

type LocalizedNotice struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

func (n *LocalizedNotice) HasContent() bool {
	return n != nil && strings.TrimSpace(n.Code) != ""
}

func NewLocalizedNotice(code string, params map[string]string) *LocalizedNotice {
	c := strings.TrimSpace(code)
	if c == "" {
		return nil
	}
	var cleaned map[string]string
	for k, v := range params {
		k = strings.TrimSpace(k)
		if k == "" || v == "" {
			continue
		}
		if cleaned == nil {
			cleaned = make(map[string]string, len(params))
		}
		cleaned[k] = v
	}
	return &LocalizedNotice{Code: c, Params: cleaned}
}

func CloneLocalizedNotice(in *LocalizedNotice) *LocalizedNotice {
	if in == nil || !in.HasContent() {
		return nil
	}
	cp := LocalizedNotice{Code: strings.TrimSpace(in.Code)}
	if len(in.Params) > 0 {
		cp.Params = make(map[string]string, len(in.Params))
		for k, v := range in.Params {
			cp.Params[k] = v
		}
	}
	return &cp
}

func LocalizedNoticesEqual(a, b *LocalizedNotice) bool {
	if !a.HasContent() && !b.HasContent() {
		return true
	}
	if !a.HasContent() || !b.HasContent() {
		return false
	}
	if strings.TrimSpace(a.Code) != strings.TrimSpace(b.Code) || len(a.Params) != len(b.Params) {
		return false
	}
	for k, v := range a.Params {
		if b.Params[k] != v {
			return false
		}
	}
	return true
}

type ChatMessage struct {
	ID                     string                 `json:"id"`
	BotID                  string                 `json:"botId"`
	Role                   string                 `json:"role"`
	From                   string                 `json:"from,omitempty"`
	To                     string                 `json:"to,omitempty"`
	Text                   string                 `json:"text"`
	Media                  []MessageMedia         `json:"media,omitempty"`
	Stage                  *StageRef              `json:"stage,omitempty"`
	Card                   *ChatCard              `json:"card,omitempty"`
	NextSteps              *NextStepCard          `json:"nextSteps,omitempty"`
	ReplyTo                *MessageReplyTo        `json:"replyTo,omitempty"`
	ForwardedFrom          *MessageForwardedFrom  `json:"forwardedFrom,omitempty"`
	ModelFallback          *ModelFallbackInfo     `json:"modelFallback,omitempty"`
	Notice                 *LocalizedNotice       `json:"notice,omitempty"`
	SessionID              string                 `json:"sessionId,omitempty"`
	Turn                   int                    `json:"turn,omitempty"`
	Tools                  []string               `json:"tools,omitempty"`
	DurationMs             int64                  `json:"durationMs,omitempty"`
	GenerationDurationMs   int64                  `json:"generationDurationMs,omitempty"`
	CostUSD                float64                `json:"costUsd,omitempty"`
	InputTokens            int                    `json:"inputTokens,omitempty"`
	OutputTokens           int                    `json:"outputTokens,omitempty"`
	CacheReadTokens        int                    `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens       int                    `json:"cacheWriteTokens,omitempty"`
	ContextTokens          int                    `json:"contextTokens,omitempty"`
	FirstStepContextTokens int                    `json:"firstStepContextTokens,omitempty"`
	CacheHitRate           *float64               `json:"cacheHitRate,omitempty"`
	Rotation               *ContextRotationRecord `json:"rotation,omitempty"`
	ClientMsgID            string                 `json:"clientMsgId,omitempty"`
	OriginHost             string                 `json:"originHost,omitempty"`
	Steered                bool                   `json:"steered,omitempty"`
	BotReadAt              string                 `json:"botReadAt,omitempty"`
	ColdReason             ColdReason             `json:"coldReason,omitempty"`
	TaskID                 string                 `json:"taskId,omitempty"`
	Interrupted            bool                   `json:"interrupted,omitempty"`
	InterruptedReason      string                 `json:"interruptedReason,omitempty"`
	CreatedAt              string                 `json:"createdAt"`
}
type MessageStore struct {
	mu  sync.Mutex
	dir string
	seq atomic.Uint64
}

func NewMessageStore(dir string) (*MessageStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create messages dir %s: %w", dir, err)
	}
	return &MessageStore{dir: dir}, nil
}
func (s *MessageStore) fileFor(botID string) string {
	return filepath.Join(s.dir, botID+".jsonl")
}
func (s *MessageStore) Append(msg ChatMessage) (ChatMessage, error) {
	if msg.ID == "" {
		msg.ID = formatTimedSeqID("msg_", s.seq.Add(1))
	}
	if msg.CreatedAt == "" {
		msg.CreatedAt = formatFixedUTC(time.Now())
	}
	line, err := json.Marshal(msg)
	if err != nil {
		return msg, err
	}
	line = append(line, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.fileFor(msg.BotID), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return msg, err
	}
	defer f.Close()
	if _, err := f.Write(line); err != nil {
		return msg, err
	}
	return msg, nil
}
func safeJSONLNeedle(s string) ([]byte, bool) {
	if s == "" {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return nil, false
		}
	}
	return []byte(s), true
}

func (s *MessageStore) List(botID string, limit int) ([]ChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.fileFor(botID))
	if os.IsNotExist(err) {
		return []ChatMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	if limit > 0 {
		ring := make([]ChatMessage, limit)
		head, count := 0, 0
		for sc.Scan() {
			raw := sc.Bytes()
			if len(raw) == 0 {
				continue
			}
			var m ChatMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				continue
			}
			if m.Role == "internal" {
				continue
			}
			ring[head] = m
			head++
			if head == limit {
				head = 0
			}
			if count < limit {
				count++
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
		if count < limit {
			return ring[:count], nil
		}
		out := make([]ChatMessage, limit)
		n := copy(out, ring[head:])
		copy(out[n:], ring[:head])
		return out, nil
	}
	var all []ChatMessage
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var m ChatMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.Role == "internal" {
			continue
		}
		all = append(all, m)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return all, nil
}
func (s *MessageStore) ListCollab(botID, peerID string, limit int) ([]ChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.fileFor(botID))
	if os.IsNotExist(err) {
		return []ChatMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	peerTag := "bot:" + peerID
	peerNeedle, hasNeedle := safeJSONLNeedle(peerTag)
	out, sc := []ChatMessage{}, bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		if hasNeedle && !bytes.Contains(raw, peerNeedle) {
			continue
		}
		var m ChatMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if (m.Role == "bot_out" || m.Role == "bot_in") && (m.From == peerTag || m.To == peerTag) {
			out = append(out, m)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}
func (s *MessageStore) FindByClientMsgID(botID, clientMsgID string) (string, bool) {
	if s == nil {
		return "", false
	}
	botID = strings.TrimSpace(botID)
	clientMsgID = strings.TrimSpace(clientMsgID)
	if botID == "" || clientMsgID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.fileFor(botID))
	if err != nil {
		return "", false
	}
	defer f.Close()
	needle, hasNeedle := safeJSONLNeedle(clientMsgID)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		if hasNeedle && !bytes.Contains(raw, needle) {
			continue
		}
		var m ChatMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.ClientMsgID == clientMsgID && m.ID != "" {
			return m.ID, true
		}
	}
	return "", false
}
func (s *MessageStore) FindByID(botID, msgID string) (ChatMessage, bool) {
	if s == nil {
		return ChatMessage{}, false
	}
	botID = strings.TrimSpace(botID)
	msgID = strings.TrimSpace(msgID)
	if botID == "" || msgID == "" {
		return ChatMessage{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.fileFor(botID))
	if err != nil {
		return ChatMessage{}, false
	}
	defer f.Close()
	needle, hasNeedle := safeJSONLNeedle(msgID)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		if hasNeedle && !bytes.Contains(raw, needle) {
			continue
		}
		var m ChatMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.ID == msgID {
			return m, true
		}
	}
	return ChatMessage{}, false
}
