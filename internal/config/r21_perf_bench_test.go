package config

import (
	"slices"
	"strings"
	"testing"
)

func BenchmarkR21_DistilledSkillIndex(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		entries := DistilledSkillIndex()
		if len(entries) != 2 {
			b.Fatalf("expected 2 entries, got %d", len(entries))
		}
	}
}

func BenchmarkR21_MatchSkillsForTurn1_Hit(b *testing.B) {
	paths := []string{"internal/config/config.go", "internal/hub/ripple.go"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		matched := MatchSkillsForTurn1("please configure pebble settings and spawn a ripple", "coordinator", paths)
		if len(matched) == 0 {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkR21_MatchSkillsForTurn1_Miss(b *testing.B) {
	paths := []string{"README.md"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		matched := MatchSkillsForTurn1("summarize the quarterly release notes briefly", "worker", paths)
		if len(matched) != 0 {
			b.Fatalf("expected no match, got %d", len(matched))
		}
	}
}

func TestR21_DistilledSkillIndexIsolationAndParity(t *testing.T) {
	first := DistilledSkillIndex()
	if len(first) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(first))
	}
	wantSetupSHA := contentSHA256(PebbleSetupSkillText())
	wantRippleSHA := contentSHA256(PebbleRippleSkillText())
	if first[0].SHA256 != wantSetupSHA || first[1].SHA256 != wantRippleSHA {
		t.Fatalf("sha mismatch: got %q/%q want %q/%q", first[0].SHA256, first[1].SHA256, wantSetupSHA, wantRippleSHA)
	}
	// Mutating returned slice and triggers must not affect subsequent calls.
	first[0].Name = "mutated"
	first[0].Triggers[0] = "mutated-trigger"
	second := DistilledSkillIndex()
	if second[0].Name != PebbleSetupSkillName {
		t.Fatalf("cached entry mutated: got %q", second[0].Name)
	}
	if second[0].Triggers[0] == "mutated-trigger" {
		t.Fatalf("cached triggers mutated: got %v", second[0].Triggers)
	}
	if err := ValidateSkillIndex(second); err != nil {
		t.Fatalf("ValidateSkillIndex failed: %v", err)
	}
	// Check MatchSkillsForTurn1 parity for ASCII, CJK, coordinator shortcut, and miss.
	m1 := MatchSkillsForTurn1("help me configure pebble model settings", "", nil)
	if len(m1) != 1 || m1[0].Name != PebbleSetupSkillName {
		t.Fatalf("unexpected ASCII match: %+v", m1)
	}
	m2 := MatchSkillsForTurn1("请帮我并行拆解任务", "", nil)
	if len(m2) != 1 || m2[0].Name != PebbleRippleSkillName {
		t.Fatalf("unexpected CJK match: %+v", m2)
	}
	m3 := MatchSkillsForTurn1("hello", "coordinator", nil)
	if len(m3) != 1 || m3[0].Name != PebbleRippleSkillName {
		t.Fatalf("unexpected coordinator match: %+v", m3)
	}
	m4 := MatchSkillsForTurn1("just a random sentence about weather", "", nil)
	if len(m4) != 0 {
		t.Fatalf("expected miss, got %+v", m4)
	}
	if !slices.ContainsFunc(second[0].Triggers, func(s string) bool { return strings.EqualFold(s, "pebble") }) {
		t.Fatalf("expected pebble trigger in %v", second[0].Triggers)
	}
}
