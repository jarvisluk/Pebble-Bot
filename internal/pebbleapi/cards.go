package pebbleapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type CardField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Mono  bool   `json:"mono,omitempty"`
}
type CardOption struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Description string         `json:"description,omitempty"`
	Badge       string         `json:"badge,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
}
type CardSetting struct {
	Key     string `json:"key"`
	Target  string `json:"target,omitempty"`
	Label   string `json:"label,omitempty"`
	Harness string `json:"harness,omitempty"`
	Value   any    `json:"value,omitempty"`
}
type CardAction struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Style   string         `json:"style,omitempty"`
	Kind    string         `json:"kind,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}
type SendCardRequest struct {
	BotID          string        `json:"-"`
	Kind           string        `json:"kind,omitempty"`
	Badge          string        `json:"badge,omitempty"`
	Title          string        `json:"title"`
	Description    string        `json:"description,omitempty"`
	Scope          string        `json:"scope,omitempty"`
	TargetHost     string        `json:"targetHost,omitempty"`
	DeviceID       string        `json:"deviceId,omitempty"`
	NodeID         string        `json:"nodeId,omitempty"`
	Fields         []CardField   `json:"fields,omitempty"`
	Settings       []CardSetting `json:"settings,omitempty"`
	Options        []CardOption  `json:"options,omitempty"`
	SelectedOption string        `json:"selectedOption,omitempty"`
	Actions        []CardAction  `json:"actions,omitempty"`
	WakeOnResolve  *bool         `json:"wakeOnResolve,omitempty"`
	ContinuePrompt string        `json:"continuePrompt,omitempty"`
	TaskID         string        `json:"taskId,omitempty"`
}

func (c *Client) SendCard(ctx context.Context, req SendCardRequest) ([]byte, error) {
	if err := c.Check(CapCardSend, "send_card"); err != nil {
		return nil, err
	}
	target := c.ResolveBotID(req.BotID)
	if target == "" {
		return nil, errors.New("caller bot ID is unknown")
	}
	if strings.TrimSpace(req.Title) == "" {
		return nil, errors.New("title is required")
	}
	return c.DoJSON(ctx, http.MethodPost, "/api/bots/"+url.PathEscape(target)+"/cards", req)
}
