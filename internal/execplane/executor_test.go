package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (s *stubHarness) Kind() string                             { return s.kind }
func (s *stubHarness) Label() string                            { return s.kind }
func (s *stubHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s *stubHarness) Close()                                   {}
func (s *stubHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return s.fn(ctx, opts)
}

type fakeRemoteBridge struct {
	mu                                 sync.Mutex
	peers                              map[string]PeerCapability
	cbByTask                           map[string]RemoteTurnCallbacks
	startCalls, sendCalls, cancelCalls int
	lastCancelID                       string
	shellFn                            func(ctx context.Context, peerID string, req ShellRequest) (*ShellResult, error)
	onStart, onSend                    func(ctx context.Context, peerID string, req TurnRequest, emit func(RemoteTurnEvent))
}

func (f *fakeRemoteBridge) InspectPeer(_ context.Context, peerID string) (PeerCapability, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.peers[peerID]
	return p, ok
}
func (f *fakeRemoteBridge) StartTurn(ctx context.Context, peerID string, req TurnRequest, cb RemoteTurnCallbacks) error {
	f.mu.Lock()
	f.startCalls++
	tbIf(f.cbByTask == nil, func() { f.cbByTask = make(map[string]RemoteTurnCallbacks) })
	f.cbByTask[req.TaskID] = cb
	onStart := f.onStart
	f.mu.Unlock()
	if onStart != nil {
		go onStart(ctx, peerID, req, cb.OnEvent)
	}
	return nil
}
func (f *fakeRemoteBridge) SendTurn(ctx context.Context, peerID string, req TurnRequest) error {
	f.mu.Lock()
	f.sendCalls++
	cb, onSend := f.cbByTask[req.TaskID], f.onSend
	f.mu.Unlock()
	if onSend != nil {
		go onSend(ctx, peerID, req, cb.OnEvent)
	}
	return nil
}
func (f *fakeRemoteBridge) CancelTurn(_ context.Context, _, taskID string, _ int64, _ string) error {
	f.mu.Lock()
	f.cancelCalls++
	f.lastCancelID = taskID
	f.mu.Unlock()
	return nil
}
func (f *fakeRemoteBridge) RunShell(ctx context.Context, peerID string, req ShellRequest) (*ShellResult, error) {
	if f.shellFn != nil {
		return f.shellFn(ctx, peerID, req)
	}
	return &ShellResult{OK: true, ExitCode: 0, Output: "remote:" + req.Command}, nil
}
func TestLocalExecutorRunTurnCancelShellAndInspect(t *testing.T) {
	t.Parallel()
	started, reg := make(chan struct{}), harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "hang" {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			tbIf(opts.OnText != nil, func() { opts.OnText("hi ") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "hi local"}, nil
		},
	})
	exec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Name: "Local Dev", Harnesses: reg})
	tbLazyF(t, !exec.IsLocal() || exec.PeerID() != "local", "unexpected local executor identity: id=%q local=%v", func() []any { return []any{exec.PeerID(), exec.IsLocal()} })
	cap, err := exec.InspectCapabilities(context.Background())
	tbFailIf(t, err != nil || !cap.Online || !cap.IsLocal || !cap.HasReadyHarness("claude"), "unexpected local capabilities: %+v err=%v", cap, err)
	var gotChunk string
	res, err := exec.RunTurn(context.Background(), TurnRequest{TaskID: "t1", Bot: config.BotConfig{ID: "ops", Harness: "claude"}, Prompt: "hello", OnText: func(c string) { gotChunk += c }})
	tbFailIf(t, err != nil || res.Text != "hi local" || gotChunk != "hi ", "unexpected RunTurn result: res=%+v chunk=%q err=%v", res, gotChunk, err)
	errCh := make(chan error, 1)
	go func() {
		_, rerr := exec.RunTurn(context.Background(), TurnRequest{TaskID: "t-cancel", DispatchSeq: 1, Bot: config.BotConfig{ID: "ops", Harness: "claude"}, Prompt: "hang"})
		errCh <- rerr
	}()
	<-started
	tbMust(t, exec.CancelTurn(context.Background(), "t-cancel", 1, "cancelled"))
	if rerr := <-errCh; !errors.Is(rerr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", rerr)
	}
	sres, err := exec.RunShell(context.Background(), ShellRequest{Command: "echo execplane-ok", TimeoutSec: 5})
	tbFailIf(t, err != nil || !sres.OK || sres.ExitCode != 0 || !strings.Contains(sres.Output, "execplane-ok"), "unexpected RunShell result: %+v err=%v", sres, err)
}
func TestRemoteNodeExecutorTurnFencingFollowUpAndRegistry(t *testing.T) {
	t.Parallel()
	var turn2Chunks atomic.Value
	bridge := &fakeRemoteBridge{
		peers: map[string]PeerCapability{"desktop-primary": {PeerID: "desktop-primary", Name: "Desktop Primary", Online: true, PriorityTier: PriorityPrimary, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}},
		onStart: func(_ context.Context, _ string, req TurnRequest, emit func(RemoteTurnEvent)) {
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventStatus, Status: "running"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventChunk, Chunk: "turn1"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "rs-1", Text: "turn1-done"})
		},
		onSend: func(_ context.Context, _ string, req TurnRequest, emit func(RemoteTurnEvent)) {
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: 1, Type: RemoteEventChunk, Chunk: "STALE"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventChunk, Chunk: "FRESH"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "rs-1", Text: "turn2-done"})
		},
	}
	remoteExec, localExec := NewRemoteNodeExecutor("desktop-primary", bridge), NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Name: "Local"})
	reg := NewRegistry(localExec, NewRouter())
	reg.Register(remoteExec)
	decision, err := reg.DecidePlacement(context.Background(), PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "local", TaskKind: TaskKindCoding})
	tbFailIf(t, err != nil, "DecidePlacement failed: %v", err)
	tbFailIf(t, decision.Mode != ModeSplitRemoteShell || decision.BrainPeerID != "desktop-primary" || decision.HandsPeerID != "local", "unexpected placement decision: %+v", decision)
	gotExec, ok := reg.Get(decision.BrainPeerID)
	tbFailIf(t, !ok || gotExec.PeerID() != "desktop-primary", "expected remote executor for desktop-primary, got %v %v", gotExec, ok)
	res1, err := gotExec.RunTurn(context.Background(), TurnRequest{TaskID: "tk-1", DispatchSeq: 1, Bot: config.BotConfig{ID: "ops", Harness: "codex"}, Prompt: "first"})
	tbFailIf(t, err != nil || res1.Text != "turn1-done" || res1.SessionID != "rs-1", "turn 1 failed: res=%+v err=%v", res1, err)
	res2, err := gotExec.RunTurn(context.Background(), TurnRequest{
		TaskID: "tk-1", DispatchSeq: 2, IsFollowUp: true, Bot: config.BotConfig{ID: "ops", Harness: "codex"}, Prompt: "second",
		OnText: func(chunk string) {
			prev, _ := turn2Chunks.Load().(string)
			turn2Chunks.Store(prev + chunk)
		},
	})
	tbFailIf(t, err != nil || res2.Text != "turn2-done", "turn 2 failed: res=%+v err=%v", res2, err)
	gotChunks, _ := turn2Chunks.Load().(string)
	tbFailIf(t, strings.Contains(gotChunks, "STALE") || gotChunks != "FRESH", "expected stale event dropped and only FRESH chunk received, got %q", gotChunks)
	bridge.mu.Lock()
	if bridge.startCalls != 1 || bridge.sendCalls != 1 {
		bridge.mu.Unlock()
		t.Fatalf("expected 1 start + 1 send call, got start=%d send=%d", bridge.startCalls, bridge.sendCalls)
	}
	bridge.mu.Unlock()
	shellRes, err := gotExec.RunShell(context.Background(), ShellRequest{Command: "uname -a"})
	tbFailIf(t, err != nil || !shellRes.OK || shellRes.Output != "remote:uname -a", "unexpected remote shell result: %+v err=%v", shellRes, err)
	tbMust(t, gotExec.CancelTurn(context.Background(), "tk-1", 2, "stop"))
	bridge.mu.Lock()
	if bridge.cancelCalls != 1 || bridge.lastCancelID != "tk-1" {
		bridge.mu.Unlock()
		t.Fatalf("expected cancel call forwarded, got count=%d id=%q", bridge.cancelCalls, bridge.lastCancelID)
	}
	bridge.mu.Unlock()
	hangBridge := &fakeRemoteBridge{peers: bridge.peers}
	hangExec := NewRemoteNodeExecutor("desktop-primary", hangBridge)
	tctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, herr := hangExec.RunTurn(tctx, TurnRequest{TaskID: "tk-timeout", DispatchSeq: 1, Bot: config.BotConfig{ID: "ops", Harness: "codex"}, Prompt: "wait forever"})
	tbFailIf(t, !errors.Is(herr, context.DeadlineExceeded), "expected DeadlineExceeded, got %v", herr)
	hangBridge.mu.Lock()
	if hangBridge.cancelCalls != 1 || hangBridge.lastCancelID != "tk-timeout" {
		hangBridge.mu.Unlock()
		t.Fatalf("expected cancel on timeout, got count=%d id=%q", hangBridge.cancelCalls, hangBridge.lastCancelID)
	}
	hangBridge.mu.Unlock()
}

func TestLocalExecutorRunShellValidatesCwd(t *testing.T) {
	t.Parallel()
	local := NewLocalExecutor(LocalExecutorConfig{PeerID: "local"})
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	if res, err := local.RunShell(context.Background(), ShellRequest{Command: "echo hi", Cwd: missingDir}); err == nil || res.OK || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected RunShell to reject missing cwd, got res=%+v err=%v", res, err)
	}
	filePath := filepath.Join(t.TempDir(), "regular.txt")
	tbMust(t, os.WriteFile(filePath, []byte("x"), 0o600))
	if res, err := local.RunShell(context.Background(), ShellRequest{Command: "echo hi", Cwd: filePath}); err == nil || res.OK || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected RunShell to reject regular file cwd, got res=%+v err=%v", res, err)
	}
}

func TestRemoteNodeExecutorEvictTaskPreservesActiveStream(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	bridge := &fakeRemoteBridge{
		peers: map[string]PeerCapability{"remote-a": {PeerID: "remote-a", Online: true, HasAgent: true}},
		onStart: func(_ context.Context, _ string, req TurnRequest, emit func(RemoteTurnEvent)) {
			close(started)
			<-release
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "rs-evict", Text: "done-after-evict"})
		},
	}
	remoteExec := NewRemoteNodeExecutor("remote-a", bridge)
	type runOut struct {
		res *harness.TurnResult
		err error
	}
	doneCh := make(chan runOut, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{TaskID: "tk-evict-race", DispatchSeq: 1, Bot: config.BotConfig{ID: "ops", Harness: "codex"}, Prompt: "hello"})
		doneCh <- runOut{res: res, err: err}
	}()
	<-started
	remoteExec.EvictTask("tk-evict-race")
	close(release)
	out := <-doneCh
	tbFailIf(t, out.err != nil || out.res == nil || out.res.Text != "done-after-evict", "expected active RunTurn to finish after concurrent EvictTask, got res=%+v err=%v", out.res, out.err)
	tbFailIf(t, !remoteExec.HasStartedTask("tk-evict-race"), "expected completed turn to mark task started")
	remoteExec.EvictTask("tk-evict-race")
	tbFailIf(t, remoteExec.HasStartedTask("tk-evict-race"), "expected idle EvictTask to clear started state")
}
