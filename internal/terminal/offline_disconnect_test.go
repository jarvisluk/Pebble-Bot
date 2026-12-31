package terminal

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
)

type fakeDisconnectBackend struct {
	pr      *io.PipeReader
	pw      *io.PipeWriter
	waitCh  chan error
	once    sync.Once
	closed  bool
	closeMu sync.Mutex
}

func newFakeDisconnectBackend() *fakeDisconnectBackend {
	pr, pw := io.Pipe()
	return &fakeDisconnectBackend{
		pr:     pr,
		pw:     pw,
		waitCh: make(chan error, 1),
	}
}

func (b *fakeDisconnectBackend) Read(p []byte) (int, error)       { return b.pr.Read(p) }
func (b *fakeDisconnectBackend) Write(p []byte) (int, error)      { return len(p), nil }
func (b *fakeDisconnectBackend) Resize(cols, rows uint16) error   { return nil }
func (b *fakeDisconnectBackend) Wait() (int, error)               { return 0, <-b.waitCh }
func (b *fakeDisconnectBackend) Close() error {
	b.closeMu.Lock()
	b.closed = true
	b.closeMu.Unlock()
	b.once.Do(func() {
		select {
		case b.waitCh <- NewDisconnectError("closed", io.EOF):
		default:
		}
		_ = b.pw.Close()
		_ = b.pr.Close()
	})
	return nil
}

func (b *fakeDisconnectBackend) dropWithDisconnect(reason string) {
	b.waitCh <- NewDisconnectError(reason, errors.New("connection reset by peer"))
	_ = b.pw.Close()
}

func openerForBackend(b Backend, target string) RemoteOpener {
	return func(ctx context.Context, opts CreateOptions) (*OpenResult, error) {
		return &OpenResult{
			Backend:    b,
			Target:     target,
			TargetName: target,
			Cwd:        "/tmp",
			Shell:      "/bin/sh",
			Title:      target,
		}, nil
	}
}

func TestTerminalDisconnectNeverFakesExitZeroAndCleansZombieTabs(t *testing.T) {
	t.Parallel()
	var closedMu sync.Mutex
	var closedIDs []string
	mgr := NewManager(func(eventType, botID string, info SessionInfo) {
		if eventType == "terminal_closed" {
			closedMu.Lock()
			closedIDs = append(closedIDs, info.ID)
			closedMu.Unlock()
		}
	})
	t.Cleanup(mgr.Close)

	// 1. Attached session on peer-a, detached zombie session on peer-a, and local running session.
	bAttached := newFakeDisconnectBackend()
	bZombie := newFakeDisconnectBackend()
	bLocal := newFakeDisconnectBackend()

	sAttached, err := mgr.Create(CreateOptions{
		BotID:        "b1",
		Target:       "host:peer-a",
		RemoteOpener: openerForBackend(bAttached, "host:peer-a"),
	})
	if err != nil {
		t.Fatalf("create attached: %v", err)
	}
	_, _, _, unsubAttached := sAttached.Subscribe()
	defer unsubAttached()

	sZombie, err := mgr.Create(CreateOptions{
		BotID:        "b1",
		Target:       "host:peer-a",
		RemoteOpener: openerForBackend(bZombie, "host:peer-a"),
	})
	if err != nil {
		t.Fatalf("create zombie: %v", err)
	}

	sLocal, err := mgr.Create(CreateOptions{
		BotID:        "b1",
		Target:       "host:other",
		RemoteOpener: openerForBackend(bLocal, "host:other"),
	})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}

	// Simulate host peer-a going offline.
	disconnected, closed := mgr.CleanupOfflineHost("peer-a")
	if len(disconnected) != 1 || len(closed) != 1 {
		t.Fatalf("expected 1 disconnected + 1 closed zombie, got disc=%d closed=%d", len(disconnected), len(closed))
	}

	// Attached session MUST be StatusDisconnected with ExitCode == nil (NEVER Exited(0)).
	infoAttached := sAttached.Info()
	if infoAttached.Status != StatusDisconnected {
		t.Fatalf("expected StatusDisconnected, got %q", infoAttached.Status)
	}
	if infoAttached.ExitCode != nil {
		t.Fatalf("disconnected terminal must not have fake exitCode, got %d", *infoAttached.ExitCode)
	}
	if infoAttached.DisconnectReason != "host_offline" {
		t.Fatalf("expected disconnectReason=host_offline, got %q", infoAttached.DisconnectReason)
	}

	// Zombie detached session MUST be removed and reported via terminal_closed event.
	if _, ok := mgr.Get(sZombie.ID()); ok {
		t.Fatalf("expected detached zombie session %s removed on host offline", sZombie.ID())
	}
	closedMu.Lock()
	foundZombieClosed := len(closedIDs) == 1 && closedIDs[0] == sZombie.ID()
	closedMu.Unlock()
	if !foundZombieClosed {
		t.Fatalf("expected zombie session %s in terminal_closed events, got %v", sZombie.ID(), closedIDs)
	}

	// Unrelated host session must stay running untouched.
	if infoLocal := sLocal.Info(); infoLocal.Status != StatusRunning {
		t.Fatalf("expected other host session still running, got %+v", infoLocal)
	}

	// 2. Verify backend Wait() returning DisconnectError transitions to StatusDisconnected (never Exited(0)).
	bDrop := newFakeDisconnectBackend()
	sDrop, err := mgr.Create(CreateOptions{
		BotID:        "b1",
		Target:       "host:peer-b",
		RemoteOpener: openerForBackend(bDrop, "host:peer-b"),
	})
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	_, _, doneDropCh, unsubDrop := sDrop.Subscribe()
	defer unsubDrop()

	bDrop.dropWithDisconnect("host_offline")
	<-doneDropCh
	infoDrop := sDrop.Info()
	if infoDrop.Status != StatusDisconnected {
		t.Fatalf("expected waitLoop DisconnectError -> StatusDisconnected, got %q", infoDrop.Status)
	}
	if infoDrop.ExitCode != nil {
		t.Fatalf("expected nil ExitCode on disconnect, got %d", *infoDrop.ExitCode)
	}
	if infoDrop.DisconnectReason != "host_offline" {
		t.Fatalf("expected disconnectReason=host_offline, got %q", infoDrop.DisconnectReason)
	}
}
