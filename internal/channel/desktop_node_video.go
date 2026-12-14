package channel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/desktop"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
)

const nodeVideoRendezvousTimeout = 3500 * time.Millisecond

type nodeVideoRendezvousEntry struct {
	nodeID string
	connCh chan nodeVideoTunnelConn
}

type nodeVideoTunnelConn struct {
	conn *websocket.Conn
	done chan struct{}
}

func newNodeVideoStreamID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format("20060102150405.000000000")))
	}
	return hex.EncodeToString(b[:])
}

func (s *HTTPServer) registerNodeVideoRendezvous(nodeID string) (string, *nodeVideoRendezvousEntry, func()) {
	streamID := newNodeVideoStreamID()
	entry := &nodeVideoRendezvousEntry{
		nodeID: strings.TrimSpace(nodeID),
		connCh: make(chan nodeVideoTunnelConn, 1),
	}
	s.nodeVideoMu.Lock()
	if s.nodeVideoPending == nil {
		s.nodeVideoPending = make(map[string]*nodeVideoRendezvousEntry)
	}
	s.nodeVideoPending[streamID] = entry
	s.nodeVideoMu.Unlock()

	cleanup := func() {
		s.nodeVideoMu.Lock()
		if cur, ok := s.nodeVideoPending[streamID]; ok && cur == entry {
			delete(s.nodeVideoPending, streamID)
		}
		s.nodeVideoMu.Unlock()
	}
	return streamID, entry, cleanup
}

func (s *HTTPServer) takeNodeVideoRendezvous(streamID string) (*nodeVideoRendezvousEntry, bool) {
	s.nodeVideoMu.Lock()
	defer s.nodeVideoMu.Unlock()
	if s.nodeVideoPending == nil {
		return nil, false
	}
	entry, ok := s.nodeVideoPending[streamID]
	if ok {
		delete(s.nodeVideoPending, streamID)
	}
	return entry, ok
}

func (s *HTTPServer) handleNodeDesktopV2VideoWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceNodeProtocol(w, r, 0) {
		return
	}
	streamID := strings.TrimSpace(r.URL.Query().Get("streamId"))
	if streamID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "streamId is required"})
		return
	}
	reqNodeID := strings.TrimSpace(r.URL.Query().Get("nodeId"))

	s.nodeVideoMu.Lock()
	entry := s.nodeVideoPending[streamID]
	s.nodeVideoMu.Unlock()
	if entry == nil {
		s.logDiag("warn", "desktop", "node video tunnel rejected: unknown or expired streamId", map[string]string{
			"streamId": streamID,
			"nodeId":   reqNodeID,
		})
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown or expired streamId"})
		return
	}
	if reqNodeID != "" && reqNodeID != entry.nodeID {
		s.logDiag("warn", "desktop", "node video tunnel rejected: nodeId mismatch", map[string]string{
			"streamId": streamID,
			"nodeId":   reqNodeID,
			"expected": entry.nodeID,
		})
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "nodeId mismatch"})
		return
	}

	auth := s.nodeAuthForRequest(r)
	if err := s.nodes().AuthorizeNodeAccess(entry.nodeID, auth); err != nil {
		s.logDiag("warn", "desktop", "node video tunnel rejected: auth failed", map[string]string{
			"streamId": streamID,
			"nodeId":   entry.nodeID,
			"err":      err.Error(),
		})
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}

	taken, ok := s.takeNodeVideoRendezvous(streamID)
	if !ok || taken != entry {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown or expired streamId"})
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(v2VideoPeerSpliceReadLimit)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()

	done := make(chan struct{})
	select {
	case taken.connCh <- nodeVideoTunnelConn{conn: conn, done: done}:
	default:
		return
	}

	select {
	case <-done:
	case <-r.Context().Done():
	}
}

func (s *HTTPServer) tryServeNodeDesktopV2VideoTunnel(
	parentCtx context.Context,
	conn *websocket.Conn,
	spec desktop.TargetSpec,
	rawCodec string,
	reqPreset string,
	reqMaxW int,
	reqMaxH int,
	transportClass desktop.TransportClass,
) bool {
	if strings.EqualFold(strings.TrimSpace(rawCodec), "jpeg") {
		return false
	}
	n, found := s.nodes().Get(spec.NodeID)
	if !found || !n.Connected || !n.HasCapability(protocol.CapNodeDesktopV2Video) {
		return false
	}

	streamID, entry, cleanup := s.registerNodeVideoRendezvous(spec.NodeID)
	defer cleanup()

	start := time.Now()
	openCtx, openCancel := context.WithTimeout(parentCtx, 3*time.Second)
	err := s.nodes().OpenDesktopVideoStream(openCtx, spec.NodeID, node.DesktopVideoOpenRequest{
		StreamID:       streamID,
		Slot:           spec.VirtualSlot,
		Codec:          rawCodec,
		Preset:         reqPreset,
		MaxW:           reqMaxW,
		MaxH:           reqMaxH,
		TransportClass: string(transportClass),
	})
	openCancel()
	if err != nil {
		s.logDiag("warn", "desktop", "node video open rpc failed; falling back to jpeg", map[string]string{
			"nodeId": spec.NodeID,
			"codec":  rawCodec,
			"err":    err.Error(),
		})
		return false
	}

	timer := time.NewTimer(nodeVideoRendezvousTimeout)
	defer timer.Stop()

	select {
	case tunnel := <-entry.connCh:
		defer close(tunnel.done)
		defer tunnel.conn.CloseNow()
		s.logDiag("info", "desktop", "node video tunnel spliced", map[string]string{
			"nodeId":    spec.NodeID,
			"streamId":  streamID,
			"codec":     rawCodec,
			"transport": string(transportClass),
			"waitMs":    fmt.Sprintf("%d", time.Since(start).Milliseconds()),
		})
		spliceErr := splicePeerV2VideoWebSockets(parentCtx, conn, tunnel.conn, v2VideoReadLimit, v2VideoPeerSpliceReadLimit, s.v2VideoWriteDeadline())
		if spliceErr != nil && parentCtx.Err() == nil {
			s.logDiag("warn", "desktop", "node video tunnel splice ended with error", map[string]string{
				"nodeId":   spec.NodeID,
				"streamId": streamID,
				"err":      spliceErr.Error(),
			})
		}
		return true
	case <-parentCtx.Done():
		return true
	case <-timer.C:
		s.logDiag("warn", "desktop", "node video tunnel rendezvous timed out; falling back to jpeg", map[string]string{
			"nodeId":    spec.NodeID,
			"streamId":  streamID,
			"codec":     rawCodec,
			"timeoutMs": fmt.Sprintf("%d", nodeVideoRendezvousTimeout.Milliseconds()),
		})
		cleanup()
		select {
		case tunnel := <-entry.connCh:
			tunnel.conn.CloseNow()
			close(tunnel.done)
		default:
		}
		return false
	}
}
