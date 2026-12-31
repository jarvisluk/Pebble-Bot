package hub

import (
	"bot-hub/internal/config"
	"testing"
)

func TestExceedsResumeContextSafetyForModelCliff(t *testing.T) {
	t.Parallel()

	sc := &config.SessionContextConfig{
		ContextWindowTokens:     200_000,
		AutoCompactThresholdPct: 75,
	}

	tests := []struct {
		name          string
		model         string
		contextTokens int
		want          bool
	}{
		{
			name:          "haiku 5.5 above 90K cliff cap triggers safety",
			model:         "claude-haiku-5.5",
			contextTokens: 92_000,
			want:          true,
		},
		{
			name:          "haiku 5.5 below 90K cliff cap stays safe",
			model:         "claude-haiku-5.5",
			contextTokens: 85_000,
			want:          false,
		},
		{
			name:          "non-cliff sonnet 4.6 at 92K stays safe",
			model:         "claude-sonnet-4-6",
			contextTokens: 92_000,
			want:          false,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := exceedsResumeContextSafetyForModel(sc, tc.model, tc.contextTokens, 200_000)
			if got != tc.want {
				t.Fatalf("exceedsResumeContextSafetyForModel(%q, %d) = %v, want %v", tc.model, tc.contextTokens, got, tc.want)
			}
		})
	}
}

func TestBotsRemoteLiveTurnRecomputesContextWindow(t *testing.T) {
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	nowMs := initialNow.UnixMilli()

	const sessID = "sess-live-window"
	if _, err := h.store.DB().Exec(`
		INSERT INTO sessions(id, bot_id, runtime_session_id, harness, model, status, turn_count, last_context_tokens, last_context_window_tokens, created_at, last_active_at)
		VALUES (?, 'alpha', ?, 'opencode', 'claude-sonnet-4-6', 'active', 1, 10000, 200000, ?, ?)
	`, sessID, sessID, nowMs, nowMs); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:              sessID + ":2:100",
			SessionID:           sessID,
			Turn:                2,
			StartedAt:           nowMs,
			ContextTokens:       50_000,
			ContextWindowTokens: 128_000,
		},
		UpdatedAt: nowMs,
	})

	statuses, err := h.Status("alpha")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(statuses) != 1 {
		t.Fatalf("expected 1 status, got %d", len(statuses))
	}
	st := statuses[0]
	if st.Session == nil {
		t.Fatalf("expected non-nil Session")
	}
	if st.Session.LastContextTokens != 50_000 {
		t.Fatalf("LastContextTokens = %d, want 50000", st.Session.LastContextTokens)
	}
	if st.Session.LastContextWindowTokens != 128_000 {
		t.Fatalf("LastContextWindowTokens = %d, want 128000", st.Session.LastContextWindowTokens)
	}
	if st.Session.ContextWindowTokens != 128_000 {
		t.Fatalf("ContextWindowTokens = %d, want 128000", st.Session.ContextWindowTokens)
	}
}
