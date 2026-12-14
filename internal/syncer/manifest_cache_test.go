package syncer

import (
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildManifestWithStoreReusesCachedSHA256(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rel := "workspaces/alpha/notes.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}

	m1, err := BuildManifestWithStore(root, "host-a", st, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m1.Files) != 1 || m1.Files[0].SHA256 == "" {
		t.Fatalf("unexpected manifest1: %+v", m1.Files)
	}
	origSHA := m1.Files[0].SHA256

	sentinelSHA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := st.UpsertSyncFile(state.SyncFileRecord{
		Path:      rel,
		SHA256:    sentinelSHA,
		Size:      fi.Size(),
		MTimeUnix: fi.ModTime().Unix(),
		Deleted:   false,
		VCJSON:    `{"host-a":1}`,
		UpdatedBy: "host-a",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	m2, err := BuildManifestWithStore(root, "host-a", st, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.Files) != 1 || m2.Files[0].SHA256 != sentinelSHA {
		t.Fatalf("expected cached SHA256 reuse when size+mtime match, got %+v", m2.Files)
	}

	if err := os.WriteFile(abs, []byte("hello world updated!"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3, err := BuildManifestWithStore(root, "host-a", st, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m3.Files) != 1 || m3.Files[0].SHA256 == sentinelSHA || m3.Files[0].SHA256 == origSHA {
		t.Fatalf("expected recomputed SHA256 after content change, got %+v", m3.Files)
	}
}
