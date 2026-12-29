import SwiftUI

struct VaultDedupWizardSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onClose: () -> Void
    var onToast: (String) -> Void

    @State private var scanning: Bool = true
    @State private var scanResult: VaultDedupScanResponse? = nil
    @State private var safePreview: VaultDedupPreviewResponse? = nil
    @State private var mergingAllSafe: Bool = false
    @State private var busyGroupId: String? = nil
    @State private var busyUnignoreKey: String? = nil
    @State private var showIgnored: Bool = false
    @State private var activeGroup: VaultDedupGroup? = nil
    @State private var confirmItem: ConfirmItem? = nil
    @State private var errMsg: String = ""

    private var safeGroups: [VaultDedupGroup] { scanResult?.safeGroups ?? [] }
    private var conflictGroups: [VaultDedupGroup] { scanResult?.conflictGroups ?? [] }
    private var ignoredPairs: [VaultDedupIgnorePayload] { scanResult?.ignoredPairs ?? [] }
    private var itemTitleById: [String: String] {
        Dictionary(uniqueKeysWithValues: hub.vaultItems.map { ($0.id, $0.title) })
    }

    private func translate(_ key: String, _ vars: [String: Any]) -> String {
        hub.t(key, vars)
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultDedupTitle"),
            closeTitle: hub.t("close"),
            onClose: {
                guard !mergingAllSafe else { return }
                onClose()
            },
            actionTitle: hub.t("vaultDedupRescanBtn"),
            actionDisabled: scanning || mergingAllSafe,
            loading: scanning && scanResult != nil,
            onAction: {
                Task { await runScan() }
            }
        ) {
            Form {
                if !errMsg.isEmpty {
                    Section {
                        StatusText(text: errMsg)
                    }
                }

                if scanning && scanResult == nil {
                    Section {
                        HStack(spacing: 10) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("vaultDedupScanning"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    }
                } else if let scanResult {
                    Section {
                        Text(hub.t("vaultDedupSummaryLine", [
                            "scanned": scanResult.summary.totalScanned,
                            "safe": scanResult.summary.safeGroups,
                            "conflict": scanResult.summary.conflictGroups,
                            "reducible": scanResult.summary.reducibleItems,
                        ]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                    }

                    if safeGroups.isEmpty && conflictGroups.isEmpty {
                        Section {
                            VStack(alignment: .leading, spacing: 6) {
                                Label(hub.t("vaultDedupEmptyTitle"), systemImage: "checkmark.shield")
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Text(hub.t("vaultDedupEmptyDesc"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .padding(.vertical, 4)
                        }
                    }

                    if !safeGroups.isEmpty {
                        safeGroupsSection
                    }

                    if !conflictGroups.isEmpty {
                        conflictGroupsSection
                    }

                    if !ignoredPairs.isEmpty {
                        ignoredPairsSection
                    }
                }
            }
            .hubForm()
        }
        .confirmAlert($confirmItem)
        .sheet(item: $activeGroup) { group in
            VaultMergeCompareSheet(
                items: group.items,
                recommendedWinnerId: group.recommendedWinnerId,
                matchKeyDigest: group.matchKeyDigest,
                canIgnore: group.tier == "conflict",
                protectedItemIds: hub.vaultProtectedItemIds,
                boundRefCounts: hub.vaultBoundRefCounts,
                onClose: { activeGroup = nil },
                onMerged: { res in
                    activeGroup = nil
                    onToast(VaultDedupHelpers.mergeSuccessToast(res, translate: translate))
                    await runScan()
                },
                onIgnored: {
                    activeGroup = nil
                    onToast(hub.t("vaultDedupIgnoredToast"))
                    await runScan()
                }
            )
            .hubSheetFrame(width: 600, height: 660)
        }
        .task {
            await runScan()
        }
    }

    private var safeGroupsSection: some View {
        let safeRefParts = VaultDedupHelpers.formatRefMigrationParts(safePreview?.refMigrations, translate: translate)
        return Section {
            Button {
                requestMergeAllSafe()
            } label: {
                HubLoadingLabel(loading: mergingAllSafe) {
                    Text(
                        mergingAllSafe
                            ? hub.t("vaultDedupMergingAllSafe")
                            : hub.t("vaultDedupMergeAllSafeBtn", ["n": safeGroups.count])
                    )
                    .hubProminentForeground(disabled: mergingAllSafe || scanning)
                }
                .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .controlSize(platformControlSize)
            .disabled(mergingAllSafe || scanning)

            if let safePreview {
                VStack(alignment: .leading, spacing: 4) {
                    Text(hub.t("vaultDedupSafePreviewLine", [
                        "groups": safePreview.totalMergedGroups,
                        "removed": safePreview.totalRemovedItems,
                        "refs": safePreview.refMigrations?.totalRefs ?? 0,
                    ]))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    ForEach(safeRefParts, id: \.self) { part in
                        Text("• \(part)")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
                .padding(.vertical, 2)
            }

            ForEach(safeGroups) { group in
                groupRow(group, isSafe: true)
            }
        } header: {
            Text(hub.t("vaultDedupSafeSectionTitle", ["n": safeGroups.count]))
                .font(AppFont.sectionHeader)
        } footer: {
            Text(hub.t("vaultDedupSafeSectionDesc"))
        }
    }

    private var conflictGroupsSection: some View {
        Section {
            ForEach(conflictGroups) { group in
                groupRow(group, isSafe: false)
            }
        } header: {
            Text(hub.t("vaultDedupConflictSectionTitle", ["n": conflictGroups.count]))
                .font(AppFont.sectionHeader)
        } footer: {
            Text(hub.t("vaultDedupConflictSectionDesc"))
        }
    }

    private var ignoredPairsSection: some View {
        Section {
            DisclosureGroup(
                hub.t("vaultDedupIgnoredSectionTitle", ["n": ignoredPairs.count]),
                isExpanded: $showIgnored
            ) {
                ForEach(ignoredPairs) { pair in
                    let nameA = itemTitleById[pair.itemIdMin] ?? pair.itemIdMin
                    let nameB = itemTitleById[pair.itemIdMax] ?? pair.itemIdMax
                    let isBusy = busyUnignoreKey == pair.id
                    HubAdaptiveBannerRow {
                        Text("\(nameA) / \(nameB)")
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .lineLimit(2)
                    } actions: {
                        Button {
                            Task { await unignorePair(pair) }
                        } label: {
                            HubLoadingLabel(loading: isBusy) {
                                Text(hub.t("vaultDedupUnignoreBtn"))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(isBusy)
                    }
                }
            }
        }
    }

    private func groupRow(_ group: VaultDedupGroup, isSafe: Bool) -> some View {
        let tierLabel: String = switch group.tier {
        case "safe_identical": hub.t("vaultDedupTierIdentical")
        case "safe_enrichable": hub.t("vaultDedupTierEnrichable")
        default: hub.t("vaultDedupTierConflict")
        }
        let diffFields = isSafe ? (group.enrichableFields ?? []) : (group.conflictFields ?? [])
        let refsCount = group.refMigrations?.totalRefs ?? 0
        let isProtected = !(group.protectedItemIds ?? []).isEmpty
        let metaParts = [
            VaultDedupHelpers.formatMatchReason(group.matchReason, translate: translate),
            diffFields.isEmpty ? "" : diffFields.map { VaultDedupHelpers.formatFieldLabel($0, translate: translate) }.joined(separator: ", "),
            refsCount > 0 ? hub.t("vaultBoundRefsCount", ["n": refsCount]) : "",
        ].filter { !$0.isEmpty }
        let rowBusy = mergingAllSafe || busyGroupId == group.groupId

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(group.items.map(\.title).joined(separator: " / "))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(2)
                Spacer(minLength: 4)
                StatusIndicator(text: tierLabel, color: isSafe ? p.sageInk : p.busyInk, showDot: true)
            }

            if isProtected {
                Tag(text: hub.t("vaultSystemManagedBadge"), bg: p.s1, fg: p.busyInk)
            }

            if !metaParts.isEmpty {
                Text(metaParts.joined(separator: " · "))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(3)
            }

            FlowLayout(spacing: 6) {
                ForEach(group.items) { it in
                    let itemRefs = group.refUsageByItemId?[it.id] ?? hub.vaultBoundRefCounts[it.id] ?? 0
                    let sub = [
                        it.username ?? it.subtitle ?? "",
                        it.targetNodeId ?? "",
                        itemRefs > 0 ? hub.t("vaultBoundRefsCount", ["n": itemRefs]) : "",
                    ].filter { !$0.isEmpty }.joined(separator: " · ")
                    VStack(alignment: .leading, spacing: 1) {
                        Text(it.title)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        if !sub.isEmpty {
                            Text(sub)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                }
            }

            FlowLayout(spacing: 8) {
                if isSafe {
                    Button(hub.t("vaultDedupInspectBtn")) {
                        activeGroup = group
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(rowBusy)
                } else {
                    Button {
                        activeGroup = group
                    } label: {
                        Text(hub.t("vaultDedupCompareMergeBtn"))
                            .hubProminentForeground(disabled: rowBusy)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(rowBusy)

                    Button {
                        Task { await ignoreGroup(group) }
                    } label: {
                        HubLoadingLabel(loading: busyGroupId == group.groupId) {
                            Text(hub.t("vaultDedupIgnoreBtn"))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(rowBusy)
                }
            }
        }
        .padding(.vertical, 4)
    }

    private func runScan() async {
        scanning = true
        errMsg = ""
        defer { scanning = false }
        do {
            let scan = try await hub.scanVaultDuplicates()
            scanResult = scan
            if let safe = scan.safeGroups, !safe.isEmpty {
                safePreview = try? await hub.previewVaultMerge(VaultDedupPreviewRequest(mode: "safe_all"))
            } else {
                safePreview = nil
            }
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }

    private func requestMergeAllSafe() {
        guard !safeGroups.isEmpty, !mergingAllSafe else { return }
        let groupsCount = safePreview?.totalMergedGroups ?? safeGroups.count
        let removedCount = safePreview?.totalRemovedItems ?? safeGroups.reduce(0) { $0 + max(0, $1.items.count - 1) }
        let refsCount = safePreview?.refMigrations?.totalRefs ?? safeGroups.reduce(0) { $0 + ($1.refMigrations?.totalRefs ?? 0) }

        confirmItem = ConfirmItem(
            title: hub.t("vaultDedupSafeConfirmTitle"),
            message: hub.t("vaultDedupSafeConfirmBody", [
                "groups": groupsCount,
                "removed": removedCount,
                "refs": refsCount,
            ]),
            destructive: false
        ) {
            await performMergeAllSafe()
        }
    }

    private func performMergeAllSafe() async {
        guard !mergingAllSafe else { return }
        mergingAllSafe = true
        errMsg = ""
        defer { mergingAllSafe = false }
        do {
            let res = try await hub.mergeVaultItems(VaultDedupMergeRequest(mode: "safe_all"))
            onToast(VaultDedupHelpers.mergeSuccessToast(res, translate: translate))
            await runScan()
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }

    private func ignoreGroup(_ group: VaultDedupGroup) async {
        guard busyGroupId == nil else { return }
        busyGroupId = group.groupId
        errMsg = ""
        defer { busyGroupId = nil }
        do {
            _ = try await hub.ignoreVaultDuplicateGroup(
                itemIds: group.items.map(\.id),
                matchKeyDigest: group.matchKeyDigest
            )
            onToast(hub.t("vaultDedupIgnoredToast"))
            await runScan()
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }

    private func unignorePair(_ pair: VaultDedupIgnorePayload) async {
        guard busyUnignoreKey == nil else { return }
        busyUnignoreKey = pair.id
        errMsg = ""
        defer { busyUnignoreKey = nil }
        do {
            _ = try await hub.unignoreVaultDuplicatePair(itemIdA: pair.itemIdMin, itemIdB: pair.itemIdMax)
            onToast(hub.t("vaultDedupUnignoredToast"))
            await runScan()
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }
}
