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

    func loadPushStatus() async throws -> PushStatusInfo {
        try await callAPI("/api/push/status")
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
    @State private var pushStatus: PushStatusInfo? = nil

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
        if pushCatsLoaded || pushStatus != nil {
            Section {
                if let st = pushStatus {
                    pushStatusRow(st)
                }
                if pushCatsLoaded {
                    pushCategoryToggle("pushCatBot", keyPath: \.bot)
                    pushCategoryToggle("pushCatApprovals", keyPath: \.approvalsAndTakeover)
                    pushCategoryToggle("pushCatProjectSync", keyPath: \.projectSync)
                    pushCategoryToggle("pushCatQuota", keyPath: \.quota)
                    pushCategoryToggle("pushCatSystem", keyPath: \.systemAndMesh)
                }
            } header: {
                Text(hub.t("pushCategoriesTitle"))
            } footer: {
                Text(hub.t("pushCategoriesHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
    }

    @ViewBuilder
    private func pushStatusRow(_ st: PushStatusInfo) -> some View {
        if let err = st.lastPushError,
           !((err.code ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
             (err.message ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
            let errTitle = formatPushErrorTitle(err)
            let providerLabel = formatPushProvider(err.provider)
            let timeLabel = formatPushTime(err.occurredAt)
            let metaLine = [providerLabel, timeLabel].filter { !$0.isEmpty }.joined(separator: " · ")
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.pinkInk)
                        .accessibilityHidden(true)
                    Text("\(hub.t("pushStatusErrorTitle")): \(errTitle)")
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.pinkInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !metaLine.isEmpty {
                    Text(metaLine)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.pinkInk)
                }
                if let detail = err.message?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !detail.isEmpty, detail != errTitle {
                    Text(detail)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.pinkInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(p.pink, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .accessibilityIdentifier("settings.general.pushLastError")
        } else {
            Text(st.configured ? hub.t("pushStatusHealthy") : hub.t("pushStatusNotConfigured"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .accessibilityIdentifier("settings.general.pushStatusHealthy")
        }
    }

    private func formatPushErrorTitle(_ err: PushErrorInfo) -> String {
        let code = (err.code ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !code.isEmpty {
            let key = "pushErr_\(code)"
            let localized = hub.t(key)
            if !localized.isEmpty && localized != key {
                return localized
            }
        }
        let msg = (err.message ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return msg.isEmpty ? hub.t("pushErr_push_delivery_failed") : msg
    }

    private func formatPushProvider(_ provider: String?) -> String {
        let clean = (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if clean == "apns" { return hub.t("pushProviderApns") }
        if clean == "relay" { return hub.t("pushProviderRelay") }
        return clean.isEmpty ? "" : clean.uppercased()
    }

    private static let pushIsoFractionalFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let pushIsoBasicFormatter = ISO8601DateFormatter()

    private static let pushTimeFormatter: DateFormatter = {
        let fmt = DateFormatter()
        fmt.dateFormat = "MM-dd HH:mm"
        return fmt
    }()

    private func formatPushTime(_ iso: String?) -> String {
        let raw = (iso ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty else { return "" }
        let date = Self.pushIsoFractionalFormatter.date(from: raw)
            ?? Self.pushIsoBasicFormatter.date(from: raw)
        guard let date else { return raw }
        return Self.pushTimeFormatter.string(from: date)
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
            pushStatus = nil
            return
        }
        async let catsTask: PushCategoriesDTO? = try? await hub.loadPushCategories()
        async let statusTask: PushStatusInfo? = try? await hub.loadPushStatus()
        let (remoteCats, remoteStatus) = await (catsTask, statusTask)
        if let remoteCats {
            pushCats = remoteCats
            pushCatsLoaded = true
        } else {
            pushCatsLoaded = false
        }
        pushStatus = remoteStatus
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
