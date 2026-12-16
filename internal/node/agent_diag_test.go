package node

import (
	"bot-hub/internal/diaglog"
	"context"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestAgentEmitDiagOfflineBufferAndFlushOnReconnect(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		received []diaglog.Entry
		flushed  = make(chan struct{}, 1)
	)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		wsc := newWSConn(conn)
		ctx := r.Context()
		frame, err := wsc.readFrame(ctx)
		if err != nil || frame.Type != FrameHello {
			return
		}
		if err := wsc.writeFrame(ctx, FrameHelloAck, WSHelloAckPayload{OK: true}); err != nil {
			return
		}
		for {
			f, rerr := wsc.readFrame(ctx)
			if rerr != nil {
				return
			}
			if f.Type == FrameDiagLog {
				var p DiagLogPayload
				if json.Unmarshal(f.Payload, &p) == nil {
					mu.Lock()
					received = append(received, p.Entries...)
					n := len(received)
					mu.Unlock()
					if n >= maxOfflineDiagEntries {
						select {
						case flushed <- struct{}{}:
						default:
						}
					}
				}
			}
		}
	}))
	defer wsSrv.Close()

	agent := NewAgent(AgentOptions{
		NodeID:  "node-diag-test",
		Name:    "NodeDiagTest",
		BaseURL: wsSrv.URL,
		Token:   "tok",
		Enabled: false,
	})

	// Emit more than maxOfflineDiagEntries while disconnected.
	totalEmitted := maxOfflineDiagEntries + 6
	for i := 1; i <= totalEmitted; i++ {
		agent.emitDiag("warn", "desktop", fmt.Sprintf("offline-msg-%d", i), map[string]string{"idx": fmt.Sprintf("%d", i)})
	}
	agent.wsMu.Lock()
	bufLen := len(agent.offlineDiagBuf)
	agent.wsMu.Unlock()
	if bufLen != maxOfflineDiagEntries {
		t.Fatalf("offlineDiagBuf len = %d, want %d", bufLen, maxOfflineDiagEntries)
	}

	// Connect over WS and verify the 64 newest entries flush without redundant "agent ws connected".
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = agent.runWSOnce(ctx)
	}()

	select {
	case <-flushed:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for offline diag buffer flush")
	}
	cancel()
	<-done

	mu.Lock()
	got := append([]diaglog.Entry(nil), received...)
	mu.Unlock()
	if len(got) != maxOfflineDiagEntries {
		t.Fatalf("flushed %d entries, want %d", len(got), maxOfflineDiagEntries)
	}
	if got[0].Message != fmt.Sprintf("offline-msg-%d", 7) || got[len(got)-1].Message != fmt.Sprintf("offline-msg-%d", totalEmitted) {
		t.Fatalf("unexpected ring retention: first=%q last=%q", got[0].Message, got[len(got)-1].Message)
	}
	for _, e := range got {
		if e.Message == "agent ws connected" {
			t.Fatalf("unexpected redundant 'agent ws connected' diag entry")
		}
	}
}

func TestRegistryWSDisconnectLogLevel(t *testing.T) {
	t.Parallel()
	var (
		mu   sync.Mutex
		logs []diaglog.Entry
	)
	reg := NewRegistry(nil)
	reg.SetDiagLogHandler(func(nodeID, nodeName string, entries []diaglog.Entry) {
		mu.Lock()
		logs = append(logs, entries...)
		mu.Unlock()
	})

	// Idle disconnect (no active tasks) -> info.
	dummyWS1 := &wsConn{}
	reg.mu.Lock()
	reg.nodes["n-idle"] = &nodeEntry{info: NodeInfo{ID: "n-idle", Name: "IdleNode"}, ws: dummyWS1, connected: true, activeTasks: map[string]struct{}{}}
	reg.mu.Unlock()
	reg.handleWSDisconnect("n-idle", dummyWS1)

	// Busy disconnect (active task present) -> warn.
	dummyWS2 := &wsConn{}
	reg.mu.Lock()
	reg.nodes["n-busy"] = &nodeEntry{info: NodeInfo{ID: "n-busy", Name: "BusyNode"}, ws: dummyWS2, connected: true, activeTasks: map[string]struct{}{"t1": {}}}
	reg.mu.Unlock()
	reg.handleWSDisconnect("n-busy", dummyWS2)

	mu.Lock()
	defer mu.Unlock()
	if len(logs) != 2 {
		t.Fatalf("got %d diag entries, want 2: %+v", len(logs), logs)
	}
	if logs[0].Message != "node ws disconnected" || logs[0].Level != "info" || logs[0].Fields["activeTasks"] != "0" {
		t.Fatalf("idle disconnect entry unexpected: %+v", logs[0])
	}
	if logs[1].Message != "node ws disconnected" || logs[1].Level != "warn" || logs[1].Fields["activeTasks"] != "1" {
		t.Fatalf("busy disconnect entry unexpected: %+v", logs[1])
	}
}
