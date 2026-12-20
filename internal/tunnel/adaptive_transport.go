package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	HeaderPebbleH2C        = "X-Pebble-H2C"
	HeaderPebbleDirectMesh = "X-Pebble-Direct-Mesh"
	HeaderPebbleAcceptGzip = "X-Pebble-Accept-Gzip"

	defaultDirectUpgradeTimeout  = 2500 * time.Millisecond
	defaultDirectUpgradeCooldown = 30 * time.Second
	defaultDirectStreamDialCap   = 3 * time.Second
)

var (
	canonicalHeaderPebbleH2C        = textproto.CanonicalMIMEHeaderKey(HeaderPebbleH2C)
	canonicalHeaderPebbleDirectMesh = textproto.CanonicalMIMEHeaderKey(HeaderPebbleDirectMesh)
)

type DirectMeshConnectFunc func(ctx context.Context, directLink string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error)

type AdaptiveTransportOptions struct {
	MaxIdleConnsPerHost    int
	IdleConnTimeout        time.Duration
	DisableH2C             bool
	AllowDirectMeshUpgrade bool
	DirectUpgradeTimeout   time.Duration
	DirectUpgradeCooldown  time.Duration
	MeshNode               func() *mesh.Node
	DirectMeshConnect      DirectMeshConnectFunc
	OnDirectUpgrade        func()
}

type adaptiveDirectState struct {
	dial func(context.Context) (net.Conn, error)
	link string
}

type AdaptiveTransport struct {
	ctx    context.Context
	cancel context.CancelFunc

	baseDial func(context.Context) (net.Conn, error)
	h1Tr     *http.Transport
	h2Tr     *http.Transport

	disableH2C      bool
	allowDirect     bool
	upgradeTimeout  time.Duration
	upgradeCooldown time.Duration
	directConnect   DirectMeshConnectFunc
	onDirectUpgrade func()

	h2cState        atomic.Int32
	directUpgraded  atomic.Bool
	directRawHeader atomic.Pointer[string]
	closedFlag      atomic.Bool
	directState     atomic.Pointer[adaptiveDirectState]

	mu            sync.Mutex
	closed        bool
	directDial    func(context.Context) (net.Conn, error)
	directClose   func() error
	directLink    string
	probingLink   string
	lastFailLink  string
	lastFailUntil time.Time
}

const (
	h2cStateUnknown int32 = iota
	h2cStateEnabled
	h2cStateDisabled
)

func NewAdaptiveTransport(baseDial func(context.Context) (net.Conn, error), opts AdaptiveTransportOptions) *AdaptiveTransport {
	maxIdlePerHost := opts.MaxIdleConnsPerHost
	if maxIdlePerHost <= 0 {
		maxIdlePerHost = 16
	}
	idleTimeout := opts.IdleConnTimeout
	if idleTimeout <= 0 {
		idleTimeout = 40 * time.Second
	}
	upgradeTimeout := opts.DirectUpgradeTimeout
	if upgradeTimeout <= 0 {
		upgradeTimeout = defaultDirectUpgradeTimeout
	}
	upgradeCooldown := opts.DirectUpgradeCooldown
	if upgradeCooldown <= 0 {
		upgradeCooldown = defaultDirectUpgradeCooldown
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &AdaptiveTransport{
		ctx:             ctx,
		cancel:          cancel,
		baseDial:        baseDial,
		disableH2C:      opts.DisableH2C,
		allowDirect:     opts.AllowDirectMeshUpgrade,
		upgradeTimeout:  upgradeTimeout,
		upgradeCooldown: upgradeCooldown,
		directConnect:   opts.DirectMeshConnect,
		onDirectUpgrade: opts.OnDirectUpgrade,
	}
	if t.directConnect == nil {
		meshNodeFn := opts.MeshNode
		t.directConnect = func(dctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
			if meshNodeFn != nil {
				if mn := meshNodeFn(); mn != nil {
					mtr, err := NewMeshTransport(MeshTransportOptions{Node: mn, OwnsNode: false, StreamKind: mesh.StreamHTTP})
					if err != nil {
						return nil, nil, err
					}
					if _, err := mtr.Node().DialTarget(dctx, directLink); err != nil {
						_ = mtr.Close()
						return nil, nil, err
					}
					return mtr.DialFunc(directLink), mtr.Close, nil
				}
			}
			return ConnectMesh(dctx, directLink, MeshTransportOptions{StreamKind: mesh.StreamHTTP, DirectDialTimeout: upgradeTimeout})
		}
	}
	dialCtx := func(dctx context.Context, _, _ string) (net.Conn, error) {
		return t.dial(dctx)
	}
	t.h1Tr = &http.Transport{
		DialContext:           dialCtx,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   maxIdlePerHost,
		IdleConnTimeout:       idleTimeout,
		ReadBufferSize:        256 * 1024,
		WriteBufferSize:       256 * 1024,
		ResponseHeaderTimeout: 0,
	}
	h2Protos := new(http.Protocols)
	h2Protos.SetUnencryptedHTTP2(true)
	t.h2Tr = &http.Transport{
		DialContext:           dialCtx,
		Protocols:             h2Protos,
		MaxConnsPerHost:       1,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       max(idleTimeout, 60*time.Second),
		ReadBufferSize:        256 * 1024,
		WriteBufferSize:       256 * 1024,
		ResponseHeaderTimeout: 0,
	}
	return t
}

func (t *AdaptiveTransport) IsDirectUpgraded() bool {
	return t.directUpgraded.Load()
}

func (t *AdaptiveTransport) IsH2CEnabled() bool {
	return t.h2cState.Load() == h2cStateEnabled
}

func isUpgradeHTTPRequest(req *http.Request) bool {
	if req == nil || len(req.Header) == 0 {
		return false
	}
	if vals := req.Header["Upgrade"]; len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
		return true
	}
	for _, v := range req.Header["Connection"] {
		for rem := v; rem != ""; {
			var tok string
			if idx := strings.IndexByte(rem, ','); idx >= 0 {
				tok, rem = rem[:idx], rem[idx+1:]
			} else {
				tok, rem = rem, ""
			}
			if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
				return true
			}
		}
	}
	return false
}

func isIdempotentRetryable(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return false
	}
	return req.Body == nil || req.Body == http.NoBody
}

func sanitizeDirectMeshLink(raw string) string {
	clean, _ := ExtractTokenFromLink(raw)
	clean = strings.TrimRight(strings.TrimSpace(clean), "/")
	if clean == "" || !mesh.IsMeshURL(clean) {
		return ""
	}
	parsed, err := ParseMeshLinkFull(clean)
	if err != nil || parsed.Peer == nil || parsed.Peer.IsZero() {
		return ""
	}
	addrs := parsed.AllAddrs()
	if len(addrs) == 0 {
		return ""
	}
	return FormatMeshLinkWithOptions(*parsed.Peer, addrs[0], mesh.PeerLinkOptions{ExtraAddrs: addrs[1:]})
}

func (t *AdaptiveTransport) dial(ctx context.Context) (net.Conn, error) {
	if t.closedFlag.Load() {
		return nil, net.ErrClosed
	}
	if st := t.directState.Load(); st != nil && st.dial != nil {
		dctx := ctx
		var cancel context.CancelFunc
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			dctx, cancel = context.WithTimeout(ctx, defaultDirectStreamDialCap)
		}
		conn, err := st.dial(dctx)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		t.demoteDirect(st.link)
	}
	return t.baseDial(ctx)
}

func (t *AdaptiveTransport) demoteDirect(failedLink string) {
	t.mu.Lock()
	var closeFn func() error
	if t.directDial != nil && (failedLink == "" || t.directLink == failedLink) {
		closeFn = t.directClose
		t.directDial = nil
		t.directClose = nil
		t.directLink = ""
		t.directState.Store(nil)
		t.directUpgraded.Store(false)
		t.directRawHeader.Store(nil)
		if failedLink != "" {
			t.lastFailLink = failedLink
			t.lastFailUntil = time.Now().Add(t.upgradeCooldown)
		}
	}
	t.mu.Unlock()
	if closeFn != nil {
		go func() { _ = closeFn() }()
	}
}

func (t *AdaptiveTransport) maybeUpgradeDirectMesh(rawHeader string) {
	if !t.allowDirect {
		return
	}
	if t.directUpgraded.Load() {
		if prev := t.directRawHeader.Load(); prev != nil && *prev == rawHeader {
			return
		}
	}
	directLink := sanitizeDirectMeshLink(rawHeader)
	if directLink == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	if t.closed || t.probingLink == directLink {
		t.mu.Unlock()
		return
	}
	if t.directLink == directLink {
		hdr := rawHeader
		t.directRawHeader.Store(&hdr)
		t.mu.Unlock()
		return
	}
	if t.lastFailLink == directLink && now.Before(t.lastFailUntil) {
		t.mu.Unlock()
		return
	}
	t.probingLink = directLink
	t.mu.Unlock()

	go func() {
		probeCtx, probeCancel := context.WithTimeout(t.ctx, t.upgradeTimeout)
		defer probeCancel()
		dialFn, closeFn, err := t.directConnect(probeCtx, directLink)
		if err != nil {
			t.mu.Lock()
			if t.probingLink == directLink {
				t.probingLink = ""
			}
			t.lastFailLink = directLink
			t.lastFailUntil = time.Now().Add(t.upgradeCooldown)
			t.mu.Unlock()
			return
		}
		var oldClose func() error
		t.mu.Lock()
		if t.probingLink == directLink {
			t.probingLink = ""
		}
		if t.closed {
			t.mu.Unlock()
			if closeFn != nil {
				_ = closeFn()
			}
			return
		}
		oldClose = t.directClose
		t.directDial = dialFn
		t.directClose = closeFn
		t.directLink = directLink
		t.directState.Store(&adaptiveDirectState{dial: dialFn, link: directLink})
		t.directUpgraded.Store(true)
		hdr := rawHeader
		t.directRawHeader.Store(&hdr)
		t.lastFailLink = ""
		t.lastFailUntil = time.Time{}
		t.mu.Unlock()
		if oldClose != nil {
			_ = oldClose()
		}
		t.h1Tr.CloseIdleConnections()
		t.h2Tr.CloseIdleConnections()
		log.Printf("[adaptive-transport] upgraded tunnel to direct mesh QUIC")
		if t.onDirectUpgrade != nil {
			go t.onDirectUpgrade()
		}
	}()
}

func (t *AdaptiveTransport) observeResponse(resp *http.Response) {
	if resp == nil || len(resp.Header) == 0 {
		return
	}
	if !t.disableH2C {
		if vals := resp.Header[canonicalHeaderPebbleH2C]; len(vals) > 0 && strings.TrimSpace(vals[0]) == "1" {
			t.h2cState.CompareAndSwap(h2cStateUnknown, h2cStateEnabled)
		}
	}
	if t.allowDirect {
		if vals := resp.Header[canonicalHeaderPebbleDirectMesh]; len(vals) > 0 {
			if link := strings.TrimSpace(vals[0]); link != "" {
				t.maybeUpgradeDirectMesh(link)
			}
		}
	}
}

func (t *AdaptiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if isUpgradeHTTPRequest(req) {
		return t.h1Tr.RoundTrip(req)
	}
	usedDirect := t.IsDirectUpgraded()
	// Mesh QUIC already provides native, zero-HoL-blocking stream multiplexing;
	// layering HTTP/2 (MaxConnsPerHost: 1) over a single QUIC stream reintroduces
	// head-of-line blocking and prevents per-request write deadlines from isolating
	// stalled sync/git transfers.
	useH2C := !t.disableH2C && !usedDirect && t.h2cState.Load() == h2cStateEnabled
	tr := t.h1Tr
	if useH2C {
		tr = t.h2Tr
	}
	resp, err := tr.RoundTrip(req)
	if err == nil {
		t.observeResponse(resp)
		return resp, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || req.Context().Err() != nil {
		return nil, err
	}
	if usedDirect {
		t.demoteDirect("")
		t.h1Tr.CloseIdleConnections()
		t.h2Tr.CloseIdleConnections()
		if isIdempotentRetryable(req) {
			retryTr := t.h1Tr
			if !t.disableH2C && !t.IsDirectUpgraded() && t.h2cState.Load() == h2cStateEnabled {
				retryTr = t.h2Tr
			}
			if r2, e2 := retryTr.RoundTrip(req); e2 == nil {
				t.observeResponse(r2)
				return r2, nil
			} else if useH2C {
				t.h2cState.Store(h2cStateDisabled)
				if r3, e3 := t.h1Tr.RoundTrip(req); e3 == nil {
					t.observeResponse(r3)
					return r3, nil
				}
			}
		}
		return nil, err
	}
	if useH2C {
		t.h2cState.Store(h2cStateDisabled)
		if isIdempotentRetryable(req) {
			if r2, e2 := t.h1Tr.RoundTrip(req); e2 == nil {
				t.observeResponse(r2)
				return r2, nil
			}
		}
	}
	return nil, err
}

func (t *AdaptiveTransport) CloseIdleConnections() {
	t.h1Tr.CloseIdleConnections()
	t.h2Tr.CloseIdleConnections()
}

func (t *AdaptiveTransport) Close() error {
	t.cancel()
	t.mu.Lock()
	t.closed = true
	t.closedFlag.Store(true)
	closeFn := t.directClose
	t.directDial = nil
	t.directClose = nil
	t.directLink = ""
	t.directState.Store(nil)
	t.directUpgraded.Store(false)
	t.directRawHeader.Store(nil)
	t.mu.Unlock()
	t.h1Tr.CloseIdleConnections()
	t.h2Tr.CloseIdleConnections()
	if closeFn != nil {
		return closeFn()
	}
	return nil
}
