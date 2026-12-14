package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/mesh"
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fxamacker/cbor/v2"
)

const (
	maxMeshTurnFrameBytes   = 4 << 20
	meshTurnIOBufSize       = 32 << 10
	meshTurnChunkBatchDelay = 25 * time.Millisecond
	meshTurnChunkBatchBytes = 512
)

const (
	meshTurnFrameStart        = "start"
	meshTurnFrameCancel       = "cancel"
	meshTurnFrameChunk        = "chunk"
	meshTurnFrameToolUse      = "tool_use"
	meshTurnFrameStatus       = "status"
	meshTurnFrameCheckpoint   = "checkpoint"
	meshTurnFrameApprovalReq  = "approval_req"
	meshTurnFrameApprovalResp = "approval_resp"
	meshTurnFrameQuestionReq  = "question_req"
	meshTurnFrameQuestionResp = "question_resp"
	meshTurnFrameDone         = "done"
	meshTurnFrameError        = "error"
)

var validShellEnvKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var (
	meshTurnCBOREnc, _ = cbor.CanonicalEncOptions().EncMode()
	meshTurnCBORDec, _ = cbor.DecOptions{
		MaxArrayElements: 16384,
		MaxMapPairs:      4096,
	}.DecMode()
)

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
	QuestionResp *harness.QuestionResponse   `cbor:"10,keyasint,omitempty"`
	Result       *harness.TurnResult         `cbor:"11,keyasint,omitempty"`
}

type meshTurnFrameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *meshTurnFrameWriter) WriteFrame(f meshTurnFrame) error {
	raw, err := meshTurnCBOREnc.Marshal(f)
	if err != nil {
		return fmt.Errorf("marshal mesh turn frame: %w", err)
	}
	if len(raw) > maxMeshTurnFrameBytes {
		return fmt.Errorf("mesh turn frame exceeds %d bytes", maxMeshTurnFrameBytes)
	}
	buf := make([]byte, 4+len(raw))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(raw)))
	copy(buf[4:], raw)
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err = w.w.Write(buf)
	return err
}

type meshChunkBatcher struct {
	mu    sync.Mutex
	buf   strings.Builder
	timer *time.Timer
	send  func(chunk string)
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
	if b.buf.Len() >= meshTurnChunkBatchBytes {
		toSend = b.takeLocked()
	} else if b.timer == nil {
		b.timer = time.AfterFunc(meshTurnChunkBatchDelay, b.Flush)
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
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return meshTurnFrame{}, err
	}
	var f meshTurnFrame
	if err := meshTurnCBORDec.Unmarshal(buf, &f); err != nil {
		return meshTurnFrame{}, fmt.Errorf("decode mesh turn frame: %w", err)
	}
	return f, nil
}

type MeshTurnAuthPolicy struct {
	AllowedWorkdir    string
	PermissionCeiling string
}

type MeshTurnAuthorizer func(peer mesh.PeerID, start *MeshTurnStartReq) (MeshTurnAuthPolicy, error)

type MeshAttachmentMaterializer func(ctx context.Context, peer mesh.PeerID, taskID string, atts []harness.Attachment) ([]harness.Attachment, []string, error)

type activeMeshTurn struct {
	dispatchSeq int64
	cancel      context.CancelFunc
}

type MeshTurnServer struct {
	local        Executor
	auth         MeshTurnAuthorizer
	materializer MeshAttachmentMaterializer

	mu     sync.Mutex
	closed bool
	node   *mesh.Node
	active map[string]*activeMeshTurn
	wg     sync.WaitGroup
}

func NewMeshTurnServer(local Executor, auth MeshTurnAuthorizer) *MeshTurnServer {
	return &MeshTurnServer{
		local:  local,
		auth:   auth,
		active: make(map[string]*activeMeshTurn),
	}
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
	ceil := normalizeMeshPermMode(ceiling)
	req := normalizeMeshPermMode(requested)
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
		req = config.PermissionModeAsk
		rRank = 1
	}
	if !cOK {
		return config.PermissionModePlan
	}
	if cRank < rRank {
		return ceil
	}
	return req
}

func (s *MeshTurnServer) cancelActiveTurn(peer mesh.PeerID, taskID string, dispatchSeq int64, reason string) {
	key := meshTurnRunKey(peer, taskID)
	s.mu.Lock()
	act := s.active[key]
	if act != nil && dispatchSeq > 0 && act.dispatchSeq > 0 && act.dispatchSeq != dispatchSeq {
		act = nil
	}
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

	br := bufio.NewReaderSize(stream, meshTurnIOBufSize)
	fw := &meshTurnFrameWriter{w: stream}
	first, err := readMeshTurnFrame(br)
	if err != nil {
		return
	}
	if first.Kind == meshTurnFrameCancel {
		s.cancelActiveTurn(remotePeer, first.TaskID, first.DispatchSeq, first.Text)
		return
	}
	if first.Kind != meshTurnFrameStart || first.Start == nil {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameError,
			TaskID:      first.TaskID,
			DispatchSeq: first.DispatchSeq,
			Text:        "expected start frame",
		})
		return
	}
	start := first.Start
	taskID := strings.TrimSpace(start.TaskID)
	if taskID == "" {
		taskID = strings.TrimSpace(first.TaskID)
	}
	if taskID == "" {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind: meshTurnFrameError,
			Text: "taskId is required",
		})
		return
	}
	start.TaskID = taskID

	if s.local == nil {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameError,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			Text:        "local executor unavailable",
		})
		return
	}
	if s.auth == nil {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameError,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			Text:        "agent turn authorization unavailable",
		})
		return
	}
	policy, authErr := s.auth(remotePeer, start)
	if authErr != nil {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameError,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			Text:        authErr.Error(),
		})
		return
	}

	s.wg.Add(1)
	defer s.wg.Done()

	turnBase, _ := harness.WithTurnTimeoutPauseGroup(ctx)
	var (
		turnCtx    context.Context
		turnCancel context.CancelFunc
	)
	if start.TimeoutSec > 0 {
		turnCtx, turnCancel = harness.NewPausableTimeout(turnBase, time.Duration(start.TimeoutSec)*time.Second)
	} else {
		turnCtx, turnCancel = context.WithCancel(turnBase)
	}
	defer turnCancel()

	runKey := meshTurnRunKey(remotePeer, taskID)
	entry := &activeMeshTurn{
		dispatchSeq: start.DispatchSeq,
		cancel:      turnCancel,
	}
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

	var (
		promptMu         sync.Mutex
		pendingApprovals = make(map[string]chan harness.PermissionResponse)
		pendingQuestions = make(map[string]chan harness.QuestionResponse)
		reqSeq           atomic.Uint64
	)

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

	botCfg := start.Bot
	effWorkdir := strings.TrimSpace(start.Workdir)
	if allowed := strings.TrimSpace(policy.AllowedWorkdir); allowed != "" {
		effWorkdir = allowed
		botCfg.Workspace = allowed
		start.ConfigWorkspace = ""
	} else if effWorkdir != "" {
		botCfg.Workspace = effWorkdir
	} else if strings.TrimSpace(start.WorktreePath) != "" {
		effWorkdir = strings.TrimSpace(start.WorktreePath)
		botCfg.Workspace = effWorkdir
	}
	effPermMode := restrictPermissionMode(start.PermissionMode, policy.PermissionCeiling)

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
				_ = fw.WriteFrame(meshTurnFrame{
					Kind:        meshTurnFrameError,
					TaskID:      taskID,
					DispatchSeq: start.DispatchSeq,
					Text:        "materialize remote attachments: " + matErr.Error(),
				})
				return
			}
			turnAttachments = matAtts
			readOnlyPaths = roPaths
		}
	}

	chunkBatcher := newMeshChunkBatcher(func(chunk string) {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameChunk,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			Text:        chunk,
		})
	})
	defer chunkBatcher.Flush()

	req := TurnRequest{
		TaskID:              taskID,
		DispatchSeq:         start.DispatchSeq,
		IsFollowUp:          start.IsFollowUp,
		Bot:                 botCfg,
		Prompt:              promptText,
		Attachments:         turnAttachments,
		SessionID:           start.SessionID,
		Ephemeral:           start.Ephemeral,
		NoPool:              start.NoPool,
		SkipWorkspaceWrites: start.SkipWorkspaceWrites,
		WorkspaceSandbox:    start.WorkspaceSandbox || botCfg.WorkspaceSandbox,
		ReadOnlyPaths:       readOnlyPaths,
		PermissionMode:      effPermMode,
		ConfigWorkspace:     start.ConfigWorkspace,
		Workdir:             effWorkdir,
		WorkspaceID:         start.WorkspaceID,
		Isolation:           start.Isolation,
		WorktreePath:        start.WorktreePath,
		WorktreeBranch:      start.WorktreeBranch,
		BaseRef:             start.BaseRef,
		ContextSummary:      start.ContextSummary,
		SystemPromptAppend:  start.SystemPromptAppend,
		MCPHubURL:           start.MCPHubURL,
		ExtraEnv:            cloneStringMap(start.ExtraEnv),
		TimeoutSec:          start.TimeoutSec,
		OnText: func(chunk string) {
			chunkBatcher.Append(chunk)
		},
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameToolUse,
				TaskID:      taskID,
				DispatchSeq: start.DispatchSeq,
				Text:        toolName,
			})
		},
		OnStatus: func(status string) {
			if status == "" {
				return
			}
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameStatus,
				TaskID:      taskID,
				DispatchSeq: start.DispatchSeq,
				Text:        status,
			})
		},
		OnCheckpoint: func(ref string) {
			if ref == "" {
				return
			}
			chunkBatcher.Flush()
			_ = fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameCheckpoint,
				TaskID:      taskID,
				DispatchSeq: start.DispatchSeq,
				Text:        ref,
			})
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
			if err := fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameApprovalReq,
				ReqID:       reqID,
				TaskID:      taskID,
				DispatchSeq: start.DispatchSeq,
				ApprovalReq: &cpReq,
			}); err != nil {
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
			if err := fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameQuestionReq,
				ReqID:       reqID,
				TaskID:      taskID,
				DispatchSeq: start.DispatchSeq,
				QuestionReq: &cpReq,
			}); err != nil {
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

	_ = fw.WriteFrame(meshTurnFrame{
		Kind:        meshTurnFrameStatus,
		TaskID:      taskID,
		DispatchSeq: start.DispatchSeq,
		Text:        "running",
	})

	res, runErr := s.local.RunTurn(turnCtx, req)
	chunkBatcher.Flush()
	if runErr != nil {
		_ = fw.WriteFrame(meshTurnFrame{
			Kind:        meshTurnFrameError,
			TaskID:      taskID,
			DispatchSeq: start.DispatchSeq,
			Text:        runErr.Error(),
		})
		_ = stream.Close()
		<-readerDone
		return
	}
	if res == nil {
		res = &harness.TurnResult{BotID: botCfg.ID, SessionID: start.SessionID}
	}
	if res.BotID == "" {
		res.BotID = botCfg.ID
	}
	_ = fw.WriteFrame(meshTurnFrame{
		Kind:        meshTurnFrameDone,
		TaskID:      taskID,
		DispatchSeq: start.DispatchSeq,
		Result:      res,
	})
	_ = stream.Close()
	<-readerDone
}

type MeshRemoteExecutor struct {
	deviceID  string
	peer      mesh.PeerID
	node      *mesh.Node
	inspectFn func(context.Context) (PeerCapability, error)

	mu      sync.Mutex
	started map[string]bool
}

var _ Executor = (*MeshRemoteExecutor)(nil)

func NewMeshRemoteExecutor(
	deviceID string,
	peer mesh.PeerID,
	node *mesh.Node,
	inspectFn func(context.Context) (PeerCapability, error),
) *MeshRemoteExecutor {
	id := strings.TrimSpace(deviceID)
	if id == "" && !peer.IsZero() {
		id = peer.String()
	}
	return &MeshRemoteExecutor{
		deviceID:  id,
		peer:      peer,
		node:      node,
		inspectFn: inspectFn,
		started:   make(map[string]bool),
	}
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
	return PeerCapability{
		PeerID:         e.deviceID,
		Name:           e.deviceID,
		IsLocal:        false,
		Online:         online,
		PriorityTier:   PriorityStandard,
		PriorityWeight: DefaultWeightStandard,
		HasAgent:       true,
		HasShell:       true,
	}, nil
}

func (e *MeshRemoteExecutor) RunTurn(ctx context.Context, req TurnRequest) (*harness.TurnResult, error) {
	if e == nil || e.node == nil || e.peer.IsZero() {
		return nil, fmt.Errorf("mesh peer %q is unavailable", e.PeerID())
	}
	stream, err := e.node.OpenStream(ctx, e.peer, mesh.StreamAgentTurn)
	if err != nil {
		return nil, fmt.Errorf("open mesh agent stream: %w", err)
	}
	defer func() { _ = stream.Close() }()

	taskID := strings.TrimSpace(req.TaskID)
	fw := &meshTurnFrameWriter{w: stream}
	startFrame := meshTurnFrame{
		Kind:        meshTurnFrameStart,
		TaskID:      taskID,
		DispatchSeq: req.DispatchSeq,
		Start: &MeshTurnStartReq{
			TaskID:              taskID,
			DispatchSeq:         req.DispatchSeq,
			IsFollowUp:          req.IsFollowUp,
			Bot:                 req.Bot,
			Prompt:              req.Prompt,
			Attachments:         append([]harness.Attachment(nil), req.Attachments...),
			SessionID:           req.SessionID,
			Ephemeral:           req.Ephemeral,
			NoPool:              req.NoPool,
			SkipWorkspaceWrites: req.SkipWorkspaceWrites,
			WorkspaceSandbox:    req.WorkspaceSandbox,
			PermissionMode:      req.PermissionMode,
			ConfigWorkspace:     req.ConfigWorkspace,
			Workdir:             req.Workdir,
			WorkspaceID:         req.WorkspaceID,
			Isolation:           req.Isolation,
			WorktreePath:        req.WorktreePath,
			WorktreeBranch:      req.WorktreeBranch,
			BaseRef:             req.BaseRef,
			ContextSummary:      req.ContextSummary,
			SystemPromptAppend:  req.SystemPromptAppend,
			MCPHubURL:           req.MCPHubURL,
			ExtraEnv:            cloneStringMap(req.ExtraEnv),
			TimeoutSec:          req.TimeoutSec,
		},
	}
	if err := fw.WriteFrame(startFrame); err != nil {
		return nil, fmt.Errorf("send mesh turn start: %w", err)
	}

	turnDone := make(chan struct{})
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		select {
		case <-ctx.Done():
			_ = fw.WriteFrame(meshTurnFrame{
				Kind:        meshTurnFrameCancel,
				TaskID:      taskID,
				DispatchSeq: req.DispatchSeq,
				Text:        "context canceled",
			})
			_ = stream.Close()
		case <-turnDone:
		}
	}()
	defer func() {
		close(turnDone)
		<-cancelDone
	}()

	var (
		chunkBuf strings.Builder
		tools    []string
		wg       sync.WaitGroup
	)
	defer wg.Wait()

	buildPartial := func() *harness.TurnResult {
		return &harness.TurnResult{
			BotID:     req.Bot.ID,
			SessionID: req.SessionID,
			Text:      strings.TrimSpace(chunkBuf.String()),
			Tools:     append([]string(nil), tools...),
		}
	}

	markStarted := func() {
		if taskID == "" {
			return
		}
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
			return buildPartial(), fmt.Errorf("read mesh turn frame: %w", rerr)
		}
		if req.DispatchSeq > 0 && f.DispatchSeq > 0 && f.DispatchSeq != req.DispatchSeq {
			continue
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
		case meshTurnFrameToolUse:
			markStarted()
			if f.Text != "" {
				tools = append(tools, f.Text)
			}
			if req.OnToolUse != nil {
				req.OnToolUse(f.Text)
			}
		case meshTurnFrameStatus:
			markStarted()
			if req.OnStatus != nil {
				req.OnStatus(f.Text)
			}
		case meshTurnFrameCheckpoint:
			if f.Text != "" && req.OnCheckpoint != nil {
				req.OnCheckpoint(f.Text)
			}
		case meshTurnFrameApprovalReq:
			if f.ApprovalReq == nil {
				continue
			}
			reqID := f.ReqID
			pReq := *f.ApprovalReq
			wg.Add(1)
			go func() {
				defer wg.Done()
				var resp harness.PermissionResponse
				if req.OnPermission != nil {
					r, perr := req.OnPermission(ctx, pReq)
					if perr != nil {
						resp = harness.PermissionResponse{Decision: "reject", Reason: perr.Error()}
					} else {
						resp = r
					}
				} else {
					resp = harness.PermissionResponse{Decision: "reject", Reason: "approval handler unavailable"}
				}
				_ = fw.WriteFrame(meshTurnFrame{
					Kind:         meshTurnFrameApprovalResp,
					ReqID:        reqID,
					TaskID:       taskID,
					DispatchSeq:  req.DispatchSeq,
					ApprovalResp: &resp,
				})
			}()
		case meshTurnFrameQuestionReq:
			if f.QuestionReq == nil {
				continue
			}
			reqID := f.ReqID
			qReq := *f.QuestionReq
			wg.Add(1)
			go func() {
				defer wg.Done()
				var resp harness.QuestionResponse
				if req.OnQuestion != nil {
					r, qerr := req.OnQuestion(ctx, qReq)
					if qerr != nil {
						resp = harness.QuestionResponse{Cancelled: true, Message: qerr.Error()}
					} else {
						resp = r
					}
				} else {
					resp = harness.QuestionResponse{Cancelled: true, Message: "question handler unavailable"}
				}
				_ = fw.WriteFrame(meshTurnFrame{
					Kind:         meshTurnFrameQuestionResp,
					ReqID:        reqID,
					TaskID:       taskID,
					DispatchSeq:  req.DispatchSeq,
					QuestionResp: &resp,
				})
			}()
		case meshTurnFrameDone:
			markStarted()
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
			return buildPartial(), errors.New(normalizeRemoteError(f.Text))
		}
	}
}

func (e *MeshRemoteExecutor) CancelTurn(ctx context.Context, taskID string, dispatchSeq int64, reason string) error {
	if e == nil || e.node == nil || e.peer.IsZero() {
		return nil
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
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
	return fw.WriteFrame(meshTurnFrame{
		Kind:        meshTurnFrameCancel,
		TaskID:      taskID,
		DispatchSeq: dispatchSeq,
		Text:        reason,
	})
}

func singleQuotePOSIXShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func buildMeshShellCommandWithEnv(cmdText string, env map[string]string) (string, error) {
	if len(env) == 0 {
		return cmdText, nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if !validShellEnvKeyRe.MatchString(k) {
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

	client, err := mesh.DialSSH(runCtx, e.node, e.peer, mesh.SSHDialOptions{
		Workspace: strings.TrimSpace(req.Cwd),
	})
	if err != nil {
		return &ShellResult{OK: false, ExitCode: 1, Error: err.Error()}, err
	}
	defer func() { _ = client.Close() }()

	outBuf := &cappedBuffer{limit: maxLocalShellOutputBytes}
	var outMu sync.Mutex
	w := &lockedCappedWriter{mu: &outMu, dst: outBuf}
	exitCode, err := client.ExecStream(runCtx, cmdLine, nil, w, w)
	out := outBuf.String()
	if outBuf.truncated {
		out += "\n[output truncated at 512KB]"
	}
	if err != nil {
		return &ShellResult{OK: false, ExitCode: 1, Output: out, Error: err.Error()}, err
	}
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
