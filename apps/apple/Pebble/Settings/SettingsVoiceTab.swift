import SwiftUI

struct SettingsVoiceTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var body: some View {
        recognitionSection
        dictionarySection
        if hub.isConnected {
            backendCrossLinkSection
        }
        Color.clear
            .frame(height: 0)
            .listRowBackground(Color.clear)
            .hubChromelessFormRow()
            .onAppear {
                if VoiceSettings.shared.engineMode == .local {
                    VoiceSettings.shared.engineMode = .system
                }
            }
    }

    private var recognitionSection: some View {
        @Bindable var vs = VoiceSettings.shared
        return Section {
            HubOptionGrid(
                selection: Binding(
                    get: { vs.engineMode == .customApi ? VoiceEngineMode.customApi.rawValue : VoiceEngineMode.system.rawValue },
                    set: { vs.engineMode = VoiceEngineMode(rawValue: $0) ?? .system }
                ),
                options: [
                    (VoiceEngineMode.system.rawValue, hub.t("voiceEngineSystem")),
                    (VoiceEngineMode.customApi.rawValue, hub.t("voiceEngineCustomApi")),
                ],
                columns: compact ? 1 : 2
            )
            Text(engineModeDescription(vs.engineMode == .local ? .system : vs.engineMode))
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

}
