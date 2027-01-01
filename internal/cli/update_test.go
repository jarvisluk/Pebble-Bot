package cli

import (
	"archive/tar"
	"bot-hub/internal/channel"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/update"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCLIUpdateCommands(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/jarvisluk/Pebble-Bot/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.9.0", "name": "Pebble v9.9.0", "body": "- Release notes line", "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v9.9.0"})
		case "/repos/jarvisluk/Pebble-Bot/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"tag_name": "v9.9.1-rc.1", "prerelease": true, "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v9.9.1-rc.1"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()
	stateDir := t.TempDir()
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_UPDATE_API_URL", ghSrv.URL)
	oldVer := protocol.AppVersion
	protocol.AppVersion = "0.1.0"
	defer func() { protocol.AppVersion = oldVer }()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, t.TempDir(), &out, &errBuf)
		return out.String(), errBuf.String(), code
	}
	if out, errOut, code := run("update"); code != 0 || !strings.Contains(out, "v9.9.0") {
		t.Fatalf("pebble update failed: code=%d out=%s err=%s", code, out, errOut)
	}
	out, errOut, code := run("update", "check", "--channel", "prerelease", "--json")
	tbFailIf(t, code != 0, "pebble update check --json failed: code=%d err=%s", code, errOut)
	var st update.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode json output: %v\n%s", err, out)
	}
	tbFailIf(t, !st.HasUpdate || st.Latest == nil || st.Latest.Version != "9.9.1-rc.1", "unexpected status: %+v", st)
	if out, errOut, code := run("update", "auto", "off", "24h"); code != 0 || !strings.Contains(out, "autoCheck: off (interval: 24h)") {
		t.Fatalf("update auto failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("update", "channel", "prerelease"); code != 0 || !strings.Contains(out, "channel: prerelease") {
		t.Fatalf("update channel failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("update", "proxy", "http://127.0.0.1:7890"); code != 0 || !strings.Contains(out, "http://127.0.0.1:7890") {
		t.Fatalf("update proxy failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("update", "proxy", "off"); code != 0 || !strings.Contains(out, "proxy: off") {
		t.Fatalf("update proxy off failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, _, code := run("update", "auto", "bad"); code == 0 {
		t.Fatal("expected non-zero exit code for invalid auto argument")
	}
	protocol.AppVersion = "9.9.0"
	if out, errOut, code := run("update", "check", "--channel", "stable"); code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("expected up to date message: code=%d out=%s err=%s", code, out, errOut)
	}
}
func TestCLIUpdateApplyAndStatusOffline(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("in-place binary self-update is unix-only") })
	tmp := t.TempDir()
	targetBin := tmp + "/pebble"
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755))
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw, script := tar.NewWriter(gz), []byte("#!/bin/sh\necho '{\"version\":\"0.9.0\"}'\n")
	tbMust(t, tw.WriteHeader(&tar.Header{Name: "pebble_0.9.0_" + runtime.GOOS + "_" + runtime.GOARCH + "/pebble", Mode: 0o755, Size: int64(len(script))}))
	tbMust(t, tbDrop1(tw.Write(script)))
	_ = tw.Close()
	_ = gz.Close()
	archiveRaw := buf.Bytes()
	sum, assetName := sha256.Sum256(archiveRaw), "pebble_0.9.0_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/Pebble-Bot/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + assetName + "\n"))
		case "/jarvisluk/Pebble-Bot/releases/download/v0.9.0/" + assetName:
			_, _ = w.Write(archiveRaw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", tmp+"/state")
	t.Setenv("PEBBLE_UPDATE_WEB_URL", srv.URL)
	t.Setenv("PEBBLE_SELF_UPDATE_TARGET", targetBin)
	prevAllowPrivate := cliUpdateAllowPrivateHostsForTest
	cliUpdateAllowPrivateHostsForTest = true
	t.Cleanup(func() { cliUpdateAllowPrivateHostsForTest = prevAllowPrivate })
	oldVer := protocol.AppVersion
	protocol.AppVersion = "0.1.0"
	defer func() { protocol.AppVersion = oldVer }()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, t.TempDir(), &out, &errBuf)
		return out.String(), errBuf.String(), code
	}
	out, errOut, code := run("update", "status", "--json")
	tbFailIf(t, code != 0, "update status failed: code=%d err=%s", code, errOut)
	var st update.Status
	tbMustf(t, json.Unmarshal([]byte(out), &st), "decode status: %v")
	tbFailIf(t, !st.SelfUpdateSupported || st.InstallKind != update.InstallKindBinary, "expected binary self-update support, got %+v", st)
	out, errOut, code = run("update", "apply", "--version", "0.9.0")
	tbFailIf(t, code != 0 || !strings.Contains(out, "0.9.0"), "update apply failed: code=%d out=%s err=%s", code, out, errOut)
	raw, err := os.ReadFile(targetBin)
	tbFailIf(t, err != nil || !strings.Contains(string(raw), "0.9.0"), "expected replaced binary 0.9.0, got %q err=%v", string(raw), err)
}
func TestCLIUpdateApplyLocalFromInsideBotTurnIsNonBlocking(t *testing.T) {
	workDir, stagedRel := t.TempDir(), filepath.Join("build", "stage", "pebble")
	stagedAbs := filepath.Join(workDir, stagedRel)
	tbMust(t, os.MkdirAll(filepath.Dir(stagedAbs), 0o755))
	tbMust(t, os.WriteFile(stagedAbs, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"bot123\"}'\n"), 0o755))
	var gotPayload map[string]any
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/meta":
			_ = json.NewEncoder(w).Encode(protocol.ServerInfo{ProtocolVersion: protocol.CurrentProtocol, Version: "0.4.5", Capabilities: []string{protocol.CapUpdateCheck, protocol.CapUpdateApply}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/update":
			_ = json.NewEncoder(w).Encode(update.Status{CurrentVersion: "0.4.5", State: update.StateUpToDate, SelfUpdateSupported: true, InstallKind: update.InstallKindBinary})
		case r.Method == http.MethodPost && r.URL.Path == "/api/update/apply":
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(update.Status{CurrentVersion: "0.4.5", State: update.StateWaitingIdle, SelfUpdateSupported: true, InstallKind: update.InstallKindBinary, TargetVersion: "0.4.5+bot123", LocalSource: true, Progress: 100, Drain: &update.DrainStatus{ActiveTurns: 1, IdleSeconds: 30}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer hubSrv.Close()
	t.Setenv("PEBBLE_URL", hubSrv.URL)
	t.Setenv("PEBBLE_BOT_ID", "dev-bot")
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", "")
	var out, errBuf bytes.Buffer
	if code := runCommand(context.Background(), []string{"update", "apply", "--from", stagedRel, "--when-idle", "30s", "--json"}, workDir, &out, &errBuf); code != 0 {
		t.Fatalf("expected immediate non-blocking exit 0 inside bot turn, got code=%d err=%s", code, errBuf.String())
	}
	tbFailIf(t, gotPayload["localPath"] != stagedAbs, "expected resolved absolute localPath %q, got %#v", stagedAbs, gotPayload["localPath"])
	tbFailIf(t, gotPayload["idleSeconds"] != float64(30), "expected idleSeconds=30, got %#v", gotPayload["idleSeconds"])
	var st update.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("decode json output: %v\n%s", err, out.String())
	}
	tbFailIf(t, st.State != update.StateWaitingIdle || !st.LocalSource || st.TargetVersion != "0.4.5+bot123", "unexpected bot apply response: %+v", st)
}
func TestParseIdleWaitSeconds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    int
		wantErr bool
	}{{"", 0, false}, {"0", 0, false}, {"30", 30, false}, {"30s", 30, false}, {"2m", 120, false}, {"500ms", 1, false}, {"-5", 0, true}, {"-1s", 0, true}, {"abc", 0, true}}
	for _, tc := range cases {
		got, err := parseIdleWaitSeconds(tc.in)
		tbFailIf(t, (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want), "parseIdleWaitSeconds(%q) = (%d, %v), want (%d, err=%v)", tc.in, got, err, tc.want, tc.wantErr)
	}
}
func TestCLIUpdateRefusesOfflineFallbackOnAuthErrorOrScopedToken(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	tbMust(t, os.MkdirAll(stateDir, 0o755))
	targetBin, origTarget := filepath.Join(tmp, "pebble"), "#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"
	tbMust(t, os.WriteFile(targetBin, []byte(origTarget), 0o755))
	stagedBin := filepath.Join(tmp, "staged-pebble")
	tbMust(t, os.WriteFile(stagedBin, []byte("#!/bin/sh\necho '{\"version\":\"9.9.9\"}'\n"), 0o755))
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden"}`))
	}))
	defer hubSrv.Close()
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", stateDir)
	t.Setenv("PEBBLE_SELF_UPDATE_TARGET", targetBin)
	t.Setenv("PEBBLE_URL", hubSrv.URL)
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(pebbleapi.WithNoDialRetry(context.Background()), args, tmp, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}
	if _, errOut, code := run("update", "apply", "--hub-url", hubSrv.URL, "--from", stagedBin); code == 0 || !strings.Contains(strings.ToLower(errOut), "forbidden") {
		t.Fatalf("expected update apply to fail with forbidden, got code=%d err=%s", code, errOut)
	}
	if raw, err := os.ReadFile(targetBin); err != nil || string(raw) != origTarget {
		t.Fatalf("update apply modified target binary offline despite Hub 403: err=%v body=%q", err, string(raw))
	}
	for _, cmdArgs := range [][]string{{"update", "auto", "--hub-url", hubSrv.URL, "off"}, {"update", "channel", "--hub-url", hubSrv.URL, "prerelease"}, {"update", "proxy", "--hub-url", hubSrv.URL, "http://127.0.0.1:8080"}, {"update", "status", "--hub-url", hubSrv.URL}} {
		if _, errOut, code := run(cmdArgs...); code == 0 || !strings.Contains(strings.ToLower(errOut), "forbidden") {
			t.Fatalf("expected %v to fail on Hub 403, got code=%d err=%s", cmdArgs, code, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, "update.json")); !os.IsNotExist(err) {
		t.Fatalf("expected state/update.json untouched after Hub 403, got err=%v", err)
	}
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_bot_scoped_token")
	t.Setenv("PEBBLE_URL", "http://127.0.0.1:1")
	if _, errOut, code := run("update", "apply", "--from", stagedBin); code == 0 || !strings.Contains(strings.ToLower(errOut), "human approval") || !strings.Contains(strings.ToLower(errOut), "offline fallback is disabled") {
		t.Fatalf("expected scoped token update apply without running hub to fail cleanly without offline fallback, got code=%d err=%s", code, errOut)
	}
	for _, cmdArgs := range [][]string{{"update", "auto", "off"}, {"update", "channel", "prerelease"}, {"update", "proxy", "http://127.0.0.1:8080"}, {"update", "check"}, {"update", "status"}} {
		if _, errOut, code := run(cmdArgs...); code == 0 || !strings.Contains(strings.ToLower(errOut), "admin") {
			t.Fatalf("expected scoped token %v to fail with admin error, got code=%d err=%s", cmdArgs, code, errOut)
		}
	}
	if raw, err := os.ReadFile(targetBin); err != nil || string(raw) != origTarget {
		t.Fatalf("scoped token modified target binary offline: err=%v body=%q", err, string(raw))
	}
}

func TestCLIUpdateApplyBotApprovalAndStageTerminalAdminEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell stub test")
	}
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	wsOps := filepath.Join(tmp, "workspaces", "ops")
	cfgPath := filepath.Join(tmp, "config", "bots.json")
	tbMust(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	tbMust(t, os.MkdirAll(wsOps, 0o755))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	cfg := &config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: port, APIToken: "master-admin-secret"},
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: wsOps, Harness: "opencode"}},
	}
	tbMust(t, os.WriteFile(cfgPath, []byte(`{"http":{"host":"127.0.0.1","port":`+fmt.Sprintf("%d", port)+`,"apiToken":"master-admin-secret"}}`), 0o600))

	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	targetBin := filepath.Join(tmp, "pebble")
	tbMust(t, os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"old000\"}'\n"), 0o755))
	stagedBin := filepath.Join(tmp, "staged-pebble")
	tbMust(t, os.WriteFile(stagedBin, []byte("#!/bin/sh\necho '{\"version\":\"0.4.6\",\"commit\":\"new999\"}'\n"), 0o755))

	mgr := update.NewManager(update.Options{
		StateDir:          filepath.Join(tmp, "state"),
		CurrentVersion:    "0.4.5",
		InstallTargetPath: targetBin,
		Drain: &update.DrainHooks{
			WaitIdle: func(ctx context.Context, _ time.Duration, _ func(update.DrainStatus)) error {
				<-ctx.Done()
				return ctx.Err()
			},
			BeginDrain: func(reason string) update.DrainStatus {
				a := h.BeginDrain(reason)
				return update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs}
			},
			EndDrain: h.EndDrain,
			WaitDrained: func(ctx context.Context, onChange func(update.DrainStatus)) error {
				return h.WaitDrained(ctx, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs})
					}
				})
			},
		},
	})
	httpSrv := channel.NewHTTPServer(h, cfg.HTTP)
	httpSrv.SetUpdater(mgr)
	startErr := make(chan error, 1)
	go func() { startErr <- httpSrv.Start() }()
	defer func() {
		_ = httpSrv.Shutdown(context.Background())
		<-startErr
	}()
	ready := false
	readyTimer := time.NewTimer(5 * time.Second)
	readyTick := time.NewTicker(10 * time.Millisecond)
	for !ready {
		if resp, gerr := http.Get(baseURL + "/healthz"); gerr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		select {
		case <-readyTimer.C:
			readyTimer.Stop()
			readyTick.Stop()
			t.Fatalf("HTTPServer did not become ready on %s", baseURL)
		case <-readyTick.C:
		}
	}
	readyTimer.Stop()
	readyTick.Stop()

	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	defer h.RevokeScopedToken(opsTok)
	opsBot := cfg.Bots[0]
	tbMust(t, config.EnsureWorkspaceWithToken(&opsBot, cfg, "", opsTok))

	clearEnv := func() {
		for _, k := range []string{"PEBBLE_URL", "BOT_HUB_URL", "PEBBLE_BOT_ID", "BOT_HUB_BOT_ID", "PEBBLE_CONFIG", "BOT_HUB_CONFIG", "PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_API_TOKEN_FILE", "PEBBLE_TASK_ID", "PEBBLE_MCP_ROLE", "PEBBLE_STAGE_TERMINAL", "PEBBLE_UPDATE_STATE_DIR", "SUDO_USER"} {
			t.Setenv(k, "")
		}
	}

	// 1. Default non-blocking: Bot subprocess invokes `pebble update apply --from <staged> --when-idle 30s --json`
	//    -> exits 0 IMMEDIATELY with state=pending_approval; after CLI exits, human approves -> Hub arms update directly.
	clearEnv()
	t.Setenv("PEBBLE_URL", baseURL)
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_API_TOKEN", opsTok)
	endRoutine := h.BeginRoutineExecution()
	var asyncOut, asyncErr bytes.Buffer
	asyncCode := runCommand(context.Background(), []string{"update", "apply", "--from", stagedBin, "--when-idle", "30s", "--json"}, wsOps, &asyncOut, &asyncErr)
	tbFailIf(t, asyncCode != 0, "bot async update apply failed: code=%d out=%s err=%s", asyncCode, asyncOut.String(), asyncErr.String())
	var pendingSt update.Status
	tbMust(t, json.Unmarshal(asyncOut.Bytes(), &pendingSt))
	tbFailIf(t, pendingSt.State != update.StatePendingApproval || pendingSt.ApprovalID == "" || pendingSt.TargetVersion != "0.4.6+new999", "unexpected bot async apply JSON: %+v", pendingSt)

	items := h.ListApprovals("ops")
	tbFailIf(t, len(items) != 1 || items[0].ID != pendingSt.ApprovalID || items[0].ToolName != hub.UpdateApprovalToolName, "expected pending update approval card, got %+v", items)
	_, err = h.ReplyApproval(items[0].ID, "allow_once", "", "")
	tbMust(t, err)
	armDeadline := time.NewTimer(3 * time.Second)
	armTick := time.NewTicker(10 * time.Millisecond)
	for mgr.Status().State != update.StateDraining {
		select {
		case <-armDeadline.C:
			armDeadline.Stop()
			armTick.Stop()
			t.Fatalf("timed out waiting for detached approval callback to arm draining, got %+v", mgr.Status())
		case <-armTick.C:
		}
	}
	armDeadline.Stop()
	armTick.Stop()
	tbFailIf(t, mgr.Status().TargetVersion != "0.4.6+new999" || mgr.Status().ApplyMode != update.ApplyModeGraceful, "unexpected armed update status: %+v", mgr.Status())
	_, err = mgr.CancelApply()
	tbMust(t, err)

	// 1b. Default human-readable output prints clear persistent approval guidance and exits 0.
	var textOut, textErr bytes.Buffer
	textCode := runCommand(context.Background(), []string{"update", "apply", "--from", stagedBin}, wsOps, &textOut, &textErr)
	tbFailIf(t, textCode != 0 || !strings.Contains(textOut.String(), "Persistent update approval card sent"), "unexpected text output: code=%d out=%s err=%s", textCode, textOut.String(), textErr.String())
	if curItems := h.ListApprovals("ops"); len(curItems) == 1 {
		_, err = h.ReplyApproval(curItems[0].ID, "reject", "", "cleanup")
		tbMust(t, err)
	}

	// 2. Explicit --wait: Bot subprocess waits synchronously -> human approves -> exit 0 with armed status; human rejects -> exit 1 with reason.
	type cliRes struct {
		out, errOut string
		code        int
	}
	waitApproval := func() hub.PendingApproval {
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			if items := h.ListApprovals("ops"); len(items) > 0 {
				return items[0]
			}
			select {
			case <-timer.C:
				t.Fatalf("timed out waiting for pending update approval")
				return hub.PendingApproval{}
			case <-tick.C:
			}
		}
	}
	doneWaitApprove := make(chan cliRes, 1)
	go func() {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), []string{"update", "apply", "--from", stagedBin, "--when-idle", "30s", "--wait", "--json"}, wsOps, &out, &errBuf)
		doneWaitApprove <- cliRes{out: out.String(), errOut: errBuf.String(), code: code}
	}()
	apWait := waitApproval()
	_, err = h.ReplyApproval(apWait.ID, "allow_once", "", "")
	tbMust(t, err)
	resApprove := <-doneWaitApprove
	tbFailIf(t, resApprove.code != 0, "bot update apply --wait after approval failed: code=%d out=%s err=%s", resApprove.code, resApprove.out, resApprove.errOut)
	var st update.Status
	tbMust(t, json.Unmarshal([]byte(resApprove.out), &st))
	tbFailIf(t, st.State != update.StateDraining || st.TargetVersion != "0.4.6+new999" || st.ApplyMode != update.ApplyModeGraceful, "unexpected bot --wait apply JSON: %+v", st)
	_, err = mgr.CancelApply()
	tbMust(t, err)
	endRoutine()

	done2 := make(chan cliRes, 1)
	go func() {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), []string{"update", "apply", "--from", stagedBin, "--wait"}, wsOps, &out, &errBuf)
		done2 <- cliRes{out: out.String(), errOut: errBuf.String(), code: code}
	}()
	ap2 := waitApproval()
	tbFailIf(t, ap2.ID == "", "expected second pending update approval")
	_, err = h.ReplyApproval(ap2.ID, "reject", "", "hold off")
	tbMust(t, err)
	res2 := <-done2
	tbFailIf(t, res2.code == 0 || !strings.Contains(res2.errOut, "hold off"), "expected rejection error with reason, got code=%d err=%s", res2.code, res2.errOut)

	// 3. Human in Stage Terminal inside bot workspace (with opencode.json holding pbl_s_*) runs `pebble update apply` directly as admin (no approval card, no scoped token error).
	clearEnv()
	t.Setenv("PEBBLE_STAGE_TERMINAL", "1")
	t.Setenv("PEBBLE_URL", baseURL)
	t.Setenv("PEBBLE_CONFIG", cfgPath)
	var stageOut, stageErr bytes.Buffer
	stageCode := runCommand(context.Background(), []string{"update", "apply", "--from", stagedBin, "--when-idle", "30s", "--no-wait", "--json"}, wsOps, &stageOut, &stageErr)
	tbFailIf(t, stageCode != 0, "Stage Terminal update apply failed: code=%d out=%s err=%s", stageCode, stageOut.String(), stageErr.String())
	tbFailIf(t, len(h.ListApprovals("")) != 0, "Stage Terminal human admin update apply must not create approval card")
	_, err = mgr.CancelApply()
	tbMust(t, err)

	// 4. Human in Stage Terminal runs `pebble update status` and `pebble desktop setup --node local` as admin.
	stageOut.Reset()
	stageErr.Reset()
	statusCode := runCommand(context.Background(), []string{"update", "status", "--json"}, wsOps, &stageOut, &stageErr)
	tbFailIf(t, statusCode != 0 || !strings.Contains(stageOut.String(), `"currentVersion"`), "Stage Terminal update status failed: code=%d out=%s err=%s", statusCode, stageOut.String(), stageErr.String())

	var localDesktopCalls atomic.Int32
	origDesktopSetup := runLocalDesktopSetup
	runLocalDesktopSetup = func(ctx context.Context, stdout io.Writer) error {
		localDesktopCalls.Add(1)
		return writeJSONOut(stdout, []byte(`{"ok":true,"mode":"local"}`))
	}
	t.Cleanup(func() { runLocalDesktopSetup = origDesktopSetup })
	stageOut.Reset()
	stageErr.Reset()
	deskCode := runCommand(context.Background(), []string{"desktop", "setup", "--node", "local"}, wsOps, &stageOut, &stageErr)
	tbFailIf(t, deskCode != 0 || localDesktopCalls.Load() != 1, "Stage Terminal desktop setup failed: code=%d calls=%d out=%s err=%s", deskCode, localDesktopCalls.Load(), stageOut.String(), stageErr.String())
}
