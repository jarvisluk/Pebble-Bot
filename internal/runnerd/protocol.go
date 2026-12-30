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
	"strconv"
	"sync"
	"unicode/utf8"
)

const ProtocolVersion, maxFrameBytes, frameIOBufSize = 1, 16 << 20, 32 << 10

var ErrRunDetached, ErrRunNotFound = errors.New("detached from runner daemon"), errors.New("runner run not found")

const FrameHello, FramePing, FramePong, FrameListRuns, FrameRuns, FrameStartRun, FrameAttachRun, FrameSteerRun, FrameSteerResp, FrameCancelRun, FrameAckRun, FrameReloadHarness = "hello", "ping", "pong", "list_runs", "runs", "start_run", "attach_run", "steer_run", "steer_resp", "cancel_run", "ack_run", "reload_harness"
const FrameCleanupSession, FrameRequestUpgradeDrain, FrameOK, FrameErr, FrameText, FrameTextBreak, FrameThought, FrameToolUse, FrameToolState, FramePlan, FrameUsage, FrameSteerConsumed, FrameQuestionReq, FrameQuestionResp, FramePermissionReq = "cleanup_session", "request_upgrade_drain", "ok", "err", "text", "text_break", "thought", "tool_use", "tool_state", "plan", "usage", "steer_consumed", "question_req", "question_resp", "permission_req"
const FramePermissionResp, FrameDone, FrameRunError, FramePauseTimeout, FrameResumeTimeout, FrameExtendTimeout, RunStatusRunning, RunStatusDone, RunStatusError = "permission_resp", "done", "run_error", "pause_timeout", "resume_timeout", "extend_timeout", "running", "done", "error"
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
	OpenTools      int                         `json:"openTools,omitempty"`
	ExtendSec      int                         `json:"extendSec,omitempty"`
	Prompt         string                      `json:"prompt,omitempty"`
	Attachments    []harness.Attachment        `json:"attachments,omitempty"`
	Start               *StartRunRequest            `json:"start,omitempty"`
	Plan                *harness.PlanProgress       `json:"plan,omitempty"`
	ContextTokens       int                         `json:"contextTokens,omitempty"`
	ContextWindowTokens int                         `json:"contextWindowTokens,omitempty"`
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
const hexDigits = "0123456789abcdef"

func appendJSONString(dst *bytes.Buffer, s string) {
	dst.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst.WriteString(s[start:i])
			}
			switch b {
			case '\\', '"':
				dst.WriteByte('\\')
				dst.WriteByte(b)
			case '\n':
				dst.WriteString(`\n`)
			case '\r':
				dst.WriteString(`\r`)
			case '\t':
				dst.WriteString(`\t`)
			default:
				dst.WriteString(`\u00`)
				dst.WriteByte(hexDigits[b>>4])
				dst.WriteByte(hexDigits[b&0x0f])
			}
			i++
			start = i
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			if start < i {
				dst.WriteString(s[start:i])
			}
			dst.WriteString(`\ufffd`)
			i++
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst.WriteString(s[start:i])
			}
			dst.WriteString(`\u202`)
			dst.WriteByte(hexDigits[r&0x0f])
			i += sz
			start = i
			continue
		}
		i += sz
	}
	if start < len(s) {
		dst.WriteString(s[start:])
	}
	dst.WriteByte('"')
}

func appendFastStreamFrame(dst *bytes.Buffer, f *Frame) bool {
	switch f.Kind {
	case FrameText, FrameThought, FrameToolUse, FrameTextBreak, FrameSteerConsumed:
	default:
		return false
	}
	if f.Token != "" || f.Protocol != 0 || f.ReqID != "" || f.AfterSeq != 0 ||
		f.HarnessKind != "" || f.SessionID != "" || f.Version != "" || f.Commit != "" ||
		f.BinaryPath != "" || f.Reason != "" || f.Prompt != "" || f.OpenTools != 0 || len(f.Attachments) != 0 ||
		f.Start != nil || f.Plan != nil || f.ContextTokens != 0 || f.ContextWindowTokens != 0 || f.QuestionReq != nil || f.QuestionResp != nil ||
		f.PermissionReq != nil || f.PermissionResp != nil || f.Result != nil || f.Ping != nil ||
		len(f.Runs) != 0 || f.Error != "" || f.ErrorCode != "" || f.Canceled || f.CancelReason != "" {
		return false
	}
	dst.WriteString(`{"kind":`)
	appendJSONString(dst, f.Kind)
	if f.RunID != "" {
		dst.WriteString(`,"runId":`)
		appendJSONString(dst, f.RunID)
	}
	if f.Seq != 0 {
		dst.WriteString(`,"seq":`)
		var numBuf [24]byte
		dst.Write(strconv.AppendInt(numBuf[:0], f.Seq, 10))
	}
	if f.Text != "" {
		dst.WriteString(`,"text":`)
		appendJSONString(dst, f.Text)
	}
	if f.ToolName != "" {
		dst.WriteString(`,"toolName":`)
		appendJSONString(dst, f.ToolName)
	}
	dst.WriteByte('}')
	return true
}

func encodeLengthPrefixedFrame(dst *bytes.Buffer, f *Frame) error {
	var enc *json.Encoder
	return encodeLengthPrefixedFrameWithEncoder(dst, f, &enc)
}

func encodeLengthPrefixedFrameWithEncoder(dst *bytes.Buffer, f *Frame, encPtr **json.Encoder) error {
	start := dst.Len()
	var hdr [4]byte
	dst.Write(hdr[:])
	if !appendFastStreamFrame(dst, f) {
		if *encPtr == nil {
			*encPtr = json.NewEncoder(dst)
		}
		if err := (*encPtr).Encode(f); err != nil {
			return err
		}
		raw := dst.Bytes()
		end := len(raw)
		if end > start+4 && raw[end-1] == '\n' {
			dst.Truncate(end - 1)
		}
	}
	raw := dst.Bytes()
	payloadLen := len(raw) - (start + 4)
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
	var enc *json.Encoder
	for i := range frames {
		if err := encodeLengthPrefixedFrameWithEncoder(buf, &frames[i], &enc); err != nil {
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
	var err error
	if !decodeFastStreamFrame(buf, &f) {
		f, err = decodeFrameJSONFallback(buf)
	}
	if pooled != nil {
		frameReadBufPool.Put(pooled)
	}
	if err != nil {
		return Frame{}, err
	}
	return f, nil
}

//go:noinline
func decodeFrameJSONFallback(buf []byte) (Frame, error) {
	var f Frame
	if err := json.Unmarshal(buf, &f); err != nil {
		return Frame{}, err
	}
	return f, nil
}

// decodeFastStreamFrame decodes high-frequency stream frames (text, thought,
// tool_use, text_break, steer_consumed) without encoding/json reflection.
// Any unknown key, \uXXXX escape, or non-fast frame returns false so readFrame
// falls back to json.Unmarshal transparently.
func decodeFastStreamFrame(buf []byte, f *Frame) bool {
	n := len(buf)
	i := 0
	for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
		i++
	}
	if i >= n || buf[i] != '{' {
		return false
	}
	i++
	first := true
	for {
		for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
			i++
		}
		if i >= n {
			return false
		}
		if buf[i] == '}' {
			i++
			break
		}
		if !first {
			if buf[i] != ',' {
				return false
			}
			i++
			for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
				i++
			}
			if i >= n {
				return false
			}
		}
		first = false
		if buf[i] != '"' {
			return false
		}
		i++
		keyStart := i
		for i < n && buf[i] != '"' {
			if buf[i] == '\\' || buf[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= n {
			return false
		}
		key := buf[keyStart:i]
		i++ // skip closing '"'
		for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
			i++
		}
		if i >= n || buf[i] != ':' {
			return false
		}
		i++
		for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
			i++
		}
		if i >= n {
			return false
		}
		switch string(key) {
		case "kind":
			if buf[i] != '"' {
				return false
			}
			i++
			vStart := i
			for i < n && buf[i] != '"' {
				if buf[i] == '\\' || buf[i] < 0x20 {
					return false
				}
				i++
			}
			if i >= n {
				return false
			}
			switch string(buf[vStart:i]) {
			case FrameText:
				f.Kind = FrameText
			case FrameThought:
				f.Kind = FrameThought
			case FrameToolUse:
				f.Kind = FrameToolUse
			case FrameTextBreak:
				f.Kind = FrameTextBreak
			case FrameSteerConsumed:
				f.Kind = FrameSteerConsumed
			default:
				return false
			}
			i++ // skip closing '"'
		case "runId":
			val, next, ok := parseFastJSONString(buf, i)
			if !ok {
				return false
			}
			f.RunID = val
			i = next
		case "text":
			val, next, ok := parseFastJSONString(buf, i)
			if !ok {
				return false
			}
			f.Text = val
			i = next
		case "toolName":
			val, next, ok := parseFastJSONString(buf, i)
			if !ok {
				return false
			}
			f.ToolName = val
			i = next
		case "seq":
			val, next, ok := parseFastJSONInt64(buf, i)
			if !ok {
				return false
			}
			f.Seq = val
			i = next
		default:
			return false
		}
	}
	for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
		i++
	}
	if i != n {
		return false
	}
	switch f.Kind {
	case FrameText, FrameThought, FrameToolUse, FrameTextBreak, FrameSteerConsumed:
		return true
	default:
		return false
	}
}

func parseFastJSONString(buf []byte, i int) (string, int, bool) {
	n := len(buf)
	if i >= n || buf[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	hasEscape := false
	for i < n {
		c := buf[i]
		if c == '"' {
			if !hasEscape {
				return string(buf[start:i]), i + 1, true
			}
			break
		}
		if c == '\\' {
			hasEscape = true
			if i+1 >= n {
				return "", i, false
			}
			if buf[i+1] == 'u' {
				return "", i, false
			}
			i += 2
			continue
		}
		if c < 0x20 {
			return "", i, false
		}
		i++
	}
	if i >= n || buf[i] != '"' {
		return "", i, false
	}
	end := i
	var stackBuf [256]byte
	var out []byte
	if end-start <= len(stackBuf) {
		out = stackBuf[:0]
	} else {
		out = make([]byte, 0, end-start)
	}
	for j := start; j < end; {
		c := buf[j]
		if c != '\\' {
			out = append(out, c)
			j++
			continue
		}
		j++
		if j >= end {
			return "", i, false
		}
		switch buf[j] {
		case '"', '\\', '/':
			out = append(out, buf[j])
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		default:
			return "", i, false
		}
		j++
	}
	return string(out), end + 1, true
}

func parseFastJSONInt64(buf []byte, i int) (int64, int, bool) {
	n := len(buf)
	if i >= n {
		return 0, i, false
	}
	neg := false
	if buf[i] == '-' {
		neg = true
		i++
	}
	start := i
	var v uint64
	for i < n && buf[i] >= '0' && buf[i] <= '9' {
		d := uint64(buf[i] - '0')
		if v > (1<<63-1-d)/10 {
			return 0, i, false
		}
		v = v*10 + d
		i++
	}
	if i == start {
		return 0, i, false
	}
	if i < n && (buf[i] == '.' || buf[i] == 'e' || buf[i] == 'E') {
		return 0, i, false
	}
	if neg {
		return -int64(v), i, true
	}
	return int64(v), i, true
}
