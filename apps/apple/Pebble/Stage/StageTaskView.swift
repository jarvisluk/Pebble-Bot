import SwiftUI

struct StageTaskView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var botId: String
    var taskId: String
    var inWideStage: Bool = false

    private enum WorktreeConfirmAction: String, Identifiable {
        case land
        case rollback
        var id: String { rawValue }
    }

    @State private var fallbackTask: BotTask?
    @State private var commands: [SlashCommandItem] = []
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var cancelling = false
    @State private var resolvingTakeover = false
    @State private var diff: TaskDiffResult?
    @State private var diffLoading = false
    @State private var diffErr = ""
    @State private var landConflictFiles: [String] = []
    @State private var landConflictBranch: String? = nil
    @State private var rollingBack = false
    @State private var landing = false
    @State private var landMsg = ""
    @State private var patchOpen = false
    @State private var inspectorOpen = false
    @State private var mainWorktreeConfirm: WorktreeConfirmAction?
    @State private var inspectorWorktreeConfirm: WorktreeConfirmAction?
    @State private var landRemoveWorktree = true
    @State private var rollbackRemoveWorktree = false
    @State private var expandedSteps: Set<String> = []
    @State private var previewMedia: MessageMedia?
    @State private var copiedId: String?
    @State private var openSettingsTrigger = 0
    @State private var err = ""
    @State private var stageDropTargeted = false
    @State private var awayFromBottom = false
    @State private var jumpToBottomSeq = 0
    @State private var scrollCtl = HubChatScrollController()
    @State private var visibleItemLimit = ChatTimelineWindow.initialLimit
    @State private var prependAnchor: HubScrollPrependAnchor? = nil
    @State private var isExpandingHistory = false
    @State private var expandResetTask: Task<Void, Never>?
    @State private var feedbackCount = 0
    @State private var copyFeedbackCount = 0
    @ScaledMetric(relativeTo: .caption) private var gitStatusColWidth: CGFloat = 24

    private var botIndex: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { botIndex >= 0 ? hub.bots[botIndex] : nil }
    private var parentPal: (accent: Color, text: Color, soft: Color) {
        p.bot(botId, max(0, botIndex), custom: bot?.color)
    }

    private var task: BotTask? {
        hub.tasks[botId]?.first(where: { $0.id == taskId }) ?? fallbackTask
    }

    private func expandEarlierItems(totalCount: Int, contentHeight: Double, normalizedY: Double) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleItemLimit, totalCount: totalCount)
        guard nextLimit > visibleItemLimit else { return }
        isExpandingHistory = true
        prependAnchor = HubScrollPrependAnchor(
            seq: (prependAnchor?.seq ?? 0) + 1,
            prevContentHeight: contentHeight,
            prevNormalizedY: normalizedY
        )
        visibleItemLimit = nextLimit
        expandResetTask?.cancel()
        let targetTask = taskId
        expandResetTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, taskId == targetTask else { return }
            isExpandingHistory = false
        }
    }

    private func expandEarlierItemsLegacy(totalCount: Int, anchorId: String, proxy: ScrollViewProxy) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleItemLimit, totalCount: totalCount)
        guard nextLimit > visibleItemLimit, !isExpandingHistory else { return }
        isExpandingHistory = true
        visibleItemLimit = nextLimit
        expandResetTask?.cancel()
        let targetTask = taskId
        expandResetTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, taskId == targetTask else { return }
            proxy.scrollTo(anchorId, anchor: .top)
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, taskId == targetTask else { return }
            isExpandingHistory = false
        }
    }

    private var avatarSeed: String {
        if let t = task { return subBotAvatarSeed(t) }
        return taskId
    }

    private var parentColorHex: String {
        parentBotColorHex(botId, bots: hub.bots)
    }

    private var subPal: (accent: Color, text: Color, soft: Color) {
        let idx = hub.bots.firstIndex(where: { $0.id == botId }) ?? -1
        let custom = idx >= 0 ? hub.bots[idx].color : nil
        return p.bot(botId, idx, custom: custom)
    }

    private var runtimeOverride: ChatRuntimeOverride? {
        guard let t = task else { return nil }
        let explicitModel = (t.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let inheritedModel = explicitModel.isEmpty ? (bot?.model ?? "") : explicitModel
        return ChatRuntimeOverride(
            id: t.id,
            harness: (t.harness ?? "").isEmpty ? bot?.harness : t.harness,
            model: inheritedModel,
            modelInherited: explicitModel.isEmpty,
            permissionMode: (t.permissionMode ?? "").isEmpty ? bot?.permissionMode : t.permissionMode
        )
    }

    private var matchingApproval: PendingApproval? {
        hub.approvals.first { $0.taskId == taskId }
    }

    private var matchingQuestion: PendingQuestion? {
        hub.questions.first { $0.taskId == taskId }
    }

    private var matchingSecret: PendingSecretRequest? {
        hub.secrets.first { $0.taskId == taskId }
    }

    private var matchingTakeover: TakeoverRequest? {
        if let exact = hub.takeovers.first(where: { $0.taskId == taskId }) {
            return exact
        }
        if task?.status == "waiting_takeover" {
            return hub.takeovers.first(where: { $0.botId == botId })
        }
        return nil
    }

    private var hasWorktreeInfo: Bool {
        guard let t = task else { return false }
        let hasPath = !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasCp = !(t.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return hasPath || hasCp
    }

    private var canLand: Bool {
        guard let t = task else { return false }
        let ready = t.status == "waiting" || t.status == "completed" || t.status == "paused_quota"
        let hasWt = t.isolation == "worktree"
            && !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return ready && hasWt
    }

    private var canRollback: Bool {
        guard let t = task, !t.isActive else { return false }
        let hasCp = !(diff?.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !(t.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasWt = t.isolation == "worktree"
            && !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return hasCp || hasWt
    }

    private var worktreeRefreshKey: String {
        let base = task?.baseRef ?? ""
        let cp = task?.checkpointRef ?? ""
        let wt = task?.worktreePath ?? ""
        return "\(base)|\(cp)|\(wt)"
    }

    private struct StepEntry: Identifiable {
        let id: String
        let toolName: String?
        let text: String
        let createdAt: String?
    }

    private enum StreamItem: Identifiable {
        case user(id: String, text: String, media: [MessageMedia], createdAt: String?, delegated: Bool, steered: Bool, botReadAt: String)
        case assistant(id: String, text: String, media: [MessageMedia], createdAt: String?)
        case steps(id: String, tools: [String], entries: [StepEntry], createdAt: String?)
        case error(id: String, text: String, createdAt: String?)

        var id: String {
            switch self {
            case let .user(id, _, _, _, _, _, _): return id
            case let .assistant(id, _, _, _): return id
            case let .steps(id, _, _, _): return id
            case let .error(id, _, _): return id
            }
        }

        var createdAt: String? {
            switch self {
            case let .user(_, _, _, ts, _, _, _): return ts
            case let .assistant(_, _, _, ts): return ts
            case let .steps(_, _, _, ts): return ts
            case let .error(_, _, ts): return ts
            }
        }
    }

    private var streamItems: [StreamItem] {
        guard let t = task else { return [] }
        let events = hub.taskLiveChannel(taskId).events
        var items: [StreamItem] = []
        var pendingSteps: [StepEntry] = []
        var hasAssistantMsg = false

        func flushSteps() {
            guard !pendingSteps.isEmpty else { return }
            let tools = pendingSteps.compactMap(\.toolName)
            let gid = "steps_\(pendingSteps.first!.id)"
            items.append(.steps(id: gid, tools: tools, entries: pendingSteps, createdAt: pendingSteps.first?.createdAt))
            pendingSteps = []
        }

        let trimmedPrompt = t.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let firstMsg = events.first(where: { $0.eventType == "message" })
        let firstIsDupPrompt: Bool = {
            guard let fm = firstMsg else { return false }
            let role = eventField(fm.payload, "role") ?? ""
            let txt = (eventField(fm.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return role == "user" && txt == trimmedPrompt
        }()

        if !trimmedPrompt.isEmpty && !firstIsDupPrompt {
            items.append(.user(id: "prompt_\(t.id)", text: trimmedPrompt, media: [], createdAt: t.createdAt, delegated: true, steered: false, botReadAt: ""))
        }

        for ev in events {
            if ev.eventType == "chunk" { continue }
            if ev.eventType == "message" {
                flushSteps()
                let role = eventField(ev.payload, "role") ?? "assistant"
                let txt = (eventField(ev.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let media = parseEventMedia(ev.payload)
                guard !txt.isEmpty || !media.isEmpty else { continue }
                if role == "user" {
                    let isSteered = (eventField(ev.payload, "intent") ?? "") == "steer"
                    let readAt = (eventField(ev.payload, "botReadAt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    items.append(.user(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt, delegated: false, steered: isSteered, botReadAt: readAt))
                } else {
                    hasAssistantMsg = true
                    items.append(.assistant(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt))
                }
                continue
            }
            if ev.eventType == "error" {
                flushSteps()
                let msg = eventField(ev.payload, "error") ?? hub.t("opFailed")
                items.append(.error(id: "err_\(ev.seq)", text: msg, createdAt: ev.createdAt))
                continue
            }
            let (txt, toolName) = formatStep(ev)
            pendingSteps.append(StepEntry(id: "\(ev.seq)", toolName: toolName, text: txt, createdAt: ev.createdAt))
        }

        flushSteps()

        if !hasAssistantMsg, let out = t.output?.trimmingCharacters(in: .whitespacesAndNewlines), !out.isEmpty {
            items.append(.assistant(id: "out_\(t.id)", text: out, media: [], createdAt: t.finishedAt ?? t.startedAt))
        }

        return items
    }

    private func visibleStampTexts(items: [StreamItem], startIdx: Int) -> [String?] {
        guard startIdx < items.count else { return [] }
        var prevDate: Date? = nil
        if startIdx > 0 {
            for i in stride(from: startIdx - 1, through: 0, by: -1) {
                if let iso = items[i].createdAt, let d = parseISO(iso) {
                    prevDate = d
                    break
                }
            }
        }
        var stamps: [String?] = []
        stamps.reserveCapacity(items.count - startIdx)
        for idx in startIdx..<items.count {
            guard let curISO = items[idx].createdAt, let curDate = parseISO(curISO) else {
                stamps.append(nil)
                continue
            }
            let show: Bool
            if idx == 0 || prevDate == nil {
                show = true
            } else if let prevDate {
                show = curDate.timeIntervalSince(prevDate) > 300
            } else {
                show = false
            }
            prevDate = curDate
            if show {
                let lbl = formatStamp(curISO)
                stamps.append(lbl.isEmpty ? nil : lbl)
            } else {
                stamps.append(nil)
            }
        }
        return stamps
    }

    var body: some View {
        let t = task
        let running = t.map { isSubBotRunning($0.status) } ?? false
        let cardFill = inWideStage ? p.s1 : p.card
        let displayName = t.map { subBotLabel($0) } ?? taskId
        let liveTool = running ? hub.taskLiveChannel(taskId).activeTool : ""
        let diffCount = diff?.files.count ?? 0
        let items = streamItems

        VStack(spacing: 0) {
            let identityView = HStack(spacing: 10) {
                BotAvatar(id: avatarSeed, size: 28, color: parentColorHex, busy: running, subBot: true)

                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(displayName)
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)

                        if let t {
                            let vis = taskStatusVisual(t.status, palette: p)
                            Tag(text: taskStatusText(t.status, hub: hub), bg: vis.bg, fg: vis.fg)
                                .fixedSize(horizontal: true, vertical: false)
                        }
                    }

                    if let t {
                        let routing = taskRoutingDisplay(for: t.placement, nodes: hub.nodes, hub: hub)
                        let dev = taskDeviceLabel(t.deviceId, nodes: hub.nodes)
                        let subtitle = !liveTool.isEmpty
                            ? hub.t("taskRunningTool", ["tool": liveTool])
                            : [t.role ?? taskKindText(t.kind, hub: hub), t.model ?? t.harness, routing?.isSplit == true ? nil : dev]
                                .compactMap { $0 }
                                .filter { !$0.isEmpty }
                                .joined(separator: " · ")
                        if !subtitle.isEmpty {
                            Text(subtitle)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(!liveTool.isEmpty ? p.busy : p.mute)
                                .lineLimit(1)
                        }
                        if let routing {
                            TaskRoutingInlineView(routing: routing)
                        }
                    }
                }
            }

            let actionPills = HStack(spacing: 6) {
                if let t {
                    if let rid = t.rippleId, !rid.isEmpty {
                        Button(hub.t("subBotOpenRipple")) {
                            feedbackCount += 1
                            router.openRipple(botId: botId, rippleId: rid)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                    }

                    if hasWorktreeInfo {
                        Button(diffCount > 0 ? hub.t("subBotChangesCount", ["n": diffCount]) : hub.t("subBotChangesBtn")) {
                            feedbackCount += 1
                            inspectorOpen = true
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                    }

                    if canLand {
                        Button(hub.t("taskLandBtn")) {
                            feedbackCount += 1
                            landRemoveWorktree = true
                            mainWorktreeConfirm = .land
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(subPal.accent)
                        .hubProminentForeground(disabled: landing, activeForeground: subPal.text)
                        .controlSize(platformControlSize)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .disabled(landing)
                    }

                    if t.isActive && t.status != "waiting" {
                        Button(hub.t("taskCancelBtn"), role: .destructive) {
                            feedbackCount += 1
                            cancelCurrentTask()
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .disabled(cancelling)
                    }
                }
            }

            let detailsBtn = Button {
                feedbackCount += 1
                inspectorOpen = true
            } label: {
                Image(systemName: "info.circle")
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .fixedSize()
            .accessibilityLabel(hub.t("subBotDetailsBtn"))
            .help(hub.t("subBotDetailsBtn"))

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    identityView
                    Spacer(minLength: 8)
                    if t != nil {
                        actionPills
                        detailsBtn
                    }
                }

                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 10) {
                        identityView
                        Spacer(minLength: 4)
                        if t != nil {
                            detailsBtn
                        }
                    }
                    if let t,
                       (t.rippleId?.isEmpty == false || hasWorktreeInfo || canLand || (t.isActive && t.status != "waiting")) {
                        ScrollView(.horizontal, showsIndicators: false) {
                            actionPills
                        }
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(p.page)
            .overlay(alignment: .bottom) {
                Rectangle().fill(p.s2).frame(height: 0.5)
            }
            .zIndex(1)

            ScrollViewReader { proxy in
                let startIdx = ChatTimelineWindow.sliceStartIndex(totalCount: items.count, visibleLimit: visibleItemLimit)
                let visibleItems = startIdx > 0 ? Array(items[startIdx...]) : items
                let hasHiddenEarlier = startIdx > 0
                ScrollView(.vertical) {
                    ChatThreadColumnLayout(
                        maxContentWidth: 760,
                        horizontalPadding: 16,
                        verticalPadding: 16
                    ) {
                        VStack(alignment: .leading, spacing: 16) {
                        worktreeFeedbackBanner(inForm: false)
                        if hasHiddenEarlier {
                            HStack {
                                Spacer(minLength: 0)
                                ProgressView()
                                    .controlSize(platformInlineProgressControlSize)
                                    .padding(.vertical, 6)
                                Spacer(minLength: 0)
                            }
                            .onAppear {
                                if #unavailable(iOS 18.0, macOS 15.0), !scrollCtl.isPinnedToBottom, let firstId = visibleItems.first?.id {
                                    expandEarlierItemsLegacy(totalCount: items.count, anchorId: firstId, proxy: proxy)
                                }
                            }
                        }

                        let subBotLiveIdx: Int = running
                            ? findSubBotLiveInsertIndex(
                                count: items.count,
                                isUserAt: { if case .user = items[$0] { return true }; return false },
                                isRunContentAt: { if case .steps = items[$0] { return true }; return false },
                                isBarrierAt: {
                                    switch items[$0] {
                                    case .assistant, .error: return true
                                    case .user, .steps: return false
                                    }
                                }
                            )
                            : items.count

                        let visibleStamps = visibleStampTexts(items: items, startIdx: startIdx)
                        ForEach(Array(visibleItems.enumerated()), id: \.element.id) { offset, item in
                            let idx = startIdx + offset
                            if running && idx == subBotLiveIdx {
                                SubBotLiveStatusView(
                                    taskId: taskId,
                                    avatarSeed: avatarSeed,
                                    parentColorHex: parentColorHex,
                                    scrollCtl: scrollCtl
                                )
                            }
                            if let stamp = visibleStamps[offset] {
                                Text(stamp)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .padding(.horizontal, 10)
                                    .padding(.vertical, 3)
                                    .background(cardFill, in: Capsule())
                                    .frame(maxWidth: .infinity)
                            }

                            switch item {
                            case let .user(_, text, media, createdAt, delegated, steered, botReadAt):
                                let userImages = media.filter(\.isImage)
                                let userFiles = media.filter { !$0.isImage }
                                let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                let showBox = hasText || !userFiles.isEmpty
                                let linkInk = p.botCollab(botId, max(0, botIndex), custom: bot?.color).ink
                                let clock = formatShortTime(createdAt)
                                let who = delegated ? hub.t("subBotRoleDelegated") : hub.t("subBotYou")
                                let isBotRead = !botReadAt.isEmpty
                                VStack(alignment: .leading, spacing: 6) {
                                    if !userImages.isEmpty {
                                        UserImageThumbStrip(
                                            images: userImages,
                                            alignment: .leading,
                                            onPreviewMedia: { previewMedia = $0 }
                                        )
                                    }

                                    if showBox {
                                        VStack(alignment: .leading, spacing: 6) {
                                            HStack(spacing: 6) {
                                                Text(who)
                                                    .font(AppFont.font(.caption, weight: .semibold))
                                                    .foregroundStyle(p.text2)
                                                if !delegated {
                                                    let readLabelKey = isBotRead ? "queueSteerRead" : (steered ? "queueSteerUnread" : "msgBotUnread")
                                                    HStack(spacing: 3) {
                                                        if isBotRead {
                                                            Image(systemName: "checkmark")
                                                                .font(AppFont.font(.caption, weight: .medium))
                                                                .foregroundStyle(p.mute)
                                                                .accessibilityHidden(true)
                                                        }
                                                        Text(hub.t(readLabelKey))
                                                            .font(AppFont.font(.caption))
                                                            .foregroundStyle(p.mute)
                                                    }
                                                }
                                                Spacer(minLength: 8)
                                                if !clock.isEmpty {
                                                    Text(clock)
                                                        .font(AppFont.font(.caption))
                                                        .foregroundStyle(p.mute)
                                                }
                                            }

                                            if hasText {
                                                if !userImages.isEmpty {
                                                    UserMessageInlineText(
                                                        text: text,
                                                        images: userImages,
                                                        linkColor: linkInk,
                                                        onPreviewMedia: { previewMedia = $0 }
                                                    )
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                                } else {
                                                    Text(text)
                                                        .font(AppFont.font(.body))
                                                        .foregroundStyle(p.text)
                                                        .textSelection(.enabled)
                                                        .frame(maxWidth: .infinity, alignment: .leading)
                                                }
                                            }

                                            if !userFiles.isEmpty {
                                                MessageMediaGrid(media: userFiles, hideImages: true, onPreviewMedia: { previewMedia = $0 })
                                            }
                                        }
                                        .padding(12)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    } else {
                                        Text(clock.isEmpty ? who : "\(who) · \(clock)")
                                            .font(AppFont.font(.caption))
                                            .foregroundStyle(p.mute)
                                    }
                                }

                            case let .steps(gid, tools, entries, _):
                                let uniqTools: [String] = {
                                    var seen: Set<String> = []
                                    var out: [String] = []
                                    out.reserveCapacity(tools.count)
                                    for tool in tools where seen.insert(tool).inserted {
                                        out.append(tool)
                                    }
                                    return out
                                }()
                                let summary = !uniqTools.isEmpty
                                    ? hub.t("subBotToolsSummary", [
                                        "n": tools.count,
                                        "preview": uniqTools.prefix(3).joined(separator: ", "),
                                    ])
                                    : hub.t("subBotStepsSummary", ["n": entries.count])
                                DisclosureGroup(
                                    isExpanded: Binding(
                                        get: { expandedSteps.contains(gid) },
                                        set: { open in
                                            if open { expandedSteps.insert(gid) } else { expandedSteps.remove(gid) }
                                        }
                                    )
                                ) {
                                    VStack(alignment: .leading, spacing: 6) {
                                        ForEach(entries) { entry in
                                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                                Text(entry.text)
                                                    .font(AppFont.font(.caption))
                                                    .foregroundStyle(p.text2)
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                                if let ts = entry.createdAt, !ts.isEmpty {
                                                    Text(formatShortTime(ts))
                                                        .font(AppFont.font(.caption, design: .monospaced))
                                                        .foregroundStyle(p.mute)
                                                }
                                            }
                                        }
                                    }
                                    .padding(.leading, 10)
                                    .padding(.top, 6)
                                    .overlay(alignment: .leading) {
                                        Rectangle()
                                            .fill(p.s2)
                                            .frame(width: 2)
                                            .padding(.top, 6)
                                    }
                                } label: {
                                    Text(summary)
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                                        .contentShape(Rectangle())
                                }
                                .tint(p.mute)
                                .sensoryFeedback(.selection, trigger: expandedSteps)

                            case let .assistant(aid, text, media, createdAt):
                                VStack(alignment: .leading, spacing: 8) {
                                    if !text.isEmpty {
                                        MarkdownText(text: text)
                                            .environment(\.markdownMessageContext, MarkdownMessageContext(role: "assistant", taskId: taskId))
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                            .environment(\.runCodeBlock, hub.supports("stage.terminal") ? RunCodeBlockHandler(id: "task:\(botId):\(taskId)") { code in
                                                Task {
                                                    do {
                                                        let term = try await hub.runScriptInTerminal(botId: botId, command: code, taskId: taskId)
                                                        let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                                                        router.openStage(botId: botId, tab: tab, replaceNew: false)
                                                    } catch {
                                                        hub.showToast(errText(error, hub.t("terminalCreateFailed")))
                                                    }
                                                }
                                            } : nil)
                                    }

                                    if !media.isEmpty {
                                        MessageMediaGrid(media: media, onPreviewMedia: { previewMedia = $0 })
                                    }

                                    let clock = formatShortTime(createdAt)
                                    if !clock.isEmpty || !text.isEmpty {
                                        HStack(spacing: 10) {
                                            if !clock.isEmpty {
                                                Text(clock)
                                                    .font(AppFont.font(.caption))
                                                    .foregroundStyle(p.mute)
                                            }
                                            if !text.isEmpty {
                                                Button {
                                                    copyToClipboard(text)
                                                    copiedId = aid
                                                    copyFeedbackCount += 1
                                                    Task {
                                                        try? await Task.sleep(nanoseconds: 1_200_000_000)
                                                        if copiedId == aid { copiedId = nil }
                                                    }
                                                } label: {
                                                    Text(copiedId == aid ? hub.t("copied") : hub.t("copy"))
                                                        .font(AppFont.font(.caption))
                                                        .foregroundStyle(p.mute)
                                                        .hubTouchTarget()
                                                }
                                                .buttonStyle(.borderless)
                                            }
                                        }
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)

                            case let .error(_, text, _):
                                StatusText(text: text)
                            }
                        }

                        if running && subBotLiveIdx >= items.count {
                            SubBotLiveStatusView(
                                taskId: taskId,
                                avatarSeed: avatarSeed,
                                parentColorHex: parentColorHex,
                                scrollCtl: scrollCtl
                            )
                        }

                        if let apr = matchingApproval {
                            ApprovalCardView(approval: apr, pal: parentPal)
                        }

                        if let q = matchingQuestion {
                            QuestionCardView(question: q, pal: parentPal)
                        }

                        if let sec = matchingSecret {
                            HStack {
                                SecretRequestCardView(request: sec, showTaskOrigin: false)
                                Spacer(minLength: 0)
                            }
                        }

                        if let to = matchingTakeover {
                            takeoverActionCard(to)
                        }

                        if let t, t.status == "paused_quota" {
                            VStack(alignment: .leading, spacing: 8) {
                                Text((t.error ?? "").isEmpty ? hub.t("subBotQuotaPausedHint") : t.error!)
                                    .font(AppFont.font(.secondary, weight: .medium))
                                    .foregroundStyle(p.pinkInk)
                                Button(hub.t("subBotSwitchModelBtn")) {
                                    feedbackCount += 1
                                    openSettingsTrigger += 1
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(subPal.accent)
                                .hubProminentForeground(activeForeground: subPal.text)
                                .controlSize(platformControlSize)
                            }
                            .padding(12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(p.pink, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                        } else if let t, let e = t.error, !e.isEmpty,
                                  !items.contains(where: { if case let .error(_, txt, _) = $0 { return txt == e } else { return false } }) {
                            StatusText(text: e)
                        }

                        QueuedTrayView(
                            items: t?.queuedItems ?? [],
                            queuedCount: t?.queued ?? 0,
                            queueHeld: t?.queueHeld == true,
                            running: running,
                            supportsSteer: t?.supportsSteer == true,
                            accent: subPal.accent,
                            accentText: subPal.text,
                            soft: subPal.soft,
                            inSidebar: inWideStage,
                            subBotStyle: true,
                            onResume: {
                                let updated = try await hub.resumeTaskQueue(taskId)
                                fallbackTask = updated
                                await refreshEventsIncremental()
                            },
                            onSteerItem: { itemId in
                                let updated = try await hub.steerTaskQueueItem(taskId, itemId: itemId)
                                fallbackTask = updated
                                await refreshEventsIncremental()
                            },
                            onEditItem: { itemId, text in
                                let updated = try await hub.updateTaskQueueItem(taskId, itemId: itemId, text: text)
                                fallbackTask = updated
                            },
                            onDeleteItem: { itemId in
                                let updated = try await hub.deleteTaskQueueItem(taskId, itemId: itemId)
                                fallbackTask = updated
                            },
                            errText: $err
                        )

                        Color.clear.frame(height: 1).id("__subchat_bottom__")
                        }
                    }
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .hubChatScrollAnchor()
                .scrollDismissesKeyboard(.interactively)
                .hubDismissKeyboardOnTap()
                .hubSmoothScrollToBottom(
                    trigger: jumpToBottomSeq,
                    controller: scrollCtl,
                    prependAnchor: prependAnchor,
                    reduceMotion: reduceMotion,
                    bottomId: "__subchat_bottom__",
                    fallbackProxy: proxy
                )
                .hubChatScrollObserver(
                    onPinChanged: { pinned in
                        if !scrollCtl.isJumpingToLatest && !isExpandingHistory {
                            scrollCtl.isPinnedToBottom = pinned
                            if pinned && awayFromBottom {
                                withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) {
                                    awayFromBottom = false
                                }
                            }
                        }
                    },
                    onContentHeightChanged: {
                        if !isExpandingHistory && ChatSearchLogic.shouldAutoFollow(
                            isPinned: scrollCtl.isPinnedToBottom,
                            isJumpingToLatest: scrollCtl.isJumpingToLatest,
                            isUserScrolling: scrollCtl.isUserScrolling,
                            force: false
                        ) {
                            scrollCtl.scrollToEdge(.bottom, animated: false)
                        }
                    },
                    onScrollZoneChanged: { zone in
                        guard !scrollCtl.isJumpingToLatest else { return }
                        let next = ChatSearchLogic.nextAwayFromBottom(current: awayFromBottom, zone: zone)
                        if next != awayFromBottom {
                            withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) {
                                awayFromBottom = next
                            }
                        }
                    },
                    onUserScrollStart: {
                        scrollCtl.cancelAutoScroll()
                        if scrollCtl.isJumpingToLatest {
                            scrollCtl.cancelJumpToLatest()
                        }
                    },
                    onUserScrollStateChanged: { active in
                        scrollCtl.isUserScrolling = active
                        if active {
                            scrollCtl.cancelAutoScroll()
                        }
                    },
                    onNearTop: { contentHeight, normalizedY in
                        guard hasHiddenEarlier, !scrollCtl.isPinnedToBottom, !scrollCtl.isJumpingToLatest, !isExpandingHistory else { return }
                        expandEarlierItems(totalCount: items.count, contentHeight: contentHeight, normalizedY: normalizedY)
                    }
                )
                .overlay(alignment: .bottom) {
                    HStack(spacing: 0) {
                        Spacer(minLength: 0)
                        if awayFromBottom {
                            ChatJumpToLatestButton(newCount: 0) {
                                scrollCtl.jumpSettleTask?.cancel()
                                scrollCtl.isPinnedToBottom = true
                                scrollCtl.isUserScrolling = false
                                scrollCtl.isJumpingToLatest = true
                                withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) {
                                    awayFromBottom = false
                                }
                                jumpToBottomSeq += 1
                                scrollCtl.jumpSettleTask = Task { @MainActor in
                                    try? await Task.sleep(for: .milliseconds(reduceMotion ? 120 : 420))
                                    guard !Task.isCancelled else { return }
                                    scrollCtl.isJumpingToLatest = false
                                }
                            }
                            .transition(
                                reduceMotion
                                    ? .opacity
                                    : .opacity.combined(with: .scale(scale: 0.85)).combined(with: .move(edge: .bottom))
                            )
                        }
                    }
                    .frame(maxWidth: 760)
                    .padding(.horizontal, 16)
                    .padding(.bottom, 10)
                    .frame(maxWidth: .infinity)
                    .allowsHitTesting(awayFromBottom)
                }
                .onChange(of: items.count) { _, _ in
                    guard ChatSearchLogic.shouldAutoFollow(
                        isPinned: scrollCtl.isPinnedToBottom,
                        isJumpingToLatest: scrollCtl.isJumpingToLatest,
                        isUserScrolling: scrollCtl.isUserScrolling,
                        force: false
                    ) else { return }
                    scrollCtl.scrollToEdge(.bottom, animated: false)
                }
                .onChange(of: hub.taskLiveChannel(taskId).events.count) { _, _ in
                    guard ChatSearchLogic.shouldAutoFollow(
                        isPinned: scrollCtl.isPinnedToBottom,
                        isJumpingToLatest: scrollCtl.isJumpingToLatest,
                        isUserScrolling: scrollCtl.isUserScrolling,
                        force: false
                    ) else { return }
                    scrollCtl.scrollToEdge(.bottom, animated: false)
                }
                .onChange(of: liveTool) { _, _ in
                    if running && ChatSearchLogic.shouldAutoFollow(
                        isPinned: scrollCtl.isPinnedToBottom,
                        isJumpingToLatest: scrollCtl.isJumpingToLatest,
                        isUserScrolling: scrollCtl.isUserScrolling,
                        force: false
                    ) {
                        scrollCtl.scrollToEdge(.bottom, animated: false)
                    }
                }
                .onDisappear {
                    scrollCtl.cancelAllTasks()
                    expandResetTask?.cancel()
                    expandResetTask = nil
                    isExpandingHistory = false
                }
                .hubFloatingComposerBar(fadeColor: inWideStage ? p.card : p.page) {
                    let canCompose = t?.canAcceptMessages == true
                    let showErrBanner = !err.isEmpty
                    if showErrBanner || canCompose {
                        VStack(spacing: 6) {
                            if showErrBanner {
                                StatusText(text: err)
                                    .frame(maxWidth: ChatThreadMetrics.maxContentWidth, alignment: .leading)
                                    .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inWideStage))
                                    .padding(.top, 6)
                                    .padding(.bottom, canCompose ? 0 : 8)
                            }
                            if canCompose {
                                ChatComposerView(
                                    botId: botId,
                                    name: subBotComposerTargetName(t, fallback: hub.t("stageTaskTab")),
                                    isBusy: running,
                                    inDesktopSidebar: inWideStage,
                                    pal: subPal,
                                    commands: commands,
                                    pendingDrop: pendingDrop,
                                    sendErr: $err,
                                    runtimeOverride: runtimeOverride,
                                    draftKeyOverride: HubStore.taskDraftKey(taskId),
                                    placeholderOverride: subBotComposerPlaceholder(t, hub: hub),
                                    openSettingsTrigger: openSettingsTrigger,
                                    supportsSteerOverride: t?.supportsSteer == true,
                                    queuedCountOverride: t?.queued ?? 0,
                                    queueHeldOverride: t?.queueHeld == true,
                                    queuedItemsOverride: t?.queuedItems ?? [],
                                    onCustomSend: { text, mediaIds, mode in
                                        let updated = try await hub.sendToTask(taskId, message: text, mediaIds: mediaIds, mode: mode)
                                        fallbackTask = updated
                                        await refreshEventsIncremental()
                                    },
                                    onCustomStop: {
                                        let updated = try await hub.cancelTask(taskId)
                                        fallbackTask = updated
                                        await refreshEventsIncremental()
                                    },
                                    onCustomResumeQueue: {
                                        let updated = try await hub.resumeTaskQueue(taskId)
                                        fallbackTask = updated
                                        await refreshEventsIncremental()
                                    },
                                    onCustomSteerQueueItem: { itemId in
                                        let updated = try await hub.steerTaskQueueItem(taskId, itemId: itemId)
                                        fallbackTask = updated
                                        await refreshEventsIncremental()
                                    },
                                    onCustomEditQueueItem: { itemId, text in
                                        let updated = try await hub.updateTaskQueueItem(taskId, itemId: itemId, text: text)
                                        fallbackTask = updated
                                    },
                                    onCustomDeleteQueueItem: { itemId in
                                        let updated = try await hub.deleteTaskQueueItem(taskId, itemId: itemId)
                                        fallbackTask = updated
                                    },
                                    onCustomUpdateRuntime: { patch in
                                        let updated = try await hub.updateTask(taskId, patch)
                                        fallbackTask = updated
                                    },
                                    onWillSend: {
                                        scrollCtl.cancelJumpToLatest()
                                        scrollCtl.isPinnedToBottom = true
                                        scrollCtl.isUserScrolling = false
                                        awayFromBottom = false
                                    }
                                )
                            }
                        }
                        .frame(maxWidth: .infinity)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(inWideStage ? p.card : p.page)
        .hubDropAttachments(isTargeted: $stageDropTargeted) { urls in
            guard task?.canAcceptMessages == true else { return }
            let seq = (pendingDrop?.seq ?? 0) + 1
            pendingDrop = (seq, urls)
        }
        .overlay {
            if stageDropTargeted && (task?.canAcceptMessages == true) {
                Text(hub.t("dropFilesHint"))
                    .font(AppFont.font(.body, weight: .medium))
                    .foregroundStyle(subPal.accent)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .background(p.card, in: Capsule())
                    .overlay(Capsule().stroke(subPal.accent, lineWidth: 1.5))
                    .allowsHitTesting(false)
            }
        }
        .sheet(item: $mainWorktreeConfirm) { action in
            if let t = task {
                worktreeConfirmSheet(action: action, task: t) {
                    mainWorktreeConfirm = nil
                }
                .hubSheetFrame(width: 440, height: 280)
            }
        }
        .sheet(isPresented: $inspectorOpen) {
            if let t = task {
                inspectorSheet(t)
                    .hubSheetFrame(width: 560, height: 560)
            }
        }
        .sheet(item: $previewMedia) { media in
            MediaPreviewSheet(media: media)
        }
        .task(id: "\(botId)|\(taskId)") {
            let cached = hub.cachedCommands(for: botId)
            if !cached.isEmpty && commands != cached {
                commands = cached
            }
            await loadInspectorData()
            if let list = try? await hub.fetchCommands(botId), !Task.isCancelled, commands != list {
                commands = list
            }
        }
        .onChange(of: task?.status) { _, _ in
            Task {
                await refreshEventsIncremental()
                if hasWorktreeInfo && !(task.map { isSubBotRunning($0.status) } ?? false) {
                    await loadDiff()
                }
            }
        }
        .onChange(of: worktreeRefreshKey) { _, _ in
            Task {
                if hasWorktreeInfo {
                    await loadDiff()
                } else {
                    diff = nil
                }
            }
        }
        .onChange(of: hub.taskUnsequencedToolTick[taskId]) { _, _ in
            Task { await refreshEventsIncremental() }
        }
        .sensoryFeedback(.selection, trigger: feedbackCount)
        .sensoryFeedback(.success, trigger: copyFeedbackCount)
    }

    private func takeoverActionCard(_ to: TakeoverRequest) -> some View {
        let reasonText = (to.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let targetText = StageStateOps.resolveTakeoverTarget(takeover: to, task: task)
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text(hub.t("takeoverWaitingBadge"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .fixedSize()
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(p.busy.opacity(0.16), in: Capsule())
                if !targetText.isEmpty && targetText != "local" {
                    Text(targetText)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                Image(systemName: "hand.raised.fill")
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.busyInk)
                    .accessibilityHidden(true)
            }
            Text(reasonText.isEmpty ? hub.t("taskWaitingTakeoverTitle") : reasonText)
                .font(AppFont.font(.body))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)
            FlowLayout(spacing: 8) {
                Button(hub.t("taskOpenTakeover")) {
                    feedbackCount += 1
                    let target = StageStateOps.resolveTakeoverTarget(takeover: to, task: task)
                    router.openStage(botId: botId, tab: StageStateOps.desktopTab(target: target, title: hub.t("stageDesktopTab")))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)

                Button(hub.t("resumeAI")) {
                    guard !resolvingTakeover else { return }
                    feedbackCount += 1
                    resolvingTakeover = true
                    Task {
                        defer { resolvingTakeover = false }
                        try? await hub.resolveTakeover(to.id)
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: resolvingTakeover)
                .controlSize(platformControlSize)
                .disabled(resolvingTakeover)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(p.s2, lineWidth: 0.5)
        )
    }

    @ViewBuilder
    private func worktreeFeedbackBanner(inForm: Bool) -> some View {
        if !landConflictFiles.isEmpty {
            let content = VStack(alignment: .leading, spacing: 6) {
                Label(
                    hub.t("taskLandConflictTitle", ["n": landConflictFiles.count]),
                    systemImage: "exclamationmark.triangle.fill"
                )
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(inForm ? p.danger : p.pinkInk)

                if let br = landConflictBranch, !br.isEmpty {
                    Text("\(hub.t("taskWorktreeBranch")): \(br)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }

                if !diffErr.isEmpty {
                    Text(diffErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                VStack(alignment: .leading, spacing: 3) {
                    ForEach(landConflictFiles, id: \.self) { file in
                        Text(file)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            if inForm {
                content
            } else {
                content
                    .padding(12)
                    .background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        } else if !diffErr.isEmpty {
            StatusText(text: diffErr)
        }

        if !landMsg.isEmpty {
            if inForm {
                StatusText(text: landMsg, error: false)
            } else {
                Label(landMsg, systemImage: "checkmark.circle.fill")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.sageInk)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.sage, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
    }

    private func worktreeConfirmSheet(
        action: WorktreeConfirmAction,
        task t: BotTask,
        onDismiss: @escaping () -> Void
    ) -> some View {
        let displayName = subBotLabel(t)
        let isLand = action == .land
        let title = isLand
            ? hub.t("taskLandConfirmTitle", ["title": displayName])
            : hub.t("taskRollbackConfirmTitle", ["title": displayName])
        let desc = isLand ? hub.t("taskLandConfirmDesc") : hub.t("taskRollbackConfirmDesc")
        let actionLabel = isLand ? hub.t("taskLandBtn") : hub.t("taskRollbackBtn")
        let isBusy = isLand ? landing : rollingBack
        let showRemoveWorktreeToggle = isLand
            || t.isolation == "worktree"
            || !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !(t.effectiveWorktreeBranch ?? "").isEmpty

        return HubSheetScaffold(
            title: title,
            closeTitle: hub.t("cancel"),
            onClose: {
                if !isBusy { onDismiss() }
            },
            actionTitle: actionLabel,
            actionRole: isLand ? nil : .destructive,
            actionDisabled: isBusy,
            loading: isBusy,
            onAction: {
                feedbackCount += 1
                Task {
                    if isLand {
                        await performLand(removeWorktree: landRemoveWorktree)
                    } else {
                        await performRollback(removeWorktree: rollbackRemoveWorktree)
                    }
                    onDismiss()
                }
            }
        ) {
            Form {
                Section {
                    Text(desc)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                    if showRemoveWorktreeToggle {
                        Toggle(
                            hub.t(isLand ? "taskLandRemoveWorktree" : "taskRollbackRemoveWorktree"),
                            isOn: isLand ? $landRemoveWorktree : $rollbackRemoveWorktree
                        )
                        .tint(p.sageInk)
                    }
                }
            }
            .hubForm()
        }
    }

    private func inspectorSheet(_ t: BotTask) -> some View {
        let dev = taskDeviceLabel(t.deviceId, nodes: hub.nodes) ?? hub.t("taskDeviceLocal")
        let files = diff?.files ?? []
        let patch = diff?.patch ?? ""
        let resolvedBranch: String? = {
            if let db = diff?.branch?.trimmingCharacters(in: .whitespacesAndNewlines), !db.isEmpty {
                return db
            }
            return t.effectiveWorktreeBranch
        }()
        let resolvedWorktreePath: String? = {
            if let dp = diff?.worktreePath?.trimmingCharacters(in: .whitespacesAndNewlines), !dp.isEmpty {
                return dp
            }
            if let tp = t.worktreePath?.trimmingCharacters(in: .whitespacesAndNewlines), !tp.isEmpty {
                return tp
            }
            return nil
        }()
        let showDiffSection = hasWorktreeInfo || !landMsg.isEmpty || !diffErr.isEmpty || !landConflictFiles.isEmpty

        return HubSheetScaffold(
            title: hub.t("subBotDetailsTitle"),
            onClose: { inspectorOpen = false }
        ) {
            Form {
                if showDiffSection {
                    Section(hub.t("taskDiffTitle")) {
                        worktreeFeedbackBanner(inForm: true)

                        if diff?.truncated == true {
                            Label(hub.t("taskDiffTruncated"), systemImage: "exclamationmark.triangle.fill")
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.busy)
                        }

                        if hasWorktreeInfo {
                            if diffLoading && diff == nil {
                                ProgressView()
                            } else if files.isEmpty && patch.isEmpty {
                                Text(hub.t("taskDiffEmpty"))
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(.secondary)
                            } else {
                                ForEach(files) { f in
                                    let st = f.status ?? ""
                                    HStack(spacing: 8) {
                                        Text(st.isEmpty ? "M" : st)
                                            .font(AppFont.font(.caption, weight: .bold, design: .monospaced))
                                            .foregroundStyle(p.text2)
                                            .frame(minWidth: gitStatusColWidth)
                                        Text(f.path)
                                            .font(AppFont.font(.caption, design: .monospaced))
                                            .foregroundStyle(p.text)
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                        Spacer(minLength: 4)
                                        if (f.additions ?? 0) > 0 || (f.deletions ?? 0) > 0 {
                                            Text("+\(f.additions ?? 0) -\(f.deletions ?? 0)")
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .foregroundStyle(p.mute)
                                        } else if f.binary == true {
                                            Text(hub.t("taskBinaryBadge"))
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .foregroundStyle(p.mute)
                                        }
                                    }
                                }
                                if !patch.isEmpty {
                                    DisclosureGroup(hub.t(patchOpen ? "taskDiffHidePatch" : "taskDiffShowPatch"), isExpanded: $patchOpen) {
                                        ScrollView([.horizontal, .vertical]) {
                                            Text(patch)
                                                .font(AppFont.font(.caption, design: .monospaced))
                                                .textSelection(.enabled)
                                                .frame(maxWidth: .infinity, alignment: .leading)
                                        }
                                        .frame(maxHeight: 280)
                                    }
                                }
                            }

                            FlowLayout(spacing: 8) {
                                Button(hub.t("taskDiffRefresh")) {
                                    feedbackCount += 1
                                    Task { await loadDiff(clearFeedback: true) }
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(diffLoading)

                                if canLand {
                                    Button(hub.t("taskLandBtn")) {
                                        feedbackCount += 1
                                        landRemoveWorktree = true
                                        inspectorWorktreeConfirm = .land
                                    }
                                    .buttonStyle(.borderedProminent)
                                    .tint(subPal.accent)
                                    .hubProminentForeground(disabled: landing, activeForeground: subPal.text)
                                    .controlSize(platformControlSize)
                                    .disabled(landing)
                                }

                                if canRollback {
                                    Button(hub.t("taskRollbackBtn"), role: .destructive) {
                                        feedbackCount += 1
                                        rollbackRemoveWorktree = false
                                        inspectorWorktreeConfirm = .rollback
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(platformControlSize)
                                    .disabled(rollingBack)
                                }
                            }
                        }
                    }
                }

                Section(hub.t("subBotDetailsBtn")) {
                    if let routing = taskRoutingDisplay(for: t.placement, nodes: hub.nodes, hub: hub) {
                        VStack(alignment: .leading, spacing: 3) {
                            LabeledContent(hub.t("taskRoutingLabel")) {
                                Tag(
                                    text: routing.modeLabel,
                                    bg: routing.isRemote ? p.lilac : p.s1,
                                    fg: routing.isRemote ? p.lilacInk : p.text2
                                )
                            }
                            if let summary = routing.summary {
                                Text(summary)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                        }
                        if let host = routing.agentHost {
                            LabeledContent(hub.t("taskRoutingAgentHost"), value: host)
                        }
                        if let target = routing.targetDevice {
                            LabeledContent(hub.t("taskRoutingTargetDevice"), value: target)
                        }
                    } else {
                        LabeledContent(hub.t("taskDeviceLabel"), value: dev)
                    }
                    if let h = t.harness, !h.isEmpty {
                        LabeledContent(hub.t("taskHarnessLabel"), value: h)
                    }
                    if let m = t.model, !m.isEmpty {
                        LabeledContent(hub.t("taskModelLabel"), value: m)
                    }
                    if let pm = t.permissionMode, !pm.isEmpty {
                        let norm = hub.clampPermissionMode(pm, harnessId: t.harness ?? "")
                        LabeledContent(hub.t("permMode"), value: hub.t("permMode_\(norm)"))
                    }
                    if let iso = t.isolation, !iso.isEmpty {
                        let isoLabel: String = {
                            switch iso {
                            case "worktree": return hub.t("rippleIsolationWorktree")
                            case "current": return hub.t("rippleIsolationShared")
                            default: return iso
                            }
                        }()
                        LabeledContent(hub.t("rippleMemberIsolationLabel"), value: isoLabel)
                    }
                    if let br = resolvedBranch, !br.isEmpty {
                        LabeledContent(hub.t("taskWorktreeBranch")) {
                            Text(br)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                    if let wt = resolvedWorktreePath, !wt.isEmpty {
                        LabeledContent(hub.t("taskWorktreePath")) {
                            Text(wt)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .lineLimit(2)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                    if let wd = t.workdir, !wd.isEmpty {
                        LabeledContent(hub.t("taskWorkdirLabel")) {
                            Text(wd)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .lineLimit(2)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                    }
                    if let d = t.delivery, !d.isEmpty {
                        let deliveryLabel: String = {
                            switch d {
                            case "receipt": return hub.t("taskDeliveryReceipt")
                            case "wake": return hub.t("taskDeliveryWake")
                            case "silent": return hub.t("taskDeliverySilent")
                            default: return d
                            }
                        }()
                        LabeledContent(hub.t("taskDeliveryLabel"), value: deliveryLabel)
                    }
                    if let cost = t.costUsd, cost > 0 {
                        LabeledContent(hub.t("statCost"), value: String(format: "$%.4f", cost))
                    }
                    if (t.inputTokens ?? 0) > 0 || (t.outputTokens ?? 0) > 0 {
                        LabeledContent(hub.t("taskTokensLabel"), value: "\(t.inputTokens ?? 0) / \(t.outputTokens ?? 0)")
                    }
                }
            }
            .hubForm()
        }
        .sheet(item: $inspectorWorktreeConfirm) { action in
            worktreeConfirmSheet(action: action, task: t) {
                inspectorWorktreeConfirm = nil
            }
            .hubSheetFrame(width: 440, height: 280)
        }
    }

    private func loadInspectorData() async {
        err = ""
        diffErr = ""
        landConflictFiles = []
        landConflictBranch = nil
        landMsg = ""
        patchOpen = false
        if task == nil {
            do {
                let fetched = try await hub.fetchTask(taskId)
                fallbackTask = fetched
            } catch is CancellationError {
                return
            } catch {
                err = errText(error, hub.t("opFailed"))
            }
        }
        do {
            _ = try await hub.fetchTaskEvents(taskId, excludeChunks: true)
        } catch is CancellationError {
            return
        } catch {
        }
        if hasWorktreeInfo {
            await loadDiff()
        } else {
            diff = nil
        }
    }

    private func loadDiff(clearFeedback: Bool = false) async {
        if clearFeedback {
            diffErr = ""
            landConflictFiles = []
            landConflictBranch = nil
            landMsg = ""
        }
        guard hasWorktreeInfo else {
            diff = nil
            return
        }
        diffLoading = true
        defer { diffLoading = false }
        do {
            diff = try await hub.fetchTaskDiff(taskId)
            diffErr = ""
            landConflictFiles = []
            landConflictBranch = nil
        } catch is CancellationError {
            return
        } catch {
            diffErr = errText(error, hub.t("opFailed"))
        }
    }

    private func refreshTaskRecord() async {
        if let updated = try? await hub.fetchTask(taskId) {
            fallbackTask = updated
        }
    }

    private func formatLandSuccess(_ res: TaskLandResult) -> String {
        if res.clean == true {
            return hub.t("taskLandClean")
        }
        let count = res.appliedFiles?.count ?? 0
        let targetBranch = (res.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !targetBranch.isEmpty {
            return hub.t("taskLandDoneBranch", ["n": count, "branch": targetBranch])
        }
        return hub.t("taskLandDone", ["n": count])
    }

    private func performRollback(removeWorktree: Bool) async {
        guard !rollingBack else { return }
        rollingBack = true
        defer { rollingBack = false }
        diffErr = ""
        landConflictFiles = []
        landConflictBranch = nil
        landMsg = ""
        do {
            let res = try await hub.rollbackTask(taskId, removeWorktree: removeWorktree)
            await refreshTaskRecord()
            if res.removedWorktree == true || !hasWorktreeInfo {
                diff = nil
            } else {
                await loadDiff()
            }
        } catch {
            diffErr = errText(error, hub.t("opFailed"))
        }
    }

    private func performLand(removeWorktree: Bool) async {
        guard !landing else { return }
        landing = true
        defer { landing = false }
        diffErr = ""
        landConflictFiles = []
        landConflictBranch = nil
        landMsg = ""
        do {
            let res = try await hub.landTask(taskId, removeWorktree: removeWorktree)
            landMsg = formatLandSuccess(res)
            await refreshTaskRecord()
            if res.removedWorktree == true || !hasWorktreeInfo {
                diff = nil
            } else {
                await loadDiff()
            }
        } catch {
            landMsg = ""
            if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty {
                landConflictFiles = conflicts
                landConflictBranch = he.branch
            }
            diffErr = errText(error, hub.t("taskLandFailed"))
        }
    }

    private func refreshEventsIncremental() async {
        let lastSeq = hub.taskFetchedMaxSeq[taskId] ?? 0
        _ = try? await hub.fetchTaskEvents(taskId, afterSeq: lastSeq, excludeChunks: true)
    }

    private func cancelCurrentTask() {
        guard !cancelling else { return }
        cancelling = true
        err = ""
        Task {
            defer { cancelling = false }
            do {
                let updated = try await hub.cancelTask(taskId)
                fallbackTask = updated
                await refreshEventsIncremental()
            } catch {
                err = errText(error, hub.t("taskCancelFailed"))
            }
        }
    }

    private func eventField(_ payload: JSONValue?, _ key: String) -> String? {
        guard case let .object(dict) = payload else { return nil }
        return dict[key]?.stringValue
    }

    private func parseEventMedia(_ payload: JSONValue?) -> [MessageMedia] {
        guard case let .object(dict) = payload,
              case let .array(arr) = dict["media"] else { return [] }
        var out: [MessageMedia] = []
        for item in arr {
            guard case let .object(m) = item else { continue }
            let id = m["id"]?.stringValue ?? ""
            let url = m["url"]?.stringValue ?? ""
            guard !id.isEmpty || !url.isEmpty else { continue }
            let sizeVal: Int64? = {
                if case let .number(n) = m["size"] { return Int64(n) }
                return nil
            }()
            out.append(
                MessageMedia(
                    id: id.isEmpty ? url : id,
                    kind: m["kind"]?.stringValue,
                    url: url.isEmpty ? "/api/media/\(id)" : url,
                    mimeType: m["mimeType"]?.stringValue,
                    name: m["name"]?.stringValue,
                    alt: m["alt"]?.stringValue,
                    size: sizeVal
                )
            )
        }
        return out
    }

    private func formatStep(_ ev: BotTaskEvent) -> (String, String?) {
        switch ev.eventType {
        case "status":
            let st = eventField(ev.payload, "status") ?? ""
            return ("\(hub.t("taskEvent_status")): \(taskStatusText(st, hub: hub))", nil)
        case "tool_use":
            let tool = eventField(ev.payload, "tool") ?? "tool"
            return ("\(hub.t("taskEvent_tool_use")): \(tool)", tool)
        case "approval":
            let tool = eventField(ev.payload, "toolName") ?? eventField(ev.payload, "title") ?? ""
            return ("\(hub.t("taskEvent_approval")): \(tool.isEmpty ? hub.t("approvalTitle") : tool)", nil)
        case "question":
            let title = eventField(ev.payload, "title") ?? hub.t("questionTitle")
            return ("\(hub.t("taskEvent_question")): \(title)", nil)
        case "takeover":
            let target = eventField(ev.payload, "target") ?? "local"
            return ("\(hub.t("taskEvent_takeover")): \(target)", nil)
        case "placement":
            let pv = TaskPlacementView(
                mode: eventField(ev.payload, "mode") ?? "",
                agentHostId: eventField(ev.payload, "agentHostId"),
                agentHostName: eventField(ev.payload, "agentHostName"),
                targetDeviceId: eventField(ev.payload, "targetDeviceId"),
                targetDeviceName: eventField(ev.payload, "targetDeviceName")
            )
            if let routing = taskRoutingDisplay(for: pv, nodes: hub.nodes, hub: hub) {
                let detail = routing.summary.map { "\(routing.modeLabel) · \($0)" } ?? routing.modeLabel
                return ("\(hub.t("taskRoutingLabel")): \(detail)", nil)
            }
            return (hub.t("taskRoutingLabel"), nil)
        default:
            return (ev.eventType, nil)
        }
    }
}

private struct SubBotLiveStatusView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var taskId: String
    var avatarSeed: String
    var parentColorHex: String?
    var scrollCtl: HubChatScrollController

    var body: some View {
        let ch = hub.taskLiveChannel(taskId)
        let liveTool = ch.activeTool
        let liveStream = ch.streamText
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                BotAvatar(id: avatarSeed, size: 24, color: parentColorHex, busy: true, subBot: true)
                ProgressView()
                    .controlSize(platformInlineProgressControlSize)
                    .fixedSize()
                Text(!liveTool.isEmpty ? hub.t("callingTool", ["tool": liveTool]) : hub.t("subBotWorking"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .lineLimit(1)
            }
            if !liveStream.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                MarkdownText(text: liveStream, isStreaming: true)
                    .environment(\.markdownMessageContext, MarkdownMessageContext(role: "assistant", taskId: taskId))
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onChange(of: liveStream) { _, _ in
            if ChatSearchLogic.shouldAutoFollow(
                isPinned: scrollCtl.isPinnedToBottom,
                isJumpingToLatest: scrollCtl.isJumpingToLatest,
                isUserScrolling: scrollCtl.isUserScrolling,
                force: false
            ) {
                scrollCtl.scrollToEdge(.bottom, animated: false)
            }
        }
    }
}
