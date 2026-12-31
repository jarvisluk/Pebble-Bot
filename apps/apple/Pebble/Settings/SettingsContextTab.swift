import SwiftUI

enum ContextSectionMode: String, Equatable {
    case policy
    case diagnostics
}

struct SettingsContextTab: View {
    @Environment(HubStore.self) var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) var p
    @Environment(\.dynamicTypeSize) var dynamicTypeSize

    var mode: ContextSectionMode = .policy
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?
    private var draft: SettingsContextDraft { router.settingsDrafts.context }
    private var scAutoRotate: Bool {
        get { draft.scAutoRotate }
        nonmutating set { draft.scAutoRotate = newValue }
    }
    private var scShowContextStats: Bool {
        get { draft.scShowContextStats }
        nonmutating set { draft.scShowContextStats = newValue }
    }
    private var scRecentMessages: String {
        get { draft.scRecentMessages }
        nonmutating set { draft.scRecentMessages = newValue }
    }
    private var scMinRotateTokens: String {
        get { draft.scMinRotateTokens }
        nonmutating set { draft.scMinRotateTokens = newValue }
    }
    private var scSeedMaxChars: String {
        get { draft.scSeedMaxChars }
        nonmutating set { draft.scSeedMaxChars = newValue }
    }
    private var scFallbackTtlSec: String {
        get { draft.scFallbackTtlSec }
        nonmutating set { draft.scFallbackTtlSec = newValue }
    }
    private var scContextWindowTokens: String {
        get { draft.scContextWindowTokens }
        nonmutating set { draft.scContextWindowTokens = newValue }
    }
    private var scAutoCompactThresholdPct: String {
        get { draft.scAutoCompactThresholdPct }
        nonmutating set { draft.scAutoCompactThresholdPct = newValue }
    }
    private var scTouched: Bool {
        get { draft.scTouched }
        nonmutating set { draft.scTouched = newValue }
    }
    private var showAdvancedBinding: Binding<Bool> {
        Binding(get: { draft.showAdvanced }, set: { draft.showAdvanced = $0 })
    }
    @State private var clearingOverrides = false

    @State var probeHarness = ""
    @State var probeProvider = ""
    @State var probeModel = ""
    @State var evalDays = 30
    @State var busy = ""
    @State private var saveFeedbackSeq = 0

    @State var receiptBotId = ""
    @State var receiptsLoading = false
    @State var receipts: [ContextReceipt] = []
    @State var compactionBlocks: [CompactionBlock] = []
    @State var expandedReceiptId: Int64? = nil

    var harnesses: [HarnessInfo] { settingsHarnessList(from: hub) }
    var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }
    private var harnessAutoRotateOverrides: [(id: String, label: String, enabled: Bool)] {
        guard let map = hub.settings?.sessionContext?.harnessAutoRotate, !map.isEmpty else { return [] }
        let labels = Dictionary(uniqueKeysWithValues: (hub.settings?.harnesses ?? []).map { ($0.id, $0.label ?? $0.id) })
        return map.keys.sorted().compactMap { key in
            let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, let enabled = map[key] else { return nil }
            return (id: trimmed, label: labels[trimmed] ?? trimmed, enabled: enabled)
        }
    }
    private var baseDefaultHarness: String {
        if let dh = hub.settings?.defaultHarness, !dh.isEmpty { return dh }
        return installedHarnesses.first?.id ?? ""
    }
    private var baseScAutoRotate: Bool { hub.settings?.sessionContext?.autoRotate ?? false }
    private var baseScShowContextStats: Bool { hub.settings?.sessionContext?.showContextStats ?? false }
    private var baseScRecentMessages: Int { hub.settings?.sessionContext?.recentMessages ?? 16 }
    private var baseScMinRotateTokens: Int { hub.settings?.sessionContext?.minRotateTokens ?? 24000 }
    private var baseScSeedMaxChars: Int { hub.settings?.sessionContext?.seedMaxChars ?? 28000 }
    private var baseScFallbackTtlSec: Int { hub.settings?.sessionContext?.fallbackTtlSec ?? 300 }
    private var baseScContextWindowTokens: Int { let v = hub.settings?.sessionContext?.contextWindowTokens ?? 0; return v > 0 ? v : 0 }
    private var baseScContextWindowTokensText: String { baseScContextWindowTokens > 0 ? "\(baseScContextWindowTokens)" : "" }
    private var baseScAutoCompactThresholdPct: Int {
        let v = hub.settings?.sessionContext?.autoCompactThresholdPct ?? 0
        return (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(v) ? v : defaultAutoCompactThresholdPct
    }

    private var previewAutoCompactTriggerTokens: Int {
        let cwTrim = scContextWindowTokens.trimmingCharacters(in: .whitespacesAndNewlines)
        let cw: Int = {
            if cwTrim.isEmpty { return defaultContextWindowTokens }
            if let v = Int(cwTrim), (minContextWindowTokens...maxContextWindowTokens).contains(v) { return v }
            return baseScContextWindowTokens > 0 ? baseScContextWindowTokens : defaultContextWindowTokens
        }()
        let pctTrim = scAutoCompactThresholdPct.trimmingCharacters(in: .whitespacesAndNewlines)
        let pct: Int = {
            if let v = Int(pctTrim), (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(v) { return v }
            return baseScAutoCompactThresholdPct
        }()
        return cw * pct / 100
    }
    private var dirty: Bool {
        guard hub.settings != nil, scTouched else { return false }
        return scAutoRotate != baseScAutoRotate
            || scShowContextStats != baseScShowContextStats
            || scRecentMessages.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScRecentMessages)"
            || scMinRotateTokens.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScMinRotateTokens)"
            || scSeedMaxChars.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScSeedMaxChars)"
            || scFallbackTtlSec.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScFallbackTtlSec)"
            || scContextWindowTokens.trimmingCharacters(in: .whitespacesAndNewlines) != baseScContextWindowTokensText
            || scAutoCompactThresholdPct.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScAutoCompactThresholdPct)"
    }
    var body: some View {
        Group {
            if mode == .policy {
                autoCompactSection
                sessionContextSection
            } else {
                cacheWindowsSection
                contextReceiptsSection
            }
        }
        .task(id: "\(hub.isConnected)|\(mode.rawValue)") {
            guard hub.isConnected else { return }
            _ = try? await hub.loadSettings()
            sync()
            if mode == .diagnostics {
                _ = try? await hub.loadCacheWindows()
                if receiptBotId.isEmpty, let first = hub.bots.first?.id {
                    receiptBotId = first
                }
                if !receiptBotId.isEmpty {
                    await loadReceiptsAndBlocks(botId: receiptBotId)
                }
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.modelsGeneration)|\(installedHarnesses.map(\.id).joined(separator: ","))") {
            guard hub.isConnected else { return }
            await preloadAllModels(force: false)
        }
        .task(id: "\(hub.isConnected)|\(hub.activeCacheProbes.isEmpty)") {
            guard hub.isConnected, !hub.activeCacheProbes.isEmpty else { return }
            while !Task.isCancelled && !hub.activeCacheProbes.isEmpty {
                try? await Task.sleep(for: .seconds(5))
                if Task.isCancelled { return }
                _ = try? await hub.loadCacheWindows()
            }
        }
        .onAppear {
            sync()
            if mode == .policy { registerHandlers() }
        }
        .onDisappear {
            if mode == .policy { router.clearSettingsHandlers(for: .memory) }
        }
        .onChange(of: dirty) { _, v in
            guard mode == .policy else { return }
            if v { registerHandlers() } else { router.updateSettingsDirty(for: .memory, dirty: false) }
        }
        .onChange(of: hub.settings?.sessionContext) { _, _ in sync() }
        .onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }
        .onChange(of: hub.settings?.harnesses) { _, _ in sync() }
        .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var autoCompactSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 5) {
                HubInlineField(label: hub.t("ctxWindowLabel")) {
                    TextField(hub.t("ctxWindowLabel"), text: scBinding(\.scContextWindowTokens), prompt: Text(hub.t("ctxWindowPh"))).monoInput().numberPadKeyboard()
                }
                Text(hub.t("ctxWindowHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: 5) {
                HubInlineField(label: hub.t("ctxAutoCompactThresholdLabel")) {
                    TextField(hub.t("ctxAutoCompactThresholdLabel"), text: scBinding(\.scAutoCompactThresholdPct), prompt: Text(hub.t("ctxAutoCompactThresholdPh"))).monoInput().numberPadKeyboard()
                }
                Text(hub.t("ctxAutoCompactThresholdHint", ["tokens": formatCompactTokens(previewAutoCompactTriggerTokens)]))
                    .font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
            }
        } header: {
            Text(hub.t("ctxWindowSectionTitle"))
        } footer: {
            Text("\(hub.t("scopeHintGlobal"))\n\(hub.t("ctxWindowSectionDesc"))")
        }
    }

    private var sessionContextSection: some View {
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        return Section {
            Toggle(hub.t("sessionContextAutoRotate"), isOn: scBinding(\.scAutoRotate)).tint(p.sageInk)
            if !harnessAutoRotateOverrides.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(hub.t("harnessAutoRotateOverridesLabel")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        Spacer()
                        if harnessAutoRotateOverrides.count > 1 {
                            Button(hub.t("harnessAutoRotateClearAll")) { clearHarnessAutoRotateOverride(nil) }
                                .font(AppFont.font(.caption))
                                .disabled(clearingOverrides)
                        }
                    }
                    ForEach(harnessAutoRotateOverrides, id: \.id) { item in
                        HStack(spacing: 8) {
                            Text("\(item.label): \(item.enabled ? hub.t("harnessAutoRotateOverrideOn") : hub.t("harnessAutoRotateOverrideOff"))")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                            Spacer()
                            Button(hub.t("harnessAutoRotateClearOverride")) { clearHarnessAutoRotateOverride(item.id) }
                                .font(AppFont.font(.caption))
                                .disabled(clearingOverrides)
                        }
                    }
                }
            }
            Toggle(hub.t("sessionContextShowStats"), isOn: scBinding(\.scShowContextStats)).tint(p.sageInk)
            if showDev {
                DisclosureGroup(hub.t("ctxAdvancedSettings"), isExpanded: showAdvancedBinding) {
                    VStack(alignment: .leading, spacing: 10) {
                        Text(hub.t("ctxAdvancedSettingsDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                        HubInlineField(label: hub.t("sessionContextRecentMessages")) {
                            TextField(hub.t("sessionContextRecentMessages"), text: scBinding(\.scRecentMessages), prompt: Text(hub.t("sessionContextRecentMessagesPh"))).monoInput().numberPadKeyboard()
                        }
                        VStack(alignment: .leading, spacing: 5) {
                            HubInlineField(label: hub.t("sessionContextMinRotateTokens")) {
                                TextField(hub.t("sessionContextMinRotateTokens"), text: scBinding(\.scMinRotateTokens), prompt: Text(hub.t("sessionContextMinRotateTokensPh"))).monoInput().numberPadKeyboard()
                            }
                            Text(hub.t("sessionContextMinRotateTokensHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                        }
                        HubInlineField(label: hub.t("sessionSeedMaxChars")) {
                            TextField(hub.t("sessionSeedMaxChars"), text: scBinding(\.scSeedMaxChars), prompt: Text("28000")).monoInput().numberPadKeyboard()
                        }
                        HubInlineField(label: hub.t("sessionContextFallbackTtl")) {
                            TextField(hub.t("sessionContextFallbackTtl"), text: scBinding(\.scFallbackTtlSec), prompt: Text(hub.t("sessionContextFallbackTtlPh"))).monoInput().numberPadKeyboard()
                        }
                    }.padding(.top, 8)
                }
            }
        } header: {
            Text(hub.t("sessionContextTitle"))
        } footer: {
            Text(hub.t("sessionContextDesc"))
        }
    }

    private func scBinding<T: Equatable>(_ keyPath: ReferenceWritableKeyPath<SettingsContextDraft, T>) -> Binding<T> {
        let targetDraft = draft
        return Binding(
            get: { targetDraft[keyPath: keyPath] },
            set: {
                guard $0 != targetDraft[keyPath: keyPath] else { return }
                targetDraft[keyPath: keyPath] = $0
                targetDraft.scTouched = true
                saved = ""
            }
        )
    }
    private func sync() {
        guard hub.settings != nil else { return }
        if !scTouched {
            scAutoRotate = baseScAutoRotate
            scShowContextStats = baseScShowContextStats
            scRecentMessages = "\(baseScRecentMessages)"
            scMinRotateTokens = "\(baseScMinRotateTokens)"
            scSeedMaxChars = "\(baseScSeedMaxChars)"
            scFallbackTtlSec = "\(baseScFallbackTtlSec)"
            scContextWindowTokens = baseScContextWindowTokensText
            scAutoCompactThresholdPct = "\(baseScAutoCompactThresholdPct)"
        }
        if probeHarness.isEmpty {
            probeHarness = baseDefaultHarness.isEmpty ? (installedHarnesses.first?.id ?? "") : baseDefaultHarness
        }
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(for: .memory, dirty: dirty, save: { await saveAll() }, discard: { scTouched = false; sync() })
    }
    private func saveAll() async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        let rmStr = scRecentMessages.trimmingCharacters(in: .whitespacesAndNewlines)
        let mtStr = scMinRotateTokens.trimmingCharacters(in: .whitespacesAndNewlines)
        let smStr = scSeedMaxChars.trimmingCharacters(in: .whitespacesAndNewlines)
        let ttlStr = scFallbackTtlSec.trimmingCharacters(in: .whitespacesAndNewlines)
        let cwStr = scContextWindowTokens.trimmingCharacters(in: .whitespacesAndNewlines)
        let pctStr = scAutoCompactThresholdPct.trimmingCharacters(in: .whitespacesAndNewlines)
        var payload: [String: Any] = [:]
        if scAutoRotate != baseScAutoRotate { payload["autoRotate"] = scAutoRotate }
        if scShowContextStats != baseScShowContextStats { payload["showContextStats"] = scShowContextStats }
        if rmStr != "\(baseScRecentMessages)" {
            guard let rm = rmStr.isEmpty ? baseScRecentMessages : Int(rmStr), rm >= 0 else { self.error = hub.t("sessionContextInvalidNumber"); return false }
            let clamped = min(100, rm)
            if clamped != baseScRecentMessages { payload["recentMessages"] = clamped }
        }
        if mtStr != "\(baseScMinRotateTokens)" {
            guard let mt = mtStr.isEmpty ? baseScMinRotateTokens : Int(mtStr), mt >= 0 else { self.error = hub.t("sessionContextInvalidNumber"); return false }
            if mt != baseScMinRotateTokens { payload["minRotateTokens"] = mt }
        }
        if smStr != "\(baseScSeedMaxChars)" {
            guard let sm = smStr.isEmpty ? baseScSeedMaxChars : Int(smStr), sm >= 0 else { self.error = hub.t("sessionContextInvalidNumber"); return false }
            if sm != baseScSeedMaxChars { payload["seedMaxChars"] = sm }
        }
        if ttlStr != "\(baseScFallbackTtlSec)" {
            guard let ttl = ttlStr.isEmpty ? baseScFallbackTtlSec : Int(ttlStr), ttl >= 0 else { self.error = hub.t("sessionContextInvalidNumber"); return false }
            if ttl != baseScFallbackTtlSec { payload["fallbackTtlSec"] = ttl }
        }
        if cwStr != baseScContextWindowTokensText {
            let cw: Int
            if cwStr.isEmpty { cw = 0 } else if let parsed = Int(cwStr), (minContextWindowTokens...maxContextWindowTokens).contains(parsed) { cw = parsed } else { self.error = hub.t("ctxWindowInvalid"); return false }
            if cw != baseScContextWindowTokens { payload["contextWindowTokens"] = cw }
        }
        if pctStr != "\(baseScAutoCompactThresholdPct)" {
            guard let pct = pctStr.isEmpty ? baseScAutoCompactThresholdPct : Int(pctStr), (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(pct) else { self.error = hub.t("ctxAutoCompactThresholdInvalid"); return false }
            if pct != baseScAutoCompactThresholdPct { payload["autoCompactThresholdPct"] = pct }
        }
        do {
            if !payload.isEmpty { try await hub.saveSessionContext(payload) }
            scTouched = false
            sync()
            router.updateSettingsDirty(for: .memory, dirty: false)
            saved = hub.t("settingsSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    private func clearHarnessAutoRotateOverride(_ harnessId: String?) {
        guard !clearingOverrides else { return }
        clearingOverrides = true
        error = ""
        saved = ""
        let remaining: [String: Bool] = {
            guard let target = harnessId else { return [:] }
            var out: [String: Bool] = [:]
            for item in harnessAutoRotateOverrides where item.id != target {
                out[item.id] = item.enabled
            }
            return out
        }()
        Task {
            do {
                try await hub.saveSessionContext(["harnessAutoRotate": [String: Bool]()])
                if !remaining.isEmpty {
                    try await hub.saveSessionContext(["harnessAutoRotate": remaining])
                }
                saved = hub.t("settingsSaved")
                saveFeedbackSeq += 1
            } catch {
                self.error = errText(error, hub.t("saveFailed"))
            }
            clearingOverrides = false
        }
    }

    func loadReceiptsAndBlocks(botId: String) async {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard hub.isConnected, !trimmed.isEmpty else {
            receipts = []
            compactionBlocks = []
            return
        }
        receiptsLoading = true
        defer { receiptsLoading = false }
        async let rTask = try? hub.loadContextReceipts(botId: trimmed, limit: 20)
        async let bTask = try? hub.loadCompactionBlocks(botId: trimmed, activeOnly: true, limit: 20)
        let (rResp, bResp) = await (rTask, bTask)
        receipts = rResp?.receipts ?? []
        compactionBlocks = bResp?.blocks ?? []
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

    func run(_ key: String, _ fail: String, _ op: @escaping () async throws -> String?) {
        error = ""
        saved = ""
        busy = key
        Task {
            do {
                if let msg = try await op() { saved = msg }
            } catch {
                self.error = errText(error, hub.t(fail))
            }
            busy = ""
        }
    }
}
