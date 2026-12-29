import SwiftUI

struct SettingsModelsTab: View {
    @Environment(HubStore.self) var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) var p
    @Environment(\.hubCompact) var compact
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State var defaultHarness = ""
    @State private var defaultPermMode = "auto"
    @State private var defaultModel = ""
    @State private var subagentHarness = ""
    @State private var subagentModel = ""

    @State var bgProvider = "harness"
    @State var bgHarness = ""
    @State var bgModel = ""
    @State var bgBaseUrl = ""
    @State var bgApiKey = ""
    @State var bgClearApiKey = false
    @State var bgTouched = false
    @State var bgSaving = false
    @State var bgTesting = false
    @State var bgTestOk: Bool? = nil
    @State var bgTestMessage = ""

    @State private var meshPeers: [MeshPeerItem] = []
    @State private var saveFeedbackSeq = 0

    var harnesses: [HarnessInfo] { settingsHarnessList(from: hub) }
    var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }

    private var baseDefaultHarness: String {
        if let dh = hub.settings?.defaultHarness, !dh.isEmpty { return dh }
        return installedHarnesses.first?.id ?? ""
    }

    private var baseDefaultModel: String {
        let override = (hub.settings?.defaultModels?[baseDefaultHarness] ?? "").trimmingCharacters(in: .whitespaces)
        if !override.isEmpty { return override }
        return (hub.settings?.defaultModel ?? "").trimmingCharacters(in: .whitespaces)
    }

    private var baseSubagentHarness: String {
        (hub.settings?.subagentHarness ?? "").trimmingCharacters(in: .whitespaces)
    }

    private var baseSubagentModel: String {
        (hub.settings?.subagentModel ?? "").trimmingCharacters(in: .whitespaces)
    }

    private var baseDefaultPermMode: String {
        let m = PermissionModes.normalize(hub.settings?.defaultPermissionMode)
        return m.isEmpty ? "auto" : m
    }

    private var overriddenBots: [(offset: Int, element: BotStatus)] {
        Array(hub.bots.enumerated()).filter { _, b in
            let raw = (b.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return b.modelInherited != true && !raw.isEmpty
        }
    }

    private var modelsPreloadTaskKey: String {
        let ids = installedHarnesses.map(\.id).joined(separator: ",")
        return "\(hub.isConnected)|\(hub.modelsGeneration)|\(ids)"
    }

    var body: some View {
        Group {
            if router.modelsSubTab == .routing {
                defaultsSection
                subagentWorkerSection
                backgroundModelSection
                botModelOverridesSection
            } else {
                enginesSubTabContent
            }
        }
        .task(id: "\(hub.isConnected)|\(router.modelsSubTab.rawValue)") {
            guard hub.isConnected else { return }
            _ = try? await hub.loadSettings()
            try? await hub.refreshBots()
            sync()
            if router.modelsSubTab == .engines {
                await refreshMeshPeers()
            }
        }
        .task(id: modelsPreloadTaskKey) {
            guard hub.isConnected else { return }
            await preloadAllModels(force: false)
        }
        .onAppear {
            sync()
            registerHandlers()
        }
        .onDisappear {
            router.clearSettingsHandlers(for: .models)
        }
        .onChange(of: bgOpenAIDirty) { _, dirty in
            if dirty {
                registerHandlers()
            } else {
                router.updateSettingsDirty(for: .models, dirty: false)
            }
        }
        .onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultPermissionMode) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultModel) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultModels) { _, _ in sync() }
        .onChange(of: hub.settings?.subagentHarness) { _, _ in sync() }
        .onChange(of: hub.settings?.subagentModel) { _, _ in sync() }
        .onChange(of: hub.settings?.backgroundModel) { _, _ in syncBackgroundModel() }
        .onChange(of: hub.settings?.harnesses) { _, _ in sync() }
        .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var defaultsSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 3) {
                HubFormField(label: hub.t("defaultModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("defaultModel"),
                        harness: $defaultHarness,
                        model: $defaultModel,
                        placeholder: hub.t("globalDefaultPh"),
                        onChanged: { nextH, nextM in
                            let resolvedH = nextH.isEmpty ? defaultHarness : nextH
                            if !resolvedH.isEmpty {
                                Task { _ = try? await hub.loadModels(resolvedH) }
                            }
                            Task {
                                await saveDefaultModelInstant(harness: resolvedH, model: nextM)
                            }
                        },
                        onError: { error = $0 }
                    )
                }
                if installedHarnesses.isEmpty {
                    Text(hub.t("engineNoInstalled"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }
            HubMenuPicker(
                title: hub.t("permDefaultMode"),
                selection: Binding(
                    get: { defaultPermMode },
                    set: { next in
                        guard next != defaultPermMode else { return }
                        defaultPermMode = next
                        Task { await savePermModeInstant(next) }
                    }
                ),
                options: PermissionModes.canonical.map { ($0, hub.t("permMode_\($0)")) }
            )
        } header: {
            Text(hub.t("globalDefaults"))
        } footer: {
            Text(hub.t("permGlobalModeDesc"))
        }
    }

    private var subagentWorkerSection: some View {
        Section {
            HubFormField(label: hub.t("subagentDefaultModel")) {
                HarnessModelFieldRow(
                    title: hub.t("subagentDefaultModel"),
                    harness: Binding(
                        get: { subagentHarness.isEmpty ? defaultHarness : subagentHarness },
                        set: { subagentHarness = $0 }
                    ),
                    model: $subagentModel,
                    placeholder: hub.t("subagentInheritPh"),
                    onChanged: { nextH, nextM in
                        let resolvedH = nextH.isEmpty ? subagentHarness : nextH
                        subagentHarness = resolvedH
                        subagentModel = nextM
                        if !resolvedH.isEmpty {
                            Task { _ = try? await hub.loadModels(resolvedH) }
                        }
                        Task { await saveSubagentInstant(harness: resolvedH, model: nextM) }
                    },
                    onError: { error = $0 }
                )
            }
            if !subagentHarness.isEmpty || !subagentModel.isEmpty {
                Button(role: .destructive) {
                    subagentHarness = ""
                    subagentModel = ""
                    Task { await saveSubagentInstant(harness: "", model: "") }
                } label: {
                    Text(hub.t("clear"))
                }
            }
        } header: {
            Text(hub.t("subagentDefaultTitle"))
        } footer: {
            Text(hub.t("subagentDefaultDesc"))
        }
    }

    private var botModelOverridesSection: some View {
        let overrides = overriddenBots
        return Section {
            HStack(spacing: 10) {
                Text(
                    overrides.isEmpty
                        ? hub.t("botModelOverridesNone")
                        : hub.t("botModelOverridesCount", ["n": overrides.count])
                )
                .font(AppFont.font(.body, weight: overrides.isEmpty ? .regular : .medium))
                .foregroundStyle(overrides.isEmpty ? p.text2 : p.text)
                Spacer(minLength: 8)
                Button(hub.t("botModelOverridesManage")) {
                    router.botsSubTab = .active
                    router.selectSettingsTab(.bots)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            ForEach(overrides.prefix(6), id: \.element.id) { idx, bot in
                Button {
                    router.selectSettingsBot(bot.id, compact: compact)
                } label: {
                    HStack(spacing: 10) {
                        BotAvatar(id: bot.id, size: 24, index: idx, avatar: bot.avatar, color: bot.color)
                        Text(bot.displayName)
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        Spacer(minLength: 8)
                        Text((bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
            }
        } header: {
            Text(hub.t("botModelOverridesSection"))
        }
    }

    @ViewBuilder
    private var enginesSubTabContent: some View {
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        let strictIso = hub.settings?.strictHarnessIsolation ?? true

        DeviceHarnessesSection(
            peers: meshPeers,
            selectedScope: Binding(
                get: { router.modelsHarnessScope },
                set: { router.modelsHarnessScope = $0 }
            ),
            saved: $saved,
            error: $error
        )

        if showDev {
            Section {
                Toggle(
                    hub.t("strictHarnessIsolationLabel"),
                    isOn: Binding(
                        get: { strictIso },
                        set: { next in Task { try? await hub.setStrictHarnessIsolation(next) } }
                    )
                )
                .tint(p.sageInk)
            } header: {
                Text(hub.t("strictHarnessIsolationLabel"))
            } footer: {
                Text(hub.t("strictHarnessIsolationSub"))
            }

            SettingsHarnessEvalSection()
        }
    }

    private func refreshMeshPeers() async {
        if let st = try? await hub.fetchClusterStatus() {
            meshPeers = st.peers ?? []
        } else if let peers = hub.clusterStatus?.peers {
            meshPeers = peers
        }
    }

    private func sync() {
        guard hub.settings != nil else { return }
        defaultHarness = baseDefaultHarness
        defaultPermMode = baseDefaultPermMode
        defaultModel = baseDefaultModel
        subagentHarness = baseSubagentHarness
        subagentModel = baseSubagentModel
        syncBackgroundModel()
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .models,
            dirty: bgOpenAIDirty,
            save: { await saveOpenAIBackgroundModel() },
            discard: {
                bgTouched = false
                bgTestOk = nil
                bgTestMessage = ""
                syncBackgroundModel()
            }
        )
    }

    private func saveDefaultModelInstant(harness: String, model: String) async {
        error = ""
        saved = ""
        do {
            let trimmed = model.trimmingCharacters(in: .whitespacesAndNewlines)
            let hasLegacy = !(hub.settings?.defaultModels?[harness] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            let patch: [String: String]? = hasLegacy ? [harness: ""] : nil
            try await hub.saveModelsSettings(
                changed: true,
                defaultHarness: harness,
                defaultModel: trimmed,
                defaultModelsPatch: patch,
                botUpdates: []
            )
            saveFeedbackSeq += 1
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func savePermModeInstant(_ mode: String) async {
        error = ""
        saved = ""
        do {
            try await hub.saveModelsSettings(changed: true, defaultPermissionMode: mode, botUpdates: [])
            saveFeedbackSeq += 1
        } catch {
            defaultPermMode = baseDefaultPermMode
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func saveSubagentInstant(harness: String, model: String) async {
        error = ""
        saved = ""
        do {
            try await hub.setSubagentWorker(harness: harness, model: model)
            saveFeedbackSeq += 1
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    func saveBackgroundPayload(_ payload: [String: Any]) async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        bgSaving = true
        defer { bgSaving = false }
        do {
            try await hub.saveModelsSettings(changed: true, backgroundModel: payload, botUpdates: [])
            bgTouched = false
            bgApiKey = ""
            bgClearApiKey = false
            syncBackgroundModel()
            router.updateSettingsDirty(for: .models, dirty: false)
            saved = hub.t("settingsSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    func saveOpenAIBackgroundModel() async -> Bool {
        await saveBackgroundPayload(backgroundModelPayload)
    }

    func preloadAllModels(force: Bool) async {
        let ids = installedHarnesses.map(\.id)
        await withTaskGroup(of: Void.self) { group in
            for id in ids {
                group.addTask { @MainActor in
                    _ = try? await hub.loadModels(id, force: force)
                }
            }
        }
    }
}
