package memory

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (s *Store) ImportFromMagpie(ctx context.Context, opts ImportOpts) (*ImportResult, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: store is nil", ErrInvalidRequest)
	}
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	mode = cmp.Or(mode, "bots_only")
	if mode != "bots_only" && mode != "all" {
		return nil, fmt.Errorf("%w: import mode must be bots_only or all", ErrInvalidRequest)
	}
	filterBot, magpieDir := strings.TrimSpace(opts.BotID), strings.TrimSpace(opts.MagpieDir)
	if magpieDir == "" {
		cfg, _ := s.runtimeConfig()
		magpieDir = strings.TrimSpace(cfg.MagpieConfigDir)
	}
	zzIf(magpieDir == "", func() { magpieDir = DefaultMagpieConfigDir() })
	memDir, res := filepath.Join(magpieDir, "memory"), &ImportResult{BotCounts: map[string]int{}}
	entries, err := os.ReadDir(memDir)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}
	if _, err := s.SyncFromDisk(ctx); err != nil {
		return res, err
	}
	existingIDs, existingFPs := s.loadImportDedupSets(ctx)
	var fileNames []string
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		zzIf(strings.HasPrefix(name, "m_") && strings.HasSuffix(strings.ToLower(name), ".md"), func() { fileNames = append(fileNames, name) })
	}
	sort.Strings(fileNames)
	nowISO := s.now().UTC().Format(time.RFC3339)
	for _, name := range fileNames {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		rawBytes, readErr := os.ReadFile(filepath.Join(memDir, name))
		if readErr != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, readErr))
			continue
		}
		fm, body, hasFM := ParseMarkdownItem(string(rawBytes))
		if !hasFM || strings.TrimSpace(body) == "" {
			res.Skipped++
			continue
		}
		origStatus := strings.ToLower(strings.TrimSpace(fm.Status))
		if origStatus == StatusArchived || origStatus == StatusSuperseded || origStatus == "deleted" {
			res.Skipped++
			continue
		}
		targetScope, targetBot, cleanTags, ok := routeMagpieRecord(fm, mode, filterBot)
		if !ok {
			res.Skipped++
			continue
		}
		title := DeriveTitle(fm.Title, body)
		if err := CheckFields(map[string]string{"title": title, "text": body, "why": fm.Why, "tags": strings.Join(cleanTags, " ")}); err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		origID := strings.TrimSuffix(name, filepath.Ext(name))
		detID, fp := "imp_"+strings.TrimPrefix(origID, "m_"), Fingerprint(targetScope, targetBot, title, body)
		if existingIDs[detID] || existingFPs[fp] {
			res.Skipped++
			continue
		}
		createdAt := firstNonEmpty(fm.CreatedAt, nowISO)
		updatedAt, status := firstNonEmpty(fm.UpdatedAt, createdAt), StatusActive
		zzIf(origStatus == StatusCandidate, func() { status = StatusCandidate })
		outFM := Frontmatter{ID: detID, Scope: targetScope, BotID: targetBot, Kind: NormalizeKind(fm.Kind), Title: title, Status: status, Confidence: DefaultConfidence, Pin: fm.Pin, Tags: cleanTags, CreatedAt: createdAt, UpdatedAt: updatedAt, SourceAuthor: AuthorMagpieImport, Why: strings.TrimSpace(fm.Why)}
		targetDir, dirErr := s.memoryDir(targetScope, targetBot, "")
		if dirErr != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, dirErr))
			continue
		}
		fileHash := sha256Hex([]byte(origID))[:8]
		fileName := fmt.Sprintf("%s-%s.md", Slugify(title), fileHash)
		absPath := filepath.Join(targetDir, "items", fileName)
		relPath, _ := filepath.Rel(s.workspacesDir, absPath)
		relPath = filepath.ToSlash(relPath)
		if !opts.DryRun {
			rendered := RenderMarkdownItem(outFM, body)
			s.mu.Lock()
			wErr := AtomicWriteFile(absPath, []byte(rendered), 0o644)
			zzIf(wErr == nil, func() { wErr = s.syncSingleFileLocked(ctx, absPath) })
			s.mu.Unlock()
			if wErr != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, wErr))
				continue
			}
		}
		existingIDs[detID], existingFPs[fp] = true, true
		res.Imported++
		if targetScope == ScopeGlobal {
			res.GlobalCount++
		} else {
			res.BotCounts[targetBot]++
		}
		res.Items = append(res.Items, itemFromFrontmatter(outFM, relPath, body, OriginMemory))
	}
	zzIf(len(res.BotCounts) == 0, func() { res.BotCounts = nil })
	zzIf(!opts.DryRun && res.Imported > 0 && s.magpieCache != nil, func() { s.magpieCache.invalidate() })
	return res, nil
}
func routeMagpieRecord(fm Frontmatter, mode, filterBot string) (scope, botID string, cleanTags []string, ok bool) {
	extractedBot, remaining := "", make([]string, 0, len(fm.Tags))
	for _, rawTag := range fm.Tags {
		t := strings.TrimSpace(strings.TrimPrefix(rawTag, "#"))
		if t == "" {
			continue
		}
		if len(t) > 4 && strings.EqualFold(t[:4], "bot:") {
			if cand := strings.TrimSpace(t[4:]); extractedBot == "" && validateBotID(cand) == nil {
				extractedBot = cand
				continue
			}
		}
		remaining = append(remaining, t)
	}
	if extractedBot != "" {
		if filterBot != "" && !strings.EqualFold(extractedBot, filterBot) {
			return "", "", nil, false
		}
		return ScopeBot, extractedBot, NormalizeTags(remaining), true
	}
	if mode == "all" && filterBot == "" {
		origScope := strings.ToLower(strings.TrimSpace(fm.Scope))
		if origStatus := strings.ToLower(strings.TrimSpace(fm.Status)); origScope == ScopeGlobal && (origStatus == "" || origStatus == StatusActive) {
			return ScopeGlobal, "", NormalizeTags(remaining), true
		}
	}
	return "", "", nil, false
}
func (s *Store) loadImportDedupSets(ctx context.Context) (ids map[string]bool, fps map[string]bool) {
	ids, fps = map[string]bool{}, map[string]bool{}
	if s.db == nil {
		return ids, fps
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT doc_id, scope, bot_id, title, body
		FROM memory_docs
		WHERE doc_type = ?
	`, DocTypeItem)
	if err != nil {
		return ids, fps
	}
	defer rows.Close()
	for rows.Next() {
		var id, sc, bid, title, body string
		if rows.Scan(&id, &sc, &bid, &title, &body) != nil {
			continue
		}
		ids[id], fps[Fingerprint(sc, bid, title, body)] = true, true
	}
	return ids, fps
}
