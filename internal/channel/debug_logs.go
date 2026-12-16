package channel

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/hub"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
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
	lvl, hostID := diaglog.NormalizeLevel(level), s.selfHostID()
	hostName := hostID
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		hostName = strings.TrimSpace(hn)
	}
	st.Append(diaglog.Entry{Level: lvl, Source: "hub", SourceID: hostID, SourceName: hostName, Category: category, Message: msg, Fields: fields})
	zzIf(lvl == "warn" || lvl == "error", func() { log.Printf("[diag/%s][%s] %s %v", category, lvl, msg, fields) })
}
func (s *HTTPServer) localDiagHostName() string {
	hostID := s.selfHostID()
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	return hostID
}
func cloneEntryWithHub(e diaglog.Entry, hubName string) diaglog.Entry {
	cp := e
	cloned := make(map[string]string, len(e.Fields)+1)
	for k, v := range e.Fields {
		cloned[k] = v
	}
	if hubName != "" {
		cloned["hub"] = hubName
	}
	if len(cloned) > 0 {
		cp.Fields = cloned
	} else {
		cp.Fields = nil
	}
	return cp
}
func dedupeDiagEntries(entries []diaglog.Entry) []diaglog.Entry {
	if len(entries) <= 1 {
		return entries
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]diaglog.Entry, 0, len(entries))
	for _, e := range entries {
		key := fmt.Sprintf("%d|%s|%s|%s|%s|%s", e.TS, e.Source, e.SourceID, e.Category, e.Level, e.Message)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, e)
	}
	return out
}
func mergeDiagSources(groups ...[]diaglog.SourceSummary) []diaglog.SourceSummary {
	srcMap := make(map[string]*diaglog.SourceSummary)
	for _, group := range groups {
		for _, src := range group {
			key := src.Source + "|" + src.SourceID
			sum := srcMap[key]
			if sum == nil {
				cp := src
				srcMap[key] = &cp
				continue
			}
			if sum.SourceName == "" && src.SourceName != "" {
				sum.SourceName = src.SourceName
			}
			sum.Count += src.Count
			sum.ErrorCount += src.ErrorCount
			if src.LastTS > sum.LastTS {
				sum.LastTS = src.LastTS
			}
		}
	}
	out := make([]diaglog.SourceSummary, 0, len(srcMap))
	for _, sum := range srcMap {
		out = append(out, *sum)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastTS != out[j].LastTS {
			return out[i].LastTS > out[j].LastTS
		}
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].SourceID < out[j].SourceID
	})
	return out
}
func (s *HTTPServer) handleDebugLogsGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sinceSeq uint64
	if raw := strings.TrimSpace(q.Get("sinceSeq")); raw != "" {
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			sinceSeq = v
		}
	}
	var sinceTS int64
	if raw := strings.TrimSpace(q.Get("sinceTs")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			sinceTS = v
		}
	}
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	limit = min(limit, 1000)
	filter := diaglog.QueryFilter{
		Source:   q.Get("source"),
		SourceID: q.Get("sourceId"),
		Category: q.Get("category"),
		Level:    q.Get("level"),
		Query:    q.Get("q"),
		SinceSeq: sinceSeq,
		SinceTS:  sinceTS,
		Limit:    limit,
	}
	res := s.diagLogs().Query(filter)
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	if scope != "mesh" {
		writeJSON(w, http.StatusOK, map[string]any{"entries": res.Entries, "latestSeq": res.LatestSeq, "sources": res.Sources, "total": res.Total, "enabled": true})
		return
	}
	localHost := s.localDiagHostName()
	merged := make([]diaglog.Entry, 0, len(res.Entries))
	for _, e := range res.Entries {
		merged = append(merged, cloneEntryWithHub(e, localHost))
	}
	sourceGroups := [][]diaglog.SourceSummary{res.Sources}
	total := res.Total
	peersQueried := 0
	peerErrors := map[string]string{}
	if s.hub != nil {
		fanout := s.hub.QueryMeshPeerDiagLogs(r.Context(), hub.MeshDiagLogRequest{
			Source:   filter.Source,
			SourceID: filter.SourceID,
			Category: filter.Category,
			Level:    filter.Level,
			Query:    filter.Query,
			SinceTS:  filter.SinceTS,
			Limit:    min(limit, 200),
		})
		peersQueried = fanout.PeersQueried
		if fanout.PeerErrors != nil {
			peerErrors = fanout.PeerErrors
		}
		for _, pr := range fanout.Responses {
			if pr == nil {
				continue
			}
			merged = append(merged, pr.Entries...)
			sourceGroups = append(sourceGroups, pr.Sources)
			total += pr.Total
		}
	}
	merged = dedupeDiagEntries(merged)
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].TS != merged[j].TS {
			return merged[i].TS < merged[j].TS
		}
		return merged[i].Seq < merged[j].Seq
	})
	if len(merged) > limit {
		merged = merged[len(merged)-limit:]
	}
	mergedSources := mergeDiagSources(sourceGroups...)
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":      merged,
		"latestSeq":    res.LatestSeq,
		"sources":      mergedSources,
		"total":        total,
		"enabled":      true,
		"scope":        "mesh",
		"peersQueried": peersQueried,
		"peerErrors":   peerErrors,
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
	zzIf(len(req.Entries) > diaglog.MaxBatchEntries, func() { req.Entries = req.Entries[len(req.Entries)-diaglog.MaxBatchEntries:] })
	defaultSource := strings.TrimSpace(req.Source)
	zzIf(defaultSource == "", func() { defaultSource = strings.TrimSpace(r.Header.Get("X-Pebble-Client")) })
	defaultSourceID := strings.TrimSpace(req.SourceID)
	zzIf(defaultSourceID == "", func() { defaultSourceID = strings.TrimSpace(r.Header.Get("X-Pebble-Client-Id")) })
	defaultSourceName := strings.TrimSpace(req.SourceName)
	for i := range req.Entries {
		zzIf(strings.TrimSpace(req.Entries[i].Source) == "", func() { req.Entries[i].Source = defaultSource })
		zzIf(strings.TrimSpace(req.Entries[i].SourceID) == "", func() { req.Entries[i].SourceID = defaultSourceID })
		zzIf(strings.TrimSpace(req.Entries[i].SourceName) == "", func() { req.Entries[i].SourceName = defaultSourceName })
	}
	stored := s.diagLogs().AppendBatch(req.Entries)
	var latestSeq uint64
	zzIf(len(stored) > 0, func() { latestSeq = stored[len(stored)-1].Seq })
	writeJSON(w, http.StatusOK, map[string]any{"accepted": len(stored), "latestSeq": latestSeq})
}
func (s *HTTPServer) handleDebugLogsClear(w http.ResponseWriter, r *http.Request) {
	s.diagLogs().Clear()
	if r != nil && strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "mesh") {
		peersCleared := 0
		peerErrors := map[string]string{}
		if s.hub != nil {
			res := s.hub.ClearMeshPeerDiagLogs(r.Context())
			peersCleared = res.PeersCleared
			if res.PeerErrors != nil {
				peerErrors = res.PeerErrors
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"scope":        "mesh",
			"peersCleared": peersCleared,
			"peerErrors":   peerErrors,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
