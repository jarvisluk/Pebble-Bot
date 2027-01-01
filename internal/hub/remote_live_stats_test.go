package hub

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

func TestRemoteLiveStatsTracking(t *testing.T) {
	ResetRemoteLiveStats()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "remote-alpha", Name: "Remote Alpha", Workspace: filepath.Join(tmp, "workspaces", "remote-alpha"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	// First chunk establishes turn 2.
	p1, _ := json.Marshal(LiveTurnChunkDelta{BotID: "remote-alpha", SessionID: "s1", Turn: 2, TurnID: "s1:2:t2", Chunk: "hello"})
	h.ApplyRemoteLiveEvent("peer-1", "turn_chunk", "remote-alpha", p1)

	// Stale chunk from turn 1 should be dropped and counted.
	pStale, _ := json.Marshal(LiveTurnChunkDelta{BotID: "remote-alpha", SessionID: "s1", Turn: 1, TurnID: "s1:1:t1", Chunk: "old"})
	h.ApplyRemoteLiveEvent("peer-1", "turn_chunk", "remote-alpha", pStale)

	// Turn switch to turn 3 should increment TurnSwitchResets.
	pNext, _ := json.Marshal(LiveTurnChunkDelta{BotID: "remote-alpha", SessionID: "s1", Turn: 3, TurnID: "s1:3:t3", Chunk: "new"})
	h.ApplyRemoteLiveEvent("peer-1", "turn_chunk", "remote-alpha", pNext)

	st := GetRemoteLiveStats()
	if st.ReplayCount != 3 {
		t.Fatalf("expected ReplayCount=3, got %+v", st)
	}
	if st.StaleDrops != 1 {
		t.Fatalf("expected StaleDrops=1, got %+v", st)
	}
	if st.TurnSwitchResets != 1 {
		t.Fatalf("expected TurnSwitchResets=1, got %+v", st)
	}
	if st.TotalReplayDurationNs < 0 || st.LastReplayDurationNs < 0 {
		t.Fatalf("expected non-negative replay durations: %+v", st)
	}
}
