//go:build !unix

package mesh

import "net"

func setReuseSocketOptions(_ uintptr) error {
	return nil
}

func joinMDNSGroup(_ *net.UDPConn) {}

func writeMDNSMulticast(conn *net.UDPConn, pkt []byte, mcast *net.UDPAddr) {
	if conn != nil && mcast != nil && len(pkt) > 0 {
		_, _ = conn.WriteToUDP(pkt, mcast)
	}
}
