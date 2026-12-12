package mesh

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIdentityPersistenceAndEncoding(t *testing.T) {
	dir := t.TempDir()
	id1, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(create): %v", err)
	}
	if id1.PeerID.IsZero() {
		t.Fatal("expected non-zero PeerID")
	}

	// Verify file permissions are owner-only (0600 on Unix).
	st, err := os.Stat(IdentityPath(dir))
	if err != nil {
		t.Fatalf("stat identity file: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("identity file perms = %o, want 0600", perm)
	}

	// Reload deterministically.
	id2, err := LoadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity(reload): %v", err)
	}
	if id1.PeerID != id2.PeerID {
		t.Fatalf("reloaded PeerID = %s, want %s", id2.PeerID, id1.PeerID)
	}

	// Ensure String() never exposes private seed material.
	if s := id1.String(); !strings.Contains(s, id1.PeerID.String()) {
		t.Fatalf("Identity.String() = %q, want PeerID", s)
	}

	// ParsePeerID round-trip + prefix + case insensitivity.
	parsed, err := ParsePeerID("peer:" + strings.ToUpper(id1.PeerID.String()))
	if err != nil {
		t.Fatalf("ParsePeerID: %v", err)
	}
	if parsed != id1.PeerID {
		t.Fatalf("parsed PeerID = %s, want %s", parsed, id1.PeerID)
	}

	// MarshalText / UnmarshalText round-trip.
	txt, err := id1.PeerID.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	var unmarshaled PeerID
	if err := unmarshaled.UnmarshalText(txt); err != nil {
		t.Fatalf("UnmarshalText: %v", err)
	}
	if unmarshaled != id1.PeerID {
		t.Fatalf("unmarshaled = %s, want %s", unmarshaled, id1.PeerID)
	}

	// Reject malformed and zero peer IDs.
	for _, bad := range []string{"", "not-hex", strings.Repeat("0", 64), "abcd"} {
		if _, err := ParsePeerID(bad); err == nil {
			t.Errorf("ParsePeerID(%q) succeeded, want error", bad)
		}
	}
}

func TestParsePeerTarget(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	pid := id.PeerID

	cases := []struct {
		raw      string
		wantPeer *PeerID
		wantAddr string
		wantErr  bool
	}{
		{raw: FormatPeerLink(pid, "127.0.0.1:4433"), wantPeer: &pid, wantAddr: "127.0.0.1:4433"},
		{raw: FormatPeerLink(pid, ""), wantPeer: &pid, wantAddr: ""},
		{raw: pid.String() + "@10.0.0.5:4433", wantPeer: &pid, wantAddr: "10.0.0.5:4433"},
		{raw: pid.String(), wantPeer: &pid, wantAddr: ""},
		{raw: "127.0.0.1:4433", wantPeer: nil, wantAddr: "127.0.0.1:4433"},
		{raw: "[::1]:4433", wantPeer: nil, wantAddr: "[::1]:4433"},
		{raw: "", wantErr: true},
		{raw: "http://example.com", wantErr: true},
		{raw: "not-a-peer-or-addr", wantErr: true},
		{raw: "mesh://bad-peer@127.0.0.1:4433", wantErr: true},
	}

	for _, tc := range cases {
		gotPeer, gotAddr, err := ParsePeerTarget(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParsePeerTarget(%q) succeeded (%v, %q), want error", tc.raw, gotPeer, gotAddr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParsePeerTarget(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if (gotPeer == nil) != (tc.wantPeer == nil) || (gotPeer != nil && *gotPeer != *tc.wantPeer) {
			t.Errorf("ParsePeerTarget(%q) peer = %v, want %v", tc.raw, gotPeer, tc.wantPeer)
		}
		if gotAddr != tc.wantAddr {
			t.Errorf("ParsePeerTarget(%q) addr = %q, want %q", tc.raw, gotAddr, tc.wantAddr)
		}
	}
}

func TestVerifyPeerCertificateRejectsNonEd25519AndExpired(t *testing.T) {
	now := time.Now().UTC()

	// Non-Ed25519 (ECDSA) self-signed cert must be rejected.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa: %v", err)
	}
	ecTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ecdsa-peer"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	ecDER, err := x509.CreateCertificate(rand.Reader, ecTmpl, ecTmpl, &ecKey.PublicKey, ecKey)
	if err != nil {
		t.Fatalf("create ecdsa cert: %v", err)
	}
	if _, err := verifyPeerCertificates([][]byte{ecDER}, nil, nil, now); !errors.Is(err, ErrInvalidPeerCertificate) {
		t.Fatalf("ecdsa cert err = %v, want ErrInvalidPeerCertificate", err)
	}

	// Expired Ed25519 cert must be rejected.
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	cert, err := newEphemeralCertificateAt(id, now.Add(-60*24*time.Hour))
	if err != nil {
		t.Fatalf("newEphemeralCertificateAt: %v", err)
	}
	if _, err := verifyPeerCertificates(cert.Certificate, nil, nil, now); !errors.Is(err, ErrInvalidPeerCertificate) {
		t.Fatalf("expired cert err = %v, want ErrInvalidPeerCertificate", err)
	}
}

func TestMutualTLSAuthAndRevokedPeerRejection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	serverID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("server identity: %v", err)
	}
	goodClientID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("good client identity: %v", err)
	}
	revokedClientID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("revoked client identity: %v", err)
	}
	wrongPeerID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("wrong peer identity: %v", err)
	}

	manifest := NewClusterManifest(revokedClientID.PeerID)

	server, err := NewNode(NodeConfig{
		Identity:   serverID,
		ListenAddr: "127.0.0.1:0",
		Manifest:   manifest,
	})
	if err != nil {
		t.Fatalf("start server node: %v", err)
	}
	defer func() { _ = server.Close() }()

	// 1. Authorized peer authenticates mutually and succeeds ping.
	goodClient, err := NewNode(NodeConfig{
		Identity:   goodClientID,
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("start good client: %v", err)
	}
	defer func() { _ = goodClient.Close() }()

	gotPeer, err := goodClient.DialAddr(ctx, server.LocalAddr().String(), &serverID.PeerID)
	if err != nil {
		t.Fatalf("good client DialAddr: %v", err)
	}
	if gotPeer != serverID.PeerID {
		t.Fatalf("verified peer = %s, want %s", gotPeer, serverID.PeerID)
	}
	if _, err := goodClient.Ping(ctx, serverID.PeerID); err != nil {
		t.Fatalf("good client Ping: %v", err)
	}

	// 2. Client expecting wrong PeerID fails TLS verification with ErrPeerMismatch.
	mismatchClient, err := NewNode(NodeConfig{
		Identity:    goodClientID,
		ListenAddr:  "127.0.0.1:0",
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("start mismatch client: %v", err)
	}
	defer func() { _ = mismatchClient.Close() }()

	if _, err := mismatchClient.DialAddr(ctx, server.LocalAddr().String(), &wrongPeerID.PeerID); err == nil {
		t.Fatal("expected dial with mismatched ExpectedPeer to fail")
	} else if !errors.Is(err, ErrPeerMismatch) {
		t.Fatalf("mismatched ExpectedPeer err = %v, want ErrPeerMismatch", err)
	}

	// 3. Revoked client is rejected by server's VerifyPeerCertificate hook.
	// Note: In TLS 1.3 / QUIC 1-RTT, client Dial may return before the server's
	// bad_certificate CRYPTO_ERROR alert arrives; the server never admits the
	// revoked peer and any stream/ping immediately fails with CRYPTO_ERROR.
	revokedClient, err := NewNode(NodeConfig{
		Identity:    revokedClientID,
		ListenAddr:  "127.0.0.1:0",
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("start revoked client: %v", err)
	}
	defer func() { _ = revokedClient.Close() }()

	rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
	defer rcancel()
	if _, err := revokedClient.DialAddr(rctx, server.LocalAddr().String(), &serverID.PeerID); err == nil {
		if _, perr := revokedClient.Ping(rctx, serverID.PeerID); perr == nil {
			t.Fatal("expected revoked client to be rejected by server VerifyPeerCertificate")
		}
	}
	for _, cp := range server.ConnectedPeers() {
		if cp == revokedClientID.PeerID {
			t.Fatal("server admitted revoked peer into active connection pool")
		}
	}

	// 4. Client revoking the server via IsRevoked callback rejects handshake.
	clientRevokingServer, err := NewNode(NodeConfig{
		Identity:   goodClientID,
		ListenAddr: "127.0.0.1:0",
		IsRevoked: func(p PeerID) bool {
			return p == serverID.PeerID
		},
	})
	if err != nil {
		t.Fatalf("start clientRevokingServer: %v", err)
	}
	defer func() { _ = clientRevokingServer.Close() }()

	if _, err := clientRevokingServer.DialAddr(ctx, server.LocalAddr().String(), nil); !errors.Is(err, ErrPeerRevoked) {
		t.Fatalf("client revoking server err = %v, want ErrPeerRevoked", err)
	}

	// 5. Dynamic revocation of a previously connected peer immediately blocks new streams.
	manifest.Revoke(goodClientID.PeerID)
	server.DisconnectPeer(goodClientID.PeerID)
	dctx, dcancel := context.WithTimeout(ctx, 2*time.Second)
	defer dcancel()
	if _, err := goodClient.Ping(dctx, serverID.PeerID); err == nil {
		t.Fatal("expected ping from dynamically revoked peer to fail")
	}

	// 6. Verify identity file created in state dir can boot a Node directly.
	stateDir := filepath.Join(t.TempDir(), "node-state")
	stateNode, err := NewNode(NodeConfig{StateDir: stateDir, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode(StateDir): %v", err)
	}
	pid := stateNode.PeerID()
	_ = stateNode.Close()

	stateNode2, err := NewNode(NodeConfig{StateDir: stateDir, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode(StateDir reload): %v", err)
	}
	defer func() { _ = stateNode2.Close() }()
	if stateNode2.PeerID() != pid {
		t.Fatalf("reloaded node PeerID = %s, want %s", stateNode2.PeerID(), pid)
	}
}
