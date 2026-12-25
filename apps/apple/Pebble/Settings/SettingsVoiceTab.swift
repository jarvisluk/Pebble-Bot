import SwiftUI

struct SettingsVoiceTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    @State private var asrBaseUrl = ""
    @State private var asrModel = ""
    @State private var asrApiKey = ""
    @State private var asrClearApiKey = false
    @State private var asrTouched = false
    @State private var asrSaving = false
    @State private var asrTesting = false
    @State private var asrTestOk: Bool? = nil
    @State private var asrTestMessage = ""
    @State private var asrError = ""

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
    @State private var saveFeedbackSeq = 0

    var body: some View {
        recognitionSection
        if hub.isConnected {
            customAsrSection
        }
        polishSection
        dictionarySection
        localModelsSection
        Color.clear
            .frame(height: 0)
            .listRowBackground(Color.clear)
            .hubChromelessFormRow()
            .onAppear {
                syncVoiceASR()
                syncVoicePolishModel()
                registerHandlers()
            }
            .onDisappear {
                router.clearSettingsHandlers(for: .voice)
            }
            .onChange(of: hub.settings?.voiceAsr) { _, _ in
                syncVoiceASR()
            }
            .onChange(of: hub.settings?.voicePolishModel) { _, _ in
                syncVoicePolishModel()
            }
            .onChange(of: voiceTabDirty) { _, dirty in
                if dirty {
                    registerHandlers()
                } else {
                    router.updateSettingsDirty(for: .voice, dirty: false)
                }
            }
            .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var recognitionSection: some View {
        @Bindable var vs = VoiceSettings.shared
        return Section {
            HubOptionGrid(
                selection: Binding(
                    get: { vs.engineMode.rawValue },
                    set: { vs.engineMode = VoiceEngineMode(rawValue: $0) ?? .system }
                ),
                options: [
                    (VoiceEngineMode.system.rawValue, hub.t("voiceEngineSystem")),
                    (VoiceEngineMode.local.rawValue, hub.t("voiceEngineLocal")),
                    (VoiceEngineMode.customApi.rawValue, hub.t("voiceEngineCustomApi")),
                ],
                columns: compact ? 1 : 3
            )
            Text(engineModeDescription(vs.engineMode))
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
        } header: {
            Text(hub.t("voiceRecognitionSection"))
        } footer: {
            Text(hub.t("voiceSectionDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private func engineModeDescription(_ mode: VoiceEngineMode) -> String {
        switch mode {
        case .system: return hub.t("voiceEngineSystemDesc")
        case .local: return hub.t("voiceEngineLocalDesc")
        case .customApi: return hub.t("voiceEngineCustomApiDesc")
        }
    }

    private var customAsrSection: some View {
        let savedAsr = hub.settings?.voiceAsr
        let hasSavedAsrKey = (savedAsr?.hasApiKey == true) && !asrClearApiKey
        let hasAnyAsrValue = !asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !asrModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !asrApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || hasSavedAsrKey
        let asrLabel = (savedAsr?.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

        return Section {
            if savedAsr?.configured == true && !asrLabel.isEmpty {
                Text(hub.t("voiceAsrReadySummary", ["label": asrLabel]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.sageInk)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HubFormField(label: hub.t("voiceAsrBaseUrl")) {
                TextField(
                    hub.t("voiceAsrBaseUrl"),
                    text: Binding(
                        get: { asrBaseUrl },
                        set: {
                            guard $0 != asrBaseUrl else { return }
                            asrBaseUrl = $0
                            asrTouched = true
                            asrTestOk = nil
                            asrTestMessage = ""
                            asrError = ""
                        }
                    ),
                    prompt: Text(hub.t("voiceAsrBaseUrlPh"))
                )
                .monoInput()
                .urlKeyboard()
            }

            HubFormField(label: hub.t("voiceAsrModel")) {
                TextField(
                    hub.t("voiceAsrModel"),
                    text: Binding(
                        get: { asrModel },
                        set: {
                            guard $0 != asrModel else { return }
                            asrModel = $0
                            asrTouched = true
                            asrTestOk = nil
                            asrTestMessage = ""
                            asrError = ""
                        }
                    ),
                    prompt: Text(hub.t("voiceAsrModelPh"))
                )
                .monoInput()
            }

            HubFormField(label: hub.t("voiceAsrApiKey")) {
                HStack(spacing: 8) {
                    SecureField(
                        hub.t("voiceAsrApiKey"),
                        text: Binding(
                            get: { asrApiKey },
                            set: {
                                guard $0 != asrApiKey else { return }
                                asrApiKey = $0
                                asrClearApiKey = false
                                asrTouched = true
                                asrTestOk = nil
                                asrTestMessage = ""
                                asrError = ""
                            }
                        ),
                        prompt: Text(hub.t(hasSavedAsrKey ? "voiceAsrApiKeySetPh" : "voiceAsrApiKeyPh"))
                    )
                    .monoInput()
                    if hasSavedAsrKey {
                        Button(hub.t("bgModelApiKeyClear")) {
                            asrApiKey = ""
                            asrClearApiKey = true
                            asrTouched = true
                            asrTestOk = nil
                            asrTestMessage = ""
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                }
            }

            HStack(spacing: 10) {
                Button {
                    Task { _ = await saveVoiceASR() }
                } label: {
                    HubLoadingLabel(loading: asrSaving) { Text(hub.t("save")) }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: !asrDirty || asrSaving)
                .controlSize(platformControlSize)
                .disabled(!asrDirty || asrSaving)

                Button {
                    runVoiceASRTest()
                } label: {
                    if asrTesting {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("voiceAsrTesting"))
                        }
                    } else {
                        Text(hub.t("voiceAsrTestBtn"))
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(asrTesting || asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                Button(hub.t("voiceAsrClearBtn")) {
                    asrBaseUrl = ""
                    asrModel = ""
                    asrApiKey = ""
                    asrClearApiKey = true
                    asrTouched = false
                    asrTestOk = nil
                    asrTestMessage = ""
                    asrError = ""
                    Task { _ = await clearVoiceASROnHub() }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(asrTesting || asrSaving || !hasAnyAsrValue)

                Spacer(minLength: 0)
            }

            if !asrError.isEmpty {
                Text(asrError)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !asrTestMessage.isEmpty {
                Text(asrTestMessage)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(asrTestOk == true ? p.sageInk : p.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } header: {
            Text(hub.t("voiceAsrSectionTitle"))
        } footer: {
            Text(hub.t("voiceAsrSectionDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var polishSection: some View {
        @Bindable var vs = VoiceSettings.shared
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

        return Section {
            Toggle(hub.t("voicePolishToggle"), isOn: $vs.polishEnabled)
                .tint(p.sageInk)
                .accessibilityIdentifier("voice.settings.polishToggle")

            if vs.polishEnabled && hub.isConnected {
                HubOptionGrid(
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
                                Task { _ = await clearVoicePolishModelOnHub() }
                            } else {
                                vpTouched = true
                            }
                        }
                    ),
                    options: [
                        ("followBg", hub.t("voicePolishModeFollowBg")),
                        ("dedicated", hub.t("voicePolishModeDedicated")),
                    ],
                    columns: compact ? 1 : 2
                )
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("voice.settings.polishModePicker")

                if vpMode == "followBg" {
                    HStack(alignment: .center, spacing: 10) {
                        Text(
                            bgLabel.isEmpty
                                ? hub.t("voicePolishFollowUnconfigured")
                                : hub.t("voicePolishFollowSummary", ["label": bgLabel])
                        )
                        .font(AppFont.font(.caption))
                        .foregroundStyle(bgLabel.isEmpty ? p.mute : p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                        if bgLabel.isEmpty {
                            Spacer(minLength: 4)
                            Button(hub.t("bgModelOpenModelsSettings")) {
                                router.modelsSubTab = .routing
                                router.selectSettingsTab(.models)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                } else {
                    Text(hub.t("voicePolishDedicatedDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)

                    HubOptionGrid(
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
                        ],
                        columns: compact ? 1 : 2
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
                                    Task { _ = await saveVoicePolishPayload(payload) }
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
                                Task { _ = await saveOpenAIVoicePolishModel() }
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
                            Task { _ = await clearVoicePolishModelOnHub() }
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
        } header: {
            Text(hub.t("voicePolishModeLabel"))
        } footer: {
            Text(hub.t("voicePolishDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var dictionarySection: some View {
        @Bindable var vs = VoiceSettings.shared
        let termCount = vs.customVocabularyTerms.count
        let isEmpty = vs.customVocabularyRaw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return Section {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 8) {
                    Tag(
                        text: hub.t("voiceDictionaryCount", ["n": "\(termCount)"]),
                        bg: termCount > 0 ? p.sage : p.s1,
                        fg: termCount > 0 ? p.sageInk : p.text2
                    )
                    Spacer(minLength: 4)
                    if !vs.customVocabularyRaw.isEmpty {
                        Button(hub.t("voiceDictionaryClearBtn")) {
                            vs.customVocabularyRaw = ""
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .accessibilityIdentifier("voice.settings.customVocabClearButton")
                    }
                }

                let parsedTerms = VoiceSettings.parseVocabularyTerms(vs.customVocabularyRaw)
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
                                        vs.customVocabularyRaw = remaining.joined(separator: ", ")
                                    } label: {
                                        Image(systemName: "xmark.circle.fill")
                                            .font(AppFont.font(.caption))
                                            .foregroundStyle(p.mute)
                                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                            .contentShape(Circle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(hub.t("removeBtn"))
                                    .help(hub.t("removeBtn"))
                                    .accessibilityIdentifier("voice.settings.customVocabRemove.\(term)")
                                }
                                .padding(.leading, 10)
                                .padding(.trailing, 2)
                                .background(p.s1, in: Capsule())
                            }
                        }
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityIdentifier("voice.settings.customVocabList")
                }

                ZStack(alignment: .topLeading) {
                    TextEditor(text: $vs.customVocabularyRaw)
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
            }
            .padding(.vertical, 2)
        } header: {
            Text(hub.t("voiceDictionaryTitle"))
        } footer: {
            Text(hub.t("voiceDictionaryDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var localModelsSection: some View {
        let vs = VoiceSettings.shared
        let modelManager = VoiceModelManager.shared
        let caps = VoiceDeviceCapabilities.current()
        return Section {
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
        } header: {
            Text(hub.t("voiceLocalModelsTitle"))
        }
    }

    private var asrDirty: Bool {
        guard hub.settings != nil, asrTouched else { return false }
        let saved = hub.settings?.voiceAsr
        let baseUrl = (saved?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseModel = (saved?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != baseUrl
            || asrModel.trimmingCharacters(in: .whitespacesAndNewlines) != baseModel
            || !asrApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || asrClearApiKey
    }

    private var voiceTabDirty: Bool {
        asrDirty || vpOpenAIDirty
    }

    private var vpOpenAIDirty: Bool {
        guard hub.settings != nil, vpTouched, vpMode == "dedicated", vpProvider == "openai" else { return false }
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

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .voice,
            dirty: voiceTabDirty,
            save: {
                var ok = true
                if asrDirty { ok = (await saveVoiceASR()) && ok }
                if vpOpenAIDirty { ok = (await saveOpenAIVoicePolishModel()) && ok }
                return ok
            },
            discard: {
                asrTouched = false
                asrTestOk = nil
                asrTestMessage = ""
                asrError = ""
                syncVoiceASR()
                vpTouched = false
                vpTestOk = nil
                vpTestMessage = ""
                vpError = ""
                syncVoicePolishModel()
            }
        )
    }

    private func buildVoiceASRPayload(baseUrl: String, model: String, apiKey: String, clearApiKey: Bool) -> [String: Any] {
        var body: [String: Any] = [
            "baseUrl": baseUrl.trimmingCharacters(in: .whitespacesAndNewlines),
            "model": model.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        if clearApiKey {
            body["clearApiKey"] = true
        } else {
            let k = apiKey.trimmingCharacters(in: .whitespacesAndNewlines)
            if !k.isEmpty { body["apiKey"] = k }
        }
        return body
    }

    private func syncVoiceASR() {
        guard hub.settings != nil, !asrTouched else { return }
        let cfg = hub.settings?.voiceAsr
        asrBaseUrl = (cfg?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrModel = (cfg?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrApiKey = ""
        asrClearApiKey = false
    }

    private func saveVoiceASR() async -> Bool {
        let payload = buildVoiceASRPayload(
            baseUrl: asrBaseUrl,
            model: asrModel,
            apiKey: asrApiKey,
            clearApiKey: asrClearApiKey
        )
        return await saveVoiceASRPayload(payload)
    }

    private func clearVoiceASROnHub() async -> Bool {
        let payload = buildVoiceASRPayload(baseUrl: "", model: "", apiKey: "", clearApiKey: true)
        return await saveVoiceASRPayload(payload)
    }

    private func saveVoiceASRPayload(_ payload: [String: Any]) async -> Bool {
        hubDismissKeyboard()
        asrSaving = true
        asrError = ""
        defer { asrSaving = false }
        do {
            _ = try await hub.updateVoiceASR(payload)
            asrTouched = false
            asrApiKey = ""
            asrClearApiKey = false
            syncVoiceASR()
            router.updateSettingsDirty(for: .voice, dirty: voiceTabDirty)
            saveFeedbackSeq += 1
            return true
        } catch {
            asrError = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    private func runVoiceASRTest() {
        hubDismissKeyboard()
        asrTesting = true
        asrTestOk = nil
        asrTestMessage = ""
        asrError = ""
        let payload = buildVoiceASRPayload(
            baseUrl: asrBaseUrl,
            model: asrModel,
            apiKey: asrApiKey,
            clearApiKey: asrClearApiKey
        )
        Task {
            do {
                let res = try await hub.testVoiceASR(payload)
                if res.ok {
                    asrTestOk = true
                    asrTestMessage = hub.t("voiceAsrTestOk", ["ms": "\(res.latencyMs ?? 0)"])
                } else {
                    asrTestOk = false
                    asrTestMessage = hub.t("voiceAsrTestFailed", ["err": res.error ?? "unknown error"])
                }
            } catch {
                asrTestOk = false
                asrTestMessage = hub.t("voiceAsrTestFailed", ["err": errText(error, hub.t("saveFailed"))])
            }
            asrTesting = false
        }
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

    private func saveOpenAIVoicePolishModel() async -> Bool {
        let payload = buildVoicePolishPayload(
            provider: "openai",
            harness: "",
            model: vpModel,
            baseUrl: vpBaseUrl,
            apiKey: vpApiKey,
            clearApiKey: vpClearApiKey
        )
        return await saveVoicePolishPayload(payload)
    }

    private func saveVoicePolishPayload(_ payload: [String: Any]) async -> Bool {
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
            router.updateSettingsDirty(for: .voice, dirty: voiceTabDirty)
            saveFeedbackSeq += 1
            return true
        } catch {
            vpError = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    private func clearVoicePolishModelOnHub() async -> Bool {
        let cleared = buildVoicePolishPayload(
            provider: "harness",
            harness: "",
            model: "",
            baseUrl: "",
            apiKey: "",
            clearApiKey: true
        )
        return await saveVoicePolishPayload(cleared)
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
}
