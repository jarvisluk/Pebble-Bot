import SwiftUI

struct DevicesMatrixCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    @Binding var saved: String
    @Binding var error: String

    @State private var status: ClusterStatus?
    @State private var conflicts: [SyncConflictDetail] = []
    @State private var selectedHost: ClusterHostView?
    @State private var selectedNode: ClusterNodeView?
    @State private var showConflictsSheet = false
    @State private var showJoinSheet = false
    @State private var busy = false
    @State private var feedbackSeq = 0
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 7

    var body: some View {
        Section {
            if let st = status {
                VStack(alignment: .leading, spacing: 12) {
                    headerRow(st)
                    stateNoteView(st)
                    topologyView(st)
                    mobileRowView(st)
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
            Text(hub.t("devicesCardTitle"))
        }
        .task(id: "\(hub.isConnected)|\(hub.baseURL)|\(hub.activeServerId ?? "")|\(hub.authToken)") {
            if !hub.isConnected {
                status = nil
                conflicts = []
                return
            }
            await refresh()
        }
        .sheet(item: $selectedHost) { host in
            hostDetailSheet(host)
        }
        .sheet(item: $selectedNode) { node in
            nodeDetailSheet(node)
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
        HStack(spacing: 8) {
            Spacer()
            Button(hub.t("clusterJoinBtn")) {
                feedbackSeq += 1
                showJoinSheet = true
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(busy)

            if st.hosts.count > 1 {
                Button(hub.t("devicesSyncNow")) {
                    feedbackSeq += 1
                    Task { await syncNow() }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busy)
            }
        }
    }

    private func isActiveUpdateState(_ state: String?) -> Bool {
        guard let s = state else { return false }
        return s == "downloading" || s == "verifying" || s == "waiting_idle" || s == "draining" || s == "restarting"
    }

    private func compatSummaryText(
        compatStatus: String?,
        compatReason: String?,
        requiredVersion: String?,
        fallbackMin: String?
    ) -> String {
        if compatStatus == "incompatible" {
            let minVer = (requiredVersion?.isEmpty == false ? requiredVersion! : (fallbackMin ?? ""))
            if compatReason == "local_version_too_old" {
                return hub.t("devicesCompatIncompatibleLocal", ["min": minVer])
            }
            return hub.t("devicesCompatIncompatiblePeer", ["min": minVer])
        }
        if compatStatus == "outdated" {
            return hub.t("devicesCompatOutdated")
        }
        return ""
    }

    @ViewBuilder
    private func stateNoteView(_ st: ClusterStatus) -> some View {
        let unresolved = conflicts.filter { $0.status != "resolved" }
        let incompatibleCount =
            st.hosts.filter { $0.compatStatus == "incompatible" }.count +
            st.nodes.filter { $0.compatStatus == "incompatible" }.count
        if st.offline == true || !unresolved.isEmpty || incompatibleCount > 0 {
            VStack(alignment: .leading, spacing: 8) {
                if st.offline == true {
                    HStack(spacing: 8) {
                        Circle().fill(p.busy).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                        Text(hub.t("devicesRunningOffline"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text)
                    }
                }
                if incompatibleCount > 0 {
                    HStack(spacing: 8) {
                        Circle().fill(p.danger).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                        Text(hub.t("devicesCompatBanner", ["n": "\(incompatibleCount)"]))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text)
                    }
                }
                if !unresolved.isEmpty {
                    HStack(spacing: 8) {
                        Circle().fill(p.busy).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                        Text(hub.t("devicesConflictBanner", ["n": "\(unresolved.count)"]))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text)
                        Spacer(minLength: 6)
                        Button(hub.t("devicesViewConflict")) {
                            feedbackSeq += 1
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
    private func topologyView(_ st: ClusterStatus) -> some View {
        if compact {
            VStack(alignment: .leading, spacing: 14) {
                hostsColumn(st)
                nodesColumn(st)
            }
        } else {
            ViewThatFits(in: .horizontal) {
                ZStack {
                    if !st.nodes.isEmpty {
                        bezierOverlay(st)
                    }
                    HStack(alignment: .top, spacing: 36) {
                        hostsColumn(st)
                            .frame(minWidth: 200, maxWidth: .infinity, alignment: .leading)
                        nodesColumn(st)
                            .frame(minWidth: 200, maxWidth: .infinity, alignment: .leading)
                    }
                }
                VStack(alignment: .leading, spacing: 14) {
                    hostsColumn(st)
                    nodesColumn(st)
                }
            }
        }
    }

    private func bezierOverlay(_ st: ClusterStatus) -> some View {
        Canvas { ctx, size in
            let activeIdx = st.hosts.firstIndex { $0.hostId == st.activeHostId } ?? 0
            let rowH: CGFloat = platformIsTouch ? 68 : 54
            let headerH: CGFloat = 22
            let x0 = size.width * 0.5 - 18
            let x1 = size.width * 0.5 + 18
            let y0 = headerH + CGFloat(activeIdx) * (rowH + 8) + rowH * 0.5
            let k = max(14, (x1 - x0) * 0.5)

            for (i, n) in st.nodes.enumerated() {
                let y1 = headerH + CGFloat(i) * (rowH + 8) + rowH * 0.5
                var path = Path()
                path.move(to: CGPoint(x: x0, y: y0))
                path.addCurve(
                    to: CGPoint(x: x1, y: y1),
                    control1: CGPoint(x: x0 + k, y: y0),
                    control2: CGPoint(x: x1 - k, y: y1)
                )
                let style = n.online
                    ? StrokeStyle(lineWidth: (n.activeBots?.isEmpty == false) ? 2 : 1.5, lineCap: .round)
                    : StrokeStyle(lineWidth: 1.2, lineCap: .round, dash: [4, 4])
                let strokeColor = (n.activeBots?.first?.color).map { Color(hex: $0) } ?? p.s3
                ctx.stroke(path, with: .color(strokeColor), style: style)
            }
        }
        .allowsHitTesting(false)
    }

    private func hostsColumn(_ st: ClusterStatus) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(hub.t("devicesBotHosts"))
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)

            ForEach(Array(st.hosts.enumerated()), id: \.element.id) { idx, host in
                let isActive = host.hostId == st.activeHostId
                HStack(spacing: 8) {
                    Button {
                        feedbackSeq += 1
                        selectedHost = host
                    } label: {
                        HStack(spacing: 10) {
                            Text("#\(host.rank)")
                                .font(AppFont.font(.caption, weight: .bold, design: .monospaced))
                                .foregroundStyle(isActive ? p.text : p.mute)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(host.name)
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                let baseRole = !host.online ? hub.t("devicesOfflineHost") : (isActive ? hub.t("devicesActiveHost") : hub.t("devicesStandbyHost"))
                                let verTag = (host.version?.isEmpty == false) ? "v\(host.version!)" : ""
                                let compatTxt = compatSummaryText(
                                    compatStatus: host.compatStatus,
                                    compatReason: host.compatReason,
                                    requiredVersion: host.requiredVersion,
                                    fallbackMin: st.minPeerVersion
                                )
                                let hostSub: String = {
                                    if host.compatStatus == "incompatible" {
                                        return [verTag, compatTxt].filter { !$0.isEmpty }.joined(separator: " · ")
                                    }
                                    if isActiveUpdateState(host.updateState) {
                                        return [verTag, hub.t("devicesUpdatingState")].filter { !$0.isEmpty }.joined(separator: " · ")
                                    }
                                    let tierTag = (host.priorityTier?.isEmpty == false)
                                        ? hub.t(NodePriorityTiers.labelKey(host.priorityTier))
                                        : ""
                                    return [baseRole, tierTag, verTag, host.compatStatus == "outdated" ? compatTxt : ""]
                                        .filter { !$0.isEmpty }
                                        .joined(separator: " · ")
                                }()
                                Text(hostSub)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(host.compatStatus == "incompatible" ? p.danger : p.mute)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 4)
                            if isActive {
                                Circle().fill(p.sageInk).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                            }
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .frame(minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 12))

                    if !compact && st.hosts.count > 1 {
                        HStack(spacing: 4) {
                            Button {
                                feedbackSeq += 1
                                Task { await moveHost(host.hostId, delta: -1) }
                            } label: {
                                Image(systemName: "arrow.up")
                                    .font(AppFont.font(.caption))
                                    .hubTouchTarget()
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(hub.t("moveUp"))
                            .help(hub.t("moveUp"))
                            .disabled(busy || idx == 0)

                            Button {
                                feedbackSeq += 1
                                Task { await moveHost(host.hostId, delta: 1) }
                            } label: {
                                Image(systemName: "arrow.down")
                                    .font(AppFont.font(.caption))
                                    .hubTouchTarget()
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(hub.t("moveDown"))
                            .help(hub.t("moveDown"))
                            .disabled(busy || idx == st.hosts.count - 1)
                        }
                        .foregroundStyle(p.text2)
                        .padding(.trailing, 6)
                    }
                }
                .background(host.online ? p.s1 : Color.clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
    }

    private func nodesColumn(_ st: ClusterStatus) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(hub.t("devicesOtherNodes"))
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)

            if st.nodes.isEmpty {
                Text(hub.t("devicesNoOtherNodes"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity)
                    .padding(12)
                    .overlay(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .strokeBorder(p.s2, style: StrokeStyle(lineWidth: 1, dash: [4, 4]))
                    )
            } else {
                ForEach(st.nodes) { node in
                    Button {
                        feedbackSeq += 1
                        selectedNode = node
                    } label: {
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(node.displayName)
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                let verTag = (node.version?.isEmpty == false) ? "v\(node.version!)" : ""
                                let nodeSub: String = {
                                    if !node.online {
                                        return hub.t("devicesOfflineHost")
                                    }
                                    if node.compatStatus == "incompatible" {
                                        let minVer = (node.requiredVersion?.isEmpty == false ? node.requiredVersion! : (st.minNodeVersion ?? ""))
                                        return [verTag, hub.t("devicesCompatIncompatiblePeer", ["min": minVer])]
                                            .filter { !$0.isEmpty }
                                            .joined(separator: " · ")
                                    }
                                    if isActiveUpdateState(node.updateState) {
                                        return [verTag, hub.t("devicesUpdatingState")].filter { !$0.isEmpty }.joined(separator: " · ")
                                    }
                                    let plat = [node.os, node.arch].compactMap { $0 }.joined(separator: " · ")
                                    let rttTag = (node.rttMs ?? 0) > 0 ? "\(node.rttMs!)ms" : ""
                                    return [plat, rttTag, verTag, node.compatStatus == "outdated" ? hub.t("devicesCompatOutdated") : ""]
                                        .filter { !$0.isEmpty }
                                        .joined(separator: " · ")
                                }()
                                Text(nodeSub)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(node.compatStatus == "incompatible" ? p.danger : p.mute)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 4)
                            if node.online || (node.priorityTier?.isEmpty == false) {
                                let tier = NodePriorityTiers.normalize(node.priorityTier)
                                Tag(
                                    text: hub.t(NodePriorityTiers.labelKey(tier)),
                                    bg: tier == "primary" ? p.lilac : p.card,
                                    fg: tier == "primary" ? p.lilacInk : p.text2
                                )
                            }
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .frame(minHeight: platformMinHitTarget)
                        .background(node.online ? p.s1 : Color.clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 12))
                }
            }
        }
    }

    @ViewBuilder
    private func mobileRowView(_ st: ClusterStatus) -> some View {
        if !st.mobileClients.isEmpty {
            let activeName = st.hosts.first(where: { $0.hostId == st.activeHostId })?.name ?? st.activeHostId
            Divider()
            VStack(alignment: .leading, spacing: 6) {
                FlowLayout(spacing: 8) {
                    Text(hub.t("devicesMobileEntries"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                    ForEach(st.mobileClients.prefix(4)) { m in
                        Tag(text: m.name, bg: p.s1, fg: p.text2)
                    }
                }
                Text(hub.t("devicesConnectedTo", ["host": activeName]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func hostDetailSheet(_ host: ClusterHostView) -> some View {
        let currentHost = status?.hosts.first(where: { $0.hostId == host.hostId }) ?? host
        let tier = NodePriorityTiers.normalize(currentHost.priorityTier ?? (currentHost.isSelf ? hub.settings?.node?.priorityTier : nil))
        let priorityOptions = NodePriorityTiers.ordered.map { ($0, hub.t(NodePriorityTiers.labelKey($0))) }
        let selfHost = status?.hosts.first(where: { $0.isSelf })
        let selfVer = (status?.version?.isEmpty == false ? status?.version : selfHost?.version) ?? ""
        let selfCanUpdate = selfHost?.selfBundleSupported ?? hub.updateStatus?.selfUpdateSupported ?? false
        let canPullFromPeer = !currentHost.isSelf
            && currentHost.online
            && selfCanUpdate
            && (currentHost.version?.isEmpty == false)
            && !selfVer.isEmpty
            && isSemVerNewer(currentHost.version!, than: selfVer)

        return HubSheetScaffold(title: currentHost.name, onClose: { selectedHost = nil }) {
            Form {
                Section {
                    LabeledContent(hub.t("devicesRoleAndPriority")) {
                        Text(hub.t("devicesPriorityRank", ["rank": "\(currentHost.rank)"]))
                            .foregroundStyle(p.text)
                    }

                    if currentHost.isSelf {
                        VStack(alignment: .leading, spacing: 3) {
                            HubMenuPicker(
                                title: hub.t("nodePriorityLabel"),
                                selection: Binding(
                                    get: { tier },
                                    set: { next in
                                        guard next != tier else { return }
                                        Task { await updateHostPriority(currentHost, tier: next) }
                                    }
                                ),
                                options: priorityOptions,
                                disabled: busy
                            )
                            Text(hub.t(NodePriorityTiers.descKey(tier)))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    } else if currentHost.priorityTier?.isEmpty == false {
                        LabeledContent(hub.t("nodePriorityLabel")) {
                            Text(hub.t(NodePriorityTiers.labelKey(currentHost.priorityTier)))
                                .foregroundStyle(p.text)
                        }
                    }

                    if (currentHost.version?.isEmpty == false) || currentHost.compatStatus == "incompatible" || isActiveUpdateState(currentHost.updateState) {
                        let verTag = (currentHost.version?.isEmpty == false) ? "v\(currentHost.version!)" : ""
                        let extra = isActiveUpdateState(currentHost.updateState)
                            ? hub.t("devicesUpdatingState")
                            : compatSummaryText(
                                compatStatus: currentHost.compatStatus,
                                compatReason: currentHost.compatReason,
                                requiredVersion: currentHost.requiredVersion,
                                fallbackMin: status?.minPeerVersion
                            )
                        let verLine = [verTag, extra].filter { !$0.isEmpty }.joined(separator: " · ")
                        LabeledContent(hub.t("devicesVersion")) {
                            Text(verLine.isEmpty ? "—" : verLine)
                                .foregroundStyle(currentHost.compatStatus == "incompatible" ? p.danger : p.text)
                        }
                    }
                }

                Section {
                    if let st = status, st.hosts.count > 1,
                       let idx = st.hosts.firstIndex(where: { $0.hostId == currentHost.hostId })
                    {
                        FlowLayout(spacing: 8) {
                            Button(hub.t("devicesMoveUp")) {
                                feedbackSeq += 1
                                Task { await moveHost(currentHost.hostId, delta: -1) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy || idx == 0)

                            Button(hub.t("devicesMoveDown")) {
                                feedbackSeq += 1
                                Task { await moveHost(currentHost.hostId, delta: 1) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy || idx == st.hosts.count - 1)
                        }
                    }

                    FlowLayout(spacing: 8) {
                        Button(hub.t("devicesOpenDesktop")) {
                            feedbackSeq += 1
                            let target = currentHost.isSelf ? "local" : "host:\(currentHost.hostId)"
                            selectedHost = nil
                            router.openDesktop(target)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)

                        if canPullFromPeer, let peerVer = currentHost.version {
                            Button(hub.t("devicesPullUpdateFromPeer", ["version": peerVer])) {
                                feedbackSeq += 1
                                Task { await pullUpdateFromHost(currentHost) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy)
                        }

                        if !currentHost.isSelf {
                            Button(hub.t("devicesRemoveHost"), role: .destructive) {
                                feedbackSeq += 1
                                Task { await authenticateAndRemoveHost(currentHost) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy)
                        }
                    }
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 480, height: 520)
    }

    private func nodeDetailSheet(_ node: ClusterNodeView) -> some View {
        let currentNode = status?.nodes.first(where: { $0.id == node.id }) ?? node
        let tier = NodePriorityTiers.normalize(currentNode.priorityTier)
        let priorityOptions = NodePriorityTiers.ordered.map { ($0, hub.t(NodePriorityTiers.labelKey($0))) }

        return HubSheetScaffold(title: currentNode.displayName, onClose: { selectedNode = nil }) {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: 3) {
                        HubMenuPicker(
                            title: hub.t("nodePriorityLabel"),
                            selection: Binding(
                                get: { tier },
                                set: { next in
                                    guard next != tier else { return }
                                    Task { await updateNodePriority(currentNode, tier: next) }
                                }
                            ),
                            options: priorityOptions,
                            disabled: busy
                        )
                        Text(hub.t(NodePriorityTiers.descKey(tier)))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    if (currentNode.version?.isEmpty == false) || currentNode.compatStatus == "incompatible" || isActiveUpdateState(currentNode.updateState) {
                        let verTag = (currentNode.version?.isEmpty == false) ? "v\(currentNode.version!)" : ""
                        let extra: String = {
                            if isActiveUpdateState(currentNode.updateState) {
                                return hub.t("devicesUpdatingState")
                            }
                            if currentNode.compatStatus == "incompatible" {
                                let minVer = (currentNode.requiredVersion?.isEmpty == false ? currentNode.requiredVersion! : (status?.minNodeVersion ?? ""))
                                return hub.t("devicesCompatIncompatiblePeer", ["min": minVer])
                            }
                            if currentNode.compatStatus == "outdated" {
                                return hub.t("devicesCompatOutdated")
                            }
                            return ""
                        }()
                        let verLine = [verTag, extra].filter { !$0.isEmpty }.joined(separator: " · ")
                        LabeledContent(hub.t("devicesVersion")) {
                            Text(verLine.isEmpty ? "—" : verLine)
                                .foregroundStyle(currentNode.compatStatus == "incompatible" ? p.danger : p.text)
                        }
                    }

                    if let perms = currentNode.permissions, !perms.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(hub.t("devicesPermissions"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                            FlowLayout(spacing: 8) {
                                ForEach(perms, id: \.self) { perm in
                                    Tag(text: perm, bg: p.s1, fg: p.text2)
                                }
                            }
                        }
                    }
                }

                if currentNode.online && currentNode.compatStatus != "incompatible" && (currentNode.permissions ?? []).contains("desktop") {
                    Section {
                        Button(hub.t("devicesOpenDesktop")) {
                            feedbackSeq += 1
                            selectedNode = nil
                            router.openDesktop(currentNode.id)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                    }
                }
            }
            .hubForm()
        }
        .hubSheetFrame(width: 480, height: 520)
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

    private func refresh() async {
        guard hub.isConnected else { return }
        if let st = try? await hub.fetchClusterStatus() {
            status = st
        }
        if let list = try? await hub.fetchSyncConflicts(diff: true) {
            conflicts = list
        }
    }

    private func moveHost(_ hostId: String, delta: Int) async {
        guard let st = status else { return }
        var ids = st.hosts.map(\.hostId)
        guard let idx = ids.firstIndex(of: hostId) else { return }
        let nextIdx = idx + delta
        guard nextIdx >= 0, nextIdx < ids.count else { return }
        ids.swapAt(idx, nextIdx)
        busy = true
        defer { busy = false }
        do {
            try await hub.reorderClusterHosts(ids)
            await refresh()
            saved = hub.t("devicesReordered")
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func authenticateAndRemoveHost(_ host: ClusterHostView) async {
        let ok = await platformAuthenticateLocal(reason: hub.t("devicesRemoveAuthReason"))
        guard ok else { return }
        busy = true
        defer { busy = false }
        do {
            try await hub.removeClusterHost(host.hostId, confirmLocalAuth: true)
            selectedHost = nil
            await refresh()
            saved = hub.t("devicesRemoved")
        } catch {
            self.error = error.localizedDescription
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
            self.error = error.localizedDescription
        }
    }

    private func pullUpdateFromHost(_ host: ClusterHostView) async {
        busy = true
        defer { busy = false }
        await hub.applyUpdate(fromPeer: host.hostId)
        if let st = hub.updateStatus, st.state == "error" {
            self.error = st.error ?? hub.t("updateErrApply")
            return
        }
        saved = hub.t("devicesPullUpdateStarted", [
            "version": host.version ?? "",
            "host": host.name,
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
            self.error = error.localizedDescription
        }
    }

    private func updateHostPriority(_ host: ClusterHostView, tier: String) async {
        busy = true
        defer { busy = false }
        do {
            _ = try await hub.saveLocalNodePriority(tier: tier)
            await refresh()
            if let updated = status?.hosts.first(where: { $0.hostId == host.hostId }) {
                selectedHost = updated
            }
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func updateNodePriority(_ node: ClusterNodeView, tier: String) async {
        busy = true
        defer { busy = false }
        do {
            try await hub.updateNodePriority(nodeId: node.id, priorityTier: tier)
            await refresh()
            if let updated = status?.nodes.first(where: { $0.id == node.id }) {
                selectedNode = updated
            }
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }
}
