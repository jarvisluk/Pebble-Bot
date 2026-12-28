package state

import (
	"path/filepath"
	"testing"
)

func TestCleanAutoTitleAndExplicitTitle(t *testing.T) {
	t.Parallel()
	autoCases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "cross-bot bracket prefix",
			raw:  "[Message from bot:flint]\n请找 Junrong 拍板新定价方案",
			want: "请找 Junrong 拍板新定价方案",
		},
		{
			name: "cross-bot user-facing prefix with trailing routing note",
			raw:  "[User-facing handoff from bot:flint]\n确认 iOS 发版窗口\n\n[User-facing handoff note: bot:flint marked this handoff...]",
			want: "确认 iOS 发版窗口",
		},
		{
			name: "cross-bot normal prefix with trailing routing note",
			raw:  "[Message from bot:prism]\n修复子任务标题前缀\n\n[Cross-bot routing note: your ordinary plain-text reply...]",
			want: "修复子任务标题前缀",
		},
		{
			name: "async reply prefix",
			raw:  "[Async reply from bot:forge (task=tsk_123)]\n已完成构建并通过门禁",
			want: "已完成构建并通过门禁",
		},
		{
			name: "stacked platform instructions and cross-bot prefix",
			raw:  "[Pebble Platform Instructions]\n# Guide\n- rule\n[/Pebble Platform Instructions]\n\n[Message from bot:prism]\n排查跨 Bot 协作链路",
			want: "排查跨 Bot 协作链路",
		},
		{
			name: "unbracketed message from bot prefix",
			raw:  "message from bot:prism: 检查 Android 构建锁",
			want: "检查 Android 构建锁",
		},
		{
			name: "unbracketed bare message from bot prefix",
			raw:  "Message from bot - 修复队列预览",
			want: "修复队列预览",
		},
		{
			name: "legitimate message from person preserved",
			raw:  "Message from Alice about Q4 invoice",
			want: "Message from Alice about Q4 invoice",
		},
		{
			name: "scheduled routine with boilerplate",
			raw:  "[Scheduled Routine: Morning Brief]\nYou are running inside an isolated, ephemeral routine turn.\n- Use recall_session if needed.\n- Reply NO_REPLY if quiet.\n\nSummarize overnight CI failures",
			want: "Summarize overnight CI failures",
		},
		{
			name: "scheduled routine empty body falls back to routine name",
			raw:  "[Scheduled Routine: Morning Brief]\nYou are running inside an isolated, ephemeral routine turn.\n- Reply NO_REPLY if quiet.",
			want: "Morning Brief",
		},
		{
			name: "routine notification with coordinator note",
			raw:  "[Routine notification: Health Check]\nMac mini disk usage 82%\n\n[Coordinator note: this is a background routine notification.]",
			want: "Mac mini disk usage 82%",
		},
		{
			name: "routine notification empty body falls back to name",
			raw:  "[Routine notification: Health Check]\n\n[Coordinator note: background routine.]",
			want: "Health Check",
		},
		{
			name: "task completed wrapper with coordinator action",
			raw:  "[Task completed: Fix OAuth (id=tsk_9, kind=worker)]\nPatched refresh token race\n\n[Coordinator action: review this worker result]",
			want: "Patched refresh token race",
		},
		{
			name: "task completed header only falls back to label",
			raw:  "[Task completed: Fix OAuth (id=tsk_9, kind=worker)]",
			want: "Fix OAuth",
		},
		{
			name: "redispatched multiline wrapper",
			raw:  "[Re-dispatched from previous task tsk_42. Prior progress summary:\nEdited foo.go\nInspect current workspace/state first.]\n\nFinish unit tests for foo.go",
			want: "Finish unit tests for foo.go",
		},
		{
			name: "reply-to quote header",
			raw:  "[Replying to earlier assistant message (msg_1)]\nReferenced message:\n> Earlier bot response line 1\n> line 2\n\n请基于这个方案继续拆解",
			want: "请基于这个方案继续拆解",
		},
		{
			name: "deferred wakeup prefix",
			raw:  "[Deferred wakeup (id=wkp_1, reason=timer)]\nCheck release workflow status",
			want: "Check release workflow status",
		},
		{
			name: "ripple board updates",
			raw:  "[Ripple Board Updates: Refactor Mesh (id=rpl_1)]\n@builder finished step 1",
			want: "@builder finished step 1",
		},
		{
			name: "nested platform instructions memory snapshot project context system note and cross-bot",
			raw:  "[Pebble Platform Instructions]\n# Pebble Guide\n- line 1\n[/Pebble Platform Instructions]\n\n<pebble_memory_snapshot kind=\"reference-data\">\n## User Profile\n...\n</pebble_memory_snapshot>\n\n[Supplemental Project Context]\npath=/repo | branch=main | source=local\n\n### Conditional Project Rules\n- rule.md\n\n[System Note: New session started.]\n\n[Message from bot:flint]\n## 修复跨 Bot 协作标题",
			want: "修复跨 Bot 协作标题",
		},
		{
			name: "cross-bot routing audience footer stripped",
			raw:  "[Message from bot:flint]\n请找 Junrong 拍板是否发版\n\n[Cross-bot routing (audience=user): bot:flint handed this off...\n- You MUST reach the user directly via `send_message`.\n- Then return a brief 1-line status ack.]",
			want: "请找 Junrong 拍板是否发版",
		},
		{
			name: "fullwidth colon plain bot prefix",
			raw:  "message from bot：排查登录超时问题",
			want: "排查登录超时问题",
		},
	}
	for _, tc := range autoCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CleanAutoTitle(tc.raw, 80); got != tc.want {
				t.Errorf("CleanAutoTitle(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	explicitCases := []struct {
		raw  string
		want string
	}{
		{"message from bot", ""},
		{"Message from bot:prism", ""},
		{"[Message from bot:prism]", ""},
		{"[Message from prism]", ""},
		{"[Message from bot:prism] 排查日志", "排查日志"},
		{"Message from bot:prism - 排查日志", "排查日志"},
		{"Normal task title", "Normal task title"},
		{"Message from customer support", "Message from customer support"},
	}
	for _, tc := range explicitCases {
		if got := CleanExplicitTitle(tc.raw); got != tc.want {
			t.Errorf("CleanExplicitTitle(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if got := CleanExplicitTitle("Message from flint", "flint"); got != "" {
		t.Errorf("CleanExplicitTitle(Message from flint, flint) = %q, want empty", got)
	}
	if got := CleanExplicitTitle("Message from flint: Verify staging deploy", "flint"); got != "Verify staging deploy" {
		t.Errorf("CleanExplicitTitle(Message from flint: Verify staging deploy, flint) = %q, want %q", got, "Verify staging deploy")
	}
	if got := CleanExplicitTitle("Message from customer about billing", "flint"); got != "Message from customer about billing" {
		t.Errorf("CleanExplicitTitle(Message from customer about billing, flint) = %q, want preserved", got)
	}
	if !IsGenericSystemTitle("message from bot") || !IsGenericSystemTitle("Message from flint", "flint") || IsGenericSystemTitle("Message from customer", "flint") {
		t.Errorf("IsGenericSystemTitle classification mismatch")
	}
}

func TestFormatQueuedDisplayTextStripsSystemPrefixes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind string
		raw  string
		want string
	}{
		{QueuedKindBot, "[Message from bot:flint]\n请确认方案\n\n[Cross-bot routing note: plain text goes to flint]", "请确认方案"},
		{QueuedKindBot, "[Async reply from bot:forge (task=tsk_1)]\n已修完并推送", "已修完并推送"},
		{QueuedKindBot, "[User-facing handoff from bot:flint]\n请找用户拍板", "请找用户拍板"},
		{QueuedKindRoutine, "[Routine notification: Daily Audit]\n无异常\n\n[Coordinator note: call send_message]", "无异常"},
		{QueuedKindRipple, "[Ripple Board Updates: Sync Engine (id=rpl_2)]\n@reviewer LGTM", "@reviewer LGTM"},
		{QueuedKindSystem, "[Deferred wakeup (id=wkp_9, reason=timer)]\n检查 CI 状态", "检查 CI 状态"},
	}
	for _, tc := range cases {
		if got := FormatQueuedDisplayText(tc.kind, tc.raw); got != tc.want {
			t.Errorf("FormatQueuedDisplayText(%q, %q) = %q, want %q", tc.kind, tc.raw, got, tc.want)
		}
	}
}

func TestSessionTitleStripsSystemPrefixes(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	sess, err := st.EnsureActiveSession("prism", "fake", "m1")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	updated, err := st.RecordTurnDetail(sess.ID, TurnRecordUpdate{
		PromptTitle:   "[Message from bot:flint]\n请找 Junrong 拍板新版本范围\n\n[Cross-bot routing note: ...]",
		IncrementTurn: true,
	})
	if err != nil {
		t.Fatalf("RecordTurnDetail: %v", err)
	}
	if updated.Title != "请找 Junrong 拍板新版本范围" {
		t.Fatalf("session title = %q, want %q", updated.Title, "请找 Junrong 拍板新版本范围")
	}
}
