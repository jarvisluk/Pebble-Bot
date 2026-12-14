package scheduler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

const (
	maxWatchCaptureBytes = 1 << 20
	maxWatchPromptBytes  = 16 * 1024
)

var watchBlockedHostEnvKeys = map[string]struct{}{
	"PEBBLE_API_TOKEN":       {},
	"BOT_HUB_API_TOKEN":      {},
	"PEBBLE_WEBHOOK_SECRET":  {},
	"BOT_HUB_WEBHOOK_SECRET": {},
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.truncated = true
		return n, nil
	}
	if len(p) > remain {
		_, _ = b.buf.Write(p[:remain])
		b.truncated = true
		return n, nil
	}
	_, _ = b.buf.Write(p)
	return n, nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}

type watchProbeResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
	TimedOut bool
	StartErr string
}

type watchOutcome struct {
	skip         bool
	skippedRun   *state.RoutineRun
	fatalErr     error
	probeHash    string
	probeError   string
	promptSuffix string
	pendingState *state.RoutineWatchState
}

var defaultWatchFailBackoffs = []time.Duration{
	0,
	15 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	2 * time.Hour,
}

type watchFailBackoff struct {
	probeHash   string
	failCount   int
	nextRetryAt time.Time
}

func (s *Scheduler) effectiveWatchFailBackoffs() []time.Duration {
	s.probeMu.Lock()
	b := s.watchFailBackoffs
	s.probeMu.Unlock()
	if len(b) > 0 {
		return b
	}
	return defaultWatchFailBackoffs
}

func (s *Scheduler) checkWatchFailureBackoff(botID, rid, probeHash string) (bool, watchFailBackoff) {
	if probeHash == "" {
		return false, watchFailBackoff{}
	}
	key := jobKey(botID, rid)
	now := s.currentTime()
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.watchFailState[key]
	if !ok {
		return false, watchFailBackoff{}
	}
	if st.probeHash != probeHash {
		delete(s.watchFailState, key)
		return false, watchFailBackoff{}
	}
	if now.Before(st.nextRetryAt) {
		return true, st
	}
	return false, st
}

func (s *Scheduler) recordWatchFailure(botID, rid, probeHash string) {
	if probeHash == "" {
		return
	}
	key := jobKey(botID, rid)
	now := s.currentTime()
	backoffs := s.effectiveWatchFailBackoffs()
	s.mu.Lock()
	if s.watchFailState == nil {
		s.watchFailState = make(map[string]watchFailBackoff)
	}
	st := s.watchFailState[key]
	if st.probeHash != probeHash {
		st = watchFailBackoff{probeHash: probeHash}
	}
	st.failCount++
	idx := st.failCount - 1
	if idx >= len(backoffs) {
		idx = len(backoffs) - 1
	}
	st.nextRetryAt = now.Add(backoffs[idx])
	s.watchFailState[key] = st
	s.mu.Unlock()
}

func (s *Scheduler) clearWatchFailureBackoff(botID, rid string) {
	key := jobKey(botID, rid)
	s.mu.Lock()
	delete(s.watchFailState, key)
	s.mu.Unlock()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func truncateWatchOutput(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], "\r\n") + "\n... (truncated)"
}

func buildWatchEnv(bot config.BotConfig, hubURL, masterToken, scopedToken string) []string {
	merged := make(map[string]string)
	trimmedMaster := strings.TrimSpace(masterToken)
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		if _, blocked := watchBlockedHostEnvKeys[strings.ToUpper(k)]; blocked {
			continue
		}
		if len(trimmedMaster) >= 8 && v == trimmedMaster {
			continue
		}
		merged[k] = v
	}
	for k, v := range bot.Env {
		if k == "" {
			continue
		}
		merged[k] = v
	}
	merged["PEBBLE_BOT_ID"] = bot.ID
	if strings.TrimSpace(hubURL) != "" {
		merged["PEBBLE_URL"] = strings.TrimSpace(hubURL)
	}
	if strings.TrimSpace(scopedToken) != "" {
		merged["PEBBLE_API_TOKEN"] = strings.TrimSpace(scopedToken)
	} else {
		delete(merged, "PEBBLE_API_TOKEN")
	}

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out
}

func formatWatchErrorOutput(res watchProbeResult, timeoutSec int) string {
	var parts []string
	if res.TimedOut {
		parts = append(parts, fmt.Sprintf("watch command timed out after %ds", timeoutSec))
	}
	if res.Stderr != "" {
		parts = append(parts, res.Stderr)
	}
	if res.Stdout != "" {
		parts = append(parts, res.Stdout)
	}
	if len(parts) == 0 && res.StartErr != "" {
		parts = append(parts, res.StartErr)
	}
	return strings.Join(parts, "\n")
}

func isWatchProbeExecFailure(res watchProbeResult) bool {
	if res.ExitCode == 0 {
		return false
	}
	if res.StartErr != "" || res.ExitCode == 127 || res.ExitCode == 126 {
		return true
	}
	if res.Stdout != "" || res.Stderr == "" {
		return false
	}
	lower := strings.ToLower(res.Stderr)
	for _, pat := range []string{
		"no such file or directory",
		"can't open file",
		"cannot open file",
		"cannot open input file",
		"could not open input file",
		"cannot find module",
		"err_module_not_found",
		"module not found",
		"command not found",
		": not found",
		"permission denied",
		"cannot execute",
		"is not recognized as an internal or external command",
		"cannot find the path specified",
		"syntax error",
		"syntaxerror",
		"indentationerror",
		"taberror",
		"modulenotfounderror",
		"importerror",
		"referenceerror",
		"err_require_esm",
		"cannot find package",
		"unexpected end of file",
		"bad substitution",
		"unterminated quoted string",
		"unexpected token",
		"loaderror",
		"cannot load such file",
	} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func formatWatchProbeErrorMessage(exitCode int, combined string) string {
	detail := strings.TrimSpace(truncateWatchOutput(strings.TrimSpace(combined), 500))
	if detail == "" {
		return fmt.Sprintf("watch probe failed (exit %d)", exitCode)
	}
	return fmt.Sprintf("watch probe failed (exit %d): %s", exitCode, detail)
}

func runWatchProbe(ctx context.Context, bot config.BotConfig, hubURL, masterToken, scopedToken, command string, timeout time.Duration) (watchProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := newWatchShellCmd(probeCtx, command)
	if ws := strings.TrimSpace(bot.Workspace); ws != "" {
		_ = os.MkdirAll(ws, 0o755)
		cmd.Dir = ws
	}
	cmd.Env = buildWatchEnv(bot, hubURL, masterToken, scopedToken)

	stdoutBuf := &limitedBuffer{limit: maxWatchCaptureBytes}
	stderrBuf := &limitedBuffer{limit: maxWatchCaptureBytes}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	err := cmd.Run()
	if ctx != nil && ctx.Err() != nil {
		return watchProbeResult{}, ctx.Err()
	}

	res := watchProbeResult{
		Stdout: strings.TrimSpace(stdoutBuf.String()),
		Stderr: strings.TrimSpace(stderrBuf.String()),
	}
	if err == nil {
		return res, nil
	}
	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = 124
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		if res.ExitCode == 0 {
			res.ExitCode = 1
		}
		return res, nil
	}
	res.ExitCode = 1
	res.StartErr = err.Error()
	return res, nil
}

func (s *Scheduler) prepareWatchProbe(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, trigger string) (watchOutcome, error) {
	cmdStr := strings.TrimSpace(sched.WatchCommand)
	if cmdStr == "" || (trigger != "schedule" && trigger != "manual") {
		return watchOutcome{}, nil
	}

	rid := sched.EffectiveID()
	hubURL := ""
	masterToken := ""
	if cfg := s.hub.Config(); cfg != nil {
		hubURL = cfg.HTTP.BaseURL()
		masterToken = cfg.HTTP.APIToken
	}
	timeoutSec := sched.EffectiveWatchTimeoutSec()
	scopedTok := ""
	if s.hub != nil {
		scopedTok = s.hub.IssueScopedToken(hub.ScopedTokenClaims{
			BotID:      bot.ID,
			Role:       "bot",
			CanApprove: false,
		})
		defer s.hub.RevokeScopedToken(scopedTok)
	}
	probeStarted := s.currentTime()
	probe, err := runWatchProbe(ctx, bot, hubURL, masterToken, scopedTok, cmdStr, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		return watchOutcome{}, err
	}
	probeFinished := s.currentTime()
	probeDurMs := probeFinished.Sub(probeStarted).Milliseconds()
	if probeDurMs < 0 {
		probeDurMs = 0
	}

	startedAt := probeStarted.UTC().Format(state.FixedWidthUTCFormat)
	checkedAt := probeFinished.UTC().Format(state.FixedWidthUTCFormat)
	prev, hasPrev := s.hub.GetRoutineWatchState(bot.ID, rid)
	emptyHash := sha256Hex("")

	recordSkipRun := func() *state.RoutineRun {
		harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
		recRun := state.RoutineRun{
			BotID:       bot.ID,
			RoutineID:   rid,
			RoutineName: sched.Name,
			Trigger:     trigger,
			Status:      "silent",
			Delivery:    sched.EffectiveMainDelivery(),
			Harness:     harnessUsed,
			Model:       modelUsed,
			DurationMs:  probeDurMs,
			StartedAt:   startedAt,
			FinishedAt:  checkedAt,
		}
		if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
			recRun = saved
		}
		s.hub.BroadcastRoutineRun(recRun)
		return &recRun
	}

	if probe.ExitCode == 0 && probe.Stdout == "" {
		s.clearRoutineFailureState(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
			BotID:           bot.ID,
			RoutineID:       rid,
			LastHash:        emptyHash,
			LastExitCode:    0,
			LastCheckedAt:   checkedAt,
			LastTriggeredAt: prev.LastTriggeredAt,
		}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		var skippedRun *state.RoutineRun
		if trigger == "manual" {
			skippedRun = recordSkipRun()
		} else if lastRun, ok := s.hub.LatestRoutineRun(bot.ID, rid); ok && lastRun.Status == "error" {
			skippedRun = recordSkipRun()
		}
		log.Printf("[scheduler] watch skip %s/%s (empty output, trigger=%s)", bot.ID, rid, trigger)
		return watchOutcome{skip: true, skippedRun: skippedRun}, nil
	}

	if probe.ExitCode == 0 {
		hash := sha256Hex(probe.Stdout)
		if hasPrev && prev.LastExitCode == 0 && prev.LastHash == hash {
			s.clearWatchFailureBackoff(bot.ID, rid)
			if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
				BotID:           bot.ID,
				RoutineID:       rid,
				LastHash:        prev.LastHash,
				LastExitCode:    prev.LastExitCode,
				LastCheckedAt:   checkedAt,
				LastTriggeredAt: prev.LastTriggeredAt,
			}); upErr != nil {
				log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
			}
			var skippedRun *state.RoutineRun
			if trigger == "manual" {
				skippedRun = recordSkipRun()
			}
			log.Printf("[scheduler] watch skip %s/%s (unchanged output, trigger=%s)", bot.ID, rid, trigger)
			return watchOutcome{skip: true, skippedRun: skippedRun}, nil
		}
		if trigger == "schedule" {
			if inBackoff, bState := s.checkWatchFailureBackoff(bot.ID, rid, hash); inBackoff {
				_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
					BotID:           bot.ID,
					RoutineID:       rid,
					LastHash:        prev.LastHash,
					LastExitCode:    prev.LastExitCode,
					LastCheckedAt:   checkedAt,
					LastTriggeredAt: prev.LastTriggeredAt,
				})
				log.Printf("[scheduler] watch skip %s/%s (failure backoff until %s, failures=%d)", bot.ID, rid, bState.nextRetryAt.UTC().Format(time.RFC3339), bState.failCount)
				return watchOutcome{skip: true}, nil
			}
		}
		_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
			BotID:           bot.ID,
			RoutineID:       rid,
			LastHash:        prev.LastHash,
			LastExitCode:    prev.LastExitCode,
			LastCheckedAt:   checkedAt,
			LastTriggeredAt: prev.LastTriggeredAt,
		})
		return watchOutcome{
			probeHash:    hash,
			promptSuffix: "\n\n[Watch Probe Output]\n" + truncateWatchOutput(probe.Stdout, maxWatchPromptBytes),
			pendingState: &state.RoutineWatchState{
				BotID:         bot.ID,
				RoutineID:     rid,
				LastHash:      hash,
				LastExitCode:  0,
				LastCheckedAt: checkedAt,
			},
		}, nil
	}

	combined := formatWatchErrorOutput(probe, timeoutSec)
	hash := sha256Hex(fmt.Sprintf("exit=%d\n%s", probe.ExitCode, combined))
	probeErrMsg := formatWatchProbeErrorMessage(probe.ExitCode, combined)

	if isWatchProbeExecFailure(probe) {
		s.clearWatchFailureBackoff(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
			BotID:           bot.ID,
			RoutineID:       rid,
			LastHash:        hash,
			LastExitCode:    probe.ExitCode,
			LastCheckedAt:   checkedAt,
			LastTriggeredAt: prev.LastTriggeredAt,
		}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		sameErr := hasPrev && prev.LastExitCode == probe.ExitCode && prev.LastHash == hash
		latest, hasLatest := s.hub.LatestRoutineRun(bot.ID, rid)
		alreadyRecorded := sameErr && hasLatest && latest.Status == "error" && latest.Error == probeErrMsg
		if trigger != "manual" && alreadyRecorded {
			s.notifyRoutineFailure(bot.ID, rid, sched.Name, probeErrMsg, trigger)
			log.Printf("[scheduler] watch exec error unchanged %s/%s (exit=%d, trigger=%s)", bot.ID, rid, probe.ExitCode, trigger)
			return watchOutcome{skip: true}, nil
		}
		harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
		recRun := state.RoutineRun{
			BotID:       bot.ID,
			RoutineID:   rid,
			RoutineName: sched.Name,
			Trigger:     trigger,
			Status:      "error",
			Delivery:    sched.EffectiveMainDelivery(),
			Harness:     harnessUsed,
			Model:       modelUsed,
			Error:       probeErrMsg,
			DurationMs:  probeDurMs,
			StartedAt:   startedAt,
			FinishedAt:  checkedAt,
		}
		if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
			recRun = saved
		}
		s.notifyRoutineFailure(bot.ID, rid, sched.Name, probeErrMsg, trigger)
		s.hub.BroadcastRoutineRun(recRun)
		log.Printf("[scheduler] watch exec error %s/%s (exit=%d, trigger=%s): %s", bot.ID, rid, probe.ExitCode, trigger, probeErrMsg)
		return watchOutcome{skip: true, skippedRun: &recRun, fatalErr: errors.New(probeErrMsg)}, nil
	}

	if hasPrev && prev.LastExitCode == probe.ExitCode && prev.LastHash == hash {
		s.clearWatchFailureBackoff(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
			BotID:           bot.ID,
			RoutineID:       rid,
			LastHash:        prev.LastHash,
			LastExitCode:    prev.LastExitCode,
			LastCheckedAt:   checkedAt,
			LastTriggeredAt: prev.LastTriggeredAt,
		}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		if trigger == "manual" {
			harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
			recRun := state.RoutineRun{
				BotID:       bot.ID,
				RoutineID:   rid,
				RoutineName: sched.Name,
				Trigger:     trigger,
				Status:      "error",
				Delivery:    sched.EffectiveMainDelivery(),
				Harness:     harnessUsed,
				Model:       modelUsed,
				Error:       probeErrMsg,
				DurationMs:  probeDurMs,
				StartedAt:   startedAt,
				FinishedAt:  checkedAt,
			}
			if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
				recRun = saved
			}
			s.notifyRoutineFailure(bot.ID, rid, sched.Name, probeErrMsg, trigger)
			s.hub.BroadcastRoutineRun(recRun)
			log.Printf("[scheduler] watch manual error %s/%s (unchanged error exit=%d): %s", bot.ID, rid, probe.ExitCode, probeErrMsg)
			return watchOutcome{skip: true, skippedRun: &recRun, fatalErr: errors.New(probeErrMsg)}, nil
		}
		log.Printf("[scheduler] watch skip %s/%s (unchanged error exit=%d, trigger=%s)", bot.ID, rid, probe.ExitCode, trigger)
		return watchOutcome{skip: true}, nil
	}
	if trigger == "schedule" {
		if inBackoff, bState := s.checkWatchFailureBackoff(bot.ID, rid, hash); inBackoff {
			_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
				BotID:           bot.ID,
				RoutineID:       rid,
				LastHash:        prev.LastHash,
				LastExitCode:    probe.ExitCode,
				LastCheckedAt:   checkedAt,
				LastTriggeredAt: prev.LastTriggeredAt,
			})
			log.Printf("[scheduler] watch skip %s/%s (error failure backoff until %s, failures=%d)", bot.ID, rid, bState.nextRetryAt.UTC().Format(time.RFC3339), bState.failCount)
			return watchOutcome{skip: true}, nil
		}
	}

	_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{
		BotID:           bot.ID,
		RoutineID:       rid,
		LastHash:        prev.LastHash,
		LastExitCode:    prev.LastExitCode,
		LastCheckedAt:   checkedAt,
		LastTriggeredAt: prev.LastTriggeredAt,
	})
	display := combined
	if display == "" {
		display = "(no output)"
	}
	return watchOutcome{
		probeHash:    hash,
		probeError:   probeErrMsg,
		promptSuffix: fmt.Sprintf("\n\n[Watch Probe Error (exit=%d)]\n%s", probe.ExitCode, truncateWatchOutput(display, maxWatchPromptBytes)),
		pendingState: &state.RoutineWatchState{
			BotID:         bot.ID,
			RoutineID:     rid,
			LastHash:      hash,
			LastExitCode:  probe.ExitCode,
			LastCheckedAt: checkedAt,
		},
	}, nil
}

func (s *Scheduler) commitWatchState(pending *state.RoutineWatchState) {
	if pending == nil {
		return
	}
	st := *pending
	st.LastTriggeredAt = s.currentTime().UTC().Format(state.FixedWidthUTCFormat)
	if err := s.hub.UpsertRoutineWatchState(st); err != nil {
		log.Printf("[scheduler] commit watch state failed %s/%s: %v", st.BotID, st.RoutineID, err)
	}
}
