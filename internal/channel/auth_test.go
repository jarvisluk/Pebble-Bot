package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestScopedTokenAllowsCoordinatorBotManageRoutes(t *testing.T) {
	t.Parallel()
	coord := authPrincipal{Kind: principalScoped, BotID: "worker"}
	primary := authPrincipal{Kind: principalScoped, BotID: "assistant", CanManageBots: true, IsChief: true}
	subTask := authPrincipal{Kind: principalScoped, BotID: "worker", TaskID: "tsk_1"}
	subTaskPrimary := authPrincipal{Kind: principalScoped, BotID: "assistant", TaskID: "tsk_1", CanManageBots: true, IsChief: true}
	cuPrimary := authPrincipal{Kind: principalScoped, BotID: "assistant", Role: "computer_use", IsChief: true}
	watchProbe := authPrincipal{Kind: principalScoped, BotID: "worker", Role: "watch_probe"}

	cases := []struct {
		name        string
		p           authPrincipal
		method      string
		path        string
		wantAllowed bool
		wantReason  string
	}{
		{name: "coord_get_trash", p: coord, method: http.MethodGet, path: "/api/bots/trash", wantAllowed: true},
		{name: "coord_delete_bot", p: coord, method: http.MethodDelete, path: "/api/bots/forge", wantAllowed: true},
		{name: "coord_restore_bot", p: coord, method: http.MethodPost, path: "/api/bots/trash/forge/restore", wantAllowed: true},
		{name: "coord_patch_bot", p: coord, method: http.MethodPatch, path: "/api/bots/forge", wantAllowed: true},
		{name: "coord_validate_bot", p: coord, method: http.MethodPost, path: "/api/bots/forge/validate", wantAllowed: true},
		{name: "coord_create_bot_stays_gated", p: coord, method: http.MethodPost, path: "/api/bots", wantAllowed: false, wantReason: "Chief"},
		{name: "coord_purge_trash_denied", p: coord, method: http.MethodDelete, path: "/api/bots/trash/forge", wantAllowed: false, wantReason: "Chief"},
		{name: "coord_get_settings_allowed", p: coord, method: http.MethodGet, path: "/api/settings", wantAllowed: true},
		{name: "coord_put_settings_allowed", p: coord, method: http.MethodPut, path: "/api/settings", wantAllowed: true},
		{name: "coord_patch_settings_allowed", p: coord, method: http.MethodPatch, path: "/api/settings", wantAllowed: true},
		{name: "primary_get_settings", p: primary, method: http.MethodGet, path: "/api/settings", wantAllowed: true},
		{name: "primary_put_settings", p: primary, method: http.MethodPut, path: "/api/settings", wantAllowed: true},
		{name: "primary_patch_settings", p: primary, method: http.MethodPatch, path: "/api/settings", wantAllowed: true},
		{name: "primary_create_bot", p: primary, method: http.MethodPost, path: "/api/bots", wantAllowed: true},
		{name: "primary_get_trash", p: primary, method: http.MethodGet, path: "/api/bots/trash", wantAllowed: true},
		{name: "primary_delete_bot", p: primary, method: http.MethodDelete, path: "/api/bots/forge", wantAllowed: true},
		{name: "primary_restore_bot", p: primary, method: http.MethodPost, path: "/api/bots/trash/forge/restore", wantAllowed: true},
		{name: "primary_purge_trash", p: primary, method: http.MethodDelete, path: "/api/bots/trash/forge", wantAllowed: true},
		{name: "subtask_get_trash_denied", p: subTask, method: http.MethodGet, path: "/api/bots/trash", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subtask_delete_bot_denied", p: subTask, method: http.MethodDelete, path: "/api/bots/forge", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subtask_restore_bot_denied", p: subTask, method: http.MethodPost, path: "/api/bots/trash/forge/restore", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subtask_primary_create_denied", p: subTaskPrimary, method: http.MethodPost, path: "/api/bots", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subtask_primary_settings_denied", p: subTaskPrimary, method: http.MethodGet, path: "/api/settings", wantAllowed: false, wantReason: "sub-task token"},
		{name: "cu_primary_settings_denied", p: cuPrimary, method: http.MethodGet, path: "/api/settings", wantAllowed: false, wantReason: "computer_use"},
		{name: "watch_probe_settings_denied", p: watchProbe, method: http.MethodPatch, path: "/api/settings", wantAllowed: false, wantReason: "watch_probe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopedTokenAllowsRequest(tc.p, tc.method, tc.path); got != tc.wantAllowed {
				t.Fatalf("scopedTokenAllowsRequest(%+v, %s, %s) = %v, want %v", tc.p, tc.method, tc.path, got, tc.wantAllowed)
			}
			if !tc.wantAllowed && tc.wantReason != "" {
				reason := scopedTokenDenialReason(tc.p, tc.method, tc.path)
				if !strings.Contains(reason, tc.wantReason) || strings.EqualFold(reason, "forbidden") {
					t.Fatalf("scopedTokenDenialReason(%+v, %s, %s) = %q, want substring %q", tc.p, tc.method, tc.path, reason, tc.wantReason)
				}
			}
		})
	}
}

func TestAllowedComputerUseNodeAndSlotHostTargets(t *testing.T) {
	t.Parallel()
	const selfHost = "acer-linux-1234"

	cases := []struct {
		name     string
		deviceID string
		wantNode string
		wantSlot string
	}{
		{name: "remote_mesh_host", deviceID: "host:luks-macbook-pro-local-4693", wantNode: "luks-macbook-pro-local-4693", wantSlot: ""},
		{name: "remote_mesh_host_virtual_slot", deviceID: "host:luks-macbook-pro-local-4693:virtual:desk1", wantNode: "luks-macbook-pro-local-4693", wantSlot: "desk1"},
		{name: "remote_peer_alias", deviceID: "peer:luks-macbook-pro-local-4693", wantNode: "luks-macbook-pro-local-4693", wantSlot: ""},
		{name: "remote_node_prefixed", deviceID: "node:mac-node-1", wantNode: "mac-node-1", wantSlot: ""},
		{name: "remote_node_virtual_slot", deviceID: "node:mac-node-1:virtual:slot2", wantNode: "mac-node-1", wantSlot: "slot2"},
		{name: "remote_node_bare", deviceID: "mac-node-1", wantNode: "mac-node-1", wantSlot: ""},
		{name: "self_host_rejected", deviceID: "host:" + selfHost, wantNode: "", wantSlot: ""},
		{name: "self_host_upper_rejected", deviceID: "host:" + strings.ToUpper(selfHost), wantNode: "", wantSlot: ""},
		{name: "self_host_virtual_slot_rejected", deviceID: "host:" + selfHost + ":virtual:slot1", wantNode: "", wantSlot: ""},
		{name: "self_host_bare_rejected", deviceID: selfHost, wantNode: "", wantSlot: ""},
		{name: "self_host_node_prefix_rejected", deviceID: "node:" + selfHost, wantNode: "", wantSlot: ""},
		{name: "local_rejected", deviceID: "local", wantNode: "", wantSlot: ""},
		{name: "local_virtual_rejected", deviceID: "virtual:slot1", wantNode: "", wantSlot: ""},
		{name: "empty_rejected", deviceID: "", wantNode: "", wantSlot: ""},
		{name: "default_rejected", deviceID: "_default", wantNode: "", wantSlot: ""},
		{name: "host_default_rejected", deviceID: "host:_default", wantNode: "", wantSlot: ""},
		{name: "node_default_rejected", deviceID: "node:_default", wantNode: "", wantSlot: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotNode, gotSlot := allowedComputerUseNodeAndSlot(tc.deviceID, selfHost)
			if gotNode != tc.wantNode || gotSlot != tc.wantSlot {
				t.Fatalf("allowedComputerUseNodeAndSlot(%q, %q) = (%q, %q), want (%q, %q)", tc.deviceID, selfHost, gotNode, gotSlot, tc.wantNode, tc.wantSlot)
			}
		})
	}
}

func TestComputerUseScopedAuthMeshHostTargets(t *testing.T) {
	t.Parallel()
	const selfHost = "acer-linux-1234"
	const remoteHost = "luks-macbook-pro-local-4693"

	cuHost := authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_1", Role: "computer_use", DeviceID: "host:" + remoteHost}
	cuHostSlot := authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_2", Role: "computer_use", DeviceID: "host:" + remoteHost + ":virtual:slot-a"}
	cuSelf := authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_3", Role: "computer_use", DeviceID: "host:" + selfHost}
	cuSelfSlot := authPrincipal{Kind: principalScoped, BotID: "alpha", TaskID: "tsk_4", Role: "computer_use", DeviceID: "host:" + selfHost + ":virtual:slot-a"}

	cases := []struct {
		name        string
		p           authPrincipal
		path        string
		wantAllowed bool
		wantReason  string
	}{
		{name: "host_default_route", p: cuHost, path: "/api/nodes/_default/call", wantAllowed: true},
		{name: "host_bare_target", p: cuHost, path: "/api/nodes/" + remoteHost + "/call", wantAllowed: true},
		{name: "host_prefixed_target", p: cuHost, path: "/api/nodes/host:" + remoteHost + "/call", wantAllowed: true},
		{name: "host_other_node_denied", p: cuHost, path: "/api/nodes/other-node/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "host_other_host_denied", p: cuHost, path: "/api/nodes/host:other-host/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "host_local_target_denied", p: cuHost, path: "/api/nodes/local/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "host_self_target_denied", p: cuHost, path: "/api/nodes/host:" + selfHost + "/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "host_unexpected_virtual_slot_denied", p: cuHost, path: "/api/nodes/host:" + remoteHost + ":virtual:slot-a/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "host_slot_default_route", p: cuHostSlot, path: "/api/nodes/_default/call", wantAllowed: true},
		{name: "host_slot_bare_target", p: cuHostSlot, path: "/api/nodes/" + remoteHost + "/call", wantAllowed: true},
		{name: "host_slot_prefixed_target", p: cuHostSlot, path: "/api/nodes/host:" + remoteHost + "/call", wantAllowed: true},
		{name: "host_slot_matching_slot_target", p: cuHostSlot, path: "/api/nodes/host:" + remoteHost + ":virtual:slot-a/call", wantAllowed: true},
		{name: "host_slot_mismatched_slot_denied", p: cuHostSlot, path: "/api/nodes/host:" + remoteHost + ":virtual:slot-b/call", wantAllowed: false, wantReason: "bound to device"},
		{name: "self_host_default_denied", p: cuSelf, path: "/api/nodes/_default/call", wantAllowed: false, wantReason: "no valid remote device binding"},
		{name: "self_host_direct_denied", p: cuSelf, path: "/api/nodes/" + selfHost + "/call", wantAllowed: false, wantReason: "no valid remote device binding"},
		{name: "self_host_prefixed_denied", p: cuSelf, path: "/api/nodes/host:" + selfHost + "/call", wantAllowed: false, wantReason: "no valid remote device binding"},
		{name: "self_host_slot_denied", p: cuSelfSlot, path: "/api/nodes/_default/call", wantAllowed: false, wantReason: "no valid remote device binding"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopedTokenAllowsRequestForHost(tc.p, http.MethodPost, tc.path, selfHost); got != tc.wantAllowed {
				t.Fatalf("scopedTokenAllowsRequestForHost(%+v, POST, %s, %q) = %v, want %v", tc.p, tc.path, selfHost, got, tc.wantAllowed)
			}
			if !tc.wantAllowed && tc.wantReason != "" {
				reason := scopedTokenDenialReasonForHost(tc.p, http.MethodPost, tc.path, selfHost)
				if !strings.Contains(reason, tc.wantReason) {
					t.Fatalf("scopedTokenDenialReasonForHost(%+v, POST, %s, %q) = %q, want substring %q", tc.p, tc.path, selfHost, reason, tc.wantReason)
				}
			}
		})
	}
}

func TestComputerUseHTTPNodeCallMeshHostBinding(t *testing.T) {
	t.Parallel()
	const remoteHost = "luks-macbook-pro-local-4693"

	srv, h := newTestServer(t, `{
		"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},
		"bots":[{"id":"alpha","name":"Alpha"}]
	}`)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		h.Nodes().ServeWSWithAuth(r.Context(), conn, node.NodeAuth{})
	}))
	defer wsSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	tbMustf(t, err, "dial ws: %v")
	defer conn.CloseNow()

	helloFrame, _ := json.Marshal(node.WSFrame{
		Type: node.FrameHello,
		Payload: mustMarshalChannelJSON(node.WSHelloPayload{
			ID:           remoteHost,
			OS:           "darwin",
			Permissions:  []string{node.PermExec, node.PermFiles, node.PermDesktop},
			Capabilities: []string{protocol.CapNodeWS, protocol.CapNodeExecEnv, protocol.CapNodeBrowserProfile, protocol.CapNodeVirtualSlots},
		}),
	})
	tbMustf(t, conn.Write(ctx, websocket.MessageText, helloFrame), "write hello: %v")
	_, _, err = conn.Read(ctx)
	tbMustf(t, err, "read hello_ack: %v")

	type seenCall struct {
		action string
		args   map[string]any
	}
	seenCh := make(chan seenCall, 8)
	go func() {
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var f node.WSFrame
			if json.Unmarshal(data, &f) != nil || f.Type != node.FrameRPCCall {
				continue
			}
			var cmd node.Command
			_ = json.Unmarshal(f.Payload, &cmd)
			var m map[string]any
			_ = json.Unmarshal(cmd.Args, &m)
			seenCh <- seenCall{action: cmd.Action, args: m}
			resFrame, _ := json.Marshal(node.WSFrame{
				Type:    node.FrameRPCResult,
				Payload: mustMarshalChannelJSON(node.Result{CallID: cmd.CallID, NodeID: remoteHost, OK: true, Output: "ok-" + cmd.Action}),
			})
			_ = conn.Write(ctx, websocket.MessageText, resFrame)
		}
	}()

	doCall := func(tok, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	selfHost := srv.selfHostID()
	tbFailNowIf(t, selfHost == "", "expected non-empty selfHostID")

	cuHostTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_host", DeviceID: "host:" + remoteHost, Role: "computer_use"})
	defer h.RevokeScopedToken(cuHostTok)

	// 1. _default auto-resolves to bound hostID for exec.
	rec := doCall(cuHostTok, "/api/nodes/_default/call", `{"action":"exec","args":{"command":"uname -s"}}`)
	tbFailIf(t, rec.Code != http.StatusOK, "_default exec status=%d body=%s", rec.Code, rec.Body.String())
	got := <-seenCh
	tbFailIf(t, got.action != "exec", "expected exec on bound host, got %+v", got)

	// 2. Bare hostID matches host:<remoteHostID> binding.
	rec = doCall(cuHostTok, "/api/nodes/"+remoteHost+"/call", `{"action":"exec","args":{"command":"pwd"}}`)
	tbFailIf(t, rec.Code != http.StatusOK, "bare host exec status=%d body=%s", rec.Code, rec.Body.String())
	got = <-seenCh
	tbFailIf(t, got.action != "exec", "expected exec on bare host, got %+v", got)

	// 3. Prefixed host:<remoteHostID> matches for file_read (node_file).
	rec = doCall(cuHostTok, "/api/nodes/host:"+remoteHost+"/call", `{"action":"file_read","args":{"path":"~/test.txt"}}`)
	tbFailIf(t, rec.Code != http.StatusOK, "prefixed host file_read status=%d body=%s", rec.Code, rec.Body.String())
	got = <-seenCh
	tbFailIf(t, got.action != "file_read", "expected file_read on prefixed host, got %+v", got)

	// 4. Unauthorized targets (other node, other host, self host, local) and disallowed actions must be 403.
	for _, tc := range []struct {
		name, path, body string
	}{
		{name: "other_node", path: "/api/nodes/other-node/call", body: `{"action":"exec","args":{"command":"id"}}`},
		{name: "other_host", path: "/api/nodes/host:other-host/call", body: `{"action":"exec","args":{"command":"id"}}`},
		{name: "self_host", path: "/api/nodes/host:" + selfHost + "/call", body: `{"action":"exec","args":{"command":"id"}}`},
		{name: "local", path: "/api/nodes/local/call", body: `{"action":"exec","args":{"command":"id"}}`},
		{name: "disallowed_action", path: "/api/nodes/_default/call", body: `{"action":"osascript","args":{"script":"beep"}}`},
	} {
		r := doCall(cuHostTok, tc.path, tc.body)
		tbFailIf(t, r.Code != http.StatusForbidden, "%s: status=%d body=%s, want 403", tc.name, r.Code, r.Body.String())
	}

	// 5. host:<remoteHostID>:virtual:<slot> enforces desktopSlot on exec and rejects mismatched slot.
	cuHostSlotTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_host_slot", DeviceID: "host:" + remoteHost + ":virtual:desk-1", Role: "computer_use"})
	defer h.RevokeScopedToken(cuHostSlotTok)

	rec = doCall(cuHostSlotTok, "/api/nodes/_default/call", `{"action":"exec","args":{"command":"echo hi"}}`)
	tbFailIf(t, rec.Code != http.StatusOK, "host virtual slot _default exec status=%d body=%s", rec.Code, rec.Body.String())
	got = <-seenCh
	tbFailIf(t, got.args["desktopSlot"] != "desk-1", "expected enforced desktopSlot=desk-1, got %#v", got.args)

	rec = doCall(cuHostSlotTok, "/api/nodes/host:"+remoteHost+":virtual:desk-1/call", `{"action":"exec","args":{"command":"echo hi"}}`)
	tbFailIf(t, rec.Code != http.StatusOK, "host virtual slot exact target exec status=%d body=%s", rec.Code, rec.Body.String())
	got = <-seenCh
	tbFailIf(t, got.args["desktopSlot"] != "desk-1", "expected enforced desktopSlot=desk-1, got %#v", got.args)

	rec = doCall(cuHostSlotTok, "/api/nodes/host:"+remoteHost+":virtual:desk-2/call", `{"action":"exec","args":{"command":"echo hi"}}`)
	tbFailIf(t, rec.Code != http.StatusForbidden, "mismatched virtual slot status=%d body=%s, want 403", rec.Code, rec.Body.String())

	// 6. host:<selfHostID> must be rejected (cannot access remote nodes or self via node_exec).
	cuSelfTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_self", DeviceID: "host:" + selfHost, Role: "computer_use"})
	defer h.RevokeScopedToken(cuSelfTok)
	for _, p := range []string{"/api/nodes/_default/call", "/api/nodes/" + remoteHost + "/call", "/api/nodes/host:" + selfHost + "/call"} {
		r := doCall(cuSelfTok, p, `{"action":"exec","args":{"command":"id"}}`)
		tbFailIf(t, r.Code != http.StatusForbidden, "self host token POST %s status=%d body=%s, want 403", p, r.Code, r.Body.String())
		tbFailIf(t, !strings.Contains(r.Body.String(), "no valid remote device binding"), "self host token POST %s body=%s, want binding denial reason", p, r.Body.String())
	}

	// 7. Secret request device pinning: cross-device nodeId rejected for computer_use workers.
	rCrossSec := doCall(cuHostTok, "/api/bots/alpha/secrets", `{"label":"API Key","nodeId":"other-node"}`)
	tbFailIf(t, rCrossSec.Code != http.StatusForbidden, "cross-device secret request status=%d body=%s, want 403", rCrossSec.Code, rCrossSec.Body.String())

	cuLocalTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha", TaskID: "tsk_local", DeviceID: "local", Role: "computer_use"})
	defer h.RevokeScopedToken(cuLocalTok)
	rLocalCrossSec := doCall(cuLocalTok, "/api/bots/alpha/secrets", `{"label":"API Key","nodeId":"host:`+remoteHost+`"}`)
	tbFailIf(t, rLocalCrossSec.Code != http.StatusForbidden, "local computer_use remote secret request status=%d body=%s, want 403", rLocalCrossSec.Code, rLocalCrossSec.Body.String())
}
