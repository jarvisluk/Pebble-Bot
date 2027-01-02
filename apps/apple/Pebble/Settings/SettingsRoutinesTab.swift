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
        if let routine { return "edit-\(botId)-\(routine.id)" }
        return "create-\(botId)-\(allowBotSelection)"
    }
}

private struct RoutineDetailTarget: Identifiable {
    let botId: String
    let routineId: String
    let fallbackRoutine: RoutineItem
    var id: String { "detail-\(botId)-\(routineId)" }
}

private struct RoutineModelPickerTarget: Identifiable {
    let botId: String
    let routine: RoutineItem
    var id: String { "model-\(botId)-\(routine.id)" }
}

private enum RoutineTabSheet: Identifiable {
    case edit(RoutineEditTarget)
    case detail(RoutineDetailTarget)
    case modelPicker(RoutineModelPickerTarget)

    var id: String {
        switch self {
        case .edit(let t): return t.id
        case .detail(let t): return t.id
        case .modelPicker(let t): return t.id
        }
    }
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

private struct RoutineModelResolution {
    let explicitHarness: String
    let explicitModel: String
    let botHarness: String
    let botModel: String
    let botEffectiveHarness: String
    let botEffectiveRawModel: String
    let effectiveHarness: String
    let effectiveRawModel: String
    let isFollowingBot: Bool
    let isOverridden: Bool
    let isCrossHarness: Bool
    let followParentLabel: String
    let followParentSub: String
    let botAccent: Color
    let pickerHarnesses: [HarnessInfo]
}

@MainActor
private func resolveRoutineModel(
    botId: String,
    bot: BotStatus?,
    botIndex: Int?,
    routine: RoutineItem?,
    hub: HubStore,
    palette: Palette
) -> RoutineModelResolution {
    let installed = installedHarnessList(from: hub)
    let explicitHarness = (routine?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let explicitModel = (routine?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let botHarness = (bot?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let botModel = (bot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let globalDefaultHarness = (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

    let botEffectiveHarness: String = {
        if !botHarness.isEmpty { return botHarness }
        if !globalDefaultHarness.isEmpty { return globalDefaultHarness }
        return installed.first?.id ?? ""
    }()
    let botHarnessDefaultModel = botEffectiveHarness.isEmpty ? "" : resolveHarnessDefaultModel(botEffectiveHarness, settings: hub.settings)
    let botEffectiveRawModel = !botModel.isEmpty ? botModel : botHarnessDefaultModel

    let isFollowingBotHarness = explicitHarness.isEmpty
    let isOverridden = !explicitHarness.isEmpty || !explicitModel.isEmpty
    let isCrossHarness = !explicitHarness.isEmpty && !botEffectiveHarness.isEmpty && explicitHarness != botEffectiveHarness

    let effectiveHarness = !explicitHarness.isEmpty ? explicitHarness : botEffectiveHarness
    let effectiveRawModel: String = {
        if !explicitModel.isEmpty { return explicitModel }
        if isFollowingBotHarness && !botModel.isEmpty { return botModel }
        return effectiveHarness.isEmpty ? "" : resolveHarnessDefaultModel(effectiveHarness, settings: hub.settings)
    }()

    let followLabel: String = {
        let hLabel = harnessDisplayLabel(botHarness, from: hub)
        return hLabel.isEmpty ? hub.t("rtHarnessFollowBotPlain") : hub.t("rtHarnessFollowBot", ["harness": hLabel])
    }()
    let followSub: String = {
        guard !botEffectiveRawModel.isEmpty else { return "" }
        return hub.cachedCompactModelSummary(rawModel: botEffectiveRawModel, harnessId: botEffectiveHarness)
    }()

    let resolvedIndex = botIndex ?? hub.botIndex(for: botId)
    let botAccent: Color = {
        if let idx = resolvedIndex {
            return palette.bot(botId, idx, custom: bot?.color).accent
        }
        return palette.accent
    }()

    var pickerHarnesses: [HarnessInfo] = []
    var seen = Set<String>()
    if !explicitHarness.isEmpty {
        if let match = hub.settings?.harnesses?.first(where: { $0.id == explicitHarness }) {
            pickerHarnesses.append(match)
            seen.insert(match.id)
        } else {
            pickerHarnesses.append(HarnessInfo(id: explicitHarness, label: explicitHarness, installed: true))
            seen.insert(explicitHarness)
        }
    }
    for h in installed where seen.insert(h.id).inserted { pickerHarnesses.append(h) }
    if pickerHarnesses.isEmpty, let all = hub.settings?.harnesses, !all.isEmpty {
        pickerHarnesses = all
    }

    return RoutineModelResolution(
        explicitHarness: explicitHarness,
        explicitModel: explicitModel,
        botHarness: botHarness,
        botModel: botModel,
        botEffectiveHarness: botEffectiveHarness,
        botEffectiveRawModel: botEffectiveRawModel,
        effectiveHarness: effectiveHarness,
        effectiveRawModel: effectiveRawModel,
        isFollowingBot: !isOverridden,
        isOverridden: isOverridden,
        isCrossHarness: isCrossHarness,
        followParentLabel: followLabel,
        followParentSub: followSub,
        botAccent: botAccent,
        pickerHarnesses: pickerHarnesses
    )
}

@MainActor
private func routineTriggerSummary(_ rt: RoutineItem, hub: HubStore) -> String {
    let dailyAt = (rt.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let cronExpr = (rt.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let runAt = (rt.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    return [
        (rt.everyMinutes ?? 0) > 0 ? hub.t("rtEveryShort", ["n": rt.everyMinutes!]) : "",
        dailyAt.isEmpty ? "" : hub.t("rtDailyShort", ["time": dailyAt]),
        cronExpr.isEmpty ? "" : "Cron \(cronExpr)",
        runAt.isEmpty ? "" : hub.t("rtRunAtShort", ["time": runAt]),
        rt.webhookTrigger == true ? hub.t("rtWebhookTag") : "",
    ]
    .filter { !$0.isEmpty }
    .joined(separator: " · ")
}

@MainActor
private func routineTimingSummary(_ rt: RoutineItem, hub: HubStore) -> String {
    let nextStamp = (rt.enabled ?? false) ? fastFormatShortTime(rt.nextRunAt) : ""
    let lastRunStamp = nextStamp.isEmpty ? fastFormatShortTime(rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt) : ""
    if !nextStamp.isEmpty { return hub.t("rtNextAt", ["time": nextStamp]) }
    if !lastRunStamp.isEmpty { return hub.t("rtLastRun", ["time": lastRunStamp]) }
    return ""
}

@MainActor
private func routineStatusDisplay(
    _ rt: RoutineItem,
    hub: HubStore,
    p: Palette
) -> (text: String, color: Color, showDot: Bool)? {
    let running = rt.running ?? false
    if running { return (hub.t("rtStatusRunning"), p.sageInk, true) }
    if rt.isErrorActive { return (hub.t("rtStatusError"), p.danger, true) }
    if rt.isErrorAcked { return (hub.t("rtErrorAcked"), p.mute, false) }
    if rt.enabled != true { return (hub.t("rtDisabled"), p.mute, false) }
    if rt.isTargetOffline { return (hub.t("rtTargetOffline"), p.mute, false) }
    switch rt.lastRun?.status {
    case "ok": return (hub.t("rtStatusOk"), p.sageInk, true)
    case "silent": return (hub.t("rtStatusSilent"), p.mute, false)
    case "skipped": return (hub.t("rtStatusSkipped"), p.mute, false)
    default: return nil
    }
}

@MainActor
private func routineLastErrorText(_ rt: RoutineItem, hub: HubStore) -> String {
    let hasWatch = !(rt.watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    let watchExit = rt.watchState?.lastExitCode ?? 0
    let watchFailText = (hasWatch && watchExit != 0)
        ? "\(hub.t("rtWatchTag")) · \(hub.t("rtWatchFailed", ["code": watchExit]))"
        : ""
    let rawErr = (rt.lastRun?.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    return rawErr.isEmpty ? watchFailText : rawErr
}

private func targetDeviceDisplay(_ raw: String?, deviceNames: [String: String]) -> String {
    let id = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !id.isEmpty else { return "" }
    return deviceNames[id.lowercased()] ?? id
}

@MainActor
private func buildDeviceNamesMap(from hub: HubStore) -> [String: String] {
    var deviceNames: [String: String] = [:]
    if let cluster = hub.clusterStatus {
        for host in cluster.hosts where !host.name.isEmpty {
            let key = host.hostId.lowercased()
            if deviceNames[key] == nil { deviceNames[key] = host.name }
        }
        for peer in cluster.peers ?? [] where !peer.name.isEmpty {
            deviceNames[peer.id.lowercased()] = peer.name
        }
    }
    return deviceNames
}

struct SettingsRoutinesTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var loading = false
    @State private var statusFilter: RoutineStatusFilter = .all
    @State private var botFilter = ""
    @State private var query = ""
    @State private var activeSheet: RoutineTabSheet? = nil
    @State private var copyFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0

    private struct RoutineSnapshot {
        let totalCount: Int
        let errorCount: Int
        let groups: [BotRoutineGroup]
        let deviceNamesByLowerId: [String: String]
    }

    private func isFailing(_ rt: RoutineItem) -> Bool {
        rt.enabled != false && rt.isErrorActive
    }

    private func matchesRoutineQuery(_ entry: BotRoutineEntry, lowerQuery q: String) -> Bool {
        let rt = entry.routine
        if let v = rt.name, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if fastCaseInsensitiveContains(rt.id, lowerNeedle: q) { return true }
        if fastCaseInsensitiveContains(entry.botId, lowerNeedle: q) { return true }
        if fastCaseInsensitiveContains(entry.botName, lowerNeedle: q) { return true }
        if let v = rt.prompt, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = rt.cron, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = rt.dailyAt, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = rt.watchCommand, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = rt.harness, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if fastCaseInsensitiveContains(harnessDisplayLabel(rt.harness, from: hub), lowerNeedle: q) { return true }
        if let v = rt.model, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        if let v = rt.lastRun?.error, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
        return false
    }

    private func buildSnapshot() -> RoutineSnapshot {
        var allEntries: [BotRoutineEntry] = []
        var seenBots = Set<String>()
        seenBots.reserveCapacity(hub.bots.count)
        for bot in hub.bots {
            seenBots.insert(bot.id)
            for rt in hub.routines[bot.id] ?? [] {
                allEntries.append(BotRoutineEntry(botId: bot.id, botName: bot.displayName, routine: rt))
            }
        }
        if seenBots.count < hub.routines.count {
            for (bid, list) in hub.routines.sorted(by: { $0.key < $1.key }) where !seenBots.contains(bid) {
                for rt in list {
                    let name = (rt.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    allEntries.append(BotRoutineEntry(botId: bid, botName: name.isEmpty ? bid : name, routine: rt))
                }
            }
        }
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        var errorCount = 0
        var map: [String: [RoutineItem]] = [:]
        var fallbackName: [String: String] = [:]
        for entry in allEntries {
            let rt = entry.routine
            if isFailing(rt) { errorCount += 1 }
            if !botFilter.isEmpty && entry.botId != botFilter { continue }
            switch statusFilter {
            case .all: break
            case .enabled: if rt.enabled != true { continue }
            case .disabled: if rt.enabled == true { continue }
            case .error: if !isFailing(rt) { continue }
            }
            if !q.isEmpty && !matchesRoutineQuery(entry, lowerQuery: q) { continue }
            map[entry.botId, default: []].append(rt)
            fallbackName[entry.botId] = entry.botName
        }
        var groups: [BotRoutineGroup] = []
        groups.reserveCapacity(map.count)
        for (idx, bot) in hub.bots.enumerated() {
            guard let items = map.removeValue(forKey: bot.id), !items.isEmpty else { continue }
            groups.append(BotRoutineGroup(botId: bot.id, botName: bot.displayName, botIndex: idx, avatar: bot.avatar, color: bot.color, items: items))
        }
        if !map.isEmpty {
            for (bid, items) in map.sorted(by: { $0.key < $1.key }) where !items.isEmpty {
                groups.append(BotRoutineGroup(botId: bid, botName: fallbackName[bid] ?? bid, botIndex: groups.count, avatar: nil, color: nil, items: items))
            }
        }
        return RoutineSnapshot(
            totalCount: allEntries.count,
            errorCount: errorCount,
            groups: groups,
            deviceNamesByLowerId: buildDeviceNamesMap(from: hub)
        )
    }

    var body: some View {
        let snap = buildSnapshot()
        Group {
            if !hub.isConnected {
                Section { Text(hub.t("notConnectedHost")).foregroundStyle(p.mute) }
            } else {
                if hub.activeTravelTimezoneChange != nil {
                    Section { TravelTimezoneBanner(embeddedInCard: true) }
                }
                overviewSection(totalCount: snap.totalCount, errorCount: snap.errorCount)
                contentSections(totalCount: snap.totalCount, groups: snap.groups, deviceNames: snap.deviceNamesByLowerId)
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)|\(hub.bots.count)") {
            guard hub.isConnected else { return }
            if hub.settings == nil { _ = try? await hub.loadSettings() }
            if hub.clusterStatus == nil { _ = try? await hub.fetchClusterStatus() }
            await reloadAll(silent: !hub.routines.values.allSatisfy(\.isEmpty))
        }
        .sheet(item: $activeSheet) { sheet in
            switch sheet {
            case .edit(let target):
                RoutineEditor(botId: target.botId, routine: target.routine, allowBotSelection: target.allowBotSelection)
                    .hubSheetFrame(width: 520, height: 640)
            case .detail(let target):
                RoutineDetailSheet(
                    botId: target.botId,
                    routineId: target.routineId,
                    fallbackRoutine: target.fallbackRoutine,
                    error: $error,
                    saved: $saved,
                    confirm: $confirm,
                    onOpenTask: { taskId, title in
                        activeSheet = nil
                        router.leaveSettings()
                        router.openTask(botId: target.botId, taskId: taskId, title: title, fromPresentedSheet: true)
                    },
                    onCopiedWebhook: {
                        copyFeedbackSeq += 1
                    }
                )
                .hubSheetFrame(width: 560, height: 680)
            case .modelPicker(let target):
                let bot = hub.bot(for: target.botId)
                let info = resolveRoutineModel(
                    botId: target.botId,
                    bot: bot,
                    botIndex: hub.botIndex(for: target.botId),
                    routine: target.routine,
                    hub: hub,
                    palette: p
                )
                ModelPickerSheet(
                    title: hub.t("statModel"),
                    harnesses: info.pickerHarnesses,
                    initialHarness: info.explicitHarness,
                    currentModel: info.explicitModel,
                    allowDefault: true,
                    defaultModelRaw: info.explicitHarness.isEmpty ? "" : resolveHarnessDefaultModel(info.explicitHarness, settings: hub.settings),
                    unifiedHarnessMode: true,
                    allowFollowParent: true,
                    followParentLabel: info.followParentLabel,
                    followParentSub: info.followParentSub,
                    accentColor: info.botAccent,
                    onError: { error = $0 },
                    onSelectHarnessModel: { nextH, nextM in
                        updateRoutineModel(botId: target.botId, routineId: target.routine.id, harness: nextH, model: nextM)
                    }
                )
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
                .environment(\.hubCompact, compact)
                .hubSheetFrame(width: 480, height: 580)
            }
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    private func overviewSection(totalCount: Int, errorCount: Int) -> some View {
        let botFilterOptions: [(String, String)] = [("", hub.t("rtFilterBotAll"))] + hub.bots.map { ($0.id, $0.displayName) }
        let errorTabLabel = errorCount > 0 ? "\(hub.t("rtFilterError")) (\(errorCount))" : hub.t("rtFilterError")
        let selectedBotLabel = botFilterOptions.first(where: { $0.0 == botFilter })?.1 ?? hub.t("rtFilterBotAll")

        return Section {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 8) {
                    Text(hub.t("rtCount", ["n": totalCount]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    if !compact && !hub.bots.isEmpty {
                        Menu {
                            ForEach(botFilterOptions.indices, id: \.self) { idx in
                                let opt = botFilterOptions[idx]
                                Button {
                                    botFilter = opt.0
                                } label: {
                                    if botFilter == opt.0 {
                                        Label(opt.1, systemImage: "checkmark")
                                    } else {
                                        Text(opt.1)
                                    }
                                }
                            }
                        } label: {
                            HStack(spacing: 4) {
                                Text(selectedBotLabel)
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(1)
                                    .truncationMode(.middle)
                                Image(systemName: "chevron.up.chevron.down")
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                            }
                            .contentShape(Rectangle())
                        }
                        .hubBorderlessMenu()
                        .menuIndicator(.hidden)
                        .accessibilityLabel(hub.t("rtBotField"))
                        .accessibilityValue(selectedBotLabel)
                        .help(hub.t("rtBotField"))
                    }
                    Button {
                        Task { await reloadAll(silent: false) }
                    } label: {
                        HubLoadingLabel(loading: loading) {
                            Label(hub.t("refresh"), systemImage: "arrow.clockwise").labelStyle(.iconOnly)
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(loading)
                    .accessibilityLabel(hub.t("refresh"))
                    .help(hub.t("refresh"))

                    Button {
                        let initialBot = !botFilter.isEmpty ? botFilter : (hub.bots.first?.id ?? "")
                        activeSheet = .edit(RoutineEditTarget(botId: initialBot, routine: nil, allowBotSelection: true))
                    } label: {
                        Label(hub.t("rtAddForBot"), systemImage: "plus")
                            .hubProminentForeground(disabled: hub.bots.isEmpty)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(hub.bots.isEmpty)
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

                if compact && !hub.bots.isEmpty {
                    HubMenuPicker(title: hub.t("rtBotField"), selection: $botFilter, options: botFilterOptions)
                }

                HubSearchBar(text: $query, placeholder: hub.t("rtSearchPh"))
            }
        }
    }

    @ViewBuilder
    private func contentSections(totalCount: Int, groups: [BotRoutineGroup], deviceNames: [String: String]) -> some View {
        if loading && totalCount == 0 {
            Section {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            }
        } else if hub.bots.isEmpty {
            Section { Text(hub.t("rtNoBots")).font(AppFont.font(.secondary)).foregroundStyle(.secondary) }
        } else if groups.isEmpty {
            Section { Text(hub.t(totalCount == 0 ? "rtEmpty" : "rtEmptyFiltered")).font(AppFont.font(.secondary)).foregroundStyle(.secondary) }
        } else {
            ForEach(groups) { group in
                let bot = hub.bot(for: group.botId)
                let botModelInfo = resolveRoutineModel(
                    botId: group.botId,
                    bot: bot,
                    botIndex: group.botIndex,
                    routine: nil,
                    hub: hub,
                    palette: p
                )
                let botShortModel = botModelInfo.botEffectiveRawModel.isEmpty
                    ? ""
                    : hub.cachedCompactModelSummary(rawModel: botModelInfo.botEffectiveRawModel, harnessId: botModelInfo.botEffectiveHarness)

                Section {
                    ForEach(group.items) { rt in
                        RoutineListRow(
                            botId: group.botId,
                            bot: bot,
                            botIndex: group.botIndex,
                            rt: rt,
                            deviceNames: deviceNames,
                            onOpenDetail: {
                                activeSheet = .detail(RoutineDetailTarget(botId: group.botId, routineId: rt.id, fallbackRoutine: rt))
                            },
                            onOpenModelPicker: {
                                activeSheet = .modelPicker(RoutineModelPickerTarget(botId: group.botId, routine: rt))
                            },
                            onOpenLatestTask: rt.latestTaskId.map { tid in
                                {
                                    router.leaveSettings()
                                    router.openTask(botId: group.botId, taskId: tid, title: rt.name ?? rt.id)
                                }
                            },
                            onRun: {
                                selectionFeedbackSeq += 1
                                error = ""
                                saved = ""
                                Task {
                                    do { try await hub.runRoutine(group.botId, rt.id) }
                                    catch { self.error = errText(error, hub.t("rtRunFailed")) }
                                }
                            },
                            onToggleEnabled: { next in
                                selectionFeedbackSeq += 1
                                Task {
                                    do {
                                        try await hub.updateRoutine(group.botId, rt.id, ["enabled": next])
                                        error = ""
                                    } catch {
                                        self.error = errText(error, hub.t("rtStatusUpdateFailed"))
                                    }
                                }
                            }
                        )
                    }
                } header: {
                    HStack(spacing: 8) {
                        BotAvatar(id: group.botId, size: 28, index: group.botIndex, avatar: group.avatar, color: group.color)
                        Text(group.botName)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        Text(hub.t("rtCount", ["n": group.items.count]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                        if !botModelInfo.botEffectiveHarness.isEmpty || !botShortModel.isEmpty {
                            HStack(spacing: 4) {
                                if !botModelInfo.botEffectiveHarness.isEmpty {
                                    HarnessIconView(id: botModelInfo.botEffectiveHarness, size: 12)
                                }
                                if !botShortModel.isEmpty {
                                    Text(botShortModel)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                }
                            }
                            .accessibilityHidden(botShortModel.isEmpty)
                        }
                        Spacer(minLength: 4)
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
                            activeSheet = .edit(RoutineEditTarget(botId: group.botId, routine: nil, allowBotSelection: false))
                        } label: {
                            Image(systemName: "plus").hubTouchTarget()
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

    private func updateRoutineModel(botId: String, routineId: String, harness: String, model: String) {
        let cleanH = harness.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanM = model.trimmingCharacters(in: .whitespacesAndNewlines)
        error = ""
        saved = ""
        selectionFeedbackSeq += 1
        Task {
            do {
                try await hub.updateRoutine(botId, routineId, ["harness": cleanH, "model": cleanM])
            } catch {
                self.error = errText(error, hub.t("rtSaveFailed"))
            }
        }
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

private struct RoutineListRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let botId: String
    let bot: BotStatus?
    let botIndex: Int
    let rt: RoutineItem
    let deviceNames: [String: String]
    var onOpenDetail: () -> Void
    var onOpenModelPicker: () -> Void
    var onOpenLatestTask: (() -> Void)?
    var onRun: () -> Void
    var onToggleEnabled: (Bool) -> Void

    var body: some View {
        let running = rt.running ?? false
        let trig = routineTriggerSummary(rt, hub: hub)
        let timingText = routineTimingSummary(rt, hub: hub)
        let envLabel = (rt.envRefs ?? []).isEmpty ? "" : hub.t("envRefsCount", ["n": (rt.envRefs ?? []).count])
        let workloadLabel: String = {
            if let aw = rt.activeWorkload, aw.state == "active" {
                return hub.t("rtWorkloadActiveOn", ["host": aw.displayHost])
            }
            let wk = (rt.workloadKey ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return wk.isEmpty ? "" : "#\(wk)"
        }()
        let tzLabel = (rt.timezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let meta = [trig, tzLabel, workloadLabel, targetDeviceDisplay(rt.targetDevice, deviceNames: deviceNames), envLabel, timingText]
            .filter { !$0.isEmpty }
            .joined(separator: " · ")

        let lastErr = routineLastErrorText(rt, hub: hub)
        let isActiveErr = !running && rt.isErrorActive
        let statusDisplay = routineStatusDisplay(rt, hub: hub, p: p)

        let modelInfo = resolveRoutineModel(botId: botId, bot: bot, botIndex: botIndex, routine: rt, hub: hub, palette: p)
        let modelDisplay = modelInfo.effectiveRawModel.isEmpty
            ? (label: hub.t("defaultModelLabel"), thinkingLevel: nil as String?)
            : hub.cachedCompactModelDisplay(rawModel: modelInfo.effectiveRawModel, harnessId: modelInfo.effectiveHarness, fallback: modelInfo.effectiveRawModel)
        let modelLabelText: String = {
            let base = formatCompactModelLabelWithLogo(modelDisplay.label, harnessId: modelInfo.effectiveHarness)
            let shown = base.isEmpty ? modelDisplay.label : base
            if let lvl = modelDisplay.thinkingLevel, !lvl.isEmpty {
                return "\(shown) · \(formatThinkingLevelLabel(lvl, translate: { hub.t($0) }))"
            }
            return shown
        }()
        let crossHarnessLabel = modelInfo.isCrossHarness ? harnessLabelForSelection(modelInfo.explicitHarness, from: hub) : ""

        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Button(action: onOpenDetail) {
                    Text(rt.name ?? rt.id)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityHint(rt.name ?? rt.id)

                Button(action: onRun) {
                    Group {
                        if running {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                        } else {
                            Image(systemName: "play.fill")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                        }
                    }
                    .hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .disabled(running)
                .accessibilityLabel(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow"))
                .help(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow"))

                Toggle(
                    "",
                    isOn: Binding(
                        get: { rt.enabled ?? false },
                        set: onToggleEnabled
                    )
                )
                .labelsHidden()
                .toggleStyle(.switch)
                .tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .accessibilityLabel(rt.name ?? rt.id)

                Button(action: onOpenDetail) {
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(rt.name ?? rt.id)
                .help(hub.t("edit"))
            }

            FlowLayout(spacing: 5) {
                if let st = statusDisplay {
                    StatusIndicator(text: st.text, color: st.color, showDot: st.showDot)
                    Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }

                Button(action: onOpenModelPicker) {
                    HStack(spacing: 4) {
                        if !modelInfo.effectiveHarness.isEmpty {
                            HarnessIconView(id: modelInfo.effectiveHarness, size: 13)
                        }
                        if !crossHarnessLabel.isEmpty {
                            Text(crossHarnessLabel)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                        }
                        Text(modelLabelText)
                            .font(AppFont.font(.caption, weight: modelInfo.isOverridden ? .semibold : .regular))
                            .foregroundStyle(modelInfo.isOverridden ? p.text : p.text2)
                            .lineLimit(1)
                        if modelInfo.isOverridden {
                            Circle()
                                .fill(modelInfo.botAccent)
                                .frame(width: 6, height: 6)
                                .accessibilityHidden(true)
                        }
                    }
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
                .controlSize(platformControlSize)
                .accessibilityLabel(hub.t("statModel"))
                .accessibilityValue(crossHarnessLabel.isEmpty ? modelLabelText : "\(crossHarnessLabel) \(modelLabelText)")
                .help(hub.t("statModel"))

                if !meta.isEmpty {
                    Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    Text(meta)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(perform: onOpenDetail)

            if !lastErr.isEmpty {
                Button {
                    if let onOpenLatestTask {
                        onOpenLatestTask()
                    } else {
                        onOpenDetail()
                    }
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
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.borderless)
                .accessibilityHint(onOpenLatestTask != nil ? hub.t("rtViewLatestRun") : (rt.name ?? rt.id))
            }
        }
        .padding(.vertical, 2)
    }
}

private struct RoutineDetailSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dismiss) private var dismiss

    let botId: String
    let routineId: String
    let fallbackRoutine: RoutineItem
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?
    var onOpenTask: (String, String?) -> Void
    var onCopiedWebhook: () -> Void

    @State private var showEditor = false
    @State private var runs: [RoutineRun] = []
    @State private var loadingRuns = false
    @State private var runsErr = ""
    @State private var localErr = ""
    @State private var modelHarness = ""
    @State private var modelName = ""
    @State private var feedbackSeq = 0

    private var routine: RoutineItem {
        hub.routines[botId]?.first(where: { $0.id == routineId }) ?? fallbackRoutine
    }

    var body: some View {
        let rt = routine
        let running = rt.running ?? false
        let bot = hub.bot(for: botId)
        let botIdx = hub.botIndex(for: botId)
        let modelInfo = resolveRoutineModel(botId: botId, bot: bot, botIndex: botIdx, routine: rt, hub: hub, palette: p)
        let statusDisplay = routineStatusDisplay(rt, hub: hub, p: p)
        let deviceNames = buildDeviceNamesMap(from: hub)
        let trig = routineTriggerSummary(rt, hub: hub)
        let timingText = routineTimingSummary(rt, hub: hub)
        let tzLabel = (rt.timezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let devLabel = targetDeviceDisplay(rt.targetDevice, deviceNames: deviceNames)
        let envLabel = (rt.envRefs ?? []).isEmpty ? "" : hub.t("envRefsCount", ["n": (rt.envRefs ?? []).count])
        let meta = [trig, tzLabel, devLabel, envLabel, timingText].filter { !$0.isEmpty }.joined(separator: " · ")
        let lastErr = routineLastErrorText(rt, hub: hub)
        let isActiveErr = !running && rt.isErrorActive
        let isAckedErr = !running && rt.isErrorAcked
        let latestTaskId = rt.latestTaskId

        HubSheetScaffold(
            title: rt.name ?? rt.id,
            closeTitle: hub.t("close"),
            onClose: { dismiss() }
        ) {
            Form {
                if !localErr.isEmpty {
                    Section { StatusText(text: localErr) }
                }

                Section {
                    HStack(spacing: 8) {
                        if let st = statusDisplay {
                            StatusIndicator(text: st.text, color: st.color, showDot: st.showDot)
                        } else {
                            Text(hub.t("rtEnabled")).font(AppFont.font(.secondary)).foregroundStyle(p.text2)
                        }
                        Spacer(minLength: 8)
                        Toggle(
                            "",
                            isOn: Binding(
                                get: { rt.enabled ?? false },
                                set: { v in
                                    feedbackSeq += 1
                                    Task {
                                        do {
                                            try await hub.updateRoutine(botId, rt.id, ["enabled": v])
                                            localErr = ""
                                        } catch {
                                            localErr = errText(error, hub.t("rtStatusUpdateFailed"))
                                        }
                                    }
                                }
                            )
                        )
                        .labelsHidden()
                        .toggleStyle(.switch)
                        .tint(p.sageInk)
                        .controlSize(platformSwitchControlSize)
                        .accessibilityLabel(rt.name ?? rt.id)
                    }

                    if !meta.isEmpty {
                        Text(meta)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    FlowLayout(spacing: 8) {
                        Button {
                            feedbackSeq += 1
                            localErr = ""
                            Task {
                                do { try await hub.runRoutine(botId, rt.id) }
                                catch { localErr = errText(error, hub.t("rtRunFailed")) }
                            }
                        } label: {
                            HubLoadingLabel(loading: running) {
                                Text(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow"))
                            }
                            .hubProminentForeground(disabled: running)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .controlSize(platformControlSize)
                        .disabled(running)

                        Button(hub.t("edit")) {
                            showEditor = true
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)

                        if let tid = latestTaskId {
                            Button(hub.t("rtViewLatestRun")) {
                                onOpenTask(tid, rt.name ?? rt.id)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                }

                Section {
                    HarnessModelFieldRow(
                        title: hub.t("statModel"),
                        harness: $modelHarness,
                        model: $modelName,
                        placeholder: modelInfo.explicitHarness.isEmpty ? hub.t("rtModelPh") : hub.t("rtModelHarnessPh"),
                        allowFollowParent: true,
                        followParentLabel: modelInfo.followParentLabel,
                        followParentSub: modelInfo.followParentSub,
                        accentColor: modelInfo.botAccent,
                        onChanged: { nextH, nextM in
                            localErr = ""
                            Task {
                                do {
                                    try await hub.updateRoutine(botId, rt.id, ["harness": nextH, "model": nextM])
                                } catch {
                                    localErr = errText(error, hub.t("rtSaveFailed"))
                                    syncModelDraft(from: routine)
                                }
                            }
                        },
                        onError: { localErr = $0 }
                    )
                } header: {
                    Text(hub.t("statModel"))
                }

                if !lastErr.isEmpty || isActiveErr || isAckedErr {
                    Section {
                        if !lastErr.isEmpty {
                            Text(lastErr)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(isActiveErr ? p.danger : p.mute)
                                .textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        if isActiveErr {
                            Button(hub.t("rtAckError")) {
                                feedbackSeq += 1
                                localErr = ""
                                Task {
                                    do { try await hub.ackRoutineError(botId, rt.id) }
                                    catch { localErr = errText(error, hub.t("opFailed")) }
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        } else if isAckedErr {
                            Button(hub.t("rtUnackError")) {
                                feedbackSeq += 1
                                localErr = ""
                                Task {
                                    do { try await hub.ackRoutineError(botId, rt.id, clear: true) }
                                    catch { localErr = errText(error, hub.t("opFailed")) }
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    } header: {
                        Text(hub.t("rtStatusError"))
                    }
                }

                if rt.webhookTrigger == true, let path = rt.webhookPath, !path.isEmpty {
                    Section {
                        Button(hub.t("rtCopyWebhook"), systemImage: "doc.on.doc") {
                            var base = hub.baseURL
                            if base.hasSuffix("/") { base.removeLast() }
                            copyToClipboard(base + path)
                            onCopiedWebhook()
                            error = ""
                            saved = hub.t("rtWebhookCopied")
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    } header: {
                        Text(hub.t("rtWebhookTag"))
                    }
                }

                Section {
                    if !runsErr.isEmpty {
                        StatusText(text: runsErr)
                    }
                    if loadingRuns && runs.isEmpty {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                        }
                    } else if runs.isEmpty {
                        Text(hub.t("rtRunsEmpty"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    } else {
                        ForEach(runs) { run in
                            runRow(run, routineName: rt.name ?? rt.id)
                        }
                    }
                } header: {
                    HStack {
                        Text(hub.t("rtRunsTitle"))
                        Spacer()
                        Button {
                            Task { await reloadRuns() }
                        } label: {
                            Image(systemName: "arrow.clockwise").hubTouchTarget()
                        }
                        .buttonStyle(.borderless)
                        .disabled(loadingRuns)
                        .accessibilityLabel(hub.t("refresh"))
                        .help(hub.t("refresh"))
                    }
                    .textCase(nil)
                }

                Section {
                    Button(hub.t("delete"), systemImage: "trash", role: .destructive) {
                        let name = rt.name ?? rt.id
                        dismiss()
                        confirm = ConfirmItem(
                            title: hub.t("rtDeleteTitle", ["name": name]),
                            message: hub.t("rtDeleteDesc")
                        ) {
                            do { try await hub.deleteRoutine(botId, rt.id) }
                            catch { self.error = errText(error, hub.t("opFailed")) }
                        }
                    }
                    .foregroundStyle(p.danger)
                }
            }
            .hubForm()
        }
        .sheet(isPresented: $showEditor) {
            RoutineEditor(botId: botId, routine: routine, allowBotSelection: false)
                .hubSheetFrame(width: 520, height: 640)
        }
        .onAppear {
            syncModelDraft(from: rt)
        }
        .onChange(of: rt.harness) { _, _ in syncModelDraft(from: routine) }
        .onChange(of: rt.model) { _, _ in syncModelDraft(from: routine) }
        .task(id: "\(botId)-\(routineId)") {
            await reloadRuns()
        }
        .sensoryFeedback(.selection, trigger: feedbackSeq)
    }

    private func syncModelDraft(from rt: RoutineItem) {
        modelHarness = (rt.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        modelName = (rt.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func triggerLabel(_ t: String?) -> String {
        switch (t ?? "").lowercased() {
        case "manual": return hub.t("rtTriggerManual")
        case "webhook": return hub.t("rtTriggerWebhook")
        default: return hub.t("rtTriggerSchedule")
        }
    }

    private func runStatusDisplay(_ s: String?) -> (text: String, color: Color, showDot: Bool) {
        switch s {
        case "ok": return (hub.t("rtStatusOk"), p.sageInk, true)
        case "silent": return (hub.t("rtStatusSilent"), p.mute, false)
        case "skipped": return (hub.t("rtStatusSkipped"), p.mute, false)
        case "error": return (hub.t("rtStatusError"), p.danger, true)
        default: return (s ?? "", p.mute, false)
        }
    }

    private func runRow(_ run: RoutineRun, routineName: String) -> some View {
        let status = runStatusDisplay(run.status)
        let stamp = fastFormatStamp(run.startedAt ?? run.finishedAt)
        let dur = formatDurationMs(run.durationMs)
        let cost = (run.costUsd ?? 0) > 0 ? String(format: "$%.4f", run.costUsd!) : ""
        let meta = [triggerLabel(run.trigger), harnessDisplayLabel(run.harness, from: hub), run.model ?? "", dur, cost, stamp]
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
        let outText = (run.output ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let errTxt = (run.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let canOpenTask = run.id.hasPrefix("tsk_")

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if !status.text.isEmpty {
                    StatusIndicator(text: status.text, color: status.color, showDot: status.showDot)
                }
                Spacer(minLength: 4)
                if canOpenTask {
                    Button(hub.t("rtOpenTask")) {
                        onOpenTask(run.id, routineName)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
            if !meta.isEmpty {
                Text(meta)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            if !errTxt.isEmpty {
                Text(errTxt)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
                    .textSelection(.enabled)
            }
            if !outText.isEmpty {
                Text(outText)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .lineLimit(4)
                    .textSelection(.enabled)
            }
        }
        .padding(.vertical, 2)
    }

    private func reloadRuns() async {
        loadingRuns = true
        defer { loadingRuns = false }
        do {
            runs = try await hub.fetchRoutineRuns(botId, routineId, limit: 20)
            runsErr = ""
        } catch {
            runsErr = errText(error, hub.t("connFailed"))
        }
    }
}
