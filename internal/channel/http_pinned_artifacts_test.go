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
