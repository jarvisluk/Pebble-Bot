import ActivityKit
import CoreText
import SwiftUI
import UIKit
import WidgetKit

private enum PebbleDotsFont {
    static let brightName = "PebbleDotsBright"
    static let midName = "PebbleDotsMid"
    static let dimName = "PebbleDotsDim"

    static let isReady: Bool = {
        let names = [brightName, midName, dimName]
        for name in names where UIFont(name: name, size: 10) == nil {
            if let url = Bundle.main.url(forResource: name, withExtension: "ttf") {
                CTFontManagerRegisterFontsForURL(url as CFURL, .process, nil)
            }
        }
        return names.allSatisfy { UIFont(name: $0, size: 10) != nil }
    }()
}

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
        if trimmed.hasPrefix("Running ") {
            let tool = String(trimmed.dropFirst("Running ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
            if !tool.isEmpty { return tool }
        }
        return localizeStatus(trimmed)
    }
}

private struct ActivityModel {
    let context: ActivityViewContext<PebbleActivityAttributes>

    var isDesktop: Bool { context.attributes.kind == "desktop" }
    var phase: String { context.state.phase }
    var startedDate: Date { context.state.startedDate }
    var isActive: Bool { phase == "running" || phase == "takeover" || phase == "approval" }
    var activeBots: [PebbleActivityAttributes.BotItem] {
        guard !isDesktop else { return [] }
        return context.state.bots ?? []
    }
    var activeBotCount: Int { max(context.state.totalActiveBots ?? 0, activeBots.count) }
    var isMultiBot: Bool { !isDesktop && isActive && activeBotCount >= 2 && activeBots.count >= 2 }

    var primaryBotId: String? {
        if let id = context.state.botId, !id.isEmpty { return id }
        if let first = activeBots.first, !first.botId.isEmpty { return first.botId }
        return context.attributes.botId
    }
    var primaryBotName: String? {
        if let name = context.state.botName, !name.isEmpty { return name }
        if let first = activeBots.first, !first.botName.isEmpty { return first.botName }
        return context.attributes.botName
    }
    var primaryBotAvatar: String? {
        if let avatar = context.state.botAvatar, !avatar.isEmpty { return avatar }
        if let first = activeBots.first, let avatar = first.botAvatar, !avatar.isEmpty { return avatar }
        return context.attributes.botAvatar
    }
    var primaryBotColor: String? {
        if let color = context.state.botColor, !color.isEmpty { return color }
        if let first = activeBots.first, let color = first.botColor, !color.isEmpty { return color }
        return context.attributes.botColor
    }
    var botHex: String {
        if isDesktop { return PebbleBrand.brandHex }
        return PebbleBrand.resolvedBotHex(botId: primaryBotId, customColor: primaryBotColor)
    }
    var botAccent: Color { PebbleBrand.color(botHex) }

    var visibleSubBots: [PebbleActivityAttributes.SubBotItem] {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return [] }
        return Array((context.state.subBots ?? []).prefix(3))
    }
    var activeSubBotCount: Int {
        guard !isDesktop, phase != "completed" else { return 0 }
        return max(context.state.activeTaskCount ?? 0, visibleSubBots.count + (context.state.overflowSubBotCount ?? 0))
    }
    var overflowSubBotCount: Int {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return 0 }
        if let explicit = context.state.overflowSubBotCount, explicit > 0 { return explicit }
        return max(0, activeSubBotCount - visibleSubBots.count)
    }
    var blockedSubBotCount: Int {
        guard !isDesktop, phase != "completed" else { return 0 }
        if let explicit = context.state.blockedSubBotCount, explicit > 0 { return explicit }
        return visibleSubBots.reduce(0) { $0 + ($1.phase == "approval" ? 1 : 0) }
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

    var subBotHeaderMeta: String? {
        guard !isDesktop, phase != "completed", activeSubBotCount > 0 else { return nil }
        if isMultiBot {
            return activeSubBotCount == 1
                ? LiveActivityL10n.t("la.subbot.shortOne")
                : LiveActivityL10n.format("la.subbot.shortMany", activeSubBotCount)
        }
        if blockedSubBotCount > 0 {
            let working = max(0, activeSubBotCount - blockedSubBotCount)
            if working > 0 {
                return LiveActivityL10n.format("la.subbot.mixedMeta", blockedSubBotCount, working)
            }
            return LiveActivityL10n.format("la.subbot.approvalCount", blockedSubBotCount)
        }
        return activeSubBotCount == 1
            ? LiveActivityL10n.t("la.subbot.workingOne")
            : LiveActivityL10n.format("la.subbot.workingMany", activeSubBotCount)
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
            let resolved = (context.attributes.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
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

    func phaseTextColor(tokens: PebbleSurfaceTokens) -> Color {
        switch phase {
        case "takeover", "approval": return tokens.busyInk
        case "completed": return tokens.sageInk
        case "error": return tokens.danger
        default: return tokens.text2
        }
    }

    var statusLine: String {
        if phase == "takeover", let reason = context.state.takeoverReason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty {
            return LiveActivityL10n.localizeStatus(reason)
        }
        if phase == "approval" {
            if let summary = context.state.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
                return summary
            }
            if blockedSubBotCount > 0, visibleSubBots.contains(where: { $0.phase == "approval" }) {
                let rawStatus = context.state.statusText.trimmingCharacters(in: .whitespacesAndNewlines)
                if rawStatus.isEmpty || rawStatus == "Approval required" {
                    return LiveActivityL10n.t("la.subbot.waitingConfirm")
                }
            }
        }
        if phase == "completed", let summary = context.state.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
            return LiveActivityL10n.localizeStatus(summary)
        }
        return LiveActivityL10n.localizeStatus(context.state.statusText)
    }

    func rowStatusText(for item: PebbleActivityAttributes.BotItem) -> String {
        if item.phase == "approval" {
            let sum = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !sum.isEmpty { return sum }
            if (item.blockedSubBotCount ?? 0) > 0 { return LiveActivityL10n.t("la.status.approval") }
            return LiveActivityL10n.t("la.status.approval")
        }
        let localized = LiveActivityL10n.localizeStatus(item.statusText)
        return localized
    }

    var recentToolTrail: String {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return "" }
        guard visibleSubBots.count <= 2 && overflowSubBotCount == 0 else { return "" }
        var items = (context.state.recentTools ?? [])
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !items.isEmpty else { return "" }
        if phase == "running", let last = items.last {
            let raw = context.state.statusText.trimmingCharacters(in: .whitespacesAndNewlines)
            if raw.contains(last) { items.removeLast() }
        }
        guard !items.isEmpty else { return "" }
        return items.suffix(4).joined(separator: " › ")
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
            let rawTarget = (context.attributes.target ?? "").isEmpty ? "local" : (context.attributes.target ?? "local")
            let target = rawTarget.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? "local"
            let rawBot = (context.state.botId ?? context.attributes.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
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

private struct PebbleRunningDots: View {
    @Environment(\.isLuminanceReduced) private var isLuminanceReduced
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let color: Color
    let startedDate: Date
    let compact: Bool

    private var fontSize: CGFloat { compact ? 10.0 : 11.8 }
    private var cellWidth: CGFloat { compact ? 25.0 : 29.5 }
    private var cellHeight: CGFloat { compact ? 10.0 : 11.8 }

    var body: some View {
        if !isLuminanceReduced && !reduceMotion && PebbleDotsFont.isReady {
            ZStack {
                dotTimerLayer(fontName: "PebbleDotsBright", opacity: 1.00)
                dotTimerLayer(fontName: "PebbleDotsMid", opacity: 0.58)
                dotTimerLayer(fontName: "PebbleDotsDim", opacity: 0.28)
            }
            .environment(\.layoutDirection, .leftToRight)
            .frame(width: cellWidth, height: cellHeight, alignment: .trailing)
            .clipped()
            .accessibilityHidden(true)
        } else {
            staticFallbackDots
        }
    }

    private func dotTimerLayer(fontName: String, opacity: Double) -> some View {
        Text(startedDate, style: .timer)
            .font(.custom(fontName, fixedSize: fontSize))
            .foregroundStyle(color.opacity(opacity))
            .multilineTextAlignment(.trailing)
            .lineLimit(1)
            .frame(width: cellWidth * 12, height: cellHeight, alignment: .trailing)
    }

    private var staticFallbackDots: some View {
        let dotSize: CGFloat = compact ? 5.5 : 6.5
        let gap: CGFloat = compact ? 3.5 : 4.0
        return HStack(spacing: gap) {
            Circle().fill(color).frame(width: dotSize, height: dotSize)
            Circle().fill(color.opacity(0.28)).frame(width: dotSize, height: dotSize)
            Circle().fill(color.opacity(0.58)).frame(width: dotSize, height: dotSize)
        }
        .accessibilityHidden(true)
    }
}

private struct PebbleCompactLeadingView: View {
    let model: ActivityModel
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
                HStack(spacing: -7) {
                    PebbleActivityAvatar(
                        kind: model.context.attributes.kind,
                        botId: model.primaryBotId,
                        botAvatar: model.primaryBotAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 21,
                        compact: true,
                        badgeRingColor: nil
                    )
                    .zIndex(2)
                    if model.phase == "running" {
                        PebbleActivityAvatar(
                            kind: "bot",
                            botId: model.leadSubBotSeed,
                            botAvatar: model.leadSubBotAvatar,
                            botColorHex: model.leadSubBotHex,
                            phase: "running",
                            size: 14.5,
                            compact: true,
                            badgeRingColor: nil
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
                kind: model.context.attributes.kind,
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

private struct PebbleExpandedLeadingAvatar: View {
    let model: ActivityModel

    var body: some View {
        if model.isMultiBot {
            PebbleActivityAvatarCluster(entries: model.clusterEntries, size: 26, overlap: 9, maxVisible: 3)
        } else if !model.isDesktop && model.activeSubBotCount > 0 && model.phase == "running" {
            ZStack(alignment: .bottomTrailing) {
                PebbleActivityAvatar(
                    kind: model.context.attributes.kind,
                    botId: model.primaryBotId,
                    botAvatar: model.primaryBotAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 31,
                    compact: true,
                    badgeRingColor: nil
                )
                PebbleActivityAvatar(
                    kind: "bot",
                    botId: model.leadSubBotSeed,
                    botAvatar: model.leadSubBotAvatar,
                    botColorHex: model.leadSubBotHex,
                    phase: "running",
                    size: 13.5,
                    compact: true,
                    badgeRingColor: nil
                )
                .offset(x: 3, y: 2)
            }
        } else {
            PebbleActivityAvatar(
                kind: model.context.attributes.kind,
                botId: model.primaryBotId,
                botAvatar: model.primaryBotAvatar,
                botColorHex: model.botHex,
                phase: model.phase,
                size: 32,
                compact: false,
                badgeRingColor: .black
            )
        }
    }
}

private struct PebbleCompactTrailingIndicator: View {
    let model: ActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        switch model.phase {
        case "approval":
            Image(systemName: "checkmark.shield.fill").font(.caption.weight(.semibold)).foregroundStyle(tokens.busy)
        case "takeover":
            Image(systemName: "display").font(.caption.weight(.semibold)).foregroundStyle(tokens.busy)
        case "completed":
            Image(systemName: "checkmark.circle.fill").font(.caption.weight(.semibold)).foregroundStyle(tokens.sageInk)
        case "error":
            Image(systemName: "exclamationmark.triangle.fill").font(.caption.weight(.semibold)).foregroundStyle(tokens.danger)
        default:
            PebbleRunningDots(color: model.botAccent, startedDate: model.startedDate, compact: true)
        }
    }
}

private struct PebbleActivityStatusBadge: View {
    let model: ActivityModel
    let tokens: PebbleSurfaceTokens

    var body: some View {
        if model.phase == "running" {
            PebbleRunningDots(color: model.botAccent, startedDate: model.startedDate, compact: false)
        } else {
            HStack(spacing: 5) {
                switch model.phase {
                case "approval":
                    Image(systemName: "checkmark.shield.fill").font(.caption).foregroundStyle(tokens.busyInk)
                case "takeover":
                    Image(systemName: "display").font(.caption).foregroundStyle(tokens.busyInk)
                case "completed":
                    Image(systemName: "checkmark.circle.fill").font(.caption).foregroundStyle(tokens.sageInk)
                case "error":
                    Image(systemName: "exclamationmark.triangle.fill").font(.caption).foregroundStyle(tokens.danger)
                default:
                    Circle().fill(model.botAccent).frame(width: 6, height: 6)
                }
                Text(model.phaseLabel)
                    .font(.caption.weight(.medium))
                    .foregroundStyle(model.phaseTextColor(tokens: tokens))
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
            }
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
        HStack(alignment: .center, spacing: 8) {
            PebbleActivityAvatar(
                kind: "bot",
                botId: item.taskId.isEmpty ? item.label : item.taskId,
                botAvatar: item.avatar,
                botColorHex: isApproval ? "#f59e0b" : hex,
                phase: item.phase,
                size: avatarSize,
                compact: true,
                badgeRingColor: nil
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
                .truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            if isApproval {
                Image(systemName: "checkmark.shield.fill")
                    .font(.caption2)
                    .foregroundStyle(tokens.busyInk)
            } else {
                Circle()
                    .fill(PebbleBrand.color(hex))
                    .frame(width: 5.5, height: 5.5)
            }
        }
    }
}

private struct PebbleMultiBotRow: View {
    let item: PebbleActivityAttributes.BotItem
    let tokens: PebbleSurfaceTokens
    let statusText: String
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
                .font(.subheadline.weight(.medium))
                .foregroundStyle(tokens.text)
                .lineLimit(1)
                .layoutPriority(1)
            Text(statusText)
                .font(.subheadline)
                .foregroundStyle(isApproval ? tokens.busyInk : tokens.text2)
                .lineLimit(1)
                .truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            if blockedCount > 0 {
                Text(LiveActivityL10n.format("la.subbot.approvalCount", blockedCount))
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(tokens.busyInk)
                    .fixedSize()
            } else if isApproval {
                Image(systemName: "checkmark.shield.fill")
                    .font(.caption2)
                    .foregroundStyle(tokens.busyInk)
            } else if subCount > 0 {
                Text(subCount == 1 ? LiveActivityL10n.t("la.subbot.shortOne") : LiveActivityL10n.format("la.subbot.shortMany", subCount))
                    .font(.caption2)
                    .foregroundStyle(tokens.mute)
                    .fixedSize()
            } else {
                Circle()
                    .fill(PebbleBrand.color(hex))
                    .frame(width: 5.5, height: 5.5)
            }
        }
    }
}

private struct PebbleActivityHairline: View {
    let dark: Bool
    var body: some View {
        Rectangle()
            .fill(dark ? Color.white.opacity(0.09) : Color.black.opacity(0.08))
            .frame(height: 1)
    }
}

struct PebbleLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: PebbleActivityAttributes.self) { context in
            let model = ActivityModel(context: context)
            PebbleLockScreenView(model: model)
                .widgetURL(model.deepLinkURL)
                .activityBackgroundTint(PebbleBrand.adaptiveCardTint)
                .activitySystemActionForegroundColor(.primary)
        } dynamicIsland: { context in
            let model = ActivityModel(context: context)
            let darkTokens = PebbleSurfaceTokens(dark: true)
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    PebbleExpandedLeadingAvatar(model: model)
                        .padding(.leading, 4)
                }
                DynamicIslandExpandedRegion(.trailing) {
                    PebbleActivityStatusBadge(model: model, tokens: darkTokens)
                        .padding(.trailing, 4)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: 7) {
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(model.title)
                                .font(.headline)
                                .foregroundStyle(darkTokens.text)
                                .lineLimit(1)
                            Spacer(minLength: 6)
                            if let meta = model.subBotHeaderMeta {
                                Text(meta)
                                    .font(.caption)
                                    .foregroundStyle(model.blockedSubBotCount > 0 ? darkTokens.busyInk : darkTokens.mute)
                                    .lineLimit(1)
                            }
                        }

                        if model.isMultiBot {
                            PebbleActivityHairline(dark: true)
                            VStack(alignment: .leading, spacing: 6) {
                                ForEach(model.visibleMultiBots, id: \.botId) { bot in
                                    PebbleMultiBotRow(
                                        item: bot,
                                        tokens: darkTokens,
                                        statusText: model.rowStatusText(for: bot),
                                        avatarSize: 16
                                    )
                                }
                            }
                            if model.overflowBotCount > 0 {
                                Text(LiveActivityL10n.format("la.multi.more", model.overflowBotCount))
                                    .font(.caption2)
                                    .foregroundStyle(darkTokens.mute)
                                    .lineLimit(1)
                            }
                        } else {
                            Text(model.statusLine)
                                .font(.subheadline)
                                .foregroundStyle(darkTokens.text2)
                                .lineLimit(1)

                            if !model.visibleSubBots.isEmpty {
                                PebbleActivityHairline(dark: true)
                                VStack(alignment: .leading, spacing: 6) {
                                    ForEach(model.visibleSubBots, id: \.taskId) { sub in
                                        PebbleSubBotRow(
                                            item: sub,
                                            hex: model.resolvedSubBotHex(sub),
                                            tokens: darkTokens,
                                            avatarSize: 16
                                        )
                                    }
                                }
                                if model.overflowSubBotCount > 0 {
                                    Text(LiveActivityL10n.format("la.subbot.more", model.overflowSubBotCount))
                                        .font(.caption2)
                                        .foregroundStyle(darkTokens.mute)
                                        .lineLimit(1)
                                }
                            }

                            if !model.recentToolTrail.isEmpty {
                                HStack(spacing: 6) {
                                    Text(LiveActivityL10n.t("la.recentTools"))
                                        .font(.caption2.weight(.medium))
                                        .foregroundStyle(darkTokens.mute)
                                        .fixedSize()
                                    Text(model.recentToolTrail)
                                        .font(.caption2.monospaced())
                                        .foregroundStyle(darkTokens.mute)
                                        .lineLimit(1)
                                        .truncationMode(.head)
                                }
                                .padding(.top, 1)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 8)
                    .padding(.top, 6)
                    .padding(.bottom, 4)
                }
            } compactLeading: {
                PebbleCompactLeadingView(model: model, tokens: darkTokens)
            } compactTrailing: {
                PebbleCompactTrailingIndicator(model: model, tokens: darkTokens)
                    .padding(.trailing, 2)
            } minimal: {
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
                            kind: context.attributes.kind,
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
                            .fill(model.phaseDotColor(tokens: darkTokens))
                            .frame(width: 6, height: 6)
                            .overlay(Circle().stroke(.black, lineWidth: 1.2))
                            .offset(x: 1, y: 1)
                    }
                }
            }
            .keylineTint(model.keylineTint())
            .widgetURL(model.deepLinkURL)
        }
    }
}

private struct PebbleLockScreenView: View {
    @Environment(\.colorScheme) private var colorScheme
    let model: ActivityModel
    private var isDark: Bool { colorScheme == .dark }
    private var tokens: PebbleSurfaceTokens { PebbleSurfaceTokens(dark: isDark) }

    var body: some View {
        let context = model.context
        if model.isMultiBot {
            VStack(alignment: .leading, spacing: 9) {
                HStack(alignment: .center, spacing: 10) {
                    PebbleActivityAvatarCluster(entries: model.clusterEntries, size: 24, overlap: 8, maxVisible: 3)
                    Text(model.title)
                        .font(.headline)
                        .foregroundStyle(tokens.text)
                        .lineLimit(1)
                    Spacer(minLength: 8)
                    if let meta = model.subBotHeaderMeta, model.phase == "running" {
                        Text(meta)
                            .font(.caption)
                            .foregroundStyle(tokens.mute)
                            .lineLimit(1)
                    }
                    PebbleActivityStatusBadge(model: model, tokens: tokens)
                }
                PebbleActivityHairline(dark: isDark)
                VStack(alignment: .leading, spacing: 7) {
                    ForEach(model.visibleMultiBots, id: \.botId) { bot in
                        PebbleMultiBotRow(
                            item: bot,
                            tokens: tokens,
                            statusText: model.rowStatusText(for: bot),
                            avatarSize: 18
                        )
                    }
                }
                if model.overflowBotCount > 0 {
                    Text(LiveActivityL10n.format("la.multi.more", model.overflowBotCount))
                        .font(.caption2)
                        .foregroundStyle(tokens.mute)
                        .lineLimit(1)
                }
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 15)
        } else if !model.visibleSubBots.isEmpty {
            VStack(alignment: .leading, spacing: 9) {
                HStack(alignment: .center, spacing: 12) {
                    PebbleActivityAvatar(
                        kind: context.attributes.kind,
                        botId: model.primaryBotId,
                        botAvatar: model.primaryBotAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 38,
                        compact: false,
                        badgeRingColor: tokens.card
                    )
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .center, spacing: 8) {
                            Text(model.title)
                                .font(.headline)
                                .foregroundStyle(tokens.text)
                                .lineLimit(1)
                            Spacer(minLength: 6)
                            if let meta = model.subBotHeaderMeta, model.phase == "running" {
                                Text(meta)
                                    .font(.caption)
                                    .foregroundStyle(tokens.mute)
                                    .lineLimit(1)
                            }
                            PebbleActivityStatusBadge(model: model, tokens: tokens)
                        }
                        Text(model.statusLine)
                            .font(.subheadline)
                            .foregroundStyle(tokens.text2)
                            .lineLimit(1)
                    }
                }
                PebbleActivityHairline(dark: isDark)
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(model.visibleSubBots, id: \.taskId) { sub in
                        PebbleSubBotRow(
                            item: sub,
                            hex: model.resolvedSubBotHex(sub),
                            tokens: tokens,
                            avatarSize: 17
                        )
                    }
                }
                if model.overflowSubBotCount > 0 {
                    Text(LiveActivityL10n.format("la.subbot.more", model.overflowSubBotCount))
                        .font(.caption2)
                        .foregroundStyle(tokens.mute)
                        .lineLimit(1)
                }
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 15)
        } else {
            HStack(alignment: .center, spacing: 14) {
                PebbleActivityAvatar(
                    kind: context.attributes.kind,
                    botId: model.primaryBotId,
                    botAvatar: model.primaryBotAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 42,
                    compact: false,
                    badgeRingColor: tokens.card
                )
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .center, spacing: 10) {
                        Text(model.title)
                            .font(.headline)
                            .foregroundStyle(tokens.text)
                            .lineLimit(1)
                        Spacer(minLength: 8)
                        PebbleActivityStatusBadge(model: model, tokens: tokens)
                    }
                    Text(model.statusLine)
                        .font(.subheadline)
                        .foregroundStyle(tokens.text2)
                        .lineLimit(1)
                    if !model.recentToolTrail.isEmpty {
                        HStack(spacing: 6) {
                            Text(LiveActivityL10n.t("la.recentTools"))
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(tokens.mute)
                                .fixedSize()
                            Text(model.recentToolTrail)
                                .font(.caption2.monospaced())
                                .foregroundStyle(tokens.mute)
                                .lineLimit(1)
                                .truncationMode(.head)
                        }
                        .padding(.top, 1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 16)
        }
    }
}
