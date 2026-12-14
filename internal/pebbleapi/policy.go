package pebbleapi

import (
	"fmt"
	"strings"

	"bot-hub/internal/config"
)

const RoleComputerUse = "computer_use"

type Capability string

const (
	CapBotRead         Capability = "bot.read"
	CapBotMutate       Capability = "bot.mutate"
	CapBotMessage      Capability = "bot.message"
	CapBotSend         Capability = "bot.send"
	CapSettingsRead    Capability = "settings.read"
	CapSettingsMutate  Capability = "settings.mutate"
	CapSessionRead     Capability = "session.read"
	CapSessionMutate   Capability = "session.mutate"
	CapCacheRead       Capability = "cache.read"
	CapCacheMutate     Capability = "cache.mutate"
	CapRoutineRead     Capability = "routine.read"
	CapRoutineMutate   Capability = "routine.mutate"
	CapTaskRead        Capability = "task.read"
	CapTaskMutate      Capability = "task.mutate"
	CapTaskApprove     Capability = "task.approve"
	CapRippleRead      Capability = "ripple.read"
	CapRippleMutate    Capability = "ripple.mutate"
	CapWorktreeRead    Capability = "worktree.read"
	CapWorktreeMutate  Capability = "worktree.mutate"
	CapMemoryRead      Capability = "memory.read"
	CapMemoryMutate    Capability = "memory.mutate"
	CapNodeList        Capability = "node.list"
	CapNodeExec        Capability = "node.exec"
	CapNodeFile        Capability = "node.file"
	CapProjectRead     Capability = "project.read"
	CapProjectFocus    Capability = "project.focus"
	CapProjectSync     Capability = "project.sync"
	CapProjectRegister Capability = "project.register"
	CapProjectAdmin    Capability = "project.admin"
	CapDesktopRead     Capability = "desktop.read"
	CapDesktopTask     Capability = "desktop.task"
	CapDesktopTakeover Capability = "desktop.takeover"
	CapDesktopAdmin    Capability = "desktop.admin"
	CapIntranetRead    Capability = "intranet.read"
	CapStageOpen       Capability = "stage.open"
	CapCardSend        Capability = "card.send"
	CapSecretRequest   Capability = "secret.request"
	CapUpdate          Capability = "update"
)

func ComputerUseCapabilities() []Capability {
	return []Capability{
		CapNodeExec,
		CapNodeFile,
		CapDesktopTakeover,
		CapSecretRequest,
	}
}

const ScopedTokenPrefix = "pbl_s_"

type Policy struct {
	Role                  string
	CoordinatorCanApprove bool
	SelfBotID             string
	ScopedToken           bool
}

func PolicyFromEnv(selfBotID string) Policy {
	tok := strings.TrimSpace(config.LookupEnv("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN"))
	taskID := strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", ""))
	return Policy{
		Role:                  strings.TrimSpace(config.LookupEnv("PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE")),
		CoordinatorCanApprove: config.LookupEnv("PEBBLE_COORDINATOR_CAN_APPROVE", "") == "1",
		SelfBotID:             strings.TrimSpace(selfBotID),
		ScopedToken:           strings.HasPrefix(tok, ScopedTokenPrefix) || taskID != "",
	}
}

func (p Policy) IsComputerUse() bool {
	return strings.EqualFold(strings.TrimSpace(p.Role), RoleComputerUse)
}

func (p Policy) CanApproveTasks() bool {
	if p.IsComputerUse() {
		return false
	}
	if p.ScopedToken {
		return p.CoordinatorCanApprove
	}
	if strings.TrimSpace(p.SelfBotID) == "" {
		return true
	}
	return p.CoordinatorCanApprove
}

func (p Policy) AllowsCapability(cap Capability) bool {
	return p.Check(cap, string(cap)) == nil
}

func (p Policy) Check(cap Capability, actionLabel string) error {
	label := strings.TrimSpace(actionLabel)
	if label == "" {
		label = string(cap)
	}
	if p.IsComputerUse() {
		switch cap {
		case CapNodeExec, CapNodeFile, CapDesktopTakeover, CapSecretRequest:
			return nil
		default:
			return fmt.Errorf("%s cannot be called from inside a computer-use worker", label)
		}
	}
	if cap == CapTaskApprove && !p.CanApproveTasks() {
		return fmt.Errorf("%s requires coordinator approval permission (PEBBLE_COORDINATOR_CAN_APPROVE=1)", label)
	}
	return nil
}
