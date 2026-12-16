package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *HTTPServer) handleDesktopFrame(w http.ResponseWriter, r *http.Request) {
	target := s.resolveDesktopTarget(r, "")
	spec, winID := desktop.ParseTarget(target), strings.TrimSpace(r.URL.Query().Get("windowId"))
	maxDim, _ := strconv.Atoi(r.URL.Query().Get("maxDim"))
	quality, _ := strconv.Atoi(r.URL.Query().Get("quality"))
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	selfHostID := s.selfHostID()
	if spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		fr, err := eng.Frame(ctx, winID, maxDim, quality)
		if err != nil {
			if spec.VirtualSlot == "" {
				if fallbackFr, ok := s.tryFallbackRemoteDesktopFrame(ctx, r, maxDim, quality); ok {
					writeJSON(w, http.StatusOK, fallbackFr)
					return
				}
			}
			status, payload := http.StatusBadRequest, map[string]any{"error": err.Error()}
			if desktop.IsScreenRecordingDeniedError(err) {
				status, payload["code"] = http.StatusForbidden, "screen_recording_denied"
			}
			writeJSON(w, status, payload)
			return
		}
		writeJSON(w, http.StatusOK, fr)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		q := url.Values{}
		zzIf(spec.VirtualSlot != "", func() { q.Set("slot", spec.VirtualSlot) })
		zzIf(winID != "", func() { q.Set("windowId", winID) })
		zzIf(maxDim > 0, func() { q.Set("maxDim", strconv.Itoa(maxDim)) })
		zzIf(quality > 0, func() { q.Set("quality", strconv.Itoa(quality)) })
		var fr desktop.FrameResult
		if err := s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodGet, "/api/peer/desktop/frame?"+q.Encode(), nil, &fr); err != nil {
			status, payload := http.StatusBadRequest, map[string]any{"error": err.Error()}
			var pe *peerHTTPError
			if errors.As(err, &pe) && pe.Status >= 400 {
				status = pe.Status
				zzIf(pe.Code != "", func() { payload["code"] = pe.Code })
			}
			writeJSON(w, status, payload)
			return
		}
		writeJSON(w, http.StatusOK, fr)
		return
	}
	if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
		writeNodeUpgradeErr(w, status, msg, reqCap)
		return
	}
	var fr desktop.FrameResult
	if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_frame", withSlotArg(map[string]any{"windowId": winID, "maxDim": maxDim, "quality": quality}, spec.VirtualSlot), 10*time.Second, &fr); err != nil {
		status, payload := http.StatusBadRequest, map[string]any{"error": err.Error()}
		if desktop.IsScreenRecordingDeniedError(err) {
			status, payload["code"] = http.StatusForbidden, "screen_recording_denied"
		}
		writeJSON(w, status, payload)
		return
	}
	writeJSON(w, http.StatusOK, fr)
}
func (s *HTTPServer) handleDesktopInput(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target   string `json:"target"`
		ClientID string `json:"clientId"`
		desktop.UnifiedInput
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	if s.isSelfControlTarget(r, target) {
		writeSelfControlBlockedErr(w)
		return
	}
	coordTarget, clientID := s.normalizeCoordTarget(target), desktopClientIDFromRequest(r, body.ClientID)
	if err := s.desktopCoord().AllowManualInput(coordTarget, clientID); err != nil {
		writeControlHeldErr(w, err)
		return
	}
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var err error
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		var eng *desktop.Engine
		eng, err = s.localDeskPool().ForSlot(spec.VirtualSlot)
		zzIf(err == nil, func() { err = eng.SendInput(ctx, body.UnifiedInput) })
		if err != nil && spec.VirtualSlot == "" && s.tryFallbackRemoteDesktopInput(ctx, r, body.UnifiedInput) {
			err = nil
		}
	} else if spec.IsPeerHost(selfHostID) {
		err = s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodPost, "/api/peer/desktop/input", withSlotInput(body.UnifiedInput, spec.VirtualSlot), nil)
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		err = s.callRemoteDesktop(ctx, spec.NodeID, "desktop_input", withSlotInput(body.UnifiedInput, spec.VirtualSlot), 8*time.Second, nil)
	}
	if err != nil {
		status, payload := http.StatusBadRequest, map[string]any{"error": err.Error()}
		var pe *peerHTTPError
		if errors.As(err, &pe) && pe.Status >= 400 {
			status = pe.Status
			zzIf(pe.Code != "", func() { payload["code"] = pe.Code })
		}
		writeJSON(w, status, payload)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleDesktopSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	target := s.resolveDesktopTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	var res desktop.SetupResult
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		rp, err := eng.Setup(ctx)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		zzIf(rp != nil, func() { res = *rp })
	} else if spec.IsPeerHost(selfHostID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "desktop setup is not supported for remote peer hosts"})
		return
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, protocol.CapNodeDesktopPower); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_setup", withSlotArg(map[string]any{}, spec.VirtualSlot), 5*time.Minute, &res); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if !res.OK {
		writeJSON(w, http.StatusBadRequest, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleDesktopPower(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Action) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action is required"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var st desktop.HostStatus
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		sp, err := eng.Power(ctx, body.Action)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		zzIf(sp != nil, func() { st = *sp })
	} else if spec.IsPeerHost(selfHostID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "desktop power control is not supported for remote peer hosts"})
		return
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, protocol.CapNodeDesktopPower); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_power", withSlotArg(map[string]any{"action": body.Action}, spec.VirtualSlot), 12*time.Second, &st); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": target, "status": st})
}
func (s *HTTPServer) handleDesktopTakeovers(w http.ResponseWriter, _ *http.Request) {
	items := s.desktopCoord().ListTakeovers()
	zzIf(items == nil, func() { items = []desktop.TakeoverRequest{} })
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *HTTPServer) handleDesktopTakeoverRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target     string `json:"target"`
		BotID      string `json:"botId"`
		TaskID     string `json:"taskId"`
		DeviceID   string `json:"deviceId"`
		Reason     string `json:"reason"`
		App        string `json:"app"`
		TimeoutSec int    `json:"timeoutSec"`
		Async      bool   `json:"async"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		zzIf(p.BotID != "", func() { body.BotID = p.BotID })
		zzIf(p.TaskID != "", func() { body.TaskID = p.TaskID })
		if did := strings.TrimSpace(p.DeviceID); did != "" {
			body.DeviceID = did
			zzIf(strings.EqualFold(strings.TrimSpace(p.Role), "computer_use"), func() { body.Target = did })
		}
	}
	botName := body.BotID
	zzIf(s.hub != nil && body.BotID != "", func() { botName = s.hub.BotName(body.BotID) })
	if strings.TrimSpace(body.Target) == "" && s.hub != nil && strings.TrimSpace(body.TaskID) != "" {
		if resolved := s.hub.ResolveTaskDesktopTarget(body.TaskID); resolved != "" {
			body.Target = resolved
		}
	}
	if strings.TrimSpace(body.Target) == "" {
		if did := strings.TrimSpace(body.DeviceID); did != "" && !strings.EqualFold(did, "local") {
			body.Target = did
		}
	}
	if s.hub != nil && (strings.TrimSpace(body.Target) != "" || body.BotID != "") {
		if resolved, rerr := s.hub.ResolveBotDesktopTarget(body.BotID, body.Target); rerr == nil && resolved != "" {
			body.Target = resolved
		}
	}
	coordTarget := s.normalizeCoordTarget(desktop.NormalizeTarget(body.Target))
	if body.Async && s.hub != nil {
		if tid := strings.TrimSpace(body.TaskID); tid != "" {
			if handle, ok := s.hub.BeginTaskTakeover(tid, coordTarget, body.BotID, botName, body.Reason, body.App, body.DeviceID); ok {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "async": true, "takeoverId": handle.ID, "note": "Takeover requested on " + coordTarget + ". Stop calling tools and end this turn now; this task will stay paused in waiting_takeover and automatically resume as soon as the user clicks 'Done & Resume AI'."})
				return
			}
		} else if bid := strings.TrimSpace(body.BotID); bid != "" {
			if handle, ok := s.hub.BeginBotTakeover(bid, coordTarget, botName, body.Reason, body.App, body.DeviceID); ok {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "async": true, "takeoverId": handle.ID, "note": "Takeover requested on " + coordTarget + ". Stop calling tools and end this turn now; you will automatically be resumed as soon as the user clicks 'Done & Resume AI'."})
				return
			}
		}
	}
	ctx := r.Context()
	if body.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(body.TimeoutSec)*time.Second)
		defer cancel()
	}
	if s.hub != nil {
		defer s.hub.PauseTurnTimeoutForTakeover(body.TaskID, body.BotID)()
		if strings.TrimSpace(body.TaskID) != "" {
			s.hub.NotifyTaskTakeoverStarted(body.TaskID, coordTarget)
			defer s.hub.NotifyTaskTakeoverEnded(body.TaskID)
		}
	}
	note, err := s.desktopCoord().RequestTakeoverWithTask(ctx, coordTarget, body.BotID, botName, body.Reason, body.App, body.TaskID, body.DeviceID)
	if err != nil {
		writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": note})
}
func (s *HTTPServer) handleDesktopTakeoverResolve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    string `json:"id"`
		BotID string `json:"botId"`
		Note  string `json:"note"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body)
	key := strings.TrimSpace(body.ID)
	zzIf(key == "", func() { key = strings.TrimSpace(body.BotID) })
	ok := s.desktopCoord().ResolveTakeover(key, body.Note)
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "items": s.desktopCoord().ListTakeovers()})
}
func (s *HTTPServer) handleDesktopTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		BotID      string `json:"botId"`
		NodeID     string `json:"nodeId"`
		Mode       string `json:"mode"`
		Goal       string `json:"goal"`
		App        string `json:"app"`
		TimeoutSec int    `json:"timeoutSec"`
		Async      bool   `json:"async"`
		Delivery   string `json:"delivery"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		body.BotID = p.BotID
	}
	res, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*hub.DesktopTaskResult, error) {
		return s.hub.RunDesktopTaskResult(ctx, hub.DesktopTaskRequest{BotID: body.BotID, Target: body.NodeID, Mode: body.Mode, Goal: body.Goal, App: body.App, TimeoutSec: body.TimeoutSec, Async: body.Async, Delivery: body.Delivery})
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrHubDraining) {
			writeHubErr(w, err)
			return
		}
		if errors.Is(err, hub.ErrNodeUpgradeRequired) {
			writeNodeUpgradeErr(w, http.StatusUnprocessableEntity, err.Error(), protocol.CapNodeVirtualSlots)
			return
		}
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, hub.ErrHubClosed):
			status = http.StatusServiceUnavailable
		case errors.Is(err, hub.ErrBotNotFound):
			status = http.StatusNotFound
		case errors.Is(err, hub.ErrDesktopTaskBusy):
			status = http.StatusConflict
		case errors.Is(err, hub.ErrLocalDesktopDisabled):
			status = http.StatusForbidden
		case errors.Is(err, hub.ErrBoundDesktopOffline):
			status = http.StatusServiceUnavailable
		case errors.Is(err, hub.ErrDesktopModelNotConfigured):
			status = http.StatusPreconditionFailed
		case errors.Is(err, context.DeadlineExceeded):
			status = http.StatusGatewayTimeout
		case strings.Contains(err.Error(), "goal is required"), strings.Contains(err.Error(), "invalid mode"), strings.Contains(err.Error(), "invalid delivery"):
			status = http.StatusBadRequest
		}
		resp := map[string]any{"error": err.Error()}
		zzIf(errors.Is(err, hub.ErrDesktopModelNotConfigured), func() { resp["code"] = "desktop_model_not_configured" })
		writeJSON(w, status, resp)
		return
	}
	if res.Async {
		resp := map[string]any{"ok": true, "async": true, "taskId": res.TaskID, "status": res.Status, "target": res.Target, "mode": res.Mode, "message": res.Message}
		zzIf(res.Delivery != "", func() { resp["delivery"] = res.Delivery })
		writeJSON(w, http.StatusAccepted, resp)
		return
	}
	turn := res.Turn
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "botId": turn.BotID, "sessionId": turn.SessionID, "harness": turn.Provider, "model": turn.Model, "text": turn.Text, "tools": turn.Tools, "durationMs": turn.DurationMs, "usage": turn.Usage})
}
