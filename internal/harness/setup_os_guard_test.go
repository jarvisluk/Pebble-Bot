package harness

import (
	"strings"
	"testing"
)

func TestInstallAutoInstallGuardByOS(t *testing.T) {
	t.Parallel()

	bashTargets := []string{"opencode", "qoder", "claude", "grok", "kimi", "minimax"}
	for _, target := range bashTargets {
		winMeta := harnessInstallMetaForOS(target, "windows")
		if winMeta.CanAutoInstall {
			t.Fatalf("expected CanAutoInstall=false on windows for %q", target)
		}
		if cmd, err := installCommandForTargetOS(target, "windows"); err == nil || len(cmd) > 0 {
			t.Fatalf("expected error on windows for %q, got cmd=%v err=%v", target, cmd, err)
		} else if !strings.Contains(err.Error(), "Windows") {
			t.Fatalf("expected Windows guidance in error for %q, got %v", target, err)
		}

		for _, unixOS := range []string{"darwin", "linux"} {
			unixMeta := harnessInstallMetaForOS(target, unixOS)
			if !unixMeta.CanAutoInstall {
				t.Fatalf("expected CanAutoInstall=true on %s for %q", unixOS, target)
			}
			cmd, err := installCommandForTargetOS(target, unixOS)
			if err != nil || len(cmd) < 3 || cmd[0] != "bash" {
				t.Fatalf("expected bash install command on %s for %q, got cmd=%v err=%v", unixOS, target, cmd, err)
			}
		}
	}

	npmTargets := []string{"codebuddy", "codex", "pi", "dsh", "copilot", "qwen"}
	for _, target := range npmTargets {
		winMeta := harnessInstallMetaForOS(target, "windows")
		if !winMeta.CanAutoInstall {
			t.Fatalf("expected npm target %q to keep CanAutoInstall=true on windows", target)
		}
	}

	if piMeta := harnessInstallMetaForOS("pi", "darwin"); !strings.Contains(piMeta.Command, "@earendil-works/pi-coding-agent") {
		t.Fatalf("expected pi install meta to use @earendil-works/pi-coding-agent, got %q", piMeta.Command)
	}
	if dshMeta := harnessInstallMetaForOS("dsh", "darwin"); !strings.Contains(dshMeta.Command, "@deepseek-ai/dsh") {
		t.Fatalf("expected dsh install meta to use @deepseek-ai/dsh, got %q", dshMeta.Command)
	}
}
