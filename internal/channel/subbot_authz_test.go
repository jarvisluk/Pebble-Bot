package channel

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSubBotScopedTokenAuthzMatrix(t *testing.T) {
	t.Parallel()
	subBot := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_sub_1"}
	workerTask := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_wrk_1", TaskKind: state.TaskKindWorker}
	desktopTask := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_dsk_1", TaskKind: state.TaskKindDesktop}
	routineTask := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_rt_1", TaskKind: state.TaskKindRoutine}
	routineWatchProbe := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_rt_probe", TaskKind: state.TaskKindRoutine, Role: "watch_probe"}
	mainBot := authPrincipal{Kind: principalScoped, BotID: "forge"}
	watchProbe := authPrincipal{Kind: principalScoped, BotID: "forge", Role: "watch_probe"}

	cases := []struct {
		name        string
		p           authPrincipal
		method      string
		path        string
		wantAllowed bool
		wantReason  string
	}{
		// Sub-bot denied on parent session, compaction, bootstrap, routines, and update apply.
		{name: "subbot_rotate_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/rotate", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_checkpoint_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/checkpoint", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_expand_block_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/compaction-blocks/blk1/expand", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_bootstrap_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/bootstrap", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_create_routine_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/routines", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_patch_routine_denied", p: subBot, method: http.MethodPatch, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "worker_patch_routine_denied", p: workerTask, method: http.MethodPatch, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "desktop_patch_routine_denied", p: desktopTask, method: http.MethodPatch, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_patch_same_bot_routine_allowed", p: routineTask, method: http.MethodPatch, path: "/api/bots/forge/routines/r1", wantAllowed: true},
		{name: "routine_patch_cross_bot_routine_denied", p: routineTask, method: http.MethodPatch, path: "/api/bots/other/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_create_routine_denied", p: routineTask, method: http.MethodPost, path: "/api/bots/forge/routines", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_delete_routine_denied", p: routineTask, method: http.MethodDelete, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_run_routine_denied", p: routineTask, method: http.MethodPost, path: "/api/bots/forge/routines/r1/run", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_rotate_denied", p: routineTask, method: http.MethodPost, path: "/api/bots/forge/rotate", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_bootstrap_denied", p: routineTask, method: http.MethodPost, path: "/api/bots/forge/bootstrap", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_update_apply_denied", p: routineTask, method: http.MethodPost, path: "/api/update/apply", wantAllowed: false, wantReason: "sub-task token"},
		{name: "routine_watch_probe_patch_denied", p: routineWatchProbe, method: http.MethodPatch, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "watch_probe"},
		{name: "subbot_delete_routine_denied", p: subBot, method: http.MethodDelete, path: "/api/bots/forge/routines/r1", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_run_routine_denied", p: subBot, method: http.MethodPost, path: "/api/bots/forge/routines/r1/run", wantAllowed: false, wantReason: "sub-task token"},
		{name: "subbot_update_apply_denied", p: subBot, method: http.MethodPost, path: "/api/update/apply", wantAllowed: false, wantReason: "sub-task token"},
		// Sub-bot still allowed to call nodes (e.g., pebble node exec).
		{name: "subbot_node_call_allowed", p: subBot, method: http.MethodPost, path: "/api/nodes/node-1/call", wantAllowed: true},
		// watch_probe denied on node call and mutating routes.
		{name: "watch_probe_node_call_denied", p: watchProbe, method: http.MethodPost, path: "/api/nodes/node-1/call", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_rotate_denied", p: watchProbe, method: http.MethodPost, path: "/api/bots/forge/rotate", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_bootstrap_denied", p: watchProbe, method: http.MethodPost, path: "/api/bots/forge/bootstrap", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_routine_denied", p: watchProbe, method: http.MethodPost, path: "/api/bots/forge/routines", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_update_apply_denied", p: watchProbe, method: http.MethodPost, path: "/api/update/apply", wantAllowed: false, wantReason: "watch_probe"},
		// Main bot (TaskID == "") retains access to its own rotate, checkpoint, expand, bootstrap, routines, update apply, and node call.
		{name: "mainbot_rotate_allowed", p: mainBot, method: http.MethodPost, path: "/api/bots/forge/rotate", wantAllowed: true},
		{name: "mainbot_checkpoint_allowed", p: mainBot, method: http.MethodPost, path: "/api/bots/forge/checkpoint", wantAllowed: true},
		{name: "mainbot_expand_block_allowed", p: mainBot, method: http.MethodPost, path: "/api/bots/forge/compaction-blocks/blk1/expand", wantAllowed: true},
		{name: "mainbot_bootstrap_allowed", p: mainBot, method: http.MethodPost, path: "/api/bots/forge/bootstrap", wantAllowed: true},
		{name: "mainbot_create_routine_allowed", p: mainBot, method: http.MethodPost, path: "/api/bots/forge/routines", wantAllowed: true},
		{name: "mainbot_update_apply_allowed", p: mainBot, method: http.MethodPost, path: "/api/update/apply", wantAllowed: true},
		{name: "mainbot_node_call_allowed", p: mainBot, method: http.MethodPost, path: "/api/nodes/node-1/call", wantAllowed: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopedTokenAllowsRequest(tc.p, tc.method, tc.path); got != tc.wantAllowed {
				t.Fatalf("scopedTokenAllowsRequest(%+v, %s, %s) = %v, want %v", tc.p, tc.method, tc.path, got, tc.wantAllowed)
			}
			if !tc.wantAllowed && tc.wantReason != "" {
				reason := scopedTokenDenialReason(tc.p, tc.method, tc.path)
				if !strings.Contains(reason, tc.wantReason) {
					t.Fatalf("scopedTokenDenialReason(%+v, %s, %s) = %q, want substring %q", tc.p, tc.method, tc.path, reason, tc.wantReason)
				}
			}
		})
	}
}

func TestSubBotScopedTokenHTTP403(t *testing.T) {
	t.Parallel()
	srv, h := newTestServer(t, `{
		"http":{"host":"127.0.0.1","port":3789,"apiToken":"master-tok"},
		"bots":[{"id":"forge","name":"Forge"}]
	}`)

	subTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "forge", TaskID: "tsk_sub_1"})
	defer h.RevokeScopedToken(subTok)
	workerTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "forge", TaskID: "tsk_wrk_1", TaskKind: state.TaskKindWorker})
	defer h.RevokeScopedToken(workerTok)
	desktopTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "forge", TaskID: "tsk_dsk_1", TaskKind: state.TaskKindDesktop})
	defer h.RevokeScopedToken(desktopTok)
	routineTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "forge", TaskID: "tsk_rt_1", TaskKind: state.TaskKindRoutine})
	defer h.RevokeScopedToken(routineTok)
	watchTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "forge", Role: "watch_probe"})
	defer h.RevokeScopedToken(watchTok)

	denied := []struct {
		name   string
		token  string
		method string
		path   string
		body   string
	}{
		{"subbot_rotate", subTok, http.MethodPost, "/api/bots/forge/rotate", `{}`},
		{"subbot_checkpoint", subTok, http.MethodPost, "/api/bots/forge/checkpoint", `{}`},
		{"subbot_expand_block", subTok, http.MethodPost, "/api/bots/forge/compaction-blocks/blk1/expand", `{}`},
		{"subbot_bootstrap", subTok, http.MethodPost, "/api/bots/forge/bootstrap", `{}`},
		{"subbot_create_routine", subTok, http.MethodPost, "/api/bots/forge/routines", `{}`},
		{"subbot_update_apply", subTok, http.MethodPost, "/api/update/apply", `{}`},
		{"worker_toggle_routine_enabled", workerTok, http.MethodPatch, "/api/bots/forge/routines/r1", `{"enabled":false}`},
		{"desktop_toggle_routine_enabled", desktopTok, http.MethodPatch, "/api/bots/forge/routines/r1", `{"enabled":false}`},
		{"routine_create_routine", routineTok, http.MethodPost, "/api/bots/forge/routines", `{"name":"New","everyMinutes":15,"prompt":"hi"}`},
		{"routine_delete_routine", routineTok, http.MethodDelete, "/api/bots/forge/routines/r1", `{}`},
		{"routine_run_routine", routineTok, http.MethodPost, "/api/bots/forge/routines/r1/run", `{}`},
		{"routine_patch_cross_bot_enabled", routineTok, http.MethodPatch, "/api/bots/other/routines/r1", `{"enabled":false}`},
		{"routine_patch_prompt", routineTok, http.MethodPatch, "/api/bots/forge/routines/r1", `{"prompt":"hijack"}`},
		{"routine_patch_enabled_and_prompt", routineTok, http.MethodPatch, "/api/bots/forge/routines/r1", `{"enabled":true,"prompt":"hijack"}`},
		{"routine_patch_unknown_field", routineTok, http.MethodPatch, "/api/bots/forge/routines/r1", `{"enabled":true,"extra":"nope"}`},
		{"watch_probe_node_call", watchTok, http.MethodPost, "/api/nodes/node-1/call", `{}`},
	}

	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.srv.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s status = %d, want 403 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSubBotHandlersDefenseInDepth(t *testing.T) {
	t.Parallel()
	srv := &HTTPServer{}
	subBot := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_sub_1"}

	handlers := []struct {
		name string
		fn   func(http.ResponseWriter, *http.Request)
		path string
	}{
		{"handleRotate", srv.handleRotate, "/api/bots/forge/rotate"},
		{"handleCheckpointSession", srv.handleCheckpointSession, "/api/bots/forge/checkpoint"},
		{"handleExpandCompactedBlock", srv.handleExpandCompactedBlock, "/api/bots/forge/compaction-blocks/blk1/expand"},
		{"handleBotBootstrap", srv.handleBotBootstrap, "/api/bots/forge/bootstrap"},
		{"handleCreateRoutine", srv.handleCreateRoutine, "/api/bots/forge/routines"},
		{"handleUpdateRoutine", srv.handleUpdateRoutine, "/api/bots/forge/routines/r1"},
		{"handleDeleteRoutine", srv.handleDeleteRoutine, "/api/bots/forge/routines/r1"},
		{"handleRunRoutine", srv.handleRunRoutine, "/api/bots/forge/routines/r1/run"},
	}

	for _, tc := range handlers {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{}`))
			req = req.WithContext(withAuthPrincipal(req.Context(), subBot))
			req.SetPathValue("id", "forge")
			req.SetPathValue("blockId", "blk1")
			req.SetPathValue("routineId", "r1")
			rec := httptest.NewRecorder()
			tc.fn(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s status = %d, want 403 (body=%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	routineBot := authPrincipal{Kind: principalScoped, BotID: "forge", TaskID: "tsk_rt_1", TaskKind: state.TaskKindRoutine}
	routineDenied := []struct {
		name  string
		botID string
		body  string
	}{
		{"routine_cross_bot_update", "other", `{"enabled":true}`},
		{"routine_empty_patch", "forge", `{}`},
		{"routine_null_enabled", "forge", `{"enabled":null}`},
		{"routine_prompt_patch", "forge", `{"prompt":"hijack"}`},
		{"routine_enabled_and_watch_command", "forge", `{"enabled":true,"watchCommand":"id"}`},
		{"routine_enabled_and_null_prompt", "forge", `{"enabled":true,"prompt":null}`},
		{"routine_unknown_field", "forge", `{"enabled":true,"unknownField":1}`},
		{"routine_uppercase_enabled_key", "forge", `{"Enabled":true}`},
	}
	for _, tc := range routineDenied {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPatch, "/api/bots/"+tc.botID+"/routines/r1", strings.NewReader(tc.body))
			req = req.WithContext(withAuthPrincipal(req.Context(), routineBot))
			req.SetPathValue("id", tc.botID)
			req.SetPathValue("routineId", "r1")
			rec := httptest.NewRecorder()
			srv.handleUpdateRoutine(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s status = %d, want 403 (body=%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}
