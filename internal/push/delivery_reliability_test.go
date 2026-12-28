package push

import (
	"bot-hub/internal/state"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type scriptedSender struct {
	mu      sync.Mutex
	mode    string
	results []error
	reqs    []SendRequest
}

func (s *scriptedSender) Mode() string {
	if s.mode != "" {
		return s.mode
	}
	return "direct"
}

func (s *scriptedSender) Send(_ context.Context, req SendRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	if len(s.results) == 0 {
		return nil
	}
	err := s.results[0]
	if len(s.results) > 1 {
		s.results = s.results[1:]
	} else {
		s.results = nil
	}
	return err
}

func (s *scriptedSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func TestPushAlertRetriesTransientErrorsAndLogsDiag(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-retry",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef12345678",
		Enabled:   true,
	}))

	sender := &scriptedSender{
		results: []error{ErrTransient, context.DeadlineExceeded, nil},
	}
	mgr := NewManagerWithSender(store, sender)
	mgr.alertRetryBaseDelay = time.Millisecond
	defer mgr.Close()

	var diagMu sync.Mutex
	var diagMsgs []string
	var diagFields []map[string]string
	mgr.SetDiagLogger(func(level, category, msg string, fields map[string]string) {
		diagMu.Lock()
		diagMsgs = append(diagMsgs, level+":"+category+":"+msg)
		cp := make(map[string]string, len(fields))
		for k, v := range fields {
			cp[k] = v
		}
		diagFields = append(diagFields, cp)
		diagMu.Unlock()
	})

	var released atomic.Int32
	mgr.SetAlertDedupRelease(func(_ context.Context, _ string) {
		released.Add(1)
	})

	ok := mgr.pushAlertWithOptions(
		APSAlert{Title: "Lark", Body: "Daily X digest"},
		"active",
		"bot-lark",
		"pebble://bot/lark",
		"lark",
		"",
		"bot_message",
		"bot_message:msg_retry_1",
		botMessageDedupWindow,
	)
	tbFailIf(t, !ok, "expected pushAlertWithOptions to succeed on 3rd attempt")
	tbFailIf(t, sender.count() != 3, "expected 3 send attempts, got %d", sender.count())
	tbFailIf(t, released.Load() != 0, "dedup must not be released on success, got %d releases", released.Load())

	diagMu.Lock()
	defer diagMu.Unlock()
	tbFailIf(t, len(diagMsgs) != 1 || diagMsgs[0] != "info:push:push_alert_sent", "unexpected diag events: %v", diagMsgs)
	tbFailIf(t, diagFields[0]["attempts"] != "3", "expected attempts=3 in diag fields, got %+v", diagFields[0])
}

func TestPushAlertExhaustedTransientFailureReleasesDedupAndAllowsRetry(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	const secretToken = "cafebabe99887766"
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-fail",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: secretToken,
		Enabled:   true,
	}))

	sender := &scriptedSender{
		results: []error{ErrTransient, ErrTransient, ErrTransient, nil},
	}
	mgr := NewManagerWithSender(store, sender)
	mgr.alertRetryBaseDelay = time.Millisecond
	defer mgr.Close()

	var dedupMu sync.Mutex
	activeClaims := make(map[string]bool)
	mgr.SetAlertDedup(func(_ context.Context, key string, _ time.Duration) bool {
		dedupMu.Lock()
		defer dedupMu.Unlock()
		if activeClaims[key] {
			return false
		}
		activeClaims[key] = true
		return true
	})
	mgr.SetAlertDedupRelease(func(_ context.Context, key string) {
		dedupMu.Lock()
		delete(activeClaims, key)
		dedupMu.Unlock()
	})

	var diagMu sync.Mutex
	var failedDiag map[string]string
	mgr.SetDiagLogger(func(level, category, msg string, fields map[string]string) {
		if msg == "push_alert_failed" {
			diagMu.Lock()
			failedDiag = fields
			diagMu.Unlock()
		}
	})

	ok := mgr.pushAlertWithOptions(
		APSAlert{Title: "Lark", Body: "Daily X digest"},
		"active",
		"bot-lark",
		"pebble://bot/lark",
		"lark",
		"",
		"bot_message",
		"bot_message:msg_fail_1",
		botMessageDedupWindow,
	)
	tbFailIf(t, ok, "expected pushAlertWithOptions to return false when all attempts fail")
	tbFailIf(t, sender.count() != 3, "expected 3 attempts before failing, got %d", sender.count())

	dedupMu.Lock()
	stillClaimed := activeClaims["bot_message:msg_fail_1"]
	dedupMu.Unlock()
	tbFailIf(t, stillClaimed, "expected dedup claim to be released after all attempts failed")

	diagMu.Lock()
	tbFailIf(t, failedDiag == nil || failedDiag["attempts"] != "3", "expected push_alert_failed diag with attempts=3, got %+v", failedDiag)
	for k, v := range failedDiag {
		tbFailIf(t, strings.Contains(v, secretToken), "diag field %q leaked push token", k)
	}
	diagMu.Unlock()

	// Because dedup was released, a retry now succeeds.
	okRetry := mgr.pushAlertWithOptions(
		APSAlert{Title: "Lark", Body: "Daily X digest"},
		"active",
		"bot-lark",
		"pebble://bot/lark",
		"lark",
		"",
		"bot_message",
		"bot_message:msg_fail_1",
		botMessageDedupWindow,
	)
	tbFailIf(t, !okRetry, "expected retry after dedup release to succeed")
	tbFailIf(t, sender.count() != 4, "expected 4th attempt to succeed, got %d", sender.count())
}

func TestPushAlertZeroEligibleDevicesDoesNotClaimDedup(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	// Register only an Android device with a direct (Apple-only) sender.
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "pixel-1",
		Platform:  "android",
		Env:       "production",
		BundleID:  "com.pebble.android",
		PushToken: "android-token",
		Enabled:   true,
	}))

	sender := &scriptedSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	var claims atomic.Int32
	mgr.SetAlertDedup(func(_ context.Context, _ string, _ time.Duration) bool {
		claims.Add(1)
		return true
	})

	ok := mgr.pushAlertWithOptions(
		APSAlert{Title: "Lark", Body: "Digest"},
		"active",
		"bot-lark",
		"pebble://bot/lark",
		"lark",
		"",
		"bot_message",
		"bot_message:msg_no_dev",
		botMessageDedupWindow,
	)
	tbFailIf(t, ok, "expected false when no eligible devices exist")
	tbFailIf(t, claims.Load() != 0, "dedup must not be claimed when no eligible devices exist, got %d", claims.Load())
}

func TestPushAlertPermanentErrorsDoNotRetryAndClearInvalidToken(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-perm",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef1111",
		Enabled:   true,
	}))

	sender := &scriptedSender{results: []error{errors.New("apns error status=400 reason=PayloadTooLarge")}}
	mgr := NewManagerWithSender(store, sender)
	mgr.alertRetryBaseDelay = time.Millisecond
	defer mgr.Close()

	var released atomic.Int32
	mgr.SetAlertDedupRelease(func(_ context.Context, _ string) { released.Add(1) })

	ok := mgr.pushAlertWithOptions(APSAlert{Title: "Lark", Body: "Big"}, "active", "bot-lark", "pebble://bot/lark", "lark", "", "bot_message", "bot_message:perm_1", botMessageDedupWindow)
	tbFailIf(t, ok, "expected permanent 400 error to return false")
	tbFailIf(t, sender.count() != 1, "permanent 400 error must not retry, got %d attempts", sender.count())
	tbFailIf(t, released.Load() != 1, "expected dedup release after failure, got %d", released.Load())

	// ErrInvalidToken also must not retry and must clear stored push token.
	sender2 := &scriptedSender{results: []error{ErrInvalidToken}}
	mgr2 := NewManagerWithSender(store, sender2)
	mgr2.alertRetryBaseDelay = time.Millisecond
	defer mgr2.Close()

	ok2 := mgr2.pushAlertWithOptions(APSAlert{Title: "Lark", Body: "Invalid"}, "active", "bot-lark", "pebble://bot/lark", "lark", "", "bot_message", "bot_message:perm_2", botMessageDedupWindow)
	tbFailIf(t, ok2, "expected ErrInvalidToken to return false")
	tbFailIf(t, sender2.count() != 1, "ErrInvalidToken must not retry, got %d attempts", sender2.count())
	devs := tbVal(store.ListPushDevices())(t)
	tbFailIf(t, len(devs) != 1 || devs[0].PushToken != "", "expected invalid push token cleared, got %+v", devs)
}

func TestAPNsSenderClassifiesTransientStatusAndIncludesAPNsID(t *testing.T) {
	t.Parallel()
	var status int
	var reason, apnsID string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if apnsID != "" {
			w.Header().Set("apns-id", apnsID)
		}
		w.WriteHeader(status)
		if reason != "" {
			_, _ = w.Write([]byte(`{"reason":"` + reason + `"}`))
		}
	}))
	defer srv.Close()

	sender, err := NewAPNsSender(APNsSenderOptions{
		KeyPEM:         generateTestP8PEM(t),
		KeyID:          "KEY1234567",
		TeamID:         "TEAM123456",
		DefaultBundle:  "com.jarvislu.pebble",
		BaseURLProd:    srv.URL,
		BaseURLSandbox: srv.URL,
		HTTPClient:     srv.Client(),
	})
	tbMust(t, err)

	req := SendRequest{
		Platform: "ios",
		Env:      "production",
		Token:    "deadbeef01020304",
		Payload:  APNSPayload{APS: APSBody{Alert: &APSAlert{Title: "Lark", Body: "Digest"}}},
	}

	status, reason, apnsID = http.StatusServiceUnavailable, "ServiceUnavailable", "apns-503-id"
	err = sender.Send(context.Background(), req)
	tbFailIf(t, !errors.Is(err, ErrTransient) || !strings.Contains(err.Error(), "apns-503-id"), "expected ErrTransient with apns-id, got %v", err)

	status, reason, apnsID = http.StatusTooManyRequests, "TooManyRequests", "apns-429-id"
	err = sender.Send(context.Background(), req)
	tbFailIf(t, !errors.Is(err, ErrTransient) || !strings.Contains(err.Error(), "apns-429-id"), "expected ErrTransient on 429, got %v", err)

	status, reason, apnsID = http.StatusBadRequest, "PayloadTooLarge", "apns-400-id"
	err = sender.Send(context.Background(), req)
	tbFailIf(t, err == nil || errors.Is(err, ErrTransient) || errors.Is(err, ErrInvalidToken) || !strings.Contains(err.Error(), "apns-400-id"), "expected non-transient 400 with apns-id, got %v", err)
}

func TestHandleMessageExplicitSendMultipleWakeRepliesAndSyncedMessages(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-1",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef1234",
		Enabled:   true,
	}))

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.syncedPushGraceDelay = -1 // synchronous in unit test
	defer mgr.Close()

	clock := time.Date(2026, 12, 28, 2, 5, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	var dedupMu sync.Mutex
	seenDedup := make(map[string]time.Duration)
	mgr.SetAlertDedup(func(_ context.Context, key string, window time.Duration) bool {
		dedupMu.Lock()
		defer dedupMu.Unlock()
		if _, exists := seenDedup[key]; exists {
			return false
		}
		seenDedup[key] = window
		return true
	})

	// 1. Explicit send_message (ForceAlert=true) delivers even with 0s duration and no active run.
	mgr.processEvent(rawEvent{
		Type:       "message",
		BotID:      "lark",
		ForceAlert: true,
		Payload: map[string]any{
			"id":   "msg_explicit_1",
			"botId": "lark",
			"role": "assistant",
			"from": "bot:lark",
			"text": "2026-12-28 X digest part 1",
		},
	})
	tbFailIf(t, len(sender.list()) != 1, "expected explicit send_message to push even without active run, got %d", len(sender.list()))

	// 2. Two distinct messages with identical text both push when they have distinct message IDs.
	mgr.processEvent(rawEvent{
		Type:       "message",
		BotID:      "lark",
		ForceAlert: true,
		Payload: map[string]any{
			"id":   "msg_explicit_2",
			"botId": "lark",
			"role": "assistant",
			"from": "bot:lark",
			"text": "2026-12-28 X digest part 1",
		},
	})
	tbFailIf(t, len(sender.list()) != 2, "expected distinct msg ID with same text to also push, got %d", len(sender.list()))

	// 3. Multiple fast replies within 60s of task_completed all notify (recentTaskDoneAt not deleted on first use).
	mgr.processEvent(rawEvent{
		Type:  "task_completed",
		BotID: "lark",
		Payload: map[string]any{
			"id":       "tsk_wake_1",
			"botId":    "lark",
			"status":   state.TaskStatusCompleted,
			"delivery": state.TaskDeliveryWake,
		},
	})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "lark",
		Payload: map[string]any{
			"id":    "msg_wake_1",
			"botId": "lark",
			"role":  "assistant",
			"from":  "bot:lark",
			"text":  "First fast summary",
		},
	})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "lark",
		Payload: map[string]any{
			"id":    "msg_wake_2",
			"botId": "lark",
			"role":  "assistant",
			"from":  "bot:lark",
			"text":  "Second fast follow-up",
		},
	})
	tbFailIf(t, len(sender.list()) != 4, "expected both fast wake replies within 60s to push, got %d", len(sender.list()))

	// 4. Advance past 60s wake window: fast non-explicit reply (<5s) is suppressed.
	clock = clock.Add(70 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "lark",
		Payload: map[string]any{
			"id":         "msg_fast_interactive",
			"botId":      "lark",
			"role":       "assistant",
			"from":       "bot:lark",
			"text":       "Quick interactive reply",
			"durationMs": 1500,
		},
	})
	tbFailIf(t, len(sender.list()) != 4, "expected fast <5s interactive reply to be suppressed, got %d", len(sender.list()))

	// 5. Synced message from another peer with send_message tool (or durationMs>=5000) delivers once,
	//    and subsequent message_updated with the same msg ID is deduped by bot_message:<id>.
	freshTS := clock.Add(-5 * time.Second).Format(time.RFC3339Nano)
	mgr.processEvent(rawEvent{
		Type:   "message",
		BotID:  "lark",
		Synced: true,
		Payload: map[string]any{
			"id":         "msg_synced_1",
			"botId":      "lark",
			"role":       "assistant",
			"from":       "bot:lark",
			"text":       "Synced digest from mac-mini",
			"tools":      []string{"MCP Tool send_message"},
			"durationMs": 2200,
			"createdAt":  freshTS,
		},
	})
	tbFailIf(t, len(sender.list()) != 5, "expected fresh synced send_message to push, got %d", len(sender.list()))

	mgr.processEvent(rawEvent{
		Type:   "message",
		BotID:  "lark",
		Synced: true,
		Payload: map[string]any{
			"id":         "msg_synced_1",
			"botId":      "lark",
			"role":       "assistant",
			"from":       "bot:lark",
			"text":       "Synced digest from mac-mini",
			"tools":      []string{"MCP Tool send_message"},
			"durationMs": 18000,
			"createdAt":  freshTS,
		},
	})
	tbFailIf(t, len(sender.list()) != 5, "expected duplicate synced message_updated to be deduped, got %d", len(sender.list()))

	// 6. Stale historical synced message (>2m old) is ignored.
	staleTS := clock.Add(-10 * time.Minute).Format(time.RFC3339Nano)
	mgr.processEvent(rawEvent{
		Type:   "message",
		BotID:  "lark",
		Synced: true,
		Payload: map[string]any{
			"id":         "msg_synced_stale",
			"botId":      "lark",
			"role":       "assistant",
			"from":       "bot:lark",
			"text":       "Old backfilled message",
			"durationMs": 20000,
			"createdAt":  staleTS,
		},
	})
	tbFailIf(t, len(sender.list()) != 5, "expected stale synced message to be ignored, got %d", len(sender.list()))

	dedupMu.Lock()
	gotWin, ok := seenDedup["bot_message:msg_synced_1"]
	dedupMu.Unlock()
	tbFailIf(t, !ok || gotWin != botMessageDedupWindow, "expected bot_message:<id> dedup key with 10m window, got ok=%v win=%v", ok, gotWin)
}

func TestSyncedMessageGraceTimerCoalescesAndClosesCleanly(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-grace",
		Platform:  "ios",
		Env:       "production",
		BundleID:  "com.jarvislu.pebble",
		PushToken: "deadbeef4321",
		Enabled:   true,
	}))

	deliveredCh := make(chan SendRequest, 4)
	sender := &callbackSender{onSend: func(req SendRequest) { deliveredCh <- req }}
	mgr := NewManagerWithSender(store, sender)
	mgr.syncedPushGraceDelay = 30 * time.Millisecond
	defer mgr.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	// First insert without tools/duration, immediately followed by updated metadata before grace expires.
	mgr.EnqueueSyncedMessage("lark", map[string]any{
		"id":        "msg_grace_1",
		"botId":     "lark",
		"role":      "assistant",
		"from":      "bot:lark",
		"text":      "Synced grace digest",
		"createdAt": now,
	})
	mgr.EnqueueSyncedMessage("lark", map[string]any{
		"id":         "msg_grace_1",
		"botId":      "lark",
		"role":       "assistant",
		"from":       "bot:lark",
		"text":       "Synced grace digest",
		"tools":      []string{"MCP Tool send_message"},
		"durationMs": 12000,
		"createdAt":  now,
	})

	select {
	case req := <-deliveredCh:
		pl, _ := req.Payload.(APNSPayload)
		tbFailIf(t, pl.Kind != "bot_message" || pl.BotID != "lark", "unexpected synced push payload: %+v", pl)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for synced message grace delivery")
	}

	// Ensure a second grace timer pending at Close() does not panic or race.
	mgr.syncedPushGraceDelay = 5 * time.Second
	mgr.EnqueueSyncedMessage("lark", map[string]any{
		"id":         "msg_grace_close",
		"botId":      "lark",
		"role":       "assistant",
		"from":       "bot:lark",
		"text":       "Pending at close",
		"durationMs": 12000,
		"createdAt":  now,
	})
	mgr.Close()
}

type callbackSender struct {
	onSend func(SendRequest)
}

func (c *callbackSender) Mode() string { return "direct" }
func (c *callbackSender) Send(_ context.Context, req SendRequest) error {
	if c.onSend != nil {
		c.onSend(req)
	}
	return nil
}
