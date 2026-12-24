package channel

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

const maxMeshPunchTargets = 4

var (
	meshPunchPayload    = []byte("PBHP")
	meshPunchCGNATBlock = netip.MustParsePrefix("100.64.0.0/10")
)

type meshPunchRequest struct {
	PeerID   string   `json:"peerId,omitempty"`
	UDPAddrs []string `json:"udpAddrs,omitempty"`
	Refresh  *bool    `json:"refresh,omitempty"`
}

func (s *HTTPServer) invalidateMeshAddrCaches() {
	if s == nil {
		return
	}
	s.meshOnboard.addrsCacheMu.Lock()
	s.meshOnboard.addrsCacheAt = time.Time{}
	s.meshOnboard.addrsCacheVal = nil
	s.meshOnboard.addrsCacheMu.Unlock()

	s.directMeshLinkMu.Lock()
	s.directMeshLinkExp = time.Time{}
	s.directMeshLinkVal = ""
	s.meshEntryLinksExp = time.Time{}
	s.meshEntryLinksVal = nil
	s.directMeshLinkMu.Unlock()
}

func isPunchableWANAddr(raw string) (*net.UDPAddr, bool) {
	ap, err := netip.ParseAddrPort(strings.TrimSpace(raw))
	if err != nil || ap.Port() == 0 {
		return nil, false
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() ||
		ip.IsPrivate() ||
		ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		meshPunchCGNATBlock.Contains(ip) {
		return nil, false
	}
	return net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, ap.Port())), true
}

func (s *HTTPServer) handleMeshPunch(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub is not initialized", "code": "hub_unavailable"})
		return
	}
	p := authPrincipalFromRequest(r)
	if p.Kind != principalAdmin && (p.Kind != principalDevice || p.isRestrictedDeviceToken()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "code": "forbidden"})
		return
	}
	mn := s.hub.MeshNode()
	if mn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mesh runtime unavailable", "code": "mesh_unavailable"})
		return
	}
	var req meshPunchRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body", "code": "invalid_json"})
			return
		}
	}

	seen := make(map[string]struct{}, maxMeshPunchTargets)
	targets := make([]*net.UDPAddr, 0, maxMeshPunchTargets)
	skipped := 0
	for _, raw := range req.UDPAddrs {
		if len(targets) >= maxMeshPunchTargets {
			break
		}
		ua, ok := isPunchableWANAddr(raw)
		if !ok {
			if strings.TrimSpace(raw) != "" {
				skipped++
			}
			continue
		}
		canon := ua.String()
		if _, dup := seen[canon]; dup {
			continue
		}
		seen[canon] = struct{}{}
		targets = append(targets, ua)
	}

	punched := make([]string, 0, len(targets))
	if mc := mn.MagicConn(); mc != nil {
		for _, ua := range targets {
			if _, err := mc.WriteTo(meshPunchPayload, ua); err == nil {
				punched = append(punched, ua.String())
			}
		}
	}

	if rawPeer := strings.TrimSpace(req.PeerID); rawPeer != "" && len(punched) > 0 {
		if pid, err := mesh.ParsePeerID(rawPeer); err == nil && !pid.IsZero() && pid != mn.PeerID() {
			mn.AddPeerHint(pid, punched...)
		}
	}

	if req.Refresh == nil || *req.Refresh {
		s.invalidateMeshAddrCaches()
	}

	resp := map[string]any{
		"ok":          true,
		"punched":     punched,
		"skipped":     skipped,
		"listenAddrs": s.collectLocalAdvertisableMeshAddrs(),
	}
	if direct := s.cachedDirectMeshLink(); direct != "" {
		resp["directMeshLink"] = direct
	}
	if entries := s.cachedMeshEntryLinks(); len(entries) > 0 {
		resp["meshEntryLinks"] = entries
	}
	writeJSON(w, http.StatusOK, resp)
}
