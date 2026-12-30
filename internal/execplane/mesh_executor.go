package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/worktree"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/fxamacker/cbor/v2"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxMeshTurnFrameBytes, meshTurnIOBufSize, meshTurnChunkBatchDelay, meshTurnChunkBatchBytes = 4 << 20, 32 << 10, 6 * time.Millisecond, 512
const defaultMeshTurnKeepaliveInterval = 5 * time.Second
const (
	defaultMeshDetachedRunGrace        = 5 * time.Minute
	defaultMeshCompletedRunRetention   = 2 * time.Minute
	maxMeshRunBufferedEvents           = 4096
	maxMeshRunBufferedBytes            = 8 << 20
	defaultMeshReconnectWindow         = 120 * time.Second
	defaultMeshReconnectInitialBackoff = 250 * time.Millisecond
	defaultMeshReconnectMaxBackoff     = 5 * time.Second
	meshTurnErrCodeRunNotFound         = "run_not_found"
)
const meshTurnFrameStart, meshTurnFrameAttach, meshTurnFrameAck, meshTurnFrameCancel, meshTurnFrameChunk, meshTurnFrameThought, meshTurnFramePlan, meshTurnFrameToolUse, meshTurnFrameToolState, meshTurnFrameUsage, meshTurnFrameStatus, meshTurnFrameCheckpoint, meshTurnFrameApprovalReq, meshTurnFrameApprovalResp, meshTurnFrameQuestionReq, meshTurnFrameQuestionResp, meshTurnFrameDone, meshTurnFrameError, meshTurnFramePing, meshTurnFrameNotice, meshTurnFramePermissionClamped = "start", "attach", "ack", "cancel", "chunk", "thought", "plan", "tool_use", "tool_state", "usage", "status", "checkpoint", "approval_req", "approval_resp", "question_req", "question_resp", "done", "error", "ping", "notice", "permission_clamped"

var meshTurnKeepaliveIntervalNs atomic.Int64

func effectiveMeshTurnKeepaliveInterval() time.Duration {
	if ns := meshTurnKeepaliveIntervalNs.Load(); ns > 0 {
		return time.Duration(ns)
	}
	return defaultMeshTurnKeepaliveInterval
}

var meshTurnCBOREnc, _ = cbor.CanonicalEncOptions().EncMode()
var meshTurnCBORDec, _ = cbor.DecOptions{MaxArrayElements: 16384, MaxMapPairs: 4096}.DecMode()

type MeshTurnStartReq struct {
	TaskID              string               `cbor:"1,keyasint"`
	DispatchSeq         int64                `cbor:"2,keyasint,omitempty"`
	IsFollowUp          bool                 `cbor:"3,keyasint,omitempty"`
	Bot                 config.BotConfig     `cbor:"4,keyasint"`
	Prompt              string               `cbor:"5,keyasint"`
	Attachments         []harness.Attachment `cbor:"6,keyasint,omitempty"`
	SessionID           string               `cbor:"7,keyasint,omitempty"`
	Ephemeral           bool                 `cbor:"8,keyasint,omitempty"`
	NoPool              bool                 `cbor:"9,keyasint,omitempty"`
	SkipWorkspaceWrites bool                 `cbor:"10,keyasint,omitempty"`
	WorkspaceSandbox    bool                 `cbor:"11,keyasint,omitempty"`
	PermissionMode      string               `cbor:"12,keyasint,omitempty"`
	ConfigWorkspace     string               `cbor:"13,keyasint,omitempty"`
	Workdir             string               `cbor:"14,keyasint,omitempty"`
	WorkspaceID         string               `cbor:"15,keyasint,omitempty"`
	Isolation           string               `cbor:"16,keyasint,omitempty"`
	WorktreePath        string               `cbor:"17,keyasint,omitempty"`
	WorktreeBranch      string               `cbor:"18,keyasint,omitempty"`
	BaseRef             string               `cbor:"19,keyasint,omitempty"`
	ContextSummary      string               `cbor:"20,keyasint,omitempty"`
	SystemPromptAppend  string               `cbor:"21,keyasint,omitempty"`
	MCPHubURL           string               `cbor:"22,keyasint,omitempty"`
	ExtraEnv            map[string]string    `cbor:"23,keyasint,omitempty"`
	TimeoutSec          int                  `cbor:"24,keyasint,omitempty"`
	UserEnv             map[string]string    `cbor:"25,keyasint,omitempty"`
	SensitiveEnvKeys    []string             `cbor:"26,keyasint,omitempty"`
	SetupCommand        string               `cbor:"27,keyasint,omitempty"`
	RuntimeCapsVersion  uint16               `cbor:"28,keyasint,omitempty"`
}
type meshTurnFrame struct {
	Kind         string                      `cbor:"1,keyasint"`
	ReqID        string                      `cbor:"2,keyasint,omitempty"`
	TaskID       string                      `cbor:"3,keyasint,omitempty"`
	DispatchSeq  int64                       `cbor:"4,keyasint,omitempty"`
	Start        *MeshTurnStartReq           `cbor:"5,keyasint,omitempty"`
	Text         string                      `cbor:"6,keyasint,omitempty"`
	ApprovalReq  *harness.PermissionRequest  `cbor:"7,keyasint,omitempty"`
	ApprovalResp *harness.PermissionResponse `cbor:"8,keyasint,omitempty"`
	QuestionReq  *harness.QuestionRequest    `cbor:"9,keyasint,omitempty"`
	QuestionResp        *harness.QuestionResponse   `cbor:"10,keyasint,omitempty"`
	Result              *harness.TurnResult         `cbor:"11,keyasint,omitempty"`
	ContextTokens       int                         `cbor:"12,keyasint,omitempty"`
	ContextWindowTokens int                         `cbor:"13,keyasint,omitempty"`
	ErrorCode           string                      `cbor:"14,keyasint,omitempty"`
	ErrorPath           string                      `cbor:"15,keyasint,omitempty"`
	Code                string                      `cbor:"16,keyasint,omitempty"`
	Caps                []string                    `cbor:"17,keyasint,omitempty"`
	Details             map[string]any              `cbor:"18,keyasint,omitempty"`
	PermissionClamp     *PermissionClampInfo        `cbor:"19,keyasint,omitempty"`
	Seq                 int64                       `cbor:"20,keyasint,omitempty"`
	AfterSeq            int64                       `cbor:"21,keyasint,omitempty"`
	OpenTools           int                         `cbor:"22,keyasint,omitempty"`
	ActiveTool          string                      `cbor:"23,keyasint,omitempty"`
	Plan                *harness.PlanProgress       `cbor:"24,keyasint,omitempty"`
}
const maxPooledMeshBufBytes = 64 << 10

var meshTurnEncBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 512))
	},
}

var meshTurnReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

type meshTurnFrameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *meshTurnFrameWriter) WriteFrame(f meshTurnFrame) error {
	buf := meshTurnEncBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	var hdr [4]byte
	buf.Write(hdr[:])
	if !appendFastMeshTurnFrame(buf, &f) {
		if err := encodeMeshTurnFrameFallback(buf, f); err != nil {
			if buf.Cap() <= maxPooledMeshBufBytes {
				meshTurnEncBufPool.Put(buf)
			}
			return fmt.Errorf("marshal mesh turn frame: %w", err)
		}
	}
	payloadLen := buf.Len() - 4
	if payloadLen > maxMeshTurnFrameBytes {
		if buf.Cap() <= maxPooledMeshBufBytes {
			meshTurnEncBufPool.Put(buf)
		}
		return fmt.Errorf("mesh turn frame exceeds %d bytes", maxMeshTurnFrameBytes)
	}
	raw := buf.Bytes()
	binary.BigEndian.PutUint32(raw[:4], uint32(payloadLen))
	w.mu.Lock()
	_, err := w.w.Write(raw)
	w.mu.Unlock()
	if buf.Cap() <= maxPooledMeshBufBytes {
		meshTurnEncBufPool.Put(buf)
	}
	return err
}

type meshChunkBatcher struct {
	mu        sync.Mutex
	buf       strings.Builder
	timer     *time.Timer
	lastFlush time.Time
	send      func(chunk string)
}

func newMeshChunkBatcher(send func(chunk string)) *meshChunkBatcher {
	return &meshChunkBatcher{send: send}
}
func (b *meshChunkBatcher) Append(chunk string) {
	if chunk == "" {
		return
	}
	var toSend string
	b.mu.Lock()
	b.buf.WriteString(chunk)
	now := time.Now()
	leadingReady := b.timer == nil && (b.lastFlush.IsZero() || now.Sub(b.lastFlush) >= meshTurnChunkBatchDelay)
	if b.buf.Len() >= meshTurnChunkBatchBytes || leadingReady {
		toSend = b.takeLocked()
	} else if b.timer == nil {
		wait := meshTurnChunkBatchDelay - now.Sub(b.lastFlush)
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		b.timer = time.AfterFunc(wait, b.Flush)
	}
	b.mu.Unlock()
	if toSend != "" {
		b.send(toSend)
	}
}
func (b *meshChunkBatcher) Flush() {
	b.mu.Lock()
	toSend := b.takeLocked()
	b.mu.Unlock()
	if toSend != "" {
		b.send(toSend)
	}
}
func (b *meshChunkBatcher) takeLocked() string {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.buf.Len() == 0 {
		return ""
	}
	out := b.buf.String()
	b.buf.Reset()
	b.lastFlush = time.Now()
	return out
}
func readMeshTurnFrame(r io.Reader) (meshTurnFrame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return meshTurnFrame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxMeshTurnFrameBytes {
		return meshTurnFrame{}, fmt.Errorf("invalid mesh turn frame length %d", n)
	}
	var buf []byte
	var pooled *[]byte
	if int(n) <= maxPooledMeshBufBytes {
		pooled = meshTurnReadBufPool.Get().(*[]byte)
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
			meshTurnReadBufPool.Put(pooled)
		}
		return meshTurnFrame{}, err
	}
	var f meshTurnFrame
	var err error
	if !decodeFastMeshTurnFrame(buf, &f) {
		f, err = decodeMeshTurnFrameFallback(buf)
	}
	if pooled != nil {
		meshTurnReadBufPool.Put(pooled)
	}
	if err != nil {
		return meshTurnFrame{}, fmt.Errorf("decode mesh turn frame: %w", err)
	}
	return f, nil
}

//go:noinline
func encodeMeshTurnFrameFallback(buf *bytes.Buffer, f meshTurnFrame) error {
	return meshTurnCBOREnc.NewEncoder(buf).Encode(&f)
}

//go:noinline
func decodeMeshTurnFrameFallback(buf []byte) (meshTurnFrame, error) {
	var f meshTurnFrame
	if err := meshTurnCBORDec.Unmarshal(buf, &f); err != nil {
		return meshTurnFrame{}, err
	}
	return f, nil
}

func appendMeshCBORHead(dst *bytes.Buffer, major byte, n uint64) {
	hi := major << 5
	switch {
	case n < 24:
		dst.WriteByte(hi | byte(n))
	case n <= 0xff:
		dst.WriteByte(hi | 24)
		dst.WriteByte(byte(n))
	case n <= 0xffff:
		var b [3]byte
		b[0] = hi | 25
		binary.BigEndian.PutUint16(b[1:], uint16(n))
		dst.Write(b[:])
	case n <= 0xffffffff:
		var b [5]byte
		b[0] = hi | 26
		binary.BigEndian.PutUint32(b[1:], uint32(n))
		dst.Write(b[:])
	default:
		var b [9]byte
		b[0] = hi | 27
		binary.BigEndian.PutUint64(b[1:], n)
		dst.Write(b[:])
	}
}

func appendFastMeshTurnFrame(dst *bytes.Buffer, f *meshTurnFrame) bool {
	if f.Start != nil || f.ApprovalReq != nil || f.ApprovalResp != nil ||
		f.QuestionReq != nil || f.QuestionResp != nil || f.Result != nil ||
		f.ContextTokens != 0 || f.ContextWindowTokens != 0 ||
		f.ErrorCode != "" || f.ErrorPath != "" ||
		f.Code != "" || len(f.Caps) > 0 || len(f.Details) > 0 || f.PermissionClamp != nil ||
		f.AfterSeq != 0 || f.OpenTools != 0 || f.ActiveTool != "" || f.Plan != nil {
		return false
	}
	count := byte(1) // Kind (key 1) is always encoded (no omitempty)
	if f.ReqID != "" {
		count++
	}
	if f.TaskID != "" {
		count++
	}
	if f.DispatchSeq != 0 {
		count++
	}
	if f.Text != "" {
		count++
	}
	if f.Seq != 0 {
		count++
	}
	dst.WriteByte(0xa0 | count)
	dst.WriteByte(1)
	appendMeshCBORHead(dst, 3, uint64(len(f.Kind)))
	dst.WriteString(f.Kind)
	if f.ReqID != "" {
		dst.WriteByte(2)
		appendMeshCBORHead(dst, 3, uint64(len(f.ReqID)))
		dst.WriteString(f.ReqID)
	}
	if f.TaskID != "" {
		dst.WriteByte(3)
		appendMeshCBORHead(dst, 3, uint64(len(f.TaskID)))
		dst.WriteString(f.TaskID)
	}
	if f.DispatchSeq != 0 {
		dst.WriteByte(4)
		if f.DispatchSeq >= 0 {
			appendMeshCBORHead(dst, 0, uint64(f.DispatchSeq))
		} else {
			appendMeshCBORHead(dst, 1, uint64(-1-f.DispatchSeq))
		}
	}
	if f.Text != "" {
		dst.WriteByte(6)
		appendMeshCBORHead(dst, 3, uint64(len(f.Text)))
		dst.WriteString(f.Text)
	}
	if f.Seq != 0 {
		dst.WriteByte(20)
		if f.Seq >= 0 {
			appendMeshCBORHead(dst, 0, uint64(f.Seq))
		} else {
			appendMeshCBORHead(dst, 1, uint64(-1-f.Seq))
		}
	}
	return true
}

func readMeshCBORHead(buf []byte, pos int) (major byte, val uint64, next int, ok bool) {
	if pos >= len(buf) {
		return 0, 0, pos, false
	}
	b := buf[pos]
	major = b >> 5
	ai := b & 0x1f
	pos++
	switch {
	case ai < 24:
		return major, uint64(ai), pos, true
	case ai == 24:
		if pos+1 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(buf[pos]), pos + 1, true
	case ai == 25:
		if pos+2 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(binary.BigEndian.Uint16(buf[pos:])), pos + 2, true
	case ai == 26:
		if pos+4 > len(buf) {
			return 0, 0, pos, false
		}
		return major, uint64(binary.BigEndian.Uint32(buf[pos:])), pos + 4, true
	case ai == 27:
		if pos+8 > len(buf) {
			return 0, 0, pos, false
		}
		return major, binary.BigEndian.Uint64(buf[pos:]), pos + 8, true
	default:
		return 0, 0, pos, false
	}
}

func decodeFastMeshTurnFrame(buf []byte, f *meshTurnFrame) bool {
	if len(buf) == 0 || buf[0] < 0xa0 || buf[0] > 0xb7 {
		return false
	}
	count := int(buf[0] & 0x1f)
	pos := 1
	for i := 0; i < count; i++ {
		if pos >= len(buf) {
			return false
		}
		key := buf[pos]
		pos++
		switch key {
		case 1, 2, 3, 6:
			major, slen, next, ok := readMeshCBORHead(buf, pos)
			if !ok || major != 3 || slen > uint64(len(buf)-next) {
				return false
			}
			end := next + int(slen)
			s := buf[next:end]
			switch key {
			case 1:
				switch string(s) {
				case meshTurnFrameChunk:
					f.Kind = meshTurnFrameChunk
				case meshTurnFrameToolUse:
					f.Kind = meshTurnFrameToolUse
				case meshTurnFrameCancel:
					f.Kind = meshTurnFrameCancel
				case meshTurnFrameStatus:
					f.Kind = meshTurnFrameStatus
				case meshTurnFrameCheckpoint:
					f.Kind = meshTurnFrameCheckpoint
				case meshTurnFrameError:
					f.Kind = meshTurnFrameError
				case meshTurnFramePing:
					f.Kind = meshTurnFramePing
				case meshTurnFrameAttach:
					f.Kind = meshTurnFrameAttach
				case meshTurnFrameAck:
					f.Kind = meshTurnFrameAck
				default:
					f.Kind = string(s)
				}
			case 2:
				f.ReqID = string(s)
			case 3:
				f.TaskID = string(s)
			case 6:
				f.Text = string(s)
			}
			pos = end
		case 4, 20:
			major, v, next, ok := readMeshCBORHead(buf, pos)
			if !ok {
				return false
			}
			const maxInt64U = uint64(1<<63 - 1)
			var val int64
			switch major {
			case 0:
				if v > maxInt64U {
					return false
				}
				val = int64(v)
			case 1:
				if v > maxInt64U {
					return false
				}
				val = -1 - int64(v)
			default:
				return false
			}
			if key == 4 {
				f.DispatchSeq = val
			} else {
				f.Seq = val
			}
			pos = next
		default:
			return false
		}
	}
	return pos == len(buf)
}

type MeshTurnAuthPolicy struct {
	AllowedWorkdir, PermissionCeiling string
	BaseWorkdir                       string
	UseScratchDir                     bool
	AllowExec                         bool
	StateDir                          string
}
type MeshTurnAuthorizer func(peer mesh.PeerID, start *MeshTurnStartReq) (MeshTurnAuthPolicy, error)
type MeshAttachmentMaterializer func(ctx context.Context, peer mesh.PeerID, taskID string, atts []harness.Attachment) ([]harness.Attachment, []string, error)
type pendingMeshApproval struct {
	reqID  string
	req    harness.PermissionRequest
	respCh chan harness.PermissionResponse
}
type pendingMeshQuestion struct {
	reqID  string
	req    harness.QuestionRequest
	respCh chan harness.QuestionResponse
}

func estimateMeshFrameBytes(f *meshTurnFrame) int {
	n := 64 + len(f.Kind) + len(f.ReqID) + len(f.TaskID) + len(f.Text) + len(f.ErrorCode) + len(f.ErrorPath) + len(f.Code) + len(f.ActiveTool)
	if f.Result != nil {
		n += 128 + len(f.Result.Text) + len(f.Result.SessionID) + len(f.Result.Model)
	}
	return n
}

type remoteMeshRun struct {
	server      *MeshTurnServer
	runKey      string
	peer        mesh.PeerID
	taskID      string
	dispatchSeq int64
	cancel      context.CancelFunc

	mu               sync.Mutex
	baseSeq          int64
	lastSeq          int64
	events           []meshTurnFrame
	eventBytes       []int
	bufferedBytes    int
	eventHead        int
	eventCount       int
	notify           chan struct{}
	finished         bool
	doneCh           chan struct{}
	subEpoch         uint64
	subReplaced      chan struct{}
	hasSubscriber    bool
	detachTimer      *time.Timer
	retainTimer      *time.Timer
	pendingApprovals map[string]*pendingMeshApproval
	pendingQuestions map[string]*pendingMeshQuestion
}

func newRemoteMeshRun(server *MeshTurnServer, runKey string, peer mesh.PeerID, taskID string, dispatchSeq int64, cancel context.CancelFunc) *remoteMeshRun {
	return &remoteMeshRun{
		server:           server,
		runKey:           runKey,
		peer:             peer,
		taskID:           taskID,
		dispatchSeq:      dispatchSeq,
		cancel:           cancel,
		notify:           make(chan struct{}, 1),
		doneCh:           make(chan struct{}),
		pendingApprovals: make(map[string]*pendingMeshApproval),
		pendingQuestions: make(map[string]*pendingMeshQuestion),
	}
}

func (r *remoteMeshRun) signal() {
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

func (r *remoteMeshRun) dropOldestLocked() {
	if r.eventCount <= 0 {
		return
	}
	r.bufferedBytes -= r.eventBytes[r.eventHead]
	if r.bufferedBytes < 0 {
		r.bufferedBytes = 0
	}
	r.events[r.eventHead] = meshTurnFrame{}
	r.eventBytes[r.eventHead] = 0
	r.eventHead++
	if r.eventHead == len(r.events) {
		r.eventHead = 0
	}
	r.eventCount--
	r.baseSeq++
}

func (r *remoteMeshRun) appendEventLocked(f meshTurnFrame) int64 {
	r.lastSeq++
	f.Seq = r.lastSeq
	if f.TaskID == "" {
		f.TaskID = r.taskID
	}
	if f.DispatchSeq == 0 {
		f.DispatchSeq = r.dispatchSeq
	}
	sz := estimateMeshFrameBytes(&f)
	if r.eventCount == 0 {
		r.baseSeq = f.Seq
		r.eventHead = 0
		if len(r.events) == 0 {
			r.events = append(r.events, f)
			r.eventBytes = append(r.eventBytes, sz)
		} else {
			r.events[0] = f
			r.eventBytes[0] = sz
		}
		r.eventCount = 1
		r.bufferedBytes = sz
		return f.Seq
	}
	for r.eventCount > 0 && (r.eventCount >= maxMeshRunBufferedEvents || (r.bufferedBytes+sz > maxMeshRunBufferedBytes && r.eventCount > 1)) {
		r.dropOldestLocked()
	}
	if r.eventCount == 0 {
		r.baseSeq = f.Seq
		r.eventHead = 0
		r.events[0] = f
		r.eventBytes[0] = sz
		r.eventCount = 1
		r.bufferedBytes = sz
		return f.Seq
	}
	if len(r.events) < maxMeshRunBufferedEvents && r.eventHead == 0 && r.eventCount == len(r.events) {
		r.events = append(r.events, f)
		r.eventBytes = append(r.eventBytes, sz)
		r.eventCount++
		r.bufferedBytes += sz
		return f.Seq
	}
	if len(r.events) < maxMeshRunBufferedEvents && r.eventCount == len(r.events) {
		// Reorder to linear layout before growing capacity.
		ordered := make([]meshTurnFrame, r.eventCount, min(maxMeshRunBufferedEvents, r.eventCount*2))
		orderedBytes := make([]int, r.eventCount, cap(ordered))
		first := len(r.events) - r.eventHead
		copy(ordered, r.events[r.eventHead:])
		copy(ordered[first:], r.events[:r.eventHead])
		copy(orderedBytes, r.eventBytes[r.eventHead:])
		copy(orderedBytes[first:], r.eventBytes[:r.eventHead])
		r.events = append(ordered, f)
		r.eventBytes = append(orderedBytes, sz)
		r.eventHead = 0
		r.eventCount++
		r.bufferedBytes += sz
		return f.Seq
	}
	tail := (r.eventHead + r.eventCount) % len(r.events)
	r.events[tail] = f
	r.eventBytes[tail] = sz
	r.eventCount++
	r.bufferedBytes += sz
	return f.Seq
}

func (r *remoteMeshRun) appendEvent(f meshTurnFrame) int64 {
	r.mu.Lock()
	seq := r.appendEventLocked(f)
	r.mu.Unlock()
	r.signal()
	return seq
}

func (r *remoteMeshRun) sliceEventsAfterIntoLocked(cursor int64, dst []meshTurnFrame) []meshTurnFrame {
	dst = dst[:0]
	n := r.eventCount
	if n == 0 || cursor >= r.lastSeq {
		return dst
	}
	start := 0
	if cursor >= r.baseSeq {
		offset := cursor - r.baseSeq + 1
		if offset >= int64(n) {
			return dst
		}
		start = int(offset)
	}
	want := n - start
	capN := len(r.events)
	idx := r.eventHead + start
	if idx >= capN {
		idx -= capN
	}
	first := min(want, capN-idx)
	dst = append(dst, r.events[idx:idx+first]...)
	if rem := want - first; rem > 0 {
		dst = append(dst, r.events[:rem]...)
	}
	return dst
}

func (r *remoteMeshRun) markFinished(finalFrame meshTurnFrame, retain time.Duration) {
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		return
	}
	r.appendEventLocked(finalFrame)
	r.finished = true
	if r.detachTimer != nil {
		r.detachTimer.Stop()
		r.detachTimer = nil
	}
	if r.doneCh != nil {
		close(r.doneCh)
	}
	if retain > 0 && r.server != nil {
		r.retainTimer = time.AfterFunc(retain, func() {
			r.server.expireFinishedRun(r)
		})
	}
	r.mu.Unlock()
	r.signal()
}

func (r *remoteMeshRun) stopTimersLocked() {
	if r.detachTimer != nil {
		r.detachTimer.Stop()
		r.detachTimer = nil
	}
	if r.retainTimer != nil {
		r.retainTimer.Stop()
		r.retainTimer = nil
	}
	if r.subReplaced != nil {
		close(r.subReplaced)
		r.subReplaced = nil
	}
}

func (r *remoteMeshRun) onDetachGraceExpired(expectedEpoch uint64) {
	r.mu.Lock()
	if r.finished || r.hasSubscriber || r.subEpoch != expectedEpoch {
		r.mu.Unlock()
		return
	}
	r.detachTimer = nil
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type MeshTurnServer struct {
	local              Executor
	auth               MeshTurnAuthorizer
	materializer       MeshAttachmentMaterializer
	wtLocker           *worktree.Locker
	baseCtx            context.Context
	baseCancel         context.CancelFunc
	mu                 sync.Mutex
	closed             bool
	node               *mesh.Node
	runs               map[string]*remoteMeshRun
	detachedRunGrace   time.Duration
	completedRetention time.Duration
	bootstrapMgrs      map[string]*runtimeenv.BootstrapManager
	wg                 sync.WaitGroup
}

func NewMeshTurnServer(local Executor, auth MeshTurnAuthorizer) *MeshTurnServer {
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &MeshTurnServer{
		local:         local,
		auth:          auth,
		wtLocker:      worktree.NewLocker(),
		baseCtx:       baseCtx,
		baseCancel:    baseCancel,
		runs:          make(map[string]*remoteMeshRun),
		bootstrapMgrs: make(map[string]*runtimeenv.BootstrapManager),
	}
}

// SetDetachedRunGrace overrides how long a remote Mesh run stays alive without
// an attached consumer stream before being canceled to prevent orphan leaks.
func (s *MeshTurnServer) SetDetachedRunGrace(d time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.detachedRunGrace = d
	s.mu.Unlock()
}

// SetCompletedRunRetention overrides how long a finished remote Mesh run keeps
// its terminal event buffered for late reattach before eviction.
func (s *MeshTurnServer) SetCompletedRunRetention(d time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.completedRetention = d
	s.mu.Unlock()
}

func (s *MeshTurnServer) effectiveDetachedRunGrace() time.Duration {
	if s == nil {
		return defaultMeshDetachedRunGrace
	}
	s.mu.Lock()
	d := s.detachedRunGrace
	s.mu.Unlock()
	if d <= 0 {
		return defaultMeshDetachedRunGrace
	}
	return d
}

func (s *MeshTurnServer) effectiveCompletedRunRetention() time.Duration {
	if s == nil {
		return defaultMeshCompletedRunRetention
	}
	s.mu.Lock()
	d := s.completedRetention
	s.mu.Unlock()
	if d <= 0 {
		return defaultMeshCompletedRunRetention
	}
	return d
}

func (s *MeshTurnServer) expireFinishedRun(run *remoteMeshRun) {
	if s == nil || run == nil {
		return
	}
	s.mu.Lock()
	if s.runs[run.runKey] == run {
		delete(s.runs, run.runKey)
	}
	s.mu.Unlock()
	run.mu.Lock()
	if run.retainTimer != nil {
		run.retainTimer.Stop()
		run.retainTimer = nil
	}
	run.mu.Unlock()
}

func (s *MeshTurnServer) ackRemoteRun(peer mesh.PeerID, taskID string, dispatchSeq int64) {
	if s == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	key := meshTurnRunKey(peer, taskID)
	s.mu.Lock()
	run := s.runs[key]
	if run != nil && dispatchSeq > 0 && run.dispatchSeq > 0 && run.dispatchSeq != dispatchSeq {
		run = nil
	}
	if run != nil {
		run.mu.Lock()
		fin := run.finished
		if fin {
			if run.retainTimer != nil {
				run.retainTimer.Stop()
				run.retainTimer = nil
			}
		}
		run.mu.Unlock()
		if fin {
			delete(s.runs, key)
		}
	}
	s.mu.Unlock()
}

func (s *MeshTurnServer) bootstrapManagerFor(stateDir string) *runtimeenv.BootstrapManager {
	key := strings.TrimSpace(stateDir)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bootstrapMgrs == nil {
		s.bootstrapMgrs = make(map[string]*runtimeenv.BootstrapManager)
	}
	if mgr := s.bootstrapMgrs[key]; mgr != nil {
		return mgr
	}
	mgr := runtimeenv.NewBootstrapManager(key)
	s.bootstrapMgrs[key] = mgr
	return mgr
}
func (s *MeshTurnServer) SetAttachmentMaterializer(fn MeshAttachmentMaterializer) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.materializer = fn
	s.mu.Unlock()
}
func (s *MeshTurnServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamAgentTurn, s.handleStream)
}
func (s *MeshTurnServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	n := s.node
	s.node = nil
	runs := make([]*remoteMeshRun, 0, len(s.runs))
	for _, r := range s.runs {
		if r != nil {
			runs = append(runs, r)
		}
	}
	s.runs = make(map[string]*remoteMeshRun)
	baseCancel := s.baseCancel
	s.mu.Unlock()
	if n != nil {
		n.HandleStream(mesh.StreamAgentTurn, nil)
	}
	if baseCancel != nil {
		baseCancel()
	}
	for _, r := range runs {
		r.mu.Lock()
		r.stopTimersLocked()
		c := r.cancel
		r.mu.Unlock()
		if c != nil {
			c()
		}
	}
	s.wg.Wait()
}
func meshTurnRunKey(peer mesh.PeerID, taskID string) string {
	return peer.String() + ":" + strings.TrimSpace(taskID)
}
func meshPermModeRank(mode string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case config.PermissionModePlan:
		return 0, true
	case config.PermissionModeAsk, "edit":
		return 1, true
	case config.PermissionModeAuto:
		return 2, true
	default:
		return 0, false
	}
}
func normalizeMeshPermMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case config.PermissionModePlan:
		return config.PermissionModePlan
	case config.PermissionModeAsk, "edit":
		return config.PermissionModeAsk
	case config.PermissionModeAuto:
		return config.PermissionModeAuto
	default:
		return ""
	}
}
func restrictPermissionMode(requested, ceiling string) string {
	ceil, req := normalizeMeshPermMode(ceiling), normalizeMeshPermMode(requested)
	if ceil == "" {
		if req != "" {
			return req
		}
		return strings.TrimSpace(requested)
	}
	if req == "" {
		return ceil
	}
	rRank, rOK := meshPermModeRank(req)
	cRank, cOK := meshPermModeRank(ceil)
	if !rOK {
		req, rRank = config.PermissionModeAsk, 1
	}
	if !cOK {
		return config.PermissionModePlan
	}
	return zzPick(cRank < rRank, ceil, req)
}
func (s *MeshTurnServer) cancelActiveTurn(peer mesh.PeerID, taskID string, dispatchSeq int64, reason string) {
	key := meshTurnRunKey(peer, taskID)
	s.mu.Lock()
	run := s.runs[key]
	if run != nil && dispatchSeq > 0 && run.dispatchSeq > 0 && run.dispatchSeq != dispatchSeq {
		run = nil
	}
	if run != nil {
		delete(s.runs, key)
	}
	s.mu.Unlock()
	if run != nil {
		run.mu.Lock()
		if run.detachTimer != nil {
			run.detachTimer.Stop()
			run.detachTimer = nil
		}
		if run.retainTimer != nil {
			run.retainTimer.Stop()
			run.retainTimer = nil
		}
		c := run.cancel
		run.mu.Unlock()
		if c != nil {
			c()
		}
	}
	if s.local != nil && strings.TrimSpace(taskID) != "" {
		_ = s.local.CancelTurn(context.Background(), taskID, dispatchSeq, reason)
	}
}

func (s *MeshTurnServer) streamRemoteRun(streamCtx context.Context, br *bufio.Reader, fw *meshTurnFrameWriter, stream io.ReadWriteCloser, run *remoteMeshRun, afterSeq int64) {
	if s == nil || run == nil {
		return
	}
	replaced := make(chan struct{})
	run.mu.Lock()
	if run.subReplaced != nil {
		close(run.subReplaced)
	}
	if run.detachTimer != nil {
		run.detachTimer.Stop()
		run.detachTimer = nil
	}
	run.subEpoch++
	myEpoch := run.subEpoch
	run.subReplaced = replaced
	run.hasSubscriber = true
	run.mu.Unlock()

	defer func() {
		grace := s.effectiveDetachedRunGrace()
		run.mu.Lock()
		if run.subEpoch == myEpoch {
			if run.subReplaced == replaced {
				run.subReplaced = nil
			}
			run.hasSubscriber = false
			if !run.finished && grace > 0 {
				if run.detachTimer != nil {
					run.detachTimer.Stop()
				}
				epoch := myEpoch
				run.detachTimer = time.AfterFunc(grace, func() {
					run.onDetachGraceExpired(epoch)
				})
			}
		}
		run.mu.Unlock()
	}()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			f, rerr := readMeshTurnFrame(br)
			if rerr != nil {
				// Transport error/EOF only detaches this stream; do NOT cancel
				// the remote run so the client can reattach seamlessly.
				return
			}
			switch f.Kind {
			case meshTurnFramePing:
				continue
			case meshTurnFrameAck:
				s.ackRemoteRun(run.peer, run.taskID, run.dispatchSeq)
				return
			case meshTurnFrameCancel:
				if f.DispatchSeq == 0 || run.dispatchSeq == 0 || f.DispatchSeq == run.dispatchSeq {
					s.cancelActiveTurn(run.peer, run.taskID, run.dispatchSeq, f.Text)
					return
				}
			case meshTurnFrameApprovalResp:
				run.mu.Lock()
				pa := run.pendingApprovals[f.ReqID]
				if pa != nil {
					delete(run.pendingApprovals, f.ReqID)
				}
				run.mu.Unlock()
				if pa != nil {
					resp := harness.PermissionResponse{Decision: "reject", Reason: "empty approval response"}
					if f.ApprovalResp != nil {
						resp = *f.ApprovalResp
					}
					select {
					case pa.respCh <- resp:
					default:
					}
				}
			case meshTurnFrameQuestionResp:
				run.mu.Lock()
				pq := run.pendingQuestions[f.ReqID]
				if pq != nil {
					delete(run.pendingQuestions, f.ReqID)
				}
				run.mu.Unlock()
				if pq != nil {
					resp := harness.QuestionResponse{Cancelled: true, Message: "empty question response"}
					if f.QuestionResp != nil {
						resp = *f.QuestionResp
					}
					select {
					case pq.respCh <- resp:
					default:
					}
				}
			}
		}
	}()

	keepaliveStop, keepaliveDone := make(chan struct{}), make(chan struct{})
	var stopKeepaliveOnce sync.Once
	stopKeepalive := func() {
		stopKeepaliveOnce.Do(func() {
			close(keepaliveStop)
			<-keepaliveDone
		})
	}
	go func() {
		defer close(keepaliveDone)
		interval := effectiveMeshTurnKeepaliveInterval()
		if interval <= 0 {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-keepaliveStop:
				return
			case <-s.baseCtx.Done():
				return
			case <-streamCtx.Done():
				return
			case <-ticker.C:
				if err := fw.WriteFrame(meshTurnFrame{Kind: meshTurnFramePing, TaskID: run.taskID, DispatchSeq: run.dispatchSeq}); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		stopKeepalive()
		_ = stream.Close()
		<-readDone
	}()

	cursor := afterSeq
	sentApprovals := make(map[string]bool)
	sentQuestions := make(map[string]bool)
	var batchBuf []meshTurnFrame
	for {
		run.mu.Lock()
		batchBuf = run.sliceEventsAfterIntoLocked(cursor, batchBuf)
		var promptFrames []meshTurnFrame
		for reqID, pa := range run.pendingApprovals {
			if !sentApprovals[reqID] {
				cp := pa.req
				promptFrames = append(promptFrames, meshTurnFrame{Kind: meshTurnFrameApprovalReq, ReqID: reqID, TaskID: run.taskID, DispatchSeq: run.dispatchSeq, ApprovalReq: &cp})
				sentApprovals[reqID] = true
			}
		}
		for reqID := range sentApprovals {
			if _, ok := run.pendingApprovals[reqID]; !ok {
				delete(sentApprovals, reqID)
			}
		}
		for reqID, pq := range run.pendingQuestions {
			if !sentQuestions[reqID] {
				cp := pq.req
				promptFrames = append(promptFrames, meshTurnFrame{Kind: meshTurnFrameQuestionReq, ReqID: reqID, TaskID: run.taskID, DispatchSeq: run.dispatchSeq, QuestionReq: &cp})
				sentQuestions[reqID] = true
			}
		}
		for reqID := range sentQuestions {
			if _, ok := run.pendingQuestions[reqID]; !ok {
				delete(sentQuestions, reqID)
			}
		}
		finished, lastSeq := run.finished, run.lastSeq
		run.mu.Unlock()

		for i := range batchBuf {
			if err := fw.WriteFrame(batchBuf[i]); err != nil {
				return
			}
			if batchBuf[i].Seq > cursor {
				cursor = batchBuf[i].Seq
			}
		}
		for i := range promptFrames {
			if err := fw.WriteFrame(promptFrames[i]); err != nil {
				return
			}
		}
		if finished && cursor >= lastSeq {
			return
		}
		select {
		case <-run.notify:
		case <-replaced:
			return
		case <-readDone:
			return
		case <-streamCtx.Done():
			return
		case <-s.baseCtx.Done():
			return
		}
	}
}

func (s *MeshTurnServer) handleStream(ctx context.Context, remotePeer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	if s == nil || remotePeer.IsZero() {
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	br, fw := bufio.NewReaderSize(stream, meshTurnIOBufSize), &meshTurnFrameWriter{w: stream}
	first, err := readMeshTurnFrame(br)
	if err != nil {
		return
	}
	switch first.Kind {
	case meshTurnFrameCancel:
		s.cancelActiveTurn(remotePeer, first.TaskID, first.DispatchSeq, first.Text)
		return
	case meshTurnFrameAck:
		s.ackRemoteRun(remotePeer, first.TaskID, first.DispatchSeq)
		return
	case meshTurnFrameAttach:
		taskID := strings.TrimSpace(first.TaskID)
		if taskID == "" {
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, ErrorCode: meshTurnErrCodeRunNotFound, Text: "taskId is required for attach"})
			return
		}
		key := meshTurnRunKey(remotePeer, taskID)
		s.mu.Lock()
		run := s.runs[key]
		if run != nil && first.DispatchSeq > 0 && run.dispatchSeq > 0 && run.dispatchSeq != first.DispatchSeq {
			run = nil
		}
		s.mu.Unlock()
		if run == nil {
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: first.DispatchSeq, ErrorCode: meshTurnErrCodeRunNotFound, Text: "remote mesh turn run not found"})
			return
		}
		s.streamRemoteRun(ctx, br, fw, stream, run, first.AfterSeq)
		return
	}
	if first.Kind != meshTurnFrameStart || first.Start == nil {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: first.TaskID, DispatchSeq: first.DispatchSeq, Text: "expected start frame"})
		return
	}
	start := first.Start
	taskID := strings.TrimSpace(start.TaskID)
	zzSet(taskID == "", &taskID, strings.TrimSpace(first.TaskID))
	if taskID == "" {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, Text: "taskId is required"})
		return
	}
	if start.TaskID = taskID; s.local == nil {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "local executor unavailable"})
		return
	}
	if s.auth == nil {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "agent turn authorization unavailable"})
		return
	}
	policy, authErr := s.auth(remotePeer, start)
	if authErr != nil {
		errFrame := meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: authErr.Error()}
		if werr, ok := protocol.AsWorkspaceNotAuthorized(authErr); ok {
			errFrame.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
			errFrame.ErrorPath = werr.Path
		}
		_ = fw.WriteFrame(errFrame)
		return
	}
	// Always strip caller-local filesystem paths and untrusted BotConfig fields
	// before applying host-authorized policy.
	iso := strings.ToLower(strings.TrimSpace(start.Isolation))
	isIsolated := iso == worktree.IsolationWorktree || iso == worktree.IsolationTempDir
	if isIsolated && (strings.TrimSpace(start.WorktreePath) == "" || policy.UseScratchDir || strings.TrimSpace(policy.AllowedWorkdir) == "") {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "isolated task workspace was removed or missing"})
		return
	}
	effWorkdir := strings.TrimSpace(policy.AllowedWorkdir)
	effWorktreePath := ""
	var scratchDir string
	if policy.UseScratchDir || effWorkdir == "" {
		dir, mkErr := os.MkdirTemp("", "pebble-mesh-turn-*")
		if mkErr != nil {
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "create isolated mesh turn directory: " + mkErr.Error()})
			return
		}
		_ = os.Chmod(dir, 0o700)
		scratchDir = dir
		effWorkdir = dir
	} else if strings.TrimSpace(start.WorktreePath) != "" {
		effWorktreePath = effWorkdir
		effWorkdir = worktree.EffectiveExecDir(effWorktreePath, iso, strings.TrimSpace(policy.BaseWorkdir), effWorktreePath)
	}

	turnBase, _ := harness.WithTurnTimeoutPauseGroup(s.baseCtx)
	turnCtx, turnCancel := harness.NewTurnTimeout(turnBase, start.TimeoutSec)
	runKey := meshTurnRunKey(remotePeer, taskID)
	run := newRemoteMeshRun(s, runKey, remotePeer, taskID, start.DispatchSeq, turnCancel)

	var prevRun *remoteMeshRun
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		turnCancel()
		if scratchDir != "" {
			_ = os.RemoveAll(scratchDir)
		}
		return
	}
	if prev := s.runs[runKey]; prev != nil {
		prevRun = prev
	}
	s.runs[runKey] = run
	s.wg.Add(1)
	s.mu.Unlock()

	if prevRun != nil {
		prevRun.mu.Lock()
		prevRun.stopTimersLocked()
		pc := prevRun.cancel
		prevRun.mu.Unlock()
		if pc != nil {
			pc()
		}
	}

	go s.executeRemoteMeshRun(run, turnCtx, turnCancel, start, policy, iso, effWorkdir, effWorktreePath, scratchDir)
	s.streamRemoteRun(ctx, br, fw, stream, run, 0)
}

func (s *MeshTurnServer) executeRemoteMeshRun(
	run *remoteMeshRun,
	turnCtx context.Context,
	turnCancel context.CancelFunc,
	start *MeshTurnStartReq,
	policy MeshTurnAuthPolicy,
	iso, effWorkdir, effWorktreePath, scratchDir string,
) {
	defer s.wg.Done()
	defer turnCancel()
	if scratchDir != "" {
		defer func() { _ = os.RemoveAll(scratchDir) }()
	}
	taskID := run.taskID
	requestedPermRaw := cmp.Or(strings.TrimSpace(start.PermissionMode), strings.TrimSpace(start.Bot.PermissionMode))
	requestedPermNorm := restrictPermissionMode(requestedPermRaw, "")
	effPermMode := restrictPermissionMode(requestedPermRaw, policy.PermissionCeiling)
	filteredUserEnv, blockedUserEnvKeys := config.FilterRemoteUserEnv(start.UserEnv)
	defer func() {
		clear(filteredUserEnv)
		clear(start.UserEnv)
	}()
	var redactSecrets []string
	if len(start.SensitiveEnvKeys) > 0 && len(filteredUserEnv) > 0 {
		for _, k := range start.SensitiveEnvKeys {
			if v := filteredUserEnv[k]; v != "" {
				redactSecrets = append(redactSecrets, v)
			}
		}
	}

	emitNotice := func(code, message string, details map[string]any) {
		run.appendEvent(meshTurnFrame{Kind: meshTurnFrameNotice, TaskID: taskID, DispatchSeq: start.DispatchSeq, Code: code, Text: message, Details: details})
	}
	run.appendEvent(meshTurnFrame{
		Kind:        meshTurnFrameStatus,
		TaskID:      taskID,
		DispatchSeq: start.DispatchSeq,
		Text:        "running",
		Caps:        []string{protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup, protocol.CapNodeMeshTurnReattach, protocol.CapNodeWorktrees},
	})
	if effPermMode != requestedPermNorm {
		ceilingNorm := strings.TrimSpace(policy.PermissionCeiling)
		if ceilingNorm == "" {
			ceilingNorm = effPermMode
		}
		run.appendEvent(meshTurnFrame{
			Kind:        meshTurnFramePermissionClamped,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			PermissionClamp: &PermissionClampInfo{
				RequestedMode: requestedPermNorm,
				EffectiveMode: effPermMode,
				CeilingMode:   ceilingNorm,
				DeviceID:      s.local.PeerID(),
				Reason:        PermissionClampReasonDeviceCeiling,
			},
		})
	}
	if len(blockedUserEnvKeys) > 0 {
		emitNotice(protocol.NoticeRemoteEnvKeysBlocked, fmt.Sprintf("Blocked restricted remote environment variable(s): %s", strings.Join(blockedUserEnvKeys, ", ")), map[string]any{"keys": blockedUserEnvKeys})
	}

	botCfg := config.BotConfig{
		ID:               cmp.Or(strings.TrimSpace(start.Bot.ID), "remote-task"),
		Name:             strings.TrimSpace(start.Bot.Name),
		Workspace:        effWorkdir,
		Harness:          strings.TrimSpace(start.Bot.Harness),
		Model:            strings.TrimSpace(start.Bot.Model),
		ModelOptions:     config.CloneModelOptions(start.Bot.ModelOptions),
		Agent:            strings.TrimSpace(start.Bot.Agent),
		Env:              filteredUserEnv,
		PermissionMode:   effPermMode,
		WorkspaceSandbox: start.WorkspaceSandbox || start.Bot.WorkspaceSandbox,
		TimeoutSec:       cmp.Or(start.TimeoutSec, start.Bot.TimeoutSec),
	}
	promptText := start.Prompt
	if summary := strings.TrimSpace(start.ContextSummary); summary != "" {
		if strings.TrimSpace(promptText) != "" {
			promptText = summary + "\n\n" + promptText
		} else {
			promptText = summary
		}
	}
	turnAttachments := append([]harness.Attachment(nil), start.Attachments...)
	var readOnlyPaths []string
	if len(turnAttachments) > 0 {
		s.mu.Lock()
		mat := s.materializer
		s.mu.Unlock()
		if mat != nil {
			matAtts, roPaths, matErr := mat(turnCtx, run.peer, taskID, turnAttachments)
			if matErr != nil {
				run.markFinished(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "materialize remote attachments: " + matErr.Error()}, s.effectiveCompletedRunRetention())
				return
			}
			turnAttachments, readOnlyPaths = matAtts, roPaths
		} else {
			for i := range turnAttachments {
				turnAttachments[i].Path = ""
				turnAttachments[i].WorkspacePath = ""
			}
		}
	}
	chunkBatcher := newMeshChunkBatcher(func(chunk string) {
		run.appendEvent(meshTurnFrame{Kind: meshTurnFrameChunk, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: chunk})
	})
	defer chunkBatcher.Flush()
	thoughtBatcher := newMeshChunkBatcher(func(chunk string) {
		run.appendEvent(meshTurnFrame{Kind: meshTurnFrameThought, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: chunk})
	})
	defer thoughtBatcher.Flush()
	var reqSeq atomic.Uint64
	filteredExtraEnv := filterMeshAgentExtraEnv(start.ExtraEnv)
	mcpHubURL := sanitizeRemoteMCPHubURL(start.MCPHubURL)
	req := TurnRequest{
		TaskID: taskID, DispatchSeq: start.DispatchSeq, IsFollowUp: start.IsFollowUp, Bot: botCfg, Prompt: promptText, Attachments: turnAttachments, SessionID: start.SessionID, Ephemeral: start.Ephemeral, NoPool: start.NoPool, SkipWorkspaceWrites: start.SkipWorkspaceWrites, WorkspaceSandbox: start.WorkspaceSandbox || botCfg.WorkspaceSandbox, ReadOnlyPaths: readOnlyPaths, PermissionMode: effPermMode, ConfigWorkspace: "", Workdir: effWorkdir, WorkspaceID: start.WorkspaceID, Isolation: start.Isolation, WorktreePath: effWorktreePath, WorktreeBranch: start.WorktreeBranch, BaseRef: start.BaseRef,
		ContextSummary: start.ContextSummary, SystemPromptAppend: start.SystemPromptAppend, MCPHubURL: mcpHubURL, ExtraEnv: filteredExtraEnv, RedactSecrets: redactSecrets, TimeoutSec: start.TimeoutSec,
		OnText: func(chunk string) {
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Append(chunk)
		},
		OnThought: func(chunk string) {
			if chunk != "" {
				harness.TouchTurnTimeout(turnCtx)
				thoughtBatcher.Append(chunk)
			}
		},
		OnPlan: func(plan harness.PlanProgress) {
			harness.TouchTurnTimeout(turnCtx)
			thoughtBatcher.Flush()
			cp := plan
			run.appendEvent(meshTurnFrame{Kind: meshTurnFramePlan, TaskID: taskID, DispatchSeq: start.DispatchSeq, Plan: &cp})
		},
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			thoughtBatcher.Flush()
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameToolUse, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: toolName})
		},
		OnToolState: func(openCount int, activeTool string) {
			harness.TouchTurnTimeout(turnCtx)
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameToolState, TaskID: taskID, DispatchSeq: start.DispatchSeq, OpenTools: openCount, ActiveTool: activeTool})
		},
		OnUsage: func(usedTokens, windowTokens int) {
			if usedTokens <= 0 {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameUsage, TaskID: taskID, DispatchSeq: start.DispatchSeq, ContextTokens: usedTokens, ContextWindowTokens: windowTokens})
		},
		OnStatus: func(status string) {
			if status == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameStatus, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: status})
		},
		OnCheckpoint: func(ref string) {
			if ref == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameCheckpoint, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: ref})
		},
		OnPermission: func(pCtx context.Context, pReq harness.PermissionRequest) (harness.PermissionResponse, error) {
			chunkBatcher.Flush()
			defer harness.PauseTurnTimeout(pCtx)()
			defer harness.PauseTurnTimeout(turnCtx)()
			reqID := strings.TrimSpace(pReq.ID)
			if reqID == "" {
				reqID = fmt.Sprintf("perm-%d", reqSeq.Add(1))
				pReq.ID = reqID
			}
			pa := &pendingMeshApproval{reqID: reqID, req: pReq, respCh: make(chan harness.PermissionResponse, 1)}
			run.mu.Lock()
			run.pendingApprovals[reqID] = pa
			run.mu.Unlock()
			run.signal()
			defer func() {
				run.mu.Lock()
				if run.pendingApprovals[reqID] == pa {
					delete(run.pendingApprovals, reqID)
				}
				run.mu.Unlock()
			}()
			select {
			case resp := <-pa.respCh:
				return resp, nil
			case <-pCtx.Done():
				return harness.PermissionResponse{Decision: "reject", Reason: pCtx.Err().Error()}, pCtx.Err()
			case <-turnCtx.Done():
				return harness.PermissionResponse{Decision: "reject", Reason: turnCtx.Err().Error()}, turnCtx.Err()
			}
		},
		OnQuestion: func(qCtx context.Context, qReq harness.QuestionRequest) (harness.QuestionResponse, error) {
			chunkBatcher.Flush()
			defer harness.PauseTurnTimeout(qCtx)()
			defer harness.PauseTurnTimeout(turnCtx)()
			reqID := strings.TrimSpace(qReq.ID)
			if reqID == "" {
				reqID = fmt.Sprintf("q-%d", reqSeq.Add(1))
				qReq.ID = reqID
			}
			pq := &pendingMeshQuestion{reqID: reqID, req: qReq, respCh: make(chan harness.QuestionResponse, 1)}
			run.mu.Lock()
			run.pendingQuestions[reqID] = pq
			run.mu.Unlock()
			run.signal()
			defer func() {
				run.mu.Lock()
				if run.pendingQuestions[reqID] == pq {
					delete(run.pendingQuestions, reqID)
				}
				run.mu.Unlock()
			}()
			select {
			case resp := <-pq.respCh:
				return resp, nil
			case <-qCtx.Done():
				return harness.QuestionResponse{Cancelled: true, Message: qCtx.Err().Error()}, qCtx.Err()
			case <-turnCtx.Done():
				return harness.QuestionResponse{Cancelled: true, Message: turnCtx.Err().Error()}, turnCtx.Err()
			}
		},
	}
	if setupCmd := strings.TrimSpace(start.SetupCommand); setupCmd != "" {
		switch {
		case !policy.AllowExec:
			emitNotice(protocol.NoticeRemoteSetupSkippedNoExecPerm, "Skipped remote setup command because exec permission is not enabled on the target node.", nil)
		case effPermMode == config.PermissionModePlan:
			emitNotice(protocol.NoticeRemoteSetupSkippedPlanMode, "Skipped remote setup command because effective permission mode is plan.", nil)
		case policy.UseScratchDir:
			emitNotice(protocol.NoticeRemoteSetupSkippedScratchDir, "Skipped remote setup command because the task is running in a temporary scratch directory without an authorized workspace.", nil)
		default:
			wdSum := sha256.Sum256([]byte(effWorkdir))
			stampBotID := botCfg.ID + "-" + hex.EncodeToString(wdSum[:6])
			if _, bErr := s.bootstrapManagerFor(policy.StateDir).EnsureReady(turnCtx, runtimeenv.BootstrapRequest{
				BotID:         stampBotID,
				Workdir:       effWorkdir,
				SetupCommand:  setupCmd,
				ExtraEnv:      filteredUserEnv,
				RedactSecrets: redactSecrets,
			}); bErr != nil {
				redactedErr := harness.RedactString(bErr.Error(), redactSecrets)
				emitNotice(protocol.NoticeRemoteSetupFailed, fmt.Sprintf("Remote setup command failed: %s", redactedErr), map[string]any{"error": redactedErr})
				if strings.EqualFold(filteredExtraEnv["PEBBLE_TASK_KIND"], "routine") {
					chunkBatcher.Flush()
					thoughtBatcher.Flush()
					run.markFinished(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: redactedErr}, s.effectiveCompletedRunRetention())
					return
				}
			}
		}
	}
	res, runErr := s.local.RunTurn(turnCtx, req)
	chunkBatcher.Flush()
	thoughtBatcher.Flush()
	if iso == worktree.IsolationWorktree || iso == worktree.IsolationCurrent {
		ckptCtx, ckptCancel := worktree.DetachedGitContext(s.baseCtx, 20*time.Second)
		ckptRef, ckptErr := worktree.CaptureCheckpoint(ckptCtx, s.wtLocker, worktree.CheckpointRequest{
			TaskID:       taskID,
			Isolation:    iso,
			Workdir:      cmp.Or(strings.TrimSpace(policy.BaseWorkdir), effWorkdir),
			WorktreePath: effWorktreePath,
			BaseRef:      strings.TrimSpace(start.BaseRef),
		})
		ckptCancel()
		if ckptErr == nil && strings.TrimSpace(ckptRef) != "" {
			run.appendEvent(meshTurnFrame{Kind: meshTurnFrameCheckpoint, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: strings.TrimSpace(ckptRef)})
		}
	}
	if runErr != nil {
		errText := harness.RedactString(runErr.Error(), redactSecrets)
		errFrame := meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: errText}
		if werr, ok := protocol.AsWorkspaceNotAuthorized(runErr); ok {
			errFrame.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
			errFrame.ErrorPath = werr.Path
		}
		run.markFinished(errFrame, s.effectiveCompletedRunRetention())
		return
	}
	if res == nil {
		res = &harness.TurnResult{BotID: botCfg.ID, SessionID: start.SessionID}
	}
	res.BotID = cmp.Or(res.BotID, botCfg.ID)
	run.markFinished(meshTurnFrame{Kind: meshTurnFrameDone, TaskID: taskID, DispatchSeq: start.DispatchSeq, Result: res}, s.effectiveCompletedRunRetention())
}

type MeshRemoteExecutor struct {
	deviceID                string
	peer                    mesh.PeerID
	node                    *mesh.Node
	inspectFn               func(context.Context) (PeerCapability, error)
	mu                      sync.Mutex
	started                 map[string]bool
	reconnectWindow         time.Duration
	reconnectInitialBackoff time.Duration
	reconnectMaxBackoff     time.Duration
	streamOpener            func(ctx context.Context) (io.ReadWriteCloser, net.Addr, error)
	lastActivityNano        atomic.Int64
}

// SetReconnectPolicy overrides the client stream-reattach total window and
// exponential backoff bounds (intended for tests or tuning).
func (e *MeshRemoteExecutor) SetReconnectPolicy(window, initialBackoff, maxBackoff time.Duration) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.reconnectWindow = window
	e.reconnectInitialBackoff = initialBackoff
	e.reconnectMaxBackoff = maxBackoff
	e.mu.Unlock()
}

func (e *MeshRemoteExecutor) effectiveReconnectPolicy() (window, initialBackoff, maxBackoff time.Duration) {
	if e == nil {
		return defaultMeshReconnectWindow, defaultMeshReconnectInitialBackoff, defaultMeshReconnectMaxBackoff
	}
	e.mu.Lock()
	window = e.reconnectWindow
	initialBackoff = e.reconnectInitialBackoff
	maxBackoff = e.reconnectMaxBackoff
	e.mu.Unlock()
	if window <= 0 {
		window = defaultMeshReconnectWindow
	}
	if initialBackoff <= 0 {
		initialBackoff = defaultMeshReconnectInitialBackoff
	}
	if maxBackoff <= 0 {
		maxBackoff = defaultMeshReconnectMaxBackoff
	}
	if maxBackoff < initialBackoff {
		maxBackoff = initialBackoff
	}
	return window, initialBackoff, maxBackoff
}

func (e *MeshRemoteExecutor) openTurnStream(ctx context.Context) (io.ReadWriteCloser, net.Addr, error) {
	e.mu.Lock()
	opener := e.streamOpener
	e.mu.Unlock()
	if opener != nil {
		return opener(ctx)
	}
	if e.node == nil || e.peer.IsZero() {
		return nil, nil, fmt.Errorf("mesh peer %q is unavailable", e.PeerID())
	}
	stream, err := e.node.OpenStream(ctx, e.peer, mesh.StreamAgentTurn)
	if err != nil {
		return nil, e.node.PeerRemoteAddr(e.peer), err
	}
	return stream, meshStreamRemoteAddr(stream, e.node, e.peer), nil
}

func isDirectWANStreamAddr(addr net.Addr) bool {
	for addr != nil {
		if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
			addr = mpa.Underlying
			continue
		}
		if mpa, ok := addr.(*mesh.MeshPeerAddr); ok && mpa != nil {
			addr = mpa.Underlying
			continue
		}
		break
	}
	ua, ok := addr.(*net.UDPAddr)
	if !ok || ua == nil || ua.IP == nil {
		return false
	}
	return !ua.IP.IsLoopback() && !mesh.IsLANIP(ua.IP) && !mesh.IsCGNATIP(ua.IP)
}

func meshStreamRemoteAddr(stream io.ReadWriteCloser, node *mesh.Node, peer mesh.PeerID) net.Addr {
	if nc, ok := stream.(interface{ RemoteAddr() net.Addr }); ok {
		if addr := nc.RemoteAddr(); addr != nil {
			return addr
		}
	}
	if node != nil && !peer.IsZero() {
		return node.PeerRemoteAddr(peer)
	}
	return nil
}

// LastActivityAt returns the timestamp of the most recent frame received on
// this remote executor (including transport keepalive pings).
func (e *MeshRemoteExecutor) LastActivityAt() time.Time {
	if e == nil {
		return time.Time{}
	}
	ns := e.lastActivityNano.Load()
	if ns <= 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (e *MeshRemoteExecutor) touchActivity() {
	if e == nil {
		return
	}
	e.lastActivityNano.Store(time.Now().UnixNano())
}

func (e *MeshRemoteExecutor) reportDirectPathFailure(remoteAddr net.Addr, err error) {
	if e == nil || e.node == nil || e.peer.IsZero() || err == nil {
		return
	}
	if isDirectWANStreamAddr(remoteAddr) {
		e.node.ReportDirectPathFailure(e.peer, err)
	}
}

func (e *MeshRemoteExecutor) reportDirectPathSuccess(remoteAddr net.Addr) {
	if e == nil || e.node == nil || e.peer.IsZero() {
		return
	}
	if isDirectWANStreamAddr(remoteAddr) {
		e.node.ReportDirectPathSuccess(e.peer)
	}
}

var _ Executor = (*MeshRemoteExecutor)(nil)

func NewMeshRemoteExecutor(deviceID string, peer mesh.PeerID, node *mesh.Node, inspectFn func(context.Context) (PeerCapability, error)) *MeshRemoteExecutor {
	id := strings.TrimSpace(deviceID)
	if id == "" && !peer.IsZero() {
		id = peer.String()
	}
	return &MeshRemoteExecutor{deviceID: id, peer: peer, node: node, inspectFn: inspectFn, started: make(map[string]bool)}
}
func (e *MeshRemoteExecutor) PeerID() string          { return e.deviceID }
func (e *MeshRemoteExecutor) MeshPeerID() mesh.PeerID { return e.peer }
func (e *MeshRemoteExecutor) IsLocal() bool           { return false }
func (e *MeshRemoteExecutor) HasStartedTask(taskID string) bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.started[strings.TrimSpace(taskID)]
}
func (e *MeshRemoteExecutor) EvictTask(taskID string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	delete(e.started, strings.TrimSpace(taskID))
	e.mu.Unlock()
}
func (e *MeshRemoteExecutor) InspectCapabilities(ctx context.Context) (PeerCapability, error) {
	if e == nil {
		return PeerCapability{}, errors.New("mesh remote executor is nil")
	}
	if e.inspectFn != nil {
		return e.inspectFn(ctx)
	}
	online := false
	if e.node != nil && !e.peer.IsZero() {
		for _, p := range e.node.ConnectedPeers() {
			if p == e.peer {
				online = true
				break
			}
		}
	}
	return PeerCapability{PeerID: e.deviceID, Name: e.deviceID, IsLocal: false, Online: online, PriorityTier: PriorityStandard, PriorityWeight: DefaultWeightStandard, HasAgent: true, HasShell: true}, nil
}
func (e *MeshRemoteExecutor) RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error) {
	if e == nil {
		return nil, errors.New("mesh remote executor is nil")
	}
	e.mu.Lock()
	hasCustomOpener := e.streamOpener != nil
	e.mu.Unlock()
	if !hasCustomOpener && (e.node == nil || e.peer.IsZero()) {
		return nil, fmt.Errorf("mesh peer %q is unavailable", e.PeerID())
	}
	stream, remoteAddr, err := e.openTurnStream(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.reportDirectPathFailure(remoteAddr, err)
		}
		return nil, fmt.Errorf("open mesh agent stream: %w", err)
	}
	e.touchActivity()
	taskID := strings.TrimSpace(req.TaskID)
	startFrame := meshTurnFrame{Kind: meshTurnFrameStart, TaskID: taskID, DispatchSeq: req.DispatchSeq, Start: &MeshTurnStartReq{TaskID: taskID, DispatchSeq: req.DispatchSeq, IsFollowUp: req.IsFollowUp, Bot: req.Bot, Prompt: req.Prompt, Attachments: append([]harness.Attachment(nil), req.Attachments...), SessionID: req.SessionID, Ephemeral: req.Ephemeral, NoPool: req.NoPool, SkipWorkspaceWrites: req.SkipWorkspaceWrites, WorkspaceSandbox: req.WorkspaceSandbox, PermissionMode: req.PermissionMode, ConfigWorkspace: req.ConfigWorkspace, Workdir: req.Workdir, WorkspaceID: req.WorkspaceID, Isolation: req.Isolation, WorktreePath: req.WorktreePath, WorktreeBranch: req.WorktreeBranch, BaseRef: req.BaseRef, ContextSummary: req.ContextSummary, SystemPromptAppend: req.SystemPromptAppend, MCPHubURL: req.MCPHubURL, ExtraEnv: cloneStringMap(req.ExtraEnv), TimeoutSec: req.TimeoutSec, UserEnv: cloneStringMap(req.UserEnv), SensitiveEnvKeys: append([]string(nil), req.SensitiveEnvKeys...), SetupCommand: strings.TrimSpace(req.SetupCommand), RuntimeCapsVersion: 2}}

	var outMu sync.Mutex
	var currentFW *meshTurnFrameWriter
	var pendingOut []meshTurnFrame
	setActiveWriter := func(fw *meshTurnFrameWriter) {
		outMu.Lock()
		currentFW = fw
		var toFlush []meshTurnFrame
		if fw != nil && len(pendingOut) > 0 {
			toFlush = pendingOut
			pendingOut = nil
		}
		outMu.Unlock()
		for i, pf := range toFlush {
			if wErr := fw.WriteFrame(pf); wErr != nil {
				outMu.Lock()
				pendingOut = append(toFlush[i:], pendingOut...)
				outMu.Unlock()
				return
			}
		}
	}
	sendResponseFrame := func(f meshTurnFrame) {
		outMu.Lock()
		fw := currentFW
		if fw == nil {
			pendingOut = append(pendingOut, f)
			outMu.Unlock()
			return
		}
		outMu.Unlock()
		if wErr := fw.WriteFrame(f); wErr != nil {
			outMu.Lock()
			pendingOut = append(pendingOut, f)
			outMu.Unlock()
		}
	}

	fw := &meshTurnFrameWriter{w: stream}
	if err := fw.WriteFrame(startFrame); err != nil {
		_ = stream.Close()
		if ctx.Err() == nil {
			e.reportDirectPathFailure(remoteAddr, err)
		}
		return nil, fmt.Errorf("send mesh turn start: %w", err)
	}
	setActiveWriter(fw)

	var chunkBuf strings.Builder
	var tools []string
	var wg sync.WaitGroup
	defer wg.Wait()
	var promptTrackMu sync.Mutex
	startedApprovals := make(map[string]bool)
	startedQuestions := make(map[string]bool)

	buildPartial := func() *harness.TurnResult {
		return &harness.TurnResult{BotID: req.Bot.ID, SessionID: req.SessionID, Text: strings.TrimSpace(chunkBuf.String()), Tools: append([]string(nil), tools...)}
	}
	markedStarted := false
	sawFirstStatus := false
	serverSupportsReattach := false
	var lastSeq int64
	markStarted := func() {
		if markedStarted || taskID == "" {
			return
		}
		markedStarted = true
		e.mu.Lock()
		e.started[taskID] = true
		e.mu.Unlock()
	}

	reconnecting := false
	reconnectAttempt := 0
	var firstReadErr error
	var lastReadErr error
	var reconnectDeadline time.Time
	notifyReconnect := func(active bool, attempt int, rerr error) {
		if req.OnReconnectState != nil {
			req.OnReconnectState(active, attempt, rerr)
		}
	}

	sendBestEffortCancel := func() {
		if taskID == "" {
			return
		}
		outMu.Lock()
		cur := currentFW
		outMu.Unlock()
		if cur != nil && cur.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCancel, TaskID: taskID, DispatchSeq: req.DispatchSeq, Text: "context canceled"}) == nil {
			return
		}
		if e.node != nil && !e.peer.IsZero() {
			cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = e.CancelTurn(cctx, taskID, req.DispatchSeq, "context canceled")
			cancel()
		}
	}

	attachStreamLoop := func(s io.ReadWriteCloser, curFW *meshTurnFrameWriter) func() {
		turnDone, cancelDone := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(cancelDone)
			var ticker *time.Ticker
			var tickC <-chan time.Time
			if interval := effectiveMeshTurnKeepaliveInterval(); interval > 0 {
				ticker = time.NewTicker(interval)
				tickC = ticker.C
				defer ticker.Stop()
			}
			for {
				select {
				case <-ctx.Done():
					_ = curFW.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCancel, TaskID: taskID, DispatchSeq: req.DispatchSeq, Text: "context canceled"})
					_ = s.Close()
					return
				case <-turnDone:
					return
				case <-tickC:
					if err := curFW.WriteFrame(meshTurnFrame{Kind: meshTurnFramePing, TaskID: taskID, DispatchSeq: req.DispatchSeq}); err != nil {
						return
					}
				}
			}
		}()
		return func() {
			close(turnDone)
			<-cancelDone
			_ = s.Close()
		}
	}

	for {
		stopStream := attachStreamLoop(stream, fw)
		br := bufio.NewReaderSize(stream, meshTurnIOBufSize)
		var streamErr error
		var finished bool
		var finalRes *harness.TurnResult
		var finalErr error

		for {
			f, rerr := readMeshTurnFrame(br)
			if rerr != nil {
				streamErr = rerr
				break
			}
			e.touchActivity()
			if req.DispatchSeq > 0 && f.DispatchSeq > 0 && f.DispatchSeq != req.DispatchSeq {
				continue
			}
			if f.Kind == meshTurnFrameError {
				// Distinguish reattach control errors from real remote turn failures.
				if reconnecting && strings.TrimSpace(f.ErrorCode) == meshTurnErrCodeRunNotFound {
					notifyReconnect(false, reconnectAttempt, errors.New(normalizeRemoteError(f.Text)))
					finished = true
					finalRes = buildPartial()
					finalErr = fmt.Errorf("remote mesh run not found during reattach after %v: %s", firstReadErr, normalizeRemoteError(f.Text))
					break
				}
				if reconnecting && strings.Contains(strings.ToLower(strings.TrimSpace(f.Text)), "expected start frame") {
					notifyReconnect(false, reconnectAttempt, errors.New(f.Text))
					finished = true
					finalRes = buildPartial()
					finalErr = fmt.Errorf("read mesh turn frame: %w (remote peer %q does not support stream reattach; upgrade remote node)", firstReadErr, e.PeerID())
					break
				}
				if reconnecting {
					reconnecting = false
					notifyReconnect(false, reconnectAttempt, nil)
				}
				if f.Seq > lastSeq {
					lastSeq = f.Seq
				}
				if serverSupportsReattach && taskID != "" {
					_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameAck, TaskID: taskID, DispatchSeq: req.DispatchSeq})
				}
				if taskID != "" {
					e.EvictTask(taskID)
				}
				msg := normalizeRemoteError(f.Text)
				finished = true
				finalRes = buildPartial()
				if strings.TrimSpace(f.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
					finalErr = &protocol.WorkspaceNotAuthorizedError{Path: strings.TrimSpace(f.ErrorPath), Message: msg}
				} else {
					finalErr = errors.New(msg)
				}
				break
			}

			if reconnecting {
				reconnecting = false
				notifyReconnect(false, reconnectAttempt, nil)
			}

			if f.Kind == meshTurnFramePing {
				// Transport keepalive only; refresh transport liveness without
				// marking task started or synthesizing progress.
				e.reportDirectPathSuccess(remoteAddr)
				if req.OnHeartbeat != nil {
					req.OnHeartbeat()
				}
				continue
			}

			if f.Seq > 0 {
				if f.Seq <= lastSeq && f.Kind != meshTurnFrameDone {
					continue
				}
				if f.Seq > lastSeq {
					lastSeq = f.Seq
				}
			}

			switch f.Kind {
			case meshTurnFrameChunk:
				markStarted()
				if f.Text != "" {
					chunkBuf.WriteString(f.Text)
				}
				if req.OnText != nil {
					req.OnText(f.Text)
				}
			case meshTurnFrameThought:
				markStarted()
				if f.Text != "" && req.OnThought != nil {
					req.OnThought(f.Text)
				}
			case meshTurnFramePlan:
				markStarted()
				if f.Plan != nil && req.OnPlan != nil {
					req.OnPlan(*f.Plan)
				}
			case meshTurnFrameToolUse:
				markStarted()
				if f.Text != "" {
					tools = append(tools, f.Text)
				}
				if req.OnToolUse != nil {
					req.OnToolUse(f.Text)
				}
			case meshTurnFrameToolState:
				markStarted()
				if req.OnToolState != nil {
					req.OnToolState(f.OpenTools, f.ActiveTool)
				}
			case meshTurnFrameUsage:
				markStarted()
				if req.OnUsage != nil && f.ContextTokens > 0 {
					req.OnUsage(f.ContextTokens, f.ContextWindowTokens)
				}
			case meshTurnFrameStatus:
				markStarted()
				if !sawFirstStatus {
					sawFirstStatus = true
					if slices.Contains(f.Caps, protocol.CapNodeMeshTurnReattach) {
						serverSupportsReattach = true
					}
					if req.OnRemoteCaps != nil {
						req.OnRemoteCaps(append([]string(nil), f.Caps...))
					}
				}
				if req.OnStatus != nil {
					req.OnStatus(f.Text)
				}
			case meshTurnFrameNotice:
				if req.OnNotice != nil {
					req.OnNotice(f.Code, f.Text, f.Details)
				}
			case meshTurnFrameCheckpoint:
				if f.Text != "" && req.OnCheckpoint != nil {
					req.OnCheckpoint(f.Text)
				}
			case meshTurnFramePermissionClamped:
				if f.PermissionClamp != nil && req.OnPermissionClamped != nil {
					info := *f.PermissionClamp
					if id := strings.TrimSpace(info.DeviceID); id == "" || strings.EqualFold(id, "local") {
						info.DeviceID = e.PeerID()
					}
					if strings.TrimSpace(info.Reason) == "" {
						info.Reason = PermissionClampReasonDeviceCeiling
					}
					req.OnPermissionClamped(info)
				}
			case meshTurnFrameApprovalReq:
				if f.ApprovalReq == nil {
					continue
				}
				reqID, pReq := f.ReqID, *f.ApprovalReq
				promptTrackMu.Lock()
				if startedApprovals[reqID] {
					promptTrackMu.Unlock()
					continue
				}
				startedApprovals[reqID] = true
				promptTrackMu.Unlock()
				wg.Add(1)
				go func() {
					defer wg.Done()
					var resp harness.PermissionResponse
					if req.OnPermission != nil {
						if r, perr := req.OnPermission(ctx, pReq); perr != nil {
							resp = harness.PermissionResponse{Decision: "reject", Reason: perr.Error()}
						} else {
							resp = r
						}
					} else {
						resp = harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}
					}
					sendResponseFrame(meshTurnFrame{Kind: meshTurnFrameApprovalResp, ReqID: reqID, TaskID: taskID, DispatchSeq: req.DispatchSeq, ApprovalResp: &resp})
				}()
			case meshTurnFrameQuestionReq:
				if f.QuestionReq == nil {
					continue
				}
				reqID, qReq := f.ReqID, *f.QuestionReq
				promptTrackMu.Lock()
				if startedQuestions[reqID] {
					promptTrackMu.Unlock()
					continue
				}
				startedQuestions[reqID] = true
				promptTrackMu.Unlock()
				wg.Add(1)
				go func() {
					defer wg.Done()
					var resp harness.QuestionResponse
					if req.OnQuestion != nil {
						if r, qerr := req.OnQuestion(ctx, qReq); qerr != nil {
							resp = harness.QuestionResponse{Cancelled: true, Message: qerr.Error()}
						} else {
							resp = r
						}
					} else {
						resp = harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}
					}
					sendResponseFrame(meshTurnFrame{Kind: meshTurnFrameQuestionResp, ReqID: reqID, TaskID: taskID, DispatchSeq: req.DispatchSeq, QuestionResp: &resp})
				}()
			case meshTurnFrameDone:
				markStarted()
				e.reportDirectPathSuccess(remoteAddr)
				if serverSupportsReattach && taskID != "" {
					_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameAck, TaskID: taskID, DispatchSeq: req.DispatchSeq})
				}
				finished = true
				if f.Result != nil {
					res := *f.Result
					if res.BotID == "" {
						res.BotID = req.Bot.ID
					}
					if strings.TrimSpace(res.Text) == "" {
						res.Text = strings.TrimSpace(chunkBuf.String())
					}
					if len(res.Tools) == 0 && len(tools) > 0 {
						res.Tools = append([]string(nil), tools...)
					}
					finalRes = &res
				} else {
					finalRes = buildPartial()
				}
				break
			}
			if finished {
				break
			}
		}

		setActiveWriter(nil)
		stopStream()

		if finished {
			return finalRes, finalErr
		}
		if ctx.Err() != nil {
			if reconnecting {
				notifyReconnect(false, reconnectAttempt, ctx.Err())
			}
			sendBestEffortCancel()
			return buildPartial(), ctx.Err()
		}

		e.reportDirectPathFailure(remoteAddr, streamErr)
		if firstReadErr == nil {
			firstReadErr = streamErr
		}
		lastReadErr = streamErr

		// Backward compatibility: if the peer explicitly sent an initial status
		// frame without CapNodeMeshTurnReattach (or taskID is empty), fail fast
		// with a clear diagnostic instead of retrying unsupported attach frames.
		if taskID == "" || (sawFirstStatus && !serverSupportsReattach) {
			if sawFirstStatus && !serverSupportsReattach {
				return buildPartial(), fmt.Errorf("read mesh turn frame: %w (remote peer %q does not support stream reattach; upgrade remote node)", streamErr, e.PeerID())
			}
			return buildPartial(), fmt.Errorf("read mesh turn frame: %w", streamErr)
		}

		window, initialBackoff, maxBackoff := e.effectiveReconnectPolicy()
		if !reconnecting {
			reconnecting = true
			reconnectAttempt = 0
			reconnectDeadline = time.Now().Add(window)
		}

		// Bounded exponential backoff reattach loop.
		var reattached bool
		backoff := initialBackoff
		for {
			if ctx.Err() != nil {
				notifyReconnect(false, reconnectAttempt, ctx.Err())
				sendBestEffortCancel()
				return buildPartial(), ctx.Err()
			}
			if time.Now().After(reconnectDeadline) {
				notifyReconnect(false, reconnectAttempt, lastReadErr)
				return buildPartial(), fmt.Errorf("read mesh turn frame: %w (reattach to peer %q timed out after %d attempt(s): %v)", firstReadErr, e.PeerID(), reconnectAttempt, lastReadErr)
			}
			reconnectAttempt++
			notifyReconnect(true, reconnectAttempt, lastReadErr)
			if reconnectAttempt > 1 {
				waitDur := backoff
				if rem := time.Until(reconnectDeadline); rem < waitDur {
					waitDur = rem
				}
				if waitDur > 0 {
					timer := time.NewTimer(waitDur)
					select {
					case <-ctx.Done():
						timer.Stop()
						notifyReconnect(false, reconnectAttempt, ctx.Err())
						sendBestEffortCancel()
						return buildPartial(), ctx.Err()
					case <-timer.C:
					}
				}
				backoff = min(backoff*2, maxBackoff)
			}
			dialTimeout := min(10*time.Second, max(time.Second, time.Until(reconnectDeadline)))
			dialCtx, dialCancel := context.WithTimeout(ctx, dialTimeout)
			nextStream, nextAddr, openErr := e.openTurnStream(dialCtx)
			dialCancel()
			if openErr != nil {
				if ctx.Err() == nil {
					e.reportDirectPathFailure(nextAddr, openErr)
				}
				lastReadErr = openErr
				continue
			}
			nextFW := &meshTurnFrameWriter{w: nextStream}
			attachFrame := meshTurnFrame{
				Kind:        meshTurnFrameAttach,
				TaskID:      taskID,
				DispatchSeq: req.DispatchSeq,
				AfterSeq:    lastSeq,
			}
			if wErr := nextFW.WriteFrame(attachFrame); wErr != nil {
				_ = nextStream.Close()
				if ctx.Err() == nil {
					e.reportDirectPathFailure(nextAddr, wErr)
				}
				lastReadErr = wErr
				continue
			}
			stream, remoteAddr, fw = nextStream, nextAddr, nextFW
			setActiveWriter(fw)
			e.touchActivity()
			reattached = true
			break
		}
		if !reattached {
			return buildPartial(), fmt.Errorf("read mesh turn frame: %w", firstReadErr)
		}
	}
}
func (e *MeshRemoteExecutor) CancelTurn(ctx context.Context, taskID string, dispatchSeq int64, reason string) error {
	if e == nil || e.node == nil || e.peer.IsZero() {
		return nil
	}
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stream, err := e.node.OpenStream(cctx, e.peer, mesh.StreamAgentTurn)
	if err != nil {
		return err
	}
	defer func() { _ = stream.Close() }()
	fw := &meshTurnFrameWriter{w: stream}
	return fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCancel, TaskID: taskID, DispatchSeq: dispatchSeq, Text: reason})
}
func singleQuotePOSIXShell(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func isValidShellEnvKey(k string) bool {
	if len(k) == 0 {
		return false
	}
	c0 := k[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(k); i++ {
		c := k[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func buildMeshShellCommandWithEnv(cmdText string, env map[string]string) (string, error) {
	if len(env) == 0 {
		return cmdText, nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if !isValidShellEnvKey(k) {
			return "", fmt.Errorf("invalid shell environment variable name %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("export")
	for _, k := range keys {
		b.WriteByte(' ')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(singleQuotePOSIXShell(env[k]))
	}
	b.WriteString("; ")
	b.WriteString(cmdText)
	return b.String(), nil
}
func (e *MeshRemoteExecutor) RunShell(ctx context.Context, req ShellRequest) (*ShellResult, error) {
	if e == nil || e.node == nil || e.peer.IsZero() {
		return &ShellResult{OK: false, ExitCode: 1, Error: "mesh peer is unavailable"}, fmt.Errorf("mesh peer %q is unavailable", e.PeerID())
	}
	cmdText := strings.TrimSpace(req.Command)
	if cmdText == "" {
		return &ShellResult{OK: false, ExitCode: 1, Error: "command is required"}, errors.New("command is required")
	}
	cmdLine, err := buildMeshShellCommandWithEnv(cmdText, req.Env)
	if err != nil {
		return &ShellResult{OK: false, ExitCode: 1, Error: err.Error()}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if req.TimeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
		defer cancel()
	}
	client, err := mesh.DialSSH(runCtx, e.node, e.peer, mesh.SSHDialOptions{Workspace: strings.TrimSpace(req.Cwd)})
	if err != nil {
		if runCtx.Err() == nil {
			e.reportDirectPathFailure(e.node.PeerRemoteAddr(e.peer), err)
		}
		return &ShellResult{OK: false, ExitCode: 1, Error: err.Error()}, err
	}
	defer func() { _ = client.Close() }()
	remoteAddr := e.node.PeerRemoteAddr(e.peer)
	sshKeepaliveStop, sshKeepaliveDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sshKeepaliveDone)
		interval := effectiveMeshTurnKeepaliveInterval()
		rawCli := client.RawClient()
		if interval <= 0 || rawCli == nil {
			return
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-sshKeepaliveStop:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if _, _, kerr := rawCli.SendRequest("keepalive@openssh.com", false, nil); kerr != nil {
					return
				}
			}
		}
	}()
	outBuf := &cappedBuffer{limit: maxLocalShellOutputBytes}
	var outMu sync.Mutex
	w := &lockedCappedWriter{mu: &outMu, dst: outBuf}
	exitCode, err := client.ExecStream(runCtx, cmdLine, nil, w, w)
	close(sshKeepaliveStop)
	<-sshKeepaliveDone
	out := outBuf.String()
	if outBuf.truncated {
		out += "\n[output truncated at 512KB]"
	}
	if err != nil {
		if runCtx.Err() == nil {
			e.reportDirectPathFailure(remoteAddr, err)
		}
		return &ShellResult{OK: false, ExitCode: 1, Output: out, Error: err.Error()}, err
	}
	e.reportDirectPathSuccess(remoteAddr)
	return &ShellResult{OK: true, ExitCode: exitCode, Output: out}, nil
}

type lockedCappedWriter struct {
	mu  *sync.Mutex
	dst *cappedBuffer
}

func (w *lockedCappedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dst.Write(p)
}
func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func isAllowedMeshAgentExtraEnvKey(k string) bool {
	switch k {
	case "PEBBLE_URL", "PEBBLE_BOT_ID", "PEBBLE_HOP", "PEBBLE_TASK_ID", "PEBBLE_TASK_KIND", "PEBBLE_REPLY_TO_BOT_ID", "PEBBLE_DEVICE_ID", "PEBBLE_API_TOKEN", "PEBBLE_MCP_ROLE", "PEBBLE_MCP_TOOLSET", "PEBBLE_RIPPLE_ID", "PEBBLE_RIPPLE_ALIAS", "PEBBLE_RIPPLE_ROLE", "PEBBLE_PROJECT_ID", "PEBBLE_PLACEMENT_MODE", "PEBBLE_BRAIN_PEER_ID", "PEBBLE_HANDS_PEER_ID", "PEBBLE_TARGET_DEVICE_ID", "PEBBLE_TARGET_WORKSPACE_ID", "PEBBLE_TARGET_WORKDIR", "CLAUDE_CODE_DISABLE_AUTO_MEMORY":
		return true
	}
	return strings.HasPrefix(k, "AGENT_BROWSER_") && k != "AGENT_BROWSER_EXECUTABLE_PATH" && k != "AGENT_BROWSER_PROFILE"
}

func filterMeshAgentExtraEnv(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if k == "" || v == "" {
			continue
		}
		if isAllowedMeshAgentExtraEnvKey(k) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isLoopbackURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func sanitizeRemoteMCPHubURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || isLoopbackURL(trimmed) {
		return ""
	}
	return trimmed
}
