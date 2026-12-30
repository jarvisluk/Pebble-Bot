package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedPerf20261231bVaultAndTrash(tb testing.TB, h *Hub, vaultCount, trashCount int) vault.StoredRecord {
	tb.Helper()
	svc, err := h.EnsureVault()
	if err != nil {
		tb.Fatalf("EnsureVault: %v", err)
	}
	var lastID string
	for i := 0; i < vaultCount; i++ {
		pw := fmt.Sprintf("secret-pass-%03d", i)
		item, uErr := svc.UpsertItem(vault.UpsertInput{
			Kind:     vault.KindWebsiteLogin,
			Title:    fmt.Sprintf("Service %03d", i),
			URL:      fmt.Sprintf("https://svc-%03d.example.com/login", i),
			Username: fmt.Sprintf("user-%03d@example.com", i),
			Password: &pw,
		})
		if uErr != nil {
			tb.Fatalf("UpsertItem %d: %v", i, uErr)
		}
		lastID = item.ID
	}
	for i := 0; i < trashCount; i++ {
		botJSON := fmt.Sprintf(`{"id":"trashed-%02d","name":"Trashed %02d","workspace":"./ws/%02d","harness":"agy","model":"gemini-4-neon-medium","envRefs":["%s"],"schedules":[{"id":"sched-1","name":"Daily","envRefs":["%s"]}]}`, i, i, i, lastID, lastID)
		if err := h.store.PutTrashedBot(state.TrashedBotRecord{
			ID:        fmt.Sprintf("trashed-%02d", i),
			BotJSON:   botJSON,
			DeletedAt: time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			tb.Fatalf("PutTrashedBot %d: %v", i, err)
		}
	}
	rec, found, err := h.store.GetVaultRecord(lastID, false)
	if err != nil || !found {
		tb.Fatalf("GetVaultRecord(%s): found=%v err=%v", lastID, found, err)
	}
	return rec
}

func BenchmarkPerf20261231b_IsRecordSystemManagedProtected(b *testing.B) {
	h := setupPerf20261231aHub(b, 8)
	rec := seedPerf20261231bVaultAndTrash(b, h, 25, 4)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if h.isRecordSystemManagedProtected(rec) {
			b.Fatalf("expected non-system record to be unprotected")
		}
	}
}

func BenchmarkPerf20261231b_DetectVaultProposalConflict_TitleMatch(b *testing.B) {
	h := setupPerf20261231aHub(b, 8)
	rec := seedPerf20261231bVaultAndTrash(b, h, 25, 4)
	svc, err := h.EnsureVault()
	if err != nil {
		b.Fatalf("EnsureVault: %v", err)
	}
	pw := "new-secret-pass"
	in := vault.UpsertInput{
		Kind:     vault.KindWebsiteLogin,
		Title:    rec.Title,
		Password: &pw,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		isOverwrite, existingID, _, _, cErr := h.detectVaultProposalConflict(svc, in, "")
		if cErr != nil || !isOverwrite || existingID != rec.ID {
			b.Fatalf("detectVaultProposalConflict: overwrite=%v id=%s err=%v", isOverwrite, existingID, cErr)
		}
	}
}

func runPerf20261231bGit(tb testing.TB, dir string, args ...string) {
	tb.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Perf Test",
		"GIT_AUTHOR_EMAIL=perf@example.com",
		"GIT_COMMITTER_NAME=Perf Test",
		"GIT_COMMITTER_EMAIL=perf@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}

func setupPerfGitRepoWithBranches(tb testing.TB, branchCount int) string {
	tb.Helper()
	repo := tb.TempDir()
	runPerf20261231bGit(tb, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	runPerf20261231bGit(tb, repo, "add", "README.md")
	runPerf20261231bGit(tb, repo, "commit", "-m", "initial")

	for i := 0; i < branchCount; i++ {
		br := fmt.Sprintf("feat/unmerged-%02d", i)
		runPerf20261231bGit(tb, repo, "checkout", "-b", br, "main")
		f := filepath.Join(repo, fmt.Sprintf("f-%02d.txt", i))
		if err := os.WriteFile(f, []byte(fmt.Sprintf("branch %d\n", i)), 0o644); err != nil {
			tb.Fatal(err)
		}
		runPerf20261231bGit(tb, repo, "add", f)
		runPerf20261231bGit(tb, repo, "commit", "-m", fmt.Sprintf("commit %02d", i))
	}
	runPerf20261231bGit(tb, repo, "checkout", "main")
	return repo
}

func BenchmarkPerf20261231b_Carryover_UnmergedBranches(b *testing.B) {
	h := setupPerf20261231aHub(b, 2)
	repo := setupPerfGitRepoWithBranches(b, 15)
	bot := config.BotConfig{ID: "bot-00", Workspace: repo}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, extra := h.collectCarryoverUnmergedBranches(ctx, bot, make(map[string]bool))
		if len(items) != maxCarryoverBranches || extra != 9 {
			b.Fatalf("unexpected unmerged branches: len=%d extra=%d", len(items), extra)
		}
	}
}

func BenchmarkPerf20261231b_Carryover_SharedRepoTasks(b *testing.B) {
	h := setupPerf20261231aHub(b, 2)
	repo := setupPerfGitRepoWithBranches(b, 15)
	wtDir := filepath.Join(b.TempDir(), "wt-shared")
	runPerf20261231bGit(b, repo, "worktree", "add", wtDir, "feat/unmerged-00")

	for i := 0; i < 8; i++ {
		br := fmt.Sprintf("feat/unmerged-%02d", i)
		wtPath := ""
		if i == 0 {
			wtPath = wtDir
		}
		if _, err := h.store.CreateBotTask(state.BotTask{
			ID:             fmt.Sprintf("tsk_perf_%02d", i),
			BotID:          "bot-00",
			Kind:           state.TaskKindWorker,
			Status:         state.TaskStatusCompleted,
			Title:          fmt.Sprintf("Perf task %02d", i),
			Workdir:        repo,
			WorktreePath:   wtPath,
			WorktreeBranch: br,
			Isolation:      state.TaskIsolationWorktree,
		}); err != nil {
			b.Fatalf("CreateBotTask %d: %v", i, err)
		}
	}
	bot := config.BotConfig{ID: "bot-00", Workspace: repo}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := h.buildUnclosedDeliverablesCarryover(ctx, bot)
		if out == "" {
			b.Fatalf("expected non-empty carryover")
		}
	}
}

func TestPerf20261231b_IsRecordSystemManagedProtected(t *testing.T) {
	h := setupPerf20261231aHub(t, 4)
	rec := seedPerf20261231bVaultAndTrash(t, h, 3, 2)

	if h.isRecordSystemManagedProtected(rec) {
		t.Fatalf("ordinary vault record must not be protected")
	}

	// Config-referenced record ID must be protected.
	h.lanesMu.Lock()
	h.cfg.BackgroundModel = &config.BackgroundModelConfig{APIKeyVaultRef: "vault:" + rec.ID}
	h.lanesMu.Unlock()
	if !h.isRecordSystemManagedProtected(rec) {
		t.Fatalf("config-referenced vault record must be protected")
	}
	h.lanesMu.Lock()
	h.cfg.BackgroundModel = nil
	h.lanesMu.Unlock()
	if h.isRecordSystemManagedProtected(rec) {
		t.Fatalf("cleared config-referenced record must no longer be protected")
	}

	// Title-protected record must be protected.
	titleRec := rec
	titleRec.Title = "pebble.config.custom_slot"
	if !h.isRecordSystemManagedProtected(titleRec) {
		t.Fatalf("pebble.config.* title record must be protected")
	}

	// External source protected record must be protected.
	extRec := rec
	extRec.ExternalSource = vault.ExternalSourcePebbleSystem
	if !h.isRecordSystemManagedProtected(extRec) {
		t.Fatalf("pebble system external source record must be protected")
	}

	// Tag-protected record must be protected.
	tagRec := rec
	tagRec.Tags = []string{vault.TagSystemManaged}
	if !h.isRecordSystemManagedProtected(tagRec) {
		t.Fatalf("system managed tag record must be protected")
	}
}

func TestPerf20261231b_CarryoverSemantics(t *testing.T) {
	h := setupPerf20261231aHub(t, 2)
	repo := setupPerfGitRepoWithBranches(t, 10)
	bot := config.BotConfig{ID: "bot-00", Workspace: repo}
	ctx := context.Background()

	items, extra := h.collectCarryoverUnmergedBranches(ctx, bot, make(map[string]bool))
	if len(items) != maxCarryoverBranches {
		t.Fatalf("got %d items, want %d", len(items), maxCarryoverBranches)
	}
	if extra != 4 {
		t.Fatalf("got extra=%d, want 4", extra)
	}
}
