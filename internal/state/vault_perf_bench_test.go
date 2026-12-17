package state_test

import (
	"bot-hub/internal/secretstore"
	"bot-hub/internal/state"
	"bot-hub/internal/vault"
	"bytes"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func setupBenchVault(b *testing.B, n int) (*state.Store, *vault.Service, string, []string) {
	b.Helper()
	dir := b.TempDir()
	st, err := state.NewStore(filepath.Join(dir, "state.db"))
	if err != nil {
		b.Fatalf("NewStore: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	svc, err := vault.NewService(vault.ServiceOptions{
		StateDir: filepath.Join(dir, "vault"),
		Store:    st,
		HostIDProvider: func() string {
			return "bench-host"
		},
	})
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}
	b.Cleanup(svc.Close)

	var targetLoginID string
	var envRefs []string
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			pw := fmt.Sprintf("super-secret-pass-%d", i)
			totp := "JBSWY3DPEHPK3PXP"
			sum, err := svc.UpsertItem(vault.UpsertInput{
				Kind:       vault.KindWebsiteLogin,
				Title:      fmt.Sprintf("Service %d", i),
				URL:        fmt.Sprintf("https://app%d.example.com/login", i),
				Username:   fmt.Sprintf("user%d@example.com", i),
				Password:   &pw,
				TOTPSecret: &totp,
			})
			if err != nil {
				b.Fatalf("upsert login: %v", err)
			}
			if i == n/2-(n/2)%4 {
				targetLoginID = sum.ID
			}
		case 1:
			k1 := fmt.Sprintf("API_KEY_%d", i)
			k2 := fmt.Sprintf("API_SECRET_%d", i)
			_, err := svc.UpsertItem(vault.UpsertInput{
				Kind:    vault.KindSystemKey,
				Subkind: vault.SubkindAPIEnv,
				Title:   fmt.Sprintf("Bundle %d", i),
				Env:     map[string]string{k1: "val1-" + k1, k2: "val2-" + k2},
			})
			if err != nil {
				b.Fatalf("upsert env: %v", err)
			}
			if len(envRefs) < 6 {
				envRefs = append(envRefs, k1)
			}
		case 2:
			_, err := svc.UpsertItem(vault.UpsertInput{
				Kind:            vault.KindPasskey,
				Title:           fmt.Sprintf("Passkey %d", i),
				PasskeyRPID:     fmt.Sprintf("app%d.example.com", i),
				Username:        fmt.Sprintf("user%d@example.com", i),
				GeneratePasskey: true,
			})
			if err != nil {
				b.Fatalf("upsert passkey: %v", err)
			}
		default:
			pw := fmt.Sprintf("sudo-pass-%d", i)
			_, err := svc.UpsertItem(vault.UpsertInput{
				Kind:         vault.KindSystemKey,
				Subkind:      vault.SubkindOSPassword,
				Title:        fmt.Sprintf("Node %d sudo", i),
				TargetNodeID: fmt.Sprintf("node-%d", i),
				Password:     &pw,
			})
			if err != nil {
				b.Fatalf("upsert sys: %v", err)
			}
		}
	}
	return st, svc, targetLoginID, envRefs
}

func BenchmarkVault_LoadItemForExecution_200(b *testing.B) {
	_, svc, targetID, _ := setupBenchVault(b, 200)
	b.Run("ByURL", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cands, err := svc.LoadItemForExecution("https://app100.example.com/login", vault.KindWebsiteLogin, "local", "bot-1")
			if err != nil || len(cands) == 0 {
				b.Fatalf("LoadItemForExecution failed: len=%d err=%v", len(cands), err)
			}
		}
	})
	b.Run("ByID", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			cands, err := svc.LoadItemForExecution(targetID, "", "local", "bot-1")
			if err != nil || len(cands) != 1 {
				b.Fatalf("LoadItemForExecution by ID failed: len=%d err=%v", len(cands), err)
			}
		}
	})
}

func BenchmarkVault_ResolveEnvRefs_200(b *testing.B) {
	_, svc, _, envRefs := setupBenchVault(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, _, missing, err := svc.ResolveEnvRefs(envRefs, "local", "bot-1")
		if err != nil || len(missing) > 0 || len(env) != len(envRefs) {
			b.Fatalf("ResolveEnvRefs: env=%d missing=%v err=%v", len(env), missing, err)
		}
	}
}

func BenchmarkVault_DecryptPayload(b *testing.B) {
	st, svc, targetID, _ := setupBenchVault(b, 20)
	rec, ok, err := st.GetVaultRecord(targetID, false)
	if err != nil || !ok {
		b.Fatalf("GetVaultRecord: ok=%v err=%v", ok, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := svc.DecryptRecord(rec); err != nil {
			b.Fatalf("DecryptRecord: %v", err)
		}
	}
}

func BenchmarkVault_RecordUsage(b *testing.B) {
	st, svc, targetID, _ := setupBenchVault(b, 20)
	rec, _, _ := st.GetVaultRecord(targetID, false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		svc.RecordUsage(rec, "bot", "bot-1", "/tmp", "checkout")
	}
}

func BenchmarkVault_VerifyExternalAgentToken(b *testing.B) {
	_, svc, _, _ := setupBenchVault(b, 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = svc.VerifyExternalAgentToken("pbl_vag_invalid_token_00000000000000000000000000")
	}
}

func BenchmarkVault_SecretStore_WriteFilesAndRevoke(b *testing.B) {
	ss, err := secretstore.New(filepath.Join(b.TempDir(), "secrets"))
	if err != nil {
		b.Fatalf("secretstore.New: %v", err)
	}
	defer ss.Close()
	vals := map[string]string{
		"username": "alice@example.com",
		"password": "s3cr3t-password-value",
		"otp":      "123456",
		"api_key":  "sk-live-0123456789abcdef",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := fmt.Sprintf("sec_%d", i)
		if _, _, err := ss.WriteFiles(id, vals, 5*time.Minute); err != nil {
			b.Fatalf("WriteFiles: %v", err)
		}
		ss.Revoke(id)
	}
}

func BenchmarkVault_RedactWriter(b *testing.B) {
	chunk := bytes.Repeat([]byte("INFO deploying service with token=sk-live-0123456789abcdef ok\n"), 8)
	secrets := []string{"sk-live-0123456789abcdef", "super-secret-password-123", "ghp_abcdef1234567890"}
	var dst bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst.Reset()
		rw := secretstore.NewRedactWriter(&dst, secrets)
		for j := 0; j < 20; j++ {
			_, _ = rw.Write(chunk)
		}
		_ = rw.Flush()
	}
}
