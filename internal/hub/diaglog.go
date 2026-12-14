package hub

import (
	"bot-hub/internal/diaglog"
	"os"
	"strings"
)

func (h *Hub) DiagLogs() *diaglog.Store {
	if h == nil {
		return nil
	}
	return h.diagLogs
}

func (h *Hub) LogDiag(level, category, msg string, fields map[string]string) {
	if h == nil || h.diagLogs == nil {
		return
	}
	hostID := h.HostID()
	hostName := hostID
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		hostName = strings.TrimSpace(hn)
	}
	h.diagLogs.Append(diaglog.Entry{
		Level:      level,
		Source:     "hub",
		SourceID:   hostID,
		SourceName: hostName,
		Category:   category,
		Message:    msg,
		Fields:     fields,
	})
}
