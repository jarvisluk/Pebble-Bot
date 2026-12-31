package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncerHeterogeneousOldNewBotReadStateConvergence(t *testing.T) {
	t.Parallel()
	dirNew := t.TempDir()
	dirOld := t.TempDir()

	storeNew, err := state.NewStore(filepath.Join(dirNew, "new.db"))
	if err != nil {
		t.Fatalf("NewStore new: %v", err)
	}
	defer storeNew.Close()
	if err := storeNew.SetMeta("sync_host_id", "host-new"); err != nil {
		t.Fatalf("SetMeta new: %v", err)
	}

	storeOld, err := state.NewStore(filepath.Join(dirOld, "old.db"))
	if err != nil {
		t.Fatalf("NewStore old: %v", err)
	}
	defer storeOld.Close()
	if err := storeOld.SetMeta("sync_host_id", "host-old"); err != nil {
		t.Fatalf("SetMeta old: %v", err)
	}

	base := time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC)
	if _, err := storeNew.AppendMessage(state.ChatMessage{
		ID: "m1", BotID: "alpha", Role: "assistant", Text: "hello",
		OriginHost: "host-new", CreatedAt: base.Format(state.FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("AppendMessage new: %v", err)
	}
	if _, _, err := storeNew.MarkBotRead("alpha", "m1", base.Format(state.FixedWidthUTCFormat), "host-new"); err != nil {
		t.Fatalf("MarkBotRead new: %v", err)
	}
	if _, err := storeOld.AppendMessage(state.ChatMessage{
		ID: "m2", BotID: "alpha", Role: "assistant", Text: "from old",
		OriginHost: "host-old", CreatedAt: base.Add(time.Minute).Format(state.FixedWidthUTCFormat),
	}); err != nil {
		t.Fatalf("AppendMessage old: %v", err)
	}

	// Simulated legacy peer: does NOT know about afterReadStateAt or BotReadStates
	// (decodes into a legacy struct that omits BotReadStates and never returns them).
	type legacySyncDelta struct {
		Messages            []state.SyncMessageRow   `json:"messages,omitempty"`
		NextMsgCursor       int64                    `json:"nextMsgCursor"`
		RoutineRuns         []state.RoutineRun       `json:"routineRuns,omitempty"`
		NextRunCursor       string                   `json:"nextRunCursor,omitempty"`
		RoutineErrorAcks    []state.RoutineErrorAck  `json:"routineErrorAcks,omitempty"`
		NextAckCursor       string                   `json:"nextAckCursor,omitempty"`
		Sessions            []state.SyncSessionRow   `json:"sessions,omitempty"`
		NextSessionCursor   string                   `json:"nextSessionCursor,omitempty"`
		TurnTelemetry       []state.TurnTelemetryRow `json:"turnTelemetry,omitempty"`
		NextTelemetryCursor string                   `json:"nextTelemetryCursor,omitempty"`
	}
	var oldPostCount atomic.Int32
	var oldGetReturnedMsgs atomic.Int32
	muxOld := http.NewServeMux()
	muxOld.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		afterMsg, _ := strconv.ParseInt(q.Get("afterMsgId"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 1000
		}
		msgs, nextMsg, err := storeOld.ExportMessagesSinceExcludingOrigin(afterMsg, limit, q.Get("excludeOrigin"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		oldGetReturnedMsgs.Add(int32(len(msgs)))
		_ = json.NewEncoder(w).Encode(legacySyncDelta{
			Messages:      msgs,
			NextMsgCursor: nextMsg,
		})
	})
	muxOld.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		oldPostCount.Add(1)
		var d legacySyncDelta
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := storeOld.ImportSyncDelta(state.SyncDelta{Messages: d.Messages, Sessions: d.Sessions})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":               true,
			"messagesInserted": res.Messages.Affected,
		})
	})
	srvOld := httptest.NewServer(muxOld)
	defer srvOld.Close()

	svcNew := NewWithStore(&config.HubConfig{ProjectRoot: dirNew}, storeNew)
	ctx := context.Background()

	// Multi-round convergence (4 rounds): round 1 syncs messages and pushes BotReadStates
	// without breaking the legacy decoder; rounds 2..4 must transfer 0 items and make 0 POSTs.
	for round := 1; round <= 4; round++ {
		postsBefore := oldPostCount.Load()
		msgsBefore := oldGetReturnedMsgs.Load()
		if _, _, _, _, err := svcNew.pullDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pullDelta vs old peer failed: %v", round, err)
		}
		if _, _, _, err := svcNew.pushDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pushDelta vs old peer failed: %v", round, err)
		}
		if round >= 2 {
			if got := oldPostCount.Load() - postsBefore; got != 0 {
				t.Fatalf("round %d: expected 0 POST requests to legacy peer after convergence, got %d", round, got)
			}
			if got := oldGetReturnedMsgs.Load() - msgsBefore; got != 0 {
				t.Fatalf("round %d: expected 0 pulled messages after convergence, got %d", round, got)
			}
		}
	}
}

func TestSyncerBidirectionalHTTPBotReadStateMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()

	storeA, err := state.NewStore(filepath.Join(dirA, "a.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()
	_ = storeA.SetMeta("sync_host_id", "host-a")

	storeB, err := state.NewStore(filepath.Join(dirB, "b.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()
	_ = storeB.SetMeta("sync_host_id", "host-b")

	base := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)
	for _, st := range []*state.Store{storeA, storeB} {
		_, _ = st.AppendMessage(state.ChatMessage{
			ID: "m1", BotID: "alpha", Role: "assistant", Text: "a1",
			OriginHost: "host-a", CreatedAt: base.Format(state.FixedWidthUTCFormat),
		})
		_, _ = st.AppendMessage(state.ChatMessage{
			ID: "m2", BotID: "alpha", Role: "assistant", Text: "a2",
			OriginHost: "host-a", CreatedAt: base.Add(time.Minute).Format(state.FixedWidthUTCFormat),
		})
		_, _ = st.AppendMessage(state.ChatMessage{
			ID: "b1", BotID: "beta", Role: "assistant", Text: "b1",
			OriginHost: "host-b", CreatedAt: base.Add(2 * time.Minute).Format(state.FixedWidthUTCFormat),
		})
	}

	// Host A reads alpha through m2.
	if _, _, err := storeA.MarkBotRead("alpha", "m2", base.Add(time.Minute).Format(state.FixedWidthUTCFormat), "host-a"); err != nil {
		t.Fatalf("storeA MarkBotRead alpha: %v", err)
	}
	// Host B reads beta through b1.
	if _, _, err := storeB.MarkBotRead("beta", "b1", base.Add(2*time.Minute).Format(state.FixedWidthUTCFormat), "host-b"); err != nil {
		t.Fatalf("storeB MarkBotRead beta: %v", err)
	}

	makeDeltaServer := func(st *state.Store, postCount, getReadCount *atomic.Int32) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			excludeOrigin := strings.TrimSpace(q.Get("excludeOrigin"))
			limit, _ := strconv.Atoi(q.Get("limit"))
			if limit <= 0 {
				limit = 1000
			}
			var readStates []state.BotReadState
			var nextRead string
			if q.Has("afterReadStateAt") {
				var err error
				readStates, nextRead, err = st.ExportBotReadStatesSinceExcludingOrigin(q.Get("afterReadStateAt"), limit, excludeOrigin)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}
			getReadCount.Add(int32(len(readStates)))
			_ = json.NewEncoder(w).Encode(state.SyncDelta{
				BotReadStates:       readStates,
				NextReadStateCursor: nextRead,
			})
		})
		mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			postCount.Add(1)
			var d state.SyncDelta
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			res, err := st.ImportSyncDelta(d)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":                  true,
				"botReadStatesSynced": res.BotReadStatesSynced,
			})
		})
		return httptest.NewServer(mux)
	}

	var postToA, getFromA, postToB, getFromB atomic.Int32
	srvA := makeDeltaServer(storeA, &postToA, &getFromA)
	defer srvA.Close()
	srvB := makeDeltaServer(storeB, &postToB, &getFromB)
	defer srvB.Close()

	svcA := NewWithStore(&config.HubConfig{ProjectRoot: dirA}, storeA)
	svcB := NewWithStore(&config.HubConfig{ProjectRoot: dirB}, storeB)

	var cbA, cbB atomic.Int32
	svcA.SetOnBotReadStatesUpdatedFunc(func(botIDs []string) { cbA.Add(int32(len(botIDs))) })
	svcB.SetOnBotReadStatesUpdatedFunc(func(botIDs []string) { cbB.Add(int32(len(botIDs))) })

	ctx := context.Background()
	for round := 1; round <= 4; round++ {
		pABefore, gABefore := postToA.Load(), getFromA.Load()
		pBBefore, gBBefore := postToB.Load(), getFromB.Load()
		cbABefore, cbBBefore := cbA.Load(), cbB.Load()

		if _, _, _, _, err := svcA.pullDelta(ctx, srvB.Client(), srvB.URL, "", "host-b"); err != nil {
			t.Fatalf("round %d A pull B: %v", round, err)
		}
		if _, _, _, err := svcA.pushDelta(ctx, srvB.Client(), srvB.URL, "", "host-b"); err != nil {
			t.Fatalf("round %d A push B: %v", round, err)
		}
		if _, _, _, _, err := svcB.pullDelta(ctx, srvA.Client(), srvA.URL, "", "host-a"); err != nil {
			t.Fatalf("round %d B pull A: %v", round, err)
		}
		if _, _, _, err := svcB.pushDelta(ctx, srvA.Client(), srvA.URL, "", "host-a"); err != nil {
			t.Fatalf("round %d B push A: %v", round, err)
		}

		if round == 1 {
			// Verify both nodes converged on both alpha and beta.
			for _, bid := range []string{"alpha", "beta"} {
				rsA, okA, errA := storeA.GetBotReadState(bid)
				rsB, okB, errB := storeB.GetBotReadState(bid)
				if errA != nil || errB != nil || !okA || !okB {
					t.Fatalf("bot %s read state missing: okA=%v errA=%v okB=%v errB=%v", bid, okA, errA, okB, errB)
				}
				if rsA.LastReadMsgID != rsB.LastReadMsgID || rsA.LastReadAt != rsB.LastReadAt || rsA.ManualUnread != rsB.ManualUnread {
					t.Fatalf("bot %s diverged: A=%+v B=%+v", bid, rsA, rsB)
				}
			}
			if cbA.Load() == 0 {
				t.Fatalf("expected onBotReadStatesUpdated callback on A after pulling beta read state")
			}
		} else {
			// Rounds 2..4: zero repeated transfers, zero POSTs, zero callbacks!
			if postToA.Load()-pABefore != 0 || postToB.Load()-pBBefore != 0 {
				t.Fatalf("round %d: expected 0 POSTs after convergence, got A=%d B=%d", round, postToA.Load()-pABefore, postToB.Load()-pBBefore)
			}
			if getFromA.Load()-gABefore != 0 || getFromB.Load()-gBBefore != 0 {
				t.Fatalf("round %d: expected 0 GET read states after convergence, got A=%d B=%d", round, getFromA.Load()-gABefore, getFromB.Load()-gBBefore)
			}
			if cbA.Load()-cbABefore != 0 || cbB.Load()-cbBBefore != 0 {
				t.Fatalf("round %d: expected 0 callbacks after convergence, got A=%d B=%d", round, cbA.Load()-cbABefore, cbB.Load()-cbBBefore)
			}
		}
	}
}
