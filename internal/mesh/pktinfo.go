package mesh

import (
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"net"
	"net/netip"
	"sync"
)

const (
	udpPktInfoMaxPeers = 512
	udpPktInfoOOBSize  = 256
)

type udpPktInfo struct {
	src     net.IP
	ifIndex int
	isV6    bool
	oob     []byte
}

type udpPktInfoTracker struct {
	enabled bool
	mu      sync.RWMutex
	peers   map[netip.AddrPort]udpPktInfo
}

func newUDPPktInfoTracker(pc net.PacketConn) *udpPktInfoTracker {
	t := &udpPktInfoTracker{}
	uc, ok := pc.(*net.UDPConn)
	if !ok || uc == nil {
		return t
	}
	v6OK := ipv6.NewPacketConn(uc).SetControlMessage(ipv6.FlagDst|ipv6.FlagInterface, true) == nil
	v4OK := ipv4.NewPacketConn(uc).SetControlMessage(ipv4.FlagDst|ipv4.FlagInterface, true) == nil
	if v6OK || v4OK {
		t.enabled = true
		t.peers = make(map[netip.AddrPort]udpPktInfo, 32)
	}
	return t
}

func (t *udpPktInfoTracker) record(raddr *net.UDPAddr, oob []byte) {
	if t == nil || !t.enabled || raddr == nil || len(oob) == 0 {
		return
	}
	ap := raddr.AddrPort()
	if !ap.IsValid() {
		return
	}
	var info udpPktInfo
	if raddr.IP.To4() == nil {
		var cm ipv6.ControlMessage
		if err := cm.Parse(oob); err != nil || len(cm.Dst) == 0 || cm.Dst.IsUnspecified() {
			return
		}
		src := append(net.IP(nil), cm.Dst.To16()...)
		oobOut := (&ipv6.ControlMessage{Src: src, IfIndex: cm.IfIndex}).Marshal()
		if len(oobOut) == 0 {
			return
		}
		info = udpPktInfo{src: src, ifIndex: cm.IfIndex, isV6: true, oob: oobOut}
	} else {
		var cm4 ipv4.ControlMessage
		if err := cm4.Parse(oob); err == nil && len(cm4.Dst) > 0 && !cm4.Dst.IsUnspecified() {
			if src4 := cm4.Dst.To4(); src4 != nil {
				src := append(net.IP(nil), src4...)
				oobOut := (&ipv4.ControlMessage{Src: src, IfIndex: cm4.IfIndex}).Marshal()
				if len(oobOut) > 0 {
					info = udpPktInfo{src: src, ifIndex: cm4.IfIndex, isV6: false, oob: oobOut}
				}
			}
		}
		if len(info.oob) == 0 {
			var cm6 ipv6.ControlMessage
			if err := cm6.Parse(oob); err != nil || len(cm6.Dst) == 0 || cm6.Dst.IsUnspecified() {
				return
			}
			src := append(net.IP(nil), cm6.Dst.To16()...)
			oobOut := (&ipv6.ControlMessage{Src: src, IfIndex: cm6.IfIndex}).Marshal()
			if len(oobOut) == 0 {
				return
			}
			info = udpPktInfo{src: src, ifIndex: cm6.IfIndex, isV6: true, oob: oobOut}
		}
	}

	t.mu.RLock()
	prev, exists := t.peers[ap]
	t.mu.RUnlock()
	if exists && prev.isV6 == info.isV6 && prev.ifIndex == info.ifIndex && prev.src.Equal(info.src) {
		return
	}

	t.mu.Lock()
	if len(t.peers) >= udpPktInfoMaxPeers {
		t.peers = make(map[netip.AddrPort]udpPktInfo, 32)
	}
	t.peers[ap] = info
	t.mu.Unlock()
}

func (t *udpPktInfoTracker) lookupOOB(ua *net.UDPAddr) ([]byte, netip.AddrPort, bool) {
	if t == nil || !t.enabled || ua == nil {
		return nil, netip.AddrPort{}, false
	}
	ap := ua.AddrPort()
	if !ap.IsValid() {
		return nil, netip.AddrPort{}, false
	}
	t.mu.RLock()
	info, ok := t.peers[ap]
	t.mu.RUnlock()
	if !ok || len(info.oob) == 0 {
		return nil, ap, false
	}
	return info.oob, ap, true
}

func (t *udpPktInfoTracker) delete(ap netip.AddrPort) {
	if t == nil || !t.enabled || !ap.IsValid() {
		return
	}
	t.mu.Lock()
	delete(t.peers, ap)
	t.mu.Unlock()
}
