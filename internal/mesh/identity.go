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
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const ALPNProtocol, DefaultIdentityFile, ephemeralCertValidity, ephemeralCertBackdate = "pebble-mesh/1", "mesh-identity.json", 30 * 24 * time.Hour, 1 * time.Hour

var ErrInvalidPeerID, ErrInvalidPeerCertificate, ErrPeerMismatch, ErrPeerRevoked, ErrPeerUntrusted = errors.New("invalid mesh peer id"), errors.New("invalid mesh peer certificate"), errors.New("mesh peer id mismatch"), errors.New("mesh peer revoked"), errors.New("mesh peer not trusted")

type PeerID [32]byte

var ZeroPeerID PeerID

func (p PeerID) IsZero() bool        { return p == ZeroPeerID }
func (p PeerID) String() string      { return hex.EncodeToString(p[:]) }
func (p PeerID) ShortString() string { return hex.EncodeToString(p[:6]) }
func (p PeerID) Bytes() []byte {
	out := make([]byte, len(p))
	copy(out, p[:])
	return out
}
func (p PeerID) PublicKey() ed25519.PublicKey { return ed25519.PublicKey(p.Bytes()) }
func (p PeerID) MarshalText() ([]byte, error) { return []byte(p.String()), nil }
func (p *PeerID) UnmarshalText(text []byte) error {
	parsed, err := ParsePeerID(string(text))
	if err != nil {
		return err
	}
	*p = parsed
	return nil
}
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
func ParsePeerID(raw string) (PeerID, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "peer:")
	if s = strings.TrimPrefix(s, "PEER:"); len(s) != 64 {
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
	Peer                     *PeerID
	Addr, Relay, TailcatAddr string
	ExtraAddrs               []string
}

func (p ParsedPeerTarget) AllAddrs() []string {
	total := len(p.ExtraAddrs)
	if strings.TrimSpace(p.Addr) != "" {
		total++
	}
	if total == 0 {
		return nil
	}
	out := make([]string, 0, total)
	seen := make(map[string]struct{}, total)
	add := func(raw string) {
		a := strings.TrimSpace(raw)
		if a == "" {
			return
		}
		if _, ok := seen[a]; ok {
			return
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	add(p.Addr)
	for _, ea := range p.ExtraAddrs {
		add(ea)
	}
	return out
}

type PeerLinkOptions struct {
	Relay, TailcatAddr string
	ExtraAddrs         []string
}

// escapeIPv6ZoneInAddr encodes raw IPv6 zone delimiters inside bracketed host
// literals using RFC 6874 (%25) so net/url.Parse accepts the resulting mesh:// URL.
func escapeIPv6ZoneInAddr(addr string) string {
	openIdx := strings.IndexByte(addr, '[')
	closeIdx := strings.IndexByte(addr, ']')
	if openIdx < 0 || closeIdx <= openIdx {
		return addr
	}
	inside := addr[openIdx+1 : closeIdx]
	pct := strings.IndexByte(inside, '%')
	if pct < 0 {
		return addr
	}
	if strings.HasPrefix(inside[pct:], "%25") {
		return addr
	}
	return addr[:openIdx+1] + inside[:pct] + "%25" + inside[pct+1:] + addr[closeIdx:]
}

// escapeIPv6ZoneInMeshURL sanitizes legacy mesh:// URLs containing unescaped
// IPv6 link-local zone IDs (e.g. [fe80::1%en0]:43237) before url.Parse.
func escapeIPv6ZoneInMeshURL(raw string) string {
	schemeSep := strings.Index(raw, "://")
	if schemeSep < 0 {
		return raw
	}
	authStart := schemeSep + 3
	authEnd := len(raw)
	if idx := strings.IndexAny(raw[authStart:], "/?#"); idx >= 0 {
		authEnd = authStart + idx
	}
	authority := raw[authStart:authEnd]
	escaped := escapeIPv6ZoneInAddr(authority)
	if escaped == authority {
		return raw
	}
	return raw[:authStart] + escaped + raw[authEnd:]
}

// isLinkLocalMeshAddr reports whether addr (host:port) points to a link-local IP
// (including IPv6 fe80::/10 with or without a zone ID).
func isLinkLocalMeshAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if idx := strings.Index(host, "%25"); idx >= 0 {
		host = host[:idx] + "%" + host[idx+3:]
	}
	ip, perr := netip.ParseAddr(host)
	if perr != nil {
		return false
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
}

func FormatPeerLink(peer PeerID, addr string) string {
	if addr = strings.TrimSpace(addr); addr == "" {
		return "mesh://" + peer.String()
	}
	return "mesh://" + peer.String() + "@" + escapeIPv6ZoneInAddr(addr)
}
func FormatPeerLinkWithRelay(peer PeerID, addr, relay string) string {
	return FormatPeerLinkWithOptions(peer, addr, PeerLinkOptions{Relay: relay})
}
func FormatPeerLinkWithOptions(peer PeerID, addr string, opts PeerLinkOptions) string {
	primary := strings.TrimSpace(addr)
	if primary != "" && isLinkLocalMeshAddr(primary) && len(opts.ExtraAddrs) > 0 {
		for _, raw := range opts.ExtraAddrs {
			ea := strings.TrimSpace(raw)
			if ea == "" {
				continue
			}
			if _, _, err := net.SplitHostPort(ea); err != nil {
				continue
			}
			if !isLinkLocalMeshAddr(ea) {
				primary = ea
				break
			}
		}
	}
	base := FormatPeerLink(peer, primary)
	var params []string
	if len(opts.ExtraAddrs) > 0 {
		seen := make(map[string]struct{}, len(opts.ExtraAddrs)+1)
		if primary != "" {
			seen[primary] = struct{}{}
		}
		for _, raw := range opts.ExtraAddrs {
			ea := strings.TrimSpace(raw)
			if ea == "" {
				continue
			}
			if _, _, err := net.SplitHostPort(ea); err != nil {
				continue
			}
			if isLinkLocalMeshAddr(ea) {
				continue
			}
			if _, ok := seen[ea]; ok {
				continue
			}
			seen[ea] = struct{}{}
			params = append(params, "addr="+url.QueryEscape(ea))
		}
	}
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
		u, uerr := url.Parse(escapeIPv6ZoneInMeshURL(s))
		if uerr != nil || !strings.EqualFold(u.Scheme, "mesh") {
			return ParsedPeerTarget{}, fmt.Errorf("invalid mesh link %q", raw)
		}
		q := u.Query()
		relay, tailcatAddr := strings.TrimSpace(q.Get("relay")), strings.TrimSpace(q.Get("tailcat"))
		var extraAddrs []string
		rawExtras := append([]string(nil), q["addr"]...)
		rawExtras = append(rawExtras, q["a"]...)
		if len(rawExtras) > 0 {
			seenExtra := make(map[string]struct{}, len(rawExtras))
			for _, rawItem := range rawExtras {
				for _, part := range strings.Split(rawItem, ",") {
					ea := strings.TrimSpace(part)
					if ea == "" {
						continue
					}
					if _, _, herr := net.SplitHostPort(ea); herr != nil {
						continue
					}
					if _, ok := seenExtra[ea]; ok {
						continue
					}
					seenExtra[ea] = struct{}{}
					extraAddrs = append(extraAddrs, ea)
				}
			}
		}
		filterExtras := func(primary string) []string {
			if primary == "" || len(extraAddrs) == 0 {
				return extraAddrs
			}
			out := make([]string, 0, len(extraAddrs))
			for _, ea := range extraAddrs {
				if ea != primary {
					out = append(out, ea)
				}
			}
			return out
		}
		if u.User != nil {
			id, perr := ParsePeerID(u.User.Username())
			if perr != nil {
				return ParsedPeerTarget{}, fmt.Errorf("invalid peer id in mesh link: %w", perr)
			}
			host := strings.TrimSpace(u.Host)
			if host == "" {
				return ParsedPeerTarget{Peer: &id, Relay: relay, TailcatAddr: tailcatAddr, ExtraAddrs: extraAddrs}, nil
			}
			if _, _, herr := net.SplitHostPort(host); herr != nil {
				return ParsedPeerTarget{}, fmt.Errorf("invalid mesh address %q: %w", host, herr)
			}
			return ParsedPeerTarget{Peer: &id, Addr: host, Relay: relay, TailcatAddr: tailcatAddr, ExtraAddrs: filterExtras(host)}, nil
		}
		host := strings.TrimSpace(u.Host)
		zzSet(host == "", &host, strings.Trim(strings.TrimSpace(u.Path), "/"))
		if id, perr := ParsePeerID(host); perr == nil {
			return ParsedPeerTarget{Peer: &id, Relay: relay, TailcatAddr: tailcatAddr, ExtraAddrs: extraAddrs}, nil
		}
		if _, _, herr := net.SplitHostPort(host); herr != nil {
			return ParsedPeerTarget{}, fmt.Errorf("invalid mesh link target %q", raw)
		}
		return ParsedPeerTarget{Addr: host, Relay: relay, TailcatAddr: tailcatAddr, ExtraAddrs: filterExtras(host)}, nil
	}
	if at := strings.IndexByte(s, '@'); at >= 0 {
		left, right := strings.TrimSpace(s[:at]), strings.TrimSpace(s[at+1:])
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
	PrivateKey       ed25519.PrivateKey
	PublicKey        ed25519.PublicKey
	PeerID           PeerID
	PQPrivateKey     *mldsa.PrivateKey
	PQPublicKey      *mldsa.PublicKey
	certMu           sync.Mutex
	cachedCert       tls.Certificate
	sessionCacheOnce sync.Once
	sessionCache     tls.ClientSessionCache
}

func (id *Identity) ephemeralCertificate(now time.Time) (tls.Certificate, error) {
	if id == nil {
		return tls.Certificate{}, errors.New("invalid mesh identity for TLS certificate")
	}
	id.certMu.Lock()
	defer id.certMu.Unlock()
	if id.cachedCert.Leaf == nil || now.Before(id.cachedCert.Leaf.NotBefore) || now.After(id.cachedCert.Leaf.NotAfter.Add(-24*time.Hour)) {
		fresh, err := newEphemeralCertificateAt(id, now)
		if err != nil {
			return tls.Certificate{}, err
		}
		id.cachedCert = fresh
	}
	return id.cachedCert, nil
}
// singleUseSessionCache wraps an LRU map of TLS 1.3 session tickets so each
// ticket is popped on Get. This follows RFC 8446 single-use ticket semantics
// and prevents quic-go's QUICResumeSession handler from concurrently mutating
// SessionState.EarlyData on a shared pointer during parallel multi-path dials.
type singleUseSessionCache struct {
	mu      sync.Mutex
	maxKeys int
	order   []string
	tickets map[string][]*tls.ClientSessionState
}

func newSingleUseSessionCache(maxKeys int) *singleUseSessionCache {
	if maxKeys <= 0 {
		maxKeys = 64
	}
	return &singleUseSessionCache{
		maxKeys: maxKeys,
		tickets: make(map[string][]*tls.ClientSessionState, maxKeys),
	}
}

func (c *singleUseSessionCache) Get(sessionKey string) (*tls.ClientSessionState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.tickets[sessionKey]
	if len(list) == 0 {
		return nil, false
	}
	cs := list[len(list)-1]
	list = list[:len(list)-1]
	if len(list) == 0 {
		delete(c.tickets, sessionKey)
	} else {
		c.tickets[sessionKey] = list
	}
	return cs, cs != nil
}

func (c *singleUseSessionCache) Put(sessionKey string, cs *tls.ClientSessionState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cs == nil {
		delete(c.tickets, sessionKey)
		return
	}
	list := c.tickets[sessionKey]
	if len(list) == 0 {
		// Evict oldest key if over capacity.
		if len(c.tickets) >= c.maxKeys && len(c.order) > 0 {
			for len(c.order) > 0 && len(c.tickets) >= c.maxKeys {
				oldest := c.order[0]
				c.order = c.order[1:]
				delete(c.tickets, oldest)
			}
		}
		c.order = append(c.order, sessionKey)
	}
	// Keep at most 4 tickets per peer to bound memory while supporting rapid reconnects.
	const maxTicketsPerPeer = 4
	if len(list) >= maxTicketsPerPeer {
		list = list[1:]
	}
	c.tickets[sessionKey] = append(list, cs)
}

func (id *Identity) clientSessionCache() tls.ClientSessionCache {
	if id == nil {
		return newSingleUseSessionCache(64)
	}
	id.sessionCacheOnce.Do(func() {
		id.sessionCache = newSingleUseSessionCache(64)
	})
	return id.sessionCache
}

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
	return &Identity{PrivateKey: priv, PublicKey: pub, PeerID: pid, PQPrivateKey: pqPriv, PQPublicKey: pqPriv.PublicKey()}, nil
}
func IdentityFromSeed(seed []byte) (*Identity, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid Ed25519 seed length: got %d, want %d", len(seed), ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return IdentityFromPrivateKey(priv)
}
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
	return &Identity{PrivateKey: privCopy, PublicKey: pub, PeerID: pid, PQPrivateKey: pqPriv, PQPublicKey: pqPriv.PublicKey()}, nil
}

type persistedIdentity struct {
	Version   int    `json:"version"`
	PeerID    string `json:"peerId"`
	SeedB64   string `json:"seed"`
	PQAlg     string `json:"pqAlg,omitempty"`
	PQSeedB64 string `json:"pqSeed,omitempty"`
	PQPubHash string `json:"pqPubHash,omitempty"`
}

func IdentityPath(stateDir string) string { return filepath.Join(stateDir, DefaultIdentityFile) }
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
		if declared, err := ParsePeerID(doc.PeerID); err != nil || declared != id.PeerID {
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
	id.PQPrivateKey, id.PQPublicKey = pqPriv, pqPub
	return id, doc.Version < 2, nil
}
func SaveIdentity(path string, id *Identity) error {
	if id == nil || len(id.PrivateKey) != ed25519.PrivateKeySize {
		return errors.New("cannot save nil or invalid mesh identity")
	}
	pqPriv, pqPub := id.PQPrivateKey, id.PQPublicKey
	if pqPriv == nil {
		var derr error
		if pqPriv, derr = derivePQKeyFromEdSeed(id.PrivateKey.Seed()); derr != nil {
			return derr
		}
		pqPub = pqPriv.PublicKey()
	} else if pqPub == nil {
		pqPub = pqPriv.PublicKey()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create mesh identity directory: %w", err)
	}
	doc := persistedIdentity{Version: 2, PeerID: id.PeerID.String(), SeedB64: base64.StdEncoding.EncodeToString(id.PrivateKey.Seed()), PQAlg: PQSignatureAlgorithm, PQSeedB64: base64.StdEncoding.EncodeToString(pqPriv.Bytes()), PQPubHash: pqPublicKeyFingerprint(pqPub)}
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
	if id, err = GenerateIdentity(); err != nil {
		return nil, err
	}
	if err := SaveIdentity(path, id); err != nil {
		return nil, err
	}
	return id, nil
}

type ClusterManifest struct {
	revokedSnap atomic.Pointer[map[PeerID]struct{}]
	mu          sync.Mutex
	revoked     map[PeerID]time.Time
	nextSubID   uint64
	onRevoke    map[uint64]func(PeerID)
}

func (m *ClusterManifest) publishSnapshotLocked() {
	snap := make(map[PeerID]struct{}, len(m.revoked))
	for p := range m.revoked {
		snap[p] = struct{}{}
	}
	m.revokedSnap.Store(&snap)
}

func NewClusterManifest(revoked ...PeerID) *ClusterManifest {
	m, now := &ClusterManifest{revoked: make(map[PeerID]time.Time, len(revoked))}, time.Now().UTC()
	for _, p := range revoked {
		if !p.IsZero() {
			m.revoked[p] = now
		}
	}
	m.publishSnapshotLocked()
	return m
}
func (m *ClusterManifest) OnRevoke(fn func(PeerID)) func() {
	if m == nil || fn == nil {
		return func() {}
	}
	m.mu.Lock()
	if m.onRevoke == nil {
		m.onRevoke = make(map[uint64]func(PeerID))
	}
	m.nextSubID++
	id := m.nextSubID
	m.onRevoke[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.onRevoke, id)
		m.mu.Unlock()
	}
}
func (m *ClusterManifest) Revoke(peer PeerID) {
	if m == nil || peer.IsZero() {
		return
	}
	m.mu.Lock()
	if m.revoked == nil {
		m.revoked = make(map[PeerID]time.Time)
	}
	m.revoked[peer] = time.Now().UTC()
	m.publishSnapshotLocked()
	var cbs []func(PeerID)
	if len(m.onRevoke) > 0 {
		cbs = make([]func(PeerID), 0, len(m.onRevoke))
		for _, cb := range m.onRevoke {
			cbs = append(cbs, cb)
		}
	}
	m.mu.Unlock()
	for _, cb := range cbs {
		cb(peer)
	}
}
func (m *ClusterManifest) Unrevoke(peer PeerID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if _, exists := m.revoked[peer]; exists {
		delete(m.revoked, peer)
		m.publishSnapshotLocked()
	}
	m.mu.Unlock()
}
func (m *ClusterManifest) IsRevoked(peer PeerID) bool {
	if m == nil {
		return false
	}
	snap := m.revokedSnap.Load()
	if snap == nil {
		return false
	}
	_, ok := (*snap)[peer]
	return ok
}
func (m *ClusterManifest) RevokedPeers() []PeerID {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	out := make([]PeerID, 0, len(m.revoked))
	for p := range m.revoked {
		out = append(out, p)
	}
	m.mu.Unlock()
	return out
}
func (m *ClusterManifest) Clear() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if len(m.revoked) > 0 {
		clear(m.revoked)
		m.publishSnapshotLocked()
	}
	m.mu.Unlock()
}

type TLSOptions struct {
	Identity           *Identity
	ExpectedPeer       *PeerID
	IsRevoked          func(PeerID) bool
	IsTrustedPeer      func(PeerID) bool
	ALPN               []string
	Now                func() time.Time
	ClientSessionCache tls.ClientSessionCache
}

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
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: id.PeerID.String()}, DNSNames: []string{id.PeerID.String() + ".pebble.mesh"}, NotBefore: now.Add(-ephemeralCertBackdate), NotAfter: now.Add(ephemeralCertValidity), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, id.PublicKey, id.PrivateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("create ephemeral Ed25519 certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse ephemeral certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: id.PrivateKey, Leaf: leaf}, nil
}
func ServerTLSConfig(opts TLSOptions) (*tls.Config, error) {
	nowFn := opts.Now
	zzSet(nowFn == nil, &nowFn, time.Now)
	initialCert, err := newEphemeralCertificateAt(opts.Identity, nowFn().UTC())
	if err != nil {
		return nil, err
	}
	alpn := opts.ALPN
	zzSet(len(alpn) == 0, &alpn, []string{ALPNProtocol})
	expected, isRevoked, isTrusted, id := copyPeerPtr(opts.ExpectedPeer), opts.IsRevoked, opts.IsTrustedPeer, opts.Identity
	var certMu sync.Mutex
	cachedCert := initialCert
	return &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, CurvePreferences: append([]tls.CurveID(nil), PostQuantumCurvePreferences...),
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
		NextProtos: append([]string(nil), alpn...), ClientAuth: tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := verifyPeerCertificates(rawCerts, expected, isRevoked, isTrusted, nowFn().UTC())
			return err
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			return verifyPeerConnectionState(cs, expected, isRevoked, isTrusted, nowFn().UTC())
		},
	}, nil
}
func ClientTLSConfig(opts TLSOptions) (*tls.Config, error) {
	nowFn := opts.Now
	zzSet(nowFn == nil, &nowFn, time.Now)
	var cert tls.Certificate
	var err error
	if opts.Now == nil && opts.Identity != nil {
		cert, err = opts.Identity.ephemeralCertificate(nowFn().UTC())
	} else {
		cert, err = newEphemeralCertificateAt(opts.Identity, nowFn().UTC())
	}
	if err != nil {
		return nil, err
	}
	alpn := opts.ALPN
	zzSet(len(alpn) == 0, &alpn, []string{ALPNProtocol})
	expected, isRevoked, isTrusted, serverName := copyPeerPtr(opts.ExpectedPeer), opts.IsRevoked, opts.IsTrustedPeer, "pebble.mesh"
	var sessionCache tls.ClientSessionCache
	if expected != nil && !expected.IsZero() {
		serverName = expected.String() + ".pebble.mesh"
		sessionCache = opts.ClientSessionCache
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, CurvePreferences: append([]tls.CurveID(nil), PostQuantumCurvePreferences...), Certificates: []tls.Certificate{cert}, NextProtos: append([]string(nil), alpn...), ServerName: serverName, InsecureSkipVerify: true, ClientSessionCache: sessionCache,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := verifyPeerCertificates(rawCerts, expected, isRevoked, isTrusted, nowFn().UTC())
			return err
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			return verifyPeerConnectionState(cs, expected, isRevoked, isTrusted, nowFn().UTC())
		},
	}, nil
}
func verifyPeerConnectionState(cs tls.ConnectionState, expected *PeerID, isRevoked, isTrusted func(PeerID) bool, now time.Time) error {
	if len(cs.PeerCertificates) != 1 {
		return fmt.Errorf("%w: expected exactly 1 peer certificate, got %d", ErrInvalidPeerCertificate, len(cs.PeerCertificates))
	}
	cert := cs.PeerCertificates[0]
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return fmt.Errorf("%w: certificate expired or not yet valid", ErrInvalidPeerCertificate)
	}
	peerID, err := PeerIDFromTLSState(cs)
	if err != nil {
		return err
	}
	if expected != nil && !expected.IsZero() && peerID != *expected {
		return fmt.Errorf("%w: got %s, expected %s", ErrPeerMismatch, peerID.ShortString(), expected.ShortString())
	}
	if isRevoked != nil && isRevoked(peerID) {
		return fmt.Errorf("%w: %s", ErrPeerRevoked, peerID.ShortString())
	}
	if isTrusted != nil && !isTrusted(peerID) {
		return fmt.Errorf("%w: %s", ErrPeerUntrusted, peerID.ShortString())
	}
	return VerifyPostQuantumTLSState(cs)
}
func verifyPeerCertificates(rawCerts [][]byte, expected *PeerID, isRevoked, isTrusted func(PeerID) bool, now time.Time) (PeerID, error) {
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
	if isTrusted != nil && !isTrusted(peerID) {
		return ZeroPeerID, fmt.Errorf("%w: %s", ErrPeerUntrusted, peerID.ShortString())
	}
	return peerID, nil
}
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
