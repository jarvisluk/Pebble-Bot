package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"sync"
	"time"
)

const (
	relayRegSignDomain          = "pebble-mesh-relay-reg-v1:"
	relayAuthNonceSize          = 16
	relayEd25519SigSize         = ed25519.SignatureSize
	relayRegisterSignedSize     = relayHeaderRegisterSize + relayAuthTimestampSize + relayAuthNonceSize + relayEd25519SigSize
	relayRegisterAuthSignedSize = relayRegisterSignedSize + relayAuthTagSize
	defaultRelayReplayCacheMax  = 16384
	defaultRelayReplayWindow    = 2 * relayAuthMaxClockSkew
	relayReplayShards           = 32
	relayNonceHashDomain        = "pebble-relay-nonce:"
)

func fillRelayRegisterSignMessage(buf []byte, peer PeerID, tsBytes, nonce []byte) []byte {
	off := copy(buf, relayRegSignDomain)
	off += copy(buf[off:], peer[:])
	off += copy(buf[off:], tsBytes)
	off += copy(buf[off:], nonce)
	return buf[:off]
}

func buildSignedRelayRegisterFrame(peer PeerID, priv ed25519.PrivateKey, authKey []byte, now time.Time) ([]byte, error) {
	var nonce [relayAuthNonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	var tsBytes [relayAuthTimestampSize]byte
	binary.BigEndian.PutUint64(tsBytes[:], uint64(now.Unix()))
	var msgBuf [len(relayRegSignDomain) + 32 + relayAuthTimestampSize + relayAuthNonceSize]byte
	sig := ed25519.Sign(priv, fillRelayRegisterSignMessage(msgBuf[:], peer, tsBytes[:], nonce[:]))

	if len(authKey) > 0 {
		pkt := make([]byte, relayRegisterAuthSignedSize)
		pkt[0] = relayTypeRegisterAuthSigned
		copy(pkt[1:33], peer[:])
		copy(pkt[33:41], tsBytes[:])
		copy(pkt[41:57], nonce[:])
		copy(pkt[57:121], sig)
		copy(pkt[121:137], computeRelayAuthTag(authKey, pkt[:121]))
		return pkt, nil
	}

	pkt := make([]byte, relayRegisterSignedSize)
	pkt[0] = relayTypeRegisterSigned
	copy(pkt[1:33], peer[:])
	copy(pkt[33:41], tsBytes[:])
	copy(pkt[41:57], nonce[:])
	copy(pkt[57:121], sig)
	return pkt, nil
}

func verifySignedRelayRegisterFrame(frame []byte, now time.Time) (PeerID, [16]byte, bool) {
	if len(frame) < relayRegisterSignedSize {
		return ZeroPeerID, [16]byte{}, false
	}
	var peer PeerID
	copy(peer[:], frame[1:33])
	if peer.IsZero() {
		return ZeroPeerID, [16]byte{}, false
	}
	tsBytes := frame[33:41]
	nonce := frame[41:57]
	sig := frame[57:121]
	if !isValidRelayAuthTimestamp(tsBytes, now) {
		return ZeroPeerID, [16]byte{}, false
	}
	var msgBuf [len(relayRegSignDomain) + 32 + relayAuthTimestampSize + relayAuthNonceSize]byte
	if !ed25519.Verify(ed25519.PublicKey(peer[:]), fillRelayRegisterSignMessage(msgBuf[:], peer, tsBytes, nonce), sig) {
		return ZeroPeerID, [16]byte{}, false
	}
	return peer, relayNonceReplayKey(peer, nonce), true
}

func relayNonceReplayKey(peer PeerID, nonce []byte) [16]byte {
	var buf [len(relayNonceHashDomain) + 32 + relayAuthNonceSize]byte
	off := copy(buf[:], relayNonceHashDomain)
	off += copy(buf[off:], peer[:])
	off += copy(buf[off:], nonce)
	sum := sha256.Sum256(buf[:off])
	var key [16]byte
	copy(key[:], sum[:16])
	return key
}

type replayRingEntry struct {
	key    [16]byte
	seenNS int64
}

type relayReplayShard struct {
	mu      sync.Mutex
	maxSize int
	entries map[[16]byte]int64
	ring    []replayRingEntry
	head    int
	_       [40]byte // cache-line padding to prevent false sharing across shards
}

// relayReplayCache is a sharded, bounded, O(1)-eviction, concurrency-safe replay cache
// for relay auth tags and nonces.
type relayReplayCache struct {
	windowNS int64
	shards   [relayReplayShards]relayReplayShard
}

func newRelayReplayCache(maxSize int, window time.Duration) *relayReplayCache {
	if maxSize <= 0 {
		maxSize = defaultRelayReplayCacheMax
	}
	if window <= 0 {
		window = defaultRelayReplayWindow
	}
	shardMax := (maxSize + relayReplayShards - 1) / relayReplayShards
	if shardMax < 1 {
		shardMax = 1
	}
	c := &relayReplayCache{
		windowNS: window.Nanoseconds(),
	}
	for i := range c.shards {
		c.shards[i] = relayReplayShard{
			maxSize: shardMax,
			entries: make(map[[16]byte]int64, min(shardMax, 64)),
			ring:    make([]replayRingEntry, shardMax),
		}
	}
	return c
}

func (c *relayReplayCache) shardFor(key [16]byte) *relayReplayShard {
	idx := (key[0] ^ key[7] ^ key[15]) & (relayReplayShards - 1)
	return &c.shards[idx]
}

// CheckAndRecord returns true if key is fresh (not seen within window) and records it.
// Returns false if key is a replay within the active window.
func (c *relayReplayCache) CheckAndRecord(key [16]byte, now time.Time) bool {
	if c == nil {
		return true
	}
	nowNS := now.UnixNano()
	s := c.shardFor(key)
	s.mu.Lock()
	if seenNS, exists := s.entries[key]; exists {
		if nowNS-seenNS <= c.windowNS {
			s.mu.Unlock()
			return false
		}
	}
	if len(s.entries) >= s.maxSize {
		old := s.ring[s.head]
		if curNS, ok := s.entries[old.key]; ok && curNS == old.seenNS {
			delete(s.entries, old.key)
		}
	}
	s.ring[s.head] = replayRingEntry{key: key, seenNS: nowNS}
	s.head++
	if s.head >= s.maxSize {
		s.head = 0
	}
	s.entries[key] = nowNS
	s.mu.Unlock()
	return true
}

func (c *relayReplayCache) Purge(now time.Time) {
	if c == nil {
		return
	}
	nowNS := now.UnixNano()
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		for k, seenNS := range s.entries {
			if nowNS-seenNS > c.windowNS {
				delete(s.entries, k)
			}
		}
		s.mu.Unlock()
	}
}
