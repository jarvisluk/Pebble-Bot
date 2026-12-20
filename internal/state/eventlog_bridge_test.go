package state

import (
	"bot-hub/internal/eventlog"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"golang.org/x/crypto/blake2b"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestStoreOpenEventLogKeyPersistenceAndPermissions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "hub.db")
	st := tbVal(NewStore(dbPath))(t, "NewStore: %v")
	defer st.Close()
	b1 := tbVal(st.OpenEventLog(WithEventLogOriginHost("mac-studio")))(t, "OpenEventLog 1: %v")
	peer1 := b1.Log().PeerID()
	tbMustf(t, b1.Close(), "Close bridge 1: %v")
	keyPath := filepath.Join(dir, eventLogKeyFilename)
	if info := tbVal(os.Stat(keyPath))(t, "stat key file: %v"); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected key permissions 0600, got %o", info.Mode().Perm())
	}
	b2 := tbVal(st.OpenEventLog())(t, "OpenEventLog 2: %v")
	defer b2.Close()
	if peer2 := b2.Log().PeerID(); peer2 != peer1 {
		t.Fatalf("peer identity did not persist across reopen: got %x want %x", peer2[:4], peer1[:4])
	}
	if b2.Log().DBPath() != filepath.Join(dir, eventLogDBFilename) {
		t.Fatalf("unexpected eventlog db path: %q", b2.Log().DBPath())
	}
}
func TestEventLogBridgeSyncMessagesAndTaskEventsWithOriginHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dirA, dirB := t.TempDir(), t.TempDir()
	storeA, err := NewStore(filepath.Join(dirA, "hub.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(dirB, "hub.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()
	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("host-alpha"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("host-beta"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
	defer bridgeB.Close()
	tOld := time.Now().UTC().Add(-5 * time.Second).Format(FixedWidthUTCFormat)
	msgA, evMsgA, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{ID: "msg_alpha_001", BotID: "assistant", Role: "user", Text: "hello from alpha", CreatedAt: tOld})
	tbFailIf(t, err != nil, "AppendAndRecordMessage A: %v", err)
	if msgA.OriginHost != "host-alpha" || evMsgA.Kind != EventKindMsgAppended {
		t.Fatalf("unexpected msgA/event: msg=%+v evKind=%s", msgA, evMsgA.Kind)
	}
	_, evTaskA, err := bridgeA.AppendAndRecordTaskEvent(ctx, "tsk_sync_1", "assistant", TaskEventStatus, map[string]any{"status": TaskStatusRunning, "step": 1})
	tbFailIf(t, err != nil, "AppendAndRecordTaskEvent A: %v", err)
	tbFailIf(t, evTaskA.Kind != EventKindTaskEvent, "unexpected task event kind: %s", evTaskA.Kind)
	tNew := time.Now().UTC().Format(FixedWidthUTCFormat)
	tbMustf(t, tbDrop2(bridgeB.AppendAndRecordMessage(ctx, ChatMessage{ID: "msg_beta_002", BotID: "assistant", Role: "assistant", Text: "reply from beta", CreatedAt: tNew})), "AppendAndRecordMessage B: %v")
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
	tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)
	replayMsgRes, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "ReplayMessages B: %v", err)
	tbFailIf(t, replayMsgRes.EventsRead != 2 || replayMsgRes.Imported != 1, "unexpected ReplayMessages result: %+v", replayMsgRes)
	replayMsgRes2, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || replayMsgRes2.Imported != 0, "second ReplayMessages should import 0, got %+v err=%v", replayMsgRes2, err)
	msgsB, err := storeB.ListMessages("assistant", 10)
	tbFailIf(t, err != nil, "ListMessages B: %v", err)
	tbFailIf(t, len(msgsB) != 2, "expected 2 messages on B, got %d", len(msgsB))
	tbFailIf(t, msgsB[0].ID != "msg_alpha_001" || msgsB[0].OriginHost != "host-alpha", "expected first message to be msg_alpha_001 from host-alpha, got %+v", msgsB[0])
	tbFailIf(t, msgsB[1].ID != "msg_beta_002" || msgsB[1].OriginHost != "host-beta", "expected second message to be msg_beta_002 from host-beta, got %+v", msgsB[1])
	replayTaskRes, err := bridgeB.ReplayTaskEvents(ctx, "tsk_sync_1", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "ReplayTaskEvents B: %v", err)
	tbFailIf(t, replayTaskRes.EventsRead != 1 || replayTaskRes.Imported != 1, "unexpected ReplayTaskEvents result: %+v", replayTaskRes)
	if len(replayTaskRes.Events) != 1 || replayTaskRes.Events[0].OriginHost != "host-alpha" {
		t.Fatalf("expected OriginHost=host-alpha on replayed task event, got %+v", replayTaskRes.Events)
	}
	replayTaskRes2, err := bridgeB.ReplayTaskEvents(ctx, "tsk_sync_1", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || replayTaskRes2.Imported != 0, "second ReplayTaskEvents should import 0, got %+v err=%v", replayTaskRes2, err)
	taskEvsB, err := storeB.ListBotTaskEvents("tsk_sync_1", 0, 10)
	tbFailIf(t, err != nil || len(taskEvsB) != 1, "expected 1 persisted bot_task_event on B, got %d (err=%v)", len(taskEvsB), err)
	if payloadMap, ok := taskEvsB[0].Payload.(map[string]any); !ok || payloadMap["originHost"] != "host-alpha" {
		t.Fatalf("expected originHost preserved in replayed task event payload, got %#v", taskEvsB[0].Payload)
	}
}
func TestStoreOpenEventLogInMemory(t *testing.T) {
	t.Parallel()
	ctx, st := context.Background(), tbVal(NewStore(":memory:"))(t, "NewStore :memory:: %v")
	defer st.Close()
	bridge := tbVal(st.OpenEventLog())(t, "OpenEventLog :memory:: %v")
	defer bridge.Close()
	tbFailNowIf(t, bridge.OriginHost() == "", "expected non-empty default OriginHost")
	tbMustf(t, tbDrop2(bridge.AppendAndRecordMessage(ctx, ChatMessage{BotID: "bot1", Role: "user", Text: "in-memory hello"})), "AppendAndRecordMessage :memory:: %v")
}
func TestEventLogBridgeTaskEventSelfReplayNoDuplicate(t *testing.T) {
	t.Parallel()
	ctx, st := context.Background(), tbVal(NewStore(filepath.Join(t.TempDir(), "hub.db")))(t, "NewStore: %v")
	defer st.Close()
	bridge := tbVal(st.OpenEventLog(WithEventLogOriginHost("host-self")))(t, "OpenEventLog: %v")
	defer bridge.Close()
	tbMustf(t, tbDrop2(bridge.AppendAndRecordTaskEvent(ctx, "tsk_self_1", "assistant", TaskEventStatus, map[string]any{"status": TaskStatusRunning})), "AppendAndRecordTaskEvent: %v")
	res := tbVal(bridge.ReplayTaskEvents(ctx, "tsk_self_1", eventlog.HLC{}, 0))(t, "ReplayTaskEvents self: %v")
	tbFailIf(t, res.EventsRead != 1 || res.Imported != 0, "expected EventsRead=1 Imported=0 on self-replay, got %+v", res)
	evs := tbVal(st.ListBotTaskEvents("tsk_self_1", 0, 10))(t, "ListBotTaskEvents: %v")
	tbFailIf(t, len(evs) != 1, "expected exactly 1 bot_task_events row after self-replay, got %d", len(evs))
}
func TestIsSafeMediaBlobID(t *testing.T) {
	t.Parallel()
	tbFailNowIf(t, !IsSafeMediaBlobID("med_100_aabbcc.png") || !IsSafeMediaBlobID("med_42_01ff"), "expected valid media IDs to be accepted")
	for _, bad := range []string{"", "../hub.db", "state/hub.db", ".env", "state/media/../hub.db", "state/media/med_1_ab.png", "med_1_a/evil.png", "med_1_ab.png ", "../med_1_ab.png"} {
		tbErrIf(t, IsSafeMediaBlobID(bad), "expected IsSafeMediaBlobID(%q) == false", bad)
	}
}
func TestEventLogBridgeRecordAndReplayMediaBlobs(t *testing.T) {
	t.Parallel()
	ctx, dirA := context.Background(), t.TempDir()
	storeA, err := NewStore(filepath.Join(dirA, "hub.db"))
	tbMust(t, err)
	defer storeA.Close()
	_, privA, err := ed25519.GenerateKey(rand.Reader)
	tbMust(t, err)
	logA, err := eventlog.Open(filepath.Join(dirA, "eventlog.db"), privA)
	tbMust(t, err)
	defer logA.Close()
	bridgeA, mediaDirA := NewEventLogBridge(storeA, logA, "host-a"), filepath.Join(dirA, "media")
	tbMust(t, os.MkdirAll(mediaDirA, 0o755))
	pngBytes, mediaFile := []byte("\x89PNG\r\n\x1a\npayload-media-1"), filepath.Join(mediaDirA, "med_100_aabbcc.png")
	tbMust(t, os.WriteFile(mediaFile, pngBytes, 0o644))
	if ev, recorded, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_999_aa99bb.png"}); err != nil || recorded || ev.ID != ([32]byte{}) {
		t.Fatalf("missing file should skip cleanly, got ev=%+v recorded=%v err=%v", ev, recorded, err)
	}
	tbFailNowIf(t, tbDrop2(bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "../hub.db"})) == nil, "expected unsafe media ID error")
	if runtime.GOOS != "windows" {
		linkPath := filepath.Join(mediaDirA, "med_101_cc11dd.png")
		if err := os.Symlink(filepath.Join(dirA, "hub.db"), linkPath); err == nil {
			if _, _, serr := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_101_cc11dd.png"}); serr == nil {
				t.Fatal("expected symlink media file to be rejected")
			}
		}
	}
	ev1, rec1, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_100_aabbcc.png", MimeType: "image/png"})
	tbFailIf(t, err != nil || !rec1 || ev1.Kind != EventKindMediaBlob, "first RecordMediaBlob failed: rec=%v err=%v", rec1, err)
	_, rec2, err := bridgeA.RecordMediaBlob(ctx, mediaDirA, MessageMedia{ID: "med_100_aabbcc.png", MimeType: "image/png"})
	tbFailIf(t, err != nil || rec2, "expected second RecordMediaBlob to deduplicate, rec=%v err=%v", rec2, err)
	dirB := t.TempDir()
	storeB, err := NewStore(filepath.Join(dirB, "hub.db"))
	tbMust(t, err)
	defer storeB.Close()
	_, privB, err := ed25519.GenerateKey(rand.Reader)
	tbMust(t, err)
	logB, err := eventlog.Open(filepath.Join(dirB, "eventlog.db"), privB)
	tbMust(t, err)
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
	evilPayload, _ := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: "../hub.db", Data: []byte(`{"mediaId":"../hub.db","blobHash":"` + hex.EncodeToString(make([]byte, 32)) + `"}`)})
	tbMustf(t, tbDrop1(logB.AppendLocal(ctx, MediaStreamID("../hub.db"), EventKindMediaBlob, evilPayload)), "append evil event: %v")
	missingHash := blake2b.Sum256([]byte("missing-remote-media"))
	missPayload, _ := eventlog.EncodeEntityPayload(eventlog.EntityPayload{EntityID: "med_200_deadbeef.png", Data: []byte(`{"mediaId":"med_200_deadbeef.png","blobHash":"` + hex.EncodeToString(missingHash[:]) + `"}`)})
	tbMustf(t, tbDrop1(logB.AppendLocal(ctx, MediaStreamID("med_200_deadbeef.png"), EventKindMediaBlob, missPayload)), "append missing event: %v")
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
	tbFailIf(t, err != nil, "ReplayMediaBlobs: %v", err)
	tbFailIf(t, resFail.Materialized != 1 || resFail.Fetched != 1 || resFail.Skipped != 1 || resFail.Failed != 1, "unexpected ReplayMediaBlobs fail result: %+v", resFail)
	if resFail.LastHLC.Compare(evilPayloadHLC(t, ctx, logB, ev1)) < 0 {
		t.Fatalf("expected LastHLC to advance past first good/evil events before failed fetch, got %+v", resFail.LastHLC)
	}
	tbFailIf(t, resFail.LastHLC.Compare(missEventHLC(t, ctx, logB)) >= 0, "expected LastHLC not to advance past failed blob event")
	gotBytes, err := os.ReadFile(filepath.Join(mediaDirB, "med_100_aabbcc.png"))
	tbFailIf(t, err != nil || !bytes.Equal(gotBytes, pngBytes), "unexpected materialized media bytes: len=%d err=%v", len(gotBytes), err)
	if _, err := os.Stat(filepath.Join(dirB, ".env")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .env created")
	}
	tbMust(t, tbDrop1(logA.PutBlob(ctx, "image/png", bytes.NewReader([]byte("missing-remote-media")))))
	resRetry, err := bridgeB.ReplayMediaBlobs(ctx, mediaDirB, resFail.LastHLC, 0, func(fctx context.Context, hash [32]byte) error {
		rc, ref, gerr := logA.GetBlob(fctx, hash)
		if gerr != nil {
			return gerr
		}
		defer rc.Close()
		_, perr := logB.PutBlob(fctx, ref.Mime, rc)
		return perr
	})
	tbFailIf(t, err != nil, "ReplayMediaBlobs retry: %v", err)
	tbFailIf(t, resRetry.Materialized != 1 || resRetry.Fetched != 1 || resRetry.Failed != 0, "unexpected ReplayMediaBlobs retry result: %+v", resRetry)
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
	tbFailNowIf(t, err != nil || len(evs) == 0, "missing test event")
	return evs[0].HLC
}
func TestEventLogBridgeSyncPreservesCacheTelemetry(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()
	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("predator"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
	defer bridgeB.Close()
	t1, t2, hitRate := time.Now().UTC().Add(-2*time.Second).Format(FixedWidthUTCFormat), time.Now().UTC().Format(FixedWidthUTCFormat), 0.9417
	tbMustf(t, tbDrop2(bridgeA.AppendAndRecordMessage(ctx, ChatMessage{ID: "msg_cache_user_1", SessionID: "ses_cache_1", BotID: "assistant", Turn: 2, Role: "user", Text: "follow-up question", CreatedAt: t1})), "AppendAndRecordMessage user: %v")
	tbMustf(t, tbDrop2(bridgeA.AppendAndRecordMessage(ctx, ChatMessage{ID: "msg_cache_asst_1", SessionID: "ses_cache_1", BotID: "assistant", Turn: 2, Role: "assistant", Text: "cached reply", InputTokens: 11621, OutputTokens: 820, CacheReadTokens: 187758, CacheWriteTokens: 1200, ContextTokens: 68141, FirstStepContextTokens: 63825, CacheHitRate: &hitRate, Rotation: &ContextRotationRecord{ID: "rot_1", BotID: "assistant", Reason: "idle_ttl", IdleSec: 900}, CreatedAt: t2})), "AppendAndRecordMessage assistant: %v")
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
	tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)
	res, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "ReplayMessages B: %v", err)
	tbFailIf(t, res.Imported != 2, "expected 2 imported messages, got %+v", res)
	msgsB, err := storeB.ListMessages("assistant", 10)
	tbFailIf(t, err != nil, "ListMessages B: %v", err)
	tbFailIf(t, len(msgsB) != 2, "expected 2 messages on B, got %d", len(msgsB))
	userMsg := msgsB[0]
	tbFailIf(t, userMsg.ID != "msg_cache_user_1", "unexpected first message: %+v", userMsg)
	if userMsg.CacheHitRate != nil {
		t.Fatalf("expected user message CacheHitRate to be nil (unmeasurable), got %v", *userMsg.CacheHitRate)
	}
	asstMsg := msgsB[1]
	tbFailIf(t, asstMsg.ID != "msg_cache_asst_1", "unexpected second message: %+v", asstMsg)
	tbFailIf(t, asstMsg.CacheReadTokens != 187758 || asstMsg.CacheWriteTokens != 1200 || asstMsg.ContextTokens != 68141 || asstMsg.FirstStepContextTokens != 63825, "cache token telemetry lost across sync: %+v", asstMsg)
	tbFailIf(t, asstMsg.CacheHitRate == nil || math.Abs(*asstMsg.CacheHitRate-hitRate) > 1e-6, "expected synced CacheHitRate=%.4f, got %v", hitRate, asstMsg.CacheHitRate)
	tbFailIf(t, asstMsg.Rotation == nil || asstMsg.Rotation.Reason != "idle_ttl" || asstMsg.Rotation.IdleSec != 900, "expected Rotation preserved across sync, got %+v", asstMsg.Rotation)
	n, err := storeB.ImportMessages([]SyncMessageRow{{MsgUID: "msg_legacy_user_zero", SessionID: "ses_cache_1", BotID: "assistant", Turn: 3, Role: "user", Text: "legacy row", CreatedAt: t2}})
	tbFailIf(t, err != nil || n != 1, "ImportMessages legacy row: n=%d err=%v", n, err)
	msgsB2, err := storeB.ListMessages("assistant", 10)
	tbFailIf(t, err != nil, "ListMessages B2: %v", err)
	var foundLegacy *ChatMessage
	for i := range msgsB2 {
		if msgsB2[i].ID == "msg_legacy_user_zero" {
			foundLegacy = &msgsB2[i]
			break
		}
	}
	tbFailNowIf(t, foundLegacy == nil, "legacy user message not found")
	if foundLegacy.CacheHitRate != nil {
		t.Fatalf("expected legacy user message CacheHitRate to normalize to nil, got %v", *foundLegacy.CacheHitRate)
	}
	nAsst, err := storeB.ImportMessages([]SyncMessageRow{{MsgUID: "msg_legacy_asst_zero", SessionID: "ses_cache_1", BotID: "assistant", Turn: 4, Role: "assistant", Text: "legacy assistant row", InputTokens: 29436, OutputTokens: 2187, CreatedAt: t2}})
	tbFailIf(t, err != nil || nAsst != 1, "ImportMessages legacy assistant row: n=%d err=%v", nAsst, err)
	msgsB3 := tbVal(storeB.ListMessages("assistant", 10))(t, "ListMessages B3: %v")
	var foundLegacyAsst *ChatMessage
	for i := range msgsB3 {
		if msgsB3[i].ID == "msg_legacy_asst_zero" {
			foundLegacyAsst = &msgsB3[i]
			break
		}
	}
	tbFailNowIf(t, foundLegacyAsst == nil, "legacy assistant message not found")
	if foundLegacyAsst.CacheHitRate != nil {
		t.Fatalf("expected legacy assistant message without context/cache telemetry to normalize CacheHitRate to nil, got %v", *foundLegacyAsst.CacheHitRate)
	}
}
func TestEventLogBridgeSyncUpgradesTurnMetaTelemetry(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()
	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("predator"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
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
		tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)
	}
	saved, _, err := bridgeA.AppendAndRecordMessage(ctx, ChatMessage{ID: "msg_mcp_reply_1", SessionID: "ses_mcp_1", BotID: "assistant", Turn: 2, Role: "assistant", Text: "mid-turn reply via send_message", CreatedAt: time.Now().UTC().Format(FixedWidthUTCFormat)})
	tbFailIf(t, err != nil, "AppendAndRecordMessage: %v", err)
	reconcile()
	res1, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || res1.Imported != 1, "first ReplayMessages: res=%+v err=%v", res1, err)
	hitRate := 0.9235
	updated, ok, err := storeA.UpdateMessageTurnMeta(saved.ID, MessageTurnMeta{Tools: []string{"read_file", "send_message"}, DurationMs: 3450, GenerationDurationMs: 1450, CostUSD: 0.0125, InputTokens: 4200, OutputTokens: 610, CacheReadTokens: 95000, CacheWriteTokens: 800, ContextTokens: 99200, FirstStepContextTokens: 96000, CacheHitRate: &hitRate})
	tbFailIf(t, err != nil || !ok, "UpdateMessageTurnMeta: ok=%v err=%v", ok, err)
	tbMustf(t, tbDrop1(bridgeA.RecordMessage(ctx, updated)), "RecordMessage updated: %v")
	reconcile()
	res2, err := bridgeB.ReplayMessages(ctx, "assistant", res1.LastHLC, 0)
	tbFailIf(t, err != nil || res2.Imported != 1, "second ReplayMessages should upgrade existing row (Imported=1), got %+v err=%v", res2, err)
	res3, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || res3.Imported != 0, "idempotent ReplayMessages should return Imported=0, got %+v err=%v", res3, err)
	msgsB, err := storeB.ListMessages("assistant", 10)
	tbFailIf(t, err != nil || len(msgsB) != 1, "ListMessages B: len=%d err=%v", len(msgsB), err)
	got := msgsB[0]
	tbFailIf(t, got.CacheReadTokens != 95000 || got.ContextTokens != 99200 || got.FirstStepContextTokens != 96000 || got.DurationMs != 3450 || got.GenerationDurationMs != 1450, "upgraded telemetry missing on B: %+v", got)
	tbFailIf(t, got.CacheHitRate == nil || math.Abs(*got.CacheHitRate-hitRate) > 1e-6, "expected upgraded CacheHitRate=%.4f on B, got %v", hitRate, got.CacheHitRate)
	if len(got.Tools) != 2 {
		t.Fatalf("expected upgraded Tools on B, got %+v", got.Tools)
	}
}
func TestEventLogBridgePreservesColdReasonAcrossSync(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()
	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("mac-mini"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
	defer bridgeB.Close()

	zero := 0.0
	t1 := "2026-12-16T10:10:00.000000000Z"
	t2 := "2026-12-16T10:11:00.000000000Z"
	_, _, err = bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:                     "msg_cold_sync_1",
		SessionID:              "ses_cold_1",
		BotID:                  "assistant",
		Turn:                   2,
		Role:                   "assistant",
		From:                   "bot:assistant",
		Text:                   "cross-host cold turn",
		InputTokens:            18000,
		ContextTokens:          18000,
		FirstStepContextTokens: 18000,
		CacheHitRate:           &zero,
		ColdReason:             ColdReasonCrossHostSuperseded,
		CreatedAt:              t1,
	})
	tbFailIf(t, err != nil, "AppendAndRecordMessage 1: %v", err)
	_, _, err = bridgeA.AppendAndRecordMessage(ctx, ChatMessage{
		ID:                     "msg_cold_sync_2",
		SessionID:              "ses_cold_1",
		BotID:                  "assistant",
		Turn:                   3,
		Role:                   "assistant",
		From:                   "bot:assistant",
		Text:                   "short-idle implicit miss",
		InputTokens:            20000,
		ContextTokens:          20000,
		FirstStepContextTokens: 20000,
		CacheHitRate:           &zero,
		ColdReason:             ColdReasonImplicitCacheMiss,
		CreatedAt:              t2,
	})
	tbFailIf(t, err != nil, "AppendAndRecordMessage 2: %v", err)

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
	tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)

	res, err := bridgeB.ReplayMessages(ctx, "assistant", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || res.Imported != 2, "ReplayMessages: res=%+v err=%v", res, err)
	msgsB, err := storeB.ListMessages("assistant", 10)
	tbFailIf(t, err != nil || len(msgsB) != 2, "ListMessages B: len=%d err=%v", len(msgsB), err)
	tbFailIf(t, msgsB[0].ColdReason != ColdReasonCrossHostSuperseded, "expected ColdReason=%q on msg 1, got %q", ColdReasonCrossHostSuperseded, msgsB[0].ColdReason)
	tbFailIf(t, msgsB[1].ColdReason != ColdReasonImplicitCacheMiss, "expected ColdReason=%q on msg 2, got %q", ColdReasonImplicitCacheMiss, msgsB[1].ColdReason)
}

func TestEventLogBridgeCompactionBlocksReplicationAndFTSIdempotency(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()

	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("mac-mini"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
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
		tbFailIf(t, errA != nil || errB != nil, "Reconcile failed: errA=%v errB=%v", errA, errB)
	}

	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	c1, err := storeA.CreateCompactionBlock(CompactionBlock{
		BotID:       "coder",
		SessionID:   "ses_phase1",
		Tier:        1,
		Topic:       "QUIC mesh handshake",
		Summary:     "Implemented ALPN negotiation and Ed25519 peer verification.",
		KeyFiles:    []string{"internal/eventlog/mesh_sync.go", "internal/eventlog/store.go"},
		OpenTasks:   []string{"Add reconnect backoff jitter"},
		FromMsgID:   "msg_001",
		ToMsgID:     "msg_015",
		MsgCount:    15,
		TokenBefore: 92000,
		TokenAfter:  14000,
		CreatedAt:   base.Format(time.RFC3339Nano),
	})
	tbFailIf(t, err != nil, "CreateCompactionBlock c1: %v", err)

	c2, err := storeA.CreateCompactionBlock(CompactionBlock{
		BotID:       "coder",
		SessionID:   "ses_phase2",
		Tier:        1,
		Topic:       "SQLite FTS5 trigram index",
		Summary:     "Wired compaction_blocks_fts triggers for fast keyword lookup.",
		KeyFiles:    []string{"internal/state/compaction_blocks.go"},
		OpenTasks:   []string{"Benchmark 10k block search"},
		FromMsgID:   "msg_016",
		ToMsgID:     "msg_030",
		MsgCount:    15,
		TokenBefore: 88000,
		TokenAfter:  11500,
		CreatedAt:   base.Add(2 * time.Minute).Format(time.RFC3339Nano),
	})
	tbFailIf(t, err != nil, "CreateCompactionBlock c2: %v", err)

	parent, err := storeA.CreateCompactionBlock(CompactionBlock{
		BotID:         "coder",
		SessionID:     "ses_phase2",
		Tier:          2,
		Topic:         "Context control v2 milestone",
		Summary:       "Rolled up QUIC mesh sync and FTS5 trigram compaction index.",
		KeyFiles:      []string{"internal/state/eventlog_bridge.go", "internal/state/compaction_blocks.go"},
		OpenTasks:     []string{"Verify cross-host replay"},
		ChildBlockIDs: []string{c1.ID, c2.ID},
		MsgCount:      30,
		TokenBefore:   180000,
		TokenAfter:    18000,
		CreatedAt:     base.Add(5 * time.Minute).Format(time.RFC3339Nano),
	})
	tbFailIf(t, err != nil, "CreateCompactionBlock parent: %v", err)

	tbMustf(t, storeA.SupersedeCompactionBlocks([]string{c1.ID, c2.ID}, parent.ID), "SupersedeCompactionBlocks A: %v")

	// Verify Peer A emitted 3 upserted events + 1 superseded event into eventlog.
	evsA, err := bridgeA.Log().QueryStream(ctx, CompactionBlockStreamID("coder"), eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "QueryStream A: %v", err)
	tbFailIf(t, len(evsA) != 4, "expected 4 compaction_block events on A, got %d", len(evsA))
	upsertedCount, supersededCount := 0, 0
	for _, ev := range evsA {
		switch ev.Kind {
		case EventKindCompactionBlockUpserted:
			upsertedCount++
		case EventKindCompactionBlockSuperseded:
			supersededCount++
		}
	}
	tbFailIf(t, upsertedCount != 3 || supersededCount != 1, "expected 3 upserted + 1 superseded events, got upserted=%d superseded=%d", upsertedCount, supersededCount)

	// Reconcile Peer A -> Peer B and replay into Peer B's store.
	reconcile()

	// Pre-hydrate Peer B cache to ensure replay keeps live cache in sync too.
	preList, err := storeB.ListCompactionBlocks("coder", false, 10)
	tbFailIf(t, err != nil || len(preList) != 0, "expected empty storeB before replay, got len=%d err=%v", len(preList), err)

	res1, err := bridgeB.ReplayCompactionBlocks(ctx, "coder", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil, "ReplayCompactionBlocks B #1: %v", err)
	tbFailIf(t, res1.EventsRead != 4 || res1.Imported != 3 || res1.Superseded != 2, "unexpected first replay result: %+v", res1)

	// Replay must NOT echo new events back into Peer B's eventlog.
	evsB, err := bridgeB.Log().QueryStream(ctx, CompactionBlockStreamID("coder"), eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || len(evsB) != 4, "expected exactly 4 events on B after replay (no echo), got %d (err=%v)", len(evsB), err)

	// Verify exact materialized fields on Peer B.
	gotC1, ok := storeB.GetCompactionBlock(c1.ID)
	tbFailNowIf(t, !ok, "c1 not found on Peer B")
	tbFailIf(t, gotC1.SupersededBy != parent.ID, "expected c1.SupersededBy=%q, got %q", parent.ID, gotC1.SupersededBy)
	tbFailIf(t, gotC1.Topic != c1.Topic || gotC1.Summary != c1.Summary || gotC1.FromMsgID != "msg_001" || gotC1.ToMsgID != "msg_015" || gotC1.MsgCount != 15 || gotC1.TokenBefore != 92000 || gotC1.TokenAfter != 14000, "c1 fields mismatch on B: %+v", gotC1)
	tbFailIf(t, len(gotC1.KeyFiles) != 2 || gotC1.KeyFiles[0] != "internal/eventlog/mesh_sync.go" || gotC1.KeyFiles[1] != "internal/eventlog/store.go", "c1 KeyFiles mismatch on B: %+v", gotC1.KeyFiles)
	tbFailIf(t, len(gotC1.OpenTasks) != 1 || gotC1.OpenTasks[0] != "Add reconnect backoff jitter", "c1 OpenTasks mismatch on B: %+v", gotC1.OpenTasks)

	gotParent, ok := storeB.GetCompactionBlock(parent.ID)
	tbFailNowIf(t, !ok, "parent not found on Peer B")
	tbFailIf(t, gotParent.Tier != 2 || len(gotParent.ChildBlockIDs) != 2 || gotParent.ChildBlockIDs[0] != c1.ID || gotParent.ChildBlockIDs[1] != c2.ID, "parent ChildBlockIDs mismatch on B: %+v", gotParent)

	activeB, err := storeB.ListCompactionBlocks("coder", true, 10)
	tbFailIf(t, err != nil || len(activeB) != 1 || activeB[0].ID != parent.ID, "expected only parent active on B, got %+v (err=%v)", activeB, err)

	// Verify SearchCompactionBlocks + SQLite FTS5 table directly.
	hitsB, err := storeB.SearchCompactionBlocks("coder", nil, "ALPN negotiation", 10)
	tbFailIf(t, err != nil || len(hitsB) != 1 || hitsB[0].BlockID != c1.ID, "expected SearchCompactionBlocks hit for c1, got %+v (err=%v)", hitsB, err)

	assertFTSCounts := func(label string, expectedTotal int) {
		t.Helper()
		var total int
		tbMustf(t, storeB.db.QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts`).Scan(&total), "%s: count fts: %v", label)
		tbFailIf(t, total != expectedTotal, "%s: expected %d total rows in compaction_blocks_fts, got %d", label, expectedTotal, total)
		for _, id := range []string{c1.ID, c2.ID, parent.ID} {
			var cnt int
			tbMustf(t, storeB.db.QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts WHERE block_id = ?`, id).Scan(&cnt), "%s: count fts for %s: %v", label, id)
			tbFailIf(t, cnt != 1, "%s: expected exactly 1 FTS row for %s, got %d", label, id, cnt)
		}
		var matchID string
		tbMustf(t, storeB.db.QueryRow(`SELECT block_id FROM compaction_blocks_fts WHERE compaction_blocks_fts MATCH '"ALPN"'`).Scan(&matchID), "%s: fts5 MATCH query: %v", label)
		tbFailIf(t, matchID != c1.ID, "%s: expected FTS5 MATCH to return %s, got %s", label, c1.ID, matchID)
	}
	assertFTSCounts("after first replay", 3)

	// Repeated replay must be 100% idempotent with zero duplicate FTS rows.
	for i := 2; i <= 3; i++ {
		resAgain, err := bridgeB.ReplayCompactionBlocks(ctx, "coder", eventlog.HLC{}, 0)
		tbFailIf(t, err != nil, "ReplayCompactionBlocks B #%d: %v", i, err)
		tbFailIf(t, resAgain.EventsRead != 4 || resAgain.Imported != 0 || resAgain.Superseded != 0, "replay #%d should be no-op, got %+v", i, resAgain)
		assertFTSCounts("after repeated replay", 3)
	}

	// Self-replay on Peer A must also be idempotent with zero duplicate FTS rows.
	selfRes, err := bridgeA.ReplayCompactionBlocks(ctx, "coder", eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || selfRes.Imported != 0 || selfRes.Superseded != 0, "self-replay on A should be no-op, got %+v err=%v", selfRes, err)
	var totalA int
	tbMustf(t, storeA.db.QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts`).Scan(&totalA), "count fts A: %v")
	tbFailIf(t, totalA != 3, "expected 3 FTS rows on A after self-replay, got %d", totalA)

	// Upserting an updated version of c1 (even with empty SupersededBy) must update FTS cleanly without duplicates and preserve SupersededBy.
	c1Updated := c1
	c1Updated.Summary = "Updated QUIC handshake summary with 0-RTT session tickets."
	c1Updated.SupersededBy = ""
	_, err = bridgeA.RecordCompactionBlock(ctx, c1Updated)
	tbFailIf(t, err != nil, "RecordCompactionBlock updated c1: %v", err)
	reconcile()

	resUpd, err := bridgeB.ReplayCompactionBlocks(ctx, "coder", res1.LastHLC, 0)
	tbFailIf(t, err != nil || resUpd.Imported != 1, "expected 1 updated block imported on B, got %+v err=%v", resUpd, err)

	gotC1After, ok := storeB.GetCompactionBlock(c1.ID)
	tbFailIf(t, !ok || gotC1After.SupersededBy != parent.ID || gotC1After.Summary != c1Updated.Summary, "expected updated summary and preserved SupersededBy on B, got %+v", gotC1After)

	var c1FTSCount int
	tbMustf(t, storeB.db.QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts WHERE block_id = ?`, c1.ID).Scan(&c1FTSCount), "count updated fts: %v")
	tbFailIf(t, c1FTSCount != 1, "expected 1 FTS row for updated c1, got %d", c1FTSCount)

	var newMatchID string
	tbMustf(t, storeB.db.QueryRow(`SELECT block_id FROM compaction_blocks_fts WHERE compaction_blocks_fts MATCH '"0-RTT"'`).Scan(&newMatchID), "fts5 MATCH updated term: %v")
	tbFailIf(t, newMatchID != c1.ID, "expected FTS5 MATCH for 0-RTT to return %s, got %s", c1.ID, newMatchID)

	var oldMatchCount int
	tbMustf(t, storeB.db.QueryRow(`SELECT COUNT(*) FROM compaction_blocks_fts WHERE compaction_blocks_fts MATCH '"ALPN"'`).Scan(&oldMatchCount), "fts5 MATCH old term: %v")
	tbFailIf(t, oldMatchCount != 0, "expected stale FTS5 term ALPN to be removed after update, got %d rows", oldMatchCount)

	searchNew, err := storeB.SearchCompactionBlocks("coder", nil, "0-RTT session tickets", 10)
	tbFailIf(t, err != nil || len(searchNew) != 1 || searchNew[0].BlockID != c1.ID, "expected SearchCompactionBlocks to find updated c1, got %+v err=%v", searchNew, err)
}

func TestEventLogBridgeCompactionBlocksOutOfOrderReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	storeA, err := NewStore(filepath.Join(t.TempDir(), "hubA.db"))
	tbFailIf(t, err != nil, "NewStore A: %v", err)
	defer storeA.Close()
	storeB, err := NewStore(filepath.Join(t.TempDir(), "hubB.db"))
	tbFailIf(t, err != nil, "NewStore B: %v", err)
	defer storeB.Close()

	bridgeA, err := storeA.OpenEventLog(WithEventLogOriginHost("predator"))
	tbFailIf(t, err != nil, "OpenEventLog A: %v", err)
	defer bridgeA.Close()
	bridgeB, err := storeB.OpenEventLog(WithEventLogOriginHost("macbook"))
	tbFailIf(t, err != nil, "OpenEventLog B: %v", err)
	defer bridgeB.Close()

	c1, err := storeA.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 1, Topic: "Child block", Summary: "Initial work",
	})
	tbFailIf(t, err != nil, "create c1: %v", err)
	p1, err := storeA.CreateCompactionBlock(CompactionBlock{
		BotID: "dev", SessionID: "ses_1", Tier: 2, Topic: "Parent block", Summary: "Distilled work", ChildBlockIDs: []string{c1.ID},
	})
	tbFailIf(t, err != nil, "create p1: %v", err)
	tbMustf(t, storeA.SupersedeCompactionBlocks([]string{c1.ID}, p1.ID), "supersede: %v")

	evs, err := bridgeA.Log().QueryStream(ctx, CompactionBlockStreamID("dev"), eventlog.HLC{}, 0)
	tbFailIf(t, err != nil || len(evs) != 3, "expected 3 events, got %d (err=%v)", len(evs), err)

	// Reverse order: superseded event arrives BEFORE upserted events.
	reversed := []eventlog.Event{evs[2], evs[1], evs[0]}
	res, err := bridgeB.ReplayCompactionBlockEvents(reversed)
	tbFailIf(t, err != nil, "ReplayCompactionBlockEvents reversed: %v", err)
	tbFailIf(t, res.Imported != 2 || res.Superseded != 1, "expected Imported=2 Superseded=1 on out-of-order replay, got %+v", res)

	gotC1, ok := storeB.GetCompactionBlock(c1.ID)
	tbFailIf(t, !ok || gotC1.SupersededBy != p1.ID, "expected c1 superseded by p1 on B, got ok=%v blk=%+v", ok, gotC1)
}
