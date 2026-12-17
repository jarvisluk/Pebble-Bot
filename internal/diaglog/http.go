// GENERATED FROM pebble-kit/diaglog/http.go
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

package diaglog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const DefaultMaxPostBodyBytes int64 = 256 << 10

// MeshQueryRequest describes a fan-out diagnostic log query sent to remote mesh peers.
type MeshQueryRequest struct {
	Source   string
	SourceID string
	Category string
	Level    string
	Query    string
	SinceTS  int64
	Limit    int
}

// MeshQueryResponse is a single remote peer's diagnostic log query result.
type MeshQueryResponse struct {
	Entries []Entry
	Sources []SourceSummary
	Total   int
}

// MeshQueryResult aggregates fan-out query responses from mesh peers.
type MeshQueryResult struct {
	Responses    []*MeshQueryResponse
	PeersQueried int
	PeerErrors   map[string]string
}

// MeshClearResult aggregates fan-out clear responses from mesh peers.
type MeshClearResult struct {
	PeersCleared int
	PeerErrors   map[string]string
}

// MeshHooks optionally enables scope=mesh fan-out query and clear on HTTPHandler.
type MeshHooks struct {
	LocalHostName func() string
	QueryMesh     func(ctx context.Context, req MeshQueryRequest) MeshQueryResult
	ClearMesh     func(ctx context.Context) MeshClearResult
}

// HTTPHandlerConfig configures a shared /api/debug/logs HTTPHandler.
type HTTPHandlerConfig struct {
	Store            func() *Store
	MaxPostBodyBytes int64
	Mesh             *MeshHooks
}

// HTTPHandler serves GET, POST, and DELETE /api/debug/logs backed by a Store.
type HTTPHandler struct {
	storeFn          func() *Store
	maxPostBodyBytes int64
	mesh             *MeshHooks
}

// NewHTTPHandler constructs a reusable HTTPHandler for diagnostic logs.
func NewHTTPHandler(cfg HTTPHandlerConfig) *HTTPHandler {
	maxBytes := cfg.MaxPostBodyBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxPostBodyBytes
	}
	return &HTTPHandler{
		storeFn:          cfg.Store,
		maxPostBodyBytes: maxBytes,
		mesh:             cfg.Mesh,
	}
}

func (h *HTTPHandler) store() *Store {
	if h == nil || h.storeFn == nil {
		return nil
	}
	return h.storeFn()
}

// HandleGet serves GET /api/debug/logs with optional scope=mesh fan-out.
func (h *HTTPHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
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

	filter := QueryFilter{
		Source:   q.Get("source"),
		SourceID: q.Get("sourceId"),
		Category: q.Get("category"),
		Level:    q.Get("level"),
		Query:    q.Get("q"),
		SinceSeq: sinceSeq,
		SinceTS:  sinceTS,
		Limit:    limit,
	}
	res := h.store().Query(filter)
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	if scope != "mesh" || h.mesh == nil {
		writeDiagJSON(w, http.StatusOK, map[string]any{
			"entries":   res.Entries,
			"latestSeq": res.LatestSeq,
			"sources":   res.Sources,
			"total":     res.Total,
			"enabled":   true,
		})
		return
	}

	localHost := ""
	if h.mesh.LocalHostName != nil {
		localHost = h.mesh.LocalHostName()
	}
	merged := make([]Entry, 0, len(res.Entries))
	for _, e := range res.Entries {
		merged = append(merged, CloneEntryWithHub(e, localHost))
	}
	sourceGroups := [][]SourceSummary{res.Sources}
	total := res.Total
	peersQueried := 0
	peerErrors := map[string]string{}
	if h.mesh.QueryMesh != nil {
		fanout := h.mesh.QueryMesh(r.Context(), MeshQueryRequest{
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
	merged = DedupeEntries(merged)
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].TS != merged[j].TS {
			return merged[i].TS < merged[j].TS
		}
		return merged[i].Seq < merged[j].Seq
	})
	if len(merged) > limit {
		merged = merged[len(merged)-limit:]
	}
	mergedSources := MergeSources(sourceGroups...)
	writeDiagJSON(w, http.StatusOK, map[string]any{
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

// HandlePost serves POST /api/debug/logs with body size guard and client header fallbacks.
func (h *HTTPHandler) HandlePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxPostBodyBytes)
	var req struct {
		Source     string  `json:"source"`
		SourceID   string  `json:"sourceId"`
		SourceName string  `json:"sourceName"`
		Entries    []Entry `json:"entries"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeDiagJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "debug log payload too large"})
			return
		}
		writeDiagJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid debug log payload"})
		return
	}
	if len(req.Entries) == 0 {
		writeDiagJSON(w, http.StatusOK, map[string]any{"accepted": 0})
		return
	}
	if len(req.Entries) > MaxBatchEntries {
		req.Entries = req.Entries[len(req.Entries)-MaxBatchEntries:]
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
	stored := h.store().AppendBatch(req.Entries)
	var latestSeq uint64
	if len(stored) > 0 {
		latestSeq = stored[len(stored)-1].Seq
	}
	writeDiagJSON(w, http.StatusOK, map[string]any{
		"accepted":  len(stored),
		"latestSeq": latestSeq,
	})
}

// HandleClear serves DELETE /api/debug/logs with optional scope=mesh fan-out.
func (h *HTTPHandler) HandleClear(w http.ResponseWriter, r *http.Request) {
	h.store().Clear()
	if r != nil && h.mesh != nil && strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "mesh") {
		peersCleared := 0
		peerErrors := map[string]string{}
		if h.mesh.ClearMesh != nil {
			res := h.mesh.ClearMesh(r.Context())
			peersCleared = res.PeersCleared
			if res.PeerErrors != nil {
				peerErrors = res.PeerErrors
			}
		}
		writeDiagJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"scope":        "mesh",
			"peersCleared": peersCleared,
			"peerErrors":   peerErrors,
		})
		return
	}
	writeDiagJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// CloneEntryWithHub clones an entry and annotates its Fields with hubName when non-empty.
func CloneEntryWithHub(e Entry, hubName string) Entry {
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

// DedupeEntries removes duplicate entries across merged mesh sources preserving first-seen order.
func DedupeEntries(entries []Entry) []Entry {
	if len(entries) <= 1 {
		return entries
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]Entry, 0, len(entries))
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

// MergeSources merges and sorts SourceSummary slices across local and remote mesh nodes.
func MergeSources(groups ...[]SourceSummary) []SourceSummary {
	srcMap := make(map[string]*SourceSummary)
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
	out := make([]SourceSummary, 0, len(srcMap))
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

func writeDiagJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
