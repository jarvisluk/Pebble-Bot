package state

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/eventlog"
)

func TestStoreOpenEventLogKeyPersistenceAndPermissions(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "hub.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	b1, err := st.OpenEventLog(WithEventLogOriginHost("mac-studio"))
	if err != nil {
		t.Fatalf("OpenEventLog 1: %v", err)
	}
	peer1 := b1.Log().PeerID()
	if err := b1.Close(); err != nil {
		t.Fatalf("Close bridge 1: %v", err)
	}

	keyPath := filepath.Join(dir, eventLogKeyFilename)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected key permissions 0600, got %o", info.Mode().Perm())
	}

	b2, err := st.OpenEventLog()
	if err != nil {
		t.Fatalf("OpenEventLog 2: %v", err)
	}
	defer b2.Close()
	peer2 := b2.Log().PeerID()
	if peer2 != peer1 {
		t.Fatalf("peer identity did not persist across reopen: got %x want %x", peer2[:4], peer1[:4])
	}
	if b2.Log().DBPath() != filepath.Join(dir, eventLogDBFilename) {
		t.Fatalf("unexpected eventlog db path: %q", b2.Log().DBPath())
	}
}

func TestEventLogBridgeSyncMessagesAndTaskEventsWithOriginHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dirA := t.TempDir()
	dirB := t.TempDir()
	storeA, err := NewStore(filepath.Join(dirA, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()

	storeB, err := NewStore(filepath.Join(dirB, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()

	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("host-alpha"))
	if err != nil {
		t.Fatalf("OpenEventLog A: %v", err)
	}
	defer bridgeA.Close()

	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("host-beta"))
	if err != nil {
		t.Fatalf("OpenEventLog B: %v", err)
	}
	defer bridgeB.Close()

	// Peer A records an older chat message and a task event.
	tOld := time.Now().UTC().Add(-5 * time.Second).Format(FixedWidthUTCFormat)
	msgA, evMsgA, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:        "msg_alpha_001",
		BotID:     "assistant",
		Role:      "user",
		Text:      "hello from alpha",
		CreatedAt: tOld,
	})
	if err != nil {
		t.Fatalf("AppendAndRecordMessage A: %v", err)
	}
	if msgA.OriginHost != "host-alpha" || evMsgA.Kind != EventKindMsgAppended {
		t.Fatalf("unexpected msgA/event: msg=%+v evKind=%s", msgA, evMsgA.Kind)
	}

	_, evTaskA, err := bridgeA.AppendAndRecordTaskEvent(ctx, "tsk_sync_1", "assistant", TaskEventStatus, map[string]any{
		"status": TaskStatusRunning,
		"step":   1,
	})
	if err != nil {
		t.Fatalf("AppendAndRecordTaskEvent A: %v", err)
	}
	if evTaskA.Kind != EventKindTaskEvent {
		t.Fatalf("unexpected task event kind: %s", evTaskA.Kind)
	}

	// Peer B records a newer chat message locally before syncing.
	tNew := time.Now().UTC().Format(FixedWidthUTCFormat)
	if _, _, err := bridgeB.AppendAndRecordMessage(ctx, ChatMessage{
		ID:        "msg_beta_002",
		BotID:     "assistant",
		Role:      "assistant",
		Text:      "reply from beta",
		CreatedAt: tNew,
	}); err != nil {
		t.Fatalf("AppendAndRecordMessage B: %v", err)
	}

	// Reconcile A <-> B over net.Pipe().
	cA, cB := net.Pipe()
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cA.Close()
		_, errA = bridgeA.Log().Reconcile(ctx, cA, bridgeB.Log().PeerID())
	}()
	go func() {
		defer wg.Done()
		defer cB.Close()
		_, errB = bridgeB.Log().Reconcile(ctx, cB, bridgeA.Log().PeerID())
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("Reconcile failed: errA=%v errB=%v", errA, errB)
	}

	// Replay messages on Peer B: imports msg_alpha_001 preserving OriginHost="host-alpha".
	replayMsgRes, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("ReplayMessages B: %v", err)
	}
	if replayMsgRes.EventsRead != 2 || replayMsgRes.Imported != 1 {
		t.Fatalf("unexpected ReplayMessages result: %+v", replayMsgRes)
	}

	// Idempotent second replay imports 0 duplicates.
	replayMsgRes2, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	if err != nil || replayMsgRes2.Imported != 0 {
		t.Fatalf("second ReplayMessages should import 0, got %+v err=%v", replayMsgRes2, err)
	}

	// Verify chronological ordering in state.Store (older alpha message precedes newer beta message).
	msgsB, err := storeB.ListMessages("assistant", 10)
	if err != nil {
		t.Fatalf("ListMessages B: %v", err)
	}
	if len(msgsB) != 2 {
		t.Fatalf("expected 2 messages on B, got %d", len(msgsB))
	}
	if msgsB[0].ID != "msg_alpha_001" || msgsB[0].OriginHost != "host-alpha" {
		t.Fatalf("expected first message to be msg_alpha_001 from host-alpha, got %+v", msgsB[0])
	}
	if msgsB[1].ID != "msg_beta_002" || msgsB[1].OriginHost != "host-beta" {
		t.Fatalf("expected second message to be msg_beta_002 from host-beta, got %+v", msgsB[1])
	}

	// Replay task events on Peer B: imports tsk_sync_1 preserving OriginHost="host-alpha".
	replayTaskRes, err := bridgeB.ReplayTaskEvents(ctx, "tsk_sync_1", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("ReplayTaskEvents B: %v", err)
	}
	if replayTaskRes.EventsRead != 1 || replayTaskRes.Imported != 1 {
		t.Fatalf("unexpected ReplayTaskEvents result: %+v", replayTaskRes)
	}
	if len(replayTaskRes.Events) != 1 || replayTaskRes.Events[0].OriginHost != "host-alpha" {
		t.Fatalf("expected OriginHost=host-alpha on replayed task event, got %+v", replayTaskRes.Events)
	}

	// Second task replay must be idempotent (0 duplicates inserted into bot_task_events).
	replayTaskRes2, err := bridgeB.ReplayTaskEvents(ctx, "tsk_sync_1", eventlog.HLC{}, 0)
	if err != nil || replayTaskRes2.Imported != 0 {
		t.Fatalf("second ReplayTaskEvents should import 0, got %+v err=%v", replayTaskRes2, err)
	}
	taskEvsB, err := storeB.ListBotTaskEvents("tsk_sync_1", 0, 10)
	if err != nil || len(taskEvsB) != 1 {
		t.Fatalf("expected 1 persisted bot_task_event on B, got %d (err=%v)", len(taskEvsB), err)
	}
	payloadMap, ok := taskEvsB[0].Payload.(map[string]any)
	if !ok || payloadMap["originHost"] != "host-alpha" {
		t.Fatalf("expected originHost preserved in replayed task event payload, got %#v", taskEvsB[0].Payload)
	}
}

func TestStoreOpenEventLogInMemory(t *testing.T) {
	ctx := context.Background()
	st, err := NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore :memory:: %v", err)
	}
	defer st.Close()

	bridge, err := st.OpenEventLog()
	if err != nil {
		t.Fatalf("OpenEventLog :memory:: %v", err)
	}
	defer bridge.Close()

	if bridge.OriginHost() == "" {
		t.Fatal("expected non-empty default OriginHost")
	}
	if _, _, err := bridge.AppendAndRecordMessage(ctx, ChatMessage{
		BotID: "bot1",
		Role:  "user",
		Text:  "in-memory hello",
	}); err != nil {
		t.Fatalf("AppendAndRecordMessage :memory:: %v", err)
	}
}

func TestEventLogBridgeTaskEventSelfReplayNoDuplicate(t *testing.T) {
	ctx := context.Background()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	bridge, err := st.OpenEventLog(WithEventLogOriginHost("host-self"))
	if err != nil {
		t.Fatalf("OpenEventLog: %v", err)
	}
	defer bridge.Close()

	if _, _, err := bridge.AppendAndRecordTaskEvent(ctx, "tsk_self_1", "assistant", TaskEventStatus, map[string]any{
		"status": TaskStatusRunning,
	}); err != nil {
		t.Fatalf("AppendAndRecordTaskEvent: %v", err)
	}

	res, err := bridge.ReplayTaskEvents(ctx, "tsk_self_1", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("ReplayTaskEvents self: %v", err)
	}
	if res.EventsRead != 1 || res.Imported != 0 {
		t.Fatalf("expected EventsRead=1 Imported=0 on self-replay, got %+v", res)
	}
	evs, err := st.ListBotTaskEvents("tsk_self_1", 0, 10)
	if err != nil {
		t.Fatalf("ListBotTaskEvents: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("expected exactly 1 bot_task_events row after self-replay, got %d", len(evs))
	}
}
