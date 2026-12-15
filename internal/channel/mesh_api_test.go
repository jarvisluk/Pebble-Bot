package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type sandboxAwareHarness struct {
	kind                  string
	supportsNativeSandbox bool
}

func (s sandboxAwareHarness) Kind() string                             { return s.kind }
func (s sandboxAwareHarness) Label() string                            { return s.kind }
func (s sandboxAwareHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (s sandboxAwareHarness) Close()                                   {}
func (s sandboxAwareHarness) PermissionCapabilities() harness.PermissionCapabilities {
	return harness.PermissionCapabilities{Modes: []string{config.PermissionModeAuto, config.PermissionModeAsk}, InteractiveApproval: true, SupportsNativeSandbox: s.supportsNativeSandbox}
}
func (s sandboxAwareHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-" + s.kind, Text: "ok:" + opts.Prompt}, nil
}
func TestMeshStatusAndSettingsPriorityAndNodesAPI(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "opencode")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	enabled := true
	cfg.Mesh, cfg.Node, cfg.HTTP = &config.MeshConfig{Enabled: &enabled}, &config.NodeConfig{ID: "local-studio", Name: "Local Studio", PriorityTier: protocol.PeerPriorityStandard}, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok", DeviceTokens: []config.DeviceTokenConfig{{ID: "node-only", Name: "Node Only", Token: "node-only-tok", Scopes: []string{"node"}}}}
	store, reg := tbVal(state.NewStore(cfg.StateFile))(t), harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode", supportsNativeSandbox: false})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req := tbVal(http.NewRequest(method, ts.URL+path, strings.NewReader(body)))(t)
		tbIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		resp := tbVal(http.DefaultClient.Do(req))(t)
		return resp
	}
	resp := doReq(http.MethodGet, "/api/mesh/status", "admin-tok", "")
	var meshSt hub.MeshStatus
	tbMust(t, json.NewDecoder(resp.Body).Decode(&meshSt))
	_ = resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK || !meshSt.Enabled || meshSt.PeerID == "" || len(meshSt.ListenAddrs) == 0, "unexpected GET /api/mesh/status: code=%d body=%+v", resp.StatusCode, meshSt)
	tbFailIf(t, meshSt.Security == nil || !meshSt.Security.PostQuantumKEX || meshSt.Security.PQPubKeyFingerprint == "", "unexpected GET /api/mesh/status security: %+v", meshSt.Security)
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: cfg.Bots[0].ID})
	scopedMeshResp := doReq(http.MethodGet, "/api/mesh/status", scopedTok, "")
	_ = scopedMeshResp.Body.Close()
	tbFailIf(t, scopedMeshResp.StatusCode != http.StatusOK, "expected 200 for scoped token on GET /api/mesh/status, got %d", scopedMeshResp.StatusCode)
	clusterResp := doReq(http.MethodGet, "/api/cluster/status", "admin-tok", "")
	var clusterView struct {
		Mesh hub.MeshStatus `json:"mesh"`
	}
	tbMust(t, json.NewDecoder(clusterResp.Body).Decode(&clusterView))
	_ = clusterResp.Body.Close()
	tbLazyF(t, clusterResp.StatusCode != http.StatusOK || !clusterView.Mesh.Enabled || clusterView.Mesh.PeerID != meshSt.PeerID, "unexpected cluster mesh status: code=%d mesh=%+v", func() []any { return []any{clusterResp.StatusCode, clusterView.Mesh} })
	badTierResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"turbo"}}`)
	_ = badTierResp.Body.Close()
	tbFailIf(t, badTierResp.StatusCode != http.StatusBadRequest, "expected 400 for invalid priorityTier, got %d", badTierResp.StatusCode)
	badWeightResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":1001}}`)
	_ = badWeightResp.Body.Close()
	tbFailIf(t, badWeightResp.StatusCode != http.StatusBadRequest, "expected 400 for out-of-range priorityWeight, got %d", badWeightResp.StatusCode)
	negWeightResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":-1}}`)
	_ = negWeightResp.Body.Close()
	tbFailIf(t, negWeightResp.StatusCode != http.StatusBadRequest, "expected 400 for negative priorityWeight, got %d", negWeightResp.StatusCode)
	putResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":88}}`)
	var putBody struct {
		Node hub.NodeSettingsSnapshot `json:"node"`
		Mesh hub.MeshStatus           `json:"mesh"`
	}
	tbMust(t, json.NewDecoder(putResp.Body).Decode(&putBody))
	_ = putResp.Body.Close()
	tbFailIf(t, putResp.StatusCode != http.StatusOK, "PUT /api/settings failed: %d", putResp.StatusCode)
	tbFailIf(t, putBody.Node.PriorityTier != protocol.PeerPriorityPrimary || putBody.Node.PriorityWeight != 88 || !putBody.Mesh.Enabled, "unexpected PUT /api/settings response: %+v", putBody)
	caps, foundLocal := h.PeerCapabilities(t.Context()), false
	for _, cap := range caps {
		if cap.IsLocal {
			foundLocal = true
			tbFailIf(t, cap.PriorityTier != protocol.PeerPriorityPrimary || cap.PriorityWeight != 88, "local peer capability not updated live: %+v", cap)
		}
	}
	tbFailIf(t, !foundLocal, "expected local peer in Hub.PeerCapabilities, got %+v", caps)
	remoteAgent := node.NewAgent(node.AgentOptions{NodeID: "node-gpu-1", Name: "GPU Box", BaseURL: ts.URL, Token: "admin-tok", PriorityTier: protocol.PeerPriorityOnDemand, OnBatteryFunc: func() bool { return true }, Permissions: []string{node.PermExec, node.PermAgent}, Enabled: true})
	defer remoteAgent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("node-gpu-1"); ok && info.Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	nodesResp := doReq(http.MethodGet, "/api/nodes", "admin-tok", "")
	var nodesBody struct {
		Nodes []map[string]any `json:"nodes"`
	}
	tbMust(t, json.NewDecoder(nodesResp.Body).Decode(&nodesBody))
	_ = nodesResp.Body.Close()
	tbFailIf(t, nodesResp.StatusCode != http.StatusOK || len(nodesBody.Nodes) == 0, "GET /api/nodes failed: code=%d body=%+v", nodesResp.StatusCode, nodesBody)
	var gpuNode map[string]any
	for _, n := range nodesBody.Nodes {
		if n["id"] == "node-gpu-1" {
			gpuNode = n
			break
		}
	}
	tbLazyF(t, gpuNode == nil, "expected node-gpu-1 in GET /api/nodes, got %+v", func() []any { return []any{nodesBody.Nodes} })
	for _, field := range []string{"priorityTier", "priorityWeight", "activeTaskCount", "onBattery", "rttMs"} {
		if _, exists := gpuNode[field]; !exists {
			t.Fatalf("GET /api/nodes missing required telemetry field %q: %+v", field, gpuNode)
		}
	}
	tbFailIf(t, gpuNode["priorityTier"] != protocol.PeerPriorityOnDemand, "expected initial priorityTier=on_demand, got %v", gpuNode["priorityTier"])
	scopedPatch := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", scopedTok, `{"priorityTier":"primary"}`)
	_ = scopedPatch.Body.Close()
	tbFailIf(t, scopedPatch.StatusCode != http.StatusForbidden, "expected 403 for scoped token on PATCH /api/nodes/{id}, got %d", scopedPatch.StatusCode)
	nodeOnlyPatch := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", "node-only-tok", `{"priorityTier":"primary"}`)
	_ = nodeOnlyPatch.Body.Close()
	tbFailIf(t, nodeOnlyPatch.StatusCode != http.StatusUnauthorized && nodeOnlyPatch.StatusCode != http.StatusForbidden, "expected 401/403 for restricted device token on PATCH /api/nodes/{id}, got %d", nodeOnlyPatch.StatusCode)
	missingPatch := doReq(http.MethodPatch, "/api/nodes/does-not-exist", "admin-tok", `{"priorityTier":"primary"}`)
	_ = missingPatch.Body.Close()
	tbFailIf(t, missingPatch.StatusCode != http.StatusNotFound, "expected 404 for unknown node on PATCH /api/nodes/{id}, got %d", missingPatch.StatusCode)
	patchRemote := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", "admin-tok", `{"priorityTier":"primary","priorityWeight":95}`)
	var patchedNode map[string]any
	tbMust(t, json.NewDecoder(patchRemote.Body).Decode(&patchedNode))
	_ = patchRemote.Body.Close()
	tbFailIf(t, patchRemote.StatusCode != http.StatusOK || patchedNode["priorityTier"] != protocol.PeerPriorityPrimary || int(patchedNode["priorityWeight"].(float64)) != 95, "unexpected PATCH /api/nodes/node-gpu-1 response: code=%d body=%+v", patchRemote.StatusCode, patchedNode)
	patchLocal := doReq(http.MethodPatch, "/api/nodes/local", "admin-tok", `{"priorityTier":"standard"}`)
	var patchedLocal hub.NodeSettingsSnapshot
	tbMust(t, json.NewDecoder(patchLocal.Body).Decode(&patchedLocal))
	_ = patchLocal.Body.Close()
	tbFailIf(t, patchLocal.StatusCode != http.StatusOK || patchedLocal.PriorityTier != protocol.PeerPriorityStandard, "unexpected PATCH /api/nodes/local response: code=%d body=%+v", patchLocal.StatusCode, patchedLocal)
}
func TestTaskPlacementViewHTTPAndSSE(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "claude", supportsNativeSandbox: true})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Node: &config.NodeConfig{ID: "mac-main", Name: "Main Mac", PriorityTier: protocol.PeerPriorityPrimary}, Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Workspace: filepath.Join(tmp, "dev"), Harness: "claude", PermissionMode: config.PermissionModeAuto}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID: "gpu-node", Name: "Studio GPU", BaseURL: ts.URL, PriorityTier: protocol.PeerPriorityStandard, Permissions: []string{node.PermExec, node.PermFiles}, Enabled: true,
		ProbeHarnesses: func(context.Context, *harness.Registry) []node.NodeHarnessInfo {
			return []node.NodeHarnessInfo{{Kind: "claude", Installed: true, AuthStatus: "needs_login"}}
		},
	})
	defer remoteAgent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, ok := h.Nodes().Get("gpu-node"); ok && info.Connected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/events", nil)
	sseResp := tbVal(http.DefaultClient.Do(sseReq))(t)
	defer func() { _ = sseResp.Body.Close() }()
	type sseMsg struct {
		event, data string
	}
	sseReady, sseEvents := make(chan struct{}, 1), make(chan sseMsg, 64)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		var curEvent, curData string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if curEvent == "ready" {
					select {
					case sseReady <- struct{}{}:
					default:
					}
				} else if curEvent != "" || curData != "" {
					select {
					case sseEvents <- sseMsg{event: curEvent, data: curData}:
					default:
					}
				}
				curEvent, curData = "", ""
			case strings.HasPrefix(line, "event:"):
				curEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				d := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if curData == "" {
					curData = d
				} else {
					curData += "\n" + d
				}
			}
		}
	}()
	select {
	case <-sseReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE ready frame")
	}
	postResp := tbVal(http.Post(ts.URL+"/api/bots/dev/tasks", "application/json", strings.NewReader(`{"title":"Local Check","prompt":"hello","delivery":"silent"}`)))(t)
	var spawned state.BotTask
	tbMust(t, json.NewDecoder(postResp.Body).Decode(&spawned))
	_ = postResp.Body.Close()
	tbFailIf(t, postResp.StatusCode != http.StatusCreated, "POST /api/bots/dev/tasks failed: %d", postResp.StatusCode)
	tbFailIf(t, spawned.Placement == nil || spawned.Placement.Mode != "local_same_peer" || spawned.Placement.AgentHostName != "Main Mac" || spawned.Placement.TargetDeviceName != "Main Mac", "unexpected POST placement: %+v", spawned.Placement)
	var detail state.BotTask
	waitDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(waitDeadline) {
		getResp := tbVal(http.Get(ts.URL + "/api/tasks/" + spawned.ID))(t)
		_ = json.NewDecoder(getResp.Body).Decode(&detail)
		_ = getResp.Body.Close()
		if detail.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	tbFailIf(t, detail.Placement == nil || detail.Placement.AgentHostName != "Main Mac", "expected placement on GET /api/tasks/{id}, got %+v", detail.Placement)
	rawDetail, _ := json.Marshal(detail.Placement)
	tbFailIf(t, strings.Contains(strings.ToLower(string(rawDetail)), "brain") || strings.Contains(strings.ToLower(string(rawDetail)), "hands"), "placement JSON must not leak internal Brain/Hands terminology: %s", string(rawDetail))
	listResp := tbVal(http.Get(ts.URL + "/api/bots/dev/tasks"))(t)
	var listedBody struct {
		Tasks []state.BotTask `json:"tasks"`
	}
	tbMust(t, json.NewDecoder(listResp.Body).Decode(&listedBody))
	_ = listResp.Body.Close()
	tbLazyF(t, len(listedBody.Tasks) == 0 || listedBody.Tasks[0].Placement == nil || listedBody.Tasks[0].Placement.Mode == "", "expected placement on GET /api/bots/dev/tasks, got %+v", func() []any { return []any{listedBody.Tasks} })
	var sawSSECreated, sawSSEUpdated bool
	sseDeadline := time.After(3 * time.Second)
	for !(sawSSECreated && sawSSEUpdated) {
		select {
		case msg := <-sseEvents:
			if msg.event != "task_created" && msg.event != "task_updated" {
				continue
			}
			var ev struct {
				Payload state.BotTask `json:"payload"`
			}
			var task state.BotTask
			if json.Unmarshal([]byte(msg.data), &ev) == nil && ev.Payload.ID != "" {
				task = ev.Payload
			} else {
				_ = json.Unmarshal([]byte(msg.data), &task)
			}
			if task.ID == spawned.ID && task.Placement != nil {
				tbLazyF(t, strings.Contains(strings.ToLower(msg.data), "brain") || strings.Contains(strings.ToLower(msg.data), "hands"), "SSE task placement leaked Brain/Hands terminology: %s", func() []any { return []any{msg.data} })
				tbIf(msg.event == "task_created", func() { sawSSECreated = true })
				tbIf(msg.event == "task_updated", func() { sawSSEUpdated = true })
			}
		case <-sseDeadline:
			t.Fatalf("timed out waiting for SSE task_created/task_updated with placement (created=%v updated=%v)", sawSSECreated, sawSSEUpdated)
		}
	}
	splitResp := tbVal(http.Post(ts.URL+"/api/bots/dev/tasks", "application/json", strings.NewReader(`{"title":"GPU Run","prompt":"check gpu","deviceId":"gpu-node","delivery":"silent"}`)))(t)
	var splitTask state.BotTask
	tbMust(t, json.NewDecoder(splitResp.Body).Decode(&splitTask))
	_ = splitResp.Body.Close()
	tbFailIf(t, splitResp.StatusCode != http.StatusCreated, "POST split task failed: %d", splitResp.StatusCode)
	tbFailIf(t, splitTask.Placement == nil || splitTask.Placement.AgentHostName != "Main Mac" || splitTask.Placement.TargetDeviceID != "gpu-node" || splitTask.Placement.TargetDeviceName != "Studio GPU", "unexpected split task placement: %+v", splitTask.Placement)
}
func TestBotWorkspaceSandboxHTTPRoundTrip(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tbMust(t, tbDrop2(config.EnsureStarterConfig(tmp, "claude")))
	cfg, _ := tbVal2(config.Load(tmp, ""))(t)
	store, reg := tbVal(state.NewStore(cfg.StateFile))(t), harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "claude", supportsNativeSandbox: true})
	reg.Register(sandboxAwareHarness{kind: "opencode", supportsNativeSandbox: false})
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	setRec := doJSON(http.MethodGet, "/api/settings", "")
	tbLazyF(t, setRec.Code != http.StatusOK, "GET /api/settings failed: %d %s", func() []any { return []any{setRec.Code, setRec.Body.String()} })
	var settingsResp struct {
		Harnesses []struct {
			ID                     string                          `json:"id"`
			Permissions            harness.PermissionCapabilities  `json:"permissions"`
			PermissionCapabilities *harness.PermissionCapabilities `json:"permissionCapabilities"`
		} `json:"harnesses"`
	}
	tbMust(t, json.Unmarshal(setRec.Body.Bytes(), &settingsResp))
	var sawClaude, sawOpenCode bool
	for _, hi := range settingsResp.Harnesses {
		if hi.ID == "claude" {
			sawClaude = true
			tbFailIf(t, !hi.Permissions.SupportsNativeSandbox || hi.PermissionCapabilities == nil || !hi.PermissionCapabilities.SupportsNativeSandbox, "expected claude supportsNativeSandbox=true in both fields, got %+v", hi)
		}
		if hi.ID == "opencode" {
			sawOpenCode = true
			tbFailIf(t, hi.Permissions.SupportsNativeSandbox || (hi.PermissionCapabilities != nil && hi.PermissionCapabilities.SupportsNativeSandbox), "expected opencode supportsNativeSandbox=false, got %+v", hi)
		}
	}
	tbLazyF(t, !sawClaude || !sawOpenCode, "expected both claude and opencode in harnesses: %+v", func() []any { return []any{settingsResp.Harnesses} })
	if badCreate := doJSON(http.MethodPost, "/api/bots", `{"id":"bad-sb","name":"Bad SB","harness":"opencode","workspaceSandbox":true}`); badCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 creating opencode bot with workspaceSandbox=true, got %d %s", badCreate.Code, badCreate.Body.String())
	}
	okCreate := doJSON(http.MethodPost, "/api/bots", `{"id":"good-sb","name":"Good SB","harness":"claude","workspaceSandbox":true}`)
	tbLazyF(t, okCreate.Code != http.StatusCreated, "expected 201 creating claude bot with workspaceSandbox=true, got %d %s", func() []any { return []any{okCreate.Code, okCreate.Body.String()} })
	var created struct {
		ID               string `json:"id"`
		WorkspaceSandbox bool   `json:"workspaceSandbox"`
	}
	tbMust(t, json.Unmarshal(okCreate.Body.Bytes(), &created))
	tbFailIf(t, created.ID != "good-sb" || !created.WorkspaceSandbox, "expected created bot workspaceSandbox=true, got %+v", created)
	listRec := doJSON(http.MethodGet, "/api/bots", "")
	tbFailIf(t, listRec.Code != http.StatusOK, "GET /api/bots failed: %d", listRec.Code)
	var botsBody struct {
		Bots []struct {
			ID               string `json:"id"`
			WorkspaceSandbox bool   `json:"workspaceSandbox"`
		} `json:"bots"`
	}
	tbMust(t, json.Unmarshal(listRec.Body.Bytes(), &botsBody))
	found := false
	for _, b := range botsBody.Bots {
		if b.ID == "good-sb" {
			found = true
			tbFailIf(t, !b.WorkspaceSandbox, "GET /api/bots lost workspaceSandbox=true: %+v", b)
		}
	}
	tbLazyF(t, !found, "created bot good-sb not returned in GET /api/bots: %+v", func() []any { return []any{botsBody.Bots} })
	if valFail := doJSON(http.MethodPost, "/api/bots/good-sb/validate", `{"harness":"opencode","workspaceSandbox":true}`); valFail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 validating opencode + workspaceSandbox=true, got %d %s", valFail.Code, valFail.Body.String())
	}
	if valOK := doJSON(http.MethodPost, "/api/bots/good-sb/validate", `{"harness":"claude","workspaceSandbox":true}`); valOK.Code != http.StatusOK {
		t.Fatalf("expected 200 validating claude + workspaceSandbox=true, got %d %s", valOK.Code, valOK.Body.String())
	}
	patchOff := doJSON(http.MethodPatch, "/api/bots/good-sb", `{"workspaceSandbox":false}`)
	tbLazyF(t, patchOff.Code != http.StatusOK, "PATCH workspaceSandbox=false failed: %d %s", func() []any { return []any{patchOff.Code, patchOff.Body.String()} })
	var patched struct {
		WorkspaceSandbox bool `json:"workspaceSandbox"`
	}
	_ = json.Unmarshal(patchOff.Body.Bytes(), &patched)
	tbFailNowIf(t, patched.WorkspaceSandbox, "expected workspaceSandbox=false after PATCH")
	patchOn := doJSON(http.MethodPatch, "/api/bots/good-sb", `{"workspaceSandbox":true}`)
	tbLazyF(t, patchOn.Code != http.StatusOK, "PATCH workspaceSandbox=true failed: %d %s", func() []any { return []any{patchOn.Code, patchOn.Body.String()} })
	_ = json.Unmarshal(patchOn.Body.Bytes(), &patched)
	tbFailNowIf(t, !patched.WorkspaceSandbox, "expected workspaceSandbox=true after PATCH")
}
