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

const (
	DreamBotPromoteMinSessions    = 2
	DreamGlobalPromoteMinBots     = 2
	DreamGlobalPromoteMinSessions = 3
	DreamGlobalPromoteMinDays     = 2
	DreamCandidateExpireDays      = 30
	DreamEpisodeDecayDays         = 45
	DreamArchivedPruneDays        = 90
	DreamDailyRetainDays          = 60
	DreamDiaryRetainDays          = 30
	DreamMaxCandidatesPerScope    = 50
	DreamMaxActivePerBot          = 120
	DreamMaxActiveGlobal          = 80
	DreamReinforceConfidenceStep  = 0.15
	DreamMaxConfidence            = 0.95
	DreamMaxEvidenceEntries       = 20
)

type DreamApplyContext struct {
	SourceBotID     string
	SessionIDs      []string
	PrivateSessions bool
}

type dreamDedupIndex struct {
	activeFPs        map[string]bool
	candidateByFP    map[string]string
	candidateByTitle map[string]string
	ambiguousTitles  map[string]bool
}

type dreamDocAccess struct {
	count      int
	lastAccess time.Time
}

func dedupeTrimmed(in []string, limit int) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func mergeUniqueStrings(base, extra []string, limit int) ([]string, bool) {
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, raw := range base {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	added := false
	for _, raw := range extra {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		added = true
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, added
}

func isGlobalAutoPromotableKind(kind string) bool {
	switch NormalizeKind(kind) {
	case KindRule, KindEpisode:
		return false
	default:
		return true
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
		return StatusCandidate
	}
	if explicit {
		return StatusActive
	}
	if confidence > 0 && confidence < 0.6 {
		return StatusCandidate
	}
	return StatusActive
}

func shouldAutoPromoteCandidate(fm Frontmatter) (bool, string) {
	if NormalizeStatus(fm.Status) != StatusCandidate {
		return false, ""
	}
	if fm.Scope == ScopeGlobal {
		if !isGlobalAutoPromotableKind(fm.Kind) {
			return false, ""
		}
		if fm.Explicit {
			return true, "explicit global memory"
		}
		if len(dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries)) >= DreamGlobalPromoteMinBots {
			return true, "reinforced across bots"
		}
		if len(dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries)) >= DreamGlobalPromoteMinSessions &&
			len(dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries)) >= DreamGlobalPromoteMinDays {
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
	if fm.EvidenceCount >= DreamBotPromoteMinSessions &&
		len(dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries)) >= DreamBotPromoteMinSessions {
		return true, "reinforced across days"
	}
	return false, ""
}

func candidateTitleKey(scope, botID, title string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(title)), " "))
	if len([]rune(norm)) < 6 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(scope)) + "|" + strings.ToLower(strings.TrimSpace(botID)) + "|" + norm
}

func (s *Store) loadDreamDedupIndex(ctx context.Context) *dreamDedupIndex {
	idx := &dreamDedupIndex{
		activeFPs:        map[string]bool{},
		candidateByFP:    map[string]string{},
		candidateByTitle: map[string]string{},
		ambiguousTitles:  map[string]bool{},
	}
	if s.db == nil {
		return idx
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT doc_id, scope, bot_id, status, title, body
		FROM memory_docs
		WHERE doc_type = ? AND status IN (?, ?)
	`, DocTypeItem, StatusActive, StatusCandidate)
	if err != nil {
		return idx
	}
	defer rows.Close()
	for rows.Next() {
		var id, sc, bid, st, title, body string
		if rows.Scan(&id, &sc, &bid, &st, &title, &body) != nil {
			continue
		}
		fp := Fingerprint(sc, bid, title, body)
		if st == StatusActive {
			idx.activeFPs[fp] = true
			continue
		}
		idx.candidateByFP[fp] = id
		if tk := candidateTitleKey(sc, bid, title); tk != "" {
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
		return
	}
	idx.candidateByFP[fp] = id
	if tk := candidateTitleKey(scope, botID, title); tk != "" && !idx.ambiguousTitles[tk] {
		idx.candidateByTitle[tk] = id
	}
}

func (s *Store) reinforceOrPromoteCandidate(
	ctx context.Context,
	candidateID string,
	op DreamOp,
	applyCtx DreamApplyContext,
	now time.Time,
) (promoted bool, reinforced bool, reason string, updatedFM Frontmatter, err error) {
	absPath, _, fm, body, loadErr := s.loadItemByID(ctx, candidateID)
	if loadErr != nil {
		return false, false, "", Frontmatter{}, loadErr
	}
	if NormalizeStatus(fm.Status) != StatusCandidate {
		return false, false, "", fm, nil
	}
	if s.IsDismissed(ctx, fm.Scope, fm.BotID, fm.Title, body) {
		return false, false, "", fm, nil
	}

	var botExtra []string
	if b := strings.TrimSpace(applyCtx.SourceBotID); b != "" {
		botExtra = []string{b}
	}
	sessExtra := dedupeTrimmed(applyCtx.SessionIDs, DreamMaxEvidenceEntries)
	dateStr := now.UTC().Format("2006-01-02")

	nextBots, botAdded := mergeUniqueStrings(fm.EvidenceBots, botExtra, DreamMaxEvidenceEntries)
	nextSessions, sessAdded := mergeUniqueStrings(fm.EvidenceSessions, sessExtra, DreamMaxEvidenceEntries)
	nextDates, dateAdded := mergeUniqueStrings(fm.EvidenceDates, []string{dateStr}, DreamMaxEvidenceEntries)
	explicitAdded := op.Explicit && !fm.Explicit

	if !botAdded && !sessAdded && !dateAdded && !explicitAdded {
		return false, false, "", fm, nil
	}

	fm.EvidenceBots = nextBots
	fm.EvidenceSessions = nextSessions
	fm.EvidenceDates = nextDates
	if fm.EvidenceCount < 1 {
		fm.EvidenceCount = 1
	}
	fm.EvidenceCount++
	if len(nextSessions) > fm.EvidenceCount {
		fm.EvidenceCount = len(nextSessions)
	}
	if len(nextBots) > fm.EvidenceCount {
		fm.EvidenceCount = len(nextBots)
	}
	if op.Explicit {
		fm.Explicit = true
	}

	conf := fm.Confidence
	if conf <= 0 {
		conf = DefaultConfidence
	}
	if op.Confidence > conf {
		conf = op.Confidence
	}
	conf += DreamReinforceConfidenceStep
	if conf > DreamMaxConfidence {
		conf = DreamMaxConfidence
	}
	fm.Confidence = conf

	if fm.Why == "" {
		fm.Why = strings.TrimSpace(firstNonEmpty(op.Why, op.Reason))
	}
	if len(op.Tags) > 0 {
		fm.Tags = mergeTags(fm.Tags, op.Tags)
	}
	nowISO := now.UTC().Format(time.RFC3339)
	fm.LastConfirmedAt = nowISO
	fm.UpdatedAt = nowISO

	if ok, whyPromote := shouldAutoPromoteCandidate(fm); ok {
		fm.Status = StatusActive
		promoted = true
		reason = whyPromote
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
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.readerDB().QueryContext(ctx,
		`SELECT doc_id, access_count, last_accessed_at FROM memory_stats WHERE doc_id IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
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

func (s *Store) listScopeItemIDsByStatuses(ctx context.Context, scope, botID string, statuses []string) []string {
	if s.readerDB() == nil || len(statuses) == 0 {
		return nil
	}
	stPH := make([]string, len(statuses))
	args := []any{DocTypeItem, scope}
	for i, st := range statuses {
		stPH[i] = "?"
		args = append(args, st)
	}
	where := "doc_type = ? AND scope = ? AND status IN (" + strings.Join(stPH, ",") + ")"
	if scope == ScopeBot {
		where += " AND bot_id = ?"
		args = append(args, botID)
	}
	rows, err := s.readerDB().QueryContext(ctx, `SELECT doc_id FROM memory_docs WHERE `+where, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

type loadedCandidate struct {
	id           string
	fm           Frontmatter
	lastActivity time.Time
}

func (s *Store) maintainScopeHygiene(
	ctx context.Context,
	scope, botID string,
	now time.Time,
	res *DreamApplyResult,
	diaryOps *[]string,
) (activeChanged bool) {
	candIDs := s.listScopeItemIDsByStatuses(ctx, scope, botID, []string{StatusCandidate})
	expireCutoff := now.Add(-time.Duration(DreamCandidateExpireDays) * 24 * time.Hour)
	var remainingCands []loadedCandidate
	for _, id := range candIDs {
		_, _, fm, _, err := s.loadItemByID(ctx, id)
		if err != nil || fm.Pin || NormalizeStatus(fm.Status) != StatusCandidate {
			continue
		}
		lastAct := itemLastActivity(fm)
		if !lastAct.IsZero() && lastAct.Before(expireCutoff) {
			if _, fErr := s.Forget(ctx, id, ForgetOpts{Reason: "expired unconfirmed candidate"}); fErr == nil {
				res.Expired++
				*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (%s/%s): %s", id, scope, fm.Kind, fm.Title))
			}
			continue
		}
		remainingCands = append(remainingCands, loadedCandidate{id: id, fm: fm, lastActivity: lastAct})
	}
	if len(remainingCands) > DreamMaxCandidatesPerScope {
		sort.Slice(remainingCands, func(i, j int) bool {
			if remainingCands[i].fm.EvidenceCount != remainingCands[j].fm.EvidenceCount {
				return remainingCands[i].fm.EvidenceCount > remainingCands[j].fm.EvidenceCount
			}
			if remainingCands[i].fm.Confidence != remainingCands[j].fm.Confidence {
				return remainingCands[i].fm.Confidence > remainingCands[j].fm.Confidence
			}
			if !remainingCands[i].lastActivity.Equal(remainingCands[j].lastActivity) {
				return remainingCands[i].lastActivity.After(remainingCands[j].lastActivity)
			}
			return remainingCands[i].id < remainingCands[j].id
		})
		for _, c := range remainingCands[DreamMaxCandidatesPerScope:] {
			if _, fErr := s.Forget(ctx, c.id, ForgetOpts{Reason: "candidate queue cap exceeded"}); fErr == nil {
				res.Expired++
				*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (cap, %s/%s): %s", c.id, scope, c.fm.Kind, c.fm.Title))
			}
		}
	}

	activeIDs := s.listScopeItemIDsByStatuses(ctx, scope, botID, []string{StatusActive})
	accessMap := s.loadDocAccessStats(ctx, activeIDs)
	episodeCutoff := now.Add(-time.Duration(DreamEpisodeDecayDays) * 24 * time.Hour)
	type activeEntry struct {
		id      string
		fm      Frontmatter
		access  int
		recency time.Time
	}
	var unpinnedActive []activeEntry
	for _, id := range activeIDs {
		_, _, fm, _, err := s.loadItemByID(ctx, id)
		if err != nil || fm.Pin || NormalizeStatus(fm.Status) != StatusActive {
			continue
		}
		if vu := parseMemoryTimestamp(fm.ValidUntil); !vu.IsZero() && vu.Before(now) {
			if _, fErr := s.Forget(ctx, id, ForgetOpts{Reason: "validUntil expired"}); fErr == nil {
				res.Expired++
				activeChanged = true
				*diaryOps = append(*diaryOps, fmt.Sprintf("- EXPIRE `%s` (validUntil, %s/%s): %s", id, scope, fm.Kind, fm.Title))
			}
			continue
		}
		recency := itemLastActivity(fm)
		stat := accessMap[id]
		if stat.lastAccess.After(recency) {
			recency = stat.lastAccess
		}
		if NormalizeKind(fm.Kind) == KindEpisode && !recency.IsZero() && recency.Before(episodeCutoff) {
			if _, fErr := s.Forget(ctx, id, ForgetOpts{Reason: "stale episode decayed"}); fErr == nil {
				res.Expired++
				activeChanged = true
				*diaryOps = append(*diaryOps, fmt.Sprintf("- DECAY `%s` (%s/episode): %s", id, scope, fm.Title))
			}
			continue
		}
		unpinnedActive = append(unpinnedActive, activeEntry{
			id:      id,
			fm:      fm,
			access:  stat.count,
			recency: recency,
		})
	}

	maxActive := DreamMaxActivePerBot
	if scope == ScopeGlobal {
		maxActive = DreamMaxActiveGlobal
	}
	if len(unpinnedActive) > maxActive {
		sort.Slice(unpinnedActive, func(i, j int) bool {
			ri, rj := kindRetentionRank(unpinnedActive[i].fm.Kind), kindRetentionRank(unpinnedActive[j].fm.Kind)
			if ri != rj {
				return ri > rj
			}
			if unpinnedActive[i].access != unpinnedActive[j].access {
				return unpinnedActive[i].access > unpinnedActive[j].access
			}
			if unpinnedActive[i].fm.EvidenceCount != unpinnedActive[j].fm.EvidenceCount {
				return unpinnedActive[i].fm.EvidenceCount > unpinnedActive[j].fm.EvidenceCount
			}
			if !unpinnedActive[i].recency.Equal(unpinnedActive[j].recency) {
				return unpinnedActive[i].recency.After(unpinnedActive[j].recency)
			}
			return unpinnedActive[i].id < unpinnedActive[j].id
		})
		for _, ev := range unpinnedActive[maxActive:] {
			if _, fErr := s.Forget(ctx, ev.id, ForgetOpts{Reason: "active memory cap reached"}); fErr == nil {
				res.Expired++
				activeChanged = true
				*diaryOps = append(*diaryOps, fmt.Sprintf("- EVICT `%s` (cap, %s/%s): %s", ev.id, scope, ev.fm.Kind, ev.fm.Title))
			}
		}
	}

	pruneCutoff := now.Add(-time.Duration(DreamArchivedPruneDays) * 24 * time.Hour)
	staleIDs := s.listScopeItemIDsByStatuses(ctx, scope, botID, []string{StatusArchived, StatusSuperseded})
	for _, id := range staleIDs {
		_, _, fm, _, err := s.loadItemByID(ctx, id)
		if err != nil || fm.Pin {
			continue
		}
		lastAct := itemLastActivity(fm)
		if !lastAct.IsZero() && lastAct.Before(pruneCutoff) {
			if _, fErr := s.Forget(ctx, id, ForgetOpts{HardDelete: true}); fErr == nil {
				res.Pruned++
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
	cutoffDate := now.UTC().Add(-time.Duration(retainDays) * 24 * time.Hour).Format("2006-01-02")
	pruned := 0
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		datePart := strings.TrimSuffix(name, ".md")
		if !isSafeDateString(datePart) || datePart >= cutoffDate {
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
		rmErr := os.Remove(safeAbs)
		if rmErr == nil {
			if s.db != nil {
				var docID string
				if s.db.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE path = ? LIMIT 1`, relPath).Scan(&docID) == nil && docID != "" {
					_ = s.deleteDocFromIndexLocked(ctx, docID)
				}
			}
			s.diskCache.Store(nil)
			pruned++
		}
		s.mu.Unlock()
	}
	return pruned
}
