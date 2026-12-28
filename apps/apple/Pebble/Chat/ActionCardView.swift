import SwiftUI
struct ActionCardView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var card: ChatCard; var botId: String = ""; var inSidebar: Bool = false; @State private var selectedOpt: String = ""; @State private var draftValues: [String: JSONValue] = [:]; @State private var submittingActionID: String? = nil; @State private var localError: String = ""; @State private var selectSeq: Int = 0; @State private var confirmSeq: Int = 0; @State private var errorSeq: Int = 0; private var options: [ChatCardOption] { card.options ?? [] }; private var fields: [ChatCardField] { card.fields ?? [] }; private var settingsItems: [ChatCardSetting] { card.settings ?? [] }; private var actions: [ChatCardAction] { card.actions ?? [] }; private var isSettingsCard: Bool { card.kind == "settings" || !settingsItems.isEmpty }
    private var effectiveSelectedOpt: String { if !selectedOpt.isEmpty { return selectedOpt }; if let explicit = card.selectedOption, !explicit.isEmpty { return explicit }; return options.first?.id ?? "" }; private var isTerminal: Bool { card.status == "confirmed" || card.status == "dismissed" }; private var effectiveError: String { if !localError.isEmpty { return localError }; if card.status == "failed" { return card.errorText ?? "" }; return "" }
    private var sysCardCopy: (badge: String?, title: String, description: String?, isWarn: Bool) {
        switch card.code {
        case "task_stalled":
            return (hub.t("cardTaskStalledBadge"), hub.t("cardTaskStalledTitle"), hub.t("cardTaskStalledDesc"), true)
        case "task_recovery_confirm":
            return (hub.t("cardTaskRecoveryConfirmBadge"), hub.t("cardTaskRecoveryConfirmTitle"), hub.t("cardTaskRecoveryConfirmDesc"), true)
        case "task_recovery_offline":
            return (hub.t("cardTaskRecoveryOfflineBadge"), hub.t("cardTaskRecoveryOfflineTitle"), hub.t("cardTaskRecoveryOfflineDesc"), true)
        default:
            let rawBadge = card.badge?.trimmingCharacters(in: .whitespacesAndNewlines)
            return ((rawBadge?.isEmpty == false) ? rawBadge : nil, card.title, card.description, false)
        }
    }
    private var explicitBadge: String? { sysCardCopy.badge }
    private var displayTitle: String { sysCardCopy.title }
    private var displayDescription: String? { sysCardCopy.description }
    private var eyebrowText: String? { let alias = (card.taskAlias ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let origin = !alias.isEmpty ? "@\(alias)" : (card.taskTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let parts = [origin.isEmpty ? nil : origin, explicitBadge].compactMap { $0 }; return parts.isEmpty ? nil : parts.joined(separator: " · ") }; private var botPalette: (accent: Color, text: Color, soft: Color) { let idx = hub.botIndex(for: botId) ?? 0; let botObj = hub.bot(for: botId); return p.bot(botId, idx, custom: botObj?.color) }
    private var terminalDetail: String? { guard card.status == "confirmed" else { return nil }; if !settingsItems.isEmpty { let formatted = formatAppliedCardSettingsSummary(settingsItems, hub: hub); if !formatted.isEmpty { return formatted } }; let raw = (card.resultSummary ?? card.resolvedLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return raw.isEmpty ? nil : raw }; private func resolvedActionLabel(_ act: ChatCardAction) -> String { let lbl = act.label.trimmingCharacters(in: .whitespacesAndNewlines); if act.kind == "apply_settings" && lbl == "Apply" { return hub.t("cardApplyAction") }; if act.kind == "dismiss" && lbl == "Dismiss" { return hub.t("cardDismissAction") }; if act.kind == "task_keep_waiting" { return hub.t("taskActionKeepWaiting") }; if act.kind == "task_cancel" { return hub.t("taskActionStop") }; if act.kind == "task_redispatch" { return hub.t("taskActionRedispatch") }; if act.kind == "task_resume" { return hub.t("taskActionResume") }; return lbl }; private func resolvedFieldLabel(_ raw: String) -> String { guard let code = card.code, !code.isEmpty else { return raw }; switch raw.trimmingCharacters(in: .whitespacesAndNewlines) { case "Task": return hub.t("cardFieldTask"); case "Silent": return hub.t("cardFieldSilent"); case "Last action": return hub.t("cardFieldLastAction"); case "Reason": return hub.t("cardFieldReason"); case "Progress", "Summary": return hub.t("cardFieldProgress"); case "Device": return hub.t("cardFieldDevice"); default: return raw } }
    var body: some View {
        let pal = botPalette; let cardSurface = p.card
        Group {
            if card.kind == "secret_receipt" {
                let saved = card.resolvedActionId == "saved"
                let receiptKey: String = {
                    switch card.resolvedActionId { case "saved": return "secretReceiptSaved"; case "declined": return "secretReceiptDeclined"; case "takeover_requested": return "secretReceiptTakeover"; case "timed_out": return "secretReceiptTimedOut"; default: return "secretReceiptCancelled" }
                }()
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Circle().fill(saved ? p.sageInk : p.mute).frame(width: 6, height: 6).accessibilityHidden(true)
                    Text(card.title).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                    if let badge = explicitBadge { Text(badge).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).padding(.horizontal, 7).padding(.vertical, 1).background(p.s1, in: Capsule()).fixedSize() }
                    Spacer(minLength: 4)
                    Text(hub.t(receiptKey)).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(saved ? p.sageInk : p.mute).fixedSize()
                }.padding(.horizontal, 14).padding(.vertical, 10).frame(maxWidth: inSidebar ? .infinity : 400, alignment: .leading).background(cardSurface, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            } else if isTerminal {
                let confirmed = card.status == "confirmed"
                let statusKey = confirmed
                    ? (isSettingsCard ? "cardStatusApplied" : "cardStatusConfirmed")
                    : "cardStatusDismissed"
                VStack(alignment: .leading, spacing: 3) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Circle().fill(confirmed ? p.sageInk : p.mute).frame(width: 6, height: 6).accessibilityHidden(true)
                        Text(displayTitle).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                        Text(hub.t(statusKey)).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(confirmed ? p.sageInk : p.mute).fixedSize().padding(.leading, 4)
                    }
                    if let detail = terminalDetail { Text(detail).font(AppFont.font(.caption)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true).padding(.leading, 14) }
                }.padding(.horizontal, 14).padding(.vertical, 10).frame(maxWidth: inSidebar ? .infinity : 400, alignment: .leading).background(cardSurface, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            } else {
                let isWarn = sysCardCopy.isWarn
                VStack(alignment: .leading, spacing: 8) {
                    if let eyebrow = eyebrowText { Text(eyebrow).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(isWarn ? p.busyInk : p.mute) }
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(displayTitle).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                        if card.status == "failed" {
                            Spacer(minLength: 8)
                            HStack(spacing: 5) {
                                Circle().fill(p.danger).frame(width: 6, height: 6).accessibilityHidden(true)
                                Text(hub.t("cardStatusFailed")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.pinkInk).fixedSize()
                            }
                        }
                    }
                    if let desc = displayDescription, !desc.isEmpty { Text(desc).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) }
                    if !fields.isEmpty {
                        VStack(spacing: 0) {
                            Rectangle().fill(p.s2).frame(height: 0.5)
                            VStack(spacing: 4) {
                                ForEach(fields.indices, id: \.self) { idx in
                                    let field = fields[idx]
                                    HStack(alignment: .firstTextBaseline, spacing: 12) {
                                        Text(resolvedFieldLabel(field.label)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                        Spacer(minLength: 8)
                                        Text(field.value).font(field.mono == true ? AppFont.font(.caption, design: .monospaced) : AppFont.font(.caption)).foregroundStyle(field.mono == true ? p.text : p.text2).multilineTextAlignment(.trailing)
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
                                            Circle().stroke(selected ? pal.accent : p.mute, lineWidth: 1.5).frame(width: 14, height: 14)
                                            if selected { Circle().fill(pal.accent).frame(width: 7, height: 7) }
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
                }.padding(.horizontal, 14).padding(.vertical, 12).frame(maxWidth: inSidebar ? .infinity : 420, alignment: .leading).background(isWarn ? p.busy.opacity(p.dark ? 0.14 : 0.08) : cardSurface, in: RoundedRectangle(cornerRadius: 16, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).stroke(isWarn ? p.busy.opacity(0.45) : Color.clear, lineWidth: 0.75))
            }
        }.onAppear { if selectedOpt.isEmpty { selectedOpt = card.selectedOption ?? options.first?.id ?? "" }; if draftValues.isEmpty && !settingsItems.isEmpty { draftValues = buildInitialCardSettingValues(settingsItems) } }.onChange(of: card.id) { _, _ in selectedOpt = card.selectedOption ?? options.first?.id ?? ""; draftValues = buildInitialCardSettingValues(settingsItems); localError = "" }.onChange(of: card.selectedOption) { _, next in if let next, !next.isEmpty { selectedOpt = next } }.onChange(of: card.status) { _, _ in localError = "" }.sensoryFeedback(.selection, trigger: selectSeq).sensoryFeedback(.impact(weight: .light), trigger: confirmSeq).sensoryFeedback(.error, trigger: errorSeq).accessibilityElement(children: .contain).accessibilityLabel(card.title)
    }
    @ViewBuilder private func actionButtons(pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let busy = submittingActionID != nil
        ForEach(actions) { act in
            let isThisBusy = submittingActionID == act.id; let label = isThisBusy ? hub.t("cardSubmitting") : resolvedActionLabel(act)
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
    private func triggerAction(_ act: ChatCardAction) { guard submittingActionID == nil else { return }; localError = ""; submittingActionID = act.id; if act.kind != "dismiss" { confirmSeq += 1 }; let chosenOpt = options.isEmpty ? nil : effectiveSelectedOpt; let payloadValues: [String: JSONValue]? = (act.kind == "apply_settings" && !settingsItems.isEmpty) ? draftValues : nil; Task { defer { submittingActionID = nil }; do { try await hub.respondCard(cardID: card.id, actionID: act.id, selectedOption: chosenOpt, values: payloadValues) } catch { localError = error.localizedDescription; errorSeq += 1 } } }
}
