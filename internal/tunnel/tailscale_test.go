package tunnel

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

func TestParseTailscaleLink(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"tailscale://mac-mini.tail123.ts.net:3789", "mac-mini.tail123.ts.net:3789", true},
		{"tailscale://mac-mini.tail123.ts.net", "mac-mini.tail123.ts.net:3789", true},
		{"tailscale://100.64.0.10:8080", "100.64.0.10:8080", true},
		{"tailscale://[fd7a:115c:a1e0::1]:3789", "[fd7a:115c:a1e0::1]:3789", true},
		{"", "", false},
		{"http://100.64.0.10:3789", "", false},
		{"tailscale://", "", false},
		{"tailscale://mac-mini:0", "", false},
		{"tailscale://mac-mini:99999", "", false},
	}
	for _, tc := range cases {
		got, err := ParseTailscaleLink(tc.in)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Errorf("ParseTailscaleLink(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
			}
		} else if err == nil {
			t.Errorf("ParseTailscaleLink(%q) expected error, got %q", tc.in, got)
		}
	}
}

func TestExtractTokenFromTailscaleLink(t *testing.T) {
	clean, tok := ExtractTokenFromLink("tailscale://pebble-mac.ts.net:3789#token=secret%2B1")
	if clean != "tailscale://pebble-mac.ts.net:3789" || tok != "secret+1" {
		t.Fatalf("got clean=%q tok=%q", clean, tok)
	}
}

func TestDefaultTailscaleHostname(t *testing.T) {
	got := DefaultTailscaleHostname("")
	if len(got) == 0 || len(got) > 63 {
		t.Fatalf("unexpected hostname length: %q", got)
	}
	if got != "pebble" && !strings.HasPrefix(got, "pebble-") {
		t.Fatalf("expected default hostname to start with pebble, got %q", got)
	}
	if clean := sanitizeDNSLabel("  My_Host!!Name--01  "); clean != "my-host-name-01" {
		t.Fatalf("sanitizeDNSLabel = %q, want my-host-name-01", clean)
	}
}

func TestIsPebbleHostname(t *testing.T) {
	for _, match := range []string{"pebble", "pebble-mac-mini", "bothub", "bothub-mac"} {
		if !isPebbleHostname(match) {
			t.Fatalf("expected isPebbleHostname(%q) = true", match)
		}
	}
	for _, miss := range []string{"", "iphone", "pebblex", "bothubx"} {
		if isPebbleHostname(miss) {
			t.Fatalf("expected isPebbleHostname(%q) = false", miss)
		}
	}
}

func TestSortTailscalePeers(t *testing.T) {
	peers := []TailscalePeer{
		{Hostname: "phone", Online: false, IsBotHub: false},
		{Hostname: "mac-mini", Online: true, IsBotHub: false},
		{Hostname: "pebble-offline", Online: false, IsBotHub: true},
		{Hostname: "pebble-home", Online: true, IsBotHub: true},
		{Hostname: "pebble-alpha", Online: true, IsBotHub: true},
	}
	sortTailscalePeers(peers)
	want := []string{"pebble-alpha", "pebble-home", "mac-mini", "pebble-offline", "phone"}
	for i, w := range want {
		if peers[i].Hostname != w {
			t.Fatalf("idx %d: got %q, want %q", i, peers[i].Hostname, w)
		}
	}
}

func TestBuildTailscalePeersAndPickPreferredIP(t *testing.T) {
	v6 := netip.MustParseAddr("fd7a:115c:a1e0::1")
	v4 := netip.MustParseAddr("100.64.0.42")
	if got := pickPreferredIP([]netip.Addr{v6, v4}); got != "100.64.0.42" {
		t.Fatalf("pickPreferredIP = %q, want 100.64.0.42", got)
	}
	if got := pickPreferredIP([]netip.Addr{v6}); got != "fd7a:115c:a1e0::1" {
		t.Fatalf("pickPreferredIP(v6) = %q", got)
	}

	kSelf := key.NewNode().Public()
	kSharee := key.NewNode().Public()
	kPebble := key.NewNode().Public()
	kOther := key.NewNode().Public()

	raw := &ipnstate.Status{
		Self: &ipnstate.PeerStatus{
			ID:           tailcfg.StableNodeID("self-1"),
			HostName:     "pebble-self",
			DNSName:      "pebble-self.tail.ts.net.",
			TailscaleIPs: []netip.Addr{v4},
		},
		TailscaleIPs: []netip.Addr{v4},
		CurrentTailnet: &ipnstate.TailnetStatus{
			Name: "example.ts.net",
		},
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{
			kSelf:   {ID: tailcfg.StableNodeID("self-1"), HostName: "pebble-self", DNSName: "pebble-self.tail.ts.net.", Online: true},
			kSharee: {ID: tailcfg.StableNodeID("sharee"), HostName: "shared", DNSName: "shared.ts.net.", ShareeNode: true, Online: true},
			kOther:  {ID: tailcfg.StableNodeID("other"), HostName: "workstation", TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}, Online: true},
			kPebble: {ID: tailcfg.StableNodeID("peb"), HostName: "pebble-home", DNSName: "pebble-home.tail.ts.net.", TailscaleIPs: []netip.Addr{v4}, Online: true},
		},
	}

	peers := buildTailscalePeers(raw)
	if len(peers) != 2 {
		t.Fatalf("expected 2 peers (excluding self and sharee), got %+v", peers)
	}
	if peers[0].Hostname != "pebble-home" || !peers[0].IsBotHub || peers[0].Address != "tailscale://pebble-home.tail.ts.net:3789" {
		t.Fatalf("unexpected first peer: %+v", peers[0])
	}
	if peers[1].Hostname != "workstation" || peers[1].Address != "tailscale://100.64.0.2:3789" {
		t.Fatalf("unexpected second peer: %+v", peers[1])
	}

	node := NewTailscaleNode(TailscaleOptions{Hostname: "pebble-test"})
	node.mu.Lock()
	node.applyStatusLocked(raw)
	st := node.state
	node.mu.Unlock()
	if st.Tailnet != "example.ts.net" || st.DNSName != "pebble-self.tail.ts.net" || st.Link != "tailscale://pebble-self.tail.ts.net:3789" {
		t.Fatalf("unexpected applied status: %+v", st)
	}
}

func TestTailscaleNodeWaitAndLogoutLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tsnet-state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "tailscaled.state")
	if err := os.WriteFile(keyFile, []byte("secret-key"), 0o600); err != nil {
		t.Fatal(err)
	}

	node := NewTailscaleNode(TailscaleOptions{StateDir: dir, Hostname: "pebble-unit"})
	if node.Options().StateDir != dir {
		t.Fatalf("Options().StateDir = %q, want %q", node.Options().StateDir, dir)
	}
	if _, err := node.Listen(3789); err == nil {
		t.Fatal("expected Listen before Start to fail")
	}
	if _, err := node.Dial(context.Background(), "100.64.0.1:3789"); err == nil {
		t.Fatal("expected Dial before Start to fail")
	}

	tctx, tcancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer tcancel()
	if err := node.WaitRunning(tctx); err == nil {
		t.Fatal("expected WaitRunning timeout error")
	}

	go func() {
		time.Sleep(15 * time.Millisecond)
		node.mu.Lock()
		node.state.State = "running"
		node.broadcastLocked()
		node.mu.Unlock()
	}()
	if err := node.WaitRunning(context.Background()); err != nil {
		t.Fatalf("WaitRunning failed after running transition: %v", err)
	}
	st := node.WaitStateChange(context.Background())
	if st.State != "running" {
		t.Fatalf("WaitStateChange state = %q, want running", st.State)
	}

	for _, tc := range []struct {
		state  string
		errMsg string
		substr string
	}{
		{"needs_login", "", "login required"},
		{"error", "control down", "control down"},
		{"error", "", "node error"},
		{"disabled", "", "disabled"},
	} {
		node.mu.Lock()
		node.state.State = tc.state
		node.state.Error = tc.errMsg
		node.mu.Unlock()
		err := node.WaitRunning(context.Background())
		if err == nil || !strings.Contains(err.Error(), tc.substr) {
			t.Errorf("state=%q err=%v, want substring %q", tc.state, err, tc.substr)
		}
	}

	if err := node.Logout(context.Background()); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected StateDir %s removed by Logout, stat err=%v", dir, err)
	}
	if got := node.Status(context.Background(), false); got.State != "disabled" {
		t.Fatalf("Status after Logout = %+v, want disabled", got)
	}
	if err := node.Close(); err != nil {
		t.Fatalf("idempotent Close: %v", err)
	}
	if err := node.Start(); err == nil {
		t.Fatal("expected Start after Close to fail")
	}
}
