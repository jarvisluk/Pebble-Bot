package harness

import (
	"reflect"
	"testing"
)

func BenchmarkPerf20261228aAgyHelpers(b *testing.B) {
	raw := "Fetching available models...\n" +
		"claude-sonnet-4-6  Claude Sonnet 4.6\n" +
		"claude-opus-4-6    Claude Opus 4.6\n" +
		"gemini-3-pro       Gemini 3 Pro\n" +
		"gemini-3-flash     Gemini 3 Flash\n"
	opts := map[string]string{ModelOptionIDEffort: "high"}
	b.ReportAllocs()
	for b.Loop() {
		_ = agyStreamEffortArg(opts)
		_, _ = parseAgyModelList(raw)
	}
}

func TestPerf20261228aAgyHelpers(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"HIGH", "high"},
		{" medium ", "medium"},
		{"XHigh", "xhigh"},
		{"invalid", ""},
	} {
		if got := agyStreamEffortArg(map[string]string{ModelOptionIDEffort: tc.in}); got != tc.want {
			t.Fatalf("agyStreamEffortArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	list, names := parseAgyModelList("Fetching available models...\r\nclaude-sonnet-4-6  Claude Sonnet 4.6\nclaude-sonnet-4-6 Duplicate\ngemini-3-pro\n")
	if !reflect.DeepEqual(list, []string{"claude-sonnet-4-6", "gemini-3-pro"}) {
		t.Fatalf("list = %v", list)
	}
	if names["claude-sonnet-4-6"] != "Claude Sonnet 4.6" {
		t.Fatalf("names = %v", names)
	}
}
