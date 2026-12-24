package channel

import (
	"net"
	"net/http"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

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
	return mesh.IsPunchableWANAddr(raw)
}

func (s *HTTPServer) handleMeshPunch(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub is not initialized", "code": "hub_unavailable"})
		return
	}
	h := mesh.NewMeshPunchHandler(mesh.MeshPunchHandlerOptions{
		Node: s.hub.MeshNode,
		Authorize: func(req *http.Request) bool {
			p := authPrincipalFromRequest(req)
			return p.Kind == principalAdmin || (p.Kind == principalDevice && !p.isRestrictedDeviceToken())
		},
		OnRefresh:          s.invalidateMeshAddrCaches,
		CollectListenAddrs: s.collectLocalAdvertisableMeshAddrs,
		DirectMeshLink:     s.cachedDirectMeshLink,
		MeshEntryLinks:     s.cachedMeshEntryLinks,
		WriteJSON:          writeJSON,
	})
	h(w, r)
}
