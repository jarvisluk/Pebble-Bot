import SwiftUI

struct SettingsSidebarView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var compact = true

    var body: some View {
        if compact {
            let rowFill = p.dark ? Color(hex: "#1c1c1e") : p.card
            List {
                ForEach(SettingsGroup.allCases) { group in
                    Section {
                        ForEach(group.tabs) { tab in
                            NavigationLink(value: tab) {
                                tabLabel(tab)
                            }
                            .listRowBackground(rowFill)
                        }
                    } header: {
                        Text(hub.t(group.titleKey))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.mute)
                    }
                }
            }
            .navigationDestination(for: SettingsTab.self) { tab in
                SettingsView(tab: tab)
            }
            .navigationDestination(item: Binding(
                get: { compact && router.inSettings ? router.settingsTab : nil },
                set: { router.settingsTab = $0 }
            )) { tab in
                SettingsView(tab: tab)
            }
            .hubColumnList(compact: true, page: p.page)
            .hubListSectionSpacing(12)
            .contentMargins(.top, 8, for: .scrollContent)
            .navigationTitle(hub.t("settings"))
            .inlineNavTitle()
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    ForEach(SettingsGroup.allCases) { group in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(hub.t(group.titleKey))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .padding(.horizontal, 12)
                                .padding(.top, 2)
                            ForEach(group.tabs) { tab in
                                let active = (router.settingsTab ?? .general) == tab
                                Button {
                                    router.selectSettingsTab(tab)
                                } label: {
                                    tabLabel(tab)
                                        .font(AppFont.font(.body, weight: active ? .semibold : .regular))
                                        .foregroundStyle(active ? p.text : p.text2)
                                        .padding(.vertical, 9)
                                        .padding(.horizontal, 12)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .background(
                                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                                .fill(active ? Color.primary.opacity(p.dark ? 0.14 : 0.08) : Color.clear)
                                        )
                                        .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                }
                .padding(.horizontal, 12)
                .padding(.top, 4)
                .padding(.bottom, 12)
            }
            .hubSafeAreaBar(edge: .top) {
                HStack {
                    Button {
                        router.requestExitSettings()
                    } label: {
                        Image(systemName: "chevron.left")
                            .font(AppFont.font(.cardTitle, weight: .medium))
                            .foregroundStyle(p.text)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(router.settingsSaving)
                    .help(hub.t("backToChat"))
                    Spacer()
                    Text(hub.t("settings"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer()
                    Color.clear.frame(width: 28, height: 28)
                }
                .padding(.horizontal, 12)
                .padding(.top, 2)
                .padding(.bottom, 8)
            }
            .navigationTitle("")
            .inlineNavTitle()
        }
    }

    @ViewBuilder
    private func tabLabel(_ tab: SettingsTab) -> some View {
        if tab == .routines && hub.totalRoutineErrors > 0 {
            HStack(spacing: 6) {
                Label(hub.t(tab.titleKey), systemImage: tab.icon)
                Spacer(minLength: 4)
                Tag(text: "\(hub.totalRoutineErrors)", bg: p.pink, fg: p.pinkInk)
            }
        } else {
            Label(hub.t(tab.titleKey), systemImage: tab.icon)
        }
    }
}
