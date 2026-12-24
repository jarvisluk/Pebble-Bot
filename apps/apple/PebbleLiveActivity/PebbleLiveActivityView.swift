import ActivityKit
import SwiftUI
import UIKit
import WidgetKit

private enum LiveActivityL10n {
    static func t(_ key: String) -> String {
        let code = PebbleSharedStore.isEnglish ? "en" : "zh-Hans"
        if let path = Bundle.main.path(forResource: code, ofType: "lproj"), let bundle = Bundle(path: path) {
            return bundle.localizedString(forKey: key, value: nil, table: nil)
        }
        return Bundle.main.localizedString(forKey: key, value: nil, table: nil)
    }

    static func format(_ key: String, _ args: CVarArg...) -> String {
        String(format: t(key), arguments: args)
    }

    static func localizeStatus(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return t("la.status.thinking") }
        switch trimmed {
        case "Thinking…", "Thinking...":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.thinking")
        case "Running":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.running")
        case "Queued":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.queued")
        case "Approval required":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.approval")
        case "Waiting for reply", "Waiting for answer":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.question")
        case "Waiting for input", "Waiting for credential":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.secret")
        case "Waiting for sub-bot confirmation":
            return t("la.subbot.waitingConfirm")
        case "Waiting for takeover":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.takeover")
        case "Takeover completed", "Takeover resolved":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.takeoverDone")
        case "Automation resumed":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.resumed")
        case "Completed":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.completed")
        case "Task completed", "Task finished":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.taskDone")
        case "1 sub-bot working":
            return PebbleSharedStore.isEnglish ? trimmed : t("la.status.subBotOne")
        default:
            guard !PebbleSharedStore.isEnglish else { return trimmed }
            if trimmed.hasPrefix("Running ") {
                let tool = String(trimmed.dropFirst("Running ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
                if !tool.isEmpty { return format("la.status.runningTool", tool) }
            }
            if trimmed.hasPrefix("1 sub-bot working ("), trimmed.hasSuffix(")") {
                let s = trimmed.index(trimmed.startIndex, offsetBy: "1 sub-bot working (".count)
                let e = trimmed.index(before: trimmed.endIndex)
                let lbl = String(trimmed[s..<e]).trimmingCharacters(in: .whitespacesAndNewlines)
                if !lbl.isEmpty { return format("la.status.subBotOneNamed", lbl) }
            }
            if trimmed.hasSuffix(" sub-bots working"), let count = Int(String(trimmed.dropLast(" sub-bots working".count)).trimmingCharacters(in: .whitespacesAndNewlines)), count > 0 {
                return format("la.status.subBotMany", count)
            }
            if let r = trimmed.range(of: " sub-bots · Running "), let count = Int(String(trimmed[..<r.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)), count > 0 {
                let tool = String(trimmed[r.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                if !tool.isEmpty { return format("la.status.subBotManyTool", count, tool) }
            }
            if let r = trimmed.range(of: " sub-bots · "), let count = Int(String(trimmed[..<r.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)), count > 0 {
                let rest = String(trimmed[r.upperBound...])
                if let c = rest.range(of: ": ") {
                    let lbl = String(rest[..<c.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                    let tool = String(rest[c.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !lbl.isEmpty, !tool.isEmpty { return format("la.status.subBotManyNamedTool", count, lbl, tool) }
                }
            }
            if let r = trimmed.range(of: ": Running ") {
                let lbl = String(trimmed[..<r.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                let tool = String(trimmed[r.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                if !lbl.isEmpty, !tool.isEmpty { return format("la.status.subBotNamedTool", lbl, tool) }
            }
            return trimmed
        }
    }

    static func localizeSubBotDetail(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return t("la.status.thinking") }
        let compact = PebbleLiveActivityText.compactActionTarget(trimmed)
        if !compact.isEmpty && compact != trimmed {
            return compact
        }
        return localizeStatus(trimmed)
    }
}

struct PebbleLiveActivityToolChip: Identifiable, Hashable {
    let id: String
    let label: String
    let kind: PebbleLiveActivityToolKind
}

struct PebbleLiveActivityModel {
    let attributes: PebbleActivityAttributes
    let state: PebbleActivityAttributes.ContentState

    init(attributes: PebbleActivityAttributes, state: PebbleActivityAttributes.ContentState) {
        self.attributes = attributes
        self.state = state
    }

    init(context: ActivityViewContext<PebbleActivityAttributes>) {
        self.attributes = context.attributes
        self.state = context.state
    }

    var isDesktop: Bool { attributes.kind == "desktop" }
    var phase: String { state.phase }
    var startedDate: Date { state.startedDate }
    var isActive: Bool { phase == "running" || phase == "takeover" || phase == "approval" }
    var activeBots: [PebbleActivityAttributes.BotItem] {
        guard !isDesktop else { return [] }
        return state.bots ?? []
    }
    var activeBotCount: Int { max(state.totalActiveBots ?? 0, activeBots.count) }
    var isMultiBot: Bool { !isDesktop && isActive && activeBotCount >= 2 && activeBots.count >= 2 }

    var primaryBotId: String? {
        if let id = state.botId, !id.isEmpty { return id }
        if let first = activeBots.first, !first.botId.isEmpty { return first.botId }
        return attributes.botId
    }
    var primaryBotName: String? {
        if let name = state.botName, !name.isEmpty { return name }
        if let first = activeBots.first, !first.botName.isEmpty { return first.botName }
        return attributes.botName
    }
    var primaryBotAvatar: String? {
        if let avatar = state.botAvatar, !avatar.isEmpty { return avatar }
        if let first = activeBots.first, let avatar = first.botAvatar, !avatar.isEmpty { return avatar }
        return attributes.botAvatar
    }
    var primaryBotColor: String? {
        if let color = state.botColor, !color.isEmpty { return color }
        if let first = activeBots.first, let color = first.botColor, !color.isEmpty { return color }
        return attributes.botColor
    }
    var botHex: String {
        if isDesktop { return PebbleBrand.brandHex }
        return PebbleBrand.resolvedBotHex(botId: primaryBotId, customColor: primaryBotColor)
    }
    var botAccent: Color { PebbleBrand.color(botHex) }

    var visibleSubBots: [PebbleActivityAttributes.SubBotItem] {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return [] }
        return Array((state.subBots ?? []).prefix(3))
    }
    var activeSubBotCount: Int {
        guard !isDesktop, phase != "completed" else { return 0 }
        return max(state.activeTaskCount ?? 0, visibleSubBots.count + (state.overflowSubBotCount ?? 0))
    }
    var overflowSubBotCount: Int {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return 0 }
        if let explicit = state.overflowSubBotCount, explicit > 0 { return explicit }
        return max(0, activeSubBotCount - visibleSubBots.count)
    }
    var blockedSubBotCount: Int {
        guard !isDesktop, phase != "completed" else { return 0 }
        if let explicit = state.blockedSubBotCount, explicit > 0 { return explicit }
        return visibleSubBots.reduce(0) { $0 + ($1.phase == "approval" ? 1 : 0) }
    }
    var queuedCount: Int {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return 0 }
        return max(0, state.queuedCount ?? 0)
    }
    var stepCount: Int {
        guard !isDesktop else { return 0 }
        return max(0, state.stepCount)
    }

    var leadSubBotSeed: String {
        if let first = visibleSubBots.first {
            return first.taskId.isEmpty ? first.label : first.taskId
        }
        return (primaryBotId ?? "bot") + ":sub"
    }
    var leadSubBotAvatar: String? { visibleSubBots.first?.avatar }
    var leadSubBotHex: String {
        let candidate: String = {
            if let first = visibleSubBots.first {
                return PebbleBrand.resolvedBotHex(botId: first.taskId.isEmpty ? first.label : first.taskId, customColor: first.color)
            }
            return PebbleBrand.resolvedBotHex(botId: leadSubBotSeed, customColor: nil)
        }()
        if candidate == botHex {
            let idx = PebbleBrand.paletteHexes.firstIndex(of: candidate) ?? 0
            return PebbleBrand.paletteHexes[(idx + 1) % PebbleBrand.paletteHexes.count]
        }
        return candidate
    }

    func resolvedSubBotHex(_ sub: PebbleActivityAttributes.SubBotItem) -> String {
        let seed = sub.taskId.isEmpty ? sub.label : sub.taskId
        let candidate = PebbleBrand.resolvedBotHex(botId: seed, customColor: sub.color)
        if candidate == botHex, sub.color == nil {
            let idx = PebbleBrand.paletteHexes.firstIndex(of: candidate) ?? 0
            return PebbleBrand.paletteHexes[(idx + 1) % PebbleBrand.paletteHexes.count]
        }
        return candidate
    }

    /// Compact micro-metrics displayed directly under or beside the header title (never long prose).
    var headerMetrics: [(text: String, highlighted: Bool)] {
        var items: [(String, Bool)] = []
        if !isDesktop {
            if blockedSubBotCount > 0 {
                items.append((LiveActivityL10n.format("la.subbot.approvalCount", blockedSubBotCount), true))
                let working = max(0, activeSubBotCount - blockedSubBotCount)
                if working > 0 {
                    items.append((working == 1 ? LiveActivityL10n.t("la.subbot.shortOne") : LiveActivityL10n.format("la.subbot.shortMany", working), false))
                }
            } else if activeSubBotCount > 0 {
                items.append((activeSubBotCount == 1 ? LiveActivityL10n.t("la.subbot.shortOne") : LiveActivityL10n.format("la.subbot.shortMany", activeSubBotCount), false))
            }
            if stepCount > 0 {
                items.append((stepCount == 1 ? LiveActivityL10n.t("la.step.one") : LiveActivityL10n.format("la.step.many", stepCount), false))
            }
            if queuedCount > 0 {
                items.append((queuedCount == 1 ? LiveActivityL10n.t("la.queued.one") : LiveActivityL10n.format("la.queued.many", queuedCount), false))
            }
        }
        return items
    }

    var clusterEntries: [PebbleActivityAvatarCluster.Entry] {
        activeBots.map { bot in
            PebbleActivityAvatarCluster.Entry(
                id: bot.botId,
                botId: bot.botId,
                botAvatar: bot.botAvatar,
                botColorHex: PebbleBrand.resolvedBotHex(botId: bot.botId, customColor: bot.botColor)
            )
        }
    }
    var visibleMultiBots: [PebbleActivityAttributes.BotItem] { Array(activeBots.prefix(3)) }
    var overflowBotCount: Int { max(0, activeBotCount - visibleMultiBots.count) }

    var title: String {
        if isDesktop {
            let resolved = (attributes.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let base = LiveActivityL10n.t("la.desktop.title")
            return resolved.isEmpty || resolved == "local" ? base : "\(base) · \(resolved)"
        }
        if isMultiBot { return LiveActivityL10n.format("la.multi.working", activeBotCount) }
        return primaryBotName ?? primaryBotId ?? "Pebble"
    }

    var phaseLabel: String {
        switch phase {
        case "approval": return LiveActivityL10n.t("la.phase.approval")
        case "takeover": return LiveActivityL10n.t("la.phase.takeover")
        case "completed": return LiveActivityL10n.t("la.phase.completed")
        case "error": return LiveActivityL10n.t("la.phase.error")
        default: return LiveActivityL10n.t("la.phase.running")
        }
    }

    var runningToolKind: PebbleLiveActivityToolKind {
        PebbleLiveActivityToolKind.resolve(
            isDesktop: isDesktop,
            isMultiBot: isMultiBot,
            statusText: state.statusText,
            activeSubBotCount: activeSubBotCount
        )
    }

    var runningToolLabel: String {
        if isMultiBot {
            return LiveActivityL10n.t("la.phase.running")
        }
        return LiveActivityL10n.t(runningToolKind.l10nKey)
    }

    var badgeSymbolName: String {
        switch phase {
        case "approval": return "checkmark.shield.fill"
        case "takeover": return "display"
        case "completed": return "checkmark.circle.fill"
        case "error": return "exclamationmark.triangle.fill"
        default: return runningToolKind.sfSymbolName
        }
    }

    var badgeLabel: String {
        phase == "running" ? runningToolLabel : phaseLabel
    }

    /// Concise, non-redundant focus target shown inside Zone B (Focus Strip).
    /// Returns nil when the top-right status pill + sub-bot tray already convey everything cleanly.
    var focusStripContent: (text: String, isMonospace: Bool, lineLimit: Int)? {
        guard !isMultiBot else { return nil }
        if phase == "takeover" {
            let raw = (state.takeoverReason ?? state.statusText).trimmingCharacters(in: .whitespacesAndNewlines)
            let text = raw.isEmpty ? LiveActivityL10n.t("la.status.takeover") : LiveActivityL10n.localizeStatus(raw)
            return (text, false, 2)
        }
        if phase == "approval" {
            if let summary = state.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
                return (summary, false, 2)
            }
            // If sub-bots tray already highlights the blocked sub-bot row, avoid repeating generic text
            if blockedSubBotCount > 0, visibleSubBots.contains(where: { $0.phase == "approval" }) {
                return nil
            }
            let raw = state.statusText.trimmingCharacters(in: .whitespacesAndNewlines)
            if raw.isEmpty || raw == "Approval required" {
                return (LiveActivityL10n.t("la.status.approval"), false, 1)
            }
            return (LiveActivityL10n.localizeStatus(raw), false, 2)
        }
        if phase == "completed" {
            if let summary = state.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
                return (LiveActivityL10n.localizeStatus(summary), false, 2)
            }
            return (LiveActivityL10n.t("la.status.taskDone"), false, 1)
        }
        if phase == "error" {
            let raw = (state.summary ?? state.statusText).trimmingCharacters(in: .whitespacesAndNewlines)
            return (raw.isEmpty ? LiveActivityL10n.t("la.phase.error") : LiveActivityL10n.localizeStatus(raw), false, 2)
        }
        // Running phase: skip redundant generic status ("Thinking…", "2 sub-bots working", etc.)
        if PebbleLiveActivityText.isRedundantGenericStatus(state.statusText, hasSubBots: !visibleSubBots.isEmpty) {
            return nil
        }
        let compact = PebbleLiveActivityText.compactActionTarget(state.statusText)
        guard !compact.isEmpty else { return nil }
        let isToolExpr = PebbleLiveActivityToolKind.classifyToolExpression(PebbleLiveActivityText.stripRunningPrefix(state.statusText)) != nil
        return (compact, isToolExpr, 1)
    }

    func rowStatusDetail(for item: PebbleActivityAttributes.BotItem) -> (text: String, symbol: String, isMonospace: Bool) {
        let blockedCount = item.blockedSubBotCount ?? 0
        let isApproval = item.phase == "approval" || blockedCount > 0
        if isApproval {
            let sum = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let label = sum.isEmpty ? LiveActivityL10n.t("la.status.approval") : sum
            return (label, "checkmark.shield.fill", false)
        }
        let kind = PebbleLiveActivityToolKind.resolve(
            isDesktop: false,
            isMultiBot: false,
            statusText: item.statusText,
            activeSubBotCount: item.activeSubBotCount ?? 0
        )
        let compact = PebbleLiveActivityText.compactActionTarget(item.statusText)
        let stripped = PebbleLiveActivityText.stripRunningPrefix(item.statusText)
        let isTool = PebbleLiveActivityToolKind.classifyToolExpression(stripped) != nil
        if isTool && !compact.isEmpty {
            return (compact, kind.sfSymbolName, true)
        }
        return (LiveActivityL10n.localizeStatus(item.statusText), kind.sfSymbolName, false)
    }

    func recentToolChips(maxCount: Int) -> [PebbleLiveActivityToolChip] {
        guard !isDesktop, !isMultiBot, phase != "completed", visibleSubBots.isEmpty else { return [] }
        var items = (state.recentTools ?? [])
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !items.isEmpty else { return [] }
        if phase == "running", let last = items.last {
            let raw = state.statusText.trimmingCharacters(in: .whitespacesAndNewlines)
            if raw.contains(last) { items.removeLast() }
        }
        guard !items.isEmpty else { return [] }
        let tail = Array(items.suffix(maxCount))
        return tail.enumerated().map { idx, raw in
            let label = PebbleLiveActivityText.shortToolChipLabel(raw)
            let kind = PebbleLiveActivityToolKind.classifyToolExpression(raw) ?? .extensionTool
            return PebbleLiveActivityToolChip(id: "\(idx)-\(label)", label: label.isEmpty ? raw : label, kind: kind)
        }
    }

    func focusAccentColor(tokens: PebbleSurfaceTokens) -> Color {
        switch phase {
        case "takeover", "approval": return tokens.busy
        case "completed": return tokens.sageInk
        case "error": return tokens.danger
        default: return botAccent
        }
    }

    func focusSurfaceColor(tokens: PebbleSurfaceTokens) -> Color {
        switch phase {
        case "takeover", "approval": return tokens.approvalSurface
        case "completed": return tokens.completedSurface
        case "error": return tokens.errorSurface
        default: return tokens.insetSurface
        }
    }

    func phaseDotColor(tokens: PebbleSurfaceTokens) -> Color {
        switch phase {
        case "takeover", "approval": return tokens.busy
        case "completed": return tokens.sageInk
        case "error": return tokens.danger
        default: return botAccent
        }
    }

    func keylineTint() -> Color {
        switch phase {
        case "takeover", "approval": return PebbleBrand.color("#ff9f0a")
        case "completed": return PebbleBrand.color("#30d158")
        case "error": return PebbleBrand.color("#ff453a")
        default: return botAccent
        }
    }

    private static let uriComponentAllowed: CharacterSet = {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-_.!~*'()")
        return allowed
    }()

    var deepLinkURL: URL? {
        if isDesktop {
            let rawTarget = (attributes.target ?? "").isEmpty ? "local" : (attributes.target ?? "local")
            let target = rawTarget.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? "local"
            let rawBot = (state.botId ?? attributes.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !rawBot.isEmpty, let encBot = rawBot.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) {
                return URL(string: "pebble://desktop?target=\(target)&bot=\(encBot)")
            }
            return URL(string: "pebble://desktop?target=\(target)")
        }
        if isMultiBot {
            if let approvalBot = activeBots.first(where: { $0.phase == "approval" || ($0.blockedSubBotCount ?? 0) > 0 }), !approvalBot.botId.isEmpty {
                let encId = approvalBot.botId.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? approvalBot.botId
                return URL(string: "pebble://bot/\(encId)")
            }
            if let first = activeBots.first, !first.botId.isEmpty {
                let encId = first.botId.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? first.botId
                return URL(string: "pebble://bot/\(encId)")
            }
            return nil
        }
        if let botId = primaryBotId, !botId.isEmpty {
            let encId = botId.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? botId
            return URL(string: "pebble://bot/\(encId)")
        }
        return nil
    }
}

// MARK: - Compact & Minimal Island Views

struct PebbleCompactLeadingView: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        if model.isMultiBot {
            HStack(spacing: 4) {
                PebbleActivityAvatarCluster(entries: model.clusterEntries, size: 19, overlap: 8, maxVisible: 2)
                Text("\(model.activeBotCount)")
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundStyle(model.phase == "approval" ? tokens.busy : tokens.text2)
            }
        } else if !model.isDesktop && model.activeSubBotCount > 0 {
            HStack(spacing: 4) {
                HStack(spacing: -6) {
                    PebbleActivityAvatar(
                        kind: model.attributes.kind,
                        botId: model.primaryBotId,
                        botAvatar: model.primaryBotAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 20,
                        compact: true,
                        badgeRingColor: nil
                    )
                    .zIndex(2)
                    if model.phase == "running" || model.phase == "approval" {
                        PebbleActivityAvatar(
                            kind: "bot",
                            botId: model.leadSubBotSeed,
                            botAvatar: model.leadSubBotAvatar,
                            botColorHex: model.blockedSubBotCount > 0 ? "#f59e0b" : model.leadSubBotHex,
                            phase: model.blockedSubBotCount > 0 ? "approval" : "running",
                            size: 14,
                            compact: true,
                            badgeRingColor: nil,
                            isSubBot: true
                        )
                        .zIndex(1)
                    }
                }
                Text("+\(model.activeSubBotCount)")
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundStyle(model.phase == "approval" ? tokens.busy : tokens.text2)
            }
        } else {
            PebbleActivityAvatar(
                kind: model.attributes.kind,
                botId: model.primaryBotId,
                botAvatar: model.primaryBotAvatar,
                botColorHex: model.botHex,
                phase: model.phase,
                size: 21,
                compact: true,
                badgeRingColor: nil
            )
        }
    }
}

struct PebbleExpandedLeadingAvatar: View {
    let model: PebbleLiveActivityModel

    var body: some View {
        if model.isMultiBot {
            PebbleActivityAvatarCluster(entries: model.clusterEntries, size: 25, overlap: 8, maxVisible: 3)
        } else if !model.isDesktop && model.activeSubBotCount > 0 && (model.phase == "running" || model.phase == "approval") {
            ZStack(alignment: .bottomTrailing) {
                PebbleActivityAvatar(
                    kind: model.attributes.kind,
                    botId: model.primaryBotId,
                    botAvatar: model.primaryBotAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 30,
                    compact: true,
                    badgeRingColor: nil
                )
                PebbleActivityAvatar(
                    kind: "bot",
                    botId: model.leadSubBotSeed,
                    botAvatar: model.leadSubBotAvatar,
                    botColorHex: model.blockedSubBotCount > 0 ? "#f59e0b" : model.leadSubBotHex,
                    phase: model.blockedSubBotCount > 0 ? "approval" : "running",
                    size: 14,
                    compact: true,
                    badgeRingColor: nil,
                    isSubBot: true
                )
                .offset(x: 4, y: 2)
            }
        } else {
            PebbleActivityAvatar(
                kind: model.attributes.kind,
                botId: model.primaryBotId,
                botAvatar: model.primaryBotAvatar,
                botColorHex: model.botHex,
                phase: model.phase,
                size: 30,
                compact: false,
                badgeRingColor: .black
            )
        }
    }
}

struct PebbleCompactTrailingIndicator: View {
    @Environment(\.isLuminanceReduced) private var isLuminanceReduced
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        switch model.phase {
        case "approval":
            Image(systemName: "checkmark.shield.fill")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(tokens.busy)
        case "takeover":
            Image(systemName: "display")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(tokens.busy)
        case "completed":
            Image(systemName: "checkmark.circle.fill")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(tokens.sageInk)
        case "error":
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(tokens.danger)
        default:
            Image(systemName: model.runningToolKind.sfSymbolName)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(model.botAccent.opacity(isLuminanceReduced ? 0.68 : 0.92))
        }
    }
}

struct PebbleMinimalView: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            if model.isMultiBot, model.clusterEntries.count >= 2 {
                let first = model.clusterEntries[0]
                let second = model.clusterEntries[1]
                ZStack {
                    PebbleActivityAvatar(kind: "bot", botId: second.botId, botAvatar: second.botAvatar, botColorHex: second.botColorHex, phase: "running", size: 14, compact: true, badgeRingColor: nil)
                        .offset(x: 3, y: 2)
                    PebbleActivityAvatar(kind: "bot", botId: first.botId, botAvatar: first.botAvatar, botColorHex: first.botColorHex, phase: "running", size: 14, compact: true, badgeRingColor: nil)
                        .offset(x: -3, y: -2)
                }
                .frame(width: 20, height: 20)
            } else {
                PebbleActivityAvatar(
                    kind: model.attributes.kind,
                    botId: model.primaryBotId,
                    botAvatar: model.primaryBotAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 20,
                    compact: true,
                    badgeRingColor: nil
                )
            }
            if model.phase != "running" {
                Circle()
                    .fill(model.phaseDotColor(tokens: tokens))
                    .frame(width: 6, height: 6)
                    .overlay(Circle().stroke(.black, lineWidth: 1.2))
                    .offset(x: 1, y: 1)
            }
        }
    }
}

// MARK: - Shared Zoned Components (Header Pill, Metrics, Focus Strip, Detail Trays, Tool Chips)

private struct PebbleActivityStatusPill: View {
    @Environment(\.isLuminanceReduced) private var isLuminanceReduced
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens
    var compact: Bool = false

    private var iconColor: Color {
        switch model.phase {
        case "approval", "takeover": return tokens.busyInk
        case "completed": return tokens.sageInk
        case "error": return tokens.danger
        default: return model.botAccent.opacity(isLuminanceReduced ? 0.72 : 0.96)
        }
    }

    private var textColor: Color {
        switch model.phase {
        case "approval", "takeover": return tokens.busyInk
        case "completed": return tokens.sageInk
        case "error": return tokens.danger
        default: return tokens.text
        }
    }

    private var fillColor: Color {
        switch model.phase {
        case "approval", "takeover": return tokens.approvalSurface
        case "completed": return tokens.completedSurface
        case "error": return tokens.errorSurface
        default: return model.botAccent.opacity(tokens.dark ? 0.18 : 0.12)
        }
    }

    var body: some View {
        HStack(spacing: compact ? 4 : 5) {
            Image(systemName: model.badgeSymbolName)
                .font(.system(size: compact ? 11 : 11.5, weight: .semibold))
                .foregroundStyle(iconColor)
            Text(model.badgeLabel)
                .font(.caption.weight(.semibold))
                .foregroundStyle(textColor)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
        }
        .padding(.horizontal, compact ? 8 : 9.5)
        .padding(.vertical, compact ? 4 : 4.5)
        .background(Capsule().fill(fillColor))
        .fixedSize(horizontal: true, vertical: false)
    }
}

private struct PebbleHeaderMetricsStrip: View {
    let metrics: [(text: String, highlighted: Bool)]
    let tokens: PebbleSurfaceTokens

    var body: some View {
        if !metrics.isEmpty {
            HStack(spacing: 4) {
                ForEach(Array(metrics.enumerated()), id: \.offset) { idx, item in
                    if idx > 0 {
                        Text("·")
                            .font(.caption2)
                            .foregroundStyle(tokens.mute.opacity(0.65))
                    }
                    Text(item.text)
                        .font(.caption2.weight(item.highlighted ? .semibold : .medium).monospacedDigit())
                        .foregroundStyle(item.highlighted ? tokens.busyInk : tokens.mute)
                        .lineLimit(1)
                }
            }
        }
    }
}

private struct PebbleActivityFocusStrip: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens
    let text: String
    let isMonospace: Bool
    let lineLimit: Int
    var compact: Bool = false

    var body: some View {
        HStack(alignment: .center, spacing: 8) {
            Capsule()
                .fill(model.focusAccentColor(tokens: tokens))
                .frame(width: 3)
                .padding(.vertical, 2)

            Image(systemName: model.badgeSymbolName)
                .font(.system(size: compact ? 11.5 : 12.5, weight: .semibold))
                .foregroundStyle(model.focusAccentColor(tokens: tokens))

            Text(text)
                .font(isMonospace ? .caption.monospaced().weight(.medium) : .subheadline.weight(.medium))
                .foregroundStyle(model.phase == "approval" || model.phase == "takeover" ? tokens.text : tokens.text2)
                .lineLimit(lineLimit)
                .truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, compact ? 9 : 11)
        .padding(.vertical, compact ? 6.5 : 8)
        .background(
            RoundedRectangle(cornerRadius: compact ? 10 : 12, style: .continuous)
                .fill(model.focusSurfaceColor(tokens: tokens))
        )
    }
}

private struct PebbleToolTrailBar: View {
    let chips: [PebbleLiveActivityToolChip]
    let tokens: PebbleSurfaceTokens
    var compact: Bool = false

    var body: some View {
        HStack(spacing: 4) {
            ForEach(Array(chips.enumerated()), id: \.element.id) { idx, chip in
                if idx > 0 {
                    Image(systemName: "chevron.right")
                        .font(.system(size: 7.5, weight: .semibold))
                        .foregroundStyle(tokens.mute.opacity(0.6))
                }
                HStack(spacing: 3.5) {
                    Image(systemName: chip.kind.sfSymbolName)
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(tokens.mute)
                    Text(chip.label)
                        .font(.caption2.monospaced())
                        .foregroundStyle(tokens.text2)
                        .lineLimit(1)
                }
                .padding(.horizontal, compact ? 5.5 : 6.5)
                .padding(.vertical, compact ? 2.5 : 3)
                .background(
                    RoundedRectangle(cornerRadius: 6, style: .continuous)
                        .fill(tokens.chipSurface)
                )
            }
            Spacer(minLength: 0)
        }
    }
}

private struct PebbleSubBotRow: View {
    let item: PebbleActivityAttributes.SubBotItem
    let hex: String
    let tokens: PebbleSurfaceTokens
    let avatarSize: CGFloat

    var body: some View {
        let isApproval = item.phase == "approval"
        let accentHex = isApproval ? "#f59e0b" : hex
        let toolKind = PebbleLiveActivityToolKind.resolve(statusText: item.statusText)

        HStack(alignment: .center, spacing: 7) {
            PebbleActivityAvatar(
                kind: "bot",
                botId: item.taskId.isEmpty ? item.label : item.taskId,
                botAvatar: item.avatar,
                botColorHex: accentHex,
                phase: item.phase,
                size: avatarSize,
                compact: true,
                badgeRingColor: nil,
                isSubBot: true
            )
            Text(item.label)
                .font(.caption.weight(.semibold))
                .foregroundStyle(isApproval ? tokens.busyInk : tokens.text)
                .lineLimit(1)
                .layoutPriority(1)
            Text(LiveActivityL10n.localizeSubBotDetail(item.statusText))
                .font(.caption.monospaced())
                .foregroundStyle(isApproval ? tokens.text : tokens.text2)
                .lineLimit(1)
                .truncationMode(.middle)
                .frame(maxWidth: .infinity, alignment: .leading)
            Image(systemName: isApproval ? "checkmark.shield.fill" : toolKind.sfSymbolName)
                .font(.system(size: 10.5, weight: .semibold))
                .foregroundStyle(isApproval ? tokens.busyInk : PebbleBrand.color(hex).opacity(0.9))
                .frame(width: 14, alignment: .center)
        }
    }
}

private struct PebbleSubBotTray: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens
    var compact: Bool = false

    var body: some View {
        VStack(alignment: .leading, spacing: compact ? 5.5 : 7) {
            ForEach(Array(model.visibleSubBots.enumerated()), id: \.element.taskId) { idx, sub in
                if idx > 0 {
                    Rectangle()
                        .fill(tokens.hairline)
                        .frame(height: 0.5)
                        .padding(.leading, compact ? 23 : 25)
                }
                PebbleSubBotRow(
                    item: sub,
                    hex: model.resolvedSubBotHex(sub),
                    tokens: tokens,
                    avatarSize: compact ? 16 : 18
                )
            }
            if model.overflowSubBotCount > 0 {
                Text(LiveActivityL10n.format("la.subbot.more", model.overflowSubBotCount))
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(tokens.mute)
                    .lineLimit(1)
                    .padding(.leading, compact ? 23 : 25)
            }
        }
        .padding(.horizontal, compact ? 9 : 11)
        .padding(.vertical, compact ? 7 : 8.5)
        .background(
            RoundedRectangle(cornerRadius: compact ? 10 : 12, style: .continuous)
                .fill(tokens.insetSurface)
        )
    }
}

private struct PebbleMultiBotRow: View {
    let item: PebbleActivityAttributes.BotItem
    let tokens: PebbleSurfaceTokens
    let detail: (text: String, symbol: String, isMonospace: Bool)
    let avatarSize: CGFloat

    var body: some View {
        let hex = PebbleBrand.resolvedBotHex(botId: item.botId, customColor: item.botColor)
        let blockedCount = item.blockedSubBotCount ?? 0
        let subCount = item.activeSubBotCount ?? 0
        let isApproval = item.phase == "approval" || blockedCount > 0

        HStack(alignment: .center, spacing: 8) {
            PebbleActivityAvatar(
                kind: "bot",
                botId: item.botId,
                botAvatar: item.botAvatar,
                botColorHex: hex,
                phase: item.phase,
                size: avatarSize,
                compact: true,
                badgeRingColor: nil
            )
            Text(item.botName.isEmpty ? item.botId : item.botName)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(tokens.text)
                .lineLimit(1)
                .layoutPriority(1)

            HStack(spacing: 4) {
                Image(systemName: detail.symbol)
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(isApproval ? tokens.busyInk : PebbleBrand.color(hex).opacity(0.9))
                Text(detail.text)
                    .font(detail.isMonospace ? .caption.monospaced() : .caption)
                    .foregroundStyle(isApproval ? tokens.busyInk : tokens.text2)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            if blockedCount > 0 {
                Text(LiveActivityL10n.format("la.subbot.approvalCount", blockedCount))
                    .font(.caption2.weight(.semibold).monospacedDigit())
                    .foregroundStyle(tokens.busyInk)
                    .padding(.horizontal, 5.5)
                    .padding(.vertical, 2)
                    .background(Capsule().fill(tokens.approvalSurface))
                    .fixedSize()
            } else if subCount > 0 {
                Text(subCount == 1 ? LiveActivityL10n.t("la.subbot.shortOne") : LiveActivityL10n.format("la.subbot.shortMany", subCount))
                    .font(.caption2.weight(.medium).monospacedDigit())
                    .foregroundStyle(tokens.mute)
                    .padding(.horizontal, 5.5)
                    .padding(.vertical, 2)
                    .background(Capsule().fill(tokens.chipSurface))
                    .fixedSize()
            }
        }
    }
}

private struct PebbleMultiBotTray: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens
    var compact: Bool = false

    var body: some View {
        VStack(alignment: .leading, spacing: compact ? 6 : 7.5) {
            ForEach(Array(model.visibleMultiBots.enumerated()), id: \.element.botId) { idx, bot in
                if idx > 0 {
                    Rectangle()
                        .fill(tokens.hairline)
                        .frame(height: 0.5)
                        .padding(.leading, compact ? 25 : 28)
                }
                PebbleMultiBotRow(
                    item: bot,
                    tokens: tokens,
                    detail: model.rowStatusDetail(for: bot),
                    avatarSize: compact ? 17 : 20
                )
            }
            if model.overflowBotCount > 0 {
                Text(LiveActivityL10n.format("la.multi.more", model.overflowBotCount))
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(tokens.mute)
                    .lineLimit(1)
                    .padding(.leading, compact ? 25 : 28)
            }
        }
        .padding(.horizontal, compact ? 9 : 11)
        .padding(.vertical, compact ? 7 : 8.5)
        .background(
            RoundedRectangle(cornerRadius: compact ? 10 : 12, style: .continuous)
                .fill(tokens.insetSurface)
        )
    }
}

// MARK: - Expanded Dynamic Island Bottom Content

struct PebbleDynamicIslandBottomView: View {
    let model: PebbleLiveActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            // Zone A: Title + compact micro-metrics (Avatar & Status Pill sit in .leading/.trailing)
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(model.title)
                    .font(.headline)
                    .foregroundStyle(tokens.text)
                    .lineLimit(1)
                Spacer(minLength: 6)
                PebbleHeaderMetricsStrip(metrics: model.headerMetrics, tokens: tokens)
            }

            if model.isMultiBot {
                // Zone C: Multi-Bot Tray
                PebbleMultiBotTray(model: model, tokens: tokens, compact: true)
            } else {
                // Zone B: Focus Strip (only when non-redundant)
                if let focus = model.focusStripContent {
                    PebbleActivityFocusStrip(
                        model: model,
                        tokens: tokens,
                        text: focus.text,
                        isMonospace: focus.isMonospace,
                        lineLimit: focus.lineLimit,
                        compact: true
                    )
                }

                // Zone C: Sub-Bot Tray or Tool Trail Chips
                if !model.visibleSubBots.isEmpty {
                    PebbleSubBotTray(model: model, tokens: tokens, compact: true)
                } else {
                    let chips = model.recentToolChips(maxCount: 3)
                    if !chips.isEmpty {
                        PebbleToolTrailBar(chips: chips, tokens: tokens, compact: true)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 6)
        .padding(.top, 6)
        .padding(.bottom, 4)
    }
}

// MARK: - Lock Screen / Banner Card

struct PebbleLockScreenView: View {
    @Environment(\.colorScheme) private var colorScheme
    let model: PebbleLiveActivityModel
    var forcedDark: Bool? = nil
    private var isDark: Bool { forcedDark ?? (colorScheme == .dark) }
    private var tokens: PebbleSurfaceTokens { PebbleSurfaceTokens(dark: isDark) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            // Zone A: Identity & Status Header
            HStack(alignment: .center, spacing: 11) {
                if model.isMultiBot {
                    PebbleActivityAvatarCluster(entries: model.clusterEntries, size: 26, overlap: 8, maxVisible: 3)
                } else {
                    PebbleActivityAvatar(
                        kind: model.attributes.kind,
                        botId: model.primaryBotId,
                        botAvatar: model.primaryBotAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 36,
                        compact: false,
                        badgeRingColor: tokens.card
                    )
                }

                VStack(alignment: .leading, spacing: 2.5) {
                    Text(model.title)
                        .font(.headline)
                        .foregroundStyle(tokens.text)
                        .lineLimit(1)
                    PebbleHeaderMetricsStrip(metrics: model.headerMetrics, tokens: tokens)
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                PebbleActivityStatusPill(model: model, tokens: tokens)
            }

            if model.isMultiBot {
                // Zone C: Multi-Bot Structured Tray
                PebbleMultiBotTray(model: model, tokens: tokens)
            } else {
                // Zone B: Active Focus Strip (only when non-redundant)
                if let focus = model.focusStripContent {
                    PebbleActivityFocusStrip(
                        model: model,
                        tokens: tokens,
                        text: focus.text,
                        isMonospace: focus.isMonospace,
                        lineLimit: focus.lineLimit
                    )
                }

                // Zone C: Sub-Bot Structured Tray OR Tool Trail Chips
                if !model.visibleSubBots.isEmpty {
                    PebbleSubBotTray(model: model, tokens: tokens)
                } else {
                    let chips = model.recentToolChips(maxCount: 3)
                    if !chips.isEmpty {
                        PebbleToolTrailBar(chips: chips, tokens: tokens)
                    }
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
    }
}

// MARK: - Widget Configuration

struct PebbleLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: PebbleActivityAttributes.self) { context in
            let model = PebbleLiveActivityModel(context: context)
            PebbleLockScreenView(model: model)
                .widgetURL(model.deepLinkURL)
                .activityBackgroundTint(PebbleBrand.adaptiveCardTint)
                .activitySystemActionForegroundColor(.primary)
        } dynamicIsland: { context in
            let model = PebbleLiveActivityModel(context: context)
            let darkTokens = PebbleSurfaceTokens(dark: true)
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    PebbleExpandedLeadingAvatar(model: model)
                        .padding(.leading, 4)
                }
                DynamicIslandExpandedRegion(.trailing) {
                    PebbleActivityStatusPill(model: model, tokens: darkTokens, compact: true)
                        .padding(.trailing, 4)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    PebbleDynamicIslandBottomView(model: model, tokens: darkTokens)
                }
            } compactLeading: {
                PebbleCompactLeadingView(model: model, tokens: darkTokens)
            } compactTrailing: {
                PebbleCompactTrailingIndicator(model: model, tokens: darkTokens)
                    .padding(.trailing, 2)
            } minimal: {
                PebbleMinimalView(model: model, tokens: darkTokens)
            }
            .keylineTint(model.keylineTint())
            .widgetURL(model.deepLinkURL)
        }
    }
}
