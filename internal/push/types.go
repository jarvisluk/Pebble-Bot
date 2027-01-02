package push

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
)

var (
	ErrInvalidToken        = errors.New("push token invalid or unregistered")
	ErrNotConfigured       = errors.New("push sender not configured")
	ErrUnsupportedPlatform = errors.New("push platform unsupported by sender")
	ErrTransient           = errors.New("transient push delivery error")
)

// DeliveryError carries structured error classification for APNs and push relay failures
// so Manager can expose actionable lastPushError diagnostics without string guessing.
type DeliveryError struct {
	Code     string
	Provider string
	Message  string
	Err      error
}

func (e *DeliveryError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *DeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// PushErrorStatus represents the most recent non-token push delivery or
// configuration error (such as an invalid APNs key or unreachable push relay).
// It is cleared automatically on the next successful push delivery.
type PushErrorStatus struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Provider   string `json:"provider"`
	OccurredAt string `json:"occurredAt"`
}

func isRetryablePushError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrUnsupportedPlatform) || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrTransient) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return isRetryablePushError(urlErr.Err)
	}
	return false
}

type DiagLogFunc func(level, category, msg string, fields map[string]string)

type PushType string

const PushTypeAlert, PushTypeLiveActivity PushType = "alert", "liveactivity"

type SendRequest struct {
	Platform, Env, BundleID string
	PushType                PushType
	Topic, Token            string
	Priority                int
	CollapseID              string
	Payload                 any
}
type Sender interface {
	Send(ctx context.Context, req SendRequest) error
	Mode() string
}
type PlatformFilter interface {
	SupportsPlatform(platform string) bool
}
type Status struct {
	Configured    bool             `json:"configured"`
	Mode          string           `json:"mode"`
	DeviceCount   int              `json:"deviceCount"`
	LastPushError *PushErrorStatus `json:"lastPushError,omitempty"`
}

// SystemAlertPushPayload describes a deduplicated system-level anomaly push
// dispatched when a system alert first triggers or escalates.
type SystemAlertPushPayload struct {
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Loc         *PushLoc `json:"loc,omitempty"`
	Level       string   `json:"level,omitempty"` // "active" | "time-sensitive"
	CollapseID  string   `json:"collapseId"`
	DeepLink    string   `json:"deepLink"`
	DedupKey    string   `json:"dedupKey"`
	DedupPrefix string   `json:"dedupPrefix,omitempty"`
}
type LiveActivitySubBotItem struct {
	TaskID     string `json:"taskId"`
	Label      string `json:"label"`
	Avatar     string `json:"avatar,omitempty"`
	Color      string `json:"color,omitempty"`
	Phase      string `json:"phase"`
	StatusText string `json:"statusText"`
}
type LiveActivityBotItem struct {
	BotID              string   `json:"botId"`
	BotName            string   `json:"botName"`
	BotAvatar          string   `json:"botAvatar,omitempty"`
	BotColor           string   `json:"botColor,omitempty"`
	Phase              string   `json:"phase"`
	StatusText         string   `json:"statusText"`
	StartedAt          float64  `json:"startedAt"`
	Summary            string   `json:"summary,omitempty"`
	RecentTools        []string `json:"recentTools,omitempty"`
	ActiveSubBotCount  int      `json:"activeSubBotCount,omitempty"`
	BlockedSubBotCount int      `json:"blockedSubBotCount,omitempty"`
}
type LiveActivityContentState struct {
	Phase               string                   `json:"phase"`
	StatusText          string                   `json:"statusText"`
	StepCount           int                      `json:"stepCount"`
	StartedAt           float64                  `json:"startedAt"`
	Summary             string                   `json:"summary,omitempty"`
	TakeoverReason      string                   `json:"takeoverReason,omitempty"`
	TakeoverTarget      string                   `json:"takeoverTarget,omitempty"`
	TakeoverCount       int                      `json:"takeoverCount,omitempty"`
	ActiveTaskCount     int                      `json:"activeTaskCount,omitempty"`
	QueuedCount         int                      `json:"queuedCount,omitempty"`
	RecentTools         []string                 `json:"recentTools,omitempty"`
	BotID               string                   `json:"botId,omitempty"`
	BotName             string                   `json:"botName,omitempty"`
	BotAvatar           string                   `json:"botAvatar,omitempty"`
	BotColor            string                   `json:"botColor,omitempty"`
	TargetName          string                   `json:"targetName,omitempty"`
	Bots                []LiveActivityBotItem    `json:"bots,omitempty"`
	TotalActiveBots     int                      `json:"totalActiveBots,omitempty"`
	SubBots             []LiveActivitySubBotItem `json:"subBots,omitempty"`
	OverflowSubBotCount int                      `json:"overflowSubBotCount,omitempty"`
	BlockedSubBotCount  int                      `json:"blockedSubBotCount,omitempty"`
}
type LiveActivityAttributes struct {
	Kind       string `json:"kind"`
	BotID      string `json:"botId,omitempty"`
	BotName    string `json:"botName,omitempty"`
	BotAvatar  string `json:"botAvatar,omitempty"`
	BotColor   string `json:"botColor,omitempty"`
	Target     string `json:"target,omitempty"`
	TargetName string `json:"targetName,omitempty"`
}
type BotProfile struct {
	ID, Name, Avatar, Color string
	Index                   int
}
type BotLookupFunc func(botID string) (BotProfile, bool)
type TaskProfile struct {
	ID, BotID, Alias, Title string
}
type TaskLookupFunc func(taskID string) (TaskProfile, bool)
type HostLookupFunc func(hostID string) string
type APSAlert struct {
	Title    string `json:"title,omitempty"`
	Subtitle string `json:"subtitle,omitempty"`
	Body     string `json:"body,omitempty"`
}
type APSBody struct {
	Alert             *APSAlert                 `json:"alert,omitempty"`
	Badge             *int                      `json:"badge,omitempty"`
	Sound             string                    `json:"sound,omitempty"`
	InterruptionLevel string                    `json:"interruption-level,omitempty"`
	MutableContent    int                       `json:"mutable-content,omitempty"`
	ThreadID          string                    `json:"thread-id,omitempty"`
	Event             string                    `json:"event,omitempty"`
	AttributesType    string                    `json:"attributes-type,omitempty"`
	Attributes        *LiveActivityAttributes   `json:"attributes,omitempty"`
	ContentState      *LiveActivityContentState `json:"content-state,omitempty"`
	Timestamp         int64                     `json:"timestamp,omitempty"`
	DismissalDate     int64                     `json:"dismissal-date,omitempty"`
}
type APNSPayload struct {
	APS       APSBody  `json:"aps"`
	DeepLink  string   `json:"deepLink,omitempty"`
	BotID     string   `json:"botId,omitempty"`
	BotName   string   `json:"botName,omitempty"`
	BotAvatar string   `json:"botAvatar,omitempty"`
	BotColor  string   `json:"botColor,omitempty"`
	TaskID    string   `json:"taskId,omitempty"`
	TaskLabel string   `json:"taskLabel,omitempty"`
	Target    string   `json:"target,omitempty"`
	Kind      string   `json:"kind,omitempty"`
	Loc       *PushLoc `json:"loc,omitempty"`
}

// ToolUseEvent is optionally implemented by strongly-typed tool_use payloads
// so Manager can consume them directly without JSON marshal/unmarshal round-trips.
type ToolUseEvent interface {
	PushToolUse() (botID, tool string)
}

// TaskToolUseEvent is optionally implemented by strongly-typed task_tool_use
// payloads so Manager can consume them directly without JSON round-trips.
type TaskToolUseEvent interface {
	PushTaskToolUse() (botID, taskID, tool, alias, taskAlias, title string)
}

// BotStatusEvent is optionally implemented by strongly-typed bot_status
// payloads so Manager can consume them directly without JSON round-trips.
type BotStatusEvent interface {
	PushBotStatus() (id, name, avatar, color, status string, busy, isBusy, running bool, queued int)
}
