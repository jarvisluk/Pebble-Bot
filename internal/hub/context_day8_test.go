package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/state"
	"os"
	"strings"
	"sync"
	"testing"
)

type noopHubTimer struct{}

func (noopHubTimer) Stop() bool { return true }

func TestEvaluateCompactionGateAndCancelTimerRace(t *testing.T) {
	t.Parallel()

	lane := &botLane{
		bot: config.BotConfig{
			ID:      "bot-a",
			Harness: "claude",
			Model:   "claude-opus-5",
		},
	}
	h := &Hub{
		lanes: map[string]*botLane{
			"bot-a": lane,
		},
	}
	sess := state.SessionRecord{
		ID:                      "sess-1",
		Status:                  "active",
		TurnCount:               5,
		LastContextTokens:       50_000,
		LastContextWindowTokens: 200_000,
	}
	cfg := &config.SessionContextConfig{}

	// Verify nil-Hub guard does not panic.
	var nilHub *Hub
	_ = nilHub.evaluateCompactionGateWithLane(lane, "claude", sess, cfg)

	const iters = 200
	var wg sync.WaitGroup

	// Writer: concurrently mutate lane.bot.Model and lane.bot.ID under lanesMu.Lock().
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			h.lanesMu.Lock()
			if i%2 == 0 {
				lane.bot.Model = "claude-haiku-5.5"
				lane.bot.ID = "bot-a"
			} else {
				lane.bot.Model = "claude-opus-5"
				lane.bot.ID = "bot-b"
			}
			h.lanesMu.Unlock()
		}
	}()

	// Reader 1: repeatedly evaluate compaction gate with lane.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			_ = h.evaluateCompactionGateWithLane(lane, "claude", sess, cfg)
		}
	}()

	// Reader 2: repeatedly arm and cancel idle compact timer.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			seq := lane.compact.beginArmIdleTimer()
			lane.compact.commitArmIdleTimer(seq, noopHubTimer{}, sess.ID, &lane.sessionGen, lane.sessionGen.Load())
			_ = h.cancelIdleCompactTimer(lane, "race_test")
		}
	}()

	wg.Wait()
}

func TestCliffModelMatchesModelForWindow(t *testing.T) {
	t.Parallel()

	// Verify turn_pipeline.go derives cliffModel from modelForWindow with target.Model fallback.
	data, err := os.ReadFile("turn_pipeline.go")
	if err != nil {
		t.Fatalf("read turn_pipeline.go: %v", err)
	}
	src := string(data)
	wantSnippet := "cliffModel := strings.TrimSpace(modelForWindow)\n\t\tif cliffModel == \"\" {\n\t\t\tcliffModel = strings.TrimSpace(target.Model)\n\t\t}"
	if !strings.Contains(src, wantSnippet) {
		t.Fatalf("turn_pipeline.go missing expected cliffModel derivation from modelForWindow with target.Model fallback")
	}

	resolveCliff := func(modelForWindow, targetModel string) string {
		m := strings.TrimSpace(modelForWindow)
		if m == "" {
			m = strings.TrimSpace(targetModel)
		}
		return m
	}

	const window = 200_000
	const pct = 75

	// Distinct modelForWindow (claude-haiku-5.5, 100K cliff -> capped at 90K) vs target.Model (claude-opus-5, no cliff -> 150K).
	gotWithWindow := effectiveAutoCompactThresholdTokens(window, pct, resolveCliff("claude-haiku-5.5", "claude-opus-5"))
	if gotWithWindow != 90_000 {
		t.Fatalf("expected cliff threshold 90000 for modelForWindow=claude-haiku-5.5, got %d", gotWithWindow)
	}

	// Fallback to target.Model when modelForWindow is empty.
	gotFallbackCliff := effectiveAutoCompactThresholdTokens(window, pct, resolveCliff("   ", "claude-haiku-5.5"))
	if gotFallbackCliff != 90_000 {
		t.Fatalf("expected fallback cliff threshold 90000 for target.Model=claude-haiku-5.5, got %d", gotFallbackCliff)
	}

	gotFallbackNoCliff := effectiveAutoCompactThresholdTokens(window, pct, resolveCliff("", "claude-opus-5"))
	if gotFallbackNoCliff != 150_000 {
		t.Fatalf("expected fallback threshold 150000 for target.Model=claude-opus-5, got %d", gotFallbackNoCliff)
	}
}

func TestRemoteComputerUseOmitsSplitInstructions(t *testing.T) {
	t.Parallel()

	// Verify tasks_remote.go gates buildSplitPlacementInstructions with !isComputerUse.
	data, err := os.ReadFile("tasks_remote.go")
	if err != nil {
		t.Fatalf("read tasks_remote.go: %v", err)
	}
	src := string(data)
	wantGate := "if !isComputerUse && hasPlacement && placementRec.Decision.IsSplit()"
	if !strings.Contains(src, wantGate) {
		t.Fatalf("tasks_remote.go missing expected gate: %s", wantGate)
	}

	placementRec := taskPlacementRecord{
		Decision: execplane.PlacementDecision{
			Mode:        execplane.ModeSplitRemoteShell,
			BrainPeerID: "brain-peer",
			HandsPeerID: "hands-peer",
		},
		TargetDeviceID: "hands-peer",
	}
	if !placementRec.Decision.IsSplit() {
		t.Fatalf("expected placementRec.Decision.IsSplit() to be true")
	}

	collectSplit := func(isComputerUse, hasPlacement bool, rec taskPlacementRecord) []string {
		var parts []string
		if !isComputerUse && hasPlacement && rec.Decision.IsSplit() {
			if splitInstr := strings.TrimSpace(buildSplitPlacementInstructions(rec)); splitInstr != "" {
				parts = append(parts, splitInstr)
			}
		}
		return parts
	}

	if got := collectSplit(true, true, placementRec); len(got) != 0 {
		t.Fatalf("expected computer_use remote task to omit split instructions, got %v", got)
	}
	if got := collectSplit(false, true, placementRec); len(got) != 1 || !strings.Contains(got[0], "Split Execution") {
		t.Fatalf("expected non-computer_use split task to include split instructions, got %v", got)
	}
}
