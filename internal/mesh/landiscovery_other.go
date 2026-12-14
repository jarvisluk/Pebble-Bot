//go:build !unix

package mesh

import "net"

func setReuseSocketOptions(_ uintptr) error {
	return nil
}

func joinMDNSGroup(_ *net.UDPConn) {}
