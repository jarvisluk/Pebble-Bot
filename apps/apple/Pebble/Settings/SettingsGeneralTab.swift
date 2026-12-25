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
    @Environment(\.palette) private var p
    @State private var uiModeCustomExpanded = false
    @State private var showSyncAllConfirm = false
    @State private var chatDetailSliderValue: Double = 1
    @State private var chatDetailDragging = false
    @State private var chatDetailPendingTarget: String?
    @State private var chatDetailLastSnappedIdx: Int = -1
    @State private var chatDetailHapticSeq: Int = 0
    @State private var pushCats = PushCategoriesDTO()
    @State private var pushCatsLoaded = false
    @State private var pushCatsSaving = false
    @State private var vpMode = "followBg"
    @State private var vpProvider = "harness"
    @State private var vpHarness = ""
    @State private var vpModel = ""
    @State private var vpBaseUrl = ""
    @State private var vpApiKey = ""
    @State private var vpClearApiKey = false
    @State private var vpTouched = false
    @State private var vpSaving = false
    @State private var vpTesting = false
    @State private var vpTestOk: Bool? = nil
    @State private var vpTestMessage = ""
    @State private var vpError = ""

    private static let chatDetailLevels: [(key: String, titleKey: String, descKey: String)] = [
        ("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
        ("compact", "chatDetailCompact", "chatDetailCompactDesc"),
        ("standard", "chatDetailStandard", "chatDetailStandardDesc"),
        ("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
    ]

    private static func clampedChatDetailIndex(_ raw: Double) -> Int {
        min(max(Int(raw.rounded()), 0), chatDetailLevels.count - 1)
    }

    private static let chatDetailFlagItems: [(key: String, titleKey: String, descKey: String)] = [
        ("tools", "chatDetailFlagTools", "chatDetailFlagToolsDesc"),
        ("thinking", "chatDetailFlagThinking", "chatDetailFlagThinkingDesc"),
        ("subagents", "chatDetailFlagSubagents", "chatDetailFlagSubagentsDesc"),
        ("usageMetrics", "chatDetailFlagUsageMetrics", "chatDetailFlagUsageMetricsDesc"),
        ("contextCache", "chatDetailFlagContextCache", "chatDetailFlagContextCacheDesc"),
        ("devChips", "chatDetailFlagDevChips", "chatDetailFlagDevChipsDesc"),
    ]

    private var localNodeIdForUIMode: String {
        (hub.settings?.node?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        appearanceSection
        voiceInputSection
        notificationsSection
        if hub.isConnected {
            conversationSection
            uiModeSection
        }
        Color.clear
            .frame(height: 0)
            .listRowBackground(Color.clear)
            .hubChromelessFormRow()
            .alert(hub.t("uiModeSyncAllConfirmTitle"), isPresented: $showSyncAllConfirm) {
                Button(hub.t("cancel"), role: .cancel) {}
                Button(hub.t("uiModeSyncAllConfirmBtn"), role: .destructive) {
                    Task { await syncUIModeToAllNodes() }
                }
            } message: {
                let ovIds = Array((hub.settings?.uiMode?.nodeOverrides ?? [:]).keys).sorted()
                let names = ovIds.map { id in
                    let raw = hub.nodes.first(where: { $0.id == id })?.name ?? ""
                    return raw.isEmpty ? id : raw
                }.joined(separator: ", ")
                Text(hub.t("uiModeSyncAllConfirmMsg", ["count": ovIds.count, "nodes": names]))
            }
    }

    private var appearanceSection: some View {
        @Bindable var h = hub
        return Section(hub.t("appearance")) {
            HubSegmentedPicker(
                selection: $h.themePref,
                options: [
                    ("system", hub.t("followSystem")),
                    ("light", hub.t("themeLight")),
                    ("dark", hub.t("themeDark")),
                ]
            )
            HubMenuPicker(
                title: hub.t("language"),
                selection: $h.langPref,
                options: [
                    ("system", hub.t("followSystem")),
                    ("zh-CN", "简体中文"), // i18n:allow-cjk
                    ("en", "English"),
                ]
            )
            PlatformMacMenuBarRow()
        }
    }

    private var voiceInputSection: some View {
        @Bindable var vs = VoiceSettings.shared
        let modelManager = VoiceModelManager.shared
        let caps = VoiceDeviceCapabilities.current()
        return Section {
            HubSegmentedPicker(
                selection: Binding(
                    get: { vs.engineMode.rawValue },
                    set: { vs.engineMode = VoiceEngineMode(rawValue: $0) ?? .system }
                ),
                options: [
                    (VoiceEngineMode.system.rawValue, hub.t("voiceEngineSystem")),
                    (VoiceEngineMode.local.rawValue, hub.t("voiceEngineLocal")),
                ]
            )
            Text(vs.engineMode == .system ? hub.t("voiceEngineSystemDesc") : hub.t("voiceEngineLocalDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)

            HubMenuPicker(
                title: hub.t("voiceLanguageLabel"),
                selection: Binding(
                    get: { vs.language.rawValue },
                    set: { vs.language = VoiceLanguageOption(rawValue: $0) ?? .auto }
                ),
                options: [
                    (VoiceLanguageOption.auto.rawValue, hub.t("voiceLangAuto")),
                    (VoiceLanguageOption.zh.rawValue, hub.t("voiceLangZh")),
                    (VoiceLanguageOption.en.rawValue, hub.t("voiceLangEn")),
                ]
            )

            Toggle(hub.t("voiceAutoFallback"), isOn: $vs.autoFallbackToSystem)
                .tint(p.sageInk)
            Toggle(hub.t("voiceUnfocusedLongPressToggle"), isOn: $vs.unfocusedLongPressEnabled)
                .tint(p.sageInk)
            Toggle(hub.t("voiceAutoSendAfterDictate"), isOn: $vs.autoSendAfterDictate)
                .tint(p.sageInk)

            voicePolishControls(polishEnabled: $vs.polishEnabled)

            voiceDictionaryControls(customVocabularyRaw: $vs.customVocabularyRaw, termCount: vs.customVocabularyTerms.count)

            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("voiceLocalModelsTitle"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                ForEach(VoiceModelCatalog.all) { spec in
                    let eligibility = VoiceModelCatalog.eligibility(for: spec, capabilities: caps)
                    let state = modelManager.state(for: spec.id)
                    let isSelected = (vs.selectedLocalModelId == spec.id)
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(alignment: .top, spacing: 8) {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(hub.t(spec.titleKey))
                                        .font(AppFont.font(.body, weight: .medium))
                                        .foregroundStyle(p.text)
                                    if eligibility.isRecommended {
                                        Tag(text: hub.t("voiceModelRecommended"), bg: p.sage, fg: p.sageInk)
                                    }
                                    if isSelected && state.isInstalled {
                                        Tag(text: hub.t("voiceModelActive"), bg: p.lilac, fg: p.lilacInk)
                                    } else if state.isInstalled {
                                        Tag(text: hub.t("voiceModelInstalled"), bg: p.s1, fg: p.text2)
                                    }
                                }
                                Text(hub.t(spec.descriptionKey))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                            Spacer(minLength: 8)
                            voiceModelActionControl(spec: spec, eligibility: eligibility, state: state, isSelected: isSelected, caps: caps)
                        }
                        switch eligibility {
                        case .unsupportedOSOrHardware:
                            Text(hub.t("voiceModelUnsupported"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        case .lowDisk(let gb):
                            Text(hub.t("voiceModelLowDisk", ["gb": gb]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.danger)
                        case .supported:
                            EmptyView()
                        }
                        if case .downloading(let progress) = state {
                            ProgressView(value: progress, total: 1.0)
                                .tint(p.accent)
                            Text(hub.t("voiceModelDownloading", ["pct": Int((progress * 100).rounded())]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                        } else if case .failed(let msg) = state {
                            Text(msg)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.danger)
                        }
                    }
                    .padding(.vertical, 4)
                }
            }
        } header: {
            Text(hub.t("voiceSectionTitle"))
        } footer: {
            Text(hub.t("voiceSectionDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    @ViewBuilder
    private func voiceDictionaryControls(customVocabularyRaw: Binding<String>, termCount: Int) -> some View {
        let isEmpty = customVocabularyRaw.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(hub.t("voiceDictionaryTitle"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                Tag(
                    text: hub.t("voiceDictionaryCount", ["n": "\(termCount)"]),
                    bg: termCount > 0 ? p.sage : p.s1,
                    fg: termCount > 0 ? p.sageInk : p.text2
                )
                Spacer(minLength: 4)
                if !customVocabularyRaw.wrappedValue.isEmpty {
                    Button(hub.t("voiceDictionaryClearBtn")) {
                        customVocabularyRaw.wrappedValue = ""
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityIdentifier("voice.settings.customVocabClearButton")
                }
            }

            let parsedTerms = VoiceSettings.parseVocabularyTerms(customVocabularyRaw.wrappedValue)
            if !parsedTerms.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(parsedTerms, id: \.self) { term in
                            HStack(spacing: 4) {
                                Text(term)
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                Button {
                                    let remaining = parsedTerms.filter { $0 != term }
                                    customVocabularyRaw.wrappedValue = remaining.joined(separator: ", ")
                                } label: {
                                    Image(systemName: "xmark.circle.fill")
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel(hub.t("removeBtn"))
                                .help(hub.t("removeBtn"))
                                .accessibilityIdentifier("voice.settings.customVocabRemove.\(term)")
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 4)
                            .background(p.s1, in: Capsule())
                        }
                    }
                }
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("voice.settings.customVocabList")
            }

            ZStack(alignment: .topLeading) {
                TextEditor(text: customVocabularyRaw)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 76, maxHeight: 120)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 6)
                    .accessibilityIdentifier("voice.settings.customVocabInput")
                if isEmpty {
                    Text(hub.t("voiceDictionaryPh"))
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.mute.opacity(0.75))
                        .padding(.horizontal, 13)
                        .padding(.vertical, 14)
                        .allowsHitTesting(false)
                }
            }
            .background(p.card, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .stroke(p.s2, lineWidth: 1)
            )

            Text(hub.t("voiceDictionaryDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.vertical, 4)
    }

    @ViewBuilder
    private func voicePolishControls(polishEnabled: Binding<Bool>) -> some View {
        let bgLabel = (hub.settings?.backgroundModel?.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let savedCfg = hub.settings?.voicePolishModel
        let hasSavedKey = (savedCfg?.hasApiKey == true) && !vpClearApiKey
        let hasAnyDedicatedValue: Bool = {
            if vpProvider == "openai" {
                return !vpBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || !vpModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || !vpApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || hasSavedKey
            }
            return !vpHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !vpModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }()

        VStack(alignment: .leading, spacing: 8) {
            Toggle(hub.t("voicePolishToggle"), isOn: polishEnabled)
                .tint(p.sageInk)
                .accessibilityIdentifier("voice.settings.polishToggle")
            Text(hub.t("voicePolishDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .fixedSize(horizontal: false, vertical: true)

            if polishEnabled.wrappedValue && hub.isConnected {
                Text(hub.t("voicePolishModeLabel"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .padding(.top, 2)

                HubSegmentedPicker(
                    selection: Binding(
                        get: { vpMode },
                        set: { next in
                            guard next != vpMode else { return }
                            vpMode = next
                            vpTestOk = nil
                            vpTestMessage = ""
                            vpError = ""
                            if next == "followBg" {
                                vpTouched = false
                                vpProvider = "harness"
                                vpHarness = ""
                                vpModel = ""
                                vpBaseUrl = ""
                                vpApiKey = ""
                                vpClearApiKey = false
                                Task { await clearVoicePolishModelOnHub() }
                            } else {
                                vpTouched = true
                            }
                        }
                    ),
                    options: [
                        ("followBg", hub.t("voicePolishModeFollowBg")),
                        ("dedicated", hub.t("voicePolishModeDedicated")),
                    ]
                )
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("voice.settings.polishModePicker")

                if vpMode == "followBg" {
                    Text(
                        bgLabel.isEmpty
                            ? hub.t("voicePolishFollowUnconfigured")
                            : hub.t("voicePolishFollowSummary", ["label": bgLabel])
                    )
                    .font(AppFont.font(.caption))
                    .foregroundStyle(bgLabel.isEmpty ? p.mute : p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(hub.t("voicePolishDedicatedDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)

                    HubSegmentedPicker(
                        selection: Binding(
                            get: { vpProvider },
                            set: { next in
                                guard next != vpProvider else { return }
                                vpProvider = next
                                vpTouched = true
                                vpTestOk = nil
                                vpTestMessage = ""
                                vpError = ""
                            }
                        ),
                        options: [
                            ("harness", hub.t("bgModelProviderHarness")),
                            ("openai", hub.t("bgModelProviderOpenAI")),
                        ]
                    )
                    .accessibilityElement(children: .contain)
                    .accessibilityIdentifier("voice.settings.polishProviderPicker")

                    if vpProvider == "harness" {
                        HubFormField(label: hub.t("bgModelModel")) {
                            HarnessModelFieldRow(
                                title: hub.t("bgModelModel"),
                                harness: $vpHarness,
                                model: $vpModel,
                                placeholder: hub.t("bgModelModelPh"),
                                allowFollowParent: true,
                                followParentLabel: hub.t("bgModelHarnessAuto"),
                                onChanged: { nextH, nextM in
                                    vpTouched = false
                                    vpTestOk = nil
                                    vpTestMessage = ""
                                    vpError = ""
                                    if !nextH.isEmpty {
                                        Task { _ = try? await hub.loadModels(nextH) }
                                    }
                                    let payload = buildVoicePolishPayload(
                                        provider: "harness",
                                        harness: nextH,
                                        model: nextM,
                                        baseUrl: "",
                                        apiKey: "",
                                        clearApiKey: false
                                    )
                                    Task { await saveVoicePolishPayload(payload) }
                                },
                                onError: { vpError = $0 }
                            )
                        }
                    } else {
                        HubFormField(label: hub.t("bgModelBaseUrl")) {
                            TextField(
                                hub.t("bgModelBaseUrl"),
                                text: Binding(
                                    get: { vpBaseUrl },
                                    set: {
                                        guard $0 != vpBaseUrl else { return }
                                        vpBaseUrl = $0
                                        vpTouched = true
                                        vpTestOk = nil
                                        vpTestMessage = ""
                                        vpError = ""
                                    }
                                ),
                                prompt: Text(hub.t("bgModelBaseUrlPh"))
                            )
                            .monoInput()
                            .urlKeyboard()
                        }
                        HubFormField(label: hub.t("bgModelModel")) {
                            TextField(
                                hub.t("bgModelModel"),
                                text: Binding(
                                    get: { vpModel },
                                    set: {
                                        guard $0 != vpModel else { return }
                                        vpModel = $0
                                        vpTouched = true
                                        vpTestOk = nil
                                        vpTestMessage = ""
                                        vpError = ""
                                    }
                                ),
                                prompt: Text(hub.t("bgModelOpenAIModelPh"))
                            )
                            .monoInput()
                        }
                        HubFormField(label: hub.t("bgModelApiKey")) {
                            HStack(spacing: 8) {
                                SecureField(
                                    hub.t("bgModelApiKey"),
                                    text: Binding(
                                        get: { vpApiKey },
                                        set: {
                                            guard $0 != vpApiKey else { return }
                                            vpApiKey = $0
                                            vpClearApiKey = false
                                            vpTouched = true
                                            vpTestOk = nil
                                            vpTestMessage = ""
                                            vpError = ""
                                        }
                                    ),
                                    prompt: Text(hub.t(hasSavedKey ? "bgModelApiKeySetPh" : "bgModelApiKeyPh"))
                                )
                                .monoInput()
                                if hasSavedKey {
                                    Button(hub.t("bgModelApiKeyClear")) {
                                        vpApiKey = ""
                                        vpClearApiKey = true
                                        vpTouched = true
                                        vpTestOk = nil
                                        vpTestMessage = ""
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(platformControlSize)
                                }
                            }
                        }
                    }

                    HStack(spacing: 10) {
                        if vpProvider == "openai" {
                            Button {
                                let payload = buildVoicePolishPayload(
                                    provider: "openai",
                                    harness: "",
                                    model: vpModel,
                                    baseUrl: vpBaseUrl,
                                    apiKey: vpApiKey,
                                    clearApiKey: vpClearApiKey
                                )
                                Task { await saveVoicePolishPayload(payload) }
                            } label: {
                                HubLoadingLabel(loading: vpSaving) { Text(hub.t("save")) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: !vpOpenAIDirty || vpSaving)
                            .controlSize(platformControlSize)
                            .disabled(!vpOpenAIDirty || vpSaving)
                        }

                        Button {
                            runVoicePolishTest()
                        } label: {
                            if vpTesting {
                                HStack(spacing: 6) {
                                    ProgressView().controlSize(platformInlineProgressControlSize)
                                    Text(hub.t("voicePolishTesting"))
                                }
                            } else {
                                Text(hub.t("voicePolishTestBtn"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(vpTesting || !hasAnyDedicatedValue)

                        Button(hub.t("voicePolishClearBtn")) {
                            vpMode = "followBg"
                            vpProvider = "harness"
                            vpHarness = ""
                            vpModel = ""
                            vpBaseUrl = ""
                            vpApiKey = ""
                            vpClearApiKey = false
                            vpTouched = false
                            vpTestOk = nil
                            vpTestMessage = ""
                            vpError = ""
                            Task { await clearVoicePolishModelOnHub() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(vpTesting || vpSaving)

                        Spacer(minLength: 0)
                    }

                    if !vpError.isEmpty {
                        Text(vpError)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if !vpTestMessage.isEmpty {
                        Text(vpTestMessage)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(vpTestOk == true ? p.sageInk : p.danger)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
        .padding(.vertical, 4)
        .onAppear { syncVoicePolishModel() }
        .onChange(of: hub.settings?.voicePolishModel) { _, _ in syncVoicePolishModel() }
    }

    private var vpOpenAIDirty: Bool {
        guard hub.settings != nil, vpTouched, vpProvider == "openai" else { return false }
        let saved = hub.settings?.voicePolishModel
        let baseProv = (saved?.provider ?? "").lowercased() == "openai" ? "openai" : "harness"
        let baseModel = (saved?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseUrl = (saved?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return vpProvider != baseProv
            || vpModel.trimmingCharacters(in: .whitespacesAndNewlines) != baseModel
            || vpBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != baseUrl
            || !vpApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || vpClearApiKey
    }

    private func buildVoicePolishPayload(
        provider: String,
        harness: String,
        model: String,
        baseUrl: String,
        apiKey: String,
        clearApiKey: Bool
    ) -> [String: Any] {
        var body: [String: Any] = [
            "provider": provider,
            "harness": provider == "harness" ? harness.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            "model": model.trimmingCharacters(in: .whitespacesAndNewlines),
            "baseUrl": provider == "openai" ? baseUrl.trimmingCharacters(in: .whitespacesAndNewlines) : "",
        ]
        if provider == "openai" {
            if clearApiKey {
                body["clearApiKey"] = true
            } else {
                let k = apiKey.trimmingCharacters(in: .whitespacesAndNewlines)
                if !k.isEmpty { body["apiKey"] = k }
            }
        } else if clearApiKey {
            body["clearApiKey"] = true
        }
        return body
    }

    private func syncVoicePolishModel() {
        guard hub.settings != nil, !vpTouched else { return }
        guard let cfg = hub.settings?.voicePolishModel else {
            vpMode = "followBg"
            vpProvider = "harness"
            vpHarness = ""
            vpModel = ""
            vpBaseUrl = ""
            vpApiKey = ""
            vpClearApiKey = false
            return
        }
        let isDedicated = (cfg.inheritsBackground == false) || (cfg.configured == true && cfg.inheritsBackground != true)
        vpMode = isDedicated ? "dedicated" : "followBg"
        vpProvider = (cfg.provider ?? "").lowercased() == "openai" ? "openai" : "harness"
        vpHarness = (cfg.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        vpModel = (cfg.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        vpBaseUrl = (cfg.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        vpApiKey = ""
        vpClearApiKey = false
    }

    private func saveVoicePolishPayload(_ payload: [String: Any]) async {
        hubDismissKeyboard()
        vpSaving = true
        vpError = ""
        defer { vpSaving = false }
        do {
            _ = try await hub.updateVoicePolishModel(payload)
            vpTouched = false
            vpApiKey = ""
            vpClearApiKey = false
            syncVoicePolishModel()
        } catch {
            vpError = errText(error, hub.t("saveFailed"))
        }
    }

    private func clearVoicePolishModelOnHub() async {
        let cleared = buildVoicePolishPayload(
            provider: "harness",
            harness: "",
            model: "",
            baseUrl: "",
            apiKey: "",
            clearApiKey: true
        )
        await saveVoicePolishPayload(cleared)
    }

    private func runVoicePolishTest() {
        hubDismissKeyboard()
        vpTesting = true
        vpTestOk = nil
        vpTestMessage = ""
        vpError = ""
        let payload = buildVoicePolishPayload(
            provider: vpProvider,
            harness: vpHarness,
            model: vpModel,
            baseUrl: vpBaseUrl,
            apiKey: vpApiKey,
            clearApiKey: vpClearApiKey
        )
        Task {
            do {
                let res = try await hub.testVoicePolishModel(payload)
                if res.ok {
                    vpTestOk = true
                    vpTestMessage = hub.t("voicePolishTestOk", ["ms": "\(res.latencyMs ?? 0)"])
                } else {
                    vpTestOk = false
                    vpTestMessage = hub.t("voicePolishTestFailed", ["err": res.error ?? "unknown error"])
                }
            } catch {
                vpTestOk = false
                vpTestMessage = hub.t("voicePolishTestFailed", ["err": errText(error, hub.t("saveFailed"))])
            }
            vpTesting = false
        }
    }

    @ViewBuilder
    private func voiceModelActionControl(
        spec: VoiceModelSpec,
        eligibility: VoiceModelEligibility,
        state: VoiceModelInstallState,
        isSelected: Bool,
        caps: VoiceDeviceCapabilities
    ) -> some View {
        let modelManager = VoiceModelManager.shared
        switch state {
        case .downloading:
            Button(hub.t("voiceModelCancel")) {
                modelManager.cancelDownload(modelId: spec.id)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        case .installed:
            HStack(spacing: 6) {
                if !isSelected {
                    Button(hub.t("voiceModelUse")) {
                        VoiceSettings.shared.selectedLocalModelId = spec.id
                        VoiceSettings.shared.engineMode = .local
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: false)
                    .controlSize(platformControlSize)
                }
                Button(hub.t("voiceModelDelete"), role: .destructive) {
                    modelManager.deleteModel(modelId: spec.id)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        case .notInstalled, .failed:
            Button(hub.t("voiceModelDownload")) {
                modelManager.startDownload(modelId: spec.id, capabilities: caps)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(!eligibility.isUsable)
        }
    }

    private var notificationsSection: some View {
        let pm = PushManager.shared
        let granted = pm.isAuthorized
        return Section(hub.t(platformNotificationSectionTitleKey)) {
            Toggle(
                hub.t("pushSystemPerm"),
                isOn: Binding(
                    get: { granted },
                    set: { next in
                        if next {
                            if pm.authStatus == .denied {
                                if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) }
                            } else {
                                Task { await pm.requestPermissionAndRegister() }
                            }
                        } else {
                            if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) }
                        }
                    }
                )
            )
            .tint(p.sageInk)
            .task { await pm.refreshAuthorizationStatus() }
            .task(id: hub.isConnected) { await loadPushCategoriesIfNeeded() }
            PlatformNotificationExtrasRows()
            if hub.isConnected && pushCatsLoaded {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("pushCategoriesTitle"))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text2)
                    Text(hub.t("pushCategoriesHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                pushCategoryToggle("pushCatBot", keyPath: \.bot)
                pushCategoryToggle("pushCatApprovals", keyPath: \.approvalsAndTakeover)
                pushCategoryToggle("pushCatProjectSync", keyPath: \.projectSync)
                pushCategoryToggle("pushCatQuota", keyPath: \.quota)
                pushCategoryToggle("pushCatSystem", keyPath: \.systemAndMesh)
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
        let currentPrimary = hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? hub.bots.first?.id ?? ""
        let botOptions: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }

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
        } header: {
            Text(hub.t("conversationSection"))
        } footer: {
            Text(hub.bots.isEmpty ? modeDesc : "\(modeDesc)\n\(hub.t("primaryBotDesc"))")
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    @ViewBuilder
    private var uiModeSection: some View {
        let resolved = hub.resolvedUIMode
        let isMultiNode = hub.nodes.count > 1
        let overrideCount = hub.settings?.uiMode?.nodeOverrides?.count ?? 0
        let localId = localNodeIdForUIMode
        let hasLocalOverride = !localId.isEmpty && (hub.settings?.uiMode?.nodeOverrides?[localId] != nil)
        let activeIdx = Self.chatDetailLevels.firstIndex(where: { $0.key == resolved.chatDetail }) ?? 1
        let pendingIdx = chatDetailPendingTarget.flatMap { target in
            Self.chatDetailLevels.firstIndex(where: { $0.key == target })
        }
        let displayIdx = chatDetailDragging
            ? Self.clampedChatDetailIndex(chatDetailSliderValue)
            : (pendingIdx ?? activeIdx)
        let displayLevel = Self.chatDetailLevels[displayIdx]

        Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("chatDetailSection")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("chatDetailSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                    Spacer(minLength: 8)
                    if resolved.chatCustom {
                        Tag(text: hub.t("chatDetailCustomTag"), bg: p.sage, fg: p.sageInk)
                    }
                }
                Slider(
                    value: $chatDetailSliderValue,
                    in: 0...Double(Self.chatDetailLevels.count - 1),
                    onEditingChanged: { editing in
                        if editing {
                            chatDetailDragging = true
                            chatDetailLastSnappedIdx = Self.clampedChatDetailIndex(chatDetailSliderValue)
                        } else {
                            chatDetailDragging = false
                            let idx = Self.clampedChatDetailIndex(chatDetailSliderValue)
                            let target = Self.chatDetailLevels[idx].key
                            withAnimation(.snappy(duration: 0.16)) {
                                chatDetailSliderValue = Double(idx)
                            }
                            if target != resolved.chatDetail || resolved.chatCustom {
                                Task { await setChatDetailLevel(target) }
                            }
                        }
                    }
                )
                .tint(p.accent)
                .onChange(of: chatDetailSliderValue) { _, newValue in
                    guard chatDetailDragging else { return }
                    let snapped = Self.clampedChatDetailIndex(newValue)
                    if snapped != chatDetailLastSnappedIdx {
                        chatDetailLastSnappedIdx = snapped
                        chatDetailHapticSeq &+= 1
                    }
                }
                .sensoryFeedback(.selection, trigger: chatDetailHapticSeq)
                .onAppear {
                    let seed = pendingIdx ?? activeIdx
                    chatDetailSliderValue = Double(seed)
                    chatDetailLastSnappedIdx = seed
                }
                .onChange(of: activeIdx) { _, nextIdx in
                    if !chatDetailDragging && chatDetailPendingTarget == nil {
                        chatDetailSliderValue = Double(nextIdx)
                        chatDetailLastSnappedIdx = nextIdx
                    }
                }
                HStack {
                    ForEach(Array(Self.chatDetailLevels.enumerated()), id: \.element.key) { idx, item in
                        Button {
                            withAnimation(.snappy(duration: 0.16)) {
                                chatDetailSliderValue = Double(idx)
                            }
                            if idx != chatDetailLastSnappedIdx {
                                chatDetailLastSnappedIdx = idx
                                chatDetailHapticSeq &+= 1
                            }
                            Task { await setChatDetailLevel(item.key) }
                        } label: {
                            Text(hub.t(item.titleKey))
                                .font(AppFont.font(.caption, weight: idx == displayIdx ? .semibold : .regular))
                                .foregroundStyle(idx == displayIdx ? p.text : p.mute)
                        }
                        .buttonStyle(.borderless)
                        if idx < Self.chatDetailLevels.count - 1 {
                            Spacer(minLength: 4)
                        }
                    }
                }
                Text("\(hub.t(displayLevel.titleKey)): \(hub.t(displayLevel.descKey))")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2, reservesSpace: true)
            }
            .padding(.vertical, 2)

            Button {
                withAnimation(.easeInOut(duration: 0.16)) {
                    uiModeCustomExpanded.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("chatDetailAdvancedToggle"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    Spacer(minLength: 8)
                    Text(hub.t(uiModeCustomExpanded ? "uiModeHideCustom" : "uiModeShowCustom"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.accent)
                    Image(systemName: uiModeCustomExpanded ? "chevron.up" : "chevron.down")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(p.accent)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)

            if uiModeCustomExpanded {
                ForEach(Self.chatDetailFlagItems, id: \.key) { item in
                    Toggle(
                        isOn: Binding(
                            get: { resolved.chatFlag(item.key) },
                            set: { next in Task { await setChatDetailFlag(item.key, enabled: next) } }
                        )
                    ) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t(item.titleKey)).font(AppFont.font(.body)).foregroundStyle(p.text)
                            Text(hub.t(item.descKey)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }
                    .tint(p.sageInk)
                }
            }
        } header: {
            Text(hub.t("chatDetailSection"))
        }

        Section {
            Toggle(
                isOn: Binding(
                    get: { resolved.showDeveloperSettings },
                    set: { next in Task { await setUIModePreset(next ? "developer" : "focus") } }
                )
            ) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("settingsShowDevLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                    Text(hub.t("settingsShowDevDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
            }
            .tint(p.sageInk)

            if isMultiNode && !localId.isEmpty {
                Toggle(
                    isOn: Binding(
                        get: { hasLocalOverride },
                        set: { next in Task { await toggleLocalUIModeOverride(next) } }
                    )
                ) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeLocalOverrideLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("uiModeLocalOverrideDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
                .tint(p.sageInk)
                LabeledContent {
                    Button(hub.t("uiModeSyncAllBtn")) {
                        if overrideCount > 0 {
                            showSyncAllConfirm = true
                        } else {
                            Task { await syncUIModeToAllNodes() }
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeSyncAllLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(
                            overrideCount > 0
                                ? hub.t("uiModeSyncAllOverridesCount", ["count": overrideCount])
                                : hub.t("uiModeSyncAllDesc")
                        )
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    }
                }
            }
        } header: {
            Text(hub.t("settingsExposureSection"))
        } footer: {
            if resolved.legacyAutoDetected {
                Text(hub.t("uiModeLegacyHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            }
        }
    }

    private func setChatDetailLevel(_ level: String) async {
        chatDetailPendingTarget = level
        if let idx = Self.chatDetailLevels.firstIndex(where: { $0.key == level }) {
            chatDetailSliderValue = Double(idx)
            chatDetailLastSnappedIdx = idx
        }
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: resolved.mode, chatDetail: level, chatFlags: [:], categories: resolved.categories)
            ov.chatDetail = level
            ov.chatFlags = [:]
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = cfg.mode ?? resolved.mode
            cfg.chatDetail = level
            cfg.chatFlags = [:]
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
        if chatDetailPendingTarget == level {
            chatDetailPendingTarget = nil
            if !chatDetailDragging {
                let syncedIdx = Self.chatDetailLevels.firstIndex(where: { $0.key == hub.resolvedUIMode.chatDetail }) ?? 1
                chatDetailSliderValue = Double(syncedIdx)
                chatDetailLastSnappedIdx = syncedIdx
            }
        }
    }

    private func setChatDetailFlag(_ key: String, enabled: Bool) async {
        let resolved = hub.resolvedUIMode
        var nextFlags = resolved.chatFlags
        nextFlags[key] = enabled
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: resolved.mode, chatDetail: resolved.chatDetail, chatFlags: nextFlags, categories: resolved.categories)
            ov.chatDetail = resolved.chatDetail
            ov.chatFlags = nextFlags
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = cfg.mode ?? resolved.mode
            cfg.chatDetail = resolved.chatDetail
            cfg.chatFlags = nextFlags
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
    }

    private func setUIModePreset(_ nextMode: String) async {
        let mode = nextMode == "developer" ? "developer" : "focus"
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: mode, chatDetail: resolved.chatDetail, chatFlags: resolved.chatCustom ? resolved.chatFlags : [:], categories: [:])
            ov.mode = mode
            ov.categories = [:]
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = mode
            cfg.chatDetail = cfg.chatDetail ?? resolved.chatDetail
            cfg.categories = [:]
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
        hub.showToast(mode == "developer" ? hub.t("uiModeSwitchedDevToast") : hub.t("uiModeSwitchedFocusToast"))
    }

    private func toggleLocalUIModeOverride(_ enabled: Bool) async {
        let localId = localNodeIdForUIMode
        guard !localId.isEmpty else { return }
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        var ovs = cfg.nodeOverrides ?? [:]
        if enabled {
            ovs[localId] = UIModeNodeOverride(
                mode: resolved.mode,
                chatDetail: resolved.chatDetail,
                chatFlags: resolved.chatCustom ? resolved.chatFlags : [:],
                categories: resolved.categories
            )
        } else {
            ovs.removeValue(forKey: localId)
        }
        cfg.nodeOverrides = ovs.isEmpty ? nil : ovs
        await hub.saveUIMode(cfg)
    }

    private func syncUIModeToAllNodes() async {
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        cfg.mode = resolved.mode
        cfg.chatDetail = resolved.chatDetail
        cfg.chatFlags = resolved.chatCustom ? resolved.chatFlags : [:]
        cfg.categories = resolved.categories
        cfg.nodeOverrides = nil
        cfg.explicitlyChosen = true
        cfg.legacyAutoDetected = false
        await hub.saveUIMode(cfg)
        hub.showToast(hub.t("uiModeSyncAllDoneToast"))
    }
}
