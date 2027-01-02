package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestManifestEd25519SignatureVerification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate other key: %v", err)
	}
	body := []byte(`{"schemaVersion":1,"channels":{"stable":{"version":"1.2.3","tag":"v1.2.3","url":"https://github.com/jarvisluk/Pebble-Bot/releases/tag/v1.2.3"}}}`)
	sig := ed25519.Sign(priv, body)
	sigB64 := base64.StdEncoding.EncodeToString(sig)
	sigHex := hex.EncodeToString(sig)

	pubB64 := base64.StdEncoding.EncodeToString(pub)
	pubHex := hex.EncodeToString(pub)

	keysB64, err := ParseManifestPublicKeys([]string{pubB64})
	if err != nil || len(keysB64) != 1 {
		t.Fatalf("parse base64 pubkey failed: %v", err)
	}
	keysHex, err := ParseManifestPublicKeys([]string{pubHex})
	if err != nil || len(keysHex) != 1 {
		t.Fatalf("parse hex pubkey failed: %v", err)
	}

	if err := VerifyManifestSignature(body, sigB64, keysB64); err != nil {
		t.Fatalf("expected valid base64 sig, got %v", err)
	}
	if err := VerifyManifestSignature(body, sigHex, keysHex); err != nil {
		t.Fatalf("expected valid hex sig, got %v", err)
	}
	if err := VerifyManifestSignature(body, sigB64, []ed25519.PublicKey{otherPub}); ErrorCodeOf(err) != ErrCodeSignatureInvalid {
		t.Fatalf("expected ErrCodeSignatureInvalid for wrong key, got %v", err)
	}
	tampered := append([]byte(nil), body...)
	tampered[10] ^= 0xff
	if err := VerifyManifestSignature(tampered, sigB64, keysB64); ErrorCodeOf(err) != ErrCodeSignatureInvalid {
		t.Fatalf("expected ErrCodeSignatureInvalid for tampered body, got %v", err)
	}
}

func TestCheckerManifestSignatureAndYanked(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	manifestBytes, _ := json.Marshal(Manifest{
		SchemaVersion: 1,
		Channels: map[string]*ReleaseInfo{
			ChannelStable: {
				Version:        "2.0.0",
				Tag:            "v2.0.0",
				URL:            "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v2.0.0",
				Build:          200,
				RolloutPercent: 100,
			},
			ChannelPrerelease: {
				Version:    "2.1.0-rc.1",
				Tag:        "v2.1.0-rc.1",
				URL:        "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v2.1.0-rc.1",
				Prerelease: true,
				Yanked:     true,
			},
		},
	})
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifestBytes))
	serveSig := true

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(manifestBytes)
		case "/update.json.sig":
			if !serveSig {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(sig))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Checker{
		ManifestURL:              srv.URL + "/update.json",
		CurrentVersion:           "1.0.0",
		AllowPrivateHosts:        true,
		ManifestPublicKeys:       []string{base64.StdEncoding.EncodeToString(pub)},
		RequireManifestSignature: true,
	}

	info, _, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil {
		t.Fatalf("expected valid signed manifest check, got %v", err)
	}
	if info == nil || info.Version != "2.0.0" || info.Build != 200 {
		t.Fatalf("unexpected release info: %+v", info)
	}

	// Yanked prerelease must be skipped; falls back to stable 2.0.0.
	preInfo, _, err := c.Check(context.Background(), ChannelPrerelease, "", "", nil)
	if err != nil {
		t.Fatalf("expected prerelease check success, got %v", err)
	}
	if preInfo == nil || preInfo.Version != "2.0.0" {
		t.Fatalf("expected yanked prerelease skipped in favor of 2.0.0, got %+v", preInfo)
	}

	// Missing signature fails in strict mode.
	serveSig = false
	if _, _, err := c.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeSignatureInvalid {
		t.Fatalf("expected signature_invalid when sig missing in strict mode, got %v", err)
	}

	// Missing signature succeeds in non-strict mode.
	c.RequireManifestSignature = false
	if _, _, err := c.Check(context.Background(), ChannelStable, "", "", nil); err != nil {
		t.Fatalf("expected non-strict missing sig to pass, got %v", err)
	}
}

func TestIsDowngradeAndRolloutEligible(t *testing.T) {
	if !IsDowngrade(99, 100) {
		t.Fatal("expected build 99 < 100 to be downgrade")
	}
	if IsDowngrade(100, 100) || IsDowngrade(101, 100) || IsDowngrade(0, 100) || IsDowngrade(99, 0) {
		t.Fatal("unexpected downgrade classification")
	}
	if !IsRolloutEligible("host-a", "2.0.0", 0) || !IsRolloutEligible("host-a", "2.0.0", 100) {
		t.Fatal("0 and 100 rolloutPercent must always be eligible")
	}
	eligibleCount := 0
	for i := 0; i < 200; i++ {
		id := "node-" + string(rune('a'+(i%26))) + hex.EncodeToString([]byte{byte(i)})
		if IsRolloutEligible(id, "2.0.0", 25) {
			eligibleCount++
		}
	}
	if eligibleCount == 0 || eligibleCount == 200 {
		t.Fatalf("expected partial rollout around 25%%, got %d/200", eligibleCount)
	}
	if IsRolloutEligible("fixed-node", "2.0.0", 30) != IsRolloutEligible("fixed-node", "2.0.0", 30) {
		t.Fatal("rollout eligibility must be deterministic")
	}
}

func TestFallbackURLsMirrorRetry(t *testing.T) {
	var hits []string
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "primary:"+r.URL.Path)
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer primary.Close()

	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "mirror:"+r.URL.Path)
		_, _ = w.Write([]byte("mirror-ok"))
	}))
	defer mirror.Close()

	c := &Checker{
		WebBase:           primary.URL,
		AllowPrivateHosts: true,
		DisableGHAuth:     true,
	}
	raw, err := c.fetchReleaseAssetBytes(context.Background(), primary.Client(), "jarvisluk/Pebble-Bot", "v1.0.0", "SHA256SUMS.txt", 4096, mirror.URL)
	if err != nil {
		t.Fatalf("expected mirror fallback to succeed, got %v", err)
	}
	if string(raw) != "mirror-ok" {
		t.Fatalf("unexpected body %q", string(raw))
	}
	if len(hits) != 2 || !strings.HasPrefix(hits[0], "primary:") || !strings.HasPrefix(hits[1], "mirror:") {
		t.Fatalf("unexpected hit sequence: %v", hits)
	}
}

func TestRollbackGuardAndConfirmHealthy(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "pebble")
	backup := target + ".prev"
	if err := os.WriteFile(target, []byte("new-bad-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("old-good-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writePendingHealthMarker(dir, pendingHealthMarker{
		TargetPath:      target,
		BackupPath:      backup,
		PreviousVersion: "1.0.0",
		NewVersion:      "1.1.0",
		Attempts:        0,
	}); err != nil {
		t.Fatal(err)
	}

	// First boot increments attempts and does not roll back yet.
	if ev := RollbackGuard(dir, "1.1.0"); ev != nil {
		t.Fatalf("first boot must not rollback immediately, got %+v", ev)
	}

	// Second boot without ConfirmHealthy triggers rollback.
	ev := RollbackGuard(dir, "1.1.0")
	if ev == nil || ev.FromVersion != "1.1.0" || ev.ToVersion != "1.0.0" {
		t.Fatalf("expected rollback event 1.1.0->1.0.0, got %+v", ev)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "old-good-binary" {
		t.Fatalf("expected restored backup content, got %q err=%v", string(got), err)
	}

	// ConfirmHealthy removes marker and backup files.
	if err := os.WriteFile(target+".bak", []byte("stale"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmHealthy(dir, target); err != nil {
		t.Fatalf("confirm healthy failed: %v", err)
	}
	if _, err := os.Stat(target + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("expected .bak cleaned up, got err=%v", err)
	}
}

func TestAutoApplyConfigPersistence(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(Options{StateDir: dir, CurrentVersion: "1.0.0", CurrentBuild: 10})
	if !mgr.Status().Config.AutoApply {
		t.Fatal("expected AutoApply default true")
	}
	off := false
	stOff, err := mgr.UpdateConfig(ConfigPatch{AutoApply: &off})
	if err != nil {
		t.Fatalf("update config off failed: %v", err)
	}
	if stOff.Config.AutoApply {
		t.Fatal("expected AutoApply false")
	}
	if NewManager(Options{StateDir: dir, CurrentVersion: "1.0.0", CurrentBuild: 10}).Status().Config.AutoApply {
		t.Fatal("expected AutoApply=false persisted across reload")
	}

	on := true
	st, err := mgr.UpdateConfig(ConfigPatch{AutoApply: &on})
	if err != nil {
		t.Fatalf("update config failed: %v", err)
	}
	if !st.Config.AutoApply {
		t.Fatal("expected AutoApply true")
	}

	mgr2 := NewManager(Options{StateDir: dir, CurrentVersion: "1.0.0", CurrentBuild: 10})
	if !mgr2.Status().Config.AutoApply {
		t.Fatal("expected AutoApply persisted across reload")
	}

	// Downgrade build is blocked on StartApply without Force.
	fakeBin := filepath.Join(dir, "pebble")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr2 = NewManager(Options{StateDir: dir, CurrentVersion: "1.0.0", CurrentBuild: 10, InstallTargetPath: fakeBin})
	mgr2.mu.Lock()
	mgr2.latest = &ReleaseInfo{Version: "1.1.0", Tag: "v1.1.0", Build: 5}
	mgr2.latestCh = ChannelStable
	mgr2.mu.Unlock()
	// In-place binary self-update is unsupported on Windows (covered by TestDetectInstallTargetWindows).
	if runtime.GOOS != "windows" {
		if _, err := mgr2.StartApply(context.Background(), ApplyOptions{}); ErrorCodeOf(err) != ErrCodeDowngradeBlocked {
			t.Fatalf("expected downgrade_blocked error, got %v", err)
		}
	}
}
