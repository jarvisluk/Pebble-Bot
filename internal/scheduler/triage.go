package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

const routineTriageCooldown, routineTriageDailyLimit, routineTriageTimeout, autoHealResolvedMarker, routineTriageTriggerMarker = 6 * time.Hour, 2, 180 * time.Second, "[AUTO_HEAL_RESOLVED]", "triage"

type routineTriageState struct {
	lastSig    string
	lastAt     time.Time
	dailyDate  string
	dailyCount int
}

func normalizeTriageErrSig(errText string) string {
	s := strings.TrimSpace(strings.ToLower(errText))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
func (s *Scheduler) allowRoutineTriage(key, errSig string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.triageState == nil {
		s.triageState = make(map[string]routineTriageState)
	}
	st, today := s.triageState[key], now.In(s.defaultLocation()).Format("2006-01-02")
	if st.dailyDate != today {
		st.dailyDate, st.dailyCount = today, 0
	}
	if st.dailyCount >= routineTriageDailyLimit {
		return false
	}
	normSig := normalizeTriageErrSig(errSig)
	if !st.lastAt.IsZero() && st.lastSig == normSig && now.Sub(st.lastAt) < routineTriageCooldown {
		return false
	}
	st.lastSig, st.lastAt = normSig, now
	st.dailyCount++
	s.triageState[key] = st
	return true
}
func formatAutoHealedRoutineReply(routineName, errText string) string {
	name := strings.TrimSpace(routineName)
	detail := cmp.Or(strings.TrimSpace(errText), "execution failed")
	if name == "" {
		return fmt.Sprintf("Auto-healed routine after error: %s", detail)
	}
	return fmt.Sprintf("Auto-healed routine %q after error: %s", name, detail)
}
func buildRoutineTriagePrompt(sched config.ScheduleConfig, run state.RoutineRun, mode string) string {
	return buildRoutineTriagePromptWithContext(sched, run, mode, nil)
}
func buildRoutineTriagePromptWithContext(sched config.ScheduleConfig, run state.RoutineRun, mode string, failCtx *hub.RoutineFailureContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Routine Failure %s: %s]\n", strings.ToUpper(mode), sched.Name)
	fmt.Fprintf(&b, "Routine ID: %s\n", sched.EffectiveID())
	if strings.TrimSpace(run.ID) != "" {
		fmt.Fprintf(&b, "Failed Task/Run ID: %s\n", run.ID)
	}
	fmt.Fprintf(&b, "Error: %s\n", strings.TrimSpace(run.Error))
	if ctxBlock := hub.FormatRoutineFailureContext(failCtx); ctxBlock != "" {
		b.WriteString(ctxBlock)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString("Instructions:\n")
	if strings.HasPrefix(strings.TrimSpace(run.ID), "tsk_") {
		fmt.Fprintf(&b, "1. Call task_read(taskId=%q) first to inspect the failed run trace and events.\n", run.ID)
	} else {
		b.WriteString("1. Inspect the routine error, relevant logs, and current system state.\n")
	}
	if mode == config.RoutineOnErrorAutoHeal {
		b.WriteString("2. You are in AUTO_HEAL mode: if the root cause is a safe, reversible local operational issue (e.g. stale lock, stopped local service, transient timeout), fix it and verify.\n")
		b.WriteString("3. Do NOT perform destructive actions, delete user data, modify credentials, or push code changes without user approval.\n")
		b.WriteString("4. If you fully resolved the issue, include the exact token " + autoHealResolvedMarker + " on its own line in your reply so the routine alert badge is cleared automatically.\n")
		b.WriteString("5. Return a concise user-facing summary in ordinary text (delivered automatically): root cause, evidence, what you fixed (or recommended next step if manual action is required).\n")
	} else {
		b.WriteString("2. You are in read-only TRIAGE mode: investigate only, do NOT mutate files, configs, or services.\n")
		b.WriteString("3. Return a concise user-facing summary in ordinary text (delivered automatically): root cause, key evidence from the trace/logs, and recommended next step.\n")
	}
	return b.String()
}
func (s *Scheduler) maybeStartRoutineTriage(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, trigger string) bool {
	return s.maybeStartRoutineTriageWithContext(botID, rid, sched, run, trigger, nil)
}
func (s *Scheduler) maybeStartRoutineTriageWithContext(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, trigger string, failCtx *hub.RoutineFailureContext) bool {
	if s.hub == nil || s.hub.IsDraining() {
		return false
	}
	if trigger == routineTriageTriggerMarker {
		return false
	}
	mode := sched.EffectiveOnError()
	if mode != config.RoutineOnErrorTriage && mode != config.RoutineOnErrorAutoHeal {
		return false
	}
	if key := jobKey(botID, rid); !s.allowRoutineTriage(key, run.Error, s.currentTime()) {
		log.Printf("[scheduler] skipping routine triage for %s/%s (cooldown or daily cap reached)", botID, rid)
		return false
	}
	permMode := sched.PermissionMode
	zzSet(mode == config.RoutineOnErrorTriage, &permMode, config.PermissionModePlan)
	prompt, title, errTaskID := buildRoutineTriagePromptWithContext(sched, run, mode, failCtx), fmt.Sprintf("Triage: %s", sched.Name), ""
	zzSet(strings.HasPrefix(strings.TrimSpace(run.ID), "tsk_"), &errTaskID, strings.TrimSpace(run.ID))
	triageHarness := cmp.Or(strings.TrimSpace(run.Harness), strings.TrimSpace(sched.Harness))
	triageModel := strings.TrimSpace(run.Model)
	if triageModel == "" && strings.EqualFold(triageHarness, strings.TrimSpace(sched.Harness)) {
		triageModel = strings.TrimSpace(sched.Model)
	}
	started := s.hub.GoBackground(func() {
		triageCtx, cancel := context.WithTimeout(s.rootCtx(), routineTriageTimeout)
		defer cancel()
		task, err := s.hub.SpawnTask(triageCtx, hub.TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, Title: title, Prompt: prompt, Harness: triageHarness, Model: triageModel, PermissionMode: permMode, Delivery: state.TaskDeliverySilent, RoutineID: rid, RoutineName: sched.Name, Trigger: routineTriageTriggerMarker, EnvRefs: config.CloneEnvRefs(sched.EnvRefs), RuntimeSetupCommand: strings.TrimSpace(sched.SetupCommand), ManagedDelivery: true})
		if err != nil {
			log.Printf("[scheduler] routine triage spawn failed %s/%s: %v", botID, rid, err)
			s.hub.AppendRoutineErrorWithContext(botID, sched.Name, run.Error, errTaskID, failCtx)
			return
		}
		finishedTask, waitErr := s.hub.WaitTask(triageCtx, task.ID)
		if waitErr != nil || finishedTask == nil || finishedTask.Status != state.TaskStatusCompleted {
			if waitErr != nil {
				_, _ = s.hub.CancelTask(task.ID)
				log.Printf("[scheduler] routine triage timed out/failed %s/%s: %v", botID, rid, waitErr)
			} else if finishedTask != nil {
				log.Printf("[scheduler] routine triage ended with status=%s %s/%s: %s", finishedTask.Status, botID, rid, finishedTask.Error)
			}
			s.hub.AppendRoutineErrorWithContext(botID, sched.Name, run.Error, errTaskID, failCtx)
			return
		}
		reply, resolved := strings.TrimSpace(finishedTask.Output), false
		if mode == config.RoutineOnErrorAutoHeal && strings.Contains(reply, autoHealResolvedMarker) {
			resolved, reply = true, strings.TrimSpace(strings.ReplaceAll(reply, autoHealResolvedMarker, ""))
			if _, ackErr := s.hub.AckRoutineError(botID, rid); ackErr != nil {
				log.Printf("[scheduler] auto-heal ack failed %s/%s: %v", botID, rid, ackErr)
			}
		}
		if reply == "" {
			if resolved {
				reply = formatAutoHealedRoutineReply(cmp.Or(strings.TrimSpace(sched.Name), strings.TrimSpace(rid)), run.Error)
			} else {
				s.hub.AppendRoutineErrorWithContext(botID, sched.Name, run.Error, errTaskID, failCtx)
				return
			}
		}
		stageTaskID := finishedTask.ID
		zzSet(errTaskID != "", &stageTaskID, errTaskID)
		s.hub.AppendRoutineReceiptWithStage(botID, sched.Name, reply, finishedTask.DurationMs, finishedTask.CostUSD, finishedTask.InputTokens, finishedTask.OutputTokens, &state.StageRef{Kind: "task", Title: title, TaskID: stageTaskID})
	})
	return started
}
