package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMeshTaskTraceProxyAcrossTwoNodes(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	cfgA, cfgB := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db"), Bots: []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: dirA, Harness: "claude"}}}, &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db"), Bots: []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: dirB, Harness: "claude"}}}
	stA, err := state.NewStore(cfgA.StateFile)
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer func() { _ = stA.Close() }()
	hubA := New(cfgA, stA, nil, harness.NewRegistry())
	defer hubA.Close()
	stB, err := state.NewStore(cfgB.StateFile)
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer func() { _ = stB.Close() }()
	hubB := New(cfgB, stB, nil, harness.NewRegistry())
	defer hubB.Close()
	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity A: %v", err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity B: %v", err)
	}
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode A: %v", err)
	}
	defer func() { _ = nodeA.Close() }()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode B: %v", err)
	}
	defer func() { _ = nodeB.Close() }()
	hubA.meshMu.Lock()
	hubA.meshNode = nodeA
	hubA.meshMu.Unlock()
	hubB.meshMu.Lock()
	hubB.meshNode = nodeB
	hubB.meshMu.Unlock()
	hubA.RegisterDeviceMeshPeer("hub-b", idB.PeerID, nodeB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", idA.PeerID, nodeA.LocalAddr().String())
	srvB := newMeshTaskTraceServer(hubB)
	srvB.AttachToNode(nodeB)
	defer srvB.Close()
	// Seed a real BotTask + BotTaskEvents ONLY on node B (simulating Mac mini).
	taskB := state.BotTask{ID: "tsk_remote_routine_1", BotID: "pebble", Kind: state.TaskKindRoutine, Title: "Morning Inspection", Status: state.TaskStatusFailed, RoutineID: "morning-inspection", RoutineName: "Morning Inspection", Error: "timed out after 600s"}
	if _, err := hubB.store.CreateBotTask(taskB); err != nil {
		t.Fatalf("CreateBotTask on B: %v", err)
	}
	if _, err := hubB.store.AppendBotTaskEvent(taskB.ID, taskB.BotID, state.TaskEventToolUse, map[string]any{"tool": "recall_memory"}); err != nil {
		t.Fatalf("AppendBotTaskEvent on B: %v", err)
	}
	// On node A, only a synced routine_runs row exists (no local bot_tasks/bot_task_events).
	if _, err := hubA.store.RecordRoutineRun(state.RoutineRun{ID: taskB.ID, BotID: "pebble", RoutineID: "morning-inspection", RoutineName: "Morning Inspection", Status: "error", Error: "timed out after 600s"}); err != nil {
		t.Fatalf("RecordRoutineRun on A: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := nodeA.DialAddr(ctx, nodeB.LocalAddr().String(), &idB.PeerID); err != nil {
		t.Fatalf("DialAddr A->B: %v", err)
	}
	// Hub A should transparently proxy GetTask + ListTaskEventsFiltered from Node B over QUIC Mesh!
	gotTask, err := hubA.GetTask(taskB.ID)
	if err != nil {
		t.Fatalf("hubA.GetTask: %v", err)
	}
	if gotTask.ID != taskB.ID || gotTask.Status != state.TaskStatusFailed {
		t.Fatalf("gotTask = %+v, want id=%s status=failed", gotTask, taskB.ID)
	}
	evs, err := hubA.ListTaskEventsFiltered(taskB.ID, 0, 50, false)
	if err != nil {
		t.Fatalf("hubA.ListTaskEventsFiltered: %v", err)
	}
	foundTool := false
	for _, ev := range evs {
		if ev.EventType == state.TaskEventToolUse {
			foundTool = true
			break
		}
	}
	if !foundTool {
		t.Fatalf("expected proxied tool_use event from node B, got %+v", evs)
	}
}
