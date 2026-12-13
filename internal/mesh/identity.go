package mesh

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// ALPNProtocol is the QUIC ALPN identifier negotiated by Pebble mesh peers.
	ALPNProtocol = "pebble-mesh/1"

	// DefaultIdentityFile is the deterministic identity file name inside a state directory.
	DefaultIdentityFile = "mesh-identity.json"

	ephemeralCertValidity = 30 * 24 * time.Hour
	ephemeralCertBackdate = 1 * time.Hour
)

var (
	// ErrInvalidPeerID indicates a malformed peer ID string or key length.
	ErrInvalidPeerID = errors.New("invalid mesh peer id")
	// ErrInvalidPeerCertificate indicates a peer presented a non-Ed25519 or invalid X.509 certificate.
	ErrInvalidPeerCertificate = errors.New("invalid mesh peer certificate")
	// ErrPeerMismatch indicates the remote peer's verified Ed25519 key does not match the expected PeerID.
	ErrPeerMismatch = errors.New("mesh peer id mismatch")
	// ErrPeerRevoked indicates the remote peer is revoked by the cluster manifest.
	ErrPeerRevoked = errors.New("mesh peer revoked")
)

// PeerID uniquely identifies a mesh peer by its 32-byte Ed25519 public key.
type PeerID [32]byte

// ZeroPeerID is the zero-value PeerID.
var ZeroPeerID PeerID

// IsZero reports whether the PeerID is all zeroes.
func (p PeerID) IsZero() bool {
	return p == ZeroPeerID
}

// String encodes the PeerID as 64 lowercase hexadecimal characters.
func (p PeerID) String() string {
	return hex.EncodeToString(p[:])
}

// ShortString returns the first 12 hex characters of the PeerID for concise logs.
func (p PeerID) ShortString() string {
	return hex.EncodeToString(p[:6])
}

// Bytes returns a defensive 32-byte copy of the PeerID.
func (p PeerID) Bytes() []byte {
	out := make([]byte, len(p))
	copy(out, p[:])
	return out
}

// PublicKey returns the Ed25519 public key corresponding to this PeerID.
func (p PeerID) PublicKey() ed25519.PublicKey {
	return ed25519.PublicKey(p.Bytes())
}

// MarshalText implements encoding.TextMarshaler.
func (p PeerID) MarshalText() ([]byte, error) {
	return []byte(p.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (p *PeerID) UnmarshalText(text []byte) error {
	parsed, err := ParsePeerID(string(text))
	if err != nil {
		return err
	}
	*p = parsed
	return nil
}

// PeerIDFromPublicKey converts an Ed25519 public key into a PeerID.
func PeerIDFromPublicKey(pub ed25519.PublicKey) (PeerID, error) {
	if len(pub) != ed25519.PublicKeySize {
		return ZeroPeerID, fmt.Errorf("%w: expected %d-byte Ed25519 key, got %d", ErrInvalidPeerID, ed25519.PublicKeySize, len(pub))
	}
	var id PeerID
	copy(id[:], pub)
	if id.IsZero() {
		return ZeroPeerID, fmt.Errorf("%w: zero public key", ErrInvalidPeerID)
	}
	return id, nil
}

// ParsePeerID parses a 64-character hex string (with optional "peer:" prefix) into a PeerID.
func ParsePeerID(raw string) (PeerID, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "peer:")
	s = strings.TrimPrefix(s, "PEER:")
	if len(s) != 64 {
		return ZeroPeerID, fmt.Errorf("%w: expected 64 hex chars, got %d", ErrInvalidPeerID, len(s))
	}
	decoded, err := hex.DecodeString(s)
	if err != nil || len(decoded) != 32 {
		return ZeroPeerID, fmt.Errorf("%w: %v", ErrInvalidPeerID, err)
	}
	var id PeerID
	copy(id[:], decoded)
	if id.IsZero() {
		return ZeroPeerID, fmt.Errorf("%w: zero peer id", ErrInvalidPeerID)
	}
	return id, nil
}

type ParsedPeerTarget struct {
	Peer        *PeerID
	Addr        string
	Relay       string
	TailcatAddr string
}

type PeerLinkOptions struct {
	Relay       string
	TailcatAddr string
}

func FormatPeerLink(peer PeerID, addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "mesh://" + peer.String()
	}
	return "mesh://" + peer.String() + "@" + addr
}

func FormatPeerLinkWithRelay(peer PeerID, addr, relay string) string {
	return FormatPeerLinkWithOptions(peer, addr, PeerLinkOptions{Relay: relay})
}

func FormatPeerLinkWithOptions(peer PeerID, addr string, opts PeerLinkOptions) string {
	base := FormatPeerLink(peer, addr)
	var params []string
	if r := strings.TrimSpace(opts.Relay); r != "" {
		params = append(params, "relay="+url.QueryEscape(r))
	}
	if tc := strings.TrimSpace(opts.TailcatAddr); tc != "" {
		params = append(params, "tailcat="+url.QueryEscape(tc))
	}
	if len(params) == 0 {
		return base
	}
	return base + "?" + strings.Join(params, "&")
}

func ParsePeerTarget(raw string) (peer *PeerID, addr string, err error) {
	parsed, err := ParsePeerTargetFull(raw)
	if err != nil {
		return nil, "", err
	}
	return parsed.Peer, parsed.Addr, nil
}

func ParsePeerTargetFull(raw string) (ParsedPeerTarget, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ParsedPeerTarget{}, errors.New("empty mesh target")
	}

	if strings.Contains(s, "://") {
		u, uerr := url.Parse(s)
		if uerr != nil || !strings.EqualFold(u.Scheme, "mesh") {
			return ParsedPeerTarget{}, fmt.Errorf("invalid mesh link %q", raw)
		}
		q := u.Query()
		relay := strings.TrimSpace(q.Get("relay"))
		tailcatAddr := strings.TrimSpace(q.Get("tailcat"))
		if u.User != nil {
			id, perr := ParsePeerID(u.User.Username())
			if perr != nil {
				return ParsedPeerTarget{}, fmt.Errorf("invalid peer id in mesh link: %w", perr)
			}
			host := strings.TrimSpace(u.Host)
			if host == "" {
				return ParsedPeerTarget{Peer: &id, Relay: relay, TailcatAddr: tailcatAddr}, nil
			}
			if _, _, herr := net.SplitHostPort(host); herr != nil {
				return ParsedPeerTarget{}, fmt.Errorf("invalid mesh address %q: %w", host, herr)
			}
			return ParsedPeerTarget{Peer: &id, Addr: host, Relay: relay, TailcatAddr: tailcatAddr}, nil
		}
		host := strings.TrimSpace(u.Host)
		if host == "" {
			host = strings.Trim(strings.TrimSpace(u.Path), "/")
		}
		if id, perr := ParsePeerID(host); perr == nil {
			return ParsedPeerTarget{Peer: &id, Relay: relay, TailcatAddr: tailcatAddr}, nil
		}
		if _, _, herr := net.SplitHostPort(host); herr != nil {
			return ParsedPeerTarget{}, fmt.Errorf("invalid mesh link target %q", raw)
		}
		return ParsedPeerTarget{Addr: host, Relay: relay, TailcatAddr: tailcatAddr}, nil
	}

	if at := strings.IndexByte(s, '@'); at >= 0 {
		left := strings.TrimSpace(s[:at])
		right := strings.TrimSpace(s[at+1:])
		id, perr := ParsePeerID(left)
		if perr != nil {
			return ParsedPeerTarget{}, fmt.Errorf("invalid peer id %q: %w", left, perr)
		}
		if right == "" {
			return ParsedPeerTarget{Peer: &id}, nil
		}
		if _, _, herr := net.SplitHostPort(right); herr != nil {
			return ParsedPeerTarget{}, fmt.Errorf("invalid peer address %q: %w", right, herr)
		}
		return ParsedPeerTarget{Peer: &id, Addr: right}, nil
	}

	if id, perr := ParsePeerID(s); perr == nil {
		return ParsedPeerTarget{Peer: &id}, nil
	}
	if _, _, herr := net.SplitHostPort(s); herr == nil {
		return ParsedPeerTarget{Addr: s}, nil
	}
	return ParsedPeerTarget{}, fmt.Errorf("invalid mesh peer target %q (expected peerID, host:port, peerID@host:port, or mesh://...)", raw)
}

type Identity struct {
	PrivateKey   ed25519.PrivateKey
	PublicKey    ed25519.PublicKey
	PeerID       PeerID
	PQPrivateKey *mldsa.PrivateKey
	PQPublicKey  *mldsa.PublicKey
}

// String returns only the public PeerID representation and never leaks key material.
func (id *Identity) String() string {
	if id == nil {
		return "peer:<nil>"
	}
	return "peer:" + id.PeerID.String()
}

func GenerateIdentity() (*Identity, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Ed25519 identity: %w", err)
	}
	pid, err := PeerIDFromPublicKey(pub)
	if err != nil {
		return nil, err
	}
	pqPriv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, fmt.Errorf("generate ML-DSA-65 identity: %w", err)
	}
	return &Identity{
		PrivateKey:   priv,
		PublicKey:    pub,
		PeerID:       pid,
		PQPrivateKey: pqPriv,
		PQPublicKey:  pqPriv.PublicKey(),
	}, nil
}

// IdentityFromSeed derives an Identity deterministically from a 32-byte Ed25519 seed.
func IdentityFromSeed(seed []byte) (*Identity, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid Ed25519 seed length: got %d, want %d", len(seed), ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return IdentityFromPrivateKey(priv)
}

// IdentityFromPrivateKey constructs an Identity from an Ed25519 private key.
func IdentityFromPrivateKey(priv ed25519.PrivateKey) (*Identity, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid Ed25519 private key length: got %d, want %d", len(priv), ed25519.PrivateKeySize)
	}
	privCopy := make(ed25519.PrivateKey, len(priv))
	copy(privCopy, priv)
	pub := privCopy.Public().(ed25519.PublicKey)
	pid, err := PeerIDFromPublicKey(pub)
	if err != nil {
		return nil, err
	}
	pqPriv, err := derivePQKeyFromEdSeed(privCopy.Seed())
	if err != nil {
		return nil, err
	}
	return &Identity{
		PrivateKey:   privCopy,
		PublicKey:    pub,
		PeerID:       pid,
		PQPrivateKey: pqPriv,
		PQPublicKey:  pqPriv.PublicKey(),
	}, nil
}

type persistedIdentity struct {
	Version   int    `json:"version"`
	PeerID    string `json:"peerId"`
	SeedB64   string `json:"seed"`
	PQAlg     string `json:"pqAlg,omitempty"`
	PQSeedB64 string `json:"pqSeed,omitempty"`
	PQPubHash string `json:"pqPubHash,omitempty"`
}

// IdentityPath returns the canonical identity file path inside stateDir.
func IdentityPath(stateDir string) string {
	return filepath.Join(stateDir, DefaultIdentityFile)
}

func LoadIdentity(path string) (*Identity, error) {
	id, _, err := loadIdentityWithUpgrade(path)
	return id, err
}

func loadIdentityWithUpgrade(path string) (*Identity, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	var doc persistedIdentity
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false, fmt.Errorf("decode mesh identity %s: %w", path, err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(doc.SeedB64))
	if err != nil {
		return nil, false, fmt.Errorf("decode mesh identity seed: %w", err)
	}
	id, err := IdentityFromSeed(seed)
	if err != nil {
		return nil, false, fmt.Errorf("invalid mesh identity %s: %w", path, err)
	}
	if doc.PeerID != "" {
		declared, err := ParsePeerID(doc.PeerID)
		if err != nil || declared != id.PeerID {
			return nil, false, fmt.Errorf("mesh identity peer id mismatch in %s", path)
		}
	}
	rawPQSeed := strings.TrimSpace(doc.PQSeedB64)
	if rawPQSeed == "" {
		return id, true, nil
	}
	if doc.PQAlg != "" && doc.PQAlg != PQSignatureAlgorithm {
		return nil, false, fmt.Errorf("unsupported pqAlg %q in %s", doc.PQAlg, path)
	}
	pqSeed, err := base64.StdEncoding.DecodeString(rawPQSeed)
	if err != nil {
		return nil, false, fmt.Errorf("decode mesh pq seed in %s: %w", path, err)
	}
	pqPriv, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), pqSeed)
	if err != nil {
		return nil, false, fmt.Errorf("invalid mesh pq seed in %s: %w", path, err)
	}
	pqPub := pqPriv.PublicKey()
	if doc.PQPubHash != "" && pqPublicKeyFingerprint(pqPub) != strings.TrimSpace(doc.PQPubHash) {
		return nil, false, fmt.Errorf("mesh identity pq public key hash mismatch in %s", path)
	}
	id.PQPrivateKey = pqPriv
	id.PQPublicKey = pqPub
	return id, doc.Version < 2, nil
}

// SaveIdentity atomically persists an Identity to path with owner-only permissions (0600).
func SaveIdentity(path string, id *Identity) error {
	if id == nil || len(id.PrivateKey) != ed25519.PrivateKeySize {
		return errors.New("cannot save nil or invalid mesh identity")
	}
	pqPriv := id.PQPrivateKey
	pqPub := id.PQPublicKey
	if pqPriv == nil {
		var derr error
		pqPriv, derr = derivePQKeyFromEdSeed(id.PrivateKey.Seed())
		if derr != nil {
			return derr
		}
		pqPub = pqPriv.PublicKey()
	} else if pqPub == nil {
		pqPub = pqPriv.PublicKey()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create mesh identity directory: %w", err)
	}
	doc := persistedIdentity{
		Version:   2,
		PeerID:    id.PeerID.String(),
		SeedB64:   base64.StdEncoding.EncodeToString(id.PrivateKey.Seed()),
		PQAlg:     PQSignatureAlgorithm,
		PQSeedB64: base64.StdEncoding.EncodeToString(pqPriv.Bytes()),
		PQPubHash: pqPublicKeyFingerprint(pqPub),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode mesh identity: %w", err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), ".mesh-identity-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp identity file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp identity file: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("write temp identity file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp identity file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp identity file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename identity file: %w", err)
	}
	return nil
}

// LoadOrCreateIdentity loads the deterministic Ed25519 identity from stateDir,
// creating and persisting a new identity if none exists yet.
func LoadOrCreateIdentity(stateDir string) (*Identity, error) {
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		return nil, errors.New("state directory is required")
	}
	path := IdentityPath(dir)
	id, needsUpgrade, err := loadIdentityWithUpgrade(path)
	if err == nil {
		if needsUpgrade {
			if uerr := SaveIdentity(path, id); uerr != nil {
				return nil, uerr
			}
		}
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	id, err = GenerateIdentity()
	if err != nil {
		return nil, err
	}
	if err := SaveIdentity(path, id); err != nil {
		return nil, err
	}
	return id, nil
}

// ClusterManifest maintains a thread-safe revocation set for mesh peers and
// provides the IsRevoked callback hook consumed by TLS verification and Node.
type ClusterManifest struct {
	mu      sync.RWMutex
	revoked map[PeerID]time.Time
}

// NewClusterManifest creates an empty ClusterManifest.
func NewClusterManifest(revoked ...PeerID) *ClusterManifest {
	m := &ClusterManifest{
		revoked: make(map[PeerID]time.Time, len(revoked)),
	}
	now := time.Now().UTC()
	for _, p := range revoked {
		if !p.IsZero() {
			m.revoked[p] = now
		}
	}
	return m
}

// Revoke marks peer as revoked so future handshakes and streams are rejected.
func (m *ClusterManifest) Revoke(peer PeerID) {
	if m == nil || peer.IsZero() {
		return
	}
	m.mu.Lock()
	m.revoked[peer] = time.Now().UTC()
	m.mu.Unlock()
}

// Unrevoke removes peer from the revocation set.
func (m *ClusterManifest) Unrevoke(peer PeerID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.revoked, peer)
	m.mu.Unlock()
}

// IsRevoked reports whether peer has been revoked in the manifest.
func (m *ClusterManifest) IsRevoked(peer PeerID) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	_, ok := m.revoked[peer]
	m.mu.RUnlock()
	return ok
}

// TLSOptions configures mutual Ed25519 TLS 1.3 authentication.
type TLSOptions struct {
	Identity     *Identity
	ExpectedPeer *PeerID
	IsRevoked    func(PeerID) bool
	ALPN         []string
	Now          func() time.Time
}

// NewEphemeralCertificate mints an ephemeral self-signed X.509 certificate
// cryptographically binding the Identity's Ed25519 public/private keypair.
func NewEphemeralCertificate(id *Identity) (tls.Certificate, error) {
	return newEphemeralCertificateAt(id, time.Now().UTC())
}

func newEphemeralCertificateAt(id *Identity, now time.Time) (tls.Certificate, error) {
	if id == nil || len(id.PrivateKey) != ed25519.PrivateKeySize || len(id.PublicKey) != ed25519.PublicKeySize {
		return tls.Certificate{}, errors.New("invalid mesh identity for TLS certificate")
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generate certificate serial: %w", err)
	}
	if serial.Sign() <= 0 {
		serial = big.NewInt(1)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName: id.PeerID.String(),
		},
		DNSNames:              []string{id.PeerID.String() + ".pebble.mesh"},
		NotBefore:             now.Add(-ephemeralCertBackdate),
		NotAfter:              now.Add(ephemeralCertValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, id.PublicKey, id.PrivateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create ephemeral Ed25519 certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse ephemeral certificate: %w", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  id.PrivateKey,
		Leaf:        leaf,
	}, nil
}

// ServerTLSConfig builds a TLS 1.3 server configuration requiring mutual Ed25519 peer authentication.
func ServerTLSConfig(opts TLSOptions) (*tls.Config, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	initialCert, err := newEphemeralCertificateAt(opts.Identity, nowFn().UTC())
	if err != nil {
		return nil, err
	}
	alpn := opts.ALPN
	if len(alpn) == 0 {
		alpn = []string{ALPNProtocol}
	}
	expected := copyPeerPtr(opts.ExpectedPeer)
	isRevoked := opts.IsRevoked
	id := opts.Identity

	var certMu sync.Mutex
	cachedCert := initialCert

	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		MaxVersion:       tls.VersionTLS13,
		CurvePreferences: append([]tls.CurveID(nil), PostQuantumCurvePreferences...),
		GetCertificate: func(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
			now := nowFn().UTC()
			certMu.Lock()
			defer certMu.Unlock()
			if cachedCert.Leaf == nil || now.After(cachedCert.Leaf.NotAfter.Add(-24*time.Hour)) {
				fresh, ferr := newEphemeralCertificateAt(id, now)
				if ferr != nil {
					return nil, ferr
				}
				cachedCert = fresh
			}
			cp := cachedCert
			return &cp, nil
		},
		NextProtos: append([]string(nil), alpn...),
		ClientAuth: tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := verifyPeerCertificates(rawCerts, expected, isRevoked, nowFn().UTC())
			return err
		},
	}, nil
}

// ClientTLSConfig builds a TLS 1.3 client configuration performing mutual Ed25519 peer authentication.
func ClientTLSConfig(opts TLSOptions) (*tls.Config, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cert, err := newEphemeralCertificateAt(opts.Identity, nowFn().UTC())
	if err != nil {
		return nil, err
	}
	alpn := opts.ALPN
	if len(alpn) == 0 {
		alpn = []string{ALPNProtocol}
	}
	expected := copyPeerPtr(opts.ExpectedPeer)
	isRevoked := opts.IsRevoked
	serverName := "pebble.mesh"
	if expected != nil && !expected.IsZero() {
		serverName = expected.String() + ".pebble.mesh"
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		MaxVersion:       tls.VersionTLS13,
		CurvePreferences: append([]tls.CurveID(nil), PostQuantumCurvePreferences...),
		Certificates:     []tls.Certificate{cert},
		NextProtos:   append([]string(nil), alpn...),
		ServerName:   serverName,
		// CA verification is intentionally bypassed because mesh peers authenticate directly
		// via self-signed Ed25519 keys enforced in VerifyPeerCertificate below.
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := verifyPeerCertificates(rawCerts, expected, isRevoked, nowFn().UTC())
			return err
		},
	}, nil
}

func verifyPeerCertificates(rawCerts [][]byte, expected *PeerID, isRevoked func(PeerID) bool, now time.Time) (PeerID, error) {
	if len(rawCerts) != 1 {
		return ZeroPeerID, fmt.Errorf("%w: expected exactly 1 peer certificate, got %d", ErrInvalidPeerCertificate, len(rawCerts))
	}
	cert, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return ZeroPeerID, fmt.Errorf("%w: parse certificate: %v", ErrInvalidPeerCertificate, err)
	}
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return ZeroPeerID, fmt.Errorf("%w: certificate expired or not yet valid", ErrInvalidPeerCertificate)
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return ZeroPeerID, fmt.Errorf("%w: peer key is not Ed25519", ErrInvalidPeerCertificate)
	}
	if err := cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature); err != nil {
		return ZeroPeerID, fmt.Errorf("%w: invalid self-signature: %v", ErrInvalidPeerCertificate, err)
	}
	peerID, err := PeerIDFromPublicKey(pub)
	if err != nil {
		return ZeroPeerID, fmt.Errorf("%w: %v", ErrInvalidPeerCertificate, err)
	}
	if expected != nil && !expected.IsZero() && peerID != *expected {
		return ZeroPeerID, fmt.Errorf("%w: got %s, expected %s", ErrPeerMismatch, peerID.ShortString(), expected.ShortString())
	}
	if isRevoked != nil && isRevoked(peerID) {
		return ZeroPeerID, fmt.Errorf("%w: %s", ErrPeerRevoked, peerID.ShortString())
	}
	return peerID, nil
}

// PeerIDFromTLSState extracts the verified Ed25519 PeerID from an established TLS connection state.
func PeerIDFromTLSState(state tls.ConnectionState) (PeerID, error) {
	if len(state.PeerCertificates) == 0 {
		return ZeroPeerID, fmt.Errorf("%w: no peer certificate presented", ErrInvalidPeerCertificate)
	}
	pub, ok := state.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return ZeroPeerID, fmt.Errorf("%w: peer key is not Ed25519", ErrInvalidPeerCertificate)
	}
	return PeerIDFromPublicKey(pub)
}

func copyPeerPtr(p *PeerID) *PeerID {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}
