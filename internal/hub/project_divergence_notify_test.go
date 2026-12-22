package hub

import (
	"bot-hub/internal/project"
	"slices"
	"testing"
)

func TestBuildProjectDivergenceSnapshotDeterministic(t *testing.T) {
	t.Parallel()

	if branches, peers, fp := buildProjectDivergenceSnapshot(nil); len(branches) != 0 || len(peers) != 0 || fp != "" {
		t.Fatalf("expected empty snapshot for nil status, got branches=%v peers=%v fp=%q", branches, peers, fp)
	}
	if _, _, fp := buildProjectDivergenceSnapshot(&project.MirrorStatus{ProjectID: "p1", Exists: true}); fp != "" {
		t.Fatalf("expected empty fingerprint when no diverged branches, got %q", fp)
	}

	stA := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"main", "dev"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "dev",
				BaselineName:  "upstream",
				BaselineSHA:   "1111aaaa",
				Diverged:      true,
				DivergedPeers: []string{"predator", "macbook"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "predator", SHA: "2222bbbb"},
					{NodeID: "macbook", SHA: "3333cccc"},
				},
			},
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "4444dddd",
				Diverged:      true,
				DivergedPeers: []string{"macbook"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "macbook", SHA: "5555eeee"},
				},
			},
		},
	}
	// Same logical state with reversed slices.
	stB := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"dev", "main", "dev"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "4444dddd",
				Diverged:      true,
				DivergedPeers: []string{"macbook"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "macbook", SHA: "5555eeee"},
				},
			},
			{
				Branch:        "dev",
				BaselineName:  "upstream",
				BaselineSHA:   "1111aaaa",
				Diverged:      true,
				DivergedPeers: []string{"macbook", "predator"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "macbook", SHA: "3333cccc"},
					{NodeID: "predator", SHA: "2222bbbb"},
				},
			},
		},
	}

	bA, pA, fpA := buildProjectDivergenceSnapshot(stA)
	bB, pB, fpB := buildProjectDivergenceSnapshot(stB)
	if fpA == "" || fpA != fpB {
		t.Fatalf("expected identical non-empty fingerprints, got fpA=%q fpB=%q", fpA, fpB)
	}
	if !slices.Equal(bA, []string{"dev", "main"}) || !slices.Equal(bA, bB) {
		t.Fatalf("unexpected sorted branches: bA=%v bB=%v", bA, bB)
	}
	if !slices.Equal(pA, []string{"macbook", "predator"}) || !slices.Equal(pA, pB) {
		t.Fatalf("unexpected sorted peers: pA=%v pB=%v", pA, pB)
	}

	// Mutating one node tip SHA must produce a different fingerprint.
	stB.Comparisons[0].Nodes[0].SHA = "6666ffff"
	_, _, fpC := buildProjectDivergenceSnapshot(stB)
	if fpC == "" || fpC == fpA {
		t.Fatalf("expected changed SHA to produce a new fingerprint, got fpA=%q fpC=%q", fpA, fpC)
	}
}

func TestEvaluateProjectDivergenceDedupAndReset(t *testing.T) {
	t.Parallel()

	h := &Hub{
		subs: make(map[uint64]chan Event),
	}
	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	proj := project.ProjectConfig{ID: "proj-1", Name: "Bot Hub"}
	divergedV1 := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"main"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "aaa111",
				Diverged:      true,
				DivergedPeers: []string{"predator"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "predator", SHA: "bbb222"},
				},
			},
		},
	}

	// 1. First divergence emits exactly one event.
	if !h.evaluateProjectDivergence(proj, divergedV1) {
		t.Fatal("expected first divergence to emit event")
	}
	select {
	case evt := <-ch:
		if evt.Type != "project_diverged" {
			t.Fatalf("expected event type project_diverged, got %q", evt.Type)
		}
		payload, ok := evt.Payload.(ProjectDivergedEvent)
		if !ok {
			t.Fatalf("expected ProjectDivergedEvent payload, got %T", evt.Payload)
		}
		if payload.ProjectID != "proj-1" || payload.ProjectName != "Bot Hub" || !slices.Equal(payload.Branches, []string{"main"}) || !slices.Equal(payload.DivergedPeers, []string{"predator"}) || payload.Fingerprint == "" {
			t.Fatalf("unexpected event payload: %+v", payload)
		}
	default:
		t.Fatal("expected project_diverged event on subscriber channel")
	}

	// 2. Identical divergence is suppressed.
	if h.evaluateProjectDivergence(proj, divergedV1) {
		t.Fatal("expected identical divergence fingerprint to be suppressed")
	}
	select {
	case evt := <-ch:
		t.Fatalf("unexpected duplicate event: %+v", evt)
	default:
	}

	// 3. New commit on diverged branch updates fingerprint and emits again.
	divergedV2 := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"main"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "aaa111",
				Diverged:      true,
				DivergedPeers: []string{"predator"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "predator", SHA: "ccc333"},
				},
			},
		},
	}
	if !h.evaluateProjectDivergence(proj, divergedV2) {
		t.Fatal("expected updated divergence SHA to emit new event")
	}
	select {
	case evt := <-ch:
		if evt.Type != "project_diverged" {
			t.Fatalf("expected project_diverged, got %q", evt.Type)
		}
	default:
		t.Fatal("expected event for updated divergence")
	}

	// 4. Resolved divergence clears cached state without emitting.
	resolved := &project.MirrorStatus{ProjectID: "proj-1", Exists: true}
	if h.evaluateProjectDivergence(proj, resolved) {
		t.Fatal("expected resolved status not to emit")
	}

	// 5. Re-diverging later (even with the original fingerprint) alerts again.
	if !h.evaluateProjectDivergence(proj, divergedV1) {
		t.Fatal("expected divergence after resolution to emit again")
	}
	select {
	case evt := <-ch:
		if evt.Type != "project_diverged" {
			t.Fatalf("expected project_diverged after reset, got %q", evt.Type)
		}
	default:
		t.Fatal("expected event after divergence resolution and re-occurrence")
	}
}
