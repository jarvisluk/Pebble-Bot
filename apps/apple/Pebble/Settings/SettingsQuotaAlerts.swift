import SwiftUI

struct QuotaAlertsConfigDTO: Codable, Equatable {
    var enabled: Bool = false
    var warnPercent: Int = 20
    var criticalPercent: Int = 5
    var hysteresisPercent: Int = 5
    var burnFastPercentPerHour: Int = 30
    var dailyCap: Int = 10
    var resetNotify: Bool = true
    var resetSoonMinutes: Int = 0
    var resetSoonOnlyWhenLow: Bool = true
    var criticalBypassDnd: Bool = true
    var quietHoursEnabled: Bool = false
    var quietHoursStart: String = "23:00"
    var quietHoursEnd: String = "08:00"
    var accountAliases: [String: String]? = [:]
}

struct PushCategoriesDTO: Codable, Equatable {
    var bot: Bool = true
    var approvalsAndTakeover: Bool = true
    var projectSync: Bool = true
    var quota: Bool = true
    var systemAndMesh: Bool = true
}

struct QuotaAlertAliasTarget: Identifiable {
    let key: String
    let label: String
    var id: String { key }
}

extension HubStore {
    func loadQuotaAlertsConfig() async throws -> QuotaAlertsConfigDTO {
        try await callAPI("/api/harnesses/quota/alerts/config")
    }

    func saveQuotaAlertsConfig(_ cfg: QuotaAlertsConfigDTO) async throws -> QuotaAlertsConfigDTO {
        let data = try SharedJSONCodec.encode(cfg)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
        return try await callAPI("/api/harnesses/quota/alerts/config", method: "PUT", body: raw)
    }

    func sendTestQuotaAlert() async throws {
        struct Ack: Codable { let ok: Bool }
        let _: Ack = try await callAPI("/api/harnesses/quota/alerts/test", method: "POST")
    }

    func loadPushCategories() async throws -> PushCategoriesDTO {
        try await callAPI("/api/push/categories")
    }

    func savePushCategories(_ cats: PushCategoriesDTO) async throws -> PushCategoriesDTO {
        let data = try SharedJSONCodec.encode(cats)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
        return try await callAPI("/api/push/categories", method: "PUT", body: raw)
    }
}

struct SettingsQuotaAlertsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let aliasTargets: [QuotaAlertAliasTarget]

    @State private var cfg = QuotaAlertsConfigDTO()
    @State private var pushCats = PushCategoriesDTO()
    @State private var loaded = false
    @State private var saving = false
    @State private var showAdvanced = false
    @State private var statusMessage = ""

    var body: some View {
        Section(header: Text(hub.t("quotaAlertTitle"))) {
            // Core 1: Master toggle
            Toggle(isOn: Binding(
                get: { cfg.enabled },
                set: { next in
                    cfg.enabled = next
                    Task { await saveConfig() }
                }
            )) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("quotaAlertEnabled"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    Text(hub.t("quotaAlertEnabledHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }
            .disabled(saving || !loaded)

            // Core 2: Low quota warning / critical thresholds
            Stepper(value: $cfg.warnPercent, in: 1...99, step: 1, onEditingChanged: { editing in
                if !editing { Task { await saveConfig() } }
            }) {
                LabeledContent(hub.t("quotaAlertWarnPct")) {
                    Text("\(cfg.warnPercent)%")
                        .font(AppFont.font(.body, design: .monospaced))
                        .foregroundStyle(p.text2)
                }
            }
            .disabled(saving || !loaded)

            Stepper(value: $cfg.criticalPercent, in: 0...98, step: 1, onEditingChanged: { editing in
                if !editing { Task { await saveConfig() } }
            }) {
                LabeledContent(hub.t("quotaAlertCriticalPct")) {
                    Text("\(cfg.criticalPercent)%")
                        .font(AppFont.font(.body, design: .monospaced))
                        .foregroundStyle(p.text2)
                }
            }
            .disabled(saving || !loaded)

            // Core 3: Reset notification toggle
            Toggle(hub.t("quotaAlertResetNotify"), isOn: Binding(
                get: { cfg.resetNotify },
                set: { next in
                    cfg.resetNotify = next
                    Task { await saveConfig() }
                }
            ))
            .disabled(saving || !loaded)

            // Advanced grouped into native sheet
            Button {
                showAdvanced = true
            } label: {
                LabeledContent(hub.t("quotaAlertAdvanced")) {
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }
            .foregroundStyle(p.text)
            .accessibilityLabel(hub.t("quotaAlertAdvanced"))
            .help(hub.t("quotaAlertAdvanced"))
            .disabled(!loaded)

            if !statusMessage.isEmpty {
                Text(statusMessage)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
        .task {
            guard hub.isConnected, !loaded else { return }
            if let remote = try? await hub.loadQuotaAlertsConfig() {
                cfg = remote
            }
            if let cats = try? await hub.loadPushCategories() {
                pushCats = cats
            }
            loaded = true
        }
        .sheet(isPresented: $showAdvanced) {
            SettingsQuotaAlertsAdvancedSheet(
                cfg: $cfg,
                pushCats: $pushCats,
                aliasTargets: aliasTargets,
                onSave: {
                    await saveConfig()
                    await savePushCategories()
                },
                onTest: { await sendTest() },
                onClose: { showAdvanced = false }
            )
            .hubSheetFrame(width: 460, height: 540)
        }
    }

    private func saveConfig() async {
        guard cfg.criticalPercent < cfg.warnPercent else {
            statusMessage = hub.t("quotaAlertInvalidThresholds")
            return
        }
        saving = true
        defer { saving = false }
        do {
            cfg = try await hub.saveQuotaAlertsConfig(cfg)
            statusMessage = hub.t("quotaAlertSaved")
        } catch {
            statusMessage = error.localizedDescription
        }
    }

    private func savePushCategories() async {
        if let saved = try? await hub.savePushCategories(pushCats) {
            pushCats = saved
        }
    }

    private func sendTest() async {
        do {
            try await hub.sendTestQuotaAlert()
            statusMessage = hub.t("quotaAlertTestSent")
        } catch {
            statusMessage = hub.t("quotaAlertTestFailed")
        }
    }
}

private struct SettingsQuotaAlertsAdvancedSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Binding var cfg: QuotaAlertsConfigDTO
    @Binding var pushCats: PushCategoriesDTO
    let aliasTargets: [QuotaAlertAliasTarget]
    let onSave: () async -> Void
    let onTest: () async -> Void
    let onClose: () -> Void
    @State private var testing = false

    var body: some View {
        NavigationStack {
            Form {
                Section(header: Text(hub.t("quotaAlertBurnFastRate"))) {
                    Stepper(value: $cfg.burnFastPercentPerHour, in: 0...100, step: 5) {
                        LabeledContent(hub.t("quotaAlertBurnFastRate")) {
                            Text("\(cfg.burnFastPercentPerHour)%")
                                .font(AppFont.font(.body, design: .monospaced))
                                .foregroundStyle(p.text2)
                        }
                    }
                    Stepper(value: $cfg.dailyCap, in: 0...100, step: 1) {
                        LabeledContent(hub.t("quotaAlertDailyCap")) {
                            Text("\(cfg.dailyCap)")
                                .font(AppFont.font(.body, design: .monospaced))
                                .foregroundStyle(p.text2)
                        }
                    }
                }

                Section(header: Text(hub.t("pushCategoriesTitle"))) {
                    Toggle(hub.t("pushCatBot"), isOn: $pushCats.bot)
                    Toggle(hub.t("pushCatApprovals"), isOn: $pushCats.approvalsAndTakeover)
                    Toggle(hub.t("pushCatProjectSync"), isOn: $pushCats.projectSync)
                    Toggle(hub.t("pushCatQuota"), isOn: $pushCats.quota)
                    Toggle(hub.t("pushCatSystem"), isOn: $pushCats.systemAndMesh)
                }

                Section(header: Text(hub.t("quotaAlertResetSoon"))) {
                    Picker(hub.t("quotaAlertResetSoon"), selection: $cfg.resetSoonMinutes) {
                        Text(hub.t("quotaAlertResetSoonMinutesOff")).tag(0)
                        Text("15m").tag(15)
                        Text("30m").tag(30)
                        Text("60m").tag(60)
                    }
                    .labelsHidden()
                    if cfg.resetSoonMinutes > 0 {
                        Toggle(hub.t("quotaAlertResetSoonOnlyLow"), isOn: $cfg.resetSoonOnlyWhenLow)
                    }
                }

                Section(header: Text(hub.t("quotaAlertQuietHours"))) {
                    Toggle(hub.t("quotaAlertQuietHours"), isOn: $cfg.quietHoursEnabled)
                    if cfg.quietHoursEnabled {
                        TextField(hub.t("quotaAlertQuietStart"), text: $cfg.quietHoursStart)
                        TextField(hub.t("quotaAlertQuietEnd"), text: $cfg.quietHoursEnd)
                        Toggle(hub.t("quotaAlertCriticalBypassDnd"), isOn: $cfg.criticalBypassDnd)
                    }
                }

                if !aliasTargets.isEmpty {
                    Section(
                        header: Text(hub.t("quotaAlertAccountAliases")),
                        footer: Text(hub.t("quotaAlertAccountAliasesHint"))
                    ) {
                        ForEach(aliasTargets) { target in
                            LabeledContent(target.label) {
                                TextField(
                                    hub.t("quotaAlertAccountAliasesPlaceholder"),
                                    text: Binding(
                                        get: { cfg.accountAliases?[target.key] ?? "" },
                                        set: { val in
                                            var dict = cfg.accountAliases ?? [:]
                                            let trimmed = val.trimmingCharacters(in: .whitespacesAndNewlines)
                                            if trimmed.isEmpty {
                                                dict.removeValue(forKey: target.key)
                                            } else {
                                                dict[target.key] = trimmed
                                            }
                                            cfg.accountAliases = dict
                                        }
                                    )
                                )
                                .multilineTextAlignment(.trailing)
                            }
                        }
                    }
                }

                Section {
                    Button {
                        testing = true
                        Task {
                            await onTest()
                            testing = false
                        }
                    } label: {
                        Text(hub.t("quotaAlertTestPush"))
                    }
                    .disabled(testing)
                }
            }
            .hubForm()
            .navigationTitle(hub.t("quotaAlertAdvanced"))
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(hub.t("cancel"), action: onClose)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(hub.t("save")) {
                        Task {
                            await onSave()
                            onClose()
                        }
                    }
                }
            }
        }
    }
}
