import SwiftUI
struct SettingsModelsTab: View {
    @Environment(HubStore.self) var hub; @Environment(Router.self) private var router; @Environment(\.palette) var p; @Environment(\.openURL) var openURL; @Binding var error: String; @Binding var saved: String
    @Binding var confirm: ConfirmItem?
    struct BotDraft: Equatable { var harness: String; var model: String; var subagentHarness: String; var subagentModel: String }
    @State var defaultHarness = ""; @State private var defaultHarnessTouched = false; @State private var defaultPermMode = "auto"; @State private var defaultPermModeTouched = false; @State private var defaultModel = ""; @State private var defaultTouched = false; @State private var subagentHarness = ""; @State private var subagentModel = ""; @State private var subagentTouched = false; @State var bgProvider = "harness"; @State var bgHarness = ""; @State var bgModel = ""; @State var bgBaseUrl = ""; @State var bgApiKey = ""; @State var bgClearApiKey = false; @State var bgTouched = false; @State var bgTesting = false; @State var bgTestOk: Bool? = nil; @State var bgTestMessage = ""; @State private var drafts: [String: BotDraft] = [:]; @State private var touchedBots: Set<String> = []; @State private var saveFeedbackSeq = 0; @State private var selectionFeedbackSeq = 0; var harnesses: [HarnessInfo] { settingsHarnessList(from: hub) }; var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }
    private var baseDefaultHarness: String { if let dh = hub.settings?.defaultHarness, !dh.isEmpty { return dh }; return installedHarnesses.first?.id ?? "" }; private var baseDefaultModel: String { let override = (hub.settings?.defaultModels?[baseDefaultHarness] ?? "").trimmingCharacters(in: .whitespaces); if !override.isEmpty { return override }; return (hub.settings?.defaultModel ?? "").trimmingCharacters(in: .whitespaces) }; private var baseSubagentHarness: String { (hub.settings?.subagentHarness ?? "").trimmingCharacters(in: .whitespaces) }; private var baseSubagentModel: String { (hub.settings?.subagentModel ?? "").trimmingCharacters(in: .whitespaces) }; private var baseDefaultPermMode: String { let m = PermissionModes.normalize(hub.settings?.defaultPermissionMode); return m.isEmpty ? "auto" : m }; private func origModel(_ b: BotStatus) -> String { (b.modelInherited == true ? "" : (b.model ?? "")).trimmingCharacters(in: .whitespaces) }; private func origSubagentHarness(_ b: BotStatus) -> String { (b.subagentHarness ?? "").trimmingCharacters(in: .whitespaces) }; private func origSubagentModel(_ b: BotStatus) -> String { (b.subagentModel ?? "").trimmingCharacters(in: .whitespaces) }; private var botSnapshotKeys: [String] { hub.bots.map { "\($0.id)|\($0.harness ?? "")|\($0.model ?? "")|\($0.modelInherited ?? false)|\($0.subagentHarness ?? "")|\($0.subagentModel ?? "")" } }
    private var botUpdates: [(id: String, harness: String, model: String, subagentHarness: String, subagentModel: String)] {
        hub.bots.compactMap { b in guard touchedBots.contains(b.id), let d = drafts[b.id] else { return nil }; let m = d.model.trimmingCharacters(in: .whitespaces); let sh = d.subagentHarness.trimmingCharacters(in: .whitespaces); let sm = d.subagentModel.trimmingCharacters(in: .whitespaces); return d.harness != (b.harness ?? "") || m != origModel(b) || sh != origSubagentHarness(b) || sm != origSubagentModel(b) ? (b.id, d.harness, m, sh, sm) : nil }
    }
    private var subagentChanged: Bool { subagentTouched && (subagentHarness.trimmingCharacters(in: .whitespaces) != baseSubagentHarness || subagentModel.trimmingCharacters(in: .whitespaces) != baseSubagentModel) }
    private var settingsChanged: Bool { guard hub.settings != nil else { return false }; return (defaultHarnessTouched && defaultHarness != baseDefaultHarness) || (defaultPermModeTouched && defaultPermMode != baseDefaultPermMode) || (defaultTouched && defaultModel.trimmingCharacters(in: .whitespaces) != baseDefaultModel) || subagentChanged || bgChanged }; private var dirty: Bool { settingsChanged || !botUpdates.isEmpty }; private var modelsPreloadTaskKey: String { let ids = installedHarnesses.map(\.id).joined(separator: ","); return "\(hub.isConnected)|\(hub.modelsGeneration)|\(ids)" }
    var body: some View {
        defaultsSection
        subagentWorkerSection
        backgroundModelSection
        botModelsSection
        enginesOverviewWithLifecycle
    }
    private var enginesOverviewWithLifecycle: some View {
        enginesOverviewWithSettingsObservers
            .task(id: hub.isConnected) {
                guard hub.isConnected else { return }; _ = try? await hub.loadSettings(); try? await hub.refreshBots(); sync()
            }
            .task(id: modelsPreloadTaskKey) {
                guard hub.isConnected else { return }; await preloadAllModels(force: false)
            }
            .onAppear { sync(); registerHandlers() }
            .onDisappear { router.clearSettingsHandlers(for: .models) }.sensoryFeedback(.success, trigger: saveFeedbackSeq).sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }
    private var enginesOverviewWithSettingsObservers: some View {
        enginesOverviewWithBaseObservers
            .onChange(of: hub.settings?.defaultModels) { _, _ in sync() }.onChange(of: hub.settings?.backgroundModel) { _, _ in syncBackgroundModel() }.onChange(of: hub.settings?.harnesses) { _, _ in sync() }.onChange(of: botSnapshotKeys) { _, _ in syncDrafts() }
    }
    private var enginesOverviewWithBaseObservers: some View {
        enginesOverviewSection
            .onChange(of: dirty) { _, v in if v { registerHandlers() } else { router.updateSettingsDirty(for: .models, dirty: false) } }.onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }.onChange(of: hub.settings?.defaultPermissionMode) { _, _ in sync() }.onChange(of: hub.settings?.defaultModel) { _, _ in sync() }.onChange(of: hub.settings?.subagentHarness) { _, _ in sync() }.onChange(of: hub.settings?.subagentModel) { _, _ in sync() }
    }
    private var enginesOverviewSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Text(installedHarnesses.isEmpty ? hub.t("engineNoInstalled") : installedHarnesses.map(\.title).joined(separator: " · ")).font(AppFont.font(.body, weight: .semibold))
                Text(hub.t("engineMeshOverviewIntro")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
            }.padding(.vertical, 2)
            Button { router.selectSettingsTab(.remote) } label: { Label(hub.t("engineManageInDevices"), systemImage: "server.rack") }
        } header: { Text(hub.t("enginesTitle")) }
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
                        onChanged: { nextH, _ in
                            defaultHarnessTouched = true
                            defaultTouched = true
                            saved = ""
                            if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                        },
                        onError: { error = $0 }
                    )
                }
                if installedHarnesses.isEmpty { Text(hub.t("engineNoInstalled")).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
            }
            HubMenuPicker(
                title: hub.t("permDefaultMode"),
                selection: Binding(
                    get: { defaultPermMode },
                    set: {
                        guard $0 != defaultPermMode else { return }
                        defaultPermMode = $0
                        defaultPermModeTouched = true
                        saved = ""
                    }
                ),
                options: PermissionModes.canonical.map { ($0, hub.t("permMode_\($0)")) }
            )
        } header: { Text(hub.t("globalDefaults")) } footer: { Text(hub.t("permDefaultModeDesc")) }
    }
    private var subagentWorkerSection: some View {
        Section {
            HubFormField(label: hub.t("subagentDefaultModel")) {
                HarnessModelFieldRow(
                    title: hub.t("subagentDefaultModel"),
                    harness: Binding(
                        get: { subagentHarness.isEmpty ? defaultHarness : subagentHarness },
                        set: { next in subagentHarness = next; subagentTouched = true; saved = "" }
                    ),
                    model: Binding(
                        get: { subagentModel },
                        set: { next in subagentModel = next; subagentTouched = true; saved = "" }
                    ),
                    placeholder: hub.t("subagentInheritPh"),
                    onChanged: { nextH, _ in
                        subagentTouched = true
                        saved = ""
                        if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                    },
                    onError: { error = $0 }
                )
            }
            if !subagentHarness.isEmpty || !subagentModel.isEmpty {
                Button(role: .destructive) { subagentHarness = ""; subagentModel = ""; subagentTouched = true; saved = "" } label: { Text(hub.t("clear")) }
            }
        } header: { Text(hub.t("subagentDefaultTitle")) } footer: { Text(hub.t("subagentDefaultDesc")) }
    }
    private var botModelsSection: some View {
        Section(hub.t("botModelsSection")) {
            if hub.bots.isEmpty { Text(hub.t("noBotsInSettings")).foregroundStyle(.secondary) } else {
                ForEach(Array(hub.bots.enumerated()), id: \.element.id) { i, b in
                    let d = drafts[b.id] ?? BotDraft(harness: b.harness ?? "", model: origModel(b), subagentHarness: origSubagentHarness(b), subagentModel: origSubagentModel(b))
                    let botAccent = p.bot(b.id, i, custom: b.color).accent
                    let hasSubOverride = !d.subagentHarness.trimmingCharacters(in: .whitespaces).isEmpty || !d.subagentModel.trimmingCharacters(in: .whitespaces).isEmpty
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(spacing: 10) {
                            BotAvatar(id: b.id, size: 28, index: i, avatar: b.avatar, color: b.color)
                            VStack(alignment: .leading, spacing: 0) {
                                Text(b.displayName).font(AppFont.font(.body, weight: .semibold)).lineLimit(1)
                                Text("@\(b.id)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1)
                            }
                            Spacer(minLength: 0)
                        }
                        HubFormField(label: hub.t("statModel")) {
                            HarnessModelFieldRow(
                                title: hub.t("statModel"),
                                harness: Binding(
                                    get: { drafts[b.id]?.harness ?? d.harness },
                                    set: { next in
                                        var cur = drafts[b.id] ?? d
                                        cur.harness = next
                                        drafts[b.id] = cur
                                        touchedBots.insert(b.id)
                                        saved = ""
                                    }
                                ),
                                model: Binding(
                                    get: { drafts[b.id]?.model ?? d.model },
                                    set: { next in
                                        var cur = drafts[b.id] ?? d
                                        cur.model = next
                                        drafts[b.id] = cur
                                        touchedBots.insert(b.id)
                                        saved = ""
                                    }
                                ),
                                placeholder: hub.t("inheritDefaultPh"),
                                accentColor: botAccent,
                                onChanged: { nextH, _ in
                                    selectionFeedbackSeq += 1
                                    if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                                },
                                onError: { error = $0 }
                            )
                        }
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(hub.t("subagentDefaultModel"))
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(.secondary)
                                Spacer(minLength: 8)
                                if hasSubOverride {
                                    Button(role: .destructive) {
                                        var cur = drafts[b.id] ?? d
                                        cur.subagentHarness = ""
                                        cur.subagentModel = ""
                                        drafts[b.id] = cur
                                        touchedBots.insert(b.id)
                                        saved = ""
                                    } label: {
                                        Text(hub.t("clear")).font(AppFont.font(.caption))
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                            HarnessModelFieldRow(
                                title: hub.t("subagentDefaultModel"),
                                harness: Binding(
                                    get: {
                                        let cur = drafts[b.id]?.subagentHarness ?? d.subagentHarness
                                        if !cur.isEmpty { return cur }
                                        if !subagentHarness.isEmpty { return subagentHarness }
                                        return !d.harness.isEmpty ? d.harness : defaultHarness
                                    },
                                    set: { next in
                                        var cur = drafts[b.id] ?? d
                                        cur.subagentHarness = next
                                        drafts[b.id] = cur
                                        touchedBots.insert(b.id)
                                        saved = ""
                                    }
                                ),
                                model: Binding(
                                    get: { drafts[b.id]?.subagentModel ?? d.subagentModel },
                                    set: { next in
                                        var cur = drafts[b.id] ?? d
                                        cur.subagentModel = next
                                        drafts[b.id] = cur
                                        touchedBots.insert(b.id)
                                        saved = ""
                                    }
                                ),
                                placeholder: hub.t("botSubagentInheritGlobalPh"),
                                accentColor: botAccent,
                                onChanged: { nextH, _ in
                                    selectionFeedbackSeq += 1
                                    if !nextH.isEmpty { Task { _ = try? await hub.loadModels(nextH) } }
                                },
                                onError: { error = $0 }
                            )
                        }
                    }.padding(.vertical, 2)
                }
            }
            Button { router.sheet = .createBot } label: { Label(hub.t("newBot"), systemImage: "plus") }
        }
    }
    private func sync() { guard hub.settings != nil else { return }; if !defaultHarnessTouched { defaultHarness = baseDefaultHarness }; if !defaultPermModeTouched { defaultPermMode = baseDefaultPermMode }; if !defaultTouched { defaultModel = baseDefaultModel }; if !subagentTouched { subagentHarness = baseSubagentHarness; subagentModel = baseSubagentModel }; syncBackgroundModel(); syncDrafts() }; private func syncDrafts() { let validIds = Set(hub.bots.map(\.id)); for id in drafts.keys where !validIds.contains(id) { drafts.removeValue(forKey: id) }; for b in hub.bots where !touchedBots.contains(b.id) { drafts[b.id] = BotDraft(harness: b.harness ?? "", model: origModel(b), subagentHarness: origSubagentHarness(b), subagentModel: origSubagentModel(b)) } }; private func registerHandlers() { router.registerSettingsHandlers(for: .models, dirty: dirty, save: { await saveAll() }, discard: { defaultHarnessTouched = false; defaultPermModeTouched = false; defaultTouched = false; subagentTouched = false; bgTouched = false; bgTestOk = nil; bgTestMessage = ""; touchedBots = []; drafts = [:]; sync() }) }
    private func saveAll() async -> Bool {
        hubDismissKeyboard(); error = ""; saved = ""
        do {
            let harnessChanged = defaultHarnessTouched && defaultHarness != baseDefaultHarness; let permModeChanged = defaultPermModeTouched && defaultPermMode != baseDefaultPermMode; let trimmedDefaultModel = defaultModel.trimmingCharacters(in: .whitespaces); let modelChanged = defaultTouched && trimmedDefaultModel != baseDefaultModel; let hasLegacyOverride = !(hub.settings?.defaultModels?[defaultHarness] ?? "").trimmingCharacters(in: .whitespaces).isEmpty; let patch: [String: String]? = (modelChanged || harnessChanged) && hasLegacyOverride
                ? [defaultHarness: ""]
                : nil
            try await hub.saveModelsSettings(changed: settingsChanged, defaultHarness: harnessChanged ? defaultHarness : nil, defaultPermissionMode: permModeChanged ? defaultPermMode : nil, defaultModel: (modelChanged || patch != nil) ? trimmedDefaultModel : nil, defaultModelsPatch: patch, subagentHarness: subagentChanged ? subagentHarness.trimmingCharacters(in: .whitespaces) : nil, subagentModel: subagentChanged ? subagentModel.trimmingCharacters(in: .whitespaces) : nil, backgroundModel: bgChanged ? backgroundModelPayload : nil, botUpdates: botUpdates); defaultHarnessTouched = false; defaultPermModeTouched = false; defaultTouched = false; subagentTouched = false; bgTouched = false; bgApiKey = ""; bgClearApiKey = false; touchedBots = []; drafts = [:]; sync(); router.updateSettingsDirty(for: .models, dirty: false); saved = hub.t("settingsSaved"); saveFeedbackSeq += 1
            return true
        } catch { self.error = errText(error, hub.t("saveFailed")); return false }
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
