import SwiftUI

enum BotInfoSection: String, CaseIterable, Identifiable, Hashable {
    case overview
    case instructions
    case routines
    case memory
    case model
    case workspace
    case advanced

    var id: String { rawValue }

    var titleKey: String {
        switch self {
        case .overview: return "botNavOverview"
        case .instructions: return "botNavInstructions"
        case .routines: return "tabRoutines"
        case .memory: return "tabMemory"
        case .model: return "botNavModel"
        case .workspace: return "botNavWorkspace"
        case .advanced: return "botNavAdvanced"
        }
    }

    var icon: String {
        switch self {
        case .overview: return "person.text.rectangle"
        case .instructions: return "doc.text"
        case .routines: return "clock.arrow.2.circlepath"
        case .memory: return "brain"
        case .model: return "cpu"
        case .workspace: return "folder"
        case .advanced: return "slider.horizontal.3"
        }
    }
}

struct BotInfoSidebarView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    var botId: String
    var compact = false

    private var botIndex: Int { hub.botIndex(for: botId) ?? 0 }
    private var bot: BotStatus? { hub.bot(for: botId) }
    private var routines: [RoutineItem] { hub.routines[botId] ?? [] }
    private var featuredRoutine: RoutineItem? {
        if let running = routines.first(where: { $0.running == true }) { return running }
        if let errItem = routines.first(where: { $0.enabled != false && $0.isErrorActive }) { return errItem }
        let withRun = routines.compactMap { rt -> (RoutineItem, String)? in
            guard let stamp = rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt, !stamp.isEmpty else { return nil }
            return (rt, stamp)
        }
        if let latest = withRun.max(by: { $0.1 < $1.1 })?.0 { return latest }
        return routines.first(where: { $0.enabled != false }) ?? routines.first
    }

    private func routineStatusInfo(_ rt: RoutineItem) -> (text: String, color: Color, showDot: Bool) {
        if rt.running == true { return (hub.t("rtStatusRunning"), p.sageInk, true) }
        if rt.isErrorActive { return (hub.t("rtStatusError"), p.danger, true) }
        if rt.isErrorAcked { return (hub.t("rtErrorAcked"), p.mute, false) }
        if rt.enabled != true { return (hub.t("rtDisabled"), p.mute, false) }
        switch rt.lastRun?.status {
        case "ok": return (hub.t("rtStatusOk"), p.sageInk, true)
        case "silent": return (hub.t("rtStatusSilent"), p.mute, false)
        default: return (hub.t("rtFilterEnabled"), p.sageInk, true)
        }
    }

    private func routineTimingSummary(_ rt: RoutineItem) -> String {
        let lastStamp = fastFormatShortTime(rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt)
        if !lastStamp.isEmpty { return hub.t("rtLastRun", ["time": lastStamp]) }
        let nextStamp = (rt.enabled ?? false) ? fastFormatShortTime(rt.nextRunAt) : ""
        if !nextStamp.isEmpty { return hub.t("rtNextAt", ["time": nextStamp]) }
        return ""
    }

    @ViewBuilder
    private var routineStatusRow: some View {
        Button {
            router.botInfoSection = .routines
            if compact { router.botInfoCompactSection = .routines }
        } label: {
            if let rt = featuredRoutine {
                let st = routineStatusInfo(rt)
                let timing = routineTimingSummary(rt)
                HStack(spacing: 8) {
                    Image(systemName: "clock.arrow.2.circlepath")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(st.color)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(rt.name ?? rt.id)
                                .font(AppFont.font(.secondary, weight: .medium))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                            StatusIndicator(text: st.text, color: st.color, showDot: st.showDot)
                        }
                        if !timing.isEmpty {
                            Text(timing)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: 4)
                    if routines.count > 1 {
                        Text("\(routines.count)")
                            .font(AppFont.font(.caption, weight: .medium, design: .monospaced))
                            .foregroundStyle(p.mute)
                    }
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            } else {
                HStack(spacing: 8) {
                    Image(systemName: "clock.arrow.2.circlepath")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    Text(hub.t("tabRoutines"))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(p.text)
                    Text("·")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    Text(hub.t("rtEmpty"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("botInfo.routineStatus")
    }

    var body: some View {
        if compact {
            List {
                if let bot {
                    Section {
                        HStack(spacing: 12) {
                            BotAvatar(id: botId, size: 48, index: botIndex, avatar: bot.avatar, color: bot.color)
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(bot.displayName)
                                        .font(AppFont.font(.cardTitle, weight: .semibold))
                                        .foregroundStyle(p.text)
                                        .lineLimit(1)
                                    if let tag = bot.tag?.trimmingCharacters(in: .whitespacesAndNewlines), !tag.isEmpty {
                                        Text(tag)
                                            .font(AppFont.font(.caption, weight: .medium))
                                            .foregroundStyle(p.text2)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(p.s1, in: Capsule())
                                            .lineLimit(1)
                                    }
                                }
                                Text("@\(botId)")
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 0)
                        }
                        .padding(.vertical, 2)
                        .listRowBackground(p.formCard)

                        routineStatusRow
                            .padding(.vertical, 2)
                            .listRowBackground(p.formCard)

                        if let session = bot.session,
                           let fillState = computeContextFillState(
                               session: session,
                               fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: bot.sessionContext)
                           ) {
                            VStack(alignment: .leading, spacing: 6) {
                                HStack(spacing: 6) {
                                    Text(hub.t("ctxCurrentContext"))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                    Spacer(minLength: 4)
                                    Text("\(fillState.pct)%")
                                        .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                                        .foregroundStyle(fillState.level == .high ? p.danger : (fillState.level == .warn ? p.busyInk : p.text2))
                                }
                                ContextFillBarView(state: fillState)
                            }
                            .padding(.vertical, 2)
                            .listRowBackground(p.formCard)
                        }
                    }
                }

                BotPinnedArtifactsSection(botId: botId, inList: true)

                Section {
                    ForEach(BotInfoSection.allCases) { section in
                        Button {
                            router.botInfoSection = section
                            router.botInfoCompactSection = section
                        } label: {
                            HStack(spacing: 8) {
                                Label(hub.t(section.titleKey), systemImage: section.icon)
                                    .foregroundStyle(p.text)
                                Spacer(minLength: 4)
                                Image(systemName: "chevron.right")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                        }
                        .listRowBackground(p.formCard)
                        .accessibilityIdentifier("botInfo.nav.\(section.rawValue)")
                    }
                }
            }
            .hubColumnList(compact: true, page: p.page)
            .hubListSectionSpacing(12)
            .contentMargins(.top, 8, for: .scrollContent)
            .navigationTitle(bot?.displayName ?? botId)
            .inlineNavTitle()
            .task(id: "\(botId)-\(hub.isConnected)") {
                guard hub.isConnected else { return }
                async let rtFetch: [RoutineItem]? = try? await hub.fetchRoutines(botId)
                async let pinFetch: [PinnedArtifact]? = try? await hub.fetchPinnedArtifacts(botId)
                _ = await (rtFetch, pinFetch)
            }
        } else {
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                if let bot {
                    HStack(spacing: 10) {
                        BotAvatar(id: botId, size: 34, index: botIndex, avatar: bot.avatar, color: bot.color)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(bot.displayName)
                                .font(AppFont.font(.body, weight: .semibold))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                            Text("@\(botId)")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)

                    routineStatusRow
                        .padding(.horizontal, 12)
                        .padding(.vertical, 7)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .padding(.horizontal, 4)
                        .padding(.bottom, 6)
                }

                ForEach(BotInfoSection.allCases) { section in
                    let active = router.botInfoSection == section
                    Button {
                        router.botInfoSection = section
                    } label: {
                        Label(hub.t(section.titleKey), systemImage: section.icon)
                            .font(AppFont.font(.body, weight: active ? .semibold : .regular))
                            .foregroundStyle(active ? p.text : p.text2)
                            .padding(.vertical, 9)
                            .padding(.horizontal, 12)
                            .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                            .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 12))
                    .accessibilityAddTraits(active ? .isSelected : [])
                    .accessibilityIdentifier("botInfo.nav.\(section.rawValue)")
                }
            }
            .padding(.horizontal, 12)
            .padding(.top, 4)
            .padding(.bottom, 12)

            Spacer(minLength: 0)

            bottomStatusSummary
        }
        .frame(width: HubSplitColumnLayout.botInfoNavWidth)
        .frame(maxHeight: .infinity)
        .sensoryFeedback(.selection, trigger: router.botInfoSection)
        }
    }

    @ViewBuilder
    private var bottomStatusSummary: some View {
        if let session = bot?.session,
           let fillState = computeContextFillState(
               session: session,
               fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: bot?.sessionContext)
           ) {
            VStack(alignment: .leading, spacing: 8) {
                Rectangle()
                    .fill(Color.primary.opacity(p.dark ? 0.11 : 0.08))
                    .frame(height: 0.5)
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        Text(hub.t("ctxCurrentContext"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Spacer(minLength: 4)
                        Text("\(fillState.pct)%")
                            .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                            .foregroundStyle(fillState.level == .high ? p.danger : (fillState.level == .warn ? p.busyInk : p.text2))
                    }
                    ContextFillBarView(state: fillState)
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 12)
            }
        }
    }
}
