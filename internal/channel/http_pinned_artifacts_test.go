package channel

import (
	"archive/zip"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"bot-hub/internal/state"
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

func buildMinimalXlsxBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Overview" sheetId="1" r:id="rId1"/><sheet name="KPIs" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="worksheets/sheet2.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Name</t></is></c><c r="B1" t="inlineStr"><is><t>Score</t></is></c></row><row r="2"><c r="A2" t="inlineStr"><is><t>Pebble</t></is></c><c r="B2"><v>99</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Metric</t></is></c></row></sheetData></worksheet>`,
	}
	for name, body := range files {
		w, err := zw.Create(name)
		tbMust(t, err)
		_, err = w.Write([]byte(body))
		tbMust(t, err)
	}
	tbMust(t, zw.Close())
	return buf.Bytes()
}

func TestPinnedArtifactsHTTPAndMediaXlsxAndMCP(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces", "assistant")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(wsDir, 0o755))
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "board.html"), []byte("<h1>Board</h1>"), 0o644))
	xlsxBytes := buildMinimalXlsxBytes(t)
	tbMust(t, os.WriteFile(filepath.Join(wsDir, "metrics.xlsx"), xlsxBytes, 0o644))

	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "assistant", Name: "Pebble", Workspace: wsDir, Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "secret-token"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer secret-token")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Workspace .xlsx file content returns kind="xlsx" with 2 sheets.
	xlsxRec := doReq(http.MethodGet, "/api/bots/assistant/files/content?path=metrics.xlsx", "")
	tbFailIf(t, xlsxRec.Code != http.StatusOK, "GET xlsx content status=%d body=%s", xlsxRec.Code, xlsxRec.Body.String())
	tbFailIf(t, !strings.Contains(xlsxRec.Body.String(), `"kind":"xlsx"`) || !strings.Contains(xlsxRec.Body.String(), "Overview") || !strings.Contains(xlsxRec.Body.String(), "KPIs"),
		"unexpected xlsx content response: %s", xlsxRec.Body.String())

	// 2. Chat media .xlsx preview endpoint returns kind="xlsx".
	att, err := h.SaveInboundAttachment("assistant", "chat-metrics.xlsx", xlsxBytes)
	tbMust(t, err)
	mPrevRec := doReq(http.MethodGet, "/api/media/"+att.Media.ID+"/preview?name=chat-metrics.xlsx", "")
	tbFailIf(t, mPrevRec.Code != http.StatusOK || !strings.Contains(mPrevRec.Body.String(), `"kind":"xlsx"`),
		"GET media preview status=%d body=%s", mPrevRec.Code, mPrevRec.Body.String())

	// 3. Pin workspace file via HTTP POST, list via GET, update in-place, unpin via DELETE.
	pinRec := doReq(http.MethodPost, "/api/bots/assistant/pinned-artifacts", `{"path":"board.html","title":"Live Board"}`)
	tbFailIf(t, pinRec.Code != http.StatusOK || !strings.Contains(pinRec.Body.String(), "Live Board"),
		"POST pin status=%d body=%s", pinRec.Code, pinRec.Body.String())

	// Pin chat media attachment via mediaId -> materializes real file under artifacts/chat-metrics.xlsx.
	pinMediaRec := doReq(http.MethodPost, "/api/bots/assistant/pinned-artifacts", `{"mediaId":"`+att.Media.ID+`","filename":"chat-metrics.xlsx"}`)
	tbFailIf(t, pinMediaRec.Code != http.StatusOK || !strings.Contains(pinMediaRec.Body.String(), "artifacts/chat-metrics.xlsx"),
		"POST pin media status=%d body=%s", pinMediaRec.Code, pinMediaRec.Body.String())

	listRec := doReq(http.MethodGet, "/api/bots/assistant/pinned-artifacts", "")
	tbFailIf(t, listRec.Code != http.StatusOK, "GET pinned status=%d body=%s", listRec.Code, listRec.Body.String())
	var listResp struct {
		Artifacts []state.PinnedArtifact `json:"artifacts"`
	}
	tbMust(t, json.Unmarshal(listRec.Body.Bytes(), &listResp))
	tbFailIf(t, len(listResp.Artifacts) != 2, "expected 2 pinned artifacts, got %+v", listResp.Artifacts)

	// 4. MCP deferred tool `pin_artifact` via `call_tool` (pin, list, unpin).
	mcpSrv := mcp.NewServerWithOptions(mcp.ServerOptions{
		HubURL:    ts.URL,
		Token:     "secret-token",
		SelfBotID: "assistant",
		Toolset:   mcp.ToolsetCore,
	})
	ctx := context.Background()
	outPin, isErr := mcpSrv.CallToolDirect(ctx, "call_tool", json.RawMessage(`{"name":"pin_artifact","arguments":{"action":"pin","path":"metrics.xlsx","title":"Quarterly Metrics"}}`))
	tbFailIf(t, isErr || !strings.Contains(outPin, "Quarterly Metrics"),
		"MCP pin_artifact pin failed: isErr=%v out=%s", isErr, outPin)

	outUnpin, isErr := mcpSrv.CallToolDirect(ctx, "call_tool", json.RawMessage(`{"name":"pin_artifact","arguments":{"action":"unpin","path":"board.html"}}`))
	tbFailIf(t, isErr, "MCP pin_artifact unpin failed: %s", outUnpin)

	listRec2 := doReq(http.MethodGet, "/api/bots/assistant/pinned-artifacts", "")
	var listResp2 struct {
		Artifacts []state.PinnedArtifact `json:"artifacts"`
	}
	tbMust(t, json.Unmarshal(listRec2.Body.Bytes(), &listResp2))
	tbFailIf(t, len(listResp2.Artifacts) != 2, "expected 2 artifacts after pinning metrics.xlsx and unpinning board.html, got %+v", listResp2.Artifacts)
}

func TestScopedTokenPinnedArtifactsAuthzMatrix(t *testing.T) {
	t.Parallel()
	prism := authPrincipal{Kind: principalScoped, BotID: "prism"}
	prismSub := authPrincipal{Kind: principalScoped, BotID: "prism", TaskID: "tsk_1"}
	prismProbe := authPrincipal{Kind: principalScoped, BotID: "prism", Role: "watch_probe"}
	prismCU := authPrincipal{Kind: principalScoped, BotID: "prism", Role: "computer_use"}
	noBot := authPrincipal{Kind: principalScoped}
	chief := authPrincipal{Kind: principalScoped, BotID: "chief", IsChief: true}

	cases := []struct {
		name        string
		p           authPrincipal
		method      string
		path        string
		wantAllowed bool
		wantReason  string
	}{
		// Non-Chief bot accessing own pinned artifacts.
		{name: "self_list", p: prism, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "self_pin", p: prism, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "self_unpin", p: prism, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: true},
		// Non-Chief bot denied on other bots, traversal, trash, unknown subpaths, and unsupported methods.
		{name: "cross_list_denied", p: prism, method: http.MethodGet, path: "/api/bots/other/pinned-artifacts", wantAllowed: false, wantReason: `cannot access pinned artifacts for bot "other"`},
		{name: "cross_pin_denied", p: prism, method: http.MethodPost, path: "/api/bots/other/pinned-artifacts", wantAllowed: false, wantReason: `cannot access pinned artifacts for bot "other"`},
		{name: "cross_unpin_denied", p: prism, method: http.MethodPost, path: "/api/bots/other/pinned-artifacts/unpin", wantAllowed: false, wantReason: `cannot access pinned artifacts for bot "other"`},
		{name: "traversal_cross_denied", p: prism, method: http.MethodPost, path: "/api/bots/prism/../other/pinned-artifacts", wantAllowed: false, wantReason: `cannot access pinned artifacts for bot "other"`},
		{name: "trash_denied", p: prism, method: http.MethodGet, path: "/api/bots/trash/pinned-artifacts", wantAllowed: false, wantReason: "bot-scoped token"},
		{name: "extra_subpath_denied", p: prism, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/extra", wantAllowed: false, wantReason: "bot-scoped token"},
		{name: "delete_method_denied", p: prism, method: http.MethodDelete, path: "/api/bots/prism/pinned-artifacts", wantAllowed: false, wantReason: "bot-scoped token"},
		{name: "get_unpin_denied", p: prism, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: false, wantReason: "bot-scoped token"},
		// Sub-bot allowed for self, denied for other bots.
		{name: "subbot_self_list", p: prismSub, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "subbot_self_pin", p: prismSub, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "subbot_self_unpin", p: prismSub, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: true},
		{name: "subbot_cross_pin_denied", p: prismSub, method: http.MethodPost, path: "/api/bots/other/pinned-artifacts", wantAllowed: false, wantReason: `cannot access pinned artifacts for bot "other"`},
		// watch_probe is read-only and self-only.
		{name: "watch_probe_self_list", p: prismProbe, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "watch_probe_self_pin_denied", p: prismProbe, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_self_unpin_denied", p: prismProbe, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: false, wantReason: "watch_probe"},
		{name: "watch_probe_cross_list_denied", p: prismProbe, method: http.MethodGet, path: "/api/bots/other/pinned-artifacts", wantAllowed: false, wantReason: "watch_probe"},
		// computer_use is denied on all pinned-artifacts routes.
		{name: "computer_use_list_denied", p: prismCU, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: false, wantReason: "computer_use"},
		{name: "computer_use_pin_denied", p: prismCU, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts", wantAllowed: false, wantReason: "computer_use"},
		{name: "computer_use_unpin_denied", p: prismCU, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: false, wantReason: "computer_use"},
		// Empty BotID scoped token denied.
		{name: "empty_bot_id_denied", p: noBot, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: false},
		// Chief retains full cross-bot access.
		{name: "chief_cross_list", p: chief, method: http.MethodGet, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "chief_cross_pin", p: chief, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts", wantAllowed: true},
		{name: "chief_cross_unpin", p: chief, method: http.MethodPost, path: "/api/bots/prism/pinned-artifacts/unpin", wantAllowed: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopedTokenAllowsRequest(tc.p, tc.method, tc.path); got != tc.wantAllowed {
				t.Fatalf("scopedTokenAllowsRequest(%+v, %s, %s) = %v, want %v", tc.p, tc.method, tc.path, got, tc.wantAllowed)
			}
			if !tc.wantAllowed && tc.wantReason != "" {
				reason := scopedTokenDenialReason(tc.p, tc.method, tc.path)
				if !strings.Contains(reason, tc.wantReason) {
					t.Fatalf("scopedTokenDenialReason(%+v, %s, %s) = %q, want substring %q", tc.p, tc.method, tc.path, reason, tc.wantReason)
				}
			}
		})
	}

	// MCP-scoped device token retains access to pinned-artifacts routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/bots/prism/pinned-artifacts"},
		{http.MethodPost, "/api/bots/prism/pinned-artifacts"},
		{http.MethodPost, "/api/bots/prism/pinned-artifacts/unpin"},
	} {
		if !deviceTokenAllowsRequest([]string{"mcp"}, tc.method, tc.path) {
			t.Fatalf("deviceTokenAllowsRequest([mcp], %s, %s) = false, want true", tc.method, tc.path)
		}
	}
}

func TestPinnedArtifactsScopedTokenHTTPAndMCP(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	chiefWS := filepath.Join(tmp, "workspaces", "chief")
	prismWS := filepath.Join(tmp, "workspaces", "prism")
	otherWS := filepath.Join(tmp, "workspaces", "other")
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	for _, dir := range []string{chiefWS, prismWS, otherWS, sharedDir} {
		tbMust(t, os.MkdirAll(dir, 0o755))
	}
	tbMust(t, os.WriteFile(filepath.Join(prismWS, "DELIVERABLES.md"), []byte("# Deliverables\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(prismWS, "ROADMAP.md"), []byte("# Roadmap\n"), 0o644))
	tbMust(t, os.WriteFile(filepath.Join(otherWS, "SPEC.md"), []byte("# Spec\n"), 0o644))

	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot:  tmp,
		SharedDir:    sharedDir,
		StateFile:    filepath.Join(tmp, "state", "hub.db"),
		MessagesDir:  filepath.Join(tmp, "messages"),
		PrimaryBotID: "chief",
		Bots: []config.BotConfig{
			{ID: "chief", Name: "Chief", Workspace: chiefWS, Harness: "opencode"},
			{ID: "prism", Name: "Prism", Workspace: prismWS, Harness: "opencode"},
			{ID: "other", Name: "Other", Workspace: otherWS, Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", Port: 3789, APIToken: "admin-secret"})
	defer srv.Shutdown(t.Context())
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	prismTok := h.GetOrIssueBotToken("prism")
	prismSubTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "prism", TaskID: "tsk_sub_pin"})
	defer h.RevokeScopedToken(prismSubTok)
	chiefTok := h.GetOrIssueBotToken("chief")

	doReq := func(tok, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.srv.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Non-Chief bot (prism) can pin, list, and unpin its own workspace artifacts via HTTP.
	rec := doReq(prismTok, http.MethodPost, "/api/bots/prism/pinned-artifacts", `{"path":"DELIVERABLES.md","title":"Product Ledger"}`)
	tbFailIf(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Product Ledger"),
		"prism self POST pin status=%d body=%s", rec.Code, rec.Body.String())

	rec = doReq(prismTok, http.MethodGet, "/api/bots/prism/pinned-artifacts", "")
	tbFailIf(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "DELIVERABLES.md"),
		"prism self GET pinned status=%d body=%s", rec.Code, rec.Body.String())

	rec = doReq(prismTok, http.MethodPost, "/api/bots/prism/pinned-artifacts/unpin", `{"path":"DELIVERABLES.md"}`)
	tbFailIf(t, rec.Code != http.StatusOK, "prism self POST unpin status=%d body=%s", rec.Code, rec.Body.String())

	// 2. Non-Chief bot (prism) via MCP `pin_artifact` tool (pin, list, unpin) with real bot-scoped token.
	mcpSrv := mcp.NewServerWithOptions(mcp.ServerOptions{
		HubURL:    ts.URL,
		Token:     prismTok,
		SelfBotID: "prism",
		Toolset:   mcp.ToolsetCore,
	})
	ctx := context.Background()
	outPin, isErr := mcpSrv.CallToolDirect(ctx, "call_tool", json.RawMessage(`{"name":"pin_artifact","arguments":{"action":"pin","path":"DELIVERABLES.md","title":"Product Deliverables"}}`))
	tbFailIf(t, isErr || !strings.Contains(outPin, "Product Deliverables"),
		"prism MCP pin_artifact pin failed: isErr=%v out=%s", isErr, outPin)

	outList, isErr := mcpSrv.CallToolDirect(ctx, "call_tool", json.RawMessage(`{"name":"pin_artifact","arguments":{"action":"list"}}`))
	tbFailIf(t, isErr || !strings.Contains(outList, "DELIVERABLES.md"),
		"prism MCP pin_artifact list failed: isErr=%v out=%s", isErr, outList)

	outUnpin, isErr := mcpSrv.CallToolDirect(ctx, "call_tool", json.RawMessage(`{"name":"pin_artifact","arguments":{"action":"unpin","path":"DELIVERABLES.md"}}`))
	tbFailIf(t, isErr, "prism MCP pin_artifact unpin failed: out=%s", outUnpin)

	// 3. Non-Chief bot (prism) and its sub-task are strictly forbidden (403) from accessing another bot's pinned artifacts.
	for _, tokCase := range []struct {
		name, tok string
	}{
		{"prism_main", prismTok},
		{"prism_sub", prismSubTok},
	} {
		for _, rCase := range []struct {
			method, path, body string
		}{
			{http.MethodGet, "/api/bots/other/pinned-artifacts", ""},
			{http.MethodPost, "/api/bots/other/pinned-artifacts", `{"path":"SPEC.md","title":"Hijack"}`},
			{http.MethodPost, "/api/bots/other/pinned-artifacts/unpin", `{"path":"SPEC.md"}`},
		} {
			r := doReq(tokCase.tok, rCase.method, rCase.path, rCase.body)
			tbFailIf(t, r.Code != http.StatusForbidden,
				"%s %s %s status=%d body=%s, want 403", tokCase.name, rCase.method, rCase.path, r.Code, r.Body.String())
		}
	}

	// 4. Non-Chief sub-task can manage its own bot's pinned artifacts.
	rec = doReq(prismSubTok, http.MethodPost, "/api/bots/prism/pinned-artifacts", `{"path":"ROADMAP.md","title":"Roadmap"}`)
	tbFailIf(t, rec.Code != http.StatusOK, "prism sub-task self pin status=%d body=%s", rec.Code, rec.Body.String())
	rec = doReq(prismSubTok, http.MethodGet, "/api/bots/prism/pinned-artifacts", "")
	tbFailIf(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ROADMAP.md"),
		"prism sub-task self list status=%d body=%s", rec.Code, rec.Body.String())
	rec = doReq(prismSubTok, http.MethodPost, "/api/bots/prism/pinned-artifacts/unpin", `{"path":"ROADMAP.md"}`)
	tbFailIf(t, rec.Code != http.StatusOK, "prism sub-task self unpin status=%d body=%s", rec.Code, rec.Body.String())

	// 5. Chief (Primary Bot) and admin tokens retain full access to other bots' pinned artifacts.
	for _, priv := range []struct {
		name, tok string
	}{
		{"chief", chiefTok},
		{"admin", "admin-secret"},
	} {
		rPin := doReq(priv.tok, http.MethodPost, "/api/bots/other/pinned-artifacts", `{"path":"SPEC.md","title":"Shared Spec"}`)
		tbFailIf(t, rPin.Code != http.StatusOK, "%s POST other pin status=%d body=%s", priv.name, rPin.Code, rPin.Body.String())
		rList := doReq(priv.tok, http.MethodGet, "/api/bots/other/pinned-artifacts", "")
		tbFailIf(t, rList.Code != http.StatusOK || !strings.Contains(rList.Body.String(), "SPEC.md"),
			"%s GET other pinned status=%d body=%s", priv.name, rList.Code, rList.Body.String())
		rUnpin := doReq(priv.tok, http.MethodPost, "/api/bots/other/pinned-artifacts/unpin", `{"path":"SPEC.md"}`)
		tbFailIf(t, rUnpin.Code != http.StatusOK, "%s POST other unpin status=%d body=%s", priv.name, rUnpin.Code, rUnpin.Body.String())
	}

	// 6. Handler defense-in-depth rejects cross-bot scoped principals even if invoked directly.
	scopedPrism := authPrincipal{Kind: principalScoped, BotID: "prism"}
	for _, hCase := range []struct {
		name   string
		method string
		path   string
		body   string
		fn     func(http.ResponseWriter, *http.Request)
	}{
		{"list", http.MethodGet, "/api/bots/other/pinned-artifacts", "", srv.handleListPinnedArtifacts},
		{"pin", http.MethodPost, "/api/bots/other/pinned-artifacts", `{"path":"SPEC.md"}`, srv.handlePinArtifact},
		{"unpin", http.MethodPost, "/api/bots/other/pinned-artifacts/unpin", `{"path":"SPEC.md"}`, srv.handleUnpinArtifact},
	} {
		req := httptest.NewRequest(hCase.method, hCase.path, strings.NewReader(hCase.body))
		req = req.WithContext(withAuthPrincipal(req.Context(), scopedPrism))
		req.SetPathValue("id", "other")
		r := httptest.NewRecorder()
		hCase.fn(r, req)
		tbFailIf(t, r.Code != http.StatusForbidden, "direct %s cross-bot status=%d body=%s, want 403", hCase.name, r.Code, r.Body.String())
	}
}
