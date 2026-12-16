package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPrepareSelfBundleMacOSAppPersistedSidecarReuseAndInvalidation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS ditto app bundle packaging test only runs on darwin")
	}
	t.Parallel()

	dir := t.TempDir()
	appPath := filepath.Join(dir, "Pebble.app")
	binPath := filepath.Join(appPath, "Contents", "Resources", "bin", "pebble")
	tbMust(t, os.MkdirAll(filepath.Dir(binPath), 0o755))
	writeFakePebbleBinary(t, binPath, "0.9.0", "abc1234")
	tbMust(t, os.WriteFile(filepath.Join(appPath, "Contents", "Info.plist"), []byte("<plist/>"), 0o644))

	stateDir := filepath.Join(dir, "state")
	opts := Options{StateDir: stateDir, CurrentVersion: "0.9.0", InstallTargetPath: appPath}

	mgr1 := NewManager(opts)
	b1, err := mgr1.PrepareSelfBundle(context.Background(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
	tbFailIf(t, err != nil, "mgr1 PrepareSelfBundle: %v", err)
	tbFailIf(t, b1.Meta.Kind != InstallKindMacOSApp || b1.Meta.Format != BundleFormatZip, "unexpected meta: %+v", b1.Meta)
	tbFailIf(t, len(b1.Meta.SHA256) != 64 || b1.Meta.Size <= 0, "unexpected sha/size: %+v", b1.Meta)

	zipPath := filepath.Join(stateDir, "self-app.zip")
	metaPath := zipPath + ".meta.json"
	tbFailIf(t, b1.FilePath != zipPath, "expected zipPath %s, got %s", zipPath, b1.FilePath)
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("expected sidecar metadata at %s: %v", metaPath, err)
	}

	// Backdate self-app.zip so any re-packaging by ditto would change both inode and mtime.
	oldModTime := time.Now().Add(-15 * time.Minute).Truncate(time.Second)
	tbMust(t, os.Chtimes(zipPath, oldModTime, oldModTime))
	stBefore, err := os.Stat(zipPath)
	tbMust(t, err)

	// Fresh Manager instance should hydrate from self-app.zip.meta.json without re-running ditto.
	mgr2 := NewManager(opts)
	b2, err := mgr2.PrepareSelfBundle(context.Background(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
	tbFailIf(t, err != nil, "mgr2 PrepareSelfBundle: %v", err)
	tbFailIf(t, b2.Meta != b1.Meta, "hydrated meta mismatch: got %+v want %+v", b2.Meta, b1.Meta)
	stAfterReuse, err := os.Stat(zipPath)
	tbMust(t, err)
	if !os.SameFile(stBefore, stAfterReuse) || !stAfterReuse.ModTime().Equal(oldModTime) {
		t.Fatalf("expected self-app.zip to be reused without repackaging (sameFile=%v modBefore=%v modAfter=%v)", os.SameFile(stBefore, stAfterReuse), oldModTime, stAfterReuse.ModTime())
	}

	// Mutating zip size must invalidate sidecar and trigger a fresh ditto rebuild.
	f, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_APPEND, 0o600)
	tbMust(t, err)
	_, err = f.Write([]byte("extra"))
	tbMust(t, err)
	tbMust(t, f.Close())
	stTampered, err := os.Stat(zipPath)
	tbMust(t, err)
	tbFailIf(t, stTampered.Size() == b1.Meta.Size, "expected tampered zip size to differ")

	mgr3 := NewManager(opts)
	b3, err := mgr3.PrepareSelfBundle(context.Background(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
	tbFailIf(t, err != nil, "mgr3 PrepareSelfBundle after size change: %v", err)
	stAfterSizeRebuild, err := os.Stat(zipPath)
	tbMust(t, err)
	if os.SameFile(stTampered, stAfterSizeRebuild) {
		t.Fatalf("expected self-app.zip to be rebuilt after size mismatch")
	}
	tbFailIf(t, b3.Meta.Size != stAfterSizeRebuild.Size() || b3.Meta.Size == stTampered.Size(), "unexpected rebuilt size: %+v", b3.Meta)

	// Changing the app binary (fingerprint change) must invalidate sidecar and rebuild.
	writeFakePebbleBinary(t, binPath, "0.9.0", "def5678-longer-commit")
	mgr4 := NewManager(opts)
	b4, err := mgr4.PrepareSelfBundle(context.Background(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
	tbFailIf(t, err != nil, "mgr4 PrepareSelfBundle after fingerprint change: %v", err)
	stAfterFPRebuild, err := os.Stat(zipPath)
	tbMust(t, err)
	if os.SameFile(stAfterSizeRebuild, stAfterFPRebuild) {
		t.Fatalf("expected self-app.zip to be rebuilt after fingerprint change")
	}
	tbFailIf(t, b4.Meta.SHA256 == b3.Meta.SHA256, "expected new zip SHA256 after app binary changed")

	// Corrupt sidecar JSON must be ignored and replaced cleanly.
	tbMust(t, os.WriteFile(metaPath, []byte("{corrupt"), 0o600))
	mgr5 := NewManager(opts)
	b5, err := mgr5.PrepareSelfBundle(context.Background(), "darwin", runtime.GOARCH, InstallKindMacOSApp)
	tbFailIf(t, err != nil, "mgr5 PrepareSelfBundle after corrupt sidecar: %v", err)
	rawMeta, err := os.ReadFile(metaPath)
	tbMust(t, err)
	var doc persistedSelfBundleMeta
	tbMust(t, json.Unmarshal(rawMeta, &doc))
	tbFailIf(t, doc.Meta.SHA256 != b5.Meta.SHA256 || doc.Meta.Size != b5.Meta.Size, "sidecar not rewritten cleanly: %+v vs %+v", doc.Meta, b5.Meta)
}

func TestPrepareSelfBundleBinaryPersistedSidecarReuseAndInvalidation(t *testing.T) {
	tbIf(runtime.GOOS == "windows", func() { t.Skip("unix-only self-update test") })
	t.Parallel()

	dir := t.TempDir()
	binPath := filepath.Join(dir, "pebble")
	writeFakePebbleBinary(t, binPath, "0.9.0", "abc1234")
	stateDir := filepath.Join(dir, "state")
	opts := Options{StateDir: stateDir, CurrentVersion: "0.9.0", InstallTargetPath: binPath}

	mgr1 := NewManager(opts)
	b1, err := mgr1.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	tbFailIf(t, err != nil, "mgr1 PrepareSelfBundle binary: %v", err)

	metaPath := filepath.Join(stateDir, "self-bin.meta.json")
	raw, err := os.ReadFile(metaPath)
	tbMust(t, err)
	var doc persistedSelfBundleMeta
	tbMust(t, json.Unmarshal(raw, &doc))
	tbFailIf(t, doc.Meta.SHA256 != b1.Meta.SHA256, "persisted binary sha mismatch")

	// Replace persisted SHA with a valid sentinel hex to prove fresh Manager hydrates from sidecar instead of re-hashing.
	sentinelSHA := strings.Repeat("a", 64)
	doc.Meta.SHA256 = sentinelSHA
	updated, err := json.Marshal(doc)
	tbMust(t, err)
	tbMust(t, os.WriteFile(metaPath, updated, 0o600))

	mgr2 := NewManager(opts)
	b2, err := mgr2.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	tbFailIf(t, err != nil, "mgr2 PrepareSelfBundle binary: %v", err)
	tbFailIf(t, b2.Meta.SHA256 != sentinelSHA, "expected fresh Manager to hydrate binary meta from sidecar, got %s", b2.Meta.SHA256)

	// Changing binary content must invalidate sidecar and recompute real SHA256.
	writeFakePebbleBinary(t, binPath, "0.9.0", "new-commit-9999")
	binBytes, err := os.ReadFile(binPath)
	tbMust(t, err)
	wantSum := sha256.Sum256(binBytes)
	wantHex := hex.EncodeToString(wantSum[:])

	mgr3 := NewManager(opts)
	b3, err := mgr3.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
	tbFailIf(t, err != nil, "mgr3 PrepareSelfBundle binary after change: %v", err)
	tbFailIf(t, b3.Meta.SHA256 != wantHex, "expected recomputed SHA256 %s, got %s", wantHex, b3.Meta.SHA256)
}
