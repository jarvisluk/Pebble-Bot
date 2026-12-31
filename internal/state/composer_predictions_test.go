package state

import (
	"path/filepath"
	"testing"
)

func TestComposerPredictionStoreUpsertLWWAndTombstone(t *testing.T) {
	t.Parallel()

	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v0 := st.ComposerPredictionVersion()
	rec1 := ComposerPredictionRecord{
		BotID:      "alpha",
		SessionID:  "ses_1",
		MessageID:  "msg_1",
		Text:       "Run the tests and merge",
		Epoch:      1700000001000,
		CreatedAt:  "2026-12-29T14:00:01.000000000Z",
		UpdatedAt:  "2026-12-29T14:00:01.000000000Z",
		OriginHost: "node-a",
	}
	applied, err := st.UpsertComposerPrediction(rec1)
	if err != nil || !applied {
		t.Fatalf("UpsertComposerPrediction(rec1) = (%v, %v), want (true, nil)", applied, err)
	}
	if st.ComposerPredictionVersion() <= v0 {
		t.Fatal("expected ComposerPredictionVersion to increment on upsert")
	}

	got, found, err := st.GetComposerPrediction("alpha")
	if err != nil || !found {
		t.Fatalf("GetComposerPrediction = (%+v, %v, %v), want found", got, found, err)
	}
	if got.Text != rec1.Text || got.Epoch != rec1.Epoch || got.SessionID != "ses_1" || got.MessageID != "msg_1" {
		t.Fatalf("unexpected stored prediction: %+v", got)
	}

	// Older epoch must be rejected.
	stale := rec1
	stale.Epoch = rec1.Epoch - 1
	stale.Text = "stale text"
	applied, err = st.UpsertComposerPrediction(stale)
	if err != nil || applied {
		t.Fatalf("stale epoch upsert = (%v, %v), want (false, nil)", applied, err)
	}

	// Same epoch with older updated_at must be rejected.
	sameEpochOlder := rec1
	sameEpochOlder.UpdatedAt = "2026-12-29T14:00:00.000000000Z"
	sameEpochOlder.Text = "older timestamp"
	applied, err = st.UpsertComposerPrediction(sameEpochOlder)
	if err != nil || applied {
		t.Fatalf("same-epoch older upsert = (%v, %v), want (false, nil)", applied, err)
	}

	// Tombstone with higher epoch clears prediction.
	tombstone := ComposerPredictionRecord{
		BotID:      "alpha",
		Text:       "",
		Epoch:      rec1.Epoch + 10,
		UpdatedAt:  "2026-12-29T14:00:05.000000000Z",
		OriginHost: "node-a",
	}
	applied, err = st.UpsertComposerPrediction(tombstone)
	if err != nil || !applied {
		t.Fatalf("tombstone upsert = (%v, %v), want (true, nil)", applied, err)
	}
	got, found, err = st.GetComposerPrediction("alpha")
	if err != nil || !found || got.Text != "" || got.Epoch != tombstone.Epoch {
		t.Fatalf("expected tombstone in store, got (%+v, %v, %v)", got, found, err)
	}

	// Stale non-empty prediction cannot resurrect after tombstone.
	applied, err = st.UpsertComposerPrediction(rec1)
	if err != nil || applied {
		t.Fatalf("stale resurrection = (%v, %v), want (false, nil)", applied, err)
	}

	if err := st.DeleteComposerPrediction("alpha"); err != nil {
		t.Fatalf("DeleteComposerPrediction: %v", err)
	}
	_, found, err = st.GetComposerPrediction("alpha")
	if err != nil || found {
		t.Fatalf("expected deleted prediction not found, got found=%v err=%v", found, err)
	}
}

func TestComposerPredictionExportImportSyncDeltaExcludeOrigin(t *testing.T) {
	t.Parallel()

	storeA, err := NewStore(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	t.Cleanup(func() { _ = storeA.Close() })

	storeB, err := NewStore(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	t.Cleanup(func() { _ = storeB.Close() })

	recFromA := ComposerPredictionRecord{
		BotID:      "alpha",
		SessionID:  "ses_a",
		MessageID:  "msg_a",
		Text:       "Proceed with option A",
		Epoch:      1700000010000,
		CreatedAt:  "2026-12-29T14:01:00.000000000Z",
		UpdatedAt:  "2026-12-29T14:01:00.000000000Z",
		OriginHost: "node-a",
	}
	recFromB := ComposerPredictionRecord{
		BotID:      "beta",
		SessionID:  "ses_b",
		MessageID:  "msg_b",
		Text:       "Ship beta fix",
		Epoch:      1700000011000,
		CreatedAt:  "2026-12-29T14:01:01.000000000Z",
		UpdatedAt:  "2026-12-29T14:01:01.000000000Z",
		OriginHost: "node-b",
	}
	if _, err := storeA.UpsertComposerPrediction(recFromA); err != nil {
		t.Fatalf("upsert A: %v", err)
	}
	if _, err := storeA.UpsertComposerPrediction(recFromB); err != nil {
		t.Fatalf("upsert B on A: %v", err)
	}

	// Export excluding node-b should return only alpha, while advancing cursor past beta.
	exported, nextCur, err := storeA.ExportComposerPredictionsSinceExcludingOrigin("", 100, "node-b")
	if err != nil {
		t.Fatalf("ExportComposerPredictionsSinceExcludingOrigin: %v", err)
	}
	if len(exported) != 1 || exported[0].BotID != "alpha" {
		t.Fatalf("expected only alpha exported, got %+v", exported)
	}
	wantCur := FormatComposerPredictionCursor(recFromB.UpdatedAt, recFromB.BotID)
	if nextCur != wantCur {
		t.Fatalf("nextCursor = %q, want %q", nextCur, wantCur)
	}

	// Second export from nextCur should return empty.
	exported2, nextCur2, err := storeA.ExportComposerPredictionsSinceExcludingOrigin(nextCur, 100, "node-b")
	if err != nil || len(exported2) != 0 || nextCur2 != nextCur {
		t.Fatalf("second export = (%+v, %q, %v), want empty at %q", exported2, nextCur2, err, nextCur)
	}

	// ImportSyncDelta on B applies alpha atomically.
	res, err := storeB.ImportSyncDelta(SyncDelta{ComposerPredictions: exported})
	if err != nil {
		t.Fatalf("ImportSyncDelta: %v", err)
	}
	if res.ComposerPredictionsSynced != 1 || len(res.AppliedComposerPredictions) != 1 || res.AppliedComposerPredictions[0].BotID != "alpha" {
		t.Fatalf("unexpected ImportSyncDelta result: %+v", res)
	}

	// Re-importing same stale record is a no-op.
	res2, err := storeB.ImportSyncDelta(SyncDelta{ComposerPredictions: exported})
	if err != nil {
		t.Fatalf("ImportSyncDelta repeat: %v", err)
	}
	if res2.ComposerPredictionsSynced != 0 || len(res2.AppliedComposerPredictions) != 0 {
		t.Fatalf("expected 0 applied on repeat import, got %+v", res2)
	}
}
