package hub

import (
	"bot-hub/internal/state"
	"strings"
)

// isUserFacingTurn reports whether a turn is user-facing and therefore governed
// by the single unified delivery policy (decideUserFacingDelivery).
//
// Covered user-facing turns:
//   - Direct user chat turns (web/mobile/cli/apple/android/desktop_task/etc.)
//   - User-steered turns (steeredByUser)
//   - Interactive resumptions (card:*, system:secret, system:takeover, terminal:*)
//   - Background & scheduled wakes (task/task:*, ripple/ripple:*, routine/routine:*,
//     schedule/schedule:*, cron/cron:*, watch/watch:*, system/system:* including
//     system:wakeup, system:cluster_rejoin, system:node_offline, system:wait_escalation)
//   - User-facing cross-bot handoffs (FromBotID != "" && NotifyUser)
//
// Excluded non-user-facing turns (remain quiet in user chat unless an outbound
// tool is explicitly invoked):
//   - Pure internal peer-to-peer cross-bot turns (FromBotID != "" && !NotifyUser,
//     including bot:*, bot_reply:*, peer:*)
//   - Machine-to-machine HTTP webhooks (Source == "webhook")
//   - Synthetic internal compaction & memory maintenance turns
//     (auto_compact / pebble_compact / memory_dream / memory_flush)
func isUserFacingTurn(opts SendOptions, steeredByUser bool, steeredNotifyUser ...bool) bool {
	if isCompactSource(opts) {
		return false
	}
	if steeredByUser {
		return true
	}
	for _, notify := range steeredNotifyUser {
		if notify {
			return true
		}
	}
	if opts.FromBotID != "" {
		return opts.NotifyUser
	}
	src := strings.ToLower(strings.TrimSpace(opts.Source))
	if src == "webhook" || hasSourceKind(src, "bot") || hasSourceKind(src, "bot_reply") || hasSourceKind(src, "peer") || src == "memory_dream" || src == "memory_flush" {
		return false
	}
	return true
}

// isUserOutboundToolName reports whether toolName matches one of Pebble's
// user-facing outbound tools (send_message, send_card, request_secret,
// request_takeover) under any harness or MCP naming convention.
func isUserOutboundToolName(toolName string) bool {
	for _, base := range []string{"send_message", "send_card", "request_secret", "request_takeover"} {
		if matchesToolBaseName(toolName, base) {
			return true
		}
	}
	return false
}

// hasCrossBotDelegationTool reports whether the turn delegated user follow-up
// to an async child task/ripple (only consulted for cross-bot NotifyUser turns
// so an internal peer acknowledgment back to the caller bot is not leaked to
// user chat).
func hasCrossBotDelegationTool(tools []string) bool {
	for _, t := range tools {
		for _, base := range []string{"task_spawn", "desktop_task", "ripple_start"} {
			if matchesToolBaseName(t, base) {
				return true
			}
		}
	}
	return false
}

// hasStallInterventionTool reports whether a stall-check turn performed an
// active intervention (cancel, steer, spawn, reschedule, etc.) rather than a
// passive inspection + keep-waiting allow.
func hasStallInterventionTool(tools []string) bool {
	for _, t := range tools {
		for _, base := range []string{
			"task_cancel", "task_send", "task_spawn", "task_redispatch",
			"task_update", "desktop_task", "ripple_start", "wakeup_schedule",
		} {
			if matchesToolBaseName(t, base) {
				return true
			}
		}
	}
	return false
}

type userFacingDeliveryAction int

const (
	deliveryActionDeliverAssistant userFacingDeliveryAction = iota
	deliveryActionSilent
	deliveryActionEmptyNoResponseNotice
)

type userFacingDeliveryInput struct {
	RawText               string
	LiveSnap              *LiveTurnStatus
	DirectUserTurn        bool
	IsCrossBot            bool
	IsSlashCmd            bool
	HasSentMessage        bool
	HasUserOutbound       bool
	HasWorkAfterOutbound  bool
	SentTexts             []string
	AgentReplyTools       []string
	DelegatedToAsyncChild bool
	SilentStallAllow      bool
}

type userFacingDeliveryDecision struct {
	Action                 userFacingDeliveryAction
	FinalText              string
	ProcessTrace           string
	NextSteps              *state.NextStepCard
	NormalizedResText      string
	RecordInternalAudit    bool
	SuppressedLeakedTag    bool
	DuplicateOfOutbound    bool
	BackfillTurnMetaOnLast bool
	ForcePushAlert         bool
}

// decideUserFacingDelivery is the single unified delivery policy shared across
// all user-facing turns (direct chat, user-steered turns, background task/desktop
// wakes, deferred wakeups, ripple coordinator wakes, routine notify wakes, and
// user-facing cross-bot handoffs):
//
//  1. Explicit NO_REPLY or empty/whitespace text -> remain silent (no visible
//     assistant message; direct user turns with no outbound and no response
//     keep the "No response returned." system hint).
//  2. If a user-facing outbound tool (send_message / send_card / request_secret /
//     request_takeover) was called and NO other tool ran after the last outbound
//     call -> final delivery is already complete; suppress trailing chatter.
//  3. Otherwise (no outbound tool called, OR another tool ran after the last
//     outbound call producing a new substantive final reply) -> deliver the
//     final non-NO_REPLY reply as a visible assistant message (with forced push
//     alert on non-direct user-facing wakes/handoffs).
func decideUserFacingDelivery(in userFacingDeliveryInput) userFacingDeliveryDecision {
	trimmed := strings.TrimSpace(in.RawText)
	quietMarker := isNoReplyMarker(trimmed)

	if in.DelegatedToAsyncChild {
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			RecordInternalAudit:    trimmed != "" && !in.IsCrossBot,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	if in.SilentStallAllow && !in.DirectUserTurn && !in.HasUserOutbound {
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			RecordInternalAudit:    trimmed != "" && !in.IsCrossBot,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	if trimmed == "" {
		if !in.HasUserOutbound && in.DirectUserTurn && !in.IsSlashCmd {
			return userFacingDeliveryDecision{
				Action: deliveryActionEmptyNoResponseNotice,
			}
		}
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	isDupOfSent := func(s string) bool {
		if s == "" || isNoReplyMarker(s) {
			return false
		}
		for _, st := range in.SentTexts {
			if st == s {
				return true
			}
		}
		return false
	}

	dupRaw := isDupOfSent(trimmed)
	if in.HasUserOutbound {
		if !in.HasWorkAfterOutbound || quietMarker || dupRaw {
			return userFacingDeliveryDecision{
				Action:                 deliveryActionSilent,
				RecordInternalAudit:    !in.IsCrossBot && (quietMarker || !dupRaw),
				DuplicateOfOutbound:    dupRaw,
				BackfillTurnMetaOnLast: in.HasSentMessage,
			}
		}
	}

	finalText, processTrace := in.LiveSnap.finalizeTurnTexts(in.RawText)
	finalText = strings.TrimSpace(finalText)

	if finalText == "" || isNoReplyMarker(finalText) {
		if !in.HasUserOutbound && in.DirectUserTurn && !in.IsSlashCmd && (len(in.AgentReplyTools) > 0 || processTrace != "") {
			return userFacingDeliveryDecision{
				Action:              deliveryActionEmptyNoResponseNotice,
				ProcessTrace:        processTrace,
				RecordInternalAudit: true,
			}
		}
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			RecordInternalAudit:    !in.IsCrossBot,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	if in.HasUserOutbound && isDupOfSent(finalText) {
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			DuplicateOfOutbound:    true,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	if IsLeakedControlTagFragment(trimmed) || IsLeakedControlTagFragment(finalText) {
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			RecordInternalAudit:    !in.IsCrossBot,
			SuppressedLeakedTag:    true,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	var nextSteps *state.NextStepCard
	if !in.IsSlashCmd {
		finalText, nextSteps = extractNextStepCard(finalText)
		if processTrace != "" {
			processTrace, _ = extractNextStepCard(processTrace)
		}
	}
	if strings.TrimSpace(finalText) == "" && nextSteps == nil {
		return userFacingDeliveryDecision{
			Action:                 deliveryActionSilent,
			RecordInternalAudit:    !in.IsCrossBot,
			BackfillTurnMetaOnLast: in.HasSentMessage,
		}
	}

	normalizedResText := ""
	if quietMarker || nextSteps != nil {
		normalizedResText = finalText
	}
	return userFacingDeliveryDecision{
		Action:            deliveryActionDeliverAssistant,
		FinalText:         finalText,
		ProcessTrace:      processTrace,
		NextSteps:         nextSteps,
		NormalizedResText: normalizedResText,
		ForcePushAlert:    !in.DirectUserTurn,
	}
}
