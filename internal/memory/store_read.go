package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) memoryDir(scope, botID, projectID string) (string, error) {
	switch scope {
	case ScopeGlobal:
		return filepath.Join(s.workspacesDir, "_shared", "memory"), nil
	case ScopeProject:
		if err := validateProjectID(projectID); err != nil {
			return "", err
		}
		return filepath.Join(s.workspacesDir, "_shared", "projects", strings.TrimSpace(projectID), "memory"), nil
	default:
		if err := validateBotID(botID); err != nil {
			return "", err
		}
		return filepath.Join(s.workspacesDir, strings.TrimSpace(botID), "memory"), nil
	}
}
func (s *Store) indexPathAndLimit(scope, botID, projectID string) (absPath, relPath string, maxLines, maxBytes int, err error) {
	normScope, err := NormalizeScopeWithProject(scope, botID, projectID)
	if err != nil {
		return "", "", 0, 0, err
	}
	if normScope == ScopeAll {
		return "", "", 0, 0, fmt.Errorf("%w: index scope must be global, bot, or project", ErrInvalidScope)
	}
	dir, err := s.memoryDir(normScope, botID, projectID)
	if err != nil {
		return "", "", 0, 0, err
	}
	absPath = filepath.Join(dir, "MEMORY.md")
	relPath, _ = filepath.Rel(s.workspacesDir, absPath)
	relPath = filepath.ToSlash(relPath)
	switch normScope {
	case ScopeGlobal:
		return absPath, relPath, GlobalIndexMaxLines, GlobalIndexMaxBytes, nil
	case ScopeProject:
		return absPath, relPath, ProjectIndexMaxLines, ProjectIndexMaxBytes, nil
	default:
		return absPath, relPath, BotIndexMaxLines, BotIndexMaxBytes, nil
	}
}
const indexCacheMaxItems = 64

type indexCacheKey struct {
	scope, botID, projectID string
}

type indexCacheEntry struct {
	vecGen    uint64
	diskSnap  *diskSyncSnapshot
	absPath   string
	mtimeNano int64
	size      int64
	exists    bool
	doc       IndexDoc
}

func (s *Store) ReadIndex(ctx context.Context, scope, botID string) (*IndexDoc, error) {
	return s.ReadIndexFor(ctx, scope, botID, "")
}
func (s *Store) ReadIndexFor(ctx context.Context, scope, botID, projectID string) (*IndexDoc, error) {
	_ = ctx
	normScope, err := NormalizeScopeWithProject(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	if normScope == ScopeAll {
		return nil, fmt.Errorf("%w: index scope must be global, bot, or project", ErrInvalidScope)
	}
	trimBot, trimProj := strings.TrimSpace(botID), strings.TrimSpace(projectID)
	cacheKey := indexCacheKey{scope: normScope, botID: trimBot, projectID: trimProj}
	diskSnap := s.diskCache.Load()
	hasWatcher := diskSnap != nil && diskSnap.watcher != nil
	diskCleanChecked := false
	diskClean := false
	checkDiskClean := func() bool {
		if !diskCleanChecked {
			diskClean = diskSnap != nil && diskSnap.isClean()
			diskCleanChecked = true
		}
		return diskClean
	}

	s.vecCacheMu.RLock()
	gen := s.vecCacheGen
	entry, hasEntry := s.indexCache[cacheKey]
	s.vecCacheMu.RUnlock()

	if hasEntry && entry.vecGen == gen {
		if hasWatcher && entry.diskSnap == diskSnap && checkDiskClean() {
			doc := entry.doc
			return &doc, nil
		}
		if entry.exists && entry.absPath != "" {
			if info, serr := os.Lstat(entry.absPath); serr == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 && info.ModTime().UnixNano() == entry.mtimeNano && info.Size() == entry.size {
				doc := entry.doc
				return &doc, nil
			}
		} else if !hasWatcher && entry.diskSnap == diskSnap && checkDiskClean() {
			doc := entry.doc
			return &doc, nil
		}
	}

	_, relPath, maxLines, _, err := s.indexPathAndLimit(normScope, trimBot, trimProj)
	if err != nil {
		return nil, err
	}
	safeAbs, safeRel, err := s.resolveSafeReadPath(relPath, normScope, trimBot, trimProj)
	if err != nil {
		return nil, err
	}
	var doc IndexDoc
	var mtimeNano, fileSize int64
	exists := false
	if info, serr := os.Lstat(safeAbs); serr == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		mtimeNano = info.ModTime().UnixNano()
		fileSize = info.Size()
		exists = true
	}
	raw, err := os.ReadFile(safeAbs)
	if err != nil {
		if os.IsNotExist(err) {
			doc = IndexDoc{Path: safeRel, Content: "", Lines: 0, MaxLines: maxLines}
			exists = false
		} else {
			return nil, err
		}
	} else {
		content := strings.ReplaceAll(string(raw), "\r\n", "\n")
		doc = IndexDoc{Path: safeRel, Content: content, Lines: countNonEmptyOrLines(content), MaxLines: maxLines}
	}
	var snapRef *diskSyncSnapshot
	if diskSnap != nil && (hasWatcher || !exists) && checkDiskClean() && s.diskCache.Load() == diskSnap {
		snapRef = diskSnap
	}
	s.vecCacheMu.Lock()
	if s.vecCacheGen == gen {
		if s.indexCache == nil || len(s.indexCache) >= indexCacheMaxItems {
			s.indexCache = make(map[indexCacheKey]indexCacheEntry, 8)
		}
		s.indexCache[cacheKey] = indexCacheEntry{
			vecGen:    gen,
			diskSnap:  snapRef,
			absPath:   safeAbs,
			mtimeNano: mtimeNano,
			size:      fileSize,
			exists:    exists,
			doc:       doc,
		}
	}
	s.vecCacheMu.Unlock()
	return &doc, nil
}
func (s *Store) WriteIndex(ctx context.Context, scope, botID, content string) (*IndexDoc, error) {
	return s.WriteIndexFor(ctx, scope, botID, "", content)
}
func (s *Store) WriteIndexFor(ctx context.Context, scope, botID, projectID, content string) (*IndexDoc, error) {
	if err := CheckSecret("content", content); err != nil {
		return nil, err
	}
	absPath, relPath, maxLines, _, err := s.indexPathAndLimit(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	zzIf(norm != "" && !strings.HasSuffix(norm, "\n"), func() { norm += "\n" })
	lines := countNonEmptyOrLines(norm)
	if lines > maxLines {
		return nil, fmt.Errorf("%w: %d lines exceeds max %d for %s", ErrIndexTooLarge, lines, maxLines, relPath)
	}
	if err := s.writeAndSyncItem(ctx, absPath, norm); err != nil {
		return nil, err
	}
	return &IndexDoc{Path: relPath, Content: norm, Lines: lines, MaxLines: maxLines}, nil
}
func (s *Store) Get(ctx context.Context, opts GetOpts) (*GetResult, error) {
	if id := strings.TrimSpace(opts.ID); id != "" {
		_, relPath, fm, body, raw, err := s.loadItemByIDWithRaw(ctx, id)
		if err != nil {
			return nil, err
		}
		content, startL, endL, totalL, trunc := sliceLines(raw, opts.StartLine, opts.EndLine)
		it := itemFromFrontmatter(fm, relPath, body, OriginMemory)
		s.recordAccess(ctx, []string{fm.ID})
		return &GetResult{Item: &it, Path: relPath, Content: content, StartLine: startL, EndLine: endL, TotalLines: totalL, Truncated: trunc}, nil
	}
	rawPath := strings.TrimSpace(opts.Path)
	if rawPath == "" {
		return nil, fmt.Errorf("%w: either id or path is required", ErrInvalidRequest)
	}
	absPath, relPath, err := s.resolveSafeReadPath(rawPath, opts.Scope, opts.BotID, opts.ProjectID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, relPath)
		}
		return nil, err
	}
	rawStr := string(raw)
	content, startL, endL, totalL, trunc := sliceLines(rawStr, opts.StartLine, opts.EndLine)
	var itemPtr *Item
	if strings.Contains(relPath, "/memory/items/") {
		if fm, body, hasFM := ParseMarkdownItem(rawStr); hasFM {
			fm.Scope, fm.BotID, fm.ProjectID = ownerFromRelPath(relPath)
			it := itemFromFrontmatter(fm, relPath, body, OriginMemory)
			itemPtr = &it
			zzIf(fm.ID != "", func() { s.recordAccess(ctx, []string{fm.ID}) })
		}
	} else if rdb := s.readerDB(); rdb != nil {
		var docID string
		zzIf(rdb.QueryRowContext(ctx, `SELECT doc_id FROM memory_docs WHERE path = ?`, relPath).Scan(&docID) == nil && docID != "", func() { s.recordAccess(ctx, []string{docID}) })
	}
	return &GetResult{Item: itemPtr, Path: relPath, Content: content, StartLine: startL, EndLine: endL, TotalLines: totalL, Truncated: trunc}, nil
}
func (s *Store) Status(ctx context.Context) (*StatusSummary, error) {
	if err := s.ensureSynced(ctx); err != nil {
		return nil, err
	}
	metaSnap, err := s.getOrLoadMetaCache(ctx)
	if err != nil {
		return nil, err
	}
	var counts Counts
	var docCount, chunkCount int
	var dreams []DreamRecord
	if metaSnap != nil {
		counts = countsFromMetaCache(metaSnap, SearchOpts{Scope: ScopeAll})
		docCount, chunkCount = metaSnap.totalDocs, metaSnap.totalChunks
		if len(metaSnap.recentDreams) > 0 {
			dreams = make([]DreamRecord, len(metaSnap.recentDreams))
			copy(dreams, metaSnap.recentDreams)
		}
	} else if rdb := s.readerDB(); rdb != nil {
		docCount = fmtDocCountQuery(rdb, ctx, "memory_docs")
		chunkCount = fmtDocCountQuery(rdb, ctx, "memory_chunks")
		dreams = s.listRecentDreams(ctx, 10)
	}
	magpie := s.DetectMagpieMemory(ctx)
	var magpiePtr *MagpieStatus
	zzIf(magpie.Installed || magpie.HasLegacyItems, func() { magpiePtr = &magpie })
	semantic := s.semanticStatus(ctx)
	cfg, _ := s.runtimeConfig()
	return &StatusSummary{Backend: BackendPebble, Config: cfg.summary(), DocCount: docCount, ChunkCount: chunkCount, Counts: counts, Semantic: semantic, Magpie: magpiePtr, RecentDreams: dreams}, nil
}
func (s *Store) IsDismissed(ctx context.Context, scope, botID, title, text string) bool {
	if s == nil {
		return false
	}
	rdb := s.readerDB()
	if rdb == nil {
		return false
	}
	rawKey := dismissedRawKey{scope: scope, botID: botID, title: title, text: text}
	s.dismissedMu.RLock()
	gen := s.dismissedGen
	if s.dismissedLoaded {
		if dismissed, hit := s.dismissedRawCache[rawKey]; hit {
			s.dismissedMu.RUnlock()
			return dismissed
		}
		if len(s.dismissedSet) == 0 {
			s.dismissedMu.RUnlock()
			return false
		}
		s.dismissedMu.RUnlock()
		fp := Fingerprint(scope, botID, title, text)
		s.dismissedMu.Lock()
		if s.dismissedLoaded {
			_, dismissed := s.dismissedSet[fp]
			if s.dismissedRawCache == nil || len(s.dismissedRawCache) >= 2048 {
				s.dismissedRawCache = make(map[dismissedRawKey]bool, 64)
			}
			s.dismissedRawCache[rawKey] = dismissed
			s.dismissedMu.Unlock()
			return dismissed
		}
		s.dismissedMu.Unlock()
	} else {
		s.dismissedMu.RUnlock()
	}
	rows, err := rdb.QueryContext(ctx, `SELECT fingerprint FROM memory_dismissed`)
	if err != nil {
		fp := Fingerprint(scope, botID, title, text)
		var exists int
		return rdb.QueryRowContext(ctx, `SELECT 1 FROM memory_dismissed WHERE fingerprint = ? LIMIT 1`, fp).Scan(&exists) == nil
	}
	set := make(map[string]struct{})
	var scanFailed bool
	for rows.Next() {
		var fp string
		if scanErr := rows.Scan(&fp); scanErr != nil {
			scanFailed = true
			break
		}
		set[fp] = struct{}{}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if scanFailed || rowsErr != nil {
		fp := Fingerprint(scope, botID, title, text)
		var exists int
		return rdb.QueryRowContext(ctx, `SELECT 1 FROM memory_dismissed WHERE fingerprint = ? LIMIT 1`, fp).Scan(&exists) == nil
	}
	dismissed := false
	if len(set) > 0 {
		fp := Fingerprint(scope, botID, title, text)
		_, dismissed = set[fp]
	}
	s.dismissedMu.Lock()
	if s.dismissedGen == gen {
		s.dismissedSet = set
		s.dismissedLoaded = true
		if s.dismissedRawCache == nil || len(s.dismissedRawCache) >= 2048 {
			s.dismissedRawCache = make(map[dismissedRawKey]bool, 64)
		}
		s.dismissedRawCache[rawKey] = dismissed
	}
	s.dismissedMu.Unlock()
	return dismissed
}
func (s *Store) loadItemByID(ctx context.Context, id string) (absPath, relPath string, fm Frontmatter, body string, err error) {
	absPath, relPath, fm, body, _, err = s.loadItemByIDWithRaw(ctx, id)
	return
}
func (s *Store) loadItemByIDWithRaw(ctx context.Context, id string) (absPath, relPath string, fm Frontmatter, body, rawStr string, err error) {
	if syncErr := s.ensureSynced(ctx); syncErr != nil {
		return "", "", Frontmatter{}, "", "", syncErr
	}
	var p string
	s.vecCacheMu.RLock()
	if sc := s.searchCache; sc != nil {
		if dIdx, ok := sc.docIdxByID[id]; ok {
			p = sc.docs[dIdx].item.Path
		}
	}
	s.vecCacheMu.RUnlock()
	if p == "" {
		if rdb := s.readerDB(); rdb != nil {
			_ = rdb.QueryRowContext(ctx, `SELECT path FROM memory_docs WHERE doc_id = ? LIMIT 1`, id).Scan(&p)
		}
	}
	if p != "" {
		return s.loadItemByKnownPathWithRaw(p, id)
	}
	return "", "", Frontmatter{}, "", "", fmt.Errorf("%w: %s", ErrNotFound, id)
}
func (s *Store) loadItemByKnownPath(rawPath, id string) (absPath, relPath string, fm Frontmatter, body string, err error) {
	absPath, relPath, fm, body, _, err = s.loadItemByKnownPathWithRaw(rawPath, id)
	return
}
func (s *Store) loadItemByKnownPathWithRaw(rawPath, id string) (absPath, relPath string, fm Frontmatter, body, rawStr string, err error) {
	safeAbs, safeRel, safeErr := s.resolveSafeReadPath(rawPath, "", "", "")
	if safeErr != nil {
		return "", "", Frontmatter{}, "", "", safeErr
	}
	raw, readErr := os.ReadFile(safeAbs)
	if readErr != nil {
		if os.IsNotExist(readErr) {
			return "", "", Frontmatter{}, "", "", fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return "", "", Frontmatter{}, "", "", readErr
	}
	rawStr = string(raw)
	fm, body, _ = ParseMarkdownItem(rawStr)
	fm.ID = id
	fm.Scope, fm.BotID, fm.ProjectID = ownerFromRelPath(safeRel)
	return safeAbs, safeRel, fm, body, rawStr, nil
}
func ownerFromRelPath(relPath string) (scope, botID, projectID string) {
	cleaned := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(relPath), "./"))
	if strings.HasPrefix(cleaned, "_shared/projects/") {
		if parts := strings.Split(cleaned, "/"); len(parts) >= 4 && parts[2] != "" {
			return ScopeProject, "", parts[2]
		}
	}
	if cleaned == "_shared/USER.md" || strings.HasPrefix(cleaned, "_shared/") {
		return ScopeGlobal, "", ""
	}
	if parts := strings.Split(cleaned, "/"); len(parts) > 0 && parts[0] != "" {
		return ScopeBot, parts[0], ""
	}
	return ScopeGlobal, "", ""
}
func (s *Store) resolveSafeReadPath(rawPath, scope, botID, projectID string) (absPath, relPath string, err error) {
	p := filepath.ToSlash(strings.TrimSpace(rawPath))
	p = strings.TrimPrefix(p, "./")
	if p = strings.TrimPrefix(p, "workspaces/"); strings.HasPrefix(p, "/") || strings.Contains(p, "\x00") {
		return "", "", ErrPathOutsideJail
	}
	if strings.HasPrefix(p, "memory/") || p == "MEMORY.md" || strings.HasPrefix(p, "items/") || strings.HasPrefix(p, "daily/") || strings.HasPrefix(p, "dreams/") {
		if normScope, scopeErr := NormalizeScopeWithProject(scope, botID, projectID); scopeErr == nil && normScope != ScopeAll {
			prefix := "_shared"
			switch normScope {
			case ScopeBot:
				if vErr := validateBotID(botID); vErr != nil {
					return "", "", ErrPathOutsideJail
				}
				prefix = strings.TrimSpace(botID)
			case ScopeProject:
				if vErr := validateProjectID(projectID); vErr != nil {
					return "", "", ErrPathOutsideJail
				}
				prefix = "_shared/projects/" + strings.TrimSpace(projectID)
			}
			if strings.HasPrefix(p, "memory/") {
				p = prefix + "/" + p
			} else {
				p = prefix + "/memory/" + p
			}
		}
	}
	cleaned := filepath.ToSlash(filepath.Clean(p))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", "", ErrPathOutsideJail
	}
	if strings.EqualFold(filepath.Base(cleaned), "AGENTS.md") {
		return "", "", ErrProtectedFile
	}
	allowed, ownerRel, isProjectPath := cleaned == "_shared/USER.md", "", false
	if !allowed {
		if parts := strings.Split(cleaned, "/"); len(parts) >= 5 && parts[0] == "_shared" && parts[1] == "projects" && parts[3] == "memory" && validateProjectID(parts[2]) == nil {
			allowed, isProjectPath, ownerRel = true, true, filepath.Join("_shared", "projects", parts[2])
		} else if len(parts) >= 3 && parts[1] == "memory" && parts[0] != "" && parts[0] != "." && parts[0] != ".." {
			zzIf(parts[0] == "_shared" || validateBotID(parts[0]) == nil, func() { allowed, ownerRel = true, parts[0] })
		}
	}
	if !allowed {
		return "", "", ErrPathOutsideJail
	}
	if rawScope := strings.TrimSpace(scope); rawScope != "" || strings.TrimSpace(projectID) != "" {
		normScope, scopeErr := NormalizeScopeWithProject(rawScope, botID, projectID)
		if scopeErr != nil {
			return "", "", scopeErr
		}
		switch normScope {
		case ScopeGlobal:
			if cleaned != "_shared/USER.md" && !strings.HasPrefix(cleaned, "_shared/memory/") {
				return "", "", ErrPathOutsideJail
			}
		case ScopeBot:
			if vErr := validateBotID(botID); vErr != nil {
				return "", "", ErrPathOutsideJail
			}
			if wantPrefix := strings.TrimSpace(botID) + "/memory/"; !strings.HasPrefix(cleaned, wantPrefix) {
				return "", "", ErrPathOutsideJail
			}
		case ScopeProject:
			if vErr := validateProjectID(projectID); vErr != nil {
				return "", "", ErrPathOutsideJail
			}
			if wantPrefix := "_shared/projects/" + strings.TrimSpace(projectID) + "/memory/"; !strings.HasPrefix(cleaned, wantPrefix) {
				return "", "", ErrPathOutsideJail
			}
		}
	}
	candidate := filepath.Join(s.workspacesDir, filepath.FromSlash(cleaned))
	absCandidate, err := filepath.Abs(candidate)
	if err != nil || !isWithinDir(s.workspacesDir, absCandidate) {
		return "", "", ErrPathOutsideJail
	}
	rootResolved, rErr := filepath.EvalSymlinks(s.workspacesDir)
	if rErr != nil {
		if !os.IsNotExist(rErr) {
			return "", "", ErrPathOutsideJail
		}
		rootResolved = s.workspacesDir
	}
	if rootResolved = filepath.Clean(rootResolved); cleaned == "_shared/USER.md" {
		expectedShared := filepath.Join(rootResolved, "_shared")
		expectedTarget := filepath.Join(expectedShared, "USER.md")
		if resolved, err := filepath.EvalSymlinks(absCandidate); err == nil {
			if resolved = filepath.Clean(resolved); resolved != expectedTarget {
				return "", "", ErrPathOutsideJail
			}
			return resolved, cleaned, nil
		} else if !os.IsNotExist(err) {
			return "", "", ErrPathOutsideJail
		}
		if fi, lerr := os.Lstat(absCandidate); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", "", ErrPathOutsideJail
		}
		if sharedRes, sErr := filepath.EvalSymlinks(filepath.Join(s.workspacesDir, "_shared")); sErr == nil {
			if filepath.Clean(sharedRes) != expectedShared {
				return "", "", ErrPathOutsideJail
			}
		} else if !os.IsNotExist(sErr) {
			return "", "", ErrPathOutsideJail
		}
		return absCandidate, cleaned, nil
	}
	if isProjectPath {
		for _, sub := range []string{"_shared", filepath.Join("_shared", "projects")} {
			expected := filepath.Join(rootResolved, sub)
			if res, sErr := filepath.EvalSymlinks(filepath.Join(s.workspacesDir, sub)); sErr == nil {
				if filepath.Clean(res) != expected {
					return "", "", ErrPathOutsideJail
				}
			} else if !os.IsNotExist(sErr) {
				return "", "", ErrPathOutsideJail
			}
		}
	}
	expectedOwnerDir := filepath.Join(rootResolved, ownerRel)
	expectedJailDir := filepath.Join(expectedOwnerDir, "memory")
	if resolved, err := filepath.EvalSymlinks(absCandidate); err == nil {
		if resolved = filepath.Clean(resolved); strings.EqualFold(filepath.Base(resolved), "AGENTS.md") {
			return "", "", ErrProtectedFile
		}
		if !isWithinDir(expectedJailDir, resolved) || resolved == expectedJailDir {
			return "", "", ErrPathOutsideJail
		}
		return resolved, cleaned, nil
	} else if !os.IsNotExist(err) {
		return "", "", ErrPathOutsideJail
	}
	if fi, lerr := os.Lstat(absCandidate); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", "", ErrPathOutsideJail
	}
	if ownerRes, oErr := filepath.EvalSymlinks(filepath.Join(s.workspacesDir, ownerRel)); oErr == nil {
		if filepath.Clean(ownerRes) != expectedOwnerDir {
			return "", "", ErrPathOutsideJail
		}
	} else if !os.IsNotExist(oErr) {
		return "", "", ErrPathOutsideJail
	}
	memDirPath := filepath.Join(s.workspacesDir, ownerRel, "memory")
	if memRes, mErr := filepath.EvalSymlinks(memDirPath); mErr == nil {
		if filepath.Clean(memRes) != expectedJailDir {
			return "", "", ErrPathOutsideJail
		}
	} else if !os.IsNotExist(mErr) {
		return "", "", ErrPathOutsideJail
	}
	for anc := filepath.Dir(absCandidate); isWithinDir(memDirPath, anc) && filepath.Clean(anc) != filepath.Clean(memDirPath); anc = filepath.Dir(anc) {
		if ancRes, aErr := filepath.EvalSymlinks(anc); aErr == nil {
			if !isWithinDir(expectedJailDir, filepath.Clean(ancRes)) {
				return "", "", ErrPathOutsideJail
			}
			break
		} else if !os.IsNotExist(aErr) {
			return "", "", ErrPathOutsideJail
		}
	}
	return absCandidate, cleaned, nil
}
func (s *Store) listRecentDreams(ctx context.Context, limit int) []DreamRecord {
	if s.readerDB() == nil || limit <= 0 {
		return nil
	}
	rows, err := s.readerDB().QueryContext(
		ctx,
		`
		SELECT scope, bot_id, project_id, path, body, updated_at
		FROM memory_docs
		WHERE doc_type = ?
		ORDER BY updated_at DESC, path DESC
		LIMIT ?
	`,
		DocTypeDream, limit,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []DreamRecord
	for rows.Next() {
		var rec DreamRecord
		var body string
		if rows.Scan(&rec.Scope, &rec.BotID, &rec.ProjectID, &rec.Path, &body, &rec.UpdatedAt) != nil {
			continue
		}
		rec.Date = strings.TrimSuffix(filepath.Base(rec.Path), ".md")
		rec.Summary = DeriveTitle("", body)
		out = append(out, rec)
	}
	return out
}
func itemFromFrontmatter(fm Frontmatter, relPath, body, origin string) Item {
	return Item{ID: fm.ID, Path: relPath, Scope: fm.Scope, BotID: fm.BotID, ProjectID: fm.ProjectID, Kind: NormalizeKind(fm.Kind), Title: DeriveTitle(fm.Title, body), Text: body, Snippet: buildSnippet(body, "", 240), Why: fm.Why, Tags: NormalizeTags(fm.Tags), Status: NormalizeStatus(fm.Status), Pin: fm.Pin, Explicit: fm.Explicit, Confidence: fm.Confidence, EvidenceCount: fm.EvidenceCount, EvidenceBots: fm.EvidenceBots, EvidenceSessions: fm.EvidenceSessions, LastConfirmedAt: fm.LastConfirmedAt, ValidFrom: fm.ValidFrom, ValidUntil: fm.ValidUntil, SupersededBy: fm.SupersededBy, SourceSession: fm.SourceSession, SourceAuthor: NormalizeAuthor(fm.SourceAuthor), Origin: origin, CreatedAt: fm.CreatedAt, UpdatedAt: fm.UpdatedAt}
}
