package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type WakeupWaitTarget struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"`
	BotID   string `json:"botId,omitempty"`
	Done    bool   `json:"done,omitempty"`
	MinTurn int    `json:"minTurn,omitempty"`
}

type ScheduleWakeupRequest struct {
	TargetKind  string             `json:"targetKind,omitempty"`
	TargetID    string             `json:"targetId,omitempty"`
	WaitTargets []WakeupWaitTarget `json:"waitTargets,omitempty"`
	WaitMode    string             `json:"waitMode,omitempty"`
	DelaySec    int                `json:"delaySec,omitempty"`
	FireAt      string             `json:"fireAt,omitempty"`
	TimeoutSec  int                `json:"timeoutSec,omitempty"`
	TimeoutAt   string             `json:"timeoutAt,omitempty"`
	Prompt      string             `json:"prompt"`
	PassSummary *bool              `json:"passSummary,omitempty"`
}

type ListWakeupsRequest struct {
	TargetKind string
	TargetID   string
	Status     string
	Limit      int
}

func (c *Client) ScheduleWakeup(ctx context.Context, req ScheduleWakeupRequest) ([]byte, error) {
	if err := c.Check(CapBotSend, "wakeup_schedule"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, errors.New("prompt is required")
	}
	payload := map[string]any{
		"prompt": strings.TrimSpace(req.Prompt),
	}
	if tk := strings.TrimSpace(req.TargetKind); tk != "" {
		payload["targetKind"] = tk
	}
	targetID := strings.TrimSpace(req.TargetID)
	if targetID == "" && (strings.TrimSpace(req.TargetKind) == "" || strings.EqualFold(strings.TrimSpace(req.TargetKind), "bot")) {
		targetID = c.selfBotID
	}
	if targetID != "" {
		payload["targetId"] = targetID
	}
	if len(req.WaitTargets) > 0 {
		payload["waitTargets"] = req.WaitTargets
	}
	if wm := strings.TrimSpace(req.WaitMode); wm != "" {
		payload["waitMode"] = wm
	}
	if req.DelaySec > 0 {
		payload["delaySec"] = req.DelaySec
	}
	if fa := strings.TrimSpace(req.FireAt); fa != "" {
		payload["fireAt"] = fa
	}
	if req.TimeoutSec > 0 {
		payload["timeoutSec"] = req.TimeoutSec
	}
	if ta := strings.TrimSpace(req.TimeoutAt); ta != "" {
		payload["timeoutAt"] = ta
	}
	if req.PassSummary != nil {
		payload["passSummary"] = *req.PassSummary
	}
	if c.selfBotID != "" {
		payload["createdByBotId"] = c.selfBotID
	}
	if c.taskID != "" {
		payload["createdByTaskId"] = c.taskID
	}
	qb := newQueryPathBuilder("/api/wakeups")
	qb.Add("callerBotId", c.selfBotID)
	return c.DoJSON(ctx, http.MethodPost, qb.String(), payload)
}

func (c *Client) ListWakeups(ctx context.Context, req ListWakeupsRequest) ([]byte, error) {
	if err := c.Check(CapSessionRead, "wakeup_list"); err != nil {
		return nil, err
	}
	qb := newQueryPathBuilder("/api/wakeups")
	qb.Add("targetKind", strings.TrimSpace(req.TargetKind))
	qb.Add("targetId", strings.TrimSpace(req.TargetID))
	qb.Add("status", strings.TrimSpace(req.Status))
	qb.AddInt("limit", req.Limit)
	qb.Add("callerBotId", c.selfBotID)
	return c.DoJSON(ctx, http.MethodGet, qb.String(), nil)
}

func (c *Client) CancelWakeup(ctx context.Context, id string) ([]byte, error) {
	if err := c.Check(CapBotSend, "wakeup_cancel"); err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("wakeup id is required")
	}
	qb := newQueryPathBuilder("/api/wakeups/" + url.PathEscape(id))
	qb.Add("callerBotId", c.selfBotID)
	return c.DoJSON(ctx, http.MethodDelete, qb.String(), nil)
}
