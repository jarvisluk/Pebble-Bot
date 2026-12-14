package eventlog

import (
	"bot-hub/internal/mesh"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	// ErrGitPackUnauthorized indicates the peer is not authorized to stream Git snapshots.
	ErrGitPackUnauthorized = errors.New("git snapshot stream unauthorized")
	// ErrGitPackInvalidPolicy indicates the authorizer returned an invalid or unsafe GitPackPolicy.
	ErrGitPackInvalidPolicy = errors.New("invalid git snapshot policy")
	// ErrGitPackPathEscape indicates a requested repository or subpath escapes AllowedRoot.
	ErrGitPackPathEscape = errors.New("git snapshot path escapes allowed workspace root")
)

// GitPackAuthReq identifies an incoming StreamGitPack snapshot request from an
// already mTLS-authenticated mesh peer.
type GitPackAuthReq struct {
	Workspace  string `cbor:"1,keyasint,omitempty"`
	Subpath    string `cbor:"2,keyasint,omitempty"`
	BaseCommit string `cbor:"3,keyasint,omitempty"`
	Message    string `cbor:"4,keyasint,omitempty"`
}

// GitPackPolicy pins the authorized filesystem root and Git repository directory
// for a remote peer requesting an anonymous Git snapshot over StreamGitPack.
type GitPackPolicy struct {
	// AllowedRoot is the mandatory directory root that constrains all Git operations.
	AllowedRoot string
	// RepoDir is the target repository directory (defaults to AllowedRoot; must reside inside AllowedRoot).
	RepoDir string
}

// GitPackAuthorizer authorizes an mTLS-authenticated peer and returns its pinned GitPackPolicy.
type GitPackAuthorizer func(peer mesh.PeerID, req GitPackAuthReq) (GitPackPolicy, error)

type gitPackStreamResponse struct {
	OK       bool        `cbor:"1,keyasint"`
	Code     string      `cbor:"2,keyasint,omitempty"`
	Error    string      `cbor:"3,keyasint,omitempty"`
	Snapshot GitSnapshot `cbor:"4,keyasint,omitempty"`
}

// MeshSyncOption configures a MeshSync instance.
type MeshSyncOption func(*MeshSync)

// WithGitPackAuthorizer enables workspace-authorized StreamGitPack serving on the mesh node.
func WithGitPackAuthorizer(fn GitPackAuthorizer) MeshSyncOption {
	return func(m *MeshSync) {
		m.gitAuth = fn
	}
}

// WithSyncErrorHandler registers an optional callback for inbound stream sync errors.
func WithSyncErrorHandler(fn func(kind mesh.StreamKind, peer mesh.PeerID, err error)) MeshSyncOption {
	return func(m *MeshSync) {
		m.onErr = fn
	}
}

func WithEventSyncHook(fn func(peer mesh.PeerID, stats ReconcileStats)) MeshSyncOption {
	return func(m *MeshSync) {
		m.onEventSync = fn
	}
}

type MeshSync struct {
	node        *mesh.Node
	log         *Log
	mu          sync.RWMutex
	gitAuth     GitPackAuthorizer
	onErr       func(kind mesh.StreamKind, peer mesh.PeerID, err error)
	onEventSync func(peer mesh.PeerID, stats ReconcileStats)
	closed      bool
}

// NewMeshSync binds log and optional Git snapshot streaming onto node, registering
// StreamEventSync, StreamBlobCAS, and StreamGitPack handlers immediately.
func NewMeshSync(node *mesh.Node, log *Log, opts ...MeshSyncOption) (*MeshSync, error) {
	if node == nil {
		return nil, errors.New("mesh node is required")
	}
	m := &MeshSync{
		node: node,
		log:  log,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if log != nil {
		node.HandleStream(mesh.StreamEventSync, m.handleEventSyncStream)
		node.HandleStream(mesh.StreamBlobCAS, m.handleBlobCASStream)
	}
	if m.gitAuth != nil {
		node.HandleStream(mesh.StreamGitPack, m.handleGitPackStream)
	}
	return m, nil
}

// SetGitPackAuthorizer updates the StreamGitPack authorizer and mounts or unmounts
// the StreamGitPack handler accordingly.
func (m *MeshSync) SetGitPackAuthorizer(fn GitPackAuthorizer) {
	if m == nil {
		return
	}
	m.mu.Lock()
	closed := m.closed
	m.gitAuth = fn
	m.mu.Unlock()
	if closed || m.node == nil {
		return
	}
	if fn != nil {
		m.node.HandleStream(mesh.StreamGitPack, m.handleGitPackStream)
	} else {
		m.node.HandleStream(mesh.StreamGitPack, nil)
	}
}

// Close detaches stream handlers mounted by this MeshSync instance from the mesh node.
func (m *MeshSync) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	hadGit := m.gitAuth != nil
	m.gitAuth = nil
	m.mu.Unlock()

	if m.node != nil {
		if m.log != nil {
			m.node.HandleStream(mesh.StreamEventSync, nil)
			m.node.HandleStream(mesh.StreamBlobCAS, nil)
		}
		if hadGit {
			m.node.HandleStream(mesh.StreamGitPack, nil)
		}
	}
}

func (m *MeshSync) reportErr(kind mesh.StreamKind, peer mesh.PeerID, err error) {
	if err == nil {
		return
	}
	m.mu.RLock()
	fn := m.onErr
	m.mu.RUnlock()
	if fn != nil {
		fn(kind, peer, err)
	}
}

func (m *MeshSync) reportEventSync(peer mesh.PeerID, stats ReconcileStats) {
	if stats.Received <= 0 {
		return
	}
	m.mu.RLock()
	fn := m.onEventSync
	m.mu.RUnlock()
	if fn != nil {
		fn(peer, stats)
	}
}

func (m *MeshSync) handleEventSyncStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if m.log == nil {
		return
	}
	stats, err := m.log.Reconcile(ctx, stream, [32]byte(peer))
	m.reportErr(mesh.StreamEventSync, peer, err)
	if err == nil {
		m.reportEventSync(peer, stats)
	}
}

func (m *MeshSync) handleBlobCASStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if m.log == nil {
		return
	}
	err := m.log.ServeBlobStream(ctx, stream)
	m.reportErr(mesh.StreamBlobCAS, peer, err)
}

func (m *MeshSync) handleGitPackStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if err := m.serveGitPackStream(ctx, peer, stream); err != nil {
		m.reportErr(mesh.StreamGitPack, peer, err)
	}
}

func isWithinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

func validateGitPackTarget(ctx context.Context, policy GitPackPolicy, subpath string) (string, error) {
	rootRaw := strings.TrimSpace(policy.AllowedRoot)
	if rootRaw == "" {
		return "", fmt.Errorf("%w: AllowedRoot is required", ErrGitPackInvalidPolicy)
	}
	absRoot, err := filepath.Abs(rootRaw)
	if err != nil {
		return "", fmt.Errorf("%w: resolve AllowedRoot: %v", ErrGitPackInvalidPolicy, err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("%w: AllowedRoot unavailable: %v", ErrGitPackInvalidPolicy, err)
	}
	rootInfo, err := os.Stat(realRoot)
	if err != nil || !rootInfo.IsDir() {
		return "", fmt.Errorf("%w: AllowedRoot must be an existing directory", ErrGitPackInvalidPolicy)
	}

	repoRaw := strings.TrimSpace(policy.RepoDir)
	if repoRaw == "" {
		repoRaw = realRoot
	} else if !filepath.IsAbs(repoRaw) {
		repoRaw = filepath.Join(realRoot, repoRaw)
	}
	absRepo, err := filepath.Abs(repoRaw)
	if err != nil {
		return "", fmt.Errorf("%w: resolve RepoDir: %v", ErrGitPackInvalidPolicy, err)
	}
	realRepo, err := filepath.EvalSymlinks(absRepo)
	if err != nil {
		return "", fmt.Errorf("%w: RepoDir unavailable: %v", ErrGitPackInvalidPolicy, err)
	}
	repoInfo, err := os.Stat(realRepo)
	if err != nil || !repoInfo.IsDir() {
		return "", fmt.Errorf("%w: RepoDir must be an existing directory", ErrGitPackInvalidPolicy)
	}
	if !isWithinDir(realRoot, realRepo) {
		return "", fmt.Errorf("%w: RepoDir escapes AllowedRoot", ErrGitPackPathEscape)
	}

	targetDir := realRepo
	sub := strings.TrimSpace(subpath)
	if sub != "" {
		if strings.ContainsRune(sub, 0) || filepath.IsAbs(sub) || strings.HasPrefix(sub, "/") || strings.HasPrefix(sub, `\`) {
			return "", fmt.Errorf("%w: subpath must be relative", ErrGitPackPathEscape)
		}
		cleanSub := filepath.Clean(filepath.FromSlash(sub))
		if cleanSub == ".." || strings.HasPrefix(cleanSub, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("%w: subpath traversal rejected", ErrGitPackPathEscape)
		}
		cand := filepath.Join(realRepo, cleanSub)
		realCand, err := filepath.EvalSymlinks(cand)
		if err != nil {
			return "", fmt.Errorf("%w: subpath unavailable: %v", ErrGitPackPathEscape, err)
		}
		candInfo, err := os.Stat(realCand)
		if err != nil || !candInfo.IsDir() {
			return "", fmt.Errorf("%w: subpath must be an existing directory", ErrGitPackPathEscape)
		}
		if !isWithinDir(realRoot, realCand) || !isWithinDir(realRepo, realCand) {
			return "", fmt.Errorf("%w: subpath symlink escapes AllowedRoot", ErrGitPackPathEscape)
		}
		targetDir = realCand
	}

	topLevel, err := resolveGitTopLevel(ctx, targetDir)
	if err != nil {
		return "", err
	}
	realTop, err := filepath.EvalSymlinks(topLevel)
	if err != nil {
		return "", fmt.Errorf("resolve git repository root symlink: %w", err)
	}
	// Critical boundary: prevent a subdirectory inside AllowedRoot from snapshotting
	// an enclosing Git repository rooted outside AllowedRoot.
	if !isWithinDir(realRoot, realTop) {
		return "", fmt.Errorf("%w: git repository root escapes AllowedRoot", ErrGitPackPathEscape)
	}
	return realTop, nil
}

func (m *MeshSync) serveGitPackStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) error {
	if stream == nil {
		return errors.New("git pack stream is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	stopWatch := watchContextDeadline(ctx, stream)
	defer stopWatch()

	var req GitPackAuthReq
	if err := readFramedCBOR(stream, &req); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("read git pack request: %w", err)
	}

	m.mu.RLock()
	authFn := m.gitAuth
	m.mu.RUnlock()
	if authFn == nil {
		_ = writeFramedCBOR(stream, gitPackStreamResponse{
			OK:    false,
			Code:  "git_pack_unauthorized",
			Error: ErrGitPackUnauthorized.Error(),
		})
		return ErrGitPackUnauthorized
	}

	policy, err := authFn(peer, req)
	if err != nil {
		_ = writeFramedCBOR(stream, gitPackStreamResponse{
			OK:    false,
			Code:  "git_pack_unauthorized",
			Error: err.Error(),
		})
		return fmt.Errorf("%w: %v", ErrGitPackUnauthorized, err)
	}

	repoRoot, err := validateGitPackTarget(ctx, policy, req.Subpath)
	if err != nil {
		code := "git_pack_invalid_policy"
		if errors.Is(err, ErrGitPackPathEscape) {
			code = "git_pack_path_escape"
		}
		_ = writeFramedCBOR(stream, gitPackStreamResponse{
			OK:    false,
			Code:  code,
			Error: err.Error(),
		})
		return err
	}

	baseCommit := strings.TrimSpace(req.BaseCommit)
	if baseCommit != "" {
		if !isValidGitSHA(baseCommit) {
			err := fmt.Errorf("%w: base commit %q", ErrInvalidGitSHA, baseCommit)
			_ = writeFramedCBOR(stream, gitPackStreamResponse{
				OK:    false,
				Code:  "invalid_git_sha",
				Error: err.Error(),
			})
			return err
		}
		if _, err := runGit(ctx, repoRoot, nil, nil, "rev-parse", "--verify", baseCommit+"^{commit}"); err != nil {
			_ = writeFramedCBOR(stream, gitPackStreamResponse{
				OK:    false,
				Code:  "base_commit_not_found",
				Error: err.Error(),
			})
			return err
		}
	}

	snap, err := CreateGitSnapshot(ctx, repoRoot, req.Message)
	if err != nil {
		_ = writeFramedCBOR(stream, gitPackStreamResponse{
			OK:    false,
			Code:  "git_snapshot_failed",
			Error: err.Error(),
		})
		return err
	}

	if err := writeFramedCBOR(stream, gitPackStreamResponse{
		OK:       true,
		Snapshot: snap,
	}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("write git pack response header: %w", err)
	}

	if err := ExportGitPack(ctx, repoRoot, snap.CommitSHA, baseCommit, stream); err != nil {
		return err
	}
	if cw, ok := stream.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	return nil
}

// SyncEventLog opens a QUIC StreamEventSync stream to peer and performs bidirectional
// Negentropy set reconciliation with the local Log.
func (m *MeshSync) SyncEventLog(ctx context.Context, peer mesh.PeerID) (ReconcileStats, error) {
	if m == nil || m.node == nil {
		return ReconcileStats{}, errors.New("mesh node is required")
	}
	if m.log == nil {
		return ReconcileStats{}, ErrLogClosed
	}
	stream, err := m.node.OpenStream(ctx, peer, mesh.StreamEventSync)
	if err != nil {
		return ReconcileStats{}, fmt.Errorf("open event sync stream: %w", err)
	}
	defer func() { _ = stream.Close() }()
	stats, err := m.log.Reconcile(ctx, stream, [32]byte(peer))
	if err == nil {
		m.reportEventSync(peer, stats)
	}
	return stats, err
}

// FetchBlob opens a QUIC StreamBlobCAS stream to peer, fetches hash, verifies
// its BLAKE2b-256 digest before persisting it locally, and returns the BlobRef.
func (m *MeshSync) FetchBlob(ctx context.Context, peer mesh.PeerID, hash [32]byte) (BlobRef, error) {
	if m == nil || m.node == nil {
		return BlobRef{}, errors.New("mesh node is required")
	}
	if m.log == nil {
		return BlobRef{}, ErrLogClosed
	}
	stream, err := m.node.OpenStream(ctx, peer, mesh.StreamBlobCAS)
	if err != nil {
		return BlobRef{}, fmt.Errorf("open blob cas stream: %w", err)
	}
	defer func() { _ = stream.Close() }()
	return m.log.FetchBlobStream(ctx, stream, hash)
}

type watchedStreamReadCloser struct {
	io.ReadWriteCloser
	stopWatch func()
	once      sync.Once
}

func (w *watchedStreamReadCloser) Close() error {
	var err error
	w.once.Do(func() {
		if w.stopWatch != nil {
			w.stopWatch()
		}
		err = w.ReadWriteCloser.Close()
	})
	return err
}

// FetchGitSnapshotPack requests an anonymous workspace Git snapshot from peer over
// QUIC StreamGitPack and returns the snapshot metadata plus a ReadCloser yielding
// the self-describing PBLG pack stream (consumable by RestoreGitPackToWorktree or RestoreGitPackToDir).
func (m *MeshSync) FetchGitSnapshotPack(ctx context.Context, peer mesh.PeerID, req GitPackAuthReq) (GitSnapshot, io.ReadCloser, error) {
	if m == nil || m.node == nil {
		return GitSnapshot{}, nil, errors.New("mesh node is required")
	}
	stream, err := m.node.OpenStream(ctx, peer, mesh.StreamGitPack)
	if err != nil {
		return GitSnapshot{}, nil, fmt.Errorf("open git pack stream: %w", err)
	}
	stopWatch := watchContextDeadline(ctx, stream)

	if err := writeFramedCBOR(stream, req); err != nil {
		stopWatch()
		_ = stream.Close()
		if ctx.Err() != nil {
			return GitSnapshot{}, nil, ctx.Err()
		}
		return GitSnapshot{}, nil, fmt.Errorf("write git pack request: %w", err)
	}

	var resp gitPackStreamResponse
	if err := readFramedCBOR(stream, &resp); err != nil {
		stopWatch()
		_ = stream.Close()
		if ctx.Err() != nil {
			return GitSnapshot{}, nil, ctx.Err()
		}
		return GitSnapshot{}, nil, fmt.Errorf("read git pack response: %w", err)
	}
	if !resp.OK {
		stopWatch()
		_ = stream.Close()
		switch resp.Code {
		case "git_pack_unauthorized":
			return GitSnapshot{}, nil, fmt.Errorf("%w: %s", ErrGitPackUnauthorized, resp.Error)
		case "git_pack_path_escape":
			return GitSnapshot{}, nil, fmt.Errorf("%w: %s", ErrGitPackPathEscape, resp.Error)
		case "git_pack_invalid_policy":
			return GitSnapshot{}, nil, fmt.Errorf("%w: %s", ErrGitPackInvalidPolicy, resp.Error)
		default:
			if resp.Error == "" {
				return GitSnapshot{}, nil, errors.New("remote git snapshot failed")
			}
			return GitSnapshot{}, nil, fmt.Errorf("remote git snapshot failed (%s): %s", resp.Code, resp.Error)
		}
	}

	return resp.Snapshot, &watchedStreamReadCloser{
		ReadWriteCloser: stream,
		stopWatch:       stopWatch,
	}, nil
}

// FetchGitSnapshotToWorktree streams a remote anonymous Git snapshot over QUIC
// StreamGitPack and materializes it in an isolated detached worktree on localRepoDir
// without modifying localRepoDir's HEAD or index.
func (m *MeshSync) FetchGitSnapshotToWorktree(ctx context.Context, peer mesh.PeerID, req GitPackAuthReq, localRepoDir, worktreeDir string) (GitSnapshot, error) {
	_, rc, err := m.FetchGitSnapshotPack(ctx, peer, req)
	if err != nil {
		return GitSnapshot{}, err
	}
	defer func() { _ = rc.Close() }()
	return RestoreGitPackToWorktree(ctx, localRepoDir, rc, worktreeDir)
}

// FetchGitSnapshotToDir streams a remote anonymous Git snapshot over QUIC StreamGitPack
// and unpacks + checks it out (detached HEAD) into targetDir.
func (m *MeshSync) FetchGitSnapshotToDir(ctx context.Context, peer mesh.PeerID, req GitPackAuthReq, targetDir string) (GitSnapshot, error) {
	_, rc, err := m.FetchGitSnapshotPack(ctx, peer, req)
	if err != nil {
		return GitSnapshot{}, err
	}
	defer func() { _ = rc.Close() }()
	return RestoreGitPackToDir(ctx, rc, targetDir)
}
