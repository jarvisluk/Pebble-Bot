package state

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/blake2b"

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

func TestIsSafeMediaBlobID(t *testing.T) {
	if !IsSafeMediaBlobID("med_100_aabbcc.png") || !IsSafeMediaBlobID("med_42_01ff") {
		t.Fatal("expected valid media IDs to be accepted")
	}
	for _, bad := range []string{
		"",
		"../hub.db",
		"state/hub.db",
		".env",
		"state/media/../hub.db",
		"state/media/med_1_ab.png",
		"med_1_a/evil.png",
		"med_1_ab.png ",
		"../med_1_ab.png",
	} {
		if IsSafeMediaBlobID(bad) {
			t.Errorf("expected IsSafeMediaBlobID(%q) == false", bad)
		}
	}
}

func TestEventLogBridgeRecordAndReplayMediaBlobs(t *testing.T) {
	ctx := context.Background()

	dirA := t.TempDir()
	storeA, err := NewStore(filepath.Join(dirA, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeA.Close()

	_, privA, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	logA, err := eventlog.Open(filepath.Join(dirA, "eventlog.db"), privA)
	if err != nil {
		t.Fatal(err)
	}
	defer logA.Close()

	bridgeA := NewEventLogBridge(storeA, logA, "host-a")
	mediaDirA := filepath.Join(dirA, "media")
	if err := os.MkdirAll(mediaDirA, 0o755); err != nil {
		t.Fatal(err)
	}

	pngBytes := []byte("\x89PNG\r\n\x1a\npayload-media-1")
	mediaFile := filepath.Join(mediaDirA, "med_100_aabbcc.png")
	if err := os.WriteFile(mediaFile, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	if ev, recorded, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_999_aa99bb.png"}); err != nil || recorded || ev.ID != ([32]byte{}) {
		t.Fatalf("missing file should skip cleanly, got ev=%+v recorded=%v err=%v", ev, recorded, err)
	}

	if _, _, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "../hub.db"}); err == nil {
		t.Fatal("expected unsafe media ID error")
	}

	if runtime.GOOS != "windows" {
		linkPath := filepath.Join(mediaDirA, "med_101_cc11dd.png")
		if err := os.Symlink(filepath.Join(dirA, "hub.db"), linkPath); err == nil {
			if _, _, serr := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_101_cc11dd.png"}); serr == nil {
				t.Fatal("expected symlink media file to be rejected")
			}
		}
	}

	ev1, rec1, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_100_aabbcc.png", MimeType: "image/png"})
	if err != nil || !rec1 || ev1.Kind != EventKindMediaBlob {
		t.Fatalf("first RecordMediaBlob failed: rec=%v err=%v", rec1, err)
	}
	_, rec2, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_100_aabbcc.png", MimeType: "image/png"})
	if err != nil || rec2 {
		t.Fatalf("expected second RecordMediaBlob to deduplicate, rec=%v err=%v", rec2, err)
	}

	dirB := t.TempDir()
	storeB, err := NewStore(filepath.Join(dirB, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	_, privB, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	logB, err := eventlog.Open(filepath.Join(dirB, "eventlog.db"), privB)
	if err != nil {
		t.Fatal(err)
	}
	defer logB.Close()

	bridgeB := NewEventLogBridge(storeB, logB, "host-b")

	c1, c2 := net.Pipe()
	errCh := make(chan error, 2)
	go func() {
		_, rerr := logA.Reconcile(ctx, c1, logB.PeerID())
		_ = c1.Close()
		errCh <- rerr
	}()
	go func() {
		_, rerr := logB.Reconcile(ctx, c2, logA.PeerID())
		_ = c2.Close()
		errCh <- rerr
	}()
	for i := 0; i < 2; i++ {
		if rerr := <-errCh; rerr != nil {
			t.Fatalf("reconcile: %v", rerr)
		}
	}

	evilPayload, _ := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID: "../hub.db",
		Data:     []byte(`{"mediaId":"../hub.db","blobHash":"` + hex.EncodeToString(make([]byte, 32)) + `"}`),
	})
	if _, err := logB.AppendLocal(ctx, MediaStreamID("../hub.db"), EventKindMediaBlob, evilPayload); err != nil {
		t.Fatalf("append evil event: %v", err)
	}

	missingHash := blake2b.Sum256([]byte("missing-remote-media"))
	missPayload, _ := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID: "med_200_deadbeef.png",
		Data:     []byte(`{"mediaId":"med_200_deadbeef.png","blobHash":"` + hex.EncodeToString(missingHash[:]) + `"}`),
	})
	if _, err := logB.AppendLocal(ctx, MediaStreamID("med_200_deadbeef.png"), EventKindMediaBlob, missPayload); err != nil {
		t.Fatalf("append missing event: %v", err)
	}

	mediaDirB := filepath.Join(dirB, "media")
	resFail, err := bridgeB.ReplayMediaBlobs(ctx, mediaDirB, eventlog.HLC{}, 0, func(fctx context.Context, hash [32]byte) error {
		rc, ref, gerr := logA.GetBlob(fctx, hash)
		if gerr != nil {
			return gerr
		}
		defer rc.Close()
		_, perr := logB.PutBlob(fctx, ref.Mime, rc)
		return perr
	})
	if err != nil {
		t.Fatalf("ReplayMediaBlobs: %v", err)
	}
	if resFail.Materialized != 1 || resFail.Fetched != 1 || resFail.Skipped != 1 || resFail.Failed != 1 {
		t.Fatalf("unexpected ReplayMediaBlobs fail result: %+v", resFail)
	}
	if resFail.LastHLC.Compare(evilPayloadHLC(t, ctx, logB, ev1)) < 0 {
		t.Fatalf("expected LastHLC to advance past first good/evil events before failed fetch, got %+v", resFail.LastHLC)
	}
	if resFail.LastHLC.Compare(missEventHLC(t, ctx, logB)) >= 0 {
		t.Fatalf("expected LastHLC not to advance past failed blob event")
	}

	gotBytes, err := os.ReadFile(filepath.Join(mediaDirB, "med_100_aabbcc.png"))
	if err != nil || !bytes.Equal(gotBytes, pngBytes) {
		t.Fatalf("unexpected materialized media bytes: len=%d err=%v", len(gotBytes), err)
	}
	if _, err := os.Stat(filepath.Join(dirB, ".env")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .env created")
	}

	if _, err := logA.PutBlob(ctx, "image/png", bytes.NewReader([]byte("missing-remote-media"))); err != nil {
		t.Fatal(err)
	}
	resRetry, err := bridgeB.ReplayMediaBlobs(ctx, mediaDirB, resFail.LastHLC, 0, func(fctx context.Context, hash [32]byte) error {
		rc, ref, gerr := logA.GetBlob(fctx, hash)
		if gerr != nil {
			return gerr
		}
		defer rc.Close()
		_, perr := logB.PutBlob(fctx, ref.Mime, rc)
		return perr
	})
	if err != nil {
		t.Fatalf("ReplayMediaBlobs retry: %v", err)
	}
	if resRetry.Materialized != 1 || resRetry.Fetched != 1 || resRetry.Failed != 0 {
		t.Fatalf("unexpected ReplayMediaBlobs retry result: %+v", resRetry)
	}
}

func evilPayloadHLC(t *testing.T, ctx context.Context, l *eventlog.Log, fallback eventlog.Event) eventlog.HLC {
	t.Helper()
	evs, err := l.QueryStream(ctx, MediaStreamID("../hub.db"), eventlog.HLC{}, 1)
	if err != nil || len(evs) == 0 {
		return fallback.HLC
	}
	return evs[0].HLC
}

func missEventHLC(t *testing.T, ctx context.Context, l *eventlog.Log) eventlog.HLC {
	t.Helper()
	evs, err := l.QueryStream(ctx, MediaStreamID("med_200_deadbeef.png"), eventlog.HLC{}, 1)
	if err != nil || len(evs) == 0 {
		t.Fatal("missing test event")
	}
	return evs[0].HLC
}

func TestEventLogBridgeSyncPreservesCacheTelemetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()

	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()

	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("predator"))
	if err != nil {
		t.Fatalf("OpenEventLog A: %v", err)
	}
	defer bridgeA.Close()

	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	if err != nil {
		t.Fatalf("OpenEventLog B: %v", err)
	}
	defer bridgeB.Close()

	t1 := time.Now().UTC().Add(-2 * time.Second).Format(FixedWidthUTCFormat)
	t2 := time.Now().UTC().Format(FixedWidthUTCFormat)
	hitRate := 0.9417

	if _, _, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:        "msg_cache_user_1",
		SessionID: "ses_cache_1",
		BotID:     "assistant",
		Turn:      2,
		Role:      "user",
		Text:      "follow-up question",
		CreatedAt: t1,
	}); err != nil {
		t.Fatalf("AppendAndRecordMessage user: %v", err)
	}

	if _, _, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:                     "msg_cache_asst_1",
		SessionID:              "ses_cache_1",
		BotID:                  "assistant",
		Turn:                   2,
		Role:                   "assistant",
		Text:                   "cached reply",
		InputTokens:            11621,
		OutputTokens:           820,
		CacheReadTokens:        187758,
		CacheWriteTokens:       1200,
		ContextTokens:          68141,
		FirstStepContextTokens: 63825,
		CacheHitRate:           &hitRate,
		Rotation: &ContextRotationRecord{
			ID:      "rot_1",
			BotID:   "assistant",
			Reason:  "idle_ttl",
			IdleSec: 900,
		},
		CreatedAt: t2,
	}); err != nil {
		t.Fatalf("AppendAndRecordMessage assistant: %v", err)
	}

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

	res, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("ReplayMessages B: %v", err)
	}
	if res.Imported != 2 {
		t.Fatalf("expected 2 imported messages, got %+v", res)
	}

	msgsB, err := storeB.ListMessages("assistant", 10)
	if err != nil {
		t.Fatalf("ListMessages B: %v", err)
	}
	if len(msgsB) != 2 {
		t.Fatalf("expected 2 messages on B, got %d", len(msgsB))
	}

	userMsg := msgsB[0]
	if userMsg.ID != "msg_cache_user_1" {
		t.Fatalf("unexpected first message: %+v", userMsg)
	}
	if userMsg.CacheHitRate != nil {
		t.Fatalf("expected user message CacheHitRate to be nil (unmeasurable), got %v", *userMsg.CacheHitRate)
	}

	asstMsg := msgsB[1]
	if asstMsg.ID != "msg_cache_asst_1" {
		t.Fatalf("unexpected second message: %+v", asstMsg)
	}
	if asstMsg.CacheReadTokens != 187758 || asstMsg.CacheWriteTokens != 1200 ||
		asstMsg.ContextTokens != 68141 || asstMsg.FirstStepContextTokens != 63825 {
		t.Fatalf("cache token telemetry lost across sync: %+v", asstMsg)
	}
	if asstMsg.CacheHitRate == nil || math.Abs(*asstMsg.CacheHitRate-hitRate) > 1e-6 {
		t.Fatalf("expected synced CacheHitRate=%.4f, got %v", hitRate, asstMsg.CacheHitRate)
	}
	if asstMsg.Rotation == nil || asstMsg.Rotation.Reason != "idle_ttl" || asstMsg.Rotation.IdleSec != 900 {
		t.Fatalf("expected Rotation preserved across sync, got %+v", asstMsg.Rotation)
	}

	// Defensively verify legacy peer rows with zero-valued CacheHitRate on non-model roles normalize to -1.
	n, err := storeB.ImportMessages([]SyncMessageRow{{
		MsgUID:    "msg_legacy_user_zero",
		SessionID: "ses_cache_1",
		BotID:     "assistant",
		Turn:      3,
		Role:      "user",
		Text:      "legacy row",
		CreatedAt: t2,
	}})
	if err != nil || n != 1 {
		t.Fatalf("ImportMessages legacy row: n=%d err=%v", n, err)
	}
	msgsB2, err := storeB.ListMessages("assistant", 10)
	if err != nil {
		t.Fatalf("ListMessages B2: %v", err)
	}
	var foundLegacy *ChatMessage
	for i := range msgsB2 {
		if msgsB2[i].ID == "msg_legacy_user_zero" {
			foundLegacy = &msgsB2[i]
			break
		}
	}
	if foundLegacy == nil {
		t.Fatal("legacy user message not found")
	}
	if foundLegacy.CacheHitRate != nil {
		t.Fatalf("expected legacy user message CacheHitRate to normalize to nil, got %v", *foundLegacy.CacheHitRate)
	}

	// Legacy peer assistant row with InputTokens > 0 but zero context/cache telemetry must also normalize 0.0 -> nil (-1).
	nAsst, err := storeB.ImportMessages([]SyncMessageRow{{
		MsgUID:       "msg_legacy_asst_zero",
		SessionID:    "ses_cache_1",
		BotID:        "assistant",
		Turn:         4,
		Role:         "assistant",
		Text:         "legacy assistant row",
		InputTokens:  29436,
		OutputTokens: 2187,
		CreatedAt:    t2,
	}})
	if err != nil || nAsst != 1 {
		t.Fatalf("ImportMessages legacy assistant row: n=%d err=%v", nAsst, err)
	}
	msgsB3, err := storeB.ListMessages("assistant", 10)
	if err != nil {
		t.Fatalf("ListMessages B3: %v", err)
	}
	var foundLegacyAsst *ChatMessage
	for i := range msgsB3 {
		if msgsB3[i].ID == "msg_legacy_asst_zero" {
			foundLegacyAsst = &msgsB3[i]
			break
		}
	}
	if foundLegacyAsst == nil {
		t.Fatal("legacy assistant message not found")
	}
	if foundLegacyAsst.CacheHitRate != nil {
		t.Fatalf("expected legacy assistant message without context/cache telemetry to normalize CacheHitRate to nil, got %v", *foundLegacyAsst.CacheHitRate)
	}
}

func TestEventLogBridgeSyncUpgradesTurnMetaTelemetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()

	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()

	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("predator"))
	if err != nil {
		t.Fatalf("OpenEventLog A: %v", err)
	}
	defer bridgeA.Close()

	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	if err != nil {
		t.Fatalf("OpenEventLog B: %v", err)
	}
	defer bridgeB.Close()

	reconcile := func() {
		t.Helper()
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
	}

	// Step 1: Mid-turn outbound message appended with empty telemetry (like MCP send_message).
	saved, _, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:        "msg_mcp_reply_1",
		SessionID: "ses_mcp_1",
		BotID:     "assistant",
		Turn:      2,
		Role:      "assistant",
		Text:      "mid-turn reply via send_message",
		CreatedAt: time.Now().UTC().Format(FixedWidthUTCFormat),
	})
	if err != nil {
		t.Fatalf("AppendAndRecordMessage: %v", err)
	}

	reconcile()
	res1, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	if err != nil || res1.Imported != 1 {
		t.Fatalf("first ReplayMessages: res=%+v err=%v", res1, err)
	}

	// Step 2: Turn finishes -> UpdateMessageTurnMeta + RecordMessage emits updated telemetry.
	hitRate := 0.9235
	updated, ok, err := storeA.UpdateMessageTurnMeta(saved.ID, MessageTurnMeta{
		Tools:                  []string{"read_file", "send_message"},
		DurationMs:             3450,
		CostUSD:                0.0125,
		InputTokens:            4200,
		OutputTokens:           610,
		CacheReadTokens:        95000,
		CacheWriteTokens:       800,
		ContextTokens:          99200,
		FirstStepContextTokens: 96000,
		CacheHitRate:           &hitRate,
	})
	if err != nil || !ok {
		t.Fatalf("UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	}
	if _, err := bridgeA.RecordMessage(ctx, updated); err != nil {
		t.Fatalf("RecordMessage updated: %v", err)
	}

	reconcile()
	res2, err := bridgeB.ReplayMessages(ctx, "assistant", res1.LastHLC, 0)
	if err != nil || res2.Imported != 1 {
		t.Fatalf("second ReplayMessages should upgrade existing row (Imported=1), got %+v err=%v", res2, err)
	}

	// Step 3: Replaying again from genesis must be strictly idempotent (0 rows changed).
	res3, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	if err != nil || res3.Imported != 0 {
		t.Fatalf("idempotent ReplayMessages should return Imported=0, got %+v err=%v", res3, err)
	}

	msgsB, err := storeB.ListMessages("assistant", 10)
	if err != nil || len(msgsB) != 1 {
		t.Fatalf("ListMessages B: len=%d err=%v", len(msgsB), err)
	}
	got := msgsB[0]
	if got.CacheReadTokens != 95000 || got.ContextTokens != 99200 || got.FirstStepContextTokens != 96000 || got.DurationMs != 3450 {
		t.Fatalf("upgraded telemetry missing on B: %+v", got)
	}
	if got.CacheHitRate == nil || math.Abs(*got.CacheHitRate-hitRate) > 1e-6 {
		t.Fatalf("expected upgraded CacheHitRate=%.4f on B, got %v", hitRate, got.CacheHitRate)
	}
	if len(got.Tools) != 2 {
		t.Fatalf("expected upgraded Tools on B, got %+v", got.Tools)
	}
}
