import SwiftUI

struct SettingsNetworkTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var meshPeers: [MeshPeerItem] = []
    @State private var hostSettings: HostSettingsResponse? = nil
    @State private var hostSettingsLoading = false

    @State private var renameDraft = ""
    @State private var renameSaving = false
    @State private var priorityTierDraft = "standard"
    @State private var priorityWeightDraft = "100"
    @State private var prioritySaving = false
    @State private var scheduleBusy = false

    @State private var activeTailcat: TailcatStatus? = nil
    @State private var activeHostTailscale: HostTailscaleStatus? = nil
    @State private var tcTokenIn = ""
    @State private var tcTokenVal = ""
    @State private var tcTokenShow = false
    @State private var tsAdvOpen = false
    @State private var tsHostnameIn = ""
    @State private var tsAuthKeyIn = ""
    @State private var tsControlUrlIn = ""
    @State private var busy = ""
    @State private var copyFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0

    @State private var meshInvite: MeshInviteRecord?
    @State private var meshInviteQRImage: PlatformImage?
    @State private var meshInviteBusy = false
    @State private var meshInvitePairedName = ""

    @State private var showDebugLogs = false
    @State private var diagUploading = false
    @State private var diagUploadNotice = ""

    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 8

    private var manageableHosts: [MeshPeerItem] {
        let hosts = meshPeers.filter { $0.scheduleMode != "client_only" }
        if !hosts.isEmpty { return hosts }
        let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? hub.settings?.node?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !selfId.isEmpty else { return [] }
        let name = hub.selfDeviceDisplayName.isEmpty ? selfId : hub.selfDeviceDisplayName
        return [
            MeshPeerItem(
                id: selfId,
                name: name,
                isSelf: true,
                online: hub.isConnected,
                os: nil,
                arch: nil,
                version: hub.serverInfo?.version,
                scheduleMode: "auto",
                scheduleRank: 1,
                priorityTier: hub.settings?.node?.priorityTier,
                priorityWeight: hub.settings?.node?.priorityWeight,
                desktopTarget: "host:\(selfId)",
                sourceKind: "host",
                canRemove: false
            )
        ]
    }

    private var effectiveSelectedTarget: String {
        let raw = router.devicesSelectedHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty || raw == "overview" { return "overview" }
        if raw == "self" {
            return manageableHosts.first(where: { $0.isSelf })?.id ?? manageableHosts.first?.id ?? "overview"
        }
        if manageableHosts.contains(where: { $0.id == raw }) { return raw }
        return manageableHosts.isEmpty ? "overview" : (manageableHosts.first(where: { $0.isSelf })?.id ?? "overview")
    }

    private var selectedPeer: MeshPeerItem? {
        guard effectiveSelectedTarget != "overview" else { return nil }
        return manageableHosts.first { $0.id == effectiveSelectedTarget }
    }

    private var isConnectedHost: Bool {
        selectedPeer?.isSelf ?? true
    }

    private var isSelectedOffline: Bool {
        guard let peer = selectedPeer else { return false }
        return !peer.online
    }

    private var peerIdParam: String? {
        guard let peer = selectedPeer, !peer.isSelf else { return nil }
        return peer.id
    }

    private var selectedHostDisplayName: String {
        let fromSettings = hostSettings?.effectiveName ?? ""
        if !fromSettings.isEmpty { return fromSettings }
        if let peer = selectedPeer, !peer.name.isEmpty { return peer.name }
        return hub.selfDeviceDisplayName
    }

    private var targetOptions: [(String, String)] {
        var opts: [(String, String)] = [("overview", hub.t("devicesTargetOverview"))]
        for peer in manageableHosts {
            var label = peer.name.isEmpty ? peer.id : peer.name
            if peer.isSelf {
                label = "\(label) · \(hub.t("devicesCurrentConnectedBadge"))"
            } else if !peer.online {
                label = "\(label) (\(hub.t("offline")))"
            }
            opts.append((peer.id, label))
        }
        return opts
    }

    private var resolvedTailcat: TailcatStatus? {
        isConnectedHost ? (activeTailcat ?? hub.tailcat) : activeTailcat
    }

    private var resolvedHostTailscale: HostTailscaleStatus? {
        isConnectedHost ? (activeHostTailscale ?? hub.hostTailscale) : activeHostTailscale
    }

    private var tailcatStatusView: (text: String, color: Color) {
        guard let t = resolvedTailcat else { return (hub.t("tailcatUnknown"), .secondary) }
        switch t.state {
        case "ready": return (hub.t("tailcatReady"), p.sageInk)
        case "connecting": return (hub.t("tailcatConnecting"), p.busyInk)
        case "disabled": return (hub.t("tailcatDisabled"), .secondary)
        default: return ((t.error ?? "").isEmpty ? hub.t("tailcatErr") : t.error!, p.danger)
        }
    }

    private var hostTailscaleStatusView: (text: String, color: Color) {
        guard let t = resolvedHostTailscale else { return (hub.t("tailcatUnknown"), .secondary) }
        switch t.state {
        case "running": return (t.tailnet ?? hub.t("tailcatReady"), p.sageInk)
        case "starting": return (hub.t("tsBinding"), p.busyInk)
        case "needs_login": return (hub.t("tsNeedsLogin"), p.busyInk)
        case "disabled": return (hub.t("tailcatDisabled"), .secondary)
        default: return ((t.error ?? "").isEmpty ? hub.t("tailcatErr") : t.error!, p.danger)
        }
    }

    private var tcFooterText: String {
        let st = resolvedTailcat?.state ?? "disabled"
        let envRef = resolvedTailcat?.tokenEnvRef ?? ""
        switch st {
        case "ready": return hub.t(envRef.isEmpty ? "remoteHelpReady" : "remoteHelpEnvReady")
        case "connecting": return hub.t("remoteHelpConnecting")
        case "error": return (resolvedTailcat?.error ?? "").isEmpty ? hub.t("tailcatErr") : resolvedTailcat!.error!
        default: return hub.t("remoteHelpOff")
        }
    }

    private var tsFooterText: String {
        let st = resolvedHostTailscale?.state ?? "disabled"
        switch st {
        case "running": return hub.t("tsHelpReady", ["tailnet": resolvedHostTailscale?.tailnet ?? "Tailscale"])
        case "needs_login": return hub.t("tsHelpLogin")
        case "starting": return hub.t("tsHelpStarting")
        case "error": return (resolvedHostTailscale?.error ?? "").isEmpty ? hub.t("tailcatErr") : resolvedHostTailscale!.error!
        default: return hub.t("tsHelpOff")
        }
    }

    var body: some View {
        Group {
            if !hub.isConnected {
                Section {
                    Text(hub.t("notConnectedHost")).foregroundStyle(p.mute)
                } footer: {
                    Text(hub.t("scopeHintNode"))
                }
            } else {
                targetSwitcherSection
                if effectiveSelectedTarget == "overview" {
                    overviewContent
                } else {
                    hostScopedContent
                }
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)") {
            await loadClusterAndOverview()
        }
        .task(id: "\(hub.isConnected)|\(effectiveSelectedTarget)|\(router.devicesHostSubTab.rawValue)|\(isSelectedOffline)") {
            guard hub.isConnected, effectiveSelectedTarget != "overview" else { return }
            await loadSelectedHostState()
        }
        .task(id: "\(hub.tailcat?.state ?? "")|\(hub.tailcat?.link ?? "")") {
            if hub.tailcat?.state == "ready", let inv = meshInvite, !inv.effectiveChannels.contains("tailcat"), !meshInviteBusy {
                await ensureMeshInvite(forceNew: true)
            }
        }
        .onChange(of: hub.lastMeshInviteUsed?.joinedAt ?? "") { _, _ in
            guard let ev = hub.lastMeshInviteUsed else { return }
            let displayName = ev.deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
            meshInvitePairedName = displayName.isEmpty ? "Device" : displayName
            if var inv = meshInvite, inv.id == ev.inviteId {
                if ev.exhausted || ev.remainingUses <= 0 {
                    Task { await ensureMeshInvite(forceNew: true) }
                } else {
                    inv.usedCount = ev.usedCount
                    if ev.maxUses > 0 { inv.maxUses = ev.maxUses }
                    meshInvite = inv
                }
            }
        }
        .task(id: "poll|\(effectiveSelectedTarget)|\(resolvedTailcat?.state ?? "")|\(resolvedHostTailscale?.state ?? "")") {
            guard effectiveSelectedTarget != "overview", !isSelectedOffline else { return }
            let tcBusy = resolvedTailcat?.state == "connecting"
            let tsBusy = resolvedHostTailscale?.state == "starting" || resolvedHostTailscale?.state == "needs_login"
            guard tcBusy || tsBusy else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(1500))
                if Task.isCancelled { break }
                if tcBusy, let tc = try? await hub.fetchTailcat(peerId: peerIdParam) { activeTailcat = tc }
                if tsBusy, let ts = try? await hub.fetchHostTailscale(peerId: peerIdParam) { activeHostTailscale = ts }
            }
        }
        .sheet(isPresented: $showDebugLogs) {
            SettingsDiagnosticsSheet(
                peerId: peerIdParam,
                hostName: selectedHostDisplayName,
                onClose: { showDebugLogs = false }
            )
            .hubSheetFrame(width: 640, height: 520)
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    private var targetSwitcherSection: some View {
        Section {
            HubMenuPicker(
                title: hub.t("devicesTargetLabel"),
                selection: Binding(
                    get: { effectiveSelectedTarget },
                    set: { next in
                        guard next != router.devicesSelectedHostId else { return }
                        router.devicesSelectedHostId = next
                        tcTokenVal = ""
                        tcTokenShow = false
                        hostSettings = nil
                        activeTailcat = nil
                        activeHostTailscale = nil
                    }
                ),
                options: targetOptions
            )
            if effectiveSelectedTarget != "overview" {
                HStack(spacing: 8) {
                    Circle()
                        .fill(isSelectedOffline ? p.busy : p.sageInk)
                        .frame(width: dotSize, height: dotSize)
                        .accessibilityHidden(true)
                    Text(
                        isSelectedOffline
                            ? hub.t("devicesOfflineReadOnlyHint", ["name": selectedHostDisplayName])
                            : hub.t("devicesRemoteManagedHint", ["name": selectedHostDisplayName])
                    )
                    .font(AppFont.font(.caption))
                    .foregroundStyle(isSelectedOffline ? p.busyInk : p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 4)
                    if isConnectedHost {
                        Tag(text: hub.t("devicesCurrentConnectedBadge"), bg: p.sage, fg: p.sageInk)
                    }
                }
                if let peer = selectedPeer {
                    let isRec = peer.recommendedModelHost == true || (!peer.id.isEmpty && peer.id == hub.clusterStatus?.recommendedModelHostId)
                    let gpuText = (peer.gpuName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let hasComputeInfo = isRec || peer.hasDiscreteGpu == true || (peer.cpuCores ?? 0) > 0 || (peer.memoryGb ?? 0) > 0 || peer.onBattery != nil
                    if hasComputeInfo {
                        FlowLayout(spacing: 6) {
                            if isRec {
                                Tag(text: hub.t("modelHostRecommendedBadge"), bg: p.sage, fg: p.sageInk)
                            }
                            if peer.hasDiscreteGpu == true {
                                Tag(text: gpuText.isEmpty ? hub.t("modelHostDiscreteGpu") : gpuText, bg: p.s2, fg: p.text2)
                            }
                            if (peer.cpuCores ?? 0) > 0 || (peer.memoryGb ?? 0) > 0 {
                                let parts = [
                                    (peer.cpuCores ?? 0) > 0 ? "\(peer.cpuCores!)C" : "",
                                    (peer.memoryGb ?? 0) > 0 ? "\(peer.memoryGb!)GB" : "",
                                ].filter { !$0.isEmpty }
                                Tag(text: parts.joined(separator: " / "), bg: p.s1, fg: p.text2)
                            }
                            if let onBat = peer.onBattery {
                                Tag(text: hub.t(onBat ? "modelHostPowerBattery" : "modelHostPowerAC"), bg: onBat ? p.busy.opacity(0.16) : p.s1, fg: onBat ? p.busyInk : p.text2)
                            }
                        }
                    }
                }
            }
        } footer: {
            Text(hub.t("scopeHintNode"))
        }
    }

    @ViewBuilder
    private var overviewContent: some View {
        DevicesMatrixCard(
            saved: $saved,
            error: $error,
            confirm: $confirm,
            onPeersUpdated: { peers in
                meshPeers = peers
                normalizeSelfSelectionIfNeeded()
            },
            onManageHarnesses: { peerId in
                router.openDeviceHost(peerId, subTab: .node)
            },
            onSelectHost: { peerId in
                router.openDeviceHost(peerId, subTab: .node)
            },
            onMeshLeft: {
                meshInvite = nil
                meshInviteQRImage = nil
                meshInvitePairedName = ""
            }
        )
        SettingsIPv6WarningsSection(
            warnings: hub.meshStatus?.ipv6DirectWarnings ?? [],
            onCopied: { msg in
                saved = msg
                copyFeedbackSeq += 1
            }
        )
        meshInviteSection
    }

    @ViewBuilder
    private var hostScopedContent: some View {
        switch router.devicesHostSubTab {
        case .node:
            hostIdentityAndPrioritySection
            DeviceHarnessesSection(
                peers: meshPeers,
                selectedScope: .constant(effectiveSelectedTarget),
                saved: $saved,
                error: $error,
                showCustomAcp: false,
                hideScopePicker: true
            )
        case .desktop:
            SettingsDesktopTab(
                targetHostId: effectiveSelectedTarget,
                isConnectedHost: isConnectedHost,
                isOffline: isSelectedOffline,
                hostSettings: hostSettings,
                onHostSettingsUpdated: { hostSettings = $0 },
                error: $error,
                saved: $saved
            )
        case .network:
            tailcatPairingSection
            hostTailscaleSection
            SettingsIntranetSection(
                peers: meshPeers,
                peerId: peerIdParam,
                isConnectedHost: isConnectedHost,
                disabled: isSelectedOffline,
                hostSettings: hostSettings,
                onHostSettingsUpdated: { hostSettings = $0 },
                saved: $saved,
                error: $error
            )
        case .maintenance:
            if hub.supports("update.check") {
                SettingsHostUpdateSection(peerId: peerIdParam, disabled: isSelectedOffline)
            }
            SettingsHostLocalEmbedSection(
                peerId: peerIdParam,
                targetHostId: effectiveSelectedTarget,
                hostName: selectedHostDisplayName,
                disabled: isSelectedOffline,
                hostSettings: hostSettings,
                onHostSettingsUpdated: { hostSettings = $0 },
                saved: $saved,
                error: $error,
                confirm: $confirm
            )
            SettingsHostLocalASRSection(
                peerId: peerIdParam,
                targetHostId: effectiveSelectedTarget,
                hostName: selectedHostDisplayName,
                disabled: isSelectedOffline,
                hostSettings: hostSettings,
                onHostSettingsUpdated: { hostSettings = $0 },
                saved: $saved,
                error: $error,
                confirm: $confirm
            )
            SettingsVaultBridgeSection(
                peerId: peerIdParam,
                disabled: isSelectedOffline,
                saved: $saved,
                error: $error
            )
            SettingsConfigSnapshotsSection(peerId: peerIdParam, disabled: isSelectedOffline)
            if hub.supports("debug.logs") {
                diagnosticsSection
            }
        }
    }

    @ViewBuilder
    private var hostIdentityAndPrioritySection: some View {
        let scheduleMode = selectedPeer?.scheduleMode ?? "auto"
        Section {
            if hostSettingsLoading && hostSettings == nil {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            }
            HubFormField(label: hub.t("nodeRenameLabel")) {
                HStack(spacing: 8) {
                    TextField(hub.t("nodeRenamePlaceholder"), text: $renameDraft)
                        .disabled(isSelectedOffline || renameSaving)
                    Button {
                        Task { await saveHostRename() }
                    } label: {
                        HubLoadingLabel(loading: renameSaving) { Text(hub.t("save")) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(isSelectedOffline || renameSaving || renameDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || renameDraft.trimmingCharacters(in: .whitespacesAndNewlines) == selectedHostDisplayName)
                }
            }
            if scheduleMode != "client_only", let peer = selectedPeer {
                HubSegmentedPicker(
                    selection: Binding(
                        get: { peer.scheduleMode },
                        set: { next in
                            guard next != peer.scheduleMode else { return }
                            Task { await updateScheduleMode(peerId: peer.id, mode: next) }
                        }
                    ),
                    options: [
                        ("auto", hub.t("meshScheduleAuto")),
                        ("on_demand", hub.t("meshScheduleOnDemand")),
                    ]
                )
                .disabled(isSelectedOffline || scheduleBusy)
            }
            HubMenuPicker(
                title: hub.t("devicesRoleAndPriority"),
                selection: $priorityTierDraft,
                options: NodePriorityTiers.ordered.map { ($0, hub.t(NodePriorityTiers.labelKey($0))) },
                disabled: isSelectedOffline || prioritySaving
            )
            VStack(alignment: .leading, spacing: 4) {
                HubInlineField(label: hub.t("nodePriorityWeightLabel")) {
                    TextField("100", text: $priorityWeightDraft)
                        .monoInput()
                        .numberPadKeyboard()
                        .disabled(isSelectedOffline || prioritySaving)
                }
                Text(hub.t("nodePriorityWeightHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button {
                    Task { await saveHostPriority() }
                } label: {
                    HubLoadingLabel(loading: prioritySaving) { Text(hub.t("save")) }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: isSelectedOffline || prioritySaving)
                .controlSize(platformControlSize)
                .disabled(isSelectedOffline || prioritySaving)
            }
        } header: {
            Text(hub.t("devicesSubNode"))
        }
    }

    private var diagnosticsSection: some View {
        let canSyncLogs = hub.isConnected && hub.supports("debug.logs") && !isSelectedOffline
        return Section {
            FlowLayout(spacing: 8) {
                Button(hub.t("debugLogsOpenBtn")) { showDebugLogs = true }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: isSelectedOffline)
                    .controlSize(platformControlSize)
                    .disabled(isSelectedOffline)
                Button(hub.t("debugLogsUploadBtn")) {
                    diagUploading = true
                    diagUploadNotice = ""
                    Task {
                        let n = await ClientDiagnosticsLogger.shared.flushNow(includeRecentIfEmpty: true)
                        diagUploadNotice = hub.t("debugLogsUploaded", ["n": n])
                        diagUploading = false
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(diagUploading || !canSyncLogs)
            }
            if !diagUploadNotice.isEmpty {
                Text(diagUploadNotice).font(AppFont.font(.caption)).foregroundStyle(p.text2)
            }
        } header: {
            Text(hub.t("debugLogsSection"))
        } footer: {
            Text(hub.t("debugLogsDesc"))
        }
    }

    @ViewBuilder
    private var meshInviteSection: some View {
        if hub.isConnected {
            let tcState = hub.tailcat?.state ?? "disabled"
            let inv = meshInvite
            Section {
                if let inv {
                    qrCardView(meshInviteQRImage)
                    FlowLayout(spacing: 6) {
                        ForEach(inv.effectiveChannels, id: \.self) { ch in
                            let (label, bg, fg): (String, Color, Color) = {
                                switch ch {
                                case "tailcat": return (hub.t("meshInviteChannelTailcat"), p.sage, p.sageInk)
                                case "relay": return (hub.t("meshInviteChannelRelay"), p.s2, p.text2)
                                default: return (hub.t("meshInviteChannelLan"), p.s2, p.text2)
                                }
                            }()
                            Tag(text: label, bg: bg, fg: fg)
                        }
                        if let exp = inv.expiresAtDate {
                            MeshInviteCountdownTag(expiresAt: exp, remainingUses: inv.remainingUses)
                        }
                    }
                    if !meshInvitePairedName.isEmpty {
                        HStack(spacing: 6) {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(p.sageInk).accessibilityHidden(true)
                            Text(hub.t("meshInviteJoinedBanner", ["name": meshInvitePairedName]))
                                .font(AppFont.font(.secondary, weight: .medium))
                                .foregroundStyle(p.sageInk)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(p.sage, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    if !inv.effectiveChannels.contains("tailcat") && tcState != "ready" && tcState != "connecting" {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(hub.t("meshInviteLanOnlyHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
                            Button(hub.t("meshInviteEnableRemote")) {
                                selectionFeedbackSeq += 1
                                run("tc:toggle", "opFailed") {
                                    let res = try await hub.setTailcat(["enabled": true])
                                    if let issued = res.apiToken, !issued.isEmpty { tcTokenVal = issued; tcTokenShow = true }
                                    return nil
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy == "tc:toggle")
                        }
                    }
                    Text(inv.uri).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).lineLimit(2).truncationMode(.middle)
                    HStack(spacing: 10) {
                        Button(hub.t("meshInviteCopy")) {
                            copyToClipboard(inv.uri)
                            copyFeedbackSeq += 1
                            saved = hub.t("meshInviteCopied")
                        }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                        .controlSize(platformControlSize)
                        Button(hub.t("meshInviteRefresh")) {
                            Task { await ensureMeshInvite(forceNew: true) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(meshInviteBusy)
                    }.frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    Button {
                        Task { await ensureMeshInvite(forceNew: false) }
                    } label: {
                        HStack(spacing: 8) {
                            if meshInviteBusy { ProgressView().controlSize(platformInlineProgressControlSize) }
                            Text(hub.t("meshInviteGenerate"))
                        }
                    }
                    .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: meshInviteBusy)
                    .controlSize(platformControlSize)
                    .disabled(meshInviteBusy)
                }
            } header: {
                Text(hub.t("meshInviteTitle"))
            } footer: {
                Text(hub.t("meshInviteSub"))
            }
        }
    }

    private var tailcatPairingSection: some View {
        let tc = tailcatStatusView
        let state = resolvedTailcat?.state ?? "disabled"
        let isOn = state == "ready" || state == "connecting"
        let isErr = state != "ready" && state != "connecting" && state != "disabled" && resolvedTailcat != nil
        let hasTok = resolvedTailcat?.hasToken == true
        let envRef = resolvedTailcat?.tokenEnvRef ?? ""
        return Section {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(hub.t("tunnelState"))
                    if !isErr { Text("·").foregroundStyle(.secondary); Text(tc.text).foregroundStyle(tc.color).lineLimit(1) }
                    Spacer()
                    if busy == "tc:toggle" { ProgressView().controlSize(platformInlineProgressControlSize) }
                    Toggle("", isOn: Binding(
                        get: { isOn },
                        set: { next in
                            selectionFeedbackSeq += 1
                            if next {
                                run("tc:toggle", "opFailed") {
                                    var body: [String: Any] = ["enabled": true]
                                    let tok = tcTokenIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    if !tok.isEmpty { body["apiToken"] = tok }
                                    let res = try await hub.setTailcat(body, peerId: peerIdParam)
                                    activeTailcat = res
                                    tcTokenIn = ""
                                    if let issued = res.apiToken, !issued.isEmpty { tcTokenVal = issued; tcTokenShow = true }
                                    return nil
                                }
                            } else {
                                confirm = ConfirmItem(title: hub.t("remoteDisableTitle"), message: hub.t("remoteDisableDesc")) {
                                    run("tc:toggle", "opFailed") {
                                        activeTailcat = try await hub.setTailcat(["enabled": false], peerId: peerIdParam)
                                        return nil
                                    }
                                }
                            }
                        }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(isSelectedOffline || busy == "tc:toggle")
                    .accessibilityLabel(hub.t("hostRemoteAccess"))
                }
                if isErr { Text(tc.text).font(AppFont.font(.caption)).foregroundStyle(tc.color).fixedSize(horizontal: false, vertical: true) }
            }
            if state == "ready", let link = resolvedTailcat?.link, !link.isEmpty {
                pairingLinkBlock(baseLink: link, hasToken: hasTok, envRef: envRef, busyKey: "tc:copyLink")
            }
            if !isOn && !hasTok {
                SecureField(hub.t("accessTokenOptional"), text: $tcTokenIn, prompt: Text(hub.t("accessTokenPh")))
                    .monoInput()
                    .disabled(isSelectedOffline)
            }
            if hasTok {
                VStack(alignment: .leading, spacing: 8) {
                    Text(envRef.isEmpty ? hub.t("accessTokenReusable") : hub.t("accessTokenEnv"))
                    if !envRef.isEmpty {
                        Text(hub.t("accessTokenEnvHint", ["ref": envRef])).font(AppFont.font(.caption)).foregroundStyle(.secondary)
                    } else {
                        Text(tcTokenShow && !tcTokenVal.isEmpty ? tcTokenVal : String(repeating: "•", count: 24))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .textSelection(.enabled)
                        Text(hub.t("accessTokenStandaloneHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
                        FlowLayout(spacing: 8) {
                            Button(tcTokenShow ? hub.t("hide") : hub.t("show")) {
                                selectionFeedbackSeq += 1
                                toggleTokenReveal()
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize)
                            .disabled(isSelectedOffline || busy == "tc:reveal")
                            Button(hub.t("copy")) {
                                run("tc:copy", "opFailed") {
                                    let tok = tcTokenVal.isEmpty ? try await hub.revealTailcatToken(peerId: peerIdParam) : tcTokenVal
                                    tcTokenVal = tok
                                    if !tok.isEmpty { copyToClipboard(tok); copyFeedbackSeq += 1; return hub.t("tokenCopied") }
                                    return nil
                                }
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize)
                            .disabled(isSelectedOffline || busy == "tc:copy")
                            Button(hub.t("resetToken"), role: .destructive) {
                                confirm = ConfirmItem(title: hub.t("resetTokenTitle"), message: hub.t("resetTokenDesc")) {
                                    run("tc:reset", "opFailed") {
                                        let res = try await hub.setTailcat(["resetToken": true], peerId: peerIdParam)
                                        activeTailcat = res
                                        if let issued = res.apiToken, !issued.isEmpty { tcTokenVal = issued; tcTokenShow = true } else { tcTokenVal = ""; tcTokenShow = false }
                                        return hub.t("tokenResetToast")
                                    }
                                }
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize)
                            .disabled(isSelectedOffline || busy == "tc:reset")
                        }
                    }
                }
            }
        } header: {
            Text(hub.t("hostRemoteAccess"))
        } footer: {
            Text(tcFooterText)
        }
    }

    private var hostTailscaleSection: some View {
        let ts = hostTailscaleStatusView
        let state = resolvedHostTailscale?.state ?? "disabled"
        let isOn = state == "running" || state == "starting" || state == "needs_login"
        let isErr = !isOn && state != "disabled" && resolvedHostTailscale != nil
        let authEnv = resolvedHostTailscale?.authKeyEnvRef ?? ""
        return Section {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(hub.t("tsNetwork"))
                    if !isErr { Text("·").foregroundStyle(.secondary); Text(ts.text).foregroundStyle(ts.color).lineLimit(1) }
                    Spacer()
                    if busy == "ts:toggle" { ProgressView().controlSize(platformInlineProgressControlSize) }
                    Toggle("", isOn: Binding(
                        get: { isOn },
                        set: { next in
                            selectionFeedbackSeq += 1
                            if next {
                                run("ts:toggle", "opFailed") {
                                    var body: [String: Any] = ["enabled": true]
                                    let hn = tsHostnameIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let cu = tsControlUrlIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let ak = tsAuthKeyIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let tok = tcTokenIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    if !hn.isEmpty { body["hostname"] = hn }
                                    if !cu.isEmpty { body["controlUrl"] = cu }
                                    if !ak.isEmpty { body["authKey"] = ak }
                                    if !tok.isEmpty { body["apiToken"] = tok }
                                    let res = try await hub.setHostTailscale(body, peerId: peerIdParam)
                                    activeHostTailscale = res
                                    tsAuthKeyIn = ""
                                    if let issued = res.apiToken, !issued.isEmpty { tcTokenVal = issued; tcTokenShow = true }
                                    return nil
                                }
                            } else {
                                run("ts:toggle", "opFailed") {
                                    activeHostTailscale = try await hub.setHostTailscale(["enabled": false], peerId: peerIdParam)
                                    return nil
                                }
                            }
                        }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(isSelectedOffline || busy == "ts:toggle")
                    .accessibilityLabel(hub.t("tsHostStatus"))
                }
                if isErr { Text(ts.text).font(AppFont.font(.caption)).foregroundStyle(ts.color).fixedSize(horizontal: false, vertical: true) }
            }
            if state == "needs_login", let auth = resolvedHostTailscale?.authUrl, !auth.isEmpty {
                FlowLayout(spacing: 8) {
                    if let url = validatedExternalWebURL(auth) {
                        Button(hub.t("tsOpenLogin")) { openExternalURL(url) }
                            .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                            .controlSize(platformControlSize)
                    }
                    Button(hub.t("tsCopyLoginUrl")) {
                        copyToClipboard(auth)
                        copyFeedbackSeq += 1
                        saved = hub.t("tsLoginUrlCopied")
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                }
            }
            if state == "running" {
                let hostDesc = resolvedHostTailscale?.dnsName?.isEmpty == false ? resolvedHostTailscale?.dnsName : resolvedHostTailscale?.ip
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        if let hostDesc, !hostDesc.isEmpty {
                            let suffix = (resolvedHostTailscale?.dnsName?.isEmpty == false && !(resolvedHostTailscale?.ip ?? "").isEmpty) ? " (\(resolvedHostTailscale!.ip!))" : ""
                            Text(hostDesc + suffix).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).textSelection(.enabled)
                        }
                        Spacer()
                        Button(hub.t("tsLogout"), role: .destructive) {
                            confirm = ConfirmItem(title: hub.t("tsLogoutTitle"), message: hub.t("tsLogoutDesc")) {
                                run("ts:logout", "opFailed") {
                                    activeHostTailscale = try await hub.setHostTailscale(["logout": true], peerId: peerIdParam)
                                    return nil
                                }
                            }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize)
                        .disabled(isSelectedOffline || busy == "ts:logout")
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        if let hostDesc, !hostDesc.isEmpty {
                            let suffix = (resolvedHostTailscale?.dnsName?.isEmpty == false && !(resolvedHostTailscale?.ip ?? "").isEmpty) ? " (\(resolvedHostTailscale!.ip!))" : ""
                            Text(hostDesc + suffix).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).textSelection(.enabled)
                        }
                        Button(hub.t("tsLogout"), role: .destructive) {
                            confirm = ConfirmItem(title: hub.t("tsLogoutTitle"), message: hub.t("tsLogoutDesc")) {
                                run("ts:logout", "opFailed") {
                                    activeHostTailscale = try await hub.setHostTailscale(["logout": true], peerId: peerIdParam)
                                    return nil
                                }
                            }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize)
                        .disabled(isSelectedOffline || busy == "ts:logout")
                    }.frame(maxWidth: .infinity, alignment: .leading)
                }
                if let link = resolvedHostTailscale?.link, !link.isEmpty {
                    pairingLinkBlock(
                        baseLink: link,
                        hasToken: (resolvedHostTailscale?.hasToken ?? resolvedTailcat?.hasToken) == true,
                        envRef: resolvedHostTailscale?.tokenEnvRef ?? resolvedTailcat?.tokenEnvRef ?? "",
                        busyKey: "ts:copyLink"
                    )
                }
            }
            DisclosureGroup(hub.t("tsAdvanced"), isExpanded: $tsAdvOpen) {
                VStack(alignment: .leading, spacing: 10) {
                    HubFormField(label: hub.t("tsHostname")) {
                        TextField(hub.t("tsHostname"), text: $tsHostnameIn, prompt: Text(hub.t("tsHostnamePh"))).monoInput().disabled(isSelectedOffline)
                    }
                    Rectangle().fill(p.s2).frame(height: 0.5)
                    HubFormField(label: hub.t("tsAuthKeyLabel")) {
                        SecureField(hub.t("tsAuthKeyLabel"), text: $tsAuthKeyIn, prompt: Text(hub.t("tsAuthKeyPh"))).monoInput().disabled(isSelectedOffline || !authEnv.isEmpty)
                    }
                    Rectangle().fill(p.s2).frame(height: 0.5)
                    HubFormField(label: hub.t("tsControlUrlLabel")) {
                        TextField(hub.t("tsControlUrlLabel"), text: $tsControlUrlIn, prompt: Text(hub.t("tsControlUrlPh"))).monoInput().urlKeyboard().disabled(isSelectedOffline)
                    }
                }.padding(.top, 8)
            }
        } header: {
            Text(hub.t("tsHostStatus"))
        } footer: {
            Text(tsFooterText)
        }
    }

    @ViewBuilder
    private func qrCardView(_ img: PlatformImage?) -> some View {
        HStack {
            Spacer()
            ZStack {
                if let img { Image(platform: img).interpolation(.none).resizable().scaledToFit() } else { ProgressView() }
            }
            .frame(width: 164, height: 164)
            .padding(10)
            .background(Color.white, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.s2, lineWidth: 1))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(hub.t("scanPairTitle"))
            Spacer()
        }.padding(.vertical, 4)
    }

    @ViewBuilder
    private func pairingLinkBlock(baseLink: String, hasToken: Bool, envRef: String, busyKey: String) -> some View {
        let canIncludeToken = hasToken && envRef.isEmpty
        let revealed = canIncludeToken && tcTokenShow ? buildPairingLink(baseLink, token: tcTokenVal) : nil
        VStack(alignment: .leading, spacing: 8) {
            FlowLayout(spacing: 8) {
                Text(hub.t(canIncludeToken ? "pairingLinkTitle" : "tunnelAddressTitle")).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text)
                Tag(text: hub.t(canIncludeToken ? "pairingLinkWithToken" : "pairingLinkNoToken"), bg: canIncludeToken ? p.sage : p.s2, fg: canIncludeToken ? p.sageInk : p.text2)
            }
            if canIncludeToken {
                if let full = revealed {
                    Text(full).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    Text(maskedPairingLink(baseLink)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).frame(maxWidth: .infinity, alignment: .leading)
                }
                FlowLayout(spacing: 8) {
                    Button(tcTokenShow ? hub.t("hide") : hub.t("show")) {
                        selectionFeedbackSeq += 1
                        toggleTokenReveal()
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                    .disabled(isSelectedOffline || busy == "tc:reveal")
                    Button(hub.t("copyPairLink")) { copyFullPairingLink(baseLink, busyKey: busyKey) }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: isSelectedOffline || busy == busyKey)
                        .controlSize(platformControlSize)
                        .disabled(isSelectedOffline || busy == busyKey)
                }
            } else {
                Text(stripLinkFragment(baseLink)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                Text(!envRef.isEmpty ? hub.t("pairingLinkEnvNote", ["ref": envRef]) : hub.t("pairingLinkNoTokenNote")).font(AppFont.font(.caption)).foregroundStyle(.secondary)
            }
        }
    }

    private func toggleTokenReveal() {
        if tcTokenShow {
            tcTokenShow = false
        } else if !tcTokenVal.isEmpty {
            tcTokenShow = true
        } else {
            run("tc:reveal", "opFailed") {
                let tok = try await hub.revealTailcatToken(peerId: peerIdParam)
                tcTokenVal = tok
                tcTokenShow = !tok.isEmpty
                return nil
            }
        }
    }

    private func copyFullPairingLink(_ baseLink: String, busyKey: String) {
        run(busyKey, "opFailed") {
            let tok = tcTokenVal.isEmpty ? try await hub.revealTailcatToken(peerId: peerIdParam) : tcTokenVal
            if !tok.isEmpty { tcTokenVal = tok }
            guard let full = buildPairingLink(baseLink, token: tok) else { throw HubError(message: hub.t("copyPairLinkNoToken")) }
            copyToClipboard(full)
            copyFeedbackSeq += 1
            return hub.t("pairLinkCopied")
        }
    }

    private func normalizeSelfSelectionIfNeeded() {
        if router.devicesSelectedHostId == "self",
           let selfHost = manageableHosts.first(where: { $0.isSelf }) ?? manageableHosts.first {
            router.devicesSelectedHostId = selfHost.id
        }
    }

    private func loadClusterAndOverview() async {
        guard hub.isConnected else { return }
        async let s: SettingsData? = try? hub.loadSettings()
        async let m: MeshStatus? = try? hub.refreshMeshStatus()
        async let c: ClusterStatus? = try? hub.fetchClusterStatus()
        let (_, _, cluster) = await (s, m, c)
        if let peers = cluster?.peers, !peers.isEmpty {
            meshPeers = peers
        }
        normalizeSelfSelectionIfNeeded()
        if effectiveSelectedTarget == "overview" && meshInvite == nil && !meshInviteBusy {
            await ensureMeshInvite(forceNew: false)
        }
    }

    private func loadSelectedHostState() async {
        guard hub.isConnected, !isSelectedOffline else {
            syncDraftsFromHostSettings()
            return
        }
        hostSettingsLoading = true
        defer { hostSettingsLoading = false }
        if let hs = try? await hub.loadHostSettings(peerId: peerIdParam) {
            hostSettings = hs
        }
        syncDraftsFromHostSettings()
        if router.devicesHostSubTab == .network {
            async let tc = try? hub.fetchTailcat(peerId: peerIdParam)
            async let ts = try? hub.fetchHostTailscale(peerId: peerIdParam)
            let (rTc, rTs) = await (tc, ts)
            if let rTc { activeTailcat = rTc }
            if let rTs {
                activeHostTailscale = rTs
                if let hn = rTs.hostname, !hn.isEmpty { tsHostnameIn = hn }
                if let cu = rTs.controlUrl, !cu.isEmpty { tsControlUrlIn = cu }
            }
        }
    }

    private func syncDraftsFromHostSettings() {
        renameDraft = selectedHostDisplayName
        priorityTierDraft = hostSettings?.effectivePriorityTier ?? NodePriorityTiers.normalize(selectedPeer?.priorityTier)
        let weight = hostSettings?.effectivePriorityWeight ?? selectedPeer?.priorityWeight ?? 100
        priorityWeightDraft = "\(weight)"
    }

    private func saveHostRename() async {
        let trimmed = renameDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isSelectedOffline else { return }
        hubDismissKeyboard()
        renameSaving = true
        error = ""
        saved = ""
        defer { renameSaving = false }
        do {
            let patch = HostSettingsPatch(node: NodeSettingsSnapshot(name: trimmed))
            let updated = try await hub.patchHostSettings(peerId: peerIdParam, patch)
            hostSettings = updated
            if let st = try? await hub.fetchClusterStatus(), let peers = st.peers {
                meshPeers = peers
            }
            syncDraftsFromHostSettings()
            hub.showToast(hub.t("nodeRenameSaved"))
            saved = hub.t("nodeRenameSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func saveHostPriority() async {
        guard !isSelectedOffline else { return }
        hubDismissKeyboard()
        let parsedWeight = Int(priorityWeightDraft.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 100
        let clampedWeight = min(max(parsedWeight, 1), 1000)
        prioritySaving = true
        error = ""
        saved = ""
        defer { prioritySaving = false }
        do {
            let patch = HostSettingsPatch(node: NodeSettingsSnapshot(priorityTier: NodePriorityTiers.normalize(priorityTierDraft), priorityWeight: clampedWeight))
            let updated = try await hub.patchHostSettings(peerId: peerIdParam, patch)
            hostSettings = updated
            if let st = try? await hub.fetchClusterStatus(), let peers = st.peers {
                meshPeers = peers
            }
            syncDraftsFromHostSettings()
            hub.showToast(hub.t("nodeSettingsSaved"))
            saved = hub.t("nodeSettingsSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func updateScheduleMode(peerId: String, mode: String) async {
        guard !scheduleBusy, !isSelectedOffline else { return }
        scheduleBusy = true
        error = ""
        saved = ""
        defer { scheduleBusy = false }
        do {
            _ = try await hub.setPeerScheduleMode(peerId, mode: mode)
            if let st = try? await hub.fetchClusterStatus(), let peers = st.peers {
                meshPeers = peers
            }
            saved = hub.t("settingsSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func ensureMeshInvite(forceNew: Bool) async {
        meshInviteBusy = true
        error = ""
        defer { meshInviteBusy = false }
        do {
            let requireTailcat = hub.tailcat?.state == "ready"
            let inv: MeshInviteRecord
            if forceNew {
                inv = try await hub.createMeshInvite()
            } else {
                inv = try await hub.ensureActiveMeshInvite(requireTailcat: requireTailcat)
            }
            meshInvite = inv
            let qrData = await hub.fetchMeshInviteQRData(inv)
            meshInviteQRImage = qrData.flatMap { PlatformImage(data: $0) }
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }

    private func run(_ key: String, _ fail: String, _ op: @escaping () async throws -> String?) {
        error = ""
        saved = ""
        busy = key
        Task {
            do {
                if let msg = try await op() { saved = msg }
            } catch {
                self.error = errText(error, hub.t(fail))
            }
            busy = ""
        }
    }
}

private struct MeshInviteCountdownTag: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.hubAppActive) private var appActive
    let expiresAt: Date
    let remainingUses: Int

    var body: some View {
        if windowVisible && appActive {
            TimelineView(.periodic(from: .now, by: 1)) { context in
                countdownTag(at: context.date)
            }
        } else {
            countdownTag(at: Date())
        }
    }

    @ViewBuilder
    private func countdownTag(at now: Date) -> some View {
        let remainingSec = max(0, Int(expiresAt.timeIntervalSince(now).rounded(.down)))
        if remainingSec <= 0 {
            Tag(text: hub.t("meshInviteExpired"), bg: p.s2, fg: p.danger)
        } else {
            let mins = remainingSec / 60
            let secs = remainingSec % 60
            let timeStr = String(format: "%d:%02d", mins, secs)
            Tag(text: hub.t("meshInviteCountdown", ["time": timeStr, "left": "\(remainingUses)"]), bg: p.s2, fg: p.text2)
        }
    }
}
