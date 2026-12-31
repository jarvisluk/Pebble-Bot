package config

import (
	"net"
	"net/url"
	"strings"
)

// IsLoopbackURL reports whether rawURL points to a loopback/host-local address
// (localhost, *.localhost, 127.0.0.0/8, ::1, 0.0.0.0, ::). Such endpoints belong
// strictly to their owner host and MUST NEVER be synced raw to other peers.
func IsLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}
