package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHTTPMCPServersAndComputerUseBlock(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port":3789}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := hub.New(&config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: dir,
	}, nil, nil, nil)
	s := &HTTPServer{hub: h}

	// PATCH to disable a server
	body := bytes.NewBufferString(`{"serverName":"magpie","enabled":false}`)
	req := httptest.NewRequest(http.MethodPatch, "/api/mcp/servers", body)
	rec := httptest.NewRecorder()
	s.handleMCPServersPatch(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/mcp/servers status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Deny []string `json:"deny"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Deny) != 1 || resp.Deny[0] != "magpie" {
		t.Fatalf("expected deny=[magpie], got %v", resp.Deny)
	}

	// computer_use scoped worker must be blocked from catalog, call, and servers list
	cuCtx := withAuthPrincipal(req.Context(), authPrincipal{Kind: principalScoped, Role: "computer_use"})
	for _, tc := range []struct {
		name string
		fn   http.HandlerFunc
		req  *http.Request
	}{
		{"catalog", s.handleMCPCatalog, httptest.NewRequest(http.MethodGet, "/api/mcp/catalog", nil).WithContext(cuCtx)},
		{"call", s.handleMCPCall, httptest.NewRequest(http.MethodPost, "/api/mcp/call", bytes.NewBufferString(`{"serverId":"magpie","toolName":"ping"}`)).WithContext(cuCtx)},
		{"servers", s.handleMCPServersList, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil).WithContext(cuCtx)},
	} {
		r := httptest.NewRecorder()
		tc.fn(r, tc.req)
		if r.Code != http.StatusForbidden {
			t.Fatalf("%s expected 403 for computer_use, got %d (%s)", tc.name, r.Code, r.Body.String())
		}
	}

	// device token must be blocked from mcp.call
	devCtx := withAuthPrincipal(req.Context(), authPrincipal{Kind: principalDevice})
	devRec := httptest.NewRecorder()
	s.handleMCPCall(devRec, httptest.NewRequest(http.MethodPost, "/api/mcp/call", bytes.NewBufferString(`{"serverId":"magpie","toolName":"ping"}`)).WithContext(devCtx))
	if devRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for device token mcp.call, got %d", devRec.Code)
	}
}

func TestHTTPMCPAndModelsETagAndEmptyServersArray(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	cfgPath := filepath.Join(dir, "bots.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port":3789}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := hub.New(&config.HubConfig{
		ConfigPath:  cfgPath,
		ProjectRoot: dir,
	}, nil, nil, nil)
	t.Cleanup(h.Close)
	s := &HTTPServer{hub: h}

	// /api/mcp/servers must return [] (not null) when empty and support ETag/304.
	r1 := httptest.NewRecorder()
	s.handleMCPServersList(r1, httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil))
	if r1.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/servers status=%d body=%s", r1.Code, r1.Body.String())
	}
	var rawServers map[string]json.RawMessage
	if err := json.Unmarshal(r1.Body.Bytes(), &rawServers); err != nil {
		t.Fatal(err)
	}
	if string(bytes.TrimSpace(rawServers["servers"])) != "[]" {
		t.Fatalf("expected servers=[], got %s", string(rawServers["servers"]))
	}
	etagServers := r1.Header().Get("ETag")
	if etagServers == "" {
		t.Fatal("expected ETag on /api/mcp/servers")
	}
	reqServers304 := httptest.NewRequest(http.MethodGet, "/api/mcp/servers", nil)
	reqServers304.Header.Set("If-None-Match", etagServers)
	r1b := httptest.NewRecorder()
	s.handleMCPServersList(r1b, reqServers304)
	if r1b.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on /api/mcp/servers, got %d", r1b.Code)
	}

	// /api/mcp/catalog must support ETag/304.
	r2 := httptest.NewRecorder()
	s.handleMCPCatalog(r2, httptest.NewRequest(http.MethodGet, "/api/mcp/catalog", nil))
	if r2.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/catalog status=%d body=%s", r2.Code, r2.Body.String())
	}
	etagCat := r2.Header().Get("ETag")
	if etagCat == "" {
		t.Fatal("expected ETag on /api/mcp/catalog")
	}
	reqCat304 := httptest.NewRequest(http.MethodGet, "/api/mcp/catalog", nil)
	reqCat304.Header.Set("If-None-Match", etagCat)
	r2b := httptest.NewRecorder()
	s.handleMCPCatalog(r2b, reqCat304)
	if r2b.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on /api/mcp/catalog, got %d", r2b.Code)
	}

	// /api/models must support ETag/304.
	r3 := httptest.NewRecorder()
	s.handleModels(r3, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	if r3.Code != http.StatusOK {
		t.Fatalf("GET /api/models status=%d body=%s", r3.Code, r3.Body.String())
	}
	etagModels := r3.Header().Get("ETag")
	if etagModels == "" {
		t.Fatal("expected ETag on /api/models")
	}
	reqModels304 := httptest.NewRequest(http.MethodGet, "/api/models", nil)
	reqModels304.Header.Set("If-None-Match", etagModels)
	r3b := httptest.NewRecorder()
	s.handleModels(r3b, reqModels304)
	if r3b.Code != http.StatusNotModified {
		t.Fatalf("expected 304 on /api/models, got %d", r3b.Code)
	}
}

func TestHandleMCPToolEventValidationAndAuth(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"mcp-tok"},"bots":[{"id":"a","name":"A"}]}`)

	t.Run("rejects_device_principal", func(t *testing.T) {
		body := `{"targetTool":"fs.read"}`
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/tool-event", strings.NewReader(body))
		req = req.WithContext(withAuthPrincipal(req.Context(), authPrincipal{Kind: principalDevice, DeviceID: "dev-1"}))
		rr := httptest.NewRecorder()
		srv.handleMCPToolEvent(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("rejects_missing_target_tool", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/tool-event", strings.NewReader(`{"tool":"call_tool"}`))
		rr := httptest.NewRecorder()
		srv.handleMCPToolEvent(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("rejects_oversized_fields", func(t *testing.T) {
		cases := []struct {
			name    string
			payload map[string]any
			wantSub string
		}{
			{"tool", map[string]any{"tool": strings.Repeat("t", maxMCPTelemetryToolLen+1), "targetTool": "ok"}, "tool"},
			{"targetTool", map[string]any{"targetTool": strings.Repeat("x", maxMCPTelemetryTargetToolLen+1)}, "targetTool"},
			{"nodeId", map[string]any{"targetTool": "ok", "nodeId": strings.Repeat("n", maxMCPTelemetryNodeIDLen+1)}, "nodeId"},
			{"serverId", map[string]any{"targetTool": "ok", "serverId": strings.Repeat("s", maxMCPTelemetryServerIDLen+1)}, "serverId"},
			{"errorCode", map[string]any{"targetTool": "ok", "errorCode": strings.Repeat("e", maxMCPTelemetryErrorCodeLen+1)}, "errorCode"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b, _ := json.Marshal(tc.payload)
				req := httptest.NewRequest(http.MethodPost, "/api/mcp/tool-event", bytes.NewReader(b))
				rr := httptest.NewRecorder()
				srv.handleMCPToolEvent(rr, req)
				if rr.Code != http.StatusBadRequest {
					t.Fatalf("%s: status = %d, want 400; body=%s", tc.name, rr.Code, rr.Body.String())
				}
				if !strings.Contains(rr.Body.String(), tc.wantSub) {
					t.Fatalf("%s: body %q missing %q", tc.name, rr.Body.String(), tc.wantSub)
				}
			})
		}
	})

	t.Run("accepts_valid_and_truncates_error_brief", func(t *testing.T) {
		task, err := srv.hub.Store().CreateBotTask(state.BotTask{
			BotID:    "a",
			Kind:     state.TaskKindWorker,
			Prompt:   "mcp telemetry test",
			Status:   state.TaskStatusRunning,
			DeviceID: "local",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("CreateBotTask: %v", err)
		}
		longBrief := strings.Repeat("b", maxMCPTelemetryErrorBriefLen+100)
		payload := map[string]any{
			"tool":       "call_tool",
			"targetTool": "fs.read",
			"nodeId":     "node-1",
			"serverId":   "srv-1",
			"isError":    true,
			"errorCode":  "E_TIMEOUT",
			"errorBrief": longBrief,
		}
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/mcp/tool-event", bytes.NewReader(b))
		req = req.WithContext(withAuthPrincipal(req.Context(), authPrincipal{Kind: principalScoped, BotID: "a", TaskID: task.ID}))
		rr := httptest.NewRecorder()
		srv.handleMCPToolEvent(rr, req)
		if rr.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204; body=%s", rr.Code, rr.Body.String())
		}

		events, err := srv.hub.Store().ListBotTaskEvents(task.ID, 0, 20)
		if err != nil {
			t.Fatalf("ListBotTaskEvents: %v", err)
		}
		var found bool
		for _, ev := range events {
			if ev.EventType == state.TaskEventToolUse {
				found = true
				raw, err := json.Marshal(ev.Payload)
				if err != nil {
					t.Fatalf("marshal payload: %v", err)
				}
				var p struct {
					Tool       string `json:"tool"`
					TargetTool string `json:"targetTool"`
					NodeID     string `json:"nodeId"`
					ServerID   string `json:"serverId"`
					IsError    bool   `json:"isError"`
					ErrorCode  string `json:"errorCode"`
					ErrorBrief string `json:"errorBrief"`
				}
				if err := json.Unmarshal(raw, &p); err != nil {
					t.Fatalf("unmarshal payload: %v", err)
				}
				if p.Tool != "call_tool" || p.TargetTool != "fs.read" || p.NodeID != "node-1" || p.ServerID != "srv-1" || !p.IsError || p.ErrorCode != "E_TIMEOUT" {
					t.Fatalf("unexpected telemetry payload: %+v", p)
				}
				if runeCount := utf8.RuneCountInString(p.ErrorBrief); runeCount == 0 || runeCount > 200 {
					t.Fatalf("errorBrief rune count = %d, want (0, 200]", runeCount)
				}
			}
		}
		if !found {
			t.Fatalf("expected persisted TaskEventToolUse event, got %d events", len(events))
		}
	})

	t.Run("truncates_multibyte_error_brief_without_splitting_utf8", func(t *testing.T) {
		task, err := srv.hub.Store().CreateBotTask(state.BotTask{
			BotID:    "a",
			Kind:     state.TaskKindWorker,
			Prompt:   "mcp telemetry utf8 test",
			Status:   state.TaskStatusRunning,
			DeviceID: "local",
			Delivery: state.TaskDeliverySilent,
		})
		if err != nil {
			t.Fatalf("CreateBotTask: %v", err)
		}
		// Ensure the 512-byte boundary lands inside a multibyte rune for both CJK (3-byte) and emoji (4-byte).
		cases := []struct {
			name  string
			brief string
		}{
			{"cjk_crosses_512_bytes", "a" + strings.Repeat("你", 200)},
			{"emoji_crosses_512_bytes", "ab" + strings.Repeat("🚀", 150)},
		}
		for _, tc := range cases {
			if len(tc.brief) <= maxMCPTelemetryErrorBriefLen {
				t.Fatalf("%s: expected byte len > %d, got %d", tc.name, maxMCPTelemetryErrorBriefLen, len(tc.brief))
			}
			payload := map[string]any{
				"tool":       "call_tool",
				"targetTool": "fs.read",
				"nodeId":     "node-1",
				"serverId":   "srv-1",
				"isError":    true,
				"errorCode":  "E_UTF8",
				"errorBrief": tc.brief,
			}
			b, _ := json.Marshal(payload)
			req := httptest.NewRequest(http.MethodPost, "/api/mcp/tool-event", bytes.NewReader(b))
			req = req.WithContext(withAuthPrincipal(req.Context(), authPrincipal{Kind: principalScoped, BotID: "a", TaskID: task.ID}))
			rr := httptest.NewRecorder()
			srv.handleMCPToolEvent(rr, req)
			if rr.Code != http.StatusNoContent {
				t.Fatalf("%s: status = %d, want 204; body=%s", tc.name, rr.Code, rr.Body.String())
			}
		}
		events, err := srv.hub.Store().ListBotTaskEvents(task.ID, 0, 20)
		if err != nil {
			t.Fatalf("ListBotTaskEvents: %v", err)
		}
		var checked int
		for _, ev := range events {
			if ev.EventType != state.TaskEventToolUse {
				continue
			}
			checked++
			raw, err := json.Marshal(ev.Payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			var p struct {
				ErrorBrief string `json:"errorBrief"`
			}
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}
			if !utf8.ValidString(p.ErrorBrief) {
				t.Fatalf("errorBrief is not valid UTF-8: %q", p.ErrorBrief)
			}
			if strings.HasSuffix(p.ErrorBrief, "…") {
				t.Fatalf("errorBrief must not append ellipsis: %q", p.ErrorBrief)
			}
			if runeCount := utf8.RuneCountInString(p.ErrorBrief); runeCount == 0 || runeCount > 200 {
				t.Fatalf("errorBrief rune count = %d, want (0, 200]", runeCount)
			}
		}
		if checked != len(cases) {
			t.Fatalf("checked %d TaskEventToolUse events, want %d", checked, len(cases))
		}
	})
}
