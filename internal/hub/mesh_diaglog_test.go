package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeshDiagLogRoundTripAndRevocation(t *testing.T) {
	if !mesh.StreamDiagLog.IsValid() || mesh.StreamDiagLog.String() != "diag_log" {
		t.Fatalf("unexpected StreamDiagLog: valid=%v string=%q", mesh.StreamDiagLog.IsValid(), mesh.StreamDiagLog.String())
	}
	dirA, dirB := t.TempDir(), t.TempDir()
	cfgA := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db")}
	cfgB := &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db")}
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

	srvB := newMeshDiagLogServer(hubB)
	srvB.AttachToNode(nodeB)
	defer srvB.Close()

	hubB.DiagLogs().Append(diaglog.Entry{TS: 1000, Level: "info", Source: "hub", SourceID: "host-b", SourceName: "HostB", Category: "mesh", Message: "old entry"})
	hubB.DiagLogs().Append(diaglog.Entry{TS: 2000, Level: "warn", Source: "hub", SourceID: "host-b", SourceName: "HostB", Category: "desktop", Message: "remote warning", Fields: map[string]string{"slot": "0"}})
	hubB.DiagLogs().Append(diaglog.Entry{TS: 3000, Level: "error", Source: "node", SourceID: "node-b", SourceName: "NodeB", Category: "crash", Message: "remote crash"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := nodeA.DialAddr(ctx, nodeB.LocalAddr().String(), &idB.PeerID); err != nil {
		t.Fatalf("DialAddr A->B: %v", err)
	}

	resp, err := CallMeshDiagLog(ctx, nodeA, idB.PeerID, MeshDiagLogRequest{SinceTS: 2000, Limit: 500})
	if err != nil {
		t.Fatalf("CallMeshDiagLog: %v", err)
	}
	if !resp.OK || len(resp.Entries) != 2 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.PeerHostName == "" {
		t.Fatalf("expected non-empty PeerHostName")
	}
	for _, e := range resp.Entries {
		if e.Fields["peer"] != resp.PeerHostName {
			t.Fatalf("expected entry fields[peer]=%q, got %+v", resp.PeerHostName, e.Fields)
		}
	}
	if resp.Entries[0].Fields["slot"] != "0" {
		t.Fatalf("expected existing field preserved, got %+v", resp.Entries[0].Fields)
	}
	// Verify in-memory store on hubB was not mutated with fields["peer"].
	localB := hubB.DiagLogs().Query(diaglog.QueryFilter{SinceTS: 2000, Limit: 10})
	for _, e := range localB.Entries {
		if _, exists := e.Fields["peer"]; exists {
			t.Fatalf("in-memory store entry on hubB was mutated: %+v", e.Fields)
		}
	}

	// Revoke peer A on hubB via revocation checker so the stream hits handleStream.
	hubB.SetMeshRevocationChecker(func(p mesh.PeerID) bool { return p == idA.PeerID })
	_, revErr := CallMeshDiagLog(ctx, nodeA, idB.PeerID, MeshDiagLogRequest{Limit: 10})
	if revErr == nil || !strings.Contains(revErr.Error(), "revoked") {
		t.Fatalf("expected revoked error, got: %v", revErr)
	}

	// Clear revocation on B, revoke B on A -> fanout on A skips revoked peer B.
	hubB.SetMeshRevocationChecker(nil)
	hubA.SetMeshRevocationChecker(func(p mesh.PeerID) bool { return p == idB.PeerID })
	fanout := hubA.QueryMeshPeerDiagLogs(ctx, MeshDiagLogRequest{Limit: 10})
	if fanout.PeersQueried != 0 || len(fanout.Responses) != 0 {
		t.Fatalf("expected revoked peer skipped by fanout, got %+v", fanout)
	}
}

func TestMeshDiagLogClearAndRevocation(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	cfgA := &config.HubConfig{StateFile: filepath.Join(dirA, "hub.db")}
	cfgB := &config.HubConfig{StateFile: filepath.Join(dirB, "hub.db")}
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

	srvB := newMeshDiagLogServer(hubB)
	srvB.AttachToNode(nodeB)
	defer srvB.Close()

	hubB.DiagLogs().Append(diaglog.Entry{TS: 1000, Level: "warn", Source: "hub", SourceID: "host-b", SourceName: "HostB", Category: "mesh", Message: "before clear"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := nodeA.DialAddr(ctx, nodeB.LocalAddr().String(), &idB.PeerID); err != nil {
		t.Fatalf("DialAddr A->B: %v", err)
	}

	clearRes := hubA.ClearMeshPeerDiagLogs(ctx)
	if clearRes.PeersCleared != 1 || len(clearRes.PeerErrors) != 0 {
		t.Fatalf("unexpected clearRes: %+v", clearRes)
	}
	if after := hubB.DiagLogs().Query(diaglog.QueryFilter{Limit: 10}); len(after.Entries) != 0 {
		t.Fatalf("expected 0 entries on hubB after mesh clear, got %d", len(after.Entries))
	}

	// Revoked peer cannot clear remote logs.
	hubB.DiagLogs().Append(diaglog.Entry{TS: 2000, Level: "error", Source: "hub", SourceID: "host-b", SourceName: "HostB", Category: "mesh", Message: "keep me"})
	hubB.SetMeshRevocationChecker(func(p mesh.PeerID) bool { return p == idA.PeerID })
	revRes := hubA.ClearMeshPeerDiagLogs(ctx)
	if revRes.PeersCleared != 0 || len(revRes.PeerErrors) != 1 {
		t.Fatalf("expected clear error for revoked peer, got %+v", revRes)
	}
	if after := hubB.DiagLogs().Query(diaglog.QueryFilter{Limit: 10}); len(after.Entries) != 1 {
		t.Fatalf("expected hubB entry preserved when peer revoked, got %d", len(after.Entries))
	}
}

func TestDiagHubOperationalFailuresLogDiag(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.HubConfig{StateFile: filepath.Join(dir, "hub.db")}
	st, err := state.NewStore(cfg.StateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer func() { _ = st.Close() }()
	h := New(cfg, st, nil, harness.NewRegistry())
	defer h.Close()

	// 1. Routine failure path -> category "routine"
	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID:       "ops",
		RoutineID:   "health-check",
		RoutineName: "Health Check",
		Trigger:     "schedule",
		Status:      "error",
		Error:       "upstream timeout",
	}); err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}
	// Successful routine run should not emit a failure diag entry.
	if _, err := h.RecordRoutineRun(state.RoutineRun{
		BotID:       "ops",
		RoutineID:   "health-check",
		RoutineName: "Health Check",
		Trigger:     "schedule",
		Status:      "ok",
	}); err != nil {
		t.Fatalf("RecordRoutineRun ok: %v", err)
	}

	// 2. Background task failure path -> category "task"
	task := state.BotTask{
		ID:          "tsk_diag_fail_1",
		BotID:       "coder",
		Kind:        state.TaskKindWorker,
		Harness:     "codex",
		Status:      state.TaskStatusRunning,
		DispatchSeq: 1,
	}
	if _, err := st.CreateBotTask(task); err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}
	if !h.finalizeTaskFailed(&task, "harness exited with code 1", nil, TaskSpawnRequest{}, 0, 1, 0) {
		t.Fatalf("expected finalizeTaskFailed to succeed")
	}

	// 3. Mesh start failure path -> category "mesh"
	h.setMeshStartError(errors.New("relay dial refused"))

	routineLogs := h.DiagLogs().Query(diaglog.QueryFilter{Category: "routine", Level: "error", Limit: 10})
	if len(routineLogs.Entries) != 1 {
		t.Fatalf("expected 1 routine diag entry, got %d: %+v", len(routineLogs.Entries), routineLogs.Entries)
	}
	if routineLogs.Entries[0].Fields["botId"] != "ops" || routineLogs.Entries[0].Fields["routineId"] != "health-check" || routineLogs.Entries[0].Fields["err"] != "upstream timeout" {
		t.Fatalf("unexpected routine diag fields: %+v", routineLogs.Entries[0].Fields)
	}

	taskLogs := h.DiagLogs().Query(diaglog.QueryFilter{Category: "task", Level: "error", Limit: 10})
	if len(taskLogs.Entries) != 1 {
		t.Fatalf("expected 1 task diag entry, got %d: %+v", len(taskLogs.Entries), taskLogs.Entries)
	}
	if taskLogs.Entries[0].Fields["botId"] != "coder" || taskLogs.Entries[0].Fields["taskId"] != "tsk_diag_fail_1" || taskLogs.Entries[0].Fields["kind"] != string(state.TaskKindWorker) {
		t.Fatalf("unexpected task diag fields: %+v", taskLogs.Entries[0].Fields)
	}

	meshLogs := h.DiagLogs().Query(diaglog.QueryFilter{Category: "mesh", Level: "error", Limit: 10})
	if len(meshLogs.Entries) != 1 || meshLogs.Entries[0].Fields["err"] != "relay dial refused" {
		t.Fatalf("unexpected mesh diag entries: %+v", meshLogs.Entries)
	}
}
