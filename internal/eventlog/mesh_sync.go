package eventlog

import (
	"context"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/mesh"
	"io"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	meshSyncSuppressedStallThreshold = 2
	meshSyncSuppressedBaseBackoff    = 5 * time.Second
	meshSyncSuppressedMaxBackoff     = 60 * time.Second
	meshSyncErrBaseBackoff           = 2 * time.Second
	meshSyncErrMaxBackoff            = 60 * time.Second
	meshSyncInboundMaxConcurrent     = 8
	meshSyncInboundMaxPerPeer        = 1
	meshSyncInboundSlotWaitGrace     = 250 * time.Millisecond
)

var (
	ErrGitPackUnauthorized  = errors.New("git snapshot stream unauthorized")
	ErrGitPackInvalidPolicy = errors.New("invalid git snapshot policy")
	ErrGitPackPathEscape    = errors.New("git snapshot path escapes allowed workspace root")
	ErrPeerUntrusted        = errors.New("mesh peer is not paired or trusted")
	ErrSyncBackedOff        = errors.New("event sync peer temporarily backed off")
	ErrInboundSyncBusy      = errors.New("inbound event sync concurrency limit reached")
)

type GitPackAuthReq struct {
	Workspace  string `cbor:"1,keyasint,omitempty"`
	Subpath    string `cbor:"2,keyasint,omitempty"`
	BaseCommit string `cbor:"3,keyasint,omitempty"`
	Message    string `cbor:"4,keyasint,omitempty"`
}
type GitPackPolicy struct {
	AllowedRoot, RepoDir string
}
type GitPackAuthorizer func(peer mesh.PeerID, req GitPackAuthReq) (GitPackPolicy, error)
type gitPackStreamResponse struct {
	OK       bool        `cbor:"1,keyasint"`
	Code     string      `cbor:"2,keyasint,omitempty"`
	Error    string      `cbor:"3,keyasint,omitempty"`
	Snapshot GitSnapshot `cbor:"4,keyasint,omitempty"`
}
type MeshSyncOption func(*MeshSync)

func WithGitPackAuthorizer(fn GitPackAuthorizer) MeshSyncOption {
	return func(m *MeshSync) { m.gitAuth = fn }
}
func WithPeerAuthorizer(fn func(mesh.PeerID) bool) MeshSyncOption {
	return func(m *MeshSync) { m.peerAuth = fn }
}
func WithSyncErrorHandler(fn func(kind mesh.StreamKind, peer mesh.PeerID, err error)) MeshSyncOption {
	return func(m *MeshSync) { m.onErr = fn }
}
func WithEventSyncHook(fn func(peer mesh.PeerID, stats ReconcileStats)) MeshSyncOption {
	return func(m *MeshSync) { m.onEventSync = fn }
}

type eventSyncFlight struct {
	done    chan struct{}
	waiters atomic.Int32
	stats   ReconcileStats
	err     error
}

type peerSuppressedStall struct {
	consecutiveStalls int
	backoffUntil      time.Time
	lastLocalGen      uint64
}

type peerErrBackoff struct {
	consecutiveErrs int
	backoffUntil    time.Time
}

type MeshSync struct {
	node             *mesh.Node
	log              *Log
	mu               sync.RWMutex
	gitAuth          GitPackAuthorizer
	peerAuth         func(mesh.PeerID) bool
	onErr            func(kind mesh.StreamKind, peer mesh.PeerID, err error)
	onEventSync      func(peer mesh.PeerID, stats ReconcileStats)
	closed           bool
	syncFlightsMu    sync.Mutex
	syncFlights      map[mesh.PeerID]*eventSyncFlight
	suppressedStalls map[mesh.PeerID]*peerSuppressedStall
	errBackoffs      map[mesh.PeerID]*peerErrBackoff
	inboundMu        sync.Mutex
	inboundActive    int
	inboundByPeer    map[mesh.PeerID]int
	inboundMax       int
	inboundPerPeer   int
	inboundWaitGrace time.Duration
	inboundReleased  chan struct{}
	nowFn            func() time.Time
}

func NewMeshSync(node *mesh.Node, log *Log, opts ...MeshSyncOption) (*MeshSync, error) {
	if node == nil {
		return nil, errors.New("mesh node is required")
	}
	m := &MeshSync{node: node, log: log}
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
	m.peerAuth = nil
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
func (m *MeshSync) isPeerAllowed(peer mesh.PeerID) bool {
	m.mu.RLock()
	fn := m.peerAuth
	m.mu.RUnlock()
	return fn == nil || fn(peer)
}
func (m *MeshSync) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *MeshSync) tryAcquireInboundSyncSlotLocked(peer mesh.PeerID) bool {
	maxTotal := m.inboundMax
	if maxTotal <= 0 {
		maxTotal = meshSyncInboundMaxConcurrent
	}
	maxPerPeer := m.inboundPerPeer
	if maxPerPeer <= 0 {
		maxPerPeer = meshSyncInboundMaxPerPeer
	}
	if m.inboundActive >= maxTotal {
		return false
	}
	if m.inboundByPeer == nil {
		m.inboundByPeer = make(map[mesh.PeerID]int, maxTotal)
	}
	if m.inboundByPeer[peer] >= maxPerPeer {
		return false
	}
	m.inboundActive++
	m.inboundByPeer[peer]++
	return true
}

func (m *MeshSync) acquireInboundSyncSlot(peer mesh.PeerID) bool {
	m.inboundMu.Lock()
	defer m.inboundMu.Unlock()
	return m.tryAcquireInboundSyncSlotLocked(peer)
}

// acquireInboundSyncSlotWithWait tries to acquire an inbound sync slot, waiting
// briefly for an in-flight teardown from a just-finished back-to-back sync to
// release its slot before rejecting with ErrInboundSyncBusy.
func (m *MeshSync) acquireInboundSyncSlotWithWait(ctx context.Context, peer mesh.PeerID) bool {
	m.inboundMu.Lock()
	if m.tryAcquireInboundSyncSlotLocked(peer) {
		m.inboundMu.Unlock()
		return true
	}
	grace := m.inboundWaitGrace
	if grace == 0 {
		grace = meshSyncInboundSlotWaitGrace
	}
	if grace < 0 {
		m.inboundMu.Unlock()
		return false
	}
	if m.inboundReleased == nil {
		m.inboundReleased = make(chan struct{})
	}
	ch := m.inboundReleased
	m.inboundMu.Unlock()

	timer := time.NewTimer(grace)
	defer timer.Stop()
	for {
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
		m.inboundMu.Lock()
		if m.tryAcquireInboundSyncSlotLocked(peer) {
			m.inboundMu.Unlock()
			return true
		}
		if m.inboundReleased == nil {
			m.inboundReleased = make(chan struct{})
		}
		ch = m.inboundReleased
		m.inboundMu.Unlock()
	}
}

func (m *MeshSync) releaseInboundSyncSlot(peer mesh.PeerID) {
	m.inboundMu.Lock()
	defer m.inboundMu.Unlock()
	if m.inboundActive > 0 {
		m.inboundActive--
	}
	if n := m.inboundByPeer[peer]; n <= 1 {
		delete(m.inboundByPeer, peer)
	} else {
		m.inboundByPeer[peer] = n - 1
	}
	if m.inboundReleased != nil {
		close(m.inboundReleased)
		m.inboundReleased = nil
	}
}

func (m *MeshSync) handleEventSyncStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if m.log == nil {
		return
	}
	if !m.isPeerAllowed(peer) {
		m.reportErr(mesh.StreamEventSync, peer, ErrPeerUntrusted)
		if stream != nil {
			_ = stream.Close()
		}
		return
	}
	if !m.acquireInboundSyncSlotWithWait(ctx, peer) {
		m.reportErr(mesh.StreamEventSync, peer, ErrInboundSyncBusy)
		if stream != nil {
			_ = stream.Close()
		}
		return
	}
	slotReleased := false
	releaseSlot := func() {
		if !slotReleased {
			slotReleased = true
			m.releaseInboundSyncSlot(peer)
		}
	}
	defer releaseSlot()
	stats, err := m.log.Reconcile(ctx, stream, [32]byte(peer))
	releaseSlot()
	m.reportErr(mesh.StreamEventSync, peer, err)
	if stats.Received > 0 {
		stats.Passive = true
		stats.Partial = err != nil
		m.reportEventSync(peer, stats)
	}
}
func (m *MeshSync) handleBlobCASStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	if m.log == nil {
		return
	}
	if !m.isPeerAllowed(peer) {
		m.reportErr(mesh.StreamBlobCAS, peer, ErrPeerUntrusted)
		if stream != nil {
			_ = stream.Close()
		}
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
	targetDir, sub := realRepo, strings.TrimSpace(subpath)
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
		if candInfo, err := os.Stat(realCand); err != nil || !candInfo.IsDir() {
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
		_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: "git_pack_unauthorized", Error: ErrGitPackUnauthorized.Error()})
		return ErrGitPackUnauthorized
	}
	policy, err := authFn(peer, req)
	if err != nil {
		_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: "git_pack_unauthorized", Error: err.Error()})
		return fmt.Errorf("%w: %v", ErrGitPackUnauthorized, err)
	}
	repoRoot, err := validateGitPackTarget(ctx, policy, req.Subpath)
	if err != nil {
		code := zzPick(errors.Is(err, ErrGitPackPathEscape), "git_pack_path_escape", "git_pack_invalid_policy")
		_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: code, Error: err.Error()})
		return err
	}
	baseCommit := strings.TrimSpace(req.BaseCommit)
	if baseCommit != "" {
		if !isValidGitSHA(baseCommit) {
			err := fmt.Errorf("%w: base commit %q", ErrInvalidGitSHA, baseCommit)
			_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: "invalid_git_sha", Error: err.Error()})
			return err
		}
		if _, err := runGit(ctx, repoRoot, nil, nil, "rev-parse", "--verify", baseCommit+"^{commit}"); err != nil {
			_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: "base_commit_not_found", Error: err.Error()})
			return err
		}
	}
	snap, err := CreateGitSnapshot(ctx, repoRoot, req.Message)
	if err != nil {
		_ = writeFramedCBOR(stream, gitPackStreamResponse{OK: false, Code: "git_snapshot_failed", Error: err.Error()})
		return err
	}
	if err := writeFramedCBOR(stream, gitPackStreamResponse{OK: true, Snapshot: snap}); err != nil {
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
func (m *MeshSync) checkSuppressedBackoffLocked(peer mesh.PeerID, now time.Time) bool {
	st := m.suppressedStalls[peer]
	if st == nil || st.backoffUntil.IsZero() || !now.Before(st.backoffUntil) {
		return false
	}
	// Never delay pushing newly written local events to the peer.
	if m.log != nil && m.log.LocalAppendGen() != st.lastLocalGen {
		return false
	}
	return true
}

func jitteredExpBackoff(base, maxDelay time.Duration, consecutive int) time.Duration {
	if consecutive < 1 {
		consecutive = 1
	}
	shift := consecutive - 1
	if shift > 6 {
		shift = 6
	}
	delay := base << shift
	if delay <= 0 || delay > maxDelay {
		delay = maxDelay
	}
	// Apply ±20% jitter so peers do not retry in lockstep.
	jitterSpan := delay / 5
	if jitterSpan > 0 {
		delta := time.Duration(rand.Int64N(int64(2*jitterSpan)+1)) - jitterSpan
		delay += delta
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	if delay < base/2 {
		delay = base / 2
	}
	return delay
}

func (m *MeshSync) checkErrBackoffLocked(peer mesh.PeerID, now time.Time) (bool, time.Duration) {
	st := m.errBackoffs[peer]
	if st == nil || st.backoffUntil.IsZero() || !now.Before(st.backoffUntil) {
		return false, 0
	}
	return true, st.backoffUntil.Sub(now)
}

func (m *MeshSync) recordSyncOutcome(peer mesh.PeerID, stats ReconcileStats, err error) {
	m.syncFlightsMu.Lock()
	defer m.syncFlightsMu.Unlock()
	now := m.now()
	if err != nil {
		if m.errBackoffs == nil {
			m.errBackoffs = make(map[mesh.PeerID]*peerErrBackoff, 4)
		}
		st := m.errBackoffs[peer]
		if st == nil {
			st = &peerErrBackoff{}
			m.errBackoffs[peer] = st
		}
		st.consecutiveErrs++
		delay := jitteredExpBackoff(meshSyncErrBaseBackoff, meshSyncErrMaxBackoff, st.consecutiveErrs)
		st.backoffUntil = now.Add(delay)
		log.Printf("[eventlog] mesh sync peer=%s failed #%d (%v); backing off %s",
			peer.String()[:min(12, len(peer.String()))], st.consecutiveErrs, err, delay.Round(time.Millisecond))
		return
	}
	delete(m.errBackoffs, peer)
	if stats.Suppressed > 0 && stats.Received == 0 && stats.Sent == 0 {
		if m.suppressedStalls == nil {
			m.suppressedStalls = make(map[mesh.PeerID]*peerSuppressedStall, 4)
		}
		st := m.suppressedStalls[peer]
		if st == nil {
			st = &peerSuppressedStall{}
			m.suppressedStalls[peer] = st
		}
		st.consecutiveStalls++
		if m.log != nil {
			st.lastLocalGen = m.log.LocalAppendGen()
		}
		if st.consecutiveStalls >= meshSyncSuppressedStallThreshold {
			shift := st.consecutiveStalls - meshSyncSuppressedStallThreshold
			if shift > 4 {
				shift = 4
			}
			delay := meshSyncSuppressedBaseBackoff << shift
			if delay > meshSyncSuppressedMaxBackoff {
				delay = meshSyncSuppressedMaxBackoff
			}
			st.backoffUntil = now.Add(delay)
			log.Printf("[eventlog] mesh sync peer=%s suppressed-only stall #%d (suppressed=%d); backing off %s",
				peer.String()[:min(12, len(peer.String()))], st.consecutiveStalls, stats.Suppressed, delay)
		}
		return
	}
	delete(m.suppressedStalls, peer)
}

func (m *MeshSync) SyncEventLog(ctx context.Context, peer mesh.PeerID) (ReconcileStats, error) {
	if m == nil || m.node == nil {
		return ReconcileStats{}, errors.New("mesh node is required")
	}
	if m.log == nil {
		return ReconcileStats{}, ErrLogClosed
	}
	for attempt := 0; attempt < 2; attempt++ {
		m.syncFlightsMu.Lock()
		if f, ok := m.syncFlights[peer]; ok {
			f.waiters.Add(1)
			m.syncFlightsMu.Unlock()
			select {
			case <-ctx.Done():
				return ReconcileStats{}, ctx.Err()
			case <-f.done:
			}
			if f.err != nil && errors.Is(f.err, context.Canceled) && ctx.Err() == nil {
				continue
			}
			if f.err != nil && errors.Is(f.err, context.DeadlineExceeded) && ctx.Err() == nil {
				m.syncFlightsMu.Lock()
				backed, _ := m.checkErrBackoffLocked(peer, m.now())
				m.syncFlightsMu.Unlock()
				if !backed {
					continue
				}
			}
			return f.stats, f.err
		}
		now := m.now()
		if backed, remaining := m.checkErrBackoffLocked(peer, now); backed {
			m.syncFlightsMu.Unlock()
			return ReconcileStats{}, fmt.Errorf("%w: retry in %s", ErrSyncBackedOff, remaining.Round(time.Millisecond))
		}
		if m.checkSuppressedBackoffLocked(peer, now) {
			m.syncFlightsMu.Unlock()
			return ReconcileStats{}, nil
		}
		if m.syncFlights == nil {
			m.syncFlights = make(map[mesh.PeerID]*eventSyncFlight, 4)
		}
		f := &eventSyncFlight{done: make(chan struct{})}
		m.syncFlights[peer] = f
		m.syncFlightsMu.Unlock()

		stats, err := m.syncEventLogOnce(ctx, peer)
		m.recordSyncOutcome(peer, stats, err)
		f.stats, f.err = stats, err
		m.syncFlightsMu.Lock()
		if m.syncFlights[peer] == f {
			delete(m.syncFlights, peer)
		}
		m.syncFlightsMu.Unlock()
		close(f.done)
		return stats, err
	}
	m.syncFlightsMu.Lock()
	backed, remaining := m.checkErrBackoffLocked(peer, m.now())
	m.syncFlightsMu.Unlock()
	if backed {
		return ReconcileStats{}, fmt.Errorf("%w: retry in %s", ErrSyncBackedOff, remaining.Round(time.Millisecond))
	}
	return m.syncEventLogOnce(ctx, peer)
}

func (m *MeshSync) syncEventLogOnce(ctx context.Context, peer mesh.PeerID) (ReconcileStats, error) {
	stream, err := m.node.OpenStream(ctx, peer, mesh.StreamEventSync)
	if err != nil {
		return ReconcileStats{}, fmt.Errorf("open event sync stream: %w", err)
	}
	defer func() { _ = stream.Close() }()
	stats, err := m.log.Reconcile(ctx, stream, [32]byte(peer))
	if err != nil {
		m.reportErr(mesh.StreamEventSync, peer, err)
	}
	if stats.Received > 0 {
		stats.Partial = err != nil
		m.reportEventSync(peer, stats)
	}
	return stats, err
}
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
		if _ = stream.Close(); ctx.Err() != nil {
			return GitSnapshot{}, nil, ctx.Err()
		}
		return GitSnapshot{}, nil, fmt.Errorf("write git pack request: %w", err)
	}
	var resp gitPackStreamResponse
	if err := readFramedCBOR(stream, &resp); err != nil {
		stopWatch()
		if _ = stream.Close(); ctx.Err() != nil {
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
	return resp.Snapshot, &watchedStreamReadCloser{ReadWriteCloser: stream, stopWatch: stopWatch}, nil
}
func (m *MeshSync) FetchGitSnapshotToWorktree(ctx context.Context, peer mesh.PeerID, req GitPackAuthReq, localRepoDir, worktreeDir string) (GitSnapshot, error) {
	_, rc, err := m.FetchGitSnapshotPack(ctx, peer, req)
	if err != nil {
		return GitSnapshot{}, err
	}
	defer func() { _ = rc.Close() }()
	return RestoreGitPackToWorktree(ctx, localRepoDir, rc, worktreeDir)
}
func (m *MeshSync) FetchGitSnapshotToDir(ctx context.Context, peer mesh.PeerID, req GitPackAuthReq, targetDir string) (GitSnapshot, error) {
	_, rc, err := m.FetchGitSnapshotPack(ctx, peer, req)
	if err != nil {
		return GitSnapshot{}, err
	}
	defer func() { _ = rc.Close() }()
	return RestoreGitPackToDir(ctx, rc, targetDir)
}
