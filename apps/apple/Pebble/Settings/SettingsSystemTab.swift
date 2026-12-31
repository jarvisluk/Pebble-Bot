import SwiftUI

struct SettingsSystemTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @State private var biometricToggleGate = PebbleBiometricToggleGate()
    @State private var biometricAuthError = ""
    @State private var confirm: ConfirmItem?

    @AppStorage("pebble.desktop.qualityPreset") private var qualityPresetRaw = DesktopQualityPreset.auto.rawValue
    @AppStorage("pebble.desktop.targetFps") private var targetFps: Int = 0
    @AppStorage("pebble.desktop.autoSyncClipboard") private var autoSyncClipboard = true
    @AppStorage("pebble.desktop.gestureMode") private var gestureModeRaw = DesktopGestureMode.platformDefault.rawValue
    @AppStorage("pebble.desktop.keyRemapMode") private var keyRemapModeRaw = DesktopKeyRemapMode.auto.rawValue
    @AppStorage("pebble.desktop.edgeSide") private var edgeSideRaw = PebbleStageEdgeSide.trailing.rawValue
    @AppStorage("pebble.desktopPointerMode") private var pointerModeRaw = DesktopPointerMode.directTouch.rawValue

    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 8

    private var hostColor: Color {
        switch hub.connState {
        case .connected: return hub.online ? p.sageInk : p.busyInk
        case .connecting: return p.busyInk
        case .unauthorized, .error: return p.danger
        case .idle: return p.mute
        }
    }

    private var hostText: String {
        if let managed = platformManagedHostLabel(hub: hub) { return managed }
        guard let s = hub.activeServer else { return hub.t("disconnected") }
        switch hub.connState {
        case .connecting: return "\(s.label) · \(hub.t("connectingShort"))"
        case .unauthorized: return "\(s.label) · \(hub.t("needsToken"))"
        case .error: return "\(s.label) · \(hub.t("connLost"))"
        case .connected: return hub.online ? s.label : "\(s.label) · \(hub.t("reconnecting"))"
        case .idle: return hub.t("disconnected")
        }
    }

    var body: some View {
        appearanceSection
        if hub.managedMode {
            PlatformDesktopHostModeSection()
        }
        if platformSupportsEmbeddedTailscale && !hub.managedMode {
            SettingsMobileTailscaleSection(confirm: $confirm)
        }
        localNotificationsSection
        biometricSecuritySection
        remoteDesktopPrefsSection
        localClientAppSection
            .confirmAlert($confirm)
    }

    private var appearanceSection: some View {
        @Bindable var h = hub
        return Section {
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
        } header: {
            Text(hub.t("appearance"))
        } footer: {
            Text(hub.t("scopeHintLocal"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var localNotificationsSection: some View {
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

    private var vaultBiometricLockBinding: Binding<Bool> {
        Binding(
            get: { hub.vaultBiometricLockEnabled },
            set: { desiredValue in
                let currentValue = hub.vaultBiometricLockEnabled
                let authReason = desiredValue
                    ? hub.t("vaultBiometricEnableReason")
                    : hub.t("vaultBiometricDisableReason")
                Task { @MainActor in
                    let outcome = await biometricToggleGate.requestToggle(
                        currentValue: currentValue,
                        targetValue: desiredValue,
                        reason: authReason,
                        authenticate: { reason in
                            await VaultBiometricGuard.authenticate(reason: reason, forcePrompt: true)
                        },
                        commit: { confirmed in
                            hub.vaultBiometricLockEnabled = confirmed
                            biometricAuthError = ""
                        }
                    )
                    if case .cancelled = outcome {
                        biometricAuthError = hub.t("vaultBiometricCancelled")
                    }
                }
            }
        )
    }

    private var biometricSecuritySection: some View {
        let biometry = VaultBiometricGuard.availableBiometry
        return Section {
            Toggle(isOn: vaultBiometricLockBinding) {
                HStack(alignment: .center, spacing: 10) {
                    Image(systemName: biometry.systemImage)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("vaultBiometricLock"))
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                        Text(hub.t("vaultBiometricLockDesc"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .tint(p.sageInk)
            .controlSize(platformSwitchControlSize)
            .disabled(biometricToggleGate.isAuthenticating)
        } header: {
            Text(hub.t("vaultSecurityTitle"))
        } footer: {
            if !biometricAuthError.isEmpty {
                Text(biometricAuthError).foregroundStyle(p.danger)
            }
        }
    }

    private var remoteDesktopPrefsSection: some View {
        Section {
            HubMenuPicker(
                title: hub.t("localDesktopQuality"),
                selection: $qualityPresetRaw,
                options: DesktopQualityPreset.allCases.map { ($0.rawValue, hub.t($0.i18nKey)) }
            )
            HubMenuPicker(
                title: hub.t("localDesktopFps"),
                selection: $targetFps,
                options: [
                    (0, hub.t("deskPresetAuto")),
                    (15, "15 fps"),
                    (30, "30 fps"),
                    (60, "60 fps"),
                    (120, "120 fps"),
                ]
            )
            Toggle(hub.t("localDesktopClipboard"), isOn: $autoSyncClipboard)
                .tint(p.sageInk)
            HubMenuPicker(
                title: hub.t("localDesktopGesture"),
                selection: $gestureModeRaw,
                options: [
                    (DesktopGestureMode.localZoom.rawValue, hub.t("deskGestureLocalZoom")),
                    (DesktopGestureMode.remoteGestures.rawValue, hub.t("deskGestureRemote")),
                ]
            )
            HubMenuPicker(
                title: hub.t("localDesktopKeymap"),
                selection: $keyRemapModeRaw,
                options: [
                    (DesktopKeyRemapMode.auto.rawValue, hub.t("deskKeyRemapAuto")),
                    (DesktopKeyRemapMode.swapCmdCtrl.rawValue, hub.t("deskKeyRemapSwap")),
                    (DesktopKeyRemapMode.raw.rawValue, hub.t("deskKeyRemapRaw")),
                ]
            )
            HubMenuPicker(
                title: hub.t("localDesktopEdgeSide"),
                selection: $edgeSideRaw,
                options: [
                    (PebbleStageEdgeSide.trailing.rawValue, hub.t("deskEdgeRight")),
                    (PebbleStageEdgeSide.leading.rawValue, hub.t("deskEdgeLeft")),
                ]
            )
            HubMenuPicker(
                title: hub.t("localDesktopPointerMode"),
                selection: $pointerModeRaw,
                options: [
                    (DesktopPointerMode.directTouch.rawValue, hub.t("deskInputDirectTouch")),
                    (DesktopPointerMode.trackpad.rawValue, hub.t("deskInputTrackpad")),
                ]
            )
        } header: {
            Text(hub.t("localDesktopPrefsTitle"))
        } footer: {
            Text(hub.t("localDesktopPrefsDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var localClientAppSection: some View {
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        let clientTargetVer = hub.clientUpdateTargetVersion
        let isHardGate = hub.isClientHardGatedByUpdate
        let updateAction = hub.clientUpdateAction
        return Section {
            if !hub.managedMode {
                if let s = hub.activeServer {
                    Button {
                        router.sheet = .connect(scan: false)
                    } label: {
                        HStack(spacing: 8) {
                            Circle().fill(hostColor).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                            Text(hostText).foregroundStyle(p.text).lineLimit(1)
                            Spacer()
                            Text(hub.t("switchHost")).foregroundStyle(p.mute)
                        }
                    }
                    LabeledContent(hub.t("connAddr")) {
                        Text(s.address)
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                    HStack(spacing: 6) {
                        StatusIndicator(text: hub.online ? hub.t("streamConnected") : hub.t("reconnecting"), color: hub.online ? p.sageInk : p.mute)
                        Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        Text(hub.isTailscale ? hub.t("tailscaleVia") : hub.isTailcat ? hub.t("tailcatE2E") : hub.t("httpLan"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(hub.isTailscale ? p.sageInk : p.text2)
                            .lineLimit(1)
                    }
                    if hub.isClientOutdated {
                        Text(hub.t(hub.isClientUpgradeRequired ? "clientUpgradeRequired" : "clientUpdateHint"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(hub.isClientUpgradeRequired ? p.pinkInk : .secondary)
                    }
                } else {
                    Text(hub.t("notConnectedHost")).foregroundStyle(.secondary)
                    Button(hub.t("manageConn")) { router.sheet = .connect(scan: false) }
                }
            }

            LabeledContent(hub.t("appVersionLbl")) {
                Text(platformAppVersionString).foregroundStyle(p.text2).textSelection(.enabled)
            }
            if !clientTargetVer.isEmpty {
                Label(
                    hub.t(isHardGate ? "updateCompatHard" : "clientUpdateNewerAvailable", ["version": clientTargetVer]),
                    systemImage: isHardGate ? "exclamationmark.triangle.fill" : "arrow.up.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(isHardGate ? p.danger : p.accent)
                .fixedSize(horizontal: false, vertical: true)
            }
            if let updateAction {
                Link(destination: updateAction.url) {
                    HStack {
                        Text(hub.t(updateAction.buttonKey)).foregroundStyle(p.accent)
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
            }
            if showDev {
                LabeledContent(hub.t("serverVersionLbl")) {
                    Text("\(formatVersionWithCommit(hub.serverInfo?.version, commit: hub.serverInfo?.commit)) · proto v\(ClientProtocol.current)")
                        .foregroundStyle(p.text2)
                        .textSelection(.enabled)
                }
            }
            Link(destination: URL(string: "https://github.com/jarvisluk/Pebble-Bot")!) {
                HStack {
                    Text(hub.t("openSourceLinkBtn")).foregroundStyle(p.text)
                    Spacer()
                    Image(systemName: "arrow.up.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                .contentShape(Rectangle())
            }
        } header: {
            Text(hub.t("localClientAppSection"))
        } footer: {
            Text(hub.t("openSourceDesc"))
        }
        .task {
            if platformSupportsEmbeddedTailscale && !hub.managedMode {
                await hub.refreshMobileTailscale(includePeers: false)
            }
        }
    }
}

struct SettingsMobileTailscaleSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Binding var confirm: ConfirmItem?

    private var state: String {
        hub.mobileTailscale?.state ?? (hub.tsBinding ? "starting" : "disabled")
    }

    private var isRunning: Bool {
        state == "running"
    }

    private var isSigningIn: Bool {
        hub.tsBinding || state == "starting" || state == "needs_login"
    }

    private var accountDisplay: String {
        let acct = (hub.mobileTailscale?.account ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !acct.isEmpty { return acct }
        return (hub.mobileTailscale?.tailnet ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        Section {
            if isRunning {
                LabeledContent("Tailscale") {
                    HStack(spacing: 6) {
                        StatusIndicator(text: hub.t("tsMobileLoggedIn"), color: p.sageInk)
                        if hub.isTailscale {
                            Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                            Text(hub.t("tailscaleVia"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.sageInk)
                                .lineLimit(1)
                        }
                    }
                }
                if !accountDisplay.isEmpty {
                    LabeledContent(hub.t("tsAccountLabel")) {
                        Text(accountDisplay)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
                Button(hub.t("tsLogout"), role: .destructive) {
                    confirm = ConfirmItem(title: hub.t("tsLogoutTitle"), message: hub.t("tsLogoutDesc")) {
                        await hub.logoutTailscale()
                    }
                }
                .accessibilityIdentifier("settings.local.ts_logout")
            } else if isSigningIn {
                HStack(spacing: 8) {
                    Text("Tailscale").foregroundStyle(p.text)
                    Spacer()
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(state == "needs_login" ? hub.t("tsNeedsLogin") : hub.t("tsBinding"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.busyInk)
                }
                if let auth = hub.mobileTailscale?.authUrl, !auth.isEmpty, let url = validatedExternalWebURL(auth) {
                    Button(hub.t("tsOpenLogin")) {
                        hub.openTailscaleLoginURL(url)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
                }
                Button(hub.t("cancel"), role: .destructive) {
                    Task { await hub.logoutTailscale() }
                }
            } else {
                LabeledContent("Tailscale") {
                    if state == "error", let err = hub.mobileTailscale?.error, !err.isEmpty {
                        Text(err)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                            .lineLimit(2)
                    } else {
                        Text(hub.t("tsNotLoggedIn"))
                            .foregroundStyle(p.text2)
                    }
                }
                Button(hub.t("tsSignInBtn")) {
                    Task { await hub.bindTailscale() }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
                .accessibilityIdentifier("settings.local.ts_signin")
            }
        } header: {
            Text(hub.t("localNetworkSection"))
        } footer: {
            Text(hub.t("tsMobileLocalNetFooter"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
        .task {
            await hub.refreshMobileTailscale(includePeers: false)
        }
    }
}

struct SettingsHostUpdateSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var peerId: String? = nil
    var disabled: Bool = false

    @State private var remoteStatus: UpdateStatus? = nil
    @State private var localChecking = false
    @State private var notesExpanded = false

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

    private var isSelfHost: Bool {
        (peerId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var activeStatus: UpdateStatus? {
        isSelfHost ? hub.updateStatus : remoteStatus
    }

    var body: some View {
        let st = activeStatus
        let isApplying = st?.isApplying ?? false
        let checking = (isSelfHost ? hub.updateChecking : localChecking) || st?.state == "checking"
        let hasUpdate = isSelfHost ? hub.effectiveHasUpdate : (st?.hasUpdate ?? false)
        let canSelfUpdate = hub.supports("update.apply") && (st?.selfUpdateSupported ?? false) && !disabled
        let latest = st?.latest
        let checkedStr = formattedCheckedAt(st?.checkedAt)
        let autoCheck = st?.config.autoCheck ?? true
        let autoApply = st?.config.autoApply ?? false
        let autoFollowPeers = st?.config.autoFollowPeers ?? true
        let interval = st?.config.interval ?? "6h"
        let channel = st?.config.channel ?? "stable"
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        let showPeerFollow = hub.nodes.count > 1 || hub.resolvedUIMode.enabled("devicesNet") || showDev
        let minClientVer = (latest?.compat?.minClientVersion ?? latest?.minClientVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isClientOutdated = !minClientVer.isEmpty && isSemVerNewer(minClientVer, than: platformCurrentShortVersion)
        let isHardCompatGate = isClientOutdated && (latest?.compat?.hardGate == true)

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
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if let rbFrom = st?.rolledBackFrom, !rbFrom.isEmpty {
                Label(
                    hub.t("updateRolledBack", ["from": rbFrom, "to": st?.currentVersion ?? ""]),
                    systemImage: "arrow.uturn.backward.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(p.busyInk)
                .fixedSize(horizontal: false, vertical: true)
            }
            if isClientOutdated {
                Label(
                    hub.t(isHardCompatGate ? "updateCompatHard" : "updateCompatSoft", ["version": minClientVer]),
                    systemImage: isHardCompatGate ? "exclamationmark.triangle.fill" : "info.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(isHardCompatGate ? p.danger : p.busyInk)
                .fixedSize(horizontal: false, vertical: true)
            }
            if !isApplying && hasUpdate && canSelfUpdate {
                Button {
                    Task {
                        if let next = await hub.applyUpdate(peerId: peerId) {
                            if !isSelfHost { remoteStatus = next }
                        }
                    }
                } label: {
                    Label(hub.t("updateApplyBtn"), systemImage: "arrow.down.circle")
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
            }
            if hasUpdate, let latest, let url = validatedExternalWebURL(latest.url) {
                Link(destination: url) {
                    HStack {
                        Text(hub.t("updateViewRelease")).foregroundStyle(p.text)
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
            }
            if hasUpdate, let notes = latest?.notes, !notes.isEmpty {
                DisclosureGroup(hub.t("updateReleaseNotes"), isExpanded: $notesExpanded) {
                    Text(notes)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                        .padding(.top, 6)
                }
            }
        } header: {
            Text(hub.t("updateSection"))
        } footer: {
            if !checkedStr.isEmpty {
                Text(hub.t("updateLastChecked", ["time": checkedStr]))
            }
        }
        .task(id: "\(hub.isConnected)|\(peerId ?? "self")|\(disabled)") {
            guard hub.isConnected, !disabled else { return }
            if let st = try? await hub.fetchUpdateStatus(peerId: peerId) {
                if !isSelfHost { remoteStatus = st }
            }
        }

        if st != nil {
            Section {
                Toggle(
                    hub.t("updateAutoCheck"),
                    isOn: Binding(
                        get: { autoCheck },
                        set: { next in
                            Task {
                                if let updated = await hub.saveUpdateConfig(autoCheck: next, peerId: peerId), !isSelfHost {
                                    remoteStatus = updated
                                }
                            }
                        }
                    )
                )
                .tint(p.sageInk)
                .disabled(disabled)

                VStack(alignment: .leading, spacing: 2) {
                    Toggle(
                        hub.t("updateAutoApply"),
                        isOn: Binding(
                            get: { autoApply },
                            set: { next in
                                Task {
                                    if let updated = await hub.saveUpdateConfig(autoApply: next, peerId: peerId), !isSelfHost {
                                        remoteStatus = updated
                                    }
                                }
                            }
                        )
                    )
                    .tint(p.sageInk)
                    .disabled(disabled)
                    Text(hub.t("updateAutoApplyDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if showPeerFollow {
                    Toggle(
                        hub.t("updateAutoFollowPeers"),
                        isOn: Binding(
                            get: { autoFollowPeers },
                            set: { next in
                                Task {
                                    if let updated = await hub.saveUpdateConfig(autoFollowPeers: next, peerId: peerId), !isSelfHost {
                                        remoteStatus = updated
                                    }
                                }
                            }
                        )
                    )
                    .tint(p.sageInk)
                    .disabled(disabled)
                }

                if autoCheck && showDev {
                    HubMenuPicker(
                        title: hub.t("updateInterval"),
                        selection: Binding(
                            get: { interval },
                            set: { next in
                                Task {
                                    if let updated = await hub.saveUpdateConfig(interval: next, peerId: peerId), !isSelfHost {
                                        remoteStatus = updated
                                    }
                                }
                            }
                        ),
                        options: [
                            ("30m", hub.t("updateInterval_30m")),
                            ("1h", hub.t("updateInterval_1h")),
                            ("6h", hub.t("updateInterval_6h")),
                            ("24h", hub.t("updateInterval_24h")),
                        ]
                    )
                    .disabled(disabled)
                }

                if showDev {
                    HubMenuPicker(
                        title: hub.t("updateChannel"),
                        selection: Binding(
                            get: { channel },
                            set: { next in
                                Task {
                                    if let updated = await hub.saveUpdateConfig(channel: next, peerId: peerId), !isSelfHost {
                                        remoteStatus = updated
                                    }
                                }
                            }
                        ),
                        options: [
                            ("stable", hub.t("updateChannel_stable")),
                            ("prerelease", hub.t("updateChannel_prerelease")),
                        ]
                    )
                    .disabled(disabled)
                }
            } footer: {
                Text(hub.t("updateScopeNote"))
            }
        }
    }

    private func updateApplyingText(_ st: UpdateStatus) -> String {
        let ver: String
        if let tv = st.targetVersion, !tv.isEmpty {
            ver = "v\(tv)"
        } else if let latest = st.latest {
            ver = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag
        } else {
            ver = ""
        }
        switch st.state {
        case "downloading":
            if let peer = st.sourcePeer, !peer.isEmpty {
                return hub.t("updateDownloadingFromPeer", ["version": ver, "peer": peer, "progress": st.progress ?? 0])
            }
            return hub.t("updateDownloading", ["version": ver, "progress": st.progress ?? 0])
        case "verifying":
            return hub.t("updateVerifying", ["version": ver])
        case "waiting_idle":
            let sec = max(st.drain?.idleSeconds ?? 0, 1)
            let active = max(st.drain?.total ?? 0, 0)
            if active > 0 {
                return hub.t("updateWaitingIdleBusy", ["count": active, "seconds": sec])
            }
            return hub.t("updateWaitingIdle", ["seconds": sec])
        case "draining":
            return hub.t("updateDraining", ["count": max(st.drain?.total ?? 0, 0)])
        case "restarting":
            return hub.t("updateRestarting")
        default:
            return ""
        }
    }

    @ViewBuilder
    private func updateStatusLabel(st: UpdateStatus?, isApplying: Bool, hasUpdate: Bool, checkedStr: String) -> some View {
        if isApplying, let st {
            VStack(alignment: .leading, spacing: 4) {
                Text(updateApplyingText(st))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .fixedSize(horizontal: false, vertical: true)
                if (st.state == "draining" || st.state == "waiting_idle"), let drain = st.drain, drain.pendingInputs > 0 {
                    Text(hub.t("updateDrainingPendingInputs", ["count": drain.pendingInputs]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        } else if hasUpdate, let latest = st?.latest {
            let verLabel = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag
            Tag(text: hub.t("updateAvailableTag", ["version": verLabel]), bg: p.sage, fg: p.sageInk)
        } else if st?.state == "error" {
            Text(updateErrorText(st))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.danger)
                .fixedSize(horizontal: false, vertical: true)
        } else {
            Text(checkedStr.isEmpty ? hub.t("updateNeverChecked") : hub.t("updateUpToDate"))
                .font(AppFont.font(.body))
                .foregroundStyle(p.text2)
        }
    }

    @ViewBuilder
    private func updateStatusAction(st: UpdateStatus?, isApplying: Bool, checking: Bool) -> some View {
        if isApplying {
            if st?.state == "restarting" {
                ProgressView().controlSize(platformInlineProgressControlSize)
            } else {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Button(hub.t("updateCancelBtn")) {
                        Task {
                            if let updated = await hub.cancelUpdate(peerId: peerId), !isSelfHost {
                                remoteStatus = updated
                            }
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(disabled)
                }
            }
        } else if checking {
            ProgressView().controlSize(platformInlineProgressControlSize)
        } else {
            Button {
                Task {
                    localChecking = true
                    defer { localChecking = false }
                    if let updated = await hub.checkForUpdates(peerId: peerId), !isSelfHost {
                        remoteStatus = updated
                    }
                }
            } label: {
                Text(hub.t("updateCheckBtn"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .frame(minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            .disabled(disabled)
        }
    }

    private func updateErrorText(_ st: UpdateStatus?) -> String {
        switch st?.errorCode {
        case "rate_limited": return hub.t("updateErrRateLimited")
        case "network_error": return hub.t("updateErrNetwork")
        case "self_update_unsupported": return hub.t("updateErrUnsupported")
        case "not_writable": return hub.t("updateErrNotWritable")
        case "asset_not_found": return hub.t("updateErrAssetNotFound")
        case "bundle_incompatible": return hub.t("updateErrBundleIncompatible")
        case "peer_unavailable": return hub.t("updateErrPeerUnavailable")
        case "checksum_mismatch": return hub.t("updateErrChecksum")
        case "verify_failed": return hub.t("updateErrVerify")
        case "drain_timeout": return hub.t("updateErrDrainTimeout")
        case "apply_failed": return hub.t("updateErrApply")
        case "local_update_forbidden": return hub.t("updateErrLocalForbidden")
        case "invalid_local_artifact": return hub.t("updateErrInvalidLocal")
        case "signature_invalid": return hub.t("updateErrSignature")
        case "downgrade_blocked": return hub.t("updateErrDowngrade")
        case "release_yanked": return hub.t("updateErrYanked")
        default:
            let msg = st?.error ?? ""
            return msg.isEmpty ? hub.t("updateErrGeneric") : msg
        }
    }

    private func formattedCheckedAt(_ iso: String?) -> String {
        guard let iso, !iso.isEmpty else { return "" }
        let date = Self.isoFractionalFormatter.date(from: iso) ?? Self.isoBasicFormatter.date(from: iso)
        guard let date else { return iso }
        return Self.checkedAtDateFormatter.string(from: date)
    }
}
