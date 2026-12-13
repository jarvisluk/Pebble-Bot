package channel

import (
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

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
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
	return harness.PermissionCapabilities{
		Modes:                 []string{config.PermissionModeAuto, config.PermissionModeAsk},
		InteractiveApproval:   true,
		SupportsNativeSandbox: s.supportsNativeSandbox,
	}
}
func (s sandboxAwareHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess-" + s.kind,
		Text:      "ok:" + opts.Prompt,
	}, nil
}

func TestMeshStatusAndSettingsPriorityAndNodesAPI(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "opencode"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	cfg.Mesh = &config.MeshConfig{Enabled: &enabled}
	cfg.Node = &config.NodeConfig{
		ID:           "local-studio",
		Name:         "Local Studio",
		PriorityTier: protocol.PeerPriorityStandard,
	}
	cfg.HTTP = config.HTTPConfig{
		Host:     "127.0.0.1",
		APIToken: "admin-tok",
		DeviceTokens: []config.DeviceTokenConfig{
			{ID: "node-only", Name: "Node Only", Token: "node-only-tok", Scopes: []string{"node"}},
		},
	}

	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "opencode", supportsNativeSandbox: false})

	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, cfg.HTTP)
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doReq := func(method, path, token, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. GET /api/mesh/status, GET /api/settings, GET /api/cluster/status expose live mesh status.
	resp := doReq(http.MethodGet, "/api/mesh/status", "admin-tok", "")
	var meshSt hub.MeshStatus
	if err := json.NewDecoder(resp.Body).Decode(&meshSt); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !meshSt.Enabled || meshSt.PeerID == "" || len(meshSt.ListenAddrs) == 0 {
		t.Fatalf("unexpected GET /api/mesh/status: code=%d body=%+v", resp.StatusCode, meshSt)
	}
	if meshSt.Security == nil || !meshSt.Security.PostQuantumKEX || meshSt.Security.PQPubKeyFingerprint == "" {
		t.Fatalf("unexpected GET /api/mesh/status security: %+v", meshSt.Security)
	}

	// Scoped token can read GET /api/mesh/status.
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: cfg.Bots[0].ID})
	scopedMeshResp := doReq(http.MethodGet, "/api/mesh/status", scopedTok, "")
	_ = scopedMeshResp.Body.Close()
	if scopedMeshResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for scoped token on GET /api/mesh/status, got %d", scopedMeshResp.StatusCode)
	}

	clusterResp := doReq(http.MethodGet, "/api/cluster/status", "admin-tok", "")
	var clusterView struct {
		Mesh hub.MeshStatus `json:"mesh"`
	}
	if err := json.NewDecoder(clusterResp.Body).Decode(&clusterView); err != nil {
		t.Fatal(err)
	}
	_ = clusterResp.Body.Close()
	if clusterResp.StatusCode != http.StatusOK || !clusterView.Mesh.Enabled || clusterView.Mesh.PeerID != meshSt.PeerID {
		t.Fatalf("unexpected cluster mesh status: code=%d mesh=%+v", clusterResp.StatusCode, clusterView.Mesh)
	}

	// 2. PUT /api/settings validates & persists node.priorityTier / node.priorityWeight and updates live peer capabilities.
	badTierResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"turbo"}}`)
	_ = badTierResp.Body.Close()
	if badTierResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid priorityTier, got %d", badTierResp.StatusCode)
	}

	badWeightResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":1001}}`)
	_ = badWeightResp.Body.Close()
	if badWeightResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range priorityWeight, got %d", badWeightResp.StatusCode)
	}
	negWeightResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":-1}}`)
	_ = negWeightResp.Body.Close()
	if negWeightResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative priorityWeight, got %d", negWeightResp.StatusCode)
	}

	putResp := doReq(http.MethodPut, "/api/settings", "admin-tok", `{"node":{"priorityTier":"primary","priorityWeight":88}}`)
	var putBody struct {
		Node hub.NodeSettingsSnapshot `json:"node"`
		Mesh hub.MeshStatus           `json:"mesh"`
	}
	if err := json.NewDecoder(putResp.Body).Decode(&putBody); err != nil {
		t.Fatal(err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/settings failed: %d", putResp.StatusCode)
	}
	if putBody.Node.PriorityTier != protocol.PeerPriorityPrimary || putBody.Node.PriorityWeight != 88 || !putBody.Mesh.Enabled {
		t.Fatalf("unexpected PUT /api/settings response: %+v", putBody)
	}

	caps := h.PeerCapabilities(t.Context())
	foundLocal := false
	for _, cap := range caps {
		if cap.IsLocal {
			foundLocal = true
			if cap.PriorityTier != protocol.PeerPriorityPrimary || cap.PriorityWeight != 88 {
				t.Fatalf("local peer capability not updated live: %+v", cap)
			}
		}
	}
	if !foundLocal {
		t.Fatalf("expected local peer in Hub.PeerCapabilities, got %+v", caps)
	}

	// 3. Connect a remote node agent and verify GET /api/nodes telemetry + PATCH /api/nodes/{id} with auth guard.
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:        "node-gpu-1",
		Name:          "GPU Box",
		BaseURL:       ts.URL,
		Token:         "admin-tok",
		PriorityTier:  protocol.PeerPriorityOnDemand,
		OnBatteryFunc: func() bool { return true },
		Permissions:   []string{node.PermExec, node.PermAgent},
		Enabled:       true,
	})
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
	if err := json.NewDecoder(nodesResp.Body).Decode(&nodesBody); err != nil {
		t.Fatal(err)
	}
	_ = nodesResp.Body.Close()
	if nodesResp.StatusCode != http.StatusOK || len(nodesBody.Nodes) == 0 {
		t.Fatalf("GET /api/nodes failed: code=%d body=%+v", nodesResp.StatusCode, nodesBody)
	}
	var gpuNode map[string]any
	for _, n := range nodesBody.Nodes {
		if n["id"] == "node-gpu-1" {
			gpuNode = n
			break
		}
	}
	if gpuNode == nil {
		t.Fatalf("expected node-gpu-1 in GET /api/nodes, got %+v", nodesBody.Nodes)
	}
	for _, field := range []string{"priorityTier", "priorityWeight", "activeTaskCount", "onBattery", "rttMs"} {
		if _, exists := gpuNode[field]; !exists {
			t.Fatalf("GET /api/nodes missing required telemetry field %q: %+v", field, gpuNode)
		}
	}
	if gpuNode["priorityTier"] != protocol.PeerPriorityOnDemand {
		t.Fatalf("expected initial priorityTier=on_demand, got %v", gpuNode["priorityTier"])
	}

	// Scoped token and restricted device token are rejected on PATCH /api/nodes/{id}.
	scopedPatch := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", scopedTok, `{"priorityTier":"primary"}`)
	_ = scopedPatch.Body.Close()
	if scopedPatch.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for scoped token on PATCH /api/nodes/{id}, got %d", scopedPatch.StatusCode)
	}
	nodeOnlyPatch := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", "node-only-tok", `{"priorityTier":"primary"}`)
	_ = nodeOnlyPatch.Body.Close()
	if nodeOnlyPatch.StatusCode != http.StatusUnauthorized && nodeOnlyPatch.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 401/403 for restricted device token on PATCH /api/nodes/{id}, got %d", nodeOnlyPatch.StatusCode)
	}

	// Unknown node returns 404.
	missingPatch := doReq(http.MethodPatch, "/api/nodes/does-not-exist", "admin-tok", `{"priorityTier":"primary"}`)
	_ = missingPatch.Body.Close()
	if missingPatch.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown node on PATCH /api/nodes/{id}, got %d", missingPatch.StatusCode)
	}

	// Valid remote node PATCH updates live registry priority.
	patchRemote := doReq(http.MethodPatch, "/api/nodes/node-gpu-1", "admin-tok", `{"priorityTier":"primary","priorityWeight":95}`)
	var patchedNode map[string]any
	if err := json.NewDecoder(patchRemote.Body).Decode(&patchedNode); err != nil {
		t.Fatal(err)
	}
	_ = patchRemote.Body.Close()
	if patchRemote.StatusCode != http.StatusOK || patchedNode["priorityTier"] != protocol.PeerPriorityPrimary || int(patchedNode["priorityWeight"].(float64)) != 95 {
		t.Fatalf("unexpected PATCH /api/nodes/node-gpu-1 response: code=%d body=%+v", patchRemote.StatusCode, patchedNode)
	}

	// Valid local node PATCH updates local node priority.
	patchLocal := doReq(http.MethodPatch, "/api/nodes/local", "admin-tok", `{"priorityTier":"standard"}`)
	var patchedLocal hub.NodeSettingsSnapshot
	if err := json.NewDecoder(patchLocal.Body).Decode(&patchedLocal); err != nil {
		t.Fatal(err)
	}
	_ = patchLocal.Body.Close()
	if patchLocal.StatusCode != http.StatusOK || patchedLocal.PriorityTier != protocol.PeerPriorityStandard {
		t.Fatalf("unexpected PATCH /api/nodes/local response: code=%d body=%+v", patchLocal.StatusCode, patchedLocal)
	}
}

func TestTaskPlacementViewHTTPAndSSE(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(sandboxAwareHarness{kind: "claude", supportsNativeSandbox: true})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Node: &config.NodeConfig{
			ID:           "mac-main",
			Name:         "Main Mac",
			PriorityTier: protocol.PeerPriorityPrimary,
		},
		Bots: []config.BotConfig{
			{
				ID:             "dev",
				Name:           "Dev",
				Workspace:      filepath.Join(tmp, "dev"),
				Harness:        "claude",
				PermissionMode: config.PermissionModeAuto,
			},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	// Connect a remote node named "Studio GPU" without an installed claude CLI so targeting it yields split placement.
	remoteAgent := node.NewAgent(node.AgentOptions{
		NodeID:       "gpu-node",
		Name:         "Studio GPU",
		BaseURL:      ts.URL,
		PriorityTier: protocol.PeerPriorityStandard,
		Permissions:  []string{node.PermExec, node.PermFiles},
		Enabled:      true,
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

	// Subscribe to SSE and wait for the ready frame before spawning tasks.
	sseCtx, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sseResp.Body.Close() }()

	type sseMsg struct {
		event string
		data  string
	}
	sseReady := make(chan struct{}, 1)
	sseEvents := make(chan sseMsg, 64)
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

	// Spawn a local task and verify POST, GET list, GET detail, and SSE include human-friendly placement.
	postResp, err := http.Post(ts.URL+"/api/bots/dev/tasks", "application/json", strings.NewReader(`{"title":"Local Check","prompt":"hello","delivery":"silent"}`))
	if err != nil {
		t.Fatal(err)
	}
	var spawned state.BotTask
	if err := json.NewDecoder(postResp.Body).Decode(&spawned); err != nil {
		t.Fatal(err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/bots/dev/tasks failed: %d", postResp.StatusCode)
	}
	if spawned.Placement == nil || spawned.Placement.Mode != "local_same_peer" || spawned.Placement.AgentHostName != "Main Mac" || spawned.Placement.TargetDeviceName != "Main Mac" {
		t.Fatalf("unexpected POST placement: %+v", spawned.Placement)
	}

	// Wait for completion and verify GET /api/tasks/{id} and GET /api/bots/dev/tasks.
	var detail state.BotTask
	waitDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(waitDeadline) {
		getResp, err := http.Get(ts.URL + "/api/tasks/" + spawned.ID)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewDecoder(getResp.Body).Decode(&detail)
		_ = getResp.Body.Close()
		if detail.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if detail.Placement == nil || detail.Placement.AgentHostName != "Main Mac" {
		t.Fatalf("expected placement on GET /api/tasks/{id}, got %+v", detail.Placement)
	}
	rawDetail, _ := json.Marshal(detail.Placement)
	if strings.Contains(strings.ToLower(string(rawDetail)), "brain") || strings.Contains(strings.ToLower(string(rawDetail)), "hands") {
		t.Fatalf("placement JSON must not leak internal Brain/Hands terminology: %s", string(rawDetail))
	}

	listResp, err := http.Get(ts.URL + "/api/bots/dev/tasks")
	if err != nil {
		t.Fatal(err)
	}
	var listedBody struct {
		Tasks []state.BotTask `json:"tasks"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listedBody); err != nil {
		t.Fatal(err)
	}
	_ = listResp.Body.Close()
	if len(listedBody.Tasks) == 0 || listedBody.Tasks[0].Placement == nil || listedBody.Tasks[0].Placement.Mode == "" {
		t.Fatalf("expected placement on GET /api/bots/dev/tasks, got %+v", listedBody.Tasks)
	}

	// Verify SSE carried task_created / task_updated with placement.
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
				if strings.Contains(strings.ToLower(msg.data), "brain") || strings.Contains(strings.ToLower(msg.data), "hands") {
					t.Fatalf("SSE task placement leaked Brain/Hands terminology: %s", msg.data)
				}
				if msg.event == "task_created" {
					sawSSECreated = true
				}
				if msg.event == "task_updated" {
					sawSSEUpdated = true
				}
			}
		case <-sseDeadline:
			t.Fatalf("timed out waiting for SSE task_created/task_updated with placement (created=%v updated=%v)", sawSSECreated, sawSSEUpdated)
		}
	}

	// Spawn a task targeting gpu-node (split execution) and confirm resolved targetDeviceName == "Studio GPU".
	splitResp, err := http.Post(ts.URL+"/api/bots/dev/tasks", "application/json", strings.NewReader(`{"title":"GPU Run","prompt":"check gpu","deviceId":"gpu-node","delivery":"silent"}`))
	if err != nil {
		t.Fatal(err)
	}
	var splitTask state.BotTask
	if err := json.NewDecoder(splitResp.Body).Decode(&splitTask); err != nil {
		t.Fatal(err)
	}
	_ = splitResp.Body.Close()
	if splitResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST split task failed: %d", splitResp.StatusCode)
	}
	if splitTask.Placement == nil ||
		splitTask.Placement.AgentHostName != "Main Mac" ||
		splitTask.Placement.TargetDeviceID != "gpu-node" ||
		splitTask.Placement.TargetDeviceName != "Studio GPU" {
		t.Fatalf("unexpected split task placement: %+v", splitTask.Placement)
	}
}

func TestBotWorkspaceSandboxHTTPRoundTrip(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	if _, _, err := config.EnsureStarterConfig(tmp, "claude"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(tmp, "")
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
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
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. GET /api/settings exposes supportsNativeSandbox on both permissions and permissionCapabilities.
	setRec := doJSON(http.MethodGet, "/api/settings", "")
	if setRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings failed: %d %s", setRec.Code, setRec.Body.String())
	}
	var settingsResp struct {
		Harnesses []struct {
			ID                     string                        `json:"id"`
			Permissions            harness.PermissionCapabilities `json:"permissions"`
			PermissionCapabilities *harness.PermissionCapabilities `json:"permissionCapabilities"`
		} `json:"harnesses"`
	}
	if err := json.Unmarshal(setRec.Body.Bytes(), &settingsResp); err != nil {
		t.Fatal(err)
	}
	var sawClaude, sawOpenCode bool
	for _, hi := range settingsResp.Harnesses {
		if hi.ID == "claude" {
			sawClaude = true
			if !hi.Permissions.SupportsNativeSandbox || hi.PermissionCapabilities == nil || !hi.PermissionCapabilities.SupportsNativeSandbox {
				t.Fatalf("expected claude supportsNativeSandbox=true in both fields, got %+v", hi)
			}
		}
		if hi.ID == "opencode" {
			sawOpenCode = true
			if hi.Permissions.SupportsNativeSandbox || (hi.PermissionCapabilities != nil && hi.PermissionCapabilities.SupportsNativeSandbox) {
				t.Fatalf("expected opencode supportsNativeSandbox=false, got %+v", hi)
			}
		}
	}
	if !sawClaude || !sawOpenCode {
		t.Fatalf("expected both claude and opencode in harnesses: %+v", settingsResp.Harnesses)
	}

	// 2. POST /api/bots rejects workspaceSandbox=true for unsupported harness and accepts for supported harness.
	badCreate := doJSON(http.MethodPost, "/api/bots", `{"id":"bad-sb","name":"Bad SB","harness":"opencode","workspaceSandbox":true}`)
	if badCreate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 creating opencode bot with workspaceSandbox=true, got %d %s", badCreate.Code, badCreate.Body.String())
	}

	okCreate := doJSON(http.MethodPost, "/api/bots", `{"id":"good-sb","name":"Good SB","harness":"claude","workspaceSandbox":true}`)
	if okCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating claude bot with workspaceSandbox=true, got %d %s", okCreate.Code, okCreate.Body.String())
	}
	var created struct {
		ID               string `json:"id"`
		WorkspaceSandbox bool   `json:"workspaceSandbox"`
	}
	if err := json.Unmarshal(okCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID != "good-sb" || !created.WorkspaceSandbox {
		t.Fatalf("expected created bot workspaceSandbox=true, got %+v", created)
	}

	// 3. GET /api/bots round-trips workspaceSandbox=true.
	listRec := doJSON(http.MethodGet, "/api/bots", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bots failed: %d", listRec.Code)
	}
	var botsBody struct {
		Bots []struct {
			ID               string `json:"id"`
			WorkspaceSandbox bool   `json:"workspaceSandbox"`
		} `json:"bots"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &botsBody); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range botsBody.Bots {
		if b.ID == "good-sb" {
			found = true
			if !b.WorkspaceSandbox {
				t.Fatalf("GET /api/bots lost workspaceSandbox=true: %+v", b)
			}
		}
	}
	if !found {
		t.Fatalf("created bot good-sb not returned in GET /api/bots: %+v", botsBody.Bots)
	}

	// 4. POST /api/bots/{id}/validate checks workspaceSandbox compatibility.
	valFail := doJSON(http.MethodPost, "/api/bots/good-sb/validate", `{"harness":"opencode","workspaceSandbox":true}`)
	if valFail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 validating opencode + workspaceSandbox=true, got %d %s", valFail.Code, valFail.Body.String())
	}
	valOK := doJSON(http.MethodPost, "/api/bots/good-sb/validate", `{"harness":"claude","workspaceSandbox":true}`)
	if valOK.Code != http.StatusOK {
		t.Fatalf("expected 200 validating claude + workspaceSandbox=true, got %d %s", valOK.Code, valOK.Body.String())
	}

	// 5. PATCH /api/bots/{id} toggles workspaceSandbox off and back on cleanly.
	patchOff := doJSON(http.MethodPatch, "/api/bots/good-sb", `{"workspaceSandbox":false}`)
	if patchOff.Code != http.StatusOK {
		t.Fatalf("PATCH workspaceSandbox=false failed: %d %s", patchOff.Code, patchOff.Body.String())
	}
	var patched struct {
		WorkspaceSandbox bool `json:"workspaceSandbox"`
	}
	_ = json.Unmarshal(patchOff.Body.Bytes(), &patched)
	if patched.WorkspaceSandbox {
		t.Fatal("expected workspaceSandbox=false after PATCH")
	}

	patchOn := doJSON(http.MethodPatch, "/api/bots/good-sb", `{"workspaceSandbox":true}`)
	if patchOn.Code != http.StatusOK {
		t.Fatalf("PATCH workspaceSandbox=true failed: %d %s", patchOn.Code, patchOn.Body.String())
	}
	_ = json.Unmarshal(patchOn.Body.Bytes(), &patched)
	if !patched.WorkspaceSandbox {
		t.Fatal("expected workspaceSandbox=true after PATCH")
	}
}
