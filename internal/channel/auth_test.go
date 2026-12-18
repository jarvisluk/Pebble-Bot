package channel

import (
	"net/http"
	"strings"
	"testing"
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
