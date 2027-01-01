package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/protocol"
	"bot-hub/internal/worktree"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

const (
	maxMeshProjectRPCFrameBytes        = 8 << 20
	defaultMeshProjectRPCTimeout       = 30 * time.Second
	meshProjectRPCFrameIOTimeout       = 15 * time.Second
	meshProjectRPCMaxServerExecTimeout = 3 * time.Minute
)

// MeshProjectRPCRequest carries a cross-node project RPC invocation over
// mesh.StreamProjectRPC, using the same action names and payload types as
// legacy node.Registry.Call ("project_probe", "project_context",
// "project_attach", "project_sync", "project_checkout").
type MeshProjectRPCRequest struct {
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
}

type meshProjectRPCServer struct {
	hub      *Hub
	wtLocker *worktree.Locker
	mu       sync.Mutex
	node     *mesh.Node
	closed   bool
}

func newMeshProjectRPCServer(h *Hub) *meshProjectRPCServer {
	return &meshProjectRPCServer{hub: h, wtLocker: worktree.NewLocker()}
}

func (s *meshProjectRPCServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamProjectRPC, s.handleStream)
}

func (s *meshProjectRPCServer) Close() {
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
		n.HandleStream(mesh.StreamProjectRPC, nil)
	}
}

var meshProjectRPCWriteBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func writeMeshProjectRPCFrame(w io.Writer, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(raw) > maxMeshProjectRPCFrameBytes {
		return fmt.Errorf("mesh project rpc frame exceeds %d bytes", maxMeshProjectRPCFrameBytes)
	}
	total := 4 + len(raw)
	if total <= 64*1024 {
		bp := meshProjectRPCWriteBufPool.Get().(*[]byte)
		buf := (*bp)[:0]
		if cap(buf) < total {
			buf = make([]byte, total)
		} else {
			buf = buf[:total]
		}
		binary.BigEndian.PutUint32(buf[:4], uint32(len(raw)))
		copy(buf[4:], raw)
		_, err = w.Write(buf)
		*bp = buf[:0]
		meshProjectRPCWriteBufPool.Put(bp)
		return err
	}
	buf := make([]byte, total)
	binary.BigEndian.PutUint32(buf[:4], uint32(len(raw)))
	copy(buf[4:], raw)
	_, err = w.Write(buf)
	return err
}

func readMeshProjectRPCFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxMeshProjectRPCFrameBytes {
		return fmt.Errorf("invalid mesh project rpc frame size %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	return json.Unmarshal(buf, dst)
}

func meshProjectErrorResult(err error) node.Result {
	if err == nil {
		return node.Result{OK: true}
	}
	res := node.Result{OK: false, Error: err.Error()}
	if werr, ok := protocol.AsWorkspaceNotAuthorized(err); ok {
		res.ErrorCode = protocol.ErrCodeWorkspaceNotAuthorized
		res.ErrorPath = werr.Path
		if b, merr := json.Marshal(map[string]string{"code": protocol.ErrCodeWorkspaceNotAuthorized, "error": err.Error(), "path": werr.Path}); merr == nil {
			res.Output = string(b)
		}
		return res
	}
	if code := project.ErrorCode(err); code != "" {
		if b, merr := json.Marshal(map[string]string{"code": code, "error": err.Error()}); merr == nil {
			res.Output = string(b)
		}
	}
	return res
}

func (s *meshProjectRPCServer) authorizePeer(peer mesh.PeerID) error {
	if s == nil || s.hub == nil {
		return errors.New("hub unavailable")
	}
	if peer.IsZero() {
		return errors.New("missing authenticated mesh peer identity")
	}
	if s.hub.isMeshPeerRevoked(peer) {
		return fmt.Errorf("%w: mesh peer %s is revoked", ErrMeshPolicyDenied, peer.ShortString())
	}
	if !s.hub.isMeshPeerTrusted(peer) {
		return fmt.Errorf("%w: mesh peer %s is not paired or trusted", ErrMeshPolicyDenied, peer.ShortString())
	}
	tier, _, _ := s.hub.localMeshNodePermissions()
	if tier == protocol.PeerPriorityClientOnly {
		return fmt.Errorf("%w: client_only peer does not permit project operations", ErrMeshPolicyDenied)
	}
	return nil
}

func (s *meshProjectRPCServer) authorizePeerPerm(requiredPerm string) error {
	if requiredPerm == "" {
		return nil
	}
	_, perms, explicitPerms := s.hub.localMeshNodePermissions()
	if !meshPermAllows(perms, explicitPerms, requiredPerm) {
		return fmt.Errorf("%w: node permissions do not permit %q access", ErrMeshPolicyDenied, node.PermLabel(requiredPerm))
	}
	return nil
}

func (s *meshProjectRPCServer) handleStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	rpcStart := time.Now()
	rpcKind := "project_rpc"
	rpcErr := false
	defer func() {
		if s != nil && s.hub != nil {
			s.hub.ObserveMeshRPC(rpcKind, time.Since(rpcStart), rpcErr)
		}
	}()
	writeResp := func(res node.Result) {
		if !res.OK {
			rpcErr = true
		}
		if wd, ok := stream.(interface{ SetWriteDeadline(time.Time) error }); ok {
			_ = wd.SetWriteDeadline(time.Now().Add(meshProjectRPCFrameIOTimeout))
		}
		_ = writeMeshProjectRPCFrame(stream, res)
	}
	if err := s.authorizePeer(peer); err != nil {
		writeResp(node.Result{OK: false, Error: err.Error()})
		return
	}
	rd, hasRD := stream.(interface{ SetReadDeadline(time.Time) error })
	if hasRD {
		_ = rd.SetReadDeadline(time.Now().Add(meshProjectRPCFrameIOTimeout))
	}
	var req MeshProjectRPCRequest
	if err := readMeshProjectRPCFrame(stream, &req); err != nil {
		writeResp(node.Result{OK: false, Error: err.Error()})
		return
	}
	if hasRD {
		_ = rd.SetReadDeadline(time.Time{})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	execCtx, cancel := context.WithTimeout(ctx, meshProjectRPCMaxServerExecTimeout)
	defer cancel()
	action := strings.TrimSpace(req.Action)
	if action != "" {
		rpcKind = "project_rpc:" + action
	}
	var res node.Result
	switch action {
	case "project_probe", "project_context", "project_attach", "project_sync", "project_checkout":
		if err := s.authorizePeerPerm(node.PermFiles); err != nil {
			writeResp(node.Result{OK: false, Error: err.Error()})
			return
		}
		switch action {
		case "project_probe":
			res = s.rpcProjectProbe(execCtx, req.Args)
		case "project_context":
			res = s.rpcProjectContext(execCtx, req.Args)
		case "project_attach":
			res = s.rpcProjectAttach(execCtx, req.Args)
		case "project_sync":
			res = s.rpcProjectSync(execCtx, req.Args)
		case "project_checkout":
			res = s.rpcProjectCheckout(execCtx, req.Args)
		}
	case ActionMCPCatalog:
		res = s.hub.handleRPCMCPCatalog(execCtx, req.Args)
	case ActionMCPCall:
		res = s.hub.handleRPCMCPCall(execCtx, req.Args)
	case "workspace_check":
		res = s.rpcWorkspaceCheck(peer, req.Args)
	case "workspace_add":
		res = s.rpcWorkspaceAdd(req.Args)
	case "workspace_grant_once":
		res = s.rpcWorkspaceGrantOnce(peer, req.Args)
	case "workspace_revoke_task":
		res = s.rpcWorkspaceRevokeTask(req.Args)
	case "node_capabilities":
		res = meshJSONRPCResult(map[string]any{
			"capabilities":    s.hub.LocalNodeCapabilities(),
			"protocolVersion": protocol.CurrentProtocol,
			"version":         protocol.AppVersion,
		})
	case "worktree_prepare", "worktree_checkpoint", "worktree_diff", "worktree_land", "worktree_rollback", "worktree_remove", "worktree_ensure_target", "worktree_cleanup_target", "worktree_list":
		if err := s.authorizePeerPerm(node.PermAgent); err != nil {
			writeResp(node.Result{OK: false, Error: err.Error()})
			return
		}
		switch action {
		case "worktree_prepare":
			res = s.rpcWorktreePrepare(execCtx, peer, req.Args)
		case "worktree_checkpoint":
			res = s.rpcWorktreeCheckpoint(execCtx, peer, req.Args)
		case "worktree_diff":
			res = s.rpcWorktreeDiff(execCtx, peer, req.Args)
		case "worktree_land":
			res = s.rpcWorktreeLand(execCtx, peer, req.Args)
		case "worktree_rollback":
			res = s.rpcWorktreeRollback(execCtx, peer, req.Args)
		case "worktree_remove":
			res = s.rpcWorktreeRemove(execCtx, peer, req.Args)
		case "worktree_ensure_target":
			res = s.rpcWorktreeEnsureTarget(execCtx, peer, req.Args)
		case "worktree_cleanup_target":
			res = s.rpcWorktreeCleanupTarget(execCtx, peer, req.Args)
		case "worktree_list":
			res = s.rpcWorktreeList(execCtx, peer, req.Args)
		}
	default:
		res = node.Result{OK: false, Error: fmt.Sprintf("unsupported mesh project rpc action %q", req.Action)}
	}
	writeResp(res)
}

func (s *meshProjectRPCServer) rpcWorkspaceCheck(peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args struct {
		Path           string `json:"path"`
		Perm           string `json:"perm,omitempty"`
		TaskID         string `json:"taskId,omitempty"`
		PermissionMode string `json:"permissionMode,omitempty"`
		Consume        bool   `json:"consume,omitempty"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid workspace_check args"}
	}
	if perm := strings.TrimSpace(args.Perm); perm != "" {
		if err := s.authorizePeerPerm(perm); err != nil {
			return node.Result{OK: false, Error: err.Error()}
		}
	}
	sshEnforces := s.hub.RestrictWorkspaces() || node.IntersectPermissionMode("", s.hub.localNodeMaxPermissionMode()) == config.PermissionModeAsk
	consumeGrant := args.Consume && !sshEnforces
	_, _, _, _, err := s.hub.authorizeMeshWorkspaceWithMode(peer, args.Path, args.TaskID, args.PermissionMode, consumeGrant)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	return node.Result{OK: true}
}

func (s *meshProjectRPCServer) rpcWorkspaceAdd(raw json.RawMessage) node.Result {
	var args node.WorkspaceAddArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid workspace_add args"}
	}
	ws, all, err := s.hub.AddNodeWorkspace(args.Path, args.Name)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	b, _ := json.Marshal(map[string]any{"workspace": ws, "workspaces": all})
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcWorkspaceGrantOnce(peer mesh.PeerID, raw json.RawMessage) node.Result {
	var args TempWorkspaceGrantRequest
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid workspace_grant_once args"}
	}
	if strings.TrimSpace(args.PeerID) == "" && !peer.IsZero() {
		args.PeerID = peer.String()
	}
	grant, err := s.hub.GrantTempWorkspaceOnce(args)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	b, _ := json.Marshal(grant)
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcWorkspaceRevokeTask(raw json.RawMessage) node.Result {
	var args node.WorkspaceRevokeTaskArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid workspace_revoke_task args"}
	}
	removed := s.hub.RevokeTempWorkspaceGrantsByTask(args.TaskID)
	b, _ := json.Marshal(map[string]any{"removed": removed})
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectProbe(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectProbeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_probe args"}
	}
	probe, err := s.hub.localProjectExecutor(true).Probe(ctx, args)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	b, err := json.Marshal(probe)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectContext(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectContextArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return node.Result{OK: false, Error: "invalid project_context args"}
		}
	}
	pctx, err := s.hub.localProjectExecutor(true).Context(ctx, args)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	b, err := json.Marshal(pctx)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectAttach(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectAttachArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_attach args"}
	}
	resp, err := s.hub.localProjectExecutor(true).Attach(ctx, args)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	projectID := strings.TrimSpace(args.ProjectID)
	s.hub.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: projectID, Action: "attached"}})
	s.hub.wakeProjectSyncLoop()
	b, err := json.Marshal(resp)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectSync(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectSyncArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_sync args"}
	}
	resp, err := s.hub.localProjectExecutor(true).Sync(ctx, args)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

func (s *meshProjectRPCServer) rpcProjectCheckout(ctx context.Context, raw json.RawMessage) node.Result {
	var args node.ProjectCheckoutArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return node.Result{OK: false, Error: "invalid project_checkout args"}
	}
	resp, err := s.hub.localProjectExecutor(true).Checkout(ctx, args)
	if err != nil {
		return meshProjectErrorResult(err)
	}
	projectID := strings.TrimSpace(args.ProjectID)
	s.hub.broadcast(Event{Type: "projects_changed", Payload: ProjectsChangedPayload{ProjectID: projectID, Action: "checked_out"}})
	s.hub.wakeProjectSyncLoop()
	b, err := json.Marshal(resp)
	if err != nil {
		return node.Result{OK: false, Error: err.Error()}
	}
	return node.Result{OK: true, Output: string(b)}
}

// CallMeshProjectRPC invokes a project RPC action on a remote QUIC Mesh peer.
func CallMeshProjectRPC(ctx context.Context, n *mesh.Node, peer mesh.PeerID, action string, args any, timeout time.Duration) (*node.Result, error) {
	if n == nil {
		return nil, errors.New("mesh node unavailable")
	}
	if peer.IsZero() {
		return nil, errors.New("mesh peer id is required")
	}
	if timeout <= 0 {
		timeout = defaultMeshProjectRPCTimeout
	}
	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(callCtx, timeout)
	defer cancel()
	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("marshal %s args: %w", action, err)
		}
		rawArgs = b
	}
	stream, err := n.OpenStream(callCtx, peer, mesh.StreamProjectRPC)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	if dl, ok := callCtx.Deadline(); ok {
		if dc, ok := stream.(interface{ SetDeadline(time.Time) error }); ok {
			_ = dc.SetDeadline(dl)
		}
	}
	writeErr := writeMeshProjectRPCFrame(stream, MeshProjectRPCRequest{Action: action, Args: rawArgs})
	var res node.Result
	if err := readMeshProjectRPCFrame(stream, &res); err != nil {
		if writeErr != nil {
			return nil, writeErr
		}
		return nil, err
	}
	if writeErr != nil && res.OK {
		return nil, writeErr
	}
	return &res, nil
}
