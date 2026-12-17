package mesh

import "github.com/quic-go/quic-go"

func (n *Node) PeerIDString() string {
	if n == nil || n.id == nil {
		return ""
	}
	return n.id.PeerID.String()
}

func (n *Node) PQPublicKeyFingerprint() string {
	if n == nil || n.id == nil {
		return ""
	}
	return n.id.PQPublicKeyFingerprint()
}

func (n *Node) StaticListenAddrs() []string {
	if n == nil || n.magic == nil {
		return nil
	}
	addr := n.magic.LocalAddr()
	if addr == nil {
		return nil
	}
	return []string{addr.String()}
}

func (n *Node) ClearPeers() []PeerID {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	if len(n.conns) == 0 && len(n.peerAddrs) == 0 && len(n.peerUnderlays) == 0 &&
		len(n.peerRelayHints) == 0 && len(n.lastPathIndirect) == 0 &&
		len(n.peerPQKeys) == 0 && len(n.connSecurity) == 0 {
		n.mu.Unlock()
		return nil
	}
	seen := make(map[PeerID]struct{}, len(n.conns)+len(n.peerAddrs))
	var conns []*quic.Conn
	if len(n.conns) > 0 {
		conns = make([]*quic.Conn, 0, len(n.conns))
	}
	for p, c := range n.conns {
		seen[p] = struct{}{}
		if c != nil {
			conns = append(conns, c)
		}
	}
	for p := range n.peerAddrs {
		seen[p] = struct{}{}
	}
	for p := range n.peerUnderlays {
		seen[p] = struct{}{}
	}
	for p := range n.peerRelayHints {
		seen[p] = struct{}{}
	}
	for p := range n.peerPQKeys {
		seen[p] = struct{}{}
	}
	clear(n.conns)
	clear(n.peerAddrs)
	clear(n.peerUnderlays)
	clear(n.peerRelayHints)
	clear(n.lastPathIndirect)
	clear(n.peerPQKeys)
	clear(n.connSecurity)
	clear(n.allConns)
	clear(n.directThrottledUntil)
	clear(n.steeringPeers)
	n.mu.Unlock()

	for _, c := range conns {
		conn := c
		go func() {
			_ = conn.CloseWithError(errCodeNodeClosing, "left mesh network")
		}()
	}
	out := make([]PeerID, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	return out
}
