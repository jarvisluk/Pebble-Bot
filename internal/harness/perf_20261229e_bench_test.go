package harness

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func BenchmarkPerf20261229e_RPCMuxReadLoopFastDelta(b *testing.B) {
	line := []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"hello world "}}}}`)
	lp := &lineProc{lines: make(chan []byte, 128), stderr: &tailWriter{}}
	var received atomic.Int64
	mux := newRPCMux(lp, "acp", nil, nil, nil)
	mux.SetFastDelta(func(kind string, isThought bool, messageID, text string) bool {
		received.Add(1)
		return true
	})
	mux.Start()

	stopContender := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stopContender:
				return
			default:
				_ = mux.HasPending()
			}
		}
	}()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lp.lines <- line
	}
	close(lp.lines)
	<-mux.Done()
	b.StopTimer()
	close(stopContender)
	wg.Wait()
	if received.Load() != int64(b.N) {
		b.Fatalf("received %d != b.N %d", received.Load(), b.N)
	}
}

func BenchmarkPerf20261229e_RPCMuxReadLoopResponse(b *testing.B) {
	respLines := make([][]byte, 64)
	for i := range respLines {
		respLines[i] = []byte(`{"jsonrpc":"2.0","id":` + strconv.Itoa(i+1) + `,"result":{"ok":true}}`)
	}
	lp := &lineProc{lines: make(chan []byte, 64), stderr: &tailWriter{}}
	mux := newRPCMux(lp, "acp", nil, nil, nil)
	ch := make(chan rpcResponse, 1)
	mux.Start()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := int64(i%len(respLines) + 1)
		mux.mu.Lock()
		mux.pending[id] = rpcPendingWaiter{ch: ch, method: "test/ping"}
		mux.mu.Unlock()
		lp.lines <- respLines[id-1]
		<-ch
	}
	b.StopTimer()
	close(lp.lines)
	<-mux.Done()
}

func BenchmarkPerf20261229e_RPCIDParseBaseline(b *testing.B) {
	raw := json.RawMessage(` 123456 `)
	var sink int64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := strings.TrimSpace(string(raw))
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			b.Fatal(err)
		}
		sink += v
	}
	_ = sink
}

func BenchmarkPerf20261229e_RPCIDParseFast(b *testing.B) {
	raw := json.RawMessage(` 123456 `)
	var sink int64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, ok := parseFastRPCID(raw)
		if !ok {
			b.Fatal("expected ok")
		}
		sink += v
	}
	_ = sink
}

func TestPerf20261229e_ParseFastRPCID(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{raw: `0`, want: 0, ok: true},
		{raw: `42`, want: 42, ok: true},
		{raw: `  123456  `, want: 123456, ok: true},
		{raw: "\t\r\n-7\n", want: -7, ok: true},
		{raw: `999999999999999999`, want: 999999999999999999, ok: true},
		{raw: `9223372036854775807`, want: 9223372036854775807, ok: true},
		{raw: `-9223372036854775808`, want: -9223372036854775808, ok: true},
		{raw: `9223372036854775808`, ok: false},
		{raw: `-`, ok: false},
		{raw: ``, ok: false},
		{raw: `   `, ok: false},
		{raw: `null`, ok: false},
		{raw: `"42"`, ok: false},
		{raw: `12abc`, ok: false},
	}
	for _, tc := range cases {
		got, ok := parseFastRPCID(json.RawMessage(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseFastRPCID(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPerf20261229e_RPCMuxAtomicCallbacks(t *testing.T) {
	line := []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"chunk"}}}}`)
	lp := &lineProc{lines: make(chan []byte, 64), stderr: &tailWriter{}}
	var fastHits atomic.Int64
	mux := newRPCMux(lp, "acp", nil, nil, nil)
	mux.SetInitProbe(func([]byte) error { return nil })
	mux.SetFastDelta(func(kind string, isThought bool, messageID, text string) bool {
		fastHits.Add(1)
		return true
	})
	mux.Start()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			mux.SetInitProbe(func([]byte) error { return nil })
			mux.SetFastDelta(func(kind string, isThought bool, messageID, text string) bool {
				fastHits.Add(1)
				return true
			})
			_ = mux.HasPending()
		}
	}()

	for i := 0; i < 200; i++ {
		lp.lines <- line
	}
	<-done
	close(lp.lines)
	<-mux.Done()
	mux.SetInitProbe(nil)
	mux.SetFastDelta(nil)
	if fastHits.Load() != 200 {
		t.Fatalf("expected 200 fast delta hits, got %d", fastHits.Load())
	}
}
