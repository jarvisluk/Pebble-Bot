import SwiftUI

struct NextStepCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var card: NextStepCard
    var botId: String
    var messageId: String
    var inSidebar: Bool = false
    var hasLaterTurn: Bool = false
    var isBotBusy: Bool = false

    @State private var submittingId: String? = nil
    @State private var selectSeq: Int = 0

    private var selectedId: String {
        (card.selectedOptionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var isSelected: Bool { !selectedId.isEmpty }

    private var isSuperseded: Bool { !isSelected && (hasLaterTurn || isBotBusy) }

    private var resolvedSelectedLabel: String {
        let explicit = (card.selectedLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !explicit.isEmpty { return explicit }
        if let matched = card.options.first(where: { $0.id == selectedId }) { return matched.label }
        return selectedId
    }

    private var botColorMeta: BotPalette {
        let idx = hub.botIndex(for: botId) ?? 0
        let botObj = hub.bot(for: botId)
        return p.bot(botId, idx, custom: botObj?.color)
    }

    private var hasExplicitPrimary: Bool {
        card.options.contains { $0.style == "primary" }
    }

    private func isPrimaryOption(_ option: NextStepOption, index: Int) -> Bool {
        if option.style == "primary" { return true }
        if option.style == "secondary" { return false }
        return !hasExplicitPrimary && index == 0
    }

    var body: some View {
        if isSelected {
            HStack(alignment: .firstTextBaseline, spacing: 7) {
                Image(systemName: "checkmark")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.sageInk)
                    .frame(width: 14)
                    .accessibilityHidden(true)
                Text(hub.t("nextStepSelected", ["label": resolvedSelectedLabel]))
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.vertical, 3)
            .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("chat.message.nextSteps.selected")
        } else if isSuperseded || card.options.isEmpty {
            EmptyView()
        } else {
            let pal = botColorMeta
            let cardShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)
            VStack(alignment: .leading, spacing: 6) {
                if let title = card.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                    Text(title)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                        .padding(.horizontal, 4)
                }
                VStack(alignment: .leading, spacing: 3) {
                    let opts = card.options
                    ForEach(opts.indices, id: \.self) { idx in
                        optionRow(opts[idx], index: idx, pal: pal)
                    }
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 9)
            .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l3MaxWidth, alignment: .leading)
            .background(ChatStreamMetrics.l3Fill(p), in: cardShape)
            .overlay(cardShape.stroke(ChatStreamMetrics.l3Border(p), lineWidth: 1))
            .sensoryFeedback(.impact(weight: .light), trigger: selectSeq)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("chat.message.nextSteps")
        }
    }

    @ViewBuilder
    private func optionRow(_ opt: NextStepOption, index: Int, pal: BotPalette) -> some View {
        let isSubmitting = submittingId != nil
        let primary = isPrimaryOption(opt, index: index)
        let isThisBusy = submittingId == opt.id
        let rowShape = RoundedRectangle(cornerRadius: 9, style: .continuous)
        let rowFill: Color = primary ? pal.soft.opacity(p.dark ? 0.55 : 0.72) : Color.clear
        let accentInk: Color = primary ? pal.ink : p.mute

        Button {
            trigger(opt)
        } label: {
            HStack(alignment: .center, spacing: 9) {
                Image(systemName: primary ? "sparkles" : "arrow.turn.down.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(accentInk)
                    .frame(width: 22, height: 22)
                    .background(primary ? pal.ink.opacity(p.dark ? 0.18 : 0.12) : p.s1, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(opt.label)
                        .font(AppFont.font(.secondary, weight: primary ? .semibold : .medium))
                        .foregroundStyle(p.text)
                        .lineLimit(2)
                        .truncationMode(.tail)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                    if let desc = opt.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                        Text(desc)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(2)
                            .truncationMode(.tail)
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 6)
                if isThisBusy {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                } else {
                    HStack(spacing: 3) {
                        if primary {
                            Text(hub.t("nextStepRecommended"))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(accentInk)
                                .lineLimit(1)
                        }
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .fixedSize(horizontal: true, vertical: false)
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 7)
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .background(rowFill, in: rowShape)
            .contentShape(rowShape)
        }
        .buttonStyle(PressStyle())
        .opacity(isSubmitting && !isThisBusy ? 0.55 : (isThisBusy ? 0.8 : 1))
        .disabled(isSubmitting)
        .accessibilityIdentifier("chat.message.nextSteps.option.\(opt.id)")
    }

    private func trigger(_ opt: NextStepOption) {
        guard submittingId == nil else { return }
        submittingId = opt.id
        selectSeq += 1
        Task {
            defer { submittingId = nil }
            _ = await hub.selectNextStep(botId: botId, messageId: messageId, optionId: opt.id)
        }
    }
}
