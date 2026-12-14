package channel

import (
	"bot-hub/internal/mesh"
	"bot-hub/internal/protocol"
	"bot-hub/internal/tunnel"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

const (
	defaultMeshInviteTTL      = 10 * time.Minute
	maxMeshInviteTTL          = 60 * time.Minute
	maxMeshInviteUses         = 10
	defaultLANJoinRequestTTL  = 90 * time.Second
	maxPendingLANJoinRequests = 5
	lanJoinRateWindow         = time.Minute
	lanJoinMaxPerIPPerWindow  = 5
)

type meshInviteRecord struct {
	ID          string    `json:"id"`
	EnrollToken string    `json:"-"`
	URI         string    `json:"uri"`
	MeshLink    string    `json:"meshLink,omitempty"`
	TailcatLink string    `json:"tailcatLink,omitempty"`
	Channels    []string  `json:"channels,omitempty"`
	QRURL       string    `json:"qrUrl"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	MaxUses     int       `json:"maxUses"`
	UsedCount   int       `json:"usedCount"`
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
	MeshID        string              `json:"meshId"`
	RemoteHostID  string              `json:"remoteHostId"`
	InviterPeerID string              `json:"inviterPeerId"`
	InviterName   string              `json:"inviterName"`
	MeshLink      string              `json:"meshLink"`
	FallbackLinks []string            `json:"fallbackLinks,omitempty"`
	Token         string              `json:"token,omitempty"`
	Role          string              `json:"role"`
	Peers         []meshBootstrapPeer `json:"peers,omitempty"`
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
	ID                string             `json:"id"`
	PeerID            string             `json:"peerId"`
	Name              string             `json:"name"`
	OS                string             `json:"os,omitempty"`
	Arch              string             `json:"arch,omitempty"`
	Role              string             `json:"role"`
	PriorityTier      string             `json:"priorityTier,omitempty"`
	ListenAddrs       []string           `json:"listenAddrs,omitempty"`
	SASCode           string             `json:"sasCode"`
	Status            string             `json:"status"`
	SourceAddr        string             `json:"sourceAddr,omitempty"`
	CreatedAt         time.Time          `json:"createdAt"`
	ExpiresAt         time.Time          `json:"expiresAt"`
	nonce             string
	bootstrap         *meshJoinBootstrap
	bootstrapConsumed bool
}

type lanJoinRequestView struct {
	ID           string `json:"id"`
	PeerID       string `json:"peerId"`
	Name         string `json:"name"`
	OS           string `json:"os,omitempty"`
	Arch         string `json:"arch,omitempty"`
	Role         string `json:"role"`
	PriorityTier string `json:"priorityTier,omitempty"`
	SASCode      string `json:"sasCode"`
	Status       string `json:"status"`
	CreatedAt    string `json:"createdAt"`
	ExpiresAt    string `json:"expiresAt"`
}

type meshOnboardingState struct {
	mu           sync.Mutex
	invites      map[string]*meshInviteRecord
	joinReqs     map[string]*lanJoinRequestRecord
	rateByIP     map[string][]time.Time
	lanAdv       *mesh.LANDiscoveryAdvertiser
	lanAdvClosed bool
	browseFn     func(ctx context.Context, timeout time.Duration, excludePeerID string) ([]mesh.LANDiscoveredPeer, error)
}

func (s *HTTPServer) meshFingerprint() string {
	if s == nil {
		return ""
	}
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			return mesh.MeshIDFromSeed(mn.PeerID().String())
		}
		if hid := strings.TrimSpace(s.hub.HostID()); hid != "" {
			return mesh.MeshIDFromSeed(hid)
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
		if name := strings.TrimSpace(s.hub.NodeSettings().Name); name != "" {
			return name
		}
	}
	return strings.TrimSpace(s.selfHostID())
}

func (s *HTTPServer) collectLocalAdvertisableMeshAddrs() []string {
	port := s.localMeshPort()
	if port <= 0 {
		return nil
	}
	portStr := strconv.Itoa(port)
	var out []string
	seen := make(map[string]struct{})
	for _, ip := range mesh.CollectLANIPv4s() {
		a := net.JoinHostPort(ip.String(), portStr)
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		out = append(out, a)
	}
	if len(out) == 0 && s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil && mn.LocalAddr() != nil {
			a := strings.TrimSpace(mn.LocalAddr().String())
			if a != "" {
				out = append(out, a)
			}
		}
	}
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

	adv, err := mesh.StartLANDiscoveryAdvertiser(func() (mesh.LANServiceInfo, bool) {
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
		hport := s.cfg.Port
		s.cfgMu.RUnlock()
		return mesh.LANServiceInfo{
			PeerID:       curNode.PeerID().String(),
			MeshID:       s.meshFingerprint(),
			HostID:       s.selfHostID(),
			Name:         s.localDeviceDisplayName(),
			PriorityTier: ns.PriorityTier,
			MeshPort:     mport,
			HTTPPort:     hport,
			Version:      protocol.AppVersion,
		}, true
	})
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
		}
		if now.After(req.ExpiresAt.Add(2 * time.Minute)) {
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
	tcState := s.tailcat.state
	tcLink := strings.TrimSpace(s.tailcat.link)
	s.tailcat.mu.Unlock()

	tcAddr := ""
	if mn != nil {
		tcAddr = strings.TrimSpace(mn.AdvertisedTailcatAddr())
		if tcAddr == "" && tcState == "ready" {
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

func (s *HTTPServer) buildMeshBootstrapPayload(role string) meshJoinBootstrap {
	var inviterPeerID, meshLink string
	var fallbackLinks []string
	var peersOut []meshBootstrapPeer

	var tcAddr, tcLink string
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			inviterPeerID = mn.PeerID().String()
			addrs := s.collectLocalAdvertisableMeshAddrs()
			relay := ""
			if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil {
				relay = cfg.Mesh.EffectiveRelayAddr()
			}
			tcAddr, tcLink = s.effectiveTailcatMeshAddr(mn)
			if len(addrs) > 0 {
				meshLink = mesh.FormatPeerLinkWithOptions(mn.PeerID(), addrs[0], mesh.PeerLinkOptions{
					Relay:       relay,
					TailcatAddr: tcAddr,
				})
				for _, extra := range addrs[1:] {
					fallbackLinks = append(fallbackLinks, mesh.FormatPeerLinkWithOptions(mn.PeerID(), extra, mesh.PeerLinkOptions{
						Relay:       relay,
						TailcatAddr: tcAddr,
					}))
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
	addFallback := func(l string) {
		l = strings.TrimSpace(l)
		if l == "" {
			return
		}
		if _, ok := seenLinks[l]; ok {
			return
		}
		seenLinks[l] = struct{}{}
		fallbackLinks = append(fallbackLinks, l)
	}

	if s.hub != nil {
		ns := s.hub.NodeSettings()
		peersOut = append(peersOut, meshBootstrapPeer{
			HostID:       s.selfHostID(),
			PeerID:       inviterPeerID,
			Name:         s.localDeviceDisplayName(),
			PriorityTier: ns.PriorityTier,
			Link:         meshLink,
			Online:       true,
		})
		if cfg := s.hub.Config(); cfg != nil && cfg.Sync != nil {
			for _, sp := range cfg.Sync.Peers {
				u := strings.TrimSpace(sp.URL)
				if u != "" {
					addFallback(u)
				}
				name := strings.TrimSpace(sp.Label)
				if name == "" {
					name = strings.TrimSpace(sp.ID)
				}
				peersOut = append(peersOut, meshBootstrapPeer{
					HostID: strings.TrimSpace(sp.ID),
					Name:   name,
					Link:   u,
					Online: true,
				})
			}
		}
	}

	return meshJoinBootstrap{
		MeshID:        s.meshFingerprint(),
		RemoteHostID:  s.selfHostID(),
		InviterPeerID: inviterPeerID,
		InviterName:   s.localDeviceDisplayName(),
		MeshLink:      meshLink,
		FallbackLinks: fallbackLinks,
		Token:         s.apiToken(),
		Role:          role,
		Peers:         peersOut,
	}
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
	s.hub.BroadcastEvent("cluster_status", "", map[string]any{
		"selfHostId": s.selfHostID(),
		"joinedPeer": pid.String(),
		"role":       role,
		"tier":       tier,
	})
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

func isLANJoinRequestSource(r *http.Request) (string, bool) {
	if pm, ok := tunnel.PeerMetaFromContext(r.Context()); ok {
		tc := strings.ToLower(strings.TrimSpace(string(pm.TransportClass)))
		if tc == "lan" || tc == "loopback" || tc == "local" || tc == "direct" {
			src := pm.PeerID.ShortString()
			if src == "" {
				src = "mesh-lan"
			}
			return src, true
		}
		return "", false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return "", false
	}
	if !mesh.IsPrivateOrLoopbackIP(ip) {
		return "", false
	}
	return ip.String(), true
}

func toLANJoinRequestView(rec *lanJoinRequestRecord) lanJoinRequestView {
	return lanJoinRequestView{
		ID:           rec.ID,
		PeerID:       rec.PeerID,
		Name:         rec.Name,
		OS:           rec.OS,
		Arch:         rec.Arch,
		Role:         rec.Role,
		PriorityTier: rec.PriorityTier,
		SASCode:      rec.SASCode,
		Status:       rec.Status,
		CreatedAt:    rec.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:    rec.ExpiresAt.UTC().Format(time.RFC3339),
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
		TTLSeconds int `json:"ttlSeconds"`
		MaxUses    int `json:"maxUses"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	}
	ttl := defaultMeshInviteTTL
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
		if ttl > maxMeshInviteTTL {
			ttl = maxMeshInviteTTL
		}
		if ttl < 30*time.Second {
			ttl = 30 * time.Second
		}
	}
	maxUses := body.MaxUses
	if maxUses <= 0 {
		maxUses = 1
	}
	if maxUses > maxMeshInviteUses {
		maxUses = maxMeshInviteUses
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

	addrs := s.collectLocalAdvertisableMeshAddrs()
	relay := ""
	if cfg := s.hub.Config(); cfg != nil && cfg.Mesh != nil {
		relay = cfg.Mesh.EffectiveRelayAddr()
	}
	tcAddr, tcLink := s.effectiveTailcatMeshAddr(mn)

	invPayload := mesh.InvitePayload{
		Version:     1,
		PeerID:      mn.PeerID().String(),
		EnrollToken: enrollTok,
		Addrs:       addrs,
		Relay:       relay,
		Tailcat:     tcAddr,
		Name:        s.localDeviceDisplayName(),
		MeshID:      s.meshFingerprint(),
	}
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

	uri := mesh.FormatInviteURI(invPayload)
	now := time.Now().UTC()
	rec := &meshInviteRecord{
		ID:          "inv_" + idTok,
		EnrollToken: enrollTok,
		URI:         uri,
		MeshLink:    invPayload.PrimaryMeshLink(),
		TailcatLink: tcLink,
		Channels:    channels,
		QRURL:       "/api/mesh/invites/inv_" + idTok + "/qr.png",
		CreatedAt:   now,
		ExpiresAt:   now.Add(ttl),
		MaxUses:     maxUses,
		UsedCount:   0,
	}

	s.meshOnboard.mu.Lock()
	if s.meshOnboard.invites == nil {
		s.meshOnboard.invites = make(map[string]*meshInviteRecord)
	}
	s.pruneMeshOnboardingLocked(now)
	s.meshOnboard.invites[rec.ID] = rec
	s.meshOnboard.mu.Unlock()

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
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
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
	id := strings.TrimSpace(r.PathValue("id"))
	now := time.Now().UTC()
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

func (s *HTTPServer) handleMeshLANPeers(w http.ResponseWriter, r *http.Request) {
	timeout := 1500 * time.Millisecond
	if raw := strings.TrimSpace(r.URL.Query().Get("timeoutMs")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 200 && ms <= 5000 {
			timeout = time.Duration(ms) * time.Millisecond
		}
	}
	excludePeer := ""
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			excludePeer = mn.PeerID().String()
		}
	}
	s.meshOnboard.mu.Lock()
	browse := s.meshOnboard.browseFn
	s.meshOnboard.mu.Unlock()
	if browse == nil {
		browse = mesh.BrowseLANPeers
	}
	peers, err := browse(r.Context(), timeout, excludePeer)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"peers":  []mesh.LANDiscoveredPeer{},
			"groups": []mesh.LANMeshGroup{},
			"error":  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"peers":  peers,
		"groups": mesh.GroupLANPeersByMesh(peers),
	})
}

func (s *HTTPServer) handleMeshJoinRequestCreate(w http.ResponseWriter, r *http.Request) {
	srcKey, ok := isLANJoinRequestSource(r)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "lan join requests are only accepted from local network peers",
			"code":  "lan_only_required",
		})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	mn := s.hub.MeshNode()
	selfPeerID := ""
	if mn != nil {
		selfPeerID = mn.PeerID().String()
	} else {
		selfPeerID = s.selfHostID()
	}

	var body struct {
		PeerID       string   `json:"peerId"`
		Name         string   `json:"name"`
		OS           string   `json:"os"`
		Arch         string   `json:"arch"`
		Role         string   `json:"role"`
		PriorityTier string   `json:"priorityTier"`
		Nonce        string   `json:"nonce"`
		ListenAddrs  []string `json:"listenAddrs"`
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
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "peerId does not match authenticated mesh identity",
				"code":  "peer_id_mismatch",
			})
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
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "New Device"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	role := normalizeJoinRole(body.Role)
	tier := strings.TrimSpace(body.PriorityTier)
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

	now := time.Now().UTC()
	s.meshOnboard.mu.Lock()
	if s.meshOnboard.joinReqs == nil {
		s.meshOnboard.joinReqs = make(map[string]*lanJoinRequestRecord)
	}
	if s.meshOnboard.rateByIP == nil {
		s.meshOnboard.rateByIP = make(map[string][]time.Time)
	}
	s.pruneMeshOnboardingLocked(now)

	if len(s.meshOnboard.rateByIP[srcKey]) >= lanJoinMaxPerIPPerWindow {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "too many lan join requests from this address",
			"code":  "rate_limited",
		})
		return
	}
	pendingCount := 0
	for _, existing := range s.meshOnboard.joinReqs {
		if existing.Status == "pending" {
			pendingCount++
		}
	}
	if pendingCount >= maxPendingLANJoinRequests {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "too many pending join requests",
			"code":  "too_many_pending_requests",
		})
		return
	}

	reqTok, err := mesh.RandomHexToken(8)
	if err != nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to create request id"})
		return
	}
	sas := mesh.ComputeSASCode(selfPeerID, peerIDStr, nonce)
	rec := &lanJoinRequestRecord{
		ID:           "ljr_" + reqTok,
		PeerID:       peerIDStr,
		Name:         name,
		OS:           strings.TrimSpace(body.OS),
		Arch:         strings.TrimSpace(body.Arch),
		Role:         role,
		PriorityTier: tier,
		ListenAddrs:  append([]string(nil), body.ListenAddrs...),
		SASCode:      sas,
		Status:       "pending",
		SourceAddr:   srcKey,
		CreatedAt:    now,
		ExpiresAt:    now.Add(defaultLANJoinRequestTTL),
		nonce:        nonce,
	}
	s.meshOnboard.joinReqs[rec.ID] = rec
	s.meshOnboard.rateByIP[srcKey] = append(s.meshOnboard.rateByIP[srcKey], now)
	view := toLANJoinRequestView(rec)
	s.meshOnboard.mu.Unlock()

	s.hub.BroadcastEvent("mesh_join_request", "", view)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"id":            view.ID,
		"status":        view.Status,
		"sasCode":       view.SASCode,
		"expiresAt":     view.ExpiresAt,
		"inviterPeerId": selfPeerID,
		"inviterName":   s.localDeviceDisplayName(),
		"meshId":        s.meshFingerprint(),
	})
}

func (s *HTTPServer) handleMeshJoinRequestPoll(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	nonce := strings.TrimSpace(r.Header.Get("X-Pebble-Join-Nonce"))
	if nonce == "" {
		nonce = strings.TrimSpace(r.URL.Query().Get("nonce"))
	}
	if id == "" || nonce == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "missing request id or nonce"})
		return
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
	resp := map[string]any{
		"id":        rec.ID,
		"status":    rec.Status,
		"sasCode":   rec.SASCode,
		"expiresAt": rec.ExpiresAt.UTC().Format(time.RFC3339),
	}
	if rec.Status == "approved" && rec.bootstrap != nil && !rec.bootstrapConsumed {
		cp := *rec.bootstrap
		resp["bootstrap"] = cp
		rec.bootstrapConsumed = true
		rec.bootstrap.Token = ""
	}
	s.meshOnboard.mu.Unlock()

	writeJSON(w, http.StatusOK, resp)
}

func (s *HTTPServer) handleMeshJoinRequestsList(w http.ResponseWriter, _ *http.Request) {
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
	writeJSON(w, http.StatusOK, map[string]any{"requests": out})
}

func (s *HTTPServer) handleMeshJoinRequestApprove(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	now := time.Now().UTC()

	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	rec := s.meshOnboard.joinReqs[id]
	if rec == nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found"})
		return
	}
	if rec.Status != "pending" {
		st := rec.Status
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st})
		return
	}
	bs := s.buildMeshBootstrapPayload(rec.Role)
	rec.Status = "approved"
	rec.bootstrap = &bs
	view := toLANJoinRequestView(rec)
	peerID := rec.PeerID
	name := rec.Name
	role := rec.Role
	tier := rec.PriorityTier
	addrs := append([]string(nil), rec.ListenAddrs...)
	s.meshOnboard.mu.Unlock()

	s.registerJoinedMeshPeer(peerID, name, role, tier, addrs)
	if s.hub != nil {
		s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request": view})
}

func (s *HTTPServer) handleMeshJoinRequestReject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	now := time.Now().UTC()

	s.meshOnboard.mu.Lock()
	s.pruneMeshOnboardingLocked(now)
	rec := s.meshOnboard.joinReqs[id]
	if rec == nil {
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "join request not found"})
		return
	}
	if rec.Status != "pending" {
		st := rec.Status
		s.meshOnboard.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("join request already %s", st), "status": st})
		return
	}
	rec.Status = "rejected"
	view := toLANJoinRequestView(rec)
	s.meshOnboard.mu.Unlock()

	if s.hub != nil {
		s.hub.BroadcastEvent("mesh_join_request_resolved", "", view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "request": view})
}

func (s *HTTPServer) handleMeshJoin(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		EnrollToken  string   `json:"enrollToken"`
		PeerID       string   `json:"peerId"`
		Name         string   `json:"name"`
		OS           string   `json:"os"`
		Arch         string   `json:"arch"`
		Role         string   `json:"role"`
		PriorityTier string   `json:"priorityTier"`
		ListenAddrs  []string `json:"listenAddrs"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}

	tok := strings.TrimSpace(body.EnrollToken)
	bearerAuthorized := false
	if tok == "" {
		apiTok := strings.TrimSpace(s.apiToken())
		gotBearer := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if apiTok != "" && gotBearer != "" && subtle.ConstantTimeCompare([]byte(gotBearer), []byte(apiTok)) == 1 {
			bearerAuthorized = true
		}
	}
	if tok == "" && !bearerAuthorized {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": "enrollToken is required",
			"code":  "invalid_or_expired_invite",
		})
		return
	}

	peerIDStr := strings.TrimSpace(body.PeerID)
	if pm, hasPM := tunnel.PeerMetaFromContext(r.Context()); hasPM && !pm.PeerID.IsZero() {
		if peerIDStr == "" {
			peerIDStr = pm.PeerID.String()
		} else if !strings.EqualFold(peerIDStr, pm.PeerID.String()) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "peerId does not match authenticated mesh identity",
				"code":  "peer_id_mismatch",
			})
			return
		}
	}
	if peerIDStr != "" {
		parsed, err := mesh.ParsePeerID(peerIDStr)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid peerId"})
			return
		}
		if s.hub.IsMeshPeerRevoked(parsed) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device is revoked", "code": "device_revoked"})
			return
		}
	}

	var usedEvent *meshInviteUsedEvent
	if !bearerAuthorized {
		now := time.Now().UTC()
		s.meshOnboard.mu.Lock()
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
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "invite is invalid, expired, or already used",
				"code":  "invalid_or_expired_invite",
			})
			return
		}
		matched.UsedCount++
		remaining := matched.MaxUses - matched.UsedCount
		if remaining < 0 {
			remaining = 0
		}
		exhausted := matched.UsedCount >= matched.MaxUses
		if exhausted {
			delete(s.meshOnboard.invites, matched.ID)
		}
		devName := strings.TrimSpace(body.Name)
		if devName == "" {
			devName = "New Device"
		}
		usedEvent = &meshInviteUsedEvent{
			InviteID:      matched.ID,
			DeviceName:    devName,
			OS:            strings.TrimSpace(body.OS),
			Role:          normalizeJoinRole(body.Role),
			UsedCount:     matched.UsedCount,
			MaxUses:       matched.MaxUses,
			RemainingUses: remaining,
			Exhausted:     exhausted,
			JoinedAt:      now.Format(time.RFC3339),
		}
		s.meshOnboard.mu.Unlock()
	}

	role := normalizeJoinRole(body.Role)
	tier := strings.TrimSpace(body.PriorityTier)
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
	if peerIDStr != "" {
		s.registerJoinedMeshPeer(peerIDStr, strings.TrimSpace(body.Name), role, tier, body.ListenAddrs)
	}

	if usedEvent != nil {
		s.hub.BroadcastEvent("mesh_invite_used", "", usedEvent)
	}

	bs := s.buildMeshBootstrapPayload(role)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"bootstrap": bs,
	})
}
