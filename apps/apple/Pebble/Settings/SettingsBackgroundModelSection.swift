import SwiftUI

extension SettingsModelsTab {
    var baseBgProvider: String {
        (hub.settings?.backgroundModel?.provider ?? "").lowercased() == "openai" ? "openai" : "harness"
    }

    var baseBgHarness: String {
        (hub.settings?.backgroundModel?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var baseBgModel: String {
        (hub.settings?.backgroundModel?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var baseBgBaseUrl: String {
        (hub.settings?.backgroundModel?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var bgChanged: Bool {
        guard hub.settings != nil, bgTouched else { return false }
        return bgProvider != baseBgProvider
            || bgHarness.trimmingCharacters(in: .whitespacesAndNewlines) != baseBgHarness
            || bgModel.trimmingCharacters(in: .whitespacesAndNewlines) != baseBgModel
            || bgBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != baseBgBaseUrl
            || !bgApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || bgClearApiKey
    }

    var backgroundModelPayload: [String: Any] {
        var body: [String: Any] = [
            "provider": bgProvider,
            "harness": bgProvider == "harness" ? bgHarness.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            "model": bgModel.trimmingCharacters(in: .whitespacesAndNewlines),
            "baseUrl": bgProvider == "openai" ? bgBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) : "",
        ]
        if bgProvider == "openai" {
            if bgClearApiKey {
                body["clearApiKey"] = true
            } else {
                let k = bgApiKey.trimmingCharacters(in: .whitespacesAndNewlines)
                if !k.isEmpty {
                    body["apiKey"] = k
                }
            }
        } else if bgClearApiKey {
            body["clearApiKey"] = true
        }
        return body
    }

    func syncBackgroundModel() {
        guard hub.settings != nil, !bgTouched else { return }
        bgProvider = baseBgProvider
        bgHarness = baseBgHarness
        bgModel = baseBgModel
        bgBaseUrl = baseBgBaseUrl
        bgApiKey = ""
        bgClearApiKey = false
    }

    var backgroundModelSection: some View {
        let savedCfg = hub.settings?.backgroundModel
        let hasSavedKey = (savedCfg?.hasApiKey == true) && !bgClearApiKey
        let effectiveHarness = bgHarness.isEmpty ? defaultHarness : bgHarness
        let hasAnyValue: Bool = {
            if bgProvider == "openai" {
                return !bgBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || !bgModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || !bgApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || hasSavedKey
            }
            return !bgHarness.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !bgModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }()

        return Section {
            if let legacy = savedCfg?.legacyDreamModel, !legacy.isEmpty {
                Text(hub.t("bgModelLegacyHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HubSegmentedPicker(
                selection: Binding(
                    get: { bgProvider },
                    set: { next in
                        guard next != bgProvider else { return }
                        bgProvider = next
                        bgTouched = true
                        bgTestOk = nil
                        bgTestMessage = ""
                        saved = ""
                    }
                ),
                options: [
                    ("harness", hub.t("bgModelProviderHarness")),
                    ("openai", hub.t("bgModelProviderOpenAI")),
                ]
            )

            if bgProvider == "harness" {
                let harnessOptions: [(String, String)] =
                    [("", hub.t("bgModelHarnessAuto"))] + installedHarnesses.map { ($0.id, $0.title) }
                HubMenuPicker(
                    title: hub.t("bgModelHarness"),
                    selection: Binding(
                        get: { bgHarness },
                        set: { next in
                            guard next != bgHarness else { return }
                            bgHarness = next
                            bgModel = ""
                            bgTouched = true
                            bgTestOk = nil
                            bgTestMessage = ""
                            saved = ""
                            if !next.isEmpty {
                                Task { _ = try? await hub.loadModels(next) }
                            }
                        }
                    ),
                    options: harnessOptions,
                    fallbackLabel: bgHarness.isEmpty ? hub.t("bgModelHarnessAuto") : harnessLabelForSelection(bgHarness, from: hub),
                    disabled: installedHarnesses.isEmpty
                )

                HubFormField(label: hub.t("bgModelModel")) {
                    ModelFieldRow(
                        title: hub.t("bgModelModel"),
                        harness: effectiveHarness,
                        text: Binding(
                            get: { bgModel },
                            set: {
                                guard $0 != bgModel else { return }
                                bgModel = $0
                                bgTouched = true
                                bgTestOk = nil
                                bgTestMessage = ""
                                saved = ""
                            }
                        ),
                        placeholder: hub.t("bgModelModelPh"),
                        defaultRowModel: "",
                        onError: { error = $0 }
                    )
                }
            } else {
                HubFormField(label: hub.t("bgModelBaseUrl")) {
                    TextField(
                        hub.t("bgModelBaseUrl"),
                        text: Binding(
                            get: { bgBaseUrl },
                            set: {
                                guard $0 != bgBaseUrl else { return }
                                bgBaseUrl = $0
                                bgTouched = true
                                bgTestOk = nil
                                bgTestMessage = ""
                                saved = ""
                            }
                        ),
                        prompt: Text(hub.t("bgModelBaseUrlPh"))
                    )
                    .monoInput()
                    .urlKeyboard()
                    .frame(minHeight: platformMinHitTarget)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }

                HubFormField(label: hub.t("bgModelModel")) {
                    TextField(
                        hub.t("bgModelModel"),
                        text: Binding(
                            get: { bgModel },
                            set: {
                                guard $0 != bgModel else { return }
                                bgModel = $0
                                bgTouched = true
                                bgTestOk = nil
                                bgTestMessage = ""
                                saved = ""
                            }
                        ),
                        prompt: Text(hub.t("bgModelOpenAIModelPh"))
                    )
                    .monoInput()
                    .frame(minHeight: platformMinHitTarget)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }

                HubFormField(label: hub.t("bgModelApiKey")) {
                    HStack(spacing: 8) {
                        SecureField(
                            hub.t("bgModelApiKey"),
                            text: Binding(
                                get: { bgApiKey },
                                set: {
                                    guard $0 != bgApiKey else { return }
                                    bgApiKey = $0
                                    bgClearApiKey = false
                                    bgTouched = true
                                    bgTestOk = nil
                                    bgTestMessage = ""
                                    saved = ""
                                }
                            ),
                            prompt: Text(hub.t(hasSavedKey ? "bgModelApiKeySetPh" : "bgModelApiKeyPh"))
                        )
                        .monoInput()
                        .frame(minHeight: platformMinHitTarget)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))

                        if hasSavedKey {
                            Button(hub.t("bgModelApiKeyClear")) {
                                bgApiKey = ""
                                bgClearApiKey = true
                                bgTouched = true
                                bgTestOk = nil
                                bgTestMessage = ""
                                saved = ""
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                }
            }

            HStack(spacing: 10) {
                Button {
                    runBackgroundModelTest()
                } label: {
                    if bgTesting {
                        HStack(spacing: 6) {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                            Text(hub.t("bgModelTesting"))
                        }
                    } else {
                        Text(hub.t("bgModelTestBtn"))
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(bgTesting || !hasAnyValue)

                if hasAnyValue {
                    Button(hub.t("bgModelClearBtn")) {
                        bgProvider = "harness"
                        bgHarness = ""
                        bgModel = ""
                        bgBaseUrl = ""
                        bgApiKey = ""
                        bgClearApiKey = true
                        bgTouched = true
                        bgTestOk = nil
                        bgTestMessage = ""
                        saved = ""
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(bgTesting)
                }
                Spacer(minLength: 0)
            }

            if !bgTestMessage.isEmpty {
                Text(bgTestMessage)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(bgTestOk == true ? p.sageInk : p.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } header: {
            Text(hub.t("bgModelSection"))
        } footer: {
            Text(hub.t("bgModelDesc"))
        }
    }

    private func runBackgroundModelTest() {
        hubDismissKeyboard()
        bgTesting = true
        bgTestOk = nil
        bgTestMessage = ""
        let payload = backgroundModelPayload
        Task {
            do {
                let res = try await hub.testBackgroundModel(payload)
                if res.ok {
                    bgTestOk = true
                    bgTestMessage = hub.t("bgModelTestOk", ["ms": "\(res.latencyMs ?? 0)"])
                } else {
                    bgTestOk = false
                    bgTestMessage = hub.t("bgModelTestFailed", ["err": res.error ?? "unknown error"])
                }
            } catch {
                bgTestOk = false
                bgTestMessage = hub.t("bgModelTestFailed", ["err": errText(error, hub.t("saveFailed"))])
            }
            bgTesting = false
        }
    }
}
