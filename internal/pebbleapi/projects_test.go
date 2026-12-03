package pebbleapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"bot-hub/internal/project"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }

func TestProjectClientMethodsAndPayloads(t *testing.T) {
	t.Parallel()

	var (
		gotAdd      map[string]any
		gotPatch    map[string]any
		gotAttach   map[string]any
		gotCheckout map[string]any
		gotSync     map[string]any
		deleteCalls []string
		logQuery    string
		diffQuery   string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-admin" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_, _ = w.Write([]byte(`{"projects":[{"config":{"id":"pebble-app","name":"Pebble App"},"mounts":[{"nodeId":"macbook","online":true,"syncEnabled":true}]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app":
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app","name":"Pebble App"},"mounts":[],"mirror":{"projectId":"pebble-app","exists":true,"nodes":[]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects":
			_ = json.NewDecoder(r.Body).Decode(&gotAdd)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app","name":"Pebble App"},"mounts":[]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/projects/pebble-app":
			_ = json.NewDecoder(r.Body).Decode(&gotPatch)
			_, _ = w.Write([]byte(`{"config":{"id":"pebble-app","name":"Renamed"},"mounts":[]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/projects/pebble-app":
			deleteCalls = append(deleteCalls, r.URL.RawQuery)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/attach":
			_ = json.NewDecoder(r.Body).Decode(&gotAttach)
			_, _ = w.Write([]byte(`{"attached":true,"workspaceId":"ws-1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/checkout":
			_ = json.NewDecoder(r.Body).Decode(&gotCheckout)
			_, _ = w.Write([]byte(`{"targetDir":"/srv/code/pebble-app","clonedFrom":"relay","currentBranch":"feat/sync","workspaceId":"ws-2"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/projects/pebble-app/sync":
			_ = json.NewDecoder(r.Body).Decode(&gotSync)
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","nodes":[{"nodeId":"macbook","ok":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/status":
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","exists":true,"defaultBranch":"main","nodes":[{"nodeId":"macbook","branches":[{"name":"main","fullRef":"refs/nodes/macbook/heads/main","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","shortSha":"aaaaaaa"}]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/log":
			logQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"projectId":"pebble-app","ref":"refs/nodes/macbook/heads/main","commits":[{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","shortSha":"aaaaaaa","subject":"init"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects/pebble-app/diff":
			diffQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"from":"refs/upstream/heads/main","to":"refs/nodes/macbook/heads/main","files":[{"path":"README.md","status":"M"}],"patch":"diff --git a/README.md b/README.md"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(Options{
		HubURL: srv.URL,
		Token:  "tok-admin",
	})
	ctx := context.Background()

	// ListProjects
	raw, err := c.ListProjects(ctx)
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	var listResp ProjectListResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Projects) != 1 || listResp.Projects[0].Config.ID != "pebble-app" {
		t.Fatalf("unexpected ListProjects response: %s (err=%v)", string(raw), err)
	}

	// GetProject
	raw, err = c.GetProject(ctx, "pebble-app")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	var projView ProjectView
	if err := json.Unmarshal(raw, &projView); err != nil || projView.Mirror == nil || !projView.Mirror.Exists {
		t.Fatalf("unexpected GetProject response: %s (err=%v)", string(raw), err)
	}

	// AddProject
	_, err = c.AddProject(ctx, ProjectAddRequest{
		ID:            "pebble-app",
		Name:          "Pebble App",
		Description:   "Cross-node sync",
		DefaultBranch: "main",
		Relay: &project.RelayConfig{
			Mode:         project.RelayModeExternal,
			URL:          "https://git.example.com/org/pebble.git",
			RefNamespace: "refs/heads/pebble",
			CredEnvVar:   "GITEA_TOKEN",
		},
		Upstream: &project.UpstreamConfig{
			URL:         "https://github.com/org/pebble-app.git",
			MirrorFetch: boolPtr(true),
			IntervalSec: 300,
			CredEnvVar:  "GITHUB_TOKEN",
		},
		Sync: &project.SyncPolicy{
			AutoPush:        boolPtr(true),
			AutoFetch:       boolPtr(false),
			IntervalSec:     45,
			ShadowWIP:       true,
			AutoFastForward: project.AutoFFNonCurrent,
		},
		InitialMount: &ProjectInitialMount{
			NodeID: "local",
			Path:   "/Users/alice/code/pebble-app",
		},
	})
	if err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	if gotAdd["id"] != "pebble-app" || gotAdd["name"] != "Pebble App" {
		t.Fatalf("unexpected AddProject top-level payload: %#v", gotAdd)
	}
	relayMap, _ := gotAdd["relay"].(map[string]any)
	if relayMap["mode"] != "external" || relayMap["refNamespace"] != "refs/heads/pebble" || relayMap["credEnvVar"] != "GITEA_TOKEN" {
		t.Fatalf("unexpected AddProject relay: %#v", relayMap)
	}
	upstreamMap, _ := gotAdd["upstream"].(map[string]any)
	if upstreamMap["url"] != "https://github.com/org/pebble-app.git" || upstreamMap["credEnvVar"] != "GITHUB_TOKEN" {
		t.Fatalf("unexpected AddProject upstream: %#v", upstreamMap)
	}
	syncMap, _ := gotAdd["sync"].(map[string]any)
	if syncMap["autoFetch"] != false || syncMap["shadowWip"] != true || syncMap["autoFastForward"] != "non_current" {
		t.Fatalf("unexpected AddProject sync: %#v", syncMap)
	}
	mountMap, _ := gotAdd["initialMount"].(map[string]any)
	if mountMap["nodeId"] != "local" || mountMap["path"] != "/Users/alice/code/pebble-app" {
		t.Fatalf("unexpected AddProject initialMount: %#v", mountMap)
	}

	// UpdateProject (partial patch preserves explicit false/empty values and omits untouched groups)
	_, err = c.UpdateProject(ctx, "pebble-app", ProjectUpdateRequest{
		Name: strPtr("Renamed"),
		Sync: &ProjectSyncPatch{
			ShadowWIP:   boolPtr(false),
			IntervalSec: intPtr(120),
		},
	})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if gotPatch["name"] != "Renamed" {
		t.Fatalf("unexpected patch name: %#v", gotPatch)
	}
	if _, hasRelay := gotPatch["relay"]; hasRelay {
		t.Fatalf("expected relay to be omitted in partial patch: %#v", gotPatch)
	}
	patchSync, _ := gotPatch["sync"].(map[string]any)
	if v, ok := patchSync["shadowWip"]; !ok || v != false {
		t.Fatalf("expected explicit shadowWip=false in patch: %#v", patchSync)
	}
	if patchSync["intervalSec"] != float64(120) {
		t.Fatalf("expected intervalSec=120 in patch: %#v", patchSync)
	}

	// RemoveProject (with and without deleteMirror)
	if _, err := c.RemoveProject(ctx, "pebble-app", false); err != nil {
		t.Fatalf("RemoveProject(false): %v", err)
	}
	if _, err := c.RemoveProject(ctx, "pebble-app", true); err != nil {
		t.Fatalf("RemoveProject(true): %v", err)
	}
	if len(deleteCalls) != 2 || deleteCalls[0] != "" || deleteCalls[1] != "deleteMirror=true" {
		t.Fatalf("unexpected delete queries: %#v", deleteCalls)
	}

	// AttachProject
	_, err = c.AttachProject(ctx, "pebble-app", ProjectAttachRequest{
		NodeID:          "macbook",
		WorkspaceID:     "ws-1",
		Path:            "/Users/alice/code/pebble-app",
		SyncEnabled:     boolPtr(true),
		AutoFastForward: project.AutoFFOff,
		ShadowWIP:       boolPtr(false),
	})
	if err != nil {
		t.Fatalf("AttachProject: %v", err)
	}
	if gotAttach["nodeId"] != "macbook" || gotAttach["workspaceId"] != "ws-1" || gotAttach["shadowWip"] != false {
		t.Fatalf("unexpected attach payload: %#v", gotAttach)
	}

	// CheckoutProject
	raw, err = c.CheckoutProject(ctx, "pebble-app", ProjectCheckoutRequest{
		NodeID:            "linux-box",
		TargetDir:         "/srv/code/pebble-app",
		WorkspaceName:     "pebble-app",
		FromRef:           "refs/nodes/macbook/heads/feat/sync",
		Branch:            "feat/sync",
		AllowUpstream:     boolPtr(false),
		RegisterWorkspace: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("CheckoutProject: %v", err)
	}
	if gotCheckout["nodeId"] != "linux-box" || gotCheckout["targetDir"] != "/srv/code/pebble-app" || gotCheckout["allowUpstream"] != false {
		t.Fatalf("unexpected checkout payload: %#v", gotCheckout)
	}
	var coResp ProjectCheckoutResponse
	if err := json.Unmarshal(raw, &coResp); err != nil || coResp.WorkspaceID != "ws-2" || coResp.CurrentBranch != "feat/sync" || coResp.ClonedFrom != "relay" {
		t.Fatalf("unexpected CheckoutProject response: %s (err=%v)", string(raw), err)
	}

	// SyncProject
	raw, err = c.SyncProject(ctx, "pebble-app", ProjectSyncRequest{
		NodeIDs:         []string{"macbook", "linux-box"},
		Direction:       "fetch",
		FetchUpstream:   boolPtr(false),
		AutoFastForward: project.AutoFFCleanCurrent,
	})
	if err != nil {
		t.Fatalf("SyncProject: %v", err)
	}
	if gotSync["direction"] != "fetch" || gotSync["fetchUpstream"] != false || gotSync["autoFastForward"] != "clean_current" {
		t.Fatalf("unexpected sync payload: %#v", gotSync)
	}
	var syncResp ProjectSyncResponse
	if err := json.Unmarshal(raw, &syncResp); err != nil || syncResp.ProjectID != "pebble-app" || len(syncResp.Nodes) != 1 {
		t.Fatalf("unexpected SyncProject response: %s (err=%v)", string(raw), err)
	}

	// GetProjectStatus
	raw, err = c.GetProjectStatus(ctx, "pebble-app")
	if err != nil {
		t.Fatalf("GetProjectStatus: %v", err)
	}
	var st project.MirrorStatus
	if err := json.Unmarshal(raw, &st); err != nil || !st.Exists || len(st.Nodes) != 1 {
		t.Fatalf("unexpected GetProjectStatus response: %s (err=%v)", string(raw), err)
	}

	// GetProjectLog
	raw, err = c.GetProjectLog(ctx, "pebble-app", ProjectLogRequest{
		Ref:   "refs/nodes/macbook/heads/main",
		Limit: 15,
	})
	if err != nil {
		t.Fatalf("GetProjectLog: %v", err)
	}
	if !strings.Contains(logQuery, "limit=15") || !strings.Contains(logQuery, "ref=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain") {
		t.Fatalf("unexpected log query: %q", logQuery)
	}
	var logResp ProjectLogResponse
	if err := json.Unmarshal(raw, &logResp); err != nil || len(logResp.Commits) != 1 {
		t.Fatalf("unexpected GetProjectLog response: %s (err=%v)", string(raw), err)
	}

	// GetProjectDiff
	raw, err = c.GetProjectDiff(ctx, "pebble-app", ProjectDiffRequest{
		From:     "refs/upstream/heads/main",
		To:       "refs/nodes/macbook/heads/main",
		MaxBytes: 65536,
	})
	if err != nil {
		t.Fatalf("GetProjectDiff: %v", err)
	}
	if !strings.Contains(diffQuery, "maxBytes=65536") || !strings.Contains(diffQuery, "from=refs%2Fupstream%2Fheads%2Fmain") || !strings.Contains(diffQuery, "to=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain") {
		t.Fatalf("unexpected diff query: %q", diffQuery)
	}
	var diffResp project.DiffResult
	if err := json.Unmarshal(raw, &diffResp); err != nil || len(diffResp.Files) != 1 {
		t.Fatalf("unexpected GetProjectDiff response: %s (err=%v)", string(raw), err)
	}
}

func TestProjectClientValidationAndComputerUseDenial(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	ctx := context.Background()

	// 1. Computer-use role must deny all project client methods without making any HTTP call.
	cu := NewClient(Options{
		HubURL: srv.URL,
		BotID:  "worker",
		Role:   RoleComputerUse,
		Token:  ScopedTokenPrefix + "cu",
	})
	if _, err := cu.ListProjects(ctx); err == nil {
		t.Fatal("expected computer_use to deny ListProjects")
	}
	if _, err := cu.GetProject(ctx, "p"); err == nil {
		t.Fatal("expected computer_use to deny GetProject")
	}
	if _, err := cu.AddProject(ctx, ProjectAddRequest{ID: "p"}); err == nil {
		t.Fatal("expected computer_use to deny AddProject")
	}
	if _, err := cu.UpdateProject(ctx, "p", ProjectUpdateRequest{Name: strPtr("x")}); err == nil {
		t.Fatal("expected computer_use to deny UpdateProject")
	}
	if _, err := cu.RemoveProject(ctx, "p", false); err == nil {
		t.Fatal("expected computer_use to deny RemoveProject")
	}
	if _, err := cu.AttachProject(ctx, "p", ProjectAttachRequest{Path: "/tmp/p"}); err == nil {
		t.Fatal("expected computer_use to deny AttachProject")
	}
	if _, err := cu.CheckoutProject(ctx, "p", ProjectCheckoutRequest{TargetDir: "/tmp/p"}); err == nil {
		t.Fatal("expected computer_use to deny CheckoutProject")
	}
	if _, err := cu.SyncProject(ctx, "p", ProjectSyncRequest{}); err == nil {
		t.Fatal("expected computer_use to deny SyncProject")
	}
	if _, err := cu.GetProjectStatus(ctx, "p"); err == nil {
		t.Fatal("expected computer_use to deny GetProjectStatus")
	}
	if _, err := cu.GetProjectLog(ctx, "p", ProjectLogRequest{Ref: "refs/heads/main"}); err == nil {
		t.Fatal("expected computer_use to deny GetProjectLog")
	}
	if _, err := cu.GetProjectDiff(ctx, "p", ProjectDiffRequest{From: "a", To: "b"}); err == nil {
		t.Fatal("expected computer_use to deny GetProjectDiff")
	}

	// 2. Client-side validation rejects missing required fields without hitting the server.
	admin := NewClient(Options{HubURL: srv.URL, Token: "tok-admin"})
	if _, err := admin.GetProject(ctx, ""); err == nil {
		t.Fatal("expected error on empty project ID")
	}
	if _, err := admin.AddProject(ctx, ProjectAddRequest{}); err == nil {
		t.Fatal("expected error on empty AddProject ID")
	}
	if _, err := admin.UpdateProject(ctx, "p", ProjectUpdateRequest{}); err == nil {
		t.Fatal("expected error on empty UpdateProject patch")
	}
	if _, err := admin.AttachProject(ctx, "p", ProjectAttachRequest{NodeID: "mac"}); err == nil {
		t.Fatal("expected error when both workspaceId and path are empty")
	}
	if _, err := admin.CheckoutProject(ctx, "p", ProjectCheckoutRequest{}); err == nil {
		t.Fatal("expected error when targetDir is empty")
	}
	if _, err := admin.SyncProject(ctx, "p", ProjectSyncRequest{Direction: "sideways"}); err == nil {
		t.Fatal("expected error on invalid sync direction")
	}
	if _, err := admin.SyncProject(ctx, "p", ProjectSyncRequest{AutoFastForward: "force"}); err == nil {
		t.Fatal("expected error on invalid autoFastForward")
	}
	if _, err := admin.GetProjectLog(ctx, "p", ProjectLogRequest{}); err == nil {
		t.Fatal("expected error when log ref is empty")
	}
	if _, err := admin.GetProjectDiff(ctx, "p", ProjectDiffRequest{From: "a"}); err == nil {
		t.Fatal("expected error when diff to ref is empty")
	}

	if got := hits.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP hits for denied/invalid calls, got %d", got)
	}
}

func TestTaskSpawnAndRippleAddIncludeProjectAndFromRef(t *testing.T) {
	t.Parallel()

	var (
		gotTaskBody   map[string]any
		gotRippleBody map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/coder/tasks":
			_ = json.NewDecoder(r.Body).Decode(&gotTaskBody)
			_, _ = w.Write([]byte(`{"id":"tsk_1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/ripples/rpl_1/members":
			_ = json.NewDecoder(r.Body).Decode(&gotRippleBody)
			_, _ = w.Write([]byte(`{"members":[{"alias":"worker"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(Options{HubURL: srv.URL, BotID: "coder", Token: "tok"})
	ctx := context.Background()

	if _, err := c.SpawnTask(ctx, TaskSpawnRequest{
		Prompt:    "continue feature work",
		DeviceID:  "linux-box",
		ProjectID: "pebble-app",
		FromRef:   "refs/nodes/macbook/heads/feat/sync",
		Isolation: "worktree",
	}); err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	if gotTaskBody["projectId"] != "pebble-app" || gotTaskBody["fromRef"] != "refs/nodes/macbook/heads/feat/sync" {
		t.Fatalf("unexpected SpawnTask payload: %#v", gotTaskBody)
	}

	if _, err := c.AddRippleMembers(ctx, RippleAddMembersRequest{
		RippleID:  "rpl_1",
		Alias:     "worker",
		Brief:     "implement handler",
		DeviceID:  "linux-box",
		ProjectID: "pebble-app",
		FromRef:   "refs/nodes/macbook/heads/feat/sync",
		Isolation: "worktree",
	}); err != nil {
		t.Fatalf("AddRippleMembers: %v", err)
	}
	if gotRippleBody["projectId"] != "pebble-app" || gotRippleBody["fromRef"] != "refs/nodes/macbook/heads/feat/sync" {
		t.Fatalf("unexpected AddRippleMembers payload: %#v", gotRippleBody)
	}
}
