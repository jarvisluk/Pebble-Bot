package vault

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

type r7BenchVersionedStore struct {
	mu      sync.RWMutex
	ver     atomic.Uint64
	records []StoredRecord
	meta    map[string]string
}

func (s *r7BenchVersionedStore) VaultRecordsVersion() uint64 { return s.ver.Load() }
func (s *r7BenchVersionedStore) ListVaultRecords(bool) ([]StoredRecord, error) {
	s.mu.RLock()
	out := append([]StoredRecord(nil), s.records...)
	s.mu.RUnlock()
	return out, nil
}
func (s *r7BenchVersionedStore) GetVaultRecord(id string, _ bool) (StoredRecord, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.records {
		if r.ID == id {
			return r, true, nil
		}
	}
	return StoredRecord{}, false, nil
}
func (s *r7BenchVersionedStore) UpsertVaultRecord(rec StoredRecord) error {
	s.mu.Lock()
	s.records = append(s.records, rec)
	s.ver.Add(1)
	s.mu.Unlock()
	return nil
}
func (s *r7BenchVersionedStore) TouchVaultUsage(string, string, string) error { return nil }
func (s *r7BenchVersionedStore) AppendVaultAudit(AuditEntry) error            { return nil }
func (s *r7BenchVersionedStore) ListVaultAudit(int) ([]AuditEntry, error)     { return nil, nil }
func (s *r7BenchVersionedStore) GetVaultMeta(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.meta[key]
}
func (s *r7BenchVersionedStore) SetVaultMeta(key, val string) error {
	s.mu.Lock()
	if s.meta == nil {
		s.meta = make(map[string]string)
	}
	s.meta[key] = val
	s.mu.Unlock()
	return nil
}

func BenchmarkR7ListItemsQuery_500(b *testing.B) {
	st := &r7BenchVersionedStore{meta: map[string]string{metaExternalAgentEnabled: "0"}}
	for i := 0; i < 500; i++ {
		rec := StoredRecord{
			ID:       fmt.Sprintf("vlt_%04d", i),
			Kind:     KindWebsiteLogin,
			Title:    fmt.Sprintf("Service Account %d", i),
			Subtitle: fmt.Sprintf("user%d@example.com", i),
			Username: fmt.Sprintf("user%d@example.com", i),
			URL:      fmt.Sprintf("https://app%d.example.com/login", i),
			Hosts:    []string{fmt.Sprintf("app%d.example.com", i), "example.com"},
			Tags:     []string{"prod", "work"},
		}
		if i%50 == 0 {
			rec.Title = fmt.Sprintf("GitHub Enterprise %d", i)
			rec.URL = "https://github.com/login"
			rec.Hosts = []string{"github.com"}
		}
		st.records = append(st.records, rec)
	}
	st.ver.Store(1)
	svc, err := NewService(ServiceOptions{Store: st})
	if err != nil {
		b.Fatal(err)
	}
	// Warm cache
	items, err := svc.ListItems("", "github", "")
	if err != nil || len(items) != 10 {
		b.Fatalf("warm ListItems = %d, %v", len(items), err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := svc.ListItems("", "github", "")
		if err != nil || len(got) != 10 {
			b.Fatalf("ListItems = %d, %v", len(got), err)
		}
	}
}

func BenchmarkR7DecryptPayload(b *testing.B) {
	kr, err := NewMemoryKeyring()
	if err != nil {
		b.Fatal(err)
	}
	keyID, saltHex, nonceHex, ctB64, err := kr.EncryptPayload("vlt_bench", KindWebsiteLogin, "", SecretPayload{
		Password: "super-secret-password-12345",
		Note:     "production login",
	})
	if err != nil {
		b.Fatal(err)
	}
	rec := StoredRecord{
		ID:            "vlt_bench",
		Kind:          KindWebsiteLogin,
		KeyID:         keyID,
		SaltHex:       saltHex,
		NonceHex:      nonceHex,
		CiphertextB64: ctB64,
	}
	// Warm AEAD cache
	if _, err := kr.DecryptPayload(rec); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := kr.DecryptPayload(rec)
		if err != nil || p.Password == "" {
			b.Fatalf("DecryptPayload failed: %v", err)
		}
	}
}

func BenchmarkR7ValidateSSHConfigFields(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ValidateSSHHost("prod-gateway-01.internal.example.com"); err != nil {
			b.Fatal(err)
		}
		if err := ValidateSSHUser("deploy_user+ops"); err != nil {
			b.Fatal(err)
		}
		if _, err := DeriveSSHAlias("SSH: Prod Gateway 01"); err != nil {
			b.Fatal(err)
		}
	}
}
