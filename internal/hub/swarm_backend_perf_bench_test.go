package hub

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func coalesceTaskStreamOpsBefore(ops []taskStreamOp) []taskStreamOp {
	if len(ops) <= 1 {
		return ops
	}
	out := make([]taskStreamOp, 0, len(ops))
	for _, op := range ops {
		if !op.isTool && len(out) > 0 && !out[len(out)-1].isTool {
			out[len(out)-1].chunk += op.chunk
			out[len(out)-1].createdAt = op.createdAt
			continue
		}
		out = append(out, op)
	}
	return out
}

func TestCoalesceTaskStreamOpsParity(t *testing.T) {
	ops := []taskStreamOp{
		{chunk: "a", createdAt: 1},
		{chunk: "b", createdAt: 2},
		{chunk: "c", createdAt: 3},
		{isTool: true, toolName: "read_file", createdAt: 4},
		{chunk: "d", createdAt: 5},
		{chunk: "e", createdAt: 6},
	}
	got := coalesceTaskStreamOps(ops)
	want := coalesceTaskStreamOpsBefore(ops)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("coalesceTaskStreamOps mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestTaskLiveStreamerIncrementalToolsParity(t *testing.T) {
	h := &Hub{}
	s := h.newTaskLiveStreamer(&state.BotTask{ID: "task-1", BotID: "bot-1", Kind: "subagent"}, "")
	seq := []string{"read_file", "grep", "read_file", "edit_file", "read_file", "grep"}
	for _, tool := range seq {
		s.RecordTool(tool)
	}
	got := s.Close()
	want := formatToolCounts(s.toolOrder, s.toolCounts)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("taskLiveStreamer tools mismatch: got %v, want %v", got, want)
	}
}

func BenchmarkCoalesceTaskStreamOps_Before(b *testing.B) {
	ops := make([]taskStreamOp, 200)
	chunk := strings.Repeat("x", 128)
	for i := range ops {
		ops[i] = taskStreamOp{chunk: chunk, createdAt: int64(i)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coalesceTaskStreamOpsBefore(ops)
	}
}

func BenchmarkCoalesceTaskStreamOps_After(b *testing.B) {
	ops := make([]taskStreamOp, 200)
	chunk := strings.Repeat("x", 128)
	for i := range ops {
		ops[i] = taskStreamOp{chunk: chunk, createdAt: int64(i)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = coalesceTaskStreamOps(ops)
	}
}

func BenchmarkTaskLiveStreamerAppendTextCapped_Before(b *testing.B) {
	run := &activeTaskRun{}
	var liveTextBuf strings.Builder
	liveTextBuf.WriteString(strings.Repeat("a", liveTextMaxBytes))
	formattedTools := []string{"read_file×3", "grep×2", "edit_file"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		run.setLiveState(liveTextBuf.String(), formattedTools)
	}
}

func BenchmarkTaskLiveStreamerAppendTextCapped_After(b *testing.B) {
	h := &Hub{}
	run := &activeTaskRun{}
	s := &taskLiveStreamer{
		hub:            h,
		run:            run,
		taskID:         "task-bench",
		botID:          "bot-bench",
		startedAt:      time.Now().UnixMilli(),
		toolCounts:     map[string]int{"read_file": 3, "grep": 2, "edit_file": 1},
		toolOrder:      []string{"read_file", "grep", "edit_file"},
		formattedTools: []string{"read_file×3", "grep×2", "edit_file"},
		writerWake:     make(chan struct{}, 1),
		writerDone:     make(chan struct{}),
	}
	s.liveTextBuf.WriteString(strings.Repeat("a", liveTextMaxBytes))
	s.lastFlush = time.Now()
	chunk := "streaming token chunk "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.AppendText(chunk)
		s.mu.Lock()
		s.pending = s.pending[:0]
		s.lastFlush = time.Now()
		s.mu.Unlock()
	}
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
}

func BenchmarkTaskLiveStreamerRecordTool_Before(b *testing.B) {
	names := make([]string, 32)
	for i := range names {
		names[i] = fmt.Sprintf("tool_%d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var toolOrder []string
		toolCounts := make(map[string]int)
		var formatted []string
		for j := 0; j < 64; j++ {
			name := names[j%len(names)]
			if toolCounts[name] == 0 {
				toolOrder = append(toolOrder, name)
			}
			toolCounts[name]++
			formatted = formatToolCounts(toolOrder, toolCounts)
		}
		_ = formatted
	}
}

func BenchmarkTaskLiveStreamerRecordTool_After(b *testing.B) {
	h := &Hub{}
	names := make([]string, 32)
	for i := range names {
		names[i] = fmt.Sprintf("tool_%d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := &taskLiveStreamer{
			hub:        h,
			taskID:     "task-bench",
			botID:      "bot-bench",
			startedAt:  1000,
			toolCounts: make(map[string]int),
			toolIndex:  make(map[string]int),
			writerWake: make(chan struct{}, 1),
			writerDone: make(chan struct{}),
		}
		for j := 0; j < 64; j++ {
			s.RecordTool(names[j%len(names)])
		}
	}
}
