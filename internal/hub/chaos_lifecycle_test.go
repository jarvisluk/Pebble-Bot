package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChaosDetachedInFlightRestartReaperAllowsNextTurn(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")

	rh := &recoveryTestHarness{
		kind: "chaosreapfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-chaos-after-reap",
				Text:      "chaos-next-turn-ok",
			}, nil
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{
		StateDir: runnerDir,
		Version:  "0.3.258",
		Commit:   "chaos1",
		Registry: runnerReg,
	})
	tbFailIf(t, err != nil, "NewServer: %v", err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()

	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()

	now := time.Now().UTC()
	expiredCreated := now.Add(-(maxInFlightRecoveryAge + time.Hour)).Format(state.FixedWidthUTCFormat)
	zombieCreated := now.Add(-2 * time.Hour).Format(state.FixedWidthUTCFormat)

	// Seed an expired detached run (cleared by startup settlement) and a zombie detached run missing from runnerd.
	tbMustf(t, st.UpsertInFlightRun(state.InFlightRun{
		RunID:          "turn:chaosbot:expired-detached",
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "chaosbot",
		BotID:          "chaosbot",
		Status:         state.InFlightStatusRunning,
		RunnerDetached: true,
		LastSeq:        4,
		CreatedAt:      expiredCreated,
	}), "UpsertInFlightRun expired: %v")

	reg := harness.NewRegistry()
	reg.Register(rh)
	rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots: []config.BotConfig{{
			ID:        "chaosbot",
			Name:      "ChaosBot",
			Workspace: filepath.Join(tmp, "workspaces", "chaosbot"),
			Harness:   rh.Kind(),
		}},
	}
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
	defer h.Close()

	rows, err := st.ListRunningInFlightRuns()
	tbFailIf(t, err != nil || len(rows) != 0, "expected expired detached run cleared on restart, got len=%d err=%v", len(rows), err)

	// Inject a second zombie detached run after startup and run reaper.
	zombieID := "turn:chaosbot:zombie-detached"
	tbMustf(t, st.UpsertInFlightRun(state.InFlightRun{
		RunID:          zombieID,
		OwnerKind:      state.InFlightOwnerBot,
		OwnerID:        "chaosbot",
		BotID:          "chaosbot",
		Status:         state.InFlightStatusRunning,
		RunnerDetached: true,
		LastSeq:        9,
		CreatedAt:      zombieCreated,
	}), "UpsertInFlightRun zombie: %v")

	reaped := h.reapStaleDetachedInFlightRuns(now, 30*time.Minute)
	tbFailIf(t, reaped != 1, "expected 1 reaped zombie detached run, got %d", reaped)
	_, ok, err := st.GetInFlightRun(zombieID)
	tbFailIf(t, err != nil || ok, "expected zombie detached row deleted, ok=%v err=%v", ok, err)

	// Verify a fresh turn executes cleanly on the same bot lane without wedging.
	tbMustf(t, tbDrop1(h.SendAsync("chaosbot", "hello after chaos", SendOptions{Source: "http"})), "SendAsync: %v")
	waitUntil(t, 5*time.Second, "new turn completes after reaper cleanup", func() bool {
		msgs, merr := st.ListMessages("chaosbot", 20)
		if merr != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, "chaos-next-turn-ok") {
				return true
			}
		}
		return false
	})
}

func TestChaosPush413BackoffAndNoTmpPackLeak(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mirrors := project.NewMirrorManager(t.TempDir())
	mirrorPath, err := mirrors.EnsureMirror(ctx, "chaos-413")
	tbMust(t, err)

	packDir := filepath.Join(mirrorPath, "objects", "pack")
	tbMust(t, os.MkdirAll(packDir, 0o755))
	stalePack := filepath.Join(packDir, "tmp_pack_chaos_stale")
	tbMust(t, os.WriteFile(stalePack, []byte("stale-pack-data"), 0o644))
	old := time.Now().Add(-30 * time.Minute)
	tbMust(t, os.Chtimes(stalePack, old, old))

	handler := project.NewSmartHTTPHandler(project.SmartHTTPOptions{
		Mirrors:      mirrors,
		PathPrefix:   "/api/git/",
		MaxBodyBytes: 64,
		AutoEnsure:   false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/git/chaos-413.git/git-receive-pack", bytes.NewReader(bytes.Repeat([]byte("z"), 256)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	tbFailIf(t, rec.Code != http.StatusRequestEntityTooLarge, "status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	if _, statErr := os.Stat(stalePack); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale tmp_pack removed after 413, stat err = %v", statErr)
	}

	// Verify Hub-side 413 backoff suppresses retries until backoff elapses or digest changes.
	h := &Hub{}
	t0 := time.Date(2027, 1, 1, 16, 0, 0, 0, time.UTC)
	digestV1 := "1111111111111111111111111111111111111111"
	digestV2 := "2222222222222222222222222222222222222222"
	err413 := errors.New("RPC failed; HTTP 413 Request Entity Too Large")
	tbFailIf(t, !isPayloadTooLargeError(err413), "expected err413 classified as payload too large")

	h.recordPush413Failure("chaos-413", "chaos-413", digestV1, t0, err413)
	tbFailIf(t, !h.shouldSuppressPush413("chaos-413", digestV1, t0.Add(2*time.Minute)), "expected suppression during 5m backoff")
	tbFailIf(t, h.shouldSuppressPush413("chaos-413", digestV1, t0.Add(5*time.Minute)), "expected retry allowed after 5m backoff")

	h.recordPush413Failure("chaos-413", "chaos-413", digestV1, t0.Add(5*time.Minute), err413)
	h.recordPush413Failure("chaos-413", "chaos-413", digestV1, t0.Add(35*time.Minute), err413)
	tbFailIf(t, !h.shouldSuppressPush413("chaos-413", digestV1, t0.Add(24*time.Hour)), "expected indefinite suppression for same digest after 3rd 413")
	tbFailIf(t, !h.shouldSuppressPush413("chaos-413", digestV2, t0.Add(36*time.Minute)), "expected suppression maintained for unrelated digest change within reset window")
	tbFailIf(t, h.shouldSuppressPush413("chaos-413", digestV2, t0.Add(35*time.Minute+push413ResetAfter)), "expected probe retry allowed after reset window when digest changes")
}
