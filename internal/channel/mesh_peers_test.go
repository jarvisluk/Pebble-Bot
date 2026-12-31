package channel

import (
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestMeshPeersStatusReorderAndScheduleAPI(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{"priority":10,"peers":[{"id":"mac-mini","label":"Mac Mini","url":"http://127.0.0.1:19999","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux, selfHostID := srv.srv.Handler, h.HostID()
	pollCtx, pollCancel := context.WithCancel(context.Background())
	defer pollCancel()
	go func() {
		_, _ = h.Nodes().Poll(pollCtx, node.PollRequest{ID: "phone-1", Name: "iPhone", OS: "ios", PriorityTier: protocol.PeerPriorityClientOnly, Permissions: []string{node.PermFiles}}, time.Second)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if n, ok := h.Nodes().Get("phone-1"); ok && n.Connected {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host, r.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	rec := doReq(http.MethodGet, "/api/cluster/status", "")
	tbLazyF(t, rec.Code != http.StatusOK, "GET /api/cluster/status = %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var st struct {
		SelfHostID      string         `json:"selfHostId"`
		Peers           []meshPeerView `json:"peers"`
		DeviceOrder     []string       `json:"deviceOrder"`
		OnDemandDevices []string       `json:"onDemandDevices"`
	}
	tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode cluster status: %v")
	tbFailIf(t, st.SelfHostID != selfHostID || len(st.Peers) < 3, "expected >=3 flat peers including self, peer, client_only node, got %+v", st.Peers)
	if recOrder := doReq(http.MethodPost, "/api/mesh/devices/order", `{"deviceOrder":["mac-mini","local"],"onDemandDevices":[]}`); recOrder.Code != http.StatusOK {
		t.Fatalf("POST /api/mesh/devices/order = %d %s", recOrder.Code, recOrder.Body.String())
	}
	rec2 := doReq(http.MethodGet, "/api/cluster/status", "")
	tbFailIf(t, rec2.Code != http.StatusOK, "GET /api/cluster/status #2 = %d", rec2.Code)
	_ = json.Unmarshal(rec2.Body.Bytes(), &st)
	tbLazyF(t, !slices.Equal(st.DeviceOrder, []string{"mac-mini", selfHostID}), "expected reordered deviceOrder [mac-mini %s], got %v", func() []any { return []any{selfHostID, st.DeviceOrder} })
	tbFailIf(t, st.Peers[0].ID != "mac-mini" || st.Peers[0].ScheduleRank != 1 || st.Peers[1].ID != selfHostID || st.Peers[1].ScheduleRank != 2, "unexpected ranked peers after reorder: %+v", st.Peers)
	if recClient := doReq(http.MethodPost, "/api/mesh/devices/phone-1/schedule", `{"mode":"auto"}`); recClient.Code != http.StatusBadRequest {
		t.Fatalf("expected client_only schedule change rejected with 400, got %d %s", recClient.Code, recClient.Body.String())
	}
	if recOnDemand := doReq(http.MethodPost, "/api/mesh/devices/mac-mini/schedule", `{"mode":"on_demand"}`); recOnDemand.Code != http.StatusOK {
		t.Fatalf("POST schedule on_demand = %d %s", recOnDemand.Code, recOnDemand.Body.String())
	}
	rec3 := doReq(http.MethodGet, "/api/cluster/status", "")
	_ = json.Unmarshal(rec3.Body.Bytes(), &st)
	tbLazyF(t, !slices.Equal(st.OnDemandDevices, []string{"mac-mini"}), "expected mac-mini in onDemandDevices, got %v", func() []any { return []any{st.OnDemandDevices} })
}
func TestDesktopSharingSettingsAndRemotePeerPermissionsProxy(t *testing.T) {
	t.Parallel()
	peerSrv, peerHub := newTestServer(
		t,
		`{
		"http":{"apiToken":"peer-tok"},
		"desktop":{"allowPeerView":true,"allowPeerControl":true},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	peerHTTP := httptest.NewServer(peerSrv.srv.Handler)
	defer peerHTTP.Close()
	peerHostID := peerHub.HostID()
	localSrv, _ := newTestServer(
		t,
		`{
		"http":{"apiToken":"local-tok"},
		"sync":{"priority":10,"peers":[{"id":"`+peerHostID+`","label":"Remote Peer","url":"`+peerHTTP.URL+`","token":"peer-tok","priority":20}]},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	doLocal := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:3789"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer local-tok")
		rr := httptest.NewRecorder()
		localSrv.srv.Handler.ServeHTTP(rr, r)
		return rr
	}
	recDisableView := doLocal(http.MethodPut, "/api/settings", `{"desktop":{"allowPeerView":false}}`)
	tbLazyF(t, recDisableView.Code != http.StatusOK, "PUT /api/settings = %d %s", func() []any { return []any{recDisableView.Code, recDisableView.Body.String()} })
	var setResp struct {
		Desktop struct {
			AllowPeerView    bool `json:"allowPeerView"`
			AllowPeerControl bool `json:"allowPeerControl"`
		} `json:"desktop"`
	}
	tbMustf(t, json.Unmarshal(recDisableView.Body.Bytes(), &setResp), "decode settings: %v")
	tbFailIf(t, setResp.Desktop.AllowPeerView || setResp.Desktop.AllowPeerControl, "expected disabling allowPeerView to force allowPeerControl=false, got %+v", setResp.Desktop)
	recEnableControl := doLocal(http.MethodPut, "/api/settings", `{"desktop":{"allowPeerControl":true}}`)
	tbLazyF(t, recEnableControl.Code != http.StatusOK, "PUT /api/settings enable control = %d %s", func() []any { return []any{recEnableControl.Code, recEnableControl.Body.String()} })
	_ = json.Unmarshal(recEnableControl.Body.Bytes(), &setResp)
	tbFailIf(t, !setResp.Desktop.AllowPeerView || !setResp.Desktop.AllowPeerControl, "expected enabling allowPeerControl to also enable allowPeerView, got %+v", setResp.Desktop)
	recTargets := doLocal(http.MethodGet, "/api/desktop/targets", "")
	tbLazyF(t, recTargets.Code != http.StatusOK, "GET /api/desktop/targets = %d %s", func() []any { return []any{recTargets.Code, recTargets.Body.String()} })
	tbLazyF(t, bytes.Contains(recTargets.Body.Bytes(), []byte("Host Desktop")), "unexpected legacy 'Host Desktop' label in /api/desktop/targets: %s", func() []any { return []any{recTargets.Body.String()} })
	recPerm := doLocal(http.MethodGet, "/api/desktop/permissions?target=host:"+peerHostID, "")
	tbLazyF(t, recPerm.Code != http.StatusOK, "GET /api/desktop/permissions remote peer = %d %s", func() []any { return []any{recPerm.Code, recPerm.Body.String()} })
	var permResp struct {
		Target string `json:"target"`
		Items  []any  `json:"items"`
	}
	tbMustf(t, json.Unmarshal(recPerm.Body.Bytes(), &permResp), "decode permResp: %v")
	tbFailIf(t, permResp.Target != "host:"+peerHostID, "expected target host:%s, got %q", peerHostID, permResp.Target)
	tbMustf(t, tbDrop1(peerHub.SetDesktopSharing(boolPtr(false), nil)), "peer SetDesktopSharing: %v")
	if recPermDenied := doLocal(http.MethodGet, "/api/desktop/permissions?target=host:"+peerHostID, ""); recPermDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 peer_view_disabled when peer disabled viewing, got %d %s", recPermDenied.Code, recPermDenied.Body.String())
	}
	reqRemoteClient := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
	reqRemoteClient.Host, reqRemoteClient.RemoteAddr = "127.0.0.1:3789", "198.51.100.10:50000"
	reqRemoteClient.Header.Set("Authorization", "Bearer local-tok")
	reqRemoteClient.Header.Set("X-Pebble-Client", "apple")
	reqRemoteClient.Header.Set(headerClientPlatform, "macos")
	reqRemoteClient.Header.Set(headerClientHostID, peerHostID)
	recRemoteClient := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(recRemoteClient, reqRemoteClient)
	tbLazyF(t, recRemoteClient.Code != http.StatusOK, "GET /api/cluster/status remote client = %d %s", func() []any { return []any{recRemoteClient.Code, recRemoteClient.Body.String()} })
	var remoteStatus struct {
		Peers []meshPeerView `json:"peers"`
	}
	tbMustf(t, json.Unmarshal(recRemoteClient.Body.Bytes(), &remoteStatus), "decode remoteStatus: %v")
	for _, p := range remoteStatus.Peers {
		tbFailIf(t, p.IsClientDevice == nil, "peer %s missing explicit isClientDevice", p.ID)
		tbFailIf(t, p.IsSelf && *p.IsClientDevice, "remote client must not see server self peer %s marked as isClientDevice=true", p.ID)
		tbFailIf(t, p.ID == peerHostID && !*p.IsClientDevice, "remote client's own peer %s must be marked isClientDevice=true", p.ID)
	}
	reqMobileClient := httptest.NewRequest(http.MethodGet, "/api/cluster/status", nil)
	reqMobileClient.Host, reqMobileClient.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50001"
	reqMobileClient.Header.Set("Authorization", "Bearer local-tok")
	reqMobileClient.Header.Set("X-Pebble-Client", "ios")
	reqMobileClient.Header.Set(headerClientPlatform, "ios")
	recMobileClient := httptest.NewRecorder()
	localSrv.srv.Handler.ServeHTTP(recMobileClient, reqMobileClient)
	var mobileStatus struct {
		Peers []meshPeerView `json:"peers"`
	}
	tbMustf(t, json.Unmarshal(recMobileClient.Body.Bytes(), &mobileStatus), "decode mobileStatus: %v")
	for _, p := range mobileStatus.Peers {
		tbFailIf(t, p.IsClientDevice == nil || *p.IsClientDevice, "mobile client must see isClientDevice=false for desktop peer %s, got %v", p.ID, p.IsClientDevice)
	}
}
func TestMeshPeersOfflineStabilityVisibilityAndRemove(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(
		t,
		`{
		"http":{"apiToken":"tok"},
		"sync":{
			"priority":20,
			"peers":[
				{"id":"predator","label":"Predator","url":"http://127.0.0.1:19991","priority":10},
				{"id":"nas-box","label":"NAS","url":"http://127.0.0.1:19992","priority":30}
			]
		},
		"bots":[{"id":"ops","name":"Ops"}]
	}`,
	)
	mux, selfHostID := srv.srv.Handler, h.HostID()
	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Host, r.RemoteAddr = "127.0.0.1:3789", "127.0.0.1:50000"
		r.Header.Set("Origin", "http://127.0.0.1:3789")
		r.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, r)
		return rr
	}
	type statusPayload struct {
		Peers           []meshPeerView `json:"peers"`
		DeviceOrder     []string       `json:"deviceOrder"`
		OnDemandDevices []string       `json:"onDemandDevices"`
	}
	fetchStatus := func() statusPayload {
		rec := doReq(http.MethodGet, "/api/cluster/status", "")
		tbLazyF(t, rec.Code != http.StatusOK, "GET /api/cluster/status = %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
		var st statusPayload
		tbMustf(t, json.Unmarshal(rec.Body.Bytes(), &st), "decode status: %v")
		return st
	}

	// 1. Cold-start before deviceOrder is saved: offline predator (sync.priority=10) still ranks before online self (sync.priority=20).
	st0 := fetchStatus()
	tbFailIf(t, len(st0.Peers) < 3 || st0.Peers[0].ID != "predator" || st0.Peers[0].Online || st0.Peers[1].ID != selfHostID || !st0.Peers[1].Online || st0.Peers[2].ID != "nas-box" || st0.Peers[2].Online, "expected cold-start order [predator(offline), %s(online), nas-box(offline)], got %+v", selfHostID, st0.Peers)

	// 2. Persist explicit order including an offline-only scheduled node ("ghost-node") and two on_demand devices (offline before online).
	onDemand := []string{"offline-od", "nas-box"}
	tbMustf(t, tbDrop1(h.SetMeshDeviceSchedule([]string{"ghost-node", "predator", selfHostID}, &onDemand)), "SetMeshDeviceSchedule: %v")
	st1 := fetchStatus()
	autoIDs := make([]string, 0, 3)
	onDemandIDs := make([]string, 0, 2)
	byID := make(map[string]meshPeerView, len(st1.Peers))
	for _, p := range st1.Peers {
		byID[p.ID] = p
		switch p.ScheduleMode {
		case "auto":
			autoIDs = append(autoIDs, p.ID)
		case protocol.PeerPriorityOnDemand:
			onDemandIDs = append(onDemandIDs, p.ID)
		}
	}
	tbFailIf(t, !slices.Equal(autoIDs, []string{"ghost-node", "predator", selfHostID}), "expected offline scheduled device ghost-node visible at rank #1, got auto=%v", autoIDs)
	tbFailIf(t, byID["ghost-node"].Online || !byID["ghost-node"].CanRemove || byID["ghost-node"].ScheduleRank != 1, "unexpected offline scheduled peer view: %+v", byID["ghost-node"])
	tbFailIf(t, !slices.Equal(onDemandIDs, []string{"offline-od", "nas-box"}), "expected on_demand order preserved regardless of online state, got %v", onDemandIDs)

	// 3. Reordering with a partial payload omitting offline devices preserves them instead of dropping them.
	recPartial := doReq(http.MethodPost, "/api/mesh/devices/order", `{"deviceOrder":["`+selfHostID+`","predator"],"onDemandDevices":["nas-box"]}`)
	tbLazyF(t, recPartial.Code != http.StatusOK, "POST /api/mesh/devices/order partial = %d %s", func() []any { return []any{recPartial.Code, recPartial.Body.String()} })
	st2 := fetchStatus()
	tbFailIf(t, !slices.Equal(st2.DeviceOrder, []string{selfHostID, "predator", "ghost-node"}), "expected omitted offline ghost-node preserved in deviceOrder, got %v", st2.DeviceOrder)
	tbFailIf(t, !slices.Equal(st2.OnDemandDevices, []string{"nas-box", "offline-od"}), "expected omitted offline-od preserved in onDemandDevices, got %v", st2.OnDemandDevices)

	// 4. Explicitly removing a host prunes it from deviceOrder so it does not linger as an offline ghost.
	srv.SetOwnerAuthVerifier(func(context.Context, string) error { return nil })
	recRemove := doReq(http.MethodPost, "/api/cluster/hosts/remove", `{"hostId":"ghost-node"}`)
	tbLazyF(t, recRemove.Code != http.StatusOK, "POST /api/cluster/hosts/remove = %d %s", func() []any { return []any{recRemove.Code, recRemove.Body.String()} })
	st3 := fetchStatus()
	tbFailIf(t, slices.Contains(st3.DeviceOrder, "ghost-node"), "removed host must be pruned from deviceOrder, got %v", st3.DeviceOrder)
	for _, p := range st3.Peers {
		tbFailIf(t, p.ID == "ghost-node", "removed host must not linger in peers list: %+v", st3.Peers)
	}
}
func boolPtr(v bool) *bool { return &v }
