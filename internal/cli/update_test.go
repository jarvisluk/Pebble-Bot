package cli

import (
	"archive/tar"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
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
		code := runCommand(context.Background(), args, tmp, &out, &errBuf)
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
	for _, cmdArgs := range [][]string{{"update", "apply", "--from", stagedBin}, {"update", "auto", "off"}, {"update", "channel", "prerelease"}, {"update", "proxy", "http://127.0.0.1:8080"}, {"update", "check"}, {"update", "status"}} {
		if _, errOut, code := run(cmdArgs...); code == 0 || !strings.Contains(strings.ToLower(errOut), "admin") {
			t.Fatalf("expected scoped token %v to fail with admin error, got code=%d err=%s", cmdArgs, code, errOut)
		}
	}
	if raw, err := os.ReadFile(targetBin); err != nil || string(raw) != origTarget {
		t.Fatalf("scoped token modified target binary offline: err=%v body=%q", err, string(raw))
	}
}
