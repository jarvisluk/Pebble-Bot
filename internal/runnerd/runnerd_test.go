package runnerd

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

type mockHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (m *mockHarness) Kind() string                                 { return m.kind }
func (m *mockHarness) Label() string                                { return m.kind }
func (m *mockHarness) Models(context.Context) ([]string, error)     { return []string{"m1"}, nil }
func (m *mockHarness) Close()                                       {}
func (m *mockHarness) SupportsSteer() bool                          { return true }
func (m *mockHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return m.fn(ctx, opts)
}

func startTestServer(t *testing.T, stateDir, version, commit string, h harness.Harness) (*Server, func()) {
	t.Helper()
	reg := harness.NewRegistry()
	reg.Register(h)
	srv, err := NewServer(ServerOptions{
		StateDir: stateDir,
		Version:  version,
		Commit:   commit,
		Registry: reg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx)
	}()
	return srv, func() {
		cancel()
		srv.Close()
		<-done
	}
}

func TestDetachReattachReplayAndUpgradeDrain(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()

	step1Sent := make(chan struct{})
	allowStep2 := make(chan struct{})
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
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-123",
				Text:      "part1-part2",
			}, nil
		},
	}

	srv, stop := startTestServer(t, stateDir, "0.2.52", "aaa111", mh)
	defer stop()

	meta := srv.Meta()
	c1 := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})

	detach1 := make(chan struct{})
	part1Received := make(chan struct{})
	var part1Once sync.Once
	var (
		seenMu   sync.Mutex
		seenText strings.Builder
		lastSeq  int64
	)
	startErrCh := make(chan error, 1)
	go func() {
		_, err := c1.StartRun(context.Background(), detach1, StartRunRequest{
			RunID:       "run-1",
			OwnerKind:   "bot",
			OwnerID:     "forge",
			HarnessKind: "fake",
			Options: SerializableRunOptions{
				Bot:    config.BotConfig{ID: "forge", Harness: "fake"},
				Prompt: "hello",
			},
		}, RunCallbacks{
			OnSeq: func(seq int64) {
				seenMu.Lock()
				if seq > lastSeq {
					lastSeq = seq
				}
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
		if !errors.Is(err, ErrRunDetached) {
			t.Fatalf("expected ErrRunDetached, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for client 1 detach")
	}

	if canceledCount.Load() != 0 {
		t.Fatalf("detach must not cancel running harness")
	}

	close(allowStep2)
	time.Sleep(50 * time.Millisecond)

	c2 := NewClient(ClientOptions{
		StateDir:     stateDir,
		Version:      "0.2.53",
		Commit:       "bbb222",
		AutoSpawn:    true,
		MetaOverride: &meta,
	})
	runs, err := c2.ListRuns(context.Background())
	if err != nil || len(runs) != 1 || runs[0].RunID != "run-1" {
		t.Fatalf("ListRuns after detach: runs=%+v err=%v", runs, err)
	}

	seenMu.Lock()
	resumeFrom := lastSeq
	seenMu.Unlock()

	var replayedText strings.Builder
	var replayedThought string
	res, err := c2.AttachRun(context.Background(), nil, "run-1", resumeFrom, RunCallbacks{
		OnText: func(chunk string) {
			replayedText.WriteString(chunk)
		},
		OnThought: func(chunk string) {
			replayedThought += chunk
		},
	})
	if err != nil {
		t.Fatalf("AttachRun: %v", err)
	}
	if res == nil || res.Text != "part1-part2" || res.SessionID != "rt-123" {
		t.Fatalf("unexpected TurnResult: %+v", res)
	}
	if replayedText.String() != "part2" || replayedThought != "thinking" {
		t.Fatalf("unexpected replay: text=%q thought=%q", replayedText.String(), replayedThought)
	}

	if err := c2.AckRun(context.Background(), "run-1"); err != nil {
		t.Fatalf("AckRun: %v", err)
	}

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
	stateDir := t.TempDir()

	questionAsked := make(chan struct{})
	var steeredPrompt atomic.Value

	mh := &mockHarness{
		kind: "fake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnQuestion == nil {
				return nil, errors.New("expected OnQuestion")
			}
			close(questionAsked)
			qResp, err := opts.OnQuestion(ctx, harness.QuestionRequest{
				ID:    "q-1",
				Title: "Confirm deploy?",
			})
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
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})

	detach1 := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		_, err := c.StartRun(context.Background(), detach1, StartRunRequest{
			RunID:       "run-q",
			OwnerKind:   "bot",
			OwnerID:     "forge",
			HarnessKind: "fake",
			Options: SerializableRunOptions{
				Bot:         config.BotConfig{ID: "forge", Harness: "fake"},
				Prompt:      "go",
				HasQuestion: true,
				AllowSteer:  true,
			},
		}, RunCallbacks{
			OnQuestion: func(qCtx context.Context, _ harness.QuestionRequest) (harness.QuestionResponse, error) {
				<-qCtx.Done()
				return harness.QuestionResponse{}, qCtx.Err()
			},
		})
		errCh <- err
	}()

	<-questionAsked
	time.Sleep(40 * time.Millisecond)
	close(detach1)
	if err := <-errCh; !errors.Is(err, ErrRunDetached) {
		t.Fatalf("expected ErrRunDetached, got %v", err)
	}

	steerCh := make(chan harness.SteerRequest, 1)
	questionAnswered := make(chan struct{})
	var gotQTitle string
	resCh := make(chan *harness.TurnResult, 1)
	attachErrCh := make(chan error, 1)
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
	if err := <-sRes; err != nil {
		t.Fatalf("SteerRun failed: %v", err)
	}

	if err := <-attachErrCh; err != nil {
		t.Fatalf("AttachRun failed: %v", err)
	}
	res := <-resCh
	if gotQTitle != "Confirm deploy?" || res == nil || res.Text != "answered:yes|steered:use fast path" {
		t.Fatalf("unexpected result: title=%q res=%+v", gotQTitle, res)
	}
}

func TestExplicitCancelStopsHarness(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()

	started := make(chan struct{})
	canceled := make(chan struct{})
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
		_, err := c.StartRun(ctx, nil, StartRunRequest{
			RunID:       "run-cancel",
			OwnerKind:   "bot",
			OwnerID:     "forge",
			HarnessKind: "fake",
			Options: SerializableRunOptions{
				Bot:    config.BotConfig{ID: "forge", Harness: "fake"},
				Prompt: "wait forever",
			},
		}, RunCallbacks{})
		errCh <- err
	}()

	<-started
	cancel(errors.New("stopped by user"))

	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("expected explicit cancel to stop harness")
	}
	if err := <-errCh; err == nil {
		t.Fatal("expected cancel error")
	}
}

func TestManagedRunSliceEventsAfterTrim(t *testing.T) {
	t.Parallel()
	run := &managedRun{runID: "r-trim"}
	total := maxBufferedEventsPerRun + 500
	for i := 0; i < total; i++ {
		run.appendEventLocked(Frame{Kind: FrameText, Text: "a"})
	}
	all := run.sliceEventsAfterLocked(0)
	if len(all) == 0 || all[0].Seq != run.baseSeq || all[len(all)-1].Seq != int64(total) {
		t.Fatalf("unexpected trimmed slice: len=%d baseSeq=%d first=%d last=%d", len(all), run.baseSeq, all[0].Seq, all[len(all)-1].Seq)
	}
	mid := run.lastSeq - 10
	tail := run.sliceEventsAfterLocked(mid)
	if len(tail) != 10 || tail[0].Seq != mid+1 || tail[len(tail)-1].Seq != run.lastSeq {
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
			opts.OnText("end")
			return &harness.TurnResult{Text: "ok"}, nil
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.57", "eee555", mh)
	defer stop()

	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})

	var (
		gotText    strings.Builder
		gotThought strings.Builder
		textCalls  int
		toolCalls  int
	)
	res, err := c.StartRun(context.Background(), nil, StartRunRequest{
		RunID:       "run-burst",
		OwnerKind:   "bot",
		OwnerID:     "forge",
		HarnessKind: "fake",
		Options: SerializableRunOptions{
			Bot:    config.BotConfig{ID: "forge", Harness: "fake"},
			Prompt: "burst",
		},
	}, RunCallbacks{
		OnText: func(chunk string) {
			textCalls++
			gotText.WriteString(chunk)
		},
		OnThought: func(chunk string) {
			gotThought.WriteString(chunk)
		},
		OnToolUse: func(toolName string) {
			if toolName == "read" {
				toolCalls++
			}
		},
	})
	if err != nil || res == nil || res.Text != "ok" {
		t.Fatalf("StartRun burst failed: res=%+v err=%v", res, err)
	}
	want := strings.Repeat("ab", tokenCount) + "end"
	if gotText.String() != want {
		t.Fatalf("streamed text length=%d, want %d", gotText.Len(), len(want))
	}
	if gotThought.String() != "t1t2" || toolCalls != 1 {
		t.Fatalf("unexpected thought=%q toolCalls=%d", gotThought.String(), toolCalls)
	}
	if textCalls >= tokenCount/4 {
		t.Fatalf("expected token batching to reduce IPC frames, got %d callbacks for %d tokens", textCalls, tokenCount)
	}
}

func TestResolveDaemonWorkDir(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	cfgPath := filepath.Join(root, "config", "bots.json")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}

	if got := resolveDaemonWorkDir(stateDir, cfgPath); got != root {
		t.Fatalf("resolveDaemonWorkDir(%q, %q) = %q, want %q", stateDir, cfgPath, got, root)
	}
	if got := resolveDaemonWorkDir(stateDir, ""); got != root {
		t.Fatalf("resolveDaemonWorkDir(%q, \"\") = %q, want %q", stateDir, got, root)
	}
	custom := filepath.Join(root, "custom")
	if err := os.MkdirAll(custom, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := resolveDaemonWorkDir(custom, ""); got != custom {
		t.Fatalf("resolveDaemonWorkDir(%q, \"\") = %q, want %q", custom, got, custom)
	}
	if got := resolveDaemonWorkDir(string(filepath.Separator), ""); got != "" {
		t.Fatalf("resolveDaemonWorkDir(root) = %q, want empty", got)
	}
}
