import SwiftUI

struct SettingsContextTab: View {
    @Environment(HubStore.self) var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) var p
    @Environment(\.dynamicTypeSize) var dynamicTypeSize

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var scAutoRotate = false
    @State private var scShowContextStats = false
    @State private var scRecentMessages = "16"
    @State private var scMinRotateTokens = "24000"
    @State private var scSeedMaxChars = "28000"
    @State private var scFallbackTtlSec = "300"
    @State private var scContextWindowTokens = ""
    @State private var scAutoCompact = false
    @State private var scAutoCompactThresholdPct = "\(defaultAutoCompactThresholdPct)"
    @State private var scAutoCompactHarnesses = defaultAutoCompactHarnesses
    @State private var scTouched = false

    @State var probeHarness = ""
    @State var probeProvider = ""
    @State var probeModel = ""
    @State var evalDays = 30
    @State var busy = ""
    @State private var harnessFeedbackSeq = 0
    @State private var saveFeedbackSeq = 0

    var harnesses: [HarnessInfo] { settingsHarnessList(from: hub) }
    var installedHarnesses: [HarnessInfo] { installedHarnessList(from: hub) }

    private var baseDefaultHarness: String {
        if let dh = hub.settings?.defaultHarness, !dh.isEmpty { return dh }
        return installedHarnesses.first?.id ?? ""
    }

    private var baseScAutoRotate: Bool {
        hub.settings?.sessionContext?.autoRotate ?? false
    }

    private var baseScShowContextStats: Bool {
        hub.settings?.sessionContext?.showContextStats ?? false
    }

    private var baseScRecentMessages: Int {
        hub.settings?.sessionContext?.recentMessages ?? 16
    }

    private var baseScMinRotateTokens: Int {
        hub.settings?.sessionContext?.minRotateTokens ?? 24000
    }

    private var baseScSeedMaxChars: Int {
        hub.settings?.sessionContext?.seedMaxChars ?? 28000
    }

    private var baseScFallbackTtlSec: Int {
        hub.settings?.sessionContext?.fallbackTtlSec ?? 300
    }

    private var baseScContextWindowTokens: Int {
        let v = hub.settings?.sessionContext?.contextWindowTokens ?? 0
        return v > 0 ? v : 0
    }

    private var baseScContextWindowTokensText: String {
        baseScContextWindowTokens > 0 ? "\(baseScContextWindowTokens)" : ""
    }

    private var baseScAutoCompact: Bool {
        hub.settings?.sessionContext?.autoCompact ?? false
    }

    private var baseScAutoCompactThresholdPct: Int {
        let v = hub.settings?.sessionContext?.autoCompactThresholdPct ?? 0
        return (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(v)
            ? v
            : defaultAutoCompactThresholdPct
    }

    private var baseScAutoCompactHarnesses: [String] {
        if let list = hub.settings?.sessionContext?.autoCompactHarnesses {
            return normalizeAutoCompactHarnesses(list)
        }
        return defaultAutoCompactHarnesses
    }

    private var autoCompactHarnessCandidates: [(id: String, label: String)] {
        let hasCompactFlag = harnesses.contains { $0.supportsCompact != nil }
        var labelsById: [String: String] = [:]
        var seen: Set<String> = []
        var out: [(id: String, label: String)] = []
        for h in harnesses {
            let norm = h.id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !norm.isEmpty else { continue }
            labelsById[norm] = h.title
            if hasCompactFlag && h.supportsCompact != true { continue }
            guard seen.insert(norm).inserted else { continue }
            out.append((id: norm, label: h.title))
        }
        for raw in baseScAutoCompactHarnesses + scAutoCompactHarnesses {
            let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !norm.isEmpty, seen.insert(norm).inserted else { continue }
            out.append((id: norm, label: labelsById[norm] ?? norm))
        }
        return out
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
            || scAutoCompact != baseScAutoCompact
            || scAutoCompactThresholdPct.trimmingCharacters(in: .whitespacesAndNewlines) != "\(baseScAutoCompactThresholdPct)"
            || Set(scAutoCompactHarnesses) != Set(baseScAutoCompactHarnesses)
    }

    private var subTabSelection: Binding<ContextSubTab> {
        Binding(
            get: { router.contextSubTab },
            set: { router.contextSubTab = $0 }
        )
    }

    var body: some View {
        Group {
            Section {
                HubSegmentedPicker(
                    selection: subTabSelection,
                    options: [
                        (.policy, hub.t("ctxSubPolicy")),
                        (.diagnostics, hub.t("ctxSubDiagnostics")),
                    ]
                )
            }

            if router.contextSubTab == .policy {
                autoCompactSection
                sessionContextSection
            } else {
                harnessEvalSection
                contextStatsSection
                cacheWindowsSection
            }
        }
            .task(id: "\(hub.isConnected)|\(router.contextSubTab.rawValue)") {
                guard hub.isConnected else { return }
                _ = try? await hub.loadSettings()
                sync()
                if router.contextSubTab == .diagnostics {
                    _ = try? await hub.loadContextStats(days: evalDays)
                    _ = try? await hub.loadCacheWindows()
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
                registerHandlers()
            }
            .onDisappear {
                router.clearSettingsHandlers(for: .context)
            }
            .onChange(of: dirty) { _, v in
                if v {
                    registerHandlers()
                } else {
                    router.updateSettingsDirty(for: .context, dirty: false)
                }
            }
            .onChange(of: hub.settings?.sessionContext) { _, _ in sync() }
            .onChange(of: hub.settings?.defaultHarness) { _, _ in sync() }
            .onChange(of: hub.settings?.harnesses) { _, _ in sync() }
            .sensoryFeedback(.selection, trigger: harnessFeedbackSeq)
            .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var autoCompactSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 5) {
                HubInlineField(label: hub.t("ctxWindowLabel")) {
                    TextField(
                        hub.t("ctxWindowLabel"),
                        text: scBinding($scContextWindowTokens),
                        prompt: Text(hub.t("ctxWindowPh"))
                    )
                    .monoInput()
                    .numberPadKeyboard()
                }
                Text(hub.t("ctxWindowHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }

            VStack(alignment: .leading, spacing: 5) {
                Toggle(hub.t("ctxAutoCompactLabel"), isOn: scBinding($scAutoCompact))
                    .tint(p.sageInk)
                Text(hub.t("ctxAutoCompactHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if scAutoCompact {
                VStack(alignment: .leading, spacing: 5) {
                    HubInlineField(label: hub.t("ctxAutoCompactThresholdLabel")) {
                        TextField(
                            hub.t("ctxAutoCompactThresholdLabel"),
                            text: scBinding($scAutoCompactThresholdPct),
                            prompt: Text(hub.t("ctxAutoCompactThresholdPh"))
                        )
                        .monoInput()
                        .numberPadKeyboard()
                    }
                    Text(hub.t("ctxAutoCompactThresholdHint", [
                        "tokens": formatCompactTokens(previewAutoCompactTriggerTokens),
                    ]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
                }

                VStack(alignment: .leading, spacing: 6) {
                    Text(hub.t("ctxAutoCompactHarnesses"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)

                    FlowLayout(spacing: 8) {
                        ForEach(autoCompactHarnessCandidates, id: \.id) { item in
                            let selected = scAutoCompactHarnesses.contains(item.id)
                            if selected {
                                Button {
                                    harnessFeedbackSeq += 1
                                    toggleAutoCompactHarness(item.id)
                                } label: {
                                    HStack(spacing: 4) {
                                        Image(systemName: "checkmark")
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .accessibilityHidden(true)
                                        Text(item.label)
                                            .font(AppFont.font(.secondary, weight: .medium))
                                    }
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground()
                                .controlSize(platformControlSize)
                                .accessibilityAddTraits(.isSelected)
                            } else {
                                Button {
                                    harnessFeedbackSeq += 1
                                    toggleAutoCompactHarness(item.id)
                                } label: {
                                    Text(item.label)
                                        .font(AppFont.font(.secondary))
                                        .foregroundStyle(p.text2)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                        }
                    }

                    Text(hub.t("ctxAutoCompactHarnessesHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        } header: {
            Text(hub.t("ctxWindowSectionTitle"))
        } footer: {
            Text(hub.t("ctxWindowSectionDesc"))
        }
    }

    private func normalizeAutoCompactHarnesses(_ list: [String]) -> [String] {
        var seen: Set<String> = []
        var out: [String] = []
        for raw in list {
            let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !norm.isEmpty, seen.insert(norm).inserted else { continue }
            out.append(norm)
        }
        return out
    }

    private func toggleAutoCompactHarness(_ id: String) {
        let norm = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !norm.isEmpty else { return }
        if let idx = scAutoCompactHarnesses.firstIndex(of: norm) {
            scAutoCompactHarnesses.remove(at: idx)
        } else {
            scAutoCompactHarnesses.append(norm)
        }
        scTouched = true
        saved = ""
    }

    private var sessionContextSection: some View {
        Section {
            Toggle(hub.t("sessionContextAutoRotate"), isOn: scBinding($scAutoRotate))
                .tint(p.sageInk)
            Toggle(hub.t("sessionContextShowStats"), isOn: scBinding($scShowContextStats))
                .tint(p.sageInk)

            HubInlineField(label: hub.t("sessionContextRecentMessages")) {
                TextField(
                    hub.t("sessionContextRecentMessages"),
                    text: scBinding($scRecentMessages),
                    prompt: Text(hub.t("sessionContextRecentMessagesPh"))
                )
                .monoInput()
                .numberPadKeyboard()
            }

            HubInlineField(label: hub.t("sessionContextMinRotateTokens")) {
                TextField(
                    hub.t("sessionContextMinRotateTokens"),
                    text: scBinding($scMinRotateTokens),
                    prompt: Text(hub.t("sessionContextMinRotateTokensPh"))
                )
                .monoInput()
                .numberPadKeyboard()
            }

            HubInlineField(label: hub.t("sessionSeedMaxChars")) {
                TextField(
                    hub.t("sessionSeedMaxChars"),
                    text: scBinding($scSeedMaxChars),
                    prompt: Text("28000")
                )
                .monoInput()
                .numberPadKeyboard()
            }

            HubInlineField(label: hub.t("sessionContextFallbackTtl")) {
                TextField(
                    hub.t("sessionContextFallbackTtl"),
                    text: scBinding($scFallbackTtlSec),
                    prompt: Text(hub.t("sessionContextFallbackTtlPh"))
                )
                .monoInput()
                .numberPadKeyboard()
            }
        } header: {
            Text(hub.t("sessionContextTitle"))
        } footer: {
            Text(hub.t("sessionContextDesc"))
        }
    }

    private func scBinding<T: Equatable>(_ binding: Binding<T>) -> Binding<T> {
        Binding(
            get: { binding.wrappedValue },
            set: {
                guard $0 != binding.wrappedValue else { return }
                binding.wrappedValue = $0
                scTouched = true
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
            scAutoCompact = baseScAutoCompact
            scAutoCompactThresholdPct = "\(baseScAutoCompactThresholdPct)"
            scAutoCompactHarnesses = baseScAutoCompactHarnesses
        }
        if probeHarness.isEmpty {
            probeHarness = baseDefaultHarness.isEmpty ? (installedHarnesses.first?.id ?? "") : baseDefaultHarness
        }
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .context,
            dirty: dirty,
            save: { await saveAll() },
            discard: {
                scTouched = false
                sync()
            }
        )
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
        guard let rm = rmStr.isEmpty ? baseScRecentMessages : Int(rmStr), rm >= 0,
              let mt = mtStr.isEmpty ? baseScMinRotateTokens : Int(mtStr), mt >= 0,
              let sm = smStr.isEmpty ? baseScSeedMaxChars : Int(smStr), sm >= 0,
              let ttl = ttlStr.isEmpty ? baseScFallbackTtlSec : Int(ttlStr), ttl >= 0 else {
            self.error = hub.t("sessionContextInvalidNumber")
            return false
        }
        let cw: Int
        if cwStr.isEmpty {
            cw = 0
        } else if let parsed = Int(cwStr), (minContextWindowTokens...maxContextWindowTokens).contains(parsed) {
            cw = parsed
        } else {
            self.error = hub.t("ctxWindowInvalid")
            return false
        }
        let pct: Int
        if scAutoCompact {
            guard let parsed = pctStr.isEmpty ? baseScAutoCompactThresholdPct : Int(pctStr),
                  (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(parsed) else {
                self.error = hub.t("ctxAutoCompactThresholdInvalid")
                return false
            }
            pct = parsed
        } else if let parsed = Int(pctStr), (minAutoCompactThresholdPct...maxAutoCompactThresholdPct).contains(parsed) {
            pct = parsed
        } else {
            pct = baseScAutoCompactThresholdPct
        }
        let payload: [String: Any] = [
            "autoRotate": scAutoRotate,
            "showContextStats": scShowContextStats,
            "recentMessages": min(100, rm),
            "minRotateTokens": mt,
            "seedMaxChars": sm,
            "fallbackTtlSec": ttl,
            "contextWindowTokens": cw,
            "autoCompact": scAutoCompact,
            "autoCompactThresholdPct": pct,
            "autoCompactHarnesses": normalizeAutoCompactHarnesses(scAutoCompactHarnesses),
        ]
        do {
            try await hub.saveSessionContext(payload)
            scTouched = false
            sync()
            router.updateSettingsDirty(for: .context, dirty: false)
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
