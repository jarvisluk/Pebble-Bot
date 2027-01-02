package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	backgroundPeerTriggerTimeout = 8 * time.Second
	backgroundPeerPolishTimeout  = 20 * time.Second
	backgroundPeerTestTimeout    = 35 * time.Second
)

func (s *HTTPServer) shouldForwardBackgroundHarness(ctx context.Context, r *http.Request, target hub.ResolvedBackgroundTargetInfo) (shouldForward bool, localRunnable bool) {
	if s == nil || s.hub == nil || isPeerForwardedRequest(r) {
		return false, true
	}
	if !target.Configured || target.Provider != config.BackgroundModelProviderHarness {
		return false, true
	}
	kind := strings.TrimSpace(target.Harness)
	if kind == "" {
		return false, true
	}
	installed, ready := s.hub.LocalBackgroundHarnessReady(ctx, kind)
	localRunnable = installed && ready
	if !localRunnable || s.hub.IsLocalPeerClientOnly() {
		return true, localRunnable
	}
	return false, true
}

func promotePreferredPeers(candidates []string, preferred []string) []string {
	if len(candidates) <= 1 || len(preferred) == 0 {
		return candidates
	}
	out := make([]string, 0, len(candidates))
	used := make(map[string]bool, len(candidates))
	for _, pref := range preferred {
		clean := normalizePeerTargetID(pref)
		if clean == "" {
			continue
		}
		for _, c := range candidates {
			key := strings.ToLower(strings.TrimSpace(c))
			if used[key] {
				continue
			}
			if strings.EqualFold(c, clean) {
				out = append(out, c)
				used[key] = true
			}
		}
	}
	for _, c := range candidates {
		key := strings.ToLower(strings.TrimSpace(c))
		if !used[key] {
			out = append(out, c)
			used[key] = true
		}
	}
	return out
}

// eligibleBackgroundHarnessPeers returns ordered online Mesh peers capable of
// executing harness kind, prioritizing preferredHostIDs (such as the bot's
// latest message OriginHost or sticky execution host) within each readiness
// tier, and reports whether any remote Mesh peers exist in this cluster.
func (s *HTTPServer) eligibleBackgroundHarnessPeers(ctx context.Context, kind string, preferredHostIDs ...string) ([]string, bool) {
	if s == nil || strings.TrimSpace(kind) == "" {
		return nil, false
	}
	peers, capsByPeerID := s.currentMeshPeersSnapshotWithCaps(ctx)
	var (
		readyCandidates     []string
		installedCandidates []string
		hasRemoteMeshPeers  bool
		seen                = make(map[string]bool, len(peers))
	)
	for _, p := range peers {
		if p.IsSelf {
			continue
		}
		hasRemoteMeshPeers = true
		if !p.Online || strings.EqualFold(p.ScheduleMode, protocol.PeerPriorityClientOnly) {
			continue
		}
		if _, ok := s.findPeerHost(p.ID); !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(p.ID))
		if key == "" || seen[key] {
			continue
		}
		if capInfo, ok := capsByPeerID[key]; ok && len(capInfo.Harnesses) > 0 {
			if hc, found := capInfo.FindHarness(kind); found && hc.Installed {
				if strings.EqualFold(hc.AuthStatus, "ready") {
					readyCandidates = append(readyCandidates, p.ID)
					seen[key] = true
				} else if !strings.EqualFold(hc.AuthStatus, "needs_login") {
					installedCandidates = append(installedCandidates, p.ID)
					seen[key] = true
				}
			}
			continue
		}
		for _, hk := range p.Harnesses {
			if strings.EqualFold(strings.TrimSpace(hk), kind) {
				readyCandidates = append(readyCandidates, p.ID)
				seen[key] = true
				break
			}
		}
	}
	readyCandidates = promotePreferredPeers(readyCandidates, preferredHostIDs)
	installedCandidates = promotePreferredPeers(installedCandidates, preferredHostIDs)
	out := make([]string, 0, len(readyCandidates)+len(installedCandidates))
	out = append(out, readyCandidates...)
	out = append(out, installedCandidates...)
	return out, hasRemoteMeshPeers
}

func isRetryablePeerPredictionSkip(res hub.ComposerPredictionTriggerResult) bool {
	if !strings.EqualFold(strings.TrimSpace(res.Status), "skipped") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(res.Reason)) {
	case "session_mismatch", "no_visible_message", "last_message_not_assistant", "no_dialog_context",
		"harness_unavailable", "peer_unreachable", "hub_closed", "draining":
		return true
	default:
		return false
	}
}

func (s *HTTPServer) tryForwardComposerPredictionTrigger(
	ctx context.Context,
	r *http.Request,
	botID, reqSessionID string,
	pf hub.ComposerPredictionPreflight,
) (hub.ComposerPredictionTriggerResult, bool) {
	target, err := s.hub.ResolveBackgroundModelTarget(botID, nil)
	if err != nil {
		return hub.ComposerPredictionTriggerResult{}, false
	}
	shouldForward, localRunnable := s.shouldForwardBackgroundHarness(ctx, r, target)
	if !shouldForward {
		return hub.ComposerPredictionTriggerResult{}, false
	}

	preferred := make([]string, 0, 2)
	if pf.OriginHost != "" {
		preferred = append(preferred, pf.OriginHost)
	}
	if route := s.hub.ResolveExecutionRoute(botID, hub.ExecutionRouteOptions{IsHostOffline: s.isPeerKnownOffline}); strings.TrimSpace(route.TargetHostID) != "" {
		preferred = append(preferred, route.TargetHostID)
	}

	candidates, hasRemotePeers := s.eligibleBackgroundHarnessPeers(ctx, target.Harness, preferred...)
	if len(candidates) == 0 {
		if localRunnable {
			return hub.ComposerPredictionTriggerResult{}, false
		}
		if hasRemotePeers {
			return hub.ComposerPredictionTriggerResult{Status: "skipped", Reason: "peer_unreachable"}, true
		}
		return hub.ComposerPredictionTriggerResult{}, false
	}

	effectiveSessionID := strings.TrimSpace(reqSessionID)
	if effectiveSessionID == "" {
		effectiveSessionID = strings.TrimSpace(pf.SessionID)
	}
	endpoint := "/api/bots/" + url.PathEscape(botID) + "/composer-prediction/trigger"
	body := map[string]string{}
	if effectiveSessionID != "" {
		body["sessionId"] = effectiveSessionID
	}

	for _, peerID := range candidates {
		if ctx.Err() != nil {
			break
		}
		pctx, cancel := context.WithTimeout(ctx, backgroundPeerTriggerTimeout)
		var remoteRes hub.ComposerPredictionTriggerResult
		callErr := s.callPeerJSONWithTimeout(pctx, peerID, http.MethodPost, endpoint, backgroundPeerTriggerTimeout, body, &remoteRes)
		cancel()
		if callErr != nil {
			continue
		}
		if isRetryablePeerPredictionSkip(remoteRes) {
			continue
		}
		if remoteRes.Prediction != nil && strings.TrimSpace(remoteRes.Prediction.Text) != "" {
			pred := remoteRes.Prediction
			s.hub.ApplyRemoteComposerPrediction(peerID, state.ComposerPredictionRecord{
				BotID:      botID,
				SessionID:  strings.TrimSpace(pred.SessionID),
				MessageID:  strings.TrimSpace(pred.MessageID),
				Text:       strings.TrimSpace(pred.Text),
				Epoch:      pred.Epoch,
				CreatedAt:  strings.TrimSpace(pred.CreatedAt),
				UpdatedAt:  strings.TrimSpace(pred.CreatedAt),
				OriginHost: peerID,
			})
		}
		return remoteRes, true
	}

	if localRunnable {
		return hub.ComposerPredictionTriggerResult{}, false
	}
	return hub.ComposerPredictionTriggerResult{Status: "skipped", Reason: "peer_unreachable"}, true
}

func (s *HTTPServer) tryForwardBackgroundModelTest(
	ctx context.Context,
	r *http.Request,
	endpointPath string,
	target hub.ResolvedBackgroundTargetInfo,
	patch *hub.BackgroundModelConfigPatch,
) (hub.BackgroundModelTestResult, bool) {
	shouldForward, localRunnable := s.shouldForwardBackgroundHarness(ctx, r, target)
	if !shouldForward {
		return hub.BackgroundModelTestResult{}, false
	}
	candidates, hasRemotePeers := s.eligibleBackgroundHarnessPeers(ctx, target.Harness)
	if len(candidates) == 0 {
		if localRunnable {
			return hub.BackgroundModelTestResult{}, false
		}
		if hasRemotePeers {
			return hub.BackgroundModelTestResult{
				OK:       false,
				Provider: target.Provider,
				Harness:  target.Harness,
				Model:    target.Model,
				Error:    fmt.Sprintf("no online peer with harness %q available", target.Harness),
			}, true
		}
		return hub.BackgroundModelTestResult{}, false
	}

	var reqBody any
	if patch != nil {
		reqBody = patch
	} else {
		reqBody = map[string]any{}
	}
	var (
		lastRes *hub.BackgroundModelTestResult
		lastErr error
	)
	for _, peerID := range candidates {
		if ctx.Err() != nil {
			break
		}
		var res hub.BackgroundModelTestResult
		err := s.callPeerJSONWithTimeout(ctx, peerID, http.MethodPost, endpointPath, backgroundPeerTestTimeout, reqBody, &res)
		if err == nil {
			if res.OK {
				return res, true
			}
			cp := res
			lastRes = &cp
			continue
		}
		lastErr = err
	}
	if localRunnable {
		return hub.BackgroundModelTestResult{}, false
	}
	if lastRes != nil {
		return *lastRes, true
	}
	errMsg := fmt.Sprintf("no online peer with harness %q available", target.Harness)
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	return hub.BackgroundModelTestResult{
		OK:       false,
		Provider: target.Provider,
		Harness:  target.Harness,
		Model:    target.Model,
		Error:    errMsg,
	}, true
}

func (s *HTTPServer) tryForwardVoicePolish(
	ctx context.Context,
	r *http.Request,
	target hub.ResolvedBackgroundTargetInfo,
	req hub.VoicePolishRequest,
) (*hub.VoicePolishResult, bool, error) {
	shouldForward, localRunnable := s.shouldForwardBackgroundHarness(ctx, r, target)
	if !shouldForward {
		return nil, false, nil
	}
	candidates, hasRemotePeers := s.eligibleBackgroundHarnessPeers(ctx, target.Harness)
	if len(candidates) == 0 {
		if localRunnable {
			return nil, false, nil
		}
		if hasRemotePeers {
			return nil, true, fmt.Errorf("no online peer with harness %q available", target.Harness)
		}
		return nil, false, nil
	}
	var lastErr error
	for _, peerID := range candidates {
		if ctx.Err() != nil {
			break
		}
		pctx, cancel := context.WithTimeout(ctx, backgroundPeerPolishTimeout)
		var res hub.VoicePolishResult
		err := s.callPeerJSONWithTimeout(pctx, peerID, http.MethodPost, "/api/voice/polish", backgroundPeerPolishTimeout, req, &res)
		cancel()
		if err == nil {
			return &res, true, nil
		}
		lastErr = err
	}
	if localRunnable {
		return nil, false, nil
	}
	if lastErr != nil {
		return nil, true, lastErr
	}
	return nil, true, fmt.Errorf("no online peer with harness %q available", target.Harness)
}
