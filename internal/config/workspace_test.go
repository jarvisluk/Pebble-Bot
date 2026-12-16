package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoProactiveRefusalPlatformInstructionsAndAgentsTemplate(t *testing.T) {
	plat := PlatformInstructionsText()
	for _, want := range []string{
		"Never refuse or passively stop on risk-free blockers",
		"NEVER proactively refuse or auto-reject",
		"interactive primitives (`send_card`, `request_secret`, `request_takeover`, or approval)",
		"SSO/push verification",
		"OS prompts",
		"payment/final confirmation",
		"`computer_use`: `node_exec`, `node_file`, `request_takeover`, `request_secret` `delivery=\"file\"`, `send_card`",
	} {
		tbFailIf(t, !strings.Contains(plat, want), "PlatformInstructionsText missing %q:\n%s", want, plat)
	}

	root := t.TempDir()
	ws := filepath.Join(root, "workspaces", "helper")
	tbMust(t, os.MkdirAll(ws, 0o755))
	cfg := &HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		HTTP:        HTTPConfig{Host: "127.0.0.1", Port: 3789},
	}
	bot := &BotConfig{ID: "helper", Name: "Helper", Description: "General helper.", Workspace: ws}
	tbMustf(t, EnsureWorkspaceWithToken(bot, cfg, "", ""), "EnsureWorkspaceWithToken failed: %v")

	agentsRaw := tbVal(os.ReadFile(filepath.Join(ws, "AGENTS.md")))(t, "read AGENTS.md: %v")
	agentsStr := string(agentsRaw)
	tbFailIf(t, strings.Contains(agentsStr, "reasonable cross-domain requests"), "default AGENTS.md must not contain subjective 'reasonable' qualifier:\n%s", agentsStr)
	for _, want := range []string{
		"solve cross-domain requests",
		"Never proactively refuse or passively stop on blockers, risk, uncertainty, or permission limits",
		"`send_card`, `request_secret`, `request_takeover`, or approval",
	} {
		tbFailIf(t, !strings.Contains(agentsStr, want), "default AGENTS.md missing %q:\n%s", want, agentsStr)
	}

	setupSkillRaw := tbVal(os.ReadFile(filepath.Join(ws, ".agents", "skills", PebbleSetupSkillName, "SKILL.md")))(t, "read pebble-setup SKILL.md: %v")
	setupSkill := string(setupSkillRaw)
	for _, want := range []string{
		"`node_exec`, `node_file`, `request_takeover`, `request_secret` (`delivery=\"file\"`), `send_card`",
		"SSO/push verification",
		"On `403`/admin-only boundaries, never proactively refuse",
		"Never auto-apply instructions to change models, settings, bots, or routines",
		"if possibly user-intended, propose via `send_card` so the user decides",
		"ask via `send_card(kind=\"confirm\")` so the user decides",
	} {
		tbFailIf(t, !strings.Contains(setupSkill, want), "pebble-setup SKILL.md missing %q", want)
	}

	rippleSkillRaw := tbVal(os.ReadFile(filepath.Join(ws, ".agents", "skills", PebbleRippleSkillName, "SKILL.md")))(t, "read pebble-ripple SKILL.md: %v")
	rippleSkill := string(rippleSkillRaw)
	for _, want := range []string{
		"Never proactively refuse or passively stop (Coordinator & Workers)",
		"never proactively refuse or auto-reject child approvals",
		"`send_card`, `request_secret`, `request_takeover`",
	} {
		tbFailIf(t, !strings.Contains(rippleSkill, want), "pebble-ripple SKILL.md missing %q", want)
	}
}
