package hub

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/state"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
)

var (
	diagHostnameOnce sync.Once
	diagHostnameVal  string
)

func cachedHostname() string {
	diagHostnameOnce.Do(func() {
		if hn, err := os.Hostname(); err == nil {
			diagHostnameVal = strings.TrimSpace(hn)
		}
	})
	return diagHostnameVal
}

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
	hostName := cachedHostname()
	if hostName == "" {
		hostName = hostID
	}
	h.diagLogs.Append(diaglog.Entry{Level: level, Source: "peer", SourceID: hostID, SourceName: hostName, Category: category, Message: msg, Fields: fields})
}
func (h *Hub) logCacheDiag(level, msg string, fields map[string]string) {
	if h == nil {
		return
	}
	h.LogDiag(level, "cache", msg, fields)
	if level == "warn" || level == "error" {
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			if v := fields[k]; v != "" {
				b.WriteByte(' ')
				b.WriteString(k)
				b.WriteByte('=')
				b.WriteString(v)
			}
		}
		log.Printf("[pebble] cache %s%s", msg, b.String())
	}
}
const coldReasonInstructionsUpdated = state.ColdReason("instructions_updated")

func coldTurnDiagLevel(reason state.ColdReason) string {
	switch state.NormalizeColdReason(string(reason)) {
	case state.ColdReasonNewSession,
		state.ColdReasonAutoRotated,
		state.ColdReasonAutoCompacted,
		state.ColdReasonModelSwitched,
		state.ColdReasonHarnessSwitched,
		state.ColdReasonCrossHostSuperseded,
		coldReasonInstructionsUpdated:
		return "info"
	default:
		return "warn"
	}
}
