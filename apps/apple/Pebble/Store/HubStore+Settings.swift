import Foundation

extension HubStore {
    func applySettings(_ s: SettingsData) {
        settings = s
        if let m = s.mesh {
            meshStatus = m
        }
        reconcilePinnedBotsFromSettings(s)
    }

    func reconcilePinnedBotsFromSettings(_ s: SettingsData) {
        if pinnedSyncTask != nil || pendingPinnedSync != nil { return }
        let migratedKey = "bothub_pinned_bots_migrated"
        if let ts = s.pinnedBotsUpdatedAt, !ts.isEmpty {
            if !ephemeralPrefs {
                UserDefaults.standard.set(true, forKey: migratedKey)
            }
            let serverPinned = s.pinnedBots ?? []
            if pinnedBotIds != serverPinned {
                pinnedBotIds = serverPinned
                if !ephemeralPrefs {
                    UserDefaults.standard.set(serverPinned, forKey: BotListLayoutState.pinnedDefaultsKey)
                }
            }
            return
        }
        guard !ephemeralPrefs, !bots.isEmpty else { return }
        if UserDefaults.standard.bool(forKey: migratedKey) { return }
        UserDefaults.standard.set(true, forKey: migratedKey)
        let validSet = Set(bots.map(\.id))
        let seed = pinnedBotIds.filter { validSet.contains($0) }
        if !seed.isEmpty {
            syncPinnedBotsToServer(seed)
        }
    }

    func syncPinnedBotsToServer(_ nextPinned: [String]) {
        if pinnedBotIds != nextPinned {
            pinnedBotIds = nextPinned
        }
        if !ephemeralPrefs {
            UserDefaults.standard.set(nextPinned, forKey: BotListLayoutState.pinnedDefaultsKey)
        }
        guard !baseURL.isEmpty else { return }
        pendingPinnedSync = nextPinned
        guard pinnedSyncTask == nil else { return }
        let seq = connSeq
        let runID = UUID()
        pinnedSyncTaskID = runID
        pinnedSyncTask = Task { [weak self] in
            guard let self else { return }
            defer {
                if self.pinnedSyncTaskID == runID {
                    self.pinnedSyncTask = nil
                    self.pinnedSyncTaskID = nil
                }
            }
            while let batch = self.pendingPinnedSync {
                self.pendingPinnedSync = nil
                guard seq == self.connSeq, !self.baseURL.isEmpty, !Task.isCancelled else { break }
                if let updated: SettingsData = try? await self.callAPI("/api/settings", method: "PATCH", body: ["pinnedBots": batch]) {
                    if seq == self.connSeq, self.pendingPinnedSync == nil {
                        self.settings = updated
                        if let m = updated.mesh {
                            self.meshStatus = m
                        }
                        let serverPinned = updated.pinnedBots ?? batch
                        if self.pinnedBotIds != serverPinned {
                            self.pinnedBotIds = serverPinned
                            if !self.ephemeralPrefs {
                                UserDefaults.standard.set(serverPinned, forKey: BotListLayoutState.pinnedDefaultsKey)
                            }
                        }
                    }
                }
            }
        }
    }

    @discardableResult
    func loadSettings(fresh: Bool = false) async throws -> SettingsData {
        let s: SettingsData = try await callAPI(fresh ? "/api/settings?fresh=1" : "/api/settings")
        applySettings(s)
        return s
    }

    @discardableResult
    func refreshMeshStatus() async throws -> MeshStatus {
        let st = try await performAPI { try await $0.fetchMeshStatus() }
        meshStatus = st
        return st
    }

    @discardableResult
    func saveLocalNodePriority(tier: String, weight: Int? = nil) async throws -> SettingsData {
        let normTier = NodePriorityTiers.normalize(tier)
        var nodeBody: [String: Any] = ["priorityTier": normTier]
        if let weight {
            nodeBody["priorityWeight"] = weight
        }
        let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: ["node": nodeBody])
        settings = updated
        if let m = updated.mesh {
            meshStatus = m
        }
        return updated
    }

    @discardableResult
    func updateDesktopSharing(allowPeerView: Bool? = nil, allowPeerControl: Bool? = nil) async throws -> SettingsData {
        var deskBody: [String: Any] = [:]
        if let allowPeerView {
            deskBody["allowPeerView"] = allowPeerView
        }
        if let allowPeerControl {
            deskBody["allowPeerControl"] = allowPeerControl
        }
        let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: ["desktop": deskBody])
        settings = updated
        return updated
    }

    @discardableResult
    func loadModels(_ harness: String, force: Bool = false) async throws -> [String] {
        guard !harness.isEmpty else { return [] }
        if !force, let cached = models[harness], !cached.isEmpty {
            return cached
        }
        if force {
            modelLoadTasks[harness]?.1.cancel()
            modelLoadTasks.removeValue(forKey: harness)
        } else if let existing = modelLoadTasks[harness] {
            return try await existing.1.value
        }
        let token = UUID()
        let task = Task<[String], Error> {
            let d: ModelsResp = try await self.callAPI("/api/models?harness=\(enc(harness))")
            if let names = d.modelNames, !names.isEmpty {
                self.modelNames[harness] = names
            } else if force {
                self.modelNames.removeValue(forKey: harness)
            }
            return d.models ?? []
        }
        modelLoadTasks[harness] = (token, task)
        defer {
            if modelLoadTasks[harness]?.0 == token {
                modelLoadTasks.removeValue(forKey: harness)
            }
        }
        let list = try await task.value
        if !list.isEmpty || force || models[harness] == nil {
            models[harness] = list
        }
        return models[harness] ?? list
    }

    func resetModelsCache() {
        for (_, entry) in modelLoadTasks { entry.1.cancel() }
        modelLoadTasks.removeAll()
        models = [:]
        modelNames = [:]
        groupedModelsCache.removeAll(keepingCapacity: true)
        compactModelDisplayCache.removeAll(keepingCapacity: true)
        modelsGeneration += 1
    }

    func cachedCompactModelDisplay(rawModel: String, harnessId: String, fallback: String) -> (label: String, thinkingLevel: String?) {
        let catalog = models[harnessId]
        let names = modelNames[harnessId]
        let cacheKey = "\(harnessId)|\(rawModel)|\(fallback)"
        if let cached = compactModelDisplayCache[cacheKey] {
            return cached
        }
        let groups: [GroupedModel]?
        if let catalog, !catalog.isEmpty {
            if let existing = groupedModelsCache[harnessId] {
                groups = existing
            } else {
                let computed = groupModelVariants(catalog)
                groupedModelsCache[harnessId] = computed
                groups = computed
            }
        } else {
            groups = nil
        }
        let result = splitCompactModelDisplay(
            rawModel,
            catalogModels: catalog,
            displayNames: names,
            fallback: fallback,
            precomputedGroups: groups
        )
        if compactModelDisplayCache.count >= 128 {
            compactModelDisplayCache.removeAll(keepingCapacity: true)
        }
        compactModelDisplayCache[cacheKey] = result
        return result
    }

    func saveModelsSettings(
        changed: Bool,
        defaultHarness: String? = nil,
        defaultPermissionMode: String? = nil,
        defaultModel: String? = nil,
        defaultModelsPatch: [String: String]? = nil,
        backgroundModel: [String: Any]? = nil,
        botUpdates: [(id: String, harness: String, model: String)]
    ) async throws {
        var needsSettingsReload = false
        if changed {
            var body: [String: Any] = [:]
            if let defaultModel {
                body["defaultModel"] = defaultModel
            }
            if let defaultHarness, !defaultHarness.isEmpty {
                body["defaultHarness"] = defaultHarness
            }
            if let defaultModelsPatch, !defaultModelsPatch.isEmpty {
                body["defaultModelsPatch"] = defaultModelsPatch
            }
            if let defaultPermissionMode, !defaultPermissionMode.isEmpty {
                let normalized = PermissionModes.normalize(defaultPermissionMode)
                body["defaultPermissionMode"] = normalized.isEmpty ? defaultPermissionMode : normalized
            }
            if let backgroundModel, !backgroundModel.isEmpty {
                body["backgroundModel"] = backgroundModel
            }
            if !body.isEmpty {
                let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: body)
                if updated.harnesses != nil || updated.defaultHarness != nil || updated.defaultModel != nil || updated.defaultPermissionMode != nil || updated.backgroundModel != nil {
                    settings = updated
                } else {
                    needsSettingsReload = true
                }
            }
        }
        for u in botUpdates { try await updateBot(u.id, ["harness": u.harness, "model": u.model]) }
        if needsSettingsReload {
            try await loadSettings()
        }
        if !botUpdates.isEmpty || defaultModel != nil || defaultModelsPatch != nil {
            try await refreshBots()
        }
    }

    func saveSessionContext(_ sessionContext: [String: Any]) async throws {
        settings = try await callAPI("/api/settings", method: "PUT", body: ["sessionContext": sessionContext])
    }

    func setDefaultRunningSendMode(_ mode: String) async throws {
        let norm = mode == "queue" ? "queue" : "steer"
        let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["defaultRunningSendMode": norm])
        settings = updated
    }

    func setPrimaryBot(_ botId: String) async throws {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["primaryBotId": trimmed])
        settings = updated
        try? await refreshBots()
    }

    @discardableResult
    func loadContextStats(botId: String? = nil, days: Int = 30, limit: Int = 20) async throws -> ContextStatsSummary {
        let trimmedBotId = botId?.trimmingCharacters(in: .whitespacesAndNewlines)
        let effectiveBotId = (trimmedBotId?.isEmpty == false) ? trimmedBotId : nil
        let stats = try await performAPI {
            try await $0.loadContextStats(botId: effectiveBotId, days: days, limit: limit)
        }
        if effectiveBotId == nil {
            contextStats = stats
        }
        return stats
    }

    @discardableResult
    func loadCacheWindows() async throws -> CacheWindowsResponse {
        let resp = try await performAPI { try await $0.loadCacheWindows() }
        cacheWindowProfiles = resp.profiles ?? []
        activeCacheProbes = (resp.activeProbes ?? []).filter { !$0.isTerminal }
        return resp
    }

    @discardableResult
    func startCacheWindowProbe(harness: String, provider: String = "", model: String, botId: String? = nil) async throws -> CacheProbeJob {
        let job = try await performAPI {
            try await $0.startCacheWindowProbe(harness: harness, provider: provider, model: model, botId: botId)
        }
        upsertCacheProbe(job)
        return job
    }

    @discardableResult
    func cancelCacheWindowProbe(profileKey: String) async throws -> Bool {
        let resp = try await performAPI { try await $0.cancelCacheWindowProbe(profileKey: profileKey) }
        if resp.cancelled == true {
            activeCacheProbes.removeAll { $0.profileKey == profileKey }
        }
        _ = try? await loadCacheWindows()
        return resp.cancelled ?? false
    }

    @discardableResult
    func deleteCacheWindowProfile(profileKey: String) async throws -> Bool {
        let resp = try await performAPI { try await $0.deleteCacheWindowProfile(profileKey: profileKey) }
        if resp.deleted == true {
            cacheWindowProfiles.removeAll { $0.profileKey == profileKey }
        }
        _ = try? await loadCacheWindows()
        return resp.deleted ?? false
    }

    func upsertCacheProbe(_ job: CacheProbeJob) {
        if job.isTerminal {
            activeCacheProbes.removeAll { $0.profileKey == job.profileKey }
        } else if let idx = activeCacheProbes.firstIndex(where: { $0.profileKey == job.profileKey }) {
            activeCacheProbes[idx] = job
        } else {
            activeCacheProbes.append(job)
        }
    }

    func saveSharedUserMd(_ content: String) async throws {
        settings = try await callAPI("/api/settings", method: "PUT", body: ["sharedUserMd": content])
    }

    func loadPeerHarnesses(peerId: String? = nil, fresh: Bool = false) async throws -> PeerHarnessesResponse {
        var parts: [String] = []
        if let peerId, !peerId.isEmpty { parts.append("peerId=\(enc(peerId))") }
        if fresh { parts.append("fresh=1") }
        let q = parts.isEmpty ? "" : "?" + parts.joined(separator: "&")
        return try await callAPI("/api/harnesses\(q)")
    }

    func startHarnessInstall(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus {
        let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""
        return try await callAPI("/api/harnesses/\(enc(harness))/install\(q)", method: "POST", body: [:])
    }

    func harnessInstallStatus(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus {
        let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""
        return try await callAPI("/api/harnesses/\(enc(harness))/install\(q)")
    }

    func startHarnessInstallAll(_ harness: String) async throws -> BatchHarnessInstallStatus {
        try await callAPI("/api/harnesses/\(enc(harness))/install-all", method: "POST", body: [:])
    }

    func harnessInstallAllStatus(_ harness: String) async throws -> BatchHarnessInstallStatus {
        try await callAPI("/api/harnesses/\(enc(harness))/install-all")
    }

    func startHarnessLogin(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus {
        let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""
        return try await callAPI("/api/harnesses/\(enc(harness))/login\(q)", method: "POST", body: [:])
    }

    func harnessLoginStatus(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus {
        let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""
        return try await callAPI("/api/harnesses/\(enc(harness))/login\(q)")
    }

    func setDesktopWorker(harness: String, model: String) async throws {
        settings = try await callAPI("/api/settings", method: "PUT",
                                      body: ["desktopHarness": harness.trimmingCharacters(in: .whitespaces),
                                             "desktopModel": model.trimmingCharacters(in: .whitespaces)])
    }

    func testBackgroundModel(_ body: [String: Any]) async throws -> BackgroundModelTestResp {
        try await callAPI("/api/settings/background-model/test", method: "POST", body: body)
    }

    func harnessInfo(_ id: String?) -> HarnessInfo? {
        guard let id, !id.isEmpty else { return nil }
        return settings?.harnesses?.first(where: { $0.id == id })
    }

    func supportsNativeSandbox(for harnessId: String?) -> Bool {
        harnessInfo(harnessId)?.supportsNativeSandbox == true
    }

    func supportedPermissionModes(for harnessId: String?) -> [String] {
        guard let info = harnessInfo(harnessId) else {
            return PermissionModes.canonical
        }
        return info.supportedModes
    }

    func clampPermissionMode(_ raw: String?, harnessId: String?) -> String {
        let modes = supportedPermissionModes(for: harnessId)
        let cur = PermissionModes.normalize(raw)
        if !cur.isEmpty && modes.contains(cur) { return cur }
        return modes.contains("auto") ? "auto" : (modes.first ?? "auto")
    }

    func permissionModeLabel(_ raw: String?) -> String? {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let normalized = PermissionModes.normalize(trimmed)
        let mode = normalized.isEmpty ? trimmed : normalized
        let key = "permMode_\(mode)"
        let localized = t(key)
        return localized == key ? mode : localized
    }

    func refreshUpdateStatus() async {
        guard !baseURL.isEmpty, supports("update.check") else { return }
        do {
            let st: UpdateStatus = try await callAPI("/api/update")
            updateStatus = st
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("update.check")
        } catch {}
    }

    func checkForUpdates() async {
        guard !baseURL.isEmpty else { return }
        updateChecking = true
        defer { updateChecking = false }
        do {
            let st: UpdateStatus = try await callAPI("/api/update/check", method: "POST", body: [:])
            updateStatus = st
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("update.check")
        } catch {}
    }

    func saveUpdateConfig(
        autoCheck: Bool? = nil,
        autoFollowPeers: Bool? = nil,
        interval: String? = nil,
        channel: String? = nil
    ) async {
        guard !baseURL.isEmpty else { return }
        var body: [String: Any] = [:]
        if let autoCheck { body["autoCheck"] = autoCheck }
        if let autoFollowPeers { body["autoFollowPeers"] = autoFollowPeers }
        if let interval { body["interval"] = interval }
        if let channel { body["channel"] = channel }
        guard !body.isEmpty else { return }
        do {
            let st: UpdateStatus = try await callAPI("/api/update/config", method: "PATCH", body: body)
            updateStatus = st
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("update.check")
        } catch {}
    }

    func applyUpdate(fromPeer: String? = nil) async {
        guard !baseURL.isEmpty else { return }
        var body: [String: Any] = [:]
        if let fromPeer, !fromPeer.isEmpty {
            body["fromPeer"] = fromPeer
        }
        do {
            let st: UpdateStatus = try await callAPI("/api/update/apply", method: "POST", body: body)
            updateStatus = st
        } catch let e as HubError {
            if e.code != "self_update_unsupported" && e.isUnsupportedCapability {
                markUnsupported("update.apply")
                return
            }
            if var cur = updateStatus {
                cur.state = "error"
                cur.error = e.message
                cur.errorCode = e.code.isEmpty ? "apply_failed" : e.code
                updateStatus = cur
            }
        } catch {}
    }

    func cancelUpdate() async {
        guard !baseURL.isEmpty else { return }
        do {
            let st: UpdateStatus = try await callAPI("/api/update/cancel", method: "POST", body: [:])
            updateStatus = st
        } catch {}
    }
}
