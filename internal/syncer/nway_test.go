package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testSyncNode struct {
	id, dir string
	cfg     *config.HubConfig
	st      *state.Store
	svc     *Syncer
	srv     *httptest.Server
	reqs    int
}

func newTestSyncNode(t *testing.T, id string) *testSyncNode {
	t.Helper()
	dir := t.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state", "sessions.json"))
	tbMust(t, err)
	_ = st.SetMeta("sync_host_id", id)
	cfg := &config.HubConfig{ProjectRoot: dir, SharedDir: filepath.Join(dir, "workspaces", "_shared"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Workspace: filepath.Join(dir, "workspaces", "assistant")}}}
	_ = os.MkdirAll(filepath.Join(dir, "workspaces", "assistant", "memory"), 0o755)
	svc := NewWithStore(cfg, st)
	n, mux := &testSyncNode{id: id, dir: dir, cfg: cfg, st: st, svc: svc}, http.NewServeMux()
	mux.HandleFunc("GET /api/sync/portable", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(config.ExportPortable(n.cfg, n.svc.HostID()))
	})
	mux.HandleFunc("POST /api/sync/portable", func(w http.ResponseWriter, r *http.Request) {
		var b config.PortableBundle
		_ = json.NewDecoder(r.Body).Decode(&b)
		changed, _, _, _ := config.ApplyPortable(n.cfg, b)
		_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed})
	})
	mux.HandleFunc("GET /api/sync/manifest", func(w http.ResponseWriter, _ *http.Request) {
		m, _ := BuildManifestWithStore(n.dir, n.svc.HostID(), n.st, true)
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("GET /api/sync/file", func(w http.ResponseWriter, r *http.Request) {
		data, _, err := ReadSyncedFile(n.dir, r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(state.SyncDelta{}) })
	mux.HandleFunc("POST /api/sync/delta", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"messagesInserted": 0, "routineRunsInserted": 0})
	})
	n.srv = httptest.NewServer(mux)
	t.Cleanup(func() {
		n.srv.Close()
		_ = n.st.Close()
	})
	return n
}
func (n *testSyncNode) writeFile(rel, content string) {
	abs := filepath.Join(n.dir, filepath.FromSlash(rel))
	_ = os.MkdirAll(filepath.Dir(abs), 0o755)
	_ = os.WriteFile(abs, []byte(content), 0o644)
}
func (n *testSyncNode) readFile(rel string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(n.dir, filepath.FromSlash(rel)))
	if err != nil {
		return "", false
	}
	return string(b), true
}
func (n *testSyncNode) hasConflictFiles(relDir string) []string {
	absDir := filepath.Join(n.dir, filepath.FromSlash(relDir))
	entries, _ := os.ReadDir(absDir)
	var out []string
	for _, e := range entries {
		tbIf(strings.Contains(e.Name(), ".conflict-"), func() { out = append(out, e.Name()) })
	}
	return out
}
func TestFourNodeChainFastForwardZeroConflicts(t *testing.T) {
	t.Parallel()
	ctx, a, b, c, d, rel := context.Background(), newTestSyncNode(t, "node-a"), newTestSyncNode(t, "node-b"), newTestSyncNode(t, "node-c"), newTestSyncNode(t, "node-d"), "workspaces/assistant/memory/plan.md"
	a.writeFile(rel, "v1")
	tbMust(t, tbDrop1(b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")))
	tbMust(t, tbDrop1(c.svc.PullFromPeer(ctx, c.srv.Client(), b.srv.URL, "")))
	tbMust(t, tbDrop1(d.svc.PullFromPeer(ctx, d.srv.Client(), c.srv.URL, "")))
	a.writeFile(rel, "v2-from-a")
	for _, pair := range [][2]*testSyncNode{{b, a}, {c, b}, {d, c}} {
		if sum := tbVal(pair[0].svc.PullFromPeer(ctx, pair[0].srv.Client(), pair[1].srv.URL, ""))(t); len(sum.Conflicts) != 0 {
			t.Fatalf("unexpected conflict during chain fast-forward on %s: %v", pair[0].id, sum.Conflicts)
		}
		if got, ok := pair[0].readFile(rel); !ok || got != "v2-from-a" {
			t.Fatalf("%s expected v2-from-a, got %q (%v)", pair[0].id, got, ok)
		}
		if cf := pair[0].hasConflictFiles("workspaces/assistant/memory"); len(cf) != 0 {
			t.Fatalf("%s generated spurious conflict files: %v", pair[0].id, cf)
		}
	}
}
func TestThreeNodeDeleteTombstoneNoResurrection(t *testing.T) {
	t.Parallel()
	ctx, a, b, c, rel := context.Background(), newTestSyncNode(t, "node-a"), newTestSyncNode(t, "node-b"), newTestSyncNode(t, "node-c"), "workspaces/assistant/memory/temp.md"
	a.writeFile(rel, "initial")
	_, _ = b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")
	_, _ = c.svc.PullFromPeer(ctx, c.srv.Client(), b.srv.URL, "")
	_ = os.Remove(filepath.Join(a.dir, filepath.FromSlash(rel)))
	tbMust(t, tbDrop1(b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")))
	if _, ok := b.readFile(rel); ok {
		t.Fatalf("expected B to delete %s via tombstone", rel)
	}
	tbMust(t, tbDrop1(c.svc.PullFromPeer(ctx, c.srv.Client(), b.srv.URL, "")))
	if _, ok := c.readFile(rel); ok {
		t.Fatalf("expected C to delete %s via tombstone", rel)
	}
	tbMust(t, tbDrop1(b.svc.PullFromPeer(ctx, b.srv.Client(), c.srv.URL, "")))
	if _, ok := b.readFile(rel); ok {
		t.Fatalf("deleted file resurrected on B")
	}
}
func TestFourNodeConcurrentConflictConvergesWithoutSecondaryConflicts(t *testing.T) {
	t.Parallel()
	ctx, a, b, c, d, rel := context.Background(), newTestSyncNode(t, "node-a"), newTestSyncNode(t, "node-b"), newTestSyncNode(t, "node-c"), newTestSyncNode(t, "node-d"), "workspaces/assistant/memory/shared.md"
	a.writeFile(rel, "base")
	_, _ = b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")
	_, _ = c.svc.PullFromPeer(ctx, c.srv.Client(), b.srv.URL, "")
	_, _ = d.svc.PullFromPeer(ctx, d.srv.Client(), c.srv.URL, "")
	a.writeFile(rel, "edit-by-a")
	c.writeFile(rel, "edit-by-c")
	_, _ = BuildManifestWithStore(a.dir, a.id, a.st, true)
	_, _ = BuildManifestWithStore(c.dir, c.id, c.st, true)
	tbMust(t, tbDrop1(b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")))
	if sumC := tbVal(b.svc.PullFromPeer(ctx, b.srv.Client(), c.srv.URL, ""))(t); len(sumC.Conflicts) != 1 {
		t.Fatalf("expected exactly 1 conflict on B, got %v", sumC.Conflicts)
	}
	if sumD := tbVal(d.svc.PullFromPeer(ctx, d.srv.Client(), b.srv.URL, ""))(t); len(sumD.Conflicts) != 0 {
		t.Fatalf("expected 0 secondary conflicts on D, got %v", sumD.Conflicts)
	}
}
func TestDeleteVsEditConflictPreservesEdit(t *testing.T) {
	t.Parallel()
	ctx, a, b, rel := context.Background(), newTestSyncNode(t, "node-a"), newTestSyncNode(t, "node-b"), "workspaces/assistant/memory/keep.md"
	a.writeFile(rel, "base")
	_, _ = b.svc.PullFromPeer(ctx, b.srv.Client(), a.srv.URL, "")
	_ = os.Remove(filepath.Join(a.dir, filepath.FromSlash(rel)))
	b.writeFile(rel, "important-new-edit")
	_, _ = BuildManifestWithStore(a.dir, a.id, a.st, true)
	_, _ = BuildManifestWithStore(b.dir, b.id, b.st, true)
	tbMust(t, tbDrop1(a.svc.PullFromPeer(ctx, a.srv.Client(), b.srv.URL, "")))
	if got, ok := a.readFile(rel); !ok || got != "important-new-edit" {
		t.Fatalf("expected edit to win over delete, got %q (%v)", got, ok)
	}
}
func TestPortableSchedulesMergeByID(t *testing.T) {
	t.Parallel()
	localCfg, bundle := &config.HubConfig{Bots: []config.BotConfig{{ID: "assistant", Name: "Assistant", Schedules: []config.ScheduleConfig{{ID: "local-only", Name: "Local", EveryMinutes: 10, Prompt: "local"}, {ID: "shared", Name: "Shared", EveryMinutes: 5, Prompt: "old"}}}}}, config.PortableBundle{Version: 1, Bots: []config.PortableBotConfig{{ID: "assistant", Name: "Assistant", Schedules: []config.ScheduleConfig{{ID: "shared", Name: "Shared", EveryMinutes: 5, Prompt: "new"}, {ID: "remote-only", Name: "Remote", DailyAt: "09:00", Prompt: "remote"}}}}}
	changed, _, _, err := config.ApplyPortable(localCfg, bundle)
	tbFailIf(t, err != nil || !changed, "expected changed=true, err=%v", err)
	tbLazyF(t, len(localCfg.Bots[0].Schedules) != 3, "expected 3 merged schedules, got %d: %+v", func() []any { return []any{len(localCfg.Bots[0].Schedules), localCfg.Bots[0].Schedules} })
}
func TestGitCheckpointPullAutoResolvesRebaseConflict(t *testing.T) {
	t.Parallel()
	ctx, bareDir := context.Background(), t.TempDir()
	if _, err := runGit(ctx, bareDir, "init", "--bare", "-b", "main"); err != nil {
		t.Skipf("git bare init failed: %v", err)
	}
	dir1 := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir1, "workspaces", "_shared"), 0o755)
	_ = os.WriteFile(filepath.Join(dir1, "workspaces", "_shared", "USER.md"), []byte("v1"), 0o644)
	cfg1 := &config.HubConfig{ProjectRoot: dir1, Sync: &config.SyncConfig{Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}}
	tbMust(t, tbDrop1(CheckpointPush(ctx, cfg1, "host1")))
	dir2 := t.TempDir()
	cfg2 := &config.HubConfig{ProjectRoot: dir2, Sync: &config.SyncConfig{Git: &config.SyncGitConfig{Enabled: true, RepoURL: bareDir, Branch: "main"}}}
	tbMust(t, tbDrop1(CheckpointPull(ctx, cfg2)))
	_ = os.WriteFile(filepath.Join(dir1, "workspaces", "_shared", "USER.md"), []byte("from-host1"), 0o644)
	tbMust(t, tbDrop1(CheckpointPush(ctx, cfg1, "host1")))
	_ = os.WriteFile(filepath.Join(dir2, "workspaces", "_shared", "USER.md"), []byte("from-host2"), 0o644)
	_, _ = runGit(ctx, dir2, "add", "-A")
	_, _ = runGit(ctx, dir2, "commit", "-m", "local host2 edit")
	pullRes, err := CheckpointPull(ctx, cfg2)
	tbFailIf(t, err != nil, "expected auto-resolved git pull, got error: %v", err)
	tbFailIf(t, !pullRes.Pulled, "expected Pulled=true")
	if _, err := os.Stat(filepath.Join(dir2, "workspaces", "_shared", "USER.conflict-checkpoint.md")); err != nil {
		entries, _ := os.ReadDir(filepath.Join(dir2, "workspaces", "_shared"))
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		mainData, _ := os.ReadFile(filepath.Join(dir2, "workspaces", "_shared", "USER.md"))
		t.Fatalf("expected USER.conflict-checkpoint.md created: %v (dir entries=%v, USER.md=%q)", err, names, string(mainData))
	}
	_ = time.Now()
}
