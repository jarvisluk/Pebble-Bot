package update

import (
	"archive/zip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildStubGoBinary(t *testing.T, mainRelPkg, goos, goarch, version, commit, outPath string) {
	t.Helper()
	modRoot := t.TempDir()
	tbMust(t, os.WriteFile(filepath.Join(modRoot, "go.mod"), []byte("module bot-hub\n\ngo 1.22\n"), 0o644))

	protoDir := filepath.Join(modRoot, "internal", "protocol")
	tbMust(t, os.MkdirAll(protoDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(protoDir, "protocol.go"), []byte(
		"package protocol\n\nvar EmbeddedVersionStamp = \"\"\n",
	), 0o644))

	mainDir := filepath.Join(modRoot, filepath.FromSlash(mainRelPkg))
	tbMust(t, os.MkdirAll(mainDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(mainDir, "main.go"), []byte(
		"package main\n\nimport (\n\t\"bot-hub/internal/protocol\"\n\t\"os\"\n)\n\nfunc main() {\n\tif os.Getenv(\"PEBBLE_PRINT_STAMP\") == \"1\" {\n\t\t_, _ = os.Stdout.WriteString(protocol.EmbeddedVersionStamp + \"\\n\")\n\t}\n}\n",
	), 0o644))

	stamp := "PEBBLE_META_V1:" + version + ":" + commit + ":END"
	ldflags := "-s -w -X bot-hub/internal/protocol.EmbeddedVersionStamp=" + stamp
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags="+ldflags, "-o", outPath, "./"+mainRelPkg)
	cmd.Dir = modRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	out, err := cmd.CombinedOutput()
	tbFailIf(t, err != nil, "go build stub %s (%s/%s): %v\n%s", mainRelPkg, goos, goarch, err, string(out))
}

func buildZipArchive(t *testing.T, destZip string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(destZip)
	tbMust(t, err)
	zw := zip.NewWriter(f)
	for name, data := range files {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(0o755)
		w, err := zw.CreateHeader(hdr)
		tbMust(t, err)
		_, err = w.Write(data)
		tbMust(t, err)
	}
	tbMust(t, zw.Close())
	tbMust(t, f.Close())
}

func TestDetectInstallTargetDesktopBinary(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// Cross-compiled Windows Pebble Desktop (bot-hub/cmd/bot-hub-desktop) without any marker files.
	winDesktopDir := filepath.Join(tmp, "Pebble_0.15.0_windows_desktop_amd64")
	tbMust(t, os.MkdirAll(winDesktopDir, 0o755))
	winDesktopExe := filepath.Join(winDesktopDir, "Pebble.exe")
	buildStubGoBinary(t, "cmd/bot-hub-desktop", "windows", "amd64", "0.15.0", "abc1234", winDesktopExe)

	gotWinDesktop := detectInstallTargetFor(winDesktopExe, "windows")
	tbFailIf(t, !gotWinDesktop.Supported || gotWinDesktop.Kind != InstallKindWindowsApp || !samePathOrFile(gotWinDesktop.Path, winDesktopDir),
		"expected Windows Pebble.exe (bot-hub-desktop) -> supported windows_app at %s, got %+v", winDesktopDir, gotWinDesktop)

	// Passing the directory containing Windows Pebble.exe (no markers) also resolves as windows_app.
	gotWinDesktopDir := detectInstallTargetFor(winDesktopDir, "windows")
	tbFailIf(t, !gotWinDesktopDir.Supported || gotWinDesktopDir.Kind != InstallKindWindowsApp || !samePathOrFile(gotWinDesktopDir.Path, winDesktopDir),
		"expected Windows desktop dir -> supported windows_app at %s, got %+v", winDesktopDir, gotWinDesktopDir)

	// Windows CLI binary (bot-hub/cmd/pebble) without markers must still resolve as InstallKindBinary.
	winCLIDir := filepath.Join(tmp, "pebble-cli-win")
	tbMust(t, os.MkdirAll(winCLIDir, 0o755))
	winCLIExe := filepath.Join(winCLIDir, "pebble.exe")
	buildStubGoBinary(t, "cmd/pebble", "windows", "amd64", "0.15.0", "abc1234", winCLIExe)

	gotWinCLI := detectInstallTargetFor(winCLIExe, "windows")
	tbFailIf(t, !gotWinCLI.Supported || gotWinCLI.Kind != InstallKindBinary || !samePathOrFile(gotWinCLI.Path, winCLIExe),
		"expected Windows pebble.exe (cmd/pebble) -> supported binary at %s, got %+v", winCLIExe, gotWinCLI)

	// Linux bot-hub-desktop must be explicitly rejected as unsupported_platform so CLI tar.gz never overwrites GUI.
	linuxDesktopDir := filepath.Join(tmp, "linux-desktop")
	tbMust(t, os.MkdirAll(linuxDesktopDir, 0o755))
	linuxDesktopBin := filepath.Join(linuxDesktopDir, "bot-hub-desktop")
	buildStubGoBinary(t, "cmd/bot-hub-desktop", "linux", "amd64", "0.15.0", "abc1234", linuxDesktopBin)

	gotLinuxDesktop := detectInstallTargetFor(linuxDesktopBin, "linux")
	tbFailIf(t, gotLinuxDesktop.Supported || gotLinuxDesktop.Reason != ReasonUnsupportedPlatform,
		"expected Linux bot-hub-desktop -> unsupported_platform, got %+v", gotLinuxDesktop)

	// Standalone macOS bot-hub-desktop outside .app bundle must also be rejected as unsupported_platform.
	gotDarwinDesktop := detectInstallTargetFor(linuxDesktopBin, "darwin")
	tbFailIf(t, gotDarwinDesktop.Supported || gotDarwinDesktop.Reason != ReasonUnsupportedPlatform,
		"expected standalone darwin bot-hub-desktop -> unsupported_platform, got %+v", gotDarwinDesktop)

	// Linux CLI binary (bot-hub/cmd/pebble) must remain supported InstallKindBinary.
	linuxCLIBin := filepath.Join(tmp, "pebble")
	buildStubGoBinary(t, "cmd/pebble", "linux", "amd64", "0.15.0", "abc1234", linuxCLIBin)

	gotLinuxCLI := detectInstallTargetFor(linuxCLIBin, "linux")
	tbFailIf(t, !gotLinuxCLI.Supported || gotLinuxCLI.Kind != InstallKindBinary || !samePathOrFile(gotLinuxCLI.Path, linuxCLIBin),
		"expected Linux pebble (cmd/pebble) -> supported binary at %s, got %+v", linuxCLIBin, gotLinuxCLI)
}

func TestSelectAssetForTargetWindowsDesktopNeverSelectsCLI(t *testing.T) {
	t.Parallel()
	cliOnlySums := map[string]string{
		"pebble_0.15.0_windows_amd64.zip": strings.Repeat("a", 64),
		"pebble_0.15.0_windows_arm64.zip": strings.Repeat("b", 64),
	}
	if name, _, ok := SelectAssetForTarget(cliOnlySums, "0.15.0", InstallKindWindowsApp, "windows", "amd64"); ok {
		t.Fatalf("InstallKindWindowsApp must never select CLI zip, got %q", name)
	}
	if name, _, ok := SelectAssetForTarget(cliOnlySums, "0.15.0", InstallKindWindowsApp, "windows", "arm64"); ok {
		t.Fatalf("InstallKindWindowsApp arm64 must never select CLI zip, got %q", name)
	}

	bothSums := map[string]string{
		"pebble_0.15.0_windows_amd64.zip":         strings.Repeat("a", 64),
		"Pebble_0.15.0_windows_desktop_amd64.zip": strings.Repeat("c", 64),
		"pebble_0.15.0_windows_arm64.zip":         strings.Repeat("b", 64),
		"Pebble_0.15.0_windows_desktop_arm64.zip": strings.Repeat("d", 64),
	}
	name, sha, ok := SelectAssetForTarget(bothSums, "v0.15.0", InstallKindWindowsApp, "windows", "amd64")
	tbFailIf(t, !ok || name != "Pebble_0.15.0_windows_desktop_amd64.zip" || sha != strings.Repeat("c", 64),
		"expected windows desktop amd64 zip, got name=%q sha=%q ok=%v", name, sha, ok)

	nameArm, shaArm, ok := SelectAssetForTarget(bothSums, "0.15.0", InstallKindWindowsApp, "windows", "arm64")
	tbFailIf(t, !ok || nameArm != "Pebble_0.15.0_windows_desktop_arm64.zip" || shaArm != strings.Repeat("d", 64),
		"expected windows desktop arm64 zip, got name=%q sha=%q ok=%v", nameArm, shaArm, ok)
}

func TestFindWindowsAppBinary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		rel  string
	}{
		{"capital Pebble.exe", "Pebble.exe"},
		{"lowercase pebble.exe", "pebble.exe"},
		{"bin/Pebble.exe", filepath.Join("bin", "Pebble.exe")},
		{"bin/pebble.exe", filepath.Join("bin", "pebble.exe")},
		{"pebble", "pebble"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		full := filepath.Join(dir, tc.rel)
		tbMust(t, os.MkdirAll(filepath.Dir(full), 0o755))
		tbMust(t, os.WriteFile(full, []byte("stub"), 0o755))
		got := findWindowsAppBinary(dir)
		tbFailIf(t, got == "" || !samePathOrFile(got, full), "%s: findWindowsAppBinary = %q, want %q", tc.name, got, full)
	}

	emptyDir := t.TempDir()
	tbMust(t, os.MkdirAll(filepath.Join(emptyDir, "Pebble.exe"), 0o755)) // directory, not regular file
	tbFailIf(t, findWindowsAppBinary(emptyDir) != "", "expected empty string when Pebble.exe is a directory")
}

func TestVerifyPebbleBinaryFastDesktop(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	desktopBin := filepath.Join(tmp, "Pebble.exe")
	buildStubGoBinary(t, "cmd/bot-hub-desktop", runtime.GOOS, runtime.GOARCH, "0.15.0", "deadbee", desktopBin)

	ver, handled, err := verifyPebbleBinaryFast(desktopBin, "0.15.0")
	tbFailIf(t, !handled || err != nil || ver != "0.15.0",
		"expected fast verify pass for bot-hub-desktop: ver=%q handled=%v err=%v", ver, handled, err)

	verWithCommit, handled, err := verifyPebbleBinaryFast(desktopBin, "")
	tbFailIf(t, !handled || err != nil || verWithCommit != "0.15.0+deadbee",
		"expected version+commit from fast verify: ver=%q handled=%v err=%v", verWithCommit, handled, err)

	_, handled, err = verifyPebbleBinaryFast(desktopBin, "0.16.0")
	tbFailIf(t, !handled || err == nil || ErrorCodeOf(err) != ErrCodeVerifyFailed,
		"expected version mismatch verify_failed: handled=%v err=%v", handled, err)

	// Unrelated main package path must NOT be accepted by fast verify.
	otherBin := filepath.Join(tmp, "other-tool")
	buildStubGoBinary(t, "cmd/other", runtime.GOOS, runtime.GOARCH, "0.15.0", "deadbee", otherBin)
	_, handled, err = verifyPebbleBinaryFast(otherBin, "0.15.0")
	tbFailIf(t, handled || err != nil, "expected unrelated main package to not be handled by fast verify, got handled=%v err=%v", handled, err)
}

func TestStageAndVerifyWindowsAppArtifacts(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// Build a host-runnable stamped bot-hub-desktop stub so verifyPebbleBinaryFast succeeds in-process.
	srcDir := filepath.Join(tmp, "staged-src")
	tbMust(t, os.MkdirAll(srcDir, 0o755))
	srcExe := filepath.Join(srcDir, "Pebble.exe")
	buildStubGoBinary(t, "cmd/bot-hub-desktop", runtime.GOOS, runtime.GOARCH, "0.15.1", "cafe123", srcExe)
	exeBytes, err := os.ReadFile(srcExe)
	tbMust(t, err)

	targetDir := filepath.Join(tmp, "install", "Pebble")
	tbMust(t, os.MkdirAll(targetDir, 0o755))
	target := InstallTarget{Supported: true, Kind: InstallKindWindowsApp, Path: targetDir}

	// 1. Local directory artifact.
	stageDir, stagedPath, ver, err := stageAndVerifyLocalArtifact(context.Background(), srcDir, target, true, codesignPolicy{})
	tbFailIf(t, err != nil || ver != "0.15.1+cafe123", "local dir stage failed: ver=%q err=%v", ver, err)
	tbFailIf(t, findWindowsAppBinary(stagedPath) == "", "staged dir missing Pebble.exe: %s", stagedPath)
	cleanupStagedArtifact(stageDir, stagedPath)

	// 2. Local zip artifact.
	goodZip := filepath.Join(tmp, "Pebble_0.15.1_windows_desktop_amd64.zip")
	buildZipArchive(t, goodZip, map[string][]byte{
		"Pebble_0.15.1_windows_desktop_amd64/Pebble.exe": exeBytes,
		"Pebble_0.15.1_windows_desktop_amd64/LICENSE":    []byte("MIT"),
	})
	stageDir, stagedPath, ver, err = stageAndVerifyLocalArtifact(context.Background(), goodZip, target, true, codesignPolicy{})
	tbFailIf(t, err != nil || ver != "0.15.1+cafe123", "local zip stage failed: ver=%q err=%v", ver, err)
	cleanupStagedArtifact(stageDir, stagedPath)

	// 3. Same path as target must be rejected.
	if _, _, _, err := stageAndVerifyLocalArtifact(context.Background(), targetDir, target, true, codesignPolicy{}); ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for same path, got %v", err)
	}

	// 4. Empty directory without Pebble.exe must be rejected.
	emptyDir := filepath.Join(tmp, "empty-src")
	tbMust(t, os.MkdirAll(emptyDir, 0o755))
	if _, _, _, err := stageAndVerifyLocalArtifact(context.Background(), emptyDir, target, true, codesignPolicy{}); ErrorCodeOf(err) != ErrCodeInvalidLocalArtifact {
		t.Fatalf("expected invalid_local_artifact for dir missing Pebble.exe, got %v", err)
	}

	// 5. Release archive and peer bundle verification with valid zip and zip missing Pebble.exe.
	stageDir, stagedPath, err = stageAndVerifyReleaseArchive(context.Background(), goodZip, target, "0.15.1", true, codesignPolicy{})
	tbFailIf(t, err != nil, "stageAndVerifyReleaseArchive valid zip failed: %v", err)
	cleanupStagedArtifact(stageDir, stagedPath)

	stageDir, stagedPath, err = stageAndVerifyPeerBundle(context.Background(), goodZip, BundleFormatZip, target, "0.15.1", true, codesignPolicy{}, false)
	tbFailIf(t, err != nil, "stageAndVerifyPeerBundle valid zip failed: %v", err)
	cleanupStagedArtifact(stageDir, stagedPath)

	badZip := filepath.Join(tmp, "Pebble_0.15.1_windows_desktop_empty.zip")
	buildZipArchive(t, badZip, map[string][]byte{
		"Pebble_0.15.1_windows_desktop_amd64/README.md": []byte("no exe here"),
	})
	if _, _, err := stageAndVerifyReleaseArchive(context.Background(), badZip, target, "0.15.1", true, codesignPolicy{}); ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for release zip missing Pebble.exe, got %v", err)
	}
	if _, _, err := stageAndVerifyPeerBundle(context.Background(), badZip, BundleFormatZip, target, "0.15.1", true, codesignPolicy{}, false); ErrorCodeOf(err) != ErrCodeVerifyFailed {
		t.Fatalf("expected verify_failed for peer zip missing Pebble.exe, got %v", err)
	}
}

func TestCanServeAndPrepareSelfBundleWindowsApp(t *testing.T) {
	t.Parallel()
	winTarget := InstallTarget{Supported: true, Kind: InstallKindWindowsApp, Path: `C:\Program Files\Pebble`}

	if kind, ok := CanServeSelfBundleFor(winTarget, "windows", "amd64", "windows", "amd64", ""); !ok || kind != InstallKindWindowsApp {
		t.Fatalf("expected windows_app to serve default kind for same OS/arch, got kind=%q ok=%v", kind, ok)
	}
	if kind, ok := CanServeSelfBundleFor(winTarget, "windows", "amd64", "windows", "amd64", InstallKindWindowsApp); !ok || kind != InstallKindWindowsApp {
		t.Fatalf("expected windows_app to serve windows_app for same OS/arch, got kind=%q ok=%v", kind, ok)
	}
	if kind, ok := CanServeSelfBundleFor(winTarget, "windows", "amd64", "windows", "amd64", InstallKindBinary); ok {
		t.Fatalf("windows_app must NOT serve InstallKindBinary (GUI exe would replace CLI), got kind=%q", kind)
	}
	if _, ok := CanServeSelfBundleFor(winTarget, "windows", "amd64", "windows", "arm64", InstallKindWindowsApp); ok {
		t.Fatalf("windows_app must NOT serve mismatched arch")
	}
	if _, ok := CanServeSelfBundleFor(winTarget, "windows", "amd64", "linux", "amd64", InstallKindWindowsApp); ok {
		t.Fatalf("windows_app must NOT serve mismatched OS")
	}

	// Test prepareSelfWindowsAppBundle end-to-end packaging & persisted cache reuse.
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "Pebble")
	tbMust(t, os.MkdirAll(appDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(appDir, "Pebble.exe"), []byte("fake-pebble-desktop-exe"), 0o755))
	tbMust(t, os.WriteFile(filepath.Join(appDir, "LICENSE"), []byte("MIT"), 0o644))

	stateDir := filepath.Join(tmp, "state")
	mgr := NewManager(Options{StateDir: stateDir, CurrentVersion: "0.15.0"})
	target := InstallTarget{Supported: true, Kind: InstallKindWindowsApp, Path: appDir}

	b1, err := mgr.prepareSelfWindowsAppBundle(context.Background(), target, "0.15.0", "abc1234")
	tbFailIf(t, err != nil, "prepareSelfWindowsAppBundle: %v", err)
	tbFailIf(t, b1.Meta.Kind != InstallKindWindowsApp || b1.Meta.Format != BundleFormatZip || len(b1.Meta.SHA256) != 64 || b1.Meta.Size <= 0,
		"unexpected windows self-bundle meta: %+v", b1.Meta)

	diskSHA, err := hashFileSHA256(b1.FilePath)
	tbMust(t, err)
	tbFailIf(t, diskSHA != b1.Meta.SHA256, "zip sha mismatch: got %s want %s", diskSHA, b1.Meta.SHA256)

	// Fresh Manager should hydrate from self-win-app.zip.meta.json.
	mgr2 := NewManager(Options{StateDir: stateDir, CurrentVersion: "0.15.0"})
	b2, err := mgr2.prepareSelfWindowsAppBundle(context.Background(), target, "0.15.0", "abc1234")
	tbFailIf(t, err != nil || b2.Meta != b1.Meta, "hydrated windows self-bundle mismatch: err=%v b2=%+v want=%+v", err, b2.Meta, b1.Meta)
}
