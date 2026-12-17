package vault

import (
	"fmt"
	"sync"
	"testing"
)

func seedBenchService(b *testing.B, count int) (*Service, []string, string) {
	b.Helper()
	st := newMemVaultBackend()
	svc, err := NewService(ServiceOptions{
		StateDir:       b.TempDir(),
		Store:          st,
		HostIDProvider: func() string { return "mac-mini" },
	})
	if err != nil {
		b.Fatalf("NewService: %v", err)
	}
	b.Cleanup(svc.Close)

	var envIDs []string
	var otpItemID string
	for i := 0; i < count; i++ {
		switch i % 4 {
		case 0:
			env := map[string]string{
				fmt.Sprintf("API_KEY_%04d", i):    fmt.Sprintf("sk-secret-%04d", i),
				fmt.Sprintf("API_SECRET_%04d", i): fmt.Sprintf("sec-val-%04d", i),
			}
			targetNode := ""
			if i%12 == 0 {
				targetNode = "mac-mini"
			}
			item, err := svc.UpsertItem(UpsertInput{
				Kind:         KindSystemKey,
				Subkind:      SubkindAPIEnv,
				Title:        fmt.Sprintf("Service Env %04d", i),
				Env:          env,
				TargetNodeID: targetNode,
				Tags:         []string{"prod", "api"},
				AllowedBots:  []string{"echo", "coder"},
			})
			if err != nil {
				b.Fatalf("UpsertItem api_env %d: %v", i, err)
			}
			envIDs = append(envIDs, item.ID)
		case 1:
			pw := fmt.Sprintf("P@ssw0rd-%04d!", i)
			var totpPtr *string
			if i%20 == 1 {
				t := "JBSWY3DPEHPK3PXP"
				totpPtr = &t
			}
			item, err := svc.UpsertItem(UpsertInput{
				Kind:        KindWebsiteLogin,
				Title:       fmt.Sprintf("App Portal %04d", i),
				URL:         fmt.Sprintf("https://app%04d.example.com/login", i),
				Username:    fmt.Sprintf("user%04d@example.com", i),
				Password:    &pw,
				TOTPSecret:  totpPtr,
				Tags:        []string{"web", "work"},
				AllowedBots: []string{"echo"},
			})
			if err != nil {
				b.Fatalf("UpsertItem login %d: %v", i, err)
			}
			if otpItemID == "" && totpPtr != nil {
				otpItemID = item.ID
			}
		case 2:
			pw := fmt.Sprintf("sudo-pw-%04d", i)
			_, err := svc.UpsertItem(UpsertInput{
				Kind:         KindSystemKey,
				Subkind:      SubkindOSPassword,
				Title:        fmt.Sprintf("Node %04d sudo", i),
				Username:     "admin",
				Password:     &pw,
				TargetNodeID: fmt.Sprintf("node-%04d", i),
			})
			if err != nil {
				b.Fatalf("UpsertItem os_password %d: %v", i, err)
			}
		case 3:
			pw := fmt.Sprintf("cloud-pw-%04d", i)
			_, err := svc.UpsertItem(UpsertInput{
				Kind:        KindWebsiteLogin,
				Title:       fmt.Sprintf("Cloud Console %04d", i),
				URL:         fmt.Sprintf("https://console%04d.cloud.internal", i),
				Username:    fmt.Sprintf("ops%04d", i),
				Password:    &pw,
				Tags:        []string{"infra"},
				AllowedBots: []string{"*"},
			})
			if err != nil {
				b.Fatalf("UpsertItem cloud login %d: %v", i, err)
			}
		}
	}
	return svc, envIDs, otpItemID
}

func BenchmarkServiceResolveEnvRefs(b *testing.B) {
	svc, envIDs, _ := seedBenchService(b, 500)
	refs := []string{
		envIDs[0],
		envIDs[len(envIDs)/2],
		"API_KEY_0012",
		"API_SECRET_0240",
		"API_KEY_0480",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resolved, _, missing, err := svc.ResolveEnvRefs(refs, "mac-mini", "echo")
		if err != nil || len(missing) != 0 || len(resolved) < 5 {
			b.Fatalf("ResolveEnvRefs failed: len=%d missing=%v err=%v", len(resolved), missing, err)
		}
	}
}

func BenchmarkServiceLoadItemForExecution(b *testing.B) {
	svc, _, _ := seedBenchService(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cands, err := svc.LoadItemForExecution("App Portal 0241", KindWebsiteLogin, "mac-mini", "echo")
		if err != nil || len(cands) != 1 {
			b.Fatalf("LoadItemForExecution failed: len=%d err=%v", len(cands), err)
		}
	}
}

func BenchmarkServiceListItemsFiltered(b *testing.B) {
	svc, _, _ := seedBenchService(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := svc.ListItems(KindWebsiteLogin, "app0241", "echo")
		if err != nil || len(items) != 1 {
			b.Fatalf("ListItems failed: len=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkServiceStatus(b *testing.B) {
	svc, _, _ := seedBenchService(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, err := svc.Status()
		if err != nil || st.TotalItems != 500 {
			b.Fatalf("Status failed: total=%d err=%v", st.TotalItems, err)
		}
	}
}

func BenchmarkServiceVerifyExternalAgentToken(b *testing.B) {
	svc, _, _ := seedBenchService(b, 20)
	tok := svc.store.GetVaultMeta(metaExternalAgentToken)
	if tok == "" {
		b.Fatal("expected external agent token")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !svc.VerifyExternalAgentToken(tok) {
			b.Fatal("VerifyExternalAgentToken returned false")
		}
	}
}

func BenchmarkKeyringDecryptPayload(b *testing.B) {
	svc, envIDs, _ := seedBenchService(b, 20)
	rec, ok, err := svc.store.GetVaultRecord(envIDs[0], false)
	if err != nil || !ok {
		b.Fatalf("GetVaultRecord: ok=%v err=%v", ok, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sec, err := svc.Keyring().DecryptPayload(rec)
		if err != nil || len(sec.Env) == 0 {
			b.Fatalf("DecryptPayload failed: err=%v", err)
		}
	}
}

func BenchmarkServiceGetOTP(b *testing.B) {
	svc, _, otpItemID := seedBenchService(b, 500)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := svc.GetOTP(OTPRequest{ItemID: otpItemID}, "echo", "bot", "echo", "", false)
		if err != nil || len(res.Code) != 6 {
			b.Fatalf("GetOTP failed: res=%+v err=%v", res, err)
		}
	}
}

func BenchmarkServiceImportMergeDryRun(b *testing.B) {
	svc, _, _ := seedBenchService(b, 500)
	var csvBuf string
	csvBuf = "name,url,username,password,totp,note\n"
	for i := 0; i < 200; i++ {
		csvBuf += fmt.Sprintf("Import %04d,https://new%04d.example.org/login,u%04d@example.org,pw%04d,,\n", i, i, i, i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := svc.Import(ImportRequest{
			Format:     ImportFormatCSV,
			Content:    csvBuf,
			OnConflict: ConflictMerge,
			DryRun:     true,
		})
		if err != nil || res.Total != 200 {
			b.Fatalf("Import DryRun failed: total=%d err=%v", res.Total, err)
		}
	}
}

func TestVaultIndexAndDecryptCacheInvalidationAndConcurrency(t *testing.T) {
	t.Parallel()
	svc, err := NewService(ServiceOptions{
		StateDir:       t.TempDir(),
		Store:          newMemVaultBackend(),
		HostIDProvider: func() string { return "mac-mini" },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	item, err := svc.UpsertItem(UpsertInput{
		Kind:    KindSystemKey,
		Subkind: SubkindAPIEnv,
		Title:   "Alpha Service",
		Env:     map[string]string{"ALPHA_TOKEN": "tok-v1"},
	})
	if err != nil {
		t.Fatalf("UpsertItem v1: %v", err)
	}

	// Verify DecryptPayload cache returns deep-cloned maps (mutation-safe).
	rec, ok, err := svc.store.GetVaultRecord(item.ID, false)
	if err != nil || !ok {
		t.Fatalf("GetVaultRecord: ok=%v err=%v", ok, err)
	}
	sec1, err := svc.Keyring().DecryptPayload(rec)
	if err != nil || sec1.Env["ALPHA_TOKEN"] != "tok-v1" {
		t.Fatalf("DecryptPayload 1: %+v err=%v", sec1, err)
	}
	sec1.Env["ALPHA_TOKEN"] = "mutated-by-caller"
	sec2, err := svc.Keyring().DecryptPayload(rec)
	if err != nil || sec2.Env["ALPHA_TOKEN"] != "tok-v1" {
		t.Fatalf("DecryptPayload cache corrupted by caller mutation: %+v err=%v", sec2, err)
	}

	// Verify update invalidates both vaultIndex and decrypt cache.
	if _, err := svc.UpsertItem(UpsertInput{
		ID:      item.ID,
		Kind:    KindSystemKey,
		Subkind: SubkindAPIEnv,
		Title:   "Beta Service",
		Env:     map[string]string{"ALPHA_TOKEN": "tok-v2"},
	}); err != nil {
		t.Fatalf("UpsertItem v2: %v", err)
	}
	resolved, _, missing, err := svc.ResolveEnvRefs([]string{"ALPHA_TOKEN"}, "mac-mini", "")
	if err != nil || len(missing) != 0 || resolved["ALPHA_TOKEN"] != "tok-v2" {
		t.Fatalf("expected tok-v2 after update, got resolved=%+v missing=%v err=%v", resolved, missing, err)
	}
	items, err := svc.ListItems(KindSystemKey, "beta", "")
	if err != nil || len(items) != 1 || items[0].ID != item.ID {
		t.Fatalf("expected Beta Service after update, got %+v err=%v", items, err)
	}

	// Concurrent readers + writers under -race.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if gid == 0 {
					_, _ = svc.UpsertItem(UpsertInput{
						ID:      item.ID,
						Kind:    KindSystemKey,
						Subkind: SubkindAPIEnv,
						Title:   fmt.Sprintf("Beta Service %d", i),
						Env:     map[string]string{"ALPHA_TOKEN": fmt.Sprintf("tok-%d", i)},
					})
				} else {
					_, _ = svc.Status()
					_, _ = svc.ListItems(KindSystemKey, "beta", "")
					_, _ = svc.LoadItemForExecution("ALPHA_TOKEN", KindSystemKey, "mac-mini", "")
					_, _, _, _ = svc.ResolveEnvRefs([]string{"ALPHA_TOKEN"}, "mac-mini", "")
				}
			}
		}(g)
	}
	wg.Wait()

	// Verify DeleteItem invalidates index immediately.
	if err := svc.DeleteItem(item.ID); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}
	st, err := svc.Status()
	if err != nil || st.TotalItems != 0 {
		t.Fatalf("expected TotalItems=0 after delete, got %d err=%v", st.TotalItems, err)
	}
	resolvedAfterDel, _, missingAfterDel, err := svc.ResolveEnvRefs([]string{"ALPHA_TOKEN"}, "mac-mini", "")
	if err != nil || len(resolvedAfterDel) != 0 || len(missingAfterDel) != 1 {
		t.Fatalf("expected ALPHA_TOKEN missing after delete, got resolved=%+v missing=%v err=%v", resolvedAfterDel, missingAfterDel, err)
	}
}
