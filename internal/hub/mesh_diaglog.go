package hub

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/mesh"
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

const (
	maxMeshDiagLogFrameBytes = 2 << 20
	meshDiagLogRPCTimeout    = 2500 * time.Millisecond
	maxMeshDiagLogLimit      = 200
)

// MeshDiagLogRequest asks a remote mesh peer for a filtered slice of its
// diagnostic logs, or to clear its diagnostic logs when Action == "clear".
type MeshDiagLogRequest struct {
	Action   string `json:"action,omitempty"`
	Source   string `json:"source,omitempty"`
	SourceID string `json:"sourceId,omitempty"`
	Category string `json:"category,omitempty"`
	Level    string `json:"level,omitempty"`
	Query    string `json:"query,omitempty"`
	SinceTS  int64  `json:"sinceTs,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

// MeshDiagLogResponse returns the remote peer's diagnostic log entries and
// source summaries.
type MeshDiagLogResponse struct {
	OK           bool                    `json:"ok"`
	PeerHostID   string                  `json:"peerHostId,omitempty"`
	PeerHostName string                  `json:"peerHostName,omitempty"`
	Entries      []diaglog.Entry         `json:"entries,omitempty"`
	Sources      []diaglog.SourceSummary `json:"sources,omitempty"`
	Total        int                     `json:"total,omitempty"`
	Error        string                  `json:"error,omitempty"`
}

// MeshDiagLogFanoutResult holds the aggregated responses and per-peer errors
// from a concurrent fan-out across connected non-revoked mesh peers.
type MeshDiagLogFanoutResult struct {
	Responses    []*MeshDiagLogResponse
	PeersQueried int
	PeerErrors   map[string]string
}

// MeshDiagLogClearResult holds the aggregated outcome of a concurrent clear
// fan-out across connected non-revoked mesh peers.
type MeshDiagLogClearResult struct {
	PeersCleared int
	PeerErrors   map[string]string
}

type meshDiagLogServer struct {
	hub    *Hub
	mu     sync.Mutex
	node   *mesh.Node
	closed bool
}

func newMeshDiagLogServer(h *Hub) *meshDiagLogServer { return &meshDiagLogServer{hub: h} }

func (s *meshDiagLogServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamDiagLog, s.handleStream)
}

func (s *meshDiagLogServer) Close() {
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
		n.HandleStream(mesh.StreamDiagLog, nil)
	}
}

func writeMeshDiagLogFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > maxMeshDiagLogFrameBytes {
		return fmt.Errorf("mesh diaglog frame exceeds %d bytes", maxMeshDiagLogFrameBytes)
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

func readMeshDiagLogFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxMeshDiagLogFrameBytes {
		return fmt.Errorf("invalid mesh diaglog frame size %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, dst)
}

func tagDiagEntryHub(e diaglog.Entry, hubName string) diaglog.Entry {
	cp := e
	cloned := make(map[string]string, len(e.Fields)+1)
	for k, v := range e.Fields {
		cloned[k] = v
	}
	if hubName != "" {
		cloned["hub"] = hubName
	}
	if len(cloned) > 0 {
		cp.Fields = cloned
	} else {
		cp.Fields = nil
	}
	return cp
}

func (s *meshDiagLogServer) handleStream(_ context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	if s == nil || s.hub == nil {
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{OK: false, Error: "hub unavailable"})
		return
	}
	if s.hub.isMeshPeerRevoked(peer) {
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{OK: false, Error: "mesh peer is revoked"})
		return
	}
	if !s.hub.isMeshPeerTrusted(peer) {
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{OK: false, Error: "mesh peer is not paired or trusted"})
		return
	}
	var req MeshDiagLogRequest
	if err := readMeshDiagLogFrame(stream, &req); err != nil {
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{OK: false, Error: err.Error()})
		return
	}
	limit := req.Limit
	if limit <= 0 || limit > maxMeshDiagLogLimit {
		limit = maxMeshDiagLogLimit
	}
	hostID := strings.TrimSpace(s.hub.HostID())
	hostName := hostID
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		hostName = strings.TrimSpace(hn)
	}
	st := s.hub.DiagLogs()
	if strings.EqualFold(strings.TrimSpace(req.Action), "clear") {
		if st != nil {
			st.Clear()
		}
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{
			OK:           true,
			PeerHostID:   hostID,
			PeerHostName: hostName,
		})
		return
	}
	if st == nil {
		_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{
			OK:           true,
			PeerHostID:   hostID,
			PeerHostName: hostName,
			Entries:      []diaglog.Entry{},
			Sources:      []diaglog.SourceSummary{},
		})
		return
	}
	res := st.Query(diaglog.QueryFilter{
		Source:   req.Source,
		SourceID: req.SourceID,
		Category: req.Category,
		Level:    req.Level,
		Query:    req.Query,
		SinceTS:  req.SinceTS,
		Limit:    limit,
	})
	entries := make([]diaglog.Entry, len(res.Entries))
	for i, e := range res.Entries {
		entries[i] = tagDiagEntryHub(e, hostName)
	}
	_ = writeMeshDiagLogFrame(stream, MeshDiagLogResponse{
		OK:           true,
		PeerHostID:   hostID,
		PeerHostName: hostName,
		Entries:      entries,
		Sources:      res.Sources,
		Total:        res.Total,
	})
}

// CallMeshDiagLog queries a remote mesh peer for its diagnostic logs.
func CallMeshDiagLog(ctx context.Context, n *mesh.Node, peer mesh.PeerID, req MeshDiagLogRequest) (*MeshDiagLogResponse, error) {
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
		callCtx, cancel = context.WithTimeout(callCtx, meshDiagLogRPCTimeout)
		defer cancel()
	}
	if !strings.EqualFold(strings.TrimSpace(req.Action), "clear") && (req.Limit <= 0 || req.Limit > maxMeshDiagLogLimit) {
		req.Limit = maxMeshDiagLogLimit
	}
	stream, err := n.OpenStream(callCtx, peer, mesh.StreamDiagLog)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	if ds, ok := stream.(interface{ SetDeadline(time.Time) error }); ok {
		if dl, hasDL := callCtx.Deadline(); hasDL {
			_ = ds.SetDeadline(dl)
		}
	}
	if err := writeMeshDiagLogFrame(stream, req); err != nil {
		return nil, err
	}
	var resp MeshDiagLogResponse
	if err := readMeshDiagLogFrame(stream, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		if resp.Error == "" {
			return nil, errors.New("remote mesh diaglog query failed")
		}
		return nil, errors.New(resp.Error)
	}
	if resp.PeerHostName != "" {
		for i, e := range resp.Entries {
			if e.Fields["hub"] == "" {
				resp.Entries[i] = tagDiagEntryHub(e, resp.PeerHostName)
			}
		}
	}
	return &resp, nil
}

// QueryMeshPeerDiagLogs fans out a diagnostic log query concurrently to all
// connected non-revoked mesh peers within a bounded 2.5s deadline.
func (h *Hub) QueryMeshPeerDiagLogs(ctx context.Context, req MeshDiagLogRequest) MeshDiagLogFanoutResult {
	out := MeshDiagLogFanoutResult{PeerErrors: map[string]string{}}
	if h == nil {
		return out
	}
	mn := h.MeshNode()
	if mn == nil {
		return out
	}
	selfID, allPeers := mn.PeerID(), mn.ConnectedPeers()
	eligible := make([]mesh.PeerID, 0, len(allPeers))
	for _, pid := range allPeers {
		if pid.IsZero() || pid == selfID || h.isMeshPeerRevoked(pid) {
			continue
		}
		eligible = append(eligible, pid)
	}
	if len(eligible) == 0 {
		return out
	}
	out.PeersQueried = len(eligible)
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, meshDiagLogRPCTimeout)
	defer cancel()
	if req.Limit <= 0 || req.Limit > maxMeshDiagLogLimit {
		req.Limit = maxMeshDiagLogLimit
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, pid := range eligible {
		wg.Add(1)
		go func(peer mesh.PeerID) {
			defer wg.Done()
			resp, err := CallMeshDiagLog(callCtx, mn, peer, req)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.PeerErrors[peer.String()] = err.Error()
				return
			}
			if resp != nil {
				out.Responses = append(out.Responses, resp)
			}
		}(pid)
	}
	wg.Wait()
	return out
}

// ClearMeshPeerDiagLogs fans out a diagnostic log clear request concurrently to
// all connected non-revoked mesh peers within a bounded 2.5s deadline.
func (h *Hub) ClearMeshPeerDiagLogs(ctx context.Context) MeshDiagLogClearResult {
	out := MeshDiagLogClearResult{PeerErrors: map[string]string{}}
	if h == nil {
		return out
	}
	mn := h.MeshNode()
	if mn == nil {
		return out
	}
	selfID, allPeers := mn.PeerID(), mn.ConnectedPeers()
	eligible := make([]mesh.PeerID, 0, len(allPeers))
	for _, pid := range allPeers {
		if pid.IsZero() || pid == selfID || h.isMeshPeerRevoked(pid) {
			continue
		}
		eligible = append(eligible, pid)
	}
	if len(eligible) == 0 {
		return out
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, meshDiagLogRPCTimeout)
	defer cancel()
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, pid := range eligible {
		wg.Add(1)
		go func(peer mesh.PeerID) {
			defer wg.Done()
			_, err := CallMeshDiagLog(callCtx, mn, peer, MeshDiagLogRequest{Action: "clear"})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.PeerErrors[peer.String()] = err.Error()
				return
			}
			out.PeersCleared++
		}(pid)
	}
	wg.Wait()
	return out
}
