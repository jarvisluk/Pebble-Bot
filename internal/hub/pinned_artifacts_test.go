package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPinnedArtifactsLifecycleIsolationAndInPlaceRefresh(t *testing.T) {
	t.Parallel()
	h, ws := newWorkspaceFilesTestHub(t)

	// Create real workspace files.
	if err := os.MkdirAll(filepath.Join(ws, "reports"), 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}
	reportPath := filepath.Join(ws, "reports", "dashboard.html")
	if err := os.WriteFile(reportPath, []byte("<h1>v1</h1>"), 0o644); err != nil {
		t.Fatalf("write report: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	// Rejects missing files, directories, and sensitive paths.
	if _, err := h.PinArtifact("alpha", "reports/missing.html", "", "user"); !errors.Is(err, ErrWorkspaceNotFound) {
		t.Fatalf("expected ErrWorkspaceNotFound, got %v", err)
	}
	if _, err := h.PinArtifact("alpha", "reports", "", "user"); !errors.Is(err, ErrWorkspaceIsDir) {
		t.Fatalf("expected ErrWorkspaceIsDir, got %v", err)
	}
	if _, err := h.PinArtifact("alpha", ".env", "", "user"); !errors.Is(err, ErrWorkspacePathBlocked) {
		t.Fatalf("expected ErrWorkspacePathBlocked, got %v", err)
	}

	// Pin v1.
	first, err := h.PinArtifact("alpha", "reports/dashboard.html", "Q4 Dashboard", "bot")
	if err != nil {
		t.Fatalf("PinArtifact v1: %v", err)
	}
	if first.Path != "reports/dashboard.html" || first.Title != "Q4 Dashboard" || first.PinnedBy != "bot" {
		t.Fatalf("unexpected first artifact: %+v", first)
	}

	// Re-pin same path updates title & timestamp in-place without duplicating entries.
	if err := os.WriteFile(reportPath, []byte("<h1>v2 updated</h1>"), 0o644); err != nil {
		t.Fatalf("update report: %v", err)
	}
	second, err := h.PinArtifact("alpha", "reports/dashboard.html", "Q4 Dashboard v2", "bot")
	if err != nil {
		t.Fatalf("PinArtifact v2: %v", err)
	}
	if second.UpdatedAt <= first.UpdatedAt {
		t.Fatalf("expected monotonic UpdatedAt: first=%s second=%s", first.UpdatedAt, second.UpdatedAt)
	}
	if second.PinnedAt != first.PinnedAt {
		t.Fatalf("expected PinnedAt preserved on in-place update: first=%s second=%s", first.PinnedAt, second.PinnedAt)
	}

	list, err := h.ListPinnedArtifacts("alpha")
	if err != nil {
		t.Fatalf("ListPinnedArtifacts: %v", err)
	}
	if len(list) != 1 || list[0].Title != "Q4 Dashboard v2" || list[0].Missing {
		t.Fatalf("expected 1 in-place updated artifact, got %+v", list)
	}

	// OpenBotStage with pin=true pins workspace file automatically.
	specFile := filepath.Join(ws, "spec.md")
	if err := os.WriteFile(specFile, []byte("# Spec"), 0o644); err != nil {
		t.Fatalf("write spec.md: %v", err)
	}
	if _, err := h.OpenBotStage("alpha", StageOpenPayload{Kind: "file", Path: "spec.md", Title: "Product Spec", Pin: true, Silent: true}); err != nil {
		t.Fatalf("OpenBotStage pin: %v", err)
	}
	list, err = h.ListPinnedArtifacts("alpha")
	if err != nil {
		t.Fatalf("ListPinnedArtifacts after OpenBotStage: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 pinned artifacts, got %d: %+v", len(list), list)
	}

	// PinMediaArtifact materializes real file under artifacts/ and deduplicates by SHA256.
	att, err := h.SaveInboundAttachment("alpha", "metrics.csv", []byte("a,b\n1,2\n"))
	if err != nil {
		t.Fatalf("SaveInboundAttachment: %v", err)
	}
	p1, err := h.PinMediaArtifact("alpha", att.Media.ID, "metrics.csv", "Metrics CSV", "user")
	if err != nil {
		t.Fatalf("PinMediaArtifact #1: %v", err)
	}
	p2, err := h.PinMediaArtifact("alpha", att.Media.ID, "metrics.csv", "Metrics CSV v2", "user")
	if err != nil {
		t.Fatalf("PinMediaArtifact #2: %v", err)
	}
	if p1.Path != p2.Path || p1.Path != "artifacts/metrics.csv" {
		t.Fatalf("expected SHA256 reuse of artifacts/metrics.csv, got p1=%q p2=%q", p1.Path, p2.Path)
	}
	if _, err := os.Stat(filepath.Join(ws, "artifacts", "metrics.csv")); err != nil {
		t.Fatalf("expected real workspace file to exist: %v", err)
	}

	// Unpin tombstones artifact.
	if err := h.UnpinArtifact("alpha", "reports/dashboard.html"); err != nil {
		t.Fatalf("UnpinArtifact: %v", err)
	}
	list, err = h.ListPinnedArtifacts("alpha")
	if err != nil {
		t.Fatalf("ListPinnedArtifacts after unpin: %v", err)
	}
	for _, it := range list {
		if it.Path == "reports/dashboard.html" {
			t.Fatalf("unpinned artifact still present: %+v", it)
		}
	}

	// Verify Mesh eventlog replay converges pin & tombstone cleanly.
	h2, _ := newWorkspaceFilesTestHub(t)
	_, privA, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey A: %v", err)
	}
	_, privB, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("GenerateKey B: %v", err)
	}
	evLogA, err := h.OpenEventLog(filepath.Join(t.TempDir(), "a.db"), privA)
	if err != nil {
		t.Fatalf("OpenEventLog A: %v", err)
	}
	evLogB, err := h2.OpenEventLog(filepath.Join(t.TempDir(), "b.db"), privB)
	if err != nil {
		t.Fatalf("OpenEventLog B: %v", err)
	}

	pinnedOnA, err := h.PinArtifact("alpha", "spec.md", "Synced Spec", "bot")
	if err != nil {
		t.Fatalf("PinArtifact for mesh: %v", err)
	}
	evs, err := evLogA.QueryStream(context.Background(), meshPinnedArtifactsStreamID, eventlog.HLC{}, 0)
	if err != nil || len(evs) == 0 {
		t.Fatalf("expected mesh pinned artifact event, got %d err=%v", len(evs), err)
	}
	for _, ev := range evs {
		var payload meshPinnedArtifactEvent
		if err := json.Unmarshal(ev.Payload, &payload); err != nil {
			t.Fatalf("unmarshal mesh event: %v", err)
		}
		if payload.Artifact.Path == pinnedOnA.Path {
			if _, err := evLogB.AppendLocal(context.Background(), ev.StreamID, ev.Kind, ev.Payload); err != nil {
				t.Fatalf("replicate event to B: %v", err)
			}
		}
	}
	h2.SyncMeshPinnedArtifacts(context.Background())
	listB, err := h2.ListPinnedArtifacts("alpha")
	if err != nil {
		t.Fatalf("ListPinnedArtifacts on B: %v", err)
	}
	if len(listB) != 1 || listB[0].Path != "spec.md" || listB[0].Title != "Synced Spec" {
		t.Fatalf("expected synced spec.md on hub B, got %+v", listB)
	}
}

func TestPinnedArtifactMergeCommutativityAndTombstone(t *testing.T) {
	t.Parallel()
	st, err := state.NewStore(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	pinRec := state.PinnedArtifact{
		BotID:      "alpha",
		Path:       "dash.html",
		Title:      "Dashboard",
		PinnedBy:   "bot",
		PinnedAt:   "2026-12-31T01:00:00.000000000Z",
		UpdatedAt:  "2026-12-31T01:00:00.000000000Z",
		OriginHost: "host-a",
	}
	unpinRec := state.PinnedArtifact{
		BotID:      "alpha",
		Path:       "dash.html",
		Title:      "Dashboard",
		PinnedBy:   "bot",
		PinnedAt:   "2026-12-31T01:00:00.000000000Z",
		UpdatedAt:  "2026-12-31T01:01:00.000000000Z",
		Deleted:    true,
		OriginHost: "host-b",
	}
	if _, changed, err := st.MergePinnedArtifact(unpinRec); err != nil || !changed {
		t.Fatalf("MergePinnedArtifact unpin: changed=%v err=%v", changed, err)
	}
	// Stale pin arriving after newer tombstone must be ignored.
	if _, changed, err := st.MergePinnedArtifact(pinRec); err != nil || changed {
		t.Fatalf("expected stale pin ignored after tombstone: changed=%v err=%v", changed, err)
	}
	list, err := st.ListPinnedArtifacts("alpha")
	if err != nil || len(list) != 0 {
		t.Fatalf("expected 0 active artifacts after tombstone, got %+v err=%v", list, err)
	}
}
