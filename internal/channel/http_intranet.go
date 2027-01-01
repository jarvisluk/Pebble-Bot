package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/intranet"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type IntranetServiceItem struct {
	ID         string `json:"id"`
	Target     string `json:"target"`
	DeviceName string `json:"deviceName"`
	IsSelf     bool   `json:"isSelf"`
	Port       int    `json:"port"`
	Title      string `json:"title,omitempty"`
	Process    string `json:"process,omitempty"`
	Scheme     string `json:"scheme"`
	URL        string `json:"url"`
}

func (s *HTTPServer) initIntranet() {
	s.intranetOnce.Do(func() {
		s.intranetForwards = intranet.NewForwardManager(s.dialIntranetTarget, s.isLocalIntranetPortBlocked)
		s.intranetSessions = intranet.NewSessionManager(s.dialIntranetTarget)
		s.intranetScanner = intranet.NewScanner(func(port int) bool {
			if s.isLocalIntranetPortBlocked(port) {
				return true
			}
			if s.intranetForwards != nil && s.intranetForwards.ActiveLocalPorts()[port] {
				return true
			}
			if s.hub != nil {
				if snap := s.hub.IntranetSettingsSnapshot(); slices.Contains(snap.HiddenPorts, port) {
					return true
				}
			}
			return false
		})
		if s.intranetMesh = intranet.NewMeshServer(intranet.MeshServerOptions{AllowAccess: s.peerIntranetAllowed, IsRevoked: s.isMeshPeerRevoked, IsPeerTrusted: s.isMeshPeerTrusted, IsPortDenied: s.isLocalIntranetPortBlocked, Discover: func(ctx context.Context) []intranet.DiscoveredService { return s.intranetScanner.Scan(ctx, false) }}); s.hub != nil {
			snap := s.hub.IntranetSettingsSnapshot()
			s.intranetForwards.SyncRules(snap.Forwards)
		}
	})
}
func (s *HTTPServer) closeIntranet() {
	if s.intranetMesh != nil {
		s.intranetMesh.Close()
	}
	if s.intranetSessions != nil {
		s.intranetSessions.Close()
	}
	if s.intranetForwards != nil {
		s.intranetForwards.Close()
	}
}
func (s *HTTPServer) attachIntranetMeshServer(mn *mesh.Node) {
	if s == nil || mn == nil {
		return
	}
	s.initIntranet()
	s.intranetMesh.Attach(mn)
}
func (s *HTTPServer) peerIntranetAllowed() bool {
	if s == nil || s.hub == nil {
		return true
	}
	return s.hub.IntranetPeerAccessAllowed()
}
func (s *HTTPServer) isLocalIntranetPortBlocked(port int) bool {
	if !intranet.IsValidPort(port) {
		return true
	}
	s.cfgMu.RLock()
	selfHTTPPort := s.cfg.Port
	s.cfgMu.RUnlock()
	zzSet(selfHTTPPort <= 0, &selfHTTPPort, 3789)
	if port == selfHTTPPort {
		return true
	}
	return intranet.IsNoisePortOrProcess(port, "")
}
func (s *HTTPServer) normalizeIntranetTarget(raw string) (canonical string, hostID string, isSelf bool) {
	trimmed, selfID := strings.TrimSpace(raw), strings.TrimSpace(s.selfHostID())
	selfCanonical := "local"
	if selfID != "" {
		selfCanonical = "host:" + selfID
	}
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return selfCanonical, selfID, true
	}
	spec := desktop.ParseTarget(trimmed)
	if spec.IsLocalFor(selfID) || (spec.Kind == desktop.TargetKindNode && selfID != "" && strings.EqualFold(spec.NodeID, selfID)) {
		return selfCanonical, selfID, true
	}
	if spec.Kind == desktop.TargetKindHost && spec.HostID != "" {
		if selfID != "" && strings.EqualFold(spec.HostID, selfID) {
			return selfCanonical, selfID, true
		}
		return "host:" + spec.HostID, spec.HostID, false
	}
	if spec.Kind == desktop.TargetKindNode && spec.NodeID != "" {
		for _, peer := range s.configuredPeerHosts() {
			if peer.ID != "" && strings.EqualFold(peer.ID, spec.NodeID) {
				return "host:" + peer.ID, peer.ID, false
			}
		}
		return spec.NodeID, spec.NodeID, false
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "host:") {
		hid := strings.TrimSpace(trimmed[len("host:"):])
		if selfID != "" && strings.EqualFold(hid, selfID) {
			return selfCanonical, selfID, true
		}
		return "host:" + hid, hid, false
	}
	if selfID != "" && strings.EqualFold(trimmed, selfID) {
		return selfCanonical, selfID, true
	}
	return "host:" + trimmed, trimmed, false
}
func (s *HTTPServer) resolveIntranetDeviceName(target string) string {
	canonical, hostID, isSelf := s.normalizeIntranetTarget(target)
	if isSelf {
		return cmp.Or(s.localDeviceDisplayName(), hostID, canonical)
	}
	for _, peer := range s.configuredPeerHosts() {
		if strings.EqualFold(peer.ID, hostID) {
			if lbl := strings.TrimSpace(peer.Label); lbl != "" {
				return lbl
			}
			return peer.ID
		}
	}
	if s.hub != nil {
		for _, c := range s.hub.PeerCapabilities(context.Background()) {
			if strings.EqualFold(c.PeerID, hostID) {
				if dn := strings.TrimSpace(c.DisplayName()); dn != "" {
					return dn
				}
			}
		}
	}
	if hostID != "" {
		return hostID
	}
	return canonical
}
func (s *HTTPServer) resolveMeshPeerForHost(ctx context.Context, hostID string) (mesh.PeerID, bool) {
	hid := strings.TrimSpace(hostID)
	if hid == "" || s.hub == nil {
		return mesh.ZeroPeerID, false
	}
	if pid, ok := s.hub.ResolveDeviceMeshPeer(hid); ok && !pid.IsZero() {
		return pid, true
	}
	if peerCfg, ok := s.findPeerHost(hid); ok {
		if pid, ok := s.resolvePeerMeshID(ctx, peerCfg); ok && !pid.IsZero() {
			return pid, true
		}
	}
	return mesh.ZeroPeerID, false
}
func (s *HTTPServer) dialIntranetTarget(ctx context.Context, target string, port int) (net.Conn, error) {
	if !intranet.IsValidPort(port) {
		return nil, &intranet.IntranetError{Code: intranet.ErrCodeInvalidPort, Message: "invalid port number"}
	}
	_, hostID, isSelf := s.normalizeIntranetTarget(target)
	if isSelf {
		if s.isLocalIntranetPortBlocked(port) {
			return nil, &intranet.IntranetError{Code: intranet.ErrCodePortBlocked, Message: "requested port is blocked by host policy"}
		}
		return intranet.DialLocalLoopback(ctx, port)
	}
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			if pid, ok := s.resolveMeshPeerForHost(ctx, hostID); ok {
				if s.isMeshPeerRevoked(pid) {
					return nil, &intranet.IntranetError{Code: intranet.ErrCodePeerRevoked, Message: "mesh peer is revoked"}
				}
				conn, err := intranet.DialPeerPort(ctx, mn, pid, port)
				if err == nil {
					return conn, nil
				}
				var ie *intranet.IntranetError
				if errors.As(err, &ie) {
					return nil, err
				}
			}
		}
	}
	if _, ok := s.findPeerHost(hostID); ok {
		wsConn, resp, cleanup, err := s.dialPeerWebSocket(ctx, hostID, fmt.Sprintf("/api/peer/intranet/connect?port=%d", port), nil)
		if err != nil {
			if resp != nil && resp.StatusCode == http.StatusForbidden {
				return nil, &intranet.IntranetError{Code: intranet.ErrCodeIntranetDisabled, Message: "peer web service access is disabled on this device"}
			}
			if resp == nil {
				return nil, &intranet.IntranetError{Code: intranet.ErrCodePeerOffline, Message: fmt.Sprintf("device %q is offline or unreachable", hostID)}
			}
			return nil, &intranet.IntranetError{Code: intranet.ErrCodePortUnreachable, Message: err.Error()}
		}
		return newWSNetConn(ctx, wsConn, cleanup, fmt.Sprintf("host:%s:%d", hostID, port)), nil
	}
	return nil, &intranet.IntranetError{Code: intranet.ErrCodePeerOffline, Message: fmt.Sprintf("device %q is offline or unreachable", hostID)}
}
func (s *HTTPServer) discoverRemoteHostServices(ctx context.Context, hostID string) ([]intranet.DiscoveredService, error) {
	if s.hub != nil {
		if mn := s.hub.MeshNode(); mn != nil {
			if pid, ok := s.resolveMeshPeerForHost(ctx, hostID); ok && !s.isMeshPeerRevoked(pid) {
				list, err := intranet.DiscoverPeerServices(ctx, mn, pid)
				if err == nil {
					return list, nil
				}
				var ie *intranet.IntranetError
				if errors.As(err, &ie) && ie.Code == intranet.ErrCodeIntranetDisabled {
					return nil, err
				}
			}
		}
	}
	if _, ok := s.findPeerHost(hostID); ok {
		var resp struct {
			AllowPeerAccess *bool                        `json:"allowPeerAccess"`
			Services        []intranet.DiscoveredService `json:"services"`
		}
		if err := s.callPeerDesktopJSON(ctx, hostID, http.MethodGet, "/api/peer/intranet/services", nil, &resp); err != nil {
			return nil, err
		}
		if resp.AllowPeerAccess != nil && !*resp.AllowPeerAccess {
			return nil, &intranet.IntranetError{Code: intranet.ErrCodeIntranetDisabled, Message: "peer web service access is disabled"}
		}
		return resp.Services, nil
	}
	return nil, &intranet.IntranetError{Code: intranet.ErrCodePeerOffline, Message: "peer offline"}
}
func (s *HTTPServer) collectAllIntranetServices(ctx context.Context, force bool, callerViaTunnel bool) []IntranetServiceItem {
	s.initIntranet()
	var items []IntranetServiceItem
	var mu sync.Mutex
	var wg sync.WaitGroup
	selfID, selfTarget := strings.TrimSpace(s.selfHostID()), "local"
	zzSet(selfID != "", &selfTarget, "host:"+selfID)
	if selfName := s.resolveIntranetDeviceName("local"); !callerViaTunnel || s.peerIntranetAllowed() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			localList := s.intranetScanner.Scan(ctx, force)
			mu.Lock()
			for _, svc := range localList {
				items = append(items, IntranetServiceItem{ID: fmt.Sprintf("%s:%d", selfTarget, svc.Port), Target: selfTarget, DeviceName: selfName, IsSelf: true, Port: svc.Port, Title: svc.Title, Process: svc.Process, Scheme: "http", URL: fmt.Sprintf("http://localhost:%d", svc.Port)})
			}
			mu.Unlock()
		}()
	}
	seenHosts := make(map[string]bool)
	normHostKey := func(raw string) string {
		_, hid, _ := s.normalizeIntranetTarget(raw)
		if hid != "" {
			return strings.ToLower(strings.TrimSpace(hid))
		}
		return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "host:"))
	}
	if selfID != "" {
		seenHosts[normHostKey(selfID)] = true
	}
	type peerTarget struct {
		hostID, name string
	}
	var remotePeers []peerTarget
	for _, p := range s.configuredPeerHosts() {
		hid := strings.TrimSpace(p.ID)
		key := normHostKey(hid)
		if hid == "" || key == "" || seenHosts[key] {
			continue
		}
		seenHosts[key] = true
		name := cmp.Or(strings.TrimSpace(p.Label), hid)
		remotePeers = append(remotePeers, peerTarget{hostID: hid, name: name})
	}
	if s.hub != nil {
		pctx, pcancel := context.WithTimeout(ctx, 800*time.Millisecond)
		caps := s.hub.PeerCapabilities(pctx)
		pcancel()
		for _, c := range caps {
			hid := strings.TrimSpace(c.PeerID)
			if c.IsLocal || hid == "" || strings.EqualFold(hid, "local") || !c.Online {
				continue
			}
			if strings.EqualFold(c.PriorityTier, "client_only") {
				continue
			}
			key := normHostKey(hid)
			if key == "" || seenHosts[key] {
				continue
			}
			seenHosts[key] = true
			remotePeers = append(remotePeers, peerTarget{hostID: hid, name: c.DisplayName()})
		}
	}
	for _, rp := range remotePeers {
		wg.Add(1)
		go func(pt peerTarget) {
			defer wg.Done()
			rctx, rcancel := context.WithTimeout(ctx, 1800*time.Millisecond)
			defer rcancel()
			svcs, err := s.discoverRemoteHostServices(rctx, pt.hostID)
			if err != nil || len(svcs) == 0 {
				return
			}
			target := "host:" + pt.hostID
			mu.Lock()
			for _, svc := range svcs {
				items = append(items, IntranetServiceItem{ID: fmt.Sprintf("%s:%d", target, svc.Port), Target: target, DeviceName: pt.name, IsSelf: false, Port: svc.Port, Title: svc.Title, Process: svc.Process, Scheme: "http", URL: fmt.Sprintf("http://localhost:%d", svc.Port)})
			}
			mu.Unlock()
		}(rp)
	}
	wg.Wait()
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsSelf != items[j].IsSelf {
			return items[i].IsSelf
		}
		if items[i].DeviceName != items[j].DeviceName {
			return items[i].DeviceName < items[j].DeviceName
		}
		return items[i].Port < items[j].Port
	})
	zzSet(items == nil, &items, []IntranetServiceItem{})
	return items
}
const (
	intranetServicesFreshTTL       = 10 * time.Second
	intranetServicesStaleTTL       = 25 * time.Second
	intranetServicesRefreshTimeout = 3 * time.Second
)

type intranetServicesCacheKey struct {
	callerViaTunnel bool
	allowPeerAccess bool
}

type intranetServicesCacheEntry struct {
	items      []IntranetServiceItem
	updatedAt  time.Time
	gen        uint64
	refreshing bool
	waitCh     chan struct{}
}

func cloneIntranetServiceItems(in []IntranetServiceItem) []IntranetServiceItem {
	if len(in) == 0 {
		return []IntranetServiceItem{}
	}
	out := make([]IntranetServiceItem, len(in))
	copy(out, in)
	return out
}

func (s *HTTPServer) invalidateIntranetServicesCache() {
	if s == nil {
		return
	}
	s.intranetServicesMu.Lock()
	s.intranetServicesGen++
	for _, ent := range s.intranetServicesCache {
		ent.updatedAt = time.Time{}
	}
	s.intranetServicesMu.Unlock()
}

func (s *HTTPServer) collectAllIntranetServicesCached(ctx context.Context, force bool, callerViaTunnel bool) []IntranetServiceItem {
	key := intranetServicesCacheKey{
		callerViaTunnel: callerViaTunnel,
		allowPeerAccess: s.peerIntranetAllowed(),
	}
	if force {
		s.invalidateIntranetServicesCache()
		s.intranetServicesMu.Lock()
		gen := s.intranetServicesGen
		s.intranetServicesMu.Unlock()
		items := s.collectAllIntranetServices(ctx, true, callerViaTunnel)
		s.intranetServicesMu.Lock()
		if s.intranetServicesGen == gen {
			if s.intranetServicesCache == nil {
				s.intranetServicesCache = make(map[intranetServicesCacheKey]*intranetServicesCacheEntry)
			}
			ent := s.intranetServicesCache[key]
			if ent == nil {
				ent = &intranetServicesCacheEntry{}
				s.intranetServicesCache[key] = ent
			}
			ent.items = cloneIntranetServiceItems(items)
			ent.updatedAt = time.Now()
			ent.gen = gen
		}
		s.intranetServicesMu.Unlock()
		return items
	}
	for {
		now := time.Now()
		s.intranetServicesMu.Lock()
		if s.intranetServicesCache == nil {
			s.intranetServicesCache = make(map[intranetServicesCacheKey]*intranetServicesCacheEntry)
		}
		ent := s.intranetServicesCache[key]
		if ent == nil {
			ent = &intranetServicesCacheEntry{}
			s.intranetServicesCache[key] = ent
		}
		if !ent.updatedAt.IsZero() && now.Sub(ent.updatedAt) < intranetServicesStaleTTL {
			hit := cloneIntranetServiceItems(ent.items)
			if now.Sub(ent.updatedAt) >= intranetServicesFreshTTL && !ent.refreshing {
				ent.refreshing = true
				gen := s.intranetServicesGen
				s.intranetServicesMu.Unlock()
				go func() {
					bgCtx, bgCancel := context.WithTimeout(s.serverBaseContext(), intranetServicesRefreshTimeout)
					defer bgCancel()
					fresh := s.collectAllIntranetServices(bgCtx, false, callerViaTunnel)
					s.intranetServicesMu.Lock()
					if s.intranetServicesGen == gen {
						ent.items = cloneIntranetServiceItems(fresh)
						ent.updatedAt = time.Now()
						ent.gen = gen
					}
					ent.refreshing = false
					if ent.waitCh != nil {
						close(ent.waitCh)
						ent.waitCh = nil
					}
					s.intranetServicesMu.Unlock()
				}()
				return hit
			}
			s.intranetServicesMu.Unlock()
			return hit
		}
		if ent.refreshing {
			if ent.waitCh == nil {
				ent.waitCh = make(chan struct{})
			}
			waitCh := ent.waitCh
			s.intranetServicesMu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return []IntranetServiceItem{}
			}
		}
		ent.refreshing = true
		waitCh := make(chan struct{})
		ent.waitCh = waitCh
		gen := s.intranetServicesGen
		s.intranetServicesMu.Unlock()

		items := s.collectAllIntranetServices(ctx, false, callerViaTunnel)
		s.intranetServicesMu.Lock()
		if s.intranetServicesGen == gen {
			ent.items = cloneIntranetServiceItems(items)
			ent.updatedAt = time.Now()
			ent.gen = gen
		}
		ent.refreshing = false
		if ent.waitCh == waitCh {
			close(waitCh)
			ent.waitCh = nil
		}
		s.intranetServicesMu.Unlock()
		return items
	}
}

func (s *HTTPServer) handleIntranetServices(w http.ResponseWriter, r *http.Request) {
	s.initIntranet()
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("fresh") == "1"
	svcs, forwards := s.collectAllIntranetServicesCached(r.Context(), force, tunnel.ViaTunnel(r)), s.intranetForwards.Snapshot(s.resolveIntranetDeviceName)
	if forwards == nil {
		forwards = []intranet.ForwardView{}
	}
	var hidden []int
	if s.hub != nil {
		hidden = s.hub.IntranetSettingsSnapshot().HiddenPorts
	}
	zzSet(hidden == nil, &hidden, []int{})
	writeJSON(w, http.StatusOK, map[string]any{"selfHostId": s.selfHostID(), "selfDeviceName": s.resolveIntranetDeviceName("local"), "allowPeerAccess": s.peerIntranetAllowed(), "hiddenPorts": hidden, "services": svcs, "forwards": forwards})
}
func (s *HTTPServer) handlePeerIntranetServices(w http.ResponseWriter, r *http.Request) {
	s.initIntranet()
	if allowed := s.peerIntranetAllowed(); !allowed {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer web service access is disabled on this device", "code": intranet.ErrCodeIntranetDisabled, "allowPeerAccess": false})
		return
	}
	svcs := s.intranetScanner.Scan(r.Context(), false)
	if svcs == nil {
		svcs = []intranet.DiscoveredService{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"allowPeerAccess": true, "services": svcs})
}
func (s *HTTPServer) handleCreateIntranetSession(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot allocate browser proxy sessions"})
		return
	}
	s.initIntranet()
	var body struct {
		Target string `json:"target"`
		Port   int    `json:"port"`
		URL    string `json:"url,omitempty"`
		Path   string `json:"path,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	reqPath, port := strings.TrimSpace(body.Path), body.Port
	if strings.TrimSpace(body.URL) != "" {
		if u, err := url.Parse(strings.TrimSpace(body.URL)); err == nil {
			if port <= 0 && u.Port() != "" {
				if p, perr := strconv.Atoi(u.Port()); perr == nil {
					port = p
				}
			}
			if reqPath == "" {
				p := u.EscapedPath()
				if p = cmp.Or(p, "/"); u.RawQuery != "" {
					p += "?" + u.RawQuery
				}
				if u.Fragment != "" {
					p += "#" + u.Fragment
				}
				reqPath = p
			}
		}
	}
	if !intranet.IsValidPort(port) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "valid port is required", "code": intranet.ErrCodeInvalidPort})
		return
	}
	canonicalTarget, hostID, isSelf := s.normalizeIntranetTarget(body.Target)
	if isSelf && tunnel.ViaTunnel(r) && !s.peerIntranetAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer web service access is disabled on this device", "code": intranet.ErrCodeIntranetDisabled})
		return
	}
	if isSelf && s.isLocalIntranetPortBlocked(port) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "requested port is blocked by host policy", "code": intranet.ErrCodePortBlocked})
		return
	}
	bindHost, publicHost := s.resolveSessionBindAndPublicHost(r)
	deviceName := s.resolveIntranetDeviceName(canonicalTarget)
	sess, err := s.intranetSessions.OpenOrReuse(canonicalTarget, deviceName, port, bindHost, publicHost, reqPath)
	if err != nil {
		writeIntranetErr(w, err)
		return
	}
	probeCtx, probeCancel := context.WithTimeout(r.Context(), 1200*time.Millisecond)
	probeConn, probeErr := s.dialIntranetTarget(probeCtx, canonicalTarget, port)
	probeCancel()
	reachable := probeErr == nil
	var errCode string
	var suggested []intranet.DiscoveredService
	if probeConn != nil {
		_ = probeConn.Close()
	} else {
		var ie *intranet.IntranetError
		if errors.As(probeErr, &ie) {
			errCode = ie.Code
		}
		if errCode != intranet.ErrCodeIntranetDisabled && errCode != intranet.ErrCodePeerOffline {
			sctx, scancel := context.WithTimeout(r.Context(), 1200*time.Millisecond)
			if isSelf {
				suggested = s.intranetScanner.Scan(sctx, true)
			} else if hostID != "" {
				suggested, _ = s.discoverRemoteHostServices(sctx, hostID)
			}
			scancel()
		}
	}
	if suggested == nil {
		suggested = []intranet.DiscoveredService{}
	}
	outTarget := canonicalTarget
	if isSelf && s.selfHostID() != "" {
		outTarget = "host:" + s.selfHostID()
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "target": outTarget, "deviceName": deviceName, "isSelf": isSelf, "reachable": reachable, "code": errCode, "suggestedPorts": suggested})
}
func (s *HTTPServer) resolveSessionBindAndPublicHost(r *http.Request) (bindHost string, publicHost string) {
	reqHost := strings.TrimSpace(r.Host)
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		reqHost = h
	}
	if reqHost = strings.Trim(reqHost, "[]"); reqHost == "" || reqHost == "127.0.0.1" || strings.EqualFold(reqHost, "localhost") || reqHost == "::1" {
		if strings.EqualFold(reqHost, "localhost") {
			return "127.0.0.1", "localhost"
		}
		return "127.0.0.1", "127.0.0.1"
	}
	s.cfgMu.RLock()
	cfgHost := strings.TrimSpace(s.cfg.Host)
	s.cfgMu.RUnlock()
	if cfgHost != "" && cfgHost != "127.0.0.1" && !strings.EqualFold(cfgHost, "localhost") {
		return cfgHost, reqHost
	}
	return "127.0.0.1", "127.0.0.1"
}
func (s *HTTPServer) handleIntranetConnectWS(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot open raw port streams"})
		return
	}
	s.serveIntranetWSBridge(w, r, r.URL.Query().Get("target"), r.URL.Query().Get("port"), false)
}
func (s *HTTPServer) handlePeerIntranetConnectWS(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot open raw port streams"})
		return
	}
	s.serveIntranetWSBridge(w, r, "local", r.URL.Query().Get("port"), true)
}
func (s *HTTPServer) serveIntranetWSBridge(w http.ResponseWriter, r *http.Request, rawTarget, rawPort string, forcePeerPolicy bool) {
	s.initIntranet()
	port, err := strconv.Atoi(strings.TrimSpace(rawPort))
	if err != nil || !intranet.IsValidPort(port) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid port", "code": intranet.ErrCodeInvalidPort})
		return
	}
	canonicalTarget, _, isSelf := s.normalizeIntranetTarget(rawTarget)
	if isSelf && (forcePeerPolicy || tunnel.ViaTunnel(r)) && !s.peerIntranetAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer web service access is disabled on this device", "code": intranet.ErrCodeIntranetDisabled})
		return
	}
	dctx, dcancel := context.WithTimeout(r.Context(), 6*time.Second)
	upstream, derr := s.dialIntranetTarget(dctx, canonicalTarget, port)
	dcancel()
	if derr != nil {
		writeIntranetErr(w, derr)
		return
	}
	wsConn, werr := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if werr != nil {
		_ = upstream.Close()
		return
	}
	wsAdapter := newWSNetConn(r.Context(), wsConn, nil, "ws-client")
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	intranet.SpliceConns(wsAdapter, upstream)
}
func (s *HTTPServer) handleListIntranetForwards(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	s.initIntranet()
	items := s.intranetForwards.Snapshot(s.resolveIntranetDeviceName)
	if items == nil {
		items = []intranet.ForwardView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"allowPeerAccess": s.peerIntranetAllowed(), "forwards": items})
}
func (s *HTTPServer) handleUpsertIntranetForward(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot modify host port forwards directly"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	s.initIntranet()
	pathID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		ID         string `json:"id,omitempty"`
		Name       string `json:"name,omitempty"`
		Target     string `json:"target"`
		RemotePort int    `json:"remotePort"`
		LocalPort  int    `json:"localPort"`
		Enabled    *bool  `json:"enabled,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	id := pathID
	zzSet(id == "", &id, strings.TrimSpace(body.ID))
	if pathID != "" && (body.Target == "" || body.RemotePort == 0 || body.LocalPort == 0) {
		snap := s.hub.IntranetSettingsSnapshot()
		for _, existing := range snap.Forwards {
			if existing.ID == pathID {
				if body.Target = cmp.Or(body.Target, existing.Target); body.RemotePort == 0 {
					body.RemotePort = existing.RemotePort
				}
				if body.LocalPort == 0 {
					body.LocalPort = existing.LocalPort
				}
				if strings.TrimSpace(body.Name) == "" {
					body.Name = existing.Name
				}
				break
			}
		}
	}
	canonicalTarget, _, isSelf := s.normalizeIntranetTarget(body.Target)
	if isSelf && body.LocalPort == body.RemotePort {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot forward a local port to the exact same port on this device", "code": intranet.ErrCodePortInUse})
		return
	}
	if s.isLocalIntranetPortBlocked(body.LocalPort) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "localPort is reserved by Pebble or system services", "code": intranet.ErrCodePortBlocked})
		return
	}
	savedTarget := canonicalTarget
	if isSelf && s.selfHostID() != "" {
		savedTarget = "host:" + s.selfHostID()
	}
	rule, allRules, err := s.hub.UpsertIntranetForward(hub.UpsertPortForwardInput{ID: id, Name: body.Name, Target: savedTarget, RemotePort: body.RemotePort, LocalPort: body.LocalPort, Enabled: body.Enabled})
	if err != nil {
		writeIntranetErr(w, err)
		return
	}
	s.intranetForwards.SyncRules(allRules)
	s.intranetScanner.Invalidate()
	s.invalidateIntranetServicesCache()
	items := s.intranetForwards.Snapshot(s.resolveIntranetDeviceName)
	var activeView *intranet.ForwardView
	for i := range items {
		if items[i].ID == rule.ID {
			activeView = &items[i]
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"forward": activeView, "forwards": items})
}
func (s *HTTPServer) handleDeleteIntranetForward(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot modify host port forwards"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	s.initIntranet()
	id := strings.TrimSpace(r.PathValue("id"))
	remaining, removed, err := s.hub.DeleteIntranetForward(id)
	if err != nil {
		writeIntranetErr(w, err)
		return
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "forward rule not found"})
		return
	}
	s.intranetForwards.SyncRules(remaining)
	s.intranetScanner.Invalidate()
	s.invalidateIntranetServicesCache()
	items := s.intranetForwards.Snapshot(s.resolveIntranetDeviceName)
	if items == nil {
		items = []intranet.ForwardView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "forwards": items})
}
func (s *HTTPServer) handleSetIntranetHiddenPort(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot mutate intranet settings"})
		return
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	s.initIntranet()
	var body struct {
		Port   int  `json:"port"`
		Hidden bool `json:"hidden"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	snap, err := s.hub.SetIntranetPortHidden(body.Port, body.Hidden)
	if err != nil {
		writeIntranetErr(w, err)
		return
	}
	s.intranetScanner.Invalidate()
	s.invalidateIntranetServicesCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hiddenPorts": snap.HiddenPorts})
}
func writeIntranetErr(w http.ResponseWriter, err error) {
	var ie *intranet.IntranetError
	if errors.As(err, &ie) {
		status := http.StatusBadRequest
		switch ie.Code {
		case intranet.ErrCodeIntranetDisabled, intranet.ErrCodePortBlocked, intranet.ErrCodePeerRevoked:
			status = http.StatusForbidden
		case intranet.ErrCodePortUnreachable, intranet.ErrCodePeerOffline:
			status = http.StatusBadGateway
		case intranet.ErrCodePortInUse:
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"error": ie.Error(), "code": ie.Code})
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
}

type wsNetConn struct {
	ctx       context.Context
	cancel    context.CancelFunc
	ws        *websocket.Conn
	cleanup   func()
	label     string
	readMu    sync.Mutex
	curR      io.Reader
	closeOnce sync.Once
	dlMu      sync.Mutex
	readDL    time.Time
	writeDL   time.Time
}

func newWSNetConn(parent context.Context, ws *websocket.Conn, cleanup func(), label string) *wsNetConn {
	ws.SetReadLimit(16 << 20)
	ctx, cancel := context.WithCancel(parent)
	return &wsNetConn{ctx: ctx, cancel: cancel, ws: ws, cleanup: cleanup, label: label}
}
func (c *wsNetConn) getReadDeadline() time.Time {
	c.dlMu.Lock()
	t := c.readDL
	c.dlMu.Unlock()
	return t
}
func (c *wsNetConn) getWriteDeadline() time.Time {
	c.dlMu.Lock()
	t := c.writeDL
	c.dlMu.Unlock()
	return t
}
func (c *wsNetConn) Read(p []byte) (int, error) {
	if dl := c.getReadDeadline(); !dl.IsZero() && !dl.After(time.Now()) {
		return 0, os.ErrDeadlineExceeded
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for {
		if c.curR != nil {
			n, err := c.curR.Read(p)
			if err == io.EOF {
				if c.curR = nil; n > 0 {
					return n, nil
				}
				continue
			}
			return n, err
		}
		_, r, err := c.ws.Reader(c.ctx)
		if err != nil {
			return 0, io.EOF
		}
		c.curR = r
	}
}
func (c *wsNetConn) Write(p []byte) (int, error) {
	dl := c.getWriteDeadline()
	if !dl.IsZero() && !dl.After(time.Now()) {
		return 0, os.ErrDeadlineExceeded
	}
	if len(p) == 0 {
		return 0, nil
	}
	writeCtx := c.ctx
	var cancel context.CancelFunc
	if !dl.IsZero() {
		writeCtx, cancel = context.WithDeadline(c.ctx, dl)
		defer cancel()
	}
	if err := c.ws.Write(writeCtx, websocket.MessageBinary, p); err != nil {
		if !dl.IsZero() && errors.Is(writeCtx.Err(), context.DeadlineExceeded) && c.ctx.Err() == nil {
			return 0, fmt.Errorf("%w: %v", os.ErrDeadlineExceeded, err)
		}
		return 0, err
	}
	return len(p), nil
}
func (c *wsNetConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.cancel()
		if err = c.ws.Close(websocket.StatusNormalClosure, ""); c.cleanup != nil {
			c.cleanup()
		}
	})
	return err
}
func (c *wsNetConn) LocalAddr() net.Addr  { return wsAddr("ws-local") }
func (c *wsNetConn) RemoteAddr() net.Addr { return wsAddr(c.label) }
func (c *wsNetConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}
func (c *wsNetConn) SetReadDeadline(t time.Time) error {
	c.dlMu.Lock()
	c.readDL = t
	c.dlMu.Unlock()
	return nil
}
func (c *wsNetConn) SetWriteDeadline(t time.Time) error {
	c.dlMu.Lock()
	c.writeDL = t
	c.dlMu.Unlock()
	return nil
}

type wsAddr string

func (a wsAddr) Network() string { return "ws" }
func (a wsAddr) String() string  { return string(a) }
