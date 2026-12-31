import SwiftUI

struct PushCategoriesDTO: Codable, Equatable {
    var bot: Bool = true
    var approvalsAndTakeover: Bool = true
    var projectSync: Bool = true
    var quota: Bool = true
    var systemAndMesh: Bool = true
}

extension HubStore {
    func loadPushCategories() async throws -> PushCategoriesDTO {
        try await callAPI("/api/push/categories")
    }

    func savePushCategories(_ cats: PushCategoriesDTO) async throws -> PushCategoriesDTO {
        let data = try SharedJSONCodec.encode(cats)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
        return try await callAPI("/api/push/categories", method: "PUT", body: raw)
    }
}

struct SettingsGeneralTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @State private var pushCats = PushCategoriesDTO()
    @State private var pushCatsLoaded = false
    @State private var pushCatsSaving = false

    var body: some View {
        if hub.isConnected {
            conversationSection
            pushCategoriesSection
        } else {
            Section {
                Text(hub.t("notConnectedHost"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } footer: {
                Text(hub.t("scopeHintGlobal"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
        Color.clear
            .frame(height: 0)
            .listRowBackground(Color.clear)
            .hubChromelessFormRow()
            .task(id: hub.isConnected) { await loadPushCategoriesIfNeeded() }
    }

    @ViewBuilder
    private var pushCategoriesSection: some View {
        if pushCatsLoaded {
            Section {
                pushCategoryToggle("pushCatBot", keyPath: \.bot)
                pushCategoryToggle("pushCatApprovals", keyPath: \.approvalsAndTakeover)
                pushCategoryToggle("pushCatProjectSync", keyPath: \.projectSync)
                pushCategoryToggle("pushCatQuota", keyPath: \.quota)
                pushCategoryToggle("pushCatSystem", keyPath: \.systemAndMesh)
            } header: {
                Text(hub.t("pushCategoriesTitle"))
            } footer: {
                Text(hub.t("pushCategoriesHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
    }

    private func pushCategoryToggle(_ titleKey: String, keyPath: WritableKeyPath<PushCategoriesDTO, Bool>) -> some View {
        Toggle(
            hub.t(titleKey),
            isOn: Binding(
                get: { pushCats[keyPath: keyPath] },
                set: { nextVal in
                    var next = pushCats
                    next[keyPath: keyPath] = nextVal
                    Task { await savePushCategories(next) }
                }
            )
        )
        .tint(p.sageInk)
        .disabled(pushCatsSaving)
    }

    private func loadPushCategoriesIfNeeded() async {
        guard hub.isConnected else {
            pushCatsLoaded = false
            return
        }
        if let remote = try? await hub.loadPushCategories() {
            pushCats = remote
            pushCatsLoaded = true
        } else {
            pushCatsLoaded = false
        }
    }

    private func savePushCategories(_ next: PushCategoriesDTO) async {
        let prev = pushCats
        pushCats = next
        pushCatsSaving = true
        defer { pushCatsSaving = false }
        do {
            pushCats = try await hub.savePushCategories(next)
            hub.showToast(hub.t("pushCategoriesSaved"))
        } catch {
            pushCats = prev
            hub.showToast(hub.t("pushCategoriesSaveFailed"))
        }
    }

    @ViewBuilder
    private var conversationSection: some View {
        let mode = hub.settings?.defaultRunningSendMode == "queue" ? "queue" : "steer"
        let modeDesc = mode == "queue" ? hub.t("runningSendModeQueueDesc") : hub.t("runningSendModeSteerDesc")
        let predictionsOn = hub.settings?.composerPredictionsEnabled ?? true
        let currentPrimary = hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? hub.bots.first?.id ?? ""
        let botOptions: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }
        let currentTz = (hub.settings?.defaultTimezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let detectedTz = hub.detectedTimezone.trimmingCharacters(in: .whitespacesAndNewlines)
        let tzOptions: [(String, String)] = {
            var out: [(String, String)] = [("", hub.t("defaultTimezoneFollowNode"))]
            var seen = Set<String>([""])
            for candidate in [currentTz, detectedTz] + commonIANATimezones {
                let s = candidate.trimmingCharacters(in: .whitespacesAndNewlines)
                if !s.isEmpty && seen.insert(s).inserted {
                    out.append((s, s))
                }
            }
            return out
        }()

        Section {
            HubMenuPicker(
                title: hub.t("runningSendModeLabel"),
                selection: Binding(
                    get: { mode },
                    set: { next in Task { try? await hub.setDefaultRunningSendMode(next) } }
                ),
                options: [
                    ("steer", hub.t("runningSendModeSteer")),
                    ("queue", hub.t("runningSendModeQueue")),
                ]
            )
            Toggle(
                hub.t("composerPredictionsLabel"),
                isOn: Binding(
                    get: { predictionsOn },
                    set: { next in Task { try? await hub.setComposerPredictionsEnabled(next) } }
                )
            )
            .tint(p.sageInk)
            .accessibilityIdentifier("settings.general.composerPredictions")
            if predictionsOn && !ComposerPredictionLogic.isBackgroundModelConfigured(hub.settings?.backgroundModel) {
                HStack(alignment: .center, spacing: 10) {
                    Text(hub.t("composerPredictionBgModelMissing"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 4)
                    Button(hub.t("bgModelOpenModelsSettings")) {
                        router.modelsSubTab = .routing
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityIdentifier("settings.general.composerPredictionsOpenModels")
                }
                .accessibilityIdentifier("settings.general.composerPredictionsBgHint")
            }
            if !hub.bots.isEmpty {
                HubMenuPicker(
                    title: hub.t("primaryBotLabel"),
                    selection: Binding<String>(
                        get: { currentPrimary },
                        set: { next in
                            Task { @MainActor in
                                try? await hub.setPrimaryBot(next)
                            }
                        }
                    ),
                    options: botOptions
                )
            }
            HubMenuPicker(
                title: hub.t("defaultTimezoneLabel"),
                selection: Binding<String>(
                    get: { currentTz },
                    set: { next in
                        Task { @MainActor in
                            do {
                                try await hub.setDefaultTimezone(next)
                                hub.showToast(hub.t("defaultTimezoneSaved"))
                            } catch {
                                hub.showToast(errText(error, hub.t("defaultTimezoneSaveFailed")))
                            }
                        }
                    }
                ),
                options: tzOptions
            )
            .disabled(hub.timezoneSwitching)
            if !detectedTz.isEmpty && detectedTz != currentTz {
                Button(hub.t("defaultTimezoneUseDevice", ["tz": detectedTz])) {
                    Task { @MainActor in
                        do {
                            try await hub.setDefaultTimezone(detectedTz)
                            hub.showToast(hub.t("defaultTimezoneSaved"))
                        } catch {
                            hub.showToast(errText(error, hub.t("defaultTimezoneSaveFailed")))
                        }
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(hub.timezoneSwitching)
            }
        } header: {
            Text(hub.t("conversationSection"))
        } footer: {
            let base = hub.bots.isEmpty
                ? "\(modeDesc)\n\(hub.t("composerPredictionsDesc"))\n\(hub.t("defaultTimezoneDesc"))"
                : "\(modeDesc)\n\(hub.t("composerPredictionsDesc"))\n\(hub.t("primaryBotDesc"))\n\(hub.t("defaultTimezoneDesc"))"
            Text("\(hub.t("scopeHintGlobal"))\n\(base)")
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }
}
