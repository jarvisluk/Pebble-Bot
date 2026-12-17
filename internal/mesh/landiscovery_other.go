//go:build !unix && !windows

package mesh

import "net"

func setReuseSocketOptions(_ uintptr) error { return nil }
func joinMDNSGroup(_ *net.UDPConn)          {}
func writeMDNSMulticast(conn *net.UDPConn, pkt []byte, mcast *net.UDPAddr) {
	zzIf(conn != nil && mcast != nil && len(pkt) > 0, func() { _, _ = conn.WriteToUDP(pkt, mcast) })
}
