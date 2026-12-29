package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGlobalModelHarnessPureSwitchPreservesPerHarnessModelsHTTP(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(catalogNoopHarness{kind: "claude", models: []string{"sonnet", "opus"}})
	reg.Register(catalogNoopHarness{kind: "codex", models: []string{"gpt-5", "gpt-5-mini"}})
	origDetect := hub.SetHarnessDetectorForTest(func(string) (bool, string) { return true, "/usr/bin/fake" })
	defer origDetect()

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		DefaultHarness: "claude",
		DefaultModel:   "sonnet",
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(tmp, "ws-a"), Harness: "claude", HarnessInherited: true, Model: "sonnet", ModelInherited: true},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "adm-tok"})
	defer s.Shutdown(t.Context())

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer adm-tok")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Pure harness switch claude -> codex backs up claude's "sonnet" into defaultModels["claude"] and clears defaultModel.
	rec := doReq(http.MethodPut, "/api/settings", `{"defaultHarness":"codex"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pure switch to codex failed: %d %s", rec.Code, rec.Body.String())
	}
	dm, per := h.DefaultModelsSnapshot()
	if dm != "" || per["claude"] != "sonnet" {
		t.Fatalf("expected defaultModel=\"\" and defaultModels[claude]=sonnet, got dm=%q per=%v", dm, per)
	}
	b, _ := h.GetBot("assistant")
	if b.Harness != "codex" || b.Model != "" || !b.HarnessInherited || !b.ModelInherited {
		t.Fatalf("assistant did not follow pure switch to codex: %+v", b)
	}

	// 2. Joint save on codex sets gpt-5 for codex without dropping claude's sonnet.
	rec = doReq(http.MethodPut, "/api/settings", `{"defaultHarness":"codex","defaultModel":"gpt-5","defaultModelsPatch":{"codex":"gpt-5"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("joint save codex gpt-5 failed: %d %s", rec.Code, rec.Body.String())
	}
	dm, per = h.DefaultModelsSnapshot()
	if dm != "gpt-5" || per["claude"] != "sonnet" || per["codex"] != "gpt-5" {
		t.Fatalf("unexpected models after codex joint save: dm=%q per=%v", dm, per)
	}

	// 3. Pure switch back codex -> claude restores defaultModel="sonnet" and keeps codex="gpt-5".
	rec = doReq(http.MethodPut, "/api/settings", `{"defaultHarness":"claude"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pure switch back to claude failed: %d %s", rec.Code, rec.Body.String())
	}
	dm, per = h.DefaultModelsSnapshot()
	if dm != "sonnet" || per["claude"] != "sonnet" || per["codex"] != "gpt-5" {
		t.Fatalf("expected round-trip to restore sonnet and preserve codex=gpt-5, got dm=%q per=%v", dm, per)
	}
	b, _ = h.GetBot("assistant")
	if b.Harness != "claude" || b.Model != "sonnet" {
		t.Fatalf("assistant did not restore claude/sonnet: %+v", b)
	}

	// 4. Legacy preExpiryWarmCompact in PUT /api/settings is safely ignored (200) and omitted from response.
	rec = doReq(http.MethodPut, "/api/settings", `{"sessionContext":{"preExpiryWarmCompact":true,"minRotateTokens":30000}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy preExpiryWarmCompact PUT failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "preExpiryWarmCompact") || strings.Contains(rec.Body.String(), "preExpiryWarmHarnesses") {
		t.Fatalf("retired preExpiryWarmCompact leaked in settings response: %s", rec.Body.String())
	}
}

func TestDeviceGatesLocalAndWSNodeAndAuthBoundaries(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "_shared"),
		PrimaryBotID: "chief",
		Node:         &config.NodeConfig{ID: "local-host", Name: "Local Host"},
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "ws-chief"), Harness: "opencode"},
			{ID: "worker", Name: "Worker", Workspace: filepath.Join(tmp, "ws-worker"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	adminTok := "admin-gates-tok"
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminTok})
	defer s.Shutdown(t.Context())
	ts := httptest.NewServer(s.srv.Handler)
	defer ts.Close()

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	chiefTok := h.GetOrIssueBotToken("chief")
	workerTok := h.GetOrIssueBotToken("worker")

	// 1. Auth boundaries: neither Chief nor regular scoped bot can mutate device gates or global coordinatorCanApprove.
	for _, tc := range []struct {
		name, tok, method, path, body, wantCode string
	}{
		{"chief settings maxPermissionMode", chiefTok, http.MethodPut, "/api/settings", `{"node":{"maxPermissionMode":"ask"}}`, "device_gate_admin_required"},
		{"chief settings permissions", chiefTok, http.MethodPut, "/api/settings", `{"node":{"permissions":["agent"]}}`, "device_gate_admin_required"},
		{"chief settings desktop", chiefTok, http.MethodPut, "/api/settings", `{"desktop":{"allowPeerControl":false}}`, "device_gate_admin_required"},
		{"chief settings intranet", chiefTok, http.MethodPut, "/api/settings", `{"intranet":{"allowPeerAccess":false}}`, "device_gate_admin_required"},
		{"chief settings coordinatorCanApprove", chiefTok, http.MethodPut, "/api/settings", `{"coordinatorCanApprove":true}`, "approval_permission_required"},
		{"worker patch cluster host", workerTok, http.MethodPatch, "/api/cluster/hosts/local", `{"maxPermissionMode":"plan"}`, "scoped_forbidden"},
		{"chief patch cluster host", chiefTok, http.MethodPatch, "/api/cluster/hosts/local", `{"priorityTier":"client_only"}`, "device_gate_admin_required"},
	} {
		rec := doReq(tc.method, tc.path, tc.tok, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status=%d body=%s, want 403", tc.name, rec.Code, rec.Body.String())
		}
		var errBody map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["code"] != tc.wantCode {
			t.Fatalf("%s: code=%v, want %q (body=%s)", tc.name, errBody["code"], tc.wantCode, rec.Body.String())
		}
	}

	// 2. Admin can read default canonical permissions and update local gates (including client_only -> standard recovery and [] empty permissions).
	getRec := doReq(http.MethodGet, "/api/settings", adminTok, "")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings: %d %s", getRec.Code, getRec.Body.String())
	}
	var setResp struct {
		Node struct {
			Permissions         []string `json:"permissions"`
			PermissionsExplicit bool     `json:"permissionsExplicit"`
			MaxPermissionMode   string   `json:"maxPermissionMode"`
			PriorityTier        string   `json:"priorityTier"`
		} `json:"node"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &setResp); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if setResp.Node.PermissionsExplicit || !slices.Equal(setResp.Node.Permissions, []string{"agent", "exec", "files", "desktop"}) || setResp.Node.MaxPermissionMode != "" {
		t.Fatalf("unexpected default node settings: %+v", setResp.Node)
	}

	patchRec := doReq(http.MethodPatch, "/api/cluster/hosts/local", adminTok, `{"priorityTier":"client_only","permissions":[],"maxPermissionMode":"ask","allowPeerView":false,"allowPeerIntranet":false}`)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH local host gates: %d %s", patchRec.Code, patchRec.Body.String())
	}
	ns := h.NodeSettings()
	if ns.PriorityTier != protocol.PeerPriorityClientOnly || !ns.PermissionsExplicit || len(ns.Permissions) != 0 || ns.MaxPermissionMode != config.PermissionModeAsk {
		t.Fatalf("local node settings not updated: %+v", ns)
	}
	// Verify local host is immediately recoverable from client_only back to standard + subset perms + auto (cleared ceiling).
	recoverRec := doReq(http.MethodPatch, "/api/cluster/hosts/local", adminTok, `{"priorityTier":"standard","permissions":["agent","files"],"maxPermissionMode":"auto"}`)
	if recoverRec.Code != http.StatusOK {
		t.Fatalf("recover local host from client_only: %d %s", recoverRec.Code, recoverRec.Body.String())
	}
	ns = h.NodeSettings()
	if ns.PriorityTier != protocol.PeerPriorityStandard || !slices.Equal(ns.Permissions, []string{"agent", "files"}) || ns.MaxPermissionMode != "" {
		t.Fatalf("local node recovery mismatch: %+v", ns)
	}
	// Verify GET /api/cluster/status exposes maxPermissionMode & explicit permissions on self host.
	_ = doReq(http.MethodPatch, "/api/cluster/hosts/local", adminTok, `{"maxPermissionMode":"plan"}`)
	clusterRec := doReq(http.MethodGet, "/api/cluster/status", adminTok, "")
	if clusterRec.Code != http.StatusOK {
		t.Fatalf("GET /api/cluster/status: %d %s", clusterRec.Code, clusterRec.Body.String())
	}
	var cs struct {
		Hosts []struct {
			IsSelf            bool      `json:"isSelf"`
			MaxPermissionMode string    `json:"maxPermissionMode"`
			Permissions       *[]string `json:"permissions"`
		} `json:"hosts"`
		Peers []struct {
			IsSelf            bool     `json:"isSelf"`
			MaxPermissionMode string   `json:"maxPermissionMode"`
			Permissions       []string `json:"permissions"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(clusterRec.Body.Bytes(), &cs); err != nil {
		t.Fatalf("decode cluster status: %v", err)
	}
	if len(cs.Hosts) == 0 || cs.Hosts[0].MaxPermissionMode != config.PermissionModePlan || cs.Hosts[0].Permissions == nil || !slices.Equal(*cs.Hosts[0].Permissions, []string{"agent", "files"}) {
		t.Fatalf("cluster hosts missing gates: %+v", cs.Hosts)
	}
	if len(cs.Peers) == 0 || cs.Peers[0].MaxPermissionMode != config.PermissionModePlan || !slices.Equal(cs.Peers[0].Permissions, []string{"agent", "files"}) {
		t.Fatalf("cluster peers missing gates: %+v", cs.Peers)
	}

	// 3. Connected WS Thin Node supports live remote gate updates via FrameNodeConfigUpdate.
	cfgUpdatedCh := make(chan struct{}, 4)
	wsAgent := node.NewAgent(node.AgentOptions{
		NodeID:            "thin-ws-1",
		Name:              "Thin WS",
		BaseURL:           ts.URL,
		Token:             adminTok,
		Permissions:       []string{node.PermAgent, node.PermExec},
		MaxPermissionMode: "",
		Enabled:           true,
		OnConfigChanged: func(tier string, weight int, perms []string, maxPerm string) {
			select {
			case cfgUpdatedCh <- struct{}{}:
			default:
			}
		},
	})
	defer wsAgent.Close()

	// Wait for thin-ws-1 to connect via WS.
	pollUntil := func(timeout time.Duration, label string, cond func() bool) {
		t.Helper()
		if cond() {
			return
		}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		for {
			select {
			case <-ticker.C:
				if cond() {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for %s", label)
			}
		}
	}
	pollUntil(3*time.Second, "thin-ws-1 WS connection with CapNodeConfigUpdate", func() bool {
		info, ok := s.nodes().Get("thin-ws-1")
		return ok && info.Connected && slices.Contains(info.Capabilities, protocol.CapNodeConfigUpdate)
	})

	updNodeRec := doReq(http.MethodPatch, "/api/nodes/thin-ws-1", adminTok, `{"priorityTier":"on_demand","permissions":["agent","files"],"maxPermissionMode":"ask"}`)
	if updNodeRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/nodes/thin-ws-1 failed: %d %s", updNodeRec.Code, updNodeRec.Body.String())
	}
	select {
	case <-cfgUpdatedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for thin-ws-1 agent to receive FrameNodeConfigUpdate")
	}
	st := wsAgent.Status()
	if st.PriorityTier != protocol.PeerPriorityOnDemand || st.MaxPermissionMode != config.PermissionModeAsk || !slices.Equal(st.Permissions, []string{node.PermFiles, node.PermAgent}) {
		t.Fatalf("thin-ws-1 agent state did not update live: %+v", st)
	}

	// 4. Legacy thin node WITHOUT CapNodeConfigUpdate returns 400 unsupported_remote_gate_update (never silent fake success).
	legacyDone := make(chan struct{})
	go func() {
		defer close(legacyDone)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, _ = s.nodes().Poll(ctx, node.PollRequest{
			ID:          "legacy-poll-1",
			Name:        "Legacy Poll",
			Permissions: []string{node.PermAgent},
		}, 50*time.Millisecond)
	}()
	pollUntil(3*time.Second, "legacy-poll-1 registration", func() bool {
		_, ok := s.nodes().Get("legacy-poll-1")
		return ok
	})
	unsupRec := doReq(http.MethodPatch, "/api/nodes/legacy-poll-1", adminTok, `{"maxPermissionMode":"ask"}`)
	if unsupRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported legacy node gate update, got %d %s", unsupRec.Code, unsupRec.Body.String())
	}
	var unsupBody map[string]any
	if err := json.Unmarshal(unsupRec.Body.Bytes(), &unsupBody); err != nil || unsupBody["code"] != "unsupported_remote_gate_update" {
		t.Fatalf("expected code=unsupported_remote_gate_update, got %s", unsupRec.Body.String())
	}
	<-legacyDone
}

func TestPermissionClampStructuredEventsParentMeshAndWSNode(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		Bots: []config.BotConfig{
			{ID: "coder", Name: "Coder", Workspace: filepath.Join(tmp, "ws-coder"), Harness: "opencode", PermissionMode: config.PermissionModeAuto},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	adminTok := "admin-clamp-tok"
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminTok})
	defer s.Shutdown(t.Context())
	ts := httptest.NewServer(s.srv.Handler)
	defer ts.Close()

	// 1. Parent task ceiling clamp via POST /api/tasks.
	parentTask, err := store.CreateBotTask(state.BotTask{
		ID:             "tsk_parent_ask",
		BotID:          "coder",
		Kind:           state.TaskKindWorker,
		Prompt:         "parent",
		Status:         state.TaskStatusRunning,
		PermissionMode: config.PermissionModeAsk,
	})
	if err != nil {
		t.Fatalf("CreateBotTask parent: %v", err)
	}
	subTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "coder", TaskID: parentTask.ID})
	req := httptest.NewRequest(http.MethodPost, "/api/bots/coder/tasks", bytes.NewBufferString(`{"prompt":"child work","permissionMode":"auto","delivery":"wake"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+subTok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("child POST /api/tasks failed: %d %s", rec.Code, rec.Body.String())
	}
	var createdTask state.BotTask
	if err := json.Unmarshal(rec.Body.Bytes(), &createdTask); err != nil {
		t.Fatalf("decode child task: %v", err)
	}
	if createdTask.PermissionMode != config.PermissionModeAsk || createdTask.PermissionClamp == nil ||
		createdTask.PermissionClamp.RequestedMode != config.PermissionModeAuto ||
		createdTask.PermissionClamp.EffectiveMode != config.PermissionModeAsk ||
		createdTask.PermissionClamp.CeilingMode != config.PermissionModeAsk ||
		createdTask.PermissionClamp.Reason != execplane.PermissionClampReasonParentCeiling {
		t.Fatalf("unexpected parent ceiling clamp on child task: %+v", createdTask)
	}
	evts, err := store.ListBotTaskEvents(createdTask.ID, 0, 50)
	if err != nil {
		t.Fatalf("ListBotTaskEvents: %v", err)
	}
	foundClampEvt := false
	for _, ev := range evts {
		if ev.EventType == state.TaskEventPermissionClamped {
			foundClampEvt = true
			break
		}
	}
	if !foundClampEvt {
		t.Fatalf("expected permission_clamped event in child task events, got %+v", evts)
	}

	// 2. Legacy WS Thin Node ceiling clamp emits AgentEventPermissionClamped -> persisted on BotTask & task_events.
	wsReg := harness.NewRegistry()
	wsReg.Register(noopHarness{kind: "opencode"})
	wsAgent := node.NewAgent(node.AgentOptions{
		NodeID:            "node-plan-cap",
		Name:              "Plan Capped Box",
		BaseURL:           ts.URL,
		Token:             adminTok,
		Permissions:       []string{node.PermAgent, node.PermExec, node.PermFiles},
		MaxPermissionMode: config.PermissionModePlan,
		HarnessRegistry:   wsReg,
		Enabled:           true,
	})
	defer wsAgent.Close()

	{
		ticker := time.NewTicker(10 * time.Millisecond)
		timer := time.NewTimer(3 * time.Second)
		for {
			if info, ok := s.nodes().Get("node-plan-cap"); ok && info.Connected {
				break
			}
			select {
			case <-ticker.C:
			case <-timer.C:
				ticker.Stop()
				timer.Stop()
				t.Fatal("timed out waiting for node-plan-cap WS connection")
			}
		}
		ticker.Stop()
		timer.Stop()
	}

	doneCh := make(chan state.BotTask, 1)
	spawned, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{
		BotID:          "coder",
		Prompt:         "run on plan-capped node",
		DeviceID:       "node-plan-cap",
		PermissionMode: config.PermissionModeAuto,
		OnFinished: func(tk state.BotTask) {
			select {
			case doneCh <- tk:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("SpawnTask on node-plan-cap: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for WS node task completion")
	}
	finalTask, ok, err := store.GetBotTask(spawned.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask(%s): ok=%v err=%v", spawned.ID, ok, err)
	}
	if finalTask.PermissionMode != config.PermissionModePlan || finalTask.PermissionClamp == nil ||
		finalTask.PermissionClamp.RequestedMode != config.PermissionModeAuto ||
		finalTask.PermissionClamp.EffectiveMode != config.PermissionModePlan ||
		finalTask.PermissionClamp.CeilingMode != config.PermissionModePlan ||
		finalTask.PermissionClamp.DeviceID != "node-plan-cap" ||
		finalTask.PermissionClamp.Reason != execplane.PermissionClampReasonDeviceCeiling {
		t.Fatalf("unexpected WS node clamp metadata: mode=%q clamp=%+v", finalTask.PermissionMode, finalTask.PermissionClamp)
	}
	wsEvts, err := store.ListBotTaskEvents(spawned.ID, 0, 50)
	if err != nil {
		t.Fatalf("ListBotTaskEvents ws: %v", err)
	}
	foundWSClamp := false
	for _, ev := range wsEvts {
		if ev.EventType == state.TaskEventPermissionClamped {
			foundWSClamp = true
			break
		}
	}
	if !foundWSClamp {
		t.Fatalf("expected permission_clamped event on WS node task, got %+v", wsEvts)
	}
}

func TestCoordinatorCanApproveHTTPAndLiveMCPDiscovery(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    filepath.Join(tmp, "_shared"),
		PrimaryBotID: "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: filepath.Join(tmp, "ws-chief"), Harness: "opencode", PermissionMode: config.PermissionModeAsk},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	adminTok := "admin-coord-tok"
	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: adminTok})
	defer s.Shutdown(t.Context())
	ts := httptest.NewServer(s.srv.Handler)
	defer ts.Close()

	chiefTok := h.GetOrIssueBotToken("chief")

	// Spawn a pending subtask approval owned by chief.
	subTask, err := store.CreateBotTask(state.BotTask{
		ID:     "tsk_sub_apr_1",
		BotID:  "chief",
		Kind:   state.TaskKindWorker,
		Prompt: "subtask",
		Status: state.TaskStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	aprResCh := make(chan harness.PermissionResponse, 1)
	go func() {
		resp, _ := h.RequestApprovalForTask(context.Background(), cfg.Bots[0], subTask.ID, "local", config.PermissionModeAsk, harness.PermissionRequest{
			ToolName: "bash",
			Summary:  "run ls",
		})
		aprResCh <- resp
	}()
	var aprID string
	{
		ticker := time.NewTicker(5 * time.Millisecond)
		timer := time.NewTimer(3 * time.Second)
		for aprID == "" {
			if items := h.ListApprovals("chief"); len(items) > 0 {
				aprID = items[0].ID
				break
			}
			select {
			case <-ticker.C:
			case <-timer.C:
				ticker.Stop()
				timer.Stop()
				t.Fatal("timed out waiting for pending approval")
			}
		}
		ticker.Stop()
		timer.Stop()
	}

	// Build a single long-lived MCP server for chief (same process across toggle!).
	mcpSrv := mcp.NewServerWithOptions(mcp.ServerOptions{
		HubURL:    ts.URL,
		SelfBotID: "chief",
		Token:     chiefTok,
		Toolset:   mcp.ToolsetCore,
		Cwd:       tmp,
	})
	defer func() { _ = mcpSrv.Close() }()

	// 1. While global coordinatorCanApprove is false:
	//    - discover_tools MUST NOT expose task_approve
	//    - POST /api/approvals/{id}/reply as Chief MUST fail with 403
	outOff, isErr := mcpSrv.CallToolDirect(context.Background(), "discover_tools", json.RawMessage(`{"query":"task_approve"}`))
	if isErr {
		t.Fatalf("discover_tools failed: %s", outOff)
	}
	if strings.Contains(outOff, `"task_approve"`) {
		t.Fatalf("task_approve must be hidden from discover_tools while coordinatorCanApprove=false: %s", outOff)
	}
	reqForb := httptest.NewRequest(http.MethodPost, "/api/approvals/"+aprID+"/reply", bytes.NewBufferString(`{"decision":"allow_once"}`))
	reqForb.Host = "127.0.0.1:3789"
	reqForb.Header.Set("Authorization", "Bearer "+chiefTok)
	reqForb.Header.Set("Content-Type", "application/json")
	recForb := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recForb, reqForb)
	if recForb.Code != http.StatusForbidden {
		t.Fatalf("chief approval while coordinatorCanApprove=false = %d %s, want 403", recForb.Code, recForb.Body.String())
	}

	// 2. Admin enables global coordinatorCanApprove=true via PUT /api/settings.
	reqOn := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewBufferString(`{"coordinatorCanApprove":true}`))
	reqOn.Host = "127.0.0.1:3789"
	reqOn.Header.Set("Authorization", "Bearer "+adminTok)
	reqOn.Header.Set("Content-Type", "application/json")
	recOn := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recOn, reqOn)
	if recOn.Code != http.StatusOK {
		t.Fatalf("admin PUT /api/settings coordinatorCanApprove=true failed: %d %s", recOn.Code, recOn.Body.String())
	}

	// 3. Same live MCP server now discovers task_approve immediately, AND Chief can approve its own subtask with allow_once!
	outOn, isErr := mcpSrv.CallToolDirect(context.Background(), "discover_tools", json.RawMessage(`{"query":"task_approve"}`))
	if isErr {
		t.Fatalf("discover_tools after enable failed: %s", outOn)
	}
	if !strings.Contains(outOn, `"task_approve"`) {
		t.Fatalf("expected task_approve discoverable immediately after enabling coordinatorCanApprove, got: %s", outOn)
	}
	reqAllow := httptest.NewRequest(http.MethodPost, "/api/approvals/"+aprID+"/reply", bytes.NewBufferString(`{"decision":"allow_once"}`))
	reqAllow.Host = "127.0.0.1:3789"
	reqAllow.Header.Set("Authorization", "Bearer "+chiefTok)
	reqAllow.Header.Set("Content-Type", "application/json")
	recAllow := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recAllow, reqAllow)
	if recAllow.Code != http.StatusOK {
		t.Fatalf("chief approval after enabling coordinatorCanApprove = %d %s, want 200", recAllow.Code, recAllow.Body.String())
	}
	select {
	case resp := <-aprResCh:
		if resp.Decision != "allow_once" {
			t.Fatalf("expected allow_once, got %+v", resp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for approval response")
	}
}
