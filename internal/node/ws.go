package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

const wsReadLimitBytes, wsHelloTimeout, wsWriteTimeout, wsKeepalivePeriod, maxPendingPromptFramesPerNode, pendingPromptGraceBuffer = 16 << 20, 10 * time.Second, 5 * time.Second, 20 * time.Second, 64, 15 * time.Second

var wsMaxConcurrentPrompts = 16

const FrameHello, FramePing, FramePong, FrameRPCResult, FrameAgentEvent, FrameAgentApprovalReq, FrameAgentQuestionReq, FrameProjectSyncPushed, FrameUpdateStatus, FrameDiagLog, FrameHelloAck, FrameRPCCall = "hello", "ping", "pong", "rpc_result", "agent_event", "agent_approval_req", "agent_question_req", "project_sync_pushed", "update_status", "diag_log", "hello_ack", "rpc_call"
const FrameAgentStart, FrameAgentSend, FrameAgentCancel, FrameAgentApprovalResp, FrameAgentQuestionResp, FrameProjectSyncNotify, FrameUpdateAvailable, FrameDesktopVideoOpen, FrameDesktopInput, FrameNodeConfigUpdate = "agent_start", "agent_send", "agent_cancel", "agent_approval_resp", "agent_question_resp", "project_sync_notify", "update_available", "desktop_video_open", "desktop_input", "node_config_update"

type NodeConfigUpdatePayload struct {
	PriorityTier      *string   `json:"priorityTier,omitempty"`
	PriorityWeight    *int      `json:"priorityWeight,omitempty"`
	Permissions       *[]string `json:"permissions,omitempty"`
	MaxPermissionMode *string   `json:"maxPermissionMode,omitempty"`
}

type WSFrame struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}
type NodeUpdateOffer struct {
	Version                string `json:"version"`
	Commit                 string `json:"commit,omitempty"`
	OS                     string `json:"os,omitempty"`
	Arch                   string `json:"arch,omitempty"`
	InstallKind            string `json:"installKind,omitempty"`
	MinNodeVersion         string `json:"minNodeVersion,omitempty"`
	SelfBundleAvailable    bool   `json:"selfBundleAvailable,omitempty"`
	ArtifactRelaySupported bool   `json:"artifactRelaySupported,omitempty"`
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
	r.mu.RLock()
	fn := r.diagLogFn
	r.mu.RUnlock()
	zzIf(fn != nil, func() { fn(nodeID, nodeName, entries) })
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
	RestrictWorkspaces  bool              `json:"restrictWorkspaces,omitempty"`
	MaxPermissionMode   string            `json:"maxPermissionMode,omitempty"`
	ActiveTaskIDs       []string          `json:"activeTaskIds,omitempty"`
	MeshPeerID          string            `json:"meshPeerId,omitempty"`
	MeshListenAddrs     []string          `json:"meshListenAddrs,omitempty"`
	EmbeddingModels     []string            `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool                `json:"embeddingWarm,omitempty"`
	VirtualScreens      []NodeVirtualScreen `json:"virtualScreens,omitempty"`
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
	EmbeddingModels    []string          `json:"embeddingModels,omitempty"`
	EmbeddingWarm      *bool             `json:"embeddingWarm,omitempty"`
	RestrictWorkspaces *bool             `json:"restrictWorkspaces,omitempty"`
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
	ShadowWIP          *bool    `json:"shadowWip,omitempty"`
	ShadowWIPUntracked *bool    `json:"shadowWipUntracked,omitempty"`
	AutoFastForward    string   `json:"autoFastForward,omitempty"`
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
	UserEnv            map[string]string  `json:"userEnv,omitempty"`
	SensitiveEnvKeys   []string           `json:"sensitiveEnvKeys,omitempty"`
	SetupCommand       string             `json:"setupCommand,omitempty"`
}
type AgentSendRequest struct {
	TaskID           string            `json:"taskId"`
	DispatchSeq      int64             `json:"dispatchSeq,omitempty"`
	Prompt           string            `json:"prompt"`
	PermissionMode   string            `json:"permissionMode,omitempty"`
	TimeoutSec       int               `json:"timeoutSec,omitempty"`
	ExtraEnv         map[string]string `json:"extraEnv,omitempty"`
	UserEnv          map[string]string `json:"userEnv,omitempty"`
	SensitiveEnvKeys []string          `json:"sensitiveEnvKeys,omitempty"`
}
type AgentCancelRequest struct {
	TaskID      string `json:"taskId"`
	DispatchSeq int64  `json:"dispatchSeq,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

const AgentEventChunk, AgentEventThought, AgentEventPlan, AgentEventToolUse, AgentEventToolState, AgentEventUsage, AgentEventStatus, AgentEventDone, AgentEventError, AgentEventNotice, AgentEventPermissionClamped = "chunk", "thought", "plan", "tool_use", "tool_state", "usage", "status", "done", "error", "notice", "permission_clamped"

type AgentEvent struct {
	TaskID          string                         `json:"taskId"`
	DispatchSeq     int64                          `json:"dispatchSeq,omitempty"`
	Type            string                         `json:"type"`
	Chunk           string                         `json:"chunk,omitempty"`
	ToolName        string                         `json:"toolName,omitempty"`
	OpenTools       int                            `json:"openTools,omitempty"`
	ActiveTool      string                         `json:"activeTool,omitempty"`
	Plan            *harness.PlanProgress          `json:"plan,omitempty"`
	Status          string                         `json:"status,omitempty"`
	Text            string                         `json:"text,omitempty"`
	SessionID       string                         `json:"sessionId,omitempty"`
	Tools           []string                       `json:"tools,omitempty"`
	DurationMs      int64                          `json:"durationMs,omitempty"`
	Usage           *harness.Usage                 `json:"usage,omitempty"`
	CheckpointRef   string                         `json:"checkpointRef,omitempty"`
	Error           string                         `json:"error,omitempty"`
	ErrorCode       string                         `json:"errorCode,omitempty"`
	ErrorPath       string                         `json:"errorPath,omitempty"`
	Code            string                         `json:"code,omitempty"`
	Details         map[string]any                 `json:"details,omitempty"`
	PermissionClamp *execplane.PermissionClampInfo `json:"permissionClamp,omitempty"`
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
	conn              *websocket.Conn
	writeMu           sync.Mutex
	readyCh           chan struct{}
	readyOnce         sync.Once
	lastTouchUnixNano atomic.Int64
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
	zzIf(w.readyCh != nil, func() { w.readyOnce.Do(func() { close(w.readyCh) }) })
}
type wsWireFrame struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

const wsHexDigits = "0123456789abcdef"

func appendWSJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			i++
			continue
		}
		if c >= 0x80 {
			// Check for U+2028 (E2 80 A8) and U+2029 (E2 80 A9) which encoding/json escapes.
			if c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9) {
				if start < i {
					dst = append(dst, s[start:i]...)
				}
				if s[i+2] == 0xa8 {
					dst = append(dst, `\u2028`...)
				} else {
					dst = append(dst, `\u2029`...)
				}
				i += 3
				start = i
				continue
			}
			i++
			continue
		}
		if start < i {
			dst = append(dst, s[start:i]...)
		}
		switch c {
		case '"', '\\':
			dst = append(dst, '\\', c)
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', wsHexDigits[c>>4], wsHexDigits[c&0x0f])
		}
		i++
		start = i
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func appendWSJSONFloat(dst []byte, f float64) ([]byte, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return dst, false
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		n := len(dst)
		if n-start >= 4 && dst[n-4] == 'e' && (dst[n-3] == '+' || dst[n-3] == '-') && dst[n-2] == '0' {
			dst[n-2] = dst[n-1]
			dst = dst[:n-1]
		}
	}
	return dst, true
}

func appendWSPingPayloadJSON(dst []byte, p WSPingPayload) ([]byte, bool) {
	if len(p.Harnesses) > 0 || len(p.EmbeddingModels) > 0 {
		return dst, false
	}
	dst = append(dst, '{')
	first := true
	addComma := func() {
		if !first {
			dst = append(dst, ',')
		}
		first = false
	}
	if p.Timestamp != 0 {
		addComma()
		dst = append(dst, `"ts":`...)
		dst = strconv.AppendInt(dst, p.Timestamp, 10)
	}
	if p.PriorityTier != "" {
		addComma()
		dst = append(dst, `"priorityTier":`...)
		dst = appendWSJSONString(dst, p.PriorityTier)
	}
	if p.PriorityWeight != 0 {
		addComma()
		dst = append(dst, `"priorityWeight":`...)
		dst = strconv.AppendInt(dst, int64(p.PriorityWeight), 10)
	}
	if p.ActiveTaskCount != nil {
		addComma()
		dst = append(dst, `"activeTaskCount":`...)
		dst = strconv.AppendInt(dst, int64(*p.ActiveTaskCount), 10)
	}
	if p.OnBattery != nil {
		addComma()
		dst = append(dst, `"onBattery":`...)
		dst = strconv.AppendBool(dst, *p.OnBattery)
	}
	if p.HarnessesProbed != nil {
		addComma()
		dst = append(dst, `"harnessesProbed":`...)
		dst = strconv.AppendBool(dst, *p.HarnessesProbed)
	}
	if p.EmbeddingWarm != nil {
		addComma()
		dst = append(dst, `"embeddingWarm":`...)
		dst = strconv.AppendBool(dst, *p.EmbeddingWarm)
	}
	if p.RestrictWorkspaces != nil {
		addComma()
		dst = append(dst, `"restrictWorkspaces":`...)
		dst = strconv.AppendBool(dst, *p.RestrictWorkspaces)
	}
	return append(dst, '}'), true
}

func appendAgentEventJSON(dst []byte, e AgentEvent) ([]byte, bool) {
	if e.Usage != nil || e.Code != "" || len(e.Details) > 0 || e.PermissionClamp != nil || e.Plan != nil || e.OpenTools != 0 || e.ActiveTool != "" {
		return dst, false
	}
	dst = append(dst, `{"taskId":`...)
	dst = appendWSJSONString(dst, e.TaskID)
	if e.DispatchSeq != 0 {
		dst = append(dst, `,"dispatchSeq":`...)
		dst = strconv.AppendInt(dst, e.DispatchSeq, 10)
	}
	dst = append(dst, `,"type":`...)
	dst = appendWSJSONString(dst, e.Type)
	if e.Chunk != "" {
		dst = append(dst, `,"chunk":`...)
		dst = appendWSJSONString(dst, e.Chunk)
	}
	if e.ToolName != "" {
		dst = append(dst, `,"toolName":`...)
		dst = appendWSJSONString(dst, e.ToolName)
	}
	if e.Status != "" {
		dst = append(dst, `,"status":`...)
		dst = appendWSJSONString(dst, e.Status)
	}
	if e.Text != "" {
		dst = append(dst, `,"text":`...)
		dst = appendWSJSONString(dst, e.Text)
	}
	if e.SessionID != "" {
		dst = append(dst, `,"sessionId":`...)
		dst = appendWSJSONString(dst, e.SessionID)
	}
	if len(e.Tools) > 0 {
		dst = append(dst, `,"tools":[`...)
		for i, t := range e.Tools {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendWSJSONString(dst, t)
		}
		dst = append(dst, ']')
	}
	if e.DurationMs != 0 {
		dst = append(dst, `,"durationMs":`...)
		dst = strconv.AppendInt(dst, e.DurationMs, 10)
	}
	if e.CheckpointRef != "" {
		dst = append(dst, `,"checkpointRef":`...)
		dst = appendWSJSONString(dst, e.CheckpointRef)
	}
	if e.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendWSJSONString(dst, e.Error)
	}
	if e.ErrorCode != "" {
		dst = append(dst, `,"errorCode":`...)
		dst = appendWSJSONString(dst, e.ErrorCode)
	}
	if e.ErrorPath != "" {
		dst = append(dst, `,"errorPath":`...)
		dst = appendWSJSONString(dst, e.ErrorPath)
	}
	return append(dst, '}'), true
}

func appendProjectSyncNotifyPayloadJSON(dst []byte, p ProjectSyncNotifyPayload) ([]byte, bool) {
	dst = append(dst, `{"projectId":`...)
	dst = appendWSJSONString(dst, p.ProjectID)
	if p.SourceNodeID != "" {
		dst = append(dst, `,"sourceNodeId":`...)
		dst = appendWSJSONString(dst, p.SourceNodeID)
	}
	if p.Source != "" {
		dst = append(dst, `,"source":`...)
		dst = appendWSJSONString(dst, p.Source)
	}
	if p.RefNamespace != "" {
		dst = append(dst, `,"refNamespace":`...)
		dst = appendWSJSONString(dst, p.RefNamespace)
	}
	if p.RelayMode != "" {
		dst = append(dst, `,"relayMode":`...)
		dst = appendWSJSONString(dst, p.RelayMode)
	}
	if p.RelayURL != "" {
		dst = append(dst, `,"relayUrl":`...)
		dst = appendWSJSONString(dst, p.RelayURL)
	}
	if p.CredEnvVar != "" {
		dst = append(dst, `,"credEnvVar":`...)
		dst = appendWSJSONString(dst, p.CredEnvVar)
	}
	if p.AutoPush != nil {
		dst = append(dst, `,"autoPush":`...)
		dst = strconv.AppendBool(dst, *p.AutoPush)
	}
	if p.AutoFetch != nil {
		dst = append(dst, `,"autoFetch":`...)
		dst = strconv.AppendBool(dst, *p.AutoFetch)
	}
	if p.IntervalSec != 0 {
		dst = append(dst, `,"intervalSec":`...)
		dst = strconv.AppendInt(dst, int64(p.IntervalSec), 10)
	}
	if p.ShadowWIP != nil {
		dst = append(dst, `,"shadowWip":`...)
		dst = strconv.AppendBool(dst, *p.ShadowWIP)
	}
	if p.ShadowWIPUntracked != nil {
		dst = append(dst, `,"shadowWipUntracked":`...)
		dst = strconv.AppendBool(dst, *p.ShadowWIPUntracked)
	}
	if p.AutoFastForward != "" {
		dst = append(dst, `,"autoFastForward":`...)
		dst = appendWSJSONString(dst, p.AutoFastForward)
	}
	if p.ExpectedRoot != "" {
		dst = append(dst, `,"expectedRoot":`...)
		dst = appendWSJSONString(dst, p.ExpectedRoot)
	}
	if len(p.UpdatedRefs) > 0 {
		dst = append(dst, `,"updatedRefs":[`...)
		for i, ref := range p.UpdatedRefs {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendWSJSONString(dst, ref)
		}
		dst = append(dst, ']')
	}
	if p.Timestamp != 0 {
		dst = append(dst, `,"ts":`...)
		dst = strconv.AppendInt(dst, p.Timestamp, 10)
	}
	return append(dst, '}'), true
}

func appendDesktopFastInputFrameJSON(dst []byte, f DesktopFastInputFrame) ([]byte, bool) {
	dst = append(dst, '{')
	if f.Slot != "" {
		dst = append(dst, `"slot":`...)
		dst = appendWSJSONString(dst, f.Slot)
		dst = append(dst, ',')
	}
	dst = append(dst, `"event":{"kind":`...)
	ev := f.Event
	dst = appendWSJSONString(dst, ev.Kind)
	appendFloatPtr := func(key string, p *float64) bool {
		if p == nil {
			return true
		}
		dst = append(dst, key...)
		var ok bool
		dst, ok = appendWSJSONFloat(dst, *p)
		return ok
	}
	if !appendFloatPtr(`,"x":`, ev.X) || !appendFloatPtr(`,"y":`, ev.Y) ||
		!appendFloatPtr(`,"nx":`, ev.NX) || !appendFloatPtr(`,"ny":`, ev.NY) ||
		!appendFloatPtr(`,"fromX":`, ev.FromX) || !appendFloatPtr(`,"fromY":`, ev.FromY) ||
		!appendFloatPtr(`,"fromNX":`, ev.FromNX) || !appendFloatPtr(`,"fromNY":`, ev.FromNY) ||
		!appendFloatPtr(`,"toX":`, ev.ToX) || !appendFloatPtr(`,"toY":`, ev.ToY) ||
		!appendFloatPtr(`,"toNX":`, ev.ToNX) || !appendFloatPtr(`,"toNY":`, ev.ToNY) {
		return dst, false
	}
	if ev.Button != "" {
		dst = append(dst, `,"button":`...)
		dst = appendWSJSONString(dst, ev.Button)
	}
	if ev.Buttons != 0 {
		dst = append(dst, `,"buttons":`...)
		dst = strconv.AppendUint(dst, uint64(ev.Buttons), 10)
	}
	if ev.ButtonsSet {
		dst = append(dst, `,"buttonsSet":true`...)
	}
	if ev.ClickCount != 0 {
		dst = append(dst, `,"clickCount":`...)
		dst = strconv.AppendInt(dst, int64(ev.ClickCount), 10)
	}
	appendFloatVal := func(key string, v float64) bool {
		if v == 0 {
			return true
		}
		dst = append(dst, key...)
		var ok bool
		dst, ok = appendWSJSONFloat(dst, v)
		return ok
	}
	if !appendFloatVal(`,"dx":`, ev.DX) || !appendFloatVal(`,"dy":`, ev.DY) ||
		!appendFloatVal(`,"deltaX":`, ev.DeltaX) || !appendFloatVal(`,"deltaY":`, ev.DeltaY) {
		return dst, false
	}
	if ev.ScrollUnit != "" {
		dst = append(dst, `,"scrollUnit":`...)
		dst = appendWSJSONString(dst, ev.ScrollUnit)
	}
	if ev.DirectionInverted != nil {
		if *ev.DirectionInverted {
			dst = append(dst, `,"directionInverted":true`...)
		} else {
			dst = append(dst, `,"directionInverted":false`...)
		}
	}
	if ev.Phase != "" {
		dst = append(dst, `,"phase":`...)
		dst = appendWSJSONString(dst, ev.Phase)
	}
	if ev.MomentumPhase != "" {
		dst = append(dst, `,"momentumPhase":`...)
		dst = appendWSJSONString(dst, ev.MomentumPhase)
	}
	if ev.Relative {
		dst = append(dst, `,"relative":true`...)
	}
	if ev.Gesture != "" {
		dst = append(dst, `,"gesture":`...)
		dst = appendWSJSONString(dst, ev.Gesture)
	}
	if !appendFloatVal(`,"scale":`, ev.Scale) || !appendFloatVal(`,"rotation":`, ev.Rotation) ||
		!appendFloatVal(`,"pressure":`, ev.Pressure) || !appendFloatVal(`,"tiltX":`, ev.TiltX) ||
		!appendFloatVal(`,"tiltY":`, ev.TiltY) {
		return dst, false
	}
	if ev.PointerType != "" {
		dst = append(dst, `,"pointerType":`...)
		dst = appendWSJSONString(dst, ev.PointerType)
	}
	if ev.Key != "" {
		dst = append(dst, `,"key":`...)
		dst = appendWSJSONString(dst, ev.Key)
	}
	if ev.Code != "" {
		dst = append(dst, `,"code":`...)
		dst = appendWSJSONString(dst, ev.Code)
	}
	if len(ev.Modifiers) > 0 {
		dst = append(dst, `,"modifiers":[`...)
		for i, m := range ev.Modifiers {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendWSJSONString(dst, m)
		}
		dst = append(dst, ']')
	}
	if ev.Shift {
		dst = append(dst, `,"shift":true`...)
	}
	if ev.Ctrl {
		dst = append(dst, `,"ctrl":true`...)
	}
	if ev.Alt {
		dst = append(dst, `,"alt":true`...)
	}
	if ev.Meta {
		dst = append(dst, `,"meta":true`...)
	}
	if ev.Text != "" {
		dst = append(dst, `,"text":`...)
		dst = appendWSJSONString(dst, ev.Text)
	}
	if ev.WindowID != "" {
		dst = append(dst, `,"windowId":`...)
		dst = appendWSJSONString(dst, ev.WindowID)
	}
	if ev.App != "" {
		dst = append(dst, `,"app":`...)
		dst = appendWSJSONString(dst, ev.App)
	}
	if ev.CoordSpace != "" {
		dst = append(dst, `,"coordSpace":`...)
		dst = appendWSJSONString(dst, ev.CoordSpace)
	}
	if ev.ImageWidth != 0 {
		dst = append(dst, `,"imageWidth":`...)
		dst = strconv.AppendInt(dst, int64(ev.ImageWidth), 10)
	}
	if ev.ImageHeight != 0 {
		dst = append(dst, `,"imageHeight":`...)
		dst = strconv.AppendInt(dst, int64(ev.ImageHeight), 10)
	}
	return append(dst, "}}"...), true
}

func appendCommandJSON(dst []byte, c Command) ([]byte, bool) {
	if len(c.Args) > 0 && !json.Valid(c.Args) {
		return dst, false
	}
	dst = append(dst, `{"callId":`...)
	dst = appendWSJSONString(dst, c.CallID)
	dst = append(dst, `,"action":`...)
	dst = appendWSJSONString(dst, c.Action)
	if len(c.Args) > 0 {
		dst = append(dst, `,"args":`...)
		dst = append(dst, c.Args...)
	}
	if c.TimeoutSec != 0 {
		dst = append(dst, `,"timeoutSec":`...)
		dst = strconv.AppendInt(dst, int64(c.TimeoutSec), 10)
	}
	return append(dst, '}'), true
}

func appendResultJSON(dst []byte, r Result) ([]byte, bool) {
	dst = append(dst, `{"callId":`...)
	dst = appendWSJSONString(dst, r.CallID)
	dst = append(dst, `,"nodeId":`...)
	dst = appendWSJSONString(dst, r.NodeID)
	dst = append(dst, `,"ok":`...)
	dst = strconv.AppendBool(dst, r.OK)
	if r.Output != "" {
		dst = append(dst, `,"output":`...)
		dst = appendWSJSONString(dst, r.Output)
	}
	if r.DataBase64 != "" {
		dst = append(dst, `,"dataBase64":`...)
		dst = appendWSJSONString(dst, r.DataBase64)
	}
	if r.MimeType != "" {
		dst = append(dst, `,"mimeType":`...)
		dst = appendWSJSONString(dst, r.MimeType)
	}
	if r.ExitCode != 0 {
		dst = append(dst, `,"exitCode":`...)
		dst = strconv.AppendInt(dst, int64(r.ExitCode), 10)
	}
	if r.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendWSJSONString(dst, r.Error)
	}
	if r.ErrorCode != "" {
		dst = append(dst, `,"errorCode":`...)
		dst = appendWSJSONString(dst, r.ErrorCode)
	}
	if r.ErrorPath != "" {
		dst = append(dst, `,"errorPath":`...)
		dst = appendWSJSONString(dst, r.ErrorPath)
	}
	if r.SavedPath != "" {
		dst = append(dst, `,"savedPath":`...)
		dst = appendWSJSONString(dst, r.SavedPath)
	}
	return append(dst, '}'), true
}

const wsFrameBufMaxCap = 64 << 10

var wsFrameBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512)
		return &b
	},
}

func wsFrameBuf(dst []byte, hint int) []byte {
	if dst != nil {
		return dst[:0]
	}
	return make([]byte, 0, hint)
}

func marshalWSFrame(frameType string, payload any) ([]byte, error) {
	return marshalWSFrameTo(nil, frameType, payload)
}

func marshalWSFrameTo(dst []byte, frameType string, payload any) ([]byte, error) {
	if isSafeWSJSONStringASCII(frameType) {
		switch p := payload.(type) {
		case nil:
			buf := wsFrameBuf(dst, 11+len(frameType))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `"}`...)
			return buf, nil
		case WSPingPayload:
			buf := wsFrameBuf(dst, 160+len(frameType))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendWSPingPayloadJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *WSPingPayload:
			if p != nil {
				buf := wsFrameBuf(dst, 160+len(frameType))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendWSPingPayloadJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		case AgentEvent:
			buf := wsFrameBuf(dst, 96+len(frameType)+len(p.TaskID)+len(p.Chunk)+len(p.Text))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendAgentEventJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *AgentEvent:
			if p != nil {
				buf := wsFrameBuf(dst, 96+len(frameType)+len(p.TaskID)+len(p.Chunk)+len(p.Text))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendAgentEventJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		case DesktopFastInputFrame:
			buf := wsFrameBuf(dst, 128+len(frameType)+len(p.Slot)+len(p.Event.Text))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendDesktopFastInputFrameJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *DesktopFastInputFrame:
			if p != nil {
				buf := wsFrameBuf(dst, 128+len(frameType)+len(p.Slot)+len(p.Event.Text))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendDesktopFastInputFrameJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		case Command:
			buf := wsFrameBuf(dst, 64+len(frameType)+len(p.CallID)+len(p.Action)+len(p.Args))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendCommandJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *Command:
			if p != nil {
				buf := wsFrameBuf(dst, 64+len(frameType)+len(p.CallID)+len(p.Action)+len(p.Args))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendCommandJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		case Result:
			buf := wsFrameBuf(dst, 96+len(frameType)+len(p.CallID)+len(p.NodeID)+len(p.Output)+len(p.DataBase64)+len(p.Error))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendResultJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *Result:
			if p != nil {
				buf := wsFrameBuf(dst, 96+len(frameType)+len(p.CallID)+len(p.NodeID)+len(p.Output)+len(p.DataBase64)+len(p.Error))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendResultJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		case ProjectSyncNotifyPayload:
			buf := wsFrameBuf(dst, 192+len(frameType)+len(p.ProjectID)+len(p.SourceNodeID)+len(p.RelayURL))
			buf = append(buf, `{"type":"`...)
			buf = append(buf, frameType...)
			buf = append(buf, `","payload":`...)
			if out, ok := appendProjectSyncNotifyPayloadJSON(buf, p); ok {
				return append(out, '}'), nil
			}
		case *ProjectSyncNotifyPayload:
			if p != nil {
				buf := wsFrameBuf(dst, 192+len(frameType)+len(p.ProjectID)+len(p.SourceNodeID)+len(p.RelayURL))
				buf = append(buf, `{"type":"`...)
				buf = append(buf, frameType...)
				buf = append(buf, `","payload":`...)
				if out, ok := appendProjectSyncNotifyPayloadJSON(buf, *p); ok {
					return append(out, '}'), nil
				}
			}
		}
	}
	return json.Marshal(wsWireFrame{Type: frameType, Payload: payload})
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
func (w *wsConn) writeBytesImmediate(ctx context.Context, b []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	return w.conn.Write(wctx, websocket.MessageText, b)
}
func isSafeWSJSONStringASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func internWSFrameType(b []byte) string {
	switch string(b) {
	case FrameHello:
		return FrameHello
	case FrameHelloAck:
		return FrameHelloAck
	case FramePing:
		return FramePing
	case FramePong:
		return FramePong
	case FrameRPCCall:
		return FrameRPCCall
	case FrameRPCResult:
		return FrameRPCResult
	case FrameAgentStart:
		return FrameAgentStart
	case FrameAgentSend:
		return FrameAgentSend
	case FrameAgentCancel:
		return FrameAgentCancel
	case FrameAgentEvent:
		return FrameAgentEvent
	case FrameAgentApprovalReq:
		return FrameAgentApprovalReq
	case FrameAgentApprovalResp:
		return FrameAgentApprovalResp
	case FrameAgentQuestionReq:
		return FrameAgentQuestionReq
	case FrameAgentQuestionResp:
		return FrameAgentQuestionResp
	case FrameProjectSyncNotify:
		return FrameProjectSyncNotify
	case FrameProjectSyncPushed:
		return FrameProjectSyncPushed
	case FrameUpdateAvailable:
		return FrameUpdateAvailable
	case FrameUpdateStatus:
		return FrameUpdateStatus
	case FrameNodeConfigUpdate:
		return FrameNodeConfigUpdate
	case FrameDiagLog:
		return FrameDiagLog
	case FrameDesktopVideoOpen:
		return FrameDesktopVideoOpen
	case FrameDesktopInput:
		return FrameDesktopInput
	default:
		return string(b)
	}
}

func skipWSJSONSpace(data []byte, i int) int {
	for i < len(data) {
		c := data[i]
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			break
		}
		i++
	}
	return i
}

func scanWSJSONStringEnd(data []byte, i int) (int, bool) {
	for i < len(data) {
		q := bytes.IndexByte(data[i:], '"')
		if q < 0 {
			return 0, false
		}
		seg := data[i : i+q]
		if bs := bytes.IndexByte(seg, '\\'); bs < 0 {
			for _, c := range seg {
				if c < 0x20 {
					return 0, false
				}
			}
			return i + q + 1, true
		} else {
			for _, c := range seg[:bs] {
				if c < 0x20 {
					return 0, false
				}
			}
			i += bs + 2
			if i > len(data) {
				return 0, false
			}
		}
	}
	return 0, false
}

// scanWSJSONValue scans one complete JSON value starting at i (already trimmed)
// and returns the index immediately after the value.
func scanWSJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		return scanWSJSONStringEnd(data, i+1)
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				end, ok := scanWSJSONStringEnd(data, i+1)
				if !ok {
					return 0, false
				}
				i = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		start := i
		for i < len(data) {
			c := data[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				break
			}
			i++
		}
		return i, i > start
	}
}

func parseWSJSONInt64(data []byte, i int) (int64, int, bool) {
	if i >= len(data) {
		return 0, i, false
	}
	neg := false
	if data[i] == '-' {
		neg = true
		i++
		if i >= len(data) {
			return 0, i, false
		}
	}
	if data[i] < '0' || data[i] > '9' {
		return 0, i, false
	}
	start := i
	var v uint64
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		if v > (math.MaxInt64/10)-1 {
			return 0, i, false
		}
		v = v*10 + uint64(data[i]-'0')
		i++
	}
	if i < len(data) && (data[i] == '.' || data[i] == 'e' || data[i] == 'E') {
		return 0, i, false
	}
	if i == start {
		return 0, i, false
	}
	if neg {
		return -int64(v), i, true
	}
	return int64(v), i, true
}

func parseWSJSONFloat64(data []byte, i int) (float64, int, bool) {
	if i >= len(data) {
		return 0, i, false
	}
	start := i
	if data[i] == '-' {
		i++
		if i >= len(data) {
			return 0, start, false
		}
	}
	if data[i] < '0' || data[i] > '9' {
		return 0, start, false
	}
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		i++
	}
	if i < len(data) && data[i] == '.' {
		i++
		if i >= len(data) || data[i] < '0' || data[i] > '9' {
			return 0, start, false
		}
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
	}
	if i < len(data) && (data[i] == 'e' || data[i] == 'E') {
		i++
		if i < len(data) && (data[i] == '+' || data[i] == '-') {
			i++
		}
		if i >= len(data) || data[i] < '0' || data[i] > '9' {
			return 0, start, false
		}
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
	}
	b := data[start:i]
	v, err := strconv.ParseFloat(unsafe.String(unsafe.SliceData(b), len(b)), 64)
	if err != nil {
		return 0, start, false
	}
	return v, i, true
}

func parseWSJSONBool(data []byte, i int) (bool, int, bool) {
	if i+4 <= len(data) && data[i] == 't' && data[i+1] == 'r' && data[i+2] == 'u' && data[i+3] == 'e' {
		return true, i + 4, true
	}
	if i+5 <= len(data) && data[i] == 'f' && data[i+1] == 'a' && data[i+2] == 'l' && data[i+3] == 's' && data[i+4] == 'e' {
		return false, i + 5, true
	}
	return false, i, false
}

func parseWSJSONSimpleString(data []byte, i int) ([]byte, int, bool) {
	if i >= len(data) || data[i] != '"' {
		return nil, i, false
	}
	valStart := i + 1
	q := bytes.IndexByte(data[valStart:], '"')
	if q < 0 {
		return nil, i, false
	}
	val := data[valStart : valStart+q]
	if bytes.IndexByte(val, '\\') >= 0 {
		return nil, i, false
	}
	for _, c := range val {
		if c < 0x20 {
			return nil, i, false
		}
	}
	return val, valStart + q + 1, true
}

func unmarshalWSPingPayload(data []byte) (WSPingPayload, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var dst WSPingPayload
		return dst, json.Unmarshal(data, &dst)
	}
	i = skipWSJSONSpace(data, i+1)
	var out WSPingPayload
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst WSPingPayload
		return dst, json.Unmarshal(data, &dst)
	}
	for {
		key, nextI, ok := parseWSJSONSimpleString(data, i)
		if !ok {
			var dst WSPingPayload
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, nextI)
		if i >= len(data) || data[i] != ':' {
			var dst WSPingPayload
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "ts":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.Timestamp, i = v, ni
		case "priorityTier":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.PriorityTier, i = string(val), ni
		case "priorityWeight":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.PriorityWeight, i = int(v), ni
		case "activeTaskCount":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			iv := int(v)
			out.ActiveTaskCount, i = &iv, ni
		case "onBattery":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.OnBattery, i = &b, ni
		case "harnessesProbed":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.HarnessesProbed, i = &b, ni
		case "embeddingWarm":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.EmbeddingWarm, i = &b, ni
		case "restrictWorkspaces":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			out.RestrictWorkspaces, i = &b, ni
		case "harnesses", "embeddingModels":
			var dst WSPingPayload
			return dst, json.Unmarshal(data, &dst)
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst WSPingPayload
				return dst, json.Unmarshal(data, &dst)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var dst WSPingPayload
			return dst, json.Unmarshal(data, &dst)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst WSPingPayload
		return dst, json.Unmarshal(data, &dst)
	}
}

func internDesktopInputKind(b []byte) string {
	switch string(b) {
	case "move":
		return "move"
	case "mouse_move":
		return "mouse_move"
	case "down":
		return "down"
	case "up":
		return "up"
	case "mouse_down":
		return "mouse_down"
	case "mouse_up":
		return "mouse_up"
	case "click":
		return "click"
	case "double_click":
		return "double_click"
	case "scroll":
		return "scroll"
	case "key_down":
		return "key_down"
	case "key_up":
		return "key_up"
	case "key":
		return "key"
	case "type":
		return "type"
	case "drag":
		return "drag"
	case "gesture":
		return "gesture"
	default:
		return string(b)
	}
}

func internDesktopButton(b []byte) string {
	switch string(b) {
	case "left":
		return "left"
	case "right":
		return "right"
	case "middle":
		return "middle"
	default:
		return string(b)
	}
}

func parseWSDesktopUnifiedInput(data []byte, i int) (desktop.UnifiedInput, int, bool) {
	var ev desktop.UnifiedInput
	i = skipWSJSONSpace(data, i)
	if i >= len(data) || data[i] != '{' {
		return ev, i, false
	}
	i = skipWSJSONSpace(data, i+1)
	if i < len(data) && data[i] == '}' {
		return ev, i + 1, true
	}
	for {
		key, nextI, ok := parseWSJSONSimpleString(data, i)
		if !ok {
			return ev, i, false
		}
		i = skipWSJSONSpace(data, nextI)
		if i >= len(data) || data[i] != ':' {
			return ev, i, false
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "kind":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Kind, i = internDesktopInputKind(val), ni
		case "x":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.X, i = &v, ni
		case "y":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Y, i = &v, ni
		case "nx":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.NX, i = &v, ni
		case "ny":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.NY, i = &v, ni
		case "fromX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.FromX, i = &v, ni
		case "fromY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.FromY, i = &v, ni
		case "fromNX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.FromNX, i = &v, ni
		case "fromNY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.FromNY, i = &v, ni
		case "toX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ToX, i = &v, ni
		case "toY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ToY, i = &v, ni
		case "toNX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ToNX, i = &v, ni
		case "toNY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ToNY, i = &v, ni
		case "button":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Button, i = internDesktopButton(val), ni
		case "buttons":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok || v < 0 || v > math.MaxUint8 {
				return ev, i, false
			}
			ev.Buttons, i = uint8(v), ni
		case "buttonsSet":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ButtonsSet, i = b, ni
		case "clickCount":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ClickCount, i = int(v), ni
		case "dx":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.DX, i = v, ni
		case "dy":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.DY, i = v, ni
		case "deltaX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.DeltaX, i = v, ni
		case "deltaY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.DeltaY, i = v, ni
		case "scrollUnit":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			switch string(val) {
			case "pixel":
				ev.ScrollUnit = "pixel"
			case "line":
				ev.ScrollUnit = "line"
			default:
				ev.ScrollUnit = string(val)
			}
			i = ni
		case "directionInverted":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			v := b
			ev.DirectionInverted, i = &v, ni
		case "phase":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			switch string(val) {
			case "none":
				ev.Phase = "none"
			case "may_begin":
				ev.Phase = "may_begin"
			case "began":
				ev.Phase = "began"
			case "changed":
				ev.Phase = "changed"
			case "ended":
				ev.Phase = "ended"
			case "cancelled":
				ev.Phase = "cancelled"
			default:
				ev.Phase = string(val)
			}
			i = ni
		case "momentumPhase":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			switch string(val) {
			case "none":
				ev.MomentumPhase = "none"
			case "began":
				ev.MomentumPhase = "began"
			case "changed":
				ev.MomentumPhase = "changed"
			case "ended":
				ev.MomentumPhase = "ended"
			case "cancelled":
				ev.MomentumPhase = "cancelled"
			default:
				ev.MomentumPhase = string(val)
			}
			i = ni
		case "relative":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Relative, i = b, ni
		case "gesture":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Gesture, i = string(val), ni
		case "scale":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Scale, i = v, ni
		case "rotation":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Rotation, i = v, ni
		case "pressure":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Pressure, i = v, ni
		case "tiltX":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.TiltX, i = v, ni
		case "tiltY":
			v, ni, ok := parseWSJSONFloat64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.TiltY, i = v, ni
		case "pointerType":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			switch string(val) {
			case "mouse":
				ev.PointerType = "mouse"
			case "touch":
				ev.PointerType = "touch"
			case "pen":
				ev.PointerType = "pen"
			default:
				ev.PointerType = string(val)
			}
			i = ni
		case "key":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Key, i = string(val), ni
		case "code":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Code, i = string(val), ni
		case "shift":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Shift, i = b, ni
		case "ctrl":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Ctrl, i = b, ni
		case "alt":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Alt, i = b, ni
		case "meta":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Meta, i = b, ni
		case "text":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.Text, i = string(val), ni
		case "windowId":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.WindowID, i = string(val), ni
		case "app":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			ev.App, i = string(val), ni
		case "coordSpace":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return ev, i, false
			}
			switch string(val) {
			case "logical":
				ev.CoordSpace = "logical"
			case "window_logical":
				ev.CoordSpace = "window_logical"
			case "screenshot_pixel":
				ev.CoordSpace = "screenshot_pixel"
			default:
				ev.CoordSpace = string(val)
			}
			i = ni
		case "imageWidth":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ImageWidth, i = int(v), ni
		case "imageHeight":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				return ev, i, false
			}
			ev.ImageHeight, i = int(v), ni
		case "modifiers":
			return ev, i, false
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				return ev, i, false
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			return ev, i, false
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' {
			return ev, i + 1, true
		}
		return ev, i, false
	}
}

func unmarshalDesktopFastInputFrame(data []byte) (DesktopFastInputFrame, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var dst DesktopFastInputFrame
		return dst, json.Unmarshal(data, &dst)
	}
	i = skipWSJSONSpace(data, i+1)
	var out DesktopFastInputFrame
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst DesktopFastInputFrame
		return dst, json.Unmarshal(data, &dst)
	}
	for {
		key, nextI, ok := parseWSJSONSimpleString(data, i)
		if !ok {
			var dst DesktopFastInputFrame
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, nextI)
		if i >= len(data) || data[i] != ':' {
			var dst DesktopFastInputFrame
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "slot":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst DesktopFastInputFrame
				return dst, json.Unmarshal(data, &dst)
			}
			out.Slot, i = string(val), ni
		case "event":
			ev, ni, ok := parseWSDesktopUnifiedInput(data, i)
			if !ok {
				var dst DesktopFastInputFrame
				return dst, json.Unmarshal(data, &dst)
			}
			out.Event, i = ev, ni
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst DesktopFastInputFrame
				return dst, json.Unmarshal(data, &dst)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var dst DesktopFastInputFrame
			return dst, json.Unmarshal(data, &dst)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst DesktopFastInputFrame
		return dst, json.Unmarshal(data, &dst)
	}
}

func unmarshalCommand(data []byte) (Command, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var dst Command
		return dst, json.Unmarshal(data, &dst)
	}
	i = skipWSJSONSpace(data, i+1)
	var out Command
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst Command
		return dst, json.Unmarshal(data, &dst)
	}
	for {
		key, nextI, ok := parseWSJSONSimpleString(data, i)
		if !ok {
			var dst Command
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, nextI)
		if i >= len(data) || data[i] != ':' {
			var dst Command
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "callId":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Command
				return dst, json.Unmarshal(data, &dst)
			}
			out.CallID, i = string(val), ni
		case "action":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Command
				return dst, json.Unmarshal(data, &dst)
			}
			out.Action, i = string(val), ni
		case "args":
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst Command
				return dst, json.Unmarshal(data, &dst)
			}
			out.Args, i = json.RawMessage(data[i:end:end]), end
		case "timeoutSec":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				var dst Command
				return dst, json.Unmarshal(data, &dst)
			}
			out.TimeoutSec, i = int(v), ni
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst Command
				return dst, json.Unmarshal(data, &dst)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var dst Command
			return dst, json.Unmarshal(data, &dst)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst Command
		return dst, json.Unmarshal(data, &dst)
	}
}

func unmarshalRPCResult(data []byte) (Result, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var dst Result
		return dst, json.Unmarshal(data, &dst)
	}
	i = skipWSJSONSpace(data, i+1)
	var out Result
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst Result
		return dst, json.Unmarshal(data, &dst)
	}
	for {
		key, nextI, ok := parseWSJSONSimpleString(data, i)
		if !ok {
			var dst Result
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, nextI)
		if i >= len(data) || data[i] != ':' {
			var dst Result
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "callId":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.CallID, i = string(val), ni
		case "nodeId":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.NodeID, i = string(val), ni
		case "ok":
			b, ni, ok := parseWSJSONBool(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.OK, i = b, ni
		case "output":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.Output, i = string(val), ni
		case "dataBase64":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.DataBase64, i = string(val), ni
		case "mimeType":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.MimeType, i = string(val), ni
		case "exitCode":
			v, ni, ok := parseWSJSONInt64(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.ExitCode, i = int(v), ni
		case "error":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.Error, i = string(val), ni
		case "errorCode":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.ErrorCode, i = string(val), ni
		case "errorPath":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.ErrorPath, i = string(val), ni
		case "savedPath":
			val, ni, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			out.SavedPath, i = string(val), ni
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst Result
				return dst, json.Unmarshal(data, &dst)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var dst Result
			return dst, json.Unmarshal(data, &dst)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst Result
		return dst, json.Unmarshal(data, &dst)
	}
}

func marshalRawWSFrame(frame WSFrame) ([]byte, error) {
	return appendRawWSFrameTo(nil, frame, false)
}

func appendRawWSFrameTo(dst []byte, frame WSFrame, trustValidJSON bool) ([]byte, error) {
	if !isSafeWSJSONStringASCII(frame.Type) {
		return json.Marshal(frame)
	}
	if len(frame.Payload) == 0 {
		buf := wsFrameBuf(dst, 11+len(frame.Type))
		buf = append(buf, `{"type":"`...)
		buf = append(buf, frame.Type...)
		buf = append(buf, `"}`...)
		return buf, nil
	}
	if !trustValidJSON && !json.Valid(frame.Payload) {
		return json.Marshal(frame)
	}
	buf := wsFrameBuf(dst, 22+len(frame.Type)+len(frame.Payload))
	buf = append(buf, `{"type":"`...)
	buf = append(buf, frame.Type...)
	buf = append(buf, `","payload":`...)
	buf = append(buf, frame.Payload...)
	buf = append(buf, '}')
	return buf, nil
}

func unmarshalWSFrame(data []byte) (WSFrame, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var dst WSFrame
		return dst, json.Unmarshal(data, &dst)
	}
	i = skipWSJSONSpace(data, i+1)
	var out WSFrame
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst WSFrame
		return dst, json.Unmarshal(data, &dst)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var dst WSFrame
			return dst, json.Unmarshal(data, &dst)
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				var dst WSFrame
				return dst, json.Unmarshal(data, &dst)
			}
			i++
		}
		if i >= len(data) {
			var dst WSFrame
			return dst, json.Unmarshal(data, &dst)
		}
		key := data[keyStart:i]
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) || data[i] != ':' {
			var dst WSFrame
			return dst, json.Unmarshal(data, &dst)
		}
		i = skipWSJSONSpace(data, i+1)
		switch string(key) {
		case "type":
			if i >= len(data) || data[i] != '"' {
				var dst WSFrame
				return dst, json.Unmarshal(data, &dst)
			}
			valStart := i + 1
			i = valStart
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					var dst WSFrame
					return dst, json.Unmarshal(data, &dst)
				}
				i++
			}
			if i >= len(data) {
				var dst WSFrame
				return dst, json.Unmarshal(data, &dst)
			}
			out.Type = internWSFrameType(data[valStart:i])
			i++
		case "payload":
			valStart := i
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst WSFrame
				return dst, json.Unmarshal(data, &dst)
			}
			out.Payload = data[valStart:end]
			i = end
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var dst WSFrame
				return dst, json.Unmarshal(data, &dst)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var dst WSFrame
			return dst, json.Unmarshal(data, &dst)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var dst WSFrame
		return dst, json.Unmarshal(data, &dst)
	}
}

func (w *wsConn) writeRawFrameImmediate(ctx context.Context, frame WSFrame) error {
	bp := wsFrameBufPool.Get().(*[]byte)
	b, err := appendRawWSFrameTo(*bp, frame, false)
	if err != nil {
		if cap(*bp) <= wsFrameBufMaxCap {
			*bp = (*bp)[:0]
			wsFrameBufPool.Put(bp)
		}
		return err
	}
	err = w.writeBytesImmediate(ctx, b)
	if cap(b) <= wsFrameBufMaxCap {
		*bp = b[:0]
		wsFrameBufPool.Put(bp)
	}
	return err
}
func (w *wsConn) writeFrameImmediate(ctx context.Context, frameType string, payload any) error {
	bp := wsFrameBufPool.Get().(*[]byte)
	b, err := marshalWSFrameTo(*bp, frameType, payload)
	if err != nil {
		if cap(*bp) <= wsFrameBufMaxCap {
			*bp = (*bp)[:0]
			wsFrameBufPool.Put(bp)
		}
		return err
	}
	err = w.writeBytesImmediate(ctx, b)
	if cap(b) <= wsFrameBufMaxCap {
		*bp = b[:0]
		wsFrameBufPool.Put(bp)
	}
	return err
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
	if w.readyCh != nil {
		select {
		case <-w.readyCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return w.writeFrameImmediate(ctx, frameType, payload)
}
func (w *wsConn) writeBytes(ctx context.Context, b []byte) error {
	if w.readyCh != nil {
		select {
		case <-w.readyCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return w.writeBytesImmediate(ctx, b)
}
func (w *wsConn) readFrame(ctx context.Context) (WSFrame, error) {
	_, data, err := w.conn.Read(ctx)
	if err != nil {
		return WSFrame{}, err
	}
	frame, err := unmarshalWSFrame(data)
	if err != nil {
		return WSFrame{}, fmt.Errorf("invalid ws frame: %w", err)
	}
	return frame, nil
}
func (w *wsConn) closeNormal(reason string) { _ = w.conn.Close(websocket.StatusNormalClosure, reason) }
func (r *Registry) ServeWS(ctx context.Context, rawConn *websocket.Conn) {
	r.ServeWSWithAuth(ctx, rawConn, NodeAuth{})
}

type pendingPromptFrame struct {
	taskID    string
	frame     WSFrame
	wire      []byte
	expiresAt time.Time
}

var registryPendingPromptStore = struct {
	mu    sync.Mutex
	byReg map[*Registry]map[string][]pendingPromptFrame
}{byReg: make(map[*Registry]map[string][]pendingPromptFrame)}

func (r *Registry) retainPendingPromptFrameLocked(nodeID, taskID string, frame WSFrame, wire []byte, grace time.Duration) {
	ttl := grace + pendingPromptGraceBuffer
	zzIf(grace <= 0, func() { ttl = defaultDisconnectGracePeriod + pendingPromptGraceBuffer })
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
		zzIf(now.Before(pf.expiresAt), func() { kept = append(kept, pf) })
	}
	kept = append(kept, pendingPromptFrame{taskID: taskID, frame: frame, wire: wire, expiresAt: exp})
	zzIf(len(kept) > maxPendingPromptFramesPerNode, func() { kept = append([]pendingPromptFrame(nil), kept[len(kept)-maxPendingPromptFramesPerNode:]...) })
	byNode[nodeID] = kept
	registryPendingPromptStore.mu.Unlock()
	time.AfterFunc(ttl+50*time.Millisecond, func() { r.pruneExpiredPendingPrompts(nodeID) })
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
		if task := r.agentTasks[pf.taskID]; task == nil || task.nodeID != nodeID || !task.running {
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
		zzIf(now.Before(pf.expiresAt), func() { combined = append(combined, pf) })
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
		zzIf(len(byNode) == 0, func() { delete(registryPendingPromptStore.byReg, r) })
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
		if task := r.agentTasks[pf.taskID]; task == nil || task.nodeID != nodeID || !task.running {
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
			zzIf(pf.taskID != taskID, func() { kept = append(kept, pf) })
		}
		if len(kept) == 0 {
			delete(byNode, nodeID)
		} else {
			byNode[nodeID] = kept
		}
	}
	zzIf(len(byNode) == 0, func() { delete(registryPendingPromptStore.byReg, r) })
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
		zzIf(len(byNode) == 0, func() { delete(registryPendingPromptStore.byReg, r) })
		return
	}
	kept := cur[:0]
	for _, pf := range cur {
		zzIf(now.Before(pf.expiresAt), func() { kept = append(kept, pf) })
	}
	if len(kept) == 0 {
		delete(byNode, nodeID)
	} else {
		byNode[nodeID] = kept
	}
	zzIf(len(byNode) == 0, func() { delete(registryPendingPromptStore.byReg, r) })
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
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{OK: false, ProtocolVersion: protocol.CurrentProtocol, Error: "expected hello frame"})
		_ = rawConn.Close(websocket.StatusPolicyViolation, "expected hello")
		return
	}
	var hello WSHelloPayload
	if err := json.Unmarshal(firstFrame.Payload, &hello); err != nil {
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{OK: false, ProtocolVersion: protocol.CurrentProtocol, Error: "invalid hello payload"})
		_ = rawConn.Close(websocket.StatusPolicyViolation, "invalid hello")
		return
	}
	nodeID, prevWS, info, orphanedTasks, pendingPrompts, hooks, changed, err := r.registerWSNode(hello, wsc, auth)
	if err != nil {
		_ = wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{OK: false, ProtocolVersion: protocol.CurrentProtocol, Error: err.Error()})
		_ = rawConn.Close(websocket.StatusPolicyViolation, err.Error())
		return
	}
	if prevWS != nil && prevWS != wsc {
		go prevWS.closeNormal("replaced by new connection")
	}
	r.mu.RLock()
	graceSec := int(r.disconnectGracePeriod.Seconds())
	r.mu.RUnlock()
	offer := r.currentUpdateOffer()
	if err := wsc.writeFrameImmediate(ctx, FrameHelloAck, WSHelloAckPayload{OK: true, NodeID: nodeID, ProtocolVersion: protocol.CurrentProtocol, Version: offer.Version, MinNodeVersion: offer.MinNodeVersion, CompatStatus: info.CompatStatus, RequiredVersion: info.RequiredVersion, UpdateOffer: &offer, Capabilities: protocol.NormalizeCapabilities([]string{protocol.CapNodeWS, protocol.CapNodeAgentExec, protocol.CapNodeWorkspaces, protocol.CapNodeProjectSync, protocol.CapNodeWorktrees, protocol.CapNodeSelfUpdate, protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup}), GracePeriodSec: graceSec}); err != nil {
		r.requeuePendingPromptFrames(nodeID, pendingPrompts)
		r.handleWSDisconnect(nodeID, wsc)
		return
	}
	wsc.markReady()
	for i, pf := range pendingPrompts {
		var werr error
		if len(pf.wire) > 0 {
			werr = wsc.writeBytes(ctx, pf.wire)
		} else {
			werr = wsc.writeRawFrame(ctx, pf.frame)
		}
		if werr != nil {
			r.requeuePendingPromptFrames(nodeID, pendingPrompts[i:])
			r.handleWSDisconnect(nodeID, wsc)
			return
		}
	}
	zzIf(changed, func() { r.notify() })
	for _, task := range orphanedTasks {
		if task.cb.OnEvent != nil {
			task.cb.OnEvent(AgentEvent{TaskID: task.taskID, DispatchSeq: task.dispatchSeq, Type: AgentEventError, Error: "remote task lost after node reconnect"})
		}
	}
	if hooks.OnNodeReconnected != nil {
		go hooks.OnNodeReconnected(nodeID, info, append([]string(nil), hello.ActiveTaskIDs...))
	}
	r.emitNodeDiagLog(nodeID, info.Name, []diaglog.Entry{{Level: "info", Category: "node", Message: "node ws connected", Fields: map[string]string{"os": info.OS, "version": info.Version}}})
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
	zzIf(limit <= 0, func() { limit = 16 })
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
				if _, _, _, _, latePrompts, _, chg, uerr := r.registerWSNode(upd, wsc, auth); uerr == nil {
					for i, pf := range latePrompts {
						var werr error
						if len(pf.wire) > 0 {
							werr = wsc.writeBytes(connCtx, pf.wire)
						} else {
							werr = wsc.writeRawFrame(connCtx, pf.frame)
						}
						if werr != nil {
							r.requeuePendingPromptFrames(nodeID, latePrompts[i:])
							return
						}
					}
					zzIf(chg, func() { r.notify() })
				}
			}
		case FramePing:
			if p, err := unmarshalWSPingPayload(frame.Payload); err == nil {
				zzIf(r.applyWSHeartbeat(nodeID, wsc, p, false), func() { r.notify() })
				_ = wsc.writeFrame(connCtx, FramePong, WSPingPayload{Timestamp: p.Timestamp})
			} else {
				_ = wsc.writeFrame(connCtx, FramePong, WSPingPayload{})
			}
		case FramePong:
			if p, err := unmarshalWSPingPayload(frame.Payload); err == nil {
				zzIf(r.applyWSHeartbeat(nodeID, wsc, p, true), func() { r.notify() })
			}
		case FrameRPCResult:
			if res, err := unmarshalRPCResult(frame.Payload); err == nil {
				res.NodeID = nodeID
				r.DeliverFromNode(nodeID, res)
			}
		case FrameAgentEvent:
			if evt, err := unmarshalAgentEvent(frame.Payload); err == nil {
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
					_ = wsc.writeFrame(connCtx, FrameAgentApprovalResp, AgentApprovalResponse{RequestID: req.RequestID, TaskID: req.TaskID, Error: "too many concurrent approval prompts", Response: harness.PermissionResponse{Decision: "reject", Reason: "too many concurrent approval prompts"}})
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
					_ = wsc.writeFrame(connCtx, FrameAgentQuestionResp, AgentQuestionResponse{RequestID: req.RequestID, TaskID: req.TaskID, Error: "too many concurrent question prompts", Response: harness.QuestionResponse{Cancelled: true, Message: "too many concurrent question prompts"}})
				}
			}
		case FrameProjectSyncPushed:
			var pushed ProjectSyncPushedPayload
			if json.Unmarshal(frame.Payload, &pushed) == nil && strings.TrimSpace(pushed.ProjectID) != "" {
				pushed.ProjectID, pushed.NodeID = strings.TrimSpace(pushed.ProjectID), nodeID
				r.mu.RLock()
				hook := r.hooks.OnProjectSyncPushed
				r.mu.RUnlock()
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
					if nextSt := strings.TrimSpace(upd.State); e.info.UpdateState != nextSt {
						e.info.UpdateState, changed = nextSt, true
					}
				}
				r.mu.Unlock()
				zzIf(changed, func() { r.notify() })
			}
		case FrameDiagLog:
			var payload DiagLogPayload
			if json.Unmarshal(frame.Payload, &payload) == nil && len(payload.Entries) > 0 {
				r.mu.RLock()
				nodeName := nodeID
				if e, ok := r.nodes[nodeID]; ok && strings.TrimSpace(e.info.Name) != "" {
					nodeName = strings.TrimSpace(e.info.Name)
				}
				r.mu.RUnlock()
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
	name, perms, proto, caps, ver, now := cmp.Or(strings.TrimSpace(hello.Name), id), ValidPerms(hello.Permissions), protocol.NormalizeProtocol(hello.ProtocolVersion), protocol.NormalizeCapabilities(append(append([]string(nil), hello.Capabilities...), protocol.CapNodeWS)), strings.TrimSpace(hello.Version), time.Now()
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
	zzIf(e.activeTasks == nil, func() { e.activeTasks = make(map[string]struct{}) })
	wasConnected, wasInGrace, prevWS := isConnectedLocked(e, now), e.inGrace, e.ws
	if e.offlineTimer != nil {
		e.offlineTimer.Stop()
		e.offlineTimer = nil
	}
	if e.graceTimer != nil {
		e.graceTimer.Stop()
		e.graceTimer = nil
	}
	e.inGrace, e.ws, e.transport = false, wsc, "ws"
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
		e.reportedPriorityTier, e.reportedPriorityWeight, e.priorityOverride = prioTier, prioWeight, false
	}
	reportedActive := hello.ActiveTaskCount
	zzIf(reportedActive < len(hello.ActiveTaskIDs), func() { reportedActive = len(hello.ActiveTaskIDs) })
	reportedActive = max(reportedActive, 0)
	compat, installKind, updateState := protocol.EvaluateNodeCompat(ver, protocol.AppVersion, protocol.MinNodeVersion), strings.TrimSpace(hello.InstallKind), strings.TrimSpace(hello.UpdateState)
	changed := !ok || !wasConnected || wasInGrace || e.info.Name != name || e.info.OS != hello.OS || e.info.Arch != hello.Arch || e.info.Hostname != hello.Hostname || e.info.HomeDir != hello.HomeDir || e.info.PriorityTier != prioTier || e.info.PriorityWeight != prioWeight || e.info.OnBattery != hello.OnBattery || e.info.ProtocolVersion != proto || e.info.Version != ver || e.info.InstallKind != installKind || e.info.SelfUpdateSupported != hello.SelfUpdateSupported || e.info.UpdateState != updateState || e.info.CompatStatus != compat.Status || e.info.CompatReason != compat.Reason || e.info.RequiredVersion != compat.RequiredVersion ||
		e.info.MaxPermissionMode != maxPerm ||
		!slices.Equal(e.info.Capabilities, caps) ||
		!slices.Equal(e.info.Permissions, perms) ||
		!equalNodeHarnesses(e.info.Harnesses, hello.Harnesses) ||
		!equalNodeWorkspaces(e.info.Workspaces, hello.Workspaces) ||
		e.info.RestrictWorkspaces != hello.RestrictWorkspaces ||
		e.info.MeshPeerID != strings.TrimSpace(hello.MeshPeerID) ||
		!slices.Equal(e.info.MeshListenAddrs, hello.MeshListenAddrs) ||
		!slices.Equal(e.info.EmbeddingModels, hello.EmbeddingModels) ||
		e.info.EmbeddingWarm != hello.EmbeddingWarm
	e.reportedActiveTasks = reportedActive
	e.info = NodeInfo{ID: id, Name: name, OS: hello.OS, Arch: hello.Arch, Hostname: hello.Hostname, HomeDir: hello.HomeDir, PriorityTier: prioTier, PriorityWeight: prioWeight, ActiveTaskCount: reportedActive, OnBattery: hello.OnBattery, Permissions: perms, ProtocolVersion: proto, Capabilities: caps, Version: ver, InstallKind: installKind, SelfUpdateSupported: hello.SelfUpdateSupported, UpdateState: updateState, CompatStatus: compat.Status, CompatReason: compat.Reason, RequiredVersion: compat.RequiredVersion, Harnesses: append([]NodeHarnessInfo(nil), hello.Harnesses...), HarnessesProbed: hello.HarnessesProbed, Workspaces: cloneNodeWorkspaces(hello.Workspaces), RestrictWorkspaces: hello.RestrictWorkspaces, MaxPermissionMode: maxPerm, ActiveTaskIDs: append([]string(nil), hello.ActiveTaskIDs...), MeshPeerID: strings.TrimSpace(hello.MeshPeerID), MeshListenAddrs: append([]string(nil), hello.MeshListenAddrs...), EmbeddingModels: append([]string(nil), hello.EmbeddingModels...), EmbeddingWarm: hello.EmbeddingWarm, VirtualScreens: append([]NodeVirtualScreen(nil), hello.VirtualScreens...)}
	e.connected = true
	e.setLastSeen(now)
	r.refreshMeshPeerCountLocked()
	var orphaned []*agentTaskEntry
	reported := make(map[string]bool, len(hello.ActiveTaskIDs))
	for _, tid := range hello.ActiveTaskIDs {
		zzIf(tid != "", func() { reported[tid] = true })
	}
	for tid, task := range r.agentTasks {
		if task.nodeID != id || reported[tid] {
			continue
		}
		delete(e.activeTasks, tid)
		delete(r.agentTasks, tid)
		if task.running {
			task.running = false
			zzIf(task.cancel != nil, func() { task.cancel() })
			orphaned = append(orphaned, task)
		}
	}
	for tid := range e.activeTasks {
		zzIf(!reported[tid], func() { delete(e.activeTasks, tid) })
	}
	pendingPrompts := r.takePendingPromptFramesLocked(id)
	return id, prevWS, snapshotInfoLocked(e, now), orphaned, pendingPrompts, r.hooks, changed, nil
}
const wsTouchThrottleInterval = 500 * time.Millisecond

func (r *Registry) touchWSNode(nodeID string, wsc *wsConn) {
	now := time.Now()
	nowNano := now.UnixNano()
	if wsc != nil {
		prev := wsc.lastTouchUnixNano.Load()
		if prev > 0 && nowNano-prev < int64(wsTouchThrottleInterval) {
			return
		}
		if !wsc.lastTouchUnixNano.CompareAndSwap(prev, nowNano) {
			return
		}
	}
	r.mu.Lock()
	if e, ok := r.nodes[nodeID]; ok && e.ws == wsc {
		e.setLastSeen(now)
	}
	r.mu.Unlock()
}
func (r *Registry) applyWSHeartbeat(nodeID string, wsc *wsConn, p WSPingPayload, measureRTT bool) bool {
	now := time.Now()
	trimmedTier := strings.TrimSpace(p.PriorityTier)
	hasPriorityUpdate := trimmedTier != "" || p.PriorityWeight > 0
	rttUpdate := -1
	if measureRTT && p.Timestamp > 0 {
		if rtt := int(now.UnixMilli() - p.Timestamp); rtt >= 0 && rtt < 60000 {
			rttUpdate = rtt
		}
	}

	// Fast path: check under RLock if nothing needs mutation so steady-state
	// heartbeats avoid taking the exclusive write lock.
	r.mu.RLock()
	e, ok := r.nodes[nodeID]
	if !ok || e.ws != wsc {
		r.mu.RUnlock()
		return false
	}
	needsWrite := false
	if rttUpdate >= 0 && e.rttMs != rttUpdate {
		needsWrite = true
	}
	if !needsWrite && hasPriorityUpdate {
		tier := e.reportedPriorityTier
		if trimmedTier != "" {
			tier = protocol.EffectivePriorityTier(trimmedTier)
		} else {
			tier = protocol.EffectivePriorityTier(tier)
		}
		weight := protocol.EffectivePriorityWeight(tier, p.PriorityWeight)
		if !e.priorityOverride || tier != e.reportedPriorityTier || weight != e.reportedPriorityWeight {
			if e.reportedPriorityTier != tier || e.reportedPriorityWeight != weight || e.priorityOverride || e.info.PriorityTier != tier || e.info.PriorityWeight != weight {
				needsWrite = true
			}
		}
	}
	if !needsWrite && p.ActiveTaskCount != nil {
		if cnt := max(*p.ActiveTaskCount, 0); e.reportedActiveTasks != cnt {
			needsWrite = true
		}
	}
	if !needsWrite && p.OnBattery != nil && e.info.OnBattery != *p.OnBattery {
		needsWrite = true
	}
	if !needsWrite {
		if p.HarnessesProbed != nil && *p.HarnessesProbed {
			if !e.info.HarnessesProbed || !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
				needsWrite = true
			}
		} else if len(p.Harnesses) > 0 && !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
			needsWrite = true
		}
	}
	if !needsWrite {
		if p.EmbeddingWarm != nil {
			if e.info.EmbeddingWarm != *p.EmbeddingWarm || !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
				needsWrite = true
			}
		} else if len(p.EmbeddingModels) > 0 && !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
			needsWrite = true
		}
	}
	if !needsWrite && p.RestrictWorkspaces != nil && e.info.RestrictWorkspaces != *p.RestrictWorkspaces {
		needsWrite = true
	}
	r.mu.RUnlock()
	if !needsWrite {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok = r.nodes[nodeID]
	if !ok || e.ws != wsc {
		return false
	}
	changed := false
	if rttUpdate >= 0 {
		e.rttMs = rttUpdate
	}
	if hasPriorityUpdate {
		tier := e.reportedPriorityTier
		if trimmedTier != "" {
			tier = protocol.EffectivePriorityTier(trimmedTier)
		} else {
			tier = protocol.EffectivePriorityTier(tier)
		}
		if weight := protocol.EffectivePriorityWeight(tier, p.PriorityWeight); !e.priorityOverride || tier != e.reportedPriorityTier || weight != e.reportedPriorityWeight {
			e.reportedPriorityTier, e.reportedPriorityWeight, e.priorityOverride = tier, weight, false
			if e.info.PriorityTier != tier || e.info.PriorityWeight != weight {
				e.info.PriorityTier, e.info.PriorityWeight, changed = tier, weight, true
			}
		}
	}
	if p.ActiveTaskCount != nil {
		cnt := *p.ActiveTaskCount
		if cnt = max(cnt, 0); e.reportedActiveTasks != cnt {
			e.reportedActiveTasks, e.info.ActiveTaskCount = cnt, cnt
		}
	}
	if p.OnBattery != nil && e.info.OnBattery != *p.OnBattery {
		e.info.OnBattery, changed = *p.OnBattery, true
	}
	if p.HarnessesProbed != nil && *p.HarnessesProbed {
		if !e.info.HarnessesProbed || !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
			e.info.HarnessesProbed, e.info.Harnesses, changed = true, append([]NodeHarnessInfo(nil), p.Harnesses...), true
		}
	} else if len(p.Harnesses) > 0 && !equalNodeHarnesses(e.info.Harnesses, p.Harnesses) {
		e.info.Harnesses, changed = append([]NodeHarnessInfo(nil), p.Harnesses...), true
	}
	if p.EmbeddingWarm != nil {
		if e.info.EmbeddingWarm != *p.EmbeddingWarm {
			e.info.EmbeddingWarm, changed = *p.EmbeddingWarm, true
		}
		if !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
			e.info.EmbeddingModels, changed = append([]string(nil), p.EmbeddingModels...), true
		}
	} else if len(p.EmbeddingModels) > 0 && !slices.Equal(e.info.EmbeddingModels, p.EmbeddingModels) {
		e.info.EmbeddingModels, changed = append([]string(nil), p.EmbeddingModels...), true
	}
	if p.RestrictWorkspaces != nil && e.info.RestrictWorkspaces != *p.RestrictWorkspaces {
		e.info.RestrictWorkspaces, changed = *p.RestrictWorkspaces, true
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
	grace, activeTaskCount, nodeName := r.disconnectGracePeriod, len(e.activeTasks), e.info.Name
	hasActiveTasks := activeTaskCount > 0
	var lostTasks []*agentTaskEntry
	var offlineHook func(string, []string)
	var notifyChange bool
	var wentOffline bool
	if hasActiveTasks && grace > 0 {
		e.inGrace, e.connected = true, true
		zzIf(e.graceTimer != nil, func() { e.graceTimer.Stop() })
		e.graceTimer = time.AfterFunc(grace, func() { r.expireGrace(nodeID, e) })
		notifyChange = true
	} else {
		e.inGrace, e.reportedActiveTasks = false, 0
		if e.activePolls == 0 {
			wentOffline = e.connected
			notifyChange, e.connected = e.connected, false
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
	r.notifyLostTasks(nodeID, lostTasks, offlineHook, wentOffline, "remote device node disconnected")
	discLevel := "info"
	if activeTaskCount > 0 {
		discLevel = "warn"
	}
	r.emitNodeDiagLog(nodeID, nodeName, []diaglog.Entry{{Level: discLevel, Category: "node", Message: "node ws disconnected", Fields: map[string]string{"inGrace": fmt.Sprintf("%t", hasActiveTasks && grace > 0), "activeTasks": fmt.Sprintf("%d", activeTaskCount)}}})
	zzIf(notifyChange, func() { r.notify() })
}
func (r *Registry) expireGrace(nodeID string, targetEntry *nodeEntry) {
	r.mu.Lock()
	e, ok := r.nodes[nodeID]
	if !ok || e != targetEntry || !e.inGrace || e.ws != nil {
		r.mu.Unlock()
		return
	}
	e.inGrace, e.graceTimer, e.connected = false, nil, false
	lostTasks, offlineHook := r.failNodeTasksLocked(e)
	r.clearPendingPromptFramesLocked(nodeID, "")
	r.mu.Unlock()
	r.notifyLostTasks(nodeID, lostTasks, offlineHook, true, "remote device node offline (disconnect grace period expired)")
	r.notify()
}
func (r *Registry) sendWSFrameToNode(ctx context.Context, nodeID, frameType string, payload any) error {
	r.mu.RLock()
	e, ok := r.nodes[nodeID]
	var wsc *wsConn
	if ok {
		wsc = e.ws
	}
	r.mu.RUnlock()
	if wsc == nil {
		return fmt.Errorf("node %q is not connected via WebSocket", nodeID)
	}
	return wsc.writeFrame(ctx, frameType, payload)
}
func (r *Registry) SendProjectSyncNotify(ctx context.Context, nodeID string, payload ProjectSyncNotifyPayload) error {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	zzIf(payload.Timestamp == 0, func() { payload.Timestamp = time.Now().Unix() })
	return r.sendWSFrameToNode(ctx, strings.TrimSpace(nodeID), FrameProjectSyncNotify, payload)
}
func (r *Registry) BroadcastProjectSyncNotify(ctx context.Context, payload ProjectSyncNotifyPayload, excludeNodeID string) int {
	projectID := strings.TrimSpace(payload.ProjectID)
	if projectID == "" {
		return 0
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	zzIf(payload.Timestamp == 0, func() { payload.Timestamp = time.Now().Unix() })
	exclude := strings.TrimSpace(excludeNodeID)
	type target struct {
		nodeID string
		wsc    *wsConn
	}
	var stackTargets [8]target
	targets := stackTargets[:0]
	r.mu.RLock()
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
	r.mu.RUnlock()
	if len(targets) == 0 {
		return 0
	}
	bp := wsFrameBufPool.Get().(*[]byte)
	encoded, err := marshalWSFrameTo(*bp, FrameProjectSyncNotify, payload)
	if err != nil {
		if cap(*bp) <= wsFrameBufMaxCap {
			*bp = (*bp)[:0]
			wsFrameBufPool.Put(bp)
		}
		return 0
	}
	defer func() {
		if cap(encoded) <= wsFrameBufMaxCap {
			*bp = encoded[:0]
			wsFrameBufPool.Put(bp)
		}
	}()
	if len(targets) == 1 {
		if err := targets[0].wsc.writeBytes(ctx, encoded); err == nil {
			return 1
		}
		return 0
	}
	var (
		wg   sync.WaitGroup
		sent atomic.Int32
	)
	wg.Add(len(targets) - 1)
	for _, t := range targets[1:] {
		go func(wsc *wsConn) {
			defer wg.Done()
			if err := wsc.writeBytes(ctx, encoded); err == nil {
				sent.Add(1)
			}
		}(t.wsc)
	}
	if err := targets[0].wsc.writeBytes(ctx, encoded); err == nil {
		sent.Add(1)
	}
	wg.Wait()
	return int(sent.Load())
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
		ver, minVer := e.info.Version, e.info.RequiredVersion
		minVer = cmp.Or(minVer, protocol.MinNodeVersion)
		r.mu.Unlock()
		return &protocol.UpgradeError{Code: protocol.ErrCodeNodeVersionTooOld, Message: fmt.Sprintf("node %q version %s is too old; minimum required node version is %s", targetID, ver, minVer), MinVersion: minVer, CurrentVersion: ver, ServerVersion: protocol.AppVersion}
	}
	if e.ws == nil {
		r.mu.Unlock()
		if e.inGrace {
			return fmt.Errorf("node %q is temporarily disconnected", targetID)
		}
		return fmt.Errorf("node %q does not have an active WebSocket connection", targetID)
	}
	zzIf(e.activeTasks == nil, func() { e.activeTasks = make(map[string]struct{}) })
	if prev := r.agentTasks[taskID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	taskCtx, taskCancel := context.WithCancel(context.Background())
	entry := &agentTaskEntry{nodeID: targetID, taskID: taskID, dispatchSeq: req.DispatchSeq, cb: cb, running: true, ctx: taskCtx, cancel: taskCancel}
	r.agentTasks[taskID], e.activeTasks[taskID] = entry, struct{}{}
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
	task, targetID := r.agentTasks[taskID], strings.TrimSpace(nodeID)
	zzIf(targetID == "" && task != nil, func() { targetID = task.nodeID })
	r.mu.Unlock()
	resolvedID, e, err := r.resolveConnectedNodeLocked(targetID, PermAgent)
	if err != nil {
		return err
	}
	if e.ws == nil {
		r.mu.Unlock()
		return fmt.Errorf("node %q does not have an active WebSocket connection", resolvedID)
	}
	if task = r.agentTasks[taskID]; task == nil || task.nodeID != resolvedID {
		r.mu.Unlock()
		return fmt.Errorf("unknown remote agent task %q", taskID)
	}
	zzIf(e.activeTasks == nil, func() { e.activeTasks = make(map[string]struct{}) })
	zzIf(task.cancel != nil, func() { task.cancel() })
	taskCtx, taskCancel := context.WithCancel(context.Background())
	task.ctx, task.cancel, task.dispatchSeq, task.running, task.doneAt, e.activeTasks[taskID] = taskCtx, taskCancel, req.DispatchSeq, true, time.Time{}, struct{}{}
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
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return errors.New("taskId is required")
	}
	r.mu.Lock()
	task, targetID := r.agentTasks[taskID], strings.TrimSpace(nodeID)
	zzIf(targetID == "" && task != nil, func() { targetID = task.nodeID })
	e := r.nodes[targetID]
	var wsc *wsConn
	zzIf(e != nil, func() { wsc = e.ws })
	if wsc == nil {
		if task != nil && dispatchSeq > 0 && task.dispatchSeq > 0 && task.dispatchSeq != dispatchSeq {
			r.mu.Unlock()
			return nil
		}
		var notifyErr bool
		var taskSeq int64
		zzIf(e != nil, func() { delete(e.activeTasks, taskID) })
		if task != nil {
			taskSeq = task.dispatchSeq
			delete(r.agentTasks, taskID)
			r.clearPendingPromptFramesLocked(targetID, taskID)
			if task.running {
				task.running = false
				zzIf(task.cancel != nil, func() { task.cancel() })
				notifyErr = true
			}
		}
		r.mu.Unlock()
		if notifyErr && task.cb.OnEvent != nil {
			msg := cmp.Or(strings.TrimSpace(reason), "task cancelled")
			task.cb.OnEvent(AgentEvent{TaskID: taskID, DispatchSeq: taskSeq, Type: AgentEventError, Error: msg})
		}
		return nil
	}
	r.mu.Unlock()
	return wsc.writeFrame(ctx, FrameAgentCancel, AgentCancelRequest{TaskID: taskID, DispatchSeq: dispatchSeq, Reason: reason})
}
func (r *Registry) pruneIdleAgentTasksLocked() {
	limit := r.maxIdleAgentTasks
	zzIf(limit <= 0, func() { limit = defaultMaxIdleAgentTasks })
	type idleTask struct {
		id     string
		doneAt time.Time
	}
	var idle []idleTask
	for tid, t := range r.agentTasks {
		zzIf(!t.running, func() { idle = append(idle, idleTask{id: tid, doneAt: t.doneAt}) })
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
func unmarshalAgentEvent(data []byte) (AgentEvent, error) {
	i := skipWSJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var evt AgentEvent
		return evt, json.Unmarshal(data, &evt)
	}
	i = skipWSJSONSpace(data, i+1)
	var out AgentEvent
	if i < len(data) && data[i] == '}' {
		if skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var evt AgentEvent
		return evt, json.Unmarshal(data, &evt)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			i++
		}
		if i >= len(data) {
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		}
		key := data[keyStart:i]
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) || data[i] != ':' {
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		}
		i = skipWSJSONSpace(data, i+1)
		if i >= len(data) {
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		}
		readSimpleStr := func() ([]byte, bool) {
			val, next, ok := parseWSJSONSimpleString(data, i)
			if !ok {
				return nil, false
			}
			i = next
			return val, true
		}
		switch string(key) {
		case "taskId":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.TaskID = string(b)
		case "type":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			switch string(b) {
			case AgentEventChunk:
				out.Type = AgentEventChunk
			case AgentEventThought:
				out.Type = AgentEventThought
			case AgentEventPlan:
				out.Type = AgentEventPlan
			case AgentEventToolUse:
				out.Type = AgentEventToolUse
			case AgentEventToolState:
				out.Type = AgentEventToolState
			case AgentEventStatus:
				out.Type = AgentEventStatus
			case AgentEventDone:
				out.Type = AgentEventDone
			case AgentEventError:
				out.Type = AgentEventError
			case AgentEventNotice:
				out.Type = AgentEventNotice
			case AgentEventPermissionClamped:
				out.Type = AgentEventPermissionClamped
			default:
				out.Type = string(b)
			}
		case "chunk":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.Chunk = string(b)
		case "toolName":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.ToolName = string(b)
		case "status":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.Status = string(b)
		case "text":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.Text = string(b)
		case "sessionId":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.SessionID = string(b)
		case "checkpointRef":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.CheckpointRef = string(b)
		case "error":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.Error = string(b)
		case "errorCode":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.ErrorCode = string(b)
		case "errorPath":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.ErrorPath = string(b)
		case "code":
			b, ok := readSimpleStr()
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.Code = string(b)
		case "details":
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		case "dispatchSeq":
			v, end, ok := parseWSJSONInt64(data, i)
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.DispatchSeq = v
			i = end
		case "durationMs":
			v, end, ok := parseWSJSONInt64(data, i)
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			out.DurationMs = v
			i = end
		case "tools", "usage", "permissionClamp", "plan", "openTools", "activeTool":
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		default:
			end, ok := scanWSJSONValue(data, i)
			if !ok {
				var evt AgentEvent
				return evt, json.Unmarshal(data, &evt)
			}
			i = end
		}
		i = skipWSJSONSpace(data, i)
		if i >= len(data) {
			var evt AgentEvent
			return evt, json.Unmarshal(data, &evt)
		}
		if data[i] == ',' {
			i = skipWSJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipWSJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var evt AgentEvent
		return evt, json.Unmarshal(data, &evt)
	}
}

func (r *Registry) handleAgentEvent(nodeID string, evt AgentEvent) {
	isTerminal := evt.Type == AgentEventDone || evt.Type == AgentEventError
	if !isTerminal {
		r.mu.RLock()
		task := r.agentTasks[evt.TaskID]
		if task == nil || task.nodeID != nodeID {
			r.mu.RUnlock()
			return
		}
		if task.dispatchSeq > 0 && evt.DispatchSeq > 0 && evt.DispatchSeq != task.dispatchSeq {
			r.mu.RUnlock()
			return
		}
		onEvent := task.cb.OnEvent
		r.mu.RUnlock()
		if onEvent != nil {
			onEvent(evt)
		}
		return
	}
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
	onEvent := task.cb.OnEvent
	r.mu.Unlock()
	if onEvent != nil {
		onEvent(evt)
	}
}
func (r *Registry) sendOrQueuePromptResponse(nodeID, taskID, frameType string, payload any) {
	wire, err := marshalWSFrame(frameType, payload)
	if err != nil {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		r.mu.Lock()
		e, ok := r.nodes[nodeID]
		task := r.agentTasks[taskID]
		if taskActive := task != nil && task.nodeID == nodeID && task.running; !ok || !taskActive {
			var wsc *wsConn
			zzIf(ok, func() { wsc = e.ws })
			r.mu.Unlock()
			zzIf(wsc != nil, func() { _ = wsc.writeBytes(context.Background(), wire) })
			return
		}
		wsc := e.ws
		if wsc == nil {
			zzIf(e.inGrace, func() { r.retainPendingPromptFrameLocked(nodeID, taskID, WSFrame{Type: frameType}, wire, r.disconnectGracePeriod) })
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		if werr := wsc.writeBytes(context.Background(), wire); werr == nil {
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
		zzIf(ok2 && stillActive && (e2.inGrace || (e2.ws == wsc && r.disconnectGracePeriod > 0)), func() { r.retainPendingPromptFrameLocked(nodeID, taskID, WSFrame{Type: frameType}, wire, r.disconnectGracePeriod) })
		r.mu.Unlock()
		return
	}
}
func (r *Registry) handleAgentApprovalReq(nodeID string, req AgentApprovalRequest) {
	r.mu.RLock()
	task := r.agentTasks[req.TaskID]
	if task == nil || task.nodeID != nodeID || !task.running {
		reason := zzPick(task != nil && task.nodeID == nodeID && !task.running, "task is not running", "task does not belong to this node")
		r.mu.RUnlock()
		_ = r.sendWSFrameToNode(context.Background(), nodeID, FrameAgentApprovalResp, AgentApprovalResponse{RequestID: req.RequestID, TaskID: req.TaskID, Error: reason, Response: harness.PermissionResponse{Decision: "reject", Reason: reason}})
		return
	}
	handler, taskCtx := task.cb.OnApproval, task.ctx
	r.mu.RUnlock()
	respMsg := AgentApprovalResponse{RequestID: req.RequestID, TaskID: req.TaskID}
	if handler == nil {
		respMsg.Response = harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}
	} else {
		zzIf(taskCtx == nil, func() { taskCtx = context.Background() })
		if resp, err := handler(taskCtx, req); err != nil {
			respMsg.Error, respMsg.Response = err.Error(), harness.PermissionResponse{Decision: "cancelled", Reason: err.Error()}
		} else {
			respMsg.Response = resp
		}
	}
	r.sendOrQueuePromptResponse(nodeID, req.TaskID, FrameAgentApprovalResp, respMsg)
}
func (r *Registry) handleAgentQuestionReq(nodeID string, req AgentQuestionRequest) {
	r.mu.RLock()
	task := r.agentTasks[req.TaskID]
	if task == nil || task.nodeID != nodeID || !task.running {
		reason := zzPick(task != nil && task.nodeID == nodeID && !task.running, "task is not running", "task does not belong to this node")
		r.mu.RUnlock()
		_ = r.sendWSFrameToNode(context.Background(), nodeID, FrameAgentQuestionResp, AgentQuestionResponse{RequestID: req.RequestID, TaskID: req.TaskID, Error: reason, Response: harness.QuestionResponse{Cancelled: true, Message: reason}})
		return
	}
	handler, taskCtx := task.cb.OnQuestion, task.ctx
	r.mu.RUnlock()
	respMsg := AgentQuestionResponse{RequestID: req.RequestID, TaskID: req.TaskID}
	if handler == nil {
		respMsg.Response = harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}
	} else {
		zzIf(taskCtx == nil, func() { taskCtx = context.Background() })
		if resp, err := handler(taskCtx, req); err != nil {
			respMsg.Error, respMsg.Response = err.Error(), harness.QuestionResponse{Cancelled: true, Message: err.Error()}
		} else {
			respMsg.Response = resp
		}
	}
	r.sendOrQueuePromptResponse(nodeID, req.TaskID, FrameAgentQuestionResp, respMsg)
}
