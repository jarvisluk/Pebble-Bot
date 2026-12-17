package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newWorkspaceTestHub(t *testing.T) (*Hub, string, string) {
	t.Helper()
	root := t.TempDir()
	wsDir, sharedDir, outsideDir := filepath.Join(root, "workspaces", "helper"), filepath.Join(root, "workspaces", "_shared"), filepath.Join(root, "outside")
	for _, d := range []string{filepath.Join(wsDir, "memory"), filepath.Join(wsDir, ".git"), filepath.Join(wsDir, ".hidden_dir"), filepath.Join(wsDir, ".pebble"), sharedDir, outsideDir} {
		tbMustf(t, os.MkdirAll(d, 0o755), "mkdir %s: %v", d)
	}
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "AGENTS.md"), []byte("# Helper\nHello"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "memory", "notes.md"), []byte("## Notes\n- item"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, ".env"), []byte("SECRET=123"), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, ".pebble", "context.json"), []byte(`{"version":1,"apiToken":"secret-token"}`), 0o600))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, ".gitignore"), []byte("*.tmp\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(sharedDir, "USER.md"), []byte("# Shared User"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("outside"), 0o644))
	tbMust(t, os.Symlink(sharedDir, filepath.Join(wsDir, "_shared")))
	tbMust(t, os.Symlink(filepath.Join(outsideDir, "secret.txt"), filepath.Join(wsDir, "escape.txt")))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "big.txt"), []byte(strings.Repeat("a", 128)), 0o644))
	h := &Hub{subs: make(map[uint64]chan Event), lanes: map[string]*botLane{"helper": {bot: config.BotConfig{ID: "helper", Name: "Helper", Workspace: wsDir}}}}
	return h, wsDir, outsideDir
}
func TestListWorkspaceFilesAndSandbox(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)
	res, err := h.ListWorkspaceFiles("helper", "", false)
	tbFailIf(t, err != nil, "ListWorkspaceFiles: %v", err)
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
	tbFailIf(t, err != nil, "ListWorkspaceFiles(showHidden): %v", err)
	hiddenNames := make(map[string]bool)
	for _, e := range resHidden.Entries {
		hiddenNames[e.Name] = true
	}
	tbLazyF(t, !hiddenNames[".gitignore"] || !hiddenNames[".hidden_dir"], "expected hidden non-secret files when showHidden=true, got %+v", func() []any { return []any{resHidden.Entries} })
	tbLazyF(t, hiddenNames[".env"] || hiddenNames[".pebble"] || hiddenNames["escape.txt"], "expected .env, .pebble, and escape.txt to remain blocked, got %+v", func() []any { return []any{resHidden.Entries} })
	sharedRes, err := h.ListWorkspaceFiles("helper", "_shared", false)
	tbFailIf(t, err != nil, "ListWorkspaceFiles(_shared): %v", err)
	tbLazyF(t, len(sharedRes.Entries) != 1 || sharedRes.Entries[0].Name != "USER.md" || !sharedRes.Entries[0].IsShared, "unexpected _shared entries: %+v", func() []any { return []any{sharedRes.Entries} })
	for _, bad := range []string{"../outside", "memory/../../outside", "/etc/passwd", ".env", ".pebble", ".pebble/context.json", "memory/.pebble/context.json", "escape.txt"} {
		if _, _, _, err := h.ResolveWorkspacePath("helper", bad); err == nil {
			t.Fatalf("expected error for blocked path %q", bad)
		}
	}
	tbFailIf(t, tbDrop1(h.ListWorkspaceFiles("helper", ".pebble", true)) == nil, "expected ListWorkspaceFiles(.pebble) to be blocked")
	tbFailIf(t, tbDrop1(h.ReadWorkspaceFile("helper", ".pebble/context.json", 0)) == nil, "expected ReadWorkspaceFile(.pebble/context.json) to be blocked")
}
func TestReadWorkspaceFileAndOpenStage(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)
	md, err := h.ReadWorkspaceFile("helper", "memory/notes.md", 0)
	tbFailIf(t, err != nil, "ReadWorkspaceFile markdown: %v", err)
	tbFailIf(t, md.Kind != "markdown" || !strings.Contains(md.Content, "Notes"), "unexpected markdown result: %+v", md)
	bin, err := h.ReadWorkspaceFile("helper", "bin.dat", 0)
	tbFailIf(t, err != nil, "ReadWorkspaceFile binary: %v", err)
	tbFailIf(t, bin.Kind != "binary" || bin.Content != "", "unexpected binary result: %+v", bin)
	trunc, err := h.ReadWorkspaceFile("helper", "big.txt", 32)
	tbFailIf(t, err != nil, "ReadWorkspaceFile truncated: %v", err)
	tbFailIf(t, trunc.Kind != "text" || !trunc.Truncated || len(trunc.Content) != 32, "unexpected truncated result: %+v", trunc)
	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)
	st, err := h.OpenBotStage("helper", StageOpenPayload{Kind: "files", Path: "_shared/USER.md"})
	tbFailIf(t, err != nil, "OpenBotStage: %v", err)
	tbFailIf(t, st.Path != "_shared/USER.md" || st.Title != "USER.md", "unexpected stage payload: %+v", st)
	evt := <-ch
	tbFailIf(t, evt.Type != "stage_open" || evt.BotID != "helper", "unexpected broadcast event: %+v", evt)
	fileSt, err := h.OpenBotStage("helper", StageOpenPayload{Kind: "file", Path: "memory/notes.md", AutoOpen: true})
	tbFailIf(t, err != nil, "OpenBotStage file: %v", err)
	tbFailIf(t, fileSt.ID != "file:memory/notes.md" || fileSt.Title != "notes.md" || fileSt.Subtitle != "memory/notes.md" || !fileSt.AutoOpen, "unexpected file stage payload: %+v", fileSt)
	deskSt, err := h.OpenBotStage("helper", StageOpenPayload{Kind: "desktop", Silent: true})
	tbFailIf(t, err != nil, "OpenBotStage desktop: %v", err)
	wantSelfTarget := "host:" + h.HostID()
	tbFailIf(t, deskSt.ID != "desktop:"+wantSelfTarget || deskSt.Target != wantSelfTarget, "unexpected desktop stage payload: %+v", deskSt)
	browserSt, err := h.OpenBotStage("helper", StageOpenPayload{Kind: "browser", Title: "Docs", URL: "https://example.com"})
	tbFailIf(t, err != nil, "OpenBotStage browser: %v", err)
	tbFailIf(t, browserSt.Subtitle != "https://example.com", "unexpected browser stage payload: %+v", browserSt)
	latest := h.getBotLatestStage("helper")
	tbFailIf(t, latest == nil || latest.Kind != "browser" || latest.URL != "https://example.com", "unexpected latest stage cached on hub: %+v", latest)
	if statuses, err := h.Status("helper"); err != nil || len(statuses) != 1 || statuses[0].LatestStage == nil || statuses[0].LatestStage.Kind != "browser" {
		t.Fatalf("expected BotStatus.LatestStage to be populated, got %+v (err=%v)", statuses, err)
	}
}
func TestOpenBotStageTask(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "state.db"))
	tbMust(t, err)
	defer store.Close()
	h, _, _ := newWorkspaceTestHub(t)
	h.store, h.lanes["other"] = store, &botLane{bot: config.BotConfig{ID: "other", Name: "Other"}}
	tbMust(t, tbDrop1(store.CreateBotTask(state.BotTask{ID: "tsk_alpha", BotID: "helper", Kind: state.TaskKindWorker, Title: "Inspect codebase", Prompt: "Analyze stage tabs", Status: state.TaskStatusRunning, DeviceID: "mac-mini", Harness: "claude", Delivery: state.TaskDeliveryReceipt, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})))
	tbFailIf(t, tbDrop1(h.OpenBotStage("other", StageOpenPayload{Kind: "task", TaskID: "tsk_alpha"})) == nil, "expected error opening another bot's task on stage")
	h.lanes["helper"].turnMu.Lock()
	h.lanes["helper"].activeSessionID, h.lanes["helper"].activeTurn = "sess_stage", 4
	h.lanes["helper"].turnMu.Unlock()
	out, err := h.OpenBotStage("helper", StageOpenPayload{Kind: "task", TaskID: "tsk_alpha"})
	tbFailIf(t, err != nil, "OpenBotStage task: %v", err)
	tbFailIf(t, out.ID != "task:tsk_alpha" || out.TaskID != "tsk_alpha" || out.Title != "Inspect codebase", "unexpected task stage output: %+v", out)
	tbLazyF(t, !strings.Contains(out.Subtitle, "mac-mini") || !strings.Contains(out.Subtitle, "running"), "expected task metadata in subtitle, got %q", func() []any { return []any{out.Subtitle} })
	statuses, err := h.Status("helper")
	tbFailIf(t, err != nil || len(statuses) != 1 || statuses[0].LatestStage == nil, "expected latestStage in BotStatus, got %+v err=%v", statuses, err)
	tbFailIf(t, statuses[0].LatestStage.Kind != "task" || statuses[0].LatestStage.TaskID != "tsk_alpha", "unexpected LatestStage: %+v", statuses[0].LatestStage)
	msgs, err := store.ListMessages("helper", 10)
	tbFailIf(t, err != nil || len(msgs) != 1 || msgs[0].Stage == nil || msgs[0].Stage.TaskID != "tsk_alpha", "expected stage jump card message with taskId, got %+v err=%v", msgs, err)
	tbFailIf(t, msgs[0].SessionID != "sess_stage" || msgs[0].Turn != 4, "expected stage message to inherit active session/turn, got session=%q turn=%d", msgs[0].SessionID, msgs[0].Turn)
}
func TestOpenBotStageDesktopInheritsActiveTarget(t *testing.T) {
	t.Parallel()
	h, _, _ := newWorkspaceTestHub(t)
	out := tbVal(h.OpenBotStage("helper", StageOpenPayload{Kind: "desktop"}))(t, "OpenBotStage desktop default: %v")
	wantSelfTarget := "host:" + h.HostID()
	tbFailIf(t, out.Target != wantSelfTarget, "expected default desktop stage target %s, got %q", wantSelfTarget, out.Target)
	outExplicit := tbVal(h.OpenBotStage("helper", StageOpenPayload{Kind: "desktop", Target: wantSelfTarget}))(t, "OpenBotStage desktop self host: %v")
	tbFailIf(t, outExplicit.Target != wantSelfTarget, "expected self host target preserved, got %q", outExplicit.Target)
}
