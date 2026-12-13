package tunnel

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"bot-hub/internal/mesh"
)

type TransportClass string

const (
	ClassLoopback TransportClass = "loopback"
	ClassLAN      TransportClass = "lan"
	ClassWANP2P   TransportClass = "wan_p2p"
	ClassRelay    TransportClass = "relay"
)

type PeerMeta struct {
	ClusterID      string
	HostID         string
	DeviceID       string
	PeerID         mesh.PeerID
	PublicKey      ed25519.PublicKey
	TransportClass TransportClass
	Scheme         string
}

type peerMetaCtxKey struct{}

func WithPeerMeta(ctx context.Context, meta PeerMeta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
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
	switch strings.ToLower(strings.TrimSpace(meta.Scheme)) {
	case "mesh", "tailcat", "tailscale":
		return true
	default:
		return false
	}
}

type ParsedLink struct {
	Scheme      string
	CleanLink   string
	Token       string
	MeshPeerID  *mesh.PeerID
	Addr        string
	Relay       string
	TailcatAddr string
}

func ParseAnyLink(raw string) (*ParsedLink, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("link is empty")
	}
	cleanLink, tok := ExtractTokenFromLink(trimmed)
	cleanLink = strings.TrimSpace(cleanLink)
	u, err := url.Parse(cleanLink)
	if err != nil || u.Scheme == "" {
		return nil, fmt.Errorf("invalid link %q", raw)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "mesh":
		cleanTrim := strings.TrimRight(cleanLink, "/")
		parsed, merr := ParseMeshLinkFull(cleanTrim)
		if merr != nil {
			return nil, merr
		}
		return &ParsedLink{
			Scheme:      "mesh",
			CleanLink:   cleanTrim,
			Token:       tok,
			MeshPeerID:  parsed.Peer,
			Addr:        parsed.Addr,
			Relay:       parsed.Relay,
			TailcatAddr: parsed.TailcatAddr,
		}, nil
	case "tailcat":
		addr, port, terr := ParseLink(cleanLink)
		if terr != nil {
			return nil, terr
		}
		return &ParsedLink{
			Scheme:    "tailcat",
			CleanLink: cleanLink,
			Token:     tok,
			Addr:      fmt.Sprintf("%s:%d", addr, port),
		}, nil
	case "tailscale":
		addr, serr := ParseTailscaleLink(cleanLink)
		if serr != nil {
			return nil, serr
		}
		return &ParsedLink{
			Scheme:    "tailscale",
			CleanLink: cleanLink,
			Token:     tok,
			Addr:      addr,
		}, nil
	case "http", "https":
		if strings.TrimSpace(u.Host) == "" {
			return nil, fmt.Errorf("invalid %s link host", scheme)
		}
		return &ParsedLink{
			Scheme:    scheme,
			CleanLink: strings.TrimRight(cleanLink, "/"),
			Token:     tok,
			Addr:      u.Host,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported link scheme %q", scheme)
	}
}

func ConnectMesh(ctx context.Context, rawLink string, opts MeshTransportOptions) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error) {
	cleanLink, _ := ExtractTokenFromLink(rawLink)
	cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
	if _, perr := ParseMeshLinkFull(cleanLink); perr != nil {
		return nil, nil, perr
	}
	if opts.StreamKind == 0 {
		opts.StreamKind = mesh.StreamHTTP
	}
	tr, merr := NewMeshTransport(opts)
	if merr != nil {
		return nil, nil, merr
	}
	if _, derr := tr.Node().DialTarget(ctx, cleanLink); derr != nil {
		_ = tr.Close()
		return nil, nil, derr
	}
	return tr.DialFunc(cleanLink), tr.Close, nil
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
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return ClassLAN
	}
	return ClassWANP2P
}

func ProxyConns(a, b net.Conn) {
	if a == nil || b == nil {
		if a != nil {
			_ = a.Close()
		}
		if b != nil {
			_ = b.Close()
		}
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go pipe(a, b)
	go pipe(b, a)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}
