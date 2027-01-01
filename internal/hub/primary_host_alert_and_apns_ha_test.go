package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"bot-hub/internal/push"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingPushSender struct {
	mu   sync.Mutex
	reqs []push.SendRequest
}

func (r *recordingPushSender) Mode() string                 { return "direct" }
func (r *recordingPushSender) SupportsPlatform(string) bool { return true }
func (r *recordingPushSender) Send(_ context.Context, req push.SendRequest) error {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return nil
}
func (r *recordingPushSender) snapshot() []push.SendRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]push.SendRequest(nil), r.reqs...)
}

func generateTestAPNsP8PEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate p256 key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func waitForConditionHA(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	if cond() {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestPrimaryHostOfflineAlertThresholdLaptopQuietAndAutoClear(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-primary",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "deadbeef01020304",
		Enabled:   true,
	}); err != nil {
		t.Fatalf("UpsertPushDevice: %v", err)
	}

	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "sessions.json"),
		Node: &config.NodeConfig{
			ID:           "mac-mini",
			Name:         "Mac mini",
			PriorityTier: protocol.PeerPriorityPrimary,
		},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	sender := &recordingPushSender{}
	h.push.SetSender(sender)
	h.SetPrimaryHostOfflineAlertDelay(60 * time.Millisecond)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// 1. Portable laptop (standard / on_demand / alwaysOn=false) going offline MUST NEVER alert.
	alwaysOff := false
	h.ObservePrimaryHostPeer("macbook-pro", "MacBook Pro", protocol.PeerPriorityStandard, nil, true)
	h.ObservePrimaryHostPeer("macbook-pro", "MacBook Pro", protocol.PeerPriorityStandard, nil, false)
	h.ObservePrimaryHostPeer("air-laptop", "MacBook Air", protocol.PeerPriorityOnDemand, nil, false)
	h.ObservePrimaryHostPeer("forced-off", "Desktop Forced Off", protocol.PeerPriorityPrimary, &alwaysOff, false)

	// 2. Always-on primary host ("predator") briefly flaps offline and recovers BEFORE threshold -> NO alert.
	h.ObservePrimaryHostPeer("predator", "Acer Predator", protocol.PeerPriorityPrimary, nil, true)
	h.ObservePrimaryHostPeer("predator", "Acer Predator", protocol.PeerPriorityPrimary, nil, false)
	<-time.After(15 * time.Millisecond)
	h.NotePeerHostOnline("predator")

	// Wait past threshold to ensure neither laptops nor recovered primary triggered anything.
	<-time.After(120 * time.Millisecond)
	if alerts := h.ActivePrimaryHostOfflineAlerts(); len(alerts) != 0 {
		t.Fatalf("expected 0 active alerts for laptops & brief flap, got %+v", alerts)
	}
	if reqs := sender.snapshot(); len(reqs) != 0 {
		t.Fatalf("expected 0 phone pushes for laptops & brief flap, got %+v", reqs)
	}

	// 3. Always-on primary host stays offline past threshold -> 1 phone push + topbar banner alert.
	h.ObservePrimaryHostPeer("predator", "Acer Predator", protocol.PeerPriorityPrimary, nil, false)
	waitForConditionHA(t, 2*time.Second, func() bool {
		return len(h.ActivePrimaryHostOfflineAlerts()) == 1 && len(sender.snapshot()) == 1
	}, "always-on primary host offline alert + phone push")

	active := h.ActivePrimaryHostOfflineAlerts()
	if active[0].HostID != "predator" || active[0].HostName != "Acer Predator" {
		t.Fatalf("unexpected active alert: %+v", active[0])
	}

	reqs := sender.snapshot()
	pl, ok := reqs[0].Payload.(push.APNSPayload)
	if !ok || pl.APS.Alert == nil {
		t.Fatalf("expected APNSPayload with Alert, got %+v", reqs[0].Payload)
	}
	if pl.Kind != "system_primary_host_offline" {
		t.Fatalf("expected kind=system_primary_host_offline, got %q", pl.Kind)
	}
	combined := pl.APS.Alert.Title + " " + pl.APS.Alert.Body
	if !strings.Contains(combined, "Acer Predator") {
		t.Fatalf("expected human host name in alert, got %q", combined)
	}
	for _, forbidden := range []string{"-32000", "tsk_", "rpl_", "rpc", "err="} {
		if strings.Contains(strings.ToLower(combined), forbidden) {
			t.Fatalf("alert leaked forbidden internal token %q: %q", forbidden, combined)
		}
	}

	// 4. Primary host comes back online -> topbar banner clears automatically & broadcasts event.
	h.NotePeerHostOnline("predator")
	waitForConditionHA(t, 2*time.Second, func() bool {
		return len(h.ActivePrimaryHostOfflineAlerts()) == 0
	}, "auto-clear primary host offline banner on reconnect")

	sawClearedEvent := false
	deadline := time.After(2 * time.Second)
	for !sawClearedEvent {
		select {
		case evt := <-evCh:
			if evt.Type == "primary_host_offline_alerts" {
				if m, ok := evt.Payload.(map[string]any); ok {
					if list, ok := m["alerts"].([]PrimaryHostOfflineAlert); ok && len(list) == 0 {
						sawClearedEvent = true
					}
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for cleared primary_host_offline_alerts broadcast")
		}
	}
}

func TestPrimaryHostOfflineAlertCrossHostFoldDedup(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()
	storeA, err := state.NewStore(filepath.Join(dirA, "sessions.json"))
	if err != nil {
		t.Fatalf("storeA: %v", err)
	}
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(dirB, "sessions.json"))
	if err != nil {
		t.Fatalf("storeB: %v", err)
	}
	defer storeB.Close()

	dev := state.PushDevice{
		DeviceID:  "iphone-fold",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "abcdef0102030405",
		Enabled:   true,
	}
	_ = storeA.UpsertPushDevice(dev)
	_ = storeB.UpsertPushDevice(dev)

	sharedSender := &recordingPushSender{}
	var dedupMu sync.Mutex
	claimed := make(map[string]bool)
	sharedDedup := func(_ context.Context, key string, _ time.Duration) bool {
		dedupMu.Lock()
		defer dedupMu.Unlock()
		if claimed[key] {
			return false
		}
		claimed[key] = true
		return true
	}

	mgrA := push.NewManagerWithSender(storeA, sharedSender)
	defer mgrA.Close()
	mgrB := push.NewManagerWithSender(storeB, sharedSender)
	defer mgrB.Close()
	mgrA.SetAlertDedup(sharedDedup)
	mgrB.SetAlertDedup(sharedDedup)

	ts := time.Date(2027, 1, 1, 4, 2, 10, 0, time.UTC)
	mgrA.NotifyPrimaryHostOfflineAlert("predator", "Acer Predator", ts)
	mgrB.NotifyPrimaryHostOfflineAlert("predator", "Acer Predator", ts.Add(18*time.Second))

	waitForConditionHA(t, 2*time.Second, func() bool {
		return len(sharedSender.snapshot()) >= 1
	}, "at least 1 collapsed phone push")
	<-time.After(100 * time.Millisecond)

	reqs := sharedSender.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("expected cross-host primary offline alert to fold into exactly 1 push, got %d: %+v", len(reqs), reqs)
	}
	if reqs[0].CollapseID != "primary-host-offline-predator" {
		t.Fatalf("unexpected collapseID: %q", reqs[0].CollapseID)
	}
}

func TestAPNsVaultHASyncRelayAndLaptopIsolation(t *testing.T) {
	t.Parallel()
	pemKey := generateTestAPNsP8PEM(t)

	meshOn := true
	// Host A: Always-on primary (Mac mini) with local APNs .p8 configured.
	dirA := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(dirA, "sessions.json"))
	if err != nil {
		t.Fatalf("storeA: %v", err)
	}
	defer storeA.Close()
	cfgA := &config.HubConfig{
		StateFile: filepath.Join(dirA, "sessions.json"),
		Node:      &config.NodeConfig{ID: "mac-mini", Name: "Mac mini", PriorityTier: protocol.PeerPriorityPrimary},
		Mesh:      &config.MeshConfig{Enabled: &meshOn, ListenAddr: "127.0.0.1:0"},
		Push: config.PushConfig{
			APNs: config.APNsConfig{
				KeyPEM:     pemKey,
				KeyID:      "KEY1234567",
				TeamID:     "TEAM123456",
				BundleID:   "local.pebble.mobile",
				DefaultEnv: "sandbox",
			},
		},
	}
	hubA := New(cfgA, storeA, nil, harness.NewRegistry())
	defer hubA.Close()
	if err := hubA.SyncAPNsCredentialsWithVault(); err != nil {
		t.Fatalf("hubA SyncAPNsCredentialsWithVault: %v", err)
	}
	svcA, err := hubA.EnsureVault()
	if err != nil {
		t.Fatalf("hubA EnsureVault: %v", err)
	}

	// Bots and external agents MUST NEVER be able to checkout APNs credentials.
	if _, cErr := hubA.CheckoutVault(context.Background(), "bot", VaultCheckoutParams{
		ItemID: VaultAPNsCredentialsItemID,
		BotID:  "forge",
	}); cErr == nil {
		t.Fatal("expected bot CheckoutVault for APNs credentials to fail")
	}

	// Host B: Always-on primary (Acer Predator) WITHOUT local APNs .p8 file.
	dirB := t.TempDir()
	storeB, err := state.NewStore(filepath.Join(dirB, "sessions.json"))
	if err != nil {
		t.Fatalf("storeB: %v", err)
	}
	defer storeB.Close()
	cfgB := &config.HubConfig{
		StateFile: filepath.Join(dirB, "sessions.json"),
		Node:      &config.NodeConfig{ID: "predator", Name: "Acer Predator", PriorityTier: protocol.PeerPriorityPrimary},
		Mesh:      &config.MeshConfig{Enabled: &meshOn, ListenAddr: "127.0.0.1:0"},
	}
	hubB := New(cfgB, storeB, nil, harness.NewRegistry())
	defer hubB.Close()
	if hubB.push.IsConfigured() {
		t.Fatal("expected hubB push initially unconfigured before Vault sync")
	}
	svcB, err := hubB.EnsureVault()
	if err != nil {
		t.Fatalf("hubB EnsureVault: %v", err)
	}
	mnA, mnB := hubA.MeshNode(), hubB.MeshNode()
	_ = mnA.PinPeerPQPublicKey(mnB.PeerID(), mnB.Identity().PQPublicKey)
	_ = mnB.PinPeerPQPublicKey(mnA.PeerID(), mnA.Identity().PQPublicKey)

	// Sync encrypted Vault bundle from A -> B (both are always-on primary hosts).
	pubB := svcB.Keyring().KEMPublic()
	bundleAB, err := svcA.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		RecipientPub:    &pubB,
		RecipientPeerID: mnB.PeerID().String(),
	})
	if err != nil {
		t.Fatalf("BuildSyncBundle A->B: %v", err)
	}
	bundleAB = FilterVaultSyncBundleForPeer(bundleAB, true)
	if _, err := svcB.ApplySyncBundleDetailed(bundleAB); err != nil {
		t.Fatalf("ApplySyncBundleDetailed on B: %v", err)
	}
	if !hubB.ReloadAPNsSenderFromVault() {
		t.Fatal("expected always-on host B to hot-activate APNs sender from encrypted Vault")
	}
	if st := hubB.push.Status(); !st.Configured || st.Mode != "direct" {
		t.Fatalf("expected hubB push configured in direct mode, got %+v", st)
	}

	// Verify host B can now immediately clean up synced Live Activity when host A goes offline.
	_ = storeB.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-ha",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "1122334455667788",
		LiveActivityStartToken: "start-tok-1",
		Enabled:                true,
	})
	_ = storeB.SetPushActivityToken("iphone-ha", "bots", "act-tok-from-a")
	recB := &recordingPushSender{}
	hubB.push.SetSender(recB)
	hubB.push.HandleRemoteHostOffline("mac-mini", []string{"forge"}, []string{"tsk_1"})
	waitForConditionHA(t, 2*time.Second, func() bool {
		return len(recB.snapshot()) >= 1
	}, "host B live activity end push after host A offline")
	endReq := recB.snapshot()[0]
	if endReq.PushType != push.PushTypeLiveActivity {
		t.Fatalf("expected liveactivity end push from surviving host B, got %+v", endReq)
	}

	// Host C: Portable laptop (MacBook Pro, standard tier) MUST NEVER receive or activate APNs credentials.
	dirC := t.TempDir()
	storeC, err := state.NewStore(filepath.Join(dirC, "sessions.json"))
	if err != nil {
		t.Fatalf("storeC: %v", err)
	}
	defer storeC.Close()
	cfgC := &config.HubConfig{
		StateFile: filepath.Join(dirC, "sessions.json"),
		Node:      &config.NodeConfig{ID: "mbp", Name: "MacBook Pro", PriorityTier: protocol.PeerPriorityStandard},
		Mesh:      &config.MeshConfig{Enabled: &meshOn, ListenAddr: "127.0.0.1:0"},
	}
	hubC := New(cfgC, storeC, nil, harness.NewRegistry())
	defer hubC.Close()
	svcC, err := hubC.EnsureVault()
	if err != nil {
		t.Fatalf("hubC EnsureVault: %v", err)
	}
	mnC := hubC.MeshNode()
	_ = mnA.PinPeerPQPublicKey(mnC.PeerID(), mnC.Identity().PQPublicKey)
	_ = mnC.PinPeerPQPublicKey(mnA.PeerID(), mnA.Identity().PQPublicKey)
	pubC := svcC.Keyring().KEMPublic()
	rawBundleAC, err := svcA.BuildSyncBundleWithOptions(vault.SyncBundleOptions{
		RecipientPub:    &pubC,
		RecipientPeerID: mnC.PeerID().String(),
	})
	if err != nil {
		t.Fatalf("BuildSyncBundle A->C: %v", err)
	}
	filteredAC := FilterVaultSyncBundleForPeer(rawBundleAC, false)
	for _, rec := range filteredAC.Records {
		if IsAPNsVaultRecord(rec) {
			t.Fatalf("APNs credential record leaked into bundle for portable laptop: %+v", rec.ID)
		}
	}
	if _, err := svcC.ApplySyncBundleDetailed(filteredAC); err != nil {
		t.Fatalf("ApplySyncBundleDetailed on C: %v", err)
	}
	if hubC.ReloadAPNsSenderFromVault() {
		t.Fatal("portable laptop must never activate APNs sender from Vault")
	}
	if hubC.push.IsConfigured() {
		t.Fatal("expected portable laptop push to remain unconfigured")
	}
}

func TestLookupPeerAlwaysOnRoleConcurrentWithRemoveClusterHost(t *testing.T) {
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	alwaysOn := true
	cfg := &config.HubConfig{
		StateFile: filepath.Join(dir, "sessions.json"),
		Node:      &config.NodeConfig{ID: "local-primary", Name: "Local Primary", PriorityTier: protocol.PeerPriorityPrimary},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "peer-a", Label: "Peer A", AlwaysOn: &alwaysOn, PriorityTier: protocol.PeerPriorityPrimary},
				{ID: "peer-b", Label: "Peer B", PriorityTier: protocol.PeerPriorityStandard},
			},
		},
	}
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = h.IsPeerAlwaysOnPrimary("peer-a")
			_ = h.IsLocalAlwaysOnPrimary()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			_ = h.RemoveClusterHost("peer-b")
		}
	}()
	wg.Wait()
}
