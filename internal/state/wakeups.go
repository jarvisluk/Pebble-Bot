package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	WakeupTargetBot  = "bot"
	WakeupTargetTask = "task"

	WakeupWaitKindBot     = "bot"
	WakeupWaitKindSession = "session"
	WakeupWaitKindTask    = "task"

	WakeupWaitModeAll = "all"
	WakeupWaitModeAny = "any"

	WakeupStatusPending   = "pending"
	WakeupStatusFired     = "fired"
	WakeupStatusCancelled = "cancelled"
	WakeupStatusExpired   = "expired"
)

var ErrWakeupNotFound = errors.New("wakeup not found")

type WakeupWaitTarget struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"`
	BotID   string `json:"botId,omitempty"`
	Done    bool   `json:"done"`
	MinTurn int    `json:"minTurn,omitempty"`
}

type DeferredWakeup struct {
	ID              string             `json:"id"`
	TargetKind      string             `json:"targetKind"`
	TargetID        string             `json:"targetId"`
	WaitTargets     []WakeupWaitTarget `json:"waitTargets,omitempty"`
	WaitMode        string             `json:"waitMode"`
	FireAt          string             `json:"fireAt,omitempty"`
	TimeoutAt       string             `json:"timeoutAt,omitempty"`
	Prompt          string             `json:"prompt"`
	PassSummary     bool               `json:"passSummary"`
	Status          string             `json:"status"`
	TriggerReason   string             `json:"triggerReason,omitempty"`
	Hop             int                `json:"hop,omitempty"`
	CreatedByBotID  string             `json:"createdByBotId,omitempty"`
	CreatedByTaskID string             `json:"createdByTaskId,omitempty"`
	NextRetryAt     string             `json:"nextRetryAt,omitempty"`
	AttemptCount    int                `json:"attemptCount,omitempty"`
	LastError       string             `json:"lastError,omitempty"`
	CreatedAt       string             `json:"createdAt"`
	UpdatedAt       string             `json:"updatedAt"`
	OriginHost      string             `json:"originHost,omitempty"`
}

type WakeupListFilter struct {
	TargetKind string
	TargetID   string
	Status     string
	Limit      int
}

type wakeupTargetKey struct {
	kind string
	id   string
}

type wakeupPendingIndex struct {
	mu                  sync.RWMutex
	loaded              atomic.Bool
	pendingCount        atomic.Int64
	hasSessionNoBotID   atomic.Bool
	byID                map[string]*DeferredWakeup
	ordered             []*DeferredWakeup
	byTarget            map[wakeupTargetKey][]*DeferredWakeup
	byTargetSnap        map[wakeupTargetKey][]DeferredWakeup
	orderedSnap         []DeferredWakeup
	byWaitBot           map[string][]*DeferredWakeup
	byWaitSession       map[string][]*DeferredWakeup
	byWaitTask          map[string][]*DeferredWakeup
	depAdj              map[wakeupTargetKey]map[wakeupTargetKey]int
	inDegree            map[wakeupTargetKey]int
	sessionNoBotIDCount int
}

const deferredWakeupSelectCols = `
	id, target_kind, target_id, wait_targets_json, wait_mode,
	fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
	hop, created_by_bot_id, created_by_task_id, next_retry_at, attempt_count, last_error, created_at, updated_at, origin_host
`

func encodeWakeupWaitTargetsJSON(targets []WakeupWaitTarget) string {
	if len(targets) == 0 {
		return "[]"
	}
	buf := make([]byte, 0, len(targets)*96+2)
	buf = append(buf, '[')
	for i, wt := range targets {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, `{"kind":`...)
		buf = strconv.AppendQuote(buf, wt.Kind)
		buf = append(buf, `,"id":`...)
		buf = strconv.AppendQuote(buf, wt.ID)
		if wt.Label != "" {
			buf = append(buf, `,"label":`...)
			buf = strconv.AppendQuote(buf, wt.Label)
		}
		if wt.BotID != "" {
			buf = append(buf, `,"botId":`...)
			buf = strconv.AppendQuote(buf, wt.BotID)
		}
		if wt.Done {
			buf = append(buf, `,"done":true`...)
		} else {
			buf = append(buf, `,"done":false`...)
		}
		if wt.MinTurn != 0 {
			buf = append(buf, `,"minTurn":`...)
			buf = strconv.AppendInt(buf, int64(wt.MinTurn), 10)
		}
		buf = append(buf, '}')
	}
	buf = append(buf, ']')
	return string(buf)
}

func decodeWakeupWaitTargetsJSON(raw string) []WakeupWaitTarget {
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var out []WakeupWaitTarget
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}

func cloneDeferredWakeup(w DeferredWakeup) DeferredWakeup {
	if len(w.WaitTargets) > 0 {
		cp := make([]WakeupWaitTarget, len(w.WaitTargets))
		copy(cp, w.WaitTargets)
		w.WaitTargets = cp
	}
	return w
}

func cloneWakeupSlice(src []*DeferredWakeup, limit int) []DeferredWakeup {
	n := len(src)
	if limit > 0 && n > limit {
		n = limit
	}
	if n == 0 {
		return []DeferredWakeup{}
	}
	totalWT := 0
	for i := 0; i < n; i++ {
		totalWT += len(src[i].WaitTargets)
	}
	out := make([]DeferredWakeup, n)
	var wtSlab []WakeupWaitTarget
	if totalWT > 0 {
		wtSlab = make([]WakeupWaitTarget, totalWT)
	}
	off := 0
	for i := 0; i < n; i++ {
		w := *src[i]
		if k := len(w.WaitTargets); k > 0 {
			copy(wtSlab[off:off+k], w.WaitTargets)
			w.WaitTargets = wtSlab[off : off+k : off+k]
			off += k
		}
		out[i] = w
	}
	return out
}

func wakeupLess(a, b *DeferredWakeup) bool {
	if a.CreatedAt != b.CreatedAt {
		return a.CreatedAt < b.CreatedAt
	}
	return a.ID < b.ID
}

func insertWakeupSorted(slice []*DeferredWakeup, w *DeferredWakeup) []*DeferredWakeup {
	n := len(slice)
	if n == 0 || wakeupLess(slice[n-1], w) {
		return append(slice, w)
	}
	idx := sort.Search(n, func(i int) bool {
		return !wakeupLess(slice[i], w)
	})
	slice = append(slice, nil)
	copy(slice[idx+1:], slice[idx:])
	slice[idx] = w
	return slice
}

func removeWakeupByID(slice []*DeferredWakeup, id string) []*DeferredWakeup {
	for i, cur := range slice {
		if cur.ID == id {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

func appendUniqueWakeup(slice []*DeferredWakeup, w *DeferredWakeup) []*DeferredWakeup {
	for _, cur := range slice {
		if cur.ID == w.ID {
			return slice
		}
	}
	return append(slice, w)
}

func (idx *wakeupPendingIndex) initMapsLocked() {
	if idx.byID == nil {
		idx.byID = make(map[string]*DeferredWakeup)
		idx.byTarget = make(map[wakeupTargetKey][]*DeferredWakeup)
		idx.byTargetSnap = make(map[wakeupTargetKey][]DeferredWakeup)
		idx.byWaitBot = make(map[string][]*DeferredWakeup)
		idx.byWaitSession = make(map[string][]*DeferredWakeup)
		idx.byWaitTask = make(map[string][]*DeferredWakeup)
		idx.depAdj = make(map[wakeupTargetKey]map[wakeupTargetKey]int)
		idx.inDegree = make(map[wakeupTargetKey]int)
	}
}

func (idx *wakeupPendingIndex) addEdgeLocked(src, dst wakeupTargetKey) {
	m := idx.depAdj[src]
	if m == nil {
		m = make(map[wakeupTargetKey]int, 2)
		idx.depAdj[src] = m
	}
	if m[dst] == 0 {
		idx.inDegree[dst]++
	}
	m[dst]++
}

func (idx *wakeupPendingIndex) removeEdgeLocked(src, dst wakeupTargetKey) {
	m := idx.depAdj[src]
	if m == nil {
		return
	}
	if c := m[dst]; c <= 1 {
		delete(m, dst)
		if len(m) == 0 {
			delete(idx.depAdj, src)
		}
		if d := idx.inDegree[dst]; d <= 1 {
			delete(idx.inDegree, dst)
		} else {
			idx.inDegree[dst] = d - 1
		}
	} else {
		m[dst] = c - 1
	}
}

func (idx *wakeupPendingIndex) addPendingLocked(w DeferredWakeup) {
	idx.initMapsLocked()
	if existing, ok := idx.byID[w.ID]; ok {
		idx.removePendingLocked(existing.ID)
	}
	snap := cloneDeferredWakeup(w)
	ptr := &snap
	idx.byID[ptr.ID] = ptr
	idx.ordered = insertWakeupSorted(idx.ordered, ptr)

	tkey := wakeupTargetKey{kind: ptr.TargetKind, id: ptr.TargetID}
	idx.byTarget[tkey] = insertWakeupSorted(idx.byTarget[tkey], ptr)
	delete(idx.byTargetSnap, tkey)
	idx.orderedSnap = nil

	for _, wt := range ptr.WaitTargets {
		switch wt.Kind {
		case WakeupWaitKindBot:
			idx.addEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetBot, id: wt.ID})
			if !wt.Done {
				idx.byWaitBot[wt.ID] = appendUniqueWakeup(idx.byWaitBot[wt.ID], ptr)
			}
		case WakeupWaitKindSession:
			idx.addEdgeLocked(tkey, wakeupTargetKey{kind: WakeupWaitKindSession, id: wt.ID})
			if wt.BotID != "" {
				idx.addEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetBot, id: wt.BotID})
			}
			if !wt.Done {
				idx.byWaitSession[wt.ID] = appendUniqueWakeup(idx.byWaitSession[wt.ID], ptr)
				if wt.BotID != "" {
					idx.byWaitBot[wt.BotID] = appendUniqueWakeup(idx.byWaitBot[wt.BotID], ptr)
				} else {
					idx.sessionNoBotIDCount++
					idx.hasSessionNoBotID.Store(true)
				}
			}
		case WakeupWaitKindTask:
			idx.addEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetTask, id: wt.ID})
			if !wt.Done {
				idx.byWaitTask[wt.ID] = appendUniqueWakeup(idx.byWaitTask[wt.ID], ptr)
			}
		default:
			idx.addEdgeLocked(tkey, wakeupTargetKey{kind: wt.Kind, id: wt.ID})
		}
	}
	idx.pendingCount.Store(int64(len(idx.byID)))
}

func (idx *wakeupPendingIndex) removePendingLocked(id string) (*DeferredWakeup, bool) {
	ptr, ok := idx.byID[id]
	if !ok {
		return nil, false
	}
	delete(idx.byID, id)
	idx.ordered = removeWakeupByID(idx.ordered, id)

	tkey := wakeupTargetKey{kind: ptr.TargetKind, id: ptr.TargetID}
	if list := removeWakeupByID(idx.byTarget[tkey], id); len(list) == 0 {
		delete(idx.byTarget, tkey)
	} else {
		idx.byTarget[tkey] = list
	}
	delete(idx.byTargetSnap, tkey)
	idx.orderedSnap = nil

	for _, wt := range ptr.WaitTargets {
		switch wt.Kind {
		case WakeupWaitKindBot:
			idx.removeEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetBot, id: wt.ID})
			if !wt.Done {
				if list := removeWakeupByID(idx.byWaitBot[wt.ID], id); len(list) == 0 {
					delete(idx.byWaitBot, wt.ID)
				} else {
					idx.byWaitBot[wt.ID] = list
				}
			}
		case WakeupWaitKindSession:
			idx.removeEdgeLocked(tkey, wakeupTargetKey{kind: WakeupWaitKindSession, id: wt.ID})
			if wt.BotID != "" {
				idx.removeEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetBot, id: wt.BotID})
			}
			if !wt.Done {
				if list := removeWakeupByID(idx.byWaitSession[wt.ID], id); len(list) == 0 {
					delete(idx.byWaitSession, wt.ID)
				} else {
					idx.byWaitSession[wt.ID] = list
				}
				if wt.BotID != "" {
					if list := removeWakeupByID(idx.byWaitBot[wt.BotID], id); len(list) == 0 {
						delete(idx.byWaitBot, wt.BotID)
					} else {
						idx.byWaitBot[wt.BotID] = list
					}
				} else if idx.sessionNoBotIDCount > 0 {
					idx.sessionNoBotIDCount--
					if idx.sessionNoBotIDCount == 0 {
						idx.hasSessionNoBotID.Store(false)
					}
				}
			}
		case WakeupWaitKindTask:
			idx.removeEdgeLocked(tkey, wakeupTargetKey{kind: WakeupTargetTask, id: wt.ID})
			if !wt.Done {
				if list := removeWakeupByID(idx.byWaitTask[wt.ID], id); len(list) == 0 {
					delete(idx.byWaitTask, wt.ID)
				} else {
					idx.byWaitTask[wt.ID] = list
				}
			}
		default:
			idx.removeEdgeLocked(tkey, wakeupTargetKey{kind: wt.Kind, id: wt.ID})
		}
	}
	idx.pendingCount.Store(int64(len(idx.byID)))
	return ptr, true
}

func (s *Store) ensureWakeupIndexLoaded() error {
	if s.wakeupIdx.loaded.Load() {
		return nil
	}
	s.wakeupIdx.mu.Lock()
	defer s.wakeupIdx.mu.Unlock()
	if s.wakeupIdx.loaded.Load() {
		return nil
	}
	rows, err := s.reader().Query(`
		SELECT `+deferredWakeupSelectCols+`
		FROM deferred_wakeups
		WHERE status = ?
		ORDER BY created_at ASC, id ASC
	`, WakeupStatusPending)
	if err != nil {
		return err
	}
	list, err := scanAllRows(rows, scanDeferredWakeupRow, 32)
	if err != nil {
		return err
	}
	s.wakeupIdx.initMapsLocked()
	for _, w := range list {
		s.wakeupIdx.addPendingLocked(w)
	}
	s.wakeupIdx.loaded.Store(true)
	return nil
}

func scanDeferredWakeupRow(r rowScanner) (DeferredWakeup, error) {
	var w DeferredWakeup
	var waitJSON string
	var passSummary int
	err := r.Scan(
		&w.ID, &w.TargetKind, &w.TargetID, &waitJSON, &w.WaitMode,
		&w.FireAt, &w.TimeoutAt, &w.Prompt, &passSummary, &w.Status, &w.TriggerReason,
		&w.Hop, &w.CreatedByBotID, &w.CreatedByTaskID, &w.NextRetryAt, &w.AttemptCount, &w.LastError, &w.CreatedAt, &w.UpdatedAt, &w.OriginHost,
	)
	if err != nil {
		return DeferredWakeup{}, err
	}
	w.WaitTargets = decodeWakeupWaitTargetsJSON(waitJSON)
	w.PassSummary = passSummary != 0
	return w, nil
}

func (s *Store) CreateDeferredWakeup(w DeferredWakeup) (DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, errors.New("state store unavailable")
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return DeferredWakeup{}, err
	}
	now := formatFixedUTC(time.Now().UTC())
	if strings.TrimSpace(w.ID) == "" {
		w.ID = "wkp_" + randomIDSuffix(8)
	}
	w.TargetKind = strings.ToLower(strings.TrimSpace(w.TargetKind))
	w.TargetID = strings.TrimSpace(w.TargetID)
	w.WaitMode = strings.ToLower(strings.TrimSpace(w.WaitMode))
	if w.WaitMode == "" {
		w.WaitMode = WakeupWaitModeAll
	}
	w.Status = strings.ToLower(strings.TrimSpace(w.Status))
	if w.Status == "" {
		w.Status = WakeupStatusPending
	}
	w.FireAt = NormalizeTimestampUTC(strings.TrimSpace(w.FireAt))
	w.TimeoutAt = NormalizeTimestampUTC(strings.TrimSpace(w.TimeoutAt))
	if strings.TrimSpace(w.CreatedAt) == "" {
		w.CreatedAt = now
	} else {
		w.CreatedAt = NormalizeTimestampUTC(w.CreatedAt)
	}
	if strings.TrimSpace(w.UpdatedAt) == "" {
		w.UpdatedAt = w.CreatedAt
	} else {
		w.UpdatedAt = NormalizeTimestampUTC(w.UpdatedAt)
	}
	w.OriginHost = strings.TrimSpace(w.OriginHost)
	passInt := 0
	if w.PassSummary {
		passInt = 1
	}
	waitJSON := encodeWakeupWaitTargetsJSON(w.WaitTargets)
	var err error
	if st := s.getLazyStmt(lazyStmtCreateWakeup); st != nil {
		_, err = st.Exec(
			w.ID, w.TargetKind, w.TargetID, waitJSON, w.WaitMode,
			w.FireAt, w.TimeoutAt, w.Prompt, passInt, w.Status, w.TriggerReason,
			w.Hop, w.CreatedByBotID, w.CreatedByTaskID, w.CreatedAt, w.UpdatedAt, w.OriginHost,
		)
	} else {
		_, err = s.db.Exec(`
			INSERT INTO deferred_wakeups (
				id, target_kind, target_id, wait_targets_json, wait_mode,
				fire_at, timeout_at, prompt, pass_summary, status, trigger_reason,
				hop, created_by_bot_id, created_by_task_id, created_at, updated_at, origin_host
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			w.ID, w.TargetKind, w.TargetID, waitJSON, w.WaitMode,
			w.FireAt, w.TimeoutAt, w.Prompt, passInt, w.Status, w.TriggerReason,
			w.Hop, w.CreatedByBotID, w.CreatedByTaskID, w.CreatedAt, w.UpdatedAt, w.OriginHost,
		)
	}
	if err != nil {
		return DeferredWakeup{}, err
	}
	if w.Status == WakeupStatusPending {
		s.wakeupIdx.mu.Lock()
		s.wakeupIdx.addPendingLocked(w)
		s.wakeupIdx.mu.Unlock()
	}
	return w, nil
}

func (s *Store) GetDeferredWakeup(id string) (DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeferredWakeup{}, false, nil
	}
	if s.wakeupIdx.loaded.Load() && s.wakeupIdx.pendingCount.Load() > 0 {
		s.wakeupIdx.mu.RLock()
		ptr, ok := s.wakeupIdx.byID[id]
		if ok {
			cp := cloneDeferredWakeup(*ptr)
			s.wakeupIdx.mu.RUnlock()
			return cp, true, nil
		}
		s.wakeupIdx.mu.RUnlock()
	}
	var row *sql.Row
	if st := s.getLazyStmt(lazyStmtGetWakeup); st != nil {
		row = st.QueryRow(id)
	} else {
		row = s.reader().QueryRow(`SELECT `+deferredWakeupSelectCols+` FROM deferred_wakeups WHERE id = ?`, id)
	}
	w, err := scanDeferredWakeupRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return DeferredWakeup{}, false, nil
	}
	if err != nil {
		return DeferredWakeup{}, false, err
	}
	return w, true, nil
}

func (s *Store) ListDeferredWakeups(filter WakeupListFilter) ([]DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return []DeferredWakeup{}, nil
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	st := strings.ToLower(strings.TrimSpace(filter.Status))
	if st == "all" {
		st = ""
	}
	tk := strings.ToLower(strings.TrimSpace(filter.TargetKind))
	tid := strings.TrimSpace(filter.TargetID)

	// Fast path: serve pending wakeup queries from the write-through in-memory index.
	if st == WakeupStatusPending {
		if err := s.ensureWakeupIndexLoaded(); err != nil {
			return nil, err
		}
		if s.wakeupIdx.pendingCount.Load() == 0 {
			return []DeferredWakeup{}, nil
		}
		s.wakeupIdx.mu.RLock()
		defer s.wakeupIdx.mu.RUnlock()
		if tk != "" && tid != "" {
			return cloneWakeupSlice(s.wakeupIdx.byTarget[wakeupTargetKey{kind: tk, id: tid}], limit), nil
		}
		if tk == "" && tid == "" {
			return cloneWakeupSlice(s.wakeupIdx.ordered, limit), nil
		}
		var matched []*DeferredWakeup
		for _, ptr := range s.wakeupIdx.ordered {
			if tk != "" && ptr.TargetKind != tk {
				continue
			}
			if tid != "" && ptr.TargetID != tid {
				continue
			}
			matched = append(matched, ptr)
			if len(matched) >= limit {
				break
			}
		}
		return cloneWakeupSlice(matched, limit), nil
	}

	where := []string{"1=1"}
	var args []any
	if tk != "" {
		where = append(where, "target_kind = ?")
		args = append(args, tk)
	}
	if tid != "" {
		where = append(where, "target_id = ?")
		args = append(args, tid)
	}
	if st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	args = append(args, limit)
	rows, err := s.reader().Query(`
		SELECT `+deferredWakeupSelectCols+`
		FROM deferred_wakeups
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY created_at ASC, id ASC
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, err
	}
	out, err := scanAllRows(rows, scanDeferredWakeupRow, min(limit, 32))
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []DeferredWakeup{}
	}
	return out, nil
}

// ListPendingWakeupsReadOnly returns an immutable snapshot slice of pending wakeups
// without per-call heap allocations. Callers must NOT mutate the returned slice or its
// nested WaitTargets.
func (s *Store) ListPendingWakeupsReadOnly(targetKind, targetID string, limit int) ([]DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return nil, err
	}
	if s.wakeupIdx.pendingCount.Load() == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	tk := targetKind
	if tk != "" && tk != WakeupTargetBot && tk != WakeupTargetTask {
		tk = strings.ToLower(strings.TrimSpace(tk))
	}
	tid := strings.TrimSpace(targetID)

	if tk != "" && tid != "" {
		tkey := wakeupTargetKey{kind: tk, id: tid}
		s.wakeupIdx.mu.RLock()
		if snap, ok := s.wakeupIdx.byTargetSnap[tkey]; ok {
			s.wakeupIdx.mu.RUnlock()
			if len(snap) > limit {
				return snap[:limit], nil
			}
			return snap, nil
		}
		src := s.wakeupIdx.byTarget[tkey]
		s.wakeupIdx.mu.RUnlock()
		if len(src) == 0 {
			return nil, nil
		}
		s.wakeupIdx.mu.Lock()
		snap, ok := s.wakeupIdx.byTargetSnap[tkey]
		if !ok {
			if cur := s.wakeupIdx.byTarget[tkey]; len(cur) > 0 {
				snap = cloneWakeupSlice(cur, 0)
				s.wakeupIdx.byTargetSnap[tkey] = snap
			}
		}
		s.wakeupIdx.mu.Unlock()
		if len(snap) > limit {
			return snap[:limit], nil
		}
		return snap, nil
	}

	if tk == "" && tid == "" {
		s.wakeupIdx.mu.RLock()
		snap := s.wakeupIdx.orderedSnap
		s.wakeupIdx.mu.RUnlock()
		if snap == nil {
			s.wakeupIdx.mu.Lock()
			if s.wakeupIdx.orderedSnap == nil && len(s.wakeupIdx.ordered) > 0 {
				s.wakeupIdx.orderedSnap = cloneWakeupSlice(s.wakeupIdx.ordered, 0)
			}
			snap = s.wakeupIdx.orderedSnap
			s.wakeupIdx.mu.Unlock()
		}
		if len(snap) > limit {
			return snap[:limit], nil
		}
		return snap, nil
	}

	return s.ListDeferredWakeups(WakeupListFilter{
		TargetKind: tk,
		TargetID:   tid,
		Status:     WakeupStatusPending,
		Limit:      limit,
	})
}

// MatchPendingWakeupsForBotTurn returns pending wakeups watching botID or sessionID.
// If sessionID is empty and at least one pending session watcher lacks a cached BotID,
// needsSessionLookup is returned as true so the caller can resolve sessionID and retry.
func (s *Store) MatchPendingWakeupsForBotTurn(botID, sessionID string) ([]DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, nil
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return nil, false, err
	}
	if s.wakeupIdx.pendingCount.Load() == 0 {
		return nil, false, nil
	}
	if sessionID == "" && s.wakeupIdx.hasSessionNoBotID.Load() {
		return nil, true, nil
	}
	s.wakeupIdx.mu.RLock()
	botList := s.wakeupIdx.byWaitBot[botID]
	var sessList []*DeferredWakeup
	if sessionID != "" {
		sessList = s.wakeupIdx.byWaitSession[sessionID]
	}
	if len(botList) == 0 && len(sessList) == 0 {
		s.wakeupIdx.mu.RUnlock()
		return nil, false, nil
	}
	if len(sessList) == 0 {
		out := cloneWakeupSlice(botList, 0)
		s.wakeupIdx.mu.RUnlock()
		return out, false, nil
	}
	if len(botList) == 0 {
		out := cloneWakeupSlice(sessList, 0)
		s.wakeupIdx.mu.RUnlock()
		return out, false, nil
	}
	merged := make([]*DeferredWakeup, 0, len(botList)+len(sessList))
	merged = append(merged, botList...)
	for _, ptr := range sessList {
		dup := false
		for _, existing := range botList {
			if existing.ID == ptr.ID {
				dup = true
				break
			}
		}
		if !dup {
			merged = append(merged, ptr)
		}
	}
	out := cloneWakeupSlice(merged, 0)
	s.wakeupIdx.mu.RUnlock()
	return out, false, nil
}

// MatchPendingWakeupsForTask returns pending wakeups watching taskID.
func (s *Store) MatchPendingWakeupsForTask(taskID string) ([]DeferredWakeup, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return nil, err
	}
	if s.wakeupIdx.pendingCount.Load() == 0 {
		return nil, nil
	}
	s.wakeupIdx.mu.RLock()
	list := s.wakeupIdx.byWaitTask[taskID]
	if len(list) == 0 {
		s.wakeupIdx.mu.RUnlock()
		return nil, nil
	}
	out := cloneWakeupSlice(list, 0)
	s.wakeupIdx.mu.RUnlock()
	return out, nil
}

// HasPendingWakeupCycle checks whether adding edges from (targetKind, targetID)
// to newWaitTargets would introduce a cycle in the pending wakeup dependency graph.
func (s *Store) HasPendingWakeupCycle(targetKind, targetID string, newWaitTargets []WakeupWaitTarget) (bool, error) {
	if s == nil || s.db == nil || len(newWaitTargets) == 0 {
		return false, nil
	}
	targetNode := wakeupTargetKey{
		kind: strings.ToLower(strings.TrimSpace(targetKind)),
		id:   strings.TrimSpace(targetID),
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return false, err
	}
	// Fast direct self-cycle check without locking.
	for _, wt := range newWaitTargets {
		if wt.Kind == WakeupWaitKindSession {
			if targetNode.kind == WakeupWaitKindSession && targetNode.id == wt.ID {
				return true, nil
			}
			if wt.BotID != "" && targetNode.kind == WakeupTargetBot && targetNode.id == wt.BotID {
				return true, nil
			}
		} else if targetNode.kind == wt.Kind && targetNode.id == wt.ID {
			return true, nil
		}
	}
	if s.wakeupIdx.pendingCount.Load() == 0 {
		return false, nil
	}

	s.wakeupIdx.mu.RLock()
	defer s.wakeupIdx.mu.RUnlock()

	if s.wakeupIdx.inDegree[targetNode] == 0 {
		return false, nil
	}
	adj := s.wakeupIdx.depAdj
	if len(adj) == 0 {
		return false, nil
	}
	var visited map[wakeupTargetKey]struct{}
	var stack []wakeupTargetKey
	checkFrom := func(dst wakeupTargetKey) bool {
		if dst == targetNode {
			return true
		}
		if len(adj[dst]) == 0 {
			return false
		}
		if visited == nil {
			visited = make(map[wakeupTargetKey]struct{}, 8)
		} else {
			clear(visited)
		}
		visited[dst] = struct{}{}
		stack = append(stack[:0], dst)
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for next := range adj[cur] {
				if next == targetNode {
					return true
				}
				if len(adj[next]) == 0 {
					continue
				}
				if _, seen := visited[next]; !seen {
					visited[next] = struct{}{}
					stack = append(stack, next)
				}
			}
		}
		return false
	}

	for _, wt := range newWaitTargets {
		switch wt.Kind {
		case WakeupWaitKindSession:
			if checkFrom(wakeupTargetKey{kind: WakeupWaitKindSession, id: wt.ID}) {
				return true, nil
			}
			if wt.BotID != "" && checkFrom(wakeupTargetKey{kind: WakeupTargetBot, id: wt.BotID}) {
				return true, nil
			}
		case WakeupWaitKindBot:
			if checkFrom(wakeupTargetKey{kind: WakeupTargetBot, id: wt.ID}) {
				return true, nil
			}
		case WakeupWaitKindTask:
			if checkFrom(wakeupTargetKey{kind: WakeupTargetTask, id: wt.ID}) {
				return true, nil
			}
		default:
			if checkFrom(wakeupTargetKey{kind: wt.Kind, id: wt.ID}) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *Store) UpdateDeferredWakeup(w DeferredWakeup) error {
	if s == nil || s.db == nil {
		return errors.New("state store unavailable")
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return err
	}
	id := strings.TrimSpace(w.ID)
	if id == "" {
		return ErrWakeupNotFound
	}
	now := formatFixedUTC(time.Now().UTC())
	w.ID = id
	w.UpdatedAt = now
	w.FireAt = NormalizeTimestampUTC(strings.TrimSpace(w.FireAt))
	w.TimeoutAt = NormalizeTimestampUTC(strings.TrimSpace(w.TimeoutAt))
	passInt := 0
	if w.PassSummary {
		passInt = 1
	}
	waitJSON := encodeWakeupWaitTargetsJSON(w.WaitTargets)
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtUpdateWakeup); st != nil {
		res, err = st.Exec(
			waitJSON, w.WaitMode, w.FireAt, w.TimeoutAt,
			w.Prompt, passInt, w.Status, w.TriggerReason, w.UpdatedAt, id,
		)
	} else {
		res, err = s.db.Exec(`
			UPDATE deferred_wakeups
			SET wait_targets_json = ?, wait_mode = ?, fire_at = ?, timeout_at = ?,
			    prompt = ?, pass_summary = ?, status = ?, trigger_reason = ?, updated_at = ?
			WHERE id = ?
		`,
			waitJSON, w.WaitMode, w.FireAt, w.TimeoutAt,
			w.Prompt, passInt, w.Status, w.TriggerReason, w.UpdatedAt, id,
		)
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrWakeupNotFound
	}
	s.wakeupIdx.mu.Lock()
	if w.Status == WakeupStatusPending {
		s.wakeupIdx.addPendingLocked(w)
	} else {
		s.wakeupIdx.removePendingLocked(id)
	}
	s.wakeupIdx.mu.Unlock()
	return nil
}

func (s *Store) transitionPendingWakeup(id, status, triggerReason string) (DeferredWakeup, bool, error) {
	if s == nil || s.db == nil {
		return DeferredWakeup{}, false, errors.New("state store unavailable")
	}
	if err := s.ensureWakeupIndexLoaded(); err != nil {
		return DeferredWakeup{}, false, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	now := formatFixedUTC(time.Now().UTC())
	var (
		res sql.Result
		err error
	)
	if st := s.getLazyStmt(lazyStmtTransitionWakeup); st != nil {
		res, err = st.Exec(status, triggerReason, now, id, WakeupStatusPending)
	} else {
		res, err = s.db.Exec(`
			UPDATE deferred_wakeups
			SET status = ?, trigger_reason = ?, updated_at = ?
			WHERE id = ? AND status = ?
		`, status, triggerReason, now, id, WakeupStatusPending)
	}
	if err != nil {
		return DeferredWakeup{}, false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.wakeupIdx.mu.Lock()
		prev, existed := s.wakeupIdx.removePendingLocked(id)
		s.wakeupIdx.mu.Unlock()
		if existed && prev != nil {
			cur := cloneDeferredWakeup(*prev)
			cur.Status = status
			cur.TriggerReason = triggerReason
			cur.UpdatedAt = now
			return cur, true, nil
		}
	}
	cur, ok, gErr := s.GetDeferredWakeup(id)
	if gErr != nil {
		return DeferredWakeup{}, false, gErr
	}
	if !ok {
		return DeferredWakeup{}, false, ErrWakeupNotFound
	}
	return cur, n > 0, nil
}

func (s *Store) CancelDeferredWakeup(id string) (DeferredWakeup, bool, error) {
	return s.transitionPendingWakeup(id, WakeupStatusCancelled, "cancelled")
}

func (s *Store) MarkWakeupFired(id, status, triggerReason string) (DeferredWakeup, bool, error) {
	st := strings.ToLower(strings.TrimSpace(status))
	if st == "" {
		st = WakeupStatusFired
	}
	return s.transitionPendingWakeup(id, st, strings.TrimSpace(triggerReason))
}
