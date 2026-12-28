package node

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func BenchmarkPerf20261229cNewCallID(b *testing.B) {
	var sink string
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink = newCallID()
	}
	_ = sink
}

func BenchmarkPerf20261229cRegistryCall_Deliver(b *testing.B) {
	r := NewRegistry(nil)
	ctx := context.Background()
	_, _ = r.Poll(ctx, PollRequest{
		ID:          "node-bench",
		Name:        "Bench Node",
		OS:          "darwin",
		Permissions: []string{PermExec},
	}, time.Millisecond)
	rawArgs := json.RawMessage(`{"cmd":"true"}`)
	r.mu.Lock()
	e := r.nodes["node-bench"]
	cmdCh := e.cmdCh
	r.mu.Unlock()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case cmd := <-cmdCh:
				r.DeliverFromNode("node-bench", Result{CallID: cmd.CallID, OK: true})
			case <-stop:
				return
			}
		}
	}()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := r.Call(ctx, "node-bench", "exec", rawArgs, 5*time.Second); err != nil {
			b.Fatalf("Call failed: %v", err)
		}
	}
	b.StopTimer()
	close(stop)
	<-done
}
