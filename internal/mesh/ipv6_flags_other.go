//go:build !darwin

package mesh

import "net"

type ipv6AddrPreference uint8

const (
	ipv6AddrSkip ipv6AddrPreference = iota
	ipv6AddrTemporary
	ipv6AddrPreferred
)

func classifyIPv6Addr(_ string, _ net.IP) ipv6AddrPreference {
	return ipv6AddrPreferred
}
