import ActivityKit
import SwiftUI
import WidgetKit

private enum LiveActivityL10n {
    static func t(_ key: String) -> String {
        let code = PebbleSharedStore.isEnglish ? "en" : "zh-Hans"
        if let path = Bundle.main.path(forResource: code, ofType: "lproj"),
           let bundle = Bundle(path: path) {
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
        guard !PebbleSharedStore.isEnglish else { return trimmed }

        switch trimmed {
        case "Thinking…", "Thinking...":
            return t("la.status.thinking")
        case "Running":
            return t("la.status.running")
        case "Approval required":
            return t("la.status.approval")
        case "Waiting for takeover":
            return t("la.status.takeover")
        case "Takeover completed", "Takeover resolved":
            return t("la.status.takeoverDone")
        case "Automation resumed":
            return t("la.status.resumed")
        case "Completed":
            return t("la.status.completed")
        case "Task completed", "Task finished":
            return t("la.status.taskDone")
        default:
            if trimmed.hasPrefix("Running ") {
                let tool = String(trimmed.dropFirst("Running ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
                if !tool.isEmpty {
                    return format("la.status.runningTool", tool)
                }
            }
            return trimmed
        }
    }
}

private struct ActivityModel {
    let context: ActivityViewContext<PebbleActivityAttributes>

    var isDesktop: Bool { context.attributes.kind == "desktop" }
    var phase: String { context.state.phase }
    var isActive: Bool {
        phase == "running" || phase == "takeover" || phase == "approval"
    }

    var activeBots: [PebbleActivityAttributes.BotItem] {
        guard !isDesktop else { return [] }
        return context.state.bots ?? []
    }

    var activeBotCount: Int {
        max(context.state.totalActiveBots ?? 0, activeBots.count)
    }

    var isMultiBot: Bool {
        !isDesktop && isActive && activeBotCount >= 2 && activeBots.count >= 2
    }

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
        return PebbleBrand.resolvedBotHex(
            botId: primaryBotId,
            customColor: primaryBotColor
        )
    }

    var botAccent: Color { PebbleBrand.color(botHex) }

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

    var visibleMultiBots: [PebbleActivityAttributes.BotItem] {
        Array(activeBots.prefix(3))
    }

    var overflowBotCount: Int {
        max(0, activeBotCount - visibleMultiBots.count)
    }

    var title: String {
        if isDesktop {
            let resolved = (context.attributes.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let base = LiveActivityL10n.t("la.desktop.title")
            return resolved.isEmpty || resolved == "local" ? base : "\(base) · \(resolved)"
        }
        if isMultiBot {
            return LiveActivityL10n.format("la.multi.working", activeBotCount)
        }
        return primaryBotName ?? primaryBotId ?? "Pebble"
    }

    var phasePrefix: String? {
        switch phase {
        case "approval": return LiveActivityL10n.t("la.phase.approval")
        case "takeover": return LiveActivityL10n.t("la.phase.takeover")
        case "error": return LiveActivityL10n.t("la.phase.error")
        default: return nil
        }
    }

    var statusLine: String {
        if phase == "takeover", let reason = context.state.takeoverReason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty {
            return LiveActivityL10n.localizeStatus(reason)
        }
        if phase == "approval", let summary = context.state.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
            return summary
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
            return LiveActivityL10n.t("la.status.approval")
        }
        return LiveActivityL10n.localizeStatus(item.statusText)
    }

    var recentToolTrail: String {
        guard !isDesktop, !isMultiBot, phase != "completed" else { return "" }
        var items = (context.state.recentTools ?? [])
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !items.isEmpty else { return "" }
        if phase == "running", let last = items.last {
            let raw = context.state.statusText.trimmingCharacters(in: .whitespacesAndNewlines)
            if raw.contains(last) {
                items.removeLast()
            }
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
            if !rawBot.isEmpty,
               let encBot = rawBot.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) {
                return URL(string: "pebble://desktop?target=\(target)&bot=\(encBot)")
            }
            return URL(string: "pebble://desktop?target=\(target)")
        }
        if isMultiBot {
            if let approvalBot = activeBots.first(where: { $0.phase == "approval" }), !approvalBot.botId.isEmpty {
                let encId = approvalBot.botId.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? approvalBot.botId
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

private struct PebbleMultiBotRow: View {
    let item: PebbleActivityAttributes.BotItem
    let tokens: PebbleSurfaceTokens
    let statusText: String
    let avatarSize: CGFloat

    var body: some View {
        let hex = PebbleBrand.resolvedBotHex(botId: item.botId, customColor: item.botColor)
        let isApproval = item.phase == "approval"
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

            Group {
                if isApproval {
                    Text("\(LiveActivityL10n.t("la.phase.approval")) · ")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(tokens.busy)
                    + Text(statusText)
                        .font(.subheadline)
                        .foregroundStyle(tokens.text2)
                } else {
                    Text(statusText)
                        .font(.subheadline)
                        .foregroundStyle(tokens.text2)
                }
            }
            .lineLimit(1)
            .truncationMode(.tail)
            .frame(maxWidth: .infinity, alignment: .leading)

            if isApproval {
                Image(systemName: "checkmark.shield.fill")
                    .font(.caption2)
                    .foregroundStyle(tokens.busy)
            } else {
                Circle()
                    .fill(PebbleBrand.color(hex))
                    .frame(width: 5, height: 5)
            }
        }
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
            let dotColor = model.phaseDotColor(tokens: darkTokens)

            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    if model.isMultiBot {
                        PebbleActivityAvatarCluster(
                            entries: model.clusterEntries,
                            size: 26,
                            overlap: 9,
                            maxVisible: 3
                        )
                        .padding(.leading, 4)
                    } else {
                        PebbleActivityAvatar(
                            kind: context.attributes.kind,
                            botId: model.primaryBotId,
                            botAvatar: model.primaryBotAvatar,
                            botColorHex: model.botHex,
                            phase: model.phase,
                            size: 32,
                            compact: false,
                            badgeRingColor: .black
                        )
                        .padding(.leading, 4)
                    }
                }

                DynamicIslandExpandedRegion(.trailing) {
                    Group {
                        if model.isActive {
                            HStack(spacing: 5) {
                                if model.phase == "approval" {
                                    Image(systemName: "checkmark.shield.fill")
                                        .font(.caption)
                                        .foregroundStyle(darkTokens.busy)
                                } else {
                                    Circle()
                                        .fill(dotColor)
                                        .frame(width: 6, height: 6)
                                }
                                Text(timerInterval: context.state.startedDate...Date.distantFuture, countsDown: false)
                                    .font(.subheadline.monospacedDigit().weight(.medium))
                                    .foregroundStyle(darkTokens.text)
                                    .multilineTextAlignment(.trailing)
                            }
                            .fixedSize()
                        } else {
                            Image(systemName: model.phase == "error" ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                                .font(.body.weight(.semibold))
                                .foregroundStyle(dotColor)
                        }
                    }
                    .padding(.trailing, 4)
                }

                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: model.isMultiBot ? 6 : 5) {
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(model.title)
                                .font(.headline)
                                .foregroundStyle(darkTokens.text)
                                .lineLimit(1)

                            Spacer(minLength: 6)

                            if let prefix = model.phasePrefix {
                                Text(prefix)
                                    .font(.caption.weight(.medium))
                                    .foregroundStyle(dotColor)
                                    .fixedSize()
                            }
                        }

                        if model.isMultiBot {
                            VStack(alignment: .leading, spacing: 5) {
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
                if model.isMultiBot {
                    HStack(spacing: 4) {
                        PebbleActivityAvatarCluster(
                            entries: model.clusterEntries,
                            size: 19,
                            overlap: 8,
                            maxVisible: 2
                        )
                        Text("\(model.activeBotCount)")
                            .font(.caption2.monospacedDigit().weight(.semibold))
                            .foregroundStyle(darkTokens.text2)
                    }
                } else {
                    PebbleActivityAvatar(
                        kind: context.attributes.kind,
                        botId: model.primaryBotId,
                        botAvatar: model.primaryBotAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 21,
                        compact: true,
                        badgeRingColor: nil
                    )
                }
            } compactTrailing: {
                if model.isActive {
                    HStack(spacing: 3) {
                        if model.phase == "approval" {
                            Image(systemName: "checkmark.shield.fill")
                                .font(.caption2)
                                .foregroundStyle(darkTokens.busy)
                        } else if model.phase == "takeover" {
                            Image(systemName: "display")
                                .font(.caption2)
                                .foregroundStyle(darkTokens.busy)
                        } else {
                            Circle()
                                .fill(model.botAccent)
                                .frame(width: 5, height: 5)
                        }
                        Text(timerInterval: context.state.startedDate...Date.distantFuture, countsDown: false)
                            .font(.caption2.monospacedDigit().weight(.medium))
                            .foregroundStyle(darkTokens.text)
                            .frame(maxWidth: 40, alignment: .trailing)
                    }
                } else {
                    Image(systemName: model.phase == "error" ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(model.phaseDotColor(tokens: darkTokens))
                }
            } minimal: {
                ZStack(alignment: .bottomTrailing) {
                    if model.isMultiBot, model.clusterEntries.count >= 2 {
                        let first = model.clusterEntries[0]
                        let second = model.clusterEntries[1]
                        ZStack {
                            PebbleActivityAvatar(
                                kind: "bot",
                                botId: second.botId,
                                botAvatar: second.botAvatar,
                                botColorHex: second.botColorHex,
                                phase: "running",
                                size: 14,
                                compact: true,
                                badgeRingColor: nil
                            )
                            .offset(x: 3, y: 2)
                            PebbleActivityAvatar(
                                kind: "bot",
                                botId: first.botId,
                                botAvatar: first.botAvatar,
                                botColorHex: first.botColorHex,
                                phase: "running",
                                size: 14,
                                compact: true,
                                badgeRingColor: nil
                            )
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

    private var tokens: PebbleSurfaceTokens {
        PebbleSurfaceTokens(dark: colorScheme == .dark)
    }

    var body: some View {
        let context = model.context
        let dotColor = model.phaseDotColor(tokens: tokens)

        if model.isMultiBot {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .center, spacing: 10) {
                    PebbleActivityAvatarCluster(
                        entries: model.clusterEntries,
                        size: 24,
                        overlap: 8,
                        maxVisible: 3
                    )

                    Text(model.title)
                        .font(.headline)
                        .foregroundStyle(tokens.text)
                        .lineLimit(1)

                    Spacer(minLength: 8)

                    HStack(spacing: 5) {
                        if model.phase == "approval" {
                            Image(systemName: "checkmark.shield.fill")
                                .font(.caption)
                                .foregroundStyle(tokens.busy)
                        } else {
                            Circle()
                                .fill(dotColor)
                                .frame(width: 6, height: 6)
                        }
                        Text(timerInterval: context.state.startedDate...Date.distantFuture, countsDown: false)
                            .font(.subheadline.monospacedDigit().weight(.medium))
                            .foregroundStyle(tokens.text)
                            .multilineTextAlignment(.trailing)
                    }
                    .fixedSize()
                }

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
        } else {
            HStack(alignment: .center, spacing: 14) {
                PebbleActivityAvatar(
                    kind: context.attributes.kind,
                    botId: model.primaryBotId,
                    botAvatar: model.primaryBotAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 44,
                    compact: false,
                    badgeRingColor: tokens.card
                )

                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        Text(model.title)
                            .font(.headline)
                            .foregroundStyle(tokens.text)
                            .lineLimit(1)

                        Spacer(minLength: 8)

                        if model.isActive {
                            HStack(spacing: 5) {
                                Circle()
                                    .fill(dotColor)
                                    .frame(width: 6, height: 6)
                                Text(timerInterval: context.state.startedDate...Date.distantFuture, countsDown: false)
                                    .font(.subheadline.monospacedDigit().weight(.medium))
                                    .foregroundStyle(tokens.text)
                                    .multilineTextAlignment(.trailing)
                            }
                            .fixedSize()
                        } else {
                            Image(systemName: model.phase == "error" ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                                .font(.body.weight(.semibold))
                                .foregroundStyle(dotColor)
                        }
                    }

                    Group {
                        if let prefix = model.phasePrefix {
                            Text("\(prefix) · ")
                                .font(.subheadline.weight(.medium))
                                .foregroundStyle(dotColor)
                            + Text(model.statusLine)
                                .font(.subheadline)
                                .foregroundStyle(tokens.text2)
                        } else {
                            Text(model.statusLine)
                                .font(.subheadline)
                                .foregroundStyle(tokens.text2)
                        }
                    }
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
