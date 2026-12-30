package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const maxLocalShellOutputBytes = 512 * 1024

type TurnRequest struct {
	TaskID                                                                                                                                                 string
	DispatchSeq                                                                                                                                            int64
	IsFollowUp                                                                                                                                             bool
	Bot                                                                                                                                                    config.BotConfig
	Prompt                                                                                                                                                 string
	Attachments                                                                                                                                            []harness.Attachment
	SessionID                                                                                                                                              string
	Ephemeral, NoPool, SkipWorkspaceWrites, WorkspaceSandbox                                                                                               bool
	ReadOnlyPaths                                                                                                                                          []string
	PermissionMode, ConfigWorkspace, Workdir, WorkspaceID, Isolation, WorktreePath, WorktreeBranch, BaseRef, ContextSummary, SystemPromptAppend, MCPHubURL string
	MCPCommand                                                                                                                                             []string
	MCPEnv, ExtraEnv, UserEnv                                                                                                                              map[string]string
	SensitiveEnvKeys                                                                                                                                       []string
	SetupCommand                                                                                                                                           string
	RedactSecrets                                                                                                                                          []string
	TimeoutSec                                                                                                                                             int
	ContextWindowTokens, AutoCompactThresholdPct                                                                                                           int
	OnText                                                                                                                                                 func(chunk string)
	OnThought                                                                                                                                              func(chunk string)
	OnToolUse                                                                                                                                              func(toolName string)
	OnToolState                                                                                                                                            func(openCount int, activeTool string)
	OnPlan                                                                                                                                                 func(plan harness.PlanProgress)
	OnUsage                                                                                                                                                func(usedTokens, windowTokens int)
	OnSteerConsumed                                                                                                                                        func()
	OnStatus                                                                                                                                               func(status string)
	OnHeartbeat                                                                                                                                            func()
	OnReconnectState                                                                                                                                       func(reconnecting bool, attempt int, err error)
	OnCheckpoint                                                                                                                                           func(checkpointRef string)
	OnNotice                                                                                                                                               func(code, message string, details map[string]any)
	OnRemoteCaps                                                                                                                                           func(caps []string)
	OnPermissionClamped                                                                                                                                    func(info PermissionClampInfo)
	OnQuestion                                                                                                                                             func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
	OnPermission                                                                                                                                           func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	SteerCh                                                                                                                                                <-chan harness.SteerRequest
}
type ShellRequest struct {
	Command        string            `json:"command"`
	Cwd            string            `json:"cwd,omitempty"`
	PermissionMode string            `json:"permissionMode,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	TimeoutSec     int               `json:"timeoutSec,omitempty"`
}
type ShellResult struct {
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exitCode"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}
type Executor interface {
	PeerID() string
	IsLocal() bool
	RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error)
	CancelTurn(ctx context.Context, taskID string, dispatchSeq int64, reason string) error
	RunShell(ctx context.Context, req ShellRequest) (*ShellResult, error)
	InspectCapabilities(ctx context.Context) (PeerCapability, error)
}
type LocalExecutorConfig struct {
	PeerID, Name string
	Harnesses    *harness.Registry
	InspectFn    func(ctx context.Context) PeerCapability
}
type localCancelEntry struct {
	dispatchSeq int64
	cancel      context.CancelFunc
}
type LocalExecutor struct {
	peerID, name string
	harnesses    *harness.Registry
	inspectFn    func(ctx context.Context) PeerCapability
	mu           sync.Mutex
	cancels      map[string]localCancelEntry
}

var _ Executor = (*LocalExecutor)(nil)

func NewLocalExecutor(cfg LocalExecutorConfig) *LocalExecutor {
	id := cmp.Or(strings.TrimSpace(cfg.PeerID), "local")
	name := cmp.Or(strings.TrimSpace(cfg.Name), id)
	return &LocalExecutor{peerID: id, name: name, harnesses: cfg.Harnesses, inspectFn: cfg.InspectFn, cancels: make(map[string]localCancelEntry)}
}
func (e *LocalExecutor) PeerID() string { return e.peerID }
func (e *LocalExecutor) IsLocal() bool  { return true }
func (e *LocalExecutor) RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error) {
	if e == nil || e.harnesses == nil {
		return nil, errors.New("local harness registry unavailable")
	}
	runner, err := e.harnesses.Get(strings.TrimSpace(req.Bot.Harness))
	if err != nil {
		return nil, err
	}
	turnCtx, cancel := context.WithCancel(ctx)
	if taskID := strings.TrimSpace(req.TaskID); taskID != "" {
		e.mu.Lock()
		e.cancels[taskID] = localCancelEntry{dispatchSeq: req.DispatchSeq, cancel: cancel}
		e.mu.Unlock()
		defer func() {
			e.mu.Lock()
			if cur, ok := e.cancels[taskID]; ok && cur.dispatchSeq == req.DispatchSeq {
				delete(e.cancels, taskID)
			}
			e.mu.Unlock()
			cancel()
		}()
	} else {
		defer cancel()
	}
	return harness.RunTurnWithRedaction(turnCtx, runner, harness.RunOptions{Bot: req.Bot, Prompt: req.Prompt, Attachments: req.Attachments, SessionID: req.SessionID, Ephemeral: req.Ephemeral, NoPool: req.NoPool, SkipWorkspaceWrites: req.SkipWorkspaceWrites, WorkspaceSandbox: req.WorkspaceSandbox || req.Bot.WorkspaceSandbox, ReadOnlyPaths: append([]string(nil), req.ReadOnlyPaths...), PermissionMode: req.PermissionMode, ConfigWorkspace: req.ConfigWorkspace, SystemPromptAppend: req.SystemPromptAppend, MCPCommand: req.MCPCommand, MCPEnv: req.MCPEnv, ExtraEnv: req.ExtraEnv, RedactSecrets: req.RedactSecrets, ContextWindowTokens: req.ContextWindowTokens, AutoCompactThresholdPct: req.AutoCompactThresholdPct, OnText: req.OnText, OnThought: req.OnThought, OnToolUse: req.OnToolUse, OnToolState: req.OnToolState, OnPlan: req.OnPlan, OnUsage: req.OnUsage, OnSteerConsumed: req.OnSteerConsumed, OnQuestion: req.OnQuestion, OnPermission: req.OnPermission, SteerCh: req.SteerCh})
}
func (e *LocalExecutor) CancelTurn(_ context.Context, taskID string, dispatchSeq int64, _ string) error {
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil
	}
	e.mu.Lock()
	cur, ok := e.cancels[taskID]
	if ok && dispatchSeq > 0 && cur.dispatchSeq > 0 && cur.dispatchSeq != dispatchSeq {
		e.mu.Unlock()
		return nil
	}
	if ok {
		delete(e.cancels, taskID)
	}
	e.mu.Unlock()
	if ok && cur.cancel != nil {
		cur.cancel()
	}
	return nil
}
func (e *LocalExecutor) RunShell(ctx context.Context, req ShellRequest) (*ShellResult, error) {
	cmdText := strings.TrimSpace(req.Command)
	if cmdText == "" {
		return &ShellResult{OK: false, ExitCode: 1, Error: "command is required"}, errors.New("command is required")
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if req.TimeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
		defer cancel()
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(runCtx, "powershell", "-NoProfile", "-NonInteractive", "-Command", cmdText)
		procutil.HideWindowNoConsole(cmd)
	} else {
		cmd = exec.CommandContext(runCtx, "/bin/sh", "-c", cmdText)
	}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		info, statErr := os.Stat(cwd)
		if statErr != nil {
			err := fmt.Errorf("working directory %q is not accessible: %w", cwd, statErr)
			return &ShellResult{OK: false, ExitCode: 1, Error: err.Error()}, err
		}
		if !info.IsDir() {
			err := fmt.Errorf("working directory %q is not a directory", cwd)
			return &ShellResult{OK: false, ExitCode: 1, Error: err.Error()}, err
		}
		cmd.Dir = cwd
	}
	if len(req.Env) > 0 {
		env := append([]string(nil), os.Environ()...)
		for k, v := range req.Env {
			if k != "" {
				env = append(env, k+"="+v)
			}
		}
		cmd.Env = env
	}
	buf := &cappedBuffer{limit: maxLocalShellOutputBytes}
	cmd.Stdout, cmd.Stderr = buf, buf
	err, out := cmd.Run(), buf.String()
	if buf.truncated {
		out += "\n[output truncated at 512KB]"
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return &ShellResult{OK: true, ExitCode: ee.ExitCode(), Output: out}, nil
		}
		return &ShellResult{OK: false, ExitCode: 1, Output: out, Error: err.Error()}, err
	}
	return &ShellResult{OK: true, ExitCode: 0, Output: out}, nil
}
func (e *LocalExecutor) InspectCapabilities(ctx context.Context) (PeerCapability, error) {
	e.mu.Lock()
	activeCount := len(e.cancels)
	e.mu.Unlock()
	if e.inspectFn != nil {
		cap := e.inspectFn(ctx)
		if strings.TrimSpace(cap.PeerID) == "" {
			cap.PeerID = e.peerID
		}
		if strings.TrimSpace(cap.Name) == "" {
			cap.Name = e.name
		}
		cap.IsLocal, cap.Online, cap.RTTMs = true, true, 0
		zzSet(activeCount > cap.ActiveTasks, &cap.ActiveTasks, activeCount)
		return cap, nil
	}
	var harnesses []HarnessCap
	if e.harnesses != nil {
		for _, r := range e.harnesses.All() {
			harnesses = append(harnesses, HarnessCap{Kind: r.Kind(), Label: r.Label(), Installed: true, AuthStatus: "ready"})
		}
	}
	return PeerCapability{PeerID: e.peerID, Name: e.name, IsLocal: true, Online: true, PriorityTier: PriorityStandard, PriorityWeight: DefaultWeightStandard, ActiveTasks: activeCount, RTTMs: 0, Harnesses: harnesses, HasAgent: e.harnesses != nil, HasShell: true}, nil
}

type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rem := b.limit - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
			b.truncated = true
		} else {
			_, _ = b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}
func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const RemoteEventChunk, RemoteEventThought, RemoteEventPlan, RemoteEventToolUse, RemoteEventToolState, RemoteEventUsage, RemoteEventStatus, RemoteEventDone, RemoteEventError, RemoteEventNotice, RemoteEventPermissionClamped = "chunk", "thought", "plan", "tool_use", "tool_state", "usage", "status", "done", "error", "notice", "permission_clamped"

type RemoteTurnEvent struct {
	TaskID                                         string
	DispatchSeq                                    int64
	Type, Chunk, ToolName, Status, Text, SessionID string
	OpenTools                                      int
	ActiveTool                                     string
	Plan                                           *harness.PlanProgress
	Tools                                          []string
	DurationMs                                     int64
	Usage                                          *harness.Usage
	CheckpointRef, Error, ErrorCode, ErrorPath     string
	NoticeCode                                     string
	NoticeDetails                                  map[string]any
	PermissionClamp                                *PermissionClampInfo
}
type RemoteTurnCallbacks struct {
	OnEvent    func(RemoteTurnEvent)
	OnApproval func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	OnQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
}
type RemoteNodeBridge interface {
	InspectPeer(ctx context.Context, peerID string) (PeerCapability, bool)
	StartTurn(ctx context.Context, peerID string, req TurnRequest, cb RemoteTurnCallbacks) error
	SendTurn(ctx context.Context, peerID string, req TurnRequest) error
	CancelTurn(ctx context.Context, peerID, taskID string, dispatchSeq int64, reason string) error
	RunShell(ctx context.Context, peerID string, req ShellRequest) (*ShellResult, error)
}
type remoteTurnStream struct {
	mu           sync.Mutex
	dispatchSeq  int64
	sawStart     bool
	queue        []RemoteTurnEvent
	notifyCh     chan struct{}
	onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	onQuestion   func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
}

func newRemoteTurnStream(dispatchSeq int64, onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error), onQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)) *remoteTurnStream {
	return &remoteTurnStream{dispatchSeq: dispatchSeq, notifyCh: make(chan struct{}, 1), onPermission: onPermission, onQuestion: onQuestion}
}
func (s *remoteTurnStream) push(evt RemoteTurnEvent) {
	s.mu.Lock()
	if s.dispatchSeq > 0 && evt.DispatchSeq > 0 && evt.DispatchSeq != s.dispatchSeq {
		s.mu.Unlock()
		return
	}
	if evt.Type == RemoteEventStatus || evt.Type == RemoteEventChunk || evt.Type == RemoteEventThought || evt.Type == RemoteEventPlan || evt.Type == RemoteEventToolUse || evt.Type == RemoteEventToolState || evt.Type == RemoteEventDone {
		s.sawStart = true
	}
	s.queue = append(s.queue, evt)
	s.mu.Unlock()
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}
func (s *remoteTurnStream) popAll() []RemoteTurnEvent {
	s.mu.Lock()
	if len(s.queue) == 0 {
		s.mu.Unlock()
		return nil
	}
	out := s.queue
	s.queue = nil
	s.mu.Unlock()
	return out
}
func (s *remoteTurnStream) hasStarted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sawStart
}

type RemoteNodeExecutor struct {
	peerID  string
	bridge  RemoteNodeBridge
	mu      sync.RWMutex
	streams map[string]*remoteTurnStream
	started map[string]bool
}

var _ Executor = (*RemoteNodeExecutor)(nil)

func NewRemoteNodeExecutor(peerID string, bridge RemoteNodeBridge) *RemoteNodeExecutor {
	return &RemoteNodeExecutor{peerID: strings.TrimSpace(peerID), bridge: bridge, streams: make(map[string]*remoteTurnStream), started: make(map[string]bool)}
}
func (e *RemoteNodeExecutor) PeerID() string { return e.peerID }
func (e *RemoteNodeExecutor) IsLocal() bool  { return false }
func (e *RemoteNodeExecutor) InspectCapabilities(ctx context.Context) (PeerCapability, error) {
	if e == nil || e.bridge == nil {
		return PeerCapability{PeerID: e.peerID, Online: false}, fmt.Errorf("remote device %q is unavailable", e.peerID)
	}
	cap, ok := e.bridge.InspectPeer(ctx, e.peerID)
	if !ok {
		return PeerCapability{PeerID: e.peerID, Online: false}, fmt.Errorf("remote device %q not found", e.peerID)
	}
	return cap, nil
}
func (e *RemoteNodeExecutor) PushExternalEvent(taskID string, evt RemoteTurnEvent) {
	e.mu.RLock()
	s := e.streams[strings.TrimSpace(taskID)]
	e.mu.RUnlock()
	if s != nil {
		s.push(evt)
	}
}
func (e *RemoteNodeExecutor) EvictTask(taskID string) {
	tid := strings.TrimSpace(taskID)
	e.mu.Lock()
	delete(e.started, tid)
	e.mu.Unlock()
}
func (e *RemoteNodeExecutor) HasStartedTask(taskID string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.started[strings.TrimSpace(taskID)]
}
func normalizeRemoteError(errMsg string) string {
	msg := strings.TrimSpace(errMsg)
	if lower := strings.ToLower(msg); strings.Contains(lower, "remote device node disconnected") || strings.Contains(lower, "remote device node offline") || strings.Contains(lower, "remote device offline") {
		return "remote device offline"
	}
	return cmp.Or(msg, "remote task failed")
}
func isUnknownRemoteTaskError(msg string) bool {
	lower := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(lower, "unknown remote agent task") || strings.Contains(lower, "unknown remote task")
}
func (e *RemoteNodeExecutor) RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error) {
	if e == nil || e.bridge == nil {
		return nil, fmt.Errorf("remote device %q is unavailable", e.peerID)
	}
	taskID, stream := strings.TrimSpace(req.TaskID), newRemoteTurnStream(req.DispatchSeq, req.OnPermission, req.OnQuestion)
	e.mu.Lock()
	wasStarted := e.started[taskID]
	e.streams[taskID] = stream
	e.mu.Unlock()
	failed := false
	defer func() {
		e.mu.Lock()
		if e.streams[taskID] == stream {
			delete(e.streams, taskID)
		}
		if failed {
			delete(e.started, taskID)
		} else if stream.hasStarted() {
			e.started[taskID] = true
		}
		e.mu.Unlock()
	}()
	callbacks := RemoteTurnCallbacks{
		OnEvent: func(evt RemoteTurnEvent) { e.PushExternalEvent(taskID, evt) },
		OnApproval: func(pCtx context.Context, pReq harness.PermissionRequest) (harness.PermissionResponse, error) {
			e.mu.RLock()
			cur := e.streams[taskID]
			e.mu.RUnlock()
			if cur != nil && cur.onPermission != nil {
				return cur.onPermission(pCtx, pReq)
			}
			return harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}, nil
		},
		OnQuestion: func(qCtx context.Context, qReq harness.QuestionRequest) (harness.QuestionResponse, error) {
			e.mu.RLock()
			cur := e.streams[taskID]
			e.mu.RUnlock()
			if cur != nil && cur.onQuestion != nil {
				return cur.onQuestion(qCtx, qReq)
			}
			return harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}, nil
		},
	}
	var dispatchErr error
	usedSendTurn := false
	retriedAfterUnknown := false
	if req.IsFollowUp && wasStarted {
		usedSendTurn = true
		if dispatchErr = e.bridge.SendTurn(ctx, e.peerID, req); dispatchErr != nil && isUnknownRemoteTaskError(dispatchErr.Error()) {
			usedSendTurn = false
			retriedAfterUnknown = true
			e.EvictTask(taskID)
			startReq := req
			startReq.IsFollowUp = false
			dispatchErr = e.bridge.StartTurn(ctx, e.peerID, startReq, callbacks)
		}
	} else {
		dispatchErr = e.bridge.StartTurn(ctx, e.peerID, req, callbacks)
	}
	if dispatchErr != nil {
		return nil, dispatchErr
	}
	var chunkBuf strings.Builder
	var tools []string
	buildPartial := func() *harness.TurnResult {
		return &harness.TurnResult{BotID: req.Bot.ID, SessionID: req.SessionID, Text: strings.TrimSpace(chunkBuf.String()), Tools: append([]string(nil), tools...)}
	}
	for {
		for _, evt := range stream.popAll() {
			if req.DispatchSeq > 0 && evt.DispatchSeq > 0 && evt.DispatchSeq != req.DispatchSeq {
				continue
			}
			switch evt.Type {
			case RemoteEventChunk:
				if evt.Chunk != "" {
					chunkBuf.WriteString(evt.Chunk)
				}
				if req.OnText != nil {
					req.OnText(evt.Chunk)
				}
			case RemoteEventThought:
				if evt.Chunk != "" && req.OnThought != nil {
					req.OnThought(evt.Chunk)
				}
			case RemoteEventPlan:
				if evt.Plan != nil && req.OnPlan != nil {
					req.OnPlan(*evt.Plan)
				}
			case RemoteEventToolUse:
				if evt.ToolName != "" {
					tools = append(tools, evt.ToolName)
				}
				if req.OnToolUse != nil {
					req.OnToolUse(evt.ToolName)
				}
			case RemoteEventToolState:
				if req.OnToolState != nil {
					req.OnToolState(evt.OpenTools, evt.ActiveTool)
				}
			case RemoteEventUsage:
				if req.OnUsage != nil && evt.Usage != nil {
					if used := evt.Usage.ContextTokens(); used > 0 {
						req.OnUsage(used, evt.Usage.ContextWindowTokens)
					}
				}
			case RemoteEventStatus:
				if req.OnStatus != nil {
					req.OnStatus(evt.Status)
				}
			case RemoteEventNotice:
				if req.OnNotice != nil {
					req.OnNotice(evt.NoticeCode, evt.Text, evt.NoticeDetails)
				}
			case RemoteEventPermissionClamped:
				if evt.PermissionClamp != nil && req.OnPermissionClamped != nil {
					info := *evt.PermissionClamp
					if strings.TrimSpace(info.DeviceID) == "" {
						info.DeviceID = e.peerID
					}
					if strings.TrimSpace(info.Reason) == "" {
						info.Reason = PermissionClampReasonDeviceCeiling
					}
					req.OnPermissionClamped(info)
				}
			case RemoteEventDone:
				if ckpt := strings.TrimSpace(evt.CheckpointRef); ckpt != "" && req.OnCheckpoint != nil {
					req.OnCheckpoint(ckpt)
				}
				text := evt.Text
				if strings.TrimSpace(text) == "" {
					text = strings.TrimSpace(chunkBuf.String())
				}
				finalTools := append([]string(nil), tools...)
				if len(evt.Tools) > 0 {
					finalTools = append([]string(nil), evt.Tools...)
				}
				var usage harness.Usage
				if evt.Usage != nil {
					usage = *evt.Usage
				}
				return &harness.TurnResult{BotID: req.Bot.ID, SessionID: evt.SessionID, Text: text, Tools: finalTools, DurationMs: evt.DurationMs, Usage: usage}, nil
			case RemoteEventError:
				if usedSendTurn && !retriedAfterUnknown && isUnknownRemoteTaskError(evt.Error) {
					usedSendTurn = false
					retriedAfterUnknown = true
					e.EvictTask(taskID)
					chunkBuf.Reset()
					tools = nil
					startReq := req
					startReq.IsFollowUp = false
					if startErr := e.bridge.StartTurn(ctx, e.peerID, startReq, callbacks); startErr != nil {
						failed = true
						return buildPartial(), startErr
					}
					continue
				}
				if ckpt := strings.TrimSpace(evt.CheckpointRef); ckpt != "" && req.OnCheckpoint != nil {
					req.OnCheckpoint(ckpt)
				}
				failed = true
				msg := normalizeRemoteError(evt.Error)
				if strings.TrimSpace(evt.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
					return buildPartial(), &protocol.WorkspaceNotAuthorizedError{Path: strings.TrimSpace(evt.ErrorPath), Message: msg}
				}
				return buildPartial(), errors.New(msg)
			}
		}
		select {
		case <-stream.notifyCh:
		case <-ctx.Done():
			failed = true
			cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = e.bridge.CancelTurn(cctx, e.peerID, taskID, req.DispatchSeq, "task cancelled")
			cancel()
			return buildPartial(), ctx.Err()
		}
	}
}
func (e *RemoteNodeExecutor) CancelTurn(ctx context.Context, taskID string, dispatchSeq int64, reason string) error {
	if e == nil || e.bridge == nil {
		return nil
	}
	return e.bridge.CancelTurn(ctx, e.peerID, taskID, dispatchSeq, reason)
}
func (e *RemoteNodeExecutor) RunShell(ctx context.Context, req ShellRequest) (*ShellResult, error) {
	if e == nil || e.bridge == nil {
		return nil, fmt.Errorf("remote device %q is unavailable", e.peerID)
	}
	return e.bridge.RunShell(ctx, e.peerID, req)
}

type Registry struct {
	mu        sync.RWMutex
	local     Executor
	remotes   map[string]Executor
	dynamicFn func(ctx context.Context) []Executor
	router    *Router
}

func NewRegistry(local Executor, router *Router) *Registry {
	if router == nil {
		router = NewRouter()
	}
	return &Registry{local: local, remotes: make(map[string]Executor), router: router}
}
func (r *Registry) Router() *Router {
	if r == nil || r.router == nil {
		return NewRouter()
	}
	return r.router
}
func (r *Registry) SetDynamicRemoteProvider(fn func(ctx context.Context) []Executor) {
	r.mu.Lock()
	r.dynamicFn = fn
	r.mu.Unlock()
}
func (r *Registry) Local() Executor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.local
}
func (r *Registry) Register(exec Executor) {
	if exec == nil {
		return
	}
	id := strings.TrimSpace(exec.PeerID())
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if exec.IsLocal() {
		r.local = exec
		return
	}
	if r.remotes == nil {
		r.remotes = make(map[string]Executor)
	}
	r.remotes[id] = exec
}
func (r *Registry) Unregister(peerID string) {
	id := strings.TrimSpace(peerID)
	if id == "" {
		return
	}
	r.mu.Lock()
	delete(r.remotes, id)
	r.mu.Unlock()
}
func (r *Registry) Get(peerID string) (Executor, bool) {
	id := strings.TrimSpace(peerID)
	r.mu.RLock()
	if local := r.local; id == "" || strings.EqualFold(id, "local") || (local != nil && local.PeerID() == id) {
		r.mu.RUnlock()
		return local, local != nil
	}
	if ex, ok := r.remotes[id]; ok {
		r.mu.RUnlock()
		return ex, true
	}
	dyn := r.dynamicFn
	r.mu.RUnlock()
	if dyn != nil {
		for _, ex := range dyn(context.Background()) {
			if ex != nil && strings.TrimSpace(ex.PeerID()) == id {
				return ex, true
			}
		}
	}
	return nil, false
}
func (r *Registry) InspectAll(ctx context.Context) []PeerCapability {
	r.mu.RLock()
	local, staticRemotes := r.local, make([]Executor, 0, len(r.remotes))
	for _, ex := range r.remotes {
		staticRemotes = append(staticRemotes, ex)
	}
	dyn := r.dynamicFn
	r.mu.RUnlock()
	seen := make(map[string]bool)
	var out []PeerCapability
	if local != nil {
		if cap, err := local.InspectCapabilities(ctx); err == nil {
			out, seen[cap.PeerID] = append(out, cap), true
		}
	}
	appendRemote := func(ex Executor) {
		if ex == nil {
			return
		}
		pid := strings.TrimSpace(ex.PeerID())
		if pid == "" || seen[pid] {
			return
		}
		seen[pid] = true
		cap, _ := ex.InspectCapabilities(ctx)
		zzSet(strings.TrimSpace(cap.PeerID) == "", &cap.PeerID, pid)
		out = append(out, cap)
	}
	for _, ex := range staticRemotes {
		appendRemote(ex)
	}
	if dyn != nil {
		for _, ex := range dyn(ctx) {
			appendRemote(ex)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsLocal != out[j].IsLocal {
			return out[i].IsLocal
		}
		return out[i].PeerID < out[j].PeerID
	})
	return out
}
func (r *Registry) DecidePlacement(ctx context.Context, req PlacementRequest) (PlacementDecision, error) {
	peers := r.InspectAll(ctx)
	return r.Router().DecidePlacement(peers, req)
}
