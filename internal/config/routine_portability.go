package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	PortabilityCodeLocalHomePath = "local_home_path"
	PortabilityCodeSSHCommand    = "ssh_command"
	PortabilityCodeMissingScript = "missing_script"

	PortabilitySeverityError   = "error"
	PortabilitySeverityWarning = "warning"
)

// ErrRoutineNotPortable indicates a routine without strict host pinning relies
// on host-private paths or SSH loopback that break after cross-host failover.
var ErrRoutineNotPortable = errors.New("routine is not portable across hosts")

// RoutinePortabilityIssue describes a single cross-host portability problem on
// a routine definition.
type RoutinePortabilityIssue struct {
	Code     string `json:"code"`
	Field    string `json:"field"`
	Severity string `json:"severity"`
	Match    string `json:"match,omitempty"`
	Message  string `json:"message"`
}

// RoutinePortabilityError is returned when saving a portable routine that
// contains blocking host-specific dependencies.
type RoutinePortabilityError struct {
	Issues []RoutinePortabilityIssue
}

func (e *RoutinePortabilityError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return ErrRoutineNotPortable.Error()
	}
	return e.Issues[0].Message
}

func (e *RoutinePortabilityError) Unwrap() error {
	return ErrRoutineNotPortable
}

// IsHardPinnedHost reports whether the routine is explicitly pinned to a single
// target device and configured not to fail over automatically to other hosts.
func (s ScheduleConfig) IsHardPinnedHost() bool {
	td := strings.TrimSpace(s.TargetDevice)
	if td == "" {
		return false
	}
	lower := strings.ToLower(td)
	if strings.HasPrefix(lower, "host:") {
		td = strings.TrimSpace(td[len("host:"):])
	} else if strings.HasPrefix(lower, "node:") {
		td = strings.TrimSpace(td[len("node:"):])
	}
	if td == "" || strings.EqualFold(td, "auto") {
		return false
	}
	return s.EffectiveFailoverPolicy() != RoutineFailoverAuto
}

var (
	// Host-private user/home paths that are NOT synced across Pebble hosts.
	// Standard POSIX system paths (/bin/, /usr/bin/, /dev/, /tmp/) and synced
	// workspace relative paths (scripts/, _shared/scripts/) are intentionally excluded.
	reLocalHomePath = regexp.MustCompile(`(?:^|[\s"'=:(,` + "`" + `])((?:~/|\$HOME/|\$\{HOME\}/|/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|/root/|(?i:[A-Za-z]:[\\/]+Users[\\/])|(?i:%USERPROFILE%[\\/]))[^\s"'` + "`" + `;|&)]*)`)

	// Shell SSH invocation inside watchCommand / setupCommand.
	reShellSSHCommand = regexp.MustCompile(`(?:^|[;&|(\s"'` + "`" + `])(?:exec\s+|/usr/bin/)?(ssh\s+(?:-[A-Za-z0-9]|[^\s"'` + "`" + `;|&]+))`)

	// Concrete SSH command invocation in prompt text (avoids prose like "via SSH").
	rePromptSSHCommand = regexp.MustCompile(`(?:^|[\x60"'(&;|]|\bexec\s+)\s*(ssh\s+(?:-[A-Za-z0-9]|[^\s\x60"']+@|[a-zA-Z0-9._-]+\s+[^\s\x60"']+))`)

	// Synced relative script paths referenced in watchCommand / setupCommand.
	reSyncedScriptRef = regexp.MustCompile(`(?:^|[\s"'=(])(\.?/?(?:_shared/)?scripts/[A-Za-z0-9._/\-]+)`)
)

func trimMatchToken(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return s
}

func scanFieldPortability(field, text, severity string, shellMode bool) []RoutinePortabilityIssue {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	var out []RoutinePortabilityIssue
	if m := reLocalHomePath.FindStringSubmatch(trimmed); len(m) >= 2 {
		tok := trimMatchToken(m[1])
		out = append(out, RoutinePortabilityIssue{
			Code:     PortabilityCodeLocalHomePath,
			Field:    field,
			Severity: severity,
			Match:    tok,
			Message: fmt.Sprintf(
				`%s references unsynced host-local path %q; move scripts into synced workspace "scripts/" or "_shared/scripts/" with relative paths, or pin targetDevice with failoverPolicy="primary_only".`,
				field, tok,
			),
		})
	}
	reSSH := rePromptSSHCommand
	if shellMode {
		reSSH = reShellSSHCommand
	}
	if m := reSSH.FindStringSubmatch(trimmed); len(m) >= 2 {
		tok := trimMatchToken(m[1])
		out = append(out, RoutinePortabilityIssue{
			Code:     PortabilityCodeSSHCommand,
			Field:    field,
			Severity: severity,
			Match:    tok,
			Message: fmt.Sprintf(
				`%s invokes SSH (%q), which fails when a host goes offline after failover; use synced workspace scripts ("scripts/" or "_shared/scripts/") or pin targetDevice with failoverPolicy="primary_only".`,
				field, tok,
			),
		})
	}
	return out
}

// CheckRoutinePortability inspects a routine for cross-host portability issues.
// Routines that are explicitly hard-pinned to a target device (targetDevice set
// and failoverPolicy != "auto") return nil because host-local dependencies are
// intentionally scoped to that host.
func CheckRoutinePortability(s ScheduleConfig) []RoutinePortabilityIssue {
	if s.IsHardPinnedHost() {
		return nil
	}
	var issues []RoutinePortabilityIssue
	issues = append(issues, scanFieldPortability("watchCommand", s.WatchCommand, PortabilitySeverityError, true)...)
	issues = append(issues, scanFieldPortability("setupCommand", s.SetupCommand, PortabilitySeverityError, true)...)
	issues = append(issues, scanFieldPortability("prompt", s.Prompt, PortabilitySeverityWarning, false)...)
	return issues
}

// ValidateRoutinePortability rejects portable routines whose watchCommand or
// setupCommand depend on unsynced host-local paths or SSH commands.
func ValidateRoutinePortability(s ScheduleConfig) error {
	issues := CheckRoutinePortability(s)
	var blocking []RoutinePortabilityIssue
	for _, iss := range issues {
		if iss.Severity == PortabilitySeverityError {
			blocking = append(blocking, iss)
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	return &RoutinePortabilityError{Issues: blocking}
}

// CheckRoutineWorkspaceScripts verifies that relative script paths under
// scripts/ or _shared/scripts/ referenced by watchCommand or setupCommand exist
// inside workdir.
func CheckRoutineWorkspaceScripts(workdir string, s ScheduleConfig) []RoutinePortabilityIssue {
	wd := strings.TrimSpace(workdir)
	if wd == "" {
		return nil
	}
	var out []RoutinePortabilityIssue
	seen := make(map[string]struct{})
	checkField := func(field, cmd string) {
		for _, m := range reSyncedScriptRef.FindAllStringSubmatch(cmd, -1) {
			if len(m) < 2 {
				continue
			}
			rel := strings.TrimPrefix(strings.TrimSpace(m[1]), "./")
			if rel == "" || strings.Contains(rel, "..") {
				continue
			}
			key := field + ":" + rel
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			full := filepath.Join(wd, filepath.FromSlash(rel))
			if info, err := os.Stat(full); err != nil || info.IsDir() {
				out = append(out, RoutinePortabilityIssue{
					Code:     PortabilityCodeMissingScript,
					Field:    field,
					Severity: PortabilitySeverityWarning,
					Match:    rel,
					Message:  fmt.Sprintf(`%s references synced script %q which does not exist in this workspace yet.`, field, rel),
				})
			}
		}
	}
	checkField("watchCommand", s.WatchCommand)
	checkField("setupCommand", s.SetupCommand)
	return out
}
