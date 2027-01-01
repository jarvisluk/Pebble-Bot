package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/update"
	"bytes"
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
	"strconv"
	"strings"
	"sync"
	"time"
)

func (s *HTTPServer) peekUpdateManager() *update.Manager {
	s.updaterMu.Lock()
	defer s.updaterMu.Unlock()
	return s.updater
}
func (s *HTTPServer) updateManager() *update.Manager {
	s.updaterMu.Lock()
	if s.updater != nil {
		u := s.updater
		s.updaterMu.Unlock()
		return u
	}
	var stateDir string
	zzIf(s.hub != nil && s.hub.Config() != nil && strings.TrimSpace(s.hub.Config().StateFile) != "", func() { stateDir = filepath.Dir(s.hub.Config().StateFile) })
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
					zzIf(onChange != nil, func() { onChange(toUpdateDrainStatus(a)) })
				})
			},
			WaitIdle: func(ctx context.Context, quiet time.Duration, onChange func(update.DrainStatus)) error {
				return h.WaitIdle(ctx, quiet, func(a hub.DrainActivity) {
					zzIf(onChange != nil, func() { onChange(toUpdateDrainStatus(a)) })
				})
			},
		}
	}
	u := update.NewManager(update.Options{StateDir: stateDir, CurrentVersion: protocol.AppVersion, Drain: drainHooks, OnChange: s.OnUpdateStatusChanged})
	s.updater = u
	s.updaterMu.Unlock()
	u.CleanupStalePendingArtifacts()
	if s.hub != nil {
		s.hub.SetUpdateRollbackProvider(u.RollbackEvent)
	}
	return u
}
func (s *HTTPServer) OnUpdateStatusChanged(st update.Status) {
	s.invalidateBootstrapSubCache("update")
	zzIf(s.hub != nil, func() { s.hub.BroadcastUpdateStatus(st) })
	if st.State == update.StateAvailable && st.Latest != nil && strings.TrimSpace(st.Latest.Version) != "" {
		s.notifyPeersAndNodesOfUpdate(st.Latest.Version)
	} else if st.State == update.StateUpToDate && strings.TrimSpace(st.CurrentVersion) != "" {
		s.notifyPeersAndNodesOfUpdate(st.CurrentVersion)
	}
}
func toUpdateDrainStatus(a hub.DrainActivity) update.DrainStatus {
	return update.DrainStatus{ActiveTurns: a.ActiveTurns, QueuedTurns: a.QueuedTurns, ActiveTasks: a.ActiveTasks, PendingInputs: a.PendingInputs}
}
func (s *HTTPServer) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	writeJSON(w, http.StatusOK, s.updateManager().Status())
}
func (s *HTTPServer) handleUpdateSelfBundle(w http.ResponseWriter, r *http.Request) {
	if s.bundleSem != nil {
		select {
		case s.bundleSem <- struct{}{}:
			defer func() { <-s.bundleSem }()
		default:
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "too many concurrent update bundle downloads; try again shortly", "code": update.ErrCodeBusy})
			return
		}
	}
	rawQ := r.URL.RawQuery
	bundle, err := s.updateManager().PrepareSelfBundle(r.Context(), queryParamFast(rawQ, "os"), queryParamFast(rawQ, "arch"), queryParamFast(rawQ, "kind"))
	if err != nil {
		code, status := update.ErrorCodeOf(err), http.StatusInternalServerError
		zzIf(code == update.ErrCodeBundleIncompatible || code == update.ErrCodeSelfUpdateUnsupported, func() { status = http.StatusConflict })
		payload := map[string]any{"error": err.Error()}
		zzIf(code != "", func() { payload["code"] = code })
		writeJSON(w, status, payload)
		return
	}
	streamUpdateBundle(w, r, bundle)
}

func (s *HTTPServer) handleUpdateReleaseArtifact(w http.ResponseWriter, r *http.Request) {
	if s.bundleSem != nil {
		select {
		case s.bundleSem <- struct{}{}:
			defer func() { <-s.bundleSem }()
		default:
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "too many concurrent update bundle downloads; try again shortly", "code": update.ErrCodeBusy})
			return
		}
	}
	rawQ := r.URL.RawQuery
	bundle, err := s.updateManager().PrepareReleaseArtifact(
		r.Context(),
		queryParamFast(rawQ, "version"),
		queryParamFast(rawQ, "os"),
		queryParamFast(rawQ, "arch"),
		queryParamFast(rawQ, "kind"),
	)
	if err != nil {
		code, status := update.ErrorCodeOf(err), http.StatusInternalServerError
		switch code {
		case update.ErrCodeBundleIncompatible, update.ErrCodeSelfUpdateUnsupported:
			status = http.StatusConflict
		case update.ErrCodeAssetNotFound:
			status = http.StatusNotFound
		case update.ErrCodeInvalidResponse:
			status = http.StatusBadRequest
		case update.ErrCodeNetwork, update.ErrCodeRateLimited:
			status = http.StatusBadGateway
		}
		payload := map[string]any{"error": err.Error()}
		zzIf(code != "", func() { payload["code"] = code })
		writeJSON(w, status, payload)
		return
	}
	streamUpdateBundle(w, r, bundle)
}

func streamUpdateBundle(w http.ResponseWriter, r *http.Request, bundle update.SelfBundle) {
	w.Header().Set("Content-Type", "application/octet-stream")
	if bundle.Meta.SHA256 != "" {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set(update.HeaderBundleVersion, bundle.Meta.Version)
	zzIf(bundle.Meta.Commit != "", func() { w.Header().Set(update.HeaderBundleCommit, bundle.Meta.Commit) })
	w.Header().Set(update.HeaderBundleKind, bundle.Meta.Kind)
	w.Header().Set(update.HeaderBundleFormat, bundle.Meta.Format)
	w.Header().Set(update.HeaderBundleSHA256, bundle.Meta.SHA256)
	w.Header().Set(update.HeaderBundleOS, bundle.Meta.OS)
	w.Header().Set(update.HeaderBundleArch, bundle.Meta.Arch)
	zzIf(bundle.Meta.Source != "", func() { w.Header().Set(update.HeaderBundleSource, bundle.Meta.Source) })
	if bundle.Meta.SHA256 != "" {
		etag := `"` + bundle.Meta.SHA256 + `"`
		w.Header().Set("ETag", etag)
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	f, err := os.Open(bundle.FilePath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to open update bundle", "code": update.ErrCodeApplyFailed})
		return
	}
	defer f.Close()
	if bundle.Meta.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(bundle.Meta.Size, 10))
	}
	http.ServeContent(w, r, filepath.Base(bundle.FilePath), bundle.ModTime, f)
}
func (s *HTTPServer) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body struct {
		Channel string `json:"channel"`
		Proxy   string `json:"proxy"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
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
	s.invalidateBootstrapSubCache("update")
	if st.HasUpdate && st.Latest != nil && strings.TrimSpace(st.Latest.Version) != "" {
		s.notifyPeersAndNodesOfUpdate(st.Latest.Version)
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if isBotPrincipal(authPrincipalFromRequest(r)) {
		writeForbidden(w, "settings_card_required", "bot tokens cannot directly modify update settings; propose changes via send_card(kind=\"settings\", scope=\"host\", ...) so the user can review and confirm")
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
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
	s.invalidateBootstrapSubCache("update")
	writeJSON(w, http.StatusOK, st)
}
func isLoopbackDirectRequest(r *http.Request) bool {
	if r == nil || viaTailcat(r) || viaTailscale(r) || strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" || strings.TrimSpace(r.Header.Get("Forwarded")) != "" {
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
func writeUpdateApplyError(w http.ResponseWriter, err error) {
	code, httpStatus := update.ErrorCodeOf(err), http.StatusBadRequest
	switch code {
	case update.ErrCodeSelfUpdateUnsupported:
		httpStatus = http.StatusNotImplemented
	case update.ErrCodeNotWritable, update.ErrCodeLocalUpdateForbidden:
		httpStatus = http.StatusForbidden
	case update.ErrCodeBusy, update.ErrCodeChecksumMismatch:
		httpStatus = http.StatusConflict
	case update.ErrCodeNetwork, update.ErrCodeRateLimited:
		httpStatus = http.StatusBadGateway
	}
	payload := map[string]any{"error": err.Error()}
	zzIf(code != "", func() { payload["code"] = code })
	writeJSON(w, httpStatus, payload)
}
func (s *HTTPServer) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{StripLocalPath: true}) {
		return
	}
	var body struct {
		Version         string `json:"version"`
		Channel         string `json:"channel"`
		Proxy           string `json:"proxy"`
		LocalPath       string `json:"localPath"`
		FromPeer        string `json:"fromPeer"`
		Mode            string `json:"mode"`
		IdleSeconds     int    `json:"idleSeconds"`
		DrainTimeoutSec int    `json:"drainTimeoutSec"`
		Force           bool   `json:"force"`
		Wait            bool   `json:"wait"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if m := strings.TrimSpace(body.Mode); m != "" && update.NormalizeApplyMode(m) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid update mode (expected graceful or immediate)"})
		return
	}
	if body.DrainTimeoutSec < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "drainTimeoutSec must be >= 0"})
		return
	}
	if body.IdleSeconds < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "idleSeconds must be >= 0"})
		return
	}
	if ch := strings.ToLower(strings.TrimSpace(body.Channel)); ch != "" && ch != update.ChannelStable && ch != update.ChannelPrerelease {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid update channel (expected stable or prerelease)"})
		return
	}
	if _, err := update.ValidateProxyURL(body.Proxy); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	localPath := strings.TrimSpace(body.LocalPath)
	if localPath != "" && !isLoopbackDirectRequest(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "localPath self-update is restricted to loopback requests", "code": update.ErrCodeLocalUpdateForbidden})
		return
	}
	fromPeer := strings.TrimSpace(body.FromPeer)
	var peer config.SyncPeerConfig
	var targetVer string
	if fromPeer != "" {
		var ok bool
		if peer, ok = s.findPeerHost(fromPeer); !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("peer host %q not found", fromPeer)})
			return
		}
		targetVer = strings.TrimSpace(body.Version)
		if targetVer == "" {
			probe := s.probePeerClusterStatus(r.Context(), peer)
			if !probe.online {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("peer host %q is unreachable", peer.ID), "code": update.ErrCodeNetwork})
				return
			}
			targetVer = strings.TrimSpace(probe.version)
		}
		if targetVer == "" {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("peer host %q did not advertise a version", peer.ID), "code": update.ErrCodeInvalidResponse})
			return
		}
	}
	p := authPrincipalFromRequest(r)
	applyMode := update.NormalizeApplyMode(body.Mode)
	applyIdleSeconds := body.IdleSeconds
	var approvalID, approvalBotID, approvalTaskID string
	hostID := strings.TrimSpace(s.selfHostID())
	hostName := strings.TrimSpace(s.localDeviceDisplayName())
	if p.Kind == principalScoped || (p.IsChief && p.BotID != "") {
		if s.hub == nil || strings.TrimSpace(p.BotID) == "" {
			writeForbidden(w, "update_approval_unavailable", "update apply requires human approval, but hub approval service is unavailable")
			return
		}
		mgr := s.updateManager()
		curStatus := mgr.Status()
		var staged update.StagedLocalArtifact
		approvalReq := hub.UpdateApprovalRequest{
			CallerBotID:     p.BotID,
			TaskID:          p.TaskID,
			DeviceID:        p.DeviceID,
			LocalPath:       localPath,
			FromPeer:        fromPeer,
			FromPeerName:    strings.TrimSpace(peer.Label),
			Channel:         strings.TrimSpace(body.Channel),
			Proxy:           strings.TrimSpace(body.Proxy),
			CurrentVersion:  strings.TrimSpace(curStatus.CurrentVersion),
			TargetVersion:   strings.TrimSpace(body.Version),
			IdleSeconds:     body.IdleSeconds,
			DrainTimeoutSec: body.DrainTimeoutSec,
			Force:           body.Force,
			HostID:          hostID,
			HostName:        hostName,
			InstallKind:     strings.TrimSpace(curStatus.InstallKind),
			TTL:             s.updateApprovalTTL,
		}
		if localPath != "" {
			var stageErr error
			if staged, stageErr = mgr.StagePendingLocalArtifact(r.Context(), localPath); stageErr != nil {
				writeUpdateApplyError(w, stageErr)
				return
			}
			approvalReq.Source = "local"
			approvalReq.LocalPath = staged.OriginalPath
			approvalReq.StagedPath = staged.StagedPath
			approvalReq.TargetVersion = staged.Version
			approvalReq.SHA256 = staged.SHA256
			approvalReq.InstallKind = staged.InstallKind
			approvalReq.InstallPath = staged.TargetPath
		} else {
			target := mgr.InstallTarget()
			if !target.Supported {
				code, msg := update.ErrCodeSelfUpdateUnsupported, fmt.Sprintf("in-place self-update is not supported for this installation (%s)", target.Reason)
				if target.Reason == update.ReasonNotWritable {
					code, msg = update.ErrCodeNotWritable, fmt.Sprintf("installation path %s is not writable", target.Path)
				}
				writeUpdateApplyError(w, &update.CheckError{Code: code, Message: msg})
				return
			}
			approvalReq.InstallKind = target.Kind
			approvalReq.InstallPath = target.Path
			if fromPeer != "" {
				approvalReq.Source = "peer"
				approvalReq.TargetVersion = targetVer
			} else {
				approvalReq.Source = "release"
				if approvalReq.Channel == "" {
					approvalReq.Channel = strings.TrimSpace(curStatus.Config.Channel)
				}
				if approvalReq.TargetVersion == "" && curStatus.Latest != nil {
					approvalReq.TargetVersion = strings.TrimSpace(curStatus.Latest.Version)
				}
			}
		}
		type updateApprovalOutcome struct {
			status update.Status
			err    error
			resp   harness.PermissionResponse
		}
		outcomeCh := make(chan updateApprovalOutcome, 1)
		stagedCopy := staged
		peerCopy := peer
		targetVerCopy := targetVer
		bodyCopy := body
		botID := strings.TrimSpace(p.BotID)
		taskID := strings.TrimSpace(p.TaskID)
		hostIDCopy := hostID
		hostNameCopy := hostName
		approvalReq.OnResolveWithID = func(resolvedApprovalID string, resp harness.PermissionResponse) {
			if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
				update.CleanupPendingLocalArtifact(stagedCopy.StageDir)
				select {
				case outcomeCh <- updateApprovalOutcome{resp: resp}:
				default:
				}
				return
			}
			resolvedMode := update.ApplyModeGraceful
			if strings.EqualFold(strings.TrimSpace(resp.OptionID), hub.UpdateApprovalOptionImmediate) {
				resolvedMode = update.ApplyModeImmediate
			}
			runApply := func() {
				defer update.CleanupPendingLocalArtifact(stagedCopy.StageDir)
				bgCtx := s.serverBaseContext()
				if stagedCopy.StagedPath != "" {
					if verr := update.VerifyStagedLocalArtifact(stagedCopy); verr != nil {
						s.hub.AppendSystemMessage(botID, fmt.Sprintf("Approved update apply aborted: %s", verr.Error()))
						select {
						case outcomeCh <- updateApprovalOutcome{err: verr, resp: resp}:
						default:
						}
						return
					}
				}
				// Human-approved upgrades use explicit graceful drain (immediate BeginDrain, never livelocking WaitIdle)
				// or immediate restart based on the user's selected option.
				const effectiveIdle = 0
				var st update.Status
				var err error
				if fromPeer != "" {
					st, err = s.startApplyFromPeerHostWithMeta(bgCtx, peerCopy, targetVerCopy, effectiveIdle, 0, bodyCopy.DrainTimeoutSec, bodyCopy.Force, false, updateApplyMeta{
						Mode:           resolvedMode,
						ApprovalID:     resolvedApprovalID,
						ApprovalBotID:  botID,
						ApprovalTaskID: taskID,
						HostID:         hostIDCopy,
						HostName:       hostNameCopy,
					})
				} else {
					applyLocalPath := localPath
					if stagedCopy.StagedPath != "" {
						applyLocalPath = stagedCopy.StagedPath
					}
					st, err = mgr.StartApply(bgCtx, update.ApplyOptions{
						Version:         bodyCopy.Version,
						Channel:         bodyCopy.Channel,
						Proxy:           bodyCopy.Proxy,
						LocalPath:       applyLocalPath,
						Mode:            resolvedMode,
						ApprovalID:      resolvedApprovalID,
						ApprovalBotID:   botID,
						ApprovalTaskID:  taskID,
						HostID:          hostIDCopy,
						HostName:        hostNameCopy,
						IdleSeconds:     effectiveIdle,
						DrainTimeoutSec: bodyCopy.DrainTimeoutSec,
						Force:           bodyCopy.Force,
					})
				}
				s.invalidateBootstrapSubCache("update")
				if err != nil {
					s.hub.AppendSystemMessage(botID, fmt.Sprintf("Approved update apply failed: %s", err.Error()))
				}
				select {
				case outcomeCh <- updateApprovalOutcome{status: st, err: err, resp: resp}:
				default:
				}
			}
			if !s.hub.GoBackground(runApply) {
				update.CleanupPendingLocalArtifact(stagedCopy.StageDir)
				select {
				case outcomeCh <- updateApprovalOutcome{resp: harness.PermissionResponse{Decision: "cancelled", Reason: "hub closing"}}:
				default:
				}
			}
		}

		pending, err := s.hub.CreateUpdateApproval(approvalReq)
		if err != nil {
			update.CleanupPendingLocalArtifact(staged.StageDir)
			switch {
			case errors.Is(err, hub.ErrUpdateApprovalSuperseded):
				writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "update_approval_superseded"})
			case errors.Is(err, hub.ErrUpdateApprovalTimeout):
				writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": err.Error(), "code": "update_approval_timeout"})
			case errors.Is(err, hub.ErrUpdateApprovalCancelled):
				writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "update_approval_cancelled"})
			default:
				writeForbidden(w, "update_approval_denied", err.Error())
			}
			return
		}

		if !body.Wait {
			pendingStatus := curStatus
			pendingStatus.State = update.StatePendingApproval
			pendingStatus.TargetVersion = approvalReq.TargetVersion
			pendingStatus.LocalSource = localPath != ""
			pendingStatus.SourcePeer = fromPeer
			pendingStatus.ApprovalID = pending.ID
			pendingStatus.ApprovalBotID = p.BotID
			pendingStatus.ApprovalTaskID = p.TaskID
			pendingStatus.HostID = hostID
			pendingStatus.HostName = hostName
			if !pending.ExpiresAt.IsZero() {
				pendingStatus.ApprovalExpiresAt = pending.ExpiresAt.UTC().Format(time.RFC3339)
			}
			if localPath != "" {
				pendingStatus.Progress = 100
			}
			if body.IdleSeconds > 0 {
				pendingStatus.Drain = &update.DrainStatus{IdleSeconds: body.IdleSeconds}
			}
			writeJSON(w, http.StatusAccepted, pendingStatus)
			return
		}

		select {
		case outcome := <-outcomeCh:
			switch outcome.resp.Decision {
			case "allow_once", "allow_always":
				if outcome.err != nil {
					writeUpdateApplyError(w, outcome.err)
					return
				}
				if update.IsApplyingState(outcome.status.State) {
					writeJSON(w, http.StatusAccepted, outcome.status)
					return
				}
				writeJSON(w, http.StatusOK, outcome.status)
			case "expired":
				writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "runtime update request expired before approval", "code": "update_approval_timeout"})
			case "superseded":
				writeJSON(w, http.StatusConflict, map[string]any{"error": "runtime update approval was superseded by a newer request", "code": "update_approval_superseded"})
			case "cancelled":
				writeJSON(w, http.StatusConflict, map[string]any{"error": "runtime update approval was cancelled", "code": "update_approval_cancelled"})
			default:
				msg := "runtime update denied by user"
				if reason := strings.TrimSpace(outcome.resp.Reason); reason != "" {
					msg += ": " + reason
				}
				writeForbidden(w, "update_approval_denied", msg)
			}
		case <-r.Context().Done():
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": "timed out waiting for update approval; persistent approval card remains active", "code": "update_approval_timeout"})
		}
		return
	}
	var st update.Status
	var err error
	if fromPeer != "" {
		st, err = s.startApplyFromPeerHostWithMeta(r.Context(), peer, targetVer, applyIdleSeconds, 0, body.DrainTimeoutSec, body.Force, false, updateApplyMeta{
			Mode:           applyMode,
			ApprovalID:     approvalID,
			ApprovalBotID:  approvalBotID,
			ApprovalTaskID: approvalTaskID,
			HostID:         hostID,
			HostName:       hostName,
		})
	} else {
		st, err = s.updateManager().StartApply(r.Context(), update.ApplyOptions{
			Version:         body.Version,
			Channel:         body.Channel,
			Proxy:           body.Proxy,
			LocalPath:       localPath,
			Mode:            applyMode,
			ApprovalID:      approvalID,
			ApprovalBotID:   approvalBotID,
			ApprovalTaskID:  approvalTaskID,
			HostID:          hostID,
			HostName:        hostName,
			IdleSeconds:     applyIdleSeconds,
			DrainTimeoutSec: body.DrainTimeoutSec,
			Force:           body.Force,
		})
	}
	s.invalidateBootstrapSubCache("update")
	if err != nil {
		writeUpdateApplyError(w, err)
		return
	}
	if s.hub != nil {
		s.hub.CancelPendingUpdateApprovals("superseded by direct admin update")
	}
	if update.IsApplyingState(st.State) {
		writeJSON(w, http.StatusAccepted, st)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
type updateApplyMeta struct {
	Mode           string
	ApprovalID     string
	ApprovalBotID  string
	ApprovalTaskID string
	HostID         string
	HostName       string
}
func (s *HTTPServer) startApplyFromPeerHost(ctx context.Context, peer config.SyncPeerConfig, targetVer string, idleSeconds int, idleWait time.Duration, drainTimeoutSec int, force, autoTriggered bool) (update.Status, error) {
	return s.startApplyFromPeerHostWithMeta(ctx, peer, targetVer, idleSeconds, idleWait, drainTimeoutSec, force, autoTriggered, updateApplyMeta{
		HostID:   strings.TrimSpace(s.selfHostID()),
		HostName: strings.TrimSpace(s.localDeviceDisplayName()),
	})
}
func (s *HTTPServer) startApplyFromPeerHostWithMeta(ctx context.Context, peer config.SyncPeerConfig, targetVer string, idleSeconds int, idleWait time.Duration, drainTimeoutSec int, force, autoTriggered bool, meta updateApplyMeta) (update.Status, error) {
	peerLabel := strings.TrimSpace(peer.Label)
	zzIf(peerLabel == "", func() { peerLabel = strings.TrimSpace(peer.ID) })
	var beforeRestart func(context.Context) error
	zzIf(autoTriggered, func() { beforeRestart = s.waitRollingPeerRestartWindow })
	return s.updateManager().StartApplyFromPeer(ctx, update.PeerApplyOptions{
		PeerID: peer.ID, PeerName: peerLabel, Version: targetVer, Mode: meta.Mode, ApprovalID: meta.ApprovalID, ApprovalBotID: meta.ApprovalBotID, ApprovalTaskID: meta.ApprovalTaskID, HostID: meta.HostID, HostName: meta.HostName, AutoTriggered: autoTriggered, IdleSeconds: idleSeconds, IdleWait: idleWait, DrainTimeoutSec: drainTimeoutSec, Force: force, FallbackToGitHub: true, BeforeRestart: beforeRestart,
		FetchBundle: func(fctx context.Context, target update.InstallTarget, destPath string, onProgress func(int)) (update.BundleMeta, string, error) {
			cli, base, tok, cleanup, err := s.dialPeerHTTP(fctx, peer, 10*time.Minute)
			if err != nil {
				return update.BundleMeta{}, "", &update.CheckError{Code: update.ErrCodeNetwork, Message: fmt.Sprintf("connect peer %s: %v", peer.ID, err), Err: err}
			}
			defer cleanup()
			q := url.Values{}
			q.Set("os", runtime.GOOS)
			q.Set("arch", runtime.GOARCH)
			q.Set("kind", target.Kind)
			endpoint := fmt.Sprintf("%s/api/update/self-bundle?%s", strings.TrimRight(base, "/"), q.Encode())
			meta, sha, err := update.DownloadPeerBundleToFile(fctx, cli, endpoint, tok, destPath, 0, onProgress)
			if err != nil && update.ErrorCodeOf(err) == update.ErrCodeBundleIncompatible && fctx.Err() == nil {
				// Heterogeneous OS/Arch: try peer release-artifact relay over Mesh before falling back to GitHub.
				rq := url.Values{}
				rq.Set("version", targetVer)
				rq.Set("os", runtime.GOOS)
				rq.Set("arch", runtime.GOARCH)
				rq.Set("kind", target.Kind)
				relayEndpoint := fmt.Sprintf("%s/api/update/release-artifact?%s", strings.TrimRight(base, "/"), rq.Encode())
				rmeta, rsha, rerr := update.DownloadPeerBundleToFile(fctx, cli, relayEndpoint, tok, destPath, 0, onProgress)
				if rerr == nil {
					return rmeta, rsha, nil
				}
				return update.BundleMeta{}, "", err
			}
			return meta, sha, err
		},
	})
}
func (s *HTTPServer) waitRollingPeerRestartWindow(ctx context.Context) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if !s.anyOtherPeerRestarting() || !time.Now().Before(deadline) {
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
func (s *HTTPServer) requireHumanUpdateControl(w http.ResponseWriter, r *http.Request) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped || p.IsChief || p.Kind == principalExternalAgent {
		writeForbidden(w, "update_human_only", "runtime update control actions require human authorization")
		return false
	}
	return true
}
func (s *HTTPServer) handleUpdateCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireHumanUpdateControl(w, r) {
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	prev := s.updateManager().Status()
	cancelledApprovals := 0
	if s.hub != nil {
		cancelledApprovals = s.hub.CancelPendingUpdateApprovals("cancelled via update cancel")
	}
	st, err := s.updateManager().CancelApply()
	s.invalidateBootstrapSubCache("update")
	if err != nil {
		if cancelledApprovals > 0 && !update.IsApplyingState(prev.State) {
			writeJSON(w, http.StatusOK, s.updateManager().Status())
			return
		}
		code, httpStatus := update.ErrorCodeOf(err), http.StatusBadRequest
		zzIf(code == update.ErrCodeBusy, func() { httpStatus = http.StatusConflict })
		payload := map[string]any{"error": err.Error()}
		zzIf(code != "", func() { payload["code"] = code })
		writeJSON(w, httpStatus, payload)
		return
	}
	if s.hub != nil && prev.ApprovalBotID != "" && update.IsApplyingState(prev.State) {
		s.hub.RecordUpdateApplyCancelled(prev.ApprovalBotID, prev.TargetVersion)
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleUpdateRestartNow(w http.ResponseWriter, r *http.Request) {
	if !s.requireHumanUpdateControl(w, r) {
		return
	}
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	st, err := s.updateManager().RestartNow()
	s.invalidateBootstrapSubCache("update")
	if err != nil {
		code, httpStatus := update.ErrorCodeOf(err), http.StatusConflict
		payload := map[string]any{"error": err.Error()}
		zzIf(code != "", func() { payload["code"] = code })
		writeJSON(w, httpStatus, payload)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type clusterUpdateOfferPayload struct {
	HostID                 string `json:"hostId,omitempty"`
	Version                string `json:"version"`
	Commit                 string `json:"commit,omitempty"`
	OS                     string `json:"os,omitempty"`
	Arch                   string `json:"arch,omitempty"`
	InstallKind            string `json:"installKind,omitempty"`
	SelfBundleSupported    bool   `json:"selfBundleSupported,omitempty"`
	ArtifactRelaySupported bool   `json:"artifactRelaySupported,omitempty"`
}

const (
	clusterUpdateOfferMaxBodyBytes = 16 * 1024
	clusterUpdateOfferCooldown     = 30 * time.Second
	clusterUpdateOfferMaxEntries   = 1024
)

func (s *HTTPServer) shouldAcceptClusterOffer(hostID, normVersion string, now time.Time) bool {
	key := hostID + "\x00" + normVersion
	s.fleetOfferDedupMu.Lock()
	defer s.fleetOfferDedupMu.Unlock()
	if s.fleetOfferLastAt == nil {
		s.fleetOfferLastAt = make(map[string]time.Time)
	}
	if last, ok := s.fleetOfferLastAt[key]; ok && now.Sub(last) < clusterUpdateOfferCooldown {
		return false
	}
	if len(s.fleetOfferLastAt) >= clusterUpdateOfferMaxEntries {
		for k, ts := range s.fleetOfferLastAt {
			if now.Sub(ts) >= clusterUpdateOfferCooldown {
				delete(s.fleetOfferLastAt, k)
			}
		}
		if len(s.fleetOfferLastAt) >= clusterUpdateOfferMaxEntries {
			var oldestKey string
			var oldestTime time.Time
			for k, ts := range s.fleetOfferLastAt {
				if oldestKey == "" || ts.Before(oldestTime) {
					oldestKey, oldestTime = k, ts
				}
			}
			if oldestKey != "" {
				delete(s.fleetOfferLastAt, oldestKey)
			}
		}
	}
	s.fleetOfferLastAt[key] = now
	return true
}

func (s *HTTPServer) handleClusterUpdateOffer(w http.ResponseWriter, r *http.Request) {
	var offer clusterUpdateOfferPayload
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, clusterUpdateOfferMaxBodyBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read request body"})
			return
		}
		if len(raw) > clusterUpdateOfferMaxBodyBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "request body too large"})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &offer); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
				return
			}
		}
	}
	ver := strings.TrimSpace(offer.Version)
	if ver == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "version is required"})
		return
	}
	parsedVer, ok := update.ParseVersion(ver)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid version %q", ver)})
		return
	}
	hostID := strings.TrimSpace(offer.HostID)
	if hostID == "" {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "ignored": true})
		return
	}
	now := time.Now()
	if !s.shouldAcceptClusterOffer(hostID, parsedVer.Normalized, now) {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "deduped": true})
		return
	}
	var peers []config.SyncPeerConfig
	if s.hub != nil && s.hub.Config() != nil && s.hub.Config().Sync != nil {
		peers = append([]config.SyncPeerConfig(nil), s.hub.Config().Sync.Peers...)
	}
	s.fleetObsMu.Lock()
	if s.fleetPeerObs == nil {
		s.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	obs := s.fleetPeerObs[hostID]
	obs.HostID = hostID
	obs.Online = true
	obs.Version = ver
	if offer.Commit != "" {
		obs.Commit = strings.TrimSpace(offer.Commit)
	}
	if offer.OS != "" {
		obs.OS = strings.TrimSpace(offer.OS)
	}
	if offer.Arch != "" {
		obs.Arch = strings.TrimSpace(offer.Arch)
	}
	if offer.InstallKind != "" {
		obs.InstallKind = strings.TrimSpace(offer.InstallKind)
	}
	obs.SelfBundleSupported = offer.SelfBundleSupported
	obs.ArtifactRelaySupported = offer.ArtifactRelaySupported
	obs.LastSeenAt = now
	s.fleetPeerObs[hostID] = obs
	obsCopy := make(map[string]cluster.PeerObservation, len(s.fleetPeerObs))
	for k, v := range s.fleetPeerObs {
		obsCopy[k] = v
	}
	s.fleetObsMu.Unlock()

	if len(peers) > 0 {
		go s.maybeAutoFollowPeerUpdate(context.Background(), peers, obsCopy)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

var (
	lastNotifiedUpdateMu  sync.Mutex
	lastNotifiedUpdateVer = map[*HTTPServer]string{}
)

func (s *HTTPServer) notifyPeersAndNodesOfUpdate(ver string) {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return
	}
	v, ok := update.ParseVersion(ver)
	if !ok {
		return
	}
	norm := v.Normalized
	lastNotifiedUpdateMu.Lock()
	if lastNotifiedUpdateVer[s] == norm {
		lastNotifiedUpdateMu.Unlock()
		return
	}
	lastNotifiedUpdateVer[s] = norm
	lastNotifiedUpdateMu.Unlock()

	updSt := s.updateManager().Status()
	if nr := s.nodes(); nr != nil {
		offer := node.NodeUpdateOffer{
			Version:                norm,
			Commit:                 protocol.BuildCommit,
			OS:                     runtime.GOOS,
			Arch:                   runtime.GOARCH,
			InstallKind:            updSt.InstallKind,
			MinNodeVersion:         protocol.MinNodeVersion,
			SelfBundleAvailable:    updSt.SelfUpdateSupported,
			ArtifactRelaySupported: true,
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			nr.BroadcastUpdateAvailable(ctx, offer)
		}()
	}

	if s.hub == nil || s.hub.Config() == nil || s.hub.Config().Sync == nil || len(s.hub.Config().Sync.Peers) == 0 {
		return
	}
	selfHostID := s.selfHostID()
	payloadBytes, err := json.Marshal(clusterUpdateOfferPayload{
		HostID:                 selfHostID,
		Version:                norm,
		Commit:                 protocol.BuildCommit,
		OS:                     runtime.GOOS,
		Arch:                   runtime.GOARCH,
		InstallKind:            updSt.InstallKind,
		SelfBundleSupported:    updSt.SelfUpdateSupported,
		ArtifactRelaySupported: true,
	})
	if err != nil {
		return
	}
	peers := append([]config.SyncPeerConfig(nil), s.hub.Config().Sync.Peers...)
	go func() {
		const maxPeerFanout = 8
		sem := make(chan struct{}, maxPeerFanout)
		for _, p := range peers {
			if p.ID == "" || p.ID == selfHostID {
				continue
			}
			peer := p
			sem <- struct{}{}
			go func() {
				defer func() { <-sem }()
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 4*time.Second)
				if err != nil {
					return
				}
				defer cleanup()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/api/cluster/update-offer", bytes.NewReader(payloadBytes))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				if tok != "" {
					req.Header.Set("Authorization", "Bearer "+tok)
				}
				req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
				req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
				if resp, err := cli.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
				}
			}()
		}
	}()
}
