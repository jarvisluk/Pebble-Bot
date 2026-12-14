package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
)

const (
	wsReadLimitBytes              = 16 << 20
	wsHelloTimeout                = 10 * time.Second
	wsWriteTimeout                = 5 * time.Second
	wsKeepalivePeriod             = 20 * time.Second
	maxPendingPromptFramesPerNode = 64
	pendingPromptGraceBuffer      = 15 * time.Second
)

var wsMaxConcurrentPrompts = 16

const (
	FrameHello             = "hello"
	FramePing              = "ping"
	FramePong              = "pong"
	FrameRPCResult         = "rpc_result"
	FrameAgentEvent        = "agent_event"
	FrameAgentApprovalReq  = "agent_approval_req"
	FrameAgentQuestionReq  = "agent_question_req"
	FrameProjectSyncPushed = "project_sync_pushed"
	FrameUpdateStatus      = "update_status"
	FrameDiagLog           = "diag_log"

	FrameHelloAck          = "hello_ack"
	FrameRPCCall           = "rpc_call"
	FrameAgentStart        = "agent_start"
	FrameAgentSend         = "agent_send"
	FrameAgentCancel       = "agent_cancel"
	FrameAgentApprovalResp = "agent_approval_resp"
	FrameAgentQuestionResp = "agent_question_resp"
	FrameProjectSyncNotify = "project_sync_notify"
	FrameUpdateAvailable   = "update_available"
	FrameDesktopVideoOpen  = "desktop_video_open"
	FrameDesktopInput      = "desktop_input"
)

type WSFrame struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type NodeUpdateOffer struct {
	Version             string `json:"version"`
	Commit              string `json:"commit,omitempty"`
	OS                  string `json:"os,omitempty"`
	Arch                string `json:"arch,omitempty"`
	InstallKind         string `json:"installKind,omitempty"`
	MinNodeVersion      string `json:"minNodeVersion,omitempty"`
	SelfBundleAvailable bool   `json:"selfBundleAvailable,omitempty"`
}

type NodeUpdateStatusPayload struct {
	State         string `json:"state"`
	TargetVersion string `json:"targetVersion,omitempty"`
	Progress      int    `json:"progress,omitempty"`
	Error         string `json:"error,omitempty"`
	ErrorCode     string `json:"errorCode,omitempty"`
}

type DiagLogPayload struct {
	Entries []diaglog.Entry `json:"entries"`
}

func (r *Registry) SetDiagLogHandler(fn func(nodeID, nodeName string, entries []diaglog.Entry)) {
	r.mu.Lock()
	r.diagLogFn = fn
	r.mu.Unlock()
}

func (r *Registry) emitNodeDiagLog(nodeID, nodeName string, entries []diaglog.Entry) {
	if len(entries) == 0 {
		return
	}
	r.mu.Lock()
	fn := r.diagLogFn
	r.mu.Unlock()
	if fn != nil {
		fn(nodeID, nodeName, entries)
	}
}

type WSHelloPayload struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name,omitempty"`
	OS                  string            `json:"os,omitempty"`
	Arch                string            `json:"arch,omitempty"`
	Hostname            string            `json:"hostname,omitempty"`
	HomeDir             string            `json:"homeDir,omitempty"`
	PriorityTier        string            `json:"priorityTier,omitempty"`
	PriorityWeight      int               `json:"priorityWeight,omitempty"`
	ActiveTaskCount     int               `json:"activeTaskCount,omitempty"`
	OnBattery           bool              `json:"onBattery,omitempty"`
	Permissions         []string          `json:"permissions,omitempty"`
	ProtocolVersion     int               `json:"protocolVersion,omitempty"`
	Capabilities        []string          `json:"capabilities,omitempty"`
	Version             string            `json:"version,omitempty"`
	InstallKind         string            `json:"installKind,omitempty"`
	SelfUpdateSupported bool              `json:"selfUpdateSupported,omitempty"`
	UpdateState         string            `json:"updateState,omitempty"`
	Harnesses           []NodeHarnessInfo `json:"harnesses,omitempty"`
	HarnessesProbed     bool              `json:"harnessesProbed,omitempty"`
	Workspaces          []NodeWorkspace   `json:"workspaces,omitempty"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
	ActiveTaskIDs       []string          `json:"activeTaskIds,omitempty"`
	MeshPeerID          string            `json:"meshPeerId,omitempty"`
	MeshListenAddrs     []string          `json:"meshListenAddrs,omitempty"`
	EmbeddingModels     []string          `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool              `json:"embeddingWarm,omitempty"`
}

type WSHelloAckPayload struct {
	OK              bool             `json:"ok"`
	NodeID          string           `json:"nodeId,omitempty"`
	ProtocolVersion int              `json:"protocolVersion"`
	Version         string           `json:"version,omitempty"`
	MinNodeVersion  string           `json:"minNodeVersion,omitempty"`
	CompatStatus    string           `json:"compatStatus,omitempty"`
	RequiredVersion string           `json:"requiredVersion,omitempty"`
	UpdateOffer     *NodeUpdateOffer `json:"updateOffer,omitempty"`
	Capabilities    []string         `json:"capabilities,omitempty"`
	GracePeriodSec  int              `json:"gracePeriodSec,omitempty"`
	Error           string           `json:"error,omitempty"`
}

type WSPingPayload struct {
	Timestamp       int64             `json:"ts,omitempty"`
	PriorityTier    string            `json:"priorityTier,omitempty"`
	PriorityWeight  int               `json:"priorityWeight,omitempty"`
	ActiveTaskCount *int              `json:"activeTaskCount,omitempty"`
	OnBattery       *bool             `json:"onBattery,omitempty"`
	Harnesses       []NodeHarnessInfo `json:"harnesses,omitempty"`
	HarnessesProbed *bool             `json:"harnessesProbed,omitempty"`
	EmbeddingModels []string          `json:"embeddingModels,omitempty"`
	EmbeddingWarm   *bool             `json:"embeddingWarm,omitempty"`
}

type ProjectSyncNotifyPayload struct {
	ProjectID       string   `json:"projectId"`
	SourceNodeID    string   `json:"sourceNodeId,omitempty"`
	Source          string   `json:"source,omitempty"`
	RefNamespace    string   `json:"refNamespace,omitempty"`
	RelayMode       string   `json:"relayMode,omitempty"`
	RelayURL        string   `json:"relayUrl,omitempty"`
	CredEnvVar      string   `json:"credEnvVar,omitempty"`
	AutoPush        *bool    `json:"autoPush,omitempty"`
	AutoFetch       *bool    `json:"autoFetch,omitempty"`
	IntervalSec     int      `json:"intervalSec,omitempty"`
	ShadowWIP       *bool    `json:"shadowWip,omitempty"`
	AutoFastForward string   `json:"autoFastForward,omitempty"`
	ExpectedRoot    string   `json:"expectedRoot,omitempty"`
	UpdatedRefs     []string `json:"updatedRefs,omitempty"`
	Timestamp       int64    `json:"ts,omitempty"`
}

type ProjectSyncPushedPayload struct {
	ProjectID   string   `json:"projectId"`
	NodeID      string   `json:"nodeId,omitempty"`
	WorkspaceID string   `json:"workspaceId,omitempty"`
	RefsDigest  string   `json:"refsDigest,omitempty"`
	PushedRefs  []string `json:"pushedRefs,omitempty"`
	WIPRef      string   `json:"wipRef,omitempty"`
	RootCommit  string   `json:"rootCommit,omitempty"`
	Timestamp   int64    `json:"ts,omitempty"`
}

type AgentContextFile struct {
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
}

type AgentStartRequest struct {
	TaskID             string             `json:"taskId"`
	DispatchSeq        int64              `json:"dispatchSeq,omitempty"`
	BotID              string             `json:"botId"`
	BotName            string             `json:"botName,omitempty"`
	Harness            string             `json:"harness,omitempty"`
	Model              string             `json:"model,omitempty"`
	Agent              string             `json:"agent,omitempty"`
	PermissionMode     string             `json:"permissionMode,omitempty"`
	WorkspaceSandbox   bool               `json:"workspaceSandbox,omitempty"`
	SessionID          string             `json:"sessionId,omitempty"`
	Workdir            string             `json:"workdir,omitempty"`
	WorkspaceID        string             `json:"workspaceId,omitempty"`
	Isolation          string             `json:"isolation,omitempty"`
	WorktreePath       string             `json:"worktreePath,omitempty"`
	WorktreeBranch     string             `json:"worktreeBranch,omitempty"`
	BaseRef            string             `json:"baseRef,omitempty"`
	Prompt             string             `json:"prompt"`
	ContextSummary     string             `json:"contextSummary,omitempty"`
	SystemPromptAppend string             `json:"systemPromptAppend,omitempty"`
	ContextFiles       []AgentContextFile `json:"contextFiles,omitempty"`
	MCPHubURL          string             `json:"mcpHubUrl,omitempty"`
	TunnelProxy        string             `json:"tunnelProxy,omitempty"`
	TimeoutSec         int                `json:"timeoutSec,omitempty"`
	ExtraEnv           map[string]string  `json:"extraEnv,omitempty"`
}

type AgentSendRequest struct {
	TaskID         string            `json:"taskId"`
	DispatchSeq    int64             `json:"dispatchSeq,omitempty"`
	Prompt         string            `json:"prompt"`
	PermissionMode string            `json:"permissionMode,omitempty"`
	TimeoutSec     int               `json:"timeoutSec,omitempty"`
	ExtraEnv       map[string]string `json:"extraEnv,omitempty"`
}

type AgentCancelRequest struct {
	TaskID      string `json:"taskId"`
	DispatchSeq int64  `json:"dispatchSeq,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

const (
	AgentEventChunk   = "chunk"
	AgentEventToolUse = "tool_use"
	AgentEventStatus  = "status"
	AgentEventDone    = "done"
	AgentEventError   = "error"
)

type AgentEvent struct {
	TaskID      string         `json:"taskId"`
	DispatchSeq int64          `json:"dispatchSeq,omitempty"`
	Type        string         `json:"type"`
	Chunk       string         `json:"chunk,omitempty"`
	ToolName    string         `json:"toolName,omitempty"`
	Status      string         `json:"status,omitempty"`
	Text        string         `json:"text,omitempty"`
	SessionID   string         `json:"sessionId,omitempty"`
	Tools       []string       `json:"tools,omitempty"`
	DurationMs    int64          `json:"durationMs,omitempty"`
	Usage         *harness.Usage `json:"usage,omitempty"`
	CheckpointRef string         `json:"checkpointRef,omitempty"`
	Error         string         `json:"error,omitempty"`
}

type AgentApprovalRequest struct {
	RequestID string                    `json:"requestId"`
	TaskID    string                    `json:"taskId"`
	BotID     string                    `json:"botId,omitempty"`
	Request   harness.PermissionRequest `json:"request"`
}

type AgentApprovalResponse struct {
	RequestID string                     `json:"requestId"`
	TaskID    string                     `json:"taskId"`
	Response  harness.PermissionResponse `json:"response"`
	Error     string                     `json:"error,omitempty"`
}

type AgentQuestionRequest struct {
	RequestID string                  `json:"requestId"`
	TaskID    string                  `json:"taskId"`
	BotID     string                  `json:"botId,omitempty"`
	Request   harness.QuestionRequest `json:"request"`
}

type AgentQuestionResponse struct {
	RequestID string                   `json:"requestId"`
	TaskID    string                   `json:"taskId"`
	Response  harness.QuestionResponse `json:"response"`
	Error     string                   `json:"error,omitempty"`
}

type wsConn struct {
	conn      *websocket.Conn
	writeMu   sync.Mutex
	readyCh   chan struct{}
	readyOnce sync.Once
}

func newWSConn(c *websocket.Conn) *wsConn {
	c.SetReadLimit(wsReadLimitBytes)
	return &wsConn{conn: c}
}

func newServerWSConn(c *websocket.Conn) *wsConn {
	c.SetReadLimit(wsReadLimitBytes)
	return &wsConn{conn: c, readyCh: make(chan struct{})}
}

func (w *wsConn) markReady() {
	if w.readyCh != nil {
		w.readyOnce.Do(func() { close(w.readyCh) })
	}
}

func encodeWSFrame(frameType string, payload any) (WSFrame, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return WSFrame{}, err
		}
		raw = b
	}
	return WSFrame{Type: frameType, Payload: raw}, nil
}

func (w *wsConn) writeRawFrameImmediate(ctx context.Context, frame WSFrame) error {
	b, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	return w.conn.Write(wctx, websocket.MessageText, b)
}

func (w *wsConn) writeFrameImmediate(ctx context.Context, frameType string, payload any) error {
	frame, err := encodeWSFrame(frameType, payload)
	if err != nil {
		return err
	}
	return w.writeRawFrameImmediate(ctx, frame)
}

func (w *wsConn) writeRawFrame(ctx context.Context, frame WSFrame) error {
	if w.readyCh != nil {
		select {
		case <-w.readyCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return w.writeRawFrameImmediate(ctx, frame)
}

func (w *wsConn) writeFrame(ctx context.Context, frameType string, payload any) error {
	frame, err := encodeWSFrame(frameType, payload)
	if err != nil {
		return err
	}
	return w.writeRawFrame(ctx, frame)
}

func (w *wsConn) readFrame(ctx context.Context) (WSFrame, error) {
	_, data, err := w.conn.Read(ctx)
	if err != nil {
		return WSFrame{}, err
	}
	var frame WSFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		return WSFrame{}, fmt.Errorf("invalid ws frame: %w", err)
	}
	return frame, nil
}

func (w *wsConn) closeNormal(reason string) {
	_ = w.conn.Close(websocket.StatusNormalClosure, reason)
}

func (r *Registry) ServeWS(ctx context.Context, rawConn *websocket.Conn) {
	r.ServeWSWithAuth(ctx, rawConn, NodeAuth{})
}

type pendingPromptFrame struct {
	taskID    string
	frame     WSFrame
	expiresAt time.Time
}

var registryPendingPromptStore = struct {
	mu    sync.Mutex
	byReg map[*Registry]map[string][]pendingPromptFrame
}{
	byReg: make(map[*Registry]map[string][]pendingPromptFrame),
}

func (r *Registry) retainPendingPromptFrameLocked(nodeID, taskID string, frame WSFrame, grace time.Duration) {
	ttl := grace + pendingPromptGraceBuffer
	if grace <= 0 {
		ttl = defaultDisconnectGracePeriod + pendingPromptGraceBuffer
	}
	now := time.Now()
	exp := now.Add(ttl)

	registryPendingPromptStore.mu.Lock()
	byNode := registryPendingPromptStore.byReg[r]
	if byNode == nil {
		byNode = make(map[string][]pendingPromptFrame)
		registryPendingPromptStore.byReg[r] = byNode
	}
	existing := byNode[nodeID]
	kept := existing[:0]
	for _, pf := range existing {
		if now.Before(pf.expiresAt) {
			kept = append(kept, pf)
		}
	}
	kept = append(kept, pendingPromptFrame{
		taskID:    taskID,
		frame:     frame,
		expiresAt: exp,
	})
	if len(kept) > maxPendingPromptFramesPerNode {
		kept = append([]pendingPromptFrame(nil), kept[len(kept)-maxPendingPromptFramesPerNode:]...)
	}
	byNode[nodeID] = kept
	registryPendingPromptStore.mu.Unlock()

	time.AfterFunc(ttl+50*time.Millisecond, func() {
		r.pruneExpiredPendingPrompts(nodeID)
	})
}

func (r *Registry) requeuePendingPromptFrames(nodeID string, frames []pendingPromptFrame) {
	if len(frames) == 0 {
		return
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()

	var valid []pendingPromptFrame
	for _, pf := range frames {
		if !now.Before(pf.expiresAt) {
			continue
		}
		task := r.agentTasks[pf.taskID]
		if task == nil || task.nodeID != nodeID || !task.running {
			continue
		}
		valid = append(valid, pf)
	}
	if len(valid) == 0 {
		return
	}

	registryPendingPromptStore.mu.Lock()
	byNode := registryPendingPromptStore.byReg[r]
	if byNode == nil {
		byNode = make(map[string][]pendingPromptFrame)
		registryPendingPromptStore.byReg[r] = byNode
	}
	combined := make([]pendingPromptFrame, 0, len(valid)+len(byNode[nodeID]))
	combined = append(combined, valid...)
	for _, pf := range byNode[nodeID] {
		if now.Before(pf.expiresAt) {
			combined = append(combined, pf)
		}
	}
	if len(combined) > maxPendingPromptFramesPerNode {
		combined = append([]pendingPromptFrame(nil), combined[len(combined)-maxPendingPromptFramesPerNode:]...)
	}
	byNode[nodeID] = combined
	registryPendingPromptStore.mu.Unlock()
}

func (r *Registry) takePendingPromptFramesLocked(nodeID string) []pendingPromptFrame {
	now := time.Now()
	registryPendingPromptStore.mu.Lock()
	byNode := registryPendingPromptStore.byReg[r]
	var raw []pendingPromptFrame
	if byNode != nil {
		raw = byNode[nodeID]
		delete(byNode, nodeID)
		if len(byNode) == 0 {
			delete(registryPendingPromptStore.byReg, r)
		}
	}
	registryPendingPromptStore.mu.Unlock()
	if len(raw) == 0 {
		return nil
	}
	var out []pendingPromptFrame
	for _, pf := range raw {
		if !now.Before(pf.expiresAt) {
			continue
		}
		task := r.agentTasks[pf.taskID]
		if task == nil || task.nodeID != nodeID || !task.running {
			continue
		}
		out = append(out, pf)
	}
	return out
}

func (r *Registry) clearPendingPromptFramesLocked(nodeID, taskID string) {
	registryPendingPromptStore.mu.Lock()
	defer registryPendingPromptStore.mu.Unlock()
	byNode := registryPendingPromptStore.byReg[r]
	if byNode == nil {
		return
	}
	if taskID == "" {
		delete(byNode, nodeID)
	} else if cur := byNode[nodeID]; len(cur) > 0 {
		kept := cur[:0]
		for _, pf := range cur {
			if pf.taskID != taskID {
				kept = append(kept, pf)
			}
		}
		if len(kept) == 0 {
			delete(byNode, nodeID)
		} else {
			byNode[nodeID] = kept
		}
	}
	if len(byNode) == 0 {
		delete(registryPendingPromptStore.byReg, r)
	}
}

func (r *Registry) pruneExpiredPendingPrompts(nodeID string) {
	now := time.Now()
	registryPendingPromptStore.mu.Lock()
	defer registryPendingPromptStore.mu.Unlock()
	byNode := registryPendingPromptStore.byReg[r]
	if byNode == nil {
		return
	}
	cur := byNode[nodeID]
	if len(cur) == 0 {
		delete(byNode, nodeID)
		if len(byNode) == 0 {
			delete(registryPendingPromptStore.byReg, r)
		}
		return
	}
	kept := cur[:0]
	for _, pf := range cur {
		if now.Before(pf.expiresAt) {
			kept = append(kept, pf)
		}
	}
	if len(kept) == 0 {
		delete(byNode, nodeID)
	} else {
		byNode[nodeID] = kept
	}
	if len(byNode) == 0 {
		delete(registryPendingPromptStore.byReg, r)
	}
}

func (r *Registry) ServeWSWithAuth(ctx context.Context, rawConn *websocket.Conn, auth NodeAuth) {
	wsc := newServerWSConn(rawConn)
	defer wsc.markReady()
	defer rawConn.CloseNow()

	helloCtx, helloCancel := context.WithTimeout(ctx, wsHelloTimeout)
	firstFrame, err := wsc.readFrame(helloCtx)
	helloCancel()
	if err != nil {
		return
	}
	if firstFrame.Type != FrameHello {
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{
			OK:              false,
			ProtocolVersion: protocol.CurrentProtocol,
			Error:           "expected hello frame",
		})
		_ = rawConn.Close(websocket.StatusPolicyViolation, "expected hello")
		return
	}

	var hello WSHelloPayload
	if err := json.Unmarshal(firstFrame.Payload, &hello); err != nil {
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{
			OK:              false,
			ProtocolVersion: protocol.CurrentProtocol,
			Error:           "invalid hello payload",
		})
		_ = rawConn.Close(websocket.StatusPolicyViolation, "invalid hello")
		return
	}

	nodeID, prevWS, info, orphanedTasks, pendingPrompts, hooks, changed, err := r.registerWSNode(hello, wsc, auth)
	if err != nil {
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{
			OK:              false,
			ProtocolVersion: protocol.CurrentProtocol,
			Error:           err.Error(),
		})
		_ = rawConn.Close(websocket.StatusPolicyViolation, err.Error())
		return
	}
	if prevWS != nil && prevWS != wsc {
		go prevWS.closeNormal("replaced by new connection")
	}

	r.mu.Lock()
	graceSec := int(r.disconnectGracePeriod.Seconds())
	r.mu.Unlock()

	offer := r.currentUpdateOffer()
	if err := wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{
		OK:              true,
		NodeID:          nodeID,
		ProtocolVersion: protocol.CurrentProtocol,
		Version:         offer.Version,
		MinNodeVersion:  offer.MinNodeVersion,
		CompatStatus:    info.CompatStatus,
		RequiredVersion: info.RequiredVersion,
		UpdateOffer:     &offer,
		Capabilities:    protocol.NormalizeCapabilities([]string{protocol.CapNodeWS, protocol.CapNodeAgentExec, protocol.CapNodeWorkspaces, protocol.CapNodeProjectSync, protocol.CapNodeWorktrees, protocol.CapNodeSelfUpdate}),
		GracePeriodSec:  graceSec,
	}); err != nil {
		r.requeuePendingPromptFrames(nodeID, pendingPrompts)
		r.handleWSDisconnect(nodeID, wsc)
		return
	}
	wsc.markReady()

	for i, pf := range pendingPrompts {
		if werr := wsc.writeRawFrame(ctx, pf.frame); werr != nil {
			r.requeuePendingPromptFrames(nodeID, pendingPrompts[i:])
			r.handleWSDisconnect(nodeID, wsc)
			return
		}
	}

	if changed {
		r.notify()
	}
	for _, task := range orphanedTasks {
		if task.cb.OnEvent != nil {
			task.cb.OnEvent(AgentEvent{
				TaskID:      task.taskID,
				DispatchSeq: task.dispatchSeq,
				Type:        AgentEventError,
				Error:       "remote task lost after node reconnect",
			})
		}
	}
	if hooks.OnNodeReconnected != nil {
		go hooks.OnNodeReconnected(nodeID, info, append([]string(nil), hello.ActiveTaskIDs...))
	}
	r.emitNodeDiagLog(nodeID, info.Name, []diaglog.Entry{{
		Level:    "info",
		Category: "node",
		Message:  "node ws connected",
		Fields: map[string]string{
			"os":      info.OS,
			"version": info.Version,
		},
	}})

	defer r.handleWSDisconnect(nodeID, wsc)

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	go func() {
		ticker := time.NewTicker(wsKeepalivePeriod)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				_ = wsc.writeFrame(connCtx, FramePing, WSPingPayload{Timestamp: time.Now().UnixMilli()})
			}
		}
	}()

	limit := wsMaxConcurrentPrompts
	if limit <= 0 {
		limit = 16
	}
	promptSem := make(chan struct{}, limit)

	for {
		frame, err := wsc.readFrame(connCtx)
		if err != nil {
			return
		}
		r.touchWSNode(nodeID, wsc)
		switch frame.Type {
		case FrameHello:
			var upd WSHelloPayload
			if json.Unmarshal(frame.Payload, &upd) == nil && strings.TrimSpace(upd.ID) == nodeID {
				_, _, _, _, latePrompts, _, chg, uerr := r.registerWSNode(upd, wsc, auth)
				if uerr == nil {
					for i, pf := range latePrompts {
						if werr := wsc.writeRawFrame(connCtx, pf.frame); werr != nil {
							r.requeuePendingPromptFrames(nodeID, latePrompts[i:])
							return
						}
					}
					if chg {
						r.notify()
					}
				}
			}
		case FramePing:
			var p WSPingPayload
			if json.Unmarshal(frame.Payload, &p) == nil {
				if r.applyWSHeartbeat(nodeID, wsc, p, false) {
					r.notify()
				}
			}
			_ = wsc.writeFrame(connCtx, FramePong, WSPingPayload{Timestamp: p.Timestamp})
		case FramePong:
			var p WSPingPayload
			if json.Unmarshal(frame.Payload, &p) == nil {
				if r.applyWSHeartbeat(nodeID, wsc, p, true) {
					r.notify()
				}
			}
		case FrameRPCResult:
			var res Result
			if json.Unmarshal(frame.Payload, &res) == nil {
				res.NodeID = nodeID
				r.DeliverFromNode(nodeID, res)
			}
		case FrameAgentEvent:
			var evt AgentEvent
			if json.Unmarshal(frame.Payload, &evt) == nil {
				r.handleAgentEvent(nodeID, evt)
			}
		case FrameAgentApprovalReq:
			var req AgentApprovalRequest
			if json.Unmarshal(frame.Payload, &req) == nil {
				select {
				case promptSem <- struct{}{}:
					go func(req AgentApprovalRequest) {
						defer func() { <-promptSem }()
						r.handleAgentApprovalReq(nodeID, req)
					}(req)
				default:
					_ = wsc.writeFrame(connCtx, FrameAgentApprovalResp, AgentApprovalResponse{
						RequestID: req.RequestID,
						TaskID:    req.TaskID,
						Error:     "too many concurrent approval prompts",
						Response:  harness.PermissionResponse{Decision: "reject", Reason: "too many concurrent approval prompts"},
					})
				}
			}
		case FrameAgentQuestionReq:
			var req AgentQuestionRequest
			if json.Unmarshal(frame.Payload, &req) == nil {
				select {
				case promptSem <- struct{}{}:
					go func(req AgentQuestionRequest) {
						defer func() { <-promptSem }()
						r.handleAgentQuestionReq(nodeID, req)
					}(req)
				default:
					_ = wsc.writeFrame(connCtx, FrameAgentQuestionResp, AgentQuestionResponse{
						RequestID: req.RequestID,
						TaskID:    req.TaskID,
						Error:     "too many concurrent question prompts",
						Response:  harness.QuestionResponse{Cancelled: true, Message: "too many concurrent question prompts"},
					})
				}
			}
		case FrameProjectSyncPushed:
			var pushed ProjectSyncPushedPayload
			if json.Unmarshal(frame.Payload, &pushed) == nil && strings.TrimSpace(pushed.ProjectID) != "" {
				pushed.ProjectID = strings.TrimSpace(pushed.ProjectID)
				pushed.NodeID = nodeID
				r.mu.Lock()
				hook := r.hooks.OnProjectSyncPushed
				r.mu.Unlock()
				if hook != nil {
					go hook(nodeID, pushed)
				}
			}
		case FrameUpdateStatus:
			var upd NodeUpdateStatusPayload
			if json.Unmarshal(frame.Payload, &upd) == nil {
				r.mu.Lock()
				changed := false
				if e, ok := r.nodes[nodeID]; ok {
					nextSt := strings.TrimSpace(upd.State)
					if e.info.UpdateState != nextSt {
						e.info.UpdateState = nextSt
						changed = true
					}
				}
				r.mu.Unlock()
				if changed {
					r.notify()
				}
			}
		case FrameDiagLog:
			var payload DiagLogPayload
			if json.Unmarshal(frame.Payload, &payload) == nil && len(payload.Entries) > 0 {
				r.mu.Lock()
				nodeName := nodeID
				if e, ok := r.nodes[nodeID]; ok && strings.TrimSpace(e.info.Name) != "" {
					nodeName = strings.TrimSpace(e.info.Name)
				}
				r.mu.Unlock()
				r.emitNodeDiagLog(nodeID, nodeName, payload.Entries)
			}
		}
	}
}

func (r *Registry) registerWSNode(hello WSHelloPayload, wsc *wsConn, auth NodeAuth) (string, *wsConn, NodeInfo, []*agentTaskEntry, []pendingPromptFrame, NodeLifecycleHooks, bool, error) {
	id := strings.TrimSpace(hello.ID)
	if !IsValidNodeID(id) {
		return "", nil, NodeInfo{}, nil, nil, NodeLifecycleHooks{}, false, fmt.Errorf("invalid node id %q", hello.ID)
	}
	name := strings.TrimSpace(hello.Name)
	if name == "" {
		name = id
	}
	perms := ValidPerms(hello.Permissions)
	proto := protocol.NormalizeProtocol(hello.ProtocolVersion)
	caps := protocol.NormalizeCapabilities(append(append([]string(nil), hello.Capabilities...), protocol.CapNodeWS))
	ver := strings.TrimSpace(hello.Version)
	now := time.Now()

	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.nodes[id]
	if err := r.authorizeNodeBindingLocked(id, e, ok, now, auth); err != nil {
		return "", nil, NodeInfo{}, nil, nil, NodeLifecycleHooks{}, false, err
	}
	if !ok {
		e = &nodeEntry{cmdCh: make(chan Command, 8), activeTasks: make(map[string]struct{})}
		r.nodes[id] = e
	}
	r.bindNodeOwnershipLocked(id, e, auth)
	if e.activeTasks == nil {
		e.activeTasks = make(map[string]struct{})
	}
	wasConnected := isConnectedLocked(e, now)
	wasInGrace := e.inGrace
	prevWS := e.ws

	if e.offlineTimer != nil {
		e.offlineTimer.Stop()
		e.offlineTimer = nil
	}
	if e.graceTimer != nil {
		e.graceTimer.Stop()
		e.graceTimer = nil
	}
	e.inGrace = false
	e.ws = wsc
	e.transport = "ws"

	maxPerm := strings.TrimSpace(hello.MaxPermissionMode)
	if norm, err := config.NormalizePermissionMode(maxPerm); err == nil {
		maxPerm = norm
	}
	prioTier := protocol.EffectivePriorityTier(hello.PriorityTier)
	prioWeight := protocol.EffectivePriorityWeight(prioTier, hello.PriorityWeight)
	if ok && e.priorityOverride && e.reportedPriorityTier == prioTier && e.reportedPriorityWeight == prioWeight {
		prioTier = protocol.EffectivePriorityTier(e.info.PriorityTier)
		prioWeight = protocol.EffectivePriorityWeight(prioTier, e.info.PriorityWeight)
	} else {
		e.reportedPriorityTier = prioTier
		e.reportedPriorityWeight = prioWeight
		e.priorityOverride = false
	}
	reportedActive := hello.ActiveTaskCount
	if reportedActive < len(hello.ActiveTaskIDs) {
		reportedActive = len(hello.ActiveTaskIDs)
	}
	if reportedActive < 0 {
		reportedActive = 0
	}

	compat := protocol.EvaluateNodeCompat(ver, protocol.AppVersion, protocol.MinNodeVersion)
	installKind := strings.TrimSpace(hello.InstallKind)
	updateState := strings.TrimSpace(hello.UpdateState)
	changed := !ok || !wasConnected || wasInGrace ||
		e.info.Name != name ||
		e.info.OS != hello.OS ||
		e.info.Arch != hello.Arch ||
		e.info.Hostname != hello.Hostname ||
		e.info.HomeDir != hello.HomeDir ||
		e.info.PriorityTier != prioTier ||
		e.info.PriorityWeight != prioWeight ||
		e.info.OnBattery != hello.OnBattery ||
		e.info.ProtocolVersion != proto ||
		e.info.Version != ver ||
		e.info.InstallKind != installKind ||
		e.info.SelfUpdateSupported != hello.SelfUpdateSupported ||
		e.info.UpdateState != updateState ||
		e.info.CompatStatus != compat.Status ||
		e.info.CompatReason != compat.Reason ||
		e.info.RequiredVersion != compat.RequiredVersion ||
		e.info.MaxPermissionMode != maxPerm ||
		!slices.Equal(e.info.Capabilities, caps) ||
		!slices.Equal(e.info.Permissions, perms) ||
		!equalNodeHarnesses(e.info.Harnesses, hello.Harnesses) ||
		!equalNodeWorkspaces(e.info.Workspaces, hello.Workspaces) ||
		e.info.MeshPeerID != strings.TrimSpace(hello.MeshPeerID) ||
		!slices.Equal(e.info.MeshListenAddrs, hello.MeshListenAddrs) ||
		!slices.Equal(e.info.EmbeddingModels, hello.EmbeddingModels) ||
		e.info.EmbeddingWarm != hello.EmbeddingWarm

	e.reportedActiveTasks = reportedActive
	e.info = NodeInfo{
		ID:                  id,
		Name:                name,
		OS:                  hello.OS,
		Arch:                hello.Arch,
		Hostname:            hello.Hostname,
		HomeDir:             hello.HomeDir,
		PriorityTier:        prioTier,
		PriorityWeight:      prioWeight,
		ActiveTaskCount:     reportedActive,
		OnBattery:           hello.OnBattery,
		Permissions:         perms,
		ProtocolVersion:     proto,
		Capabilities:        caps,
		Version:             ver,
		InstallKind:         installKind,
		SelfUpdateSupported: hello.SelfUpdateSupported,
		UpdateState:         updateState,
		CompatStatus:        compat.Status,
		CompatReason:        compat.Reason,
		RequiredVersion:     compat.RequiredVersion,
		Harnesses:           append([]NodeHarnessInfo(nil), hello.Harnesses...),
		HarnessesProbed:     hello.HarnessesProbed,
		Workspaces:          cloneNodeWorkspaces(hello.Workspaces),
		MaxPermissionMode:   maxPerm,
		ActiveTaskIDs:       append([]string(nil), hello.ActiveTaskIDs...),
		MeshPeerID:          strings.TrimSpace(hello.MeshPeerID),
		MeshListenAddrs:     append([]string(nil), hello.MeshListenAddrs...),
		EmbeddingModels:     append([]string(nil), hello.EmbeddingModels...),
		EmbeddingWarm:       hello.EmbeddingWarm,
	}
	e.connected = true
	e.lastSeen = now

	var orphaned []*agentTaskEntry
	reported := make(map[string]bool, len(hello.ActiveTaskIDs))
	for _, tid := range hello.ActiveTaskIDs {
		if tid != "" {
			reported[tid] = true
		}
	}
	for tid, task := range r.agentTasks {
		if task.nodeID != id || reported[tid] {
			continue
		}
		delete(e.activeTasks, tid)
		delete(r.agentTasks, tid)
		if task.running {
			task.running = false
			if task.cancel != nil {
				task.cancel()
			}
			orphaned = append(orphaned, task)
		}
	}
	for tid := range e.activeTasks {
		if !reported[tid] {
			delete(e.activeTasks, tid)
		}
	}

	pendingPrompts := r.takePendingPromptFramesLocked(id)

	return id, prevWS, snapshotInfoLocked(e, now), orphaned, pendingPrompts, r.hooks, changed, nil
}

func (r *Registry) touchWSNode(nodeID string, wsc *wsConn) {
	r.mu.Lock()
	if e, ok := r.nodes[nodeID]; ok && e.ws == wsc {
		e.lastSeen = time.Now()
	}
	r.mu.Unlock()
}

func (r *Registry) applyWSHeartbeat(nodeID string, wsc *wsConn, p WSPingPayload, measureRTT bool) bool {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.nodes[nodeID]
	if !ok || e.ws != wsc {
		return false
	}
	changed := false
	if measureRTT && p.Timestamp > 0 {
		rtt := int(now.UnixMilli() - p.Timestamp)
		if rtt >= 0 && rtt < 60000 {
			e.rttMs = rtt
		}
	}
	if strings.TrimSpace(p.PriorityTier) != "" || p.PriorityWeight > 0 {
		tier := e.reportedPriorityTier
		if strings.TrimSpace(p.PriorityTier) != "" {
			tier = protocol.EffectivePriorityTier(p.PriorityTier)
		} else {
			tier = protocol.EffectivePriorityTier(tier)
		}
		weight := protocol.EffectivePriorityWeight(tier, p.PriorityWeight)
		if !e.priorityOverride || tier != e.reportedPriorityTier || weight != e.reportedPriorityWeight {
			e.reportedPriorityTier = tier
			e.reportedPriorityWeight = weight
			e.priorityOverride = false
			if e.info.PriorityTier != tier || e.info.PriorityWeight != weight {
				e.info.PriorityTier = tier
				e.info.PriorityWeight = weight
				changed = true
			}
		}
	}
	if p.ActiveTaskCount != nil {
		cnt := *p.ActiveTaskCount
		if cnt < 0 {
			cnt = 0
		}
		if e.reportedActiveTasks != cnt {
			e.reportedActiveTasks = cnt
			e.info.ActiveTaskCount = cnt
		}
	}
	if p.OnBattery != nil && e.info.OnBattery != *p.OnBattery {
		e.info.OnBattery = *p.OnBattery
		changed = true
	}
	if p.HarnessesProbed != nil && *p.HarnessesProbed {
		if !e.info.HarnessesProbed || !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
			e.info.HarnessesProbed = true
			e.info.Harnesses = append([]NodeHarnessInfo(nil), p.Harnesses...)
			changed = true
		}
	} else if len(p.Harnesses) > 0 && !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
		e.info.Harnesses = append([]NodeHarnessInfo(nil), p.Harnesses...)
		changed = true
	}
	if p.EmbeddingWarm != nil {
		if e.info.EmbeddingWarm != *p.EmbeddingWarm {
			e.info.EmbeddingWarm = *p.EmbeddingWarm
			changed = true
		}
		if !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
			e.info.EmbeddingModels = append([]string(nil), p.EmbeddingModels...)
			changed = true
		}
	} else if len(p.EmbeddingModels) > 0 && !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
		e.info.EmbeddingModels = append([]string(nil), p.EmbeddingModels...)
		changed = true
	}
	return changed
}

func (r *Registry) handleWSDisconnect(nodeID string, wsc *wsConn) {
	r.mu.Lock()
	e, ok := r.nodes[nodeID]
	if !ok || e.ws != wsc {
		r.mu.Unlock()
		return
	}
	e.ws = nil

	type pendingFail struct {
		callID string
		ch     chan Result
	}
	var waiters []pendingFail
	for callID, nid := range r.pendingNode {
		if nid != nodeID {
			continue
		}
		if ch, ok := r.pending[callID]; ok {
			waiters = append(waiters, pendingFail{callID: callID, ch: ch})
			delete(r.pending, callID)
		}
		delete(r.pendingNode, callID)
	}

	grace := r.disconnectGracePeriod
	hasActiveTasks := len(e.activeTasks) > 0
	var lostTasks []*agentTaskEntry
	var offlineHook func(string, []string)
	var notifyChange bool

	if hasActiveTasks && grace > 0 {
		e.inGrace = true
		e.connected = true
		if e.graceTimer != nil {
			e.graceTimer.Stop()
		}
		e.graceTimer = time.AfterFunc(grace, func() {
			r.expireGrace(nodeID, e)
		})
		notifyChange = true
	} else {
		e.inGrace = false
		e.reportedActiveTasks = 0
		if e.activePolls == 0 {
			notifyChange = e.connected
			e.connected = false
		}
		lostTasks, offlineHook = r.failNodeTasksLocked(e)
		r.clearPendingPromptFramesLocked(nodeID, "")
	}
	r.mu.Unlock()

	for _, w := range waiters {
		select {
		case w.ch <- Result{CallID: w.callID, NodeID: nodeID, OK: false, Error: "remote device node disconnected"}:
		default:
		}
	}
	r.notifyLostTasks(nodeID, lostTasks, offlineHook, "remote device node disconnected")
	r.emitNodeDiagLog(nodeID, e.info.Name, []diaglog.Entry{{
		Level:    "warn",
		Category: "node",
		Message:  "node ws disconnected",
		Fields: map[string]string{
			"inGrace":     fmt.Sprintf("%t", hasActiveTasks && grace > 0),
			"activeTasks": fmt.Sprintf("%d", len(e.activeTasks)),
		},
	}})
	if notifyChange {
		r.notify()
	}
}

func (r *Registry) expireGrace(nodeID string, targetEntry *nodeEntry) {
	r.mu.Lock()
	e, ok := r.nodes[nodeID]
	if !ok || e != targetEntry || !e.inGrace || e.ws != nil {
		r.mu.Unlock()
		return
	}
	e.inGrace = false
	e.graceTimer = nil
	e.connected = false
	lostTasks, offlineHook := r.failNodeTasksLocked(e)
	r.clearPendingPromptFramesLocked(nodeID, "")
	r.mu.Unlock()

	r.notifyLostTasks(nodeID, lostTasks, offlineHook, "remote device node offline (disconnect grace period expired)")
	r.notify()
}

func (r *Registry) sendWSFrameToNode(ctx context.Context, nodeID, frameType string, payload any) error {
	r.mu.Lock()
	e, ok := r.nodes[nodeID]
	var wsc *wsConn
	if ok {
		wsc = e.ws
	}
	r.mu.Unlock()
	if wsc == nil {
		return fmt.Errorf("node %q is not connected via WebSocket", nodeID)
	}
	return wsc.writeFrame(ctx, frameType, payload)
}

func (r *Registry) SendProjectSyncNotify(ctx context.Context, nodeID string, payload ProjectSyncNotifyPayload) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if payload.Timestamp == 0 {
		payload.Timestamp = time.Now().Unix()
	}
	return r.sendWSFrameToNode(ctx, strings.TrimSpace(nodeID), FrameProjectSyncNotify, payload)
}

func (r *Registry) BroadcastProjectSyncNotify(ctx context.Context, payload ProjectSyncNotifyPayload, excludeNodeID string) int {
	projectID := strings.TrimSpace(payload.ProjectID)
	if projectID == "" {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if payload.Timestamp == 0 {
		payload.Timestamp = time.Now().Unix()
	}
	exclude := strings.TrimSpace(excludeNodeID)

	type target struct {
		nodeID string
		wsc    *wsConn
	}
	r.mu.Lock()
	var targets []target
	for id, e := range r.nodes {
		if id == exclude || e.ws == nil || !e.connected || e.info.IsIncompatible() {
			continue
		}
		matched := false
		for _, ws := range e.info.Workspaces {
			if strings.TrimSpace(ws.ProjectID) == projectID && ws.IsSyncEnabled() {
				matched = true
				break
			}
		}
		if matched {
			targets = append(targets, target{nodeID: id, wsc: e.ws})
		}
	}
	r.mu.Unlock()

	sent := 0
	for _, t := range targets {
		if err := t.wsc.writeFrame(ctx, FrameProjectSyncNotify, payload); err == nil {
			sent++
		}
	}
	return sent
}

func (r *Registry) StartAgentTask(ctx context.Context, nodeID string, req AgentStartRequest, cb AgentTaskCallbacks) error {
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}
	req.TaskID = taskID

	targetID, e, err := r.resolveConnectedNodeLocked(nodeID, PermAgent)
	if err != nil {
		return err
	}
	if e.info.IsIncompatible() {
		ver := e.info.Version
		minVer := e.info.RequiredVersion
		if minVer == "" {
			minVer = protocol.MinNodeVersion
		}
		r.mu.Unlock()
		return &protocol.UpgradeError{
			Code:           protocol.ErrCodeNodeVersionTooOld,
			Message:        fmt.Sprintf("node %q version %s is too old; minimum required node version is %s", targetID, ver, minVer),
			MinVersion:     minVer,
			CurrentVersion: ver,
			ServerVersion:  protocol.AppVersion,
		}
	}
	if e.ws == nil {
		r.mu.Unlock()
		if e.inGrace {
			return fmt.Errorf("node %q is temporarily disconnected", targetID)
		}
		return fmt.Errorf("node %q does not have an active WebSocket connection", targetID)
	}
	if e.activeTasks == nil {
		e.activeTasks = make(map[string]struct{})
	}
	if prev := r.agentTasks[taskID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	taskCtx, taskCancel := context.WithCancel(context.Background())
	entry := &agentTaskEntry{
		nodeID:      targetID,
		taskID:      taskID,
		dispatchSeq: req.DispatchSeq,
		cb:          cb,
		running:     true,
		ctx:         taskCtx,
		cancel:      taskCancel,
	}
	r.agentTasks[taskID] = entry
	e.activeTasks[taskID] = struct{}{}
	wsc := e.ws
	r.mu.Unlock()

	if err := wsc.writeFrame(ctx, FrameAgentStart, req); err != nil {
		r.mu.Lock()
		if cur, ok := r.agentTasks[taskID]; ok && cur == entry {
			cur.running = false
			delete(r.agentTasks, taskID)
			delete(e.activeTasks, taskID)
		}
		r.mu.Unlock()
		taskCancel()
		return err
	}
	return nil
}

func (r *Registry) SendAgentTask(ctx context.Context, nodeID string, req AgentSendRequest) error {
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}
	req.TaskID = taskID

	r.mu.Lock()
	task := r.agentTasks[taskID]
	targetID := strings.TrimSpace(nodeID)
	if targetID == "" && task != nil {
		targetID = task.nodeID
	}
	r.mu.Unlock()

	resolvedID, e, err := r.resolveConnectedNodeLocked(targetID, PermAgent)
	if err != nil {
		return err
	}
	if e.ws == nil {
		r.mu.Unlock()
		return fmt.Errorf("node %q does not have an active WebSocket connection", resolvedID)
	}
	task = r.agentTasks[taskID]
	if task == nil || task.nodeID != resolvedID {
		r.mu.Unlock()
		return fmt.Errorf("unknown remote agent task %q", taskID)
	}
	if e.activeTasks == nil {
		e.activeTasks = make(map[string]struct{})
	}
	if task.cancel != nil {
		task.cancel()
	}
	taskCtx, taskCancel := context.WithCancel(context.Background())
	task.ctx = taskCtx
	task.cancel = taskCancel
	task.dispatchSeq = req.DispatchSeq
	task.running = true
	task.doneAt = time.Time{}
	e.activeTasks[taskID] = struct{}{}
	wsc := e.ws
	r.mu.Unlock()

	if err := wsc.writeFrame(ctx, FrameAgentSend, req); err != nil {
		r.mu.Lock()
		if cur, ok := r.agentTasks[taskID]; ok && cur == task && cur.dispatchSeq == req.DispatchSeq {
			cur.running = false
			delete(e.activeTasks, taskID)
		}
		r.mu.Unlock()
		taskCancel()
		return err
	}
	return nil
}

func (r *Registry) CancelAgentTask(ctx context.Context, nodeID, taskID, reason string) error {
	return r.CancelAgentTaskWithDispatch(ctx, nodeID, taskID, 0, reason)
}

func (r *Registry) CancelAgentTaskWithDispatch(ctx context.Context, nodeID, taskID string, dispatchSeq int64, reason string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}

	r.mu.Lock()
	task := r.agentTasks[taskID]
	targetID := strings.TrimSpace(nodeID)
	if targetID == "" && task != nil {
		targetID = task.nodeID
	}
	e := r.nodes[targetID]
	var wsc *wsConn
	if e != nil {
		wsc = e.ws
	}
	if wsc == nil {
		if task != nil && dispatchSeq > 0 && task.dispatchSeq > 0 && task.dispatchSeq != dispatchSeq {
			r.mu.Unlock()
			return nil
		}
		var notifyErr bool
		var taskSeq int64
		if e != nil {
			delete(e.activeTasks, taskID)
		}
		if task != nil {
			taskSeq = task.dispatchSeq
			delete(r.agentTasks, taskID)
			r.clearPendingPromptFramesLocked(targetID, taskID)
			if task.running {
				task.running = false
				if task.cancel != nil {
					task.cancel()
				}
				notifyErr = true
			}
		}
		r.mu.Unlock()
		if notifyErr && task.cb.OnEvent != nil {
			msg := strings.TrimSpace(reason)
			if msg == "" {
				msg = "task cancelled"
			}
			task.cb.OnEvent(AgentEvent{TaskID: taskID, DispatchSeq: taskSeq, Type: AgentEventError, Error: msg})
		}
		return nil
	}
	r.mu.Unlock()

	return wsc.writeFrame(ctx, FrameAgentCancel, AgentCancelRequest{
		TaskID:      taskID,
		DispatchSeq: dispatchSeq,
		Reason:      reason,
	})
}

func (r *Registry) pruneIdleAgentTasksLocked() {
	limit := r.maxIdleAgentTasks
	if limit <= 0 {
		limit = defaultMaxIdleAgentTasks
	}
	type idleTask struct {
		id     string
		doneAt time.Time
	}
	var idle []idleTask
	for tid, t := range r.agentTasks {
		if !t.running {
			idle = append(idle, idleTask{id: tid, doneAt: t.doneAt})
		}
	}
	if len(idle) <= limit {
		return
	}
	slices.SortFunc(idle, func(a, b idleTask) int {
		if a.doneAt.Before(b.doneAt) {
			return -1
		}
		if a.doneAt.After(b.doneAt) {
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	drop := len(idle) - limit
	for i := 0; i < drop; i++ {
		delete(r.agentTasks, idle[i].id)
	}
}

func (r *Registry) handleAgentEvent(nodeID string, evt AgentEvent) {
	r.mu.Lock()
	task := r.agentTasks[evt.TaskID]
	if task == nil || task.nodeID != nodeID {
		r.mu.Unlock()
		return
	}
	if task.dispatchSeq > 0 && evt.DispatchSeq > 0 && evt.DispatchSeq != task.dispatchSeq {
		r.mu.Unlock()
		return
	}
	isTerminal := evt.Type == AgentEventDone || evt.Type == AgentEventError
	if isTerminal {
		if e, ok := r.nodes[nodeID]; ok {
			delete(e.activeTasks, evt.TaskID)
		}
		r.clearPendingPromptFramesLocked(nodeID, evt.TaskID)
		task.running = false
		if task.cancel != nil {
			task.cancel()
		}
		if evt.Type == AgentEventError {
			delete(r.agentTasks, evt.TaskID)
		} else {
			task.doneAt = time.Now()
			r.pruneIdleAgentTasksLocked()
		}
	}
	onEvent := task.cb.OnEvent
	r.mu.Unlock()

	if onEvent != nil {
		onEvent(evt)
	}
}

func (r *Registry) sendOrQueuePromptResponse(nodeID, taskID, frameType string, payload any) {
	frame, err := encodeWSFrame(frameType, payload)
	if err != nil {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		r.mu.Lock()
		e, ok := r.nodes[nodeID]
		task := r.agentTasks[taskID]
		taskActive := task != nil && task.nodeID == nodeID && task.running
		if !ok || !taskActive {
			var wsc *wsConn
			if ok {
				wsc = e.ws
			}
			r.mu.Unlock()
			if wsc != nil {
				_ = wsc.writeRawFrame(context.Background(), frame)
			}
			return
		}
		wsc := e.ws
		if wsc == nil {
			if e.inGrace {
				r.retainPendingPromptFrameLocked(nodeID, taskID, frame, r.disconnectGracePeriod)
			}
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()

		if werr := wsc.writeRawFrame(context.Background(), frame); werr == nil {
			return
		}

		r.mu.Lock()
		e2, ok2 := r.nodes[nodeID]
		task2 := r.agentTasks[taskID]
		stillActive := task2 != nil && task2.nodeID == nodeID && task2.running
		if ok2 && stillActive && e2.ws != nil && e2.ws != wsc {
			r.mu.Unlock()
			continue
		}
		if ok2 && stillActive && (e2.inGrace || (e2.ws == wsc && r.disconnectGracePeriod > 0)) {
			r.retainPendingPromptFrameLocked(nodeID, taskID, frame, r.disconnectGracePeriod)
		}
		r.mu.Unlock()
		return
	}
}

func (r *Registry) handleAgentApprovalReq(nodeID string, req AgentApprovalRequest) {
	r.mu.Lock()
	task := r.agentTasks[req.TaskID]
	if task == nil || task.nodeID != nodeID || !task.running {
		reason := "task does not belong to this node"
		if task != nil && task.nodeID == nodeID && !task.running {
			reason = "task is not running"
		}
		r.mu.Unlock()
		_ = r.sendWSFrameToNode(context.Background(), nodeID, FrameAgentApprovalResp, AgentApprovalResponse{
			RequestID: req.RequestID,
			TaskID:    req.TaskID,
			Error:     reason,
			Response:  harness.PermissionResponse{Decision: "reject", Reason: reason},
		})
		return
	}
	handler := task.cb.OnApproval
	taskCtx := task.ctx
	r.mu.Unlock()

	respMsg := AgentApprovalResponse{
		RequestID: req.RequestID,
		TaskID:    req.TaskID,
	}
	if handler == nil {
		respMsg.Response = harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}
	} else {
		if taskCtx == nil {
			taskCtx = context.Background()
		}
		resp, err := handler(taskCtx, req)
		if err != nil {
			respMsg.Error = err.Error()
			respMsg.Response = harness.PermissionResponse{Decision: "cancelled", Reason: err.Error()}
		} else {
			respMsg.Response = resp
		}
	}
	r.sendOrQueuePromptResponse(nodeID, req.TaskID, FrameAgentApprovalResp, respMsg)
}

func (r *Registry) handleAgentQuestionReq(nodeID string, req AgentQuestionRequest) {
	r.mu.Lock()
	task := r.agentTasks[req.TaskID]
	if task == nil || task.nodeID != nodeID || !task.running {
		reason := "task does not belong to this node"
		if task != nil && task.nodeID == nodeID && !task.running {
			reason = "task is not running"
		}
		r.mu.Unlock()
		_ = r.sendWSFrameToNode(context.Background(), nodeID, FrameAgentQuestionResp, AgentQuestionResponse{
			RequestID: req.RequestID,
			TaskID:    req.TaskID,
			Error:     reason,
			Response:  harness.QuestionResponse{Cancelled: true, Message: reason},
		})
		return
	}
	handler := task.cb.OnQuestion
	taskCtx := task.ctx
	r.mu.Unlock()

	respMsg := AgentQuestionResponse{
		RequestID: req.RequestID,
		TaskID:    req.TaskID,
	}
	if handler == nil {
		respMsg.Response = harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}
	} else {
		if taskCtx == nil {
			taskCtx = context.Background()
		}
		resp, err := handler(taskCtx, req)
		if err != nil {
			respMsg.Error = err.Error()
			respMsg.Response = harness.QuestionResponse{Cancelled: true, Message: err.Error()}
		} else {
			respMsg.Response = resp
		}
	}
	r.sendOrQueuePromptResponse(nodeID, req.TaskID, FrameAgentQuestionResp, respMsg)
}
