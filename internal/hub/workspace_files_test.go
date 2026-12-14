package hub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/state"
)

func newWorkspaceTestHub(t *testing.T) (*Hub, string, string) {
	t.Helper()
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces", "helper")
	sharedDir := filepath.Join(root, "workspaces", "_shared")
	outsideDir := filepath.Join(root, "outside")

	for _, d := range []string{
		filepath.Join(wsDir, "memory"),
		filepath.Join(wsDir, ".git"),
		filepath.Join(wsDir, ".hidden_dir"),
		filepath.Join(wsDir, ".pebble"),
		sharedDir,
		outsideDir,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	if err := os.WriteFile(filepath.Join(wsDir, "AGENTS.md"), []byte("# Helper\nHello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "memory", "notes.md"), []byte("## Notes\n- item"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".env"), []byte("SECRET=123"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".pebble", "context.json"), []byte(`{"version":1,"apiToken":"secret-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".gitignore"), []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, "USER.md"), []byte("# Shared User"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sharedDir, filepath.Join(wsDir, "_shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outsideDir, "secret.txt"), filepath.Join(wsDir, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "big.txt"), []byte(strings.Repeat("a", 128)), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &Hub{
		subs: make(map[uint64]chan Event),
		lanes: map[string]*botLane{
			"helper": {
				bot: config.BotConfig{
					ID:        "helper",
					Name:      "Helper",
					Workspace: wsDir,
				},
			},
		},
	}
	return h, wsDir, outsideDir
}

func TestListWorkspaceFilesAndSandbox(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)

	res, err := h.ListWorkspaceFiles("helper", "", false)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles: %v", err)
	}
	names := make(map[string]WorkspaceFileEntry)
	for _, e := range res.Entries {
		names[e.Name] = e
	}
	if _, ok := names["AGENTS.md"]; !ok {
		t.Fatalf("expected AGENTS.md in entries, got %+v", res.Entries)
	}
	if e, ok := names["_shared"]; !ok || !e.IsDir || !e.IsShared {
		t.Fatalf("expected _shared dir marked shared, got %+v", names["_shared"])
	}
	for _, hidden := range []string{".env", ".pebble", ".gitignore", ".git", ".hidden_dir", "escape.txt"} {
		if _, ok := names[hidden]; ok {
			t.Fatalf("expected %q to be filtered out, got %+v", hidden, res.Entries)
		}
	}

	resHidden, err := h.ListWorkspaceFiles("helper", "", true)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles(showHidden): %v", err)
	}
	hiddenNames := make(map[string]bool)
	for _, e := range resHidden.Entries {
		hiddenNames[e.Name] = true
	}
	if !hiddenNames[".gitignore"] || !hiddenNames[".hidden_dir"] {
		t.Fatalf("expected hidden non-secret files when showHidden=true, got %+v", resHidden.Entries)
	}
	if hiddenNames[".env"] || hiddenNames[".pebble"] || hiddenNames["escape.txt"] {
		t.Fatalf("expected .env, .pebble, and escape.txt to remain blocked, got %+v", resHidden.Entries)
	}

	sharedRes, err := h.ListWorkspaceFiles("helper", "_shared", false)
	if err != nil {
		t.Fatalf("ListWorkspaceFiles(_shared): %v", err)
	}
	if len(sharedRes.Entries) != 1 || sharedRes.Entries[0].Name != "USER.md" || !sharedRes.Entries[0].IsShared {
		t.Fatalf("unexpected _shared entries: %+v", sharedRes.Entries)
	}

	for _, bad := range []string{"../outside", "memory/../../outside", "/etc/passwd", ".env", ".pebble", ".pebble/context.json", "memory/.pebble/context.json", "escape.txt"} {
		if _, _, _, err := h.ResolveWorkspacePath("helper", bad); err == nil {
			t.Fatalf("expected error for blocked path %q", bad)
		}
	}
	if _, err := h.ListWorkspaceFiles("helper", ".pebble", true); err == nil {
		t.Fatalf("expected ListWorkspaceFiles(.pebble) to be blocked")
	}
	if _, err := h.ReadWorkspaceFile("helper", ".pebble/context.json", 0); err == nil {
		t.Fatalf("expected ReadWorkspaceFile(.pebble/context.json) to be blocked")
	}
}

func TestReadWorkspaceFileAndOpenStage(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)

	md, err := h.ReadWorkspaceFile("helper", "memory/notes.md", 0)
	if err != nil {
		t.Fatalf("ReadWorkspaceFile markdown: %v", err)
	}
	if md.Kind != "markdown" || !strings.Contains(md.Content, "Notes") {
		t.Fatalf("unexpected markdown result: %+v", md)
	}

	bin, err := h.ReadWorkspaceFile("helper", "bin.dat", 0)
	if err != nil {
		t.Fatalf("ReadWorkspaceFile binary: %v", err)
	}
	if bin.Kind != "binary" || bin.Content != "" {
		t.Fatalf("unexpected binary result: %+v", bin)
	}

	trunc, err := h.ReadWorkspaceFile("helper", "big.txt", 32)
	if err != nil {
		t.Fatalf("ReadWorkspaceFile truncated: %v", err)
	}
	if trunc.Kind != "text" || !trunc.Truncated || len(trunc.Content) != 32 {
		t.Fatalf("unexpected truncated result: %+v", trunc)
	}

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	st, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind: "files",
		Path: "_shared/USER.md",
	})
	if err != nil {
		t.Fatalf("OpenBotStage: %v", err)
	}
	if st.Path != "_shared/USER.md" || st.Title != "USER.md" {
		t.Fatalf("unexpected stage payload: %+v", st)
	}

	evt := <-ch
	if evt.Type != "stage_open" || evt.BotID != "helper" {
		t.Fatalf("unexpected broadcast event: %+v", evt)
	}

	fileSt, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind:     "file",
		Path:     "memory/notes.md",
		AutoOpen: true,
	})
	if err != nil {
		t.Fatalf("OpenBotStage file: %v", err)
	}
	if fileSt.ID != "file:memory/notes.md" || fileSt.Title != "notes.md" || fileSt.Subtitle != "memory/notes.md" || !fileSt.AutoOpen {
		t.Fatalf("unexpected file stage payload: %+v", fileSt)
	}

	deskSt, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind:   "desktop",
		Silent: true,
	})
	if err != nil {
		t.Fatalf("OpenBotStage desktop: %v", err)
	}
	if deskSt.ID != "desktop" || deskSt.Target != "local" {
		t.Fatalf("unexpected desktop stage payload: %+v", deskSt)
	}

	browserSt, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind:  "browser",
		Title: "Docs",
		URL:   "https://example.com",
	})
	if err != nil {
		t.Fatalf("OpenBotStage browser: %v", err)
	}
	if browserSt.Subtitle != "https://example.com" {
		t.Fatalf("unexpected browser stage payload: %+v", browserSt)
	}

	latest := h.getBotLatestStage("helper")
	if latest == nil || latest.Kind != "browser" || latest.URL != "https://example.com" {
		t.Fatalf("unexpected latest stage cached on hub: %+v", latest)
	}

	statuses, err := h.Status("helper")
	if err != nil || len(statuses) != 1 || statuses[0].LatestStage == nil || statuses[0].LatestStage.Kind != "browser" {
		t.Fatalf("expected BotStatus.LatestStage to be populated, got %+v (err=%v)", statuses, err)
	}
}

func TestOpenBotStageTask(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	h, _, _ := newWorkspaceTestHub(t)
	h.store = store
	h.lanes["other"] = &botLane{bot: config.BotConfig{ID: "other", Name: "Other"}}

	if _, err := store.CreateBotTask(state.BotTask{
		ID:        "tsk_alpha",
		BotID:     "helper",
		Kind:      state.TaskKindWorker,
		Title:     "Inspect codebase",
		Prompt:    "Analyze stage tabs",
		Status:    state.TaskStatusRunning,
		DeviceID:  "mac-mini",
		Harness:   "claude",
		Delivery:  state.TaskDeliveryReceipt,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := h.OpenBotStage("other", StageOpenPayload{
		Kind:   "task",
		TaskID: "tsk_alpha",
	}); err == nil {
		t.Fatalf("expected error opening another bot's task on stage")
	}

	h.lanes["helper"].turnMu.Lock()
	h.lanes["helper"].activeSessionID = "sess_stage"
	h.lanes["helper"].activeTurn = 4
	h.lanes["helper"].turnMu.Unlock()

	out, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind:   "task",
		TaskID: "tsk_alpha",
	})
	if err != nil {
		t.Fatalf("OpenBotStage task: %v", err)
	}
	if out.ID != "task:tsk_alpha" || out.TaskID != "tsk_alpha" || out.Title != "Inspect codebase" {
		t.Fatalf("unexpected task stage output: %+v", out)
	}
	if !strings.Contains(out.Subtitle, "mac-mini") || !strings.Contains(out.Subtitle, "running") {
		t.Fatalf("expected task metadata in subtitle, got %q", out.Subtitle)
	}

	statuses, err := h.Status("helper")
	if err != nil || len(statuses) != 1 || statuses[0].LatestStage == nil {
		t.Fatalf("expected latestStage in BotStatus, got %+v err=%v", statuses, err)
	}
	if statuses[0].LatestStage.Kind != "task" || statuses[0].LatestStage.TaskID != "tsk_alpha" {
		t.Fatalf("unexpected LatestStage: %+v", statuses[0].LatestStage)
	}

	msgs, err := store.ListMessages("helper", 10)
	if err != nil || len(msgs) != 1 || msgs[0].Stage == nil || msgs[0].Stage.TaskID != "tsk_alpha" {
		t.Fatalf("expected stage jump card message with taskId, got %+v err=%v", msgs, err)
	}
	if msgs[0].SessionID != "sess_stage" || msgs[0].Turn != 4 {
		t.Fatalf("expected stage message to inherit active session/turn, got session=%q turn=%d", msgs[0].SessionID, msgs[0].Turn)
	}
}

func TestOpenBotStageDesktopInheritsActiveTarget(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)

	out, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind: "desktop",
	})
	if err != nil {
		t.Fatalf("OpenBotStage desktop default: %v", err)
	}
	if out.Target != "local" {
		t.Fatalf("expected default desktop stage target local, got %q", out.Target)
	}

	outExplicit, err := h.OpenBotStage("helper", StageOpenPayload{
		Kind:   "desktop",
		Target: "host:" + h.HostID(),
	})
	if err != nil {
		t.Fatalf("OpenBotStage desktop self host: %v", err)
	}
	if outExplicit.Target != "host:"+h.HostID() {
		t.Fatalf("expected self host target preserved, got %q", outExplicit.Target)
	}
}
