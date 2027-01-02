package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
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
)

func doAdminJSON(t *testing.T, handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Host, req.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
	req.Header.Set("Origin", "http://127.0.0.1:3789")
	tbIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
	tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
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
func TestNextAutoSyncDelayExponentialBackoff(t *testing.T) {
	t.Parallel()
	cases := []struct {
		base     time.Duration
		failures int
		want     time.Duration
	}{
		{60 * time.Second, 0, 60 * time.Second},
		{60 * time.Second, 1, 120 * time.Second},
		{60 * time.Second, 2, 240 * time.Second},
		{60 * time.Second, 3, 480 * time.Second},
		{60 * time.Second, 4, 10 * time.Minute},
		{60 * time.Second, 10, 10 * time.Minute},
		{15 * time.Minute, 2, 15 * time.Minute},
		{0, 1, 120 * time.Second},
	}
	for _, tc := range cases {
		if got := nextAutoSyncDelay(tc.base, tc.failures); got != tc.want {
			t.Fatalf("nextAutoSyncDelay(%v, %d) = %v, want %v", tc.base, tc.failures, got, tc.want)
		}
	}
}
func TestBackgroundAutoSyncLoopRunsRespectsDisabledAndShutdown(t *testing.T) {
	t.Parallel()
	srvA, hubA := newTestServer(t, `{
		"http":{"apiToken":"peer-tok"},
		"bots":[{"id":"assistant","name":"Host A Assistant"}]
	}`)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")
	sessA, err := hubA.Store().EnsureActiveSession("assistant", "claude", "sonnet")
	tbMust(t, err)
	tbMust(t, tbDrop1(hubA.Store().AppendMessage(state.ChatMessage{ID: "auto_msg_1", SessionID: sessA.ID, BotID: "assistant", Turn: 1, Role: "user", From: "web", Text: "synced via background loop", OriginHost: "host-a", CreatedAt: "2026-12-12T10:00:00Z"})))
	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)
	srvDisabled, hubDisabled := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok-b"},
		"sync":{"autoSync":false,"intervalSec":10,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"peer-tok","priority":10}]},
		"bots":[{"id":"assistant","name":"Disabled Assistant"}]
	}`,
	)
	t.Cleanup(func() { _ = srvDisabled.Shutdown(context.Background()) })
	srvDisabled.autoSyncIntervalOverride = 20 * time.Millisecond
	if started := srvDisabled.ensureAutoSyncLoop(); started {
		t.Fatal("expected ensureAutoSyncLoop() == false when autoSync is false")
	}
	time.Sleep(60 * time.Millisecond)
	msgsDisabled, err := hubDisabled.Store().ListMessages("assistant", 10)
	tbFailIf(t, err != nil || len(msgsDisabled) != 0, "expected 0 synced messages when autoSync=false, got %d (err=%v)", len(msgsDisabled), err)
	srvEnabled, hubEnabled := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok-c"},
		"sync":{"autoSync":true,"intervalSec":15,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"peer-tok","priority":10}]},
		"bots":[{"id":"assistant","name":"Enabled Assistant"}]
	}`,
	)
	_ = hubEnabled.Store().SetMeta("sync_host_id", "host-c")
	srvEnabled.autoSyncIntervalOverride = 25 * time.Millisecond
	if started := srvEnabled.ensureAutoSyncLoop(); !started {
		t.Fatal("expected ensureAutoSyncLoop() == true when autoSync=true and peer configured")
	}
	deadline, synced := time.Now().Add(3*time.Second), false
	for time.Now().Before(deadline) {
		if msgs, _ := hubEnabled.Store().ListMessages("assistant", 10); len(msgs) == 1 && msgs[0].ID == "auto_msg_1" {
			synced = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tbFailNowIf(t, !synced, "background auto-sync loop did not pull auto_msg_1 within deadline")
	shCtx, shCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shCancel()
	tbMustf(t, srvEnabled.Shutdown(shCtx), "Shutdown failed: %v")
	srvEnabled.autoSyncMu.Lock()
	stillRunning := srvEnabled.autoSyncRunning
	srvEnabled.autoSyncMu.Unlock()
	tbFailNowIf(t, stillRunning, "expected auto-sync goroutine to stop cleanly on Shutdown")
	srvOffline, _ := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok-d"},
		"sync":{"autoSync":true,"peers":[{"id":"offline-host","url":"http://127.0.0.1:1","priority":10}]},
		"bots":[{"id":"assistant","name":"Offline Test"}]
	}`,
	)
	t.Cleanup(func() { _ = srvOffline.Shutdown(context.Background()) })
	tbGotEq(t, srvOffline.runAutoSyncCycle(context.Background()), 0, "expected 0 synced peers when peer is offline, got %d")
}
func TestClusterManifestIdentityJoinPreviewAndBidirectionalJoin(t *testing.T) {
	t.Parallel()
	srvA, hubA := newTestServer(
		t,
		`{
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
	}`,
	)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "mac-mini")
	tbMustf(t, tbDrop1(hubA.SendOutboundMessage("assistant", "Hello from Mac mini", nil)), "hubA.SendOutboundMessage: %v")
	msgsA0, err := hubA.Store().ListMessages("assistant", 10)
	tbFailIf(t, err != nil || len(msgsA0) != 1 || msgsA0[0].OriginHost != "mac-mini", "expected Hub.appendMessage to populate OriginHost=mac-mini, got %+v err=%v", msgsA0, err)
	mRecA := doAdminJSON(t, srvA.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-a", "")
	tbLazyF(t, mRecA.Code != http.StatusOK, "GET /api/cluster/manifest = %d: %s", func() []any { return []any{mRecA.Code, mRecA.Body.String()} })
	var manifestA cluster.ClusterManifest
	tbMust(t, json.Unmarshal(mRecA.Body.Bytes(), &manifestA))
	tbFailIf(t, manifestA.ClusterID == "" || manifestA.Epoch != 1 || manifestA.Signature == "" || len(manifestA.Hosts) != 1, "unexpected Host A manifest: %+v", manifestA)
	tbMustf(t, manifestA.VerifyRootSignature(""), "Host A manifest signature invalid: %v")
	idPathA := filepath.Join(filepath.Dir(hubA.Config().StateFile), "cluster-identity.json")
	if _, err := os.Stat(idPathA); err != nil {
		t.Fatalf("expected persisted cluster-identity.json at %s: %v", idPathA, err)
	}
	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)
	srvB, hubB := newTestServer(
		t,
		`{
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
	}`,
	)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "macbook")
	tbMustf(t, tbDrop1(hubB.SendOutboundMessage("assistant", "Local MacBook note", nil)), "hubB.SendOutboundMessage: %v")
	prevBody := `{"peerUrl":"` + tsA.URL + `","peerToken":"tok-a"}`
	prevRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/join/preview", "tok-b", prevBody)
	tbLazyF(t, prevRec.Code != http.StatusOK, "POST /api/cluster/join/preview = %d: %s", func() []any { return []any{prevRec.Code, prevRec.Body.String()} })
	var prevResp struct {
		OK             bool                     `json:"ok"`
		DryRun         bool                     `json:"dryRun"`
		RemoteHostID   string                   `json:"remoteHostId"`
		Plan           syncer.JoinMergePlan     `json:"plan"`
		RemoteManifest *cluster.ClusterManifest `json:"remoteManifest"`
	}
	tbMust(t, json.Unmarshal(prevRec.Body.Bytes(), &prevResp))
	tbFailIf(t, !prevResp.DryRun || !prevResp.Plan.Summary.RequiresResolution || prevResp.RemoteManifest == nil, "unexpected join preview response: %+v", prevResp)
	tbFailIf(t, prevResp.Plan.Summary.BotsCollision != 1 || prevResp.Plan.Summary.ProjectsIDCollisionDiffRepo != 1 || prevResp.Plan.Summary.ProjectsSameRepoDiffID != 1, "unexpected join preview summary: %+v", prevResp.Plan.Summary)
	tbLazyF(t, len(srvB.configuredPeerHosts()) != 0 || len(hubB.Bots()) != 2, "join preview mutated local state: peers=%d bots=%d", func() []any { return []any{len(srvB.configuredPeerHosts()), len(hubB.Bots())} })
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
	tbLazyF(t, joinRec.Code != http.StatusOK, "POST /api/cluster/join = %d: %s", func() []any { return []any{joinRec.Code, joinRec.Body.String()} })
	var joinResp struct {
		OK       bool                    `json:"ok"`
		Peer     config.SyncPeerConfig   `json:"peer"`
		Pull     syncer.SyncSummary      `json:"pull"`
		Push     syncer.SyncSummary      `json:"push"`
		Manifest cluster.ClusterManifest `json:"manifest"`
	}
	tbMust(t, json.Unmarshal(joinRec.Body.Bytes(), &joinResp))
	tbFailIf(t, !joinResp.OK || joinResp.Peer.ID != "mac-mini", "unexpected join response: %+v", joinResp)
	tbFailIf(t, joinResp.Peer.Token != "", "expected redacted peer token in join response, got %q", joinResp.Peer.Token)
	tbLazyF(t, strings.Contains(joinRec.Body.String(), "tok-a"), "join response leaked plaintext peer token: %s", func() []any { return []any{joinRec.Body.String()} })
	mBRec := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-b", "")
	tbLazyF(t, mBRec.Code != http.StatusOK, "GET /api/cluster/manifest on B = %d: %s", func() []any { return []any{mBRec.Code, mBRec.Body.String()} })
	tbLazyF(t, strings.Contains(mBRec.Body.String(), "tok-a"), "cluster manifest leaked plaintext peer token: %s", func() []any { return []any{mBRec.Body.String()} })
	tbMustf(t, joinResp.Manifest.VerifyRootSignature(""), "joined manifest signature invalid: %v")
	tbFailIf(t, joinResp.Manifest.ClusterID != manifestA.ClusterID || len(joinResp.Manifest.Hosts) != 2, "expected joined manifest to adopt clusterId %q with 2 hosts, got %+v", manifestA.ClusterID, joinResp.Manifest)
	bBots := map[string]config.BotConfig{}
	for _, b := range hubB.Bots() {
		bBots[b.ID] = b
	}
	tbFailIf(t, len(bBots) != 4 || bBots["assistant"].Name != "Mini Assistant" || bBots["assistant-book"].Name != "Book Assistant" || bBots["coder"].ID != "coder" || bBots["writer"].ID != "writer", "unexpected Host B bots after join: %+v", bBots)
	msgsBook, _ := hubB.Store().ListMessages("assistant-book", 10)
	tbFailIf(t, len(msgsBook) != 1 || msgsBook[0].Text != "Local MacBook note", "expected renamed local bot history preserved on assistant-book, got %+v", msgsBook)
	msgsMiniOnB, _ := hubB.Store().ListMessages("assistant", 10)
	tbFailIf(t, len(msgsMiniOnB) != 1 || msgsMiniOnB[0].Text != "Hello from Mac mini", "expected remote assistant history pulled to Host B, got %+v", msgsMiniOnB)
	bProjs := map[string]string{}
	for _, p := range hubB.ConfigSnapshotForJoin().Projects {
		bProjs[p.ID] = p.RootCommit
	}
	tbFailIf(t, len(bProjs) != 3 || bProjs["app"] != "1111111111111111111111111111111111111111" || bProjs["app-book"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || bProjs["shared-lib"] != "2222222222222222222222222222222222222222", "unexpected Host B projects after join: %+v", bProjs)
	aBots := map[string]bool{}
	for _, b := range hubA.Bots() {
		aBots[b.ID] = true
	}
	tbFailIf(t, !aBots["assistant-book"] || !aBots["writer"] || !aBots["assistant"] || !aBots["coder"], "bidirectional join push did not propagate local bots to Host A: %+v", aBots)
	if msgsBookOnA, _ := hubA.Store().ListMessages("assistant-book", 10); len(msgsBookOnA) != 1 || msgsBookOnA[0].Text != "Local MacBook note" {
		t.Fatalf("bidirectional join push did not propagate assistant-book messages to Host A: %+v", msgsBookOnA)
	}
	srvB.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	if rmRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/hosts/remove", "tok-b", `{"hostId":"mac-mini"}`); rmRec.Code != http.StatusOK {
		t.Fatalf("remove host = %d: %s", rmRec.Code, rmRec.Body.String())
	}
	m2Rec := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-b", "")
	var manifestB2 cluster.ClusterManifest
	tbMust(t, json.Unmarshal(m2Rec.Body.Bytes(), &manifestB2))
	tbMustf(t, cluster.VerifyManifestUpdate(joinResp.Manifest, manifestB2), "expected valid hash-chained manifest update after host removal: %v")
	tbFailIf(t, !manifestB2.IsHostRevoked("mac-mini"), "expected removed host mac-mini in RevokedHostIDs: %+v", manifestB2)
}
func TestSyncNowDirectionsAndDeletionTombstonesNoResurrection(t *testing.T) {
	t.Parallel()
	srvA, hubA := newTestServer(
		t,
		`{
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
	}`,
	)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")
	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)
	srvB, hubB := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok-b"},
		"sync":{"autoSync":false,"peers":[{"id":"host-a","label":"Host A","url":"`+tsA.URL+`","token":"tok-a","priority":10}]},
		"bots":[{"id":"assistant","name":"Assistant"}]
	}`,
	)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "host-b")
	if badDir := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"sideways"}`); badDir.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid direction, got %d: %s", badDir.Code, badDir.Body.String())
	}
	pullRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", ``)
	tbLazyF(t, pullRec.Code != http.StatusOK, "POST /api/sync/now (default) = %d: %s", func() []any { return []any{pullRec.Code, pullRec.Body.String()} })
	tbLazyF(t, !strings.Contains(pullRec.Body.String(), `"direction":"pull"`), "expected default direction=pull, got %s", func() []any { return []any{pullRec.Body.String()} })
	if _, ok := hubB.GetBot("temp-bot"); !ok {
		t.Fatal("expected temp-bot synced to Host B")
	}
	time.Sleep(5 * time.Millisecond)
	if delBotRec := doAdminJSON(t, srvA.srv.Handler, http.MethodDelete, "/api/bots/temp-bot", "tok-a", ""); delBotRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/temp-bot = %d: %s", delBotRec.Code, delBotRec.Body.String())
	}
	if delSchedRec := doAdminJSON(t, srvA.srv.Handler, http.MethodDelete, "/api/bots/assistant/routines/hourly", "tok-a", ""); delSchedRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/bots/assistant/routines/hourly = %d: %s", delSchedRec.Code, delSchedRec.Body.String())
	}
	bothRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"both"}`)
	tbLazyF(t, bothRec.Code != http.StatusOK, "POST /api/sync/now both = %d: %s", func() []any { return []any{bothRec.Code, bothRec.Body.String()} })
	var bothResp struct {
		OK          bool                 `json:"ok"`
		Direction   string               `json:"direction"`
		SyncedPeers int                  `json:"syncedPeers"`
		Summaries   []syncer.SyncSummary `json:"summaries"`
	}
	tbMust(t, json.Unmarshal(bothRec.Body.Bytes(), &bothResp))
	tbFailIf(t, bothResp.Direction != "both" || bothResp.SyncedPeers != 1 || len(bothResp.Summaries) != 2, "expected direction=both with pull+push summaries, got %+v", bothResp)
	if _, ok := hubB.GetBot("temp-bot"); ok {
		t.Fatal("expected temp-bot deleted on Host B via tombstone")
	}
	if _, ok := hubA.GetBot("temp-bot"); ok {
		t.Fatal("temp-bot resurrected on Host A after bidirectional sync!")
	}
	if asstB, _ := hubB.GetBot("assistant"); len(asstB.Schedules) != 1 || asstB.Schedules[0].EffectiveID() != "daily" {
		t.Fatalf("expected only daily schedule on Host B after tombstone sync, got %+v", asstB.Schedules)
	}
	if asstA, _ := hubA.GetBot("assistant"); len(asstA.Schedules) != 1 || asstA.Schedules[0].EffectiveID() != "daily" {
		t.Fatalf("hourly schedule resurrected on Host A after bidirectional sync: %+v", asstA.Schedules)
	}
	tbMust(t, tbDrop1(hubB.SendOutboundMessage("assistant", "pushed only message", nil)))
	if pushRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/sync/now", "tok-b", `{"direction":"push"}`); pushRec.Code != http.StatusOK || !strings.Contains(pushRec.Body.String(), `"direction":"push"`) {
		t.Fatalf("POST /api/sync/now push = %d: %s", pushRec.Code, pushRec.Body.String())
	}
	msgsA, _ := hubA.Store().ListMessages("assistant", 10)
	foundPushed := false
	for _, m := range msgsA {
		tbIf(m.Text == "pushed only message" && m.OriginHost == "host-b", func() { foundPushed = true })
	}
	tbFailIf(t, !foundPushed, "expected pushed message with OriginHost=host-b on Host A, got %+v", msgsA)
}
func TestClusterJoinAndManifestRedactPeerTokens(t *testing.T) {
	t.Parallel()
	const peerSecret, querySecret, tsSecret = "super-secret-peer-tok-991", "query-secret-tok-882", "tailscale-secret-tok-773"
	srvA, hubA := newTestServer(
		t,
		`{
		"http":{"apiToken":"`+peerSecret+`"},
		"sync":{"priority":10},
		"bots":[{"id":"assistant","name":"Host A Assistant"}]
	}`,
	)
	t.Cleanup(func() { _ = srvA.Shutdown(context.Background()) })
	_ = hubA.Store().SetMeta("sync_host_id", "host-a")
	tsA := httptest.NewServer(srvA.srv.Handler)
	t.Cleanup(tsA.Close)
	srvB, hubB := newTestServer(
		t,
		`{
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
	}`,
	)
	t.Cleanup(func() { _ = srvB.Shutdown(context.Background()) })
	_ = hubB.Store().SetMeta("sync_host_id", "host-b")
	mBefore := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-local-b", "")
	tbLazyF(t, mBefore.Code != http.StatusOK, "GET /api/cluster/manifest = %d: %s", func() []any { return []any{mBefore.Code, mBefore.Body.String()} })
	rawBefore := mBefore.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		tbFailIf(t, strings.Contains(rawBefore, secret), "GET /api/cluster/manifest leaked secret %q: %s", secret, rawBefore)
	}
	var manifestBefore cluster.ClusterManifest
	tbMust(t, json.Unmarshal(mBefore.Body.Bytes(), &manifestBefore))
	urlsByID := map[string]string{}
	for _, h := range manifestBefore.Hosts {
		urlsByID[h.HostID] = h.URL
	}
	tbFailIf(t, urlsByID["peer-tc"] != "tailcat://connect/tc123?port=3789", "expected sanitized tailcat URL preserving port, got %q", urlsByID["peer-tc"])
	tbFailIf(t, urlsByID["peer-ts"] != "tailscale://peer-ts.ts.net:3789", "expected sanitized tailscale URL, got %q", urlsByID["peer-ts"])
	joinURL := tsA.URL + "/?token=" + querySecret + "#token=" + peerSecret
	joinBody := `{
		"peerUrl":"` + joinURL + `",
		"peerToken":"` + peerSecret + `",
		"botResolutions":{"assistant":"keep_remote"}
	}`
	joinRec := doAdminJSON(t, srvB.srv.Handler, http.MethodPost, "/api/cluster/join", "tok-local-b", joinBody)
	tbLazyF(t, joinRec.Code != http.StatusOK, "POST /api/cluster/join = %d: %s", func() []any { return []any{joinRec.Code, joinRec.Body.String()} })
	rawJoin := joinRec.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		tbFailIf(t, strings.Contains(rawJoin, secret), "POST /api/cluster/join response leaked secret %q: %s", secret, rawJoin)
	}
	var joinResp struct {
		OK       bool                    `json:"ok"`
		Peer     config.SyncPeerConfig   `json:"peer"`
		Manifest cluster.ClusterManifest `json:"manifest"`
	}
	tbMust(t, json.Unmarshal(joinRec.Body.Bytes(), &joinResp))
	tbFailIf(t, !joinResp.OK || joinResp.Peer.Token != "" || joinResp.Peer.URL != tsA.URL, "expected redacted clean peer in join response, got %+v", joinResp.Peer)
	mAfter := doAdminJSON(t, srvB.srv.Handler, http.MethodGet, "/api/cluster/manifest", "tok-local-b", "")
	tbLazyF(t, mAfter.Code != http.StatusOK, "GET /api/cluster/manifest after join = %d: %s", func() []any { return []any{mAfter.Code, mAfter.Body.String()} })
	rawAfter := mAfter.Body.String()
	for _, secret := range []string{peerSecret, querySecret, tsSecret} {
		tbFailIf(t, strings.Contains(rawAfter, secret), "GET /api/cluster/manifest after join leaked secret %q: %s", secret, rawAfter)
	}
}

func BenchmarkSyncFilePutPostApplyVC_Before(b *testing.B) {
	rawVC := `{"host-a":12,"host-b":7,"host-c":3}`
	recVCJSON := rawVC
	var sink syncer.VectorClock
	b.ReportAllocs()
	for b.Loop() {
		sink = syncer.ParseVectorClock(recVCJSON)
	}
	_ = sink
}

func BenchmarkSyncFilePutPostApplyVC_After(b *testing.B) {
	rawVC := `{"host-a":12,"host-b":7,"host-c":3}`
	entryVC := syncer.ParseVectorClock(rawVC)
	recVCJSON := rawVC
	var sink syncer.VectorClock
	b.ReportAllocs()
	for b.Loop() {
		if rawVC != "" && recVCJSON == rawVC {
			sink = entryVC
		} else if recVCJSON != "" && recVCJSON != "{}" {
			sink = syncer.ParseVectorClock(recVCJSON)
		} else {
			sink = nil
		}
	}
	_ = sink
}
