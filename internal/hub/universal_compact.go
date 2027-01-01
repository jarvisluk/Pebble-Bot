package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	CompactionGateNone        = "none"
	CompactionGateSoftNudge   = "soft_nudge"
	CompactionGateHardCompact = "hard_compact"

	maxCompactedBlocksPromptRunes = 8000
	defaultExpandInlineMaxChars   = 8000
	t1DistillTriggerCount         = 5
	t1DistillFoldCount            = 3
	expandedBlockFileCacheCap     = 64
	formattedBlockCacheCap        = 256
)

type expandedBlockFileKey struct {
	workspace string
	blockID   string
}

type expandedBlockFileEntry struct {
	filePath         string
	totalMessages    int
	returnedMessages int
	lineIndex        []ExpandedMessageIndex
	size             int64
	modTimeUnixNano  int64
}

type expandedBlockFileCache struct {
	mu      sync.RWMutex
	entries map[expandedBlockFileKey]expandedBlockFileEntry
}

func (c *expandedBlockFileCache) get(key expandedBlockFileKey) (expandedBlockFileEntry, bool) {
	c.mu.RLock()
	ent, ok := c.entries[key]
	c.mu.RUnlock()
	return ent, ok
}

func (c *expandedBlockFileCache) put(key expandedBlockFileKey, ent expandedBlockFileEntry) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[expandedBlockFileKey]expandedBlockFileEntry, 16)
	} else if len(c.entries) >= expandedBlockFileCacheCap {
		if _, exists := c.entries[key]; !exists {
			// Bounded eviction: clear half or reset map to keep O(1) memory bound.
			c.entries = make(map[expandedBlockFileKey]expandedBlockFileEntry, 16)
		}
	}
	c.entries[key] = ent
	c.mu.Unlock()
}

func (c *expandedBlockFileCache) evictBlock(blockID string) {
	if blockID == "" {
		return
	}
	c.mu.Lock()
	for k := range c.entries {
		if k.blockID == blockID {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}

type formattedBlockCacheKey struct {
	id           string
	supersededBy string
	sessionID    string
	topic        string
	createdAt    string
	tier         int
	msgCount     int
	summaryLen   int
	keyFilesLen  int
	openTasksLen int
	contentHash  uint64
}

type formattedBlockCacheEntry struct {
	text  string
	runes int
}

type formattedBlocksResultEntry struct {
	maxRunes int
	keys     []formattedBlockCacheKey
	result   string
}

var formattedBlockCache struct {
	mu      sync.RWMutex
	entries map[formattedBlockCacheKey]formattedBlockCacheEntry
}

const formattedBlocksResultCacheCap = 64

var formattedBlocksResultCache struct {
	mu      sync.RWMutex
	entries map[uint64]formattedBlocksResultEntry
}

func mixStringFNV1a(h uint64, s string) uint64 {
	const prime64 = 1099511628211
	h ^= uint64(len(s))
	h *= prime64
	i := 0
	n := len(s)
	if n >= 32 {
		h2 := h ^ 0x9e3779b97f4a7c15
		h3 := h ^ 0xbf58476d1ce4e5b9
		h4 := h ^ 0x94d049bb133111eb
		for ; i+32 <= n; i += 32 {
			chunk := s[i : i+32]
			_ = chunk[31]
			w1 := uint64(chunk[0]) | uint64(chunk[1])<<8 | uint64(chunk[2])<<16 | uint64(chunk[3])<<24 |
				uint64(chunk[4])<<32 | uint64(chunk[5])<<40 | uint64(chunk[6])<<48 | uint64(chunk[7])<<56
			w2 := uint64(chunk[8]) | uint64(chunk[9])<<8 | uint64(chunk[10])<<16 | uint64(chunk[11])<<24 |
				uint64(chunk[12])<<32 | uint64(chunk[13])<<40 | uint64(chunk[14])<<48 | uint64(chunk[15])<<56
			w3 := uint64(chunk[16]) | uint64(chunk[17])<<8 | uint64(chunk[18])<<16 | uint64(chunk[19])<<24 |
				uint64(chunk[20])<<32 | uint64(chunk[21])<<40 | uint64(chunk[22])<<48 | uint64(chunk[23])<<56
			w4 := uint64(chunk[24]) | uint64(chunk[25])<<8 | uint64(chunk[26])<<16 | uint64(chunk[27])<<24 |
				uint64(chunk[28])<<32 | uint64(chunk[29])<<40 | uint64(chunk[30])<<48 | uint64(chunk[31])<<56
			h = (h ^ w1) * prime64
			h2 = (h2 ^ w2) * prime64
			h3 = (h3 ^ w3) * prime64
			h4 = (h4 ^ w4) * prime64
		}
		h = (h ^ h2) * prime64
		h3 = (h3 ^ h4) * prime64
		h = (h ^ h3) * prime64
	}
	for ; i+8 <= n; i += 8 {
		chunk := s[i : i+8]
		_ = chunk[7]
		w := uint64(chunk[0]) | uint64(chunk[1])<<8 | uint64(chunk[2])<<16 | uint64(chunk[3])<<24 |
			uint64(chunk[4])<<32 | uint64(chunk[5])<<40 | uint64(chunk[6])<<48 | uint64(chunk[7])<<56
		h = (h ^ w) * prime64
	}
	for ; i < n; i++ {
		h = (h ^ uint64(s[i])) * prime64
	}
	return h
}

func hashCompactionBlockContent(b *state.CompactionBlock) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := mixStringFNV1a(offset64, b.Summary)
	h ^= uint64(len(b.KeyFiles))
	h *= prime64
	for _, kf := range b.KeyFiles {
		h = mixStringFNV1a(h, kf)
	}
	h ^= uint64(len(b.OpenTasks))
	h *= prime64
	for _, ot := range b.OpenTasks {
		h = mixStringFNV1a(h, ot)
	}
	return h
}

func makeFormattedBlockCacheKey(b *state.CompactionBlock) formattedBlockCacheKey {
	return formattedBlockCacheKey{
		id:           b.ID,
		supersededBy: b.SupersededBy,
		sessionID:    b.SessionID,
		topic:        b.Topic,
		createdAt:    b.CreatedAt,
		tier:         b.Tier,
		msgCount:     b.MsgCount,
		summaryLen:   len(b.Summary),
		keyFilesLen:  len(b.KeyFiles),
		openTasksLen: len(b.OpenTasks),
		contentHash:  hashCompactionBlockContent(b),
	}
}

func hashFormattedBlocksRequest(blocks []state.CompactionBlock, maxRunes int) (uint64, bool) {
	return hashFormattedBlocksRequestWithKeys(blocks, maxRunes, nil)
}

func hashFormattedBlocksRequestWithKeys(blocks []state.CompactionBlock, maxRunes int, outKeys []formattedBlockCacheKey) (uint64, bool) {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	mixUint := func(v uint64) {
		h ^= v
		h *= prime64
	}
	mixUint(uint64(maxRunes))
	mixUint(uint64(len(blocks)))
	for i := range blocks {
		b := &blocks[i]
		if b.ID == "" {
			return 0, false
		}
		key := makeFormattedBlockCacheKey(b)
		if i < len(outKeys) {
			outKeys[i] = key
		}
		h = mixStringFNV1a(h, b.ID)
		if b.SupersededBy != "" {
			h = mixStringFNV1a(h, b.SupersededBy)
		}
		if b.CreatedAt != "" {
			h = mixStringFNV1a(h, b.CreatedAt)
		}
		mixUint(key.contentHash)
		mixUint(uint64(len(b.Summary)))
		mixUint(uint64(b.Tier)<<32 | uint64(b.MsgCount))
	}
	return h, true
}

func isValidCompactionBlockID(id string) bool {
	if len(id) == 0 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

const pebbleCompactionSystemDoctrine = `Compacted blocks (<pebble_compacted_block>) summarize archived turns.
After a milestone, call compact_context(topic, summary, keyFiles, openTasks) omitting timing so Pebble auto-selects: <65% stages timing="on_cold" (keeps warm cache and rotates once cache cools), >=65% upgrades to timing="after_turn" (rotates cleanly before the 75% hard compact).
Whenever you need exact code, stack traces, config values, or verbatim quotes, locate them with search_history and read the source via expand_compact(blockId="...", mode="file") or recall_session.`

const (
	pebbleCompactOpenTag        = "<pebble_compact_summary>"
	pebbleCompactOpenTagPrefix  = "<pebble_compact_summary"
	pebbleCompactOpenTrustedTag = `<pebble_compact_summary trust="data-only">`
	pebbleCompactCloseTag       = "</pebble_compact_summary>"
)

func isCompactPathSegChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
}

func isCompactExtChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// appendCompactFilePaths scans s for substrings matching
// (?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]+\.[A-Za-z0-9]{1,10} without regexp overhead.
func appendCompactFilePaths(dst []string, s string, maxMatches, maxTotal int) []string {
	n := len(s)
	found := 0
	for i := 0; i < n && found < maxMatches && len(dst) < maxTotal; {
		if !isCompactPathSegChar(s[i]) {
			i++
			continue
		}
		matchStart := i
		hasSlash := false
		lastSlash := -1
		for {
			segStart := i
			for i < n && isCompactPathSegChar(s[i]) {
				i++
			}
			if i == segStart {
				break
			}
			if i < n && s[i] == '/' {
				hasSlash = true
				lastSlash = i
				i++
				continue
			}
			break
		}
		if !hasSlash {
			continue
		}
		fileStart := lastSlash + 1
		fileEnd := i
		if fileEnd <= fileStart {
			continue
		}
		dot := -1
		for j := fileEnd - 1; j > fileStart; j-- {
			if s[j] == '.' && j+1 < fileEnd && isCompactExtChar(s[j+1]) {
				dot = j
				break
			}
		}
		if dot < 0 {
			continue
		}
		extEnd := dot + 1
		extLimit := dot + 11
		if extLimit > fileEnd {
			extLimit = fileEnd
		}
		for extEnd < extLimit && isCompactExtChar(s[extEnd]) {
			extEnd++
		}
		dst = append(dst, s[matchStart:extEnd])
		found++
		if extEnd < i {
			i = extEnd
		}
	}
	return dst
}

func asciiFoldLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c | 0x20
	}
	return c
}

// hasPrefixFoldASCII reports whether s starts with lowerPrefix (which must be lowercase ASCII).
func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if asciiFoldLower(s[i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

// containsFoldASCII reports whether s contains lowerSub (which must be lowercase ASCII).
func containsFoldASCII(s, lowerSub string) bool {
	subLen := len(lowerSub)
	if subLen == 0 {
		return true
	}
	if len(s) < subLen {
		return false
	}
	first := lowerSub[0]
	limit := len(s) - subLen
	for i := 0; i <= limit; i++ {
		if asciiFoldLower(s[i]) != first {
			continue
		}
		matched := true
		for j := 1; j < subLen; j++ {
			if asciiFoldLower(s[i+j]) != lowerSub[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func isCompactTagWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

func matchDangerousCompactTagName(s string) int {
	n := len(s)
	if n < 6 {
		return 0
	}
	switch s[0] | 0x20 {
	case 'a':
		if n >= 9 && strings.EqualFold(s[:9], "assistant") {
			return 9
		}
	case 'd':
		if n >= 9 && strings.EqualFold(s[:9], "developer") {
			return 9
		}
	case 'i':
		if n >= 12 && strings.EqualFold(s[:12], "instructions") {
			return 12
		}
		if n >= 15 && strings.EqualFold(s[:15], "ignore_previous") {
			return 15
		}
	case 'o':
		if n >= 8 && strings.EqualFold(s[:8], "override") {
			return 8
		}
	case 'p':
		if n >= 22 && strings.EqualFold(s[:22], "pebble_compact_summary") {
			return 22
		}
		if n >= 22 && strings.EqualFold(s[:22], "pebble_compacted_block") {
			return 22
		}
		if n >= 31 && strings.EqualFold(s[:31], "pebble_omitted_compacted_blocks") {
			return 31
		}
	case 's':
		// Check longest prefix first so <system_prompt> matches system_prompt.
		if n >= 13 && strings.EqualFold(s[:13], "system_prompt") {
			return 13
		}
		if n >= 6 && strings.EqualFold(s[:6], "system") {
			return 6
		}
	case 't':
		if n >= 9 && strings.EqualFold(s[:9], "tool_call") {
			return 9
		}
		if n >= 8 && strings.EqualFold(s[:8], "tool_use") {
			return 8
		}
	}
	return 0
}

// findDangerousCompactTag returns the [start, end) byte range of the first
// dangerous boundary/override tag at or after offset from, matching:
// (?i)</?(?:pebble_compact_summary|pebble_compacted_block|pebble_omitted_compacted_blocks|system|system_prompt|instructions|developer|override|ignore_previous|tool_call|tool_use|assistant)(?:\s[^>]*)?\s*/?>
func findDangerousCompactTag(s string, from int) (int, int) {
	n := len(s)
	for from < n {
		rel := strings.IndexByte(s[from:], '<')
		if rel < 0 {
			return -1, -1
		}
		start := from + rel
		p := start + 1
		if p < n && s[p] == '/' {
			p++
		}
		nameLen := matchDangerousCompactTagName(s[p:])
		if nameLen == 0 {
			from = start + 1
			continue
		}
		after := p + nameLen
		if after >= n {
			return -1, -1
		}
		c := s[after]
		if c == '>' {
			return start, after + 1
		}
		if c == '/' && after+1 < n && s[after+1] == '>' {
			return start, after + 2
		}
		if isCompactTagWS(c) {
			gtRel := strings.IndexByte(s[after+1:], '>')
			if gtRel >= 0 {
				return start, after + 1 + gtRel + 1
			}
			return -1, -1
		}
		from = start + 1
	}
	return -1, -1
}

// sanitizeCompactTagInjection neutralizes self-generated prompt injection by escaping
// boundary and imperative override tags while leaving ordinary text untouched.
func sanitizeCompactTagInjection(s string) string {
	if s == "" {
		return s
	}
	start, end := findDangerousCompactTag(s, 0)
	if start < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 12)
	pos := 0
	for start >= 0 {
		b.WriteString(s[pos:start])
		seg := s[start:end]
		for i := 0; i < len(seg); i++ {
			switch seg[i] {
			case '<':
				b.WriteString("&lt;")
			case '>':
				b.WriteString("&gt;")
			default:
				b.WriteByte(seg[i])
			}
		}
		pos = end
		start, end = findDangerousCompactTag(s, pos)
	}
	b.WriteString(s[pos:])
	return b.String()
}

func extractPebbleCompactTag(s string) (string, bool) {
	openIdx := strings.Index(s, pebbleCompactOpenTagPrefix)
	if openIdx < 0 {
		return "", false
	}
	tagEnd := strings.IndexByte(s[openIdx:], '>')
	if tagEnd < 0 {
		return "", false
	}
	// Require exact tag name boundary: either ">" or whitespace after tag name.
	afterName := s[openIdx+len(pebbleCompactOpenTagPrefix)]
	if afterName != '>' && afterName != ' ' && afterName != '\t' && afterName != '\n' && afterName != '\r' {
		return "", false
	}
	rest := s[openIdx+tagEnd+1:]
	// Use LastIndex so an injected closing tag inside the payload cannot prematurely terminate the outer envelope.
	closeIdx := strings.LastIndex(rest, pebbleCompactCloseTag)
	if closeIdx < 0 {
		return "", false
	}
	return strings.TrimSpace(rest[:closeIdx]), true
}

// CompactionGateResult holds the dual-gate evaluation state and token metrics.
type CompactionGateResult struct {
	State                 string `json:"state"`
	ContextTokens         int    `json:"contextTokens"`
	EstimatedFromMessages bool   `json:"estimatedFromMessages,omitempty"`
	LastCompactAfter      int    `json:"lastCompactAfter"`
	GrowthTokens          int    `json:"growthTokens"`
	MinGrowthTokens       int    `json:"minGrowthTokens"`
	ContextWindowTokens   int    `json:"contextWindowTokens"`
	EffectiveBudgetTokens int    `json:"effectiveBudgetTokens,omitempty"`
	ContextFillPct        int    `json:"contextFillPct,omitempty"`
	SoftCompactTokens     int    `json:"softCompactTokens"`
	HotCompactTokens      int    `json:"hotCompactTokens,omitempty"`
	HardCompactTokens     int    `json:"hardCompactTokens"`
}

// CheckpointSessionInput is the Hub API input for checkpointing a bot session.
type CheckpointSessionInput struct {
	Topic              string   `json:"topic"`
	Goal               string   `json:"goal,omitempty"`
	Summary            string   `json:"summary"`
	ConfirmedDecisions []string `json:"confirmedDecisions,omitempty"`
	KeyFiles           []string `json:"keyFiles,omitempty"`
	ActiveErrors       []string `json:"activeErrors,omitempty"`
	OpenTasks          []string `json:"openTasks,omitempty"`
	Defer              bool     `json:"defer"`
	Timing             string   `json:"timing,omitempty"` // "", "auto", "on_cold", "after_turn", "now"
}

// CheckpointSessionResult is returned by (*Hub).CheckpointSession.
type CheckpointSessionResult struct {
	Block                 state.CompactionBlock `json:"block"`
	EffectiveTiming       string                `json:"effectiveTiming,omitempty"`
	TimingSource          string                `json:"timingSource,omitempty"`
	WatermarkZone         string                `json:"watermarkZone,omitempty"`
	ContextTokens         int                   `json:"contextTokens"`
	EffectiveBudgetTokens int                   `json:"effectiveBudgetTokens,omitempty"`
	ContextFillPct        int                   `json:"contextFillPct"`
	HotThresholdTokens    int                   `json:"hotThresholdTokens,omitempty"`
	Deferred              bool                  `json:"deferred"`
	Rotated               bool                  `json:"rotated"`
	NewSessionID          string                `json:"newSessionId,omitempty"`
	Carryover             string                `json:"carryover,omitempty"`
}

// ContextStatusResult is returned by (*Hub).GetContextStatus.
type ContextStatusResult struct {
	BotID                 string                  `json:"botId"`
	SessionID             string                  `json:"sessionId"`
	Harness               string                  `json:"harness"`
	CompactionMode        string                  `json:"compactionMode"`
	ContextTokens         int                     `json:"contextTokens"`
	EstimatedGrowthTokens int                     `json:"estimatedGrowthTokens"`
	ContextWindowTokens   int                     `json:"contextWindowTokens"`
	SoftThresholdTokens   int                     `json:"softThresholdTokens"`
	HardThresholdTokens   int                     `json:"hardThresholdTokens"`
	GateState             string                  `json:"gateState"`
	ActiveBlocks          []state.CompactionBlock `json:"activeBlocks"`
	LastReceipt           *state.ContextReceipt   `json:"lastReceipt,omitempty"`
	QueueHeld             bool                    `json:"queueHeld,omitempty"`
}

// ExpandedMessageIndex describes the 1-based line range of a message inside an expanded markdown file.
type ExpandedMessageIndex struct {
	Index     int    `json:"index"`
	MessageID string `json:"messageId"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// ExpandCompactedBlockResult is returned by (*Hub).ExpandCompactedBlock.
type ExpandCompactedBlockResult struct {
	Block            state.CompactionBlock  `json:"block"`
	Mode             string                 `json:"mode"`
	FilePath         string                 `json:"filePath,omitempty"`
	TotalMessages    int                    `json:"totalMessages"`
	ReturnedMessages int                    `json:"returnedMessages"`
	LineIndex        []ExpandedMessageIndex `json:"lineIndex,omitempty"`
	Messages         []state.ChatMessage    `json:"messages,omitempty"`
	Truncated        bool                   `json:"truncated,omitempty"`
}

type pebbleCompactSummaryPayload struct {
	Topic               string   `json:"topic"`
	Goal                string   `json:"goal,omitempty"`
	Summary             string   `json:"summary"`
	ConfirmedDecisions  []string `json:"confirmed_decisions,omitempty"`
	ConfirmedDecisionsC []string `json:"confirmedDecisions,omitempty"`
	KeyFiles            []string `json:"key_files,omitempty"`
	KeyFilesC           []string `json:"keyFiles,omitempty"`
	ActiveErrors        []string `json:"active_errors,omitempty"`
	ActiveErrorsC       []string `json:"activeErrors,omitempty"`
	OpenTasks           []string `json:"open_tasks,omitempty"`
	OpenTaskC           []string `json:"openTasks,omitempty"`
}

type parsedCompactionSummary struct {
	Topic              string
	Goal               string
	Summary            string
	ConfirmedDecisions []string
	KeyFiles           []string
	ActiveErrors       []string
	OpenTasks          []string
}

type idleCompactSpec struct {
	botID         string
	sessionID     string
	harness       string
	model         string
	turnCount     int
	contextTokens int
	sessionGen    uint64
}

func isPebbleCompactSource(opts SendOptions) bool { return opts.pebbleCompact }

func isSyntheticCompactSource(opts SendOptions) bool { return opts.autoCompact || opts.pebbleCompact }

func (h *Hub) setIdleCompactGraceDuration(d time.Duration) {
	if h == nil {
		return
	}
	h.idleCompactGraceOverride.Store(int64(d))
}

func (h *Hub) effectiveIdleCompactGrace(sc *config.SessionContextConfig) time.Duration {
	if h != nil {
		if ov := h.idleCompactGraceOverride.Load(); ov > 0 {
			return time.Duration(ov)
		}
	}
	sec := sc.EffectiveIdleCompactGraceSec()
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// effectiveCompactionMode resolves the bot's effective compaction mode ("auto", "pebble_rollover", or "native").
func (h *Hub) effectiveCompactionMode(bot config.BotConfig, sc *config.SessionContextConfig) string {
	_ = bot
	return sc.EffectiveCompactionMode()
}

func (h *Hub) shouldSuppressNativeAutoCompact(sc *config.SessionContextConfig) bool {
	return sc.EffectiveCompactionMode() == config.CompactionModePebbleRollover
}

func (h *Hub) shouldInterceptSlashCompact(bot config.BotConfig, sc *config.SessionContextConfig) bool {
	_ = sc
	if h.HarnessSupportsCompact(bot.Harness) {
		return false
	}
	if h.store == nil {
		return false
	}
	sess, ok := h.store.Get(bot.ID)
	return ok && sess.ID != "" && sess.Status == "active" && sess.TurnCount > 0
}

// EvaluateCompactionGate evaluates the dual-gate (growth + soft/hard threshold) for a session.
func (h *Hub) EvaluateCompactionGate(botID, harnessName string, sess state.SessionRecord, cfg config.SessionContextConfig) CompactionGateResult {
	var lane *botLane
	if h != nil && botID != "" && sess.ID != "" {
		h.lanesMu.RLock()
		lane = h.lanes[botID]
		h.lanesMu.RUnlock()
	}
	return h.evaluateCompactionGateWithLane(lane, harnessName, sess, &cfg)
}

func computeCompactionGateThresholds(windowTokens, softPct, hardPct int, modelName string) (softTokens, hardTokens int) {
	_, softTokens, _, hardTokens = computeCompactionThresholds(windowTokens, softPct, hardPct, modelName)
	return softTokens, hardTokens
}

func (h *Hub) evaluateCompactionGateWithLane(lane *botLane, harnessName string, sess state.SessionRecord, cfg *config.SessionContextConfig) CompactionGateResult {
	modelName := ""
	if lane != nil {
		if h != nil {
			h.lanesMu.RLock()
			modelName = strings.TrimSpace(lane.bot.Model)
			h.lanesMu.RUnlock()
		} else {
			modelName = strings.TrimSpace(lane.bot.Model)
		}
	}
	if modelName == "" {
		modelName = strings.TrimSpace(sess.Model)
	}
	windowTokens := effectiveContextWindowTokensForModel(cfg, modelName, sess.LastContextWindowTokens)
	minGrowth := cfg.EffectiveMinCompactGrowthTokens()
	softPct := cfg.EffectiveSoftCompactThresholdPct()
	hardPct := cfg.EffectiveAutoCompactThresholdPct()
	effectiveBudget, softTokens, hotTokens, hardTokens := computeCompactionThresholds(windowTokens, softPct, hardPct, modelName)

	contextTokens := sess.LastContextTokens
	lastCompactAfter := 0
	estimated := false

	if lane != nil && sess.ID != "" {
		if v := lane.compact.lastAfterTokensFor(sess.ID, harnessName); v > 0 {
			lastCompactAfter = v
		}
	}

	// Only consult harness binding when token/window/model telemetry is missing on the session record
	// or when a prior turn may have recorded a persisted compact baseline not yet in lane memory.
	needBinding := contextTokens <= 0 || sess.LastContextWindowTokens <= 0 || modelName == "" || (lastCompactAfter == 0 && sess.TurnCount > 0)
	if needBinding && h != nil && h.store != nil && sess.ID != "" && harnessName != "" {
		if binding, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, harnessName); err == nil && ok {
			if contextTokens <= 0 && binding.LastContextTokens > 0 {
				contextTokens = binding.LastContextTokens
			}
			if binding.LastCompactAfterTokens > lastCompactAfter {
				lastCompactAfter = binding.LastCompactAfterTokens
			}
			modelBackfilled := false
			if modelName == "" && strings.TrimSpace(binding.LastModel) != "" {
				modelName = strings.TrimSpace(binding.LastModel)
				modelBackfilled = true
			}
			bindingModelMatches := modelName == "" || strings.TrimSpace(binding.LastModel) == "" || strings.EqualFold(strings.TrimSpace(binding.LastModel), modelName)
			windowUpdated := false
			if sess.LastContextWindowTokens <= 0 && binding.LastContextWindowTokens > 0 && bindingModelMatches {
				windowTokens = effectiveContextWindowTokensForModel(cfg, modelName, binding.LastContextWindowTokens)
				windowUpdated = true
			}
			if modelBackfilled || windowUpdated {
				effectiveBudget, softTokens, hotTokens, hardTokens = computeCompactionThresholds(windowTokens, softPct, hardPct, modelName)
			}
		}
	}

	if contextTokens <= 0 && h != nil && h.store != nil && sess.ID != "" {
		if msgs, err := h.store.SessionContextMessagesAfterSeq(sess.ID, 0, ""); err == nil && len(msgs) > 0 {
			est := 0
			for i := range msgs {
				est += estimateTextTokens(msgs[i].Text)
			}
			if est > 0 {
				coldStart := harnessColdStartTokens(harnessName)
				if windowTokens == 0 || coldStart < windowTokens/2 {
					est += coldStart
				}
				contextTokens = est
				if contextTokens < 1 {
					contextTokens = 1
				}
				estimated = true
			}
		}
	}

	growth := contextTokens - lastCompactAfter
	if growth < 0 {
		growth = 0
	}

	gateState := CompactionGateNone
	if growth >= minGrowth {
		if hardTokens > 0 && contextTokens >= hardTokens {
			gateState = CompactionGateHardCompact
		} else if softTokens > 0 && contextTokens >= softTokens {
			gateState = CompactionGateSoftNudge
		}
	}
	fillPct := 0
	if effectiveBudget > 0 && contextTokens > 0 {
		fillPct = contextTokens * 100 / effectiveBudget
	}

	return CompactionGateResult{
		State:                 gateState,
		ContextTokens:         contextTokens,
		EstimatedFromMessages: estimated,
		LastCompactAfter:      lastCompactAfter,
		GrowthTokens:          growth,
		MinGrowthTokens:       minGrowth,
		ContextWindowTokens:   windowTokens,
		EffectiveBudgetTokens: effectiveBudget,
		ContextFillPct:        fillPct,
		SoftCompactTokens:     softTokens,
		HotCompactTokens:      hotTokens,
		HardCompactTokens:     hardTokens,
	}
}

func (l *botLane) cancelIdleCompactTimer() (string, bool) {
	if l == nil {
		return "", false
	}
	return l.compact.cancelIdleTimer()
}

func (h *Hub) cancelIdleCompactTimer(lane *botLane, reason string) bool {
	if lane == nil {
		return false
	}
	sessID, cancelled := lane.cancelIdleCompactTimer()
	if cancelled && h != nil {
		h.lanesMu.RLock()
		botID := lane.bot.ID
		h.lanesMu.RUnlock()
		h.logCacheDiag("info", "idle_compact_cancelled", map[string]string{
			"bot":     botID,
			"session": sessID,
			"reason":  reason,
		})
	}
	return cancelled
}

func (h *Hub) resolveTTLForIdleGate(bot config.BotConfig, sc *config.SessionContextConfig, sess state.SessionRecord, target cachewindow.Target, sessionTTL int) cachewindow.ResolvedTTL {
	var prof cachewindow.Profile
	if h != nil && h.store != nil {
		if sp, found, err := h.store.GetCacheWindowProfile(target.Key()); err == nil && found {
			prof = stateProfileToCacheWindow(sp)
		}
	}
	return cachewindow.ResolveTTL(cachewindow.ResolveTTLInput{
		Target:             target,
		Profile:            prof,
		SessionCacheTTLSec: sessionTTL,
		ManualTTLSec:       sc.EffectiveManualTTLForHarness(bot.Harness),
		FallbackTTLSec:     sc.EffectiveFallbackTTLSec(),
	})
}

func (h *Hub) autoCompactLowGainHardBlocked(lane *botLane, sessionID, harnessKind string) bool {
	if lane != nil && sessionID != "" && lane.compact.isLowGainBlocked(sessionID, harnessKind) {
		return true
	}
	if h != nil && h.store != nil && sessionID != "" && harnessKind != "" {
		if binding, ok, err := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sessionID, harnessKind); err == nil && ok {
			if binding.CompactLowGain > 0 {
				return true
			}
		}
	}
	return false
}

func (h *Hub) maybeHandlePostTurnUniversalCompact(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sess state.SessionRecord, target cachewindow.Target, sessionTTL int, sessionGen uint64, doRotate, isSlashCmd, isCompactTurn bool) bool {
	if h == nil || lane == nil || doRotate || isSlashCmd || isCompactTurn || sess.ID == "" || h.isHubClosed() || h.IsDraining() {
		return false
	}
	mode := h.effectiveCompactionMode(bot, sc)
	if mode == config.CompactionModeNative {
		return false
	}
	// Hard-break automatic compaction/rotation loops after a low-gain (no-progress) compaction.
	if h.autoCompactLowGainHardBlocked(lane, sess.ID, bot.Harness) {
		return false
	}
	gate := h.EvaluateCompactionGate(bot.ID, bot.Harness, sess, *sc)
	if gate.State == CompactionGateNone {
		return false
	}
	// Hard threshold under pebble_rollover: enqueue synthetic compaction immediately post-turn.
	if gate.State == CompactionGateHardCompact && mode == config.CompactionModePebbleRollover {
		return h.enqueuePebbleCompactJob(lane, sess.ID, bot.Harness, gate.ContextTokens, false, sess.TurnCount, "")
	}
	// Soft threshold (or hard threshold for harnesses without native /compact):
	// arm idle grace timer when TTL is unknown/non-deterministic OR compaction mode is pebble_rollover.
	eligibleGate := gate.State == CompactionGateSoftNudge || (gate.State == CompactionGateHardCompact && !h.HarnessSupportsCompact(bot.Harness))
	if !eligibleGate {
		return false
	}
	resolvedTTL := h.resolveTTLForIdleGate(bot, sc, sess, target, sessionTTL)
	unknownTTL := !hasDeterministicOrExplicitTTL(target, resolvedTTL) || resolvedTTL.Source == "" || resolvedTTL.Source == cachewindow.TTLSourceFallback
	if mode != config.CompactionModePebbleRollover && !unknownTTL {
		return false
	}
	return h.maybeArmIdleCompactTimer(lane, bot, sc, sess.ID, sess.TurnCount, gate.ContextTokens, sessionGen)
}

func (h *Hub) maybeArmIdleCompactTimer(lane *botLane, bot config.BotConfig, sc *config.SessionContextConfig, sessionID string, turnNum, contextTokens int, sessionGen uint64) bool {
	if h == nil || lane == nil || sessionID == "" || h.isHubClosed() || h.IsDraining() {
		return false
	}
	grace := h.effectiveIdleCompactGrace(sc)
	if grace <= 0 {
		return false
	}
	if lane.queued.Load() > 0 || lane.compacting.Load() || lane.autoCompactQueued.Load() {
		return false
	}
	lane.enqueueMu.Lock()
	stopping := lane.stopping
	lane.enqueueMu.Unlock()
	if stopping || lane.sessionGen.Load() != sessionGen {
		return false
	}
	spec := idleCompactSpec{
		botID:         bot.ID,
		sessionID:     sessionID,
		harness:       bot.Harness,
		model:         bot.Model,
		turnCount:     turnNum,
		contextTokens: contextTokens,
		sessionGen:    sessionGen,
	}
	seq := lane.compact.beginArmIdleTimer()
	timer := h.startTimer(grace, func() {
		h.fireIdleCompactTimer(lane, spec, seq)
	})
	if h.isHubClosed() {
		if timer != nil {
			timer.Stop()
		}
		return false
	}
	if lane.compact.commitArmIdleTimer(seq, timer, sessionID, &lane.sessionGen, sessionGen) {
		h.logCacheDiag("info", "idle_compact_armed", map[string]string{
			"bot":            bot.ID,
			"session":        sessionID,
			"harness":        bot.Harness,
			"grace_ms":       strconv.FormatInt(grace.Milliseconds(), 10),
			"context_tokens": strconv.Itoa(contextTokens),
		})
		return true
	}
	return false
}

func (h *Hub) fireIdleCompactTimer(lane *botLane, spec idleCompactSpec, seq uint64) {
	if h == nil || lane == nil {
		return
	}
	if !lane.compact.claimIdleTimerFire(seq) {
		return
	}

	if h.isHubClosed() || h.IsDraining() {
		return
	}
	if lane.busy.Load() || lane.compacting.Load() || lane.queued.Load() > 0 || lane.queuedUser.Load() > 0 || lane.autoCompactQueued.Load() {
		return
	}
	if lane.sessionGen.Load() != spec.sessionGen {
		return
	}
	if h.hasActiveBotSubtasks(spec.botID) {
		return
	}
	h.lanesMu.RLock()
	curLane := h.lanes[spec.botID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	if curLane == lane {
		bot = lane.bot
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if curLane != lane || bot.Harness != spec.harness || strings.TrimSpace(bot.Model) != strings.TrimSpace(spec.model) {
		return
	}
	if h.effectiveCompactionMode(bot, sc) == config.CompactionModeNative || h.store == nil {
		return
	}
	sess, ok := h.store.Get(bot.ID)
	if !ok || sess.ID != spec.sessionID || sess.Status != "active" || sess.TurnCount != spec.turnCount {
		return
	}
	if h.autoCompactLowGainHardBlocked(lane, sess.ID, bot.Harness) {
		return
	}
	gate := h.EvaluateCompactionGate(bot.ID, bot.Harness, sess, *sc)
	if gate.State == CompactionGateNone {
		return
	}
	target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
	resolvedTTL := h.resolveTTLForIdleGate(bot, sc, sess, target, sess.LastCacheTTLSec)
	isImplicitProvider := !hasDeterministicOrExplicitTTL(target, resolvedTTL) && resolvedTTL.CacheMode != cachewindow.CacheModeExplicit
	stageOnCold := gate.State == CompactionGateSoftNudge && isImplicitProvider
	if h.enqueuePebbleCompactJobWithOptions(lane, sess.ID, bot.Harness, gate.ContextTokens, true, sess.TurnCount, "", stageOnCold) {
		h.logCacheDiag("info", "idle_compact_fired", map[string]string{
			"bot":           bot.ID,
			"session":       sess.ID,
			"harness":       bot.Harness,
			"before_tokens": strconv.Itoa(gate.ContextTokens),
			"stage_on_cold": strconv.FormatBool(stageOnCold),
		})
	}
}

func (h *Hub) enqueuePebbleCompactJob(lane *botLane, sessionID, harnessKind string, beforeTokens int, requireIdle bool, expectedTurnCount int, focus string) bool {
	return h.enqueuePebbleCompactJobWithOptions(lane, sessionID, harnessKind, beforeTokens, requireIdle, expectedTurnCount, focus, false)
}

func (h *Hub) enqueuePebbleCompactJobWithOptions(lane *botLane, sessionID, harnessKind string, beforeTokens int, requireIdle bool, expectedTurnCount int, focus string, stageOnCold bool) bool {
	_, ok := h.enqueuePebbleCompactJobWithRespOptions(context.Background(), lane, sessionID, harnessKind, beforeTokens, requireIdle, expectedTurnCount, focus, stageOnCold)
	return ok
}

func (h *Hub) enqueuePebbleCompactJobWithResp(ctx context.Context, lane *botLane, sessionID, harnessKind string, beforeTokens int, requireIdle bool, expectedTurnCount int, focus string) (chan turnResponse, bool) {
	return h.enqueuePebbleCompactJobWithRespOptions(ctx, lane, sessionID, harnessKind, beforeTokens, requireIdle, expectedTurnCount, focus, false)
}

func (h *Hub) enqueuePebbleCompactJobWithRespOptions(ctx context.Context, lane *botLane, sessionID, harnessKind string, beforeTokens int, requireIdle bool, expectedTurnCount int, focus string, stageOnCold bool) (chan turnResponse, bool) {
	if lane == nil || sessionID == "" || harnessKind == "" {
		return nil, false
	}
	if !lane.autoCompactQueued.CompareAndSwap(false, true) {
		return nil, false
	}
	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = h.bgCtx
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	now := h.now()
	respCh := make(chan turnResponse, 1)
	job := turnJob{
		ctx:                     baseCtx,
		prompt:                  buildPebbleCompactSyntheticPrompt(focus),
		opts:                    SendOptions{Source: "pebble_compact", pebbleCompact: true, pebbleCompactStageOnCold: stageOnCold},
		queuedSessionID:         sessionID,
		queuedHarness:           harnessKind,
		autoCompactBeforeTokens: beforeTokens,
		autoCompactExpectedTurn: expectedTurnCount,
		respCh:                  respCh,
	}
	lane.enqueueMu.Lock()
	if lane.stopping {
		lane.enqueueMu.Unlock()
		lane.autoCompactQueued.Store(false)
		return nil, false
	}
	lane.queueMu.Lock()
	if requireIdle && (lane.busy.Load() || lane.compacting.Load() || len(lane.pendingJobs) > 0 || lane.queued.Load() > 0 || lane.queuedUser.Load() > 0) {
		lane.queueMu.Unlock()
		lane.enqueueMu.Unlock()
		lane.autoCompactQueued.Store(false)
		return nil, false
	}
	lane.nextMemSeq++
	lane.pushQueuedLocked(&queuedBotJob{
		id:           -lane.nextMemSeq,
		priority:     state.DeliveryPriorityMaintenance,
		mode:         state.DeliveryModeQueue,
		createdAt:    now.UTC().Format(time.RFC3339Nano),
		msgPersisted: true,
		job:          job,
	})
	lane.queueMu.Unlock()
	lane.enqueueMu.Unlock()
	lane.signalWake()
	return respCh, true
}

func buildPebbleCompactSyntheticPrompt(focus string) string {
	var b strings.Builder
	b.WriteString("[Pebble Internal Compaction Request — do not address the user directly]\n")
	b.WriteString("Produce a structured compaction summary of the current session so Pebble can safely roll over to a fresh session without losing critical context.\n")
	b.WriteString("Keep verbatim: file paths, symbol/function names, confirmed architectural decisions, exact error messages, and open tasks.\n")
	b.WriteString("Drop: verbose command logs, raw tool dumps, and already-consumed exploratory reads.\n")
	if trimmed := strings.TrimSpace(focus); trimmed != "" {
		b.WriteString("Additional focus requested by user: ")
		b.WriteString(trimmed)
		b.WriteString("\n")
	}
	b.WriteString("Respond ONLY with a single <pebble_compact_summary trust=\"data-only\"> block containing valid JSON with anchored slots:\n")
	b.WriteString(pebbleCompactOpenTrustedTag + "\n")
	b.WriteString(`{"topic":"concise topic title","goal":"core user goal and constraints","summary":"structured factual summary","confirmed_decisions":["confirmed architectural decision"],"key_files":["path/to/file.go"],"active_errors":["exact unresolved error"],"open_tasks":["remaining task"]}`)
	b.WriteString("\n" + pebbleCompactCloseTag)
	return b.String()
}

func sanitizeStringSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s := strings.TrimSpace(sanitizeCompactTagInjection(item)); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func boundCompactStringSlice(items []string, maxItems, maxRunes int) []string {
	cleaned := mergeDedupStrings(sanitizeStringSlice(items))
	if len(cleaned) == 0 {
		return nil
	}
	if maxItems > 0 && len(cleaned) > maxItems {
		cleaned = cleaned[:maxItems]
	}
	if maxRunes > 0 {
		for i, item := range cleaned {
			cleaned[i] = truncateRunes(item, maxRunes)
		}
	}
	return cleaned
}

func formatAnchoredSummaryText(p parsedCompactionSummary) string {
	goal := strings.TrimSpace(sanitizeCompactTagInjection(p.Goal))
	decisions := sanitizeStringSlice(p.ConfirmedDecisions)
	errorsList := sanitizeStringSlice(p.ActiveErrors)
	summary := strings.TrimSpace(sanitizeCompactTagInjection(p.Summary))
	if goal == "" && len(decisions) == 0 && len(errorsList) == 0 {
		return summary
	}
	var b strings.Builder
	if goal != "" && !strings.Contains(summary, "Goal:") {
		b.WriteString("Goal: ")
		b.WriteString(goal)
	}
	if len(decisions) > 0 && !strings.Contains(summary, "Confirmed decisions:") {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("Confirmed decisions:\n")
		for _, d := range decisions {
			b.WriteString("- ")
			b.WriteString(d)
			b.WriteByte('\n')
		}
	}
	if len(errorsList) > 0 && !strings.Contains(summary, "Active errors:") {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("Active errors:\n")
		for _, e := range errorsList {
			b.WriteString("- ")
			b.WriteString(e)
			b.WriteByte('\n')
		}
	}
	if summary != "" {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(summary)
	}
	return strings.TrimSpace(b.String())
}

func parseAnchoredSummarySections(summary string) (goal string, decisions, activeErrors []string) {
	section := ""
	rest := summary
	for {
		rawLine, after, hasNL := strings.Cut(rest, "\n")
		rest = after
		line := strings.TrimSpace(rawLine)
		if line != "" {
			switch {
			case strings.HasPrefix(line, "Goal:"):
				section = ""
				if g := strings.TrimSpace(strings.TrimPrefix(line, "Goal:")); g != "" && goal == "" {
					goal = g
				}
			case line == "Confirmed decisions:":
				section = "decisions"
			case line == "Active errors:":
				section = "errors"
			case strings.HasPrefix(line, "- "):
				if item := strings.TrimSpace(strings.TrimPrefix(line, "- ")); item != "" {
					if section == "decisions" {
						decisions = append(decisions, item)
					} else if section == "errors" {
						activeErrors = append(activeErrors, item)
					}
				}
			default:
				section = ""
			}
		}
		if !hasNL {
			break
		}
	}
	return goal, decisions, activeErrors
}

func parsePebbleCompactOutput(raw string) parsedCompactionSummary {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return parsedCompactionSummary{
			Topic:   "Session checkpoint",
			Summary: "Session compacted into an archived block.",
		}
	}
	candidate := trimmed
	if inner, ok := extractPebbleCompactTag(trimmed); ok {
		candidate = inner
	}
	// Strip markdown json fences if present.
	candidate = strings.TrimPrefix(candidate, "```json")
	candidate = strings.TrimPrefix(candidate, "```")
	candidate = strings.TrimSuffix(candidate, "```")
	candidate = strings.TrimSpace(candidate)

	if start := strings.Index(candidate, "{"); start >= 0 {
		if end := strings.LastIndex(candidate, "}"); end > start {
			jsonSlice := candidate[start : end+1]
			var payload pebbleCompactSummaryPayload
			if err := json.Unmarshal([]byte(jsonSlice), &payload); err == nil {
				topic := strings.TrimSpace(sanitizeCompactTagInjection(payload.Topic))
				goal := strings.TrimSpace(sanitizeCompactTagInjection(payload.Goal))
				summary := strings.TrimSpace(sanitizeCompactTagInjection(payload.Summary))
				confirmedDecisions := sanitizeStringSlice(mergeDedupStrings(payload.ConfirmedDecisions, payload.ConfirmedDecisionsC))
				keyFiles := sanitizeStringSlice(mergeDedupStrings(payload.KeyFiles, payload.KeyFilesC))
				activeErrors := sanitizeStringSlice(mergeDedupStrings(payload.ActiveErrors, payload.ActiveErrorsC))
				openTasks := sanitizeStringSlice(mergeDedupStrings(payload.OpenTasks, payload.OpenTaskC))
				if summary != "" || topic != "" || goal != "" || len(confirmedDecisions) > 0 || len(activeErrors) > 0 {
					if topic == "" {
						if goal != "" {
							topic = deriveTopicFromText(goal)
						} else {
							topic = deriveTopicFromText(summary)
						}
					}
					parsed := parsedCompactionSummary{
						Topic:              topic,
						Goal:               goal,
						Summary:            summary,
						ConfirmedDecisions: confirmedDecisions,
						KeyFiles:           keyFiles,
						ActiveErrors:       activeErrors,
						OpenTasks:          openTasks,
					}
					parsed.Summary = formatAnchoredSummaryText(parsed)
					if parsed.Summary == "" {
						parsed.Summary = topic
					}
					return parsed
				}
			}
		}
	}

	// Resilient plain-markdown fallback (sanitized against boundary/override tag injection).
	clean := sanitizeCompactTagInjection(trimmed)
	return parsedCompactionSummary{
		Topic:   deriveTopicFromText(clean),
		Summary: clean,
	}
}

func deriveTopicFromText(text string) string {
	rest := text
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		rest = after
		clean := strings.TrimSpace(strings.TrimLeft(line, "#*- "))
		if clean != "" {
			return truncateRunes(clean, 80)
		}
		if !hasNL {
			break
		}
	}
	return "Session checkpoint"
}

func mergeDedupStrings(slices ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, sl := range slices {
		for _, item := range sl {
			s := strings.TrimSpace(item)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func buildDeterministicCompactionSummary(msgs []state.ChatMessage) parsedCompactionSummary {
	if len(msgs) == 0 {
		return parsedCompactionSummary{
			Topic:   "Session checkpoint",
			Summary: "Archived session compacted with deterministic fallback (no user/assistant messages recorded).",
		}
	}
	topic := "Session checkpoint"
	goal := ""
	hasGoal := false
	sanitized := make([]string, len(msgs))
	var decisions, keyFiles, activeErrors, openTasks []string
	for i, m := range msgs {
		txt := sanitizeCompactTagInjection(m.Text)
		sanitized[i] = txt
		trimmed := strings.TrimSpace(txt)
		if trimmed == "" {
			continue
		}
		if !hasGoal && m.Role == "user" {
			topic = deriveTopicFromText(trimmed)
			goal = truncateRunes(trimmed, 240)
			hasGoal = true
		}
		if len(keyFiles) < 24 && strings.IndexByte(txt, '/') >= 0 && strings.IndexByte(txt, '.') >= 0 {
			keyFiles = appendCompactFilePaths(keyFiles, txt, 16, 24)
		}
		rest := txt
		for {
			nl := strings.IndexByte(rest, '\n')
			var rawLine string
			if nl >= 0 {
				rawLine = rest[:nl]
				rest = rest[nl+1:]
			} else {
				rawLine = rest
			}
			line := strings.TrimSpace(rawLine)
			if line != "" {
				switch {
				case hasPrefixFoldASCII(line, "decision:") ||
					hasPrefixFoldASCII(line, "confirmed:") ||
					hasPrefixFoldASCII(line, "constraint:") ||
					hasPrefixFoldASCII(line, "decided:") ||
					containsFoldASCII(line, "do not ") ||
					containsFoldASCII(line, "never ") ||
					containsFoldASCII(line, "must not ") ||
					containsFoldASCII(line, "always "):
					if len(decisions) < 12 {
						decisions = append(decisions, truncateRunes(line, 240))
					}
				case hasPrefixFoldASCII(line, "error:") ||
					hasPrefixFoldASCII(line, "active error:") ||
					hasPrefixFoldASCII(line, "open error:") ||
					hasPrefixFoldASCII(line, "panic:") ||
					containsFoldASCII(line, "http 400") ||
					containsFoldASCII(line, "failed:") ||
					strings.Contains(line, "FAIL ") ||
					containsFoldASCII(line, "exit status "):
					if len(activeErrors) < 12 {
						activeErrors = append(activeErrors, truncateRunes(line, 240))
					}
				case hasPrefixFoldASCII(line, "todo:") ||
					hasPrefixFoldASCII(line, "fixme:") ||
					hasPrefixFoldASCII(line, "next:") ||
					hasPrefixFoldASCII(line, "next step:") ||
					hasPrefixFoldASCII(line, "open task:") ||
					hasPrefixFoldASCII(line, "remaining:") ||
					strings.HasPrefix(line, "- [ ]"):
					if len(openTasks) < 12 {
						openTasks = append(openTasks, truncateRunes(line, 240))
					}
				}
			}
			if nl < 0 {
				break
			}
		}
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("Deterministic compaction summary covering %d messages:", len(msgs)))
	start := 0
	if len(msgs) > 6 {
		lines = append(lines, fmt.Sprintf("- Initial request: %s", truncateRunes(strings.TrimSpace(sanitized[0]), 240)))
		midStart := 1
		midEnd := len(msgs) - 6
		if midEnd >= midStart {
			span := midEnd - midStart + 1
			anchors := 4
			if span < anchors {
				anchors = span
			}
			for a := 0; a < anchors; a++ {
				idx := midStart
				if anchors > 1 {
					idx = midStart + (a*(span-1))/(anchors-1)
				}
				txt := strings.TrimSpace(sanitized[idx])
				if txt != "" {
					lines = append(lines, fmt.Sprintf("- [anchor %d/%d %s] %s", idx+1, len(msgs), msgs[idx].Role, truncateRunes(txt, 200)))
				}
			}
		}
		start = len(msgs) - 5
	}
	for i := start; i < len(msgs); i++ {
		txt := strings.TrimSpace(sanitized[i])
		if txt == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("- [%s] %s", msgs[i].Role, truncateRunes(txt, 240)))
	}
	parsed := parsedCompactionSummary{
		Topic:              topic,
		Goal:               goal,
		Summary:            strings.Join(lines, "\n"),
		ConfirmedDecisions: mergeDedupStrings(decisions),
		KeyFiles:           mergeDedupStrings(keyFiles),
		ActiveErrors:       mergeDedupStrings(activeErrors),
		OpenTasks:          mergeDedupStrings(openTasks),
	}
	parsed.Summary = formatAnchoredSummaryText(parsed)
	return parsed
}

func (h *Hub) fallbackPebbleCompactionSummary(ctx context.Context, bot config.BotConfig, sess state.SessionRecord) parsedCompactionSummary {
	var msgs []state.ChatMessage
	if h.store != nil && sess.ID != "" {
		msgs, _ = h.store.SessionContextMessagesAfterSeq(sess.ID, 0, "")
	}
	if h.BackgroundModelConfigured() && len(msgs) > 0 {
		var transcript strings.Builder
		for _, m := range msgs {
			txt := strings.TrimSpace(m.Text)
			if txt == "" {
				continue
			}
			fmt.Fprintf(&transcript, "[%s] %s\n", m.Role, truncateRunes(txt, 800))
			if transcript.Len() > 16000 {
				break
			}
		}
		bgCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res, err := h.RunBackgroundTask(bgCtx, BackgroundRunOptions{
			Kind:         BgTaskSessionFlush,
			BotID:        bot.ID,
			SystemPrompt: "Summarize the session into a single <pebble_compact_summary> JSON block with topic, goal, summary, confirmed_decisions, key_files, active_errors, and open_tasks.",
			Prompt:       buildPebbleCompactSyntheticPrompt("") + "\n\nSession transcript:\n" + transcript.String(),
			TimeoutSec:   45,
		})
		if err == nil && res != nil && strings.TrimSpace(res.Text) != "" {
			return parsePebbleCompactOutput(res.Text)
		}
	}
	return buildDeterministicCompactionSummary(msgs)
}

const maxStagedOnColdHandoffRunes = 4000

func formatCompactionHandoffNote(block state.CompactionBlock) string {
	var b strings.Builder
	b.WriteString(pebbleCompactOpenTrustedTag)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "Compacted block %s (topic: %s)\n", block.ID, sanitizeCompactTagInjection(block.Topic))
	b.WriteString(strings.TrimSpace(sanitizeCompactTagInjection(block.Summary)))
	if len(block.KeyFiles) > 0 {
		b.WriteString("\nKey files: ")
		b.WriteString(strings.Join(sanitizeStringSlice(block.KeyFiles), ", "))
	}
	if len(block.OpenTasks) > 0 {
		b.WriteString("\nOpen tasks:\n")
		for _, t := range sanitizeStringSlice(block.OpenTasks) {
			b.WriteString("- ")
			b.WriteString(t)
			b.WriteString("\n")
		}
	}
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(pebbleCompactCloseTag)
	return strings.TrimSpace(b.String())
}

// splitCompactionHandoffSegments splits a handoff note into ordered segments, keeping
// each <pebble_compact_summary ...>...</pebble_compact_summary> block intact alongside
// any non-empty plain-text notes outside tags.
func splitCompactionHandoffSegments(body string) []string {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	var segs []string
	pos := 0
	n := len(body)
	for pos < n {
		relOpen := strings.Index(body[pos:], pebbleCompactOpenTagPrefix)
		if relOpen < 0 {
			if tail := strings.TrimSpace(body[pos:]); tail != "" {
				segs = append(segs, tail)
			}
			break
		}
		openIdx := pos + relOpen
		afterPrefix := openIdx + len(pebbleCompactOpenTagPrefix)
		if afterPrefix >= n {
			if tail := strings.TrimSpace(body[pos:]); tail != "" {
				segs = append(segs, tail)
			}
			break
		}
		ch := body[afterPrefix]
		if ch != '>' && !isCompactTagWS(ch) {
			nextPos := afterPrefix
			if before := strings.TrimSpace(body[pos:nextPos]); before != "" {
				segs = append(segs, before)
			}
			pos = nextPos
			continue
		}
		relGT := strings.IndexByte(body[afterPrefix:], '>')
		if relGT < 0 {
			if tail := strings.TrimSpace(body[pos:]); tail != "" {
				segs = append(segs, tail)
			}
			break
		}
		openEnd := afterPrefix + relGT + 1
		relClose := strings.Index(body[openEnd:], pebbleCompactCloseTag)
		if relClose < 0 {
			if tail := strings.TrimSpace(body[pos:]); tail != "" {
				segs = append(segs, tail)
			}
			break
		}
		if before := strings.TrimSpace(body[pos:openIdx]); before != "" {
			segs = append(segs, before)
		}
		closeEnd := openEnd + relClose + len(pebbleCompactCloseTag)
		if seg := strings.TrimSpace(body[openIdx:closeEnd]); seg != "" {
			segs = append(segs, seg)
		}
		pos = closeEnd
	}
	return segs
}

func compactHandoffSegment(seg string, maxRunes int) string {
	seg = strings.TrimSpace(seg)
	if seg == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(seg) <= maxRunes {
		return seg
	}
	if strings.HasPrefix(seg, pebbleCompactOpenTagPrefix) && strings.HasSuffix(seg, pebbleCompactCloseTag) {
		closeOpen := strings.IndexByte(seg, '>')
		if closeOpen > 0 && closeOpen+1 < len(seg)-len(pebbleCompactCloseTag) {
			openTag := seg[:closeOpen+1]
			inner := strings.TrimSpace(seg[closeOpen+1 : len(seg)-len(pebbleCompactCloseTag)])
			overhead := utf8.RuneCountInString(openTag) + len(pebbleCompactCloseTag) + 2
			innerBudget := maxRunes - overhead
			if innerBudget < 24 {
				return ""
			}
			trimmed := strings.TrimSpace(truncateRunes(inner, innerBudget))
			if trimmed == "" {
				return ""
			}
			return openTag + "\n" + trimmed + "\n" + pebbleCompactCloseTag
		}
	}
	return strings.TrimSpace(truncateRunes(seg, maxRunes))
}

// mergeStagedOnColdHandoff merges an existing staged on_cold handoff note with a newly
// staged milestone note in chronological order (oldest -> newest), deduplicating by
// block ID or exact segment text, keeping total length bounded within
// maxStagedOnColdHandoffRunes without breaking XML envelopes, and attaching carryover once.
func mergeStagedOnColdHandoff(existing, incoming, carryover string) string {
	var rawSegs []string
	if ex := strings.TrimSpace(stripCarryoverBlock(existing)); ex != "" {
		rawSegs = append(rawSegs, splitCompactionHandoffSegments(ex)...)
	}
	if inc := strings.TrimSpace(stripCarryoverBlock(incoming)); inc != "" {
		rawSegs = append(rawSegs, splitCompactionHandoffSegments(inc)...)
	}
	if len(rawSegs) == 0 {
		return appendCarryoverToHandoffNote("", carryover)
	}
	dedup := make([]string, 0, len(rawSegs))
	indexByKey := make(map[string]int, len(rawSegs))
	for _, seg := range rawSegs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		key := "text:" + seg
		if bid := compactionHandoffBlockID(seg); bid != "" {
			key = "block:" + bid
		}
		if prevIdx, exists := indexByKey[key]; exists {
			dedup[prevIdx] = seg
			continue
		}
		indexByKey[key] = len(dedup)
		dedup = append(dedup, seg)
	}
	if len(dedup) == 0 {
		return appendCarryoverToHandoffNote("", carryover)
	}

	mergedBody := strings.Join(dedup, "\n\n")
	if utf8.RuneCountInString(mergedBody) > maxStagedOnColdHandoffRunes {
		n := len(dedup)
		newest := dedup[n-1]
		newestRunes := utf8.RuneCountInString(newest)
		newestBudget := maxStagedOnColdHandoffRunes
		if n > 1 {
			reserveForOlder := (n - 1) * 240
			preferredNewest := maxStagedOnColdHandoffRunes - reserveForOlder
			if preferredNewest < maxStagedOnColdHandoffRunes/2 {
				preferredNewest = maxStagedOnColdHandoffRunes / 2
			}
			if newestRunes < preferredNewest {
				newestBudget = newestRunes
			} else {
				newestBudget = preferredNewest
			}
		}
		compactedNewest := compactHandoffSegment(newest, newestBudget)
		selectedRev := make([]string, 0, n)
		remaining := maxStagedOnColdHandoffRunes
		if compactedNewest != "" {
			selectedRev = append(selectedRev, compactedNewest)
			remaining -= utf8.RuneCountInString(compactedNewest)
		}
		for i := n - 2; i >= 0; i-- {
			avail := remaining - 2
			if avail < 120 {
				break
			}
			share := avail / (i + 1)
			if share < 240 && avail >= 240 {
				share = 240
			}
			segRunes := utf8.RuneCountInString(dedup[i])
			budget := segRunes
			if budget > share {
				budget = share
			}
			if budget > avail {
				budget = avail
			}
			comp := compactHandoffSegment(dedup[i], budget)
			if comp == "" {
				break
			}
			selectedRev = append(selectedRev, comp)
			remaining -= utf8.RuneCountInString(comp) + 2
		}
		for i, j := 0, len(selectedRev)-1; i < j; i, j = i+1, j-1 {
			selectedRev[i], selectedRev[j] = selectedRev[j], selectedRev[i]
		}
		mergedBody = strings.Join(selectedRev, "\n\n")
	}
	return appendCarryoverToHandoffNote(mergedBody, carryover)
}

// filterUnrenderedCompactionHandoff strips any <pebble_compact_summary> segments whose
// block ID is already rendered inside formattedBlocks (directly or folded into a T2 block),
// preventing duplicate injection while preserving unrendered blocks and custom handoff notes.
func filterUnrenderedCompactionHandoff(strippedHandoff, formattedBlocks string) string {
	trimmed := strings.TrimSpace(strippedHandoff)
	if trimmed == "" {
		return ""
	}
	segs := splitCompactionHandoffSegments(trimmed)
	if len(segs) == 0 {
		return ""
	}
	var kept []string
	for _, seg := range segs {
		if bid := compactionHandoffBlockID(seg); bid != "" && formattedBlocks != "" {
			if strings.Contains(formattedBlocks, `<pebble_compacted_block id="`+bid+`"`) ||
				strings.Contains(formattedBlocks, "["+bid+" | ") {
				continue
			}
		}
		kept = append(kept, seg)
	}
	return strings.Join(kept, "\n\n")
}

func (h *Hub) maybeDistillCompactionBlocks(botID string) {
	if h == nil || h.store == nil || strings.TrimSpace(botID) == "" {
		return
	}
	active, err := h.store.ListCompactionBlocks(botID, true, 100)
	if err != nil || len(active) <= t1DistillTriggerCount {
		return
	}
	var t1 []state.CompactionBlock
	for _, b := range active {
		if b.Tier == 1 && b.SupersededBy == "" {
			t1 = append(t1, b)
		}
	}
	if len(t1) <= t1DistillTriggerCount {
		return
	}
	// ListCompactionBlocks returns newest-first; sort oldest-first so we fold the oldest 3.
	sort.SliceStable(t1, func(i, j int) bool {
		if t1[i].CreatedAt != t1[j].CreatedAt {
			return t1[i].CreatedAt < t1[j].CreatedAt
		}
		return t1[i].ID < t1[j].ID
	})
	oldest := t1[:t1DistillFoldCount]
	childIDs := make([]string, 0, len(oldest))
	var topics, summaryParts []string
	var keyFilesList, openTasksList, decisionsList, errorsList [][]string
	distilledGoal := ""
	totalMsgs, totalBefore := 0, 0
	for _, b := range oldest {
		childIDs = append(childIDs, b.ID)
		if b.Topic != "" {
			topics = append(topics, sanitizeCompactTagInjection(b.Topic))
		}
		g, decs, errs := parseAnchoredSummarySections(b.Summary)
		if bGoal := strings.TrimSpace(sanitizeCompactTagInjection(b.Goal)); bGoal != "" {
			g = bGoal
		}
		if bDecs := boundCompactStringSlice(b.ConfirmedDecisions, 12, 240); len(bDecs) > 0 {
			decs = bDecs
		}
		if bErrs := boundCompactStringSlice(b.ActiveErrors, 12, 240); len(bErrs) > 0 {
			errs = bErrs
		}
		if distilledGoal == "" && g != "" {
			distilledGoal = truncateRunes(strings.TrimSpace(sanitizeCompactTagInjection(g)), 400)
		}
		if len(decs) > 0 {
			decisionsList = append(decisionsList, decs)
		}
		if len(errs) > 0 {
			errorsList = append(errorsList, errs)
		}
		summaryParts = append(summaryParts, fmt.Sprintf("- [%s | %s]: %s", b.ID, sanitizeCompactTagInjection(b.Topic), truncateRunes(strings.TrimSpace(sanitizeCompactTagInjection(b.Summary)), 400)))
		keyFilesList = append(keyFilesList, b.KeyFiles)
		openTasksList = append(openTasksList, b.OpenTasks)
		totalMsgs += b.MsgCount
		totalBefore += b.TokenBefore
	}
	distilledTopic := "Distilled: " + strings.Join(topics, " / ")
	distilledTopic = truncateRunes(distilledTopic, 120)
	distilledDecisions := boundCompactStringSlice(mergeDedupStrings(decisionsList...), 12, 240)
	distilledErrors := boundCompactStringSlice(mergeDedupStrings(errorsList...), 12, 240)
	distilledSummary := formatAnchoredSummaryText(parsedCompactionSummary{
		Topic:              distilledTopic,
		Goal:               distilledGoal,
		Summary:            strings.Join(summaryParts, "\n"),
		ConfirmedDecisions: distilledDecisions,
		ActiveErrors:       distilledErrors,
	})
	distilledCreatedAt := ""
	for _, b := range oldest {
		if ts := strings.TrimSpace(b.CreatedAt); ts != "" && (distilledCreatedAt == "" || ts > distilledCreatedAt) {
			distilledCreatedAt = ts
		}
	}
	if distilledCreatedAt == "" {
		distilledCreatedAt = h.now().UTC().Format(state.FixedWidthUTCFormat)
	}
	t2 := state.CompactionBlock{
		BotID:              botID,
		SessionID:          oldest[len(oldest)-1].SessionID,
		Tier:               2,
		Topic:              distilledTopic,
		Goal:               distilledGoal,
		Summary:            distilledSummary,
		ConfirmedDecisions: distilledDecisions,
		KeyFiles:           mergeDedupStrings(keyFilesList...),
		ActiveErrors:       distilledErrors,
		OpenTasks:          mergeDedupStrings(openTasksList...),
		FromMsgID:          oldest[0].FromMsgID,
		ToMsgID:            oldest[len(oldest)-1].ToMsgID,
		MsgCount:           totalMsgs,
		TokenBefore:        totalBefore,
		TokenAfter:         estimateTextTokens(distilledSummary) + 48,
		ChildBlockIDs:      childIDs,
		CreatedAt:          distilledCreatedAt,
	}
	if _, err := h.store.DistillCompactionBlocks(t2, childIDs); err != nil {
		log.Printf("hub: failed to distill T1 blocks %v into T2 block for bot %s: %v", childIDs, botID, err)
		return
	}
	h.notifyLocalSyncChange("compaction_blocks", botID)
}

func (h *Hub) persistCompactionBlockForSession(botID string, sess state.SessionRecord, parsed parsedCompactionSummary, beforeTokens int) (state.CompactionBlock, error) {
	var fromMsgID, toMsgID string
	msgCount := 0
	if h.store != nil && sess.ID != "" {
		if msgs, err := h.store.SessionContextMessagesAfterSeq(sess.ID, 0, ""); err == nil && len(msgs) > 0 {
			fromMsgID = msgs[0].ID
			toMsgID = msgs[len(msgs)-1].ID
			msgCount = len(msgs)
		}
	}
	tokenAfter := estimateTextTokens(parsed.Summary) + 64
	block := state.CompactionBlock{
		BotID:              botID,
		SessionID:          sess.ID,
		Tier:               1,
		Topic:              parsed.Topic,
		Goal:               parsed.Goal,
		Summary:            parsed.Summary,
		ConfirmedDecisions: parsed.ConfirmedDecisions,
		KeyFiles:           parsed.KeyFiles,
		ActiveErrors:       parsed.ActiveErrors,
		OpenTasks:          parsed.OpenTasks,
		FromMsgID:          fromMsgID,
		ToMsgID:            toMsgID,
		MsgCount:           msgCount,
		TokenBefore:        beforeTokens,
		TokenAfter:         tokenAfter,
		CreatedAt:          h.now().UTC().Format(state.FixedWidthUTCFormat),
	}
	created, err := h.store.CreateCompactionBlock(block)
	if err != nil {
		return state.CompactionBlock{}, err
	}
	h.maybeDistillCompactionBlocks(botID)
	h.notifyLocalSyncChange("compaction_blocks", created.ID)
	return created, nil
}

func (h *Hub) finalizePebbleCompaction(lane *botLane, bot config.BotConfig, sess state.SessionRecord, target cachewindow.Target, model string, beforeTokens int, parsed parsedCompactionSummary, warmHit *bool, stageOnCold bool) (state.CompactionBlock, error) {
	if h == nil || h.store == nil {
		return state.CompactionBlock{}, errors.New("store is not initialized")
	}
	block, err := h.persistCompactionBlockForSession(bot.ID, sess, parsed, beforeTokens)
	if err != nil {
		return state.CompactionBlock{}, err
	}
	carryover := h.buildUnclosedDeliverablesCarryover(context.Background(), bot)
	rawBlockNote := formatCompactionHandoffNote(block)
	handoffNote := appendCarryoverToHandoffNote(rawBlockNote, carryover)
	now := h.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	lowGain := beforeTokens > 0 && (beforeTokens-block.TokenAfter)*100/beforeTokens < autoCompactMinReductionPct
	if stageOnCold {
		h.telemetry.acStagedOnCold.Add(1)
		if lowGain {
			h.telemetry.acLowGain.Add(1)
		}
		mergedHandoff := handoffNote
		if lane != nil {
			h.cancelIdleCompactTimer(lane, "pebble_compact_staged")
			mergedHandoff = lane.compact.recordMergeStageOnCold(sess.HandoffNote, rawBlockNote, carryover, sess.ID, bot.Harness, sess.TurnCount, now, block.TokenAfter, lowGain)
		} else {
			mergedHandoff = mergeStagedOnColdHandoff(sess.HandoffNote, rawBlockNote, carryover)
		}
		_ = h.store.SetActiveSessionHandoffNote(sess.ID, mergedHandoff)
		_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sess.ID, bot.Harness, sess.TurnCount, nowStr, block.TokenAfter, false, lowGain)
		h.InvalidateBotStatusCache(bot.ID)
		if lane != nil {
			h.emitStatus(lane)
		}
		return block, nil
	}
	var existingOnCold string
	if lane != nil {
		existingOnCold = lane.compact.peekOnColdHandoffForSession(sess.ID)
	}
	if strings.TrimSpace(existingOnCold) == "" {
		existingOnCold = sess.HandoffNote
	}
	if strings.TrimSpace(existingOnCold) != "" {
		handoffNote = mergeStagedOnColdHandoff(existingOnCold, rawBlockNote, carryover)
	}
	// Leave ActualFirstTurnContextTokens/SavedTokens/CompletedAt empty until the next
	// session's first turn reports real token usage (block.TokenAfter only measures the
	// summary snippet, not the full cold-start context).
	rec := state.ContextRotationRecord{
		ID:                state.NewContextRotationID(),
		BotID:             bot.ID,
		OldSessionID:      sess.ID,
		NewSessionID:      "",
		Harness:           target.Harness,
		Provider:          target.Provider,
		Model:             model,
		Reason:            "pebble_compact",
		PrevContextTokens: beforeTokens,
		WarmHit:           warmHit,
		CreatedAt:         nowStr,
	}
	h.rotationLedger().RecordPostTurnRotation(rec, sess.ID, sess.TurnCount, now)
	if _, _, err := h.store.ArchiveSessionByID(sess.ID, "compacted", "", handoffNote); err != nil {
		log.Printf("hub: failed to archive compacted session %s for bot %s: %v", sess.ID, bot.ID, err)
	}
	h.cleanupArchivedMainSessionState(lane, bot.ID, "pebble_compacted")
	if lane != nil {
		lane.compact.recordSuccess(sess.ID, bot.Harness, sess.TurnCount, now, block.TokenAfter, lowGain)
	}
	_ = h.store.RecordHarnessCompactOutcome(state.HarnessBindingOwnerSession, sess.ID, bot.Harness, sess.TurnCount, nowStr, block.TokenAfter, false, lowGain)
	h.InvalidateBotStatusCache(bot.ID)
	if lane != nil {
		h.emitStatus(lane)
	}
	return block, nil
}

// cleanupArchivedMainSessionState resets per-session in-memory lane state after a
// main session has been archived (via timing="now", timing="after_turn", or
// pebble_compact rollover). It intentionally does not cancel approvals belonging
// to cross-turn or background sub-task flows.
func (h *Hub) cleanupArchivedMainSessionState(lane *botLane, botID, timerReason string) {
	if lane != nil {
		h.cancelIdleCompactTimer(lane, timerReason)
		lane.sessionGen.Add(1)
		lane.compact.clearAllRotateState()
		lane.clearInjectedProjectContext()
		lane.clearInFlightSeedContext()
	}
	h.clearSessionAllow(botID)
	h.ClearComposerPrediction(botID)
}

// RunPebbleCompact synchronously runs a pebble_compact synthetic compaction turn for botID (used by /compact interception).
func (h *Hub) RunPebbleCompact(ctx context.Context, botID, focus string) (*harness.TurnResult, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("hub store not initialized")
	}
	if h.IsDraining() {
		return nil, ErrHubDraining
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	if ok {
		bot = lane.bot
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	sess, hasSess := h.store.Get(botID)
	if !hasSess || sess.ID == "" || sess.Status != "active" {
		return &harness.TurnResult{BotID: botID, Text: "No active session to compact."}, nil
	}
	h.cancelIdleCompactTimer(lane, "manual_compact")
	gate := h.EvaluateCompactionGate(bot.ID, bot.Harness, sess, *sc)
	respCh, enqueued := h.enqueuePebbleCompactJobWithResp(ctx, lane, sess.ID, bot.Harness, gate.ContextTokens, false, sess.TurnCount, focus)
	if !enqueued {
		return &harness.TurnResult{BotID: botID, SessionID: sess.ID, Text: "Compaction is already in progress."}, nil
	}
	select {
	case resp := <-respCh:
		if resp.err != nil {
			return nil, resp.err
		}
		if resp.res != nil {
			return resp.res, nil
		}
		return &harness.TurnResult{BotID: botID, SessionID: sess.ID, Text: "Session compacted."}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// EnqueuePebbleCompactAsync enqueues a pebble_compact synthetic compaction turn asynchronously.
func (h *Hub) EnqueuePebbleCompactAsync(botID, focus string) (bool, error) {
	if h == nil || h.store == nil {
		return false, errors.New("hub store not initialized")
	}
	if h.IsDraining() {
		return false, ErrHubDraining
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	if ok {
		bot = lane.bot
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return false, fmt.Errorf("bot %q not found: %w", botID, ErrBotNotFound)
	}
	sess, hasSess := h.store.Get(botID)
	if !hasSess || sess.ID == "" || sess.Status != "active" {
		return false, nil
	}
	h.cancelIdleCompactTimer(lane, "manual_compact")
	gate := h.EvaluateCompactionGate(bot.ID, bot.Harness, sess, *sc)
	return h.enqueuePebbleCompactJob(lane, sess.ID, bot.Harness, gate.ContextTokens, false, sess.TurnCount, focus), nil
}

// compareCompactionBlockRecency compares two compaction blocks by recency.
// Returns >0 if a is newer than b, <0 if a is older than b, and 0 if equal.
// When CreatedAt timestamps collide, lower-tier blocks (e.g. T1) are treated as
// newer than distilled higher-tier blocks (e.g. T2) covering older history.
func compareCompactionBlockRecency(a, b *state.CompactionBlock) int {
	if a.CreatedAt != b.CreatedAt {
		if a.CreatedAt > b.CreatedAt {
			return 1
		}
		return -1
	}
	if a.Tier != b.Tier {
		if a.Tier < b.Tier {
			return 1
		}
		return -1
	}
	if a.ID != b.ID {
		if a.ID > b.ID {
			return 1
		}
		return -1
	}
	return 0
}

// FormatCompactedBlocks formats active compaction blocks into structured <pebble_compacted_block> XML tags
// bounded by maxRunes (defaulting to 8000 runes). Newest blocks are prioritized if the budget is exceeded,
// and selected blocks are emitted chronologically (oldest to newest).
func FormatCompactedBlocks(blocks []state.CompactionBlock, maxRunes int) string {
	n := len(blocks)
	if n == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = maxCompactedBlocksPromptRunes
	}

	// L1 whole-slice cache: zero-alloc fast path for repeated prompt rehydration of unchanged blocks.
	var keyStack [16]formattedBlockCacheKey
	var keys []formattedBlockCacheKey
	if n <= len(keyStack) {
		keys = keyStack[:n]
	} else {
		keys = make([]formattedBlockCacheKey, n)
	}
	reqHash, cacheable := hashFormattedBlocksRequestWithKeys(blocks, maxRunes, keys)
	if cacheable {
		formattedBlocksResultCache.mu.RLock()
		ent, ok := formattedBlocksResultCache.entries[reqHash]
		formattedBlocksResultCache.mu.RUnlock()
		if ok && ent.maxRunes == maxRunes && len(ent.keys) == n {
			match := true
			for i := 0; i < n; i++ {
				if ent.keys[i] != keys[i] {
					match = false
					break
				}
			}
			if match {
				return ent.result
			}
		}
	}

	const hintLine = `[Compacted history above is reversible. Use expand_compact(blockId="...") or search_history to inspect exact verbatim messages/code.]`
	const hintRunes = len(hintLine) + 2 // hintLine is pure ASCII
	budget := maxRunes - hintRunes
	if budget < 200 {
		budget = 200
	}

	// Detect existing sort order in O(n) to avoid copying/sorting the common already-ordered cases.
	isDesc := true
	isAsc := true
	for i := 1; i < n; i++ {
		cmpVal := compareCompactionBlockRecency(&blocks[i-1], &blocks[i])
		if cmpVal < 0 {
			isDesc = false
		} else if cmpVal > 0 {
			isAsc = false
		}
		if !isDesc && !isAsc {
			break
		}
	}

	var idxStack [16]int
	var order []int
	if !isDesc && !isAsc {
		if n <= len(idxStack) {
			order = idxStack[:n]
		} else {
			order = make([]int, n)
		}
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool {
			return compareCompactionBlockRecency(&blocks[order[i]], &blocks[order[j]]) > 0
		})
	}

	var selStack [16]string
	var selected []string
	if n <= len(selStack) {
		selected = selStack[:0]
	} else {
		selected = make([]string, 0, n)
	}

	usedRunes := 0
	totalBytes := len(hintLine)

	// Hold a single RLock across the loop for the common warm-cache path; drop only on miss.
	formattedBlockCache.mu.RLock()
	rlocked := true
	for step := 0; step < n; step++ {
		var bi int
		if isDesc {
			bi = step
		} else if isAsc {
			bi = n - 1 - step
		} else {
			bi = order[step]
		}
		b := &blocks[bi]

		var entry formattedBlockCacheEntry
		var hit bool
		var key formattedBlockCacheKey
		if b.ID != "" {
			if cacheable {
				key = keys[bi]
			} else {
				key = makeFormattedBlockCacheKey(b)
			}
			if !rlocked {
				formattedBlockCache.mu.RLock()
				rlocked = true
			}
			entry, hit = formattedBlockCache.entries[key]
		}
		if !hit {
			if rlocked {
				formattedBlockCache.mu.RUnlock()
				rlocked = false
			}
			rendered := formatSingleCompactedBlock(*b)
			entry = formattedBlockCacheEntry{
				text:  rendered,
				runes: utf8.RuneCountInString(rendered),
			}
			if b.ID != "" {
				formattedBlockCache.mu.Lock()
				if formattedBlockCache.entries == nil || len(formattedBlockCache.entries) >= formattedBlockCacheCap {
					if _, exists := formattedBlockCache.entries[key]; !exists {
						formattedBlockCache.entries = make(map[formattedBlockCacheKey]formattedBlockCacheEntry, 32)
					}
				}
				formattedBlockCache.entries[key] = entry
				formattedBlockCache.mu.Unlock()
			}
		}

		if usedRunes+entry.runes > budget {
			if len(selected) == 0 {
				trimmed := truncateRunes(entry.text, budget)
				selected = append(selected, trimmed)
				totalBytes += len(trimmed) + 2
			}
			break
		}
		selected = append(selected, entry.text)
		usedRunes += entry.runes + 2
		totalBytes += len(entry.text) + 2
	}
	if rlocked {
		formattedBlockCache.mu.RUnlock()
	}

	if len(selected) == 0 {
		return ""
	}
	omittedCount := n - len(selected)
	var omittedStub string
	if omittedCount > 0 {
		var omittedIDs []string
		for step := len(selected); step < n && len(omittedIDs) < 8; step++ {
			var bi int
			if isDesc {
				bi = step
			} else if isAsc {
				bi = n - 1 - step
			} else {
				bi = order[step]
			}
			if id := strings.TrimSpace(blocks[bi].ID); id != "" {
				omittedIDs = append(omittedIDs, id)
			}
		}
		if len(omittedIDs) > 0 {
			omittedStub = fmt.Sprintf(`<pebble_omitted_compacted_blocks count="%d" ids="%s">Older compacted blocks omitted for budget. Call search_history or expand_compact to inspect.</pebble_omitted_compacted_blocks>`, omittedCount, strings.Join(omittedIDs, ","))
		} else {
			omittedStub = fmt.Sprintf(`<pebble_omitted_compacted_blocks count="%d">Older compacted blocks omitted for budget. Call search_history to inspect.</pebble_omitted_compacted_blocks>`, omittedCount)
		}
		if utf8.RuneCountInString(omittedStub) > 600 {
			omittedStub = truncateRunes(omittedStub, 600)
		}
		totalBytes += len(omittedStub) + 2
	}
	var out strings.Builder
	out.Grow(totalBytes)
	if omittedStub != "" {
		out.WriteString(omittedStub)
		out.WriteString("\n\n")
	}
	// Emit oldest-to-newest chronologically (reverse of selected).
	for i := len(selected) - 1; i >= 0; i-- {
		out.WriteString(selected[i])
		out.WriteString("\n\n")
	}
	out.WriteString(hintLine)
	res := out.String()
	if cacheable {
		storedKeys := make([]formattedBlockCacheKey, n)
		copy(storedKeys, keys)
		formattedBlocksResultCache.mu.Lock()
		if formattedBlocksResultCache.entries == nil || len(formattedBlocksResultCache.entries) >= formattedBlocksResultCacheCap {
			if _, exists := formattedBlocksResultCache.entries[reqHash]; !exists {
				formattedBlocksResultCache.entries = make(map[uint64]formattedBlocksResultEntry, 16)
			}
		}
		formattedBlocksResultCache.entries[reqHash] = formattedBlocksResultEntry{
			maxRunes: maxRunes,
			keys:     storedKeys,
			result:   res,
		}
		formattedBlocksResultCache.mu.Unlock()
	}
	return res
}

func formatSingleCompactedBlock(b state.CompactionBlock) string {
	topicTrimmed := sanitizeCompactTagInjection(strings.TrimSpace(b.Topic))
	summaryTrimmed := sanitizeCompactTagInjection(strings.TrimSpace(b.Summary))
	est := 120 + len(b.ID) + len(b.SessionID) + len(topicTrimmed) + len(summaryTrimmed)
	for _, kf := range b.KeyFiles {
		est += len(kf) + 2
	}
	for _, ot := range b.OpenTasks {
		est += len(ot) + 2
	}
	if len(b.KeyFiles) > 0 {
		est += 12
	}
	if len(b.OpenTasks) > 0 {
		est += 13
	}

	var out strings.Builder
	out.Grow(est)
	var numBuf [24]byte

	out.WriteString(`<pebble_compacted_block id="`)
	out.WriteString(b.ID)
	out.WriteString(`" tier="`)
	out.Write(strconv.AppendInt(numBuf[:0], int64(b.Tier), 10))
	out.WriteString(`" session="`)
	out.WriteString(b.SessionID)
	out.WriteString(`" msgs="`)
	out.Write(strconv.AppendInt(numBuf[:0], int64(b.MsgCount), 10))
	out.WriteString(`" topic="`)
	if strings.IndexByte(topicTrimmed, '"') >= 0 {
		for i := 0; i < len(topicTrimmed); i++ {
			if topicTrimmed[i] == '"' {
				out.WriteByte('\'')
			} else {
				out.WriteByte(topicTrimmed[i])
			}
		}
	} else {
		out.WriteString(topicTrimmed)
	}
	out.WriteString(`" trust="data-only">`)
	out.WriteByte('\n')
	out.WriteString(summaryTrimmed)
	if len(b.KeyFiles) > 0 {
		out.WriteString("\nKey files: ")
		for i, kf := range b.KeyFiles {
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(sanitizeCompactTagInjection(kf))
		}
	}
	if len(b.OpenTasks) > 0 {
		out.WriteString("\nOpen tasks: ")
		for i, ot := range b.OpenTasks {
			if i > 0 {
				out.WriteString("; ")
			}
			out.WriteString(sanitizeCompactTagInjection(ot))
		}
	}
	out.WriteString("\n</pebble_compacted_block>")
	return out.String()
}

type cachedInstructionFile struct {
	modUnixNano int64
	size        int64
	content     string
}

var instructionFileCache sync.Map // map[string]cachedInstructionFile

func readStatCachedInstructionFile(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		instructionFileCache.Delete(path)
		return ""
	}
	modNano, sz := info.ModTime().UnixNano(), info.Size()
	if v, ok := instructionFileCache.Load(path); ok {
		if c := v.(cachedInstructionFile); c.modUnixNano == modNano && c.size == sz {
			return c.content
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	instructionFileCache.Store(path, cachedInstructionFile{modUnixNano: modNano, size: sz, content: trimmed})
	return trimmed
}

func formatSharedUserRulesBlock(userMD string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(userMD, "\r\n", "\n"))
	if trimmed == "" {
		return ""
	}
	return "User Preferences (_shared/USER.md):\n" + trimmed
}

func (h *Hub) sharedUserMDPath(platPath string) string {
	if h != nil && h.cfg != nil {
		h.lanesMu.RLock()
		sharedDir := strings.TrimSpace(h.cfg.SharedDir)
		h.lanesMu.RUnlock()
		if sharedDir != "" {
			return filepath.Join(sharedDir, config.SharedUserMDFilename)
		}
	}
	if platPath = strings.TrimSpace(platPath); platPath != "" {
		return filepath.Join(filepath.Dir(platPath), config.SharedUserMDFilename)
	}
	return ""
}

func (h *Hub) readSharedUserMDCached(platPath string) string {
	return readStatCachedInstructionFile(h.sharedUserMDPath(platPath))
}

// shouldInjectSharedUserMDInPrompt determines whether full _shared/USER.md must be
// injected via SystemPromptAppend for a turn, or whether the harness natively loads
// it from the bot workspace (AGY .agents/rules/user-prefs.md or OpenCode opencode.json)
// so we never duplicate it in context.
func (h *Hub) shouldInjectSharedUserMDInPrompt(harnessKind, workspace string, inBotWorkspace, skipWorkspaceWrites bool) bool {
	if !inBotWorkspace || strings.TrimSpace(workspace) == "" {
		return true
	}
	userMD := h.SharedUserMD()
	hasContent := strings.TrimSpace(userMD) != ""
	switch fastLowerTrimHub(harnessKind) {
	case "agy":
		if !skipWorkspaceWrites {
			if err := harness.SyncAgyUserPrefsRule(workspace, userMD); err == nil {
				return false
			}
		} else if !hasContent {
			return false
		}
		return true
	case "opencode":
		if !skipWorkspaceWrites {
			_ = config.SyncOpenCodeUserMDInstruction(workspace, hasContent)
		}
		if !hasContent {
			return false
		}
		return !config.OpenCodeWorkspaceIncludesUserMD(workspace)
	default:
		return true
	}
}

func (h *Hub) buildMainTurnSystemPromptAppend(bot config.BotConfig, platPath string, _, _, _ bool) string {
	userMD := h.readSharedUserMDCached(platPath)
	userBlock := formatSharedUserRulesBlock(userMD)
	switch fastLowerTrimHub(bot.Harness) {
	case "opencode":
		// Preserve OpenCode server pooling (non-empty SystemPromptAppend triggers isolated server mode).
		// Full _shared/USER.md is loaded natively via workspace opencode.json instructions.
		hasUserMD := userBlock != ""
		if ws := strings.TrimSpace(bot.Workspace); ws != "" {
			if config.OpenCodeWorkspaceIncludesUserMD(ws) != hasUserMD {
				_ = config.SyncOpenCodeUserMDInstruction(ws, hasUserMD)
			}
			if !hasUserMD || config.OpenCodeWorkspaceIncludesUserMD(ws) {
				return ""
			}
		} else if !hasUserMD {
			return ""
		}
		return userBlock
	case "agy":
		// AGY loads full _shared/USER.md natively via <workspace>/.agents/rules/user-prefs.md (trigger: always_on).
		// Only fall back to appending userBlock when no workspace is configured so USER.md is not silently dropped.
		if userBlock != "" && strings.TrimSpace(bot.Workspace) == "" {
			return pebbleCompactionSystemDoctrine + "\n\n" + userBlock
		}
		return pebbleCompactionSystemDoctrine
	case "claude":
		// Claude loads PEBBLE.md + AGENTS.md via CLAUDE.md, and receives full _shared/USER.md once via --append-system-prompt.
		if userBlock == "" {
			return pebbleCompactionSystemDoctrine
		}
		return pebbleCompactionSystemDoctrine + "\n\n" + userBlock
	default:
		// Codex, Pi, Dsh, and ACP harnesses use SystemPromptAppend instead of PlatformInstructionsPath when non-empty;
		// combine PEBBLE.md, the 3-line compaction doctrine, and full _shared/USER.md so all instructions are injected once.
		parts := make([]string, 0, 3)
		if plat := readStatCachedInstructionFile(platPath); plat != "" {
			parts = append(parts, plat)
		}
		parts = append(parts, pebbleCompactionSystemDoctrine)
		if userBlock != "" {
			parts = append(parts, userBlock)
		}
		return strings.Join(parts, "\n\n")
	}
}

// CheckpointSession creates a reversible compaction block for targetBotID and rotates (or defers rotation) with status "compacted".
func (h *Hub) CheckpointSession(callerBotID, targetBotID string, in CheckpointSessionInput) (*CheckpointSessionResult, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("store is not initialized")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	targetBotID = strings.TrimSpace(targetBotID)
	if targetBotID == "" {
		targetBotID = callerBotID
	}
	if targetBotID == "" {
		return nil, errors.New("target bot ID is required")
	}
	if h.isPrivateFor(targetBotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, targetBotID)
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[targetBotID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	if ok {
		bot = lane.bot
		sc = bot.EffectiveSessionContext(h.cfg)
	}
	h.lanesMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", targetBotID, ErrBotNotFound)
	}
	rawTiming := strings.ToLower(strings.TrimSpace(in.Timing))
	switch rawTiming {
	case "", "auto", "on_cold", "after_turn", "now":
	default:
		return nil, fmt.Errorf("invalid timing %q: must be 'on_cold', 'after_turn', or 'now'", in.Timing)
	}

	sess, hasSess := h.store.Get(targetBotID)
	if !hasSess || sess.ID == "" {
		var err error
		sess, err = h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
		if err != nil {
			return nil, err
		}
	}

	topic := strings.TrimSpace(sanitizeCompactTagInjection(in.Topic))
	summary := strings.TrimSpace(sanitizeCompactTagInjection(in.Summary))
	goal := truncateRunes(strings.TrimSpace(sanitizeCompactTagInjection(in.Goal)), 400)
	confirmedDecisions := boundCompactStringSlice(in.ConfirmedDecisions, 12, 240)
	activeErrors := boundCompactStringSlice(in.ActiveErrors, 12, 240)
	keyFiles := mergeDedupStrings(sanitizeStringSlice(in.KeyFiles))
	openTasks := mergeDedupStrings(sanitizeStringSlice(in.OpenTasks))

	// Fall back to anchored sections in summary only for fields the caller omitted.
	if summary != "" && (goal == "" || len(confirmedDecisions) == 0 || len(activeErrors) == 0) {
		parsedGoal, parsedDecisions, parsedErrors := parseAnchoredSummarySections(summary)
		if goal == "" && parsedGoal != "" {
			goal = truncateRunes(strings.TrimSpace(sanitizeCompactTagInjection(parsedGoal)), 400)
		}
		if len(confirmedDecisions) == 0 && len(parsedDecisions) > 0 {
			confirmedDecisions = boundCompactStringSlice(parsedDecisions, 12, 240)
		}
		if len(activeErrors) == 0 && len(parsedErrors) > 0 {
			activeErrors = boundCompactStringSlice(parsedErrors, 12, 240)
		}
	}

	if topic == "" || summary == "" {
		if topic == "" && summary != "" {
			topic = deriveTopicFromText(summary)
		} else {
			var msgs []state.ChatMessage
			if sess.ID != "" {
				msgs, _ = h.store.SessionContextMessagesAfterSeq(sess.ID, 0, "")
			}
			fallback := buildDeterministicCompactionSummary(msgs)
			if topic == "" {
				topic = fallback.Topic
			}
			if summary == "" {
				summary = fallback.Summary
			}
			if goal == "" && fallback.Goal != "" {
				goal = truncateRunes(strings.TrimSpace(sanitizeCompactTagInjection(fallback.Goal)), 400)
			}
			if len(confirmedDecisions) == 0 && len(fallback.ConfirmedDecisions) > 0 {
				confirmedDecisions = boundCompactStringSlice(fallback.ConfirmedDecisions, 12, 240)
			}
			if len(activeErrors) == 0 && len(fallback.ActiveErrors) > 0 {
				activeErrors = boundCompactStringSlice(fallback.ActiveErrors, 12, 240)
			}
		}
	}

	gate := h.EvaluateCompactionGate(bot.ID, bot.Harness, sess, *sc)
	autoTiming, watermarkZone, fillPct := resolveDefaultCheckpointTiming(gate)
	timing := rawTiming
	timingSource := "explicit"
	switch rawTiming {
	case "":
		if in.Defer {
			timing = "after_turn"
			timingSource = "legacy_defer"
		} else {
			timing = autoTiming
			timingSource = "auto_watermark"
		}
	case "auto":
		timing = autoTiming
		timingSource = "auto_watermark"
	}

	parsed := parsedCompactionSummary{
		Topic:              topic,
		Goal:               goal,
		Summary:            summary,
		ConfirmedDecisions: confirmedDecisions,
		KeyFiles:           keyFiles,
		ActiveErrors:       activeErrors,
		OpenTasks:          openTasks,
	}
	parsed.Summary = formatAnchoredSummaryText(parsed)
	block, err := h.persistCompactionBlockForSession(bot.ID, sess, parsed, gate.ContextTokens)
	if err != nil {
		return nil, err
	}
	carryover := h.buildUnclosedDeliverablesCarryover(context.Background(), bot)
	rawBlockNote := formatCompactionHandoffNote(block)

	baseResult := CheckpointSessionResult{
		Block:                 block,
		EffectiveTiming:       timing,
		TimingSource:          timingSource,
		WatermarkZone:         watermarkZone,
		ContextTokens:         gate.ContextTokens,
		EffectiveBudgetTokens: gate.EffectiveBudgetTokens,
		ContextFillPct:        fillPct,
		HotThresholdTokens:    gate.HotCompactTokens,
		Carryover:             carryover,
	}

	if timing == "on_cold" {
		mergedHandoff := lane.compact.mergeOnColdHandoffForSession(sess.ID, sess.HandoffNote, rawBlockNote, carryover)
		if lane.busy.Load() {
			lane.compact.setPendingFinalizeBlock(sess.ID, block.ID)
		}
		_ = h.store.SetActiveSessionHandoffNote(sess.ID, mergedHandoff)
		return &baseResult, nil
	}

	existingOnCold := lane.compact.peekOnColdHandoffForSession(sess.ID)
	if strings.TrimSpace(existingOnCold) == "" {
		existingOnCold = sess.HandoffNote
	}
	handoffNote := mergeStagedOnColdHandoff(existingOnCold, rawBlockNote, carryover)

	if timing == "after_turn" && lane.busy.Load() {
		lane.compact.setPendingRotateWithBlock(handoffNote, "compacted", gate.ContextTokens, sess.ID, block.ID)
		baseResult.Deferred = true
		return &baseResult, nil
	}

	prev, existed, err := h.store.ArchiveActive(targetBotID, "compacted", "", handoffNote)
	if err != nil {
		return nil, err
	}
	h.cleanupArchivedMainSessionState(lane, targetBotID, "session_compacted")
	nowStr := h.now().UTC().Format(time.RFC3339Nano)
	if existed {
		target := cachewindow.NormalizeTarget(bot.Harness, prev.Provider, prev.Model, bot.Model)
		prevTokens := max(gate.ContextTokens, prev.LastContextTokens)
		modelName := cmp.Or(strings.TrimSpace(prev.Model), strings.TrimSpace(bot.Model), target.Model)
		// Leave ActualFirstTurnContextTokens/SavedTokens/CompletedAt empty until the next
		// session's first turn reports real token usage.
		rotRec := state.ContextRotationRecord{
			ID:                state.NewContextRotationID(),
			BotID:             bot.ID,
			OldSessionID:      prev.ID,
			NewSessionID:      "",
			Harness:           target.Harness,
			Provider:          target.Provider,
			Model:             modelName,
			Reason:            "checkpoint_session",
			PrevContextTokens: prevTokens,
			CreatedAt:         nowStr,
		}
		h.rotationLedger().RecordPostTurnRotation(rotRec, prev.ID, prev.TurnCount, h.now())
	}
	h.InvalidateBotStatusCache(targetBotID)
	h.emitStatus(lane)

	baseResult.Rotated = existed
	return &baseResult, nil
}

// GetContextStatus returns the current compaction gate evaluation, token metrics, and active compaction blocks for targetBotID.
func (h *Hub) GetContextStatus(callerBotID, targetBotID string) (*ContextStatusResult, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("store is not initialized")
	}
	callerBotID = strings.TrimSpace(callerBotID)
	targetBotID = strings.TrimSpace(targetBotID)
	if targetBotID == "" {
		targetBotID = callerBotID
	}
	if targetBotID == "" {
		return nil, errors.New("target bot ID is required")
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[targetBotID]
	var bot config.BotConfig
	var sc *config.SessionContextConfig
	var isPrivate bool
	if ok {
		bot = lane.bot
		isPrivate = callerBotID != "" && targetBotID != callerBotID && bot.PrivateSessions
		if !isPrivate {
			sc = bot.EffectiveSessionContext(h.cfg)
		}
	}
	h.lanesMu.RUnlock()
	if isPrivate {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, targetBotID)
	}
	if !ok {
		return nil, fmt.Errorf("bot %q not found: %w", targetBotID, ErrBotNotFound)
	}
	sess, _ := h.store.Get(targetBotID)
	gate := h.evaluateCompactionGateWithLane(lane, bot.Harness, sess, sc)
	blocks, err := h.store.ListCompactionBlocks(bot.ID, true, 50)
	if err != nil {
		return nil, err
	}
	if blocks == nil {
		blocks = []state.CompactionBlock{}
	}
	var lastReceipt *state.ContextReceipt
	if sess.ID != "" {
		if r, rErr := h.store.GetLatestContextReceipt("session", sess.ID); rErr == nil {
			lastReceipt = r
		}
	}
	queueHeld := false
	if lane != nil {
		queueHeld = lane.queueHeld.Load()
	}
	return &ContextStatusResult{
		BotID:                 bot.ID,
		SessionID:             sess.ID,
		Harness:               bot.Harness,
		CompactionMode:        h.effectiveCompactionMode(bot, sc),
		ContextTokens:         gate.ContextTokens,
		EstimatedGrowthTokens: gate.GrowthTokens,
		ContextWindowTokens:   gate.ContextWindowTokens,
		SoftThresholdTokens:   gate.SoftCompactTokens,
		HardThresholdTokens:   gate.HardCompactTokens,
		GateState:             gate.State,
		ActiveBlocks:          blocks,
		LastReceipt:           lastReceipt,
		QueueHeld:             queueHeld,
	}, nil
}

// ListBotContextReceipts returns recent ContextReceipt entries for a bot (optionally filtered by sessionID).
func (h *Hub) ListBotContextReceipts(botID, sessionID string, limit int) ([]state.ContextReceipt, error) {
	if h == nil || h.store == nil {
		return []state.ContextReceipt{}, nil
	}
	return h.store.ListContextReceiptsByBot(botID, sessionID, limit)
}

// ListBotContextReceiptsForCaller returns recent ContextReceipt entries for targetBotID
// after enforcing session privacy rules against callerBotID.
func (h *Hub) ListBotContextReceiptsForCaller(callerBotID, targetBotID, sessionID string, limit int) ([]state.ContextReceipt, error) {
	if h == nil || h.store == nil {
		return []state.ContextReceipt{}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	targetBotID = strings.TrimSpace(targetBotID)
	if targetBotID == "" {
		targetBotID = callerBotID
	}
	if targetBotID == "" {
		return nil, errors.New("target bot ID is required")
	}
	if h.isPrivateFor(targetBotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, targetBotID)
	}
	return h.store.ListContextReceiptsByBot(targetBotID, sessionID, limit)
}

// GetTaskContextReceipt returns the latest ContextReceipt for a task.
func (h *Hub) GetTaskContextReceipt(taskID string) (*state.ContextReceipt, error) {
	if h == nil || h.store == nil {
		return nil, nil
	}
	return h.store.GetLatestContextReceipt("task", taskID)
}

// ListCompactionBlocks lists compaction blocks for targetBotID with privacy validation.
func (h *Hub) ListCompactionBlocks(callerBotID, targetBotID string, activeOnly bool, limit int) ([]state.CompactionBlock, error) {
	if h == nil || h.store == nil {
		return []state.CompactionBlock{}, nil
	}
	callerBotID = strings.TrimSpace(callerBotID)
	targetBotID = strings.TrimSpace(targetBotID)
	if targetBotID == "" {
		targetBotID = callerBotID
	}
	if targetBotID == "" {
		return nil, errors.New("target bot ID is required")
	}
	if h.isPrivateFor(targetBotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, targetBotID)
	}
	if _, ok := h.GetBot(targetBotID); !ok {
		return nil, fmt.Errorf("bot %q not found: %w", targetBotID, ErrBotNotFound)
	}
	blocks, err := h.store.ListCompactionBlocks(targetBotID, activeOnly, limit)
	if err != nil {
		return nil, err
	}
	if blocks == nil {
		blocks = []state.CompactionBlock{}
	}
	return blocks, nil
}

// ExpandCompactedBlock expands a compacted block either to a materialized markdown file in
// <botWorkspace>/.pebble/expanded/<blockID>.md (default mode="file") or inline messages (mode="inline").
func (h *Hub) ExpandCompactedBlock(callerBotID, targetBotID, blockID, mode string, offset, limit, maxChars int) (*ExpandCompactedBlockResult, error) {
	if h == nil || h.store == nil {
		return nil, errors.New("store is not initialized")
	}
	blockID = strings.TrimSpace(blockID)
	if !isValidCompactionBlockID(blockID) {
		return nil, fmt.Errorf("invalid blockId %q: must match ^[a-zA-Z0-9_-]+$", blockID)
	}
	callerBotID = strings.TrimSpace(callerBotID)
	targetBotID = strings.TrimSpace(targetBotID)
	if targetBotID == "" {
		targetBotID = callerBotID
	}

	block, ok := h.store.GetCompactionBlock(blockID)
	if !ok {
		return nil, fmt.Errorf("compaction block %q not found: %w", blockID, sql.ErrNoRows)
	}
	if targetBotID != "" && block.BotID != targetBotID {
		return nil, fmt.Errorf("%w: compaction block %q does not belong to bot %q", ErrForbidden, blockID, targetBotID)
	}
	if h.isPrivateFor(block.BotID, callerBotID) {
		return nil, fmt.Errorf("%w: bot %q sessions are private", ErrForbidden, block.BotID)
	}

	var normMode string
	switch mode {
	case "", "file":
		normMode = "file"
	case "inline":
		normMode = "inline"
	default:
		normMode = strings.ToLower(strings.TrimSpace(mode))
		if normMode == "" {
			normMode = "file"
		} else if normMode != "file" && normMode != "inline" {
			return nil, fmt.Errorf("invalid expand mode %q: must be 'file' or 'inline'", mode)
		}
	}

	if normMode == "inline" {
		_, msgs, total, err := h.store.GetCompactionBlockMessages(blockID, offset, limit)
		if err != nil {
			return nil, err
		}
		if maxChars <= 0 {
			maxChars = defaultExpandInlineMaxChars
		}
		outMsgs := make([]state.ChatMessage, 0, len(msgs))
		usedChars := 0
		truncated := false
		for i, m := range msgs {
			rLen := utf8.RuneCountInString(m.Text)
			if i > 0 && usedChars+rLen > maxChars {
				truncated = true
				break
			}
			if rLen > maxChars {
				m.Text = truncateRunes(m.Text, maxChars)
				truncated = true
			}
			outMsgs = append(outMsgs, m)
			usedChars += utf8.RuneCountInString(m.Text)
			if truncated {
				break
			}
		}
		if !truncated && offset+len(outMsgs) < total {
			truncated = true
		}
		return &ExpandCompactedBlockResult{
			Block:            block,
			Mode:             "inline",
			TotalMessages:    total,
			ReturnedMessages: len(outMsgs),
			Messages:         outMsgs,
			Truncated:        truncated,
		}, nil
	}

	// Default mode="file": resolve bot workspace first so full-block cache hits skip SQLite message queries and disk rewrites.
	h.lanesMu.RLock()
	lane, botOK := h.lanes[block.BotID]
	var rawWorkspace string
	if botOK {
		rawWorkspace = lane.bot.Workspace
	}
	h.lanesMu.RUnlock()
	if !botOK {
		return nil, fmt.Errorf("bot %q not found: %w", block.BotID, ErrBotNotFound)
	}
	ws := strings.TrimSpace(rawWorkspace)
	if ws == "" {
		return nil, fmt.Errorf("bot %q has no workspace configured", block.BotID)
	}

	fullBlock := offset == 0 && limit == 0
	cacheKey := expandedBlockFileKey{workspace: ws, blockID: blockID}
	if fullBlock {
		if ent, hit := h.expandedFileCache.get(cacheKey); hit {
			if st, statErr := os.Stat(ent.filePath); statErr == nil && !st.IsDir() && st.Size() == ent.size && st.ModTime().UnixNano() == ent.modTimeUnixNano {
				return &ExpandCompactedBlockResult{
					Block:            block,
					Mode:             "file",
					FilePath:         ent.filePath,
					TotalMessages:    ent.totalMessages,
					ReturnedMessages: ent.returnedMessages,
					LineIndex:        slices.Clone(ent.lineIndex),
				}, nil
			}
		}
	}

	_, msgs, total, err := h.store.GetCompactionBlockMessages(blockID, offset, limit)
	if err != nil {
		return nil, err
	}

	expandedDir := filepath.Join(ws, ".pebble", "expanded")
	if err := os.MkdirAll(expandedDir, 0o755); err != nil {
		return nil, fmt.Errorf("create expanded directory: %w", err)
	}
	absDir, err := filepath.Abs(expandedDir)
	if err != nil {
		return nil, err
	}
	if realDir, rErr := filepath.EvalSymlinks(absDir); rErr == nil {
		absDir = realDir
	}
	fileName := blockID + ".md"
	if !fullBlock {
		fileName = fmt.Sprintf("%s_o%d_l%d.md", blockID, offset, limit)
	}
	targetPath := filepath.Join(absDir, fileName)
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.ContainsAny(rel, `/\`) {
		return nil, fmt.Errorf("%w: resolved path escapes expanded directory", ErrForbidden)
	}

	data, lineIndex := renderExpandedBlockMarkdown(block, msgs, offset)
	if err := writeExpandedFileAtomic(absDir, absTarget, data, 0o644); err != nil {
		return nil, fmt.Errorf("write expanded block file: %w", err)
	}
	if fullBlock {
		var modUnix int64
		if st, statErr := os.Stat(absTarget); statErr == nil {
			modUnix = st.ModTime().UnixNano()
		}
		h.expandedFileCache.put(cacheKey, expandedBlockFileEntry{
			filePath:         absTarget,
			totalMessages:    total,
			returnedMessages: len(msgs),
			lineIndex:        slices.Clone(lineIndex),
			size:             int64(len(data)),
			modTimeUnixNano:  modUnix,
		})
	}
	return &ExpandCompactedBlockResult{
		Block:            block,
		Mode:             "file",
		FilePath:         absTarget,
		TotalMessages:    total,
		ReturnedMessages: len(msgs),
		LineIndex:        lineIndex,
	}, nil
}

func renderExpandedBlockMarkdown(block state.CompactionBlock, msgs []state.ChatMessage, offset int) ([]byte, []ExpandedMessageIndex) {
	estSize := 160 + len(block.ID) + len(block.BotID) + len(block.SessionID) + len(block.Topic)
	for i := range msgs {
		estSize += 80 + len(msgs[i].Role) + len(msgs[i].ID) + len(msgs[i].CreatedAt) + len(msgs[i].Text)
	}
	buf := make([]byte, 0, estSize)
	curLine := 1

	buf = append(buf, "# Compacted Block: "...)
	buf = append(buf, block.ID...)
	buf = append(buf, '\n')
	curLine += strings.Count(block.ID, "\n") + 1

	buf = append(buf, "- Bot: "...)
	buf = append(buf, block.BotID...)
	buf = append(buf, " | Session: "...)
	buf = append(buf, block.SessionID...)
	buf = append(buf, " | Tier: "...)
	buf = strconv.AppendInt(buf, int64(block.Tier), 10)
	buf = append(buf, " | Topic: "...)
	buf = append(buf, block.Topic...)
	buf = append(buf, "\n\n"...)
	curLine += strings.Count(block.BotID, "\n") + strings.Count(block.SessionID, "\n") + strings.Count(block.Topic, "\n") + 2

	lineIndex := make([]ExpandedMessageIndex, len(msgs))
	for i := range msgs {
		m := &msgs[i]
		startLine := curLine
		idx := offset + i + 1
		buf = append(buf, "## ["...)
		buf = strconv.AppendInt(buf, int64(idx), 10)
		buf = append(buf, "] "...)
		buf = append(buf, m.Role...)
		buf = append(buf, " (id="...)
		buf = append(buf, m.ID...)
		buf = append(buf, ", turn="...)
		buf = strconv.AppendInt(buf, int64(m.Turn), 10)
		buf = append(buf, ", at="...)
		buf = append(buf, m.CreatedAt...)
		buf = append(buf, ")\n"...)
		curLine += strings.Count(m.Role, "\n") + strings.Count(m.ID, "\n") + strings.Count(m.CreatedAt, "\n") + 1

		if m.Text != "" {
			buf = append(buf, m.Text...)
			buf = append(buf, '\n')
			curLine += strings.Count(m.Text, "\n") + 1
		}
		endLine := curLine - 1
		lineIndex[i] = ExpandedMessageIndex{
			Index:     idx,
			MessageID: m.ID,
			Role:      m.Role,
			CreatedAt: m.CreatedAt,
			StartLine: startLine,
			EndLine:   endLine,
		}
		buf = append(buf, '\n')
		curLine++
	}
	return buf, lineIndex
}

func writeExpandedFileAtomic(dir, targetPath string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(dir, ".expand-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// runPebbleCompactTurn executes a synthetic pebble_compact summarization turn directly
// without traversing the normal user-turn pipeline.
func (h *Hub) runPebbleCompactTurn(ctx context.Context, lane *botLane, bot config.BotConfig, job turnJob) (*harness.TurnResult, error) {
	rtEnv, cleanup, err := h.buildTurnRuntimeEnv(ctx, lane, bot, job.opts)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	if job.queuedHarness != "" && bot.Harness != job.queuedHarness {
		return nil, fmt.Errorf("pebble-compact skipped: harness switched from %s to %s", job.queuedHarness, bot.Harness)
	}
	if h.store == nil {
		return &harness.TurnResult{BotID: bot.ID}, nil
	}

	gen := lane.sessionGen.Load()
	sess, sErr := h.store.EnsureActiveSession(bot.ID, bot.Harness, bot.Model)
	if sErr != nil {
		return nil, sErr
	}
	h.onActiveSessionEnsured(bot.ID, sess, bot.Harness, bot.Model)
	if sess.ID == "" || (job.queuedSessionID != "" && sess.ID != job.queuedSessionID) {
		return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID}, nil
	}
	if job.autoCompactExpectedTurn > 0 && sess.TurnCount > job.autoCompactExpectedTurn {
		return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID}, nil
	}

	sess, binding, hasBinding, effectiveRuntimeSessionID := h.resolveCompactRuntimeSession(rtEnv.runner, bot, sess)
	if effectiveRuntimeSessionID == "" {
		if gen != lane.sessionGen.Load() {
			h.InvalidateBotStatusCache(bot.ID)
			return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID}, nil
		}
		parsed := h.fallbackPebbleCompactionSummary(ctx, bot, sess)
		target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
		modelName := cmp.Or(strings.TrimSpace(sess.Model), bot.Model)
		block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelName, job.autoCompactBeforeTokens, parsed, nil, false)
		if fErr != nil {
			return nil, fErr
		}
		return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID, Text: fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic)}, nil
	}

	h.lanesMu.RLock()
	sc := bot.EffectiveSessionContext(h.cfg)
	h.lanesMu.RUnlock()

	prevContextWindow := sess.LastContextWindowTokens
	if prevContextWindow == 0 && hasBinding {
		prevContextWindow = binding.LastContextWindowTokens
	}
	modelForWindow := strings.TrimSpace(bot.Model)
	if modelForWindow == "" && (sess.Harness == "" || sess.Harness == bot.Harness) {
		modelForWindow = strings.TrimSpace(sess.Model)
	}
	effCtxWindow := effectiveContextWindowTokensForModel(sc, modelForWindow, prevContextWindow)
	runAutoCompactThresholdPct := sc.EffectiveAutoCompactThresholdPct()
	extraEnv := maps.Clone(rtEnv.extraEnv)
	if h.shouldSuppressNativeAutoCompact(sc) {
		runAutoCompactThresholdPct = 0
		if strings.EqualFold(bot.Harness, "claude") {
			extraEnv["DISABLE_AUTO_COMPACT"] = "1"
		}
	}

	var toolMu sync.Mutex
	var toolOrder []string
	toolCounts := make(map[string]int)
	turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(ctx)
	lane.cancelMu.Lock()
	lane.activePauseGroup = pauseGroup
	lane.cancelMu.Unlock()
	clearPauseGroup := func() {
		lane.cancelMu.Lock()
		if lane.activePauseGroup == pauseGroup {
			lane.activePauseGroup = nil
		}
		lane.activeRunnerRunID = ""
		lane.cancelMu.Unlock()
	}
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn, lane.turnLastMsgID, lane.turnSentTexts = sess.ID, sess.TurnCount+1, "", nil
	lane.turnMu.Unlock()

	runID := makeBotTurnRunID(bot.ID, "")
	sysPromptAppend := h.buildMainTurnSystemPromptAppend(bot, rtEnv.platPath, false, false, true)
	runOpts := harness.RunOptions{
		Bot:                      bot,
		Prompt:                   job.prompt,
		SessionID:                effectiveRuntimeSessionID,
		WorkspaceSandbox:         bot.WorkspaceSandbox,
		InheritHostConfig:        !h.StrictHarnessIsolation(),
		PermissionMode:           bot.EffectivePermissionMode(),
		PlatformInstructionsPath: rtEnv.platPath,
		SystemPromptAppend:       sysPromptAppend,
		MCPCommand:               rtEnv.mcpCmd,
		MCPEnv:                   rtEnv.mcpEnv,
		ExtraEnv:                 extraEnv,
		RedactSecrets:            rtEnv.vaultSecrets,
		ContextWindowTokens:      effCtxWindow,
		AutoCompactThresholdPct:  runAutoCompactThresholdPct,
		OnText: func(chunk string) {
			if job.opts.OnText != nil {
				job.opts.OnText(chunk)
			}
		},
		OnToolUse: func(toolName string) {
			toolName = normalizeHubToolName(toolName)
			if toolName == "" {
				return
			}
			toolMu.Lock()
			if toolCounts[toolName] == 0 {
				toolOrder = append(toolOrder, toolName)
			}
			toolCounts[toolName]++
			toolMu.Unlock()
			if job.opts.OnToolUse != nil {
				job.opts.OnToolUse(toolName)
			}
		},
	}

	res, usedRunnerd, err := h.executeViaRunnerOrLocal(turnCtx, runID, state.InFlightOwnerBot, bot.ID, false, false, bot.Harness, rtEnv.runner, runOpts, 0, nil)
	clearPauseGroup()
	lane.turnMu.Lock()
	lane.activeSessionID, lane.activeTurn = "", 0
	lane.turnMu.Unlock()
	toolMu.Lock()
	tools := formatToolCounts(toolOrder, toolCounts)
	toolMu.Unlock()

	if errors.Is(err, runnerd.ErrRunDetached) {
		return nil, runnerd.ErrRunDetached
	}
	if err != nil {
		if usedRunnerd {
			h.clearInFlightRun(runID, usedRunnerd)
		}
		if !errors.Is(ctx.Err(), context.Canceled) && gen == lane.sessionGen.Load() {
			classified := harness.ClassifyError(err, "")
			if classifySessionError(err) == sessionErrContextOverflow || classified.Kind == harness.ErrorKindRuntime {
				parsed := h.fallbackPebbleCompactionSummary(ctx, bot, sess)
				target := cachewindow.NormalizeTarget(bot.Harness, sess.Provider, sess.Model, bot.Model)
				modelName := cmp.Or(strings.TrimSpace(sess.Model), bot.Model)
				if block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelName, job.autoCompactBeforeTokens, parsed, nil, false); fErr == nil {
					return &harness.TurnResult{BotID: bot.ID, SessionID: sess.ID, Text: fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic)}, nil
				}
			}
			h.recordAutoCompactFailure(lane, sess.ID, bot.Harness, sess.TurnCount)
			h.LogDiag("warn", "turn", fmt.Sprintf("Pebble compaction failed: %v", err), map[string]string{
				"botId":     bot.ID,
				"sessionId": sess.ID,
				"harness":   bot.Harness,
				"err":       err.Error(),
			})
			if res != nil && strings.TrimSpace(res.Text) != "" {
				h.appendInternalMessage(state.ChatMessage{BotID: bot.ID, SessionID: sess.ID, Turn: sess.TurnCount, Tools: tools, From: "bot:" + bot.ID, Text: res.Text})
			}
		}
		return nil, err
	}

	if gen != lane.sessionGen.Load() {
		if usedRunnerd {
			h.ackRunnerRun(runID)
		}
		h.InvalidateBotStatusCache(bot.ID)
		return res, nil
	}

	target := cachewindow.NormalizeTarget(bot.Harness, res.Provider, res.Model, bot.Model)
	actualContextTokens := 0
	if res.Usage.ContextUsedTokens > 0 {
		actualContextTokens = res.Usage.ContextUsedTokens
	}
	firstTotal, firstCacheRead, firstCacheWrite, firstExact := res.Usage.FirstStepTelemetry()
	modelToSave := strings.TrimSpace(res.Model)
	if modelToSave == "" {
		modelToSave = bot.Model
	}
	harness.EnsureUsageCost(modelToSave, &res.Usage)
	res.Tools = tools
	if strings.TrimSpace(res.Text) != "" {
		h.appendInternalMessage(state.ChatMessage{
			BotID:                bot.ID,
			SessionID:            sess.ID,
			Turn:                 sess.TurnCount,
			From:                 "bot:" + bot.ID,
			Text:                 res.Text,
			Tools:                tools,
			DurationMs:           res.DurationMs,
			GenerationDurationMs: res.GenerationDurationMs(),
			CostUSD:              res.Usage.CostUSD,
			InputTokens:          res.Usage.InputTokens,
			OutputTokens:         res.Usage.OutputTokens,
			CacheReadTokens:      res.Usage.CacheReadTokens,
			CacheWriteTokens:     res.Usage.CacheWriteTokens,
			ContextTokens:        actualContextTokens,
			ColdReason:           state.ColdReasonAutoCompacted,
		})
	}
	if usedRunnerd {
		h.ackRunnerRun(runID)
	}
	var compactWarmHit *bool
	if compactTelemetry := firstCacheRead > 0 || firstCacheWrite > 0 || (firstTotal > 0 && harnessSupportsCacheTelemetry(bot.Harness)); firstExact && compactTelemetry && firstTotal > 0 {
		hit := firstCacheRead >= cachewindow.MinClassifyCacheRead
		compactWarmHit = &hit
	}
	parsed := parsePebbleCompactOutput(res.Text)
	block, fErr := h.finalizePebbleCompaction(lane, bot, sess, target, modelToSave, job.autoCompactBeforeTokens, parsed, compactWarmHit, job.opts.pebbleCompactStageOnCold)
	if fErr != nil {
		return nil, fErr
	}
	return &harness.TurnResult{
		BotID:      bot.ID,
		SessionID:  sess.ID,
		Text:       fmt.Sprintf("Session compacted into block %s (%s).", block.ID, block.Topic),
		Tools:      tools,
		Usage:      res.Usage,
		DurationMs: res.DurationMs,
	}, nil
}
