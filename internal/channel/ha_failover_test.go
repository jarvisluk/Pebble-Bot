package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"path/filepath"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

// TestPeerDisconnectFastConfirmTriggersHostOfflineAndReconnectCancels verifies
// that a Mesh peer disconnect triggers fast offline failover after the short
// confirmation grace (instead of stalling 120s), and that reconnecting within
// the grace window cancels the timer with zero false offline transitions.
func TestPeerDisconnectFastConfirmTriggersHostOfflineAndReconnectCancels(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")
	store, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	_ = store.GetOrCreateHostID("mac-mini")

	var pid mesh.PeerID
	copy(pid[:], []byte("acer-peer-id-test-00000000000000"))

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   stateFile,
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "acer", Label: "Acer", URL: "mesh://" + pid.String()},
			},
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: filepath.Join(dir, "workspaces", "alpha")},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	tk, err := store.CreateBotTask(state.BotTask{
		ID:         "tsk_chan_fast_1",
		BotID:      "alpha",
		Kind:       state.TaskKindWorker,
		Title:      "Acer build",
		Prompt:     "Run build",
		Status:     state.TaskStatusRunning,
		DeviceID:   "acer",
		OriginHost: "acer",
		Delivery:   state.TaskDeliverySilent,
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	srv := NewHTTPServer(h, config.HTTPConfig{})
	srv.SetPeerOfflineConfirmGrace(60 * time.Millisecond)

	// 1. Transient disconnect followed by quick reconnect cancels the timer.
	srv.schedulePeerOfflineConfirm(pid)
	shortWait := time.NewTimer(15 * time.Millisecond)
	<-shortWait.C
	srv.cancelPeerOfflineConfirmTimer(pid)
	graceWait := time.NewTimer(100 * time.Millisecond)
	<-graceWait.C

	got, ok, err := store.GetBotTask(tk.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask after cancelled disconnect: ok=%v err=%v", ok, err)
	}
	if got.Status != state.TaskStatusRunning {
		t.Fatalf("expected task to remain running when peer reconnected in grace, got %q", got.Status)
	}

	// 2. Sustained disconnect triggers fast offline failover promptly.
	srv.schedulePeerOfflineConfirm(pid)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, ok, _ = store.GetBotTask(tk.ID)
		if ok && got.Status == state.TaskStatusPausedOffline {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for fast peer offline confirm to pause task, status=%q", got.Status)
		case <-ticker.C:
		}
	}
}
