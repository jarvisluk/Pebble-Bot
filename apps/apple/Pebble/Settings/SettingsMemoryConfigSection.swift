import SwiftUI

extension SettingsMemoryTab {
    private var semanticBadgeText: String {
        guard let sem = effectiveSemantic else {
            return hub.t("memSemanticOff")
        }
        if sem.isWaitingForProvider {
            return hub.t("memSemanticWaiting")
        }
        guard sem.isEffectiveReady else {
            return hub.t("memSemanticOff")
        }
        if (sem.provider ?? "").lowercased() == "local" {
            if let peer = sem.routePeerName, !peer.isEmpty, sem.routeIsLocal != true {
                return hub.t("memSemanticOnPeer", ["peer": peer])
            }
            if sem.routeIsLocal == true {
                return hub.t("memSemanticOnLocal")
            }
        }
        return hub.t("memSemanticOn")
    }

    var settingsMaintenanceSection: some View {
        let semActive = effectiveSemantic?.isEffectiveReady == true
        let semWaiting = effectiveSemantic?.isWaitingForProvider == true
        return Section {
            VStack(alignment: .leading, spacing: 6) {
                FlowLayout(spacing: 6) {
                    Tag(text: hub.t("memBackendPebble"), bg: p.sage, fg: p.sageInk)
                    Tag(
                        text: semanticBadgeText,
                        bg: semActive ? p.sage : (semWaiting ? p.busy.opacity(0.16) : p.s1),
                        fg: semActive ? p.sageInk : (semWaiting ? p.busyInk : .secondary)
                    )
                    if let docs = memStatus?.docCount, let chunks = memStatus?.chunkCount {
                        Tag(
                            text: hub.t("memStatsSummary", ["docs": docs, "chunks": chunks]),
                            bg: p.s1,
                            fg: p.text2
                        )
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

            Toggle(hub.t("memDreamEnabled"), isOn: cfgBinding($cfgDreamEnabled))
                .tint(p.sageInk)

            if cfgDreamEnabled {
                HubInlineField(label: hub.t("memDreamDailyAt")) {
                    TextField(hub.t("memDreamDailyAt"), text: cfgBinding($cfgDreamDailyAt), prompt: Text(hub.t("memDreamDailyAtPh")))
                        .monoInput()
                }
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("bgModelSection"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                        let effLabel = (hub.settings?.backgroundModel?.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        Text(effLabel.isEmpty ? hub.t("bgModelNotConfigured") : effLabel)
                            .font(AppFont.font(.secondary, design: effLabel.isEmpty ? .default : .monospaced))
                            .foregroundStyle(effLabel.isEmpty ? p.mute : p.text)
                            .lineLimit(2)
                    }
                    Spacer(minLength: 8)
                    Button(hub.t("bgModelOpenModelsSettings")) {
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                HubInlineField(label: hub.t("memDreamMinMsgs")) {
                    TextField(hub.t("memDreamMinMsgs"), text: cfgBinding($cfgDreamMinMsgs), prompt: Text(hub.t("memDreamMinMsgsPh")))
                        .monoInput()
                        .numberPadKeyboard()
                }
            }

            DisclosureGroup(hub.t("memEmbeddingTitle"), isExpanded: $embedExpanded) {
                let existingEmbed = (hub.settings?.memory ?? memStatus?.config)?.embedding
                let hasSavedEmbedKey = (existingEmbed?.hasApiKey == true)
                    || !(existingEmbed?.apiKey ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                VStack(alignment: .leading, spacing: 10) {
                    HubSegmentedPicker(
                        selection: cfgBinding($cfgEmbedMode),
                        options: [
                            ("off", hub.t("memEmbedModeOff")),
                            ("local", hub.t("memEmbedModeLocal")),
                            ("custom", hub.t("memEmbedModeCustom")),
                        ]
                    )

                    if cfgEmbedMode == "local" {
                        localEmbedPanel
                    } else if cfgEmbedMode == "custom" {
                        HubFormField(label: hub.t("memEmbeddingBaseUrl")) {
                            TextField(hub.t("memEmbeddingBaseUrl"), text: cfgBinding($cfgEmbedBaseUrl), prompt: Text(hub.t("memEmbeddingBaseUrlPh")))
                                .monoInput()
                                .urlKeyboard()
                                .frame(minHeight: platformMinHitTarget)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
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
                            )
                            .monoInput()
                            .frame(minHeight: platformMinHitTarget)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                        HubFormField(label: hub.t("memEmbeddingModel")) {
                            TextField(hub.t("memEmbeddingModel"), text: cfgBinding($cfgEmbedModel), prompt: Text(hub.t("memEmbeddingModelPh")))
                                .monoInput()
                                .frame(minHeight: platformMinHitTarget)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                    }
                }
                .padding(.top, 8)
            }

            DisclosureGroup(hub.t("memAdvSection"), isExpanded: $advExpanded) {
                VStack(alignment: .leading, spacing: 10) {
                    Toggle(hub.t("memDisableClaudeAuto"), isOn: cfgBinding($cfgDisableClaudeAuto))
                        .tint(p.sageInk)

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
                        )
                        .tint(p.sageInk)
                        Text(hub.t("memDedupExternalHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    let legacyCount = effectiveMagpie?.legacyCount ?? 0
                    if effectiveMagpie?.hasLegacyItems == true || legacyCount > 0 {
                        Rectangle()
                            .fill(p.s2)
                            .frame(height: 0.5)
                        HStack(alignment: .center, spacing: 8) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(hub.t("memLegacyImportLabel"))
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.text2)
                                if legacyCount > 0 {
                                    Text(hub.t("memLegacyImportCount", ["n": legacyCount]))
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Spacer(minLength: 8)
                            Menu {
                                Button(hub.t("memImportBotsOnly")) {
                                    importMagpie(mode: "bots_only", key: "mem:import:bots")
                                }
                                Button(hub.t("memImportAll")) {
                                    importMagpie(mode: "all", key: "mem:import:all")
                                }
                            } label: {
                                HubLoadingLabel(loading: busy.hasPrefix("mem:import:")) {
                                    Text(hub.t("memImportBtn"))
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(!busy.isEmpty)
                        }
                    }
                }
                .padding(.top, 8)
            }

            let chips = FlowLayout(spacing: 8) {
                MemoryChipButton(
                    title: busy == "mem:dream" ? hub.t("memDreamRunning") : hub.t("memDreamRun"),
                    systemImage: "sparkles",
                    disabled: !busy.isEmpty,
                    action: {
                        run("mem:dream", "opFailed") {
                            _ = try await hub.triggerMemoryDream()
                            await reloadAll()
                            return hub.t("memDreamDone")
                        }
                    }
                )
                MemoryChipButton(
                    title: busy == "mem:reindex" ? hub.t("memReindexing") : hub.t("memReindex"),
                    systemImage: "arrow.triangle.2.circlepath",
                    disabled: !busy.isEmpty,
                    action: {
                        run("mem:reindex", "opFailed") {
                            _ = try await hub.triggerMemoryReindex()
                            await reloadAll()
                            return hub.t("memReindexDone")
                        }
                    }
                )
            }
            let saveDisabled = !cfgTouched || !busy.isEmpty || cfgSaving
            let saveBtn = Button {
                Task { _ = await saveMemorySettings() }
            } label: {
                HubLoadingLabel(loading: cfgSaving) { Text(hub.t("save")) }
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground(disabled: saveDisabled)
            .controlSize(platformControlSize)
            .disabled(saveDisabled)

            ViewThatFits(in: .horizontal) {
                HStack(alignment: .center, spacing: 8) {
                    chips
                    Spacer(minLength: 8)
                    saveBtn
                }
                VStack(alignment: .leading, spacing: 8) {
                    chips
                    saveBtn
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        } header: {
            Text(hub.t("memSettingsTitle"))
        }
    }

    @ViewBuilder
    private var localEmbedPanel: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(hub.t("memLocalHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if let localStatus = effectiveLocalEmbed {
                if let models = localStatus.models, !models.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(models) { model in
                            localEmbedModelCard(model, status: localStatus)
                        }
                    }
                }

                if let installErr = localStatus.install?.error?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !installErr.isEmpty {
                    Text(installErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.danger)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Rectangle()
                    .fill(p.s2)
                    .frame(height: 0.5)
                    .padding(.vertical, 2)

                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("memEmbedDeviceSection"))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("memEmbedDeviceHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }

                let runtimeReady = localStatus.runtimeInstalled == true
                let isRunning = localStatus.running == true

                HStack(alignment: .center, spacing: 8) {
                    FlowLayout(spacing: 6) {
                        Tag(
                            text: hub.t(runtimeReady ? "memLocalRuntimeReady" : "memLocalRuntimeMissing"),
                            bg: runtimeReady ? p.sage : p.s1,
                            fg: runtimeReady ? p.sageInk : .secondary
                        )
                        Tag(
                            text: hub.t(isRunning ? "memLocalRunning" : "memLocalIdle"),
                            bg: isRunning ? p.sage : p.s1,
                            fg: isRunning ? p.sageInk : .secondary
                        )
                    }
                    if isRunning {
                        Spacer(minLength: 4)
                        Button {
                            stopLocalEmbed()
                        } label: {
                            HubLoadingLabel(loading: busy == "embed:stop") {
                                Text(hub.t("memLocalUnload"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(!busy.isEmpty)
                    }
                }

                if localStatus.supported != true {
                    Text(hub.t("memLocalUnsupported"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.busyInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                ProgressView().controlSize(platformInlineProgressControlSize)
            }

            HubFormField(label: hub.t("memLocalIdleSec")) {
                TextField(
                    hub.t("memLocalIdleSec"),
                    text: cfgBinding($cfgEmbedIdleSec),
                    prompt: Text(hub.t("memLocalIdleSecPh"))
                )
                .monoInput()
                .numberPadKeyboard()
                .frame(minHeight: platformMinHitTarget)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            HubFormField(label: hub.t("memLocalMirrorUrl")) {
                TextField(
                    hub.t("memLocalMirrorUrl"),
                    text: cfgBinding($cfgEmbedMirrorUrl),
                    prompt: Text(hub.t("memLocalMirrorUrlPh"))
                )
                .monoInput()
                .urlKeyboard()
                .frame(minHeight: platformMinHitTarget)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
        }
    }

    @ViewBuilder
    private func localEmbedModelCard(_ model: LocalEmbedModelInfo, status: LocalEmbedStatus) -> some View {
        let inst = status.install
        let isInstallingThis = inst?.active == true && inst?.modelId == model.id
        let anyInstalling = inst?.active == true
        let isInstalled = model.installed == true
        let isLocalReady = isInstalled && status.runtimeInstalled == true
        let remotePeers = effectiveSemantic?.remotePeers(forModel: model.id) ?? []
        let hasAnyProvider = isLocalReady || !remotePeers.isEmpty
        let isSelected = (effectiveSemantic?.isBuiltinModelSelected(model.id) == true) || (model.active == true)
        let semanticReady = effectiveSemantic?.isEffectiveReady == true
        let routePeer = effectiveSemantic?.routePeerName ?? remotePeers.first?.name ?? ""
        let installedLabels = effectiveSemantic?.installedDeviceLabels(
            forModel: model.id,
            localReady: isLocalReady,
            thisDeviceLabel: hub.t("memEmbedThisDevice")
        ) ?? (isLocalReady ? [hub.t("memEmbedThisDevice")] : [])
        let canInstall = (status.supported == true) || (status.runtimeInstalled == true)
        let meta = formatModelMeta(model)
        let installKey = "embed:install:\(model.id)"
        let useKey = "embed:use:\(model.id)"
        let uninstallKey = "embed:uninstall:\(model.id)"

        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(model.displayName)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .fixedSize(horizontal: false, vertical: true)

                if model.recommended == true || isSelected || !installedLabels.isEmpty {
                    FlowLayout(spacing: 6) {
                        if model.recommended == true {
                            Tag(text: hub.t("memLocalRecommended"), bg: p.s2, fg: p.text2)
                        }
                        if isSelected {
                            if semanticReady {
                                if effectiveSemantic?.routeIsLocal != true && !routePeer.isEmpty {
                                    Tag(text: hub.t("memEmbedActivePeer", ["peer": routePeer]), bg: p.sage, fg: p.sageInk)
                                } else {
                                    Tag(text: hub.t("memEmbedActiveLocal"), bg: p.sage, fg: p.sageInk)
                                }
                            } else {
                                Tag(text: hub.t("memEmbedActiveWaiting"), bg: p.busy.opacity(0.16), fg: p.busyInk)
                            }
                        }
                        if !installedLabels.isEmpty {
                            Tag(
                                text: hub.t("memEmbedInstalledOn", ["devices": installedLabels.joined(separator: ", ")]),
                                bg: p.s2,
                                fg: p.text2
                            )
                        }
                    }
                }

                if !meta.isEmpty {
                    Text(meta)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                }
            }

            if isInstallingThis, let inst {
                let done = max(Int64(0), inst.bytesDone ?? 0)
                let total = max(Int64(0), inst.bytesTotal ?? 0)
                let stage = (inst.stage ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                let showSpinner = total <= 0 || stage == "extracting" || stage == "verifying" || stage == "indexing"

                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .center, spacing: 6) {
                        if showSpinner {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                        }
                        Text(localEmbedStageLabel(stage))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                        Spacer(minLength: 4)
                        if total > 0 {
                            Text("\(formatByteSize(done)) / \(formatByteSize(total))")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                        }
                    }

                    if total > 0 {
                        ProgressView(value: Double(min(done, total)), total: Double(total))
                            .tint(p.accent)
                    }

                    HStack {
                        Button {
                            cancelLocalEmbed()
                        } label: {
                            HubLoadingLabel(loading: busy == "embed:cancel") {
                                Text(hub.t("cancel"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busy == "embed:cancel")
                        Spacer(minLength: 0)
                    }
                }
            } else {
                let installDisabled = !canInstall || anyInstalling || !busy.isEmpty
                let useDisabled = anyInstalling || !busy.isEmpty
                FlowLayout(spacing: 8) {
                    if !isSelected && hasAnyProvider {
                        Button {
                            useLocalEmbed(model.id, modelName: model.displayName)
                        } label: {
                            HubLoadingLabel(loading: busy == useKey) {
                                Text(hub.t("memEmbedEnableBtn"))
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground(disabled: useDisabled)
                        .controlSize(platformControlSize)
                        .disabled(useDisabled)
                    }

                    if !hasAnyProvider {
                        Button {
                            installLocalEmbed(model.id, activate: true)
                        } label: {
                            HubLoadingLabel(loading: busy == installKey) {
                                Text(hub.t(isSelected ? "memEmbedDownloadLocal" : "memLocalInstallEnable"))
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground(disabled: installDisabled)
                        .controlSize(platformControlSize)
                        .disabled(installDisabled)
                    } else if !isLocalReady {
                        Button {
                            installLocalEmbed(model.id, activate: false)
                        } label: {
                            HubLoadingLabel(loading: busy == installKey) {
                                Text(hub.t("memEmbedDownloadLocal"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(installDisabled)
                    }

                    if isInstalled {
                        Button(role: .destructive) {
                            confirmUninstallLocalEmbed(model)
                        } label: {
                            HubLoadingLabel(loading: busy == uninstallKey) {
                                Text(hub.t("memEmbedRemoveLocal"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(anyInstalling || !busy.isEmpty)
                    }
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    private func localEmbedStageLabel(_ stage: String) -> String {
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
        if let dims = model.dims, dims > 0 {
            parts.append("\(dims)d")
        }
        if let ctx = model.contextLen, ctx > 0 {
            if ctx >= 1024 && ctx % 1024 == 0 {
                parts.append("\(ctx / 1024)K")
            } else {
                parts.append("\(ctx)")
            }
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
        if mb < 100 {
            return String(format: "%.1f MB", mb)
        }
        return String(format: "%.0f MB", mb)
    }

    private func installLocalEmbed(_ modelId: String, activate: Bool) {
        let mirror = cfgEmbedMirrorUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        run("embed:install:\(modelId)", "opFailed") {
            _ = try await hub.installLocalEmbed(modelId: modelId, mirrorUrl: mirror, activate: activate)
            return nil
        }
    }

    private func cancelLocalEmbed() {
        run("embed:cancel", "opFailed") {
            _ = try await hub.cancelLocalEmbedInstall()
            return hub.t("memLocalInstallCancelled")
        }
    }

    private func useLocalEmbed(_ modelId: String, modelName: String = "") {
        let idleRaw = cfgEmbedIdleSec.trimmingCharacters(in: .whitespacesAndNewlines)
        let mirror = cfgEmbedMirrorUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        run("embed:use:\(modelId)", "opFailed") {
            var embedObj: [String: Any] = [
                "enabled": true,
                "provider": "local",
                "localModel": modelId,
                "mirrorUrl": mirror,
            ]
            if idleRaw.isEmpty {
                embedObj["idleTimeoutSec"] = 0
            } else if let n = Int(idleRaw) {
                embedObj["idleTimeoutSec"] = n
            }
            try await hub.saveMemoryConfig(["embedding": embedObj])
            cfgEmbedMode = "local"
            cfgEmbedLocalModel = modelId
            await loadStatus()
            syncLocalEmbedPostInstall()
            return hub.t("memEmbedEnabledToast", ["name": modelName.isEmpty ? modelId : modelName])
        }
    }

    private func confirmUninstallLocalEmbed(_ model: LocalEmbedModelInfo) {
        let isSelected = (effectiveSemantic?.isBuiltinModelSelected(model.id) == true) || (model.active == true)
        let remotePeers = effectiveSemantic?.remotePeers(forModel: model.id) ?? []
        let peerNames = remotePeers.map { $0.name.isEmpty ? $0.peerId : $0.name }.joined(separator: ", ")
        let message: String
        if isSelected {
            if !remotePeers.isEmpty {
                message = hub.t("memEmbedRemoveLocalKeepPeer", ["name": model.displayName, "peers": peerNames])
            } else {
                message = hub.t("memEmbedRemoveLocalTurnOff", ["name": model.displayName])
            }
        } else {
            message = hub.t("memEmbedRemoveLocalUnused", ["name": model.displayName])
        }
        confirm = ConfirmItem(
            title: hub.t("memLocalUninstallTitle"),
            message: message
        ) {
            self.error = ""
            self.saved = ""
            self.busy = "embed:uninstall:\(model.id)"
            defer { self.busy = "" }
            do {
                _ = try await hub.uninstallLocalEmbed(modelId: model.id, removeRuntime: false)
                _ = try? await hub.loadSettings()
                await reloadAll()
                self.saved = hub.t("memLocalUninstalled")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }

    private func stopLocalEmbed() {
        run("embed:stop", "opFailed") {
            _ = try await hub.stopLocalEmbedServer()
            return hub.t("memLocalUnloaded")
        }
    }

    func syncLocalEmbedPostInstall() {
        let cfg = hub.settings?.memory ?? memStatus?.config
        if let emb = cfg?.embedding,
           emb.enabled == true,
           (emb.provider ?? "").lowercased() == "local" {
            cfgEmbedMode = "local"
            let lm = (emb.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !lm.isEmpty {
                cfgEmbedLocalModel = lm
            }
            if !hasOtherUnsavedMemoryConfigChanges(against: cfg) {
                cfgTouched = false
            }
        }
    }

    private func hasOtherUnsavedMemoryConfigChanges(against cfg: MemoryConfig?) -> Bool {
        let serverCoexist = (cfg?.coexistence == "isolated") ? "isolated" : "auto"
        if cfgCoexistence != serverCoexist { return true }
        if cfgDisableClaudeAuto != (cfg?.disableClaudeAutoMemory ?? false) { return true }
        if cfgDreamEnabled != (cfg?.dream?.enabled ?? false) { return true }
        let serverDailyAt = (cfg?.dream?.dailyAt ?? "").isEmpty ? "03:00" : (cfg?.dream?.dailyAt ?? "03:00")
        if cfgDreamDailyAt != serverDailyAt { return true }
        let serverMinMsgs = (cfg?.dream?.minNewMessages ?? 0) > 0 ? "\(cfg!.dream!.minNewMessages!)" : ""
        if cfgDreamMinMsgs != serverMinMsgs { return true }
        let serverIdleInt = cfg?.embedding?.idleTimeoutSec ?? effectiveLocalEmbed?.idleTimeoutSec ?? 300
        let serverIdle = "\(serverIdleInt > 0 ? serverIdleInt : 300)"
        if cfgEmbedIdleSec.trimmingCharacters(in: .whitespacesAndNewlines) != serverIdle { return true }
        if cfgEmbedMirrorUrl.trimmingCharacters(in: .whitespacesAndNewlines) != (cfg?.embedding?.mirrorUrl ?? "") { return true }
        if cfgEmbedBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines) != (cfg?.embedding?.baseUrl ?? "") { return true }
        if cfgEmbedModel.trimmingCharacters(in: .whitespacesAndNewlines) != (cfg?.embedding?.model ?? "") { return true }
        if cfgEmbedApiKeyTouched && !cfgEmbedApiKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return true }
        return false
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

    func syncMemoryConfig() {
        guard !cfgTouched else { return }
        let cfg = hub.settings?.memory ?? memStatus?.config
        cfgCoexistence = (cfg?.coexistence == "isolated") ? "isolated" : "auto"
        cfgDisableClaudeAuto = cfg?.disableClaudeAutoMemory ?? false
        cfgDreamEnabled = cfg?.dream?.enabled ?? false
        cfgDreamDailyAt = (cfg?.dream?.dailyAt ?? "").isEmpty ? "03:00" : (cfg?.dream?.dailyAt ?? "03:00")
        if let mins = cfg?.dream?.minNewMessages, mins > 0 {
            cfgDreamMinMsgs = "\(mins)"
        } else {
            cfgDreamMinMsgs = ""
        }
        let emb = cfg?.embedding
        let embedEnabled = emb?.enabled ?? false
        let embedProvider = (emb?.provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !embedEnabled {
            cfgEmbedMode = "off"
        } else if embedProvider == "local" {
            cfgEmbedMode = "local"
        } else {
            cfgEmbedMode = "custom"
        }
        let lm = (emb?.localModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        cfgEmbedLocalModel = lm.isEmpty ? "embeddinggemma-300m" : lm
        let idle = emb?.idleTimeoutSec ?? effectiveLocalEmbed?.idleTimeoutSec ?? 300
        cfgEmbedIdleSec = "\(idle > 0 ? idle : 300)"
        cfgEmbedMirrorUrl = emb?.mirrorUrl ?? ""
        cfgEmbedBaseUrl = emb?.baseUrl ?? ""
        cfgEmbedApiKey = ""
        cfgEmbedApiKeyTouched = false
        cfgEmbedModel = emb?.model ?? ""
        if cfgEmbedMode != "off" || effectiveLocalEmbed?.install?.active == true {
            embedExpanded = true
        }
    }

    func saveMemorySettings() async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        cfgSaving = true
        defer { cfgSaving = false }
        var dreamObj: [String: Any] = [
            "enabled": cfgDreamEnabled,
            "dailyAt": cfgDreamDailyAt.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        if let n = Int(cfgDreamMinMsgs.trimmingCharacters(in: .whitespacesAndNewlines)), n > 0 {
            dreamObj["minNewMessages"] = n
        }
        let existingCfg = hub.settings?.memory ?? memStatus?.config
        let lm = cfgEmbedLocalModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let savedProvider: String = {
            if cfgEmbedMode == "local" { return "local" }
            if cfgEmbedMode == "custom" { return "custom" }
            return (existingCfg?.embedding?.provider ?? "").lowercased() == "local" ? "local" : "custom"
        }()
        var embedObj: [String: Any] = [
            "enabled": cfgEmbedMode != "off",
            "provider": savedProvider,
            "localModel": lm.isEmpty ? "embeddinggemma-300m" : lm,
            "mirrorUrl": cfgEmbedMirrorUrl.trimmingCharacters(in: .whitespacesAndNewlines),
            "baseUrl": cfgEmbedBaseUrl.trimmingCharacters(in: .whitespacesAndNewlines),
            "model": cfgEmbedModel.trimmingCharacters(in: .whitespacesAndNewlines),
        ]
        let idleRaw = cfgEmbedIdleSec.trimmingCharacters(in: .whitespacesAndNewlines)
        if idleRaw.isEmpty {
            embedObj["idleTimeoutSec"] = 0
        } else if let n = Int(idleRaw) {
            embedObj["idleTimeoutSec"] = n
        }
        let keyTrimmed = cfgEmbedApiKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if cfgEmbedApiKeyTouched && !keyTrimmed.isEmpty {
            embedObj["apiKey"] = keyTrimmed
        }
        var body: [String: Any] = [
            "enabled": existingCfg?.enabled ?? true,
            "coexistence": cfgCoexistence,
            "disableClaudeAutoMemory": cfgDisableClaudeAuto,
            "dream": dreamObj,
            "embedding": embedObj,
        ]
        if let maxChars = existingCfg?.snapshotMaxChars, maxChars > 0 {
            body["snapshotMaxChars"] = maxChars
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
