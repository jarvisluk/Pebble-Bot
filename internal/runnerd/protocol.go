package runnerd

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const ProtocolVersion, maxFrameBytes, frameIOBufSize = 1, 16 << 20, 32 << 10

var ErrRunDetached, ErrRunNotFound = errors.New("detached from runner daemon"), errors.New("runner run not found")

const FrameHello, FramePing, FramePong, FrameListRuns, FrameRuns, FrameStartRun, FrameAttachRun, FrameSteerRun, FrameSteerResp, FrameCancelRun, FrameAckRun, FrameReloadHarness = "hello", "ping", "pong", "list_runs", "runs", "start_run", "attach_run", "steer_run", "steer_resp", "cancel_run", "ack_run", "reload_harness"
const FrameCleanupSession, FrameRequestUpgradeDrain, FrameOK, FrameErr, FrameText, FrameTextBreak, FrameThought, FrameToolUse, FramePlan, FrameSteerConsumed, FrameQuestionReq, FrameQuestionResp, FramePermissionReq = "cleanup_session", "request_upgrade_drain", "ok", "err", "text", "text_break", "thought", "tool_use", "plan", "steer_consumed", "question_req", "question_resp", "permission_req"
const FramePermissionResp, FrameDone, FrameRunError, RunStatusRunning, RunStatusDone, RunStatusError = "permission_resp", "done", "run_error", "running", "done", "error"
const ErrorCodeSessionResumeUnavailable = "session_resume_unavailable"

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
	ContextWindowTokens      int                  `json:"contextWindowTokens,omitempty"`
	AutoCompactThresholdPct  int                  `json:"autoCompactThresholdPct,omitempty"`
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
const maxPooledFrameBufBytes = 64 << 10

var frameEncBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 1024))
	},
}

var frameReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

type frameWriter struct {
	mu sync.Mutex
	bw *bufio.Writer
}

func newFrameWriter(w io.Writer) *frameWriter {
	return &frameWriter{bw: bufio.NewWriterSize(w, frameIOBufSize)}
}
func encodeLengthPrefixedFrame(dst *bytes.Buffer, f *Frame) error {
	start := dst.Len()
	var hdr [4]byte
	dst.Write(hdr[:])
	enc := json.NewEncoder(dst)
	if err := enc.Encode(f); err != nil {
		return err
	}
	raw := dst.Bytes()
	end := len(raw)
	if end > start+4 && raw[end-1] == '\n' {
		end--
		dst.Truncate(end)
	}
	payloadLen := end - (start + 4)
	if payloadLen > maxFrameBytes {
		return fmt.Errorf("runnerd frame exceeds %d bytes", maxFrameBytes)
	}
	binary.BigEndian.PutUint32(raw[start:start+4], uint32(payloadLen))
	return nil
}
func (fw *frameWriter) Write(f Frame) error {
	buf := frameEncBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	err := encodeLengthPrefixedFrame(buf, &f)
	if err != nil {
		if buf.Cap() <= maxPooledFrameBufBytes {
			frameEncBufPool.Put(buf)
		}
		return err
	}
	fw.mu.Lock()
	_, wErr := fw.bw.Write(buf.Bytes())
	if wErr == nil {
		wErr = fw.bw.Flush()
	}
	fw.mu.Unlock()
	if buf.Cap() <= maxPooledFrameBufBytes {
		frameEncBufPool.Put(buf)
	}
	return wErr
}
func (fw *frameWriter) WriteBatch(frames []Frame) error {
	if len(frames) == 0 {
		return nil
	}
	buf := frameEncBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	for i := range frames {
		if err := encodeLengthPrefixedFrame(buf, &frames[i]); err != nil {
			if buf.Cap() <= maxPooledFrameBufBytes {
				frameEncBufPool.Put(buf)
			}
			return err
		}
	}
	fw.mu.Lock()
	_, wErr := fw.bw.Write(buf.Bytes())
	if wErr == nil {
		wErr = fw.bw.Flush()
	}
	fw.mu.Unlock()
	if buf.Cap() <= maxPooledFrameBufBytes {
		frameEncBufPool.Put(buf)
	}
	return wErr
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
	var buf []byte
	var pooled *[]byte
	if int(n) <= maxPooledFrameBufBytes {
		pooled = frameReadBufPool.Get().(*[]byte)
		if cap(*pooled) < int(n) {
			*pooled = make([]byte, n)
		} else {
			*pooled = (*pooled)[:n]
		}
		buf = *pooled
	} else {
		buf = make([]byte, n)
	}
	if _, err := io.ReadFull(r, buf); err != nil {
		if pooled != nil {
			frameReadBufPool.Put(pooled)
		}
		return Frame{}, err
	}
	var f Frame
	err := json.Unmarshal(buf, &f)
	if pooled != nil {
		frameReadBufPool.Put(pooled)
	}
	if err != nil {
		return Frame{}, err
	}
	return f, nil
}
