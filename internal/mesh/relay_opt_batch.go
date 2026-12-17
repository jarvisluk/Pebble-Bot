package mesh

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"hash"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
)

const (
	// Backward-compatible coalesced batch frame types (negotiated via X-Pebble-Relay-Caps: batch-v1).
	// relayTypeForwardBatch: [0x08][src:32] + 1..N of [dst:32][len:u16be][payload:len]
	relayTypeForwardBatch byte = 0x08
	// relayTypeDeliverBatch: [0x09] + 1..N of [src:32][len:u16be][payload:len]
	relayTypeDeliverBatch byte = 0x09
	// Transparent UDP relay fragmentation for MTU-constrained / blackhole paths (e.g. 1200B IP MTU, 1280B TUN).
	// relayTypeForwardFrag:     [0x0A][src:32][dst:32][msgID:u32be][fragIdx:u8][fragTotal:u8][chunkLen:u16be][chunk...]
	// relayTypeForwardFragAuth: [0x0B][src:32][dst:32][ts:8][msgID:u32be][fragIdx:u8][fragTotal:u8][chunkLen:u16be][chunk...][hmac:16]
	// relayTypeDeliverFrag:     [0x0C][src:32][msgID:u32be][fragIdx:u8][fragTotal:u8][chunkLen:u16be][chunk...]
	relayTypeForwardFrag     byte = 0x0A
	relayTypeForwardFragAuth byte = 0x0B
	relayTypeDeliverFrag     byte = 0x0C

	udpRelayFragMetaSize     = 8 // msgID(4) + fragIdx(1) + fragTotal(1) + chunkLen(2)
	udpRelayMaxSinglePayload = 650 // even if Tailscale UDP GRO coalesces a 650B single frame with a 432B frag, total IP length <= 1182B < 1200B MTU blackhole
	udpRelayMaxFragChunk     = 450 // 3 strictly ascending frags for 1200B QUIC packets => GRO-proof & <=910B IP even if tail-coalesced
	udpRelayMaxFrags         = 16

	relayCapsHeader   = "X-Pebble-Relay-Caps"
	relayCapBatchV1   = "batch-v1"
	relayStripeHeader = "X-Pebble-Relay-Stripe"

	relayMaxBatchFrames    = 64
	relayMaxBatchBytes     = 64 << 10
	relayWSSBatchReadLimit = 256 << 10
	relayMaxStripes        = 8
)

// defaultWSSClientSessionCache enables TLS 1.3 session resumption across WSS relay dials & reconnects.
var defaultWSSClientSessionCache = tls.NewLRUClientSessionCache(128)

// wssBatchBufPool pools reusable 64 KiB+ buffers for coalesced WebSocket frames.
var wssBatchBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, relayMaxBatchBytes+4096)
		return &b
	},
}

// relaySmallBufPool pools 2048-byte buffers for standard QUIC/MTU-sized datagrams (<=1500B).
const relaySmallBufSize = 2048

var relaySmallBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, relaySmallBufSize)
		return &b
	},
}

func getRelayBuf(size int) (*[]byte, []byte) {
	if size <= relaySmallBufSize {
		p := relaySmallBufPool.Get().(*[]byte)
		return p, (*p)[:size]
	}
	if size <= maxUDPPacketSize {
		p := relayPacketBufPool.Get().(*[]byte)
		return p, (*p)[:size]
	}
	b := make([]byte, size)
	return nil, b
}

func putRelayBuf(p *[]byte) {
	if p == nil {
		return
	}
	if cap(*p) == relaySmallBufSize {
		relaySmallBufPool.Put(p)
		return
	}
	if cap(*p) == maxUDPPacketSize {
		relayPacketBufPool.Put(p)
	}
}

type pooledHMAC struct {
	mac    hash.Hash
	sumBuf [sha256.Size]byte
}

// relayHMACPool pools initialized HMAC-SHA256 hash.Hash instances + scratch sum buffers
// for a fixed key, achieving 0 heap allocations per tag write/verify.
type relayHMACPool struct {
	pool sync.Pool
}

func newRelayHMACPool(key []byte) *relayHMACPool {
	keyCopy := append([]byte(nil), key...)
	return &relayHMACPool{
		pool: sync.Pool{
			New: func() any {
				return &pooledHMAC{mac: hmac.New(sha256.New, keyCopy)}
			},
		},
	}
}

func (p *relayHMACPool) writeTag(dst, body []byte) {
	h := p.pool.Get().(*pooledHMAC)
	h.mac.Reset()
	_, _ = h.mac.Write(body)
	sum := h.mac.Sum(h.sumBuf[:0])
	copy(dst[:relayAuthTagSize], sum[:relayAuthTagSize])
	p.pool.Put(h)
}

func (p *relayHMACPool) verifyTag(body, tag []byte) bool {
	if len(tag) != relayAuthTagSize {
		return false
	}
	h := p.pool.Get().(*pooledHMAC)
	h.mac.Reset()
	_, _ = h.mac.Write(body)
	sum := h.mac.Sum(h.sumBuf[:0])
	ok := hmac.Equal(tag, sum[:relayAuthTagSize])
	p.pool.Put(h)
	return ok
}

// relayAddrIPKey16 extracts a canonical 16-byte IP key without allocating any strings.
func relayAddrIPKey16(ap netip.AddrPort) ([16]byte, bool) {
	if !ap.IsValid() {
		return [16]byte{}, false
	}
	return ap.Addr().Unmap().As16(), true
}

func relayNetAddrIPKey16(addr net.Addr) ([16]byte, bool) {
	if addr == nil {
		return [16]byte{}, false
	}
	if ua, ok := addr.(*net.UDPAddr); ok && ua.IP != nil {
		if a, ok := netip.AddrFromSlice(ua.IP); ok {
			return a.Unmap().As16(), true
		}
	}
	if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		if a, err := netip.ParseAddr(host); err == nil {
			return a.Unmap().As16(), true
		}
	}
	return [16]byte{}, false
}

func relayNetAddrEqual(a, b net.Addr) bool {
	if a == nil || b == nil {
		return a == b
	}
	if ua, ok := a.(*net.UDPAddr); ok {
		if ub, ok := b.(*net.UDPAddr); ok {
			return ua.Port == ub.Port && ua.Zone == ub.Zone && ua.IP.Equal(ub.IP)
		}
	}
	return a.String() == b.String()
}

func hasRelayCap(headerVal, capName string) bool {
	if headerVal == "" {
		return false
	}
	for _, part := range strings.Split(headerVal, ",") {
		if strings.EqualFold(strings.TrimSpace(part), capName) {
			return true
		}
	}
	return false
}

func appendForwardBatchHeader(dst []byte, src PeerID) []byte {
	dst = append(dst, relayTypeForwardBatch)
	dst = append(dst, src[:]...)
	return dst
}

func appendForwardBatchEntry(dst []byte, target PeerID, payload []byte) []byte {
	dst = append(dst, target[:]...)
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(payload)))
	dst = append(dst, lenBuf[:]...)
	dst = append(dst, payload...)
	return dst
}

func appendDeliverBatchEntry(dst []byte, src PeerID, payload []byte) []byte {
	dst = append(dst, src[:]...)
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(payload)))
	dst = append(dst, lenBuf[:]...)
	dst = append(dst, payload...)
	return dst
}

// readWSSMessageInto reads a full WebSocket message from r into dst (reusing dst's backing array
// when it fits) to avoid per-frame io.ReadAll heap allocations.
func readWSSMessageInto(r io.Reader, dst []byte, maxBytes int) ([]byte, error) {
	if cap(dst) == 0 {
		dst = make([]byte, 0, 4096)
	}
	buf := dst[:cap(dst)]
	n := 0
	for {
		if n == len(buf) {
			if maxBytes > 0 && len(buf) >= maxBytes {
				var extra [1]byte
				en, err := r.Read(extra[:])
				if en > 0 {
					return nil, io.ErrShortBuffer
				}
				if err == io.EOF {
					return buf[:n], nil
				}
				return nil, err
			}
			newCap := len(buf) * 2
			if newCap < 4096 {
				newCap = 4096
			}
			if maxBytes > 0 && newCap > maxBytes {
				newCap = maxBytes
			}
			grown := make([]byte, newCap)
			copy(grown, buf[:n])
			buf = grown
		}
		nr, err := r.Read(buf[n:])
		n += nr
		if err != nil {
			if err == io.EOF {
				return buf[:n], nil
			}
			return nil, err
		}
	}
}

func tuneTCPSocketBuffers(tc *net.TCPConn) {
	if tc == nil {
		return
	}
	_ = tc.SetNoDelay(true)
	for _, sz := range []int{1 << 20, 512 << 10, 256 << 10} {
		if tc.SetReadBuffer(sz) == nil {
			break
		}
	}
	for _, sz := range []int{1 << 20, 512 << 10, 256 << 10} {
		if tc.SetWriteBuffer(sz) == nil {
			break
		}
	}
}
