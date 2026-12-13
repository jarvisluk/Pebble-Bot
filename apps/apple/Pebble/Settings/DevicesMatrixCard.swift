import SwiftUI
import UniformTypeIdentifiers

struct DevicesMatrixCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var saved: String
    @Binding var error: String

    @State private var status: ClusterStatus?
    @State private var conflicts: [SyncConflictDetail] = []
    @State private var selectedPeer: MeshPeerItem?
    @State private var showConflictsSheet = false
    @State private var showJoinSheet = false
    @State private var busy = false
    @State private var feedbackSeq = 0
    @State private var autoOrderOverride: [MeshPeerItem]?
    @State private var draggedPeerId: String?
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 7

    var body: some View {
        Section {
            if let st = status {
                let peers = resolvedPeers(from: st)
                let autoPeers = resolvedAutoPeers(from: peers)
                let onDemandPeers = peers.filter { $0.scheduleMode == "on_demand" }
                let clientOnlyPeers = peers.filter { $0.scheduleMode == "client_only" }

                VStack(alignment: .leading, spacing: 12) {
                    headerRow(st)
                    summaryStrip(st, peers: peers)
                    stateNoteView(st, peers: peers)
                    autoScheduleGroup(st, autoPeers: autoPeers)
                    if !onDemandPeers.isEmpty {
                        onDemandGroup(st, onDemandPeers: onDemandPeers)
                    }
                    mobileRowView(st, clientOnlyPeers: clientOnlyPeers)
                }
                .padding(.vertical, 4)
            } else if hub.isConnected {
                HStack {
                    Spacer()
                    Button(hub.t("clusterJoinBtn")) {
                        feedbackSeq += 1
                        showJoinSheet = true
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(busy)
                }
            }
        } header: {
            Text(hub.t("meshDevicesTitle"))
        }
        .task(id: "\(hub.isConnected)|\(hub.baseURL)|\(hub.activeServerId ?? "")|\(hub.authToken)") {
            if !hub.isConnected {
                status = nil
                conflicts = []
                autoOrderOverride = nil
                return
            }
            await refresh()
        }
        .sheet(item: $selectedPeer) { peer in
            let currentPeers = status.map { resolvedPeers(from: $0) } ?? []
            let autoPeers = resolvedAutoPeers(from: currentPeers)
            let livePeer = currentPeers.first { $0.id == peer.id } ?? peer
            let selfPeer = currentPeers.first { $0.isSelf }
            let selfVer = status?.version ?? selfPeer?.version ?? ""
            let selfCanUpdate = selfPeer?.selfBundleSupported ?? false

            PeerDetailSheet(
                peer: livePeer,
                autoIndex: autoPeers.firstIndex { $0.id == livePeer.id } ?? -1,
                autoTotal: autoPeers.count,
                selfVersion: selfVer,
                selfCanUpdate: selfCanUpdate,
                minPeerVersion: status?.minPeerVersion,
                minNodeVersion: status?.minNodeVersion,
                busy: busy,
                onClose: { selectedPeer = nil },
                onMoveAutoPeer: { id, delta in
                    feedbackSeq += 1
                    Task { await moveAutoPeer(id, delta: delta) }
                },
                onChangeScheduleMode: { id, mode in
                    feedbackSeq += 1
                    Task { await changeScheduleMode(id, mode: mode) }
                },
                onOpenDesktopTarget: { target in
                    router.openDesktop(target)
                },
                onPullUpdate: { targetPeer in
                    feedbackSeq += 1
                    Task { await pullUpdateFromPeer(targetPeer) }
                },
                onRemovePeer: { targetPeer in
                    feedbackSeq += 1
                    Task { await authenticateAndRemovePeer(targetPeer) }
                }
            )
            .hubSheetFrame(width: 520, height: 580)
        }
        .sheet(isPresented: $showConflictsSheet) {
            conflictsSheet
        }
        .sheet(isPresented: $showJoinSheet) {
            ClusterJoinSheet(
                onJoined: { toastMsg in
                    showJoinSheet = false
                    saved = toastMsg
                    Task {
                        await refresh()
                        try? await hub.refreshBots()
                        if hub.projectsSupported {
                            _ = try? await hub.refreshProjects(quiet: true)
                        }
                        _ = try? await hub.refreshNodes()
                    }
                },
                onClose: { showJoinSheet = false }
            )
            .hubSheetFrame(width: 540, height: 620)
        }
        .sensoryFeedback(.selection, trigger: feedbackSeq)
    }

    @ViewBuilder
    private func headerRow(_ st: ClusterStatus) -> some View {
        let unresolvedCount = conflicts.filter { $0.status != "resolved" }.count
        FlowLayout(spacing: 8) {
            Button(hub.t("clusterJoinBtn")) {
                feedbackSeq += 1
                showJoinSheet = true
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground(disabled: busy)
            .controlSize(platformControlSize)
            .disabled(busy)

            Button(hub.t("devicesSyncNow")) {
                feedbackSeq += 1
                Task { await syncNow() }
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(busy)

            if unresolvedCount > 0 {
                Button(hub.t("devicesConflictBanner", ["n": "\(unresolvedCount)"])) {
                    showConflictsSheet = true
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        }
    }

    @ViewBuilder
    private func summaryStrip(_ st: ClusterStatus, peers: [MeshPeerItem]) -> some View {
        let meshInfo = st.mesh ?? hub.meshStatus
        let onlineCount = peers.filter(\.online).count
        let statusLabel = meshInfo?.enabled == true
            ? hub.t("meshEncryptedLabel")
            : (st.offline == true ? hub.t("devicesRunningOffline") : hub.t("online"))

        HStack(spacing: 8) {
            Circle()
                .fill(meshInfo?.enabled == true ? p.sageInk : (st.offline == true ? p.danger : p.mute))
                .frame(width: dotSize, height: dotSize)
                .accessibilityHidden(true)

            Text(hub.t("meshSummaryStrip", [
                "online": "\(onlineCount)",
                "total": "\(peers.count)",
                "status": statusLabel,
            ]))
            .font(AppFont.font(.caption, weight: .semibold))
            .foregroundStyle(p.text)

            Spacer(minLength: 4)

            if let pid = meshInfo?.peerId, !pid.isEmpty {
                Text(String(pid.prefix(12)))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    @ViewBuilder
    private func stateNoteView(_ st: ClusterStatus, peers: [MeshPeerItem]) -> some View {
        let unresolvedCount = conflicts.filter { $0.status != "resolved" }.count
        let incompatibleCount = peers.filter { $0.compatStatus == "incompatible" }.count
        if st.offline == true || unresolvedCount > 0 || incompatibleCount > 0 {
            VStack(alignment: .leading, spacing: 6) {
                if st.offline == true {
                    HStack(spacing: 8) {
                        Circle().fill(p.busy).frame(width: dotSize, height: dotSize)
                        Text(hub.t("devicesRunningOffline"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text)
                    }
                }
                if incompatibleCount > 0 {
                    HStack(spacing: 8) {
                        Circle().fill(p.danger).frame(width: dotSize, height: dotSize)
                        Text(hub.t("devicesCompatBanner", ["n": "\(incompatibleCount)"]))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.danger)
                    }
                }
                if unresolvedCount > 0 {
                    HStack(spacing: 8) {
                        Circle().fill(p.danger).frame(width: dotSize, height: dotSize)
                        Text(hub.t("devicesConflictBanner", ["n": "\(unresolvedCount)"]))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text)
                        Spacer()
                        Button(hub.t("devicesViewConflict")) {
                            showConflictsSheet = true
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                }
            }
            .padding(10)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }

    @ViewBuilder
    private func autoScheduleGroup(_ st: ClusterStatus, autoPeers: [MeshPeerItem]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(hub.t("meshAutoScheduleGroup"))
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
            Text(hub.t("meshDevicesHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)

            if autoPeers.isEmpty {
                Text(hub.t("noRemoteNodes"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                    .padding(12)
                    .frame(maxWidth: .infinity)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(p.s2, style: StrokeStyle(lineWidth: 1, dash: [4, 4]))
                    )
            } else {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(autoPeers.enumerated()), id: \.element.id) { idx, peer in
                        autoPeerRow(st, peer: peer, rank: idx + 1, total: autoPeers.count)
                    }
                }
            }
        }
    }

    private func autoPeerRow(_ st: ClusterStatus, peer: MeshPeerItem, rank: Int, total: Int) -> some View {
        let isDragging = draggedPeerId == peer.id
        return HStack(spacing: 8) {
            Image(systemName: "line.3.horizontal")
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
                .frame(width: 24, height: 28)
                .accessibilityHidden(true)

            Text("#\(rank)")
                .font(AppFont.font(.caption, weight: .bold, design: .monospaced))
                .foregroundStyle(peer.online ? p.text : p.mute)
                .padding(.horizontal, 7)
                .padding(.vertical, 3)
                .background(p.s1, in: Capsule())

            Button {
                feedbackSeq += 1
                selectedPeer = peer
            } label: {
                peerRowContent(st, peer: peer)
            }
            .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 12))
        }
        .opacity(isDragging ? 0.5 : 1.0)
        .onDrag {
            draggedPeerId = peer.id
            if autoOrderOverride == nil {
                autoOrderOverride = resolvedAutoPeers(from: resolvedPeers(from: st))
            }
            return NSItemProvider(object: peer.id as NSString)
        }
        .onDrop(
            of: [UTType.text],
            delegate: MeshPeerDropDelegate(
                targetId: peer.id,
                draggedPeerId: $draggedPeerId,
                autoOrderOverride: $autoOrderOverride,
                onCommit: {
                    Task { await commitAutoOrderOverride() }
                }
            )
        )
        .accessibilityAction(named: Text(hub.t("meshMoveUp"))) {
            if rank > 1 {
                Task { await moveAutoPeer(peer.id, delta: -1) }
            }
        }
        .accessibilityAction(named: Text(hub.t("meshMoveDown"))) {
            if rank < total {
                Task { await moveAutoPeer(peer.id, delta: 1) }
            }
        }
    }

    @ViewBuilder
    private func onDemandGroup(_ st: ClusterStatus, onDemandPeers: [MeshPeerItem]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(hub.t("meshOnDemandGroup"))
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
            Text(hub.t("meshOnDemandHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)

            VStack(alignment: .leading, spacing: 6) {
                ForEach(onDemandPeers) { peer in
                    HStack(spacing: 8) {
                        Button {
                            feedbackSeq += 1
                            selectedPeer = peer
                        } label: {
                            peerRowContent(st, peer: peer)
                        }
                        .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 12))

                        Button(hub.t("meshMoveToAuto")) {
                            feedbackSeq += 1
                            Task { await changeScheduleMode(peer.id, mode: "auto") }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busy)
                    }
                }
            }
        }
    }

    private func peerRowContent(_ st: ClusterStatus, peer: MeshPeerItem) -> some View {
        HStack(spacing: 8) {
            Circle()
                .fill(peer.online ? p.sageInk : p.s2)
                .frame(width: dotSize, height: dotSize)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(peer.name)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)

                    if hub.isThisDevicePeer(peer) {
                        Tag(text: hub.t("meshThisDeviceBadge"), bg: p.s2, fg: p.text)
                    }
                }

                let subtitle = peerSubtitleText(st, peer: peer)
                Text(subtitle)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(peer.compatStatus == "incompatible" ? p.danger : p.mute)
                    .lineLimit(1)
            }

            Spacer(minLength: 4)

            if let bots = peer.activeBots, !bots.isEmpty {
                Tag(text: bots[0].name ?? bots[0].id, bg: p.sage, fg: p.sageInk)
            } else if !peer.online {
                Tag(text: hub.t("offline"), bg: p.s1, fg: p.mute)
            }

            Image(systemName: "chevron.right")
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .frame(minHeight: platformMinHitTarget)
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private func mobileRowView(_ st: ClusterStatus, clientOnlyPeers: [MeshPeerItem]) -> some View {
        if !clientOnlyPeers.isEmpty || !st.mobileClients.isEmpty {
            Divider()
            FlowLayout(spacing: 6) {
                Text(hub.t("meshMobileCompanions"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                ForEach(clientOnlyPeers) { peer in
                    Button {
                        feedbackSeq += 1
                        selectedPeer = peer
                    } label: {
                        Tag(
                            text: "\(peer.name) · \(hub.t("meshScheduleClientOnly"))",
                            bg: peer.online ? p.sage : p.s1,
                            fg: peer.online ? p.sageInk : p.mute
                        )
                    }
                    .buttonStyle(.borderless)
                }
                ForEach(st.mobileClients) { m in
                    Tag(text: m.name, bg: p.s1, fg: p.text2)
                }
                Spacer(minLength: 4)
                if let activeHost = st.hosts.first(where: { $0.hostId == st.activeHostId }) ?? st.hosts.first {
                    Text(hub.t("devicesConnectedTo", ["host": activeHost.name]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
            }
        }
    }

    private var conflictsSheet: some View {
        HubSheetScaffold(title: hub.t("devicesConflictTitle"), onClose: { showConflictsSheet = false }) {
            Form {
                ForEach(conflicts.filter { $0.status != "resolved" }) { c in
                    Section {
                        Text(c.path)
                            .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                            .foregroundStyle(p.text)

                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(hub.t("devicesConflictLocal"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                Spacer()
                                Button(hub.t("devicesKeepLocal")) {
                                    feedbackSeq += 1
                                    Task { await resolveConflict(c.conflictId, action: "keep_local") }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                            Text(c.localPreview ?? "—")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text)
                                .textSelection(.enabled)
                                .lineLimit(6)
                        }

                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(hub.t("devicesConflictRemote", ["host": c.remoteHost ?? "peer"]))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                Spacer()
                                Button(hub.t("devicesKeepConflict")) {
                                    feedbackSeq += 1
                                    Task { await resolveConflict(c.conflictId, action: "keep_conflict") }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                            Text(c.conflictPreview ?? "—")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text)
                                .textSelection(.enabled)
                                .lineLimit(6)
                        }

                        Button(hub.t("devicesKeepBoth")) {
                            feedbackSeq += 1
                            Task { await resolveConflict(c.conflictId, action: "keep_both") }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 480, height: 520)
    }

    private func resolvedPeers(from st: ClusterStatus) -> [MeshPeerItem] {
        if let peers = st.peers, !peers.isEmpty {
            return peers
        }
        var out: [MeshPeerItem] = []
        var seen: Set<String> = []
        var rank = 1
        for h in st.hosts {
            seen.insert(h.hostId.lowercased())
            let tier = (h.priorityTier ?? "").lowercased()
            let mode = tier == "on_demand" ? "on_demand" : tier == "client_only" ? "client_only" : "auto"
            out.append(MeshPeerItem(
                id: h.hostId,
                name: h.name,
                isSelf: h.isSelf,
                online: h.online,
                os: h.os,
                arch: h.arch,
                version: h.version,
                commit: h.commit,
                installKind: h.installKind,
                minPeerVersion: h.minPeerVersion,
                updateState: h.updateState,
                selfBundleSupported: h.selfBundleSupported,
                compatStatus: h.compatStatus,
                compatReason: h.compatReason,
                requiredVersion: h.requiredVersion,
                scheduleMode: mode,
                scheduleRank: mode == "auto" ? rank : 0,
                priorityTier: h.priorityTier,
                priorityWeight: h.priorityWeight,
                allowPeerView: h.allowPeerView,
                allowPeerControl: h.allowPeerControl,
                desktopTarget: h.isSelf ? "local" : "host:\(h.hostId)",
                sourceKind: "host",
                canRemove: !h.isSelf,
                activeBots: h.activeBots,
                lastSyncAt: h.lastSyncAt
            ))
            if mode == "auto" { rank += 1 }
        }
        for n in st.nodes where !seen.contains(n.id.lowercased()) {
            seen.insert(n.id.lowercased())
            let tier = (n.priorityTier ?? "").lowercased()
            let mode = tier == "on_demand" ? "on_demand" : tier == "client_only" ? "client_only" : "auto"
            let hasDesk = n.permissions?.contains("desktop") ?? false
            out.append(MeshPeerItem(
                id: n.id,
                name: n.displayName,
                isSelf: false,
                online: n.online,
                os: n.os,
                arch: n.arch,
                version: n.version,
                installKind: n.installKind,
                updateState: n.updateState,
                compatStatus: n.compatStatus,
                compatReason: n.compatReason,
                requiredVersion: n.requiredVersion,
                scheduleMode: mode,
                scheduleRank: mode == "auto" ? rank : 0,
                priorityTier: n.priorityTier,
                priorityWeight: n.priorityWeight,
                onBattery: n.onBattery,
                activeTaskCount: n.activeTaskCount,
                rttMs: n.rttMs,
                allowPeerView: hasDesk,
                allowPeerControl: hasDesk,
                desktopTarget: n.id,
                sourceKind: "node",
                canRemove: false,
                workspaces: n.workspaces,
                permissions: n.permissions,
                maxPermissionMode: n.maxPermissionMode,
                activeBots: n.activeBots
            ))
            if mode == "auto" { rank += 1 }
        }
        return out
    }

    private func resolvedAutoPeers(from peers: [MeshPeerItem]) -> [MeshPeerItem] {
        let base = peers.filter { $0.scheduleMode == "auto" }
        guard let override = autoOrderOverride else {
            return base
        }
        let byId = Dictionary(uniqueKeysWithValues: base.map { ($0.id, $0) })
        var ordered = override.compactMap { byId[$0.id] }
        let seen = Set(ordered.map(\.id))
        ordered.append(contentsOf: base.filter { !seen.contains($0.id) })
        return ordered
    }

    private func peerSubtitleText(_ st: ClusterStatus, peer: MeshPeerItem) -> String {
        if peer.compatStatus == "incompatible" {
            let min = peer.requiredVersion
                ?? ((peer.sourceKind == "node" ? st.minNodeVersion : st.minPeerVersion) ?? "")
            return peer.compatReason == "local_version_too_old"
                ? hub.t("devicesCompatIncompatibleLocal", ["min": min])
                : hub.t("devicesCompatIncompatiblePeer", ["min": min])
        }
        if peer.compatStatus == "outdated" {
            return hub.t("devicesCompatOutdated")
        }
        let osArch = [peer.os ?? "", peer.arch ?? ""].filter { !$0.isEmpty }.joined(separator: "/")
        let ver = (peer.version?.isEmpty == false) ? "v\(peer.version!)" : ""
        let harnesses = (peer.harnesses ?? []).prefix(3).joined(separator: ", ")
        let embed = (peer.embeddingModels?.isEmpty == false) ? hub.t("meshEmbeddingLabel") : ""
        let batt = peer.onBattery == true ? hub.t("meshBatteryBadge") : ""
        let rtt = (peer.rttMs ?? 0) > 0 ? "\(peer.rttMs!) ms" : ""
        let parts = [osArch, ver, harnesses, embed, batt, rtt].filter { !$0.isEmpty }
        return parts.isEmpty ? (peer.online ? hub.t("online") : hub.t("offline")) : parts.joined(separator: " · ")
    }

    private func refresh() async {
        guard hub.isConnected else { return }
        if let st = try? await hub.fetchClusterStatus() {
            status = st
            autoOrderOverride = nil
            conflicts = st.conflicts ?? []
        }
        if let list = try? await hub.fetchSyncConflicts() {
            conflicts = list
        }
    }

    private func commitAutoOrderOverride() async {
        guard let st = status, let ordered = autoOrderOverride, !busy else {
            autoOrderOverride = nil
            return
        }
        let onDemandIds = resolvedPeers(from: st).filter { $0.scheduleMode == "on_demand" }.map(\.id)
        await submitAutoOrder(ordered.map(\.id), onDemandIds: onDemandIds)
    }

    private func moveAutoPeer(_ peerId: String, delta: Int) async {
        guard let st = status, !busy else { return }
        let peers = resolvedPeers(from: st)
        var ids = resolvedAutoPeers(from: peers).map(\.id)
        let onDemandIds = peers.filter { $0.scheduleMode == "on_demand" }.map(\.id)
        guard let idx = ids.firstIndex(of: peerId) else { return }
        let next = idx + delta
        guard next >= 0, next < ids.count else { return }
        ids.swapAt(idx, next)
        await submitAutoOrder(ids, onDemandIds: onDemandIds)
    }

    private func submitAutoOrder(_ ids: [String], onDemandIds: [String]) async {
        busy = true
        defer { busy = false }
        do {
            _ = try await hub.reorderMeshDevices(ids, onDemandDevices: onDemandIds)
            await refresh()
            saved = hub.t("meshOrderSaved")
        } catch {
            autoOrderOverride = nil
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func changeScheduleMode(_ peerId: String, mode: String) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            _ = try await hub.setPeerScheduleMode(peerId, mode: mode)
            await refresh()
            saved = hub.t("settingsSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func authenticateAndRemovePeer(_ peer: MeshPeerItem) async {
        let ok = await platformAuthenticateLocal(reason: hub.t("devicesRemoveAuthReason"))
        guard ok else { return }
        busy = true
        defer { busy = false }
        do {
            try await hub.removeClusterHost(peer.id, confirmLocalAuth: true)
            selectedPeer = nil
            await refresh()
            saved = hub.t("devicesRemoved")
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }

    private func syncNow() async {
        busy = true
        defer { busy = false }
        do {
            try await hub.syncClusterNow()
            await refresh()
            saved = hub.t("devicesSyncDone")
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }

    private func pullUpdateFromPeer(_ peer: MeshPeerItem) async {
        busy = true
        defer { busy = false }
        await hub.applyUpdate(fromPeer: peer.id)
        if let st = hub.updateStatus, st.state == "error" {
            self.error = st.error ?? hub.t("updateErrApply")
            return
        }
        saved = hub.t("devicesPullUpdateStarted", [
            "version": peer.version ?? "",
            "host": peer.name,
        ])
        await refresh()
    }

    private func resolveConflict(_ id: String, action: String) async {
        busy = true
        defer { busy = false }
        do {
            try await hub.resolveSyncConflict(id: id, action: action)
            await refresh()
            saved = hub.t("devicesConflictResolved")
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }
}

private struct MeshPeerDropDelegate: DropDelegate {
    let targetId: String
    @Binding var draggedPeerId: String?
    @Binding var autoOrderOverride: [MeshPeerItem]?
    let onCommit: () -> Void

    func dropEntered(info: DropInfo) {
        guard let fromId = draggedPeerId,
              fromId != targetId,
              var list = autoOrderOverride,
              let fromIdx = list.firstIndex(where: { $0.id == fromId }),
              let toIdx = list.firstIndex(where: { $0.id == targetId })
        else { return }
        withAnimation(.snappy(duration: 0.18)) {
            let moved = list.remove(at: fromIdx)
            list.insert(moved, at: toIdx)
            autoOrderOverride = list
        }
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        DropProposal(operation: .move)
    }

    func performDrop(info: DropInfo) -> Bool {
        draggedPeerId = nil
        onCommit()
        return true
    }
}
