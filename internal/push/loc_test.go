package push

import (
	"bot-hub/internal/state"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPushLocJSONEncodingMatchesStdlib(t *testing.T) {
	t.Parallel()

	badge := 3
	cases := []struct {
		name    string
		payload APNSPayload
		wantLoc bool
	}{
		{
			name: "full_loc",
			payload: APNSPayload{
				APS: APSBody{
					Alert:             &APSAlert{Title: "Repo sync diverged: Pebble", Subtitle: "Sub", Body: "Branches: main (Mac mini)"},
					Badge:             &badge,
					Sound:             "default",
					InterruptionLevel: "active",
					MutableContent:    1,
				},
				DeepLink: "pebble://settings/projects",
				Kind:     "project_diverged",
				Loc: &PushLoc{
					TitleKey:     LocKeyProjectDivergedTitle,
					TitleArgs:    []string{"Pebble"},
					SubtitleKey:  LocKeyTakeoverSubtitleTaskTarget,
					SubtitleArgs: []string{"@ops", "Mac mini"},
					BodyKey:      LocKeyProjectDivergedBodyBranchesPeers,
					BodyArgs:     []string{"main, dev", "Mac mini, predator"},
				},
			},
			wantLoc: true,
		},
		{
			name: "nil_loc",
			payload: APNSPayload{
				APS:  APSBody{Alert: &APSAlert{Title: "Hi", Body: "World"}},
				Kind: "bot_message",
			},
			wantLoc: false,
		},
		{
			name: "empty_loc_omitted",
			payload: APNSPayload{
				APS:  APSBody{Alert: &APSAlert{Title: "Hi", Body: "World"}},
				Kind: "bot_message",
				Loc:  &PushLoc{},
			},
			wantLoc: false,
		},
	}

	for _, tc := range cases {
		enc, fastBytes, err := encodePushJSONPooled(tc.payload)
		tbMust(t, err)
		fastCopy := append([]byte(nil), fastBytes...)
		releasePushJSONEncoder(enc)

		var gotMap map[string]any
		tbMust(t, json.Unmarshal(fastCopy, &gotMap))
		_, hasLoc := gotMap["loc"]
		tbFailIf(t, hasLoc != tc.wantLoc, "%s: hasLoc=%v want %v json=%s", tc.name, hasLoc, tc.wantLoc, string(fastCopy))

		if tc.wantLoc {
			stdBytes, err := json.Marshal(tc.payload)
			tbMust(t, err)
			var wantMap map[string]any
			tbMust(t, json.Unmarshal(stdBytes, &wantMap))
			tbFailIf(t, string(fastCopy) != string(stdBytes), "%s: fast JSON mismatch\nfast: %s\nstd:  %s", tc.name, string(fastCopy), string(stdBytes))
		}
	}
}

func TestPushLocAllAlertTypesAndHostLookup(t *testing.T) {
	t.Parallel()

	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-loc",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "deadbeef01234567",
		Enabled:   true,
	}))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		return BotProfile{ID: botID, Name: "Clover", Avatar: "blob", Color: "#5b8bb5", Index: 0}, true
	})
	mgr.SetHostLookup(func(hostID string) string {
		switch hostID {
		case "junrongs-mac-mini-local-5c08":
			return "Mac mini"
		case "predator-a0c1":
			return "Predator"
		default:
			return ""
		}
	})

	lastPayload := func(t *testing.T, prevCount int) APNSPayload {
		t.Helper()
		reqs := sender.list()
		if len(reqs) != prevCount+1 {
			t.Fatalf("expected %d push requests, got %d", prevCount+1, len(reqs))
		}
		pl, ok := reqs[len(reqs)-1].Payload.(APNSPayload)
		if !ok {
			t.Fatalf("expected APNSPayload, got %T", reqs[len(reqs)-1].Payload)
		}
		return pl
	}

	// 1. project_diverged resolves raw peer IDs via HostLookup and sets Loc.
	mgr.processEvent(rawEvent{
		Type: "project_diverged",
		Payload: map[string]any{
			"projectId":     "pebble",
			"projectName":   "Pebble",
			"branches":      []string{"main"},
			"divergedPeers": []string{"junrongs-mac-mini-local-5c08", "predator-a0c1", "host:predator-a0c1"},
			"fingerprint":   "fp-1",
		},
	})
	pl := lastPayload(t, 0)
	tbFailIf(t, pl.APS.Alert.Body != "Branch: main (Mac mini, Predator)", "unexpected body: %q", pl.APS.Alert.Body)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyProjectDivergedTitle || !slices.Equal(pl.Loc.TitleArgs, []string{"Pebble"}), "unexpected title loc: %+v", pl.Loc)
	tbFailIf(t, pl.Loc.BodyKey != LocKeyProjectDivergedBodyBranchPeers || !slices.Equal(pl.Loc.BodyArgs, []string{"main", "Mac mini, Predator"}), "unexpected body loc: %+v", pl.Loc)

	// 2. project_sync_failed with default body.
	mgr.processEvent(rawEvent{
		Type: "project_sync_failed",
		Payload: map[string]any{
			"projectId":   "pebble",
			"projectName": "Pebble",
			"failures":    3,
			"error":       "",
		},
	})
	pl = lastPayload(t, 1)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyProjectSyncFailedTitle || pl.Loc.BodyKey != LocKeyProjectSyncFailedBodyDefault, "unexpected project_sync_failed loc: %+v", pl.Loc)

	// 3. takeover with bot + task + target + default reason.
	mgr.SetTaskLookup(func(taskID string) (TaskProfile, bool) {
		return TaskProfile{ID: taskID, BotID: "clover", Alias: "ops"}, true
	})
	mgr.processEvent(rawEvent{
		Type: "takeover",
		Payload: map[string]any{
			"items": []map[string]any{{
				"id":     "tk-loc-1",
				"target": "host:predator-a0c1",
				"botId":  "clover",
				"taskId": "tsk_1",
			}},
		},
	})
	pl = lastPayload(t, 2)
	tbFailIf(t, pl.Loc == nil || pl.Loc.SubtitleKey != LocKeyTakeoverSubtitleTaskTarget || !slices.Equal(pl.Loc.SubtitleArgs, []string{"@ops", "Predator"}) || pl.Loc.BodyKey != LocKeyTakeoverBodyDefault, "unexpected takeover loc: %+v", pl.Loc)

	// 4. question, secret, approval.
	mgr.processEvent(rawEvent{Type: "questions", Payload: map[string]any{"items": []map[string]any{{"id": "q-1", "botId": "clover"}}}})
	pl = lastPayload(t, 3)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyQuestionTitle || pl.Loc.BodyKey != LocKeyQuestionBodyDefault, "unexpected question loc: %+v", pl.Loc)

	mgr.processEvent(rawEvent{Type: "secret_requests", Payload: map[string]any{"items": []map[string]any{{"id": "s-1", "botId": "clover"}}}})
	pl = lastPayload(t, 4)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeySecretTitle || pl.Loc.BodyKey != LocKeySecretBodyDefault, "unexpected secret loc: %+v", pl.Loc)

	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{{"id": "a-1", "botId": "clover"}}}})
	pl = lastPayload(t, 5)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyApprovalTitle || pl.Loc.BodyKey != LocKeyApprovalBodyDefault, "unexpected approval loc: %+v", pl.Loc)

	// 5. task_paused_quota.
	mgr.processEvent(rawEvent{
		Type:  "task_paused_quota",
		BotID: "clover",
		Payload: map[string]any{
			"taskId":  "tsk_q1",
			"botId":   "clover",
			"harness": "claude",
			"model":   "opus",
		},
	})
	pl = lastPayload(t, 6)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyTaskPausedQuotaTitle || pl.Loc.BodyKey != LocKeyTaskPausedQuotaBodyDetailLimit || !slices.Equal(pl.Loc.BodyArgs, []string{"claude/opus"}), "unexpected task_paused_quota loc: %+v", pl.Loc)

	// 6. mesh_join_request (named with code & anonymous without code).
	mgr.processEvent(rawEvent{
		Type: "mesh_join_request",
		Payload: map[string]any{
			"id":      "mj-1",
			"name":    "iPad Pro",
			"sasCode": "123-456",
			"status":  "pending",
		},
	})
	pl = lastPayload(t, 7)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyMeshJoinRequestTitle || pl.Loc.BodyKey != LocKeyMeshJoinRequestBodyCode || !slices.Equal(pl.Loc.BodyArgs, []string{"iPad Pro", "123-456"}), "unexpected mesh_join_request loc: %+v", pl.Loc)

	mgr.processEvent(rawEvent{
		Type: "mesh_join_request",
		Payload: map[string]any{
			"id":     "mj-2",
			"status": "pending",
		},
	})
	pl = lastPayload(t, 8)
	tbFailIf(t, pl.Loc == nil || pl.Loc.BodyKey != LocKeyMeshJoinRequestBodyAnon, "unexpected anon mesh_join_request loc: %+v", pl.Loc)

	// 7. primary_host_offline_alert resolves HostID via HostLookup when HostName is empty.
	mgr.processEvent(rawEvent{
		Type: "primary_host_offline_alert",
		Payload: primaryHostOfflineAlertPayload{
			HostID:       "predator-a0c1",
			OfflineSince: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
		},
	})
	pl = lastPayload(t, 9)
	tbFailIf(t, pl.APS.Alert.Title != "Predator is offline", "unexpected offline title: %q", pl.APS.Alert.Title)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyPrimaryHostOfflineTitle || !slices.Equal(pl.Loc.TitleArgs, []string{"Predator"}) || pl.Loc.BodyKey != LocKeyPrimaryHostOfflineBody, "unexpected offline loc: %+v", pl.Loc)

	// 8. auth_expired resolves remote host via HostLookup.
	mgr.processEvent(rawEvent{
		Type:  "task_completed",
		BotID: "clover",
		Payload: state.BotTask{
			ID:         "tsk_auth",
			BotID:      "clover",
			Status:     state.TaskStatusFailed,
			DeviceID:   "predator-a0c1",
			Harness:    "agy",
			Error:      "401 Unauthorized: authentication required, please login",
		},
	})
	pl = lastPayload(t, 10)
	tbFailIf(t, pl.APS.Alert.Title != "Predator · Sign-in required", "unexpected auth expired title: %q", pl.APS.Alert.Title)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyAuthExpiredTitleHost || !slices.Equal(pl.Loc.TitleArgs, []string{"Predator"}) || pl.Loc.BodyKey != LocKeyAuthExpiredBodyHost || !slices.Equal(pl.Loc.BodyArgs, []string{"agy", "Predator", "Clover"}), "unexpected auth expired loc: %+v", pl.Loc)

	// 9. system_alert forwards Loc.
	mgr.processEvent(rawEvent{
		Type: "system_alert",
		Payload: SystemAlertPushPayload{
			Kind:       "system_update_rollback",
			Title:      "Update rolled back after startup crash",
			Body:       "Restored v0.3.279 after v0.3.280 failed startup health checks.",
			Loc:        &PushLoc{TitleKey: LocKeySystemUpdateRollbackTitle, BodyKey: LocKeySystemUpdateRollbackBody, BodyArgs: []string{"0.3.279", "0.3.280"}},
			Level:      "time-sensitive",
			CollapseID: "system-update-rollback",
			DeepLink:   "pebble://settings/devices?sub=maintenance",
			DedupKey:   "system_update_rollback:test-1",
		},
	})
	pl = lastPayload(t, 11)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeySystemUpdateRollbackTitle || pl.Loc.BodyKey != LocKeySystemUpdateRollbackBody || !slices.Equal(pl.Loc.BodyArgs, []string{"0.3.279", "0.3.280"}), "unexpected system_alert loc: %+v", pl.Loc)

	// 10. quota_alert forwards Loc.
	ok := mgr.SendQuotaAlert(QuotaAlertOptions{
		Alert:      APSAlert{Title: "Quota alerts test", Body: "Notifications for low quota and resets are working."},
		Loc:        &PushLoc{TitleKey: LocKeyQuotaTestTitle, BodyKey: LocKeyQuotaTestBody},
		Level:      "active",
		CollapseID: "quota-test",
		DeepLink:   "pebble://settings/quota",
		Kind:       "quota_test",
		DedupKey:   "quota_test:loc-1",
	})
	tbFailIf(t, !ok, "expected quota test push to succeed")
	pl = lastPayload(t, 12)
	tbFailIf(t, pl.Loc == nil || pl.Loc.TitleKey != LocKeyQuotaTestTitle || pl.Loc.BodyKey != LocKeyQuotaTestBody, "unexpected quota loc: %+v", pl.Loc)

	// 11. silent task failure with timeout error gets LocKeyErrorTimeout.
	mgr.processEvent(rawEvent{
		Type:  "task_completed",
		BotID: "clover",
		Payload: state.BotTask{
			ID:       "tsk_to",
			BotID:    "clover",
			Status:   state.TaskStatusFailed,
			Delivery: state.TaskDeliverySilent,
			Error:    "context deadline exceeded",
		},
	})
	pl = lastPayload(t, 13)
	tbFailIf(t, pl.Loc == nil || pl.Loc.BodyKey != LocKeyErrorTimeout, "unexpected timeout loc: %+v", pl.Loc)

	// 12. empty bot_message body gets LocKeyBotMessageBodyDefault.
	mgr.processEvent(rawEvent{
		Type:       "message",
		BotID:      "clover",
		ForceAlert: true,
		Payload: pushMessagePayload{
			ID:    "msg-empty-1",
			BotID: "clover",
			Role:  "assistant",
			Text:  "",
		},
	})
	pl = lastPayload(t, 14)
	tbFailIf(t, pl.Loc == nil || pl.Loc.BodyKey != LocKeyBotMessageBodyDefault, "unexpected empty bot_message loc: %+v", pl.Loc)
}
