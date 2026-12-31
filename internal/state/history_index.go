package state

import (
	"slices"
	"sort"
	"strings"
	"unicode"
)

const maxHistoryIndexMsgs = 50000

type indexedHistoryMsg struct {
	id                                       int64
	msgUID, sessionID, botID                 string
	turn                                     int
	role, sender, recipient, text, lowerText string
	tools                                    []string
	createdAt                                string
}
type historySearchIndex struct {
	msgs     []indexedHistoryMsg
	byUID    map[string]int32
	postings map[uint64][]int32
	seen     map[uint64]struct{}
	unsorted bool
}

func packHistTrigram(r0, r1, r2 rune) uint64 {
	return (uint64(uint32(r0)&0x1FFFFF) << 42) | (uint64(uint32(r1)&0x1FFFFF) << 21) | uint64(uint32(r2)&0x1FFFFF)
}
func indexHistoryTrigrams(lowerText string, msgIdx int32, postings map[uint64][]int32, seen map[uint64]struct{}) {
	if len(lowerText) < 3 {
		return
	}
	clear(seen)
	var r0, r1 rune
	n := 0
	for _, r := range lowerText {
		if n >= 2 {
			tri := packHistTrigram(r0, r1, r)
			if _, dup := seen[tri]; !dup {
				seen[tri], postings[tri] = struct{}{}, append(postings[tri], msgIdx)
			}
		}
		r0, r1 = r1, r
		n++
	}
}
func (s *Store) invalidateHistoryIndex() {
	if s == nil {
		return
	}
	s.histIdxMu.Lock()
	s.histIdx, s.histIdxOverflow = nil, false
	s.histIdxGen++
	s.histIdxMu.Unlock()
}
func (s *Store) appendToHistoryIndex(rowID int64, msg ChatMessage) {
	if s == nil || msg.Role == "internal" || msg.Role == "context_rotation" {
		return
	}
	s.histIdxMu.Lock()
	defer s.histIdxMu.Unlock()
	if s.histIdxOverflow {
		return
	}
	if s.histIdx == nil {
		// Bump generation so any in-flight DB load cannot install a stale snapshot.
		s.histIdxGen++
		return
	}
	if msg.ID != "" && s.histIdx.byUID != nil {
		if _, dup := s.histIdx.byUID[msg.ID]; dup {
			return
		}
	}
	if len(s.histIdx.msgs) >= maxHistoryIndexMsgs {
		s.histIdx, s.histIdxOverflow = nil, true
		s.histIdxGen++
		return
	}
	if n := len(s.histIdx.msgs); n > 0 {
		prev := &s.histIdx.msgs[n-1]
		zzIf(msg.CreatedAt < prev.createdAt || (msg.CreatedAt == prev.createdAt && rowID < prev.id), func() { s.histIdx.unsorted = true })
	}
	lowerText, idx := strings.ToLower(msg.Text), int32(len(s.histIdx.msgs))
	var tools []string
	zzIf(len(msg.Tools) > 0, func() { tools = append([]string(nil), msg.Tools...) })
	s.histIdx.msgs = append(s.histIdx.msgs, indexedHistoryMsg{id: rowID, msgUID: msg.ID, sessionID: msg.SessionID, botID: msg.BotID, turn: msg.Turn, role: msg.Role, sender: msg.From, recipient: msg.To, text: msg.Text, lowerText: lowerText, tools: tools, createdAt: msg.CreatedAt})
	if msg.ID != "" {
		if s.histIdx.byUID == nil {
			s.histIdx.byUID = make(map[string]int32, len(s.histIdx.msgs))
		}
		s.histIdx.byUID[msg.ID] = idx
	}
	if s.histIdx.seen == nil {
		s.histIdx.seen = make(map[uint64]struct{}, 64)
	}
	indexHistoryTrigrams(lowerText, idx, s.histIdx.postings, s.histIdx.seen)
}
func (s *Store) updateHistoryIndexTools(msgUID string, tools []string) {
	if s == nil || msgUID == "" {
		return
	}
	s.histIdxMu.Lock()
	defer s.histIdxMu.Unlock()
	if s.histIdxOverflow {
		return
	}
	if s.histIdx == nil {
		s.histIdxGen++
		return
	}
	pos, ok := s.histIdx.byUID[msgUID]
	if !ok || int(pos) < 0 || int(pos) >= len(s.histIdx.msgs) {
		return
	}
	if len(tools) > 0 {
		s.histIdx.msgs[pos].tools = append([]string(nil), tools...)
	} else {
		s.histIdx.msgs[pos].tools = nil
	}
}
func (s *Store) updateHistoryIndexSession(msgUID, sessionID string, turn int) {
	if s == nil || msgUID == "" {
		return
	}
	s.histIdxMu.Lock()
	defer s.histIdxMu.Unlock()
	if s.histIdxOverflow {
		return
	}
	if s.histIdx == nil {
		s.histIdxGen++
		return
	}
	pos, ok := s.histIdx.byUID[msgUID]
	if !ok || int(pos) < 0 || int(pos) >= len(s.histIdx.msgs) {
		return
	}
	s.histIdx.msgs[pos].sessionID = sessionID
	s.histIdx.msgs[pos].turn = turn
}
func (s *Store) getOrLoadHistoryIndex() (*historySearchIndex, error) {
	if s == nil || s.reader() == nil {
		return nil, nil
	}
	s.histIdxMu.RLock()
	if s.histIdx != nil {
		idx := s.histIdx
		s.histIdxMu.RUnlock()
		return idx, nil
	}
	if s.histIdxOverflow {
		s.histIdxMu.RUnlock()
		return nil, nil
	}
	gen := s.histIdxGen
	s.histIdxMu.RUnlock()
	idx, overflow, err := s.loadHistoryIndexFromDB()
	if err != nil {
		return nil, err
	}
	s.histIdxMu.Lock()
	if s.histIdxGen == gen {
		if overflow {
			s.histIdxOverflow = true
		} else {
			s.histIdx = idx
		}
	} else {
		idx, overflow = s.histIdx, s.histIdxOverflow
	}
	s.histIdxMu.Unlock()
	if overflow {
		return nil, nil
	}
	return idx, nil
}
func (s *Store) loadHistoryIndexFromDB() (*historySearchIndex, bool, error) {
	rdb := s.reader()
	var cnt int
	if err := rdb.QueryRow(`SELECT COUNT(*) FROM messages WHERE role NOT IN ('internal', 'context_rotation')`).Scan(&cnt); err != nil {
		return nil, false, err
	}
	if cnt > maxHistoryIndexMsgs {
		return nil, true, nil
	}
	rows, err := rdb.Query(`
		SELECT id, msg_uid, session_id, bot_id, turn, role, sender, recipient, text, tools_json, created_at
		FROM messages
		WHERE role NOT IN ('internal', 'context_rotation')
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	msgs, byUID, postings, seen := make([]indexedHistoryMsg, 0, cnt), make(map[string]int32, cnt), make(map[uint64][]int32, min(cnt*16, 262144)), make(map[uint64]struct{}, 128)
	for rows.Next() {
		var m indexedHistoryMsg
		var toolsJSON string
		if err := rows.Scan(&m.id, &m.msgUID, &m.sessionID, &m.botID, &m.turn, &m.role, &m.sender, &m.recipient, &m.text, &toolsJSON, &m.createdAt); err != nil {
			return nil, false, err
		}
		m.lowerText = strings.ToLower(m.text)
		m.tools = decodeToolsJSON(toolsJSON)
		idx := int32(len(msgs))
		msgs = append(msgs, m)
		if m.msgUID != "" {
			byUID[m.msgUID] = idx
		}
		indexHistoryTrigrams(m.lowerText, idx, postings, seen)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	clear(seen)
	return &historySearchIndex{msgs: msgs, byUID: byUID, postings: postings, seen: seen}, false, nil
}
func seekBack(list []int32, cur *int, target int32) bool {
	c := *cur
	if c < 0 {
		return false
	}
	if list[c] == target {
		*cur = c - 1
		return true
	}
	if list[c] < target {
		return false
	}
	step := 1
	lo := c - step
	for lo > 0 && list[lo] > target {
		c = lo
		step <<= 1
		lo = c - step
	}
	lo = max(lo, 0)
	hi := c
	for lo < hi {
		if mid := int(uint(lo+hi) >> 1); list[mid] < target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(list) && list[lo] == target {
		*cur = lo - 1
		return true
	}
	*cur = lo - 1
	return false
}
func (s *Store) searchHistoryInMemory(idx *historySearchIndex, query, botFilter, sessionID, after, before string, allowedBots, excludedBots []string, limit, maxChars int) *HistorySearchResult {
	s.histIdxMu.RLock()
	defer s.histIdxMu.RUnlock()
	const botFilterMapThreshold = 8
	var allowedSet map[string]struct{}
	if len(allowedBots) > botFilterMapThreshold {
		allowedSet = make(map[string]struct{}, len(allowedBots))
		for _, id := range allowedBots {
			allowedSet[id] = struct{}{}
		}
	}
	var excludedSet map[string]struct{}
	if len(excludedBots) > botFilterMapThreshold {
		excludedSet = make(map[string]struct{}, len(excludedBots))
		for _, id := range excludedBots {
			excludedSet[id] = struct{}{}
		}
	}
	hasFilter := (botFilter != "" && botFilter != "*") || len(allowedBots) > 0 || len(excludedBots) > 0 || sessionID != "" || after != "" || before != ""
	matchesFilter := func(m *indexedHistoryMsg) bool {
		if !hasFilter {
			return true
		}
		if botFilter != "" && botFilter != "*" && m.botID != botFilter {
			return false
		}
		if len(allowedSet) > 0 {
			if _, ok := allowedSet[m.botID]; !ok {
				return false
			}
		} else if len(allowedBots) > 0 && !slices.Contains(allowedBots, m.botID) {
			return false
		}
		if len(excludedSet) > 0 {
			if _, skip := excludedSet[m.botID]; skip {
				return false
			}
		} else if len(excludedBots) > 0 && slices.Contains(excludedBots, m.botID) {
			return false
		}
		return zzPick(sessionID != "" && m.sessionID != sessionID || after != "" && m.createdAt < after || before != "" && m.createdAt >= before, false, true)
	}
	useTrigram, lowerQuery := canUseTrigramFTS(query), strings.ToLower(query)
	var fields []string
	zzIf(useTrigram, func() { fields = strings.Fields(lowerQuery) })
	matchesText := func(m *indexedHistoryMsg) bool {
		if !useTrigram {
			return strings.Contains(m.lowerText, lowerQuery)
		}
		for _, f := range fields {
			if !strings.Contains(m.lowerText, f) {
				return false
			}
		}
		return true
	}
	var total int
	var matched []int32
	var hasMore bool
	var wantTop, topCap = !idx.unsorted, limit + 1
	if useTrigram {
		var tris [24]uint64
		triSlice := tris[:0]
		for _, f := range fields {
			var r0, r1 rune
			n := 0
			for _, r := range f {
				if r = unicode.ToLower(r); n >= 2 {
					tri, dup := packHistTrigram(r0, r1, r), false
					for _, prev := range triSlice {
						if prev == tri {
							dup = true
							break
						}
					}
					zzIf(!dup, func() { triSlice = append(triSlice, tri) })
				}
				r0, r1 = r1, r
				n++
			}
		}
		if len(triSlice) == 0 {
			return &HistorySearchResult{Query: query, Hits: []HistoryHit{}}
		}
		var listBuf [24][]int32
		lists := listBuf[:0]
		for _, tri := range triSlice {
			pl := idx.postings[tri]
			if len(pl) == 0 {
				return &HistorySearchResult{Query: query, Hits: []HistoryHit{}}
			}
			lists = append(lists, pl)
		}
		if len(lists) > 1 {
			sort.Slice(lists, func(i, j int) bool { return len(lists[i]) < len(lists[j]) })
		}
		zzIf(len(lists) > 4, func() { lists = lists[:4] })
		primary, others := lists[0], lists[1:]
		var cursors [3]int
		for k := range others {
			cursors[k] = len(others[k]) - 1
		}
		if wantTop {
			matched = make([]int32, 0, topCap)
		} else {
			matched = make([]int32, 0, min(len(primary), 64))
		}
		for i := len(primary) - 1; i >= 0; i-- {
			msgIdx, ok := primary[i], true
			for k, other := range others {
				if !seekBack(other, &cursors[k], msgIdx) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			if m := &idx.msgs[msgIdx]; !matchesFilter(m) || !matchesText(m) {
				continue
			}
			total++
			if wantTop {
				if len(matched) < limit {
					matched = append(matched, msgIdx)
				} else {
					hasMore = true
				}
			} else {
				matched = append(matched, msgIdx)
			}
		}
	} else {
		zzIf(wantTop, func() { matched = make([]int32, 0, topCap) })
		for i := len(idx.msgs) - 1; i >= 0; i-- {
			if m := &idx.msgs[i]; !matchesFilter(m) || !matchesText(m) {
				continue
			}
			total++
			if wantTop {
				if len(matched) < limit {
					matched = append(matched, int32(i))
				} else {
					hasMore = true
				}
			} else {
				matched = append(matched, int32(i))
			}
		}
	}
	if !wantTop && len(matched) > 0 {
		sort.Slice(matched, func(i, j int) bool {
			a, b := &idx.msgs[matched[i]], &idx.msgs[matched[j]]
			if a.createdAt != b.createdAt {
				return a.createdAt > b.createdAt
			}
			return a.id > b.id
		})
		zzIf(len(matched) > limit, func() { hasMore, matched = true, matched[:limit] })
	}
	hits := make([]HistoryHit, 0, len(matched))
	for _, msgIdx := range matched {
		m := &idx.msgs[msgIdx]
		var tools []string
		if len(m.tools) > 0 {
			tools = append([]string(nil), m.tools...)
		}
		hits = append(hits, HistoryHit{MessageID: m.msgUID, SessionID: m.sessionID, BotID: m.botID, Turn: m.turn, Role: m.role, From: m.sender, To: m.recipient, Excerpt: buildSnippetExcerpt(m.text, query, maxChars), CreatedAt: m.createdAt, Tools: tools})
	}
	nextBefore := ""
	if hasMore && len(hits) > 0 {
		nextBefore = hits[len(hits)-1].CreatedAt
	}
	return &HistorySearchResult{Query: query, Total: total, Returned: len(hits), HasMore: hasMore, NextBefore: nextBefore, Hits: hits}
}
