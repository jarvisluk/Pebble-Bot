package runnerd

import (
	"bot-hub/internal/harness"
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxBufferedEventsPerRun, completedRunRetentionTTL, upgradeDrainGraceTTL, runnerTextBatchDelay, runnerTextBatchBytes, runnerSteerDeliverTimeout = 16384, 2 * time.Hour, 5 * time.Minute, 16 * time.Millisecond, 512, 3500 * time.Millisecond

type ServerOptions struct {
	StateDir, Version, Commit, BinaryPath string
	Registry                              *harness.Registry
}
type pendingQuestion struct {
	reqID  string
	req    harness.QuestionRequest
	respCh chan questionReply
}
type questionReply struct {
	resp harness.QuestionResponse
	err  error
}
type pendingPermission struct {
	reqID  string
	req    harness.PermissionRequest
	respCh chan permissionReply
}
type permissionReply struct {
	resp harness.PermissionResponse
	err  error
}
type managedRun struct {
	runID, ownerKind, ownerID, harnessKind, startedAt string
	mu                                                sync.Mutex
	status                                            string
	finished                                          bool
	finishedAt                                        string
	finishedAtTime                                    time.Time
	doneCh                                            chan struct{}
	baseSeq, lastSeq                                  int64
	events                                            []Frame
	eventHead, eventCount                             int
	notify                                            chan struct{}
	subEpoch                                          uint64
	subReplaced                                       chan struct{}
	cancel                                            context.CancelCauseFunc
	cancelReason                                      string
	pauseGroup                                        *harness.TurnTimeoutPauseGroup
	pauseStack                                        []func()
	steerCh                                           chan harness.SteerRequest
	pendingQ                                          *pendingQuestion
	pendingP                                          *pendingPermission
}

func (r *managedRun) pauseTurnTimeout() {
	if r == nil {
		return
	}
	r.mu.Lock()
	g := r.pauseGroup
	finished := r.finished
	r.mu.Unlock()
	if g == nil || finished {
		return
	}
	resume := g.Pause()
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		resume()
		return
	}
	r.pauseStack = append(r.pauseStack, resume)
	r.mu.Unlock()
}

func (r *managedRun) resumeTurnTimeout() {
	if r == nil {
		return
	}
	r.mu.Lock()
	n := len(r.pauseStack)
	if n == 0 {
		r.mu.Unlock()
		return
	}
	resume := r.pauseStack[n-1]
	r.pauseStack = r.pauseStack[:n-1]
	r.mu.Unlock()
	resume()
}

func (r *managedRun) releaseAllTurnTimeoutPauses() {
	if r == nil {
		return
	}
	r.mu.Lock()
	stack := r.pauseStack
	r.pauseStack = nil
	r.mu.Unlock()
	for i := len(stack) - 1; i >= 0; i-- {
		stack[i]()
	}
}

func (r *managedRun) signal() {
	select {
	case r.notify <- struct{}{}:
	default:
	}
}
func (r *managedRun) appendEventLocked(f Frame) int64 {
	r.lastSeq++
	f.Seq, f.RunID = r.lastSeq, r.runID
	if r.eventCount == 0 {
		r.baseSeq = f.Seq
		r.eventHead = 0
		if len(r.events) == 0 {
			r.events = append(r.events, f)
		} else {
			r.events[0] = f
		}
		r.eventCount = 1
		return f.Seq
	}
	if len(r.events) < maxBufferedEventsPerRun {
		r.events = append(r.events, f)
		r.eventCount++
		return f.Seq
	}
	// Ring buffer is full: overwrite the oldest entry in O(1) without shifting.
	r.events[r.eventHead] = f
	r.eventHead++
	if r.eventHead == maxBufferedEventsPerRun {
		r.eventHead = 0
	}
	r.baseSeq++
	return f.Seq
}
func (r *managedRun) sliceEventsAfterLocked(cursor int64) []Frame {
	return r.sliceEventsAfterIntoLocked(cursor, nil)
}
func (r *managedRun) sliceEventsAfterIntoLocked(cursor int64, dst []Frame) []Frame {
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

type runChunkBatcher struct {
	run         *managedRun
	mu          sync.Mutex
	kind        string
	buf         strings.Builder
	timer       *time.Timer
	timerActive bool
}

func newRunChunkBatcher(run *managedRun) *runChunkBatcher { return &runChunkBatcher{run: run} }
func (b *runChunkBatcher) append(kind, chunk string) {
	if chunk == "" {
		return
	}
	b.mu.Lock()
	if b.kind != "" && b.kind != kind && b.buf.Len() > 0 {
		b.flushLocked()
	}
	b.kind = kind
	b.buf.WriteString(chunk)
	if b.buf.Len() >= runnerTextBatchBytes {
		b.flushLocked()
	} else if !b.timerActive {
		if b.timer == nil {
			b.timer = time.AfterFunc(runnerTextBatchDelay, b.Flush)
		} else {
			b.timer.Reset(runnerTextBatchDelay)
		}
		b.timerActive = true
	}
	b.mu.Unlock()
}
func (b *runChunkBatcher) Flush() {
	b.mu.Lock()
	b.flushLocked()
	b.mu.Unlock()
}
func (b *runChunkBatcher) flushLocked() {
	if b.timerActive {
		b.timer.Stop()
		b.timerActive = false
	}
	if b.buf.Len() == 0 {
		return
	}
	kind, text := b.kind, b.buf.String()
	b.buf.Reset()
	b.kind = ""
	b.run.mu.Lock()
	b.run.appendEventLocked(Frame{Kind: kind, Text: text})
	b.run.mu.Unlock()
	b.run.signal()
}
func (r *managedRun) summary() RunSummary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RunSummary{RunID: r.runID, OwnerKind: r.ownerKind, OwnerID: r.ownerID, HarnessKind: r.harnessKind, Status: r.status, LastSeq: r.lastSeq, HasPendingPrompt: r.pendingQ != nil || r.pendingP != nil, StartedAt: r.startedAt, FinishedAt: r.finishedAt}
}

type Server struct {
	stateDir, version, commit, binaryPath string
	registry                              *harness.Registry
	network, address, token               string
	meta                                  Meta
	ln                                    net.Listener
	instanceLockMu                        sync.Mutex
	instanceLock                          *runnerInstanceLock
	serving                               atomic.Bool
	mu                                    sync.Mutex
	closed, drainingForUpgrade            bool
	runs                                  map[string]*managedRun
	stopCh                                chan struct{}
	stopOnce                              sync.Once
	wg                                    sync.WaitGroup
}

func generateToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func MetaPath(stateDir string) string { return filepath.Join(stateDir, "runner.meta.json") }
func ReadMeta(stateDir string) (Meta, error) {
	raw, err := os.ReadFile(MetaPath(stateDir))
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	if err := json.Unmarshal(raw, &m); err != nil {
		return Meta{}, err
	}
	return m, nil
}
func writeMetaAtomic(stateDir string, m Meta) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(stateDir, ".runner-meta-*.tmp")
	if err != nil {
		return err
	}
	tmpPath, ok := tmp.Name(), false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, MetaPath(stateDir)); err != nil {
		return err
	}
	ok = true
	return nil
}
func NewServer(opts ServerOptions) (*Server, error) {
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		return nil, errors.New("runnerd stateDir is required")
	}
	if opts.Registry == nil {
		return nil, errors.New("runnerd harness registry is required")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	instLock, err := acquireRunnerInstanceLock(stateDir)
	if err != nil {
		return nil, err
	}
	tok, err := generateToken()
	if err != nil {
		instLock.Close()
		return nil, err
	}
	netKind, addr := resolveSocketAddress(stateDir)
	if netKind == "unix" {
		_ = os.Remove(addr)
	}
	ln, err := net.Listen(netKind, addr)
	if err != nil {
		instLock.Close()
		return nil, fmt.Errorf("listen runnerd %s %s: %w", netKind, addr, err)
	}
	actualAddr := ln.Addr().String()
	if netKind == "unix" {
		actualAddr = addr
		_ = os.Chmod(addr, 0o600)
	}
	binPath := strings.TrimSpace(opts.BinaryPath)
	if binPath == "" {
		binPath, _ = os.Executable()
	}
	meta := Meta{PID: os.Getpid(), Version: strings.TrimSpace(opts.Version), Commit: strings.TrimSpace(opts.Commit), BinaryPath: binPath, Network: netKind, Address: actualAddr, Token: tok, ProtocolVersion: ProtocolVersion, StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := writeMetaAtomic(stateDir, meta); err != nil {
		if _ = ln.Close(); netKind == "unix" {
			_ = os.Remove(actualAddr)
		}
		instLock.Close()
		return nil, err
	}
	s := &Server{stateDir: stateDir, version: meta.Version, commit: meta.Commit, binaryPath: meta.BinaryPath, registry: opts.Registry, network: netKind, address: actualAddr, token: tok, meta: meta, ln: ln, instanceLock: instLock, runs: make(map[string]*managedRun), stopCh: make(chan struct{})}
	return s, nil
}
func (s *Server) Meta() Meta { return s.meta }
func (s *Server) Serve(ctx context.Context) error {
	s.serving.Store(true)
	defer s.cleanupOwnedFiles()
	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.stopCh:
		}
	}()
	s.wg.Add(1)
	go s.reapLoop()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.stopCh:
				s.wg.Wait()
				return nil
			default:
				if errors.Is(err, net.ErrClosed) {
					s.wg.Wait()
					return nil
				}
				continue
			}
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handleConn(c)
		}(conn)
	}
}
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		cancels := make([]context.CancelCauseFunc, 0, len(s.runs))
		for _, r := range s.runs {
			r.mu.Lock()
			if !r.finished && r.cancel != nil {
				cancels = append(cancels, r.cancel)
			}
			r.mu.Unlock()
		}
		s.mu.Unlock()
		close(s.stopCh)
		_ = s.ln.Close()
		for _, fn := range cancels {
			fn(errors.New("runner daemon shutting down"))
		}
		if !s.serving.Load() {
			s.cleanupOwnedFiles()
		}
	})
}
func (s *Server) cleanupOwnedFiles() {
	if cur, err := ReadMeta(s.stateDir); err == nil && cur.PID == s.meta.PID && cur.Token == s.meta.Token {
		if _ = os.Remove(MetaPath(s.stateDir)); s.network == "unix" && cur.Address == s.address {
			_ = os.Remove(s.address)
		}
	}
	s.releaseInstanceLock()
}
func (s *Server) releaseInstanceLock() {
	if s == nil {
		return
	}
	s.instanceLockMu.Lock()
	lock := s.instanceLock
	s.instanceLock = nil
	s.instanceLockMu.Unlock()
	if lock != nil {
		lock.Close()
	}
}
func (s *Server) reapLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.pruneExpiredRuns()
			s.maybeTriggerUpgradeExit()
		}
	}
}
func (s *Server) pruneExpiredRuns() {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	ttl := completedRunRetentionTTL
	if s.drainingForUpgrade {
		ttl = upgradeDrainGraceTTL
	}
	for id, r := range s.runs {
		r.mu.Lock()
		fin, finAt, finTime := r.finished, r.finishedAt, r.finishedAtTime
		r.mu.Unlock()
		if !fin || (finTime.IsZero() && finAt == "") {
			continue
		}
		if finTime.IsZero() {
			var err error
			finTime, err = time.Parse(time.RFC3339Nano, finAt)
			if err != nil {
				continue
			}
		}
		if now.Sub(finTime) >= ttl {
			delete(s.runs, id)
		}
	}
}
func (s *Server) countsLocked() (active int, buffered int) {
	for _, r := range s.runs {
		r.mu.Lock()
		if r.finished {
			buffered++
		} else {
			active++
		}
		r.mu.Unlock()
	}
	return active, buffered
}
func (s *Server) maybeTriggerUpgradeExit() {
	s.mu.Lock()
	if !s.drainingForUpgrade || s.closed {
		s.mu.Unlock()
		return
	}
	active, buffered := s.countsLocked()
	s.mu.Unlock()
	if active == 0 && buffered == 0 {
		go func() {
			time.Sleep(150 * time.Millisecond)
			s.mu.Lock()
			if s.closed || !s.drainingForUpgrade {
				s.mu.Unlock()
				return
			}
			a, b := s.countsLocked()
			s.mu.Unlock()
			if a == 0 && b == 0 {
				log.Printf("[runnerd] upgrade drain complete (0 active runs); exiting for upgrade")
				s.Close()
			}
		}()
	}
}
func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	br, fw := newFrameReader(conn), newFrameWriter(conn)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	hello, err := readFrame(br)
	if err != nil {
		return
	}
	if hello.Kind != FrameHello || subtle.ConstantTimeCompare([]byte(hello.Token), []byte(s.token)) != 1 {
		_ = fw.Write(Frame{Kind: FrameErr, Error: "unauthorized"})
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	req, err := readFrame(br)
	if err != nil {
		return
	}
	switch req.Kind {
	case FramePing:
		s.mu.Lock()
		active, buffered := s.countsLocked()
		draining := s.drainingForUpgrade
		s.mu.Unlock()
		_ = fw.Write(Frame{Kind: FramePong, Ping: &PingResult{PID: os.Getpid(), Version: s.version, Commit: s.commit, BinaryPath: s.binaryPath, ProtocolVersion: ProtocolVersion, ActiveRuns: active, BufferedRuns: buffered, DrainingForUpgrade: draining}})
	case FrameListRuns:
		s.mu.Lock()
		out := make([]RunSummary, 0, len(s.runs))
		for _, r := range s.runs {
			out = append(out, r.summary())
		}
		s.mu.Unlock()
		_ = fw.Write(Frame{Kind: FrameRuns, Runs: out})
	case FrameStartRun:
		if req.Start == nil || strings.TrimSpace(req.Start.RunID) == "" {
			_ = fw.Write(Frame{Kind: FrameErr, Error: "start request and runId are required"})
			return
		}
		run, startErr := s.getOrStartRun(*req.Start)
		if startErr != nil {
			_ = fw.Write(Frame{Kind: FrameErr, Error: startErr.Error()})
			return
		}
		s.streamRun(br, fw, run, req.Start.AfterSeq)
	case FrameAttachRun:
		runID := strings.TrimSpace(req.RunID)
		s.mu.Lock()
		run, ok := s.runs[runID]
		s.mu.Unlock()
		if !ok {
			_ = fw.Write(Frame{Kind: FrameErr, ErrorCode: "run_not_found", Error: ErrRunNotFound.Error()})
			return
		}
		s.streamRun(br, fw, run, req.AfterSeq)
	case FrameSteerRun:
		if err := s.steerRun(strings.TrimSpace(req.RunID), req.Prompt, req.Attachments); err != nil {
			_ = fw.Write(Frame{Kind: FrameErr, Error: err.Error()})
			return
		}
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameCancelRun:
		s.cancelRun(strings.TrimSpace(req.RunID), strings.TrimSpace(req.Reason))
		_ = fw.Write(Frame{Kind: FrameOK})
	case FramePauseTimeout:
		s.pauseRunTimeout(strings.TrimSpace(req.RunID))
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameResumeTimeout:
		s.resumeRunTimeout(strings.TrimSpace(req.RunID))
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameExtendTimeout:
		s.extendRunTimeout(strings.TrimSpace(req.RunID), time.Duration(req.ExtendSec)*time.Second)
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameAckRun:
		s.ackRun(strings.TrimSpace(req.RunID))
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameReloadHarness:
		if s.registry != nil && strings.TrimSpace(req.HarnessKind) != "" {
			if rn, err := s.registry.Get(strings.TrimSpace(req.HarnessKind)); err == nil {
				if rel, ok := rn.(harness.Reloader); ok {
					rel.Reload()
				}
			}
		}
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameCleanupSession:
		if s.registry != nil && strings.TrimSpace(req.HarnessKind) != "" && strings.TrimSpace(req.SessionID) != "" {
			if rn, err := s.registry.Get(strings.TrimSpace(req.HarnessKind)); err == nil {
				if cl, ok := rn.(harness.SessionCleaner); ok {
					cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
					_ = cl.CleanupSession(cctx, strings.TrimSpace(req.SessionID))
					ccancel()
				}
			}
		}
		_ = fw.Write(Frame{Kind: FrameOK})
	case FrameRequestUpgradeDrain:
		s.mu.Lock()
		s.drainingForUpgrade = true
		active, buffered := s.countsLocked()
		s.mu.Unlock()
		_ = fw.Write(Frame{Kind: FramePong, Ping: &PingResult{PID: os.Getpid(), Version: s.version, Commit: s.commit, BinaryPath: s.binaryPath, ProtocolVersion: ProtocolVersion, ActiveRuns: active, BufferedRuns: buffered, DrainingForUpgrade: true}})
		s.maybeTriggerUpgradeExit()
	default:
		_ = fw.Write(Frame{Kind: FrameErr, Error: fmt.Sprintf("unknown runnerd command: %s", req.Kind)})
	}
}
func (s *Server) getOrStartRun(req StartRunRequest) (*managedRun, error) {
	runID := strings.TrimSpace(req.RunID)
	s.mu.Lock()
	if existing, ok := s.runs[runID]; ok {
		s.mu.Unlock()
		return existing, nil
	}
	harnessKind := strings.TrimSpace(req.HarnessKind)
	if harnessKind == "" {
		harnessKind = strings.TrimSpace(req.Options.Bot.Harness)
	}
	runner, err := s.registry.Get(harnessKind)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	run := &managedRun{runID: runID, ownerKind: req.OwnerKind, ownerID: req.OwnerID, harnessKind: harnessKind, startedAt: time.Now().UTC().Format(time.RFC3339Nano), status: RunStatusRunning, doneCh: make(chan struct{}), notify: make(chan struct{}, 1)}
	if req.Options.AllowSteer {
		run.steerCh = make(chan harness.SteerRequest, 8)
	}
	s.runs[runID] = run
	s.mu.Unlock()
	s.wg.Add(1)
	go s.executeManagedRun(run, runner, req.Options)
	return run, nil
}
func (s *Server) executeManagedRun(run *managedRun, runner harness.Harness, opts SerializableRunOptions) {
	defer s.wg.Done()
	baseCtx, cancelCause := context.WithCancelCause(context.Background())
	turnCtx, pauseGroup := harness.WithTurnTimeoutPauseGroup(baseCtx)
	var timeoutCancel context.CancelFunc
	if opts.TimeoutSec > 0 {
		turnCtx, timeoutCancel = harness.NewTurnTimeout(turnCtx, opts.TimeoutSec)
	}
	run.mu.Lock()
	run.cancel = cancelCause
	run.pauseGroup = pauseGroup
	run.mu.Unlock()
	defer func() {
		run.releaseAllTurnTimeoutPauses()
		if timeoutCancel != nil {
			timeoutCancel()
		}
		cancelCause(nil)
	}()
	chunkBatcher := newRunChunkBatcher(run)
	defer chunkBatcher.Flush()
	var onQuestion func(context.Context, harness.QuestionRequest) (harness.QuestionResponse, error)
	if opts.HasQuestion {
		onQuestion = func(qCtx context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error) {
			chunkBatcher.Flush()
			defer harness.PauseTurnTimeout(turnCtx)()
			reqID := strings.TrimSpace(req.ID)
			if reqID == "" {
				reqID = fmt.Sprintf("q-%d", time.Now().UnixNano())
				req.ID = reqID
			}
			pq := &pendingQuestion{reqID: reqID, req: req, respCh: make(chan questionReply, 1)}
			run.mu.Lock()
			run.pendingQ = pq
			run.mu.Unlock()
			run.signal()
			defer func() {
				run.mu.Lock()
				if run.pendingQ == pq {
					run.pendingQ = nil
				}
				run.mu.Unlock()
			}()
			select {
			case rep := <-pq.respCh:
				return rep.resp, rep.err
			case <-qCtx.Done():
				return harness.QuestionResponse{}, qCtx.Err()
			}
		}
	}
	var onPermission func(context.Context, harness.PermissionRequest) (harness.PermissionResponse, error)
	if opts.HasPermission {
		onPermission = func(pCtx context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error) {
			chunkBatcher.Flush()
			defer harness.PauseTurnTimeout(turnCtx)()
			reqID := strings.TrimSpace(req.ID)
			if reqID == "" {
				reqID = fmt.Sprintf("p-%d", time.Now().UnixNano())
				req.ID = reqID
			}
			pp := &pendingPermission{reqID: reqID, req: req, respCh: make(chan permissionReply, 1)}
			run.mu.Lock()
			run.pendingP = pp
			run.mu.Unlock()
			run.signal()
			defer func() {
				run.mu.Lock()
				if run.pendingP == pp {
					run.pendingP = nil
				}
				run.mu.Unlock()
			}()
			select {
			case rep := <-pp.respCh:
				return rep.resp, rep.err
			case <-pCtx.Done():
				return harness.PermissionResponse{}, pCtx.Err()
			}
		}
	}
	var steerCh <-chan harness.SteerRequest
	if run.steerCh != nil {
		steerCh = run.steerCh
	}
	hOpts := harness.RunOptions{
		Bot: opts.Bot, Prompt: opts.Prompt, Attachments: opts.Attachments, SessionID: opts.SessionID, Ephemeral: opts.Ephemeral, NoPool: opts.NoPool, ProbeMode: opts.ProbeMode, TextOnly: opts.TextOnly, SkipWorkspaceWrites: opts.SkipWorkspaceWrites, WorkspaceSandbox: opts.WorkspaceSandbox, ReadOnlyPaths: opts.ReadOnlyPaths, PermissionMode: opts.PermissionMode, PlatformInstructionsPath: opts.PlatformInstructionsPath, ConfigWorkspace: opts.ConfigWorkspace, SystemPromptAppend: opts.SystemPromptAppend, MCPCommand: opts.MCPCommand, MCPEnv: opts.MCPEnv, ExtraEnv: opts.ExtraEnv, ContextWindowTokens: opts.ContextWindowTokens, AutoCompactThresholdPct: opts.AutoCompactThresholdPct, SteerCh: steerCh,
		OnText: func(chunk string) {
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.append(FrameText, chunk)
		},
		OnTextBreak: func() {
			chunkBatcher.Flush()
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FrameTextBreak})
			run.mu.Unlock()
			run.signal()
		},
		OnThought: func(chunk string) {
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.append(FrameThought, chunk)
		},
		OnToolUse: func(toolName string) {
			if toolName == "" {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FrameToolUse, ToolName: toolName})
			run.mu.Unlock()
			run.signal()
		},
		OnToolState: func(openCount int, activeTool string) {
			harness.TouchTurnTimeout(turnCtx)
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FrameToolState, OpenTools: openCount, ToolName: activeTool})
			run.mu.Unlock()
			run.signal()
		},
		OnPlan: func(plan harness.PlanProgress) {
			harness.TouchTurnTimeout(turnCtx)
			chunkBatcher.Flush()
			cp := plan
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FramePlan, Plan: &cp})
			run.mu.Unlock()
			run.signal()
		},
		OnUsage: func(usedTokens, windowTokens int) {
			if usedTokens <= 0 {
				return
			}
			harness.TouchTurnTimeout(turnCtx)
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FrameUsage, ContextTokens: usedTokens, ContextWindowTokens: windowTokens})
			run.mu.Unlock()
			run.signal()
		},
		OnSteerConsumed: func() {
			chunkBatcher.Flush()
			run.mu.Lock()
			run.appendEventLocked(Frame{Kind: FrameSteerConsumed})
			run.mu.Unlock()
			run.signal()
		},
		OnQuestion: onQuestion, OnPermission: onPermission,
	}
	res, err := runner.RunTurn(turnCtx, hOpts)
	chunkBatcher.Flush()
	run.mu.Lock()
	nowFin := time.Now().UTC()
	run.finished = true
	run.finishedAtTime = nowFin
	if run.finishedAt = nowFin.Format(time.RFC3339Nano); run.doneCh != nil {
		close(run.doneCh)
	}
	if err != nil {
		run.status = RunStatusError
		canceled, reason := errors.Is(turnCtx.Err(), context.Canceled) || errors.Is(err, context.Canceled), run.cancelReason
		if reason == "" {
			if c := context.Cause(baseCtx); c != nil && !errors.Is(c, context.Canceled) {
				reason = c.Error()
			}
		}
		errCode := ""
		if errors.Is(err, harness.ErrSessionResumeUnavailable) {
			errCode = ErrorCodeSessionResumeUnavailable
		}
		run.appendEventLocked(Frame{Kind: FrameRunError, Error: err.Error(), ErrorCode: errCode, Result: res, Canceled: canceled, CancelReason: reason})
	} else {
		run.status = RunStatusDone
		run.appendEventLocked(Frame{Kind: FrameDone, Result: res})
	}
	run.mu.Unlock()
	run.releaseAllTurnTimeoutPauses()
	run.signal()
	s.maybeTriggerUpgradeExit()
}

func (s *Server) pauseRunTimeout(runID string) {
	if s == nil || runID == "" {
		return
	}
	s.mu.Lock()
	run := s.runs[runID]
	s.mu.Unlock()
	if run != nil {
		run.pauseTurnTimeout()
	}
}

func (s *Server) resumeRunTimeout(runID string) {
	if s == nil || runID == "" {
		return
	}
	s.mu.Lock()
	run := s.runs[runID]
	s.mu.Unlock()
	if run != nil {
		run.resumeTurnTimeout()
	}
}

func (s *Server) extendRunTimeout(runID string, extra time.Duration) {
	if s == nil || runID == "" || extra <= 0 {
		return
	}
	s.mu.Lock()
	run := s.runs[runID]
	s.mu.Unlock()
	if run == nil {
		return
	}
	run.mu.Lock()
	g := run.pauseGroup
	finished := run.finished
	run.mu.Unlock()
	if g != nil && !finished {
		g.Extend(extra)
	}
}
func (s *Server) streamRun(br *bufio.Reader, fw *frameWriter, run *managedRun, afterSeq int64) {
	run.mu.Lock()
	if run.subReplaced != nil {
		close(run.subReplaced)
	}
	replaced := make(chan struct{})
	run.subEpoch++
	myEpoch := run.subEpoch
	run.subReplaced = replaced
	run.mu.Unlock()
	defer func() {
		run.mu.Lock()
		if run.subEpoch == myEpoch && run.subReplaced == replaced {
			run.subReplaced = nil
		}
		run.mu.Unlock()
	}()
	var steerMu sync.Mutex
	var steerClosed bool
	var steerWG sync.WaitGroup
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			f, err := readFrame(br)
			if err != nil {
				return
			}
			switch f.Kind {
			case FrameQuestionResp:
				run.mu.Lock()
				pq := run.pendingQ
				run.mu.Unlock()
				if pq != nil && (f.ReqID == "" || f.ReqID == pq.reqID) {
					var rep questionReply
					if f.QuestionResp != nil {
						rep.resp = *f.QuestionResp
					}
					if f.Error != "" {
						rep.err = errors.New(f.Error)
					}
					select {
					case pq.respCh <- rep:
					default:
					}
				}
			case FramePermissionResp:
				run.mu.Lock()
				pp := run.pendingP
				run.mu.Unlock()
				if pp != nil && (f.ReqID == "" || f.ReqID == pp.reqID) {
					var rep permissionReply
					if f.PermissionResp != nil {
						rep.resp = *f.PermissionResp
					}
					if f.Error != "" {
						rep.err = errors.New(f.Error)
					}
					select {
					case pp.respCh <- rep:
					default:
					}
				}
			case FrameSteerRun:
				reqID, prompt, attachments := f.ReqID, f.Prompt, f.Attachments
				steerMu.Lock()
				if steerClosed {
					steerMu.Unlock()
					if reqID != "" {
						_ = fw.Write(Frame{Kind: FrameSteerResp, RunID: run.runID, ReqID: reqID, Error: harness.ErrSteerTurnInactive.Error()})
					}
					continue
				}
				steerWG.Add(1)
				steerMu.Unlock()
				go func() {
					defer steerWG.Done()
					if err := s.steerRun(run.runID, prompt, attachments); reqID != "" {
						resp := Frame{Kind: FrameSteerResp, RunID: run.runID, ReqID: reqID}
						if err != nil {
							resp.Error = err.Error()
						}
						_ = fw.Write(resp)
					}
				}()
			case FrameCancelRun:
				s.cancelRun(run.runID, strings.TrimSpace(f.Reason))
			}
		}
	}()
	cursor, sentQID, sentPID := afterSeq, "", ""
	var batchBuf []Frame
	for {
		run.mu.Lock()
		batchBuf = run.sliceEventsAfterIntoLocked(cursor, batchBuf)
		batch := batchBuf
		var qFrame *Frame
		if run.pendingQ != nil && run.pendingQ.reqID != sentQID {
			reqCopy := run.pendingQ.req
			qFrame, sentQID = &Frame{Kind: FrameQuestionReq, RunID: run.runID, ReqID: run.pendingQ.reqID, QuestionReq: &reqCopy}, run.pendingQ.reqID
		} else if run.pendingQ == nil {
			sentQID = ""
		}
		var pFrame *Frame
		if run.pendingP != nil && run.pendingP.reqID != sentPID {
			reqCopy := run.pendingP.req
			pFrame, sentPID = &Frame{Kind: FramePermissionReq, RunID: run.runID, ReqID: run.pendingP.reqID, PermissionReq: &reqCopy}, run.pendingP.reqID
		} else if run.pendingP == nil {
			sentPID = ""
		}
		finished, lastSeq := run.finished, run.lastSeq
		run.mu.Unlock()
		out := batch
		if qFrame != nil {
			out = append(out, *qFrame)
		}
		if pFrame != nil {
			out = append(out, *pFrame)
		}
		if finished && (len(batch) > 0 && batch[len(batch)-1].Seq >= lastSeq || cursor >= lastSeq) {
			steerMu.Lock()
			steerClosed = true
			steerMu.Unlock()
			steerWG.Wait()
		}
		if len(out) > 0 {
			if err := fw.WriteBatch(out); err != nil {
				return
			}
			if len(batch) > 0 {
				cursor = batch[len(batch)-1].Seq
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
		case <-s.stopCh:
			return
		}
	}
}
func (s *Server) steerRun(runID, prompt string, attachments []harness.Attachment) error {
	s.mu.Lock()
	run, ok := s.runs[runID]
	s.mu.Unlock()
	if !ok {
		return ErrRunNotFound
	}
	run.mu.Lock()
	finished, ch, doneCh := run.finished, run.steerCh, run.doneCh
	run.mu.Unlock()
	if finished {
		return harness.ErrSteerTurnInactive
	}
	if ch == nil {
		return harness.ErrSteerNotSupported
	}
	resCh := make(chan error, 1)
	req := harness.SteerRequest{Prompt: prompt, Attachments: attachments, ResultCh: resCh}
	select {
	case ch <- req:
	case <-doneCh:
		return harness.ErrSteerTurnInactive
	case <-time.After(2 * time.Second):
		return harness.ErrSteerTurnInactive
	}
	select {
	case err := <-resCh:
		return err
	default:
	}
	select {
	case err := <-resCh:
		return err
	case <-doneCh:
		select {
		case err := <-resCh:
			return err
		default:
			return harness.ErrSteerTurnInactive
		}
	case <-time.After(runnerSteerDeliverTimeout):
		return errors.New("timed out waiting for steer delivery")
	}
}
func (s *Server) cancelRun(runID, reason string) {
	s.mu.Lock()
	run, ok := s.runs[runID]
	s.mu.Unlock()
	if !ok {
		return
	}
	run.mu.Lock()
	if reason != "" && run.cancelReason == "" {
		run.cancelReason = reason
	}
	cancel := run.cancel
	run.mu.Unlock()
	if cancel != nil {
		if reason != "" {
			cancel(errors.New(reason))
		} else {
			cancel(context.Canceled)
		}
	}
}
func (s *Server) ackRun(runID string) {
	s.mu.Lock()
	if run, ok := s.runs[runID]; ok {
		run.mu.Lock()
		fin := run.finished
		run.mu.Unlock()
		if fin {
			delete(s.runs, runID)
		}
	}
	s.mu.Unlock()
	s.maybeTriggerUpgradeExit()
}

var _ = io.EOF
