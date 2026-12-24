package hub

import (
	"bot-hub/internal/state"
	"strings"
	"testing"
)

func TestRemoteLiveCappedAppendParity(t *testing.T) {
	chunk := "abcdefg"
	var gotStr string
	var taskEntry remoteLiveTaskEntry
	var botEntry remoteLiveBotEntry
	botEntry.state.LiveTurn = &LiveTurnStatus{}

	// Run enough iterations to wrap liveTextMaxBytes and liveInterimMaxBytes multiple times.
	total := (liveTextMaxBytes / len(chunk)) + 50
	for i := 0; i < total; i++ {
		c := chunk
		if i%10 == 0 {
			c = strings.Repeat("Z", 31)
		}
		gotStr += c
		if len(gotStr) > liveTextMaxBytes {
			gotStr = gotStr[len(gotStr)-liveTextMaxBytes:]
		}
		taskEntry.appendLiveText(c)
		botEntry.appendLiveText(c)
		botEntry.appendInterimText(c)
	}

	gotTask, _ := func() (string, bool) {
		if taskEntry.liveTextDirty {
			return string(taskEntry.liveTextBuf), true
		}
		return taskEntry.task.LiveText, false
	}()
	if gotTask != gotStr {
		t.Fatalf("task LiveText mismatch: len got=%d want=%d", len(gotTask), len(gotStr))
	}
	snap := botEntry.snapshotState()
	if snap.LiveTurn.Text != gotStr {
		t.Fatalf("bot LiveTurn.Text mismatch: len got=%d want=%d", len(snap.LiveTurn.Text), len(gotStr))
	}
	wantInterim := gotStr[len(gotStr)-liveInterimMaxBytes:]
	if snap.LiveTurn.InterimText != wantInterim {
		t.Fatalf("bot LiveTurn.InterimText mismatch: len got=%d want=%d", len(snap.LiveTurn.InterimText), len(wantInterim))
	}

	// Verify materializeText syncs both fields cleanly and leaves subsequent seed intact.
	botEntry.materializeText()
	if botEntry.state.LiveTurn.Text != gotStr {
		t.Fatalf("materializeText did not sync LiveTurn.Text")
	}
	botEntry.appendLiveText("!")
	wantNext := gotStr[1:] + "!"
	if got := botEntry.snapshotState().LiveTurn.Text; got != wantNext {
		t.Fatalf("post-materialize append mismatch: len got=%d want=%d", len(got), len(wantNext))
	}
}

func BenchmarkRemoteLiveTaskChunkAppend_Before(b *testing.B) {
	entry := &remoteLiveTaskEntry{
		originHost: "node-a",
		task: state.BotTask{
			ID:       "task-1",
			LiveText: strings.Repeat("a", liveTextMaxBytes),
		},
	}
	chunk := "streaming token chunk "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next := entry.task.LiveText + chunk
		if len(next) > liveTextMaxBytes {
			next = next[len(next)-liveTextMaxBytes:]
		}
		entry.task.LiveText = next
	}
}

func BenchmarkRemoteLiveTaskChunkAppend_After(b *testing.B) {
	entry := &remoteLiveTaskEntry{
		originHost: "node-a",
		task: state.BotTask{
			ID:       "task-1",
			LiveText: strings.Repeat("a", liveTextMaxBytes),
		},
	}
	chunk := "streaming token chunk "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entry.appendLiveText(chunk)
	}
}

func BenchmarkRemoteLiveBotChunkAppend_Before(b *testing.B) {
	lt := &LiveTurnStatus{
		Text:        strings.Repeat("a", liveTextMaxBytes),
		InterimKind: "prose",
		InterimText: strings.Repeat("b", liveInterimMaxBytes),
	}
	chunk := "streaming token chunk "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next := lt.Text + chunk
		if len(next) > liveTextMaxBytes {
			next = next[len(next)-liveTextMaxBytes:]
		}
		lt.Text = next
		nextInterim := lt.InterimText + chunk
		if len(nextInterim) > liveInterimMaxBytes {
			nextInterim = nextInterim[len(nextInterim)-liveInterimMaxBytes:]
		}
		lt.InterimText = nextInterim
	}
}

func BenchmarkRemoteLiveBotChunkAppend_After(b *testing.B) {
	entry := &remoteLiveBotEntry{
		state: RemoteBotLiveState{
			LiveTurn: &LiveTurnStatus{
				Text:        strings.Repeat("a", liveTextMaxBytes),
				InterimKind: "prose",
				InterimText: strings.Repeat("b", liveInterimMaxBytes),
			},
		},
	}
	chunk := "streaming token chunk "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		entry.appendLiveText(chunk)
		entry.appendInterimText(chunk)
	}
}
