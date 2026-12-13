import SwiftUI

struct ActionCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var card: ChatCard
    var botId: String = ""
    var inSidebar: Bool = false

    @State private var selectedOpt: String = ""
    @State private var submittingActionID: String? = nil
    @State private var localError: String = ""
    @State private var selectSeq: Int = 0
    @State private var confirmSeq: Int = 0
    @State private var errorSeq: Int = 0

    private var options: [ChatCardOption] { card.options ?? [] }
    private var fields: [ChatCardField] { card.fields ?? [] }
    private var actions: [ChatCardAction] { card.actions ?? [] }

    private var effectiveSelectedOpt: String {
        if !selectedOpt.isEmpty { return selectedOpt }
        if let explicit = card.selectedOption, !explicit.isEmpty { return explicit }
        return options.first?.id ?? ""
    }

    private var isTerminal: Bool {
        card.status == "confirmed" || card.status == "dismissed"
    }

    private var effectiveError: String {
        if !localError.isEmpty { return localError }
        if card.status == "failed" { return card.errorText ?? "" }
        return ""
    }

    private var botPalette: (accent: Color, text: Color, soft: Color) {
        let idx = max(0, hub.bots.firstIndex { $0.id == botId } ?? 0)
        let botObj = hub.bots.first { $0.id == botId }
        return p.bot(botId, idx, custom: botObj?.color)
    }

    private var statusBadge: (text: String, bg: Color, fg: Color) {
        switch card.status {
        case "confirmed":
            return (hub.t("cardStatusConfirmed"), p.sage, p.sageInk)
        case "dismissed":
            return (hub.t("cardStatusDismissed"), inSidebar ? p.card : p.s1, p.text2)
        case "failed":
            return (hub.t("cardStatusFailed"), p.pink, p.pinkInk)
        default:
            return (hub.t("cardStatusPending"), inSidebar ? p.card : p.s1, p.busyInk)
        }
    }

    private var categoryBadge: String {
        if let raw = card.badge?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            return raw
        }
        switch card.kind {
        case "choice": return hub.t("cardKindChoice")
        case "config": return hub.t("cardKindConfig")
        case "info": return hub.t("cardKindInfo")
        default: return hub.t("cardKindConfirm")
        }
    }

    private var terminalSummary: String {
        if card.status == "confirmed" {
            let detail = card.resultSummary ?? card.resolvedLabel ?? ""
            return hub.t("cardConfirmedPrefix") + detail
        }
        return hub.t("cardDismissedSummary")
    }

    var body: some View {
        let pal = botPalette
        let st = statusBadge
        let subSurface = inSidebar ? p.card : p.s1

        VStack(alignment: .leading, spacing: isTerminal ? 10 : 12) {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 6) {
                    if !categoryBadge.isEmpty {
                        Text(categoryBadge)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.text2)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 3)
                            .background(subSurface, in: Capsule())
                    }
                    Text(card.title)
                        .font(AppFont.font(.cardTitle, weight: .bold))
                        .foregroundStyle(p.text)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: 8)

                Text(st.text)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(st.fg)
                    .fixedSize()
                    .padding(.horizontal, 9)
                    .padding(.vertical, 3)
                    .background(st.bg, in: Capsule())
            }

            if isTerminal {
                HStack(spacing: 8) {
                    Circle()
                        .fill(card.status == "confirmed" ? p.sageInk : p.mute)
                        .frame(width: 7, height: 7)
                        .accessibilityHidden(true)
                    Text(terminalSummary)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12)
                .padding(.vertical, 9)
                .background(subSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else {
                if let desc = card.description, !desc.isEmpty {
                    Text(desc)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if !fields.isEmpty {
                    VStack(spacing: 0) {
                        ForEach(Array(fields.enumerated()), id: \.offset) { idx, field in
                            HStack(alignment: .firstTextBaseline, spacing: 12) {
                                Text(field.label)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                Spacer(minLength: 8)
                                Text(field.value)
                                    .font(
                                        field.mono == true
                                            ? AppFont.font(.caption, design: .monospaced)
                                            : AppFont.font(.secondary)
                                    )
                                    .foregroundStyle(p.text)
                                    .multilineTextAlignment(.trailing)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            if idx < fields.count - 1 {
                                Rectangle()
                                    .fill(p.s2)
                                    .frame(height: 0.5)
                                    .padding(.horizontal, 12)
                            }
                        }
                    }
                    .background(subSurface, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }

                if !options.isEmpty {
                    VStack(spacing: 8) {
                        ForEach(options) { opt in
                            let selected = effectiveSelectedOpt == opt.id
                            Button {
                                selectedOpt = opt.id
                                if !localError.isEmpty { localError = "" }
                                selectSeq += 1
                            } label: {
                                HStack(alignment: .top, spacing: 10) {
                                    ZStack {
                                        Circle()
                                            .stroke(selected ? pal.accent : p.mute, lineWidth: 1.5)
                                            .frame(width: 16, height: 16)
                                        if selected {
                                            Circle()
                                                .fill(pal.accent)
                                                .frame(width: 8, height: 8)
                                        }
                                    }
                                    .padding(.top, 2)
                                    .accessibilityHidden(true)

                                    VStack(alignment: .leading, spacing: 2) {
                                        HStack(spacing: 6) {
                                            Text(opt.label)
                                                .font(AppFont.font(.body, weight: .semibold))
                                                .foregroundStyle(p.text)
                                                .multilineTextAlignment(.leading)
                                            if let b = opt.badge, !b.isEmpty {
                                                Text(b)
                                                    .font(AppFont.font(.caption, weight: .semibold))
                                                    .foregroundStyle(p.sageInk)
                                                    .padding(.horizontal, 7)
                                                    .padding(.vertical, 1)
                                                    .background(p.sage, in: Capsule())
                                            }
                                        }
                                        if let desc = opt.description, !desc.isEmpty {
                                            Text(desc)
                                                .font(AppFont.font(.caption))
                                                .foregroundStyle(p.text2)
                                                .multilineTextAlignment(.leading)
                                        }
                                    }
                                    Spacer(minLength: 0)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 10)
                                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                                .background(
                                    selected ? pal.soft : subSurface,
                                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                                )
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .stroke(selected ? pal.accent : .clear, lineWidth: 1)
                                )
                                .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                            }
                            .buttonStyle(PressStyle())
                            .disabled(submittingActionID != nil)
                            .accessibilityAddTraits(selected ? .isSelected : [])
                        }
                    }
                }

                if !effectiveError.isEmpty {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("cardFailedPrefix") + effectiveError)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.pinkInk)
                        Text(hub.t("cardRetryHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.pinkInk)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 10)
                    .background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }

                if !actions.isEmpty {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 8) {
                            Spacer(minLength: 0)
                            actionButtons(pal: pal)
                        }
                        FlowLayout(spacing: 8) {
                            actionButtons(pal: pal)
                        }
                    }
                }
            }
        }
        .padding(16)
        .frame(maxWidth: inSidebar ? .infinity : 520, alignment: .leading)
        .background(inSidebar ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        .onAppear {
            if selectedOpt.isEmpty {
                selectedOpt = card.selectedOption ?? options.first?.id ?? ""
            }
        }
        .onChange(of: card.selectedOption) { _, next in
            if let next, !next.isEmpty {
                selectedOpt = next
            }
        }
        .onChange(of: card.status) { _, _ in
            localError = ""
        }
        .sensoryFeedback(.selection, trigger: selectSeq)
        .sensoryFeedback(.impact(weight: .light), trigger: confirmSeq)
        .sensoryFeedback(.error, trigger: errorSeq)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(card.title)
    }

    @ViewBuilder
    private func actionButtons(pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let busy = submittingActionID != nil
        ForEach(actions) { act in
            let isThisBusy = submittingActionID == act.id
            let label = isThisBusy ? hub.t("cardSubmitting") : act.label
            switch act.style {
            case "primary":
                Button(label) {
                    triggerAction(act)
                }
                .buttonStyle(.borderedProminent)
                .tint(pal.accent)
                .hubProminentForeground(disabled: busy, activeForeground: pal.text)
                .controlSize(platformControlSize)
                .disabled(busy)
            case "danger":
                Button(label) {
                    triggerAction(act)
                }
                .buttonStyle(.bordered)
                .tint(p.danger)
                .controlSize(platformControlSize)
                .disabled(busy)
            default:
                Button(label) {
                    triggerAction(act)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busy)
            }
        }
    }

    private func triggerAction(_ act: ChatCardAction) {
        guard submittingActionID == nil else { return }
        localError = ""
        submittingActionID = act.id
        if act.kind != "dismiss" {
            confirmSeq += 1
        }
        let chosenOpt = options.isEmpty ? nil : effectiveSelectedOpt
        Task {
            defer { submittingActionID = nil }
            do {
                try await hub.respondCard(cardID: card.id, actionID: act.id, selectedOption: chosenOpt)
            } catch {
                localError = error.localizedDescription
                errorSeq += 1
            }
        }
    }
}
