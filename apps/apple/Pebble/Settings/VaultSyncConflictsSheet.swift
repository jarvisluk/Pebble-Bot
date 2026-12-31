import SwiftUI

struct VaultSyncConflictsBannerView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let onReview: () -> Void

    var body: some View {
        let conflictCount = max(hub.vaultSyncConflicts.count, hub.vaultStatus?.pendingConflictCount ?? 0)
        if conflictCount > 0 {
            HStack(alignment: .center, spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("vaultSyncConflictsBannerTitle", ["n": conflictCount]))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.busyInk)
                    Text(hub.t("vaultSyncConflictsBannerDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                }
                Spacer(minLength: 8)
                Button(hub.t("vaultSyncConflictsReviewBtn"), action: onReview)
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
            }
            .padding(10)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 10))
        }
    }
}

struct VaultMovedHintsSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let biometricAuthError: String

    var body: some View {
        Section {
            Button {
                router.selectSettingsTab(.local)
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("vaultBiometricMovedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
            Button {
                let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                router.openDeviceHost(selfId.isEmpty ? "self" : selfId, subTab: .maintenance)
            } label: {
                HStack(spacing: 8) {
                    Text(hub.t("vaultBridgeMovedHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
        } footer: {
            if !biometricAuthError.isEmpty {
                Text(biometricAuthError).foregroundStyle(p.danger)
            }
        }
    }
}

struct VaultSyncConflictsSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let initialConflicts: [VaultSyncConflict]
    let onClose: () -> Void
    let onResolved: (String) -> Void

    @State private var conflicts: [VaultSyncConflict]
    @State private var selectedId: String
    @State private var revealSecrets = false
    @State private var loading = false
    @State private var resolving = false
    @State private var errorMessage = ""
    @State private var fieldChoices: [String: String] = [:]
    @State private var copyTitle = ""

    init(
        initialConflicts: [VaultSyncConflict],
        onClose: @escaping () -> Void,
        onResolved: @escaping (String) -> Void
    ) {
        self.initialConflicts = initialConflicts
        self.onClose = onClose
        self.onResolved = onResolved
        _conflicts = State(initialValue: initialConflicts)
        _selectedId = State(initialValue: initialConflicts.first?.conflictId ?? "")
    }

    private var activeConflict: VaultSyncConflict? {
        conflicts.first(where: { $0.conflictId == selectedId }) ?? conflicts.first
    }

    private func valueForSide(_ diff: VaultFieldDiff, side: String, revision: String) -> String {
        if let v = diff.valuesByItemId?[side] { return v }
        if !revision.isEmpty, let v = diff.valuesByItemId?[revision] { return v }
        return ""
    }

    private func seedFieldChoices(for conflict: VaultSyncConflict?) {
        guard let conflict else {
            fieldChoices = [:]
            copyTitle = ""
            return
        }
        var next: [String: String] = [:]
        for diff in conflict.fieldDiffs ?? [] {
            next[diff.field] = diff.defaultSource == "remote" ? "remote" : "local"
        }
        fieldChoices = next
        copyTitle = ""
    }

    private func loadConflicts(reveal: Bool) async {
        loading = true
        errorMessage = ""
        defer { loading = false }
        do {
            let list = try await hub.listVaultConflicts(reveal: reveal)
            conflicts = list
            if !list.contains(where: { $0.conflictId == selectedId }) {
                selectedId = list.first?.conflictId ?? ""
            }
            seedFieldChoices(for: activeConflict)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func resolve(_ strategy: String) async {
        guard let conflict = activeConflict, !resolving else { return }
        resolving = true
        errorMessage = ""
        defer { resolving = false }
        do {
            let trimmedCopy = copyTitle.trimmingCharacters(in: .whitespacesAndNewlines)
            let req = VaultResolveConflictRequest(
                strategy: strategy,
                keepRevision: nil,
                fieldSelections: strategy == "merge_fields" ? fieldChoices : nil,
                copyTitle: strategy == "save_as_copy" && !trimmedCopy.isEmpty ? trimmedCopy : nil
            )
            _ = try await hub.resolveVaultConflict(id: conflict.conflictId, req)
            let remaining = (try? await hub.listVaultConflicts(reveal: revealSecrets)) ?? []
            conflicts = remaining
            if remaining.isEmpty {
                onResolved(hub.t("vaultConflictResolvedToast"))
            } else {
                selectedId = remaining.first?.conflictId ?? ""
                seedFieldChoices(for: activeConflict)
            }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("vaultSyncConflictsTitle"),
            closeTitle: hub.t("close"),
            onClose: { if !resolving { onClose() } }
        ) {
            Form {
                if !errorMessage.isEmpty {
                    Section {
                        Text(errorMessage)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                    }
                }

                if loading && conflicts.isEmpty {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("loading"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    }
                } else if let conflict = activeConflict {
                    let localHost = (conflict.localVersion.originHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let remoteHost = (conflict.remoteVersion.originHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let localLabel = localHost.isEmpty ? hub.t("vaultConflictLocalVersion") : localHost
                    let remoteLabel = remoteHost.isEmpty ? hub.t("vaultConflictRemoteVersion") : remoteHost
                    let localDeleted = conflict.localVersion.isDeleted == true
                    let remoteDeleted = conflict.remoteVersion.isDeleted == true
                    let diffs = conflict.fieldDiffs ?? []
                    let canMerge = !localDeleted && !remoteDeleted && !diffs.isEmpty
                    let canCopy = !localDeleted && !remoteDeleted

                    if conflicts.count > 1 {
                        Section {
                            Picker(hub.t("vaultSyncConflictsTitle"), selection: $selectedId) {
                                ForEach(conflicts) { item in
                                    Text(item.title.isEmpty ? item.itemId : item.title).tag(item.conflictId)
                                }
                            }
                            .onChange(of: selectedId) { _, _ in
                                seedFieldChoices(for: activeConflict)
                            }
                        }
                    }

                    Section {
                        HStack {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(conflict.title.isEmpty ? conflict.itemId : conflict.title)
                                    .font(AppFont.font(.cardTitle, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Text(conflict.kind)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                            Spacer()
                            Button(revealSecrets ? hub.t("vaultConflictHideSecrets") : hub.t("vaultConflictRevealSecrets")) {
                                revealSecrets.toggle()
                                Task { await loadConflicts(reveal: revealSecrets) }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(loading || resolving)
                        }

                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Text(hub.t("vaultConflictLocalVersion"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Text(localLabel)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                if localDeleted {
                                    Text(hub.t("vaultConflictDeletedTag"))
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .foregroundStyle(p.busyInk)
                                }
                            }
                            Text(hub.t("vaultConflictUpdatedAt", ["time": conflict.localVersion.updatedAt]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }

                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Text(hub.t("vaultConflictRemoteVersion"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Text(remoteLabel)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                if remoteDeleted {
                                    Text(hub.t("vaultConflictDeletedTag"))
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .foregroundStyle(p.busyInk)
                                }
                            }
                            Text(hub.t("vaultConflictUpdatedAt", ["time": conflict.remoteVersion.updatedAt]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    }

                    Section(header: Text(hub.t("vaultConflictDiffFields")).font(AppFont.sectionHeader)) {
                        if diffs.isEmpty {
                            Text(hub.t("vaultConflictNoDiffs"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        } else {
                            ForEach(diffs) { diff in
                                let lVal = valueForSide(diff, side: "local", revision: conflict.localVersion.revision)
                                let rVal = valueForSide(diff, side: "remote", revision: conflict.remoteVersion.revision)
                                let picked = fieldChoices[diff.field] ?? "local"
                                VStack(alignment: .leading, spacing: 8) {
                                    Text(VaultDedupHelpers.formatFieldLabel(diff.field, translate: { hub.t($0, $1) }))
                                        .font(AppFont.font(.secondary, weight: .semibold))
                                        .foregroundStyle(diff.conflict ? p.busyInk : p.text)

                                    HStack(alignment: .top, spacing: 8) {
                                        Button {
                                            if canMerge { fieldChoices[diff.field] = "local" }
                                        } label: {
                                            VStack(alignment: .leading, spacing: 4) {
                                                Text(hub.t("vaultConflictLocalVersion"))
                                                    .font(AppFont.font(.caption, weight: .semibold))
                                                    .foregroundStyle(p.text2)
                                                Text(lVal.isEmpty ? "—" : lVal)
                                                    .font(AppFont.font(.caption, design: .monospaced))
                                                    .foregroundStyle(p.text)
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                                    .multilineTextAlignment(.leading)
                                            }
                                            .padding(8)
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                            .background(picked == "local" ? p.sel : p.s1, in: RoundedRectangle(cornerRadius: 8))
                                            .overlay(
                                                RoundedRectangle(cornerRadius: 8)
                                                    .stroke(picked == "local" ? p.accent : p.s2, lineWidth: 1)
                                            )
                                        }
                                        .buttonStyle(.borderless)
                                        .disabled(!canMerge || resolving)

                                        Button {
                                            if canMerge { fieldChoices[diff.field] = "remote" }
                                        } label: {
                                            VStack(alignment: .leading, spacing: 4) {
                                                Text(hub.t("vaultConflictRemoteVersion"))
                                                    .font(AppFont.font(.caption, weight: .semibold))
                                                    .foregroundStyle(p.text2)
                                                Text(rVal.isEmpty ? "—" : rVal)
                                                    .font(AppFont.font(.caption, design: .monospaced))
                                                    .foregroundStyle(p.text)
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                                    .multilineTextAlignment(.leading)
                                            }
                                            .padding(8)
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                            .background(picked == "remote" ? p.sel : p.s1, in: RoundedRectangle(cornerRadius: 8))
                                            .overlay(
                                                RoundedRectangle(cornerRadius: 8)
                                                    .stroke(picked == "remote" ? p.accent : p.s2, lineWidth: 1)
                                            )
                                        }
                                        .buttonStyle(.borderless)
                                        .disabled(!canMerge || resolving)
                                    }
                                }
                                .padding(.vertical, 4)
                            }
                        }
                    }

                    if canCopy {
                        Section {
                            TextField(hub.t("vaultConflictCopyTitleLabel"), text: $copyTitle)
                                .font(AppFont.font(.body))
                                .disabled(resolving)
                        }
                    }

                    Section {
                        FlowLayout(spacing: 8) {
                            Button(hub.t("vaultConflictKeepLocal")) {
                                Task { await resolve("keep_local") }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(resolving)

                            Button(hub.t("vaultConflictKeepRemote")) {
                                Task { await resolve("keep_remote") }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(resolving)

                            if canMerge {
                                Button(hub.t("vaultConflictMergeFields")) {
                                    Task { await resolve("merge_fields") }
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground(disabled: resolving)
                                .controlSize(platformControlSize)
                                .disabled(resolving)
                            }

                            if canCopy {
                                Button(hub.t("vaultConflictSaveAsCopy")) {
                                    Task { await resolve("save_as_copy") }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(resolving)
                            }
                        }
                    }
                } else {
                    Section {
                        Text(hub.t("vaultSyncConflictsEmpty"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    }
                }
            }
            .hubForm()
        }
        .task {
            await loadConflicts(reveal: false)
        }
    }
}
