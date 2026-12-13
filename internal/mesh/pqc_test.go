package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestPostQuantumKEXNegotiatedAndDowngradeRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode server: %v", err)
	}
	defer func() { _ = srv.Close() }()

	cli, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode client: %v", err)
	}
	defer func() { _ = cli.Close() }()

	srvPID := srv.PeerID()
	gotPeer, err := cli.DialAddr(ctx, srv.LocalAddr().String(), &srvPID)
	if err != nil {
		t.Fatalf("DialAddr: %v", err)
	}
	if gotPeer != srv.PeerID() {
		t.Fatalf("gotPeer = %s, want %s", gotPeer, srv.PeerID())
	}

	cliSec, ok := cli.PeerSecurityInfo(srv.PeerID())
	if !ok {
		t.Fatal("missing PeerSecurityInfo on client")
	}
	if !cliSec.PostQuantumKEX || !IsPostQuantumCurveID(cliSec.CurveID) || cliSec.CurveID != tls.X25519MLKEM768 {
		t.Fatalf("client PeerSecurityInfo KEX unexpected: %+v", cliSec)
	}
	if !cliSec.HybridPQAuth || cliSec.PQAlgorithm != PQSignatureAlgorithm || cliSec.PeerPQFingerprint == "" {
		t.Fatalf("client PeerSecurityInfo auth unexpected: %+v", cliSec)
	}
	srvSec, ok := srv.PeerSecurityInfo(cli.PeerID())
	if !ok {
		t.Fatal("missing PeerSecurityInfo on server")
	}
	if !srvSec.PostQuantumKEX || srvSec.CurveID != tls.X25519MLKEM768 || !srvSec.HybridPQAuth {
		t.Fatalf("server PeerSecurityInfo unexpected: %+v", srvSec)
	}

	if _, err := cli.Ping(ctx, srv.PeerID()); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	rogueID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rogueTLS, err := ClientTLSConfig(TLSOptions{
		Identity:     rogueID,
		ExpectedPeer: &srvPID,
		ALPN:         []string{ALPNProtocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	rogueTLS.CurvePreferences = []tls.CurveID{tls.X25519}

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	tr := &quic.Transport{Conn: pc}
	defer func() { _ = tr.Close() }()

	raddr, err := net.ResolveUDPAddr("udp", srv.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
	defer dcancel()
	if conn, derr := tr.Dial(dctx, raddr, rogueTLS, DefaultQUICConfig()); derr == nil {
		_ = conn.CloseWithError(0, "unexpected classical success")
		t.Fatal("expected classical X25519 client dial to be rejected by post-quantum server TLS config")
	}
}

func TestHybridSignatureAndIdentityV1Migration(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	if id.PQPrivateKey == nil || id.PQPublicKey == nil {
		t.Fatal("expected non-nil ML-DSA-65 keypair")
	}
	if len(id.PQPrivateKey.Bytes()) != mldsa.PrivateKeySize {
		t.Fatalf("ML-DSA private seed size = %d, want %d", len(id.PQPrivateKey.Bytes()), mldsa.PrivateKeySize)
	}

	msg := []byte("pebble-mesh-pqc-hybrid-test-payload")
	sig, err := id.SignHybrid("test.domain", msg)
	if err != nil {
		t.Fatalf("SignHybrid: %v", err)
	}
	if err := VerifyHybrid(id.PeerID, id.PQPublicKey, "test.domain", msg, sig); err != nil {
		t.Fatalf("VerifyHybrid valid: %v", err)
	}
	if err := VerifyHybrid(id.PeerID, id.PQPublicKey, "other.domain", msg, sig); !errors.Is(err, ErrPQCAuthFailed) {
		t.Fatalf("wrong domain err = %v, want ErrPQCAuthFailed", err)
	}

	tamperedEd := sig
	tamperedEd.Ed25519 = append([]byte(nil), sig.Ed25519...)
	tamperedEd.Ed25519[0] ^= 0xff
	if err := VerifyHybrid(id.PeerID, id.PQPublicKey, "test.domain", msg, tamperedEd); !errors.Is(err, ErrPQCAuthFailed) {
		t.Fatalf("tampered Ed25519 err = %v, want ErrPQCAuthFailed", err)
	}

	tamperedPQ := sig
	tamperedPQ.MLDSA65 = append([]byte(nil), sig.MLDSA65...)
	tamperedPQ.MLDSA65[len(tamperedPQ.MLDSA65)/2] ^= 0xff
	if err := VerifyHybrid(id.PeerID, id.PQPublicKey, "test.domain", msg, tamperedPQ); !errors.Is(err, ErrPQCAuthFailed) {
		t.Fatalf("tampered ML-DSA-65 err = %v, want ErrPQCAuthFailed", err)
	}

	_, edPriv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	detID, err := IdentityFromPrivateKey(edPriv)
	if err != nil {
		t.Fatalf("IdentityFromPrivateKey: %v", err)
	}

	stateDir := t.TempDir()
	v1Doc := map[string]any{
		"version": 1,
		"peerId":  detID.PeerID.String(),
		"seed":    base64.StdEncoding.EncodeToString(edPriv.Seed()),
	}
	rawV1, err := json.MarshalIndent(v1Doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	idPath := IdentityPath(stateDir)
	if err := os.WriteFile(idPath, rawV1, 0o600); err != nil {
		t.Fatal(err)
	}

	migrated, err := LoadOrCreateIdentity(stateDir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity v1 migration: %v", err)
	}
	if migrated.PeerID != detID.PeerID {
		t.Fatalf("migrated PeerID = %s, want %s", migrated.PeerID, detID.PeerID)
	}
	if !migrated.PQPublicKey.Equal(detID.PQPublicKey) {
		t.Fatal("migrated PQPublicKey mismatch")
	}

	st, err := os.Stat(idPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("upgraded identity perms = %o, want 0600", st.Mode().Perm())
	}

	rawV2, err := os.ReadFile(idPath)
	if err != nil {
		t.Fatal(err)
	}
	var disk persistedIdentity
	if err := json.Unmarshal(rawV2, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Version != 2 || disk.PQAlg != PQSignatureAlgorithm || disk.PQSeedB64 == "" || disk.PQPubHash != migrated.PQPublicKeyFingerprint() {
		t.Fatalf("unexpected upgraded disk identity: %+v", disk)
	}

	reloaded, err := LoadOrCreateIdentity(stateDir)
	if err != nil {
		t.Fatalf("reload upgraded identity: %v", err)
	}
	if reloaded.PeerID != migrated.PeerID || !reloaded.PQPublicKey.Equal(migrated.PQPublicKey) {
		t.Fatal("reloaded identity mismatch after v2 upgrade")
	}
}

func TestPQCKeyPinMismatchAndUnauthenticatedStreamBypassRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	evilPQ, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	forgedID := &Identity{
		PrivateKey:   append(ed25519.PrivateKey(nil), idB.PrivateKey...),
		PublicKey:    append(ed25519.PublicKey(nil), idB.PublicKey...),
		PeerID:       idB.PeerID,
		PQPrivateKey: evilPQ,
		PQPublicKey:  evilPQ.PublicKey(),
	}

	nodeA, err := NewNode(NodeConfig{
		Identity:    idA,
		ListenAddr:  "127.0.0.1:0",
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nodeA.Close() }()

	if err := nodeA.PinPeerPQPublicKey(idB.PeerID, idB.PQPublicKey); err != nil {
		t.Fatalf("PinPeerPQPublicKey: %v", err)
	}

	forgedServer, err := NewNode(NodeConfig{
		Identity:   forgedID,
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = forgedServer.Close() }()

	nodeA.AddPeer(idB.PeerID, forgedServer.LocalAddr().String())
	if _, err := nodeA.DialPeer(ctx, idB.PeerID); !errors.Is(err, ErrPQCKeyMismatch) {
		t.Fatalf("dial forged PQC key err = %v, want ErrPQCKeyMismatch", err)
	}

	nodeB2, err := NewNode(NodeConfig{
		Identity:    forgedID,
		ListenAddr:  "127.0.0.1:0",
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nodeB2.Close() }()

	_, _ = nodeB2.DialAddr(ctx, nodeA.LocalAddr().String(), &idA.PeerID)
	for _, p := range nodeA.ConnectedPeers() {
		if p == idB.PeerID {
			t.Fatal("nodeA admitted forged PQC key peer into connected pool")
		}
	}

	nodeAPID := nodeA.PeerID()
	rogueClientTLS, err := ClientTLSConfig(TLSOptions{
		Identity:     evilPeerIdentity(t),
		ExpectedPeer: &nodeAPID,
		ALPN:         []string{ALPNProtocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	rawTr := &quic.Transport{Conn: pc}
	defer func() { _ = rawTr.Close() }()

	nodeAUAddr, err := net.ResolveUDPAddr("udp", nodeA.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	rawConn, err := rawTr.Dial(ctx, nodeAUAddr, rogueClientTLS, DefaultQUICConfig())
	if err != nil {
		t.Fatalf("raw quic dial: %v", err)
	}
	defer func() { _ = rawConn.CloseWithError(0, "cleanup") }()

	bypassStream, err := rawConn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("open bypass stream: %v", err)
	}
	_, _ = bypassStream.Write([]byte{byte(StreamControlRPC)})
	_, _ = io.WriteString(bypassStream, pingRequestLine)

	buf := make([]byte, 64)
	_ = bypassStream.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, rerr := bypassStream.Read(buf); rerr == nil && n > 0 {
		t.Fatalf("expected unauthenticated bypass stream to be rejected, got %q", string(buf[:n]))
	}
}

func evilPeerIdentity(t *testing.T) *Identity {
	t.Helper()
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUDPRelayRejectsStaleTimestampReplay(t *testing.T) {
	srv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr: "127.0.0.1:0",
		AuthToken:  "replay-guard-secret",
	})
	if err != nil {
		t.Fatalf("StartUDPRelayServerWithConfig: %v", err)
	}
	defer func() { _ = srv.Close() }()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()

	bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
	stalePkt := make([]byte, bodyEnd+relayAuthTagSize)
	stalePkt[0] = relayTypeRegisterAuth
	copy(stalePkt[1:33], idA.PeerID[:])
	staleTS := time.Now().Add(-3 * time.Minute).Unix()
	binary.BigEndian.PutUint64(stalePkt[relayHeaderRegisterSize:bodyEnd], uint64(staleTS))
	copy(stalePkt[bodyEnd:], computeRelayAuthTag([]byte("replay-guard-secret"), stalePkt[:bodyEnd]))

	if _, err := pc.WriteTo(stalePkt, srv.Addr()); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(time.Second)
	for srv.Stats().AuthFailures == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	st := srv.Stats()
	if st.AuthFailures == 0 || st.ActivePeers != 0 {
		t.Fatalf("expected stale timestamp replay rejection with 0 active peers, stats=%+v", st)
	}
}

func TestPeerLinkWithTailcatAndRelayQuery(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tcAddr := "tcEXAMPLETAILCATADDRESS"
	relayURL := "wss://relay.example.com/relay"

	both := FormatPeerLinkWithOptions(id.PeerID, "192.168.1.10:4433", PeerLinkOptions{
		Relay:       relayURL,
		TailcatAddr: tcAddr,
	})
	parsed, err := ParsePeerTargetFull(both)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(both): %v", err)
	}
	if parsed.Peer == nil || *parsed.Peer != id.PeerID || parsed.Addr != "192.168.1.10:4433" || parsed.Relay != relayURL || parsed.TailcatAddr != tcAddr {
		t.Fatalf("unexpected parsed target: %+v", parsed)
	}

	tcOnly := FormatPeerLinkWithOptions(id.PeerID, "", PeerLinkOptions{TailcatAddr: tcAddr})
	parsedTC, err := ParsePeerTargetFull(tcOnly)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(tcOnly): %v", err)
	}
	if parsedTC.Peer == nil || *parsedTC.Peer != id.PeerID || parsedTC.Addr != "" || parsedTC.TailcatAddr != tcAddr {
		t.Fatalf("unexpected parsed tcOnly target: %+v", parsedTC)
	}

	relayCompat := FormatPeerLinkWithRelay(id.PeerID, "10.0.0.2:4433", relayURL)
	if !strings.Contains(relayCompat, "relay=") || strings.Contains(relayCompat, "tailcat=") {
		t.Fatalf("FormatPeerLinkWithRelay = %q unexpected", relayCompat)
	}
}
