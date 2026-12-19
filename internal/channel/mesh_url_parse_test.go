package channel

import (
	"slices"
	"strings"
	"testing"
)

func TestCollectConcretePeerAddrsIgnoresMeshURLSchemeHost(t *testing.T) {
	t.Parallel()

	const peerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const canonicalURL = "pebble://mesh/" + peerID + "@192.168.1.25:43237"

	got := collectConcretePeerAddrs(canonicalURL, []string{"0.0.0.0:43237", "[::]:43237", "192.168.1.25:43237"}, "")
	for _, addr := range got {
		if strings.HasPrefix(strings.ToLower(addr), "mesh:") {
			t.Fatalf("collectConcretePeerAddrs(%q) leaked bogus mesh host addr %q (all=%v)", canonicalURL, addr, got)
		}
	}
	if !slices.Contains(got, "192.168.1.25:43237") {
		t.Fatalf("expected concrete LAN addr to be preserved, got %v", got)
	}

	gotHTTP := collectConcretePeerAddrs("http://10.0.0.8:3789", []string{"0.0.0.0:43237"}, "")
	if !slices.Contains(gotHTTP, "10.0.0.8:43237") {
		t.Fatalf("expected http fallbackHost to resolve unspecified addr, got %v", gotHTTP)
	}

	gotHTTPS := collectConcretePeerAddrs("https://hub.example.com:8443", []string{"[::]:43237"}, "")
	if !slices.Contains(gotHTTPS, "hub.example.com:43237") {
		t.Fatalf("expected https fallbackHost to resolve unspecified addr, got %v", gotHTTPS)
	}
}

func TestDerivePeerHostIDIgnoresMeshURLSchemeHost(t *testing.T) {
	t.Parallel()

	const peerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got := derivePeerHostID("", "", "pebble://mesh/"+peerID+"@192.168.1.25:43237", nil); got != "peer" {
		t.Fatalf("derivePeerHostID(pebble://mesh/...) = %q, want %q", got, "peer")
	}
	if got := derivePeerHostID("", "", "https://Hub.Example.com:8443", nil); got != "hub.example.com" {
		t.Fatalf("derivePeerHostID(https://...) = %q, want %q", got, "hub.example.com")
	}
	if got := derivePeerHostID("", "", "http://192.168.1.25:3789", nil); got != "192.168.1.25" {
		t.Fatalf("derivePeerHostID(http://...) = %q, want %q", got, "192.168.1.25")
	}
}
