package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"sync"
	"testing"
)

func TestDetectDefaultHarnessConcurrentSwap(t *testing.T) {
	restoreDetect := SetHarnessDetectorForTest(func(kind string) (bool, string) {
		return kind == "opencode", "/usr/bin/" + kind
	})
	t.Cleanup(restoreDetect)

	restoreAuth := SetHarnessAuthDetectorForTest(func(_ context.Context, _ string) (string, string) {
		return "ready", ""
	})
	t.Cleanup(restoreAuth)

	reg := harness.NewRegistry()
	reg.Register(&modelCatalogHarness{kind: "opencode", models: []string{"m1"}})
	reg.Register(&modelCatalogHarness{kind: "claude", models: []string{"m2"}})

	h := &Hub{
		cfg:      &config.HubConfig{},
		registry: reg,
	}

	const workers = 6
	const iterations = 100

	var wg sync.WaitGroup
	wg.Add(workers)

	// Writers concurrently swapping detector and auth detector hooks.
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			target := "opencode"
			if i%2 == 0 {
				target = "claude"
			}
			restore := SetHarnessDetectorForTest(func(kind string) (bool, string) {
				return kind == target, "/usr/bin/" + kind
			})
			restore()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			status := "ready"
			if i%2 == 0 {
				status = "needs_login"
			}
			restore := SetHarnessAuthDetectorForTest(func(_ context.Context, _ string) (string, string) {
				return status, ""
			})
			restore()
		}
	}()

	// Readers concurrently calling detectDefaultHarness, DefaultHarness, Harnesses, and ValidateHarnessReady.
	for r := 0; r < workers-2; r++ {
		go func(id int) {
			defer wg.Done()
			ctx := context.Background()
			for i := 0; i < iterations; i++ {
				got := h.detectDefaultHarness()
				if got != "opencode" && got != "claude" {
					t.Errorf("worker %d iter %d: unexpected default harness %q", id, i, got)
					return
				}
				_ = h.DefaultHarness()
				if i%10 == 0 {
					_ = h.Harnesses(ctx)
					_ = h.ValidateHarnessReady(ctx, "opencode")
				}
			}
		}(r)
	}

	wg.Wait()
}
