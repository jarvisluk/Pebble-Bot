package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"context"
	"sync"
	"testing"
	"time"
)

func baselineProbeSingleTargetR18(s *Scheduler, ctx context.Context, targets []string, peerProbe func(context.Context, string) bool) (anyAlive bool, minUnreachable time.Duration, hasTargets bool) {
	results := make([]bool, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, peerURL string) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			results[idx] = peerProbe(pctx, peerURL)
		}(i, target)
	}
	wg.Wait()
	now, targetSet := s.currentTime(), make(map[string]struct{}, len(targets))
	for _, t := range targets {
		targetSet[t] = struct{}{}
	}
	s.probeMu.Lock()
	if s.firstUnreachableAt == nil {
		s.firstUnreachableAt = make(map[string]time.Time)
	}
	for k := range s.firstUnreachableAt {
		if _, ok := targetSet[k]; !ok {
			delete(s.firstUnreachableAt, k)
		}
	}
	for i, target := range targets {
		if results[i] {
			delete(s.firstUnreachableAt, target)
			anyAlive = true
		} else {
			t0, ok := s.firstUnreachableAt[target]
			if !ok || t0.IsZero() || now.Before(t0) {
				t0 = now
				s.firstUnreachableAt[target] = t0
			}
			minUnreachable = now.Sub(t0)
		}
	}
	s.probeMu.Unlock()
	return anyAlive, minUnreachable, true
}

func BenchmarkR18ProbeHigherPeersSingleTarget(b *testing.B) {
	cfg := &config.HubConfig{
		Node: &config.NodeConfig{ID: "macbook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 500},
		Sync: &config.SyncConfig{
			Role:    "standby",
			PeerURL: "http://127.0.0.1:40001",
		},
	}
	h := hub.New(cfg, nil, nil, nil)
	s := New(h)
	probeFn := func(context.Context, string) bool { return true }
	s.SetPeerProbe(probeFn)
	ctx := context.Background()
	targets := higherPeerTargets(cfg)

	b.Run("Baseline_GoroutineAndMap", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			alive, _, has := baselineProbeSingleTargetR18(s, ctx, targets, probeFn)
			if !alive || !has {
				b.Fatal("expected alive")
			}
		}
	})
	b.Run("Optimized_InlineSingleTarget", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			alive, _, has := s.probeHigherPeersOnce(ctx)
			if !alive || !has {
				b.Fatal("expected alive")
			}
		}
	})
}
