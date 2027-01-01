package runnerd

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (m *mockHarness) Kind() string                             { return m.kind }
func (m *mockHarness) Label() string                            { return m.kind }
func (m *mockHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (m *mockHarness) Close()                                   {}
func (m *mockHarness) SupportsSteer() bool                      { return true }
func (m *mockHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return m.fn(ctx, opts)
}
func startTestServer(t *testing.T, stateDir, version, commit string, h harness.Harness) (*Server, func()) {
	t.Helper()
	reg := harness.NewRegistry()
	reg.Register(h)
	srv := tbVal(NewServer(ServerOptions{StateDir: stateDir, Version: version, Commit: commit, Registry: reg}))(t, "NewServer: %v")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	return srv, func() {
		cancel()
		srv.Close()
		<-done
	}
}
func TestDetachReattachReplayAndUpgradeDrain(t *testing.T) {
	t.Parallel()
	stateDir, step1Sent, allowStep2 := t.TempDir(), make(chan struct{}), make(chan struct{})
	var canceledCount atomic.Int32
	mh := &mockHarness{
		kind: "fake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnText != nil {
				opts.OnText("part1-")
			}
			if opts.OnToolUse != nil {
				opts.OnToolUse("read_file")
			}
			close(step1Sent)
			select {
			case <-allowStep2:
			case <-ctx.Done():
				canceledCount.Add(1)
				return nil, ctx.Err()
			}
			if opts.OnThought != nil {
				opts.OnThought("thinking")
			}
			if opts.OnText != nil {
				opts.OnText("part2")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-123", Text: "part1-part2"}, nil
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.52", "aaa111", mh)
	defer stop()
	meta := srv.Meta()
	c1, detach1, part1Received := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta}), make(chan struct{}), make(chan struct{})
	var part1Once sync.Once
	var seenMu sync.Mutex
	var seenText strings.Builder
	var lastSeq int64
	startErrCh := make(chan error, 1)
	go func() {
		_, err := c1.StartRun(context.Background(), detach1, StartRunRequest{RunID: "run-1", OwnerKind: "bot", OwnerID: "forge", HarnessKind: "fake", Options: SerializableRunOptions{Bot: config.BotConfig{ID: "forge", Harness: "fake"}, Prompt: "hello"}}, RunCallbacks{
			OnSeq: func(seq int64) {
				seenMu.Lock()
				zzSet(seq > lastSeq, &lastSeq, seq)
				seenMu.Unlock()
			},
			OnText: func(chunk string) {
				seenMu.Lock()
				seenText.WriteString(chunk)
				got := seenText.String()
				seenMu.Unlock()
				if strings.Contains(got, "part1-") {
					part1Once.Do(func() { close(part1Received) })
				}
			},
		})
		startErrCh <- err
	}()
	<-step1Sent
	select {
	case <-part1Received:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for client 1 to receive part1-")
	}
	close(detach1)
	select {
	case err := <-startErrCh:
		tbFailIf(t, !errors.Is(err, ErrRunDetached), "expected ErrRunDetached, got %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for client 1 detach")
	}
	tbFailIf(t, canceledCount.Load() != 0, "detach must not cancel running harness")
	close(allowStep2)
	time.Sleep(50 * time.Millisecond)
	c2 := NewClient(ClientOptions{StateDir: stateDir, Version: "0.2.53", Commit: "bbb222", AutoSpawn: true, MetaOverride: &meta})
	runs, err := c2.ListRuns(context.Background())
	tbFailIf(t, err != nil || len(runs) != 1 || runs[0].RunID != "run-1", "ListRuns after detach: runs=%+v err=%v", runs, err)
	seenMu.Lock()
	resumeFrom := lastSeq
	seenMu.Unlock()
	var replayedText strings.Builder
	var replayedThought string
	res := tbVal(c2.AttachRun(context.Background(), nil, "run-1", resumeFrom, RunCallbacks{OnText: func(chunk string) { replayedText.WriteString(chunk) }, OnThought: func(chunk string) { replayedThought += chunk }}))(t, "AttachRun: %v")
	tbFailIf(t, res == nil || res.Text != "part1-part2" || res.SessionID != "rt-123", "unexpected TurnResult: %+v", res)
	if replayedText.String() != "part2" || replayedThought != "thinking" {
		t.Fatalf("unexpected replay: text=%q thought=%q", replayedText.String(), replayedThought)
	}
	tbMustf(t, c2.AckRun(context.Background(), "run-1"), "AckRun: %v")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, alive := c2.tryExisting(context.Background()); !alive {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("expected outdated runnerd to exit cleanly after last run acked")
}
func TestPendingQuestionSurvivesDetachAndSteerCancelWork(t *testing.T) {
	t.Parallel()
	stateDir, questionAsked := t.TempDir(), make(chan struct{})
	var steeredPrompt atomic.Value
	mh := &mockHarness{
		kind: "fake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnQuestion == nil {
				return nil, errors.New("expected OnQuestion")
			}
			close(questionAsked)
			qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{ID: "q-1", Title: "Confirm deploy?"})
			if err != nil {
				return nil, err
			}
			select {
			case sr := <-opts.SteerCh:
				steeredPrompt.Store(sr.Prompt)
				if sr.ResultCh != nil {
					sr.ResultCh <- nil
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			ans, _ := qResp.Answers["ok"].(string)
			return &harness.TurnResult{Text: "answered:" + ans + "|steered:" + steeredPrompt.Load().(string)}, nil
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.52", "ccc333", mh)
	defer stop()
	meta := srv.Meta()
	c, detach1, errCh := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta}), make(chan struct{}), make(chan error, 1)
	questionReachedClient := make(chan struct{})
	go func() {
		_, err := c.StartRun(
			context.Background(), detach1, StartRunRequest{RunID: "run-q", OwnerKind: "bot", OwnerID: "forge", HarnessKind: "fake", Options: SerializableRunOptions{Bot: config.BotConfig{ID: "forge", Harness: "fake"}, Prompt: "go", HasQuestion: true, AllowSteer: true}},
			RunCallbacks{
				OnQuestion: func(qCtx context.Context, _ harness.QuestionRequest) (harness.QuestionResponse, error) {
					close(questionReachedClient)
					<-qCtx.Done()
					return harness.QuestionResponse{}, qCtx.Err()
				},
			},
		)
		errCh <- err
	}()
	<-questionAsked
	select {
	case <-questionReachedClient:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial client to receive question")
	}
	close(detach1)
	if err := <-errCh; !errors.Is(err, ErrRunDetached) {
		t.Fatalf("expected ErrRunDetached, got %v", err)
	}
	steerCh, questionAnswered := make(chan harness.SteerRequest, 1), make(chan struct{})
	var gotQTitle string
	resCh, attachErrCh := make(chan *harness.TurnResult, 1), make(chan error, 1)
	go func() {
		res, err := c.AttachRun(context.Background(), nil, "run-q", 0, RunCallbacks{
			SteerCh: steerCh,
			OnQuestion: func(_ context.Context, req harness.QuestionRequest) (harness.QuestionResponse, error) {
				gotQTitle = req.Title
				close(questionAnswered)
				return harness.QuestionResponse{Answers: map[string]any{"ok": "yes"}}, nil
			},
		})
		resCh <- res
		attachErrCh <- err
	}()
	select {
	case <-questionAnswered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for reattached client to answer question")
	}
	sRes := make(chan error, 1)
	steerCh <- harness.SteerRequest{Prompt: "use fast path", ResultCh: sRes}
	tbMustf(t, <-sRes, "SteerRun failed: %v")
	tbMustf(t, <-attachErrCh, "AttachRun failed: %v")
	res := <-resCh
	tbFailIf(t, gotQTitle != "Confirm deploy?" || res == nil || res.Text != "answered:yes|steered:use fast path", "unexpected result: title=%q res=%+v", gotQTitle, res)
}
func TestExplicitCancelStopsHarness(t *testing.T) {
	t.Parallel()
	stateDir, started, canceled := t.TempDir(), make(chan struct{}), make(chan struct{})
	mh := &mockHarness{
		kind: "fake",
		fn: func(ctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.52", "ddd444", mh)
	defer stop()
	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})
	ctx, cancel := context.WithCancelCause(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := c.StartRun(ctx, nil, StartRunRequest{RunID: "run-cancel", OwnerKind: "bot", OwnerID: "forge", HarnessKind: "fake", Options: SerializableRunOptions{Bot: config.BotConfig{ID: "forge", Harness: "fake"}, Prompt: "wait forever"}}, RunCallbacks{})
		errCh <- err
	}()
	<-started
	cancel(errors.New("stopped by user"))
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("expected explicit cancel to stop harness")
	}
	tbFailNowIf(t, <-errCh == nil, "expected cancel error")
}
func TestManagedRunSliceEventsAfterTrim(t *testing.T) {
	t.Parallel()
	run, total := &managedRun{runID: "r-trim"}, maxBufferedEventsPerRun+500
	for i := 0; i < total; i++ {
		run.appendEventLocked(Frame{Kind: FrameText, Text: "a"})
	}
	if all := run.sliceEventsAfterLocked(0); len(all) == 0 || all[0].Seq != run.baseSeq || all[len(all)-1].Seq != int64(total) {
		t.Fatalf("unexpected trimmed slice: len=%d baseSeq=%d first=%d last=%d", len(all), run.baseSeq, all[0].Seq, all[len(all)-1].Seq)
	}
	mid := run.lastSeq - 10
	if tail := run.sliceEventsAfterLocked(mid); len(tail) != 10 || tail[0].Seq != mid+1 || tail[len(tail)-1].Seq != run.lastSeq {
		t.Fatalf("unexpected tail slice: len=%d first=%d last=%d", len(tail), tail[0].Seq, tail[len(tail)-1].Seq)
	}
	if empty := run.sliceEventsAfterLocked(run.lastSeq); len(empty) != 0 {
		t.Fatalf("expected empty slice at cursor=lastSeq, got %d", len(empty))
	}
}
func TestHighFrequencyTokenStreamingCoalescing(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	const tokenCount = 2000
	mh := &mockHarness{
		kind: "fake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			for i := 0; i < tokenCount; i++ {
				opts.OnText("ab")
			}
			opts.OnToolUse("read")
			opts.OnThought("t1")
			opts.OnThought("t2")
			if opts.OnSteerConsumed != nil {
				opts.OnSteerConsumed()
			}
			opts.OnText("end")
			return &harness.TurnResult{Text: "ok"}, nil
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.57", "eee555", mh)
	defer stop()
	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})
	var gotText, gotThought strings.Builder
	var textCalls, toolCalls, steerConsumedCalls int
	res, err := c.StartRun(context.Background(), nil, StartRunRequest{RunID: "run-burst", OwnerKind: "bot", OwnerID: "forge", HarnessKind: "fake", Options: SerializableRunOptions{Bot: config.BotConfig{ID: "forge", Harness: "fake"}, Prompt: "burst"}}, RunCallbacks{
		OnText: func(chunk string) {
			textCalls++
			gotText.WriteString(chunk)
		},
		OnThought: func(chunk string) { gotThought.WriteString(chunk) },
		OnToolUse: func(toolName string) {
			if toolName == "read" {
				toolCalls++
			}
		},
		OnSteerConsumed: func() { steerConsumedCalls++ },
	})
	tbFailIf(t, err != nil || res == nil || res.Text != "ok", "StartRun burst failed: res=%+v err=%v", res, err)
	if want := strings.Repeat("ab", tokenCount) + "end"; gotText.String() != want {
		t.Fatalf("streamed text length=%d, want %d", gotText.Len(), len(want))
	}
	if gotThought.String() != "t1t2" || toolCalls != 1 || steerConsumedCalls != 1 {
		t.Fatalf("unexpected thought=%q toolCalls=%d steerConsumedCalls=%d", gotThought.String(), toolCalls, steerConsumedCalls)
	}
	tbFailIf(t, textCalls >= tokenCount/4, "expected token batching to reduce IPC frames, got %d callbacks for %d tokens", textCalls, tokenCount)
}
func TestResolveDaemonWorkDir(t *testing.T) {
	root := t.TempDir()
	stateDir, cfgPath := filepath.Join(root, "state"), filepath.Join(root, "config", "bots.json")
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o700))
	if got := resolveDaemonWorkDir(stateDir, cfgPath); got != root {
		t.Fatalf("resolveDaemonWorkDir(%q, %q) = %q, want %q", stateDir, cfgPath, got, root)
	}
	if got := resolveDaemonWorkDir(stateDir, ""); got != root {
		t.Fatalf("resolveDaemonWorkDir(%q, \"\") = %q, want %q", stateDir, got, root)
	}
	custom := filepath.Join(root, "custom")
	tbMust(t, os.MkdirAll(custom, 0o700))
	if got := resolveDaemonWorkDir(custom, ""); got != custom {
		t.Fatalf("resolveDaemonWorkDir(%q, \"\") = %q, want %q", custom, got, custom)
	}
	tbGotEq(t, resolveDaemonWorkDir(string(filepath.Separator), ""), "", "resolveDaemonWorkDir(root) = %q, want empty")
}

func TestRunnerdPauseAndResumeTurnTimeout(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	started := make(chan struct{})
	release := make(chan struct{})
	mh := &mockHarness{
		kind: "fake",
		fn: func(ctx context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			select {
			case <-release:
				return &harness.TurnResult{Text: "survived pause"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.57", "fff999", mh)
	defer stop()
	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})

	type runOut struct {
		res *harness.TurnResult
		err error
	}
	doneCh := make(chan runOut, 1)
	go func() {
		res, err := c.StartRun(context.Background(), nil, StartRunRequest{
			RunID:       "run-pause-to",
			OwnerKind:   "task",
			OwnerID:     "tsk_pause_1",
			HarnessKind: "fake",
			Options: SerializableRunOptions{
				Bot:        config.BotConfig{ID: "ops", Harness: "fake"},
				Prompt:     "wait for human",
				TimeoutSec: 1,
			},
		}, RunCallbacks{})
		doneCh <- runOut{res: res, err: err}
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runnerd run start")
	}
	tbMustf(t, c.PauseRunTimeout(context.Background(), "run-pause-to"), "PauseRunTimeout: %v")
	// Sleep past TimeoutSec=1 while paused; run must remain alive.
	time.Sleep(1250 * time.Millisecond)
	select {
	case out := <-doneCh:
		t.Fatalf("expected run to stay alive while timeout paused, exited early: res=%+v err=%v", out.res, out.err)
	default:
	}
	tbMustf(t, c.ResumeRunTimeout(context.Background(), "run-pause-to"), "ResumeRunTimeout: %v")
	close(release)
	select {
	case out := <-doneCh:
		tbFailIf(t, out.err != nil || out.res == nil || out.res.Text != "survived pause", "expected run to complete cleanly after resume, got res=%+v err=%v", out.res, out.err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runnerd run completion")
	}
}

func TestRequestUpgradeDrainMetaErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		reply   Frame
		wantErr string
	}{
		{
			name:    "FrameErr with code and message",
			reply:   Frame{Kind: FrameErr, ErrorCode: "drain_refused", Error: "busy"},
			wantErr: "drain_refused",
		},
		{
			name:    "FrameErr empty message",
			reply:   Frame{Kind: FrameErr},
			wantErr: "runnerd upgrade drain error",
		},
		{
			name:    "unexpected non-pong frame",
			reply:   Frame{Kind: FrameDone},
			wantErr: "unexpected runnerd upgrade drain response",
		},
		{
			name:    "FramePong with nil Ping",
			reply:   Frame{Kind: FramePong},
			wantErr: "unexpected runnerd upgrade drain response",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			tbMustf(t, err, "listen: %v")
			defer ln.Close()

			done := make(chan struct{})
			go func() {
				defer close(done)
				conn, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				defer conn.Close()
				br, fw := newFrameReader(conn), newFrameWriter(conn)
				_, _ = readFrame(br) // FrameHello
				_, _ = readFrame(br) // FrameRequestUpgradeDrain
				_ = fw.Write(tc.reply)
			}()

			c := NewClient(ClientOptions{Version: "1.0.0", Commit: "abc"})
			meta := Meta{Network: "tcp", Address: ln.Addr().String(), Token: "tok"}
			res, rerr := c.requestUpgradeDrainMeta(context.Background(), meta)
			<-done
			if res != nil {
				t.Fatalf("expected nil PingResult on error, got %+v", res)
			}
			if rerr == nil || !strings.Contains(rerr.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, rerr)
			}
		})
	}
}
