import SwiftUI

struct SettingsModelsTab: View {
    @Environment(HubStore.self) var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) var p
    @Environment(\.openURL) var openURL

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    struct BotDraft: Equatable {
        var harness: String
        var model: String
    }

    @State var defaultHarness = ""
    @State private var defaultHarnessTouched = false
    @State private var defaultPermMode = "auto"
    @State private var defaultPermModeTouched = false
    @State private var defaultModel = ""
    @State private var defaultTouched = false
    @State var bgProvider = "harness"
    @State var bgHarness = ""
    @State var bgModel = ""
    @State var bgBaseUrl = ""
    @State var bgApiKey = ""
    @State var bgClearApiKey = false
    @State var bgTouched = false
    @State var bgTesting = false
    @State var bgTestOk: Bool? = nil
    @State var bgTestMessage = ""
    @State private var drafts: [String: BotDraft] = [:]
    @State private var touchedBots: Set<String> = []

    @State private var saveFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0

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

    private var baseDefaultPermMode: String {
        let m = PermissionModes.normalize(hub.settings?.defaultPermissionMode)
        return m.isEmpty ? "auto" : m
    }

    private func origModel(_ b: BotStatus) -> String {
        (b.modelInherited == true ? "" : (b.model ?? "")).trimmingCharacters(in: .whitespaces)
    }

    private var botSnapshotKeys: [String] {
        hub.bots.map { "\($0.id)|\($0.harness ?? "")|\($0.model ?? "")|\($0.modelInherited ?? false)" }
    }

    private var botUpdates: [(id: String, harness: String, model: String)] {
        hub.bots.compactMap { b in
            guard touchedBots.contains(b.id), let d = drafts[b.id] else { return nil }
            let m = d.model.trimmingCharacters(in: .whitespaces)
            return d.harness != (b.harness ?? "") || m != origModel(b) ? (b.id, d.harness, m) : nil
        }
    }

    private var settingsChanged: Bool {
        guard hub.settings != nil else { return false }
        return (defaultHarnessTouched && defaultHarness != baseDefaultHarness)
            || (defaultPermModeTouched && defaultPermMode != baseDefaultPermMode)
            || (defaultTouched && defaultModel.trimmingCharacters(in: .whitespaces) != baseDefaultModel)
            || bgChanged
    }

    private var dirty: Bool { settingsChanged || !botUpdates.isEmpty }

    private var modelsPreloadTaskKey: String {
        let ids = installedHarnesses.map(\.id).joined(separator: ",")
        return "\(hub.isConnected)|\(hub.modelsGeneration)|\(ids)"
    }

    var body: some View {
        defaultsSection
        backgroundModelSection
        botModelsSection
        enginesOverviewWithLifecycle
    }

    private var enginesOverviewWithLifecycle: some View {
        enginesOverviewWithSettingsObservers
            .task(id: hub.isConnected) {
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
            .sensoryFeedback(.success, trigger: saveFeedbackSeq)
            .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    private var enginesOverviewWithSettingsObservers: some View {
        enginesOverviewWithBaseObservers
            .onChange(of: hub.settings?.defaultModels) { _, _ in sync() }
            .onChange(of: hub.settings?.backgroundModel) { _, _ in syncBackgroundModel() }
            .onChange(of: hub.settings?.harnesses) { _, _ in sync() }
            .onChange(of: botSnapshotKeys) { _, _ in syncDrafts() }
    }

    private var enginesOverviewWithBaseObservers: some View {
        enginesOverviewSection
            .onChange(of: dirty) { _, v in
                if v {
                    registerHandlers()
                } else {
                    router.updateSettingsDirty(for: .models, dirty: false)
                }
            }
            .onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }
            .onChange(of: hub.settings?.defaultPermissionMode) { _, _ in sync() }
            .onChange(of: hub.settings?.defaultModel) { _, _ in sync() }
    }

    private var enginesOverviewSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Text(
                    installedHarnesses.isEmpty
                        ? hub.t("engineNoInstalled")
                        : installedHarnesses.map(\.title).joined(separator: " · ")
                )
                .font(AppFont.font(.body, weight: .semibold))
                Text(hub.t("engineMeshOverviewIntro"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
            }
            .padding(.vertical, 2)

            Button {
                router.selectSettingsTab(.remote)
            } label: {
                Label(hub.t("engineManageInDevices"), systemImage: "server.rack")
            }
        } header: {
            Text(hub.t("enginesTitle"))
        }
    }

    private var defaultsSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 3) {
                HubMenuPicker(
                    title: hub.t("defaultHarness"),
                    selection: Binding(
                        get: { defaultHarness },
                        set: { next in
                            guard next != defaultHarness else { return }
                            defaultHarness = next
                            defaultHarnessTouched = true
                            if !defaultModel.trimmingCharacters(in: .whitespaces).isEmpty {
                                defaultModel = ""
                                defaultTouched = true
                            }
                            saved = ""
                            Task { _ = try? await hub.loadModels(next) }
                        }
                    ),
                    options: installedHarnesses.map { ($0.id, $0.title) },
                    fallbackLabel: harnessLabelForSelection(defaultHarness, from: hub),
                    disabled: installedHarnesses.isEmpty
                )
                if installedHarnesses.isEmpty {
                    Text(hub.t("engineNoInstalled"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }

            HubFormField(label: hub.t("defaultModel")) {
                ModelFieldRow(
                    title: hub.t("defaultModel"),
                    harness: defaultHarness,
                    text: Binding(
                        get: { defaultModel },
                        set: {
                            guard $0 != defaultModel else { return }
                            defaultModel = $0
                            defaultTouched = true
                            saved = ""
                        }
                    ),
                    placeholder: hub.t("globalDefaultPh"),
                    defaultRowModel: "",
                    onError: { error = $0 }
                )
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
        } header: {
            Text(hub.t("globalDefaults"))
        } footer: {
            Text(hub.t("permDefaultModeDesc"))
        }
    }

    private var botModelsSection: some View {
        Section(hub.t("botModelsSection")) {
            if hub.bots.isEmpty {
                Text(hub.t("noBotsInSettings")).foregroundStyle(.secondary)
            } else {
                ForEach(Array(hub.bots.enumerated()), id: \.element.id) { i, b in
                    let d = drafts[b.id] ?? BotDraft(harness: b.harness ?? "", model: origModel(b))
                    let per = (hub.settings?.defaultModels?[d.harness] ?? "").trimmingCharacters(in: .whitespaces)
                    let ph = per.isEmpty ? resolveDefaultModel(defaultModel.trimmingCharacters(in: .whitespaces), d.harness, defaultHarness: defaultHarness) : per
                    VStack(alignment: .leading, spacing: 8) {
                        let identity = HStack(spacing: 10) {
                            BotAvatar(id: b.id, size: 28, index: i, avatar: b.avatar, color: b.color)
                            VStack(alignment: .leading, spacing: 0) {
                                Text(b.displayName)
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .lineLimit(1)
                                Text("@\(b.id)")
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                        let botHarnessLbl = harnessLabelForSelection(d.harness, from: hub)
                        let harnessControl: AnyView = {
                            if installedHarnesses.isEmpty {
                                return AnyView(Text(botHarnessLbl).foregroundStyle(p.mute))
                            }
                            return AnyView(
                                Menu {
                                    ForEach(installedHarnesses) { h in
                                        Button {
                                            guard h.id != d.harness else { return }
                                            selectionFeedbackSeq += 1
                                            drafts[b.id] = BotDraft(harness: h.id, model: "")
                                            touchedBots.insert(b.id)
                                            saved = ""
                                            Task { _ = try? await hub.loadModels(h.id) }
                                        } label: {
                                            if h.id == d.harness {
                                                Label(h.title, systemImage: "checkmark")
                                            } else {
                                                Text(h.title)
                                            }
                                        }
                                    }
                                } label: {
                                    (Text(botHarnessLbl).foregroundStyle(p.text2)
                                        + Text(" ")
                                        + Text(Image(systemName: "chevron.up.chevron.down"))
                                            .font(AppFont.font(.caption, weight: .medium))
                                            .foregroundStyle(p.mute))
                                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .hubBorderlessMenu()
                                .menuIndicator(.hidden)
                                .accessibilityLabel(hub.t("statHarness"))
                                .help(hub.t("statHarness"))
                                .accessibilityValue(botHarnessLbl)
                                .fixedSize()
                            )
                        }()

                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 10) {
                                identity
                                Spacer(minLength: 8)
                                harnessControl
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                identity
                                harnessControl
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        ModelFieldRow(
                            title: hub.t("statModel"),
                            harness: d.harness,
                            text: Binding(
                                get: { d.model },
                                set: {
                                    guard $0 != d.model else { return }
                                    var n = d
                                    n.model = $0
                                    drafts[b.id] = n
                                    touchedBots.insert(b.id)
                                    saved = ""
                                }
                            ),
                            placeholder: hub.t("inheritDefaultPh"),
                            resolvedDefaultModel: ph,
                            onError: { error = $0 }
                        )
                    }
                    .padding(.vertical, 2)
                }
            }

            Button { router.sheet = .createBot } label: {
                Label(hub.t("newBot"), systemImage: "plus")
            }
        }
    }

    private func sync() {
        guard hub.settings != nil else { return }
        if !defaultHarnessTouched { defaultHarness = baseDefaultHarness }
        if !defaultPermModeTouched { defaultPermMode = baseDefaultPermMode }
        if !defaultTouched { defaultModel = baseDefaultModel }
        syncBackgroundModel()
        syncDrafts()
    }

    private func syncDrafts() {
        let validIds = Set(hub.bots.map(\.id))
        for id in drafts.keys where !validIds.contains(id) {
            drafts.removeValue(forKey: id)
        }
        for b in hub.bots where !touchedBots.contains(b.id) {
            drafts[b.id] = BotDraft(harness: b.harness ?? "", model: origModel(b))
        }
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .models,
            dirty: dirty,
            save: { await saveAll() },
            discard: {
                defaultHarnessTouched = false
                defaultPermModeTouched = false
                defaultTouched = false
                bgTouched = false
                bgTestOk = nil
                bgTestMessage = ""
                touchedBots = []
                drafts = [:]
                sync()
            }
        )
    }

    private func saveAll() async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        do {
            let harnessChanged = defaultHarnessTouched && defaultHarness != baseDefaultHarness
            let permModeChanged = defaultPermModeTouched && defaultPermMode != baseDefaultPermMode
            let trimmedDefaultModel = defaultModel.trimmingCharacters(in: .whitespaces)
            let modelChanged = defaultTouched && trimmedDefaultModel != baseDefaultModel
            let hasLegacyOverride = !(hub.settings?.defaultModels?[defaultHarness] ?? "").trimmingCharacters(in: .whitespaces).isEmpty
            let patch: [String: String]? = (modelChanged || harnessChanged) && hasLegacyOverride
                ? [defaultHarness: ""]
                : nil
            try await hub.saveModelsSettings(
                changed: settingsChanged,
                defaultHarness: harnessChanged ? defaultHarness : nil,
                defaultPermissionMode: permModeChanged ? defaultPermMode : nil,
                defaultModel: (modelChanged || patch != nil) ? trimmedDefaultModel : nil,
                defaultModelsPatch: patch,
                backgroundModel: bgChanged ? backgroundModelPayload : nil,
                botUpdates: botUpdates
            )
            defaultHarnessTouched = false
            defaultPermModeTouched = false
            defaultTouched = false
            bgTouched = false
            bgApiKey = ""
            bgClearApiKey = false
            touchedBots = []
            drafts = [:]
            sync()
            router.updateSettingsDirty(for: .models, dirty: false)
            saved = hub.t("settingsSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
            return false
        }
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
