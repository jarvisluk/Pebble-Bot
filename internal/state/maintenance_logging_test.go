package state

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStartMaintenanceLoopLogsErrorsWithoutSwallowing(t *testing.T) {
	st, err := NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	// Close underlying DB so periodic maintenance fails reliably.
	_ = st.db.Close()

	var logBuf lockedBuffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.StartMaintenanceLoop(ctx, 15*time.Millisecond)

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if strings.Contains(logBuf.String(), "periodic storage maintenance failed") {
			snap := st.TelemetrySnapshot()
			if snap.Maintenance.ErrorCount == 0 || snap.Maintenance.LastError == "" {
				t.Fatalf("expected maintenance error recorded in telemetry, got %+v", snap.Maintenance)
			}
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("expected periodic storage maintenance error to be logged; log=%q", logBuf.String())
		case <-tick.C:
		}
	}
}
