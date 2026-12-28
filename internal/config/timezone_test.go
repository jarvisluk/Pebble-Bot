package config

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestDefaultTimezoneValidationAndFallback(t *testing.T) {
	var nilCfg *HubConfig
	if got := nilCfg.EffectiveDefaultTimezone(); got != "" {
		t.Fatalf("nil EffectiveDefaultTimezone = %q, want empty", got)
	}
	if got := nilCfg.EffectiveDefaultLocation(); got != time.Local {
		t.Fatalf("nil EffectiveDefaultLocation = %v, want time.Local", got)
	}

	if norm, err := NormalizeTimezone(" Asia/Shanghai "); err != nil || norm != "Asia/Shanghai" {
		t.Fatalf("NormalizeTimezone valid = (%q, %v)", norm, err)
	}
	if norm, err := NormalizeTimezone("   "); err != nil || norm != "" {
		t.Fatalf("NormalizeTimezone empty = (%q, %v)", norm, err)
	}
	if _, err := NormalizeTimezone("Local"); err == nil {
		t.Fatal("expected error for non-portable timezone Local")
	}
	if _, err := NormalizeTimezone("Mars/Olympus"); err == nil {
		t.Fatal("expected error for invalid timezone Mars/Olympus")
	}

	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)

	badCfg := &HubConfig{DefaultTimezone: "Mars/Olympus"}
	if got := badCfg.EffectiveDefaultTimezone(); got != "" {
		t.Fatalf("bad EffectiveDefaultTimezone = %q, want empty", got)
	}
	if got := badCfg.EffectiveDefaultLocation(); got != time.Local {
		t.Fatalf("bad EffectiveDefaultLocation = %v, want time.Local", got)
	}
	if !strings.Contains(buf.String(), "WARN") || !strings.Contains(buf.String(), "Mars/Olympus") {
		t.Fatalf("expected WARN log for invalid defaultTimezone, got %q", buf.String())
	}

	warnings, veto := ValidateConfigSchemaAndUnknownFields([]byte(`{"defaultTimezone":"Mars/Olympus","bots":[]}`), badCfg)
	if veto != "" {
		t.Fatalf("unexpected veto: %q", veto)
	}
	found := false
	for _, w := range warnings {
		if strings.Contains(w, "invalid defaultTimezone") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected invalid defaultTimezone warning, got %v", warnings)
	}
}

func TestTimezoneMatchesMigrationSource(t *testing.T) {
	ref := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	// Exact match and same-offset match when moving from UTC+8 to UTC+9.
	if !TimezoneMatchesMigrationSource("Asia/Shanghai", "Asia/Shanghai", "Asia/Tokyo", ref) {
		t.Fatal("exact match Asia/Shanghai -> Asia/Tokyo should match")
	}
	if !TimezoneMatchesMigrationSource("Asia/Taipei", "Asia/Shanghai", "Asia/Tokyo", ref) {
		t.Fatal("same-offset match Asia/Taipei (from Asia/Shanghai -> Asia/Tokyo) should match")
	}
	if TimezoneMatchesMigrationSource("America/New_York", "Asia/Shanghai", "Asia/Tokyo", ref) {
		t.Fatal("different-offset America/New_York should NOT match")
	}
	if TimezoneMatchesMigrationSource("Asia/Tokyo", "Asia/Shanghai", "Asia/Tokyo", ref) {
		t.Fatal("target timezone Asia/Tokyo should NOT match")
	}
	if TimezoneMatchesMigrationSource("", "Asia/Shanghai", "Asia/Tokyo", ref) {
		t.Fatal("inheriting routine (empty timezone) should NOT match")
	}

	// Same-offset target (Asia/Shanghai -> Asia/Taipei): only exact fromTZ matches.
	if !TimezoneMatchesMigrationSource("Asia/Shanghai", "Asia/Shanghai", "Asia/Taipei", ref) {
		t.Fatal("exact match Asia/Shanghai -> Asia/Taipei should match")
	}
	if TimezoneMatchesMigrationSource("Asia/Singapore", "Asia/Shanghai", "Asia/Taipei", ref) {
		t.Fatal("ambiguous same-offset Asia/Singapore should NOT match when from/to share offset")
	}
	if TimezoneMatchesMigrationSource("Asia/Taipei", "Asia/Shanghai", "Asia/Taipei", ref) {
		t.Fatal("target timezone Asia/Taipei should NOT match")
	}
}

func TestDefaultTimezonePortableSyncAndLWW(t *testing.T) {
	src := &HubConfig{
		DefaultTimezone:          "Asia/Shanghai",
		DefaultTimezoneUpdatedAt: "2026-12-20T01:00:00Z",
	}
	bSettings := ExportPortableSettings(src, "node-a")
	if bSettings.DefaultTimezone != "Asia/Shanghai" || bSettings.DefaultTimezoneUpdatedAt != "2026-12-20T01:00:00Z" {
		t.Fatalf("ExportPortableSettings mismatch: %+v", bSettings)
	}
	bFull := ExportPortable(src, "node-a")
	if bFull.DefaultTimezone != "Asia/Shanghai" || bFull.DefaultTimezoneUpdatedAt != "2026-12-20T01:00:00Z" {
		t.Fatalf("ExportPortable mismatch: %+v", bFull)
	}

	// Equality: re-applying identical bundle reports Changed=false.
	dst := &HubConfig{
		DefaultTimezone:          "Asia/Shanghai",
		DefaultTimezoneUpdatedAt: "2026-12-20T01:00:00Z",
	}
	if res, err := ApplyPortableWithOptions(dst, bSettings, PortableApplyOptions{LocalHost: "node-b"}); err != nil || res.Changed {
		t.Fatalf("expected no-op apply, got res=%+v err=%v", res, err)
	}

	// Stale remote is ignored.
	stale := PortableBundle{
		Version:                  1,
		SettingsOnly:             true,
		SourceHost:               "node-c",
		DefaultTimezone:          "America/New_York",
		DefaultTimezoneUpdatedAt: "2026-12-19T00:00:00Z",
	}
	if res, err := ApplyPortableWithOptions(dst, stale, PortableApplyOptions{LocalHost: "node-b"}); err != nil || res.Changed || dst.DefaultTimezone != "Asia/Shanghai" {
		t.Fatalf("stale remote should be ignored, got tz=%q res=%+v err=%v", dst.DefaultTimezone, res, err)
	}

	// Invalid remote is ignored with warning.
	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(origOut)
	invalid := PortableBundle{
		Version:                  1,
		SettingsOnly:             true,
		SourceHost:               "node-c",
		DefaultTimezone:          "Invalid/Nowhere",
		DefaultTimezoneUpdatedAt: "2026-12-21T00:00:00Z",
	}
	if res, err := ApplyPortableWithOptions(dst, invalid, PortableApplyOptions{LocalHost: "node-b"}); err != nil || res.Changed || dst.DefaultTimezone != "Asia/Shanghai" {
		t.Fatalf("invalid remote should be ignored, got tz=%q res=%+v err=%v", dst.DefaultTimezone, res, err)
	}
	if !strings.Contains(buf.String(), "WARN") {
		t.Fatalf("expected WARN log for invalid remote defaultTimezone, got %q", buf.String())
	}

	// Newer valid remote wins.
	newer := PortableBundle{
		Version:                  1,
		SettingsOnly:             true,
		SourceHost:               "node-c",
		DefaultTimezone:          "America/Los_Angeles",
		DefaultTimezoneUpdatedAt: "2026-12-21T00:00:00Z",
	}
	res, err := ApplyPortableWithOptions(dst, newer, PortableApplyOptions{LocalHost: "node-b"})
	if err != nil || !res.Changed || dst.DefaultTimezone != "America/Los_Angeles" || dst.DefaultTimezoneUpdatedAt != "2026-12-21T00:00:00Z" {
		t.Fatalf("newer remote should win, got tz=%q at=%q res=%+v err=%v", dst.DefaultTimezone, dst.DefaultTimezoneUpdatedAt, res, err)
	}
}
