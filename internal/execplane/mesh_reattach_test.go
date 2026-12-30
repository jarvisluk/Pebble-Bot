package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestMeshRemoteExecutorReattachesAfterStreamDropAndCompletes(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	part1Delivered := make(chan struct{})
	dropDone := make(chan struct{})
	allowPart2 := make(chan struct{})
	allowFinish := make(chan struct{})
	part2Sent := make(chan struct{})
	var harnessCancelled atomic.Bool

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnText != nil {
				opts.OnText("part1|")
			}
			select {
			case <-allowPart2:
			case <-tctx.Done():
				harnessCancelled.Store(true)
				return nil, tctx.Err()
			}
			// Emit tool state + chunk while stream is disconnected so they buffer on server.
			if opts.OnToolState != nil {
				opts.OnToolState(1, "xcodebuild test")
			}
			if opts.OnText != nil {
				opts.OnText("part2-buffered|")
			}
			close(part2Sent)
			select {
			case <-allowFinish:
			case <-tctx.Done():
				harnessCancelled.Store(true)
				return nil, tctx.Err()
			}
			if opts.OnToolState != nil {
				opts.OnToolState(0, "")
			}
			if opts.OnText != nil {
				opts.OnText("part3-after")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-reattach-1", Text: "part1|part2-buffered|part3-after"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	remoteExec.SetReconnectPolicy(5*time.Second, 10*time.Millisecond, 50*time.Millisecond)

	var firstStreamMu sync.Mutex
	var firstStream io.ReadWriteCloser
	var openCount atomic.Int32
	reattachGate := make(chan struct{})
	remoteExec.streamOpener = func(octx context.Context) (io.ReadWriteCloser, net.Addr, error) {
		n := openCount.Add(1)
		if n >= 2 {
			select {
			case <-reattachGate:
			case <-octx.Done():
				return nil, nil, octx.Err()
			}
		}
		s, err := clientNode.OpenStream(octx, serverNode.PeerID(), mesh.StreamAgentTurn)
		if err != nil {
			return nil, nil, err
		}
		if n == 1 {
			firstStreamMu.Lock()
			firstStream = s
			firstStreamMu.Unlock()
		}
		return s, meshStreamRemoteAddr(s, clientNode, serverNode.PeerID()), nil
	}

	var cbMu sync.Mutex
	var chunks []string
	var toolStates []int
	var reconnectEvents []bool
	var part1Once sync.Once
	reattachedCh := make(chan struct{})
	var reattachedOnce sync.Once

	type outcome struct {
		res *harness.TurnResult
		err error
	}
	outCh := make(chan outcome, 1)
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-reattach-1",
			DispatchSeq: 3,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "build project",
			OnText: func(chunk string) {
				cbMu.Lock()
				chunks = append(chunks, chunk)
				cbMu.Unlock()
				if strings.Contains(chunk, "part1|") {
					part1Once.Do(func() { close(part1Delivered) })
				}
			},
			OnToolState: func(openCount int, activeTool string) {
				cbMu.Lock()
				toolStates = append(toolStates, openCount)
				cbMu.Unlock()
			},
			OnReconnectState: func(reconnecting bool, attempt int, err error) {
				cbMu.Lock()
				reconnectEvents = append(reconnectEvents, reconnecting)
				cbMu.Unlock()
				if !reconnecting {
					reattachedOnce.Do(func() { close(reattachedCh) })
				}
			},
		})
		outCh <- outcome{res: res, err: err}
	}()

	select {
	case <-part1Delivered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for part1")
	}

	// Simulate abrupt QUIC stream drop (e.g. wan_p2p blackhole / idle reset).
	firstStreamMu.Lock()
	s1 := firstStream
	firstStreamMu.Unlock()
	_ = s1.Close()
	close(dropDone)

	// Produce buffered events on the server while client is disconnected.
	close(allowPart2)
	select {
	case <-part2Sent:
	case <-time.After(5 * time.Second):
		t.Fatal("remote harness failed to emit part2 while disconnected")
	}

	// Allow client reattach stream to open.
	close(reattachGate)
	select {
	case <-reattachedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not finish reattaching")
	}
	close(allowFinish)

	var out outcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not complete after reattach")
	}
	if out.err != nil {
		t.Fatalf("expected reattached turn to succeed, got err=%v", out.err)
	}
	if harnessCancelled.Load() {
		t.Fatalf("remote harness was erroneously cancelled on stream drop")
	}
	if out.res == nil || out.res.Text != "part1|part2-buffered|part3-after" || out.res.SessionID != "sess-reattach-1" {
		t.Fatalf("unexpected final result: %+v", out.res)
	}
	cbMu.Lock()
	gotChunks := strings.Join(chunks, "")
	gotToolStates := append([]int(nil), toolStates...)
	gotReconnect := append([]bool(nil), reconnectEvents...)
	cbMu.Unlock()
	if gotChunks != "part1|part2-buffered|part3-after" {
		t.Fatalf("expected seamless deduplicated chunks, got %q", gotChunks)
	}
	if len(gotToolStates) < 2 || gotToolStates[0] != 1 || gotToolStates[len(gotToolStates)-1] != 0 {
		t.Fatalf("expected tool state open(1)->close(0) across reattach, got %v", gotToolStates)
	}
	if len(gotReconnect) < 2 || !gotReconnect[0] || gotReconnect[len(gotReconnect)-1] {
		t.Fatalf("expected reconnect state true->false transitions, got %v", gotReconnect)
	}
}

func TestMeshRemoteExecutorReattachesWithPendingApprovalAcrossDrop(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	approvalPrompted := make(chan struct{})
	releaseApproval := make(chan struct{})
	var promptCalls atomic.Int32

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			resp, err := opts.OnPermission(tctx, harness.PermissionRequest{
				ID:       "perm-reattach-1",
				ToolName: "bash",
				Kind:     "shell",
				Title:    "Run deploy",
			})
			if err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "decision:" + resp.Decision}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	remoteExec.SetReconnectPolicy(5*time.Second, 10*time.Millisecond, 50*time.Millisecond)

	var firstStreamMu sync.Mutex
	var firstStream io.ReadWriteCloser
	var openCount atomic.Int32
	secondOpened := make(chan struct{})
	var secondOnce sync.Once
	remoteExec.streamOpener = func(octx context.Context) (io.ReadWriteCloser, net.Addr, error) {
		s, err := clientNode.OpenStream(octx, serverNode.PeerID(), mesh.StreamAgentTurn)
		if err != nil {
			return nil, nil, err
		}
		n := openCount.Add(1)
		if n == 1 {
			firstStreamMu.Lock()
			firstStream = s
			firstStreamMu.Unlock()
		} else if n == 2 {
			secondOnce.Do(func() { close(secondOpened) })
		}
		return s, meshStreamRemoteAddr(s, clientNode, serverNode.PeerID()), nil
	}

	type outcome struct {
		res *harness.TurnResult
		err error
	}
	outCh := make(chan outcome, 1)
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-reattach-approval",
			DispatchSeq: 4,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "need approval",
			OnPermission: func(pctx context.Context, preq harness.PermissionRequest) (harness.PermissionResponse, error) {
				if promptCalls.Add(1) == 1 {
					close(approvalPrompted)
				}
				select {
				case <-releaseApproval:
					return harness.PermissionResponse{Decision: "allow_once"}, nil
				case <-pctx.Done():
					return harness.PermissionResponse{Decision: "cancelled"}, pctx.Err()
				}
			},
		})
		outCh <- outcome{res: res, err: err}
	}()

	select {
	case <-approvalPrompted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval prompt")
	}

	// Drop stream while approval is pending on the user.
	firstStreamMu.Lock()
	s1 := firstStream
	firstStreamMu.Unlock()
	_ = s1.Close()

	// Wait until stream reattaches, then resolve approval.
	select {
	case <-secondOpened:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not open reattach stream")
	}
	close(releaseApproval)

	var out outcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not finish after approval across stream drop")
	}
	if out.err != nil || out.res == nil || out.res.Text != "decision:allow_once" {
		t.Fatalf("unexpected outcome: res=%+v err=%v", out.res, out.err)
	}
	if got := promptCalls.Load(); got != 1 {
		t.Fatalf("expected deduplicated single OnPermission call across reattach, got %d", got)
	}
}

func TestMeshRemoteExecutorReattachesWhenCompletedDuringDisconnect(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	startedSeen := make(chan struct{})
	allowFinish := make(chan struct{})
	harnessFinished := make(chan struct{})

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			<-allowFinish
			defer close(harnessFinished)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "finished-while-detached"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	remoteExec := NewMeshRemoteExecutor("peer-b", serverNode.PeerID(), clientNode, nil)
	remoteExec.SetReconnectPolicy(5*time.Second, 10*time.Millisecond, 50*time.Millisecond)

	var firstStreamMu sync.Mutex
	var firstStream io.ReadWriteCloser
	var openCount atomic.Int32
	reattachGate := make(chan struct{})
	remoteExec.streamOpener = func(octx context.Context) (io.ReadWriteCloser, net.Addr, error) {
		n := openCount.Add(1)
		if n >= 2 {
			select {
			case <-reattachGate:
			case <-octx.Done():
				return nil, nil, octx.Err()
			}
		}
		s, err := clientNode.OpenStream(octx, serverNode.PeerID(), mesh.StreamAgentTurn)
		if err != nil {
			return nil, nil, err
		}
		if n == 1 {
			firstStreamMu.Lock()
			firstStream = s
			firstStreamMu.Unlock()
		}
		return s, meshStreamRemoteAddr(s, clientNode, serverNode.PeerID()), nil
	}

	var statusOnce sync.Once
	type outcome struct {
		res *harness.TurnResult
		err error
	}
	outCh := make(chan outcome, 1)
	go func() {
		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-reattach-completed",
			DispatchSeq: 5,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "finish while offline",
			OnStatus: func(st string) {
				if st == "running" {
					statusOnce.Do(func() { close(startedSeen) })
				}
			},
		})
		outCh <- outcome{res: res, err: err}
	}()

	select {
	case <-startedSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for running status")
	}

	firstStreamMu.Lock()
	s1 := firstStream
	firstStreamMu.Unlock()
	_ = s1.Close()

	// Complete the remote turn completely BEFORE reattaching.
	close(allowFinish)
	select {
	case <-harnessFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("remote harness did not finish")
	}

	// Now allow client to reattach and pick up retained done result.
	close(reattachGate)
	var out outcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not receive retained done frame")
	}
	if out.err != nil || out.res == nil || out.res.Text != "finished-while-detached" {
		t.Fatalf("unexpected outcome: res=%+v err=%v", out.res, out.err)
	}
}

func TestMeshRemoteExecutorLegacyPeerGracefulFallback(t *testing.T) {
	t.Parallel()

	t.Run("legacy_caps_without_reattach_fails_fast", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var opens atomic.Int32
		remoteExec := NewMeshRemoteExecutor("legacy-peer", mesh.PeerID{}, nil, nil)
		remoteExec.SetReconnectPolicy(5*time.Second, 10*time.Millisecond, 50*time.Millisecond)
		remoteExec.streamOpener = func(_ context.Context) (io.ReadWriteCloser, net.Addr, error) {
			opens.Add(1)
			cConn, sConn := net.Pipe()
			go func() {
				defer sConn.Close()
				br := bufio.NewReader(sConn)
				fw := &meshTurnFrameWriter{w: sConn}
				first, err := readMeshTurnFrame(br)
				if err != nil {
					return
				}
				// Legacy server advertises old caps (no CapNodeMeshTurnReattach), then drops.
				_ = fw.WriteFrame(meshTurnFrame{
					Kind:        meshTurnFrameStatus,
					TaskID:      first.TaskID,
					DispatchSeq: first.DispatchSeq,
					Text:        "running",
					Caps:        []string{protocol.CapNodeRemoteEnv, protocol.CapNodeRemoteSetup},
				})
				_ = fw.WriteFrame(meshTurnFrame{
					Kind:        meshTurnFrameChunk,
					TaskID:      first.TaskID,
					DispatchSeq: first.DispatchSeq,
					Text:        "partial-legacy",
				})
			}()
			return cConn, nil, nil
		}

		res, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-legacy-1",
			DispatchSeq: 1,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "hello legacy",
		})
		if err == nil || !strings.Contains(err.Error(), "does not support stream reattach") {
			t.Fatalf("expected clear legacy diagnostic error, got res=%+v err=%v", res, err)
		}
		if res == nil || res.Text != "partial-legacy" {
			t.Fatalf("expected partial output preserved, got %+v", res)
		}
		if opens.Load() != 1 {
			t.Fatalf("expected fail-fast without attach retries on legacy peer, got %d stream opens", opens.Load())
		}
	})

	t.Run("legacy_expected_start_frame_on_attach_fails_fast", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var opens atomic.Int32
		remoteExec := NewMeshRemoteExecutor("legacy-peer-2", mesh.PeerID{}, nil, nil)
		remoteExec.SetReconnectPolicy(5*time.Second, 10*time.Millisecond, 50*time.Millisecond)
		remoteExec.streamOpener = func(_ context.Context) (io.ReadWriteCloser, net.Addr, error) {
			n := opens.Add(1)
			cConn, sConn := net.Pipe()
			go func() {
				defer sConn.Close()
				br := bufio.NewReader(sConn)
				fw := &meshTurnFrameWriter{w: sConn}
				first, err := readMeshTurnFrame(br)
				if err != nil {
					return
				}
				if n == 1 {
					// Drop immediately before status frame.
					return
				}
				// Old server rejects attach frame with "expected start frame".
				if first.Kind != meshTurnFrameStart {
					_ = fw.WriteFrame(meshTurnFrame{
						Kind:        meshTurnFrameError,
						TaskID:      first.TaskID,
						DispatchSeq: first.DispatchSeq,
						Text:        "expected start frame",
					})
				}
			}()
			return cConn, nil, nil
		}

		_, err := remoteExec.RunTurn(ctx, TurnRequest{
			TaskID:      "task-legacy-2",
			DispatchSeq: 2,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "hello legacy 2",
		})
		if err == nil || !strings.Contains(err.Error(), "does not support stream reattach") {
			t.Fatalf("expected clear legacy diagnostic on expected start frame, got %v", err)
		}
		if opens.Load() != 2 {
			t.Fatalf("expected single attach probe then fail-fast, got %d opens", opens.Load())
		}
	})
}

func TestMeshTurnServerDetachedRunGraceCancelsOrphan(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	startedCh := make(chan struct{})
	cancelledCh := make(chan struct{})

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(startedCh)
			<-tctx.Done()
			close(cancelledCh)
			return nil, tctx.Err()
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.SetDetachedRunGrace(80 * time.Millisecond)
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	stream, err := clientNode.OpenStream(ctx, serverNode.PeerID(), mesh.StreamAgentTurn)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	fw := &meshTurnFrameWriter{w: stream}
	if err := fw.WriteFrame(meshTurnFrame{
		Kind:        meshTurnFrameStart,
		TaskID:      "task-orphan-grace",
		DispatchSeq: 1,
		Start: &MeshTurnStartReq{
			TaskID:      "task-orphan-grace",
			DispatchSeq: 1,
			Bot:         config.BotConfig{ID: "forge", Harness: "claude"},
			Prompt:      "hang forever",
		},
	}); err != nil {
		t.Fatalf("WriteFrame start: %v", err)
	}
	br := bufio.NewReader(stream)
	if f, err := readMeshTurnFrame(br); err != nil || f.Kind != meshTurnFrameStatus {
		t.Fatalf("expected status frame, got f=%+v err=%v", f, err)
	}
	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("harness did not start")
	}

	// Disconnect client without ever reattaching -> grace timer must cancel orphan.
	_ = stream.Close()
	select {
	case <-cancelledCh:
	case <-time.After(3 * time.Second):
		t.Fatal("detached remote run was not cancelled after detached grace expired")
	}
}

func TestMeshTurnNoHidden5MinTimeoutAndPropagatesThoughtAndPlan(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	clientNode, serverNode := newTestMeshPair(t)
	var mu sync.Mutex
	var gotDeadline bool
	var gotBotTimeout int
	var gotThought string
	var gotPlan harness.PlanProgress

	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			_, dl := tctx.Deadline()
			mu.Lock()
			gotDeadline = dl
			gotBotTimeout = opts.Bot.TimeoutSec
			mu.Unlock()
			if opts.OnThought != nil {
				opts.OnThought("deep remote reasoning")
			}
			if opts.OnPlan != nil {
				opts.OnPlan(harness.PlanProgress{Done: 2, Total: 4, Current: "Run remote tests"})
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "mesh ok"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	srv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{}, nil
	})
	srv.AttachToNode(serverNode)
	t.Cleanup(srv.Close)

	exec := NewMeshRemoteExecutor("peer-mesh", serverNode.PeerID(), clientNode, nil)
	res, err := exec.RunTurn(ctx, TurnRequest{
		TaskID:         "task-mesh-thought-plan",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "forge", Harness: "claude"},
		PermissionMode: config.PermissionModeAuto,
		TimeoutSec:     0,
		Prompt:         "think and plan remotely",
		OnThought: func(chunk string) {
			mu.Lock()
			gotThought += chunk
			mu.Unlock()
		},
		OnPlan: func(plan harness.PlanProgress) {
			mu.Lock()
			gotPlan = plan
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("exec.RunTurn: %v", err)
	}
	if res == nil || res.Text != "mesh ok" {
		t.Fatalf("unexpected mesh result: %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotDeadline || gotBotTimeout != 0 {
		t.Fatalf("expected NO hidden 5m timeout on Mesh when TimeoutSec=0, gotDeadline=%v botTimeout=%d", gotDeadline, gotBotTimeout)
	}
	if !strings.Contains(gotThought, "deep remote reasoning") {
		t.Fatalf("expected OnThought to propagate over Mesh, got %q", gotThought)
	}
	if gotPlan.Current != "Run remote tests" || gotPlan.Done != 2 || gotPlan.Total != 4 {
		t.Fatalf("expected OnPlan to propagate over Mesh, got %+v", gotPlan)
	}
}

var _ = errors.New
