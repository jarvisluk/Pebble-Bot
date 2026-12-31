package memory

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CoreMemoryConflict represents a tagged .conflict-*.md copy of a core memory
// item produced when two offline hosts concurrently edited the same memory file.
type CoreMemoryConflict struct {
	Scope             string
	BotID             string
	ProjectID         string
	ItemID            string
	ConflictAbsPath   string
	ConflictRelPath   string
	CanonicalAbsPath  string
	CanonicalRelPath  string
	SourceHost        string
	DetectedAt        string
	Title             string
	Kind              string
	Body              string
	Tags              []string
	Why               string
	CanonicalTitle    string
	CanonicalBody     string
	CanonicalTags     []string
	CanonicalExists   bool
}

// DreamMemoryConflict is the prompt-facing representation of a pending core
// memory sync conflict passed into BuildDreamPrompt.
type DreamMemoryConflict struct {
	ItemID           string
	ConflictRelPath  string
	SourceHost       string
	CanonicalTitle   string
	CanonicalBody    string
	ConflictTitle    string
	ConflictBody     string
}

func extractConflictMetaFields(raw string) (conflictOf, sourceHost, detectedAt string) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", ""
	}
	rest := normalized[4:]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
		} else {
			return "", "", ""
		}
	}
	for _, line := range strings.Split(rest[:endIdx], "\n") {
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		k := lowerTrimmedASCIIKey(line[:colon])
		v := parseYAMLScalar(strings.TrimSpace(line[colon+1:]))
		switch k {
		case "conflict_of":
			conflictOf = v
		case "conflict_source_host":
			sourceHost = v
		case "conflict_detected_at":
			detectedAt = v
		}
	}
	return conflictOf, sourceHost, detectedAt
}

func deriveCanonicalFromConflictFilename(name string) (canonName, hostTag string, ok bool) {
	lower := strings.ToLower(name)
	idx := strings.Index(lower, ".conflict-")
	if idx <= 0 {
		return "", "", false
	}
	ext := filepath.Ext(name)
	after := name[idx+len(".conflict-"):]
	hostTag = strings.TrimSuffix(after, ext)
	canonName = name[:idx] + ext
	return canonName, strings.TrimSpace(hostTag), true
}

// ListCoreMemoryConflicts scans the target scope's memory/items/ directory for
// tagged .conflict-*.md copies waiting to be absorbed and deduplicated by Dreaming.
func (s *Store) ListCoreMemoryConflicts(scope, botID, projectID string) ([]CoreMemoryConflict, error) {
	if s == nil {
		return nil, nil
	}
	memDir, err := s.memoryDir(scope, botID, projectID)
	if err != nil {
		return nil, err
	}
	itemsDir := filepath.Join(memDir, "items")
	entries, err := os.ReadDir(itemsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		if strings.HasPrefix(name, ".") || !hasMarkdownSuffix(name) || !isConflictFileName(name) {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil, nil
	}
	sort.Strings(names)

	out := make([]CoreMemoryConflict, 0, len(names))
	for _, name := range names {
		conflictAbs := filepath.Join(itemsDir, name)
		rawBytes, rErr := os.ReadFile(conflictAbs)
		if rErr != nil {
			continue
		}
		rawStr := string(rawBytes)
		fm, body, _ := ParseMarkdownItem(rawStr)
		conflictOf, sourceHost, detectedAt := extractConflictMetaFields(rawStr)
		canonName, hostFromName, ok := deriveCanonicalFromConflictFilename(name)
		if !ok {
			continue
		}
		if sourceHost == "" {
			sourceHost = hostFromName
		}
		canonAbs := filepath.Join(itemsDir, canonName)
		conflictRel, _ := s.workspaceRelPath(conflictAbs)
		canonRel, _ := s.workspaceRelPath(canonAbs)
		if canonRel == "" && conflictOf != "" {
			canonRel = strings.TrimPrefix(conflictOf, "workspaces/")
		}

		c := CoreMemoryConflict{
			Scope:            scope,
			BotID:            strings.TrimSpace(botID),
			ProjectID:        strings.TrimSpace(projectID),
			ItemID:           strings.TrimSpace(fm.ID),
			ConflictAbsPath:  conflictAbs,
			ConflictRelPath:  conflictRel,
			CanonicalAbsPath: canonAbs,
			CanonicalRelPath: canonRel,
			SourceHost:       sourceHost,
			DetectedAt:       detectedAt,
			Title:            strings.TrimSpace(fm.Title),
			Kind:             strings.TrimSpace(fm.Kind),
			Body:             strings.TrimSpace(body),
			Tags:             stripSyncConflictTag(fm.Tags),
			Why:              strings.TrimSpace(fm.Why),
		}
		if canonBytes, cErr := os.ReadFile(canonAbs); cErr == nil {
			cFM, cBody, _ := ParseMarkdownItem(string(canonBytes))
			c.CanonicalExists = true
			if c.ItemID == "" {
				c.ItemID = strings.TrimSpace(cFM.ID)
			}
			c.CanonicalTitle = strings.TrimSpace(cFM.Title)
			c.CanonicalBody = strings.TrimSpace(cBody)
			c.CanonicalTags = stripSyncConflictTag(cFM.Tags)
		}
		if c.Title == "" {
			c.Title = DeriveTitle("", c.Body)
		}
		out = append(out, c)
	}
	return out, nil
}

// ToDreamMemoryConflicts converts discovered core memory conflicts to prompt entries.
func ToDreamMemoryConflicts(conflicts []CoreMemoryConflict) []DreamMemoryConflict {
	if len(conflicts) == 0 {
		return nil
	}
	out := make([]DreamMemoryConflict, 0, len(conflicts))
	for _, c := range conflicts {
		out = append(out, DreamMemoryConflict{
			ItemID:          c.ItemID,
			ConflictRelPath: c.ConflictRelPath,
			SourceHost:      c.SourceHost,
			CanonicalTitle:  c.CanonicalTitle,
			CanonicalBody:   c.CanonicalBody,
			ConflictTitle:   c.Title,
			ConflictBody:    c.Body,
		})
	}
	return out
}

func stripSyncConflictTag(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	for _, t := range NormalizeTags(tags) {
		if strings.EqualFold(t, "sync-conflict") {
			continue
		}
		out = append(out, t)
	}
	return out
}

func normalizeConflictParagraph(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(s)), " "))
}

// mergeUniqueMemoryBody merges unique non-duplicate lines/paragraphs from
// conflictBody into canonicalBody without dropping content from either side.
// Returns (mergedBody, changed).
func mergeUniqueMemoryBody(canonicalBody, conflictBody string) (string, bool) {
	canonNorm := normalizeConflictParagraph(canonicalBody)
	confTrim := strings.TrimSpace(conflictBody)
	if confTrim == "" {
		return canonicalBody, false
	}
	confNorm := normalizeConflictParagraph(confTrim)
	if confNorm == "" || strings.Contains(canonNorm, confNorm) {
		return canonicalBody, false
	}

	// Deduplicate at line granularity so shared prefix/bullet lines are not repeated.
	existingLines := make(map[string]struct{})
	for _, line := range strings.Split(strings.ReplaceAll(canonicalBody, "\r\n", "\n"), "\n") {
		if k := normalizeConflictParagraph(line); k != "" {
			existingLines[k] = struct{}{}
		}
	}
	var uniqueLines []string
	seenNew := make(map[string]struct{})
	for _, line := range strings.Split(strings.ReplaceAll(confTrim, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		k := normalizeConflictParagraph(trimmed)
		if _, dup := existingLines[k]; dup {
			continue
		}
		if _, dup := seenNew[k]; dup {
			continue
		}
		seenNew[k] = struct{}{}
		uniqueLines = append(uniqueLines, trimmed)
	}
	if len(uniqueLines) == 0 {
		return canonicalBody, false
	}
	addition := strings.Join(uniqueLines, "\n")
	if strings.TrimSpace(canonicalBody) == "" {
		return addition, true
	}
	return strings.TrimRight(canonicalBody, "\n") + "\n\n" + addition, true
}

// AbsorbCoreMemoryConflicts completes Dreaming conflict resolution:
//   - If Dream already updated/superseded the canonical item, or the conflict body
//     is already contained in the canonical item, the conflict copy is cleanly removed.
//   - Otherwise, unique non-duplicate edits from the conflict copy are merged
//     deterministically into the canonical item (or saved if the canonical file
//     was missing) so neither offline host's edits are ever silently dropped.
//   - Matching open sync_conflicts rows in SQLite are marked resolved ("dream_merged").
func (s *Store) AbsorbCoreMemoryConflicts(ctx context.Context, conflicts []CoreMemoryConflict, touchedIDs map[string]bool) (absorbed int, fallbackMerged int, err error) {
	if s == nil || len(conflicts) == 0 {
		return 0, 0, nil
	}
	_, _ = s.SyncFromDisk(ctx)

	for _, c := range conflicts {
		if ctx != nil && ctx.Err() != nil {
			return absorbed, fallbackMerged, ctx.Err()
		}
		// Refresh canonical content from disk (Dream may have just patched it).
		curCanonicalBody := c.CanonicalBody
		curCanonicalTags := c.CanonicalTags
		curItemID := c.ItemID
		canonExists := false
		if raw, rErr := os.ReadFile(c.CanonicalAbsPath); rErr == nil {
			fm, body, _ := ParseMarkdownItem(string(raw))
			canonExists = true
			if strings.TrimSpace(fm.ID) != "" {
				curItemID = strings.TrimSpace(fm.ID)
			}
			curCanonicalBody = strings.TrimSpace(body)
			curCanonicalTags = stripSyncConflictTag(fm.Tags)
		}

		dreamHandled := curItemID != "" && touchedIDs[curItemID]
		if !dreamHandled {
			if canonExists && curItemID != "" {
				mergedBody, bodyChanged := mergeUniqueMemoryBody(curCanonicalBody, c.Body)
				mergedTags := stripSyncConflictTag(mergeTags(curCanonicalTags, c.Tags))
				tagsChanged := len(mergedTags) != len(curCanonicalTags)
				if bodyChanged || tagsChanged {
					patch := PatchReq{}
					if bodyChanged {
						patch.Text = &mergedBody
					}
					if tagsChanged {
						patch.Tags = &mergedTags
					}
					if _, pErr := s.Patch(ctx, curItemID, patch); pErr != nil {
						// Never delete conflict copy if merge write failed!
						continue
					}
					fallbackMerged++
				}
			} else if !canonExists && strings.TrimSpace(c.Body) != "" {
				if _, sErr := s.Save(ctx, SaveReq{
					Scope:        c.Scope,
					BotID:        c.BotID,
					ProjectID:    c.ProjectID,
					Kind:         NormalizeKind(c.Kind),
					Title:        c.Title,
					Text:         c.Body,
					Why:          c.Why,
					Tags:         c.Tags,
					Status:       StatusActive,
					SourceAuthor: AuthorDream,
				}); sErr != nil {
					continue
				}
				fallbackMerged++
			}
		}

		if rmErr := os.Remove(c.ConflictAbsPath); rmErr != nil && !os.IsNotExist(rmErr) {
			continue
		}
		absorbed++
		s.resolveSQLiteMemoryConflict(c.ConflictRelPath)
	}

	if absorbed > 0 || fallbackMerged > 0 {
		_, _ = s.SyncFromDisk(ctx)
	}
	return absorbed, fallbackMerged, nil
}

func (s *Store) resolveSQLiteMemoryConflict(conflictRelPath string) {
	if s == nil || s.stateStore == nil || strings.TrimSpace(conflictRelPath) == "" {
		return
	}
	openConflicts, err := s.stateStore.ListSyncConflicts(false)
	if err != nil || len(openConflicts) == 0 {
		return
	}
	wantFull := "workspaces/" + strings.TrimPrefix(strings.TrimSpace(conflictRelPath), "workspaces/")
	for _, sc := range openConflicts {
		if strings.EqualFold(strings.TrimSpace(sc.ConflictPath), wantFull) || strings.EqualFold(strings.TrimSpace(sc.ConflictPath), strings.TrimSpace(conflictRelPath)) {
			_, _ = s.stateStore.ResolveSyncConflict(sc.ConflictID, "dream_merged")
		}
	}
}
