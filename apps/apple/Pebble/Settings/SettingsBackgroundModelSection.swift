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

    var bgOpenAIDirty: Bool {
        guard hub.settings != nil, bgTouched, bgProvider == "openai" else { return false }
        return bgProvider != baseBgProvider
            || bgModel.trimmingCharacters(in: .whitespacesAndNewlines) != baseBgModel
            || bgBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != baseBgBaseUrl
            || !bgApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || bgClearApiKey
    }

    func buildBackgroundModelPayload(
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

    var backgroundModelPayload: [String: Any] {
        buildBackgroundModelPayload(
            provider: bgProvider,
            harness: bgHarness,
            model: bgModel,
            baseUrl: bgBaseUrl,
            apiKey: bgApiKey,
            clearApiKey: bgClearApiKey
        )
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
            HubOptionGrid(
                selection: Binding(
                    get: { bgProvider },
                    set: { next in
                        guard next != bgProvider else { return }
                        bgProvider = next
                        bgTestOk = nil
                        bgTestMessage = ""
                        saved = ""
                        if next == "harness" {
                            bgTouched = false
                            if baseBgProvider == "openai" {
                                let payload = buildBackgroundModelPayload(
                                    provider: "harness",
                                    harness: bgHarness,
                                    model: bgModel,
                                    baseUrl: "",
                                    apiKey: "",
                                    clearApiKey: false
                                )
                                Task { _ = await saveBackgroundPayload(payload) }
                            }
                        } else {
                            bgTouched = true
                        }
                    }
                ),
                options: [
                    ("harness", hub.t("bgModelProviderHarness")),
                    ("openai", hub.t("bgModelProviderOpenAI")),
                ],
                columns: compact ? 1 : 2
            )
            if bgProvider == "harness" {
                HubFormField(label: hub.t("bgModelModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("bgModelModel"),
                        harness: $bgHarness,
                        model: $bgModel,
                        placeholder: hub.t("bgModelModelPh"),
                        allowFollowParent: true,
                        followParentLabel: hub.t("bgModelHarnessAuto"),
                        onChanged: { nextH, nextM in
                            bgTouched = false
                            bgTestOk = nil
                            bgTestMessage = ""
                            if !nextH.isEmpty {
                                Task { _ = try? await hub.loadModels(nextH) }
                            }
                            let payload = buildBackgroundModelPayload(
                                provider: "harness",
                                harness: nextH,
                                model: nextM,
                                baseUrl: "",
                                apiKey: "",
                                clearApiKey: false
                            )
                            Task { _ = await saveBackgroundPayload(payload) }
                        },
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
                if bgProvider == "openai" {
                    Button {
                        Task { _ = await saveOpenAIBackgroundModel() }
                    } label: {
                        HubLoadingLabel(loading: bgSaving) { Text(hub.t("save")) }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: !bgOpenAIDirty || bgSaving)
                    .controlSize(platformControlSize)
                    .disabled(!bgOpenAIDirty || bgSaving)
                }
                Button {
                    runBackgroundModelTest()
                } label: {
                    if bgTesting {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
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
                        bgClearApiKey = false
                        bgTouched = false
                        bgTestOk = nil
                        bgTestMessage = ""
                        let cleared = buildBackgroundModelPayload(
                            provider: "harness",
                            harness: "",
                            model: "",
                            baseUrl: "",
                            apiKey: "",
                            clearApiKey: true
                        )
                        Task { _ = await saveBackgroundPayload(cleared) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(bgTesting || bgSaving)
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
