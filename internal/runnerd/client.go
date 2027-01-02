package runnerd

import (
	"bot-hub/internal/harness"
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const runnerMetaCacheTTL = 3 * time.Second

type ClientOptions struct {
	StateDir, ConfigPath, BinaryPath, Version, Commit string
	AutoSpawn                                         bool
	MetaOverride                                      *Meta
}
type RunCallbacks struct {
	OnSeq        func(seq int64)
	OnText       func(chunk string)
	OnTextBreak  func()
	OnThought       func(chunk string)
	OnToolUse       func(toolName string)
	OnToolState     func(openCount int, activeTool string)
	OnPlan          func(plan harness.PlanProgress)
	OnUsage         func(usedTokens, windowTokens int)
	OnSteerConsumed func()
	OnQuestion      func(ctx context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error)
	OnPermission func(ctx context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error)
	SteerCh      <-chan harness.SteerRequest
}
type Client struct {
	stateDir, configPath, binaryPath, version, commit string
	autoSpawn                                         bool
	metaOverride                                      *Meta
	mu                                                sync.Mutex
	lastMeta                                          *Meta
	lastVerifiedAt                                    time.Time
	steerReqSeq                                       atomic.Uint64
}

func NewClient(opts ClientOptions) *Client {
	binPath := strings.TrimSpace(opts.BinaryPath)
	if binPath == "" {
		binPath, _ = os.Executable()
	}
	var override *Meta
	if opts.MetaOverride != nil {
		cp := *opts.MetaOverride
		override = &cp
	}
	return &Client{stateDir: strings.TrimSpace(opts.StateDir), configPath: strings.TrimSpace(opts.ConfigPath), binaryPath: binPath, version: strings.TrimSpace(opts.Version), commit: strings.TrimSpace(opts.Commit), autoSpawn: opts.AutoSpawn, metaOverride: override}
}
func resolveDaemonWorkDir(stateDir, configPath string) string {
	var candidates []string
	if cp := strings.TrimSpace(configPath); cp != "" {
		if cfgDir := filepath.Dir(filepath.Clean(cp)); strings.EqualFold(filepath.Base(cfgDir), "config") {
			candidates = append(candidates, filepath.Dir(cfgDir))
		}
	}
	if sd := strings.TrimSpace(stateDir); sd != "" {
		cleanSD := filepath.Clean(sd)
		if strings.EqualFold(filepath.Base(cleanSD), "state") {
			candidates = append(candidates, filepath.Dir(cleanSD))
		}
		candidates = append(candidates, cleanSD)
	}
	for _, cand := range candidates {
		clean := filepath.Clean(cand)
		if clean == "" || filepath.Dir(clean) == clean {
			continue
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			return clean
		}
	}
	return ""
}
func (c *Client) StateDir() string {
	if c == nil {
		return ""
	}
	return c.stateDir
}
func (c *Client) cachedMeta(requireFresh bool) (Meta, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastMeta == nil {
		return Meta{}, false
	}
	if requireFresh && time.Since(c.lastVerifiedAt) > runnerMetaCacheTTL {
		return Meta{}, false
	}
	if c.lastMeta.PID > 0 && !isProcessAlive(c.lastMeta.PID) {
		c.lastMeta, c.lastVerifiedAt = nil, time.Time{}
		return Meta{}, false
	}
	return *c.lastMeta, true
}
func (c *Client) cacheMeta(m Meta) {
	c.mu.Lock()
	cp := m
	c.lastMeta, c.lastVerifiedAt = &cp, time.Now()
	c.mu.Unlock()
}
func (c *Client) clearCachedMeta() {
	c.mu.Lock()
	c.lastMeta, c.lastVerifiedAt = nil, time.Time{}
	c.mu.Unlock()
}
func (c *Client) dialMeta(ctx context.Context, m Meta) (net.Conn, *bufio.Reader, *frameWriter, error) {
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, m.Network, m.Address)
	if err != nil {
		return nil, nil, nil, err
	}
	br, fw := newFrameReader(conn), newFrameWriter(conn)
	if err := fw.Write(Frame{Kind: FrameHello, Token: m.Token, Protocol: ProtocolVersion}); err != nil {
		_ = conn.Close()
		return nil, nil, nil, err
	}
	return conn, br, fw, nil
}
func (c *Client) dialFast(ctx context.Context) (net.Conn, *bufio.Reader, *frameWriter, bool, error) {
	if m, ok := c.cachedMeta(false); ok {
		if conn, br, fw, err := c.dialMeta(ctx, m); err == nil {
			return conn, br, fw, true, nil
		}
		c.clearCachedMeta()
	}
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil, nil, nil, false, nil
	}
	c.cacheMeta(m)
	conn, br, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, nil, nil, true, err
	}
	return conn, br, fw, true, nil
}
func (c *Client) pingMeta(ctx context.Context, m Meta) (*PingResult, error) {
	conn, br, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	}
	if err := fw.Write(Frame{Kind: FramePing}); err != nil {
		return nil, err
	}
	resp, err := readFrame(br)
	if err != nil {
		return nil, err
	}
	if resp.Kind == FrameErr {
		return nil, errors.New(resp.Error)
	}
	if resp.Kind != FramePong || resp.Ping == nil {
		return nil, fmt.Errorf("unexpected runnerd ping response: %s", resp.Kind)
	}
	return resp.Ping, nil
}
func (c *Client) requestUpgradeDrainMeta(ctx context.Context, m Meta) (*PingResult, error) {
	conn, br, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameRequestUpgradeDrain, Version: c.version, Commit: c.commit, BinaryPath: c.binaryPath}); err != nil {
		return nil, err
	}
	resp, err := readFrame(br)
	if err != nil {
		return nil, err
	}
	if resp.Kind == FrameErr {
		msg := strings.TrimSpace(resp.Error)
		if msg == "" {
			msg = "runnerd rejected upgrade drain request"
		}
		if resp.ErrorCode != "" {
			return nil, fmt.Errorf("runnerd upgrade drain error (%s): %s", resp.ErrorCode, msg)
		}
		return nil, fmt.Errorf("runnerd upgrade drain error: %s", msg)
	}
	if resp.Kind != FramePong || resp.Ping == nil {
		return nil, fmt.Errorf("unexpected runnerd upgrade drain response: %s", resp.Kind)
	}
	return resp.Ping, nil
}
func (c *Client) needsUpgrade(p *PingResult) bool {
	if p == nil || !c.autoSpawn {
		return false
	}
	if c.version != "" && p.Version != "" && p.Version != c.version {
		return true
	}
	return c.commit != "" && p.Commit != "" && p.Commit != c.commit
}
func (c *Client) tryExisting(ctx context.Context) (Meta, *PingResult, bool) {
	if c.metaOverride != nil {
		p, err := c.pingMeta(ctx, *c.metaOverride)
		if err != nil {
			return Meta{}, nil, false
		}
		return *c.metaOverride, p, true
	}
	if c.stateDir == "" {
		return Meta{}, nil, false
	}
	m, err := ReadMeta(c.stateDir)
	if err != nil || m.Address == "" || m.Token == "" {
		return Meta{}, nil, false
	}
	if m.PID > 0 && !isProcessAlive(m.PID) {
		return Meta{}, nil, false
	}
	p, err := c.pingMeta(ctx, m)
	if err != nil {
		return Meta{}, nil, false
	}
	return m, p, true
}
func (c *Client) ProbeExisting(ctx context.Context) (Meta, *PingResult, bool) {
	if c == nil {
		return Meta{}, nil, false
	}
	m, p, ok := c.tryExisting(ctx)
	if !ok {
		return Meta{}, nil, false
	}
	if c.needsUpgrade(p) && !p.DrainingForUpgrade {
		if updated, err := c.requestUpgradeDrainMeta(ctx, m); err == nil && updated != nil {
			p = updated
		}
	}
	c.cacheMeta(m)
	return m, p, true
}
func acquireSpawnLock(stateDir string) (func(), bool) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, false
	}
	lockPath := filepath.Join(stateDir, "runner.spawn.lock")
	for attempt := 0; attempt < 2; attempt++ {
		if f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, true
		}
		if info, serr := os.Stat(lockPath); serr == nil && time.Since(info.ModTime()) > 15*time.Second {
			_ = os.Remove(lockPath)
			continue
		}
		return nil, false
	}
	return nil, false
}
func (c *Client) EnsureReady(ctx context.Context) (Meta, error) {
	if c == nil {
		return Meta{}, errors.New("runnerd client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if m, ok := c.cachedMeta(true); ok {
		return m, nil
	}
	if m, p, ok := c.tryExisting(ctx); ok {
		if c.needsUpgrade(p) {
			if updated, err := c.requestUpgradeDrainMeta(ctx, m); err == nil && updated != nil {
				p = updated
			}
			if p.ActiveRuns == 0 && p.BufferedRuns == 0 {
				deadline := time.Now().Add(2 * time.Second)
				exited := false
				for time.Now().Before(deadline) {
					if _, _, stillAlive := c.tryExisting(ctx); !stillAlive {
						exited = true
						break
					}
					select {
					case <-ctx.Done():
						return Meta{}, ctx.Err()
					case <-time.After(60 * time.Millisecond):
					}
				}
				if !exited && m.PID > 0 && isProcessAlive(m.PID) {
					terminateProcessGraceful(m.PID)
					termDeadline := time.Now().Add(1 * time.Second)
					for time.Now().Before(termDeadline) {
						if !isProcessAlive(m.PID) {
							break
						}
						select {
						case <-ctx.Done():
							return Meta{}, ctx.Err()
						case <-time.After(40 * time.Millisecond):
						}
					}
				}
			} else {
				c.cacheMeta(m)
				return m, nil
			}
		} else {
			c.cacheMeta(m)
			return m, nil
		}
	}
	if !c.autoSpawn {
		return Meta{}, errors.New("runner daemon is not running")
	}
	if c.stateDir == "" || c.binaryPath == "" {
		return Meta{}, errors.New("runner daemon cannot be spawned without stateDir and binaryPath")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, _, ok := c.tryExisting(ctx); ok {
		cp := m
		c.lastMeta, c.lastVerifiedAt = &cp, time.Now()
		return m, nil
	}
	if release, locked := acquireSpawnLock(c.stateDir); locked {
		defer release()
		if m, _, ok := c.tryExisting(ctx); ok {
			cp := m
			c.lastMeta, c.lastVerifiedAt = &cp, time.Now()
			return m, nil
		}
		if err := spawnDetachedDaemon(c.binaryPath, c.stateDir, c.configPath); err != nil {
			return Meta{}, fmt.Errorf("spawn runner daemon: %w", err)
		}
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if m, _, ok := c.tryExisting(ctx); ok {
			cp := m
			c.lastMeta, c.lastVerifiedAt = &cp, time.Now()
			return m, nil
		}
		select {
		case <-ctx.Done():
			return Meta{}, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return Meta{}, errors.New("timed out waiting for runner daemon to start")
}
func (c *Client) ListRuns(ctx context.Context) ([]RunSummary, error) {
	if c == nil {
		return nil, nil
	}
	m, _, ok := c.ProbeExisting(ctx)
	if !ok {
		return nil, nil
	}
	conn, br, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := fw.Write(Frame{Kind: FrameListRuns}); err != nil {
		return nil, err
	}
	resp, err := readFrame(br)
	if err != nil {
		return nil, err
	}
	if resp.Kind == FrameErr {
		return nil, errors.New(resp.Error)
	}
	return resp.Runs, nil
}
func (c *Client) AckRun(ctx context.Context, runID string) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameAckRun, RunID: strings.TrimSpace(runID)}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) CancelRun(ctx context.Context, runID, reason string) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameCancelRun, RunID: strings.TrimSpace(runID), Reason: reason}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) PauseRunTimeout(ctx context.Context, runID string) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FramePauseTimeout, RunID: strings.TrimSpace(runID)}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) ResumeRunTimeout(ctx context.Context, runID string) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameResumeTimeout, RunID: strings.TrimSpace(runID)}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) ExtendRunTimeout(ctx context.Context, runID string, extra time.Duration) error {
	if c == nil || strings.TrimSpace(runID) == "" || extra <= 0 {
		return nil
	}
	extendSec := int(extra / time.Second)
	if extendSec < 1 {
		extendSec = 1
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameExtendTimeout, RunID: strings.TrimSpace(runID), ExtendSec: extendSec}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) SteerRun(ctx context.Context, runID, prompt string, attachments []harness.Attachment) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return harness.ErrSteerTurnInactive
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok {
		return harness.ErrSteerTurnInactive
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if err := fw.Write(Frame{Kind: FrameSteerRun, RunID: strings.TrimSpace(runID), Prompt: prompt, Attachments: attachments}); err != nil {
		return err
	}
	resp, err := readFrame(br)
	if err != nil {
		return err
	}
	if resp.Kind == FrameErr {
		return errors.New(resp.Error)
	}
	return nil
}
func (c *Client) ReloadHarness(ctx context.Context, kind string) error {
	if c == nil || strings.TrimSpace(kind) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameReloadHarness, HarnessKind: strings.TrimSpace(kind)}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) CleanupSession(ctx context.Context, kind, sessionID string) error {
	if c == nil || strings.TrimSpace(kind) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok || err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := fw.Write(Frame{Kind: FrameCleanupSession, HarnessKind: strings.TrimSpace(kind), SessionID: strings.TrimSpace(sessionID)}); err != nil {
		return err
	}
	_, err = readFrame(br)
	return err
}
func (c *Client) StartRun(ctx context.Context, detachCh <-chan struct{}, req StartRunRequest, cbs RunCallbacks) (*harness.TurnResult, error) {
	m, err := c.EnsureReady(ctx)
	if err != nil {
		return nil, err
	}
	conn, br, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		c.clearCachedMeta()
		if m, err = c.EnsureReady(ctx); err != nil {
			return nil, err
		}
		if conn, br, fw, err = c.dialMeta(ctx, m); err != nil {
			return nil, err
		}
	}
	defer conn.Close()
	reqCopy := req
	if err := fw.Write(Frame{Kind: FrameStartRun, Start: &reqCopy}); err != nil {
		return nil, err
	}
	return c.consumeRunStream(ctx, detachCh, conn, br, fw, req.RunID, cbs)
}
func (c *Client) AttachRun(ctx context.Context, detachCh <-chan struct{}, runID string, afterSeq int64, cbs RunCallbacks) (*harness.TurnResult, error) {
	conn, br, fw, ok, err := c.dialFast(ctx)
	if !ok {
		return nil, ErrRunNotFound
	}
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := fw.Write(Frame{Kind: FrameAttachRun, RunID: strings.TrimSpace(runID), AfterSeq: afterSeq}); err != nil {
		return nil, err
	}
	return c.consumeRunStream(ctx, detachCh, conn, br, fw, runID, cbs)
}
func isChannelClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
func (c *Client) consumeRunStream(ctx context.Context, detachCh <-chan struct{}, conn net.Conn, br *bufio.Reader, fw *frameWriter, runID string, cbs RunCallbacks) (*harness.TurnResult, error) {
	streamDone := make(chan struct{})
	defer close(streamDone)
	promptCtx, cancelPrompts := context.WithCancel(context.Background())
	defer cancelPrompts()
	var detachedMu sync.Mutex
	var detached bool
	var pendingSteerMu sync.Mutex
	var pendingSteers = make(map[string]chan error)
	defer func() {
		pendingSteerMu.Lock()
		for id, ch := range pendingSteers {
			select {
			case ch <- harness.ErrSteerTurnInactive:
			default:
			}
			delete(pendingSteers, id)
		}
		pendingSteerMu.Unlock()
	}()
	markDetached := func() {
		detachedMu.Lock()
		detached = true
		detachedMu.Unlock()
	}
	wasDetached := func() bool {
		detachedMu.Lock()
		defer detachedMu.Unlock()
		return detached
	}
	go func() {
		select {
		case <-streamDone:
			return
		case <-detachCh:
			markDetached()
			cancelPrompts()
			_ = conn.Close()
		case <-ctx.Done():
			if isChannelClosed(detachCh) {
				markDetached()
				cancelPrompts()
				_ = conn.Close()
				return
			}
			cancelPrompts()
			reason := ""
			if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
				reason = cause.Error()
			}
			_ = fw.Write(Frame{Kind: FrameCancelRun, RunID: runID, Reason: reason})
			select {
			case <-streamDone:
				return
			case <-time.After(3 * time.Second):
				_ = conn.Close()
			}
		}
	}()
	if cbs.SteerCh != nil {
		go func() {
			for {
				select {
				case <-streamDone:
					return
				case req, ok := <-cbs.SteerCh:
					if !ok {
						return
					}
					reqID, respCh := fmt.Sprintf("steer-%d", c.steerReqSeq.Add(1)), make(chan error, 1)
					pendingSteerMu.Lock()
					pendingSteers[reqID] = respCh
					pendingSteerMu.Unlock()
					writeErr := fw.Write(Frame{Kind: FrameSteerRun, RunID: runID, ReqID: reqID, Prompt: req.Prompt, Attachments: req.Attachments})
					var err error
					if writeErr != nil {
						pendingSteerMu.Lock()
						delete(pendingSteers, reqID)
						pendingSteerMu.Unlock()
						err = writeErr
					} else {
						select {
						case err = <-respCh:
						case <-streamDone:
							select {
							case err = <-respCh:
							default:
								err = harness.ErrSteerTurnInactive
							}
						case <-time.After(4 * time.Second):
							pendingSteerMu.Lock()
							delete(pendingSteers, reqID)
							pendingSteerMu.Unlock()
							err = errors.New("timed out waiting for steer response")
						}
					}
					if req.ResultCh != nil {
						select {
						case req.ResultCh <- err:
						default:
						}
					}
				}
			}
		}()
	}
	for {
		f, err := readFrame(br)
		if err != nil {
			if wasDetached() || isChannelClosed(detachCh) {
				return nil, ErrRunDetached
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("runner daemon stream interrupted: %w", err)
		}
		if f.Seq > 0 && cbs.OnSeq != nil {
			cbs.OnSeq(f.Seq)
		}
		switch f.Kind {
		case FrameSteerResp:
			if f.ReqID != "" {
				pendingSteerMu.Lock()
				ch := pendingSteers[f.ReqID]
				delete(pendingSteers, f.ReqID)
				pendingSteerMu.Unlock()
				if ch != nil {
					var sErr error
					zzSet(f.Error != "", &sErr, errors.New(f.Error))
					select {
					case ch <- sErr:
					default:
					}
				}
			}
		case FrameErr:
			if f.ErrorCode == "run_not_found" {
				return nil, ErrRunNotFound
			}
			return nil, errors.New(f.Error)
		case FrameText:
			if cbs.OnText != nil && f.Text != "" {
				cbs.OnText(f.Text)
			}
		case FrameTextBreak:
			if cbs.OnTextBreak != nil {
				cbs.OnTextBreak()
			}
		case FrameThought:
			if cbs.OnThought != nil && f.Text != "" {
				cbs.OnThought(f.Text)
			}
		case FrameToolUse:
			if cbs.OnToolUse != nil && f.ToolName != "" {
				cbs.OnToolUse(f.ToolName)
			}
		case FrameToolState:
			if cbs.OnToolState != nil {
				cbs.OnToolState(f.OpenTools, f.ToolName)
			}
		case FramePlan:
			if cbs.OnPlan != nil && f.Plan != nil {
				cbs.OnPlan(*f.Plan)
			}
		case FrameUsage:
			if cbs.OnUsage != nil && f.ContextTokens > 0 {
				cbs.OnUsage(f.ContextTokens, f.ContextWindowTokens)
			}
		case FrameSteerConsumed:
			if cbs.OnSteerConsumed != nil {
				cbs.OnSteerConsumed()
			}
		case FrameQuestionReq:
			if f.QuestionReq != nil {
				reqCopy, reqID := *f.QuestionReq, f.ReqID
				go func() {
					if cbs.OnQuestion == nil {
						_ = fw.Write(Frame{Kind: FrameQuestionResp, RunID: runID, ReqID: reqID, Error: "question handler unavailable"})
						return
					}
					resp, qErr := cbs.OnQuestion(promptCtx, reqCopy)
					if promptCtx.Err() != nil || wasDetached() || isChannelClosed(detachCh) {
						return
					}
					out := Frame{Kind: FrameQuestionResp, RunID: runID, ReqID: reqID, QuestionResp: &resp}
					if qErr != nil {
						out.Error = qErr.Error()
					}
					_ = fw.Write(out)
				}()
			}
		case FramePermissionReq:
			if f.PermissionReq != nil {
				reqCopy, reqID := *f.PermissionReq, f.ReqID
				go func() {
					if cbs.OnPermission == nil {
						_ = fw.Write(Frame{Kind: FramePermissionResp, RunID: runID, ReqID: reqID, Error: "permission handler unavailable"})
						return
					}
					resp, pErr := cbs.OnPermission(promptCtx, reqCopy)
					if promptCtx.Err() != nil || wasDetached() || isChannelClosed(detachCh) {
						return
					}
					out := Frame{Kind: FramePermissionResp, RunID: runID, ReqID: reqID, PermissionResp: &resp}
					if pErr != nil {
						out.Error = pErr.Error()
					}
					_ = fw.Write(out)
				}()
			}
		case FrameDone:
			return f.Result, nil
		case FrameRunError:
			if f.Canceled {
				if ctx.Err() != nil {
					return f.Result, ctx.Err()
				}
				return f.Result, fmt.Errorf("%w: %s", context.Canceled, f.Error)
			}
			msg := strings.TrimSpace(f.Error)
			msg = cmp.Or(msg, "runner turn failed")
			if f.ErrorCode == ErrorCodeSessionResumeUnavailable {
				return f.Result, fmt.Errorf("%w: %s", harness.ErrSessionResumeUnavailable, msg)
			}
			return f.Result, errors.New(msg)
		}
	}
}
