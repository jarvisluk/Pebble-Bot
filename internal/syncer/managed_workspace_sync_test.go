package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagedWorkspacePathFiltersAndUserSkillsPreserved(t *testing.T) {
	t.Parallel()

	managedPaths := []string{
		"workspaces/amber/.agents/skills/pebble-setup/SKILL.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/permissions-and-tools.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/config-and-models.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/desktop-vault-and-ops.md",
		"workspaces/amber/.agents/skills/pebble-setup/references/projects-and-routines.md",
		"workspaces/amber/.claude/skills/pebble-setup/SKILL.md",
		"workspaces/amber/.claude/skills/pebble-setup/references/permissions-and-tools.md",
		"workspaces/amber/.agents/skills/pebble-ripple/SKILL.md",
		"workspaces/amber/.agents/skills/pebble-ripple/references/extra.md",
		"workspaces/amber/.claude/skills/pebble-ripple/SKILL.md",
		"workspaces/amber/.AGENTS/SKILLS/PEBBLE-RIPPLE/SKILL.MD",
		"workspaces/amber/.agents/rules/pebble.md",
		"workspaces/amber/.agents/rules/bot-hub.md",
		"workspaces/amber/.agents/rules/user-prefs.md",
		"workspaces/amber/.AGENTS/RULES/PEBBLE.MD",
		"workspaces/_shared/PEBBLE.md",
		"workspaces/_shared/BOT_HUB.md",
		"workspaces/amber/CLAUDE.md",
	}
	for _, p := range managedPaths {
		if ShouldSyncPath(p) {
			t.Errorf("ShouldSyncPath(%q) = true, want false", p)
		}
		if !IsPebbleManagedWorkspacePath(p) {
			t.Errorf("IsPebbleManagedWorkspacePath(%q) = false, want true", p)
		}
		base := path.Base(p)
		if shouldSyncWalkedFile(p, base) {
			t.Errorf("shouldSyncWalkedFile(%q, %q) = true, want false", p, base)
		}
		if !shouldSkipWalkedFileName(base) && !shouldSkipWalkedFileRel(p, base) {
			t.Errorf("walk filters did not reject managed file %q", p)
		}
	}

	// Verify directory pruning skips builtin skill dirs without pruning user custom skills.
	for _, dir := range []string{
		"workspaces/amber/.agents/skills/pebble-setup",
		"workspaces/amber/.claude/skills/pebble-setup",
		"workspaces/amber/.agents/skills/pebble-ripple",
		"workspaces/amber/.claude/skills/pebble-ripple",
	} {
		if !shouldSkipSyncDir("workspaces", dir, path.Base(dir)) {
			t.Errorf("shouldSkipSyncDir(%q) = false, want true", dir)
		}
	}
	for _, dir := range []string{
		"workspaces/amber/.agents",
		"workspaces/amber/.agents/skills",
		"workspaces/amber/.agents/skills/my-custom-skill",
		"workspaces/amber/.agents/skills/pebble-custom",
		"workspaces/amber/.agents/rules",
		"workspaces/amber/.claude/skills/team-skill",
	} {
		if shouldSkipSyncDir("workspaces", dir, path.Base(dir)) {
			t.Errorf("shouldSkipSyncDir(%q) = true, want false (must not prune user dirs)", dir)
		}
	}

	// User custom skills & rules must remain syncable and never treated as Pebble-managed.
	userSyncable := []string{
		"workspaces/amber/.agents/skills/my-custom-skill/SKILL.md",
		"workspaces/amber/.agents/skills/my-custom-skill/references/guide.md",
		"workspaces/amber/.agents/skills/pebble-custom/SKILL.md",
		"workspaces/amber/.claude/skills/team-skill/SKILL.md",
		"workspaces/amber/.agents/rules/custom-rule.md",
		"workspaces/amber/.agents/rules/pebble-notes.md",
		"workspaces/_shared/USER.md",
		"workspaces/amber/AGENTS.md",
	}
	for _, p := range userSyncable {
		if !ShouldSyncPath(p) {
			t.Errorf("ShouldSyncPath(%q) = false, want true (user file)", p)
		}
		if IsPebbleManagedWorkspacePath(p) {
			t.Errorf("IsPebbleManagedWorkspacePath(%q) = true, want false (user file)", p)
		}
		base := path.Base(p)
		if !shouldSyncWalkedFile(p, base) {
			t.Errorf("shouldSyncWalkedFile(%q, %q) = false, want true", p, base)
		}
	}

	// Secret/config/traversal paths must stay rejected by BOTH ShouldSyncPath AND IsPebbleManagedWorkspacePath.
	securityBlocked := []string{
		"workspaces/amber/.env",
		"workspaces/amber/.pebble/context.json",
		"workspaces/amber/opencode.json",
		"workspaces/amber/.agents/mcp_config.json",
		"workspaces/amber/.pi/mcp.json",
		"workspaces/amber/.agents/skills/pebble-ripple/../../.env",
		"workspaces/amber/.agents/skills/pebble-setup/.env",
		"workspaces/amber/.agents/skills/pebble-setup/SKILL.conflict-predator.md",
		"../etc/passwd",
		"state/hub.db",
		"config/bots.json",
	}
	for _, p := range securityBlocked {
		if ShouldSyncPath(p) {
			t.Errorf("ShouldSyncPath(%q) = true, want false", p)
		}
		if IsPebbleManagedWorkspacePath(p) {
			t.Errorf("IsPebbleManagedWorkspacePath(%q) = true, want false (must stay hard-rejected)", p)
		}
	}
}

func TestReconcileManagedWorkspaceArtifactsAutoHealsAndPropagatesToPeer(t *testing.T) {
	t.Parallel()

	dirA := t.TempDir()
	dirB := t.TempDir()
	storeA, err := state.NewStore(filepath.Join(dirA, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore A: %v", err)
	}
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(dirB, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore B: %v", err)
	}
	defer storeB.Close()

	bots := []string{"amber", "clover", "echo", "lark", "nova", "ops", "slate"}
	managedFiles := []string{
		".agents/skills/pebble-ripple/SKILL.md",
		".agents/skills/pebble-setup/references/config-and-models.md",
		".agents/skills/pebble-setup/references/desktop-vault-and-ops.md",
		".agents/skills/pebble-setup/references/permissions-and-tools.md",
		".agents/skills/pebble-setup/references/projects-and-routines.md",
	}

	seedConflict := func(root string, st *state.Store, rel, conflictRel, wSHA, cSHA string) state.SyncConflict {
		t.Helper()
		for _, p := range []string{rel, conflictRel} {
			abs := filepath.Join(root, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				t.Fatalf("MkdirAll %s: %v", p, err)
			}
			if err := os.WriteFile(abs, []byte("content:"+p), 0o644); err != nil {
				t.Fatalf("WriteFile %s: %v", p, err)
			}
		}
		if err := st.UpsertSyncFile(state.SyncFileRecord{
			Path:      rel,
			SHA256:    wSHA,
			Size:      16,
			MTimeUnix: time.Now().Add(-time.Minute).Unix(),
			VCJSON:    `{"predator":1}`,
			UpdatedBy: "predator",
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("UpsertSyncFile %s: %v", rel, err)
		}
		cf, err := st.RecordSyncConflict(state.SyncConflict{
			Path:         rel,
			LocalHost:    "host-a",
			RemoteHost:   "host-b",
			WinnerHost:   "host-a",
			ConflictHost: "host-b",
			WinnerSHA:    wSHA,
			ConflictSHA:  cSHA,
			ConflictPath: conflictRel,
		})
		if err != nil {
			t.Fatalf("RecordSyncConflict %s: %v", rel, err)
		}
		return cf
	}

	// Seed 7 * 5 = 35 managed conflicts on both Node A and Node B (matching real incident).
	var managedConflictCopies []string
	for _, bot := range bots {
		for idx, f := range managedFiles {
			rel := "workspaces/" + bot + "/" + f
			conflictRel := conflictRelPath(rel, "predator")
			managedConflictCopies = append(managedConflictCopies, conflictRel)
			wSHA := fmt.Sprintf("win-%s-%d", bot, idx)
			cSHA := fmt.Sprintf("con-%s-%d", bot, idx)
			seedConflict(dirA, storeA, rel, conflictRel, wSHA, cSHA)
			seedConflict(dirB, storeB, rel, conflictRel, wSHA, cSHA)
		}
	}

	// Seed 2 genuine user conflicts (must NEVER be auto-resolved!).
	userRel1 := "workspaces/amber/notes.md"
	userCopy1 := conflictRelPath(userRel1, "predator")
	userCF1 := seedConflict(dirA, storeA, userRel1, userCopy1, "uwin1", "ucon1")
	userRel2 := "workspaces/amber/.agents/skills/my-custom-skill/SKILL.md"
	userCopy2 := conflictRelPath(userRel2, "predator")
	userCF2 := seedConflict(dirA, storeA, userRel2, userCopy2, "uwin2", "ucon2")

	// Constructing Syncer on Node A immediately self-heals all 35 managed conflicts & sync_files.
	svcA := NewWithStore(&config.HubConfig{ProjectRoot: dirA}, storeA)
	_ = svcA

	unresolvedA, err := storeA.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts A: %v", err)
	}
	if len(unresolvedA) != 2 {
		t.Fatalf("Node A unresolved conflicts = %d, want 2 (only genuine user conflicts)", len(unresolvedA))
	}
	gotIDs := map[string]bool{unresolvedA[0].ConflictID: true, unresolvedA[1].ConflictID: true}
	if !gotIDs[userCF1.ConflictID] || !gotIDs[userCF2.ConflictID] {
		t.Fatalf("expected user conflicts %s and %s preserved, got %+v", userCF1.ConflictID, userCF2.ConflictID, unresolvedA)
	}

	// Verify all 35 .conflict-* copies deleted on Node A while user conflict copies remain.
	for _, copyRel := range managedConflictCopies {
		if _, err := os.Stat(filepath.Join(dirA, filepath.FromSlash(copyRel))); !os.IsNotExist(err) {
			t.Fatalf("expected managed conflict copy %s removed on Node A, stat err=%v", copyRel, err)
		}
	}
	for _, copyRel := range []string{userCopy1, userCopy2} {
		if _, err := os.Stat(filepath.Join(dirA, filepath.FromSlash(copyRel))); err != nil {
			t.Fatalf("expected user conflict copy %s preserved on Node A: %v", copyRel, err)
		}
	}

	// Verify stale managed sync_files rows were pruned while user sync_files rows remain.
	trackedA, err := storeA.ListSyncFiles()
	if err != nil {
		t.Fatalf("ListSyncFiles A: %v", err)
	}
	if len(trackedA) != 2 {
		t.Fatalf("Node A tracked sync_files = %d, want 2 (only user files)", len(trackedA))
	}

	// Export resolutions from Node A and import into Node B (simulating SyncDelta to an un-upgraded peer).
	resRows, _, err := storeA.ExportSyncConflictResolutionsSinceExcludingOrigin("", 100, "host-b")
	if err != nil {
		t.Fatalf("ExportSyncConflictResolutionsSinceExcludingOrigin: %v", err)
	}
	if len(resRows) != 35 {
		t.Fatalf("exported conflict resolutions = %d, want 35", len(resRows))
	}
	appliedB, err := storeB.ImportSyncConflictResolutions(resRows)
	if err != nil {
		t.Fatalf("ImportSyncConflictResolutions B: %v", err)
	}
	removedB := CleanupResolvedConflictCopies(dirB, storeB, appliedB)
	if removedB != 35 {
		t.Fatalf("CleanupResolvedConflictCopies B removed = %d, want 35", removedB)
	}
	unresolvedB, err := storeB.ListSyncConflicts(false)
	if err != nil {
		t.Fatalf("ListSyncConflicts B: %v", err)
	}
	if len(unresolvedB) != 0 {
		t.Fatalf("Node B unresolved conflicts after resolution delta = %d, want 0", len(unresolvedB))
	}
}

// TestHeterogeneousOldNewManagedSkillsMultiRoundConvergence verifies that a NEW
// node (excluding builtin skills/rules) and an OLD node (still listing and
// pushing pebble-ripple/SKILL.md and pebble-setup/references/*.md) converge
// cleanly across >=3 rounds with zero errors, zero conflicts, and zero repeated
// transfers from round 2 onward.
func TestHeterogeneousOldNewManagedSkillsMultiRoundConvergence(t *testing.T) {
	t.Parallel()

	newDir := t.TempDir()
	newStore, err := state.NewStore(filepath.Join(newDir, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore new: %v", err)
	}
	defer newStore.Close()

	// Materialize builtin skills + real user files on NEW node.
	amberWS := filepath.Join(newDir, "workspaces", "amber")
	if err := config.EnsureWorkspace(&config.BotConfig{ID: "amber", Name: "Amber", Workspace: amberWS, Harness: "claude"}, &config.HubConfig{
		ProjectRoot: newDir,
		SharedDir:   filepath.Join(newDir, "workspaces", "_shared"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789},
	}, ""); err != nil {
		t.Fatalf("EnsureWorkspace new: %v", err)
	}
	newUserRel := "workspaces/amber/new-host-note.md"
	if err := os.WriteFile(filepath.Join(newDir, filepath.FromSlash(newUserRel)), []byte("from new host"), 0o644); err != nil {
		t.Fatalf("WriteFile new user note: %v", err)
	}
	newCustomSkillRel := "workspaces/amber/.agents/skills/user-skill/SKILL.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(newDir, filepath.FromSlash(newCustomSkillRel))), 0o755); err != nil {
		t.Fatalf("MkdirAll custom skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(newDir, filepath.FromSlash(newCustomSkillRel)), []byte("# custom skill\n"), 0o644); err != nil {
		t.Fatalf("WriteFile custom skill: %v", err)
	}

	// Simulate OLD node hosting older versions of builtin skills + a real user file.
	type oldStoredFile struct {
		data      []byte
		vc        VectorClock
		updatedBy string
		mtimeUnix int64
	}
	oldNow := time.Now().Add(-10 * time.Second).Unix()
	var oldMu sync.Mutex
	oldFiles := map[string]oldStoredFile{
		"workspaces/amber/.agents/skills/pebble-ripple/SKILL.md": {
			data: []byte("# old ripple v1"), vc: VectorClock{"host-old": 1}, updatedBy: "host-old", mtimeUnix: oldNow,
		},
		"workspaces/amber/.agents/skills/pebble-setup/references/permissions-and-tools.md": {
			data: []byte("# old perms v1"), vc: VectorClock{"host-old": 1}, updatedBy: "host-old", mtimeUnix: oldNow,
		},
		"workspaces/amber/.agents/rules/pebble.md": {
			data: []byte("# old rule v1"), vc: VectorClock{"host-old": 1}, updatedBy: "host-old", mtimeUnix: oldNow,
		},
		"workspaces/amber/old-host-note.md": {
			data: []byte("from old host"), vc: VectorClock{"host-old": 1}, updatedBy: "host-old", mtimeUnix: oldNow,
		},
	}
	buildOldManifest := func() Manifest {
		oldMu.Lock()
		defer oldMu.Unlock()
		files := make([]FileEntry, 0, len(oldFiles))
		for rel, sf := range oldFiles {
			sum := sha256.Sum256(sf.data)
			files = append(files, FileEntry{
				Path:        rel,
				Size:        int64(len(sf.data)),
				ModTimeUnix: sf.mtimeUnix,
				SHA256:      hex.EncodeToString(sum[:]),
				VC:          sf.vc.Clone(),
				UpdatedBy:   sf.updatedBy,
				UpdatedAt:   time.Unix(sf.mtimeUnix, 0).UTC().Format(time.RFC3339),
			})
		}
		return Manifest{HostID: "host-old", GeneratedAt: time.Now().UTC().Format(time.RFC3339), Files: files}
	}

	var (
		oldManagedGetCount atomic.Int32
		oldUserGetCount    atomic.Int32
		oldPutCount        atomic.Int32
		oldManagedPutCount atomic.Int32
	)
	oldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/manifest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(buildOldManifest())
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/file":
			p := r.URL.Query().Get("path")
			if IsPebbleManagedWorkspacePath(p) {
				oldManagedGetCount.Add(1)
			} else {
				oldUserGetCount.Add(1)
			}
			oldMu.Lock()
			sf, ok := oldFiles[p]
			oldMu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(sf.data)
		case r.Method == http.MethodPut && r.URL.Path == "/api/sync/file":
			p := r.URL.Query().Get("path")
			if IsPebbleManagedWorkspacePath(p) {
				oldManagedPutCount.Add(1)
			} else {
				oldPutCount.Add(1)
			}
			buf, _ := os.ReadFile(filepath.Join(newDir, filepath.FromSlash(p)))
			vc := ParseVectorClock(r.URL.Query().Get("vc"))
			if len(vc) == 0 {
				vc = VectorClock{r.URL.Query().Get("host"): 1}
			}
			oldMu.Lock()
			oldFiles[p] = oldStoredFile{
				data:      buf,
				vc:        vc,
				updatedBy: r.URL.Query().Get("host"),
				mtimeUnix: oldNow,
			}
			oldMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/sync/delta":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/sync/portable":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"bots":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer oldSrv.Close()

	newSvc := NewWithStore(&config.HubConfig{ProjectRoot: newDir}, newStore)

	// Simulate OLD node pushing its managed files + user file to NEW node's PUT handler
	// (which responds 413 + X-Pebble-Sync-Skip: managed_path for managed paths).
	var newManagedPutReceived atomic.Int32
	newPutSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/sync/portable":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"changed":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sync/manifest":
			m, mErr := BuildManifestWithStore(newDir, newSvc.HostID(), newStore, false)
			if mErr != nil {
				http.Error(w, mErr.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(m)
		case r.Method == http.MethodPost && r.URL.Path == "/api/sync/delta":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/sync/file":
			p := r.URL.Query().Get("path")
			if !ShouldSyncPath(p) {
				if IsPebbleManagedWorkspacePath(p) {
					newManagedPutReceived.Add(1)
					w.Header().Set("X-Pebble-Sync-Skip", "managed_path")
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					_, _ = w.Write([]byte(`{"error":"path is locally managed by pebble","skip":"managed_path"}`))
					return
				}
				http.Error(w, "path is not syncable", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer newPutSrv.Close()

	// Build a simulated OLD peer Syncer whose push loop pushes the old manifest
	// (including managed paths) to newPutSrv using the exact pushFilesAgainstManifest logic.
	oldPushDir := t.TempDir()
	oldMu.Lock()
	for rel, sf := range oldFiles {
		abs := filepath.Join(oldPushDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			oldMu.Unlock()
			t.Fatalf("MkdirAll oldPushDir: %v", err)
		}
		if err := os.WriteFile(abs, sf.data, 0o644); err != nil {
			oldMu.Unlock()
			t.Fatalf("WriteFile oldPushDir: %v", err)
		}
	}
	oldMu.Unlock()
	oldPushSvc := New(&config.HubConfig{ProjectRoot: oldPushDir})
	oldManifestForPush := buildOldManifest()

	// Run 4 full bidirectional rounds between OLD and NEW.
	for round := 1; round <= 4; round++ {
		beforeUserGet := oldUserGetCount.Load()
		beforePut := oldPutCount.Load()
		beforeOldManagedPush := newManagedPutReceived.Load()

		// 1. NEW pulls from OLD.
		pullSum, err := newSvc.PullFromPeerWithOptions(context.Background(), oldSrv.Client(), oldSrv.URL, "", SyncOptions{SkipPortable: true, SkipDelta: true, SkipMedia: true})
		if err != nil {
			t.Fatalf("round %d NEW pull from OLD failed: %v", round, err)
		}
		if len(pullSum.Conflicts) != 0 {
			t.Fatalf("round %d NEW pull produced conflicts: %+v", round, pullSum.Conflicts)
		}

		// 2. NEW pushes to OLD.
		pushSum, err := newSvc.PushToPeerWithOptions(context.Background(), oldSrv.Client(), oldSrv.URL, "", SyncOptions{SkipPortable: true, SkipDelta: true, SkipMedia: true})
		if err != nil {
			t.Fatalf("round %d NEW push to OLD failed: %v", round, err)
		}
		if len(pushSum.Conflicts) != 0 {
			t.Fatalf("round %d NEW push produced conflicts: %+v", round, pushSum.Conflicts)
		}

		// 3. OLD pushes its legacy manifest (containing managed files!) to NEW.
		// Verify OLD caches 413 skip on Round 1 and sends 0 managed PUTs on Rounds 2..4.
		now := time.Now()
		for _, lf := range oldManifestForPush.Files {
			if !IsPebbleManagedWorkspacePath(lf.Path) {
				continue
			}
			if oldPushSvc.hasPeerOversizedSkips() && oldPushSvc.isPeerFileOversizedSkipped(newPutSrv.URL, lf.Path, lf.SHA256, lf.Deleted, now) {
				continue
			}
			oldMu.Lock()
			payload := oldFiles[lf.Path].data
			oldMu.Unlock()
			_, pErr := pushPeerFileWithGzip(context.Background(), newPutSrv.Client(), newPutSrv.URL, "", "host-old", lf, payload, false)
			if pErr == nil {
				t.Fatalf("round %d expected skip error for managed path %s", round, lf.Path)
			}
			if !strings.Contains(pErr.Error(), ErrPeerFileSkippedOversized.Error()) {
				t.Fatalf("round %d OLD push of managed path %s failed fatally instead of non-fatal skip: %v", round, lf.Path, pErr)
			}
			oldPushSvc.recordPeerFileOversizedSkip(newPutSrv.URL, lf.Path, lf.SHA256, lf.Deleted, now)
		}

		if round == 1 {
			if oldManagedGetCount.Load() != 0 {
				t.Fatalf("round 1 NEW downloaded %d managed files from OLD, want 0", oldManagedGetCount.Load())
			}
			if oldManagedPutCount.Load() != 0 {
				t.Fatalf("round 1 NEW uploaded %d managed files to OLD, want 0", oldManagedPutCount.Load())
			}
			if newManagedPutReceived.Load() != 3 {
				t.Fatalf("round 1 OLD pushed %d managed files to NEW, want 3 (once before caching skip)", newManagedPutReceived.Load())
			}
			// Verify real user file synced from OLD -> NEW and custom skill synced NEW -> OLD.
			gotOldNote, err := os.ReadFile(filepath.Join(newDir, "workspaces/amber/old-host-note.md"))
			if err != nil || string(gotOldNote) != "from old host" {
				t.Fatalf("round 1 old-host-note.md not synced to NEW: %q err=%v", string(gotOldNote), err)
			}
			oldMu.Lock()
			_, hasCustomSkill := oldFiles[newCustomSkillRel]
			oldMu.Unlock()
			if !hasCustomSkill {
				t.Fatalf("round 1 custom user skill %s was not pushed to OLD", newCustomSkillRel)
			}
		} else {
			// Rounds 2, 3, 4: ZERO repeated transfers, ZERO GETs, ZERO PUTs, ZERO conflicts!
			if oldManagedGetCount.Load() != 0 {
				t.Fatalf("round %d NEW downloaded managed files from OLD (%d), want 0", round, oldManagedGetCount.Load())
			}
			if oldUserGetCount.Load() != beforeUserGet {
				t.Fatalf("round %d NEW re-downloaded user files (%d -> %d), want 0", round, beforeUserGet, oldUserGetCount.Load())
			}
			if oldPutCount.Load() != beforePut {
				t.Fatalf("round %d NEW re-uploaded files (%d -> %d), want 0", round, beforePut, oldPutCount.Load())
			}
			if newManagedPutReceived.Load() != beforeOldManagedPush {
				t.Fatalf("round %d OLD re-pushed managed files (%d -> %d), want 0 (skip cache hit)", round, beforeOldManagedPush, newManagedPutReceived.Load())
			}
		}
	}

	// Verify NEW node recorded 0 sync conflicts across all 4 rounds.
	if unresolved, err := newStore.ListSyncConflicts(false); err != nil || len(unresolved) != 0 {
		t.Fatalf("expected 0 unresolved conflicts on NEW node, got %d err=%v", len(unresolved), err)
	}
}
