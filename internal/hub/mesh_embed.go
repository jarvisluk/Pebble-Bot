package hub

import (
	"bot-hub/internal/execplane"
	"bot-hub/internal/memory"
	"bot-hub/internal/mesh"
	"bot-hub/internal/protocol"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

const meshEmbedRPCTimeout = 30 * time.Second

type hubMeshEmbedRouter struct {
	hub *Hub
}

var _ memory.MeshEmbedRouter = (*hubMeshEmbedRouter)(nil)

func newHubMeshEmbedRouter(h *Hub) *hubMeshEmbedRouter {
	return &hubMeshEmbedRouter{hub: h}
}

func (r *hubMeshEmbedRouter) Ready(model string) bool {
	if r == nil || r.hub == nil {
		return false
	}
	return len(r.hub.MeshEmbedCandidates(context.Background(), model)) > 0
}

func (r *hubMeshEmbedRouter) Embed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	if r == nil || r.hub == nil {
		return nil, memory.ErrLocalEmbedNotReady
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	candidates := r.hub.MeshEmbedCandidates(ctx, model)
	if len(candidates) == 0 {
		return nil, memory.ErrLocalEmbedNotReady
	}
	var lastErr error
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		vecs, err := r.hub.callEmbeddingPeer(ctx, cand, model, inputs)
		if err == nil {
			return vecs, nil
		}
		lastErr = fmt.Errorf("embed peer %s: %w", cand.PeerID, err)
		log.Printf("[mesh-embed] peer=%s model=%s failed, failing over: %v", cand.PeerID, model, err)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, memory.ErrLocalEmbedNotReady
}

func (h *Hub) MeshEmbedCandidates(ctx context.Context, model string) []execplane.PeerCapability {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	peers := h.buildExecPlanePeers(ctx, "")
	return h.ExecPlane().Router().SelectEmbeddingPeers(peers, model)
}

func (h *Hub) callEmbeddingPeer(ctx context.Context, cand execplane.PeerCapability, model string, inputs []string) ([][]float32, error) {
	if cand.IsLocal {
		return h.serveLocalMeshEmbed(ctx, model, inputs)
	}
	attemptCtx, cancel := context.WithTimeout(ctx, meshEmbedRPCTimeout)
	defer cancel()

	if mn := h.MeshNode(); mn != nil {
		if pid, ok := h.ResolveDeviceMeshPeer(cand.PeerID); ok && !pid.IsZero() && !h.isMeshPeerRevoked(pid) {
			vecs, err := execplane.CallMeshEmbed(attemptCtx, mn, pid, model, inputs)
			if err == nil {
				return vecs, nil
			}
			if h.nodes == nil {
				return nil, err
			}
			if info, ok := h.nodes.Get(cand.PeerID); !ok || !info.Connected {
				return nil, err
			}
		}
	}
	if h.nodes == nil {
		return nil, errors.New("remote node registry unavailable")
	}
	return h.nodes.CallEmbed(attemptCtx, cand.PeerID, model, inputs, meshEmbedRPCTimeout)
}

func (h *Hub) authorizeMeshEmbedding(peer mesh.PeerID, _ execplane.MeshEmbedRequest) error {
	if h == nil {
		return ErrMeshPolicyDenied
	}
	if h.isMeshPeerRevoked(peer) {
		return fmt.Errorf("%w: mesh peer %s is revoked", ErrMeshPolicyDenied, peer.ShortString())
	}
	tier, _, _ := h.localMeshNodePermissions()
	if tier == protocol.PeerPriorityClientOnly {
		return fmt.Errorf("%w: local device is client_only and does not serve mesh embeddings", ErrMeshPolicyDenied)
	}
	return nil
}

func (h *Hub) serveLocalMeshEmbed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	if h == nil || h.memory == nil {
		return nil, memory.ErrLocalEmbedNotReady
	}
	return h.memory.ServeLocalEmbed(ctx, model, inputs)
}

func (h *Hub) maybeKickMeshBackgroundEmbed() {
	if h == nil || h.memory == nil || h.isClosed() {
		return
	}
	h.lanesMu.RLock()
	enabled := h.cfg != nil && h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil && h.cfg.Memory.Embedding.Enabled
	model := ""
	if enabled {
		model = strings.TrimSpace(h.cfg.Memory.Embedding.LocalModel)
	}
	h.lanesMu.RUnlock()
	if !enabled {
		return
	}
	if len(h.MeshEmbedCandidates(context.Background(), model)) > 0 {
		h.memory.TriggerEmbedBackfill()
	}
}
