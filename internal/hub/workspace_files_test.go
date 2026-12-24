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
func TestReadWorkspaceFileRichClassificationAndLoadFull(t *testing.T) {
	t.Parallel()
	h, wsDir, _ := newWorkspaceTestHub(t)

	cases := []struct {
		rel      string
		data     []byte
		wantKind string
		wantLang string
		empty    bool
	}{
		{"icon.png", []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "image", "", true},
		{"photo.avif", []byte{0x00, 0x00, 0x00, 0x1c, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f'}, "image", "", true},
		{"vector.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "svg", "svg", false},
		{"guide.markdown", []byte("# Guide\n"), "markdown", "markdown", false},
		{"page.html", []byte("<h1>Hello</h1>"), "html", "html", false},
		{"legacy.htm", []byte("<p>Hi</p>"), "html", "html", false},
		{"data.csv", []byte("a,b\n1,2\n"), "csv", "csv", false},
		{"data.tsv", []byte("a\tb\n1\t2\n"), "csv", "tsv", false},
		{"change.diff", []byte("--- a\n+++ b\n@@ -1 +1 @@\n-old\n+new\n"), "diff", "diff", false},
		{"fix.patch", []byte("diff --git a/x b/x\n"), "diff", "diff", false},
		{"doc.pdf", []byte("%PDF-1.4\n\x00binary"), "pdf", "", true},
		{"track.mp3", []byte{0x49, 0x44, 0x33, 0x03, 0x00}, "audio", "", true},
		{"clip.wav", []byte("RIFF\x00\x00\x00\x00WAVE"), "audio", "", true},
		{"voice.opus", []byte("OggS\x00\x02"), "audio", "", true},
		{"movie.mp4", []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, "video", "", true},
		{"demo.webm", []byte{0x1a, 0x45, 0xdf, 0xa3}, "video", "", true},
		{"main.py", []byte("print('hi')\n"), "code", "python", false},
		{"main.go", []byte("package main\n"), "code", "go", false},
		{"app.ts", []byte("export const x: number = 1;\n"), "code", "typescript", false},
		{"comp.tsx", []byte("export const C = () => <div />;\n"), "code", "tsx", false},
		{"index.mjs", []byte("export default 1;\n"), "code", "javascript", false},
		{"view.jsx", []byte("export const V = () => <span />;\n"), "code", "jsx", false},
		{"app.swift", []byte("import Foundation\n"), "code", "swift", false},
		{"main.kt", []byte("fun main() {}\n"), "code", "kotlin", false},
		{"lib.rs", []byte("pub fn f() {}\n"), "code", "rust", false},
		{"cfg.json", []byte(`{"ok":true}`), "code", "json", false},
		{"cfg.yaml", []byte("ok: true\n"), "code", "yaml", false},
		{"cfg.toml", []byte("ok = true\n"), "code", "toml", false},
		{"query.sql", []byte("SELECT 1;\n"), "code", "sql", false},
		{"style.css", []byte("body { color: black; }\n"), "code", "css", false},
		{"Dockerfile", []byte("FROM alpine:3.20\n"), "code", "dockerfile", false},
		{"Makefile", []byte("all:\n\t@echo ok\n"), "code", "makefile", false},
		{"CMakeLists.txt", []byte("cmake_minimum_required(VERSION 3.20)\n"), "code", "cmake", false},
		{"Gemfile", []byte("source 'https://rubygems.org'\n"), "code", "ruby", false},
		{"Justfile", []byte("default:\n\techo hi\n"), "code", "just", false},
		{"run_py", []byte("#!/usr/bin/env python3\nprint('ok')\n"), "code", "python", false},
		{"run_sh", []byte("#!/bin/bash\necho ok\n"), "code", "bash", false},
		{"run_js", []byte("#!/usr/bin/env node\nconsole.log('ok')\n"), "code", "javascript", false},
		{"plain.txt", []byte("just plain notes\n"), "text", "", false},
	}

	for _, tc := range cases {
		tbMust(t, os.WriteFile(filepath.Join(wsDir, tc.rel), tc.data, 0o644))
		res, err := h.ReadWorkspaceFile("helper", tc.rel, 0)
		tbFailIf(t, err != nil, "ReadWorkspaceFile(%s): %v", tc.rel, err)
		tbFailIf(t, res.Kind != tc.wantKind || res.Language != tc.wantLang, "ReadWorkspaceFile(%s): got kind=%q lang=%q, want kind=%q lang=%q", tc.rel, res.Kind, res.Language, tc.wantKind, tc.wantLang)
		if tc.empty {
			tbFailIf(t, res.Content != "" || res.Truncated, "ReadWorkspaceFile(%s): expected empty non-truncated content, got len=%d truncated=%v", tc.rel, len(res.Content), res.Truncated)
		} else {
			tbFailIf(t, res.Content != string(tc.data), "ReadWorkspaceFile(%s): content mismatch", tc.rel)
		}
	}

	// Verify load-full-file up to 4 MB hard cap.
	largeSize := 600 * 1024
	largeData := strings.Repeat("x", largeSize)
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "large.txt"), []byte(largeData), 0o644))
	defRes, err := h.ReadWorkspaceFile("helper", "large.txt", 0)
	tbFailIf(t, err != nil, "ReadWorkspaceFile(large default): %v", err)
	tbFailIf(t, !defRes.Truncated || len(defRes.Content) != defaultWorkspaceFileMaxBytes, "expected default truncation at %d, got len=%d truncated=%v", defaultWorkspaceFileMaxBytes, len(defRes.Content), defRes.Truncated)

	fullRes, err := h.ReadWorkspaceFile("helper", "large.txt", 4*1024*1024)
	tbFailIf(t, err != nil, "ReadWorkspaceFile(large full): %v", err)
	tbFailIf(t, fullRes.Truncated || len(fullRes.Content) != largeSize, "expected full 600KB content without truncation, got len=%d truncated=%v", len(fullRes.Content), fullRes.Truncated)
}

func BenchmarkReadWorkspaceFile(b *testing.B) {
	root := b.TempDir()
	wsDir := filepath.Join(root, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		b.Fatal(err)
	}
	line := "export function computeItem(index: number, label: string): string { return `${index}:${label}`; }\n"
	size4MB := 4 * 1024 * 1024
	data4MB := strings.Repeat(line, size4MB/len(line)+1)[:size4MB]
	if err := os.WriteFile(filepath.Join(wsDir, "large.ts"), []byte(data4MB), 0o644); err != nil {
		b.Fatal(err)
	}
	// Truncated UTF-8 tail test (slightly over 4 MB with multi-byte tail)
	if err := os.WriteFile(filepath.Join(wsDir, "trunc.ts"), []byte(data4MB+"extra"), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "photo.png"), append([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 1024*1024)...), 0o644); err != nil {
		b.Fatal(err)
	}
	h := &Hub{
		subs:  make(map[uint64]chan Event),
		lanes: map[string]*botLane{"helper": {bot: config.BotConfig{ID: "helper", Name: "Helper", Workspace: wsDir}}},
	}
	b.Run("4MB_full", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(size4MB))
		for i := 0; i < b.N; i++ {
			res, err := h.ReadWorkspaceFile("helper", "large.ts", hardWorkspaceFileMaxBytes)
			if err != nil || len(res.Content) != size4MB {
				b.Fatalf("unexpected result: err=%v len=%d", err, len(res.Content))
			}
		}
	})
	b.Run("4MB_truncated", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(size4MB))
		for i := 0; i < b.N; i++ {
			res, err := h.ReadWorkspaceFile("helper", "trunc.ts", hardWorkspaceFileMaxBytes)
			if err != nil || !res.Truncated {
				b.Fatalf("unexpected result: err=%v trunc=%v", err, res.Truncated)
			}
		}
	})
	b.Run("1MB_image", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			res, err := h.ReadWorkspaceFile("helper", "photo.png", hardWorkspaceFileMaxBytes)
			if err != nil || res.Kind != "image" {
				b.Fatalf("unexpected result: err=%v kind=%s", err, res.Kind)
			}
		}
	})
}
