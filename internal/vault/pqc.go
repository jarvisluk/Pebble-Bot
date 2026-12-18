package vault

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/chacha20poly1305"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const keyringFilename, dekInfoPrefix, kemWrapInfoPrefix, grantSignDomain, recordSignDomain, recordSignDomainV2, recordSignDomainV3, kemPubBindSignDomain = "vault-keyring.json", "pebble-vault-dek-v1:", "pebble-vault-kem-v1:", "pebble-vault-grant-v1", "pebble-vault-item-v1", "pebble-vault-item-v2", "pebble-vault-item-v3", "pebble-vault-kem-pub-v1"

type HybridKEMPublic struct {
	Suite        string `json:"suite"`
	X25519B64    string `json:"x25519B64"`
	MLKEM1024B64 string `json:"mlkem1024B64"`
}

func (p HybridKEMPublic) Fingerprint() string {
	bufPtr := vaultScratchPool.Get().(*[]byte)
	buf := (*bufPtr)[:0]
	need := len(p.Suite) + 1 + len(p.X25519B64) + 1 + len(p.MLKEM1024B64)
	if cap(buf) < need {
		buf = make([]byte, 0, need)
	}
	buf = append(buf, p.Suite...)
	buf = append(buf, ':')
	buf = append(buf, p.X25519B64...)
	buf = append(buf, ':')
	buf = append(buf, p.MLKEM1024B64...)
	sum := sha256.Sum256(buf)
	if cap(buf) <= 64*1024 {
		*bufPtr = buf[:0]
		vaultScratchPool.Put(bufPtr)
	}
	var hexBuf [32]byte
	hex.Encode(hexBuf[:], sum[:16])
	return string(hexBuf[:])
}

type HybridEnvelope struct {
	Suite              string `json:"suite"`
	RecipientFP        string `json:"recipientFp,omitempty"`
	EphemeralX25519B64 string `json:"ephemeralX25519B64"`
	MLKEMCipherB64     string `json:"mlkemCipherB64"`
	SaltHex            string `json:"saltHex"`
	NonceHex           string `json:"nonceHex"`
	CiphertextB64      string `json:"ciphertextB64"`
}
type HybridKEMPrivate struct {
	x25519   *ecdh.PrivateKey
	mlkem    *mlkem.DecapsulationKey1024
	pubOnce  sync.Once
	pubCache HybridKEMPublic
	fpCache  string
}

func GenerateHybridKEM() (*HybridKEMPrivate, error) {
	xPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate X25519 key: %w", err)
	}
	pqPriv, err := mlkem.GenerateKey1024()
	if err != nil {
		return nil, fmt.Errorf("generate ML-KEM-1024 key: %w", err)
	}
	return &HybridKEMPrivate{x25519: xPriv, mlkem: pqPriv}, nil
}
func (k *HybridKEMPrivate) initPublicCache() {
	k.pubOnce.Do(func() {
		k.pubCache = HybridKEMPublic{
			Suite:        PQCSuiteV1,
			X25519B64:    base64.StdEncoding.EncodeToString(k.x25519.PublicKey().Bytes()),
			MLKEM1024B64: base64.StdEncoding.EncodeToString(k.mlkem.EncapsulationKey().Bytes()),
		}
		k.fpCache = k.pubCache.Fingerprint()
	})
}
func (k *HybridKEMPrivate) Public() HybridKEMPublic {
	if k == nil || k.x25519 == nil || k.mlkem == nil {
		return HybridKEMPublic{}
	}
	k.initPublicCache()
	return k.pubCache
}
func (k *HybridKEMPrivate) Fingerprint() string {
	if k == nil || k.x25519 == nil || k.mlkem == nil {
		return ""
	}
	k.initPublicCache()
	return k.fpCache
}
func EncapsulateHybrid(pub HybridKEMPublic, contextInfo string, plaintext []byte) (*HybridEnvelope, error) {
	xPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub.X25519B64))
	if err != nil {
		return nil, fmt.Errorf("decode X25519 public key: %w", err)
	}
	xPub, err := ecdh.X25519().NewPublicKey(xPubBytes)
	if err != nil {
		return nil, fmt.Errorf("parse X25519 public key: %w", err)
	}
	pqPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub.MLKEM1024B64))
	if err != nil {
		return nil, fmt.Errorf("decode ML-KEM-1024 public key: %w", err)
	}
	pqPub, err := mlkem.NewEncapsulationKey1024(pqPubBytes)
	if err != nil {
		return nil, fmt.Errorf("parse ML-KEM-1024 encapsulation key: %w", err)
	}
	ephPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ephemeral X25519 key: %w", err)
	}
	ssECDH, err := ephPriv.ECDH(xPub)
	if err != nil {
		return nil, fmt.Errorf("compute X25519 shared secret: %w", err)
	}
	ssPQ, ctPQ := pqPub.Encapsulate()
	var salt [32]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}
	var nonce [chacha20poly1305.NonceSizeX]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	ctHash := sha256.Sum256(ctPQ)
	ikm := make([]byte, 0, len(ssECDH)+len(ssPQ)+len(ephPriv.PublicKey().Bytes())+len(ctHash))
	ikm = append(ikm, ssECDH...)
	ikm = append(ikm, ssPQ...)
	ikm = append(ikm, ephPriv.PublicKey().Bytes()...)
	ikm = append(ikm, ctHash[:]...)
	fp := pub.Fingerprint()
	info := kemWrapInfoPrefix + fp + ":" + contextInfo
	wrapKey, err := hkdf.Key(sha512.New, ikm, salt[:], info, chacha20poly1305.KeySize)
	if err != nil {
		return nil, fmt.Errorf("derive hybrid wrap key: %w", err)
	}
	aead, err := chacha20poly1305.NewX(wrapKey)
	if err != nil {
		return nil, err
	}
	aad := []byte(info)
	sealed := aead.Seal(nil, nonce[:], plaintext, aad)
	return &HybridEnvelope{Suite: PQCSuiteV1, RecipientFP: fp, EphemeralX25519B64: base64.StdEncoding.EncodeToString(ephPriv.PublicKey().Bytes()), MLKEMCipherB64: base64.StdEncoding.EncodeToString(ctPQ), SaltHex: hex.EncodeToString(salt[:]), NonceHex: hex.EncodeToString(nonce[:]), CiphertextB64: base64.StdEncoding.EncodeToString(sealed)}, nil
}
func DecapsulateHybrid(priv *HybridKEMPrivate, env *HybridEnvelope, contextInfo string) ([]byte, error) {
	if priv == nil || priv.x25519 == nil || priv.mlkem == nil {
		return nil, errors.New("missing local hybrid KEM private key")
	}
	if env == nil || env.Suite != PQCSuiteV1 {
		return nil, fmt.Errorf("%w: unsupported KEM suite", ErrClusterKeyNeeded)
	}
	localFP := priv.Fingerprint()
	if env.RecipientFP != "" && env.RecipientFP != localFP {
		return nil, ErrClusterKeyNeeded
	}
	ephPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.EphemeralX25519B64))
	if err != nil {
		return nil, fmt.Errorf("decode ephemeral X25519 key: %w", err)
	}
	ephPub, err := ecdh.X25519().NewPublicKey(ephPubBytes)
	if err != nil {
		return nil, fmt.Errorf("parse ephemeral X25519 key: %w", err)
	}
	ctPQ, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.MLKEMCipherB64))
	if err != nil {
		return nil, fmt.Errorf("decode ML-KEM-1024 ciphertext: %w", err)
	}
	salt, err := hex.DecodeString(strings.TrimSpace(env.SaltHex))
	if err != nil || len(salt) != 32 {
		return nil, errors.New("invalid hybrid envelope salt")
	}
	nonce, err := hex.DecodeString(strings.TrimSpace(env.NonceHex))
	if err != nil || len(nonce) != chacha20poly1305.NonceSizeX {
		return nil, errors.New("invalid hybrid envelope nonce")
	}
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.CiphertextB64))
	if err != nil {
		return nil, fmt.Errorf("decode hybrid ciphertext: %w", err)
	}
	ssECDH, err := priv.x25519.ECDH(ephPub)
	if err != nil {
		return nil, fmt.Errorf("compute X25519 shared secret: %w", err)
	}
	ssPQ, err := priv.mlkem.Decapsulate(ctPQ)
	if err != nil {
		return nil, fmt.Errorf("decapsulate ML-KEM-1024: %w", err)
	}
	ctHash := sha256.Sum256(ctPQ)
	ikm := make([]byte, 0, len(ssECDH)+len(ssPQ)+len(ephPubBytes)+len(ctHash))
	ikm = append(ikm, ssECDH...)
	ikm = append(ikm, ssPQ...)
	ikm = append(ikm, ephPubBytes...)
	ikm = append(ikm, ctHash[:]...)
	info := kemWrapInfoPrefix + localFP + ":" + contextInfo
	wrapKey, err := hkdf.Key(sha512.New, ikm, salt, info, chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(wrapKey)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nonce, sealed, []byte(info))
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return plain, nil
}

type diskKeyringFile struct {
	Version       int               `json:"version"`
	Suite         string            `json:"suite"`
	ActiveKeyID   string            `json:"activeKeyId"`
	Keys          map[string]string `json:"keys"`
	X25519SeedB64 string            `json:"x25519SeedB64"`
	MLKEMSeedB64  string            `json:"mlkemSeedB64"`
}
type aeadCacheKey struct {
	id      string
	keyID   string
	saltHex string
}

type Keyring struct {
	mu                sync.RWMutex
	path, activeKeyID string
	keys              map[string][32]byte
	kemPriv           *HybridKEMPrivate
	aeadMu            sync.RWMutex
	aeadCache         map[aeadCacheKey]cipher.AEAD
}

func LoadOrCreateKeyring(stateDir string) (*Keyring, error) {
	if stateDir = strings.TrimSpace(stateDir); stateDir == "" {
		return NewMemoryKeyring()
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("create vault state dir: %w", err)
	}
	path := filepath.Join(stateDir, keyringFilename)
	raw, err := os.ReadFile(path)
	if err == nil {
		kr, lErr := parseDiskKeyring(path, raw)
		if lErr == nil {
			return kr, nil
		}
		return nil, lErr
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read vault keyring: %w", err)
	}
	kr, err := NewMemoryKeyring()
	if err != nil {
		return nil, err
	}
	kr.path = path
	if err := kr.persistLocked(); err != nil {
		return nil, err
	}
	return kr, nil
}
func NewMemoryKeyring() (*Keyring, error) {
	kemPriv, err := GenerateHybridKEM()
	if err != nil {
		return nil, err
	}
	var rootKey [32]byte
	if _, err := rand.Read(rootKey[:]); err != nil {
		return nil, err
	}
	keyID := NewKeyID()
	return &Keyring{activeKeyID: keyID, keys: map[string][32]byte{keyID: rootKey}, kemPriv: kemPriv}, nil
}
func parseDiskKeyring(path string, raw []byte) (*Keyring, error) {
	var df diskKeyringFile
	if err := json.Unmarshal(raw, &df); err != nil {
		return nil, fmt.Errorf("parse vault keyring: %w", err)
	}
	xBytes, err := base64.StdEncoding.DecodeString(df.X25519SeedB64)
	if err != nil {
		return nil, fmt.Errorf("decode X25519 private key: %w", err)
	}
	xPriv, err := ecdh.X25519().NewPrivateKey(xBytes)
	if err != nil {
		return nil, fmt.Errorf("parse X25519 private key: %w", err)
	}
	pqBytes, err := base64.StdEncoding.DecodeString(df.MLKEMSeedB64)
	if err != nil {
		return nil, fmt.Errorf("decode ML-KEM-1024 seed: %w", err)
	}
	pqPriv, err := mlkem.NewDecapsulationKey1024(pqBytes)
	if err != nil {
		return nil, fmt.Errorf("parse ML-KEM-1024 seed: %w", err)
	}
	keys := make(map[string][32]byte, len(df.Keys))
	for id, b64 := range df.Keys {
		kb, kErr := base64.StdEncoding.DecodeString(b64)
		if kErr != nil || len(kb) != 32 {
			return nil, fmt.Errorf("invalid vault key %q", id)
		}
		var arr [32]byte
		copy(arr[:], kb)
		keys[id] = arr
	}
	if len(keys) == 0 {
		return nil, errors.New("vault keyring contains no symmetric keys")
	}
	active := df.ActiveKeyID
	if _, ok := keys[active]; !ok {
		ids := make([]string, 0, len(keys))
		for id := range keys {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		active = ids[0]
	}
	return &Keyring{path: path, activeKeyID: active, keys: keys, kemPriv: &HybridKEMPrivate{x25519: xPriv, mlkem: pqPriv}}, nil
}
func (kr *Keyring) persistLocked() error {
	if kr.path == "" {
		return nil
	}
	encodedKeys := make(map[string]string, len(kr.keys))
	for id, k := range kr.keys {
		encodedKeys[id] = base64.StdEncoding.EncodeToString(k[:])
	}
	df := diskKeyringFile{Version: 1, Suite: PQCSuiteV1, ActiveKeyID: kr.activeKeyID, Keys: encodedKeys, X25519SeedB64: base64.StdEncoding.EncodeToString(kr.kemPriv.x25519.Bytes()), MLKEMSeedB64: base64.StdEncoding.EncodeToString(kr.kemPriv.mlkem.Bytes())}
	raw, err := json.MarshalIndent(df, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := kr.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("write vault keyring temp: %w", err)
	}
	_, wErr := f.Write(raw)
	cErr := f.Close()
	if wErr != nil {
		_ = os.Remove(tmp)
		return wErr
	}
	if cErr != nil {
		_ = os.Remove(tmp)
		return cErr
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, kr.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
func (kr *Keyring) ActiveKeyID() string {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return kr.activeKeyID
}
func (kr *Keyring) KeyCount() int {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return len(kr.keys)
}
func (kr *Keyring) KeyIDs() []string {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	out := make([]string, 0, len(kr.keys))
	for id := range kr.keys {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
func (kr *Keyring) HasKey(keyID string) bool {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	_, ok := kr.keys[strings.TrimSpace(keyID)]
	return ok
}
func (kr *Keyring) KEMPublic() HybridKEMPublic {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return kr.kemPriv.Public()
}
func (kr *Keyring) KEMFingerprint() string {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return kr.kemPriv.Fingerprint()
}
func (kr *Keyring) KEMPrivate() *HybridKEMPrivate {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return kr.kemPriv
}
func isValidKeyID(keyID string) bool {
	if keyID == "" || len(keyID) > 64 {
		return false
	}
	for i := 0; i < len(keyID); i++ {
		c := keyID[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (kr *Keyring) ImportKey(keyID string, rawKey []byte, adoptIfLexicallyLower bool) (bool, error) {
	if keyID = strings.TrimSpace(keyID); !isValidKeyID(keyID) || len(rawKey) != 32 {
		return false, errors.New("invalid vault key id or key length")
	}
	var arr [32]byte
	copy(arr[:], rawKey)
	kr.mu.Lock()
	defer kr.mu.Unlock()
	if existing, existed := kr.keys[keyID]; existed {
		if subtle.ConstantTimeCompare(existing[:], arr[:]) != 1 {
			return false, errors.New("conflicting key material for existing key_id")
		}
		return false, nil
	}
	kr.keys[keyID] = arr
	if kr.activeKeyID == "" || (adoptIfLexicallyLower && keyID < kr.activeKeyID && kr.activeKeyID != keyID) {
		kr.activeKeyID = keyID
	}
	if err := kr.persistLocked(); err != nil {
		return false, err
	}
	return true, nil
}
func appendRecordAAD(dst []byte, itemID, kind, subkind, keyID string) []byte {
	dst = append(dst, "pebble-vault-aad-v1|"...)
	dst = append(dst, itemID...)
	dst = append(dst, '|')
	dst = append(dst, kind...)
	dst = append(dst, '|')
	dst = append(dst, subkind...)
	dst = append(dst, '|')
	dst = append(dst, keyID...)
	return dst
}
var hexDecodeLut = [256]byte{
	'0': 1, '1': 2, '2': 3, '3': 4, '4': 5, '5': 6, '6': 7, '7': 8, '8': 9, '9': 10,
	'a': 11, 'b': 12, 'c': 13, 'd': 14, 'e': 15, 'f': 16,
	'A': 11, 'B': 12, 'C': 13, 'D': 14, 'E': 15, 'F': 16,
}

func decodeHexString(dst []byte, s string) bool {
	if len(s) != len(dst)*2 {
		return false
	}
	for i := 0; i < len(dst); i++ {
		hi := hexDecodeLut[s[2*i]]
		lo := hexDecodeLut[s[2*i+1]]
		if hi == 0 || lo == 0 {
			return false
		}
		dst[i] = ((hi - 1) << 4) | (lo - 1)
	}
	return true
}
func (kr *Keyring) EncryptPayload(itemID, kind, subkind string, payload SecretPayload) (keyID, saltHex, nonceHex, ciphertextB64 string, err error) {
	kr.mu.RLock()
	activeID := kr.activeKeyID
	rootKey, ok := kr.keys[activeID]
	kr.mu.RUnlock()
	if !ok {
		return "", "", "", "", ErrKeyNotFound
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return "", "", "", "", err
	}
	var salt [32]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", "", "", "", err
	}
	var nonce [chacha20poly1305.NonceSizeX]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", "", "", "", err
	}
	info := dekInfoPrefix + itemID + ":" + kind
	dek, err := hkdf.Key(sha512.New, rootKey[:], salt[:], info, chacha20poly1305.KeySize)
	if err != nil {
		return "", "", "", "", err
	}
	aead, err := chacha20poly1305.NewX(dek)
	if err != nil {
		return "", "", "", "", err
	}
	var aadBuf [192]byte
	aad := appendRecordAAD(aadBuf[:0], itemID, kind, subkind, activeID)
	sealed := aead.Seal(nil, nonce[:], plain, aad)
	return activeID, hex.EncodeToString(salt[:]), hex.EncodeToString(nonce[:]), base64.StdEncoding.EncodeToString(sealed), nil
}
func (kr *Keyring) DecryptPayload(rec StoredRecord) (SecretPayload, error) {
	saltStr := strings.TrimSpace(rec.SaltHex)
	if len(saltStr) != 64 {
		return SecretPayload{}, ErrDecryptFailed
	}
	nonceStr := strings.TrimSpace(rec.NonceHex)
	var nonceBuf [chacha20poly1305.NonceSizeX]byte
	if !decodeHexString(nonceBuf[:], nonceStr) {
		return SecretPayload{}, ErrDecryptFailed
	}
	ctStr := strings.TrimSpace(rec.CiphertextB64)
	maxDecLen := base64.StdEncoding.DecodedLen(len(ctStr))
	needCap := maxDecLen + len(ctStr)
	bufPtr := vaultScratchPool.Get().(*[]byte)
	buf := *bufPtr
	if cap(buf) < needCap {
		buf = make([]byte, needCap)
	} else {
		buf = buf[:needCap]
	}
	var plain []byte
	defer func() {
		if len(plain) > 0 {
			clear(plain)
		}
		if cap(buf) <= 64*1024 {
			*bufPtr = buf[:0]
			vaultScratchPool.Put(bufPtr)
		}
	}()
	srcB64 := buf[maxDecLen : maxDecLen+len(ctStr)]
	copy(srcB64, ctStr)
	nDec, err := base64.StdEncoding.Decode(buf[:maxDecLen], srcB64)
	if err != nil {
		return SecretPayload{}, ErrDecryptFailed
	}
	sealed := buf[:nDec]
	cacheKey := aeadCacheKey{id: rec.ID, keyID: rec.KeyID, saltHex: saltStr}
	kr.aeadMu.RLock()
	aead := kr.aeadCache[cacheKey]
	kr.aeadMu.RUnlock()
	if aead == nil {
		kr.mu.RLock()
		rootKey, ok := kr.keys[rec.KeyID]
		kr.mu.RUnlock()
		if !ok {
			return SecretPayload{}, fmt.Errorf("%w: %s", ErrKeyNotFound, rec.KeyID)
		}
		var saltBuf [32]byte
		if !decodeHexString(saltBuf[:], saltStr) {
			return SecretPayload{}, ErrDecryptFailed
		}
		info := dekInfoPrefix + rec.ID + ":" + rec.Kind
		dek, err := hkdf.Key(sha512.New, rootKey[:], saltBuf[:], info, chacha20poly1305.KeySize)
		if err != nil {
			return SecretPayload{}, ErrDecryptFailed
		}
		aead, err = chacha20poly1305.NewX(dek)
		if err != nil {
			return SecretPayload{}, ErrDecryptFailed
		}
		kr.aeadMu.Lock()
		if kr.aeadCache == nil || len(kr.aeadCache) >= 256 {
			kr.aeadCache = make(map[aeadCacheKey]cipher.AEAD, 32)
		}
		kr.aeadCache[cacheKey] = aead
		kr.aeadMu.Unlock()
	}
	var aadBuf [192]byte
	aad := appendRecordAAD(aadBuf[:0], rec.ID, rec.Kind, rec.Subkind, rec.KeyID)
	plain, err = aead.Open(sealed[:0], nonceBuf[:], sealed, aad)
	if err != nil {
		return SecretPayload{}, ErrDecryptFailed
	}
	var out SecretPayload
	if err := json.Unmarshal(plain, &out); err != nil {
		return SecretPayload{}, ErrDecryptFailed
	}
	return out, nil
}

type SignedKEMPublic struct {
	PeerID    string                `json:"peerId"`
	KEMPublic HybridKEMPublic       `json:"kemPublic"`
	Signature *mesh.HybridSignature `json:"signature,omitempty"`
}

func (kr *Keyring) ExportSignedKEMPublic(id *mesh.Identity) (SignedKEMPublic, error) {
	pub := kr.KEMPublic()
	out := SignedKEMPublic{KEMPublic: pub}
	if id != nil && !id.PeerID.IsZero() && id.PQPrivateKey != nil {
		out.PeerID = id.PeerID.String()
		msg := kemPublicTranscript(out.PeerID, pub)
		sig, err := id.SignHybrid(kemPubBindSignDomain, msg)
		if err != nil {
			return SignedKEMPublic{}, err
		}
		out.Signature = &sig
	}
	return out, nil
}
func VerifySignedKEMPublic(bundle SignedKEMPublic, pqPub *mldsa.PublicKey) error {
	if pqPub == nil {
		return nil
	}
	if bundle.PeerID == "" || bundle.Signature == nil {
		return fmt.Errorf("%w: missing peerId or signature", ErrInvalidSignature)
	}
	peerID, err := mesh.ParsePeerID(bundle.PeerID)
	if err != nil {
		return err
	}
	msg := kemPublicTranscript(bundle.PeerID, bundle.KEMPublic)
	return mesh.VerifyHybrid(peerID, pqPub, kemPubBindSignDomain, msg, *bundle.Signature)
}
func kemPublicTranscript(peerID string, pub HybridKEMPublic) []byte {
	return []byte(peerID + "|" + pub.Suite + "|" + pub.X25519B64 + "|" + pub.MLKEM1024B64)
}

type VaultKeyGrant struct {
	KeyID      string                `json:"keyId"`
	FromPeerID string                `json:"fromPeerId,omitempty"`
	ToPeerID   string                `json:"toPeerId,omitempty"`
	Envelope   HybridEnvelope        `json:"envelope"`
	Signature  *mesh.HybridSignature `json:"signature,omitempty"`
}

func (kr *Keyring) CreateKeyGrantsForPeer(recipientPub HybridKEMPublic, toPeerID string, signer *mesh.Identity, excludeKeyIDs map[string]bool) ([]VaultKeyGrant, error) {
	kr.mu.RLock()
	ids := make([]string, 0, len(kr.keys))
	for id := range kr.keys {
		if !excludeKeyIDs[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	copied := make(map[string][32]byte, len(ids))
	for _, id := range ids {
		copied[id] = kr.keys[id]
	}
	kr.mu.RUnlock()
	fromPeer := ""
	if signer != nil && !signer.PeerID.IsZero() {
		fromPeer = signer.PeerID.String()
	}
	grants := make([]VaultKeyGrant, 0, len(ids))
	for _, keyID := range ids {
		k, ctxInfo := copied[keyID], "grant:"+keyID+":"+fromPeer+"->"+toPeerID
		env, err := EncapsulateHybrid(recipientPub, ctxInfo, k[:])
		if err != nil {
			return nil, err
		}
		g := VaultKeyGrant{KeyID: keyID, FromPeerID: fromPeer, ToPeerID: toPeerID, Envelope: *env}
		if signer != nil && !signer.PeerID.IsZero() && signer.PQPrivateKey != nil {
			sig, err := signer.SignHybrid(grantSignDomain, grantTranscript(g))
			if err != nil {
				return nil, err
			}
			g.Signature = &sig
		}
		grants = append(grants, g)
	}
	return grants, nil
}
func (kr *Keyring) AcceptKeyGrant(g VaultKeyGrant, senderPQPub *mldsa.PublicKey) (bool, error) {
	if senderPQPub != nil {
		if g.FromPeerID == "" || g.Signature == nil {
			return false, fmt.Errorf("%w: missing fromPeerId or signature", ErrInvalidSignature)
		}
		senderPeer, err := mesh.ParsePeerID(g.FromPeerID)
		if err != nil {
			return false, err
		}
		if err := mesh.VerifyHybrid(senderPeer, senderPQPub, grantSignDomain, grantTranscript(g), *g.Signature); err != nil {
			return false, fmt.Errorf("%w: %v", ErrInvalidSignature, err)
		}
	}
	ctxInfo := "grant:" + g.KeyID + ":" + g.FromPeerID + "->" + g.ToPeerID
	rawKey, err := DecapsulateHybrid(kr.KEMPrivate(), &g.Envelope, ctxInfo)
	if err != nil {
		return false, err
	}
	// Never let a remote grant hijack activeKeyID via a lexically lower keyId.
	return kr.ImportKey(g.KeyID, rawKey, false)
}
func grantTranscript(g VaultKeyGrant) []byte {
	return []byte(g.KeyID + "|" + g.FromPeerID + "|" + g.ToPeerID + "|" + g.Envelope.RecipientFP + "|" + g.Envelope.CiphertextB64)
}
var vaultScratchPool = sync.Pool{New: func() any { b := make([]byte, 0, 1024); return &b }}

func appendLenPrefixedStr(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}
func appendLenPrefixedSlice(dst []byte, items []string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(items)))
	for _, item := range items {
		dst = appendLenPrefixedStr(dst, item)
	}
	return dst
}
func recordTranscriptV2Sum(r StoredRecord) [sha512.Size]byte {
	bufPtr := vaultScratchPool.Get().(*[]byte)
	buf := (*bufPtr)[:0]
	buf = append(buf, r.CiphertextB64...)
	ctHash := sha512.Sum512(buf)
	buf = buf[:0]
	buf = append(buf, r.ID...)
	buf = append(buf, '|')
	buf = append(buf, r.Kind...)
	buf = append(buf, '|')
	buf = append(buf, r.Subkind...)
	buf = append(buf, '|')
	buf = append(buf, r.KeyID...)
	buf = append(buf, '|')
	buf = append(buf, r.SaltHex...)
	buf = append(buf, '|')
	buf = append(buf, r.NonceHex...)
	buf = append(buf, '|')
	buf = append(buf, ctHash[:]...)
	buf = append(buf, '|')
	buf = append(buf, r.UpdatedAt...)
	buf = append(buf, '|')
	buf = append(buf, r.DeletedAt...)
	buf = append(buf, '|')
	buf = append(buf, r.OriginHost...)
	buf = append(buf, '|')
	buf = append(buf, r.OriginPeerID...)
	buf = append(buf, '|')
	buf = appendLenPrefixedStr(buf, r.Title)
	buf = appendLenPrefixedStr(buf, r.URL)
	buf = appendLenPrefixedSlice(buf, r.Hosts)
	buf = appendLenPrefixedSlice(buf, r.EnvKeys)
	buf = appendLenPrefixedSlice(buf, r.AllowedBots)
	buf = appendLenPrefixedStr(buf, r.TargetNodeID)
	if r.AutoApprove {
		buf = append(buf, 1)
	} else {
		buf = append(buf, 0)
	}
	sum := sha512.Sum512(buf)
	if cap(buf) <= 64*1024 {
		*bufPtr = buf[:0]
		vaultScratchPool.Put(bufPtr)
	}
	return sum
}
func recordTranscriptV2(r StoredRecord) []byte {
	sum := recordTranscriptV2Sum(r)
	return sum[:]
}
func recordTranscriptV3(r StoredRecord) []byte {
	v2 := recordTranscriptV2Sum(r)
	bufPtr := vaultScratchPool.Get().(*[]byte)
	buf := (*bufPtr)[:0]
	buf = append(buf, v2[:]...)
	buf = appendLenPrefixedStr(buf, r.SSHHost)
	buf = binary.BigEndian.AppendUint32(buf, uint32(r.SSHPort))
	buf = appendLenPrefixedStr(buf, r.Username)
	buf = appendLenPrefixedStr(buf, r.SSHPublicKey)
	buf = appendLenPrefixedSlice(buf, r.Tags)
	sum := sha512.Sum512(buf)
	if cap(buf) <= 64*1024 {
		*bufPtr = buf[:0]
		vaultScratchPool.Put(bufPtr)
	}
	return sum[:]
}
func recordTranscript(r StoredRecord) []byte {
	return recordTranscriptV3(r)
}
func SignRecordHybrid(r *StoredRecord, id *mesh.Identity) error {
	if r == nil || id == nil || id.PeerID.IsZero() || id.PQPrivateKey == nil {
		return nil
	}
	r.OriginPeerID = id.PeerID.String()
	sig, err := id.SignHybrid(recordSignDomainV3, recordTranscriptV3(*r))
	if err != nil {
		return err
	}
	raw, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	r.PQSigJSON = string(raw)
	return nil
}
func VerifyRecordHybrid(r StoredRecord, pqPub *mldsa.PublicKey) error {
	if r.OriginPeerID == "" || pqPub == nil {
		return nil
	}
	if strings.TrimSpace(r.PQSigJSON) == "" {
		return fmt.Errorf("%w: missing hybrid signature for pinned peer %s", ErrInvalidSignature, r.OriginPeerID)
	}
	peerID, err := mesh.ParsePeerID(r.OriginPeerID)
	if err != nil {
		return err
	}
	var sig mesh.HybridSignature
	if err := json.Unmarshal([]byte(r.PQSigJSON), &sig); err != nil {
		return fmt.Errorf("%w: malformed signature json", ErrInvalidSignature)
	}
	if err := mesh.VerifyHybrid(peerID, pqPub, recordSignDomainV3, recordTranscriptV3(r), sig); err == nil {
		return nil
	}
	// Backwards-compatible fallback for pre-v3 peers during rolling upgrades.
	if err := mesh.VerifyHybrid(peerID, pqPub, recordSignDomainV2, recordTranscriptV2(r), sig); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSignature, err)
	}
	return nil
}
