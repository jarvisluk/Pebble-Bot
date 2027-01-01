package channel

import (
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const headerPeerForwarded = "X-Pebble-Forwarded"
const defaultHarnessesCacheTTL = 5 * time.Second

type harnessesCacheKey struct {
	forwarded bool
}

type harnessesCacheEntry struct {
	body     []byte
	cachedAt time.Time
}

type harnessesCacheState struct {
	mu      sync.Mutex
	entries map[harnessesCacheKey]harnessesCacheEntry
	sf      singleflightGroup[harnessesCacheKey, []byte]
}

func (s *HTTPServer) getCachedHarnessesBody(key harnessesCacheKey, ttl time.Duration, now time.Time) ([]byte, bool) {
	if ttl <= 0 {
		return nil, false
	}
	s.harnessesCache.mu.Lock()
	defer s.harnessesCache.mu.Unlock()
	ent, ok := s.harnessesCache.entries[key]
	if !ok || ent.cachedAt.IsZero() || now.Sub(ent.cachedAt) >= ttl {
		return nil, false
	}
	return ent.body, true
}

func (s *HTTPServer) storeCachedHarnessesBody(key harnessesCacheKey, ttl time.Duration, body []byte) {
	if ttl <= 0 || len(body) == 0 {
		return
	}
	now := time.Now()
	s.harnessesCache.mu.Lock()
	if s.harnessesCache.entries == nil {
		s.harnessesCache.entries = make(map[harnessesCacheKey]harnessesCacheEntry, 4)
	}
	s.harnessesCache.entries[key] = harnessesCacheEntry{body: body, cachedAt: now}
	s.harnessesCache.mu.Unlock()
}

type PeerHarnessInstallResult struct {
	PeerID   string   `json:"peerId"`
	PeerName string   `json:"peerName"`
	IsSelf   bool     `json:"isSelf,omitempty"`
	Online   bool     `json:"online"`
	State    string   `json:"state"`
	Error    string   `json:"error,omitempty"`
	Logs     []string `json:"logs,omitempty"`
}
type BatchHarnessInstallStatus struct {
	Target  string                     `json:"target"`
	Results []PeerHarnessInstallResult `json:"results"`
}
type peerHarnessesResponse struct {
	PeerID    string            `json:"peerId"`
	Harnesses []hub.HarnessInfo `json:"harnesses"`
}

func isPeerForwardedRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	v := strings.TrimSpace(r.Header.Get(headerPeerForwarded))
	return v != "" && v != "0" && !strings.EqualFold(v, "false")
}
func normalizePeerTargetID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "host:"):
		return strings.TrimSpace(trimmed[len("host:"):])
	case strings.HasPrefix(lower, "peer:"):
		return strings.TrimSpace(trimmed[len("peer:"):])
	default:
		return trimmed
	}
}
func (s *HTTPServer) isSelfPeerTarget(raw string) bool {
	trimmed := normalizePeerTargetID(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "local") {
		return true
	}
	selfID := strings.TrimSpace(s.selfHostID())
	if selfID != "" && strings.EqualFold(trimmed, selfID) {
		return true
	}
	if s.hub != nil {
		if nodeID := strings.TrimSpace(s.hub.NodeSettings().ID); nodeID != "" && strings.EqualFold(trimmed, nodeID) {
			return true
		}
		if mn := s.hub.MeshNode(); mn != nil {
			if parsed, err := mesh.ParsePeerID(trimmed); err == nil && parsed == mn.PeerID() {
				return true
			}
		}
	}
	return false
}
func (s *HTTPServer) resolvePeerDisplayName(peerID string) string {
	cleanID := normalizePeerTargetID(peerID)
	if s.isSelfPeerTarget(cleanID) {
		return cmp.Or(s.localDeviceDisplayName(), strings.TrimSpace(s.selfHostID()))
	}
	for _, peer := range s.configuredPeerHosts() {
		if strings.EqualFold(strings.TrimSpace(peer.ID), cleanID) {
			return cmp.Or(strings.TrimSpace(peer.Label), strings.TrimSpace(peer.ID))
		}
	}
	if s.nodes() != nil {
		if info, ok := s.nodes().Get(cleanID); ok {
			if name := strings.TrimSpace(info.Name); name != "" {
				return name
			}
		}
	}
	if s.hub != nil {
		for _, c := range s.hub.PeerCapabilities(context.Background()) {
			if strings.EqualFold(strings.TrimSpace(c.PeerID), cleanID) {
				if dn := strings.TrimSpace(c.DisplayName()); dn != "" {
					return dn
				}
			}
		}
	}
	return cleanID
}
func (s *HTTPServer) callPeerJSON(ctx context.Context, hostID, method, endpointPath string, body, out any) error {
	return s.callPeerJSONWithTimeout(ctx, hostID, method, endpointPath, 10*time.Second, body, out)
}
func (s *HTTPServer) callPeerJSONWithTimeout(ctx context.Context, hostID, method, endpointPath string, timeout time.Duration, body, out any) error {
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return &peerHTTPError{Status: http.StatusBadRequest, Code: "peer_install_unsupported", Msg: fmt.Sprintf("remote harness management is not supported on device %q", hostID)}
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, timeout)
	if err != nil {
		return err
	}
	defer cleanup()
	var reader io.Reader
	if body != nil {
		b, merr := json.Marshal(body)
		if merr != nil {
			return merr
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+endpointPath, reader)
	if err != nil {
		return err
	}
	req.Header.Set(headerPeerForwarded, "1")
	zzIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
	zzIf(tok != "", func() { req.Header.Set("Authorization", "Bearer "+tok) })
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if rerr != nil {
		return rerr
	}
	if resp.StatusCode >= 400 {
		var errPayload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &errPayload)
		return &peerHTTPError{Status: resp.StatusCode, Code: strings.TrimSpace(errPayload.Code), Msg: strings.TrimSpace(errPayload.Error)}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
func writePeerProxyError(w http.ResponseWriter, err error) {
	var pe *peerHTTPError
	if errors.As(err, &pe) {
		writePeerHTTPError(w, pe)
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "peer_unreachable"})
}
func (s *HTTPServer) resolveRemotePeerID(w http.ResponseWriter, r *http.Request) (string, bool, bool) {
	rawPeerID := strings.TrimSpace(r.URL.Query().Get("peerId"))
	if s.isSelfPeerTarget(rawPeerID) {
		return "", false, true
	}
	if isPeerForwardedRequest(r) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peer forwarding loop prevented", "code": "peer_forward_loop"})
		return "", true, false
	}
	cleanPeerID := normalizePeerTargetID(rawPeerID)
	peer, ok := s.findPeerHost(cleanPeerID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "remote harness management is not supported on this device", "code": "peer_install_unsupported"})
		return "", true, false
	}
	return cmp.Or(strings.TrimSpace(peer.ID), cleanPeerID), true, true
}
func (s *HTTPServer) enrichHarnessesWithMesh(ctx context.Context, harnesses []hub.HarnessInfo) []hub.HarnessInfo {
	if len(harnesses) == 0 {
		return harnesses
	}
	peers, capsByPeerID := s.currentMeshPeersSnapshotWithCaps(ctx)
	return s.enrichHarnessesWithMeshSnapshot(harnesses, peers, capsByPeerID)
}
func (s *HTTPServer) enrichHarnessesWithMeshSnapshot(harnesses []hub.HarnessInfo, peers []meshPeerView, capsByPeerID map[string]execplane.PeerCapability) []hub.HarnessInfo {
	if len(harnesses) == 0 {
		return harnesses
	}
	// Clone the slice so callers sharing a cached harness list cannot observe in-place mutations.
	out := make([]hub.HarnessInfo, len(harnesses))
	copy(out, harnesses)
	idxByKind := make(map[string]int, len(out))
	for i := range out {
		idxByKind[strings.ToLower(strings.TrimSpace(out[i].ID))], out[i].MeshReadyPeers, out[i].MeshInstalledPeers = i, nil, nil
	}
	hasPeerRef := func(list []hub.HarnessPeerRef, key string) bool {
		for _, existing := range list {
			if strings.EqualFold(strings.TrimSpace(existing.ID), key) {
				return true
			}
		}
		return false
	}
	addInstalled := func(idx int, ref hub.HarnessPeerRef) {
		k := strings.ToLower(strings.TrimSpace(ref.ID))
		if k == "" || hasPeerRef(out[idx].MeshInstalledPeers, k) {
			return
		}
		out[idx].MeshInstalledPeers = append(out[idx].MeshInstalledPeers, ref)
	}
	addReady := func(idx int, ref hub.HarnessPeerRef) {
		addInstalled(idx, ref)
		k := strings.ToLower(strings.TrimSpace(ref.ID))
		if k == "" || hasPeerRef(out[idx].MeshReadyPeers, k) {
			return
		}
		out[idx].MeshReadyPeers = append(out[idx].MeshReadyPeers, ref)
	}
	for _, p := range peers {
		if strings.EqualFold(p.ScheduleMode, protocol.PeerPriorityClientOnly) {
			continue
		}
		ref := hub.HarnessPeerRef{ID: p.ID, Name: p.Name, IsSelf: p.IsSelf, Online: p.Online}
		if p.IsSelf {
			for i := range out {
				if !out[i].Installed {
					continue
				}
				if strings.EqualFold(out[i].AuthStatus, "ready") || !out[i].RequiresLogin {
					addReady(i, ref)
				} else {
					addInstalled(i, ref)
				}
			}
			continue
		}
		peerKey := strings.ToLower(strings.TrimSpace(p.ID))
		if capInfo, ok := capsByPeerID[peerKey]; ok && len(capInfo.Harnesses) > 0 {
			for _, hc := range capInfo.Harnesses {
				idx, exists := idxByKind[strings.ToLower(strings.TrimSpace(hc.Kind))]
				if !exists || !hc.Installed {
					continue
				}
				if strings.EqualFold(hc.AuthStatus, "ready") {
					addReady(idx, ref)
				} else {
					addInstalled(idx, ref)
				}
			}
			continue
		}
		for _, hk := range p.Harnesses {
			idx, exists := idxByKind[strings.ToLower(strings.TrimSpace(hk))]
			if !exists {
				continue
			}
			addReady(idx, ref)
		}
	}
	return out
}
func (s *HTTPServer) handleHarnesses(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	fresh := r.URL.Query().Get("fresh") == "1"
	peerID, isRemote, ok := s.resolveRemotePeerID(w, r)
	if !ok {
		return
	}
	if isRemote {
		ep := "/api/harnesses"
		zzIf(fresh, func() { ep += "?fresh=1" })
		var resp peerHarnessesResponse
		if err := s.callPeerJSON(ctx, peerID, http.MethodGet, ep, nil, &resp); err != nil {
			writePeerProxyError(w, err)
			return
		}
		resp.PeerID = cmp.Or(resp.PeerID, peerID)
		writeJSON(w, http.StatusOK, resp)
		return
	}
	forwarded := isPeerForwardedRequest(r)
	key := harnessesCacheKey{forwarded: forwarded}
	ttl := s.harnessesCacheTTL
	if !fresh && ttl > 0 {
		if body, hit := s.getCachedHarnessesBody(key, ttl, time.Now()); hit {
			writeHealthJSONBytes(w, body)
			return
		}
	}
	compute := func(c context.Context) ([]byte, error) {
		var (
			resp peerHarnessesResponse
			err  error
		)
		if s.harnessesComputeFn != nil {
			resp, err = s.harnessesComputeFn(c, forwarded)
		} else {
			harnesses := s.hub.Harnesses(c)
			zzIf(!forwarded, func() { harnesses = s.enrichHarnessesWithMesh(c, harnesses) })
			resp = peerHarnessesResponse{PeerID: s.selfHostID(), Harnesses: harnesses}
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(resp)
	}
	var (
		body []byte
		err  error
	)
	if fresh || ttl <= 0 {
		zzIf(fresh, func() { harness.InvalidateAuthCache() })
		body, err = compute(ctx)
		if err == nil && ttl > 0 {
			s.storeCachedHarnessesBody(key, ttl, body)
		}
	} else {
		body, err, _ = s.harnessesCache.sf.Do(ctx, key, func() ([]byte, error) {
			sfCtx, sfCancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer sfCancel()
			res, cerr := compute(sfCtx)
			if cerr == nil {
				s.storeCachedHarnessesBody(key, ttl, res)
			}
			return res, cerr
		})
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeHealthJSONBytes(w, body)
}
func (s *HTTPServer) peerHasHarnessInstalled(ctx context.Context, peerID, kind string) (installed bool, known bool) {
	pctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var resp peerHarnessesResponse
	if err := s.callPeerJSON(pctx, peerID, http.MethodGet, "/api/harnesses", nil, &resp); err != nil {
		return false, false
	}
	for _, h := range resp.Harnesses {
		if strings.EqualFold(strings.TrimSpace(h.ID), kind) {
			return h.Installed, true
		}
	}
	return false, true
}
func (s *HTTPServer) handleHarnessInstallAllStart(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	if isPeerForwardedRequest(r) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peer forwarding loop prevented", "code": "peer_forward_loop"})
		return
	}
	if meta := harness.HarnessInstallMeta(kind); !meta.CanAutoInstall {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("auto-install is not supported for %q", kind), "code": "harness_auto_install_unsupported"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	peers := s.currentMeshPeersSnapshot(ctx)
	var execPeers []meshPeerView
	for _, p := range peers {
		if strings.EqualFold(p.ScheduleMode, protocol.PeerPriorityClientOnly) {
			continue
		}
		execPeers = append(execPeers, p)
	}
	results := make([]PeerHarnessInstallResult, len(execPeers))
	var wg sync.WaitGroup
	for i, p := range execPeers {
		wg.Add(1)
		go func(idx int, peer meshPeerView) {
			defer wg.Done()
			res := PeerHarnessInstallResult{PeerID: peer.ID, PeerName: peer.Name, IsSelf: peer.IsSelf, Online: peer.Online}
			if peer.IsSelf {
				if okInstalled, _ := harness.DetectHarnessCached(kind); okInstalled {
					res.State = "already_installed"
					results[idx] = res
					return
				}
				if task, err := harness.StartInstall(kind); err != nil {
					res.State, res.Error = "error", err.Error()
				} else {
					res.State, res.Error, res.Logs = task.State, task.Error, task.Logs
				}
				results[idx] = res
				return
			}
			if !peer.Online {
				res.State = "offline"
				results[idx] = res
				return
			}
			if _, ok := s.findPeerHost(peer.ID); !ok {
				res.State = "unsupported"
				results[idx] = res
				return
			}
			if installed, known := s.peerHasHarnessInstalled(ctx, peer.ID, kind); known && installed {
				res.State = "already_installed"
				results[idx] = res
				return
			}
			var task harness.SetupTask
			ep := "/api/harnesses/" + url.PathEscape(kind) + "/install"
			if err := s.callPeerJSON(ctx, peer.ID, http.MethodPost, ep, map[string]any{}, &task); err != nil {
				res.State, res.Error = "error", err.Error()
			} else {
				res.State, res.Error, res.Logs = task.State, task.Error, task.Logs
			}
			results[idx] = res
		}(i, p)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, BatchHarnessInstallStatus{Target: kind, Results: results})
}
func (s *HTTPServer) handleHarnessInstallAllStatus(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.PathValue("id"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness id"})
		return
	}
	if isPeerForwardedRequest(r) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "peer forwarding loop prevented", "code": "peer_forward_loop"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	peers := s.currentMeshPeersSnapshot(ctx)
	var execPeers []meshPeerView
	for _, p := range peers {
		if strings.EqualFold(p.ScheduleMode, protocol.PeerPriorityClientOnly) {
			continue
		}
		execPeers = append(execPeers, p)
	}
	results := make([]PeerHarnessInstallResult, len(execPeers))
	var wg sync.WaitGroup
	for i, p := range execPeers {
		wg.Add(1)
		go func(idx int, peer meshPeerView) {
			defer wg.Done()
			res := PeerHarnessInstallResult{PeerID: peer.ID, PeerName: peer.Name, IsSelf: peer.IsSelf, Online: peer.Online}
			if peer.IsSelf {
				task := harness.GetInstallStatus(kind)
				if task.State == "idle" {
					if okInstalled, _ := harness.DetectHarnessCached(kind); okInstalled {
						res.State = "already_installed"
						results[idx] = res
						return
					}
				}
				res.State, res.Error, res.Logs = task.State, task.Error, task.Logs
				results[idx] = res
				return
			}
			if !peer.Online {
				res.State = "offline"
				results[idx] = res
				return
			}
			if _, ok := s.findPeerHost(peer.ID); !ok {
				res.State = "unsupported"
				results[idx] = res
				return
			}
			var task harness.SetupTask
			ep := "/api/harnesses/" + url.PathEscape(kind) + "/install"
			if err := s.callPeerJSON(ctx, peer.ID, http.MethodGet, ep, nil, &task); err != nil {
				res.State, res.Error = "error", err.Error()
			} else {
				if task.State == "idle" {
					if installed, known := s.peerHasHarnessInstalled(ctx, peer.ID, kind); known && installed {
						res.State = "already_installed"
						results[idx] = res
						return
					}
				}
				res.State, res.Error, res.Logs = task.State, task.Error, task.Logs
			}
			results[idx] = res
		}(i, p)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, BatchHarnessInstallStatus{Target: kind, Results: results})
}
func (s *HTTPServer) fetchPeerModels(ctx context.Context, peerID, kind string) ([]string, map[string]string, error) {
	ep := "/api/models?harness=" + url.QueryEscape(kind)
	var resp struct {
		Models     []string          `json:"models"`
		ModelNames map[string]string `json:"modelNames,omitempty"`
	}
	if err := s.callPeerJSON(ctx, peerID, http.MethodGet, ep, nil, &resp); err != nil {
		return nil, nil, err
	}
	zzIf(resp.Models == nil, func() { resp.Models = []string{} })
	return resp.Models, resp.ModelNames, nil
}
const eligiblePeerModelsWaveTimeout = 2500 * time.Millisecond

type peerModelsRaceResult struct {
	models []string
	names  map[string]string
	ok     bool
}

func (s *HTTPServer) racePeerModels(ctx context.Context, candidates []string, kind string, waveTimeout time.Duration) ([]string, map[string]string, bool) {
	if len(candidates) == 0 || ctx.Err() != nil {
		return nil, nil, false
	}
	if len(candidates) == 1 {
		pctx, cancel := context.WithTimeout(ctx, waveTimeout)
		models, names, err := s.fetchPeerModels(pctx, candidates[0], kind)
		cancel()
		if err == nil && len(models) > 0 {
			return models, names, true
		}
		return nil, nil, false
	}
	raceCtx, raceCancel := context.WithTimeout(ctx, waveTimeout)
	defer raceCancel()
	resCh := make(chan peerModelsRaceResult, len(candidates))
	for _, pid := range candidates {
		go func(peerID string) {
			models, names, err := s.fetchPeerModels(raceCtx, peerID, kind)
			resCh <- peerModelsRaceResult{
				models: models,
				names:  names,
				ok:     err == nil && len(models) > 0,
			}
		}(pid)
	}
	for i := 0; i < len(candidates); i++ {
		select {
		case res := <-resCh:
			if res.ok {
				return res.models, res.names, true
			}
		case <-raceCtx.Done():
			return nil, nil, false
		}
	}
	return nil, nil, false
}

func (s *HTTPServer) fetchModelsFromEligiblePeer(ctx context.Context, kind string) ([]string, map[string]string, bool) {
	peers, capsByPeerID := s.currentMeshPeersSnapshotWithCaps(ctx)
	var readyCandidates, installedCandidates []string
	for _, p := range peers {
		if p.IsSelf || !p.Online || strings.EqualFold(p.ScheduleMode, protocol.PeerPriorityClientOnly) {
			continue
		}
		if _, ok := s.findPeerHost(p.ID); !ok {
			continue
		}
		if capInfo, ok := capsByPeerID[strings.ToLower(strings.TrimSpace(p.ID))]; ok && len(capInfo.Harnesses) > 0 {
			if hc, found := capInfo.FindHarness(kind); found && hc.Installed {
				if strings.EqualFold(hc.AuthStatus, "ready") {
					readyCandidates = append(readyCandidates, p.ID)
				} else {
					installedCandidates = append(installedCandidates, p.ID)
				}
				continue
			}
		}
		for _, hk := range p.Harnesses {
			if strings.EqualFold(strings.TrimSpace(hk), kind) {
				readyCandidates = append(readyCandidates, p.ID)
				break
			}
		}
	}
	if models, names, ok := s.racePeerModels(ctx, readyCandidates, kind, eligiblePeerModelsWaveTimeout); ok {
		return models, names, true
	}
	if models, names, ok := s.racePeerModels(ctx, installedCandidates, kind, eligiblePeerModelsWaveTimeout); ok {
		return models, names, true
	}
	return nil, nil, false
}
