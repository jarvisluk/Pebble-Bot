package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"bot-hub/internal/vault"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type capturePushSender struct {
	mu     sync.Mutex
	reqs   []push.SendRequest
	err    error
	mode   string
	notify chan struct{}
}

func (s *capturePushSender) Mode() string {
	if s.mode != "" {
		return s.mode
	}
	return "apns"
}

func (s *capturePushSender) Send(_ context.Context, req push.SendRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	ch := s.notify
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return s.err
}

func (s *capturePushSender) snapshot() []push.SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]push.SendRequest, len(s.reqs))
	copy(cp, s.reqs)
	return cp
}

func waitPushCondition(t *testing.T, notify <-chan struct{}, timeout time.Duration, fn func() bool) {
	t.Helper()
	if fn() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-notify:
			if fn() {
				return
			}
		case <-ticker.C:
			if fn() {
				return
			}
		case <-timer.C:
			if fn() {
				return
			}
			t.Fatal("timed out waiting for condition")
		}
	}
}

func TestSystemAlertsAggregationDedupRecoveryAndUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "sessions.json"),
		Projects: []project.ProjectConfig{
			{ID: "proj-alpha", Name: "Alpha Repo"},
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	if err := h.Store().UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-alerts",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "tok-alerts",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}
	sender := &capturePushSender{mode: "apns", notify: make(chan struct{}, 32)}
	h.push.SetSender(sender)

	subID, sseCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	now := time.Now().UTC()

	// 1. Project branch divergence
	h.evaluateProjectDivergence(project.ProjectConfig{ID: "proj-alpha", Name: "Alpha Repo"}, &project.MirrorStatus{
		ProjectID:        "proj-alpha",
		Exists:           true,
		DefaultBranch:    "main",
		DivergedBranches: []string{"main"},
		Comparisons: []project.BranchComparison{
			{Branch: "main", DivergedPeers: []string{"mac-mini"}},
		},
	})

	// 2. Upstream sync consecutive failures (3 triggers warning)
	for i := 0; i < projectUpstreamAlertThreshold; i++ {
		h.recordProjectUpstreamFailure("proj-alpha", "fp-1", time.Minute, now.Add(time.Duration(i)*time.Minute), errors.New("auth failed"))
	}

	// 3. Model quota warning
	if err := h.Store().UpsertQuotaAlertState(state.QuotaAlertState{
		AccountKey:       "claude:acct1",
		HarnessID:        "claude",
		BucketID:         "5h",
		CycleKey:         "cyc-1",
		LastLevel:        "warn",
		LastRemainingPct: 18,
		LastResetAt:      now.Add(2 * time.Hour).Format(time.RFC3339),
		LastObservedAt:   now.Format(time.RFC3339),
		UpdatedAt:        now.Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertQuotaAlertState: %v", err)
	}

	// 4. File sync conflict
	cf1, err := h.Store().RecordSyncConflict(state.SyncConflict{
		Path:         "notes/plan.md",
		LocalHost:    "mac",
		RemoteHost:   "predator",
		WinnerSHA:    "aaa111",
		ConflictSHA:  "bbb222",
		ConflictPath: "notes/plan.conflict.md",
		Status:       "unresolved",
	})
	if err != nil {
		t.Fatalf("RecordSyncConflict: %v", err)
	}

	// 5. Vault conflict
	var vaultMu sync.Mutex
	activeVaultConflicts := []vault.SyncConflict{
		{ConflictID: "vc_1", ItemID: "item_1", Title: "GitHub Token", DetectedAt: now.Format(time.RFC3339)},
	}
	h.systemAlertsMu.Lock()
	h.vaultConflictsTestProvider = func() []vault.SyncConflict {
		vaultMu.Lock()
		defer vaultMu.Unlock()
		cp := make([]vault.SyncConflict, len(activeVaultConflicts))
		copy(cp, activeVaultConflicts)
		return cp
	}
	h.systemAlertsMu.Unlock()

	// 6. Update auto-rollback
	rb := &update.RollbackEvent{
		FromVersion: "0.3.264",
		ToVersion:   "0.3.263",
		Reason:      "startup_health_check_failed",
		At:          now.Format(time.RFC3339),
	}
	h.SetUpdateRollbackProvider(func() *update.RollbackEvent {
		return rb
	})

	alerts := h.SyncSystemAlerts()
	byCode := make(map[string]SystemAlert, len(alerts))
	for _, a := range alerts {
		byCode[a.Code] = a
	}

	for _, code := range []string{
		SystemAlertCodeProjectDiverged,
		SystemAlertCodeProjectSyncFailed,
		SystemAlertCodeModelQuotaWarning,
		SystemAlertCodeFileConflict,
		SystemAlertCodeVaultConflict,
		SystemAlertCodeUpdateRollback,
	} {
		a, ok := byCode[code]
		if !ok {
			t.Fatalf("expected active system alert %q in %+v", code, alerts)
		}
		if a.ActionTarget.Tab == "" || a.ActionTarget.DeepLink == "" {
			t.Fatalf("alert %q missing actionTarget: %+v", code, a.ActionTarget)
		}
	}

	// Verify file_conflict + vault_conflict + update_rollback each dispatched exactly 1 deduplicated push with structured PushLoc.
	waitPushCondition(t, sender.notify, 2*time.Second, func() bool {
		var filePushes, vaultPushes, rbPushes int
		for _, r := range sender.snapshot() {
			if pl, ok := r.Payload.(push.APNSPayload); ok {
				switch pl.Kind {
				case "system_file_conflict":
					if pl.Loc != nil && pl.Loc.TitleKey == push.LocKeySystemFileConflictTitleOne {
						filePushes++
					}
				case "system_vault_conflict":
					if pl.Loc != nil && pl.Loc.TitleKey == push.LocKeySystemVaultConflictTitleOne {
						vaultPushes++
					}
				case "system_update_rollback":
					if pl.Loc != nil && pl.Loc.TitleKey == push.LocKeySystemUpdateRollbackTitle && pl.Loc.BodyKey == push.LocKeySystemUpdateRollbackBody {
						rbPushes++
					}
				}
			}
		}
		return filePushes == 1 && vaultPushes == 1 && rbPushes == 1
	})

	// Repeated SyncSystemAlerts with unchanged state MUST NOT send duplicate pushes.
	for i := 0; i < 5; i++ {
		h.SyncSystemAlerts()
	}
	// Drain any unexpected push briefly via timer channel (never bare time.Sleep).
	quietTimer := time.NewTimer(40 * time.Millisecond)
	defer quietTimer.Stop()
	select {
	case <-sender.notify:
	case <-quietTimer.C:
	}
	var filePushes, vaultPushes, rbPushes int
	for _, r := range sender.snapshot() {
		if pl, ok := r.Payload.(push.APNSPayload); ok {
			switch pl.Kind {
			case "system_file_conflict":
				filePushes++
			case "system_vault_conflict":
				vaultPushes++
			case "system_update_rollback":
				rbPushes++
			}
		}
	}
	if filePushes != 1 || vaultPushes != 1 || rbPushes != 1 {
		t.Fatalf("expected 1 push each without spam, got file=%d vault=%d rollback=%d", filePushes, vaultPushes, rbPushes)
	}

	// Clear vault conflicts -> clears alert & resets dedup -> new conflict pushes once again.
	vaultMu.Lock()
	activeVaultConflicts = nil
	vaultMu.Unlock()
	h.SyncSystemAlerts()
	for _, a := range h.ActiveSystemAlerts() {
		if a.Code == SystemAlertCodeVaultConflict {
			t.Fatalf("expected vault_conflict to clear, got %+v", a)
		}
	}
	vaultMu.Lock()
	activeVaultConflicts = []vault.SyncConflict{
		{ConflictID: "vc_2", ItemID: "item_2", Title: "AWS Key", DetectedAt: now.Format(time.RFC3339)},
	}
	vaultMu.Unlock()
	h.SyncSystemAlerts()
	waitPushCondition(t, sender.notify, 2*time.Second, func() bool {
		n := 0
		for _, r := range sender.snapshot() {
			if pl, ok := r.Payload.(push.APNSPayload); ok && pl.Kind == "system_vault_conflict" {
				n++
			}
		}
		return n == 2
	})

	// Resolve file conflict -> alert clears & dedup resets -> new conflict pushes once more.
	if _, err := h.Store().ResolveSyncConflict(cf1.ConflictID, "keep_local"); err != nil {
		t.Fatalf("ResolveSyncConflict: %v", err)
	}
	afterResolve := h.SyncSystemAlerts()
	for _, a := range afterResolve {
		if a.Code == SystemAlertCodeFileConflict {
			t.Fatalf("expected file_conflict to clear after resolution, got %+v", a)
		}
	}

	// Re-trigger multiple file conflicts after recovery -> pushes plural PushLoc + clean fallback title!
	if _, err := h.Store().RecordSyncConflict(state.SyncConflict{
		Path:         "notes/plan2.md",
		LocalHost:    "mac",
		RemoteHost:   "predator",
		WinnerSHA:    "ccc333",
		ConflictSHA:  "ddd444",
		ConflictPath: "notes/plan2.conflict.md",
		Status:       "unresolved",
	}); err != nil {
		t.Fatalf("RecordSyncConflict 2: %v", err)
	}
	if _, err := h.Store().RecordSyncConflict(state.SyncConflict{
		Path:         "notes/plan3.md",
		LocalHost:    "mac",
		RemoteHost:   "predator",
		WinnerSHA:    "eee555",
		ConflictSHA:  "fff666",
		ConflictPath: "notes/plan3.conflict.md",
		Status:       "unresolved",
	}); err != nil {
		t.Fatalf("RecordSyncConflict 3: %v", err)
	}
	h.SyncSystemAlerts()
	waitPushCondition(t, sender.notify, 2*time.Second, func() bool {
		n := 0
		sawPlural := false
		for _, r := range sender.snapshot() {
			if pl, ok := r.Payload.(push.APNSPayload); ok && pl.Kind == "system_file_conflict" {
				n++
				if pl.APS.Alert != nil && pl.APS.Alert.Title == "2 file sync conflicts" &&
					pl.Loc != nil && pl.Loc.TitleKey == push.LocKeySystemFileConflictTitle &&
					len(pl.Loc.TitleArgs) == 1 && pl.Loc.TitleArgs[0] == "2" {
					sawPlural = true
				}
			}
		}
		return n == 2 && sawPlural
	})

	// Dismiss update_rollback -> clears from ActiveSystemAlerts.
	if !h.DismissSystemAlert(SystemAlertCodeUpdateRollback) {
		t.Fatal("expected DismissSystemAlert(update_rollback) to return true")
	}
	for _, a := range h.ActiveSystemAlerts() {
		if a.Code == SystemAlertCodeUpdateRollback {
			t.Fatalf("expected update_rollback to be dismissed, still got %+v", a)
		}
	}

	// Verify SSE received at least one system_alerts event.
	sawSSE := false
	drainDeadline := time.After(500 * time.Millisecond)
	for !sawSSE {
		select {
		case evt := <-sseCh:
			if evt.Type == "system_alerts" {
				sawSSE = true
			}
		case <-drainDeadline:
			t.Fatal("expected system_alerts SSE event")
		}
	}
}
