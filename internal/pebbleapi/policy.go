package pebbleapi

import (
	"bot-hub/internal/config"
	"cmp"
	"fmt"
	"strings"
)

const RoleComputerUse = "computer_use"

type Capability string

const CapBotRead, CapBotMutate, CapBotMessage, CapBotSend, CapSettingsRead, CapSettingsMutate, CapSessionRead, CapSessionMutate, CapCacheRead, CapCacheMutate, CapRoutineRead, CapRoutineMutate Capability = "bot.read", "bot.mutate", "bot.message", "bot.send", "settings.read", "settings.mutate", "session.read", "session.mutate", "cache.read", "cache.mutate", "routine.read", "routine.mutate"
const CapTaskRead, CapTaskMutate, CapTaskApprove, CapRippleRead, CapRippleMutate, CapWorktreeRead, CapWorktreeMutate, CapMemoryRead, CapMemoryMutate, CapNodeList, CapNodeExec, CapNodeFile Capability = "task.read", "task.mutate", "task.approve", "ripple.read", "ripple.mutate", "worktree.read", "worktree.mutate", "memory.read", "memory.mutate", "node.list", "node.exec", "node.file"
const CapProjectRead, CapProjectFocus, CapProjectSync, CapProjectRegister, CapProjectAdmin, CapDesktopRead, CapDesktopTask, CapDesktopTakeover, CapDesktopTakeoverRevoke, CapDesktopAdmin, CapIntranetRead, CapStageOpen, CapCardSend Capability = "project.read", "project.focus", "project.sync", "project.register", "project.admin", "desktop.read", "desktop.task", "desktop.takeover", "desktop.takeover.revoke", "desktop.admin", "intranet.read", "stage.open", "card.send"
const CapSecretRequest, CapUpdate, CapSyncRead, CapSyncMutate, CapVaultList, CapVaultUse, CapVaultPasskey, CapVaultOTP, CapVaultPropose, CapVaultAdmin Capability = "secret.request", "update", "sync.read", "sync.mutate", "vault.list", "vault.use", "vault.passkey", "vault.otp", "vault.propose", "vault.admin"

func ComputerUseCapabilities() []Capability {
	return []Capability{CapNodeExec, CapNodeFile, CapDesktopTakeover, CapSecretRequest, CapCardSend, CapVaultList, CapVaultUse, CapVaultPasskey, CapVaultOTP, CapVaultPropose}
}

const ScopedTokenPrefix = "pbl_s_"

type Policy struct {
	Role                  string
	CoordinatorCanApprove bool
	SelfBotID             string
	TaskID                string
	ScopedToken           bool
}

func PolicyFromEnv(selfBotID string) Policy {
	tok, taskID := strings.TrimSpace(config.LookupEnv("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN")), strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", ""))
	return Policy{Role: strings.TrimSpace(config.LookupEnv("PEBBLE_MCP_ROLE", "BOT_HUB_MCP_ROLE")), CoordinatorCanApprove: config.LookupEnv("PEBBLE_COORDINATOR_CAN_APPROVE", "") == "1", SelfBotID: strings.TrimSpace(selfBotID), TaskID: taskID, ScopedToken: strings.HasPrefix(tok, ScopedTokenPrefix) || taskID != ""}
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
func (p Policy) AllowsCapability(cap Capability) bool { return p.Check(cap, string(cap)) == nil }
func (p Policy) Check(cap Capability, actionLabel string) error {
	label := strings.TrimSpace(actionLabel)
	zzSet(label == "", &label, string(cap))
	if p.IsComputerUse() {
		switch cap {
		case CapNodeExec, CapNodeFile, CapDesktopTakeover, CapSecretRequest, CapCardSend, CapVaultList, CapVaultUse, CapVaultPasskey, CapVaultOTP, CapVaultPropose:
			return nil
		default:
			return fmt.Errorf("%s cannot be called from inside a computer-use worker", label)
		}
	}
	if cap == CapDesktopTakeoverRevoke {
		role := strings.ToLower(strings.TrimSpace(p.Role))
		if strings.TrimSpace(p.TaskID) != "" || role == "watch_probe" {
			return fmt.Errorf("%s is restricted to the main bot coordinator and cannot be called from inside a %s", label, cmp.Or(role, "sub-task"))
		}
	}
	if cap == CapSettingsMutate && p.ScopedToken {
		return fmt.Errorf("%s cannot silently modify global or host settings from a bot token; propose changes via send_card(kind=\"settings\", ...) or `pebble settings propose` so the user can review and confirm", label)
	}
	if cap == CapTaskApprove && !p.CanApproveTasks() {
		return fmt.Errorf("%s requires coordinator approval permission (PEBBLE_COORDINATOR_CAN_APPROVE=1)", label)
	}
	return nil
}
