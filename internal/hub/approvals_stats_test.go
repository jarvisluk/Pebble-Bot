package hub

import (
	"path/filepath"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

func TestUpdateApprovalStatsTracking(t *testing.T) {
	ResetUpdateApprovalStats()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "workspaces", "alpha"), Harness: "fake"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	// Error case: missing caller bot ID.
	if _, err := h.CreateUpdateApproval(UpdateApprovalRequest{}); err == nil {
		t.Fatalf("expected error for missing caller bot ID")
	}

	// First approval succeeds, second supersedes first.
	p1, err := h.CreateUpdateApproval(UpdateApprovalRequest{CallerBotID: "alpha", TargetVersion: "0.3.271", HostID: "host-a"})
	tbMust(t, err)
	p2, err := h.CreateUpdateApproval(UpdateApprovalRequest{CallerBotID: "alpha", TargetVersion: "0.3.272", HostID: "host-a"})
	tbMust(t, err)
	<-p1.Done

	// Reply immediately to second approval.
	_, err = h.ReplyApproval(p2.ID, "allow_once", UpdateApprovalOptionImmediate, "")
	tbMust(t, err)
	<-p2.Done

	// Third approval rejected.
	p3, err := h.CreateUpdateApproval(UpdateApprovalRequest{CallerBotID: "alpha", TargetVersion: "0.3.273", HostID: "host-a"})
	tbMust(t, err)
	_, err = h.ReplyApproval(p3.ID, "reject", "reject", "no")
	tbMust(t, err)
	<-p3.Done

	st := GetUpdateApprovalStats()
	if st.CreateCalls != 4 || st.CreateSuccess != 3 || st.CreateErrors != 1 {
		t.Fatalf("unexpected create stats: %+v", st)
	}
	if st.SupersededCount != 1 {
		t.Fatalf("expected SupersededCount=1, got %+v", st)
	}
	if st.AllowImmediate != 1 || st.Rejected != 1 || st.ResolveCount < 3 {
		t.Fatalf("unexpected resolve stats: %+v", st)
	}
	if st.TotalCreateDurationNs < 0 {
		t.Fatalf("expected non-negative create duration: %+v", st)
	}
}
