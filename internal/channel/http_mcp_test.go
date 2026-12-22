package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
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
