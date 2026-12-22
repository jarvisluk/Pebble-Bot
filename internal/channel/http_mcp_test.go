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
