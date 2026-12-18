package tunnel

import (
	"net/url"
	"strings"
	"testing"
)

func extractTokenFromLinkBaseline(raw string) (cleanLink, token string) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	if frag := u.EscapedFragment(); frag != "" {
		if q, qerr := url.ParseQuery(frag); qerr == nil {
			token = strings.TrimSpace(q.Get("token"))
		}
		u.Fragment, u.RawFragment = "", ""
	}
	return u.String(), token
}

func TestR16ParityExtractTokenFromLink(t *testing.T) {
	cases := []string{
		"mesh://12D3KooWTestPeer?addr=192.168.1.10:3789",
		"  tailcat://connect/tc123?port=3789  ",
		"tailcat://connect/tc123?port=3789#token=abc%2B123",
		"HTTPS://EXAMPLE.COM/path",
		"tailscale://pebble-mac.ts.net:3789#token=secret%2B1",
		"",
	}
	for _, tc := range cases {
		wantClean, wantTok := extractTokenFromLinkBaseline(tc)
		gotClean, gotTok := ExtractTokenFromLink(tc)
		if gotClean != wantClean || gotTok != wantTok {
			t.Fatalf("ExtractTokenFromLink(%q) = (%q, %q), want (%q, %q)", tc, gotClean, gotTok, wantClean, wantTok)
		}
	}
}

func BenchmarkR16ExtractTokenFromLink(b *testing.B) {
	link := "mesh://12D3KooWTestPeerAddr1234567890?addr=192.168.1.10:3789&relay=https://relay.example.com"
	b.Run("Baseline_URLParse", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = extractTokenFromLinkBaseline(link)
		}
	})
	b.Run("Optimized_FastPath", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = ExtractTokenFromLink(link)
		}
	})
}

func BenchmarkR16TailcatReadPacketAlloc(b *testing.B) {
	src := make([]byte, 1200)
	for i := range src {
		src[i] = byte(i)
	}
	b.Run("Baseline_PerPacketMake", func(b *testing.B) {
		b.ReportAllocs()
		var sink []byte
		for i := 0; i < b.N; i++ {
			pkt := make([]byte, len(src))
			copy(pkt, src)
			sink = pkt
		}
		_ = sink
	})
	b.Run("Optimized_SlabSlice", func(b *testing.B) {
		b.ReportAllocs()
		const readSlabSize = 64 * 1024
		var slab []byte
		var sink []byte
		n := len(src)
		for i := 0; i < b.N; i++ {
			if len(slab) < n {
				slab = make([]byte, readSlabSize)
			}
			pkt := slab[:n:n]
			slab = slab[n:]
			copy(pkt, src)
			sink = pkt
		}
		_ = sink
	})
}
