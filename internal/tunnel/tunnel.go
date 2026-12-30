package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tailscale/tailcat"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"tailscale.com/tailcfg"
	"time"
)

const (
	derpMapFetchTimeout           = mesh.DERPMapFetchTimeout
	derpRegionProbeTimeout        = mesh.DERPRegionProbeTimeout
	derpHysteresisMaxPersistedRTT = mesh.DERPHysteresisMaxPersistedRTT
	derpHysteresisMinAbsGain      = mesh.DERPHysteresisMinAbsGain
	derpHysteresisMinPctGain      = mesh.DERPHysteresisMinPctGain
	DERPHighRTTReprobeThreshold   = 300 * time.Millisecond
)

// ShouldReprobeDERPRegion reports whether a tailcat server should schedule
// periodic background DERP region re-probing (for example after boot-time probe
// jitter left the server pinned to a >300ms cross-ocean DERP node).
func ShouldReprobeDERPRegion(current *tailcfg.DERPRegion, currentRTT time.Duration) bool {
	return current == nil || currentRTT <= 0 || currentRTT > DERPHighRTTReprobeThreshold
}

// ProbeBetterDERPRegion re-probes DERP regions and reports whether a different,
// strictly better region should replace current.
func ProbeBetterDERPRegion(ctx context.Context, derpMapURL string, current *tailcfg.DERPRegion) (*tailcfg.DERPRegion, time.Duration, bool) {
	return probeBetterDERPRegionWith(ctx, derpMapURL, current, defaultDERPMapFetcher, defaultDERPRegionProber)
}

func probeBetterDERPRegionWith(ctx context.Context, derpMapURL string, current *tailcfg.DERPRegion, fetchFn derpMapFetcher, probeFn derpRegionProber) (*tailcfg.DERPRegion, time.Duration, bool) {
	chosen, chosenRTT, reason := autoSelectDERPRegion(ctx, derpMapURL, current, fetchFn, probeFn)
	if chosen == nil || chosenRTT <= 0 || reason != "auto-selected" {
		return chosen, chosenRTT, false
	}
	if current != nil && chosen.RegionID == current.RegionID {
		return chosen, chosenRTT, false
	}
	return chosen, chosenRTT, true
}

type derpMapFetcher func(ctx context.Context, derpMapURL string) (*tailcfg.DERPMap, error)
type derpRegionProber func(ctx context.Context, reg *tailcfg.DERPRegion) (time.Duration, error)

func defaultDERPMapFetcher(ctx context.Context, derpMapURL string) (*tailcfg.DERPMap, error) {
	opts := []any{tailcat.ExpandForServer}
	if strings.TrimSpace(derpMapURL) != "" {
		opts = append(opts, tailcat.DERPMapURL(strings.TrimSpace(derpMapURL)))
	}
	return tailcat.FetchDERPMap(ctx, opts...)
}

var derpProbeHTTPClient = &http.Client{
	Transport: &http.Transport{
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: derpRegionProbeTimeout,
	},
}

func defaultDERPRegionProber(ctx context.Context, reg *tailcfg.DERPRegion) (time.Duration, error) {
	if reg == nil || len(reg.Nodes) == 0 {
		return 0, errors.New("region has no nodes")
	}
	node := reg.Nodes[0]
	host := strings.TrimSpace(node.HostName)
	if host == "" {
		return 0, errors.New("node has empty hostname")
	}
	scheme := "https"
	if node.InsecureForTests {
		scheme = "http"
	}
	port := node.DERPPort
	var target string
	if port > 0 && ((scheme == "https" && port != 443) || (scheme == "http" && port != 80)) {
		target = fmt.Sprintf("%s://%s/derp/latency-check", scheme, net.JoinHostPort(host, strconv.Itoa(port)))
	} else {
		target = fmt.Sprintf("%s://%s/derp/latency-check", scheme, host)
	}
	pctx, cancel := context.WithTimeout(ctx, derpRegionProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	t0 := time.Now()
	resp, err := derpProbeHTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		return 0, fmt.Errorf("derp probe status %d", resp.StatusCode)
	}
	return time.Since(t0), nil
}

func derpRegionHost(reg *tailcfg.DERPRegion) string {
	if reg == nil || len(reg.Nodes) == 0 {
		return ""
	}
	return strings.TrimSpace(reg.Nodes[0].HostName)
}

func shouldSwitchDERPRegion(persistedRTT, bestRTT time.Duration) bool {
	return mesh.ShouldSwitchDERPRegion(persistedRTT, bestRTT)
}

// selectDERPRegion picks the best region from dm using measured RTTs and hysteresis.
// Returns (chosen, chosenRTT, switched).
func selectDERPRegion(dm *tailcfg.DERPMap, persisted *tailcfg.DERPRegion, rtts map[tailcfg.DERPRegionID]time.Duration) (*tailcfg.DERPRegion, time.Duration, bool) {
	if dm == nil || len(dm.Regions) == 0 {
		if persisted != nil {
			return persisted, 0, false
		}
		return nil, 0, false
	}
	candidates := make([]mesh.DERPRegionCandidate, 0, len(dm.Regions))
	for rid, reg := range dm.Regions {
		if reg == nil {
			continue
		}
		candidates = append(candidates, mesh.DERPRegionCandidate{
			ID:   int(rid),
			Code: reg.RegionCode,
			Host: derpRegionHost(reg),
		})
	}
	persistedID := 0
	if persisted != nil {
		persistedID = int(persisted.RegionID)
	}
	intRTTs := make(map[int]time.Duration, len(rtts))
	for rid, d := range rtts {
		intRTTs[int(rid)] = d
	}
	chosen, chosenRTT, switched, ok := mesh.SelectDERPRegion(candidates, persistedID, intRTTs)
	if !ok {
		return nil, 0, false
	}
	if reg, found := dm.Regions[tailcfg.DERPRegionID(chosen.ID)]; found && reg != nil {
		return reg, chosenRTT, switched
	}
	if persisted != nil && int(persisted.RegionID) == chosen.ID {
		return persisted, chosenRTT, switched
	}
	return nil, 0, false
}

func autoSelectDERPRegion(ctx context.Context, derpMapURL string, persisted *tailcfg.DERPRegion, fetchFn derpMapFetcher, probeFn derpRegionProber) (*tailcfg.DERPRegion, time.Duration, string) {
	if fetchFn == nil {
		fetchFn = defaultDERPMapFetcher
	}
	if probeFn == nil {
		probeFn = defaultDERPRegionProber
	}
	fctx, fcancel := context.WithTimeout(ctx, derpMapFetchTimeout)
	dm, err := fetchFn(fctx, derpMapURL)
	fcancel()
	if err != nil || dm == nil || len(dm.Regions) == 0 {
		if persisted != nil {
			return persisted, 0, "fallback-persisted"
		}
		return nil, 0, "fetch-failed"
	}
	if len(dm.Regions) == 1 {
		for _, reg := range dm.Regions {
			return reg, 0, "sole-region"
		}
	}
	rtts := make(map[tailcfg.DERPRegionID]time.Duration, len(dm.Regions))
	var rttMu sync.Mutex
	var wg sync.WaitGroup
	for rid, reg := range dm.Regions {
		if reg == nil {
			continue
		}
		wg.Add(1)
		go func(id tailcfg.DERPRegionID, r *tailcfg.DERPRegion) {
			defer wg.Done()
			d, perr := probeFn(ctx, r)
			if perr == nil && d > 0 {
				rttMu.Lock()
				rtts[id] = d
				rttMu.Unlock()
			}
		}(rid, reg)
	}
	wg.Wait()
	chosen, chosenRTT, switched := selectDERPRegion(dm, persisted, rtts)
	if chosen == nil {
		if persisted != nil {
			return persisted, 0, "fallback-unreachable"
		}
		return nil, 0, "unreachable"
	}
	if switched {
		return chosen, chosenRTT, "auto-selected"
	}
	return chosen, chosenRTT, "kept-persisted"
}

const Port, tailcatDialAttemptTimeout, tailcatReconnectTimeout, tailcatMinReconnectGap, tailcatRecentTrafficWindow = 3789, 8 * time.Second, 15 * time.Second, 3 * time.Second, 10 * time.Second

type tailcatClientIface interface {
	Ping(ctx context.Context) error
	DialTCPPort(ctx context.Context, port uint16) (net.Conn, error)
	Close() error
}
type directPathNudger interface {
	NudgeDirectPath(ctx context.Context)
}
type realTailcatClient struct {
	c *tailcat.Client
}

func (r *realTailcatClient) Ping(ctx context.Context) error {
	_, err := r.c.Ping(ctx)
	return err
}
func (r *realTailcatClient) DialTCPPort(ctx context.Context, port uint16) (net.Conn, error) {
	return r.c.DialTCPPort(ctx, port)
}
func (r *realTailcatClient) Close() error { return r.c.Close() }
func (r *realTailcatClient) NudgeDirectPath(ctx context.Context) {
	if r == nil || r.c == nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_, _ = r.c.DiscoPing(pctx)
}

type managedTailcatClient struct {
	newClient                                                                  func() tailcatClientIface
	port                                                                       uint16
	dialAttemptTimeout, reconnectTimeout, minReconnectGap, recentTrafficWindow time.Duration
	lifeCtx                                                                    context.Context
	lifeCancel                                                                 context.CancelFunc
	activeGen                                                                  atomic.Uint64
	activeConns, lastReadUnixNs                                                atomic.Int64
	mu                                                                         sync.Mutex
	client                                                                     tailcatClientIface
	gen                                                                        uint64
	reconnecting                                                               chan struct{}
	lastReconnectAt                                                            time.Time
	lastReconnectErr                                                           error
	closed                                                                     bool
}
type trackedTailcatConn struct {
	net.Conn
	m      *managedTailcatClient
	gen    uint64
	closed atomic.Bool
}

func (c *trackedTailcatConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.m.recentTrafficWindow > 0 && c.m.activeGen.Load() == c.gen {
		interval := c.m.recentTrafficWindow / 4
		if interval > 250*time.Millisecond {
			interval = 250 * time.Millisecond
		}
		now := time.Now().UnixNano()
		prev := c.m.lastReadUnixNs.Load()
		if prev == 0 || now-prev >= int64(interval) {
			c.m.lastReadUnixNs.Store(now)
		}
	}
	return n, err
}
func (c *trackedTailcatConn) Close() error {
	zzIf(c.closed.CompareAndSwap(false, true) && c.m.activeGen.Load() == c.gen, func() { c.m.activeConns.Add(-1) })
	return c.Conn.Close()
}
func (c *trackedTailcatConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
func newManagedTailcatClient(ctx context.Context, port uint16, newClient func() tailcatClientIface) (*managedTailcatClient, error) {
	initial := newClient()
	if err := waitForPing(ctx, 60*time.Second, 250*time.Millisecond, func(pctx context.Context) error { return initial.Ping(pctx) }); err != nil {
		_ = initial.Close()
		return nil, fmt.Errorf("tailcat: server unreachable: %w", err)
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	m := &managedTailcatClient{newClient: newClient, port: port, dialAttemptTimeout: tailcatDialAttemptTimeout, reconnectTimeout: tailcatReconnectTimeout, minReconnectGap: tailcatMinReconnectGap, recentTrafficWindow: tailcatRecentTrafficWindow, lifeCtx: lifeCtx, lifeCancel: lifeCancel, client: initial, gen: 1}
	m.activeGen.Store(1)
	if nudger, ok := initial.(directPathNudger); ok {
		go m.maintainDirectPath(lifeCtx, 1, nudger)
	}
	return m, nil
}
func (m *managedTailcatClient) maintainDirectPath(ctx context.Context, gen uint64, nudger directPathNudger) {
	nudger.NudgeDirectPath(ctx)
	retry := time.NewTimer(3 * time.Second)
	defer retry.Stop()
	select {
	case <-ctx.Done():
		return
	case <-retry.C:
		if m.activeGen.Load() != gen {
			return
		}
		nudger.NudgeDirectPath(ctx)
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.activeGen.Load() != gen {
				return
			}
			if m.activeConns.Load() > 0 || m.hasRecentInboundTraffic(gen) {
				nudger.NudgeDirectPath(ctx)
			}
		}
	}
}
func (m *managedTailcatClient) wrapConn(conn net.Conn, gen uint64) net.Conn {
	zzIf(m.activeGen.Load() == gen, func() { m.activeConns.Add(1) })
	return &trackedTailcatConn{Conn: conn, m: m, gen: gen}
}
func (m *managedTailcatClient) hasRecentInboundTraffic(gen uint64) bool {
	if m.recentTrafficWindow <= 0 || m.activeGen.Load() != gen || m.activeConns.Load() <= 0 {
		return false
	}
	last := m.lastReadUnixNs.Load()
	if last <= 0 {
		return false
	}
	return time.Since(time.Unix(0, last)) < m.recentTrafficWindow
}
func (m *managedTailcatClient) currentClient(dctx context.Context) (tailcatClientIface, uint64, error) {
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, 0, net.ErrClosed
		}
		if ch := m.reconnecting; ch != nil {
			m.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-dctx.Done():
				return nil, 0, dctx.Err()
			}
		}
		cli, gen := m.client, m.gen
		m.mu.Unlock()
		if cli == nil {
			return nil, 0, net.ErrClosed
		}
		return cli, gen, nil
	}
}
func (m *managedTailcatClient) Dial(dctx context.Context) (net.Conn, error) {
	cli, gen, err := m.currentClient(dctx)
	if err != nil {
		return nil, err
	}
	attemptCtx, cancel := context.WithTimeout(dctx, m.dialAttemptTimeout)
	conn, err := cli.DialTCPPort(attemptCtx, m.port)
	cancel()
	if err == nil {
		return m.wrapConn(conn, gen), nil
	}
	if dctx.Err() != nil {
		return nil, dctx.Err()
	}
	if m.hasRecentInboundTraffic(gen) {
		retryConn, rerr := cli.DialTCPPort(dctx, m.port)
		if rerr == nil {
			return m.wrapConn(retryConn, gen), nil
		}
		if dctx.Err() != nil {
			return nil, dctx.Err()
		}
		if m.hasRecentInboundTraffic(gen) {
			return nil, rerr
		}
	}
	if rerr := m.reconnect(dctx, gen); rerr != nil {
		if dctx.Err() != nil {
			return nil, dctx.Err()
		}
		return nil, err
	}
	cli2, gen2, err := m.currentClient(dctx)
	if err != nil {
		return nil, err
	}
	conn2, err := cli2.DialTCPPort(dctx, m.port)
	if err != nil {
		return nil, err
	}
	return m.wrapConn(conn2, gen2), nil
}
func (m *managedTailcatClient) reconnect(dctx context.Context, failedGen uint64) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return net.ErrClosed
	}
	if m.gen != failedGen {
		m.mu.Unlock()
		return nil
	}
	if ch := m.reconnecting; ch != nil {
		m.mu.Unlock()
		select {
		case <-ch:
		case <-dctx.Done():
			return dctx.Err()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed {
			return net.ErrClosed
		}
		if m.gen != failedGen {
			return nil
		}
		if m.lastReconnectErr != nil {
			return m.lastReconnectErr
		}
		return errors.New("tailcat reconnect failed")
	}
	if !m.lastReconnectAt.IsZero() && time.Since(m.lastReconnectAt) < m.minReconnectGap {
		m.mu.Unlock()
		return errors.New("tailcat reconnect cooling down")
	}
	ch := make(chan struct{})
	m.reconnecting = ch
	m.mu.Unlock()
	go func() {
		rctx, rcancel := context.WithTimeout(m.lifeCtx, m.reconnectTimeout)
		defer rcancel()
		nextCli := m.newClient()
		perr := waitForPing(rctx, m.reconnectTimeout, 250*time.Millisecond, func(pctx context.Context) error { return nextCli.Ping(pctx) })
		var oldCli tailcatClientIface
		var newGen uint64
		m.mu.Lock()
		if now := time.Now(); perr == nil && !m.closed {
			oldCli, m.client = m.client, nextCli
			m.gen++
			newGen = m.gen
			m.activeGen.Store(newGen)
			m.activeConns.Store(0)
			m.lastReadUnixNs.Store(0)
			m.lastReconnectAt, m.lastReconnectErr = now, nil
		} else {
			zzIf(perr == nil, func() { perr = net.ErrClosed })
			m.lastReconnectAt, m.lastReconnectErr = now, perr
		}
		m.mu.Unlock()
		if oldCli != nil {
			log.Printf("[tailcat] reconnected tunnel after dial failure (gen=%d)", newGen)
			_ = oldCli.Close()
			if nudger, ok := nextCli.(directPathNudger); ok {
				go m.maintainDirectPath(m.lifeCtx, newGen, nudger)
			}
		} else {
			_ = nextCli.Close()
		}
		m.mu.Lock()
		m.reconnecting = nil
		close(ch)
		m.mu.Unlock()
	}()
	select {
	case <-ch:
	case <-dctx.Done():
		return dctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return net.ErrClosed
	}
	if m.gen != failedGen {
		return nil
	}
	if m.lastReconnectErr != nil {
		return m.lastReconnectErr
	}
	return errors.New("tailcat reconnect failed")
}
func (m *managedTailcatClient) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	cli := m.client
	m.client = nil
	m.mu.Unlock()
	m.lifeCancel()
	if cli != nil {
		return cli.Close()
	}
	return nil
}

type TailcatHandle struct {
	TCPListener net.Listener
	Link, Addr  string
	Region      *tailcfg.DERPRegion
	RegionRTT   time.Duration
	srv         *tailcat.Server
	mu          sync.Mutex
	closed      bool
	meshNode    *mesh.Node
	detachMesh  func()
	closeOnce   sync.Once
}

func (h *TailcatHandle) Close() error {
	if h == nil {
		return nil
	}
	var firstErr error
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
		h.DetachMesh()
		if h.TCPListener != nil {
			if err := h.TCPListener.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if h.srv != nil {
			if err := h.srv.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	})
	return firstErr
}
func ListenHandle(ctx context.Context, identityFile, derpMapURL string) (*TailcatHandle, error) {
	id, err := loadIdentity(identityFile)
	if err != nil {
		return nil, err
	}
	srv := &tailcat.Server{Key: id.Private, PresharedKey: id.Public.PresharedKey, DERPMapURL: derpMapURL, Logf: logf}
	var persisted *tailcfg.DERPRegion
	if len(id.Public.Region) > 0 {
		persisted = id.Public.Region[0]
	}
	chosen, chosenRTT, reason := autoSelectDERPRegion(ctx, derpMapURL, persisted, defaultDERPMapFetcher, defaultDERPRegionProber)
	if chosen != nil {
		srv.Region = chosen
		log.Printf("[tailcat] DERP region selected: id=%d code=%s host=%s rtt=%s reason=%s", chosen.RegionID, chosen.RegionCode, derpRegionHost(chosen), chosenRTT.Round(time.Millisecond), reason)
	} else {
		log.Printf("[tailcat] DERP region auto-selection yielded no region (reason=%s); delegating to tailcat default", reason)
	}
	lctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	ln, err := srv.Listen(lctx, "tcp", fmt.Sprintf(":%d", Port))
	if err != nil {
		srv.Close()
		return nil, fmt.Errorf("tailcat: %w", err)
	}
	addr, err := srv.TailcatAddr().Resolve(lctx)
	if err == nil {
		var info tailcat.ConnInfo
		if info, err = tailcat.ParseAddr(addr); err == nil {
			id.Public = info
			err = saveIdentity(identityFile, id)
		}
	}
	if err != nil {
		ln.Close()
		srv.Close()
		return nil, fmt.Errorf("tailcat: %w", err)
	}
	link := fmt.Sprintf("tailcat://connect/%s?port=%d", addr, Port)
	return &TailcatHandle{TCPListener: ln, Link: link, Addr: string(addr), Region: chosen, RegionRTT: chosenRTT, srv: srv}, nil
}
func Listen(ctx context.Context, identityFile, derpMapURL string) (net.Listener, string, func(), error) {
	h, err := ListenHandle(ctx, identityFile, derpMapURL)
	if err != nil {
		return nil, "", nil, err
	}
	return h.TCPListener, h.Link, func() { _ = h.Close() }, nil
}
func Connect(ctx context.Context, link string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error) {
	addr, port, err := ParseLink(link)
	if err != nil {
		return nil, nil, err
	}
	managed, err := newManagedTailcatClient(ctx, port, func() tailcatClientIface {
		return &realTailcatClient{c: &tailcat.Client{Server: addr, Logf: logf}}
	})
	if err != nil {
		return nil, nil, err
	}
	return managed.Dial, managed.Close, nil
}
func waitForPing(ctx context.Context, timeout, retryDelay time.Duration, pingFn func(context.Context) error) error {
	zzIf(retryDelay <= 0, func() { retryDelay = 250 * time.Millisecond })
	deadline := time.Now().Add(timeout)
	var err error
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = pingFn(ctx); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return err
		}
		wait := retryDelay
		wait = min(wait, rem)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func Forward(ctx context.Context, link, localAddr string, ready func(localURL string)) error {
	if _, _, err := ParseLink(link); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", localAddr)
	if err != nil {
		return err
	}
	defer ln.Close()
	fwdCtx, cancelFwd := context.WithCancel(ctx)
	defer cancelFwd()
	go func() { <-fwdCtx.Done(); _ = ln.Close() }()
	dial, closeClient, err := Connect(ctx, link)
	if err != nil {
		return err
	}
	defer closeClient()
	zzIf(ready != nil, func() { ready("http://" + ln.Addr().String()) })
	return ServeForward(ctx, ln, dial)
}
func ServeForward(ctx context.Context, ln net.Listener, dial func(context.Context) (net.Conn, error)) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return ctx.Err()
		}
		go func() {
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.SetNoDelay(true)
			}
			dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			remote, err := dial(dctx)
			cancel()
			if err != nil {
				_ = c.Close()
				return
			}
			tailcat.ProxyConns(c, remote)
		}()
	}
}
func isCleanURLWithoutFragment(raw string) bool {
	if raw == "" {
		return true
	}
	seenColon := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c >= 0x7f || c == '#' || c == '\\' {
			return false
		}
		if !seenColon {
			if c == ':' {
				seenColon = true
			} else if c >= 'A' && c <= 'Z' {
				return false
			}
		}
	}
	return true
}

func ExtractTokenFromLink(raw string) (cleanLink, token string) {
	raw = strings.TrimSpace(raw)
	if strings.IndexByte(raw, '#') < 0 && isCleanURLWithoutFragment(raw) {
		return raw, ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	if frag := u.EscapedFragment(); frag != "" {
		if q, qerr := url.ParseQuery(frag); qerr == nil {
			token = strings.TrimSpace(q.Get("token"))
		}
		u.Fragment, u.RawFragment = "", ""
	}
	return u.String(), token
}
func ParseLink(link string) (tailcat.Addr, uint16, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "tailcat" || u.Host != "connect" {
		return "", 0, errors.New("invalid tailcat link")
	}
	port, err := strconv.ParseUint(u.Query().Get("port"), 10, 16)
	if err != nil || port == 0 {
		return "", 0, errors.New("invalid tailcat link port")
	}
	addr := tailcat.Addr(u.Path[min(1, len(u.Path)):])
	if _, err := tailcat.ParseAddr(addr); err != nil {
		return "", 0, errors.New("invalid tailcat address")
	}
	return addr, uint16(port), nil
}
func loadIdentity(path string) (*tailcat.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return tailcat.NewPrivateKey(), nil
	}
	if err != nil {
		return nil, err
	}
	var id tailcat.PrivateKey
	if json.Unmarshal(raw, &id) != nil || id.Private.IsZero() {
		return nil, fmt.Errorf("invalid tailcat identity %s (delete it to get a new link)", path)
	}
	return &id, nil
}
func saveIdentity(path string, id *tailcat.PrivateKey) error {
	raw, err := json.Marshal(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
func tunnelLookupEnv(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if fallback != "" {
		return strings.TrimSpace(os.Getenv(fallback))
	}
	return ""
}
func logf(format string, args ...any) {
	zzIf(tunnelLookupEnv("PEBBLE_TAILCAT_DEBUG", "BOT_HUB_TAILCAT_DEBUG") == "1", func() { log.Printf("[tailcat] "+format, args...) })
}
