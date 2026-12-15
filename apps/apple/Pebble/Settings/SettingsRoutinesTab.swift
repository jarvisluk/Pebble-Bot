import SwiftUI

private enum RoutineStatusFilter: String, CaseIterable, Hashable {
    case all
    case enabled
    case error
    case disabled
}

private struct RoutineEditTarget: Identifiable {
    let botId: String
    let routine: RoutineItem?
    let allowBotSelection: Bool

    var id: String {
        if let routine {
            return "edit-\(botId)-\(routine.id)"
        }
        return "create-\(botId)-\(allowBotSelection)"
    }
}

private struct RoutineHistoryTarget: Identifiable {
    let botId: String
    let routine: RoutineItem

    var id: String { "\(botId)-\(routine.id)" }
}

private struct BotRoutineEntry: Identifiable {
    let botId: String
    let botName: String
    let routine: RoutineItem

    var id: String { "\(botId)/\(routine.id)" }
}

private struct BotRoutineGroup: Identifiable {
    let botId: String
    let botName: String
    let botIndex: Int
    let avatar: String?
    let color: String?
    let items: [RoutineItem]

    var id: String { botId }
}

struct SettingsRoutinesTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var loading = false
    @State private var statusFilter: RoutineStatusFilter = .all
    @State private var botFilter = ""
    @State private var query = ""
    @State private var editTarget: RoutineEditTarget? = nil
    @State private var historyTarget: RoutineHistoryTarget? = nil
    @State private var copyFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0

    private var allEntries: [BotRoutineEntry] {
        var out: [BotRoutineEntry] = []
        var seenBots = Set<String>()
        for bot in hub.bots {
            seenBots.insert(bot.id)
            for rt in hub.routines[bot.id] ?? [] {
                out.append(BotRoutineEntry(botId: bot.id, botName: bot.displayName, routine: rt))
            }
        }
        for (bid, list) in hub.routines.sorted(by: { $0.key < $1.key }) where !seenBots.contains(bid) {
            for rt in list {
                let name = (rt.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                out.append(BotRoutineEntry(botId: bid, botName: name.isEmpty ? bid : name, routine: rt))
            }
        }
        return out
    }

    private func isFailing(_ rt: RoutineItem) -> Bool {
        rt.enabled != false && rt.isErrorActive
    }

    private var totalCount: Int { allEntries.count }
    private var enabledCount: Int { allEntries.filter { $0.routine.enabled == true }.count }
    private var errorCount: Int { allEntries.filter { isFailing($0.routine) }.count }

    private var filteredEntries: [BotRoutineEntry] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return allEntries.filter { entry in
            let rt = entry.routine
            if !botFilter.isEmpty && entry.botId != botFilter {
                return false
            }
            switch statusFilter {
            case .all:
                break
            case .enabled:
                if rt.enabled != true { return false }
            case .disabled:
                if rt.enabled == true { return false }
            case .error:
                if !isFailing(rt) { return false }
            }
            if !q.isEmpty {
                let hay = [
                    rt.name ?? "",
                    rt.id,
                    entry.botId,
                    entry.botName,
                    rt.prompt ?? "",
                    rt.cron ?? "",
                    rt.dailyAt ?? "",
                    rt.watchCommand ?? "",
                    rt.harness ?? "",
                    harnessDisplayLabel(rt.harness, from: hub),
                    rt.model ?? "",
                    rt.lastRun?.error ?? "",
                ]
                .joined(separator: " ")
                .lowercased()
                if !hay.contains(q) { return false }
            }
            return true
        }
    }

    private var grouped: [BotRoutineGroup] {
        var map: [String: [RoutineItem]] = [:]
        var fallbackName: [String: String] = [:]
        for entry in filteredEntries {
            map[entry.botId, default: []].append(entry.routine)
            fallbackName[entry.botId] = entry.botName
        }
        var groups: [BotRoutineGroup] = []
        for (idx, bot) in hub.bots.enumerated() {
            guard let items = map.removeValue(forKey: bot.id), !items.isEmpty else { continue }
            groups.append(
                BotRoutineGroup(
                    botId: bot.id,
                    botName: bot.displayName,
                    botIndex: idx,
                    avatar: bot.avatar,
                    color: bot.color,
                    items: items
                )
            )
        }
        for (bid, items) in map.sorted(by: { $0.key < $1.key }) where !items.isEmpty {
            groups.append(
                BotRoutineGroup(
                    botId: bid,
                    botName: fallbackName[bid] ?? bid,
                    botIndex: groups.count,
                    avatar: nil,
                    color: nil,
                    items: items
                )
            )
        }
        return groups
    }

    var body: some View {
        Group {
            if !hub.isConnected {
                Section {
                    Text(hub.t("notConnectedHost"))
                        .foregroundStyle(p.mute)
                }
            } else {
                overviewSection
                contentSections
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)|\(hub.bots.count)") {
            guard hub.isConnected else { return }
            if hub.settings == nil {
                _ = try? await hub.loadSettings()
            }
            await reloadAll(silent: totalCount > 0)
        }
        .sheet(item: $editTarget) { target in
            RoutineEditor(
                botId: target.botId,
                routine: target.routine,
                allowBotSelection: target.allowBotSelection
            )
            .hubSheetFrame(width: 520, height: 640)
        }
        .sheet(item: $historyTarget) { target in
            RoutineRunsSheet(
                botId: target.botId,
                routine: target.routine,
                onSelectTask: { taskId, title in
                    router.leaveSettings()
                    router.selected = target.botId
                    router.openTask(botId: target.botId, taskId: taskId, title: title)
                }
            )
            .hubSheetFrame(width: 560, height: 620)
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    private var overviewSection: some View {
        let botFilterOptions: [(String, String)] = [("", hub.t("rtFilterBotAll"))] + hub.bots.map { ($0.id, $0.displayName) }
        let errorTabLabel = errorCount > 0 ? "\(hub.t("rtFilterError")) (\(errorCount))" : hub.t("rtFilterError")

        return Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(hub.t("tabRoutines"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer()
                    if totalCount > 0 {
                        Text(hub.t("rtCount", ["n": totalCount]))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                    }
                }

                FlowLayout(spacing: 8) {
                    Button {
                        let initialBot = !botFilter.isEmpty ? botFilter : (hub.bots.first?.id ?? "")
                        editTarget = RoutineEditTarget(botId: initialBot, routine: nil, allowBotSelection: true)
                    } label: {
                        Label(hub.t("rtAddForBot"), systemImage: "plus")
                            .hubProminentForeground(disabled: hub.bots.isEmpty)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(hub.bots.isEmpty)

                    Button {
                        Task { await reloadAll(silent: false) }
                    } label: {
                        HubLoadingLabel(loading: loading) {
                            Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(loading)
                }

                HubSegmentedPicker(
                    selection: $statusFilter,
                    options: [
                        (.all, hub.t("rtFilterAll")),
                        (.enabled, hub.t("rtFilterEnabled")),
                        (.error, errorTabLabel),
                        (.disabled, hub.t("rtFilterDisabled")),
                    ]
                )

                if !hub.bots.isEmpty {
                    HubMenuPicker(
                        title: hub.t("rtBotField"),
                        selection: $botFilter,
                        options: botFilterOptions
                    )
                }

                HubSearchBar(text: $query, placeholder: hub.t("rtSearchPh"))
            }
            .padding(.vertical, 2)
        }
    }

    @ViewBuilder
    private var contentSections: some View {
        if loading && totalCount == 0 {
            Section {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
            }
        } else if hub.bots.isEmpty {
            Section {
                Text(hub.t("rtNoBots"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            }
        } else if grouped.isEmpty {
            Section {
                Text(hub.t(totalCount == 0 ? "rtEmpty" : "rtEmptyFiltered"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            }
        } else {
            ForEach(grouped) { group in
                Section {
                    ForEach(group.items) { rt in
                        routineRow(botId: group.botId, rt: rt)
                    }
                } header: {
                    HStack(spacing: 8) {
                        BotAvatar(
                            id: group.botId,
                            size: 28,
                            index: group.botIndex,
                            avatar: group.avatar,
                            color: group.color
                        )
                        Text(group.botName)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        Text(hub.t("rtCount", ["n": group.items.count]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Spacer()
                        if group.items.contains(where: { isFailing($0) }) {
                            Button(hub.t("rtAckAllErrors")) {
                                selectionFeedbackSeq += 1
                                error = ""
                                saved = ""
                                Task {
                                    do { try await hub.ackAllRoutineErrors(group.botId) }
                                    catch { self.error = errText(error, hub.t("opFailed")) }
                                }
                            }
                            .buttonStyle(.borderless)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.accent)
                        }
                        Button {
                            editTarget = RoutineEditTarget(botId: group.botId, routine: nil, allowBotSelection: false)
                        } label: {
                            Image(systemName: "plus")
                                .hubTouchTarget()
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("\(hub.t("addShort")) · \(group.botName)")
                        .help("\(hub.t("addShort")) · \(group.botName)")
                    }
                    .textCase(nil)
                }
            }
        }
    }

    private func statusText(_ s: String?) -> String {
        switch s {
        case "ok": return hub.t("rtStatusOk")
        case "silent": return hub.t("rtStatusSilent")
        case "error": return hub.t("rtStatusError")
        default: return ""
        }
    }

    private func routineRow(botId: String, rt: RoutineItem) -> some View {
        let dailyAt = (rt.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cronExpr = (rt.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let runAt = (rt.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hasWatch = !(rt.watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let trig = [
            (rt.everyMinutes ?? 0) > 0 ? hub.t("rtEveryShort", ["n": rt.everyMinutes!]) : "",
            dailyAt.isEmpty ? "" : hub.t("rtDailyShort", ["time": dailyAt]),
            cronExpr.isEmpty ? "" : "Cron \(cronExpr)",
            runAt.isEmpty ? "" : hub.t("rtRunAtShort", ["time": runAt]),
            rt.webhookTrigger == true ? hub.t("rtWebhookTag") : "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")
        let running = rt.running ?? false

        let nextStamp = (rt.enabled ?? false) ? formatShortTime(rt.nextRunAt) : ""
        let lastRunStamp = nextStamp.isEmpty ? formatShortTime(rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt) : ""
        let timingText = !nextStamp.isEmpty
            ? hub.t("rtNextAt", ["time": nextStamp])
            : (!lastRunStamp.isEmpty ? hub.t("rtLastRun", ["time": lastRunStamp]) : "")
        let meta = [trig, timingText].filter { !$0.isEmpty }.joined(separator: " · ")

        let watchExit = rt.watchState?.lastExitCode ?? 0
        let watchFailText = (hasWatch && watchExit != 0)
            ? "\(hub.t("rtWatchTag")) · \(hub.t("rtWatchFailed", ["code": watchExit]))"
            : ""
        let rawErr = (rt.lastRun?.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let lastErr = rawErr.isEmpty ? watchFailText : rawErr

        let isActiveErr = !running && rt.isErrorActive
        let isAckedErr = !running && rt.isErrorAcked
        let statusDisplay: (text: String, color: Color, showDot: Bool)? = {
            if running { return (hub.t("rtStatusRunning"), p.sageInk, true) }
            if isActiveErr { return (hub.t("rtStatusError"), p.danger, true) }
            if isAckedErr { return (hub.t("rtErrorAcked"), p.mute, false) }
            if rt.enabled != true { return (hub.t("rtDisabled"), p.mute, false) }
            if rt.lastRun?.status == "ok" { return (hub.t("rtStatusOk"), p.sageInk, true) }
            if rt.lastRun?.status == "silent" { return (hub.t("rtStatusSilent"), p.mute, false) }
            return nil
        }()
        let openLatestTask: (() -> Void)? = rt.latestTaskId.map { tid in
            {
                router.leaveSettings()
                router.selected = botId
                router.openTask(botId: botId, taskId: tid, title: rt.name ?? rt.id)
            }
        }
        let toggle = Toggle("", isOn: Binding(
            get: { rt.enabled ?? false },
            set: { v in
                selectionFeedbackSeq += 1
                Task {
                    do {
                        try await hub.updateRoutine(botId, rt.id, ["enabled": v])
                        error = ""
                    } catch {
                        self.error = errText(error, hub.t("rtStatusUpdateFailed"))
                    }
                }
            }
        ))
        .labelsHidden()
        .toggleStyle(.switch)
        .tint(p.sageInk)
        .controlSize(platformSwitchControlSize)
        .accessibilityLabel(rt.name ?? rt.id)

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text(rt.name ?? rt.id)
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Spacer(minLength: 4)
                toggle
            }

            if statusDisplay != nil || !meta.isEmpty {
                HStack(spacing: 5) {
                    if let st = statusDisplay {
                        StatusIndicator(text: st.text, color: st.color, showDot: st.showDot)
                    }
                    if statusDisplay != nil && !meta.isEmpty {
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                    if !meta.isEmpty {
                        Text(meta)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }
            if !lastErr.isEmpty {
                if let openLatestTask {
                    Button {
                        openLatestTask()
                    } label: {
                        HStack(alignment: .top, spacing: 4) {
                            Text(lastErr)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(isActiveErr ? p.danger : p.mute)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                            Spacer(minLength: 4)
                            Image(systemName: "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(isActiveErr ? p.danger : p.mute)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(hub.t("rtViewLatestRun"))
                } else {
                    Text(lastErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(isActiveErr ? p.danger : p.mute)
                        .lineLimit(2)
                        .textSelection(.enabled)
                }
            }

            FlowLayout(spacing: 8) {
                Button(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow")) {
                    selectionFeedbackSeq += 1
                    error = ""
                    saved = ""
                    Task {
                        do {
                            try await hub.runRoutine(botId, rt.id)
                        } catch {
                            self.error = errText(error, hub.t("rtRunFailed"))
                        }
                    }
                }
                .disabled(running)

                if let openLatestTask {
                    Button(hub.t("rtViewLatestRun")) {
                        openLatestTask()
                    }
                }

                Button(hub.t("rtRunsBtn")) {
                    historyTarget = RoutineHistoryTarget(botId: botId, routine: rt)
                }

                if isActiveErr {
                    Button(hub.t("rtAckError")) {
                        selectionFeedbackSeq += 1
                        error = ""
                        saved = ""
                        Task {
                            do { try await hub.ackRoutineError(botId, rt.id) }
                            catch { self.error = errText(error, hub.t("opFailed")) }
                        }
                    }
                }

                Menu {
                    Button(hub.t("edit"), systemImage: "pencil") {
                        editTarget = RoutineEditTarget(botId: botId, routine: rt, allowBotSelection: false)
                    }
                    if isAckedErr {
                        Button(hub.t("rtUnackError"), systemImage: "bell.badge") {
                            selectionFeedbackSeq += 1
                            error = ""
                            saved = ""
                            Task {
                                do { try await hub.ackRoutineError(botId, rt.id, clear: true) }
                                catch { self.error = errText(error, hub.t("opFailed")) }
                            }
                        }
                    }
                    if rt.webhookTrigger == true, let path = rt.webhookPath, !path.isEmpty {
                        Button(hub.t("rtCopyWebhook"), systemImage: "doc.on.doc") {
                            var base = hub.baseURL
                            if base.hasSuffix("/") { base.removeLast() }
                            copyToClipboard(base + path)
                            copyFeedbackSeq += 1
                            error = ""
                            saved = hub.t("rtWebhookCopied")
                        }
                    }
                    Divider()
                    Button(hub.t("delete"), systemImage: "trash", role: .destructive) {
                        confirm = ConfirmItem(
                            title: hub.t("rtDeleteTitle", ["name": rt.name ?? rt.id]),
                            message: hub.t("rtDeleteDesc")
                        ) {
                            do {
                                try await hub.deleteRoutine(botId, rt.id)
                            } catch {
                                self.error = errText(error, hub.t("opFailed"))
                            }
                        }
                    }
                } label: {
                    Label(hub.t("moreActions"), systemImage: "ellipsis.circle")
                        .labelStyle(.iconOnly)
                }
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("moreActions"))
                .help(hub.t("moreActions"))
                .fixedSize()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(.vertical, 4)
    }

    private func reloadAll(silent: Bool) async {
        if !silent { loading = true }
        defer { if !silent { loading = false } }
        do {
            _ = try await hub.fetchAllRoutines()
            error = ""
        } catch {
            guard !isCancellationError(error) else { return }
            self.error = errText(error, hub.t("connFailed"))
        }
    }
}
