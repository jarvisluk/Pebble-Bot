package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/memory"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

const meshEmbedRPCTimeout = 45 * time.Second

type hubMeshEmbedRouter struct {
	hub *Hub
}

var _ memory.MeshEmbedRouter = (*hubMeshEmbedRouter)(nil)

func newHubMeshEmbedRouter(h *Hub) *hubMeshEmbedRouter { return &hubMeshEmbedRouter{hub: h} }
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
	zzIf(ctx == nil, func() { ctx = context.Background() })
	candidates := r.hub.MeshEmbedCandidates(ctx, model)
	if len(candidates) == 0 {
		return nil, memory.ErrLocalEmbedNotReady
	}
	var lastErr error
	for i, cand := range candidates {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		vecs, err := r.hub.callEmbeddingPeer(ctx, cand, model, inputs)
		if err == nil {
			return vecs, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		lastErr = fmt.Errorf("embed peer %s: %w", cand.PeerID, err)
		if errors.Is(err, memory.ErrLocalEmbedColdStartBudget) {
			continue
		}
		if i+1 < len(candidates) {
			log.Printf("[mesh-embed] peer=%s model=%s failed, failing over: %v", cand.PeerID, model, err)
		} else {
			log.Printf("[mesh-embed] peer=%s model=%s failed: %v", cand.PeerID, model, err)
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, memory.ErrLocalEmbedNotReady
}
func (h *Hub) SetMeshVectorCache(cache memory.MeshVectorCache) {
	if h == nil || h.memory == nil {
		return
	}
	h.memory.SetMeshVectorCache(cache)
}

func (h *Hub) resolveHostDisplayName(hostID string) string {
	want := strings.TrimSpace(hostID)
	if want == "" {
		return ""
	}
	if strings.EqualFold(want, "local") || strings.EqualFold(want, strings.TrimSpace(h.HostID())) {
		snap := h.NodeSettings()
		return cmp.Or(strings.TrimSpace(snap.Name), strings.TrimSpace(h.HostID()), want)
	}
	peers := h.buildExecPlanePeers(context.Background(), "")
	for _, p := range peers {
		if strings.EqualFold(strings.TrimSpace(p.PeerID), want) {
			return p.DisplayName()
		}
	}
	return want
}

func (h *Hub) embeddingRoutePrefs() (preferredHost, ownerHost string) {
	if h == nil {
		return "", ""
	}
	h.lanesMu.RLock()
	defer h.lanesMu.RUnlock()
	if h.cfg != nil && h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil {
		preferredHost = strings.TrimSpace(h.cfg.Memory.Embedding.PreferredHost)
		if strings.EqualFold(strings.TrimSpace(h.cfg.Memory.Embedding.Provider), config.MemoryEmbedProviderCustom) {
			ownerHost = strings.TrimSpace(h.cfg.Memory.Embedding.OwnerHostID)
		}
	}
	return preferredHost, ownerHost
}

func (h *Hub) MeshEmbedCandidates(ctx context.Context, model string) []execplane.PeerCapability {
	if h == nil {
		return nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	peers := h.buildExecPlanePeers(ctx, "")
	pref, owner := h.embeddingRoutePrefs()
	if owner != "" && strings.EqualFold(owner, strings.TrimSpace(h.HostID())) {
		owner = "local"
	}
	if pref != "" && strings.EqualFold(pref, strings.TrimSpace(h.HostID())) {
		pref = "local"
	}
	return h.ExecPlane().Router().SelectEmbeddingPeersWithPref(peers, model, pref, owner)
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
	if !h.isMeshPeerTrusted(peer) {
		return fmt.Errorf("%w: mesh peer %s is not paired or trusted", ErrMeshPolicyDenied, peer.ShortString())
	}
	if tier, _, _ := h.localMeshNodePermissions(); tier == protocol.PeerPriorityClientOnly {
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
func (h *Hub) RecommendedPrimaryModelHost(ctx context.Context) (execplane.PeerCapability, bool) {
	if h == nil {
		return execplane.PeerCapability{}, false
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	peers := h.buildExecPlanePeers(ctx, "")
	return h.ExecPlane().Router().RecommendPrimaryModelHost(peers)
}
func (h *Hub) enrichSemanticMeshStatus(ctx context.Context, sem *memory.SemanticStatus) {
	if h == nil || sem == nil {
		return
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	peers, router := h.buildExecPlanePeers(ctx, ""), h.ExecPlane().Router()
	recHost, hasRec := router.RecommendPrimaryModelHost(peers)
	if hasRec {
		recID := recHost.PeerID
		if recHost.IsLocal {
			recID = cmp.Or(strings.TrimSpace(h.HostID()), "local")
		}
		sem.RecommendedHostID = recID
		sem.RecommendedHostName = recHost.DisplayName()
	}
	if ownerID := strings.TrimSpace(sem.OwnerHostID); ownerID != "" {
		sem.OwnerHostName = h.resolveHostDisplayName(ownerID)
	}
	if allCands := router.SelectEmbeddingPeers(peers, ""); len(allCands) > 0 {
		out := make([]memory.MeshEmbedPeerInfo, 0, len(allCands))
		for _, c := range allCands {
			isRec := hasRec && strings.EqualFold(c.PeerID, recHost.PeerID)
			out = append(out, memory.MeshEmbedPeerInfo{
				PeerID:         c.PeerID,
				Name:           c.DisplayName(),
				IsLocal:        c.IsLocal,
				Warm:           c.EmbeddingWarm,
				Models:         append([]string(nil), c.EmbeddingModels...),
				OnBattery:      c.OnBattery,
				HasDiscreteGPU: c.HasDiscreteGPU,
				GPUName:        c.GPUName,
				MemoryGB:       c.MemoryGB,
				ComputeScore:   c.ComputeScore,
				Recommended:    isRec,
			})
		}
		sem.MeshPeers = out
	}
	pref, owner := h.embeddingRoutePrefs()
	if owner != "" && strings.EqualFold(owner, strings.TrimSpace(h.HostID())) {
		owner = "local"
	}
	if pref != "" && strings.EqualFold(pref, strings.TrimSpace(h.HostID())) {
		pref = "local"
	}
	if sem.Enabled {
		if strings.EqualFold(strings.TrimSpace(sem.Provider), memory.EmbedProviderLocal) {
			modelID := cmp.Or(strings.TrimSpace(sem.Model), memory.DefaultLocalEmbedModelID)
			if matched := router.SelectEmbeddingPeersWithPref(peers, modelID, pref, ""); len(matched) > 0 {
				best := matched[0]
				sem.RoutePeerID = best.PeerID
				sem.RoutePeerName = best.DisplayName()
				sem.RouteIsLocal = best.IsLocal
			}
		} else if owner != "" {
			if matched := router.SelectEmbeddingPeersWithPref(peers, sem.Model, "", owner); len(matched) > 0 {
				best := matched[0]
				sem.RoutePeerID = best.PeerID
				sem.RoutePeerName = best.DisplayName()
				sem.RouteIsLocal = best.IsLocal
			}
		}
	}
}
func (h *Hub) maybeKickMeshBackgroundEmbed() {
	if h == nil || h.memory == nil || h.isClosed() {
		return
	}
	h.lanesMu.RLock()
	enabled, model := h.cfg != nil && h.cfg.Memory != nil && h.cfg.Memory.Embedding != nil && h.cfg.Memory.Embedding.Enabled, ""
	zzIf(enabled, func() { model = strings.TrimSpace(h.cfg.Memory.Embedding.LocalModel) })
	h.lanesMu.RUnlock()
	if !enabled {
		return
	}
	zzIf(len(h.MeshEmbedCandidates(context.Background(), model)) > 0, func() { h.memory.TriggerEmbedBackfill() })
}
