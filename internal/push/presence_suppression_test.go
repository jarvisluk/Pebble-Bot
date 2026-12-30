package push

import (
	"bot-hub/internal/state"
	"path/filepath"
	"sync"
	"testing"
)

func TestPushAlertActivePresenceSuppressionAndBadge(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "push_presence.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	for _, dev := range []state.PushDevice{
		{DeviceID: "mac-1", Platform: "macos", Env: "production", BundleID: "local.pebble.mac", PushToken: "tok-mac", Enabled: true},
		{DeviceID: "iphone-1", Platform: "ios", Env: "production", BundleID: "local.pebble.ios", PushToken: "tok-ios", Enabled: true},
	} {
		if err := store.UpsertPushDevice(dev); err != nil {
			t.Fatalf("UpsertPushDevice(%s): %v", dev.DeviceID, err)
		}
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()

	var (
		mu          sync.Mutex
		anyFocused  bool
		focusedDevs map[string]struct{}
		badgeVal    = 7
	)
	mgr.SetActivePresenceCheck(func(botID string) (bool, map[string]struct{}) {
		mu.Lock()
		defer mu.Unlock()
		if botID != "alpha" {
			return false, nil
		}
		cp := make(map[string]struct{}, len(focusedDevs))
		for k := range focusedDevs {
			cp[k] = struct{}{}
		}
		return anyFocused, cp
	})
	mgr.SetBadgeCountFunc(func() int {
		mu.Lock()
		defer mu.Unlock()
		return badgeVal
	})

	// 1. When Mac is viewing alpha, bot_message and task_completed are suppressed for ALL devices.
	mu.Lock()
	anyFocused = true
	focusedDevs = map[string]struct{}{"mac-1": {}}
	mu.Unlock()

	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Alpha", Body: "Reply 1"}, "active", "bot-alpha", "pebble://bot/alpha", "alpha", "", "bot_message", "bm-1", 0); sent {
		t.Fatalf("expected bot_message suppressed when anyFocused=true")
	}
	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Alpha", Body: "Task done"}, "active", "task-1", "pebble://bot/alpha", "alpha", "", "task_completed", "tc-1", 0); sent {
		t.Fatalf("expected task_completed suppressed when anyFocused=true")
	}
	if len(sender.list()) != 0 {
		t.Fatalf("expected 0 push requests sent while focused, got %d", len(sender.list()))
	}

	// 2. Approval / question / secret skip ONLY focused devices (mac-1), still reaching iphone-1 with dynamic badge=7.
	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Alpha", Body: "Approve?"}, "time-sensitive", "appr-1", "pebble://bot/alpha", "alpha", "", "approval", "ap-1", 0); !sent {
		t.Fatalf("expected approval delivered to non-focused iphone-1")
	}
	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].Token != "tok-ios" {
		t.Fatalf("expected approval sent only to tok-ios, got %+v", reqs)
	}
	apPayload, ok := reqs[0].Payload.(APNSPayload)
	if !ok || apPayload.APS.Badge == nil || *apPayload.APS.Badge != 7 {
		t.Fatalf("expected dynamic APNs badge=7, got %+v", apPayload.APS.Badge)
	}

	// 3. When ALL devices are focused, approval is suppressed on all devices,
	//    but takeover is NEVER suppressed.
	mu.Lock()
	focusedDevs = map[string]struct{}{"mac-1": {}, "iphone-1": {}}
	mu.Unlock()

	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Alpha", Body: "Question?"}, "active", "q-1", "pebble://bot/alpha", "alpha", "", "question", "q-1", 0); sent {
		t.Fatalf("expected question suppressed when all eligible devices are focused")
	}
	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Takeover", Body: "CAPTCHA"}, "time-sensitive", "tk-1", "pebble://desktop", "alpha", "local", "takeover", "tk-1", 0); !sent {
		t.Fatalf("expected takeover NEVER suppressed even when all devices are focused")
	}
	reqs = sender.list()
	if len(reqs) != 3 { // 1 approval + 2 takeover devices
		t.Fatalf("expected 3 total requests (1 approval + 2 takeover), got %d", len(reqs))
	}

	// 4. Another bot (beta) is unaffected and receives bot_message normally.
	if sent := mgr.pushAlertWithOptions(APSAlert{Title: "Beta", Body: "Hello"}, "active", "bot-beta", "pebble://bot/beta", "beta", "", "bot_message", "bm-beta", 0); !sent {
		t.Fatalf("expected bot_message for unfocused bot beta to succeed")
	}
}
