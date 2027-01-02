package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const liveTextMaxBytes, liveTextInitialCap, liveInterimMaxBytes, liveProseMaxBytes, liveStepsMax, liveSegmentsMax, liveChunkFlushBytes, liveChunkFlushDelay, thoughtSyncMinDeltaBytes = 64 << 10, 4 << 10, 4 << 10, 64 << 10, 200, 40, 256, 8 * time.Millisecond, 128

type LiveTurnStep struct {
	Seq       int64  `json:"seq"`
	Order     int64  `json:"order,omitempty"`
	Kind      string `json:"kind"`
	Tool      string `json:"tool"`
	CreatedAt int64  `json:"createdAt"`
}
type LiveTurnSegment struct {
	Seq       int64  `json:"seq"`
	Order     int64  `json:"order,omitempty"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"`
}
type LiveTurnPlan struct {
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
}
type LiveTurnRetry struct {
	Attempt int    `json:"attempt"`
	Reason  string `json:"reason,omitempty"`
	DelayMs int64  `json:"delayMs,omitempty"`
}
type LiveTurnStatus struct {
	TurnID                                                                           string            `json:"turnId"`
	SessionID                                                                        string            `json:"sessionId"`
	Turn                                                                             int               `json:"turn"`
	StartedAt                                                                        int64             `json:"startedAt"`
	AfterMessageID                                                                   string            `json:"afterMessageId,omitempty"`
	Steps                                                                            []LiveTurnStep    `json:"steps,omitempty"`
	Tools                                                                            []string          `json:"tools,omitempty"`
	ToolCount                                                                        int               `json:"toolCount"`
	LastTool                                                                         string            `json:"lastTool,omitempty"`
	Text                                                                             string            `json:"text,omitempty"`
	TextOffset                                                                       *int              `json:"textOffset,omitempty"`
	SegmentSeq                                                                       int64             `json:"segmentSeq,omitempty"`
	InterimOrder                                                                     int64             `json:"interimOrder,omitempty"`
	InterimKind                                                                      string            `json:"interimKind,omitempty"`
	InterimText                                                                      string            `json:"interimText,omitempty"`
	InterimOffset                                                                    *int              `json:"interimOffset,omitempty"`
	Segments                                                                         []LiveTurnSegment `json:"segments,omitempty"`
	Plan                                                                             *LiveTurnPlan     `json:"plan,omitempty"`
	Retry                                                                            *LiveTurnRetry    `json:"retry,omitempty"`
	ContextTokens                                                                    int               `json:"contextTokens,omitempty"`
	ContextWindowTokens                                                              int               `json:"contextWindowTokens,omitempty"`
	lastUsageEmit                                                                    time.Time
	lastFullUsageStatusEmit                                                          time.Time
	nextSeq                                                                          int64
	nextOrder                                                                        int64
	toolOrder                                                                        []string
	toolCounts                                                                       map[string]int
	toolIndex                                                                        map[string]int
	needNewline, proseSealed, thoughtSealed, sawTool, hasStreamedProse, thoughtDirty, proseDirty bool
	textBuf, activeProseBuf, activeProseFullBuf, activeThoughtBuf                    strings.Builder
	textUTF16Len, interimUTF16Len                                                    int
	interimStarted                                                                   bool
	proseStartOffset                                                                 int
	lastThoughtSyncLen                                                               int
	activeProseDiverged, activeProseFullDiverged                                     bool
	activeProse, activeProseFull, lastSubstantiveProseFull                           string
	lastSubstantiveProseSeq                                                          int64
	pendingSegments                                                                  []LiveTurnSegment
	lastSentInterimSeq                                                               int64
	lastSentInterimKind, lastSentInterimText                                         string
	hadSteerCheckpoint                                                               bool
	steerEpoch                                                                       int
	fenceHoldBuf                                                                     strings.Builder
	inNextStepFence, liveLineNonEmpty                                                bool
	noReplyFilter                                                                    noReplyStreamFilter
}

const noReplyHoldMaxBytes = 32

type noReplyStreamFilter struct {
	holdBuf strings.Builder
	done    bool
}

func (f *noReplyStreamFilter) Reset() {
	f.holdBuf.Reset()
	f.done = false
}

func (f *noReplyStreamFilter) Holding() bool {
	return !f.done && f.holdBuf.Len() > 0
}

func isNoReplyWrapperRune(r rune) bool {
	switch r {
	case ' ', '\t', '\r', '\n', '`', '*', '_', '"', '\'', '.', '。', '!': // i18n:allow-cjk
		return true
	}
	return false
}

func couldBeNoReplyMarkerPrefix(raw string) bool {
	if len(raw) == 0 {
		return true
	}
	if len(raw) > noReplyHoldMaxBytes {
		return false
	}
	i := 0
	for i < len(raw) {
		r, sz := utf8.DecodeRuneInString(raw[i:])
		if !isNoReplyWrapperRune(r) {
			break
		}
		i += sz
	}
	rest := raw[i:]
	if len(rest) == 0 {
		return true
	}
	const target = "NO_REPLY"
	if len(rest) <= len(target) {
		return strings.EqualFold(target[:len(rest)], rest)
	}
	if !strings.EqualFold(rest[:len(target)], target) {
		return false
	}
	for j := len(target); j < len(rest); {
		r, sz := utf8.DecodeRuneInString(rest[j:])
		if !isNoReplyWrapperRune(r) {
			return false
		}
		j += sz
	}
	return true
}

func (f *noReplyStreamFilter) Filter(chunk string) string {
	if chunk == "" || f.done {
		return chunk
	}
	if f.holdBuf.Len() == 0 {
		if couldBeNoReplyMarkerPrefix(chunk) {
			f.holdBuf.WriteString(chunk)
			return ""
		}
		f.done = true
		return chunk
	}
	f.holdBuf.WriteString(chunk)
	if couldBeNoReplyMarkerPrefix(f.holdBuf.String()) {
		return ""
	}
	f.done = true
	out := f.holdBuf.String()
	f.holdBuf.Reset()
	return out
}

func (f *noReplyStreamFilter) FlushNonMarker() string {
	if f.done || f.holdBuf.Len() == 0 {
		return ""
	}
	held := f.holdBuf.String()
	f.holdBuf.Reset()
	f.done = true
	if IsNoReplyMarker(held) {
		return ""
	}
	return held
}

func (l *LiveTurnStatus) resetFenceHoldbackLocked() {
	l.fenceHoldBuf.Reset()
	l.inNextStepFence = false
	l.liveLineNonEmpty = false
	l.noReplyFilter.Reset()
}

func (l *LiveTurnStatus) filterNextStepLiveChunkLocked(chunk string) string {
	if chunk == "" {
		return ""
	}
	if l.inNextStepFence {
		l.fenceHoldBuf.WriteString(chunk)
		return ""
	}
	// Fast path: 99%+ of streamed chunks either have no backticks or no backtick at a line start.
	if l.fenceHoldBuf.Len() == 0 {
		hasLineStartTick := false
		if strings.IndexByte(chunk, '`') >= 0 {
			if !l.liveLineNonEmpty && chunk[0] == '`' {
				hasLineStartTick = true
			} else {
				for idx := 0; idx < len(chunk)-1; {
					nl := strings.IndexByte(chunk[idx:], '\n')
					if nl < 0 {
						break
					}
					next := idx + nl + 1
					if next < len(chunk) && chunk[next] == '`' {
						hasLineStartTick = true
						break
					}
					idx = next
				}
			}
		}
		if !hasLineStartTick {
			l.liveLineNonEmpty = chunk[len(chunk)-1] != '\n'
			return chunk
		}
	}
	var out strings.Builder
	out.Grow(len(chunk))
	for i := 0; i < len(chunk); {
		if l.inNextStepFence {
			l.fenceHoldBuf.WriteString(chunk[i:])
			break
		}
		if l.fenceHoldBuf.Len() > 0 {
			l.fenceHoldBuf.WriteByte(chunk[i])
			i++
			held := l.fenceHoldBuf.String()
			if len(held) <= len(nextStepFenceMarker) {
				if strings.HasPrefix(nextStepFenceMarker, held) {
					continue
				}
				out.WriteString(held)
				l.fenceHoldBuf.Reset()
				l.liveLineNonEmpty = held[len(held)-1] != '\n'
				continue
			}
			// len(held) > len(nextStepFenceMarker) and prefix matched up to len(nextStepFenceMarker).
			nextChar := held[len(nextStepFenceMarker)]
			if nextChar == '\n' || nextChar == '\r' || nextChar == ' ' || nextChar == '\t' {
				l.inNextStepFence = true
				continue
			}
			out.WriteString(held)
			l.fenceHoldBuf.Reset()
			l.liveLineNonEmpty = held[len(held)-1] != '\n'
			continue
		}
		if !l.liveLineNonEmpty && chunk[i] == '`' {
			l.fenceHoldBuf.WriteByte('`')
			i++
			continue
		}
		nl := strings.IndexByte(chunk[i:], '\n')
		if nl < 0 {
			out.WriteString(chunk[i:])
			l.liveLineNonEmpty = true
			break
		}
		end := i + nl + 1
		out.WriteString(chunk[i:end])
		l.liveLineNonEmpty = false
		i = end
	}
	return out.String()
}

func (l *LiveTurnStatus) syncThoughtLocked(force bool) {
	if l == nil || !l.thoughtDirty {
		return
	}
	if l.InterimKind != "thought" {
		l.thoughtDirty = false
		return
	}
	bufLen := l.activeThoughtBuf.Len()
	if !force && l.lastThoughtSyncLen > 0 && bufLen-l.lastThoughtSyncLen < thoughtSyncMinDeltaBytes {
		return
	}
	l.thoughtDirty = false
	l.lastThoughtSyncLen = bufLen
	summary := extractThoughtSummary(l.activeThoughtBuf.String())
	if summary != "" && summary != l.InterimText {
		l.InterimText = summary
	}
}
func (l *LiveTurnStatus) activeProseStringLocked() string {
	if l == nil {
		return ""
	}
	if l.activeProseDiverged || l.activeProseBuf.Len() > 0 {
		return l.activeProseBuf.String()
	}
	if l.proseStartOffset < l.textBuf.Len() {
		return l.textBuf.String()[l.proseStartOffset:]
	}
	return ""
}
func (l *LiveTurnStatus) activeProseFullStringLocked() string {
	if l == nil {
		return ""
	}
	if l.activeProseFullDiverged || l.activeProseFullBuf.Len() > 0 {
		return l.activeProseFullBuf.String()
	}
	base := l.activeProseStringLocked()
	if l.noReplyFilter.Holding() {
		return base + l.noReplyFilter.holdBuf.String()
	}
	return base
}
func (l *LiveTurnStatus) materializeActiveProseLocked() {
	if l.activeProseDiverged {
		return
	}
	if l.activeProseBuf.Len() == 0 && l.proseStartOffset < l.textBuf.Len() {
		src := l.textBuf.String()[l.proseStartOffset:]
		l.activeProseBuf.Grow(max(512, len(src)))
		l.activeProseBuf.WriteString(src)
	}
	l.activeProseDiverged = true
}
func (l *LiveTurnStatus) materializeActiveProseFullLocked() {
	if l.activeProseFullDiverged {
		return
	}
	if l.activeProseFullBuf.Len() == 0 {
		if src := l.activeProseStringLocked(); src != "" {
			l.activeProseFullBuf.Grow(max(512, len(src)))
			l.activeProseFullBuf.WriteString(src)
		}
	}
	l.activeProseFullDiverged = true
}
func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func intPtrEqual(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// utf16Len returns the UTF-16 code unit length of s, matching Swift
// String.utf16.count, Kotlin String.length, and JavaScript string.length.
func utf16Len(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			n++
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if rl := utf16.RuneLen(r); rl > 0 {
			n += rl
		} else {
			n++
		}
		i += sz
	}
	return n
}

func utf16LenBytes(b []byte) int {
	n := 0
	for i := 0; i < len(b); {
		if b[i] < utf8.RuneSelf {
			n++
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if rl := utf16.RuneLen(r); rl > 0 {
			n += rl
		} else {
			n++
		}
		i += sz
	}
	return n
}

// utf16SliceFrom returns the suffix of s after skipping skipUnits UTF-16 code
// units. If skipUnits lands inside a surrogate pair, it advances past the full
// rune so the returned string is always valid UTF-8 and never duplicates a rune.
func utf16SliceFrom(s string, skipUnits int) string {
	if skipUnits <= 0 {
		return s
	}
	units := 0
	for i := 0; i < len(s); {
		if units >= skipUnits {
			return s[i:]
		}
		if s[i] < utf8.RuneSelf {
			units++
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if rl := utf16.RuneLen(r); rl > 0 {
			units += rl
		} else {
			units++
		}
		i += sz
	}
	return ""
}

func uncoveredSuffixByUTF16Offset(chunk string, offset, currentLen int) (suffix string, nextLen int, duplicate bool) {
	chunkLen := utf16Len(chunk)
	if chunkLen == 0 {
		return "", currentLen, true
	}
	if offset < 0 {
		offset = 0
	}
	end := offset + chunkLen
	if end <= currentLen {
		return "", currentLen, true
	}
	if offset <= currentLen {
		overlap := currentLen - offset
		return utf16SliceFrom(chunk, overlap), end, false
	}
	return chunk, end, false
}

func (l *LiveTurnStatus) setTextOffset(v int) {
	if v < 0 {
		v = 0
	}
	l.TextOffset = intPtr(v)
}

func (l *LiveTurnStatus) setInterimOffset(v int) {
	if v < 0 {
		v = 0
	}
	l.InterimOffset = intPtr(v)
}

func (l *LiveTurnStatus) effectiveTextUTF16Len() int {
	if l == nil {
		return 0
	}
	if l.TextOffset != nil {
		return *l.TextOffset
	}
	if l.textUTF16Len > 0 {
		return l.textUTF16Len
	}
	return utf16Len(l.Text)
}

func (l *LiveTurnStatus) effectiveInterimUTF16Len() int {
	if l == nil {
		return 0
	}
	if l.InterimOffset != nil {
		return *l.InterimOffset
	}
	if l.interimUTF16Len > 0 {
		return l.interimUTF16Len
	}
	return utf16Len(l.InterimText)
}

func (l *LiveTurnStatus) syncProseLocked() {
	if l == nil || !l.proseDirty {
		return
	}
	l.proseDirty = false
	if l.InterimKind == "prose" {
		l.InterimText = strings.TrimLeft(l.activeProseStringLocked(), " \t\r\n")
	}
}
func (l *LiveTurnStatus) syncTextLocked() {
	if l == nil {
		return
	}
	l.syncProseLocked()
	if l.textBuf.Len() > 0 {
		l.Text = l.textBuf.String()
	}
	if s := l.activeProseStringLocked(); s != "" {
		l.activeProse = s
	}
	if s := l.activeProseFullStringLocked(); s != "" {
		l.activeProseFull = s
	}
}
func (l *LiveTurnStatus) clone() *LiveTurnStatus {
	if l == nil {
		return nil
	}
	l.syncThoughtLocked(true)
	l.syncTextLocked()
	cp := LiveTurnStatus{TurnID: l.TurnID, SessionID: l.SessionID, Turn: l.Turn, StartedAt: l.StartedAt, AfterMessageID: l.AfterMessageID, ToolCount: l.ToolCount, LastTool: l.LastTool, Text: l.Text, SegmentSeq: l.SegmentSeq, InterimOrder: l.InterimOrder, InterimKind: l.InterimKind, InterimText: l.InterimText, ContextTokens: l.ContextTokens, ContextWindowTokens: l.ContextWindowTokens, nextSeq: l.nextSeq, nextOrder: l.nextOrder, needNewline: l.needNewline, proseSealed: l.proseSealed, thoughtSealed: l.thoughtSealed, sawTool: l.sawTool, hasStreamedProse: l.hasStreamedProse, textUTF16Len: l.textUTF16Len, interimUTF16Len: l.interimUTF16Len, interimStarted: l.interimStarted, activeProse: l.activeProse, activeProseFull: l.activeProseFull, lastSubstantiveProseFull: l.lastSubstantiveProseFull, lastSubstantiveProseSeq: l.lastSubstantiveProseSeq, hadSteerCheckpoint: l.hadSteerCheckpoint, steerEpoch: l.steerEpoch}
	if l.textUTF16Len > 0 {
		cp.TextOffset = intPtr(l.textUTF16Len)
	} else if l.TextOffset != nil {
		cp.TextOffset = cloneIntPtr(l.TextOffset)
	}
	if l.InterimKind == "prose" && l.interimUTF16Len > 0 {
		cp.InterimOffset = intPtr(l.interimUTF16Len)
	} else if l.InterimOffset != nil {
		cp.InterimOffset = cloneIntPtr(l.InterimOffset)
	}
	if len(l.Steps) > 0 {
		cp.Steps = make([]LiveTurnStep, len(l.Steps))
		copy(cp.Steps, l.Steps)
	}
	if len(l.Tools) > 0 {
		cp.Tools = make([]string, len(l.Tools))
		copy(cp.Tools, l.Tools)
	}
	if len(l.Segments) > 0 {
		cp.Segments = make([]LiveTurnSegment, len(l.Segments))
		copy(cp.Segments, l.Segments)
	}
	if l.Plan != nil {
		p := *l.Plan
		cp.Plan = &p
	}
	if l.Retry != nil {
		r := *l.Retry
		cp.Retry = &r
	}
	return &cp
}
func IsNoReplyMarker(s string) bool {
	clean := strings.TrimSpace(s)
	clean = strings.Trim(clean, " \t\r\n`*_\"'.。!") // i18n:allow-cjk
	return strings.EqualFold(clean, "NO_REPLY")
}
func isNoReplyMarker(s string) bool {
	return IsNoReplyMarker(s)
}

var internalControlTagLabels = map[string]struct{}{
	"specialty":     {},
	"thought":       {},
	"thinking":      {},
	"reasoning":     {},
	"reflection":    {},
	"scratchpad":    {},
	"internal":      {},
	"plan":          {},
	"planning":      {},
	"analysis":      {},
	"decision":      {},
	"action":        {},
	"tool":          {},
	"tool_call":     {},
	"function_call": {},
	"observation":   {},
	"system":        {},
	"developer":     {},
	"assistant":     {},
	"channel":       {},
}

// IsLeakedControlTagFragment reports whether s looks like a single-line,
// unclosed model internal control or planning tag fragment (for example,
// "< Specialty: I need to check if any live recording is in progress.").
// It is intentionally narrow and separate from IsNoReplyMarker so normal prose,
// HTML tags, code snippets, and comparisons ("< 50ms", "a < b") never match.
func IsLeakedControlTagFragment(s string) bool {
	clean := strings.TrimSpace(s)
	if !strings.HasPrefix(clean, "<") || len(clean) > 320 {
		return false
	}
	if strings.ContainsAny(clean, ">\r\n") {
		return false
	}
	after := strings.TrimLeft(clean[1:], " \t")
	label, rest, ok := strings.Cut(after, ":")
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.HasPrefix(rest, "//") {
		return false
	}
	if _, known := internalControlTagLabels[strings.ToLower(label)]; !known {
		return false
	}
	return true
}
func (l *LiveTurnStatus) finalizeTurnTexts(fallbackText string) (finalText, processTrace string) {
	fallback := strings.TrimSpace(fallbackText)
	if l == nil {
		return fallback, ""
	}
	postToolProse := ""
	zzSet((l.sawTool || len(l.Segments) > 0 || l.hadSteerCheckpoint) && !l.proseSealed, &postToolProse, strings.TrimSpace(l.activeProseFull))
	finalText = zzPick(postToolProse != "" && (fallback == "" || strings.HasSuffix(fallback, postToolProse)), postToolProse, fallback)
	var recoveredSeq int64
	if isNoReplyMarker(finalText) {
		if cur := strings.TrimSpace(l.activeProseFull); cur != "" && !isNoReplyMarker(cur) {
			finalText = cur
		} else if l.lastSubstantiveProseFull != "" {
			finalText, recoveredSeq = l.lastSubstantiveProseFull, l.lastSubstantiveProseSeq
		}
	}
	var traceParts []string
	seen := make(map[string]bool)
	addTrace := func(s string) {
		t := strings.TrimSpace(s)
		if t == "" || t == finalText || isNoReplyMarker(t) || seen[t] {
			return
		}
		seen[t], traceParts = true, append(traceParts, t)
	}
	for _, seg := range l.Segments {
		if recoveredSeq != 0 && seg.Seq == recoveredSeq {
			continue
		}
		addTrace(seg.Text)
	}
	if l.InterimKind == "thought" {
		addTrace(l.InterimText)
	} else if (l.sawTool || len(l.Segments) > 0) && (l.proseSealed || postToolProse != finalText) {
		interim := strings.TrimSpace(l.InterimText)
		zzSet(finalText != "" && strings.HasSuffix(interim, finalText), &interim, strings.TrimSpace(strings.TrimSuffix(interim, finalText)))
		addTrace(interim)
	}
	return finalText, strings.Join(traceParts, "\n\n")
}
func (l *LiveTurnStatus) extractCheckpointTrace() string {
	if l == nil {
		return ""
	}
	var traceParts []string
	seen := make(map[string]bool)
	addTrace := func(s string) {
		t := strings.TrimSpace(s)
		if t == "" || isNoReplyMarker(t) || seen[t] {
			return
		}
		seen[t], traceParts = true, append(traceParts, t)
	}
	for _, seg := range l.Segments {
		addTrace(seg.Text)
	}
	if l.InterimKind == "thought" {
		addTrace(l.InterimText)
	} else if cur := strings.TrimSpace(l.activeProseFull); cur != "" {
		addTrace(cur)
	} else {
		addTrace(l.InterimText)
	}
	return strings.Join(traceParts, "\n\n")
}
func (h *Hub) checkpointLiveTurnForSteer(lane *botLane, botID, sessionID string, turnNum int, now time.Time) bool {
	return h.checkpointLiveTurnForBoundary(lane, botID, sessionID, turnNum, now, true, "", 0)
}
func (h *Hub) checkpointLiveTurnForBoundary(lane *botLane, botID, sessionID string, turnNum int, now time.Time, emitAgentReply bool, boundaryMsgID string, boundaryMsgMs int64) bool {
	if lane == nil {
		return false
	}
	lane.liveMu.Lock()
	if lane.live == nil {
		lane.liveMu.Unlock()
		return false
	}
	boundaryMsgID = strings.TrimSpace(boundaryMsgID)
	lane.liveChunk, lane.liveChunkDirty = nil, false
	lane.liveChunkTextOffset, lane.liveChunkInterimOffset, lane.liveChunkHasInterimOffset = 0, 0, false
	lane.stopLiveTimerLocked()
	snap := lane.live.clone()
	tools := append([]string(nil), snap.Tools...)
	prose := strings.TrimSpace(snap.activeProseFull)
	if isNoReplyMarker(prose) || IsLeakedControlTagFragment(prose) {
		prose = ""
	}
	trace := snap.extractCheckpointTrace()
	hasContent := len(tools) > 0 || trace != "" || prose != ""
	if !emitAgentReply && !hasContent && boundaryMsgID == "" {
		lane.liveMu.Unlock()
		return false
	}
	nextEpoch := snap.steerEpoch + 1
	nowMs := max(now.UnixMilli(), snap.StartedAt)
	if boundaryMsgMs > nowMs {
		nowMs = boundaryMsgMs
	}
	effSessID := sessionID
	if effSessID == "" {
		effSessID = snap.SessionID
	}
	effTurn := turnNum
	if effTurn <= 0 {
		effTurn = snap.Turn
	}
	afterMsgID := boundaryMsgID
	if afterMsgID == "" {
		afterMsgID = snap.AfterMessageID
	}
	newTurnID := fmt.Sprintf("%s:%d:%d:s%d", effSessID, effTurn, nowMs, nextEpoch)
	lane.live = &LiveTurnStatus{
		TurnID:              newTurnID,
		SessionID:           effSessID,
		Turn:                effTurn,
		StartedAt:           nowMs,
		AfterMessageID:      afterMsgID,
		ContextTokens:       snap.ContextTokens,
		ContextWindowTokens: snap.ContextWindowTokens,
		hadSteerCheckpoint:  snap.hadSteerCheckpoint || (emitAgentReply && hasContent),
		steerEpoch:          nextEpoch,
	}
	lane.liveMu.Unlock()
	if emitAgentReply && hasContent {
		// Ensure any pending initial user message in this turn is marked read before
		// emitting the checkpoint message so DB/SSE order never shows Sent under a reply.
		h.markLaneInitialRead(lane)
		durMs := max(int64(0), nowMs-snap.StartedAt)
		originHost := strings.TrimSpace(h.HostID())
		if prose != "" {
			h.appendMessage(state.ChatMessage{
				BotID:      botID,
				SessionID:  effSessID,
				Turn:       effTurn,
				Role:       "assistant",
				From:       "bot:" + botID,
				Text:       prose,
				Tools:      tools,
				DurationMs: durMs,
				OriginHost: originHost,
			})
		} else {
			h.appendMessage(state.ChatMessage{
				BotID:      botID,
				SessionID:  effSessID,
				Turn:       effTurn,
				Role:       "agent_reply",
				From:       "bot:" + botID,
				Text:       trace,
				Tools:      tools,
				DurationMs: durMs,
				OriginHost: originHost,
			})
		}
	}
	return true
}

// isStreamingFinalProse reports whether the active live turn is currently streaming
// visible final prose (InterimKind == "prose", non-empty prose, not sealed by a tool
// or text break, and no newer tool step or active approval/question pause).
// When true, incoming mid-turn steers safely degrade to queued_front so the finishing
// prose completes and persists intact instead of racing or being truncated.
func (l *botLane) isStreamingFinalProse() bool {
	if l == nil {
		return false
	}
	l.cancelMu.Lock()
	pg := l.activePauseGroup
	l.cancelMu.Unlock()
	if pg != nil && pg.IsPaused() {
		return false
	}
	l.liveMu.Lock()
	defer l.liveMu.Unlock()
	lt := l.live
	if lt == nil || lt.InterimKind != "prose" || lt.proseSealed {
		return false
	}
	if n := len(lt.Steps); n > 0 {
		lastOrder := lt.Steps[n-1].Order
		if lastOrder > 0 && (lt.InterimOrder <= 0 || lastOrder >= lt.InterimOrder) {
			return false
		}
	}
	prose := strings.TrimSpace(lt.activeProseStringLocked())
	if prose == "" {
		prose = strings.TrimSpace(lt.InterimText)
	}
	if prose == "" || isNoReplyMarker(prose) || IsLeakedControlTagFragment(prose) {
		return false
	}
	return true
}
func (h *Hub) appendBoundaryMessageAndCheckpoint(botID string, msg state.ChatMessage) state.ChatMessage {
	return h.appendBoundaryMessageAndCheckpointWithPushAlert(botID, msg, false)
}
func (h *Hub) appendBoundaryMessageAndCheckpointWithPushAlert(botID string, msg state.ChatMessage, forcePushAlert bool) state.ChatMessage {
	saved := h.appendMessageWithPushAlert(msg, forcePushAlert)
	var boundaryMsgMs int64
	if ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(saved.CreatedAt)); err == nil {
		boundaryMsgMs = ts.UnixMilli()
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane != nil {
		if h.checkpointLiveTurnForBoundary(lane, botID, saved.SessionID, saved.Turn, h.now(), false, saved.ID, boundaryMsgMs) {
			h.emitStatus(lane)
		}
	}
	return saved
}
func (l *botLane) liveTurnSnapshot() *LiveTurnStatus {
	l.liveMu.Lock()
	defer l.liveMu.Unlock()
	return l.live.clone()
}
func (l *botLane) setInFlightSeedContext(sessionID string, estTokens int) {
	if l == nil {
		return
	}
	l.liveMu.Lock()
	if sessionID != "" && estTokens > 0 {
		l.inFlightSeedSessionID = sessionID
		l.inFlightSeedTokens = estTokens
	} else {
		l.inFlightSeedSessionID = ""
		l.inFlightSeedTokens = 0
	}
	l.liveMu.Unlock()
}
func (l *botLane) clearInFlightSeedContext() {
	if l == nil {
		return
	}
	l.liveMu.Lock()
	l.inFlightSeedSessionID = ""
	l.inFlightSeedTokens = 0
	l.liveMu.Unlock()
}
func (l *botLane) inFlightSeedSnapshot() (string, int) {
	if l == nil {
		return "", 0
	}
	l.liveMu.Lock()
	sid, tok := l.inFlightSeedSessionID, l.inFlightSeedTokens
	l.liveMu.Unlock()
	return sid, tok
}
func formatLiveTurnID(sessionID string, turnNum int, startedAtMs int64) string {
	var buf [64]byte
	b := append(buf[:0], sessionID...)
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(turnNum), 10)
	b = append(b, ':')
	b = strconv.AppendInt(b, startedAtMs, 10)
	return string(b)
}
func (h *Hub) latestBotMessageID(botID string) string {
	if h == nil || botID == "" {
		return ""
	}
	if h.store != nil {
		if msgs, err := h.store.ListMessages(botID, 1); err == nil && len(msgs) > 0 {
			return strings.TrimSpace(msgs[len(msgs)-1].ID)
		}
	}
	if h.messages != nil {
		if msgs, err := h.messages.List(botID, 1); err == nil && len(msgs) > 0 {
			return strings.TrimSpace(msgs[len(msgs)-1].ID)
		}
	}
	return ""
}
func (h *Hub) SetLiveTurnAfterMessageID(lane *botLane, afterMessageID string) {
	if lane == nil {
		return
	}
	aid := strings.TrimSpace(afterMessageID)
	if aid == "" {
		return
	}
	lane.liveMu.Lock()
	if lane.live != nil {
		lane.live.AfterMessageID = aid
	}
	lane.liveMu.Unlock()
}
func (h *Hub) startLiveTurn(lane *botLane, sessionID string, turnNum int, startedAt time.Time) {
	startedMs := startedAt.UnixMilli()
	turnID := formatLiveTurnID(sessionID, turnNum, startedMs)
	afterMsgID := h.latestBotMessageID(lane.bot.ID)
	lane.liveMu.Lock()
	lane.live = &LiveTurnStatus{TurnID: turnID, SessionID: sessionID, Turn: turnNum, StartedAt: startedMs, AfterMessageID: afterMsgID}
	lane.liveChunkTextOffset, lane.liveChunkInterimOffset, lane.liveChunkHasInterimOffset = 0, 0, false
	if cap(lane.liveChunk) <= 4096 {
		lane.liveChunk = lane.liveChunk[:0]
	} else {
		lane.liveChunk = nil
	}
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
}
func (h *Hub) ensureLiveTurn(lane *botLane, sessionID string, turnNum int, startedAt time.Time) bool {
	if lane == nil {
		return false
	}
	lane.liveMu.Lock()
	if lane.live != nil {
		lane.liveMu.Unlock()
		return false
	}
	lane.liveMu.Unlock()
	afterMsgID := h.latestBotMessageID(lane.bot.ID)
	lane.liveMu.Lock()
	if lane.live != nil {
		lane.liveMu.Unlock()
		return false
	}
	startedMs := startedAt.UnixMilli()
	turnID := formatLiveTurnID(sessionID, turnNum, startedMs)
	lane.live = &LiveTurnStatus{TurnID: turnID, SessionID: sessionID, Turn: turnNum, StartedAt: startedMs, AfterMessageID: afterMsgID}
	lane.liveChunkTextOffset, lane.liveChunkInterimOffset, lane.liveChunkHasInterimOffset = 0, 0, false
	if cap(lane.liveChunk) <= 4096 {
		lane.liveChunk = lane.liveChunk[:0]
	} else {
		lane.liveChunk = nil
	}
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
	return true
}
func (h *Hub) endLiveTurn(lane *botLane) *LiveTurnStatus {
	if lane == nil {
		return nil
	}
	lane.liveMu.Lock()
	evt, ok := h.takeLiveChunkEventLocked(lane)
	snap := lane.live.clone()
	lane.live, lane.liveChunkDirty = nil, false
	lane.liveChunkTextOffset, lane.liveChunkInterimOffset, lane.liveChunkHasInterimOffset = 0, 0, false
	if cap(lane.liveChunk) <= 4096 {
		lane.liveChunk = lane.liveChunk[:0]
	} else {
		lane.liveChunk = nil
	}
	lane.stopLiveTimerLocked()
	lane.liveMu.Unlock()
	if ok {
		h.broadcast(evt)
	}
	return snap
}
func (l *LiveTurnStatus) archiveCurrentInterimLocked(nowMs int64) {
	l.syncThoughtLocked(true)
	l.syncTextLocked()
	t := strings.TrimSpace(l.InterimText)
	if t == "" || l.InterimKind == "" {
		return
	}
	if l.InterimKind == "prose" {
		if full := strings.TrimSpace(l.activeProseFull); full != "" && !isNoReplyMarker(full) {
			l.lastSubstantiveProseFull = full
			l.lastSubstantiveProseSeq = l.SegmentSeq
		}
		if isNoReplyMarker(t) {
			return
		}
	}
	if n := len(l.Segments); n > 0 && l.Segments[n-1].Text == t && l.Segments[n-1].Kind == l.InterimKind {
		return
	}
	seg := LiveTurnSegment{Seq: l.SegmentSeq, Order: l.InterimOrder, Kind: l.InterimKind, Text: truncateUTF8(t, liveInterimMaxBytes), CreatedAt: nowMs}
	if len(l.Segments) >= liveSegmentsMax {
		copy(l.Segments, l.Segments[1:])
		l.Segments[len(l.Segments)-1] = seg
	} else {
		l.Segments = append(l.Segments, seg)
	}
	if len(l.pendingSegments) >= liveSegmentsMax {
		copy(l.pendingSegments, l.pendingSegments[1:])
		l.pendingSegments[len(l.pendingSegments)-1] = seg
	} else {
		l.pendingSegments = append(l.pendingSegments, seg)
	}
}
func isCleanThoughtSummary(raw string) bool {
	if len(raw) == 0 || len(raw) > liveInterimMaxBytes {
		return false
	}
	// Reject leading/trailing ASCII or non-ASCII whitespace.
	first, last := raw[0], raw[len(raw)-1]
	if first <= ' ' || first >= 0x80 || last <= ' ' || last >= 0x80 {
		return false
	}
	blankCount := 0
	lineStart := true
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\r' || c == '\t' || c >= 0x80 {
			return false
		}
		if c == '\n' {
			if i > 0 && raw[i-1] == ' ' {
				return false
			}
			if lineStart {
				blankCount++
				if blankCount > 1 {
					return false
				}
			} else {
				blankCount = 0
			}
			lineStart = true
			continue
		}
		if lineStart {
			if c == ' ' || c == '#' || c == '>' || c == '-' || c == '*' {
				return false
			}
			lineStart = false
		}
		if (c == '*' && i+1 < len(raw) && raw[i+1] == '*') ||
			(c == '_' && i+1 < len(raw) && raw[i+1] == '_') {
			return false
		}
	}
	return true
}

func writeThoughtLineStripped(b *strings.Builder, s string) {
	if !strings.Contains(s, "**") && !strings.Contains(s, "__") {
		b.WriteString(s)
		return
	}
	for i := 0; i < len(s); {
		if i+1 < len(s) && ((s[i] == '*' && s[i+1] == '*') || (s[i] == '_' && s[i+1] == '_')) {
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
}

func isStrippedThoughtLineEmpty(s string) bool {
	for i := 0; i < len(s); {
		if i+1 < len(s) && ((s[i] == '*' && s[i+1] == '*') || (s[i] == '_' && s[i+1] == '_')) {
			i += 2
			continue
		}
		if s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\v' && s[i] != '\f' {
			return false
		}
		i++
	}
	return true
}

func extractThoughtSummary(raw string) string {
	if raw == "" {
		return ""
	}
	if isCleanThoughtSummary(raw) {
		return raw
	}
	var b strings.Builder
	b.Grow(min(len(raw), liveInterimMaxBytes+64))
	hasAny := false
	paraHasLine := false
	needParaBreak := false
	for start := 0; start <= len(raw); {
		nl := strings.IndexByte(raw[start:], '\n')
		var line string
		var next int
		hasNL := nl >= 0
		if hasNL {
			end := start + nl
			if end > start && raw[end-1] == '\r' {
				line = raw[start : end-1]
			} else {
				line = raw[start:end]
			}
			next = end + 1
		} else {
			line = raw[start:]
			next = len(raw) + 1
		}
		if len(line) == 0 {
			if hasNL && paraHasLine {
				needParaBreak = true
				paraHasLine = false
			}
			start = next
			continue
		}
		s := strings.TrimSpace(line)
		s = strings.TrimLeft(s, "#>-*• ")
		hasMarkers := strings.Contains(s, "**") || strings.Contains(s, "__")
		if hasMarkers {
			// Trim leading/trailing markers and whitespace without allocating via ReplaceAll.
			for len(s) > 0 {
				if strings.HasPrefix(s, "**") || strings.HasPrefix(s, "__") {
					s = strings.TrimSpace(s[2:])
					continue
				}
				if strings.HasSuffix(s, "**") || strings.HasSuffix(s, "__") {
					s = strings.TrimSpace(s[:len(s)-2])
					continue
				}
				break
			}
		} else {
			s = strings.TrimSpace(s)
		}
		if s != "" && (!hasMarkers || !isStrippedThoughtLineEmpty(s)) {
			if hasAny {
				if needParaBreak {
					b.WriteString("\n\n")
					needParaBreak = false
				} else if paraHasLine {
					b.WriteByte('\n')
				}
			}
			writeThoughtLineStripped(&b, s)
			hasAny = true
			paraHasLine = true
		}
		start = next
	}
	if !hasAny {
		return ""
	}
	out := b.String()
	if len(out) > liveInterimMaxBytes {
		out = strings.TrimSpace(truncateUTF8(out, liveInterimMaxBytes))
	}
	return out
}
func (l *botLane) stopLiveTimerLocked() {
	if l.liveTimer != nil && l.liveTimerActive {
		l.liveTimer.Stop()
	}
	l.liveTimerActive = false
	l.liveTimerDueAt = time.Time{}
}
func (h *Hub) armLiveTimerLocked(lane *botLane, wait time.Duration) {
	lane.liveTimerDueAt = time.Now().Add(wait)
	lane.liveTimerActive = true
	if lane.liveTimer == nil {
		lane.liveTimer = time.AfterFunc(wait, func() { h.flushLiveChunk(lane) })
		return
	}
	lane.liveTimer.Reset(wait)
}
func (h *Hub) liveSealProse(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	if lt := lane.live; lt != nil {
		if lt.textBuf.Len() > 0 || lt.Text != "" {
			lt.needNewline = true
		}
		if strings.TrimSpace(lt.activeProseStringLocked()) != "" {
			lt.proseSealed = true
		}
	}
	lane.liveMu.Unlock()
}
func (h *Hub) liveAppendText(lane *botLane, chunk string) {
	if lane == nil || chunk == "" {
		return
	}
	var toBroadcast [2]Event
	nEvents := 0
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	if lt.hasStreamedProse = true; lt.proseSealed || lt.InterimKind == "thought" {
		if evt, ok := h.takeLiveChunkEventLocked(lane); ok {
			toBroadcast[nEvents] = evt
			nEvents++
		}
		lt.archiveCurrentInterimLocked(h.now().UnixMilli())
		lt.activeProse, lt.activeProseFull = "", ""
		lt.activeProseBuf.Reset()
		lt.activeProseFullBuf.Reset()
		lt.activeThoughtBuf.Reset()
		lt.lastThoughtSyncLen = 0
		lt.proseStartOffset = lt.textBuf.Len()
		lt.activeProseDiverged = lt.proseStartOffset >= liveTextMaxBytes
		lt.activeProseFullDiverged = lt.activeProseDiverged
		lt.resetFenceHoldbackLocked()
		lt.thoughtDirty, lt.proseDirty, lt.proseSealed, lt.thoughtSealed = false, false, false, false
		lt.SegmentSeq++
		lt.nextOrder++
		lt.InterimOrder = lt.nextOrder
		lt.InterimKind, lt.InterimText, lt.InterimOffset = "prose", "", nil
		lt.interimUTF16Len, lt.interimStarted = 0, false
	} else if lt.SegmentSeq == 0 {
		lt.SegmentSeq = 1
		lt.nextOrder++
		lt.InterimOrder = lt.nextOrder
		lt.InterimKind = "prose"
	}
	if lt.needNewline {
		lt.needNewline = false
		curText := lt.textBuf.String()
		zzSet(curText != "" && !strings.HasSuffix(curText, "\n") && !strings.HasPrefix(chunk, "\n"), &chunk, "\n"+chunk)
	}
	unheldChunk := lt.noReplyFilter.Filter(chunk)
	visibleChunk := lt.filterNextStepLiveChunkLocked(unheldChunk)
	if !lt.activeProseFullDiverged && lt.activeProseFullBuf.Len() > 0 {
		lt.activeProseFullDiverged = true
	}
	if !lt.activeProseDiverged && lt.activeProseBuf.Len() > 0 {
		lt.activeProseDiverged = true
	}
	if lt.activeProseFullDiverged {
		if lt.activeProseFullBuf.Cap() == 0 {
			lt.activeProseFullBuf.Grow(max(512, len(chunk)))
		}
		lt.activeProseFullBuf.WriteString(chunk)
	} else if !lt.noReplyFilter.Holding() && (visibleChunk != unheldChunk || lt.inNextStepFence || lt.fenceHoldBuf.Len() > 0) {
		lt.materializeActiveProseFullLocked()
		if lt.activeProseFullBuf.Cap() == 0 {
			lt.activeProseFullBuf.Grow(max(512, len(unheldChunk)))
		}
		lt.activeProseFullBuf.WriteString(unheldChunk)
	}
	if visibleChunk != "" {
		prevTextUTF16 := lt.textUTF16Len
		prevInterimUTF16 := lt.interimUTF16Len
		prevInterimStarted := lt.interimStarted
		chunkUTF16 := utf16Len(visibleChunk)
		lt.textUTF16Len += chunkUTF16
		if !lt.interimStarted {
			if trimmed := strings.TrimLeft(visibleChunk, " \t\r\n"); trimmed != "" {
				lt.interimStarted = true
				lt.interimUTF16Len += utf16Len(trimmed)
			}
		} else {
			lt.interimUTF16Len += chunkUTF16
		}
		if !lt.activeProseDiverged {
			remText := liveTextMaxBytes - lt.textBuf.Len()
			remProse := liveProseMaxBytes - (lt.textBuf.Len() - lt.proseStartOffset)
			if len(visibleChunk) <= remText && len(visibleChunk) <= remProse {
				if lt.textBuf.Cap() == 0 {
					lt.textBuf.Grow(max(liveTextInitialCap, len(visibleChunk)))
				}
				lt.textBuf.WriteString(visibleChunk)
				lt.proseDirty = true
			} else {
				// Buffer cap boundary reached: materialize separate builders and slide tail window.
				lt.materializeActiveProseLocked()
				if !lt.activeProseFullDiverged {
					lt.materializeActiveProseFullLocked()
					if lt.activeProseFullBuf.Cap() == 0 {
						lt.activeProseFullBuf.Grow(max(512, len(unheldChunk)))
					}
					lt.activeProseFullBuf.WriteString(unheldChunk)
				}
				appendTailUTF8Builder(&lt.textBuf, visibleChunk, liveTextMaxBytes, liveTextInitialCap)
				appendTailUTF8Builder(&lt.activeProseBuf, visibleChunk, liveProseMaxBytes, 512)
				lt.proseDirty = true
			}
		} else {
			appendTailUTF8Builder(&lt.textBuf, visibleChunk, liveTextMaxBytes, liveTextInitialCap)
			appendTailUTF8Builder(&lt.activeProseBuf, visibleChunk, liveProseMaxBytes, 512)
			lt.proseDirty = true
		}
		if len(lane.liveChunk) == 0 {
			lane.liveChunkTextOffset = prevTextUTF16
			if prevInterimStarted {
				lane.liveChunkInterimOffset = prevInterimUTF16
				lane.liveChunkHasInterimOffset = true
			} else if lt.interimStarted {
				lane.liveChunkInterimOffset = 0
				lane.liveChunkHasInterimOffset = true
			} else {
				lane.liveChunkInterimOffset = 0
				lane.liveChunkHasInterimOffset = false
			}
		} else if !lane.liveChunkHasInterimOffset && lt.interimStarted {
			lane.liveChunkInterimOffset = 0
			lane.liveChunkHasInterimOffset = true
		}
		if cap(lane.liveChunk) == 0 {
			lane.liveChunk = make([]byte, 0, max(liveChunkFlushBytes, len(visibleChunk)))
		}
		lane.liveChunk, lane.liveChunkDirty = append(lane.liveChunk, visibleChunk...), true
		now := time.Now()
		leadingReady := !lane.liveTimerActive && (lane.liveLastFlush.IsZero() || now.Sub(lane.liveLastFlush) >= liveChunkFlushDelay)
		if len(lane.liveChunk) >= liveChunkFlushBytes || leadingReady {
			if evt, ok := h.takeLiveChunkEventLocked(lane); ok {
				toBroadcast[nEvents] = evt
				nEvents++
			}
		} else if !lane.liveTimerActive {
			wait := liveChunkFlushDelay - now.Sub(lane.liveLastFlush)
			if wait < time.Millisecond {
				wait = time.Millisecond
			}
			h.armLiveTimerLocked(lane, wait)
		}
	}
	lane.liveMu.Unlock()
	for i := 0; i < nEvents; i++ {
		h.broadcast(toBroadcast[i])
	}
}
func (h *Hub) liveAppendThought(lane *botLane, chunk string) {
	if lane == nil || chunk == "" {
		return
	}
	var preEvt, postEvt Event
	var hasPreEvt, hasPostEvt bool
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	if lt.InterimKind == "prose" && !lt.proseSealed {
		lane.liveMu.Unlock()
		return
	}
	if lt.InterimKind == "prose" && lt.proseSealed {
		preEvt, hasPreEvt = h.takeLiveChunkEventLocked(lane)
		lt.archiveCurrentInterimLocked(h.now().UnixMilli())
		lt.activeProse, lt.activeProseFull = "", ""
		lt.activeProseBuf.Reset()
		lt.activeProseFullBuf.Reset()
		lt.activeThoughtBuf.Reset()
		lt.lastThoughtSyncLen = 0
		lt.proseStartOffset = lt.textBuf.Len()
		lt.activeProseDiverged = lt.proseStartOffset >= liveTextMaxBytes
		lt.activeProseFullDiverged = lt.activeProseDiverged
		lt.resetFenceHoldbackLocked()
		lt.thoughtDirty, lt.proseDirty, lt.proseSealed, lt.thoughtSealed = false, false, false, false
		lt.SegmentSeq++
		lt.nextOrder++
		lt.InterimOrder = lt.nextOrder
		lt.InterimKind, lt.InterimText, lt.InterimOffset = "thought", "", nil
		lt.interimUTF16Len, lt.interimStarted = 0, false
	} else if lt.thoughtSealed {
		preEvt, hasPreEvt = h.takeLiveChunkEventLocked(lane)
		lt.archiveCurrentInterimLocked(h.now().UnixMilli())
		lt.activeThoughtBuf.Reset()
		lt.lastThoughtSyncLen = 0
		lt.thoughtDirty, lt.thoughtSealed = false, false
		lt.SegmentSeq++
		lt.nextOrder++
		lt.InterimOrder = lt.nextOrder
		lt.InterimKind, lt.InterimText, lt.InterimOffset = "thought", "", nil
		lt.interimUTF16Len, lt.interimStarted = 0, false
	} else if lt.SegmentSeq == 0 {
		lt.SegmentSeq = 1
		lt.nextOrder++
		lt.InterimOrder = lt.nextOrder
		lt.InterimKind = "thought"
	}
	if rem := liveInterimMaxBytes - lt.activeThoughtBuf.Len(); rem > 0 {
		toWrite := chunk
		if len(toWrite) > rem {
			toWrite = truncateUTF8(toWrite, rem)
		}
		if lt.activeThoughtBuf.Cap() == 0 {
			lt.activeThoughtBuf.Grow(max(256, len(toWrite)))
		}
		lt.activeThoughtBuf.WriteString(toWrite)
		lt.thoughtDirty, lane.liveChunkDirty = true, true
		now := time.Now()
		if !lane.liveTimerActive && (lane.liveLastFlush.IsZero() || now.Sub(lane.liveLastFlush) >= liveChunkFlushDelay) {
			postEvt, hasPostEvt = h.takeLiveChunkEventLocked(lane)
		} else if !lane.liveTimerActive {
			wait := liveChunkFlushDelay - now.Sub(lane.liveLastFlush)
			if wait < time.Millisecond {
				wait = time.Millisecond
			}
			h.armLiveTimerLocked(lane, wait)
		}
	}
	lane.liveMu.Unlock()
	if hasPreEvt {
		h.broadcast(preEvt)
	}
	if hasPostEvt {
		h.broadcast(postEvt)
	}
}
type liveTurnChunkPayload struct {
	BotID          string            `json:"botId"`
	TurnID         string            `json:"turnId"`
	SessionID      string            `json:"sessionId"`
	Turn           int               `json:"turn"`
	Chunk          string            `json:"chunk"`
	TextOffset     *int              `json:"textOffset,omitempty"`
	StartedAt      int64             `json:"startedAt"`
	AfterMessageID string            `json:"afterMessageId,omitempty"`
	SegmentSeq     int64             `json:"segmentSeq,omitempty"`
	InterimOrder   int64             `json:"interimOrder,omitempty"`
	InterimKind    string            `json:"interimKind,omitempty"`
	InterimText    string            `json:"interimText,omitempty"`
	InterimOffset  *int              `json:"interimOffset,omitempty"`
	Segments       []LiveTurnSegment `json:"segments,omitempty"`
}

type liveTurnPlanPayload struct {
	BotID          string        `json:"botId"`
	TurnID         string        `json:"turnId"`
	SessionID      string        `json:"sessionId"`
	Turn           int           `json:"turn"`
	StartedAt      int64         `json:"startedAt"`
	AfterMessageID string        `json:"afterMessageId,omitempty"`
	Plan           *LiveTurnPlan `json:"plan"`
}

type liveTurnRetryPayload struct {
	BotID          string         `json:"botId"`
	TurnID         string         `json:"turnId"`
	SessionID      string         `json:"sessionId"`
	Turn           int            `json:"turn"`
	StartedAt      int64          `json:"startedAt"`
	AfterMessageID string         `json:"afterMessageId,omitempty"`
	Retry          *LiveTurnRetry `json:"retry,omitempty"`
}

type liveToolUseMinimalPayload struct {
	BotID string `json:"botId"`
	Tool  string `json:"tool"`
}

type liveToolUseDetailPayload struct {
	BotID          string            `json:"botId"`
	Tool           string            `json:"tool"`
	TurnID         string            `json:"turnId"`
	SessionID      string            `json:"sessionId"`
	Turn           int               `json:"turn"`
	Seq            int64             `json:"seq,omitempty"`
	CreatedAt      int64             `json:"createdAt,omitempty"`
	Order          int64             `json:"order,omitempty"`
	StartedAt      int64             `json:"startedAt"`
	AfterMessageID string            `json:"afterMessageId,omitempty"`
	Tools          []string          `json:"tools"`
	ToolCount      int               `json:"toolCount"`
	SegmentSeq     int64             `json:"segmentSeq,omitempty"`
	InterimOrder   int64             `json:"interimOrder,omitempty"`
	InterimKind    string            `json:"interimKind,omitempty"`
	InterimText    string            `json:"interimText,omitempty"`
	Segments       []LiveTurnSegment `json:"segments,omitempty"`
	Plan           *LiveTurnPlan     `json:"plan,omitempty"`
}

func (h *Hub) emitLivePlan(lane *botLane, done, total int, current string) {
	if lane == nil || total <= 0 {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	plan := &LiveTurnPlan{Done: done, Total: total, Current: strings.TrimSpace(current)}
	if lt.Plan != nil && *lt.Plan == *plan {
		lane.liveMu.Unlock()
		return
	}
	lt.Plan = plan
	evt := Event{Type: "turn_plan", BotID: lane.bot.ID, Payload: liveTurnPlanPayload{BotID: lane.bot.ID, TurnID: lt.TurnID, SessionID: lt.SessionID, Turn: lt.Turn, StartedAt: lt.StartedAt, AfterMessageID: lt.AfterMessageID, Plan: plan}}
	lane.liveMu.Unlock()
	h.broadcast(evt)
}

func (h *Hub) emitLiveRetry(lane *botLane, notice harness.RetryNotice) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil {
		lane.liveMu.Unlock()
		return
	}
	var retry *LiveTurnRetry
	if notice.Attempt > 0 {
		retry = &LiveTurnRetry{
			Attempt: notice.Attempt,
			Reason:  strings.TrimSpace(notice.Reason),
			DelayMs: notice.DelayMs,
		}
		if lt.Retry != nil && *lt.Retry == *retry {
			lane.liveMu.Unlock()
			return
		}
	} else {
		if lt.Retry == nil {
			lane.liveMu.Unlock()
			return
		}
	}
	lt.Retry = retry
	var payloadRetry *LiveTurnRetry
	if retry != nil {
		cp := *retry
		payloadRetry = &cp
	}
	evt := Event{Type: "turn_retry", BotID: lane.bot.ID, Payload: liveTurnRetryPayload{BotID: lane.bot.ID, TurnID: lt.TurnID, SessionID: lt.SessionID, Turn: lt.Turn, StartedAt: lt.StartedAt, AfterMessageID: lt.AfterMessageID, Retry: payloadRetry}}
	lane.liveMu.Unlock()
	h.broadcast(evt)
}
type liveUsagePayload struct {
	BotID               string `json:"botId"`
	TurnID              string `json:"turnId,omitempty"`
	SessionID           string `json:"sessionId,omitempty"`
	Turn                int    `json:"turn,omitempty"`
	ContextTokens       int    `json:"contextTokens"`
	ContextWindowTokens int    `json:"contextWindowTokens,omitempty"`
}

const liveUsageFullStatusInterval = 10 * time.Second

func (h *Hub) emitLiveUsage(lane *botLane, sessionID string, usedTokens, windowTokens int) {
	if lane == nil || usedTokens <= 0 {
		return
	}
	lane.liveMu.Lock()
	lt := lane.live
	if lt == nil || (sessionID != "" && lt.SessionID != sessionID) {
		lane.liveMu.Unlock()
		return
	}
	changed := lt.ContextTokens != usedTokens || (windowTokens > 0 && lt.ContextWindowTokens != windowTokens)
	if !changed {
		lane.liveMu.Unlock()
		return
	}
	hadSeed := lane.inFlightSeedSessionID != "" || lane.inFlightSeedTokens > 0
	lt.ContextTokens = usedTokens
	if windowTokens > 0 {
		lt.ContextWindowTokens = windowTokens
	}
	lane.inFlightSeedSessionID = ""
	lane.inFlightSeedTokens = 0
	now := h.now()
	if !lt.lastUsageEmit.IsZero() && now.Sub(lt.lastUsageEmit) < 500*time.Millisecond {
		lane.liveMu.Unlock()
		return
	}
	lt.lastUsageEmit = now
	emitFullStatus := hadSeed || lt.lastFullUsageStatusEmit.IsZero() || now.Sub(lt.lastFullUsageStatusEmit) >= liveUsageFullStatusInterval
	if emitFullStatus {
		lt.lastFullUsageStatusEmit = now
	}
	usagePayload := liveUsagePayload{
		BotID:               lane.bot.ID,
		TurnID:              lt.TurnID,
		SessionID:           lt.SessionID,
		Turn:                lt.Turn,
		ContextTokens:       lt.ContextTokens,
		ContextWindowTokens: lt.ContextWindowTokens,
	}
	lane.liveMu.Unlock()
	h.broadcast(Event{Type: "live_usage", BotID: lane.bot.ID, Payload: usagePayload})
	if emitFullStatus {
		h.emitStatus(lane)
	}
}
func (h *Hub) flushLiveChunk(lane *botLane) {
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	if !lane.liveTimerDueAt.IsZero() && time.Now().Before(lane.liveTimerDueAt) {
		lane.liveMu.Unlock()
		return
	}
	lane.liveTimerActive = false
	lane.liveTimerDueAt = time.Time{}
	evt, ok := h.takeLiveChunkEventLocked(lane)
	lane.liveMu.Unlock()
	if ok {
		h.broadcast(evt)
	}
}
func (h *Hub) takeLiveChunkEventLocked(lane *botLane) (Event, bool) {
	chunkLen, dirty := len(lane.liveChunk), lane.liveChunkDirty
	textOffset := lane.liveChunkTextOffset
	interimOffset := lane.liveChunkInterimOffset
	hasInterimOffset := lane.liveChunkHasInterimOffset
	var chunkStr string
	if chunkLen > 0 {
		chunkStr = string(lane.liveChunk)
		if cap(lane.liveChunk) <= 4096 {
			lane.liveChunk = lane.liveChunk[:0]
		} else {
			lane.liveChunk = nil
		}
	}
	lane.liveChunkDirty = false
	lane.liveChunkTextOffset, lane.liveChunkInterimOffset, lane.liveChunkHasInterimOffset = 0, 0, false
	lane.stopLiveTimerLocked()
	lt := lane.live
	if lt == nil || (chunkLen == 0 && !dirty) {
		return Event{}, false
	}
	lt.syncThoughtLocked(false)
	segOrKindChanged := lt.SegmentSeq != lt.lastSentInterimSeq || lt.InterimKind != lt.lastSentInterimKind
	firstProseEmit := lt.InterimKind == "prose" && lt.interimStarted && lt.lastSentInterimText == ""
	if lt.InterimKind != "prose" || segOrKindChanged || chunkLen == 0 || firstProseEmit {
		lt.syncProseLocked()
	}
	if chunkLen == 0 && lt.InterimText == "" && len(lt.pendingSegments) == 0 {
		return Event{}, false
	}
	lane.liveLastFlush = time.Now()
	interimChanged, includeInterimText := segOrKindChanged || lt.InterimText != lt.lastSentInterimText, false
	if lt.InterimText != "" && interimChanged {
		zzSet(lt.InterimKind == "thought" || segOrKindChanged || chunkLen == 0 || firstProseEmit, &includeInterimText, true)
	}
	if interimChanged {
		lt.lastSentInterimSeq = lt.SegmentSeq
		lt.lastSentInterimKind = lt.InterimKind
		lt.lastSentInterimText = lt.InterimText
	}
	if chunkLen == 0 && !includeInterimText && len(lt.pendingSegments) == 0 {
		return Event{}, false
	}
	payload := liveTurnChunkPayload{
		BotID:          lane.bot.ID,
		TurnID:         lt.TurnID,
		SessionID:      lt.SessionID,
		Turn:           lt.Turn,
		Chunk:          chunkStr,
		StartedAt:      lt.StartedAt,
		AfterMessageID: lt.AfterMessageID,
		SegmentSeq:     lt.SegmentSeq,
		InterimOrder:   lt.InterimOrder,
		InterimKind:    lt.InterimKind,
	}
	if chunkStr != "" {
		payload.TextOffset = intPtr(textOffset)
	}
	if includeInterimText {
		payload.InterimText = lt.InterimText
		if lt.InterimKind == "prose" && lt.interimUTF16Len > 0 {
			payload.InterimOffset = intPtr(lt.interimUTF16Len)
		}
	} else if lt.InterimKind == "prose" && chunkStr != "" && hasInterimOffset {
		payload.InterimOffset = intPtr(interimOffset)
	}
	if len(lt.pendingSegments) > 0 {
		payload.Segments, lt.pendingSegments = lt.pendingSegments, nil
	}
	return Event{Type: "turn_chunk", BotID: lane.bot.ID, Payload: payload}, true
}
func normalizeHubToolName(raw string) string {
	return harness.NormalizeToolDisplayName(raw)
}

func (h *Hub) emitLiveToolStep(lane *botLane, botID, tool string) {
	tool = normalizeHubToolName(tool)
	if tool == "" {
		return
	}
	if lane == nil {
		h.broadcast(Event{Type: "tool_use", BotID: botID, Payload: liveToolUsePayload(botID, tool, nil, nil)})
		return
	}
	lane.liveMu.Lock()
	preEvt, hasPreEvt := h.takeLiveChunkEventLocked(lane)
	var toolPayload any
	if tool != "" && lane.live != nil {
		lt := lane.live
		lt.syncThoughtLocked(true)
		lt.syncProseLocked()
		lt.nextSeq++
		lt.nextOrder++
		step := LiveTurnStep{Seq: lt.nextSeq, Order: lt.nextOrder, Kind: "tool", Tool: tool, CreatedAt: h.now().UnixMilli()}
		if len(lt.Steps) >= liveStepsMax {
			copy(lt.Steps, lt.Steps[1:])
			lt.Steps[len(lt.Steps)-1] = step
		} else {
			lt.Steps = append(lt.Steps, step)
		}
		if lt.toolCounts == nil {
			lt.toolCounts = make(map[string]int, 4)
			lt.toolIndex = make(map[string]int, 4)
		}
		if idx, seen := lt.toolIndex[tool]; !seen {
			lt.toolIndex[tool] = len(lt.toolOrder)
			lt.toolOrder = append(lt.toolOrder, tool)
			lt.toolCounts[tool] = 1
			lt.Tools = append(lt.Tools, tool)
		} else {
			cnt := lt.toolCounts[tool] + 1
			lt.toolCounts[tool] = cnt
			lt.Tools[idx] = tool + "×" + strconv.Itoa(cnt)
		}
		lt.ToolCount++
		lt.LastTool = tool
		if lt.sawTool = true; lt.textBuf.Len() > 0 || lt.Text != "" {
			lt.needNewline = true
		}
		if !lt.proseSealed && strings.TrimSpace(lt.activeProseStringLocked()) != "" {
			lt.proseSealed = true
		}
		if !lt.thoughtSealed && lt.InterimKind == "thought" && strings.TrimSpace(lt.InterimText) != "" {
			lt.thoughtSealed = true
		}
		var deltaSegments []LiveTurnSegment
		if len(lt.pendingSegments) > 0 {
			deltaSegments, lt.pendingSegments = lt.pendingSegments, nil
		}
		// Build payload directly under lane.liveMu without cloning full Steps/Segments/Text.
		toolPayload = liveToolUsePayload(botID, tool, lt, deltaSegments)
	} else {
		toolPayload = liveToolUsePayload(botID, tool, nil, nil)
	}
	toolEvt := Event{Type: "tool_use", BotID: botID, Payload: toolPayload}
	lane.liveMu.Unlock()
	if hasPreEvt {
		h.broadcast(preEvt)
	}
	h.broadcast(toolEvt)
}
func liveToolUsePayload(botID, tool string, lt *LiveTurnStatus, deltaSegments []LiveTurnSegment) any {
	if lt == nil {
		return liveToolUseMinimalPayload{BotID: botID, Tool: tool}
	}
	payload := liveToolUseDetailPayload{
		BotID:          botID,
		Tool:           tool,
		TurnID:         lt.TurnID,
		SessionID:      lt.SessionID,
		Turn:           lt.Turn,
		StartedAt:      lt.StartedAt,
		AfterMessageID: lt.AfterMessageID,
		Tools:          append([]string(nil), lt.Tools...),
		ToolCount:      lt.ToolCount,
		SegmentSeq:     lt.SegmentSeq,
		InterimOrder:   lt.InterimOrder,
		InterimKind:    lt.InterimKind,
		Segments:       deltaSegments,
	}
	if n := len(lt.Steps); n > 0 {
		lastStep := lt.Steps[n-1]
		payload.Seq, payload.CreatedAt = lastStep.Seq, lastStep.CreatedAt
		if lastStep.Order > 0 {
			payload.Order = lastStep.Order
		}
	}
	if lt.InterimText != "" && (lt.InterimKind == "thought" || len(lt.InterimText) <= liveInterimMaxBytes) {
		payload.InterimText = lt.InterimText
	}
	if lt.Plan != nil {
		p := *lt.Plan
		payload.Plan = &p
	}
	return payload
}
func truncateUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
func truncateTailUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
func appendTailUTF8String(existing, chunk string, maxBytes int) string {
	if chunk == "" || maxBytes <= 0 {
		return existing
	}
	if len(chunk) >= maxBytes {
		return truncateTailUTF8(chunk, maxBytes)
	}
	if len(existing)+len(chunk) <= maxBytes {
		return existing + chunk
	}
	keepStart := len(existing) + len(chunk) - maxBytes
	for keepStart < len(existing) && !utf8.RuneStart(existing[keepStart]) {
		keepStart++
	}
	return existing[keepStart:] + chunk
}
func appendTailUTF8Builder(b *strings.Builder, chunk string, maxBytes, initCap int) {
	if chunk == "" || maxBytes <= 0 {
		return
	}
	if b.Len()+len(chunk) <= maxBytes {
		if b.Cap() == 0 {
			b.Grow(max(initCap, len(chunk)))
		}
		b.WriteString(chunk)
		return
	}
	next := appendTailUTF8String(b.String(), chunk, maxBytes)
	b.Reset()
	b.Grow(max(initCap, len(next)))
	b.WriteString(next)
}

type LiveToolUseDelta struct {
	BotID          string            `json:"botId"`
	Tool           string            `json:"tool"`
	TurnID         string            `json:"turnId"`
	SessionID      string            `json:"sessionId"`
	Turn           int               `json:"turn"`
	Seq            int64             `json:"seq"`
	Order          int64             `json:"order"`
	CreatedAt      int64             `json:"createdAt"`
	StartedAt      int64             `json:"startedAt"`
	AfterMessageID string            `json:"afterMessageId"`
	Tools          []string          `json:"tools"`
	ToolCount      int               `json:"toolCount"`
	SegmentSeq     int64             `json:"segmentSeq"`
	InterimOrder   int64             `json:"interimOrder"`
	InterimKind    string            `json:"interimKind"`
	InterimText    string            `json:"interimText"`
	Segments       []LiveTurnSegment `json:"segments"`
	Plan           *LiveTurnPlan     `json:"plan"`
}

type LiveTurnChunkDelta struct {
	BotID          string            `json:"botId"`
	TurnID         string            `json:"turnId"`
	SessionID      string            `json:"sessionId"`
	Turn           int               `json:"turn"`
	Chunk          string            `json:"chunk"`
	TextOffset     *int              `json:"textOffset,omitempty"`
	StartedAt      int64             `json:"startedAt"`
	AfterMessageID string            `json:"afterMessageId"`
	SegmentSeq     int64             `json:"segmentSeq"`
	InterimOrder   int64             `json:"interimOrder"`
	InterimKind    string            `json:"interimKind"`
	InterimText    string            `json:"interimText"`
	InterimOffset  *int              `json:"interimOffset,omitempty"`
	Segments       []LiveTurnSegment `json:"segments"`
}

type LiveTurnPlanDelta struct {
	BotID          string        `json:"botId"`
	TurnID         string        `json:"turnId"`
	SessionID      string        `json:"sessionId"`
	Turn           int           `json:"turn"`
	StartedAt      int64         `json:"startedAt"`
	AfterMessageID string        `json:"afterMessageId"`
	Plan           *LiveTurnPlan `json:"plan"`
}

type LiveTurnRetryDelta struct {
	BotID          string         `json:"botId"`
	TurnID         string         `json:"turnId"`
	SessionID      string         `json:"sessionId"`
	Turn           int            `json:"turn"`
	StartedAt      int64          `json:"startedAt"`
	AfterMessageID string         `json:"afterMessageId"`
	Retry          *LiveTurnRetry `json:"retry,omitempty"`
}

func MergeLiveSegments(existing, incoming []LiveTurnSegment) []LiveTurnSegment {
	if len(incoming) == 0 {
		return existing
	}
	if len(existing) == 0 {
		cp := append([]LiveTurnSegment(nil), incoming...)
		if len(cp) > liveSegmentsMax {
			cp = cp[len(cp)-liveSegmentsMax:]
		}
		return cp
	}
	bySeq := make(map[int64]LiveTurnSegment, len(existing)+len(incoming))
	for _, s := range existing {
		bySeq[s.Seq] = s
	}
	for _, s := range incoming {
		if prev, ok := bySeq[s.Seq]; ok {
			if s.Order <= 0 && prev.Order > 0 {
				s.Order = prev.Order
			}
			if s.CreatedAt <= 0 && prev.CreatedAt > 0 {
				s.CreatedAt = prev.CreatedAt
			}
		}
		bySeq[s.Seq] = s
	}
	merged := make([]LiveTurnSegment, 0, len(bySeq))
	for _, s := range bySeq {
		merged = append(merged, s)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	if len(merged) > liveSegmentsMax {
		merged = merged[len(merged)-liveSegmentsMax:]
	}
	return merged
}

func mergeLiveStepsMonotonic(existing, incoming []LiveTurnStep) []LiveTurnStep {
	if len(incoming) == 0 {
		return existing
	}
	if len(existing) == 0 {
		cp := append([]LiveTurnStep(nil), incoming...)
		if len(cp) > liveStepsMax {
			cp = cp[len(cp)-liveStepsMax:]
		}
		return cp
	}
	bySeq := make(map[int64]LiveTurnStep, len(existing)+len(incoming))
	for _, s := range existing {
		bySeq[s.Seq] = s
	}
	for _, s := range incoming {
		if prev, ok := bySeq[s.Seq]; ok {
			if s.Order <= 0 && prev.Order > 0 {
				s.Order = prev.Order
			}
			if s.CreatedAt <= 0 && prev.CreatedAt > 0 {
				s.CreatedAt = prev.CreatedAt
			}
		}
		bySeq[s.Seq] = s
	}
	merged := make([]LiveTurnStep, 0, len(bySeq))
	for _, s := range bySeq {
		merged = append(merged, s)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Seq < merged[j].Seq })
	if len(merged) > liveStepsMax {
		merged = merged[len(merged)-liveStepsMax:]
	}
	return merged
}

func (l *LiveTurnStatus) ApplyToolUseDelta(p LiveToolUseDelta, nowMs int64) (resetInterimBuf bool) {
	if l == nil {
		return false
	}
	if p.Tool != "" {
		l.LastTool = p.Tool
		stepSeq := p.Seq
		if stepSeq <= 0 {
			stepSeq = int64(len(l.Steps) + 1)
		}
		createdAt := p.CreatedAt
		if createdAt <= 0 {
			createdAt = nowMs
		}
		dupIdx := -1
		if n := len(l.Steps); n > 0 && l.Steps[n-1].Seq == stepSeq && l.Steps[n-1].Tool == p.Tool {
			dupIdx = n - 1
		}
		if dupIdx >= 0 {
			if p.Order > 0 && l.Steps[dupIdx].Order <= 0 {
				l.Steps[dupIdx].Order = p.Order
			}
		} else {
			l.Steps = append(l.Steps, LiveTurnStep{Seq: stepSeq, Order: p.Order, Kind: "tool", Tool: p.Tool, CreatedAt: createdAt})
			if len(l.Steps) > liveStepsMax {
				l.Steps = l.Steps[len(l.Steps)-liveStepsMax:]
			}
		}
	}
	if len(p.Tools) > 0 {
		l.Tools = append([]string(nil), p.Tools...)
	}
	if p.ToolCount > l.ToolCount {
		l.ToolCount = p.ToolCount
	}
	if p.SegmentSeq > l.SegmentSeq {
		l.SegmentSeq = p.SegmentSeq
		l.InterimOffset = nil
		if p.InterimOrder > 0 {
			l.InterimOrder = p.InterimOrder
		}
		if p.InterimKind != "" {
			l.InterimKind = p.InterimKind
		}
		if p.InterimText != "" {
			l.InterimText = p.InterimText
			if l.InterimKind == "prose" {
				l.setInterimOffset(utf16Len(p.InterimText))
			}
			resetInterimBuf = true
		}
	} else if p.SegmentSeq == l.SegmentSeq {
		if p.InterimOrder > l.InterimOrder {
			l.InterimOrder = p.InterimOrder
		}
		if p.InterimText != "" {
			if p.InterimKind != "" {
				l.InterimKind = p.InterimKind
			}
			if l.InterimKind == "thought" {
				l.InterimText = p.InterimText
				l.InterimOffset = nil
				resetInterimBuf = true
			} else if incomingLen := utf16Len(p.InterimText); incomingLen >= l.effectiveInterimUTF16Len() {
				l.InterimText = p.InterimText
				l.setInterimOffset(incomingLen)
				resetInterimBuf = true
			}
		}
	}
	if len(p.Segments) > 0 {
		l.Segments = MergeLiveSegments(l.Segments, p.Segments)
	}
	if p.Plan != nil && p.Plan.Total > 0 {
		planCopy := *p.Plan
		l.Plan = &planCopy
	}
	return resetInterimBuf
}

// ApplyTurnChunkDelta applies a turn_chunk delta directly to LiveTurnStatus.
// Callers that buffer text/interimText externally (e.g. remoteLiveBotEntry) can use
// applyTurnChunkDeltaWithHooks to avoid extra string allocations on hot paths.
func (l *LiveTurnStatus) ApplyTurnChunkDelta(p LiveTurnChunkDelta) {
	l.applyTurnChunkDeltaWithHooks(
		p,
		func(chunk string) { l.Text = appendTailUTF8String(l.Text, chunk, liveTextMaxBytes) },
		func(chunk string) { l.InterimText = appendTailUTF8String(l.InterimText, chunk, liveProseMaxBytes) },
		nil,
		func() int { return utf16Len(l.Text) },
		func() int { return utf16Len(l.InterimText) },
	)
}

func (l *LiveTurnStatus) applyTurnChunkDeltaWithHooks(
	p LiveTurnChunkDelta,
	appendText func(chunk string),
	appendInterim func(chunk string),
	clearInterimBuf func(),
	currentTextUTF16Len func() int,
	currentInterimUTF16Len func() int,
) {
	if l == nil {
		return
	}
	if p.Chunk != "" && appendText != nil {
		if p.TextOffset != nil {
			curLen := 0
			if l.TextOffset != nil {
				curLen = *l.TextOffset
			} else if currentTextUTF16Len != nil {
				curLen = currentTextUTF16Len()
			} else {
				curLen = utf16Len(l.Text)
			}
			suffix, nextLen, dup := uncoveredSuffixByUTF16Offset(p.Chunk, *p.TextOffset, curLen)
			if !dup {
				if suffix != "" {
					appendText(suffix)
				}
				l.setTextOffset(nextLen)
			}
		} else {
			appendText(p.Chunk)
			if l.TextOffset != nil {
				l.setTextOffset(*l.TextOffset + utf16Len(p.Chunk))
			}
		}
	}
	if p.SegmentSeq > l.SegmentSeq {
		l.SegmentSeq = p.SegmentSeq
		l.InterimOffset = nil
		if p.InterimOrder > 0 {
			l.InterimOrder = p.InterimOrder
		}
		if p.InterimKind != "" {
			l.InterimKind = p.InterimKind
		}
		if p.InterimText != "" {
			l.InterimText = p.InterimText
			if clearInterimBuf != nil {
				clearInterimBuf()
			}
			if l.InterimKind == "prose" {
				endOff := utf16Len(p.InterimText)
				if p.InterimOffset != nil && *p.InterimOffset > endOff {
					endOff = *p.InterimOffset
				}
				l.setInterimOffset(endOff)
			}
		} else if l.InterimKind == "prose" && p.Chunk != "" {
			trimmed := strings.TrimLeft(p.Chunk, " \t\r\n")
			l.InterimText = truncateTailUTF8(trimmed, liveProseMaxBytes)
			if clearInterimBuf != nil {
				clearInterimBuf()
			}
			if p.InterimOffset != nil {
				l.setInterimOffset(max(0, *p.InterimOffset) + utf16Len(p.Chunk))
			} else if trimmed != "" {
				l.setInterimOffset(utf16Len(trimmed))
			}
		} else {
			l.InterimText = ""
			if clearInterimBuf != nil {
				clearInterimBuf()
			}
		}
	} else if p.SegmentSeq == l.SegmentSeq && p.SegmentSeq > 0 {
		if p.InterimOrder > l.InterimOrder {
			l.InterimOrder = p.InterimOrder
		}
		if p.InterimKind != "" && l.InterimKind == "" {
			l.InterimKind = p.InterimKind
		}
		curInterimLen := 0
		if l.InterimOffset != nil {
			curInterimLen = *l.InterimOffset
		} else if currentInterimUTF16Len != nil {
			curInterimLen = currentInterimUTF16Len()
		} else {
			curInterimLen = utf16Len(l.InterimText)
		}
		if p.InterimText != "" {
			if l.InterimKind == "thought" || p.InterimKind == "thought" {
				l.InterimText = p.InterimText
				l.InterimOffset = nil
				if clearInterimBuf != nil {
					clearInterimBuf()
				}
			} else {
				inTextLen := utf16Len(p.InterimText)
				inEnd := inTextLen
				if p.InterimOffset != nil && *p.InterimOffset > inEnd {
					inEnd = *p.InterimOffset
				}
				if inEnd > curInterimLen || (inEnd == curInterimLen && inTextLen >= utf16Len(l.InterimText) && p.InterimText != l.InterimText) {
					l.InterimText = p.InterimText
					if clearInterimBuf != nil {
						clearInterimBuf()
					}
					if p.InterimOffset != nil || l.InterimOffset != nil {
						l.setInterimOffset(inEnd)
					}
				}
			}
		} else if l.InterimKind == "prose" && p.Chunk != "" && appendInterim != nil {
			if p.InterimOffset != nil {
				suffix, nextLen, dup := uncoveredSuffixByUTF16Offset(p.Chunk, *p.InterimOffset, curInterimLen)
				if !dup {
					if curInterimLen == 0 {
						suffix = strings.TrimLeft(suffix, " \t\r\n")
					}
					if suffix != "" {
						appendInterim(suffix)
					}
					l.setInterimOffset(nextLen)
				}
			} else {
				chunkToAppend := p.Chunk
				if curInterimLen == 0 {
					chunkToAppend = strings.TrimLeft(chunkToAppend, " \t\r\n")
				}
				if chunkToAppend != "" {
					appendInterim(chunkToAppend)
					if l.InterimOffset != nil {
						l.setInterimOffset(curInterimLen + utf16Len(chunkToAppend))
					}
				}
			}
		}
	} else if l.SegmentSeq == 0 && (p.InterimText != "" || p.Chunk != "") {
		l.SegmentSeq = 1
		if p.InterimOrder > 0 {
			l.InterimOrder = p.InterimOrder
		}
		if p.InterimKind != "" {
			l.InterimKind = p.InterimKind
		} else {
			l.InterimKind = "prose"
		}
		if p.InterimText != "" {
			l.InterimText = p.InterimText
			if clearInterimBuf != nil {
				clearInterimBuf()
			}
			if l.InterimKind == "prose" {
				endOff := utf16Len(p.InterimText)
				if p.InterimOffset != nil && *p.InterimOffset > endOff {
					endOff = *p.InterimOffset
				}
				l.setInterimOffset(endOff)
			}
		} else {
			trimmed := strings.TrimLeft(p.Chunk, " \t\r\n")
			l.InterimText = truncateTailUTF8(trimmed, liveProseMaxBytes)
			if clearInterimBuf != nil {
				clearInterimBuf()
			}
			if p.InterimOffset != nil {
				l.setInterimOffset(max(0, *p.InterimOffset) + utf16Len(p.Chunk))
			} else if trimmed != "" {
				l.setInterimOffset(utf16Len(trimmed))
			}
		}
	}
	if len(p.Segments) > 0 {
		l.Segments = MergeLiveSegments(l.Segments, p.Segments)
	}
}

func (l *LiveTurnStatus) ApplyTurnPlanDelta(p LiveTurnPlanDelta) {
	if l == nil || p.Plan == nil || p.Plan.Total <= 0 {
		return
	}
	planCopy := *p.Plan
	l.Plan = &planCopy
}

func (l *LiveTurnStatus) ApplyTurnRetryDelta(p LiveTurnRetryDelta) {
	if l == nil {
		return
	}
	if p.Retry == nil || p.Retry.Attempt <= 0 {
		l.Retry = nil
		return
	}
	retryCopy := *p.Retry
	l.Retry = &retryCopy
}

func (l *LiveTurnStatus) MergeMonotonicFrom(prev *LiveTurnStatus) {
	if l == nil || prev == nil {
		return
	}
	if len(prev.Steps) > 0 {
		if len(l.Steps) < len(prev.Steps) {
			l.Steps = mergeLiveStepsMonotonic(prev.Steps, l.Steps)
		} else {
			// Preserve any missing Order fields from prev on matching step seqs.
			l.Steps = mergeLiveStepsMonotonic(prev.Steps, l.Steps)
		}
	}
	if l.ToolCount < prev.ToolCount {
		l.ToolCount = prev.ToolCount
		if len(prev.Tools) > len(l.Tools) {
			l.Tools = append([]string(nil), prev.Tools...)
		}
		if l.LastTool == "" {
			l.LastTool = prev.LastTool
		}
	}
	curTextOff, prevTextOff := l.effectiveTextUTF16Len(), prev.effectiveTextUTF16Len()
	if curTextOff < prevTextOff || (curTextOff == prevTextOff && len(l.Text) < len(prev.Text)) {
		l.Text = prev.Text
		if prev.TextOffset != nil {
			l.TextOffset = cloneIntPtr(prev.TextOffset)
		}
	} else if l.TextOffset == nil && prev.TextOffset != nil && curTextOff == prevTextOff {
		l.TextOffset = cloneIntPtr(prev.TextOffset)
	}
	if len(prev.Segments) > 0 {
		l.Segments = MergeLiveSegments(prev.Segments, l.Segments)
	}
	if l.SegmentSeq < prev.SegmentSeq {
		l.SegmentSeq = prev.SegmentSeq
		l.InterimOrder = prev.InterimOrder
		l.InterimKind = prev.InterimKind
		l.InterimText = prev.InterimText
		l.InterimOffset = cloneIntPtr(prev.InterimOffset)
	} else if l.SegmentSeq == prev.SegmentSeq {
		if l.InterimOrder < prev.InterimOrder {
			l.InterimOrder = prev.InterimOrder
		}
		if l.InterimKind == "" {
			l.InterimKind = prev.InterimKind
		}
		curIntOff, prevIntOff := l.effectiveInterimUTF16Len(), prev.effectiveInterimUTF16Len()
		if curIntOff < prevIntOff || (curIntOff == prevIntOff && len(l.InterimText) < len(prev.InterimText)) {
			l.InterimText = prev.InterimText
			if prev.InterimOffset != nil {
				l.InterimOffset = cloneIntPtr(prev.InterimOffset)
			}
		} else if l.InterimOffset == nil && prev.InterimOffset != nil && curIntOff == prevIntOff {
			l.InterimOffset = cloneIntPtr(prev.InterimOffset)
		}
	}
	if l.Plan == nil && prev.Plan != nil {
		p := *prev.Plan
		l.Plan = &p
	}
	if l.Retry == nil && prev.Retry != nil {
		r := *prev.Retry
		l.Retry = &r
	}
	if l.ContextTokens == 0 && prev.ContextTokens > 0 {
		l.ContextTokens = prev.ContextTokens
	}
	if l.ContextWindowTokens == 0 && prev.ContextWindowTokens > 0 {
		l.ContextWindowTokens = prev.ContextWindowTokens
	}
	if l.AfterMessageID == "" && prev.AfterMessageID != "" {
		l.AfterMessageID = prev.AfterMessageID
	}
}
func (h *Hub) emitLiveToolStepByBot(botID, tool string) {
	var lane *botLane
	if botID != "" {
		h.lanesMu.RLock()
		lane = h.lanes[botID]
		h.lanesMu.RUnlock()
	}
	h.emitLiveToolStep(lane, botID, tool)
}

type taskStreamOp struct {
	isTool          bool
	chunk, toolName string
	tools           []string
	toolCount       int
	createdAt       int64
}
type taskLiveStreamer struct {
	hub                           *Hub
	run                           *activeTaskRun
	taskID, botID, kind, deviceID string
	startedAt                     int64
	mu                            sync.Mutex
	closed                        bool
	pending                       []byte
	timer                         *time.Timer
	lastFlush                     time.Time
	liveTextBuf                   strings.Builder
	liveTextLen                   int
	liveTextLastByte              byte
	needNewline                   bool
	noReplyFilter                 noReplyStreamFilter
	toolOrder                     []string
	toolCounts                    map[string]int
	toolIndex                     map[string]int
	toolTotal                     int
	formattedTools                []string
	fallbackSeq                   int64
	ops                           []taskStreamOp
	opsBuf                        []taskStreamOp
	writerWake, writerDone        chan struct{}
}

// taskChunkPayload is the strongly-typed SSE payload for task_chunk events,
// enabling zero-reflection JSON encoding and avoiding per-event map allocations.
type taskChunkPayload struct {
	TaskID    string `json:"taskId"`
	BotID     string `json:"botId"`
	Kind      string `json:"kind"`
	Chunk     string `json:"chunk"`
	Seq       int64  `json:"seq"`
	CreatedAt int64  `json:"createdAt"`
	StartedAt int64  `json:"startedAt"`
	DeviceID  string `json:"deviceId,omitempty"`
}

// taskToolUsePayload is the strongly-typed SSE payload for task_tool_use events,
// enabling zero-reflection JSON encoding and avoiding per-event map allocations.
type taskToolUsePayload struct {
	TaskID    string   `json:"taskId"`
	BotID     string   `json:"botId"`
	Kind      string   `json:"kind"`
	Tool      string   `json:"tool"`
	Seq       int64    `json:"seq"`
	CreatedAt int64    `json:"createdAt"`
	StartedAt int64    `json:"startedAt"`
	Tools     []string `json:"tools"`
	ToolCount int      `json:"toolCount"`
	DeviceID  string   `json:"deviceId,omitempty"`
}

func (h *Hub) newTaskLiveStreamer(task *state.BotTask, deviceID string) *taskLiveStreamer {
	var run *activeTaskRun
	if task != nil {
		run = h.lookupTaskRun(task.ID)
		run.clearLiveState()
	}
	s := &taskLiveStreamer{hub: h, run: run, deviceID: deviceID, startedAt: h.now().UnixMilli(), toolCounts: make(map[string]int), toolIndex: make(map[string]int), writerWake: make(chan struct{}, 1), writerDone: make(chan struct{})}
	if task != nil {
		s.taskID, s.botID, s.kind = task.ID, task.BotID, task.Kind
	}
	go s.writerLoop()
	return s
}
func (s *taskLiveStreamer) signalWriter() {
	select {
	case s.writerWake <- struct{}{}:
	default:
	}
}
func (s *taskLiveStreamer) writerLoop() {
	defer close(s.writerDone)
	for {
		s.mu.Lock()
		ops := s.ops
		s.ops = s.opsBuf[:0]
		s.opsBuf = nil
		closed := s.closed
		s.mu.Unlock()
		if len(ops) > 0 {
			s.persistAndBroadcastBatch(ops)
			clear(ops)
			s.mu.Lock()
			if cap(ops) <= 256 && cap(s.opsBuf) == 0 {
				s.opsBuf = ops[:0]
			}
			s.mu.Unlock()
			continue
		}
		if closed {
			return
		}
		<-s.writerWake
	}
}
func coalesceTaskStreamOps(ops []taskStreamOp) []taskStreamOp {
	if len(ops) <= 1 {
		return ops
	}
	needsMerge := false
	for i := 1; i < len(ops); i++ {
		if !ops[i].isTool && !ops[i-1].isTool {
			needsMerge = true
			break
		}
	}
	if !needsMerge {
		return ops
	}
	out := make([]taskStreamOp, 0, len(ops))
	for i := 0; i < len(ops); {
		if ops[i].isTool {
			out = append(out, ops[i])
			i++
			continue
		}
		j := i + 1
		totalLen := len(ops[i].chunk)
		for j < len(ops) && !ops[j].isTool {
			totalLen += len(ops[j].chunk)
			j++
		}
		if j == i+1 {
			out = append(out, ops[i])
			i = j
			continue
		}
		var sb strings.Builder
		sb.Grow(totalLen)
		for k := i; k < j; k++ {
			sb.WriteString(ops[k].chunk)
		}
		out = append(out, taskStreamOp{chunk: sb.String(), createdAt: ops[j-1].createdAt})
		i = j
	}
	return out
}
// taskEventToolPayload and taskEventChunkPayload avoid per-op map[string]any
// allocations when persisting streamed task events to the store.
type taskEventToolPayload struct {
	Tool       string `json:"tool"`
	TargetTool string `json:"targetTool,omitempty"`
	NodeID     string `json:"nodeId,omitempty"`
	ServerID   string `json:"serverId,omitempty"`
	IsError    bool   `json:"isError,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
	ErrorBrief string `json:"errorBrief,omitempty"`
}

// MCPToolTelemetry captures structured secondary tool metadata emitted by the
// slim/federated `call_tool` proxy so bot_task_events and messages.tools_json
// record the real invoked tool name and error status without breaking existing
// string-array UI consumers.
type MCPToolTelemetry struct {
	BotID      string
	TaskID     string
	Tool       string
	TargetTool string
	NodeID     string
	ServerID   string
	IsError    bool
	ErrorCode  string
	ErrorBrief string
}

// FormatCallToolTelemetryLabel returns the compact backward-compatible label
// appended to messages.tools_json for a proxied `call_tool` call.
func FormatCallToolTelemetryLabel(targetTool string, isError bool) string {
	t := normalizeHubToolName(targetTool)
	if t == "" {
		return ""
	}
	if isError {
		return "call_tool:" + t + " [err]"
	}
	return "call_tool:" + t
}

const maxLaneMCPToolTelemetry = 64

var mcpToolTelemetryDropped atomic.Uint64

// MCPToolTelemetryDroppedCount returns the total number of lane-level MCP tool
// telemetry labels dropped after hitting maxLaneMCPToolTelemetry.
func MCPToolTelemetryDroppedCount() uint64 {
	return mcpToolTelemetryDropped.Load()
}

func (h *Hub) RecordMCPToolTelemetry(ev MCPToolTelemetry) {
	if h == nil {
		return
	}
	target := normalizeHubToolName(ev.TargetTool)
	if target == "" {
		return
	}
	outerTool := normalizeHubToolName(ev.Tool)
	if outerTool == "" {
		outerTool = "call_tool"
	}
	brief := strings.Join(strings.Fields(strings.TrimSpace(ev.ErrorBrief)), " ")
	brief = truncateRunes(brief, 200)
	botID := strings.TrimSpace(ev.BotID)
	if taskID := strings.TrimSpace(ev.TaskID); taskID != "" && h.store != nil {
		task, found, err := h.store.GetBotTask(taskID)
		if err != nil {
			h.LogDiag("warn", "telemetry", "failed to verify task ownership for MCP tool telemetry", map[string]string{
				"taskId": taskID,
				"botId":  botID,
				"tool":   target,
				"error":  err.Error(),
			})
			return
		}
		if !found {
			h.LogDiag("warn", "telemetry", "dropping MCP tool telemetry for unknown task", map[string]string{
				"taskId": taskID,
				"botId":  botID,
				"tool":   target,
			})
			return
		}
		taskBotID := strings.TrimSpace(task.BotID)
		if botID != "" && taskBotID != "" && taskBotID != botID {
			h.LogDiag("warn", "telemetry", "dropping MCP tool telemetry with mismatched task bot owner", map[string]string{
				"taskId":    taskID,
				"botId":     botID,
				"taskBotId": taskBotID,
				"tool":      target,
			})
			return
		}
		eventBotID := botID
		if eventBotID == "" {
			eventBotID = taskBotID
		}
		payload := taskEventToolPayload{
			Tool:       outerTool,
			TargetTool: target,
			NodeID:     strings.TrimSpace(ev.NodeID),
			ServerID:   strings.TrimSpace(ev.ServerID),
			IsError:    ev.IsError,
			ErrorCode:  strings.TrimSpace(ev.ErrorCode),
			ErrorBrief: brief,
		}
		if _, err := h.store.AppendBotTaskEvent(taskID, eventBotID, state.TaskEventToolUse, payload); err != nil {
			h.LogDiag("warn", "telemetry", "failed to append MCP tool telemetry task event", map[string]string{
				"taskId": taskID,
				"botId":  eventBotID,
				"tool":   target,
				"error":  err.Error(),
			})
		}
		return
	}
	if botID == "" {
		return
	}
	label := FormatCallToolTelemetryLabel(target, ev.IsError)
	if label == "" {
		return
	}
	h.lanesMu.RLock()
	lane := h.lanes[botID]
	h.lanesMu.RUnlock()
	if lane == nil {
		return
	}
	lane.liveMu.Lock()
	if len(lane.mcpToolTelemetry) < maxLaneMCPToolTelemetry {
		lane.mcpToolTelemetry = append(lane.mcpToolTelemetry, label)
	} else {
		mcpToolTelemetryDropped.Add(1)
	}
	lane.liveMu.Unlock()
}

// mergeMCPToolTelemetry folds lane-level MCP sub-tool labels into the
// formatted tools list (messages.tools_json) without inflating observedToolCalls.
// Each proxied MCP call already fires an outer harness OnToolUse("call_tool")
// event counted in totalToolCalls; mcpToolTelemetry labels are supplementary
// metadata for that call, so counting them again would double-count tool calls.
func mergeMCPToolTelemetry(toolOrder []string, toolCounts map[string]int, mcpTel []string, totalToolCalls int) ([]string, int) {
	for _, label := range mcpTel {
		if toolCounts[label] == 0 {
			toolOrder = append(toolOrder, label)
		}
		toolCounts[label]++
	}
	return formatToolCounts(toolOrder, toolCounts), totalToolCalls
}

type taskEventChunkPayload struct {
	Chunk string `json:"chunk"`
}

func (s *taskLiveStreamer) persistAndBroadcastBatch(ops []taskStreamOp) {
	merged := coalesceTaskStreamOps(ops)
	if len(merged) == 0 {
		return
	}
	var persisted []state.BotTaskEvent
	if s.hub != nil && s.hub.store != nil {
		var stackInputs [8]state.BotTaskEventInput
		var inputs []state.BotTaskEventInput
		if len(merged) <= len(stackInputs) {
			inputs = stackInputs[:0]
		} else {
			inputs = make([]state.BotTaskEventInput, 0, len(merged))
		}
		for _, op := range merged {
			if op.isTool {
				inputs = append(inputs, state.BotTaskEventInput{TaskID: s.taskID, BotID: s.botID, EventType: state.TaskEventToolUse, Payload: taskEventToolPayload{Tool: op.toolName}})
			} else {
				inputs = append(inputs, state.BotTaskEventInput{TaskID: s.taskID, BotID: s.botID, EventType: state.TaskEventChunk, Payload: taskEventChunkPayload{Chunk: op.chunk}})
			}
		}
		if evs, err := s.hub.store.AppendBotTaskEventsBatch(inputs); err == nil {
			persisted = evs
		}
	}
	for i, op := range merged {
		var seq int64
		if i < len(persisted) && persisted[i].Seq > 0 {
			seq = persisted[i].Seq
		} else {
			s.fallbackSeq++
			seq = s.fallbackSeq
		}
		if op.isTool {
			s.hub.broadcast(Event{Type: "task_tool_use", BotID: s.botID, Payload: taskToolUsePayload{
				TaskID:    s.taskID,
				BotID:     s.botID,
				Kind:      s.kind,
				Tool:      op.toolName,
				Seq:       seq,
				CreatedAt: op.createdAt,
				StartedAt: s.startedAt,
				Tools:     op.tools,
				ToolCount: op.toolCount,
				DeviceID:  s.deviceID,
			}})
		} else {
			s.hub.broadcast(Event{Type: "task_chunk", BotID: s.botID, Payload: taskChunkPayload{
				TaskID:    s.taskID,
				BotID:     s.botID,
				Kind:      s.kind,
				Chunk:     op.chunk,
				Seq:       seq,
				CreatedAt: op.createdAt,
				StartedAt: s.startedAt,
				DeviceID:  s.deviceID,
			}})
		}
	}
}
func (s *taskLiveStreamer) appendVisibleChunkLocked(chunk string) {
	if chunk == "" {
		return
	}
	curLen := s.liveTextLen
	if curLen == 0 {
		curLen = s.liveTextBuf.Len()
	}
	if rem := liveTextMaxBytes - curLen; rem > 0 {
		if s.run != nil {
			if written, last := s.run.appendLiveText(chunk, liveTextMaxBytes); written > 0 {
				s.liveTextLen = curLen + written
				s.liveTextLastByte = last
			}
		} else {
			toWrite := chunk
			if len(toWrite) > rem {
				toWrite = truncateUTF8(toWrite, rem)
			}
			if toWrite != "" {
				if s.liveTextBuf.Cap() == 0 {
					s.liveTextBuf.Grow(min(liveTextMaxBytes, max(liveTextInitialCap, len(toWrite))))
				}
				s.liveTextBuf.WriteString(toWrite)
				s.liveTextLen = s.liveTextBuf.Len()
				s.liveTextLastByte = toWrite[len(toWrite)-1]
			}
		}
	}
	if cap(s.pending) == 0 {
		s.pending = make([]byte, 0, max(liveChunkFlushBytes, len(chunk)))
	}
	s.pending = append(s.pending, chunk...)
}
func (s *taskLiveStreamer) AppendText(chunk string) {
	if s == nil || chunk == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.needNewline {
		s.needNewline = false
		hasText := s.liveTextLen > 0 || s.liveTextBuf.Len() > 0
		lastIsNL := s.liveTextLen > 0 && s.liveTextLastByte == '\n'
		if !lastIsNL && s.liveTextLen == 0 && s.liveTextBuf.Len() > 0 {
			cur := s.liveTextBuf.String()
			lastIsNL = strings.HasSuffix(cur, "\n")
		}
		zzSet(hasText && !lastIsNL && !strings.HasPrefix(chunk, "\n"), &chunk, "\n"+chunk)
	}
	visible := s.noReplyFilter.Filter(chunk)
	if visible == "" {
		s.mu.Unlock()
		return
	}
	s.appendVisibleChunkLocked(visible)
	now := time.Now()
	leadingReady := s.timer == nil && (s.lastFlush.IsZero() || now.Sub(s.lastFlush) >= liveChunkFlushDelay)
	if len(s.pending) >= liveChunkFlushBytes || leadingReady {
		s.flushLocked()
	} else if s.timer == nil {
		wait := liveChunkFlushDelay - now.Sub(s.lastFlush)
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		s.timer = time.AfterFunc(wait, s.Flush)
	}
	s.mu.Unlock()
	if s.hub != nil && s.taskID != "" {
		s.hub.recordTaskProgress(s.taskID, "")
	}
}
func (s *taskLiveStreamer) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.flushLocked()
	}
	s.mu.Unlock()
}
func (s *taskLiveStreamer) flushLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if len(s.pending) == 0 {
		return
	}
	chunk := string(s.pending)
	if cap(s.pending) <= 4096 {
		s.pending = s.pending[:0]
	} else {
		s.pending = nil
	}
	s.lastFlush = time.Now()
	s.ops = append(s.ops, taskStreamOp{chunk: chunk, createdAt: s.hub.now().UnixMilli()})
	s.signalWriter()
}
func (s *taskLiveStreamer) RecordTool(toolName string) {
	if s == nil || toolName == "" {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if held := s.noReplyFilter.FlushNonMarker(); held != "" {
		s.appendVisibleChunkLocked(held)
	}
	s.noReplyFilter.Reset()
	s.flushLocked()
	if s.toolIndex == nil {
		s.toolIndex = make(map[string]int, len(s.toolOrder)+1)
		for i, name := range s.toolOrder {
			s.toolIndex[name] = i
		}
	}
	if idx, seen := s.toolIndex[toolName]; !seen {
		s.toolIndex[toolName] = len(s.toolOrder)
		s.toolOrder = append(s.toolOrder, toolName)
		s.toolCounts[toolName] = 1
		s.formattedTools = append(s.formattedTools, toolName)
	} else {
		cnt := s.toolCounts[toolName] + 1
		s.toolCounts[toolName] = cnt
		s.formattedTools[idx] = toolName + "×" + strconv.Itoa(cnt)
	}
	s.toolTotal++
	if s.liveTextLen > 0 || s.liveTextBuf.Len() > 0 {
		s.needNewline = true
	}
	if s.run != nil {
		if s.liveTextLen == 0 && s.liveTextBuf.Len() > 0 {
			s.run.setLiveState(s.liveTextBuf.String(), s.formattedTools)
		} else {
			s.run.setLiveTools(s.formattedTools)
		}
	}
	s.ops = append(s.ops, taskStreamOp{isTool: true, toolName: toolName, tools: append([]string(nil), s.formattedTools...), toolCount: s.toolTotal, createdAt: s.hub.now().UnixMilli()})
	s.signalWriter()
	s.mu.Unlock()
	if s.hub != nil && s.taskID != "" {
		s.hub.recordTaskProgress(s.taskID, toolName)
	}
}
func (s *taskLiveStreamer) Close() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		if held := s.noReplyFilter.FlushNonMarker(); held != "" {
			s.appendVisibleChunkLocked(held)
		}
		s.flushLocked()
		s.closed = true
		s.signalWriter()
	}
	tools := append([]string(nil), s.formattedTools...)
	s.mu.Unlock()
	<-s.writerDone
	if s.run != nil {
		s.run.clearLiveState()
	}
	return tools
}
