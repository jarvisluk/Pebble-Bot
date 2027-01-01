package syncer

import (
	"bot-hub/internal/state"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadLocalFileBounded(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Normal file read
	small := filepath.Join(dir, "small.txt")
	want := []byte("hello bounded world")
	if err := os.WriteFile(small, want, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := readLocalFileBounded(small, int64(len(want)))
	if err != nil {
		t.Fatalf("readLocalFileBounded exact limit: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Oversized file protection
	if _, err := readLocalFileBounded(small, int64(len(want)-1)); !errors.Is(err, ErrLocalFileExceedsMaxSyncSize) {
		t.Fatalf("expected ErrLocalFileExceedsMaxSyncSize, got %v", err)
	}

	// ENOENT error semantics preserved
	if _, err := readLocalFileBounded(filepath.Join(dir, "missing.txt"), MaxSyncFileSize); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestApplyRemoteFileEntryAgentsMDConflictReusesSingleRead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const rel = "workspaces/echo/AGENTS.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	localContent := []byte("# Custom Local AGENTS\n" + strings.Repeat("local-line\n", 1024))
	remoteContent := []byte("# Custom Remote AGENTS\n" + strings.Repeat("remote-line\n", 1024))
	now := time.Now().UTC()
	if err := os.WriteFile(abs, localContent, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	localVC := VectorClock{"host-a": 1}
	if err := st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    sha256HexBytes(localContent),
		Size:      int64(len(localContent)),
		MTimeUnix: now.Add(-10 * time.Second).Unix(),
		VCJSON:    localVC.MarshalJSONString(),
		UpdatedBy: "host-a",
		UpdatedAt: now.Add(-10 * time.Second).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertSyncFile: %v", err)
	}

	remote := FileEntry{
		Path:        rel,
		Size:        int64(len(remoteContent)),
		ModTimeUnix: now.Unix(),
		SHA256:      sha256HexBytes(remoteContent),
		VC:          VectorClock{"host-b": 2},
		UpdatedBy:   "host-b",
		UpdatedAt:   now.Format(time.RFC3339),
	}
	applied, conflictPath, err := ApplyRemoteFileEntry(root, "host-a", st, remote, func() ([]byte, error) {
		return remoteContent, nil
	})
	if err != nil {
		t.Fatalf("ApplyRemoteFileEntry: %v", err)
	}
	if !applied {
		t.Fatalf("expected applied=true when remote wins conflict")
	}
	if conflictPath == "" {
		t.Fatalf("expected non-empty conflictPath")
	}
	gotLocal, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("ReadFile local: %v", err)
	}
	if !bytes.Equal(gotLocal, remoteContent) {
		t.Fatalf("local file was not updated to remote content")
	}
	gotConflict, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(conflictPath)))
	if err != nil {
		t.Fatalf("ReadFile conflict: %v", err)
	}
	if !bytes.Equal(gotConflict, localContent) {
		t.Fatalf("conflict copy does not match original local content")
	}
}

func TestApplyRemoteFileEntryDailyLogMergeEquivalent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const rel = "workspaces/echo/memory/daily/2027-01-02.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	localContent := []byte("# 2027-01-02\n\n- local entry A\n")
	remoteContent := []byte("# 2027-01-02\n\n- remote entry B\n")
	now := time.Now().UTC()
	if err := os.WriteFile(abs, localContent, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	localVC := VectorClock{"host-a": 1}
	if err := st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    sha256HexBytes(localContent),
		Size:      int64(len(localContent)),
		MTimeUnix: now.Add(-10 * time.Second).Unix(),
		VCJSON:    localVC.MarshalJSONString(),
		UpdatedBy: "host-a",
		UpdatedAt: now.Add(-10 * time.Second).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertSyncFile: %v", err)
	}

	remote := FileEntry{
		Path:        rel,
		Size:        int64(len(remoteContent)),
		ModTimeUnix: now.Unix(),
		SHA256:      sha256HexBytes(remoteContent),
		VC:          VectorClock{"host-b": 1},
		UpdatedBy:   "host-b",
		UpdatedAt:   now.Format(time.RFC3339),
	}
	applied, conflictPath, err := ApplyRemoteFileEntry(root, "host-a", st, remote, func() ([]byte, error) {
		return remoteContent, nil
	})
	if err != nil {
		t.Fatalf("ApplyRemoteFileEntry: %v", err)
	}
	if !applied {
		t.Fatalf("expected applied=true for merged daily log")
	}
	if conflictPath != "" {
		t.Fatalf("expected empty conflictPath for daily log merge, got %q", conflictPath)
	}
	gotMerged, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("ReadFile merged: %v", err)
	}
	mergedStr := string(gotMerged)
	if !strings.Contains(mergedStr, "local entry A") || !strings.Contains(mergedStr, "remote entry B") {
		t.Fatalf("merged daily log missing entries: %q", mergedStr)
	}
}

func TestApplyRemoteFileEntryConflictLocalWins(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const rel = "workspaces/echo/notes.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	localContent := []byte("local winner content\n")
	remoteContent := []byte("remote loser content\n")
	now := time.Now().UTC()
	if err := os.WriteFile(abs, localContent, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	localVC := VectorClock{"host-a": 3}
	if err := st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    sha256HexBytes(localContent),
		Size:      int64(len(localContent)),
		MTimeUnix: now.Unix(),
		VCJSON:    localVC.MarshalJSONString(),
		UpdatedBy: "host-a",
		UpdatedAt: now.Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertSyncFile: %v", err)
	}

	remote := FileEntry{
		Path:        rel,
		Size:        int64(len(remoteContent)),
		ModTimeUnix: now.Add(-10 * time.Second).Unix(),
		SHA256:      sha256HexBytes(remoteContent),
		VC:          VectorClock{"host-b": 1},
		UpdatedBy:   "host-b",
		UpdatedAt:   now.Add(-10 * time.Second).Format(time.RFC3339),
	}
	applied, conflictPath, err := ApplyRemoteFileEntry(root, "host-a", st, remote, func() ([]byte, error) {
		return remoteContent, nil
	})
	if err != nil {
		t.Fatalf("ApplyRemoteFileEntry: %v", err)
	}
	if applied {
		t.Fatalf("expected applied=false when local wins conflict")
	}
	if conflictPath == "" {
		t.Fatalf("expected non-empty conflictPath")
	}
	gotLocal, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("ReadFile local: %v", err)
	}
	if !bytes.Equal(gotLocal, localContent) {
		t.Fatalf("local file should stay unchanged when local wins")
	}
	gotConflict, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(conflictPath)))
	if err != nil {
		t.Fatalf("ReadFile conflict: %v", err)
	}
	if !bytes.Equal(gotConflict, remoteContent) {
		t.Fatalf("conflict copy does not match remote loser content")
	}
}

func BenchmarkApplyRemoteFileEntry_AgentsMDConflict_128KB(b *testing.B) {
	root := b.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	const rel = "workspaces/echo/AGENTS.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		b.Fatalf("MkdirAll: %v", err)
	}
	localContent := []byte("# Custom Local AGENTS\n" + strings.Repeat("a", 128*1024))
	remoteContent := []byte("# Custom Remote AGENTS\n" + strings.Repeat("b", 128*1024))
	localSHA := sha256HexBytes(localContent)
	remoteSHA := sha256HexBytes(remoteContent)
	baseTime := time.Now().UTC().Add(-10 * time.Second).Unix()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := os.WriteFile(abs, localContent, 0o644); err != nil {
			b.Fatalf("WriteFile: %v", err)
		}
		_ = os.Chtimes(abs, time.Unix(baseTime, 0), time.Unix(baseTime, 0))
		if err := st.UpsertSyncFile(state.SyncFileRecord{
			Path:      rel,
			SHA256:    localSHA,
			Size:      int64(len(localContent)),
			MTimeUnix: baseTime,
			VCJSON:    `{"host-a":1}`,
			UpdatedBy: "host-a",
			UpdatedAt: time.Unix(baseTime, 0).Format(time.RFC3339),
		}); err != nil {
			b.Fatalf("UpsertSyncFile: %v", err)
		}
		remote := FileEntry{
			Path:        rel,
			Size:        int64(len(remoteContent)),
			ModTimeUnix: baseTime + 10,
			SHA256:      remoteSHA,
			VC:          VectorClock{"host-b": 2},
			UpdatedBy:   "host-b",
			UpdatedAt:   time.Unix(baseTime+10, 0).Format(time.RFC3339),
		}
		b.StartTimer()
		if _, _, err := applyRemoteFileEntryWithBatch(root, "host-a", st, nil, remote, func() ([]byte, error) {
			return remoteContent, nil
		}, remoteSHA); err != nil {
			b.Fatalf("applyRemoteFileEntryWithBatch: %v", err)
		}
	}
}
