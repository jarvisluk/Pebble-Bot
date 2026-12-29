package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestPermissionClampMeshTurnEmitsStructuredFrame(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientNode, serverNode := newTestMeshPair(t)
	wsDir := t.TempDir()

	var mu sync.Mutex
	var seenPermMode string
	reg := harness.NewRegistry()
	reg.Register(&stubHarness{
		kind: "claude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenPermMode = opts.PermissionMode
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-clamp-1", Text: "done"}, nil
		},
	})
	localExec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	turnSrv := NewMeshTurnServer(localExec, func(_ mesh.PeerID, _ *MeshTurnStartReq) (MeshTurnAuthPolicy, error) {
		return MeshTurnAuthPolicy{AllowedWorkdir: wsDir, PermissionCeiling: config.PermissionModeAsk}, nil
	})
	turnSrv.AttachToNode(serverNode)
	t.Cleanup(turnSrv.Close)

	remoteExec := NewMeshRemoteExecutor("mac-mini", serverNode.PeerID(), clientNode, nil)
	var clamped []PermissionClampInfo
	res, err := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "tsk-mesh-clamp-1",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "coder", Harness: "claude"},
		Prompt:         "check repo",
		WorkspaceID:    "ws-1",
		PermissionMode: config.PermissionModeAuto,
		OnPermissionClamped: func(info PermissionClampInfo) {
			mu.Lock()
			clamped = append(clamped, info)
			mu.Unlock()
		},
	})
	if err != nil || res == nil || res.Text != "done" {
		t.Fatalf("RunTurn failed: res=%+v err=%v", res, err)
	}
	mu.Lock()
	gotSeenPerm := seenPermMode
	if gotSeenPerm != config.PermissionModeAsk {
		mu.Unlock()
		t.Fatalf("expected effective permission mode ask on remote host, got %q", gotSeenPerm)
	}
	if len(clamped) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 permission_clamped callback, got %+v", clamped)
	}
	got := clamped[0]
	clamped = nil
	mu.Unlock()
	if got.RequestedMode != config.PermissionModeAuto ||
		got.EffectiveMode != config.PermissionModeAsk ||
		got.CeilingMode != config.PermissionModeAsk ||
		got.DeviceID != "mac-mini" ||
		got.Reason != PermissionClampReasonDeviceCeiling {
		t.Fatalf("unexpected PermissionClampInfo: %+v", got)
	}

	// When requestedMode is already within ceiling (plan <= ask), no clamp frame should be emitted.
	res2, err2 := remoteExec.RunTurn(ctx, TurnRequest{
		TaskID:         "tsk-mesh-clamp-2",
		DispatchSeq:    1,
		Bot:            config.BotConfig{ID: "coder", Harness: "claude"},
		Prompt:         "plan only",
		WorkspaceID:    "ws-1",
		PermissionMode: config.PermissionModePlan,
		OnPermissionClamped: func(info PermissionClampInfo) {
			mu.Lock()
			clamped = append(clamped, info)
			mu.Unlock()
		},
	})
	if err2 != nil || res2 == nil {
		t.Fatalf("RunTurn plan failed: res=%+v err=%v", res2, err2)
	}
	mu.Lock()
	gotClamped2 := len(clamped)
	mu.Unlock()
	if gotClamped2 != 0 {
		t.Fatalf("expected 0 clamp callbacks when within ceiling, got %d", gotClamped2)
	}
}
