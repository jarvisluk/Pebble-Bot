package tunnel

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"testing"
	"time"
)

func TestParseTailscaleLink(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{{"tailscale://mac-mini.tail123.ts.net:3789", "mac-mini.tail123.ts.net:3789", true}, {"tailscale://mac-mini.tail123.ts.net", "mac-mini.tail123.ts.net:3789", true}, {"tailscale://100.64.0.10:8080", "100.64.0.10:8080", true}, {"tailscale://[fd7a:115c:a1e0::1]:3789", "[fd7a:115c:a1e0::1]:3789", true}, {"", "", false}, {"http://100.64.0.10:3789", "", false}, {"tailscale://", "", false}, {"tailscale://mac-mini:0", "", false}, {"tailscale://mac-mini:99999", "", false}}
	for _, tc := range cases {
		if got, err := ParseTailscaleLink(tc.in); tc.ok {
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
	tbFailIf(t, clean != "tailscale://pebble-mac.ts.net:3789" || tok != "secret+1", "got clean=%q tok=%q", clean, tok)
}
func TestDefaultTailscaleHostname(t *testing.T) {
	got := DefaultTailscaleHostname("")
	tbFailIf(t, len(got) == 0 || len(got) > 63, "unexpected hostname length: %q", got)
	tbFailIf(t, got != "pebble" && !strings.HasPrefix(got, "pebble-"), "expected default hostname to start with pebble, got %q", got)
	tbGotEq(t, sanitizeDNSLabel("  My_Host!!Name--01  "), "my-host-name-01", "sanitizeDNSLabel = %q, want my-host-name-01")

	origHostnameFn := osHostnameFn
	t.Cleanup(func() { osHostnameFn = origHostnameFn })

	// Mobile/Linux fallback: os.Hostname() == "localhost" must NEVER produce pebble-mobile-localhost.
	for _, host := range []string{"localhost", "localhost.localdomain", "LOCALHOST", "ip6-localhost", "127.0.0.1", "unknown"} {
		osHostnameFn = func() (string, error) { return host, nil }
		tbFailIf(t, DefaultTailscaleHostname("pebble-mobile") != "pebble-mobile", "DefaultTailscaleHostname(%q) = %q, want pebble-mobile", host, DefaultTailscaleHostname("pebble-mobile"))
		tbFailIf(t, NormalizeTailscaleHostname(host, "pebble-mobile") != "pebble-mobile", "NormalizeTailscaleHostname(%q) = %q, want pebble-mobile", host, NormalizeTailscaleHostname(host, "pebble-mobile"))
	}

	// Explicitly rejecting pebble-mobile-localhost or Chinese-only empty slug falls back safely.
	osHostnameFn = func() (string, error) { return "localhost", nil }
	tbGotEq(t, NormalizeTailscaleHostname("pebble-mobile-localhost", "pebble-mobile"), "pebble-mobile", "reject pebble-mobile-localhost: got %q")
	tbGotEq(t, NormalizeTailscaleHostname("骏荣的手机", "pebble-mobile"), "pebble-mobile", "non-ascii-only falls back without localhost: got %q") // i18n:allow-cjk

	// Valid real hostnames are normalized, deduplicated, and capped at 63 chars without trailing dash.
	osHostnameFn = func() (string, error) { return "Mac-Mini.local", nil }
	tbGotEq(t, DefaultTailscaleHostname("pebble"), "pebble-mac-mini", "real hostname appended: got %q")
	tbGotEq(t, NormalizeTailscaleHostname("  Pebble__iPhone--Air!!.local  ", "pebble-mobile"), "pebble-iphone-air", "explicit device hostname sanitized: got %q")
	longRaw := "pebble-" + strings.Repeat("abcd-", 20)
	normLong := NormalizeTailscaleHostname(longRaw, "pebble-mobile")
	tbFailIf(t, len(normLong) == 0 || len(normLong) > 63 || strings.HasSuffix(normLong, "-"), "invalid truncated hostname %q (len=%d)", normLong, len(normLong))

	// NewTailscaleNode normalizes invalid/localhost hostnames automatically.
	osHostnameFn = func() (string, error) { return "localhost", nil }
	node := NewTailscaleNode(TailscaleOptions{Hostname: "pebble-mobile-localhost"})
	tbGotEq(t, node.Options().Hostname, "pebble", "NewTailscaleNode hostname = %q, want pebble")
}
func TestIsPebbleHostname(t *testing.T) {
	for _, match := range []string{"pebble", "pebble-mac-mini", "bothub", "bothub-mac"} {
		tbFailIf(t, !isPebbleHostname(match), "expected isPebbleHostname(%q) = true", match)
	}
	for _, miss := range []string{"", "iphone", "pebblex", "bothubx"} {
		tbFailIf(t, isPebbleHostname(miss), "expected isPebbleHostname(%q) = false", miss)
	}
}
func TestSortTailscalePeers(t *testing.T) {
	peers := []TailscalePeer{{Hostname: "phone", Online: false, IsBotHub: false}, {Hostname: "mac-mini", Online: true, IsBotHub: false}, {Hostname: "pebble-offline", Online: false, IsBotHub: true}, {Hostname: "pebble-home", Online: true, IsBotHub: true}, {Hostname: "pebble-alpha", Online: true, IsBotHub: true}}
	sortTailscalePeers(peers)
	want := []string{"pebble-alpha", "pebble-home", "mac-mini", "pebble-offline", "phone"}
	for i, w := range want {
		tbFailIf(t, peers[i].Hostname != w, "idx %d: got %q, want %q", i, peers[i].Hostname, w)
	}
}
func TestBuildTailscalePeersAndPickPreferredIP(t *testing.T) {
	v6, v4 := netip.MustParseAddr("fd7a:115c:a1e0::1"), netip.MustParseAddr("100.64.0.42")
	tbGotEq(t, pickPreferredIP([]netip.Addr{v6, v4}), "100.64.0.42", "pickPreferredIP = %q, want 100.64.0.42")
	tbGotEq(t, pickPreferredIP([]netip.Addr{v6}), "fd7a:115c:a1e0::1", "pickPreferredIP(v6) = %q")
	kSelf, kSharee, kPebble, kOther := key.NewNode().Public(), key.NewNode().Public(), key.NewNode().Public(), key.NewNode().Public()
	raw := &ipnstate.Status{Self: &ipnstate.PeerStatus{ID: tailcfg.StableNodeID("self-1"), HostName: "pebble-self", DNSName: "pebble-self.tail.ts.net.", TailscaleIPs: []netip.Addr{v4}}, TailscaleIPs: []netip.Addr{v4}, CurrentTailnet: &ipnstate.TailnetStatus{Name: "example.ts.net"}, Peer: map[key.NodePublic]*ipnstate.PeerStatus{kSelf: {ID: tailcfg.StableNodeID("self-1"), HostName: "pebble-self", DNSName: "pebble-self.tail.ts.net.", Online: true}, kSharee: {ID: tailcfg.StableNodeID("sharee"), HostName: "shared", DNSName: "shared.ts.net.", ShareeNode: true, Online: true}, kOther: {ID: tailcfg.StableNodeID("other"), HostName: "workstation", TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")}, Online: true}, kPebble: {ID: tailcfg.StableNodeID("peb"), HostName: "pebble-home", DNSName: "pebble-home.tail.ts.net.", TailscaleIPs: []netip.Addr{v4}, Online: true}}}
	peers := buildTailscalePeers(raw)
	tbFailIf(t, len(peers) != 2, "expected 2 peers (excluding self and sharee), got %+v", peers)
	tbFailIf(t, peers[0].Hostname != "pebble-home" || !peers[0].IsBotHub || peers[0].Address != "tailscale://pebble-home.tail.ts.net:3789", "unexpected first peer: %+v", peers[0])
	tbFailIf(t, peers[1].Hostname != "workstation" || peers[1].Address != "tailscale://100.64.0.2:3789", "unexpected second peer: %+v", peers[1])
	node := NewTailscaleNode(TailscaleOptions{Hostname: "pebble-test"})
	node.mu.Lock()
	node.applyStatusLocked(raw)
	st := node.state
	node.mu.Unlock()
	tbFailIf(t, st.Tailnet != "example.ts.net" || st.DNSName != "pebble-self.tail.ts.net" || st.Link != "tailscale://pebble-self.tail.ts.net:3789", "unexpected applied status: %+v", st)
}
func TestTailscaleNodeWaitAndLogoutLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tsnet-state")
	tbMust(t, os.MkdirAll(dir, 0o700))
	keyFile := filepath.Join(dir, "tailscaled.state")
	tbMust(t, os.WriteFile(keyFile, []byte("secret-key"), 0o600))
	node := NewTailscaleNode(TailscaleOptions{StateDir: dir, Hostname: "pebble-unit"})
	if node.Options().StateDir != dir {
		t.Fatalf("Options().StateDir = %q, want %q", node.Options().StateDir, dir)
	}
	tbFailNowIf(t, tbDrop1(node.Listen(3789)) == nil, "expected Listen before Start to fail")
	tbFailNowIf(t, tbDrop1(node.Dial(context.Background(), "100.64.0.1:3789")) == nil, "expected Dial before Start to fail")
	tctx, tcancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer tcancel()
	tbFailNowIf(t, node.WaitRunning(tctx) == nil, "expected WaitRunning timeout error")
	go func() {
		time.Sleep(15 * time.Millisecond)
		node.mu.Lock()
		node.state.State = "running"
		node.broadcastLocked()
		node.mu.Unlock()
	}()
	tbMustf(t, node.WaitRunning(context.Background()), "WaitRunning failed after running transition: %v")
	st := node.WaitStateChange(context.Background())
	tbFailIf(t, st.State != "running", "WaitStateChange state = %q, want running", st.State)
	for _, tc := range []struct {
		state, errMsg, substr string
	}{{"needs_login", "", "login required"}, {"error", "control down", "control down"}, {"error", "", "node error"}, {"disabled", "", "disabled"}} {
		node.mu.Lock()
		node.state.State, node.state.Error = tc.state, tc.errMsg
		node.mu.Unlock()
		if err := node.WaitRunning(context.Background()); err == nil || !strings.Contains(err.Error(), tc.substr) {
			t.Errorf("state=%q err=%v, want substring %q", tc.state, err, tc.substr)
		}
	}
	tbMustf(t, node.Logout(context.Background()), "Logout: %v")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected StateDir %s removed by Logout, stat err=%v", dir, err)
	}
	if got := node.Status(context.Background(), false); got.State != "disabled" {
		t.Fatalf("Status after Logout = %+v, want disabled", got)
	}
	tbMustf(t, node.Close(), "idempotent Close: %v")
	tbFailNowIf(t, node.Start() == nil, "expected Start after Close to fail")
}

func TestExtractTailscaleAccountAndSystemProbe(t *testing.T) {
	v4 := netip.MustParseAddr("100.119.227.117")
	uid := tailcfg.UserID(42)
	raw := &ipnstate.Status{
		BackendState:   "Running",
		TailscaleIPs:   []netip.Addr{v4},
		CurrentTailnet: &ipnstate.TailnetStatus{Name: "junrong.ts.net"},
		Self: &ipnstate.PeerStatus{
			ID:       tailcfg.StableNodeID("self-42"),
			UserID:   uid,
			HostName: "predator",
			DNSName:  "predator.junrong.ts.net.",
		},
		User: map[tailcfg.UserID]tailcfg.UserProfile{
			uid: {ID: uid, LoginName: "alice@example.com", DisplayName: "Alice"},
		},
	}
	tbGotEq(t, ExtractTailscaleAccount(raw), "alice@example.com", "ExtractTailscaleAccount = %q")

	node := NewTailscaleNode(TailscaleOptions{Hostname: "pebble-mobile"})
	node.mu.Lock()
	node.applyStatusLocked(raw)
	st := node.state
	node.mu.Unlock()
	tbGotEq(t, st.Account, "alice@example.com", "TailscaleNode account = %q")

	origProbe := probeSystemTailscaleStatusFn
	origDetect := detectSystemTailscaleInstalledFn
	t.Cleanup(func() {
		probeSystemTailscaleStatusFn = origProbe
		detectSystemTailscaleInstalledFn = origDetect
	})

	// 1. System Tailscale running -> auto-detected & reusable
	probeSystemTailscaleStatusFn = func(context.Context) (*ipnstate.Status, error) { return raw, nil }
	detectSystemTailscaleInstalledFn = func() bool { return true }
	got := ProbeSystemTailscale(context.Background())
	tbFailIf(t, !got.Installed || got.State != "running" || got.IP != "100.119.227.117" || got.DNSName != "predator.junrong.ts.net" || got.Account != "alice@example.com", "unexpected running system probe: %+v", got)

	// 2. System Tailscale installed, needs login
	probeSystemTailscaleStatusFn = func(context.Context) (*ipnstate.Status, error) {
		return &ipnstate.Status{BackendState: "NeedsLogin"}, nil
	}
	got = ProbeSystemTailscale(context.Background())
	tbFailIf(t, !got.Installed || got.State != "needs_login", "unexpected needs_login system probe: %+v", got)

	// 3. System Tailscale installed, daemon stopped
	probeSystemTailscaleStatusFn = func(context.Context) (*ipnstate.Status, error) {
		return nil, errors.New("tailscaled socket unavailable")
	}
	detectSystemTailscaleInstalledFn = func() bool { return true }
	got = ProbeSystemTailscale(context.Background())
	tbFailIf(t, !got.Installed || got.State != "stopped", "unexpected stopped system probe: %+v", got)

	// 4. Non-Tailscale host control case: not installed
	detectSystemTailscaleInstalledFn = func() bool { return false }
	got = ProbeSystemTailscale(context.Background())
	tbFailIf(t, got.Installed || got.State != "not_installed", "unexpected not_installed system probe: %+v", got)
}

func TestIsTailscaleCGNATDualPathClassification(t *testing.T) {
	t.Parallel()
	// Tailscale CGNAT addresses
	for _, addr := range []string{"100.64.0.1", "100.119.227.117:3789", "100.127.255.254:443"} {
		tbFailIf(t, !IsTailscaleCGNATAddr(addr), "expected Tailscale CGNAT addr %q to match", addr)
	}
	tbFailIf(t, !IsTailscaleCGNATIP(net.ParseIP("100.100.100.100")), "expected 100.100.100.100 to match")

	// Non-Tailscale control paths: loopback, RFC1918 LAN, public WAN
	for _, addr := range []string{"127.0.0.1:3789", "192.168.1.42:3789", "10.0.0.5:3789", "172.16.0.9:3789", "8.8.8.8:443", "100.63.255.255:3789", "100.128.0.1:3789"} {
		tbFailIf(t, IsTailscaleCGNATAddr(addr), "expected non-Tailscale addr %q NOT to match CGNAT", addr)
	}
	tbFailIf(t, IsTailscaleCGNATIP(net.ParseIP("192.168.31.86")), "expected LAN IP not to match CGNAT")
}
