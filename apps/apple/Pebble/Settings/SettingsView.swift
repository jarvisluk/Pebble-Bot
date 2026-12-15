import SwiftUI

struct SettingsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dismiss) private var dismiss

    var tab: SettingsTab = .general

    @State private var saving = false
    @State private var error = ""
    @State private var saved = ""
    @State private var memoryCandidateCount = 0
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var alertTargetTab: SettingsTab? = nil
    @State private var alertLeaveRequested = false
    @State private var saveErrorMessage: String? = nil
    @State private var saveFeedbackSeq = 0
    @State private var selectedProjectId: String? = nil
    @State private var activeProjectSheet: ProjectSheetRoute? = nil

    private var hasSubTabs: Bool {
        tab == .context || tab == .memory || tab == .vault
    }

    @ViewBuilder
    private var subTabBar: some View {
        switch tab {
        case .context:
            HubSegmentedPicker(
                selection: Binding(
                    get: { router.contextSubTab },
                    set: { router.contextSubTab = $0 }
                ),
                options: [
                    (.policy, hub.t("ctxSubPolicy")),
                    (.diagnostics, hub.t("ctxSubDiagnostics")),
                ]
            )
        case .memory:
            HubSegmentedPicker(
                selection: Binding(
                    get: { router.memorySubTab },
                    set: { router.memorySubTab = $0 }
                ),
                options: [
                    (.content, memoryCandidateCount > 0 ? "\(hub.t("memSubContent")) (\(memoryCandidateCount))" : hub.t("memSubContent")),
                    (.engine, hub.t("memSubEngine")),
                ]
            )
        case .vault:
            HubSegmentedPicker(
                selection: Binding(
                    get: { router.vaultSubTab },
                    set: { router.vaultSubTab = $0 }
                ),
                options: [
                    (.credentials, hub.t("vaultSubCredentials")),
                    (.bridge, hub.t("vaultSubBridge")),
                ]
            )
        default:
            EmptyView()
        }
    }

    var body: some View {
        let baseForm = Form {
            if !error.isEmpty {
                Section { StatusText(text: error) }
            }
            if !saved.isEmpty {
                Section { StatusText(text: saved, error: false) }
            }
            switch tab {
            case .general:
                SettingsGeneralTab()
            case .models:
                SettingsModelsTab(error: $error, saved: $saved, confirm: $confirm)
            case .context:
                SettingsContextTab(error: $error, saved: $saved, confirm: $confirm)
            case .memory:
                SettingsMemoryTab(error: $error, saved: $saved, confirm: $confirm, candidateCountOut: $memoryCandidateCount)
            case .routines:
                SettingsRoutinesTab(error: $error, saved: $saved, confirm: $confirm)
            case .desktop:
                SettingsDesktopTab(error: $error, saved: $saved)
            case .remote:
                SettingsNetworkTab(error: $error, saved: $saved, confirm: $confirm)
            case .projects:
                SettingsProjectsTab(
                    error: $error,
                    saved: $saved,
                    confirm: $confirm,
                    selectedProjectId: $selectedProjectId,
                    activeSheet: $activeProjectSheet
                )
            case .vault:
                SettingsVaultTab(error: $error, saved: $saved, confirm: $confirm)
            }
        }
        .hubSettingsForm(topScrollFade: !hasSubTabs)

        Group {
            if hasSubTabs {
                baseForm.hubSafeAreaBar(edge: .top, fadeColor: p.page) {
                    subTabBar
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)
                        .frame(maxWidth: 720)
                        .frame(maxWidth: .infinity)
                }
            } else {
                baseForm
            }
        }
        .navigationTitle(hub.t(tab.titleKey))
        .inlineNavTitle()
        .navigationDestination(item: $selectedProjectId) { id in
            ProjectDetailDestinationView(
                projectId: id,
                selectedProjectId: $selectedProjectId,
                activeSheet: $activeProjectSheet,
                error: $error,
                saved: $saved
            )
        }
        .sheet(item: $activeProjectSheet) { route in
            ProjectSheetContentView(
                route: route,
                selectedProjectId: $selectedProjectId,
                activeSheet: $activeProjectSheet,
                error: $error,
                saved: $saved
            )
            .hubSheetFrame(width: route.sheetSize.width, height: route.sheetSize.height)
        }
        .navigationBarBackButtonHidden(compact && router.settingsDirty)
        .toolbar {
            if compact && router.settingsDirty {
                ToolbarItem(placement: .hubLeading) {
                    Button {
                        router.requestLeaveSettings = true
                    } label: {
                        Label(hub.t("back"), systemImage: "chevron.left")
                    }
                    .disabled(saving)
                }
            }
            if (tab == .models || (tab == .context && (router.contextSubTab == .policy || router.settingsDirty))) && hub.isConnected {
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        guard !saving else { return }
                        Task {
                            let ok = await runSaveAction()
                            if !ok {
                                await presentSaveError()
                            }
                        }
                    } label: {
                        HubLoadingLabel(loading: saving) { Text(hub.t("save")) }
                    }
                    .disabled(!router.settingsDirty || saving)
                }
            }
        }
        .alert(hub.t("unsavedTitle"), isPresented: $showUnsavedAlert) {
            Button(hub.t(alertTargetTab != nil ? "saveAndSwitch" : "saveAndLeave")) {
                guard !saving else { return }
                let target = alertTargetTab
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
                    } else if leaving {
                        finishLeave()
                    }
                }
            }
            Button(hub.t("discardChanges"), role: .destructive) {
                let target = alertTargetTab
                let leaving = alertLeaveRequested
                clearUnsavedPrompt()
                router.settingsDiscardAction?()
                router.settingsDirty = false
                if let target {
                    router.settingsTab = target
                } else if leaving {
                    finishLeave()
                }
            }
            Button(hub.t("cancel"), role: .cancel) {
                clearUnsavedPrompt()
            }
        } message: {
            Text(hub.t("unsavedDesc"))
        }
        .confirmAlert($confirm)
        .background {
            Color.clear
                .alert(
                    hub.t("saveFailed"),
                    isPresented: Binding(
                        get: { saveErrorMessage != nil },
                        set: { if !$0 { saveErrorMessage = nil } }
                    ),
                    presenting: saveErrorMessage
                ) { _ in
                    Button(hub.t("close"), role: .cancel) {}
                } message: { msg in
                    Text(msg)
                }
        }
        .onDisappear {
            router.clearSettingsHandlers(for: tab)
        }
        .onChange(of: tab) { _, _ in
            error = ""
            saved = ""
            saveErrorMessage = nil
            selectedProjectId = nil
            activeProjectSheet = nil
        }
        .onChange(of: router.requestLeaveSettings) { _, req in
            if req {
                router.requestLeaveSettings = false
                guard !saving else { return }
                alertLeaveRequested = true
                alertTargetTab = nil
                showUnsavedAlert = true
            }
        }
        .onChange(of: router.pendingSettingsTab) { _, next in
            if let next {
                router.pendingSettingsTab = nil
                guard !saving else { return }
                alertTargetTab = next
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
        alertLeaveRequested = false
        router.requestLeaveSettings = false
        router.pendingSettingsTab = nil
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
