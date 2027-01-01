package node

import (
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (n NodeInfo) ToPeerCapability() execplane.PeerCapability {
	tier := protocol.EffectivePriorityTier(n.PriorityTier)
	weight, isClientOnly, wsCapable, harnesses := protocol.EffectivePriorityWeight(tier, n.PriorityWeight), tier == protocol.PeerPriorityClientOnly, n.Transport == "" || n.Transport == "ws" || n.Transport == "mesh" || strings.TrimSpace(n.MeshPeerID) != "", make([]execplane.HarnessCap, 0, len(n.Harnesses))
	for _, h := range n.Harnesses {
		harnesses = append(harnesses, execplane.HarnessCap{Kind: h.Kind, Label: h.Label, Installed: h.Installed, AuthStatus: h.AuthStatus, AuthDetail: h.AuthDetail})
	}
	workspaces := make([]execplane.WorkspaceCap, 0, len(n.Workspaces))
	for _, ws := range n.Workspaces {
		workspaces = append(workspaces, execplane.WorkspaceCap{ID: ws.ID, Name: ws.Name, Path: ws.Path, ProjectID: ws.ProjectID, IsGit: ws.IsGit, SyncEnabled: ws.IsSyncEnabled()})
	}
	activeTasks := n.ActiveTaskCount
	zzIf(len(n.ActiveTaskIDs) > activeTasks, func() { activeTasks = len(n.ActiveTaskIDs) })
	return execplane.PeerCapability{PeerID: n.ID, Name: n.Name, Version: strings.TrimSpace(n.Version), ProtocolVersion: n.ProtocolVersion, IsLocal: false, Online: n.Connected && !n.Reconnecting, PriorityTier: tier, PriorityWeight: weight, OnBattery: n.OnBattery, ActiveTasks: activeTasks, RTTMs: n.RTTMs, Harnesses: harnesses, Workspaces: workspaces, RestrictWorkspaces: n.RestrictWorkspaces, HasDesktop: slices.Contains(n.Permissions, PermDesktop), HasShell: !isClientOnly && slices.Contains(n.Permissions, PermExec), HasAgent: !isClientOnly && wsCapable && slices.Contains(n.Permissions, PermAgent), HasEmbedding: !isClientOnly && len(n.EmbeddingModels) > 0, EmbeddingModels: append([]string(nil), n.EmbeddingModels...), EmbeddingWarm: n.EmbeddingWarm, OS: strings.TrimSpace(n.OS), Arch: strings.TrimSpace(n.Arch), Permissions: append([]string{}, n.Permissions...), PermsKnown: true, MaxPermissionMode: strings.TrimSpace(n.MaxPermissionMode), Capabilities: append([]string(nil), n.Capabilities...)}
}

type RegistryBridge struct {
	reg *Registry
}

var _ execplane.RemoteNodeBridge = (*RegistryBridge)(nil)

func NewRegistryBridge(reg *Registry) *RegistryBridge { return &RegistryBridge{reg: reg} }
func NewRemoteExecutor(reg *Registry, nodeID string) *execplane.RemoteNodeExecutor {
	return execplane.NewRemoteNodeExecutor(nodeID, NewRegistryBridge(reg))
}
func (b *RegistryBridge) InspectPeer(_ context.Context, peerID string) (execplane.PeerCapability, bool) {
	if b == nil || b.reg == nil {
		return execplane.PeerCapability{}, false
	}
	info, ok := b.reg.Get(peerID)
	if !ok {
		return execplane.PeerCapability{}, false
	}
	return info.ToPeerCapability(), true
}
func (b *RegistryBridge) StartTurn(ctx context.Context, peerID string, req execplane.TurnRequest, cb execplane.RemoteTurnCallbacks) error {
	if b == nil || b.reg == nil {
		return fmt.Errorf("remote device %q is unavailable", peerID)
	}
	nodeCB := AgentTaskCallbacks{
		OnEvent: func(evt AgentEvent) {
			if cb.OnEvent == nil {
				return
			}
			var clampCopy *execplane.PermissionClampInfo
			if evt.PermissionClamp != nil {
				cp := *evt.PermissionClamp
				clampCopy = &cp
			}
			var planCopy *harness.PlanProgress
			if evt.Plan != nil {
				cp := *evt.Plan
				planCopy = &cp
			}
			cb.OnEvent(execplane.RemoteTurnEvent{TaskID: evt.TaskID, DispatchSeq: evt.DispatchSeq, Type: evt.Type, Chunk: evt.Chunk, ToolName: evt.ToolName, OpenTools: evt.OpenTools, ActiveTool: evt.ActiveTool, Plan: planCopy, Status: evt.Status, Text: evt.Text, SessionID: evt.SessionID, Tools: append([]string(nil), evt.Tools...), DurationMs: evt.DurationMs, Usage: evt.Usage, CheckpointRef: evt.CheckpointRef, Error: evt.Error, ErrorCode: evt.ErrorCode, ErrorPath: evt.ErrorPath, NoticeCode: evt.Code, NoticeDetails: evt.Details, PermissionClamp: clampCopy})
		},
		OnApproval: func(pCtx context.Context, pReq AgentApprovalRequest) (harness.PermissionResponse, error) {
			if cb.OnApproval == nil {
				return harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}, nil
			}
			return cb.OnApproval(pCtx, pReq.Request)
		},
		OnQuestion: func(qCtx context.Context, qReq AgentQuestionRequest) (harness.QuestionResponse, error) {
			if cb.OnQuestion == nil {
				return harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}, nil
			}
			return cb.OnQuestion(qCtx, qReq.Request)
		},
	}
	timeoutSec := req.TimeoutSec
	zzIf(timeoutSec <= 0, func() { timeoutSec = req.Bot.TimeoutSec })
	return b.reg.StartAgentTask(ctx, peerID, AgentStartRequest{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, BotID: req.Bot.ID, BotName: req.Bot.Name, Harness: req.Bot.Harness, Model: req.Bot.Model, Agent: req.Bot.Agent, PermissionMode: req.PermissionMode, WorkspaceSandbox: req.WorkspaceSandbox || req.Bot.WorkspaceSandbox, SessionID: req.SessionID, Workdir: req.Workdir, WorkspaceID: req.WorkspaceID, Isolation: req.Isolation, WorktreePath: req.WorktreePath, WorktreeBranch: req.WorktreeBranch, BaseRef: req.BaseRef, Prompt: req.Prompt, ContextSummary: req.ContextSummary, SystemPromptAppend: req.SystemPromptAppend, MCPHubURL: req.MCPHubURL, TimeoutSec: timeoutSec, ExtraEnv: req.ExtraEnv, UserEnv: req.UserEnv, SensitiveEnvKeys: append([]string(nil), req.SensitiveEnvKeys...), SetupCommand: strings.TrimSpace(req.SetupCommand)}, nodeCB)
}
func (b *RegistryBridge) SendTurn(ctx context.Context, peerID string, req execplane.TurnRequest) error {
	if b == nil || b.reg == nil {
		return fmt.Errorf("remote device %q is unavailable", peerID)
	}
	timeoutSec := req.TimeoutSec
	zzIf(timeoutSec <= 0, func() { timeoutSec = req.Bot.TimeoutSec })
	return b.reg.SendAgentTask(ctx, peerID, AgentSendRequest{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Prompt: req.Prompt, PermissionMode: req.PermissionMode, TimeoutSec: timeoutSec, ExtraEnv: req.ExtraEnv, UserEnv: req.UserEnv, SensitiveEnvKeys: append([]string(nil), req.SensitiveEnvKeys...)})
}
func (b *RegistryBridge) CancelTurn(ctx context.Context, peerID, taskID string, dispatchSeq int64, reason string) error {
	if b == nil || b.reg == nil {
		return nil
	}
	return b.reg.CancelAgentTaskWithDispatch(ctx, peerID, taskID, dispatchSeq, reason)
}
func (b *RegistryBridge) RunShell(ctx context.Context, peerID string, req execplane.ShellRequest) (*execplane.ShellResult, error) {
	if b == nil || b.reg == nil {
		return nil, fmt.Errorf("remote device %q is unavailable", peerID)
	}
	if strings.TrimSpace(req.Command) == "" {
		return &execplane.ShellResult{OK: false, ExitCode: 1, Error: "command is required"}, errors.New("command is required")
	}
	timeout := time.Duration(req.TimeoutSec) * time.Second
	zzIf(timeout <= 0, func() { timeout = 60 * time.Second })
	args := map[string]any{"command": req.Command}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		args["cwd"] = cwd
	}
	zzIf(len(req.Env) > 0, func() { args["env"] = req.Env })
	res, _, err := b.reg.Call(ctx, peerID, "exec", args, timeout)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return &execplane.ShellResult{OK: false, ExitCode: 1, Error: "empty remote shell response"}, errors.New("empty remote shell response")
	}
	return &execplane.ShellResult{OK: res.OK, ExitCode: res.ExitCode, Output: res.Output, Error: res.Error}, nil
}
