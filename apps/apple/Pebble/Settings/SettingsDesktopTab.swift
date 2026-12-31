import SwiftUI

struct SettingsDesktopTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var targetHostId: String = ""
    var isConnectedHost: Bool = true
    var isOffline: Bool = false
    var hostSettings: HostSettingsResponse? = nil
    var onHostSettingsUpdated: ((HostSettingsResponse) -> Void)? = nil
    @Binding var error: String
    @Binding var saved: String

    @State private var deskPerms: [DesktopPermissionItem] = []
    @State private var deskPermsLoading = false
    @State private var permBusyId = ""
    @State private var attemptedPermIds: Set<String> = []
    @State private var permPollTask: Task<Void, Never>? = nil
    @State private var selectedIsSelf = true
    @State private var allowPeerView = true
    @State private var allowPeerControl = true
    @State private var optimisticPeerView: Bool? = nil
    @State private var optimisticPeerControl: Bool? = nil
    @State private var sharingBusy = false
    @State private var permBannerMsg = ""
    @State private var saveFeedbackSeq = 0

    private var resolvedTarget: String {
        let trimmed = targetHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            return trimmed.hasPrefix("host:") ? trimmed : "host:\(trimmed)"
        }
        return hub.defaultDesktopTargetId
    }

    private var peerIdParam: String? {
        if isConnectedHost { return nil }
        let trimmed = targetHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private var localEngineText: String {
        if let target = hub.desktopTargets.first(where: { $0.id == resolvedTarget }) ?? hub.desktopTargets.first(where: { $0.isSelf == true || $0.local == true }) ?? hub.desktopTargets.first {
            if let bk = target.backend, !bk.isEmpty { return bk }
            if target.supported == false { return hub.t("unavailable") }
        }
        return hub.isConnected ? "QUIC / H.265·H.264" : hub.t("checking")
    }

    var body: some View {
        desktopPermissionsSection
        desktopSharingSection
            .task(id: "\(hub.isConnected)|\(resolvedTarget)|\(isOffline)") {
                guard hub.isConnected else { return }
                syncFromHostSettings()
                if isOffline {
                    deskPerms = []
                    return
                }
                async let targetsTask: [DesktopTarget]? = try? await hub.refreshDesktopTargets()
                async let detailsTask: Void = loadTargetDetails(for: resolvedTarget)
                _ = await (targetsTask, detailsTask)
            }
            .onChange(of: hostSettings) { _, _ in
                syncFromHostSettings()
            }
            .onDisappear {
                permPollTask?.cancel()
                permPollTask = nil
            }
            .onReceive(NotificationCenter.default.publisher(for: platformAppDidBecomeActiveNotification)) { _ in
                guard hub.isConnected, !isOffline else { return }
                Task { await refreshPermissionsOnly(for: resolvedTarget, silent: true) }
            }
            .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var desktopPermissionsSection: some View {
        Section {
            LabeledContent(hub.t("localDesktopEngine")) {
                Text(localEngineText).foregroundStyle(.secondary)
            }
            if !permBannerMsg.isEmpty {
                Text(permBannerMsg).font(AppFont.font(.secondary)).foregroundStyle(p.danger)
            }
            if isConnectedHost && selectedIsSelf && PermissionsManager.shared.signatureChangedDetected && deskPerms.contains(where: { $0.id != "full_disk_access" && $0.status != "granted" && $0.status != "not_required" && $0.status != "unsupported" }) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(hub.t("permSignChangedTitle")).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.busyInk)
                    Text(hub.t("permSignChangedDesc")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                    Button(hub.t("permSignResetAllBtn")) { reqPerm("all", openSettings: false, reset: true) }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !permBusyId.isEmpty || isOffline)
                        .controlSize(platformControlSize)
                        .disabled(!permBusyId.isEmpty || isOffline)
                }.padding(.vertical, 4)
            }
            if deskPerms.isEmpty {
                if deskPermsLoading {
                    ProgressView()
                } else {
                    Text(hub.t("deskPermsDesc")).foregroundStyle(.secondary)
                }
            } else {
                ForEach(deskPerms) { item in
                    let isNotReq = item.status == "not_required" || item.status == "unsupported"
                    let stLabel = item.status == "granted" ? hub.t("deskPermGranted")
                        : item.status == "denied" ? hub.t("deskPermDenied")
                        : isNotReq ? hub.t("deskPermNotRequired")
                        : hub.t("deskPermNotDetermined")
                    let fg: Color = item.status == "granted" ? p.sageInk : item.status == "denied" ? p.pinkInk : .secondary
                    let rowBusy = permBusyId == item.id || permBusyId == "reload" || permBusyId == "all" || isOffline
                    let canReset = item.status != "granted" && !isNotReq && item.id != "full_disk_access" && (attemptedPermIds.contains(item.id) || item.status == "denied" || (isConnectedHost && selectedIsSelf && PermissionsManager.shared.signatureChangedDetected))
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Text(permText("deskPermName_\(item.id)", item.name)).font(AppFont.font(.body, weight: .semibold))
                            Spacer()
                            StatusIndicator(text: stLabel, color: fg)
                        }
                        if item.status != "granted" && !isNotReq {
                            Text(permText("deskPermDesc_\(item.id)", item.description)).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                            if canReset {
                                Text(hub.t("deskPermResetHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
                            }
                        }
                        if !isNotReq && ((item.canPrompt == true && item.status != "granted") || item.canOpenSettings == true || item.needsRestart == true) {
                            FlowLayout(spacing: 8) {
                                if item.canPrompt == true && item.status != "granted" {
                                    Button(hub.t("deskPermRequest")) { reqPerm(item.id, openSettings: false) }
                                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: rowBusy)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if item.canOpenSettings == true {
                                    Button(hub.t("deskPermOpenSettings")) { reqPerm(item.id, openSettings: true) }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if canReset {
                                    Button(hub.t("deskPermResetRetry")) { reqPerm(item.id, openSettings: false, reset: true) }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if item.needsRestart == true && platformCanHotReloadLocalDesktopDaemon(hub: hub, target: resolvedTarget) {
                                    Button(hub.t("deskPermApplyNow")) { reloadLocalDaemon() }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                            }
                        }
                    }.padding(.vertical, 2)
                }
            }
            Button {
                router.openDesktop(resolvedTarget)
            } label: {
                Label(hub.t("openDesktop"), systemImage: "display")
            }
            .disabled(isOffline)
        } header: {
            HStack {
                Text(hub.t("deskPermsTitle"))
                Spacer()
                Button {
                    Task { await loadTargetDetails(for: resolvedTarget) }
                } label: {
                    Image(systemName: "arrow.clockwise").hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(hub.t("refresh"))
                .help(hub.t("refresh"))
                .disabled(deskPermsLoading || isOffline)
            }
        }
    }

    private var desktopSharingSection: some View {
        let curView = optimisticPeerView ?? hostSettings?.desktop?.allowPeerView ?? allowPeerView
        let curControl = optimisticPeerControl ?? hostSettings?.desktop?.allowPeerControl ?? allowPeerControl
        return Section {
            Toggle(
                hub.t("desktopAllowPeerView"),
                isOn: Binding(
                    get: { curView },
                    set: { next in Task { await updateSharing(allowPeerView: next, allowPeerControl: next ? nil : false) } }
                )
            )
            .tint(p.sageInk)
            .disabled(sharingBusy || isOffline)

            Toggle(
                hub.t("desktopAllowPeerControl"),
                isOn: Binding(
                    get: { curControl },
                    set: { next in Task { await updateSharing(allowPeerView: next ? true : nil, allowPeerControl: next) } }
                )
            )
            .tint(p.sageInk)
            .disabled(sharingBusy || isOffline)
        } header: {
            Text(hub.t("desktopSharingTitle"))
        }
    }

    private func permText(_ key: String, _ fallback: String) -> String {
        let val = hub.t(key)
        return val == key ? fallback : val
    }

    private func syncFromHostSettings() {
        if let hs = hostSettings {
            allowPeerView = hs.effectiveAllowPeerView
            allowPeerControl = hs.effectiveAllowPeerControl
        } else if isConnectedHost, let d = hub.settings?.desktop {
            allowPeerView = d.allowPeerView
            allowPeerControl = d.allowPeerControl
        }
    }

    private func loadTargetDetails(for target: String) async {
        deskPermsLoading = true
        permBannerMsg = ""
        defer { deskPermsLoading = false }
        do {
            let st = try await hub.fetchDesktopState(target)
            selectedIsSelf = st.isSelf ?? hub.isLocalDesktopTarget(target)
            if hostSettings?.desktop == nil {
                allowPeerView = st.allowPeerView ?? true
                allowPeerControl = st.allowPeerControl ?? allowPeerView
            }
        } catch let hubErr as HubError {
            if hubErr.code == "peer_view_disabled" {
                selectedIsSelf = false
                if hostSettings?.desktop == nil {
                    allowPeerView = false
                    allowPeerControl = false
                }
            }
        } catch {}
        do {
            let resp = try await hub.fetchDesktopPermissions(target)
            deskPerms = resp.items ?? []
        } catch let hubErr as HubError {
            deskPerms = []
            if hubErr.code == "peer_view_disabled" {
                permBannerMsg = hub.t("desktopPeerViewDisabled")
            } else if hubErr.code == "peer_timeout" {
                permBannerMsg = hub.t("peer_timeout")
            } else {
                permBannerMsg = hubErr.message
            }
        } catch {
            guard !isCancellationError(error) else { return }
            deskPerms = []
            permBannerMsg = errText(error, hub.t("opFailed"))
        }
    }

    private func updateSharing(allowPeerView nextView: Bool?, allowPeerControl nextControl: Bool?) async {
        guard !sharingBusy, !isOffline else { return }
        sharingBusy = true
        if let nextView { optimisticPeerView = nextView }
        if let nextControl { optimisticPeerControl = nextControl }
        defer {
            sharingBusy = false
            optimisticPeerView = nil
            optimisticPeerControl = nil
        }
        error = ""
        saved = ""
        do {
            let patch = HostSettingsPatch(desktop: HostDesktopSettings(allowPeerView: nextView, allowPeerControl: nextControl))
            let updated = try await hub.patchHostSettings(peerId: peerIdParam, patch)
            allowPeerView = updated.effectiveAllowPeerView
            allowPeerControl = updated.effectiveAllowPeerControl
            onHostSettingsUpdated?(updated)
            saveFeedbackSeq += 1
            saved = hub.t("desktopSharingSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func refreshPermissionsOnly(for target: String, silent: Bool) async {
        if !silent { deskPermsLoading = true }
        defer { if !silent { deskPermsLoading = false } }
        if let resp = try? await hub.fetchDesktopPermissions(target) {
            let nextItems = resp.items ?? []
            let hadNewGrant = nextItems.contains { item in
                item.status == "granted" && deskPerms.first(where: { $0.id == item.id })?.status != "granted"
            }
            deskPerms = nextItems
            if hadNewGrant { saveFeedbackSeq += 1 }
        }
    }

    private func startFollowUpPolling(for target: String) {
        permPollTask?.cancel()
        permPollTask = Task {
            for _ in 0..<40 {
                try? await Task.sleep(for: .milliseconds(1000))
                guard !Task.isCancelled else { return }
                await refreshPermissionsOnly(for: target, silent: true)
                let pending = deskPerms.contains {
                    $0.id != "full_disk_access" && $0.status != "not_required" && $0.status != "unsupported" && $0.status != "granted"
                }
                if !pending { break }
            }
        }
    }

    private func reloadLocalDaemon() {
        error = ""
        saved = ""
        permBusyId = "reload"
        Task {
            defer { permBusyId = "" }
            if await platformHotReloadLocalDesktopDaemon() {
                try? await Task.sleep(for: .milliseconds(350))
                await refreshPermissionsOnly(for: resolvedTarget, silent: true)
                saveFeedbackSeq += 1
                saved = hub.t("deskPermApplied")
            }
        }
    }

    private func reqPerm(_ id: String, openSettings: Bool, reset: Bool = false) {
        error = ""
        saved = ""
        permBusyId = id
        attemptedPermIds.insert(id)
        let activeTarget = resolvedTarget
        let isLocalTarget = isConnectedHost && (selectedIsSelf || hub.isLocalDesktopTarget(activeTarget))
        Task {
            defer { permBusyId = "" }
            do {
                let res = try await hub.requestDesktopPermission(target: activeTarget, permission: id, openSettings: openSettings, reset: reset)
                if let items = res.items { deskPerms = items }
                if reset { saved = hub.t("deskPermResetDone") }
                else if res.openedSettings == true { saved = hub.t("deskPermOpened") }
                else if res.prompted == true { saved = hub.t("deskPermPrompted") }
                if isLocalTarget {
                    let guideId = id == "all"
                        ? (deskPerms.first(where: { $0.status != "granted" && $0.status != "not_required" && $0.status != "unsupported" && PebblePermissionDragGuidePanel.supports($0.id) })?.id ?? "")
                        : id
                    if !guideId.isEmpty && PebblePermissionDragGuidePanel.supports(guideId) {
                        PermissionsManager.shared.fallbackHub = hub
                        await PermissionsManager.shared.refresh(silent: true)
                        PermissionsManager.shared.startLiveMonitor()
                        PermissionsManager.shared.showDragGuide(for: guideId)
                    }
                }
                startFollowUpPolling(for: activeTarget)
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }
}
