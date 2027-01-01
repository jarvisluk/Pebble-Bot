package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
)

func TestDurableOpenFailureDoesNotFallbackToMemory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Place a directory at durable.db so OpenSQLiteStepStore reliably fails on disk.
	durablePath := filepath.Join(dir, "durable.db")
	if err := os.Mkdir(durablePath, 0o755); err != nil {
		t.Fatalf("Mkdir(%s): %v", durablePath, err)
	}

	h := New(&config.HubConfig{}, store, nil, nil)
	defer h.Close()

	if eng := h.DurableEngine(); eng != nil {
		t.Fatalf("expected nil DurableEngine when disk durable.db open fails, got non-nil (silent fallback)")
	}
	if sl := h.DurableStepLog(); sl != nil {
		t.Fatalf("expected nil DurableStepLog when disk durable.db open fails, got non-nil")
	}
	if !h.DurableDegraded() {
		t.Fatalf("expected DurableDegraded() = true when durable.db open fails")
	}
	if h.DurableError() == nil {
		t.Fatalf("expected non-nil DurableError() when durable.db open fails")
	}
}

func TestDurableMemoryStoreRemainsHealthy(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore(:memory:): %v", err)
	}
	defer func() { _ = store.Close() }()

	h := New(&config.HubConfig{}, store, nil, nil)
	defer h.Close()

	if eng := h.DurableEngine(); eng == nil {
		t.Fatalf("expected non-nil DurableEngine for :memory: store")
	}
	if h.DurableDegraded() {
		t.Fatalf("expected DurableDegraded() = false for :memory: store")
	}
	if h.DurableError() != nil {
		t.Fatalf("expected nil DurableError() for :memory: store, got %v", h.DurableError())
	}
}
