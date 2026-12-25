package memory

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newBenchStore(b *testing.B, itemCount int) (*Store, string) {
	b.Helper()
	tmp := b.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		b.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	cfg := Config{
		MagpieConfigDir: filepath.Join(tmp, "nonexistent-magpie"),
	}
	ms, err := NewStore(wsDir, st, cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(ms.Close)

	fixedNow := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return fixedNow }

	ctx := context.Background()
	userMD := "# User Profile\n\n- Name: Alex Chen\n- Timezone: Asia/Shanghai\n- Prefers concise Go code and fast local tests.\n"
	if err := os.WriteFile(filepath.Join(wsDir, "_shared", "USER.md"), []byte(userMD), 0o644); err != nil {
		b.Fatal(err)
	}
	if _, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global Memory\n\n- Always run race detector before release.\n- Keep SQLite WAL enabled.\n"); err != nil {
		b.Fatal(err)
	}
	if _, err := ms.WriteIndexFor(ctx, ScopeProject, "", "proj1", "# Project Memory\n\n- API versioning uses /v2 prefix.\n"); err != nil {
		b.Fatal(err)
	}
	if _, err := ms.WriteIndex(ctx, ScopeBot, "alpha", "# Alpha Bot Memory\n\n- Primary triage bot for backend incidents.\n"); err != nil {
		b.Fatal(err)
	}

	// Seed recent daily logs.
	for _, dateStr := range []string{"2026-12-17", "2026-12-16"} {
		dailyPath := filepath.Join(wsDir, "alpha", "memory", "daily", dateStr+".md")
		dailyBody := fmt.Sprintf("# Daily Log %s\n\n## 09:00Z Morning triage\nReviewed alerts and latency graphs.\n\n## 11:30Z Release prep\nVerified staging checks.\n", dateStr)
		if err := AtomicWriteFile(dailyPath, []byte(dailyBody), 0o644); err != nil {
			b.Fatal(err)
		}
	}

	// Seed memory items directly on disk and sync once for fast benchmark setup.
	topics := []string{"deployment", "database", "caching", "monitoring", "routing", "testing", "security", "indexing"}
	for i := range itemCount {
		scope := ScopeGlobal
		dir := filepath.Join(wsDir, "_shared", "memory", "items")
		botID := ""
		if i%3 == 1 {
			scope = ScopeBot
			botID = "alpha"
			dir = filepath.Join(wsDir, "alpha", "memory", "items")
		}
		topic := topics[i%len(topics)]
		fm := Frontmatter{
			ID:        fmt.Sprintf("mem_bench_%04d", i),
			Scope:     scope,
			BotID:     botID,
			Kind:      KindFact,
			Title:     fmt.Sprintf("Guideline %d for %s operations", i, topic),
			Status:    StatusActive,
			Pin:       i < 3,
			Tags:      []string{topic, "ops"},
			CreatedAt: fixedNow.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339),
			UpdatedAt: fixedNow.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339),
		}
		body := fmt.Sprintf("Operational guideline #%d covering %s procedures, latency budgets, rollback checklists, and verification steps for service cluster %d.", i, topic, i%7)
		p := filepath.Join(dir, fmt.Sprintf("item-%04d.md", i))
		if err := AtomicWriteFile(p, []byte(RenderMarkdownItem(fm, body)), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}
	return ms, wsDir
}

func BenchmarkBuildSnapshot(b *testing.B) {
	ms, _ := newBenchStore(b, 30)
	ctx := context.Background()
	opts := SnapshotOpts{
		BotID:     "alpha",
		ProjectID: "proj1",
		Harness:   "claude",
		MaxChars:  4000,
	}
	// Warm caches (diskCache, magpieCache, etc.).
	snap, err := ms.BuildSnapshot(ctx, opts)
	if err != nil || snap == "" {
		b.Fatalf("warmup BuildSnapshot failed: len=%d err=%v", len(snap), err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := ms.BuildSnapshot(ctx, opts)
		if err != nil || out == "" {
			b.Fatalf("BuildSnapshot failed: err=%v", err)
		}
	}
}

func BenchmarkContainsSecretClean(b *testing.B) {
	note := strings.Repeat(
		"## Architecture Notes\n\n"+
			"The service routes HTTP traffic through Envoy to Go workers backed by SQLite WAL. "+
			"We keep configuration in YAML files and validate every deployment against latency SLOs, "+
			"error budgets, and automated smoke tests before promoting to production.\n\n",
		10,
	)
	if kind, ok := ContainsSecret(note); ok {
		b.Fatalf("unexpected secret match: %s", kind)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, ok := ContainsSecret(note); ok {
			b.Fatal("unexpected match")
		}
	}
}

func BenchmarkFindSimilar(b *testing.B) {
	ms, _ := newBenchStore(b, 150)
	ctx := context.Background()
	title := "Deployment rollback checklist"
	text := "Operational guideline covering deployment procedures, latency budgets, and automated rollback checks."
	// Warm caches.
	if _, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "deployment", Limit: 5}); err != nil {
		b.Fatal(err)
	}
	if _, err := ms.FindSimilar(ctx, ScopeGlobal, "", title, text, 5); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := ms.FindSimilar(ctx, ScopeGlobal, "", title, text, 5); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBrowseSearch(b *testing.B) {
	ms, _ := newBenchStore(b, 150)
	ctx := context.Background()
	opts := SearchOpts{
		Scope:   ScopeAll,
		BotID:   "alpha",
		Limit:   30,
		Compact: true,
	}
	// Warm caches.
	if _, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "deployment", Limit: 5}); err != nil {
		b.Fatal(err)
	}
	if res, err := ms.Search(ctx, opts); err != nil || len(res.Items) == 0 {
		b.Fatalf("warmup BrowseSearch failed: res=%+v err=%v", res, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res, err := ms.Search(ctx, opts)
		if err != nil || len(res.Items) == 0 {
			b.Fatalf("BrowseSearch failed: err=%v", err)
		}
	}
}

func TestSecretGuardPrefilterEquivalence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		text     string
		wantKind string
		wantHit  bool
	}{
		{"empty", "", "", false},
		{"short", "sk-12345", "", false},
		{"clean_prose", "Deploy service with blue-green strategy; port: 8080, env=prod.", "", false},
		{"private_key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA", "private_key", true},
		{"anthropic", "key is sk-ant-api03-abcdefghijklmnopqrst", "anthropic_key", true},
		{"openai", "token sk-proj-ABCDEFGHIJKLMNOPQRSTUVWXYZ1234", "openai_key", true},
		{"stripe", "live rk_live_1234567890abcdef12", "stripe_key", true},
		{"github_ghp", "ghp_1234567890abcdefghij1234567890", "github_token", true},
		{"github_ghr", "ghr_1234567890abcdefghij1234567890", "github_token", true},
		{"github_pat", "github_pat_1234567890_abcdefghij123456", "github_pat", true},
		{"google_api", "AIzaSyD-1234567890abcdefghijklmno", "google_api_key", true},
		{"tavily", "tvly-1234567890abcdef12", "tavily_key", true},
		{"aws_akia", "AKIAIOSFODNN7QWERTYU", "aws_access_key", true},
		{"aws_asia", "ASIAIOSFODNN7QWERTYU", "aws_access_key", true},
		{"slack", "xoxb-123456789012-abcdefgh", "slack_token", true},
		{"telegram", "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ12345", "telegram_token", true},
		{"bearer_mixed_case", "Authorization: bEaReR AbCdEfGhIjKlMnOpQrStUvWxYz", "bearer_token", true},
		{"cred_colon", "API_KEY: aB3dE6gH9jK2mN5pQ8rS", "credential_assignment", true},
		{"cred_equals", "Passwd = aB3dE6gH9jK2mN5pQ8rS", "credential_assignment", true},
		{"placeholder_ignored", "api_key=your_api_key_placeholder_12345", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotKind, gotHit := ContainsSecret(tc.text)
			if gotHit != tc.wantHit || gotKind != tc.wantKind {
				t.Fatalf("ContainsSecret(%q) = (%q, %v), want (%q, %v)", tc.text, gotKind, gotHit, tc.wantKind, tc.wantHit)
			}
		})
	}
}

func TestSnapshotCacheInvalidationAndConcurrency(t *testing.T) {
	t.Parallel()
	ms, _, wsDir := newFileBackedTestStore(t, Config{})
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return fixedNow }

	userPath := filepath.Join(wsDir, "_shared", "USER.md")
	tbMust(t, os.MkdirAll(filepath.Dir(userPath), 0o755))
	tbMust(t, os.WriteFile(userPath, []byte("USER_V1_MARKER"), 0o644))
	_, err := ms.WriteIndex(ctx, ScopeGlobal, "", "# Global\n- GLOBAL_V1_MARKER\n")
	tbMust(t, err)

	opts := SnapshotOpts{BotID: "alpha", MaxChars: 4000, Now: fixedNow}
	s1, err := ms.BuildSnapshot(ctx, opts)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(s1, "USER_V1_MARKER") || !strings.Contains(s1, "GLOBAL_V1_MARKER"), "unexpected initial snapshot: %s", s1)

	// Second call hits snapshotCache and returns identical output.
	s2, err := ms.BuildSnapshot(ctx, opts)
	tbMust(t, err)
	tbFailIf(t, s2 != s1, "cached snapshot diverged")

	// External edit to _shared/USER.md must immediately invalidate snapshotCache.
	tbMust(t, os.WriteFile(userPath, []byte("USER_V2_UPDATED_MARKER"), 0o644))
	s3, err := ms.BuildSnapshot(ctx, opts)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(s3, "USER_V2_UPDATED_MARKER") || strings.Contains(s3, "USER_V1_MARKER"), "USER.md update not reflected: %s", s3)

	// WriteIndex must immediately invalidate snapshotCache.
	_, err = ms.WriteIndex(ctx, ScopeGlobal, "", "# Global\n- GLOBAL_V2_MARKER\n")
	tbMust(t, err)
	s4, err := ms.BuildSnapshot(ctx, opts)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(s4, "GLOBAL_V2_MARKER") || strings.Contains(s4, "GLOBAL_V1_MARKER"), "WriteIndex update not reflected: %s", s4)

	// Two-days-ago daily log cutoff is quantized to the UTC calendar date boundary (no intra-day churn).
	dailyPath := filepath.Join(wsDir, "alpha", "memory", "daily", "2026-12-15.md")
	tbMust(t, AtomicWriteFile(dailyPath, []byte("# Daily Log 2026-12-15\n\n## Cutoff Boundary Heading\nDetails.\n"), 0o644))
	modTime := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	tbMust(t, os.Chtimes(dailyPath, modTime, modTime))

	// At 12:00Z on Dec 17, 2026-12-15 is within the UTC 48h calendar window -> included.
	sBefore, err := ms.BuildSnapshot(ctx, opts)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(sBefore, "Cutoff Boundary Heading"), "expected 2-day-old log on Dec 17 UTC to be included: %s", sBefore)

	// At 14:00Z on Dec 17 (same UTC date!), remains included (no intra-day cache churn).
	optsSameDay := opts
	optsSameDay.Now = time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	sSameDay, err := ms.BuildSnapshot(ctx, optsSameDay)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(sSameDay, "Cutoff Boundary Heading"), "expected 2-day-old log to remain included on same UTC date: %s", sSameDay)

	// On Dec 18 00:00Z (next UTC date), 2026-12-15 falls outside the UTC date window -> excluded.
	optsNextDay := opts
	optsNextDay.Now = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	sNextDay, err := ms.BuildSnapshot(ctx, optsNextDay)
	tbMust(t, err)
	tbFailIf(t, strings.Contains(sNextDay, "Cutoff Boundary Heading"), "expected 3-day-old log on Dec 18 UTC to be excluded: %s", sNextDay)
}

func TestBrowseAndFindSimilarCacheEquivalence(t *testing.T) {
	t.Parallel()
	ms, _, _ := newFileBackedTestStore(t, Config{})
	ctx := context.Background()
	pinTrue := true
	_, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Pin: &pinTrue, Title: "Pinned Deploy Rule", Text: "Always run canary checks before full production rollout."})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Deploy Rollout Checklist", Text: "Run canary checks and verify latency metrics before full production rollout."})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "alpha", Kind: KindFact, Title: "Bot Local Note", Text: "Completely unrelated local triage note."})
	tbMust(t, err)

	// Cold SQL path vs warm cache path for FindSimilar.
	simCold, err := ms.FindSimilar(ctx, ScopeGlobal, "", "Deploy Rollout", "Run canary checks and verify latency metrics before full production rollout.", 5)
	tbMust(t, err)
	// Warm searchCache.
	_, err = ms.Search(ctx, SearchOpts{Scope: ScopeAll, Query: "canary"})
	tbMust(t, err)
	simWarm, err := ms.FindSimilar(ctx, ScopeGlobal, "", "Deploy Rollout", "Run canary checks and verify latency metrics before full production rollout.", 5)
	tbMust(t, err)
	tbFailIf(t, len(simCold) == 0 || len(simCold) != len(simWarm), "FindSimilar count mismatch: cold=%d warm=%d", len(simCold), len(simWarm))
	for i := range simCold {
		tbFailIf(t, simCold[i].ID != simWarm[i].ID || simCold[i].Score != simWarm[i].Score, "FindSimilar[%d] mismatch: cold=%+v warm=%+v", i, simCold[i], simWarm[i])
	}

	// Warm browse Search ordering (pinned first).
	browseRes, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Limit: 10, Compact: true})
	tbMust(t, err)
	tbFailIf(t, len(browseRes.Items) != 2 || !browseRes.Items[0].Pin || browseRes.Items[0].Text != "" || browseRes.Items[0].Snippet == "", "unexpected browse result: %+v", browseRes.Items)
}
