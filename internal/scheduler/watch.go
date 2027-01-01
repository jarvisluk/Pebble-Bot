package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxWatchCaptureBytes, maxWatchPromptBytes = 1 << 20, 16 * 1024

var watchBlockedHostEnvKeys = map[string]struct{}{"PEBBLE_API_TOKEN": {}, "BOT_HUB_API_TOKEN": {}, "PEBBLE_WEBHOOK_SECRET": {}, "BOT_HUB_WEBHOOK_SECRET": {}}

func isBlockedWatchHostEnvKey(k string) bool {
	switch len(k) {
	case 16:
		return strings.EqualFold(k, "PEBBLE_API_TOKEN")
	case 17:
		return strings.EqualFold(k, "BOT_HUB_API_TOKEN")
	case 21:
		return strings.EqualFold(k, "PEBBLE_WEBHOOK_SECRET")
	case 22:
		return strings.EqualFold(k, "BOT_HUB_WEBHOOK_SECRET")
	default:
		return false
	}
}

var watchProbeExecFailurePatterns = [...]string{
	"no such file or directory", "can't open file", "cannot open file", "cannot open input file",
	"could not open input file", "cannot find module", "err_module_not_found", "module not found",
	"command not found", ": not found", "permission denied", "cannot execute",
	"is not recognized as an internal or external command", "cannot find the path specified",
	"syntax error", "syntaxerror", "indentationerror", "taberror", "modulenotfounderror",
	"importerror", "referenceerror", "err_require_esm", "cannot find package",
	"unexpected end of file", "bad substitution", "unterminated quoted string",
	"unexpected token", "loaderror", "cannot load such file",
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
func (b *limitedBuffer) String() string { return b.buf.String() }

type watchProbeResult struct {
	ExitCode       int
	Stdout, Stderr string
	TimedOut       bool
	StartErr       string
}
type watchOutcome struct {
	skip                                bool
	skippedRun                          *state.RoutineRun
	fatalErr                            error
	probeHash, probeError, promptSuffix string
	pendingState                        *state.RoutineWatchState
}

var defaultWatchFailBackoffs = []time.Duration{0, 15 * time.Minute, 30 * time.Minute, 1 * time.Hour, 2 * time.Hour}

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
	key, now := jobKey(botID, rid), s.currentTime()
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
	key, now, backoffs := jobKey(botID, rid), s.currentTime(), s.effectiveWatchFailBackoffs()
	s.mu.Lock()
	if s.watchFailState == nil {
		s.watchFailState = make(map[string]watchFailBackoff)
	}
	st := s.watchFailState[key]
	zzSet(st.probeHash != probeHash, &st, watchFailBackoff{probeHash: probeHash})
	st.failCount++
	idx := st.failCount - 1
	zzSet(idx >= len(backoffs), &idx, len(backoffs)-1)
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
func redactVaultValues(text string, vaultEnv map[string]string) string {
	if text == "" || len(vaultEnv) == 0 {
		return text
	}
	out := text
	for _, v := range vaultEnv {
		if len(v) >= 8 && strings.Contains(out, v) {
			out = strings.ReplaceAll(out, v, "[REDACTED]")
		}
	}
	return out
}
func buildWatchEnv(bot config.BotConfig, hubURL, masterToken, scopedToken string, vaultEnv ...map[string]string) []string {
	hostEnv := os.Environ()
	extraCap := len(bot.Env) + 4
	if len(vaultEnv) > 0 {
		extraCap += len(vaultEnv[0])
	}
	merged, trimmedMaster := make(map[string]string, len(hostEnv)+extraCap), strings.TrimSpace(masterToken)
	for _, entry := range hostEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		if isBlockedWatchHostEnvKey(k) {
			continue
		}
		if len(trimmedMaster) >= 8 && v == trimmedMaster {
			continue
		}
		merged[k] = v
	}
	if len(vaultEnv) > 0 {
		for k, v := range vaultEnv[0] {
			if k == "" || config.IsBlockedVaultEnvKey(k) {
				continue
			}
			merged[k] = v
		}
	}
	for k, v := range bot.Env {
		if k == "" {
			continue
		}
		merged[k] = v
	}
	if merged["PEBBLE_BOT_ID"] = bot.ID; strings.TrimSpace(hubURL) != "" {
		merged["PEBBLE_URL"] = strings.TrimSpace(hubURL)
	}
	config.ApplyWorkspacePathEnv(merged, bot.Workspace, "")
	if trimmedToken := strings.TrimSpace(scopedToken); trimmedToken != "" {
		merged["PEBBLE_API_TOKEN"] = trimmedToken
	} else {
		delete(merged, "PEBBLE_API_TOKEN")
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k + "=" + merged[k]
	}
	if dirs := runtimeenv.WorkspaceBinDirs(bot.Workspace); len(dirs) > 0 {
		out = runtimeenv.PrependPathEnv(out, dirs)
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
	if res.TimedOut || res.StartErr != "" || res.ExitCode == 127 || res.ExitCode == 126 {
		return true
	}
	if res.Stdout != "" || res.Stderr == "" {
		return false
	}
	lower := strings.ToLower(res.Stderr)
	for _, pat := range watchProbeExecFailurePatterns {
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
func runWatchProbe(ctx context.Context, bot config.BotConfig, hubURL, masterToken, scopedToken, command string, timeout time.Duration, vaultEnv ...map[string]string) (watchProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := newWatchShellCmd(probeCtx, command)
	if ws := strings.TrimSpace(bot.Workspace); ws != "" {
		if err := os.MkdirAll(ws, 0o755); err != nil {
			return watchProbeResult{ExitCode: 1, StartErr: fmt.Sprintf("prepare watch workspace %q: %v", ws, err)}, nil
		}
		if info, statErr := os.Stat(ws); statErr != nil || !info.IsDir() {
			msg := fmt.Sprintf("watch workspace %q is not a directory", ws)
			if statErr != nil {
				msg = fmt.Sprintf("watch workspace %q is not accessible: %v", ws, statErr)
			}
			return watchProbeResult{ExitCode: 1, StartErr: msg}, nil
		}
		cmd.Dir = ws
	}
	cmd.Env = buildWatchEnv(bot, hubURL, masterToken, scopedToken, vaultEnv...)
	stdoutBuf, stderrBuf := &limitedBuffer{limit: maxWatchCaptureBytes}, &limitedBuffer{limit: maxWatchCaptureBytes}
	cmd.Stdout, cmd.Stderr = stdoutBuf, stderrBuf
	err := cmd.Run()
	if ctx != nil && ctx.Err() != nil {
		return watchProbeResult{}, ctx.Err()
	}
	res := watchProbeResult{Stdout: strings.TrimSpace(stdoutBuf.String()), Stderr: strings.TrimSpace(stderrBuf.String())}
	if err == nil {
		return res, nil
	}
	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		res.TimedOut, res.ExitCode = true, 124
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		zzSet(res.ExitCode == 0, &res.ExitCode, 1)
		return res, nil
	}
	res.ExitCode, res.StartErr = 1, err.Error()
	return res, nil
}
func (s *Scheduler) prepareWatchProbe(ctx context.Context, bot config.BotConfig, sched config.ScheduleConfig, trigger string) (watchOutcome, error) {
	cmdStr := strings.TrimSpace(sched.WatchCommand)
	if cmdStr == "" || (trigger != "schedule" && trigger != "manual") {
		return watchOutcome{}, nil
	}
	rid, hubURL, masterToken := sched.EffectiveID(), "", ""
	if cfg := s.hub.Config(); cfg != nil {
		hubURL = cfg.HTTP.BaseURL()
		masterToken = cfg.HTTP.APIToken
	}
	timeoutSec, scopedTok := sched.EffectiveWatchTimeoutSec(), ""
	if s.hub != nil {
		scopedTok = s.hub.IssueScopedToken(hub.ScopedTokenClaims{BotID: bot.ID, Role: "watch_probe", CanApprove: false})
		defer s.hub.RevokeScopedToken(scopedTok)
	}
	var vaultEnv map[string]string
	if s.hub != nil && (len(bot.EnvRefs) > 0 || len(sched.EnvRefs) > 0) {
		vaultEnv, _ = s.hub.ResolveExecutionVaultEnv(bot, sched.EnvRefs, "")
	}
	probeStarted := s.currentTime()
	probe, err := runWatchProbe(ctx, bot, hubURL, masterToken, scopedTok, cmdStr, time.Duration(timeoutSec)*time.Second, vaultEnv)
	if err != nil {
		return watchOutcome{}, err
	}
	if len(vaultEnv) > 0 {
		probe.Stdout = redactVaultValues(probe.Stdout, vaultEnv)
		probe.Stderr = redactVaultValues(probe.Stderr, vaultEnv)
	}
	probeFinished := s.currentTime()
	probeDurMs := probeFinished.Sub(probeStarted).Milliseconds()
	probeDurMs = max(probeDurMs, 0)
	startedAt, checkedAt := probeStarted.UTC().Format(state.FixedWidthUTCFormat), probeFinished.UTC().Format(state.FixedWidthUTCFormat)
	prev, hasPrev := s.hub.GetRoutineWatchState(bot.ID, rid)
	emptyHash := sha256Hex("")
	recordSkipRun := func(staleErrRun *state.RoutineRun) *state.RoutineRun {
		recStartedAt, recFinishedAt := startedAt, checkedAt
		if staleErrRun != nil {
			if prevTS := state.NormalizeTimestampUTC(staleErrRun.StartedAt); prevTS != "" && prevTS > recStartedAt {
				if parsed, parseErr := time.Parse(time.RFC3339Nano, prevTS); parseErr == nil {
					bumped := parsed.Add(time.Millisecond).UTC().Format(state.FixedWidthUTCFormat)
					recStartedAt = bumped
					if recFinishedAt < bumped {
						recFinishedAt = bumped
					}
				}
			}
		}
		harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
		recRun := state.RoutineRun{BotID: bot.ID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "silent", Delivery: sched.EffectiveMainDelivery(), Harness: harnessUsed, Model: modelUsed, DurationMs: probeDurMs, StartedAt: recStartedAt, FinishedAt: recFinishedAt}
		if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
			recRun = saved
		}
		s.hub.BroadcastRoutineRun(recRun)
		s.hub.TriggerPostExecutionSync(bot.ID)
		return &recRun
	}
	maybeRecordSkipRun := func() *state.RoutineRun {
		if lastRun, ok := s.hub.LatestRoutineRun(bot.ID, rid); ok && lastRun.Status == "error" {
			return recordSkipRun(&lastRun)
		}
		if trigger == "manual" {
			return recordSkipRun(nil)
		}
		return nil
	}
	if probe.ExitCode == 0 && probe.Stdout == "" {
		s.clearRoutineFailureState(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: emptyHash, LastExitCode: 0, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		skippedRun := maybeRecordSkipRun()
		log.Printf("[scheduler] watch skip %s/%s (empty output, trigger=%s)", bot.ID, rid, trigger)
		return watchOutcome{skip: true, skippedRun: skippedRun}, nil
	}
	if probe.ExitCode == 0 {
		hash := sha256Hex(probe.Stdout)
		if hasPrev && prev.LastExitCode == 0 && prev.LastHash == hash {
			s.clearRoutineFailureState(bot.ID, rid)
			if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: prev.LastExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt}); upErr != nil {
				log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
			}
			skippedRun := maybeRecordSkipRun()
			log.Printf("[scheduler] watch skip %s/%s (unchanged output, trigger=%s)", bot.ID, rid, trigger)
			return watchOutcome{skip: true, skippedRun: skippedRun}, nil
		}
		if trigger == "schedule" {
			if inBackoff, bState := s.checkWatchFailureBackoff(bot.ID, rid, hash); inBackoff {
				_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: prev.LastExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt})
				log.Printf("[scheduler] watch skip %s/%s (failure backoff until %s, failures=%d)", bot.ID, rid, bState.nextRetryAt.UTC().Format(time.RFC3339), bState.failCount)
				return watchOutcome{skip: true}, nil
			}
		}
		_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: prev.LastExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt})
		return watchOutcome{probeHash: hash, promptSuffix: "\n\n[Watch Probe Output]\n" + truncateWatchOutput(probe.Stdout, maxWatchPromptBytes), pendingState: &state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: hash, LastExitCode: 0, LastCheckedAt: checkedAt}}, nil
	}
	combined := formatWatchErrorOutput(probe, timeoutSec)
	hash, probeErrMsg := sha256Hex(fmt.Sprintf("exit=%d\n%s", probe.ExitCode, combined)), formatWatchProbeErrorMessage(probe.ExitCode, combined)
	if isWatchProbeExecFailure(probe) {
		s.clearWatchFailureBackoff(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: hash, LastExitCode: probe.ExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		watchFailOpts := routineFailureOptions{HardFailure: !probe.TimedOut, FailureCode: RoutineFailureCodeWatchExecFailed}
		if probe.TimedOut {
			watchFailOpts.FailureCode = RoutineFailureCodeTimeout
		}
		sameErr := hasPrev && prev.LastExitCode == probe.ExitCode && prev.LastHash == hash
		latest, hasLatest := s.hub.LatestRoutineRun(bot.ID, rid)
		if alreadyRecorded := sameErr && hasLatest && latest.Status == "error" && latest.Error == probeErrMsg; trigger != "manual" && alreadyRecorded {
			s.notifyRoutineFailureWithOpts(bot.ID, rid, sched, latest, trigger, watchFailOpts)
			log.Printf("[scheduler] watch exec error unchanged %s/%s (exit=%d, trigger=%s)", bot.ID, rid, probe.ExitCode, trigger)
			return watchOutcome{skip: true}, nil
		}
		harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
		recRun := state.RoutineRun{BotID: bot.ID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: sched.EffectiveMainDelivery(), Harness: harnessUsed, Model: modelUsed, Error: probeErrMsg, DurationMs: probeDurMs, StartedAt: startedAt, FinishedAt: checkedAt}
		if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
			recRun = saved
		}
		s.notifyRoutineFailureWithOpts(bot.ID, rid, sched, recRun, trigger, watchFailOpts)
		s.hub.BroadcastRoutineRun(recRun)
		log.Printf("[scheduler] watch exec error %s/%s (exit=%d, trigger=%s): %s", bot.ID, rid, probe.ExitCode, trigger, probeErrMsg)
		return watchOutcome{skip: true, skippedRun: &recRun, fatalErr: errors.New(probeErrMsg)}, nil
	}
	if hasPrev && prev.LastExitCode == probe.ExitCode && prev.LastHash == hash {
		s.clearWatchFailureBackoff(bot.ID, rid)
		if upErr := s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: prev.LastExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt}); upErr != nil {
			log.Printf("[scheduler] update watch state failed %s/%s: %v", bot.ID, rid, upErr)
		}
		if trigger == "manual" {
			harnessUsed, modelUsed := s.resolveRoutineTarget(bot, sched)
			recRun := state.RoutineRun{BotID: bot.ID, RoutineID: rid, RoutineName: sched.Name, Trigger: trigger, Status: "error", Delivery: sched.EffectiveMainDelivery(), Harness: harnessUsed, Model: modelUsed, Error: probeErrMsg, DurationMs: probeDurMs, StartedAt: startedAt, FinishedAt: checkedAt}
			if saved, recErr := s.hub.RecordRoutineRun(recRun); recErr == nil {
				recRun = saved
			}
			s.notifyRoutineFailure(bot.ID, rid, sched, recRun, trigger)
			s.hub.BroadcastRoutineRun(recRun)
			log.Printf("[scheduler] watch manual error %s/%s (unchanged error exit=%d): %s", bot.ID, rid, probe.ExitCode, probeErrMsg)
			return watchOutcome{skip: true, skippedRun: &recRun, fatalErr: errors.New(probeErrMsg)}, nil
		}
		log.Printf("[scheduler] watch skip %s/%s (unchanged error exit=%d, trigger=%s)", bot.ID, rid, probe.ExitCode, trigger)
		return watchOutcome{skip: true}, nil
	}
	if trigger == "schedule" {
		if inBackoff, bState := s.checkWatchFailureBackoff(bot.ID, rid, hash); inBackoff {
			_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: probe.ExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt})
			log.Printf("[scheduler] watch skip %s/%s (error failure backoff until %s, failures=%d)", bot.ID, rid, bState.nextRetryAt.UTC().Format(time.RFC3339), bState.failCount)
			return watchOutcome{skip: true}, nil
		}
	}
	_ = s.hub.UpsertRoutineWatchState(state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: prev.LastHash, LastExitCode: prev.LastExitCode, LastCheckedAt: checkedAt, LastTriggeredAt: prev.LastTriggeredAt})
	display := combined
	display = cmp.Or(display, "(no output)")
	return watchOutcome{probeHash: hash, probeError: probeErrMsg, promptSuffix: fmt.Sprintf("\n\n[Watch Probe Error (exit=%d)]\n%s", probe.ExitCode, truncateWatchOutput(display, maxWatchPromptBytes)), pendingState: &state.RoutineWatchState{BotID: bot.ID, RoutineID: rid, LastHash: hash, LastExitCode: probe.ExitCode, LastCheckedAt: checkedAt}}, nil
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
