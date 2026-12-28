package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

type TransportClass string

const ClassLoopback, ClassLAN, ClassTailscale, ClassWANP2P, ClassRelay TransportClass = "loopback", "lan", "tailscale", "wan_p2p", "relay"

type PeerMeta struct {
	ClusterID, HostID, DeviceID string
	PeerID                      mesh.PeerID
	PublicKey                   ed25519.PublicKey
	TransportClass              TransportClass
	Scheme                      string
	ViaUnderlay                 bool
}
type peerMetaCtxKey struct{}

func WithPeerMeta(ctx context.Context, meta PeerMeta) context.Context {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	return context.WithValue(ctx, peerMetaCtxKey{}, meta)
}
func PeerMetaFromContext(ctx context.Context) (PeerMeta, bool) {
	if ctx == nil {
		return PeerMeta{}, false
	}
	meta, ok := ctx.Value(peerMetaCtxKey{}).(PeerMeta)
	return meta, ok
}
func ViaTunnel(r *http.Request) bool {
	if r == nil {
		return false
	}
	meta, ok := PeerMetaFromContext(r.Context())
	if !ok {
		return false
	}
	s := strings.TrimSpace(meta.Scheme)
	return strings.EqualFold(s, "mesh") || strings.EqualFold(s, "tailcat") || strings.EqualFold(s, "tailscale")
}

type ParsedLink struct {
	Scheme, CleanLink, Token string
	MeshPeerID               *mesh.PeerID
	Addr, Relay, TailcatAddr string
	Endpoints                []mesh.EndpointRecord
}

func ParseAnyLink(raw string) (*ParsedLink, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("link is empty")
	}
	cleanLink, tok := ExtractTokenFromLink(trimmed)
	cleanLink = strings.TrimSpace(cleanLink)
	if mesh.IsMeshURL(cleanLink) {
		cleanTrim := strings.TrimRight(cleanLink, "/")
		parsed, merr := mesh.ParseMeshEndpoints(cleanTrim)
		if merr != nil {
			return nil, merr
		}
		return &ParsedLink{Scheme: "mesh", CleanLink: cleanTrim, Token: tok, MeshPeerID: parsed.Peer, Addr: parsed.PrimaryAddr, Relay: parsed.Relay, TailcatAddr: parsed.TailcatAddr, Endpoints: parsed.Endpoints}, nil
	}
	u, err := url.Parse(cleanLink)
	if err != nil || u.Scheme == "" {
		return nil, fmt.Errorf("invalid link %q", raw)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "tailcat":
		addr, port, terr := ParseLink(cleanLink)
		if terr != nil {
			return nil, terr
		}
		return &ParsedLink{Scheme: "tailcat", CleanLink: cleanLink, Token: tok, Addr: fmt.Sprintf("%s:%d", addr, port)}, nil
	case "tailscale":
		addr, serr := ParseTailscaleLink(cleanLink)
		if serr != nil {
			return nil, serr
		}
		return &ParsedLink{Scheme: "tailscale", CleanLink: cleanLink, Token: tok, Addr: addr}, nil
	case "http", "https":
		if strings.TrimSpace(u.Host) == "" {
			return nil, fmt.Errorf("invalid %s link host", scheme)
		}
		return &ParsedLink{Scheme: scheme, CleanLink: strings.TrimRight(cleanLink, "/"), Token: tok, Addr: u.Host}, nil
	default:
		return nil, fmt.Errorf("unsupported link scheme %q", scheme)
	}
}
func isPrivateNonLoopbackAddr(raw string) bool {
	h, _, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(strings.Trim(h, "[]"))
	return err == nil && addr.IsPrivate() && !addr.IsLoopback()
}
func ConnectMesh(ctx context.Context, rawLink string, opts MeshTransportOptions) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error) {
	cleanLink, _ := ExtractTokenFromLink(rawLink)
	cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
	parsedEp, epErr := mesh.ParseMeshEndpoints(cleanLink)
	if epErr != nil {
		return nil, nil, epErr
	}
	if len(parsedEp.Endpoints) > 0 {
		return ConnectMultiProtocol(ctx, rawLink, MultiProtocolOptions{
			MeshTransportOptions: opts,
			OuterTLSConfig:       opts.OuterTLSConfig,
		})
	}
	parsed, perr := ParseMeshLinkFull(cleanLink)
	if perr != nil {
		return nil, nil, perr
	}
	zzIf(opts.StreamKind == 0, func() { opts.StreamKind = mesh.StreamHTTP })
	tr, merr := NewMeshTransport(opts)
	if merr != nil {
		return nil, nil, merr
	}
	// When dialing a private LAN mesh target, race a staggered parallel mDNS lookup (80ms head-start)
	// so a stale DHCP IP recovers immediately instead of waiting for DialTarget's full timeout.
	if parsed.Peer != nil && !parsed.Peer.IsZero() && isPrivateNonLoopbackAddr(parsed.Addr) {
		raceCtx, raceCancel := context.WithCancel(ctx)
		defer raceCancel()
		errCh := make(chan error, 2)
		go func() {
			_, derr := tr.Node().DialTarget(raceCtx, cleanLink)
			errCh <- derr
		}()
		go func() {
			timer := time.NewTimer(80 * time.Millisecond)
			select {
			case <-timer.C:
			case <-raceCtx.Done():
				timer.Stop()
				errCh <- raceCtx.Err()
				return
			}
			lanPeers, berr := mesh.BrowseLANPeers(raceCtx, 450*time.Millisecond, tr.PeerID().String())
			if berr != nil || len(lanPeers) == 0 {
				errCh <- errors.New("mdns no matching lan peer")
				return
			}
			want := parsed.Peer.String()
			for _, lp := range lanPeers {
				if strings.EqualFold(strings.TrimSpace(lp.PeerID), want) && len(lp.Addrs) > 0 {
					tr.Node().AddPeer(*parsed.Peer, lp.Addrs...)
					_, rerr := tr.Node().DialPeer(raceCtx, *parsed.Peer)
					errCh <- rerr
					return
				}
			}
			errCh <- errors.New("mdns peer not found")
		}()
		var firstErr error
		won := false
		for range 2 {
			rerr := <-errCh
			if rerr == nil {
				won = true
				raceCancel()
				break
			}
			if firstErr == nil {
				firstErr = rerr
			}
		}
		if !won {
			_ = tr.Close()
			return nil, nil, firstErr
		}
	} else if _, derr := tr.Node().DialTarget(ctx, cleanLink); derr != nil {
		_ = tr.Close()
		return nil, nil, derr
	}
	return tr.DialFunc(cleanLink), tr.Close, nil
}
func IsMeshUnderlayAddr(addr net.Addr) bool {
	for addr != nil {
		if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
			addr = mpa.Underlying
			continue
		}
		break
	}
	switch a := addr.(type) {
	case mesh.UnderlayAddr, mesh.RelayAddr, *mesh.RelayAddr:
		return true
	case *mesh.UnderlayAddr:
		return a != nil
	default:
		return false
	}
}
func ClassifyMeshRemoteAddr(addr net.Addr) TransportClass {
	for addr != nil {
		if mpa, ok := addr.(mesh.MeshPeerAddr); ok {
			addr = mpa.Underlying
			continue
		}
		break
	}
	if addr == nil {
		return ClassWANP2P
	}
	switch a := addr.(type) {
	case mesh.RelayAddr, *mesh.RelayAddr:
		return ClassRelay
	case mesh.UnderlayAddr:
		switch a.Underlay {
		case TailcatUnderlayKind, TailcatServerUnderlayName, TailcatClientUnderlayName:
			return ClassWANP2P
		default:
			return ClassRelay
		}
	case *mesh.UnderlayAddr:
		if a == nil {
			return ClassRelay
		}
		switch a.Underlay {
		case TailcatUnderlayKind, TailcatServerUnderlayName, TailcatClientUnderlayName:
			return ClassWANP2P
		default:
			return ClassRelay
		}
	}
	var ip net.IP
	switch a := addr.(type) {
	case *net.UDPAddr:
		ip = a.IP
	case *net.TCPAddr:
		ip = a.IP
	default:
		host := strings.TrimSpace(addr.String())
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip = net.ParseIP(strings.Trim(host, "[]"))
	}
	if ip == nil {
		return ClassWANP2P
	}
	if ip.IsLoopback() {
		return ClassLoopback
	}
	if mesh.IsCGNATIP(ip) {
		return ClassTailscale
	}
	return zzPick(ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || mesh.IsLocalSubnetIP(ip), ClassLAN, ClassWANP2P)
}
var proxyCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 256*1024)
		return &b
	},
}

func ProxyConns(a, b net.Conn) {
	if a == nil || b == nil {
		zzIf(a != nil, func() { _ = a.Close() })
		zzIf(b != nil, func() { _ = b.Close() })
		return
	}
	done := make(chan struct{})
	pipe := func(dst, src net.Conn) {
		bp := proxyCopyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(dst, src, *bp)
		proxyCopyBufPool.Put(bp)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go func() {
		defer close(done)
		pipe(a, b)
	}()
	pipe(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
}
