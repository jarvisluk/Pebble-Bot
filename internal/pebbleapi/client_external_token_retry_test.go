package pebbleapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestDoJSONExternalAgentToken401ForceRefreshRetry(t *testing.T) {
	tmpDir := t.TempDir()
	tokenPath := filepath.Join(tmpDir, "agent-vault.token")
	oldTok := "ext-tok-11111111"
	newTok := "ext-tok-22222222"
	if err := os.WriteFile(tokenPath, []byte(oldTok), 0o600); err != nil {
		t.Fatalf("write initial token: %v", err)
	}
	origInfo, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("stat initial token: %v", err)
	}
	t.Setenv("PEBBLE_AGENT_VAULT_TOKEN_FILE", tokenPath)

	// Reset package cache so test starts deterministically.
	extAgentTokenCacheMu.Lock()
	extAgentTokenCache = cachedTokenFile{}
	extAgentTokenCacheMu.Unlock()

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+newTok {
			if n == 1 {
				// Overwrite token with identical length and preserved mtime to
				// verify 401 retry bypasses the mtime+size cache.
				_ = os.WriteFile(tokenPath, []byte(newTok), 0o600)
				_ = os.Chtimes(tokenPath, origInfo.ModTime(), origInfo.ModTime())
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "attempts": n})
	}))
	defer srv.Close()

	// Case 1: no configPath, external agent token GET endpoint (/api/vault/items).
	cli := NewClient(Options{HubURL: srv.URL})
	raw, err := cli.ListVaultItems(context.Background(), "", "")
	if err != nil {
		t.Fatalf("ListVaultItems failed after token rotation: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts (401 + single retry), got %d", attempts.Load())
	}
	var res map[string]any
	if err := json.Unmarshal(raw, &res); err != nil || res["ok"] != true {
		t.Fatalf("unexpected response: %s (err=%v)", string(raw), err)
	}

	// Case 2: configPath set to an empty config without API token must still fall
	// through to external agent token refresh on 401.
	emptyCfg := filepath.Join(tmpDir, "config.json")
	if err := os.WriteFile(emptyCfg, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write empty config: %v", err)
	}
	oldTok2 := "ext-tok-33333333"
	newTok2 := "ext-tok-44444444"
	if err := os.WriteFile(tokenPath, []byte(oldTok2), 0o600); err != nil {
		t.Fatalf("write second initial token: %v", err)
	}
	origInfo2, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("stat second initial token: %v", err)
	}
	extAgentTokenCacheMu.Lock()
	extAgentTokenCache = cachedTokenFile{}
	extAgentTokenCacheMu.Unlock()

	var attempts2 atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts2.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+newTok2 {
			if n == 1 {
				_ = os.WriteFile(tokenPath, []byte(newTok2), 0o600)
				_ = os.Chtimes(tokenPath, origInfo2.ModTime(), origInfo2.ModTime())
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv2.Close()

	cli2 := NewClient(Options{HubURL: srv2.URL, ConfigPath: emptyCfg})
	if _, err := cli2.CheckoutVault(context.Background(), VaultCheckoutRequest{Query: "github"}); err != nil {
		t.Fatalf("CheckoutVault with empty configPath failed: %v", err)
	}
	if attempts2.Load() != 2 {
		t.Fatalf("expected 2 attempts with empty configPath, got %d", attempts2.Load())
	}
}
