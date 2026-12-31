import SwiftUI
struct PeerDetailSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let peer: MeshPeerItem
    let autoIndex: Int
    let autoTotal: Int
    var onlineExecutableHostCount: Int = 1
    let selfVersion: String
    let selfCanUpdate: Bool
    let minPeerVersion: String?
    let minNodeVersion: String?
    let busy: Bool
    var actionError: String = ""
    let onClose: () -> Void
    let onMoveAutoPeer: (String, Int) -> Void
    let onChangeScheduleMode: (String, String) -> Void
    let onOpenDesktopTarget: (String) -> Void
    let onManageHarnesses: ((String) -> Void)?
    let onPullUpdate: (MeshPeerItem) -> Void
    let onRemovePeer: (MeshPeerItem) -> Void
    var onWorkspacesChanged: (() -> Void)? = nil
    var onGatesChanged: (() -> Void)? = nil

    @State private var fetchedWorkspaces: [NodeAuthorizedWorkspace]? = nil
    @State private var fetchedRestrictWorkspaces: Bool? = nil
    @State private var optimisticRestrictWorkspaces: Bool? = nil
    @State private var wsLoading = false
    @State private var wsBusy = false
    @State private var policyBusy = false
    @State private var gateBusy = false
    @State private var gateError = ""
    @State private var pendingSafeguardPatch: PeerGatesPatch? = nil
    @State private var wsError = ""
    @State private var newWorkspacePath = ""
    @State private var pendingRemoveWorkspace: NodeAuthorizedWorkspace? = nil

    private var targetPeerId: String? {
        peer.isSelf ? nil : peer.id
    }
    private var canEditWorkspaces: Bool {
        peer.canEditWorkspaces
    }
    private var canEditGates: Bool {
        DeviceGatesPolicy.canEditGates(for: peer)
    }
    private var currentRoleTier: String {
        DeviceGatesPolicy.resolveRoleTier(for: peer)
    }
    private var currentMaxPermMode: String {
        DeviceGatesPolicy.normalizeMaxPermMode(peer.maxPermissionMode)
    }
    private var currentPermissions: [String] {
        DeviceGatesPolicy.effectivePermissions(for: peer)
    }
    private var isThinNode: Bool {
        peer.sourceKind == "node"
    }
    private var displayedWorkspaces: [NodeAuthorizedWorkspace] {
        if canEditWorkspaces, let fetchedWorkspaces {
            return fetchedWorkspaces
        }
        return peer.fallbackAuthorizedWorkspaces
    }
    private var displayedRestrictWorkspaces: Bool {
        if let optimisticRestrictWorkspaces {
            return optimisticRestrictWorkspaces
        }
        if canEditWorkspaces, let fetchedRestrictWorkspaces {
            return fetchedRestrictWorkspaces
        }
        return peer.restrictWorkspaces == true
    }
    private var workspaceTaskKey: String {
        "\(peer.id)|\(peer.isSelf)|\(peer.online)|\(peer.scheduleMode)"
    }
    private var compatText: String {
        if peer.compatStatus == "incompatible" {
            let min = peer.requiredVersion ?? ((peer.sourceKind == "node" ? minNodeVersion : minPeerVersion) ?? "")
            return peer.compatReason == "local_version_too_old"
                ? hub.t("devicesCompatIncompatibleLocal", ["min": min])
                : hub.t("devicesCompatIncompatiblePeer", ["min": min])
        }
        if peer.compatStatus == "outdated" { return hub.t("devicesCompatOutdated") }
        return ""
    }
    private var isActiveUpdateState: Bool {
        switch peer.updateState {
        case "downloading", "verifying", "waiting_idle", "draining", "restarting": return true
        default: return false
        }
    }
    private var versionSummary: String {
        let osArch = [peer.os ?? "", peer.arch ?? ""].filter { !$0.isEmpty }.joined(separator: "/")
        let ver = (peer.version?.isEmpty == false) ? "v\(peer.version!)" : ""
        let state = isActiveUpdateState ? hub.t("devicesUpdatingState") : compatText
        return [osArch, ver, state].filter { !$0.isEmpty }.joined(separator: " · ")
    }
    private var canOpenDesktop: Bool {
        guard let target = peer.desktopTarget, !target.isEmpty else { return false }
        return peer.isSelf || peer.online
    }

    var body: some View {
        HubSheetScaffold(title: peer.name, onClose: onClose) {
            Form {
                Section {
                    LabeledContent(hub.t("statusLabel")) {
                        HStack(spacing: 6) {
                            Tag(text: peer.online ? hub.t("online") : hub.t("offline"), bg: peer.online ? p.sage : p.s1, fg: peer.online ? p.sageInk : p.mute)
                            if peer.onBattery == true { Tag(text: hub.t("meshBatteryBadge"), bg: p.s1, fg: p.mute) }
                        }
                    }
                    if !versionSummary.isEmpty { LabeledContent(hub.t("devicesVersion"), value: versionSummary) }
                    if let rtt = peer.rttMs, rtt > 0 { LabeledContent("RTT", value: "\(rtt) ms") }
                }
                Section {
                    HubMenuPicker(
                        title: hub.t("deviceRoleLabel"),
                        selection: Binding(
                            get: { currentRoleTier },
                            set: { nextTier in
                                guard nextTier != currentRoleTier else { return }
                                applyGatePatchWithSafeguard(PeerGatesPatch(priorityTier: nextTier))
                            }
                        ),
                        options: NodePriorityTiers.ordered.map { ($0, hub.t(NodePriorityTiers.labelKey($0))) }
                    )
                    .disabled(!canEditGates || busy || gateBusy)
                    if peer.scheduleMode == "client_only" {
                        HStack(spacing: 8) {
                            Tag(text: hub.t("meshScheduleClientOnly"), bg: p.s1, fg: p.mute)
                            Spacer(minLength: 8)
                            if canEditGates {
                                Button(hub.t("deviceRoleRestoreHost")) {
                                    Task { await executeGatePatch(PeerGatesPatch(priorityTier: "standard")) }
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground(disabled: busy || gateBusy)
                                .controlSize(platformControlSize)
                                .disabled(busy || gateBusy)
                            }
                        }
                        Text(hub.t("nodePriorityClientOnlyDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                    } else {
                        HubSegmentedPicker(
                            selection: Binding(
                                get: { peer.scheduleMode },
                                set: { next in
                                    guard next != peer.scheduleMode else { return }
                                    onChangeScheduleMode(peer.id, next)
                                }
                            ),
                            options: [
                                ("auto", peer.scheduleMode == "auto" && peer.scheduleRank > 0 ? "\(hub.t("meshScheduleAuto")) · #\(peer.scheduleRank)" : hub.t("meshScheduleAuto")),
                                ("on_demand", hub.t("meshScheduleOnDemand")),
                            ]
                        ).disabled(busy || gateBusy)
                        if peer.scheduleMode == "auto" && autoTotal > 1 {
                            HStack(spacing: 10) {
                                Button { onMoveAutoPeer(peer.id, -1) } label: { Label(hub.t("meshMoveUp"), systemImage: "arrow.up") }
                                    .buttonStyle(.bordered)
                                    .controlSize(platformControlSize)
                                    .disabled(busy || gateBusy || autoIndex <= 0)
                                Button { onMoveAutoPeer(peer.id, 1) } label: { Label(hub.t("meshMoveDown"), systemImage: "arrow.down") }
                                    .buttonStyle(.bordered)
                                    .controlSize(platformControlSize)
                                    .disabled(busy || gateBusy || autoIndex < 0 || autoIndex >= autoTotal - 1)
                            }
                        } else if peer.scheduleMode == "on_demand" {
                            Text(hub.t("meshOnDemandHint")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                } header: { Text(hub.t("meshScheduleSection")) }
                deviceGatesSection
                let harnesses = peer.harnesses ?? []
                let embedModels = peer.embeddingModels ?? []
                let bots = peer.activeBots ?? []
                if !harnesses.isEmpty || !embedModels.isEmpty || !bots.isEmpty {
                    Section {
                        if !harnesses.isEmpty { LabeledContent(hub.t("nodeHarnesses"), value: harnesses.joined(separator: ", ")) }
                        if !embedModels.isEmpty {
                            LabeledContent(hub.t("meshEmbeddingLabel")) {
                                FlowLayout(spacing: 6) {
                                    ForEach(embedModels, id: \.self) { m in
                                        Tag(text: peer.embeddingWarm == true ? "\(m) · \(hub.t("meshEmbeddingWarm"))" : m, bg: peer.embeddingWarm == true ? p.sage : p.s1, fg: peer.embeddingWarm == true ? p.sageInk : p.text2)
                                    }
                                }
                            }
                        }
                        if !bots.isEmpty { LabeledContent(hub.t("meshActiveBots"), value: bots.map { $0.name ?? $0.id }.joined(separator: ", ")) }
                    } header: { Text(hub.t("meshCapabilitiesSection")) }
                }
                if peer.isHostDevice {
                    authorizedFoldersSection
                }
                if canOpenDesktop || (peer.scheduleMode != "client_only" && onManageHarnesses != nil) || (!peer.isSelf && peer.online && selfCanUpdate && !selfVersion.isEmpty && (peer.version?.isEmpty == false) && isSemVerNewer(peer.version!, than: selfVersion)) || (peer.canRemove == true) {
                    Section {
                        if peer.scheduleMode != "client_only", let onManageHarnesses {
                            Button {
                                onClose()
                                onManageHarnesses(peer.id)
                            } label: { Label(hub.t("engineManageThisDevice"), systemImage: "cpu") }
                        }
                        if canOpenDesktop, let target = peer.desktopTarget {
                            Button {
                                onClose()
                                onOpenDesktopTarget(target)
                            } label: { Label(hub.t("meshOpenDesktopControl"), systemImage: "display") }
                        }
                        if !peer.isSelf, peer.online, selfCanUpdate, !selfVersion.isEmpty, let ver = peer.version, !ver.isEmpty, isSemVerNewer(ver, than: selfVersion) {
                            Button(hub.t("devicesPullUpdateFromPeer", ["version": ver])) { onPullUpdate(peer) }.disabled(busy)
                        }
                        if peer.canRemove == true { Button(hub.t("devicesRemoveHost"), role: .destructive) { onRemovePeer(peer) }.disabled(busy) }
                        if !actionError.isEmpty { StatusText(text: actionError) }
                    }
                }
            }.hubForm()
        }
        .ownerPINPromptAlert(scope: .peerDetail)
        .task(id: workspaceTaskKey) {
            await loadWorkspaces()
        }
        .alert(
            hub.t("peerAuthorizedFoldersTitle"),
            isPresented: Binding(
                get: { pendingRemoveWorkspace != nil },
                set: { if !$0 { pendingRemoveWorkspace = nil } }
            ),
            presenting: pendingRemoveWorkspace
        ) { ws in
            Button(hub.t("cancel"), role: .cancel) {
                pendingRemoveWorkspace = nil
            }
            Button(hub.t("peerAuthorizedFolderRemoveBtn"), role: .destructive) {
                pendingRemoveWorkspace = nil
                Task { await removeWorkspace(ws) }
            }
        } message: { ws in
            Text(hub.t("peerAuthorizedFolderRemoveConfirm", ["path": ws.displayLabel]))
        }
        .alert(
            hub.t("deviceRoleLastHostWarnTitle"),
            isPresented: Binding(
                get: { pendingSafeguardPatch != nil },
                set: { if !$0 { pendingSafeguardPatch = nil } }
            ),
            presenting: pendingSafeguardPatch
        ) { patch in
            Button(hub.t("cancel"), role: .cancel) {
                pendingSafeguardPatch = nil
            }
            Button(hub.t("confirm"), role: .destructive) {
                pendingSafeguardPatch = nil
                Task { await executeGatePatch(patch) }
            }
        } message: { _ in
            Text(hub.t("deviceRoleLastHostWarnDesc"))
        }
    }

    @ViewBuilder
    private var deviceGatesSection: some View {
        let perms = currentPermissions
        Section {
            VStack(alignment: .leading, spacing: 3) {
                HubMenuPicker(
                    title: hub.t("deviceMaxPermModeLabel"),
                    selection: Binding(
                        get: { currentMaxPermMode },
                        set: { nextMode in
                            guard nextMode != currentMaxPermMode else { return }
                            applyGatePatchWithSafeguard(PeerGatesPatch(maxPermissionMode: nextMode))
                        }
                    ),
                    options: DeviceGatesPolicy.maxPermOptions.map { opt in
                        (opt, opt.isEmpty ? hub.t("deviceMaxPermModeUnlimited") : hub.t("permMode_\(opt)"))
                    }
                )
                .disabled(!canEditGates || busy || gateBusy)
                Text(hub.t("deviceMaxPermModeHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(hub.t("deviceCapabilitiesLabel"))
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
            ForEach(DeviceGatesPolicy.allPermissions, id: \.self) { perm in
                let enabled = perms.contains(perm)
                Toggle(
                    hub.t(DeviceGatesPolicy.permLabelKey(perm)),
                    isOn: Binding(
                        get: { enabled },
                        set: { nextVal in
                            guard nextVal != enabled else { return }
                            let nextPerms = DeviceGatesPolicy.togglePermission(current: perms, perm: perm, enabled: nextVal)
                            applyGatePatchWithSafeguard(PeerGatesPatch(permissions: nextPerms))
                        }
                    )
                )
                .tint(p.sageInk)
                .disabled(!canEditGates || busy || gateBusy)
            }
            if !isThinNode {
                let allowView = peer.allowPeerView ?? false
                let allowCtrl = peer.allowPeerControl ?? false
                let allowIntranet = peer.allowPeerIntranet ?? true
                Text(hub.t("desktopSharingTitle"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                Toggle(
                    hub.t("desktopAllowPeerView"),
                    isOn: Binding(
                        get: { allowView },
                        set: { nextVal in
                            guard nextVal != allowView else { return }
                            Task { await executeGatePatch(PeerGatesPatch(allowPeerView: nextVal)) }
                        }
                    )
                )
                .tint(p.sageInk)
                .disabled(!canEditGates || busy || gateBusy)
                Toggle(
                    hub.t("desktopAllowPeerControl"),
                    isOn: Binding(
                        get: { allowCtrl },
                        set: { nextVal in
                            guard nextVal != allowCtrl else { return }
                            Task { await executeGatePatch(PeerGatesPatch(allowPeerControl: nextVal)) }
                        }
                    )
                )
                .tint(p.sageInk)
                .disabled(!canEditGates || busy || gateBusy)
                if peer.scheduleMode != "client_only" {
                    Toggle(
                        hub.t("intranetAllowPeerAccessShort"),
                        isOn: Binding(
                            get: { allowIntranet },
                            set: { nextVal in
                                guard nextVal != allowIntranet else { return }
                                Task { await executeGatePatch(PeerGatesPatch(allowPeerIntranet: nextVal)) }
                            }
                        )
                    )
                    .tint(p.sageInk)
                    .disabled(!canEditGates || busy || gateBusy)
                }
            }
            if !gateError.isEmpty {
                StatusText(text: gateError)
            }
        } header: {
            Text(hub.t("deviceGatesSection"))
        }
    }

    private func applyGatePatchWithSafeguard(_ patch: PeerGatesPatch) {
        guard !busy, !gateBusy, canEditGates else { return }
        if DeviceGatesPolicy.wouldLeaveNoExecutableHost(
            peer: peer,
            patch: patch,
            onlineExecutableHostCount: onlineExecutableHostCount
        ) {
            pendingSafeguardPatch = patch
            return
        }
        Task { await executeGatePatch(patch) }
    }

    private func executeGatePatch(_ patch: PeerGatesPatch) async {
        guard !busy, !gateBusy, canEditGates else { return }
        gateBusy = true
        gateError = ""
        defer { gateBusy = false }
        do {
            try await hub.updatePeerGates(peer: peer, patch: patch)
            if let onGatesChanged {
                onGatesChanged()
            } else {
                onWorkspacesChanged?()
            }
        } catch {
            if let hubErr = error as? HubError, hubErr.isAuthRevoked { return }
            gateError = DeviceGatesPolicy.formatGateError(error) { hub.t($0) }
        }
    }

    @ViewBuilder
    private var authorizedFoldersSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Toggle(
                    isOn: Binding(
                        get: { displayedRestrictWorkspaces },
                        set: { next in
                            guard next != displayedRestrictWorkspaces else { return }
                            Task { await toggleRestrictWorkspaces(next) }
                        }
                    )
                ) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("peerWorkspaceRestrictTitle"))
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                        Text(
                            displayedRestrictWorkspaces
                                ? hub.t("peerWorkspaceRestrictOnSummary")
                                : hub.t("peerWorkspaceRestrictOffSummary")
                        )
                        .font(AppFont.font(.caption))
                        .foregroundStyle(displayedRestrictWorkspaces ? p.sageInk : p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .tint(p.sageInk)
                .disabled(!canEditWorkspaces || busy || wsBusy || policyBusy)

                Text(hub.t("peerWorkspaceRestrictHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Text(canEditWorkspaces ? hub.t("peerAuthorizedFoldersHint") : hub.t("peerAuthorizedFolderOfflineHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .fixedSize(horizontal: false, vertical: true)

            if displayedWorkspaces.isEmpty {
                if wsLoading {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                        Text(hub.t("loading"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    }
                } else {
                    Text(hub.t("peerAuthorizedFoldersEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                ForEach(displayedWorkspaces, id: \.listIdentity) { ws in
                    authorizedWorkspaceRow(ws)
                }
            }

            if !wsError.isEmpty {
                StatusText(text: wsError)
            }

            if canEditWorkspaces {
                HStack(spacing: 8) {
                    TextField(hub.t("peerAuthorizedFolderPathPlaceholder"), text: $newWorkspacePath)
                        .monoInput()
                        .submitLabel(.done)
                        .accessibilityLabel(hub.t("peerAuthorizedFolderPathPlaceholder"))
                        .disabled(busy || wsBusy || policyBusy)
                        .onSubmit { Task { await addWorkspace() } }
                        .onChange(of: newWorkspacePath) { _, _ in
                            if !wsError.isEmpty { wsError = "" }
                        }
                    Button(hub.t("peerAuthorizedFolderAddBtn")) {
                        Task { await addWorkspace() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(busy || wsBusy || policyBusy || newWorkspacePath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        } header: {
            Text(hub.t("peerAuthorizedFoldersTitle"))
        }
    }

    @ViewBuilder
    private func authorizedWorkspaceRow(_ ws: NodeAuthorizedWorkspace) -> some View {
        let displayPath = ws.displayLabel
        let base = workspacePathBasename(ws.path)
        let showName = !ws.name.isEmpty && ws.name != base && ws.name != displayPath
        let isSyncedProject = ws.isSyncedProject
        let isMissing = ws.isMissing

        LabeledContent {
            if canEditWorkspaces {
                Button(hub.t("peerAuthorizedFolderRemoveBtn"), role: isSyncedProject ? nil : .destructive) {
                    pendingRemoveWorkspace = ws
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busy || wsBusy || policyBusy || isSyncedProject)
                .help(isSyncedProject ? hub.t("peerAuthorizedFolderBoundHint") : hub.t("peerAuthorizedFolderRemoveBtn"))
            }
        } label: {
            VStack(alignment: .leading, spacing: 4) {
                Text(displayPath)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                if showName {
                    Text(ws.name)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if isSyncedProject || isMissing {
                    FlowLayout(spacing: 6) {
                        if isSyncedProject {
                            Tag(text: hub.t("peerAuthorizedFolderSyncedBadge"), bg: p.sage, fg: p.sageInk)
                        }
                        if isMissing {
                            Tag(text: hub.t("peerAuthorizedFolderMissingBadge"), bg: p.pink, fg: p.pinkInk)
                        }
                    }
                }
                if isSyncedProject {
                    Text(hub.t("peerAuthorizedFolderBoundHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    private func loadWorkspaces() async {
        fetchedWorkspaces = nil
        fetchedRestrictWorkspaces = nil
        optimisticRestrictWorkspaces = nil
        wsError = ""
        gateError = ""
        gateBusy = false
        pendingSafeguardPatch = nil
        newWorkspacePath = ""
        wsBusy = false
        policyBusy = false
        pendingRemoveWorkspace = nil
        guard canEditWorkspaces else {
            wsLoading = false
            return
        }
        wsLoading = true
        defer { wsLoading = false }
        do {
            let res = try await hub.fetchNodeWorkspaces(peerId: targetPeerId)
            guard !Task.isCancelled else { return }
            fetchedWorkspaces = res.workspaces
            fetchedRestrictWorkspaces = res.restrictWorkspaces
            wsError = ""
        } catch {
            guard !Task.isCancelled, !isCancellationError(error) else { return }
            if let hubErr = error as? HubError, hubErr.isAuthRevoked { return }
            wsError = errText(error, hub.t("opFailed"))
        }
    }

    private func toggleRestrictWorkspaces(_ next: Bool) async {
        guard !busy, !wsBusy, !policyBusy, canEditWorkspaces else { return }
        let previous = fetchedRestrictWorkspaces
        optimisticRestrictWorkspaces = next
        policyBusy = true
        wsError = ""
        defer {
            optimisticRestrictWorkspaces = nil
            policyBusy = false
        }
        do {
            let res = try await hub.updateNodeWorkspacePolicy(restrictWorkspaces: next, peerId: targetPeerId)
            fetchedRestrictWorkspaces = res.restrictWorkspaces ?? next
            if !res.workspaces.isEmpty || fetchedWorkspaces == nil {
                fetchedWorkspaces = res.workspaces
            }
            onWorkspacesChanged?()
        } catch {
            fetchedRestrictWorkspaces = previous
            if let hubErr = error as? HubError, hubErr.isAuthRevoked { return }
            wsError = errText(error, hub.t("saveFailed"))
        }
    }

    private func addWorkspace() async {
        let trimmed = newWorkspacePath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !busy, !wsBusy, !policyBusy, canEditWorkspaces else { return }
        wsBusy = true
        wsError = ""
        defer { wsBusy = false }
        do {
            let res = try await hub.addNodeWorkspace(path: trimmed, peerId: targetPeerId)
            if let list = res.workspaces {
                fetchedWorkspaces = list
            } else if let added = res.workspace {
                fetchedWorkspaces = displayedWorkspaces + [added]
            }
            if let restrict = res.restrictWorkspaces {
                fetchedRestrictWorkspaces = restrict
            }
            newWorkspacePath = ""
            onWorkspacesChanged?()
        } catch {
            if let hubErr = error as? HubError, hubErr.isAuthRevoked { return }
            wsError = errText(error, hub.t("saveFailed"))
        }
    }

    private func removeWorkspace(_ ws: NodeAuthorizedWorkspace) async {
        guard !ws.isSyncedProject, !busy, !wsBusy, !policyBusy, canEditWorkspaces else { return }
        wsBusy = true
        wsError = ""
        defer { wsBusy = false }
        do {
            let res = try await hub.removeNodeWorkspace(id: ws.id, peerId: targetPeerId)
            if let list = res.workspaces {
                fetchedWorkspaces = list
            } else {
                fetchedWorkspaces = displayedWorkspaces.filter { $0.id != ws.id }
            }
            if let restrict = res.restrictWorkspaces {
                fetchedRestrictWorkspaces = restrict
            }
            onWorkspacesChanged?()
        } catch {
            if let hubErr = error as? HubError {
                if hubErr.isAuthRevoked { return }
                if hubErr.isWorkspaceBoundToProject {
                    wsError = hub.t("peerAuthorizedFolderBoundHint")
                    return
                }
            }
            wsError = errText(error, hub.t("opFailed"))
        }
    }
}
