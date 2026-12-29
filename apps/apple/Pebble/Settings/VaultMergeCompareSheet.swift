import SwiftUI

struct VaultMergeCompareSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var items: [VaultItemSummary]
    var recommendedWinnerId: String? = nil
    var matchKeyDigest: String? = nil
    var canIgnore: Bool = false
    var protectedItemIds: [String: String]
    var boundRefCounts: [String: Int]
    var onClose: () -> Void
    var onMerged: (VaultDedupMergeResponse) async -> Void
    var onIgnored: (() async -> Void)? = nil

    @State private var winnerId: String = ""
    @State private var fieldSelections: [String: String] = [:]
    @State private var seededDefaults: Bool = false
    @State private var revealSecrets: Bool = false
    @State private var confirmSameSlot: Bool = false
    @State private var preview: VaultDedupPreviewResponse? = nil
    @State private var loading: Bool = false
    @State private var merging: Bool = false
    @State private var ignoring: Bool = false
    @State private var errMsg: String = ""

    private var itemIds: [String] { items.map(\.id) }
    private var lockedWinner: String? {
        VaultDedupHelpers.lockedProtectedWinnerId(items: items, protectedItemIds: protectedItemIds)
    }
    private var plan: VaultMergePlanPreview? { preview?.groups?.first }
    private var fieldDiffs: [VaultFieldDiff] { plan?.fieldDiffs ?? [] }
    private var hasSensitiveDiff: Bool { fieldDiffs.contains(where: \.sensitive) }
    private var conflictDiffs: [VaultFieldDiff] { fieldDiffs.filter(\.conflict) }
    private var needsSameSlotConfirm: Bool {
        preview?.warnings?.contains(where: { $0.code == "system_managed_same_slot" }) == true
    }
    private var unresolvedConflictCount: Int {
        conflictDiffs.reduce(0) { acc, fd in
            acc + ((fieldSelections[fd.field] ?? "").isEmpty ? 1 : 0)
        }
    }
    private var effectiveWinnerId: String {
        if let lockedWinner, !lockedWinner.isEmpty { return lockedWinner }
        if let planWinner = plan?.winnerId, !planWinner.isEmpty { return planWinner }
        return winnerId
    }
    private var canSubmit: Bool {
        !loading && !merging && !ignoring && plan != nil && unresolvedConflictCount == 0 && (!needsSameSlotConfirm || confirmSameSlot)
    }
    private var previewTaskKey: String {
        let selKey = fieldSelections.keys.sorted().map { "\($0)=\(fieldSelections[$0] ?? "")" }.joined(separator: "&")
        return "\(itemIds.joined(separator: ","))|\(lockedWinner ?? winnerId)|\(selKey)|\(revealSecrets)|\(confirmSameSlot)"
    }

    private func translate(_ key: String, _ vars: [String: Any]) -> String {
        hub.t(key, vars)
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultMergeTitle"),
            closeTitle: hub.t("cancel"),
            onClose: {
                guard !merging && !ignoring else { return }
                onClose()
            },
            actionTitle: merging ? hub.t("vaultMergeApplying") : hub.t("vaultMergeApplyBtn"),
            actionDisabled: !canSubmit,
            loading: merging,
            onAction: {
                Task { await applyMerge() }
            }
        ) {
            Form {
                if !errMsg.isEmpty {
                    Section {
                        StatusText(text: errMsg)
                    }
                }

                keepEntrySection
                fieldDiffsSection
                refMigrationSection

                if needsSameSlotConfirm {
                    sameSlotWarningSection
                }

                if unresolvedConflictCount > 0 {
                    Section {
                        Text(hub.t("vaultMergeUnresolvedHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.busyInk)
                    }
                }

                if canIgnore {
                    Section {
                        Button {
                            Task { await applyIgnore() }
                        } label: {
                            HubLoadingLabel(loading: ignoring) {
                                Label(hub.t("vaultDedupIgnoreBtn"), systemImage: "eye.slash")
                            }
                        }
                        .disabled(merging || ignoring)
                    }
                }
            }
            .hubForm()
        }
        .onAppear {
            if winnerId.isEmpty {
                winnerId = VaultDedupHelpers.pickDefaultWinnerId(
                    items: items,
                    recommendedWinnerId: recommendedWinnerId,
                    protectedItemIds: protectedItemIds,
                    boundRefCounts: boundRefCounts
                )
            }
        }
        .task(id: previewTaskKey) {
            await loadPreview()
        }
    }

    private var keepEntrySection: some View {
        Section {
            ForEach(items) { item in
                let isSelected = effectiveWinnerId == item.id
                let isProtected = !(protectedItemIds[item.id] ?? "").isEmpty
                let rowDisabled = (lockedWinner != nil && lockedWinner != item.id) || merging
                let refs = boundRefCounts[item.id] ?? 0
                let subParts = [
                    item.subtitle ?? "",
                    item.targetNodeId ?? "",
                    refs > 0 ? hub.t("vaultBoundRefsCount", ["n": refs]) : "",
                ].filter { !$0.isEmpty }

                Button {
                    guard !rowDisabled else { return }
                    winnerId = item.id
                } label: {
                    HStack(alignment: .center, spacing: 10) {
                        Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(isSelected ? p.accent : p.mute)
                            .accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 6) {
                                Text(item.title)
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                if isProtected {
                                    Tag(text: hub.t("vaultSystemManagedBadge"), bg: p.s1, fg: p.busyInk)
                                }
                            }
                            if !subParts.isEmpty {
                                Text(subParts.joined(separator: " · "))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(2)
                            }
                        }
                        Spacer(minLength: 4)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .disabled(rowDisabled)
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }

            if hasSensitiveDiff {
                Button {
                    Task { await toggleRevealSecrets() }
                } label: {
                    Label(
                        revealSecrets ? hub.t("vaultMergeHideSecrets") : hub.t("vaultMergeRevealSecrets"),
                        systemImage: revealSecrets ? "eye.slash" : "eye"
                    )
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(loading || merging)
            }
        } header: {
            Text(hub.t("vaultMergeKeepLabel")).font(AppFont.sectionHeader)
        } footer: {
            if lockedWinner != nil {
                Text(hub.t("vaultMergeKeepLockedHint"))
            }
        }
    }

    @ViewBuilder
    private var fieldDiffsSection: some View {
        if loading && plan == nil {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            }
        } else if fieldDiffs.isEmpty {
            Section {
                Text(hub.t("vaultMergeNoDiffHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        } else {
            Section {
                Text(hub.t("vaultMergeDiffOnlyHint"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)

                if !conflictDiffs.isEmpty {
                    FlowLayout(spacing: 8) {
                        ForEach(items) { item in
                            Button(hub.t("vaultMergeKeepAllFrom", ["title": item.title])) {
                                selectAllConflicts(from: item.id)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(merging)
                        }
                    }
                }

                ForEach(fieldDiffs) { fd in
                    fieldDiffRow(fd)
                }
            }
        }
    }

    private func fieldDiffRow(_ fd: VaultFieldDiff) -> some View {
        let selectedSource = fieldSelections[fd.field] ?? ""
        let isUnresolved = fd.conflict && selectedSource.isEmpty
        let fieldLabel = VaultDedupHelpers.formatFieldLabel(fd.field, translate: translate)
        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(fieldLabel)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                Spacer(minLength: 4)
                StatusIndicator(
                    text: fd.conflict ? hub.t("vaultMergeFieldConflict") : hub.t("vaultMergeFieldEnrich"),
                    color: fd.conflict ? (isUnresolved ? p.busyInk : p.sageInk) : p.sageInk,
                    showDot: true
                )
            }

            if compact {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(items) { item in
                        fieldValueOption(fd: fd, item: item, selectedSource: selectedSource)
                    }
                }
            } else {
                let columns = Array(repeating: GridItem(.flexible(minimum: 120), spacing: 8), count: min(max(items.count, 1), 3))
                LazyVGrid(columns: columns, alignment: .leading, spacing: 8) {
                    ForEach(items) { item in
                        fieldValueOption(fd: fd, item: item, selectedSource: selectedSource)
                    }
                }
            }

            if !fd.conflict, let mergedPreview = fd.mergedPreview, !mergedPreview.isEmpty {
                Text(hub.t("vaultMergeAutoResult", ["value": mergedPreview]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.sageInk)
            }
        }
        .padding(.vertical, 4)
    }

    @ViewBuilder
    private func fieldValueOption(fd: VaultFieldDiff, item: VaultItemSummary, selectedSource: String) -> some View {
        let rawVal = fd.valuesByItemId?[item.id] ?? ""
        let trimmed = rawVal.trimmingCharacters(in: .whitespacesAndNewlines)
        let displayVal = trimmed.isEmpty ? hub.t("vaultMergeEmptyVal") : rawVal
        let isEmpty = trimmed.isEmpty

        if fd.conflict {
            let picked = selectedSource == item.id
            if picked {
                Button {
                    fieldSelections[fd.field] = item.id
                } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 4) {
                            Image(systemName: "checkmark.circle.fill")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .accessibilityHidden(true)
                            Text(item.title)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .lineLimit(1)
                        }
                        Text(displayVal)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .lineLimit(3)
                            .multilineTextAlignment(.leading)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .hubProminentForeground(disabled: merging)
                }
                .buttonStyle(.borderedProminent)
                .buttonBorderShape(.roundedRectangle(radius: 8))
                .tint(p.accent)
                .controlSize(platformControlSize)
                .disabled(merging)
                .accessibilityAddTraits(.isSelected)
            } else {
                Button {
                    fieldSelections[fd.field] = item.id
                } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(item.title)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                        Text(displayVal)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(isEmpty ? p.mute : p.text)
                            .lineLimit(3)
                            .multilineTextAlignment(.leading)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.roundedRectangle(radius: 8))
                .controlSize(platformControlSize)
                .disabled(merging)
            }
        } else {
            VStack(alignment: .leading, spacing: 3) {
                Text(item.title)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                Text(displayVal)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(isEmpty ? p.mute : p.text)
                    .lineLimit(3)
                    .textSelection(.enabled)
            }
            .padding(8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        }
    }

    @ViewBuilder
    private var refMigrationSection: some View {
        if let plan {
            let refParts = VaultDedupHelpers.formatRefMigrationParts(plan.refMigrations, translate: translate)
            Section {
                if refParts.isEmpty {
                    Text(hub.t("vaultRefMigrateNone"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                } else {
                    ForEach(refParts, id: \.self) { part in
                        Text(part)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                    }
                }
                if plan.kind == "ssh_key" {
                    Text(hub.t("vaultRefMigrateSshSync"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.sageInk)
                }
            } header: {
                Text(hub.t("vaultRefMigrateTitle", ["n": plan.refMigrations?.totalRefs ?? 0]))
                    .font(AppFont.sectionHeader)
            }
        }
    }

    private var sameSlotWarningSection: some View {
        Section {
            ForEach(preview?.warnings ?? []) { warn in
                Text(warn.message)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.busyInk)
            }
            Toggle(hub.t("vaultMergeConfirmSameSlot"), isOn: $confirmSameSlot)
                .tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .disabled(merging)
        }
    }

    private func selectAllConflicts(from sourceItemId: String) {
        var next = fieldSelections
        for fd in conflictDiffs {
            if fd.valuesByItemId?[sourceItemId] != nil {
                next[fd.field] = sourceItemId
            }
        }
        fieldSelections = next
    }

    private func toggleRevealSecrets() async {
        if !revealSecrets && hub.vaultBiometricLockEnabled {
            let ok = await VaultBiometricGuard.authenticate(reason: hub.t("vaultBiometricRevealReason"))
            guard ok else {
                errMsg = hub.t("vaultBiometricCancelled")
                return
            }
        }
        revealSecrets.toggle()
    }

    private func loadPreview() async {
        guard itemIds.count >= 2 else { return }
        loading = true
        errMsg = ""
        defer { loading = false }
        let req = VaultDedupPreviewRequest(
            mode: "manual",
            itemIds: itemIds,
            winnerId: effectiveWinnerId.isEmpty ? nil : effectiveWinnerId,
            fieldSelections: fieldSelections.isEmpty ? nil : fieldSelections,
            revealSecrets: revealSecrets,
            confirmSystemManagedSameSlot: confirmSameSlot
        )
        do {
            let res = try await hub.previewVaultMerge(req)
            guard !Task.isCancelled else { return }
            preview = res
            if !seededDefaults, let firstPlan = res.groups?.first, let diffs = firstPlan.fieldDiffs, !diffs.isEmpty {
                seededDefaults = true
                let defaults = VaultDedupHelpers.buildInitialFieldSelections(fieldDiffs: diffs)
                if !defaults.isEmpty {
                    var merged = defaults
                    for (k, v) in fieldSelections { merged[k] = v }
                    fieldSelections = merged
                }
            }
        } catch {
            guard !Task.isCancelled else { return }
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }

    private func applyMerge() async {
        guard !merging, !ignoring, !loading, plan != nil else { return }
        if unresolvedConflictCount > 0 {
            errMsg = hub.t("vaultMergeUnresolvedHint")
            return
        }
        if needsSameSlotConfirm && !confirmSameSlot {
            return
        }
        merging = true
        errMsg = ""
        defer { merging = false }
        let req = VaultDedupMergeRequest(
            mode: "manual",
            itemIds: itemIds,
            winnerId: effectiveWinnerId,
            fieldSelections: fieldSelections.isEmpty ? nil : fieldSelections,
            confirmSystemManagedSameSlot: confirmSameSlot ? true : nil
        )
        do {
            let res = try await hub.mergeVaultItems(req)
            await onMerged(res)
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }

    private func applyIgnore() async {
        guard !merging, !ignoring else { return }
        ignoring = true
        errMsg = ""
        defer { ignoring = false }
        do {
            _ = try await hub.ignoreVaultDuplicateGroup(itemIds: itemIds, matchKeyDigest: matchKeyDigest)
            if let onIgnored {
                await onIgnored()
            }
        } catch {
            errMsg = VaultDedupHelpers.formatError(error, translate: translate)
        }
    }
}
