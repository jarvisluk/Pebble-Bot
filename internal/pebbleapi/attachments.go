package pebbleapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type AttachmentMetadata struct {
	Width          int      `json:"width,omitempty"`
	Height         int      `json:"height,omitempty"`
	LineCount      int      `json:"lineCount,omitempty"`
	PageCount      int      `json:"pageCount,omitempty"`
	CSVColumns     []string `json:"csvColumns,omitempty"`
	CSVRows        int      `json:"csvRows,omitempty"`
	ArchiveEntries []string `json:"archiveEntries,omitempty"`
	ArchiveCount   int      `json:"archiveCount,omitempty"`
	Summary        string   `json:"summary,omitempty"`
}
type AttachmentItem struct {
	ID        string             `json:"id"`
	BotID     string             `json:"botId"`
	SessionID string             `json:"sessionId,omitempty"`
	Filename  string             `json:"filename"`
	Kind      string             `json:"kind"`
	MimeType  string             `json:"mimeType"`
	Size      int64              `json:"size"`
	Status    string             `json:"status"`
	Meta      AttachmentMetadata `json:"meta,omitempty"`
	CreatedAt string             `json:"createdAt"`
}
type MaterializedAttachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Kind     string `json:"kind"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Summary  string `json:"summary,omitempty"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly"`
}

func (c *Client) ListAttachments(ctx context.Context, botID, sessionID string, limit int) ([]AttachmentItem, error) {
	bid := strings.TrimSpace(botID)
	zzIf(bid == "", func() { bid = c.SelfBotID() })
	if bid == "" {
		return nil, fmt.Errorf("botId is required")
	}
	q := url.Values{}
	if s := strings.TrimSpace(sessionID); s != "" {
		q.Set("sessionId", s)
	}
	zzIf(limit > 0, func() { q.Set("limit", strconv.Itoa(limit)) })
	path := "/api/bots/" + url.PathEscape(bid) + "/attachments"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	raw, err := c.DoJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Attachments []AttachmentItem `json:"attachments"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return resp.Attachments, nil
}
func (c *Client) MaterializeAttachment(ctx context.Context, botID, attachmentID string) (*MaterializedAttachment, error) {
	bid := strings.TrimSpace(botID)
	zzIf(bid == "", func() { bid = c.SelfBotID() })
	if bid == "" {
		return nil, fmt.Errorf("botId is required")
	}
	attID := strings.TrimSpace(attachmentID)
	if attID == "" {
		return nil, fmt.Errorf("attachmentId is required")
	}
	path := "/api/bots/" + url.PathEscape(bid) + "/attachments/" + url.PathEscape(attID) + "/materialize"
	raw, err := c.DoJSON(ctx, http.MethodPost, path, map[string]any{})
	if err != nil {
		return nil, err
	}
	var resp MaterializedAttachment
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
