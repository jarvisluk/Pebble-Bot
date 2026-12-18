package memory

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func r15BaselineRenderMarkdownItem(fm Frontmatter, body string) string {
	var b strings.Builder
	b.WriteString("---\n")
	writeField := func(k, v string) {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(r15BaselineFormatYAMLScalar(v))
		b.WriteByte('\n')
	}
	writeList := func(k string, items []string) {
		quoted := make([]string, len(items))
		for i, item := range items {
			quoted[i] = r15BaselineFormatYAMLScalar(item)
		}
		b.WriteString(k)
		b.WriteString(": [")
		b.WriteString(strings.Join(quoted, ", "))
		b.WriteString("]\n")
	}
	writeField("id", fm.ID)
	writeField("scope", fm.Scope)
	if fm.BotID != "" {
		writeField("bot_id", fm.BotID)
	}
	if fm.ProjectID != "" {
		writeField("project_id", fm.ProjectID)
	}
	writeField("kind", NormalizeKind(fm.Kind))
	writeField("title", fm.Title)
	writeField("status", NormalizeStatus(fm.Status))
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
		writeList("tags", tags)
	} else {
		b.WriteString("tags: []\n")
	}
	if fm.EvidenceCount > 0 {
		b.WriteString(fmt.Sprintf("evidence_count: %d\n", fm.EvidenceCount))
	}
	if bots := dedupeTrimmed(fm.EvidenceBots, DreamMaxEvidenceEntries); len(bots) > 0 {
		writeList("evidence_bots", bots)
	}
	if sessions := dedupeTrimmed(fm.EvidenceSessions, DreamMaxEvidenceEntries); len(sessions) > 0 {
		writeList("evidence_sessions", sessions)
	}
	if dates := dedupeTrimmed(fm.EvidenceDates, DreamMaxEvidenceEntries); len(dates) > 0 {
		writeList("evidence_dates", dates)
	}
	if fm.LastConfirmedAt != "" {
		writeField("last_confirmed_at", fm.LastConfirmedAt)
	}
	if fm.CreatedAt != "" {
		writeField("created_at", fm.CreatedAt)
	}
	if fm.UpdatedAt != "" {
		writeField("updated_at", fm.UpdatedAt)
	}
	if fm.ValidFrom != "" {
		writeField("valid_from", fm.ValidFrom)
	}
	if fm.ValidUntil != "" {
		writeField("valid_until", fm.ValidUntil)
	}
	if fm.SupersededBy != "" {
		writeField("superseded_by", fm.SupersededBy)
	}
	if fm.SourceSession != "" {
		writeField("source_session", fm.SourceSession)
	}
	if fm.SourceAuthor != "" {
		writeField("source_author", NormalizeAuthor(fm.SourceAuthor))
	}
	if fm.Why != "" {
		writeField("why", fm.Why)
	}
	b.WriteString("---\n\n")
	if trimmed := strings.TrimSpace(body); trimmed != "" {
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
	return b.String()
}

func r15BaselineFormatYAMLScalar(s string) string {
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

func sampleR15Frontmatter() (Frontmatter, string) {
	return Frontmatter{
		ID:               "mem_01j9abc123def456",
		Scope:            "project",
		BotID:            "assistant",
		ProjectID:        "bot-hub",
		Kind:             "decision",
		Title:            "Use WAL mode and batch projections for eventlog",
		Status:           "active",
		Confidence:       0.92,
		Pin:              true,
		Explicit:         true,
		Tags:             []string{"sqlite", "performance", "sync", "wal-mode"},
		EvidenceCount:    4,
		EvidenceBots:     []string{"assistant", "reviewer"},
		EvidenceSessions: []string{"sess-1", "sess-2", "sess-3"},
		EvidenceDates:    []string{"2026-12-16", "2026-12-17", "2026-12-18"},
		LastConfirmedAt:  "2026-12-18T06:00:00Z",
		CreatedAt:        "2026-12-15T10:00:00Z",
		UpdatedAt:        "2026-12-18T06:00:00Z",
		SourceSession:    "sess-3",
		SourceAuthor:     "user",
		Why:              "Avoids write lock contention during concurrent portable sync bursts",
	}, "Keep SQLite write transactions minimal by precomputing canonical digests outside locks."
}

func TestR15RenderMarkdownItemParity(t *testing.T) {
	fm, body := sampleR15Frontmatter()
	want := r15BaselineRenderMarkdownItem(fm, body)
	got := RenderMarkdownItem(fm, body)
	if got != want {
		t.Fatalf("RenderMarkdownItem mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
	for _, s := range []string{"", "true", "FALSE", "null", "~", "123", "-3.14", "NaN", "Inf", "a:b", " padded", "plain-token"} {
		if formatYAMLScalar(s) != r15BaselineFormatYAMLScalar(s) {
			t.Fatalf("formatYAMLScalar(%q) = %q, want %q", s, formatYAMLScalar(s), r15BaselineFormatYAMLScalar(s))
		}
	}
}

func BenchmarkR15RenderMarkdownItem_Baseline(b *testing.B) {
	fm, body := sampleR15Frontmatter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r15BaselineRenderMarkdownItem(fm, body)
	}
}

func BenchmarkR15RenderMarkdownItem_Optimized(b *testing.B) {
	fm, body := sampleR15Frontmatter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderMarkdownItem(fm, body)
	}
}
