import SwiftUI

struct SettingsModelsTab: View {
    @Environment(HubStore.self) var hub
    @Environment(Router.self) var router
    @Environment(\.palette) var p
    @Environment(\.hubCompact) var compact
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State var defaultHarness = ""
    @State private var defaultPermMode = "auto"
    @State private var coordCanApprove = false
    @State private var defaultModel = ""
    @State private var subagentHarness = ""
    @State private var subagentModel = ""
    @State private var resettingBotId = ""
    @State private var deskHarness = ""
    @State private var deskModel = ""

    var modelsDraft: SettingsModelsDraft { router.settingsDrafts.models }

    var bgProvider: String {
        get { modelsDraft.bgProvider }
        nonmutating set { modelsDraft.bgProvider = newValue }
    }
    var bgHarness: String {
        get { modelsDraft.bgHarness }
        nonmutating set { modelsDraft.bgHarness = newValue }
    }
    var bgModel: String {
        get { modelsDraft.bgModel }
        nonmutating set { modelsDraft.bgModel = newValue }
    }
    var bgBaseUrl: String {
        get { modelsDraft.bgBaseUrl }
        nonmutating set { modelsDraft.bgBaseUrl = newValue }
    }
    var bgApiKey: String {
        get { modelsDraft.bgApiKey }
        nonmutating set { modelsDraft.bgApiKey = newValue }
    }
    var bgClearApiKey: Bool {
        get { modelsDraft.bgClearApiKey }
        nonmutating set { modelsDraft.bgClearApiKey = newValue }
    }
    var bgTouched: Bool {
        get { modelsDraft.bgTouched }
        nonmutating set { modelsDraft.bgTouched = newValue }
    }
    @State var bgSaving = false
    @State var bgTesting = false
    @State var bgTestOk: Bool? = nil
    @State var bgTestMessage = ""

    var asrProvider: String {
        get { modelsDraft.asrProvider }
        nonmutating set { modelsDraft.asrProvider = newValue }
    }
    var asrLocalModel: String {
        get { modelsDraft.asrLocalModel }
        nonmutating set { modelsDraft.asrLocalModel = newValue }
    }
    var asrPreferredHost: String {
        get { modelsDraft.asrPreferredHost }
        nonmutating set { modelsDraft.asrPreferredHost = newValue }
    }
    var asrBaseUrl: String {
        get { modelsDraft.asrBaseUrl }
        nonmutating set { modelsDraft.asrBaseUrl = newValue }
    }
    var asrModel: String {
        get { modelsDraft.asrModel }
        nonmutating set { modelsDraft.asrModel = newValue }
    }
    var asrApiKey: String {
        get { modelsDraft.asrApiKey }
        nonmutating set { modelsDraft.asrApiKey = newValue }
    }
    var asrClearApiKey: Bool {
        get { modelsDraft.asrClearApiKey }
        nonmutating set { modelsDraft.asrClearApiKey = newValue }
    }
    var asrTouched: Bool {
        get { modelsDraft.asrTouched }
        nonmutating set { modelsDraft.asrTouched = newValue }
    }
    @State var asrSaving = false
    @State var asrTesting = false
    @State var asrTestOk: Bool? = nil
    @State var asrTestMessage = ""
    @State var asrError = ""

    var vpMode: String {
        get { modelsDraft.vpMode }
        nonmutating set { modelsDraft.vpMode = newValue }
    }
    var vpProvider: String {
        get { modelsDraft.vpProvider }
        nonmutating set { modelsDraft.vpProvider = newValue }
    }
    var vpHarness: String {
        get { modelsDraft.vpHarness }
        nonmutating set { modelsDraft.vpHarness = newValue }
    }
    var vpModel: String {
        get { modelsDraft.vpModel }
        nonmutating set { modelsDraft.vpModel = newValue }
    }
    var vpBaseUrl: String {
        get { modelsDraft.vpBaseUrl }
        nonmutating set { modelsDraft.vpBaseUrl = newValue }
    }
    var vpApiKey: String {
        get { modelsDraft.vpApiKey }
        nonmutating set { modelsDraft.vpApiKey = newValue }
    }
    var vpClearApiKey: Bool {
        get { modelsDraft.vpClearApiKey }
        nonmutating set { modelsDraft.vpClearApiKey = newValue }
    }
    var vpTouched: Bool {
        get { modelsDraft.vpTouched }
        nonmutating set { modelsDraft.vpTouched = newValue }
    }
    @State var vpSaving = false
    @State var vpTesting = false
    @State var vpTestOk: Bool? = nil
    @State var vpTestMessage = ""
    @State var vpError = ""

    func modelsBinding<T>(_ keyPath: ReferenceWritableKeyPath<SettingsModelsDraft, T>) -> Binding<T> {
        let target = modelsDraft
        return Binding(get: { target[keyPath: keyPath] }, set: { target[keyPath: keyPath] = $0 })
    }

    @State var saveFeedbackSeq = 0

    var harnesses: [HarnessInfo] { settingsHarnessList(from: hub) }
    var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }

    private var baseDefaultHarness: String {
        if let dh = hub.settings?.defaultHarness, !dh.isEmpty { return dh }
        return installedHarnesses.first?.id ?? ""
    }

    private var baseDefaultModel: String {
        let override = (hub.settings?.defaultModels?[baseDefaultHarness] ?? "").trimmingCharacters(in: .whitespaces)
        if !override.isEmpty { return override }
        return resolveDefaultModel(
            (hub.settings?.defaultModel ?? "").trimmingCharacters(in: .whitespaces),
            baseDefaultHarness,
            defaultHarness: (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespaces)
        )
    }

    private var baseCoordCanApprove: Bool {
        hub.settings?.coordinatorCanApprove == true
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
            isBotOverridingGlobalEngineOrModel(b, settings: hub.settings)
        }
    }

    private var modelsPreloadTaskKey: String {
        let ids = installedHarnesses.map(\.id).joined(separator: ",")
        return "\(hub.isConnected)|\(hub.modelsGeneration)|\(ids)"
    }

    var body: some View {
        Group {
            switch router.modelsSubTab {
            case .routing:
                if hub.isConnected {
                    defaultsSection
                    subagentWorkerSection
                    backgroundModelSection
                    desktopWorkerSection
                    voicePolishSection
                    customAsrSection
                    SettingsCustomAcpSection(saved: $saved, error: $error)
                    botModelOverridesSection
                    if hub.resolvedUIMode.showDeveloperSettings {
                        strictIsolationSection
                    }
                } else {
                    Section {
                        Text(hub.t("notConnectedHost")).foregroundStyle(p.mute)
                    }
                }
            case .mcp:
                if hub.isConnected {
                    SettingsMCPServersSection()
                } else {
                    Section {
                        Text(hub.t("notConnectedHost")).foregroundStyle(p.mute)
                    }
                }
            case .usage:
                SettingsQuotaTab(error: $error)
                if hub.isConnected {
                    SettingsContextStatsSection()
                    if hub.resolvedUIMode.showDeveloperSettings {
                        SettingsHarnessEvalSection()
                    }
                }
            }
        }
        .task(id: "\(hub.isConnected)|\(router.modelsSubTab.rawValue)") {
            guard hub.isConnected else { return }
            _ = try? await hub.loadSettings()
            try? await hub.refreshBots()
            sync()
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
        .onChange(of: anyModelsTabDirty) { _, dirty in
            if dirty {
                registerHandlers()
            } else {
                router.updateSettingsDirty(for: .models, dirty: false)
            }
        }
        .onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultPermissionMode) { _, _ in sync() }
        .onChange(of: hub.settings?.coordinatorCanApprove) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultModel) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultModels) { _, _ in sync() }
        .onChange(of: hub.settings?.subagentHarness) { _, _ in sync() }
        .onChange(of: hub.settings?.subagentModel) { _, _ in sync() }
        .onChange(of: hub.settings?.desktopHarness) { _, _ in syncDesktopWorker() }
        .onChange(of: hub.settings?.desktopModel) { _, _ in syncDesktopWorker() }
        .onChange(of: hub.settings?.backgroundModel) { _, _ in syncBackgroundModel() }
        .onChange(of: hub.settings?.voicePolishModel) { _, _ in syncVoicePolishModel() }
        .onChange(of: hub.settings?.voiceAsr) { _, _ in syncVoiceASR() }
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
            VStack(alignment: .leading, spacing: 3) {
                Toggle(
                    hub.t("coordCanApproveLabel"),
                    isOn: Binding(
                        get: { coordCanApprove },
                        set: { next in
                            guard next != coordCanApprove else { return }
                            coordCanApprove = next
                            Task { await saveCoordCanApproveInstant(next) }
                        }
                    )
                )
                .tint(p.sageInk)
                Text(hub.t("coordCanApproveDesc"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } header: {
            Text(hub.t("globalDefaults"))
        } footer: {
            Text("\(hub.t("scopeHintGlobal"))\n\(hub.t("permGlobalModeDesc"))")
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

    private var desktopWorkerSection: some View {
        Section {
            HubFormField(label: hub.t("deskWorkerModelLabel")) {
                HarnessModelFieldRow(
                    title: hub.t("deskWorkerModelLabel"),
                    harness: $deskHarness,
                    model: $deskModel,
                    placeholder: hub.t("deskWorkerModelPh"),
                    allowFollowParent: true,
                    followParentLabel: hub.t("deskWorkerFollowBot"),
                    onChanged: { nextH, nextM in
                        deskHarness = nextH
                        deskModel = nextM
                        Task { await saveDesktopWorkerInstant(harness: nextH, model: nextM) }
                    },
                    onError: { error = $0 }
                )
            }
        } header: {
            Text(hub.t("deskWorkerTitle"))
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
                let isCustomH = isBotCustomHarness(bot, settings: hub.settings)
                let rawModel = (bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let isCustomM = bot.modelInherited != true && !rawModel.isEmpty
                let hLabel = harnessDisplayLabel(resolveEffectiveBotHarness(bot, settings: hub.settings), from: hub)
                let overrideSummary: String = {
                    var parts: [String] = []
                    if isCustomH && !hLabel.isEmpty {
                        parts.append("\(hLabel) (\(hub.t("botCustomHarnessOverride")))")
                    }
                    if isCustomM {
                        parts.append(rawModel)
                    }
                    return parts.joined(separator: " · ")
                }()
                HStack(spacing: 10) {
                    Button {
                        router.selectSettingsBot(bot.id, compact: compact)
                    } label: {
                        HStack(spacing: 10) {
                            BotAvatar(id: bot.id, size: 24, index: idx, avatar: bot.avatar, color: bot.color)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(bot.displayName)
                                    .font(AppFont.font(.body))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                if !overrideSummary.isEmpty {
                                    Text(overrideSummary)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(p.text2)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                }
                            }
                            Spacer(minLength: 4)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    Button(hub.t("botResetToGlobal")) {
                        Task { await resetBotToGlobal(bot.id) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(!resettingBotId.isEmpty)
                }
            }
        } header: {
            Text(hub.t("botModelOverridesSection"))
        } footer: {
            Text(hub.t("botOverridesSectionDesc"))
        }
    }

    private var strictIsolationSection: some View {
        let strictIso = hub.settings?.strictHarnessIsolation ?? true
        return Section {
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
    }

    private func syncDesktopWorker() {
        guard let s = hub.settings else { return }
        deskHarness = s.desktopHarness ?? ""
        deskModel = s.desktopModel ?? ""
    }

    private func sync() {
        guard hub.settings != nil else { return }
        defaultHarness = baseDefaultHarness
        defaultPermMode = baseDefaultPermMode
        coordCanApprove = baseCoordCanApprove
        defaultModel = baseDefaultModel
        subagentHarness = baseSubagentHarness
        subagentModel = baseSubagentModel
        syncDesktopWorker()
        syncBackgroundModel()
        syncVoicePolishModel()
        syncVoiceASR()
    }

    func updateDirtyState() {
        router.updateSettingsDirty(for: .models, dirty: anyModelsTabDirty)
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .models,
            dirty: anyModelsTabDirty,
            save: {
                var ok = true
                if bgOpenAIDirty { ok = (await saveOpenAIBackgroundModel()) && ok }
                if vpOpenAIDirty { ok = (await saveOpenAIVoicePolishModel()) && ok }
                if asrDirty { ok = (await saveVoiceASR()) && ok }
                return ok
            },
            discard: {
                bgTouched = false
                bgTestOk = nil
                bgTestMessage = ""
                syncBackgroundModel()
                vpTouched = false
                vpTestOk = nil
                vpTestMessage = ""
                vpError = ""
                syncVoicePolishModel()
                asrTouched = false
                asrTestOk = nil
                asrTestMessage = ""
                asrError = ""
                syncVoiceASR()
            }
        )
    }

    private func saveDefaultModelInstant(harness: String, model: String) async {
        error = ""
        saved = ""
        do {
            let patch = buildGlobalDefaultModelPatch(harnessId: harness, modelId: model)
            try await hub.saveModelsSettings(
                changed: true,
                defaultHarness: patch.defaultHarness,
                defaultModel: patch.defaultModel,
                defaultModelsPatch: patch.defaultModelsPatch,
                botUpdates: []
            )
            saveFeedbackSeq += 1
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func saveCoordCanApproveInstant(_ enabled: Bool) async {
        error = ""
        saved = ""
        do {
            try await hub.setCoordinatorCanApprove(enabled)
            saveFeedbackSeq += 1
        } catch {
            coordCanApprove = baseCoordCanApprove
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func resetBotToGlobal(_ botId: String) async {
        guard resettingBotId.isEmpty else { return }
        resettingBotId = botId
        error = ""
        saved = ""
        defer { resettingBotId = "" }
        do {
            try await hub.updateBot(botId, ["harness": "", "model": ""])
            try await hub.refreshBots()
            saved = hub.t("settingsSaved")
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

    private func saveDesktopWorkerInstant(harness: String, model: String) async {
        error = ""
        saved = ""
        do {
            try await hub.setDesktopWorker(harness: harness, model: model)
            syncDesktopWorker()
            saved = hub.t("deskWorkerSaved")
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
            updateDirtyState()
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
