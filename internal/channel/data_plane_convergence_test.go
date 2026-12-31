package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// newDataPlaneMeshTestServer boots a full Hub + Memory + Mesh + HTTPServer node
// suitable for multi-round end-to-end data-plane convergence tests.
func newDataPlaneMeshTestServer(t *testing.T, hostID, apiToken string) (*hub.Hub, *HTTPServer, *httptest.Server, *memory.Store) {
	t.Helper()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _, err := config.Load(tmp, "")
	tbMust(t, err)
	enabled := true
	cfg.Node = &config.NodeConfig{ID: hostID}
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}
	cfg.HTTP = config.HTTPConfig{Host: "127.0.0.1", APIToken: apiToken}
	store := tbVal(state.NewStore(cfg.StateFile))(t)
	t.Cleanup(func() { _ = store.Close() })
	_ = store.SetMeta("sync_host_id", hostID)

	reg := harness.NewDefaultRegistry(cfg)
	h := hub.New(cfg, store, nil, reg)
	h.SyncPortableMetaSnapshot()
	t.Cleanup(func() { h.Close() })
	memStore := h.Memory()

	srv := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	ts := httptest.NewServer(srv.srv.Handler)
	t.Cleanup(ts.Close)
	tbFailNowIf(t, h.MeshNode() == nil || h.MeshSync() == nil || h.EventLog() == nil, "expected mesh node and eventlog active")
	return h, srv, ts, memStore
}

func TestCompactionBlockCrossHostReplayAndHeterogeneousConvergence(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hostA, _, tsA, _ := newDataPlaneMeshTestServer(t, "host-a", "tok-a")
	hostB, srvB, tsB, _ := newDataPlaneMeshTestServer(t, "host-b", "tok-b")

	// Warm Host B's in-memory history search index BEFORE sync to verify live incremental update.
	warmRes, err := hostB.Store().SearchHistory(state.HistorySearchOptions{Query: "quasar-compaction-marker", Limit: 10})
	tbMust(t, err)
	tbFailIf(t, len(warmRes.Hits) != 0, "expected 0 pre-sync hits, got %d", len(warmRes.Hits))

	// Seed messages + T1 & T2 compaction blocks on Host A.
	base := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	msg1 := state.ChatMessage{
		ID:         "msg_cb_1",
		BotID:      "assistant",
		SessionID:  "sess_cb_1",
		Role:       "user",
		From:       "web",
		Text:       "Investigate quasar-compaction-marker latency spike",
		OriginHost: hostA.HostID(),
		CreatedAt:  base.Format(state.FixedWidthUTCFormat),
	}
	msg2 := state.ChatMessage{
		ID:         "msg_cb_2",
		BotID:      "assistant",
		SessionID:  "sess_cb_1",
		Role:       "assistant",
		From:       "bot:assistant",
		Text:       "Root cause isolated for quasar-compaction-marker in storage WAL",
		OriginHost: hostA.HostID(),
		CreatedAt:  base.Add(2 * time.Second).Format(state.FixedWidthUTCFormat),
	}
	m1, err := hostA.Store().AppendMessage(msg1)
	tbMust(t, err)
	m2, err := hostA.Store().AppendMessage(msg2)
	tbMust(t, err)
	_, err = hostA.EventLogBridge().RecordMessage(ctx, m1)
	tbMust(t, err)
	_, err = hostA.EventLogBridge().RecordMessage(ctx, m2)
	tbMust(t, err)

	b1, err := hostA.Store().CreateCompactionBlock(state.CompactionBlock{
		ID:          "cb_t1_001",
		BotID:       "assistant",
		SessionID:   "sess_cb_1",
		Tier:        1,
		Topic:       "quasar-compaction-marker",
		Summary:     "T1 summary covering quasar-compaction-marker WAL diagnosis",
		FromMsgID:   m1.ID,
		ToMsgID:     m2.ID,
		MsgCount:    2,
		TokenBefore: 420,
		TokenAfter:  88,
		CreatedAt:   base.Add(5 * time.Second).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	_, err = hostA.EventLogBridge().RecordCompactionBlock(ctx, b1)
	tbMust(t, err)

	b2, err := hostA.Store().DistillCompactionBlocks(state.CompactionBlock{
		ID:          "cb_t2_001",
		BotID:       "assistant",
		SessionID:   "sess_cb_1",
		Tier:        2,
		Topic:       "quasar-compaction-marker",
		Summary:     "T2 distilled summary of quasar-compaction-marker fix",
		FromMsgID:   m1.ID,
		ToMsgID:     m2.ID,
		MsgCount:    2,
		TokenBefore: 420,
		TokenAfter:  44,
		CreatedAt:   base.Add(10 * time.Second).Format(state.FixedWidthUTCFormat),
	}, []string{b1.ID})
	tbMust(t, err)
	b1Reloaded, ok := hostA.Store().GetCompactionBlock(b1.ID)
	tbFailIf(t, !ok, "expected b1 present on hostA")
	_, err = hostA.EventLogBridge().RecordCompactionBlock(ctx, b1Reloaded)
	tbMust(t, err)
	_, err = hostA.EventLogBridge().RecordCompactionBlock(ctx, b2)
	tbMust(t, err)

	// Connect Host A <-> Host B via Mesh AND HTTP peer, then run 3 full Mesh sync rounds.
	hostA.RegisterDeviceMeshPeer(hostB.HostID(), hostB.MeshNode().PeerID(), hostB.MeshNode().LocalAddr().String())
	tbMust(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: hostA.HostID(), Label: "Host A", URL: tsA.URL, Token: "tok-a", Priority: 10}))

	for round := 1; round <= 3; round++ {
		code, raw := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodPost, "/api/mesh/sync", `{"hostId":"`+hostA.HostID()+`"}`)
		tbFailIf(t, code != http.StatusOK, "round %d /api/mesh/sync status=%d body=%s", round, code, string(raw))
		var resp struct {
			OK      bool                 `json:"ok"`
			Results []MeshSyncPeerResult `json:"results"`
		}
		tbMust(t, json.Unmarshal(raw, &resp))
		tbFailIf(t, !resp.OK || len(resp.Results) != 1 || resp.Results[0].Error != "", "round %d unexpected resp: %+v", round, resp)
		if round >= 2 {
			r := resp.Results[0]
			tbFailIf(t, r.EventsReceived != 0 || r.ReplayedMessages != 0 || r.ReplayedCompactionBlocks != 0,
				"round %d mesh sync expected 0 transfers/replays, got %+v", round, r)
		}
	}

	// Verify compaction blocks (T1 superseded + T2 active) and expand_compact messages on Host B.
	activeBlocks, err := hostB.Store().ListCompactionBlocks("assistant", true, 10)
	tbMust(t, err)
	tbFailIf(t, len(activeBlocks) != 1 || activeBlocks[0].ID != b2.ID, "expected active T2 block on hostB, got %+v", activeBlocks)

	allBlocks, err := hostB.Store().ListCompactionBlocks("assistant", false, 10)
	tbMust(t, err)
	tbFailIf(t, len(allBlocks) != 2, "expected 2 total blocks (T1+T2) on hostB, got %+v", allBlocks)

	gotBlock, gotMsgs, total, err := hostB.Store().GetCompactionBlockMessages(b2.ID, 0, 10)
	tbMust(t, err)
	tbFailIf(t, gotBlock.ID != b2.ID || total != 2 || len(gotMsgs) != 2,
		"expand_compact on hostB failed: block=%+v total=%d msgs=%d", gotBlock, total, len(gotMsgs))

	cbHits, err := hostB.Store().SearchCompactionBlocks("assistant", nil, "quasar-compaction-marker", 10)
	tbMust(t, err)
	tbFailIf(t, len(cbHits) == 0, "expected compaction block search hit on hostB")

	// Verify live in-memory history search index on Host B updated WITHOUT restart.
	histRes, err := hostB.Store().SearchHistory(state.HistorySearchOptions{Query: "quasar-compaction-marker", Limit: 10})
	tbMust(t, err)
	tbFailIf(t, len(histRes.Hits) < 2, "expected immediate history search hit after sync, got %d hits", len(histRes.Hits))

	// Also verify HTTP Delta sync path (including heterogeneous old server that ignores afterCompactionBlockAt) across 3 rounds.
	hostC, _, _, _ := newDataPlaneMeshTestServer(t, "host-c", "tok-c")
	// Warm histIdx on hostC before HTTP pull.
	preC, err := hostC.Store().SearchHistory(state.HistorySearchOptions{Query: "quasar-compaction-marker", Limit: 10})
	tbMust(t, err)
	tbFailIf(t, len(preC.Hits) != 0, "expected 0 pre-sync hits on hostC")

	syncC := syncer.New(hostC.Config())
	syncC.SetStore(hostC.Store())
	for round := 1; round <= 3; round++ {
		sums, err := syncC.SyncWithPeerWithOptions(ctx, nil, tsA.URL, "tok-a", "pull", syncer.SyncOptions{
			SkipPortable: true,
			SkipMedia:    true,
		})
		tbMust(t, err)
		if round >= 2 {
			for _, sum := range sums {
				tbFailIf(t, sum.MessagesSynced != 0, "HTTP delta round %d expected 0 messages synced, got %+v", round, sum)
			}
		}
	}
	gotBlockC, gotMsgsC, totalC, err := hostC.Store().GetCompactionBlockMessages(b2.ID, 0, 10)
	tbMust(t, err)
	tbFailIf(t, gotBlockC.ID != b2.ID || totalC != 2 || len(gotMsgsC) != 2,
		"HTTP delta expand_compact on hostC failed: block=%+v total=%d msgs=%d", gotBlockC, totalC, len(gotMsgsC))
	postC, err := hostC.Store().SearchHistory(state.HistorySearchOptions{Query: "quasar-compaction-marker", Limit: 10})
	tbMust(t, err)
	tbFailIf(t, len(postC.Hits) < 2, "expected immediate history search hit on hostC after HTTP delta, got %d", len(postC.Hits))

	// Heterogeneous Old Peer simulation: old server returns legacy delta without CompactionBlocks.
	var legacyMu sync.Mutex
	legacyFiles := make(map[string]syncer.FileEntry)
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sync/delta":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(state.SyncDelta{})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "messagesSynced": 0})
		case "/api/sync/manifest":
			legacyMu.Lock()
			files := make([]syncer.FileEntry, 0, len(legacyFiles))
			for _, f := range legacyFiles {
				files = append(files, f)
			}
			legacyMu.Unlock()
			_ = json.NewEncoder(w).Encode(syncer.Manifest{HostID: "host-legacy", Files: files})
		case "/api/sync/file":
			rel := r.URL.Query().Get("path")
			sha := r.URL.Query().Get("sha256")
			legacyMu.Lock()
			legacyFiles[rel] = syncer.FileEntry{Path: rel, SHA256: sha, ModTimeUnix: time.Now().Unix()}
			legacyMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer legacySrv.Close()

	for round := 1; round <= 3; round++ {
		sums, err := syncC.SyncWithPeerWithOptions(ctx, nil, legacySrv.URL, "", "both", syncer.SyncOptions{
			SkipPortable: true,
			SkipMedia:    true,
		})
		tbMust(t, err)
		if round >= 2 {
			for _, sum := range sums {
				tbFailIf(t, sum.MessagesSynced != 0 || sum.FilesSynced != 0, "heterogeneous legacy delta round %d expected 0 transfers, got %+v", round, sum)
			}
		}
	}
	_ = srvB
}

func TestPinnedArtifactsWorkspaceOnDemandAndDedupAttachmentsOfflineNo404(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hostA, srvA, tsA, memA := newDataPlaneMeshTestServer(t, "host-a", "tok-a")
	hostB, srvB, tsB, memB := newDataPlaneMeshTestServer(t, "host-b", "tok-b")

	// Connect Host A <-> Host B.
	hostA.RegisterDeviceMeshPeer(hostB.HostID(), hostB.MeshNode().PeerID(), hostB.MeshNode().LocalAddr().String())
	tbMust(t, hostB.UpsertClusterPeer(config.SyncPeerConfig{ID: hostA.HostID(), Label: "Host A", URL: tsA.URL, Token: "tok-a", Priority: 10}))
	tbMust(t, hostA.UpsertClusterPeer(config.SyncPeerConfig{ID: hostB.HostID(), Label: "Host B", URL: tsB.URL, Token: "tok-b", Priority: 10}))

	// --- 1. Pinned Artifact real-time sync (metadata + content via CAS/Mesh) ---
	wsA := filepath.Join(hostA.Config().ProjectRoot, "workspaces", "assistant")
	pinRel := "reports/pinned-q4.md"
	pinContent := []byte("# Q4 Architecture Report\nUnique marker: zenith-pinned-artifact-2026\n")
	tbMust(t, os.MkdirAll(filepath.Join(wsA, "reports"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsA, filepath.FromSlash(pinRel)), pinContent, 0o644))

	pinned, err := hostA.PinArtifact("assistant", pinRel, "Q4 Report", "user")
	tbMust(t, err)
	tbFailIf(t, pinned.Path != pinRel, "unexpected pinned path: %+v", pinned)

	// --- 2. Memory file sync -> immediate recall_memory index update ---
	memFileA := filepath.Join(wsA, "memory", "items", "fact-nebula.md")
	tbMust(t, os.MkdirAll(filepath.Dir(memFileA), 0o755))
	tbMust(t, os.WriteFile(memFileA, []byte("---\nid: mem_nebula01\ntitle: Nebula Sync Fact\nkind: fact\ntags:\n  - sync\nupdated_at: 2026-12-31T05:00:00Z\n---\nThe nebula-index-token is automatically reindexed on sync.\n"), 0o644))
	_, _ = memA.SyncFromDisk(ctx)
	srvA.syncService().InvalidateManifestCache()

	// --- 3. Deduplicated attachment offline 404 protection ---
	sharedPayload := []byte("%PDF-1.4\n%deduplicated-attachment-offline-safety-payload-2026\n")
	att1, err := hostA.SaveInboundAttachment("assistant", "spec-v1.pdf", sharedPayload)
	tbMust(t, err)
	att2, err := hostA.SaveInboundAttachment("assistant", "spec-v2.pdf", sharedPayload)
	tbMust(t, err)
	tbFailIf(t, att1.Media.ID == att2.Media.ID, "expected distinct attachment IDs on dedup hit: %s == %s", att1.Media.ID, att2.Media.ID)
	storageID := att1.Media.ID
	tbFailIf(t, !strings.HasSuffix(att2.Media.URL, "/api/media/"+storageID), "expected att2 URL to alias storageID %s, got %q", storageID, att2.Media.URL)

	// Commit att2 into a chat message and expire/delete staged att1 to verify CountStorageMediaRefs keeps backing file safe!
	msgAtt, err := hostA.Store().AppendMessage(state.ChatMessage{
		ID:         "msg_dedup_att_1",
		BotID:      "assistant",
		Role:       "user",
		From:       "web",
		Text:       "attached deduplicated spec",
		OriginHost: hostA.HostID(),
		CreatedAt:  time.Date(2026, 12, 31, 5, 1, 0, 0, time.UTC).Format(state.FixedWidthUTCFormat),
		Media:      []state.MessageMedia{att2.Media},
	})
	tbMust(t, err)
	tbMust(t, hostA.Store().CommitAttachments([]string{att2.Media.ID}, "sess_att_1", msgAtt.ID))
	tbMust(t, hostA.Store().DeleteAttachment(att1.Media.ID))
	refs, err := hostA.Store().CountStorageMediaRefs(storageID)
	tbMust(t, err)
	tbFailIf(t, refs < 1, "CountStorageMediaRefs(%s) = %d, want >= 1 so GC never deletes deduplicated file", storageID, refs)

	_, err = hostA.EventLogBridge().RecordMessage(ctx, msgAtt)
	tbMust(t, err)
	_, _, err = hostA.EventLogBridge().RecordMediaBlob(ctx, hostA.MediaDir(), msgAtt.Media[0])
	tbMust(t, err)

	// Run 3 rounds of Mesh sync + HTTP file sync (Host B <- Host A).
	for round := 1; round <= 3; round++ {
		code, raw := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodPost, "/api/mesh/sync", `{"hostId":"`+hostA.HostID()+`"}`)
		tbFailIf(t, code != http.StatusOK, "mesh round %d failed: %d %s", round, code, string(raw))
		if round >= 2 {
			var resp struct {
				Results []MeshSyncPeerResult `json:"results"`
			}
			tbMust(t, json.Unmarshal(raw, &resp))
			r := resp.Results[0]
			tbFailIf(t, r.EventsReceived != 0 || r.ReplayedMessages != 0 || r.MediaBlobsFetched != 0,
				"mesh round %d expected 0 transfers, got %+v", round, r)
		}
		sums, err := srvB.syncService().SyncWithPeerWithOptions(ctx, nil, tsA.URL, "tok-a", "pull", syncer.SyncOptions{
			SkipPortable: true,
			SkipMedia:    true,
			SkipMessages: true,
			SkipDelta:    true,
		})
		tbMust(t, err)
		if round >= 2 {
			for _, sum := range sums {
				tbFailIf(t, sum.FilesSynced != 0, "file pull round %d expected 0 files synced, got %+v", round, sum)
			}
		}
	}

	// Verify Pinned Artifact metadata + file content materialized on Host B.
	pinnedB, err := hostB.ListPinnedArtifacts("assistant")
	tbMust(t, err)
	tbFailIf(t, len(pinnedB) != 1 || pinnedB[0].Path != pinRel, "expected pinned artifact synced to hostB, got %+v", pinnedB)
	wsB := filepath.Join(hostB.Config().ProjectRoot, "workspaces", "assistant")
	gotPinnedBytes, err := os.ReadFile(filepath.Join(wsB, filepath.FromSlash(pinRel)))
	tbMust(t, err)
	tbFailIf(t, !bytes.Equal(gotPinnedBytes, pinContent), "pinned artifact content mismatch on hostB")

	// Verify recall_memory on Host B immediately finds newly synced memory item without restart!
	memResB, err := memB.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: "assistant", Query: "nebula-index-token"})
	tbMust(t, err)
	tbFailIf(t, len(memResB.Items) != 1, "expected immediate recall_memory hit on hostB after file sync, got %+v", memResB.Items)

	// --- 4. Workspace Artifact on-demand pull & local caching ---
	onDemandRel := "artifacts/on-demand-report.txt"
	onDemandBytes := []byte("fresh workspace artifact only created on host-a after sync")
	tbMust(t, os.MkdirAll(filepath.Join(wsA, "artifacts"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsA, filepath.FromSlash(onDemandRel)), onDemandBytes, 0o644))
	// Confirm absent on Host B before request.
	_, statErr := os.Stat(filepath.Join(wsB, filepath.FromSlash(onDemandRel)))
	tbFailIf(t, !os.IsNotExist(statErr), "expected on-demand file absent on hostB before pull")

	// Request via Host B's /files/content and /files/raw -> must pull on demand and cache locally.
	qPath := url.QueryEscape(onDemandRel)
	code, body := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodGet, "/api/bots/assistant/files/content?path="+qPath, "")
	tbFailIf(t, code != http.StatusOK || !strings.Contains(string(body), string(onDemandBytes)),
		"on-demand /files/content failed: status=%d body=%s", code, string(body))

	code, rawBytes := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodGet, "/api/bots/assistant/files/raw?path="+qPath, "")
	tbFailIf(t, code != http.StatusOK || !bytes.Equal(rawBytes, onDemandBytes),
		"on-demand /files/raw failed: status=%d body=%q", code, string(rawBytes))

	// Also verify /files/ticket triggers on-demand fetch for a second un-cached file!
	onDemandRel2 := "artifacts/ticket-report.txt"
	onDemandBytes2 := []byte("second workspace artifact fetched via /files/ticket")
	tbMust(t, os.WriteFile(filepath.Join(wsA, filepath.FromSlash(onDemandRel2)), onDemandBytes2, 0o644))
	code, ticketBody := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodPost, "/api/bots/assistant/files/ticket", `{"path":"`+onDemandRel2+`"}`)
	tbFailIf(t, code != http.StatusOK || !strings.Contains(string(ticketBody), `"ticket"`),
		"on-demand /files/ticket failed: status=%d body=%s", code, string(ticketBody))

	// --- 5. Take Host A completely OFFLINE! ---
	tsA.Close()
	hostA.Close()

	// Surviving Host B MUST STILL serve:
	// (a) Cached workspace artifact (200 OK)
	code, rawAfterOffline := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodGet, "/api/bots/assistant/files/raw?path="+qPath, "")
	tbFailIf(t, code != http.StatusOK || !bytes.Equal(rawAfterOffline, onDemandBytes),
		"cached workspace artifact failed after host-a offline: status=%d", code)

	// (b) Deduplicated attachment via BOTH canonical storageID AND alias att2.Media.ID (200 OK, NO 404!)
	for _, mediaID := range []string{storageID, att2.Media.ID} {
		code, gotMedia := doMeshTestAPI(t, tsB.URL, "tok-b", http.MethodGet, "/api/media/"+mediaID, "")
		tbFailIf(t, code != http.StatusOK || !bytes.Equal(gotMedia, sharedPayload),
			"dedup attachment /api/media/%s returned status=%d len=%d after origin host offline (expected 200 OK)", mediaID, code, len(gotMedia))
	}
}

func TestHubPortableFieldLevelMergeEndToEndMultiRoundConvergence(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	hostA, srvA, tsA, _ := newDataPlaneMeshTestServer(t, "host-a", "tok-a")
	hostB, srvB, tsB, _ := newDataPlaneMeshTestServer(t, "host-b", "tok-b")

	// Bring both nodes to identical T0 baseline first (round 1).
	tbMust(t, hostA.SetDefaultModels("sonnet", map[string]string{"claude": "sonnet", "codex": "gpt-5"}))
	showTrue := true
	tbMust(t, hostA.SetSessionContextConfig(&config.SessionContextConfig{
		ShowContextStats:        &showTrue,
		AutoCompactThresholdPct: 75,
	}))
	baseModel := "sonnet"
	basePerm := "ask"
	_, err := hostA.UpdateBot("assistant", hub.BotUpdate{Model: &baseModel, PermissionMode: &basePerm})
	tbMust(t, err)

	// Sync baseline A -> B.
	_, err = srvB.syncService().SyncWithPeerWithOptions(ctx, nil, tsA.URL, "tok-a", "pull", syncer.SyncOptions{
		SkipMedia:    true,
		SkipMessages: true,
		SkipDelta:    true,
	})
	tbMust(t, err)

	// Advance until UTC nanosecond timestamp string strictly exceeds baseline without time.Sleep.
	waitNextUTCTick := func() {
		prev := time.Now().UTC().Format(state.FixedWidthUTCFormat)
		for time.Now().UTC().Format(state.FixedWidthUTCFormat) == prev {
		}
	}
	waitNextUTCTick()

	// Offline edit on Host A: bot Model + defaultModels["claude"] + sessionContext.AutoCompactThresholdPct.
	newModelA := "opus"
	_, err = hostA.UpdateBot("assistant", hub.BotUpdate{Model: &newModelA})
	tbMust(t, err)
	tbMust(t, hostA.SetDefaultModels("sonnet", map[string]string{"claude": "opus", "codex": "gpt-5"}))
	tbMust(t, hostA.SetSessionContextConfig(&config.SessionContextConfig{
		ShowContextStats:        &showTrue,
		AutoCompactThresholdPct: 85,
	}))

	waitNextUTCTick()

	// Offline edit on Host B (strictly later wall-clock!): bot PermissionMode + defaultModels["codex"] + sessionContext.ShowContextStats.
	newPermB := "auto"
	_, err = hostB.UpdateBot("assistant", hub.BotUpdate{PermissionMode: &newPermB})
	tbMust(t, err)
	tbMust(t, hostB.SetDefaultModels("sonnet", map[string]string{"claude": "sonnet", "codex": "gpt-5.4"}))
	showFalse := false
	tbMust(t, hostB.SetSessionContextConfig(&config.SessionContextConfig{
		ShowContextStats:        &showFalse,
		AutoCompactThresholdPct: 75,
	}))

	// Run 3 bidirectional portable sync rounds; Round 1 merges both offline edits, Rounds 2..3 MUST report ConfigChanged==false!
	for round := 1; round <= 3; round++ {
		sumsB, err := srvB.syncService().SyncWithPeerWithOptions(ctx, nil, tsA.URL, "tok-a", "both", syncer.SyncOptions{
			SkipMedia:    true,
			SkipMessages: true,
			SkipDelta:    true,
		})
		tbMust(t, err)
		sumsA, err := srvA.syncService().SyncWithPeerWithOptions(ctx, nil, tsB.URL, "tok-b", "both", syncer.SyncOptions{
			SkipMedia:    true,
			SkipMessages: true,
			SkipDelta:    true,
		})
		tbMust(t, err)
		if round >= 2 {
			for _, sum := range append(sumsB, sumsA...) {
				tbFailIf(t, sum.ConfigChanged, "round %d expected ConfigChanged==false, got %+v", round, sum)
			}
		}
	}

	// Verify BOTH nodes preserved ALL disjoint offline edits from BOTH hosts!
	for _, h := range []*hub.Hub{hostA, hostB} {
		bot, ok := h.GetBot("assistant")
		tbFailIf(t, !ok, "%s missing assistant bot", h.HostID())
		tbFailIf(t, bot.Model != "opus", "%s lost host-a bot.Model edit: got %q", h.HostID(), bot.Model)
		tbFailIf(t, bot.PermissionMode != "auto", "%s lost host-b bot.PermissionMode edit: got %q", h.HostID(), bot.PermissionMode)
		cfg := h.Config()
		tbFailIf(t, cfg.DefaultModels["claude"] != "opus" || cfg.DefaultModels["codex"] != "gpt-5.4",
			"%s lost global DefaultModels field merge: got %+v", h.HostID(), cfg.DefaultModels)
		tbFailIf(t, cfg.SessionContext == nil || cfg.SessionContext.AutoCompactThresholdPct != 85 || cfg.SessionContext.ShowContextStats == nil || *cfg.SessionContext.ShowContextStats != false,
			"%s lost global SessionContext field merge: got %+v", h.HostID(), cfg.SessionContext)
	}
}
