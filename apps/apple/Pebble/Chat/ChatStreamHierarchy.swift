import SwiftUI

enum ChatSpacingTier: Int, Equatable, Hashable, Sendable {
    /// 6pt: tightly coupled items (consecutive L1 rows / L3 cards, bubble + attached next-step suggestions).
    case tight = 6
    /// 12pt: same-side different-nature blocks (L1/L3 <-> L2 bot bubble, L4 <-> L2/L3).
    case normal = 12
    /// 22pt: turn switch (user <-> bot) or new independent event paragraph.
    case turn = 22

    var points: CGFloat { CGFloat(rawValue) }
}

enum ChatCardTier: Int, Equatable, Hashable, Sendable {
    case l1LightRow = 1
    case l2Bubble = 2
    case l3ActiveCard = 3
    case l4DecisionCard = 4
}

enum ChatStreamMetrics {
    static let l1MaxWidth: CGFloat = 600
    static let l3MaxWidth: CGFloat = 460
    static let l3CornerRadius: CGFloat = 14
    static let l4MaxWidth: CGFloat = 480
    static let l4CornerRadius: CGFloat = 16

    static func l3Fill(_ p: Palette, warning: Bool = false) -> Color {
        if warning {
            return p.busy.opacity(p.dark ? 0.11 : 0.07)
        }
        return p.card.opacity(p.dark ? 0.68 : 0.60)
    }

    static func l3Border(_ p: Palette, warning: Bool = false) -> Color {
        if warning {
            return p.busy.opacity(p.dark ? 0.44 : 0.38)
        }
        return p.s2.opacity(p.dark ? 0.85 : 0.90)
    }

    static func l4Fill(_ p: Palette, warning: Bool = false) -> Color {
        if warning {
            return p.busy.opacity(p.dark ? 0.13 : 0.07)
        }
        return p.dark ? p.formCard : p.float
    }

    static func l4Border(_ p: Palette, warning: Bool = false) -> Color {
        if warning {
            return p.busy.opacity(p.dark ? 0.48 : 0.42)
        }
        return p.s3.opacity(p.dark ? 0.88 : 0.92)
    }

    static func l4ShadowColor(_ p: Palette) -> Color {
        Color.black.opacity(p.dark ? 0.30 : 0.07)
    }
}

enum ChatCardTierResolver {
    static func hasInteractiveItems(_ card: ChatCard) -> Bool {
        if let explicit = card.items, !explicit.isEmpty { return true }
        if card.code == "dream_global_rule" && card.status != "confirmed" && card.status != "dismissed",
           let opts = card.options, !opts.isEmpty {
            return true
        }
        return false
    }

    static func isActionCardTerminal(_ card: ChatCard) -> Bool {
        if card.kind == "secret_receipt" { return true }
        if hasInteractiveItems(card) { return false }
        if card.status == "confirmed" || card.status == "dismissed" { return true }
        if card.code == "takeover_progress" {
            let resolvedAction = (card.resolvedActionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let outcome = resolvedAction.isEmpty ? card.status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() : resolvedAction
            switch outcome {
            case "resolved", "revoked", "superseded", "cancelled", "canceled":
                return true
            default:
                return false
            }
        }
        return false
    }

    static func actionCardTier(_ card: ChatCard) -> ChatCardTier {
        isActionCardTerminal(card) ? .l1LightRow : .l4DecisionCard
    }

    static func subBotTaskTier(status: String, pendingSummary: Bool) -> ChatCardTier {
        let terminal = status == "completed" || status == "failed" || status == "cancelled"
        return (terminal && !pendingSummary) ? .l1LightRow : .l3ActiveCard
    }

    static func rippleTier(isActive: Bool) -> ChatCardTier {
        isActive ? .l3ActiveCard : .l1LightRow
    }

    static func nextStepTier(isSelected: Bool) -> ChatCardTier {
        isSelected ? .l1LightRow : .l3ActiveCard
    }
}

enum ChatTimelineBlockClass: Equatable, Hashable, Sendable {
    case userBubble
    case botBubble
    case botAuxiliary
    case botCollab
    case botDecisionCard
    case contextBoundary
    case neutralNotice

    var isUserSide: Bool { self == .userBubble }
    var isBotSide: Bool {
        switch self {
        case .botBubble, .botAuxiliary, .botCollab, .botDecisionCard:
            return true
        case .userBubble, .contextBoundary, .neutralNotice:
            return false
        }
    }
}

enum ChatTimelineSpacingLogic {
    static func classify(_ entry: CachedTimelineEntry) -> ChatTimelineBlockClass {
        switch entry {
        case .collab:
            return .botCollab
        case let .message(m):
            switch m.role {
            case "user":
                return .userBubble
            case "assistant":
                return .botBubble
            case "agent_reply", "stage":
                return .botAuxiliary
            case "bot_out", "bot_in":
                return .botCollab
            case "card":
                if let card = m.card, !ChatCardTierResolver.isActionCardTerminal(card) {
                    return .botDecisionCard
                }
                return .botAuxiliary
            case "context_rotation":
                return .contextBoundary
            default:
                return m.from == "command" ? .botBubble : .neutralNotice
            }
        }
    }

    static func classify(overlay: TimelineAnchoredOverlay) -> ChatTimelineBlockClass {
        switch overlay {
        case .task:
            return .botAuxiliary
        case .approval, .question, .secret:
            return .botDecisionCard
        }
    }

    static func turnKey(for entry: CachedTimelineEntry) -> String? {
        guard case let .message(m) = entry else { return nil }
        guard let turn = m.turn, turn > 0 else { return nil }
        let sid = (m.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return sid.isEmpty ? "t:\(turn)" : "\(sid)#\(turn)"
    }

    static func spacingTier(
        from prev: ChatTimelineBlockClass,
        to cur: ChatTimelineBlockClass,
        prevTurnKey: String? = nil,
        curTurnKey: String? = nil
    ) -> ChatSpacingTier {
        if cur == .contextBoundary {
            return .turn
        }
        if prev == .contextBoundary {
            return .normal
        }
        if prev == .neutralNotice || cur == .neutralNotice {
            return .normal
        }
        // Switching speakers (user <-> bot side) always breathes at 22pt.
        if (prev.isUserSide && cur.isBotSide) || (prev.isBotSide && cur.isUserSide) {
            return .turn
        }
        // Consecutive user bubbles stay tightly grouped.
        if prev == .userBubble && cur == .userBubble {
            return .tight
        }
        // After a finished bot reply bubble, a new cross-bot collaboration row starts a new event paragraph.
        if prev == .botBubble && cur == .botCollab {
            return .turn
        }
        // Consecutive bot bubbles: tight within the same turn, turn-break across distinct turns, normal otherwise.
        if prev == .botBubble && cur == .botBubble {
            if let pKey = prevTurnKey, let cKey = curTurnKey {
                return pKey == cKey ? .tight : .turn
            }
            return .normal
        }
        // After a finished bot reply bubble, a new turn's auxiliary/L1 event starts a new paragraph at 22pt.
        if prev == .botBubble && cur == .botAuxiliary,
           let pKey = prevTurnKey, let cKey = curTurnKey, pKey != cKey {
            return .turn
        }
        // Consecutive auxiliary / collab / L1 / L3 rows stay tightly grouped at 6pt.
        if (prev == .botAuxiliary || prev == .botCollab) && (cur == .botAuxiliary || cur == .botCollab) {
            return .tight
        }
        // Everything else on the same side (e.g. L1/L3 <-> L2 bubble, L4 <-> L2/L3/L4) uses normal 12pt spacing.
        return .normal
    }

    static func spacingBefore(entry: CachedTimelineEntry, previous: CachedTimelineEntry?) -> ChatSpacingTier {
        guard let previous else { return .tight }
        return spacingTier(
            from: classify(previous),
            to: classify(entry),
            prevTurnKey: turnKey(for: previous),
            curTurnKey: turnKey(for: entry)
        )
    }

    static func spacingBeforeOverlay(
        _ overlay: TimelineAnchoredOverlay,
        previousBlock: ChatTimelineBlockClass?
    ) -> ChatSpacingTier {
        guard let previousBlock else { return .tight }
        return spacingTier(from: previousBlock, to: classify(overlay: overlay))
    }

    static func spacingBeforeLiveTurn(previous: CachedTimelineEntry?) -> ChatSpacingTier {
        guard let previous else { return .tight }
        return spacingTier(from: classify(previous), to: .botBubble)
    }
}

/// Scoped breathing status dot for L3 active cards (sub-tasks, Ripples).
/// Respects window visibility, app active state, and Reduce Motion.
struct ChatL3PulseDot: View {
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.hubAppActive) private var appActive
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.pebbleEnergyBudget) private var energyBudget

    var color: Color
    var animate: Bool = true

    @State private var pulse = false

    var body: some View {
        let active = animate && windowVisible && appActive && !reduceMotion && energyBudget.allowsPrimaryAnimation
        ZStack {
            if animate {
                Circle()
                    .fill(color.opacity(active ? (pulse ? 0.14 : 0.30) : 0.22))
                    .frame(width: 11, height: 11)
                    .scaleEffect(active ? (pulse ? 1.18 : 0.92) : 1.0)
                    .animation(
                        active && pulse
                            ? .easeInOut(duration: 1.5).repeatForever(autoreverses: true)
                            : nil,
                        value: pulse
                    )
            }
            Circle()
                .fill(color)
                .frame(width: 6.5, height: 6.5)
        }
        .frame(width: 11, height: 11)
        .transaction { $0.animation = nil }
        .task(id: active) {
            guard active else {
                pulse = false
                return
            }
            pulse = false
            await Task.yield()
            guard !Task.isCancelled else { return }
            pulse = true
        }
        .accessibilityHidden(true)
    }
}

/// Unified single-line top eyebrow for L4 blocking decision cards.
/// Replaces stacked multi-capsule headers with a single clean status cue.
struct ChatL4Eyebrow<Trailing: View>: View {
    @Environment(\.palette) private var p

    var text: String
    var dotColor: Color
    var textColor: Color
    @ViewBuilder var trailing: () -> Trailing

    init(
        text: String,
        dotColor: Color,
        textColor: Color,
        @ViewBuilder trailing: @escaping () -> Trailing
    ) {
        self.text = text
        self.dotColor = dotColor
        self.textColor = textColor
        self.trailing = trailing
    }

    var body: some View {
        HStack(alignment: .center, spacing: 6) {
            Circle()
                .fill(dotColor)
                .frame(width: 6.5, height: 6.5)
                .accessibilityHidden(true)
            Text(text)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(textColor)
                .lineLimit(1)
                .truncationMode(.tail)
            Spacer(minLength: 6)
            trailing()
        }
    }
}

extension ChatL4Eyebrow where Trailing == EmptyView {
    init(text: String, dotColor: Color, textColor: Color) {
        self.text = text
        self.dotColor = dotColor
        self.textColor = textColor
        self.trailing = { EmptyView() }
    }
}

/// Unified L4 blocking decision card container: 16pt corner radius, max 480pt wide
/// (auto-shrinks on narrow iPhone / sidebar), crisp border, subtle elevation shadow.
struct ChatL4CardContainer<Content: View>: View {
    @Environment(\.palette) private var p

    var inSidebar: Bool = false
    var warning: Bool = false
    @ViewBuilder var content: () -> Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l4CornerRadius, style: .continuous)
        VStack(alignment: .leading, spacing: 10) {
            content()
        }
        .padding(.horizontal, 15)
        .padding(.vertical, 14)
        .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l4MaxWidth, alignment: .leading)
        .background(ChatStreamMetrics.l4Fill(p, warning: warning), in: shape)
        .overlay(shape.stroke(ChatStreamMetrics.l4Border(p, warning: warning), lineWidth: 1))
        .shadow(color: ChatStreamMetrics.l4ShadowColor(p), radius: 10, x: 0, y: 4)
    }
}
