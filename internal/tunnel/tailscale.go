package tunnel

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
	"time"
)

type TailscaleOptions struct {
	StateDir, Hostname, ControlURL, AuthKey string
	Ephemeral                               bool
}
type TailscalePeer struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	DNSName  string `json:"dnsName,omitempty"`
	IP       string `json:"ip,omitempty"`
	OS       string `json:"os,omitempty"`
	Address  string `json:"address"`
	Online   bool   `json:"online"`
	IsBotHub bool   `json:"isBotHub"`
}
type TailscaleState struct {
	State    string          `json:"state"`
	AuthURL  string          `json:"authUrl,omitempty"`
	Hostname string          `json:"hostname,omitempty"`
	DNSName  string          `json:"dnsName,omitempty"`
	IP       string          `json:"ip,omitempty"`
	Tailnet  string          `json:"tailnet,omitempty"`
	Account  string          `json:"account,omitempty"`
	Link     string          `json:"link,omitempty"`
	Error    string          `json:"error,omitempty"`
	Peers    []TailscalePeer `json:"peers,omitempty"`
}

var osHostnameFn = os.Hostname

func isPlaceholderTailscaleHost(label string) bool {
	switch label {
	case "", "localhost", "localhost-localdomain", "localdomain", "ip6-localhost", "ip6-loopback", "127-0-0-1", "unknown":
		return true
	default:
		return strings.HasSuffix(label, "-localhost")
	}
}

func trimLocalDomainSuffix(raw string) string {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	for _, suf := range []string{".localdomain", ".local"} {
		if strings.HasSuffix(lower, suf) {
			s = s[:len(s)-len(suf)]
			break
		}
	}
	return s
}

func truncateDNSLabel(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return strings.TrimRight(s[:maxLen], "-")
}

func DefaultTailscaleHostname(prefix string) string {
	p := sanitizeDNSLabel(prefix)
	p = cmp.Or(p, "pebble")
	host, err := osHostnameFn()
	if err != nil {
		return truncateDNSLabel(p, 63)
	}
	host = strings.TrimSpace(host)
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return truncateDNSLabel(p, 63)
	}
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	h := sanitizeDNSLabel(host)
	if isPlaceholderTailscaleHost(h) {
		return truncateDNSLabel(p, 63)
	}
	if h == p || strings.HasPrefix(h, p+"-") {
		return truncateDNSLabel(h, 63)
	}
	return truncateDNSLabel(p+"-"+h, 63)
}

// NormalizeTailscaleHostname normalizes a caller-supplied hostname into a valid
// Tailscale/DNS label (<=63 lowercase ASCII [a-z0-9-], no leading/trailing/repeated
// hyphens, never falling back to localhost). Empty or placeholder inputs fall back
// to DefaultTailscaleHostname(fallbackPrefix).
func NormalizeTailscaleHostname(raw, fallbackPrefix string) string {
	cleaned := trimLocalDomainSuffix(raw)
	if ip := net.ParseIP(cleaned); ip != nil && ip.IsLoopback() {
		return DefaultTailscaleHostname(fallbackPrefix)
	}
	label := truncateDNSLabel(sanitizeDNSLabel(cleaned), 63)
	if isPlaceholderTailscaleHost(label) {
		return DefaultTailscaleHostname(fallbackPrefix)
	}
	return label
}
func sanitizeDNSLabel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
func ParseTailscaleLink(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "tailscale") {
		return "", errors.New("invalid tailscale link")
	}
	host := strings.TrimSpace(u.Hostname())
	zzIf(host == "", func() { host = strings.TrimSpace(strings.TrimPrefix(u.Path, "/")) })
	if host == "" {
		return "", errors.New("invalid tailscale host")
	}
	port := uint16(Port)
	if ps := u.Port(); ps != "" {
		p, perr := strconv.ParseUint(ps, 10, 16)
		if perr != nil || p == 0 {
			return "", errors.New("invalid tailscale port")
		}
		port = uint16(p)
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

const tailscaleStatusCacheTTL = 1500 * time.Millisecond

type inflightTailscaleStatus struct {
	done chan struct{}
	raw  *ipnstate.Status
}

type TailscaleNode struct {
	opts           TailscaleOptions
	mu             sync.Mutex
	srv            *tsnet.Server
	lc             *local.Client
	state          TailscaleState
	statusCacheRaw *ipnstate.Status
	statusCacheAt  time.Time
	statusInflight *inflightTailscaleStatus
	loginAsked     bool
	notifyCh       chan struct{}
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	closed         bool
}

func NewTailscaleNode(opts TailscaleOptions) *TailscaleNode {
	opts.Hostname = NormalizeTailscaleHostname(opts.Hostname, "pebble")
	return &TailscaleNode{opts: opts, state: TailscaleState{State: "starting", Hostname: opts.Hostname}, notifyCh: make(chan struct{}, 1)}
}
func (n *TailscaleNode) Options() TailscaleOptions { return n.opts }
func (n *TailscaleNode) Start() error {
	n.mu.Lock()
	if n.srv != nil {
		n.mu.Unlock()
		return nil
	}
	if n.closed {
		n.mu.Unlock()
		return errors.New("tailscale node closed")
	}
	if strings.TrimSpace(n.opts.StateDir) != "" {
		if err := os.MkdirAll(n.opts.StateDir, 0o700); err != nil {
			n.state.State, n.state.Error = "error", err.Error()
			n.mu.Unlock()
			return err
		}
	}
	srv := &tsnet.Server{Dir: n.opts.StateDir, Hostname: n.opts.Hostname, ControlURL: strings.TrimSpace(n.opts.ControlURL), AuthKey: strings.TrimSpace(n.opts.AuthKey), Ephemeral: n.opts.Ephemeral, Logf: tsLogf, UserLogf: tsLogf}
	ctx, cancel := context.WithCancel(context.Background())
	n.srv, n.ctx, n.cancel, n.done, n.state.State, n.state.Error = srv, ctx, cancel, make(chan struct{}), "starting", ""
	n.mu.Unlock()
	if err := srv.Start(); err != nil {
		cancel()
		_ = srv.Close()
		n.mu.Lock()
		n.srv, n.state.State, n.state.Error = nil, "error", err.Error()
		close(n.done)
		n.broadcastLocked()
		n.mu.Unlock()
		return err
	}
	lc, err := srv.LocalClient()
	if err != nil {
		cancel()
		_ = srv.Close()
		n.mu.Lock()
		n.srv, n.state.State, n.state.Error = nil, "error", err.Error()
		close(n.done)
		n.broadcastLocked()
		n.mu.Unlock()
		return err
	}
	n.mu.Lock()
	n.lc = lc
	n.mu.Unlock()
	go n.watchLoop(ctx, lc)
	return nil
}
func (n *TailscaleNode) broadcastLocked() {
	select {
	case n.notifyCh <- struct{}{}:
	default:
	}
}
func (n *TailscaleNode) watchLoop(ctx context.Context, lc *local.Client) {
	defer close(n.done)
	watcher, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		if ctx.Err() == nil {
			n.mu.Lock()
			n.state.State, n.state.Error = "error", err.Error()
			n.broadcastLocked()
			n.mu.Unlock()
		}
		return
	}
	defer watcher.Close()
	for {
		note, err := watcher.Next()
		if err != nil {
			if ctx.Err() == nil {
				n.mu.Lock()
				if n.state.State != "disabled" {
					n.state.State, n.state.Error = "error", err.Error()
				}
				n.broadcastLocked()
				n.mu.Unlock()
			}
			return
		}
		var needInteractiveLogin, needRefreshRunning bool
		n.mu.Lock()
		zzIf(note.ErrMessage != nil && strings.TrimSpace(*note.ErrMessage) != "", func() { n.state.Error = strings.TrimSpace(*note.ErrMessage) })
		if note.BrowseToURL != nil && strings.TrimSpace(*note.BrowseToURL) != "" {
			n.state.State, n.state.AuthURL, n.state.Error = "needs_login", strings.TrimSpace(*note.BrowseToURL), ""
		}
		if note.State != nil {
			switch *note.State {
			case ipn.NeedsLogin:
				n.state.State, n.state.Error = "needs_login", ""
				zzIf(strings.TrimSpace(n.opts.AuthKey) == "" && !n.loginAsked, func() { n.loginAsked, needInteractiveLogin = true, true })
			case ipn.Running:
				needRefreshRunning = true
			case ipn.Starting:
				zzIf(n.state.State != "needs_login", func() { n.state.State = "starting" })
			case ipn.Stopped, ipn.NoState:
				zzIf(n.state.State != "needs_login" && n.state.State != "error", func() { n.state.State = "starting" })
			}
		}
		n.broadcastLocked()
		n.mu.Unlock()
		if needInteractiveLogin {
			go func() {
				lctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				if err := lc.StartLoginInteractive(lctx); err != nil && ctx.Err() == nil {
					tsLogf("StartLoginInteractive: %v", err)
				}
			}()
		}
		zzIf(needRefreshRunning, func() { n.refreshRunningStatus(ctx, lc) })
	}
}
func (n *TailscaleNode) refreshRunningStatus(ctx context.Context, lc *local.Client) {
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := lc.Status(sctx)
	if err != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return
	}
	n.applyStatusLocked(st)
	n.statusCacheRaw = st
	n.statusCacheAt = time.Now()
	n.state.State, n.state.AuthURL, n.state.Error, n.loginAsked = "running", "", "", false
	n.broadcastLocked()
}
func ExtractTailscaleAccount(st *ipnstate.Status) string {
	if st == nil || st.Self == nil || len(st.User) == 0 {
		return ""
	}
	prof, ok := st.User[st.Self.UserID]
	if !ok {
		return ""
	}
	if login := strings.TrimSpace(prof.LoginName); login != "" {
		return login
	}
	return strings.TrimSpace(prof.DisplayName)
}
func (n *TailscaleNode) applyStatusLocked(st *ipnstate.Status) {
	if st == nil {
		return
	}
	zzIf(st.CurrentTailnet != nil, func() { n.state.Tailnet = st.CurrentTailnet.Name })
	if acct := ExtractTailscaleAccount(st); acct != "" {
		n.state.Account = acct
	}
	if st.Self != nil {
		if h := strings.TrimSpace(st.Self.HostName); h != "" {
			n.state.Hostname = h
		}
		n.state.DNSName = strings.TrimSuffix(strings.TrimSpace(st.Self.DNSName), ".")
	}
	n.state.IP = pickPreferredIP(st.TailscaleIPs)
	target := n.state.DNSName
	zzIf(target == "", func() { target = n.state.IP })
	zzIf(target != "", func() { n.state.Link = fmt.Sprintf("tailscale://%s:%d", target, Port) })
}
func pickPreferredIP(ips []netip.Addr) string {
	var fallback string
	for _, ip := range ips {
		if !ip.IsValid() {
			continue
		}
		if ip.Is4() {
			return ip.String()
		}
		zzIf(fallback == "", func() { fallback = ip.String() })
	}
	return fallback
}
func (n *TailscaleNode) WaitStateChange(ctx context.Context) TailscaleState {
	for {
		n.mu.Lock()
		st, ch := n.state, n.notifyCh
		n.mu.Unlock()
		if st.State != "starting" {
			return st
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return n.Status(context.Background(), false)
		}
	}
}
func (n *TailscaleNode) WaitRunning(ctx context.Context) error {
	for {
		n.mu.Lock()
		st, ch := n.state, n.notifyCh
		n.mu.Unlock()
		switch st.State {
		case "running":
			return nil
		case "needs_login":
			return errors.New("tailscale login required")
		case "error":
			if st.Error != "" {
				return errors.New(st.Error)
			}
			return errors.New("tailscale node error")
		case "disabled":
			return errors.New("tailscale node disabled")
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return fmt.Errorf("tailscale not ready: %w", ctx.Err())
		}
	}
}
func (n *TailscaleNode) Listen(port uint16) (net.Listener, error) {
	n.mu.Lock()
	srv := n.srv
	n.mu.Unlock()
	if srv == nil {
		return nil, errors.New("tailscale node not started")
	}
	return srv.Listen("tcp", fmt.Sprintf(":%d", port))
}
func (n *TailscaleNode) Dial(ctx context.Context, addr string) (net.Conn, error) {
	n.mu.Lock()
	srv := n.srv
	n.mu.Unlock()
	if srv == nil {
		return nil, errors.New("tailscale node not started")
	}
	return srv.Dial(ctx, "tcp", addr)
}
func (n *TailscaleNode) Status(ctx context.Context, includePeers bool) TailscaleState {
	n.mu.Lock()
	st, lc := n.state, n.lc
	if st.State == "running" && lc != nil {
		if n.statusCacheRaw != nil && time.Since(n.statusCacheAt) < tailscaleStatusCacheTTL {
			raw := n.statusCacheRaw
			n.mu.Unlock()
			zzIf(includePeers, func() { st.Peers = buildTailscalePeers(raw) })
			return st
		}
		if inf := n.statusInflight; inf != nil {
			n.mu.Unlock()
			select {
			case <-inf.done:
				n.mu.Lock()
				st = n.state
				raw := inf.raw
				n.mu.Unlock()
				if raw != nil {
					zzIf(includePeers, func() { st.Peers = buildTailscalePeers(raw) })
				}
				return st
			case <-ctx.Done():
				return st
			}
		}
		inf := &inflightTailscaleStatus{done: make(chan struct{})}
		n.statusInflight = inf
		n.mu.Unlock()

		sctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		raw, err := lc.Status(sctx)
		cancel()

		n.mu.Lock()
		if err == nil && raw != nil {
			n.applyStatusLocked(raw)
			n.statusCacheRaw = raw
			n.statusCacheAt = time.Now()
			inf.raw = raw
		}
		st = n.state
		if n.statusInflight == inf {
			n.statusInflight = nil
		}
		close(inf.done)
		n.mu.Unlock()
		if inf.raw != nil {
			zzIf(includePeers, func() { st.Peers = buildTailscalePeers(inf.raw) })
		}
		return st
	}
	n.mu.Unlock()
	return st
}
func buildTailscalePeers(raw *ipnstate.Status) []TailscalePeer {
	if raw == nil || len(raw.Peer) == 0 {
		return nil
	}
	peers := make([]TailscalePeer, 0, len(raw.Peer))
	for _, p := range raw.Peer {
		if p == nil || p.ShareeNode {
			continue
		}
		if raw.Self != nil && p.ID != "" && p.ID == raw.Self.ID {
			continue
		}
		dnsName, ip := strings.TrimSuffix(strings.TrimSpace(p.DNSName), "."), pickPreferredIP(p.TailscaleIPs)
		target := dnsName
		if target = cmp.Or(target, ip); target == "" {
			continue
		}
		host := cmp.Or(strings.TrimSpace(p.HostName), target)
		lowerHost := strings.ToLower(host)
		isBotHub := isPebbleHostname(lowerHost)
		peers = append(peers, TailscalePeer{ID: string(p.ID), Hostname: host, DNSName: dnsName, IP: ip, OS: p.OS, Address: fmt.Sprintf("tailscale://%s:%d", target, Port), Online: p.Online, IsBotHub: isBotHub})
	}
	sortTailscalePeers(peers)
	return peers
}
func sortTailscalePeers(peers []TailscalePeer) {
	sort.Slice(peers, func(i, j int) bool {
		a, b := peers[i], peers[j]
		aRank := peerRank(a)
		if bRank := peerRank(b); aRank != bRank {
			return aRank < bRank
		}
		if ah, bh := strings.ToLower(a.Hostname), strings.ToLower(b.Hostname); ah != bh {
			return ah < bh
		}
		return a.Address < b.Address
	})
}
func peerRank(p TailscalePeer) int {
	switch {
	case p.Online && p.IsBotHub:
		return 0
	case p.Online:
		return 1
	case p.IsBotHub:
		return 2
	default:
		return 3
	}
}
func (n *TailscaleNode) Logout(ctx context.Context) error {
	n.mu.Lock()
	lc, stateDir := n.lc, n.opts.StateDir
	n.mu.Unlock()
	if lc != nil {
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = lc.Logout(lctx)
		cancel()
	}
	err := n.Close()
	if strings.TrimSpace(stateDir) != "" {
		if rerr := os.RemoveAll(stateDir); rerr != nil && err == nil {
			err = rerr
		}
	}
	return err
}
func (n *TailscaleNode) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	cancel, srv, done := n.cancel, n.srv, n.done
	n.srv, n.lc, n.state.State, n.state.AuthURL = nil, nil, "disabled", ""
	n.statusCacheRaw = nil
	n.statusCacheAt = time.Time{}
	n.broadcastLocked()
	n.mu.Unlock()
	zzIf(cancel != nil, func() { cancel() })
	var err error
	zzIf(srv != nil, func() { err = srv.Close() })
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return err
}
func isPebbleHostname(lowerHost string) bool {
	return lowerHost == "pebble" || strings.HasPrefix(lowerHost, "pebble-") || lowerHost == "bothub" || strings.HasPrefix(lowerHost, "bothub-")
}
func tsLogf(format string, args ...any) {
	zzIf(tunnelLookupEnv("PEBBLE_TAILSCALE_DEBUG", "BOT_HUB_TAILSCALE_DEBUG") == "1", func() { log.Printf("[tailscale] "+format, args...) })
}
