package hub

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"strings"
	"testing"
)

func TestRewriteMeshPeerURLAddrRejectsLinkLocalIPv6Zone(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	pid := id.PeerID
	base := "mesh://" + pid.String() + "@100.119.227.117:43237?tailcat=tc%3A%2F%2Fexample#tok123"

	for _, badAddr := range []string{
		"[fe80::cba6:faa:9e4f:577a%en0]:43237",
		"[fe80::cba6:faa:9e4f:577a%25en0]:43237",
		"[fe80::1]:43237",
		"[ff02::1]:43237",
		"[::]:43237",
		"0.0.0.0:43237",
		"127.0.0.1:43237",
	} {
		got, changed := rewriteMeshPeerURLAddr(base, pid, badAddr)
		if changed || got != base {
			t.Fatalf("rewriteMeshPeerURLAddr(%q) = (%q, %v), want unchanged", badAddr, got, changed)
		}
	}

	// Global IPv6 address must be accepted.
	next, changed := rewriteMeshPeerURLAddr(base, pid, "[240e:3bd:21b:74b0::1]:43237")
	if !changed || !strings.Contains(next, "[240e:3bd:21b:74b0::1]:43237") || !strings.HasSuffix(next, "#tok123") {
		t.Fatalf("rewriteMeshPeerURLAddr(global IPv6) = (%q, %v)", next, changed)
	}

	// Legacy broken link-local URL with unescaped %en0 must be repairable to a routable address.
	brokenLegacy := "mesh://" + pid.String() + "@[fe80::cba6:faa:9e4f:577a%en0]:43237?tailcat=tc%3A%2F%2Fexample#tok123"
	repaired, changed := rewriteMeshPeerURLAddr(brokenLegacy, pid, "100.119.227.117:43237")
	if !changed || !strings.Contains(repaired, "100.119.227.117:43237") || strings.Contains(repaired, "fe80::") {
		t.Fatalf("rewriteMeshPeerURLAddr(repair legacy) = (%q, %v)", repaired, changed)
	}
}
