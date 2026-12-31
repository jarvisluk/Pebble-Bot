import SwiftUI

struct SettingsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dismiss) private var dismiss

    var tab: SettingsTab = .local
    @State private var saving = false
    @State private var error = ""
    @State private var saved = ""
    @State private var memoryCandidateCount = 0
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var alertTargetTab: SettingsTab? = nil
    @State private var alertTargetBotId: String? = nil
    @State private var alertLeaveRequested = false
    @State private var saveErrorMessage: String? = nil
    @State private var saveFeedbackSeq = 0
    @State private var selectedProjectId: String? = nil
    @State private var activeProjectSheet: ProjectSheetRoute? = nil
    @State private var vaultQuery = ""

    private var hasSubTabs: Bool {
        switch tab {
        case .models, .memory, .bots, .diagnostics:
            return true
        case .devices:
            return router.devicesSelectedHostId != "overview"
        default:
            return false
        }
    }

    @ViewBuilder
    private var subTabBar: some View {
        switch tab {
        case .models:
            HubSegmentedPicker(
                selection: Binding(get: { router.modelsSubTab }, set: { router.modelsSubTab = $0 }),
                options: [
                    (.routing, hub.t("modelsSubRouting")),
                    (.mcp, hub.t("modelsSubMcp")),
                    (.usage, hub.t("modelsSubUsage")),
                ]
            )
        case .memory:
            HubSegmentedPicker(
                selection: Binding(get: { router.memorySubTab }, set: { router.memorySubTab = $0 }),
                options: [
                    (.items, memoryCandidateCount > 0 ? "\(hub.t("memorySubItems")) (\(memoryCandidateCount))" : hub.t("memorySubItems")),
                    (.profile, hub.t("memorySubProfile")),
                    (.policy, hub.t("memorySubPolicy")),
                    (.context, hub.t("memorySubContext")),
                ]
            )
        case .bots:
            HubSegmentedPicker(
                selection: Binding(get: { router.botsSubTab }, set: { router.botsSubTab = $0 }),
                options: [(.active, hub.t("botsSubActive")), (.trash, hub.t("botsSubTrash"))]
            )
        case .devices:
            if router.devicesSelectedHostId != "overview" {
                HubSegmentedPicker(
                    selection: Binding(get: { router.devicesHostSubTab }, set: { router.devicesHostSubTab = $0 }),
                    options: [
                        (.node, hub.t("devicesSubNode")),
                        (.desktop, hub.t("devicesSubDesktop")),
                        (.network, hub.t("devicesSubNetwork")),
                        (.maintenance, hub.t("devicesSubMaintenance")),
                    ]
                )
            }
        case .diagnostics:
            HubSegmentedPicker(
                selection: Binding(get: { router.diagnosticsSubTab }, set: { router.diagnosticsSubTab = $0 }),
                options: [
                    (.logs, hub.t("diagSubLogs")),
                    (.cache, hub.t("diagSubCache")),
                    (.eval, hub.t("diagSubEval")),
                ]
            )
        default:
            EmptyView()
        }
    }

    @ViewBuilder
    private var activeTabContent: some View {
        switch tab {
        case .local:
            SettingsSystemTab()
        case .voice:
            SettingsVoiceTab()
        case .chat:
            SettingsGeneralTab()
        case .models:
            SettingsModelsTab(error: $error, saved: $saved, confirm: $confirm)
        case .memory:
            SettingsMemoryTab(error: $error, saved: $saved, confirm: $confirm, candidateCountOut: $memoryCandidateCount)
        case .bots:
            SettingsBotsTab()
        case .projects:
            SettingsProjectsTab(error: $error, saved: $saved, confirm: $confirm, selectedProjectId: $selectedProjectId, activeSheet: $activeProjectSheet)
        case .routines:
            SettingsRoutinesTab(error: $error, saved: $saved, confirm: $confirm)
        case .vault:
            SettingsVaultTab(error: $error, saved: $saved, confirm: $confirm, query: $vaultQuery)
        case .devices:
            SettingsNetworkTab(error: $error, saved: $saved, confirm: $confirm)
        case .diagnostics:
            SettingsDeveloperDiagTab(error: $error, saved: $saved, confirm: $confirm)
        }
    }

    private var settingsForm: some View {
        Form {
            if compact && hasSubTabs {
                Section {
                    subTabBar
                        .hubChromelessFormRow()
                }
            }
            if !error.isEmpty { Section { StatusText(text: error) } }
            if !saved.isEmpty { Section { StatusText(text: saved, error: false) } }
            activeTabContent
        }
        .hubSettingsForm(topScrollFade: !hasSubTabs || compact)
        .animation(nil, value: tab)
        .hubSafeAreaBar(isPresented: hasSubTabs && !compact, edge: .top, fadeColor: p.page) {
            if hasSubTabs && !compact {
                subTabBar
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .frame(minWidth: 240, maxWidth: 720)
                    .frame(maxWidth: .infinity)
            }
        }
        .navigationTitle(hub.t(tab.titleKey))
        .hubSettingsNavTitleDisplayMode(compact: compact)
        .hubCompactSearchable(enabled: compact && tab == .vault, text: $vaultQuery, prompt: hub.t("vaultSearchPh"))
    }

    var body: some View {
        settingsForm
        .navigationDestination(item: $selectedProjectId) { id in
            ProjectDetailDestinationView(projectId: id, selectedProjectId: $selectedProjectId, activeSheet: $activeProjectSheet, error: $error, saved: $saved)
        }
        .sheet(item: $activeProjectSheet) { route in
            ProjectSheetContentView(route: route, selectedProjectId: $selectedProjectId, activeSheet: $activeProjectSheet, error: $error, saved: $saved)
                .hubSheetFrame(width: route.sheetSize.width, height: route.sheetSize.height)
        }
        .navigationBarBackButtonHidden(compact && router.settingsDirty)
        .toolbar {
            if compact && router.settingsDirty {
                ToolbarItem(placement: .hubLeading) {
                    Button { router.requestLeaveSettings = true } label: {
                        Label(hub.t("back"), systemImage: "chevron.left")
                    }
                    .disabled(saving)
                }
            }
            if tab == .memory && router.memorySubTab == .context && router.settingsDirty && hub.isConnected {
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        guard !saving else { return }
                        Task {
                            let ok = await runSaveAction()
                            if !ok { await presentSaveError() }
                        }
                    } label: {
                        HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
                    }
                    .disabled(!router.settingsDirty || saving)
                }
            }
        }
        .alert(hub.t("unsavedTitle"), isPresented: $showUnsavedAlert) {
            Button(hub.t((alertTargetTab != nil || alertTargetBotId != nil) ? "saveAndSwitch" : "saveAndLeave")) {
                guard !saving else { return }
                let target = alertTargetTab
                let targetBot = alertTargetBotId
                let leaving = alertLeaveRequested
                clearUnsavedPrompt()
                Task {
                    let ok = await runSaveAction()
                    guard ok else {
                        await presentSaveError(afterAlertDismiss: true)
                        return
                    }
                    if let target {
                        router.settingsTab = target
                    } else if let targetBot {
                        router.openBotInfoFromSettings(targetBot, compact: compact)
                    } else if leaving {
                        finishLeave()
                    }
                }
            }
            Button(hub.t("discardChanges"), role: .destructive) {
                let target = alertTargetTab
                let targetBot = alertTargetBotId
                let leaving = alertLeaveRequested
                clearUnsavedPrompt()
                router.settingsDiscardAction?()
                router.settingsDirty = false
                if let target {
                    router.settingsTab = target
                } else if let targetBot {
                    router.openBotInfoFromSettings(targetBot, compact: compact)
                } else if leaving {
                    finishLeave()
                }
            }
            Button(hub.t("cancel"), role: .cancel) { clearUnsavedPrompt() }
        } message: {
            Text(hub.t("unsavedDesc"))
        }
        .confirmAlert($confirm)
        .ownerPINPromptAlert(scope: .settings)
        .background {
            Color.clear
                .alert(
                    hub.t("saveFailed"),
                    isPresented: Binding(get: { saveErrorMessage != nil }, set: { if !$0 { saveErrorMessage = nil } }),
                    presenting: saveErrorMessage
                ) { _ in
                    Button(hub.t("close"), role: .cancel) {}
                } message: { msg in
                    Text(msg)
                }
        }
        .onAppear {
            if !hub.visibleSettingsTabs.contains(tab) { router.settingsTab = .local }
        }
        .onChange(of: hub.visibleSettingsTabs) { _, visible in
            if !visible.contains(tab) { router.settingsTab = .local }
        }
        .onDisappear {
            if !router.inSettings || router.settingsTab != tab {
                router.clearSettingsHandlers(for: tab)
            }
        }
        .onChange(of: tab) { _, _ in
            error = ""
            saved = ""
            saveErrorMessage = nil
            selectedProjectId = nil
            activeProjectSheet = nil
            vaultQuery = ""
        }
        .onChange(of: router.requestLeaveSettings) { _, req in
            if req {
                router.requestLeaveSettings = false
                guard !saving else { return }
                alertLeaveRequested = true
                alertTargetTab = nil
                alertTargetBotId = nil
                showUnsavedAlert = true
            }
        }
        .onChange(of: router.pendingSettingsTab) { _, next in
            if let next {
                router.pendingSettingsTab = nil
                guard !saving else { return }
                alertTargetTab = next
                alertTargetBotId = nil
                alertLeaveRequested = false
                showUnsavedAlert = true
            }
        }
        .onChange(of: router.pendingSettingsBotId) { _, nextBot in
            if let nextBot {
                router.pendingSettingsBotId = nil
                guard !saving else { return }
                alertTargetBotId = nextBot
                alertTargetTab = nil
                alertLeaveRequested = false
                showUnsavedAlert = true
            }
        }
        .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private func runSaveAction() async -> Bool {
        hubDismissKeyboard()
        saving = true
        router.settingsSaving = true
        defer {
            saving = false
            router.settingsSaving = false
        }
        let ok = await router.settingsSaveAction?() ?? true
        if ok { saveFeedbackSeq += 1 }
        return ok
    }

    private func presentSaveError(afterAlertDismiss: Bool = false) async {
        let msg = error.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolved = msg.isEmpty ? hub.t("saveFailed") : msg
        if afterAlertDismiss {
            try? await Task.sleep(nanoseconds: 250_000_000)
            guard !Task.isCancelled else { return }
        }
        saveErrorMessage = resolved
    }

    private func clearUnsavedPrompt() {
        showUnsavedAlert = false
        alertTargetTab = nil
        alertTargetBotId = nil
        alertLeaveRequested = false
        router.requestLeaveSettings = false
        router.pendingSettingsTab = nil
        router.pendingSettingsBotId = nil
    }

    private func finishLeave() {
        if compact {
            router.clearSettingsDirty()
            dismiss()
        } else {
            router.leaveSettings()
        }
    }
}
