package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jarvisluk/pebble-kit/compat"
	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/pairing"
	"io"
	"net"
	"net/http"
	"os"
	"rsc.io/qr"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultMeshInviteTTL, maxMeshInviteTTL, maxMeshInviteUses, defaultLANJoinRequestTTL, maxPendingLANJoinRequests, lanJoinRateWindow, lanJoinMaxPerIPPerWindow = 120 * time.Second, 60 * time.Minute, 10, 90 * time.Second, 5, time.Minute, 5

type meshInviteRecord struct {
	ID           string    `json:"id"`
	EnrollToken  string    `json:"-"`
	URI          string    `json:"uri"`
	MeshID       string    `json:"meshId,omitempty"`
	MeshSize     int       `json:"meshSize,omitempty"`
	PeerCount    int       `json:"peerCount,omitempty"`
	PebbleLinked bool      `json:"pebbleLinked"`
	PullEnroll   bool      `json:"-"`
	MeshLink     string    `json:"meshLink,omitempty"`
	TailcatLink  string    `json:"tailcatLink,omitempty"`
	Channels     []string  `json:"channels,omitempty"`
	QRURL        string    `json:"qrUrl"`
	CreatedAt    time.Time `json:"createdAt"`
	ExpiresAt    time.Time `json:"expiresAt"`
	MaxUses      int       `json:"maxUses"`
	UsedCount    int       `json:"usedCount"`
}
type meshInviteUsedEvent struct {
	InviteID      string `json:"inviteId"`
	DeviceName    string `json:"deviceName"`
	OS            string `json:"os,omitempty"`
	Role          string `json:"role,omitempty"`
	UsedCount     int    `json:"usedCount"`
	MaxUses       int    `json:"maxUses"`
	RemainingUses int    `json:"remainingUses"`
	Exhausted     bool   `json:"exhausted"`
	JoinedAt      string `json:"joinedAt"`
}
type meshJoinBootstrap struct {
	MeshID             string              `json:"meshId"`
	ClusterFingerprint string              `json:"clusterFingerprint,omitempty"`
	RemoteHostID       string              `json:"remoteHostId"`
	InviterPeerID      string              `json:"inviterPeerId"`
	InviterName        string              `json:"inviterName"`
	MeshLink           string              `json:"meshLink"`
	FallbackLinks      []string            `json:"fallbackLinks,omitempty"`
	Token              string              `json:"token,omitempty"`
	Role               string              `json:"role"`
	PebbleLinked       bool                `json:"pebbleLinked"`
	PeerCount          int                 `json:"peerCount,omitempty"`
	ServerVersion      string              `json:"serverVersion,omitempty"`
	ServerApp          string              `json:"serverApp,omitempty"`
	ProtocolVersion    int                 `json:"protocolVersion,omitempty"`
	MinClientProtocol  int                 `json:"minClientProtocol,omitempty"`
	Capabilities       []string            `json:"capabilities,omitempty"`
	Compat             *compat.Report      `json:"compat,omitempty"`
	Peers              []meshBootstrapPeer `json:"peers,omitempty"`
}
type meshBootstrapPeer struct {
	HostID       string `json:"hostId,omitempty"`
	PeerID       string `json:"peerId,omitempty"`
	Name         string `json:"name"`
	PriorityTier string `json:"priorityTier,omitempty"`
	Link         string `json:"link,omitempty"`
	Online       bool   `json:"online"`
}
type lanJoinRequestRecord struct {
	ID                string         `json:"id"`
	PeerID            string         `json:"peerId"`
	Name              string         `json:"name"`
	OS                string         `json:"os,omitempty"`
	Arch              string         `json:"arch,omitempty"`
	App               string         `json:"app,omitempty"`
	Version           string         `json:"version,omitempty"`
	ProtocolVersion   int            `json:"protocolVersion,omitempty"`
	Compat            *compat.Report `json:"compat,omitempty"`
	Role              string         `json:"role"`
	PriorityTier      string         `json:"priorityTier,omitempty"`
	ListenAddrs       []string       `json:"listenAddrs,omitempty"`
	SASCode           string         `json:"sasCode"`
	Status            string         `json:"status"`
	SourceAddr        string         `json:"sourceAddr,omitempty"`
	Direction              string         `json:"direction,omitempty"`
	TargetMeshID           string         `json:"targetMeshId,omitempty"`
	TargetMeshName         string         `json:"targetMeshName,omitempty"`
	TargetInviteURI        string         `json:"-"`
	targetPebbleLinked     *bool
	currentPeerCount       int
	requireNonEmptyConfirm bool
	CreatedAt              time.Time      `json:"createdAt"`
	ExpiresAt         time.Time      `json:"expiresAt"`
	nonce             string
	includeBootstrap  bool
	bootstrap         *meshJoinBootstrap
	appBootstrap      any
	bootstrapConsumed bool
	notifyCh          chan struct{}
	expireTimer       *time.Timer
}

func (r *lanJoinRequestRecord) signalResolvedLocked() {
	if r == nil {
		return
	}
	if r.expireTimer != nil {
		r.expireTimer.Stop()
		r.expireTimer = nil
	}
	if r.notifyCh == nil {
		return
	}
	select {
	case <-r.notifyCh:
	default:
		close(r.notifyCh)
	}
}

func joinRequestConflictCode(status string) string {
	if status == "expired" {
		return "join_request_expired"
	}
	return "join_request_already_resolved"
}

func (s *HTTPServer) scheduleLANJoinRequestExpiryLocked(rec *lanJoinRequestRecord) {
	if rec == nil {
		return
	}
	ttl := time.Until(rec.ExpiresAt)
	if ttl < 0 {
		ttl = 0
	}
	id := rec.ID
	rec.expireTimer = time.AfterFunc(ttl, func() {
		s.meshOnboard.mu.Lock()
		cur := s.meshOnboard.joinReqs[id]
		if cur != rec || cur.Status != "pending" {
			s.meshOnboard.mu.Unlock()
			return
		}
		cur.Status = "expired"
		cur.expireTimer = nil
		cur.signalResolvedLocked()
		view := toLANJoinRequestView(cur)
		s.meshOnboard.mu.Unlock()
		if s.hub != nil {
			s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
		}
	})
}

type lanJoinRequestView struct {
	ID              string         `json:"id"`
	PeerID          string         `json:"peerId"`
	Name            string         `json:"name"`
	OS              string         `json:"os,omitempty"`
	Arch            string         `json:"arch,omitempty"`
	App             string         `json:"app,omitempty"`
	Version         string         `json:"version,omitempty"`
	ProtocolVersion int            `json:"protocolVersion,omitempty"`
	Compat          *compat.Report `json:"compat,omitempty"`
	Role            string         `json:"role"`
	PriorityTier    string         `json:"priorityTier,omitempty"`
	SASCode         string         `json:"sasCode"`
	Status          string         `json:"status"`
	Source          string         `json:"source,omitempty"`
	Direction              string         `json:"direction,omitempty"`
	TargetMeshID           string         `json:"targetMeshId,omitempty"`
	TargetMeshName         string         `json:"targetMeshName,omitempty"`
	CurrentPeerCount       int            `json:"currentPeerCount,omitempty"`
	RequireNonEmptyConfirm bool           `json:"requireNonEmptyConfirm,omitempty"`
	CreatedAt              string         `json:"createdAt"`
	ExpiresAt       string         `json:"expiresAt"`
}

const (
	localMeshAddrsCacheTTL = 5 * time.Second
)

type meshOnboardingState struct {
	mu               sync.Mutex
	invites          map[string]*meshInviteRecord
	joinReqs         map[string]*lanJoinRequestRecord
	rateByIP         map[string][]time.Time
	lanAdv           *mesh.LANDiscoveryAdvertiser
	lanAdvClosed     bool
	browseFn         func(ctx context.Context, timeout time.Duration, excludePeerID string) ([]mesh.LANDiscoveredPeer, error)
	joinByInviteFn   func(ctx context.Context, rawLink string, opts tunnel.MeshJoinClientOptions) (tunnel.MeshBootstrapResult, error)
	verifyPullJoinFn func(ctx context.Context, bs tunnel.MeshBootstrapResult, opts tunnel.MeshVerifyClientOptions) error
	profileStoreOnce sync.Once
	profileStore     *mesh.ProfileStore
	addrsCacheMu     sync.Mutex
	addrsCachePeerID string
	addrsCachePort   int
	addrsCacheAt     time.Time
	addrsCacheVal    []string
}

func (s *HTTPServer) clusterFingerprint() string {
	if s == nil || s.hub == nil {
		return ""
	}
	return s.hub.ClusterFingerprint()
}
func (s *HTTPServer) meshFingerprint() string {
	if s == nil {
		return ""
	}
	if s.hub != nil {
		if id := s.hub.GenesisMeshID(); id != "" {
			return id
		}
	}
	return mesh.MeshIDFromSeed(s.selfHostID())
}
func (s *HTTPServer) localMeshPort() int {
	if s == nil || s.hub == nil {
		return 0
	}
	mn := s.hub.MeshNode()
	if mn == nil || mn.LocalAddr() == nil {
		return 0
	}
	_, portStr, err := net.SplitHostPort(mn.LocalAddr().String())
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(portStr)
	return p
}
func (s *HTTPServer) localDeviceDisplayName() string {
	if s != nil && s.hub != nil {
		if name := mesh.CleanDisplayHostname(s.hub.NodeSettings().Name); name != "" {
			return name
		}
	}
	if h, err := os.Hostname(); err == nil {
		if clean := mesh.CleanDisplayHostname(h); clean != "" {
			return clean
		}
	}
	return strings.TrimSpace(s.selfHostID())
}

func isLoopbackBindHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (s *HTTPServer) cachedMeshPeerCount() int {
	if s == nil {
		return 0
	}
	seen := make(map[string]struct{})
	if selfID := strings.TrimSpace(s.selfHostID()); selfID != "" {
		seen[selfID] = struct{}{}
	}
	for _, p := range s.configuredPeerHosts() {
		if id := strings.TrimSpace(p.ID); id != "" {
			seen[id] = struct{}{}
		}
	}
	s.fleetObsMu.Lock()
	for id := range s.fleetPeerObs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			seen[trimmed] = struct{}{}
		}
	}
	s.fleetObsMu.Unlock()
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			for _, pid := range mn.ConnectedPeers() {
				if trimmed := strings.TrimSpace(pid.String()); trimmed != "" {
					seen["peer:"+trimmed] = struct{}{}
				}
			}
		}
	}
	if len(seen) == 0 {
		return 1
	}
	return len(seen)
}

func (s *HTTPServer) localPairingNodeContext() mesh.PairingNodeContext {
	peerID := ""
	hasMesh := false
	if s != nil && s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			peerID = mn.PeerID().String()
			hasMesh = true
		}
	}
	if peerID == "" && s != nil {
		peerID = strings.TrimSpace(s.selfHostID())
	}
	meshSize := max(1, s.cachedMeshPeerCount())
	pebbleLinked := hasMesh
	return mesh.PairingNodeContext{
		PeerID:       peerID,
		MeshID:       s.meshFingerprint(),
		MeshName:     s.localDeviceDisplayName(),
		MeshSize:     meshSize,
		PeerCount:    max(0, meshSize-1),
		PebbleLinked: &pebbleLinked,
		Addrs:        s.collectLocalAdvertisableMeshAddrs(),
	}
}

func (s *HTTPServer) resolvePairingDirection(target mesh.PairingNodeContext) mesh.PairingDirection {
	return mesh.ResolvePairingDirectionWithContext(s.localPairingNodeContext(), target)
}

func buildPullInitiatorContext(inv mesh.InvitePayload, fallbackPeerID, targetMeshID, targetMeshName string, bodyLinked *bool) mesh.PairingNodeContext {
	linked := inv.PebbleLinked
	if linked == nil {
		linked = bodyLinked
	}
	meshSize := inv.MeshSize
	if meshSize <= 0 && inv.PeerCount > 0 {
		meshSize = inv.PeerCount + 1
	}
	return mesh.PairingNodeContext{
		PeerID:       cmp.Or(strings.TrimSpace(inv.PeerID), strings.TrimSpace(fallbackPeerID)),
		MeshID:       cmp.Or(strings.TrimSpace(targetMeshID), strings.TrimSpace(inv.MeshID)),
		MeshName:     cmp.Or(strings.TrimSpace(targetMeshName), strings.TrimSpace(inv.Name)),
		MeshSize:     meshSize,
		PeerCount:    inv.PeerCount,
		PebbleLinked: linked,
		Addrs:        append([]string(nil), inv.Addrs...),
	}
}

func writePairingPreflightError(w http.ResponseWriter, err error) {
	var pe *mesh.PairingPreflightError
	if errors.As(err, &pe) && pe != nil {
		payload := map[string]any{
			"error": pe.Error(),
			"code":  pe.Code,
		}
		if pe.LocalMeshID != "" {
			payload["localMeshId"] = pe.LocalMeshID
		}
		if pe.TargetMeshID != "" {
			payload["targetMeshId"] = pe.TargetMeshID
		}
		if pe.TargetPeerCount > 0 {
			payload["targetPeerCount"] = pe.TargetPeerCount
		}
		if pe.RequireConfirmation {
			payload["requireConfirmation"] = true
		}
		writeJSON(w, http.StatusConflict, payload)
		return
	}
	code := mesh.PairingPreflightErrorCode(err)
	if code == "" {
		code = "pairing_preflight_blocked"
	}
	writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": code})
}
func (s *HTTPServer) collectLocalAdvertisableMeshAddrs() []string {
	port := s.localMeshPort()
	if port <= 0 {
		return nil
	}
	peerID := ""
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			peerID = mn.PeerID().String()
		}
	}
	now := time.Now()
	s.meshOnboard.addrsCacheMu.Lock()
	if s.meshOnboard.addrsCachePeerID == peerID &&
		s.meshOnboard.addrsCachePort == port &&
		!s.meshOnboard.addrsCacheAt.IsZero() &&
		now.Sub(s.meshOnboard.addrsCacheAt) < localMeshAddrsCacheTTL {
		cached := append([]string(nil), s.meshOnboard.addrsCacheVal...)
		s.meshOnboard.addrsCacheMu.Unlock()
		return cached
	}
	s.meshOnboard.addrsCacheMu.Unlock()

	portStr := strconv.Itoa(port)
	var out []string
	seen := make(map[string]struct{})
	addIP := func(ip net.IP) {
		a := net.JoinHostPort(ip.String(), portStr)
		if _, ok := seen[a]; ok {
			return
		}
		seen[a], out = struct{}{}, append(out, a)
	}
	const maxLANv4, maxPubV6 = 2, 2
	lanCount := 0
	for _, ip := range mesh.CollectLANIPv4s() {
		if lanCount >= maxLANv4 {
			break
		}
		addIP(ip)
		lanCount++
	}
	v6Count := 0
	for _, ip := range mesh.CollectPublicIPv6s() {
		if v6Count >= maxPubV6 {
			break
		}
		addIP(ip)
		v6Count++
	}
	if len(out) == 0 && s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil && mn.LocalAddr() != nil {
			if a := strings.TrimSpace(mn.LocalAddr().String()); a != "" {
				out = append(out, a)
			}
		}
	}
	s.meshOnboard.addrsCacheMu.Lock()
	s.meshOnboard.addrsCachePeerID = peerID
	s.meshOnboard.addrsCachePort = port
	s.meshOnboard.addrsCacheAt = now
	s.meshOnboard.addrsCacheVal = append([]string(nil), out...)
	s.meshOnboard.addrsCacheMu.Unlock()
	return out
}
func (s *HTTPServer) attachLANDiscoveryAdvertiser(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	if la := mn.LocalAddr(); la != nil {
		host := strings.TrimSpace(la.String())
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
			return
		}
	}
	s.meshOnboard.mu.Lock()
	if s.meshOnboard.lanAdvClosed || s.meshOnboard.lanAdv != nil {
		s.meshOnboard.mu.Unlock()
		return
	}
	s.meshOnboard.mu.Unlock()
	adv, err := mesh.StartLANDiscoveryAdvertiserWithObserver(func() (mesh.LANServiceInfo, bool) {
		if s.hub == nil {
			return mesh.LANServiceInfo{}, false
		}
		curNode := s.hub.MeshNode()
		if curNode == nil {
			return mesh.LANServiceInfo{}, false
		}
		mport := s.localMeshPort()
		if mport <= 0 {
			return mesh.LANServiceInfo{}, false
		}
		ns := s.hub.NodeSettings()
		s.cfgMu.RLock()
		hhost := s.cfg.Host
		hport := s.cfg.Port
		s.cfgMu.RUnlock()
		// Only advertise HTTPPort on LAN when the HTTP server is actually bound
		// to a non-loopback address; otherwise clients would try to dial an unreachable LAN port.
		advertisedHTTPPort := 0
		if !isLoopbackBindHost(hhost) && hport > 0 {
			advertisedHTTPPort = hport
		}
		displayName := s.localDeviceDisplayName()
		return mesh.LANServiceInfo{
			PeerID:       curNode.PeerID().String(),
			MeshID:       s.meshFingerprint(),
			HostID:       s.selfHostID(),
			Name:         displayName,
			Hostname:     displayName,
			OS:           runtime.GOOS,
			Arch:         runtime.GOARCH,
			Service:      "pebble",
			PriorityTier: ns.PriorityTier,
			MeshPort:     mport,
			HTTPPort:     advertisedHTTPPort,
			MeshPeers:    s.cachedMeshPeerCount(),
			Version:      protocol.AppVersion,
		}, true
	}, s.onLANDiscoveredPeer)
	if err != nil {
		return
	}
	s.meshOnboard.mu.Lock()
	if s.meshOnboard.lanAdvClosed || s.meshOnboard.lanAdv != nil {
		s.meshOnboard.mu.Unlock()
		_ = adv.Close()
		return
	}
	s.meshOnboard.lanAdv = adv
	s.meshOnboard.mu.Unlock()
}
func (s *HTTPServer) stopLANDiscoveryAdvertiser() {
	if s == nil {
		return
	}
	s.meshOnboard.mu.Lock()
	s.meshOnboard.lanAdvClosed = true
	adv := s.meshOnboard.lanAdv
	s.meshOnboard.lanAdv = nil
	s.meshOnboard.mu.Unlock()
	if adv != nil {
		_ = adv.Close()
	}
}
func (s *HTTPServer) pruneMeshOnboardingLocked(now time.Time) {
	for id, inv := range s.meshOnboard.invites {
		if now.After(inv.ExpiresAt) || inv.UsedCount >= inv.MaxUses {
			delete(s.meshOnboard.invites, id)
		}
	}
	for id, req := range s.meshOnboard.joinReqs {
		if req.Status == "pending" && now.After(req.ExpiresAt) {
			req.Status = "expired"
			req.signalResolvedLocked()
		}
		if now.After(req.ExpiresAt.Add(2 * time.Minute)) {
			req.signalResolvedLocked()
			delete(s.meshOnboard.joinReqs, id)
		}
	}
	cutoff := now.Add(-lanJoinRateWindow)
	for ip, stamps := range s.meshOnboard.rateByIP {
		kept := stamps[:0]
		for _, ts := range stamps {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(s.meshOnboard.rateByIP, ip)
		} else {
			s.meshOnboard.rateByIP[ip] = kept
		}
	}
}
func (s *HTTPServer) effectiveTailcatMeshAddr(mn *mesh.Node) (string, string) {
	s.tailcat.mu.Lock()
	tcState, tcLink := s.tailcat.state, strings.TrimSpace(s.tailcat.link)
	s.tailcat.mu.Unlock()
	tcAddr := ""
	if mn != nil {
		if tcAddr = strings.TrimSpace(mn.AdvertisedTailcatAddr()); tcAddr == "" && tcState == "ready" {
			s.attachTailcatMeshUnderlay(mn)
			tcAddr = strings.TrimSpace(mn.AdvertisedTailcatAddr())
		}
	}
	if tcAddr == "" && tcLink != "" {
		if parsedAddr, _, err := tunnel.ParseLink(tcLink); err == nil {
			tcAddr = strings.TrimSpace(string(parsedAddr))
		}
	}
	return tcAddr, tcLink
}
func (s *HTTPServer) mintPairedDeviceToken(peerID, deviceName, platform, role string) (string, config.DeviceTokenConfig, error) {
	var rawBytes [32]byte
	if _, err := rand.Read(rawBytes[:]); err != nil {
		return "", config.DeviceTokenConfig{}, fmt.Errorf("generate device token: %w", err)
	}
	rawToken := "pbd_" + hex.EncodeToString(rawBytes[:])
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := "sha256:" + hex.EncodeToString(sum[:])
	idTok, err := mesh.RandomHexToken(8)
	if err != nil {
		return "", config.DeviceTokenConfig{}, fmt.Errorf("generate device token id: %w", err)
	}
	cleanName := cmp.Or(strings.TrimSpace(deviceName), "Paired Device")
	scopes := []string{"api"}
	dt := config.DeviceTokenConfig{
		ID:         "dev_" + idTok,
		PeerID:     strings.TrimSpace(peerID),
		Name:       cleanName,
		DeviceName: cleanName,
		Platform:   strings.TrimSpace(platform),
		TokenHash:  tokenHash,
		Scopes:     scopes,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		Revoked:    false,
	}
	s.cfgMu.Lock()
	s.cfg.DeviceTokens = append(s.cfg.DeviceTokens, dt)
	s.addDeviceTokenToIndexLocked(dt, sum)
	s.cfgMu.Unlock()
	if s.hub != nil {
		if err := s.hub.UpsertDeviceToken(dt); err != nil {
			return "", config.DeviceTokenConfig{}, err
		}
	}
	s.invalidatePortableExportCache()
	return rawToken, dt, nil
}

// handleUpgradeDeviceToken lets legacy clients authenticated with a per-host
// apiToken silently exchange it for a cluster-synced pbd_* deviceToken without
// requiring the user to re-scan a QR code.
func (s *HTTPServer) handleUpgradeDeviceToken(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalDevice {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"alreadyUpgraded": true,
			"tokenId":         p.TokenID,
		})
		return
	}
	if p.Kind != principalAdmin || p.IsChief || extractBearerOrCookieToken(r) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "only legacy apiToken sessions can upgrade to a cluster device token",
		})
		return
	}
	var body struct {
		DeviceName string `json:"deviceName"`
		Platform   string `json:"platform"`
		PeerID     string `json:"peerId"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	rawToken, dt, err := s.mintPairedDeviceToken(body.PeerID, body.DeviceName, body.Platform, "client")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"token":   rawToken,
		"tokenId": dt.ID,
	})
}
func (s *HTTPServer) buildMeshBootstrapPayload(role, deviceToken string) meshJoinBootstrap {
	var inviterPeerID, meshLink string
	var fallbackLinks []string
	var peersOut []meshBootstrapPeer
	var tcAddr, tcLink string
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			inviterPeerID = mn.PeerID().String()
			addrs, relay := s.collectLocalAdvertisableMeshAddrs(), ""
			if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil {
				relay = cfg.Mesh.EffectiveRelayAddr()
			}
			if tcAddr, tcLink = s.effectiveTailcatMeshAddr(mn); len(addrs) > 0 {
				meshLink = mesh.FormatPeerLinkWithOptions(mn.PeerID(), addrs[0], mesh.PeerLinkOptions{Relay: relay, TailcatAddr: tcAddr, ExtraAddrs: addrs[1:]})
				for _, extra := range addrs[1:] {
					fallbackLinks = append(fallbackLinks, mesh.FormatPeerLinkWithOptions(mn.PeerID(), extra, mesh.PeerLinkOptions{Relay: relay, TailcatAddr: tcAddr}))
				}
			} else {
				meshLink = mn.Link()
			}
		}
	}
	if tcLink == "" {
		s.tailcat.mu.Lock()
		tcLink = strings.TrimSpace(s.tailcat.link)
		s.tailcat.mu.Unlock()
	}
	if tcLink != "" {
		fallbackLinks = append(fallbackLinks, tcLink)
	}
	seenLinks := map[string]struct{}{meshLink: {}}
	if addFallback := func(l string) {
		if l = strings.TrimSpace(l); l == "" {
			return
		}
		if _, ok := seenLinks[l]; ok {
			return
		}
		seenLinks[l], fallbackLinks = struct{}{}, append(fallbackLinks, l)
	}; s.hub != nil {
		ns := s.hub.NodeSettings()
		peersOut = append(peersOut, meshBootstrapPeer{HostID: s.selfHostID(), PeerID: inviterPeerID, Name: s.localDeviceDisplayName(), PriorityTier: ns.PriorityTier, Link: meshLink, Online: true})
		if cfg := s.hub.Config(); cfg != nil && cfg.Sync != nil {
			for _, sp := range cfg.Sync.Peers {
				u := strings.TrimSpace(sp.URL)
				if u != "" {
					addFallback(u)
				}
				name := strings.TrimSpace(sp.Label)
				zzSet(name == "", &name, strings.TrimSpace(sp.ID))
				peersOut = append(peersOut, meshBootstrapPeer{HostID: strings.TrimSpace(sp.ID), Name: name, Link: u, Online: true})
			}
		}
	}
	return meshJoinBootstrap{
		MeshID:             s.meshFingerprint(),
		ClusterFingerprint: s.clusterFingerprint(),
		RemoteHostID:       s.selfHostID(),
		InviterPeerID:      inviterPeerID,
		InviterName:        s.localDeviceDisplayName(),
		MeshLink:           meshLink,
		FallbackLinks:      fallbackLinks,
		Token:              deviceToken,
		Role:               role,
		PebbleLinked:       true,
		PeerCount:          max(0, s.cachedMeshPeerCount()-1),
		ServerVersion:      protocol.AppVersion,
		ServerApp:          compat.AppPebble,
		ProtocolVersion:    protocol.CurrentProtocol,
		MinClientProtocol:  protocol.MinClientProtocol,
		Capabilities:       protocol.ServerCapabilities(false),
		Peers:              peersOut,
	}
}

func (s *HTTPServer) evaluateJoinCompat(r *http.Request, bodyApp, bodyVersion string, bodyProto int, bodyCaps []string) compat.Report {
	hdrDesc := compat.ParseRequestDescriptor(r)
	remoteApp := compat.NormalizeApp(cmp.Or(strings.TrimSpace(bodyApp), hdrDesc.App))
	remoteVer := cmp.Or(strings.TrimSpace(bodyVersion), hdrDesc.Version)
	remoteProto := bodyProto
	if remoteProto <= 0 {
		remoteProto = hdrDesc.ProtocolVersion
	}
	local := compat.EndpointDescriptor{
		App:             compat.AppPebble,
		Version:         s.updateManager().CurrentVersion(),
		MinVersion:      protocol.MinPeerVersion,
		ProtocolVersion: protocol.CurrentProtocol,
		MinProtocol:     protocol.MinClientProtocol,
		Capabilities:    protocol.ServerCapabilities(false),
	}
	remote := compat.EndpointDescriptor{
		App:             remoteApp,
		Version:         remoteVer,
		ProtocolVersion: remoteProto,
		Capabilities:    bodyCaps,
	}
	return compat.Evaluate(local, remote, nil)
}
func (s *HTTPServer) registerJoinedMeshPeer(peerIDStr, name, role, tier string, listenAddrs []string) {
	if s == nil || s.hub == nil {
		return
	}
	pid, err := mesh.ParsePeerID(peerIDStr)
	if err != nil {
		return
	}
	if role != protocol.PeerPriorityClientOnly {
		s.hub.RegisterDeviceMeshPeer(strings.TrimSpace(name), pid, listenAddrs...)
	} else if mn := s.hub.MeshNode(); mn != nil && len(listenAddrs) > 0 && pid != mn.PeerID() {
		mn.AddPeer(pid, listenAddrs...)
	}
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{"selfHostId": s.selfHostID(), "joinedPeer": pid.String(), "role": role, "tier": tier})
}
func normalizeJoinRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "client_only", "client", "mobile":
		return protocol.PeerPriorityClientOnly
	default:
		return "peer"
	}
}
func isPublicMeshOnboardingRoute(method, reqPath string) bool {
	cp := cleanAPIPath(reqPath)
	if cp == "/api/mesh/join" && method == http.MethodPost {
		return true
	}
	if cp == "/api/mesh/join-requests" && method == http.MethodPost {
		return true
	}
	if method == http.MethodGet && strings.HasPrefix(cp, "/api/mesh/join-requests/") {
		seg := strings.TrimPrefix(cp, "/api/mesh/join-requests/")
		return isSingleSegment(seg)
	}
	return false
}
func extractRemoteIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}
func isLANJoinRequestSource(r *http.Request) ([]string, bool) {
	if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok {
		if tc := strings.ToLower(strings.TrimSpace(string(pm.TransportClass))); tc == "lan" || tc == "loopback" || tc == "local" || tc == "direct" {
			var keys []string
			if ip := extractRemoteIP(r); ip != "" {
				keys = append(keys, "ip:"+ip)
			}
			if peerKey := pm.PeerID.ShortString(); peerKey != "" {
				keys = append(keys, "peer:"+peerKey)
			}
			if len(keys) == 0 {
				keys = []string{"mesh-lan"}
			}
			return keys, true
		}
		return nil, false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return nil, false
	}
	if !mesh.IsPrivateOrLoopbackIP(ip) {
		return nil, false
	}
	return []string{"ip:" + ip.String()}, true
}

type pairedDeviceView struct {
	ID         string   `json:"id"`
	PeerID     string   `json:"peerId,omitempty"`
	Name       string   `json:"name,omitempty"`
	DeviceName string   `json:"deviceName,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	Scopes     []string `json:"scopes,omitempty"`
	CreatedAt  string   `json:"createdAt,omitempty"`
	Revoked    bool     `json:"revoked"`
	Connected  bool     `json:"connected"`
}

func (s *HTTPServer) handleMeshDevicesList(w http.ResponseWriter, _ *http.Request) {
	connected := make(map[mesh.PeerID]struct{})
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			for _, p := range mn.ConnectedPeers() {
				connected[p] = struct{}{}
			}
		}
	}
	s.cfgMu.RLock()
	tokens := append([]config.DeviceTokenConfig(nil), s.cfg.DeviceTokens...)
	s.cfgMu.RUnlock()
	out := make([]pairedDeviceView, 0, len(tokens))
	for _, dt := range tokens {
		isConn := false
		if raw := strings.TrimSpace(dt.PeerID); raw != "" {
			if pid, err := mesh.ParsePeerID(raw); err == nil {
				_, isConn = connected[pid]
			}
		}
		devName := cmp.Or(strings.TrimSpace(dt.DeviceName), strings.TrimSpace(dt.Name))
		out = append(out, pairedDeviceView{
			ID:         strings.TrimSpace(dt.ID),
			PeerID:     strings.TrimSpace(dt.PeerID),
			Name:       cmp.Or(strings.TrimSpace(dt.Name), devName),
			DeviceName: devName,
			Platform:   strings.TrimSpace(dt.Platform),
			Scopes:     append([]string(nil), dt.Scopes...),
			CreatedAt:  strings.TrimSpace(dt.CreatedAt),
			Revoked:    dt.Revoked,
			Connected:  isConn && !dt.Revoked,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}
func (s *HTTPServer) handleMeshDeviceDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "device id is required"})
		return
	}
	s.cfgMu.RLock()
	var target *config.DeviceTokenConfig
	for i := range s.cfg.DeviceTokens {
		if strings.TrimSpace(s.cfg.DeviceTokens[i].ID) == id {
			cp := s.cfg.DeviceTokens[i]
			target = &cp
			break
		}
	}
	s.cfgMu.RUnlock()
	if target == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "paired device not found", "code": "device_not_found"})
		return
	}
	devLabel := cmp.Or(strings.TrimSpace(target.DeviceName), strings.TrimSpace(target.Name), id)
	authCtx := pairing.WithOwnerPINFromRequest(r.Context(), r)
	if err := s.verifyHostOwnerAuth(authCtx, fmt.Sprintf("Revoke paired device %s", devLabel)); err != nil {
		writeOwnerAuthError(w, err)
		return
	}
	var peerIDStr string
	var revokedDT config.DeviceTokenConfig
	var foundRevoked bool
	s.cfgMu.Lock()
	for i := range s.cfg.DeviceTokens {
		if strings.TrimSpace(s.cfg.DeviceTokens[i].ID) == id {
			s.cfg.DeviceTokens[i].Revoked = true
			peerIDStr = strings.TrimSpace(s.cfg.DeviceTokens[i].PeerID)
			revokedDT = s.cfg.DeviceTokens[i]
			foundRevoked = true
			break
		}
	}
	if foundRevoked {
		s.revokeDeviceTokenInIndexLocked(revokedDT)
	}
	s.cfgMu.Unlock()
	if s.hub != nil {
		if _, _, err := s.hub.RevokeDeviceToken(id); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if peerIDStr != "" {
			if pid, err := mesh.ParsePeerID(peerIDStr); err == nil && !pid.IsZero() {
				s.hub.RevokeMeshPeer(pid)
			}
		}
		s.hub.BroadcastEvent("mesh_device_revoked", "", map[string]any{"id": id, "peerId": peerIDStr})
	}
	s.invalidatePortableExportCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "revoked": true})
}
func toLANJoinRequestView(rec *lanJoinRequestRecord) lanJoinRequestView {
	src := "lan"
	if strings.HasPrefix(rec.SourceAddr, "invite:") {
		src = "invite"
	}
	return lanJoinRequestView{
		ID:              rec.ID,
		PeerID:          rec.PeerID,
		Name:            rec.Name,
		OS:              rec.OS,
		Arch:            rec.Arch,
		App:             rec.App,
		Version:         rec.Version,
		ProtocolVersion: rec.ProtocolVersion,
		Compat:          rec.Compat,
		Role:            rec.Role,
		PriorityTier:    rec.PriorityTier,
		SASCode:         rec.SASCode,
		Status:          rec.Status,
		Source:          src,
		Direction:              rec.Direction,
		TargetMeshID:           rec.TargetMeshID,
		TargetMeshName:         rec.TargetMeshName,
		CurrentPeerCount:       rec.currentPeerCount,
		RequireNonEmptyConfirm: rec.requireNonEmptyConfirm,
		CreatedAt:              rec.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:       rec.ExpiresAt.UTC().Format(time.RFC3339),
	}
}
func (s *HTTPServer) handleMeshInvitesCreate(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		if err := s.hub.StartMesh(); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "mesh_unavailable"})
			return
		}
		mn = s.hub.MeshNode()
	}
	if mn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mesh runtime not running", "code": "mesh_unavailable"})
		return
	}
	var body struct {
		TTLSeconds int  `json:"ttlSeconds"`
		MaxUses    int  `json:"maxUses"`
		PullEnroll bool `json:"pullEnroll"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	}
	ttl := defaultMeshInviteTTL
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
		ttl = min(ttl, maxMeshInviteTTL)
		zzSet(ttl < 30*time.Second, &ttl, 30*time.Second)
	}
	maxUses := body.MaxUses
	zzSet(maxUses <= 0, &maxUses, 1)
	maxUses = min(maxUses, maxMeshInviteUses)
	if body.PullEnroll {
		maxUses = 1
	}
	idTok, err := mesh.RandomHexToken(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate invite id"})
		return
	}
	enrollTok, err := mesh.RandomHexToken(24)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate enroll token"})
		return
	}
	addrs, relay := s.collectLocalAdvertisableMeshAddrs(), ""
	if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil {
		relay = cfg.Mesh.EffectiveRelayAddr()
	}
	tcAddr, tcLink := s.effectiveTailcatMeshAddr(mn)
	meshID, meshSize := s.meshFingerprint(), max(1, s.cachedMeshPeerCount())
	peerCount := max(0, meshSize-1)
	pebbleLinked := true
	invPayload := mesh.InvitePayload{Version: 1, PeerID: mn.PeerID().String(), EnrollToken: enrollTok, Addrs: addrs, Relay: relay, Tailcat: tcAddr, Name: s.localDeviceDisplayName(), MeshID: meshID, MeshSize: meshSize, PeerCount: peerCount, PebbleLinked: &pebbleLinked}
	var channels []string
	if len(addrs) > 0 {
		channels = append(channels, "lan")
	}
	if tcAddr != "" {
		channels = append(channels, "tailcat")
	}
	if relay != "" {
		channels = append(channels, "relay")
	}
	uri, now := mesh.FormatInviteURI(invPayload), time.Now().UTC()
	rec := &meshInviteRecord{ID: "inv_" + idTok, EnrollToken: enrollTok, URI: uri, MeshID: meshID, MeshSize: meshSize, PeerCount: peerCount, PebbleLinked: true, PullEnroll: body.PullEnroll, MeshLink: invPayload.PrimaryMeshLink(), TailcatLink: tcLink, Channels: channels, QRURL: "/api/mesh/invites/inv_" + idTok + "/qr.png", CreatedAt: now, ExpiresAt: now.Add(ttl), MaxUses: maxUses, UsedCount: 0}
	s.meshOnboard.mu.Lock()
	if s.meshOnboard.invites == nil {
		s.meshOnboard.invites = make(map[string]*meshInviteRecord)
	}
	s.pruneMeshOnboardingLocked(now)
	s.meshOnboard.invites[rec.ID] = rec
	s.meshOnboard.mu.Unlock()
	s.warmBootstrapCacheAsync(r)
	writeJSON(w, http.StatusOK, rec)
}
func (s *HTTPServer) handleMeshInvitesList(w http.ResponseWriter, _ *http.Request) {
	now := time.Now().UTC()
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	out := make([]meshInviteRecord, 0, len(s.meshOnboard.invites))
	for _, inv := range s.meshOnboard.invites {
		out = append(out, *inv)
	}
	s.meshOnboard.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}
func (s *HTTPServer) handleMeshInvitesDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invite id is required"})
		return
	}
	s.meshOnboard.mu.Lock()
	_, existed := s.meshOnboard.invites[id]
	delete(s.meshOnboard.invites, id)
	s.meshOnboard.mu.Unlock()
	if !existed {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invite not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleMeshInviteQR(w http.ResponseWriter, r *http.Request) {
	id, now := strings.TrimSpace(r.PathValue("id")), time.Now().UTC()
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	inv := s.meshOnboard.invites[id]
	var uri string
	if inv != nil {
		uri = inv.URI
	}
	s.meshOnboard.mu.Unlock()
	if uri == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invite not found or expired"})
		return
	}
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	code.Scale = 6
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(code.PNG())
}
func (s *HTTPServer) handleMeshJoinRequestCreate(w http.ResponseWriter, r *http.Request) {
	srcKeys, ok := isLANJoinRequestSource(r)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "lan join requests are only accepted from local network peers", "code": "lan_only_required"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	mn, selfPeerID := s.hub.MeshNode(), ""
	if mn != nil {
		selfPeerID = mn.PeerID().String()
	} else {
		selfPeerID = s.selfHostID()
	}
	var body struct {
		PeerID          string   `json:"peerId"`
		Name            string   `json:"name"`
		OS              string   `json:"os"`
		Arch            string   `json:"arch"`
		App             string   `json:"app"`
		Version         string   `json:"version"`
		ClientVersion   string   `json:"clientVersion"`
		ProtocolVersion int      `json:"protocolVersion"`
		Capabilities    []string `json:"capabilities"`
		Role            string   `json:"role"`
		PriorityTier    string   `json:"priorityTier"`
		Nonce           string   `json:"nonce"`
		ListenAddrs     []string `json:"listenAddrs"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	peerIDStr := strings.TrimSpace(body.PeerID)
	if pm, hasPM := tunnel.PeerMetaFromContext(r.Context()); hasPM && !pm.PeerID.IsZero() {
		if peerIDStr == "" {
			peerIDStr = pm.PeerID.String()
		} else if !strings.EqualFold(peerIDStr, pm.PeerID.String()) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "peerId does not match authenticated mesh identity", "code": "peer_id_mismatch"})
			return
		}
	}
	if peerIDStr == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peerId is required"})
		return
	}
	if parsed, err := mesh.ParsePeerID(peerIDStr); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid peerId"})
		return
	} else if s.hub.IsMeshPeerRevoked(parsed) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "device is revoked", "code": "device_revoked"})
		return
	}
	nonce := strings.TrimSpace(body.Nonce)
	if len(nonce) < 12 || len(nonce) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "nonce must be 12..128 characters"})
		return
	}
	name := cmp.Or(strings.TrimSpace(body.Name), "New Device")
	if len(name) > 64 {
		name = name[:64]
	}
	role, tier := normalizeJoinRole(body.Role), strings.TrimSpace(body.PriorityTier)
	if role == protocol.PeerPriorityClientOnly {
		tier = protocol.PeerPriorityClientOnly
	} else if tier != "" {
		if norm, err := protocol.NormalizePriorityTier(tier); err == nil {
			tier = norm
		} else {
			tier = protocol.PeerPriorityStandard
		}
	} else {
		tier = protocol.PeerPriorityStandard
	}
	reqTok, err := mesh.RandomHexToken(8)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create request id"})
		return
	}
	sas := mesh.ComputeSASCode(selfPeerID, peerIDStr, nonce)
	now := time.Now().UTC()
	s.meshOnboard.mu.Lock()
	if s.meshOnboard.joinReqs == nil {
		s.meshOnboard.joinReqs = make(map[string]*lanJoinRequestRecord)
	}
	if s.meshOnboard.rateByIP == nil {
		s.meshOnboard.rateByIP = make(map[string][]time.Time)
	}
	s.pruneMeshOnboardingLocked(now)
	for _, k := range srcKeys {
		if len(s.meshOnboard.rateByIP[k]) >= lanJoinMaxPerIPPerWindow {
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many lan join requests from this address", "code": "rate_limited"})
			return
		}
	}
	pendingCount := 0
	for _, existing := range s.meshOnboard.joinReqs {
		if existing.Status == "pending" {
			pendingCount++
		}
	}
	if pendingCount >= maxPendingLANJoinRequests {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many pending join requests", "code": "too_many_pending_requests"})
		return
	}
	joinCompat := s.evaluateJoinCompat(r, body.App, cmp.Or(body.Version, body.ClientVersion), body.ProtocolVersion, body.Capabilities)
	rec := &lanJoinRequestRecord{ID: "ljr_" + reqTok, PeerID: peerIDStr, Name: name, OS: strings.TrimSpace(body.OS), Arch: strings.TrimSpace(body.Arch), App: joinCompat.RemoteApp, Version: joinCompat.RemoteVersion, ProtocolVersion: joinCompat.RemoteProtocol, Compat: &joinCompat, Role: role, PriorityTier: tier, ListenAddrs: append([]string(nil), body.ListenAddrs...), SASCode: sas, Status: "pending", SourceAddr: strings.Join(srcKeys, ","), CreatedAt: now, ExpiresAt: now.Add(defaultLANJoinRequestTTL), nonce: nonce, notifyCh: make(chan struct{})}
	s.meshOnboard.joinReqs[rec.ID] = rec
	s.scheduleLANJoinRequestExpiryLocked(rec)
	for _, k := range srcKeys {
		s.meshOnboard.rateByIP[k] = append(s.meshOnboard.rateByIP[k], now)
	}
	view := toLANJoinRequestView(rec)
	s.meshOnboard.mu.Unlock()
	s.hub.BroadcastEvent("mesh_join_request", "", view)
	writeJSON(w, http.StatusAccepted, map[string]any{"id": view.ID, "status": view.Status, "sasCode": view.SASCode, "expiresAt": view.ExpiresAt, "inviterPeerId": selfPeerID, "inviterName": s.localDeviceDisplayName(), "meshId": s.meshFingerprint(), "compat": &joinCompat})
}
func (s *HTTPServer) handleMeshJoinRequestPoll(w http.ResponseWriter, r *http.Request) {
	id, nonce := strings.TrimSpace(r.PathValue("id")), strings.TrimSpace(r.Header.Get("X-Pebble-Join-Nonce"))
	if nonce == "" {
		nonce = strings.TrimSpace(r.URL.Query().Get("nonce"))
	}
	if id == "" || nonce == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing request id or nonce"})
		return
	}
	waitParam := strings.TrimSpace(r.URL.Query().Get("wait"))
	wantWait := waitParam == "1" || strings.EqualFold(waitParam, "true")
	const maxLongPollWait = 25 * time.Second
	waitTimeout := maxLongPollWait
	if rawTimeout := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); rawTimeout != "" {
		if ms, err := strconv.Atoi(rawTimeout); err == nil && ms > 0 {
			waitTimeout = min(time.Duration(ms)*time.Millisecond, maxLongPollWait)
		}
	}

	now := time.Now().UTC()
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	rec := s.meshOnboard.joinReqs[id]
	if rec == nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found or expired", "code": "join_request_not_found"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(nonce), []byte(rec.nonce)) != 1 {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid nonce"})
		return
	}
	if wantWait && rec.Status == "pending" && rec.notifyCh != nil {
		ch := rec.notifyCh
		waitDur := waitTimeout
		if rem := time.Until(rec.ExpiresAt); rem > 0 && rem < waitDur {
			waitDur = rem
		}
		s.meshOnboard.mu.Unlock()
		timer := time.NewTimer(waitDur)
		select {
		case <-ch:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		case <-r.Context().Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		}
		s.meshOnboard.mu.Lock()
		s.pruneMeshOnboardingLocked(time.Now().UTC())
		rec = s.meshOnboard.joinReqs[id]
		if rec == nil {
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found or expired", "code": "join_request_not_found"})
			return
		}
	}
	resp := map[string]any{"id": rec.ID, "status": rec.Status, "sasCode": rec.SASCode, "expiresAt": rec.ExpiresAt.UTC().Format(time.RFC3339)}
	if rec.Status == "approved" && rec.bootstrap != nil && !rec.bootstrapConsumed {
		cp := *rec.bootstrap
		resp["bootstrap"], rec.bootstrapConsumed, rec.bootstrap.Token = cp, true, ""
		if rec.appBootstrap != nil {
			resp["appBootstrap"] = rec.appBootstrap
			rec.appBootstrap = nil
		}
	}
	s.meshOnboard.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) listPendingMeshJoinRequests() []lanJoinRequestView {
	now := time.Now().UTC()
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	out := make([]lanJoinRequestView, 0, len(s.meshOnboard.joinReqs))
	for _, rec := range s.meshOnboard.joinReqs {
		if rec.Status == "pending" {
			out = append(out, toLANJoinRequestView(rec))
		}
	}
	s.meshOnboard.mu.Unlock()
	return out
}
func (s *HTTPServer) handleMeshJoinRequestsList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"requests": s.listPendingMeshJoinRequests()})
}
func (s *HTTPServer) handleMeshJoinRequestApprove(w http.ResponseWriter, r *http.Request) {
	id, now := strings.TrimSpace(r.PathValue("id")), time.Now().UTC()
	var approveBody struct {
		AllowReplaceNonEmptyMesh bool `json:"allowReplaceNonEmptyMesh"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&approveBody)
	}
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	rec := s.meshOnboard.joinReqs[id]
	if rec == nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found or expired", "code": "join_request_not_found"})
		return
	}
	if rec.Status != "pending" {
		st := rec.Status
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
		return
	}
	recName, recSAS, recPeerID, recOS, recRole, recIncludeBoot := rec.Name, rec.SASCode, rec.PeerID, rec.OS, rec.Role, rec.includeBootstrap
	recDirection, recTargetMeshID, recTargetMeshName, recTargetInviteURI, recTargetLinked := rec.Direction, rec.TargetMeshID, rec.TargetMeshName, rec.TargetInviteURI, rec.targetPebbleLinked
	s.meshOnboard.mu.Unlock()

	var parsedPullInv mesh.InvitePayload
	var thisNodeCtx mesh.PairingNodeContext
	if recDirection == "pull" {
		if strings.TrimSpace(recTargetInviteURI) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetInviteUri is required for pull approval", "code": "invalid_target_invite_uri"})
			return
		}
		var parseErr error
		parsedPullInv, parseErr = mesh.ParseInviteURI(recTargetInviteURI)
		if parseErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid targetInviteUri: %v", parseErr), "code": "invalid_target_invite_uri"})
			return
		}
		if strings.TrimSpace(recTargetMeshID) != "" && strings.TrimSpace(parsedPullInv.MeshID) != "" &&
			!strings.EqualFold(strings.TrimSpace(recTargetMeshID), strings.TrimSpace(parsedPullInv.MeshID)) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":        "targetMeshId does not match targetInviteUri meshId",
				"code":         "mesh_id_mismatch",
				"targetMeshId": strings.TrimSpace(recTargetMeshID),
			})
			return
		}
		initiatorCtx := buildPullInitiatorContext(parsedPullInv, recPeerID, recTargetMeshID, recTargetMeshName, recTargetLinked)
		thisNodeCtx = s.localPairingNodeContext()
		if preErr := mesh.ValidatePullEnrollPreflight(initiatorCtx, thisNodeCtx, mesh.PullPreflightOptions{
			AllowReplaceNonEmptyMesh: approveBody.AllowReplaceNonEmptyMesh,
		}); preErr != nil {
			writePairingPreflightError(w, preErr)
			return
		}
	}

	authReason := fmt.Sprintf("Approve pairing request for %s (SAS %s)", recName, recSAS)
	if recDirection == "pull" && thisNodeCtx.IsNonEmptyMesh() {
		authReason = fmt.Sprintf("Approve switching from current Mesh (%d paired peers) to %s (SAS %s)", thisNodeCtx.EffectivePeerCount(), cmp.Or(strings.TrimSpace(recTargetMeshName), "Pebble"), recSAS)
	}
	authCtx := pairing.WithOwnerPINFromRequest(r.Context(), r)
	if err := s.verifyHostOwnerAuth(authCtx, authReason); err != nil {
		writeOwnerAuthError(w, err)
		return
	}

	if recDirection == "pull" && recTargetInviteURI != "" {
		// Ensure request is still pending before dialing target mesh.
		s.meshOnboard.mu.Lock()
		s.pruneMeshOnboardingLocked(time.Now().UTC())
		rec = s.meshOnboard.joinReqs[id]
		if rec == nil || rec.Status != "pending" {
			st := "expired"
			if rec != nil {
				st = rec.Status
			}
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
			return
		}
		s.meshOnboard.mu.Unlock()

		prevMeshID := s.meshFingerprint()
		hadExplicitGenesis := false
		if s.hub != nil {
			if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil && strings.TrimSpace(cfg.Mesh.EffectiveMeshID()) != "" {
				hadExplicitGenesis = true
			}
			if st := s.hub.Store(); st != nil && strings.TrimSpace(st.GetMeta(hub.GenesisMeshIDMetaKey)) != "" {
				hadExplicitGenesis = true
			}
		}

		if s.meshProfileStateDir() != "" {
			if _, bErr := s.backupCurrentMeshProfile(prevMeshID, s.localDeviceDisplayName()); bErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("failed to backup current mesh profile: %v", bErr), "code": "profile_backup_failed"})
				return
			}
		}
		s.meshOnboard.mu.Lock()
		joinFn := s.meshOnboard.joinByInviteFn
		verifyFn := s.meshOnboard.verifyPullJoinFn
		s.meshOnboard.mu.Unlock()
		if joinFn == nil {
			joinFn = tunnel.JoinMeshByInvite
		}
		if verifyFn == nil {
			verifyFn = tunnel.VerifyJoinedMeshPeer
		}
		var joinIdentity *mesh.Identity
		var listenAddrs []string
		var priorityTier string
		if s.hub != nil {
			if mn := s.hub.MeshNode(); mn != nil {
				joinIdentity = mn.Identity()
			}
			listenAddrs = s.collectLocalAdvertisableMeshAddrs()
			priorityTier = s.hub.NodeSettings().PriorityTier
		}
		joinBS, joinErr := joinFn(r.Context(), recTargetInviteURI, tunnel.MeshJoinClientOptions{
			Identity:     joinIdentity,
			Name:         s.localDeviceDisplayName(),
			Role:         "peer",
			PriorityTier: priorityTier,
			ListenAddrs:  listenAddrs,
			SourceMeshID: prevMeshID,
		})
		if joinErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("failed to join target mesh: %v", joinErr), "code": "pull_join_failed"})
			return
		}
		joinedMeshID := strings.TrimSpace(joinBS.MeshID)
		if !mesh.IsTrustedMeshID(joinedMeshID) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target returned untrusted meshId %q", joinedMeshID), "code": "pull_enroll_verify_failed"})
			return
		}
		expectedTargetMeshID := cmp.Or(strings.TrimSpace(recTargetMeshID), strings.TrimSpace(parsedPullInv.MeshID))
		if expectedTargetMeshID != "" && !strings.EqualFold(expectedTargetMeshID, joinedMeshID) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("target returned meshId %q, expected %q", joinedMeshID, expectedTargetMeshID), "code": "pull_enroll_verify_failed"})
			return
		}
		if strings.TrimSpace(joinBS.Token) == "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "target returned empty session token", "code": "pull_enroll_verify_failed"})
			return
		}

		// Reverse QUIC probe against target /api/mesh/status BEFORE adopting genesis meshId or mutating local peers.
		if verifyErr := verifyFn(r.Context(), joinBS, tunnel.MeshVerifyClientOptions{
			Identity:        joinIdentity,
			ExpectedMeshID:  joinedMeshID,
			ExpectedPeerID:  cmp.Or(strings.TrimSpace(joinBS.InviterPeerID), strings.TrimSpace(parsedPullInv.PeerID)),
			ExtraCandidates: parsedPullInv.CandidateMeshLinks(),
		}); verifyErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error": fmt.Sprintf("reverse QUIC verification failed: %v", verifyErr),
				"code":  "pull_enroll_verify_failed",
			})
			return
		}

		// Two-phase commit: verify request is still pending before writing SetGenesisMeshID; rollback on any commit conflict.
		s.meshOnboard.mu.Lock()
		s.pruneMeshOnboardingLocked(time.Now().UTC())
		rec = s.meshOnboard.joinReqs[id]
		if rec == nil || rec.Status != "pending" {
			st := "expired"
			if rec != nil {
				st = rec.Status
			}
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
			return
		}
		s.meshOnboard.mu.Unlock()

		rollbackGenesis := func() {
			if s.hub == nil {
				return
			}
			if hadExplicitGenesis && prevMeshID != "" {
				_, _ = s.hub.SetGenesisMeshID(prevMeshID)
			} else {
				s.hub.ClearGenesisMeshID()
			}
		}

		if s.hub != nil && joinedMeshID != "" {
			if _, gErr := s.hub.SetGenesisMeshID(joinedMeshID); gErr != nil {
				rollbackGenesis()
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("failed to adopt target meshId: %v", gErr), "code": "genesis_mesh_id_failed"})
				return
			}
		}

		pullBoot := &meshJoinBootstrap{
			MeshID:        joinedMeshID,
			RemoteHostID:  joinBS.RemoteHostID,
			InviterPeerID: joinBS.InviterPeerID,
			InviterName:   joinBS.InviterName,
			MeshLink:      joinBS.MeshLink,
			FallbackLinks: append([]string(nil), joinBS.FallbackLinks...),
			Role:          joinBS.Role,
			PebbleLinked:  true,
			PeerCount:     joinBS.PeerCount,
		}
		s.meshOnboard.mu.Lock()
		s.pruneMeshOnboardingLocked(time.Now().UTC())
		rec = s.meshOnboard.joinReqs[id]
		if rec == nil || rec.Status != "pending" {
			st := "expired"
			if rec != nil {
				st = rec.Status
			}
			s.meshOnboard.mu.Unlock()
			rollbackGenesis()
			writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
			return
		}
		rec.Status, rec.bootstrap = "approved", pullBoot
		rec.signalResolvedLocked()
		view := toLANJoinRequestView(rec)
		s.meshOnboard.mu.Unlock()

		if joinBS.InviterPeerID != "" {
			var invAddrs []string
			if parsed, pErr := mesh.ParsePeerTargetFull(joinBS.MeshLink); pErr == nil && parsed.Addr != "" {
				invAddrs = append(invAddrs, parsed.Addr)
			}
			s.registerJoinedMeshPeer(joinBS.InviterPeerID, cmp.Or(joinBS.InviterName, recTargetMeshName, "Mesh Peer"), "peer", protocol.PeerPriorityStandard, invAddrs)
		}
		if s.hub != nil {
			s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"status":    "approved",
			"direction": "pull",
			"request":   view,
			"bootstrap": joinBS,
		})
		return
	}

	rawTok, mintedDT, err := s.mintPairedDeviceToken(recPeerID, recName, recOS, recRole)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to mint device token"})
		return
	}
	var appBoot any
	if recIncludeBoot {
		bootReq := r.Clone(withAuthPrincipal(r.Context(), authPrincipal{Kind: principalDevice, TokenID: mintedDT.ID, Scopes: mintedDT.Scopes}))
		bootReq.Method = http.MethodGet
		if bootReq.URL != nil {
			bootReq.URL.Path = "/api/bootstrap"
			bootReq.URL.RawQuery = ""
		}
		if built, bErr := s.buildBootstrapPayload(bootReq); bErr == nil && built != nil {
			appBoot = built
		}
	}

	bs := s.buildMeshBootstrapPayload(recRole, rawTok)
	if rec.Compat != nil {
		cp := *rec.Compat
		bs.Compat = &cp
	}

	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(time.Now().UTC())
	rec = s.meshOnboard.joinReqs[id]
	if rec == nil || rec.Status != "pending" {
		st := "expired"
		if rec != nil {
			st = rec.Status
		}
		s.meshOnboard.mu.Unlock()
		s.cfgMu.Lock()
		for i := range s.cfg.DeviceTokens {
			if s.cfg.DeviceTokens[i].ID == mintedDT.ID {
				s.cfg.DeviceTokens[i].Revoked = true
				s.revokeDeviceTokenInIndexLocked(s.cfg.DeviceTokens[i])
				break
			}
		}
		s.cfgMu.Unlock()
		if s.hub != nil {
			_, _, _ = s.hub.RevokeDeviceToken(mintedDT.ID)
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
		return
	}
	rec.Status, rec.bootstrap, rec.appBootstrap = "approved", &bs, appBoot
	rec.signalResolvedLocked()
	view, peerID, name, role, tier, addrs := toLANJoinRequestView(rec), rec.PeerID, rec.Name, rec.Role, rec.PriorityTier, append([]string(nil), rec.ListenAddrs...)
	s.meshOnboard.mu.Unlock()
	s.registerJoinedMeshPeer(peerID, name, role, tier, addrs)
	if s.hub != nil {
		s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request": view, "deviceId": mintedDT.ID})
}
func (s *HTTPServer) handleMeshJoinRequestReject(w http.ResponseWriter, r *http.Request) {
	id, now := strings.TrimSpace(r.PathValue("id")), time.Now().UTC()
	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	rec := s.meshOnboard.joinReqs[id]
	if rec == nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found or expired", "code": "join_request_not_found"})
		return
	}
	if rec.Status != "pending" {
		st := rec.Status
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st, "code": joinRequestConflictCode(st)})
		return
	}
	rec.Status = "rejected"
	rec.signalResolvedLocked()
	view := toLANJoinRequestView(rec)
	s.meshOnboard.mu.Unlock()
	if s.hub != nil {
		s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request": view})
}
func (s *HTTPServer) handleMeshJoin(w http.ResponseWriter, r *http.Request) {
	if s.meshJoinLimiter != nil && !s.meshJoinLimiter.Allow(extractRemoteIP(r), time.Now()) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many join attempts, please retry later", "code": "rate_limited"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		EnrollToken      string   `json:"enrollToken"`
		Token            string   `json:"token"`
		PeerID           string   `json:"peerId"`
		Name             string   `json:"name"`
		DeviceName       string   `json:"deviceName"`
		OS               string   `json:"os"`
		Arch             string   `json:"arch"`
		App              string   `json:"app"`
		Version          string   `json:"version"`
		ClientVersion    string   `json:"clientVersion"`
		ProtocolVersion  int      `json:"protocolVersion"`
		Capabilities     []string `json:"capabilities"`
		Role             string   `json:"role"`
		PriorityTier     string   `json:"priorityTier"`
		Nonce            string   `json:"nonce"`
		ListenAddrs      []string `json:"listenAddrs"`
		IncludeBootstrap bool     `json:"includeBootstrap"`
		Direction        string   `json:"direction"`
		TargetMeshID     string   `json:"targetMeshId"`
		TargetMeshName   string   `json:"targetMeshName"`
		TargetInviteURI  string   `json:"targetInviteUri"`
		SourceMeshID     string   `json:"sourceMeshId"`
		PebbleLinked     *bool    `json:"pebbleLinked"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	tok, bearerAuthorized := strings.TrimSpace(cmp.Or(body.EnrollToken, body.Token)), false
	if tok == "" {
		apiTok, gotBearer := strings.TrimSpace(s.apiToken()), strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		zzSet(apiTok != "" && gotBearer != "" && subtle.ConstantTimeCompare([]byte(gotBearer), []byte(apiTok)) == 1, &bearerAuthorized, true)
	}
	if tok == "" && !bearerAuthorized {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "enrollToken is required", "code": "invalid_or_expired_invite"})
		return
	}
	peerIDStr := strings.TrimSpace(body.PeerID)
	if pm, hasPM := tunnel.PeerMetaFromContext(r.Context()); hasPM && !pm.PeerID.IsZero() {
		if peerIDStr == "" {
			peerIDStr = pm.PeerID.String()
		} else if !strings.EqualFold(peerIDStr, pm.PeerID.String()) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "peerId does not match authenticated mesh identity", "code": "peer_id_mismatch"})
			return
		}
	}
	if peerIDStr != "" {
		if parsed, err := mesh.ParsePeerID(peerIDStr); err != nil {
			// Cross-app clients (e.g. Pebble Remote Desktop Apple/Android) send app-level IDs
			// such as "peer-<hex>" or "android-<hex>" instead of raw Ed25519 PeerIDs.
			// Clear mesh peerID so pairing proceeds cleanly as a client device.
			peerIDStr = ""
		} else if s.hub.IsMeshPeerRevoked(parsed) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device is revoked", "code": "device_revoked"})
			return
		}
	}
	role, tier := normalizeJoinRole(body.Role), strings.TrimSpace(body.PriorityTier)
	if role == protocol.PeerPriorityClientOnly {
		tier = protocol.PeerPriorityClientOnly
	} else if tier != "" {
		if norm, err := protocol.NormalizePriorityTier(tier); err == nil {
			tier = norm
		} else {
			tier = protocol.PeerPriorityStandard
		}
	} else {
		tier = protocol.PeerPriorityStandard
	}
	qInclude := strings.TrimSpace(r.URL.Query().Get("includeBootstrap"))
	includeBootstrap := body.IncludeBootstrap || qInclude == "1" || strings.EqualFold(qInclude, "true")
	devName := cmp.Or(strings.TrimSpace(body.Name), strings.TrimSpace(body.DeviceName), "New Device")
	if len(devName) > 64 {
		devName = devName[:64]
	}
	joinCompat := s.evaluateJoinCompat(r, body.App, cmp.Or(body.Version, body.ClientVersion), body.ProtocolVersion, body.Capabilities)

	if !bearerAuthorized {
		now := time.Now().UTC()
		mn, selfPeerID := s.hub.MeshNode(), ""
		if mn != nil {
			selfPeerID = mn.PeerID().String()
		} else {
			selfPeerID = s.selfHostID()
		}
		pollNonce := strings.TrimSpace(body.Nonce)
		if len(pollNonce) < 12 || len(pollNonce) > 128 {
			var nerr error
			pollNonce, nerr = mesh.RandomHexToken(16)
			if nerr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to generate poll nonce"})
				return
			}
		}
		reqTok, err := mesh.RandomHexToken(8)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create request id"})
			return
		}
		s.meshOnboard.mu.Lock()
		if s.meshOnboard.joinReqs == nil {
			s.meshOnboard.joinReqs = make(map[string]*lanJoinRequestRecord)
		}
		s.pruneMeshOnboardingLocked(now)
		var matched *meshInviteRecord
		for _, inv := range s.meshOnboard.invites {
			if subtle.ConstantTimeCompare([]byte(tok), []byte(inv.EnrollToken)) == 1 {
				matched = inv
				break
			}
		}
		if matched == nil {
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invite is invalid, expired, or already used", "code": "invalid_or_expired_invite"})
			return
		}
		if matched.PullEnroll {
			declaredTargetMeshID := strings.TrimSpace(body.TargetMeshID)
			localMeshID := s.meshFingerprint()
			if declaredTargetMeshID != "" {
				if !mesh.IsTrustedMeshID(declaredTargetMeshID) {
					s.meshOnboard.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]any{
						"error":        fmt.Sprintf("declared targetMeshId %q is untrusted", declaredTargetMeshID),
						"code":         mesh.PairingErrCodeUntrustedMeshID,
						"localMeshId":  localMeshID,
						"targetMeshId": declaredTargetMeshID,
					})
					return
				}
				if !strings.EqualFold(declaredTargetMeshID, localMeshID) {
					s.meshOnboard.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]any{
						"error":        fmt.Sprintf("declared targetMeshId %q does not match this mesh %q", declaredTargetMeshID, localMeshID),
						"code":         "mesh_id_mismatch",
						"localMeshId":  localMeshID,
						"targetMeshId": declaredTargetMeshID,
					})
					return
				}
			}
			localCtx := s.localPairingNodeContext()
			joinerCtx := mesh.PairingNodeContext{
				PeerID:       peerIDStr,
				MeshID:       strings.TrimSpace(body.SourceMeshID),
				MeshName:     devName,
				PebbleLinked: body.PebbleLinked,
				Addrs:        append([]string(nil), body.ListenAddrs...),
			}
			if preErr := mesh.ValidatePullEnrollPreflight(localCtx, joinerCtx, mesh.PullPreflightOptions{
				AllowEmptyTargetMeshID:   true,
				AllowReplaceNonEmptyMesh: true,
			}); preErr != nil {
				s.meshOnboard.mu.Unlock()
				writePairingPreflightError(w, preErr)
				return
			}

			matched.UsedCount++
			remaining := max(matched.MaxUses-matched.UsedCount, 0)
			exhausted := matched.UsedCount >= matched.MaxUses
			if exhausted {
				delete(s.meshOnboard.invites, matched.ID)
			}
			usedEvent := &meshInviteUsedEvent{InviteID: matched.ID, DeviceName: devName, OS: strings.TrimSpace(body.OS), Role: role, UsedCount: matched.UsedCount, MaxUses: matched.MaxUses, RemainingUses: remaining, Exhausted: exhausted, JoinedAt: now.Format(time.RFC3339)}
			s.meshOnboard.mu.Unlock()

			rawTok, mintedDT, err := s.mintPairedDeviceToken(peerIDStr, devName, strings.TrimSpace(body.OS), role)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to mint device token"})
				return
			}
			if peerIDStr != "" {
				s.registerJoinedMeshPeer(peerIDStr, devName, role, tier, body.ListenAddrs)
			}
			bs := s.buildMeshBootstrapPayload(role, rawTok)
			bs.Compat = &joinCompat
			resp := map[string]any{
				"ok":              true,
				"status":          "approved",
				"pebbleLinked":    true,
				"meshId":          bs.MeshID,
				"peerCount":       bs.PeerCount,
				"bootstrap":       bs,
				"serverVersion":   protocol.AppVersion,
				"serverApp":       compat.AppPebble,
				"protocolVersion": protocol.CurrentProtocol,
				"compat":          joinCompat,
			}
			if includeBootstrap {
				bootReq := r.Clone(withAuthPrincipal(r.Context(), authPrincipal{Kind: principalDevice, TokenID: mintedDT.ID, Scopes: mintedDT.Scopes}))
				bootReq.Method = http.MethodGet
				if bootReq.URL != nil {
					bootReq.URL.Path = "/api/bootstrap"
					bootReq.URL.RawQuery = ""
				}
				if appBoot, bErr := s.buildBootstrapPayload(bootReq); bErr == nil && appBoot != nil {
					resp["appBootstrap"] = appBoot
				}
			}
			writeJSON(w, http.StatusOK, resp)
			h := s.hub
			s.bgWG.Add(1)
			go func() {
				defer s.bgWG.Done()
				h.BroadcastEvent("mesh_invite_used", "", usedEvent)
			}()
			return
		}
		direction := strings.ToLower(strings.TrimSpace(body.Direction))
		if direction != "pull" && direction != "join" {
			direction = ""
		}
		resolvedTargetMeshID := strings.TrimSpace(body.TargetMeshID)
		resolvedTargetMeshName := strings.TrimSpace(body.TargetMeshName)
		resolvedTargetInviteURI := strings.TrimSpace(body.TargetInviteURI)
		var resolvedTargetLinked *bool
		var currentPeerCount int
		var requireNonEmptyConfirm bool
		if direction == "pull" {
			if resolvedTargetInviteURI == "" {
				s.meshOnboard.mu.Unlock()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "targetInviteUri is required for pull join", "code": "invalid_target_invite_uri"})
				return
			}
			parsedPullInv, parseErr := mesh.ParseInviteURI(resolvedTargetInviteURI)
			if parseErr != nil {
				s.meshOnboard.mu.Unlock()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid targetInviteUri: %v", parseErr), "code": "invalid_target_invite_uri"})
				return
			}
			if resolvedTargetMeshID != "" && strings.TrimSpace(parsedPullInv.MeshID) != "" &&
				!strings.EqualFold(resolvedTargetMeshID, strings.TrimSpace(parsedPullInv.MeshID)) {
				s.meshOnboard.mu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":        "targetMeshId does not match targetInviteUri meshId",
					"code":         "mesh_id_mismatch",
					"targetMeshId": resolvedTargetMeshID,
				})
				return
			}
			if resolvedTargetMeshID == "" {
				resolvedTargetMeshID = strings.TrimSpace(parsedPullInv.MeshID)
			}
			if resolvedTargetMeshName == "" {
				resolvedTargetMeshName = strings.TrimSpace(parsedPullInv.Name)
			}
			initiatorCtx := buildPullInitiatorContext(parsedPullInv, peerIDStr, resolvedTargetMeshID, resolvedTargetMeshName, body.PebbleLinked)
			resolvedTargetLinked = initiatorCtx.PebbleLinked
			thisNodeCtx := s.localPairingNodeContext()
			if preErr := mesh.ValidatePullEnrollPreflight(initiatorCtx, thisNodeCtx, mesh.PullPreflightOptions{
				AllowReplaceNonEmptyMesh: true,
			}); preErr != nil {
				s.meshOnboard.mu.Unlock()
				writePairingPreflightError(w, preErr)
				return
			}
			currentPeerCount = thisNodeCtx.EffectivePeerCount()
			requireNonEmptyConfirm = thisNodeCtx.IsNonEmptyMesh()
		}
		pendingCount := 0
		for _, existing := range s.meshOnboard.joinReqs {
			if existing.Status == "pending" {
				pendingCount++
			}
		}
		if pendingCount >= maxPendingLANJoinRequests {
			s.meshOnboard.mu.Unlock()
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many pending join requests", "code": "too_many_pending_requests"})
			return
		}
		matched.UsedCount++
		remaining := max(matched.MaxUses-matched.UsedCount, 0)
		exhausted := matched.UsedCount >= matched.MaxUses
		if exhausted {
			delete(s.meshOnboard.invites, matched.ID)
		}
		usedEvent := &meshInviteUsedEvent{InviteID: matched.ID, DeviceName: devName, OS: strings.TrimSpace(body.OS), Role: role, UsedCount: matched.UsedCount, MaxUses: matched.MaxUses, RemainingUses: remaining, Exhausted: exhausted, JoinedAt: now.Format(time.RFC3339)}
		sasPeer := cmp.Or(peerIDStr, "invite:"+matched.ID)
		sas := mesh.ComputeSASCode(selfPeerID, sasPeer, pollNonce)
		rec := &lanJoinRequestRecord{
			ID:                     "ljr_" + reqTok,
			PeerID:                 peerIDStr,
			Name:                   devName,
			OS:                     strings.TrimSpace(body.OS),
			Arch:                   strings.TrimSpace(body.Arch),
			App:                    joinCompat.RemoteApp,
			Version:                joinCompat.RemoteVersion,
			ProtocolVersion:        joinCompat.RemoteProtocol,
			Compat:                 &joinCompat,
			Role:                   role,
			PriorityTier:           tier,
			ListenAddrs:            append([]string(nil), body.ListenAddrs...),
			SASCode:                sas,
			Status:                 "pending",
			SourceAddr:             "invite:" + extractRemoteIP(r),
			Direction:              direction,
			TargetMeshID:           resolvedTargetMeshID,
			TargetMeshName:         resolvedTargetMeshName,
			TargetInviteURI:        resolvedTargetInviteURI,
			targetPebbleLinked:     resolvedTargetLinked,
			currentPeerCount:       currentPeerCount,
			requireNonEmptyConfirm: requireNonEmptyConfirm,
			CreatedAt:              now,
			ExpiresAt:              now.Add(defaultLANJoinRequestTTL),
			nonce:                  pollNonce,
			includeBootstrap:       includeBootstrap,
			notifyCh:               make(chan struct{}),
		}
		s.meshOnboard.joinReqs[rec.ID] = rec
		s.scheduleLANJoinRequestExpiryLocked(rec)
		view := toLANJoinRequestView(rec)
		s.meshOnboard.mu.Unlock()

		s.hub.BroadcastEvent("mesh_join_request", "", view)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"status":          "pending",
			"id":              view.ID,
			"requestId":       view.ID,
			"sasCode":         view.SASCode,
			"pollNonce":       pollNonce,
			"expiresAt":       view.ExpiresAt,
			"inviterPeerId":   selfPeerID,
			"inviterName":     s.localDeviceDisplayName(),
			"meshId":          s.meshFingerprint(),
			"serverVersion":   protocol.AppVersion,
			"serverApp":       compat.AppPebble,
			"protocolVersion": protocol.CurrentProtocol,
			"compat":          joinCompat,
		})
		h := s.hub
		s.bgWG.Add(1)
		go func() {
			defer s.bgWG.Done()
			h.BroadcastEvent("mesh_invite_used", "", usedEvent)
		}()
		return
	}

	rawTok, _, err := s.mintPairedDeviceToken(peerIDStr, devName, strings.TrimSpace(body.OS), role)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to mint device token"})
		return
	}
	if peerIDStr != "" {
		s.registerJoinedMeshPeer(peerIDStr, devName, role, tier, body.ListenAddrs)
	}
	bs := s.buildMeshBootstrapPayload(role, rawTok)
	bs.Compat = &joinCompat
	resp := map[string]any{"ok": true, "bootstrap": bs, "serverVersion": protocol.AppVersion, "serverApp": compat.AppPebble, "protocolVersion": protocol.CurrentProtocol, "compat": joinCompat}
	if includeBootstrap {
		bootReq := r.Clone(withAuthPrincipal(r.Context(), authPrincipal{Kind: principalAdmin}))
		bootReq.Method = http.MethodGet
		if bootReq.URL != nil {
			bootReq.URL.Path = "/api/bootstrap"
			bootReq.URL.RawQuery = ""
		}
		if appBoot, bErr := s.buildBootstrapPayload(bootReq); bErr == nil && appBoot != nil {
			resp["appBootstrap"] = appBoot
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type meshLeaveResponse struct {
	OK                   bool           `json:"ok"`
	RoleState            string         `json:"roleState"`
	DisconnectedPeers    int            `json:"disconnectedPeers"`
	RemovedSyncPeers     int            `json:"removedSyncPeers"`
	RemovedNodes         int            `json:"removedNodes"`
	RemovedMobileClients int            `json:"removedMobileClients"`
	RevokedInvites       int            `json:"revokedInvites"`
	ClearedJoinRequests  int            `json:"clearedJoinRequests"`
	Mesh                 hub.MeshStatus `json:"mesh"`
}

type meshLeaveClusterEvent struct {
	SelfHostID  string `json:"selfHostId"`
	LeftNetwork bool   `json:"leftNetwork"`
	RoleState   string `json:"roleState"`
}

type meshLeftEvent struct {
	SelfHostID string `json:"selfHostId"`
}

func (s *HTTPServer) cachedSelfHostID() string {
	if s.hub != nil {
		if st := s.hub.Store(); st != nil {
			if id := st.HostID(); id != "" {
				return id
			}
		}
	}
	return s.selfHostID()
}

func (s *HTTPServer) handleMeshLeave(w http.ResponseWriter, r *http.Request) {
	if authPrincipalFromRequest(r).Kind != principalAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin authorization required", "code": "admin_required"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if s.meshProfileStateDir() != "" {
		_, _ = s.backupCurrentMeshProfile(s.meshFingerprint(), s.localDeviceDisplayName())
	}
	s.meshOnboard.mu.Lock()
	revokedInvites := len(s.meshOnboard.invites)
	clearedJoinReqs := len(s.meshOnboard.joinReqs)
	if revokedInvites > 0 {
		s.meshOnboard.invites = nil
	}
	if clearedJoinReqs > 0 {
		s.meshOnboard.joinReqs = nil
	}
	if len(s.meshOnboard.rateByIP) > 0 {
		s.meshOnboard.rateByIP = nil
	}
	s.meshOnboard.mu.Unlock()
	leaveRes, err := s.hub.LeaveMeshNetwork()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.hub.ClearGenesisMeshID()
	selfHostID := s.cachedSelfHostID()
	clearedObs := false
	s.fleetObsMu.Lock()
	if len(s.fleetPeerObs) > 0 {
		s.fleetPeerObs = nil
		clearedObs = true
	}
	s.fleetObsMu.Unlock()
	fr := s.fleetRuntime()
	if curState, curActive, _, _ := fr.Snapshot(); curState != cluster.RoleStandalone || curActive != selfHostID {
		fr.SetState(cluster.RoleStandalone, selfHostID)
	}
	clearedManifest := false
	s.clusterMu.Lock()
	if s.manifestState != nil {
		s.manifestState = nil
		clearedManifest = true
	}
	s.clusterMu.Unlock()
	if revokedInvites > 0 || clearedJoinReqs > 0 ||
		leaveRes.DisconnectedPeers > 0 || leaveRes.RemovedSyncPeers > 0 ||
		leaveRes.RemovedNodes > 0 || leaveRes.RemovedMobileClients > 0 ||
		clearedObs || clearedManifest {
		s.hub.BroadcastEvent("cluster_status", "", meshLeaveClusterEvent{
			SelfHostID:  selfHostID,
			LeftNetwork: true,
			RoleState:   string(cluster.RoleStandalone),
		})
		s.hub.BroadcastEvent("mesh_left", "", meshLeftEvent{
			SelfHostID: selfHostID,
		})
	}
	writeJSON(w, http.StatusOK, meshLeaveResponse{
		OK:                   true,
		RoleState:            string(cluster.RoleStandalone),
		DisconnectedPeers:    leaveRes.DisconnectedPeers,
		RemovedSyncPeers:     leaveRes.RemovedSyncPeers,
		RemovedNodes:         leaveRes.RemovedNodes,
		RemovedMobileClients: leaveRes.RemovedMobileClients,
		RevokedInvites:       revokedInvites,
		ClearedJoinRequests:  clearedJoinReqs,
		Mesh:                 s.meshStatus(),
	})
}
