package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBuildManifestWithStoreNoTombstoneForOversizedOrSymlinkFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	botDir := filepath.Join(root, "workspaces", "bot1")
	tbMust(t, os.MkdirAll(botDir, 0o755))
	bigPath, delPath := filepath.Join(botDir, "big.bin"), filepath.Join(botDir, "removed.md")
	tbMust(t, os.WriteFile(bigPath, []byte("initial-small"), 0o644))
	tbMust(t, os.WriteFile(delPath, []byte("will-delete"), 0o644))
	m1, err := BuildManifestWithStore(root, "host-a", st, false)
	tbMust(t, err)
	tbLazyF(t, len(m1.Files) != 2, "expected 2 initial files, got %+v", func() []any { return []any{m1.Files} })
	tbMust(t, os.Truncate(bigPath, MaxSyncFileSize+1024))
	tbMust(t, os.Remove(delPath))
	m2, err := BuildManifestWithStore(root, "host-a", st, false)
	tbMust(t, err)
	var sawBig, sawRemovedDeleted bool
	for _, f := range m2.Files {
		switch f.Path {
		case "workspaces/bot1/big.bin":
			sawBig = true
			tbFailIf(t, f.Deleted, "oversized existing file must NEVER emit a delete tombstone: %+v", f)
		case "workspaces/bot1/removed.md":
			tbIf(f.Deleted, func() { sawRemovedDeleted = true })
		}
	}
	tbFailIf(t, sawBig, "oversized file should be skipped from manifest rather than tombstoned")
	tbLazyF(t, !sawRemovedDeleted, "truly deleted file must emit a delete tombstone, got %+v", func() []any { return []any{m2.Files} })
	rec, exists, err := st.GetSyncFile("workspaces/bot1/big.bin")
	tbFailIf(t, err != nil || !exists || rec.Deleted, "expected big.bin sync_files record to remain non-deleted, got rec=%+v exists=%v err=%v", rec, exists, err)
}
func TestCheckpointPullPropagatesNonConflictFailureAndHandlesEmptyRebaseCommit(t *testing.T) {
	t.Parallel()
	ctx, brokenDir := context.Background(), t.TempDir()
	_ = os.MkdirAll(filepath.Join(brokenDir, "workspaces", "_shared"), 0o755)
	_ = os.WriteFile(filepath.Join(brokenDir, "workspaces", "_shared", "USER.md"), []byte("hello"), 0o644)
	brokenCfg := &config.HubConfig{ProjectRoot: brokenDir, Sync: &config.SyncConfig{Git: &config.SyncGitConfig{Enabled: true, RepoURL: filepath.Join(t.TempDir(), "does-not-exist.git"), Branch: "main"}}}
	tbFailNowIf(t, tbDrop1(CheckpointPush(ctx, brokenCfg, "host1")) == nil, "expected CheckpointPush to fail against nonexistent remote")
	pullRes, err := CheckpointPull(ctx, brokenCfg)
	tbFailIf(t, err == nil, "expected CheckpointPull to propagate non-conflict git pull failure, got res=%+v nil err", pullRes)
	tbFailIf(t, pullRes.Pulled, "expected Pulled=false on non-conflict pull failure, got %+v", pullRes)
	bareDir := t.TempDir()
	if _, err := runGit(ctx, bareDir, "init", "--bare", "-b", "main"); err != nil {
		t.Skipf("git bare init failed: %v", err)
	}
	dir1 := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir1, "workspaces", "_shared"), 0o755)
	_ = os.WriteFile(filepath.Join(dir1, "workspaces", "_shared", "USER.md"), []byte("base\n"), 0o644)
	cfg1 := &config.HubConfig{ProjectRoot: dir1, Sync: &config.SyncConfig{Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}}
	tbMust(t, tbDrop1(CheckpointPush(ctx, cfg1, "host1")))
	dir2 := t.TempDir()
	cfg2 := &config.HubConfig{ProjectRoot: dir2, Sync: &config.SyncConfig{Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}}
	tbMust(t, tbDrop1(CheckpointPull(ctx, cfg2)))
	_ = os.WriteFile(filepath.Join(dir1, "workspaces", "_shared", "USER.md"), []byte("upstream-change\n"), 0o644)
	tbMust(t, tbDrop1(CheckpointPush(ctx, cfg1, "host1")))
	_ = os.WriteFile(filepath.Join(dir2, "workspaces", "_shared", "USER.md"), []byte("local-committed-change\n"), 0o644)
	tbMust(t, tbDrop1(runGit(ctx, dir2, "add", "workspaces/_shared/USER.md")))
	tbMust(t, tbDrop1(runGit(ctx, dir2, "commit", "-m", "chore(sync): local host2 committed edit")))
	if res2 := tbVal(CheckpointPull(ctx, cfg2))(t, "expected CheckpointPull to auto-resolve committed rebase conflict (including empty commit skip), got err=%v"); !res2.Pulled || isRebaseInProgress(dir2) {
		t.Fatalf("expected clean completed pull without stuck rebase, res=%+v inProgress=%v", res2, isRebaseInProgress(dir2))
	}
	tbMustf(t, tbDrop1(os.Stat(filepath.Join(dir2, "workspaces", "_shared", "USER.conflict-checkpoint.md"))), "expected USER.conflict-checkpoint.md conflict copy: %v")
}
func TestApplyRemoteFileEntryProtectsUnsavedEditsAndVerifiesSHAAndSize(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	tbMust(t, err)
	defer st.Close()
	rel := "workspaces/bot1/notes.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	v1 := []byte("v1-shared")
	v1Sum := sha256.Sum256(v1)
	v1Hex := hex.EncodeToString(v1Sum[:])
	applied, conflict, err := ApplyRemoteFileEntry(root, "host-a", st, FileEntry{Path: rel, Size: int64(len(v1)), ModTimeUnix: 1000, SHA256: v1Hex, VC: VectorClock{"peer-b": 1}, UpdatedBy: "peer-b", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}, func() ([]byte, error) { return v1, nil })
	tbFailIf(t, err != nil || !applied || conflict != "", "initial apply failed: applied=%v conflict=%q err=%v", applied, conflict, err)
	badData := []byte("corrupted-payload")
	_, _, err = ApplyRemoteFileEntry(root, "host-a", st, FileEntry{Path: rel, Size: int64(len(badData)), ModTimeUnix: 2000, SHA256: strings.Repeat("0", 64), VC: VectorClock{"peer-b": 2}, UpdatedBy: "peer-b"}, func() ([]byte, error) { return badData, nil })
	tbFailIf(t, err == nil || !strings.Contains(strings.ToLower(err.Error()), "sha256"), "expected sha256 mismatch error, got %v", err)
	if cur, _ := os.ReadFile(abs); string(cur) != "v1-shared" {
		t.Fatalf("sha256 mismatch modified file on disk: %q", string(cur))
	}
	tbMust(t, os.WriteFile(abs, []byte("unsaved-local-work"), 0o644))
	v2 := []byte("v2-from-peer-b")
	v2Sum := sha256.Sum256(v2)
	v2Hex := hex.EncodeToString(v2Sum[:])
	_, conflictPath := tbVal2(ApplyRemoteFileEntry(root, "host-a", st, FileEntry{Path: rel, Size: int64(len(v2)), ModTimeUnix: 3000, SHA256: v2Hex, VC: VectorClock{"peer-b": 2}, UpdatedBy: "peer-b", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}, func() ([]byte, error) { return v2, nil }))(t, "expected conflict resolution without error, got %v")
	tbFailIf(t, conflictPath == "", "expected conflict copy to preserve unsaved local edit, got empty conflictPath")
	mainContent, _ := os.ReadFile(abs)
	conflictContent, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(conflictPath)))
	combined := string(mainContent) + "|" + string(conflictContent)
	tbFailIf(t, !strings.Contains(combined, "unsaved-local-work") || !strings.Contains(combined, "v2-from-peer-b"), "expected both unsaved local work and remote v2 preserved, main=%q conflict=%q", string(mainContent), string(conflictContent))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1024*1024)
		for i := 0; i < 51; i++ {
			if _, werr := w.Write(chunk); werr != nil {
				return
			}
		}
	}))
	defer srv.Close()
	tbFailNowIf(t, tbDrop1(fetchPeerFile(context.Background(), srv.Client(), srv.URL, "", rel)) == nil, "expected fetchPeerFile to reject >MaxSyncFileSize payload")
}
func TestReadConflictDetailCJKPreviewAndSyncerConcurrency(t *testing.T) {
	t.Parallel()
	root, rel := t.TempDir(), "workspaces/bot1/cjk.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	cjk := strings.Repeat("中文测试内容", 500)
	tbMust(t, os.WriteFile(abs, []byte(cjk), 0o644))
	detail := ReadConflictDetail(root, state.SyncConflict{Path: rel}, true)
	tbLazyF(t, detail.LocalPreview == "" || !utf8.ValidString(detail.LocalPreview), "expected non-empty valid UTF-8 CJK preview, got len=%d valid=%v", func() []any { return []any{len(detail.LocalPreview), utf8.ValidString(detail.LocalPreview)} })
	tbLazyF(t, len(detail.LocalPreview) > maxConflictPreviewBytes, "preview exceeded max bytes: %d", func() []any { return []any{len(detail.LocalPreview)} })
	st := tbVal(state.NewStore(filepath.Join(root, "state", "sessions.json")))(t)
	defer st.Close()
	svc := New(&config.HubConfig{ProjectRoot: root})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tbIf(idx%2 == 0, func() { svc.SetStore(st) })
			_ = svc.HostID()
			_ = svc.Status()
		}(i)
	}
	wg.Wait()
}
