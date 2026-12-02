package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
)

func TestCLIUpdateCommands(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/jarvisluk/pebble/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v9.9.0",
				"name":     "Pebble v9.9.0",
				"body":     "- Release notes line",
				"html_url": "https://github.com/jarvisluk/pebble/releases/tag/v9.9.0",
			})
		case "/repos/jarvisluk/pebble/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"tag_name":   "v9.9.1-rc.1",
					"prerelease": true,
					"html_url":   "https://github.com/jarvisluk/pebble/releases/tag/v9.9.1-rc.1",
				},
			})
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

	// Default check -> finds v9.9.0.
	if out, errOut, code := run("update"); code != 0 || !strings.Contains(out, "v9.9.0") {
		t.Fatalf("pebble update failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// JSON check with --channel prerelease.
	out, errOut, code := run("update", "check", "--channel", "prerelease", "--json")
	if code != 0 {
		t.Fatalf("pebble update check --json failed: code=%d err=%s", code, errOut)
	}
	var st update.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode json output: %v\n%s", err, out)
	}
	if !st.HasUpdate || st.Latest == nil || st.Latest.Version != "9.9.1-rc.1" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// Configure auto, channel, and proxy.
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

	// Up-to-date case.
	protocol.AppVersion = "9.9.0"
	if out, errOut, code := run("update", "check", "--channel", "stable"); code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("expected up to date message: code=%d out=%s err=%s", code, out, errOut)
	}
}

func TestCLIUpdateApplyAndStatusOffline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-place binary self-update is unix-only")
	}
	tmp := t.TempDir()
	targetBin := tmp + "/pebble"
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	script := []byte("#!/bin/sh\necho '{\"version\":\"0.9.0\"}'\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: "pebble_0.9.0_" + runtime.GOOS + "_" + runtime.GOARCH + "/pebble",
		Mode: 0o755,
		Size: int64(len(script)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(script); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	archiveRaw := buf.Bytes()
	sum := sha256.Sum256(archiveRaw)
	assetName := "pebble_0.9.0_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/download/v0.9.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + assetName + "\n"))
		case "/jarvisluk/pebble/releases/download/v0.9.0/" + assetName:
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

	// Status reports self-update supported.
	out, errOut, code := run("update", "status", "--json")
	if code != 0 {
		t.Fatalf("update status failed: code=%d err=%s", code, errOut)
	}
	var st update.Status
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.SelfUpdateSupported || st.InstallKind != update.InstallKindBinary {
		t.Fatalf("expected binary self-update support, got %+v", st)
	}

	// Apply downloads, verifies checksum, and atomically replaces targetBin.
	out, errOut, code = run("update", "apply", "--version", "0.9.0")
	if code != 0 || !strings.Contains(out, "0.9.0") {
		t.Fatalf("update apply failed: code=%d out=%s err=%s", code, out, errOut)
	}
	raw, err := os.ReadFile(targetBin)
	if err != nil || !strings.Contains(string(raw), "0.9.0") {
		t.Fatalf("expected replaced binary 0.9.0, got %q err=%v", string(raw), err)
	}
}

func TestCLIUpdateApplyLocalFromInsideBotTurnIsNonBlocking(t *testing.T) {
	workDir := t.TempDir()
	stagedRel := filepath.Join("build", "stage", "pebble")
	stagedAbs := filepath.Join(workDir, stagedRel)
	if err := os.MkdirAll(filepath.Dir(stagedAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedAbs, []byte("#!/bin/sh\necho '{\"version\":\"0.4.5\",\"commit\":\"bot123\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var gotPayload map[string]any
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/meta":
			_ = json.NewEncoder(w).Encode(protocol.ServerInfo{
				ProtocolVersion: protocol.CurrentProtocol,
				Version:         "0.4.5",
				Capabilities:    []string{protocol.CapUpdateCheck, protocol.CapUpdateApply},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/update":
			_ = json.NewEncoder(w).Encode(update.Status{
				CurrentVersion:      "0.4.5",
				State:               update.StateUpToDate,
				SelfUpdateSupported: true,
				InstallKind:         update.InstallKindBinary,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/update/apply":
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(update.Status{
				CurrentVersion:      "0.4.5",
				State:               update.StateWaitingIdle,
				SelfUpdateSupported: true,
				InstallKind:         update.InstallKindBinary,
				TargetVersion:       "0.4.5+bot123",
				LocalSource:         true,
				Progress:            100,
				Drain:               &update.DrainStatus{ActiveTurns: 1, IdleSeconds: 30},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer hubSrv.Close()

	// Simulate invocation inside an active Pebble bot turn without passing --no-wait.
	t.Setenv("PEBBLE_URL", hubSrv.URL)
	t.Setenv("PEBBLE_BOT_ID", "dev-bot")
	t.Setenv("PEBBLE_UPDATE_STATE_DIR", "")

	var out, errBuf bytes.Buffer
	code := runCommand(context.Background(), []string{
		"update", "apply", "--from", stagedRel, "--when-idle", "30s", "--json",
	}, workDir, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected immediate non-blocking exit 0 inside bot turn, got code=%d err=%s", code, errBuf.String())
	}
	if gotPayload["localPath"] != stagedAbs {
		t.Fatalf("expected resolved absolute localPath %q, got %#v", stagedAbs, gotPayload["localPath"])
	}
	if gotPayload["idleSeconds"] != float64(30) {
		t.Fatalf("expected idleSeconds=30, got %#v", gotPayload["idleSeconds"])
	}
	var st update.Status
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatalf("decode json output: %v\n%s", err, out.String())
	}
	if st.State != update.StateWaitingIdle || !st.LocalSource || st.TargetVersion != "0.4.5+bot123" {
		t.Fatalf("unexpected bot apply response: %+v", st)
	}
}

func TestParseIdleWaitSeconds(t *testing.T) {
	cases := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"30", 30, false},
		{"30s", 30, false},
		{"2m", 120, false},
		{"500ms", 1, false},
		{"-5", 0, true},
		{"-1s", 0, true},
		{"abc", 0, true},
	}
	for _, tc := range cases {
		got, err := parseIdleWaitSeconds(tc.in)
		if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
			t.Fatalf("parseIdleWaitSeconds(%q) = (%d, %v), want (%d, err=%v)", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestCLIUpdateRefusesOfflineFallbackOnAuthErrorOrScopedToken(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetBin := filepath.Join(tmp, "pebble")
	origTarget := "#!/bin/sh\necho '{\"version\":\"0.1.0\"}'\n"
	if err := os.WriteFile(targetBin, []byte(origTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	stagedBin := filepath.Join(tmp, "staged-pebble")
	if err := os.WriteFile(stagedBin, []byte("#!/bin/sh\necho '{\"version\":\"9.9.9\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Hub responds with HTTP 403 Forbidden (simulating scoped token or unauthorized admin).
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
		code := runCommand(context.Background(), args, tmp, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// 1. Live Hub returning 403 must fail immediately and NEVER run offline mgr.ApplySync.
	if _, errOut, code := run("update", "apply", "--hub-url", hubSrv.URL, "--from", stagedBin); code == 0 || !strings.Contains(strings.ToLower(errOut), "forbidden") {
		t.Fatalf("expected update apply to fail with forbidden, got code=%d err=%s", code, errOut)
	}
	if raw, err := os.ReadFile(targetBin); err != nil || string(raw) != origTarget {
		t.Fatalf("update apply modified target binary offline despite Hub 403: err=%v body=%q", err, string(raw))
	}

	// 2. Live Hub returning 403 must fail update auto/channel/proxy without writing state/update.json.
	for _, cmdArgs := range [][]string{
		{"update", "auto", "--hub-url", hubSrv.URL, "off"},
		{"update", "channel", "--hub-url", hubSrv.URL, "prerelease"},
		{"update", "proxy", "--hub-url", hubSrv.URL, "http://127.0.0.1:8080"},
		{"update", "status", "--hub-url", hubSrv.URL},
	} {
		if _, errOut, code := run(cmdArgs...); code == 0 || !strings.Contains(strings.ToLower(errOut), "forbidden") {
			t.Fatalf("expected %v to fail on Hub 403, got code=%d err=%s", cmdArgs, code, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(stateDir, "update.json")); !os.IsNotExist(err) {
		t.Fatalf("expected state/update.json untouched after Hub 403, got err=%v", err)
	}

	// 3. Scoped bot token (pbl_s_*) must fail immediately even without a reachable Hub.
	t.Setenv("PEBBLE_API_TOKEN", "pbl_s_bot_scoped_token")
	t.Setenv("PEBBLE_URL", "http://127.0.0.1:1")
	for _, cmdArgs := range [][]string{
		{"update", "apply", "--from", stagedBin},
		{"update", "auto", "off"},
		{"update", "channel", "prerelease"},
		{"update", "proxy", "http://127.0.0.1:8080"},
		{"update", "check"},
		{"update", "status"},
	} {
		if _, errOut, code := run(cmdArgs...); code == 0 || !strings.Contains(strings.ToLower(errOut), "admin") {
			t.Fatalf("expected scoped token %v to fail with admin error, got code=%d err=%s", cmdArgs, code, errOut)
		}
	}
	if raw, err := os.ReadFile(targetBin); err != nil || string(raw) != origTarget {
		t.Fatalf("scoped token modified target binary offline: err=%v body=%q", err, string(raw))
	}
}
