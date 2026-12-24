package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceFilesAndStageRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir, sharedDir := filepath.Join(tmp, "workspaces", "assistant"), filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "notes.md"), []byte("# Hello\nWorld"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, ".env"), []byte("TOKEN=secret"), 0o600))
	tbMust(t, os.Symlink(sharedDir, filepath.Join(wsDir, "_shared")))
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: wsDir, Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())
	doReq := func(method, path, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		tbIf(auth != "", func() { req.Header.Set("Authorization", auth) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}
	listRec := doReq(http.MethodGet, "/api/bots/assistant/files", "", "Bearer secret-token")
	tbLazyF(t, listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "notes.md"), "GET files status = %d, body = %s", func() []any { return []any{listRec.Code, listRec.Body.String()} })
	tbLazyF(t, strings.Contains(listRec.Body.String(), ".env"), "expected .env to be excluded from listing: %s", func() []any { return []any{listRec.Body.String()} })
	envRec := doReq(http.MethodGet, "/api/bots/assistant/files/content?path=.env", "", "Bearer secret-token")
	tbFailIf(t, envRec.Code != http.StatusForbidden, "GET .env content status = %d, want 403", envRec.Code)
	if mdRec := doReq(http.MethodGet, "/api/bots/assistant/files/content?path=notes.md", "", "Bearer secret-token"); mdRec.Code != http.StatusOK || !strings.Contains(mdRec.Body.String(), `"kind":"markdown"`) {
		t.Fatalf("GET notes.md content status = %d, body = %s", mdRec.Code, mdRec.Body.String())
	}
	tkRec := doReq(http.MethodPost, "/api/bots/assistant/files/ticket", `{"path":"notes.md"}`, "Bearer secret-token")
	tbLazyF(t, tkRec.Code != http.StatusOK, "POST ticket status = %d, body = %s", func() []any { return []any{tkRec.Code, tkRec.Body.String()} })
	var tk struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(tkRec.Body.Bytes(), &tk); err != nil || tk.Ticket == "" {
		t.Fatalf("invalid ticket response: %s", tkRec.Body.String())
	}
	rawRec := doReq(http.MethodGet, "/api/bots/assistant/files/raw?path=notes.md&ticket="+tk.Ticket, "", "")
	tbLazyF(t, rawRec.Code != http.StatusOK || rawRec.Body.String() != "# Hello\nWorld", "GET raw with ticket status = %d, body = %s", func() []any { return []any{rawRec.Code, rawRec.Body.String()} })
	tbFailIf(t, rawRec.Header().Get("X-Content-Type-Options") != "nosniff", "missing nosniff header")
	tbLazyF(t, !strings.Contains(rawRec.Header().Get("Content-Disposition"), "attachment"), "expected attachment Content-Disposition for markdown raw, got %q", func() []any { return []any{rawRec.Header().Get("Content-Disposition")} })
	badRaw := doReq(http.MethodGet, "/api/bots/assistant/files/raw?path=.env&ticket="+tk.Ticket, "", "")
	tbFailIf(t, badRaw.Code != http.StatusUnauthorized, "GET raw mismatched path status = %d, want 401", badRaw.Code)
	if stageRec := doReq(http.MethodPost, "/api/bots/assistant/stage", `{"kind":"files","path":"notes.md"}`, "Bearer secret-token"); stageRec.Code != http.StatusOK || !strings.Contains(stageRec.Body.String(), `"kind":"files"`) {
		t.Fatalf("POST stage status = %d, body = %s", stageRec.Code, stageRec.Body.String())
	}
	if fileStageRec := doReq(http.MethodPost, "/api/bots/assistant/stage", `{"kind":"file","path":"notes.md","autoOpen":true}`, "Bearer secret-token"); fileStageRec.Code != http.StatusOK || !strings.Contains(fileStageRec.Body.String(), `"kind":"file"`) || !strings.Contains(fileStageRec.Body.String(), `"autoOpen":true`) {
		t.Fatalf("POST stage file status = %d, body = %s", fileStageRec.Code, fileStageRec.Body.String())
	}
	if botsRec := doReq(http.MethodGet, "/api/bots", "", "Bearer secret-token"); botsRec.Code != http.StatusOK || !strings.Contains(botsRec.Body.String(), `"latestStage"`) {
		t.Fatalf("expected latestStage in /api/bots response, got %d: %s", botsRec.Code, botsRec.Body.String())
	}
	if msgsRec := doReq(http.MethodGet, "/api/bots/assistant/messages", "", "Bearer secret-token"); msgsRec.Code != http.StatusOK || !strings.Contains(msgsRec.Body.String(), `"role":"stage"`) {
		t.Fatalf("expected persisted stage jump card in messages, got %d: %s", msgsRec.Code, msgsRec.Body.String())
	}
}
func TestWorkspaceFileRawInlineAndDownloadHeaders(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir, sharedDir := filepath.Join(tmp, "workspaces", "assistant"), filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "app.py"), []byte("print('ok')\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "doc.pdf"), []byte("%PDF-1.4\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "sound.mp3"), []byte("ID3\x03\x00"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "clip.mp4"), []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "pic.png"), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "page.html"), []byte("<script>alert(1)</script>"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "icon.svg"), []byte(`<svg onload="alert(1)"></svg>`), 0o644))

	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "sessions.json"), MessagesDir: filepath.Join(tmp, "messages"), Bots: []config.BotConfig{{ID: "assistant", Name: "Pebble", Workspace: wsDir, Harness: "opencode"}}}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3790, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())

	doReq := func(method, reqPath, body, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, reqPath, strings.NewReader(body))
		req.Host = "127.0.0.1:3790"
		req.Header.Set("Origin", "http://127.0.0.1:3790")
		tbIf(auth != "", func() { req.Header.Set("Authorization", auth) })
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	codeRec := doReq(http.MethodGet, "/api/bots/assistant/files/content?path=app.py", "", "Bearer secret-token")
	tbLazyF(t, codeRec.Code != http.StatusOK || !strings.Contains(codeRec.Body.String(), `"kind":"code"`) || !strings.Contains(codeRec.Body.String(), `"language":"python"`), "unexpected app.py content response %d: %s", func() []any { return []any{codeRec.Code, codeRec.Body.String()} })

	cases := []struct {
		file    string
		query   string
		wantCT  string
		wantCD  string
		wantCSP string
	}{
		{"doc.pdf", "", "application/pdf", "inline", "sandbox"},
		{"sound.mp3", "", "audio/mpeg", "inline", "sandbox"},
		{"clip.mp4", "", "video/mp4", "inline", "sandbox"},
		{"pic.png", "", "image/png", "inline", ""},
		{"doc.pdf", "&download=1", "application/pdf", "attachment", "sandbox"},
		{"pic.png", "&download=1", "image/png", "attachment", "sandbox"},
		{"page.html", "", "text/html", "attachment", "sandbox"},
		{"icon.svg", "", "image/svg+xml", "attachment", "sandbox"},
	}

	for _, tc := range cases {
		rec := doReq(http.MethodGet, "/api/bots/assistant/files/raw?path="+tc.file+tc.query, "", "Bearer secret-token")
		tbFailIf(t, rec.Code != http.StatusOK, "raw %s%s status = %d, want 200", tc.file, tc.query, rec.Code)
		tbFailIf(t, rec.Header().Get("X-Content-Type-Options") != "nosniff", "raw %s%s missing nosniff", tc.file, tc.query)
		tbLazyF(t, !strings.Contains(rec.Header().Get("Content-Type"), tc.wantCT), "raw %s%s Content-Type = %q, want %q", func() []any { return []any{tc.file, tc.query, rec.Header().Get("Content-Type"), tc.wantCT} })
		tbLazyF(t, !strings.HasPrefix(rec.Header().Get("Content-Disposition"), tc.wantCD), "raw %s%s Content-Disposition = %q, want prefix %q", func() []any { return []any{tc.file, tc.query, rec.Header().Get("Content-Disposition"), tc.wantCD} })
		tbFailIf(t, rec.Header().Get("Content-Security-Policy") != tc.wantCSP, "raw %s%s CSP = %q, want %q", tc.file, tc.query, rec.Header().Get("Content-Security-Policy"), tc.wantCSP)
	}
}
