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

    var botHex: String {
        if isDesktop { return PebbleBrand.brandHex }
        return PebbleBrand.resolvedBotHex(
            botId: context.attributes.botId,
            customColor: context.attributes.botColor
        )
    }

    var botAccent: Color { PebbleBrand.color(botHex) }

    var title: String {
        if isDesktop {
            let resolved = (context.attributes.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let base = LiveActivityL10n.t("la.desktop.title")
            return resolved.isEmpty || resolved == "local" ? base : "\(base) · \(resolved)"
        }
        return context.attributes.botName ?? context.attributes.botId ?? "Pebble"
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

    var recentToolTrail: String {
        guard !isDesktop, phase != "completed" else { return "" }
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
            return URL(string: "pebble://desktop?target=\(target)")
        }
        if let botId = context.attributes.botId, !botId.isEmpty {
            let encId = botId.addingPercentEncoding(withAllowedCharacters: Self.uriComponentAllowed) ?? botId
            return URL(string: "pebble://bot/\(encId)")
        }
        return nil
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
                    PebbleActivityAvatar(
                        kind: context.attributes.kind,
                        botId: context.attributes.botId,
                        botAvatar: context.attributes.botAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 32,
                        compact: false,
                        badgeRingColor: .black
                    )
                    .padding(.leading, 4)
                }

                DynamicIslandExpandedRegion(.trailing) {
                    Group {
                        if model.isActive {
                            HStack(spacing: 5) {
                                Circle()
                                    .fill(dotColor)
                                    .frame(width: 6, height: 6)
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
                    VStack(alignment: .leading, spacing: 5) {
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
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 8)
                    .padding(.top, 6)
                    .padding(.bottom, 4)
                }
            } compactLeading: {
                PebbleActivityAvatar(
                    kind: context.attributes.kind,
                    botId: context.attributes.botId,
                    botAvatar: context.attributes.botAvatar,
                    botColorHex: model.botHex,
                    phase: model.phase,
                    size: 21,
                    compact: true,
                    badgeRingColor: nil
                )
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
                    PebbleActivityAvatar(
                        kind: context.attributes.kind,
                        botId: context.attributes.botId,
                        botAvatar: context.attributes.botAvatar,
                        botColorHex: model.botHex,
                        phase: model.phase,
                        size: 20,
                        compact: true,
                        badgeRingColor: nil
                    )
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

        HStack(alignment: .center, spacing: 14) {
            PebbleActivityAvatar(
                kind: context.attributes.kind,
                botId: context.attributes.botId,
                botAvatar: context.attributes.botAvatar,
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
