package tunnel

import (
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

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/mesh/pathmgr"
)

const (
	HeaderPebbleH2C        = "X-Pebble-H2C"
	HeaderPebbleDirectMesh = "X-Pebble-Direct-Mesh"
	HeaderPebbleAcceptGzip = "X-Pebble-Accept-Gzip"

	defaultDirectUpgradeTimeout  = 2500 * time.Millisecond
	defaultDirectUpgradeCooldown = 30 * time.Second
	defaultDirectMaxCooldown     = 5 * time.Minute
	defaultDirectFailThreshold   = 2
	maxDirectBackoffShift        = 10
	defaultDirectStreamDialCap   = 3 * time.Second
	defaultDirectHealthInterval  = pathmgr.QoSWindowDuration
	severeLossRateThreshold      = 0.25
	severeRTTThreshold           = 2 * time.Second
	cwndStallRTTThreshold        = 500 * time.Millisecond
)

var (
	canonicalHeaderPebbleH2C        = textproto.CanonicalMIMEHeaderKey(HeaderPebbleH2C)
	canonicalHeaderPebbleDirectMesh = textproto.CanonicalMIMEHeaderKey(HeaderPebbleDirectMesh)
)

type DirectMeshConnectFunc func(ctx context.Context, directLink string) (dial func(context.Context) (net.Conn, error), closeFn func() error, err error)

type DirectMeshProbeFunc func(ctx context.Context, dial func(context.Context) (net.Conn, error)) error

type DirectHealthCheckFunc func(peer mesh.PeerID) (degraded bool, reason string)

type AdaptiveTransportOptions struct {
	MaxIdleConnsPerHost    int
	IdleConnTimeout        time.Duration
	DisableH2C             bool
	AllowDirectMeshUpgrade bool
	DirectUpgradeTimeout   time.Duration
	DirectUpgradeCooldown  time.Duration
	DirectMaxCooldown      time.Duration
	DirectFailureThreshold int
	DirectHealthCheck      DirectHealthCheckFunc
	DirectHealthInterval   time.Duration
	DirectProbe            DirectMeshProbeFunc
	Now                    func() time.Time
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

	disableH2C          bool
	allowDirect         bool
	upgradeTimeout      time.Duration
	upgradeCooldown     time.Duration
	maxCooldown         time.Duration
	directFailThreshold int
	directHealthCheck   DirectHealthCheckFunc
	directHealthIntv    time.Duration
	directProbe         DirectMeshProbeFunc
	nowFn               func() time.Time
	meshNodeFn          func() *mesh.Node
	directConnect       DirectMeshConnectFunc
	onDirectUpgrade     func()

	h2cState        atomic.Int32
	directUpgraded  atomic.Bool
	directRawHeader atomic.Pointer[string]
	closedFlag         atomic.Bool
	foreground         atomic.Bool
	directHasFailState atomic.Bool
	directState        atomic.Pointer[adaptiveDirectState]

	mu                  sync.Mutex
	closed              bool
	directDial          func(context.Context) (net.Conn, error)
	directClose         func() error
	directLink          string
	lastDirectRawHeader string
	probingLink         string
	lastFailLink        string
	lastFailUntil       time.Time
	directFailCount     int
	directBackoffLevel  int
	directDemotedLinks  map[string]bool
	recoveryTimer       *time.Timer
	recoveryGen         uint64
	healthStop          chan struct{}
	healthRunning       bool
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
	maxCooldown := opts.DirectMaxCooldown
	if maxCooldown <= 0 {
		maxCooldown = defaultDirectMaxCooldown
	}
	if maxCooldown < upgradeCooldown {
		maxCooldown = upgradeCooldown
	}
	failThreshold := opts.DirectFailureThreshold
	if failThreshold <= 0 {
		failThreshold = defaultDirectFailThreshold
	}
	healthIntv := opts.DirectHealthInterval
	if healthIntv <= 0 {
		healthIntv = defaultDirectHealthInterval
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &AdaptiveTransport{
		ctx:                 ctx,
		cancel:              cancel,
		baseDial:            baseDial,
		disableH2C:          opts.DisableH2C,
		allowDirect:         opts.AllowDirectMeshUpgrade,
		upgradeTimeout:      upgradeTimeout,
		upgradeCooldown:     upgradeCooldown,
		maxCooldown:         maxCooldown,
		directFailThreshold: failThreshold,
		directHealthCheck:   opts.DirectHealthCheck,
		directHealthIntv:    healthIntv,
		directProbe:         opts.DirectProbe,
		nowFn:               nowFn,
		meshNodeFn:          opts.MeshNode,
		directConnect:       opts.DirectMeshConnect,
		onDirectUpgrade:     opts.OnDirectUpgrade,
		directDemotedLinks:  make(map[string]bool),
	}
	t.foreground.Store(true)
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

func (t *AdaptiveTransport) now() time.Time {
	if t != nil && t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now()
}

func (t *AdaptiveTransport) nextCooldown(level int) time.Duration {
	if level < 0 {
		level = 0
	}
	if level > maxDirectBackoffShift {
		return t.maxCooldown
	}
	d := t.upgradeCooldown
	for i := 0; i < level; i++ {
		if d >= t.maxCooldown/2 {
			return t.maxCooldown
		}
		d *= 2
	}
	if d > t.maxCooldown {
		return t.maxCooldown
	}
	return d
}

func isDirectTimeoutOrCancelErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func (t *AdaptiveTransport) meshPeerFromLink(directLink string) (mesh.PeerID, bool) {
	if directLink == "" {
		return mesh.PeerID{}, false
	}
	parsed, err := ParseMeshLinkFull(directLink)
	if err != nil || parsed.Peer == nil || parsed.Peer.IsZero() {
		return mesh.PeerID{}, false
	}
	return *parsed.Peer, true
}

// IsDirectDegraded reports whether the last demoted direct link is currently
// inside its backoff cooldown window.
func (t *AdaptiveTransport) IsDirectDegraded() bool {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastFailLink != "" && now.Before(t.lastFailUntil)
}

// RecordDirectSuccess resets consecutive failure counters for the active direct link.
func (t *AdaptiveTransport) RecordDirectSuccess() {
	if st := t.directState.Load(); st != nil {
		t.recordDirectSuccess(st.link)
	}
}

func (t *AdaptiveTransport) recordDirectSuccess(link string) {
	if link == "" || !t.directHasFailState.Load() {
		return
	}
	var clearNode bool
	t.mu.Lock()
	if t.directLink == link && (t.directFailCount != 0 || t.directBackoffLevel != 0) {
		t.directFailCount = 0
		t.directBackoffLevel = 0
		t.directHasFailState.Store(false)
		clearNode = true
	}
	t.mu.Unlock()
	if clearNode && t.meshNodeFn != nil {
		if mn := t.meshNodeFn(); mn != nil {
			if peer, ok := t.meshPeerFromLink(link); ok {
				mn.ReportDirectPathSuccess(peer)
			}
		}
	}
}

func (t *AdaptiveTransport) stopRecoveryTimerLocked() {
	t.recoveryGen++
	if t.recoveryTimer != nil {
		t.recoveryTimer.Stop()
		t.recoveryTimer = nil
	}
}

func (t *AdaptiveTransport) scheduleRecoveryTimerLocked(delay time.Duration) {
	t.stopRecoveryTimerLocked()
	if t.closed || !t.foreground.Load() || t.lastDirectRawHeader == "" || delay < 0 {
		return
	}
	gen := t.recoveryGen
	t.recoveryTimer = time.AfterFunc(delay, func() {
		t.mu.Lock()
		if t.closed || !t.foreground.Load() || t.directUpgraded.Load() || t.recoveryGen != gen || t.lastDirectRawHeader == "" {
			if t.recoveryGen == gen {
				t.recoveryTimer = nil
			}
			t.mu.Unlock()
			return
		}
		t.recoveryTimer = nil
		raw := t.lastDirectRawHeader
		t.mu.Unlock()
		t.maybeUpgradeDirectMesh(raw)
	})
}

func (t *AdaptiveTransport) stopHealthMonitorLocked() {
	if t.healthStop != nil {
		close(t.healthStop)
		t.healthStop = nil
	}
	t.healthRunning = false
}

func (t *AdaptiveTransport) ensureHealthMonitorLocked() {
	if t.closed || !t.foreground.Load() || !t.directUpgraded.Load() || t.healthRunning {
		return
	}
	if t.directHealthCheck == nil && t.meshNodeFn == nil {
		return
	}
	intv := t.directHealthIntv
	if intv <= 0 {
		intv = defaultDirectHealthInterval
	}
	stopCh := make(chan struct{})
	t.healthStop = stopCh
	t.healthRunning = true
	go t.runHealthMonitor(stopCh, intv)
}

func (t *AdaptiveTransport) runHealthMonitor(stopCh <-chan struct{}, intv time.Duration) {
	ticker := time.NewTicker(intv)
	defer ticker.Stop()
	badWindows := 0
	for {
		select {
		case <-stopCh:
			return
		case <-t.ctx.Done():
			return
		case <-ticker.C:
		}
		if t.closedFlag.Load() || !t.foreground.Load() || !t.directUpgraded.Load() {
			t.mu.Lock()
			if t.healthStop == stopCh {
				t.healthStop = nil
				t.healthRunning = false
			}
			t.mu.Unlock()
			return
		}
		st := t.directState.Load()
		if st == nil || st.link == "" {
			continue
		}
		peer, ok := t.meshPeerFromLink(st.link)
		if !ok {
			continue
		}
		degraded, reason := t.checkDirectHealth(peer)
		if !degraded {
			badWindows = 0
			continue
		}
		badWindows++
		severe := isSevereDirectHealthReason(reason)
		if reason == "" {
			reason = "qos_degraded"
		}
		err := errors.New("proactive health: " + reason)
		demoted := t.recordDirectFailureWithForce(st.link, err, severe)
		if demoted {
			t.mu.Lock()
			if t.healthStop == stopCh {
				t.healthStop = nil
				t.healthRunning = false
			}
			t.mu.Unlock()
			return
		}
		if badWindows >= t.directFailThreshold {
			badWindows = 0
		}
	}
}

func isSevereDirectHealthReason(reason string) bool {
	if reason == "" {
		return false
	}
	r := strings.ToLower(reason)
	return strings.Contains(r, "severe") || strings.Contains(r, "cwnd_stall")
}

func (t *AdaptiveTransport) checkDirectHealth(peer mesh.PeerID) (bool, string) {
	if t.directHealthCheck != nil {
		return t.directHealthCheck(peer)
	}
	if t.meshNodeFn == nil {
		return false, ""
	}
	mn := t.meshNodeFn()
	if mn == nil {
		return false, ""
	}
	h, ok := mn.PeerPathHealth(peer)
	if !ok || !h.IsDirect {
		return false, ""
	}
	if h.DirectThrottled {
		return true, "direct_throttled"
	}
	if h.PacketsSent > 0 && h.LossRate >= severeLossRateThreshold {
		return true, "severe loss_rate"
	}
	if h.PacketsSent > 0 && h.CongestionWindow == 0 && h.SmoothedRTT > cwndStallRTTThreshold {
		return true, "severe cwnd_stall"
	}
	if h.SmoothedRTT > severeRTTThreshold {
		return true, "severe rtt_stall"
	}
	if h.PacketsSent > 0 && h.LossRate > pathmgr.LossRateThresholdBulk {
		return true, "loss_rate"
	}
	m := pathmgr.PathMetrics{
		RTT:           h.SmoothedRTT,
		LossRate:      h.LossRate,
		ThroughputBPS: int64(h.DeliveryRateBPS),
		Timestamp:     t.now(),
	}
	if h.PacketsSent > 0 {
		if bad, reason := pathmgr.IsBadWindow(m, false); bad {
			return true, reason
		}
	}
	return false, ""
}

// SetForeground updates whether the host app is in the foreground.
// While backgrounded, proactive health checks and recovery timers are paused;
// when returning to foreground after cooldown expiry, recovery resumes immediately.
func (t *AdaptiveTransport) SetForeground(fg bool) {
	t.foreground.Store(fg)
	var probeRaw string
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if !fg {
		t.stopHealthMonitorLocked()
		t.stopRecoveryTimerLocked()
		t.mu.Unlock()
		return
	}
	if t.directUpgraded.Load() {
		t.ensureHealthMonitorLocked()
		t.mu.Unlock()
		return
	}
	if t.lastDirectRawHeader != "" && t.lastFailLink != "" {
		remaining := t.lastFailUntil.Sub(t.now())
		if remaining <= 0 {
			probeRaw = t.lastDirectRawHeader
		} else {
			t.scheduleRecoveryTimerLocked(remaining)
		}
	}
	t.mu.Unlock()
	if probeRaw != "" {
		t.maybeUpgradeDirectMesh(probeRaw)
	}
}

// OnNetworkChanged clears all direct-path failure/backoff cooldowns after a
// roaming or interface change (e.g., Wi-Fi <-> cellular) and immediately
// probes the last known direct link when in foreground.
func (t *AdaptiveTransport) OnNetworkChanged() {
	t.mu.Lock()
	failLink := t.lastFailLink
	directLink := t.directLink
	lastRaw := t.lastDirectRawHeader
	isClosed := t.closed
	isUpgraded := t.directUpgraded.Load()
	isFG := t.foreground.Load()
	t.lastFailLink = ""
	t.lastFailUntil = time.Time{}
	t.directFailCount = 0
	t.directBackoffLevel = 0
	t.directHasFailState.Store(false)
	clear(t.directDemotedLinks)
	t.stopRecoveryTimerLocked()
	t.mu.Unlock()

	if t.meshNodeFn != nil {
		if mn := t.meshNodeFn(); mn != nil {
			mn.OnNetworkChanged(pathmgr.NetworkFingerprint{})
			var peers [3]mesh.PeerID
			peerCount := 0
			addPeer := func(link string) {
				p, ok := t.meshPeerFromLink(link)
				if !ok {
					return
				}
				for i := 0; i < peerCount; i++ {
					if peers[i] == p {
						return
					}
				}
				peers[peerCount] = p
				peerCount++
			}
			addPeer(failLink)
			addPeer(directLink)
			addPeer(lastRaw)
			for i := 0; i < peerCount; i++ {
				mn.ClearDirectPathDegradation(peers[i])
			}
		}
	}
	if !isClosed && !isUpgraded && isFG && lastRaw != "" {
		t.maybeUpgradeDirectMesh(lastRaw)
	}
}

// RecordDirectFailure records a timeout, cancellation, or severe low-throughput
// error against the active direct mesh path. When consecutive failures reach
// DirectFailureThreshold, the direct path is demoted with exponential backoff
// cooldown and traffic immediately falls back to baseDial (tailscale/relay).
func (t *AdaptiveTransport) RecordDirectFailure(err error) bool {
	st := t.directState.Load()
	if st == nil || st.link == "" {
		return false
	}
	return t.recordDirectFailure(st.link, err)
}

func (t *AdaptiveTransport) recordDirectFailure(link string, err error) bool {
	return t.recordDirectFailureWithForce(link, err, false)
}

func (t *AdaptiveTransport) recordDirectFailureWithForce(link string, err error, forceDemote bool) bool {
	if link == "" {
		return false
	}
	reason := "degraded"
	if err != nil {
		reason = err.Error()
	}
	var closeFn func() error
	var demoted bool
	var matchedActive bool
	var cooldown time.Duration
	var fails int

	now := t.now()
	t.mu.Lock()
	if t.directDial != nil && t.directLink == link {
		matchedActive = true
		t.directFailCount++
		t.directHasFailState.Store(true)
		fails = t.directFailCount
		if forceDemote || t.directFailCount >= t.directFailThreshold {
			cooldown = t.nextCooldown(t.directBackoffLevel)
			if t.directBackoffLevel < maxDirectBackoffShift {
				t.directBackoffLevel++
			}
			t.directFailCount = 0
			if prevRaw := t.directRawHeader.Load(); prevRaw != nil && *prevRaw != "" {
				t.lastDirectRawHeader = *prevRaw
			} else if t.lastDirectRawHeader == "" {
				t.lastDirectRawHeader = link
			}
			closeFn = t.directClose
			t.directDial = nil
			t.directClose = nil
			t.directLink = ""
			t.directState.Store(nil)
			t.directUpgraded.Store(false)
			t.directRawHeader.Store(nil)
			t.lastFailLink = link
			t.lastFailUntil = now.Add(cooldown)
			t.directDemotedLinks[link] = true
			t.stopHealthMonitorLocked()
			demoted = true
		}
	}
	t.mu.Unlock()
	if matchedActive && t.meshNodeFn != nil {
		if mn := t.meshNodeFn(); mn != nil {
			if peer, ok := t.meshPeerFromLink(link); ok {
				mn.ReportDirectPathFailure(peer, err)
				if demoted {
					if nodeCD := mn.DirectPathCooldown(peer); nodeCD > cooldown {
						if nodeCD > t.maxCooldown {
							nodeCD = t.maxCooldown
						}
						cooldown = nodeCD
						t.mu.Lock()
						if t.lastFailLink == link {
							t.lastFailUntil = now.Add(cooldown)
						}
						t.mu.Unlock()
					}
				}
			}
		}
	}
	if demoted {
		t.mu.Lock()
		if !t.closed && !t.directUpgraded.Load() && t.lastFailLink == link {
			t.scheduleRecoveryTimerLocked(cooldown)
		}
		t.mu.Unlock()
		t.h1Tr.CloseIdleConnections()
		t.h2Tr.CloseIdleConnections()
		log.Printf("[adaptive-transport] demoted direct mesh QUIC (reason=%s, fails=%d, cooldown=%s)", reason, fails, cooldown)
		if closeFn != nil {
			go func() { _ = closeFn() }()
		}
	}
	return demoted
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
	t.demoteDirectWithCooldown(failedLink, "dial_or_transport_error")
}

func (t *AdaptiveTransport) demoteDirectWithCooldown(failedLink, reason string) {
	var closeFn func() error
	var cooldown time.Duration
	var demoted bool
	var target string
	now := t.now()
	t.mu.Lock()
	target = failedLink
	if target == "" {
		target = t.directLink
	}
	if t.directDial != nil && (target == "" || t.directLink == target) {
		cooldown = t.nextCooldown(t.directBackoffLevel)
		if t.directBackoffLevel < maxDirectBackoffShift {
			t.directBackoffLevel++
		}
		t.directFailCount = 0
		t.directHasFailState.Store(true)
		if prevRaw := t.directRawHeader.Load(); prevRaw != nil && *prevRaw != "" {
			t.lastDirectRawHeader = *prevRaw
		} else if t.lastDirectRawHeader == "" && target != "" {
			t.lastDirectRawHeader = target
		}
		closeFn = t.directClose
		t.directDial = nil
		t.directClose = nil
		t.directLink = ""
		t.directState.Store(nil)
		t.directUpgraded.Store(false)
		t.directRawHeader.Store(nil)
		if target != "" {
			t.lastFailLink = target
			t.lastFailUntil = now.Add(cooldown)
			t.directDemotedLinks[target] = true
		}
		t.stopHealthMonitorLocked()
		t.scheduleRecoveryTimerLocked(cooldown)
		demoted = true
	}
	t.mu.Unlock()
	if demoted {
		if t.meshNodeFn != nil && target != "" {
			if mn := t.meshNodeFn(); mn != nil {
				if peer, ok := t.meshPeerFromLink(target); ok {
					mn.ReportDirectPathFailure(peer, errors.New(reason))
					if nodeCD := mn.DirectPathCooldown(peer); nodeCD > cooldown {
						if nodeCD > t.maxCooldown {
							nodeCD = t.maxCooldown
						}
						cooldown = nodeCD
						t.mu.Lock()
						if t.lastFailLink == target {
							t.lastFailUntil = now.Add(cooldown)
							if !t.closed && !t.directUpgraded.Load() {
								t.scheduleRecoveryTimerLocked(cooldown)
							}
						}
						t.mu.Unlock()
					}
				}
			}
		}
		t.h1Tr.CloseIdleConnections()
		t.h2Tr.CloseIdleConnections()
		log.Printf("[adaptive-transport] demoted direct mesh QUIC (reason=%s, cooldown=%s)", reason, cooldown)
	}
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
	now := t.now()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if t.lastDirectRawHeader == rawHeader && t.lastFailLink != "" && now.Before(t.lastFailUntil) {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	directLink := sanitizeDirectMeshLink(rawHeader)
	if directLink == "" {
		return
	}
	t.mu.Lock()
	if t.closed || t.probingLink == directLink {
		t.mu.Unlock()
		return
	}
	if t.directLink == directLink {
		hdr := rawHeader
		t.directRawHeader.Store(&hdr)
		t.lastDirectRawHeader = rawHeader
		t.mu.Unlock()
		return
	}
	if t.lastFailLink == directLink && now.Before(t.lastFailUntil) {
		t.lastDirectRawHeader = rawHeader
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	if t.meshNodeFn != nil {
		if mn := t.meshNodeFn(); mn != nil {
			if peer, ok := t.meshPeerFromLink(directLink); ok {
				if nodeCD := mn.DirectPathCooldown(peer); nodeCD > 0 {
					if nodeCD > t.maxCooldown {
						nodeCD = t.maxCooldown
					}
					t.mu.Lock()
					t.lastDirectRawHeader = rawHeader
					t.lastFailLink = directLink
					t.lastFailUntil = now.Add(nodeCD)
					t.directDemotedLinks[directLink] = true
					if !t.closed && !t.directUpgraded.Load() {
						t.scheduleRecoveryTimerLocked(nodeCD)
					}
					t.mu.Unlock()
					return
				}
			}
		}
	}
	t.mu.Lock()
	if t.closed || t.probingLink == directLink || t.directLink == directLink || (t.lastFailLink == directLink && now.Before(t.lastFailUntil)) {
		t.lastDirectRawHeader = rawHeader
		t.mu.Unlock()
		return
	}
	t.lastDirectRawHeader = rawHeader
	needsRecoveryProbe := t.directDemotedLinks[directLink]
	t.probingLink = directLink
	t.mu.Unlock()

	go func() {
		probeCtx, probeCancel := context.WithTimeout(t.ctx, t.upgradeTimeout)
		defer probeCancel()
		dialFn, closeFn, err := t.directConnect(probeCtx, directLink)
		if err == nil && needsRecoveryProbe {
			if t.directProbe != nil {
				err = t.directProbe(probeCtx, dialFn)
			} else if dialFn != nil {
				conn, perr := dialFn(probeCtx)
				if perr != nil {
					err = perr
				} else if conn != nil {
					_ = conn.Close()
				}
			}
			if err != nil && closeFn != nil {
				_ = closeFn()
				closeFn = nil
			}
		}
		if err != nil {
			t.mu.Lock()
			if t.probingLink == directLink {
				t.probingLink = ""
			}
			if t.closed {
				t.mu.Unlock()
				return
			}
			cd := t.nextCooldown(t.directBackoffLevel)
			if t.directBackoffLevel < maxDirectBackoffShift {
				t.directBackoffLevel++
			}
			t.directHasFailState.Store(true)
			t.lastFailLink = directLink
			t.lastFailUntil = t.now().Add(cd)
			t.scheduleRecoveryTimerLocked(cd)
			t.mu.Unlock()
			log.Printf("[adaptive-transport] direct mesh probe failed (cooldown=%s): %v", cd, err)
			return
		}
		var oldClose func() error
		t.mu.Lock()
		if t.probingLink == directLink {
			t.probingLink = ""
		}
		if t.closed || (t.lastFailLink == directLink && t.now().Before(t.lastFailUntil)) {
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
		t.lastDirectRawHeader = rawHeader
		t.lastFailLink = ""
		t.lastFailUntil = time.Time{}
		t.directFailCount = 0
		t.directHasFailState.Store(t.directBackoffLevel != 0)
		delete(t.directDemotedLinks, directLink)
		t.stopRecoveryTimerLocked()
		t.ensureHealthMonitorLocked()
		t.mu.Unlock()
		if needsRecoveryProbe && t.meshNodeFn != nil {
			if mn := t.meshNodeFn(); mn != nil {
				if peer, ok := t.meshPeerFromLink(directLink); ok {
					mn.ClearDirectPathDegradation(peer)
				}
			}
		}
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
	directSnap := t.directState.Load()
	usedDirect := directSnap != nil && directSnap.dial != nil
	usedLink := ""
	if directSnap != nil {
		usedLink = directSnap.link
	}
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
		if usedDirect {
			if resp != nil && resp.StatusCode == http.StatusRequestTimeout {
				t.recordDirectFailure(usedLink, errors.New("http 408 request timeout"))
			} else {
				t.recordDirectSuccess(usedLink)
			}
		}
		t.observeResponse(resp)
		return resp, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || req.Context().Err() != nil || isDirectTimeoutOrCancelErr(err) {
		if usedDirect && !errors.Is(req.Context().Err(), context.Canceled) {
			t.recordDirectFailure(usedLink, err)
		}
		return nil, err
	}
	if usedDirect {
		t.demoteDirectWithCooldown(usedLink, err.Error())
		if isIdempotentRetryable(req) {
			retryTr := t.h1Tr
			if !t.disableH2C && !t.IsDirectUpgraded() && t.h2cState.Load() == h2cStateEnabled {
				retryTr = t.h2Tr
			}
			if r2, e2 := retryTr.RoundTrip(req); e2 == nil {
				t.observeResponse(r2)
				return r2, nil
			} else if retryTr == t.h2Tr {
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
	t.stopRecoveryTimerLocked()
	t.stopHealthMonitorLocked()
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
