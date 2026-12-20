package state

import (
	"bot-hub/internal/vault"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedR13VaultStore(tb testing.TB, count int) (*Store, string, string) {
	tb.Helper()
	st, err := NewStore(filepath.Join(tb.TempDir(), "hub.db"))
	if err != nil {
		tb.Fatalf("NewStore: %v", err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	records := make([]vault.StoredRecord, count)
	for i := 0; i < count; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		records[i] = vault.StoredRecord{
			ID:            fmt.Sprintf("v_%04d", i),
			Kind:          "secret",
			Title:         fmt.Sprintf("Secret %d", i),
			Hosts:         []string{"example.com"},
			Tags:          []string{"prod"},
			KeyID:         "k1",
			SaltHex:       "00112233",
			NonceHex:      "44556677",
			CiphertextB64: "YWJjZA==",
			OriginHost:    "host-a",
			CreatedAt:     ts,
			UpdatedAt:     ts,
		}
	}
	if err := st.UpsertVaultRecordsBatch(records); err != nil {
		tb.Fatalf("UpsertVaultRecordsBatch: %v", err)
	}
	latestTS := base.Add(time.Duration(count-1) * time.Second).Format(time.RFC3339Nano)
	deltaTS := base.Add(time.Duration(count-6) * time.Second).Format(time.RFC3339Nano)
	return st, latestTS, deltaTS
}

func BenchmarkR13_ListVaultRecordsUpdatedAfter_Idle(b *testing.B) {
	st, latestTS, _ := seedR13VaultStore(b, 100)
	// Warm vault snapshot cache.
	if _, err := st.ListVaultRecords(true); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := st.ListVaultRecordsUpdatedAfter(latestTS)
		if err != nil || len(out) != 0 {
			b.Fatalf("err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR13_ListVaultRecordsUpdatedAfter_Delta(b *testing.B) {
	st, _, deltaTS := seedR13VaultStore(b, 100)
	if _, err := st.ListVaultRecords(true); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := st.ListVaultRecordsUpdatedAfter(deltaTS)
		if err != nil || len(out) != 5 {
			b.Fatalf("err=%v len=%d", err, len(out))
		}
	}
}

func BenchmarkR13_UpsertVaultRecord_Single(b *testing.B) {
	st, _, _ := seedR13VaultStore(b, 20)
	rec := vault.StoredRecord{
		ID:            "v_hot_upsert",
		Kind:          "secret",
		Title:         "Hot Secret",
		Hosts:         []string{"api.example.com"},
		Tags:          []string{"prod"},
		KeyID:         "k1",
		SaltHex:       "00112233",
		NonceHex:      "44556677",
		CiphertextB64: "YWJjZA==",
		OriginHost:    "host-a",
		CreatedAt:     "2026-12-01T00:00:00Z",
		UpdatedAt:     "2026-12-01T00:00:01Z",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.UpsertVaultRecord(rec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR13_ExportSyncDelta_SteadyState(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = st.ImportSessions([]SyncSessionRow{
		{ID: "sess-1", BotID: "bot-1", Status: "active", CreatedAt: now, LastActiveAt: now},
	})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := st.ImportRoutineRuns([]RoutineRun{
		{ID: "run-1", BotID: "bot-1", RoutineID: "r-1", Trigger: "schedule", Status: "ok", Delivery: "receipt", StartedAt: now, FinishedAt: now},
	}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.ImportRoutineErrorAcks([]RoutineErrorAck{
		{BotID: "bot-1", RoutineID: "r-1", AckedAt: now},
	}); err != nil {
		b.Fatal(err)
	}
	_, msgCursor, _ := st.ExportMessagesSince(0, 100)
	_, runCursor, _ := st.ExportRoutineRunsSince("", 100)
	_, ackCursor, _ := st.ExportRoutineErrorAcksSince("", 100)
	_, sessCursor, _ := st.ExportSessionsSince("", 100)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := st.ExportMessagesSince(msgCursor, 500); err != nil {
			b.Fatal(err)
		}
		if _, _, err := st.ExportRoutineRunsSince(runCursor, 500); err != nil {
			b.Fatal(err)
		}
		if _, _, err := st.ExportRoutineErrorAcksSince(ackCursor, 500); err != nil {
			b.Fatal(err)
		}
		if _, _, err := st.ExportSessionsSince(sessCursor, 500); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR13_SetMeta_Prepared(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.SetMeta("sync_cursor:bench", "2026-12-18T00:00:00.000000000Z"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestR13_ListVaultRecordsUpdatedAfter_OrderAndDefensiveClone(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	t1 := "2026-12-01T00:00:01.000000000Z"
	t2 := "2026-12-01T00:00:02.000000000Z"
	t3 := "2026-12-01T00:00:03.000000000Z"
	if err := st.UpsertVaultRecordsBatch([]vault.StoredRecord{
		{ID: "v_b", Kind: "secret", Title: "B", Hosts: []string{"b.example"}, KeyID: "k1", SaltHex: "00", NonceHex: "00", CiphertextB64: "AA==", CreatedAt: t2, UpdatedAt: t2},
		{ID: "v_a", Kind: "secret", Title: "A", Hosts: []string{"a.example"}, KeyID: "k1", SaltHex: "00", NonceHex: "00", CiphertextB64: "AA==", CreatedAt: t2, UpdatedAt: t2},
		{ID: "v_old", Kind: "secret", Title: "Old", Hosts: []string{"old.example"}, KeyID: "k1", SaltHex: "00", NonceHex: "00", CiphertextB64: "AA==", CreatedAt: t1, UpdatedAt: t1},
		{ID: "v_new", Kind: "secret", Title: "New", Hosts: []string{"new.example"}, KeyID: "k1", SaltHex: "00", NonceHex: "00", CiphertextB64: "AA==", CreatedAt: t3, UpdatedAt: t3},
	}); err != nil {
		t.Fatal(err)
	}

	// Idle after latest timestamp returns nil/empty.
	idle, err := st.ListVaultRecordsUpdatedAfter(t3)
	if err != nil || len(idle) != 0 {
		t.Fatalf("idle: len=%d err=%v", len(idle), err)
	}

	// Delta after t1 must be sorted updated_at ASC, id ASC: v_a (t2), v_b (t2), v_new (t3).
	got, err := st.ListVaultRecordsUpdatedAfter(t1)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"v_a", "v_b", "v_new"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len=%d, want %d", len(got), len(wantIDs))
	}
	for i, w := range wantIDs {
		if got[i].ID != w {
			t.Fatalf("idx %d: got %q, want %q", i, got[i].ID, w)
		}
	}

	// Mutating returned slice must not corrupt cached snapshot.
	got[0].Hosts[0] = "mutated.example"
	got2, err := st.ListVaultRecordsUpdatedAfter(t1)
	if err != nil {
		t.Fatal(err)
	}
	if got2[0].Hosts[0] != "a.example" {
		t.Fatalf("cache mutated: got %q", got2[0].Hosts[0])
	}
}
