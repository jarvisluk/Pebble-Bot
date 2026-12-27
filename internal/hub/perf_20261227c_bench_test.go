package hub

import (
	"bot-hub/internal/execplane"
	"bot-hub/internal/state"
	"testing"
)

func TestFormatCompactToolSummaryParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		tools []string
		want  string
	}{
		{"empty", nil, ""},
		{"single clean", []string{"bash"}, "bash"},
		{"whitespace collapse", []string{"  read_file   foo.go\n", "\tbash\r\n"}, "read_file foo.go, bash"},
		{"dedup", []string{"bash", "bash", "  bash  ", "edit"}, "bash, edit"},
		{"blank skipped", []string{"   ", "\t\n"}, ""},
		{"truncates many", []string{
			"tool_alpha_description_01",
			"tool_beta_description_02",
			"tool_gamma_description_03",
			"tool_delta_description_04",
			"tool_epsilon_description_05",
			"tool_zeta_description_06",
			"tool_eta_description_07",
			"tool_theta_description_08",
		}, "tool_alpha_description_01, tool_beta_description_02, tool_gamma_description_03, tool_delta_description_04, tool_epsilon_description_05, +3"},
	}
	for _, tc := range cases {
		if got := formatCompactToolSummary(tc.tools); got != tc.want {
			t.Errorf("%s: formatCompactToolSummary() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseTaskPlacementEventParity(t *testing.T) {
	t.Parallel()
	ev := state.BotTaskEvent{
		EventType: TaskEventPlacement,
		Payload: map[string]any{
			"mode":              string(execplane.ModeSplitRemoteTools),
			"brainPeerId":       "peer-brain",
			"brainPeerName":     "Mac Studio",
			"brainIsLocal":      true,
			"handsPeerId":       "peer-hands",
			"handsPeerName":     "Predator",
			"handsIsLocal":      false,
			"selectedHarness":   "claude",
			"harnessFallback":   true,
			"effectiveScore":    float64(87),
			"reason":            "gpu preference",
			"projectId":         "proj-1",
			"targetDeviceId":    "dev-1",
			"targetWorkspaceId": "ws-1",
			"targetWorkdir":     "/tmp/work",
		},
	}
	rec, ok := parseTaskPlacementEvent(ev)
	if !ok {
		t.Fatal("expected parseTaskPlacementEvent to succeed")
	}
	if rec.Decision.Mode != execplane.ModeSplitRemoteTools ||
		rec.Decision.BrainPeerID != "peer-brain" ||
		rec.Decision.BrainPeerName != "Mac Studio" ||
		!rec.Decision.BrainIsLocal ||
		rec.Decision.HandsPeerID != "peer-hands" ||
		rec.Decision.HandsPeerName != "Predator" ||
		rec.Decision.HandsIsLocal ||
		rec.Decision.SelectedHarness != "claude" ||
		!rec.Decision.HarnessFallback ||
		rec.Decision.EffectiveScore != 87 ||
		rec.Decision.Reason != "gpu preference" ||
		rec.ProjectID != "proj-1" ||
		rec.TargetDeviceID != "dev-1" ||
		rec.TargetWorkspaceID != "ws-1" ||
		rec.TargetWorkdir != "/tmp/work" {
		t.Fatalf("unexpected placement record: %+v", rec)
	}
	if _, ok := parseTaskPlacementEvent(state.BotTaskEvent{EventType: TaskEventPlacement, Payload: map[string]any{}}); ok {
		t.Fatal("expected empty mode to return false")
	}
}

func BenchmarkFormatCompactToolSummary(b *testing.B) {
	tools := []string{
		"read_file internal/hub/hub.go",
		"edit_file internal/hub/turn.go",
		"run_command go test -p=6 ./internal/hub",
		"read_file internal/harness/acp_protocol.go",
		"run_command git diff --stat",
		"edit_file internal/hub/execplane_wiring.go",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = formatCompactToolSummary(tools)
	}
}

func BenchmarkParseTaskPlacementEvent(b *testing.B) {
	ev := state.BotTaskEvent{
		EventType: TaskEventPlacement,
		Payload: map[string]any{
			"mode":              "split",
			"brainPeerId":       "peer-brain-01",
			"brainPeerName":     "MacBook Pro",
			"brainIsLocal":      true,
			"handsPeerId":       "peer-hands-02",
			"handsPeerName":     "Predator",
			"handsIsLocal":      false,
			"selectedHarness":   "claude",
			"harnessFallback":   false,
			"effectiveScore":    float64(92),
			"reason":            "prefer remote gpu host",
			"projectId":         "bot-hub",
			"targetDeviceId":    "dev-abc",
			"targetWorkspaceId": "ws-xyz",
			"targetWorkdir":     "/home/user/work",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = parseTaskPlacementEvent(ev)
	}
}
