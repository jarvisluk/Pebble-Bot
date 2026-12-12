package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
)

func doAdminJSON(t *testing.T, handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Origin", "http://127.0.0.1:3789")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestEffectiveAutoSyncIntervalBounds(t *testing.T) {
	t.Parallel()
	if got := effectiveAutoSyncInterval(0); got != 60*time.Second {
		t.Fatalf("intervalSec=0 => %v, want 60s", got)
	}
	if got := effectiveAutoSyncInterval(-5); got != 60*time.Second {
		t.Fatalf("intervalSec=-5 => %v, want 60s", got)
	}
	if got := effectiveAutoSyncInterval(3); got != 10*time.Second {
		t.Fatalf("intervalSec=3 => %v, want 10s min clamp", got)
	}
	if got := effectiveAutoSyncInterval(45); got != 45*time.Second {
		t.Fatalf("intervalSec=45 => %v, want 45s", got)
	}
}

func TestBackgroundAutoSyncLoopRunsRespectsDisabledAndShutdown(t *testing.T) {
	t.Parallel()

	// Peer host A with a session + message to pull.
	srvA, hubA := newTestServer(t, `{
		"http":{"apiToken":"peer-tok"},
		"bots":[{"id":"assistant","name":"Host A Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")

	sessA, err := hubA.Store().EnsureActiveSession("assistant", "claude", "sonnet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hubA.Store().AppendMessage(state.ChatMessage{
		ID:         "auto_msg_1",
		SessionID:  sessA.ID,
		BotID:      "assistant",
		Turn:       1,
		Role:       "user",
		From:       "web",
		Text:       "synced via background loop",
		OriginHost: "host-a",
		CreatedAt:  "2026-12-12T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)

	// 1. AutoSync=false must NOT start the loop or sync anything.
	srvDisabled, hubDisabled := newTestServer(t, `{
		"http":{"apiToken":"tok-b"},
		"sync":{"autoSync":false,"intervalSec":10,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"peer-tok","priority":10}]},
		"bots":[{"id":"assistant","name":"Disabled Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvDisabled.Shutdown(context.Background()) })
	srvDisabled.autoSyncIntervalOverride = 20 * time.Millisecond
	if started := srvDisabled.ensureAutoSyncLoop(); started {
		t.Fatal("expected ensureAutoSyncLoop() == false when autoSync is false")
	}
	time.Sleep(60 * time.Millisecond)
	msgsDisabled, err := hubDisabled.Store().ListMessages("assistant", 10)
	if err != nil || len(msgsDisabled) != 0 {
		t.Fatalf("expected 0 synced messages when autoSync=false, got %d (err=%v)", len(msgsDisabled), err)
	}

	// 2. AutoSync=true with configured peer automatically syncs on tick and stops cleanly on Shutdown.
	srvEnabled, hubEnabled := newTestServer(t, `{
		"http":{"apiToken":"tok-c"},
		"sync":{"autoSync":true,"intervalSec":15,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"peer-tok","priority":10}]},
		"bots":[{"id":"assistant","name":"Enabled Assistant"}]
	}`)
	_ = hubEnabled.Store().SetMeta("sync_host_id", "host-c")
	srvEnabled.autoSyncIntervalOverride = 25 * time.Millisecond
	if started := srvEnabled.ensureAutoSyncLoop(); !started {
		t.Fatal("expected ensureAutoSyncLoop() == true when autoSync=true and peer configured")
	}

	deadline := time.Now().Add(3 * time.Second)
	synced := false
	for time.Now().Before(deadline) {
		msgs, _ := hubEnabled.Store().ListMessages("assistant", 10)
		if len(msgs) == 1 && msgs[0].ID == "auto_msg_1" {
			synced = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !synced {
		t.Fatal("background auto-sync loop did not pull auto_msg_1 within deadline")
	}

	shCtx, shCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shCancel()
	if err := srvEnabled.Shutdown(shCtx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	srvEnabled.autoSyncMu.Lock()
	stillRunning := srvEnabled.autoSyncRunning
	srvEnabled.autoSyncMu.Unlock()
	if stillRunning {
		t.Fatal("expected auto-sync goroutine to stop cleanly on Shutdown")
	}

	// 3. Offline peer skips cleanly without error or panic.
	srvOffline, _ := newTestServer(t, `{
		"http":{"apiToken":"tok-d"},
		"sync":{"autoSync":true,"peers":[{"id":"offline-host","url":"http://127.0.0.1:1","priority":10}]},
		"bots":[{"id":"assistant","name":"Offline Test"}]
	}`)
	t.Cleanup(func() { _ = srvOffline.Shutdown(context.Background()) })
	if n := srvOffline.runAutoSyncCycle(context.Background()); n != 0 {
		t.Fatalf("expected 0 synced peers when peer is offline, got %d", n)
	}
}

func TestClusterManifestIdentityJoinPreviewAndBidirectionalJoin(t *testing.T) {
	t.Parallel()

	// Host A (remote primary): has assistant ("Mini Assistant"), coder, project app (1111...), shared-lib (2222...).
	srvA, hubA := newTestServer(t, `{
		"http":{"apiToken":"tok-a"},
		"sync":{"priority":10},
		"bots":[
			{"id":"assistant","name":"Mini Assistant","description":"Home server assistant"},
			{"id":"coder","name":"Coder","description":"Code specialist"}
		],
		"projects":[
			{"id":"app","name":"Mini App","rootCommit":"1111111111111111111111111111111111111111","defaultBranch":"main"},
			{"id":"shared-lib","name":"Shared Lib","rootCommit":"2222222222222222222222222222222222222222","defaultBranch":"main"}
		]
	}`)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "mac-mini")

	// Append an outbound message through Hub.SendOutboundMessage so Hub.appendMessage stamps OriginHost!
	if _, err := hubA.SendOutboundMessage("assistant", "Hello from Mac mini", nil); err != nil {
		t.Fatalf("hubA.SendOutboundMessage: %v", err)
	}
	msgsA0, err := hubA.Store().ListMessages("assistant", 10)
	if err != nil || len(msgsA0) != 1 || msgsA0[0].OriginHost != "mac-mini" {
		t.Fatalf("expected Hub.appendMessage to populate OriginHost=mac-mini, got %+v err=%v", msgsA0, err)
	}

	// Verify GET /api/cluster/manifest creates Ed25519 identity and returns a validly signed manifest.
	mRecA := doAdminJSON(t, srvA.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-a", "")
	if mRecA.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/manifest = %d: %s", mRecA.Code, mRecA.Body.String())
	}
	var manifestA cluster.ClusterManifest
	if err := json.Unmarshal(mRecA.Body.Bytes(), &manifestA); err != nil {
		t.Fatal(err)
	}
	if manifestA.ClusterID == "" || manifestA.Epoch != 1 || manifestA.Signature == "" || len(manifestA.Hosts) != 1 {
		t.Fatalf("unexpected Host A manifest: %+v", manifestA)
	}
	if err := manifestA.VerifyRootSignature(""); err != nil {
		t.Fatalf("Host A manifest signature invalid: %v", err)
	}
	idPathA := filepath.Join(filepath.Dir(hubA.Config().StateFile), "cluster-identity.json")
	if _, err := os.Stat(idPathA); err != nil {
		t.Fatalf("expected persisted cluster-identity.json at %s: %v", idPathA, err)
	}

	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)

	// Host B (independent laptop): colliding assistant, local-only writer, colliding app (aaaa...), same repo my-lib (2222...).
	srvB, hubB := newTestServer(t, `{
		"http":{"apiToken":"tok-b"},
		"sync":{"priority":20,"autoSync":false},
		"bots":[
			{"id":"assistant","name":"Book Assistant","description":"Laptop assistant"},
			{"id":"writer","name":"Writer","description":"Drafting bot"}
		],
		"projects":[
			{"id":"app","name":"Book App","rootCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","defaultBranch":"main"},
			{"id":"my-lib","name":"My Local Lib","rootCommit":"2222222222222222222222222222222222222222","defaultBranch":"main"}
		]
	}`)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "macbook")

	if _, err := hubB.SendOutboundMessage("assistant", "Local MacBook note", nil); err != nil {
		t.Fatalf("hubB.SendOutboundMessage: %v", err)
	}

	// 1. Dry-run preview must detect collisions WITHOUT mutating Host B.
	prevBody := `{"peerUrl":"` + tsA.URL + `","peerToken":"tok-a"}`
	prevRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/join/preview", "tok-b", prevBody)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("POST /api/cluster/join/preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prevResp struct {
		OK             bool                     `json:"ok"`
		DryRun         bool                     `json:"dryRun"`
		RemoteHostID   string                   `json:"remoteHostId"`
		Plan           syncer.JoinMergePlan     `json:"plan"`
		RemoteManifest *cluster.ClusterManifest `json:"remoteManifest"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !prevResp.DryRun || !prevResp.Plan.Summary.RequiresResolution || prevResp.RemoteManifest == nil {
		t.Fatalf("unexpected join preview response: %+v", prevResp)
	}
	if prevResp.Plan.Summary.BotsCollision != 1 || prevResp.Plan.Summary.ProjectsIDCollisionDiffRepo != 1 || prevResp.Plan.Summary.ProjectsSameRepoDiffID != 1 {
		t.Fatalf("unexpected join preview summary: %+v", prevResp.Plan.Summary)
	}
	// Confirm dry-run did NOT mutate Host B peers, bots, or projects.
	if len(srvB.configuredPeerHosts()) != 0 || len(hubB.Bots()) != 2 {
		t.Fatalf("join preview mutated local state: peers=%d bots=%d", len(srvB.configuredPeerHosts()), len(hubB.Bots()))
	}

	// 2. Apply join with explicit resolutions: rename local assistant -> assistant-book, rename local app -> app-book, unify my-lib -> shared-lib.
	joinBody := `{
		"peerUrl":"` + tsA.URL + `",
		"peerToken":"tok-a",
		"botResolutions":{
			"assistant":{"strategy":"rename_local","newId":"assistant-book"}
		},
		"projectResolutions":{
			"app":{"strategy":"rename_local","newId":"app-book"},
			"shared-lib":"unify_remote_id"
		}
	}`
	joinRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/join", "tok-b", joinBody)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("POST /api/cluster/join = %d: %s", joinRec.Code, joinRec.Body.String())
	}
	var joinResp struct {
		OK       bool                    `json:"ok"`
		Peer     config.SyncPeerConfig   `json:"peer"`
		Pull     syncer.SyncSummary      `json:"pull"`
		Push     syncer.SyncSummary      `json:"push"`
		Manifest cluster.ClusterManifest `json:"manifest"`
	}
	if err := json.Unmarshal(joinRec.Body.Bytes(), &joinResp); err != nil {
		t.Fatal(err)
	}
	if !joinResp.OK || joinResp.Peer.ID != "mac-mini" {
		t.Fatalf("unexpected join response: %+v", joinResp)
	}
	if joinResp.Peer.Token != "" {
		t.Fatalf("expected redacted peer token in join response, got %q", joinResp.Peer.Token)
	}
	if strings.Contains(joinRec.Body.String(), "tok-a") {
		t.Fatalf("join response leaked plaintext peer token: %s", joinRec.Body.String())
	}
	mBRec := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-b", "")
	if mBRec.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/manifest on B = %d: %s", mBRec.Code, mBRec.Body.String())
	}
	if strings.Contains(mBRec.Body.String(), "tok-a") {
		t.Fatalf("cluster manifest leaked plaintext peer token: %s", mBRec.Body.String())
	}
	if err := joinResp.Manifest.VerifyRootSignature(""); err != nil {
		t.Fatalf("joined manifest signature invalid: %v", err)
	}
	if joinResp.Manifest.ClusterID != manifestA.ClusterID || len(joinResp.Manifest.Hosts) != 2 {
		t.Fatalf("expected joined manifest to adopt clusterId %q with 2 hosts, got %+v", manifestA.ClusterID, joinResp.Manifest)
	}

	// Check Host B converged state: assistant (from A), assistant-book (renamed local), coder (from A), writer (local).
	bBots := map[string]config.BotConfig{}
	for _, b := range hubB.Bots() {
		bBots[b.ID] = b
	}
	if len(bBots) != 4 || bBots["assistant"].Name != "Mini Assistant" || bBots["assistant-book"].Name != "Book Assistant" || bBots["coder"].ID != "coder" || bBots["writer"].ID != "writer" {
		t.Fatalf("unexpected Host B bots after join: %+v", bBots)
	}
	// Host B renamed local message stayed on assistant-book; remote message arrived on assistant!
	msgsBook, _ := hubB.Store().ListMessages("assistant-book", 10)
	if len(msgsBook) != 1 || msgsBook[0].Text != "Local MacBook note" {
		t.Fatalf("expected renamed local bot history preserved on assistant-book, got %+v", msgsBook)
	}
	msgsMiniOnB, _ := hubB.Store().ListMessages("assistant", 10)
	if len(msgsMiniOnB) != 1 || msgsMiniOnB[0].Text != "Hello from Mac mini" {
		t.Fatalf("expected remote assistant history pulled to Host B, got %+v", msgsMiniOnB)
	}

	// Check Host B projects: app (1111...), app-book (aaaa...), shared-lib (2222...), NO my-lib.
	bProjs := map[string]string{}
	for _, p := range hubB.ConfigSnapshotForJoin().Projects {
		bProjs[p.ID] = p.RootCommit
	}
	if len(bProjs) != 3 ||
		bProjs["app"] != "1111111111111111111111111111111111111111" ||
		bProjs["app-book"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		bProjs["shared-lib"] != "2222222222222222222222222222222222222222" {
		t.Fatalf("unexpected Host B projects after join: %+v", bProjs)
	}

	// Check bidirectional push: Host A MUST have received assistant-book, writer, app-book, and assistant-book's message!
	aBots := map[string]bool{}
	for _, b := range hubA.Bots() {
		aBots[b.ID] = true
	}
	if !aBots["assistant-book"] || !aBots["writer"] || !aBots["assistant"] || !aBots["coder"] {
		t.Fatalf("bidirectional join push did not propagate local bots to Host A: %+v", aBots)
	}
	msgsBookOnA, _ := hubA.Store().ListMessages("assistant-book", 10)
	if len(msgsBookOnA) != 1 || msgsBookOnA[0].Text != "Local MacBook note" {
		t.Fatalf("bidirectional join push did not propagate assistant-book messages to Host A: %+v", msgsBookOnA)
	}

	// Verify manifest hash-chain advances cleanly on host removal (revocation).
	rmRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/hosts/remove", "tok-b", `{"hostId":"mac-mini","confirmLocalAuth":true}`)
	if rmRec.Code != http.StatusOK {
		t.Fatalf("remove host = %d: %s", rmRec.Code, rmRec.Body.String())
	}
	m2Rec := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-b", "")
	var manifestB2 cluster.ClusterManifest
	if err := json.Unmarshal(m2Rec.Body.Bytes(), &manifestB2); err != nil {
		t.Fatal(err)
	}
	if err := cluster.VerifyManifestUpdate(joinResp.Manifest, manifestB2); err != nil {
		t.Fatalf("expected valid hash-chained manifest update after host removal: %v", err)
	}
	if !manifestB2.IsHostRevoked("mac-mini") {
		t.Fatalf("expected removed host mac-mini in RevokedHostIDs: %+v", manifestB2)
	}
}

func TestSyncNowDirectionsAndDeletionTombstonesNoResurrection(t *testing.T) {
	t.Parallel()

	srvA, hubA := newTestServer(t, `{
		"http":{"apiToken":"tok-a"},
		"sync":{"autoSync":false},
		"bots":[
			{
				"id":"assistant",
				"name":"Assistant",
				"schedules":[
					{"id":"daily","name":"Daily","dailyAt":"09:00","prompt":"morning"},
					{"id":"hourly","name":"Hourly","everyMinutes":60,"prompt":"check"}
				]
			},
			{"id":"temp-bot","name":"Temp Bot"}
		]
	}`)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")

	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)

	srvB, hubB := newTestServer(t, `{
		"http":{"apiToken":"tok-b"},
		"sync":{"autoSync":false,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"tok-a","priority":10}]},
		"bots":[{"id":"assistant","name":"Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "host-b")

	// Reject invalid direction cleanly.
	badDir := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"sideways"}`)
	if badDir.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid direction, got %d: %s", badDir.Code, badDir.Body.String())
	}

	// Default POST /api/sync/now (pull) brings temp-bot + both schedules to Host B.
	pullRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", ``)
	if pullRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/now (default) = %d: %s", pullRec.Code, pullRec.Body.String())
	}
	if !strings.Contains(pullRec.Body.String(), `"direction":"pull"`) {
		t.Fatalf("expected default direction=pull, got %s", pullRec.Body.String())
	}
	if _, ok := hubB.GetBot("temp-bot"); !ok {
		t.Fatal("expected temp-bot synced to Host B")
	}

	// Delete temp-bot and hourly schedule on Host A via HTTP routes (records tombstones).
	time.Sleep(5 * time.Millisecond)
	delBotRec := doAdminJSON(t, srvA.srv.Handler, http.MethodDelete, "/api/bots/temp-bot", "tok-a", "")
	if delBotRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/temp-bot = %d: %s", delBotRec.Code, delBotRec.Body.String())
	}
	delSchedRec := doAdminJSON(t, srvA.srv.Handler, http.MethodDelete, "/api/bots/assistant/routines/hourly", "tok-a", "")
	if delSchedRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/assistant/routines/hourly = %d: %s", delSchedRec.Code, delSchedRec.Body.String())
	}

	// Bidirectional sync from Host B (POST /api/sync/now {"direction":"both"}):
	// Host B pulls tombstones, removes temp-bot and hourly, and pushing back must NOT resurrect either on Host A!
	bothRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"both"}`)
	if bothRec.Code != http.StatusOK {
		t.Fatalf("POST /api/sync/now both = %d: %s", bothRec.Code, bothRec.Body.String())
	}
	var bothResp struct {
		OK          bool                 `json:"ok"`
		Direction   string               `json:"direction"`
		SyncedPeers int                  `json:"syncedPeers"`
		Summaries   []syncer.SyncSummary `json:"summaries"`
	}
	if err := json.Unmarshal(bothRec.Body.Bytes(), &bothResp); err != nil {
		t.Fatal(err)
	}
	if bothResp.Direction != "both" || bothResp.SyncedPeers != 1 || len(bothResp.Summaries) != 2 {
		t.Fatalf("expected direction=both with pull+push summaries, got %+v", bothResp)
	}

	if _, ok := hubB.GetBot("temp-bot"); ok {
		t.Fatal("expected temp-bot deleted on Host B via tombstone")
	}
	if _, ok := hubA.GetBot("temp-bot"); ok {
		t.Fatal("temp-bot resurrected on Host A after bidirectional sync!")
	}

	asstB, _ := hubB.GetBot("assistant")
	if len(asstB.Schedules) != 1 || asstB.Schedules[0].EffectiveID() != "daily" {
		t.Fatalf("expected only daily schedule on Host B after tombstone sync, got %+v", asstB.Schedules)
	}
	asstA, _ := hubA.GetBot("assistant")
	if len(asstA.Schedules) != 1 || asstA.Schedules[0].EffectiveID() != "daily" {
		t.Fatalf("hourly schedule resurrected on Host A after bidirectional sync: %+v", asstA.Schedules)
	}

	// Also verify explicit push direction works cleanly.
	if _, err := hubB.SendOutboundMessage("assistant", "pushed only message", nil); err != nil {
		t.Fatal(err)
	}
	pushRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"push"}`)
	if pushRec.Code != http.StatusOK || !strings.Contains(pushRec.Body.String(), `"direction":"push"`) {
		t.Fatalf("POST /api/sync/now push = %d: %s", pushRec.Code, pushRec.Body.String())
	}
	msgsA, _ := hubA.Store().ListMessages("assistant", 10)
	foundPushed := false
	for _, m := range msgsA {
		if m.Text == "pushed only message" && m.OriginHost == "host-b" {
			foundPushed = true
		}
	}
	if !foundPushed {
		t.Fatalf("expected pushed message with OriginHost=host-b on Host A, got %+v", msgsA)
	}
}

func TestClusterJoinAndManifestRedactPeerTokens(t *testing.T) {
	t.Parallel()

	const (
		peerSecret  = "super-secret-peer-tok-991"
		querySecret = "query-secret-tok-882"
		tsSecret    = "tailscale-secret-tok-773"
	)

	srvA, hubA := newTestServer(t, `{
		"http":{"apiToken":"`+peerSecret+`"},
		"sync":{"priority":10},
		"bots":[{"id":"assistant","name":"Host A Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")

	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)

	srvB, hubB := newTestServer(t, `{
		"http":{"apiToken":"tok-local-b"},
		"sync":{
			"priority":20,
			"autoSync":false,
			"peers":[
				{"id":"peer-tc","label":"Peer TC","url":"tailcat://connect/tc123?port=3789&token=`+querySecret+`#token=`+peerSecret+`","token":"`+peerSecret+`","priority":30},
				{"id":"peer-ts","label":"Peer TS","url":"tailscale://peer-ts.ts.net:3789#token=`+tsSecret+`","token":"`+tsSecret+`","priority":40}
			]
		},
		"bots":[{"id":"assistant","name":"Host B Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "host-b")

	// 1. Pre-existing peers with embedded #token= and ?token= MUST be scrubbed in GET /api/cluster/manifest.
	mBefore := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-local-b", "")
	if mBefore.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/manifest = %d: %s", mBefore.Code, mBefore.Body.String())
	}
	rawBefore := mBefore.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		if strings.Contains(rawBefore, secret) {
			t.Fatalf("GET /api/cluster/manifest leaked secret %q: %s", secret, rawBefore)
		}
	}
	var manifestBefore cluster.ClusterManifest
	if err := json.Unmarshal(mBefore.Body.Bytes(), &manifestBefore); err != nil {
		t.Fatal(err)
	}
	urlsByID := map[string]string{}
	for _, h := range manifestBefore.Hosts {
		urlsByID[h.HostID] = h.URL
	}
	if urlsByID["peer-tc"] != "tailcat://connect/tc123?port=3789" {
		t.Fatalf("expected sanitized tailcat URL preserving port, got %q", urlsByID["peer-tc"])
	}
	if urlsByID["peer-ts"] != "tailscale://peer-ts.ts.net:3789" {
		t.Fatalf("expected sanitized tailscale URL, got %q", urlsByID["peer-ts"])
	}

	// 2. Join Host A using an URL containing embedded ?token= and #token= (and explicit peerToken).
	joinURL := tsA.URL + "/?token=" + querySecret + "#token=" + peerSecret
	joinBody := `{
		"peerUrl":"` + joinURL + `",
		"peerToken":"` + peerSecret + `",
		"botResolutions":{"assistant":"keep_remote"}
	}`
	joinRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/join", "tok-local-b", joinBody)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("POST /api/cluster/join = %d: %s", joinRec.Code, joinRec.Body.String())
	}
	rawJoin := joinRec.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		if strings.Contains(rawJoin, secret) {
			t.Fatalf("POST /api/cluster/join response leaked secret %q: %s", secret, rawJoin)
		}
	}
	var joinResp struct {
		OK       bool                    `json:"ok"`
		Peer     config.SyncPeerConfig   `json:"peer"`
		Manifest cluster.ClusterManifest `json:"manifest"`
	}
	if err := json.Unmarshal(joinRec.Body.Bytes(), &joinResp); err != nil {
		t.Fatal(err)
	}
	if !joinResp.OK || joinResp.Peer.Token != "" || joinResp.Peer.URL != tsA.URL {
		t.Fatalf("expected redacted clean peer in join response, got %+v", joinResp.Peer)
	}

	// 3. Subsequent GET /api/cluster/manifest must also contain clean URLs and zero secrets.
	mAfter := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-local-b", "")
	if mAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/manifest after join = %d: %s", mAfter.Code, mAfter.Body.String())
	}
	rawAfter := mAfter.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		if strings.Contains(rawAfter, secret) {
			t.Fatalf("GET /api/cluster/manifest after join leaked secret %q: %s", secret, rawAfter)
		}
	}
}
