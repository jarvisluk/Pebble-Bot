package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const compactionBlocksTablesSQL = `
CREATE TABLE IF NOT EXISTS compaction_blocks (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  tier INTEGER NOT NULL DEFAULT 1,
  topic TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  key_files_json TEXT NOT NULL DEFAULT '[]',
  open_tasks_json TEXT NOT NULL DEFAULT '[]',
  goal TEXT NOT NULL DEFAULT '',
  confirmed_decisions_json TEXT NOT NULL DEFAULT '[]',
  active_errors_json TEXT NOT NULL DEFAULT '[]',
  from_msg_id TEXT NOT NULL DEFAULT '',
  to_msg_id TEXT NOT NULL DEFAULT '',
  msg_count INTEGER NOT NULL DEFAULT 0,
  token_before INTEGER NOT NULL DEFAULT 0,
  token_after INTEGER NOT NULL DEFAULT 0,
  child_block_ids_json TEXT NOT NULL DEFAULT '[]',
  superseded_by TEXT NOT NULL DEFAULT '',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TEXT NOT NULL DEFAULT ''
);
CREATE VIRTUAL TABLE IF NOT EXISTS compaction_blocks_fts USING fts5(
  block_id UNINDEXED,
  bot_id UNINDEXED,
  session_id UNINDEXED,
  topic,
  summary,
  key_files,
  tokenize='trigram'
);
`

const compactionBlocksIndexesSQL = `
CREATE INDEX IF NOT EXISTS idx_compaction_blocks_bot_created ON compaction_blocks(bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_compaction_blocks_session ON compaction_blocks(session_id);
CREATE INDEX IF NOT EXISTS idx_compaction_blocks_sync ON compaction_blocks(updated_at ASC, id ASC);
CREATE TRIGGER IF NOT EXISTS compaction_blocks_ai AFTER INSERT ON compaction_blocks BEGIN
  INSERT INTO compaction_blocks_fts(block_id, bot_id, session_id, topic, summary, key_files)
  VALUES (new.id, new.bot_id, new.session_id, new.topic, new.summary, new.key_files_json);
END;
CREATE TRIGGER IF NOT EXISTS compaction_blocks_au AFTER UPDATE OF bot_id, session_id, topic, summary, key_files_json ON compaction_blocks
WHEN old.bot_id != new.bot_id
  OR old.session_id != new.session_id
  OR old.topic != new.topic
  OR old.summary != new.summary
  OR old.key_files_json != new.key_files_json
BEGIN
  DELETE FROM compaction_blocks_fts WHERE block_id = old.id;
  INSERT INTO compaction_blocks_fts(block_id, bot_id, session_id, topic, summary, key_files)
  VALUES (new.id, new.bot_id, new.session_id, new.topic, new.summary, new.key_files_json);
END;
CREATE TRIGGER IF NOT EXISTS compaction_blocks_ad AFTER DELETE ON compaction_blocks BEGIN
  DELETE FROM compaction_blocks_fts WHERE block_id = old.id;
END;
`

var compactionBlocksMigrationCols = []schemaColSpec{
	{name: "goal", ddl: "TEXT NOT NULL DEFAULT ''"},
	{name: "confirmed_decisions_json", ddl: "TEXT NOT NULL DEFAULT '[]'"},
	{name: "active_errors_json", ddl: "TEXT NOT NULL DEFAULT '[]'"},
	{name: "updated_at", ddl: "TEXT NOT NULL DEFAULT ''"},
}

func ensureCompactionBlocksSchema(db *sql.DB) error {
	if db == nil {
		return errors.New("nil sqlite db")
	}
	// Phase 1: pure table & FTS virtual table DDL.
	if _, err := db.Exec(compactionBlocksTablesSQL); err != nil {
		return err
	}
	// Phase 2: additive column migrations for existing DBs that predate structured compaction fields.
	rows, err := db.Query(`PRAGMA table_info(compaction_blocks)`)
	if err != nil {
		return fmt.Errorf("migrate compaction_blocks: %w", err)
	}
	existing := make(map[string]bool, 24)
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctyp string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("migrate compaction_blocks: %w", err)
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("migrate compaction_blocks: %w", err)
	}
	_ = rows.Close()
	for _, col := range compactionBlocksMigrationCols {
		if !existing[col.name] {
			if _, err := db.Exec(`ALTER TABLE compaction_blocks ADD COLUMN ` + col.name + ` ` + col.ddl); err != nil {
				return fmt.Errorf("migrate compaction_blocks.%s: %w", col.name, err)
			}
		}
	}
	// Phase 3: indexes & triggers after all columns exist.
	if _, err := db.Exec(compactionBlocksIndexesSQL); err != nil {
		return fmt.Errorf("init compaction_blocks indexes: %w", err)
	}
	return nil
}

type CompactionBlock struct {
	ID                 string   `json:"id"`
	BotID              string   `json:"botId"`
	SessionID          string   `json:"sessionId"`
	Tier               int      `json:"tier"`
	Topic              string   `json:"topic"`
	Goal               string   `json:"goal,omitempty"`
	Summary            string   `json:"summary"`
	ConfirmedDecisions []string `json:"confirmedDecisions,omitempty"`
	KeyFiles           []string `json:"keyFiles,omitempty"`
	ActiveErrors       []string `json:"activeErrors,omitempty"`
	OpenTasks          []string `json:"openTasks,omitempty"`
	FromMsgID          string   `json:"fromMsgId,omitempty"`
	ToMsgID            string   `json:"toMsgId,omitempty"`
	MsgCount           int      `json:"msgCount"`
	TokenBefore        int      `json:"tokenBefore"`
	TokenAfter         int      `json:"tokenAfter"`
	ChildBlockIDs      []string `json:"childBlockIds,omitempty"`
	SupersededBy       string   `json:"supersededBy,omitempty"`
	CreatedAt          string   `json:"createdAt"`
	UpdatedAt          string   `json:"updatedAt,omitempty"`
}

type CompactionBlockMeta struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Topic     string `json:"topic"`
	Tier      int    `json:"tier"`
}

type CompactionBlockSearchHit struct {
	BlockID   string `json:"blockId"`
	SessionID string `json:"sessionId"`
	BotID     string `json:"botId"`
	Tier      int    `json:"tier"`
	Topic     string `json:"topic"`
	Excerpt   string `json:"excerpt"`
	CreatedAt string `json:"createdAt"`
}

const compactionBlockSelectCols = `
	id, bot_id, session_id, tier, topic, summary,
	key_files_json, open_tasks_json, COALESCE(goal, ''),
	COALESCE(confirmed_decisions_json, '[]'), COALESCE(active_errors_json, '[]'),
	from_msg_id, to_msg_id,
	msg_count, token_before, token_after, child_block_ids_json,
	superseded_by, created_at, COALESCE(NULLIF(updated_at, ''), created_at)
`

const compactionInsertSQL = `
	INSERT INTO compaction_blocks (
		id, bot_id, session_id, tier, topic, summary,
		key_files_json, open_tasks_json, goal,
		confirmed_decisions_json, active_errors_json,
		from_msg_id, to_msg_id,
		msg_count, token_before, token_after, child_block_ids_json,
		superseded_by, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

const compactionUpsertSQL = `
	INSERT INTO compaction_blocks (
		id, bot_id, session_id, tier, topic, summary,
		key_files_json, open_tasks_json, goal,
		confirmed_decisions_json, active_errors_json,
		from_msg_id, to_msg_id,
		msg_count, token_before, token_after, child_block_ids_json,
		superseded_by, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		bot_id = excluded.bot_id,
		session_id = excluded.session_id,
		tier = excluded.tier,
		topic = excluded.topic,
		summary = excluded.summary,
		key_files_json = excluded.key_files_json,
		open_tasks_json = excluded.open_tasks_json,
		goal = excluded.goal,
		confirmed_decisions_json = excluded.confirmed_decisions_json,
		active_errors_json = excluded.active_errors_json,
		from_msg_id = excluded.from_msg_id,
		to_msg_id = excluded.to_msg_id,
		msg_count = excluded.msg_count,
		token_before = excluded.token_before,
		token_after = excluded.token_after,
		child_block_ids_json = excluded.child_block_ids_json,
		superseded_by = CASE
			WHEN excluded.superseded_by != '' THEN excluded.superseded_by
			ELSE compaction_blocks.superseded_by
		END,
		created_at = excluded.created_at,
		updated_at = CASE
			WHEN excluded.updated_at > COALESCE(NULLIF(compaction_blocks.updated_at, ''), compaction_blocks.created_at) THEN excluded.updated_at
			ELSE COALESCE(NULLIF(compaction_blocks.updated_at, ''), compaction_blocks.created_at)
		END
	WHERE compaction_blocks.bot_id != excluded.bot_id
	   OR compaction_blocks.session_id != excluded.session_id
	   OR compaction_blocks.tier != excluded.tier
	   OR compaction_blocks.topic != excluded.topic
	   OR compaction_blocks.summary != excluded.summary
	   OR compaction_blocks.key_files_json != excluded.key_files_json
	   OR compaction_blocks.open_tasks_json != excluded.open_tasks_json
	   OR compaction_blocks.goal != excluded.goal
	   OR compaction_blocks.confirmed_decisions_json != excluded.confirmed_decisions_json
	   OR compaction_blocks.active_errors_json != excluded.active_errors_json
	   OR compaction_blocks.from_msg_id != excluded.from_msg_id
	   OR compaction_blocks.to_msg_id != excluded.to_msg_id
	   OR compaction_blocks.msg_count != excluded.msg_count
	   OR compaction_blocks.token_before != excluded.token_before
	   OR compaction_blocks.token_after != excluded.token_after
	   OR compaction_blocks.child_block_ids_json != excluded.child_block_ids_json
	   OR (excluded.superseded_by != '' AND compaction_blocks.superseded_by != excluded.superseded_by)
	   OR compaction_blocks.created_at != excluded.created_at
`

const compactionMsgCacheCap = 64

type compactionBlockEntry struct {
	block                  CompactionBlock
	rowID                  int64
	searchText             string
	topicLow               string
	summaryLow             string
	keyFilesLow            string
	keyFilesComma          string
	cleanTopic             string
	cleanSummary           string
	cleanSummaryShort      bool
	topicColonSummary      string
	topicColonSummaryShort bool
}

type compactionBlockCache struct {
	hydrated    atomic.Bool
	eventBridge atomic.Pointer[EventLogBridge]

	mu               sync.RWMutex
	byID             map[string]*compactionBlockEntry
	allAsc           []*compactionBlockEntry
	activeAllAsc     []*compactionBlockEntry
	byBotAsc         map[string][]*compactionBlockEntry
	activeByBotAsc   map[string][]*compactionBlockEntry
	bySession        map[string]CompactionBlockMeta
	bySessionBest    map[string]*compactionBlockEntry
	bySessionEntries map[string][]*compactionBlockEntry

	msgMu      sync.RWMutex
	msgCache   map[string][]ChatMessage
	msgRing    [compactionMsgCacheCap]string
	msgRingIdx int
}

func cloneStringSlice(src []string) []string {
	if len(src) == 0 {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

func cloneCompactionBlock(b CompactionBlock) CompactionBlock {
	if len(b.ConfirmedDecisions) > 0 {
		b.ConfirmedDecisions = cloneStringSlice(b.ConfirmedDecisions)
	}
	if len(b.KeyFiles) > 0 {
		b.KeyFiles = cloneStringSlice(b.KeyFiles)
	}
	if len(b.ActiveErrors) > 0 {
		b.ActiveErrors = cloneStringSlice(b.ActiveErrors)
	}
	if len(b.OpenTasks) > 0 {
		b.OpenTasks = cloneStringSlice(b.OpenTasks)
	}
	if len(b.ChildBlockIDs) > 0 {
		b.ChildBlockIDs = cloneStringSlice(b.ChildBlockIDs)
	}
	return b
}

func encodeCompactionStringSliceJSON(items []string) string {
	return encodeStringSliceJSONFast(items)
}

func collapseSpacesFast(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			if prevSpace {
				return strings.Join(strings.Fields(s), " ")
			}
			prevSpace = true
		} else if c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			return strings.Join(strings.Fields(s), " ")
		} else {
			prevSpace = false
		}
	}
	return s
}

func newCompactionBlockEntry(b CompactionBlock, rowID int64) *compactionBlockEntry {
	return newCompactionBlockEntryOwned(cloneCompactionBlock(b), rowID)
}

func newCompactionBlockEntryOwned(stored CompactionBlock, rowID int64) *compactionBlockEntry {
	topicLow := strings.ToLower(stored.Topic)
	summaryLow := strings.ToLower(stored.Summary)
	var keyFilesSpace, keyFilesComma, keyFilesLow string
	if len(stored.KeyFiles) > 0 {
		keyFilesSpace = strings.Join(stored.KeyFiles, " ")
		keyFilesComma = strings.Join(stored.KeyFiles, ", ")
		keyFilesLow = strings.ToLower(keyFilesSpace)
	}

	var sb strings.Builder
	sb.Grow(len(topicLow) + 1 + len(summaryLow) + 1 + len(keyFilesLow))
	sb.WriteString(topicLow)
	sb.WriteByte('\n')
	sb.WriteString(summaryLow)
	if keyFilesLow != "" {
		sb.WriteByte('\n')
		sb.WriteString(keyFilesLow)
	}

	cleanTopic := collapseSpacesFast(stored.Topic)
	cleanSummary := collapseSpacesFast(stored.Summary)
	cleanSummaryShort := len(cleanSummary) <= 240 || utf8.RuneCountInString(cleanSummary) <= 240
	var topicColonSummary string
	var topicColonSummaryShort bool
	if cleanTopic != "" && cleanSummary != "" {
		topicColonSummary = cleanTopic + ": " + cleanSummary
		topicColonSummaryShort = len(topicColonSummary) <= 240 || utf8.RuneCountInString(topicColonSummary) <= 240
	}

	return &compactionBlockEntry{
		block:                  stored,
		rowID:                  rowID,
		searchText:             sb.String(),
		topicLow:               topicLow,
		summaryLow:             summaryLow,
		keyFilesLow:            keyFilesLow,
		keyFilesComma:          keyFilesComma,
		cleanTopic:             cleanTopic,
		cleanSummary:           cleanSummary,
		cleanSummaryShort:      cleanSummaryShort,
		topicColonSummary:      topicColonSummary,
		topicColonSummaryShort: topicColonSummaryShort,
	}
}

func entryLessAsc(a, b *compactionBlockEntry) bool {
	if a.block.CreatedAt != b.block.CreatedAt {
		return a.block.CreatedAt < b.block.CreatedAt
	}
	if a.block.Tier != b.block.Tier {
		// Higher-tier distilled blocks (e.g. T2) summarize older history than T1 at the same timestamp.
		return a.block.Tier > b.block.Tier
	}
	return a.rowID < b.rowID
}

func isBetterSessionEntry(cand, cur *compactionBlockEntry) bool {
	if cur == nil {
		return true
	}
	candActive := cand.block.SupersededBy == ""
	curActive := cur.block.SupersededBy == ""
	if candActive != curActive {
		return candActive
	}
	if cand.block.CreatedAt != cur.block.CreatedAt {
		return cand.block.CreatedAt > cur.block.CreatedAt
	}
	return cand.rowID > cur.rowID
}

func insertEntryAsc(slice []*compactionBlockEntry, entry *compactionBlockEntry) []*compactionBlockEntry {
	n := len(slice)
	if n == 0 || !entryLessAsc(entry, slice[n-1]) {
		return append(slice, entry)
	}
	idx := sort.Search(n, func(i int) bool {
		return entryLessAsc(entry, slice[i])
	})
	slice = append(slice, nil)
	copy(slice[idx+1:], slice[idx:])
	slice[idx] = entry
	return slice
}

func removeSupersededFromAsc(slice []*compactionBlockEntry, superseded map[string]struct{}) []*compactionBlockEntry {
	if len(slice) == 0 || len(superseded) == 0 {
		return slice
	}
	out := slice[:0]
	for _, e := range slice {
		if _, drop := superseded[e.block.ID]; !drop {
			out = append(out, e)
		}
	}
	for i := len(out); i < len(slice); i++ {
		slice[i] = nil
	}
	return out
}

func removeEntryByID(slice []*compactionBlockEntry, id string) []*compactionBlockEntry {
	if len(slice) == 0 {
		return slice
	}
	out := slice[:0]
	for _, e := range slice {
		if e.block.ID != id {
			out = append(out, e)
		}
	}
	for i := len(out); i < len(slice); i++ {
		slice[i] = nil
	}
	return out
}

func (c *compactionBlockCache) initLocked(capHint int) {
	if capHint < 16 {
		capHint = 16
	}
	c.byID = make(map[string]*compactionBlockEntry, capHint)
	c.allAsc = make([]*compactionBlockEntry, 0, capHint)
	c.activeAllAsc = make([]*compactionBlockEntry, 0, capHint)
	c.byBotAsc = make(map[string][]*compactionBlockEntry)
	c.activeByBotAsc = make(map[string][]*compactionBlockEntry)
	c.bySession = make(map[string]CompactionBlockMeta, capHint)
	c.bySessionBest = make(map[string]*compactionBlockEntry, capHint)
	c.bySessionEntries = make(map[string][]*compactionBlockEntry, capHint)
}

func (c *compactionBlockCache) insertLocked(entry *compactionBlockEntry) {
	if _, exists := c.byID[entry.block.ID]; exists {
		return
	}
	c.byID[entry.block.ID] = entry
	c.allAsc = insertEntryAsc(c.allAsc, entry)
	c.byBotAsc[entry.block.BotID] = insertEntryAsc(c.byBotAsc[entry.block.BotID], entry)
	if entry.block.SupersededBy == "" {
		c.activeAllAsc = insertEntryAsc(c.activeAllAsc, entry)
		c.activeByBotAsc[entry.block.BotID] = insertEntryAsc(c.activeByBotAsc[entry.block.BotID], entry)
	}
	if sid := entry.block.SessionID; sid != "" {
		c.bySessionEntries[sid] = append(c.bySessionEntries[sid], entry)
		if isBetterSessionEntry(entry, c.bySessionBest[sid]) {
			c.bySessionBest[sid] = entry
			c.bySession[sid] = CompactionBlockMeta{
				ID:        entry.block.ID,
				SessionID: sid,
				Topic:     entry.block.Topic,
				Tier:      entry.block.Tier,
			}
		}
	}
}

func (c *compactionBlockCache) recomputeSessionBestLocked(sid string) {
	if sid == "" {
		return
	}
	entries := c.bySessionEntries[sid]
	if len(entries) == 0 {
		delete(c.bySessionEntries, sid)
		delete(c.bySessionBest, sid)
		delete(c.bySession, sid)
		return
	}
	var best *compactionBlockEntry
	for _, e := range entries {
		if isBetterSessionEntry(e, best) {
			best = e
		}
	}
	if best != nil {
		c.bySessionBest[sid] = best
		c.bySession[sid] = CompactionBlockMeta{
			ID:        best.block.ID,
			SessionID: sid,
			Topic:     best.block.Topic,
			Tier:      best.block.Tier,
		}
	}
}

func (c *compactionBlockCache) upsertLocked(entry *compactionBlockEntry) {
	existing, exists := c.byID[entry.block.ID]
	if !exists {
		c.insertLocked(entry)
		return
	}
	if entry.block.SupersededBy == "" && existing.block.SupersededBy != "" {
		entry.block.SupersededBy = existing.block.SupersededBy
	}
	if entry.rowID == 0 {
		entry.rowID = existing.rowID
	}
	id := existing.block.ID
	delete(c.byID, id)
	c.allAsc = removeEntryByID(c.allAsc, id)
	c.activeAllAsc = removeEntryByID(c.activeAllAsc, id)
	c.byBotAsc[existing.block.BotID] = removeEntryByID(c.byBotAsc[existing.block.BotID], id)
	c.activeByBotAsc[existing.block.BotID] = removeEntryByID(c.activeByBotAsc[existing.block.BotID], id)
	if oldSID := existing.block.SessionID; oldSID != "" {
		c.bySessionEntries[oldSID] = removeEntryByID(c.bySessionEntries[oldSID], id)
		c.recomputeSessionBestLocked(oldSID)
	}
	c.insertLocked(entry)
}

func (c *compactionBlockCache) evictMessages(blockID string) {
	c.msgMu.Lock()
	delete(c.msgCache, blockID)
	c.msgMu.Unlock()
}

func (c *compactionBlockCache) clearMessages() {
	c.msgMu.Lock()
	if len(c.msgCache) > 0 {
		clear(c.msgCache)
		c.msgRing = [compactionMsgCacheCap]string{}
		c.msgRingIdx = 0
	}
	c.msgMu.Unlock()
}

func (c *compactionBlockCache) supersedeLocked(childIDs []string, parentID string) {
	dropped := make(map[string]struct{}, len(childIDs))
	affectedBots := make(map[string]struct{}, 4)
	affectedSessions := make(map[string]struct{}, len(childIDs))

	for _, id := range childIDs {
		entry, ok := c.byID[id]
		if !ok {
			continue
		}
		wasActive := entry.block.SupersededBy == ""
		entry.block.SupersededBy = parentID
		if wasActive {
			dropped[id] = struct{}{}
			affectedBots[entry.block.BotID] = struct{}{}
		}
		if entry.block.SessionID != "" {
			affectedSessions[entry.block.SessionID] = struct{}{}
		}
	}

	if len(dropped) > 0 {
		c.activeAllAsc = removeSupersededFromAsc(c.activeAllAsc, dropped)
		for botID := range affectedBots {
			c.activeByBotAsc[botID] = removeSupersededFromAsc(c.activeByBotAsc[botID], dropped)
		}
	}

	for sid := range affectedSessions {
		var best *compactionBlockEntry
		for _, e := range c.bySessionEntries[sid] {
			if isBetterSessionEntry(e, best) {
				best = e
			}
		}
		if best != nil {
			c.bySessionBest[sid] = best
			c.bySession[sid] = CompactionBlockMeta{
				ID:        best.block.ID,
				SessionID: sid,
				Topic:     best.block.Topic,
				Tier:      best.block.Tier,
			}
		}
	}
}

func (c *compactionBlockCache) getMessages(blockID string) ([]ChatMessage, bool) {
	c.msgMu.RLock()
	msgs, ok := c.msgCache[blockID]
	c.msgMu.RUnlock()
	return msgs, ok
}

func (c *compactionBlockCache) putMessages(blockID string, msgs []ChatMessage) {
	c.msgMu.Lock()
	if c.msgCache == nil {
		c.msgCache = make(map[string][]ChatMessage, compactionMsgCacheCap)
	}
	if _, exists := c.msgCache[blockID]; !exists {
		if len(c.msgCache) >= compactionMsgCacheCap {
			if evictKey := c.msgRing[c.msgRingIdx]; evictKey != "" {
				delete(c.msgCache, evictKey)
			}
		}
		c.msgRing[c.msgRingIdx] = blockID
		c.msgRingIdx = (c.msgRingIdx + 1) % compactionMsgCacheCap
	}
	c.msgCache[blockID] = msgs
	c.msgMu.Unlock()
}

func (s *Store) ensureCompactionCacheHydrated() error {
	if s.compactionCache.hydrated.Load() {
		return nil
	}
	return s.hydrateCompactionCache()
}

func (s *Store) hydrateCompactionCache() error {
	c := &s.compactionCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hydrated.Load() {
		return nil
	}

	rows, err := s.reader().Query(
		`SELECT rowid, ` + compactionBlockSelectCols + ` FROM compaction_blocks ORDER BY created_at ASC, rowid ASC`,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	c.initLocked(128)
	var (
		rowID                                                                  int64
		keyFilesJSON, openTasksJSON, confirmedJSON, activeErrorsJSON, childIDs string
	)
	for rows.Next() {
		var b CompactionBlock
		if err := rows.Scan(
			&rowID,
			&b.ID,
			&b.BotID,
			&b.SessionID,
			&b.Tier,
			&b.Topic,
			&b.Summary,
			&keyFilesJSON,
			&openTasksJSON,
			&b.Goal,
			&confirmedJSON,
			&activeErrorsJSON,
			&b.FromMsgID,
			&b.ToMsgID,
			&b.MsgCount,
			&b.TokenBefore,
			&b.TokenAfter,
			&childIDs,
			&b.SupersededBy,
			&b.CreatedAt,
			&b.UpdatedAt,
		); err != nil {
			return err
		}
		b.KeyFiles = decodeJSONSlice[string](keyFilesJSON)
		b.OpenTasks = decodeJSONSlice[string](openTasksJSON)
		b.ConfirmedDecisions = decodeJSONSlice[string](confirmedJSON)
		b.ActiveErrors = decodeJSONSlice[string](activeErrorsJSON)
		b.ChildBlockIDs = decodeJSONSlice[string](childIDs)
		b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
		if strings.TrimSpace(b.UpdatedAt) == "" {
			b.UpdatedAt = b.CreatedAt
		} else {
			b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
		}
		c.insertLocked(newCompactionBlockEntryOwned(b, rowID))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.hydrated.Store(true)
	return nil
}

func scanCompactionBlockRow(scanner rowScanner) (CompactionBlock, error) {
	var b CompactionBlock
	var keyFilesJSON, openTasksJSON, confirmedJSON, activeErrorsJSON, childIDsJSON string
	if err := scanner.Scan(
		&b.ID,
		&b.BotID,
		&b.SessionID,
		&b.Tier,
		&b.Topic,
		&b.Summary,
		&keyFilesJSON,
		&openTasksJSON,
		&b.Goal,
		&confirmedJSON,
		&activeErrorsJSON,
		&b.FromMsgID,
		&b.ToMsgID,
		&b.MsgCount,
		&b.TokenBefore,
		&b.TokenAfter,
		&childIDsJSON,
		&b.SupersededBy,
		&b.CreatedAt,
		&b.UpdatedAt,
	); err != nil {
		return CompactionBlock{}, err
	}
	b.KeyFiles = decodeJSONSlice[string](keyFilesJSON)
	b.OpenTasks = decodeJSONSlice[string](openTasksJSON)
	b.ConfirmedDecisions = decodeJSONSlice[string](confirmedJSON)
	b.ActiveErrors = decodeJSONSlice[string](activeErrorsJSON)
	b.ChildBlockIDs = decodeJSONSlice[string](childIDsJSON)
	b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
	if strings.TrimSpace(b.UpdatedAt) == "" {
		b.UpdatedAt = b.CreatedAt
	} else {
		b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
	}
	return b, nil
}

func normalizeCompactionBlockForInsert(b CompactionBlock) (CompactionBlock, string, string, string, string, string) {
	b.ID = strings.TrimSpace(b.ID)
	if b.ID == "" {
		b.ID = "cmp_" + randomIDSuffix(4)
	}
	b.BotID = strings.TrimSpace(b.BotID)
	b.SessionID = strings.TrimSpace(b.SessionID)
	if b.Tier <= 0 {
		b.Tier = 1
	}
	b.Topic = strings.TrimSpace(b.Topic)
	b.Summary = strings.TrimSpace(b.Summary)
	b.FromMsgID = strings.TrimSpace(b.FromMsgID)
	b.ToMsgID = strings.TrimSpace(b.ToMsgID)
	b.SupersededBy = strings.TrimSpace(b.SupersededBy)
	if strings.TrimSpace(b.CreatedAt) == "" {
		b.CreatedAt = formatFixedUTC(time.Now())
	} else {
		b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
	}
	if strings.TrimSpace(b.UpdatedAt) == "" {
		b.UpdatedAt = b.CreatedAt
	} else {
		b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
	}
	b.Goal = strings.TrimSpace(b.Goal)
	return b,
		encodeCompactionStringSliceJSON(b.KeyFiles),
		encodeCompactionStringSliceJSON(b.OpenTasks),
		encodeCompactionStringSliceJSON(b.ConfirmedDecisions),
		encodeCompactionStringSliceJSON(b.ActiveErrors),
		encodeCompactionStringSliceJSON(b.ChildBlockIDs)
}

func cleanSupersedeChildIDs(childIDs []string, parentID string) []string {
	seen := make(map[string]struct{}, len(childIDs))
	cleaned := make([]string, 0, len(childIDs))
	for _, raw := range childIDs {
		id := strings.TrimSpace(raw)
		if id == "" || id == parentID {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	return cleaned
}

func (s *Store) CreateCompactionBlock(b CompactionBlock) (CompactionBlock, error) {
	if s == nil || s.db == nil {
		return CompactionBlock{}, errors.New("store is not initialized")
	}
	b, keyFilesJSON, openTasksJSON, confirmedJSON, activeErrorsJSON, childIDsJSON := normalizeCompactionBlockForInsert(b)

	res, err := s.db.Exec(
		compactionInsertSQL,
		b.ID, b.BotID, b.SessionID, b.Tier, b.Topic, b.Summary,
		keyFilesJSON, openTasksJSON, b.Goal,
		confirmedJSON, activeErrorsJSON,
		b.FromMsgID, b.ToMsgID,
		b.MsgCount, b.TokenBefore, b.TokenAfter, childIDsJSON,
		b.SupersededBy, b.CreatedAt, b.UpdatedAt,
	)
	if err != nil {
		return CompactionBlock{}, err
	}

	var rowID int64
	if res != nil {
		rowID, _ = res.LastInsertId()
	}

	c := &s.compactionCache
	c.mu.Lock()
	if c.hydrated.Load() {
		c.insertLocked(newCompactionBlockEntry(b, rowID))
	}
	c.mu.Unlock()

	if bridge := s.compactionCache.eventBridge.Load(); bridge != nil {
		_, _ = bridge.RecordCompactionBlock(context.Background(), b)
	}

	return b, nil
}

// finalizeCompactionBlockBoundaryTx updates a compaction block's message range
// (from_msg_id, to_msg_id, msg_count) and token_before inside an existing SQLite
// transaction after the turn's final messages have been appended.
func finalizeCompactionBlockBoundaryTx(tx *sql.Tx, blockID, sessionID string, tokenBefore int) (*CompactionBlock, int64, error) {
	blockID = strings.TrimSpace(blockID)
	sessionID = strings.TrimSpace(sessionID)
	if blockID == "" || sessionID == "" {
		return nil, 0, nil
	}

	var rowID int64
	var b CompactionBlock
	var keyFilesJSON, openTasksJSON, confirmedJSON, activeErrorsJSON, childIDsJSON string
	err := tx.QueryRow(
		`SELECT rowid, `+compactionBlockSelectCols+` FROM compaction_blocks WHERE id = ? AND session_id = ? LIMIT 1`,
		blockID, sessionID,
	).Scan(
		&rowID,
		&b.ID,
		&b.BotID,
		&b.SessionID,
		&b.Tier,
		&b.Topic,
		&b.Summary,
		&keyFilesJSON,
		&openTasksJSON,
		&b.Goal,
		&confirmedJSON,
		&activeErrorsJSON,
		&b.FromMsgID,
		&b.ToMsgID,
		&b.MsgCount,
		&b.TokenBefore,
		&b.TokenAfter,
		&childIDsJSON,
		&b.SupersededBy,
		&b.CreatedAt,
		&b.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	b.KeyFiles = decodeJSONSlice[string](keyFilesJSON)
	b.OpenTasks = decodeJSONSlice[string](openTasksJSON)
	b.ConfirmedDecisions = decodeJSONSlice[string](confirmedJSON)
	b.ActiveErrors = decodeJSONSlice[string](activeErrorsJSON)
	b.ChildBlockIDs = decodeJSONSlice[string](childIDsJSON)
	b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
	if strings.TrimSpace(b.UpdatedAt) == "" {
		b.UpdatedAt = b.CreatedAt
	} else {
		b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
	}

	rows, err := tx.Query(
		`SELECT msg_uid FROM messages WHERE session_id = ?`+sessionContextFilterSQL+` ORDER BY created_at ASC, id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, 0, err
	}
	capHint := 16
	if b.MsgCount > 0 {
		capHint = min(b.MsgCount, 256)
	}
	uids := make([]string, 0, capHint)
	var uid string
	for rows.Next() {
		if err := rows.Scan(&uid); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		if uid != "" {
			uids = append(uids, uid)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, 0, err
	}
	_ = rows.Close()

	changed := false
	if len(uids) > 0 {
		newFrom := strings.TrimSpace(b.FromMsgID)
		startIdx := 0
		if newFrom == "" {
			newFrom = uids[0]
		} else {
			for i, uid := range uids {
				if uid == newFrom {
					startIdx = i
					break
				}
			}
		}
		newTo := uids[len(uids)-1]
		newCount := len(uids) - startIdx
		if newFrom != b.FromMsgID || newTo != b.ToMsgID || newCount != b.MsgCount {
			b.FromMsgID = newFrom
			b.ToMsgID = newTo
			b.MsgCount = newCount
			changed = true
		}
	}
	if tokenBefore > b.TokenBefore {
		b.TokenBefore = tokenBefore
		changed = true
	}
	if !changed {
		return nil, 0, nil
	}

	b.UpdatedAt = bumpTimestampStrictlyAfter(time.Now().UTC(), b.UpdatedAt)
	if _, err := tx.Exec(
		`UPDATE compaction_blocks SET from_msg_id = ?, to_msg_id = ?, msg_count = ?, token_before = ?, updated_at = ? WHERE id = ? AND session_id = ?`,
		b.FromMsgID, b.ToMsgID, b.MsgCount, b.TokenBefore, b.UpdatedAt, b.ID, sessionID,
	); err != nil {
		return nil, 0, err
	}
	return &b, rowID, nil
}

// DistillCompactionBlocks atomically inserts parent and marks childIDs as superseded by parent.ID
// in a single SQLite transaction, updating the in-memory cache under a single write lock only
// after commit and emitting event-log bridge notifications after releasing the lock.
func (s *Store) DistillCompactionBlocks(parent CompactionBlock, childIDs []string) (CompactionBlock, error) {
	if s == nil || s.db == nil {
		return CompactionBlock{}, errors.New("store is not initialized")
	}
	parent, keyFilesJSON, openTasksJSON, confirmedJSON, activeErrorsJSON, childIDsJSON := normalizeCompactionBlockForInsert(parent)
	cleaned := cleanSupersedeChildIDs(childIDs, parent.ID)

	tx, err := s.db.Begin()
	if err != nil {
		return CompactionBlock{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		compactionInsertSQL,
		parent.ID, parent.BotID, parent.SessionID, parent.Tier, parent.Topic, parent.Summary,
		keyFilesJSON, openTasksJSON, parent.Goal,
		confirmedJSON, activeErrorsJSON,
		parent.FromMsgID, parent.ToMsgID,
		parent.MsgCount, parent.TokenBefore, parent.TokenAfter, childIDsJSON,
		parent.SupersededBy, parent.CreatedAt, parent.UpdatedAt,
	)
	if err != nil {
		return CompactionBlock{}, err
	}
	var rowID int64
	if res != nil {
		rowID, _ = res.LastInsertId()
	}

	if len(cleaned) > 0 {
		supAt := formatFixedUTC(time.Now())
		if supAt < parent.UpdatedAt {
			supAt = parent.UpdatedAt
		}
		ph := strings.Repeat("?,", len(cleaned))
		ph = ph[:len(ph)-1]
		args := make([]any, 0, len(cleaned)+3)
		args = append(args, parent.ID, supAt, supAt)
		for _, id := range cleaned {
			args = append(args, id)
		}
		if _, err := tx.Exec(
			`UPDATE compaction_blocks SET superseded_by = ?, updated_at = CASE WHEN ? > COALESCE(NULLIF(updated_at, ''), created_at) THEN ? ELSE COALESCE(NULLIF(updated_at, ''), created_at) END WHERE id IN (`+ph+`)`,
			args...,
		); err != nil {
			return CompactionBlock{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return CompactionBlock{}, err
	}

	c := &s.compactionCache
	c.mu.Lock()
	if c.hydrated.Load() {
		c.insertLocked(newCompactionBlockEntry(parent, rowID))
		if len(cleaned) > 0 {
			c.supersedeLocked(cleaned, parent.ID)
		}
	}
	c.mu.Unlock()

	if bridge := s.compactionCache.eventBridge.Load(); bridge != nil {
		_, _ = bridge.RecordCompactionBlock(context.Background(), parent)
		if len(cleaned) > 0 {
			_, _ = bridge.RecordCompactionBlockSupersession(context.Background(), cleaned, parent.ID, parent.BotID)
		}
	}

	return parent, nil
}

func (s *Store) attachCompactionEventBridge(b *EventLogBridge) {
	if s == nil {
		return
	}
	s.compactionCache.eventBridge.Store(b)
}

func (s *Store) detachCompactionEventBridge(b *EventLogBridge) {
	if s == nil || b == nil {
		return
	}
	s.compactionCache.eventBridge.CompareAndSwap(b, nil)
}

func (s *Store) upsertCompactionBlockFromReplay(b CompactionBlock) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("store is not initialized")
	}
	b.ID = strings.TrimSpace(b.ID)
	if b.ID == "" {
		return false, errors.New("compaction block id is required")
	}
	b.BotID = strings.TrimSpace(b.BotID)
	b.SessionID = strings.TrimSpace(b.SessionID)
	if b.Tier <= 0 {
		b.Tier = 1
	}
	b.Topic = strings.TrimSpace(b.Topic)
	b.Summary = strings.TrimSpace(b.Summary)
	b.FromMsgID = strings.TrimSpace(b.FromMsgID)
	b.ToMsgID = strings.TrimSpace(b.ToMsgID)
	b.SupersededBy = strings.TrimSpace(b.SupersededBy)
	if strings.TrimSpace(b.CreatedAt) == "" {
		b.CreatedAt = formatFixedUTC(time.Now())
	} else {
		b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
	}
	if strings.TrimSpace(b.UpdatedAt) == "" {
		b.UpdatedAt = b.CreatedAt
	} else {
		b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
	}

	b.Goal = strings.TrimSpace(b.Goal)
	keyFilesJSON := encodeCompactionStringSliceJSON(b.KeyFiles)
	openTasksJSON := encodeCompactionStringSliceJSON(b.OpenTasks)
	confirmedJSON := encodeCompactionStringSliceJSON(b.ConfirmedDecisions)
	activeErrorsJSON := encodeCompactionStringSliceJSON(b.ActiveErrors)
	childIDsJSON := encodeCompactionStringSliceJSON(b.ChildBlockIDs)

	res, err := s.db.Exec(
		compactionUpsertSQL,
		b.ID, b.BotID, b.SessionID, b.Tier, b.Topic, b.Summary,
		keyFilesJSON, openTasksJSON, b.Goal,
		confirmedJSON, activeErrorsJSON,
		b.FromMsgID, b.ToMsgID,
		b.MsgCount, b.TokenBefore, b.TokenAfter, childIDsJSON,
		b.SupersededBy, b.CreatedAt, b.UpdatedAt,
	)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return false, nil
	}

	var rowID int64
	_ = s.db.QueryRow(`SELECT rowid FROM compaction_blocks WHERE id = ?`, b.ID).Scan(&rowID)

	c := &s.compactionCache
	c.mu.Lock()
	if c.hydrated.Load() {
		c.upsertLocked(newCompactionBlockEntry(b, rowID))
	}
	c.mu.Unlock()
	c.evictMessages(b.ID)
	return true, nil
}

func (s *Store) GetCompactionBlock(blockID string) (CompactionBlock, bool) {
	if s == nil || s.reader() == nil {
		return CompactionBlock{}, false
	}
	id := strings.TrimSpace(blockID)
	if id == "" {
		return CompactionBlock{}, false
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return CompactionBlock{}, false
	}
	c := &s.compactionCache
	c.mu.RLock()
	entry, ok := c.byID[id]
	var out CompactionBlock
	if ok {
		out = cloneCompactionBlock(entry.block)
	}
	c.mu.RUnlock()
	return out, ok
}

func (s *Store) ListCompactionBlocks(botID string, activeOnly bool, limit int) ([]CompactionBlock, error) {
	if s == nil || s.reader() == nil {
		return []CompactionBlock{}, nil
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return nil, err
	}
	bf := strings.TrimSpace(botID)
	allBots := bf == "" || bf == "*"

	c := &s.compactionCache
	c.mu.RLock()
	var src []*compactionBlockEntry
	if allBots {
		if activeOnly {
			src = c.activeAllAsc
		} else {
			src = c.allAsc
		}
	} else {
		if activeOnly {
			src = c.activeByBotAsc[bf]
		} else {
			src = c.byBotAsc[bf]
		}
	}
	n := len(src)
	if limit > 0 && n > limit {
		n = limit
	}
	out := make([]CompactionBlock, n)
	last := len(src) - 1
	for i := 0; i < n; i++ {
		out[i] = cloneCompactionBlock(src[last-i].block)
	}
	c.mu.RUnlock()
	return out, nil
}

func (s *Store) ListCompactionBlocksSince(botID string, sinceUTC string, limit int) ([]CompactionBlock, error) {
	if s == nil || s.reader() == nil {
		return []CompactionBlock{}, nil
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return nil, err
	}
	bf := strings.TrimSpace(botID)
	allBots := bf == "" || bf == "*"
	since := strings.TrimSpace(sinceUTC)
	if since != "" {
		since = NormalizeTimestampUTC(since)
	}

	c := &s.compactionCache
	c.mu.RLock()
	var src []*compactionBlockEntry
	if allBots {
		src = c.allAsc
	} else {
		src = c.byBotAsc[bf]
	}
	start := 0
	if since != "" {
		start = sort.Search(len(src), func(i int) bool {
			return src[i].block.CreatedAt > since
		})
	}
	avail := src[start:]
	if limit > 0 && len(avail) > limit {
		avail = avail[:limit]
	}
	out := make([]CompactionBlock, len(avail))
	for i, e := range avail {
		out[i] = cloneCompactionBlock(e.block)
	}
	c.mu.RUnlock()
	return out, nil
}

func (s *Store) SupersedeCompactionBlocks(childIDs []string, parentBlockID string) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	parentID := strings.TrimSpace(parentBlockID)
	if parentID == "" {
		return errors.New("parent block id is required")
	}
	cleaned := cleanSupersedeChildIDs(childIDs, parentID)
	if len(cleaned) == 0 {
		return nil
	}
	supAt := formatFixedUTC(time.Now())
	ph := strings.Repeat("?,", len(cleaned))
	ph = ph[:len(ph)-1]
	args := make([]any, 0, len(cleaned)+3)
	args = append(args, parentID, supAt, supAt)
	for _, id := range cleaned {
		args = append(args, id)
	}
	if _, err := s.db.Exec(
		`UPDATE compaction_blocks SET superseded_by = ?, updated_at = CASE WHEN ? > COALESCE(NULLIF(updated_at, ''), created_at) THEN ? ELSE COALESCE(NULLIF(updated_at, ''), created_at) END WHERE id IN (`+ph+`)`,
		args...,
	); err != nil {
		return err
	}

	c := &s.compactionCache
	c.mu.Lock()
	if c.hydrated.Load() {
		c.supersedeLocked(cleaned, parentID)
	}
	c.mu.Unlock()

	if bridge := s.compactionCache.eventBridge.Load(); bridge != nil {
		botID := s.resolveCompactionBotID(parentID, cleaned)
		_, _ = bridge.RecordCompactionBlockSupersession(context.Background(), cleaned, parentID, botID)
	}
	return nil
}

func (s *Store) resolveCompactionBotID(parentID string, childIDs []string) string {
	if blk, ok := s.GetCompactionBlock(parentID); ok && blk.BotID != "" {
		return blk.BotID
	}
	for _, id := range childIDs {
		if blk, ok := s.GetCompactionBlock(id); ok && blk.BotID != "" {
			return blk.BotID
		}
	}
	return ""
}

func (s *Store) supersedeCompactionBlocksFromReplay(childIDs []string, parentBlockID string) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("store is not initialized")
	}
	parentID := strings.TrimSpace(parentBlockID)
	if parentID == "" {
		return 0, errors.New("parent block id is required")
	}
	seen := make(map[string]struct{}, len(childIDs))
	cleaned := make([]string, 0, len(childIDs))
	for _, raw := range childIDs {
		id := strings.TrimSpace(raw)
		if id == "" || id == parentID {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	if len(cleaned) == 0 {
		return 0, nil
	}
	supAt := formatFixedUTC(time.Now())
	ph := strings.Repeat("?,", len(cleaned))
	ph = ph[:len(ph)-1]
	args := make([]any, 0, len(cleaned)+4)
	args = append(args, parentID, supAt, supAt)
	for _, id := range cleaned {
		args = append(args, id)
	}
	args = append(args, parentID)
	res, err := s.db.Exec(
		`UPDATE compaction_blocks SET superseded_by = ?, updated_at = CASE WHEN ? > COALESCE(NULLIF(updated_at, ''), created_at) THEN ? ELSE COALESCE(NULLIF(updated_at, ''), created_at) END WHERE id IN (`+ph+`) AND superseded_by != ?`,
		args...,
	)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	if affected > 0 {
		c := &s.compactionCache
		c.mu.Lock()
		if c.hydrated.Load() {
			c.supersedeLocked(cleaned, parentID)
		}
		c.mu.Unlock()
	}
	return int(affected), nil
}

func matchesSearchTerms(text, lowerQ string, terms []string) bool {
	if len(terms) == 0 {
		return strings.Contains(text, lowerQ)
	}
	for _, t := range terms {
		if !strings.Contains(text, t) {
			return false
		}
	}
	return true
}

func buildCompactionExcerpt(entry *compactionBlockEntry, rawQ, lowerQ string, terms []string) string {
	excerptQuery := rawQ
	if len(terms) > 0 && !strings.Contains(entry.summaryLow, lowerQ) {
		excerptQuery = terms[0]
	}

	if matchesSearchTerms(entry.summaryLow, lowerQ, terms) {
		if entry.cleanSummaryShort {
			return entry.cleanSummary
		}
		return buildSnippetExcerpt(entry.cleanSummary, excerptQuery, 240)
	}

	if matchesSearchTerms(entry.topicLow, lowerQ, terms) && entry.cleanSummary != "" {
		if entry.topicColonSummary != "" {
			if entry.topicColonSummaryShort {
				return entry.topicColonSummary
			}
			return buildSnippetExcerpt(entry.topicColonSummary, excerptQuery, 240)
		}
		if entry.cleanSummaryShort {
			return entry.cleanSummary
		}
		return buildSnippetExcerpt(entry.cleanSummary, excerptQuery, 240)
	}

	if entry.keyFilesComma != "" && matchesSearchTerms(entry.keyFilesLow, lowerQ, terms) {
		var combined string
		if entry.cleanSummary != "" {
			combined = entry.cleanSummary + " (" + entry.keyFilesComma + ")"
		} else {
			combined = entry.keyFilesComma
		}
		if len(combined) <= 240 || utf8.RuneCountInString(combined) <= 240 {
			return combined
		}
		return buildSnippetExcerpt(combined, excerptQuery, 240)
	}

	if entry.cleanSummary == "" {
		combined := strings.TrimSpace(entry.cleanTopic + " " + entry.keyFilesComma)
		if len(combined) <= 240 || utf8.RuneCountInString(combined) <= 240 {
			return combined
		}
		return buildSnippetExcerpt(combined, excerptQuery, 240)
	}

	if entry.cleanSummaryShort {
		return entry.cleanSummary
	}
	return buildSnippetExcerpt(entry.cleanSummary, excerptQuery, 240)
}

func (s *Store) SearchCompactionBlocks(botID string, excludedBotIDs []string, query string, limit int) ([]CompactionBlockSearchHit, error) {
	if s == nil || s.reader() == nil {
		return []CompactionBlockSearchHit{}, nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []CompactionBlockSearchHit{}, nil
	}
	if limit <= 0 {
		limit = defaultHistorySearchLimit
	}
	if limit > maxHistorySearchLimit {
		limit = maxHistorySearchLimit
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return nil, err
	}

	lowerQ := strings.ToLower(q)
	var terms []string
	if strings.IndexAny(lowerQ, " \t\n\r") >= 0 {
		terms = strings.Fields(lowerQ)
		if len(terms) == 1 {
			lowerQ = terms[0]
			terms = nil
		}
	}

	var excludedSmall []string
	var excludedSet map[string]struct{}
	if len(excludedBotIDs) > 0 {
		if len(excludedBotIDs) <= 4 {
			excludedSmall = make([]string, 0, len(excludedBotIDs))
			for _, id := range excludedBotIDs {
				if trimmed := strings.TrimSpace(id); trimmed != "" {
					excludedSmall = append(excludedSmall, trimmed)
				}
			}
		} else {
			excludedSet = make(map[string]struct{}, len(excludedBotIDs))
			for _, id := range excludedBotIDs {
				if trimmed := strings.TrimSpace(id); trimmed != "" {
					excludedSet[trimmed] = struct{}{}
				}
			}
		}
	}
	isExcluded := func(bid string) bool {
		if len(excludedSmall) > 0 {
			for _, ex := range excludedSmall {
				if ex == bid {
					return true
				}
			}
			return false
		}
		if excludedSet != nil {
			_, ok := excludedSet[bid]
			return ok
		}
		return false
	}

	bf := strings.TrimSpace(botID)
	allBots := bf == "" || bf == "*"
	hasExclusions := len(excludedSmall) > 0 || len(excludedSet) > 0

	c := &s.compactionCache
	c.mu.RLock()
	var src []*compactionBlockEntry
	if allBots {
		src = c.allAsc
	} else {
		if hasExclusions && isExcluded(bf) {
			c.mu.RUnlock()
			return []CompactionBlockSearchHit{}, nil
		}
		src = c.byBotAsc[bf]
	}

	hits := make([]CompactionBlockSearchHit, 0, min(limit, len(src)))
	for i := len(src) - 1; i >= 0; i-- {
		entry := src[i]
		if allBots && hasExclusions && isExcluded(entry.block.BotID) {
			continue
		}
		if !matchesSearchTerms(entry.searchText, lowerQ, terms) {
			continue
		}
		hits = append(hits, CompactionBlockSearchHit{
			BlockID:   entry.block.ID,
			SessionID: entry.block.SessionID,
			BotID:     entry.block.BotID,
			Tier:      entry.block.Tier,
			Topic:     entry.block.Topic,
			Excerpt:   buildCompactionExcerpt(entry, q, lowerQ, terms),
			CreatedAt: entry.block.CreatedAt,
		})
		if len(hits) >= limit {
			break
		}
	}
	c.mu.RUnlock()
	return hits, nil
}

func (s *Store) LookupBlocksBySessionIDs(sessionIDs []string) map[string]CompactionBlockMeta {
	if s == nil || s.reader() == nil || len(sessionIDs) == 0 {
		return map[string]CompactionBlockMeta{}
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return map[string]CompactionBlockMeta{}
	}

	out := make(map[string]CompactionBlockMeta, len(sessionIDs))
	c := &s.compactionCache
	c.mu.RLock()
	for _, raw := range sessionIDs {
		sid := strings.TrimSpace(raw)
		if sid == "" {
			continue
		}
		if meta, ok := c.bySession[sid]; ok {
			out[sid] = meta
		}
	}
	c.mu.RUnlock()
	return out
}

func (s *Store) collectLeafCompactionBlocks(block CompactionBlock, visited map[string]bool) []CompactionBlock {
	if visited[block.ID] {
		return nil
	}
	visited[block.ID] = true
	if len(block.ChildBlockIDs) == 0 {
		return []CompactionBlock{block}
	}
	leaves := make([]CompactionBlock, 0, len(block.ChildBlockIDs))
	for _, childID := range block.ChildBlockIDs {
		child, ok := s.GetCompactionBlock(childID)
		if !ok {
			continue
		}
		leaves = append(leaves, s.collectLeafCompactionBlocks(child, visited)...)
	}
	if len(leaves) == 0 && block.SessionID != "" {
		return []CompactionBlock{block}
	}
	return leaves
}

func (s *Store) messageAnchorInSession(sessionID, msgUID string) (string, int64, bool) {
	if strings.TrimSpace(msgUID) == "" {
		return "", 0, false
	}
	var createdAt string
	var rowID int64
	if err := s.reader().QueryRow(
		`SELECT created_at, id FROM messages WHERE session_id = ? AND msg_uid = ? LIMIT 1`,
		sessionID, msgUID,
	).Scan(&createdAt, &rowID); err != nil {
		return "", 0, false
	}
	return createdAt, rowID, true
}

func sliceCompactionMessages(all []ChatMessage, offset, limit int) []ChatMessage {
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []ChatMessage{}
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	out := make([]ChatMessage, end-offset)
	copy(out, all[offset:end])
	return out
}

type messageAnchor struct {
	sessionID string
	createdAt string
	rowID     int64
}

func (s *Store) messageAnchorsBatch(leaves []CompactionBlock) map[string]messageAnchor {
	seen := make(map[string]struct{}, len(leaves)*2)
	uids := make([]string, 0, len(leaves)*2)
	for _, leaf := range leaves {
		if strings.TrimSpace(leaf.SessionID) == "" {
			continue
		}
		for _, uid := range [2]string{leaf.FromMsgID, leaf.ToMsgID} {
			uid = strings.TrimSpace(uid)
			if uid == "" {
				continue
			}
			if _, ok := seen[uid]; ok {
				continue
			}
			seen[uid] = struct{}{}
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 {
		return nil
	}
	out := make(map[string]messageAnchor, len(uids))
	const chunkSize = 500
	for start := 0; start < len(uids); start += chunkSize {
		end := start + chunkSize
		if end > len(uids) {
			end = len(uids)
		}
		chunk := uids[start:end]
		ph := strings.Repeat("?,", len(chunk))
		ph = ph[:len(ph)-1]
		args := make([]any, len(chunk))
		for i, u := range chunk {
			args[i] = u
		}
		rows, err := s.reader().Query(
			`SELECT msg_uid, session_id, created_at, id FROM messages WHERE msg_uid IN (`+ph+`)`,
			args...,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			var uid, sid, createdAt string
			var rowID int64
			if rows.Scan(&uid, &sid, &createdAt, &rowID) == nil {
				out[uid] = messageAnchor{sessionID: sid, createdAt: createdAt, rowID: rowID}
			}
		}
		_ = rows.Close()
	}
	return out
}

func (s *Store) loadCompactionBlockMessagesCold(block CompactionBlock) ([]ChatMessage, error) {
	leaves := s.collectLeafCompactionBlocks(block, map[string]bool{})
	var anchors map[string]messageAnchor
	if len(leaves) > 1 {
		anchors = s.messageAnchorsBatch(leaves)
	}
	lookupAnchor := func(sid, msgUID string) (string, int64, bool) {
		uid := strings.TrimSpace(msgUID)
		if uid == "" {
			return "", 0, false
		}
		if len(leaves) > 1 {
			a, ok := anchors[uid]
			if !ok || a.sessionID != sid {
				return "", 0, false
			}
			return a.createdAt, a.rowID, true
		}
		return s.messageAnchorInSession(sid, uid)
	}

	clauses := make([]string, 0, len(leaves))
	args := make([]any, 0, len(leaves)*7)

	for _, leaf := range leaves {
		sid := strings.TrimSpace(leaf.SessionID)
		if sid == "" {
			continue
		}
		fromTS, fromID, hasFrom := lookupAnchor(sid, leaf.FromMsgID)
		toTS, toID, hasTo := lookupAnchor(sid, leaf.ToMsgID)
		args = append(args, sid)
		switch {
		case hasFrom && hasTo:
			clauses = append(clauses, "(session_id = ? AND (created_at, id) >= (?, ?) AND (created_at, id) <= (?, ?))")
			args = append(args, fromTS, fromID, toTS, toID)
		case hasFrom:
			clauses = append(clauses, "(session_id = ? AND (created_at, id) >= (?, ?))")
			args = append(args, fromTS, fromID)
		case hasTo:
			clauses = append(clauses, "(session_id = ? AND (created_at, id) <= (?, ?))")
			args = append(args, toTS, toID)
		default:
			clauses = append(clauses, "session_id = ?")
		}
	}

	if len(clauses) == 0 {
		return []ChatMessage{}, nil
	}

	var selectSQL string
	if len(clauses) == 1 {
		selectSQL = `SELECT ` + messageSelectCols + ` FROM messages WHERE role NOT IN ('internal', 'context_rotation') AND ` + clauses[0] + ` ORDER BY created_at ASC, id ASC`
	} else {
		// Keep MULTI-INDEX OR (deduplicates by rowid) rather than UNION (deduplicates across all selected columns).
		selectSQL = `SELECT ` + messageSelectCols + ` FROM messages WHERE role NOT IN ('internal', 'context_rotation') AND (` + strings.Join(clauses, " OR ") + `) ORDER BY created_at ASC, id ASC`
	}
	rows, err := s.reader().Query(selectSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	capHint := 16
	if block.MsgCount > 0 && block.MsgCount <= 4096 {
		capHint = block.MsgCount
	}
	msgs := make([]ChatMessage, 0, capHint)
	for rows.Next() {
		m, err := scanMessageRow(rows)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return msgs, nil
}

func (s *Store) isBlockRangeImmutable(block CompactionBlock) bool {
	if len(block.ChildBlockIDs) == 0 {
		return strings.TrimSpace(block.ToMsgID) != ""
	}
	if err := s.ensureCompactionCacheHydrated(); err != nil {
		return false
	}
	c := &s.compactionCache
	c.mu.RLock()
	immutable, resolvedLeaves := c.isBlockRangeImmutableLocked(block, 0)
	c.mu.RUnlock()
	if resolvedLeaves == 0 {
		return strings.TrimSpace(block.SessionID) != "" && strings.TrimSpace(block.ToMsgID) != ""
	}
	return immutable
}

func (c *compactionBlockCache) isBlockRangeImmutableLocked(block CompactionBlock, depth int) (bool, int) {
	if depth > 16 {
		return false, 0
	}
	if len(block.ChildBlockIDs) == 0 {
		return strings.TrimSpace(block.ToMsgID) != "", 1
	}
	resolvedLeaves := 0
	for _, rawChildID := range block.ChildBlockIDs {
		childID := strings.TrimSpace(rawChildID)
		if childID == "" {
			continue
		}
		entry, ok := c.byID[childID]
		if !ok {
			continue
		}
		okImmutable, leaves := c.isBlockRangeImmutableLocked(entry.block, depth+1)
		if !okImmutable {
			return false, resolvedLeaves + leaves
		}
		resolvedLeaves += leaves
	}
	if resolvedLeaves == 0 {
		if strings.TrimSpace(block.SessionID) != "" {
			return strings.TrimSpace(block.ToMsgID) != "", 1
		}
		return false, 0
	}
	return true, resolvedLeaves
}

func (s *Store) GetCompactionBlockMessages(blockID string, offset, limit int) (CompactionBlock, []ChatMessage, int, error) {
	if s == nil || s.reader() == nil {
		return CompactionBlock{}, nil, 0, errors.New("store is not initialized")
	}
	block, ok := s.GetCompactionBlock(blockID)
	if !ok {
		return CompactionBlock{}, nil, 0, fmt.Errorf("compaction block %q not found: %w", blockID, sql.ErrNoRows)
	}

	immutable := s.isBlockRangeImmutable(block)
	if immutable {
		if cached, hit := s.compactionCache.getMessages(block.ID); hit {
			return block, sliceCompactionMessages(cached, offset, limit), len(cached), nil
		}
	}

	allMsgs, err := s.loadCompactionBlockMessagesCold(block)
	if err != nil {
		return block, nil, 0, err
	}
	if immutable && (len(allMsgs) > 0 || block.MsgCount == 0) {
		s.compactionCache.putMessages(block.ID, allMsgs)
	}
	return block, sliceCompactionMessages(allMsgs, offset, limit), len(allMsgs), nil
}

func FormatCompactionBlockCursor(updatedAt, id string) string {
	ts := NormalizeTimestampUTC(updatedAt)
	bid := strings.TrimSpace(id)
	if ts == "" && bid == "" {
		return ""
	}
	if bid == "" {
		return ts
	}
	return ts + "|" + bid
}

func ParseCompactionBlockCursor(cursor string) (updatedAt, id string) {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return "", ""
	}
	ts, rest, ok := strings.Cut(c, "|")
	if !ok {
		return NormalizeTimestampUTC(c), ""
	}
	return NormalizeTimestampUTC(ts), strings.TrimSpace(rest)
}

func CompareCompactionBlockCursor(a, b string) int {
	aTS, aID := ParseCompactionBlockCursor(a)
	bTS, bID := ParseCompactionBlockCursor(b)
	if aTS != bTS {
		if aTS < bTS {
			return -1
		}
		return 1
	}
	if aID != bID {
		if aID < bID {
			return -1
		}
		return 1
	}
	return 0
}

func (s *Store) ExportCompactionBlocksSince(afterCursor string, limit int) ([]CompactionBlock, string, error) {
	if s == nil || s.reader() == nil {
		return nil, afterCursor, nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	afterTS, afterID := ParseCompactionBlockCursor(afterCursor)
	var (
		rows *sql.Rows
		err  error
	)
	if afterTS == "" {
		rows, err = s.reader().Query(`
			SELECT `+compactionBlockSelectCols+`
			FROM compaction_blocks
			ORDER BY COALESCE(NULLIF(updated_at, ''), created_at) ASC, id ASC
			LIMIT ?
		`, limit)
	} else {
		rows, err = s.reader().Query(`
			SELECT `+compactionBlockSelectCols+`
			FROM compaction_blocks
			WHERE COALESCE(NULLIF(updated_at, ''), created_at) > ?
			   OR (COALESCE(NULLIF(updated_at, ''), created_at) = ? AND id > ?)
			ORDER BY COALESCE(NULLIF(updated_at, ''), created_at) ASC, id ASC
			LIMIT ?
		`, afterTS, afterTS, afterID, limit)
	}
	if err != nil {
		return nil, afterCursor, err
	}
	defer rows.Close()

	nextCursor := afterCursor
	out := make([]CompactionBlock, 0, min(limit, 256))
	for rows.Next() {
		b, serr := scanCompactionBlockRow(rows)
		if serr != nil {
			return nil, afterCursor, serr
		}
		cur := FormatCompactionBlockCursor(b.UpdatedAt, b.ID)
		if CompareCompactionBlockCursor(cur, nextCursor) > 0 {
			nextCursor = cur
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, afterCursor, err
	}
	return out, nextCursor, nil
}

type importedCompactionBlock struct {
	block CompactionBlock
	rowID int64
}

func (s *Store) importCompactionBlocksTx(tx *sql.Tx, blocks []CompactionBlock) ([]importedCompactionBlock, error) {
	if len(blocks) == 0 {
		return nil, nil
	}
	stmt, err := tx.Prepare(compactionUpsertSQL)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	rowIDStmt, err := tx.Prepare(`SELECT rowid FROM compaction_blocks WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer rowIDStmt.Close()

	applied := make([]importedCompactionBlock, 0, len(blocks))
	for _, raw := range blocks {
		b := raw
		b.ID = strings.TrimSpace(b.ID)
		if b.ID == "" {
			continue
		}
		b.BotID = strings.TrimSpace(b.BotID)
		b.SessionID = strings.TrimSpace(b.SessionID)
		if b.Tier <= 0 {
			b.Tier = 1
		}
		b.Topic = strings.TrimSpace(b.Topic)
		b.Summary = strings.TrimSpace(b.Summary)
		b.Goal = strings.TrimSpace(b.Goal)
		b.FromMsgID = strings.TrimSpace(b.FromMsgID)
		b.ToMsgID = strings.TrimSpace(b.ToMsgID)
		b.SupersededBy = strings.TrimSpace(b.SupersededBy)
		if strings.TrimSpace(b.CreatedAt) == "" {
			b.CreatedAt = formatFixedUTC(time.Now())
		} else {
			b.CreatedAt = NormalizeTimestampUTC(b.CreatedAt)
		}
		if strings.TrimSpace(b.UpdatedAt) == "" {
			b.UpdatedAt = b.CreatedAt
		} else {
			b.UpdatedAt = NormalizeTimestampUTC(b.UpdatedAt)
		}
		res, execErr := stmt.Exec(
			b.ID, b.BotID, b.SessionID, b.Tier, b.Topic, b.Summary,
			encodeCompactionStringSliceJSON(b.KeyFiles),
			encodeCompactionStringSliceJSON(b.OpenTasks),
			b.Goal,
			encodeCompactionStringSliceJSON(b.ConfirmedDecisions),
			encodeCompactionStringSliceJSON(b.ActiveErrors),
			b.FromMsgID, b.ToMsgID,
			b.MsgCount, b.TokenBefore, b.TokenAfter,
			encodeCompactionStringSliceJSON(b.ChildBlockIDs),
			b.SupersededBy, b.CreatedAt, b.UpdatedAt,
		)
		if execErr != nil {
			return nil, execErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			var rowID int64
			_ = rowIDStmt.QueryRow(b.ID).Scan(&rowID)
			applied = append(applied, importedCompactionBlock{block: b, rowID: rowID})
		}
	}
	return applied, nil
}

func (s *Store) applyImportedCompactionBlocksToCache(applied []importedCompactionBlock) {
	if s == nil || len(applied) == 0 {
		return
	}
	c := &s.compactionCache
	c.mu.Lock()
	if c.hydrated.Load() {
		for _, item := range applied {
			c.upsertLocked(newCompactionBlockEntry(item.block, item.rowID))
		}
	}
	c.mu.Unlock()
	for _, item := range applied {
		c.evictMessages(item.block.ID)
	}
}
