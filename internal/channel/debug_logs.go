package channel

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"bot-hub/internal/diaglog"
)

func (s *HTTPServer) diagLogs() *diaglog.Store {
	if s == nil {
		return nil
	}
	if s.hub != nil && s.hub.DiagLogs() != nil {
		return s.hub.DiagLogs()
	}
	s.diagLogsOnce.Do(func() {
		s.fallbackDiagLogs = diaglog.NewStore("", diaglog.DefaultCapacity)
	})
	return s.fallbackDiagLogs
}

func (s *HTTPServer) logDiag(level, category, msg string, fields map[string]string) {
	st := s.diagLogs()
	if st == nil {
		return
	}
	lvl := diaglog.NormalizeLevel(level)
	hostID := s.selfHostID()
	hostName := hostID
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		hostName = strings.TrimSpace(hn)
	}
	st.Append(diaglog.Entry{
		Level:      lvl,
		Source:     "hub",
		SourceID:   hostID,
		SourceName: hostName,
		Category:   category,
		Message:    msg,
		Fields:     fields,
	})
	if lvl == "warn" || lvl == "error" {
		log.Printf("[diag/%s][%s] %s %v", category, lvl, msg, fields)
	}
}

func (s *HTTPServer) handleDebugLogsGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sinceSeq uint64
	if raw := strings.TrimSpace(q.Get("sinceSeq")); raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			sinceSeq = v
		}
	}
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	res := s.diagLogs().Query(diaglog.QueryFilter{
		Source:   q.Get("source"),
		SourceID: q.Get("sourceId"),
		Category: q.Get("category"),
		Level:    q.Get("level"),
		Query:    q.Get("q"),
		SinceSeq: sinceSeq,
		Limit:    limit,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":   res.Entries,
		"latestSeq": res.LatestSeq,
		"sources":   res.Sources,
		"total":     res.Total,
		"enabled":   true,
	})
}

func (s *HTTPServer) handleDebugLogsPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var req struct {
		Source     string          `json:"source"`
		SourceID   string          `json:"sourceId"`
		SourceName string          `json:"sourceName"`
		Entries    []diaglog.Entry `json:"entries"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid debug log payload"})
		return
	}
	if len(req.Entries) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"accepted": 0})
		return
	}
	if len(req.Entries) > diaglog.MaxBatchEntries {
		req.Entries = req.Entries[len(req.Entries)-diaglog.MaxBatchEntries:]
	}
	defaultSource := strings.TrimSpace(req.Source)
	if defaultSource == "" {
		defaultSource = strings.TrimSpace(r.Header.Get("X-Pebble-Client"))
	}
	defaultSourceID := strings.TrimSpace(req.SourceID)
	if defaultSourceID == "" {
		defaultSourceID = strings.TrimSpace(r.Header.Get("X-Pebble-Client-Id"))
	}
	defaultSourceName := strings.TrimSpace(req.SourceName)
	for i := range req.Entries {
		if strings.TrimSpace(req.Entries[i].Source) == "" {
			req.Entries[i].Source = defaultSource
		}
		if strings.TrimSpace(req.Entries[i].SourceID) == "" {
			req.Entries[i].SourceID = defaultSourceID
		}
		if strings.TrimSpace(req.Entries[i].SourceName) == "" {
			req.Entries[i].SourceName = defaultSourceName
		}
	}
	stored := s.diagLogs().AppendBatch(req.Entries)
	var latestSeq uint64
	if len(stored) > 0 {
		latestSeq = stored[len(stored)-1].Seq
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accepted":  len(stored),
		"latestSeq": latestSeq,
	})
}

func (s *HTTPServer) handleDebugLogsClear(w http.ResponseWriter, _ *http.Request) {
	s.diagLogs().Clear()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
