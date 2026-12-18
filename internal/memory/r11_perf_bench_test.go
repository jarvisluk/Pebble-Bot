package memory

import "testing"

const r11SampleMarkdown = `---
id: m_0195c1e29a1b
scope: global
bot_id: forge
project_id: pebble
kind: preference
title: Prefer concise commit messages
status: active
confidence: 0.92
pin: true
explicit: false
tags: [git, workflow, style]
evidence_count: 3
last_confirmed_at: 2026-12-17T10:00:00Z
created_at: 2026-12-01T08:30:00Z
updated_at: 2026-12-17T10:00:00Z
---
Always keep commit subjects short and imperative. Include benchmark deltas in perf commits.
`

func BenchmarkR11ParseMarkdownItem(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fm, body, ok := ParseMarkdownItem(r11SampleMarkdown)
		if !ok || fm.ID == "" || body == "" {
			b.Fatalf("ParseMarkdownItem failed: %v %+v", ok, fm)
		}
	}
}

func BenchmarkR11BuildFTSMatchQuery(b *testing.B) {
	q := `  "pebble-kit" syncer_manifest: fast-path, (benchmark) latency!  `
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := buildFTSMatchQuery(q, "AND")
		if out == "" {
			b.Fatal("empty query")
		}
	}
}

func BenchmarkR11HasShortToken(b *testing.B) {
	q := "pebble eventlog projection benchmark latency"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hasShortToken(q) {
			b.Fatal("unexpected short token")
		}
	}
}
