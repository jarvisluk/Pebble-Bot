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
	st := tbVal(state.NewStore(filepath.Join(root, "state", "hub.db")))(t)
	defer st.Close()
	rel := "workspaces/alpha/notes.md"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	tbMust(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	tbMust(t, os.WriteFile(abs, []byte("hello world"), 0o644))
	fi, m1 := tbVal(os.Stat(abs))(t), tbVal(BuildManifestWithStore(root, "host-a", st, false))(t)
	tbLazyF(t, len(m1.Files) != 1 || m1.Files[0].SHA256 == "", "unexpected manifest1: %+v", func() []any { return []any{m1.Files} })
	origSHA, sentinelSHA := m1.Files[0].SHA256, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tbMust(t, st.UpsertSyncFile(state.SyncFileRecord{Path: rel, SHA256: sentinelSHA, Size: fi.Size(), MTimeUnix: fi.ModTime().Unix(), Deleted: false, VCJSON: `{"host-a":1}`, UpdatedBy: "host-a", UpdatedAt: time.Now().UTC().Format(time.RFC3339)}))
	if m2 := tbVal(BuildManifestWithStore(root, "host-a", st, false))(t); len(m2.Files) != 1 || m2.Files[0].SHA256 != sentinelSHA {
		t.Fatalf("expected cached SHA256 reuse when size+mtime match, got %+v", m2.Files)
	}
	tbMust(t, os.WriteFile(abs, []byte("hello world updated!"), 0o644))
	if m3 := tbVal(BuildManifestWithStore(root, "host-a", st, false))(t); len(m3.Files) != 1 || m3.Files[0].SHA256 == sentinelSHA || m3.Files[0].SHA256 == origSHA {
		t.Fatalf("expected recomputed SHA256 after content change, got %+v", m3.Files)
	}
}
