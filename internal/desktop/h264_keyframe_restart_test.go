package desktop

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunFFmpegWithKeyframeRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var runs atomic.Int32
	secondStarted := make(chan struct{})
	firstReady := make(chan *ffmpegStreamControl, 1)

	done := make(chan error, 1)
	go func() {
		done <- runFFmpegWithKeyframeRestart(ctx, 4500, 100*time.Millisecond, func(runCtx context.Context, ctrl *ffmpegStreamControl, _ func()) error {
			n := runs.Add(1)
			if n == 1 {
				firstReady <- ctrl
			} else if n == 2 {
				close(secondStarted)
			}
			<-runCtx.Done()
			return runCtx.Err()
		})
	}()

	ctrl := <-firstReady
	// First ForceKeyframe should cancel run #1 and spawn run #2 immediately.
	ctrl.ForceKeyframe()
	select {
	case <-secondStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for FFmpeg subprocess restart on ForceKeyframe")
	}

	// Immediate second ForceKeyframe inside cooldown must NOT trigger a 3rd run.
	ctrl.ForceKeyframe()
	time.Sleep(30 * time.Millisecond) // archcheck:allow — verify cooldown suppresses second restart
	if got := runs.Load(); got != 2 {
		t.Fatalf("runs = %d during cooldown, want 2", got)
	}

	// Canceling parent ctx must exit cleanly with context.Canceled.
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("exit err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for runFFmpegWithKeyframeRestart exit")
	}
}

func TestRunFFmpegWithKeyframeRestartPropagatesRealError(t *testing.T) {
	wantErr := errors.New("ffmpeg crashed")
	err := runFFmpegWithKeyframeRestart(context.Background(), 4500, 50*time.Millisecond, func(_ context.Context, _ *ffmpegStreamControl, _ func()) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}
