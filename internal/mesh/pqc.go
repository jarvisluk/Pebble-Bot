package mesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/fxamacker/cbor/v2"
	"io"
	"sync"
	"time"
)

var (
	pqPubBytesCache sync.Map // map[*mldsa.PublicKey][]byte
	pqcReadBufPool  = sync.Pool{
		New: func() any {
			b := make([]byte, pqcAuthMaxMessageBytes)
			return &b
		},
	}
)

func cachedPQPubBytes(pub *mldsa.PublicKey) []byte {
	if pub == nil {
		return nil
	}
	if v, ok := pqPubBytesCache.Load(pub); ok {
		return v.([]byte)
	}
	b := pub.Bytes()
	pqPubBytesCache.Store(pub, b)
	return b
}

const PQSignatureAlgorithm, pqcKeySeedDomain, pqcEKMLabel, pqcAttestDomain, pqcHybridSigDomain, pqcAuthMaxMessageBytes, pqcAuthTimeout = "ml-dsa-65", "pebble-mesh-mldsa65-seed-v1:", "EXPORTER-pebble-mesh-pqc-auth-v1", "pebble-mesh-pqc-attest-v1:", "pebble-mesh-hybrid-sig-v1:", 16 * 1024, 12 * time.Second

var ErrPostQuantumKEXRequired, ErrPQCAuthFailed, ErrPQCKeyMismatch, PostQuantumCurvePreferences = errors.New("post-quantum TLS key exchange required"), errors.New("post-quantum peer attestation failed"), errors.New("post-quantum peer public key mismatch"), []tls.CurveID{tls.X25519MLKEM768, tls.SecP384r1MLKEM1024, tls.SecP256r1MLKEM768}

func IsPostQuantumCurveID(id tls.CurveID) bool {
	switch id {
	case tls.X25519MLKEM768, tls.SecP384r1MLKEM1024, tls.SecP256r1MLKEM768, tls.MLKEM1024:
		return true
	default:
		return false
	}
}
func CurveIDName(id tls.CurveID) string {
	switch id {
	case tls.X25519MLKEM768:
		return "X25519MLKEM768"
	case tls.SecP384r1MLKEM1024:
		return "SecP384r1MLKEM1024"
	case tls.SecP256r1MLKEM768:
		return "SecP256r1MLKEM768"
	case tls.MLKEM1024:
		return "MLKEM1024"
	default:
		return id.String()
	}
}
func VerifyPostQuantumTLSState(state tls.ConnectionState) error {
	if state.Version != tls.VersionTLS13 || !IsPostQuantumCurveID(state.CurveID) {
		return fmt.Errorf("%w: got tls=0x%04x group=%s", ErrPostQuantumKEXRequired, state.Version, CurveIDName(state.CurveID))
	}
	return nil
}
func derivePQKeyFromEdSeed(edSeed []byte) (*mldsa.PrivateKey, error) {
	if len(edSeed) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid ed25519 seed length: %d", len(edSeed))
	}
	h := sha256.New()
	_, _ = h.Write([]byte(pqcKeySeedDomain))
	_, _ = h.Write(edSeed)
	sum := h.Sum(nil)
	sk, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), sum)
	if err != nil {
		return nil, fmt.Errorf("derive ML-DSA-65 private key: %w", err)
	}
	return sk, nil
}
func pqPublicKeyFingerprint(pub *mldsa.PublicKey) string {
	if pub == nil {
		return ""
	}
	sum := sha256.Sum256(pub.Bytes())
	return hex.EncodeToString(sum[:])
}

type HybridSignature struct {
	Ed25519 []byte `cbor:"1,keyasint" json:"ed25519"`
	MLDSA65 []byte `cbor:"2,keyasint" json:"mldsa65"`
}

func hybridSigTranscriptSum(domain string, msg []byte) [32]byte {
	const stackLimit = 256
	total := len(pqcHybridSigDomain) + 4 + len(domain) + 4 + len(msg)
	if total <= stackLimit {
		var buf [stackLimit]byte
		off := copy(buf[:], pqcHybridSigDomain)
		binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(domain)))
		off += 4
		off += copy(buf[off:], domain)
		binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(msg)))
		off += 4
		off += copy(buf[off:], msg)
		return sha256.Sum256(buf[:off])
	}
	h := sha256.New()
	_, _ = h.Write([]byte(pqcHybridSigDomain))
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(domain)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(domain))
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(msg)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(msg)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}
func (id *Identity) PQPublicKeyFingerprint() string {
	if id == nil {
		return ""
	}
	return pqPublicKeyFingerprint(id.PQPublicKey)
}
func (id *Identity) SignHybrid(domain string, msg []byte) (HybridSignature, error) {
	if id == nil || len(id.PrivateKey) != ed25519.PrivateKeySize || id.PQPrivateKey == nil {
		return HybridSignature{}, errors.New("incomplete hybrid mesh identity")
	}
	transcript := hybridSigTranscriptSum(domain, msg)
	edSig := ed25519.Sign(id.PrivateKey, transcript[:])
	pqSig, err := id.PQPrivateKey.Sign(rand.Reader, transcript[:], nil)
	if err != nil {
		return HybridSignature{}, fmt.Errorf("sign ML-DSA-65 hybrid payload: %w", err)
	}
	return HybridSignature{Ed25519: edSig, MLDSA65: pqSig}, nil
}
func VerifyHybrid(peer PeerID, pqPub *mldsa.PublicKey, domain string, msg []byte, sig HybridSignature) error {
	if peer.IsZero() {
		return ErrInvalidPeerID
	}
	if pqPub == nil {
		return fmt.Errorf("%w: missing ML-DSA-65 public key", ErrPQCAuthFailed)
	}
	transcript := hybridSigTranscriptSum(domain, msg)
	if len(sig.Ed25519) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(peer[:]), transcript[:], sig.Ed25519) {
		return fmt.Errorf("%w: invalid Ed25519 signature", ErrPQCAuthFailed)
	}
	if err := mldsa.Verify(pqPub, transcript[:], sig.MLDSA65, nil); err != nil {
		return fmt.Errorf("%w: invalid ML-DSA-65 signature: %v", ErrPQCAuthFailed, err)
	}
	return nil
}

type ConnSecurityInfo struct {
	CurveID           tls.CurveID `json:"curveId"`
	KEX               string      `json:"kex"`
	PostQuantumKEX    bool        `json:"postQuantumKEX"`
	IdentityAuth      string      `json:"identityAuth"`
	HybridPQAuth      bool        `json:"hybridPQAuth"`
	PQAlgorithm       string      `json:"pqAlgorithm"`
	PeerPQFingerprint string      `json:"peerPQFingerprint,omitempty"`
}
type pqcAttestMessage struct {
	Alg       string `cbor:"1,keyasint"`
	PQPubKey  []byte `cbor:"2,keyasint"`
	Signature []byte `cbor:"3,keyasint"`
}

func pqcAttestTranscript(role string, ekm []byte, signerPeer, remotePeer PeerID, pqPubBytes []byte) []byte {
	pubHash, h := sha256.Sum256(pqPubBytes), sha256.New()
	_, _ = h.Write([]byte(pqcAttestDomain))
	_, _ = h.Write([]byte(role))
	_, _ = h.Write([]byte{':'})
	_, _ = h.Write(ekm)
	_, _ = h.Write(signerPeer[:])
	_, _ = h.Write(remotePeer[:])
	_, _ = h.Write(pubHash[:])
	return h.Sum(nil)
}
func buildPQCAttestMessage(id *Identity, role string, ekm []byte, remotePeer PeerID) (pqcAttestMessage, error) {
	if id == nil || id.PQPrivateKey == nil || id.PQPublicKey == nil {
		return pqcAttestMessage{}, fmt.Errorf("%w: missing local ML-DSA-65 identity", ErrPQCAuthFailed)
	}
	if len(ekm) == 0 || id.PeerID.IsZero() || remotePeer.IsZero() {
		return pqcAttestMessage{}, fmt.Errorf("%w: invalid attestation binding context", ErrPQCAuthFailed)
	}
	pubBytes := cachedPQPubBytes(id.PQPublicKey)
	digest := pqcAttestTranscript(role, ekm, id.PeerID, remotePeer, pubBytes)
	sig, err := id.PQPrivateKey.Sign(rand.Reader, digest, nil)
	if err != nil {
		return pqcAttestMessage{}, fmt.Errorf("%w: sign attestation: %v", ErrPQCAuthFailed, err)
	}
	return pqcAttestMessage{Alg: PQSignatureAlgorithm, PQPubKey: pubBytes, Signature: sig}, nil
}
func verifyPQCAttestMessage(msg pqcAttestMessage, role string, ekm []byte, signerPeer, localPeer PeerID) (*mldsa.PublicKey, error) {
	return verifyPQCAttestMessageWithPinned(msg, role, ekm, signerPeer, localPeer, nil)
}
func verifyPQCAttestMessageWithPinned(msg pqcAttestMessage, role string, ekm []byte, signerPeer, localPeer PeerID, pinned *mldsa.PublicKey) (*mldsa.PublicKey, error) {
	if msg.Alg != PQSignatureAlgorithm {
		return nil, fmt.Errorf("%w: unsupported algorithm %q", ErrPQCAuthFailed, msg.Alg)
	}
	if len(ekm) == 0 || signerPeer.IsZero() || localPeer.IsZero() {
		return nil, fmt.Errorf("%w: invalid verification binding context", ErrPQCAuthFailed)
	}
	var pub *mldsa.PublicKey
	if pinned != nil && bytes.Equal(cachedPQPubBytes(pinned), msg.PQPubKey) {
		pub = pinned
	} else {
		var err error
		pub, err = mldsa.NewPublicKey(mldsa.MLDSA65(), msg.PQPubKey)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid ML-DSA-65 public key: %v", ErrPQCAuthFailed, err)
		}
	}
	digest := pqcAttestTranscript(role, ekm, signerPeer, localPeer, msg.PQPubKey)
	if err := mldsa.Verify(pub, digest, msg.Signature, nil); err != nil {
		return nil, fmt.Errorf("%w: verify ML-DSA-65 attestation: %v", ErrPQCAuthFailed, err)
	}
	return pub, nil
}
func writePQCAttestMessage(w io.Writer, msg pqcAttestMessage) error {
	raw, err := cbor.Marshal(msg)
	if err != nil {
		return fmt.Errorf("%w: marshal attestation: %v", ErrPQCAuthFailed, err)
	}
	if len(raw) == 0 || len(raw) > pqcAuthMaxMessageBytes {
		return fmt.Errorf("%w: attestation size %d out of bounds", ErrPQCAuthFailed, len(raw))
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	pkt := make([]byte, 4+len(raw))
	copy(pkt[:4], hdr[:])
	copy(pkt[4:], raw)
	_, err = w.Write(pkt)
	return err
}
func writePQCStreamAttestMessage(w io.Writer, kind StreamKind, msg pqcAttestMessage) error {
	raw, err := cbor.Marshal(msg)
	if err != nil {
		return fmt.Errorf("%w: marshal attestation: %v", ErrPQCAuthFailed, err)
	}
	if len(raw) == 0 || len(raw) > pqcAuthMaxMessageBytes {
		return fmt.Errorf("%w: attestation size %d out of bounds", ErrPQCAuthFailed, len(raw))
	}
	pkt := make([]byte, 1+4+len(raw))
	pkt[0] = byte(kind)
	binary.BigEndian.PutUint32(pkt[1:5], uint32(len(raw)))
	copy(pkt[5:], raw)
	_, err = w.Write(pkt)
	return err
}
func readPQCAttestMessage(r io.Reader) (pqcAttestMessage, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return pqcAttestMessage{}, fmt.Errorf("%w: read attestation header: %v", ErrPQCAuthFailed, err)
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > pqcAuthMaxMessageBytes {
		return pqcAttestMessage{}, fmt.Errorf("%w: attestation length %d out of bounds", ErrPQCAuthFailed, n)
	}
	pooled := pqcReadBufPool.Get().(*[]byte)
	defer pqcReadBufPool.Put(pooled)
	raw := (*pooled)[:n]
	if _, err := io.ReadFull(r, raw); err != nil {
		return pqcAttestMessage{}, fmt.Errorf("%w: read attestation body: %v", ErrPQCAuthFailed, err)
	}
	var msg pqcAttestMessage
	if err := cbor.Unmarshal(raw, &msg); err != nil {
		return pqcAttestMessage{}, fmt.Errorf("%w: decode attestation: %v", ErrPQCAuthFailed, err)
	}
	return msg, nil
}
