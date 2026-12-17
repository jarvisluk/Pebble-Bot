package syncer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/state"
)

func TestApplyRemoteFileEntriesBatchSemantics(t *testing.T) {
	root := t.TempDir()
	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	d1 := []byte("hello batch 1\n")
	h1 := sha256.Sum256(d1)
	d2 := []byte("hello batch 2\n")
	h2 := sha256.Sum256(d2)

	items := []RemoteFileApplyItem{
		{
			Entry: FileEntry{
				Path:        "workspaces/bot-a/a.md",
				Size:        int64(len(d1)),
				ModTimeUnix: now.Unix(),
				SHA256:      hex.EncodeToString(h1[:]),
				VC:          VectorClock{"peer-a": 1},
				UpdatedBy:   "peer-a",
				UpdatedAt:   nowStr,
			},
			Data: d1,
		},
		{
			Entry: FileEntry{
				Path:        "workspaces/bot-a/b.md",
				Size:        int64(len(d2)),
				ModTimeUnix: now.Unix(),
				SHA256:      hex.EncodeToString(h2[:]),
				VC:          VectorClock{"peer-a": 1},
				UpdatedBy:   "peer-a",
				UpdatedAt:   nowStr,
			},
			Data: d2,
		},
	}
	synced, conflicts, err := ApplyRemoteFileEntriesBatch(root, "local-host", store, items)
	if err != nil || synced != 2 || len(conflicts) != 0 {
		t.Fatalf("ApplyRemoteFileEntriesBatch = (%d, %v, %v), want (2, nil, nil)", synced, conflicts, err)
	}
	got1, err := os.ReadFile(filepath.Join(root, "workspaces/bot-a/a.md"))
	if err != nil || !bytes.Equal(got1, d1) {
		t.Fatalf("read a.md = (%q, %v)", got1, err)
	}
	rec, ok, err := store.GetSyncFile("workspaces/bot-a/b.md")
	if err != nil || !ok || rec.SHA256 != hex.EncodeToString(h2[:]) {
		t.Fatalf("GetSyncFile(b.md) = (%+v, %v, %v)", rec, ok, err)
	}

	// Re-applying identical VC must be a no-op (synced == 0).
	synced2, conflicts2, err := ApplyRemoteFileEntriesBatch(root, "local-host", store, items)
	if err != nil || synced2 != 0 || len(conflicts2) != 0 {
		t.Fatalf("re-apply = (%d, %v, %v), want (0, nil, nil)", synced2, conflicts2, err)
	}
}

func BenchmarkMaybeGzipBytes_4KB(b *testing.B) {
	payload := []byte(strings.Repeat(`{"path":"notes/file.md","sha256":"abcdef0123456789","size":1024},`, 64))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, ok := maybeGzipBytes(payload)
		if !ok || len(out) == 0 {
			b.Fatal("expected gzip compression")
		}
	}
}

func BenchmarkApplyRemoteFileEntries_50(b *testing.B) {
	const numFiles = 50
	entries := make([]FileEntry, numFiles)
	datas := make([][]byte, numFiles)
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	for i := 0; i < numFiles; i++ {
		data := bytes.Repeat([]byte(fmt.Sprintf("file-content-%03d\n", i)), 64)
		sum := sha256.Sum256(data)
		datas[i] = data
		entries[i] = FileEntry{
			Path:        fmt.Sprintf("workspaces/bot-a/bench-%03d.md", i),
			Size:        int64(len(data)),
			ModTimeUnix: now.Unix(),
			SHA256:      hex.EncodeToString(sum[:]),
			VC:          VectorClock{"peer-a": 1},
			UpdatedBy:   "peer-a",
			UpdatedAt:   nowStr,
		}
	}

	b.Run("PerFile", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			root := b.TempDir()
			store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			for j := 0; j < numFiles; j++ {
				data := datas[j]
				applied, _, err := ApplyRemoteFileEntry(root, "local-host", store, entries[j], func() ([]byte, error) { return data, nil })
				if err != nil || !applied {
					b.Fatalf("apply %d: applied=%v err=%v", j, applied, err)
				}
			}
			b.StopTimer()
			_ = store.Close()
		}
	})

	b.Run("Batch", func(b *testing.B) {
		items := make([]RemoteFileApplyItem, numFiles)
		for j := 0; j < numFiles; j++ {
			items[j] = RemoteFileApplyItem{Entry: entries[j], Data: datas[j]}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			root := b.TempDir()
			store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
			if err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			synced, _, err := ApplyRemoteFileEntriesBatch(root, "local-host", store, items)
			b.StopTimer()
			_ = store.Close()
			if err != nil || synced != numFiles {
				b.Fatalf("batch apply: synced=%d err=%v", synced, err)
			}
		}
	})
}
