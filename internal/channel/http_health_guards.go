package channel

import (
	"bot-hub/internal/protocol"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	healthTmpPackCountWarn           = 10
	healthTmpPackBytesWarn           = int64(512) << 20
	healthTmpPackCountError          = 50
	healthTmpPackBytesError          = int64(2) << 30
	healthRunnerVersionMismatchGrace = 60 * time.Second
)

func (s *HTTPServer) collectIncidentHealthGuards(now time.Time, stuckThreshold time.Duration, stuckSec int, principal authPrincipal) []HealthIssue {
	var issues []HealthIssue
	stateDir := s.meshProfileStateDir()
	mirrorsDir := ""
	if s.hub != nil && s.hub.Mirrors() != nil {
		mirrorsDir = s.hub.Mirrors().MirrorsDir()
	}
	if strings.TrimSpace(mirrorsDir) == "" && stateDir != "" {
		mirrorsDir = filepath.Join(stateDir, "mirrors")
	}
	if mirrorsDir != "" {
		issues = append(issues, checkMirrorTmpPackHealth(mirrorsDir)...)
	}
	if stateDir != "" {
		issues = append(issues, checkRunnerVersionHealth(stateDir, protocol.AppVersion, now, principal)...)
	}
	if s.hub != nil && s.hub.Store() != nil {
		issues = append(issues, checkDetachedInFlightRunsHealth(s.hub.Store(), now, stuckThreshold, stuckSec, principal, func(botID string) bool {
			return s.isBotPrivateForPrincipal(botID, principal)
		})...)
	}
	return issues
}

func checkMirrorTmpPackHealth(mirrorsDir string) []HealthIssue {
	entries, err := os.ReadDir(mirrorsDir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var (
		issues     []HealthIssue
		totalCount int
		totalBytes int64
		flaggedAny bool
	)
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasSuffix(ent.Name(), ".git") {
			continue
		}
		packDir := filepath.Join(mirrorsDir, ent.Name(), "objects", "pack")
		packEntries, perr := os.ReadDir(packDir)
		if perr != nil {
			continue
		}
		var (
			count int
			bytes int64
		)
		for _, pe := range packEntries {
			if pe.IsDir() || !strings.HasPrefix(pe.Name(), "tmp_pack_") {
				continue
			}
			count++
			if info, ierr := pe.Info(); ierr == nil {
				bytes += info.Size()
			}
		}
		totalCount += count
		totalBytes += bytes
		if count > healthTmpPackCountWarn || bytes > healthTmpPackBytesWarn {
			flaggedAny = true
			sev := healthSeverityWarn
			if count > healthTmpPackCountError || bytes > healthTmpPackBytesError {
				sev = healthSeverityError
			}
			issues = append(issues, HealthIssue{
				Severity: sev,
				Kind:     "mirror",
				Code:     "mirror_tmp_pack_backlog",
				TargetID: ent.Name(),
				Message:  fmt.Sprintf("mirror %s has %d leftover tmp_pack files (%.1f MiB)", ent.Name(), count, float64(bytes)/(1<<20)),
				Detail:   fmt.Sprintf("count=%d bytes=%d", count, bytes),
			})
		}
	}
	if !flaggedAny && (totalCount > healthTmpPackCountWarn || totalBytes > healthTmpPackBytesWarn) {
		sev := healthSeverityWarn
		if totalCount > healthTmpPackCountError || totalBytes > healthTmpPackBytesError {
			sev = healthSeverityError
		}
		issues = append(issues, HealthIssue{
			Severity: sev,
			Kind:     "mirror",
			Code:     "mirror_tmp_pack_backlog",
			TargetID: "mirrors",
			Message:  fmt.Sprintf("mirrors have %d leftover tmp_pack files (%.1f MiB)", totalCount, float64(totalBytes)/(1<<20)),
			Detail:   fmt.Sprintf("count=%d bytes=%d", totalCount, totalBytes),
		})
	}
	return issues
}

func checkRunnerVersionHealth(stateDir, appVersion string, now time.Time, principal authPrincipal) []HealthIssue {
	appVer := strings.TrimSpace(appVersion)
	if appVer == "" {
		return nil
	}
	meta, err := runnerd.ReadMeta(stateDir)
	if err != nil {
		return nil
	}
	runnerVer := strings.TrimSpace(meta.Version)
	if runnerVer == "" || runnerVer == appVer {
		return nil
	}
	if ts, ok := parseHealthTimestamp(meta.StartedAt); ok {
		if now.Sub(ts) >= 0 && now.Sub(ts) < healthRunnerVersionMismatchGrace {
			return nil
		}
	}
	detail := ""
	if principal.Kind != principalScoped && meta.PID > 0 {
		detail = fmt.Sprintf("pid=%d", meta.PID)
	}
	return []HealthIssue{{
		Severity: healthSeverityWarn,
		Kind:     "runner",
		Code:     "runner_version_mismatch",
		TargetID: "runner-daemon",
		Message:  fmt.Sprintf("runner-daemon version %s does not match pebble version %s", runnerVer, appVer),
		Detail:   detail,
	}}
}

func checkDetachedInFlightRunsHealth(store *state.Store, now time.Time, stuckThreshold time.Duration, stuckSec int, _ authPrincipal, isPrivateFn func(string) bool) []HealthIssue {
	runs, err := store.ListRunningInFlightRuns()
	if err != nil || len(runs) == 0 {
		return nil
	}
	var issues []HealthIssue
	for _, run := range runs {
		if !run.RunnerDetached || run.Status != state.InFlightStatusRunning {
			continue
		}
		rawTS := strings.TrimSpace(run.UpdatedAt)
		lastTS, ok := parseHealthTimestamp(rawTS)
		if !ok {
			rawTS = strings.TrimSpace(run.CreatedAt)
			lastTS, ok = parseHealthTimestamp(rawTS)
		}
		if !ok || now.Sub(lastTS) <= stuckThreshold {
			continue
		}
		detail := ""
		if isPrivateFn == nil || !isPrivateFn(run.BotID) {
			var parts []string
			if run.OwnerKind != "" {
				parts = append(parts, "ownerKind="+run.OwnerKind)
			}
			parts = append(parts, fmt.Sprintf("lastSeq=%d", run.LastSeq))
			if rawTS != "" {
				parts = append(parts, "updatedAt="+rawTS)
			}
			detail = strings.Join(parts, " ")
		}
		issues = append(issues, HealthIssue{
			Severity: healthSeverityError,
			Kind:     "inflight",
			Code:     "inflight_detached_stalled",
			BotID:    run.BotID,
			TargetID: run.RunID,
			Message:  fmt.Sprintf("detached inflight run has no progress for longer than %ds", stuckSec),
			Detail:   detail,
		})
	}
	return issues
}
