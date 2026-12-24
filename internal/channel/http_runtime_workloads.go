package channel

import (
	"bot-hub/internal/hub"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (s *HTTPServer) handleBotPreflight(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	if s.isBotPrivateForPrincipal(botID, authPrincipalFromRequest(r)) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot is private"})
		return
	}
	res, err := s.hub.PreflightBot(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleBotBootstrap(w http.ResponseWriter, r *http.Request) {
	if !ensureCoordinatorScoped(w, r, "bootstrapping bot runtime") {
		return
	}
	botID := r.PathValue("id")
	p := authPrincipalFromRequest(r)
	if s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot is private"})
		return
	}
	var body struct {
		Force        bool     `json:"force"`
		SetupCommand string   `json:"setupCommand"`
		EnvRefs      []string `json:"envRefs"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	}
	if p.Kind == principalScoped && p.BotID != "" && p.BotID != botID {
		if _, ok := s.hub.GetBot(botID); ok {
			if !s.requireCrossBotApproval(w, r, p, botID, "bootstrap_bot", fmt.Sprintf("Bootstrap runtime on %q", botID), fmt.Sprintf("Bot %q requests permission to run runtime bootstrap on bot %q.", p.BotID, botID), map[string]any{"setupCommand": strings.TrimSpace(body.SetupCommand), "force": body.Force}, true) {
				return
			}
		}
	}
	res, err := s.hub.EnsureBotRuntimeReady(r.Context(), botID, strings.TrimSpace(body.SetupCommand), body.EnvRefs, body.Force)
	if err != nil {
		if res.Command != "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "result": res})
			return
		}
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *HTTPServer) handleListWorkloads(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	botID := strings.TrimSpace(r.URL.Query().Get("botId"))
	if botID != "" && s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workloads are private"})
		return
	}
	all := s.hub.ListActiveWorkloads(r.Context(), botID)
	out := make([]hub.WorkloadLease, 0, len(all))
	for _, lease := range all {
		if lease.BotID != "" && s.isBotPrivateForPrincipal(lease.BotID, p) {
			continue
		}
		out = append(out, lease)
	}
	writeJSON(w, http.StatusOK, map[string]any{"workloads": out})
}

type workloadMutationPayload struct {
	Key         string            `json:"key"`
	WorkloadKey string            `json:"workloadKey"`
	BotID       string            `json:"botId"`
	PID         int               `json:"pid"`
	TTLSec      int               `json:"ttlSec"`
	Summary     string            `json:"summary"`
	Metadata    map[string]string `json:"metadata"`
}

func (p workloadMutationPayload) effectiveKey() string {
	if k := strings.TrimSpace(p.Key); k != "" {
		return k
	}
	return strings.TrimSpace(p.WorkloadKey)
}

func (s *HTTPServer) handleClaimWorkload(w http.ResponseWriter, r *http.Request) {
	var body workloadMutationPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p := authPrincipalFromRequest(r)
	botID := s.effectiveCallerBotID(r, body.BotID)
	if botID != "" && s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workloads are private"})
		return
	}
	lease, err := s.hub.ClaimWorkload(r.Context(), hub.ClaimWorkloadRequest{
		Key:      body.effectiveKey(),
		BotID:    botID,
		PID:      body.PID,
		TTLSec:   body.TTLSec,
		Summary:  body.Summary,
		Metadata: body.Metadata,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, lease)
}

func (s *HTTPServer) handleHeartbeatWorkload(w http.ResponseWriter, r *http.Request) {
	var body workloadMutationPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	p := authPrincipalFromRequest(r)
	botID := s.effectiveCallerBotID(r, body.BotID)
	if botID != "" && s.isBotPrivateForPrincipal(botID, p) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bot workloads are private"})
		return
	}
	lease, err := s.hub.HeartbeatWorkload(r.Context(), body.effectiveKey(), botID, body.TTLSec, body.Summary)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, lease)
}

func (s *HTTPServer) handleReleaseWorkload(w http.ResponseWriter, r *http.Request) {
	var body workloadMutationPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	lease, err := s.hub.ReleaseWorkload(r.Context(), body.effectiveKey())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "lease": lease})
}

func (s *HTTPServer) triggerAsyncWorkspaceSync(_ string) {
	if s == nil || s.hub == nil {
		return
	}
	if enabled, _ := s.hub.SyncAutoConfig(); !enabled || len(s.configuredPeerHosts()) == 0 {
		return
	}
	ctx := s.serverBaseContext()
	if ctx.Err() != nil {
		return
	}
	if !s.autoSyncInFlight.CompareAndSwap(false, true) {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer func() {
			s.autoSyncInFlight.Store(false)
			s.bgWG.Done()
		}()
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		s.syncConfiguredPeers(pctx, "push")
	}()
}
