package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRoutinePortabilityValidationAndPinningDefaults(t *testing.T) {
	t.Parallel()

	// 1. Portable routine using synced relative paths passes with 0 issues.
	portable := ScheduleConfig{
		ID:           "ci-watch",
		Name:         "CI Watch",
		EveryMinutes: 10,
		WatchCommand: "python3 _shared/scripts/ci_watch.py --fp",
		SetupCommand: "bash scripts/bootstrap.sh",
		Prompt:       "Inspect new CI failures using _shared/scripts/ci_watch.py --report.",
	}
	if issues := CheckRoutinePortability(portable); len(issues) != 0 {
		t.Fatalf("expected 0 portability issues for synced relative script, got %+v", issues)
	}
	if err := ValidateRoutinePortability(portable); err != nil {
		t.Fatalf("expected portable routine to validate cleanly, got %v", err)
	}

	// 2. Standard system paths (/usr/bin, /bin, /dev/null) must not trigger false positives.
	sysPaths := ScheduleConfig{
		ID:           "sys-check",
		Name:         "Sys Check",
		EveryMinutes: 10,
		WatchCommand: "/usr/bin/env python3 scripts/check.py 2>/dev/null",
		Prompt:       "Report issues.",
	}
	if err := ValidateRoutinePortability(sysPaths); err != nil {
		t.Fatalf("expected system paths to be allowed, got %v", err)
	}

	// 3. Unpinned routine with host-private home path or SSH in watchCommand/setupCommand is blocked.
	blockedCases := []struct {
		name     string
		sched    ScheduleConfig
		wantCode string
	}{
		{
			name: "watch $HOME path",
			sched: ScheduleConfig{
				Name: "CI", EveryMinutes: 10, Prompt: "check",
				WatchCommand: `python3 "$HOME/.ezra-mail-watch.py" --ci-fp-other`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
		{
			name: "watch tilde path",
			sched: ScheduleConfig{
				Name: "CI", EveryMinutes: 10, Prompt: "check",
				WatchCommand: `bash ~/private/watch.sh`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
		{
			name: "watch /home/user path",
			sched: ScheduleConfig{
				Name: "CI", EveryMinutes: 10, Prompt: "check",
				WatchCommand: `python3 /home/acer/scripts/monitor.py`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
		{
			name: "watch /Users/user path",
			sched: ScheduleConfig{
				Name: "CI", EveryMinutes: 10, Prompt: "check",
				WatchCommand: `bash /Users/zippy/local.sh`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
		{
			name: "watch ssh loopback",
			sched: ScheduleConfig{
				Name: "CI", EveryMinutes: 10, Prompt: "check",
				WatchCommand: `ssh -o BatchMode=yes acer python3 check.py`,
			},
			wantCode: PortabilityCodeSSHCommand,
		},
		{
			name: "setupCommand local path",
			sched: ScheduleConfig{
				Name: "Setup", EveryMinutes: 10, Prompt: "check",
				SetupCommand: `cp /home/acer/tools.py ./scripts/`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
		{
			name: "targetDevice with failoverPolicy=auto is still portable and blocked",
			sched: ScheduleConfig{
				Name: "SoftPin", EveryMinutes: 10, Prompt: "check",
				TargetDevice:   "predator-a0c1",
				FailoverPolicy: RoutineFailoverAuto,
				WatchCommand:   `bash ~/local.sh`,
			},
			wantCode: PortabilityCodeLocalHomePath,
		},
	}
	for _, tc := range blockedCases {
		err := ValidateRoutinePortability(tc.sched)
		if err == nil {
			t.Fatalf("%s: expected ErrRoutineNotPortable, got nil", tc.name)
		}
		if !errors.Is(err, ErrRoutineNotPortable) {
			t.Fatalf("%s: expected errors.Is(ErrRoutineNotPortable), got %v", tc.name, err)
		}
		var pe *RoutinePortabilityError
		if !errors.As(err, &pe) || len(pe.Issues) == 0 || pe.Issues[0].Code != tc.wantCode {
			t.Fatalf("%s: expected code %q, got %+v", tc.name, tc.wantCode, pe)
		}
	}

	// 4. Hard-pinned targetDevice defaults EffectiveFailoverPolicy() to primary_only and permits host-local paths.
	pinnedDefault := ScheduleConfig{
		Name:         "Xcode Build",
		EveryMinutes: 60,
		TargetDevice: "mac-mini",
		WatchCommand: "bash ~/xcode-check.sh",
		Prompt:       "Run local Xcode build.",
	}
	if got := pinnedDefault.EffectiveFailoverPolicy(); got != RoutineFailoverPrimaryOnly {
		t.Fatalf("expected pinned targetDevice without explicit failoverPolicy to default to primary_only, got %q", got)
	}
	if !pinnedDefault.IsHardPinnedHost() {
		t.Fatal("expected pinnedDefault.IsHardPinnedHost() == true")
	}
	if err := ValidateRoutinePortability(pinnedDefault); err != nil {
		t.Fatalf("expected hard-pinned routine to allow host-local path, got %v", err)
	}

	// 5. Host-local path in prompt only produces warning (non-blocking).
	promptWarn := ScheduleConfig{
		Name:         "Audit",
		EveryMinutes: 60,
		Prompt:       "Read /home/acer/srv/pebble/workspaces/prism/memory/items/ and summarize.",
	}
	if err := ValidateRoutinePortability(promptWarn); err != nil {
		t.Fatalf("expected prompt-only issue to be non-blocking warning, got err=%v", err)
	}
	issues := CheckRoutinePortability(promptWarn)
	if len(issues) != 1 || issues[0].Severity != PortabilitySeverityWarning || issues[0].Field != "prompt" {
		t.Fatalf("expected 1 prompt warning, got %+v", issues)
	}

	// 6. Workspace script existence preflight check.
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "scripts", "exists.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if missing := CheckRoutineWorkspaceScripts(ws, ScheduleConfig{WatchCommand: "bash scripts/exists.sh"}); len(missing) != 0 {
		t.Fatalf("expected 0 missing scripts for existing file, got %+v", missing)
	}
	missing := CheckRoutineWorkspaceScripts(ws, ScheduleConfig{WatchCommand: "bash scripts/nope.sh"})
	if len(missing) != 1 || missing[0].Code != PortabilityCodeMissingScript || missing[0].Match != "scripts/nope.sh" {
		t.Fatalf("expected missing_script warning for scripts/nope.sh, got %+v", missing)
	}
}
