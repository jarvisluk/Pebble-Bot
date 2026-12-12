package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestReadDBPoolConcurrencyZeroBusyAndCleanClose(t *testing.T) {
	t.Parallel()

	memStore, err := NewStore("")
	if err != nil {
		t.Fatalf("NewStore(:memory:): %v", err)
	}
	if memStore.ReadDB() != memStore.DB() {
		_ = memStore.Close()
		t.Fatal("expected :memory: store ReadDB() to share writer DB()")
	}
	if err := memStore.Close(); err != nil {
		t.Fatalf("memStore.Close: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "hub.db")
	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore(file): %v", err)
	}
	defer func() { _ = store.Close() }()

	if store.ReadDB() == nil || store.ReadDB() == store.DB() {
		t.Fatal("expected file-backed store to have a dedicated non-nil ReadDB() pool")
	}

	if _, err := store.ReadDB().Exec(`INSERT INTO meta(key, value) VALUES ('ro_probe', 'fail')`); err == nil {
		t.Fatal("expected write via ReadDB() to fail, but it succeeded")
	}

	botIDs := []string{"ro-bot-1", "ro-bot-2", "ro-bot-3", "ro-bot-4"}
	for _, b := range botIDs {
		if _, err := store.EnsureActiveSession(b, "mock", "m1"); err != nil {
			t.Fatalf("EnsureActiveSession %s: %v", b, err)
		}
		if _, err := store.AppendMessage(ChatMessage{
			BotID: b,
			Role:  "assistant",
			Text:  "Initial WAL concurrency seed for trigram search and recall.",
		}); err != nil {
			t.Fatalf("AppendMessage %s: %v", b, err)
		}
	}
	if err := store.UpsertPushDevice(PushDevice{
		DeviceID:  "dev-ro",
		Platform:  "ios",
		PushToken: "tok-initial",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	var (
		busyErrs  atomic.Int64
		otherErrs atomic.Int64
		firstErr  sync.Once
		sampleErr string
	)
	recordErr := func(op string, err error) {
		if err == nil {
			return
		}
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "busy") || strings.Contains(low, "locked") {
			busyErrs.Add(1)
		} else {
			otherErrs.Add(1)
		}
		firstErr.Do(func() { sampleErr = fmt.Sprintf("%s: %v", op, err) })
	}

	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			for i := range 40 {
				botID := botIDs[(wid+i)%len(botIDs)]
				sess, _ := store.Get(botID)
				if _, err := store.AppendMessage(ChatMessage{
					BotID:     botID,
					SessionID: sess.ID,
					Turn:      i + 1,
					Role:      "user",
					Text:      fmt.Sprintf("writer %d iter %d concurrent WAL trigram payload", wid, i),
				}); err != nil {
					recordErr("AppendMessage", err)
				}
				if i%4 == 0 {
					if _, err := store.CreateBotTask(BotTask{
						BotID:  botID,
						Title:  fmt.Sprintf("task-%d-%d", wid, i),
						Prompt: "check",
					}); err != nil {
						recordErr("CreateBotTask", err)
					}
				}
				if i%5 == 0 {
					if _, err := store.RecordRoutineRun(RoutineRun{
						BotID:     botID,
						RoutineID: "rt-1",
						Output:    fmt.Sprintf("run-%d-%d", wid, i),
					}); err != nil {
						recordErr("RecordRoutineRun", err)
					}
				}
			}
		}(w)
	}

	for r := range 16 {
		wg.Add(1)
		go func(rid int) {
			defer wg.Done()
			var cursor int64
			for i := range 40 {
				botID := botIDs[(rid+i)%len(botIDs)]
				switch i % 6 {
				case 0:
					if _, err := store.SearchHistory(HistorySearchOptions{Query: "trigram", Limit: 10}); err != nil {
						recordErr("SearchHistory", err)
					}
				case 1:
					if _, err := store.ListMessages(botID, 20); err != nil {
						recordErr("ListMessages", err)
					}
				case 2:
					if _, err := store.ListSessions(SessionListOptions{BotID: botID, IncludeActive: true, Query: "trigram", Limit: 10}); err != nil {
						recordErr("ListSessions", err)
					}
				case 3:
					rows, next, err := store.ExportMessagesSince(cursor, 50)
					if err != nil {
						recordErr("ExportMessagesSince", err)
					} else if len(rows) > 0 {
						cursor = next
					}
				case 4:
					if _, err := store.ListBotTasks(botID, TaskListFilter{Limit: 10}); err != nil {
						recordErr("ListBotTasks", err)
					}
					if _, err := store.ListRoutineRuns(botID, "", 10); err != nil {
						recordErr("ListRoutineRuns", err)
					}
				case 5:
					if _, err := store.ListPushDevices(); err != nil {
						recordErr("ListPushDevices", err)
					}
					if _, err := store.RecallSession(RecallOptions{BotID: botID, SessionID: "active", Tail: 5}); err != nil && err != ErrSessionNotFound {
						recordErr("RecallSession", err)
					}
				}
			}
		}(r)
	}
	wg.Wait()

	if busyErrs.Load() > 0 || otherErrs.Load() > 0 {
		t.Fatalf("concurrent readDB stress errors: busy=%d other=%d sample=%s", busyErrs.Load(), otherErrs.Load(), sampleErr)
	}

	marker := "unique_wal_visibility_marker_99182"
	if _, err := store.AppendMessage(ChatMessage{BotID: botIDs[0], Role: "user", Text: marker}); err != nil {
		t.Fatalf("AppendMessage marker: %v", err)
	}
	res, err := store.SearchHistory(HistorySearchOptions{Query: marker, Limit: 5})
	if err != nil || res.Total != 1 {
		t.Fatalf("expected immediate read-after-write visibility via ReadDB, got total=%d err=%v", res.Total, err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close (idempotent): %v", err)
	}
}

func TestClearInvalidPushTokenCAS(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	if err := store.UpsertPushDevice(PushDevice{
		DeviceID:               "dev-cas",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-v1",
		LiveActivityStartToken: "start-v1",
		ActivityTokens: map[string]string{
			"bot:alpha": "act-alpha-v1",
			"bot:beta":  "act-beta-v1",
		},
		Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	if err := store.UpsertPushDevice(PushDevice{
		DeviceID:               "dev-cas",
		Platform:               "ios",
		Env:                    "production",
		PushToken:              "push-v2",
		LiveActivityStartToken: "start-v2",
		Enabled:                true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice rotate: %v", err)
	}
	if err := store.SetPushActivityToken("dev-cas", "bot:alpha", "act-alpha-v2"); err != nil {
		t.Fatalf("SetPushActivityToken rotate: %v", err)
	}

	if err := store.ClearInvalidPushToken("dev-cas", "push", "", "push-v1"); err != nil {
		t.Fatalf("CAS push stale: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "start", "", "start-v1"); err != nil {
		t.Fatalf("CAS start stale: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "activity", "bot:alpha", "act-alpha-v1"); err != nil {
		t.Fatalf("CAS activity stale: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "push", "", ""); err != nil {
		t.Fatalf("CAS push empty expected: %v", err)
	}

	got, ok, err := store.GetPushDevice("dev-cas")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice: ok=%v err=%v", ok, err)
	}
	if got.PushToken != "push-v2" || got.LiveActivityStartToken != "start-v2" ||
		got.ActivityTokens["bot:alpha"] != "act-alpha-v2" || got.ActivityTokens["bot:beta"] != "act-beta-v1" {
		t.Fatalf("stale CAS wiped rotated tokens: %+v", got)
	}

	if err := store.ClearInvalidPushToken("dev-cas", "push", "", "push-v2"); err != nil {
		t.Fatalf("CAS push match: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "start", "", "start-v2"); err != nil {
		t.Fatalf("CAS start match: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "activity", "bot:alpha", "act-alpha-v2"); err != nil {
		t.Fatalf("CAS activity match: %v", err)
	}

	got2, _, err := store.GetPushDevice("dev-cas")
	if err != nil {
		t.Fatalf("GetPushDevice after match: %v", err)
	}
	if got2.PushToken != "" || got2.LiveActivityStartToken != "" {
		t.Fatalf("expected push and start tokens cleared, got %+v", got2)
	}
	if _, exists := got2.ActivityTokens["bot:alpha"]; exists {
		t.Fatalf("expected bot:alpha activity token cleared, got %+v", got2.ActivityTokens)
	}
	if got2.ActivityTokens["bot:beta"] != "act-beta-v1" {
		t.Fatalf("sibling activity token clobbered: %+v", got2.ActivityTokens)
	}

	if err := store.UpsertPushDevice(PushDevice{
		DeviceID:  "dev-cas",
		Platform:  "ios",
		PushToken: "push-latest",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice latest: %v", err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			stale := fmt.Sprintf("push-stale-%d", idx)
			_ = store.ClearInvalidPushToken("dev-cas", "push", "", stale)
			_ = store.ClearInvalidPushToken("dev-cas", "activity", "bot:beta", stale)
		}(i)
	}
	wg.Wait()

	got3, _, err := store.GetPushDevice("dev-cas")
	if err != nil {
		t.Fatalf("GetPushDevice after concurrent stale CAS: %v", err)
	}
	if got3.PushToken != "push-latest" || got3.ActivityTokens["bot:beta"] != "act-beta-v1" {
		t.Fatalf("concurrent stale CAS corrupted live tokens: %+v", got3)
	}

	if err := store.ClearInvalidPushToken("dev-cas", "push", ""); err != nil {
		t.Fatalf("legacy 3-arg push clear: %v", err)
	}
	if err := store.ClearInvalidPushToken("dev-cas", "activity", "bot:beta"); err != nil {
		t.Fatalf("legacy 3-arg activity clear: %v", err)
	}
	got4, _, err := store.GetPushDevice("dev-cas")
	if err != nil {
		t.Fatalf("GetPushDevice after legacy clear: %v", err)
	}
	if got4.PushToken != "" || len(got4.ActivityTokens) != 0 {
		t.Fatalf("legacy 3-arg clear did not clear tokens: %+v", got4)
	}
}

func TestGetOrCreateHostIDConcurrencyAndCacheCoherency(t *testing.T) {
	t.Parallel()
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	const workers = 16
	ids := make([]string, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ids[idx] = store.GetOrCreateHostID("desktop-host")
		}(i)
	}
	wg.Wait()

	first := ids[0]
	if first == "" {
		t.Fatal("expected non-empty host ID")
	}
	for i, id := range ids {
		if id != first {
			t.Fatalf("concurrent GetOrCreateHostID mismatch at %d: got %q, want %q", i, id, first)
		}
	}
	if meta := store.GetMeta("sync_host_id"); meta != first {
		t.Fatalf("meta sync_host_id = %q, want %q", meta, first)
	}

	if err := store.SetMeta("sync_host_id", "override-host-01"); err != nil {
		t.Fatalf("SetMeta override: %v", err)
	}
	if got := store.GetOrCreateHostID("desktop-host"); got != "override-host-01" {
		t.Fatalf("cached host ID stale after SetMeta: got %q, want %q", got, "override-host-01")
	}
}
