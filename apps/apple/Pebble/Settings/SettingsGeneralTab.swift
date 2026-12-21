import SwiftUI
struct SettingsGeneralTab: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @State private var notesExpanded = false; @State private var trashLoading = false; @State private var trashLoaded = false; @State private var trashBusyId: String? = nil; @State private var pendingPurgeBot: TrashedBotSummary? = nil; @State private var showDebugLogs = false; @State private var diagUploading = false; @State private var diagUploadNotice = ""; @State private var uiModeCustomExpanded = false; @State private var showSyncAllConfirm = false
    private static let isoFractionalFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private static let isoBasicFormatter = ISO8601DateFormatter()
    private static let checkedAtDateFormatter: DateFormatter = {
        let df = DateFormatter()
        df.dateStyle = .short
        df.timeStyle = .short
        return df
    }()
    var body: some View {
        let devDiag = hub.resolvedUIMode.enabled("devDiag")
        appearanceSection
        if hub.isConnected { uiModeSection; messagingSection; primaryBotSection; botTrashSection }
        notificationsSection
        if hub.isConnected && hub.supports("update.check") { updateSection }
        if !hub.isConnected || (hub.supports("debug.logs") && devDiag) { diagnosticsSection }
        aboutSection
            .sheet(isPresented: $showDebugLogs) {
                SettingsDiagnosticsSheet(onClose: { showDebugLogs = false }).hubSheetFrame(width: 640, height: 520)
            }.alert(hub.t("botTrashPurgeTitle", ["name": pendingPurgeBot?.name ?? ""]), isPresented: Binding(get: { pendingPurgeBot != nil }, set: { if !$0 { pendingPurgeBot = nil } })) {
                Button(hub.t("cancel"), role: .cancel) { pendingPurgeBot = nil }
                Button(hub.t("botTrashPurge"), role: .destructive) {
                    guard let target = pendingPurgeBot else { return }; pendingPurgeBot = nil; trashBusyId = target.id
                    Task {
                        try? await hub.purgeTrashedBot(target.id)
                        trashBusyId = nil
                    }
                }
            } message: { Text(hub.t("botTrashPurgeDesc")) }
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
                        .buttonStyle(.plain)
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
            .buttonStyle(.plain)

            if uiModeCustomExpanded {
                ForEach(Self.chatDetailFlagItems, id: \.key) { item in
                    Toggle(isOn: Binding(
                        get: { resolved.chatFlag(item.key) },
                        set: { next in Task { await setChatDetailFlag(item.key, enabled: next) } }
                    )) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hub.t(item.titleKey)).font(AppFont.font(.body)).foregroundStyle(p.text)
                            Text(hub.t(item.descKey)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }.tint(p.sageInk)
                }
            }
        } header: { Text(hub.t("chatDetailSection")) }

        Section {
            Toggle(isOn: Binding(
                get: { resolved.showDeveloperSettings },
                set: { next in Task { await setUIModePreset(next ? "developer" : "focus") } }
            )) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("settingsShowDevLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                    Text(hub.t("settingsShowDevDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
            }.tint(p.sageInk)

            if isMultiNode && !localId.isEmpty {
                Toggle(isOn: Binding(
                    get: { hasLocalOverride },
                    set: { next in Task { await toggleLocalUIModeOverride(next) } }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeLocalOverrideLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(hub.t("uiModeLocalOverrideDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }.tint(p.sageInk)
                LabeledContent {
                    Button(hub.t("uiModeSyncAllBtn")) {
                        if overrideCount > 0 {
                            showSyncAllConfirm = true
                        } else {
                            Task { await syncUIModeToAllNodes() }
                        }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("uiModeSyncAllLabel")).font(AppFont.font(.body)).foregroundStyle(p.text)
                        Text(overrideCount > 0
                             ? hub.t("uiModeSyncAllOverridesCount", ["count": overrideCount])
                             : hub.t("uiModeSyncAllDesc"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
            }
        } header: { Text(hub.t("settingsExposureSection")) } footer: {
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
    @ViewBuilder private var primaryBotSection: some View {
        if !hub.bots.isEmpty {
            let currentPrimary = hub.settings?.primaryBotId ?? hub.bots.first(where: { $0.isPrimaryBot })?.id ?? hub.bots.first?.id ?? ""; let options: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }
            Section {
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
                    options: options
                )
            } footer: { Text(hub.t("primaryBotDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
        }
    }
    private func trashRemainingText(_ remSec: Int) -> String { if remSec >= 86400 { let days = max(1, (remSec + 86399) / 86400); return hub.t("botTrashDaysLeft", ["days": days]) }; let hours = max(1, (remSec + 3599) / 3600); return hub.t("botTrashHoursLeft", ["hours": hours]) }
    private var botTrashSection: some View {
        Section {
            if trashLoading && hub.trashedBots.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            } else if hub.trashedBots.isEmpty { VStack(alignment: .leading, spacing: 2) { Text(hub.t("botTrashEmpty")).font(AppFont.font(.body)).foregroundStyle(p.text); Text(hub.t("botTrashSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute) } } else {
                ForEach(hub.trashedBots) { item in
                    HStack(spacing: 10) {
                        BotAvatar(id: item.id, size: 28, avatar: item.avatar, color: item.color); VStack(alignment: .leading, spacing: 2) { Text(item.name).font(AppFont.font(.body)).foregroundStyle(p.text).lineLimit(1); Text("\(item.id) · \(trashRemainingText(item.remainingSec))").font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }; Spacer(minLength: 8)
                        Button(hub.t("botTrashRestore")) { trashBusyId = item.id; Task { _ = try? await hub.restoreTrashedBot(item.id); trashBusyId = nil } }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(trashBusyId == item.id)
                        Button(hub.t("botTrashPurge"), role: .destructive) { pendingPurgeBot = item }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(trashBusyId == item.id)
                    }
                }
            }
        } header: { Text(hub.t("botTrashSection")) } footer: { if !hub.trashedBots.isEmpty { Text(hub.t("botTrashSubtitle")).font(AppFont.font(.caption)).foregroundStyle(p.mute) } }.task {
            guard !trashLoaded else { return }
            let spinnerTask = Task {
                try? await Task.sleep(for: .milliseconds(150))
                if !Task.isCancelled && !trashLoaded { trashLoading = true }
            }
            _ = try? await hub.loadTrashedBots()
            spinnerTask.cancel()
            trashLoaded = true
            trashLoading = false
        }
    }
    private var messagingSection: some View {
        let mode = hub.settings?.defaultRunningSendMode == "queue" ? "queue" : "steer"
        let strictIso = hub.settings?.strictHarnessIsolation ?? true
        let showDev = hub.resolvedUIMode.enabled("devDiag")
        return Section {
            HubMenuPicker(title: hub.t("runningSendModeLabel"), selection: Binding(get: { mode }, set: { next in Task { try? await hub.setDefaultRunningSendMode(next) } }), options: [("steer", hub.t("runningSendModeSteer")), ("queue", hub.t("runningSendModeQueue"))])
            if showDev {
                Toggle(hub.t("strictHarnessIsolationLabel"), isOn: Binding(get: { strictIso }, set: { next in Task { try? await hub.setStrictHarnessIsolation(next) } })).tint(p.sageInk)
            }
        } footer: {
            let desc = mode == "queue" ? hub.t("runningSendModeQueueDesc") : hub.t("runningSendModeSteerDesc")
            Text(showDev ? (desc + "\n" + hub.t("strictHarnessIsolationSub")) : desc).font(AppFont.font(.caption)).foregroundStyle(p.mute)
        }
    }
    private var appearanceSection: some View {
        @Bindable var h = hub
        return Section(hub.t("appearance")) {
            HubSegmentedPicker(selection: $h.themePref, options: [("system", hub.t("followSystem")), ("light", hub.t("themeLight")), ("dark", hub.t("themeDark"))])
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
    private var notificationsSection: some View { let pm = PushManager.shared; let granted = pm.isAuthorized; return Section(hub.t(platformNotificationSectionTitleKey)) { Toggle(hub.t("pushSystemPerm"), isOn: Binding(get: { granted }, set: { next in if next { if pm.authStatus == .denied { if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) } } else { Task { await pm.requestPermissionAndRegister() } } } else { if let u = platformNotificationSettingsURL { openSystemSettingsURL(u) } } })).tint(p.sageInk).task { await pm.refreshAuthorizationStatus() }; PlatformNotificationExtrasRows() } }
    @ViewBuilder private var updateSection: some View {
        let st = hub.updateStatus; let isApplying = st?.isApplying ?? false; let checking = hub.updateChecking || st?.state == "checking"; let hasUpdate = hub.effectiveHasUpdate; let canSelfUpdate = hub.supports("update.apply") && (st?.selfUpdateSupported ?? false); let latest = st?.latest; let checkedStr = formattedCheckedAt(st?.checkedAt); let autoCheck = st?.config.autoCheck ?? true; let autoFollowPeers = st?.config.autoFollowPeers ?? true; let interval = st?.config.interval ?? "6h"; let channel = st?.config.channel ?? "stable"
        Section {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    updateStatusLabel(st: st, isApplying: isApplying, hasUpdate: hasUpdate, checkedStr: checkedStr)
                    Spacer()
                    updateStatusAction(st: st, isApplying: isApplying, checking: checking)
                }
                VStack(alignment: .leading, spacing: 8) {
                    updateStatusLabel(st: st, isApplying: isApplying, hasUpdate: hasUpdate, checkedStr: checkedStr)
                    updateStatusAction(st: st, isApplying: isApplying, checking: checking)
                }.frame(maxWidth: .infinity, alignment: .leading)
            }
            if !isApplying && hasUpdate && canSelfUpdate {
                Button {
                    Task { await hub.applyUpdate() }
                } label: { Label(hub.t("updateApplyBtn"), systemImage: "arrow.down.circle") }
                .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground().controlSize(platformControlSize)
            }
            if hasUpdate, let latest, let url = validatedExternalWebURL(latest.url) {
                Link(destination: url) {
                    HStack {
                        Text(hub.t("updateViewRelease")).foregroundStyle(p.text)
                        Spacer()
                        Image(systemName: "arrow.up.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                    }.frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                }
            }
            if hasUpdate, let notes = latest?.notes, !notes.isEmpty { DisclosureGroup(hub.t("updateReleaseNotes"), isExpanded: $notesExpanded) { Text(notes).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled).padding(.top, 6) } }
        } header: { Text(hub.t("updateSection")) } footer: {
            if !checkedStr.isEmpty { Text(hub.t("updateLastChecked", ["time": checkedStr])) }
        }
        .task {
            if hub.updateStatus == nil { await hub.refreshUpdateStatus() }
        }
        if st != nil && hub.resolvedUIMode.enabled("devDiag") {
            Section {
                Toggle(hub.t("updateAutoCheck"), isOn: Binding(get: { autoCheck }, set: { next in Task { await hub.saveUpdateConfig(autoCheck: next) } })).tint(p.sageInk)
                Toggle(hub.t("updateAutoFollowPeers"), isOn: Binding(get: { autoFollowPeers }, set: { next in Task { await hub.saveUpdateConfig(autoFollowPeers: next) } })).tint(p.sageInk)
                if autoCheck { HubMenuPicker(title: hub.t("updateInterval"), selection: Binding(get: { interval }, set: { next in Task { await hub.saveUpdateConfig(interval: next) } }), options: [ ("30m", hub.t("updateInterval_30m")), ("1h", hub.t("updateInterval_1h")), ("6h", hub.t("updateInterval_6h")), ("24h", hub.t("updateInterval_24h")) ]) }
                HubMenuPicker(title: hub.t("updateChannel"), selection: Binding(get: { channel }, set: { next in Task { await hub.saveUpdateConfig(channel: next) } }), options: [("stable", hub.t("updateChannel_stable")), ("prerelease", hub.t("updateChannel_prerelease"))])
            }
        }
    }
    private func updateApplyingText(_ st: UpdateStatus) -> String { let ver: String; if let tv = st.targetVersion, !tv.isEmpty { ver = "v\(tv)" } else if let latest = st.latest { ver = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag } else { ver = "" }; switch st.state { case "downloading": if let peer = st.sourcePeer, !peer.isEmpty { return hub.t("updateDownloadingFromPeer", ["version": ver, "peer": peer, "progress": st.progress ?? 0]) }; return hub.t("updateDownloading", ["version": ver, "progress": st.progress ?? 0]); case "verifying": return hub.t("updateVerifying", ["version": ver]); case "waiting_idle": let sec = max(st.drain?.idleSeconds ?? 0, 1); let active = max(st.drain?.total ?? 0, 0); if active > 0 { return hub.t("updateWaitingIdleBusy", ["count": active, "seconds": sec]) }; return hub.t("updateWaitingIdle", ["seconds": sec]); case "draining": return hub.t("updateDraining", ["count": max(st.drain?.total ?? 0, 0)]); case "restarting": return hub.t("updateRestarting"); default: return "" } }
    @ViewBuilder private func updateStatusLabel(st: UpdateStatus?, isApplying: Bool, hasUpdate: Bool, checkedStr: String) -> some View {
        if isApplying, let st {
            VStack(alignment: .leading, spacing: 4) {
                Text(updateApplyingText(st)).font(AppFont.font(.secondary)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                if (st.state == "draining" || st.state == "waiting_idle"), let drain = st.drain, drain.pendingInputs > 0 { Text(hub.t("updateDrainingPendingInputs", ["count": drain.pendingInputs])).font(AppFont.font(.caption)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) }
            }
        } else if hasUpdate, let latest = st?.latest {
            let verLabel = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag
            Tag(text: hub.t("updateAvailableTag", ["version": verLabel]), bg: p.sage, fg: p.sageInk)
        } else if st?.state == "error" {
            Text(updateErrorText(st)).font(AppFont.font(.secondary)).foregroundStyle(p.danger).fixedSize(horizontal: false, vertical: true)
        } else {
            Text(checkedStr.isEmpty ? hub.t("updateNeverChecked") : hub.t("updateUpToDate")).font(AppFont.font(.body)).foregroundStyle(p.text2)
        }
    }
    @ViewBuilder private func updateStatusAction(st: UpdateStatus?, isApplying: Bool, checking: Bool) -> some View {
        if isApplying {
            if st?.state == "restarting" {
                ProgressView().controlSize(platformInlineProgressControlSize)
            } else {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Button(hub.t("updateCancelBtn")) {
                        Task { await hub.cancelUpdate() }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                }
            }
        } else if checking {
            ProgressView().controlSize(platformInlineProgressControlSize)
        } else {
            Button {
                Task { await hub.checkForUpdates() }
            } label: { Text(hub.t("updateCheckBtn")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).frame(minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless)
        }
    }
    private func updateErrorText(_ st: UpdateStatus?) -> String { switch st?.errorCode { case "rate_limited": return hub.t("updateErrRateLimited"); case "network_error": return hub.t("updateErrNetwork"); case "self_update_unsupported": return hub.t("updateErrUnsupported"); case "not_writable": return hub.t("updateErrNotWritable"); case "asset_not_found": return hub.t("updateErrAssetNotFound"); case "bundle_incompatible": return hub.t("updateErrBundleIncompatible"); case "peer_unavailable": return hub.t("updateErrPeerUnavailable"); case "checksum_mismatch": return hub.t("updateErrChecksum"); case "verify_failed": return hub.t("updateErrVerify"); case "drain_timeout": return hub.t("updateErrDrainTimeout"); case "apply_failed": return hub.t("updateErrApply"); case "local_update_forbidden": return hub.t("updateErrLocalForbidden"); case "invalid_local_artifact": return hub.t("updateErrInvalidLocal"); default: let msg = st?.error ?? ""; return msg.isEmpty ? hub.t("updateErrGeneric") : msg } }; private func formattedCheckedAt(_ iso: String?) -> String { guard let iso, !iso.isEmpty else { return "" }; let date = Self.isoFractionalFormatter.date(from: iso) ?? Self.isoBasicFormatter.date(from: iso); guard let date else { return iso }; return Self.checkedAtDateFormatter.string(from: date) }
    private var diagnosticsSection: some View {
        let canSyncLogs = hub.isConnected && hub.supports("debug.logs")
        return Section {
            FlowLayout(spacing: 8) {
                Button(hub.t("debugLogsOpenBtn")) { showDebugLogs = true }
                .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground().controlSize(platformControlSize)
                Button(hub.t("debugLogsUploadBtn")) { diagUploading = true; diagUploadNotice = ""; Task { let n = await ClientDiagnosticsLogger.shared.flushNow(includeRecentIfEmpty: true); diagUploadNotice = hub.t("debugLogsUploaded", ["n": n]); diagUploading = false } }
                .buttonStyle(.bordered).controlSize(platformControlSize).disabled(diagUploading || !canSyncLogs)
            }
            if !diagUploadNotice.isEmpty { Text(diagUploadNotice).font(AppFont.font(.caption)).foregroundStyle(p.text2) }
        } header: { Text(hub.t("debugLogsSection")) } footer: { Text(hub.t("debugLogsDesc")) }
    }
    private var aboutSection: some View {
        Section {
            LabeledContent(hub.t("appVersionLbl")) { Text(platformAppVersionString).foregroundStyle(p.text2).textSelection(.enabled) }
            Link(destination: platformClientUpdateURL) { HStack { Text(hub.t(platformClientUpdateBtnKey)).foregroundStyle(p.accent); Spacer(); Image(systemName: "arrow.up.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true) }.frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle()) }
            LabeledContent(hub.t("serverVersionLbl")) { Text(formatVersionWithCommit(hub.serverInfo?.version, commit: hub.serverInfo?.commit)).foregroundStyle(p.text2).textSelection(.enabled) }
            Link(destination: URL(string: "https://github.com/jarvisluk/Pebble-Bot")!) { HStack { Text(hub.t("openSourceLinkBtn")).foregroundStyle(p.text); Spacer(); Image(systemName: "arrow.up.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true) }.frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle()) }
        } header: { Text(hub.t("aboutSection")) } footer: { Text(hub.t("openSourceDesc")) }
    }
}
