package mesh

import (
	"net"
	"testing"
	"time"
)

func TestMagicConnUDPPktInfoRoundTripIPv6AndIPv4(t *testing.T) {
	mc, err := NewMagicConn(":0", nil, nil)
	if err != nil {
		t.Fatalf("NewMagicConn: %v", err)
	}
	defer func() { _ = mc.Close() }()
	port := mc.LocalAddr().(*net.UDPAddr).Port

	cases := []struct {
		name string
		netw string
		dst  *net.UDPAddr
	}{
		{name: "ipv6_loopback", netw: "udp6", dst: &net.UDPAddr{IP: net.IPv6loopback, Port: port}},
		{name: "ipv4_loopback", netw: "udp4", dst: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli, err := net.DialUDP(tc.netw, nil, tc.dst)
			if err != nil {
				t.Skipf("skip %s: %v", tc.name, err)
			}
			defer func() { _ = cli.Close() }()

			want := []byte("hello-" + tc.name)
			if _, err := cli.Write(want); err != nil {
				t.Fatalf("client write: %v", err)
			}

			_ = mc.SetReadDeadline(time.Now().Add(2 * time.Second))
			buf := make([]byte, 256)
			n, raddr, err := mc.ReadFrom(buf)
			if err != nil {
				t.Fatalf("server ReadFrom: %v", err)
			}
			if string(buf[:n]) != string(want) {
				t.Fatalf("server got %q, want %q", buf[:n], want)
			}

			if ua, ok := raddr.(*net.UDPAddr); ok && mc.pktInfo != nil && mc.pktInfo.enabled {
				if _, _, found := mc.pktInfo.lookupOOB(ua); !found && tc.netw == "udp6" {
					t.Fatalf("expected recorded IPv6 pktinfo for %v", ua)
				}
			}

			reply := []byte("pong-" + tc.name)
			if _, err := mc.WriteTo(reply, raddr); err != nil {
				t.Fatalf("server WriteTo: %v", err)
			}

			_ = cli.SetReadDeadline(time.Now().Add(2 * time.Second))
			rbuf := make([]byte, 256)
			rn, err := cli.Read(rbuf)
			if err != nil {
				t.Fatalf("client read reply: %v", err)
			}
			if string(rbuf[:rn]) != string(reply) {
				t.Fatalf("client got %q, want %q", rbuf[:rn], reply)
			}
		})
	}
}
