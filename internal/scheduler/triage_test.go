package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"strings"
	"testing"
	"time"
)

func TestRoutineTriageCooldownAndDailyCap(t *testing.T) {
	t.Parallel()
	s, base := New(nil), time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	// 1st failure allowed.
	if !s.allowRoutineTriage("pebble/morning", "timed out after 600s", base) {
		t.Fatal("expected 1st triage to be allowed")
	}
	// Same error signature within 6h cooldown is suppressed.
	if s.allowRoutineTriage("pebble/morning", "  Timed Out After 600s ", base.Add(30*time.Minute)) {
		t.Fatal("expected duplicate error within cooldown to be suppressed")
	}
	// Different error signature on same day allowed (hits daily cap = 2).
	if !s.allowRoutineTriage("pebble/morning", "connection reset", base.Add(1*time.Hour)) {
		t.Fatal("expected 2nd distinct error to be allowed")
	}
	// 3rd error on same day blocked by daily limit.
	if s.allowRoutineTriage("pebble/morning", "disk full", base.Add(7*time.Hour)) {
		t.Fatal("expected 3rd triage on same day to be blocked by daily cap")
	}
	// Next day resets daily counter.
	if !s.allowRoutineTriage("pebble/morning", "disk full", base.Add(25*time.Hour)) {
		t.Fatal("expected next-day triage to be allowed")
	}
}
func TestBuildRoutineTriagePromptModes(t *testing.T) {
	t.Parallel()
	sched, run := config.ScheduleConfig{ID: "morning", Name: "Morning Check"}, state.RoutineRun{ID: "tsk_123", Error: "timed out after 600s"}
	triagePrompt := buildRoutineTriagePrompt(sched, run, config.RoutineOnErrorTriage)
	if !strings.Contains(triagePrompt, `task_read(taskId="tsk_123")`) {
		t.Fatalf("expected task_read hint in triage prompt: %s", triagePrompt)
	}
	if !strings.Contains(triagePrompt, "read-only TRIAGE mode") {
		t.Fatalf("expected read-only instruction in triage prompt: %s", triagePrompt)
	}
	if strings.Contains(triagePrompt, autoHealResolvedMarker) {
		t.Fatalf("did not expect auto-heal marker in read-only triage prompt")
	}
	if healPrompt := buildRoutineTriagePrompt(sched, run, config.RoutineOnErrorAutoHeal); !strings.Contains(healPrompt, "AUTO_HEAL mode") || !strings.Contains(healPrompt, autoHealResolvedMarker) {
		t.Fatalf("expected AUTO_HEAL instructions and resolved marker: %s", healPrompt)
	}
}
func TestFormatAutoHealedRoutineReply(t *testing.T) {
	t.Parallel()
	if got := formatAutoHealedRoutineReply("Morning Check", "timed out after 600s"); got != `Auto-healed routine "Morning Check" after error: timed out after 600s` {
		t.Fatalf("unexpected formatted reply: %q", got)
	}
	if got := formatAutoHealedRoutineReply(`Disk "Root" Check`, "  "); got != `Auto-healed routine "Disk \"Root\" Check" after error: execution failed` {
		t.Fatalf("unexpected escaped/default reply: %q", got)
	}
	if got := formatAutoHealedRoutineReply("   ", "connection reset"); got != "Auto-healed routine after error: connection reset" {
		t.Fatalf("unexpected unnamed reply: %q", got)
	}
}
