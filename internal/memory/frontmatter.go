package memory

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Frontmatter struct {
	ID, Scope, BotID, ProjectID, Kind, Title, Status                                                             string
	Confidence                                                                                                   float64
	Pin, Explicit                                                                                                bool
	Tags                                                                                                         []string
	EvidenceCount                                                                                                int
	EvidenceBots, EvidenceSessions, EvidenceDates                                                                []string
	LastConfirmedAt, CreatedAt, UpdatedAt, ValidFrom, ValidUntil, SupersededBy, SourceSession, SourceAuthor, Why string
}

func ParseMarkdownItem(raw string) (Frontmatter, string, bool) {
	normalized := raw
	if strings.IndexByte(raw, '\r') >= 0 {
		normalized = strings.ReplaceAll(raw, "\r\n", "\n")
	}
	if !strings.HasPrefix(normalized, "---\n") {
		return Frontmatter{}, strings.TrimSpace(normalized), false
	}
	rest := normalized[4:]
	endIdx, bodyStart, fmBlock := strings.Index(rest, "\n---\n"), 0, ""
	if endIdx >= 0 {
		fmBlock, bodyStart = rest[:endIdx], endIdx+5
	} else if strings.HasSuffix(rest, "\n---") {
		fmBlock, bodyStart = rest[:len(rest)-4], len(rest)
	} else {
		return Frontmatter{}, strings.TrimSpace(normalized), false
	}
	fm, body := parseFrontmatterBlock(fmBlock), strings.TrimSpace(rest[bodyStart:])
	return fm, body, true
}

func lowerTrimmedASCIIKey(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func parseFrontmatterBlock(block string) Frontmatter {
	var fm Frontmatter
	fm.Confidence = DefaultConfidence
	activeListKey := ""
	rest := block
	for {
		var rawLine string
		nl := strings.IndexByte(rest, '\n')
		if nl < 0 {
			rawLine = rest
		} else {
			rawLine = rest[:nl]
		}
		trimmed := strings.TrimSpace(rawLine)
		if trimmed != "" && trimmed[0] != '#' {
			if rawLine[0] == ' ' || rawLine[0] == '\t' {
				if trimmed[0] == '-' {
					if val := parseYAMLScalar(strings.TrimSpace(trimmed[1:])); val != "" {
						switch activeListKey {
						case "tags":
							fm.Tags = append(fm.Tags, val)
						case "evidence_bots", "evidencebots":
							fm.EvidenceBots = append(fm.EvidenceBots, val)
						case "evidence_sessions", "evidencesessions":
							fm.EvidenceSessions = append(fm.EvidenceSessions, val)
						case "evidence_dates", "evidencedates":
							fm.EvidenceDates = append(fm.EvidenceDates, val)
						}
					}
				}
			} else {
				activeListKey = ""
				if colonIdx := strings.IndexByte(rawLine, ':'); colonIdx > 0 {
					key, rawVal := lowerTrimmedASCIIKey(rawLine[:colonIdx]), strings.TrimSpace(rawLine[colonIdx+1:])
					switch key {
					case "id":
						fm.ID = parseYAMLScalar(rawVal)
					case "scope":
						fm.Scope = parseYAMLScalar(rawVal)
					case "bot_id", "botid":
						fm.BotID = parseYAMLScalar(rawVal)
					case "project_id", "projectid":
						fm.ProjectID = parseYAMLScalar(rawVal)
					case "kind":
						fm.Kind = parseYAMLScalar(rawVal)
					case "title":
						fm.Title = parseYAMLScalar(rawVal)
					case "status":
						fm.Status = parseYAMLScalar(rawVal)
					case "confidence":
						if f, err := strconv.ParseFloat(parseYAMLScalar(rawVal), 64); err == nil {
							fm.Confidence = f
						}
					case "pin", "pinned":
						fm.Pin = strings.EqualFold(parseYAMLScalar(rawVal), "true")
					case "explicit":
						fm.Explicit = strings.EqualFold(parseYAMLScalar(rawVal), "true")
					case "tags":
						if rawVal == "" {
							activeListKey = "tags"
						} else {
							fm.Tags = append(fm.Tags, parseYAMLList(rawVal)...)
						}
					case "evidence_count", "evidencecount":
						if n, err := strconv.Atoi(parseYAMLScalar(rawVal)); err == nil && n > 0 {
							fm.EvidenceCount = n
						}
					case "evidence_bots", "evidencebots":
						if rawVal == "" {
							activeListKey = key
						} else {
							fm.EvidenceBots = append(fm.EvidenceBots, parseYAMLList(rawVal)...)
						}
					case "evidence_sessions", "evidencesessions":
						if rawVal == "" {
							activeListKey = key
						} else {
							fm.EvidenceSessions = append(fm.EvidenceSessions, parseYAMLList(rawVal)...)
						}
					case "evidence_dates", "evidencedates":
						if rawVal == "" {
							activeListKey = key
						} else {
							fm.EvidenceDates = append(fm.EvidenceDates, parseYAMLList(rawVal)...)
						}
					case "last_confirmed_at", "lastconfirmedat":
						fm.LastConfirmedAt = parseYAMLScalar(rawVal)
					case "created_at", "created":
						fm.CreatedAt = parseYAMLScalar(rawVal)
					case "updated_at", "updated":
						fm.UpdatedAt = parseYAMLScalar(rawVal)
					case "valid_from", "validfrom":
						fm.ValidFrom = parseYAMLScalar(rawVal)
					case "valid_until", "validuntil":
						fm.ValidUntil = parseYAMLScalar(rawVal)
					case "superseded_by", "supersededby":
						fm.SupersededBy = parseYAMLScalar(rawVal)
					case "source_session", "sourcesession":
						fm.SourceSession = parseYAMLScalar(rawVal)
					case "source_author", "sourceauthor", "origin":
						fm.SourceAuthor = parseYAMLScalar(rawVal)
					case "why":
						fm.Why = parseYAMLScalar(rawVal)
					default:
						if rawVal == "" {
							activeListKey = key
						}
					}
				}
			}
		}
		if nl < 0 {
			break
		}
		rest = rest[nl+1:]
	}
	if len(fm.Tags) > 0 {
		fm.Tags = NormalizeTags(fm.Tags)
	}
	if len(fm.EvidenceBots) > 0 {
		fm.EvidenceBots = dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries)
	}
	if len(fm.EvidenceSessions) > 0 {
		fm.EvidenceSessions = dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries)
	}
	if len(fm.EvidenceDates) > 0 {
		fm.EvidenceDates = dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries)
	}
	return fm
}
func RenderMarkdownItem(fm Frontmatter, body string) string {
	var b strings.Builder
	b.WriteString("---\n")
	writeYAMLField(&b, "id", fm.ID)
	writeYAMLField(&b, "scope", fm.Scope)
	if fm.BotID != "" {
		writeYAMLField(&b, "bot_id", fm.BotID)
	}
	if fm.ProjectID != "" {
		writeYAMLField(&b, "project_id", fm.ProjectID)
	}
	writeYAMLField(&b, "kind", NormalizeKind(fm.Kind))
	writeYAMLField(&b, "title", fm.Title)
	writeYAMLField(&b, "status", NormalizeStatus(fm.Status))
	conf := fm.Confidence
	if conf <= 0 {
		conf = DefaultConfidence
	}
	b.WriteString(fmt.Sprintf("confidence: %s\n", strconv.FormatFloat(conf, 'f', -1, 64)))
	if fm.Pin {
		b.WriteString("pin: true\n")
	} else {
		b.WriteString("pin: false\n")
	}
	if fm.Explicit {
		b.WriteString("explicit: true\n")
	}
	if tags := NormalizeTags(fm.Tags); len(tags) > 0 {
		writeYAMLStringList(&b, "tags", tags)
	} else {
		b.WriteString("tags: []\n")
	}
	if fm.EvidenceCount > 0 {
		b.WriteString(fmt.Sprintf("evidence_count: %d\n", fm.EvidenceCount))
	}
	if bots := dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries); len(bots) > 0 {
		writeYAMLStringList(&b, "evidence_bots", bots)
	}
	if sessions := dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries); len(sessions) > 0 {
		writeYAMLStringList(&b, "evidence_sessions", sessions)
	}
	if dates := dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries); len(dates) > 0 {
		writeYAMLStringList(&b, "evidence_dates", dates)
	}
	if fm.LastConfirmedAt != "" {
		writeYAMLField(&b, "last_confirmed_at", fm.LastConfirmedAt)
	}
	if fm.CreatedAt != "" {
		writeYAMLField(&b, "created_at", fm.CreatedAt)
	}
	if fm.UpdatedAt != "" {
		writeYAMLField(&b, "updated_at", fm.UpdatedAt)
	}
	if fm.ValidFrom != "" {
		writeYAMLField(&b, "valid_from", fm.ValidFrom)
	}
	if fm.ValidUntil != "" {
		writeYAMLField(&b, "valid_until", fm.ValidUntil)
	}
	if fm.SupersededBy != "" {
		writeYAMLField(&b, "superseded_by", fm.SupersededBy)
	}
	if fm.SourceSession != "" {
		writeYAMLField(&b, "source_session", fm.SourceSession)
	}
	if fm.SourceAuthor != "" {
		writeYAMLField(&b, "source_author", NormalizeAuthor(fm.SourceAuthor))
	}
	if fm.Why != "" {
		writeYAMLField(&b, "why", fm.Why)
	}
	b.WriteString("---\n\n")
	if trimmed := strings.TrimSpace(body); trimmed != "" {
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
	return b.String()
}
func writeYAMLField(b *strings.Builder, key, val string) {
	b.WriteString(key)
	b.WriteString(": ")
	b.WriteString(formatYAMLScalar(val))
	b.WriteByte('\n')
}
func writeYAMLStringList(b *strings.Builder, key string, items []string) {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = formatYAMLScalar(item)
	}
	b.WriteString(key)
	b.WriteString(": [")
	b.WriteString(strings.Join(quoted, ", "))
	b.WriteString("]\n")
}
func formatYAMLScalar(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || strings.ContainsAny(s, ":#[]{}\n\r\t\"'&*!|>%@`?,") || strings.EqualFold(s, "true") || strings.EqualFold(s, "false") || strings.EqualFold(s, "null") || strings.EqualFold(s, "~")
	if !needsQuote {
		if _, err := strconv.ParseFloat(s, 64); err == nil {
			needsQuote = true
		}
	}
	if !needsQuote {
		return s
	}
	return strconv.Quote(s)
}
func parseYAMLScalar(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "null" || s == "~" {
		return ""
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if unq, err := strconv.Unquote(s); err == nil {
			return unq
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
func parseYAMLList(raw string) []string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		val := parseYAMLScalar(s)
		if val == "" {
			return nil
		}
		return []string{val}
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	inDouble, inSingle := false, false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		switch {
		case inDouble:
			cur.WriteByte(c)
			if c == '\\' && i+1 < len(inner) {
				i++
				cur.WriteByte(inner[i])
			} else if c == '"' {
				inDouble = false
			}
		case inSingle:
			cur.WriteByte(c)
			if c == '\'' {
				if i+1 < len(inner) && inner[i+1] == '\'' {
					i++
					cur.WriteByte(inner[i])
				} else {
					inSingle = false
				}
			}
		case c == '"':
			inDouble = true
			cur.WriteByte(c)
		case c == '\'':
			inSingle = true
			cur.WriteByte(c)
		case c == ',':
			if v := parseYAMLScalar(cur.String()); v != "" {
				out = append(out, v)
			}
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if v := parseYAMLScalar(cur.String()); v != "" {
		out = append(out, v)
	}
	return out
}
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pebble-mem-*.tmp")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
