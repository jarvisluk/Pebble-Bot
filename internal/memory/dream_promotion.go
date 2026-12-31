package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const DreamBotPromoteMinSessions, DreamGlobalPromoteMinBots, DreamGlobalPromoteMinSessions, DreamGlobalPromoteMinDays, DreamCandidateExpireDays, DreamEpisodeDecayDays, DreamArchivedPruneDays, DreamDailyRetainDays, DreamDiaryRetainDays, DreamMaxCandidatesPerScope, DreamMaxActivePerBot, DreamMaxActiveGlobal = 2, 2, 3, 2, 30, 45, 90, 60, 30, 50, 120, 80
const DreamReinforceConfidenceStep, DreamMaxConfidence, DreamMaxEvidenceEntries, DreamGlobalAutoActiveConfidence = 0.15, 0.95, 20, 0.85

type DreamApplyContext struct {
	SourceBotID             string
	SourceProjectID         string
	SessionIDs              []string
	PrivateSessions         bool
	DeferIndexRewrite       bool
	DeferGlobalIndexRewrite bool
}
type dreamGlobalEntry struct {
	id           string
	title        string
	normTitle    string
	normText     string
	normFull     string
	fullFeatures map[string]struct{}
	textFeatures map[string]struct{}
}
type dreamDedupIndex struct {
	activeFPs                       map[string]bool
	candidateByFP, candidateByTitle map[string]string
	ambiguousTitles                 map[string]bool
	globalActive                    []dreamGlobalEntry
}
type dreamDocAccess struct {
	count      int
	lastAccess time.Time
}

func dedupeTrimmed(in []string, limit int) []string {
	if len(in) == 0 {
		return nil
	}
	if len(in) <= 8 {
		var out []string
		for _, raw := range in {
			v := strings.TrimSpace(raw)
			if v == "" {
				continue
			}
			dup := false
			for _, prev := range out {
				if prev == v {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			if out == nil {
				out = make([]string, 0, len(in))
			}
			out = append(out, v)
		}
		if limit > 0 && len(out) > limit {
			out = out[len(out)-limit:]
		}
		return out
	}
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v], out = true, append(out, v)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
func mergeUniqueStrings(base, extra []string, limit int) ([]string, bool) {
	seen, out := make(map[string]bool, len(base)+len(extra)), make([]string, 0, len(base)+len(extra))
	for _, raw := range base {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v], out = true, append(out, v)
	}
	added := false
	for _, raw := range extra {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v], out, added = true, append(out, v), true
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, added
}
func isGlobalAutoPromotableKind(kind string) bool {
	switch NormalizeKind(kind) {
	case KindEpisode:
		return false
	default:
		return true
	}
}
func isAutoNotifiableGlobalKind(kind string) bool {
	switch NormalizeKind(kind) {
	case KindRule, KindLesson:
		return true
	default:
		return false
	}
}
func dreamNewItemStatus(scope, kind string, confidence float64, explicit bool) string {
	normKind := NormalizeKind(kind)
	if scope == ScopeGlobal {
		if !isGlobalAutoPromotableKind(normKind) {
			return StatusCandidate
		}
		if explicit && (confidence <= 0 || confidence >= 0.6) {
			return StatusActive
		}
		if (normKind == KindRule || normKind == KindLesson) && confidence >= DreamGlobalAutoActiveConfidence {
			return StatusActive
		}
		return StatusCandidate
	}
	if scope == ScopeProject && (normKind == KindRule || normKind == KindLesson) {
		return StatusActive
	}
	if explicit {
		return StatusActive
	}
	return zzPick(confidence > 0 && confidence < 0.6, StatusCandidate, StatusActive)
}
func isTrustedGlobalAuthor(author string) bool {
	return strings.EqualFold(strings.TrimSpace(author), AuthorUser)
}
func isUntrustedGlobalOrigin(fm Frontmatter) bool {
	switch strings.ToLower(strings.TrimSpace(fm.SourceAuthor)) {
	case AuthorImport, AuthorMagpieImport, "external", "untrusted":
		return true
	}
	for _, tag := range fm.Tags {
		switch strings.ToLower(strings.TrimSpace(tag)) {
		case "untrusted", "external", "external-input":
			return true
		}
	}
	return false
}
func canReinforceGlobalCandidate(fm Frontmatter, sourceBotID string) bool {
	if fm.Scope != ScopeGlobal {
		return true
	}
	if isUntrustedGlobalOrigin(fm) {
		return false
	}
	if isTrustedGlobalAuthor(fm.SourceAuthor) {
		return true
	}
	sourceBotID = strings.TrimSpace(sourceBotID)
	bots := dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries)
	if sourceBotID != "" && len(bots) > 0 {
		for _, b := range bots {
			if b == sourceBotID {
				return true
			}
		}
		return false
	}
	return true
}
func GlobalCandidateVisibleToBotDream(it Item, botID string) bool {
	if it.Scope != ScopeGlobal {
		return true
	}
	return canReinforceGlobalCandidate(Frontmatter{
		Scope:        it.Scope,
		SourceAuthor: it.SourceAuthor,
		Tags:         it.Tags,
		EvidenceBots: it.EvidenceBots,
	}, botID)
}

// FilterGlobalCandidatesForBotDream loads each global candidate's frontmatter
// so EvidenceBots/Tags/SourceAuthor are verified even when Search omits them.
func (s *Store) FilterGlobalCandidatesForBotDream(ctx context.Context, items []Item, botID string) []Item {
	if len(items) == 0 {
		return nil
	}
	out := make([]Item, 0, len(items))
	for _, it := range items {
		if it.Scope != ScopeGlobal {
			out = append(out, it)
			continue
		}
		if s != nil {
			if _, _, fm, _, err := s.loadItemByID(ctx, it.ID); err == nil {
				if canReinforceGlobalCandidate(fm, botID) {
					out = append(out, it)
				}
				continue
			}
		}
		if GlobalCandidateVisibleToBotDream(it, botID) {
			out = append(out, it)
		}
	}
	return out
}
func shouldAutoPromoteCandidate(fm Frontmatter) (bool, string) {
	if NormalizeStatus(fm.Status) != StatusCandidate {
		return false, ""
	}
	if fm.Scope == ScopeGlobal {
		if !isGlobalAutoPromotableKind(fm.Kind) {
			return false, ""
		}
		if isUntrustedGlobalOrigin(fm) {
			return false, ""
		}
		trusted := isTrustedGlobalAuthor(fm.SourceAuthor)
		singleOrigin := len(dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries)) <= 1
		if fm.Explicit && (trusted || singleOrigin) {
			return true, "explicit global memory"
		}
		if (NormalizeKind(fm.Kind) == KindRule || NormalizeKind(fm.Kind) == KindLesson) && (trusted || singleOrigin) && fm.Confidence >= DreamGlobalAutoActiveConfidence {
			return true, "high-confidence global rule/lesson"
		}
		// Require same-bot or user-verified origin; never auto-promote across different bots.
		if (trusted || singleOrigin) && len(dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries)) >= DreamGlobalPromoteMinSessions && len(dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries)) >= DreamGlobalPromoteMinDays {
			return true, "reinforced across sessions and days"
		}
		return false, ""
	}
	if fm.Explicit {
		return true, "explicit confirmation"
	}
	if len(dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries)) >= DreamBotPromoteMinSessions {
		return true, "reinforced across sessions"
	}
	if fm.EvidenceCount >= DreamBotPromoteMinSessions && len(dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries)) >= DreamBotPromoteMinSessions {
		return true, "reinforced across days"
	}
	return false, ""
}
func candidateTitleKey(scope, botID, title string) string {
	norm := lowerTrimmedASCIIKey(collapseWhitespace(title))
	runes := 0
	for range norm {
		runes++
		if runes >= 6 {
			break
		}
	}
	if runes < 6 {
		return ""
	}
	return lowerTrimmedASCIIKey(scope) + "|" + lowerTrimmedASCIIKey(botID) + "|" + norm
}
func dedupEffectiveWeight(norm string) int {
	w := 0
	for _, r := range norm {
		if r == ' ' {
			continue
		}
		if r < 0x80 {
			w++
		} else {
			w += 2
		}
	}
	return w
}
func extractDedupFeatures(norm string) map[string]struct{} {
	if norm == "" {
		return nil
	}
	feats := make(map[string]struct{}, 16)
	runes := []rune(norm)
	for i := 0; i < len(runes); {
		r := runes[i]
		if r == ' ' {
			i++
			continue
		}
		if r < 0x80 {
			start := i
			for i < len(runes) && runes[i] != ' ' && runes[i] < 0x80 {
				i++
			}
			if i-start >= 2 {
				feats[string(runes[start:i])] = struct{}{}
			}
			continue
		}
		start := i
		for i < len(runes) && runes[i] != ' ' && runes[i] >= 0x80 {
			i++
		}
		seg := runes[start:i]
		if len(seg) == 1 {
			feats[string(seg)] = struct{}{}
		} else {
			for j := 0; j+1 < len(seg); j++ {
				feats[string(seg[j:j+2])] = struct{}{}
			}
		}
	}
	return feats
}
func isHighOverlapFeatures(a, b map[string]struct{}, minJaccard, minOverlap, minOverlapJaccard float64, minFeat int) bool {
	minLen := min(len(a), len(b))
	if minLen < minFeat {
		return false
	}
	small, large := a, b
	if len(small) > len(large) {
		small, large = large, small
	}
	inter := 0
	for k := range small {
		if _, ok := large[k]; ok {
			inter++
		}
	}
	if inter == 0 {
		return false
	}
	union := len(a) + len(b) - inter
	jaccard := float64(inter) / float64(union)
	if jaccard >= minJaccard {
		return true
	}
	overlap := float64(inter) / float64(minLen)
	return minLen >= minFeat+1 && overlap >= minOverlap && jaccard >= minOverlapJaccard
}
func newDreamGlobalEntry(id, title, text string) dreamGlobalEntry {
	normTitle := normalizeForFingerprint(title)
	normText := normalizeForFingerprint(text)
	normFull := normalizeForFingerprint(title + " " + text)
	return dreamGlobalEntry{
		id:           id,
		title:        title,
		normTitle:    normTitle,
		normText:     normText,
		normFull:     normFull,
		fullFeatures: extractDedupFeatures(normFull),
		textFeatures: extractDedupFeatures(normText),
	}
}
func (idx *dreamDedupIndex) matchGlobalActive(title, text string) (string, string) {
	if idx == nil || len(idx.globalActive) == 0 {
		return "", ""
	}
	normTitle := normalizeForFingerprint(title)
	normText := normalizeForFingerprint(text)
	normFull := normalizeForFingerprint(title + " " + text)
	if normFull == "" {
		return "", ""
	}
	titleW := dedupEffectiveWeight(normTitle)
	textW := dedupEffectiveWeight(normText)
	fullFeats := extractDedupFeatures(normFull)
	textFeats := extractDedupFeatures(normText)
	for _, g := range idx.globalActive {
		if normFull == g.normFull {
			return g.id, g.title
		}
		if textW >= 8 && normText == g.normText {
			return g.id, g.title
		}
		if titleW >= 8 && normTitle == g.normTitle {
			return g.id, g.title
		}
		gTextW := dedupEffectiveWeight(g.normText)
		if gTextW >= 16 && (strings.Contains(normFull, g.normText) || strings.Contains(normText, g.normText)) {
			return g.id, g.title
		}
		if textW >= 16 && (strings.Contains(g.normFull, normText) || strings.Contains(g.normText, normText)) {
			return g.id, g.title
		}
		if isHighOverlapFeatures(fullFeats, g.fullFeatures, 0.50, 0.75, 0.35, 4) {
			return g.id, g.title
		}
		if isHighOverlapFeatures(textFeats, g.textFeatures, 0.55, 0.80, 0.40, 4) {
			return g.id, g.title
		}
	}
	return "", ""
}
func (s *Store) loadDreamDedupIndex(ctx context.Context) *dreamDedupIndex {
	idx := &dreamDedupIndex{activeFPs: map[string]bool{}, candidateByFP: map[string]string{}, candidateByTitle: map[string]string{}, ambiguousTitles: map[string]bool{}}
	rdb := s.readerDB()
	if rdb == nil {
		return idx
	}
	rows, err := rdb.QueryContext(ctx, `
		SELECT doc_id, scope, bot_id, project_id, status, title, body
		FROM memory_docs
		WHERE doc_type = ? AND status IN (?, ?)
	`, DocTypeItem, StatusActive, StatusCandidate)
	if err != nil {
		return idx
	}
	defer rows.Close()
	for rows.Next() {
		var id, sc, bid, projID, st, title, body string
		if rows.Scan(&id, &sc, &bid, &projID, &st, &title, &body) != nil {
			continue
		}
		ownerID := bid
		if sc == ScopeProject {
			ownerID = projID
		}
		fp := Fingerprint(sc, ownerID, title, body)
		if st == StatusActive {
			idx.activeFPs[fp] = true
			if sc == ScopeGlobal {
				idx.globalActive = append(idx.globalActive, newDreamGlobalEntry(id, title, body))
			}
			continue
		}
		idx.candidateByFP[fp] = id
		if tk := candidateTitleKey(sc, ownerID, title); tk != "" {
			if prev, exists := idx.candidateByTitle[tk]; exists && prev != id {
				delete(idx.candidateByTitle, tk)
				idx.ambiguousTitles[tk] = true
			} else if !idx.ambiguousTitles[tk] {
				idx.candidateByTitle[tk] = id
			}
		}
	}
	return idx
}
func (idx *dreamDedupIndex) lookupCandidate(scope, botID, title, text string) string {
	if idx == nil {
		return ""
	}
	fp := Fingerprint(scope, botID, title, text)
	if id := idx.candidateByFP[fp]; id != "" {
		return id
	}
	if tk := candidateTitleKey(scope, botID, title); tk != "" && !idx.ambiguousTitles[tk] {
		return idx.candidateByTitle[tk]
	}
	return ""
}
func (idx *dreamDedupIndex) recordAdded(id, scope, botID, status, title, text string) {
	if idx == nil {
		return
	}
	fp := Fingerprint(scope, botID, title, text)
	if status == StatusActive {
		idx.activeFPs[fp] = true
		delete(idx.candidateByFP, fp)
		if scope == ScopeGlobal {
			idx.globalActive = append(idx.globalActive, newDreamGlobalEntry(id, title, text))
		}
		return
	}
	idx.candidateByFP[fp] = id
	if tk := candidateTitleKey(scope, botID, title); tk != "" && !idx.ambiguousTitles[tk] {
		idx.candidateByTitle[tk] = id
	}
}
func (s *Store) reinforceOrPromoteCandidate(ctx context.Context, candidateID string, op DreamOp, applyCtx DreamApplyContext, now time.Time) (promoted bool, reinforced bool, reason string, updatedFM Frontmatter, err error) {
	absPath, _, fm, body, loadErr := s.loadItemByID(ctx, candidateID)
	if loadErr != nil {
		return false, false, "", Frontmatter{}, loadErr
	}
	ownerID := fm.BotID
	if fm.Scope == ScopeProject {
		ownerID = fm.ProjectID
	}
	if NormalizeStatus(fm.Status) != StatusCandidate || s.IsDismissed(ctx, fm.Scope, ownerID, fm.Title, body) {
		return false, false, "", fm, nil
	}
	if !canReinforceGlobalCandidate(fm, applyCtx.SourceBotID) {
		return false, false, "blocked cross-bot or untrusted global candidate promotion", fm, nil
	}
	var botExtra []string
	if b := strings.TrimSpace(applyCtx.SourceBotID); b != "" {
		botExtra = []string{b}
	}
	sessExtra, dateStr := dedupeTrimmed(applyCtx.SessionIDs, DreamMaxEvidenceEntries), now.UTC().Format("2006-01-02")
	nextBots, botAdded := mergeUniqueStrings(fm.EvidenceBots, botExtra, DreamMaxEvidenceEntries)
	nextSessions, sessAdded := mergeUniqueStrings(fm.EvidenceSessions, sessExtra, DreamMaxEvidenceEntries)
	nextDates, dateAdded := mergeUniqueStrings(fm.EvidenceDates, []string{dateStr}, DreamMaxEvidenceEntries)
	if explicitAdded := op.Explicit && !fm.Explicit; !botAdded && !sessAdded && !dateAdded && !explicitAdded {
		return false, false, "", fm, nil
	}
	fm.EvidenceBots = nextBots
	fm.EvidenceSessions = nextSessions
	fm.EvidenceDates = nextDates
	fm.EvidenceCount = max(fm.EvidenceCount, 1)
	fm.EvidenceCount++
	zzSet(len(nextSessions) > fm.EvidenceCount, &fm.EvidenceCount, len(nextSessions))
	zzSet(len(nextBots) > fm.EvidenceCount, &fm.EvidenceCount, len(nextBots))
	if op.Explicit {
		fm.Explicit = true
	}
	conf := fm.Confidence
	zzSet(conf <= 0, &conf, DefaultConfidence)
	zzSet(op.Confidence > conf, &conf, op.Confidence)
	conf += DreamReinforceConfidenceStep
	conf = min(conf, DreamMaxConfidence)
	if fm.Confidence = conf; fm.Why == "" {
		fm.Why = strings.TrimSpace(firstNonEmpty(op.Why, op.Reason))
	}
	if len(op.Tags) > 0 {
		fm.Tags = mergeTags(fm.Tags, op.Tags)
	}
	nowISO := now.UTC().Format(time.RFC3339)
	fm.LastConfirmedAt, fm.UpdatedAt = nowISO, nowISO
	if ok, whyPromote := shouldAutoPromoteCandidate(fm); ok {
		fm.Status, promoted, reason = StatusActive, true, whyPromote
	} else {
		reinforced = true
	}
	if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, body)); err != nil {
		return false, false, "", fm, err
	}
	return promoted, reinforced, reason, fm, nil
}
func parseMemoryTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
func itemLastActivity(fm Frontmatter) time.Time {
	var latest time.Time
	for _, raw := range []string{fm.LastConfirmedAt, fm.UpdatedAt, fm.CreatedAt} {
		if t := parseMemoryTimestamp(raw); t.After(latest) {
			latest = t
		}
	}
	return latest
}
func kindRetentionRank(kind string) int {
	switch NormalizeKind(kind) {
	case KindRule:
		return 9
	case KindLesson:
		return 8
	case KindPreference:
		return 7
	case KindProfile:
		return 6
	case KindDecision:
		return 5
	case KindProcedure:
		return 4
	case KindFact:
		return 3
	case KindReference:
		return 2
	default:
		return 1
	}
}
func (s *Store) loadDocAccessStats(ctx context.Context, ids []string) map[string]dreamDocAccess {
	out := make(map[string]dreamDocAccess, len(ids))
	if s.readerDB() == nil || len(ids) == 0 {
		return out
	}
	placeholders, args := make([]string, len(ids)), make([]any, len(ids))
	for i, id := range ids {
		placeholders[i], args[i] = "?", id
	}
	rows, err := s.readerDB().QueryContext(ctx, `SELECT doc_id, access_count, last_accessed_at FROM memory_stats WHERE doc_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, lastRaw string
		var cnt int
		if rows.Scan(&id, &cnt, &lastRaw) == nil {
			out[id] = dreamDocAccess{count: cnt, lastAccess: parseMemoryTimestamp(lastRaw)}
		}
	}
	return out
}
type scopeItemMeta struct {
	id              string
	status          string
	path            string
	kind            string
	title           string
	pin             bool
	confidence      float64
	evidenceCount   int
	lastConfirmedAt string
	validUntil      string
	createdAt       string
	updatedAt       string
	metaV           int
}

func itemMetaLastActivity(m scopeItemMeta) time.Time {
	var latest time.Time
	for _, raw := range []string{m.lastConfirmedAt, m.updatedAt, m.createdAt} {
		if t := parseMemoryTimestamp(raw); t.After(latest) {
			latest = t
		}
	}
	return latest
}

func (s *Store) listScopeItemMetaByStatuses(ctx context.Context, scope, botID string, statuses []string) []scopeItemMeta {
	if s.readerDB() == nil || len(statuses) == 0 {
		return nil
	}
	stPH, args := make([]string, len(statuses)), []any{DocTypeItem, scope}
	for i, st := range statuses {
		stPH[i], args = "?", append(args, st)
	}
	where := "doc_type = ? AND scope = ? AND status IN (" + strings.Join(stPH, ",") + ")"
	switch scope {
	case ScopeBot:
		where += " AND bot_id = ?"
		args = append(args, botID)
	case ScopeProject:
		where += " AND project_id = ?"
		args = append(args, botID)
	}
	rows, err := s.readerDB().QueryContext(ctx, `SELECT doc_id, status, path, kind, title, pin, confidence, evidence_count, last_confirmed_at, valid_until, created_at, updated_at, meta_v FROM memory_docs WHERE `+where, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var items []scopeItemMeta
	for rows.Next() {
		var r scopeItemMeta
		var pinInt int
		if rows.Scan(&r.id, &r.status, &r.path, &r.kind, &r.title, &pinInt, &r.confidence, &r.evidenceCount, &r.lastConfirmedAt, &r.validUntil, &r.createdAt, &r.updatedAt, &r.metaV) == nil && r.id != "" && r.path != "" {
			r.pin = pinInt != 0
			items = append(items, r)
		}
	}
	return items
}

func (s *Store) resolveScopeItemMeta(ref scopeItemMeta) (scopeItemMeta, bool) {
	if ref.metaV >= memoryDocMetaVersion {
		return ref, true
	}
	_, _, fm, _, err := s.loadItemByKnownPath(ref.path, ref.id)
	if err != nil {
		return scopeItemMeta{}, false
	}
	ref.status = NormalizeStatus(fm.Status)
	ref.kind = NormalizeKind(fm.Kind)
	ref.title = fm.Title
	ref.pin = fm.Pin
	ref.confidence = fm.Confidence
	ref.evidenceCount = fm.EvidenceCount
	ref.lastConfirmedAt = strings.TrimSpace(fm.LastConfirmedAt)
	ref.validUntil = strings.TrimSpace(fm.ValidUntil)
	ref.createdAt = fm.CreatedAt
	ref.updatedAt = fm.UpdatedAt
	return ref, true
}

func (s *Store) maintainScopeHygiene(ctx context.Context, scope, botID string, now time.Time, res *DreamApplyResult, diaryOps *[]string) (activeChanged bool) {
	if s.readerDB() != nil {
		_ = s.ensureSynced(ctx)
	}
	allItems := s.listScopeItemMetaByStatuses(ctx, scope, botID, []string{StatusCandidate, StatusActive, StatusArchived, StatusSuperseded})
	var candItems, activeItems, staleItems []scopeItemMeta
	var activeIDs []string
	for _, r := range allItems {
		switch r.status {
		case StatusCandidate:
			candItems = append(candItems, r)
		case StatusActive:
			activeItems = append(activeItems, r)
			activeIDs = append(activeIDs, r.id)
		case StatusArchived, StatusSuperseded:
			staleItems = append(staleItems, r)
		}
	}
	expireCutoff := now.Add(-time.Duration(DreamCandidateExpireDays) * 24 * time.Hour)
	type candEntry struct {
		meta         scopeItemMeta
		lastActivity time.Time
	}
	var remainingCands []candEntry
	for _, ref := range candItems {
		meta, ok := s.resolveScopeItemMeta(ref)
		if !ok || meta.pin || NormalizeStatus(meta.status) != StatusCandidate {
			continue
		}
		lastAct := itemMetaLastActivity(meta)
		if !lastAct.IsZero() && lastAct.Before(expireCutoff) {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(meta.path, meta.id); err == nil && !fm.Pin && NormalizeStatus(fm.Status) == StatusCandidate {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: "expired unconfirmed candidate"}); fErr == nil {
					res.Expired++
					*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (%s/%s): %s", meta.id, scope, fm.Kind, fm.Title))
				}
			}
			continue
		}
		remainingCands = append(remainingCands, candEntry{meta: meta, lastActivity: lastAct})
	}
	if len(remainingCands) > DreamMaxCandidatesPerScope {
		sort.Slice(remainingCands, func(i, j int) bool {
			if remainingCands[i].meta.evidenceCount != remainingCands[j].meta.evidenceCount {
				return remainingCands[i].meta.evidenceCount > remainingCands[j].meta.evidenceCount
			}
			if remainingCands[i].meta.confidence != remainingCands[j].meta.confidence {
				return remainingCands[i].meta.confidence > remainingCands[j].meta.confidence
			}
			if !remainingCands[i].lastActivity.Equal(remainingCands[j].lastActivity) {
				return remainingCands[i].lastActivity.After(remainingCands[j].lastActivity)
			}
			return remainingCands[i].meta.id < remainingCands[j].meta.id
		})
		for _, c := range remainingCands[DreamMaxCandidatesPerScope:] {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(c.meta.path, c.meta.id); err == nil && !fm.Pin && NormalizeStatus(fm.Status) == StatusCandidate {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: "candidate queue cap exceeded"}); fErr == nil {
					res.Expired++
					*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (cap, %s/%s): %s", c.meta.id, scope, fm.Kind, fm.Title))
				}
			}
		}
	}
	accessMap, episodeCutoff := s.loadDocAccessStats(ctx, activeIDs), now.Add(-time.Duration(DreamEpisodeDecayDays)*24*time.Hour)
	type activeEntry struct {
		meta    scopeItemMeta
		access  int
		recency time.Time
	}
	var unpinnedActive []activeEntry
	for _, ref := range activeItems {
		meta, ok := s.resolveScopeItemMeta(ref)
		if !ok || meta.pin || NormalizeStatus(meta.status) != StatusActive {
			continue
		}
		if vu := parseMemoryTimestamp(meta.validUntil); !vu.IsZero() && vu.Before(now) {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(meta.path, meta.id); err == nil && !fm.Pin && NormalizeStatus(fm.Status) == StatusActive {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: "validUntil expired"}); fErr == nil {
					res.Expired++
					activeChanged = true
					*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (validUntil, %s/%s): %s", meta.id, scope, fm.Kind, fm.Title))
				}
			}
			continue
		}
		recency, stat := itemMetaLastActivity(meta), accessMap[meta.id]
		if stat.lastAccess.After(recency) {
			recency = stat.lastAccess
		}
		if NormalizeKind(meta.kind) == KindEpisode && !recency.IsZero() && recency.Before(episodeCutoff) {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(meta.path, meta.id); err == nil && !fm.Pin && NormalizeStatus(fm.Status) == StatusActive {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: "stale episode decayed"}); fErr == nil {
					res.Expired++
					activeChanged = true
					*diaryOps = append(*diaryOps, fmt.Sprintf("- DECAY `%s` (%s/episode): %s", meta.id, scope, fm.Title))
				}
			}
			continue
		}
		unpinnedActive = append(unpinnedActive, activeEntry{meta: meta, access: stat.count, recency: recency})
	}
	if maxActive := zzPick(scope == ScopeGlobal, DreamMaxActiveGlobal, DreamMaxActivePerBot); len(unpinnedActive) > maxActive {
		sort.Slice(unpinnedActive, func(i, j int) bool {
			if ri, rj := kindRetentionRank(unpinnedActive[i].meta.kind), kindRetentionRank(unpinnedActive[j].meta.kind); ri != rj {
				return ri > rj
			}
			if unpinnedActive[i].access != unpinnedActive[j].access {
				return unpinnedActive[i].access > unpinnedActive[j].access
			}
			if unpinnedActive[i].meta.evidenceCount != unpinnedActive[j].meta.evidenceCount {
				return unpinnedActive[i].meta.evidenceCount > unpinnedActive[j].meta.evidenceCount
			}
			if !unpinnedActive[i].recency.Equal(unpinnedActive[j].recency) {
				return unpinnedActive[i].recency.After(unpinnedActive[j].recency)
			}
			return unpinnedActive[i].meta.id < unpinnedActive[j].meta.id
		})
		for _, ev := range unpinnedActive[maxActive:] {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(ev.meta.path, ev.meta.id); err == nil && !fm.Pin && NormalizeStatus(fm.Status) == StatusActive {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: "active memory cap reached"}); fErr == nil {
					res.Expired++
					activeChanged = true
					*diaryOps = append(*diaryOps, fmt.Sprintf("- EVICT `%s` (cap, %s/%s): %s", ev.meta.id, scope, fm.Kind, fm.Title))
				}
			}
		}
	}
	pruneCutoff := now.Add(-time.Duration(DreamArchivedPruneDays) * 24 * time.Hour)
	for _, ref := range staleItems {
		meta, ok := s.resolveScopeItemMeta(ref)
		if !ok || meta.pin {
			continue
		}
		if lastAct := itemMetaLastActivity(meta); !lastAct.IsZero() && lastAct.Before(pruneCutoff) {
			if absPath, relPath, fm, body, err := s.loadItemByKnownPath(meta.path, meta.id); err == nil && !fm.Pin {
				if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{HardDelete: true}); fErr == nil {
					res.Pruned++
				}
			}
		}
	}
	res.Pruned += s.pruneOldDatedFiles(ctx, scope, botID, "daily", DreamDailyRetainDays, now)
	res.Pruned += s.pruneOldDatedFiles(ctx, scope, botID, "dreams", DreamDiaryRetainDays, now)
	return activeChanged
}
func (s *Store) pruneOldDatedFiles(ctx context.Context, scope, botID, subdir string, retainDays int, now time.Time) int {
	if retainDays <= 0 {
		return 0
	}
	memDir, err := s.memoryDir(scope, botID, "")
	if err != nil {
		return 0
	}
	dir := filepath.Join(memDir, subdir)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoffDate, pruned := now.UTC().Add(-time.Duration(retainDays)*24*time.Hour).Format("2006-01-02"), 0
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if datePart := strings.TrimSuffix(name, ".md"); !isSafeDateString(datePart) || datePart >= cutoffDate {
			continue
		}
		absPath := filepath.Join(dir, name)
		relPath, rErr := filepath.Rel(s.workspacesDir, absPath)
		if rErr != nil {
			continue
		}
		relPath = filepath.ToSlash(relPath)
		safeAbs, _, safeErr := s.resolveSafeReadPath(relPath, scope, botID, "")
		if safeErr != nil {
			continue
		}
		s.mu.Lock()
		if rmErr := os.Remove(safeAbs); rmErr == nil {
			if s.db != nil {
				var docID string
				if s.db.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE path = ? LIMIT 1`, relPath).Scan(&docID) == nil && docID != "" {
					_ = s.deleteDocFromIndexLocked(ctx, docID)
				}
			}
			s.swapDiskCache(nil)
			pruned++
		}
		s.mu.Unlock()
	}
	return pruned
}

type CandidateCleanupOpts struct {
	Scope     string `json:"scope,omitempty"`
	BotID     string `json:"botId,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	DryRun    bool   `json:"dryRun,omitempty"`
}

type CandidateCleanupResult struct {
	Scanned             int                            `json:"scanned"`
	Promoted            int                            `json:"promoted"`
	Archived            int                            `json:"archived"`
	Skipped             int                            `json:"skipped"`
	DryRun              bool                           `json:"dryRun,omitempty"`
	AutoActivatedGlobal []DreamAutoActivatedGlobalItem `json:"autoActivatedGlobal,omitempty"`
	Details             []string                       `json:"details,omitempty"`
}

// CleanupCandidates migrates or archives pending candidate-pool items cleanly.
// High-confidence trusted rules/lessons/preferences promote to active; untrusted,
// duplicate, episode, or low-confidence stale candidates are archived (pinned items untouched).
func (s *Store) CleanupCandidates(ctx context.Context, opts CandidateCleanupOpts, now time.Time) (*CandidateCleanupResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	if s.readerDB() != nil {
		if err := s.ensureSynced(ctx); err != nil {
			return nil, err
		}
	}
	if now.IsZero() {
		now = s.now()
	}
	now = now.UTC()
	nowISO := now.Format(time.RFC3339)

	where := []string{"doc_type = ?", "status = ?"}
	args := []any{DocTypeItem, StatusCandidate}
	if sc := strings.ToLower(strings.TrimSpace(opts.Scope)); sc != "" && sc != ScopeAll {
		where = append(where, "scope = ?")
		args = append(args, sc)
	}
	if b := strings.TrimSpace(opts.BotID); b != "" {
		where = append(where, "(scope != ? OR bot_id = ?)")
		args = append(args, ScopeBot, b)
	}
	if p := strings.TrimSpace(opts.ProjectID); p != "" {
		where = append(where, "(scope != ? OR project_id = ?)")
		args = append(args, ScopeProject, p)
	}

	res := &CandidateCleanupResult{DryRun: opts.DryRun}
	if s.readerDB() == nil {
		return res, nil
	}
	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT doc_id, path
		FROM memory_docs
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY scope ASC, updated_at DESC, doc_id ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	type candRef struct {
		id, path string
	}
	var refs []candRef
	for rows.Next() {
		var r candRef
		if rows.Scan(&r.id, &r.path) == nil && r.id != "" && r.path != "" {
			refs = append(refs, r)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	dedupIdx := s.loadDreamDedupIndex(ctx)
	touchedGlobal := false
	touchedBots := make(map[string]bool)
	touchedProjects := make(map[string]bool)

	for _, ref := range refs {
		absPath, relPath, fm, body, loadErr := s.loadItemByKnownPath(ref.path, ref.id)
		if loadErr != nil {
			continue
		}
		if NormalizeStatus(fm.Status) != StatusCandidate {
			continue
		}
		res.Scanned++
		if fm.Pin {
			res.Skipped++
			res.Details = append(res.Details, fmt.Sprintf("SKIP pinned %s (%s/%s): %s", fm.ID, fm.Scope, fm.Kind, fm.Title))
			continue
		}
		ownerID := fm.BotID
		if fm.Scope == ScopeProject {
			ownerID = fm.ProjectID
		}
		normKind := NormalizeKind(fm.Kind)
		fp := Fingerprint(fm.Scope, ownerID, fm.Title, body)
		isDup := dedupIdx.activeFPs[fp]
		if !isDup && fm.Scope == ScopeGlobal {
			if dupID, _ := dedupIdx.matchGlobalActive(fm.Title, body); dupID != "" {
				isDup = true
			}
		}
		if !isDup && fm.Scope == ScopeBot {
			if dupID, _ := dedupIdx.matchGlobalActive(fm.Title, body); dupID != "" {
				isDup = true
			}
		}
		isDismissed := s.IsDismissed(ctx, fm.Scope, ownerID, fm.Title, body)
		untrusted := isUntrustedGlobalOrigin(fm)

		shouldPromote := false
		if !isDup && !isDismissed && !untrusted && normKind != KindEpisode {
			switch fm.Scope {
			case ScopeGlobal:
				if normKind == KindRule || normKind == KindLesson {
					shouldPromote = fm.Explicit || fm.Confidence >= DreamGlobalAutoActiveConfidence || fm.EvidenceCount >= 2
				} else if normKind == KindPreference || normKind == KindProfile {
					shouldPromote = fm.Explicit || (fm.Confidence >= DreamGlobalAutoActiveConfidence && fm.EvidenceCount >= 2)
				}
			case ScopeProject:
				shouldPromote = normKind == KindRule || normKind == KindLesson || fm.Explicit || fm.Confidence >= 0.8
			case ScopeBot:
				shouldPromote = normKind == KindRule || normKind == KindLesson || fm.Explicit || fm.Confidence >= 0.8 || fm.EvidenceCount >= 2
			}
		}

		if shouldPromote {
			res.Promoted++
			res.Details = append(res.Details, fmt.Sprintf("PROMOTE %s (%s/%s): %s", fm.ID, fm.Scope, normKind, fm.Title))
			if fm.Scope == ScopeGlobal && isAutoNotifiableGlobalKind(normKind) {
				srcBot := ""
				if len(fm.EvidenceBots) > 0 {
					srcBot = fm.EvidenceBots[0]
				}
				res.AutoActivatedGlobal = append(res.AutoActivatedGlobal, DreamAutoActivatedGlobalItem{
					ID:          fm.ID,
					Kind:        normKind,
					Title:       fm.Title,
					Text:        strings.TrimSpace(body),
					Why:         fm.Why,
					Tags:        append([]string(nil), fm.Tags...),
					Confidence:  fm.Confidence,
					SourceBotID: srcBot,
					ActivatedAt: nowISO,
				})
			}
			if !opts.DryRun {
				fm.Status = StatusActive
				fm.LastConfirmedAt = nowISO
				fm.UpdatedAt = nowISO
				if err := s.writeAndSyncItem(ctx, absPath, RenderMarkdownItem(fm, body)); err != nil {
					res.Details = append(res.Details, fmt.Sprintf("WARN promote %s failed: %v", fm.ID, err))
					continue
				}
				dedupIdx.recordAdded(fm.ID, fm.Scope, ownerID, StatusActive, fm.Title, body)
				switch fm.Scope {
				case ScopeGlobal:
					touchedGlobal = true
				case ScopeBot:
					touchedBots[fm.BotID] = true
				case ScopeProject:
					touchedProjects[fm.ProjectID] = true
				}
			}
			continue
		}

		reason := "candidate pool cleanup"
		switch {
		case isDismissed:
			reason = "matches dismissed memory"
		case isDup:
			reason = "duplicates active memory"
		case untrusted:
			reason = "untrusted origin candidate"
		case normKind == KindEpisode:
			reason = "transient episode candidate"
		}
		res.Archived++
		res.Details = append(res.Details, fmt.Sprintf("ARCHIVE %s (%s/%s, %s): %s", fm.ID, fm.Scope, normKind, reason, fm.Title))
		if !opts.DryRun {
			if _, fErr := s.forgetLoadedItem(ctx, absPath, relPath, fm, body, ForgetOpts{Reason: reason}); fErr != nil {
				res.Details = append(res.Details, fmt.Sprintf("WARN archive %s failed: %v", fm.ID, fErr))
			}
		}
	}

	if !opts.DryRun {
		if touchedGlobal {
			_, _ = s.RebuildIndex(ctx, ScopeGlobal, "")
		}
		for b := range touchedBots {
			_, _ = s.RebuildIndex(ctx, ScopeBot, b)
		}
		for p := range touchedProjects {
			_, _ = s.RebuildIndexFor(ctx, ScopeProject, "", p)
		}
	}
	return res, nil
}
