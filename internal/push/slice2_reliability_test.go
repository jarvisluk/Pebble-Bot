package push

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type scriptedPushSender struct {
	mode string
	mu   sync.Mutex
	fn   func(ctx context.Context, req SendRequest) error
	reqs []SendRequest
}

func (s *scriptedPushSender) Mode() string {
	if s.mode != "" {
		return s.mode
	}
	return "direct"
}
func (s *scriptedPushSender) SupportsPlatform(string) bool { return true }
func (s *scriptedPushSender) Send(ctx context.Context, req SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return nil
}
func (s *scriptedPushSender) snapshot() []SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SendRequest, len(s.reqs))
	copy(out, s.reqs)
	return out
}

func newTestPushStoreWithIOSDevice(t *testing.T, devID string) *state.Store {
	t.Helper()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:               devID,
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "aabbccddeeff00112233445566778899",
		LiveActivityStartToken: "11223344556677889900aabbccddeeff",
		Enabled:                true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}
	return store
}

func TestBlockingInteractiveCardsPushAlertsAndNonBlockingSkip(t *testing.T) {
	t.Parallel()
	store := newTestPushStoreWithIOSDevice(t, "iphone-1")
	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-2",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "ffeeddccbbaa99887766554433221100",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}
	sender := &scriptedPushSender{mode: "direct"}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		return BotProfile{ID: botID, Name: "Ops", Avatar: "pebble-1", Color: "#5b8bb5", Index: 0}, true
	})

	cases := []struct {
		id        string
		card      state.ChatCard
		wantPush  bool
		wantLevel string
	}{
		{
			id:        "c_confirm",
			card:      state.ChatCard{ID: "c_confirm", Kind: "confirm", Title: "Deploy to prod?", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "active",
		},
		{
			id:        "c_choice",
			card:      state.ChatCard{ID: "c_choice", Kind: "choice", Title: "Pick target cluster", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "active",
		},
		{
			id:        "c_stalled",
			card:      state.ChatCard{ID: "c_stalled", Kind: "confirm", Code: "task_stalled", Badge: "May be stalled", Title: "Sub-bot has no new progress", TaskID: "tsk_1", TaskTitle: "Build", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "time-sensitive",
		},
		{
			id:        "c_recovery",
			card:      state.ChatCard{ID: "c_recovery", Kind: "confirm", Code: "task_recovery_confirm", Badge: "Needs confirmation", Title: "Confirm resuming interrupted task", TaskID: "tsk_2", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "time-sensitive",
		},
		{
			id:        "c_stale_wakeup",
			card:      state.ChatCard{ID: "c_stale_wakeup", Kind: "confirm", Code: "stale_wakeup_confirm", Badge: "Overdue > 24h", Title: "Overdue scheduled wakeup", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "active",
		},
		{
			id:        "c_stale_sched",
			card:      state.ChatCard{ID: "c_stale_sched", Kind: "confirm", Code: "stale_schedule_confirm", Badge: "Overdue > 24h", Title: "Overdue one-time schedule", Status: state.ChatCardStatusPending},
			wantPush:  true,
			wantLevel: "active",
		},
		{
			id:       "c_info_dream",
			card:     state.ChatCard{ID: "c_info_dream", Kind: "info", Code: "dream_global_rule", Title: "Global rule auto-activated", Status: state.ChatCardStatusPending},
			wantPush: false,
		},
		{
			id:       "c_takeover_prog",
			card:     state.ChatCard{ID: "c_takeover_prog", Kind: "confirm", Code: "takeover_progress", Title: "Takeover in progress", Status: state.ChatCardStatusPending},
			wantPush: false,
		},
		{
			id:       "c_secret_rcpt",
			card:     state.ChatCard{ID: "c_secret_rcpt", Kind: "secret_receipt", Title: "API Token", Status: state.ChatCardStatusConfirmed},
			wantPush: false,
		},
		{
			id:       "c_already_done",
			card:     state.ChatCard{ID: "c_already_done", Kind: "confirm", Title: "Already confirmed", Status: state.ChatCardStatusConfirmed},
			wantPush: false,
		},
	}

	// Simulate iphone-1 focused on bot "ops": blocking cards must suppress only
	// focused device (iphone-1) and still deliver to unfocused device (iphone-2),
	// matching approval/question/secret behavior.
	mgr.SetActivePresenceCheck(func(botID string) (bool, map[string]struct{}) {
		if botID == "ops" {
			return true, map[string]struct{}{"iphone-1": {}}
		}
		return false, nil
	})

	for _, tc := range cases {
		before := len(sender.snapshot())
		cardCopy := tc.card
		mgr.processEvent(rawEvent{
			Type:  "message",
			BotID: "ops",
			Payload: state.ChatMessage{
				ID:    tc.id,
				BotID: "ops",
				Role:  "card",
				From:  "bot:ops",
				Text:  tc.card.Title,
				Card:  &cardCopy,
			},
		})
		after := sender.snapshot()
		diff := after[before:]
		if !tc.wantPush {
			if len(diff) != 0 {
				t.Fatalf("card %s expected 0 pushes, got %d: %+v", tc.id, len(diff), diff)
			}
			continue
		}
		if len(diff) != 1 {
			t.Fatalf("card %s expected 1 push (to unfocused iphone-2), got %d", tc.id, len(diff))
		}
		if diff[0].Token != "ffeeddccbbaa99887766554433221100" {
			t.Fatalf("card %s pushed to wrong device token %q", tc.id, diff[0].Token)
		}
		pl, ok := diff[0].Payload.(APNSPayload)
		if !ok {
			t.Fatalf("card %s unexpected payload type %T", tc.id, diff[0].Payload)
		}
		if pl.Kind != "card" || pl.APS.InterruptionLevel != tc.wantLevel || pl.DeepLink != "pebble://bot/ops" {
			t.Fatalf("card %s unexpected payload: %+v", tc.id, pl)
		}
	}

	// Disabling ApprovalsAndTakeover category must suppress blocking card alerts.
	f := false
	mgr.SetCategories(config.PushCategoriesConfig{ApprovalsAndTakeover: &f})
	before := len(sender.snapshot())
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "ops",
		Payload: state.ChatMessage{
			ID:    "c_cat_disabled",
			BotID: "ops",
			Role:  "card",
			Card:  &state.ChatCard{ID: "c_cat_disabled", Kind: "confirm", Title: "Should be suppressed", Status: state.ChatCardStatusPending},
		},
	})
	if len(sender.snapshot()) != before {
		t.Fatalf("expected card push suppressed when ApprovalsAndTakeover=false")
	}
}

func TestSilentSubtaskFailurePushesAlertWithoutInversion(t *testing.T) {
	t.Parallel()
	store := newTestPushStoreWithIOSDevice(t, "iphone-1")
	sender := &scriptedPushSender{mode: "direct"}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		return BotProfile{ID: botID, Name: "Alpha"}, true
	})

	// 1. Standalone silent sub-task failure MUST push a sanitized alert (no inversion vs silent completion).
	mgr.processEvent(rawEvent{
		Type:  "task_completed",
		BotID: "alpha",
		Payload: map[string]any{
			"id":       "tsk_silent_fail",
			"botId":    "alpha",
			"kind":     state.TaskKindWorker,
			"alias":    "scanner",
			"status":   state.TaskStatusFailed,
			"delivery": state.TaskDeliverySilent,
			"error":    "upstream API returned 503",
		},
	})
	reqs := sender.snapshot()
	if len(reqs) != 1 || reqs[0].PushType != PushTypeAlert {
		t.Fatalf("expected 1 failure alert for standalone silent sub-task, got %+v", reqs)
	}
	pl, _ := reqs[0].Payload.(APNSPayload)
	if pl.Kind != "task_failed" || pl.APS.Alert == nil || pl.APS.Alert.Title != "Alpha · @scanner" {
		t.Fatalf("unexpected silent failure alert payload: %+v", pl)
	}

	// 2. Wake-delivery ordinary failure must still NOT push task_failed (handled by main bot wake).
	mgr.processEvent(rawEvent{
		Type:  "task_completed",
		BotID: "alpha",
		Payload: map[string]any{
			"id":       "tsk_wake_fail",
			"botId":    "alpha",
			"kind":     state.TaskKindWorker,
			"alias":    "builder",
			"status":   state.TaskStatusFailed,
			"delivery": state.TaskDeliveryWake,
			"error":    "build failed",
		},
	})
	if len(sender.snapshot()) != 1 {
		t.Fatalf("expected wake ordinary failure not to push task_failed, got %d total", len(sender.snapshot()))
	}
}

func TestLiveActivityTransientRetryAndEndTokenRetentionWithBackoff(t *testing.T) {
	t.Parallel()
	store := newTestPushStoreWithIOSDevice(t, "iphone-1")
	if err := store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-token-end-retry"); err != nil {
		t.Fatal(err)
	}

	var attempts atomic.Int32
	endDelivered := make(chan struct{}, 1)
	sender := &scriptedPushSender{
		mode: "direct",
		fn: func(_ context.Context, req SendRequest) error {
			n := attempts.Add(1)
			// Fail the first 3 immediate attempts (all of attempt #0), then succeed on the
			// scheduled backoff retry (#4).
			if n <= 3 {
				return &DeliveryError{Code: "apns_unavailable", Provider: "apns", Message: "503 unavailable", Err: ErrTransient}
			}
			select {
			case endDelivered <- struct{}{}:
			default:
			}
			return nil
		},
	}

	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	tokenCleared := make(chan struct{}, 1)
	mgr.SetOnTokenCleared(func(deviceID, field, activityKey, expectedToken string) {
		if deviceID == "iphone-1" && field == "activity" && activityKey == unifiedBotActivityKey {
			select {
			case tokenCleared <- struct{}{}:
			default:
			}
		}
	})
	mgr.alertMaxAttempts = 3
	mgr.alertRetryBaseDelay = 2 * time.Millisecond
	mgr.endRetryBaseDelay = 15 * time.Millisecond
	mgr.endRetryMaxAttempts = 3
	mgr.idleEndDelay = 0
	mgr.startDebounceDelay = 0

	// Trigger immediate unified end while sender fails transiently on the first 3 attempts.
	mgr.sendUnifiedBotEnd(
		LiveActivityAttributes{Kind: "bot", BotID: "alpha", BotName: "Alpha"},
		LiveActivityContentState{Phase: "completed", StatusText: "Completed"},
		true,
	)

	// Immediately after the failed initial send, the activity token MUST still be retained in SQLite!
	devAfterFail, ok, err := store.GetPushDevice("iphone-1")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice: ok=%v err=%v", ok, err)
	}
	if devAfterFail.ActivityTokens[unifiedBotActivityKey] != "act-token-end-retry" {
		t.Fatalf("expected activity token retained after failed end push, got %q", devAfterFail.ActivityTokens[unifiedBotActivityKey])
	}
	// Verify all 3 immediate transient retry attempts ran.
	if got := attempts.Load(); got < 3 {
		t.Fatalf("expected at least 3 transient retry attempts on Live Activity end, got %d", got)
	}

	// Wait for scheduled backoff retry to deliver end and clear the token.
	select {
	case <-endDelivered:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for scheduled Live Activity end retry (attempts=%d)", attempts.Load())
	}
	select {
	case <-tokenCleared:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for activity token clear after successful end retry")
	}
	devFinal, ok, err := store.GetPushDevice("iphone-1")
	if err != nil || !ok || devFinal.ActivityTokens[unifiedBotActivityKey] != "" {
		t.Fatalf("expected activity token cleared once backoff end push succeeded, got %q (ok=%v err=%v)", devFinal.ActivityTokens[unifiedBotActivityKey], ok, err)
	}
}

func TestLastPushErrorTrackedExposedAndAutoCleared(t *testing.T) {
	t.Parallel()
	store := newTestPushStoreWithIOSDevice(t, "iphone-1")

	// 1. APNs server returning 403 InvalidProviderToken populates lastPushError.
	var apnsMode atomic.Int32 // 0=403 InvalidProviderToken, 1=410 Unregistered, 2=200 OK
	apnsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch apnsMode.Load() {
		case 0:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"InvalidProviderToken"}`))
		case 1:
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer apnsSrv.Close()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	apnsSender, err := NewAPNsSender(APNsSenderOptions{
		KeyPEM:         string(pemBytes),
		KeyID:          "KEY1234567",
		TeamID:         "TEAM123456",
		DefaultBundle:  "local.pebble.mobile",
		DefaultEnv:     "sandbox",
		BaseURLProd:    apnsSrv.URL,
		BaseURLSandbox: apnsSrv.URL,
		HTTPClient:     apnsSrv.Client(),
	})
	if err != nil {
		t.Fatalf("NewAPNsSender: %v", err)
	}

	mgr := NewManagerWithSender(store, apnsSender)
	defer mgr.Close()
	mgr.alertMaxAttempts = 1

	if ok := mgr.pushAlertWithOptions(APSAlert{Title: "Hi", Body: "Test"}, "active", "c1", "pebble://bot/ops", "ops", "", "bot_message", "k1", time.Second); ok {
		t.Fatalf("expected push to fail on 403 InvalidProviderToken")
	}
	st := mgr.Status()
	if st.LastPushError == nil {
		t.Fatalf("expected LastPushError populated after APNs 403, got nil")
	}
	if st.LastPushError.Code != "apns_auth_invalid" || st.LastPushError.Provider != "apns" || st.LastPushError.Message == "" || st.LastPushError.OccurredAt == "" {
		t.Fatalf("unexpected APNs LastPushError: %+v", st.LastPushError)
	}
	if _, err := time.Parse(time.RFC3339, st.LastPushError.OccurredAt); err != nil {
		t.Fatalf("LastPushError.OccurredAt not RFC3339: %q (%v)", st.LastPushError.OccurredAt, err)
	}

	// 2. Subsequent 200 OK automatically clears LastPushError.
	apnsMode.Store(2)
	if ok := mgr.pushAlertWithOptions(APSAlert{Title: "Hi", Body: "Recovered"}, "active", "c2", "pebble://bot/ops", "ops", "", "bot_message", "k2", time.Second); !ok {
		t.Fatalf("expected push to succeed after APNs recovered")
	}
	if st2 := mgr.Status(); st2.LastPushError != nil {
		t.Fatalf("expected LastPushError cleared after successful push, got %+v", st2.LastPushError)
	}

	// 3. Single stale device token (410 Unregistered / ErrInvalidToken) must NOT set LastPushError.
	apnsMode.Store(1)
	_ = mgr.pushAlertWithOptions(APSAlert{Title: "Hi", Body: "Stale token"}, "active", "c3", "pebble://bot/ops", "ops", "", "bot_message", "k3", time.Second)
	if st3 := mgr.Status(); st3.LastPushError != nil {
		t.Fatalf("expected ErrInvalidToken NOT to pollute LastPushError, got %+v", st3.LastPushError)
	}

	// 4. Push relay failure records provider="relay" and structured code.
	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-relay",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "aabbccddeeff00112233445566778899",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("relay overloaded"))
	}))
	defer relaySrv.Close()
	relaySender, err := NewRelaySender(relaySrv.URL, relaySrv.Client())
	if err != nil {
		t.Fatalf("NewRelaySender: %v", err)
	}
	mgr.SetSender(relaySender)
	_ = mgr.pushAlertWithOptions(APSAlert{Title: "Hi", Body: "Relay down"}, "active", "c4", "pebble://bot/ops", "ops", "", "bot_message", "k4", time.Second)
	st4 := mgr.Status()
	if st4.LastPushError == nil || st4.LastPushError.Code != "relay_unavailable" || st4.LastPushError.Provider != "relay" {
		t.Fatalf("expected relay_unavailable LastPushError, got %+v", st4.LastPushError)
	}

	// 5. Malformed APNs key on NewManager init records apns_auth_invalid.
	enabled := true
	badMgr := NewManager(&config.HubConfig{
		Push: config.PushConfig{
			Enabled: &enabled,
			APNs: config.APNsConfig{
				KeyPEM: "not-a-valid-pem",
				KeyID:  "KEY1234567",
				TeamID: "TEAM123456",
			},
		},
	}, store)
	defer badMgr.Close()
	stBad := badMgr.Status()
	if stBad.Configured || stBad.LastPushError == nil || stBad.LastPushError.Code != "apns_auth_invalid" || stBad.LastPushError.Provider != "apns" {
		t.Fatalf("expected init apns_auth_invalid LastPushError, got %+v", stBad)
	}
	badMgr.SetSender(&scriptedPushSender{mode: "direct"})
	if stFixed := badMgr.Status(); !stFixed.Configured || stFixed.LastPushError != nil {
		t.Fatalf("expected SetSender to clear init LastPushError, got %+v", stFixed)
	}

	_ = errors.New // ensure errors import used if needed
}
