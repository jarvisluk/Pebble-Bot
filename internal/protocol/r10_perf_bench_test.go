package protocol

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func BenchmarkR10_CompareVersionStrings_Prerelease(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		cmp, ok := CompareVersionStrings("0.2.294-rc.1", "0.2.294-rc.2")
		if !ok || cmp >= 0 {
			b.Fatalf("unexpected cmp=%d ok=%v", cmp, ok)
		}
		res := EvaluatePeerCompat("0.2.294-rc.1", "0.2.0", "0.2.294-rc.2", "0.2.0")
		if res.Status != CompatOutdated {
			b.Fatalf("unexpected status=%q", res.Status)
		}
	}
}

func BenchmarkR10_ParseClientMeta(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set(HeaderProtocol, "2")
	req.Header.Set(HeaderClient, "web")
	req.Header.Set(HeaderVersion, "0.2.294")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := ParseClientMeta(req)
		if !m.Declared || m.ProtocolVersion != 2 {
			b.Fatalf("unexpected meta=%+v", m)
		}
	}
}

func BenchmarkR10_NormalizeCapabilities_Unsorted(b *testing.B) {
	in := []string{
		CapSyncV2, CapProjects, CapVault, CapDesktopV2, CapProjects,
		" " + CapQuestions + " ", CapRoutines, CapStageFiles, CapExecPlane, CapVault,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := NormalizeCapabilities(in)
		if len(out) != 8 {
			b.Fatalf("unexpected len=%d", len(out))
		}
	}
}

func BenchmarkR10_CardSettingKeysAndDesc(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		keys := CardSettingKeys()
		desc := CardSettingKeysDescription()
		if len(keys) == 0 || len(desc) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR10_NormalizePriorityTier(b *testing.B) {
	tiers := []string{"primary", "standard", "on_demand", "client_only"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := NormalizePriorityTier(tiers[i&3])
		if err != nil || got == "" {
			b.Fatalf("err=%v got=%q", err, got)
		}
	}
}
