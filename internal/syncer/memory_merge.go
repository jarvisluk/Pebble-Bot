package syncer

import (
	"bytes"
	"path"
	"sort"
	"strings"
	"time"
)

// IsDailyLogRelPath reports whether relPath is a Pebble daily memory log under
// workspaces/<bot>/memory/daily/*.md, workspaces/_shared/memory/daily/*.md, or
// workspaces/_shared/projects/<proj>/memory/daily/*.md.
func IsDailyLogRelPath(relPath string) bool {
	clean := strings.ToLower(cleanSyncRelPath(relPath))
	if !strings.HasPrefix(clean, "workspaces/") || !strings.HasSuffix(clean, ".md") {
		return false
	}
	base := path.Base(clean)
	if strings.HasPrefix(base, ".") || containsFold(base, ".conflict-") {
		return false
	}
	return strings.Contains(clean, "/memory/daily/")
}

// IsCoreMemoryItemRelPath reports whether relPath is a core memory item file
// under workspaces/.../memory/items/*.md.
func IsCoreMemoryItemRelPath(relPath string) bool {
	clean := strings.ToLower(cleanSyncRelPath(relPath))
	if !strings.HasPrefix(clean, "workspaces/") || !strings.HasSuffix(clean, ".md") {
		return false
	}
	base := path.Base(clean)
	if strings.HasPrefix(base, ".") || containsFold(base, ".conflict-") {
		return false
	}
	return strings.Contains(clean, "/memory/items/")
}

type dailyLogSection struct {
	timestampKey string
	canonical    string
	raw          string
}

type parsedDailyLog struct {
	title    string
	preamble []string
	sections []dailyLogSection
}

func parseDailyLogMarkdown(data []byte) parsedDailyLog {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var out parsedDailyLog
	inSections := false
	var curLines []string
	flushSection := func() {
		if len(curLines) == 0 {
			return
		}
		block := strings.TrimSpace(strings.Join(curLines, "\n"))
		curLines = nil
		if block == "" {
			return
		}
		firstLine := block
		if nl := strings.IndexByte(block, '\n'); nl >= 0 {
			firstLine = block[:nl]
		}
		out.sections = append(out.sections, dailyLogSection{
			timestampKey: extractDailySectionTimestampKey(firstLine),
			canonical:    normalizeDailyEntryKey(block),
			raw:          block,
		})
	}

	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if !inSections {
			if strings.HasPrefix(trimmed, "# ") && out.title == "" {
				out.title = strings.TrimSpace(trimmed)
				continue
			}
			if strings.HasPrefix(trimmed, "## ") {
				inSections = true
				curLines = append(curLines, trimmed)
				continue
			}
			if t := strings.TrimSpace(trimmed); t != "" {
				out.preamble = append(out.preamble, trimmed)
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			flushSection()
			curLines = append(curLines, trimmed)
			continue
		}
		curLines = append(curLines, trimmed)
	}
	flushSection()
	return out
}

func normalizeDailyEntryKey(block string) string {
	lines := strings.Split(strings.ReplaceAll(block, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, l := range lines {
		cleaned = append(cleaned, strings.TrimRight(l, " \t"))
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

// extractDailySectionTimestampKey extracts a sortable HH:MM(:SS) or RFC3339
// timestamp prefix from a "## " daily log heading when present; otherwise
// returns "~" so undated sections sort deterministically after dated ones.
func extractDailySectionTimestampKey(heading string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(heading), "##"))
	if s == "" {
		return "~"
	}
	tok := s
	if sp := strings.IndexAny(s, " \t"); sp > 0 {
		tok = s[:sp]
	}
	tok = strings.Trim(tok, "[]()")
	// Check HH:MM or HH:MMZ or HH:MM:SS or HH:MM:SSZ
	if len(tok) >= 5 && isDigit(tok[0]) && isDigit(tok[1]) && tok[2] == ':' && isDigit(tok[3]) && isDigit(tok[4]) {
		hhmm := tok[:5]
		if len(tok) >= 8 && tok[5] == ':' && isDigit(tok[6]) && isDigit(tok[7]) {
			return tok[:8]
		}
		return hhmm + ":00"
	}
	// Check YYYY-MM-DDTHH:MM:SS...
	if len(tok) >= 19 && tok[4] == '-' && tok[7] == '-' && (tok[10] == 'T' || tok[10] == 't') {
		if t, err := time.Parse(time.RFC3339Nano, tok); err == nil {
			return t.UTC().Format("15:04:05.000000000")
		}
		if t, err := time.Parse(time.RFC3339, tok); err == nil {
			return t.UTC().Format("15:04:05.000000000")
		}
	}
	return "~"
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// MergeDailyLogMarkdown performs a commutative, associative, idempotent merge
// of two concurrent versions of a daily memory log file. Every entry from both
// versions is preserved without silent overwrite, exact duplicates are removed,
// and entries are ordered deterministically by timestamp then canonical text.
func MergeDailyLogMarkdown(localData, remoteData []byte, relPath string) []byte {
	a := parseDailyLogMarkdown(localData)
	b := parseDailyLogMarkdown(remoteData)

	title := a.title
	if title == "" {
		title = b.title
	} else if b.title != "" && b.title < title {
		// Deterministic tie-break for commutativity if two hosts somehow had different H1 headers.
		title = b.title
	}
	if title == "" {
		base := strings.TrimSuffix(path.Base(cleanSyncRelPath(relPath)), path.Ext(path.Base(cleanSyncRelPath(relPath))))
		if base != "" {
			title = "# Daily Log " + base
		}
	}

	// Merge and deduplicate any loose preamble lines deterministically.
	preambleSet := make(map[string]string, len(a.preamble)+len(b.preamble))
	for _, line := range a.preamble {
		k := strings.TrimSpace(line)
		if k != "" {
			preambleSet[k] = line
		}
	}
	for _, line := range b.preamble {
		k := strings.TrimSpace(line)
		if k != "" {
			if _, exists := preambleSet[k]; !exists {
				preambleSet[k] = line
			}
		}
	}
	var preambleLines []string
	if len(preambleSet) > 0 {
		preambleLines = make([]string, 0, len(preambleSet))
		for _, v := range preambleSet {
			preambleLines = append(preambleLines, v)
		}
		sort.Strings(preambleLines)
	}

	// Merge and deduplicate ## sections deterministically.
	secByKey := make(map[string]dailyLogSection, len(a.sections)+len(b.sections))
	for _, sec := range a.sections {
		secByKey[sec.canonical] = sec
	}
	for _, sec := range b.sections {
		if _, exists := secByKey[sec.canonical]; !exists {
			secByKey[sec.canonical] = sec
		}
	}
	sections := make([]dailyLogSection, 0, len(secByKey))
	for _, sec := range secByKey {
		sections = append(sections, sec)
	}
	sort.Slice(sections, func(i, j int) bool {
		if sections[i].timestampKey != sections[j].timestampKey {
			return sections[i].timestampKey < sections[j].timestampKey
		}
		return sections[i].canonical < sections[j].canonical
	})

	var buf bytes.Buffer
	if title != "" {
		buf.WriteString(title)
		buf.WriteByte('\n')
	}
	if len(preambleLines) > 0 {
		if buf.Len() > 0 {
			buf.WriteByte('\n')
		}
		for _, line := range preambleLines {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	for _, sec := range sections {
		if buf.Len() > 0 {
			buf.WriteByte('\n')
		}
		buf.WriteString(sec.raw)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// TagCoreMemoryConflictCopy annotates a core memory conflict copy's YAML
// frontmatter with conflict metadata and the "sync-conflict" tag so Dreaming
// can deterministically discover, absorb, deduplicate, and resolve it without
// ever silently dropping concurrent edits.
func TagCoreMemoryConflictCopy(raw []byte, canonicalRelPath, sourceHost string, detectedAt time.Time) []byte {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if detectedAt.IsZero() {
		detectedAt = time.Now().UTC()
	} else {
		detectedAt = detectedAt.UTC()
	}
	ts := detectedAt.Format(time.RFC3339)
	host := strings.TrimSpace(sourceHost)
	if host == "" {
		host = "peer"
	}
	canon := cleanSyncRelPath(canonicalRelPath)

	if !strings.HasPrefix(text, "---\n") {
		var b strings.Builder
		b.WriteString("---\n")
		b.WriteString("status: conflict\n")
		b.WriteString("tags: [sync-conflict]\n")
		b.WriteString("conflict_of: \"" + escapeYAMLString(canon) + "\"\n")
		b.WriteString("conflict_source_host: \"" + escapeYAMLString(host) + "\"\n")
		b.WriteString("conflict_detected_at: \"" + ts + "\"\n")
		b.WriteString("---\n\n")
		b.WriteString(strings.TrimLeft(text, "\n"))
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		return []byte(b.String())
	}

	rest := text[4:]
	endIdx := strings.Index(rest, "\n---\n")
	tailStart := 0
	var fmBlock string
	if endIdx >= 0 {
		fmBlock = rest[:endIdx]
		tailStart = endIdx + 5
	} else if strings.HasSuffix(rest, "\n---") {
		fmBlock = rest[:len(rest)-4]
		tailStart = len(rest)
	} else {
		// Malformed frontmatter; prepend clean metadata block.
		return TagCoreMemoryConflictCopy([]byte("\n"+text), canonicalRelPath, sourceHost, detectedAt)
	}

	lines := strings.Split(fmBlock, "\n")
	outLines := make([]string, 0, len(lines)+4)
	hasTags := false
	inTagsList := false
	hasSyncConflictTag := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if inTagsList {
			if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && strings.HasPrefix(trimmed, "-") {
				val := strings.Trim(strings.TrimSpace(trimmed[1:]), `"'`)
				if strings.EqualFold(val, "sync-conflict") {
					hasSyncConflictTag = true
				}
				outLines = append(outLines, line)
				continue
			}
			if !hasSyncConflictTag {
				outLines = append(outLines, "  - sync-conflict")
				hasSyncConflictTag = true
			}
			inTagsList = false
		}
		// Replace any pre-existing conflict_* keys so repeated tagging stays idempotent.
		if strings.HasPrefix(lower, "conflict_of:") || strings.HasPrefix(lower, "conflict_source_host:") || strings.HasPrefix(lower, "conflict_detected_at:") {
			continue
		}
		if strings.HasPrefix(lower, "tags:") {
			hasTags = true
			val := strings.TrimSpace(line[strings.IndexByte(line, ':')+1:])
			if val == "" {
				inTagsList = true
				outLines = append(outLines, line)
				continue
			}
			if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
				inner := strings.TrimSpace(val[1 : len(val)-1])
				if inner == "" {
					outLines = append(outLines, "tags: [sync-conflict]")
				} else if containsFold(inner, "sync-conflict") {
					outLines = append(outLines, line)
				} else {
					outLines = append(outLines, "tags: ["+inner+", sync-conflict]")
				}
				hasSyncConflictTag = true
				continue
			}
			if containsFold(val, "sync-conflict") {
				outLines = append(outLines, line)
			} else {
				outLines = append(outLines, "tags: ["+val+", sync-conflict]")
			}
			hasSyncConflictTag = true
			continue
		}
		outLines = append(outLines, line)
	}
	if inTagsList && !hasSyncConflictTag {
		outLines = append(outLines, "  - sync-conflict")
		hasSyncConflictTag = true
	}
	if !hasTags {
		outLines = append(outLines, "tags: [sync-conflict]")
	}
	outLines = append(outLines,
		"conflict_of: \""+escapeYAMLString(canon)+"\"",
		"conflict_source_host: \""+escapeYAMLString(host)+"\"",
		"conflict_detected_at: \""+ts+"\"",
	)

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(strings.Join(outLines, "\n"))
	b.WriteString("\n---\n")
	b.WriteString(rest[tailStart:])
	return []byte(b.String())
}

func escapeYAMLString(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return s
}
