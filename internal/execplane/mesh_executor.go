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
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxMeshTurnFrameBytes, meshTurnIOBufSize, meshTurnChunkBatchDelay, meshTurnChunkBatchBytes = 4 << 20, 32 << 10, 6 * time.Millisecond, 512
const defaultMeshTurnKeepaliveInterval = 5 * time.Second
const meshTurnFrameStart, meshTurnFrameCancel, meshTurnFrameChunk, meshTurnFrameToolUse, meshTurnFrameUsage, meshTurnFrameStatus, meshTurnFrameCheckpoint, meshTurnFrameApprovalReq, meshTurnFrameApprovalResp, meshTurnFrameQuestionReq, meshTurnFrameQuestionResp, meshTurnFrameDone, meshTurnFrameError, meshTurnFramePing, meshTurnFrameNotice, meshTurnFramePermissionClamped = "start", "cancel", "chunk", "tool_use", "usage", "status", "checkpoint", "approval_req", "approval_resp", "question_req", "question_resp", "done", "error", "ping", "notice", "permission_clamped"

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
		f.Code != "" || len(f.Caps) > 0 || len(f.Details) > 0 || f.PermissionClamp != nil {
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
		case 4:
			major, v, next, ok := readMeshCBORHead(buf, pos)
			if !ok {
				return false
			}
			const maxInt64U = uint64(1<<63 - 1)
			switch major {
			case 0:
				if v > maxInt64U {
					return false
				}
				f.DispatchSeq = int64(v)
			case 1:
				if v > maxInt64U {
					return false
				}
				f.DispatchSeq = -1 - int64(v)
			default:
				return false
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
type activeMeshTurn struct {
	dispatchSeq int64
	cancel      context.CancelFunc
}
type MeshTurnServer struct {
	local         Executor
	auth          MeshTurnAuthorizer
	materializer  MeshAttachmentMaterializer
	wtLocker      *worktree.Locker
	mu            sync.Mutex
	closed        bool
	node          *mesh.Node
	active        map[string]*activeMeshTurn
	bootstrapMgrs map[string]*runtimeenv.BootstrapManager
	wg            sync.WaitGroup
}

func NewMeshTurnServer(local Executor, auth MeshTurnAuthorizer) *MeshTurnServer {
	return &MeshTurnServer{
		local:         local,
		auth:          auth,
		wtLocker:      worktree.NewLocker(),
		active:        make(map[string]*activeMeshTurn),
		bootstrapMgrs: make(map[string]*runtimeenv.BootstrapManager),
	}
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
	cancels := make([]context.CancelFunc, 0, len(s.active))
	for _, act := range s.active {
		if act != nil && act.cancel != nil {
			cancels = append(cancels, act.cancel)
		}
	}
	s.active = make(map[string]*activeMeshTurn)
	s.mu.Unlock()
	if n != nil {
		n.HandleStream(mesh.StreamAgentTurn, nil)
	}
	for _, c := range cancels {
		c()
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
	act := s.active[key]
	zzSet(act != nil && dispatchSeq > 0 && act.dispatchSeq > 0 && act.dispatchSeq != dispatchSeq, &act, nil)
	if act != nil {
		delete(s.active, key)
	}
	s.mu.Unlock()
	if act != nil && act.cancel != nil {
		act.cancel()
	}
	if s.local != nil && strings.TrimSpace(taskID) != "" {
		_ = s.local.CancelTurn(context.Background(), taskID, dispatchSeq, reason)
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
	if first.Kind == meshTurnFrameCancel {
		s.cancelActiveTurn(remotePeer, first.TaskID, first.DispatchSeq, first.Text)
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
	s.wg.Add(1)
	defer s.wg.Done()
	turnBase, _ := harness.WithTurnTimeoutPauseGroup(ctx)
	turnCtx, turnCancel := harness.NewTurnTimeout(turnBase, start.TimeoutSec)
	defer turnCancel()
	runKey, entry := meshTurnRunKey(remotePeer, taskID), &activeMeshTurn{dispatchSeq: start.DispatchSeq, cancel: turnCancel}
	var prevCancel context.CancelFunc
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if prev := s.active[runKey]; prev != nil {
		prevCancel = prev.cancel
	}
	s.active[runKey] = entry
	s.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	defer func() {
		s.mu.Lock()
		if s.active[runKey] == entry {
			delete(s.active, runKey)
		}
		s.mu.Unlock()
	}()
	var promptMu sync.Mutex
	var pendingApprovals, pendingQuestions = make(map[string]chan harness.PermissionResponse), make(map[string]chan harness.QuestionResponse)
	var reqSeq atomic.Uint64
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			f, rerr := readMeshTurnFrame(br)
			if rerr != nil {
				turnCancel()
				return
			}
			switch f.Kind {
			case meshTurnFramePing:
				continue
			case meshTurnFrameCancel:
				if f.DispatchSeq == 0 || start.DispatchSeq == 0 || f.DispatchSeq == start.DispatchSeq {
					turnCancel()
					return
				}
			case meshTurnFrameApprovalResp:
				promptMu.Lock()
				ch := pendingApprovals[f.ReqID]
				if ch != nil {
					delete(pendingApprovals, f.ReqID)
				}
				promptMu.Unlock()
				if ch != nil {
					if f.ApprovalResp != nil {
						ch <- *f.ApprovalResp
					} else {
						ch <- harness.PermissionResponse{Decision: "reject", Reason: "empty approval response"}
					}
					close(ch)
				}
			case meshTurnFrameQuestionResp:
				promptMu.Lock()
				ch := pendingQuestions[f.ReqID]
				if ch != nil {
					delete(pendingQuestions, f.ReqID)
				}
				promptMu.Unlock()
				if ch != nil {
					if f.QuestionResp != nil {
						ch <- *f.QuestionResp
					} else {
						ch <- harness.QuestionResponse{Cancelled: true, Message: "empty question response"}
					}
					close(ch)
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
			case <-turnCtx.Done():
				return
			case <-ticker.C:
				if err := fw.WriteFrame(meshTurnFrame{Kind: meshTurnFramePing, TaskID: taskID, DispatchSeq: start.DispatchSeq}); err != nil {
					return
				}
			}
		}
	}()
	defer stopKeepalive()
	// Always strip caller-local filesystem paths and untrusted BotConfig fields
	// before applying host-authorized policy.
	iso := strings.ToLower(strings.TrimSpace(start.Isolation))
	isIsolated := iso == worktree.IsolationWorktree || iso == worktree.IsolationTempDir
	if isIsolated && (strings.TrimSpace(start.WorktreePath) == "" || policy.UseScratchDir || strings.TrimSpace(policy.AllowedWorkdir) == "") {
		stopKeepalive()
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "isolated task workspace was removed or missing"})
		_ = stream.Close()
		<-readerDone
		return
	}
	effWorkdir := strings.TrimSpace(policy.AllowedWorkdir)
	effWorktreePath := ""
	if policy.UseScratchDir || effWorkdir == "" {
		scratchDir, mkErr := os.MkdirTemp("", "pebble-mesh-turn-*")
		if mkErr != nil {
			stopKeepalive()
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "create isolated mesh turn directory: " + mkErr.Error()})
			_ = stream.Close()
			<-readerDone
			return
		}
		_ = os.Chmod(scratchDir, 0o700)
		defer func() { _ = os.RemoveAll(scratchDir) }()
		effWorkdir = scratchDir
	} else if strings.TrimSpace(start.WorktreePath) != "" {
		effWorktreePath = effWorkdir
		effWorkdir = worktree.EffectiveExecDir(effWorktreePath, iso, strings.TrimSpace(policy.BaseWorkdir), effWorktreePath)
	}
	requestedPermRaw := cmp.Or(strings.TrimSpace(start.PermissionMode), strings.TrimSpace(start.Bot.PermissionMode))
	requestedPermNorm := restrictPermissionMode(requestedPermRaw, "")
	effPermMode := restrictPermissionMode(requestedPermRaw, policy.PermissionCeiling)
	if effPermMode != requestedPermNorm {
		ceilingNorm := strings.TrimSpace(policy.PermissionCeiling)
		if ceilingNorm == "" {
			ceilingNorm = effPermMode
		}
		_ = fw.WriteFrame(meshTurnFrame{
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
			matAtts, roPaths, matErr := mat(turnCtx, remotePeer, taskID, turnAttachments)
			if matErr != nil {
				stopKeepalive()
				_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "materialize remote attachments: " + matErr.Error()})
				_ = stream.Close()
				<-readerDone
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
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameChunk, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: chunk})
	})
	defer chunkBatcher.Flush()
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
			}
		},
		OnPlan: func(plan harness.PlanProgress) {
			harness.TouchTurnTimeout(turnCtx)
		},
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameToolUse, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: toolName})
		},
		OnUsage: func(usedTokens, windowTokens int) {
			if usedTokens <= 0 {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameUsage, TaskID: taskID, DispatchSeq: start.DispatchSeq, ContextTokens: usedTokens, ContextWindowTokens: windowTokens})
		},
		OnStatus: func(status string) {
			if status == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameStatus, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: status})
		},
		OnCheckpoint: func(ref string) {
			if ref == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCheckpoint, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: ref})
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
			ch := make(chan harness.PermissionResponse, 1)
			promptMu.Lock()
			pendingApprovals[reqID] = ch
			promptMu.Unlock()
			defer func() {
				promptMu.Lock()
				delete(pendingApprovals, reqID)
				promptMu.Unlock()
			}()
			cpReq := pReq
			if err := fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameApprovalReq, ReqID: reqID, TaskID: taskID, DispatchSeq: start.DispatchSeq, ApprovalReq: &cpReq}); err != nil {
				return harness.PermissionResponse{Decision: "reject", Reason: err.Error()}, err
			}
			select {
			case resp := <-ch:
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
			ch := make(chan harness.QuestionResponse, 1)
			promptMu.Lock()
			pendingQuestions[reqID] = ch
			promptMu.Unlock()
			defer func() {
				promptMu.Lock()
				delete(pendingQuestions, reqID)
				promptMu.Unlock()
			}()
			cpReq := qReq
			if err := fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameQuestionReq, ReqID: reqID, TaskID: taskID, DispatchSeq: start.DispatchSeq, QuestionReq: &cpReq}); err != nil {
				return harness.QuestionResponse{Cancelled: true, Message: err.Error()}, err
			}
			select {
			case resp := <-ch:
				return resp, nil
			case <-qCtx.Done():
				return harness.QuestionResponse{Cancelled: true, Message: qCtx.Err().Error()}, qCtx.Err()
			case <-turnCtx.Done():
				return harness.QuestionResponse{Cancelled: true, Message: turnCtx.Err().Error()}, turnCtx.Err()
			}
		},
	}
	emitNotice := func(code, message string, details map[string]any) {
		_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameNotice, TaskID: taskID, DispatchSeq: start.DispatchSeq, Code: code, Text: message, Details: details})
	}
	_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameStatus, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: "running", Caps: []string{protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup}})
	if len(blockedUserEnvKeys) > 0 {
		emitNotice(protocol.NoticeRemoteEnvKeysBlocked, fmt.Sprintf("Blocked restricted remote environment variable(s): %s", strings.Join(blockedUserEnvKeys, ", ")), map[string]any{"keys": blockedUserEnvKeys})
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
					stopKeepalive()
					chunkBatcher.Flush()
					_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: redactedErr})
					_ = stream.Close()
					<-readerDone
					return
				}
			}
		}
	}
	res, runErr := s.local.RunTurn(turnCtx, req)
	stopKeepalive()
	chunkBatcher.Flush()
	if iso == worktree.IsolationWorktree || iso == worktree.IsolationCurrent {
		ckptCtx, ckptCancel := worktree.DetachedGitContext(ctx, 20*time.Second)
		ckptRef, ckptErr := worktree.CaptureCheckpoint(ckptCtx, s.wtLocker, worktree.CheckpointRequest{
			TaskID:       taskID,
			Isolation:    iso,
			Workdir:      cmp.Or(strings.TrimSpace(policy.BaseWorkdir), effWorkdir),
			WorktreePath: effWorktreePath,
			BaseRef:      strings.TrimSpace(start.BaseRef),
		})
		ckptCancel()
		if ckptErr == nil && strings.TrimSpace(ckptRef) != "" {
			_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCheckpoint, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: strings.TrimSpace(ckptRef)})
		}
	}
	if runErr != nil {
		errText := harness.RedactString(runErr.Error(), redactSecrets)
		errFrame := meshTurnFrame{Kind: meshTurnFrameError, TaskID: taskID, DispatchSeq: start.DispatchSeq, Text: errText}
		if werr, ok := protocol.AsWorkspaceNotAuthorized(runErr); ok {
			errFrame.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
			errFrame.ErrorPath = werr.Path
		}
		_ = fw.WriteFrame(errFrame)
		_ = stream.Close()
		<-readerDone
		return
	}
	if res == nil {
		res = &harness.TurnResult{BotID: botCfg.ID, SessionID: start.SessionID}
	}
	res.BotID = cmp.Or(res.BotID, botCfg.ID)
	_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameDone, TaskID: taskID, DispatchSeq: start.DispatchSeq, Result: res})
	_ = stream.Close()
	<-readerDone
}

type MeshRemoteExecutor struct {
	deviceID         string
	peer             mesh.PeerID
	node             *mesh.Node
	inspectFn        func(context.Context) (PeerCapability, error)
	mu               sync.Mutex
	started          map[string]bool
	lastActivityNano atomic.Int64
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
	if e == nil || e.node == nil || e.peer.IsZero() {
		return nil, fmt.Errorf("mesh peer %q is unavailable", e.PeerID())
	}
	stream, err := e.node.OpenStream(ctx, e.peer, mesh.StreamAgentTurn)
	if err != nil {
		if ctx.Err() == nil {
			e.reportDirectPathFailure(e.node.PeerRemoteAddr(e.peer), err)
		}
		return nil, fmt.Errorf("open mesh agent stream: %w", err)
	}
	defer func() { _ = stream.Close() }()
	remoteAddr := meshStreamRemoteAddr(stream, e.node, e.peer)
	e.touchActivity()
	taskID, fw := strings.TrimSpace(req.TaskID), &meshTurnFrameWriter{w: stream}
	startFrame := meshTurnFrame{Kind: meshTurnFrameStart, TaskID: taskID, DispatchSeq: req.DispatchSeq, Start: &MeshTurnStartReq{TaskID: taskID, DispatchSeq: req.DispatchSeq, IsFollowUp: req.IsFollowUp, Bot: req.Bot, Prompt: req.Prompt, Attachments: append([]harness.Attachment(nil), req.Attachments...), SessionID: req.SessionID, Ephemeral: req.Ephemeral, NoPool: req.NoPool, SkipWorkspaceWrites: req.SkipWorkspaceWrites, WorkspaceSandbox: req.WorkspaceSandbox, PermissionMode: req.PermissionMode, ConfigWorkspace: req.ConfigWorkspace, Workdir: req.Workdir, WorkspaceID: req.WorkspaceID, Isolation: req.Isolation, WorktreePath: req.WorktreePath, WorktreeBranch: req.WorktreeBranch, BaseRef: req.BaseRef, ContextSummary: req.ContextSummary, SystemPromptAppend: req.SystemPromptAppend, MCPHubURL: req.MCPHubURL, ExtraEnv: cloneStringMap(req.ExtraEnv), TimeoutSec: req.TimeoutSec, UserEnv: cloneStringMap(req.UserEnv), SensitiveEnvKeys: append([]string(nil), req.SensitiveEnvKeys...), SetupCommand: strings.TrimSpace(req.SetupCommand), RuntimeCapsVersion: 1}}
	if err := fw.WriteFrame(startFrame); err != nil {
		if ctx.Err() == nil {
			e.reportDirectPathFailure(remoteAddr, err)
		}
		return nil, fmt.Errorf("send mesh turn start: %w", err)
	}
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
				_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameCancel, TaskID: taskID, DispatchSeq: req.DispatchSeq, Text: "context canceled"})
				_ = stream.Close()
				return
			case <-turnDone:
				return
			case <-tickC:
				if err := fw.WriteFrame(meshTurnFrame{Kind: meshTurnFramePing, TaskID: taskID, DispatchSeq: req.DispatchSeq}); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		close(turnDone)
		<-cancelDone
	}()
	var chunkBuf strings.Builder
	var tools []string
	var wg sync.WaitGroup
	defer wg.Wait()
	buildPartial := func() *harness.TurnResult {
		return &harness.TurnResult{BotID: req.Bot.ID, SessionID: req.SessionID, Text: strings.TrimSpace(chunkBuf.String()), Tools: append([]string(nil), tools...)}
	}
	markedStarted := false
	sawFirstStatus := false
	markStarted := func() {
		if markedStarted || taskID == "" {
			return
		}
		markedStarted = true
		e.mu.Lock()
		e.started[taskID] = true
		e.mu.Unlock()
	}
	br := bufio.NewReaderSize(stream, meshTurnIOBufSize)
	for {
		f, rerr := readMeshTurnFrame(br)
		if rerr != nil {
			if ctx.Err() != nil {
				return buildPartial(), ctx.Err()
			}
			e.reportDirectPathFailure(remoteAddr, rerr)
			return buildPartial(), fmt.Errorf("read mesh turn frame: %w", rerr)
		}
		e.touchActivity()
		if req.DispatchSeq > 0 && f.DispatchSeq > 0 && f.DispatchSeq != req.DispatchSeq {
			continue
		}
		switch f.Kind {
		case meshTurnFramePing:
			// Transport keepalive only; refresh transport liveness without
			// marking task started or synthesizing progress.
			e.reportDirectPathSuccess(remoteAddr)
			continue
		case meshTurnFrameChunk:
			markStarted()
			if f.Text != "" {
				chunkBuf.WriteString(f.Text)
			}
			if req.OnText != nil {
				req.OnText(f.Text)
			}
		case meshTurnFrameToolUse:
			markStarted()
			if f.Text != "" {
				tools = append(tools, f.Text)
			}
			if req.OnToolUse != nil {
				req.OnToolUse(f.Text)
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
				_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameApprovalResp, ReqID: reqID, TaskID: taskID, DispatchSeq: req.DispatchSeq, ApprovalResp: &resp})
			}()
		case meshTurnFrameQuestionReq:
			if f.QuestionReq == nil {
				continue
			}
			reqID, qReq := f.ReqID, *f.QuestionReq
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
				_ = fw.WriteFrame(meshTurnFrame{Kind: meshTurnFrameQuestionResp, ReqID: reqID, TaskID: taskID, DispatchSeq: req.DispatchSeq, QuestionResp: &resp})
			}()
		case meshTurnFrameDone:
			markStarted()
			e.reportDirectPathSuccess(remoteAddr)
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
				return &res, nil
			}
			return buildPartial(), nil
		case meshTurnFrameError:
			if taskID != "" {
				e.EvictTask(taskID)
			}
			msg := normalizeRemoteError(f.Text)
			if strings.TrimSpace(f.ErrorCode) == protocol.ErrCodeWorkspaceNotAuthorized {
				return buildPartial(), &protocol.WorkspaceNotAuthorizedError{Path: strings.TrimSpace(f.ErrorPath), Message: msg}
			}
			return buildPartial(), errors.New(msg)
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
