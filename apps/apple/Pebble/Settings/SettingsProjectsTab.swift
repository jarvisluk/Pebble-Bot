import SwiftUI

enum ProjectSheetRoute: Identifiable {
    case add
    case edit(ProjectItem)
    case attach(ProjectItem)
    case checkout(ProjectItem)
    case history(ProjectItem)
    case remove(ProjectItem)

    var id: String {
        switch self {
        case .add: return "add"
        case let .edit(item): return "edit-\(item.id)"
        case let .attach(item): return "attach-\(item.id)"
        case let .checkout(item): return "checkout-\(item.id)"
        case let .history(item): return "history-\(item.id)"
        case let .remove(item): return "remove-\(item.id)"
        }
    }
}

@MainActor
enum ProjectUI {
    static func statusColors(_ status: String, palette p: Palette) -> (bg: Color, fg: Color) {
        switch status {
        case "synced":
            return (p.sage, p.sageInk)
        case "ahead", "behind":
            return (p.lilac, p.lilacInk)
        case "diverged", "error":
            return (p.pink, p.pinkInk)
        case "busy", "deferred":
            return (p.s1, p.busy)
        default:
            return (p.s2, p.mute)
        }
    }

    static func statusLabel(_ status: String, hub: HubStore) -> String {
        let key = "projectStatus_\(status)"
        let resolved = hub.t(key)
        return resolved == key ? status : resolved
    }

    static func deltaText(ahead: Int, behind: Int, hub: HubStore) -> String {
        if ahead > 0 && behind > 0 {
            return hub.t("projectAheadBehind", ["ahead": ahead, "behind": behind])
        }
        if ahead > 0 {
            return hub.t("projectAheadOnly", ["ahead": ahead])
        }
        if behind > 0 {
            return hub.t("projectBehindOnly", ["behind": behind])
        }
        return "0"
    }

    static func nodePickerOptions(hub: HubStore) -> [(String, String)] {
        var opts: [(String, String)] = [("local", hub.t("projectLocalHostOption"))]
        for node in hub.nodes {
            let base = (node.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? node.id : node.name!
            let online = node.connected ?? false
            let label = online ? base : "\(base) (\(hub.t("offline")))"
            opts.append((node.id, label))
        }
        return opts
    }

    static func nodeDisplayName(_ nodeId: String, hub: HubStore) -> String {
        if nodeId == "local" {
            return hub.t("projectLocalHostOption")
        }
        if let node = hub.nodes.first(where: { $0.id == nodeId }) {
            let name = (node.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !name.isEmpty { return name }
        }
        return nodeId
    }

    static func syncFeedback(_ resp: ProjectSyncResponse, upstreamOnly: Bool, hub: HubStore) -> (saved: String, error: String) {
        let nodeResults = resp.nodes ?? []
        let failed = nodeResults.filter { !$0.ok }
        if !failed.isEmpty {
            let summary = hub.t("projectSyncPartialToast", ["failed": failed.count])
            if let first = failed.first {
                let code = (first.code ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let detail: String
                if !code.isEmpty, enStrings["projectErr_\(code)"] != nil || zhStrings["projectErr_\(code)"] != nil {
                    detail = hub.t("projectErr_\(code)")
                } else {
                    detail = (first.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                }
                if !detail.isEmpty {
                    return ("", "\(summary): \(detail)")
                }
            }
            return ("", summary)
        }
        for res in nodeResults {
            if res.push?.deferred == true {
                let op = (res.push?.busyOp ?? "").isEmpty ? "git" : res.push!.busyOp!
                return (hub.t("projectSyncDeferredToast", ["op": op]), "")
            }
            if res.fetch?.deferred == true {
                let op = (res.fetch?.busyOp ?? "").isEmpty ? "git" : res.fetch!.busyOp!
                return (hub.t("projectSyncDeferredToast", ["op": op]), "")
            }
        }
        if upstreamOnly {
            return (hub.t("projectUpstreamFetchedToast"), "")
        }
        return (hub.t("projectSyncedToast"), "")
    }
}

struct SettingsProjectsTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var selectedProjectId: String? = nil
    @State private var activeSheet: ProjectSheetRoute? = nil
    @State private var fetchingUpstreamId: String? = nil

    private var selectedProject: ProjectItem? {
        guard let id = selectedProjectId else { return nil }
        return hub.projectItem(for: id)
    }

    var body: some View {
        Group {
            if !hub.isConnected {
                Section {
                    Text(hub.t("notConnectedHost"))
                        .foregroundStyle(p.mute)
                }
            } else if !hub.projectsSupported {
                Section {
                    Label(hub.t("projectNotSupported"), systemImage: "info.circle")
                        .foregroundStyle(p.mute)
                }
            } else if let item = selectedProject {
                ProjectDetailSection(
                    item: item,
                    status: hub.projectStatus(for: item.id),
                    isSyncing: hub.projectsSyncingIds.contains(item.id),
                    isFetchingUpstream: fetchingUpstreamId == item.id,
                    onBack: {
                        selectedProjectId = nil
                        error = ""
                        saved = ""
                    },
                    onRefresh: {
                        Task { await refreshDetail(item.id) }
                    },
                    onSync: { direction in
                        Task { await runSync(item: item, direction: direction, fetchUpstream: item.config.hasUpstream) }
                    },
                    onFetchUpstream: {
                        Task { await runFetchUpstream(item: item) }
                    },
                    onAttach: {
                        activeSheet = .attach(item)
                    },
                    onCheckout: {
                        activeSheet = .checkout(item)
                    },
                    onHistory: {
                        activeSheet = .history(item)
                    },
                    onEdit: {
                        activeSheet = .edit(item)
                    },
                    onRemove: {
                        activeSheet = .remove(item)
                    },
                    onCopyText: { value, toastKey in
                        copyToClipboard(value)
                        error = ""
                        saved = hub.t(toastKey)
                    }
                )
            } else {
                listOverviewSection
                listContentSection
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)") {
            guard hub.isConnected else { return }
            await loadAll()
        }
        .onChange(of: selectedProjectId) { _, newId in
            guard let id = newId, hub.isConnected else { return }
            Task { await refreshDetail(id) }
        }
        .onChange(of: hub.projects) { _, list in
            if let id = selectedProjectId, !list.contains(where: { $0.id == id }) {
                selectedProjectId = nil
            }
        }
        .sheet(item: $activeSheet) { route in
            sheetView(for: route)
        }
    }

    // MARK: - List View Sections

    private var listOverviewSection: some View {
        Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(hub.t("projectSectionTitle"))
                        .font(.system(size: AppFont.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer()
                    Text(hub.t("projectCount", ["n": hub.projects.count]))
                        .font(.system(size: AppFont.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                }

                Text(hub.t("projectSectionSubtitle"))
                    .font(.system(size: AppFont.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)

                FlowLayout(spacing: 8) {
                    Button {
                        activeSheet = .add
                    } label: {
                        Label(hub.t("projectAdd"), systemImage: "plus")
                            .foregroundStyle(p.card)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(.small)

                    Button {
                        Task { await runSyncAll() }
                    } label: {
                        HubLoadingLabel(loading: hub.projectsSyncingAll) {
                            Label(hub.t("projectSyncAll"), systemImage: "arrow.triangle.2.circlepath")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(hub.projects.isEmpty || hub.projectsSyncingAll)

                    Button {
                        Task { await loadAll() }
                    } label: {
                        HubLoadingLabel(loading: hub.projectsLoading) {
                            Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(hub.projectsLoading)
                }
            }
            .padding(.vertical, 2)
        }
    }

    @ViewBuilder
    private var listContentSection: some View {
        if hub.projectsLoading && hub.projects.isEmpty {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(.small)
                    Text(hub.t("loading"))
                        .font(.system(size: AppFont.secondary))
                        .foregroundStyle(p.mute)
                }
            }
        } else if hub.projects.isEmpty {
            Section {
                VStack(alignment: .center, spacing: 10) {
                    Image(systemName: "arrow.triangle.branch")
                        .font(.system(size: AppFont.hero, weight: .medium))
                        .foregroundStyle(p.mute)
                    Text(hub.t("projectEmptyTitle"))
                        .font(.system(size: AppFont.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("projectEmptyDesc"))
                        .font(.system(size: AppFont.secondary))
                        .foregroundStyle(p.mute)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                    Button {
                        activeSheet = .add
                    } label: {
                        Label(hub.t("projectAdd"), systemImage: "plus")
                            .foregroundStyle(p.card)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(.regular)
                    .padding(.top, 4)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 16)
            }
        } else {
            Section {
                ForEach(hub.projects) { item in
                    projectListRow(item)
                }
            }
        }
    }

    private func projectListRow(_ item: ProjectItem) -> some View {
        let statusObj = hub.projectStatus(for: item.id)
        let isSyncing = hub.projectsSyncingIds.contains(item.id)
        let statusKey = isSyncing ? "busy" : item.overallStatus(mirrorOverride: statusObj)
        let colors = ProjectUI.statusColors(statusKey, palette: p)
        let relayMode = item.config.effectiveRelay.effectiveMode
        let nodeBranchNames = Set((statusObj?.nodes ?? []).flatMap { ($0.branches ?? []).map(\.name) })
        let branchCount = (statusObj?.comparisons?.count ?? 0) > 0
            ? (statusObj?.comparisons?.count ?? 0)
            : max(statusObj?.upstream?.branches?.count ?? 0, nodeBranchNames.count)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Button {
                    error = ""
                    saved = ""
                    selectedProjectId = item.id
                } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(item.config.displayName)
                                .font(.system(size: AppFont.body, weight: .semibold))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                            if item.config.displayName != item.config.id {
                                Text(item.config.id)
                                    .font(.system(size: AppFont.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                            }
                        }
                        if let desc = item.config.description?.trimmingCharacters(in: .whitespacesAndNewlines), !desc.isEmpty {
                            Text(desc)
                                .font(.system(size: AppFont.secondary))
                                .foregroundStyle(p.text2)
                                .lineLimit(2)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.plain)

                HStack(spacing: 6) {
                    Tag(
                        text: isSyncing ? hub.t("projectSyncing") : ProjectUI.statusLabel(statusKey, hub: hub),
                        bg: colors.bg,
                        fg: colors.fg
                    )
                    Button {
                        Task { await runSync(item: item, direction: "both", fetchUpstream: item.config.hasUpstream) }
                    } label: {
                        HubLoadingLabel(loading: isSyncing) {
                            if compact {
                                Image(systemName: "arrow.triangle.2.circlepath")
                            } else {
                                Text(hub.t("projectSyncNow"))
                            }
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .disabled(isSyncing || hub.projectsSyncingAll)
                    .accessibilityLabel(hub.t("projectSyncNow"))
                }
            }

            Button {
                error = ""
                saved = ""
                selectedProjectId = item.id
            } label: {
                VStack(alignment: .leading, spacing: 6) {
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
                        if branchCount > 0 {
                            Tag(
                                text: hub.t("projectBranchesCount", ["n": branchCount]),
                                bg: p.s1,
                                fg: p.text2
                            )
                        }
                        if item.config.effectiveSync.isShadowWip {
                            Tag(text: hub.t("projectBadgeWip"), bg: p.lilac, fg: p.lilacInk)
                        }
                    }

                    HStack(spacing: 6) {
                        if let ts = item.lastSyncAt, !ts.isEmpty {
                            let formatted = formatStamp(ts)
                            Text(hub.t("projectLastSynced", ["time": formatted.isEmpty ? ts : formatted]))
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                        } else {
                            Text(hub.t("projectNeverSynced"))
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                        }
                        Spacer()
                        Image(systemName: "chevron.right")
                            .font(.system(size: AppFont.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .padding(.vertical, 2)
    }

    // MARK: - Sheets

    @ViewBuilder
    private func sheetView(for route: ProjectSheetRoute) -> some View {
        switch route {
        case .add:
            ProjectAddSheet(
                onCreated: { created in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("projectCreatedToast", ["name": created.config.displayName])
                    selectedProjectId = created.id
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 560, height: 640)
        case let .edit(item):
            ProjectEditSheet(
                item: item,
                onSaved: { _ in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("projectUpdatedToast")
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 540, height: 620)
        case let .attach(item):
            ProjectAttachSheet(
                item: item,
                onAttached: { _ in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("projectAttachedToast")
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 500, height: 420)
        case let .checkout(item):
            ProjectCheckoutSheet(
                item: item,
                status: hub.projectStatus(for: item.id),
                onCheckedOut: { nodeLabel in
                    activeSheet = nil
                    error = ""
                    saved = hub.t("projectCheckedOutToast", ["node": nodeLabel])
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 520, height: 500)
        case let .history(item):
            ProjectHistoryDiffSheet(
                item: item,
                status: hub.projectStatus(for: item.id),
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 680, height: 620)
        case let .remove(item):
            ProjectRemoveSheet(
                item: item,
                onRemoved: {
                    activeSheet = nil
                    if selectedProjectId == item.id {
                        selectedProjectId = nil
                    }
                    error = ""
                    saved = hub.t("projectRemovedToast")
                },
                onClose: { activeSheet = nil }
            )
            .hubSheetFrame(width: 460, height: 300)
        }
    }

    // MARK: - Actions

    private func loadAll() async {
        error = ""
        async let n: Void? = try? hub.refreshNodes()
        do {
            _ = try await hub.refreshProjects()
        } catch let err as HubError where err.isUnsupportedCapability {
            // Capability flag is updated by HubStore.refreshProjects.
        } catch {
            self.error = hub.projectErrorMessage(error)
        }
        _ = await n
    }

    private func refreshDetail(_ id: String) async {
        async let item: ProjectItem? = try? hub.refreshProject(id: id)
        async let status: ProjectStatus? = try? hub.refreshProjectStatus(id: id)
        async let nodes: Void? = try? hub.refreshNodes()
        _ = await (item, status, nodes)
    }

    private func runSync(item: ProjectItem, direction: String, fetchUpstream: Bool) async {
        error = ""
        saved = ""
        do {
            let req = ProjectSyncRequest(direction: direction, fetchUpstream: fetchUpstream)
            let resp = try await hub.syncProject(id: item.id, req)
            let fb = ProjectUI.syncFeedback(resp, upstreamOnly: false, hub: hub)
            saved = fb.saved
            error = fb.error
        } catch {
            self.error = hub.projectErrorMessage(error)
        }
    }

    private func runFetchUpstream(item: ProjectItem) async {
        error = ""
        saved = ""
        fetchingUpstreamId = item.id
        defer { fetchingUpstreamId = nil }
        do {
            let req = ProjectSyncRequest(nodeIds: [], direction: "fetch", fetchUpstream: true)
            let resp = try await hub.syncProject(id: item.id, req)
            let fb = ProjectUI.syncFeedback(resp, upstreamOnly: true, hub: hub)
            saved = fb.saved
            error = fb.error
        } catch {
            self.error = hub.projectErrorMessage(error)
        }
    }

    private func runSyncAll() async {
        error = ""
        saved = ""
        let res = await hub.syncAllProjects()
        if res.failed > 0 {
            let summary = hub.t("projectSyncPartialToast", ["failed": res.failed])
            if let lastErr = res.lastError {
                error = "\(summary): \(hub.projectErrorMessage(lastErr))"
            } else {
                error = summary
            }
        } else {
            saved = hub.t("projectSyncAllDoneToast", ["n": res.synced])
        }
    }
}
