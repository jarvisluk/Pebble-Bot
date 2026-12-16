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
    var compact = false

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? 0 }
    private var bot: BotStatus? { hub.bots.first { $0.id == botId } }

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
        .frame(width: 204)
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
