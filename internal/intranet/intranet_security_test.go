package intranet

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestIntranetMeshServerRejectsUntrustedPeer(t *testing.T) {
	t.Parallel()
	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer upstreamLn.Close()
	upstreamPort := upstreamLn.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, aerr := upstreamLn.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	idTrusted, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idUntrusted, err := mesh.GenerateIdentity()
	tbMust(t, err)
	idHost, err := mesh.GenerateIdentity()
	tbMust(t, err)

	nodeTrusted, err := mesh.NewNode(mesh.NodeConfig{Identity: idTrusted, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeTrusted.Close() }()
	nodeUntrusted, err := mesh.NewNode(mesh.NodeConfig{Identity: idUntrusted, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeUntrusted.Close() }()
	nodeHost, err := mesh.NewNode(mesh.NodeConfig{Identity: idHost, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeHost.Close() }()

	nodeTrusted.AddPeer(idHost.PeerID, nodeHost.LocalAddr().String())
	nodeUntrusted.AddPeer(idHost.PeerID, nodeHost.LocalAddr().String())

	srv := NewMeshServer(MeshServerOptions{
		AllowAccess:   func() bool { return true },
		IsPeerTrusted: func(p mesh.PeerID) bool { return p == idTrusted.PeerID },
		Discover: func(_ context.Context) []DiscoveredService {
			return []DiscoveredService{{Port: upstreamPort}}
		},
	})
	nodeHost.HandleStream(mesh.StreamPortProxy, srv.HandleStream)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Untrusted peer must be rejected with ErrCodePeerUntrusted on both Connect and Discover.
	if st, err := DialPeerPort(ctx, nodeUntrusted, idHost.PeerID, upstreamPort); err == nil {
		_ = st.Close()
		t.Fatal("expected DialPeerPort from untrusted peer to fail")
	} else {
		var pErr *IntranetError
		if !errors.As(err, &pErr) || pErr.Code != ErrCodePeerUntrusted {
			t.Fatalf("expected IntranetError(%s), got %v", ErrCodePeerUntrusted, err)
		}
	}
	if _, err := DiscoverPeerServices(ctx, nodeUntrusted, idHost.PeerID); err == nil {
		t.Fatal("expected DiscoverPeerServices from untrusted peer to fail")
	} else {
		var pErr *IntranetError
		if !errors.As(err, &pErr) || pErr.Code != ErrCodePeerUntrusted {
			t.Fatalf("expected IntranetError(%s) on discover, got %v", ErrCodePeerUntrusted, err)
		}
	}

	// Trusted peer succeeds on both Discover and Connect.
	svcs, err := DiscoverPeerServices(ctx, nodeTrusted, idHost.PeerID)
	tbMust(t, err)
	if len(svcs) != 1 || svcs[0].Port != upstreamPort {
		t.Fatalf("unexpected trusted discover result: %+v", svcs)
	}
	st, err := DialPeerPort(ctx, nodeTrusted, idHost.PeerID, upstreamPort)
	tbMust(t, err)
	_ = st.Close()
}
