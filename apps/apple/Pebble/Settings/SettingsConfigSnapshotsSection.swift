import SwiftUI

struct ConfigSnapshotEntry: Codable, Identifiable, Equatable {
    let rev: String
    let shortRev: String
    let timestamp: String
    let subject: String
    let trigger: String?
    let actor: String?
    let contentHash: String?
    let files: [String]?
    var id: String { rev }
}

struct ConfigSnapshotStatusResponse: Codable {
    let enabled: Bool
    let repoDir: String?
    let rollbackScope: String?
    let rollbackPropagatesToMesh: Bool?
    let onlinePeerCount: Int?
    let onlinePeerNames: [String]?
    let items: [ConfigSnapshotEntry]?
}

struct ConfigSnapshotImpact: Codable, Equatable {
    let scope: String?
    let propagatesToMesh: Bool?
    let onlinePeerCount: Int?
    let onlinePeerNames: [String]?
    let globalFieldsChanged: [String]?
    let localFieldsPreserved: [String]?
}

struct ConfigSnapshotBotDiff: Codable, Equatable {
    let id: String
    let changes: [String]?
}

struct ConfigSnapshotDiffResponse: Codable, Equatable {
    let rev: String
    let shortRev: String
    let timestamp: String?
    let subject: String?
    let hasChanges: Bool
    let settingsChanged: Bool
    let meshScheduleChanged: Bool
    let projectsChanged: Bool
    let botsAdded: [String]?
    let botsRemoved: [String]?
    let botsChanged: [ConfigSnapshotBotDiff]?
    let unifiedDiff: String?
    var impact: ConfigSnapshotImpact? = nil
    var propagatesToMesh: Bool? = nil
    var onlinePeerCount: Int? = nil
    var globalImpactSummary: [String]? = nil
}

struct ConfigSnapshotCreateResponse: Codable {
    let ok: Bool
    let created: Bool
    let snapshot: ConfigSnapshotEntry?
}

struct ConfigRollbackResultResponse: Codable {
    let applied: Bool
    let dryRun: Bool
    let rev: String
    let shortRev: String
    let changed: Bool
}

struct SettingsConfigSnapshotsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var peerId: String? = nil
    var disabled: Bool = false

    @State private var enabled: Bool?
    @State private var items: [ConfigSnapshotEntry] = []
    @State private var loading = false
    @State private var loadFailed = false
    @State private var creating = false
    @State private var rollingRev: String?
    @State private var preparingRollbackRev: String?

    @State private var diffTarget: ConfigSnapshotEntry?
    @State private var diffLoading = false
    @State private var diffError = ""
    @State private var diffData: ConfigSnapshotDiffResponse?
    @State private var confirmTarget: ConfigSnapshotEntry?
    @State private var confirmDiffData: ConfigSnapshotDiffResponse?

    private static let isoFractionalFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let isoBasicFormatter = ISO8601DateFormatter()

    private static let timeFormatter: DateFormatter = {
        let df = DateFormatter()
        df.dateStyle = .short
        df.timeStyle = .short
        return df
    }()

    var body: some View {
        Section {
            if loadFailed {
                Text(hub.t("cfgSnapLoadFailed"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
            } else if enabled == false {
                Text(hub.t("cfgSnapDisabled"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } else if items.isEmpty {
                Text(loading ? hub.t("loading") : hub.t("cfgSnapEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } else {
                ForEach(items) { item in
                    snapshotRow(item)
                }
            }
        } header: {
            HStack(spacing: 12) {
                Text(hub.t("cfgSnapTitle"))
                Spacer()
                Button(creating ? hub.t("cfgSnapCreating") : hub.t("cfgSnapCreateBtn")) {
                    Task { await createSnapshot() }
                }
                .font(AppFont.font(.caption, weight: .semibold))
                .disabled(disabled || creating || loading || enabled == false)
                Button(hub.t("cfgSnapRefreshBtn")) {
                    Task { await reload() }
                }
                .font(AppFont.font(.caption, weight: .semibold))
                .disabled(disabled || loading)
            }
        } footer: {
            Text(hub.t("cfgSnapDesc"))
        }
        .task(id: "\(hub.isConnected)|\(peerId ?? "self")|\(disabled)") {
            await reload()
        }
        .sheet(item: $diffTarget) { target in
            diffSheet(target)
                .hubSheetFrame(width: 680, height: 520)
        }
        .alert(
            hub.t("cfgSnapGlobalWarnTitle"),
            isPresented: Binding(
                get: { confirmTarget != nil },
                set: { if !$0 { confirmTarget = nil; confirmDiffData = nil } }
            ),
            presenting: confirmTarget
        ) { target in
            Button(hub.t("cancel"), role: .cancel) {
                confirmTarget = nil
                confirmDiffData = nil
            }
            Button(hub.t("cfgSnapRollbackConfirmBtn"), role: .destructive) {
                let rev = target
                confirmTarget = nil
                confirmDiffData = nil
                Task { await rollback(to: rev) }
            }
        } message: { target in
            Text(rollbackConfirmMessage(for: target, diff: confirmDiffData))
        }
    }

    @ViewBuilder
    private func snapshotRow(_ item: ConfigSnapshotEntry) -> some View {
        let meta = [
            formattedTime(item.timestamp),
            item.actor ?? "",
            (item.files?.isEmpty == false) ? hub.t("cfgSnapFilesCount", ["count": "\(item.files?.count ?? 0)"]) : "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")

        let isRolling = rollingRev == item.rev

        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 10) {
                snapshotMeta(item, meta: meta)
                Spacer(minLength: 8)
                snapshotActions(item, isRolling: isRolling)
            }
            VStack(alignment: .leading, spacing: 8) {
                snapshotMeta(item, meta: meta)
                snapshotActions(item, isRolling: isRolling)
            }
        }
        .padding(.vertical, 2)
    }

    private func snapshotMeta(_ item: ConfigSnapshotEntry, meta: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(item.shortRev)
                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                    .foregroundStyle(p.text2)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(p.s2, in: Capsule())
                if let trig = item.trigger, !trig.isEmpty {
                    Text(triggerLabel(trig))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(p.s1, in: Capsule())
                }
                Text(item.subject)
                    .font(AppFont.font(.body, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
            }
            if !meta.isEmpty {
                Text(meta)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(2)
            }
        }
    }

    private func snapshotActions(_ item: ConfigSnapshotEntry, isRolling: Bool) -> some View {
        HStack(spacing: 10) {
            Button(hub.t("cfgSnapDiffBtn")) {
                openDiff(item)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(isRolling)

            Button(isRolling ? hub.t("cfgSnapRollingBack") : hub.t("cfgSnapRollbackBtn"), role: .destructive) {
                requestRollback(item, preloadedDiff: nil)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(disabled || rollingRev != nil || preparingRollbackRev != nil)
        }
    }

    private func diffSheet(_ target: ConfigSnapshotEntry) -> some View {
        HubSheetScaffold(
            title: hub.t("cfgSnapDiffTitle", ["rev": target.shortRev]),
            onClose: { diffTarget = nil }
        ) {
            Form {
                if diffLoading {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("cfgSnapDiffLoading"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    }
                } else if !diffError.isEmpty {
                    Section {
                        Text(diffError)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.danger)
                    }
                } else if let d = diffData {
                    if !d.hasChanges {
                        Section {
                            Text(hub.t("cfgSnapDiffNoChanges"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    } else {
                        Section {
                            FlowLayout(spacing: 6) {
                                if d.settingsChanged {
                                    Tag(text: hub.t("cfgSnapDiffSettings"), bg: p.s2, fg: p.text2)
                                }
                                if d.meshScheduleChanged {
                                    Tag(text: hub.t("cfgSnapDiffMesh"), bg: p.s2, fg: p.text2)
                                }
                                if d.projectsChanged {
                                    Tag(text: hub.t("cfgSnapDiffProjects"), bg: p.s2, fg: p.text2)
                                }
                            }
                            if let added = d.botsAdded, !added.isEmpty {
                                Text(hub.t("cfgSnapDiffBotsAdded", ["ids": added.joined(separator: ", ")]))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.sageInk)
                            }
                            if let removed = d.botsRemoved, !removed.isEmpty {
                                Text(hub.t("cfgSnapDiffBotsRemoved", ["ids": removed.joined(separator: ", ")]))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.danger)
                            }
                            if let changed = d.botsChanged, !changed.isEmpty {
                                Text(hub.t("cfgSnapDiffBotsChanged", ["ids": changed.map(\.id).joined(separator: ", ")]))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.text2)
                            }
                            VStack(alignment: .leading, spacing: 4) {
                                Label(hub.t("cfgSnapGlobalWarnTitle"), systemImage: "exclamationmark.triangle.fill")
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.busyInk)
                                Text(globalWarningBody(for: d))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.text2)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .padding(.vertical, 2)

                            Button(rollingRev == target.rev ? hub.t("cfgSnapRollingBack") : hub.t("cfgSnapRollbackBtn"), role: .destructive) {
                                requestRollback(target, preloadedDiff: d)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.danger)
                            .foregroundStyle(p.onAccent)
                            .controlSize(platformControlSize)
                            .disabled(disabled || rollingRev != nil || preparingRollbackRev != nil)
                        }
                        if let patch = d.unifiedDiff, !patch.isEmpty {
                            Section {
                                ScrollView(.horizontal, showsIndicators: true) {
                                    VStack(alignment: .leading, spacing: 1) {
                                        ForEach(Array(patch.components(separatedBy: "\n").enumerated()), id: \.offset) { _, line in
                                            Text(line.isEmpty ? " " : line)
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .foregroundStyle(diffLineColor(line))
                                                .textSelection(.enabled)
                                        }
                                    }
                                    .padding(.vertical, 4)
                                }
                            }
                        }
                    }
                }
            }
            .hubForm()
        }
    }

    private func diffLineColor(_ line: String) -> Color {
        if line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") || line.hasPrefix("index ") {
            return p.mute
        }
        if line.hasPrefix("@@") {
            return p.accent
        }
        if line.hasPrefix("+") {
            return p.sageInk
        }
        if line.hasPrefix("-") {
            return p.danger
        }
        return p.text2
    }

    private func triggerLabel(_ raw: String) -> String {
        switch raw {
        case "manual", "auto", "rollback", "startup":
            return hub.t("cfgSnapTrigger_\(raw)")
        default:
            return raw
        }
    }

    private func formattedTime(_ iso: String) -> String {
        guard !iso.isEmpty else { return "" }
        let date = Self.isoFractionalFormatter.date(from: iso) ?? Self.isoBasicFormatter.date(from: iso)
        guard let date else { return iso }
        return Self.timeFormatter.string(from: date)
    }

    private func peerQuerySuffix(leadingAmp: Bool) -> String {
        guard let trimmed = peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return "" }
        let encoded = trimmed.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? trimmed
        return "\(leadingAmp ? "&" : "?")peerId=\(encoded)"
    }

    private func globalWarningBody(for diff: ConfigSnapshotDiffResponse?) -> String {
        let count = diff?.impact?.onlinePeerCount ?? diff?.onlinePeerCount ?? 0
        let propagates = (diff?.impact?.propagatesToMesh ?? diff?.propagatesToMesh) == true
        if propagates && count > 0 {
            return hub.t("cfgSnapGlobalWarnBody", ["count": count])
        }
        return hub.t("cfgSnapGlobalWarnLocalBody")
    }

    private func rollbackConfirmMessage(for target: ConfigSnapshotEntry, diff: ConfigSnapshotDiffResponse?) -> String {
        var lines: [String] = [
            hub.t("cfgSnapRollbackConfirmMsg", ["rev": target.shortRev]),
            globalWarningBody(for: diff),
        ]
        if let diff {
            var areas: [String] = []
            if diff.settingsChanged { areas.append(hub.t("cfgSnapImpactGlobalSettings")) }
            if diff.meshScheduleChanged { areas.append(hub.t("cfgSnapImpactMeshSchedule")) }
            if diff.projectsChanged { areas.append(hub.t("cfgSnapImpactProjects")) }
            let botCount = (diff.botsAdded?.count ?? 0) + (diff.botsRemoved?.count ?? 0) + (diff.botsChanged?.count ?? 0)
            if botCount > 0 { areas.append(hub.t("cfgSnapImpactBots", ["count": botCount])) }
            if let extra = diff.impact?.globalFieldsChanged ?? diff.globalImpactSummary {
                for item in extra where !item.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !areas.contains(item) {
                    areas.append(item)
                }
            }
            if !areas.isEmpty {
                lines.append(areas.joined(separator: " · "))
            }
        }
        return lines.joined(separator: "\n\n")
    }

    private func requestRollback(_ item: ConfigSnapshotEntry, preloadedDiff: ConfigSnapshotDiffResponse?) {
        if let preloadedDiff {
            confirmDiffData = preloadedDiff
            confirmTarget = item
            return
        }
        preparingRollbackRev = item.rev
        Task {
            defer { preparingRollbackRev = nil }
            let encoded = item.rev.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? item.rev
            let fetched: ConfigSnapshotDiffResponse? = try? await hub.callAPI("/api/config/snapshots/\(encoded)/diff\(peerQuerySuffix(leadingAmp: false))")
            confirmDiffData = fetched
            confirmTarget = item
        }
    }

    private func reload() async {
        guard hub.isConnected, !disabled else { return }
        loading = true
        loadFailed = false
        defer { loading = false }
        do {
            let resp: ConfigSnapshotStatusResponse = try await hub.callAPI("/api/config/snapshots?limit=20\(peerQuerySuffix(leadingAmp: true))")
            enabled = resp.enabled
            items = resp.items ?? []
        } catch {
            loadFailed = true
        }
    }

    private func createSnapshot() async {
        guard hub.isConnected, !disabled else { return }
        creating = true
        defer { creating = false }
        do {
            let resp: ConfigSnapshotCreateResponse = try await hub.callAPI(
                "/api/config/snapshots\(peerQuerySuffix(leadingAmp: false))",
                method: "POST",
                body: ["note": ""]
            )
            if resp.created {
                hub.showToast(hub.t("cfgSnapCreated", ["rev": resp.snapshot?.shortRev ?? ""]))
            } else {
                hub.showToast(hub.t("cfgSnapNoChanges"))
            }
            await reload()
        } catch {
            hub.showToast(hub.t("cfgSnapCreateFailed"))
        }
    }

    private func openDiff(_ item: ConfigSnapshotEntry) {
        diffTarget = item
        diffLoading = true
        diffError = ""
        diffData = nil
        Task {
            do {
                let encoded = item.rev.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? item.rev
                let resp: ConfigSnapshotDiffResponse = try await hub.callAPI("/api/config/snapshots/\(encoded)/diff\(peerQuerySuffix(leadingAmp: false))")
                diffData = resp
            } catch {
                diffError = hub.t("cfgSnapDiffFailed")
            }
            diffLoading = false
        }
    }

    private func rollback(to item: ConfigSnapshotEntry) async {
        rollingRev = item.rev
        defer { rollingRev = nil }
        do {
            let encoded = item.rev.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? item.rev
            let resp: ConfigRollbackResultResponse = try await hub.callAPI(
                "/api/config/snapshots/\(encoded)/rollback\(peerQuerySuffix(leadingAmp: false))",
                method: "POST",
                body: ["dryRun": false]
            )
            if resp.changed {
                hub.showToast(hub.t("cfgSnapRollbackSuccess", ["rev": resp.shortRev.isEmpty ? item.shortRev : resp.shortRev]))
            } else {
                hub.showToast(hub.t("cfgSnapRollbackUnchanged", ["rev": resp.shortRev.isEmpty ? item.shortRev : resp.shortRev]))
            }
            diffTarget = nil
            await reload()
            _ = try? await hub.loadSettings(fresh: true)
            try? await hub.refreshBots()
        } catch {
            hub.showToast(hub.t("cfgSnapRollbackFailed"))
        }
    }
}
