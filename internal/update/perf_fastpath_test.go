package update

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBuildCodesignRequirementDeveloperIDOID(t *testing.T) {
	t.Parallel()
	req := buildCodesignRequirement(codesignInfo{
		Identifier:    "local.pebble.desktop",
		TeamID:        "9SK9K2BH23",
		IsDeveloperID: true,
	})
	if !strings.Contains(req, "certificate leaf[field.1.2.840.113635.100.6.1.13]") {
		t.Fatalf("expected Apple Developer ID leaf OID 1.2.840.113635.100.6.1.13, got: %s", req)
	}
	if !strings.Contains(req, `certificate leaf[subject.OU] = "9SK9K2BH23"`) {
		t.Fatalf("expected TeamID constraint, got: %s", req)
	}
}

func TestCheckNowWarm304SkipsRedundantDiskWrite(t *testing.T) {
	t.Parallel()
	manifestBody, _ := json.Marshal(Manifest{
		SchemaVersion: 1,
		Repo:          "jarvisluk/Pebble-Bot",
		Channels: map[string]*ReleaseInfo{
			ChannelStable: {
				Version: "9.9.9",
				Tag:     "v9.9.9",
				Name:    "v9.9.9",
				URL:     "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v9.9.9",
			},
		},
	})
	const etag = `"etag-304-skip"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifestBody)
	}))
	defer srv.Close()

	stateDir := t.TempDir()
	mgr := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "0.1.0",
		ManifestURL:       srv.URL + "/update.json",
		AllowPrivateHosts: true,
	})
	st1 := mgr.CheckNow(context.Background(), "", "")
	if !st1.HasUpdate || st1.Latest == nil || st1.Latest.Version != "9.9.9" {
		t.Fatalf("unexpected initial check status: %+v", st1)
	}
	stateFile := filepath.Join(stateDir, "update.json")
	info1, err := os.Stat(stateFile)
	if err != nil {
		t.Fatalf("stat update.json after first check: %v", err)
	}

	time.Sleep(20 * time.Millisecond)
	st2 := mgr.CheckNow(context.Background(), "", "")
	if !st2.HasUpdate || st2.Latest == nil || st2.Latest.Version != "9.9.9" {
		t.Fatalf("unexpected 304 check status: %+v", st2)
	}
	info2, err := os.Stat(stateFile)
	if err != nil {
		t.Fatalf("stat update.json after 304 check: %v", err)
	}
	if !os.SameFile(info1, info2) || !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("expected 304 Not Modified to skip redundant disk rewrite")
	}
}

func TestPackageAndExtractMacOSAppZipFast(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "Pebble.app")
	binDir := filepath.Join(appDir, "Contents", "Resources", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	binFile := filepath.Join(binDir, "pebble")
	payload := []byte("#!/bin/sh\necho ok\n")
	if err := os.WriteFile(binFile, payload, 0o755); err != nil {
		t.Fatalf("write pebble: %v", err)
	}
	if err := os.Symlink("pebble", filepath.Join(binDir, "bot-hub")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	zipPath := filepath.Join(tmp, "out.zip")
	sha, sz, err := packageMacOSAppZipFast(context.Background(), appDir, zipPath)
	if err != nil {
		t.Fatalf("packageMacOSAppZipFast: %v", err)
	}
	if len(sha) != 64 || sz <= 0 {
		t.Fatalf("unexpected sha/size: sha=%q size=%d", sha, sz)
	}
	diskSHA, err := hashFileSHA256(zipPath)
	if err != nil {
		t.Fatalf("hashFileSHA256: %v", err)
	}
	if diskSHA != sha {
		t.Fatalf("inline sha mismatch: got %s want %s", sha, diskSHA)
	}

	extractParent := filepath.Join(tmp, "extracted")
	_ = os.MkdirAll(extractParent, 0o755)
	stageDir, stagedApp, err := extractMacOSAppFromZip(context.Background(), zipPath, extractParent)
	if err != nil {
		t.Fatalf("extractMacOSAppFromZip: %v", err)
	}
	defer os.RemoveAll(stageDir)

	gotPayload, err := os.ReadFile(filepath.Join(stagedApp, "Contents", "Resources", "bin", "pebble"))
	if err != nil || string(gotPayload) != string(payload) {
		t.Fatalf("extracted binary mismatch: err=%v got=%q", err, string(gotPayload))
	}
	linkTarget, err := os.Readlink(filepath.Join(stagedApp, "Contents", "Resources", "bin", "bot-hub"))
	if err != nil || linkTarget != "pebble" {
		t.Fatalf("extracted symlink mismatch: err=%v target=%q", err, linkTarget)
	}
}

func TestVerifyPebbleBinaryFastFallbackOnScript(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test")
	}
	tmp := t.TempDir()
	script := filepath.Join(tmp, "pebble")
	body := "#!/bin/sh\necho '{\"version\":\"1.2.3\",\"commit\":\"abc123\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	if _, handled, err := verifyPebbleBinaryFast(script, "1.2.3"); handled || err != nil {
		t.Fatalf("expected shell script to fall back, got handled=%v err=%v", handled, err)
	}
	ver, err := verifyPebbleBinary(context.Background(), script, "1.2.3")
	if err != nil || ver != "1.2.3" {
		t.Fatalf("verifyPebbleBinary fallback failed: ver=%q err=%v", ver, err)
	}
}
