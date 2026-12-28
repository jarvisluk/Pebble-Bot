package durable

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func BenchmarkPerf20261229c_RunTaskCreate(b *testing.B) {
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		b.Fatalf("open sqlite store: %v", err)
	}
	defer func() { _ = store.Close() }()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "local",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
	})
	ctx := context.Background()
	noop := func(ctx context.Context, tc *TaskContext) (any, error) {
		return nil, nil
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		taskID := fmt.Sprintf("task-c-%d", i)
		if _, err := eng.RunTask(ctx, taskID, noop); err != nil {
			b.Fatalf("RunTask(%s): %v", taskID, err)
		}
	}
}

func BenchmarkPerf20261229c_SubmitApprovalCold(b *testing.B) {
	store, err := OpenSQLiteStepStore(":memory:")
	if err != nil {
		b.Fatalf("open sqlite store: %v", err)
	}
	defer func() { _ = store.Close() }()

	eng := NewEngine(store, EngineOptions{
		OwnerPeer:         "local",
		LeaseTTL:          30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
	})
	ctx := context.Background()

	taskIDs := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		tid := fmt.Sprintf("apr-task-%d", i)
		taskIDs[i] = tid
		if _, err := eng.CreateTask(ctx, tid, nil); err != nil {
			b.Fatalf("CreateTask(%s): %v", tid, err)
		}
	}

	dec := ApprovalDecision{
		Approved:  true,
		Decision:  "allow_once",
		DecidedBy: "bench",
		DecidedAt: time.Now().UTC(),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := eng.SubmitApproval(ctx, taskIDs[i], 1, dec); err != nil {
			b.Fatalf("SubmitApproval(%s): %v", taskIDs[i], err)
		}
	}
}
