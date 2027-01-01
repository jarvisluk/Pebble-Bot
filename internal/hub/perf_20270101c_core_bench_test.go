package hub

import (
	"bot-hub/internal/state"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func BenchmarkPerf20270101c_AppendVisibleChunk(b *testing.B) {
	chunks := make([]string, 2048)
	for i := range chunks {
		chunks[i] = fmt.Sprintf("streaming chunk %04d output text ", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run := &activeTaskRun{taskID: "t-bench", botID: "b-bench"}
		s := &taskLiveStreamer{
			run:        run,
			taskID:     "t-bench",
			botID:      "b-bench",
			toolCounts: make(map[string]int),
			toolIndex:  make(map[string]int),
		}
		s.mu.Lock()
		for _, c := range chunks {
			s.appendVisibleChunkLocked(c)
		}
		s.mu.Unlock()
		text, _ := run.liveSnapshot()
		if len(text) == 0 || len(text) > liveTextMaxBytes {
			b.Fatalf("unexpected liveText len=%d", len(text))
		}
	}
}

func BenchmarkPerf20270101c_PersistAndBroadcastBatch(b *testing.B) {
	storePath := b.TempDir() + "/state.db"
	store, err := state.NewStore(storePath)
	if err != nil {
		b.Fatalf("open state store: %v", err)
	}
	defer store.Close()

	h := &Hub{
		store:        store,
		hubEpoch:     "ep-bench",
		sseSubs:      make(map[uint64]*sseSubscription),
		eventRingCap: 256,
	}
	ops := make([]taskStreamOp, 0, 16)
	for i := 0; i < 8; i++ {
		ops = append(ops, taskStreamOp{chunk: "hello streaming chunk payload ", createdAt: int64(1700000000000 + i*2)})
		ops = append(ops, taskStreamOp{isTool: true, toolName: "read_file", tools: []string{"read_file"}, toolCount: i + 1, createdAt: int64(1700000000001 + i*2)})
	}
	s := &taskLiveStreamer{
		hub:        h,
		taskID:     "task-bench",
		botID:      "bot-bench",
		kind:       "task",
		startedAt:  1700000000000,
		toolCounts: make(map[string]int),
		toolIndex:  make(map[string]int),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.persistAndBroadcastBatch(ops)
	}
}

func BenchmarkPerf20270101c_BroadcastInternalWithMode_MultiSub(b *testing.B) {
	const numSubs = 16
	h := &Hub{
		hubEpoch:     "ep1234567890abcd",
		sseSubs:      make(map[uint64]*sseSubscription, numSubs),
		eventRingCap: 256,
	}
	subs := make([]chan SSEFrame, numSubs)
	for i := 0; i < numSubs; i++ {
		ch := make(chan SSEFrame, 16)
		dropCh := make(chan struct{})
		subs[i] = ch
		h.sseSubs[uint64(i+1)] = &sseSubscription{ch: ch, dropCh: dropCh}
	}
	h.sseSubCount.Store(int32(numSubs))

	evt := Event{
		Type:  "task_chunk",
		BotID: "bot-bench",
		Payload: taskChunkPayload{
			TaskID:    "task-bench",
			BotID:     "bot-bench",
			Kind:      "task",
			Chunk:     strings.Repeat("stream token payload ", 8),
			Seq:       1,
			CreatedAt: 1700000000000,
			StartedAt: 1700000000000,
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.broadcastInternalWithMode(evt, pushModeSkip)
		for _, ch := range subs {
			<-ch
		}
	}
	if got := h.sseSubCount.Load(); got != numSubs {
		b.Fatalf("subscribers dropped during benchmark: got %d want %d", got, numSubs)
	}
}

func TestPerf20270101c_LiveTextSnapshotConsistency(t *testing.T) {
	run := &activeTaskRun{taskID: "t-cons", botID: "b-cons"}
	h := &Hub{
		hubEpoch: "ep-test",
		sseSubs:  make(map[uint64]*sseSubscription),
	}
	s := &taskLiveStreamer{
		hub:        h,
		run:        run,
		taskID:     "t-cons",
		botID:      "b-cons",
		toolCounts: make(map[string]int),
		toolIndex:  make(map[string]int),
		writerWake: make(chan struct{}, 1),
		writerDone: make(chan struct{}),
	}
	go s.writerLoop()

	stopReader := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		var prevLen int
		for {
			select {
			case <-stopReader:
				return
			default:
				txt, _ := run.liveSnapshot()
				if len(txt) < prevLen {
					t.Errorf("liveText shrank unexpectedly: %d < %d", len(txt), prevLen)
					return
				}
				if !utf8.ValidString(txt) {
					t.Errorf("liveText contains invalid UTF-8 at len=%d", len(txt))
					return
				}
				prevLen = len(txt)
			}
		}
	}()

	s.AppendText("hello")
	if got, _ := run.liveSnapshot(); got != "hello" {
		t.Fatalf("expected immediate snapshot 'hello', got %q", got)
	}
	s.RecordTool("read_file")
	s.AppendText("world")
	if got, tools := run.liveSnapshot(); got != "hello\nworld" || len(tools) != 1 || tools[0] != "read_file" {
		t.Fatalf("unexpected snapshot after tool+text: text=%q tools=%v", got, tools)
	}

	// Fill past liveTextMaxBytes with multi-byte UTF-8 runes.
	multi := strings.Repeat("你", 100) // 300 bytes
	for i := 0; i < (liveTextMaxBytes/len(multi))+10; i++ {
		s.AppendText(multi)
	}
	got, _ := run.liveSnapshot()
	if len(got) > liveTextMaxBytes {
		t.Fatalf("liveText exceeded cap: len=%d > %d", len(got), liveTextMaxBytes)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("liveText invalid UTF-8 after cap truncation, len=%d", len(got))
	}

	close(stopReader)
	readerWG.Wait()

	s.Close()
	if got, tools := run.liveSnapshot(); got != "" || len(tools) != 0 {
		t.Fatalf("expected cleared live state after Close, got text=%q tools=%v", got, tools)
	}
}

func TestPerf20270101c_BroadcastOrderAndSSESubs(t *testing.T) {
	h := &Hub{
		hubEpoch:     "ep-order",
		sseSubs:      make(map[uint64]*sseSubscription),
		eventRingCap: 128,
	}
	ch := make(chan SSEFrame, 256)
	dropCh := make(chan struct{})
	h.subsMu.Lock()
	h.sseSubs[1] = &sseSubscription{ch: ch, dropCh: dropCh}
	h.sseSubCount.Store(1)
	h.subsMu.Unlock()

	const senders = 4
	const perSender = 25
	var wg sync.WaitGroup
	for g := 0; g < senders; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perSender; i++ {
				h.broadcastInternalWithMode(Event{
					Type:  "task_chunk",
					BotID: "bot-order",
					Payload: taskChunkPayload{
						TaskID:    "task-order",
						BotID:     "bot-order",
						Kind:      "task",
						Chunk:     fmt.Sprintf("g%d-i%d", id, i),
						CreatedAt: 1700000000000,
						StartedAt: 1700000000000,
					},
				}, pushModeSkip)
			}
		}(g)
	}
	wg.Wait()

	const total = senders * perSender
	var prevSeq uint64
	for i := 0; i < total; i++ {
		select {
		case frame := <-ch:
			if frame.Seq != prevSeq+1 {
				t.Fatalf("out-of-order SSE frame at %d: got seq=%d, want %d", i, frame.Seq, prevSeq+1)
			}
			prevSeq = frame.Seq
			wantPrefix := fmt.Sprintf("id: ep-order:%d\nevent: task_chunk\ndata: {\"seq\":%d,", frame.Seq, frame.Seq)
			if !strings.HasPrefix(string(frame.Wire), wantPrefix) {
				t.Fatalf("unexpected frame wire prefix: got %q, want prefix %q", string(frame.Wire), wantPrefix)
			}
		default:
			t.Fatalf("missing SSE frame %d/%d", i+1, total)
		}
	}
}

func TestPerf20270101c_TaskEventPayloadJSON(t *testing.T) {
	toolMap, err := json.Marshal(map[string]any{"tool": "read_file"})
	if err != nil {
		t.Fatal(err)
	}
	toolStruct, err := json.Marshal(taskEventToolPayload{Tool: "read_file"})
	if err != nil {
		t.Fatal(err)
	}
	if string(toolStruct) != string(toolMap) {
		t.Fatalf("tool payload mismatch: struct=%s map=%s", toolStruct, toolMap)
	}
	chunkMap, err := json.Marshal(map[string]any{"chunk": "hello\nworld"})
	if err != nil {
		t.Fatal(err)
	}
	chunkStruct, err := json.Marshal(taskEventChunkPayload{Chunk: "hello\nworld"})
	if err != nil {
		t.Fatal(err)
	}
	if string(chunkStruct) != string(chunkMap) {
		t.Fatalf("chunk payload mismatch: struct=%s map=%s", chunkStruct, chunkMap)
	}
}
