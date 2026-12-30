package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

type tunnelRaceCandidate struct {
	Link    string `json:"link"`
	Token   string `json:"token,omitempty"`
	Primary bool   `json:"primary,omitempty"`
}

type tunnelRaceSpec struct {
	Candidates           []tunnelRaceCandidate `json:"candidates"`
	DirectTimeoutMs      int                   `json:"directTimeoutMs,omitempty"`
	StaggerMs            int                   `json:"staggerMs,omitempty"`
	DirectOnly           bool                  `json:"directOnly,omitempty"`
	OnCellular           bool                  `json:"onCellular,omitempty"`
	ProbePath            string                `json:"probePath,omitempty"`
	ProbeTimeoutMs       int                   `json:"probeTimeoutMs,omitempty"`
	UnderlayTimeoutMs    int                   `json:"underlayTimeoutMs,omitempty"`
	PrimaryPeerID        string                `json:"primaryPeerId,omitempty"`
	IndirectGraceMs      int                   `json:"indirectGraceMs,omitempty"`
	DisableIndirectGrace bool                  `json:"disableIndirectGrace,omitempty"`
	PrimaryGraceMs       int                   `json:"primaryGraceMs,omitempty"`
	DisablePrimaryGrace  bool                  `json:"disablePrimaryGrace,omitempty"`
}

const (
	defaultIndirectGrace = 100 * time.Millisecond
	maxIndirectGrace     = 500 * time.Millisecond
	defaultPrimaryGrace  = 50 * time.Millisecond
	maxPrimaryGrace      = 300 * time.Millisecond
)

func resolveRaceGrace(ms int, disabled bool, def, maxVal time.Duration) time.Duration {
	if disabled {
		return 0
	}
	if ms <= 0 {
		return def
	}
	d := time.Duration(ms) * time.Millisecond
	if d > maxVal {
		return maxVal
	}
	return d
}

func isDirectLANSource(source string) bool {
	return source == "lan" || source == "mdns"
}

func isDirectRaceSource(source string) bool {
	return source == "lan" || source == "mdns" || source == "wan" || source == "cgnat"
}

func isIndirectRaceSource(source string) bool {
	return source == "tailcat" || source == "tailscale" || source == "relay"
}

func raceOutcomeTier(out raceDialOutcome) int {
	if isDirectLANSource(out.source) {
		return 0
	}
	if isDirectRaceSource(out.source) {
		return 1
	}
	return 2
}

func shouldReplaceProvisional(cur, cand raceDialOutcome) bool {
	curTier, candTier := raceOutcomeTier(cur), raceOutcomeTier(cand)
	if candTier < curTier {
		return true
	}
	if candTier == curTier && cand.isPrimary && !cur.isPrimary {
		return true
	}
	return false
}

var cgnatIPv4Prefix = netip.MustParsePrefix("100.64.0.0/10")

func isTruePrivateLANHostPort(rawAddr string) bool {
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return false
	}
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		host = strings.Trim(s, "[]")
	}
	lower := strings.ToLower(strings.TrimSpace(host))
	if lower == "localhost" || strings.HasSuffix(lower, ".local") {
		return true
	}
	ip, perr := netip.ParseAddr(lower)
	if perr != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback()
}

func isPrivateLANHostPort(rawAddr string) bool {
	if isTruePrivateLANHostPort(rawAddr) {
		return true
	}
	s := strings.TrimSpace(rawAddr)
	if s == "" {
		return false
	}
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		host = strings.Trim(s, "[]")
	}
	ip, perr := netip.ParseAddr(strings.ToLower(strings.TrimSpace(host)))
	if perr != nil {
		return false
	}
	return cgnatIPv4Prefix.Contains(ip.Unmap())
}

func addrPriorityRank(rawAddr string) int {
	if isTruePrivateLANHostPort(rawAddr) {
		return 0
	}
	if isPrivateLANHostPort(rawAddr) {
		return 1
	}
	return 2
}

func hasTruePrivateLANAddr(addrs []string) bool {
	for _, a := range addrs {
		if isTruePrivateLANHostPort(a) {
			return true
		}
	}
	return false
}

func hasPrivateLANAddr(addrs []string) bool {
	for _, a := range addrs {
		if isPrivateLANHostPort(a) {
			return true
		}
	}
	return false
}

func isCGNATOnlyAddrs(addrs []string) bool {
	if len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if isTruePrivateLANHostPort(a) || !isPrivateLANHostPort(a) {
			return false
		}
	}
	return true
}

type raceMeshPeer struct {
	peerID       mesh.PeerID
	directAddrs  []string
	tailcatAddr  string
	relay        string
	fullLink     string
	underlayURL  string
	token        string
	targetPeerID string
	isPrimary    bool
}

type raceOtherTarget struct {
	kind         string
	link         string
	tsTarget     string
	token        string
	targetPeerID string
	isPrimary    bool
}

const (
	errCodeAuthRevoked       = "auth_revoked"
	errCodePeerTokenMismatch = "peer_token_mismatch"
	errCodeTunnelTransient   = "tunnel_transient"
	errCodeTunnelTimeout     = "tunnel_timeout"
	errCodeTunnelUnreachable = "tunnel_unreachable"
	errCodeTunnelRelayFailed = "tunnel_relay_failed"
)

type raceAggregateError struct {
	Code    string
	Message string
	Entries []mesh.RaceErrorEntry
}

func (e *raceAggregateError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func raceErrorSourcePriority(source string) int {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "relay":
		return 0
	case "tailcat":
		return 1
	case "tailscale":
		return 2
	case "wan":
		return 3
	case "cgnat":
		return 4
	case "lan":
		return 5
	case "mdns":
		return 6
	default:
		return 7
	}
}

func summarizeRaceErrors(entries []mesh.RaceErrorEntry, fallbackMsg string) error {
	if strings.TrimSpace(fallbackMsg) == "" {
		fallbackMsg = "all tunnel race candidates failed"
	}
	type bucket struct {
		source   string
		msg      string
		count    int
		priority int
		order    int
	}
	byKey := make(map[string]int, len(entries))
	buckets := make([]bucket, 0, len(entries))
	sawRemoteFallback := false
	sawRemoteNonTimeout := false
	sawRelevantTimeout := false
	sawRelevantNonTimeout := false
	for idx, e := range entries {
		if e.Err == nil {
			continue
		}
		msg := strings.TrimSpace(e.Err.Error())
		if msg == "" {
			continue
		}
		src := strings.TrimSpace(e.Source)
		key := src + "\x00" + msg
		if pos, ok := byKey[key]; ok {
			buckets[pos].count++
		} else {
			byKey[key] = len(buckets)
			buckets = append(buckets, bucket{
				source:   src,
				msg:      msg,
				count:    1,
				priority: raceErrorSourcePriority(src),
				order:    idx,
			})
		}
		lowerSrc := strings.ToLower(src)
		isTimeout := isTimeoutLikeError(e.Err)
		if lowerSrc == "relay" || lowerSrc == "tailcat" {
			sawRemoteFallback = true
			if isTimeout {
				sawRelevantTimeout = true
			} else {
				sawRemoteNonTimeout = true
				sawRelevantNonTimeout = true
			}
		} else if lowerSrc != "mdns" {
			if isTimeout {
				sawRelevantTimeout = true
			} else if !errors.Is(e.Err, context.Canceled) {
				sawRelevantNonTimeout = true
			}
		}
	}
	if len(buckets) == 0 {
		return &raceAggregateError{Code: errCodeTunnelUnreachable, Message: fallbackMsg}
	}
	slices.SortStableFunc(buckets, func(a, b bucket) int {
		if c := cmp.Compare(a.priority, b.priority); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})
	deduped := make([]mesh.RaceErrorEntry, 0, len(buckets))
	for _, b := range buckets {
		msg := b.msg
		if b.count > 1 {
			msg = fmt.Sprintf("%s (x%d)", msg, b.count)
		}
		deduped = append(deduped, mesh.RaceErrorEntry{Source: b.source, Err: errors.New(msg)})
	}
	agg := mesh.AggregateRaceErrors(deduped, fallbackMsg)
	code := errCodeTunnelUnreachable
	switch {
	case sawRemoteFallback && sawRemoteNonTimeout && !sawRelevantTimeout:
		code = errCodeTunnelRelayFailed
	case sawRelevantTimeout && !sawRemoteNonTimeout:
		code = errCodeTunnelTimeout
	case sawRemoteFallback && sawRemoteNonTimeout:
		code = errCodeTunnelRelayFailed
	case !sawRelevantNonTimeout && sawRelevantTimeout:
		code = errCodeTunnelTimeout
	}
	return &raceAggregateError{
		Code:    code,
		Message: agg.Error(),
		Entries: entries,
	}
}

type raceProbeError struct {
	Code       string
	PeerID     string
	Retryable  bool
	HTTPStatus int
	Message    string
}

func (e *raceProbeError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type raceDialOutcome struct {
	dial           func(context.Context) (net.Conn, error)
	closeClient    func() error
	token          string
	matchedLink    string
	targetPeerID   string
	isTailscale    bool
	usesSharedMesh bool
	isPrimary      bool
	source         string
	probeRTT       time.Duration
	err            error
}

var (
	meshRaceTransportFn = func() (*tunnel.MeshTransport, error) {
		return tunnel.NewMeshTransport(tunnel.MeshTransportOptions{Identity: sharedMeshIdentity(), StreamKind: mesh.StreamHTTP})
	}
	browseLANPeersForRaceFn = mesh.BrowseLANPeers
	lastFastPeerMu          sync.Mutex
	lastFastPeerID          mesh.PeerID
	lastFastPeerAddr        string
	lastFastPeerAt          time.Time
)

const lastFastPeerTTL = 10 * time.Minute

func rememberLastFastPeer(pid mesh.PeerID, addr ...string) {
	if pid.IsZero() {
		return
	}
	lastFastPeerMu.Lock()
	lastFastPeerID = pid
	if len(addr) > 0 && strings.TrimSpace(addr[0]) != "" {
		lastFastPeerAddr = strings.TrimSpace(addr[0])
	}
	lastFastPeerAt = time.Now()
	lastFastPeerMu.Unlock()
}

func currentLastFastPeer() mesh.PeerID {
	lastFastPeerMu.Lock()
	defer lastFastPeerMu.Unlock()
	if lastFastPeerID.IsZero() || time.Since(lastFastPeerAt) > lastFastPeerTTL {
		return mesh.PeerID{}
	}
	return lastFastPeerID
}

func currentLastFastPeerAddr(pid mesh.PeerID) string {
	if pid.IsZero() {
		return ""
	}
	lastFastPeerMu.Lock()
	defer lastFastPeerMu.Unlock()
	if lastFastPeerID != pid || time.Since(lastFastPeerAt) > lastFastPeerTTL {
		return ""
	}
	return lastFastPeerAddr
}

func clearLastFastPeer() {
	lastFastPeerMu.Lock()
	lastFastPeerID = mesh.PeerID{}
	lastFastPeerAddr = ""
	lastFastPeerAt = time.Time{}
	lastFastPeerMu.Unlock()
}

func resetLastFastPeerForTest() {
	clearLastFastPeer()
}

func parseTunnelRaceSpec(raw string) (tunnelRaceSpec, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return tunnelRaceSpec{}, false, nil
	}
	var spec tunnelRaceSpec
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return tunnelRaceSpec{}, true, err
	}
	return spec, true, nil
}

func prepareRaceTargets(spec tunnelRaceSpec, defaultToken string) ([]*raceMeshPeer, []raceOtherTarget) {
	meshByPeer := make(map[mesh.PeerID]*raceMeshPeer)
	var meshOrder []*raceMeshPeer
	var others []raceOtherTarget
	seenOther := make(map[string]struct{})

	addUniqueAddr := func(dst *[]string, addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return
		}
		for _, cur := range *dst {
			if cur == addr {
				return
			}
		}
		*dst = append(*dst, addr)
	}

	primaryPeerID := strings.ToLower(strings.TrimSpace(spec.PrimaryPeerID))
	for _, cand := range spec.Candidates {
		cleanLink, fragTok := tunnel.ExtractTokenFromLink(cand.Link)
		cleanLink = strings.TrimRight(strings.TrimSpace(cleanLink), "/")
		if cleanLink == "" {
			continue
		}
		tok := cmp.Or(strings.TrimSpace(cand.Token), fragTok, strings.TrimSpace(defaultToken))
		lower := strings.ToLower(cleanLink)
		if tunnel.IsMeshURL(cleanLink) {
			cleanLink, _ = extractMeshDirectTimeout(cleanLink)
			parsed, err := tunnel.ParseMeshLinkFull(cleanLink)
			if err != nil || parsed.Peer == nil || parsed.Peer.IsZero() {
				continue
			}
			pid := *parsed.Peer
			mp, ok := meshByPeer[pid]
			if !ok {
				mp = &raceMeshPeer{peerID: pid, token: tok}
				meshByPeer[pid] = mp
				meshOrder = append(meshOrder, mp)
			} else if mp.token == "" && tok != "" {
				mp.token = tok
			}
			if cand.Primary || (primaryPeerID != "" && strings.HasPrefix(strings.ToLower(pid.String()), primaryPeerID)) {
				mp.isPrimary = true
			}
			for _, a := range parsed.AllAddrs() {
				addUniqueAddr(&mp.directAddrs, a)
			}
			if mp.tailcatAddr == "" && strings.TrimSpace(parsed.TailcatAddr) != "" {
				mp.tailcatAddr = strings.TrimSpace(parsed.TailcatAddr)
			}
			if mp.relay == "" && strings.TrimSpace(parsed.Relay) != "" {
				mp.relay = strings.TrimSpace(parsed.Relay)
			}
			continue
		}
		if spec.DirectOnly {
			continue
		}
		if strings.HasPrefix(lower, "tailcat://") {
			if _, _, err := tunnel.ParseLink(cleanLink); err != nil {
				continue
			}
			if _, dup := seenOther[cleanLink]; dup {
				continue
			}
			seenOther[cleanLink] = struct{}{}
			others = append(others, raceOtherTarget{kind: "tailcat", link: cleanLink, token: tok, isPrimary: cand.Primary})
		} else if strings.HasPrefix(lower, "tailscale://") {
			tsTarget, err := tunnel.ParseTailscaleLink(cleanLink)
			if err != nil {
				continue
			}
			if _, dup := seenOther[cleanLink]; dup {
				continue
			}
			seenOther[cleanLink] = struct{}{}
			others = append(others, raceOtherTarget{kind: "tailscale", link: cleanLink, tsTarget: tsTarget, token: tok, isPrimary: cand.Primary})
		}
	}

	anyRemoteInRace := len(others) > 0
	if spec.OnCellular && !spec.DirectOnly && !anyRemoteInRace {
		for _, mp := range meshOrder {
			if mp.tailcatAddr != "" || mp.relay != "" {
				anyRemoteInRace = true
				break
			}
			for _, a := range mp.directAddrs {
				if !isPrivateLANHostPort(a) {
					anyRemoteInRace = true
					break
				}
			}
			if anyRemoteInRace {
				break
			}
		}
	}

	outMesh := make([]*raceMeshPeer, 0, len(meshOrder))
	for _, mp := range meshOrder {
		if len(mp.directAddrs) == 0 && (spec.DirectOnly || (mp.tailcatAddr == "" && mp.relay == "")) {
			continue
		}
		// On pure cellular networks, RFC1918/private LAN and Tailscale CGNAT addresses
		// silently blackhole until timeout. When any public WAN address or underlay
		// (tailcat/relay) exists on this peer—or on any other peer in the same race—
		// drop unreachable private/CGNAT addresses (and private-only offline peers) so
		// reachable WAN/underlay targets connect cleanly without noise.
		if spec.OnCellular && !spec.DirectOnly && len(mp.directAddrs) > 0 {
			publicAddrs := make([]string, 0, len(mp.directAddrs))
			for _, a := range mp.directAddrs {
				if !isPrivateLANHostPort(a) {
					publicAddrs = append(publicAddrs, a)
				}
			}
			if len(publicAddrs) > 0 || mp.tailcatAddr != "" || mp.relay != "" {
				mp.directAddrs = publicAddrs
			} else if anyRemoteInRace {
				continue
			}
		}
		if len(mp.directAddrs) > 1 {
			slices.SortStableFunc(mp.directAddrs, func(a, b string) int {
				return cmp.Compare(addrPriorityRank(a), addrPriorityRank(b))
			})
		}
		primary := ""
		var extras []string
		if len(mp.directAddrs) > 0 {
			primary = mp.directAddrs[0]
			if len(mp.directAddrs) > 1 {
				extras = mp.directAddrs[1:]
			}
		}
		mp.fullLink = tunnel.FormatMeshLinkWithOptions(mp.peerID, primary, mesh.PeerLinkOptions{
			Relay:       mp.relay,
			TailcatAddr: mp.tailcatAddr,
			ExtraAddrs:  extras,
		})
		if mp.tailcatAddr != "" || mp.relay != "" {
			mp.underlayURL = tunnel.FormatMeshLinkWithOptions(mp.peerID, "", mesh.PeerLinkOptions{
				Relay:       mp.relay,
				TailcatAddr: mp.tailcatAddr,
			})
		}
		outMesh = append(outMesh, mp)
	}
	resolvedPrimaryPeerID := strings.TrimSpace(spec.PrimaryPeerID)
	if resolvedPrimaryPeerID == "" {
		for _, mp := range outMesh {
			if mp.isPrimary {
				resolvedPrimaryPeerID = mp.peerID.String()
				break
			}
		}
	}
	if resolvedPrimaryPeerID != "" {
		for _, mp := range outMesh {
			mp.targetPeerID = resolvedPrimaryPeerID
		}
		for i := range others {
			others[i].targetPeerID = resolvedPrimaryPeerID
		}
	}
	return outMesh, others
}

func startTunnelRaceInternal(spec tunnelRaceSpec, explicitToken string) (string, string, string, error) {
	meshPeers, others := prepareRaceTargets(spec, explicitToken)
	if len(meshPeers) == 0 && len(others) == 0 {
		return "", "", "", errors.New("no valid tunnel race candidates")
	}
	if preferred := currentLastFastPeer(); !preferred.IsZero() && len(meshPeers) > 1 {
		for i, mp := range meshPeers {
			if mp.peerID == preferred && i > 0 {
				copy(meshPeers[1:i+1], meshPeers[0:i])
				meshPeers[0] = mp
				break
			}
		}
	}
	if !spec.DirectOnly {
		for _, mp := range meshPeers {
			if url, reusedTok, matched, ok := tryReusePreJoinMeshTunnel(mp.peerID.String(), mp.token); ok {
				rememberLastFastPeer(mp.peerID)
				return url, reusedTok, cmp.Or(matched, mp.fullLink), nil
			}
		}
	}

	directTimeout := 600 * time.Millisecond
	if spec.DirectTimeoutMs > 0 {
		ms := spec.DirectTimeoutMs
		if ms < 150 {
			ms = 150
		}
		if ms > 15000 {
			ms = 15000
		}
		directTimeout = time.Duration(ms) * time.Millisecond
	}
	stagger := 80 * time.Millisecond
	if spec.StaggerMs > 0 {
		ms := spec.StaggerMs
		if ms < 25 {
			ms = 25
		}
		if ms > 5000 {
			ms = 5000
		}
		stagger = time.Duration(ms) * time.Millisecond
	}
	underlayTimeout := 8 * time.Second
	if spec.OnCellular {
		underlayTimeout = 12 * time.Second
	}
	if spec.UnderlayTimeoutMs > 0 {
		ms := spec.UnderlayTimeoutMs
		if ms < 1000 {
			ms = 1000
		}
		if ms > 25000 {
			ms = 25000
		}
		underlayTimeout = time.Duration(ms) * time.Millisecond
	}
	probePath := normalizeRaceProbePath(spec.ProbePath)
	probeTimeout := 2500 * time.Millisecond
	if spec.ProbeTimeoutMs > 0 {
		ms := spec.ProbeTimeoutMs
		if ms < 150 {
			ms = 150
		}
		if ms > 5000 {
			ms = 5000
		}
		probeTimeout = time.Duration(ms) * time.Millisecond
	}

	ctx, cancel := context.WithCancel(context.Background())
	tunnelMu.Lock()
	tunnelGen++
	myGen, prevConnect := tunnelGen, connecting
	connecting, connectingIsTS = cancel, false
	tunnelMu.Unlock()
	zzIf(prevConnect != nil, func() { prevConnect() })
	tunnelOpMu.Lock()
	tunnelMu.Lock()
	stillCurrent := tunnelGen == myGen
	tunnelMu.Unlock()
	zzIf(stillCurrent, func() { stopTunnelInternalLocked() })
	tunnelOpMu.Unlock()
	if !stillCurrent || ctx.Err() != nil {
		cancel()
		return "", "", "", context.Canceled
	}

	indirectGrace := resolveRaceGrace(spec.IndirectGraceMs, spec.DisableIndirectGrace, defaultIndirectGrace, maxIndirectGrace)
	primaryGrace := resolveRaceGrace(spec.PrimaryGraceMs, spec.DisablePrimaryGrace, defaultPrimaryGrace, maxPrimaryGrace)

	outcome := dialTunnelRaceWithOptions(ctx, meshPeers, others, directTimeout, stagger, underlayTimeout, probePath, probeTimeout, spec.DirectOnly, spec.OnCellular, indirectGrace, primaryGrace)

	tunnelMu.Lock()
	zzIf(tunnelGen == myGen, func() { connecting, connectingIsTS = nil, false })
	stale := tunnelGen != myGen
	tunnelMu.Unlock()
	if outcome.err != nil {
		if !errors.Is(outcome.err, context.Canceled) {
			clearLastFastPeer()
		}
		cancel()
		zzIf(outcome.closeClient != nil, func() { _ = outcome.closeClient() })
		return "", "", "", outcome.err
	}
	if stale || ctx.Err() != nil {
		cancel()
		zzIf(outcome.closeClient != nil, func() { _ = outcome.closeClient() })
		return "", "", "", context.Canceled
	}
	tunnelOpMu.Lock()
	defer tunnelOpMu.Unlock()
	var matchedPeerID string
	if parsed, perr := tunnel.ParseMeshLinkFull(outcome.matchedLink); perr == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
		matchedPeerID = parsed.Peer.String()
		rememberLastFastPeer(*parsed.Peer, parsed.Addr)
	}
	localURL, tok, err := startTunnelServerForGenLocked(myGen, ctx, cancel, outcome.dial, outcome.closeClient, outcome.token, outcome.isTailscale, matchedPeerID, outcome.matchedLink)
	if err != nil {
		return "", "", "", err
	}
	return localURL, tok, outcome.matchedLink, nil
}

func normalizeRaceProbePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	pathOnly, query, hasQuery := strings.Cut(p, "?")
	if pathOnly == "/api/health" {
		if !hasQuery || query == "" {
			return "/api/health?checkHarnesses=0"
		}
		if !strings.Contains(query, "checkHarnesses=") {
			return p + "&checkHarnesses=0"
		}
	}
	return p
}

func isTransientRaceProbeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout awaiting response headers") ||
		strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "use of closed network connection")
}

func sanitizeRaceProbeError(err error, probeTimeout time.Duration) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var pe *raceProbeError
	if errors.As(err, &pe) {
		msg := strings.TrimSpace(pe.Message)
		if msg == "" {
			msg = "connection failed"
		}
		if !strings.HasPrefix(msg, "host health probe failed:") {
			msg = fmt.Sprintf("host health probe failed: %s", msg)
		}
		return &raceProbeError{
			Code:       pe.Code,
			PeerID:     pe.PeerID,
			Retryable:  pe.Retryable,
			HTTPStatus: pe.HTTPStatus,
			Message:    msg,
		}
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout()) ||
		strings.Contains(err.Error(), "timeout awaiting response headers") {
		return fmt.Errorf("host health probe timed out after %s", probeTimeout.Round(time.Millisecond))
	}
	msg := err.Error()
	msg = strings.ReplaceAll(msg, `Get "http://pebble.race.local`, `Get "`)
	msg = strings.ReplaceAll(msg, "http://pebble.race.local", "")
	msg = strings.ReplaceAll(msg, "net/http: ", "")
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "connection failed"
	}
	return fmt.Errorf("host health probe failed: %s", msg)
}

func raceOutcomeHostLabel(matchedLink string) string {
	clean, _ := tunnel.ExtractTokenFromLink(matchedLink)
	clean = strings.TrimRight(strings.TrimSpace(clean), "/")
	if clean == "" {
		return ""
	}
	if tunnel.IsMeshURL(clean) {
		trimmed, _ := extractMeshDirectTimeout(clean)
		if parsed, err := tunnel.ParseMeshLinkFull(trimmed); err == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
			shortID := parsed.Peer.String()
			if len(shortID) > 8 {
				shortID = shortID[:8]
			}
			addr := strings.TrimSpace(parsed.Addr)
			if addr != "" {
				return fmt.Sprintf("peer:%s@%s", shortID, addr)
			}
			if parsed.TailcatAddr != "" {
				return fmt.Sprintf("peer:%s(tailcat)", shortID)
			}
			if parsed.Relay != "" {
				return fmt.Sprintf("peer:%s(relay)", shortID)
			}
			return "peer:" + shortID
		}
	}
	lower := strings.ToLower(clean)
	if strings.HasPrefix(lower, "tailscale://") {
		if tsTarget, err := tunnel.ParseTailscaleLink(clean); err == nil && strings.TrimSpace(tsTarget) != "" {
			return tsTarget
		}
	}
	if strings.HasPrefix(lower, "tailcat://") {
		rest := clean[len("tailcat://"):]
		if idx := strings.IndexAny(rest, "/?#"); idx >= 0 {
			rest = rest[:idx]
		}
		if len(rest) > 24 {
			rest = rest[:24]
		}
		if rest != "" {
			return "tailcat:" + rest
		}
	}
	return ""
}

func isRaceProbeUnauthorizedError(err error) bool {
	if err == nil {
		return false
	}
	var pe *raceProbeError
	if errors.As(err, &pe) {
		return pe.HTTPStatus == http.StatusUnauthorized || pe.HTTPStatus == http.StatusForbidden
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "race health probe unauthorized status 401") ||
		strings.Contains(msg, "race health probe unauthorized status 403")
}

func raceOutcomePeerID(matchedLink string) string {
	clean, _ := tunnel.ExtractTokenFromLink(matchedLink)
	clean = strings.TrimRight(strings.TrimSpace(clean), "/")
	if tunnel.IsMeshURL(clean) {
		trimmed, _ := extractMeshDirectTimeout(clean)
		if parsed, err := tunnel.ParseMeshLinkFull(trimmed); err == nil && parsed.Peer != nil && !parsed.Peer.IsZero() {
			return parsed.Peer.String()
		}
	}
	return ""
}

func probeRaceOutcomeOnce(ctx context.Context, out raceDialOutcome, probePath string, attemptTimeout time.Duration) error {
	pctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return out.dial(dctx)
		},
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: attemptTimeout,
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, "http://pebble.race.local"+probePath, nil)
	if err != nil {
		return err
	}
	if tok := strings.TrimSpace(out.token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if targetPeer := strings.TrimSpace(out.targetPeerID); targetPeer != "" {
		req.Header.Set("X-Pebble-Target-Peer", targetPeer)
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		var parsed struct {
			Code      string `json:"code"`
			PeerID    string `json:"peerId"`
			Retryable *bool  `json:"retryable"`
		}
		_ = json.Unmarshal(body, &parsed)
		code := strings.TrimSpace(resp.Header.Get("X-Pebble-Error-Code"))
		if code == "" {
			code = strings.TrimSpace(parsed.Code)
		}
		peerID := strings.TrimSpace(resp.Header.Get("X-Pebble-Peer-Id"))
		if peerID == "" {
			peerID = strings.TrimSpace(parsed.PeerID)
		}
		if peerID == "" {
			peerID = raceOutcomePeerID(out.matchedLink)
		}
		if code == "" || code == "unauthorized" || code == "invalid_token" || code == "missing_token" {
			if out.targetPeerID != "" && peerID != "" &&
				!strings.EqualFold(out.targetPeerID, peerID) &&
				!strings.HasPrefix(strings.ToLower(peerID), strings.ToLower(out.targetPeerID)) &&
				!strings.HasPrefix(strings.ToLower(out.targetPeerID), strings.ToLower(peerID)) {
				code = errCodePeerTokenMismatch
			} else {
				code = errCodeAuthRevoked
			}
		} else if code == "peer_unauthorized" {
			code = errCodePeerTokenMismatch
		}
		retryable := code == errCodePeerTokenMismatch || code == errCodeTunnelTransient
		if parsed.Retryable != nil && code != errCodeAuthRevoked {
			retryable = *parsed.Retryable
		}
		msg := fmt.Sprintf("race health probe unauthorized status %d", resp.StatusCode)
		if hostLabel := raceOutcomeHostLabel(out.matchedLink); hostLabel != "" {
			msg = fmt.Sprintf("race health probe unauthorized status %d from %s", resp.StatusCode, hostLabel)
		}
		return &raceProbeError{
			Code:       code,
			PeerID:     peerID,
			Retryable:  retryable,
			HTTPStatus: resp.StatusCode,
			Message:    msg,
		}
	}
	if resp.StatusCode >= 500 {
		code := strings.TrimSpace(resp.Header.Get("X-Pebble-Error-Code"))
		if code == "" {
			code = errCodeTunnelTransient
		}
		peerID := strings.TrimSpace(resp.Header.Get("X-Pebble-Peer-Id"))
		if peerID == "" {
			peerID = raceOutcomePeerID(out.matchedLink)
		}
		return &raceProbeError{
			Code:       code,
			PeerID:     peerID,
			Retryable:  true,
			HTTPStatus: resp.StatusCode,
			Message:    fmt.Sprintf("race health probe status %d", resp.StatusCode),
		}
	}
	return nil
}

func probeRaceOutcome(ctx context.Context, out raceDialOutcome, probePath string, probeTimeout time.Duration) error {
	_, err := probeRaceOutcomeWithRTT(ctx, out, probePath, probeTimeout)
	return err
}

func probeRaceOutcomeWithRTT(ctx context.Context, out raceDialOutcome, probePath string, probeTimeout time.Duration) (time.Duration, error) {
	probePath = normalizeRaceProbePath(probePath)
	if probePath == "" || out.dial == nil {
		return 0, nil
	}
	maxAttempts := 1
	attemptTimeout := probeTimeout
	if probeTimeout >= 300*time.Millisecond {
		maxAttempts = 2
		// Give the first cold dial a 2/3 share when probeTimeout >= 1.2s so
		// Wi-Fi/mesh handshakes in the 750ms–1000ms band are not prematurely
		// aborted at 750ms and forced to restart from scratch.
		if probeTimeout >= 1200*time.Millisecond {
			attemptTimeout = (probeTimeout * 2) / 3
		} else {
			attemptTimeout = probeTimeout / 2
		}
	}
	deadline := time.Now().Add(probeTimeout)
	var lastErr error
	for attempt := range maxAttempts {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		timeout := attemptTimeout
		if attempt == maxAttempts-1 {
			if rem := time.Until(deadline); rem > 0 {
				timeout = rem
			}
		}
		start := time.Now()
		err := probeRaceOutcomeOnce(ctx, out, probePath, timeout)
		if err == nil {
			return time.Since(start), nil
		}
		lastErr = err
		if attempt+1 < maxAttempts && ctx.Err() == nil && isTransientRaceProbeError(err) {
			if rem := time.Until(deadline); rem >= 50*time.Millisecond {
				continue
			}
		}
		break
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return 0, ctx.Err()
	}
	return 0, sanitizeRaceProbeError(lastErr, probeTimeout)
}

func dialTunnelRace(ctx context.Context, meshPeers []*raceMeshPeer, others []raceOtherTarget, directTimeout, stagger, underlayTimeout time.Duration, probePath string, probeTimeout time.Duration, directOnly bool) raceDialOutcome {
	return dialTunnelRaceWithGrace(ctx, meshPeers, others, directTimeout, stagger, underlayTimeout, probePath, probeTimeout, directOnly, defaultIndirectGrace, defaultPrimaryGrace)
}

func dialTunnelRaceWithGrace(ctx context.Context, meshPeers []*raceMeshPeer, others []raceOtherTarget, directTimeout, stagger, underlayTimeout time.Duration, probePath string, probeTimeout time.Duration, directOnly bool, indirectGrace, primaryGrace time.Duration) raceDialOutcome {
	return dialTunnelRaceWithOptions(ctx, meshPeers, others, directTimeout, stagger, underlayTimeout, probePath, probeTimeout, directOnly, false, indirectGrace, primaryGrace)
}

func dialTunnelRaceWithOptions(ctx context.Context, meshPeers []*raceMeshPeer, others []raceOtherTarget, directTimeout, stagger, underlayTimeout time.Duration, probePath string, probeTimeout time.Duration, directOnly, onCellular bool, indirectGrace, primaryGrace time.Duration) raceDialOutcome {
	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	var sharedTr *tunnel.MeshTransport
	var sharedCloseOnce sync.Once
	closeShared := func() {
		if sharedTr != nil {
			sharedCloseOnce.Do(func() { _ = sharedTr.Close() })
		}
	}

	var directPeers []*raceMeshPeer
	var underlayPeers []*raceMeshPeer
	for _, mp := range meshPeers {
		if len(mp.directAddrs) > 0 {
			directPeers = append(directPeers, mp)
		}
		if !directOnly && mp.underlayURL != "" {
			underlayPeers = append(underlayPeers, mp)
		}
	}

	if len(directPeers) > 0 {
		tr, err := meshRaceTransportFn()
		if err == nil {
			sharedTr = tr
			for _, mp := range directPeers {
				if fastAddr := currentLastFastPeerAddr(mp.peerID); fastAddr != "" {
					sharedTr.Node().AddPeerHint(mp.peerID, fastAddr)
				}
				sharedTr.Node().AddPeerHint(mp.peerID, mp.directAddrs...)
			}
		} else if len(underlayPeers) == 0 && len(others) == 0 {
			return raceDialOutcome{err: err}
		} else {
			directPeers = nil
		}
	}

	enableMDNSRecovery := !onCellular && len(directPeers) > 0 && sharedTr != nil && browseLANPeersForRaceFn != nil
	totalWorkers := len(directPeers) + len(underlayPeers) + len(others)
	if enableMDNSRecovery {
		totalWorkers++
	}
	if totalWorkers == 0 {
		closeShared()
		return raceDialOutcome{err: errors.New("no dialable tunnel candidates")}
	}

	inFlightLAN := 0
	if enableMDNSRecovery {
		inFlightLAN++
	}
	inFlightPrimary := 0
	for _, mp := range directPeers {
		if hasTruePrivateLANAddr(mp.directAddrs) {
			inFlightLAN++
		}
		if mp.isPrimary {
			inFlightPrimary++
		}
	}
	for _, mp := range underlayPeers {
		if mp.isPrimary {
			inFlightPrimary++
		}
	}
	for _, ot := range others {
		if ot.isPrimary {
			inFlightPrimary++
		}
	}

	resCh := make(chan raceDialOutcome, totalWorkers)
	directDone := make(chan struct{})

	if len(directPeers) > 0 {
		var lanDirectPeers, wanDirectPeers []*raceMeshPeer
		for _, mp := range directPeers {
			if hasTruePrivateLANAddr(mp.directAddrs) {
				lanDirectPeers = append(lanDirectPeers, mp)
			} else {
				wanDirectPeers = append(wanDirectPeers, mp)
			}
		}

		var directWG sync.WaitGroup
		directWG.Add(len(directPeers))
		go func() {
			directWG.Wait()
			close(directDone)
		}()

		launchDirect := func(peer *raceMeshPeer, source string, wg *sync.WaitGroup) {
			go func() {
				defer directWG.Done()
				if wg != nil {
					defer wg.Done()
				}
				dctx, dcancel := context.WithTimeout(raceCtx, directTimeout)
				defer dcancel()
				if _, err := sharedTr.Node().DialPeerDirect(dctx, peer.peerID); err != nil {
					resCh <- raceDialOutcome{source: source, isPrimary: peer.isPrimary, err: err}
					return
				}
				cand := raceDialOutcome{
					dial:           sharedTr.DialFunc(peer.fullLink),
					closeClient:    sharedTr.Close,
					token:          peer.token,
					matchedLink:    peer.fullLink,
					targetPeerID:   peer.targetPeerID,
					usesSharedMesh: true,
					isPrimary:      peer.isPrimary,
					source:         source,
				}
				if rtt, err := probeRaceOutcomeWithRTT(raceCtx, cand, probePath, probeTimeout); err != nil {
					resCh <- raceDialOutcome{source: source, isPrimary: peer.isPrimary, err: err}
					return
				} else {
					cand.probeRTT = rtt
				}
				resCh <- cand
			}()
		}

		lanDone := make(chan struct{})
		if len(lanDirectPeers) > 0 {
			var lanWG sync.WaitGroup
			lanWG.Add(len(lanDirectPeers))
			go func() {
				lanWG.Wait()
				close(lanDone)
			}()
			for _, mp := range lanDirectPeers {
				launchDirect(mp, "lan", &lanWG)
			}
		} else {
			close(lanDone)
		}

		if len(wanDirectPeers) > 0 {
			wanSourceFor := func(mp *raceMeshPeer) string {
				if isCGNATOnlyAddrs(mp.directAddrs) {
					return "cgnat"
				}
				return "wan"
			}
			if len(lanDirectPeers) == 0 {
				for _, mp := range wanDirectPeers {
					launchDirect(mp, wanSourceFor(mp), nil)
				}
			} else {
				lanHeadStart := stagger
				if lanHeadStart > 80*time.Millisecond {
					lanHeadStart = 80 * time.Millisecond
				}
				go func() {
					timer := time.NewTimer(lanHeadStart)
					defer timer.Stop()
					select {
					case <-raceCtx.Done():
						for _, mp := range wanDirectPeers {
							directWG.Done()
							resCh <- raceDialOutcome{source: wanSourceFor(mp), isPrimary: mp.isPrimary, err: raceCtx.Err()}
						}
						return
					case <-lanDone:
					case <-timer.C:
					}
					for _, mp := range wanDirectPeers {
						launchDirect(mp, wanSourceFor(mp), nil)
					}
				}()
			}
		}
		if enableMDNSRecovery {
			browseFn := browseLANPeersForRaceFn
			peersByID := make(map[string]*raceMeshPeer, len(directPeers))
			for _, mp := range directPeers {
				peersByID[strings.ToLower(mp.peerID.String())] = mp
			}
			go func() {
				// Give cached direct IPs a brief 25ms head-start (typical LAN RTT is 2–10ms);
				// if they fail or stall (stale DHCP IP), run mDNS LAN discovery in parallel
				// rather than waiting for full timeout.
				headStart := time.NewTimer(25 * time.Millisecond)
				select {
				case <-headStart.C:
				case <-directDone:
					headStart.Stop()
				case <-raceCtx.Done():
					headStart.Stop()
					resCh <- raceDialOutcome{source: "mdns", err: raceCtx.Err()}
					return
				}
				if raceCtx.Err() != nil {
					resCh <- raceDialOutcome{source: "mdns", err: raceCtx.Err()}
					return
				}
				lanPeers, berr := browseFn(raceCtx, 450*time.Millisecond, sharedTr.PeerID().String())
				if berr != nil || len(lanPeers) == 0 || raceCtx.Err() != nil {
					resCh <- raceDialOutcome{source: "mdns", err: cmp.Or(berr, raceCtx.Err(), errors.New("mdns no matching lan peer"))}
					return
				}
				type matchedLAN struct {
					mp    *raceMeshPeer
					addrs []string
				}
				var matches []matchedLAN
				for _, lp := range lanPeers {
					mp, ok := peersByID[strings.ToLower(strings.TrimSpace(lp.PeerID))]
					if !ok || len(lp.Addrs) == 0 {
						continue
					}
					addrs := slices.Clone(lp.Addrs)
					if len(addrs) > 1 {
						slices.SortStableFunc(addrs, func(a, b string) int {
							return cmp.Compare(addrPriorityRank(a), addrPriorityRank(b))
						})
					}
					matches = append(matches, matchedLAN{mp: mp, addrs: addrs})
				}
				if len(matches) == 0 {
					resCh <- raceDialOutcome{source: "mdns", err: errors.New("mdns no matching lan peer")}
					return
				}
				// Race all matching LAN peers concurrently so a slow/dead first peer never blocks discovery.
				mdnsCtx, mdnsCancel := context.WithCancel(raceCtx)
				defer mdnsCancel()
				candCh := make(chan raceDialOutcome, len(matches))
				for _, m := range matches {
					match := m
					go func() {
						sharedTr.Node().AddPeer(match.mp.peerID, match.addrs...)
						dctx, dcancel := context.WithTimeout(mdnsCtx, directTimeout)
						_, derr := sharedTr.Node().DialPeerDirect(dctx, match.mp.peerID)
						dcancel()
						if derr != nil {
							candCh <- raceDialOutcome{err: derr}
							return
						}
						recoveredLink := tunnel.FormatMeshLinkWithOptions(match.mp.peerID, match.addrs[0], mesh.PeerLinkOptions{
							Relay:       match.mp.relay,
							TailcatAddr: match.mp.tailcatAddr,
							ExtraAddrs:  match.addrs[1:],
						})
						cand := raceDialOutcome{
							dial:           sharedTr.DialFunc(recoveredLink),
							closeClient:    sharedTr.Close,
							token:          match.mp.token,
							matchedLink:    recoveredLink,
							targetPeerID:   match.mp.targetPeerID,
							usesSharedMesh: true,
							isPrimary:      match.mp.isPrimary,
							source:         "mdns",
						}
						if rtt, perr := probeRaceOutcomeWithRTT(mdnsCtx, cand, probePath, probeTimeout); perr != nil {
							candCh <- raceDialOutcome{err: perr}
							return
						} else {
							cand.probeRTT = rtt
						}
						candCh <- cand
					}()
				}
				var lastErr error
				for range len(matches) {
					out := <-candCh
					if out.err == nil && out.dial != nil {
						mdnsCancel()
						resCh <- out
						return
					}
					if out.err != nil {
						lastErr = out.err
					}
				}
				resCh <- raceDialOutcome{source: "mdns", err: cmp.Or(lastErr, errors.New("mdns lan recovery failed"))}
			}()
		}
	} else {
		close(directDone)
	}

	if !directOnly && (len(underlayPeers) > 0 || len(others) > 0) {
		meshConnect := meshConnectFn
		tunnelConnect := tunnelConnectFn
		go func() {
			if len(directPeers) > 0 {
				timer := time.NewTimer(stagger)
				select {
				case <-directDone:
					timer.Stop()
				case <-timer.C:
				case <-raceCtx.Done():
					timer.Stop()
					for range len(underlayPeers) + len(others) {
						resCh <- raceDialOutcome{source: "underlay", err: raceCtx.Err()}
					}
					return
				}
			}
			for _, mp := range underlayPeers {
				peer := mp
				underlaySource := "tailcat"
				if peer.tailcatAddr == "" && peer.relay != "" {
					underlaySource = "relay"
				}
				go func() {
					uctx, ucancel := context.WithTimeout(raceCtx, underlayTimeout)
					dial, closeFn, err := meshConnect(uctx, peer.underlayURL)
					ucancel()
					if err != nil {
						resCh <- raceDialOutcome{source: underlaySource, isPrimary: peer.isPrimary, err: err}
						return
					}
					cand := raceDialOutcome{
						dial:         dial,
						closeClient:  closeFn,
						token:        peer.token,
						matchedLink:  peer.fullLink,
						targetPeerID: peer.targetPeerID,
						isPrimary:    peer.isPrimary,
						source:       underlaySource,
					}
					if rtt, err := probeRaceOutcomeWithRTT(raceCtx, cand, probePath, probeTimeout); err != nil {
						if closeFn != nil {
							_ = closeFn()
						}
						resCh <- raceDialOutcome{source: underlaySource, isPrimary: peer.isPrimary, err: err}
						return
					} else {
						cand.probeRTT = rtt
					}
					resCh <- cand
				}()
			}
			for _, ot := range others {
				target := ot
				go func() {
					if target.kind == "tailscale" {
						wctx, wcancel := context.WithTimeout(raceCtx, 15*time.Second)
						_, err := dialTailscaleCheck(wctx)
						wcancel()
						if err != nil {
							resCh <- raceDialOutcome{source: "tailscale", isPrimary: target.isPrimary, err: err}
							return
						}
						tsTarget := target.tsTarget
						cand := raceDialOutcome{
							dial:         func(dctx context.Context) (net.Conn, error) { return dialTailscale(dctx, tsTarget) },
							closeClient:  func() error { return nil },
							token:        target.token,
							matchedLink:  target.link,
							targetPeerID: target.targetPeerID,
							isTailscale:  true,
							isPrimary:    target.isPrimary,
							source:       "tailscale",
						}
						if rtt, err := probeRaceOutcomeWithRTT(raceCtx, cand, probePath, probeTimeout); err != nil {
							resCh <- raceDialOutcome{source: "tailscale", isPrimary: target.isPrimary, err: err}
							return
						} else {
							cand.probeRTT = rtt
						}
						resCh <- cand
						return
					}
					uctx, ucancel := context.WithTimeout(raceCtx, underlayTimeout)
					dial, closeFn, err := tunnelConnect(uctx, target.link)
					ucancel()
					if err != nil {
						resCh <- raceDialOutcome{source: target.kind, isPrimary: target.isPrimary, err: err}
						return
					}
					cand := raceDialOutcome{
						dial:         dial,
						closeClient:  closeFn,
						token:        target.token,
						matchedLink:  target.link,
						targetPeerID: target.targetPeerID,
						isPrimary:    target.isPrimary,
						source:       target.kind,
					}
					if rtt, err := probeRaceOutcomeWithRTT(raceCtx, cand, probePath, probeTimeout); err != nil {
						if closeFn != nil {
							_ = closeFn()
						}
						resCh <- raceDialOutcome{source: target.kind, isPrimary: target.isPrimary, err: err}
						return
					} else {
						cand.probeRTT = rtt
					}
					resCh <- cand
				}()
			}
		}()
	}

	hasPrimaryFlag := false
	for _, mp := range meshPeers {
		if mp.isPrimary {
			hasPrimaryFlag = true
			break
		}
	}
	if !hasPrimaryFlag {
		for _, ot := range others {
			if ot.isPrimary {
				hasPrimaryFlag = true
				break
			}
		}
	}

	var provisional *raceDialOutcome
	var graceTimer *time.Timer
	var graceC <-chan time.Time
	var lastErr error
	var lastUnauthErr error
	var primaryUnauthErr error
	primaryNonUnauthFailed := false
	var errEntries []mesh.RaceErrorEntry
	received := 0

	stopGraceTimer := func() {
		if graceTimer != nil {
			if !graceTimer.Stop() {
				select {
				case <-graceTimer.C:
				default:
				}
			}
			graceTimer = nil
			graceC = nil
		}
	}
	closeLoser := func(o raceDialOutcome) {
		if o.err == nil && o.closeClient != nil && !o.usesSharedMesh {
			_ = o.closeClient()
		}
	}
	neededGrace := func(p *raceDialOutcome) time.Duration {
		var wait time.Duration
		if isIndirectRaceSource(p.source) && inFlightLAN > 0 && indirectGrace > 0 {
			wait = indirectGrace
		}
		if hasPrimaryFlag && !p.isPrimary && inFlightPrimary > 0 && primaryGrace > 0 {
			if primaryGrace > wait {
				wait = primaryGrace
			}
		}
		return wait
	}
	finalizeWinner := func(w raceDialOutcome) raceDialOutcome {
		stopGraceTimer()
		raceCancel()
		go func(rem int, winnerUsesShared bool) {
			if !winnerUsesShared {
				closeShared()
			}
			for range rem {
				loser := <-resCh
				closeLoser(loser)
			}
		}(totalWorkers-received, w.usesSharedMesh)
		return w
	}

	for received < totalWorkers {
		var out raceDialOutcome
		select {
		case out = <-resCh:
		case <-graceC:
			if provisional != nil {
				return finalizeWinner(*provisional)
			}
			stopGraceTimer()
			continue
		case <-ctx.Done():
			stopGraceTimer()
			raceCancel()
			if provisional != nil {
				closeLoser(*provisional)
			}
			go func(rem int) {
				closeShared()
				for range rem {
					loser := <-resCh
					closeLoser(loser)
				}
			}(totalWorkers - received)
			return raceDialOutcome{err: ctx.Err()}
		}
		received++
		if isDirectLANSource(out.source) && inFlightLAN > 0 {
			inFlightLAN--
		}
		if out.isPrimary && out.source != "mdns" && inFlightPrimary > 0 {
			inFlightPrimary--
		}
		if out.err == nil && out.dial != nil {
			if provisional == nil {
				w := out
				provisional = &w
				wait := neededGrace(provisional)
				if wait == 0 {
					return finalizeWinner(*provisional)
				}
				graceTimer = time.NewTimer(wait)
				graceC = graceTimer.C
				continue
			}
			if shouldReplaceProvisional(*provisional, out) {
				closeLoser(*provisional)
				w := out
				provisional = &w
				if neededGrace(provisional) == 0 {
					return finalizeWinner(*provisional)
				}
				continue
			}
			closeLoser(out)
			if neededGrace(provisional) == 0 {
				return finalizeWinner(*provisional)
			}
			continue
		}
		closeLoser(out)
		if out.err != nil {
			lastErr = out.err
			if isRaceProbeUnauthorizedError(out.err) {
				lastUnauthErr = out.err
				if out.isPrimary {
					primaryUnauthErr = out.err
				}
			} else if out.isPrimary {
				primaryNonUnauthFailed = true
			}
			errEntries = append(errEntries, mesh.RaceErrorEntry{Source: out.source, Err: out.err})
		}
		if provisional != nil && neededGrace(provisional) == 0 {
			return finalizeWinner(*provisional)
		}
	}
	if provisional != nil {
		return finalizeWinner(*provisional)
	}
	stopGraceTimer()
	closeShared()
	if hasPrimaryFlag {
		if primaryUnauthErr != nil {
			return raceDialOutcome{err: primaryUnauthErr}
		}
		if lastUnauthErr != nil && !primaryNonUnauthFailed {
			return raceDialOutcome{err: lastUnauthErr}
		}
		if lastUnauthErr != nil && primaryNonUnauthFailed {
			// A sibling peer rejected the primary host's token while the primary host
			// itself failed with a transient network/timeout error. Never mask the
			// primary timeout as a fatal 401/403 unauthorized error.
			for i := range errEntries {
				if isRaceProbeUnauthorizedError(errEntries[i].Err) {
					errEntries[i].Err = errors.New("sibling peer rejected token")
				}
			}
		}
	} else if lastUnauthErr != nil {
		return raceDialOutcome{err: lastUnauthErr}
	}
	if len(errEntries) > 0 {
		return raceDialOutcome{err: summarizeRaceErrors(errEntries, "all tunnel race candidates failed")}
	}
	if lastErr == nil {
		lastErr = errors.New("all tunnel race candidates failed")
	}
	return raceDialOutcome{err: lastErr}
}
