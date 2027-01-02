package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncDeltaHTTPConflictResolutionsExportAndImportCleanup(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()
	storeA := tbVal(state.NewStore(filepath.Join(dirA, "hub.db")))(t)
	defer storeA.Close()
	_ = storeA.SetMeta("sync_host_id", "host-a")

	storeB := tbVal(state.NewStore(filepath.Join(dirB, "hub.db")))(t)
	defer storeB.Close()
	_ = storeB.SetMeta("sync_host_id", "host-b")

	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfgA := &config.HubConfig{ProjectRoot: dirA, SharedDir: filepath.Join(dirA, "workspaces", "_shared"), StateFile: filepath.Join(dirA, "hub.db")}
	cfgB := &config.HubConfig{ProjectRoot: dirB, SharedDir: filepath.Join(dirB, "workspaces", "_shared"), StateFile: filepath.Join(dirB, "hub.db")}
	hubA := hub.New(cfgA, storeA, nil, reg)
	defer hubA.Close()
	hubB := hub.New(cfgB, storeB, nil, reg)
	defer hubB.Close()

	srvA := NewHTTPServer(hubA, config.HTTPConfig{Host: "127.0.0.1"})
	defer srvA.Shutdown(context.Background())
	srvB := NewHTTPServer(hubB, config.HTTPConfig{Host: "127.0.0.1"})
	defer srvB.Shutdown(context.Background())

	relCopy := "workspaces/ops/doc.conflict-host-b.md"
	copyAbsB := filepath.Join(dirB, filepath.FromSlash(relCopy))
	tbMust(t, os.MkdirAll(filepath.Dir(copyAbsB), 0o755))
	tbMust(t, os.WriteFile(copyAbsB, []byte("peer copy"), 0o644))

	cfA := tbVal(storeA.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/doc.md",
		LocalHost:    "host-a",
		RemoteHost:   "host-b",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "wa",
		ConflictSHA:  "cb",
		ConflictPath: relCopy,
	}))(t)
	_ = tbVal(storeB.RecordSyncConflict(state.SyncConflict{
		Path:         "workspaces/ops/doc.md",
		LocalHost:    "host-b",
		RemoteHost:   "host-a",
		WinnerHost:   "host-a",
		ConflictHost: "host-b",
		WinnerSHA:    "wa",
		ConflictSHA:  "cb",
		ConflictPath: relCopy,
	}))(t)
	_ = tbVal(storeA.ResolveSyncConflictBy(cfA.ConflictID, "keep_local", "host-a"))(t)

	// 1. Legacy GET without afterConflictResAt omits conflictResolutions.
	reqOld := httptest.NewRequest(http.MethodGet, "/api/sync/delta?afterMsgId=0&excludeOrigin=host-b", nil)
	recOld := httptest.NewRecorder()
	srvA.handleSyncDeltaGet(recOld, reqOld)
	tbFailIf(t, recOld.Code != http.StatusOK, "legacy GET delta = %d: %s", recOld.Code, recOld.Body.String())
	var deltaOld state.SyncDelta
	tbMust(t, json.Unmarshal(recOld.Body.Bytes(), &deltaOld))
	tbFailIf(t, len(deltaOld.ConflictResolutions) != 0, "legacy GET should not emit conflictResolutions")

	// 2. New GET with afterConflictResAt exports the resolution.
	reqNew := httptest.NewRequest(http.MethodGet, "/api/sync/delta?afterMsgId=0&afterConflictResAt=&excludeOrigin=host-b", nil)
	recNew := httptest.NewRecorder()
	srvA.handleSyncDeltaGet(recNew, reqNew)
	tbFailIf(t, recNew.Code != http.StatusOK, "new GET delta = %d: %s", recNew.Code, recNew.Body.String())
	var deltaNew state.SyncDelta
	tbMust(t, json.Unmarshal(recNew.Body.Bytes(), &deltaNew))
	tbFailIf(t, len(deltaNew.ConflictResolutions) != 1 || deltaNew.ConflictResolutions[0].ConflictID != cfA.ConflictID, "expected 1 conflict resolution, got %+v", deltaNew.ConflictResolutions)

	// 3. POST delta into Host B marks conflict resolved AND deletes local .conflict-* file on disk.
	body, err := json.Marshal(deltaNew)
	tbMust(t, err)
	reqPost := httptest.NewRequest(http.MethodPost, "/api/sync/delta", bytes.NewReader(body))
	recPost := httptest.NewRecorder()
	srvB.handleSyncDeltaPost(recPost, reqPost)
	tbFailIf(t, recPost.Code != http.StatusOK, "POST delta = %d: %s", recPost.Code, recPost.Body.String())

	gotB, ok, err := storeB.GetSyncConflict(cfA.ConflictID)
	tbFailIf(t, err != nil || !ok || gotB.Status != "resolved" || gotB.Resolution != "keep_local", "Host B conflict = %+v ok=%v err=%v", gotB, ok, err)
	if _, statErr := os.Stat(copyAbsB); !os.IsNotExist(statErr) {
		t.Fatalf("expected Host B conflict copy %s removed, statErr=%v", copyAbsB, statErr)
	}
}
