package protocol

import (
	"net/http"
	"net/url"
	"testing"
)

func BenchmarkR6ParseClientMetaNoHeader(b *testing.B) {
	req := &http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Path: "/api/messages", RawQuery: "botId=alpha&limit=200&after=12345"},
		Header: http.Header{
			HeaderClient:  []string{"pebble-ios"},
			HeaderVersion: []string{"0.2.291"},
		},
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		meta := ParseClientMeta(req)
		if meta.Client != "pebble-ios" {
			b.Fatalf("unexpected meta: %+v", meta)
		}
	}
}

func BenchmarkR6ServerCapabilitiesWithOptions(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		caps := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
		if len(caps) == 0 {
			b.Fatal("empty caps")
		}
	}
}

func BenchmarkR6ParseSemVer(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v, ok := ParseSemVer("v0.2.291")
		if !ok || v.Patch != 291 {
			b.Fatalf("unexpected semver: %+v ok=%v", v, ok)
		}
	}
}

func TestR6ParseClientMetaAndCapsAndSemVer(t *testing.T) {
	t.Parallel()
	req := &http.Request{
		URL:    &url.URL{Path: "/api/events", RawQuery: "foo=bar&proto=2&baz=1"},
		Header: http.Header{HeaderClient: []string{"web"}},
	}
	meta := ParseClientMeta(req)
	if !meta.Declared || meta.ProtocolVersion != 2 || meta.Client != "web" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	caps1 := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
	if len(caps1) == 0 {
		t.Fatal("empty capabilities")
	}
	orig0 := caps1[0]
	caps1[0] = "mutated"
	caps2 := ServerCapabilitiesWithOptions(ServerCapabilitiesOptions{VirtualSupported: true, HEVCSupported: true})
	if caps2[0] != orig0 {
		t.Fatalf("cache mutated: got %q want %q", caps2[0], orig0)
	}

	v, ok := ParseSemVer("v1.2.3-rc.1+build.42")
	if !ok || v.Major != 1 || v.Minor != 2 || v.Patch != 3 || v.Normalized != "1.2.3-rc.1" || len(v.Prerelease) != 2 {
		t.Fatalf("unexpected semver: %+v ok=%v", v, ok)
	}
	if _, ok := ParseSemVer("01.2.3"); ok {
		t.Fatal("leading zero should fail")
	}
	if _, ok := ParseSemVer("1.2.3.4"); ok {
		t.Fatal("four parts should fail")
	}
}
