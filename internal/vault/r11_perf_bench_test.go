package vault

import (
	"fmt"
	"sync/atomic"
	"testing"
)

type benchVersionedStore struct {
	ver  atomic.Uint64
	recs []StoredRecord
}

func (s *benchVersionedStore) VaultRecordsVersion() uint64                 { return s.ver.Load() }
func (s *benchVersionedStore) ListVaultRecords(bool) ([]StoredRecord, error) { return s.recs, nil }
func (s *benchVersionedStore) GetVaultRecord(string, bool) (StoredRecord, bool, error) {
	return StoredRecord{}, false, nil
}
func (s *benchVersionedStore) UpsertVaultRecord(StoredRecord) error       { return nil }
func (s *benchVersionedStore) TouchVaultUsage(string, string, string) error { return nil }
func (s *benchVersionedStore) AppendVaultAudit(AuditEntry) error          { return nil }
func (s *benchVersionedStore) ListVaultAudit(int) ([]AuditEntry, error)   { return nil, nil }
func (s *benchVersionedStore) GetVaultMeta(string) string                 { return "" }
func (s *benchVersionedStore) SetVaultMeta(string, string) error          { return nil }

func BenchmarkR11HybridKEMPublic_Fingerprint(b *testing.B) {
	priv, err := GenerateHybridKEM()
	if err != nil {
		b.Fatal(err)
	}
	pub := priv.Public()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if fp := pub.Fingerprint(); len(fp) != 32 {
			b.Fatalf("unexpected fp len %d", len(fp))
		}
	}
}

func BenchmarkR11Service_LoadRecordCacheParallel(b *testing.B) {
	recs := make([]StoredRecord, 50)
	for i := range recs {
		recs[i] = StoredRecord{
			ID:    fmt.Sprintf("vlt_%03d", i),
			Kind:  KindWebsiteLogin,
			Title: fmt.Sprintf("Service %d", i),
			Hosts: []string{fmt.Sprintf("app%d.example.com", i)},
		}
	}
	st := &benchVersionedStore{recs: recs}
	st.ver.Store(1)
	svc, err := NewService(ServiceOptions{Store: st})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := svc.loadRecordCache(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			c, err := svc.loadRecordCache()
			if err != nil || len(c.all) != 50 {
				b.Fatal("cache miss")
			}
		}
	})
}
