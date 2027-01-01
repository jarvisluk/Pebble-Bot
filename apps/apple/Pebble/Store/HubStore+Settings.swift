import Foundation
extension HubStore {
    func applySettings(_ s: SettingsData) {
        let hadSettings = settings != nil
        let prevEnabled = settings?.composerPredictionsEnabled ?? true
        let prevBgConfigured = ComposerPredictionLogic.isBackgroundModelConfigured(settings?.backgroundModel)
        settings = s
        if let local = localChatDetailPref {
            let serverAt = (s.resolvedUiMode?.globalUpdatedAt ?? s.uiMode?.updatedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if ResolvedUIMode.isGlobalTimestampNewer(serverAt, than: local.baseGlobalUpdatedAt) {
                clearLocalChatDetail()
            }
        }
        if let m = s.mesh { meshStatus = m }
        if let vp = s.voicePrefs { VoiceSettings.shared.applySyncedPrefs(vp) }
        reconcilePinnedBotsFromSettings(s)
        let nextEnabled = s.composerPredictionsEnabled ?? true
        let nextBgConfigured = ComposerPredictionLogic.isBackgroundModelConfigured(s.backgroundModel)
        if !nextEnabled {
            for i in bots.indices where bots[i].composerPrediction != nil {
                bots[i].composerPrediction = nil
            }
            cancelPendingComposerPredictionTrigger()
            composerPredTriggerTracker.clearAttempted()
        } else if !hadSettings || !prevEnabled || (!prevBgConfigured && nextBgConfigured) {
            if hadSettings && !prevEnabled {
                composerPredTriggerTracker.clearAttempted()
            }
            if let bid = effectiveVisibleActiveChatId {
                scheduleComposerPredictionTrigger(for: bid, debounceMs: 0, resetHold: false)
            }
        }
    }
    func reconcilePinnedBotsFromSettings(_ s: SettingsData) { if pinnedSyncTask != nil || pendingPinnedSync != nil { return }; let migratedKey = "bothub_pinned_bots_migrated"; if let ts = s.pinnedBotsUpdatedAt, !ts.isEmpty { if !ephemeralPrefs { UserDefaults.standard.set(true, forKey: migratedKey) }; let serverPinned = s.pinnedBots ?? []; if pinnedBotIds != serverPinned { pinnedBotIds = serverPinned; if !ephemeralPrefs { UserDefaults.standard.set(serverPinned, forKey: BotListLayoutState.pinnedDefaultsKey) } }; return }; guard !ephemeralPrefs, !bots.isEmpty else { return }; if UserDefaults.standard.bool(forKey: migratedKey) { return }; UserDefaults.standard.set(true, forKey: migratedKey); let validSet = Set(bots.map(\.id)); let seed = pinnedBotIds.filter { validSet.contains($0) }; if !seed.isEmpty { syncPinnedBotsToServer(seed) } }
    func syncPinnedBotsToServer(_ nextPinned: [String]) { if pinnedBotIds != nextPinned { pinnedBotIds = nextPinned }; if !ephemeralPrefs { UserDefaults.standard.set(nextPinned, forKey: BotListLayoutState.pinnedDefaultsKey) }; guard !baseURL.isEmpty else { return }; pendingPinnedSync = nextPinned; guard pinnedSyncTask == nil else { return }; let seq = connSeq; let runID = UUID(); pinnedSyncTaskID = runID; pinnedSyncTask = Task { [weak self] in guard let self else { return }; defer { if self.pinnedSyncTaskID == runID { self.pinnedSyncTask = nil; self.pinnedSyncTaskID = nil } }; while let batch = self.pendingPinnedSync { self.pendingPinnedSync = nil; guard seq == self.connSeq, !self.baseURL.isEmpty, !Task.isCancelled else { break }; if let updated: SettingsData = try? await self.callAPI("/api/settings", method: "PATCH", body: ["pinnedBots": batch]) { if seq == self.connSeq, self.pendingPinnedSync == nil { self.settings = updated; if let m = updated.mesh { self.meshStatus = m }; let serverPinned = updated.pinnedBots ?? batch; if self.pinnedBotIds != serverPinned { self.pinnedBotIds = serverPinned; if !self.ephemeralPrefs { UserDefaults.standard.set(serverPinned, forKey: BotListLayoutState.pinnedDefaultsKey) } } } } } } }
    @discardableResult func loadSettings(fresh: Bool = false) async throws -> SettingsData { let s: SettingsData = try await callAPI(fresh ? "/api/settings?fresh=1" : "/api/settings"); applySettings(s); return s }; @discardableResult func refreshMeshStatus() async throws -> MeshStatus { let st = try await performAPI { try await $0.fetchMeshStatus() }; meshStatus = st; return st }; @discardableResult func saveLocalNodePriority(tier: String, weight: Int? = nil) async throws -> SettingsData { let normTier = NodePriorityTiers.normalize(tier); var nodeBody: [String: Any] = ["priorityTier": normTier]; if let weight { nodeBody["priorityWeight"] = weight }; let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: ["node": nodeBody]); settings = updated; if let m = updated.mesh { meshStatus = m }; return updated }; @discardableResult func updateDesktopSharing(allowPeerView: Bool? = nil, allowPeerControl: Bool? = nil) async throws -> SettingsData { var deskBody: [String: Any] = [:]; if let allowPeerView { deskBody["allowPeerView"] = allowPeerView }; if let allowPeerControl { deskBody["allowPeerControl"] = allowPeerControl }; let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: ["desktop": deskBody]); settings = updated; return updated }
    @discardableResult func loadModels(_ harness: String, force: Bool = false) async throws -> [String] { guard !harness.isEmpty else { return [] }; if !force, let cached = models[harness], !cached.isEmpty { return cached }; if force { modelLoadTasks[harness]?.1.cancel(); modelLoadTasks.removeValue(forKey: harness) } else if let existing = modelLoadTasks[harness] { return try await existing.1.value }; let token = UUID(); let task = Task<[String], Error> { let d: ModelsResp = try await self.callAPI("/api/models?harness=\(enc(harness))"); if let names = d.modelNames, !names.isEmpty { self.modelNames[harness] = names } else if force { self.modelNames.removeValue(forKey: harness) }; return d.models ?? [] }; modelLoadTasks[harness] = (token, task); defer { if modelLoadTasks[harness]?.0 == token { modelLoadTasks.removeValue(forKey: harness) } }; let list = try await task.value; if !list.isEmpty || force || models[harness] == nil { models[harness] = list; groupedModelsCache.removeValue(forKey: harness); modelCatalogRowsCache.removeValue(forKey: harness); modelCatalogIndexCache.removeValue(forKey: harness); compactModelDisplayCache.removeAll(keepingCapacity: true) }; return models[harness] ?? list }
    func cachedGroupedModels(for harnessId: String) -> [GroupedModel] { guard !harnessId.isEmpty else { return [] }; let raw = models[harnessId] ?? []; if raw.isEmpty { return [] }; if let existing = groupedModelsCache[harnessId] { return existing }; let computed = groupModelVariants(raw); groupedModelsCache[harnessId] = computed; return computed }
    func cachedModelCatalogIndex(for harnessId: String) -> ModelCatalogIndex { guard !harnessId.isEmpty else { return .empty }; let raw = models[harnessId] ?? []; if raw.isEmpty { return .empty }; if let existing = modelCatalogIndexCache[harnessId] { return existing }; let groups = cachedGroupedModels(for: harnessId); let idx = buildModelCatalogIndex(raw, displayNames: modelNames[harnessId], precomputedGroups: groups); modelCatalogIndexCache[harnessId] = idx; modelCatalogRowsCache[harnessId] = idx.rows; return idx }
    func cachedModelCatalogRows(for harnessId: String) -> [ModelCatalogRow] { cachedModelCatalogIndex(for: harnessId).rows }
    func resetModelsCache() { for (_, entry) in modelLoadTasks { entry.1.cancel() }; modelLoadTasks.removeAll(); models = [:]; modelNames = [:]; groupedModelsCache.removeAll(keepingCapacity: true); modelCatalogRowsCache.removeAll(keepingCapacity: true); modelCatalogIndexCache.removeAll(keepingCapacity: true); compactModelDisplayCache.removeAll(keepingCapacity: true); modelsGeneration += 1 }; func cachedCompactModelDisplay(rawModel: String, harnessId: String, fallback: String) -> (label: String, thinkingLevel: String?) { let catalog = models[harnessId]; let names = modelNames[harnessId]; let cacheKey = "\(harnessId)|\(rawModel)|\(fallback)"; if let cached = compactModelDisplayCache[cacheKey] { return cached }; let idx: ModelCatalogIndex? = (catalog?.isEmpty == false) ? cachedModelCatalogIndex(for: harnessId) : nil; let result = splitCompactModelDisplay(rawModel, catalogModels: catalog, displayNames: names, fallback: fallback, precomputedIndex: idx); if compactModelDisplayCache.count >= 256 { compactModelDisplayCache.removeAll(keepingCapacity: true) }; compactModelDisplayCache[cacheKey] = result; return result }
    func cachedCompactModelSummary(rawModel: String, harnessId: String, fallback: String = "") -> String { let split = cachedCompactModelDisplay(rawModel: rawModel, harnessId: harnessId, fallback: fallback); if let lvl = split.thinkingLevel, !lvl.isEmpty { return "\(split.label) · \(formatThinkingLevelLabel(lvl, translate: { self.t($0) }))" }; return split.label }
    func cachedResolveCatalogForModel(_ rawModel: String, harness: String?, harnesses: [HarnessInfo]) -> (catalog: [String], displayNames: [String: String]?, matchedHarnessId: String?) { let h = (harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !h.isEmpty { return (models[h] ?? [], modelNames[h], h) }; let trimmed = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); if !trimmed.isEmpty { for info in harnesses { let idx = cachedModelCatalogIndex(for: info.id); if idx.match(trimmed) != nil { return (models[info.id] ?? [], modelNames[info.id], info.id) } } }; if let first = harnesses.first { return (models[first.id] ?? [], modelNames[first.id], first.id) }; return ([], nil, nil) }
    func saveModelsSettings(changed: Bool, defaultHarness: String? = nil, defaultPermissionMode: String? = nil, coordinatorCanApprove: Bool? = nil, defaultModel: String? = nil, defaultModelsPatch: [String: String]? = nil, subagentHarness: String? = nil, subagentModel: String? = nil, backgroundModel: [String: Any]? = nil, botUpdates: [(id: String, harness: String, model: String, subagentHarness: String, subagentModel: String)]) async throws {
        var needsSettingsReload = false; if changed { var body: [String: Any] = [:]; if let defaultModel { body["defaultModel"] = defaultModel }; if let defaultHarness, !defaultHarness.isEmpty { body["defaultHarness"] = defaultHarness }; if let defaultModelsPatch, !defaultModelsPatch.isEmpty { body["defaultModelsPatch"] = defaultModelsPatch }; if let defaultPermissionMode, !defaultPermissionMode.isEmpty { let normalized = PermissionModes.normalize(defaultPermissionMode); body["defaultPermissionMode"] = normalized.isEmpty ? defaultPermissionMode : normalized }; if let coordinatorCanApprove { body["coordinatorCanApprove"] = coordinatorCanApprove }; if let subagentHarness { body["subagentHarness"] = subagentHarness }; if let subagentModel { body["subagentModel"] = subagentModel }; if let backgroundModel, !backgroundModel.isEmpty { body["backgroundModel"] = backgroundModel }; if !body.isEmpty { let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: body); if updated.harnesses != nil || updated.defaultHarness != nil || updated.defaultModel != nil || updated.defaultPermissionMode != nil || updated.coordinatorCanApprove != nil || updated.backgroundModel != nil { settings = updated } else { needsSettingsReload = true } } }; for u in botUpdates { try await updateBot(u.id, ["harness": u.harness, "model": u.model, "subagentHarness": u.subagentHarness, "subagentModel": u.subagentModel]) }; if needsSettingsReload { try await loadSettings() }; if !botUpdates.isEmpty || defaultHarness != nil || defaultModel != nil || defaultModelsPatch != nil || defaultPermissionMode != nil || coordinatorCanApprove != nil { try await refreshBots() }
    }
    func setCoordinatorCanApprove(_ enabled: Bool) async throws {
        try await saveModelsSettings(changed: true, coordinatorCanApprove: enabled, botUpdates: [])
    }
    func followGlobalSummaryText() -> String {
        formatFollowGlobalSummary(settings: settings, models: models, modelNames: modelNames)
    }
    func followGlobalCurrentLabel() -> String {
        let cur = followGlobalSummaryText()
        return cur.isEmpty ? t("followGlobalDefault") : t("followGlobalCurrent", ["current": cur])
    }
    func effectiveHarnessOrGlobal(_ rawHarness: String?) -> String {
        let clean = (rawHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !clean.isEmpty { return clean }
        let def = (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !def.isEmpty { return def }
        return (settings?.harnesses ?? []).first(where: { $0.isAvailableInMesh })?.id ?? ""
    }
    func saveSessionContext(_ sessionContext: [String: Any]) async throws { settings = try await callAPI("/api/settings", method: "PUT", body: ["sessionContext": sessionContext]) }; func setDefaultRunningSendMode(_ mode: String) async throws { let norm = mode == "queue" ? "queue" : "steer"; let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["defaultRunningSendMode": norm]); settings = updated }
    func setDefaultTimezone(_ tz: String, migrateFrom: String? = nil, syncPinnedRoutines: String? = nil) async throws {
        timezoneSwitching = true
        defer { timezoneSwitching = false }
        let trimmed = tz.trimmingCharacters(in: .whitespacesAndNewlines)
        var body: [String: Any] = ["defaultTimezone": trimmed]
        if let syncMode = syncPinnedRoutines?.trimmingCharacters(in: .whitespacesAndNewlines), !syncMode.isEmpty, syncMode != "none" {
            body["syncPinnedRoutines"] = syncMode
            if let from = migrateFrom?.trimmingCharacters(in: .whitespacesAndNewlines), !from.isEmpty {
                body["migrateFromTimezone"] = from
            }
        }
        let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: body)
        settings = updated
        if let syncMode = syncPinnedRoutines?.trimmingCharacters(in: .whitespacesAndNewlines), !syncMode.isEmpty, syncMode != "none" {
            _ = try? await fetchAllRoutines()
        }
    }
    func setStrictHarnessIsolation(_ enabled: Bool) async throws { let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["strictHarnessIsolation": enabled]); settings = updated }
    func setComposerPredictionsEnabled(_ enabled: Bool) async throws {
        let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["composerPredictionsEnabled": enabled])
        applySettings(updated)
    }
    func dismissComposerPrediction(_ botId: String) {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        if let targetBot = bot(for: trimmed),
           let key = ComposerPredictionLogic.dismissKey(
               bot: targetBot,
               latestVisibleMessage: ComposerPredictionLogic.findLatestVisibleMessage(msgs[trimmed])
           ) {
            composerPredTriggerTracker.markDismissed(key)
        }
        cancelPendingComposerPredictionTrigger(for: trimmed)
        _ = ComposerPredictionLogic.optimisticClear(botId: trimmed, in: &bots, epochs: &composerPredEpochs)
        Task { [weak self] in
            guard let self else { return }
            struct Resp: Decodable { let epoch: UInt64? }
            if let res: Resp = try? await self.callAPI("/api/bots/\(enc(trimmed))/composer-prediction/clear", method: "POST"),
               let ep = res.epoch, ep > 0 {
                ComposerPredictionLogic.recordEpoch(botId: trimmed, epoch: ep, epochs: &self.composerPredEpochs)
            }
        }
    }
    func handleVisibleActiveChatChanged(from prevVisible: String?, to nextVisible: String?) {
        let prev = (prevVisible ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let next = (nextVisible ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard prev != next else { return }
        cancelPendingComposerPredictionTrigger()
        if next.isEmpty {
            composerPredHoldUntil = nil
            return
        }
        scheduleComposerPredictionTrigger(
            for: next,
            debounceMs: ComposerPredictionLogic.onDemandDebounceMs,
            resetHold: true
        )
    }
    func setComposerLiveInputEmpty(_ isEmpty: Bool, for botId: String) {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let prev = composerLiveEmptyByBot[trimmed]
        composerLiveEmptyByBot[trimmed] = isEmpty
        guard prev != isEmpty else { return }
        if !isEmpty {
            if effectiveVisibleActiveChatId == trimmed {
                cancelPendingComposerPredictionTrigger()
            }
        } else if effectiveVisibleActiveChatId == trimmed {
            scheduleComposerPredictionTrigger(for: trimmed, debounceMs: 0, resetHold: false)
        }
    }
    func clearComposerLiveInputState(for botId: String) {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        composerLiveEmptyByBot.removeValue(forKey: trimmed)
    }
    func isComposerInputEmpty(for botId: String) -> Bool {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        if let liveEmpty = composerLiveEmptyByBot[trimmed] {
            return liveEmpty
        }
        let key = Self.botDraftKey(trimmed)
        if !chatDraft(for: key).isEmpty { return false }
        if !chatDraftAttachments(for: key).isEmpty { return false }
        if chatDraftPendingForward(for: key) != nil { return false }
        if let session = composerSessions[key] {
            if !session.pendingAttachments.isEmpty || session.voiceController.isBusy {
                return false
            }
        }
        return true
    }
    func cancelPendingComposerPredictionTrigger(for botId: String? = nil) {
        if let botId {
            let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                composerPredRequestTasks.removeValue(forKey: trimmed)?.1.cancel()
            }
            if effectiveVisibleActiveChatId == trimmed {
                composerPredDebounceTask?.cancel()
                composerPredDebounceTask = nil
                composerPredDebounceToken = nil
            }
        } else {
            composerPredDebounceTask?.cancel()
            composerPredDebounceTask = nil
            composerPredDebounceToken = nil
        }
    }
    func resetComposerPredictionTriggerState() {
        composerPredDebounceTask?.cancel()
        composerPredDebounceTask = nil
        composerPredDebounceToken = nil
        composerPredHoldUntil = nil
        for (_, entry) in composerPredRequestTasks {
            entry.1.cancel()
        }
        composerPredRequestTasks.removeAll(keepingCapacity: false)
        composerPredTriggerTracker.reset()
        composerLiveEmptyByBot.removeAll(keepingCapacity: false)
    }
    func scheduleComposerPredictionTrigger(
        for botId: String? = nil,
        debounceMs: Int = 0,
        resetHold: Bool = false
    ) {
        let targetRaw = botId ?? effectiveVisibleActiveChatId
        let target = (targetRaw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty,
              effectiveVisibleActiveChatId == target,
              isConnected,
              !baseURL.isEmpty,
              isAppActive,
              isMainWindowOpen,
              !unsupportedCaps.contains("composer_prediction.trigger")
        else {
            if botId == nil || botId == effectiveVisibleActiveChatId {
                cancelPendingComposerPredictionTrigger()
            }
            return
        }

        let now = ContinuousClock.Instant.now
        if resetHold && debounceMs > 0 {
            composerPredHoldUntil = now.advanced(by: .milliseconds(debounceMs))
        }
        let holdRemainingMs: Int = {
            guard let holdUntil = composerPredHoldUntil, holdUntil > now else { return 0 }
            let remaining = now.duration(to: holdUntil)
            let comps = remaining.components
            let ms = comps.seconds * 1_000 + comps.attoseconds / 1_000_000_000_000_000
            return ms > 0 ? Int(min(ms, Int64(ComposerPredictionLogic.onDemandDebounceMs))) : 0
        }()
        let effectiveDelayMs = max(debounceMs, holdRemainingMs)

        composerPredDebounceTask?.cancel()
        let token = UUID()
        composerPredDebounceToken = token
        let seqAtStart = connSeq
        composerPredDebounceTask = Task { @MainActor [weak self] in
            if effectiveDelayMs > 0 {
                try? await Task.sleep(for: .milliseconds(effectiveDelayMs))
            }
            guard let self,
                  !Task.isCancelled,
                  self.composerPredDebounceToken == token,
                  self.connSeq == seqAtStart
            else { return }
            self.composerPredDebounceTask = nil
            self.composerPredDebounceToken = nil
            self.executeComposerPredictionTriggerIfEligible(for: target)
        }
    }
    func executeComposerPredictionTriggerIfEligible(for botId: String) {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              isConnected,
              !baseURL.isEmpty,
              !unsupportedCaps.contains("composer_prediction.trigger")
        else { return }

        let latest = ComposerPredictionLogic.findLatestVisibleMessage(msgs[trimmed])
        let pendingOutbox = !(botOutbox[trimmed] ?? []).isEmpty
        let targetBot = bot(for: trimmed)
        let pendingInteraction = ComposerPredictionLogic.hasPendingInteraction(
            botId: trimmed,
            sessionId: ComposerPredictionLogic.resolveSessionId(bot: targetBot, fallbackSessionId: latest?.sessionId),
            messages: msgs[trimmed],
            latestVisibleMessage: latest,
            approvals: approvals,
            questions: questions,
            secrets: secrets,
            takeovers: takeovers
        )
        guard let key = ComposerPredictionLogic.evaluateTrigger(
            isConnected: isConnected,
            isAppActive: isAppActive,
            isMainWindowOpen: isMainWindowOpen,
            visibleActiveBotId: effectiveVisibleActiveChatId,
            isDetachedHistoryWindow: messageWindow(for: trimmed).isDetachedHistoryWindow,
            settings: settings,
            bot: targetBot,
            hasLiveTurn: liveTurns[trimmed] != nil,
            hasPendingOutbox: pendingOutbox,
            hasPendingInteraction: pendingInteraction,
            isComposerEmpty: isComposerInputEmpty(for: trimmed),
            latestVisibleMessage: latest,
            tracker: composerPredTriggerTracker
        ) else { return }

        composerPredTriggerTracker.beginRequest(key)
        composerPredRequestTasks.removeValue(forKey: trimmed)?.1.cancel()
        let reqToken = UUID()
        let seqAtStart = connSeq
        let sessionIdParam: String? = key.sessionId.isEmpty ? nil : key.sessionId
        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer {
                if self.composerPredRequestTasks[trimmed]?.0 == reqToken {
                    self.composerPredRequestTasks.removeValue(forKey: trimmed)
                }
            }
            do {
                let resp = try await self.performAPI {
                    try await $0.triggerComposerPrediction(botId: trimmed, sessionId: sessionIdParam)
                }
                guard !Task.isCancelled, self.connSeq == seqAtStart else {
                    if self.connSeq == seqAtStart {
                        self.composerPredTriggerTracker.finishRequest(key, allowRetry: true)
                    }
                    return
                }
                let currentLatest = ComposerPredictionLogic.findLatestVisibleMessage(self.msgs[trimmed])
                _ = ComposerPredictionLogic.applyTriggerResponse(
                    resp,
                    for: key,
                    latestVisibleMessage: currentLatest,
                    to: &self.bots,
                    epochs: &self.composerPredEpochs,
                    tracker: &self.composerPredTriggerTracker
                )
            } catch let err as HubError where err.isUnsupportedCapability {
                guard self.connSeq == seqAtStart else { return }
                self.markUnsupported("composer_prediction.trigger")
                self.composerPredTriggerTracker.finishRequest(key, allowRetry: false)
            } catch {
                guard self.connSeq == seqAtStart else { return }
                self.composerPredTriggerTracker.finishRequest(key, allowRetry: true)
            }
        }
        composerPredRequestTasks[trimmed] = (reqToken, task)
    }
    func setPrimaryBot(_ botId: String) async throws { let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return }; let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["primaryBotId": trimmed]); settings = updated; try? await refreshBots() }
    var resolvedUIMode: ResolvedUIMode {
        var base = settings?.resolvedUiMode ?? .focusDefault
        if (base.globalUpdatedAt ?? "").isEmpty, let uAt = settings?.uiMode?.updatedAt, !uAt.isEmpty {
            base.globalUpdatedAt = uAt
        }
        if let local = localChatDetailPref {
            let serverAt = (base.globalUpdatedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if ResolvedUIMode.isGlobalTimestampNewer(serverAt, than: local.baseGlobalUpdatedAt) {
                return base
            }
            return base.applyingLocalOverride(local)
        }
        return base
    }
    var visibleSettingsTabs: Set<SettingsTab> {
        Set(SettingsTab.allCases)
    }
    func setLocalChatDetail(level: String, flags: [String: Bool]? = nil) {
        let baseAt = (settings?.resolvedUiMode?.globalUpdatedAt ?? settings?.uiMode?.updatedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let pref = LocalChatDetailPref(chatDetail: level, chatFlags: flags, baseGlobalUpdatedAt: baseAt)
        localChatDetailPref = pref
        LocalChatDetailStore.save(pref)
    }
    func clearLocalChatDetail() {
        localChatDetailPref = nil
        LocalChatDetailStore.clear()
    }
    func saveUIMode(_ next: UIModeConfig) async {
        guard !baseURL.isEmpty else { return }
        do {
            let data = try SharedJSONCodec.encode(next)
            guard let raw = try JSONSerialization.jsonObject(with: data) as? [String: Any] else { return }
            let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["uiMode": raw])
            applySettings(updated)
            clearLocalChatDetail()
        } catch {
            showToast(errText(error, t("opFailed")))
        }
    }
    @discardableResult func loadContextStats(botId: String? = nil, days: Int = 30, limit: Int = 20) async throws -> ContextStatsSummary { let trimmedBotId = botId?.trimmingCharacters(in: .whitespacesAndNewlines); let effectiveBotId = (trimmedBotId?.isEmpty == false) ? trimmedBotId : nil; let stats = try await performAPI { try await $0.loadContextStats(botId: effectiveBotId, days: days, limit: limit) }; if effectiveBotId == nil { contextStats = stats }; return stats }; @discardableResult func loadCacheWindows() async throws -> CacheWindowsResponse { let resp = try await performAPI { try await $0.loadCacheWindows() }; cacheWindowProfiles = resp.profiles ?? []; activeCacheProbes = (resp.activeProbes ?? []).filter { !$0.isTerminal }; return resp }; @discardableResult func startCacheWindowProbe(harness: String, provider: String = "", model: String, botId: String? = nil) async throws -> CacheProbeJob { let job = try await performAPI { try await $0.startCacheWindowProbe(harness: harness, provider: provider, model: model, botId: botId) }; upsertCacheProbe(job); return job }
    @discardableResult func cancelCacheWindowProbe(profileKey: String) async throws -> Bool { let resp = try await performAPI { try await $0.cancelCacheWindowProbe(profileKey: profileKey) }; if resp.cancelled == true { activeCacheProbes.removeAll { $0.profileKey == profileKey } }; _ = try? await loadCacheWindows(); return resp.cancelled ?? false }; @discardableResult func deleteCacheWindowProfile(profileKey: String) async throws -> Bool { let resp = try await performAPI { try await $0.deleteCacheWindowProfile(profileKey: profileKey) }; if resp.deleted == true { cacheWindowProfiles.removeAll { $0.profileKey == profileKey } }; _ = try? await loadCacheWindows(); return resp.deleted ?? false }; func upsertCacheProbe(_ job: CacheProbeJob) { if job.isTerminal { activeCacheProbes.removeAll { $0.profileKey == job.profileKey } } else if let idx = activeCacheProbes.firstIndex(where: { $0.profileKey == job.profileKey }) { activeCacheProbes[idx] = job } else { activeCacheProbes.append(job) } }; func saveSharedUserMd(_ content: String) async throws { settings = try await callAPI("/api/settings", method: "PUT", body: ["sharedUserMd": content]) }
    func loadPeerHarnesses(peerId: String? = nil, fresh: Bool = false) async throws -> PeerHarnessesResponse { var parts: [String] = []; if let peerId, !peerId.isEmpty { parts.append("peerId=\(enc(peerId))") }; if fresh { parts.append("fresh=1") }; let q = parts.isEmpty ? "" : "?" + parts.joined(separator: "&"); return try await callAPI("/api/harnesses\(q)") }; func startHarnessInstall(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus { let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""; return try await callAPI("/api/harnesses/\(enc(harness))/install\(q)", method: "POST", body: [:]) }; func harnessInstallStatus(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus { let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""; return try await callAPI("/api/harnesses/\(enc(harness))/install\(q)") }; func startHarnessInstallAll(_ harness: String) async throws -> BatchHarnessInstallStatus { try await callAPI("/api/harnesses/\(enc(harness))/install-all", method: "POST", body: [:]) }
    func harnessInstallAllStatus(_ harness: String) async throws -> BatchHarnessInstallStatus { try await callAPI("/api/harnesses/\(enc(harness))/install-all") }; func startHarnessLogin(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus { let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""; return try await callAPI("/api/harnesses/\(enc(harness))/login\(q)", method: "POST", body: [:]) }; func harnessLoginStatus(_ harness: String, peerId: String? = nil) async throws -> SetupTaskStatus { let q = (peerId?.isEmpty == false) ? "?peerId=\(enc(peerId!))" : ""; return try await callAPI("/api/harnesses/\(enc(harness))/login\(q)") }; func setDesktopWorker(harness: String, model: String) async throws { settings = try await callAPI("/api/settings", method: "PUT", body: ["desktopHarness": harness.trimmingCharacters(in: .whitespaces), "desktopModel": model.trimmingCharacters(in: .whitespaces)]) }; func setSubagentWorker(harness: String, model: String) async throws { settings = try await callAPI("/api/settings", method: "PUT", body: ["subagentHarness": harness.trimmingCharacters(in: .whitespaces), "subagentModel": model.trimmingCharacters(in: .whitespaces)]) }; func testBackgroundModel(_ body: [String: Any]) async throws -> BackgroundModelTestResp { try await callAPI("/api/settings/background-model/test", method: "POST", body: body) }
    func testVoicePolishModel(_ body: [String: Any]?) async throws -> BackgroundModelTestResp { try await callAPI("/api/settings/voice-polish-model/test", method: "POST", body: body ?? [:]) }
    @discardableResult func updateVoicePolishModel(_ body: [String: Any]) async throws -> SettingsData { let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["voicePolishModel": body]); applySettings(updated); return updated }
    func polishVoiceTranscript(text: String, language: String, hotwords: [String]) async throws -> VoicePolishResult { try await callAPI("/api/voice/polish", method: "POST", body: ["text": text, "language": language, "hotwords": hotwords]) }
    func testVoiceASR(_ body: [String: Any]?, peerId: String? = nil) async throws -> VoiceASRTestResp { try await callAPI("/api/settings/voice-asr/test\(peerQuery(peerId))", method: "POST", body: body ?? [:]) }
    @discardableResult func updateVoiceASR(_ body: [String: Any]) async throws -> SettingsData { let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["voiceAsr": body]); applySettings(updated); return updated }
    @discardableResult func updateVoicePrefs(_ body: [String: Any]) async throws -> SettingsData { let updated: SettingsData = try await callAPI("/api/settings", method: "PATCH", body: ["voicePrefs": body]); applySettings(updated); return updated }
    @discardableResult func fetchLocalASRStatus(peerId: String? = nil) async throws -> LocalASRStatus { try await callAPI("/api/voice/local-asr\(peerQuery(peerId))") }
    @discardableResult func installLocalASR(modelId: String, mirrorUrl: String = "", activate: Bool = true, peerId: String? = nil) async throws -> LocalASRStatus {
        var body: [String: Any] = ["modelId": modelId, "activate": activate]
        let mirror = mirrorUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if !mirror.isEmpty { body["mirrorUrl"] = mirror }
        return try await callAPI("/api/voice/local-asr/install\(peerQuery(peerId))", method: "POST", body: body)
    }
    @discardableResult func cancelLocalASRInstall(peerId: String? = nil) async throws -> LocalASRActionResp { try await callAPI("/api/voice/local-asr/cancel\(peerQuery(peerId))", method: "POST", body: [:]) }
    @discardableResult func uninstallLocalASR(modelId: String, removeRuntime: Bool = false, peerId: String? = nil) async throws -> LocalASRStatus { try await callAPI("/api/voice/local-asr/uninstall\(peerQuery(peerId))", method: "POST", body: ["modelId": modelId, "removeRuntime": removeRuntime]) }
    @discardableResult func stopLocalASRServer(peerId: String? = nil) async throws -> LocalASRActionResp { try await callAPI("/api/voice/local-asr/stop\(peerQuery(peerId))", method: "POST", body: [:]) }
    func transcribeVoiceAudio(data: Data, filename: String = "dictation.wav", mimeType: String = "audio/wav", language: String, hotwords: [String]) async throws -> VoiceTranscribeResult { try await performAPI { try await $0.transcribeVoice(audio: data, filename: filename, mimeType: mimeType, language: language, hotwords: hotwords) } }
    func harnessInfo(_ id: String?) -> HarnessInfo? { guard let id, !id.isEmpty else { return nil }; return settings?.harnesses?.first(where: { $0.id == id }) }; func supportsNativeSandbox(for harnessId: String?) -> Bool { harnessInfo(harnessId)?.supportsNativeSandbox == true }; func supportedPermissionModes(for harnessId: String?) -> [String] { guard let info = harnessInfo(harnessId) else { return PermissionModes.canonical }; return info.supportedModes }; func clampPermissionMode(_ raw: String?, harnessId: String?) -> String { PermissionModes.clamp(raw, availableModes: supportedPermissionModes(for: harnessId)) }; func clampBotPermissionModeSelection(_ raw: String?, harnessId: String?) -> String { PermissionModes.clampBotSelection(raw, availableModes: supportedPermissionModes(for: harnessId)) }; func resolveExplicitBotPermissionMode(_ bot: BotStatus?) -> String { PermissionModes.resolveExplicitBotMode(for: bot) }; func resolveGlobalPermissionMode(harnessId: String?, fallbackMode: String? = nil) -> String { PermissionModes.resolveGlobalMode(defaultPermissionMode: settings?.defaultPermissionMode, availableModes: supportedPermissionModes(for: harnessId), fallbackMode: fallbackMode) }; func resolveEffectiveBotPermissionMode(_ bot: BotStatus?, harnessId: String?) -> String { PermissionModes.resolveEffectiveBotMode(for: bot, defaultPermissionMode: settings?.defaultPermissionMode, availableModes: supportedPermissionModes(for: harnessId)) }; func followGlobalPermissionModeLabel(harnessId: String?, fallbackMode: String? = nil) -> String { let globalMode = resolveGlobalPermissionMode(harnessId: harnessId, fallbackMode: fallbackMode); return t("permModeFollowGlobal", ["mode": t("permMode_\(globalMode)")]) }; func botPermissionModeOptions(for harnessId: String?, fallbackMode: String? = nil, allowFollowGlobal: Bool = true) -> [(String, String)] { let supported = supportedPermissionModes(for: harnessId); var opts: [(String, String)] = []; if allowFollowGlobal && supported.count > 1 { opts.append(("", followGlobalPermissionModeLabel(harnessId: harnessId, fallbackMode: fallbackMode))) }; opts.append(contentsOf: supported.map { ($0, t("permMode_\($0)")) }); return opts }; func permissionModeLabel(_ raw: String?) -> String? { let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return nil }; let normalized = PermissionModes.normalize(trimmed); let mode = normalized.isEmpty ? trimmed : normalized; let key = "permMode_\(mode)"; let localized = t(key); return localized == key ? mode : localized }
    func loadHostSettings(peerId: String? = nil) async throws -> HostSettingsResponse {
        let q = (peerId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false) ? "?peerId=\(enc(peerId!.trimmingCharacters(in: .whitespacesAndNewlines)))" : ""
        return try await callAPI("/api/host/settings\(q)")
    }
    @discardableResult func patchHostSettings(peerId: String? = nil, _ patch: HostSettingsPatch) async throws -> HostSettingsResponse {
        let q = (peerId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false) ? "?peerId=\(enc(peerId!.trimmingCharacters(in: .whitespacesAndNewlines)))" : ""
        let data = try SharedJSONCodec.encode(patch)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
        let resp: HostSettingsResponse = try await callAPI("/api/host/settings\(q)", method: "PATCH", body: raw)
        if q.isEmpty {
            _ = try? await loadSettings()
        }
        return resp
    }
    func loadContextReceipts(botId: String, limit: Int = 20) async throws -> ContextReceiptsResponse {
        try await performAPI { try await $0.loadContextReceipts(botId: botId, limit: limit) }
    }
    func loadCompactionBlocks(botId: String, activeOnly: Bool = true, limit: Int = 20) async throws -> CompactionBlocksResponse {
        try await performAPI { try await $0.loadCompactionBlocks(botId: botId, activeOnly: activeOnly, limit: limit) }
    }
    private func peerQuery(_ peerId: String?) -> String {
        guard let trimmed = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return "" }
        return "?peerId=\(enc(trimmed))"
    }
    func fetchUpdateStatus(peerId: String? = nil) async throws -> UpdateStatus {
        let st: UpdateStatus = try await callAPI("/api/update\(peerQuery(peerId))")
        if peerQuery(peerId).isEmpty { updateStatus = st }
        return st
    }
    func refreshUpdateStatus() async { guard !baseURL.isEmpty, supports("update.check") else { return }; do { let st: UpdateStatus = try await callAPI("/api/update"); updateStatus = st } catch let e as HubError where e.isUnsupportedCapability { markUnsupported("update.check") } catch {} }
    @discardableResult func checkForUpdates(peerId: String? = nil) async -> UpdateStatus? { guard !baseURL.isEmpty else { return nil }; let q = peerQuery(peerId); if q.isEmpty { updateChecking = true }; defer { if q.isEmpty { updateChecking = false } }; do { let st: UpdateStatus = try await callAPI("/api/update/check\(q)", method: "POST", body: [:]); if q.isEmpty { updateStatus = st }; return st } catch let e as HubError where e.isUnsupportedCapability { if q.isEmpty { markUnsupported("update.check") }; return nil } catch { return nil } }
    @discardableResult func saveUpdateConfig(autoCheck: Bool? = nil, autoApply: Bool? = nil, autoFollowPeers: Bool? = nil, interval: String? = nil, channel: String? = nil, peerId: String? = nil) async -> UpdateStatus? { guard !baseURL.isEmpty else { return nil }; var body: [String: Any] = [:]; if let autoCheck { body["autoCheck"] = autoCheck }; if let autoApply { body["autoApply"] = autoApply }; if let autoFollowPeers { body["autoFollowPeers"] = autoFollowPeers }; if let interval { body["interval"] = interval }; if let channel { body["channel"] = channel }; guard !body.isEmpty else { return nil }; let q = peerQuery(peerId); do { let st: UpdateStatus = try await callAPI("/api/update/config\(q)", method: "PATCH", body: body); if q.isEmpty { updateStatus = st }; return st } catch let e as HubError where e.isUnsupportedCapability { if q.isEmpty { markUnsupported("update.check") }; return nil } catch { return nil } }
    @discardableResult func applyUpdate(fromPeer: String? = nil, mode: String? = nil, peerId: String? = nil) async -> UpdateStatus? { guard !baseURL.isEmpty else { return nil }; var body: [String: Any] = [:]; if let fromPeer, !fromPeer.isEmpty { body["fromPeer"] = fromPeer }; if let mode, !mode.isEmpty { body["mode"] = mode }; let q = peerQuery(peerId); do { let st: UpdateStatus = try await callAPI("/api/update/apply\(q)", method: "POST", body: body); if q.isEmpty { updateStatus = st }; return st } catch let e as HubError { if q.isEmpty && e.code != "self_update_unsupported" && e.isUnsupportedCapability { markUnsupported("update.apply"); return nil }; if q.isEmpty, var cur = updateStatus { cur.state = "error"; cur.error = e.message; cur.errorCode = e.code.isEmpty ? "apply_failed" : e.code; updateStatus = cur }; return nil } catch { return nil } }
    @discardableResult func restartUpdateNow(peerId: String? = nil) async -> UpdateStatus? { guard !baseURL.isEmpty else { return nil }; let q = peerQuery(peerId); do { let st: UpdateStatus = try await callAPI("/api/update/restart-now\(q)", method: "POST", body: [:]); if q.isEmpty { updateStatus = st }; return st } catch { return nil } }
    @discardableResult func cancelUpdate(peerId: String? = nil) async -> UpdateStatus? { guard !baseURL.isEmpty else { return nil }; let q = peerQuery(peerId); do { let st: UpdateStatus = try await callAPI("/api/update/cancel\(q)", method: "POST", body: [:]); if q.isEmpty { updateStatus = st }; return st } catch { return nil } }
    @discardableResult func saveCustomHarnesses(_ list: [CustomHarnessConfig]) async throws -> SettingsData {
        let data = try SharedJSONCodec.encode(list)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [[String: Any]]) ?? []
        let updated: SettingsData = try await callAPI("/api/settings", method: "PUT", body: ["customHarnesses": raw])
        applySettings(updated)
        resetModelsCache()
        if let refreshed = try? await loadSettings(fresh: true) {
            return refreshed
        }
        return updated
    }
}

private enum QuotaCacheStore {
    static let defaultsKey = "pebble.quotaCache.v1"
    nonisolated(unsafe) static var memory: [String: HarnessQuotasResp]?
}

extension HubStore {
    func cachedHarnessQuotas() -> [String: HarnessQuotasResp] {
        if let mem = QuotaCacheStore.memory {
            return mem
        }
        if !ephemeralPrefs,
           let data = UserDefaults.standard.data(forKey: QuotaCacheStore.defaultsKey),
           let decoded = try? SharedJSONCodec.decode([String: HarnessQuotasResp].self, from: data) {
            QuotaCacheStore.memory = decoded
            return decoded
        }
        QuotaCacheStore.memory = [:]
        return [:]
    }

    func saveCachedHarnessQuotas(_ map: [String: HarnessQuotasResp]) {
        QuotaCacheStore.memory = map
        guard !ephemeralPrefs else { return }
        if let encoded = try? SharedJSONCodec.encode(map) {
            UserDefaults.standard.set(encoded, forKey: QuotaCacheStore.defaultsKey)
        }
    }

    func loadHarnessQuotas(fresh: Bool = false, peerId: String? = nil) async throws -> HarnessQuotasResp {
        var params: [String] = []
        if fresh { params.append("fresh=1") }
        if let peerId, !peerId.isEmpty { params.append("peerId=\(enc(peerId))") }
        let suffix = params.isEmpty ? "" : "?\(params.joined(separator: "&"))"
        return try await callAPI("/api/harnesses/quota\(suffix)")
    }
}
