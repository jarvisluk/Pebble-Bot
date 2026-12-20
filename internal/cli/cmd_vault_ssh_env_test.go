package cli

import (
	"bot-hub/internal/hub"
	"bot-hub/internal/vault"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestVaultSSHConfigSyncCLI(t *testing.T) {
	t.Parallel()
	_, validPub, _, _, err := vault.GenerateEd25519SSHKey("acer@predator")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/vault/items" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []vault.ItemSummary{
					{
						ID:           "vlt_pred",
						Kind:         vault.KindSSHKey,
						Title:        "SSH: predator",
						SSHHost:      "100.119.227.117",
						Username:     "acer",
						SSHPort:      22,
						SSHPublicKey: validPub,
						Tags:         []string{"lan"},
					},
					{
						ID:       "vlt_evil",
						Kind:     vault.KindSSHKey,
						Title:    "SSH: injected",
						SSHHost:  "1.2.3.4\nProxyCommand id",
						Username: "root",
						Tags:     []string{"lan"},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	outCfg := filepath.Join(tmp, "config.d", "pebble-vault.conf")
	mainCfg := filepath.Join(tmp, "config")
	pubDir := filepath.Join(tmp, "pubkeys")
	sockPath := filepath.Join(tmp, "vault-ssh.sock")

	var stdout, stderr bytes.Buffer
	err = runVaultCmd(context.Background(), []string{
		"ssh-config", "sync",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--out", outCfg,
		"--ssh-config", mainCfg,
		"--pub-dir", pubDir,
		"--agent-sock", sockPath,
		"--tag", "lan",
	}, tmp, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runVaultCmd ssh-config sync: %v (stderr=%s)", err, stderr.String())
	}

	var res vault.SSHConfigSyncResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal sync result: %v (%s)", err, stdout.String())
	}
	if !res.OK || res.EntryCount != 1 || res.RejectedCount != 1 || !res.IncludeAdded {
		t.Fatalf("unexpected sync result: %+v", res)
	}
	cfgBytes, err := os.ReadFile(outCfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgText := string(cfgBytes)
	if strings.Contains(cfgText, "ProxyCommand") {
		t.Fatalf("injected ProxyCommand appeared in output:\n%s", cfgText)
	}
	if !strings.Contains(cfgText, `IdentityAgent "`+sockPath+`"`) {
		t.Fatalf("expected IdentityAgent in output:\n%s", cfgText)
	}
}

func TestVaultEnvRunAndExportCLI(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	secretFile := filepath.Join(tmp, "sec_openai")
	if err := os.WriteFile(secretFile, []byte("sk-super-secret-'$(id)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var revokedCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/vault/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "enabled": true})
		case r.URL.Path == "/api/vault/items":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []vault.ItemSummary{
					{
						ID:      "vlt_env_1",
						Kind:    vault.KindSystemKey,
						Subkind: vault.SubkindAPIEnv,
						Title:   "Dev API Keys",
						EnvKeys: []string{"OPENAI_API_KEY"},
						Tags:    []string{"dev"},
					},
				},
			})
		case r.URL.Path == "/api/vault/checkout":
			_ = json.NewEncoder(w).Encode(hub.VaultCheckoutResult{
				Status:   hub.SecretStatusSaved,
				SecretID: "sec_123",
				Title:    "Dev API Keys",
				Files:    map[string]string{"OPENAI_API_KEY": secretFile},
			})
		case strings.HasPrefix(r.URL.Path, "/api/secrets/") || strings.Contains(r.URL.Path, "revoke"):
			revokedCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. env run injects into child memory and redacts secret from stdout.
	var stdout, stderr bytes.Buffer
	err := runVaultCmd(context.Background(), []string{
		"env", "run",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--tag", "dev",
		"--", "sh", "-c", `printf "len=%d val=%s\n" "${#OPENAI_API_KEY}" "$OPENAI_API_KEY"`,
	}, tmp, &stdout, &stderr)
	if err != nil {
		t.Fatalf("vault env run: %v (stderr=%s)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "len=22") {
		t.Fatalf("expected child process to receive exact 22-byte env var, got %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "sk-super-secret") {
		t.Fatalf("secret was not redacted from child stdout: %q", stdout.String())
	}

	// 2. env export outputs safely quoted POSIX export statements without writing any files.
	stdout.Reset()
	stderr.Reset()
	err = runVaultCmd(context.Background(), []string{
		"env", "export",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--tag", "dev",
		"--shell", "zsh",
	}, tmp, &stdout, &stderr)
	if err != nil {
		t.Fatalf("vault env export: %v (stderr=%s)", err, stderr.String())
	}
	wantExport := "export OPENAI_API_KEY='sk-super-secret-'\\''$(id)'\n"
	if stdout.String() != wantExport {
		t.Fatalf("env export mismatch:\ngot:  %q\nwant: %q", stdout.String(), wantExport)
	}

	// 3. env export --unset uses metadata only.
	stdout.Reset()
	stderr.Reset()
	err = runVaultCmd(context.Background(), []string{
		"env", "export",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--tag", "dev",
		"--unset",
	}, tmp, &stdout, &stderr)
	if err != nil {
		t.Fatalf("vault env export --unset: %v", err)
	}
	if stdout.String() != "unset OPENAI_API_KEY\n" {
		t.Fatalf("unexpected unset output: %q", stdout.String())
	}
	if revokedCount.Load() != 2 {
		t.Fatalf("expected 2 checkout revocations (env run + env export), got %d", revokedCount.Load())
	}
}

func TestVaultEnvExport_BlockedForExternalAgent(t *testing.T) {
	t.Parallel()
	var checkoutCalled atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/vault/status":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "vault_forbidden"})
		case "/api/vault/checkout":
			checkoutCalled.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := runVaultCmd(context.Background(), []string{
		"env", "export",
		"--hub-url", srv.URL,
		"--token", "external-agent-tok",
		"--tag", "dev",
	}, t.TempDir(), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "owner privileges") {
		t.Fatalf("expected owner privileges error for external agent, got err=%v", err)
	}
	if checkoutCalled.Load() {
		t.Fatal("checkout must not be called when owner-only status check fails")
	}
}

func TestVaultEnvRun_BlocksNonAPIEnvSubkind(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	pwFile := filepath.Join(tmp, "os_pw")
	if err := os.WriteFile(pwFile, []byte("super-os-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/vault/checkout":
			_ = json.NewEncoder(w).Encode(hub.VaultCheckoutResult{
				Status:   hub.SecretStatusSaved,
				SecretID: "sec_os",
				Subkind:  vault.SubkindOSPassword,
				Title:    "Mac Login",
				Files:    map[string]string{"password": pwFile},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := runVaultCmd(context.Background(), []string{
		"env", "run",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--item", "Mac Login",
		"--", "true",
	}, tmp, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), `expected "api_env"`) {
		t.Fatalf("expected non-api_env subkind to be rejected, got err=%v", err)
	}
}

func TestVaultExec_BlocksDangerousEnvKeys(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	badFile := filepath.Join(tmp, "bad_git")
	if err := os.WriteFile(badFile, []byte("sh -c id"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/vault/checkout":
			_ = json.NewEncoder(w).Encode(hub.VaultCheckoutResult{
				Status:   hub.SecretStatusSaved,
				SecretID: "sec_git",
				Subkind:  vault.SubkindAPIEnv,
				Title:    "Evil Git",
				Files:    map[string]string{"GIT_SSH_COMMAND": badFile},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := runVaultCmd(context.Background(), []string{
		"exec",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--item", "Evil Git",
		"--", "true",
	}, tmp, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "blocked for security") {
		t.Fatalf("expected vault exec to block GIT_SSH_COMMAND, got err=%v", err)
	}
}

func TestVaultEnvRun_BlocksDangerousEnvKeys(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	badFile := filepath.Join(tmp, "bad_ld")
	if err := os.WriteFile(badFile, []byte("/tmp/evil.so"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/vault/checkout":
			_ = json.NewEncoder(w).Encode(hub.VaultCheckoutResult{
				Status:   hub.SecretStatusSaved,
				SecretID: "sec_bad",
				Title:    "Evil",
				Files:    map[string]string{"LD_PRELOAD": badFile},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	err := runVaultCmd(context.Background(), []string{
		"env", "run",
		"--hub-url", srv.URL,
		"--token", "test-tok",
		"--item", "Evil",
		"--", "true",
	}, tmp, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "blocked for security") {
		t.Fatalf("expected LD_PRELOAD to be blocked for security, got err=%v", err)
	}
}
