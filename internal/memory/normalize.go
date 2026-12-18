package memory

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// isValidMemoryProjectID matches `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`.
func isValidMemoryProjectID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	c0 := id[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func hasFoldSuffix(s, lowerSuffix string) bool {
	if len(s) < len(lowerSuffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(lowerSuffix):], lowerSuffix)
}

func NormalizeScope(scope, botID string) (string, error) {
	return NormalizeScopeWithProject(scope, botID, "")
}
func NormalizeScopeWithProject(scope, botID, projectID string) (string, error) {
	s, b, p := strings.ToLower(strings.TrimSpace(scope)), strings.TrimSpace(botID), strings.TrimSpace(projectID)
	switch s {
	case "":
		if p != "" && p != "*" {
			return ScopeProject, nil
		}
		if b != "" && b != "*" {
			return ScopeBot, nil
		}
		return ScopeGlobal, nil
	case ScopeGlobal:
		return ScopeGlobal, nil
	case ScopeBot:
		return ScopeBot, nil
	case ScopeProject:
		return ScopeProject, nil
	case ScopeAll:
		return ScopeAll, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidScope, scope)
	}
}
func NormalizeKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindProfile:
		return KindProfile
	case KindPreference, "pref":
		return KindPreference
	case KindRule, "policy", "constraint":
		return KindRule
	case KindDecision:
		return KindDecision
	case KindProcedure, "workflow", "runbook", "howto":
		return KindProcedure
	case KindReference, "ref", "link":
		return KindReference
	case KindEpisode, "event", "incident", "log":
		return KindEpisode
	case KindFact, "":
		return KindFact
	default:
		return KindFact
	}
}
func NormalizeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StatusCandidate:
		return StatusCandidate
	case StatusSuperseded:
		return StatusSuperseded
	case StatusArchived:
		return StatusArchived
	case StatusActive, "":
		return StatusActive
	default:
		return StatusActive
	}
}
func NormalizeAuthor(author string) string {
	switch strings.ToLower(strings.TrimSpace(author)) {
	case AuthorUser:
		return AuthorUser
	case AuthorDream:
		return AuthorDream
	case AuthorImport:
		return AuthorImport
	case AuthorMagpieImport:
		return AuthorMagpieImport
	case AuthorAgent, "":
		return AuthorAgent
	default:
		return AuthorAgent
	}
}
func NormalizeCoexistence(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case CoexistenceIsolated:
		return CoexistenceIsolated
	case CoexistencePebbleOnly:
		return CoexistencePebbleOnly
	case CoexistenceDual:
		return CoexistenceDual
	default:
		return CoexistenceAuto
	}
}
func NormalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen, out := make(map[string]bool, len(tags)), make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(strings.TrimPrefix(raw, "#"))
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key], out = true, append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func IsRecencyExempt(pin bool, kind string) bool {
	if pin {
		return true
	}
	switch kind {
	case KindRule, KindPreference, KindProfile:
		return true
	case KindFact, KindEpisode, KindDecision, KindProcedure, KindReference, "":
		return false
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindRule, KindPreference, KindProfile:
		return true
	default:
		return false
	}
}
func Slugify(text string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 36 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	return cmp.Or(slug, "note")
}
func DeriveTitle(title, text string) string {
	if t := strings.TrimSpace(title); t != "" {
		return truncateRunes(strings.Join(strings.Fields(t), " "), 96)
	}
	for _, line := range strings.Split(text, "\n") {
		clean := strings.TrimSpace(strings.TrimLeft(line, "#-*•> "))
		if clean == "" {
			continue
		}
		return truncateRunes(strings.Join(strings.Fields(clean), " "), 96)
	}
	return "Untitled memory"
}
func Fingerprint(scope, botID, title, text string) string {
	norm := normalizeForFingerprint(title + " " + text)
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(scope)) + "|" + strings.TrimSpace(botID) + "|" + norm))
	return hex.EncodeToString(h[:16])
}
func normalizeForFingerprint(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	hasAny := false
	pendingSpace := false
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				if pendingSpace && hasAny {
					b.WriteByte(' ')
				}
				b.WriteByte(c)
				hasAny = true
				pendingSpace = false
			} else if c >= 'A' && c <= 'Z' {
				if pendingSpace && hasAny {
					b.WriteByte(' ')
				}
				b.WriteByte(c + ('a' - 'A'))
				hasAny = true
				pendingSpace = false
			} else {
				pendingSpace = true
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		lr := unicode.ToLower(r)
		if unicode.IsLetter(lr) || unicode.IsNumber(lr) {
			if pendingSpace && hasAny {
				b.WriteByte(' ')
			}
			b.WriteRune(lr)
			hasAny = true
			pendingSpace = false
		} else {
			pendingSpace = true
		}
	}
	return b.String()
}
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "..."
}
func validateBotID(botID string) error {
	id := strings.TrimSpace(botID)
	if id == "" {
		return fmt.Errorf("%w: botId is required for bot scope", ErrInvalidRequest)
	}
	if id == "_shared" || strings.Contains(id, "/") || strings.Contains(id, `\`) || strings.Contains(id, "..") {
		return fmt.Errorf("%w: invalid botId %q", ErrInvalidRequest, botID)
	}
	return nil
}
func validateProjectID(projectID string) error {
	id := strings.TrimSpace(projectID)
	if id == "" {
		return fmt.Errorf("%w: projectId is required for project scope", ErrInvalidRequest)
	}
	if id != projectID || !isValidMemoryProjectID(id) || strings.Contains(id, "..") || strings.HasSuffix(id, ".") || hasFoldSuffix(id, ".git") || hasFoldSuffix(id, ".lock") {
		return fmt.Errorf("%w: invalid projectId %q", ErrInvalidRequest, projectID)
	}
	return nil
}
func (c Config) summary() ConfigSummary {
	maxChars := c.SnapshotMaxChars
	zzIf(maxChars <= 0, func() { maxChars = DefaultSnapshotMaxChars })
	provider, model := normalizeEmbedProvider(c.Semantic.Provider), strings.TrimSpace(c.Semantic.Model)
	if provider == EmbedProviderLocal {
		if p, ok := FindLocalEmbedPreset(c.Semantic.LocalModel); ok {
			model = p.ID
		} else {
			model = strings.TrimSpace(c.Semantic.LocalModel)
		}
	}
	return ConfigSummary{Coexistence: NormalizeCoexistence(c.Coexistence), SnapshotMaxChars: maxChars, DreamEnabled: c.DreamEnabled, DreamModel: strings.TrimSpace(c.DreamModel), SemanticEnabled: c.Semantic.Enabled, SemanticProvider: provider, SemanticBaseURL: strings.TrimSpace(c.Semantic.BaseURL), SemanticModel: model, SemanticHasKey: strings.TrimSpace(c.Semantic.APIKey) != ""}
}
func sliceLines(raw string, startLine, endLine int) (content string, outStart, outEnd, total int, truncated bool) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	zzIf(len(lines) > 0 && lines[len(lines)-1] == "", func() { lines = lines[:len(lines)-1] })
	if total = len(lines); total == 0 {
		return "", 0, 0, 0, false
	}
	s := startLine
	zzIf(s <= 0, func() { s = 1 })
	e := endLine
	zzIf(e <= 0 || e > total, func() { e = total })
	if s > total {
		return "", s, total, total, false
	}
	zzIf(e < s, func() { e = s })
	truncated = s > 1 || e < total
	return strings.Join(lines[s-1:e], "\n"), s, e, total, truncated
}
func countNonEmptyOrLines(s string) int {
	if s == "" {
		return 0
	}
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	trimmed := strings.TrimSuffix(norm, "\n")
	if trimmed == "" {
		return 0
	}
	return 1 + strings.Count(trimmed, "\n")
}
func randomShortID(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
func isWithinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel)
}
func isSafeDateString(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}
