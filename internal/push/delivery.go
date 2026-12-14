package push

import (
	"bot-hub/internal/state"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

const alertDedupWindow = 30 * time.Second

func buildAlertDedupKey(kind, collapseID, botID, target string, alert APSAlert) string {
	h := sha256.New()
	for _, part := range []string{
		strings.TrimSpace(kind),
		strings.TrimSpace(collapseID),
		strings.TrimSpace(botID),
		strings.TrimSpace(target),
		strings.TrimSpace(alert.Title),
		strings.TrimSpace(alert.Subtitle),
		strings.TrimSpace(alert.Body),
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func (m *Manager) handleTakeover(payload any) {
	var p struct {
		Items []struct {
			ID      string `json:"id"`
			Target  string `json:"target"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
			Reason  string `json:"reason"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}

	current := make(map[string]string, len(p.Items))
	for _, item := range p.Items {
		target := strings.TrimSpace(item.Target)
		if target == "" {
			target = "local"
		}
		current[target] = item.ID

		m.mu.Lock()
		prevID := m.activeTakeover[target]
		m.activeTakeover[target] = item.ID
		m.mu.Unlock()

		if prevID != item.ID {
			reason := compactPreview(item.Reason, 160)
			if reason == "" {
				reason = "Manual action required"
			}
			botID := strings.TrimSpace(item.BotID)
			deepLink := "pebble://desktop?target=" + url.QueryEscape(target)
			if botID != "" {
				deepLink += "&bot=" + url.QueryEscape(botID)
			}
			m.pushAlert(APSAlert{
				Title:    "Remote desktop takeover needed",
				Subtitle: compactPreview(target, 64),
				Body:     reason,
			}, "time-sensitive", "takeover-"+target, deepLink, botID, target, "takeover")

			now := time.Now()
			m.pushDesktopActivity("desktop:"+target, target, botID, "start", LiveActivityContentState{
				Phase:          "takeover",
				StatusText:     "Waiting for takeover",
				StartedAt:      float64(now.UnixMilli()) / 1000.0,
				TakeoverReason: reason,
				BotID:          botID,
			})
		}
	}

	m.mu.Lock()
	var cleared []string
	for target := range m.activeTakeover {
		if _, ok := current[target]; !ok {
			cleared = append(cleared, target)
			delete(m.activeTakeover, target)
		}
	}
	m.mu.Unlock()

	for _, target := range cleared {
		now := time.Now()
		m.pushDesktopActivity("desktop:"+target, target, "", "end", LiveActivityContentState{
			Phase:      "completed",
			StatusText: "Takeover completed",
			StartedAt:  float64(now.UnixMilli()) / 1000.0,
			Summary:    "Automation resumed",
		})
	}
}

func (m *Manager) handleQuestions(payload any) {
	var p struct {
		Items []struct {
			ID      string `json:"id"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
			Title   string `json:"title"`
			Prompt  string `json:"prompt"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	current := make(map[string]bool, len(p.Items))
	for _, item := range p.Items {
		current[item.ID] = true
		m.mu.Lock()
		seen := m.knownQuestions[item.ID]
		m.knownQuestions[item.ID] = true
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(item.BotID, item.BotName).Name
		if name == "" {
			name = "Bot"
		}
		body := compactPreview(item.Title, 120)
		if body == "" {
			body = compactPreview(item.Prompt, 120)
		}
		if body == "" {
			body = "Waiting for your reply"
		}
		m.pushAlert(APSAlert{
			Title: name + " is waiting for a reply",
			Body:  body,
		}, "active", "question-"+item.BotID, "pebble://bot/"+url.PathEscape(item.BotID), item.BotID, "", "question")
	}

	m.mu.Lock()
	for id := range m.knownQuestions {
		if !current[id] {
			delete(m.knownQuestions, id)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) handleSecrets(payload any) {
	var p struct {
		Items []struct {
			ID      string `json:"id"`
			BotID   string `json:"botId"`
			BotName string `json:"botName"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	current := make(map[string]bool, len(p.Items))
	for _, item := range p.Items {
		current[item.ID] = true
		m.mu.Lock()
		seen := m.knownSecrets[item.ID]
		m.knownSecrets[item.ID] = true
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(item.BotID, item.BotName).Name
		if name == "" {
			name = "Bot"
		}
		m.pushAlert(APSAlert{
			Title: name + " is waiting for input",
			Body:  "Input required",
		}, "active", "secret-"+item.BotID, "pebble://bot/"+url.PathEscape(item.BotID), item.BotID, "", "secret")
	}

	m.mu.Lock()
	for id := range m.knownSecrets {
		if !current[id] {
			delete(m.knownSecrets, id)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) handleApprovals(payload any) {
	var p struct {
		Items []struct {
			ID       string `json:"id"`
			BotID    string `json:"botId"`
			BotName  string `json:"botName"`
			ToolName string `json:"toolName"`
			Title    string `json:"title"`
			Summary  string `json:"summary"`
		} `json:"items"`
	}
	if !decodePayload(payload, &p) {
		return
	}
	currentIDs := make(map[string]bool, len(p.Items))
	currentBots := make(map[string]bool)
	for _, item := range p.Items {
		currentIDs[item.ID] = true
		if item.BotID != "" {
			currentBots[item.BotID] = true
		}

		m.mu.Lock()
		seen := m.knownApprovals[item.ID]
		m.knownApprovals[item.ID] = true
		run := m.botRuns[item.BotID]
		var startedAt time.Time
		var steps int
		var queued int
		if run != nil {
			startedAt = run.StartedAt
			steps = run.StepCount
			queued = run.Queued
		}
		m.mu.Unlock()
		if seen {
			continue
		}
		name := m.resolveBotProfile(item.BotID, item.BotName).Name
		if name == "" {
			name = "Bot"
		}
		label := compactPreview(item.ToolName, 64)
		if label == "" {
			label = compactPreview(item.Title, 64)
		}
		summary := compactPreview(item.Summary, 100)
		body := label
		if summary != "" {
			if body != "" {
				body += ": " + summary
			} else {
				body = summary
			}
		}
		if body == "" {
			body = "Approval required to run action"
		}

		m.pushAlert(APSAlert{
			Title: name + " needs approval",
			Body:  body,
		}, "time-sensitive", "approval-"+item.BotID, "pebble://bot/"+url.PathEscape(item.BotID), item.BotID, "", "approval")

		if item.BotID != "" {
			if startedAt.IsZero() {
				startedAt = m.now()
			}
			m.mu.Lock()
			m.activeApprovalBots[item.BotID] = true
			m.approvalSummary[item.BotID] = body
			if run := m.botRuns[item.BotID]; run == nil || !run.Busy {
				m.botRuns[item.BotID] = &botRunState{
					BotID:     item.BotID,
					BotName:   name,
					StartedAt: startedAt,
					StepCount: steps,
					Queued:    queued,
					MainBusy:  true,
					Busy:      true,
				}
			}
			m.mu.Unlock()
			m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
		}
	}

	var restoredAny bool
	m.mu.Lock()
	for id := range m.knownApprovals {
		if !currentIDs[id] {
			delete(m.knownApprovals, id)
		}
	}
	for botID := range m.activeApprovalBots {
		if !currentBots[botID] {
			delete(m.activeApprovalBots, botID)
			delete(m.approvalSummary, botID)
			if run := m.botRuns[botID]; run != nil && run.Busy {
				restoredAny = true
			}
		}
	}
	m.mu.Unlock()

	if restoredAny {
		m.syncUnifiedBotActivity(false, "", "", time.Time{}, 0, "")
	}
}

func senderSupportsPlatform(sender Sender, platform string) bool {
	if sender == nil {
		return false
	}
	if pf, ok := sender.(PlatformFilter); ok {
		return pf.SupportsPlatform(platform)
	}
	if strings.EqualFold(sender.Mode(), "direct") {
		return isApplePlatform(platform)
	}
	return true
}

func (m *Manager) pushAlert(alert APSAlert, level, collapseID, deepLink, botID, target, kind string) {
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	if !m.shouldDispatch(parentCtx) {
		return
	}
	if !m.claimAlertDedup(parentCtx, buildAlertDedupKey(kind, collapseID, botID, target, alert), alertDedupWindow) {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	defaultBadge := 1
	payload := APNSPayload{
		APS: APSBody{
			Alert:             &alert,
			Badge:             &defaultBadge,
			Sound:             "default",
			InterruptionLevel: level,
			MutableContent:    1,
		},
		DeepLink: deepLink,
		BotID:    botID,
		Target:   target,
		Kind:     kind,
	}
	if cleanBotID := strings.TrimSpace(botID); cleanBotID != "" {
		prof := m.resolveBotProfile(cleanBotID, "")
		payload.APS.ThreadID = "bot-" + cleanBotID
		payload.BotID = cleanBotID
		payload.BotName = prof.Name
		payload.BotAvatar = prof.Avatar
		payload.BotColor = prof.Color
	}
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.PushToken == "" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		err := m.sender.Send(ctx, SendRequest{
			Platform:   d.Platform,
			Env:        d.Env,
			BundleID:   d.BundleID,
			PushType:   PushTypeAlert,
			Token:      d.PushToken,
			Priority:   10,
			CollapseID: collapseID,
			Payload:    payload,
		})
		cancel()
		if errors.Is(err, ErrInvalidToken) && parentCtx.Err() == nil {
			_ = m.store.ClearInvalidPushToken(d.DeviceID, "push", "", d.PushToken)
		}
	}
}

func (m *Manager) pushDesktopActivity(activityKey, target, botID, event string, stateVal LiveActivityContentState) {
	m.pushLiveActivity(activityKey, LiveActivityAttributes{
		Kind:   "desktop",
		BotID:  botID,
		Target: target,
	}, event, stateVal)
}

func (m *Manager) sendSingleLiveActivity(
	parentCtx context.Context,
	d state.PushDevice,
	sendEvent string,
	token string,
	tokenField string,
	activityKey string,
	attrs LiveActivityAttributes,
	stateVal LiveActivityContentState,
	nowUnix int64,
	dismissDate int64,
) error {
	if !m.shouldDispatch(parentCtx) {
		return nil
	}
	aps := APSBody{
		Event:        sendEvent,
		ContentState: &stateVal,
		Timestamp:    nowUnix,
	}
	if sendEvent == "start" {
		aps.AttributesType = "PebbleActivityAttributes"
		aps.Attributes = &attrs
	}
	if sendEvent == "end" && dismissDate > 0 {
		aps.DismissalDate = dismissDate
	}

	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	err := m.sender.Send(ctx, SendRequest{
		Platform: d.Platform,
		Env:      d.Env,
		BundleID: d.BundleID,
		PushType: PushTypeLiveActivity,
		Token:    token,
		Priority: 10,
		Payload: APNSPayload{
			APS:    aps,
			BotID:  attrs.BotID,
			Target: attrs.Target,
			Kind:   attrs.Kind,
		},
	})
	cancel()
	if errors.Is(err, ErrInvalidToken) && parentCtx.Err() == nil {
		_ = m.store.ClearInvalidPushToken(d.DeviceID, tokenField, activityKey, token)
	}
	return err
}

func (m *Manager) pushLiveActivity(activityKey string, attrs LiveActivityAttributes, event string, stateVal LiveActivityContentState) {
	parentCtx := m.parentContext()
	if parentCtx.Err() != nil || m.store == nil || m.sender == nil {
		return
	}
	devices, err := m.store.ListPushDevices()
	if err != nil {
		return
	}
	nowUnix := m.now().Unix()
	for _, d := range devices {
		if parentCtx.Err() != nil {
			return
		}
		if !d.Enabled || d.Platform != "ios" || !senderSupportsPlatform(m.sender, d.Platform) {
			continue
		}
		actToken := strings.TrimSpace(d.ActivityTokens[activityKey])
		sendEvent := event
		token := actToken
		tokenField := "activity"

		if token != "" {
			if sendEvent == "start" {
				sendEvent = "update"
			}
		} else {
			if event != "start" || strings.TrimSpace(d.LiveActivityStartToken) == "" {
				continue
			}
			sendEvent = "start"
			token = d.LiveActivityStartToken
			tokenField = "start"
		}

		dismissDate := int64(0)
		if sendEvent == "end" {
			dismissDate = nowUnix + dismissAfterSeconds
		}
		err := m.sendSingleLiveActivity(parentCtx, d, sendEvent, token, tokenField, activityKey, attrs, stateVal, nowUnix, dismissDate)
		if errors.Is(err, ErrInvalidToken) && tokenField == "activity" && event == "start" && strings.TrimSpace(d.LiveActivityStartToken) != "" && parentCtx.Err() == nil {
			_ = m.sendSingleLiveActivity(parentCtx, d, "start", d.LiveActivityStartToken, "start", activityKey, attrs, stateVal, nowUnix, 0)
		}
		if sendEvent == "end" && tokenField == "activity" && parentCtx.Err() == nil {
			_ = m.store.ClearInvalidPushToken(d.DeviceID, "activity", activityKey, token)
		}
	}
}

func decodePayload(v any, dst any) bool {
	if v == nil {
		return false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}
