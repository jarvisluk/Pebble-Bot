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

    private var botPalette: (accent: Color, text: Color, soft: Color) {
        let idx = max(0, hub.bots.firstIndex { $0.id == botId } ?? 0)
        let botObj = hub.bots.first { $0.id == botId }
        return p.bot(botId, idx, custom: botObj?.color)
    }

    private func isPrimaryOption(_ option: NextStepOption, index: Int) -> Bool {
        if option.style == "primary" { return true }
        if option.style == "secondary" { return false }
        return index == 0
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
            let pal = botPalette
            let useTwoColumns = !compact && !inSidebar && card.options.count >= 2
            VStack(alignment: .leading, spacing: 6) {
                if let title = card.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                    Text(title)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                        .padding(.horizontal, 2)
                }
                if useTwoColumns {
                    let cols = [
                        GridItem(.flexible(), spacing: 8, alignment: .top),
                        GridItem(.flexible(), spacing: 8, alignment: .top)
                    ]
                    LazyVGrid(columns: cols, alignment: .leading, spacing: 8) {
                        optionButtons(pal: pal)
                    }
                } else {
                    VStack(alignment: .leading, spacing: 8) {
                        optionButtons(pal: pal)
                    }
                }
            }
            .sensoryFeedback(.impact(weight: .light), trigger: selectSeq)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("chat.message.nextSteps")
        }
    }

    @ViewBuilder
    private func optionButtons(pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let isSubmitting = submittingId != nil
        ForEach(Array(card.options.enumerated()), id: \.element.id) { idx, opt in
            let primary = isPrimaryOption(opt, index: idx)
            let isThisBusy = submittingId == opt.id
            if primary {
                Button {
                    trigger(opt)
                } label: {
                    optionLabel(opt, isPrimary: true, isThisBusy: isThisBusy)
                }
                .buttonStyle(.borderedProminent)
                .tint(pal.accent)
                .hubProminentForeground(disabled: isSubmitting, activeForeground: pal.text)
                .controlSize(platformControlSize)
                .disabled(isSubmitting)
                .accessibilityIdentifier("chat.message.nextSteps.option.\(opt.id)")
            } else {
                Button {
                    trigger(opt)
                } label: {
                    optionLabel(opt, isPrimary: false, isThisBusy: isThisBusy)
                        .foregroundStyle(p.text)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(isSubmitting)
                .accessibilityIdentifier("chat.message.nextSteps.option.\(opt.id)")
            }
        }
    }

    private func optionLabel(_ opt: NextStepOption, isPrimary: Bool, isThisBusy: Bool) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(isThisBusy ? hub.t("nextStepSending") : hub.t(isPrimary ? "nextStepRecommended" : "nextStepAlternative"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .opacity(0.85)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if isThisBusy {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                } else {
                    Image(systemName: "arrow.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .accessibilityHidden(true)
                }
            }
            Text(opt.label)
                .font(AppFont.font(.secondary, weight: .semibold))
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
            if let desc = opt.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                Text(desc)
                    .font(AppFont.font(.caption))
                    .opacity(0.82)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .multilineTextAlignment(.leading)
            }
        }
        .padding(.vertical, 4)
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
