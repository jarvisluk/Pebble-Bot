import SwiftUI

struct SettingsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.hubCompact) private var compact
    @Environment(\.dismiss) private var dismiss

    var tab: SettingsTab = .general

    @State private var saving = false
    @State private var error = ""
    @State private var saved = ""
    @State private var confirm: ConfirmItem?
    @State private var showUnsavedAlert = false
    @State private var alertTargetTab: SettingsTab? = nil
    @State private var alertLeaveRequested = false
    @State private var saveErrorMessage: String? = nil

    var body: some View {
        Form {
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
                SettingsMemoryTab(error: $error, saved: $saved, confirm: $confirm)
            case .desktop:
                SettingsDesktopTab(error: $error, saved: $saved)
            case .remote:
                SettingsNetworkTab(error: $error, saved: $saved, confirm: $confirm)
            case .projects:
                SettingsProjectsTab(error: $error, saved: $saved, confirm: $confirm)
            }
        }
        .hubSettingsForm()
        .navigationTitle(hub.t(tab.titleKey))
        .inlineNavTitle()
        .navigationBarBackButtonHidden(compact && router.settingsDirty)
        .toolbar {
            if compact && router.settingsDirty {
                ToolbarItem(placement: .hubLeading) {
                    Button {
                        router.requestLeaveSettings = true
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "chevron.left")
                            Text(hub.t("back"))
                        }
                    }
                    .disabled(saving)
                }
            }
            if (tab == .models || tab == .context) && hub.isConnected {
                ToolbarItem(placement: .confirmationAction) {
                    // Keep the same Button while saving so the toolbar item keeps its
                    // size and capsule; the spinner overlays the hidden title.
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
    }

    private func runSaveAction() async -> Bool {
        saving = true
        router.settingsSaving = true
        defer {
            saving = false
            router.settingsSaving = false
        }
        return await router.settingsSaveAction?() ?? true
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
