package runnerd

import (
	"bot-hub/internal/harness"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ClientOptions struct {
	StateDir     string
	ConfigPath   string
	BinaryPath   string
	Version      string
	Commit       string
	AutoSpawn    bool
	MetaOverride *Meta
}

type RunCallbacks struct {
	OnSeq        func(seq int64)
	OnText       func(chunk string)
	OnTextBreak  func()
	OnThought    func(chunk string)
	OnToolUse    func(toolName string)
	OnPlan       func(plan harness.PlanProgress)
	OnQuestion   func(ctx context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error)
	OnPermission func(ctx context.Context, req harness.PermissionRequest) (harness.PermissionResponse, error)
	SteerCh      <-chan harness.SteerRequest
}

type Client struct {
	stateDir     string
	configPath   string
	binaryPath   string
	version      string
	commit       string
	autoSpawn    bool
	metaOverride *Meta

	mu       sync.Mutex
	lastMeta *Meta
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
	return &Client{
		stateDir:     strings.TrimSpace(opts.StateDir),
		configPath:   strings.TrimSpace(opts.ConfigPath),
		binaryPath:   binPath,
		version:      strings.TrimSpace(opts.Version),
		commit:       strings.TrimSpace(opts.Commit),
		autoSpawn:    opts.AutoSpawn,
		metaOverride: override,
	}
}

func (c *Client) StateDir() string {
	if c == nil {
		return ""
	}
	return c.stateDir
}

func (c *Client) dialMeta(ctx context.Context, m Meta) (net.Conn, *frameWriter, error) {
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, m.Network, m.Address)
	if err != nil {
		return nil, nil, err
	}
	fw := &frameWriter{w: conn}
	if err := fw.Write(Frame{Kind: FrameHello, Token: m.Token, Protocol: ProtocolVersion}); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, fw, nil
}

func (c *Client) pingMeta(ctx context.Context, m Meta) (*PingResult, error) {
	conn, fw, err := c.dialMeta(ctx, m)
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
	resp, err := readFrame(conn)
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
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{
		Kind:       FrameRequestUpgradeDrain,
		Version:    c.version,
		Commit:     c.commit,
		BinaryPath: c.binaryPath,
	}); err != nil {
		return nil, err
	}
	resp, err := readFrame(conn)
	if err != nil {
		return nil, err
	}
	if resp.Kind == FramePong && resp.Ping != nil {
		return resp.Ping, nil
	}
	return nil, nil
}

func (c *Client) needsUpgrade(p *PingResult) bool {
	if p == nil || !c.autoSpawn {
		return false
	}
	if c.version != "" && p.Version != "" && p.Version != c.version {
		return true
	}
	if c.commit != "" && p.Commit != "" && p.Commit != c.commit {
		return true
	}
	return false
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
	c.mu.Lock()
	cp := m
	c.lastMeta = &cp
	c.mu.Unlock()
	return m, p, true
}

func acquireSpawnLock(stateDir string) (func(), bool) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, false
	}
	lockPath := filepath.Join(stateDir, "runner.spawn.lock")
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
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
	if m, p, ok := c.tryExisting(ctx); ok {
		if c.needsUpgrade(p) {
			if updated, err := c.requestUpgradeDrainMeta(ctx, m); err == nil && updated != nil {
				p = updated
			}
			if p.ActiveRuns == 0 && p.BufferedRuns == 0 {
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if _, _, stillAlive := c.tryExisting(ctx); !stillAlive {
						break
					}
					select {
					case <-ctx.Done():
						return Meta{}, ctx.Err()
					case <-time.After(60 * time.Millisecond):
					}
				}
			} else {
				c.mu.Lock()
				cp := m
				c.lastMeta = &cp
				c.mu.Unlock()
				return m, nil
			}
		} else {
			c.mu.Lock()
			cp := m
			c.lastMeta = &cp
			c.mu.Unlock()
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
		c.lastMeta = &cp
		return m, nil
	}

	release, locked := acquireSpawnLock(c.stateDir)
	if locked {
		defer release()
		if m, _, ok := c.tryExisting(ctx); ok {
			cp := m
			c.lastMeta = &cp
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
			c.lastMeta = &cp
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
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := fw.Write(Frame{Kind: FrameListRuns}); err != nil {
		return nil, err
	}
	resp, err := readFrame(conn)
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
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameAckRun, RunID: strings.TrimSpace(runID)}); err != nil {
		return err
	}
	_, err = readFrame(conn)
	return err
}

func (c *Client) CancelRun(ctx context.Context, runID, reason string) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return nil
	}
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameCancelRun, RunID: strings.TrimSpace(runID), Reason: reason}); err != nil {
		return err
	}
	_, err = readFrame(conn)
	return err
}

func (c *Client) SteerRun(ctx context.Context, runID, prompt string, attachments []harness.Attachment) error {
	if c == nil || strings.TrimSpace(runID) == "" {
		return harness.ErrSteerTurnInactive
	}
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return harness.ErrSteerTurnInactive
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err := fw.Write(Frame{
		Kind:        FrameSteerRun,
		RunID:       strings.TrimSpace(runID),
		Prompt:      prompt,
		Attachments: attachments,
	}); err != nil {
		return err
	}
	resp, err := readFrame(conn)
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
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if err := fw.Write(Frame{Kind: FrameReloadHarness, HarnessKind: strings.TrimSpace(kind)}); err != nil {
		return err
	}
	_, err = readFrame(conn)
	return err
}

func (c *Client) CleanupSession(ctx context.Context, kind, sessionID string) error {
	if c == nil || strings.TrimSpace(kind) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := fw.Write(Frame{
		Kind:        FrameCleanupSession,
		HarnessKind: strings.TrimSpace(kind),
		SessionID:   strings.TrimSpace(sessionID),
	}); err != nil {
		return err
	}
	_, err = readFrame(conn)
	return err
}

func (c *Client) StartRun(ctx context.Context, detachCh <-chan struct{}, req StartRunRequest, cbs RunCallbacks) (*harness.TurnResult, error) {
	m, err := c.EnsureReady(ctx)
	if err != nil {
		return nil, err
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	reqCopy := req
	if err := fw.Write(Frame{Kind: FrameStartRun, Start: &reqCopy}); err != nil {
		return nil, err
	}
	return c.consumeRunStream(ctx, detachCh, conn, fw, req.RunID, cbs)
}

func (c *Client) AttachRun(ctx context.Context, detachCh <-chan struct{}, runID string, afterSeq int64, cbs RunCallbacks) (*harness.TurnResult, error) {
	m, _, ok := c.tryExisting(ctx)
	if !ok {
		return nil, ErrRunNotFound
	}
	conn, fw, err := c.dialMeta(ctx, m)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if err := fw.Write(Frame{Kind: FrameAttachRun, RunID: strings.TrimSpace(runID), AfterSeq: afterSeq}); err != nil {
		return nil, err
	}
	return c.consumeRunStream(ctx, detachCh, conn, fw, runID, cbs)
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

func (c *Client) consumeRunStream(ctx context.Context, detachCh <-chan struct{}, conn net.Conn, fw *frameWriter, runID string, cbs RunCallbacks) (*harness.TurnResult, error) {
	streamDone := make(chan struct{})
	defer close(streamDone)

	promptCtx, cancelPrompts := context.WithCancel(context.Background())
	defer cancelPrompts()

	var (
		detachedMu sync.Mutex
		detached   bool
	)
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
					err := c.SteerRun(promptCtx, runID, req.Prompt, req.Attachments)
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
		f, err := readFrame(conn)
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
		case FramePlan:
			if cbs.OnPlan != nil && f.Plan != nil {
				cbs.OnPlan(*f.Plan)
			}
		case FrameQuestionReq:
			if f.QuestionReq != nil {
				reqCopy := *f.QuestionReq
				reqID := f.ReqID
				go func() {
					if cbs.OnQuestion == nil {
						_ = fw.Write(Frame{Kind: FrameQuestionResp, RunID: runID, ReqID: reqID, Error: "question handler unavailable"})
						return
					}
					resp, qErr := cbs.OnQuestion(promptCtx, reqCopy)
					out := Frame{Kind: FrameQuestionResp, RunID: runID, ReqID: reqID, QuestionResp: &resp}
					if qErr != nil {
						out.Error = qErr.Error()
					}
					_ = fw.Write(out)
				}()
			}
		case FramePermissionReq:
			if f.PermissionReq != nil {
				reqCopy := *f.PermissionReq
				reqID := f.ReqID
				go func() {
					if cbs.OnPermission == nil {
						_ = fw.Write(Frame{Kind: FramePermissionResp, RunID: runID, ReqID: reqID, Error: "permission handler unavailable"})
						return
					}
					resp, pErr := cbs.OnPermission(promptCtx, reqCopy)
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
			if msg == "" {
				msg = "runner turn failed"
			}
			return f.Result, errors.New(msg)
		}
	}
}
