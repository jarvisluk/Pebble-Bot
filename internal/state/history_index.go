package state

import (
	"sort"
	"strings"
	"unicode"
)

const maxHistoryIndexMsgs = 50000

type indexedHistoryMsg struct {
	id        int64
	msgUID    string
	sessionID string
	botID     string
	turn      int
	role      string
	sender    string
	recipient string
	text      string
	lowerText string
	tools     []string
	createdAt string
}

type historySearchIndex struct {
	msgs     []indexedHistoryMsg
	postings map[uint64][]int32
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
				seen[tri] = struct{}{}
				postings[tri] = append(postings[tri], msgIdx)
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
	s.histIdx = nil
	s.histIdxOverflow = false
	s.histIdxGen++
	s.histIdxMu.Unlock()
}

func (s *Store) appendToHistoryIndex(rowID int64, msg ChatMessage) {
	if s == nil || msg.Role == "internal" || msg.Role == "context_rotation" {
		return
	}
	s.histIdxMu.Lock()
	defer s.histIdxMu.Unlock()
	if s.histIdx == nil || s.histIdxOverflow {
		return
	}
	if len(s.histIdx.msgs) >= maxHistoryIndexMsgs {
		s.histIdx = nil
		s.histIdxOverflow = true
		s.histIdxGen++
		return
	}
	if n := len(s.histIdx.msgs); n > 0 {
		prev := &s.histIdx.msgs[n-1]
		if msg.CreatedAt < prev.createdAt || (msg.CreatedAt == prev.createdAt && rowID < prev.id) {
			s.histIdx.unsorted = true
		}
	}
	lowerText := strings.ToLower(msg.Text)
	idx := int32(len(s.histIdx.msgs))
	var tools []string
	if len(msg.Tools) > 0 {
		tools = append([]string(nil), msg.Tools...)
	}
	s.histIdx.msgs = append(s.histIdx.msgs, indexedHistoryMsg{
		id:        rowID,
		msgUID:    msg.ID,
		sessionID: msg.SessionID,
		botID:     msg.BotID,
		turn:      msg.Turn,
		role:      msg.Role,
		sender:    msg.From,
		recipient: msg.To,
		text:      msg.Text,
		lowerText: lowerText,
		tools:     tools,
		createdAt: msg.CreatedAt,
	})
	seen := make(map[uint64]struct{}, 64)
	indexHistoryTrigrams(lowerText, idx, s.histIdx.postings, seen)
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
		idx = s.histIdx
		overflow = s.histIdxOverflow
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

	msgs := make([]indexedHistoryMsg, 0, cnt)
	postings := make(map[uint64][]int32, min(cnt*16, 262144))
	seen := make(map[uint64]struct{}, 128)

	for rows.Next() {
		var (
			m         indexedHistoryMsg
			toolsJSON string
		)
		if err := rows.Scan(
			&m.id, &m.msgUID, &m.sessionID, &m.botID, &m.turn,
			&m.role, &m.sender, &m.recipient, &m.text, &toolsJSON, &m.createdAt,
		); err != nil {
			return nil, false, err
		}
		m.lowerText = strings.ToLower(m.text)
		m.tools = decodeToolsJSON(toolsJSON)
		idx := int32(len(msgs))
		msgs = append(msgs, m)
		indexHistoryTrigrams(m.lowerText, idx, postings, seen)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return &historySearchIndex{
		msgs:     msgs,
		postings: postings,
	}, false, nil
}

// seekBack finds whether target exists in sorted ascending list[0..*cur], updating *cur monotonically downward.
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
	// Gallop backward to narrow binary search range.
	step := 1
	lo := c - step
	for lo > 0 && list[lo] > target {
		c = lo
		step <<= 1
		lo = c - step
	}
	if lo < 0 {
		lo = 0
	}
	hi := c
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if list[mid] < target {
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

func (s *Store) searchHistoryInMemory(idx *historySearchIndex, query, botFilter, sessionID, after, before string, excludedBots []string, limit, maxChars int) *HistorySearchResult {
	s.histIdxMu.RLock()
	defer s.histIdxMu.RUnlock()

	var excludedSet map[string]struct{}
	if len(excludedBots) > 0 {
		excludedSet = make(map[string]struct{}, len(excludedBots))
		for _, id := range excludedBots {
			excludedSet[id] = struct{}{}
		}
	}

	hasFilter := (botFilter != "" && botFilter != "*") || len(excludedSet) > 0 || sessionID != "" || after != "" || before != ""
	matchesFilter := func(m *indexedHistoryMsg) bool {
		if !hasFilter {
			return true
		}
		if botFilter != "" && botFilter != "*" && m.botID != botFilter {
			return false
		}
		if len(excludedSet) > 0 {
			if _, skip := excludedSet[m.botID]; skip {
				return false
			}
		}
		if sessionID != "" && m.sessionID != sessionID {
			return false
		}
		if after != "" && m.createdAt < after {
			return false
		}
		if before != "" && m.createdAt >= before {
			return false
		}
		return true
	}

	useTrigram := canUseTrigramFTS(query)
	lowerQuery := strings.ToLower(query)
	var fields []string
	if useTrigram {
		fields = strings.Fields(lowerQuery)
	}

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

	var (
		total   int
		matched []int32
		hasMore bool
		wantTop = !idx.unsorted
		topCap  = limit + 1
	)

	if useTrigram {
		var tris [24]uint64
		triSlice := tris[:0]
		for _, f := range fields {
			var r0, r1 rune
			n := 0
			for _, r := range f {
				r = unicode.ToLower(r)
				if n >= 2 {
					tri := packHistTrigram(r0, r1, r)
					dup := false
					for _, prev := range triSlice {
						if prev == tri {
							dup = true
							break
						}
					}
					if !dup {
						triSlice = append(triSlice, tri)
					}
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
		if len(lists) > 4 {
			lists = lists[:4]
		}
		primary := lists[0]
		others := lists[1:]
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
			msgIdx := primary[i]
			ok := true
			for k, other := range others {
				if !seekBack(other, &cursors[k], msgIdx) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			m := &idx.msgs[msgIdx]
			if !matchesFilter(m) || !matchesText(m) {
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
		if wantTop {
			matched = make([]int32, 0, topCap)
		}
		for i := len(idx.msgs) - 1; i >= 0; i-- {
			m := &idx.msgs[i]
			if !matchesFilter(m) || !matchesText(m) {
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
		if len(matched) > limit {
			hasMore = true
			matched = matched[:limit]
		}
	}

	hits := make([]HistoryHit, 0, len(matched))
	for _, msgIdx := range matched {
		m := &idx.msgs[msgIdx]
		hits = append(hits, HistoryHit{
			MessageID: m.msgUID,
			SessionID: m.sessionID,
			BotID:     m.botID,
			Turn:      m.turn,
			Role:      m.role,
			From:      m.sender,
			To:        m.recipient,
			Excerpt:   buildSnippetExcerpt(m.text, query, maxChars),
			CreatedAt: m.createdAt,
			Tools:     m.tools,
		})
	}
	return &HistorySearchResult{
		Query:    query,
		Total:    total,
		Returned: len(hits),
		HasMore:  hasMore,
		Hits:     hits,
	}
}
