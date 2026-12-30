package hub

import (
	"bot-hub/internal/desktop"
	"encoding/json"
	"strconv"
)

// EventJSONAppender is implemented by strongly-typed hub event payloads that
// append their canonical JSON representation without encoding/json reflection.
type EventJSONAppender interface {
	AppendEventJSON(dst []byte) []byte
}

// TurnSteeredPayload is the strongly-typed payload for turn_steered events.
type TurnSteeredPayload struct {
	BotID          string `json:"botId"`
	TaskID         string `json:"taskId,omitempty"`
	MessageID      string `json:"messageId,omitempty"`
	QueueItemID    int64  `json:"queueItemId,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	Turn           int    `json:"turn,omitempty"`
	TurnID         string `json:"turnId,omitempty"`
	AfterMessageID string `json:"afterMessageId,omitempty"`
	StartedAt      int64  `json:"startedAt,omitempty"`
	Text           string `json:"text"`
}

// BotDeletedPayload is the strongly-typed payload for bot_deleted events.
type BotDeletedPayload struct {
	ID      string `json:"id"`
	Trashed bool   `json:"trashed,omitempty"`
}

// BotTrashUpdatedPayload is the strongly-typed payload for bot_trash_updated events.
type BotTrashUpdatedPayload struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

// ProjectsChangedPayload is the strongly-typed payload for projects_changed events.
type ProjectsChangedPayload struct {
	ProjectID string `json:"projectId,omitempty"`
	Action    string `json:"action"`
}

// SettingsChangedPayload is the strongly-typed payload for settings_changed events.
type SettingsChangedPayload struct {
	Section string `json:"section,omitempty"`
}

// QuestionsPayload is the strongly-typed payload for questions events.
type QuestionsPayload struct {
	Items []PendingQuestion `json:"items"`
}

// ApprovalsPayload is the strongly-typed payload for approvals events.
type ApprovalsPayload struct {
	Items []PendingApproval `json:"items"`
}

// SecretRequestsPayload is the strongly-typed payload for secret_requests events.
type SecretRequestsPayload struct {
	Items []PendingSecretRequest `json:"items"`
}

// TakeoverPayload is the strongly-typed payload for takeover events.
type TakeoverPayload struct {
	Items []desktop.TakeoverRequest `json:"items"`
}

// PushBotStatus implements push.BotStatusEvent for zero-allocation push dispatch.
func (s BotStatus) PushBotStatus() (id, name, avatar, color, status string, busy, isBusy, running bool, queued int) {
	return s.ID, s.Name, s.Avatar, s.Color, "", s.Busy, false, false, int(s.Queued)
}

// PushToolUse implements push.ToolUseEvent for zero-allocation push dispatch.
func (p liveToolUseMinimalPayload) PushToolUse() (botID, tool string) {
	return p.BotID, p.Tool
}

// PushToolUse implements push.ToolUseEvent for zero-allocation push dispatch.
func (p liveToolUseDetailPayload) PushToolUse() (botID, tool string) {
	return p.BotID, p.Tool
}

// PushTaskToolUse implements push.TaskToolUseEvent for zero-allocation push dispatch.
func (p taskToolUsePayload) PushTaskToolUse() (botID, taskID, tool, alias, taskAlias, title string) {
	return p.BotID, p.TaskID, p.Tool, "", "", ""
}

func appendTurnSteeredPayloadJSON(dst []byte, p *TurnSteeredPayload) []byte {
	dst = append(dst, `{"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	if p.TaskID != "" {
		dst = append(dst, `,"taskId":`...)
		dst = appendJSONStringSSE(dst, p.TaskID)
	}
	if p.MessageID != "" {
		dst = append(dst, `,"messageId":`...)
		dst = appendJSONStringSSE(dst, p.MessageID)
	}
	if p.QueueItemID != 0 {
		dst = append(dst, `,"queueItemId":`...)
		dst = strconv.AppendInt(dst, p.QueueItemID, 10)
	}
	if p.SessionID != "" {
		dst = append(dst, `,"sessionId":`...)
		dst = appendJSONStringSSE(dst, p.SessionID)
	}
	if p.Turn != 0 {
		dst = append(dst, `,"turn":`...)
		dst = strconv.AppendInt(dst, int64(p.Turn), 10)
	}
	if p.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONStringSSE(dst, p.TurnID)
	}
	if p.AfterMessageID != "" {
		dst = append(dst, `,"afterMessageId":`...)
		dst = appendJSONStringSSE(dst, p.AfterMessageID)
	}
	if p.StartedAt != 0 {
		dst = append(dst, `,"startedAt":`...)
		dst = strconv.AppendInt(dst, p.StartedAt, 10)
	}
	dst = append(dst, `,"text":`...)
	dst = appendJSONStringSSE(dst, p.Text)
	dst = append(dst, '}')
	return dst
}

func appendBotDeletedPayloadJSON(dst []byte, p *BotDeletedPayload) []byte {
	dst = append(dst, `{"id":`...)
	dst = appendJSONStringSSE(dst, p.ID)
	if p.Trashed {
		dst = append(dst, `,"trashed":true`...)
	}
	dst = append(dst, '}')
	return dst
}

func appendBotTrashUpdatedPayloadJSON(dst []byte, p *BotTrashUpdatedPayload) []byte {
	dst = append(dst, `{"id":`...)
	dst = appendJSONStringSSE(dst, p.ID)
	dst = append(dst, `,"action":`...)
	dst = appendJSONStringSSE(dst, p.Action)
	dst = append(dst, '}')
	return dst
}

func appendProjectsChangedPayloadJSON(dst []byte, p *ProjectsChangedPayload) []byte {
	dst = append(dst, '{')
	if p.ProjectID != "" {
		dst = append(dst, `"projectId":`...)
		dst = appendJSONStringSSE(dst, p.ProjectID)
		dst = append(dst, ',')
	}
	dst = append(dst, `"action":`...)
	dst = appendJSONStringSSE(dst, p.Action)
	dst = append(dst, '}')
	return dst
}

func appendSettingsChangedPayloadJSON(dst []byte, p *SettingsChangedPayload) []byte {
	if p.Section == "" {
		return append(dst, '{', '}')
	}
	dst = append(dst, `{"section":`...)
	dst = appendJSONStringSSE(dst, p.Section)
	dst = append(dst, '}')
	return dst
}

// AppendEventJSON implements EventJSONAppender for strongly-typed payloads.
func (p TurnSteeredPayload) AppendEventJSON(dst []byte) []byte {
	return appendTurnSteeredPayloadJSON(dst, &p)
}
func (p BotDeletedPayload) AppendEventJSON(dst []byte) []byte {
	return appendBotDeletedPayloadJSON(dst, &p)
}
func (p BotTrashUpdatedPayload) AppendEventJSON(dst []byte) []byte {
	return appendBotTrashUpdatedPayloadJSON(dst, &p)
}
func (p ProjectsChangedPayload) AppendEventJSON(dst []byte) []byte {
	return appendProjectsChangedPayloadJSON(dst, &p)
}
func (p SettingsChangedPayload) AppendEventJSON(dst []byte) []byte {
	return appendSettingsChangedPayloadJSON(dst, &p)
}
func (p liveTurnChunkPayload) AppendEventJSON(dst []byte) []byte {
	return appendLiveTurnChunkPayloadJSON(dst, &p)
}
func (p liveToolUseDetailPayload) AppendEventJSON(dst []byte) []byte {
	return appendLiveToolUseDetailPayloadJSON(dst, &p)
}
func (p liveUsagePayload) AppendEventJSON(dst []byte) []byte {
	return appendLiveUsagePayloadJSON(dst, &p)
}
func (p taskChunkPayload) AppendEventJSON(dst []byte) []byte {
	return appendTaskChunkPayloadJSON(dst, &p)
}
func (p taskToolUsePayload) AppendEventJSON(dst []byte) []byte {
	return appendTaskToolUsePayloadJSON(dst, &p)
}

// AppendEventPayloadFast appends the canonical JSON encoding of a known
// strongly-typed event payload (or simple map[string]any) to dst without
// encoding/json reflection. Returns (dst, false) for unsupported payloads.
func AppendEventPayloadFast(dst []byte, payload any) ([]byte, bool) {
	baseLen := len(dst)
	switch p := payload.(type) {
	case liveTurnChunkPayload:
		return appendLiveTurnChunkPayloadJSON(dst, &p), true
	case *liveTurnChunkPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendLiveTurnChunkPayloadJSON(dst, p), true
	case liveToolUseMinimalPayload:
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"tool":`...)
		dst = appendJSONStringSSE(dst, p.Tool)
		return append(dst, '}'), true
	case *liveToolUseMinimalPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"tool":`...)
		dst = appendJSONStringSSE(dst, p.Tool)
		return append(dst, '}'), true
	case liveToolUseDetailPayload:
		return appendLiveToolUseDetailPayloadJSON(dst, &p), true
	case *liveToolUseDetailPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendLiveToolUseDetailPayloadJSON(dst, p), true
	case liveTurnPlanPayload:
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONStringSSE(dst, p.TurnID)
		dst = append(dst, `,"sessionId":`...)
		dst = appendJSONStringSSE(dst, p.SessionID)
		dst = append(dst, `,"turn":`...)
		dst = strconv.AppendInt(dst, int64(p.Turn), 10)
		dst = append(dst, `,"startedAt":`...)
		dst = strconv.AppendInt(dst, p.StartedAt, 10)
		if p.AfterMessageID != "" {
			dst = append(dst, `,"afterMessageId":`...)
			dst = appendJSONStringSSE(dst, p.AfterMessageID)
		}
		dst = append(dst, `,"plan":`...)
		dst = appendLiveTurnPlanJSON(dst, p.Plan)
		return append(dst, '}'), true
	case *liveTurnPlanPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONStringSSE(dst, p.TurnID)
		dst = append(dst, `,"sessionId":`...)
		dst = appendJSONStringSSE(dst, p.SessionID)
		dst = append(dst, `,"turn":`...)
		dst = strconv.AppendInt(dst, int64(p.Turn), 10)
		dst = append(dst, `,"startedAt":`...)
		dst = strconv.AppendInt(dst, p.StartedAt, 10)
		if p.AfterMessageID != "" {
			dst = append(dst, `,"afterMessageId":`...)
			dst = appendJSONStringSSE(dst, p.AfterMessageID)
		}
		dst = append(dst, `,"plan":`...)
		dst = appendLiveTurnPlanJSON(dst, p.Plan)
		return append(dst, '}'), true
	case ResyncRequiredPayload:
		dst = append(dst, `{"epoch":`...)
		dst = appendJSONStringSSE(dst, p.Epoch)
		dst = append(dst, `,"latestSeq":`...)
		dst = strconv.AppendUint(dst, p.LatestSeq, 10)
		dst = append(dst, `,"reason":`...)
		dst = appendJSONStringSSE(dst, p.Reason)
		return append(dst, '}'), true
	case *ResyncRequiredPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		dst = append(dst, `{"epoch":`...)
		dst = appendJSONStringSSE(dst, p.Epoch)
		dst = append(dst, `,"latestSeq":`...)
		dst = strconv.AppendUint(dst, p.LatestSeq, 10)
		dst = append(dst, `,"reason":`...)
		dst = appendJSONStringSSE(dst, p.Reason)
		return append(dst, '}'), true
	case liveUsagePayload:
		return appendLiveUsagePayloadJSON(dst, &p), true
	case *liveUsagePayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendLiveUsagePayloadJSON(dst, p), true
	case taskChunkPayload:
		return appendTaskChunkPayloadJSON(dst, &p), true
	case *taskChunkPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendTaskChunkPayloadJSON(dst, p), true
	case taskToolUsePayload:
		return appendTaskToolUsePayloadJSON(dst, &p), true
	case *taskToolUsePayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendTaskToolUsePayloadJSON(dst, p), true
	case TurnSteeredPayload:
		return appendTurnSteeredPayloadJSON(dst, &p), true
	case *TurnSteeredPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendTurnSteeredPayloadJSON(dst, p), true
	case BotDeletedPayload:
		return appendBotDeletedPayloadJSON(dst, &p), true
	case *BotDeletedPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendBotDeletedPayloadJSON(dst, p), true
	case BotTrashUpdatedPayload:
		return appendBotTrashUpdatedPayloadJSON(dst, &p), true
	case *BotTrashUpdatedPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendBotTrashUpdatedPayloadJSON(dst, p), true
	case ProjectsChangedPayload:
		return appendProjectsChangedPayloadJSON(dst, &p), true
	case *ProjectsChangedPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendProjectsChangedPayloadJSON(dst, p), true
	case SettingsChangedPayload:
		return appendSettingsChangedPayloadJSON(dst, &p), true
	case *SettingsChangedPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendSettingsChangedPayloadJSON(dst, p), true
	case BotReadPayload:
		return appendBotReadPayloadJSON(dst, &p), true
	case *BotReadPayload:
		if p == nil {
			return append(dst, "null"...), true
		}
		return appendBotReadPayloadJSON(dst, p), true
	case EventJSONAppender:
		if p == nil {
			return append(dst, "null"...), true
		}
		return p.AppendEventJSON(dst), true
	case nil:
		return append(dst, "null"...), true
	case map[string]any:
		out, ok := appendSimpleMapJSON(dst, p)
		if !ok {
			return dst[:baseLen], false
		}
		return out, true
	default:
		return dst[:baseLen], false
	}
}

// MarshalEventPayloadJSON encodes payload to a fresh byte slice, bypassing
// encoding/json reflection for strongly-typed hub event payloads.
func appendBotReadPayloadJSON(dst []byte, p *BotReadPayload) []byte {
	dst = append(dst, `{"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	if p.LastReadAt != "" {
		dst = append(dst, `,"lastReadAt":`...)
		dst = appendJSONStringSSE(dst, p.LastReadAt)
	}
	if p.LastReadMsgID != "" {
		dst = append(dst, `,"lastReadMsgId":`...)
		dst = appendJSONStringSSE(dst, p.LastReadMsgID)
	}
	if p.FirstUnreadMsgID != "" {
		dst = append(dst, `,"firstUnreadMsgId":`...)
		dst = appendJSONStringSSE(dst, p.FirstUnreadMsgID)
	}
	dst = append(dst, `,"unreadCount":`...)
	dst = strconv.AppendInt(dst, int64(p.UnreadCount), 10)
	if p.ManualUnread {
		dst = append(dst, `,"manualUnread":true`...)
	}
	return append(dst, '}')
}

func MarshalEventPayloadJSON(payload any) ([]byte, error) {
	bp := sseSuffixBufPool.Get().(*[]byte)
	if out, ok := AppendEventPayloadFast((*bp)[:0], payload); ok {
		res := make([]byte, len(out))
		copy(res, out)
		if cap(out) <= 64*1024 {
			*bp = out[:0]
			sseSuffixBufPool.Put(bp)
		}
		return res, nil
	}
	*bp = (*bp)[:0]
	sseSuffixBufPool.Put(bp)
	return json.Marshal(payload)
}
