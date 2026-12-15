package pebbleapi

import (
	"bot-hub/internal/project"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }
func TestProjectClientMethodsAndPayloads(t *testing.T) {
	t.Parallel()
	var gotAdd, gotPatch, gotAttach, gotCheckout, gotSync map[string]any
	var deleteCalls []string
	var logQuery, diffQuery string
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
	c, ctx := NewClient(Options{HubURL: srv.URL, Token: "tok-admin"}), context.Background()
	raw, err := c.ListProjects(ctx)
	tbFailIf(t, err != nil, "ListProjects: %v", err)
	var listResp ProjectListResponse
	if err := json.Unmarshal(raw, &listResp); err != nil || len(listResp.Projects) != 1 || listResp.Projects[0].Config.ID != "pebble-app" {
		t.Fatalf("unexpected ListProjects response: %s (err=%v)", string(raw), err)
	}
	raw, err = c.GetProject(ctx, "pebble-app")
	tbFailIf(t, err != nil, "GetProject: %v", err)
	var projView ProjectView
	if err := json.Unmarshal(raw, &projView); err != nil || projView.Mirror == nil || !projView.Mirror.Exists {
		t.Fatalf("unexpected GetProject response: %s (err=%v)", string(raw), err)
	}
	_, err = c.AddProject(ctx, ProjectAddRequest{ID: "pebble-app", Name: "Pebble App", Description: "Cross-node sync", DefaultBranch: "main", Relay: &project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://git.example.com/org/pebble.git", RefNamespace: "refs/heads/pebble", CredEnvVar: "GITEA_TOKEN"}, Upstream: &project.UpstreamConfig{URL: "https://github.com/org/pebble-app.git", MirrorFetch: boolPtr(true), IntervalSec: 300, CredEnvVar: "GITHUB_TOKEN"}, Sync: &project.SyncPolicy{AutoPush: boolPtr(true), AutoFetch: boolPtr(false), IntervalSec: 45, ShadowWIP: true, AutoFastForward: project.AutoFFNonCurrent}, InitialMount: &ProjectInitialMount{NodeID: "local", Path: "/Users/alice/code/pebble-app"}})
	tbFailIf(t, err != nil, "AddProject: %v", err)
	tbFailIf(t, gotAdd["id"] != "pebble-app" || gotAdd["name"] != "Pebble App", "unexpected AddProject top-level payload: %#v", gotAdd)
	relayMap, _ := gotAdd["relay"].(map[string]any)
	tbFailIf(t, relayMap["mode"] != "external" || relayMap["refNamespace"] != "refs/heads/pebble" || relayMap["credEnvVar"] != "GITEA_TOKEN", "unexpected AddProject relay: %#v", relayMap)
	upstreamMap, _ := gotAdd["upstream"].(map[string]any)
	tbFailIf(t, upstreamMap["url"] != "https://github.com/org/pebble-app.git" || upstreamMap["credEnvVar"] != "GITHUB_TOKEN", "unexpected AddProject upstream: %#v", upstreamMap)
	syncMap, _ := gotAdd["sync"].(map[string]any)
	tbFailIf(t, syncMap["autoFetch"] != false || syncMap["shadowWip"] != true || syncMap["autoFastForward"] != "non_current", "unexpected AddProject sync: %#v", syncMap)
	mountMap, _ := gotAdd["initialMount"].(map[string]any)
	tbFailIf(t, mountMap["nodeId"] != "local" || mountMap["path"] != "/Users/alice/code/pebble-app", "unexpected AddProject initialMount: %#v", mountMap)
	_, err = c.UpdateProject(ctx, "pebble-app", ProjectUpdateRequest{Name: strPtr("Renamed"), Sync: &ProjectSyncPatch{ShadowWIP: boolPtr(false), IntervalSec: intPtr(120)}})
	tbFailIf(t, err != nil, "UpdateProject: %v", err)
	tbFailIf(t, gotPatch["name"] != "Renamed", "unexpected patch name: %#v", gotPatch)
	if _, hasRelay := gotPatch["relay"]; hasRelay {
		t.Fatalf("expected relay to be omitted in partial patch: %#v", gotPatch)
	}
	patchSync, _ := gotPatch["sync"].(map[string]any)
	if v, ok := patchSync["shadowWip"]; !ok || v != false {
		t.Fatalf("expected explicit shadowWip=false in patch: %#v", patchSync)
	}
	tbFailIf(t, patchSync["intervalSec"] != float64(120), "expected intervalSec=120 in patch: %#v", patchSync)
	tbMustf(t, tbDrop1(c.RemoveProject(ctx, "pebble-app", false)), "RemoveProject(false): %v")
	tbMustf(t, tbDrop1(c.RemoveProject(ctx, "pebble-app", true)), "RemoveProject(true): %v")
	tbFailIf(t, len(deleteCalls) != 2 || deleteCalls[0] != "" || deleteCalls[1] != "deleteMirror=true", "unexpected delete queries: %#v", deleteCalls)
	_, err = c.AttachProject(ctx, "pebble-app", ProjectAttachRequest{NodeID: "macbook", WorkspaceID: "ws-1", Path: "/Users/alice/code/pebble-app", SyncEnabled: boolPtr(true), AutoFastForward: project.AutoFFOff, ShadowWIP: boolPtr(false)})
	tbFailIf(t, err != nil, "AttachProject: %v", err)
	tbFailIf(t, gotAttach["nodeId"] != "macbook" || gotAttach["workspaceId"] != "ws-1" || gotAttach["shadowWip"] != false, "unexpected attach payload: %#v", gotAttach)
	raw, err = c.CheckoutProject(ctx, "pebble-app", ProjectCheckoutRequest{NodeID: "linux-box", TargetDir: "/srv/code/pebble-app", WorkspaceName: "pebble-app", FromRef: "refs/nodes/macbook/heads/feat/sync", Branch: "feat/sync", AllowUpstream: boolPtr(false), RegisterWorkspace: boolPtr(true)})
	tbFailIf(t, err != nil, "CheckoutProject: %v", err)
	tbFailIf(t, gotCheckout["nodeId"] != "linux-box" || gotCheckout["targetDir"] != "/srv/code/pebble-app" || gotCheckout["allowUpstream"] != false, "unexpected checkout payload: %#v", gotCheckout)
	var coResp ProjectCheckoutResponse
	if err := json.Unmarshal(raw, &coResp); err != nil || coResp.WorkspaceID != "ws-2" || coResp.CurrentBranch != "feat/sync" || coResp.ClonedFrom != "relay" {
		t.Fatalf("unexpected CheckoutProject response: %s (err=%v)", string(raw), err)
	}
	raw, err = c.SyncProject(ctx, "pebble-app", ProjectSyncRequest{NodeIDs: []string{"macbook", "linux-box"}, Direction: "fetch", FetchUpstream: boolPtr(false), AutoFastForward: project.AutoFFCleanCurrent})
	tbFailIf(t, err != nil, "SyncProject: %v", err)
	tbFailIf(t, gotSync["direction"] != "fetch" || gotSync["fetchUpstream"] != false || gotSync["autoFastForward"] != "clean_current", "unexpected sync payload: %#v", gotSync)
	var syncResp ProjectSyncResponse
	if err := json.Unmarshal(raw, &syncResp); err != nil || syncResp.ProjectID != "pebble-app" || len(syncResp.Nodes) != 1 {
		t.Fatalf("unexpected SyncProject response: %s (err=%v)", string(raw), err)
	}
	raw, err = c.GetProjectStatus(ctx, "pebble-app")
	tbFailIf(t, err != nil, "GetProjectStatus: %v", err)
	var st project.MirrorStatus
	if err := json.Unmarshal(raw, &st); err != nil || !st.Exists || len(st.Nodes) != 1 {
		t.Fatalf("unexpected GetProjectStatus response: %s (err=%v)", string(raw), err)
	}
	raw, err = c.GetProjectLog(ctx, "pebble-app", ProjectLogRequest{Ref: "refs/nodes/macbook/heads/main", Limit: 15})
	tbFailIf(t, err != nil, "GetProjectLog: %v", err)
	tbFailIf(t, !strings.Contains(logQuery, "limit=15") || !strings.Contains(logQuery, "ref=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain"), "unexpected log query: %q", logQuery)
	var logResp ProjectLogResponse
	if err := json.Unmarshal(raw, &logResp); err != nil || len(logResp.Commits) != 1 {
		t.Fatalf("unexpected GetProjectLog response: %s (err=%v)", string(raw), err)
	}
	raw, err = c.GetProjectDiff(ctx, "pebble-app", ProjectDiffRequest{From: "refs/upstream/heads/main", To: "refs/nodes/macbook/heads/main", MaxBytes: 65536})
	tbFailIf(t, err != nil, "GetProjectDiff: %v", err)
	tbFailIf(t, !strings.Contains(diffQuery, "maxBytes=65536") || !strings.Contains(diffQuery, "from=refs%2Fupstream%2Fheads%2Fmain") || !strings.Contains(diffQuery, "to=refs%2Fnodes%2Fmacbook%2Fheads%2Fmain"), "unexpected diff query: %q", diffQuery)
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
	ctx, cu := context.Background(), NewClient(Options{HubURL: srv.URL, BotID: "worker", Role: RoleComputerUse, Token: ScopedTokenPrefix + "cu"})
	tbFailNowIf(t, tbDrop1(cu.ListProjects(ctx)) == nil, "expected computer_use to deny ListProjects")
	tbFailNowIf(t, tbDrop1(cu.GetProject(ctx, "p")) == nil, "expected computer_use to deny GetProject")
	tbFailNowIf(t, tbDrop1(cu.AddProject(ctx, ProjectAddRequest{ID: "p"})) == nil, "expected computer_use to deny AddProject")
	tbFailNowIf(t, tbDrop1(cu.UpdateProject(ctx, "p", ProjectUpdateRequest{Name: strPtr("x")})) == nil, "expected computer_use to deny UpdateProject")
	tbFailNowIf(t, tbDrop1(cu.RemoveProject(ctx, "p", false)) == nil, "expected computer_use to deny RemoveProject")
	tbFailNowIf(t, tbDrop1(cu.AttachProject(ctx, "p", ProjectAttachRequest{Path: "/tmp/p"})) == nil, "expected computer_use to deny AttachProject")
	tbFailNowIf(t, tbDrop1(cu.CheckoutProject(ctx, "p", ProjectCheckoutRequest{TargetDir: "/tmp/p"})) == nil, "expected computer_use to deny CheckoutProject")
	tbFailNowIf(t, tbDrop1(cu.SyncProject(ctx, "p", ProjectSyncRequest{})) == nil, "expected computer_use to deny SyncProject")
	tbFailNowIf(t, tbDrop1(cu.GetProjectStatus(ctx, "p")) == nil, "expected computer_use to deny GetProjectStatus")
	tbFailNowIf(t, tbDrop1(cu.GetProjectLog(ctx, "p", ProjectLogRequest{Ref: "refs/heads/main"})) == nil, "expected computer_use to deny GetProjectLog")
	tbFailNowIf(t, tbDrop1(cu.GetProjectDiff(ctx, "p", ProjectDiffRequest{From: "a", To: "b"})) == nil, "expected computer_use to deny GetProjectDiff")
	admin := NewClient(Options{HubURL: srv.URL, Token: "tok-admin"})
	tbFailNowIf(t, tbDrop1(admin.GetProject(ctx, "")) == nil, "expected error on empty project ID")
	tbFailNowIf(t, tbDrop1(admin.AddProject(ctx, ProjectAddRequest{})) == nil, "expected error on empty AddProject ID")
	tbFailNowIf(t, tbDrop1(admin.UpdateProject(ctx, "p", ProjectUpdateRequest{})) == nil, "expected error on empty UpdateProject patch")
	tbFailNowIf(t, tbDrop1(admin.AttachProject(ctx, "p", ProjectAttachRequest{NodeID: "mac"})) == nil, "expected error when both workspaceId and path are empty")
	tbFailNowIf(t, tbDrop1(admin.CheckoutProject(ctx, "p", ProjectCheckoutRequest{})) == nil, "expected error when targetDir is empty")
	tbFailNowIf(t, tbDrop1(admin.SyncProject(ctx, "p", ProjectSyncRequest{Direction: "sideways"})) == nil, "expected error on invalid sync direction")
	tbFailNowIf(t, tbDrop1(admin.SyncProject(ctx, "p", ProjectSyncRequest{AutoFastForward: "force"})) == nil, "expected error on invalid autoFastForward")
	tbFailNowIf(t, tbDrop1(admin.GetProjectLog(ctx, "p", ProjectLogRequest{})) == nil, "expected error when log ref is empty")
	tbFailNowIf(t, tbDrop1(admin.GetProjectDiff(ctx, "p", ProjectDiffRequest{From: "a"})) == nil, "expected error when diff to ref is empty")
	tbGotEq(t, hits.Load(), 0, "expected 0 HTTP hits for denied/invalid calls, got %d")
}
func TestTaskSpawnAndRippleAddIncludeProjectAndFromRef(t *testing.T) {
	t.Parallel()
	var gotTaskBody, gotRippleBody map[string]any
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
	c, ctx := NewClient(Options{HubURL: srv.URL, BotID: "coder", Token: "tok"}), context.Background()
	tbMustf(t, tbDrop1(c.SpawnTask(ctx, TaskSpawnRequest{Prompt: "continue feature work", DeviceID: "linux-box", ProjectID: "pebble-app", FromRef: "refs/nodes/macbook/heads/feat/sync", Isolation: "worktree"})), "SpawnTask: %v")
	tbFailIf(t, gotTaskBody["projectId"] != "pebble-app" || gotTaskBody["fromRef"] != "refs/nodes/macbook/heads/feat/sync", "unexpected SpawnTask payload: %#v", gotTaskBody)
	tbMustf(t, tbDrop1(c.AddRippleMembers(ctx, RippleAddMembersRequest{RippleID: "rpl_1", Alias: "worker", Brief: "implement handler", DeviceID: "linux-box", ProjectID: "pebble-app", FromRef: "refs/nodes/macbook/heads/feat/sync", Isolation: "worktree"})), "AddRippleMembers: %v")
	tbFailIf(t, gotRippleBody["projectId"] != "pebble-app" || gotRippleBody["fromRef"] != "refs/nodes/macbook/heads/feat/sync", "unexpected AddRippleMembers payload: %#v", gotRippleBody)
}
