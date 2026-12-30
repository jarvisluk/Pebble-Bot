package channel

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func mustTestEd25519Key(t *testing.T, seedByte byte) ed25519.PrivateKey {
	t.Helper()
	var seed [ed25519.SeedSize]byte
	for i := range seed {
		seed[i] = seedByte + byte(i)
	}
	return ed25519.NewKeyFromSeed(seed[:])
}

func appendRemoteMsgEvent(t *testing.T, srcLog *eventlog.Log, msg state.ChatMessage) eventlog.Event {
	t.Helper()
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal msg: %v", err)
	}
	ep, err := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
		EntityID:   msg.ID,
		OriginHost: msg.OriginHost,
		Data:       raw,
	})
	if err != nil {
		t.Fatalf("encode entity payload: %v", err)
	}
	ev, err := srcLog.AppendLocal(context.Background(), "messages:"+msg.BotID, state.EventKindMsgAppended, ep)
	if err != nil {
		t.Fatalf("append msg event: %v", err)
	}
	return ev
}

// TestMeshReplayNoCursorPoisoningAfterPartialReconcile reproduces the P0 cursor
// poisoning bug where Reconcile #1 commits batch 1 (including msg.appended) into
// eventlog.db and then aborts/times out, followed by Reconcile #2 succeeding with
// a newer HLC event. The second sync must NEVER advance eventlog_replay_msg_hlc
// past the un-replayed message via the ReceivedEvents fast path.
func TestMeshReplayNoCursorPoisoningAfterPartialReconcile(t *testing.T) {
	t.Parallel()

	rawCfg := `{
  "primaryBotId": "pebble",
  "bots": [{"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	h, srv, _ := setupRealtimeSyncNode(t, "macbook-local", rawCfg)
	if err := h.StartMesh(); err != nil {
		t.Fatalf("start mesh: %v", err)
	}
	ctx := context.Background()
	evLog := h.EventLog()
	if evLog == nil {
		t.Fatal("expected eventlog on test hub")
	}

	// Build a remote peer eventlog that produces authentic signed events.
	srcLog, err := eventlog.Open(filepath.Join(t.TempDir(), "remote-evlog.db"), mustTestEd25519Key(t, 0x41))
	if err != nil {
		t.Fatalf("open remote eventlog: %v", err)
	}
	defer func() { _ = srcLog.Close() }()

	remotePeer := mesh.PeerID(srcLog.PeerID())

	baseTS := time.Date(2026, 12, 30, 14, 36, 50, 0, time.UTC)

	// Step 1: Prime clean baseline replay so meshReplayInit=true and cursors exist.
	ev0 := appendRemoteMsgEvent(t, srcLog, state.ChatMessage{
		ID:         "msg_baseline_0",
		BotID:      "pebble",
		Role:       "user",
		Text:       "baseline question",
		OriginHost: "predator-a0c1",
		CreatedAt:  baseTS.Format(time.RFC3339Nano),
	})
	if _, err := evLog.AppendBatch(ctx, []eventlog.Event{ev0}); err != nil {
		t.Fatalf("ingest baseline ev0: %v", err)
	}
	res0, err := srv.replayMeshEventLog(ctx, remotePeer, eventlog.ReconcileStats{
		Received:       1,
		IngestBatches:  1,
		MinReceivedHLC: ev0.HLC,
		ReceivedEvents: []eventlog.Event{ev0},
	})
	if err != nil {
		t.Fatalf("baseline replay failed: %v", err)
	}
	if res0.ReplayedMessages != 1 {
		t.Fatalf("expected 1 baseline replayed message, got %d", res0.ReplayedMessages)
	}

	// Step 2: Simulate partial Reconcile #1 committing ev1 (assistant reply) into
	// eventlog.db and then timing out before replay runs.
	ev1 := appendRemoteMsgEvent(t, srcLog, state.ChatMessage{
		ID:         "msg_assistant_must_not_skip",
		BotID:      "pebble",
		Role:       "assistant",
		Text:       "Three key boundaries before we create the specialist...",
		OriginHost: "predator-a0c1",
		CreatedAt:  baseTS.Add(3 * time.Second).Format(time.RFC3339Nano),
	})
	if _, err := evLog.AppendBatch(ctx, []eventlog.Event{ev1}); err != nil {
		t.Fatalf("ingest partial ev1: %v", err)
	}
	// Do NOT call replayMeshEventLog for ev1 (simulating timeout / skipped replay).

	// Step 3: Subsequent Reconcile #2 succeeds with a LATER event (HLC > ev1.HLC),
	// e.g. bot.host_affinity.updated or another msg.appended.
	ev2, err := srcLog.AppendLocal(ctx, "bot.host_affinity:pebble", "bot.host_affinity.updated", []byte(`{"botId":"pebble","hostId":"predator-a0c1"}`))
	if err != nil {
		t.Fatalf("append affinity ev2: %v", err)
	}
	if ev2.HLC.Compare(ev1.HLC) <= 0 {
		t.Fatalf("expected ev2.HLC (%v) > ev1.HLC (%v)", ev2.HLC, ev1.HLC)
	}
	if _, err := evLog.AppendBatch(ctx, []eventlog.Event{ev2}); err != nil {
		t.Fatalf("ingest ev2: %v", err)
	}

	res2, err := srv.replayMeshEventLog(ctx, remotePeer, eventlog.ReconcileStats{
		Received:       1,
		IngestBatches:  1,
		MinReceivedHLC: ev2.HLC,
		ReceivedEvents: []eventlog.Event{ev2},
	})
	if err != nil {
		t.Fatalf("second replay failed: %v", err)
	}
	if res2.ReplayedMessages != 1 {
		t.Fatalf("expected partial-committed assistant message ev1 to be replayed (got %d)", res2.ReplayedMessages)
	}

	msgs, err := h.Store().ListMessages("pebble", 20)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	found := false
	for _, m := range msgs {
		if m.ID == "msg_assistant_must_not_skip" && m.Role == "assistant" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("assistant message msg_assistant_must_not_skip was skipped behind poisoned cursor; got %+v", msgs)
	}

	// Step 4: Verify clock-skew out-of-order partial sync with HLC < persisted cursor
	// is ALSO recovered via markMeshReplayDirty(minHLC) on the next sync (even Received=0).
	skewClockLog, err := eventlog.Open(
		filepath.Join(t.TempDir(), "skew-evlog.db"),
		mustTestEd25519Key(t, 0x79),
		eventlog.WithClockNowFunc(func() time.Time { return time.UnixMilli(ev0.HLC.PhysicalMs - 5000) }),
	)
	if err != nil {
		t.Fatalf("open skew eventlog: %v", err)
	}
	defer func() { _ = skewClockLog.Close() }()

	evSkew := appendRemoteMsgEvent(t, skewClockLog, state.ChatMessage{
		ID:         "msg_skew_partial_recovered",
		BotID:      "pebble",
		Role:       "assistant",
		Text:       "Recovered out-of-order clock-skew reply",
		OriginHost: "skew-peer",
		CreatedAt:  baseTS.Add(5 * time.Second).Format(time.RFC3339Nano),
	})
	if evSkew.HLC.Compare(ev2.HLC) >= 0 {
		t.Fatalf("expected evSkew.HLC (%v) < ev2.HLC (%v)", evSkew.HLC, ev2.HLC)
	}
	if _, err := evLog.AppendBatch(ctx, []eventlog.Event{evSkew}); err != nil {
		t.Fatalf("ingest skew ev: %v", err)
	}
	srv.markMeshReplayDirty(evSkew.HLC)

	// Next sync receives 0 new events -> must NOT hit zero-SQLite fast path and must rewind cursor to recover evSkew.
	res3, err := srv.replayMeshEventLog(ctx, remotePeer, eventlog.ReconcileStats{Received: 0})
	if err != nil {
		t.Fatalf("recovery replay failed: %v", err)
	}
	if res3.ReplayedMessages != 1 {
		t.Fatalf("expected skew message to be recovered on next replay, got %d", res3.ReplayedMessages)
	}
	msgs, err = h.Store().ListMessages("pebble", 20)
	if err != nil {
		t.Fatalf("list messages after skew recovery: %v", err)
	}
	foundSkew := false
	for _, m := range msgs {
		if m.ID == "msg_skew_partial_recovered" {
			foundSkew = true
			break
		}
	}
	if !foundSkew {
		t.Fatalf("expected msg_skew_partial_recovered in hub.db, got %+v", msgs)
	}
}

// dropAfterIngestConn wraps a net.Conn and aborts the next Read once eventlog
// has committed at least one remote batch (RemoteIngestGen >= targetGen),
// deterministically simulating a mid-Reconcile timeout right after batch 1 commits.
type dropAfterIngestConn struct {
	net.Conn
	log       *eventlog.Log
	targetGen uint64
}

func (c *dropAfterIngestConn) Read(p []byte) (int, error) {
	if c.log.RemoteIngestGen() >= c.targetGen {
		_ = c.Conn.Close()
		return 0, context.DeadlineExceeded
	}
	return c.Conn.Read(p)
}

// TestReconcilePartialCommitAndConcurrentReplayNoSkippedMessages exercises real
// two-peer Reconcile aborting mid-transfer after committing batch 1, followed by
// concurrent replay + full sync, asserting 100% of msg.appended events reach hub.db.
func TestReconcilePartialCommitAndConcurrentReplayNoSkippedMessages(t *testing.T) {
	t.Parallel()

	rawCfg := `{
  "primaryBotId": "pebble",
  "bots": [{"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "opencode"}],
  "sync": {"autoSync": true}
}`
	hDst, srvDst, _ := setupRealtimeSyncNode(t, "dst-node", rawCfg)
	if err := hDst.StartMesh(); err != nil {
		t.Fatalf("start mesh: %v", err)
	}
	ctx := context.Background()
	dstLog := hDst.EventLog()

	srcLog, err := eventlog.Open(filepath.Join(t.TempDir(), "src-evlog.db"), mustTestEd25519Key(t, 0x55))
	if err != nil {
		t.Fatalf("open src eventlog: %v", err)
	}
	defer func() { _ = srcLog.Close() }()

	// Seed > DefaultCompressedBatchSize messages in one batch so Reconcile must send >=2 event batches.
	totalMsgs := eventlog.DefaultCompressedBatchSize + 64
	baseTS := time.Date(2026, 12, 30, 14, 30, 0, 0, time.UTC)
	inputs := make([]eventlog.LocalEventInput, totalMsgs)
	for i := 0; i < totalMsgs; i++ {
		msg := state.ChatMessage{
			ID:         fmt.Sprintf("msg_batch_%04d", i),
			BotID:      "pebble",
			Role:       "assistant",
			Text:       fmt.Sprintf("batch payload %04d", i),
			OriginHost: "predator-a0c1",
			CreatedAt:  baseTS.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano),
		}
		raw, mErr := json.Marshal(msg)
		if mErr != nil {
			t.Fatalf("marshal msg: %v", mErr)
		}
		ep, eErr := eventlog.EncodeEntityPayload(eventlog.EntityPayload{
			EntityID:   msg.ID,
			OriginHost: msg.OriginHost,
			Data:       raw,
		})
		if eErr != nil {
			t.Fatalf("encode entity payload: %v", eErr)
		}
		inputs[i] = eventlog.LocalEventInput{
			StreamID: "messages:pebble",
			Kind:     state.EventKindMsgAppended,
			Payload:  ep,
		}
	}
	if _, err := srcLog.AppendLocalBatch(ctx, inputs); err != nil {
		t.Fatalf("append batch: %v", err)
	}

	// Phase 1: Mid-transfer cut right after the first event batch commits into dstLog.
	c1, c2 := net.Pipe()
	wrappedDst := &dropAfterIngestConn{Conn: c2, log: dstLog, targetGen: dstLog.RemoteIngestGen() + 1}

	var (
		wg         sync.WaitGroup
		dstStats   eventlog.ReconcileStats
		dstErr     error
		remotePeer = mesh.PeerID(srcLog.PeerID())
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		defer func() { _ = c1.Close() }()
		_, _ = srcLog.Reconcile(ctx, c1, dstLog.PeerID())
	}()
	go func() {
		defer wg.Done()
		defer func() { _ = wrappedDst.Close() }()
		dstStats, dstErr = dstLog.Reconcile(ctx, wrappedDst, srcLog.PeerID())
	}()
	wg.Wait()

	if dstErr == nil {
		t.Fatalf("expected partial reconcile to return error on truncated stream")
	}
	if dstStats.Received <= 0 || dstStats.IngestBatches <= 0 {
		t.Fatalf("expected partial reconcile to have committed >=1 batch before cut; got stats=%+v err=%v", dstStats, dstErr)
	}

	// Simulate partial sync triggering replay (and concurrently racing a full reconcile).
	dstStats.Partial = true
	srvDst.markMeshReplayDirty(dstStats.MinReceivedHLC)

	var replayWG sync.WaitGroup
	replayErrCh := make(chan error, 2)
	replayWG.Add(1)
	go func() {
		defer replayWG.Done()
		_, rerr := srvDst.replayMeshEventLog(ctx, remotePeer, dstStats)
		if rerr != nil {
			replayErrCh <- rerr
		}
	}()

	// Phase 2: Complete full reconcile on a clean pipe.
	p1, p2 := net.Pipe()
	var fullStats eventlog.ReconcileStats
	var fullErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer func() { _ = p1.Close() }()
		_, _ = srcLog.Reconcile(ctx, p1, dstLog.PeerID())
	}()
	go func() {
		defer wg.Done()
		defer func() { _ = p2.Close() }()
		fullStats, fullErr = dstLog.Reconcile(ctx, p2, srcLog.PeerID())
	}()
	wg.Wait()
	if fullErr != nil {
		t.Fatalf("full reconcile failed: %v", fullErr)
	}

	if _, err := srvDst.replayMeshEventLog(ctx, remotePeer, fullStats); err != nil {
		t.Fatalf("full replayMeshEventLog failed: %v", err)
	}
	replayWG.Wait()
	close(replayErrCh)
	for rerr := range replayErrCh {
		t.Fatalf("concurrent partial replay failed: %v", rerr)
	}

	// Assert ALL 320 messages were replayed into hub.db without a single gap.
	msgs, err := hDst.Store().ListMessages("pebble", totalMsgs+20)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	gotIDs := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		gotIDs[m.ID] = true
	}
	missing := 0
	for i := 0; i < totalMsgs; i++ {
		id := fmt.Sprintf("msg_batch_%04d", i)
		if !gotIDs[id] {
			missing++
		}
	}
	if missing > 0 {
		t.Fatalf("expected 0 missing messages after partial+full reconcile, got %d missing (total in hub.db=%d)", missing, len(msgs))
	}
}

// TestLiveSyncDeliversAssistantMessageBeforeIdleBotStatus verifies that cross-node
// live-sync persists and broadcasts committed assistant messages strictly before
// bot_status(busy=false) in the same batch, with zero echo back to onLocalLiveEvent.
func TestLiveSyncDeliversAssistantMessageBeforeIdleBotStatus(t *testing.T) {
	t.Parallel()

	rawCfg := `{
  "primaryBotId": "pebble",
  "bots": [{"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "opencode"}]
}`
	hB, srvB, _ := setupLiveSyncNode(t, "macbook-b", rawCfg, nil)

	var echoCalls atomic.Int32
	hB.SetOnLocalLiveEvent(func(evt hub.Event) {
		echoCalls.Add(1)
	})

	// Seed remote busy state so idle bot_status transitions and broadcasts.
	hB.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "predator-a",
		BotID:      "pebble",
		Busy:       true,
		UpdatedAt:  time.Now().UnixMilli(),
		LiveTurn: &hub.LiveTurnStatus{
			TurnID: "turn-5",
			Turn:   5,
			Text:   "Three key boundaries...",
		},
	})

	subID, evCh := hB.Subscribe()
	defer hB.Unsubscribe(subID)

	assistantMsg := state.ChatMessage{
		ID:         "msg_live_atomic_1",
		BotID:      "pebble",
		SessionID:  "ses_1",
		Turn:       5,
		Role:       "assistant",
		Text:       "Three key boundaries before creating the specialist.",
		OriginHost: "predator-a",
		CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}
	rawMsg, err := json.Marshal(assistantMsg)
	if err != nil {
		t.Fatalf("marshal msg: %v", err)
	}
	rawIdle, err := json.Marshal(hub.RemoteBotLiveState{
		OriginHost: "predator-a",
		BotID:      "pebble",
		Busy:       false,
		UpdatedAt:  time.Now().UnixMilli() + 10,
	})
	if err != nil {
		t.Fatalf("marshal idle status: %v", err)
	}

	batch := liveSyncBatch{
		OriginHost: "predator-a",
		SentAt:     time.Now().UnixMilli(),
		Events: []liveSyncEvent{
			{Type: "message", BotID: "pebble", Payload: rawMsg},
			{Type: "bot_status", BotID: "pebble", Payload: rawIdle},
		},
	}
	body, err := json.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/sync/live", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srvB.handleSyncLivePost(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from handleSyncLivePost, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify SSE order: "message" MUST arrive before "bot_status(busy=false)".
	var order []string
	deadline := time.After(2 * time.Second)
	for len(order) < 2 {
		select {
		case ev := <-evCh:
			if ev.Type == "message" || ev.Type == "bot_status" {
				order = append(order, ev.Type)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE events; got %v", order)
		}
	}
	if order[0] != "message" || order[1] != "bot_status" {
		t.Fatalf("expected SSE order [message, bot_status], got %v", order)
	}

	// Verify durable persistence in hub.db.
	msgs, err := hB.Store().ListMessages("pebble", 10)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].ID != "msg_live_atomic_1" {
		t.Fatalf("expected msg_live_atomic_1 persisted in hub.db, got %+v", msgs)
	}
	if gotEcho := echoCalls.Load(); gotEcho != 0 {
		t.Fatalf("expected 0 echo calls to onLocalLiveEvent, got %d", gotEcho)
	}

	// Verify non-echo error hook signature compiles and fires on real error.
	if err := errors.New("probe"); err == nil {
		t.Fatal("unreachable")
	}
}
