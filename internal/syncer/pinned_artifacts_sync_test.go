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
	"sync/atomic"
	"testing"
)

func TestSyncerHeterogeneousOldNewPinnedArtifactsConvergence(t *testing.T) {
	t.Parallel()
	dirNew := t.TempDir()
	dirOld := t.TempDir()

	storeNew, err := state.NewStore(filepath.Join(dirNew, "new.db"))
	if err != nil {
		t.Fatalf("NewStore new: %v", err)
	}
	defer storeNew.Close()
	_ = storeNew.SetMeta("sync_host_id", "host-new")

	storeOld, err := state.NewStore(filepath.Join(dirOld, "old.db"))
	if err != nil {
		t.Fatalf("NewStore old: %v", err)
	}
	defer storeOld.Close()
	_ = storeOld.SetMeta("sync_host_id", "host-old")

	if _, err := storeNew.UpsertPinnedArtifact("alpha", "reports/q4.html", "Q4 Report", "text/html", "bot", "host-new"); err != nil {
		t.Fatalf("UpsertPinnedArtifact new: %v", err)
	}

	// Simulated legacy peer: does NOT know about afterPinnedArtifactAt or PinnedArtifacts.
	type legacySyncDelta struct {
		Messages            []state.SyncMessageRow `json:"messages,omitempty"`
		NextMsgCursor       int64                  `json:"nextMsgCursor"`
		BotReadStates       []state.BotReadState   `json:"botReadStates,omitempty"`
		NextReadStateCursor string                 `json:"nextReadStateCursor,omitempty"`
	}
	var oldPostCount atomic.Int32
	muxOld := http.NewServeMux()
	muxOld.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		afterMsg, _ := strconv.ParseInt(q.Get("afterMsgId"), 10, 64)
		msgs, nextMsg, err := storeOld.ExportMessagesSinceExcludingOrigin(afterMsg, 1000, q.Get("excludeOrigin"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(legacySyncDelta{Messages: msgs, NextMsgCursor: nextMsg})
	})
	muxOld.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
		oldPostCount.Add(1)
		var d legacySyncDelta
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	srvOld := httptest.NewServer(muxOld)
	defer srvOld.Close()

	svcNew := NewWithStore(&config.HubConfig{ProjectRoot: dirNew}, storeNew)
	ctx := context.Background()

	// 4 consecutive sync rounds against legacy peer: round 1 pushes delta, rounds 2..4 must do 0 POSTs.
	for round := 1; round <= 4; round++ {
		postsBefore := oldPostCount.Load()
		if _, _, _, _, err := svcNew.pullDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pullDelta failed: %v", round, err)
		}
		if _, _, _, err := svcNew.pushDelta(ctx, srvOld.Client(), srvOld.URL, "", "host-old"); err != nil {
			t.Fatalf("round %d pushDelta failed: %v", round, err)
		}
		if round >= 2 {
			if got := oldPostCount.Load() - postsBefore; got != 0 {
				t.Fatalf("round %d: expected 0 POSTs after convergence, got %d", round, got)
			}
		}
	}
}

func TestSyncerBidirectionalHTTPPinnedArtifactsMultiRoundConvergence(t *testing.T) {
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

	if _, err := storeA.UpsertPinnedArtifact("alpha", "dash.html", "Dashboard", "text/html", "bot", "host-a"); err != nil {
		t.Fatalf("upsert A: %v", err)
	}
	if _, err := storeB.UpsertPinnedArtifact("beta", "budget.xlsx", "Budget", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "user", "host-b"); err != nil {
		t.Fatalf("upsert B: %v", err)
	}

	var postsToA, postsToB, getsExportedA, getsExportedB atomic.Int32
	makeSrv := func(st *state.Store, posts, gets *atomic.Int32) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			pinned, nextPinned, err := st.ExportPinnedArtifactsSinceExcludingOrigin(q.Get("afterPinnedArtifactAt"), 1000, q.Get("excludeOrigin"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			gets.Add(int32(len(pinned)))
			_ = json.NewEncoder(w).Encode(state.SyncDelta{
				PinnedArtifacts:          pinned,
				NextPinnedArtifactCursor: nextPinned,
			})
		})
		mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, r *http.Request) {
			posts.Add(1)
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
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pinnedArtifactsSynced": res.PinnedArtifactsSynced})
		})
		return httptest.NewServer(mux)
	}
	srvA := makeSrv(storeA, &postsToA, &getsExportedA)
	defer srvA.Close()
	srvB := makeSrv(storeB, &postsToB, &getsExportedB)
	defer srvB.Close()

	svcA := NewWithStore(&config.HubConfig{ProjectRoot: dirA}, storeA)
	svcB := NewWithStore(&config.HubConfig{ProjectRoot: dirB}, storeB)
	var cbA, cbB atomic.Int32
	svcA.SetOnPinnedArtifactsUpdatedFunc(func(botIDs []string) { cbA.Add(int32(len(botIDs))) })
	svcB.SetOnPinnedArtifactsUpdatedFunc(func(botIDs []string) { cbB.Add(int32(len(botIDs))) })

	ctx := context.Background()
	for round := 1; round <= 4; round++ {
		pABefore, pBBefore := postsToA.Load(), postsToB.Load()
		gABefore, gBBefore := getsExportedA.Load(), getsExportedB.Load()
		if _, _, _, _, err := svcA.pullDelta(ctx, srvB.Client(), srvB.URL, "", "host-b"); err != nil {
			t.Fatalf("round %d A pull: %v", round, err)
		}
		if _, _, _, err := svcA.pushDelta(ctx, srvB.Client(), srvB.URL, "", "host-b"); err != nil {
			t.Fatalf("round %d A push: %v", round, err)
		}
		if _, _, _, _, err := svcB.pullDelta(ctx, srvA.Client(), srvA.URL, "", "host-a"); err != nil {
			t.Fatalf("round %d B pull: %v", round, err)
		}
		if _, _, _, err := svcB.pushDelta(ctx, srvA.Client(), srvA.URL, "", "host-a"); err != nil {
			t.Fatalf("round %d B push: %v", round, err)
		}
		if round >= 2 {
			if postsToA.Load()-pABefore != 0 || postsToB.Load()-pBBefore != 0 || getsExportedA.Load()-gABefore != 0 || getsExportedB.Load()-gBBefore != 0 {
				t.Fatalf("round %d: expected 0 transfers after convergence, got postsA=%d postsB=%d getsA=%d getsB=%d",
					round, postsToA.Load()-pABefore, postsToB.Load()-pBBefore, getsExportedA.Load()-gABefore, getsExportedB.Load()-gBBefore)
			}
		}
	}

	if cbA.Load() == 0 {
		t.Fatalf("expected onPinnedArtifactsUpdated callback on A")
	}
	listA, err := storeA.ListPinnedArtifacts("beta")
	if err != nil || len(listA) != 1 || listA[0].Path != "budget.xlsx" {
		t.Fatalf("expected beta/budget.xlsx on A, got %+v err=%v", listA, err)
	}
	listB, err := storeB.ListPinnedArtifacts("alpha")
	if err != nil || len(listB) != 1 || listB[0].Path != "dash.html" {
		t.Fatalf("expected alpha/dash.html on B, got %+v err=%v", listB, err)
	}

	// Tombstone propagation: unpin on B, verify A converges cleanly in 1 round and stays silent in rounds 2-3.
	if _, changed, err := storeB.DeletePinnedArtifact("alpha", "dash.html", "host-b"); err != nil || !changed {
		t.Fatalf("DeletePinnedArtifact on B: changed=%v err=%v", changed, err)
	}
	for round := 1; round <= 3; round++ {
		pABefore := postsToA.Load()
		if _, _, _, err := svcB.pushDelta(ctx, srvA.Client(), srvA.URL, "", "host-a"); err != nil {
			t.Fatalf("tombstone round %d B push: %v", round, err)
		}
		if _, _, _, _, err := svcA.pullDelta(ctx, srvB.Client(), srvB.URL, "", "host-b"); err != nil {
			t.Fatalf("tombstone round %d A pull: %v", round, err)
		}
		if round >= 2 && postsToA.Load()-pABefore != 0 {
			t.Fatalf("tombstone round %d: expected 0 POSTs after convergence", round)
		}
	}
	listAAfter, err := storeA.ListPinnedArtifacts("alpha")
	if err != nil || len(listAAfter) != 0 {
		t.Fatalf("expected alpha/dash.html tombstoned on A, got %+v err=%v", listAAfter, err)
	}
}
