package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestMeshScheduleAndEmbedEqualUpdatedAtDeterministicTieBreak(t *testing.T) {
	idA := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity A: %v")
	idB := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity B: %v")
	logA := tbVal(eventlog.Open(":memory:", idA.PrivateKey))(t, "open logA: %v")
	defer logA.Close()
	logB := tbVal(eventlog.Open(":memory:", idB.PrivateKey))(t, "open logB: %v")
	defer logB.Close()

	sameTS := time.Now().UTC().Add(time.Minute).Format(state.FixedWidthUTCFormat)
	schedPayloadA, _ := json.Marshal(MeshDeviceSchedule{DeviceOrder: []string{"host-a", "host-b"}, UpdatedAt: sameTS})
	schedPayloadB, _ := json.Marshal(MeshDeviceSchedule{DeviceOrder: []string{"host-b", "host-a"}, UpdatedAt: sameTS})
	evSchedA := tbVal(logA.AppendLocal(context.Background(), meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, schedPayloadA))(t, "AppendLocal sched A: %v")
	evSchedB := tbVal(logB.AppendLocal(context.Background(), meshDeviceScheduleStreamID, meshDeviceScheduleEventKind, schedPayloadB))(t, "AppendLocal sched B: %v")

	embedPayloadA, _ := json.Marshal(MeshEmbeddingPolicy{Enabled: true, Provider: config.MemoryEmbedProviderLocal, LocalModel: "model-a", UpdatedAt: sameTS})
	embedPayloadB, _ := json.Marshal(MeshEmbeddingPolicy{Enabled: true, Provider: config.MemoryEmbedProviderLocal, LocalModel: "model-b", UpdatedAt: sameTS})
	evEmbedA := tbVal(logA.AppendLocal(context.Background(), meshMemoryEmbedStreamID, meshMemoryEmbedEventKind, embedPayloadA))(t, "AppendLocal embed A: %v")
	evEmbedB := tbVal(logB.AppendLocal(context.Background(), meshMemoryEmbedStreamID, meshMemoryEmbedEventKind, embedPayloadB))(t, "AppendLocal embed B: %v")

	hub1, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, nil)
	evLog1 := tbVal(hub1.OpenEventLog(":memory:", idA.PrivateKey))(t, "open evLog1: %v")
	defer evLog1.Close()
	hub2, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, nil)
	evLog2 := tbVal(hub2.OpenEventLog(":memory:", idB.PrivateKey))(t, "open evLog2: %v")
	defer evLog2.Close()

	// Insert in opposite orders: (A then B) vs (B then A).
	tbMustf(t, tbDrop1(evLog1.Append(context.Background(), evSchedA)), "evLog1 sched A: %v")
	tbMustf(t, tbDrop1(evLog1.Append(context.Background(), evSchedB)), "evLog1 sched B: %v")
	tbMustf(t, tbDrop1(evLog2.Append(context.Background(), evSchedB)), "evLog2 sched B: %v")
	tbMustf(t, tbDrop1(evLog2.Append(context.Background(), evSchedA)), "evLog2 sched A: %v")

	tbMustf(t, tbDrop1(evLog1.Append(context.Background(), evEmbedA)), "evLog1 embed A: %v")
	tbMustf(t, tbDrop1(evLog1.Append(context.Background(), evEmbedB)), "evLog1 embed B: %v")
	tbMustf(t, tbDrop1(evLog2.Append(context.Background(), evEmbedB)), "evLog2 embed B: %v")
	tbMustf(t, tbDrop1(evLog2.Append(context.Background(), evEmbedA)), "evLog2 embed A: %v")

	s1 := hub1.MeshDeviceScheduleSnapshot()
	s2 := hub2.MeshDeviceScheduleSnapshot()
	if !slices.Equal(s1.DeviceOrder, s2.DeviceOrder) {
		t.Fatalf("expected deterministic schedule convergence on equal UpdatedAt, got hub1=%v hub2=%v", s1.DeviceOrder, s2.DeviceOrder)
	}

	e1, ok1 := hub1.latestEventLogMeshEmbeddingPolicy()
	e2, ok2 := hub2.latestEventLogMeshEmbeddingPolicy()
	if !ok1 || !ok2 || e1.LocalModel != e2.LocalModel {
		t.Fatalf("expected deterministic embed policy convergence on equal UpdatedAt, got hub1=%+v hub2=%+v", e1, e2)
	}
}

func TestMeshBotTrashSyncsTrashRestoreAndPurgeAcrossPeers(t *testing.T) {
	idA := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity A: %v")
	idB := tbVal(mesh.GenerateIdentity())(t, "GenerateIdentity B: %v")

	hubA, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.PrimaryBotID = "pebble"
		cfg.Bots = []config.BotConfig{
			{ID: "pebble", Name: "Pebble", Harness: "codex"},
			{ID: "forge", Name: "Forge", Tag: "Code", Harness: "codex", Env: map[string]string{
				"SAFE_REF":    "${FORGE_KEY}",
				"RAW_SECRET":  "super-secret-literal",
			}},
		}
	})
	evLogA := tbVal(hubA.OpenEventLog(":memory:", idA.PrivateKey))(t, "open evLogA: %v")
	defer evLogA.Close()

	hubB, _ := newTaskTestHub(t, &taskTestHarness{kind: "codex"}, func(cfg *config.HubConfig) {
		cfg.PrimaryBotID = "pebble"
		cfg.Bots = []config.BotConfig{
			{ID: "pebble", Name: "Pebble", Harness: "codex"},
		}
	})
	evLogB := tbVal(hubB.OpenEventLog(":memory:", idB.PrivateKey))(t, "open evLogB: %v")
	defer evLogB.Close()

	// Hub A deletes forge -> moved to local trash and published to mesh:bot_trash.
	tbMustf(t, hubA.DeleteBotWithActor("forge", "user:macbook"), "hubA DeleteBotWithActor: %v")

	// Replicate mesh:bot_trash from A to B.
	eventsA := tbVal(evLogA.QueryStream(context.Background(), meshBotTrashStreamID, eventlog.HLC{}, 0))(t, "query A trash stream: %v")
	tbFailIf(t, len(eventsA) != 1, "expected 1 trash event on A, got %d", len(eventsA))
	for _, ev := range eventsA {
		tbMustf(t, tbDrop1(evLogB.Append(context.Background(), ev)), "replicate trash ev to B: %v")
	}

	// Hub B reconciles trash and sees forge without literal secret or host workspace path.
	hubB.SyncMeshBotTrash(context.Background())
	trashB := tbVal(hubB.ListTrashedBots())(t, "hubB ListTrashedBots: %v")
	tbFailIf(t, len(trashB) != 1 || trashB[0].ID != "forge" || trashB[0].DeletedBy != "user:macbook", "unexpected trash on B: %+v", trashB)
	recB, ok, err := hubB.store.GetTrashedBot("forge")
	tbFailIf(t, err != nil || !ok, "expected forge in B store: ok=%v err=%v", ok, err)
	if strings.Contains(recB.BotJSON, "super-secret-literal") {
		t.Fatalf("mesh trash payload leaked literal secret: %s", recB.BotJSON)
	}
	if !strings.Contains(recB.BotJSON, "${FORGE_KEY}") {
		t.Fatalf("expected env ref preserved in mesh trash payload: %s", recB.BotJSON)
	}

	// Hub B restores forge -> clears trash on B and publishes cleared event.
	restored, err := hubB.RestoreTrashedBot("forge")
	tbFailIf(t, err != nil || restored == nil || restored.ID != "forge", "hubB RestoreTrashedBot: %v", err)

	// Replicate cleared event from B back to A.
	eventsB := tbVal(evLogB.QueryStream(context.Background(), meshBotTrashStreamID, eventlog.HLC{}, 0))(t, "query B trash stream: %v")
	for _, ev := range eventsB {
		_, _ = evLogA.Append(context.Background(), ev)
	}
	hubA.SyncMeshBotTrash(context.Background())
	trashA := tbVal(hubA.ListTrashedBots())(t, "hubA ListTrashedBots after remote restore: %v")
	tbFailIf(t, len(trashA) != 0, "expected hubA trash cleared after remote restore, got %+v", trashA)
}
