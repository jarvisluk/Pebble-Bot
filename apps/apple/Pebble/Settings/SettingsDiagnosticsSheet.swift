import SwiftUI

struct SettingsDiagnosticsSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onClose: () -> Void

    @State private var entries: [DiagLogEntry] = []
    @State private var loading = false
    @State private var uploading = false
    @State private var sourceFilter = "all"
    @State private var levelFilter = "all"
    @State private var searchText = ""
    @State private var notice = ""
    @State private var errorMsg = ""

    private var sourceOptions: [(String, String)] {
        [
            ("all", hub.t("debugLogsSourceAll")),
            ("hub", hub.t("debugLogsSrcHub")),
            ("node", hub.t("debugLogsSrcNode")),
            ("ios", hub.t("debugLogsSrcIOS")),
            ("ipados", hub.t("debugLogsSrcIPadOS")),
            ("macos", hub.t("debugLogsSrcMacOS")),
            ("android", hub.t("debugLogsSrcAndroid")),
            ("web", hub.t("debugLogsSrcWeb")),
        ]
    }

    private var levelOptions: [(String, String)] {
        [
            ("all", hub.t("debugLogsLevelAll")),
            ("debug", "DEBUG"),
            ("info", "INFO"),
            ("warn", "WARN"),
            ("error", "ERROR"),
        ]
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t("debugLogsTitle"),
            onClose: onClose,
            searchText: $searchText,
            searchPrompt: hub.t("debugLogsSearchPh")
        ) {
            Form {
                Section {
                    HubMenuPicker(
                        title: hub.t("debugLogsSourceAll"),
                        selection: $sourceFilter,
                        options: sourceOptions
                    )
                    HubMenuPicker(
                        title: hub.t("debugLogsLevelAll"),
                        selection: $levelFilter,
                        options: levelOptions
                    )
                    FlowLayout(spacing: 8) {
                        Button(hub.t("debugLogsRefresh")) {
                            Task { await loadLogs() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(loading)

                        Button(hub.t("debugLogsUploadBtn")) {
                            Task { await uploadAndRefresh() }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                        .disabled(uploading)

                        Button(hub.t("debugLogsCopy")) {
                            copyLogs()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(entries.isEmpty)

                        Button(hub.t("debugLogsClear"), role: .destructive) {
                            Task { await clearAll() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(loading)
                    }
                    if !notice.isEmpty {
                        Text(notice)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                    }
                    if !errorMsg.isEmpty {
                        Text(errorMsg)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                    }
                }

                Section {
                    if loading && entries.isEmpty {
                        HStack(spacing: 8) {
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                            Text(hub.t("loading"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                    } else if entries.isEmpty {
                        Text(hub.t("debugLogsEmpty"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    } else {
                        ForEach(entries.reversed()) { entry in
                            logRow(entry)
                        }
                    }
                }
            }
            .hubForm()
        }
        .task(id: "\(sourceFilter)-\(levelFilter)-\(searchText)") {
            await loadLogs()
        }
    }

    private func logRow(_ entry: DiagLogEntry) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(formatTimestamp(entry.ts))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                Tag(text: sourceLabel(entry), bg: p.s2, fg: p.text2)
                Tag(text: entry.level.uppercased(), bg: levelBg(entry.level), fg: levelFg(entry.level))
                Text(entry.category)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
            }
            Text(entry.message)
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text)
                .textSelection(.enabled)
            if let fields = entry.fields, !fields.isEmpty {
                let summary = fields.keys.sorted().map { "\($0)=\(fields[$0] ?? "")" }.joined(separator: "  ")
                Text(summary)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .textSelection(.enabled)
            }
        }
        .padding(.vertical, 2)
    }

    private func sourceLabel(_ entry: DiagLogEntry) -> String {
        let base = localizedSource(entry.source)
        if let name = entry.sourceName, !name.isEmpty, name.lowercased() != entry.source.lowercased() {
            return "\(base)·\(name)"
        }
        return base
    }

    private func localizedSource(_ raw: String) -> String {
        switch raw.lowercased() {
        case "hub": return hub.t("debugLogsSrcHub")
        case "node": return hub.t("debugLogsSrcNode")
        case "ios": return hub.t("debugLogsSrcIOS")
        case "ipados": return hub.t("debugLogsSrcIPadOS")
        case "macos": return hub.t("debugLogsSrcMacOS")
        case "android": return hub.t("debugLogsSrcAndroid")
        case "web": return hub.t("debugLogsSrcWeb")
        default: return raw
        }
    }

    private func levelBg(_ lvl: String) -> Color {
        switch lvl.lowercased() {
        case "error": return p.danger.opacity(0.16)
        case "warn": return p.busy.opacity(0.18)
        default: return p.s2
        }
    }

    private func levelFg(_ lvl: String) -> Color {
        switch lvl.lowercased() {
        case "error": return p.danger
        case "warn": return p.busyInk
        default: return p.text2
        }
    }

    private func formatTimestamp(_ ms: Int64) -> String {
        let d = Date(timeIntervalSince1970: Double(ms) / 1000.0)
        let f = DateFormatter()
        f.dateFormat = "HH:mm:ss.SSS"
        return f.string(from: d)
    }

    private func loadLogs() async {
        loading = true
        errorMsg = ""
        defer { loading = false }
        do {
            let res = try await hub.fetchDebugLogs(
                source: sourceFilter,
                level: levelFilter,
                query: searchText.trimmingCharacters(in: .whitespacesAndNewlines),
                limit: 250
            )
            entries = res.entries
        } catch {
            errorMsg = errText(error, hub.t("connFailed"))
        }
    }

    private func uploadAndRefresh() async {
        uploading = true
        notice = ""
        errorMsg = ""
        defer { uploading = false }
        let n = await ClientDiagnosticsLogger.shared.flushNow(includeRecentIfEmpty: true)
        notice = hub.t("debugLogsUploaded", ["n": n])
        await loadLogs()
    }

    private func clearAll() async {
        loading = true
        notice = ""
        errorMsg = ""
        defer { loading = false }
        do {
            try await hub.clearDebugLogs()
            entries = []
        } catch {
            errorMsg = errText(error, hub.t("connFailed"))
        }
    }

    private func copyLogs() {
        let lines = entries.map { e -> String in
            let ts = formatTimestamp(e.ts)
            let src = sourceLabel(e)
            let fieldStr: String
            if let f = e.fields, !f.isEmpty {
                fieldStr = " " + f.keys.sorted().map { "\($0)=\(f[$0] ?? "")" }.joined(separator: " ")
            } else {
                fieldStr = ""
            }
            return "[\(ts)] [\(e.level.uppercased())] [\(src)] [\(e.category)] \(e.message)\(fieldStr)"
        }
        copyToClipboard(lines.joined(separator: "\n"))
        notice = hub.t("debugLogsCopied")
    }
}
