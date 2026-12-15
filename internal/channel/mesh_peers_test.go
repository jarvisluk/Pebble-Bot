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
		r.Host = "127.0.0.1:3789"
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
func boolPtr(v bool) *bool { return &v }
