package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedMockMagpieDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "magpie-cfg")
	memDir := filepath.Join(dir, "memory")
	tbMust(t, os.MkdirAll(memDir, 0o755))
	libJSON := `{
  "mcp": [
    {
      "name": "magpie-memory",
      "transport": "stdio",
      "command": "/Applications/magpie.app/Contents/MacOS/magpie",
      "args": ["mcp", "memory"],
      "agents": ["claude", "opencode", "codex"]
    }
  ]
}`
	tbMust(t, os.WriteFile(filepath.Join(dir, "library.json"), []byte(libJSON), 0o644))
	files := map[string]string{
		"m_bot001.md": `---
kind: rule
scope: project:dir:/Users/dev/pebble/workspaces/ops
status: active
origin: agent
tags: [bot:ops, deploy]
why: "Avoid weekend outages"
created: "2026-11-20T10:00:00Z"
updated: "2026-11-21T10:00:00Z"
---

Never push production schema changes on Friday evenings.
`,
		"m_global01.md": `---
kind: preference
scope: global
status: active
origin: user
tags: [style]
created: "2026-11-18T10:00:00Z"
updated: "2026-11-18T10:00:00Z"
---

Prefer short direct replies without filler preamble.
`,
		"m_secret01.md": `---
kind: fact
scope: global
status: active
tags: [bot:ops]
---

Use ghp_1234567890abcdefghij1234567890abcd for CI.
`,
		"m_archived.md": `---
kind: fact
scope: global
status: archived
---

Old archived fact that should be skipped.
`,
		"m_otherproj.md": `---
kind: fact
scope: project:dir:/Users/dev/unrelated
status: active
tags: [unrelated]
---

Unrelated project fact without bot tag.
`,
	}
	for name, content := range files {
		tbMust(t, os.WriteFile(filepath.Join(memDir, name), []byte(content), 0o644))
	}
	return dir
}
func TestMagpieDetectImportAndCoexistenceSnapshot(t *testing.T) {
	t.Parallel()
	magpieDir := seedMockMagpieDir(t)
	ms, _, wsDir := newTestStore(t, Config{Coexistence: CoexistenceAuto, MagpieConfigDir: magpieDir})
	ctx := context.Background()
	det := ms.DetectMagpieMemory(ctx)
	tbFailIf(t, !det.Installed || !det.HasLegacyItems || det.LegacyCount != 4, "unexpected Magpie detection: %+v", det)
	tbLazyF(t, !det.HarnessHasMagpieMemory("claude") || !det.HarnessHasMagpieMemory("opencode") || det.HarnessHasMagpieMemory("pi"), "unexpected HarnessHasMagpieMemory results for %+v", func() []any { return []any{det.InjectedHarnesses} })
	impBots, err := ms.ImportFromMagpie(ctx, ImportOpts{Mode: "bots_only"})
	tbFailIf(t, err != nil, "ImportFromMagpie bots_only failed: %v", err)
	tbFailIf(t, impBots.Imported != 1 || impBots.BotCounts["ops"] != 1 || impBots.GlobalCount != 0 || impBots.Failed != 1, "unexpected bots_only import result: %+v", impBots)
	impAll, err := ms.ImportFromMagpie(ctx, ImportOpts{Mode: "all"})
	tbFailIf(t, err != nil, "ImportFromMagpie all failed: %v", err)
	tbFailIf(t, impAll.Imported != 1 || impAll.GlobalCount != 1 || impAll.Skipped < 2, "unexpected all import result: %+v", impAll)
	tbFailIf(t, impAll.Items[0].SourceAuthor != AuthorMagpieImport, "expected source_author=magpie_import, got %q", impAll.Items[0].SourceAuthor)
	nativeGlobal, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "Native Pebble Team Rule", Text: "Always keep tests green before merging.", SourceAuthor: AuthorUser})
	tbMust(t, err)
	tbMust(t, tbDrop1(ms.RebuildIndex(ctx, ScopeGlobal, "")))
	tbMust(t, tbDrop1(ms.RebuildIndex(ctx, ScopeBot, "ops")))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "_shared", "USER.md"), []byte("# User\nTimezone: UTC+8\n"), 0o644))
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Daily: true, Date: "2026-11-27", Title: "Canary Rollout", Text: "Rolled out v2.1 to canary."})))
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "ops", Daily: true, Date: "2026-11-20", Title: "Ancient Task", Text: "Very old task."})))
	snapAuto, err := ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "claude", PrivateSessions: true, Coexistence: CoexistenceAuto, MaxChars: 4000, Now: now})
	tbMust(t, err)
	tbFailIf(t, !strings.HasPrefix(snapAuto, `<pebble_memory_snapshot kind="reference-data">`) || !strings.HasSuffix(snapAuto, `</pebble_memory_snapshot>`), "snapshot missing wrapper tags:\n%s", snapAuto)
	tbFailIf(t, !strings.Contains(snapAuto, nativeGlobal.Item.Title) || strings.Contains(snapAuto, "Timezone: UTC+8"), "snapshot missing native global item or unexpectedly duplicated USER.md:\n%s", snapAuto)
	tbFailIf(t, strings.Contains(snapAuto, "Prefer short direct replies"), "expected global magpie_import item to be omitted under auto coexistence:\n%s", snapAuto)
	tbFailIf(t, !strings.Contains(snapAuto, "Canary Rollout") || strings.Contains(snapAuto, "Ancient Task"), "unexpected 48h daily headings in snapshot:\n%s", snapAuto)
	tbFailIf(t, !strings.Contains(snapAuto, "privateSessions=true") || !strings.Contains(snapAuto, "external memory tools are read-only"), "expected private coexistence boundary directive in snapshot:\n%s", snapAuto)
	snapAutoNonPrivate := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "claude", PrivateSessions: false, Coexistence: CoexistenceAuto, MaxChars: 4000, Now: now}))(t)
	tbFailIf(t, !strings.Contains(snapAutoNonPrivate, "save_memory") || !strings.Contains(snapAutoNonPrivate, "treat external harness memory tools as read-only") || strings.Contains(snapAutoNonPrivate, "privateSessions"), "unexpected non-private coexistence boundary directive:\n%s", snapAutoNonPrivate)
	tbFailIf(t, strings.Contains(strings.ToLower(snapAuto), "magpie"), "expected vendor-neutral boundary directive without magpie mention:\n%s", snapAuto)
	snapAuto2, _ := ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "claude", PrivateSessions: true, Coexistence: CoexistenceAuto, MaxChars: 4000, Now: now})
	tbFailNowIf(t, snapAuto != snapAuto2, "expected BuildSnapshot output to be deterministic")
	listResp, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Limit: 10})
	tbMust(t, err)
	tbFailIf(t, listResp.Magpie != nil, "expected Search() hot path to omit Magpie metadata, got %+v", listResp.Magpie)
	if got := NormalizeCoexistence("isolated"); got != CoexistenceIsolated {
		t.Fatalf("NormalizeCoexistence(\"isolated\") = %q, want %q", got, CoexistenceIsolated)
	}
	ms.UpdateConfig(Config{Coexistence: CoexistenceIsolated, MagpieConfigDir: magpieDir})
	stIso, err := ms.Status(ctx)
	tbFailIf(t, err != nil || stIso.Config.Coexistence != CoexistenceIsolated, "expected Status.Config.Coexistence=%q, got %+v err=%v", CoexistenceIsolated, stIso, err)
	snapIsolated := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "claude", Coexistence: CoexistenceIsolated, MaxChars: 4000, Now: now}))(t)
	tbFailIf(t, !strings.Contains(snapIsolated, "Prefer short direct replies"), "expected imported global item under isolated mode:\n%s", snapIsolated)
	tbFailIf(t, strings.Contains(snapIsolated, "treat external harness memory tools as read-only"), "unexpected auto coexistence directive under isolated mode:\n%s", snapIsolated)
	snapPebbleOnly := tbVal(ms.BuildSnapshot(ctx, SnapshotOpts{BotID: "ops", Harness: "pi", Coexistence: CoexistencePebbleOnly, MaxChars: 4000, Now: now}))(t)
	tbFailIf(t, !strings.Contains(snapPebbleOnly, "Prefer short direct replies"), "expected imported global item under pebble_only mode:\n%s", snapPebbleOnly)
}
func TestDreamConsolidationGuardsCursorAndFlush(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx, now := context.Background(), time.Date(2026, 11, 27, 23, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }
	pinTrue := true
	pinned, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindRule, Pin: &pinTrue, Title: "Never force push main", Text: "Force pushing main is strictly forbidden."})
	tbMust(t, err)
	oldFact, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindFact, Title: "API Port", Text: "Local server runs on port 3000."})
	tbMust(t, err)
	toDismiss, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "dev", Kind: KindPreference, Title: "Use Tabs", Text: "Use tabs instead of spaces in Python."})
	tbMust(t, err)
	tbMust(t, tbDrop1(ms.Forget(ctx, toDismiss.Item.ID, ForgetOpts{Dismiss: true})))
	prompt := BuildDreamPrompt(DreamPromptInput{Scope: ScopeBot, BotID: "dev", ExistingItems: []Item{pinned.Item, oldFact.Item}, DailyLogs: []string{"Switched local server port to 3789."}, DismissedHints: []string{"Use Tabs"}})
	tbFailIf(t, !strings.Contains(prompt, "[PINNED]") || !strings.Contains(prompt, "Dismissed Hints"), "BuildDreamPrompt missing expected sections:\n%s", prompt)
	rawPlan := "Here is the consolidation plan:\n```json\n" + `{
  "summary": "Updated API port and queued global preference candidate.",
  "operations": [
    {"action": "SUPERSEDE", "id": "` + oldFact.Item.ID + `", "kind": "fact", "title": "API Port", "text": "Local server runs on port 3789.", "reason": "port changed"},
    {"action": "ADD", "scope": "global", "kind": "preference", "title": "Concise changelog", "text": "Keep release changelogs concise and grouped by area."},
    {"action": "ADD", "kind": "preference", "title": "Use Tabs", "text": "Use tabs instead of spaces in Python."},
    {"action": "ARCHIVE", "id": "` + pinned.Item.ID + `", "reason": "attempting to archive pinned"},
    {"action": "ADD", "kind": "fact", "title": "Leaked Token", "text": "Use sk-proj-1234567890abcdef1234567890abcdef"},
    {"action": "NOOP"}
  ]
}` + "\n```"
	plan, err := ParseDreamPlan(rawPlan)
	tbFailIf(t, err != nil, "ParseDreamPlan failed: %v", err)
	applied, err := ms.ApplyDreamPlan(ctx, ScopeBot, "dev", plan, now)
	tbFailIf(t, err != nil, "ApplyDreamPlan failed: %v", err)
	tbFailIf(t, applied.Added != 1 || applied.Superseded != 1 || applied.Blocked != 3 || applied.Skipped != 1, "unexpected DreamApplyResult: %+v", applied)
	pinnedAfter, err := ms.Get(ctx, GetOpts{ID: pinned.Item.ID})
	tbFailIf(t, err != nil || pinnedAfter.Item.Status != StatusActive, "expected pinned item to remain active, got %+v err=%v", pinnedAfter, err)
	oldAfter, err := ms.Get(ctx, GetOpts{ID: oldFact.Item.ID})
	tbFailIf(t, err != nil || oldAfter.Item.Status != StatusSuperseded || oldAfter.Item.SupersededBy == "", "expected old fact to be superseded, got %+v err=%v", oldAfter, err)
	candList, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusCandidate})
	tbFailIf(t, err != nil || len(candList.Items) != 1 || candList.Items[0].SourceAuthor != AuthorDream, "expected 1 global candidate item from dream, got %+v err=%v", candList, err)
	idx, err := ms.ReadIndex(ctx, ScopeBot, "dev")
	tbFailIf(t, err != nil || idx.Lines == 0 || idx.Lines > BotIndexMaxLines || !strings.Contains(idx.Content, "API Port"), "unexpected rebuilt bot MEMORY.md: %+v err=%v", idx, err)
	diary, err := ms.Get(ctx, GetOpts{Path: applied.DiaryPath})
	tbFailIf(t, err != nil || !strings.Contains(diary.Content, "Updated API port"), "unexpected dream audit diary: %+v err=%v", diary, err)
	wantCur := DreamCursor{LastRunAt: now.Format(time.RFC3339), LastMessageRowID: 42, LastDailyDate: "2026-11-27", RunCount: 1}
	tbMustf(t, ms.SetDreamCursor(ScopeBot, "dev", wantCur), "SetDreamCursor failed: %v")
	gotCur := ms.GetDreamCursor(ScopeBot, "dev")
	tbFailIf(t, gotCur != wantCur, "DreamCursor mismatch: got %+v want %+v", gotCur, wantCur)
	flushPrompt := BuildFlushPrompt("dev", "context_overflow", "User decided to switch from REST to gRPC.")
	tbFailIf(t, !strings.Contains(flushPrompt, "context_overflow") || !strings.Contains(flushPrompt, "NOOP"), "unexpected flush prompt: %s", flushPrompt)
	if noopRes, err := ms.ApplyFlushNote(ctx, ScopeBot, "dev", "NOOP", now); err != nil || noopRes != nil {
		t.Fatalf("expected NOOP flush note to be skipped: res=%+v err=%v", noopRes, err)
	}
	flushRes, err := ms.ApplyFlushNote(ctx, ScopeBot, "dev", "Decided to keep REST for external API and gRPC internally.", now)
	tbFailIf(t, err != nil || flushRes == nil || flushRes.Item.Origin != OriginDaily, "ApplyFlushNote failed: res=%+v err=%v", flushRes, err)
}
func TestDreamCrossBotAndCrossScopeIsolation(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx, now := context.Background(), time.Date(2026, 11, 27, 23, 30, 0, 0, time.UTC)
	botBItem, err := ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "botB", Kind: KindFact, Title: "BotB Secret Plan", Text: "Original BotB note."})
	tbMust(t, err)
	globalItem, err := ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Title: "Global Note", Text: "Original global note."})
	tbMust(t, err)
	maliciousPlan := &DreamPlan{Summary: "Attempt cross-scope mutations", Operations: []DreamOp{{Action: DreamActionAdd, Scope: ScopeBot, BotID: "botB", Kind: KindFact, Title: "Injected", Text: "Should be blocked."}, {Action: DreamActionUpdate, ID: botBItem.Item.ID, Text: "Tampered BotB note."}, {Action: DreamActionSupersede, ID: botBItem.Item.ID, Text: "Superseded BotB note."}, {Action: DreamActionArchive, ID: botBItem.Item.ID}, {Action: DreamActionUpdate, ID: globalItem.Item.ID, Text: "Tampered global note."}, {Action: DreamActionArchive, ID: globalItem.Item.ID}}}
	res, err := ms.ApplyDreamPlan(ctx, ScopeBot, "botA", maliciousPlan, now)
	tbFailIf(t, err != nil, "ApplyDreamPlan failed: %v", err)
	tbFailIf(t, res.Added != 0 || res.Updated != 0 || res.Superseded != 0 || res.Archived != 0 || res.Blocked != 6, "expected all 6 cross-scope ops blocked, got %+v", res)
	gotB, err := ms.Get(ctx, GetOpts{ID: botBItem.Item.ID})
	tbFailIf(t, err != nil || gotB.Item.Text != "Original BotB note." || gotB.Item.Status != StatusActive, "botB item was mutated: %+v err=%v", gotB, err)
	gotG, err := ms.Get(ctx, GetOpts{ID: globalItem.Item.ID})
	tbFailIf(t, err != nil || gotG.Item.Text != "Original global note." || gotG.Item.Status != StatusActive, "global item was mutated: %+v err=%v", gotG, err)
	listB, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "botB", Status: "all"})
	tbFailIf(t, err != nil || len(listB.Items) != 1, "expected botB to still have exactly 1 item, got %+v err=%v", listB, err)
	globalPlan := &DreamPlan{Summary: "Global dream trying to mutate botB", Operations: []DreamOp{{Action: DreamActionAdd, Scope: ScopeBot, BotID: "botB", Kind: KindFact, Text: "Blocked bot write."}, {Action: DreamActionUpdate, ID: botBItem.Item.ID, Text: "Blocked bot update."}}}
	resG := tbVal(ms.ApplyDreamPlan(ctx, ScopeGlobal, "", globalPlan, now))(t, "global ApplyDreamPlan failed: %v")
	tbFailIf(t, resG.Blocked != 2 || resG.Added != 0 || resG.Updated != 0, "expected global dream cross-bot ops blocked, got %+v", resG)
}
