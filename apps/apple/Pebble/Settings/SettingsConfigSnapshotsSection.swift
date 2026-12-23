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
    let items: [ConfigSnapshotEntry]?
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

    @State private var enabled: Bool?
    @State private var items: [ConfigSnapshotEntry] = []
    @State private var loading = false
    @State private var loadFailed = false
    @State private var creating = false
    @State private var rollingRev: String?

    @State private var diffTarget: ConfigSnapshotEntry?
    @State private var diffLoading = false
    @State private var diffError = ""
    @State private var diffData: ConfigSnapshotDiffResponse?
    @State private var confirmTarget: ConfigSnapshotEntry?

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
                .disabled(creating || loading || enabled == false)
                Button(hub.t("cfgSnapRefreshBtn")) {
                    Task { await reload() }
                }
                .font(AppFont.font(.caption, weight: .semibold))
                .disabled(loading)
            }
        } footer: {
            Text(hub.t("cfgSnapDesc"))
        }
        .task {
            await reload()
        }
        .sheet(item: $diffTarget) { target in
            diffSheet(target)
                .hubSheetFrame(width: 680, height: 520)
        }
        .alert(
            hub.t("cfgSnapRollbackConfirmTitle"),
            isPresented: Binding(
                get: { confirmTarget != nil },
                set: { if !$0 { confirmTarget = nil } }
            ),
            presenting: confirmTarget
        ) { target in
            Button(hub.t("cancel"), role: .cancel) {
                confirmTarget = nil
            }
            Button(hub.t("cfgSnapRollbackConfirmBtn"), role: .destructive) {
                let rev = target
                confirmTarget = nil
                Task { await rollback(to: rev) }
            }
        } message: { target in
            Text(hub.t("cfgSnapRollbackConfirmMsg", ["rev": target.shortRev]))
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
                confirmTarget = item
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(rollingRev != nil)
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
                            Button(rollingRev == target.rev ? hub.t("cfgSnapRollingBack") : hub.t("cfgSnapRollbackBtn"), role: .destructive) {
                                confirmTarget = target
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.danger)
                            .foregroundStyle(p.onAccent)
                            .controlSize(platformControlSize)
                            .disabled(rollingRev != nil)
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

    private func reload() async {
        guard hub.isConnected else { return }
        loading = true
        loadFailed = false
        defer { loading = false }
        do {
            let resp: ConfigSnapshotStatusResponse = try await hub.callAPI("/api/config/snapshots?limit=20")
            enabled = resp.enabled
            items = resp.items ?? []
        } catch {
            loadFailed = true
        }
    }

    private func createSnapshot() async {
        guard hub.isConnected else { return }
        creating = true
        defer { creating = false }
        do {
            let resp: ConfigSnapshotCreateResponse = try await hub.callAPI(
                "/api/config/snapshots",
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
                let resp: ConfigSnapshotDiffResponse = try await hub.callAPI("/api/config/snapshots/\(encoded)/diff")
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
                "/api/config/snapshots/\(encoded)/rollback",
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
