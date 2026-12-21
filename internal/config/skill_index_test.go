package config

import (
	"strings"
	"testing"
)

func TestSkillRoutingBilingualRegression(t *testing.T) {
	// 20 bilingual (Chinese + English) routing cases:
	// 10 positive cases (must achieve 100% recall)
	// 10 negative cases (must achieve <= 10% false-positive rate)
	cases := []struct {
		name      string
		prompt    string
		role      string
		wantSkill string // "" means expect NO match
	}{
		// Positive cases (10)
		{"en_pebble_model", "Switch my default Pebble model to claude-opus-4-6", "", PebbleSetupSkillName},
		{"en_routine", "Create a daily routine with watchCommand for health checks", "", PebbleSetupSkillName},
		{"en_settings", "Update bot settings for permissionMode", "", PebbleSetupSkillName},
		{"zh_pebble_config", "帮我配置 Pebble 的默认模型", "", PebbleSetupSkillName},
		{"zh_routine", "创建一个每天早上跑的定时任务", "", PebbleSetupSkillName},
		{"zh_remote_node", "检查远程节点的连接状态", "", PebbleSetupSkillName},
		{"en_ripple", "Start a parallel ripple to refactor auth and billing", "", PebbleRippleSkillName},
		{"en_task_spawn", "Use task spawn in an isolated worktree for this fix", "", PebbleRippleSkillName},
		{"en_role_coord", "Plan this multi-file implementation", "coordinator", PebbleRippleSkillName},
		{"zh_parallel", "帮我并行拆解派发这几个模块的重构任务", "", PebbleRippleSkillName},

		// Negative cases (10)
		{"en_weather", "What is the weather in Los Angeles today?", "", ""},
		{"en_math", "Solve 3x + 7 = 22 for x", "", ""},
		{"en_translate", "Translate this paragraph into French", "", ""},
		{"en_css", "Fix the flexbox padding on the navbar button", "", ""},
		{"en_git_commit", "Explain the difference between git merge and rebase", "", ""},
		{"zh_recipe", "西红柿炒鸡蛋怎么做好吃？", "", ""},
		{"zh_summary", "帮我总结这段会议纪要的三个要点", "", ""},
		{"zh_grammar", "检查这句话的英语语法有没有错误", "", ""},
		{"zh_sql", "写一个按月份统计订单金额的 SQL 查询", "", ""},
		{"zh_network", "HTTP 429 和 503 状态码有什么区别？", "", ""},
	}

	posTotal, posHit := 0, 0
	negTotal, negFP := 0, 0
	for _, tc := range cases {
		matched := MatchSkillsForTurn1(tc.prompt, tc.role, nil)
		found := false
		for _, m := range matched {
			if m.Name == tc.wantSkill {
				found = true
				break
			}
		}
		if tc.wantSkill != "" {
			posTotal++
			if found {
				posHit++
			} else {
				t.Errorf("MISS [%s]: prompt=%q want=%s got=%+v", tc.name, tc.prompt, tc.wantSkill, matched)
			}
		} else {
			negTotal++
			if len(matched) > 0 {
				negFP++
				t.Errorf("FALSE_POSITIVE [%s]: prompt=%q got=%+v", tc.name, tc.prompt, matched)
			}
		}
	}

	recall := float64(posHit) / float64(posTotal)
	fpRate := float64(negFP) / float64(negTotal)
	t.Logf("ROUTING_EVAL recall=%.1f%% (%d/%d) fp_rate=%.1f%% (%d/%d)", recall*100, posHit, posTotal, fpRate*100, negFP, negTotal)
	if recall < 1.0 {
		t.Fatalf("positive recall %.1f%% < 100%%", recall*100)
	}
	if fpRate > 0.10 {
		t.Fatalf("false-positive rate %.1f%% > 10%%", fpRate*100)
	}
}

func TestSkillIndexBudgetAndDedup(t *testing.T) {
	entries := DistilledSkillIndex()
	if err := ValidateSkillIndex(entries); err != nil {
		t.Fatalf("ValidateSkillIndex failed: %v", err)
	}

	// Reject oversized entry (>160 chars).
	oversized := []SkillIndexEntry{{
		Name:     "huge-skill",
		Summary:  strings.Repeat("a", 180),
		Triggers: []string{"test"},
	}}
	if err := ValidateSkillIndex(oversized); err == nil {
		t.Fatalf("expected oversized skill entry rejected")
	}

	// Session dedup: second call with identical (name, sha256) returns empty.
	dedup := NewSessionSkillDedup()
	acc1, block1 := dedup.Filter(entries, SkillInjectMaxTokens)
	if len(acc1) != len(entries) || block1 == "" {
		t.Fatalf("first dedup pass should accept all entries, got %d", len(acc1))
	}
	acc2, block2 := dedup.Filter(entries, SkillInjectMaxTokens)
	if len(acc2) != 0 || block2 != "" {
		t.Fatalf("second dedup pass should skip already-injected entries, got %d", len(acc2))
	}
	// If SHA256 changes, re-injection is allowed once.
	updated := []SkillIndexEntry{entries[0]}
	updated[0].SHA256 = "new_digest_1234"
	acc3, _ := dedup.Filter(updated, SkillInjectMaxTokens)
	if len(acc3) != 1 {
		t.Fatalf("expected changed SHA256 to pass dedup, got %d", len(acc3))
	}
}

func TestMeasureSkillDistillationDelta(t *testing.T) {
	fullBytes := len(PebbleSetupSkillText()) + len(PebbleRippleSkillText())
	index := DistilledSkillIndex()
	indexBytes := 0
	for _, e := range index {
		indexBytes += len(e.FormatLine()) + 1
	}
	reduction := float64(fullBytes-indexBytes) / float64(fullBytes) * 100
	t.Logf("BENCH_SKILLS full=%d bytes (~%d tok) distilled_index=%d bytes (~%d tok) reduction=%.1f%%",
		fullBytes, EstTokens(fullBytes), indexBytes, EstTokens(indexBytes), reduction)
}

func BenchmarkMatchSkillsForTurn1(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = MatchSkillsForTurn1("帮我配置 Pebble 的默认模型并启动 parallel ripple 重构", "worker", []string{"internal/mcp/server.go"})
	}
}
