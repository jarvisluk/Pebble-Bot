package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
)

func (s *HTTPServer) updateManager() *update.Manager {
	s.updaterMu.Lock()
	defer s.updaterMu.Unlock()
	if s.updater != nil {
		return s.updater
	}
	var stateDir string
	if s.hub != nil && s.hub.Config() != nil && strings.TrimSpace(s.hub.Config().StateFile) != "" {
		stateDir = filepath.Dir(s.hub.Config().StateFile)
	}
	var drainHooks *update.DrainHooks
	if s.hub != nil {
		h := s.hub
		drainHooks = &update.DrainHooks{
			BeginDrain: func(reason string) update.DrainStatus {
				a := h.BeginDrain(reason)
				return toUpdateDrainStatus(a)
			},
			EndDrain: h.EndDrain,
			WaitDrained: func(ctx context.Context, onChange func(update.DrainStatus)) error {
				return h.WaitDrained(ctx, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(toUpdateDrainStatus(a))
					}
				})
			},
			WaitIdle: func(ctx context.Context, quiet time.Duration, onChange func(update.DrainStatus)) error {
				return h.WaitIdle(ctx, quiet, func(a hub.DrainActivity) {
					if onChange != nil {
						onChange(toUpdateDrainStatus(a))
					}
				})
			},
		}
	}
	s.updater = update.NewManager(update.Options{
		StateDir:       stateDir,
		CurrentVersion: protocol.AppVersion,
		Drain:          drainHooks,
		OnChange: func(st update.Status) {
			if s.hub != nil {
				s.hub.BroadcastUpdateStatus(st)
			}
		},
	})
	return s.updater
}

func toUpdateDrainStatus(a hub.DrainActivity) update.DrainStatus {
	return update.DrainStatus{
		ActiveTurns:   a.ActiveTurns,
		QueuedTurns:   a.QueuedTurns,
		ActiveTasks:   a.ActiveTasks,
		PendingInputs: a.PendingInputs,
	}
}

func (s *HTTPServer) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.updateManager().Status())
}

func (s *HTTPServer) handleUpdateSelfBundle(w http.ResponseWriter, r *http.Request) {
	if s.bundleSem != nil {
		select {
		case s.bundleSem <- struct{}{}:
			defer func() { <-s.bundleSem }()
		default:
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "too many concurrent update bundle downloads; try again shortly",
				"code":  update.ErrCodeBusy,
			})
			return
		}
	}

	q := r.URL.Query()
	bundle, err := s.updateManager().PrepareSelfBundle(r.Context(), q.Get("os"), q.Get("arch"), q.Get("kind"))
	if err != nil {
		code := update.ErrorCodeOf(err)
		status := http.StatusInternalServerError
		if code == update.ErrCodeBundleIncompatible || code == update.ErrCodeSelfUpdateUnsupported {
			status = http.StatusConflict
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, status, payload)
		return
	}

	f, err := os.Open(bundle.FilePath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "failed to open update bundle",
			"code":  update.ErrCodeApplyFailed,
		})
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(update.HeaderBundleVersion, bundle.Meta.Version)
	if bundle.Meta.Commit != "" {
		w.Header().Set(update.HeaderBundleCommit, bundle.Meta.Commit)
	}
	w.Header().Set(update.HeaderBundleKind, bundle.Meta.Kind)
	w.Header().Set(update.HeaderBundleFormat, bundle.Meta.Format)
	w.Header().Set(update.HeaderBundleSHA256, bundle.Meta.SHA256)
	w.Header().Set(update.HeaderBundleOS, bundle.Meta.OS)
	w.Header().Set(update.HeaderBundleArch, bundle.Meta.Arch)
	http.ServeContent(w, r, filepath.Base(bundle.FilePath), bundle.ModTime, f)
}

func (s *HTTPServer) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Channel string `json:"channel"`
		Proxy   string `json:"proxy"`
	}
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if ch := strings.ToLower(strings.TrimSpace(body.Channel)); ch != "" && ch != update.ChannelStable && ch != update.ChannelPrerelease {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid update channel (expected stable or prerelease)"})
		return
	}
	if _, err := update.ValidateProxyURL(body.Proxy); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st := s.updateManager().CheckNow(ctx, body.Channel, body.Proxy)
	writeJSON(w, http.StatusOK, st)
}

func (s *HTTPServer) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var patch update.ConfigPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	st, err := s.updateManager().UpdateConfig(patch)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func isLoopbackDirectRequest(r *http.Request) bool {
	if r == nil || viaTailcat(r) || viaTailscale(r) {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != "" {
		return false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *HTTPServer) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version         string `json:"version"`
		Channel         string `json:"channel"`
		Proxy           string `json:"proxy"`
		LocalPath       string `json:"localPath"`
		FromPeer        string `json:"fromPeer"`
		IdleSeconds     int    `json:"idleSeconds"`
		DrainTimeoutSec int    `json:"drainTimeoutSec"`
		Force           bool   `json:"force"`
	}
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if body.DrainTimeoutSec < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "drainTimeoutSec must be >= 0"})
		return
	}
	if body.IdleSeconds < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "idleSeconds must be >= 0"})
		return
	}
	if strings.TrimSpace(body.LocalPath) != "" && !isLoopbackDirectRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "localPath self-update is restricted to loopback requests",
			"code":  update.ErrCodeLocalUpdateForbidden,
		})
		return
	}

	var (
		st  update.Status
		err error
	)
	if fromPeer := strings.TrimSpace(body.FromPeer); fromPeer != "" {
		peer, ok := s.findPeerHost(fromPeer)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": fmt.Sprintf("peer host %q not found", fromPeer),
			})
			return
		}
		targetVer := strings.TrimSpace(body.Version)
		if targetVer == "" {
			probe := s.probePeerClusterStatus(r.Context(), peer)
			if !probe.online {
				writeJSON(w, http.StatusBadGateway, map[string]any{
					"error": fmt.Sprintf("peer host %q is unreachable", peer.ID),
					"code":  update.ErrCodeNetwork,
				})
				return
			}
			targetVer = strings.TrimSpace(probe.version)
		}
		if targetVer == "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error": fmt.Sprintf("peer host %q did not advertise a version", peer.ID),
				"code":  update.ErrCodeInvalidResponse,
			})
			return
		}
		st, err = s.startApplyFromPeerHost(r.Context(), peer, targetVer, body.IdleSeconds, 0, body.DrainTimeoutSec, body.Force, false)
	} else {
		st, err = s.updateManager().StartApply(r.Context(), update.ApplyOptions{
			Version:         body.Version,
			Channel:         body.Channel,
			Proxy:           body.Proxy,
			LocalPath:       body.LocalPath,
			IdleSeconds:     body.IdleSeconds,
			DrainTimeoutSec: body.DrainTimeoutSec,
			Force:           body.Force,
		})
	}
	if err != nil {
		code := update.ErrorCodeOf(err)
		httpStatus := http.StatusBadRequest
		switch code {
		case update.ErrCodeSelfUpdateUnsupported:
			httpStatus = http.StatusNotImplemented
		case update.ErrCodeNotWritable, update.ErrCodeLocalUpdateForbidden:
			httpStatus = http.StatusForbidden
		case update.ErrCodeBusy:
			httpStatus = http.StatusConflict
		case update.ErrCodeNetwork, update.ErrCodeRateLimited:
			httpStatus = http.StatusBadGateway
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, httpStatus, payload)
		return
	}
	if update.IsApplyingState(st.State) {
		writeJSON(w, http.StatusAccepted, st)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *HTTPServer) startApplyFromPeerHost(
	ctx context.Context,
	peer config.SyncPeerConfig,
	targetVer string,
	idleSeconds int,
	idleWait time.Duration,
	drainTimeoutSec int,
	force bool,
	autoTriggered bool,
) (update.Status, error) {
	peerLabel := strings.TrimSpace(peer.Label)
	if peerLabel == "" {
		peerLabel = strings.TrimSpace(peer.ID)
	}
	var beforeRestart func(context.Context) error
	if autoTriggered {
		beforeRestart = s.waitRollingPeerRestartWindow
	}
	return s.updateManager().StartApplyFromPeer(ctx, update.PeerApplyOptions{
		PeerID:           peer.ID,
		PeerName:         peerLabel,
		Version:          targetVer,
		AutoTriggered:    autoTriggered,
		IdleSeconds:      idleSeconds,
		IdleWait:         idleWait,
		DrainTimeoutSec:  drainTimeoutSec,
		Force:            force,
		FallbackToGitHub: true,
		BeforeRestart:    beforeRestart,
		FetchBundle: func(fctx context.Context, target update.InstallTarget, destPath string, onProgress func(int)) (update.BundleMeta, string, error) {
			cli, base, tok, cleanup, err := s.dialPeerHTTP(fctx, peer, 10*time.Minute)
			if err != nil {
				return update.BundleMeta{}, "", &update.CheckError{
					Code:    update.ErrCodeNetwork,
					Message: fmt.Sprintf("connect peer %s: %v", peer.ID, err),
					Err:     err,
				}
			}
			defer cleanup()
			q := url.Values{}
			q.Set("os", runtime.GOOS)
			q.Set("arch", runtime.GOARCH)
			q.Set("kind", target.Kind)
			endpoint := fmt.Sprintf("%s/api/update/self-bundle?%s", strings.TrimRight(base, "/"), q.Encode())
			return update.DownloadPeerBundleToFile(fctx, cli, endpoint, tok, destPath, 0, onProgress)
		},
	})
}

func (s *HTTPServer) waitRollingPeerRestartWindow(ctx context.Context) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if !s.anyOtherPeerRestarting() {
			return nil
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		timer := time.NewTimer(1 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *HTTPServer) anyOtherPeerRestarting() bool {
	s.fleetObsMu.Lock()
	defer s.fleetObsMu.Unlock()
	for _, obs := range s.fleetPeerObs {
		if !obs.Online {
			continue
		}
		if obs.UpdateState == update.StateDraining || obs.UpdateState == update.StateRestarting {
			return true
		}
	}
	return false
}

func (s *HTTPServer) handleUpdateCancel(w http.ResponseWriter, _ *http.Request) {
	st, err := s.updateManager().CancelApply()
	if err != nil {
		code := update.ErrorCodeOf(err)
		httpStatus := http.StatusBadRequest
		if code == update.ErrCodeBusy {
			httpStatus = http.StatusConflict
		}
		payload := map[string]any{"error": err.Error()}
		if code != "" {
			payload["code"] = code
		}
		writeJSON(w, httpStatus, payload)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
