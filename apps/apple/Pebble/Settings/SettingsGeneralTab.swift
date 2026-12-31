import SwiftUI

struct PushCategoriesDTO: Codable, Equatable {
    var bot: Bool = true
    var approvalsAndTakeover: Bool = true
    var projectSync: Bool = true
    var quota: Bool = true
    var systemAndMesh: Bool = true
}

extension HubStore {
    func loadPushCategories() async throws -> PushCategoriesDTO {
        try await callAPI("/api/push/categories")
    }

    func savePushCategories(_ cats: PushCategoriesDTO) async throws -> PushCategoriesDTO {
        let data = try SharedJSONCodec.encode(cats)
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
        return try await callAPI("/api/push/categories", method: "PUT", body: raw)
    }
}

struct SettingsGeneralTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @State private var uiModeCustomExpanded = false
    @State private var showSyncAllConfirm = false
    @State private var chatDetailSliderValue: Double = 1
    @State private var chatDetailDragging = false
    @State private var chatDetailPendingTarget: String?
    @State private var chatDetailLastSnappedIdx: Int = -1
    @State private var chatDetailHapticSeq: Int = 0
    @State private var pushCats = PushCategoriesDTO()
    @State private var pushCatsLoaded = false
    @State private var pushCatsSaving = false

    private static let chatDetailLevels: [(key: String, titleKey: String, descKey: String)] = [
        ("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
        ("compact", "chatDetailCompact", "chatDetailCompactDesc"),
        ("standard", "chatDetailStandard", "chatDetailStandardDesc"),
        ("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
    ]

    private static func clampedChatDetailIndex(_ raw: Double) -> Int {
        min(max(Int(raw.rounded()), 0), chatDetailLevels.count - 1)
    }

    private static let chatDetailFlagItems: [(key: String, titleKey: String, descKey: String)] = [
        ("tools", "chatDetailFlagTools", "chatDetailFlagToolsDesc"),
        ("thinking", "chatDetailFlagThinking", "chatDetailFlagThinkingDesc"),
        ("subagents", "chatDetailFlagSubagents", "chatDetailFlagSubagentsDesc"),
        ("usageMetrics", "chatDetailFlagUsageMetrics", "chatDetailFlagUsageMetricsDesc"),
        ("contextCache", "chatDetailFlagContextCache", "chatDetailFlagContextCacheDesc"),
        ("devChips", "chatDetailFlagDevChips", "chatDetailFlagDevChipsDesc"),
    ]

    private var localNodeIdForUIMode: String {
        (hub.settings?.node?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        appearanceSection
        notificationsSection
        if hub.isConnected {
            conversationSection
            uiModeSection
        }
        Color.clear
            .frame(height: 0)
            .listRowBackground(Color.clear)
            .hubChromelessFormRow()
            .alert(hub.t("uiModeSyncAllConfirmTitle"), isPresented: $showSyncAllConfirm) {
                Button(hub.t("cancel"), role: .cancel) {}
                Button(hub.t("uiModeSyncAllConfirmBtn"), role: .destructive) {
                    Task { await syncUIModeToAllNodes() }
                }
            } message: {
                let ovIds = Array((hub.settings?.uiMode?.nodeOverrides ?? [:]).keys).sorted()
                let names = ovIds.map { id in
                    let raw = hub.nodes.first(where: { $0.id == id })?.name ?? ""
                    return raw.isEmpty ? id : raw
                }.joined(separator: ", ")
                Text(hub.t("uiModeSyncAllConfirmMsg", ["count": ovIds.count, "nodes": names]))
            }
    }

    private var appearanceSection: some View {
        @Bindable var h = hub
        return Section(hub.t("appearance")) {
            HubSegmentedPicker(
                selection: $h.themePref,
                options: [
                    ("system", hub.t("followSystem")),
                    ("light", hub.t("themeLight")),
                    ("dark", hub.t("themeDark")),
                ]
            )
            HubMenuPicker(
                title: hub.t("language"),
                selection: $h.langPref,
                options: [
                    ("system", hub.t("followSystem")),
                    ("en", "English"),
                    ("zh-CN", "简体中文"), // i18n:allow-cjk
                    ("zh-TW", "繁體中文"), // i18n:allow-cjk
                    ("ja", "日本語"), // i18n:allow-cjk
                    ("ko", "한국어"), // i18n:allow-cjk
                    ("ru", "Русский"),
                    ("es", "Español"),
                    ("fr", "Français"),
                    ("de", "Deutsch"),
                ]
            )
            PlatformMacMenuBarRow()
        }
    }

    private var notificationsSection: some View {
        let pm = PushManager.shared
        let granted = pm.isAuthorized
        return Section(hub.t(platformNotificationSectionTitleKey)) {
            Toggle(
                hub.t("pushSystemPerm"),
                isOn: Binding(
                    get: { granted },
                    set: { next in
                        if next {
                            if pm.authStatus == .denied {
                                if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) }
                            } else {
                                Task { await pm.requestPermissionAndRegister() }
                            }
                        } else {
                            if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) }
                        }
                    }
                )
            )
            .tint(p.sageInk)
            .task { await pm.refreshAuthorizationStatus() }
            .task(id: hub.isConnected) { await loadPushCategoriesIfNeeded() }
            PlatformNotificationExtrasRows()
            if hub.isConnected && pushCatsLoaded {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("pushCategoriesTitle"))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text2)
                    Text(hub.t("pushCategoriesHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                pushCategoryToggle("pushCatBot", keyPath: \.bot)
                pushCategoryToggle("pushCatApprovals", keyPath: \.approvalsAndTakeover)
                pushCategoryToggle("pushCatProjectSync", keyPath: \.projectSync)
                pushCategoryToggle("pushCatQuota", keyPath: \.quota)
                pushCategoryToggle("pushCatSystem", keyPath: \.systemAndMesh)
            }
        }
    }

    private func pushCategoryToggle(_ titleKey: String, keyPath: WritableKeyPath<PushCategoriesDTO, Bool>) -> some View {
        Toggle(
            hub.t(titleKey),
            isOn: Binding(
                get: { pushCats[keyPath: keyPath] },
                set: { nextVal in
                    var next = pushCats
                    next[keyPath: keyPath] = nextVal
                    Task { await savePushCategories(next) }
                }
            )
        )
        .tint(p.sageInk)
        .disabled(pushCatsSaving)
    }

    private func loadPushCategoriesIfNeeded() async {
        guard hub.isConnected else {
            pushCatsLoaded = false
            return
        }
        if let remote = try? await hub.loadPushCategories() {
            pushCats = remote
            pushCatsLoaded = true
        } else {
            pushCatsLoaded = false
        }
    }

    private func savePushCategories(_ next: PushCategoriesDTO) async {
        let prev = pushCats
        pushCats = next
        pushCatsSaving = true
        defer { pushCatsSaving = false }
        do {
            pushCats = try await hub.savePushCategories(next)
            hub.showToast(hub.t("pushCategoriesSaved"))
        } catch {
            pushCats = prev
            hub.showToast(hub.t("pushCategoriesSaveFailed"))
        }
    }

    @ViewBuilder
    private var conversationSection: some View {
        let mode = hub.settings?.defaultRunningSendMode == "queue" ? "queue" : "steer"
        let modeDesc = mode == "queue" ? hub.t("runningSendModeQueueDesc") : hub.t("runningSendModeSteerDesc")
        let predictionsOn = hub.settings?.composerPredictionsEnabled ?? true
        let currentPrimary = hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? hub.bots.first?.id ?? ""
        let botOptions: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }
        let currentTz = (hub.settings?.defaultTimezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let detectedTz = hub.detectedTimezone.trimmingCharacters(in: .whitespacesAndNewlines)
        let tzOptions: [(String, String)] = {
            var out: [(String, String)] = [("", hub.t("defaultTimezoneFollowNode"))]
            var seen = Set<String>([""])
            for candidate in [currentTz, detectedTz] + commonIANATimezones {
                let s = candidate.trimmingCharacters(in: .whitespacesAndNewlines)
                if !s.isEmpty && seen.insert(s).inserted {
                    out.append((s, s))
                }
            }
            return out
        }()

        Section {
            HubMenuPicker(
                title: hub.t("runningSendModeLabel"),
                selection: Binding(
                    get: { mode },
                    set: { next in Task { try? await hub.setDefaultRunningSendMode(next) } }
                ),
                options: [
                    ("steer", hub.t("runningSendModeSteer")),
                    ("queue", hub.t("runningSendModeQueue")),
                ]
            )
            Toggle(
                hub.t("composerPredictionsLabel"),
                isOn: Binding(
                    get: { predictionsOn },
                    set: { next in Task { try? await hub.setComposerPredictionsEnabled(next) } }
                )
            )
            .tint(p.sageInk)
            .accessibilityIdentifier("settings.general.composerPredictions")
            if predictionsOn && !ComposerPredictionLogic.isBackgroundModelConfigured(hub.settings?.backgroundModel) {
                HStack(alignment: .center, spacing: 10) {
                    Text(hub.t("composerPredictionBgModelMissing"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 4)
                    Button(hub.t("bgModelOpenModelsSettings")) {
                        router.modelsSubTab = .routing
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityIdentifier("settings.general.composerPredictionsOpenModels")
                }
                .accessibilityIdentifier("settings.general.composerPredictionsBgHint")
            }
            if !hub.bots.isEmpty {
                HubMenuPicker(
                    title: hub.t("primaryBotLabel"),
                    selection: Binding<String>(
                        get: { currentPrimary },
                        set: { next in
                            Task { @MainActor in
                                try? await hub.setPrimaryBot(next)
                            }
                        }
                    ),
                    options: botOptions
                )
            }
            HubMenuPicker(
                title: hub.t("defaultTimezoneLabel"),
                selection: Binding<String>(
                    get: { currentTz },
                    set: { next in
                        Task { @MainActor in
                            do {
                                try await hub.setDefaultTimezone(next)
                                hub.showToast(hub.t("defaultTimezoneSaved"))
                            } catch {
                                hub.showToast(errText(error, hub.t("defaultTimezoneSaveFailed")))
                            }
                        }
                    }
                ),
                options: tzOptions
            )
            .disabled(hub.timezoneSwitching)
            if !detectedTz.isEmpty && detectedTz != currentTz {
                Button(hub.t("defaultTimezoneUseDevice", ["tz": detectedTz])) {
                    Task { @MainActor in
                        do {
                            try await hub.setDefaultTimezone(detectedTz)
                            hub.showToast(hub.t("defaultTimezoneSaved"))
                        } catch {
                            hub.showToast(errText(error, hub.t("defaultTimezoneSaveFailed")))
                        }
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(hub.timezoneSwitching)
            }
        } header: {
            Text(hub.t("conversationSection"))
        } footer: {
            Text(
                hub.bots.isEmpty
                    ? "\(modeDesc)\n\(hub.t("composerPredictionsDesc"))\n\(hub.t("defaultTimezoneDesc"))"
                    : "\(modeDesc)\n\(hub.t("composerPredictionsDesc"))\n\(hub.t("primaryBotDesc"))\n\(hub.t("defaultTimezoneDesc"))"
            )
            .font(AppFont.font(.caption))
            .foregroundStyle(p.mute)
        }
    }

    @ViewBuilder
    private var uiModeSection: some View {
        let resolved = hub.resolvedUIMode
        let isMultiNode = hub.nodes.count > 1
        let overrideCount = hub.settings?.uiMode?.nodeOverrides?.count ?? 0
        let localId = localNodeIdForUIMode
        let hasLocalOverride = !localId.isEmpty && (hub.settings?.uiMode?.nodeOverrides?[localId] != nil)
        let activeIdx = Self.chatDetailLevels.firstIndex(where: { $0.key == resolved.chatDetail }) ?? 1
        let pendingIdx = chatDetailPendingTarget.flatMap { target in
            Self.chatDetailLevels.firstIndex(where: { $0.key == target })
        }
        let displayIdx = chatDetailDragging
            ? Self.clampedChatDetailIndex(chatDetailSliderValue)
            : (pendingIdx ?? activeIdx)
        let displayLevel = Self.chatDetailLevels[displayIdx]

        Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("chatDetailSection")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("chatDetailSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                    Spacer(minLength: 8)
                    if resolved.chatCustom {
                        Tag(text: hub.t("chatDetailCustomTag"), bg: p.sage, fg: p.sageInk)
                    }
                }
                Slider(
                    value: $chatDetailSliderValue,
                    in: 0...Double(Self.chatDetailLevels.count - 1),
                    onEditingChanged: { editing in
                        if editing {
                            chatDetailDragging = true
                            chatDetailLastSnappedIdx = Self.clampedChatDetailIndex(chatDetailSliderValue)
                        } else {
                            chatDetailDragging = false
                            let idx = Self.clampedChatDetailIndex(chatDetailSliderValue)
                            let target = Self.chatDetailLevels[idx].key
                            withAnimation(.snappy(duration: 0.16)) {
                                chatDetailSliderValue = Double(idx)
                            }
                            if target != resolved.chatDetail || resolved.chatCustom {
                                Task { await setChatDetailLevel(target) }
                            }
                        }
                    }
                )
                .tint(p.accent)
                .onChange(of: chatDetailSliderValue) { _, newValue in
                    guard chatDetailDragging else { return }
                    let snapped = Self.clampedChatDetailIndex(newValue)
                    if snapped != chatDetailLastSnappedIdx {
                        chatDetailLastSnappedIdx = snapped
                        chatDetailHapticSeq &+= 1
                    }
                }
                .sensoryFeedback(.selection, trigger: chatDetailHapticSeq)
                .onAppear {
                    let seed = pendingIdx ?? activeIdx
                    chatDetailSliderValue = Double(seed)
                    chatDetailLastSnappedIdx = seed
                }
                .onChange(of: activeIdx) { _, nextIdx in
                    if !chatDetailDragging && chatDetailPendingTarget == nil {
                        chatDetailSliderValue = Double(nextIdx)
                        chatDetailLastSnappedIdx = nextIdx
                    }
                }
                HStack {
                    ForEach(Array(Self.chatDetailLevels.enumerated()), id: \.element.key) { idx, item in
                        Button {
                            withAnimation(.snappy(duration: 0.16)) {
                                chatDetailSliderValue = Double(idx)
                            }
                            if idx != chatDetailLastSnappedIdx {
                                chatDetailLastSnappedIdx = idx
                                chatDetailHapticSeq &+= 1
                            }
                            Task { await setChatDetailLevel(item.key) }
                        } label: {
                            Text(hub.t(item.titleKey))
                                .font(AppFont.font(.caption, weight: idx == displayIdx ? .semibold : .regular))
                                .foregroundStyle(idx == displayIdx ? p.text : p.mute)
                        }
                        .buttonStyle(.borderless)
                        if idx < Self.chatDetailLevels.count - 1 {
                            Spacer(minLength: 4)
                        }
                    }
                }
                Text("\(hub.t(displayLevel.titleKey)): \(hub.t(displayLevel.descKey))")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2, reservesSpace: true)
            }
            .padding(.vertical, 2)

            Button {
                withAnimation(.easeInOut(duration: 0.16)) {
                    uiModeCustomExpanded.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("chatDetailAdvancedToggle"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text)
                    Spacer(minLength: 8)
                    Text(hub.t(uiModeCustomExpanded ? "uiModeHideCustom" : "uiModeShowCustom"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.accent)
                    Image(systemName: uiModeCustomExpanded ? "chevron.up" : "chevron.down")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(p.accent)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)

            if uiModeCustomExpanded {
                ForEach(Self.chatDetailFlagItems, id: \.key) { item in
                    Toggle(
                        isOn: Binding(
                            get: { resolved.chatFlag(item.key) },
                            set: { next in Task { await setChatDetailFlag(item.key, enabled: next) } }
                        )
                    ) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t(item.titleKey)).font(AppFont.font(.body)).foregroundStyle(p.text)
                            Text(hub.t(item.descKey)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }
                    .tint(p.sageInk)
                }
            }
        } header: {
            Text(hub.t("chatDetailSection"))
        }

        Section {
            Toggle(
                isOn: Binding(
                    get: { resolved.showDeveloperSettings },
                    set: { next in Task { await setUIModePreset(next ? "developer" : "focus") } }
                )
            ) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("settingsShowDevLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                    Text(hub.t("settingsShowDevDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
            }
            .tint(p.sageInk)

            if isMultiNode && !localId.isEmpty {
                Toggle(
                    isOn: Binding(
                        get: { hasLocalOverride },
                        set: { next in Task { await toggleLocalUIModeOverride(next) } }
                    )
                ) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeLocalOverrideLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("uiModeLocalOverrideDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
                .tint(p.sageInk)
                LabeledContent {
                    Button(hub.t("uiModeSyncAllBtn")) {
                        if overrideCount > 0 {
                            showSyncAllConfirm = true
                        } else {
                            Task { await syncUIModeToAllNodes() }
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeSyncAllLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(
                            overrideCount > 0
                                ? hub.t("uiModeSyncAllOverridesCount", ["count": overrideCount])
                                : hub.t("uiModeSyncAllDesc")
                        )
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    }
                }
            }
        } header: {
            Text(hub.t("settingsExposureSection"))
        } footer: {
            if resolved.legacyAutoDetected {
                Text(hub.t("uiModeLegacyHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            }
        }
    }

    private func setChatDetailLevel(_ level: String) async {
        chatDetailPendingTarget = level
        if let idx = Self.chatDetailLevels.firstIndex(where: { $0.key == level }) {
            chatDetailSliderValue = Double(idx)
            chatDetailLastSnappedIdx = idx
        }
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: resolved.mode, chatDetail: level, chatFlags: [:], categories: resolved.categories)
            ov.chatDetail = level
            ov.chatFlags = [:]
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = cfg.mode ?? resolved.mode
            cfg.chatDetail = level
            cfg.chatFlags = [:]
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
        if chatDetailPendingTarget == level {
            chatDetailPendingTarget = nil
            if !chatDetailDragging {
                let syncedIdx = Self.chatDetailLevels.firstIndex(where: { $0.key == hub.resolvedUIMode.chatDetail }) ?? 1
                chatDetailSliderValue = Double(syncedIdx)
                chatDetailLastSnappedIdx = syncedIdx
            }
        }
    }

    private func setChatDetailFlag(_ key: String, enabled: Bool) async {
        let resolved = hub.resolvedUIMode
        var nextFlags = resolved.chatFlags
        nextFlags[key] = enabled
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: resolved.mode, chatDetail: resolved.chatDetail, chatFlags: nextFlags, categories: resolved.categories)
            ov.chatDetail = resolved.chatDetail
            ov.chatFlags = nextFlags
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = cfg.mode ?? resolved.mode
            cfg.chatDetail = resolved.chatDetail
            cfg.chatFlags = nextFlags
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
    }

    private func setUIModePreset(_ nextMode: String) async {
        let mode = nextMode == "developer" ? "developer" : "focus"
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        let localId = localNodeIdForUIMode
        let isLocalOverride = hub.nodes.count > 1 && !localId.isEmpty && (cfg.nodeOverrides?[localId] != nil)
        if isLocalOverride {
            var ovs = cfg.nodeOverrides ?? [:]
            var ov = ovs[localId] ?? UIModeNodeOverride(mode: mode, chatDetail: resolved.chatDetail, chatFlags: resolved.chatCustom ? resolved.chatFlags : [:], categories: [:])
            ov.mode = mode
            ov.categories = [:]
            ovs[localId] = ov
            cfg.nodeOverrides = ovs
        } else {
            cfg.mode = mode
            cfg.chatDetail = cfg.chatDetail ?? resolved.chatDetail
            cfg.categories = [:]
            cfg.explicitlyChosen = true
            cfg.legacyAutoDetected = false
        }
        await hub.saveUIMode(cfg)
        hub.showToast(mode == "developer" ? hub.t("uiModeSwitchedDevToast") : hub.t("uiModeSwitchedFocusToast"))
    }

    private func toggleLocalUIModeOverride(_ enabled: Bool) async {
        let localId = localNodeIdForUIMode
        guard !localId.isEmpty else { return }
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        var ovs = cfg.nodeOverrides ?? [:]
        if enabled {
            ovs[localId] = UIModeNodeOverride(
                mode: resolved.mode,
                chatDetail: resolved.chatDetail,
                chatFlags: resolved.chatCustom ? resolved.chatFlags : [:],
                categories: resolved.categories
            )
        } else {
            ovs.removeValue(forKey: localId)
        }
        cfg.nodeOverrides = ovs.isEmpty ? nil : ovs
        await hub.saveUIMode(cfg)
    }

    private func syncUIModeToAllNodes() async {
        let resolved = hub.resolvedUIMode
        var cfg = hub.settings?.uiMode ?? UIModeConfig()
        cfg.mode = resolved.mode
        cfg.chatDetail = resolved.chatDetail
        cfg.chatFlags = resolved.chatCustom ? resolved.chatFlags : [:]
        cfg.categories = resolved.categories
        cfg.nodeOverrides = nil
        cfg.explicitlyChosen = true
        cfg.legacyAutoDetected = false
        await hub.saveUIMode(cfg)
        hub.showToast(hub.t("uiModeSyncAllDoneToast"))
    }
}
