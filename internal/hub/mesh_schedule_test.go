package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/mesh"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestMeshDeviceScheduleStrictManualOrder(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, nil)

	selfHost := h.HostID()
	onDemandList := []string{"nas-ondemand"}
	if _, err := h.SetMeshDeviceSchedule([]string{"peer-b", "local", "peer-a"}, &onDemandList); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}

	rawPeers := []execplane.PeerCapability{
		{
			PeerID:         "local",
			Name:           "This Mac",
			IsLocal:        true,
			Online:         true,
			PriorityTier:   execplane.PriorityStandard,
			PriorityWeight: 60,
			OnBattery:      false,
			HasAgent:       true,
			HasShell:       true,
		},
		{
			PeerID:         "peer-a",
			Name:           "Peer A",
			Online:         true,
			PriorityTier:   execplane.PriorityPrimary,
			PriorityWeight: 100,
			OnBattery:      false,
			HasAgent:       true,
			HasShell:       true,
		},
		{
			PeerID:         "peer-b",
			Name:           "Peer B",
			Online:         true,
			PriorityTier:   execplane.PriorityStandard,
			PriorityWeight: 60,
			OnBattery:      true,
			ActiveTasks:    2,
			RTTMs:          50,
			HasAgent:       true,
			HasShell:       true,
		},
		{
			PeerID:         "nas-ondemand",
			Name:           "NAS",
			Online:         true,
			PriorityTier:   execplane.PriorityStandard,
			PriorityWeight: 999,
			HasAgent:       true,
			HasShell:       true,
		},
		{
			PeerID:         "phone-client",
			Name:           "Phone",
			Online:         true,
			PriorityTier:   execplane.PriorityClientOnly,
			PriorityWeight: 0,
		},
	}

	applied := h.applyMeshScheduleToPeers(rawPeers)
	byID := make(map[string]execplane.PeerCapability, len(applied))
	for _, p := range applied {
		byID[p.PeerID] = p
	}

	if byID["peer-b"].PriorityWeight != 1000 || byID["local"].PriorityWeight != 999 || byID["peer-a"].PriorityWeight != 998 {
		t.Fatalf("unexpected weights: peer-b=%d local=%d peer-a=%d", byID["peer-b"].PriorityWeight, byID["local"].PriorityWeight, byID["peer-a"].PriorityWeight)
	}
	if byID["nas-ondemand"].PriorityTier != execplane.PriorityOnDemand || byID["nas-ondemand"].PriorityWeight != execplane.DefaultWeightOnDemand {
		t.Fatalf("expected nas-ondemand forced to on_demand/20, got %s/%d", byID["nas-ondemand"].PriorityTier, byID["nas-ondemand"].PriorityWeight)
	}
	if byID["phone-client"].PriorityTier != execplane.PriorityClientOnly || byID["phone-client"].PriorityWeight != 0 {
		t.Fatalf("client_only peer altered: %+v", byID["phone-client"])
	}

	sched := h.MeshDeviceScheduleSnapshot()
	wantOrder := []string{"peer-b", selfHost, "peer-a"}
	if !slices.Equal(sched.DeviceOrder, wantOrder) {
		t.Fatalf("expected canonicalized order %v, got %v", wantOrder, sched.DeviceOrder)
	}

	for i := range applied {
		if applied[i].HasAgent {
			applied[i].Harnesses = []execplane.HarnessCap{{Kind: "codex", Installed: true, AuthStatus: "ready"}}
		}
	}
	router := execplane.NewRouter()
	dec, err := router.DecidePlacement(applied, execplane.PlacementRequest{
		RequestedHarness: "codex",
		TaskKind:         execplane.TaskKindCoding,
	})
	if err != nil {
		t.Fatalf("DecidePlacement coding: %v", err)
	}
	if dec.BrainPeerID != "peer-b" {
		t.Fatalf("expected top manual device peer-b despite battery/load, got %q", dec.BrainPeerID)
	}

	for i := range applied {
		if applied[i].PeerID == "peer-b" || applied[i].PeerID == "local" || applied[i].PeerID == "peer-a" {
			applied[i].Online = false
		}
	}
	decFallback, err := router.DecidePlacement(applied, execplane.PlacementRequest{
		RequestedHarness: "codex",
		TaskKind:         execplane.TaskKindCoding,
	})
	if err != nil {
		t.Fatalf("DecidePlacement fallback: %v", err)
	}
	if decFallback.BrainPeerID != "nas-ondemand" {
		t.Fatalf("expected on_demand fallback when auto devices offline, got %+v", decFallback)
	}
}

func TestMeshDeviceScheduleModeToggleAndEventLogLWW(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, nil)

	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	evLog, err := h.OpenEventLog(":memory:", idA.PrivateKey)
	if err != nil {
		t.Fatalf("OpenEventLog: %v", err)
	}
	defer evLog.Close()

	sched1, err := h.SetPeerScheduleMode("peer-x", protocol.PeerPriorityOnDemand, []string{"local", "peer-x", "peer-y"})
	if err != nil {
		t.Fatalf("SetPeerScheduleMode on_demand: %v", err)
	}
	if !slices.Equal(sched1.OnDemandDevices, []string{"peer-x"}) {
		t.Fatalf("expected onDemand [peer-x], got %v", sched1.OnDemandDevices)
	}
	if slices.Contains(sched1.DeviceOrder, "peer-x") {
		t.Fatalf("expected peer-x removed from deviceOrder, got %v", sched1.DeviceOrder)
	}

	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}
	logB, err := eventlog.Open(":memory:", idB.PrivateKey)
	if err != nil {
		t.Fatalf("open logB: %v", err)
	}
	defer logB.Close()

	future := time.Now().UTC().Add(2 * time.Minute).Format("2006-01-02T15:04:05.000000000Z")
	payload, _ := json.Marshal(MeshDeviceSchedule{
		DeviceOrder:     []string{"peer-y", h.HostID()},
		OnDemandDevices: []string{"peer-x"},
		UpdatedAt:       future,
	})
	ev, err := logB.AppendLocal(context.Background(), meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, payload)
	if err != nil {
		t.Fatalf("AppendLocal B: %v", err)
	}
	if _, err := evLog.Append(context.Background(), ev); err != nil {
		t.Fatalf("replicate ev into local log: %v", err)
	}

	snap := h.MeshDeviceScheduleSnapshot()
	if !slices.Equal(snap.DeviceOrder, []string{"peer-y", h.HostID()}) {
		t.Fatalf("expected newer EventLog order [peer-y %s], got %v", h.HostID(), snap.DeviceOrder)
	}

	stalePayload, _ := json.Marshal(MeshDeviceSchedule{
		DeviceOrder: []string{"stale-peer"},
		UpdatedAt:   time.Now().UTC().Add(-10 * time.Minute).Format("2006-01-02T15:04:05.000000000Z"),
	})
	staleEv, err := logB.AppendLocal(context.Background(), meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, stalePayload)
	if err != nil {
		t.Fatalf("AppendLocal stale: %v", err)
	}
	if _, err := evLog.Append(context.Background(), staleEv); err != nil {
		t.Fatalf("replicate stale ev: %v", err)
	}

	snapAfterStale := h.MeshDeviceScheduleSnapshot()
	if !slices.Equal(snapAfterStale.DeviceOrder, []string{"peer-y", h.HostID()}) {
		t.Fatalf("stale UpdatedAt should not override newer LWW schedule, got %v", snapAfterStale.DeviceOrder)
	}

	bundle := h.ExportPortableBundle(h.HostID())
	if bundle.MeshSchedule == nil || !slices.Equal(bundle.MeshSchedule.DeviceOrder, []string{"peer-y", h.HostID()}) {
		t.Fatalf("expected PortableBundle to carry MeshSchedule, got %+v", bundle.MeshSchedule)
	}
}

func TestMeshDeviceScheduleLocalHarnessProbeCache(t *testing.T) {
	h, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, nil)

	calls := 0
	st := h.execPlaneState()
	st.mu.Lock()
	st.localHarnessesCache = []execplane.HarnessCap{{Kind: "cached-h", Installed: true, AuthStatus: "ready"}}
	st.localHarnessesCacheKey = localHarnessRegistryKey(h.registry.All())
	st.localHarnessesCachedAt = time.Now()
	st.mu.Unlock()

	got := h.probeLocalPeerHarnesses(context.Background())
	if len(got) != 1 || got[0].Kind != "cached-h" {
		t.Fatalf("expected cached harness within TTL, got %+v", got)
	}

	got[0].Kind = "mutated"
	gotAgain := h.probeLocalPeerHarnesses(context.Background())
	if len(gotAgain) != 1 || gotAgain[0].Kind != "cached-h" {
		t.Fatalf("expected cache slice copy isolation, got %+v", gotAgain)
	}

	h.SetLocalHarnessProber(func(_ context.Context) []execplane.HarnessCap {
		calls++
		return []execplane.HarnessCap{{Kind: "custom-h", Installed: true, AuthStatus: "ready"}}
	})
	gotCustom := h.probeLocalPeerHarnesses(context.Background())
	if calls != 1 || len(gotCustom) != 1 || gotCustom[0].Kind != "custom-h" {
		t.Fatalf("expected custom prober to bypass TTL cache, calls=%d got=%+v", calls, gotCustom)
	}

	h.SetLocalHarnessProber(nil)
	st.mu.Lock()
	st.localHarnessesCachedAt = time.Now().Add(-localHarnessProbeTTL - time.Second)
	st.mu.Unlock()
	expired := h.probeLocalPeerHarnesses(context.Background())
	if len(expired) != 1 || expired[0].Kind != "codex" {
		t.Fatalf("expected expired TTL cache to re-probe registry, got %+v", expired)
	}

	h.registry.Register(&taskTestHarness{kind: "blockdep"})
	invalidated := h.probeLocalPeerHarnesses(context.Background())
	if len(invalidated) != 2 {
		t.Fatalf("expected new harness registration to invalidate TTL cache, got %+v", invalidated)
	}
}

