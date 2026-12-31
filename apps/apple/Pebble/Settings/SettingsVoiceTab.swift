import SwiftUI

struct SettingsVoiceTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var body: some View {
        recognitionSection
        dictionarySection
        localModelsSection
        if hub.isConnected {
            backendCrossLinkSection
        }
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
            Toggle(hub.t("voicePolishToggle"), isOn: $vs.polishEnabled)
                .tint(p.sageInk)
                .accessibilityIdentifier("voice.settings.polishToggle")
        } header: {
            Text(hub.t("voiceRecognitionSection"))
        } footer: {
            Text("\(hub.t("voiceSectionDesc"))\n\(hub.t("scopeHintLocal"))")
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

    private var backendCrossLinkSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("voiceBackendMovedDesc"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                Button(hub.t("voiceOpenModelsBtn")) {
                    router.modelsSubTab = .routing
                    router.selectSettingsTab(.models)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
            .padding(.vertical, 2)
        } header: {
            Text(hub.t("voiceBackendMovedTitle"))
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
