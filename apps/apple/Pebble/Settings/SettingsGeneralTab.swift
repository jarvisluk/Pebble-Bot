import SwiftUI

struct SettingsGeneralTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @State private var uiModeCustomExpanded = false
    @State private var showSyncAllConfirm = false

    private static let chatDetailLevels: [(key: String, titleKey: String, descKey: String)] = [
        ("minimal", "chatDetailMinimal", "chatDetailMinimalDesc"),
        ("compact", "chatDetailCompact", "chatDetailCompactDesc"),
        ("standard", "chatDetailStandard", "chatDetailStandardDesc"),
        ("detailed", "chatDetailDetailed", "chatDetailDetailedDesc"),
    ]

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
                    ("zh-CN", "简体中文"), // i18n:allow-cjk
                    ("en", "English"),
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
            PlatformNotificationExtrasRows()
        }
    }

    @ViewBuilder
    private var conversationSection: some View {
        let mode = hub.settings?.defaultRunningSendMode == "queue" ? "queue" : "steer"
        let modeDesc = mode == "queue" ? hub.t("runningSendModeQueueDesc") : hub.t("runningSendModeSteerDesc")
        let currentPrimary = hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? hub.bots.first?.id ?? ""
        let botOptions: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }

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
        } header: {
            Text(hub.t("conversationSection"))
        } footer: {
            Text(hub.bots.isEmpty ? modeDesc : "\(modeDesc)\n\(hub.t("primaryBotDesc"))")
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
        let activeLevel = Self.chatDetailLevels[activeIdx]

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
                    value: Binding<Double>(
                        get: { Double(activeIdx) },
                        set: { val in
                            let idx = min(max(Int(val.rounded()), 0), Self.chatDetailLevels.count - 1)
                            let target = Self.chatDetailLevels[idx].key
                            if target != resolved.chatDetail || resolved.chatCustom {
                                Task { await setChatDetailLevel(target) }
                            }
                        }
                    ),
                    in: 0...Double(Self.chatDetailLevels.count - 1),
                    step: 1
                )
                .tint(p.accent)
                HStack {
                    ForEach(Array(Self.chatDetailLevels.enumerated()), id: \.element.key) { idx, item in
                        Button {
                            Task { await setChatDetailLevel(item.key) }
                        } label: {
                            Text(hub.t(item.titleKey))
                                .font(AppFont.font(.caption, weight: idx == activeIdx ? .semibold : .regular))
                                .foregroundStyle(idx == activeIdx ? p.text : p.mute)
                        }
                        .buttonStyle(.borderless)
                        if idx < Self.chatDetailLevels.count - 1 {
                            Spacer(minLength: 4)
                        }
                    }
                }
                Text("\(hub.t(activeLevel.titleKey)): \(hub.t(activeLevel.descKey))")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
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
