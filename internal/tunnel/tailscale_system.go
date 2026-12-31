package tunnel

import (
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
)

const TailscaleInstallURL = "https://tailscale.com/download"

var tailscaleCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

// SystemTailscaleStatus describes the host OS's system-installed Tailscale daemon,
// probed passively without spawning a second embedded tsnet device.
type SystemTailscaleStatus struct {
	Installed bool   `json:"installed"`
	State     string `json:"state"`
	Hostname  string `json:"hostname,omitempty"`
	DNSName   string `json:"dnsName,omitempty"`
	IP        string `json:"ip,omitempty"`
	Tailnet   string `json:"tailnet,omitempty"`
	Account   string `json:"account,omitempty"`
	Error     string `json:"error,omitempty"`
}

var (
	probeSystemTailscaleStatusFn = func(ctx context.Context) (*ipnstate.Status, error) {
		var lc local.Client
		return lc.StatusWithoutPeers(ctx)
	}
	detectSystemTailscaleInstalledFn = defaultDetectSystemTailscaleInstalled
)

func defaultDetectSystemTailscaleInstalled() bool {
	if _, err := exec.LookPath("tailscale"); err == nil {
		return true
	}
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/Applications/Tailscale.app",
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			"/opt/homebrew/bin/tailscale",
			"/usr/local/bin/tailscale",
		}
	case "windows":
		candidates = []string{
			`C:\Program Files\Tailscale\tailscale.exe`,
			`C:\Program Files (x86)\Tailscale\tailscale.exe`,
		}
	default:
		candidates = []string{
			"/usr/bin/tailscale",
			"/usr/local/bin/tailscale",
			"/usr/sbin/tailscaled",
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// ProbeSystemTailscale queries the host's system Tailscale daemon (tailscaled / GUI app)
// and falls back to binary/app presence detection when the daemon is stopped or not installed.
func ProbeSystemTailscale(ctx context.Context) SystemTailscaleStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	st, err := probeSystemTailscaleStatusFn(pctx)
	if err != nil || st == nil {
		if detectSystemTailscaleInstalledFn() {
			return SystemTailscaleStatus{
				Installed: true,
				State:     "stopped",
			}
		}
		return SystemTailscaleStatus{
			Installed: false,
			State:     "not_installed",
		}
	}
	return systemTailscaleStatusFromIPN(st)
}

func systemTailscaleStatusFromIPN(st *ipnstate.Status) SystemTailscaleStatus {
	out := SystemTailscaleStatus{
		Installed: true,
		State:     "stopped",
		Account:   ExtractTailscaleAccount(st),
	}
	if st == nil {
		return out
	}
	if st.CurrentTailnet != nil {
		out.Tailnet = strings.TrimSpace(st.CurrentTailnet.Name)
	}
	if st.Self != nil {
		out.Hostname = strings.TrimSpace(st.Self.HostName)
		out.DNSName = strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
	}
	out.IP = pickPreferredIP(st.TailscaleIPs)

	switch strings.ToLower(strings.TrimSpace(st.BackendState)) {
	case "running":
		if out.IP != "" || out.DNSName != "" {
			out.State = "running"
		} else {
			out.State = "starting"
		}
	case "needslogin", "needsmachineauth":
		out.State = "needs_login"
	case "starting":
		out.State = "starting"
	case "stopped", "nostate", "":
		out.State = "stopped"
	default:
		out.State = "stopped"
	}
	return out
}

// IsTailscaleCGNATIP reports whether ip falls inside the Tailscale CGNAT range 100.64.0.0/10.
func IsTailscaleCGNATIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	return addr.Is4() && tailscaleCGNATPrefix.Contains(addr)
}

// IsTailscaleCGNATAddr reports whether rawAddr (host or host:port) is a Tailscale CGNAT IP.
func IsTailscaleCGNATAddr(rawAddr string) bool {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return false
	}
	host := s
	if h, _, err := net.SplitHostPort(s); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.Is4() && tailscaleCGNATPrefix.Contains(addr)
}
