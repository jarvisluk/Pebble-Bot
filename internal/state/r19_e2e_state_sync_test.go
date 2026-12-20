package state

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func seedR19ProductionScaleDB(tb testing.TB) (*Store, []SyncFileRecord) {
	tb.Helper()
	dbPath := filepath.Join(tb.TempDir(), "hub.db")
	st, err := NewStore(dbPath)
	if err != nil {
		tb.Fatalf("NewStore(%s): %v", dbPath, err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	baseTS := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)

	// 1. Seed 7,500 sync_files rows across bots & workspaces.
	syncFiles := make([]SyncFileRecord, 7500)
	for i := range syncFiles {
		botIdx := i % 15
		syncFiles[i] = SyncFileRecord{
			Path:      fmt.Sprintf("workspaces/bot-%02d/dir-%02d/file-%05d.md", botIdx, i%25, i),
			SHA256:    fmt.Sprintf("%064x", i+1),
			Size:      int64(1024 + (i%512)*16),
			MTimeUnix: baseTS.Add(time.Duration(i) * time.Second).Unix(),
			Deleted:   false,
			VCJSON:    fmt.Sprintf(`{"mac-mini":%d}`, (i%7)+1),
			UpdatedBy: "mac-mini",
			UpdatedAt: formatFixedUTC(baseTS.Add(time.Duration(i) * time.Second)),
		}
	}
	if err := st.UpsertSyncFilesBatch(syncFiles); err != nil {
		tb.Fatalf("seed sync_files: %v", err)
	}

	// 2. Seed 50 sessions.
	sessions := make([]SyncSessionRow, 50)
	for i := range sessions {
		status := "archived"
		endedAt := formatFixedUTC(baseTS.Add(time.Duration(i*60+30) * time.Second))
		if i%5 == 0 {
			status = "active"
			endedAt = ""
		}
		sessions[i] = SyncSessionRow{
			ID:           fmt.Sprintf("seed-sess-%03d", i),
			BotID:        fmt.Sprintf("bot-%02d", i%10),
			Title:        fmt.Sprintf("Seed Session %03d", i),
			Status:       status,
			TurnCount:    (i % 12) + 1,
			CostUSD:      0.01 * float64(i+1),
			Harness:      "claude-code",
			Model:        "claude-sonnet-4-6",
			OwnerHost:    "mac-mini",
			CreatedAt:    formatFixedUTC(baseTS.Add(time.Duration(i*60) * time.Second)),
			LastActiveAt: formatFixedUTC(baseTS.Add(time.Duration(i*60+20) * time.Second)),
			EndedAt:      endedAt,
		}
	}
	if _, err := st.ImportSessions(sessions); err != nil {
		tb.Fatalf("seed sessions: %v", err)
	}

	// 3. Seed 1,000 messages.
	msgs := make([]SyncMessageRow, 1000)
	for i := range msgs {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs[i] = SyncMessageRow{
			MsgUID:     fmt.Sprintf("seed-msg-%05d", i),
			SessionID:  fmt.Sprintf("seed-sess-%03d", i%50),
			BotID:      fmt.Sprintf("bot-%02d", i%10),
			Turn:       (i / 2) + 1,
			Role:       role,
			Sender:     role,
			Text:       fmt.Sprintf("Seed message payload #%d for WAL contention testing.", i),
			OriginHost: "mac-mini",
			CreatedAt:  formatFixedUTC(baseTS.Add(time.Duration(i) * time.Second)),
		}
	}
	if _, err := st.ImportMessagesDetailed(msgs); err != nil {
		tb.Fatalf("seed messages: %v", err)
	}

	// 4. Seed 200 routine runs.
	runs := make([]RoutineRun, 200)
	for i := range runs {
		runs[i] = RoutineRun{
			ID:         fmt.Sprintf("seed-run-%04d", i),
			BotID:      fmt.Sprintf("bot-%02d", i%10),
			RoutineID:  fmt.Sprintf("routine-%02d", i%8),
			Trigger:    "cron",
			Status:     "ok",
			Delivery:   "chat",
			Output:     "ok",
			DurationMs: 250 + int64(i),
			StartedAt:  formatFixedUTC(baseTS.Add(time.Duration(i*10) * time.Second)),
			FinishedAt: formatFixedUTC(baseTS.Add(time.Duration(i*10+2) * time.Second)),
			SlotKey:    fmt.Sprintf("seed-slot-%04d", i),
		}
	}
	if _, err := st.ImportRoutineRuns(runs); err != nil {
		tb.Fatalf("seed routine_runs: %v", err)
	}

	return st, syncFiles
}

func makeRealisticDelta(iter int, baseTS time.Time) SyncDelta {
	ts := baseTS.Add(time.Duration(iter+1) * time.Minute)
	sessions := make([]SyncSessionRow, 5)
	for i := range sessions {
		sessions[i] = SyncSessionRow{
			ID:           fmt.Sprintf("delta-sess-%04d-%02d", iter, i),
			BotID:        fmt.Sprintf("bot-%02d", i%5),
			Title:        fmt.Sprintf("Delta Session %d-%d", iter, i),
			Status:       "active",
			TurnCount:    i + 1,
			CostUSD:      0.025,
			Harness:      "claude-code",
			Model:        "claude-sonnet-4-6",
			OwnerHost:    "macbook",
			CreatedAt:    formatFixedUTC(ts.Add(time.Duration(i) * time.Second)),
			LastActiveAt: formatFixedUTC(ts.Add(time.Duration(i+1) * time.Second)),
		}
	}
	messages := make([]SyncMessageRow, 50)
	for i := range messages {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		messages[i] = SyncMessageRow{
			MsgUID:     fmt.Sprintf("delta-msg-%04d-%03d", iter, i),
			SessionID:  sessions[i%5].ID,
			BotID:      sessions[i%5].BotID,
			Turn:       (i / 2) + 1,
			Role:       role,
			Sender:     role,
			Text:       fmt.Sprintf("Delta sync message iter=%d idx=%d", iter, i),
			OriginHost: "macbook",
			CreatedAt:  formatFixedUTC(ts.Add(time.Duration(i) * time.Millisecond * 100)),
		}
	}
	runs := make([]RoutineRun, 10)
	for i := range runs {
		runs[i] = RoutineRun{
			ID:         fmt.Sprintf("delta-run-%04d-%02d", iter, i),
			BotID:      fmt.Sprintf("bot-%02d", i%5),
			RoutineID:  fmt.Sprintf("routine-%02d", i%5),
			Trigger:    "cron",
			Status:     "ok",
			Delivery:   "chat",
			Output:     "completed",
			DurationMs: 120,
			StartedAt:  formatFixedUTC(ts.Add(time.Duration(i) * time.Second)),
			FinishedAt: formatFixedUTC(ts.Add(time.Duration(i+1) * time.Second)),
			SlotKey:    fmt.Sprintf("delta-slot-%04d-%02d", iter, i),
		}
	}
	acks := make([]RoutineErrorAck, 5)
	for i := range acks {
		acks[i] = RoutineErrorAck{
			BotID:        fmt.Sprintf("bot-%02d", i),
			RoutineID:    fmt.Sprintf("routine-%02d", i),
			AckedRunID:   runs[i].ID,
			AckedWatchAt: formatFixedUTC(ts),
			AckedAt:      formatFixedUTC(ts.Add(time.Duration(i+1) * time.Second)),
			OriginHost:   "macbook",
		}
	}
	return SyncDelta{
		Sessions:         sessions,
		Messages:         messages,
		RoutineRuns:      runs,
		RoutineErrorAcks: acks,
	}
}

func percentileDuration(sorted []time.Duration, pct float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * pct)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func TestR19_ImportSyncDelta_AtomicityAndSemantics(t *testing.T) {
	t.Parallel()
	baseTS := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)

	stUnified, err := NewStore(filepath.Join(t.TempDir(), "unified.db"))
	if err != nil {
		t.Fatalf("NewStore unified: %v", err)
	}
	defer stUnified.Close()

	stSeq, err := NewStore(filepath.Join(t.TempDir(), "seq.db"))
	if err != nil {
		t.Fatalf("NewStore seq: %v", err)
	}
	defer stSeq.Close()

	// Empty delta should be a pure no-op.
	emptyRes, err := stUnified.ImportSyncDelta(SyncDelta{})
	if err != nil {
		t.Fatalf("ImportSyncDelta(empty): %v", err)
	}
	if emptyRes.SessionsSynced != 0 || emptyRes.Messages.Affected != 0 || emptyRes.RoutineRunsInserted != 0 || emptyRes.RoutineAcksSynced != 0 {
		t.Fatalf("expected zero empty result, got %+v", emptyRes)
	}

	delta := makeRealisticDelta(0, baseTS)

	// Unified single-tx import.
	uRes, err := stUnified.ImportSyncDelta(delta)
	if err != nil {
		t.Fatalf("ImportSyncDelta: %v", err)
	}

	// Sequential 4-tx reference import.
	sSess, err := stSeq.ImportSessions(delta.Sessions)
	if err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}
	sMsgs, err := stSeq.ImportMessagesDetailed(delta.Messages)
	if err != nil {
		t.Fatalf("ImportMessagesDetailed: %v", err)
	}
	sRuns, err := stSeq.ImportRoutineRuns(delta.RoutineRuns)
	if err != nil {
		t.Fatalf("ImportRoutineRuns: %v", err)
	}
	sAcks, err := stSeq.ImportRoutineErrorAcks(delta.RoutineErrorAcks)
	if err != nil {
		t.Fatalf("ImportRoutineErrorAcks: %v", err)
	}

	if uRes.SessionsSynced != sSess {
		t.Fatalf("SessionsSynced = %d, want %d", uRes.SessionsSynced, sSess)
	}
	if uRes.Messages.Affected != sMsgs.Affected || len(uRes.Messages.Inserted) != len(sMsgs.Inserted) {
		t.Fatalf("Messages = %+v, want %+v", uRes.Messages, sMsgs)
	}
	if !slices.Equal(uRes.Messages.TouchedBots, sMsgs.TouchedBots) {
		t.Fatalf("TouchedBots = %v, want %v", uRes.Messages.TouchedBots, sMsgs.TouchedBots)
	}
	if uRes.RoutineRunsInserted != sRuns {
		t.Fatalf("RoutineRunsInserted = %d, want %d", uRes.RoutineRunsInserted, sRuns)
	}
	if uRes.RoutineAcksSynced != sAcks {
		t.Fatalf("RoutineAcksSynced = %d, want %d", uRes.RoutineAcksSynced, sAcks)
	}

	// Idempotent re-import should affect 0 new rows.
	uRes2, err := stUnified.ImportSyncDelta(delta)
	if err != nil {
		t.Fatalf("ImportSyncDelta idempotent: %v", err)
	}
	if uRes2.SessionsSynced != 0 || uRes2.Messages.Affected != 0 || uRes2.RoutineRunsInserted != 0 || uRes2.RoutineAcksSynced != 0 {
		t.Fatalf("expected 0 on idempotent re-import, got %+v", uRes2)
	}

	// Verify cache coherence: active session, latest routine run, routine ack map.
	sess, ok := stUnified.Get("bot-00")
	if !ok || sess.SessionID != delta.Sessions[0].ID {
		t.Fatalf("Get(bot-00) = (%+v, %v), want %s", sess, ok, delta.Sessions[0].ID)
	}
	latestRun, ok := stUnified.LatestRoutineRun("bot-00", "routine-00")
	if !ok || latestRun.ID == "" {
		t.Fatalf("LatestRoutineRun(bot-00, routine-00) missing after ImportSyncDelta")
	}
	if _, ok := stUnified.GetRoutineErrorAck("bot-00", "routine-00"); !ok {
		t.Fatalf("GetRoutineErrorAck(bot-00, routine-00) missing after ImportSyncDelta")
	}
}

func TestR19_SyncFilesCache_CoherencyAndNoOpFiltering(t *testing.T) {
	t.Parallel()
	st, seeded := seedR19ProductionScaleDB(t)

	// 1. First ListSyncFiles populates cache lazily in Path ASC order.
	list1, err := st.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles: %v", err)
	}
	if len(list1) != len(seeded) {
		t.Fatalf("len(list1) = %d, want %d", len(list1), len(seeded))
	}
	for i := 1; i < len(list1); i++ {
		if list1[i-1].Path >= list1[i].Path {
			t.Fatalf("ListSyncFiles not sorted at %d: %q >= %q", i, list1[i-1].Path, list1[i].Path)
		}
	}

	// 2. Shallow copy isolation: mutating returned slice must not corrupt cache.
	origPath0 := list1[0].Path
	list1[0].Path = "CORRUPTED/PATH"
	list2, err := st.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles(2): %v", err)
	}
	if list2[0].Path != origPath0 {
		t.Fatalf("cache corrupted by caller slice mutation: got %q, want %q", list2[0].Path, origPath0)
	}

	// 3. No-op UpsertSyncFile and UpsertSyncFilesBatch must not bump cache version.
	verBeforeNoOp := st.syncFilesCache.ver.Load()
	if err := st.UpsertSyncFile(list2[0]); err != nil {
		t.Fatalf("no-op UpsertSyncFile: %v", err)
	}
	if err := st.UpsertSyncFilesBatch(list2); err != nil {
		t.Fatalf("no-op UpsertSyncFilesBatch(7500): %v", err)
	}
	if gotVer := st.syncFilesCache.ver.Load(); gotVer != verBeforeNoOp {
		t.Fatalf("no-op upserts bumped syncFilesCache.ver from %d to %d", verBeforeNoOp, gotVer)
	}

	// 4. Real UpsertSyncFile update + insert keeps cache coherent with SQLite.
	updatedRec := list2[10]
	updatedRec.SHA256 = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	updatedRec.Size = 99999
	if err := st.UpsertSyncFile(updatedRec); err != nil {
		t.Fatalf("UpsertSyncFile update: %v", err)
	}
	newRec := SyncFileRecord{
		Path:      "workspaces/bot-00/aaa-brand-new.md",
		SHA256:    "1111111111111111111111111111111111111111111111111111111111111111",
		Size:      42,
		MTimeUnix: 1797638400,
		VCJSON:    `{"mac-mini":1}`,
		UpdatedBy: "mac-mini",
		UpdatedAt: "2026-12-19T00:00:00.000000000Z",
	}
	if err := st.UpsertSyncFile(newRec); err != nil {
		t.Fatalf("UpsertSyncFile insert: %v", err)
	}

	// 5. Mixed UpsertSyncFilesBatch (unchanged + modified + new + duplicate path).
	batch := make([]SyncFileRecord, 0, 20)
	batch = append(batch, list2[0], list2[1], list2[2]) // unchanged no-ops
	mod1 := list2[20]
	mod1.Size = 77777
	mod1.SHA256 = "2222222222222222222222222222222222222222222222222222222222222222"
	mod1Dup := mod1
	mod1Dup.Size = 88888 // last-write-wins within batch
	batch = append(batch, mod1, mod1Dup)
	newRec2 := SyncFileRecord{
		Path:      "workspaces/bot-99/zzz-batch-new.md",
		SHA256:    "3333333333333333333333333333333333333333333333333333333333333333",
		Size:      123,
		MTimeUnix: 1797638500,
		Deleted:   true,
		VCJSON:    "", // should normalize to "{}"
		UpdatedBy: "mac-mini",
		UpdatedAt: "2020-01-01T00:00:00Z",
	}
	batch = append(batch, newRec2)
	if err := st.UpsertSyncFilesBatch(batch); err != nil {
		t.Fatalf("UpsertSyncFilesBatch mixed: %v", err)
	}

	// Compare warm cached snapshot against forced cold SQLite reload.
	warmList, err := st.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles warm: %v", err)
	}
	st.syncFilesCache.bump()
	coldList, err := st.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles cold: %v", err)
	}
	if !slices.Equal(warmList, coldList) {
		t.Fatalf("warm cache diverged from SQLite: warm=%d cold=%d", len(warmList), len(coldList))
	}
	if got, ok, err := st.GetSyncFile(mod1.Path); err != nil || !ok || got.Size != 88888 {
		t.Fatalf("GetSyncFile(%s) = (%+v, %v, %v), want Size=88888", mod1.Path, got, ok, err)
	}

	// 6. PruneDeletedSyncFiles invalidates cache cleanly.
	pruned, err := st.PruneDeletedSyncFiles(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || pruned != 1 {
		t.Fatalf("PruneDeletedSyncFiles = (%d, %v), want (1, nil)", pruned, err)
	}
	if _, ok, err := st.GetSyncFile(newRec2.Path); err != nil || ok {
		t.Fatalf("expected pruned file %s to be gone, got ok=%v err=%v", newRec2.Path, ok, err)
	}

	// 7. ReassignBotData (bot rename/delete) invalidates cache and clears old bot sync_files.
	if err := st.ReassignBotData("bot-01", "bot-renamed"); err != nil {
		t.Fatalf("ReassignBotData: %v", err)
	}
	afterRename, err := st.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles after rename: %v", err)
	}
	for _, r := range afterRename {
		if len(r.Path) >= len("workspaces/bot-01/") && r.Path[:len("workspaces/bot-01/")] == "workspaces/bot-01/" {
			t.Fatalf("stale sync_files row remained after ReassignBotData: %s", r.Path)
		}
	}

	// 8. Concurrent readers + writers race verification.
	var readerWG, writerWG sync.WaitGroup
	var stop atomic.Bool
	for g := range 4 {
		readerWG.Add(1)
		go func(id int) {
			defer readerWG.Done()
			for !stop.Load() {
				if _, err := st.ListSyncFiles(); err != nil {
					t.Errorf("reader %d ListSyncFiles: %v", id, err)
					return
				}
				_, _, _ = st.GetSyncFile(origPath0)
			}
		}(g)
	}
	for w := range 2 {
		writerWG.Add(1)
		go func(id int) {
			defer writerWG.Done()
			for i := range 15 {
				rec := SyncFileRecord{
					Path:      fmt.Sprintf("workspaces/bot-00/concurrent-%d-%d.md", id, i),
					SHA256:    fmt.Sprintf("%064x", id*100+i+1),
					Size:      int64(i + 1),
					MTimeUnix: 1797638600 + int64(i),
					VCJSON:    `{"mac-mini":1}`,
					UpdatedBy: "mac-mini",
					UpdatedAt: "2026-12-19T00:05:00.000000000Z",
				}
				if err := st.UpsertSyncFile(rec); err != nil {
					t.Errorf("writer %d UpsertSyncFile: %v", id, err)
					return
				}
			}
		}(w)
	}
	writerWG.Wait()
	stop.Store(true)
	readerWG.Wait()
}

func TestR19_E2E_WAL_LatencyComparison(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping heavy 15k-row WAL latency comparison benchmark in -short mode")
	}
	baseTS := time.Date(2026, 12, 19, 2, 0, 0, 0, time.UTC)

	stBefore, syncFilesBefore := seedR19ProductionScaleDB(t)
	stAfter, syncFilesAfter := seedR19ProductionScaleDB(t)

	// Start realistic concurrent WAL reader/writer contention on a store.
	startContention := func(st *Store) func() {
		var stop atomic.Bool
		var wg sync.WaitGroup
		// 4 concurrent readers hitting WAL read pool.
		for r := range 4 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				botID := fmt.Sprintf("bot-%02d", id%5)
				for !stop.Load() {
					_, _ = st.Get(botID)
					_, _, _ = st.ExportMessagesSince(0, 50)
					_, _ = st.ListSyncFiles()
					time.Sleep(2 * time.Millisecond) // archcheck:allow
				}
			}(r)
		}
		// 1 concurrent background writer creating realistic SetMaxOpenConns(1) write lock contention.
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := 0
			for !stop.Load() {
				tick++
				_ = st.SetMeta("r19_bg_heartbeat", fmt.Sprintf("%d", tick))
				time.Sleep(1 * time.Millisecond) // archcheck:allow
			}
		}()
		return func() {
			stop.Store(true)
			wg.Wait()
		}
	}

	const iterations = 10

	// Disable R19 pre-prepared import statements on stBefore so it faithfully
	// measures the pre-R19 baseline (4 sequential txs + per-tx Prepare).
	savedStmts := []*sql.Stmt{
		stBefore.stmtImportSessionSelect,
		stBefore.stmtImportSessionInsert,
		stBefore.stmtImportSessionUpdate,
		stBefore.stmtImportMessageUpsert,
		stBefore.stmtImportRoutineRunCheckSlot,
		stBefore.stmtImportRoutineRunInsert,
		stBefore.stmtImportRoutineErrorAckUpsert,
	}
	stBefore.stmtImportSessionSelect = nil
	stBefore.stmtImportSessionInsert = nil
	stBefore.stmtImportSessionUpdate = nil
	stBefore.stmtImportMessageUpsert = nil
	stBefore.stmtImportRoutineRunCheckSlot = nil
	stBefore.stmtImportRoutineRunInsert = nil
	stBefore.stmtImportRoutineErrorAckUpsert = nil
	t.Cleanup(func() {
		stBefore.stmtImportSessionSelect = savedStmts[0]
		stBefore.stmtImportSessionInsert = savedStmts[1]
		stBefore.stmtImportSessionUpdate = savedStmts[2]
		stBefore.stmtImportMessageUpsert = savedStmts[3]
		stBefore.stmtImportRoutineRunCheckSlot = savedStmts[4]
		stBefore.stmtImportRoutineRunInsert = savedStmts[5]
		stBefore.stmtImportRoutineErrorAckUpsert = savedStmts[6]
	})

	// --- Workload 1: 4 sequential Import* txs (BEFORE) vs single-tx ImportSyncDelta (AFTER) ---
	stopBefore := startContention(stBefore)
	seqLat := make([]time.Duration, 0, iterations)
	for i := range iterations {
		d := makeRealisticDelta(i, baseTS)
		start := time.Now()
		if _, err := stBefore.ImportSessions(d.Sessions); err != nil {
			t.Fatalf("ImportSessions: %v", err)
		}
		if _, err := stBefore.ImportMessagesDetailed(d.Messages); err != nil {
			t.Fatalf("ImportMessagesDetailed: %v", err)
		}
		if _, err := stBefore.ImportRoutineRuns(d.RoutineRuns); err != nil {
			t.Fatalf("ImportRoutineRuns: %v", err)
		}
		if _, err := stBefore.ImportRoutineErrorAcks(d.RoutineErrorAcks); err != nil {
			t.Fatalf("ImportRoutineErrorAcks: %v", err)
		}
		seqLat = append(seqLat, time.Since(start))
	}
	stopBefore()

	stopAfter := startContention(stAfter)
	unifiedLat := make([]time.Duration, 0, iterations)
	for i := range iterations {
		d := makeRealisticDelta(i, baseTS)
		start := time.Now()
		if _, err := stAfter.ImportSyncDelta(d); err != nil {
			t.Fatalf("ImportSyncDelta: %v", err)
		}
		unifiedLat = append(unifiedLat, time.Since(start))
	}
	stopAfter()

	// --- Workload 2: ListSyncFiles (7,500 rows) Cold SQLite scan (BEFORE) vs Coherent Cache (AFTER) ---
	stopBefore2 := startContention(stBefore)
	coldListLat := make([]time.Duration, 0, iterations)
	for range iterations {
		stBefore.syncFilesCache.bump() // force cold SQLite scan
		start := time.Now()
		list, err := stBefore.ListSyncFiles()
		elapsed := time.Since(start)
		if err != nil || len(list) != len(syncFilesBefore) {
			t.Fatalf("cold ListSyncFiles: len=%d err=%v", len(list), err)
		}
		coldListLat = append(coldListLat, elapsed)
	}
	stopBefore2()

	// Warm the cache on stAfter, then measure ListSyncFiles interleaved with real mutations.
	if _, err := stAfter.ListSyncFiles(); err != nil {
		t.Fatalf("warm ListSyncFiles: %v", err)
	}
	stopAfter2 := startContention(stAfter)
	warmListLat := make([]time.Duration, 0, iterations)
	noopBatchLat := make([]time.Duration, 0, iterations)
	for i := range iterations {
		// Periodically mutate 1 file to verify in-place cache update stays fast & coherent.
		if i%5 == 0 {
			rec := syncFilesAfter[i]
			rec.Size++
			syncFilesAfter[i] = rec
			if err := stAfter.UpsertSyncFile(rec); err != nil {
				t.Fatalf("UpsertSyncFile: %v", err)
			}
		}
		start := time.Now()
		list, err := stAfter.ListSyncFiles()
		elapsed := time.Since(start)
		if err != nil || len(list) != len(syncFilesAfter) {
			t.Fatalf("warm ListSyncFiles: len=%d err=%v", len(list), err)
		}
		warmListLat = append(warmListLat, elapsed)

		// Also measure full 7,500-row no-op UpsertSyncFilesBatch with warm cache.
		bStart := time.Now()
		if err := stAfter.UpsertSyncFilesBatch(syncFilesAfter); err != nil {
			t.Fatalf("no-op UpsertSyncFilesBatch: %v", err)
		}
		noopBatchLat = append(noopBatchLat, time.Since(bStart))
	}
	stopAfter2()

	// Measure unfiltered 7,500-row UpsertSyncFilesBatch (cold cache, before no-op filtering) over 3 iters.
	coldBatchLat := make([]time.Duration, 0, 3)
	for range 3 {
		stBefore.syncFilesCache.bump()
		start := time.Now()
		if err := stBefore.UpsertSyncFilesBatch(syncFilesBefore); err != nil {
			t.Fatalf("cold UpsertSyncFilesBatch: %v", err)
		}
		coldBatchLat = append(coldBatchLat, time.Since(start))
	}

	slices.Sort(seqLat)
	slices.Sort(unifiedLat)
	slices.Sort(coldListLat)
	slices.Sort(warmListLat)
	slices.Sort(coldBatchLat)
	slices.Sort(noopBatchLat)

	t.Logf("=== Pebble R19 Real On-Disk WAL E2E Latency (7,500 sync_files, 50 sessions, 1,000 msgs, 200 runs + concurrent R/W) ===")
	t.Logf("ImportSyncDelta BEFORE (4 seq txs):   P50=%v  P95=%v  P99=%v",
		percentileDuration(seqLat, 0.50), percentileDuration(seqLat, 0.95), percentileDuration(seqLat, 0.99))
	t.Logf("ImportSyncDelta AFTER  (1 atomic tx): P50=%v  P95=%v  P99=%v",
		percentileDuration(unifiedLat, 0.50), percentileDuration(unifiedLat, 0.95), percentileDuration(unifiedLat, 0.99))
	t.Logf("ListSyncFiles   BEFORE (cold scan):   P50=%v  P95=%v  P99=%v",
		percentileDuration(coldListLat, 0.50), percentileDuration(coldListLat, 0.95), percentileDuration(coldListLat, 0.99))
	t.Logf("ListSyncFiles   AFTER  (warm cache):  P50=%v  P95=%v  P99=%v",
		percentileDuration(warmListLat, 0.50), percentileDuration(warmListLat, 0.95), percentileDuration(warmListLat, 0.99))
	t.Logf("UpsertSyncBatch BEFORE (7500 SQLite): P50=%v  P95=%v  P99=%v",
		percentileDuration(coldBatchLat, 0.50), percentileDuration(coldBatchLat, 0.95), percentileDuration(coldBatchLat, 0.99))
	t.Logf("UpsertSyncBatch AFTER  (7500 no-op):  P50=%v  P95=%v  P99=%v",
		percentileDuration(noopBatchLat, 0.50), percentileDuration(noopBatchLat, 0.95), percentileDuration(noopBatchLat, 0.99))
}
