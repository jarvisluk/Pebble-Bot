import SwiftUI

extension SettingsMemoryTab {
    private var currentMeshNodeName: String {
        if let localPeer = effectiveSemantic?.meshPeers?.first(where: { $0.isLocal == true }),
           !localPeer.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return localPeer.name.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let selfName = hub.selfDeviceDisplayName
        if !selfName.isEmpty { return selfName }
        return (effectiveSemantic?.routePeerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var semanticBadgeText: String {
        guard let sem = effectiveSemantic else { return hub.t("memSemanticOff") }
        if sem.isWaitingForProvider { return hub.t("memSemanticWaiting") }
        guard sem.isEffectiveReady else { return hub.t("memSemanticOff") }
        if (sem.provider ?? "").lowercased() == "local" {
            let peer = (sem.routePeerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let resolvedPeer = !peer.isEmpty ? peer : currentMeshNodeName
            if !resolvedPeer.isEmpty { return hub.t("memSemanticOnPeer", ["peer": resolvedPeer]) }
        }
        return hub.t("memSemanticOn")
    }

    @ViewBuilder
    var settingsMaintenanceSection: some View {
        let semActive = effectiveSemantic?.isEffectiveReady == true
        let semWaiting = effectiveSemantic?.isWaitingForProvider == true
        Section {
            VStack(alignment: .leading, spacing: 6) {
                FlowLayout(spacing: 6) {
                    Tag(text: hub.t("memBackendPebble"), bg: p.sage, fg: p.sageInk)
                    Tag(text: semanticBadgeText, bg: semActive ? p.sage : (semWaiting ? p.busy.opacity(0.16) : p.s1), fg: semActive ? p.sageInk : (semWaiting ? p.busyInk : .secondary))
                    if let docs = memStatus?.docCount, let chunks = memStatus?.chunkCount {
                        Tag(text: hub.t("memStatsSummary", ["docs": docs, "chunks": chunks]), bg: p.s1, fg: p.text2)
                    }
                }
                if !semActive {
                    Text(hub.t("memSemanticHintOff"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let latest = memStatus?.recentDreams?.first, let date = latest.date, !date.isEmpty {
                    Text(hub.t("memDreamRecent", ["date": date]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                }
            }
            Toggle(hub.t("memDreamEnabled"), isOn: cfgBinding(\.cfgDreamEnabled)).tint(p.sageInk)
            if cfgDreamEnabled {
                HubInlineField(label: hub.t("memDreamDailyAt")) {
                    TextField(hub.t("memDreamDailyAt"), text: cfgBinding(\.cfgDreamDailyAt), prompt: Text(hub.t("memDreamDailyAtPh"))).monoInput()
                }
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("bgModelSection")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
                        let effLabel = (hub.settings?.backgroundModel?.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        Text(effLabel.isEmpty ? hub.t("bgModelNotConfigured") : effLabel)
                            .font(AppFont.font(.secondary, design: effLabel.isEmpty ? .default : .monospaced))
                            .foregroundStyle(effLabel.isEmpty ? p.mute : p.text)
                            .lineLimit(2)
                    }
                    Spacer(minLength: 8)
                    Button(hub.t("bgModelOpenModelsSettings")) {
                        router.modelsSubTab = .routing
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                }
                HubInlineField(label: hub.t("memDreamMinMsgs")) {
                    TextField(hub.t("memDreamMinMsgs"), text: cfgBinding(\.cfgDreamMinMsgs), prompt: Text(hub.t("memDreamMinMsgsPh"))).monoInput().numberPadKeyboard()
                }
            }
            DisclosureGroup(hub.t("memEmbeddingTitle"), isExpanded: Binding(get: { memDraft.embedExpanded }, set: { memDraft.embedExpanded = $0 })) {
                let existingEmbed = (hub.settings?.memory ?? memStatus?.config)?.embedding
                let hasSavedEmbedKey = (existingEmbed?.hasApiKey == true) || !(existingEmbed?.apiKey ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                VStack(alignment: .leading, spacing: 10) {
                    HubSegmentedPicker(
                        selection: cfgBinding(\.cfgEmbedMode),
                        options: [
                            ("off", hub.t("memEmbedModeOff")),
                            ("local", hub.t("memEmbedModeLocal")),
                            ("custom", hub.t("memEmbedModeCustom")),
                        ]
                    )
                    if cfgEmbedMode == "local" {
                        let meshPeers = effectiveSemantic?.meshPeers ?? []
                        let recId = (effectiveSemantic?.recommendedHostId ?? hub.clusterStatus?.recommendedModelHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        let recPeerName = meshPeers.first(where: { $0.peerId == recId })?.name
                            ?? hub.clusterStatus?.peers?.first(where: { $0.id == recId })?.name
                            ?? ""
                        let autoLabel = recPeerName.isEmpty
                            ? hub.t("modelHostAutoHighCompute")
                            : hub.t("modelHostAutoWithRec", ["name": recPeerName])
                        let embedHostOpts: [(String, String)] = {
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
                        VStack(alignment: .leading, spacing: 8) {
                            HubMenuPicker(
                                title: hub.t("modelHostRunLocationLabel"),
                                selection: cfgBinding(\.cfgEmbedPreferredHost),
                                options: embedHostOpts
                            )
                            Text(hub.t("memSharedVectorsReusedHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.sageInk)
                                .fixedSize(horizontal: false, vertical: true)
                            Text(hub.t("memLocalEmbedMovedTitle"))
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                            Text(hub.t("memLocalEmbedMovedDesc"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                            Button(hub.t("memOpenDevicesBtn")) {
                                let target = !cfgEmbedPreferredHost.isEmpty ? cfgEmbedPreferredHost : (!recId.isEmpty ? recId : (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "self"))
                                router.openDeviceHost(target.isEmpty ? "self" : target, subTab: .maintenance)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    } else if cfgEmbedMode == "custom" {
                        let ownerHostName = (effectiveSemantic?.ownerHostName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        if !ownerHostName.isEmpty {
                            Text(hub.t("loopbackMeshOwnerHint", ["host": ownerHostName]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.sageInk)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        Text(hub.t("memSharedVectorsReusedHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                        HubFormField(label: hub.t("memEmbeddingBaseUrl")) {
                            TextField(hub.t("memEmbeddingBaseUrl"), text: cfgBinding(\.cfgEmbedBaseUrl), prompt: Text(hub.t("memEmbeddingBaseUrlPh"))).monoInput().urlKeyboard()
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("memEmbeddingApiKey")) {
                            SecureField(
                                hub.t("memEmbeddingApiKey"),
                                text: Binding(
                                    get: { cfgEmbedApiKey },
                                    set: {
                                        guard $0 != cfgEmbedApiKey else { return }
                                        cfgEmbedApiKey = $0
                                        cfgEmbedApiKeyTouched = true
                                        cfgTouched = true
                                        saved = ""
                                    }
                                ),
                                prompt: Text(hub.t(hasSavedEmbedKey ? "memEmbeddingApiKeySetPh" : "memEmbeddingApiKeyPh"))
                            ).monoInput()
                        }
                        if existingEmbed?.apiKeySynced == true && hasSavedEmbedKey {
                            Text(hub.t("apiKeyVaultSyncedHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.sageInk)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("memEmbeddingModel")) {
                            TextField(hub.t("memEmbeddingModel"), text: cfgBinding(\.cfgEmbedModel), prompt: Text(hub.t("memEmbeddingModelPh"))).monoInput()
                        }
                    }
                }.padding(.top, 8)
            }
            DisclosureGroup(hub.t("memAdvSection"), isExpanded: Binding(get: { memDraft.advExpanded }, set: { memDraft.advExpanded = $0 })) {
                VStack(alignment: .leading, spacing: 10) {
                    Toggle(hub.t("memDisableClaudeAuto"), isOn: cfgBinding(\.cfgDisableClaudeAuto)).tint(p.sageInk)
                    VStack(alignment: .leading, spacing: 4) {
                        Toggle(
                            hub.t("memDedupExternal"),
                            isOn: Binding(
                                get: { cfgCoexistence == "auto" },
                                set: { next in
                                    let val = next ? "auto" : "isolated"
                                    guard val != cfgCoexistence else { return }
                                    cfgCoexistence = val
                                    cfgTouched = true
                                    saved = ""
                                }
                            )
                        ).tint(p.sageInk)
                        Text(hub.t("memDedupExternalHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    let legacyCount = effectiveMagpie?.legacyCount ?? 0
                    if effectiveMagpie?.hasLegacyItems == true || legacyCount > 0 {
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HStack(alignment: .center, spacing: 8) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(hub.t("memLegacyImportLabel")).font(AppFont.font(.secondary)).foregroundStyle(p.text2)
                                if legacyCount > 0 {
                                    Text(hub.t("memLegacyImportCount", ["n": legacyCount])).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary)
                                }
                            }
                            Spacer(minLength: 8)
                            Menu {
                                Button(hub.t("memImportBotsOnly")) { importMagpie(mode: "bots_only", key: "mem:import:bots") }
                                Button(hub.t("memImportAll")) { importMagpie(mode: "all", key: "mem:import:all") }
                            } label: {
                                HubLoadingLabel(loading: busy.hasPrefix("mem:import:")) { Text(hub.t("memImportBtn")) }
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize).disabled(!busy.isEmpty)
                        }
                    }
                }.padding(.top, 8)
            }
            let chips = FlowLayout(spacing: 8) {
                MemoryChipButton(title: busy == "mem:dream" ? hub.t("memDreamRunning") : hub.t("memDreamRun"), systemImage: "sparkles", disabled: !busy.isEmpty, action: {
                    run("mem:dream", "opFailed") { _ = try await hub.triggerMemoryDream(); await reloadAll(); return hub.t("memDreamDone") }
                })
                MemoryChipButton(title: busy == "mem:reindex" ? hub.t("memReindexing") : hub.t("memReindex"), systemImage: "arrow.triangle.2.circlepath", disabled: !busy.isEmpty, action: {
                    run("mem:reindex", "opFailed") { _ = try await hub.triggerMemoryReindex(); await reloadAll(); return hub.t("memReindexDone") }
                })
            }
            let saveDisabled = !cfgTouched || !busy.isEmpty || cfgSaving
            let saveBtn = Button { Task { _ = await saveMemorySettings() } } label: { HubLoadingLabel(loading: cfgSaving) { Text(hub.t("save")) } }
                .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: saveDisabled).controlSize(platformControlSize).disabled(saveDisabled)
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .center, spacing: 8) { chips; Spacer(minLength: 8); saveBtn }
                VStack(alignment: .leading, spacing: 8) { chips; saveBtn }.frame(maxWidth: .infinity, alignment: .leading)
            }
        } header: {
            Text(hub.t("memSettingsTitle"))
        } footer: {
            Text(hub.t("scopeHintGlobal"))
        }

        if cfgEmbedMode != "local" {
            Section {
                VStack(alignment: .leading, spacing: 8) {
                    Text(hub.t("memLocalEmbedMovedDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(hub.t("memOpenDevicesBtn")) {
                        let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        router.openDeviceHost(selfId.isEmpty ? "self" : selfId, subTab: .maintenance)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                .padding(.vertical, 2)
            } header: {
                Text(hub.t("memLocalEmbedMovedTitle"))
            }
        }
    }

    func cfgBinding<T: Equatable>(_ binding: Binding<T>) -> Binding<T> {
        Binding(
            get: { binding.wrappedValue },
            set: {
                guard $0 != binding.wrappedValue else { return }
                binding.wrappedValue = $0
                cfgTouched = true
                saved = ""
            }
        )
    }

    func cfgBinding<T: Equatable>(_ keyPath: ReferenceWritableKeyPath<SettingsMemoryDraft, T>) -> Binding<T> {
        let target = memDraft
        return Binding(
            get: { target[keyPath: keyPath] },
            set: {
                guard $0 != target[keyPath: keyPath] else { return }
                target[keyPath: keyPath] = $0
                target.cfgTouched = true
                saved = ""
            }
        )
    }

    func syncMemoryConfig() {
        guard !cfgTouched else { return }
        let cfg = hub.settings?.memory ?? memStatus?.config
        cfgEnabled = cfg?.enabled ?? true
        cfgCoexistence = (cfg?.coexistence == "isolated") ? "isolated" : "auto"
        cfgDisableClaudeAuto = cfg?.disableClaudeAutoMemory ?? true
        cfgDreamEnabled = cfg?.dream?.enabled ?? true
        cfgDreamDailyAt = (cfg?.dream?.dailyAt ?? "").isEmpty ? "03:00" : (cfg?.dream?.dailyAt ?? "03:00")
        if let mins = cfg?.dream?.minNewMessages, mins > 0 { cfgDreamMinMsgs = "\(mins)" } else { cfgDreamMinMsgs = "" }
        let emb = cfg?.embedding
        let embedEnabled = emb?.enabled ?? false
        let embedProvider = (emb?.provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !embedEnabled { cfgEmbedMode = "off" } else if embedProvider == "local" { cfgEmbedMode = "local" } else { cfgEmbedMode = "custom" }
        let lm = (emb?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        cfgEmbedLocalModel = lm.isEmpty ? "embeddinggemma-300m" : lm
        cfgEmbedPreferredHost = (emb?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        cfgEmbedBaseUrl = emb?.baseUrl ?? ""
        cfgEmbedApiKey = ""
        cfgEmbedApiKeyTouched = false
        cfgEmbedModel = emb?.model ?? ""
        if cfgEmbedMode != "off" { embedExpanded = true }
    }

    func saveMemorySettings() async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        cfgSaving = true
        defer { cfgSaving = false }
        var dreamObj: [String: Any] = ["enabled": cfgDreamEnabled, "dailyAt": cfgDreamDailyAt.trimmingCharacters(in: .whitespacesAndNewlines)]
        if let n = Int(cfgDreamMinMsgs.trimmingCharacters(in: .whitespacesAndNewlines)), n > 0 { dreamObj["minNewMessages"] = n }
        let existingCfg = hub.settings?.memory ?? memStatus?.config
        let baseEmb = existingCfg?.embedding
        let baseEmbEnabled = baseEmb?.enabled ?? false
        let baseEmbProvider = (baseEmb?.provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let baseEmbMode: String = !baseEmbEnabled ? "off" : (baseEmbProvider == "local" ? "local" : "custom")
        let baseLocalModelRaw = (baseEmb?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseLocalModel = baseLocalModelRaw.isEmpty ? "embeddinggemma-300m" : baseLocalModelRaw
        let basePreferredHost = (baseEmb?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseBaseUrl = (baseEmb?.baseUrl ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let baseModel = (baseEmb?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let lm = cfgEmbedLocalModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let prefHostTrim = cfgEmbedPreferredHost.trimmingCharacters(in: .whitespacesAndNewlines)
        let baseUrlTrim = cfgEmbedBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        let modelTrim = cfgEmbedModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let keyTrimmed = cfgEmbedApiKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let embeddingChanged = cfgEmbedMode != baseEmbMode
            || (cfgEmbedMode == "local" && ((lm.isEmpty ? "embeddinggemma-300m" : lm) != baseLocalModel || prefHostTrim != basePreferredHost))
            || (cfgEmbedMode == "custom" && (baseUrlTrim != baseBaseUrl || modelTrim != baseModel || (cfgEmbedApiKeyTouched && !keyTrimmed.isEmpty)))
        var body: [String: Any] = ["enabled": cfgEnabled, "coexistence": cfgCoexistence, "disableClaudeAutoMemory": cfgDisableClaudeAuto, "dream": dreamObj]
        if embeddingChanged {
            if cfgEmbedMode == "off" {
                let savedProvider = baseEmbProvider == "local" ? "local" : "custom"
                body["embedding"] = ["enabled": false, "provider": savedProvider]
            } else if cfgEmbedMode == "local" {
                body["embedding"] = ["enabled": true, "provider": "local", "localModel": lm.isEmpty ? "embeddinggemma-300m" : lm, "preferredHost": prefHostTrim]
            } else {
                var embedObj: [String: Any] = ["enabled": true, "provider": "custom", "baseUrl": baseUrlTrim, "model": modelTrim]
                if cfgEmbedApiKeyTouched && !keyTrimmed.isEmpty { embedObj["apiKey"] = keyTrimmed }
                body["embedding"] = embedObj
            }
        }
        do {
            try await hub.saveMemoryConfig(body)
            cfgTouched = false
            cfgEmbedApiKey = ""
            cfgEmbedApiKeyTouched = false
            syncMemoryConfig()
            await loadStatus()
            saved = hub.t("memConfigSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    func importMagpie(mode: String, key: String) {
        run(key, "opFailed") {
            let resp = try await hub.importMemoryFromMagpie(mode: mode)
            await reloadAll()
            return hub.t("memImportDone", ["imported": resp.imported ?? 0, "skipped": resp.skipped ?? 0])
        }
    }
}

struct SettingsHostLocalEmbedSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var peerId: String? = nil
    var targetHostId: String = ""
    var hostName: String = ""
    var disabled: Bool = false
    var hostSettings: HostSettingsResponse? = nil
    var onHostSettingsUpdated: ((HostSettingsResponse) -> Void)? = nil
    @Binding var saved: String
    @Binding var error: String
    @Binding var confirm: ConfirmItem?

    @State private var localStatus: LocalEmbedStatus? = nil
    @State private var idleSecText = "300"
    @State private var mirrorUrlText = ""
    @State private var prefsDirty = false
    @State private var savingPrefs = false
    @State private var busy = ""

    private var isSelfHost: Bool {
        (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var resolvedHostId: String {
        let tid = targetHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !tid.isEmpty { return tid }
        if let pid = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !pid.isEmpty { return pid }
        return (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var isPrimaryEmbedHost: Bool {
        let pref = (hub.settings?.memory?.embedding?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return !resolvedHostId.isEmpty && pref == resolvedHostId
    }

    private var effectiveStatus: LocalEmbedStatus? {
        localStatus ?? (isSelfHost ? hub.localEmbedStatus : nil)
    }

    var body: some View {
        Section {
            Text(hub.t("memLocalHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if !resolvedHostId.isEmpty {
                HStack(spacing: 8) {
                    if isPrimaryEmbedHost {
                        Tag(text: hub.t("memEmbedPrimaryHostBadge"), bg: p.sage, fg: p.sageInk)
                    } else {
                        Button { setAsPrimaryEmbedHost() } label: {
                            HubLoadingLabel(loading: busy == "primary") { Text(hub.t("memEmbedSetPrimaryHostBtn")) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(disabled || !busy.isEmpty)
                    }
                    Spacer(minLength: 4)
                }
            }

            if let st = effectiveStatus {
                let runtimeReady = st.runtimeInstalled == true
                let isRunning = st.running == true
                HStack(alignment: .center, spacing: 8) {
                    FlowLayout(spacing: 6) {
                        Tag(text: hub.t(runtimeReady ? "memLocalRuntimeReady" : "memLocalRuntimeMissing"), bg: runtimeReady ? p.sage : p.s1, fg: runtimeReady ? p.sageInk : .secondary)
                        Tag(text: hub.t(isRunning ? "memLocalRunning" : "memLocalIdle"), bg: isRunning ? p.sage : p.s1, fg: isRunning ? p.sageInk : .secondary)
                    }
                    if isRunning {
                        Spacer(minLength: 4)
                        Button { stopServer() } label: {
                            HubLoadingLabel(loading: busy == "stop") { Text(hub.t("memLocalUnload")) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || !busy.isEmpty)
                    }
                }
                if st.supported != true {
                    Text(hub.t("memLocalUnsupported"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.busyInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let installErr = st.install?.error?.trimmingCharacters(in: .whitespacesAndNewlines), !installErr.isEmpty {
                    Text(installErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.danger)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let models = st.models, !models.isEmpty {
                    ForEach(models) { model in
                        modelRow(model, status: st)
                    }
                }
            } else {
                ProgressView().controlSize(platformInlineProgressControlSize)
            }

            HubInlineField(label: hub.t("memLocalIdleSec")) {
                TextField(
                    hub.t("memLocalIdleSec"),
                    text: Binding(
                        get: { idleSecText },
                        set: { idleSecText = $0; prefsDirty = true }
                    ),
                    prompt: Text(hub.t("memLocalIdleSecPh"))
                )
                .monoInput()
                .numberPadKeyboard()
                .disabled(disabled)
            }
            HubFormField(label: hub.t("memLocalMirrorUrl")) {
                TextField(
                    hub.t("memLocalMirrorUrl"),
                    text: Binding(
                        get: { mirrorUrlText },
                        set: { mirrorUrlText = $0; prefsDirty = true }
                    ),
                    prompt: Text(hub.t("memLocalMirrorUrlPh"))
                )
                .monoInput()
                .urlKeyboard()
                .disabled(disabled)
            }
            HStack {
                Spacer()
                Button {
                    Task { await saveHostEmbedPrefs() }
                } label: {
                    HubLoadingLabel(loading: savingPrefs) { Text(hub.t("save")) }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: disabled || !prefsDirty || savingPrefs)
                .controlSize(platformControlSize)
                .disabled(disabled || !prefsDirty || savingPrefs)
            }
        } header: {
            Text(hub.t("memEmbedDeviceSection"))
        } footer: {
            Text(hub.t("memEmbedDeviceHint"))
        }
        .task(id: "\(hub.isConnected)|\(peerId ?? "self")|\(disabled)") {
            guard hub.isConnected, !disabled else { return }
            syncFromHostSettings()
            await reloadStatus()
        }
        .task(id: "poll-embed|\(peerId ?? "self")|\(effectiveStatus?.install?.active == true)") {
            guard hub.isConnected, !disabled, effectiveStatus?.install?.active == true else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(1200))
                if Task.isCancelled { break }
                await reloadStatus()
                if effectiveStatus?.install?.active != true { break }
            }
        }
        .onChange(of: hostSettings) { _, _ in
            if !prefsDirty { syncFromHostSettings() }
        }
    }

    @ViewBuilder
    private func modelRow(_ model: LocalEmbedModelInfo, status: LocalEmbedStatus) -> some View {
        let inst = status.install
        let isInstallingThis = inst?.active == true && inst?.modelId == model.id
        let anyInstalling = inst?.active == true
        let isInstalled = model.installed == true
        let isLocalReady = isInstalled && status.runtimeInstalled == true
        let canInstall = ((status.supported == true) || (status.runtimeInstalled == true)) && !disabled
        let meta = formatModelMeta(model)
        let installKey = "install:\(model.id)"
        let uninstallKey = "uninstall:\(model.id)"

        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(model.displayName).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text)
                FlowLayout(spacing: 6) {
                    if model.recommended == true { Tag(text: hub.t("memLocalRecommended"), bg: p.s2, fg: p.text2) }
                    if model.active == true { Tag(text: hub.t("memSemanticOn"), bg: p.sage, fg: p.sageInk) }
                    if isLocalReady {
                        let label = hostName.isEmpty ? hub.selfDeviceDisplayName : hostName
                        if !label.isEmpty {
                            Tag(text: hub.t("memEmbedInstalledOn", ["devices": label]), bg: p.s2, fg: p.text2)
                        }
                    }
                }
                if !meta.isEmpty { Text(meta).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute) }
            }
            if isInstallingThis, let inst {
                let done = max(Int64(0), inst.bytesDone ?? 0)
                let total = max(Int64(0), inst.bytesTotal ?? 0)
                let stage = (inst.stage ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                        Text(stageLabel(stage)).font(AppFont.font(.caption)).foregroundStyle(p.text2)
                        Spacer(minLength: 4)
                        if total > 0 {
                            Text("\(formatByteSize(done)) / \(formatByteSize(total))").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute)
                        }
                    }
                    if total > 0 {
                        ProgressView(value: Double(min(done, total)), total: Double(total)).tint(p.accent)
                    }
                    Button { cancelInstall() } label: {
                        HubLoadingLabel(loading: busy == "cancel") { Text(hub.t("cancel")) }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || busy == "cancel")
                }
            } else {
                FlowLayout(spacing: 8) {
                    if !isLocalReady {
                        Button { installModel(model.id) } label: {
                            HubLoadingLabel(loading: busy == installKey) { Text(hub.t("memEmbedDownloadLocal")) }
                        }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !canInstall || anyInstalling || !busy.isEmpty)
                        .controlSize(platformControlSize)
                        .disabled(!canInstall || anyInstalling || !busy.isEmpty)
                    }
                    if isInstalled {
                        Button(role: .destructive) { confirmUninstall(model) } label: {
                            HubLoadingLabel(loading: busy == uninstallKey) { Text(hub.t("memEmbedRemoveLocal")) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || anyInstalling || !busy.isEmpty)
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }

    private func syncFromHostSettings() {
        let idle = hostSettings?.effectiveEmbedIdleTimeoutSec ?? effectiveStatus?.idleTimeoutSec ?? hub.settings?.memory?.embedding?.idleTimeoutSec ?? 300
        idleSecText = "\(idle > 0 ? idle : 300)"
        mirrorUrlText = hostSettings?.effectiveEmbedMirrorUrl ?? hub.settings?.memory?.embedding?.mirrorUrl ?? ""
        prefsDirty = false
    }

    private func reloadStatus() async {
        if let st = try? await hub.fetchLocalEmbedStatus(peerId: peerId) {
            localStatus = st
        }
    }

    private func saveHostEmbedPrefs() async {
        hubDismissKeyboard()
        savingPrefs = true
        error = ""
        saved = ""
        defer { savingPrefs = false }
        let idleVal = Int(idleSecText.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 300
        let mirror = mirrorUrlText.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            let patch = HostSettingsPatch(localEmbed: HostLocalEmbedSettings(idleTimeoutSec: max(0, idleVal), mirrorUrl: mirror))
            let updated = try await hub.patchHostSettings(peerId: peerId, patch)
            onHostSettingsUpdated?(updated)
            prefsDirty = false
            saved = hub.t("nodeSettingsSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func setAsPrimaryEmbedHost() {
        let hostId = resolvedHostId
        guard !hostId.isEmpty else { return }
        busy = "primary"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let modelId = (hub.settings?.memory?.embedding?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                try await hub.saveMemoryConfig([
                    "embedding": [
                        "enabled": true,
                        "provider": "local",
                        "localModel": modelId.isEmpty ? "embeddinggemma-300m" : modelId,
                        "preferredHost": hostId,
                    ]
                ])
                saved = hub.t("modelHostPrimarySaved")
            } catch {
                self.error = errText(error, hub.t("saveFailed"))
            }
        }
    }

    private func installModel(_ modelId: String) {
        let mirror = mirrorUrlText.trimmingCharacters(in: .whitespacesAndNewlines)
        busy = "install:\(modelId)"
        error = ""
        Task {
            defer { busy = "" }
            do {
                localStatus = try await hub.installLocalEmbed(modelId: modelId, mirrorUrl: mirror, activate: false, peerId: peerId)
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func cancelInstall() {
        busy = "cancel"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let res = try await hub.cancelLocalEmbedInstall(peerId: peerId)
                if let st = res.status { localStatus = st }
                saved = hub.t("memLocalInstallCancelled")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func stopServer() {
        busy = "stop"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let res = try await hub.stopLocalEmbedServer(peerId: peerId)
                if let st = res.status { localStatus = st }
                saved = hub.t("memLocalUnloaded")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func confirmUninstall(_ model: LocalEmbedModelInfo) {
        confirm = ConfirmItem(
            title: hub.t("memLocalUninstallTitle"),
            message: hub.t("memEmbedRemoveLocalUnused", ["name": model.displayName]),
            destructive: true
        ) {
            busy = "uninstall:\(model.id)"
            defer { busy = "" }
            do {
                localStatus = try await hub.uninstallLocalEmbed(modelId: model.id, removeRuntime: false, peerId: peerId)
                saved = hub.t("memLocalUninstalled")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func stageLabel(_ stage: String) -> String {
        switch stage {
        case "runtime": return hub.t("memLocalStageRuntime")
        case "extracting": return hub.t("memLocalStageExtracting")
        case "model": return hub.t("memLocalStageModel")
        case "verifying": return hub.t("memLocalStageVerifying")
        case "indexing": return hub.t("memLocalStageIndexing")
        default: return hub.t("memLocalStageInstalling")
        }
    }

    private func formatModelMeta(_ model: LocalEmbedModelInfo) -> String {
        var parts: [String] = []
        if let bytes = model.sizeBytes, bytes > 0 {
            let mb = Int((Double(bytes) / 1_048_576.0).rounded())
            parts.append("~\(mb) MB")
        }
        if let dims = model.dims, dims > 0 { parts.append("\(dims)d") }
        if let ctx = model.contextLen, ctx > 0 {
            parts.append(ctx >= 1024 && ctx % 1024 == 0 ? "\(ctx / 1024)K" : "\(ctx)")
        }
        return parts.joined(separator: " · ")
    }

    private func formatByteSize(_ bytes: Int64) -> String {
        let clamped = max(Int64(0), bytes)
        if clamped < 1_048_576 {
            let kb = max(Int64(1), (clamped + 512) / 1024)
            return clamped == 0 ? "0 MB" : "\(kb) KB"
        }
        let mb = Double(clamped) / 1_048_576.0
        return mb < 100 ? String(format: "%.1f MB", mb) : String(format: "%.0f MB", mb)
    }
}

struct SettingsHostLocalASRSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var peerId: String? = nil
    var targetHostId: String = ""
    var hostName: String = ""
    var disabled: Bool = false
    var hostSettings: HostSettingsResponse? = nil
    var onHostSettingsUpdated: ((HostSettingsResponse) -> Void)? = nil
    @Binding var saved: String
    @Binding var error: String
    @Binding var confirm: ConfirmItem?

    @State private var localStatus: LocalASRStatus? = nil
    @State private var idleSecText = "300"
    @State private var mirrorUrlText = ""
    @State private var customEnabled = false
    @State private var customBaseUrlText = ""
    @State private var customModelText = ""
    @State private var customApiKeyText = ""
    @State private var clearCustomApiKey = false
    @State private var testingCustom = false
    @State private var customTestOk: Bool? = nil
    @State private var customTestMessage = ""
    @State private var prefsDirty = false
    @State private var savingPrefs = false
    @State private var busy = ""

    private var resolvedHostId: String {
        let tid = targetHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !tid.isEmpty { return tid }
        if let pid = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !pid.isEmpty { return pid }
        return (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var isPrimaryASRHost: Bool {
        let pref = (hub.settings?.voiceAsr?.preferredHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return !resolvedHostId.isEmpty && pref == resolvedHostId
    }

    var body: some View {
        Section {
            Text(hub.t("voiceLocalAsrHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if !resolvedHostId.isEmpty {
                HStack(spacing: 8) {
                    if isPrimaryASRHost {
                        Tag(text: hub.t("voiceAsrPrimaryHostBadge"), bg: p.sage, fg: p.sageInk)
                    } else {
                        Button { setAsPrimaryASRHost() } label: {
                            HubLoadingLabel(loading: busy == "primary") { Text(hub.t("voiceAsrSetPrimaryHostBtn")) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(disabled || !busy.isEmpty)
                    }
                    Spacer(minLength: 4)
                }
            }

            if let st = localStatus {
                let runtimeReady = st.runtimeInstalled == true
                let isRunning = st.running == true
                HStack(alignment: .center, spacing: 8) {
                    FlowLayout(spacing: 6) {
                        Tag(text: hub.t(runtimeReady ? "voiceLocalAsrRuntimeReady" : "voiceLocalAsrRuntimeMissing"), bg: runtimeReady ? p.sage : p.s1, fg: runtimeReady ? p.sageInk : .secondary)
                        Tag(text: hub.t(isRunning ? "memLocalRunning" : "memLocalIdle"), bg: isRunning ? p.sage : p.s1, fg: isRunning ? p.sageInk : .secondary)
                    }
                    if isRunning {
                        Spacer(minLength: 4)
                        Button { stopServer() } label: {
                            HubLoadingLabel(loading: busy == "stop") { Text(hub.t("memLocalUnload")) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || !busy.isEmpty)
                    }
                }
                if st.supported != true {
                    Text(hub.t("memLocalUnsupported"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.busyInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let installErr = st.install?.error?.trimmingCharacters(in: .whitespacesAndNewlines), !installErr.isEmpty {
                    Text(installErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.danger)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let models = st.models, !models.isEmpty {
                    ForEach(models) { model in
                        asrModelRow(model, status: st)
                    }
                }
            } else {
                ProgressView().controlSize(platformInlineProgressControlSize)
            }

            HubInlineField(label: hub.t("memLocalIdleSec")) {
                TextField(
                    hub.t("memLocalIdleSec"),
                    text: Binding(
                        get: { idleSecText },
                        set: { idleSecText = $0; prefsDirty = true }
                    ),
                    prompt: Text(hub.t("memLocalIdleSecPh"))
                )
                .monoInput()
                .numberPadKeyboard()
                .disabled(disabled)
            }
            HubFormField(label: hub.t("memLocalMirrorUrl")) {
                TextField(
                    hub.t("memLocalMirrorUrl"),
                    text: Binding(
                        get: { mirrorUrlText },
                        set: { mirrorUrlText = $0; prefsDirty = true }
                    ),
                    prompt: Text(hub.t("memLocalMirrorUrlPh"))
                )
                .monoInput()
                .urlKeyboard()
                .disabled(disabled)
            }
            Divider()
            VStack(alignment: .leading, spacing: 2) {
                Text(hub.t("hostLocalAsrCustomTitle"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                Text(hub.t("hostLocalAsrCustomDesc"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Toggle(hub.t("hostLocalAsrEnableToggle"), isOn: Binding(
                get: { customEnabled },
                set: { customEnabled = $0; prefsDirty = true; customTestOk = nil; customTestMessage = "" }
            ))
            .toggleStyle(.switch)
            .tint(p.sageInk)
            .controlSize(platformSwitchControlSize)
            .disabled(disabled)
            HubFormField(label: hub.t("voiceAsrBaseUrl")) {
                TextField(
                    hub.t("voiceAsrBaseUrl"),
                    text: Binding(
                        get: { customBaseUrlText },
                        set: { customBaseUrlText = $0; prefsDirty = true; customTestOk = nil; customTestMessage = "" }
                    ),
                    prompt: Text(hub.t("hostLocalAsrBaseUrlPh"))
                )
                .monoInput()
                .urlKeyboard()
                .disabled(disabled)
            }
            HubFormField(label: hub.t("voiceAsrModel")) {
                TextField(
                    hub.t("voiceAsrModel"),
                    text: Binding(
                        get: { customModelText },
                        set: { customModelText = $0; prefsDirty = true; customTestOk = nil; customTestMessage = "" }
                    ),
                    prompt: Text(hub.t("hostLocalAsrModelPh"))
                )
                .monoInput()
                .disabled(disabled)
            }
            HubFormField(label: hub.t("voiceAsrApiKey")) {
                HStack(spacing: 8) {
                    SecureField(
                        hub.t("voiceAsrApiKey"),
                        text: Binding(
                            get: { customApiKeyText },
                            set: { customApiKeyText = $0; clearCustomApiKey = false; prefsDirty = true; customTestOk = nil; customTestMessage = "" }
                        ),
                        prompt: Text((hostSettings?.localAsr?.hasApiKey == true && !clearCustomApiKey) ? hub.t("voiceAsrApiKeySetPh") : hub.t("hostLocalAsrApiKeyPh"))
                    )
                    .monoInput()
                    .disabled(disabled)
                    if hostSettings?.localAsr?.hasApiKey == true && !clearCustomApiKey {
                        Button(hub.t("bgModelApiKeyClear")) {
                            customApiKeyText = ""
                            clearCustomApiKey = true
                            prefsDirty = true
                            customTestOk = nil
                            customTestMessage = ""
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(disabled)
                    }
                }
            }
            if !customTestMessage.isEmpty {
                Text(customTestMessage)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(customTestOk == true ? p.sageInk : p.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Button {
                    Task { await testHostCustomAsr() }
                } label: {
                    HubLoadingLabel(loading: testingCustom) { Text(hub.t("hostLocalAsrTestBtn")) }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(disabled || testingCustom || (customBaseUrlText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && (hostSettings?.localAsr?.baseUrl ?? "").isEmpty))
                Spacer()
                Button {
                    Task { await saveHostAsrPrefs() }
                } label: {
                    HubLoadingLabel(loading: savingPrefs) { Text(hub.t("save")) }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: disabled || !prefsDirty || savingPrefs)
                .controlSize(platformControlSize)
                .disabled(disabled || !prefsDirty || savingPrefs)
            }
        } header: {
            Text(hub.t("voiceLocalAsrDeviceSection"))
        } footer: {
            Text(hub.t("voiceLocalAsrDeviceHint"))
        }
        .task(id: "\(hub.isConnected)|\(peerId ?? "self")|\(disabled)") {
            guard hub.isConnected, !disabled else { return }
            syncFromHostSettings()
            await reloadStatus()
        }
        .task(id: "poll-asr|\(peerId ?? "self")|\(localStatus?.install?.active == true)") {
            guard hub.isConnected, !disabled, localStatus?.install?.active == true else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(1200))
                if Task.isCancelled { break }
                await reloadStatus()
                if localStatus?.install?.active != true { break }
            }
        }
        .onChange(of: hostSettings) { _, _ in
            if !prefsDirty { syncFromHostSettings() }
        }
    }

    @ViewBuilder
    private func asrModelRow(_ model: LocalASRModelInfo, status: LocalASRStatus) -> some View {
        let inst = status.install
        let isInstallingThis = inst?.active == true && inst?.modelId == model.id
        let anyInstalling = inst?.active == true
        let isInstalled = model.installed == true
        let isLocalReady = isInstalled && status.runtimeInstalled == true
        let canInstall = ((status.supported == true) || (status.runtimeInstalled == true)) && !disabled
        let installKey = "install:\(model.id)"
        let useKey = "use:\(model.id)"
        let uninstallKey = "uninstall:\(model.id)"
        let sizeLabel: String = {
            guard let bytes = model.sizeBytes, bytes > 0 else { return "" }
            let mb = Int((Double(bytes) / 1_048_576.0).rounded())
            return "~\(mb) MB"
        }()

        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(model.displayName).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text)
                FlowLayout(spacing: 6) {
                    if model.recommended == true { Tag(text: hub.t("memLocalRecommended"), bg: p.s2, fg: p.text2) }
                    if model.active == true { Tag(text: hub.t("memSemanticOn"), bg: p.sage, fg: p.sageInk) }
                    if isLocalReady {
                        let label = hostName.isEmpty ? hub.selfDeviceDisplayName : hostName
                        if !label.isEmpty {
                            Tag(text: hub.t("memEmbedInstalledOn", ["devices": label]), bg: p.s2, fg: p.text2)
                        }
                    }
                }
                if !sizeLabel.isEmpty { Text(sizeLabel).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute) }
            }
            if isInstallingThis, let inst {
                let done = max(Int64(0), inst.bytesDone ?? 0)
                let total = max(Int64(0), inst.bytesTotal ?? 0)
                let stage = (inst.stage ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                        Text(asrStageLabel(stage)).font(AppFont.font(.caption)).foregroundStyle(p.text2)
                        Spacer(minLength: 4)
                        if total > 0 {
                            Text("\(formatAsrByteSize(done)) / \(formatAsrByteSize(total))").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute)
                        }
                    }
                    if total > 0 {
                        ProgressView(value: Double(min(done, total)), total: Double(total)).tint(p.accent)
                    }
                    Button { cancelInstall() } label: {
                        HubLoadingLabel(loading: busy == "cancel") { Text(hub.t("cancel")) }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || busy == "cancel")
                }
            } else {
                FlowLayout(spacing: 8) {
                    if !isLocalReady {
                        Button { installModel(model.id) } label: {
                            HubLoadingLabel(loading: busy == installKey) { Text(hub.t("memEmbedDownloadLocal")) }
                        }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !canInstall || anyInstalling || !busy.isEmpty)
                        .controlSize(platformControlSize)
                        .disabled(!canInstall || anyInstalling || !busy.isEmpty)
                    } else if model.active != true {
                        Button { activateModel(model.id) } label: {
                            HubLoadingLabel(loading: busy == useKey) { Text(hub.t("memLocalUse")) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || anyInstalling || !busy.isEmpty)
                    }
                    if isInstalled {
                        Button(role: .destructive) { confirmUninstall(model) } label: {
                            HubLoadingLabel(loading: busy == uninstallKey) { Text(hub.t("memEmbedRemoveLocal")) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(disabled || anyInstalling || !busy.isEmpty)
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }

    private func syncFromHostSettings() {
        let idle = hostSettings?.effectiveAsrIdleTimeoutSec ?? localStatus?.idleTimeoutSec ?? hub.settings?.voiceAsr?.idleTimeoutSec ?? 300
        idleSecText = "\(idle > 0 ? idle : 300)"
        mirrorUrlText = hostSettings?.effectiveAsrMirrorUrl ?? hub.settings?.voiceAsr?.mirrorUrl ?? ""
        customEnabled = hostSettings?.localAsr?.enabled == true
        customBaseUrlText = hostSettings?.localAsr?.baseUrl ?? ""
        customModelText = hostSettings?.localAsr?.model ?? ""
        customApiKeyText = ""
        clearCustomApiKey = false
        customTestOk = nil
        customTestMessage = ""
        prefsDirty = false
    }

    private func reloadStatus() async {
        if let st = try? await hub.fetchLocalASRStatus(peerId: peerId) {
            localStatus = st
        }
    }

    private func saveHostAsrPrefs() async {
        hubDismissKeyboard()
        savingPrefs = true
        error = ""
        saved = ""
        defer { savingPrefs = false }
        let idleVal = Int(idleSecText.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 300
        let mirror = mirrorUrlText.trimmingCharacters(in: .whitespacesAndNewlines)
        let localAsrPatch = HostLocalASRSettings(
            enabled: customEnabled,
            baseUrl: customBaseUrlText.trimmingCharacters(in: .whitespacesAndNewlines),
            model: customModelText.trimmingCharacters(in: .whitespacesAndNewlines),
            apiKey: (!clearCustomApiKey && !customApiKeyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) ? customApiKeyText.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            clearApiKey: clearCustomApiKey ? true : nil,
            idleTimeoutSec: max(0, idleVal),
            mirrorUrl: mirror
        )
        do {
            let patch = HostSettingsPatch(
                localAsr: localAsrPatch,
                localAsrPrefs: HostLocalASRSettings(idleTimeoutSec: max(0, idleVal), mirrorUrl: mirror)
            )
            let updated = try await hub.patchHostSettings(peerId: peerId, patch)
            onHostSettingsUpdated?(updated)
            customApiKeyText = ""
            clearCustomApiKey = false
            prefsDirty = false
            saved = hub.t("nodeSettingsSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func testHostCustomAsr() async {
        hubDismissKeyboard()
        testingCustom = true
        customTestOk = nil
        customTestMessage = ""
        error = ""
        defer { testingCustom = false }
        var body: [String: Any] = [
            "hostLocal": true,
            "baseUrl": customBaseUrlText.trimmingCharacters(in: .whitespacesAndNewlines),
            "model": customModelText.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        if clearCustomApiKey {
            body["clearApiKey"] = true
        } else if !customApiKeyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            body["apiKey"] = customApiKeyText.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        do {
            let res = try await hub.testVoiceASR(body, peerId: peerId)
            customTestOk = res.ok
            if res.ok {
                let ms = res.latencyMs.map { " (\($0) ms)" } ?? ""
                customTestMessage = "\(hub.t("voiceAsrTestOk"))\(ms)"
            } else {
                customTestMessage = (res.error?.isEmpty == false ? res.error! : hub.t("voiceAsrTestFailed"))
            }
        } catch {
            customTestOk = false
            customTestMessage = errText(error, hub.t("voiceAsrTestFailed"))
        }
    }

    private func setAsPrimaryASRHost() {
        let hostId = resolvedHostId
        guard !hostId.isEmpty else { return }
        busy = "primary"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let modelId = (hub.settings?.voiceAsr?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                _ = try await hub.updateVoiceASR([
                    "provider": "local",
                    "localModel": modelId.isEmpty ? "whisper-large-v3-turbo-q5" : modelId,
                    "preferredHost": hostId,
                ])
                saved = hub.t("modelHostPrimarySaved")
            } catch {
                self.error = errText(error, hub.t("saveFailed"))
            }
        }
    }

    private func activateModel(_ modelId: String) {
        busy = "use:\(modelId)"
        error = ""
        Task {
            defer { busy = "" }
            do {
                var body: [String: Any] = ["provider": "local", "localModel": modelId]
                if !resolvedHostId.isEmpty { body["preferredHost"] = resolvedHostId }
                _ = try await hub.updateVoiceASR(body)
                await reloadStatus()
                saved = hub.t("voiceLocalAsrEnabledToast")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func installModel(_ modelId: String) {
        let mirror = mirrorUrlText.trimmingCharacters(in: .whitespacesAndNewlines)
        busy = "install:\(modelId)"
        error = ""
        Task {
            defer { busy = "" }
            do {
                localStatus = try await hub.installLocalASR(modelId: modelId, mirrorUrl: mirror, activate: true, peerId: peerId)
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func cancelInstall() {
        busy = "cancel"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let res = try await hub.cancelLocalASRInstall(peerId: peerId)
                if let st = res.status { localStatus = st }
                saved = hub.t("memLocalInstallCancelled")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func stopServer() {
        busy = "stop"
        error = ""
        Task {
            defer { busy = "" }
            do {
                let res = try await hub.stopLocalASRServer(peerId: peerId)
                if let st = res.status { localStatus = st }
                saved = hub.t("memLocalUnloaded")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func confirmUninstall(_ model: LocalASRModelInfo) {
        confirm = ConfirmItem(
            title: hub.t("voiceLocalAsrUninstallTitle"),
            message: hub.t("memEmbedRemoveLocalUnused", ["name": model.displayName]),
            destructive: true
        ) {
            busy = "uninstall:\(model.id)"
            defer { busy = "" }
            do {
                localStatus = try await hub.uninstallLocalASR(modelId: model.id, removeRuntime: false, peerId: peerId)
                saved = hub.t("memLocalUninstalled")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func asrStageLabel(_ stage: String) -> String {
        switch stage {
        case "runtime": return hub.t("memLocalStageRuntime")
        case "extracting": return hub.t("memLocalStageExtracting")
        case "model": return hub.t("memLocalStageModel")
        case "verifying": return hub.t("memLocalStageVerifying")
        default: return hub.t("memLocalStageInstalling")
        }
    }

    private func formatAsrByteSize(_ bytes: Int64) -> String {
        let clamped = max(Int64(0), bytes)
        if clamped < 1_048_576 {
            let kb = max(Int64(1), (clamped + 512) / 1024)
            return clamped == 0 ? "0 MB" : "\(kb) KB"
        }
        let mb = Double(clamped) / 1_048_576.0
        return mb < 100 ? String(format: "%.1f MB", mb) : String(format: "%.0f MB", mb)
    }
}
