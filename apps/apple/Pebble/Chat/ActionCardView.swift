import SwiftUI
struct ActionCardView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; var card: ChatCard; var botId: String = ""; var inSidebar: Bool = false; @State private var selectedOpt: String = ""; @State private var draftValues: [String: JSONValue] = [:]; @State private var submittingActionID: String? = nil; @State private var submittingItemKey: String? = nil; @State private var localError: String = ""; @State private var itemErrors: [String: String] = [:]; @State private var selectSeq: Int = 0; @State private var confirmSeq: Int = 0; @State private var errorSeq: Int = 0
    private var effectiveItems: [ChatCardItem] {
        if let explicit = card.items, !explicit.isEmpty { return explicit }
        if card.code == "dream_global_rule" && card.status != "confirmed" && card.status != "dismissed",
           let opts = card.options, !opts.isEmpty {
            return opts.map { opt in
                let projectId = (opt.badge ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                var acts: [ChatCardAction] = []
                if !projectId.isEmpty {
                    acts.append(ChatCardAction(id: "demote", label: "Keep in project only", style: "secondary", kind: "memory_demote_to_project"))
                }
                acts.append(ChatCardAction(id: "revert", label: "Revert", style: "danger", kind: "memory_revert_global"))
                return ChatCardItem(
                    id: opt.id,
                    title: opt.label,
                    description: opt.description,
                    badge: projectId.isEmpty ? nil : projectId,
                    actions: acts,
                    status: "pending"
                )
            }
        }
        return []
    }
    private var hasItems: Bool { !effectiveItems.isEmpty }
    private var options: [ChatCardOption] { hasItems ? [] : (card.options ?? []) }
    private var fields: [ChatCardField] { card.fields ?? [] }
    private var settingsItems: [ChatCardSetting] { card.settings ?? [] }
    private var actions: [ChatCardAction] { hasItems ? [] : (card.actions ?? []) }
    private var isSettingsCard: Bool { card.kind == "settings" || !settingsItems.isEmpty }
    private var isVaultAutoReused: Bool { card.kind == "secret_receipt" && card.code == "vault_auto_reused" }
    private var isVaultSaveProposal: Bool { card.code == "vault_save_proposal" || card.code == "vault_save_overwrite" }
    private var isVaultSaveOverwrite: Bool { card.code == "vault_save_overwrite" }
    private var isTakeoverProgress: Bool { card.code == "takeover_progress" }
    private var isTaskSystemCard: Bool { ActionCardTerminalLogic.isTaskSystemCard(card) }
    private var takeoverOpenAction: ChatCardAction? { actions.first(where: { $0.kind == "takeover_open_desktop" }) }
    private var effectiveSelectedOpt: String { if !selectedOpt.isEmpty { return selectedOpt }; if let explicit = card.selectedOption, !explicit.isEmpty { return explicit }; return options.first?.id ?? "" }
    private var isTerminal: Bool {
        if hasItems { return false }
        if card.status == "confirmed" || card.status == "dismissed" { return true }
        if isTakeoverProgress {
            switch card.status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "resolved", "revoked", "superseded", "cancelled", "canceled": return true
            default: return false
            }
        }
        return false
    }
    private var effectiveError: String { if !localError.isEmpty { return localError }; if !hasItems && card.status == "failed" { return card.errorText ?? "" }; return "" }
    private var hasDreamDemoteAction: Bool {
        if hasItems {
            return effectiveItems.contains { item in
                if (item.actions ?? []).contains(where: { $0.kind == "memory_demote_to_project" }) { return true }
                return !(item.badge ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            }
        }
        return (card.actions ?? []).contains(where: { $0.kind == "memory_demote_to_project" })
    }
    private func isItemResolved(_ item: ChatCardItem) -> Bool {
        item.status == "confirmed" || item.status == "dismissed"
    }
    private func resolvedItemStatusLabel(_ item: ChatCardItem) -> String {
        let kind = (item.resolvedActionKind ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let actionId = (item.resolvedActionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if kind == "memory_revert_global" || actionId == "revert" {
            return hub.t("cardDreamGlobalRuleStatusReverted")
        }
        if kind == "memory_demote_to_project" || actionId == "demote" {
            return hub.t("cardDreamGlobalRuleStatusDemoted")
        }
        if let lbl = item.resolvedLabel?.trimmingCharacters(in: .whitespacesAndNewlines), !lbl.isEmpty {
            return lbl
        }
        return hub.t(item.status == "dismissed" ? "cardStatusDismissed" : "cardStatusConfirmed")
    }
    private func matchedTakeoverContext(for act: ChatCardAction) -> (takeover: TakeoverRequest?, task: BotTask?, effectiveBotId: String?) {
        let payload = act.payload
        let takeoverId = payload?["takeoverId"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let payloadTaskId = payload?["taskId"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let taskId = !payloadTaskId.isEmpty ? payloadTaskId : (card.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let payloadBotId = payload?["botId"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let effectiveBotId = !payloadBotId.isEmpty ? payloadBotId : (botId.isEmpty ? nil : botId)
        let matchedTakeover: TakeoverRequest? = {
            if !takeoverId.isEmpty, let byId = hub.takeovers.first(where: { $0.id == takeoverId }) { return byId }
            if !taskId.isEmpty, let byTask = hub.takeovers.first(where: { $0.taskId == taskId }) { return byTask }
            return nil
        }()
        let matchedTask: BotTask? = {
            guard !taskId.isEmpty else { return nil }
            if let bid = effectiveBotId, let tk = hub.task(for: taskId, botId: bid) { return tk }
            for bid in hub.tasks.keys where bid != effectiveBotId {
                if let tk = hub.task(for: taskId, botId: bid) { return tk }
            }
            return nil
        }()
        return (matchedTakeover, matchedTask, effectiveBotId)
    }
    private var takeoverDeviceLabel: String {
        if let fieldDev = fields.first(where: { $0.label.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare("Device") == .orderedSame })?.value.trimmingCharacters(in: .whitespacesAndNewlines), !fieldDev.isEmpty {
            return fieldDev
        }
        if let rawBadge = card.badge?.trimmingCharacters(in: .whitespacesAndNewlines), !rawBadge.isEmpty {
            let localizedBadge = hub.t("cardTakeoverBadge")
            if rawBadge.caseInsensitiveCompare("Takeover") != .orderedSame && rawBadge != localizedBadge {
                if rawBadge.lowercased().hasPrefix("takeover · ") {
                    let rest = String(rawBadge.dropFirst("takeover · ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !rest.isEmpty { return rest }
                }
                return rawBadge
            }
        }
        if let openAct = takeoverOpenAction {
            let ctx = matchedTakeoverContext(for: openAct)
            return StageStateOps.resolveTakeoverPayloadDeviceName(
                payload: openAct.payload,
                takeover: ctx.takeover,
                task: ctx.task,
                desktopTargets: hub.desktopTargets,
                nodes: hub.nodes,
                selfDeviceName: hub.selfDeviceDisplayName,
                selfHostId: hub.serverInfo?.hostId ?? ""
            )
        }
        return ""
    }
    private var sysCardCopy: (badge: String?, title: String, description: String?, isWarn: Bool) {
        switch card.code {
        case "vault_save_proposal":
            return (hub.t("cardVaultSaveBadge"), hub.t("cardVaultSaveTitle"), card.description, false)
        case "vault_save_overwrite":
            return (hub.t("cardVaultOverwriteBadge"), hub.t("cardVaultOverwriteTitle"), card.description, true)
        case "task_stalled":
            return (hub.t("cardTaskStalledBadge"), hub.t("cardTaskStalledTitle"), hub.t("cardTaskStalledDesc"), true)
        case "task_recovery_confirm":
            return (hub.t("cardTaskRecoveryConfirmBadge"), hub.t("cardTaskRecoveryConfirmTitle"), hub.t("cardTaskRecoveryConfirmDesc"), true)
        case "task_recovery_offline":
            return (hub.t("cardTaskRecoveryOfflineBadge"), hub.t("cardTaskRecoveryOfflineTitle"), hub.t("cardTaskRecoveryOfflineDesc"), true)
        case "stale_schedule_confirm":
            return (hub.t("cardStaleScheduleBadge"), hub.t("cardStaleScheduleTitle"), hub.t("cardStaleScheduleDesc"), true)
        case "stale_wakeup_confirm":
            return (hub.t("cardStaleWakeupBadge"), hub.t("cardStaleWakeupTitle"), hub.t("cardStaleWakeupDesc"), true)
        case "dream_global_rule":
            return (hub.t("cardDreamGlobalRuleBadge"), hub.t("cardDreamGlobalRuleTitle"), hub.t(hasDreamDemoteAction ? "cardDreamGlobalRuleDesc" : "cardDreamGlobalRuleDescRevertOnly"), false)
        case "takeover_progress":
            let dev = takeoverDeviceLabel
            let badge = dev.isEmpty ? hub.t("cardTakeoverBadge") : "\(hub.t("cardTakeoverBadge")) · \(dev)"
            return (badge, hub.t("cardTakeoverTitle"), card.description, true)
        default:
            let rawBadge = card.badge?.trimmingCharacters(in: .whitespacesAndNewlines)
            return ((rawBadge?.isEmpty == false) ? rawBadge : nil, card.title, card.description, false)
        }
    }
    private var explicitBadge: String? { sysCardCopy.badge }
    private var displayTitle: String { sysCardCopy.title }
    private var displayDescription: String? { sysCardCopy.description }
    private func eyebrowText(badge: String?) -> String? {
        let alias = (card.taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let taskField = fields.first(where: { $0.label.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare("Task") == .orderedSame })
        var origin = ""
        if !alias.isEmpty {
            let atAlias = "@\(alias)"
            if taskField == nil || taskField!.value.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare(atAlias) != .orderedSame {
                origin = atAlias
            }
        } else if taskField == nil {
            origin = (card.taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let parts = [origin.isEmpty ? nil : origin, badge].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
    private var matchedTaskFallbackTitle: String? {
        let tid = (card.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tid.isEmpty else { return nil }
        if !botId.isEmpty, let tk = hub.task(for: tid, botId: botId) {
            return tk.displayTitle
        }
        for bid in hub.tasks.keys where bid != botId {
            if let tk = hub.task(for: tid, botId: bid) { return tk.displayTitle }
        }
        return nil
    }
    private var resolvedTaskAttribution: String? {
        ActionCardTerminalLogic.resolveTaskAttribution(for: card, fallbackTaskTitle: matchedTaskFallbackTitle)
    }
    private var vaultAutoReceiptText: String {
        let summary = (card.resultSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let vaultName = summary.isEmpty ? card.title.trimmingCharacters(in: .whitespacesAndNewlines) : summary
        return hub.t("secretReceiptVaultAuto", ["name": vaultName])
    }
    private var accessibilityCardLabel: String {
        if isVaultAutoReused { return vaultAutoReceiptText }
        if isTaskSystemCard {
            if let taskName = resolvedTaskAttribution, !taskName.isEmpty {
                return "\(displayTitle), \(taskName)"
            }
            return displayTitle
        }
        if isTakeoverProgress || isVaultSaveProposal { return displayTitle }
        return card.title
    }
    private func terminalLeadingIcon(_ tone: ActionCardTerminalTone) -> String {
        switch tone {
        case .positive: return "checkmark"
        case .danger: return "exclamationmark.triangle.fill"
        case .neutral: return "minus"
        }
    }
    private func terminalStatusColor(_ tone: ActionCardTerminalTone) -> Color {
        switch tone {
        case .positive: return p.sageInk
        case .danger: return p.pinkInk
        case .neutral: return p.mute
        }
    }
    private var resolvedTerminalState: ActionCardTerminalState {
        if isVaultSaveProposal {
            let st = vaultSaveTerminalStatus
            return ActionCardTerminalState(key: st.key, tone: st.positive ? .positive : .neutral)
        }
        if isTakeoverProgress {
            let st = takeoverTerminalStatus
            return ActionCardTerminalState(key: st.key, tone: st.positive ? .positive : .neutral)
        }
        if let taskState = ActionCardTerminalLogic.resolveTaskCardTerminalState(card) {
            return taskState
        }
        if card.status == "confirmed" {
            return ActionCardTerminalState(key: isSettingsCard ? "cardStatusApplied" : "cardStatusConfirmed", tone: .positive)
        }
        return ActionCardTerminalState(key: "cardStatusDismissed", tone: .neutral)
    }
    private var vaultSaveTerminalStatus: (key: String, positive: Bool) {
        let actionId = (card.resolvedActionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch actionId {
        case "updated":
            return ("cardVaultStatusUpdated", true)
        case "saved":
            return ("cardVaultStatusSaved", true)
        case "rejected":
            return ("cardVaultStatusRejected", false)
        case "expired":
            return ("cardVaultStatusExpired", false)
        case "cancelled":
            return ("cardVaultStatusCancelled", false)
        default:
            if card.status == "confirmed" {
                return (isVaultSaveOverwrite ? "cardVaultStatusUpdated" : "cardVaultStatusSaved", true)
            }
            return ("cardVaultStatusRejected", false)
        }
    }
    private var takeoverTerminalStatus: (key: String, positive: Bool) {
        let actionId = (card.resolvedActionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let status = card.status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        for candidate in [actionId, status] where !candidate.isEmpty {
            switch candidate {
            case "resolved", "resume", "resumed":
                return ("cardTakeoverResolved", true)
            case "revoked":
                return ("cardTakeoverRevoked", false)
            case "superseded":
                return ("cardTakeoverSuperseded", false)
            case "cancelled", "canceled", "cancel":
                return ("cardTakeoverCancelled", false)
            default:
                continue
            }
        }
        return status == "confirmed" ? ("cardTakeoverResolved", true) : ("cardTakeoverCancelled", false)
    }
    private var botPalette: BotPalette { let idx = hub.botIndex(for: botId) ?? 0; let botObj = hub.bot(for: botId); return p.bot(botId, idx, custom: botObj?.color) }
    private var terminalDetail: String? {
        if isVaultSaveProposal {
            let summary = (card.resultSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !summary.isEmpty { return summary }
            let fallback = card.title.trimmingCharacters(in: .whitespacesAndNewlines)
            return fallback.isEmpty ? nil : fallback
        }
        if isTakeoverProgress {
            let summary = (card.resultSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !summary.isEmpty { return summary }
            let desc = (card.description ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return desc.isEmpty ? nil : desc
        }
        if isTaskSystemCard {
            return ActionCardTerminalLogic.resolveTaskCardTerminalDetail(
                card,
                statusKey: resolvedTerminalState.key,
                translate: { key, vars in hub.t(key, vars) }
            )
        }
        guard card.status == "confirmed" else { return nil }
        if !settingsItems.isEmpty { let formatted = formatAppliedCardSettingsSummary(settingsItems, hub: hub, scopeLabel: resolveCardScopeLabel(card, hub: hub)); if !formatted.isEmpty { return formatted } }
        let raw = (card.resultSummary ?? card.resolvedLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return raw.isEmpty ? nil : raw
    }
    private func resolvedActionLabel(_ act: ChatCardAction) -> String {
        let lbl = act.label.trimmingCharacters(in: .whitespacesAndNewlines)
        if act.kind == "vault_save_approve" {
            let overwrite = act.payload?["overwrite"]?.boolValue == true || isVaultSaveOverwrite
            return hub.t(overwrite ? "cardVaultOverwriteApproveAction" : "cardVaultSaveApproveAction")
        }
        if act.kind == "vault_save_reject" { return hub.t("cardVaultSaveRejectAction") }
        if act.kind == "takeover_open_desktop" { return hub.t("cardTakeoverOpenAction") }
        if act.kind == "apply_settings" && lbl == "Apply" { return hub.t("cardApplyAction") }
        if act.kind == "dismiss" && lbl == "Dismiss" { return hub.t("cardDismissAction") }
        if act.kind == "task_keep_waiting" { return hub.t("taskActionKeepWaiting") }
        if act.kind == "task_cancel" { return hub.t("taskActionStop") }
        if act.kind == "task_redispatch" { return hub.t("taskActionRedispatch") }
        if act.kind == "task_resume" { return hub.t("taskActionResume") }
        if act.kind == "memory_revert_global" { return hub.t("cardActionRevertGlobalRule") }
        if act.kind == "memory_demote_to_project" { return hub.t("cardActionDemoteToProject") }
        if act.kind == "stale_wakeup_run" || act.kind == "stale_routine_run" { return hub.t("cardActionRunNow") }
        if act.kind == "stale_wakeup_cancel" || act.kind == "stale_routine_cancel" { return hub.t("cancel") }
        return lbl
    }
    private func resolvedFieldLabel(_ raw: String) -> String {
        guard let code = card.code, !code.isEmpty else { return raw }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if isVaultSaveProposal {
            switch trimmed {
            case "Item": return hub.t("cardFieldVaultItem")
            case "Type": return hub.t("cardFieldVaultKind")
            case "Source": return hub.t("cardFieldVaultSource")
            case "Existing item": return hub.t("cardFieldVaultTarget")
            case "Summary": return hub.t("cardFieldVaultSummary")
            default: break
            }
        }
        switch trimmed {
        case "Task": return hub.t("cardFieldTask")
        case "Silent": return hub.t("cardFieldSilent")
        case "Last action": return hub.t("cardFieldLastAction")
        case "Reason": return hub.t("cardFieldReason")
        case "Progress", "Summary": return hub.t("cardFieldProgress")
        case "Device": return hub.t("cardFieldDevice")
        case "App": return hub.t("cardFieldApp")
        case "Rule": return hub.t("cardFieldRule")
        case "Source": return hub.t("cardFieldSource")
        case "Project": return hub.t("cardFieldProject")
        default: return raw
        }
    }
    private func resolvedFieldValue(_ field: ChatCardField) -> String {
        guard isVaultSaveProposal, field.label.trimmingCharacters(in: .whitespacesAndNewlines) == "Type" else {
            return field.value
        }
        switch field.value.trimmingCharacters(in: .whitespacesAndNewlines) {
        case "website_login": return hub.t("cardVaultKindWebsiteLogin")
        case "api_env": return hub.t("cardVaultKindApiEnv")
        case "os_password": return hub.t("cardVaultKindOsPassword")
        case "ssh_key": return hub.t("cardVaultKindSshKey")
        case "personal_info": return hub.t("cardVaultKindPersonalInfo")
        default: return field.value
        }
    }
    var body: some View {
        let pal = botPalette
        let copy = sysCardCopy
        let cardEyebrow = eyebrowText(badge: copy.badge)
        let cardTitle = copy.title
        let cardDescription = copy.description
        let cardIsWarn = copy.isWarn
        let cardA11yLabel = accessibilityCardLabel
        Group {
            if isVaultAutoReused {
                let alias = (card.taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let origin = !alias.isEmpty ? "@\(alias)" : (card.taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                HStack(alignment: .firstTextBaseline, spacing: 7) {
                    Image(systemName: "key.fill")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .frame(width: 14)
                        .accessibilityHidden(true)
                    Text(vaultAutoReceiptText)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                    if !origin.isEmpty {
                        Text("· \(origin)")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
                .padding(.vertical, 3)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
            } else if card.kind == "secret_receipt" {
                let saved = card.resolvedActionId == "saved"
                let receiptKey: String = {
                    switch card.resolvedActionId { case "saved": return "secretReceiptSaved"; case "declined": return "secretReceiptDeclined"; case "takeover_requested": return "secretReceiptTakeover"; case "timed_out": return "secretReceiptTimedOut"; default: return "secretReceiptCancelled" }
                }()
                HStack(alignment: .firstTextBaseline, spacing: 7) {
                    Image(systemName: saved ? "checkmark" : "minus")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(saved ? p.sageInk : p.mute)
                        .frame(width: 14)
                        .accessibilityHidden(true)
                    Text(card.title)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                    if let badge = copy.badge {
                        Text("· \(badge)")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    Spacer(minLength: 6)
                    Text(hub.t(receiptKey))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(saved ? p.sageInk : p.mute)
                        .fixedSize()
                }
                .padding(.vertical, 3)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
            } else if isTerminal {
                let resolvedStatus = resolvedTerminalState
                let terminalEyebrow: String? = isTaskSystemCard
                    ? resolvedTaskAttribution
                    : ((isTakeoverProgress || isVaultSaveProposal) ? cardEyebrow : nil)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Image(systemName: terminalLeadingIcon(resolvedStatus.tone))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(terminalStatusColor(resolvedStatus.tone))
                            .frame(width: 14)
                            .accessibilityHidden(true)
                        Text(cardTitle)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        if let eyebrow = terminalEyebrow, !eyebrow.isEmpty {
                            Text("· \(eyebrow)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                        Spacer(minLength: 6)
                        Text(hub.t(resolvedStatus.key))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(terminalStatusColor(resolvedStatus.tone))
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    if let detail = terminalDetail {
                        Text(detail)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.leading, 21)
                    }
                }
                .padding(.vertical, 3)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
            } else {
                let isWarn = cardIsWarn
                let isFailed = card.status == "failed"
                let eyebrowLabel = cardEyebrow ?? (isFailed ? hub.t("cardStatusFailed") : nil)
                ChatL4CardContainer(inSidebar: inSidebar, warning: isWarn && !isTakeoverProgress) {
                    if let eyebrow = eyebrowLabel {
                        ChatL4Eyebrow(
                            text: eyebrow,
                            dotColor: isFailed && cardEyebrow == nil ? p.danger : (isWarn ? p.busy : p.mute),
                            textColor: isFailed && cardEyebrow == nil ? p.pinkInk : (isWarn ? p.busyInk : p.text2)
                        ) {
                            if isFailed && cardEyebrow != nil {
                                HStack(spacing: 4) {
                                    Circle().fill(p.danger).frame(width: 6, height: 6).accessibilityHidden(true)
                                    Text(hub.t("cardStatusFailed"))
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(p.pinkInk)
                                        .fixedSize()
                                }
                            }
                        }
                    }
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(cardTitle)
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(p.text)
                            .fixedSize(horizontal: false, vertical: true)
                        if isSettingsCard, let scopeLabel = resolveCardScopeLabel(card, hub: hub) {
                            Spacer(minLength: 4)
                            Tag(text: scopeLabel, bg: p.s2, fg: p.text2)
                        }
                    }
                    if isVaultSaveOverwrite {
                        HStack(alignment: .top, spacing: 6) {
                            Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.caption)).foregroundStyle(p.busyInk).accessibilityHidden(true)
                            Text(hub.t("cardVaultOverwriteWarning")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).fixedSize(horizontal: false, vertical: true)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 8)
                        .background(p.busy.opacity(p.dark ? 0.18 : 0.12), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.busy.opacity(0.45), lineWidth: 0.75))
                    }
                    if let desc = cardDescription, !desc.isEmpty {
                        Text(desc).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    }
                    if !fields.isEmpty {
                        VStack(spacing: 0) {
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            VStack(spacing: 4) {
                                ForEach(fields.indices, id: \.self) { idx in
                                    let field = fields[idx]
                                    let isTaskField = field.label.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare("Task") == .orderedSame
                                    HStack(alignment: .top, spacing: 12) {
                                        Text(resolvedFieldLabel(field.label)).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).fixedSize(horizontal: true, vertical: false)
                                        Spacer(minLength: 8)
                                        if isTaskField {
                                            Text(resolvedFieldValue(field)).font(field.mono == true ? AppFont.font(.caption, design: .monospaced) : AppFont.font(.caption)).foregroundStyle(field.mono == true ? p.text : p.text2).multilineTextAlignment(.trailing).lineLimit(2).truncationMode(.tail)
                                        } else {
                                            Text(resolvedFieldValue(field)).font(field.mono == true ? AppFont.font(.caption, design: .monospaced) : AppFont.font(.caption)).foregroundStyle(field.mono == true ? p.text : p.text2).multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                                        }
                                    }
                                }
                            }.padding(.vertical, 6)
                            Rectangle().fill(p.s2).frame(height: 0.5)
                        }.padding(.top, 2)
                    }
                    if !settingsItems.isEmpty {
                        ActionCardSettingsView(
                            items: settingsItems,
                            values: $draftValues,
                            disabled: submittingActionID != nil,
                            inSidebar: inSidebar,
                            accentColor: pal.accent,
                            onError: { localError = $0 },
                            onEdited: {
                                if !localError.isEmpty { localError = "" }
                            }
                        )
                    }
                    if hasItems {
                        cardItemsSection
                    }
                    if !options.isEmpty {
                        VStack(spacing: 2) {
                            ForEach(options) { opt in
                                let selected = effectiveSelectedOpt == opt.id
                                Button {
                                    selectedOpt = opt.id
                                    if !localError.isEmpty { localError = "" }
                                    selectSeq += 1
                                } label: {
                                    HStack(alignment: .top, spacing: 9) {
                                        ZStack {
                                            Circle().stroke(selected ? pal.ink : p.mute, lineWidth: 1.5).frame(width: 14, height: 14)
                                            if selected { Circle().fill(pal.ink).frame(width: 7, height: 7) }
                                        }.padding(.top, 3).accessibilityHidden(true)
                                        VStack(alignment: .leading, spacing: 2) {
                                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                                Text(opt.label).font(AppFont.font(.secondary, weight: selected ? .semibold : .medium)).foregroundStyle(p.text).multilineTextAlignment(.leading)
                                                if let b = opt.badge, !b.isEmpty { Text(b).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.sageInk) }
                                            }
                                            if let desc = opt.description, !desc.isEmpty { Text(desc).font(AppFont.font(.caption)).foregroundStyle(p.mute).multilineTextAlignment(.leading) }
                                        }
                                        Spacer(minLength: 0)
                                    }.padding(.horizontal, 10).padding(.vertical, 7).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).background(selected ? pal.soft : Color.clear, in: RoundedRectangle(cornerRadius: 10, style: .continuous)).contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                }.buttonStyle(PressStyle()).disabled(submittingActionID != nil).accessibilityAddTraits(selected ? .isSelected : [])
                            }
                        }
                    }
                    if !effectiveError.isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t("cardFailedPrefix") + effectiveError).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.pinkInk)
                            Text(hub.t("cardRetryHint")).font(AppFont.font(.caption)).foregroundStyle(p.pinkInk)
                        }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 10).padding(.vertical, 8).background(p.pink, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    if !actions.isEmpty {
                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 6) {
                                Spacer(minLength: 0)
                                actionButtons(pal: pal)
                            }
                            FlowLayout(spacing: 6) { actionButtons(pal: pal) }
                        }.padding(.top, 2)
                    }
                }
            }
        }.onAppear { if selectedOpt.isEmpty { selectedOpt = card.selectedOption ?? options.first?.id ?? "" }; if draftValues.isEmpty && !settingsItems.isEmpty { draftValues = buildInitialCardSettingValues(settingsItems) } }.onChange(of: card.id) { _, _ in selectedOpt = card.selectedOption ?? options.first?.id ?? ""; draftValues = buildInitialCardSettingValues(settingsItems); localError = ""; itemErrors = [:] }.onChange(of: card.selectedOption) { _, next in if let next, !next.isEmpty { selectedOpt = next } }.onChange(of: card.status) { _, _ in localError = "" }.sensoryFeedback(.selection, trigger: selectSeq).sensoryFeedback(.impact(weight: .light), trigger: confirmSeq).sensoryFeedback(.error, trigger: errorSeq).accessibilityElement(children: .contain).accessibilityLabel(cardA11yLabel)
    }
    @ViewBuilder private var cardItemsSection: some View {
        VStack(spacing: 6) {
            ForEach(effectiveItems) { item in
                cardItemRow(item)
            }
        }
    }
    @ViewBuilder private func cardItemRow(_ item: ChatCardItem) -> some View {
        let resolved = isItemResolved(item)
        let itemActs = item.actions ?? []
        let itemErr = itemErrors[item.id] ?? (item.status == "failed" ? (item.errorText ?? "") : "")
        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(item.title)
                    .font(AppFont.font(.secondary, weight: resolved ? .medium : .semibold))
                    .foregroundStyle(resolved ? p.mute : p.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 4)
                if resolved {
                    Text(resolvedItemStatusLabel(item))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 1)
                        .background(p.s2, in: Capsule())
                        .fixedSize()
                } else if let b = item.badge?.trimmingCharacters(in: .whitespacesAndNewlines), !b.isEmpty {
                    Text(b)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .padding(.horizontal, 7)
                        .padding(.vertical, 1)
                        .background(p.s2, in: Capsule())
                        .fixedSize()
                }
            }
            if let desc = item.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                Text(desc)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(resolved ? p.mute : p.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !itemErr.isEmpty {
                Text(hub.t("cardFailedPrefix") + itemErr)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.pinkInk)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 6)
                    .background(p.pink, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
            if !resolved && !itemActs.isEmpty {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 6) {
                        Spacer(minLength: 0)
                        itemActionButtons(item: item, itemActs: itemActs)
                    }
                    FlowLayout(spacing: 6) {
                        itemActionButtons(item: item, itemActs: itemActs)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 9)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(resolved ? p.s1.opacity(0.62) : p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
    @ViewBuilder private func itemActionButtons(item: ChatCardItem, itemActs: [ChatCardAction]) -> some View {
        let busy = submittingItemKey != nil
        ForEach(itemActs) { act in
            let thisBusy = submittingItemKey == "\(item.id)::\(act.id)"
            let label = thisBusy ? hub.t("cardSubmitting") : resolvedActionLabel(act)
            Button {
                triggerItemAction(item: item, action: act)
            } label: {
                Text(label)
                    .font(AppFont.font(.caption, weight: .medium))
                    .padding(.horizontal, 6)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
            }
            .buttonStyle(.borderless)
            .foregroundStyle(act.style == "danger" ? p.danger : p.text2)
            .disabled(busy)
        }
    }
    private func triggerItemAction(item: ChatCardItem, action act: ChatCardAction) {
        guard !isItemResolved(item), submittingItemKey == nil else { return }
        let key = "\(item.id)::\(act.id)"
        itemErrors.removeValue(forKey: item.id)
        submittingItemKey = key
        if act.kind != "dismiss" { confirmSeq += 1 }
        Task {
            defer { submittingItemKey = nil }
            do {
                try await hub.respondCard(cardID: card.id, actionID: act.id, itemID: item.id)
            } catch {
                if let hubErr = error as? HubError {
                    switch hubErr.code {
                    case "vault_proposal_expired":
                        itemErrors[item.id] = hub.t("cardVaultErrExpired")
                    case "vault_system_managed_protected":
                        itemErrors[item.id] = hub.t("cardVaultErrSystemProtected")
                    default:
                        itemErrors[item.id] = error.localizedDescription
                    }
                } else {
                    itemErrors[item.id] = error.localizedDescription
                }
                errorSeq += 1
            }
        }
    }
    @ViewBuilder private func actionButtons(pal: BotPalette) -> some View {
        let busy = submittingActionID != nil
        ForEach(actions) { act in
            let isThisBusy = submittingActionID == act.id; let label = isThisBusy ? hub.t("cardSubmitting") : resolvedActionLabel(act)
            if act.kind == "takeover_open_desktop" {
                Button(label) { triggerAction(act) }
                .buttonStyle(.borderedProminent).tint(p.busy).hubProminentForeground(disabled: busy, activeForeground: p.onBusy).controlSize(platformControlSize)
                .disabled(busy)
            } else {
                switch act.style {
                case "primary":
                    Button(label) { triggerAction(act) }
                    .buttonStyle(.borderedProminent).tint(pal.accent).hubProminentForeground(disabled: busy, activeForeground: pal.text).controlSize(platformControlSize)
                    .disabled(busy)
                case "danger": Button { triggerAction(act) } label: { Text(label).font(AppFont.font(.secondary, weight: .medium)).padding(.horizontal, 6).frame(minHeight: platformIsTouch ? platformMinHitTarget : 0) }.buttonStyle(.borderless).foregroundStyle(p.danger).disabled(busy)
                default: Button { triggerAction(act) } label: { Text(label).font(AppFont.font(.secondary, weight: .medium)).padding(.horizontal, 6).frame(minHeight: platformIsTouch ? platformMinHitTarget : 0) }.buttonStyle(.borderless).foregroundStyle(p.text2).disabled(busy)
                }
            }
        }
    }
    private func openTakeoverDesktop(for act: ChatCardAction) {
        let ctx = matchedTakeoverContext(for: act)
        let resolvedTarget = StageStateOps.resolveTakeoverActionTarget(
            payload: act.payload,
            takeover: ctx.takeover,
            task: ctx.task,
            desktopTargets: hub.desktopTargets,
            selfHostId: hub.serverInfo?.hostId ?? ""
        )
        router.openDesktop(resolvedTarget, botId: ctx.effectiveBotId)
    }
    private func triggerAction(_ act: ChatCardAction) {
        if act.kind == "takeover_open_desktop" {
            confirmSeq += 1
            openTakeoverDesktop(for: act)
            return
        }
        guard submittingActionID == nil else { return }
        localError = ""
        submittingActionID = act.id
        if act.kind != "dismiss" { confirmSeq += 1 }
        let chosenOpt = options.isEmpty ? nil : effectiveSelectedOpt
        let payloadValues: [String: JSONValue]? = (act.kind == "apply_settings" && !settingsItems.isEmpty) ? draftValues : nil
        Task {
            defer { submittingActionID = nil }
            do {
                try await hub.respondCard(cardID: card.id, actionID: act.id, selectedOption: chosenOpt, values: payloadValues)
            } catch {
                if let hubErr = error as? HubError {
                    switch hubErr.code {
                    case "vault_proposal_expired":
                        localError = hub.t("cardVaultErrExpired")
                    case "vault_system_managed_protected":
                        localError = hub.t("cardVaultErrSystemProtected")
                    default:
                        localError = error.localizedDescription
                    }
                } else {
                    localError = error.localizedDescription
                }
                errorSeq += 1
            }
        }
    }
}
