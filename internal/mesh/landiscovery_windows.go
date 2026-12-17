//go:build windows

package mesh

import (
	"net"

	"golang.org/x/sys/windows"
)

func setReuseSocketOptions(fd uintptr) error {
	return windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
}

func joinMDNSGroup(conn *net.UDPConn) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	mreq, lanIPs := &windows.IPMreq{Multiaddr: [4]byte{224, 0, 0, 251}}, CollectLANIPv4s()
	_ = raw.Control(func(fd uintptr) {
		h := windows.Handle(fd)
		joinedAny := false
		for _, ip4 := range lanIPs {
			v4 := ip4.To4()
			if v4 == nil {
				continue
			}
			copy(mreq.Interface[:], v4)
			zzIf(windows.SetsockoptIPMreq(h, windows.IPPROTO_IP, windows.IP_ADD_MEMBERSHIP, mreq) == nil, func() { joinedAny = true })
		}
		if !joinedAny {
			mreq.Interface = [4]byte{0, 0, 0, 0}
			_ = windows.SetsockoptIPMreq(h, windows.IPPROTO_IP, windows.IP_ADD_MEMBERSHIP, mreq)
		}
		_ = windows.SetsockoptInt(h, windows.IPPROTO_IP, windows.IP_MULTICAST_TTL, 255)
		_ = windows.SetsockoptInt(h, windows.IPPROTO_IP, windows.IP_MULTICAST_LOOP, 1)
	})
}

func writeMDNSMulticast(conn *net.UDPConn, pkt []byte, mcast *net.UDPAddr) {
	if conn == nil || mcast == nil || len(pkt) == 0 {
		return
	}
	lanIPs := CollectLANIPv4s()
	if len(lanIPs) == 0 {
		_, _ = conn.WriteToUDP(pkt, mcast)
		return
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		_, _ = conn.WriteToUDP(pkt, mcast)
		return
	}
	sentAny := false
	for _, ip4 := range lanIPs {
		v4 := ip4.To4()
		if v4 == nil {
			continue
		}
		var ifAddr [4]byte
		copy(ifAddr[:], v4)
		var setErr error
		if ctrlErr := raw.Control(func(fd uintptr) {
			setErr = windows.SetsockoptInet4Addr(windows.Handle(fd), windows.IPPROTO_IP, windows.IP_MULTICAST_IF, ifAddr)
		}); ctrlErr == nil && setErr == nil {
			if _, werr := conn.WriteToUDP(pkt, mcast); werr == nil {
				sentAny = true
			}
		}
	}
	zzIf(!sentAny, func() { _, _ = conn.WriteToUDP(pkt, mcast) })
}
