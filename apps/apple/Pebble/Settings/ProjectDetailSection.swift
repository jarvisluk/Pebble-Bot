import SwiftUI

struct ProjectDetailSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var item: ProjectItem
    var status: ProjectStatus?
    var isSyncing: Bool
    var isFetchingUpstream: Bool

    var onBack: () -> Void
    var onRefresh: () -> Void
    var onSync: (String) -> Void
    var onFetchUpstream: () -> Void
    var onAttach: () -> Void
    var onCheckout: () -> Void
    var onHistory: () -> Void
    var onEdit: () -> Void
    var onRemove: () -> Void
    var onCopyText: (String, String) -> Void

    @State private var syncDirection = "both"

    private var effectiveStatusKey: String {
        isSyncing ? "busy" : item.overallStatus(mirrorOverride: status)
    }

    var body: some View {
        headerSection
        actionsSection
        metadataSection
        mountsSection
        if let upstream = status?.upstream, !(upstream.branches ?? []).isEmpty || !(upstream.tags ?? []).isEmpty {
            upstreamStatusSection(upstream)
        }
        branchesSection
        if hasAnyWipOrTags {
            nodeRefsExtraSection
        }
    }

    // MARK: - Header & Navigation

    private var headerSection: some View {
        let colors = ProjectUI.statusColors(effectiveStatusKey, palette: p)
        let relayMode = item.config.effectiveRelay.effectiveMode

        return Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Button {
                        onBack()
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "chevron.left")
                            Text(hub.t("projectBackToList"))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)

                    Spacer()

                    Button {
                        onRefresh()
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .accessibilityLabel(hub.t("refresh"))
                }

                HStack(alignment: .center, spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(item.config.displayName)
                            .font(.system(size: AppFont.title, weight: .semibold))
                            .foregroundStyle(p.text)
                        Text(item.config.id)
                            .font(.system(size: AppFont.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                    }
                    Spacer()
                    Tag(
                        text: isSyncing ? hub.t("projectSyncing") : ProjectUI.statusLabel(effectiveStatusKey, hub: hub),
                        bg: colors.bg,
                        fg: colors.fg
                    )
                }

                if let desc = item.config.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                    Text(desc)
                        .font(.system(size: AppFont.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                FlowLayout(spacing: 6) {
                    Tag(
                        text: hub.t(relayMode == "external" ? "projectBadgeExternal" : "projectBadgeHubMirror"),
                        bg: relayMode == "external" ? p.lilac : p.s1,
                        fg: relayMode == "external" ? p.lilacInk : p.text2
                    )
                    if item.config.hasUpstream {
                        Tag(text: hub.t("projectUpstreamBadge"), bg: p.s1, fg: p.text2)
                    }
                    Tag(
                        text: hub.t("projectMountsCount", ["n": item.mountList.count]),
                        bg: p.s1,
                        fg: p.text2
                    )
                    if item.config.effectiveSync.isShadowWip {
                        Tag(text: hub.t("projectBadgeWip"), bg: p.lilac, fg: p.lilacInk)
                    }
                }
            }
            .padding(.vertical, 2)
        }
    }

    // MARK: - Actions

    private var actionsSection: some View {
        Section {
            HubMenuPicker(
                title: hub.t("projectSyncDirectionLabel"),
                selection: $syncDirection,
                options: [
                    ("both", hub.t("projectSyncDirection_both")),
                    ("push", hub.t("projectSyncDirection_push")),
                    ("fetch", hub.t("projectSyncDirection_fetch")),
                ]
            )

            FlowLayout(spacing: 8) {
                Button {
                    onSync(syncDirection)
                } label: {
                    HubLoadingLabel(loading: isSyncing) {
                        Label(hub.t("projectSyncNow"), systemImage: "arrow.triangle.2.circlepath")
                            .foregroundStyle(isSyncing ? p.mute : p.card)
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .controlSize(.small)
                .disabled(isSyncing)

                if item.config.hasUpstream {
                    Button {
                        onFetchUpstream()
                    } label: {
                        HubLoadingLabel(loading: isFetchingUpstream) {
                            Label(
                                isFetchingUpstream ? hub.t("projectFetchingUpstream") : hub.t("projectFetchUpstream"),
                                systemImage: "arrow.down.circle"
                            )
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(isFetchingUpstream || isSyncing)
                }

                Button {
                    onAttach()
                } label: {
                    Label(hub.t("projectAttachNode"), systemImage: "link.badge.plus")
                }
                .buttonStyle(.bordered)
                .controlSize(.small)

                Button {
                    onCheckout()
                } label: {
                    Label(hub.t("projectCheckoutNode"), systemImage: "arrow.down.doc")
                }
                .buttonStyle(.bordered)
                .controlSize(.small)

                Button {
                    onHistory()
                } label: {
                    Label(hub.t("projectInspectHistory"), systemImage: "clock.arrow.circlepath")
                }
                .buttonStyle(.bordered)
                .controlSize(.small)

                Button {
                    onEdit()
                } label: {
                    Label(hub.t("projectEditSettings"), systemImage: "slider.horizontal.3")
                }
                .buttonStyle(.bordered)
                .controlSize(.small)

                Button(role: .destructive) {
                    onRemove()
                } label: {
                    Label(hub.t("projectRemove"), systemImage: "trash")
                }
                .buttonStyle(.bordered)
                .tint(p.danger)
                .controlSize(.small)
            }
            .padding(.vertical, 2)
        }
    }

    // MARK: - Metadata

    private var metadataSection: some View {
        let rootSha = (status?.rootCommit ?? item.config.rootCommit ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let canonical = (item.config.canonicalOrigin ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultBranch = (status?.defaultBranch ?? item.config.defaultBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let relay = item.config.effectiveRelay
        let upstreamUrl = (item.config.upstream?.url ?? status?.upstream?.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let upstreamUpdated = (status?.upstream?.updatedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let syncPol = item.config.effectiveSync

        return Section {
            if !rootSha.isEmpty {
                LabeledContent(hub.t("projectRootCommitLabel")) {
                    HStack(spacing: 6) {
                        Text(String(rootSha.prefix(12)))
                            .font(.system(size: AppFont.secondary, design: .monospaced))
                            .foregroundStyle(p.text2)
                        Button {
                            onCopyText(rootSha, "projectShaCopied")
                        } label: {
                            Image(systemName: "doc.on.doc")
                                .font(.system(size: AppFont.caption))
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(hub.t("projectCopySha"))
                    }
                }
            }

            if !canonical.isEmpty {
                LabeledContent(hub.t("projectCanonicalOriginLabel")) {
                    Text(canonical)
                        .font(.system(size: AppFont.secondary, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }

            if !defaultBranch.isEmpty {
                LabeledContent(hub.t("projectDefaultBranchLabel")) {
                    Text(defaultBranch)
                        .font(.system(size: AppFont.secondary, design: .monospaced))
                        .foregroundStyle(p.text2)
                }
            }

            LabeledContent(hub.t("projectRelayModeLabel")) {
                Text(hub.t("projectRelay_\(relay.effectiveMode)"))
                    .foregroundStyle(p.text2)
            }

            if relay.effectiveMode == "external", let url = relay.url, !url.isEmpty {
                LabeledContent(hub.t("projectRelayUrlLabel")) {
                    Text(url)
                        .font(.system(size: AppFont.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }

            LabeledContent(hub.t("projectRefNamespaceLabel")) {
                Text(relay.effectiveRefNamespace)
                    .font(.system(size: AppFont.secondary, design: .monospaced))
                    .foregroundStyle(p.text2)
            }

            if !upstreamUrl.isEmpty {
                LabeledContent(hub.t("projectUpstreamUrlLabel")) {
                    Text(upstreamUrl)
                        .font(.system(size: AppFont.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                LabeledContent(hub.t("projectUpstreamStatusTitle")) {
                    if !upstreamUpdated.isEmpty {
                        let ts = formatStamp(upstreamUpdated)
                        Text(hub.t("projectUpstreamLastFetched", ["time": ts.isEmpty ? upstreamUpdated : ts]))
                            .font(.system(size: AppFont.caption))
                            .foregroundStyle(p.mute)
                    } else {
                        Text(hub.t("projectUpstreamNeverFetched"))
                            .font(.system(size: AppFont.caption))
                            .foregroundStyle(p.mute)
                    }
                }
            }

            LabeledContent(hub.t("projectAutoFFLabel")) {
                Text(hub.t("projectAutoFF_\(syncPol.effectiveAutoFastForward)"))
                    .foregroundStyle(p.text2)
            }

            if let st = status, !st.exists {
                StatusText(text: hub.t("projectMirrorMissing"), error: true)
            }
        } header: {
            Text(hub.t("projectDetailTitle"))
        } footer: {
            Text(hub.t("projectOfflineCacheHint"))
        }
    }

    // MARK: - Mounted Nodes

    private var mountsSection: some View {
        Section {
            if item.mountList.isEmpty {
                Text(hub.t("projectMountsEmpty"))
                    .font(.system(size: AppFont.secondary))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                ForEach(item.mountList) { mount in
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Circle()
                                .fill(mount.isOnline ? p.sageInk : p.mute)
                                .frame(width: 8, height: 8)
                            Text(mount.displayNodeName)
                                .font(.system(size: AppFont.body, weight: .semibold))
                                .foregroundStyle(p.text)
                            Spacer()
                            Tag(
                                text: hub.t(mount.isOnline ? "online" : "offline"),
                                bg: mount.isOnline ? p.sage : p.s2,
                                fg: mount.isOnline ? p.sageInk : p.mute
                            )
                        }

                        Text(mount.path)
                            .font(.system(size: AppFont.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(2)
                            .truncationMode(.middle)

                        FlowLayout(spacing: 6) {
                            if let branch = mount.currentBranch, !branch.isEmpty {
                                Tag(text: hub.t("projectMountBranch", ["branch": branch]), bg: p.s1, fg: p.text2)
                            }
                            if mount.dirty == true {
                                Tag(text: hub.t("projectBadgeDirty"), bg: p.pink, fg: p.pinkInk)
                            }
                            if !mount.isSyncEnabled {
                                Tag(text: hub.t("projectMountSyncPaused"), bg: p.s2, fg: p.mute)
                            }
                        }

                        if let syncAt = mount.lastSyncAt, !syncAt.isEmpty {
                            let ts = formatStamp(syncAt)
                            Text(hub.t("projectLastSynced", ["time": ts.isEmpty ? syncAt : ts]))
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                        } else {
                            Text(hub.t("projectNeverSynced"))
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                        }

                        if let err = mount.lastError?.trimmingCharacters(in: .whitespacesAndNewlines), !err.isEmpty {
                            Text(err)
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.danger)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        } header: {
            HStack {
                Text(hub.t("projectMountsTitle"))
                Spacer()
                Text(hub.t("projectMountsCount", ["n": item.mountList.count]))
                    .font(.system(size: AppFont.caption))
                    .foregroundStyle(p.mute)
            }
        }
    }

    // MARK: - Upstream Mirror Summary

    private func upstreamStatusSection(_ upstream: ProjectUpstreamMirrorState) -> some View {
        let branches = upstream.branches ?? []
        let tags = upstream.tags ?? []

        return Section {
            LabeledContent(hub.t("projectUpstreamStatusTitle")) {
                Text(hub.t("projectUpstreamBranchesCount", ["branches": branches.count, "tags": tags.count]))
                    .font(.system(size: AppFont.secondary))
                    .foregroundStyle(p.text2)
            }
            ForEach(branches) { ref in
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(ref.name)
                            .font(.system(size: AppFont.secondary, weight: .semibold, design: .monospaced))
                            .foregroundStyle(p.text)
                        if let subject = ref.subject, !subject.isEmpty {
                            Text(subject)
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: 8)
                    Button {
                        onCopyText(ref.sha, "projectShaCopied")
                    } label: {
                        Text(ref.displayShortSha)
                            .font(.system(size: AppFont.caption, design: .monospaced))
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.mini)
                    .accessibilityLabel(hub.t("projectCopySha"))
                }
            }
        } header: {
            Text(hub.t("projectUpstreamStatusTitle"))
        }
    }

    // MARK: - Branches & Nodes Matrix

    private var branchesSection: some View {
        let comparisons = status?.comparisons ?? []
        let nodeStates = status?.nodes ?? []
        let hasDiverged = status?.hasDivergedBranches ?? false

        return Section {
            if hasDiverged {
                Label(hub.t("projectDivergedWarning"), systemImage: "exclamationmark.triangle.fill")
                    .font(.system(size: AppFont.secondary, weight: .medium))
                    .foregroundStyle(p.pinkInk)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if !comparisons.isEmpty {
                ForEach(comparisons) { comp in
                    branchComparisonBlock(comp)
                }
            } else if !nodeStates.isEmpty {
                ForEach(nodeStates) { nodeState in
                    ForEach(nodeState.branches ?? []) { ref in
                        fallbackNodeBranchRow(nodeId: nodeState.nodeId, ref: ref)
                    }
                }
            } else {
                Text(hub.t("projectBranchesEmpty"))
                    .font(.system(size: AppFont.secondary))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } header: {
            Text(hub.t("projectBranchesTitle"))
        }
    }

    private func branchComparisonBlock(_ comp: ProjectBranchComparison) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(comp.branch)
                    .font(.system(size: AppFont.body, weight: .semibold, design: .monospaced))
                    .foregroundStyle(p.text)
                Spacer()
                if comp.diverged {
                    Tag(text: ProjectUI.statusLabel("diverged", hub: hub), bg: p.pink, fg: p.pinkInk)
                }
                if !comp.baselineName.isEmpty {
                    Text(hub.t("projectBaselineLabel", ["name": comp.baselineName]))
                        .font(.system(size: AppFont.caption))
                        .foregroundStyle(p.mute)
                }
            }

            ForEach(comp.nodes ?? []) { nodeRow in
                let colors = ProjectUI.statusColors(nodeRow.status, palette: p)
                let delta = ProjectUI.deltaText(ahead: nodeRow.ahead, behind: nodeRow.behind, hub: hub)

                if compact {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(ProjectUI.nodeDisplayName(nodeRow.nodeId, hub: hub))
                                .font(.system(size: AppFont.secondary, weight: .medium))
                                .foregroundStyle(p.text)
                            Spacer()
                            Tag(text: ProjectUI.statusLabel(nodeRow.status, hub: hub), bg: colors.bg, fg: colors.fg)
                        }
                        HStack(spacing: 8) {
                            Button {
                                onCopyText(nodeRow.sha, "projectShaCopied")
                            } label: {
                                Text(nodeRow.displayShortSha)
                                    .font(.system(size: AppFont.caption, design: .monospaced))
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.mini)

                            Text(delta)
                                .font(.system(size: AppFont.caption, design: .monospaced))
                                .foregroundStyle(p.text2)

                            Spacer()

                            Button {
                                onCopyText(nodeRow.fullRef, "projectRefCopied")
                            } label: {
                                Image(systemName: "doc.on.doc")
                                    .font(.system(size: AppFont.caption))
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(hub.t("projectCopyRef"))
                        }
                    }
                    .padding(8)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                } else {
                    HStack(spacing: 10) {
                        Text(ProjectUI.nodeDisplayName(nodeRow.nodeId, hub: hub))
                            .font(.system(size: AppFont.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .frame(minWidth: 100, alignment: .leading)
                            .lineLimit(1)

                        Button {
                            onCopyText(nodeRow.sha, "projectShaCopied")
                        } label: {
                            Text(nodeRow.displayShortSha)
                                .font(.system(size: AppFont.caption, design: .monospaced))
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                        .accessibilityLabel(hub.t("projectCopySha"))

                        Text(delta)
                            .font(.system(size: AppFont.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .frame(minWidth: 56, alignment: .leading)

                        Spacer()

                        Tag(text: ProjectUI.statusLabel(nodeRow.status, hub: hub), bg: colors.bg, fg: colors.fg)

                        Button {
                            onCopyText(nodeRow.fullRef, "projectRefCopied")
                        } label: {
                            Image(systemName: "doc.on.doc")
                                .font(.system(size: AppFont.caption))
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(hub.t("projectCopyRef"))
                    }
                    .padding(.vertical, 3)
                }
            }
        }
        .padding(.vertical, 2)
    }

    private func fallbackNodeBranchRow(nodeId: String, ref: ProjectBranchRef) -> some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text("\(ProjectUI.nodeDisplayName(nodeId, hub: hub)) · \(ref.name)")
                    .font(.system(size: AppFont.secondary, weight: .medium))
                    .foregroundStyle(p.text)
                if let subject = ref.subject, !subject.isEmpty {
                    Text(subject)
                        .font(.system(size: AppFont.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }
            Spacer()
            Button {
                onCopyText(ref.sha, "projectShaCopied")
            } label: {
                Text(ref.displayShortSha)
                    .font(.system(size: AppFont.caption, design: .monospaced))
            }
            .buttonStyle(.bordered)
            .controlSize(.mini)
        }
    }

    // MARK: - WIP Refs & Tags

    private var hasAnyWipOrTags: Bool {
        (status?.nodes ?? []).contains(where: { !($0.wipRefs ?? []).isEmpty || !($0.tags ?? []).isEmpty })
    }

    private var nodeRefsExtraSection: some View {
        Section {
            ForEach(status?.nodes ?? []) { nodeState in
                let wips = nodeState.wipRefs ?? []
                let tags = nodeState.tags ?? []
                if !wips.isEmpty || !tags.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Text(ProjectUI.nodeDisplayName(nodeState.nodeId, hub: hub))
                                .font(.system(size: AppFont.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                            Spacer()
                            if !tags.isEmpty {
                                Tag(text: hub.t("projectTagsCount", ["n": tags.count]), bg: p.s1, fg: p.text2)
                            }
                        }
                        ForEach(wips) { wip in
                            HStack(spacing: 8) {
                                Tag(text: hub.t("projectBadgeWip"), bg: p.lilac, fg: p.lilacInk)
                                Text(wip.name)
                                    .font(.system(size: AppFont.caption, design: .monospaced))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(1)
                                Spacer()
                                Button {
                                    onCopyText(wip.fullRef, "projectRefCopied")
                                } label: {
                                    Text(wip.displayShortSha)
                                        .font(.system(size: AppFont.caption, design: .monospaced))
                                }
                                .buttonStyle(.bordered)
                                .controlSize(.mini)
                            }
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        } header: {
            Text(hub.t("projectWipRefsLabel"))
        }
    }
}
