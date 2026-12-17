package hub

import (
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const maxMeshTaskTraceFrameBytes, meshTaskTraceRPCTimeout = 8 << 20, 3 * time.Second

// MeshTaskTraceRequest asks a remote mesh peer for a read-only BotTask and/or
// its bot_task_events when the requesting node only has a synced routine_runs row.
type MeshTaskTraceRequest struct {
	TaskID        string `json:"taskId"`
	IncludeEvents bool   `json:"includeEvents,omitempty"`
	AfterSeq      int64  `json:"afterSeq,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	ExcludeChunks bool   `json:"excludeChunks,omitempty"`
}

// MeshTaskTraceResponse returns the remote node's BotTask and BotTaskEvents.
type MeshTaskTraceResponse struct {
	OK         bool                 `json:"ok"`
	Found      bool                 `json:"found"`
	SourceHost string               `json:"sourceHost,omitempty"`
	Task       *state.BotTask       `json:"task,omitempty"`
	Events     []state.BotTaskEvent `json:"events,omitempty"`
	Error      string               `json:"error,omitempty"`
}
type meshTaskTraceServer struct {
	hub    *Hub
	mu     sync.Mutex
	node   *mesh.Node
	closed bool
}

func newMeshTaskTraceServer(h *Hub) *meshTaskTraceServer { return &meshTaskTraceServer{hub: h} }
func (s *meshTaskTraceServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamTaskTrace, s.handleStream)
}
func (s *meshTaskTraceServer) Close() {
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
	s.mu.Unlock()
	if n != nil {
		n.HandleStream(mesh.StreamTaskTrace, nil)
	}
}
func writeMeshTaskTraceFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > maxMeshTaskTraceFrameBytes {
		return fmt.Errorf("mesh task trace frame exceeds %d bytes", maxMeshTaskTraceFrameBytes)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(raw) > 0 {
		if _, err := w.Write(raw); err != nil {
			return err
		}
	}
	return nil
}
func readMeshTaskTraceFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxMeshTaskTraceFrameBytes {
		return fmt.Errorf("invalid mesh task trace frame size %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, dst)
}
func (s *meshTaskTraceServer) handleStream(_ context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	if s == nil || s.hub == nil {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: "hub unavailable"})
		return
	}
	if s.hub.isMeshPeerRevoked(peer) {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: "mesh peer is revoked"})
		return
	}
	if !s.hub.isMeshPeerTrusted(peer) {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: "mesh peer is not paired or trusted"})
		return
	}
	var req MeshTaskTraceRequest
	if err := readMeshTaskTraceFrame(stream, &req); err != nil {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: err.Error()})
		return
	}
	taskID := strings.TrimSpace(req.TaskID)
	if taskID == "" || s.hub.store == nil {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: true, Found: false})
		return
	}
	task, ok, err := s.hub.store.GetBotTask(taskID)
	if err != nil {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: err.Error()})
		return
	}
	if !ok {
		_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: true, Found: false})
		return
	}
	s.hub.hydrateTaskLiveState(&task)
	host, _ := os.Hostname()
	resp := MeshTaskTraceResponse{OK: true, Found: true, SourceHost: strings.TrimSpace(host), Task: &task}
	if req.IncludeEvents {
		limit := req.Limit
		zzSet(limit <= 0 || limit > 500, &limit, 200)
		evs, evErr := s.hub.store.ListBotTaskEventsFiltered(taskID, req.AfterSeq, limit, req.ExcludeChunks)
		if evErr != nil {
			_ = writeMeshTaskTraceFrame(stream, MeshTaskTraceResponse{OK: false, Error: evErr.Error()})
			return
		}
		resp.Events = evs
	}
	_ = writeMeshTaskTraceFrame(stream, resp)
}

// CallMeshTaskTrace fetches a read-only BotTask and optional events from a peer.
func CallMeshTaskTrace(ctx context.Context, n *mesh.Node, peer mesh.PeerID, req MeshTaskTraceRequest) (*MeshTaskTraceResponse, error) {
	if n == nil {
		return nil, errors.New("mesh node unavailable")
	}
	if peer.IsZero() {
		return nil, errors.New("mesh peer id is required")
	}
	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	if _, hasDeadline := callCtx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(callCtx, meshTaskTraceRPCTimeout)
		defer cancel()
	}
	stream, err := n.OpenStream(callCtx, peer, mesh.StreamTaskTrace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	if err := writeMeshTaskTraceFrame(stream, req); err != nil {
		return nil, err
	}
	var resp MeshTaskTraceResponse
	if err := readMeshTaskTraceFrame(stream, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		if resp.Error == "" {
			return nil, errors.New("remote mesh task trace failed")
		}
		return nil, errors.New(resp.Error)
	}
	return &resp, nil
}

// fetchRemoteMeshTaskTrace queries connected non-revoked mesh peers on demand
// when a task (e.g. a routine run executed on another node) is missing locally.
func (h *Hub) fetchRemoteMeshTaskTrace(ctx context.Context, req MeshTaskTraceRequest) (*MeshTaskTraceResponse, bool) {
	if h == nil || strings.TrimSpace(req.TaskID) == "" {
		return nil, false
	}
	mn := h.MeshNode()
	if mn == nil {
		return nil, false
	}
	selfID, peers := mn.PeerID(), mn.ConnectedPeers()
	if len(peers) == 0 {
		return nil, false
	}
	callCtx, cancel := context.WithTimeout(ctx, meshTaskTraceRPCTimeout)
	defer cancel()
	for _, pid := range peers {
		if pid.IsZero() || pid == selfID || h.isMeshPeerRevoked(pid) {
			continue
		}
		resp, err := CallMeshTaskTrace(callCtx, mn, pid, req)
		if err != nil || resp == nil || !resp.Found {
			continue
		}
		return resp, true
	}
	return nil, false
}
