package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"fmt"
	"github.com/tailscale/tailcat"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"time"
)

const MeshTailcatUDPPort uint16 = 4433
const TailcatUnderlayKind, TailcatServerUnderlayName, TailcatClientUnderlayName, tailcatRecvQueueSize = "tailcat", "tailcat-in", "tailcat-out", 4096
const tailcatServerStatusCacheTTL = 250 * time.Millisecond

var (
	_ mesh.UnderlayPathInspector = (*tailcatServerUnderlay)(nil)
	_ mesh.UnderlayPathInspector = (*tailcatClientUnderlay)(nil)
)

func isTailcatBenchmarkTUNIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 198 && (ip4[1]&0xFE) == 18
}

func tailcatPathInfoFromDirectAddr(rawAddr string, rtt time.Duration) mesh.UnderlayPathInfo {
	addr := strings.TrimSpace(rawAddr)
	kind := mesh.UnderlayPathDirect
	host := addr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	if ip := net.ParseIP(host); ip != nil {
		if isTailcatBenchmarkTUNIP(ip) {
			return mesh.UnderlayPathInfo{Kind: mesh.UnderlayPathUnknown, RTT: rtt}
		}
		if mesh.IsLANIP(ip) {
			kind = mesh.UnderlayPathLAN
		}
	}
	return mesh.UnderlayPathInfo{
		Kind:       kind,
		DirectAddr: addr,
		RTT:        rtt,
	}
}

func tailcatDERPRelayName(regionCode string, regionID tailcfg.DERPRegionID, peerRelay string) string {
	if code := strings.ToLower(strings.TrimSpace(regionCode)); code != "" {
		return "derp-" + code
	}
	if regionID > 0 {
		return fmt.Sprintf("derp-%d", regionID)
	}
	return strings.TrimSpace(peerRelay)
}

func tailcatPathInfoFromPeerStatus(ps *ipnstate.PeerStatus) (mesh.UnderlayPathInfo, bool) {
	if ps == nil {
		return mesh.UnderlayPathInfo{}, false
	}
	peerRelay := strings.TrimSpace(ps.PeerRelay)
	if curAddr := strings.TrimSpace(ps.CurAddr); curAddr != "" && peerRelay == "" {
		return tailcatPathInfoFromDirectAddr(curAddr, 0), true
	}
	return mesh.UnderlayPathInfo{
		Kind:      mesh.UnderlayPathRelay,
		RelayName: tailcatDERPRelayName(ps.Relay, 0, peerRelay),
	}, true
}

func tailcatPathInfoFromDiscoPing(res *ipnstate.PingResult) (mesh.UnderlayPathInfo, bool) {
	if res == nil || strings.TrimSpace(res.Err) != "" {
		return mesh.UnderlayPathInfo{}, false
	}
	var rtt time.Duration
	if res.LatencySeconds > 0 {
		rtt = time.Duration(res.LatencySeconds * float64(time.Second))
	}
	peerRelay := strings.TrimSpace(res.PeerRelay)
	if ep := strings.TrimSpace(res.Endpoint); ep != "" && res.DERPRegionID == 0 && peerRelay == "" {
		return tailcatPathInfoFromDirectAddr(ep, rtt), true
	}
	if res.DERPRegionID != 0 || strings.TrimSpace(res.DERPRegionCode) != "" || peerRelay != "" {
		return mesh.UnderlayPathInfo{
			Kind:      mesh.UnderlayPathRelay,
			RelayName: tailcatDERPRelayName(res.DERPRegionCode, res.DERPRegionID, peerRelay),
			RTT:       rtt,
		}, true
	}
	return mesh.UnderlayPathInfo{}, false
}

type tailcatUnderlayPacket struct {
	addr mesh.UnderlayAddr
	data []byte
}
type tailcatServerFlow struct {
	conn    net.Conn
	writeMu sync.Mutex
}
type tailcatServerUnderlay struct {
	srv             *tailcat.Server
	ln              net.Listener
	ctx             context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	closeOnce       sync.Once
	closedFlag      atomic.Bool
	seq             atomic.Uint64
	recvCh          chan tailcatUnderlayPacket
	flowsSnap       atomic.Pointer[map[string]*tailcatServerFlow]
	mu              sync.RWMutex
	flows           map[string]*tailcatServerFlow
	statusMu        sync.Mutex
	statusVal       *ipnstate.Status
	statusAt        time.Time
	inspectStatusFn func(remote net.Addr) (*ipnstate.PeerStatus, bool)
}

func (u *tailcatServerUnderlay) publishFlowsLocked() {
	cp := make(map[string]*tailcatServerFlow, len(u.flows))
	for k, v := range u.flows {
		cp[k] = v
	}
	u.flowsSnap.Store(&cp)
}

func newTailcatServerUnderlay(srv *tailcat.Server, ln net.Listener) *tailcatServerUnderlay {
	ctx, cancel := context.WithCancel(context.Background())
	u := &tailcatServerUnderlay{srv: srv, ln: ln, ctx: ctx, cancel: cancel, recvCh: make(chan tailcatUnderlayPacket, tailcatRecvQueueSize), flows: make(map[string]*tailcatServerFlow)}
	u.wg.Add(1)
	go u.acceptLoop()
	return u
}
func (u *tailcatServerUnderlay) Name() string       { return TailcatServerUnderlayName }
func (u *tailcatServerUnderlay) MaxPacketSize() int { return tailcat.MaxUDPPayload }
func (u *tailcatServerUnderlay) peerStatus(remote net.Addr) (*ipnstate.PeerStatus, bool) {
	if u == nil || remote == nil {
		return nil, false
	}
	if u.inspectStatusFn != nil {
		return u.inspectStatusFn(remote)
	}
	if u.srv == nil {
		return nil, false
	}
	peerKey, ok := u.srv.PeerKey(remote)
	if !ok || peerKey.IsZero() {
		return nil, false
	}
	now := time.Now()
	u.statusMu.Lock()
	st := u.statusVal
	if st == nil || now.Sub(u.statusAt) >= tailcatServerStatusCacheTTL {
		st = u.srv.Status()
		u.statusVal = st
		u.statusAt = now
	}
	u.statusMu.Unlock()
	if st == nil || st.Peer == nil {
		return nil, false
	}
	ps := st.Peer[peerKey]
	if ps == nil {
		return nil, false
	}
	return ps, true
}
func (u *tailcatServerUnderlay) InspectPath(addr mesh.UnderlayAddr) (mesh.UnderlayPathInfo, bool) {
	if u == nil || u.closedFlag.Load() {
		return mesh.UnderlayPathInfo{}, false
	}
	var flow *tailcatServerFlow
	if snap := u.flowsSnap.Load(); snap != nil {
		flow = (*snap)[addr.Key]
	}
	if flow == nil || flow.conn == nil {
		return mesh.UnderlayPathInfo{}, false
	}
	ps, ok := u.peerStatus(flow.conn.RemoteAddr())
	if !ok {
		return mesh.UnderlayPathInfo{}, false
	}
	return tailcatPathInfoFromPeerStatus(ps)
}
func formatFlowKey(prefix string, seq uint64) string {
	return prefix + strconv.FormatUint(seq, 10)
}

func (u *tailcatServerUnderlay) acceptLoop() {
	defer u.wg.Done()
	for {
		c, err := u.ln.Accept()
		if err != nil {
			return
		}
		key, flow := formatFlowKey("in-", u.seq.Add(1)), &tailcatServerFlow{conn: c}
		u.mu.Lock()
		if u.ctx.Err() != nil {
			u.mu.Unlock()
			_ = c.Close()
			return
		}
		u.flows[key] = flow
		u.publishFlowsLocked()
		u.mu.Unlock()
		u.wg.Add(1)
		go u.readFlow(key, flow)
	}
}
func (u *tailcatServerUnderlay) readFlow(key string, flow *tailcatServerFlow) {
	defer u.wg.Done()
	defer func() {
		u.mu.Lock()
		if cur := u.flows[key]; cur == flow {
			delete(u.flows, key)
			u.publishFlowsLocked()
		}
		u.mu.Unlock()
		_ = flow.conn.Close()
	}()
	const readSlabSize = 64 * 1024
	buf, srcAddr := make([]byte, tailcat.MaxUDPPayload+256), mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: key}
	var slab []byte
	for {
		n, err := flow.conn.Read(buf)
		if err != nil {
			return
		}
		if n <= 0 {
			continue
		}
		if len(u.recvCh) >= cap(u.recvCh) {
			continue
		}
		if len(slab) < n {
			slabCap := readSlabSize
			if n > slabCap {
				slabCap = n
			}
			slab = make([]byte, slabCap)
		}
		pkt := slab[:n:n]
		slab = slab[n:]
		copy(pkt, buf[:n])
		select {
		case u.recvCh <- tailcatUnderlayPacket{addr: srcAddr, data: pkt}:
		case <-u.ctx.Done():
			return
		default:
		}
	}
}
func (u *tailcatServerUnderlay) Send(ctx context.Context, addr mesh.UnderlayAddr, payload []byte) error {
	if u.closedFlag.Load() {
		return net.ErrClosed
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if len(payload) > tailcat.MaxUDPPayload {
		return fmt.Errorf("tailcat udp payload %d exceeds %d", len(payload), tailcat.MaxUDPPayload)
	}
	var flow *tailcatServerFlow
	if snap := u.flowsSnap.Load(); snap != nil {
		flow = (*snap)[addr.Key]
	}
	if flow == nil {
		return errors.New("tailcat server flow closed")
	}
	flow.writeMu.Lock()
	defer flow.writeMu.Unlock()
	hasDeadline := false
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			hasDeadline = true
			_ = flow.conn.SetWriteDeadline(dl)
		}
	}
	n, err := flow.conn.Write(payload)
	if hasDeadline {
		_ = flow.conn.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		return err
	}
	if n != len(payload) {
		return io.ErrShortWrite
	}
	return nil
}
func (u *tailcatServerUnderlay) Receive(ctx context.Context) (mesh.UnderlayAddr, []byte, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	select {
	case pkt := <-u.recvCh:
		return pkt.addr, pkt.data, nil
	case <-u.ctx.Done():
		return mesh.UnderlayAddr{}, nil, net.ErrClosed
	case <-ctx.Done():
		return mesh.UnderlayAddr{}, nil, ctx.Err()
	}
}
func (u *tailcatServerUnderlay) Close() error {
	var firstErr error
	u.closeOnce.Do(func() {
		u.closedFlag.Store(true)
		u.cancel()
		if u.ln != nil {
			if err := u.ln.Close(); err != nil {
				firstErr = err
			}
		}
		u.mu.Lock()
		flows := make([]*tailcatServerFlow, 0, len(u.flows))
		for k, f := range u.flows {
			flows = append(flows, f)
			delete(u.flows, k)
		}
		u.flowsSnap.Store(nil)
		u.mu.Unlock()
		for _, f := range flows {
			if err := f.conn.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		u.wg.Wait()
	})
	return firstErr
}
func AttachTailcatMeshUnderlay(ctx context.Context, srv *tailcat.Server, tcAddr string, node *mesh.Node) (func(), error) {
	if srv == nil {
		return nil, errors.New("tailcat server is nil")
	}
	if node == nil {
		return nil, errors.New("mesh node is nil")
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	udpLn, err := srv.Listen(ctx, "udp", fmt.Sprintf(":%d", MeshTailcatUDPPort))
	if err != nil {
		return nil, fmt.Errorf("tailcat listen udp %d: %w", MeshTailcatUDPPort, err)
	}
	addr := strings.TrimSpace(tcAddr)
	if addr == "" {
		resolved, rerr := srv.TailcatAddr().Resolve(ctx)
		if rerr != nil {
			_ = udpLn.Close()
			return nil, fmt.Errorf("resolve tailcat mesh addr: %w", rerr)
		}
		addr = strings.TrimSpace(string(resolved))
	}
	underlay := newTailcatServerUnderlay(srv, udpLn)
	node.MagicConn().SetUnderlay(underlay)
	node.SetAdvertisedTailcatAddr(addr)
	var detachOnce sync.Once
	return func() {
		detachOnce.Do(func() {
			node.MagicConn().RemoveUnderlay(TailcatServerUnderlayName)
			zzIf(node.AdvertisedTailcatAddr() == addr, func() { node.SetAdvertisedTailcatAddr("") })
		})
	}, nil
}
func (h *TailcatHandle) AttachMesh(ctx context.Context, node *mesh.Node) error {
	if h == nil {
		return errors.New("tailcat handle is nil")
	}
	if node == nil {
		return errors.New("mesh node is nil")
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return net.ErrClosed
	}
	if h.meshNode == node && h.detachMesh != nil {
		h.mu.Unlock()
		return nil
	}
	srv, addr := h.srv, h.Addr
	h.mu.Unlock()
	detach, err := AttachTailcatMeshUnderlay(ctx, srv, addr, node)
	if err != nil {
		return err
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		detach()
		return net.ErrClosed
	}
	prevDetach := h.detachMesh
	h.meshNode, h.detachMesh = node, detach
	h.mu.Unlock()
	zzIf(prevDetach != nil, func() { prevDetach() })
	return nil
}
func (h *TailcatHandle) DetachMesh() {
	if h == nil {
		return
	}
	h.mu.Lock()
	detach := h.detachMesh
	h.detachMesh, h.meshNode = nil, nil
	h.mu.Unlock()
	zzIf(detach != nil, func() { detach() })
}

type tailcatClientFlow struct {
	client                 *tailcat.Client
	conn                   tailcat.ConnPacketConn
	cancel                 context.CancelFunc
	discoDone              chan struct{}
	closeClientOnFlowClose bool
	pathInfo               atomic.Pointer[mesh.UnderlayPathInfo]
	writeMu                sync.Mutex
	closeOnce              sync.Once
}

func (f *tailcatClientFlow) setPathInfo(info mesh.UnderlayPathInfo) {
	cp := info
	f.pathInfo.Store(&cp)
}

func (f *tailcatClientFlow) currentPathInfo() (mesh.UnderlayPathInfo, bool) {
	if f == nil {
		return mesh.UnderlayPathInfo{}, false
	}
	if p := f.pathInfo.Load(); p != nil {
		return *p, true
	}
	return mesh.UnderlayPathInfo{}, false
}

func (f *tailcatClientFlow) close() {
	f.closeOnce.Do(func() {
		zzIf(f.cancel != nil, func() { f.cancel() })
		zzIf(f.conn != nil, func() { _ = f.conn.Close() })
		zzIf(f.discoDone != nil, func() { <-f.discoDone })
		zzIf(f.closeClientOnFlowClose && f.client != nil, func() { _ = f.client.Close() })
	})
}

type tailcatFlowDialFunc func(ctx context.Context, cli *tailcat.Client, tcAddr tailcat.Addr, port uint16) (*tailcat.Client, tailcat.ConnPacketConn, error)

func defaultTailcatFlowDial(ctx context.Context, cli *tailcat.Client, tcAddr tailcat.Addr, port uint16) (*tailcat.Client, tailcat.ConnPacketConn, error) {
	if cli == nil {
		cli = &tailcat.Client{Server: tcAddr, Logf: logf}
	}
	flowConn, err := cli.DialUDPPort(ctx, port)
	if err != nil {
		return cli, nil, err
	}
	return cli, flowConn, nil
}

type tailcatClientUnderlay struct {
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	closeOnce   sync.Once
	closedFlag  atomic.Bool
	seq         atomic.Uint64
	recvCh      chan tailcatUnderlayPacket
	flowsSnap   atomic.Pointer[map[string]*tailcatClientFlow]
	dialFlowFn  tailcatFlowDialFunc
	mu          sync.RWMutex
	closed      bool
	flows       map[string]*tailcatClientFlow
	warmClients map[tailcat.Addr]*tailcat.Client
}

func (u *tailcatClientUnderlay) publishFlowsLocked() {
	cp := make(map[string]*tailcatClientFlow, len(u.flows))
	for k, v := range u.flows {
		cp[k] = v
	}
	u.flowsSnap.Store(&cp)
}

func (u *tailcatClientUnderlay) evictWarmClient(tcAddr tailcat.Addr, cli *tailcat.Client) {
	u.mu.Lock()
	cur := u.warmClients[tcAddr]
	var toClose *tailcat.Client
	if cur != nil && (cli == nil || cur == cli) {
		delete(u.warmClients, tcAddr)
		toClose = cur
	} else if cli != nil && cur != cli {
		toClose = cli
	}
	u.mu.Unlock()
	if toClose != nil {
		_ = toClose.Close()
	}
}

func newTailcatClientUnderlay() mesh.PacketUnderlay {
	ctx, cancel := context.WithCancel(context.Background())
	return &tailcatClientUnderlay{
		ctx:         ctx,
		cancel:      cancel,
		recvCh:      make(chan tailcatUnderlayPacket, tailcatRecvQueueSize),
		flows:       make(map[string]*tailcatClientFlow),
		warmClients: make(map[tailcat.Addr]*tailcat.Client),
	}
}
func (u *tailcatClientUnderlay) Name() string       { return TailcatClientUnderlayName }
func (u *tailcatClientUnderlay) MaxPacketSize() int { return tailcat.MaxUDPPayload }
func (u *tailcatClientUnderlay) InspectPath(addr mesh.UnderlayAddr) (mesh.UnderlayPathInfo, bool) {
	if u == nil || u.closedFlag.Load() {
		return mesh.UnderlayPathInfo{}, false
	}
	var flow *tailcatClientFlow
	if snap := u.flowsSnap.Load(); snap != nil {
		flow = (*snap)[addr.Key]
	}
	if flow == nil {
		return mesh.UnderlayPathInfo{}, false
	}
	return flow.currentPathInfo()
}
func (u *tailcatClientUnderlay) DialFlow(ctx context.Context, tcAddr tailcat.Addr, port uint16) (mesh.UnderlayAddr, error) {
	if _, err := tailcat.ParseAddr(tcAddr); err != nil {
		return mesh.UnderlayAddr{}, fmt.Errorf("invalid tailcat address: %w", err)
	}
	return u.dialFlowValidated(ctx, tcAddr, port)
}
func (u *tailcatClientUnderlay) dialFlowValidated(ctx context.Context, tcAddr tailcat.Addr, port uint16) (mesh.UnderlayAddr, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	if u.ctx.Err() != nil {
		return mesh.UnderlayAddr{}, net.ErrClosed
	}
	dialFn := u.dialFlowFn
	if dialFn == nil {
		dialFn = defaultTailcatFlowDial
	}
	u.mu.RLock()
	if u.closed || u.ctx.Err() != nil {
		u.mu.RUnlock()
		return mesh.UnderlayAddr{}, net.ErrClosed
	}
	existing := u.warmClients[tcAddr]
	u.mu.RUnlock()
	reused := existing != nil

	t0 := time.Now()
	dialCtx, cancelDial := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(u.ctx, cancelDial)
	cli, flowConn, err := dialFn(dialCtx, existing, tcAddr, port)
	stopAfter()
	cancelDial()
	dialMs := time.Since(t0).Milliseconds()
	errText := "<none>"
	if err != nil {
		errText = err.Error()
	}
	log.Printf("[tailcat-mesh] dial port=%d dialMs=%d reused=%t err=%s", port, dialMs, reused, errText)
	if err != nil {
		u.evictWarmClient(tcAddr, cli)
		return mesh.UnderlayAddr{}, fmt.Errorf("tailcat dial udp %d: %w", port, err)
	}
	key := formatFlowKey("out-", u.seq.Add(1))
	addr := mesh.UnderlayAddr{Underlay: TailcatClientUnderlayName, Key: key}
	flowCtx, flowCancel := context.WithCancel(u.ctx)
	discoDone := make(chan struct{})
	closeOnFlowClose := false
	u.mu.Lock()
	if u.closed || u.ctx.Err() != nil {
		u.mu.Unlock()
		flowCancel()
		close(discoDone)
		_ = flowConn.Close()
		u.evictWarmClient(tcAddr, cli)
		return mesh.UnderlayAddr{}, net.ErrClosed
	}
	if cli != nil {
		if cur := u.warmClients[tcAddr]; cur == nil || cur == cli {
			u.warmClients[tcAddr] = cli
		} else {
			closeOnFlowClose = true
		}
	}
	flow := &tailcatClientFlow{client: cli, conn: flowConn, cancel: flowCancel, discoDone: discoDone, closeClientOnFlowClose: closeOnFlowClose}
	initRelay := ""
	if cli != nil {
		if reg := cli.DERPRegion(); reg != nil {
			initRelay = tailcatDERPRelayName(reg.RegionCode, reg.RegionID, "")
		}
	}
	flow.setPathInfo(mesh.UnderlayPathInfo{Kind: mesh.UnderlayPathRelay, RelayName: initRelay})
	u.flows[key] = flow
	u.publishFlowsLocked()
	u.mu.Unlock()
	u.wg.Add(2)
	go u.readFlow(key, addr, flow)
	go func() {
		defer u.wg.Done()
		defer close(discoDone)
		if cli == nil {
			return
		}
		nudge := func() {
			pctx, pcancel := context.WithTimeout(flowCtx, 4*time.Second)
			defer pcancel()
			if res, perr := cli.DiscoPing(pctx); perr == nil {
				if info, ok := tailcatPathInfoFromDiscoPing(res); ok {
					flow.setPathInfo(info)
				}
			}
		}
		nudge()
		retryTimer := time.NewTimer(3 * time.Second)
		defer retryTimer.Stop()
		select {
		case <-flowCtx.Done():
			return
		case <-retryTimer.C:
			nudge()
		}
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-flowCtx.Done():
				return
			case <-ticker.C:
				nudge()
			}
		}
	}()
	return addr, nil
}
func (u *tailcatClientUnderlay) readFlow(key string, addr mesh.UnderlayAddr, flow *tailcatClientFlow) {
	defer u.wg.Done()
	defer func() {
		u.mu.Lock()
		if cur := u.flows[key]; cur == flow {
			delete(u.flows, key)
			u.publishFlowsLocked()
		}
		u.mu.Unlock()
		flow.close()
	}()
	const readSlabSize = 64 * 1024
	buf := make([]byte, tailcat.MaxUDPPayload+256)
	var slab []byte
	for {
		n, err := flow.conn.Read(buf)
		if err != nil {
			return
		}
		if n <= 0 {
			continue
		}
		if len(u.recvCh) >= cap(u.recvCh) {
			continue
		}
		if len(slab) < n {
			slabCap := readSlabSize
			if n > slabCap {
				slabCap = n
			}
			slab = make([]byte, slabCap)
		}
		pkt := slab[:n:n]
		slab = slab[n:]
		copy(pkt, buf[:n])
		select {
		case u.recvCh <- tailcatUnderlayPacket{addr: addr, data: pkt}:
		case <-u.ctx.Done():
			return
		default:
		}
	}
}
func (u *tailcatClientUnderlay) Release(addr mesh.UnderlayAddr) {
	u.mu.Lock()
	flow := u.flows[addr.Key]
	if flow != nil {
		delete(u.flows, addr.Key)
		u.publishFlowsLocked()
	}
	u.mu.Unlock()
	if flow != nil {
		flow.close()
	}
}
func (u *tailcatClientUnderlay) Send(ctx context.Context, addr mesh.UnderlayAddr, payload []byte) error {
	if u.closedFlag.Load() {
		return net.ErrClosed
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if len(payload) > tailcat.MaxUDPPayload {
		return fmt.Errorf("tailcat udp payload %d exceeds %d", len(payload), tailcat.MaxUDPPayload)
	}
	var flow *tailcatClientFlow
	if snap := u.flowsSnap.Load(); snap != nil {
		flow = (*snap)[addr.Key]
	}
	if flow == nil {
		return errors.New("tailcat client flow closed")
	}
	flow.writeMu.Lock()
	defer flow.writeMu.Unlock()
	hasDeadline := false
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			hasDeadline = true
			_ = flow.conn.SetWriteDeadline(dl)
		}
	}
	n, err := flow.conn.Write(payload)
	if hasDeadline {
		_ = flow.conn.SetWriteDeadline(time.Time{})
	}
	if err != nil {
		return err
	}
	if n != len(payload) {
		return io.ErrShortWrite
	}
	return nil
}
func (u *tailcatClientUnderlay) Receive(ctx context.Context) (mesh.UnderlayAddr, []byte, error) {
	zzIf(ctx == nil, func() { ctx = context.Background() })
	select {
	case pkt := <-u.recvCh:
		return pkt.addr, pkt.data, nil
	case <-u.ctx.Done():
		return mesh.UnderlayAddr{}, nil, net.ErrClosed
	case <-ctx.Done():
		return mesh.UnderlayAddr{}, nil, ctx.Err()
	}
}
func (u *tailcatClientUnderlay) Close() error {
	u.closeOnce.Do(func() {
		u.closedFlag.Store(true)
		u.mu.Lock()
		u.closed = true
		flows := make([]*tailcatClientFlow, 0, len(u.flows))
		for k, f := range u.flows {
			flows = append(flows, f)
			delete(u.flows, k)
		}
		warm := make([]*tailcat.Client, 0, len(u.warmClients))
		for k, c := range u.warmClients {
			if c != nil {
				warm = append(warm, c)
			}
			delete(u.warmClients, k)
		}
		u.flowsSnap.Store(nil)
		u.mu.Unlock()
		u.cancel()
		for _, f := range flows {
			f.close()
		}
		for _, c := range warm {
			_ = c.Close()
		}
		u.wg.Wait()
	})
	return nil
}
func RegisterTailcatUnderlayDialer(node *mesh.Node) {
	if node == nil {
		return
	}
	node.RegisterUnderlayDialer(TailcatUnderlayKind, func(ctx context.Context, n *mesh.Node, _ mesh.PeerID, _, target string) (mesh.UnderlayAddr, error) {
		tcAddr := tailcat.Addr(strings.TrimSpace(target))
		if _, err := tailcat.ParseAddr(tcAddr); err != nil {
			return mesh.UnderlayAddr{}, fmt.Errorf("invalid tailcat underlay address: %w", err)
		}
		u := n.MagicConn().EnsureUnderlay(TailcatClientUnderlayName, newTailcatClientUnderlay)
		cu, ok := u.(*tailcatClientUnderlay)
		if !ok || cu == nil {
			return mesh.UnderlayAddr{}, errors.New("tailcat client underlay unavailable")
		}
		return cu.dialFlowValidated(ctx, tcAddr, MeshTailcatUDPPort)
	})
}
