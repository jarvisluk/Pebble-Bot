package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildTurnPromptIncludesCrossHostHandoff(t *testing.T) {
	t.Parallel()
	h := newTestHubForDesktop(t)
	tbMust(t, tbDrop1(h.store.ImportMessages([]state.SyncMessageRow{{MsgUID: "uid_1", BotID: "assistant", Role: "user", Text: "Prepare deployment checklist for Mac mini", CreatedAt: "2026-11-24T01:00:00Z"}, {MsgUID: "uid_2", BotID: "assistant", Role: "assistant", Text: "Checklist drafted with 3 verification steps.", CreatedAt: "2026-11-24T01:00:04Z"}})))
	bot := config.BotConfig{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(h.cfg.ProjectRoot, "workspaces", "assistant")}
	got := h.buildTurnPrompt(bot, "Continue with step 2", true, "", nil, "")
	tbFailIf(t, !strings.Contains(got, "Cross-host session handoff") || !strings.Contains(got, "Prepare deployment checklist for Mac mini") || !strings.Contains(got, "Checklist drafted with 3 verification steps.") || !strings.Contains(got, "Continue with step 2"), "expected cross-host handoff context in prompt, got:\n%s", got)
}
func TestBuildTurnPromptSeedsLegacyHarnessChangedFallback(t *testing.T) {
	t.Parallel()
	h := newTestHubForDesktop(t)
	sess := tbVal(h.store.EnsureActiveSession("assistant", "codex", "gpt-5.4"))(t)
	tbMust(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{BotID: "assistant", SessionID: sess.ID, Turn: 1, Role: "user", From: "web", Text: "Legacy codex architectural decision: use WAL mode."})))
	tbMust(t, tbDrop1(h.store.AppendMessage(state.ChatMessage{BotID: "assistant", SessionID: sess.ID, Turn: 1, Role: "agent_reply", From: "bot:assistant", Text: "Confirmed WAL mode with busy_timeout=5000."})))
	tbMust(t, tbDrop2(h.store.ArchiveActive("assistant", "harness_changed", "", "")))
	bot := config.BotConfig{ID: "assistant", Name: "Assistant", Harness: "claude", Workspace: filepath.Join(h.cfg.ProjectRoot, "workspaces", "assistant")}
	got := h.buildTurnPrompt(bot, "Proceed with migration", true, "", nil, "")
	tbFailIf(t, !strings.Contains(got, "status=harness_changed") || !strings.Contains(got, "[Recent conversation window]") || !strings.Contains(got, "Legacy codex architectural decision: use WAL mode.") || !strings.Contains(got, "Confirmed WAL mode with busy_timeout=5000."), "expected legacy harness_changed archive to seed recent conversation, got:\n%s", got)
}
