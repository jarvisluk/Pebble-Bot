package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/harness"
	"bot-hub/internal/mesh"
	"bot-hub/internal/state"
	"context"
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
		if e.Fields["hub"] != resp.PeerHostName {
			t.Fatalf("expected entry fields[hub]=%q, got %+v", resp.PeerHostName, e.Fields)
		}
	}
	if resp.Entries[0].Fields["slot"] != "0" {
		t.Fatalf("expected existing field preserved, got %+v", resp.Entries[0].Fields)
	}
	// Verify in-memory store on hubB was not mutated with fields["hub"].
	localB := hubB.DiagLogs().Query(diaglog.QueryFilter{SinceTS: 2000, Limit: 10})
	for _, e := range localB.Entries {
		if _, exists := e.Fields["hub"]; exists {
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
