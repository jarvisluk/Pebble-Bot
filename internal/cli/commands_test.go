package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIBotCommandsAndPartialUpdate(t *testing.T) {
	var gotPatch map[string]any
	var gotCreate map[string]any
	var gotMessage map[string]any
	var gotDeletePath string

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-ws" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots":
			_, _ = w.Write([]byte(`{"bots":[{"id":"assistant","name":"Assistant"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant":
			_, _ = w.Write([]byte(`{"id":"assistant","name":"Assistant","instructions":"# Assistant"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots":
			_ = json.NewDecoder(r.Body).Decode(&gotCreate)
			_, _ = w.Write([]byte(`{"id":"writer","name":"Writer"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/bots/assistant":
			_ = json.NewDecoder(r.Body).Decode(&gotPatch)
			_, _ = w.Write([]byte(`{"id":"assistant","name":"Jarvis"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/bots/writer":
			gotDeletePath = r.URL.Path
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/writer/message":
			_ = json.NewDecoder(r.Body).Decode(&gotMessage)
			_, _ = w.Write([]byte(`{"botId":"writer","text":"ack"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	// Simulate an opencode workspace with no per-turn env vars set (primary pebble MCP config).
	ws := t.TempDir()
	ocDoc := map[string]any{
		"mcp": map[string]any{
			"servers": map[string]any{
				"pebble": map[string]any{
					"type":        "local",
					"command":     []string{"/usr/local/bin/pebble", "mcp", "--hub-url", api.URL, "--bot-id", "assistant"},
					"environment": map[string]string{"PEBBLE_API_TOKEN": "tok-ws"},
				},
			},
		},
	}
	ocBytes, _ := json.Marshal(ocDoc)
	if err := os.WriteFile(filepath.Join(ws, "opencode.json"), ocBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"), []byte("# Jarvis\nBe concise.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, ws, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if out, errOut, code := run("bot", "list"); code != 0 || !strings.Contains(out, "Assistant") {
		t.Fatalf("bot list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("bot", "get"); code != 0 || !strings.Contains(out, "# Assistant") {
		t.Fatalf("bot get failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, errOut, code := run("bot", "create", "--id", "writer", "--name", "Writer", "--harness", "agy", "--desktop-target", "virtual:writer", "--browser-mode", "isolated"); code != 0 {
		t.Fatalf("bot create failed: code=%d err=%s", code, errOut)
	}
	if gotCreate["harness"] != "agy" || gotCreate["id"] != "writer" || gotCreate["desktopTarget"] != "virtual:writer" || gotCreate["browserMode"] != "isolated" {
		t.Fatalf("unexpected create payload: %#v", gotCreate)
	}

	// Update only name and instructions-file; description/model/harness must not be sent.
	if _, errOut, code := run("bot", "update", "--name", "Jarvis", "--instructions-file", "AGENTS.md", "--desktop-target", "macbook", "--browser-mode", "attach"); code != 0 {
		t.Fatalf("bot update failed: code=%d err=%s", code, errOut)
	}
	if gotPatch["name"] != "Jarvis" || gotPatch["instructions"] != "# Jarvis\nBe concise.\n" || gotPatch["desktopTarget"] != "macbook" || gotPatch["browserMode"] != "attach" {
		t.Fatalf("unexpected patch payload: %#v", gotPatch)
	}
	if _, hasModel := gotPatch["model"]; hasModel {
		t.Fatalf("did not expect model in partial patch: %#v", gotPatch)
	}
	if _, hasDesc := gotPatch["description"]; hasDesc {
		t.Fatalf("did not expect description in partial patch: %#v", gotPatch)
	}

	t.Setenv("PEBBLE_HOP", "2")
	if out, errOut, code := run("bot", "message", "writer", "hello", "world"); code != 0 || !strings.Contains(out, "ack") {
		t.Fatalf("bot message failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotMessage["fromBotId"] != "assistant" || gotMessage["message"] != "hello world" || gotMessage["hop"] != float64(2) {
		t.Fatalf("unexpected message payload: %#v", gotMessage)
	}

	if _, errOut, code := run("bot", "delete", "--id", "writer"); code != 0 || gotDeletePath != "/api/bots/writer" {
		t.Fatalf("bot delete failed: code=%d path=%s err=%s", code, gotDeletePath, errOut)
	}
}

func TestCLISessionRoutineNodeDesktopAndAgyDiscovery(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-agy" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions":
			_, _ = w.Write([]byte(`{"sessions":[{"sessionId":"ses_1"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions/previous":
			_, _ = w.Write([]byte(`{"session":{"sessionId":"ses_prev"},"messages":[{"text":"old"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/coder/rotate":
			_, _ = w.Write([]byte(`{"deferred":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coder/routines":
			_, _ = w.Write([]byte(`{"routines":[{"id":"r1","name":"Check"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/coder/routines" && r.URL.Query().Get("upsert") == "1":
			_, _ = w.Write([]byte(`{"id":"r1","name":"Check","enabled":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/coder/routines/r1/run":
			_, _ = w.Write([]byte(`{"status":"ok","output":"ran"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/bots/coder/routines/r1":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"id":"mac"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"nodeId":"mac","ok":true,"exitCode":0,"output":"uname-ok"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/task":
			_, _ = w.Write([]byte(`{"ok":true,"text":"gui-done"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/request":
			_, _ = w.Write([]byte(`{"ok":true,"note":"resumed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	agyDoc := map[string]any{
		"mcpServers": map[string]any{
			"pebble": map[string]any{
				"command": "/usr/local/bin/pebble",
				"args":    []string{"mcp", "--hub-url=" + api.URL, "--bot-id=coder"},
				"env":     map[string]string{"PEBBLE_API_TOKEN": "tok-agy"},
			},
		},
	}
	b, _ := json.Marshal(agyDoc)
	if err := os.WriteFile(filepath.Join(ws, ".agents", "mcp_config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"session", "list"}, "ses_1"},
		{[]string{"session", "recall", "--tail", "5"}, "old"},
		{[]string{"session", "rotate", "--handoff", "bye"}, `"deferred": true`},
		{[]string{"routine", "list"}, "Check"},
		{[]string{"routine", "upsert", "--name", "Check", "--daily-at", "09:00", "--prompt", "hi"}, `"enabled": true`},
		{[]string{"routine", "run", "--id", "r1"}, "ran"},
		{[]string{"routine", "delete", "--id", "r1"}, `"ok": true`},
		{[]string{"node", "list"}, "mac"},
		{[]string{"node", "exec", "--command", "uname"}, "uname-ok"},
		{[]string{"node", "file", "--op", "read", "--path", "~/a.txt"}, "uname-ok"},
		{[]string{"desktop", "task", "--goal", "open Safari"}, "gui-done"},
		{[]string{"desktop", "takeover", "--reason", "scan QR"}, "resumed"},
	}

	for _, tc := range cases {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), tc.args, ws, &out, &errBuf)
		if code != 0 || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("command %v failed: code=%d want=%q out=%s err=%s", tc.args, code, tc.want, out.String(), errBuf.String())
		}
	}

	// computer_use role blocks nested desktop task (both PEBBLE_MCP_ROLE and legacy BOT_HUB_MCP_ROLE).
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	var out, errBuf bytes.Buffer
	if code := runCommand(context.Background(), []string{"desktop", "task", "--goal", "nested"}, ws, &out, &errBuf); code == 0 {
		t.Fatalf("expected computer_use role to reject nested desktop task")
	}

	// Backward compatibility: legacy BOT_HUB_URL / BOT_HUB_BOT_ID / BOT_HUB_API_TOKEN and servers["bot-hub"] fallback still work.
	legacyWS := t.TempDir()
	legacyOC := `{"mcp":{"servers":{"bot-hub":{"type":"local","command":["/usr/local/bin/bot-hub","mcp","--hub-url","` + api.URL + `","--bot-id","coder"],"environment":{"BOT_HUB_API_TOKEN":"tok-agy"}}}}}`
	if err := os.WriteFile(filepath.Join(legacyWS, "opencode.json"), []byte(legacyOC), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PEBBLE_MCP_ROLE", "")
	var legacyOut, legacyErr bytes.Buffer
	if code := runCommand(context.Background(), []string{"routine", "list"}, legacyWS, &legacyOut, &legacyErr); code != 0 || !strings.Contains(legacyOut.String(), "Check") {
		t.Fatalf("expected legacy bot-hub opencode.json fallback to work, got code=%d out=%s err=%s", code, legacyOut.String(), legacyErr.String())
	}
}

func TestCLISettingsAndGuardrails(t *testing.T) {
	var (
		gotSettingsGetQuery string
		gotModelsQuery      string
		gotSettingsPatch    map[string]any
		gotSettingsQuery    string
		gotBotPatch         map[string]any
		gotBotPatchQuery    string
		gotBotCreateQuery   string
		gotDeletedBotPath   string
	)

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-settings" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/coder":
			_, _ = w.Write([]byte(`{"id":"coder","harness":"claude"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots":
			gotBotCreateQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"id":"newbot","name":"NewBot"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/bots/coder":
			gotBotPatchQuery = r.URL.RawQuery
			gotBotPatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotBotPatch)
			_, _ = w.Write([]byte(`{"id":"coder","model":"m1"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/bots/"):
			gotDeletedBotPath = r.URL.Path
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/settings":
			gotSettingsGetQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"defaultHarness":"opencode","defaultModel":"m1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/models":
			gotModelsQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"models":["sonnet","opus"]}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/settings":
			gotSettingsQuery = r.URL.RawQuery
			gotSettingsPatch = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotSettingsPatch)
			_, _ = w.Write([]byte(`{"dryRun":true,"valid":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/desktop/targets":
			_, _ = w.Write([]byte(`{"targets":[{"id":"local","name":"本机桌面"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	mcpDoc := map[string]any{
		"mcpServers": map[string]any{
			"pebble": map[string]any{
				"command": "/usr/local/bin/pebble",
				"args":    []string{"mcp", "--hub-url=" + api.URL, "--bot-id=coder"},
				"env":     map[string]string{"PEBBLE_API_TOKEN": "tok-settings"},
			},
		},
	}
	b, _ := json.Marshal(mcpDoc)
	if err := os.WriteFile(filepath.Join(ws, ".agents", "mcp_config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	userMDPath := filepath.Join(ws, "user-prefs.md")
	if err := os.WriteFile(userMDPath, []byte("# Prefs\nConcise.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, ws, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// settings get & --fresh
	if out, errOut, code := run("settings", "get"); code != 0 || !strings.Contains(out, `"defaultHarness": "opencode"`) || gotSettingsGetQuery != "" {
		t.Fatalf("settings get failed: code=%d query=%q out=%s err=%s", code, gotSettingsGetQuery, out, errOut)
	}
	if _, errOut, code := run("settings", "get", "--fresh"); code != 0 || gotSettingsGetQuery != "fresh=1" {
		t.Fatalf("settings get --fresh failed: code=%d query=%q err=%s", code, gotSettingsGetQuery, errOut)
	}

	// settings models auto-detects current bot harness ("claude"), plus explicit --harness.
	if out, errOut, code := run("settings", "models"); code != 0 || !strings.Contains(out, `"harness": "claude"`) || !strings.Contains(out, `"sonnet"`) || gotModelsQuery != "harness=claude" {
		t.Fatalf("settings models auto failed: code=%d query=%q out=%s err=%s", code, gotModelsQuery, out, errOut)
	}
	if out, errOut, code := run("settings", "models", "--harness", "opencode"); code != 0 || !strings.Contains(out, `"harness": "opencode"`) || gotModelsQuery != "harness=opencode" {
		t.Fatalf("settings models explicit failed: code=%d query=%q out=%s err=%s", code, gotModelsQuery, out, errOut)
	}

	// settings set flags, defaultModelsPatch, --shared-user-md-file, --dry-run, --force.
	if _, errOut, code := run(
		"settings", "set",
		"--default-harness", "opencode",
		"--default-model", "m1",
		"--harness-model", "opencode=m2",
		"--clear-harness-model", "claude",
		"--desktop-harness", "opencode",
		"--desktop-model", "m-fast",
		"--shared-user-md-file", "user-prefs.md",
		"--dry-run",
	); code != 0 {
		t.Fatalf("settings set failed: code=%d err=%s", code, errOut)
	}
	if gotSettingsQuery != "dryRun=1&validate=1" {
		t.Fatalf("unexpected settings query: %q", gotSettingsQuery)
	}
	if gotSettingsPatch["defaultHarness"] != "opencode" || gotSettingsPatch["defaultModel"] != "m1" ||
		gotSettingsPatch["desktopHarness"] != "opencode" || gotSettingsPatch["desktopModel"] != "m-fast" ||
		gotSettingsPatch["sharedUserMd"] != "# Prefs\nConcise.\n" {
		t.Fatalf("unexpected settings patch payload: %#v", gotSettingsPatch)
	}
	patchMap, _ := gotSettingsPatch["defaultModelsPatch"].(map[string]any)
	if patchMap["opencode"] != "m2" || patchMap["claude"] != "" {
		t.Fatalf("unexpected defaultModelsPatch: %#v", gotSettingsPatch["defaultModelsPatch"])
	}

	// settings set clear flags & --force.
	if _, errOut, code := run(
		"settings", "set",
		"--clear-default-model",
		"--clear-desktop-harness",
		"--clear-desktop-model",
		"--force",
	); code != 0 {
		t.Fatalf("settings set clear failed: code=%d err=%s", code, errOut)
	}
	if gotSettingsQuery != "" || gotSettingsPatch["defaultModel"] != "" || gotSettingsPatch["desktopHarness"] != "" || gotSettingsPatch["desktopModel"] != "" {
		t.Fatalf("unexpected clear settings payload/query: query=%q payload=%#v", gotSettingsQuery, gotSettingsPatch)
	}

	// settings set rejects empty values and conflicting flags.
	badSettingsCases := [][]string{
		{"settings", "set"},
		{"settings", "set", "--default-harness", ""},
		{"settings", "set", "--default-model", ""},
		{"settings", "set", "--default-model", "m1", "--clear-default-model"},
		{"settings", "set", "--harness-model", "opencode="},
		{"settings", "set", "--harness-model", "opencode=m1", "--clear-harness-model", "opencode"},
		{"settings", "set", "--desktop-model", ""},
		{"settings", "set", "--desktop-model", "m1", "--clear-desktop-model"},
	}
	for _, tc := range badSettingsCases {
		if _, _, code := run(tc...); code == 0 {
			t.Fatalf("expected %v to fail", tc)
		}
	}

	// bot create validate vs --force.
	if _, errOut, code := run("bot", "create", "--id", "b1", "--name", "B1"); code != 0 || gotBotCreateQuery != "validate=1" {
		t.Fatalf("bot create validate failed: code=%d query=%q err=%s", code, gotBotCreateQuery, errOut)
	}
	if _, errOut, code := run("bot", "create", "--id", "b1", "--name", "B1", "--force"); code != 0 || gotBotCreateQuery != "" {
		t.Fatalf("bot create --force failed: code=%d query=%q err=%s", code, gotBotCreateQuery, errOut)
	}

	// bot update --inherit-model, --dry-run, --force, and conflict guard.
	if _, errOut, code := run("bot", "update", "--inherit-model"); code != 0 || gotBotPatch["model"] != "" || gotBotPatchQuery != "validate=1" {
		t.Fatalf("bot update --inherit-model failed: code=%d query=%q patch=%#v err=%s", code, gotBotPatchQuery, gotBotPatch, errOut)
	}
	if _, errOut, code := run("bot", "update", "--model", "m2", "--dry-run", "--force"); code != 0 || gotBotPatchQuery != "dryRun=1" {
		t.Fatalf("bot update --dry-run --force failed: code=%d query=%q err=%s", code, gotBotPatchQuery, errOut)
	}
	if _, _, code := run("bot", "update", "--inherit-model", "--model", "m1"); code == 0 {
		t.Fatalf("expected --inherit-model with non-empty --model to fail")
	}

	// bot delete self-protection guard.
	if _, errOut, code := run("bot", "delete", "--id", "coder"); code == 0 || !strings.Contains(errOut, "--confirm-self") {
		t.Fatalf("expected self-delete refusal with --confirm-self hint, got code=%d err=%s", code, errOut)
	}
	if _, errOut, code := run("bot", "delete", "--id", "coder", "--confirm-self"); code != 0 || gotDeletedBotPath != "/api/bots/coder" {
		t.Fatalf("expected self-delete with --confirm-self to succeed, got code=%d path=%q err=%s", code, gotDeletedBotPath, errOut)
	}

	// desktop targets.
	if out, errOut, code := run("desktop", "targets"); code != 0 || !strings.Contains(out, `"id": "local"`) {
		t.Fatalf("desktop targets failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// computer_use role blocks mutating bot/settings commands.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	for _, tc := range [][]string{
		{"bot", "create", "--id", "x", "--name", "X"},
		{"bot", "update", "--name", "X"},
		{"bot", "delete", "--id", "other"},
		{"settings", "set", "--default-model", "m1"},
	} {
		if _, _, code := run(tc...); code == 0 {
			t.Fatalf("expected computer_use role to block %v", tc)
		}
	}
}

func TestCLIMemoryCommands(t *testing.T) {
	var (
		gotSearchQuery string
		gotGetPath     string
		gotGetQuery    string
		gotSaveBody    map[string]any
		gotDeletePath  string
		gotDeleteQuery string
		gotStatusQuery string
		gotDreamBody   map[string]any
		gotImportBody  map[string]any
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-mem" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/memory":
			gotSearchQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"backend":"pebble","installed":true,"available":true,"items":[{"id":"mem_1","title":"Note"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/memory/status":
			gotStatusQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"backend":"pebble","docCount":3,"chunkCount":5}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/memory/"):
			gotGetPath = r.URL.Path
			gotGetQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"path":"coder/memory/items/note-1.md","content":"hello"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/memory":
			gotSaveBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotSaveBody)
			_, _ = w.Write([]byte(`{"ok":true,"id":"mem_2","item":{"id":"mem_2"}}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/memory/"):
			gotDeletePath = r.URL.Path
			gotDeleteQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"ok":true,"id":"mem_1","action":"archived"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/memory/dream":
			gotDreamBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotDreamBody)
			_, _ = w.Write([]byte(`{"ok":true,"results":[{"botId":"coder","summary":"clean"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/memory/reindex":
			_, _ = w.Write([]byte(`{"ok":true,"docsIndexed":4,"chunksIndexed":9}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/memory/import/magpie":
			gotImportBody = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotImportBody)
			_, _ = w.Write([]byte(`{"ok":true,"imported":2,"skipped":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ws := t.TempDir()
	ocDoc := map[string]any{
		"mcp": map[string]any{
			"servers": map[string]any{
				"pebble": map[string]any{
					"type":        "local",
					"command":     []string{"/usr/local/bin/pebble", "mcp", "--hub-url", api.URL, "--bot-id", "coder"},
					"environment": map[string]string{"PEBBLE_API_TOKEN": "tok-mem"},
				},
			},
		},
	}
	ocBytes, _ := json.Marshal(ocDoc)
	if err := os.WriteFile(filepath.Join(ws, "opencode.json"), ocBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, ws, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if out, errOut, code := run("memory", "search", "--query", "deploy", "--tags", "ops,ci", "--include-sessions", "--limit", "5"); code != 0 || !strings.Contains(out, `"mem_1"`) {
		t.Fatalf("memory search failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(gotSearchQuery, "callerBotId=coder") || !strings.Contains(gotSearchQuery, "includeSessions=1") {
		t.Fatalf("unexpected search query: %q", gotSearchQuery)
	}
	if out, errOut, code := run("memory", "list", "--scope", "bot"); code != 0 || !strings.Contains(out, `"backend": "pebble"`) {
		t.Fatalf("memory list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(gotSearchQuery, "botId=coder") {
		t.Fatalf("expected auto-resolved botId=coder in list query, got %q", gotSearchQuery)
	}
	if out, errOut, code := run("memory", "get", "--id", "mem_1", "--start-line", "1", "--end-line", "10"); code != 0 || !strings.Contains(out, `"hello"`) {
		t.Fatalf("memory get failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotGetPath != "/api/memory/mem_1" || !strings.Contains(gotGetQuery, "startLine=1") {
		t.Fatalf("unexpected get request: %q %q", gotGetPath, gotGetQuery)
	}
	if out, errOut, code := run("memory", "save", "--title", "Rule", "--text", "Keep PRs small", "--kind", "rule", "--tags", "git", "--pin", "--supersedes", "mem_0"); code != 0 || !strings.Contains(out, `"mem_2"`) {
		t.Fatalf("memory save failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotSaveBody["botId"] != "coder" || gotSaveBody["scope"] != "bot" || gotSaveBody["supersedes"] != "mem_0" || gotSaveBody["pin"] != true {
		t.Fatalf("unexpected save body: %#v", gotSaveBody)
	}
	if out, errOut, code := run("memory", "forget", "--id", "mem_1", "--dismiss", "--reason", "outdated"); code != 0 || !strings.Contains(out, `"archived"`) {
		t.Fatalf("memory forget failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotDeletePath != "/api/memory/mem_1" || !strings.Contains(gotDeleteQuery, "dismiss=1") {
		t.Fatalf("unexpected forget request: %q %q", gotDeletePath, gotDeleteQuery)
	}
	if out, errOut, code := run("memory", "status", "--bot", "coder"); code != 0 || !strings.Contains(out, `"docCount": 3`) {
		t.Fatalf("memory status failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(gotStatusQuery, "callerBotId=coder") || !strings.Contains(gotStatusQuery, "botId=coder") {
		t.Fatalf("unexpected memory status query: %q", gotStatusQuery)
	}
	if out, errOut, code := run("memory", "dream", "--bot", "coder"); code != 0 || !strings.Contains(out, `"clean"`) {
		t.Fatalf("memory dream failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotDreamBody["botId"] != "coder" || gotDreamBody["force"] != true {
		t.Fatalf("unexpected dream body: %#v", gotDreamBody)
	}
	if out, errOut, code := run("memory", "reindex"); code != 0 || !strings.Contains(out, `"docsIndexed": 4`) {
		t.Fatalf("memory reindex failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("memory", "import-magpie", "--mode", "all", "--dry-run"); code != 0 || !strings.Contains(out, `"imported": 2`) {
		t.Fatalf("memory import-magpie failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotImportBody["mode"] != "all" || gotImportBody["dryRun"] != true {
		t.Fatalf("unexpected import body: %#v", gotImportBody)
	}

	// computer_use role blocks mutating memory commands.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	for _, tc := range [][]string{
		{"memory", "save", "--text", "x"},
		{"memory", "forget", "--id", "mem_1"},
		{"memory", "dream"},
		{"memory", "reindex"},
		{"memory", "import-magpie"},
	} {
		if _, _, code := run(tc...); code == 0 {
			t.Fatalf("expected computer_use role to block %v", tc)
		}
	}
}

func TestCLITaskCommands(t *testing.T) {
	var gotSpawn, gotSend, gotApprove, gotRollback map[string]any
	var gotCancelPath string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/tasks":
			_, _ = w.Write([]byte(`{"tasks":[{"id":"tsk_1","status":"running"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/tasks":
			_ = json.NewDecoder(r.Body).Decode(&gotSpawn)
			_, _ = w.Write([]byte(`{"id":"tsk_new","botId":"assistant","status":"queued"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1":
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"completed","output":"ok"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1/events":
			_, _ = w.Write([]byte(`{"events":[{"seq":1,"eventType":"status"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/tsk_1/diff":
			_, _ = w.Write([]byte(`{"taskId":"tsk_1","branch":"pebble/task-tsk_1","files":[{"path":"a.txt","status":"M"}],"patch":"diff"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/rollback":
			_ = json.NewDecoder(r.Body).Decode(&gotRollback)
			_, _ = w.Write([]byte(`{"taskId":"tsk_1","rolledBack":true,"removedWorktree":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/send":
			_ = json.NewDecoder(r.Body).Decode(&gotSend)
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"queued"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_1/cancel":
			gotCancelPath = r.URL.Path
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"cancelled"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/approvals/apr_9/reply":
			_ = json.NewDecoder(r.Body).Decode(&gotApprove)
			_, _ = w.Write([]byte(`{"ok":true,"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ws := t.TempDir()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		full := append([]string{args[0], args[1], "--hub-url", api.URL, "--bot-id", "assistant"}, args[2:]...)
		code := runCommand(context.Background(), full, ws, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if out, errOut, code := run("task", "list", "--kind", "worker"); code != 0 || !strings.Contains(out, "tsk_1") {
		t.Fatalf("task list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("task", "spawn", "--title", "Audit", "--delivery", "wake", "--device", "studio", "--workspace-id", "repo", "--isolation", "worktree", "--depends-on", "tsk_0", "--prompt", "run checks"); code != 0 || !strings.Contains(out, "tsk_new") {
		t.Fatalf("task spawn failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotSpawn["title"] != "Audit" || gotSpawn["delivery"] != "wake" || gotSpawn["prompt"] != "run checks" ||
		gotSpawn["deviceId"] != "studio" || gotSpawn["workspaceId"] != "repo" || gotSpawn["isolation"] != "worktree" {
		t.Fatalf("unexpected task spawn payload: %#v", gotSpawn)
	}
	if out, errOut, code := run("task", "get", "tsk_1"); code != 0 || !strings.Contains(out, "completed") {
		t.Fatalf("task get failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("task", "read", "tsk_1"); code != 0 || !strings.Contains(out, `"events"`) {
		t.Fatalf("task read failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, errOut, code := run("task", "send", "--id", "tsk_1", "--message", "continue"); code != 0 || gotSend["message"] != "continue" {
		t.Fatalf("task send failed: code=%d payload=%#v err=%s", code, gotSend, errOut)
	}
	if _, errOut, code := run("task", "cancel", "tsk_1"); code != 0 || gotCancelPath != "/api/tasks/tsk_1/cancel" {
		t.Fatalf("task cancel failed: code=%d path=%q err=%s", code, gotCancelPath, errOut)
	}
	// Bot-scoped task approve requires PEBBLE_COORDINATOR_CAN_APPROVE=1.
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	if _, errOut, code := run("task", "approve", "--id", "apr_9", "--decision", "allow_once"); code == 0 || !strings.Contains(errOut, "PEBBLE_COORDINATOR_CAN_APPROVE") {
		t.Fatalf("expected bot-scoped task approve without PEBBLE_COORDINATOR_CAN_APPROVE=1 to fail, got code=%d err=%s", code, errOut)
	}
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	if _, errOut, code := run("task", "approve", "--id", "apr_9", "--decision", "allow_once"); code != 0 || gotApprove["decision"] != "allow_once" || gotApprove["callerBotId"] != "assistant" {
		t.Fatalf("task approve failed: code=%d payload=%#v err=%s", code, gotApprove, errOut)
	}
	// Admin CLI (no bot ID) may approve without PEBBLE_COORDINATOR_CAN_APPROVE=1.
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "")
	{
		var out, errBuf bytes.Buffer
		gotApprove = map[string]any{}
		code := runCommand(context.Background(), []string{"task", "approve", "--hub-url", api.URL, "--id", "apr_9", "--decision", "allow_once"}, ws, &out, &errBuf)
		if code != 0 || gotApprove["decision"] != "allow_once" {
			t.Fatalf("admin task approve failed: code=%d payload=%#v err=%s", code, gotApprove, errBuf.String())
		}
		if _, hasCaller := gotApprove["callerBotId"]; hasCaller {
			t.Fatalf("did not expect callerBotId in admin task approve payload: %#v", gotApprove)
		}
	}
	if out, errOut, code := run("task", "diff", "tsk_1"); code != 0 || !strings.Contains(out, "pebble/task-tsk_1") {
		t.Fatalf("task diff failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("task", "rollback", "--id", "tsk_1", "--remove-worktree"); code != 0 || gotRollback["removeWorktree"] != true || !strings.Contains(out, "rolledBack") {
		t.Fatalf("task rollback failed: code=%d payload=%#v out=%s err=%s", code, gotRollback, out, errOut)
	}
}

func TestCLISessionSearchCacheAndSettingsSessionContext(t *testing.T) {
	var (
		gotProbe    map[string]any
		gotCancel   map[string]any
		gotDelete   map[string]any
		gotSettings   map[string]any
		gotHistURL    string
		gotStatsURL   string
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/bots/assistant/history":
			gotHistURL = r.URL.String()
			_, _ = w.Write([]byte(`{"query":"cache ttl","total":1,"returned":1,"hits":[{"messageId":"m1","excerpt":"cache ttl hit"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/cache-windows":
			_, _ = w.Write([]byte(`{"profiles":[{"profileKey":"claude::anthropic::claude-sonnet-4-5"}],"activeProbes":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/context-stats":
			gotStatsURL = r.URL.String()
			_, _ = w.Write([]byte(`{"days":7,"botId":"coder","totalCacheHitRate":0.8,"cacheHitCount":4,"cacheEvalCount":5,"rotationCount":1,"completedRotationCount":1,"avgFirstTurnContextTokens":12000,"totalSavedTokens":30000,"recentRotations":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/cache-windows/probe":
			_ = json.NewDecoder(r.Body).Decode(&gotProbe)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"profileKey":"pi::openrouter::claude-sonnet-4-5","phase":"smoke"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/cache-windows/probe/cancel":
			_ = json.NewDecoder(r.Body).Decode(&gotCancel)
			_, _ = w.Write([]byte(`{"cancelled":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/cache-windows/profile/delete":
			_ = json.NewDecoder(r.Body).Decode(&gotDelete)
			_, _ = w.Write([]byte(`{"deleted":true}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/settings":
			_ = json.NewDecoder(r.Body).Decode(&gotSettings)
			_, _ = w.Write([]byte(`{"sessionContext":{"autoRotate":false,"recentMessages":20}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	ws := t.TempDir()
	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, ws, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	if out, errOut, code := run("session", "search", "cache ttl", "--hub-url", api.URL, "--bot-id", "assistant", "--limit", "5", "--session", "ses_1"); code != 0 || !strings.Contains(out, "cache ttl hit") {
		t.Fatalf("session search failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(gotHistURL, "query=cache+ttl") || !strings.Contains(gotHistURL, "limit=5") || !strings.Contains(gotHistURL, "sessionId=ses_1") {
		t.Fatalf("unexpected history URL: %q", gotHistURL)
	}

	if out, errOut, code := run("cache", "list", "--hub-url", api.URL); code != 0 || !strings.Contains(out, "claude::anthropic::claude-sonnet-4-5") {
		t.Fatalf("cache list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := run("cache", "probe", "--hub-url", api.URL, "--harness", "pi", "--provider", "openrouter", "--model", "claude-sonnet-4-5"); code != 0 || !strings.Contains(out, "smoke") {
		t.Fatalf("cache probe failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotProbe["harness"] != "pi" || gotProbe["provider"] != "openrouter" || gotProbe["model"] != "claude-sonnet-4-5" {
		t.Fatalf("unexpected probe payload: %#v", gotProbe)
	}
	if out, errOut, code := run("cache", "cancel", "pi::openrouter::claude-sonnet-4-5", "--hub-url", api.URL); code != 0 || !strings.Contains(out, "true") || gotCancel["profileKey"] != "pi::openrouter::claude-sonnet-4-5" {
		t.Fatalf("cache cancel failed: code=%d out=%s err=%s payload=%#v", code, out, errOut, gotCancel)
	}
	if out, errOut, code := run("cache", "delete", "pi::openrouter::claude-sonnet-4-5", "--hub-url", api.URL); code != 0 || !strings.Contains(out, "true") || gotDelete["profileKey"] != "pi::openrouter::claude-sonnet-4-5" {
		t.Fatalf("cache delete failed: code=%d out=%s err=%s payload=%#v", code, out, errOut, gotDelete)
	}

	if out, errOut, code := run("cache", "stats", "--hub-url", api.URL, "--bot", "coder", "--days", "7", "--limit", "5"); code != 0 || !strings.Contains(out, "totalSavedTokens") {
		t.Fatalf("cache stats failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(gotStatsURL, "botId=coder") || !strings.Contains(gotStatsURL, "days=7") || !strings.Contains(gotStatsURL, "limit=5") {
		t.Fatalf("unexpected context-stats URL: %q", gotStatsURL)
	}

	if out, errOut, code := run("settings", "set", "--hub-url", api.URL, "--force", "--auto-rotate=false", "--recent-messages", "20", "--min-rotate-tokens", "30000", "--fallback-ttl-sec", "600", "--show-context-stats=true", "--context-window", "250000", "--auto-compact=true", "--auto-compact-threshold", "80", "--auto-compact-harnesses", "agy,codex"); code != 0 || !strings.Contains(out, "sessionContext") {
		t.Fatalf("settings set failed: code=%d out=%s err=%s", code, out, errOut)
	}
	sc, ok := gotSettings["sessionContext"].(map[string]any)
	harnesses, _ := sc["autoCompactHarnesses"].([]any)
	if !ok || sc["autoRotate"] != false || sc["recentMessages"] != float64(20) || sc["minRotateTokens"] != float64(30000) || sc["fallbackTtlSec"] != float64(600) || sc["showContextStats"] != true ||
		sc["contextWindowTokens"] != float64(250000) || sc["autoCompact"] != true || sc["autoCompactThresholdPct"] != float64(80) || len(harnesses) != 2 || harnesses[0] != "agy" || harnesses[1] != "codex" {
		t.Fatalf("unexpected sessionContext payload: %#v", gotSettings)
	}
}

func TestCLIStageAsyncTakeoverContextDiscoveryAndComputerUseAllowlist(t *testing.T) {
	var (
		gotStage    map[string]any
		gotAsyncMsg map[string]any
		gotTakeover map[string]any
		gotFocus    string
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-ctx" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/assistant/stage":
			gotStage = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotStage)
			_, _ = w.Write([]byte(`{"ok":true,"kind":"file","path":"report.md"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/bots/worker/message":
			gotAsyncMsg = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotAsyncMsg)
			_, _ = w.Write([]byte(`{"async":true,"task":{"id":"tsk_async_1","status":"queued"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/desktop/takeover/request":
			gotTakeover = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&gotTakeover)
			_, _ = w.Write([]byte(`{"ok":true,"note":"user resumed"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/desktop/viewer":
			gotFocus = r.URL.String()
			_, _ = w.Write([]byte(`{"target":"local","active":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/nodes/_default/call":
			_, _ = w.Write([]byte(`{"nodeId":"mac","ok":true,"exitCode":0,"output":"node-ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	// Setup workspace with BOTH legacy opencode.json (wrong token/bot) and .pebble/context.json (authoritative).
	ws := t.TempDir()
	legacyOC := `{"mcp":{"servers":{"pebble":{"type":"local","command":["/usr/local/bin/pebble","mcp","--hub-url","http://127.0.0.1:1","--bot-id","wrong"],"environment":{"PEBBLE_API_TOKEN":"tok-wrong"}}}}}`
	if err := os.WriteFile(filepath.Join(ws, "opencode.json"), []byte(legacyOC), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".pebble"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctxJSON, _ := json.Marshal(map[string]any{
		"version":  1,
		"hubUrl":   api.URL,
		"botId":    "assistant",
		"apiToken": "tok-ctx",
	})
	if err := os.WriteFile(filepath.Join(ws, ".pebble", "context.json"), ctxJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(ws, "nested", "repo")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PEBBLE_URL", "")
	t.Setenv("BOT_HUB_URL", "")
	t.Setenv("PEBBLE_BOT_ID", "")
	t.Setenv("BOT_HUB_BOT_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "")
	t.Setenv("BOT_HUB_API_TOKEN", "")
	t.Setenv("PEBBLE_MCP_ROLE", "")
	t.Setenv("BOT_HUB_MCP_ROLE", "")

	runIn := func(dir string, args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runCommand(context.Background(), args, dir, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// 1. .pebble/context.json overrides legacy opencode.json; test stage open.
	if out, errOut, code := runIn(ws, "stage", "open", "--kind", "file", "--path", "report.md", "--title", "Report", "--subtitle", "Summary", "--auto-open"); code != 0 || !strings.Contains(out, "report.md") {
		t.Fatalf("stage open failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotStage["kind"] != "file" || gotStage["path"] != "report.md" || gotStage["title"] != "Report" || gotStage["subtitle"] != "Summary" || gotStage["autoOpen"] != true {
		t.Fatalf("unexpected stage open payload: %#v", gotStage)
	}

	// 2. Ancestor .pebble/context.json discovery from subdirectory + bot message --async.
	t.Setenv("PEBBLE_HOP", "1")
	if out, errOut, code := runIn(subDir, "bot", "message", "--id", "worker", "--message", "bg task", "--async"); code != 0 || !strings.Contains(out, "tsk_async_1") {
		t.Fatalf("bot message --async from subdir failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotAsyncMsg["async"] != true || gotAsyncMsg["fromBotId"] != "assistant" || gotAsyncMsg["hop"] != float64(1) {
		t.Fatalf("unexpected async bot message payload: %#v", gotAsyncMsg)
	}

	// 3. desktop focus + desktop takeover propagates PEBBLE_TASK_ID, PEBBLE_DEVICE_ID, and --timeout.
	if out, errOut, code := runIn(ws, "desktop", "focus"); code != 0 || !strings.Contains(out, `"target": "local"`) || gotFocus != "/api/desktop/viewer?botId=assistant" {
		t.Fatalf("desktop focus failed: code=%d focus=%q out=%s err=%s", code, gotFocus, out, errOut)
	}
	t.Setenv("PEBBLE_TASK_ID", "tsk_cu_7")
	t.Setenv("PEBBLE_DEVICE_ID", "mac-studio")
	// Task workers must NOT inherit workspace tokens from disk when PEBBLE_API_TOKEN is unset.
	if _, _, code := runIn(ws, "desktop", "takeover", "--reason", "2FA code", "--node", "mac-studio"); code == 0 {
		t.Fatalf("expected task worker without PEBBLE_API_TOKEN to fail auth rather than inheriting workspace token")
	}
	t.Setenv("PEBBLE_API_TOKEN", "tok-ctx")
	if out, errOut, code := runIn(ws, "desktop", "takeover", "--reason", "2FA code", "--node", "mac-studio", "--app", "Safari", "--timeout", "90"); code != 0 || !strings.Contains(out, "user resumed") {
		t.Fatalf("desktop takeover failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if gotTakeover["taskId"] != "tsk_cu_7" || gotTakeover["deviceId"] != "mac-studio" || gotTakeover["botId"] != "assistant" || gotTakeover["timeoutSec"] != float64(90) {
		t.Fatalf("unexpected desktop takeover payload: %#v", gotTakeover)
	}

	// 4. Env overrides .pebble/context.json, and flags override env.
	t.Setenv("PEBBLE_TASK_ID", "")
	t.Setenv("PEBBLE_API_TOKEN", "tok-bad-env")
	if _, _, code := runIn(ws, "desktop", "focus"); code == 0 {
		t.Fatalf("expected env PEBBLE_API_TOKEN to override .pebble/context.json and fail auth")
	}
	if _, errOut, code := runIn(ws, "desktop", "focus", "--token", "tok-ctx"); code != 0 {
		t.Fatalf("expected --token flag to override env, got code=%d err=%s", code, errOut)
	}

	// 5. Strict PEBBLE_MCP_ROLE=computer_use allowlist: ONLY node exec, node file, desktop takeover succeed.
	// Also verify computer_use never inherits workspace tokens when PEBBLE_API_TOKEN is unset.
	t.Setenv("PEBBLE_MCP_ROLE", "computer_use")
	t.Setenv("PEBBLE_COORDINATOR_CAN_APPROVE", "1")
	t.Setenv("PEBBLE_API_TOKEN", "")
	if _, _, code := runIn(ws, "node", "exec", "--command", "uname"); code == 0 {
		t.Fatalf("expected computer_use worker without PEBBLE_API_TOKEN to fail auth rather than inheriting workspace token")
	}
	t.Setenv("PEBBLE_API_TOKEN", "tok-ctx")
	allowedCases := [][]string{
		{"node", "exec", "--command", "uname"},
		{"node", "file", "--op", "read", "--path", "~/a.txt"},
		{"desktop", "takeover", "--reason", "scan QR"},
	}
	for _, tc := range allowedCases {
		if _, errOut, code := runIn(ws, tc...); code != 0 {
			t.Fatalf("expected computer_use to allow %v, got code=%d err=%s", tc, code, errOut)
		}
	}

	blockedCases := [][]string{
		{"bot", "list"},
		{"bot", "get"},
		{"bot", "message", "--id", "worker", "--message", "hi"},
		{"bot", "send", "--text", "hi"},
		{"stage", "open", "--kind", "files"},
		{"settings", "get"},
		{"settings", "models"},
		{"session", "list"},
		{"session", "recall"},
		{"session", "rotate"},
		{"session", "search", "foo"},
		{"cache", "list"},
		{"cache", "probe", "--harness", "claude"},
		{"routine", "list"},
		{"routine", "run", "--id", "r1"},
		{"task", "list"},
		{"task", "spawn", "--prompt", "hi"},
		{"task", "approve", "--id", "apr_1", "--decision", "allow_once"},
		{"memory", "search", "--query", "foo"},
		{"memory", "get", "--id", "mem_1"},
		{"memory", "status"},
		{"node", "list"},
		{"desktop", "targets"},
		{"desktop", "focus"},
		{"desktop", "task", "--goal", "open Safari"},
		{"desktop", "setup", "--node", "local"},
		{"desktop", "power", "--action", "wake"},
		{"update", "check"},
	}
	for _, tc := range blockedCases {
		if _, _, code := runIn(ws, tc...); code == 0 {
			t.Fatalf("expected computer_use role to block %v", tc)
		}
	}
}

func TestParseMCPServerOptionsDefaultsAndFlags(t *testing.T) {
	opts, err := parseMCPServerOptions(nil, "/tmp/ws", nil)
	if err != nil {
		t.Fatalf("parseMCPServerOptions(nil) failed: %v", err)
	}
	if opts.HubURL != "" || opts.SelfBotID != "" || opts.ConfigPath != "" || opts.Token != "" || opts.Toolset != "" || opts.Cwd != "/tmp/ws" {
		t.Fatalf("expected empty flag defaults and preserved cwd, got %+v", opts)
	}

	opts, err = parseMCPServerOptions([]string{
		"--hub-url", "http://127.0.0.1:4567",
		"--bot-id", "coder",
		"--config", "/etc/bots.json",
		"--token", "tok-1",
		"--toolset", "full",
	}, "/tmp/ws", nil)
	if err != nil {
		t.Fatalf("parseMCPServerOptions(flags) failed: %v", err)
	}
	if opts.HubURL != "http://127.0.0.1:4567" || opts.SelfBotID != "coder" || opts.ConfigPath != "/etc/bots.json" ||
		opts.Token != "tok-1" || opts.Toolset != "full" || opts.Cwd != "/tmp/ws" {
		t.Fatalf("unexpected parsed MCP server options: %+v", opts)
	}
}

func TestCLITaskRippleAndWorktreeWave2Commands(t *testing.T) {
	var lastMethod, lastPath string
	var lastBody map[string]any

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.RequestURI()
		lastBody = nil
		if r.Body != nil {
			var m map[string]any
			if json.NewDecoder(r.Body).Decode(&m) == nil {
				lastBody = m
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer api.Close()

	ws := t.TempDir()
	t.Setenv("PEBBLE_URL", api.URL)
	t.Setenv("PEBBLE_BOT_ID", "ops")
	t.Setenv("PEBBLE_API_TOKEN", "master-tok")
	t.Setenv("PEBBLE_MCP_ROLE", "")

	runCLI := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := runMain(args, ws, strings.NewReader(""), &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// task list --ripple
	if _, errOut, code := runCLI("task", "list", "--ripple", "rip_1"); code != 0 || lastPath != "/api/bots/ops/tasks?rippleId=rip_1" {
		t.Fatalf("task list --ripple failed: code=%d path=%q err=%s", code, lastPath, errOut)
	}
	// task spawn --include-dirty=false --setup-cmd
	if _, errOut, code := runCLI("task", "spawn", "--prompt", "build", "--isolation", "worktree", "--include-dirty=false", "--setup-cmd", "npm ci"); code != 0 ||
		lastBody["includeDirty"] != false || lastBody["setupCmd"] != "npm ci" {
		t.Fatalf("task spawn failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}
	// task update
	if _, errOut, code := runCLI("task", "update", "--id", "tsk_1", "--harness", "codex", "--model", "gpt-5", "--permission-mode", "ask"); code != 0 ||
		lastMethod != http.MethodPatch || lastPath != "/api/tasks/tsk_1" ||
		lastBody["harness"] != "codex" || lastBody["model"] != "gpt-5" || lastBody["permissionMode"] != "ask" {
		t.Fatalf("task update failed: code=%d method=%s path=%q body=%#v err=%s", code, lastMethod, lastPath, lastBody, errOut)
	}

	// ripple start --workdir --target-branch --setup-cmd
	if _, errOut, code := runCLI("ripple", "start", "--title", "Ext", "--workdir", "/repo", "--target-branch", "feat/x", "--setup-cmd", "make deps"); code != 0 ||
		lastBody["workdir"] != "/repo" || lastBody["targetBranch"] != "feat/x" || lastBody["setupCmd"] != "make deps" {
		t.Fatalf("ripple start failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}
	// ripple list --all
	if _, errOut, code := runCLI("ripple", "list", "--all", "--status", "active"); code != 0 || lastPath != "/api/ripples?status=active" {
		t.Fatalf("ripple list --all failed: code=%d path=%q err=%s", code, lastPath, errOut)
	}
	// ripple add --setup-cmd
	if _, errOut, code := runCLI("ripple", "add", "--id", "rip_1", "--alias", "w1", "--brief", "do work", "--setup-cmd", "go mod tidy"); code != 0 ||
		lastBody["setupCmd"] != "go mod tidy" {
		t.Fatalf("ripple add --setup-cmd failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}
	// ripple diff
	if _, errOut, code := runCLI("ripple", "diff", "--id", "rip_1", "--alias", "w1"); code != 0 ||
		lastMethod != http.MethodGet || lastPath != "/api/ripples/rip_1/members/w1/diff" {
		t.Fatalf("ripple diff failed: code=%d method=%s path=%q err=%s", code, lastMethod, lastPath, errOut)
	}

	// ripple close defaults cleanupWorktrees=true, supports --cleanup-worktrees=false and --force; pause defaults false.
	if _, errOut, code := runCLI("ripple", "close", "--id", "rip_1", "--summary", "done"); code != 0 ||
		lastMethod != http.MethodPatch || lastPath != "/api/ripples/rip_1" ||
		lastBody["status"] != "completed" || lastBody["cleanupWorktrees"] != true || lastBody["forceCleanupWorktrees"] != nil {
		t.Fatalf("ripple close default failed: code=%d method=%s path=%q body=%#v err=%s", code, lastMethod, lastPath, lastBody, errOut)
	}
	if _, errOut, code := runCLI("ripple", "close", "--id", "rip_1", "--cleanup-worktrees=false"); code != 0 ||
		lastBody["status"] != "completed" || lastBody["cleanupWorktrees"] != nil {
		t.Fatalf("ripple close --cleanup-worktrees=false failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}
	if _, errOut, code := runCLI("ripple", "close", "--id", "rip_1", "--force"); code != 0 ||
		lastBody["cleanupWorktrees"] != true || lastBody["forceCleanupWorktrees"] != true {
		t.Fatalf("ripple close --force failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}
	if _, errOut, code := runCLI("ripple", "pause", "--id", "rip_1"); code != 0 ||
		lastBody["status"] != "paused" || lastBody["cleanupWorktrees"] != nil {
		t.Fatalf("ripple pause failed: code=%d body=%#v err=%s", code, lastBody, errOut)
	}

	// worktree list | prune | remove via runMain
	if _, errOut, code := runCLI("worktree", "list", "--bot", "ops", "--repo", "/repo", "--status", "terminal_clean"); code != 0 ||
		lastMethod != http.MethodGet || !strings.HasPrefix(lastPath, "/api/worktrees?") || !strings.Contains(lastPath, "status=terminal_clean") {
		t.Fatalf("worktree list failed: code=%d method=%s path=%q err=%s", code, lastMethod, lastPath, errOut)
	}
	if _, errOut, code := runCLI("worktree", "prune", "--bot", "ops", "--repo", "/repo", "--dry-run", "--include-dirty", "--older-than", "24", "--orphan-only"); code != 0 ||
		lastMethod != http.MethodPost || lastPath != "/api/worktrees/prune" ||
		lastBody["dryRun"] != true || lastBody["includeDirty"] != true || lastBody["olderThanHours"] != float64(24) || lastBody["orphanOnly"] != true {
		t.Fatalf("worktree prune failed: code=%d method=%s path=%q body=%#v err=%s", code, lastMethod, lastPath, lastBody, errOut)
	}
	if _, errOut, code := runCLI("worktree", "remove", "--id", "orphan:branch:tag:pebble/foo", "--force"); code != 0 ||
		lastMethod != http.MethodDelete || lastPath != "/api/worktrees/orphan:branch:tag:pebble/foo?force=1" {
		t.Fatalf("worktree remove failed: code=%d method=%s path=%q err=%s", code, lastMethod, lastPath, errOut)
	}
}
