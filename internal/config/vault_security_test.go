package config

import (
	"encoding/json"
	"testing"
)

func boolPtrTest(v bool) *bool { return &v }

func TestPortableVaultSecurityRoundTripAndLWW(t *testing.T) {
	t1 := "2026-12-20T10:00:00.000000000Z"
	t2 := "2026-12-20T10:01:00.000000000Z"

	cfg := &HubConfig{
		VaultSecurity: &VaultSecurityConfig{
			VaultAutoLockSeconds:     900,
			VaultLockOnSleep:         boolPtrTest(true),
			ClipboardClearSeconds:    60,
			RequireBiometricAutofill: boolPtrTest(true),
			UpdatedAt:                t1,
			UpdatedBy:                "mac-mini",
		},
	}

	// 1. ExportPortableSettings includes vaultSecurity and round-trips cleanly.
	bundle := ExportPortableSettings(cfg, "mac-mini")
	if bundle.VaultSecurity == nil {
		t.Fatal("expected ExportPortableSettings to include VaultSecurity")
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	var decoded PortableBundle
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	if decoded.VaultSecurity == nil ||
		decoded.VaultSecurity.VaultAutoLockSeconds != 900 ||
		decoded.VaultSecurity.ClipboardClearSeconds != 60 ||
		decoded.VaultSecurity.VaultLockOnSleep == nil || !*decoded.VaultSecurity.VaultLockOnSleep ||
		decoded.VaultSecurity.RequireBiometricAutofill == nil || !*decoded.VaultSecurity.RequireBiometricAutofill {
		t.Fatalf("unexpected decoded VaultSecurity: %+v", decoded.VaultSecurity)
	}

	// 2. Newer remote update wins.
	newer := PortableBundle{
		Version:      1,
		SettingsOnly: true,
		SourceHost:   "macbook",
		VaultSecurity: &PortableVaultSecurity{
			VaultAutoLockSeconds:     300,
			VaultLockOnSleep:         boolPtrTest(false),
			ClipboardClearSeconds:    30,
			RequireBiometricAutofill: boolPtrTest(true),
			UpdatedAt:                t2,
			UpdatedBy:                "macbook",
		},
	}
	res, err := ApplyPortableWithOptions(cfg, newer, PortableApplyOptions{LocalHost: "mac-mini", SkipDiskPersist: true})
	if err != nil || !res.Changed {
		t.Fatalf("expected newer VaultSecurity to apply: res=%+v err=%v", res, err)
	}
	if cfg.VaultSecurity.VaultAutoLockSeconds != 300 || cfg.VaultSecurity.EffectiveVaultLockOnSleep() || cfg.VaultSecurity.ClipboardClearSeconds != 30 {
		t.Fatalf("unexpected merged VaultSecurity: %+v", cfg.VaultSecurity)
	}

	// 3. Stale remote update is ignored.
	stale := PortableBundle{
		Version:      1,
		SettingsOnly: true,
		SourceHost:   "predator",
		VaultSecurity: &PortableVaultSecurity{
			VaultAutoLockSeconds:     1800,
			VaultLockOnSleep:         boolPtrTest(true),
			ClipboardClearSeconds:    120,
			RequireBiometricAutofill: boolPtrTest(true),
			UpdatedAt:                t1,
			UpdatedBy:                "predator",
		},
	}
	res, err = ApplyPortableWithOptions(cfg, stale, PortableApplyOptions{LocalHost: "mac-mini", SkipDiskPersist: true})
	if err != nil || res.Changed {
		t.Fatalf("expected stale VaultSecurity to be ignored: res=%+v err=%v", res, err)
	}
	if cfg.VaultSecurity.VaultAutoLockSeconds != 300 {
		t.Fatalf("stale update mutated VaultSecurity: %+v", cfg.VaultSecurity)
	}

	// 4. Out-of-bounds remote values are rejected without mutating local state.
	invalid := PortableBundle{
		Version:      1,
		SettingsOnly: true,
		SourceHost:   "bad-peer",
		VaultSecurity: &PortableVaultSecurity{
			VaultAutoLockSeconds:  MaxVaultAutoLockSeconds + 1,
			ClipboardClearSeconds: 60,
			UpdatedAt:             "2026-12-20T12:00:00.000000000Z",
			UpdatedBy:             "bad-peer",
		},
	}
	res, err = ApplyPortableWithOptions(cfg, invalid, PortableApplyOptions{LocalHost: "mac-mini", SkipDiskPersist: true})
	if err != nil || res.Changed {
		t.Fatalf("expected invalid VaultSecurity to be rejected: res=%+v err=%v", res, err)
	}

	// 5. Equal timestamp tie-breaks deterministically by updatedBy ("z-node" > "macbook").
	tieWin := PortableBundle{
		Version:      1,
		SettingsOnly: true,
		SourceHost:   "z-node",
		VaultSecurity: &PortableVaultSecurity{
			VaultAutoLockSeconds:     120,
			VaultLockOnSleep:         boolPtrTest(true),
			ClipboardClearSeconds:    15,
			RequireBiometricAutofill: boolPtrTest(true),
			UpdatedAt:                t2,
			UpdatedBy:                "z-node",
		},
	}
	res, err = ApplyPortableWithOptions(cfg, tieWin, PortableApplyOptions{LocalHost: "macbook", SkipDiskPersist: true})
	if err != nil || !res.Changed || cfg.VaultSecurity.UpdatedBy != "z-node" || cfg.VaultSecurity.VaultAutoLockSeconds != 120 {
		t.Fatalf("expected z-node to win equal-timestamp tie: res=%+v vs=%+v err=%v", res, cfg.VaultSecurity, err)
	}
}
