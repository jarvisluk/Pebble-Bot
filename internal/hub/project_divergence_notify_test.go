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

	// Mutating BaselineSHA or node tip SHAs must NOT change the fingerprint,
	// so the 24h push deduplication window suppresses repeated alerts.
	stB.Comparisons[0].BaselineSHA = "9999xxxx"
	stB.Comparisons[0].Nodes[0].SHA = "6666ffff"
	_, _, fpC := buildProjectDivergenceSnapshot(stB)
	if fpC == "" || fpC != fpA {
		t.Fatalf("expected volatile SHA change to keep fingerprint stable, got fpA=%q fpC=%q", fpA, fpC)
	}
}

func TestBuildProjectDivergenceSnapshotFiltersNoiseBranches(t *testing.T) {
	t.Parallel()

	st := &project.MirrorStatus{
		ProjectID:     "proj-1",
		Exists:        true,
		DefaultBranch: "main",
		Upstream: &project.UpstreamMirrorState{
			Branches: []project.RefInfo{
				{Name: "main", SHA: "up-main"},
				{Name: "feat/active-upstream", SHA: "up-active"},
				{Name: "feat/merged-ancestor", SHA: "up-merged"},
			},
		},
		DivergedBranches: []string{
			"update-manifest",
			"release-pr/main",
			"feat/deleted-on-origin",
			"feat/merged-ancestor",
		},
		Comparisons: []project.BranchComparison{
			{Branch: "update-manifest", Diverged: true, Nodes: []project.BranchNodeComparison{{NodeID: "mac", SHA: "aaa", Ahead: 1, Behind: 2}}},
			{Branch: "release-pr/main", Diverged: true, Nodes: []project.BranchNodeComparison{{NodeID: "mac", SHA: "bbb", Ahead: 1, Behind: 2}}},
			{Branch: "feat/deleted-on-origin", Diverged: true, Nodes: []project.BranchNodeComparison{{NodeID: "mac", SHA: "ccc", Ahead: 1, Behind: 2}}},
			{Branch: "feat/merged-ancestor", Diverged: true, Nodes: []project.BranchNodeComparison{{NodeID: "mac", SHA: "ddd", Ahead: 0, Behind: 64}}},
		},
	}

	branches, _, fp := buildProjectDivergenceSnapshot(st)
	if len(branches) != 0 || fp != "" {
		t.Fatalf("expected all noisy branches to be filtered out, got branches=%v fp=%q", branches, fp)
	}

	// Real main divergence and active unmerged upstream branch must still alert.
	st.DivergedBranches = append(st.DivergedBranches, "main", "feat/active-upstream")
	st.Comparisons = append(st.Comparisons,
		project.BranchComparison{
			Branch:        "main",
			Diverged:      true,
			DivergedPeers: []string{"predator"},
			Nodes:         []project.BranchNodeComparison{{NodeID: "predator", SHA: "eee", Ahead: 1, Behind: 2}},
		},
		project.BranchComparison{
			Branch:        "feat/active-upstream",
			Diverged:      true,
			DivergedPeers: []string{"macbook"},
			Nodes:         []project.BranchNodeComparison{{NodeID: "macbook", SHA: "fff", Ahead: 1, Behind: 3}},
		},
	)
	branches, peers, fp := buildProjectDivergenceSnapshot(st)
	if !slices.Equal(branches, []string{"feat/active-upstream", "main"}) {
		t.Fatalf("expected [feat/active-upstream main], got %v", branches)
	}
	if !slices.Equal(peers, []string{"macbook", "predator"}) {
		t.Fatalf("expected [macbook predator], got %v", peers)
	}
	if fp == "" {
		t.Fatal("expected non-empty fingerprint for real divergence")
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

	nextDivergedEvent := func() (Event, bool) {
		for {
			select {
			case evt := <-ch:
				if evt.Type == "system_alerts" {
					continue
				}
				return evt, true
			default:
				return Event{}, false
			}
		}
	}

	// 1. First divergence emits exactly one event.
	if !h.evaluateProjectDivergence(proj, divergedV1) {
		t.Fatal("expected first divergence to emit event")
	}
	if evt, ok := nextDivergedEvent(); !ok {
		t.Fatal("expected project_diverged event on subscriber channel")
	} else {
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
	}

	// 2. Identical divergence is suppressed.
	if h.evaluateProjectDivergence(proj, divergedV1) {
		t.Fatal("expected identical divergence fingerprint to be suppressed")
	}
	if evt, ok := nextDivergedEvent(); ok {
		t.Fatalf("unexpected duplicate event: %+v", evt)
	}

	// 3. Volatile BaselineSHA / node tip SHA change on the same diverged branch
	// keeps the same fingerprint and is suppressed.
	divergedV2 := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"main"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "aaa999",
				Diverged:      true,
				DivergedPeers: []string{"predator"},
				Nodes: []project.BranchNodeComparison{
					{NodeID: "predator", SHA: "ccc333"},
				},
			},
		},
	}
	if h.evaluateProjectDivergence(proj, divergedV2) {
		t.Fatal("expected volatile SHA change on same diverged branch to be suppressed")
	}
	if evt, ok := nextDivergedEvent(); ok {
		t.Fatalf("unexpected event for volatile SHA change: %+v", evt)
	}

	// 4. Newly diverged branch changes the set of diverged branches and emits.
	divergedV3 := &project.MirrorStatus{
		ProjectID:        "proj-1",
		Exists:           true,
		DivergedBranches: []string{"main", "dev"},
		Comparisons: []project.BranchComparison{
			{
				Branch:        "main",
				BaselineName:  "upstream",
				BaselineSHA:   "aaa999",
				Diverged:      true,
				DivergedPeers: []string{"predator"},
				Nodes:         []project.BranchNodeComparison{{NodeID: "predator", SHA: "ccc333"}},
			},
			{
				Branch:        "dev",
				BaselineName:  "upstream",
				BaselineSHA:   "ddd111",
				Diverged:      true,
				DivergedPeers: []string{"macbook"},
				Nodes:         []project.BranchNodeComparison{{NodeID: "macbook", SHA: "eee222"}},
			},
		},
	}
	if !h.evaluateProjectDivergence(proj, divergedV3) {
		t.Fatal("expected new diverged branch to emit new event")
	}
	if evt, ok := nextDivergedEvent(); !ok {
		t.Fatal("expected event for new diverged branch")
	} else if evt.Type != "project_diverged" {
		t.Fatalf("expected project_diverged, got %q", evt.Type)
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
	if evt, ok := nextDivergedEvent(); !ok {
		t.Fatal("expected event after divergence resolution and re-occurrence")
	} else if evt.Type != "project_diverged" {
		t.Fatalf("expected project_diverged after reset, got %q", evt.Type)
	}
}
