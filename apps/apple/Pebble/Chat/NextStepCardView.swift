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

    private var botColorMeta: (accent: Color, text: Color, soft: Color, ink: Color) {
        let idx = max(0, hub.bots.firstIndex { $0.id == botId } ?? 0)
        let botObj = hub.bots.first { $0.id == botId }
        let pal = p.bot(botId, idx, custom: botObj?.color)
        let collab = p.botCollab(botId, idx, custom: botObj?.color)
        return (pal.accent, pal.text, pal.soft, collab.ink)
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
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Circle()
                    .fill(p.sageInk)
                    .frame(width: 6, height: 6)
                    .accessibilityHidden(true)
                Text(hub.t("nextStepSelected", ["label": resolvedSelectedLabel]))
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.horizontal, 4)
            .padding(.vertical, 2)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("chat.message.nextSteps.selected")
        } else if isSuperseded || card.options.isEmpty {
            EmptyView()
        } else {
            let pal = botColorMeta
            let useTwoColumns = !compact && !inSidebar && card.options.count >= 2
            let indexedOptions = Array(card.options.enumerated())
            VStack(alignment: .leading, spacing: 8) {
                if let title = card.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                    Text(title)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                        .padding(.horizontal, 2)
                }
                if useTwoColumns {
                    let rowCount = (indexedOptions.count + 1) / 2
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(0..<rowCount, id: \.self) { row in
                            let leftIdx = row * 2
                            let rightIdx = leftIdx + 1
                            HStack(alignment: .top, spacing: 8) {
                                optionCard(indexedOptions[leftIdx].element, index: indexedOptions[leftIdx].offset, pal: pal, stretchHeight: true)
                                if rightIdx < indexedOptions.count {
                                    optionCard(indexedOptions[rightIdx].element, index: indexedOptions[rightIdx].offset, pal: pal, stretchHeight: true)
                                } else {
                                    Color.clear
                                        .frame(maxWidth: .infinity)
                                        .accessibilityHidden(true)
                                }
                            }
                            .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                } else {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(indexedOptions, id: \.element.id) { idx, opt in
                            optionCard(opt, index: idx, pal: pal, stretchHeight: false)
                        }
                    }
                }
            }
            .sensoryFeedback(.impact(weight: .light), trigger: selectSeq)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("chat.message.nextSteps")
        }
    }

    @ViewBuilder
    private func optionCard(_ opt: NextStepOption, index: Int, pal: (accent: Color, text: Color, soft: Color, ink: Color), stretchHeight: Bool) -> some View {
        let isSubmitting = submittingId != nil
        let primary = isPrimaryOption(opt, index: index)
        let isThisBusy = submittingId == opt.id
        let cardShape = RoundedRectangle(cornerRadius: 16, style: .continuous)
        let fillColor = primary ? pal.soft : (inSidebar ? p.s1 : p.card)
        let strokeColor = primary ? pal.accent.opacity(p.dark ? 0.34 : 0.26) : p.s2

        Button {
            trigger(opt)
        } label: {
            optionLabel(opt, pal: pal, isPrimary: primary, isThisBusy: isThisBusy)
                .padding(.horizontal, 14)
                .padding(.vertical, 12)
                .frame(
                    maxWidth: .infinity,
                    minHeight: platformIsTouch ? platformMinHitTarget : 0,
                    maxHeight: stretchHeight ? .infinity : nil,
                    alignment: .topLeading
                )
                .background(fillColor, in: cardShape)
                .overlay(cardShape.stroke(strokeColor, lineWidth: 1))
                .contentShape(cardShape)
        }
        .buttonStyle(PressStyle())
        .opacity(isSubmitting && !isThisBusy ? 0.55 : (isThisBusy ? 0.8 : 1))
        .disabled(isSubmitting)
        .accessibilityIdentifier("chat.message.nextSteps.option.\(opt.id)")
    }

    @ViewBuilder
    private func optionLabel(_ opt: NextStepOption, pal: (accent: Color, text: Color, soft: Color, ink: Color), isPrimary: Bool, isThisBusy: Bool) -> some View {
        let accentInk = isPrimary ? pal.ink : p.mute
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .center, spacing: 6) {
                Text(isThisBusy ? hub.t("nextStepSending") : hub.t(isPrimary ? "nextStepRecommended" : "nextStepAlternative"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(accentInk)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if isThisBusy {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                } else {
                    Image(systemName: "arrow.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(accentInk)
                        .accessibilityHidden(true)
                }
            }
            Text(opt.label)
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(p.text)
                .lineLimit(2)
                .truncationMode(.tail)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            if let desc = opt.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                Text(desc)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2)
                    .truncationMode(.tail)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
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
