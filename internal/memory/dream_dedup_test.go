package memory

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBuildDreamPromptInjectsGlobalUserAgentsRoutinesAndGuardrails(t *testing.T) {
	t.Parallel()
	longUser := strings.Repeat("U", dreamPromptMaxUserMDRunes+500)
	longAgents := strings.Repeat("A", dreamPromptMaxAgentsMDRunes+500)

	prompt := BuildDreamPrompt(DreamPromptInput{
		Scope: ScopeBot,
		BotID: "ops",
		ExistingItems: []Item{
			{ID: "mem_bot_1", Scope: ScopeBot, BotID: "ops", Kind: KindFact, Title: "Bot Local Fact", Text: "Deploy script runs on port 8080."},
		},
		GlobalExistingItems: []Item{
			{ID: "mem_glob_1", Scope: ScopeGlobal, Kind: KindRule, Pin: true, Title: "Never Edit Main Directly", Text: "Always work in a dedicated git worktree instead of main."},
		},
		SharedUserMD:       "Prefer Simplified Chinese.\n" + longUser,
		BotAgentsMD:        "Ops specialist rules.\n" + longAgents,
		RoutineDefinitions: []string{"Daily Backup: Run pg_dump every night at 02:00"},
		DailyLogs:          []string{"Checked service health."},
	})

	for _, want := range []string{
		"STRICT CROSS-LAYER DEDUPLICATION",
		"HIGH SIGNAL-TO-NOISE",
		"EXCLUDE NOISE",
		`emit ADD with "scope":"global"`,
		"emit ARCHIVE for that bot item's id",
		"## Shared User Preferences (_shared/USER.md",
		"Prefer Simplified Chinese.",
		"## Bot Role & Static Rules (AGENTS.md",
		"Ops specialist rules.",
		"## Bot Routine Definitions",
		"Daily Backup: Run pg_dump every night at 02:00",
		"## Existing Global Active Memories",
		"mem_glob_1 [global/rule] [PINNED] Never Edit Main Directly",
		"## Existing Active Memories",
		"mem_bot_1 [bot/fact] Bot Local Fact",
	} {
		tbFailIf(t, !strings.Contains(prompt, want), "bot dream prompt missing %q:\n%s", want, prompt)
	}
	// Verify truncation bounds prevent runaway prompt size.
	tbFailIf(t, strings.Contains(prompt, longUser), "expected SharedUserMD to be truncated")
	tbFailIf(t, strings.Contains(prompt, longAgents), "expected BotAgentsMD to be truncated")

	privatePrompt := BuildDreamPrompt(DreamPromptInput{
		Scope:           ScopeBot,
		BotID:           "secret",
		PrivateSessions: true,
	})
	tbFailIf(t, !strings.Contains(privatePrompt, `never emit scope="global"`), "private bot dream prompt missing isolation guardrail:\n%s", privatePrompt)
	tbFailIf(t, strings.Contains(privatePrompt, `emit ADD with "scope":"global"`), "private bot dream prompt must not encourage global scope:\n%s", privatePrompt)

	globalPrompt := BuildDreamPrompt(DreamPromptInput{
		Scope:        ScopeGlobal,
		SharedUserMD: "Timezone: Asia/Taipei",
		ExistingItems: []Item{
			{ID: "mem_g1", Scope: ScopeGlobal, Kind: KindFact, Title: "Trading Host", Text: "Trading workbench migrated to nrt-a1."},
		},
		CrossBotMemories: []Item{
			{ID: "mem_b1", Scope: ScopeBot, BotID: "amber", Kind: KindPreference, Title: "Absolute Dates", Text: "Always format dates as YYYY-MM-DD HH:MM."},
		},
	})
	for _, want := range []string{
		"Global consolidation",
		"## Cross-Bot Active Memories",
		"[@amber] [preference] Absolute Dates",
		"Timezone: Asia/Taipei",
	} {
		tbFailIf(t, !strings.Contains(globalPrompt, want), "global dream prompt missing %q:\n%s", want, globalPrompt)
	}
}

func TestDreamHardDedupGuardBlocksBotDuplicatesOfGlobalActiveMemories(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx, now := context.Background(), time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }

	// Seed active global memories (both CJK and English).
	_, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindRule,
		Title: "Oracle 账号登录限制",
		Text:  "日本东京 Oracle 账号仅限 Acer 专属指纹浏览器登录",
	})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindFact,
		Title: "交易工作台主机",
		Text:  "交易工作台已迁移至 nrt-a1",
	})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindPreference,
		Title: "Reply in Simplified Chinese",
		Text:  "Always reply in Simplified Chinese by default unless user asks in English.",
	})
	tbMust(t, err)

	plan := &DreamPlan{
		Summary: "Attempt duplicate bot ADDs and one distinct bot ADD",
		Operations: []DreamOp{
			// 1. Exact duplicate of global rule in bot scope -> must skip
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindRule, Title: "Oracle 账号登录限制", Text: "日本东京 Oracle 账号仅限 Acer 专属指纹浏览器登录"},
			// 2. Near-duplicate Chinese paraphrase of global rule -> must skip
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindRule, Title: "东京 Oracle 登录规范", Text: "日本东京 Oracle 账号只能使用 Acer 专属指纹浏览器登录，不要用别的浏览器"},
			// 3. Near-duplicate English paraphrase of global preference -> must skip
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindPreference, Title: "Default Language Chinese", Text: "Always reply in Simplified Chinese by default unless asked in English."},
			// 4. Substantive containment of global rule -> must skip
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindRule, Title: "不同标题", Text: "请注意：日本东京 Oracle 账号仅限 Acer 专属指纹浏览器登录，切勿违反。"},
			// 5. Genuinely distinct bot memory on same host topic -> must be allowed!
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindProcedure, Title: "策略回测调度", Text: "nrt-a1 交易工作台每日凌晨 4 点执行策略回测并归档日志。"},
			// 6. Same-plan global explicit preference + subsequent bot duplicate of that new global item
			{Action: DreamActionAdd, Scope: ScopeGlobal, Kind: KindPreference, Title: "Absolute Date Formatting", Text: "Always use absolute YYYY-MM-DD HH:MM dates instead of vague words.", Explicit: true, Confidence: 0.9},
			{Action: DreamActionAdd, Scope: ScopeBot, Kind: KindPreference, Title: "Absolute Date Formatting", Text: "Always use absolute YYYY-MM-DD HH:MM dates instead of vague words."},
		},
	}

	res, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "amber", plan, now, DreamApplyContext{
		SourceBotID: "amber",
		SessionIDs:  []string{"sess_dedup_1"},
	})
	tbMust(t, err)
	tbFailIf(t, res.Added != 2, "expected exactly 2 added (1 distinct bot + 1 explicit global), got %+v", res)
	tbFailIf(t, res.Skipped != 5, "expected 5 duplicate bot ADDs skipped, got %+v", res)

	botItems, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "amber", Status: StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(botItems.Items) != 1 || botItems.Items[0].Title != "策略回测调度", "expected only genuinely distinct bot item saved, got %+v", botItems.Items)

	globalItems, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(globalItems.Items) != 4, "expected 4 active global items (3 seeded + 1 promoted), got %d", len(globalItems.Items))
}

func TestDreamArchiveDuplicateBotMemoryPreservesGlobalAndPinned(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx, now := context.Background(), time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }

	globalItem, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindRule,
		Title: "No Direct Main Edits",
		Text:  "Never edit main branch directly; use worktrees.",
	})
	tbMust(t, err)
	dupBotItem, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "dev", Kind: KindRule,
		Title: "Avoid Main Direct Edits",
		Text:  "Do not edit main directly; create a worktree.",
	})
	tbMust(t, err)
	pinTrue := true
	pinnedBotItem, err := ms.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "dev", Kind: KindRule, Pin: &pinTrue,
		Title: "Pinned Bot Rule",
		Text:  "Keep pinned rule untouched.",
	})
	tbMust(t, err)

	plan := &DreamPlan{
		Summary: "Archive redundant bot memory covered by global rule",
		Operations: []DreamOp{
			{Action: DreamActionArchive, ID: dupBotItem.Item.ID, Reason: "duplicated by global memory"},
			{Action: DreamActionArchive, ID: pinnedBotItem.Item.ID, Reason: "should be blocked because pinned"},
			{Action: DreamActionArchive, ID: globalItem.Item.ID, Reason: "should be blocked because outside bot scope"},
		},
	}
	res, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "dev", plan, now, DreamApplyContext{SourceBotID: "dev"})
	tbMust(t, err)
	tbFailIf(t, res.Archived != 1 || res.Blocked != 2, "expected 1 archived and 2 blocked, got %+v", res)

	gotDup, err := ms.Get(ctx, GetOpts{ID: dupBotItem.Item.ID})
	tbMust(t, err)
	tbFailIf(t, gotDup.Item.Status != StatusArchived, "expected duplicate bot item archived, got %q", gotDup.Item.Status)

	gotPin, err := ms.Get(ctx, GetOpts{ID: pinnedBotItem.Item.ID})
	tbMust(t, err)
	tbFailIf(t, gotPin.Item.Status != StatusActive, "expected pinned bot item kept active, got %q", gotPin.Item.Status)

	gotGlobal, err := ms.Get(ctx, GetOpts{ID: globalItem.Item.ID})
	tbMust(t, err)
	tbFailIf(t, gotGlobal.Item.Status != StatusActive, "expected global item untouched, got %q", gotGlobal.Item.Status)
}

func TestSearchScopeCountsReflectStatusAcrossAllScopes(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()

	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindRule, Title: "G Active", Text: "Global active rule"})))
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeGlobal, Kind: KindFact, Status: StatusCandidate, Title: "G Cand", Text: "Global candidate fact"})))
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "a", Kind: KindFact, Title: "B1 Active", Text: "Bot a active fact"})))
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "b", Kind: KindFact, Title: "B2 Active", Text: "Bot b active fact"})))
	tbMust(t, tbDrop1(ms.Save(ctx, SaveReq{Scope: ScopeBot, BotID: "b", Kind: KindFact, Status: StatusArchived, Title: "B2 Arch", Text: "Bot b archived fact"})))

	// Querying scope=global with status=active still returns full active scope counts!
	resGlobal, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(resGlobal.Items) != 1, "expected 1 global active item, got %d", len(resGlobal.Items))
	tbFailIf(t, resGlobal.Counts.ScopeAll != 3 || resGlobal.Counts.ScopeGlobal != 1 || resGlobal.Counts.ScopeBot != 2,
		"expected active scope counts all=3 global=1 bot=2, got %+v", resGlobal.Counts)

	// Querying scope=bot (all bots) with status=active returns both bot items and same scope counts.
	resBot, err := ms.Search(ctx, SearchOpts{Scope: ScopeBot, Status: StatusActive})
	tbMust(t, err)
	tbFailIf(t, len(resBot.Items) != 2, "expected 2 bot active items across all bots, got %d", len(resBot.Items))
	tbFailIf(t, resBot.Counts.ScopeAll != 3 || resBot.Counts.ScopeGlobal != 1 || resBot.Counts.ScopeBot != 2,
		"expected active scope counts all=3 global=1 bot=2, got %+v", resBot.Counts)

	// Querying status=candidate updates scope counts to candidate counts.
	resCand, err := ms.Search(ctx, SearchOpts{Scope: ScopeAll, Status: StatusCandidate})
	tbMust(t, err)
	tbFailIf(t, resCand.Counts.ScopeAll != 1 || resCand.Counts.ScopeGlobal != 1 || resCand.Counts.ScopeBot != 0,
		"expected candidate scope counts all=1 global=1 bot=0, got %+v", resCand.Counts)
}
