package push

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func findNextFenceBaseline(s string, from int) int {
	n := len(s)
	for i := from; i+2 < n; i++ {
		if (s[i] == '`' && s[i+1] == '`' && s[i+2] == '`') ||
			(s[i] == '~' && s[i+1] == '~' && s[i+2] == '~') {
			return i
		}
	}
	return -1
}

func appendRecentToolBaseline(list []string, tool string) []string {
	t := compactPreview(tool, 32)
	if t == "" || len(list) > 0 && list[len(list)-1] == t {
		return list
	}
	if list = append(list, t); len(list) > maxRecentTools {
		list = append([]string(nil), list[len(list)-maxRecentTools:]...)
	}
	return list
}

func buildAlertDedupKeyBaseline(kind, collapseID, botID, target string, alert APSAlert) string {
	parts := [7]string{
		strings.TrimSpace(kind),
		strings.TrimSpace(collapseID),
		strings.TrimSpace(botID),
		strings.TrimSpace(target),
		strings.TrimSpace(alert.Title),
		strings.TrimSpace(alert.Subtitle),
		strings.TrimSpace(alert.Body),
	}
	total := 7
	for _, p := range parts {
		total += len(p)
	}
	var sum [sha256.Size]byte
	if total <= 512 {
		var stackBuf [512]byte
		buf := stackBuf[:0]
		for _, p := range parts {
			buf = append(buf, p...)
			buf = append(buf, 0)
		}
		sum = sha256.Sum256(buf)
	} else {
		h := sha256.New()
		var zero [1]byte
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write(zero[:])
		}
		h.Sum(sum[:0])
	}
	return hex.EncodeToString(sum[:12])
}

func TestR16ParityPushHelpers(t *testing.T) {
	fenceCases := []string{
		"no code fences here at all",
		"intro text\n```go\nfmt.Println()\n```\noutro",
		"intro text\n~~~bash\nls\n~~~",
		"~~~first then ```second",
		"```first then ~~~second",
	}
	for _, tc := range fenceCases {
		if got, want := findNextFence(tc, 0), findNextFenceBaseline(tc, 0); got != want {
			t.Fatalf("findNextFence(%q) = %d, want %d", tc, got, want)
		}
	}

	var gotList, wantList []string
	for _, tool := range []string{"read_file", "edit_file", "run_command", "batch_search", "write_file", "run_checks", "git_commit"} {
		gotList = appendRecentTool(gotList, tool)
		wantList = appendRecentToolBaseline(wantList, tool)
		if len(gotList) != len(wantList) {
			t.Fatalf("len mismatch: %v vs %v", gotList, wantList)
		}
		for i := range gotList {
			if gotList[i] != wantList[i] {
				t.Fatalf("appendRecentTool mismatch at %d: %v vs %v", i, gotList, wantList)
			}
		}
	}

	alert := APSAlert{Title: "Pebble", Subtitle: "Approval", Body: "Needs confirmation"}
	if got, want := buildAlertDedupKey("takeover", "item-1", "bot-1", "target-1", alert), buildAlertDedupKeyBaseline("takeover", "item-1", "bot-1", "target-1", alert); got != want {
		t.Fatalf("buildAlertDedupKey = %q, want %q", got, want)
	}
}

func BenchmarkR16FindNextFence(b *testing.B) {
	text := strings.Repeat("The build succeeded with zero warnings and all checks passed. ", 32)
	b.Run("Baseline_ByteLoop", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = findNextFenceBaseline(text, 0)
		}
	})
	b.Run("Optimized_SIMDIndex", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = findNextFence(text, 0)
		}
	})
}

func BenchmarkR16AppendRecentTool(b *testing.B) {
	tools := []string{"read_file", "edit_file", "run_command", "batch_search", "write_file", "run_checks"}
	b.Run("Baseline_ReallocSlice", func(b *testing.B) {
		b.ReportAllocs()
		list := []string{"a", "b", "c", "d", "e"}
		for i := 0; i < b.N; i++ {
			list = appendRecentToolBaseline(list, tools[i%len(tools)])
		}
	})
	b.Run("Optimized_InPlaceShift", func(b *testing.B) {
		b.ReportAllocs()
		list := []string{"a", "b", "c", "d", "e"}
		for i := 0; i < b.N; i++ {
			list = appendRecentTool(list, tools[i%len(tools)])
		}
	})
}

func BenchmarkR16BuildAlertDedupKey(b *testing.B) {
	alert := APSAlert{Title: "Pebble", Subtitle: "Approval", Body: "Needs confirmation"}
	b.Run("Baseline_HexEncodeToString", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = buildAlertDedupKeyBaseline("takeover", "item-42", "bot-main", "target-1", alert)
		}
	})
	b.Run("Optimized_StackHex", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = buildAlertDedupKey("takeover", "item-42", "bot-main", "target-1", alert)
		}
	})
}
