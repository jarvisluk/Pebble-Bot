package tunnel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/netchaos"
	"github.com/jarvisluk/pebble-kit/mesh/pathmgr"
)

func generateTestOuterTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	srvTLS := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		MinVersion:   tls.VersionTLS12,
	}
	cliTLS := &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}
	return srvTLS, cliTLS
}

func startSessionEchoHTTPServer(t *testing.T, ctx context.Context, ln mesh.TransportListener, body string) func() {
	t.Helper()
	httpLn := newSessionStreamListener(ctx, ln, mesh.StreamHTTP)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}),
	}
	go func() { _ = srv.Serve(httpLn) }()
	return func() {
		_ = srv.Close()
		_ = httpLn.Close()
	}
}

type sessionStreamListener struct {
	addr     net.Addr
	acceptCh chan net.Conn
	closedCh chan struct{}
	once     sync.Once
}

func newSessionStreamListener(ctx context.Context, ln mesh.TransportListener, wantKind mesh.StreamKind) *sessionStreamListener {
	sl := &sessionStreamListener{
		addr:     ln.Addr(),
		acceptCh: make(chan net.Conn, 16),
		closedCh: make(chan struct{}),
	}
	go func() {
		for {
			sess, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func(s mesh.TransportSession) {
				defer func() { _ = s.CloseWithError(0, "done") }()
				for {
					kind, st, aerr := s.AcceptStream(ctx)
					if aerr != nil {
						return
					}
					if kind != wantKind {
						_ = st.Close()
						continue
					}
					select {
					case sl.acceptCh <- st:
					case <-sl.closedCh:
						_ = st.Close()
						return
					case <-ctx.Done():
						_ = st.Close()
						return
					}
				}
			}(sess)
		}
	}()
	return sl
}

func (l *sessionStreamListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.closedCh:
		return nil, net.ErrClosed
	}
}

func (l *sessionStreamListener) Close() error {
	l.once.Do(func() { close(l.closedCh) })
	return nil
}

func (l *sessionStreamListener) Addr() net.Addr { return l.addr }

func fastTestRacerConfig() *pathmgr.RacerConfig {
	return &pathmgr.RacerConfig{
		StageDelays: [5]time.Duration{
			0,
			5 * time.Millisecond,
			10 * time.Millisecond,
			25 * time.Millisecond,
			60 * time.Millisecond,
		},
		HighPriorityYield: 10 * time.Millisecond,
		Stage4Timeout:     3 * time.Second,
	}
}

func TestParseAnyLinkMultiProtocolEndpoints(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}

	rawPipe := fmt.Sprintf("mesh://%s@198.51.100.10:4433?ep=tcp://198.51.100.10:443|wss://198.51.100.10:443/v1/mesh/ws|h2://198.51.100.10:443/v1/mesh/h2stream|poll://198.51.100.10:443/v1/mesh/poll#token=mp-tok", id.PeerID.String())
	p, err := ParseAnyLink(rawPipe)
	if err != nil {
		t.Fatalf("ParseAnyLink pipe endpoints: %v", err)
	}
	if p.Scheme != "mesh" || p.Token != "mp-tok" || p.MeshPeerID == nil || *p.MeshPeerID != id.PeerID {
		t.Fatalf("unexpected parsed link: %+v", p)
	}
	if len(p.Endpoints) != 4 {
		t.Fatalf("expected 4 endpoints, got %d (%+v)", len(p.Endpoints), p.Endpoints)
	}

	rawRepeated := fmt.Sprintf("mesh://%s@198.51.100.10:4433?ep=tcp://127.0.0.1:8443&ep=wss://127.0.0.1:9443#token=rep-tok", id.PeerID.String())
	p2, err := ParseAnyLink(rawRepeated)
	if err != nil {
		t.Fatalf("ParseAnyLink repeated ep: %v", err)
	}
	if len(p2.Endpoints) != 2 || p2.Endpoints[0].Proto != "tcp" || p2.Endpoints[1].Proto != "wss" {
		t.Fatalf("unexpected repeated endpoints: %+v", p2.Endpoints)
	}
}

func TestMultiProtocolFailoverUDPBlackholeToTCPTLSAndWSS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	serverID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity(server): %v", err)
	}
	clientID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity(client): %v", err)
	}

	srvOuterTLS, cliOuterTLS := generateTestOuterTLS(t)
	reg := mesh.NewDefaultDriverRegistry()

	tcpDrv, ok := reg.Get("tcp_tls")
	if !ok {
		t.Fatal("missing tcp_tls driver")
	}
	wssDrv, ok := reg.Get("wss")
	if !ok {
		t.Fatal("missing wss driver")
	}

	tcpLn, err := tcpDrv.Listen(ctx, "127.0.0.1:0", mesh.SessionAuthConfig{Identity: serverID})
	if err != nil {
		t.Fatalf("tcpDrv.Listen: %v", err)
	}
	defer func() { _ = tcpLn.Close() }()
	stopTCPHTTP := startSessionEchoHTTPServer(t, ctx, tcpLn, "tcp-tls-yamux-ok")
	defer stopTCPHTTP()

	wssLn, err := wssDrv.Listen(ctx, "127.0.0.1:0", mesh.SessionAuthConfig{
		Identity:  serverID,
		TLSConfig: srvOuterTLS,
	})
	if err != nil {
		t.Fatalf("wssDrv.Listen: %v", err)
	}
	defer func() { _ = wssLn.Close() }()
	stopWSSHTTP := startSessionEchoHTTPServer(t, ctx, wssLn, "wss-inner-tls-yamux-ok")
	defer stopWSSHTTP()

	// Deterministic 100% UDP blackhole pair via pebble-kit/mesh/netchaos.
	udpClient, udpServer := netchaos.NewChaosPacketPairSymmetric(netchaos.Profile{
		Seed:      7,
		Blackhole: true,
	})
	defer func() { _ = udpClient.Close() }()
	defer func() { _ = udpServer.Close() }()

	blackholeQUIC := func(dctx context.Context, _ string, _ mesh.PeerID) (mesh.TransportSession, error) {
		if _, werr := udpClient.WriteTo([]byte("QUIC-INIT"), udpServer.LocalAddr()); werr != nil {
			return nil, werr
		}
		_ = udpClient.SetReadDeadline(time.Now().Add(35 * time.Millisecond))
		buf := make([]byte, 32)
		_, _, rerr := udpClient.ReadFrom(buf)
		if dctx.Err() != nil {
			return nil, dctx.Err()
		}
		if rerr != nil {
			return nil, fmt.Errorf("udp blackhole: %w", rerr)
		}
		return nil, errors.New("unexpected udp blackhole reply")
	}

	deadUDP := "198.51.100.250:4433"

	t.Run("UDPBlackhole_Failover_To_T2_TCPTLS", func(t *testing.T) {
		link := fmt.Sprintf("mesh://%s@%s?ep=tcp://%s&ep=wss://%s#token=t2-tok",
			serverID.PeerID.String(), deadUDP, tcpLn.Addr().String(), wssLn.Addr().String())

		dialer, err := NewMultiProtocolDialer(MultiProtocolOptions{
			MeshTransportOptions: MeshTransportOptions{
				Identity:   clientID,
				StreamKind: mesh.StreamHTTP,
			},
			RacerConfig:    fastTestRacerConfig(),
			OuterTLSConfig: cliOuterTLS,
			QUICDialFunc:   blackholeQUIC,
		})
		if err != nil {
			t.Fatalf("NewMultiProtocolDialer: %v", err)
		}
		defer func() { _ = dialer.Close() }()

		sess, res, err := dialer.DialSession(ctx, link)
		if err != nil {
			t.Fatalf("DialSession(T2 failover): %v", err)
		}
		defer func() { _ = sess.CloseWithError(0, "test-done") }()

		if res.Candidate.Class != pathmgr.TransportTCPTLS443 {
			t.Fatalf("expected winner %q, got %q", pathmgr.TransportTCPTLS443, res.Candidate.Class)
		}
		if caps := sess.Capabilities(); caps.Protocol != "tcp-tls" || caps.SupportsNativeDatagram {
			t.Fatalf("unexpected T2 session capabilities: %+v", caps)
		}

		cli := &http.Client{
			Transport: &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					return sess.OpenStream(dctx, mesh.StreamHTTP)
				},
			},
		}
		defer cli.CloseIdleConnections()
		resp, err := cli.Get("http://mesh.local/t2")
		if err != nil {
			t.Fatalf("HTTP GET over T2 TCP/TLS: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if resp.StatusCode != http.StatusOK || string(body) != "tcp-tls-yamux-ok" {
			t.Fatalf("unexpected T2 response status=%d body=%q", resp.StatusCode, string(body))
		}
	})

	t.Run("UDPAndTCPDead_Failover_To_T3_WSS_InnerTLS", func(t *testing.T) {
		deadTCPLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("net.Listen: %v", err)
		}
		deadTCP := deadTCPLn.Addr().String()
		_ = deadTCPLn.Close()

		link := fmt.Sprintf("mesh://%s@%s?ep=tcp://%s&ep=wss://%s#token=t3-tok",
			serverID.PeerID.String(), deadUDP, deadTCP, wssLn.Addr().String())

		dialer, err := NewMultiProtocolDialer(MultiProtocolOptions{
			MeshTransportOptions: MeshTransportOptions{
				Identity:   clientID,
				StreamKind: mesh.StreamHTTP,
			},
			RacerConfig:    fastTestRacerConfig(),
			OuterTLSConfig: cliOuterTLS,
			QUICDialFunc:   blackholeQUIC,
		})
		if err != nil {
			t.Fatalf("NewMultiProtocolDialer: %v", err)
		}
		defer func() { _ = dialer.Close() }()

		sess, res, err := dialer.DialSession(ctx, link)
		if err != nil {
			t.Fatalf("DialSession(T3 WSS failover): %v", err)
		}
		defer func() { _ = sess.CloseWithError(0, "test-done") }()

		if res.Candidate.Class != pathmgr.TransportRelayWSS {
			t.Fatalf("expected winner %q, got %q", pathmgr.TransportRelayWSS, res.Candidate.Class)
		}
		if caps := sess.Capabilities(); caps.Protocol != "wss" || caps.SupportsNativeDatagram {
			t.Fatalf("unexpected T3 session capabilities: %+v", caps)
		}

		cli := &http.Client{
			Transport: &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					return sess.OpenStream(dctx, mesh.StreamHTTP)
				},
			},
		}
		defer cli.CloseIdleConnections()
		resp, err := cli.Get("http://mesh.local/t3")
		if err != nil {
			t.Fatalf("HTTP GET over T3 WSS: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if resp.StatusCode != http.StatusOK || string(body) != "wss-inner-tls-yamux-ok" {
			t.Fatalf("unexpected T3 response status=%d body=%q", resp.StatusCode, string(body))
		}
	})

	t.Run("ConnectMesh_AutoMultiProtocol_BackwardCompat", func(t *testing.T) {
		deadUDPLn, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("ListenPacket: %v", err)
		}
		deadLocalUDP := deadUDPLn.LocalAddr().String()
		_ = deadUDPLn.Close()

		link := fmt.Sprintf("mesh://%s@%s?ep=tcp://%s#token=compat-tok",
			serverID.PeerID.String(), deadLocalUDP, tcpLn.Addr().String())

		dialFn, closeFn, err := ConnectMesh(ctx, link, MeshTransportOptions{
			Identity:          clientID,
			ListenAddr:        "127.0.0.1:0",
			DirectDialTimeout: 120 * time.Millisecond,
			StreamKind:        mesh.StreamHTTP,
		})
		if err != nil {
			t.Fatalf("ConnectMesh with ep=tcp fallback: %v", err)
		}
		defer func() { _ = closeFn() }()

		cli := &http.Client{
			Transport: &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					return dialFn(dctx)
				},
			},
		}
		defer cli.CloseIdleConnections()
		resp, err := cli.Get("http://mesh.local/compat")
		if err != nil {
			t.Fatalf("HTTP GET via ConnectMesh ep=tcp: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if resp.StatusCode != http.StatusOK || string(body) != "tcp-tls-yamux-ok" {
			t.Fatalf("unexpected ConnectMesh response status=%d body=%q", resp.StatusCode, string(body))
		}
	})
}
