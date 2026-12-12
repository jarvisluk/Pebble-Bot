package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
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
	mu           sync.Mutex
	peers        map[string]PeerCapability
	cbByTask     map[string]RemoteTurnCallbacks
	startCalls   int
	sendCalls    int
	cancelCalls  int
	lastCancelID string
	shellFn      func(ctx context.Context, peerID string, req ShellRequest) (*ShellResult, error)
	onStart      func(ctx context.Context, peerID string, req TurnRequest, emit func(RemoteTurnEvent))
	onSend       func(ctx context.Context, peerID string, req TurnRequest, emit func(RemoteTurnEvent))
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
	if f.cbByTask == nil {
		f.cbByTask = make(map[string]RemoteTurnCallbacks)
	}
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
	cb := f.cbByTask[req.TaskID]
	onSend := f.onSend
	f.mu.Unlock()
	if onSend != nil {
		go onSend(ctx, peerID, req, cb.OnEvent)
	}
	return nil
}

func (f *fakeRemoteBridge) CancelTurn(_ context.Context, _ string, taskID string, _ int64, _ string) error {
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
	started := make(chan struct{})
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Prompt == "hang" {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if opts.OnText != nil {
				opts.OnText("hi ")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "hi local"}, nil
		},
	})

	exec := NewLocalExecutor(LocalExecutorConfig{
		PeerID:    "local",
		Name:      "Local Dev",
		Harnesses: reg,
	})
	if !exec.IsLocal() || exec.PeerID() != "local" {
		t.Fatalf("unexpected local executor identity: id=%q local=%v", exec.PeerID(), exec.IsLocal())
	}

	cap, err := exec.InspectCapabilities(context.Background())
	if err != nil || !cap.Online || !cap.IsLocal || !cap.HasReadyHarness("claude") {
		t.Fatalf("unexpected local capabilities: %+v err=%v", cap, err)
	}

	var gotChunk string
	res, err := exec.RunTurn(context.Background(), TurnRequest{
		TaskID: "t1",
		Bot:    config.BotConfig{ID: "ops", Harness: "claude"},
		Prompt: "hello",
		OnText: func(c string) { gotChunk += c },
	})
	if err != nil || res.Text != "hi local" || gotChunk != "hi " {
		t.Fatalf("unexpected RunTurn result: res=%+v chunk=%q err=%v", res, gotChunk, err)
	}

	// Verify CancelTurn cancels an in-flight local turn.
	errCh := make(chan error, 1)
	go func() {
		_, rerr := exec.RunTurn(context.Background(), TurnRequest{
			TaskID:      "t-cancel",
			DispatchSeq: 1,
			Bot:         config.BotConfig{ID: "ops", Harness: "claude"},
			Prompt:      "hang",
		})
		errCh <- rerr
	}()
	<-started
	if err := exec.CancelTurn(context.Background(), "t-cancel", 1, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if rerr := <-errCh; !errors.Is(rerr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", rerr)
	}

	// Verify RunShell executes locally.
	sres, err := exec.RunShell(context.Background(), ShellRequest{
		Command:    "echo execplane-ok",
		TimeoutSec: 5,
	})
	if err != nil || !sres.OK || sres.ExitCode != 0 || !strings.Contains(sres.Output, "execplane-ok") {
		t.Fatalf("unexpected RunShell result: %+v err=%v", sres, err)
	}
}

func TestRemoteNodeExecutorTurnFencingFollowUpAndRegistry(t *testing.T) {
	t.Parallel()
	var turn2Chunks atomic.Value
	bridge := &fakeRemoteBridge{
		peers: map[string]PeerCapability{
			"desktop-primary": {
				PeerID:       "desktop-primary",
				Name:         "Desktop Primary",
				Online:       true,
				PriorityTier: PriorityPrimary,
				HasAgent:     true,
				HasShell:     true,
				Harnesses:    []HarnessCap{readyHarness("codex")},
			},
		},
		onStart: func(_ context.Context, _ string, req TurnRequest, emit func(RemoteTurnEvent)) {
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventStatus, Status: "running"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventChunk, Chunk: "turn1"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "rs-1", Text: "turn1-done"})
		},
		onSend: func(_ context.Context, _ string, req TurnRequest, emit func(RemoteTurnEvent)) {
			// Emit stale event from DispatchSeq=1 first; it must be dropped.
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: 1, Type: RemoteEventChunk, Chunk: "STALE"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventChunk, Chunk: "FRESH"})
			emit(RemoteTurnEvent{TaskID: req.TaskID, DispatchSeq: req.DispatchSeq, Type: RemoteEventDone, SessionID: "rs-1", Text: "turn2-done"})
		},
	}

	remoteExec := NewRemoteNodeExecutor("desktop-primary", bridge)
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Name: "Local"})
	reg := NewRegistry(localExec, NewRouter())
	reg.Register(remoteExec)

	decision, err := reg.DecidePlacement(context.Background(), PlacementRequest{
		RequestedHarness: "codex",
		ExplicitDeviceID: "local",
		TaskKind:         TaskKindCoding,
	})
	if err != nil {
		t.Fatalf("DecidePlacement failed: %v", err)
	}
	if decision.Mode != ModeSplitRemoteShell || decision.BrainPeerID != "desktop-primary" || decision.HandsPeerID != "local" {
		t.Fatalf("unexpected placement decision: %+v", decision)
	}

	gotExec, ok := reg.Get(decision.BrainPeerID)
	if !ok || gotExec.PeerID() != "desktop-primary" {
		t.Fatalf("expected remote executor for desktop-primary, got %v %v", gotExec, ok)
	}

	res1, err := gotExec.RunTurn(context.Background(), TurnRequest{
		TaskID:      "tk-1",
		DispatchSeq: 1,
		Bot:         config.BotConfig{ID: "ops", Harness: "codex"},
		Prompt:      "first",
	})
	if err != nil || res1.Text != "turn1-done" || res1.SessionID != "rs-1" {
		t.Fatalf("turn 1 failed: res=%+v err=%v", res1, err)
	}

	res2, err := gotExec.RunTurn(context.Background(), TurnRequest{
		TaskID:      "tk-1",
		DispatchSeq: 2,
		IsFollowUp:  true,
		Bot:         config.BotConfig{ID: "ops", Harness: "codex"},
		Prompt:      "second",
		OnText: func(chunk string) {
			prev, _ := turn2Chunks.Load().(string)
			turn2Chunks.Store(prev + chunk)
		},
	})
	if err != nil || res2.Text != "turn2-done" {
		t.Fatalf("turn 2 failed: res=%+v err=%v", res2, err)
	}
	gotChunks, _ := turn2Chunks.Load().(string)
	if strings.Contains(gotChunks, "STALE") || gotChunks != "FRESH" {
		t.Fatalf("expected stale event dropped and only FRESH chunk received, got %q", gotChunks)
	}
	bridge.mu.Lock()
	if bridge.startCalls != 1 || bridge.sendCalls != 1 {
		bridge.mu.Unlock()
		t.Fatalf("expected 1 start + 1 send call, got start=%d send=%d", bridge.startCalls, bridge.sendCalls)
	}
	bridge.mu.Unlock()

	shellRes, err := gotExec.RunShell(context.Background(), ShellRequest{Command: "uname -a"})
	if err != nil || !shellRes.OK || shellRes.Output != "remote:uname -a" {
		t.Fatalf("unexpected remote shell result: %+v err=%v", shellRes, err)
	}
	if err := gotExec.CancelTurn(context.Background(), "tk-1", 2, "stop"); err != nil {
		t.Fatal(err)
	}
	bridge.mu.Lock()
	if bridge.cancelCalls != 1 || bridge.lastCancelID != "tk-1" {
		bridge.mu.Unlock()
		t.Fatalf("expected cancel call forwarded, got count=%d id=%q", bridge.cancelCalls, bridge.lastCancelID)
	}
	bridge.mu.Unlock()

	// Verify timeout triggers remote cancel cleanly.
	hangBridge := &fakeRemoteBridge{peers: bridge.peers}
	hangExec := NewRemoteNodeExecutor("desktop-primary", hangBridge)
	tctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, herr := hangExec.RunTurn(tctx, TurnRequest{
		TaskID:      "tk-timeout",
		DispatchSeq: 1,
		Bot:         config.BotConfig{ID: "ops", Harness: "codex"},
		Prompt:      "wait forever",
	})
	if !errors.Is(herr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", herr)
	}
	hangBridge.mu.Lock()
	if hangBridge.cancelCalls != 1 || hangBridge.lastCancelID != "tk-timeout" {
		hangBridge.mu.Unlock()
		t.Fatalf("expected cancel on timeout, got count=%d id=%q", hangBridge.cancelCalls, hangBridge.lastCancelID)
	}
	hangBridge.mu.Unlock()
}
