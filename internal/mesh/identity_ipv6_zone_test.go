package mesh

import (
	"strings"
	"testing"
)

func TestPeerLinkIPv6ZoneIDRoundTripAndLinkLocalDeprioritization(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	pid := id.PeerID

	// Legacy persisted link with unescaped IPv6 link-local zone ID must parse cleanly.
	rawLegacy := "mesh://" + pid.String() + "@[fe80::cba6:faa:9e4f:577a%en0]:43237?tailcat=tc%3A%2F%2Fexample"
	parsed, err := ParsePeerTargetFull(rawLegacy)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(legacy zone) failed: %v", err)
	}
	if parsed.Peer == nil || *parsed.Peer != pid {
		t.Fatalf("parsed peer = %v, want %s", parsed.Peer, pid)
	}
	if parsed.Addr != "[fe80::cba6:faa:9e4f:577a%en0]:43237" {
		t.Fatalf("parsed addr = %q, want [fe80::cba6:faa:9e4f:577a%%en0]:43237", parsed.Addr)
	}
	if parsed.TailcatAddr != "tc://example" {
		t.Fatalf("parsed tailcat = %q, want tc://example", parsed.TailcatAddr)
	}

	// FormatPeerLink must RFC 6874 escape % -> %25 and round-trip cleanly.
	formatted := FormatPeerLink(pid, "[fe80::cba6:faa:9e4f:577a%en0]:43237")
	if !strings.Contains(formatted, "%25en0") {
		t.Fatalf("FormatPeerLink = %q, expected RFC 6874 %%25en0 escaping", formatted)
	}
	parsed2, err := ParsePeerTargetFull(formatted)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(formatted) failed: %v", err)
	}
	if parsed2.Addr != "[fe80::cba6:faa:9e4f:577a%en0]:43237" {
		t.Fatalf("round-trip addr = %q", parsed2.Addr)
	}

	// FormatPeerLinkWithOptions must promote a non-link-local ExtraAddr over a link-local primary
	// and omit link-local addresses from query params.
	promoted := FormatPeerLinkWithOptions(pid, "[fe80::cba6:faa:9e4f:577a%en0]:43237", PeerLinkOptions{
		ExtraAddrs:  []string{"[fe80::1%eth0]:43237", "100.119.227.117:43237", "[240e:3bd:21b:74b0::1]:43237"},
		TailcatAddr: "tc://example",
	})
	if strings.Contains(promoted, "fe80::") {
		t.Fatalf("FormatPeerLinkWithOptions should not retain link-local addrs when routable addrs exist: %q", promoted)
	}
	parsed3, err := ParsePeerTargetFull(promoted)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(promoted) failed: %v", err)
	}
	if parsed3.Addr != "100.119.227.117:43237" {
		t.Fatalf("promoted primary addr = %q, want 100.119.227.117:43237", parsed3.Addr)
	}
	if len(parsed3.ExtraAddrs) != 1 || parsed3.ExtraAddrs[0] != "[240e:3bd:21b:74b0::1]:43237" {
		t.Fatalf("promoted extraAddrs = %v, want [[240e:3bd:21b:74b0::1]:43237]", parsed3.ExtraAddrs)
	}
}
