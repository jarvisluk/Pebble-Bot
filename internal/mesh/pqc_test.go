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
	"github.com/quic-go/quic-go"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostQuantumKEXNegotiatedAndDowngradeRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode server: %v", err)
	defer func() { _ = srv.Close() }()
	cli, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode client: %v", err)
	defer func() { _ = cli.Close() }()
	srvPID := srv.PeerID()
	gotPeer := tbVal(cli.DialAddr(ctx, srv.LocalAddr().String(), &srvPID))(t, "DialAddr: %v")
	tbLazyF(t, gotPeer != srv.PeerID(), "gotPeer = %s, want %s", func() []any { return []any{gotPeer, srv.PeerID()} })
	cliSec, ok := cli.PeerSecurityInfo(srv.PeerID())
	tbFailNowIf(t, !ok, "missing PeerSecurityInfo on client")
	tbFailIf(t, !cliSec.PostQuantumKEX || !IsPostQuantumCurveID(cliSec.CurveID) || cliSec.CurveID != tls.X25519MLKEM768, "client PeerSecurityInfo KEX unexpected: %+v", cliSec)
	tbFailIf(t, !cliSec.HybridPQAuth || cliSec.PQAlgorithm != PQSignatureAlgorithm || cliSec.PeerPQFingerprint == "", "client PeerSecurityInfo auth unexpected: %+v", cliSec)
	srvSec, ok := srv.PeerSecurityInfo(cli.PeerID())
	tbFailNowIf(t, !ok, "missing PeerSecurityInfo on server")
	tbFailIf(t, !srvSec.PostQuantumKEX || srvSec.CurveID != tls.X25519MLKEM768 || !srvSec.HybridPQAuth, "server PeerSecurityInfo unexpected: %+v", srvSec)
	tbMustf(t, tbDrop1(cli.Ping(ctx, srv.PeerID())), "Ping: %v")
	rogueID := tbVal(GenerateIdentity())(t)
	rogueTLS := tbVal(ClientTLSConfig(TLSOptions{Identity: rogueID, ExpectedPeer: &srvPID, ALPN: []string{ALPNProtocol}}))(t)
	rogueTLS.CurvePreferences = []tls.CurveID{tls.X25519}
	pc := tbVal(net.ListenPacket("udp", "127.0.0.1:0"))(t)
	defer func() { _ = pc.Close() }()
	tr := &quic.Transport{Conn: pc}
	defer func() { _ = tr.Close() }()
	raddr := tbVal(net.ResolveUDPAddr("udp", srv.LocalAddr().String()))(t)
	dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
	defer dcancel()
	if conn, derr := tr.Dial(dctx, raddr, rogueTLS, DefaultQUICConfig()); derr == nil {
		_ = conn.CloseWithError(0, "unexpected classical success")
		t.Fatal("expected classical X25519 client dial to be rejected by post-quantum server TLS config")
	}
}
func TestHybridSignatureAndIdentityV1Migration(t *testing.T) {
	id, err := GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity: %v", err)
	tbFailNowIf(t, id.PQPrivateKey == nil || id.PQPublicKey == nil, "expected non-nil ML-DSA-65 keypair")
	tbLazyF(t, len(id.PQPrivateKey.Bytes()) != mldsa.PrivateKeySize, "ML-DSA private seed size = %d, want %d", func() []any { return []any{len(id.PQPrivateKey.Bytes()), mldsa.PrivateKeySize} })
	msg := []byte("pebble-mesh-pqc-hybrid-test-payload")
	sig, err := id.SignHybrid("test.domain", msg)
	tbFailIf(t, err != nil, "SignHybrid: %v", err)
	tbMustf(t, VerifyHybrid(id.PeerID, id.PQPublicKey, "test.domain", msg, sig), "VerifyHybrid valid: %v")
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
	tbMust(t, err)
	detID, err := IdentityFromPrivateKey(edPriv)
	tbFailIf(t, err != nil, "IdentityFromPrivateKey: %v", err)
	stateDir, v1Doc := t.TempDir(), map[string]any{"version": 1, "peerId": detID.PeerID.String(), "seed": base64.StdEncoding.EncodeToString(edPriv.Seed())}
	rawV1, idPath := tbVal(json.MarshalIndent(v1Doc, "", "  "))(t), IdentityPath(stateDir)
	tbMust(t, os.WriteFile(idPath, rawV1, 0o600))
	migrated := tbVal(LoadOrCreateIdentity(stateDir))(t, "LoadOrCreateIdentity v1 migration: %v")
	tbFailIf(t, migrated.PeerID != detID.PeerID, "migrated PeerID = %s, want %s", migrated.PeerID, detID.PeerID)
	tbFailNowIf(t, !migrated.PQPublicKey.Equal(detID.PQPublicKey), "migrated PQPublicKey mismatch")
	if st := tbVal(os.Stat(idPath))(t); st.Mode().Perm() != 0o600 {
		t.Fatalf("upgraded identity perms = %o, want 0600", st.Mode().Perm())
	}
	rawV2 := tbVal(os.ReadFile(idPath))(t)
	var disk persistedIdentity
	tbMust(t, json.Unmarshal(rawV2, &disk))
	tbFailIf(t, disk.Version != 2 || disk.PQAlg != PQSignatureAlgorithm || disk.PQSeedB64 == "" || disk.PQPubHash != migrated.PQPublicKeyFingerprint(), "unexpected upgraded disk identity: %+v", disk)
	reloaded := tbVal(LoadOrCreateIdentity(stateDir))(t, "reload upgraded identity: %v")
	tbFailNowIf(t, reloaded.PeerID != migrated.PeerID || !reloaded.PQPublicKey.Equal(migrated.PQPublicKey), "reloaded identity mismatch after v2 upgrade")
}
func TestPQCKeyPinMismatchAndUnauthenticatedStreamBypassRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	idA, err := GenerateIdentity()
	tbMust(t, err)
	idB, err := GenerateIdentity()
	tbMust(t, err)
	evilPQ, err := mldsa.GenerateKey(mldsa.MLDSA65())
	tbMust(t, err)
	forgedID := &Identity{PrivateKey: append(ed25519.PrivateKey(nil), idB.PrivateKey...), PublicKey: append(ed25519.PublicKey(nil), idB.PublicKey...), PeerID: idB.PeerID, PQPrivateKey: evilPQ, PQPublicKey: evilPQ.PublicKey()}
	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", DialTimeout: 3 * time.Second})
	tbMust(t, err)
	defer func() { _ = nodeA.Close() }()
	tbMustf(t, nodeA.PinPeerPQPublicKey(idB.PeerID, idB.PQPublicKey), "PinPeerPQPublicKey: %v")
	forgedServer, err := NewNode(NodeConfig{Identity: forgedID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = forgedServer.Close() }()
	nodeA.AddPeer(idB.PeerID, forgedServer.LocalAddr().String())
	if _, err := nodeA.DialPeer(ctx, idB.PeerID); !errors.Is(err, ErrPQCKeyMismatch) {
		t.Fatalf("dial forged PQC key err = %v, want ErrPQCKeyMismatch", err)
	}
	nodeB2, err := NewNode(NodeConfig{Identity: forgedID, ListenAddr: "127.0.0.1:0", DialTimeout: 3 * time.Second})
	tbMust(t, err)
	defer func() { _ = nodeB2.Close() }()
	_, _ = nodeB2.DialAddr(ctx, nodeA.LocalAddr().String(), &idA.PeerID)
	for _, p := range nodeA.ConnectedPeers() {
		tbFailNowIf(t, p == idB.PeerID, "nodeA admitted forged PQC key peer into connected pool")
	}
	nodeAPID := nodeA.PeerID()
	rogueClientTLS, pc := tbVal(ClientTLSConfig(TLSOptions{Identity: evilPeerIdentity(t), ExpectedPeer: &nodeAPID, ALPN: []string{ALPNProtocol}}))(t), tbVal(net.ListenPacket("udp", "127.0.0.1:0"))(t)
	defer func() { _ = pc.Close() }()
	rawTr := &quic.Transport{Conn: pc}
	defer func() { _ = rawTr.Close() }()
	nodeAUAddr := tbVal(net.ResolveUDPAddr("udp", nodeA.LocalAddr().String()))(t)
	rawConn := tbVal(rawTr.Dial(ctx, nodeAUAddr, rogueClientTLS, DefaultQUICConfig()))(t, "raw quic dial: %v")
	defer func() { _ = rawConn.CloseWithError(0, "cleanup") }()
	bypassStream := tbVal(rawConn.OpenStreamSync(ctx))(t, "open bypass stream: %v")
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
	id := tbVal(GenerateIdentity())(t)
	return id
}
func TestUDPRelayRejectsStaleTimestampReplay(t *testing.T) {
	srv := tbVal(StartUDPRelayServerWithConfig(UDPRelayConfig{ListenAddr: "127.0.0.1:0", AuthToken: "replay-guard-secret"}))(t, "StartUDPRelayServerWithConfig: %v")
	defer func() { _ = srv.Close() }()
	idA, pc := tbVal(GenerateIdentity())(t), tbVal(net.ListenPacket("udp", "127.0.0.1:0"))(t)
	defer func() { _ = pc.Close() }()
	bodyEnd := relayHeaderRegisterSize + relayAuthTimestampSize
	stalePkt := make([]byte, bodyEnd+relayAuthTagSize)
	stalePkt[0] = relayTypeRegisterAuth
	copy(stalePkt[1:33], idA.PeerID[:])
	staleTS := time.Now().Add(-3 * time.Minute).Unix()
	binary.BigEndian.PutUint64(stalePkt[relayHeaderRegisterSize:bodyEnd], uint64(staleTS))
	copy(stalePkt[bodyEnd:], computeRelayAuthTag([]byte("replay-guard-secret"), stalePkt[:bodyEnd]))
	tbMust(t, tbDrop1(pc.WriteTo(stalePkt, srv.Addr())))
	deadline := time.Now().Add(time.Second)
	for srv.Stats().AuthFailures == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	st := srv.Stats()
	tbFailIf(t, st.AuthFailures == 0 || st.ActivePeers != 0, "expected stale timestamp replay rejection with 0 active peers, stats=%+v", st)
}
func TestPeerLinkWithTailcatAndRelayQuery(t *testing.T) {
	id, tcAddr, relayURL := tbVal(GenerateIdentity())(t), "tcEXAMPLETAILCATADDRESS", "wss://relay.example.com/relay"
	both := FormatPeerLinkWithOptions(id.PeerID, "192.168.1.10:4433", PeerLinkOptions{Relay: relayURL, TailcatAddr: tcAddr})
	parsed := tbVal(ParsePeerTargetFull(both))(t, "ParsePeerTargetFull(both): %v")
	tbFailIf(t, parsed.Peer == nil || *parsed.Peer != id.PeerID || parsed.Addr != "192.168.1.10:4433" || parsed.Relay != relayURL || parsed.TailcatAddr != tcAddr, "unexpected parsed target: %+v", parsed)
	tcOnly := FormatPeerLinkWithOptions(id.PeerID, "", PeerLinkOptions{TailcatAddr: tcAddr})
	parsedTC := tbVal(ParsePeerTargetFull(tcOnly))(t, "ParsePeerTargetFull(tcOnly): %v")
	tbFailIf(t, parsedTC.Peer == nil || *parsedTC.Peer != id.PeerID || parsedTC.Addr != "" || parsedTC.TailcatAddr != tcAddr, "unexpected parsed tcOnly target: %+v", parsedTC)
	relayCompat := FormatPeerLinkWithRelay(id.PeerID, "10.0.0.2:4433", relayURL)
	tbFailIf(t, !strings.Contains(relayCompat, "relay=") || strings.Contains(relayCompat, "tailcat="), "FormatPeerLinkWithRelay = %q unexpected", relayCompat)
}
