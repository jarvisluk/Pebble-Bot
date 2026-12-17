package protocol

import "testing"

func BenchmarkR8_ParseSemVer(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v, ok := ParseSemVer("v0.2.293")
		if !ok || v.Patch != 293 {
			b.Fatalf("unexpected semver: %+v ok=%v", v, ok)
		}
	}
}

func BenchmarkR8_CheckPeerVersion(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := CheckPeerVersion("0.2.293", MinPeerVersion); err != nil {
			b.Fatalf("unexpected err: %v", err)
		}
	}
}

func BenchmarkR8_NormalizeCapabilities_AlreadySorted(b *testing.B) {
	caps := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := NormalizeCapabilities(caps)
		if len(out) != len(caps) {
			b.Fatalf("unexpected len %d", len(out))
		}
	}
}
