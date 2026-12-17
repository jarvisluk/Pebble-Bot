package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTestHubWithEventLog(tb testing.TB) (*Hub, *state.Store) {
	tb.Helper()
	dir := tb.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		tb.Fatalf("mkdir ws: %v", err)
	}
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = store.Close() })

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		tb.Fatalf("ed25519.GenerateKey: %v", err)
	}
	if _, err := h.OpenEventLog(filepath.Join(dir, "state", "eventlog.db"), priv); err != nil {
		tb.Fatalf("OpenEventLog: %v", err)
	}
	tb.Cleanup(h.Close)
	return h, store
}

func TestAttachmentSaveHardlinksIntoEventLogBlob(t *testing.T) {
	t.Parallel()
	h, store := openTestHubWithEventLog(t)

	evLog := h.EventLog()
	if evLog == nil {
		t.Fatalf("expected Hub to initialize EventLog")
	}

	payload := bytes.Repeat([]byte("zero-copy-hardlink-attachment-payload-"), 1024)
	att, err := h.SaveInboundAttachment("alpha", "report.bin", payload)
	if err != nil {
		t.Fatalf("SaveInboundAttachment: %v", err)
	}
	rec, found, err := store.GetAttachment(att.Media.ID)
	if err != nil || !found {
		t.Fatalf("GetAttachment(%s): found=%v err=%v", att.Media.ID, found, err)
	}
	if rec.BlobHash == "" {
		t.Fatalf("expected non-empty BlobHash on attachment record")
	}
	hash, err := eventlog.ParseBlobHash(rec.BlobHash)
	if err != nil {
		t.Fatalf("ParseBlobHash(%q): %v", rec.BlobHash, err)
	}

	mediaPath := filepath.Join(h.MediaDir(), rec.StorageMediaID())
	blobPath := evLog.BlobPath(hash)
	mediaInfo, err := os.Stat(mediaPath)
	if err != nil {
		t.Fatalf("stat mediaPath: %v", err)
	}
	blobInfo, err := os.Stat(blobPath)
	if err != nil {
		t.Fatalf("stat blobPath: %v", err)
	}
	if !os.SameFile(mediaInfo, blobInfo) {
		t.Fatalf("expected hardlink inode equality between %s and %s", mediaPath, blobPath)
	}

	// RunAttachmentGC removing expired staged media file must leave EventLog blob intact.
	cleaned := h.RunAttachmentGC(time.Now().UTC().Add(48 * time.Hour))
	if cleaned < 1 {
		t.Fatalf("expected RunAttachmentGC to clean expired staged attachment, got %d", cleaned)
	}
	if _, err := os.Stat(mediaPath); !os.IsNotExist(err) {
		t.Fatalf("expected mediaPath to be unlinked by GC, err=%v", err)
	}
	has, err := evLog.HasBlob(context.Background(), hash)
	if err != nil || !has {
		t.Fatalf("expected EventLog blob to remain intact after mediaDir unlink: has=%v err=%v", has, err)
	}
}

func TestEventLogMirrorBatchCompatibilityAndFlushBarrier(t *testing.T) {
	t.Parallel()
	h, _ := openTestHubWithEventLog(t)

	bridge := h.EventLogBridge()
	if bridge == nil || bridge.Log() == nil {
		t.Fatalf("expected EventLogBridge to be initialized")
	}

	// Verify 100% byte-for-byte payload/stream/kind parity with RecordMessage.
	sample := state.ChatMessage{
		ID:        "msg_parity_1",
		BotID:     "alpha",
		Role:      "user",
		From:      "web",
		Text:      "parity check message",
		CreatedAt: "2026-12-17T10:00:00Z",
	}
	encoded, ok := encodeChatMessageMirrorEvent(bridge, sample)
	if !ok {
		t.Fatalf("encodeChatMessageMirrorEvent returned ok=false")
	}
	refEv, err := bridge.RecordMessage(context.Background(), sample)
	if err != nil {
		t.Fatalf("RecordMessage: %v", err)
	}
	if encoded.StreamID != refEv.StreamID || encoded.Kind != refEv.Kind || !bytes.Equal(encoded.Payload, refEv.Payload) {
		t.Fatalf("mirror batch event format diverges from RecordMessage:\ngot:  stream=%q kind=%q payload=%x\nwant: stream=%q kind=%q payload=%x",
			encoded.StreamID, encoded.Kind, encoded.Payload, refEv.StreamID, refEv.Kind, refEv.Payload)
	}

	// Enqueue 100 messages with an interleaved FlushEventLog barrier after 50.
	const total = 100
	for i := 0; i < total; i++ {
		h.enqueueEventLogMessage(state.ChatMessage{
			ID:        fmt.Sprintf("msg_batch_%03d", i),
			BotID:     "alpha",
			Role:      "user",
			From:      "web",
			Text:      fmt.Sprintf("batch message %d", i),
			CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
		}, false)
		if i == 49 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := h.FlushEventLog(ctx); err != nil {
				cancel()
				t.Fatalf("mid FlushEventLog: %v", err)
			}
			cancel()
			evs, qerr := bridge.Log().QueryStream(context.Background(), state.MessageStreamID("alpha"), eventlog.HLC{}, 0)
			if qerr != nil {
				t.Fatalf("QueryStream at barrier: %v", qerr)
			}
			// 1 parity event + 50 batch events = 51
			if len(evs) != 51 {
				t.Fatalf("after mid barrier got %d events, want 51", len(evs))
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.FlushEventLog(ctx); err != nil {
		t.Fatalf("final FlushEventLog: %v", err)
	}

	evs, err := bridge.Log().QueryStream(ctx, state.MessageStreamID("alpha"), eventlog.HLC{}, 0)
	if err != nil {
		t.Fatalf("QueryStream final: %v", err)
	}
	if len(evs) != total+1 {
		t.Fatalf("final event count = %d, want %d", len(evs), total+1)
	}
	// Verify FIFO ordering and payload decode on all 100 batched messages.
	for i := 0; i < total; i++ {
		ep, err := eventlog.DecodeEntityPayload(evs[i+1].Payload)
		if err != nil {
			t.Fatalf("DecodeEntityPayload[%d]: %v", i, err)
		}
		var decoded state.ChatMessage
		if err := json.Unmarshal(ep.Data, &decoded); err != nil {
			t.Fatalf("Unmarshal[%d]: %v", i, err)
		}
		wantID := fmt.Sprintf("msg_batch_%03d", i)
		if decoded.ID != wantID {
			t.Fatalf("event[%d] msg ID = %q, want %q", i, decoded.ID, wantID)
		}
	}
}

func BenchmarkEventLogMirrorBatch(b *testing.B) {
	ctx := context.Background()
	const batchSize = 64

	b.Run("PerMessage_RecordMessage_64", func(b *testing.B) {
		h, _ := openTestHubWithEventLog(b)
		bridge := h.EventLogBridge()
		if bridge == nil {
			b.Fatalf("expected non-nil EventLogBridge")
		}
		ts := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for j := 0; j < batchSize; j++ {
				if _, err := bridge.RecordMessage(ctx, state.ChatMessage{
					ID:        fmt.Sprintf("msg_pm_%d_%d", i, j),
					BotID:     "alpha",
					Role:      "user",
					From:      "web",
					Text:      "benchmark chat message payload",
					CreatedAt: ts,
				}); err != nil {
					b.Fatalf("RecordMessage: %v", err)
				}
			}
		}
	})

	b.Run("BatchedMirror_Worker_64", func(b *testing.B) {
		h, _ := openTestHubWithEventLog(b)
		if h.EventLogBridge() == nil {
			b.Fatalf("expected non-nil EventLogBridge")
		}
		ts := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			for j := 0; j < batchSize; j++ {
				h.enqueueEventLogMessage(state.ChatMessage{
					ID:        fmt.Sprintf("msg_bm_%d_%d", i, j),
					BotID:     "alpha",
					Role:      "user",
					From:      "web",
					Text:      "benchmark chat message payload",
					CreatedAt: ts,
				}, false)
			}
			if err := h.FlushEventLog(ctx); err != nil {
				b.Fatalf("FlushEventLog: %v", err)
			}
		}
		b.StopTimer()
		if cnt, err := h.EventLog().CountEvents(ctx); err != nil || cnt != int64(b.N*batchSize) {
			b.Fatalf("CountEvents = (%d, %v), want %d", cnt, err, b.N*batchSize)
		}
	})
}
