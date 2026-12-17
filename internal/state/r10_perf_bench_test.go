package state

import (
	"bot-hub/internal/vault"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openBenchStoreR10(b *testing.B) *Store {
	b.Helper()
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	return st
}

func BenchmarkR10_GetCacheWindowProfile(b *testing.B) {
	st := openBenchStoreR10(b)
	for i := 0; i < 8; i++ {
		if err := st.UpsertCacheWindowProfile(CacheWindowProfile{
			ProfileKey:      fmt.Sprintf("claude::anthropic::model-%d", i),
			Harness:         "claude",
			Provider:        "anthropic",
			Model:           fmt.Sprintf("model-%d", i),
			Status:          "probed",
			LowerBoundSec:   300,
			UpperBoundSec:   600,
			EstimatedTTLSec: 450,
			Confidence:      0.88,
			SampleCount:     42,
		}); err != nil {
			b.Fatalf("UpsertCacheWindowProfile: %v", err)
		}
	}
	key := "claude::anthropic::model-3"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, ok, err := st.GetCacheWindowProfile(key)
		if err != nil || !ok || p.EstimatedTTLSec != 450 {
			b.Fatalf("GetCacheWindowProfile: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR10_ListCacheWindowProfiles(b *testing.B) {
	st := openBenchStoreR10(b)
	for i := 0; i < 12; i++ {
		if err := st.UpsertCacheWindowProfile(CacheWindowProfile{
			ProfileKey:      fmt.Sprintf("claude::anthropic::model-%d", i),
			Harness:         "claude",
			Provider:        "anthropic",
			Model:           fmt.Sprintf("model-%d", i),
			Status:          "probed",
			LowerBoundSec:   300,
			UpperBoundSec:   600,
			EstimatedTTLSec: 450,
			Confidence:      0.88,
			SampleCount:     42,
		}); err != nil {
			b.Fatalf("UpsertCacheWindowProfile: %v", err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListCacheWindowProfiles()
		if err != nil || len(list) != 12 {
			b.Fatalf("ListCacheWindowProfiles: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR10_AppendCacheWindowObservation_AtCap(b *testing.B) {
	st := openBenchStoreR10(b)
	key := "claude::anthropic::claude-sonnet-4-6"
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < MaxCacheWindowObservationsPerProfile; i++ {
		if _, err := st.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey:    key,
			BotID:         "bot-1",
			SessionID:     "sess-1",
			Harness:       "claude",
			Provider:      "anthropic",
			Model:         "claude-sonnet-4-6",
			Source:        "passive",
			IdleSec:       120 + (i % 600),
			Hit:           i%2 == 0,
			ContextTokens: 16000,
			CreatedAt:     base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
		}); err != nil {
			b.Fatalf("seed obs %d: %v", i, err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendCacheWindowObservation(CacheWindowObservation{
			ProfileKey:    key,
			BotID:         "bot-1",
			SessionID:     "sess-2",
			Harness:       "claude",
			Provider:      "anthropic",
			Model:         "claude-sonnet-4-6",
			Source:        "passive",
			IdleSec:       240,
			Hit:           true,
			ContextTokens: 20000,
			CreatedAt:     base.Add(time.Duration(MaxCacheWindowObservationsPerProfile+i+1) * time.Second).Format(time.RFC3339Nano),
		}); err != nil {
			b.Fatalf("AppendCacheWindowObservation: %v", err)
		}
	}
}

func BenchmarkR10_ListVaultRecords(b *testing.B) {
	st := openBenchStoreR10(b)
	now := formatFixedUTC(time.Now())
	recs := make([]vault.StoredRecord, 50)
	for i := range recs {
		recs[i] = vault.StoredRecord{
			ID:                fmt.Sprintf("vlt_%03d", i),
			Kind:              vault.KindWebsiteLogin,
			Title:             fmt.Sprintf("Service %d", i),
			URL:               fmt.Sprintf("https://svc%d.example.com", i),
			Hosts:             []string{fmt.Sprintf("svc%d.example.com", i)},
			Username:          fmt.Sprintf("user%d", i),
			EnvKeys:           []string{fmt.Sprintf("SVC_%d_KEY", i)},
			Tags:              []string{"prod", "work"},
			AllowedBots:       []string{"bot-a", "bot-b"},
			PasskeyTransports: []string{"internal"},
			KeyID:             "k1",
			SaltHex:           "00112233",
			NonceHex:          "44556677",
			CiphertextB64:     "YWJjZGVm",
			CreatedAt:         now,
			UpdatedAt:         now,
		}
	}
	if err := st.UpsertVaultRecordsBatch(recs); err != nil {
		b.Fatalf("UpsertVaultRecordsBatch: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListVaultRecords(false)
		if err != nil || len(list) != 50 {
			b.Fatalf("ListVaultRecords: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR10_GetVaultRecord(b *testing.B) {
	st := openBenchStoreR10(b)
	now := formatFixedUTC(time.Now())
	recs := make([]vault.StoredRecord, 50)
	for i := range recs {
		recs[i] = vault.StoredRecord{
			ID:            fmt.Sprintf("vlt_%03d", i),
			Kind:          vault.KindSystemKey,
			Title:         fmt.Sprintf("Key %d", i),
			EnvKeys:       []string{fmt.Sprintf("KEY_%d", i)},
			AllowedBots:   []string{"bot-a"},
			KeyID:         "k1",
			SaltHex:       "00112233",
			NonceHex:      "44556677",
			CiphertextB64: "YWJjZGVm",
			CreatedAt:     now,
			UpdatedAt:     now,
		}
	}
	if err := st.UpsertVaultRecordsBatch(recs); err != nil {
		b.Fatalf("UpsertVaultRecordsBatch: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec, ok, err := st.GetVaultRecord("vlt_025", false)
		if err != nil || !ok || rec.ID != "vlt_025" {
			b.Fatalf("GetVaultRecord: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkR10_CountPendingDeliveries(b *testing.B) {
	st := openBenchStoreR10(b)
	for i := 0; i < 400; i++ {
		d, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetTask,
			TargetID:    fmt.Sprintf("task-%d", i%20),
			Source:      "followup",
			PayloadJSON: `{"text":"hi"}`,
		})
		if err != nil {
			b.Fatalf("EnqueueAgentDelivery: %v", err)
		}
		if i < 395 {
			if err := st.AckDeliveryByID(d.ID); err != nil {
				b.Fatalf("AckDeliveryByID: %v", err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := st.CountPendingDeliveries(DeliveryTargetTask, "task-15")
		if err != nil || n < 0 {
			b.Fatalf("CountPendingDeliveries: n=%d err=%v", n, err)
		}
	}
}

func BenchmarkR10_ListPendingDeliveries_EmptyWithHistory(b *testing.B) {
	st := openBenchStoreR10(b)
	for i := 0; i < 400; i++ {
		d, err := st.EnqueueAgentDelivery(AgentDelivery{
			TargetKind:  DeliveryTargetTask,
			TargetID:    fmt.Sprintf("task-%d", i%20),
			Source:      "followup",
			PayloadJSON: `{"text":"hi"}`,
		})
		if err != nil {
			b.Fatalf("EnqueueAgentDelivery: %v", err)
		}
		if err := st.AckDeliveryByID(d.ID); err != nil {
			b.Fatalf("AckDeliveryByID: %v", err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := st.ListPendingDeliveries(DeliveryTargetTask, "task-1", 50)
		if err != nil || len(list) != 0 {
			b.Fatalf("ListPendingDeliveries: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkR10_UpdateMessageCard(b *testing.B) {
	st := openBenchStoreR10(b)
	if _, err := st.EnsureActiveSession("bot-card", "claude", "claude-sonnet-4-6"); err != nil {
		b.Fatalf("EnsureActiveSession: %v", err)
	}
	msg, err := st.AppendMessage(ChatMessage{
		BotID: "bot-card",
		Role:  "assistant",
		Text:  "Please approve",
		Card: &ChatCard{
			Kind:   "approval",
			Title:  "Run command",
			Status: "pending",
		},
	})
	if err != nil {
		b.Fatalf("AppendMessage: %v", err)
	}
	card := ChatCard{Kind: "approval", Title: "Run command", Status: "approved"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			card.Status = "approved"
		} else {
			card.Status = "pending"
		}
		if _, ok, err := st.UpdateMessageCard(msg.ID, card); err != nil || !ok {
			b.Fatalf("UpdateMessageCard: ok=%v err=%v", ok, err)
		}
	}
}
