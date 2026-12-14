package runnerd

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	ProtocolVersion = 1
	maxFrameBytes   = 16 << 20
	frameIOBufSize  = 32 << 10
)

var (
	ErrRunDetached = errors.New("detached from runner daemon")
	ErrRunNotFound = errors.New("runner run not found")
)

const (
	FrameHello               = "hello"
	FramePing                = "ping"
	FramePong                = "pong"
	FrameListRuns            = "list_runs"
	FrameRuns                = "runs"
	FrameStartRun            = "start_run"
	FrameAttachRun           = "attach_run"
	FrameSteerRun            = "steer_run"
	FrameSteerResp           = "steer_resp"
	FrameCancelRun           = "cancel_run"
	FrameAckRun              = "ack_run"
	FrameReloadHarness       = "reload_harness"
	FrameCleanupSession      = "cleanup_session"
	FrameRequestUpgradeDrain = "request_upgrade_drain"
	FrameOK                  = "ok"
	FrameErr                 = "err"

	FrameText           = "text"
	FrameTextBreak      = "text_break"
	FrameThought        = "thought"
	FrameToolUse        = "tool_use"
	FramePlan           = "plan"
	FrameQuestionReq    = "question_req"
	FrameQuestionResp   = "question_resp"
	FramePermissionReq  = "permission_req"
	FramePermissionResp = "permission_resp"
	FrameDone           = "done"
	FrameRunError       = "run_error"

	RunStatusRunning = "running"
	RunStatusDone    = "done"
	RunStatusError   = "error"
)

type Meta struct {
	PID             int    `json:"pid"`
	Version         string `json:"version"`
	Commit          string `json:"commit,omitempty"`
	BinaryPath      string `json:"binaryPath,omitempty"`
	Network         string `json:"network"`
	Address         string `json:"address"`
	Token           string `json:"token"`
	ProtocolVersion int    `json:"protocolVersion"`
	StartedAt       string `json:"startedAt"`
}

type SerializableRunOptions struct {
	Bot                      config.BotConfig     `json:"bot"`
	Prompt                   string               `json:"prompt"`
	Attachments              []harness.Attachment `json:"attachments,omitempty"`
	SessionID                string               `json:"sessionId,omitempty"`
	Ephemeral                bool                 `json:"ephemeral,omitempty"`
	NoPool                   bool                 `json:"noPool,omitempty"`
	ProbeMode                bool                 `json:"probeMode,omitempty"`
	TextOnly                 bool                 `json:"textOnly,omitempty"`
	SkipWorkspaceWrites      bool                 `json:"skipWorkspaceWrites,omitempty"`
	WorkspaceSandbox         bool                 `json:"workspaceSandbox,omitempty"`
	ReadOnlyPaths            []string             `json:"readOnlyPaths,omitempty"`
	PermissionMode           string               `json:"permissionMode,omitempty"`
	PlatformInstructionsPath string               `json:"platformInstructionsPath,omitempty"`
	ConfigWorkspace          string               `json:"configWorkspace,omitempty"`
	SystemPromptAppend       string               `json:"systemPromptAppend,omitempty"`
	MCPCommand               []string             `json:"mcpCommand,omitempty"`
	MCPEnv                   map[string]string    `json:"mcpEnv,omitempty"`
	ExtraEnv                 map[string]string    `json:"extraEnv,omitempty"`
	TimeoutSec               int                  `json:"timeoutSec,omitempty"`
	HasQuestion              bool                 `json:"hasQuestion,omitempty"`
	HasPermission            bool                 `json:"hasPermission,omitempty"`
	AllowSteer               bool                 `json:"allowSteer,omitempty"`
}

type StartRunRequest struct {
	RunID       string                 `json:"runId"`
	OwnerKind   string                 `json:"ownerKind"`
	OwnerID     string                 `json:"ownerId"`
	HarnessKind string                 `json:"harnessKind"`
	Options     SerializableRunOptions `json:"options"`
	AfterSeq    int64                  `json:"afterSeq,omitempty"`
}

type RunSummary struct {
	RunID            string `json:"runId"`
	OwnerKind        string `json:"ownerKind"`
	OwnerID          string `json:"ownerId"`
	HarnessKind      string `json:"harnessKind"`
	Status           string `json:"status"`
	LastSeq          int64  `json:"lastSeq"`
	HasPendingPrompt bool   `json:"hasPendingPrompt,omitempty"`
	StartedAt        string `json:"startedAt"`
	FinishedAt       string `json:"finishedAt,omitempty"`
}

type PingResult struct {
	PID                int    `json:"pid"`
	Version            string `json:"version"`
	Commit             string `json:"commit,omitempty"`
	BinaryPath         string `json:"binaryPath,omitempty"`
	ProtocolVersion    int    `json:"protocolVersion"`
	ActiveRuns         int    `json:"activeRuns"`
	BufferedRuns       int    `json:"bufferedRuns"`
	DrainingForUpgrade bool   `json:"drainingForUpgrade"`
}

type Frame struct {
	Kind           string                      `json:"kind"`
	Token          string                      `json:"token,omitempty"`
	Protocol       int                         `json:"protocol,omitempty"`
	RunID          string                      `json:"runId,omitempty"`
	ReqID          string                      `json:"reqId,omitempty"`
	Seq            int64                       `json:"seq,omitempty"`
	AfterSeq       int64                       `json:"afterSeq,omitempty"`
	HarnessKind    string                      `json:"harnessKind,omitempty"`
	SessionID      string                      `json:"sessionId,omitempty"`
	Version        string                      `json:"version,omitempty"`
	Commit         string                      `json:"commit,omitempty"`
	BinaryPath     string                      `json:"binaryPath,omitempty"`
	Reason         string                      `json:"reason,omitempty"`
	Text           string                      `json:"text,omitempty"`
	ToolName       string                      `json:"toolName,omitempty"`
	Prompt         string                      `json:"prompt,omitempty"`
	Attachments    []harness.Attachment        `json:"attachments,omitempty"`
	Start          *StartRunRequest            `json:"start,omitempty"`
	Plan           *harness.PlanProgress       `json:"plan,omitempty"`
	QuestionReq    *harness.QuestionRequest    `json:"questionReq,omitempty"`
	QuestionResp   *harness.QuestionResponse   `json:"questionResp,omitempty"`
	PermissionReq  *harness.PermissionRequest  `json:"permissionReq,omitempty"`
	PermissionResp *harness.PermissionResponse `json:"permissionResp,omitempty"`
	Result         *harness.TurnResult         `json:"result,omitempty"`
	Ping           *PingResult                 `json:"ping,omitempty"`
	Runs           []RunSummary                `json:"runs,omitempty"`
	Error          string                      `json:"error,omitempty"`
	ErrorCode      string                      `json:"errorCode,omitempty"`
	Canceled       bool                        `json:"canceled,omitempty"`
	CancelReason   string                      `json:"cancelReason,omitempty"`
}

type frameWriter struct {
	mu sync.Mutex
	bw *bufio.Writer
}

func newFrameWriter(w io.Writer) *frameWriter {
	return &frameWriter{bw: bufio.NewWriterSize(w, frameIOBufSize)}
}

func (fw *frameWriter) writeEncodedLocked(raw []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := fw.bw.Write(hdr[:]); err != nil {
		return err
	}
	if len(raw) > 0 {
		if _, err := fw.bw.Write(raw); err != nil {
			return err
		}
	}
	return nil
}

func (fw *frameWriter) Write(f Frame) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(raw) > maxFrameBytes {
		return fmt.Errorf("runnerd frame exceeds %d bytes", maxFrameBytes)
	}
	fw.mu.Lock()
	defer fw.mu.Unlock()
	if err := fw.writeEncodedLocked(raw); err != nil {
		return err
	}
	return fw.bw.Flush()
}

func (fw *frameWriter) WriteBatch(frames []Frame) error {
	if len(frames) == 0 {
		return nil
	}
	encoded := make([][]byte, 0, len(frames))
	for _, f := range frames {
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if len(raw) > maxFrameBytes {
			return fmt.Errorf("runnerd frame exceeds %d bytes", maxFrameBytes)
		}
		encoded = append(encoded, raw)
	}
	fw.mu.Lock()
	defer fw.mu.Unlock()
	for _, raw := range encoded {
		if err := fw.writeEncodedLocked(raw); err != nil {
			return err
		}
	}
	return fw.bw.Flush()
}

func newFrameReader(r io.Reader) *bufio.Reader {
	if br, ok := r.(*bufio.Reader); ok {
		return br
	}
	return bufio.NewReaderSize(r, frameIOBufSize)
}

func readFrame(r io.Reader) (Frame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxFrameBytes {
		return Frame{}, fmt.Errorf("invalid runnerd frame length %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Frame{}, err
	}
	var f Frame
	if err := json.Unmarshal(buf, &f); err != nil {
		return Frame{}, err
	}
	return f, nil
}
