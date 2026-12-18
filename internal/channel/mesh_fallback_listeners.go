package channel

import (
	"context"
	"net/http"

	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
)

// MeshFallbackPaths lists the production HTTP-based T3/T4 fallback endpoints.
var MeshFallbackPaths = []string{
	mesh.DefaultWSSMeshPath,
	mesh.DefaultH2StreamPath,
	mesh.DefaultPollPath,
}

// MountMeshFallbackListeners mounts T3 WSS (/v1/mesh/ws), T4a H2Stream
// (/v1/mesh/h2stream), and T4b Poll (/v1/mesh/poll) handlers on mux when h has an
// active MeshNode identity. Returns a cleanup func closing the handlers.
func MountMeshFallbackListeners(mux *http.ServeMux, h *hub.Hub) func() {
	if mux == nil || h == nil {
		return func() {}
	}
	mn := h.MeshNode()
	if mn == nil || mn.Identity() == nil {
		return func() {}
	}
	id := mn.Identity()
	onSess := func(ds *mesh.DriverMuxSession) {
		if ds != nil {
			_ = ds.Close()
		}
	}
	wssH, err := mesh.NewWSSDriverHandler(mesh.WSSDriverConfig{Identity: id}, onSess)
	if err != nil {
		return func() {}
	}
	l7Cfg := mesh.L7DriverConfig{Identity: id}
	h2H, err := mesh.NewH2StreamHandler(l7Cfg, onSess)
	if err != nil {
		_ = wssH.Close()
		return func() {}
	}
	pollH, err := mesh.NewPollHandler(l7Cfg, onSess)
	if err != nil {
		_ = wssH.Close()
		_ = h2H.Close()
		return func() {}
	}
	mux.Handle(mesh.DefaultWSSMeshPath, wssH)
	mux.Handle(mesh.DefaultH2StreamPath, h2H)
	mux.Handle(mesh.DefaultPollPath, pollH)
	return func() {
		_ = wssH.Close()
		_ = h2H.Close()
		_ = pollH.Close()
	}
}

// ListenMeshTCPTLS starts an optional T2 TCP/TLS 1.3 mTLS + Yamux listener.
func ListenMeshTCPTLS(ctx context.Context, addr string, h *hub.Hub) (mesh.TransportListener, error) {
	if h == nil || h.MeshNode() == nil || h.MeshNode().Identity() == nil {
		return nil, context.Canceled
	}
	drv := &mesh.TCPTLSDriver{}
	return drv.Listen(ctx, addr, mesh.SessionAuthConfig{
		Identity: h.MeshNode().Identity(),
	})
}
