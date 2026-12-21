import SwiftUI
struct SettingsSidebarView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    var compact = true

    private var backLabel: String {
        if let ret = router.settingsReturnToBotInfo,
           let bot = hub.bot(for: ret.botId) {
            return bot.displayName
        }
        return hub.t("backToChat")
    }

    var body: some View {
        if compact {
            List {
                ForEach(SettingsGroup.allCases) { group in
                    let tabs = group.tabs.filter { hub.visibleSettingsTabs.contains($0) }
                    if !tabs.isEmpty {
                        Section {
                            ForEach(tabs) { tab in
                                Button { router.selectSettingsTab(tab) } label: {
                                    HStack(spacing: 8) {
                                        tabLabel(tab).foregroundStyle(p.text)
                                        Spacer(minLength: 4)
                                        Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                                    }.frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                                }.listRowBackground(p.formCard)
                            }
                        } header: { Text(hub.t(group.titleKey)).font(AppFont.sectionHeader).foregroundStyle(p.mute) }
                    }
                }
                if !hub.bots.isEmpty {
                    Section {
                        ForEach(Array(hub.bots.enumerated()), id: \.element.id) { idx, bot in
                            Button { router.selectSettingsBot(bot.id, compact: true) } label: {
                                HStack(spacing: 10) {
                                    BotAvatar(id: bot.id, size: 22, index: idx, avatar: bot.avatar, color: bot.color)
                                    Text(bot.displayName).foregroundStyle(p.text).lineLimit(1)
                                    Spacer(minLength: 4)
                                    Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                                }.frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
                            }.listRowBackground(p.formCard)
                        }
                    } header: { Text(hub.t("settingsGroupBots")).font(AppFont.sectionHeader).foregroundStyle(p.mute) }
                }
            }.hubColumnList(compact: true, page: p.page).hubListSectionSpacing(12).contentMargins(.top, 8, for: .scrollContent).navigationTitle(hub.t("settings")).inlineNavTitle()
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    ForEach(SettingsGroup.allCases) { group in
                        let tabs = group.tabs.filter { hub.visibleSettingsTabs.contains($0) }
                        if !tabs.isEmpty {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(hub.t(group.titleKey)).font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 12).padding(.top, 2)
                                ForEach(tabs) { tab in
                                    let active = router.botInfoBotId == nil && (router.settingsTab ?? .general) == tab
                                    Button { router.selectSettingsTab(tab) } label: { tabLabel(tab).font(AppFont.font(.body, weight: active ? .semibold : .regular)).foregroundStyle(active ? p.text : p.text2).padding(.vertical, 9).padding(.horizontal, 12).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous)) }.buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 12)).accessibilityAddTraits(active ? .isSelected : [])
                                }
                            }
                        }
                    }
                    if !hub.bots.isEmpty {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(hub.t("settingsGroupBots")).font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 12).padding(.top, 2)
                            ForEach(Array(hub.bots.enumerated()), id: \.element.id) { idx, bot in
                                let botActive = router.botInfoBotId == bot.id
                                Button { router.selectSettingsBot(bot.id, compact: false) } label: {
                                    HStack(spacing: 8) {
                                        BotAvatar(id: bot.id, size: 20, index: idx, avatar: bot.avatar, color: bot.color)
                                        Text(bot.displayName).font(AppFont.font(.body, weight: botActive ? .semibold : .regular)).foregroundStyle(botActive ? p.text : p.text2).lineLimit(1)
                                        Spacer(minLength: 4)
                                        Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                                    }
                                    .padding(.vertical, 9).padding(.horizontal, 12)
                                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                                    .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                }
                                .buttonStyle(HubListRowButtonStyle(selected: botActive, cornerRadius: 12))
                                .accessibilityAddTraits(botActive ? .isSelected : [])
                                .accessibilityIdentifier("settings.bot.\(bot.id)")
                            }
                        }
                    }
                }.padding(.horizontal, 12).padding(.top, 4).padding(.bottom, 12)
            }.navigationTitle(hub.t("settings")).inlineNavTitle()
            .toolbar {
                ToolbarItem(placement: .hubSidebarLeading) {
                    Button { router.requestExitSettings() } label: { Label(backLabel, systemImage: "chevron.left").labelStyle(.iconOnly) }.disabled(router.settingsSaving).help(backLabel).accessibilityLabel(backLabel)
                }
            }.sensoryFeedback(.selection, trigger: router.settingsTab)
        }
    }
    @ViewBuilder private func tabLabel(_ tab: SettingsTab) -> some View {
        if tab == .routines && hub.totalRoutineErrors > 0 {
            HStack(spacing: 6) {
                Label(hub.t(tab.titleKey), systemImage: tab.icon)
                Spacer(minLength: 4)
                Tag(text: "\(hub.totalRoutineErrors)", bg: p.pink, fg: p.pinkInk)
            }
        } else { Label(hub.t(tab.titleKey), systemImage: tab.icon) }
    }
}
