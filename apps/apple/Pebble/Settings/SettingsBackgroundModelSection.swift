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

    var asrDirty: Bool {
        guard hub.settings != nil, asrTouched else { return false }
        let saved = hub.settings?.voiceAsr
        let baseProv = (saved?.provider ?? "").lowercased() == "local" ? "local" : "custom"
        let baseLocal = (saved?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let basePref = (saved?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseUrl = (saved?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseModel = (saved?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return asrProvider != baseProv
            || (asrProvider == "local" && (asrLocalModel.trimmingCharacters(in: .whitespacesAndNewlines) != (baseLocal.isEmpty ? "whisper-large-v3-turbo-q5" : baseLocal) || asrPreferredHost.trimmingCharacters(in: .whitespacesAndNewlines) != basePref))
            || (asrProvider != "local" && (asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != baseUrl
                || asrModel.trimmingCharacters(in: .whitespacesAndNewlines) != baseModel
                || !asrApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || asrClearApiKey))
    }

    var vpOpenAIDirty: Bool {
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

    var anyModelsTabDirty: Bool {
        bgOpenAIDirty || vpOpenAIDirty || asrDirty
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

    func syncVoiceASR() {
        guard hub.settings != nil, !asrTouched else { return }
        let cfg = hub.settings?.voiceAsr
        asrProvider = (cfg?.provider ?? "").lowercased() == "local" ? "local" : "custom"
        let lm = (cfg?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrLocalModel = lm.isEmpty ? "whisper-large-v3-turbo-q5" : lm
        asrPreferredHost = (cfg?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrBaseUrl = (cfg?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrModel = (cfg?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        asrApiKey = ""
        asrClearApiKey = false
    }

    func syncVoicePolishModel() {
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
            HubSegmentedPicker(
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
                ]
            )
            if bgProvider == "harness" {
                HubFormField(label: hub.t("bgModelModel")) {
                    HarnessModelFieldRow(
                        title: hub.t("bgModelModel"),
                        harness: modelsBinding(\.bgHarness),
                        model: modelsBinding(\.bgModel),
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
                if savedCfg?.apiKeySynced == true && hasSavedKey {
                    Text(hub.t("apiKeyVaultSyncedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.sageInk)
                        .fixedSize(horizontal: false, vertical: true)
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

    var voicePolishSection: some View {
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
                            Task { _ = await clearVoicePolishModelOnHub() }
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

                if vpProvider == "harness" {
                    HubFormField(label: hub.t("bgModelModel")) {
                        HarnessModelFieldRow(
                            title: hub.t("bgModelModel"),
                            harness: modelsBinding(\.vpHarness),
                            model: modelsBinding(\.vpModel),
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
                    if savedCfg?.apiKeySynced == true && hasSavedKey {
                        Text(hub.t("apiKeyVaultSyncedHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.sageInk)
                            .fixedSize(horizontal: false, vertical: true)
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
        } header: {
            Text(hub.t("voicePolishModeLabel"))
        } footer: {
            Text(hub.t("voicePolishDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    var customAsrSection: some View {
        let savedAsr = hub.settings?.voiceAsr
        let hasSavedAsrKey = (savedAsr?.hasApiKey == true) && !asrClearApiKey
        let hasAnyAsrValue = asrProvider == "local"
            || !asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !asrModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !asrApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || hasSavedAsrKey
            || !(savedAsr?.ownerHostId ?? "").isEmpty
        let asrLabel = (savedAsr?.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let routeName = (savedAsr?.routePeerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isAvailable = savedAsr?.available ?? (savedAsr?.configured == true)
        let ownerHostName = (savedAsr?.ownerHostName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let meshPeers = savedAsr?.meshPeers ?? []
        let recId = (savedAsr?.recommendedHostId ?? hub.clusterStatus?.recommendedModelHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let recPeerName = meshPeers.first(where: { $0.peerId == recId })?.name
            ?? hub.clusterStatus?.peers?.first(where: { $0.id == recId })?.name
            ?? ""
        let autoLabel = recPeerName.isEmpty
            ? hub.t("modelHostAutoHighCompute")
            : hub.t("modelHostAutoWithRec", ["name": recPeerName])
        let hostOptions: [(String, String)] = {
            var opts: [(String, String)] = [("", autoLabel)]
            var seen: Set<String> = []
            for peer in meshPeers {
                guard seen.insert(peer.peerId).inserted else { continue }
                var label = peer.name.isEmpty ? peer.peerId : peer.name
                if peer.peerId == recId { label += " · \(hub.t("modelHostRecommendedBadge"))" }
                opts.append((peer.peerId, label))
            }
            for peer in (hub.clusterStatus?.peers ?? []) where peer.scheduleMode != "client_only" {
                guard seen.insert(peer.id).inserted else { continue }
                var label = peer.name.isEmpty ? peer.id : peer.name
                if peer.id == recId { label += " · \(hub.t("modelHostRecommendedBadge"))" }
                opts.append((peer.id, label))
            }
            return opts
        }()
        let localModelOptions: [(String, String)] = {
            if let models = savedAsr?.local?.models, !models.isEmpty {
                return models.map { ($0.id, $0.displayName) }
            }
            return [
                ("whisper-large-v3-turbo-q5", "Whisper Large V3 Turbo (Q5)"),
                ("whisper-medium-q5", "Whisper Medium (Q5)"),
                ("whisper-small-q5", "Whisper Small (Q5)"),
            ]
        }()

        return Section {
            FlowLayout(spacing: 6) {
                if savedAsr?.configured == true && !asrLabel.isEmpty {
                    Tag(text: hub.t("voiceAsrReadySummary", ["label": asrLabel]), bg: p.sage, fg: p.sageInk)
                }
                if savedAsr?.configured == true {
                    if isAvailable && !routeName.isEmpty {
                        Tag(text: hub.t("voiceAsrRouteActive", ["peer": routeName]), bg: p.sage, fg: p.sageInk)
                    } else if !isAvailable {
                        Tag(text: hub.t("voiceAsrHostOfflineFallback"), bg: p.busy.opacity(0.16), fg: p.busyInk)
                    }
                }
            }

            HubSegmentedPicker(
                selection: Binding(
                    get: { asrProvider },
                    set: { next in
                        guard next != asrProvider else { return }
                        asrProvider = next
                        asrTouched = true
                        asrTestOk = nil
                        asrTestMessage = ""
                        asrError = ""
                    }
                ),
                options: [
                    ("local", hub.t("voiceAsrProviderLocal")),
                    ("custom", hub.t("voiceAsrProviderCustom")),
                ]
            )

            if asrProvider == "local" {
                HubMenuPicker(
                    title: hub.t("voiceLocalAsrModelLabel"),
                    selection: Binding(
                        get: { asrLocalModel },
                        set: { next in
                            guard next != asrLocalModel else { return }
                            asrLocalModel = next
                            asrTouched = true
                            asrTestOk = nil
                            asrTestMessage = ""
                            asrError = ""
                        }
                    ),
                    options: localModelOptions
                )
                HubMenuPicker(
                    title: hub.t("modelHostRunLocationLabel"),
                    selection: Binding(
                        get: { asrPreferredHost },
                        set: { next in
                            guard next != asrPreferredHost else { return }
                            asrPreferredHost = next
                            asrTouched = true
                            asrTestOk = nil
                            asrTestMessage = ""
                            asrError = ""
                        }
                    ),
                    options: hostOptions
                )
                VStack(alignment: .leading, spacing: 6) {
                    Text(hub.t("voiceLocalAsrManageInDevicesHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(hub.t("memOpenDevicesBtn")) {
                        let target = !asrPreferredHost.isEmpty ? asrPreferredHost : (!recId.isEmpty ? recId : "self")
                        router.openDeviceHost(target, subTab: .maintenance)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            } else {
                Text(hub.t("voiceAsrGlobalCustomHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                if !ownerHostName.isEmpty {
                    Text(hub.t("loopbackMeshOwnerHint", ["host": ownerHostName]))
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

                if savedAsr?.apiKeySynced == true && hasSavedAsrKey {
                    Text(hub.t("apiKeyVaultSyncedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.sageInk)
                        .fixedSize(horizontal: false, vertical: true)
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
                .disabled(asrTesting || (asrProvider != "local" && asrBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && ownerHostName.isEmpty))

                Button(hub.t("voiceAsrClearBtn")) {
                    asrProvider = "custom"
                    asrLocalModel = "whisper-large-v3-turbo-q5"
                    asrPreferredHost = ""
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

    private func buildVoiceASRPayload(
        provider: String,
        localModel: String,
        preferredHost: String,
        baseUrl: String,
        model: String,
        apiKey: String,
        clearApiKey: Bool
    ) -> [String: Any] {
        var body: [String: Any] = [
            "provider": provider,
            "localModel": provider == "local" ? (localModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "whisper-large-v3-turbo-q5" : localModel.trimmingCharacters(in: .whitespacesAndNewlines)) : "",
            "preferredHost": provider == "local" ? preferredHost.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            "baseUrl": provider == "local" ? "" : baseUrl.trimmingCharacters(in: .whitespacesAndNewlines),
            "model": provider == "local" ? "" : model.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        if clearApiKey {
            body["clearApiKey"] = true
        } else if provider != "local" {
            let k = apiKey.trimmingCharacters(in: .whitespacesAndNewlines)
            if !k.isEmpty { body["apiKey"] = k }
        }
        return body
    }

    func saveVoiceASR() async -> Bool {
        let payload = buildVoiceASRPayload(
            provider: asrProvider,
            localModel: asrLocalModel,
            preferredHost: asrPreferredHost,
            baseUrl: asrBaseUrl,
            model: asrModel,
            apiKey: asrApiKey,
            clearApiKey: asrClearApiKey
        )
        return await saveVoiceASRPayload(payload)
    }

    private func clearVoiceASROnHub() async -> Bool {
        let payload = buildVoiceASRPayload(provider: "custom", localModel: "", preferredHost: "", baseUrl: "", model: "", apiKey: "", clearApiKey: true)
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
            updateDirtyState()
            saved = hub.t("settingsSaved")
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
            provider: asrProvider,
            localModel: asrLocalModel,
            preferredHost: asrPreferredHost,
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

    func saveOpenAIVoicePolishModel() async -> Bool {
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
            updateDirtyState()
            saved = hub.t("settingsSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            vpError = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    private func clearVoicePolishModelOnHub() async -> Bool {
        let cleared = buildVoicePolishPayload(provider: "harness", harness: "", model: "", baseUrl: "", apiKey: "", clearApiKey: true)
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
