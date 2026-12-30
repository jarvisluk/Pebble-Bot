package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadWithRunnerFailsClosedWhenInstanceLockHeldAndSucceedsOnHandoff(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	wsDir := filepath.Join(root, "workspaces", "forge")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	tbMust(t, os.MkdirAll(wsDir, 0o700))

	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "mesh": {"enabled": false},
  "bots": [
    {"id": "forge", "name": "Forge", "workspace": "./workspaces/forge", "harness": "claude", "model": "opus"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	lock, err := hub.TryAcquireInstanceLock(stateDir)
	tbMust(t, err)

	origTimeout := hubInstanceLockWaitTimeout
	hubInstanceLockWaitTimeout = 150 * time.Millisecond
	t.Cleanup(func() { hubInstanceLockWaitTimeout = origTimeout })

	// While lock is held past timeout, loadWithRunner must fail with ErrHubInstanceLocked
	// and MUST NOT create hub.db.
	h, _, err := loadWithRunner(context.Background(), root, cfgPath, true)
	if h != nil {
		h.Close()
	}
	if !errors.Is(err, hub.ErrHubInstanceLocked) {
		t.Fatalf("expected ErrHubInstanceLocked, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(stateDir, "hub.db")); !os.IsNotExist(statErr) {
		t.Fatalf("loadWithRunner must not create hub.db when instance lock fails, statErr=%v", statErr)
	}

	// Now test restart handoff: release lock after 80ms within a 2s wait timeout.
	hubInstanceLockWaitTimeout = 2 * time.Second
	releaseTimer := time.AfterFunc(80*time.Millisecond, lock.Close)
	defer releaseTimer.Stop()
	t.Setenv("PEBBLE_RUNNER_DAEMON", "0")
	h2, _, err2 := loadWithRunner(context.Background(), root, cfgPath, true)
	tbMust(t, err2)
	defer h2.Close()
}

func TestPebbleChatUsesHTTPAPIWithoutTouchingStateDir(t *testing.T) {
	t.Parallel()
	var gotMessage, gotSource string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"bots":[{"id":"forge","name":"Forge","workspace":"/tmp/forge"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/forge/message":
			var req struct {
				Message string `json:"message"`
				Source  string `json:"source"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotMessage = req.Message
			gotSource = req.Source
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"pong from api","sessionId":"sess-1","durationMs":12,"usage":{"costUsd":0.001}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := runMain([]string{"chat", "--hub-url", srv.URL, "forge"}, tmp, strings.NewReader("hello api\n/exit\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pebble chat exited %d: stderr=%s", code, stderr.String())
	}
	if gotMessage != "hello api" || gotSource != "cli" {
		t.Fatalf("unexpected chat API request: message=%q source=%q", gotMessage, gotSource)
	}
	if !strings.Contains(stdout.String(), "pong from api") {
		t.Fatalf("expected bot reply in stdout, got: %s", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(tmp, "state", "hub.db")); !os.IsNotExist(err) {
		t.Fatalf("pebble chat must never create hub.db locally, statErr=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "state", "hub.instance.lock")); !os.IsNotExist(err) {
		t.Fatalf("pebble chat must never create hub.instance.lock locally, statErr=%v", err)
	}
}

func TestRunServeConfirmsUpdateHealthyAndCLIUpdateCheckSkipsRollbackGuard(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	tbMust(t, os.MkdirAll(stateDir, 0o700))

	// Create fake updated binary + backup + pending health marker (attempts=0).
	binPath := filepath.Join(root, "pebble")
	backupPath := binPath + ".prev"
	tbMust(t, os.WriteFile(binPath, []byte("new-binary-v2"), 0o755))
	tbMust(t, os.WriteFile(backupPath, []byte("old-binary-v1"), 0o755))
	markerPath := filepath.Join(stateDir, ".update-pending-health.json")
	markerJSON := map[string]any{
		"targetPath":      binPath,
		"backupPath":      backupPath,
		"previousVersion": "0.3.163",
		"newVersion":      "0.3.164",
		"startedAt":       time.Now().UTC().Format(time.RFC3339),
		"attempts":        0,
	}
	rawMarker, _ := json.Marshal(markerJSON)
	tbMust(t, os.WriteFile(markerPath, rawMarker, 0o600))

	// Running CLI update manager (status/check) multiple times MUST NOT increment Attempts
	// or trigger binary rollback!
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", stateDir)
	for i := 0; i < 3; i++ {
		mgr := newCLIUpdateManager(connOpts{}, root)
		_ = mgr.Status()
	}
	curBin, err := os.ReadFile(binPath)
	tbMust(t, err)
	if string(curBin) != "new-binary-v2" {
		t.Fatalf("CLI update manager rolled back healthy binary! got %q", string(curBin))
	}
	afterRaw, err := os.ReadFile(markerPath)
	tbMust(t, err)
	var afterDoc struct {
		Attempts int `json:"attempts"`
	}
	tbMust(t, json.Unmarshal(afterRaw, &afterDoc))
	if afterDoc.Attempts != 0 {
		t.Fatalf("CLI update manager must not increment rollback attempts, got %d", afterDoc.Attempts)
	}

	// Now boot runServeWithDrain -> it must run RollbackGuard (first boot) and then call ConfirmHealthy(),
	// clearing .update-pending-health.json while keeping new-binary-v2 intact!
	stateFile := filepath.Join(stateDir, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()
	httpDisabled := false
	meshDisabled := false
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		StateFile:   stateFile,
		HTTP:        config.HTTPConfig{Enabled: &httpDisabled},
		Mesh:        &config.MeshConfig{Enabled: &meshDisabled},
		Bots:        []config.BotConfig{{ID: "forge", Name: "Forge", Workspace: filepath.Join(root, "workspaces", "forge"), Harness: "fake"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&statusTestHarness{kind: "fake", fn: func(context.Context, harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{Text: "ok"}, nil
	}})
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, serr := runServeWithDrain(ctx, h, filepath.Join(root, "config", "bots.json"), 0, nil)
		done <- serr
	}()

	deadline := time.Now().Add(3 * time.Second)
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(markerPath); os.IsNotExist(statErr) {
			break
		}
		<-poll.C
	}
	cancel()
	select {
	case serr := <-done:
		tbMust(t, serr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for runServeWithDrain to stop")
	}

	if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected runServeWithDrain to call ConfirmHealthy() and remove %s, statErr=%v", markerPath, statErr)
	}
	finalBin, err := os.ReadFile(binPath)
	tbMust(t, err)
	if string(finalBin) != "new-binary-v2" {
		t.Fatalf("healthy binary was unexpectedly replaced: %q", string(finalBin))
	}
}

func TestPebbleJoinRejectsWhenLiveHubHoldsInstanceLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	lock, err := hub.TryAcquireInstanceLock(stateDir)
	tbMust(t, err)
	defer lock.Close()

	err = persistJoinedPeerConfig(dir, "MyMac", "standard", tunnel.MeshBootstrapResult{
		MeshID:       "mesh-test-1",
		RemoteHostID: "remote-1",
		MeshLink:     "mesh://peer1@127.0.0.1:4433",
		Token:        "tok",
	})
	if err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("expected persistJoinedPeerConfig to fail when live Hub holds lock, got: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(stateDir, "hub.db")); !os.IsNotExist(statErr) {
		t.Fatalf("persistJoinedPeerConfig must not open/create hub.db while Hub holds lock, statErr=%v", statErr)
	}
}
