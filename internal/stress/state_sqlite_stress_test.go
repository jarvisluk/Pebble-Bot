package stress

import (
	"bot-hub/internal/state"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSQLiteStateFTS5ConcurrencyStress(t *testing.T) {
	heavy := isHeavy()
	workers := 24
	opsPerWorker := 40
	botCount := 8
	if heavy {
		workers = 48
		opsPerWorker = 180
	}

	baseGoroutines := goroutineBaseline()
	memBefore := readMemSnap()

	dbPath := filepath.Join(t.TempDir(), "hub.db")
	store, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	botIDs := make([]string, botCount)
	for i := range botCount {
		botIDs[i] = fmt.Sprintf("sql-bot-%d", i+1)
		if _, err := store.EnsureActiveSession(botIDs[i], "stress-mock", "stress-fast-1"); err != nil {
			t.Fatalf("EnsureActiveSession %s: %v", botIDs[i], err)
		}
	}

	sampleBodies := []string{
		"Deploy pipeline checksum verified for release alpha-42 (retry=3, path=src/core:v2).",
		"Investigating sqlite WAL checkpoint latency under concurrent FTS5 trigram search.",
		"\u5206\u5e03\u5f0f\u4efb\u52a1\u8c03\u5ea6\u5668\u5728\u9ad8\u5e76\u53d1\u5199\u5165\u4e0b\u4fdd\u6301\u96f6\u9501\u51b2\u7a81",
		"\u6df7\u5408\u68c0\u7d22\u5f15\u64ce\u652f\u6301\u4e2d\u6587\u4e09\u5143\u7ec4\u4e0e\u5411\u91cf\u4f59\u5f26\u76f8\u4f3c\u5ea6",
		`Special syntax test: "quoted phrase" AND (foo* OR bar:baz) NOT C++ 'single' [brackets] \slash`,
		"Context rotation saved 18420 prompt tokens with cache hit rate 0.94 across session boundary.",
	}
	searchQueries := []string{
		"pipeline checksum",
		"trigram",
		"\u4efb\u52a1\u8c03\u5ea6",
		"\u68c0\u7d22",
		"C++",
		`"quoted" OR (foo*:bar)`,
		"NOT AND 'unbalanced(",
		"WAL",
		"ok",
		"\u96f6\u9501\u51b2\u7a81",
	}

	var (
		writeLat = newLatencyRecorder(workers * opsPerWorker)
		readLat  = newLatencyRecorder(workers * opsPerWorker)

		insertedMsgs   atomic.Int64
		insertedRuns   atomic.Int64
		createdTasks   atomic.Int64
		updatedTasks   atomic.Int64
		archiveResets  atomic.Int64
		searches       atomic.Int64
		exports        atomic.Int64
		sqliteBusyErrs atomic.Int64
		otherErrs      atomic.Int64
		firstErrMu     sync.Mutex
		firstErrs      []string
	)

	recordErr := func(op string, err error) {
		if err == nil {
			return
		}
		if isSQLiteBusyErr(err) {
			sqliteBusyErrs.Add(1)
		} else {
			otherErrs.Add(1)
		}
		firstErrMu.Lock()
		if len(firstErrs) < 10 {
			firstErrs = append(firstErrs, fmt.Sprintf("%s: %v", op, err))
		}
		firstErrMu.Unlock()
	}

	var (
		taskIDsMu sync.Mutex
		taskIDs   []string
	)

	start := time.Now()
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(workerID+1)*7919, uint64(workerID+17)*104729))
			var msgCursor int64
			var runCursor string

			for iter := range opsPerWorker {
				botID := botIDs[(workerID+iter)%len(botIDs)]
				op := rng.IntN(100)
				t0 := time.Now()

				switch {
				case op < 32:
					sess, ok := store.Get(botID)
					sid := ""
					if ok {
						sid = sess.ID
					}
					body := sampleBodies[(workerID+iter)%len(sampleBodies)]
					_, err := store.AppendMessage(state.ChatMessage{
						BotID:     botID,
						SessionID: sid,
						Turn:      iter + 1,
						Role:      "user",
						From:      "user",
						Text:      fmt.Sprintf("[w%d:%d] %s", workerID, iter, body),
					})
					writeLat.Record(time.Since(t0))
					if err != nil {
						recordErr("AppendMessage", err)
					} else {
						insertedMsgs.Add(1)
					}

				case op < 58:
					q := searchQueries[rng.IntN(len(searchQueries))]
					if iter%3 == 0 {
						_, err := store.ListSessions(state.SessionListOptions{
							BotID: botID,
							Query: q,
							Limit: 10,
						})
						readLat.Record(time.Since(t0))
						if err != nil {
							recordErr("ListSessions(query)", err)
						} else {
							searches.Add(1)
						}
					} else {
						_, err := store.SearchHistory(state.HistorySearchOptions{
							Query: q,
							Limit: 20,
						})
						readLat.Record(time.Since(t0))
						if err != nil {
							recordErr("SearchHistory", err)
						} else {
							searches.Add(1)
						}
					}

				case op < 68:
					_, _, err := store.ArchiveActive(botID, "reset", "", fmt.Sprintf("stress reset w=%d i=%d", workerID, iter))
					if err != nil {
						writeLat.Record(time.Since(t0))
						recordErr("ArchiveActive", err)
					} else {
						_, err2 := store.EnsureActiveSession(botID, "stress-mock", "stress-fast-1")
						writeLat.Record(time.Since(t0))
						if err2 != nil {
							recordErr("EnsureActiveSession", err2)
						} else {
							archiveResets.Add(1)
						}
					}

				case op < 80:
					if iter%2 == 0 {
						rows, next, err := store.ExportMessagesSince(msgCursor, 100)
						readLat.Record(time.Since(t0))
						if err != nil {
							recordErr("ExportMessagesSince", err)
						} else {
							if next < msgCursor {
								recordErr("ExportMessagesSince", fmt.Errorf("cursor regressed %d -> %d", msgCursor, next))
							}
							if len(rows) > 0 {
								msgCursor = next
							}
							exports.Add(1)
						}
					} else {
						runs, next, err := store.ExportRoutineRunsSince(runCursor, 100)
						readLat.Record(time.Since(t0))
						if err != nil {
							recordErr("ExportRoutineRunsSince", err)
						} else {
							if len(runs) > 0 {
								runCursor = next
							}
							exports.Add(1)
						}
					}

				case op < 90:
					taskIDsMu.Lock()
					existingLen := len(taskIDs)
					var pickID string
					if existingLen > 0 && rng.IntN(2) == 0 {
						pickID = taskIDs[rng.IntN(existingLen)]
					}
					taskIDsMu.Unlock()

					if pickID == "" {
						created, err := store.CreateBotTask(state.BotTask{
							BotID:    botID,
							Kind:     state.TaskKindWorker,
							Title:    fmt.Sprintf("Task w%d-%d", workerID, iter),
							Prompt:   "run stress check",
							Status:   state.TaskStatusQueued,
							Delivery: state.TaskDeliveryReceipt,
						})
						writeLat.Record(time.Since(t0))
						if err != nil {
							recordErr("CreateBotTask", err)
						} else {
							createdTasks.Add(1)
							taskIDsMu.Lock()
							if len(taskIDs) < 500 {
								taskIDs = append(taskIDs, created.ID)
							}
							taskIDsMu.Unlock()
						}
					} else {
						cur, ok, err := store.GetBotTask(pickID)
						if err != nil {
							writeLat.Record(time.Since(t0))
							recordErr("GetBotTask", err)
						} else if ok {
							cur.Status = state.TaskStatusRunning
							cur.Output = fmt.Sprintf("updated by w%d:%d", workerID, iter)
							err = store.UpdateBotTask(cur)
							writeLat.Record(time.Since(t0))
							if err != nil {
								recordErr("UpdateBotTask", err)
							} else {
								updatedTasks.Add(1)
							}
						} else {
							writeLat.Record(time.Since(t0))
						}
					}

				default:
					_, err := store.RecordRoutineRun(state.RoutineRun{
						BotID:       botID,
						RoutineID:   fmt.Sprintf("rt-%d", (workerID+iter)%4),
						RoutineName: "Stress Routine",
						Trigger:     "schedule",
						Status:      "ok",
						Delivery:    "receipt",
						Output:      fmt.Sprintf("routine output w=%d i=%d", workerID, iter),
						DurationMs:  12,
					})
					writeLat.Record(time.Since(t0))
					if err != nil {
						recordErr("RecordRoutineRun", err)
					} else {
						insertedRuns.Add(1)
					}
				}
			}
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start)

	var (
		exportedTotal int64
		prevRowID     int64
		cursor        int64
		seenUIDs      = make(map[string]struct{}, int(insertedMsgs.Load()))
		dupUIDs       int
	)
	for {
		batch, next, err := store.ExportMessagesSince(cursor, 500)
		if err != nil {
			t.Fatalf("final ExportMessagesSince: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, row := range batch {
			if row.RowID <= prevRowID {
				t.Fatalf("non-monotonic RowID in export: prev=%d cur=%d", prevRowID, row.RowID)
			}
			prevRowID = row.RowID
			if _, dup := seenUIDs[row.MsgUID]; dup {
				dupUIDs++
			}
			seenUIDs[row.MsgUID] = struct{}{}
			exportedTotal++
		}
		cursor = next
	}

	var dbMsgCount, dbFtsCount, dbRunCount, dbTaskCount int64
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&dbMsgCount); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM messages_fts`).Scan(&dbFtsCount); err != nil {
		t.Fatalf("count messages_fts: %v", err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM routine_runs`).Scan(&dbRunCount); err != nil {
		t.Fatalf("count routine_runs: %v", err)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM bot_tasks`).Scan(&dbTaskCount); err != nil {
		t.Fatalf("count bot_tasks: %v", err)
	}

	cjkRes, err := store.SearchHistory(state.HistorySearchOptions{
		Query: "\u4efb\u52a1\u8c03\u5ea6",
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("final CJK SearchHistory: %v", err)
	}

	_ = store.Close()
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 4, 2*time.Second)
	memAfter := readMemSnap()

	totalOps := insertedMsgs.Load() + insertedRuns.Load() + createdTasks.Load() + updatedTasks.Load() +
		archiveResets.Load() + searches.Load() + exports.Load()
	opsPerSec := float64(totalOps) / elapsed.Seconds()

	t.Logf("[SQLite + FTS5 Stress] heavy=%v workers=%d elapsed=%s totalOps=%d (%.0f ops/s)",
		heavy, workers, elapsed.Round(time.Millisecond), totalOps, opsPerSec)
	t.Logf("  Ops: msgs=%d searches=%d resets=%d exports=%d tasks(create=%d,upd=%d) runs=%d",
		insertedMsgs.Load(), searches.Load(), archiveResets.Load(), exports.Load(),
		createdTasks.Load(), updatedTasks.Load(), insertedRuns.Load())
	t.Logf("  Write latency: %s", writeLat.Summary())
	t.Logf("  Read latency:  %s", readLat.Summary())
	t.Logf("  Errors: SQLITE_BUSY=%d other=%d | Integrity: msgs=%d exported=%d fts=%d dupUIDs=%d runs=%d tasks=%d cjkHits=%d",
		sqliteBusyErrs.Load(), otherErrs.Load(), dbMsgCount, exportedTotal, dbFtsCount, dupUIDs, dbRunCount, dbTaskCount, cjkRes.Total)
	t.Logf("  Resources: goroutines=%d (delta=%+d) heap=%s->%s (totalAlloc +%s)",
		finalGoroutines, goroutineDelta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc),
		formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))

	if sqliteBusyErrs.Load() > 0 {
		t.Errorf("SQLITE_BUSY errors = %d, want 0; sample errors: %s", sqliteBusyErrs.Load(), strings.Join(firstErrs, " | "))
	}
	if otherErrs.Load() > 0 {
		t.Errorf("unexpected SQLite errors = %d, want 0; sample errors: %s", otherErrs.Load(), strings.Join(firstErrs, " | "))
	}
	if dbMsgCount != insertedMsgs.Load() || exportedTotal != insertedMsgs.Load() {
		t.Errorf("message row integrity mismatch: inserted=%d db=%d exported=%d", insertedMsgs.Load(), dbMsgCount, exportedTotal)
	}
	if dbFtsCount != dbMsgCount {
		t.Errorf("FTS5 index drift: messages=%d messages_fts=%d", dbMsgCount, dbFtsCount)
	}
	if dupUIDs > 0 {
		t.Errorf("duplicate msg_uid found: %d", dupUIDs)
	}
	if dbRunCount != insertedRuns.Load() {
		t.Errorf("routine_runs count mismatch: inserted=%d db=%d", insertedRuns.Load(), dbRunCount)
	}
	if dbTaskCount != createdTasks.Load() {
		t.Errorf("bot_tasks count mismatch: created=%d db=%d", createdTasks.Load(), dbTaskCount)
	}
	if cjkRes.Total == 0 && insertedMsgs.Load() > 20 {
		t.Errorf("expected CJK FTS5 hits > 0")
	}
}
