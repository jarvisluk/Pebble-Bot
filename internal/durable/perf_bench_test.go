package durable

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestLoadCompletedStepMatchesReplay(t *testing.T) {
	store, err := OpenSQLiteStepStore(filepath.Join(t.TempDir(), "durable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "test-peer"})
	ctx := context.Background()

	runCount := 0
	_, err = eng.RunTask(ctx, "task-replay-check", func(tctx context.Context, tc *TaskContext) (any, error) {
		res1, err := tc.RunStep(tctx, 1, "tool", func(context.Context) (any, error) {
			runCount++
			return map[string]string{"k": "v"}, nil
		})
		if err != nil {
			return nil, err
		}
		if res1.Replayed {
			t.Fatalf("expected first execution not replayed")
		}
		res1Again, err := tc.RunStep(tctx, 1, "tool", func(context.Context) (any, error) {
			runCount++
			return "should-not-run", nil
		})
		if err != nil {
			return nil, err
		}
		if !res1Again.Replayed {
			t.Fatalf("expected cached step to be marked replayed")
		}
		_, failErr := tc.RunStep(tctx, 2, "tool", func(context.Context) (any, error) {
			return nil, errors.New("boom")
		})
		if failErr == nil {
			t.Fatalf("expected failure on step 2")
		}
		res2Again, failErr2 := tc.RunStep(tctx, 2, "tool", func(context.Context) (any, error) {
			t.Fatalf("failed step should not re-execute")
			return nil, nil
		})
		if failErr2 == nil || !res2Again.Replayed || res2Again.Status != StepStatusFailed {
			t.Fatalf("expected replayed failed step, got res=%+v err=%v", res2Again, failErr2)
		}
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if runCount != 1 {
		t.Fatalf("expected step 1 to execute once, got %d", runCount)
	}
}

func BenchmarkRunStepsSQLite(b *testing.B) {
	const stepsPerTask = 40
	store, err := OpenSQLiteStepStore(filepath.Join(b.TempDir(), "durable.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	eng := NewEngine(store, EngineOptions{OwnerPeer: "bench-peer"})
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		taskID := fmt.Sprintf("bench-task-%d", i)
		_, err := eng.RunTask(ctx, taskID, func(tctx context.Context, tc *TaskContext) (any, error) {
			for s := uint64(1); s <= stepsPerTask; s++ {
				if _, err := tc.RunStep(tctx, s, "tool", func(context.Context) (any, error) {
					return "ok", nil
				}); err != nil {
					return nil, err
				}
			}
			return "done", nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
