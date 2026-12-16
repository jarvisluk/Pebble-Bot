import SwiftUI

enum BotInfoSection: String, CaseIterable, Identifiable, Hashable {
    case overview
    case instructions
    case model
    case workspace
    case advanced

    var id: String { rawValue }

    var titleKey: String {
        switch self {
        case .overview: return "botNavOverview"
        case .instructions: return "botNavInstructions"
        case .model: return "botNavModel"
        case .workspace: return "botNavWorkspace"
        case .advanced: return "botNavAdvanced"
        }
    }

    var icon: String {
        switch self {
        case .overview: return "person.text.rectangle"
        case .instructions: return "doc.text"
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

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? 0 }
    private var bot: BotStatus? { hub.bots.first { $0.id == botId } }
    private var backLabel: String {
        if case .settings = router.botInfoReturnTarget {
            return hub.t("settings")
        }
        return hub.t("backToChat")
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 4) {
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
            }

            bottomStatusSummary
        }
        .navigationTitle(bot?.displayName ?? botId)
        .inlineNavTitle()
        .toolbar {
            ToolbarItem(placement: .hubSidebarLeading) {
                Button {
                    router.requestCloseBotInfo()
                } label: {
                    Label(backLabel, systemImage: "chevron.left").labelStyle(.iconOnly)
                }
                .disabled(router.botInfoSaving)
                .help(backLabel)
                .accessibilityLabel(backLabel)
                .accessibilityIdentifier("botInfo.back")
            }
        }
        .sensoryFeedback(.selection, trigger: router.botInfoSection)
    }

    @ViewBuilder
    private var bottomStatusSummary: some View {
        let session = bot?.session
        let turns = session?.turnCount ?? 0
        let cost = String(format: "$%.4f", session?.totalCostUsd ?? 0)
        let fillState: ContextFillState? = session.flatMap {
            computeContextFillState(
                session: $0,
                fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: bot?.sessionContext)
            )
        }
        VStack(alignment: .leading, spacing: 8) {
            Rectangle()
                .fill(Color.primary.opacity(p.dark ? 0.11 : 0.08))
                .frame(height: 0.5)
            VStack(alignment: .leading, spacing: 6) {
                if let fillState {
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
                HStack(spacing: 12) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(hub.t("statTurns"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Text("\(turns)")
                            .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                            .foregroundStyle(p.text2)
                    }
                    Spacer(minLength: 4)
                    VStack(alignment: .trailing, spacing: 1) {
                        Text(hub.t("statCost"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Text(cost)
                            .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                            .foregroundStyle(p.text2)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 12)
        }
    }
}
