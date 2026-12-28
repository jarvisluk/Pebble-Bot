package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func TestPerf20261229b_NilPayloadSSEParity(t *testing.T) {
	evt := Event{
		Type:  "settings_changed",
		BotID: "bot-alpha",
	}
	suf, err := preMarshalEventSuffix(evt)
	if err != nil {
		t.Fatalf("preMarshalEventSuffix: %v", err)
	}
	wire := buildSSEFrameFromSuffix("ep1", 7, evt.Type, suf)
	idx := bytes.Index(wire, []byte("\ndata: "))
	if idx < 0 {
		t.Fatalf("missing data line: %q", string(wire))
	}
	gotJSON := bytes.TrimSuffix(wire[idx+len("\ndata: "):], []byte("\n\n"))

	wantEvt := evt
	wantEvt.Seq = 7
	refJSON, err := json.Marshal(wantEvt)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !bytes.Equal(gotJSON, refJSON) {
		t.Fatalf("mismatch:\ngot: %s\nref: %s", string(gotJSON), string(refJSON))
	}
}

func TestPerf20261229b_FormatSeedMessageLineParity(t *testing.T) {
	loc := time.FixedZone("JST", 9*3600)
	cases := []struct {
		name string
		msg  state.ChatMessage
		want string
	}{
		{
			name: "user_with_ts_and_tools",
			msg: state.ChatMessage{
				ID:        "m1",
				Role:      "user",
				CreatedAt: "2026-12-28T10:15:00Z",
				Tools:     []string{"read_file", "grep", "read_file"},
				Text:      "Please inspect the hub broadcast path.",
			},
			want: "- [12-28 19:15 JST] user [tools: read_file, grep]: Please inspect the hub broadcast path.",
		},
		{
			name: "agent_reply_no_ts",
			msg: state.ChatMessage{
				ID:   "m2",
				Role: "agent_reply",
				Text: "Done checking.",
			},
			want: "- assistant: Done checking.",
		},
		{
			name: "bot_out_with_ts",
			msg: state.ChatMessage{
				ID:        "m3",
				Role:      "bot_out",
				To:        "worker-b",
				CreatedAt: "2026-12-28T11:00:00Z",
				Text:      "Handing off task.",
			},
			want: "- [12-28 20:00 JST] assistant->worker-b: Handing off task.",
		},
		{
			name: "bot_in_with_from",
			msg: state.ChatMessage{
				ID:        "m4",
				Role:      "bot_in",
				From:      "coordinator",
				CreatedAt: "2026-12-28T11:05:00Z",
				Text:      "Status update?",
			},
			want: "- [12-28 20:05 JST] coordinator: Status update?",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatSeedMessageLineInLocation(tc.msg, loc)
			if got != tc.want {
				t.Fatalf("mismatch:\ngot:  %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestPerf20261229b_CollapseLargeFencedBlocksParity(t *testing.T) {
	bigCode := strings.Repeat("x := 1\n", 80) // 560 bytes > 320 runes
	inWithLang := "before\n```go\n" + bigCode + "```\nafter"
	wantWithLang := fmt.Sprintf("before\n```go\n[omitted %d chars of output]\n```\nafter", len(bigCode))
	if got := collapseLargeFencedBlocksForSeed(inWithLang, 320); got != wantWithLang {
		t.Fatalf("with lang mismatch:\ngot:  %q\nwant: %q", got, wantWithLang)
	}

	inNoLang := "before\n```\n" + bigCode + "```\nafter"
	wantNoLang := fmt.Sprintf("before\n```\n[omitted %d chars of output]\n```\nafter", len(bigCode))
	if got := collapseLargeFencedBlocksForSeed(inNoLang, 320); got != wantNoLang {
		t.Fatalf("no lang mismatch:\ngot:  %q\nwant: %q", got, wantNoLang)
	}

	short := "before\n```go\nfmt.Println(1)\n```\nafter"
	if got := collapseLargeFencedBlocksForSeed(short, 320); got != short {
		t.Fatalf("short mismatch:\ngot:  %q\nwant: %q", got, short)
	}
}

func TestPerf20261229b_FormatToolCountsParity(t *testing.T) {
	got := formatToolCounts([]string{"read_file", "bash", "grep"}, map[string]int{
		"read_file": 3,
		"bash":      1,
		"grep":      12,
	})
	want := []string{"read_file×3", "bash", "grep×12"}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %d want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %q want %q", i, got[i], want[i])
		}
	}
}

func TestPerf20261229b_FormatSeedWindowAndHandoffSmoke(t *testing.T) {
	msgs := makePerf20261229bSeedMsgs(12)
	block, count := formatSeedWindowWithCount("[Recent conversation window]", msgs, 1200)
	if count == 0 || !strings.HasPrefix(block, "[Recent conversation window]\n- ") {
		t.Fatalf("unexpected seed window: count=%d block=%q", count, block)
	}

	loc := time.FixedZone("JST", 9*3600)
	handoff, hCount := selectAndFormatHandoffWindow(handoffWindowOpts{
		Header:      "[Recent conversation window]",
		SessionID:   "sess_123",
		Messages:    msgs,
		TotalBefore: 40,
		MaxChars:    1200,
		Loc:         loc,
	})
	if hCount == 0 || !strings.Contains(handoff, "[Earlier context omitted:") {
		t.Fatalf("unexpected handoff window: count=%d block=%q", hCount, handoff)
	}
}

func makePerf20261229bSeedMsgs(n int) []state.ChatMessage {
	msgs := make([]state.ChatMessage, n)
	for i := 0; i < n; i++ {
		role := "user"
		if i%2 == 1 {
			role = "agent_reply"
		}
		msgs[i] = state.ChatMessage{
			ID:        fmt.Sprintf("msg_%03d", i),
			Role:      role,
			CreatedAt: "2026-12-28T10:15:00Z",
			Tools:     []string{"read_file", "bash", "grep", "read_file"},
			Text:      fmt.Sprintf("Message %d: investigating cold-start latency and SSE frame encoding overhead across hub sessions.", i),
		}
	}
	return msgs
}

func BenchmarkPerf20261229b_NilPayloadSSE(b *testing.B) {
	evt := Event{
		Type:  "settings_changed",
		BotID: "bot-alpha",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		suf, bp, err := preMarshalEventSuffixPooled(evt)
		if err != nil {
			b.Fatal(err)
		}
		wire := buildSSEFrameFromSuffix("ep1234", uint64(i+1), evt.Type, suf)
		if bp != nil {
			*bp = (*bp)[:0]
			sseSuffixBufPool.Put(bp)
		}
		if len(wire) == 0 {
			b.Fatal("empty wire")
		}
	}
}

func BenchmarkPerf20261229b_FormatSeedMessageLine(b *testing.B) {
	loc := time.FixedZone("JST", 9*3600)
	msg := state.ChatMessage{
		ID:        "m1",
		Role:      "agent_reply",
		CreatedAt: "2026-12-28T10:15:00Z",
		Tools:     []string{"read_file", "grep", "bash", "read_file"},
		Text:      "Investigating cold-start latency and SSE frame encoding overhead across hub sessions.",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if s := formatSeedMessageLineInLocation(msg, loc); len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPerf20261229b_CollapseLargeFencedBlocks(b *testing.B) {
	input := "Summary:\n```go\n" + strings.Repeat("v := compute(i)\n", 60) + "```\nDone."
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if s := collapseLargeFencedBlocksForSeed(input, 320); len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPerf20261229b_FormatSeedWindow(b *testing.B) {
	msgs := makePerf20261229bSeedMsgs(24)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if s, _ := formatSeedWindowWithCount("[Recent conversation window]", msgs, 2000); len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPerf20261229b_SelectAndFormatHandoffWindow(b *testing.B) {
	loc := time.FixedZone("JST", 9*3600)
	msgs := makePerf20261229bSeedMsgs(24)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s, _ := selectAndFormatHandoffWindow(handoffWindowOpts{
			Header:      "[Recent conversation window]",
			SessionID:   "sess_bench",
			Messages:    msgs,
			TotalBefore: 60,
			MaxChars:    2000,
			Loc:         loc,
		})
		if len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPerf20261229b_FormatToolCounts(b *testing.B) {
	order := []string{"read_file", "bash", "grep", "edit_file", "write_file"}
	counts := map[string]int{
		"read_file":  5,
		"bash":       3,
		"grep":       12,
		"edit_file":  2,
		"write_file": 1,
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if out := formatToolCounts(order, counts); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
