package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
)

type routineModelTier string

const (
	routineModelTierConfigured routineModelTier = "configured"
	routineModelTierBotDefault routineModelTier = "bot_default"
	routineModelTierGlobal     routineModelTier = "global_default"
)

type routineModelCandidate struct {
	Harness string
	Model   string
	Tier    routineModelTier
}

type routineModelAttemptFailure struct {
	Candidate routineModelCandidate
	Reason    string
	Preflight bool
}

type routineModelExecOutcome struct {
	Primary            routineModelCandidate
	Selected           routineModelCandidate
	FellBack           bool
	HasFallbackOptions bool
	ModelExhausted     bool
	Task               *state.BotTask
	FinishedTask       *state.BotTask
	OutboundSent       int
	WaitErr            error
	SpawnErr           error
	PreflightErr       error
	Failures           []routineModelAttemptFailure
}

func (s *Scheduler) buildRoutineModelChain(bot config.BotConfig, sched config.ScheduleConfig) []routineModelCandidate {
	primaryHarness, primaryModel := s.resolveRoutineTarget(bot, sched)
	botHarness := strings.TrimSpace(bot.Harness)
	botModel := strings.TrimSpace(bot.Model)

	chain := make([]routineModelCandidate, 0, 5)
	seen := make(map[string]struct{}, 5)
	add := func(h, m string, tier routineModelTier, allowEmptyModel bool) {
		h = strings.TrimSpace(h)
		m = strings.TrimSpace(m)
		if h == "" {
			return
		}
		if m == "" && !allowEmptyModel {
			return
		}
		key := strings.ToLower(h) + "\x00" + strings.ToLower(m)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		chain = append(chain, routineModelCandidate{Harness: h, Model: m, Tier: tier})
	}

	primaryTier := routineModelTierConfigured
	if strings.TrimSpace(sched.Model) == "" {
		if strings.EqualFold(primaryHarness, botHarness) && !bot.ModelInherited {
			primaryTier = routineModelTierBotDefault
		} else {
			primaryTier = routineModelTierGlobal
		}
	}
	add(primaryHarness, primaryModel, primaryTier, true)

	// Tier 1: Bot default model.
	if botHarness != "" && botModel != "" {
		tier := routineModelTierBotDefault
		if bot.ModelInherited {
			tier = routineModelTierGlobal
		}
		add(botHarness, botModel, tier, false)
	}

	// Tier 2: Global default model (primary harness -> bot harness -> explicit global default harness).
	if s != nil && s.hub != nil {
		if gm := strings.TrimSpace(s.hub.DefaultModelForHarness(primaryHarness)); gm != "" {
			add(primaryHarness, gm, routineModelTierGlobal, false)
		}
		if botHarness != "" && !strings.EqualFold(botHarness, primaryHarness) {
			if gm := strings.TrimSpace(s.hub.DefaultModelForHarness(botHarness)); gm != "" {
				add(botHarness, gm, routineModelTierGlobal, false)
			}
		}
		if cfg := s.hub.Config(); cfg != nil {
			if dh := strings.TrimSpace(cfg.DefaultHarness); dh != "" {
				if gm := strings.TrimSpace(s.hub.DefaultModelForHarness(dh)); gm != "" {
					add(dh, gm, routineModelTierGlobal, false)
				}
			}
		}
	}
	return chain
}

func formatRoutineModelRef(harnessKind, model, peerHarness string) string {
	h := strings.TrimSpace(harnessKind)
	m := strings.TrimSpace(model)
	peer := strings.TrimSpace(peerHarness)
	if m == "" {
		if h != "" {
			return h + " (default)"
		}
		return "default"
	}
	if h != "" && peer != "" && !strings.EqualFold(h, peer) {
		return h + "/" + m
	}
	return m
}

func formatRoutineModelAttemptSummary(failures []routineModelAttemptFailure, primaryHarness string) string {
	if len(failures) == 0 {
		return ""
	}
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		ref := formatRoutineModelRef(f.Candidate.Harness, f.Candidate.Model, primaryHarness)
		reason := strings.TrimSpace(f.Reason)
		if reason == "" {
			reason = "unavailable"
		}
		parts = append(parts, fmt.Sprintf("%s: %s", ref, reason))
	}
	return strings.Join(parts, "; ")
}

func formatRoutineFallbackFailureError(outcome routineModelExecOutcome, lastErrText string) string {
	lastErrText = cmp.Or(strings.TrimSpace(lastErrText), "execution failed")
	origRef := formatRoutineModelRef(outcome.Primary.Harness, outcome.Primary.Model, outcome.Selected.Harness)
	selRef := formatRoutineModelRef(outcome.Selected.Harness, outcome.Selected.Model, outcome.Primary.Harness)

	if outcome.PreflightErr != nil {
		return outcome.PreflightErr.Error()
	}
	if outcome.ModelExhausted {
		if !outcome.FellBack && !outcome.HasFallbackOptions {
			return fmt.Sprintf("%s (no fallback model configured)", lastErrText)
		}
		summary := formatRoutineModelAttemptSummary(outcome.Failures, outcome.Primary.Harness)
		if summary != "" {
			return fmt.Sprintf("configured model %q was unavailable and all fallback models failed (%s; %s: %s)", origRef, summary, selRef, lastErrText)
		}
		return fmt.Sprintf("configured model %q was unavailable and fallback model %q failed: %s", origRef, selRef, lastErrText)
	}
	if outcome.FellBack {
		return fmt.Sprintf("after falling back from unavailable model %q to %q: %s", origRef, selRef, lastErrText)
	}
	return lastErrText
}

func (s *Scheduler) executeRoutineWithModelFallback(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, prompt, taskDelivery, trigger, slotKey string) routineModelExecOutcome {
	rid := sched.EffectiveID()
	chain := s.buildRoutineModelChain(bot, sched)
	if len(chain) == 0 {
		return routineModelExecOutcome{
			ModelExhausted: true,
			PreflightErr:   errors.New("no harness configured for routine"),
		}
	}
	primary := chain[0]
	hasFallbackOptions := len(chain) > 1
	var failures []routineModelAttemptFailure

	for idx, cand := range chain {
		if idx > 0 && !strings.EqualFold(cand.Harness, primary.Harness) {
			if hErr := s.hub.ValidateRoutineHarnessReady(ctx, cand.Harness); hErr != nil {
				failures = append(failures, routineModelAttemptFailure{Candidate: cand, Reason: hErr.Error(), Preflight: true})
				log.Printf("[scheduler] routine %s/%s fallback harness %s not ready (%v); continuing fallback chain", bot.ID, rid, cand.Harness, hErr)
				continue
			}
		}
		if ok, reason := s.hub.CheckRoutineModelAvailable(ctx, cand.Harness, cand.Model); !ok {
			failures = append(failures, routineModelAttemptFailure{Candidate: cand, Reason: reason, Preflight: true})
			log.Printf("[scheduler] routine %s/%s model %s unavailable in preflight (%s); checking fallback", bot.ID, rid, formatRoutineModelRef(cand.Harness, cand.Model, primary.Harness), reason)
			continue
		}

		reqHarness, reqModel := cand.Harness, cand.Model
		if idx == 0 && strings.TrimSpace(sched.Harness) == "" && strings.TrimSpace(sched.Model) == "" {
			reqHarness, reqModel = sched.Harness, sched.Model
		}
		task, err := s.hub.SpawnTask(ctx, hub.TaskSpawnRequest{
			BotID:               bot.ID,
			Kind:                state.TaskKindRoutine,
			Title:               sched.Name,
			Prompt:              prompt,
			Harness:             reqHarness,
			Model:               reqModel,
			PermissionMode:      sched.PermissionMode,
			Delivery:            taskDelivery,
			RoutineID:           rid,
			RoutineName:         sched.Name,
			Trigger:             trigger,
			SlotKey:             slotKey,
			EnvRefs:             config.CloneEnvRefs(sched.EnvRefs),
			RuntimeSetupCommand: strings.TrimSpace(sched.SetupCommand),
			ManagedDelivery:     true,
		})
		if err != nil {
			if errors.Is(err, hub.ErrHubDraining) {
				return routineModelExecOutcome{Primary: primary, Selected: cand, FellBack: idx > 0, HasFallbackOptions: hasFallbackOptions, SpawnErr: err, Failures: failures}
			}
			isModelErr := (ctx == nil || ctx.Err() == nil) && harness.IsModelUnavailableError(err, "")
			if isModelErr && idx < len(chain)-1 {
				failures = append(failures, routineModelAttemptFailure{Candidate: cand, Reason: err.Error()})
				log.Printf("[scheduler] routine %s/%s spawn failed for unavailable model %s (%v); trying fallback", bot.ID, rid, formatRoutineModelRef(cand.Harness, cand.Model, primary.Harness), err)
				continue
			}
			return routineModelExecOutcome{
				Primary:            primary,
				Selected:           cand,
				FellBack:           idx > 0,
				HasFallbackOptions: hasFallbackOptions,
				ModelExhausted:     isModelErr,
				SpawnErr:           err,
				Failures:           failures,
			}
		}

		finishedTask, waitErr := s.hub.WaitTask(ctx, task.ID)
		if waitErr != nil {
			return routineModelExecOutcome{
				Primary:            primary,
				Selected:           cand,
				FellBack:           idx > 0,
				HasFallbackOptions: hasFallbackOptions,
				Task:               task,
				WaitErr:            waitErr,
				Failures:           failures,
			}
		}

		outboundSent := s.hub.ConsumeTaskOutboundSent(task.ID)
		if finishedTask.Status != state.TaskStatusCompleted {
			isModelErr := finishedTask.Status != state.TaskStatusCancelled &&
				(ctx == nil || ctx.Err() == nil) &&
				outboundSent == 0 &&
				harness.IsModelUnavailableError(errors.New(finishedTask.Error), "")
			if isModelErr && idx < len(chain)-1 {
				failures = append(failures, routineModelAttemptFailure{Candidate: cand, Reason: finishedTask.Error})
				log.Printf("[scheduler] routine %s/%s failed with unavailable model %s (%s); trying fallback", bot.ID, rid, formatRoutineModelRef(cand.Harness, cand.Model, primary.Harness), finishedTask.Error)
				continue
			}
			return routineModelExecOutcome{
				Primary:            primary,
				Selected:           cand,
				FellBack:           idx > 0,
				HasFallbackOptions: hasFallbackOptions,
				ModelExhausted:     isModelErr,
				Task:               task,
				FinishedTask:       finishedTask,
				OutboundSent:       outboundSent,
				Failures:           failures,
			}
		}

		return routineModelExecOutcome{
			Primary:            primary,
			Selected:           cand,
			FellBack:           idx > 0,
			HasFallbackOptions: hasFallbackOptions,
			Task:               task,
			FinishedTask:       finishedTask,
			OutboundSent:       outboundSent,
			Failures:           failures,
		}
	}

	origRef := formatRoutineModelRef(primary.Harness, primary.Model, primary.Harness)
	summary := formatRoutineModelAttemptSummary(failures, primary.Harness)
	var preflightErr error
	if !hasFallbackOptions {
		reason := "unavailable"
		if len(failures) > 0 && strings.TrimSpace(failures[0].Reason) != "" {
			reason = strings.TrimSpace(failures[0].Reason)
		}
		preflightErr = fmt.Errorf("configured model %q is unavailable (%s); no fallback model configured", origRef, reason)
	} else {
		preflightErr = fmt.Errorf("configured model %q is unavailable and no fallback model is available (%s)", origRef, summary)
	}
	return routineModelExecOutcome{
		Primary:            primary,
		Selected:           primary,
		FellBack:           len(failures) > 1,
		HasFallbackOptions: hasFallbackOptions,
		ModelExhausted:     true,
		PreflightErr:       preflightErr,
		Failures:           failures,
	}
}

func (s *Scheduler) buildRoutineModelFallbackInfo(ctx context.Context, primary, used routineModelCandidate, finHarness, finModel, routineName string) *state.ModelFallbackInfo {
	usedH := firstNonEmptyString(finHarness, used.Harness)
	usedM := firstNonEmptyString(finModel, used.Model)
	if s != nil && s.hub != nil {
		return s.hub.ResolveModelFallbackInfo(ctx, primary.Harness, primary.Model, usedH, usedM, string(used.Tier), routineName)
	}
	info := &state.ModelFallbackInfo{
		FromHarness:     strings.TrimSpace(primary.Harness),
		FromModel:       strings.TrimSpace(primary.Model),
		FromDisplayName: hub.HumanizeModelSlug(primary.Model),
		ToHarness:       strings.TrimSpace(usedH),
		ToModel:         strings.TrimSpace(usedM),
		ToDisplayName:   hub.HumanizeModelSlug(usedM),
		Tier:            string(used.Tier),
		RoutineName:     strings.TrimSpace(routineName),
	}
	if !info.HasContent() {
		return nil
	}
	return info
}

func routineModelFallbackDedupeKey(info *state.ModelFallbackInfo) string {
	if info == nil || !info.HasContent() {
		return ""
	}
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(info.FromHarness)),
		strings.ToLower(strings.TrimSpace(info.FromModel)),
		strings.ToLower(strings.TrimSpace(info.ToHarness)),
		strings.ToLower(strings.TrimSpace(info.ToModel)),
		strings.ToLower(strings.TrimSpace(info.Tier)),
	}, "|")
}

func (s *Scheduler) notifyRoutineModelFallback(botID, rid string, sched config.ScheduleConfig, run state.RoutineRun, fallback *state.ModelFallbackInfo, trigger string) {
	if s.hub == nil || fallback == nil || !fallback.HasContent() {
		return
	}
	dedupeKey := routineModelFallbackDedupeKey(fallback)
	if dedupeKey == "" {
		return
	}
	key, shouldPost := jobKey(botID, rid), trigger == "manual"
	s.mu.Lock()
	if s.lastFallbackNoticeByJob == nil {
		s.lastFallbackNoticeByJob = make(map[string]string)
	}
	if s.lastFallbackNoticeByJob[key] != dedupeKey {
		shouldPost = true
	}
	s.lastFallbackNoticeByJob[key] = dedupeKey
	s.mu.Unlock()
	if shouldPost {
		taskID := ""
		zzSet(strings.HasPrefix(strings.TrimSpace(run.ID), "tsk_"), &taskID, strings.TrimSpace(run.ID))
		s.hub.AppendRoutineModelFallbackNotice(botID, sched.Name, fallback, taskID)
	}
}

func (s *Scheduler) clearRoutineFallbackNoticeState(botID, rid string) {
	key := jobKey(botID, rid)
	s.mu.Lock()
	delete(s.lastFallbackNoticeByJob, key)
	s.mu.Unlock()
}
