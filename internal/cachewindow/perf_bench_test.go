package cachewindow

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

func referenceBuildProbePrompt(nonce string) string {
	if strings.TrimSpace(nonce) == "" {
		nonce = "default-nonce"
	}
	var b strings.Builder
	b.Grow(15000)
	fmt.Fprintf(&b, "Prompt Cache Calibration Reference\n")
	fmt.Fprintf(&b, "Nonce: %s\n", nonce)
	fmt.Fprintf(&b, "Instruction: %s\n\n", probeInstruction)
	fmt.Fprintf(&b, "Reference Manifest (read-only calibration payload):\n")
	for i := 0; i < probeRecordCount; i++ {
		var buf [12]byte
		binary.BigEndian.PutUint64(buf[0:8], uint64(i))
		buf[8] = 0
		h := sha256.New()
		h.Write([]byte(nonce))
		h.Write([]byte{0})
		h.Write(buf[:9])
		var h1 [32]byte
		h.Sum(h1[:0])
		svc := probeServices[int(h1[0])%len(probeServices)]
		region := probeRegions[int(h1[1])%len(probeRegions)]
		state := probeStates[int(h1[2])%len(probeStates)]
		topic := probeTopics[int(h1[3])%len(probeTopics)]
		secondary := probeServices[int(h1[4])%len(probeServices)]
		altTopic := probeTopics[int(h1[5])%len(probeTopics)]
		epoch := binary.BigEndian.Uint32(h1[6:10]) % 900000
		latencyMs := 10 + (binary.BigEndian.Uint16(h1[10:12]) % 4800)
		shardID := binary.BigEndian.Uint16(h1[12:14]) % 4096
		bytesCount := 4096 + (binary.BigEndian.Uint32(h1[14:18]) % 9500000)
		sig := hex.EncodeToString(h1[18:26])
		fmt.Fprintf(&b, "[rec-%03d] service=%s.%s peer=%s region=%s state=%s topic=%s/%s shard=%04d epoch=%06d latency_ms=%d bytes=%d digest=%s\n", i, svc, topic, secondary, region, state, topic, altTopic, shardID, epoch, latencyMs, bytesCount, sig)
	}
	fmt.Fprintf(&b, "\n%s\n", probeInstruction)
	return b.String()
}

func TestBuildProbePromptBitExactEquivalence(t *testing.T) {
	for _, nonce := range []string{"", "   ", "pebble-probe-abcdef0123456789-anchor-1", "custom-nonce-42"} {
		got := BuildProbePrompt(nonce)
		want := referenceBuildProbePrompt(nonce)
		if got != want {
			t.Fatalf("BuildProbePrompt(%q) mismatch (len got=%d want=%d)", nonce, len(got), len(want))
		}
	}
}

func TestRecomputeProfileLinearLowerBoundAndBucketedLogistic(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := []Observation{
		// Deliberately unsorted with duplicate IdleSec values and late outlier hits.
		{Source: SourcePassive, SessionID: "S2", IdleSec: 600, Hit: false, ObservedAt: now.Add(-1 * time.Hour)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 120, Hit: true, ObservedAt: now.Add(-2 * time.Hour)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 120, Hit: true, ObservedAt: now.Add(-1 * time.Hour)},
		{Source: SourcePassive, SessionID: "s2", IdleSec: 400, Hit: false, ObservedAt: now.Add(-2 * time.Hour)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 300, Hit: true, ObservedAt: now.Add(-1 * time.Hour)},
		{Source: SourcePassive, SessionID: "s1", IdleSec: 450, Hit: false, ObservedAt: now.Add(-1 * time.Hour)},
		{Source: SourceProbe, IdleSec: 280, Hit: true, ObservedAt: now.Add(-30 * time.Minute)},
		{Source: SourceProbe, IdleSec: 360, Hit: false, ObservedAt: now.Add(-20 * time.Minute)},
	}
	p := RecomputeProfile(obs, now)
	if p.Status != StatusProbed {
		t.Fatalf("Status = %q, want %q", p.Status, StatusProbed)
	}
	if p.LowerBoundSec != 300 {
		t.Fatalf("LowerBoundSec = %d, want 300", p.LowerBoundSec)
	}
	if p.UpperBoundSec != 360 {
		t.Fatalf("UpperBoundSec = %d, want 360", p.UpperBoundSec)
	}
	if p.EstimatedTTLSec < 300 || p.EstimatedTTLSec > 360 {
		t.Fatalf("EstimatedTTLSec = %d, want in [300, 360]", p.EstimatedTTLSec)
	}
}

func makeBenchObservations(n int, now time.Time) []Observation {
	obs := make([]Observation, n)
	for i := 0; i < n; i++ {
		// Spread idle times from 10s to 1200s with hits mostly <= 300s and misses > 300s.
		idle := 10 + (i*1190)/max(1, n-1)
		hit := idle <= 300 || (idle <= 360 && i%3 == 0)
		src := SourcePassive
		if i%25 == 0 {
			src = SourceProbe
		}
		obs[i] = Observation{
			Source:           src,
			SessionID:        fmt.Sprintf("sess-%d", i%8),
			IdleSec:          idle,
			Hit:              hit,
			ContextTokens:    32000,
			CacheReadTokens:  28000,
			CacheWriteTokens: 4000,
			ObservedAt:       now.Add(-time.Duration(i%72) * time.Hour),
		}
	}
	return obs
}

func makeNoisyBenchObservations(n int, now time.Time) []Observation {
	obs := make([]Observation, n)
	for i := 0; i < n; i++ {
		idle := 5 + i*2
		// Heavy misses in the middle with sparse late hits so lowerBound must scan back.
		hit := idle <= 200 || (idle > 200 && i%12 == 0)
		obs[i] = Observation{
			Source:           SourcePassive,
			SessionID:        fmt.Sprintf("sess-%d", i%4),
			IdleSec:          idle,
			Hit:              hit,
			ContextTokens:    32000,
			CacheReadTokens:  28000,
			CacheWriteTokens: 4000,
			ObservedAt:       now.Add(-time.Duration(i%48) * time.Hour),
		}
	}
	return obs
}

func BenchmarkRecomputeProfile_200(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeBenchObservations(200, now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RecomputeProfile(obs, now)
	}
}

func BenchmarkRecomputeProfile_1000(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeBenchObservations(1000, now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RecomputeProfile(obs, now)
	}
}

func BenchmarkRecomputeProfile_Noisy1000(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeNoisyBenchObservations(1000, now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RecomputeProfile(obs, now)
	}
}

func BenchmarkRecomputeProfileForTarget_500(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	obs := makeBenchObservations(500, now)
	target := Target{Harness: "codex", Provider: "openai", Model: "gpt-5.4"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RecomputeProfileForTarget(target, obs, now)
	}
}

func BenchmarkDecideRotation(b *testing.B) {
	in := RotationInput{
		Target:               Target{Harness: "claude", Provider: "anthropic", Model: "claude-opus-4.6"},
		Profile:              Profile{Status: StatusProbed, LowerBoundSec: 270, UpperBoundSec: 330, EstimatedTTLSec: 300, Confidence: 0.9},
		IdleSec:              285,
		CurrentContextTokens: 64000,
		ContextWindowTokens:  200000,
		EstSeedTokens:        12000,
		MinRotateTokens:      20000,
		FallbackTTLSec:       300,
		AutoRotateEnabled:    true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DecideRotation(in)
	}
}

func BenchmarkBuildProbePrompt(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BuildProbePrompt("pebble-probe-abcdef0123456789-anchor-1")
	}
}
