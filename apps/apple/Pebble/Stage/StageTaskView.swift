import SwiftUI
private enum StageTaskWorktreeConfirmAction: String, Identifiable {
    case land
    case rollback
    var id: String { rawValue }
}

struct StageTaskView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.hubVerticalCompact) private var verticalCompact; @Environment(\.accessibilityReduceMotion) private var reduceMotion; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; var botId: String; var taskId: String; var inWideStage: Bool = false
    private enum ActiveSheet: Identifiable {
        case worktreeConfirm(StageTaskWorktreeConfirmAction)
        case inspector
        case previewMedia(MessageMedia)
        var id: String {
            switch self {
            case let .worktreeConfirm(action): return "wt:\(action.rawValue)"
            case .inspector: return "inspector"
            case let .previewMedia(media): return "media:\(media.id)"
            }
        }
    }
    @State private var fallbackTask: BotTask?
    @State private var commands: [SlashCommandItem] = []
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var cancelling = false; @State private var recoveryBusy = false
    @State private var diff: TaskDiffResult?
    @State private var diffLoading = false; @State private var diffErr = ""; @State private var landConflictFiles: [String] = []; @State private var landConflictBranch: String? = nil; @State private var rollingBack = false; @State private var landing = false; @State private var landMsg = ""; @State private var patchOpen = false
    @State private var activeSheet: ActiveSheet?
    @State private var landRemoveWorktree = true; @State private var rollbackRemoveWorktree = false; @State private var expandedSteps: Set<String> = []
    @State private var copiedId: String?
    @State private var openSettingsTrigger = 0; @State private var err = ""; @State private var stageDropTargeted = false
    @State private var feedbackCount = 0; @State private var copyFeedbackCount = 0; private var botIndex: Int { hub.botIndex(for: botId) ?? -1 }; private var bot: BotStatus? { hub.bot(for: botId) }; private var parentPal: BotPalette { p.bot(botId, max(0, botIndex), custom: bot?.color) }
    private var task: BotTask? {
        hub.task(for: taskId, botId: botId) ?? fallbackTask
    }
    private var permissionClamp: PermissionClampInfo? {
        resolveTaskPermissionClamp(task: task, events: hub.taskLiveChannel(taskId).events)
    }
    private var avatarSeed: String {
        if let t = task { return subBotAvatarSeed(t) }; return taskId
    }
    private var parentColorHex: String { parentBotColorHex(botId, hub: hub) }
    private var subPal: BotPalette {
        let idx = hub.botIndex(for: botId) ?? -1; let custom = hub.bot(for: botId)?.color; return p.bot(botId, idx, custom: custom)
    }
    private var runtimeOverride: ChatRuntimeOverride? {
        guard let t = task else { return nil }; let explicitModel = (t.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let inheritedModel = explicitModel.isEmpty ? (bot?.model ?? "") : explicitModel; let resolvedHarness = (t.harness ?? "").isEmpty ? bot?.harness : t.harness; let fallbackBotPerm = hub.resolveEffectiveBotPermissionMode(bot, harnessId: resolvedHarness); return ChatRuntimeOverride(id: t.id, harness: resolvedHarness, model: inheritedModel, modelInherited: explicitModel.isEmpty, permissionMode: (t.permissionMode ?? "").isEmpty ? fallbackBotPerm : t.permissionMode)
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
        if let exact = hub.takeovers.first(where: { $0.taskId == taskId }) { return exact }
        if task?.status == "waiting_takeover" {
            return hub.takeovers.first(where: { $0.botId == botId })
        }
        return nil
    }
    private var hasWorktreeInfo: Bool {
        guard let t = task else { return false }; let hasPath = !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; let hasCp = !(t.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; return hasPath || hasCp
    }
    private var canLand: Bool {
        guard let t = task else { return false }; let ready = t.status == "waiting" || t.status == "completed" || t.status == "paused_quota" || t.status == "paused_offline"; let hasWt = t.isolation == "worktree" && !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; return ready && hasWt
    }
    private var canRollback: Bool {
        guard let t = task, !t.isActive else { return false }; let hasCp = !(diff?.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !(t.checkpointRef ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; let hasWt = t.isolation == "worktree" && !(t.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty; return hasCp || hasWt
    }
    private var worktreeRefreshKey: String { let base = task?.baseRef ?? ""; let cp = task?.checkpointRef ?? ""; let wt = task?.worktreePath ?? ""; return "\(base)|\(cp)|\(wt)" }
    private typealias StepEntry = TaskStepEntry
    private typealias StreamItem = TaskStreamItem
    private var streamItems: [StreamItem] {
        guard let t = task else { return [] }
        let events = hub.taskLiveChannel(taskId).events
        let nodes = hub.nodes
        var nodesSig = nodes.count
        if let first = nodes.first { nodesSig = nodesSig &* 31 &+ first.id.hashValue }
        if let last = nodes.last { nodesSig = nodesSig &* 31 &+ last.name.hashValue }
        return TaskStreamItemsCache.shared.items(
            task: t,
            events: events,
            lang: hub.lang,
            nodesSig: nodesSig,
            translate: { hub.t($0) },
            statusText: { taskStatusText($0, hub: hub) },
            placementDetail: { pv in
                guard let routing = taskRoutingDisplay(for: pv, nodes: nodes, hub: hub) else { return nil }
                return routing.summary.map { "\(routing.modeLabel) · \($0)" } ?? routing.modeLabel
            }
        )
    }
    private var visibleTaskOutboxEntries: [OutboxEntry] {
        let entries = hub.taskOutbox[taskId] ?? []
        guard !entries.isEmpty else { return [] }
        return MessageOutboxLogic.projectTaskOutboxEntries(
            events: hub.taskLiveChannel(taskId).events,
            queuedItems: task?.queuedItems ?? [],
            outbox: entries,
            serverSupportsClientMsgIDEcho: hub.serverSupportsClientMsgIDEcho
        )
    }
    var body: some View {
        let t = task
        let running = t.map { isSubBotRunning($0.status) } ?? false
        let displayName = t.map { subBotLabel($0) } ?? taskId
        let liveTool = running ? hub.taskLiveChannel(taskId).activeTool : ""
        let diffCount = diff?.files.count ?? 0
        let items = streamItems
        VStack(spacing: 0) {
            StageTaskHeaderView(
                botId: botId,
                task: t,
                displayName: displayName,
                avatarSeed: avatarSeed,
                parentColorHex: parentColorHex,
                subPal: subPal,
                running: running,
                liveTool: liveTool,
                diffCount: diffCount,
                hasWorktreeInfo: hasWorktreeInfo,
                canLand: canLand,
                landing: landing,
                cancelling: cancelling,
                onOpenRipple: { rid in
                    feedbackCount += 1
                    router.openRipple(botId: botId, rippleId: rid)
                },
                onOpenInspector: {
                    feedbackCount += 1
                    activeSheet = .inspector
                },
                onOpenLandConfirm: {
                    feedbackCount += 1
                    landRemoveWorktree = true
                    activeSheet = .worktreeConfirm(.land)
                },
                onCancelTask: {
                    feedbackCount += 1
                    cancelCurrentTask()
                }
            )
            StageTaskTimelineScrollView(
                botId: botId,
                taskId: taskId,
                inWideStage: inWideStage,
                task: t,
                running: running,
                liveTool: liveTool,
                items: items,
                outboxEntries: visibleTaskOutboxEntries,
                botIndex: botIndex,
                botColor: bot?.color,
                parentPal: parentPal,
                subPal: subPal,
                avatarSeed: avatarSeed,
                parentColorHex: parentColorHex,
                permissionClamp: permissionClamp,
                landConflictFiles: landConflictFiles,
                landConflictBranch: landConflictBranch,
                diffErr: diffErr,
                landMsg: landMsg,
                matchingApproval: matchingApproval,
                matchingQuestion: matchingQuestion,
                matchingSecret: matchingSecret,
                matchingTakeover: matchingTakeover,
                commands: commands,
                pendingDrop: pendingDrop,
                runtimeOverride: runtimeOverride,
                cancelling: cancelling,
                expandedSteps: $expandedSteps,
                copiedId: $copiedId,
                copyFeedbackCount: $copyFeedbackCount,
                feedbackCount: $feedbackCount,
                recoveryBusy: $recoveryBusy,
                err: $err,
                fallbackTask: $fallbackTask,
                openSettingsTrigger: $openSettingsTrigger,
                onPreviewMedia: handleTaskPreviewMedia,
                onCancelTask: {
                    feedbackCount += 1
                    cancelCurrentTask()
                },
                onRefreshEvents: { await refreshEventsIncremental() }
            )
        }.frame(maxWidth: .infinity, maxHeight: .infinity).background(p.page).hubDropAttachments(isTargeted: $stageDropTargeted) { urls in
            guard task?.canAcceptMessages == true else { return }; let seq = (pendingDrop?.seq ?? 0) + 1; pendingDrop = (seq, urls)
        }
        .overlay {
            if stageDropTargeted && (task?.canAcceptMessages == true) { Text(hub.t("dropFilesHint")).font(AppFont.font(.body, weight: .medium)).foregroundStyle(subPal.accent).padding(.horizontal, 14).padding(.vertical, 8).background(p.card, in: Capsule()).overlay(Capsule().stroke(subPal.accent, lineWidth: 1.5)).allowsHitTesting(false) }
        }
        .environment(\.markdownImagePreviewHandler) { rawURL, alt in
            openTaskMarkdownImage(urlString: rawURL, alt: alt)
        }
        .sheet(item: $activeSheet) { sheet in
            switch sheet {
            case let .worktreeConfirm(action):
                if let t = task {
                    StageTaskWorktreeConfirmSheet(
                        action: action,
                        task: t,
                        landing: landing,
                        rollingBack: rollingBack,
                        landRemoveWorktree: $landRemoveWorktree,
                        rollbackRemoveWorktree: $rollbackRemoveWorktree,
                        feedbackCount: $feedbackCount,
                        onPerformLand: { removeWorktree in await performLand(removeWorktree: removeWorktree) },
                        onPerformRollback: { removeWorktree in await performRollback(removeWorktree: removeWorktree) },
                        onDismiss: { activeSheet = nil }
                    )
                    .hubSheetFrame(width: 440, height: 280)
                }
            case .inspector:
                if let t = task {
                    StageTaskInspectorSheet(
                        taskId: taskId,
                        task: t,
                        subPal: subPal,
                        diff: diff,
                        diffLoading: diffLoading,
                        diffErr: diffErr,
                        landConflictFiles: landConflictFiles,
                        landConflictBranch: landConflictBranch,
                        landMsg: landMsg,
                        hasWorktreeInfo: hasWorktreeInfo,
                        canLand: canLand,
                        canRollback: canRollback,
                        landing: landing,
                        rollingBack: rollingBack,
                        patchOpen: $patchOpen,
                        landRemoveWorktree: $landRemoveWorktree,
                        rollbackRemoveWorktree: $rollbackRemoveWorktree,
                        feedbackCount: $feedbackCount,
                        onLoadDiff: { clearFeedback in await loadDiff(clearFeedback: clearFeedback) },
                        onPerformLand: { removeWorktree in await performLand(removeWorktree: removeWorktree) },
                        onPerformRollback: { removeWorktree in await performRollback(removeWorktree: removeWorktree) },
                        onDismiss: { activeSheet = nil }
                    )
                    .hubSheetFrame(width: 560, height: 560)
                }
            case let .previewMedia(media):
                TextAttachmentPreviewSheet(mode: .sent(media))
                    .environment(\.palette, p)
                    .environment(\.colorScheme, p.dark ? .dark : .light)
                    .environment(\.hubCompact, compact)
                    .hubSheetFrame(width: 680, height: 560)
            }
        }
        .task(id: "\(botId)|\(taskId)") {
            hub.hydrateTaskOutbox(taskId)
            let cached = hub.cachedCommands(for: botId)
            if !cached.isEmpty && commands != cached { commands = cached }
            await loadInspectorData()
            async let wakeupsFetch: [DeferredWakeup]? = try? await hub.fetchWakeups(targetKind: "task", targetId: taskId)
            async let cmdsFetch: [SlashCommandItem]? = try? await hub.fetchCommands(botId)
            _ = await wakeupsFetch
            if let list = await cmdsFetch, !Task.isCancelled, commands != list { commands = list }
        }.onChange(of: task?.status) { _, _ in
            Task {
                await refreshEventsIncremental()
                if hasWorktreeInfo && !(task.map { isSubBotRunning($0.status) } ?? false) { await loadDiff() }
            }
        }.onChange(of: worktreeRefreshKey) { _, _ in
            Task {
                if hasWorktreeInfo { await loadDiff() } else { diff = nil }
            }
        }.onChange(of: hub.taskUnsequencedToolTick[taskId]) { _, _ in
            Task { await refreshEventsIncremental() }
        }.sensoryFeedback(.selection, trigger: feedbackCount).sensoryFeedback(.success, trigger: copyFeedbackCount)
    }
    private func loadInspectorData() async {
        err = ""; diffErr = ""; landConflictFiles = []; landConflictBranch = nil; landMsg = ""; patchOpen = false
        if task == nil {
            do {
                let fetched = try await hub.fetchTask(taskId)
                fallbackTask = fetched
            } catch is CancellationError { return } catch { err = errText(error, hub.t("opFailed")) }
        }
        do { _ = try await hub.fetchTaskEvents(taskId, excludeChunks: true) } catch is CancellationError { return } catch {
            if !isCancellationError(error) {
                ClientDiagnosticsLogger.shared.log("warn", category: "stage", "fetchTaskEvents failed", fields: ["botId": botId, "taskId": taskId, "error": error.localizedDescription])
            }
        }
        if hasWorktreeInfo { await loadDiff() } else { diff = nil }
    }
    private func loadDiff(clearFeedback: Bool = false) async {
        if clearFeedback { diffErr = ""; landConflictFiles = []; landConflictBranch = nil; landMsg = "" }; guard hasWorktreeInfo else { diff = nil; return }; diffLoading = true; defer { diffLoading = false }
        do {
            diff = try await hub.fetchTaskDiff(taskId); diffErr = ""; landConflictFiles = []
            landConflictBranch = nil
        } catch is CancellationError { return } catch { diffErr = errText(error, hub.t("opFailed")) }
    }
    private func refreshTaskRecord() async {
        if let updated = try? await hub.fetchTask(taskId) { fallbackTask = updated }
    }
    private func formatLandSuccess(_ res: TaskLandResult) -> String {
        if res.clean == true { return hub.t("taskLandClean") }; let count = res.appliedFiles?.count ?? 0; let targetBranch = (res.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !targetBranch.isEmpty { return hub.t("taskLandDoneBranch", ["n": count, "branch": targetBranch]) }; return hub.t("taskLandDone", ["n": count])
    }
    private func performRollback(removeWorktree: Bool) async {
        guard !rollingBack else { return }; rollingBack = true; defer { rollingBack = false }; diffErr = ""; landConflictFiles = []; landConflictBranch = nil; landMsg = ""
        do {
            let res = try await hub.rollbackTask(taskId, removeWorktree: removeWorktree); await refreshTaskRecord()
            if res.removedWorktree == true || !hasWorktreeInfo { diff = nil } else { await loadDiff() }
        } catch { diffErr = errText(error, hub.t("opFailed")) }
    }
    private func performLand(removeWorktree: Bool) async {
        guard !landing else { return }; landing = true; defer { landing = false }; diffErr = ""; landConflictFiles = []; landConflictBranch = nil; landMsg = ""
        do {
            let res = try await hub.landTask(taskId, removeWorktree: removeWorktree); landMsg = formatLandSuccess(res); await refreshTaskRecord()
            if res.removedWorktree == true || !hasWorktreeInfo { diff = nil } else { await loadDiff() }
        } catch {
            landMsg = ""; if let he = error as? HubError, let conflicts = he.conflicts, !conflicts.isEmpty { landConflictFiles = conflicts; landConflictBranch = he.branch }; diffErr = errText(error, hub.t("taskLandFailed"))
        }
    }
    private func refreshEventsIncremental() async { let lastSeq = hub.taskFetchedMaxSeq[taskId] ?? 0; _ = try? await hub.fetchTaskEvents(taskId, afterSeq: lastSeq, excludeChunks: true) }
    private func handleTaskPreviewMedia(_ media: MessageMedia) {
        if media.isImage {
            let fallback = hub.t("imageAltFallback")
            let gallery = ImageGalleryBuilder.build(taskItems: streamItems, fallbackName: fallback)
            if let idx = ImageGalleryBuilder.index(in: gallery, for: media) {
                router.imageGallery = ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: nil)
            } else {
                router.imageGallery = ImageGalleryPresentation(
                    items: [ImageGalleryBuilder.item(from: media, fallbackName: fallback)],
                    initialIndex: 0,
                    onForwardMessage: nil
                )
            }
        } else if media.isPreviewableTextAttachment {
            activeSheet = .previewMedia(media)
        }
    }
    private func openTaskMarkdownImage(urlString: String, alt: String) {
        let fallback = hub.t("imageAltFallback")
        let gallery = ImageGalleryBuilder.build(taskItems: streamItems, fallbackName: fallback)
        if let idx = ImageGalleryBuilder.index(in: gallery, forURL: urlString) {
            router.imageGallery = ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: nil)
        } else {
            let item = ImageGalleryItem(
                id: "md:task:\(urlString)",
                sourceKind: .markdownInline,
                url: urlString,
                thumbURL: urlString.hasPrefix("/") ? "\(urlString)\(urlString.contains("?") ? "&" : "?")thumb=480" : nil,
                localData: nil,
                localPreviewImage: nil,
                fileName: ImageGalleryBuilder.deriveFileName(url: urlString, name: nil, fallback: alt.isEmpty ? fallback : alt),
                mimeType: nil,
                alt: alt.isEmpty ? nil : alt,
                requiresAuth: urlString.hasPrefix("/"),
                mediaId: nil,
                messageId: nil,
                canForward: false
            )
            router.imageGallery = ImageGalleryPresentation(items: [item], initialIndex: 0, onForwardMessage: nil)
        }
    }
    private func cancelCurrentTask() {
        guard !cancelling else { return }; cancelling = true; err = ""
        Task {
            defer { cancelling = false }
            do {
                let updated = try await hub.cancelTask(taskId); fallbackTask = updated
                await refreshEventsIncremental()
            } catch { err = errText(error, hub.t("taskCancelFailed")) }
        }
    }
}
private struct SubBotLiveStatusView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var taskId: String; var avatarSeed: String
    var parentColorHex: String?; var scrollCtl: HubChatScrollController
    var body: some View {
        let ch = hub.taskLiveChannel(taskId); let liveTool = ch.activeTool; let liveStream = ch.streamText
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                BotAvatar(id: avatarSeed, size: 24, color: parentColorHex, busy: true, subBot: true)
                ProgressView()
                    .controlSize(platformInlineProgressControlSize)
                    .fixedSize()
                Text(!liveTool.isEmpty ? hub.t("callingTool", ["tool": liveTool]) : hub.t("subBotWorking")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk).lineLimit(1)
            }
            if !liveStream.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { MarkdownText(text: liveStream, isStreaming: true).environment(\.markdownMessageContext, MarkdownMessageContext(role: "assistant", taskId: taskId)).frame(maxWidth: .infinity, alignment: .leading) }
        }.frame(maxWidth: .infinity, alignment: .leading).onChange(of: liveStream) { _, _ in
            if ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) { scrollCtl.scrollToEdge(.bottom, animated: false) }
        }
    }
}

private struct StageTaskHeaderView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let task: BotTask?
    let displayName: String
    let avatarSeed: String
    let parentColorHex: String?
    let subPal: BotPalette
    let running: Bool
    let liveTool: String
    let diffCount: Int
    let hasWorktreeInfo: Bool
    let canLand: Bool
    let landing: Bool
    let cancelling: Bool
    let onOpenRipple: (String) -> Void
    let onOpenInspector: () -> Void
    let onOpenLandConfirm: () -> Void
    let onCancelTask: () -> Void

    var body: some View {
        let t = task
        let identityView = HStack(spacing: 10) {
            BotAvatar(id: avatarSeed, size: 28, color: parentColorHex, busy: running && !(t?.isStalled ?? false), subBot: true)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(displayName).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                    if let t {
                        let vis = taskStatusVisual(t.status, stalled: t.isStalled, pendingSummary: t.isPendingSummary, palette: p)
                        Tag(text: taskStatusText(t.status, stalled: t.isStalled, pendingSummary: t.isPendingSummary, waitingDeps: t.isWaitingOnDeps, hub: hub), bg: vis.bg, fg: vis.fg).fixedSize(horizontal: true, vertical: false)
                        if let hostBadge = taskHostBadge(for: t, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName) {
                            HostBadgePill(badge: hostBadge)
                        }
                        if t.recoveryState == "auto_resumed" {
                            Tag(text: hub.t("taskResumedAfterRestart"), bg: p.s1, fg: p.text2).fixedSize(horizontal: true, vertical: false)
                        }
                    }
                }
                if let t {
                    let routing = taskRoutingDisplay(for: t.placement, nodes: hub.nodes, hub: hub)
                    let dev = taskDeviceLabel(t.deviceId, hub: hub)
                    let curAction = formatTaskCurrentAction(liveTool.isEmpty ? t.currentAction : liveTool, hub: hub)
                    let progressAgo = t.status == "running" ? formatTaskProgressAgo(t.lastProgressAt ?? t.startedAt ?? t.createdAt, hub: hub) : ""
                    let subtitle: String = {
                        if t.status == "running" {
                            return [curAction.isEmpty ? nil : hub.t("taskRunningTool", ["tool": curAction]), progressAgo.isEmpty ? nil : progressAgo, t.model ?? t.harness, routing?.isSplit == true ? nil : dev]
                                .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                        }
                        return [t.role ?? taskKindText(t.kind, hub: hub), t.model ?? t.harness, routing?.isSplit == true ? nil : dev]
                            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                    }()
                    if !subtitle.isEmpty { Text(subtitle).font(AppFont.font(.caption)).foregroundStyle(!liveTool.isEmpty ? p.busyInk : p.mute).lineLimit(1) }
                    if let routing { TaskRoutingInlineView(routing: routing) }
                }
            }
        }
        let actionPills = HStack(spacing: 6) {
            if let t {
                if let rid = t.rippleId, !rid.isEmpty {
                    Button(hub.t("subBotOpenRipple")) {
                        onOpenRipple(rid)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                }
                if hasWorktreeInfo {
                    Button(diffCount > 0 ? hub.t("subBotChangesCount", ["n": diffCount]) : hub.t("subBotChangesBtn")) {
                        onOpenInspector()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                }
                if canLand {
                    Button(hub.t("taskLandBtn")) {
                        onOpenLandConfirm()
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
                        onCancelTask()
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
            onOpenInspector()
        } label: { Image(systemName: "info.circle") }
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
                    if t != nil { detailsBtn }
                }
                if let t, (t.rippleId?.isEmpty == false || hasWorktreeInfo || canLand || (t.isActive && t.status != "waiting")) {
                    ScrollView(.horizontal, showsIndicators: false) { actionPills }
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(p.page)
        .overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 0.5) }
        .zIndex(1)
    }
}

private struct StageTaskStreamItemRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    let botId: String
    let taskId: String
    let botIndex: Int
    let botColor: String?
    let item: TaskStreamItem
    let index: Int
    let running: Bool
    let showLiveBefore: Bool
    let stamp: String?
    let showUserStatus: Bool
    let lastAssistantIdx: Int
    let lastUnrepliedNonSteeredUserIdx: Int
    let avatarSeed: String
    let parentColorHex: String?
    let scrollCtl: HubChatScrollController
    @Binding var expandedSteps: Set<String>
    @Binding var copiedId: String?
    @Binding var copyFeedbackCount: Int
    let onPreviewMedia: (MessageMedia) -> Void

    var body: some View {
        if showLiveBefore {
            SubBotLiveStatusView(taskId: taskId, avatarSeed: avatarSeed, parentColorHex: parentColorHex, scrollCtl: scrollCtl)
        }
        if let stamp {
            Text(stamp)
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .padding(.horizontal, 10)
                .padding(.vertical, 3)
                .background(p.card, in: Capsule())
                .frame(maxWidth: .infinity)
        }
        switch item {
        case let .user(_, text, media, createdAt, delegated, steered, botReadAt):
            let userImages = media.filter(\.isImage)
            let userFiles = media.filter { !$0.isImage }
            let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            let showBox = hasText || !userFiles.isEmpty
            let linkInk = p.botCollab(botId, max(0, botIndex), custom: botColor).ink
            let clock = fastFormatShortTime(createdAt)
            let who = delegated ? hub.t("subBotRoleDelegated") : hub.t("subBotYou")
            let isBotRead = !botReadAt.isEmpty
            let userDeliveryStatus: UserMessageDeliveryStatus = {
                if lastAssistantIdx > index { return .replied }
                if isBotRead { return running ? .processing : .delivered }
                if running && !steered && index == lastUnrepliedNonSteeredUserIdx { return .processing }
                return .delivered
            }()
            VStack(alignment: .leading, spacing: 6) {
                if !userImages.isEmpty {
                    UserImageThumbStrip(images: userImages, alignment: .leading, onPreviewMedia: onPreviewMedia)
                }
                if showBox {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 6) {
                            Text(who).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2)
                            if !delegated && showUserStatus {
                                HStack(spacing: 4) {
                                    switch userDeliveryStatus {
                                    case .replied:
                                        Image(systemName: "checkmark").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).accessibilityHidden(true)
                                        Text(hub.t("msgStatusReplied")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                    case .processing:
                                        Text(hub.t("msgStatusProcessing")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                    case .delivered:
                                        Text(hub.t("msgStatusDelivered")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                    }
                                }
                            }
                            Spacer(minLength: 8)
                            if !clock.isEmpty { Text(clock).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                        }
                        if hasText {
                            if !userImages.isEmpty {
                                UserMessageInlineText(text: text, images: userImages, linkColor: linkInk, onPreviewMedia: onPreviewMedia).frame(maxWidth: .infinity, alignment: .leading)
                            } else {
                                Text(text).font(AppFont.font(.body)).foregroundStyle(p.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                        if !userFiles.isEmpty {
                            MessageMediaGrid(media: userFiles, hideImages: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in router.openMediaAttachment(botId: botId, media: m, compact: compact, verticalIsCompact: verticalCompact) })
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                } else {
                    Text(clock.isEmpty ? who : "\(who) · \(clock)").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
            }
        case let .steps(gid, tools, entries, _):
            let uniqTools: [String] = {
                var seen: Set<String> = []
                var out: [String] = []
                out.reserveCapacity(tools.count)
                for tool in tools where seen.insert(tool).inserted { out.append(tool) }
                return out
            }()
            let summary = !uniqTools.isEmpty
                ? hub.t("subBotToolsSummary", ["n": tools.count, "preview": uniqTools.prefix(3).joined(separator: ", ")])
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
                            Text(entry.text).font(AppFont.font(.caption)).foregroundStyle(p.text2).frame(maxWidth: .infinity, alignment: .leading)
                            if let ts = entry.createdAt, !ts.isEmpty { Text(fastFormatShortTime(ts)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute) }
                        }
                    }
                }
                .padding(.leading, 10)
                .padding(.top, 6)
                .overlay(alignment: .leading) { Rectangle().fill(p.s2).frame(width: 2).padding(.top, 6) }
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
                        .environment(\.runCodeBlock, hub.supports("stage.terminal") ? RunCodeBlockHandler(id: "task:\(botId):\(taskId)", targets: hub.terminalTargets) { code, target in
                            Task {
                                do {
                                    let term = try await hub.runScriptInTerminal(botId: botId, command: code, taskId: taskId, target: target)
                                    let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                                    router.openStage(botId: botId, tab: tab, replaceNew: false)
                                } catch { hub.showToast(errText(error, hub.t("terminalCreateFailed"))) }
                            }
                        } : nil)
                }
                if !media.isEmpty {
                    MessageMediaGrid(media: media, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in router.openMediaAttachment(botId: botId, media: m, compact: compact, verticalIsCompact: verticalCompact) })
                }
                let clock = fastFormatShortTime(createdAt)
                if !clock.isEmpty || !text.isEmpty {
                    HStack(spacing: 10) {
                        if !clock.isEmpty { Text(clock).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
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
}

private struct StageTaskStatusBannersView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let botId: String
    let task: BotTask
    let items: [TaskStreamItem]
    let subPal: BotPalette
    let cancelling: Bool
    @Binding var recoveryBusy: Bool
    @Binding var err: String
    @Binding var fallbackTask: BotTask?
    let onCancelTask: () -> Void
    let onSwitchModel: () -> Void

    var body: some View {
        let t = task
        if t.isStalled {
            let silentStr: String = {
                if let ref = t.lastProgressAt ?? t.startedAt ?? t.createdAt, let d = parseISO(ref) {
                    let mins = max(1, Int(Date().timeIntervalSince(d) / 60))
                    return mins >= 60 ? "\(mins / 60)h \(mins % 60)m" : "\(mins)m"
                }
                return "10m"
            }()
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("taskStatus_stalled")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk)
                Text(hub.t("taskStalledBanner", ["time": silentStr])).font(AppFont.font(.secondary)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                FlowLayout(spacing: 8) {
                    Button(hub.t("taskActionKeepWaiting")) {
                        guard !recoveryBusy else { return }; recoveryBusy = true; err = ""
                        Task { defer { recoveryBusy = false }; do { fallbackTask = try await hub.keepWaitingTask(t.id) } catch { err = errText(error, hub.t("opFailed")) } }
                    }.buttonStyle(.bordered).controlSize(platformControlSize).disabled(recoveryBusy)
                    Button(hub.t("taskActionStop"), role: .destructive) {
                        onCancelTask()
                    }.buttonStyle(.bordered).controlSize(platformControlSize).disabled(recoveryBusy || cancelling)
                    Button(hub.t("taskActionRedispatch")) {
                        guard !recoveryBusy else { return }; recoveryBusy = true; err = ""
                        Task { defer { recoveryBusy = false }; do { let spawned = try await hub.redispatchTask(t.id); router.openTask(botId: botId, task: spawned) } catch { err = errText(error, hub.t("opFailed")) } }
                    }.buttonStyle(.borderedProminent).tint(subPal.accent).hubProminentForeground(disabled: recoveryBusy, activeForeground: subPal.text).controlSize(platformControlSize).disabled(recoveryBusy)
                }
            }.padding(12).frame(maxWidth: .infinity, alignment: .leading).background(p.busy.opacity(p.dark ? 0.14 : 0.10), in: RoundedRectangle(cornerRadius: 14, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.busy.opacity(0.45), lineWidth: 0.75))
        }
        let tVars: (String, [String: String]) -> String = { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }
        if t.status == "waiting_confirm" {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("cardTaskRecoveryConfirmTitle")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk)
                Text(hub.t("taskRecoveryConfirmBanner")).font(AppFont.font(.secondary)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                let confirmSummary = formatTaskStatusReason(t.statusReason, fallbackText: t.recoverySummary, t: tVars)
                if !confirmSummary.isEmpty {
                    Text("\(hub.t("taskRecoverySummaryLabel")): \(confirmSummary)").font(AppFont.font(.caption)).foregroundStyle(p.text2).padding(.horizontal, 10).padding(.vertical, 6).frame(maxWidth: .infinity, alignment: .leading).background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                }
                FlowLayout(spacing: 8) {
                    Button(hub.t("taskActionStop"), role: .destructive) {
                        onCancelTask()
                    }.buttonStyle(.bordered).controlSize(platformControlSize).disabled(recoveryBusy || cancelling)
                    Button(hub.t("taskActionResume")) {
                        guard !recoveryBusy else { return }; recoveryBusy = true; err = ""
                        Task { defer { recoveryBusy = false }; do { fallbackTask = try await hub.resumeInterruptedTask(t.id) } catch { err = errText(error, hub.t("opFailed")) } }
                    }.buttonStyle(.borderedProminent).tint(subPal.accent).hubProminentForeground(disabled: recoveryBusy, activeForeground: subPal.text).controlSize(platformControlSize).disabled(recoveryBusy)
                }
            }.padding(12).frame(maxWidth: .infinity, alignment: .leading).background(p.busy.opacity(p.dark ? 0.14 : 0.10), in: RoundedRectangle(cornerRadius: 14, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.busy.opacity(0.45), lineWidth: 0.75))
        }
        if t.status == "paused_offline" || (t.recoveryState == "device_offline" && t.status == "failed") {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("cardTaskRecoveryOfflineTitle")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk)
                Text(hub.t("taskRecoveryOfflineBanner")).font(AppFont.font(.secondary)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
                let offlineSummary = formatTaskStatusReason(t.statusReason, fallbackText: t.recoverySummary, t: tVars)
                if !offlineSummary.isEmpty {
                    Text("\(hub.t("taskRecoverySummaryLabel")): \(offlineSummary)").font(AppFont.font(.caption)).foregroundStyle(p.text2).padding(.horizontal, 10).padding(.vertical, 6).frame(maxWidth: .infinity, alignment: .leading).background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                }
                HStack(spacing: 8) {
                    if t.status == "paused_offline" {
                        Button(hub.t("taskActionResume")) {
                            guard !recoveryBusy else { return }; recoveryBusy = true; err = ""
                            Task { defer { recoveryBusy = false }; do { fallbackTask = try await hub.resumeInterruptedTask(t.id) } catch { err = errText(error, hub.t("opFailed")) } }
                        }.buttonStyle(.bordered).controlSize(platformControlSize).disabled(recoveryBusy)
                    }
                    Button(hub.t("taskActionRedispatch")) {
                        guard !recoveryBusy else { return }; recoveryBusy = true; err = ""
                        Task { defer { recoveryBusy = false }; do { let spawned = try await hub.redispatchTask(t.id); router.openTask(botId: botId, task: spawned) } catch { err = errText(error, hub.t("opFailed")) } }
                    }.buttonStyle(.borderedProminent).tint(subPal.accent).hubProminentForeground(disabled: recoveryBusy, activeForeground: subPal.text).controlSize(platformControlSize).disabled(recoveryBusy)
                }
            }.padding(12).frame(maxWidth: .infinity, alignment: .leading).background(p.busy.opacity(p.dark ? 0.14 : 0.10), in: RoundedRectangle(cornerRadius: 14, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(p.busy.opacity(0.45), lineWidth: 0.75))
        }
        if t.status == "paused_quota" {
            let quotaMsg = formatTaskStatusReason(t.statusReason, fallbackText: t.error, t: tVars)
            VStack(alignment: .leading, spacing: 8) {
                Text(quotaMsg.isEmpty ? hub.t("subBotQuotaPausedHint") : quotaMsg).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.pinkInk)
                Button(hub.t("subBotSwitchModelBtn")) { onSwitchModel() }
                    .buttonStyle(.borderedProminent)
                    .tint(subPal.accent)
                    .hubProminentForeground(activeForeground: subPal.text)
                    .controlSize(platformControlSize)
            }.padding(12).frame(maxWidth: .infinity, alignment: .leading).background(p.pink, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        } else if t.status != "paused_offline", t.recoveryState != "device_offline",
                  let localizedErr = { let s = formatTaskStatusReason(t.statusReason, fallbackText: t.error, t: tVars); return s.isEmpty ? nil : s }(),
                  !items.contains(where: { if case let .error(_, txt, _) = $0 { return txt == localizedErr || txt == t.error } else { return false } }) {
            StatusText(text: localizedErr)
        }
    }
}

private struct StageTaskComposerDock: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.hubCompact) private var compact
    let botId: String
    let taskId: String
    let task: BotTask?
    let running: Bool
    let inWideStage: Bool
    let subPal: BotPalette
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    let runtimeOverride: ChatRuntimeOverride?
    let openSettingsTrigger: Int
    @Binding var err: String
    @Binding var fallbackTask: BotTask?
    let onRefreshEvents: () async -> Void
    let onWillSend: () -> Void

    var body: some View {
        let t = task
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
                        wakeupTargetKind: "task",
                        wakeupTargetId: taskId,
                        contextTokensOverride: t?.lastContextTokens,
                        contextWindowTokensOverride: t?.contextWindowTokens ?? t?.lastContextWindowTokens,
                        onCustomCompact: {
                            let updated = try await hub.sendToTask(taskId, message: "/compact", mediaIds: [], mode: nil)
                            fallbackTask = updated
                            await onRefreshEvents()
                        },
                        allowRotate: false,
                        onCustomSendAttachments: { text, attachments, mode in
                            hub.sendTaskMessageWithOutbox(
                                botId: botId,
                                taskId: taskId,
                                text: text,
                                attachments: attachments,
                                mode: mode
                            ) { updated in
                                fallbackTask = updated
                            }
                        },
                        onCustomStop: {
                            let updated = try await hub.cancelTask(taskId)
                            fallbackTask = updated
                            await onRefreshEvents()
                        },
                        onCustomResumeQueue: {
                            let updated = try await hub.resumeTaskQueue(taskId)
                            fallbackTask = updated
                            await onRefreshEvents()
                        },
                        onCustomSteerQueueItem: { itemId in
                            let updated = try await hub.steerTaskQueueItem(taskId, itemId: itemId)
                            fallbackTask = updated
                            await onRefreshEvents()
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
                        onWillSend: onWillSend
                    )
                }
            }
            .frame(maxWidth: .infinity)
        }
    }
}

private struct StageTaskTimelineRenderState {
    let subBotLiveIdx: Int
    let lastAssistantIdx: Int
    let lastUnrepliedNonSteeredUserIdx: Int
    let visibleStamps: [String?]
    let subBotStatusFlags: [Bool]
}

private struct StageTaskTimelineScrollView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let botId: String
    let taskId: String
    let inWideStage: Bool
    let task: BotTask?
    let running: Bool
    let liveTool: String
    let items: [TaskStreamItem]
    let outboxEntries: [OutboxEntry]
    let botIndex: Int
    let botColor: String?
    let parentPal: BotPalette
    let subPal: BotPalette
    let avatarSeed: String
    let parentColorHex: String
    let permissionClamp: PermissionClampInfo?
    let landConflictFiles: [String]
    let landConflictBranch: String?
    let diffErr: String
    let landMsg: String
    let matchingApproval: PendingApproval?
    let matchingQuestion: PendingQuestion?
    let matchingSecret: PendingSecretRequest?
    let matchingTakeover: TakeoverRequest?
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    let runtimeOverride: ChatRuntimeOverride?
    let cancelling: Bool

    @Binding var expandedSteps: Set<String>
    @Binding var copiedId: String?
    @Binding var copyFeedbackCount: Int
    @Binding var feedbackCount: Int
    @Binding var recoveryBusy: Bool
    @Binding var err: String
    @Binding var fallbackTask: BotTask?
    @Binding var openSettingsTrigger: Int

    let onPreviewMedia: (MessageMedia) -> Void
    let onCancelTask: () -> Void
    let onRefreshEvents: () async -> Void

    @State private var awayFromBottom = false
    @State private var jumpToBottomSeq = 0
    @State private var scrollCtl = HubChatScrollController()
    @State private var visibleItemLimit = ChatTimelineWindow.initialLimit
    @State private var prependAnchor: HubScrollPrependAnchor? = nil
    @State private var isExpandingHistory = false
    @State private var expandResetTask: Task<Void, Never>?

    private func expandEarlierItems(totalCount: Int, contentHeight: Double, normalizedY: Double) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleItemLimit, totalCount: totalCount)
        guard nextLimit > visibleItemLimit else { return }
        isExpandingHistory = true
        prependAnchor = HubScrollPrependAnchor(seq: (prependAnchor?.seq ?? 0) + 1, prevContentHeight: contentHeight, prevNormalizedY: normalizedY)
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

    private func visibleStampTexts(items: [TaskStreamItem], startIdx: Int) -> [String?] {
        guard startIdx < items.count else { return [] }
        var prevMs: Int64? = nil
        if startIdx > 0 {
            for i in stride(from: startIdx - 1, through: 0, by: -1) {
                if let iso = items[i].createdAt, let ms = fastEpochMs(iso) { prevMs = ms; break }
            }
        }
        var stamps: [String?] = []
        stamps.reserveCapacity(items.count - startIdx)
        for idx in startIdx..<items.count {
            guard let curISO = items[idx].createdAt, let curMs = fastEpochMs(curISO) else { stamps.append(nil); continue }
            let show: Bool
            if idx == 0 || prevMs == nil { show = true } else if let prevMs { show = (curMs - prevMs) > 300_000 } else { show = false }
            prevMs = curMs
            if show { let lbl = fastFormatStamp(curISO); stamps.append(lbl.isEmpty ? nil : lbl) } else { stamps.append(nil) }
        }
        return stamps
    }

    private func makeRenderState(visibleItems: [TaskStreamItem], startIdx: Int) -> StageTaskTimelineRenderState {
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
        let lastAssistantIdx: Int = items.lastIndex(where: { if case .assistant = $0 { return true }; return false }) ?? -1
        let lastUnrepliedNonSteeredUserIdx: Int = {
            guard running else { return -1 }
            for i in stride(from: items.count - 1, through: max(0, lastAssistantIdx + 1), by: -1) {
                if case let .user(_, _, _, _, delegated, steered, _) = items[i], !delegated, !steered {
                    return i
                }
            }
            return -1
        }()
        let visibleStamps = visibleStampTexts(items: items, startIdx: startIdx)
        let subBotStatusFlags = computeVisibleUserStatusFlags(count: visibleItems.count + outboxEntries.count) { combinedIdx in
            if combinedIdx < visibleItems.count {
                let idx = startIdx + combinedIdx
                let hasSep = visibleStamps[combinedIdx] != nil || (running && idx == subBotLiveIdx)
                switch visibleItems[combinedIdx] {
                case let .user(_, _, _, _, delegated, steered, botReadAt):
                    if delegated { return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSep) }
                    let st: UserMessageDeliveryStatus = {
                        if lastAssistantIdx > idx { return .replied }
                        if !botReadAt.isEmpty { return running ? .processing : .delivered }
                        if running && !steered && idx == lastUnrepliedNonSteeredUserIdx { return .processing }
                        return .delivered
                    }()
                    return UserStatusVisibilityItem(
                        isUser: true,
                        statusKey: resolveUserMessageStatusGroupKey(sendStatus: nil, appliedMode: nil, durableStatus: st),
                        hasSeparatorBefore: hasSep
                    )
                case .steps, .assistant, .error:
                    return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSep)
                }
            } else {
                let outIdx = combinedIdx - visibleItems.count
                let entry = outboxEntries[outIdx]
                let hasSep = outIdx == 0 && running && subBotLiveIdx >= items.count
                if entry.status == .failed {
                    return UserStatusVisibilityItem(isUser: true, alwaysShow: true, hasSeparatorBefore: hasSep)
                }
                return UserStatusVisibilityItem(
                    isUser: true,
                    statusKey: resolveUserMessageStatusGroupKey(sendStatus: entry.status, appliedMode: entry.appliedMode, durableStatus: nil),
                    hasSeparatorBefore: hasSep
                )
            }
        }
        return StageTaskTimelineRenderState(
            subBotLiveIdx: subBotLiveIdx,
            lastAssistantIdx: lastAssistantIdx,
            lastUnrepliedNonSteeredUserIdx: lastUnrepliedNonSteeredUserIdx,
            visibleStamps: visibleStamps,
            subBotStatusFlags: subBotStatusFlags
        )
    }

    var body: some View {
        let t = task
        ScrollViewReader { proxy in
            let startIdx = ChatTimelineWindow.sliceStartIndex(totalCount: items.count, visibleLimit: visibleItemLimit)
            let visibleItems = startIdx > 0 ? Array(items[startIdx...]) : items
            let hasHiddenEarlier = startIdx > 0
            let renderState = makeRenderState(visibleItems: visibleItems, startIdx: startIdx)
            ScrollView(.vertical) {
                VStack(alignment: .leading, spacing: 16) {
                    if let clamp = permissionClamp {
                        StageTaskPermissionClampBanner(clamp: clamp, taskDeviceId: t?.deviceId, feedbackCount: $feedbackCount)
                    }
                    StageTaskWorktreeFeedbackBanner(
                        inForm: false,
                        landConflictFiles: landConflictFiles,
                        landConflictBranch: landConflictBranch,
                        diffErr: diffErr,
                        landMsg: landMsg
                    )
                    if hasHiddenEarlier {
                        HStack {
                            Spacer(minLength: 0)
                            ProgressView()
                                .controlSize(platformInlineProgressControlSize)
                                .padding(.vertical, 6)
                            Spacer(minLength: 0)
                        }
                        .onAppear {
                            if #unavailable(iOS 18.0, macOS 15.0), !scrollCtl.isPinnedToBottom, let firstId = visibleItems.first?.id { expandEarlierItemsLegacy(totalCount: items.count, anchorId: firstId, proxy: proxy) }
                        }
                    }
                    ForEach(Array(visibleItems.enumerated()), id: \.element.id) { offset, item in
                        let idx = startIdx + offset
                        StageTaskStreamItemRow(
                            botId: botId,
                            taskId: taskId,
                            botIndex: botIndex,
                            botColor: botColor,
                            item: item,
                            index: idx,
                            running: running,
                            showLiveBefore: running && idx == renderState.subBotLiveIdx,
                            stamp: renderState.visibleStamps[offset],
                            showUserStatus: renderState.subBotStatusFlags[offset],
                            lastAssistantIdx: renderState.lastAssistantIdx,
                            lastUnrepliedNonSteeredUserIdx: renderState.lastUnrepliedNonSteeredUserIdx,
                            avatarSeed: avatarSeed,
                            parentColorHex: parentColorHex,
                            scrollCtl: scrollCtl,
                            expandedSteps: $expandedSteps,
                            copiedId: $copiedId,
                            copyFeedbackCount: $copyFeedbackCount,
                            onPreviewMedia: onPreviewMedia
                        )
                    }
                    if running && renderState.subBotLiveIdx >= items.count { SubBotLiveStatusView(taskId: taskId, avatarSeed: avatarSeed, parentColorHex: parentColorHex, scrollCtl: scrollCtl) }
                    ForEach(Array(outboxEntries.enumerated()), id: \.element.id) { outIdx, outboxEntry in
                        StageTaskOutboxRowView(
                            botId: botId,
                            taskId: taskId,
                            botIndex: botIndex,
                            botColor: botColor,
                            task: t,
                            subPal: subPal,
                            entry: outboxEntry,
                            showStatus: renderState.subBotStatusFlags[visibleItems.count + outIdx],
                            feedbackCount: $feedbackCount,
                            err: $err,
                            fallbackTask: $fallbackTask,
                            onPreviewMedia: onPreviewMedia,
                            onRefreshEvents: onRefreshEvents
                        )
                    }
                    StageTaskTimelineInteractiveFooterView(
                        botId: botId,
                        taskId: taskId,
                        inWideStage: inWideStage,
                        task: t,
                        running: running,
                        items: items,
                        parentPal: parentPal,
                        subPal: subPal,
                        matchingApproval: matchingApproval,
                        matchingQuestion: matchingQuestion,
                        matchingSecret: matchingSecret,
                        matchingTakeover: matchingTakeover,
                        cancelling: cancelling,
                        feedbackCount: $feedbackCount,
                        recoveryBusy: $recoveryBusy,
                        err: $err,
                        fallbackTask: $fallbackTask,
                        openSettingsTrigger: $openSettingsTrigger,
                        onCancelTask: onCancelTask,
                        onRefreshEvents: onRefreshEvents
                    )
                    Color.clear.frame(height: 1).id("__subchat_bottom__")
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 16)
                .frame(maxWidth: 760 + 32)
                .frame(maxWidth: .infinity)
            }
            .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal).hubChatScrollAnchor().scrollDismissesKeyboard(.interactively).hubDismissKeyboardOnTap().hubChatScrollEngine(
                trigger: jumpToBottomSeq,
                controller: scrollCtl,
                prependAnchor: prependAnchor,
                reduceMotion: reduceMotion,
                bottomId: "__subchat_bottom__",
                fallbackProxy: proxy,
                observer: HubChatScrollObserverCallbacks(
                    onPinChanged: { pinned in
                        if !scrollCtl.isJumpingToLatest && !isExpandingHistory {
                            scrollCtl.isPinnedToBottom = pinned
                            if pinned && awayFromBottom {
                                withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) { awayFromBottom = false }
                            }
                        }
                    },
                    onContentHeightChanged: {
                        if !isExpandingHistory && ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) { scrollCtl.scrollToEdge(.bottom, animated: false) }
                    },
                    onScrollZoneChanged: { zone in
                        guard !scrollCtl.isJumpingToLatest else { return }
                        let next = ChatSearchLogic.nextAwayFromBottom(current: awayFromBottom, zone: zone)
                        if next != awayFromBottom {
                            withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) { awayFromBottom = next }
                        }
                    },
                    onUserScrollStart: {
                        scrollCtl.cancelAutoScroll()
                        if scrollCtl.isJumpingToLatest { scrollCtl.cancelJumpToLatest() }
                    },
                    onUserScrollStateChanged: { active in
                        scrollCtl.isUserScrolling = active
                        if active { scrollCtl.cancelAutoScroll() }
                    },
                    onNearTop: { contentHeight, normalizedY in
                        guard hasHiddenEarlier, !scrollCtl.isPinnedToBottom, !scrollCtl.isJumpingToLatest, !isExpandingHistory else { return }
                        expandEarlierItems(totalCount: items.count, contentHeight: contentHeight, normalizedY: normalizedY)
                    }
                )
            )
            .overlay(alignment: .bottom) {
                HStack(spacing: 0) {
                    Spacer(minLength: 0)
                    if awayFromBottom {
                        ChatJumpToLatestButton(newCount: 0) {
                            scrollCtl.jumpSettleTask?.cancel()
                            scrollCtl.isPinnedToBottom = true; scrollCtl.isUserScrolling = false; scrollCtl.isJumpingToLatest = true
                            withAnimation(reduceMotion ? .easeOut(duration: 0.12) : .easeOut(duration: 0.18)) { awayFromBottom = false }
                            jumpToBottomSeq += 1
                            scrollCtl.jumpSettleTask = Task { @MainActor in
                                try? await Task.sleep(for: .milliseconds(reduceMotion ? 120 : 420))
                                guard !Task.isCancelled else { return }; scrollCtl.isJumpingToLatest = false
                            }
                        }.transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.85)).combined(with: .move(edge: .bottom)))
                    }
                }.frame(maxWidth: 760).padding(.horizontal, 16).padding(.bottom, 10).frame(maxWidth: .infinity).allowsHitTesting(awayFromBottom)
            }.onChange(of: items.count) { _, _ in
                guard ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) else { return }
                scrollCtl.scrollToEdge(.bottom, animated: false)
            }.onChange(of: hub.taskLiveChannel(taskId).events.count) { _, _ in
                guard ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) else { return }
                scrollCtl.scrollToEdge(.bottom, animated: false)
            }.onChange(of: hub.taskOutbox[taskId]?.count ?? 0) { _, _ in
                guard ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) else { return }
                scrollCtl.scrollToEdge(.bottom, animated: false)
            }.onChange(of: liveTool) { _, _ in
                if running && ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) { scrollCtl.scrollToEdge(.bottom, animated: false) }
            }
            .onDisappear {
                scrollCtl.cancelAllTasks()
                expandResetTask?.cancel()
                expandResetTask = nil; isExpandingHistory = false
            }
            .hubFloatingComposerBar(isPresented: !err.isEmpty || t?.canAcceptMessages == true, fadeColor: p.page) {
                StageTaskComposerDock(
                    botId: botId,
                    taskId: taskId,
                    task: t,
                    running: running,
                    inWideStage: inWideStage,
                    subPal: subPal,
                    commands: commands,
                    pendingDrop: pendingDrop,
                    runtimeOverride: runtimeOverride,
                    openSettingsTrigger: openSettingsTrigger,
                    err: $err,
                    fallbackTask: $fallbackTask,
                    onRefreshEvents: onRefreshEvents,
                    onWillSend: {
                        scrollCtl.cancelJumpToLatest()
                        scrollCtl.isPinnedToBottom = true
                        scrollCtl.isUserScrolling = false
                        awayFromBottom = false
                    }
                )
            }
        }
    }
}

private struct StageTaskTimelineInteractiveFooterView: View {
    @Environment(HubStore.self) private var hub

    let botId: String
    let taskId: String
    let inWideStage: Bool
    let task: BotTask?
    let running: Bool
    let items: [TaskStreamItem]
    let parentPal: BotPalette
    let subPal: BotPalette
    let matchingApproval: PendingApproval?
    let matchingQuestion: PendingQuestion?
    let matchingSecret: PendingSecretRequest?
    let matchingTakeover: TakeoverRequest?
    let cancelling: Bool

    @Binding var feedbackCount: Int
    @Binding var recoveryBusy: Bool
    @Binding var err: String
    @Binding var fallbackTask: BotTask?
    @Binding var openSettingsTrigger: Int

    let onCancelTask: () -> Void
    let onRefreshEvents: () async -> Void

    var body: some View {
        let t = task
        Group {
            if let apr = matchingApproval { ApprovalCardView(approval: apr, pal: parentPal) }
            if let q = matchingQuestion { QuestionCardView(question: q, pal: parentPal) }
            if let sec = matchingSecret {
                HStack {
                    SecretRequestCardView(request: sec, showTaskOrigin: false)
                    Spacer(minLength: 0)
                }
            }
            if let to = matchingTakeover {
                StageTaskTakeoverCardView(botId: botId, task: t, takeover: to, feedbackCount: $feedbackCount)
            }
            if let t {
                StageTaskStatusBannersView(
                    botId: botId,
                    task: t,
                    items: items,
                    subPal: subPal,
                    cancelling: cancelling,
                    recoveryBusy: $recoveryBusy,
                    err: $err,
                    fallbackTask: $fallbackTask,
                    onCancelTask: onCancelTask,
                    onSwitchModel: {
                        feedbackCount += 1
                        openSettingsTrigger += 1
                    }
                )
            }
            let rawTaskQueuedItems = t?.queuedItems ?? []
            let filteredTaskQueuedItems = filterUnpersistedTaskQueuedItems(rawTaskQueuedItems, events: hub.taskLiveChannel(taskId).events)
            let filteredTaskQueuedCount = rawTaskQueuedItems.isEmpty
                ? (t?.queued ?? 0)
                : visibleUserQueuedItems(filteredTaskQueuedItems).count
            QueuedTrayView(
                items: filteredTaskQueuedItems,
                queuedCount: filteredTaskQueuedCount,
                queueHeld: t?.queueHeld == true,
                running: running,
                supportsSteer: t?.supportsSteer == true,
                accent: subPal.accent,
                accentText: subPal.text,
                soft: subPal.soft,
                ink: subPal.ink,
                inSidebar: inWideStage,
                subBotStyle: true,
                wakeups: hub.pendingWakeups(targetKind: "task", targetId: taskId),
                outboxEntries: hub.taskOutbox[taskId] ?? [],
                onResume: {
                    let updated = try await hub.resumeTaskQueue(taskId)
                    fallbackTask = updated
                    await onRefreshEvents()
                },
                onSteerItem: { itemId in
                    let updated = try await hub.steerTaskQueueItem(taskId, itemId: itemId)
                    fallbackTask = updated
                    await onRefreshEvents()
                    if let mode = updated.appliedMode, !mode.isEmpty { return mode }
                    if let remaining = updated.queuedItems?.first(where: { $0.id == itemId }) {
                        return remaining.mode
                    }
                    return nil
                },
                onEditItem: { itemId, text in
                    let updated = try await hub.updateTaskQueueItem(taskId, itemId: itemId, text: text)
                    fallbackTask = updated
                },
                onDeleteItem: { itemId in
                    let updated = try await hub.deleteTaskQueueItem(taskId, itemId: itemId)
                    fallbackTask = updated
                },
                onFireWakeup: { id in
                    _ = try await hub.fireWakeupNow(id: id, targetKind: "task", targetId: taskId)
                },
                onCancelWakeup: { id in
                    try await hub.cancelWakeup(id: id, targetKind: "task", targetId: taskId)
                },
                errText: $err
            )
        }
    }
}

private struct StageTaskOutboxRowView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact

    let botId: String
    let taskId: String
    let botIndex: Int
    let botColor: String?
    let task: BotTask?
    let subPal: BotPalette
    let entry: OutboxEntry
    var showStatus: Bool = true
    @Binding var feedbackCount: Int
    @Binding var err: String
    @Binding var fallbackTask: BotTask?
    let onPreviewMedia: (MessageMedia) -> Void
    let onRefreshEvents: () async -> Void

    var body: some View {
        let userImages = entry.media.filter(\.isImage)
        let userFiles = entry.media.filter { !$0.isImage }
        let hasText = !entry.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let showBox = hasText || !userFiles.isEmpty
        let linkInk = p.botCollab(botId, max(0, botIndex), custom: botColor).ink
        let clock = fastFormatShortTime(entry.createdAt)
        let isFailed = entry.status == .failed
        let isSending = entry.status == .sending
        let isAcceptedQueued = entry.status == .acceptedQueued
        let isAcceptedDurablePending = entry.status == .acceptedDurablePending
        let rawErr = fastTrimWhitespace(entry.error ?? "")
        let showErrDetail = !rawErr.isEmpty && rawErr != hub.t("msgSendFailed") && rawErr != hub.t("msgSendFailedTapRetry")
        let failedCaption = showErrDetail ? "\(hub.t("msgSendFailedTapRetry")) · \(rawErr)" : hub.t("msgSendFailedTapRetry")
        let rowBg: Color = isAcceptedQueued ? subPal.soft.opacity(0.65) : p.s1
        VStack(alignment: .leading, spacing: 6) {
            if !userImages.isEmpty {
                UserImageThumbStrip(images: userImages, alignment: .leading, onPreviewMedia: onPreviewMedia)
                    .opacity(isSending ? 0.78 : 1.0)
            }
            if showBox || isFailed || isSending || isAcceptedQueued || isAcceptedDurablePending {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        if isFailed {
                            Button {
                                feedbackCount += 1
                                hub.retryFailedTaskMessage(taskId: taskId, clientMsgId: entry.clientMsgId) { updated in
                                    fallbackTask = updated
                                }
                            } label: {
                                Image(systemName: "exclamationmark.circle.fill")
                                    .font(AppFont.font(.cardTitle))
                                    .foregroundStyle(p.danger)
                                    .hubTouchTarget()
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(hub.t("msgRetrySend"))
                            .help(hub.t("msgRetrySend"))
                        }
                        Text(hub.t("subBotYou")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2)
                        if isFailed || showStatus {
                            if isSending {
                                HStack(spacing: 4) {
                                    ProgressView().controlSize(platformInlineProgressControlSize)
                                    Text(hub.t("msgSending")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                }
                            } else if isFailed {
                                Text(hub.t("msgSendFailed")).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.danger)
                            } else if isAcceptedQueued {
                                let queuedKey = entry.appliedMode == "queued_front" ? "msgStatusQueuedFront" : "queueItemQueued"
                                HStack(spacing: 5) {
                                    Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                                    Text(hub.t(queuedKey)).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                }
                            } else if isAcceptedDurablePending {
                                Text(hub.t("msgStatusDelivered")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                            }
                        }
                        Spacer(minLength: 8)
                        if !clock.isEmpty { Text(clock).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                    }
                    if hasText {
                        if !userImages.isEmpty {
                            UserMessageInlineText(text: entry.text, images: userImages, linkColor: linkInk, onPreviewMedia: onPreviewMedia).frame(maxWidth: .infinity, alignment: .leading)
                        } else {
                            Text(entry.text).font(AppFont.font(.body)).foregroundStyle(p.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                    if !userFiles.isEmpty {
                        MessageMediaGrid(media: userFiles, hideImages: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in router.openMediaAttachment(botId: botId, media: m, compact: compact, verticalIsCompact: verticalCompact) })
                    }
                    if isFailed {
                        Button {
                            feedbackCount += 1
                            hub.retryFailedTaskMessage(taskId: taskId, clientMsgId: entry.clientMsgId) { updated in
                                fallbackTask = updated
                            }
                        } label: {
                            Text(failedCaption)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.danger)
                                .lineLimit(2)
                                .frame(minHeight: platformMinHitTarget, alignment: .leading)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        .padding(.vertical, platformIsTouch ? -10 : -4)
                        .accessibilityLabel(hub.t("msgRetrySend"))
                        .help(showErrDetail ? rawErr : hub.t("msgSendFailedTapRetry"))
                    }
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(rowBg, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .overlay {
                    if isAcceptedQueued {
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .stroke(subPal.ink.opacity(0.60), style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                    }
                }
                .opacity(isSending ? 0.78 : 1.0)
                .contextMenu {
                    if isFailed {
                        Button {
                            feedbackCount += 1
                            hub.retryFailedTaskMessage(taskId: taskId, clientMsgId: entry.clientMsgId) { updated in
                                fallbackTask = updated
                            }
                        } label: {
                            Label(hub.t("msgRetrySend"), systemImage: "arrow.clockwise")
                        }
                    }
                    if isAcceptedQueued, let qid = entry.queueItemId, qid > 0 {
                        let steerLbl = (task.map { isSubBotRunning($0.status) } == true && task?.supportsSteer != true)
                            ? hub.t("sendSteerQueuedFront")
                            : hub.t("queueSteerNow")
                        Button {
                            Task {
                                do {
                                    let updated = try await hub.steerTaskQueueItem(taskId, itemId: qid)
                                    fallbackTask = updated
                                    await onRefreshEvents()
                                } catch { err = errText(error, hub.t("opFailed")) }
                            }
                        } label: {
                            Label(steerLbl, systemImage: "arrow.up")
                        }
                    }
                    if hasText {
                        Button { copyToClipboard(entry.text) } label: {
                            Label(hub.t("copy"), systemImage: "doc.on.doc")
                        }
                    }
                    if isAcceptedQueued, let qid = entry.queueItemId, qid > 0 {
                        Button(role: .destructive) {
                            Task {
                                do {
                                    let updated = try await hub.deleteTaskQueueItem(taskId, itemId: qid)
                                    fallbackTask = updated
                                } catch { err = errText(error, hub.t("opFailed")) }
                            }
                        } label: {
                            Label(hub.t("queueDelete"), systemImage: "trash")
                        }
                    }
                    if isFailed {
                        Button(role: .destructive) {
                            feedbackCount += 1
                            hub.deleteFailedTaskMessage(taskId: taskId, clientMsgId: entry.clientMsgId)
                        } label: {
                            Label(hub.t("msgDeleteFailed"), systemImage: "trash")
                        }
                    }
                }
            }
        }
    }
}

private struct StageTaskTakeoverCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    let botId: String
    let task: BotTask?
    let takeover: TakeoverRequest
    @Binding var feedbackCount: Int
    @State private var resolvingTakeover = false

    var body: some View {
        let reasonText = (takeover.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTarget = StageStateOps.resolveTakeoverTarget(takeover: takeover, task: task)
        let deviceLabel = StageStateOps.resolveTakeoverDeviceName(takeover: takeover, task: task, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text(hub.t("takeoverWaitingBadge")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).fixedSize().padding(.horizontal, 8).padding(.vertical, 3).background(p.busy.opacity(0.16), in: Capsule())
                if !deviceLabel.isEmpty { Text(deviceLabel).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) }
                Spacer(minLength: 4)
                Image(systemName: "hand.raised.fill").font(AppFont.font(.secondary)).foregroundStyle(p.busyInk).accessibilityHidden(true)
            }
            Text(reasonText.isEmpty ? hub.t("taskWaitingTakeoverTitle") : reasonText).font(AppFont.font(.body)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
            FlowLayout(spacing: 8) {
                Button(hub.t("subBotHandleAction")) {
                    feedbackCount += 1
                    router.openDesktop(resolvedTarget, botId: botId)
                }
                .buttonStyle(.borderedProminent)
                .tint(p.busy)
                .hubProminentForeground(activeForeground: p.onBusy)
                .controlSize(platformControlSize)
                Button(hub.t("resumeShort")) {
                    guard !resolvingTakeover else { return }; feedbackCount += 1; resolvingTakeover = true
                    Task {
                        defer { resolvingTakeover = false }; try? await hub.resolveTakeover(takeover.id)
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(resolvingTakeover)
                Button(hub.t("cancel")) {
                    guard !resolvingTakeover else { return }; feedbackCount += 1; resolvingTakeover = true
                    Task {
                        defer { resolvingTakeover = false }; try? await hub.cancelTakeover(takeover.id)
                    }
                }
                .buttonStyle(.bordered)
                .tint(p.text2)
                .controlSize(platformControlSize)
                .disabled(resolvingTakeover)
            }
        }.padding(14).frame(maxWidth: .infinity, alignment: .leading).background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(p.s2, lineWidth: 0.5))
    }
}

private struct StageTaskPermissionClampBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    let clamp: PermissionClampInfo
    let taskDeviceId: String?
    @Binding var feedbackCount: Int

    var body: some View {
        let bannerText = formatPermissionClampBannerText(clamp) { key, vars in hub.t(key, vars) }
        let targetDeviceId = clamp.deviceId ?? taskDeviceId
        let content = HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.busyInk)
                .accessibilityHidden(true)
            Text(bannerText)
                .font(AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)
        }
        Group {
            if clamp.isParentCeiling {
                content
            } else {
                HubAdaptiveBannerRow {
                    content
                } actions: {
                    Button(hub.t("taskPermClampedOpenDevice")) {
                        feedbackCount += 1
                        router.openDeviceSettings(deviceId: targetDeviceId, compact: compact)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.busy.opacity(p.dark ? 0.14 : 0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(p.busy.opacity(0.45), lineWidth: 0.75))
    }
}

private struct StageTaskWorktreeFeedbackBanner: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let inForm: Bool
    let landConflictFiles: [String]
    let landConflictBranch: String?
    let diffErr: String
    let landMsg: String

    var body: some View {
        if !landConflictFiles.isEmpty {
            let content = VStack(alignment: .leading, spacing: 6) {
                Label(hub.t("taskLandConflictTitle", ["n": landConflictFiles.count]), systemImage: "exclamationmark.triangle.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(inForm ? p.danger : p.pinkInk)
                if let br = landConflictBranch, !br.isEmpty { Text("\(hub.t("taskWorktreeBranch")): \(br)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.middle) }
                if !diffErr.isEmpty { Text(diffErr).font(AppFont.font(.caption)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true) }
                VStack(alignment: .leading, spacing: 3) {
                    ForEach(landConflictFiles, id: \.self) { file in Text(file).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) }
                }
            }.frame(maxWidth: .infinity, alignment: .leading)
            if inForm {
                content
            } else {
                content.padding(12).background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        } else if !diffErr.isEmpty {
            StatusText(text: diffErr)
        }
        if !landMsg.isEmpty {
            if inForm {
                StatusText(text: landMsg, error: false)
            } else {
                Label(landMsg, systemImage: "checkmark.circle.fill").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.sageInk).padding(.horizontal, 12).padding(.vertical, 8).frame(maxWidth: .infinity, alignment: .leading).background(p.sage, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
    }
}

private struct StageTaskWorktreeConfirmSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let action: StageTaskWorktreeConfirmAction
    let task: BotTask
    let landing: Bool
    let rollingBack: Bool
    @Binding var landRemoveWorktree: Bool
    @Binding var rollbackRemoveWorktree: Bool
    @Binding var feedbackCount: Int
    let onPerformLand: (Bool) async -> Void
    let onPerformRollback: (Bool) async -> Void
    let onDismiss: () -> Void

    var body: some View {
        let displayName = subBotLabel(task)
        let isLand = action == .land
        let title = isLand
            ? hub.t("taskLandConfirmTitle", ["title": displayName])
            : hub.t("taskRollbackConfirmTitle", ["title": displayName])
        let desc = isLand ? hub.t("taskLandConfirmDesc") : hub.t("taskRollbackConfirmDesc")
        let actionLabel = isLand ? hub.t("taskLandBtn") : hub.t("taskRollbackBtn")
        let isBusy = isLand ? landing : rollingBack
        let showRemoveWorktreeToggle = isLand || task.isolation == "worktree" || !(task.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !(task.effectiveWorktreeBranch ?? "").isEmpty
        HubSheetScaffold(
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
                    if isLand { await onPerformLand(landRemoveWorktree) } else { await onPerformRollback(rollbackRemoveWorktree) }
                    onDismiss()
                }
            }
        ) {
            Form {
                Section {
                    Text(desc).font(AppFont.font(.secondary)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true)
                    if showRemoveWorktreeToggle {
                        Toggle(hub.t(isLand ? "taskLandRemoveWorktree" : "taskRollbackRemoveWorktree"), isOn: isLand ? $landRemoveWorktree : $rollbackRemoveWorktree).tint(p.sageInk)
                    }
                }
            }.hubForm()
        }
    }
}

private struct StageTaskInspectorSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    let taskId: String
    let task: BotTask
    let subPal: BotPalette
    let diff: TaskDiffResult?
    let diffLoading: Bool
    let diffErr: String
    let landConflictFiles: [String]
    let landConflictBranch: String?
    let landMsg: String
    let hasWorktreeInfo: Bool
    let canLand: Bool
    let canRollback: Bool
    let landing: Bool
    let rollingBack: Bool
    @Binding var patchOpen: Bool
    @Binding var landRemoveWorktree: Bool
    @Binding var rollbackRemoveWorktree: Bool
    @Binding var feedbackCount: Int
    let onLoadDiff: (Bool) async -> Void
    let onPerformLand: (Bool) async -> Void
    let onPerformRollback: (Bool) async -> Void
    let onDismiss: () -> Void

    @State private var inspectorWorktreeConfirm: StageTaskWorktreeConfirmAction?
    @ScaledMetric(relativeTo: .caption) private var gitStatusColWidth: CGFloat = 24

    var body: some View {
        let t = task
        let dev = taskDeviceLabel(t.deviceId, nodes: hub.nodes) ?? hub.selfDeviceDisplayName
        let files = diff?.files ?? []
        let patch = diff?.patch ?? ""
        let resolvedBranch: String? = {
            if let db = diff?.branch?.trimmingCharacters(in: .whitespacesAndNewlines), !db.isEmpty { return db }
            return t.effectiveWorktreeBranch
        }()
        let resolvedWorktreePath: String? = {
            if let dp = diff?.worktreePath?.trimmingCharacters(in: .whitespacesAndNewlines), !dp.isEmpty { return dp }
            if let tp = t.worktreePath?.trimmingCharacters(in: .whitespacesAndNewlines), !tp.isEmpty { return tp }
            return nil
        }()
        let showDiffSection = hasWorktreeInfo || !landMsg.isEmpty || !diffErr.isEmpty || !landConflictFiles.isEmpty
        HubSheetScaffold(title: hub.t("subBotDetailsTitle"), onClose: onDismiss) {
            Form {
                if showDiffSection {
                    Section(hub.t("taskDiffTitle")) {
                        StageTaskWorktreeFeedbackBanner(
                            inForm: true,
                            landConflictFiles: landConflictFiles,
                            landConflictBranch: landConflictBranch,
                            diffErr: diffErr,
                            landMsg: landMsg
                        )
                        if diff?.truncated == true { Label(hub.t("taskDiffTruncated"), systemImage: "exclamationmark.triangle.fill").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.busy) }
                        if hasWorktreeInfo {
                            if diffLoading && diff == nil { ProgressView() } else if files.isEmpty && patch.isEmpty { Text(hub.t("taskDiffEmpty")).font(AppFont.font(.secondary)).foregroundStyle(.secondary) } else {
                                ForEach(files) { f in
                                    let st = f.status ?? ""
                                    HStack(spacing: 8) {
                                        Text(st.isEmpty ? "M" : st).font(AppFont.font(.caption, weight: .bold, design: .monospaced)).foregroundStyle(p.text2).frame(minWidth: gitStatusColWidth); Text(f.path).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text).lineLimit(1).truncationMode(.middle); Spacer(minLength: 4); if (f.additions ?? 0) > 0 || (f.deletions ?? 0) > 0 { Text("+\(f.additions ?? 0) -\(f.deletions ?? 0)").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute) } else if f.binary == true { Text(hub.t("taskBinaryBadge")).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute) }
                                    }
                                }
                                if !patch.isEmpty {
                                    DisclosureGroup(hub.t(patchOpen ? "taskDiffHidePatch" : "taskDiffShowPatch"), isExpanded: $patchOpen) {
                                        ScrollView([.horizontal, .vertical]) { Text(patch).font(AppFont.font(.caption, design: .monospaced)).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading) }.frame(maxHeight: 280)
                                    }
                                }
                            }
                            FlowLayout(spacing: 8) {
                                Button(hub.t("taskDiffRefresh")) {
                                    feedbackCount += 1; Task { await onLoadDiff(true) }
                                }.buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(diffLoading)
                                if canLand {
                                    Button(hub.t("taskLandBtn")) { feedbackCount += 1; landRemoveWorktree = true; inspectorWorktreeConfirm = .land }.buttonStyle(.borderedProminent).tint(subPal.accent).hubProminentForeground(disabled: landing, activeForeground: subPal.text)
                                    .controlSize(platformControlSize)
                                    .disabled(landing)
                                }
                                if canRollback {
                                    Button(hub.t("taskRollbackBtn"), role: .destructive) { feedbackCount += 1; rollbackRemoveWorktree = false; inspectorWorktreeConfirm = .rollback }.buttonStyle(.bordered)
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
                            LabeledContent(hub.t("taskRoutingLabel")) { Tag(text: routing.modeLabel, bg: routing.isRemote ? p.lilac : p.s1, fg: routing.isRemote ? p.lilacInk : p.text2) }; if let summary = routing.summary { Text(summary).font(AppFont.font(.caption)).foregroundStyle(p.mute) }
                        }
                        if let host = routing.agentHost { LabeledContent(hub.t("taskRoutingAgentHost"), value: host) }
                        if let target = routing.targetDevice { LabeledContent(hub.t("taskRoutingTargetDevice"), value: target) }
                    } else if !dev.isEmpty { LabeledContent(hub.t("taskDeviceLabel"), value: dev) }
                    if let h = t.harness, !h.isEmpty { LabeledContent(hub.t("taskHarnessLabel"), value: h) }; if let m = t.model, !m.isEmpty { LabeledContent(hub.t("taskModelLabel"), value: m) }
                    if let clamp = resolveTaskPermissionClamp(task: t, events: hub.taskLiveChannel(taskId).events) {
                        VStack(alignment: .leading, spacing: 6) {
                            LabeledContent(hub.t("permMode")) {
                                Text(formatPermissionClampDetailText(clamp) { key, vars in hub.t(key, vars) })
                                    .foregroundStyle(p.busyInk)
                                    .multilineTextAlignment(.trailing)
                            }
                            if !clamp.isParentCeiling {
                                Button(hub.t("taskPermClampedOpenDevice")) {
                                    onDismiss()
                                    router.openDeviceSettings(deviceId: clamp.deviceId ?? t.deviceId, compact: compact)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                        }
                    } else if let pm = t.permissionMode, !pm.isEmpty {
                        let norm = hub.clampPermissionMode(pm, harnessId: t.harness ?? "")
                        LabeledContent(hub.t("permMode"), value: hub.t("permMode_\(norm)"))
                    }
                    if let iso = t.isolation, !iso.isEmpty {
                        let isoLabel: String = {
                            switch iso { case "worktree": return hub.t("rippleIsolationWorktree"); case "current": return hub.t("rippleIsolationShared"); default: return iso }
                        }()
                        LabeledContent(hub.t("rippleMemberIsolationLabel"), value: isoLabel)
                    }
                    if let br = resolvedBranch, !br.isEmpty {
                        LabeledContent(hub.t("taskWorktreeBranch")) { Text(br).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute).lineLimit(1).truncationMode(.middle).textSelection(.enabled) }
                    }
                    if let wt = resolvedWorktreePath, !wt.isEmpty {
                        LabeledContent(hub.t("taskWorktreePath")) { Text(wt).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute).lineLimit(2).truncationMode(.middle).textSelection(.enabled) }
                    }
                    if let wd = t.workdir, !wd.isEmpty {
                        LabeledContent(hub.t("taskWorkdirLabel")) { Text(wd).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute).lineLimit(2).truncationMode(.middle).textSelection(.enabled) }
                    }
                    if let d = t.delivery, !d.isEmpty {
                        let deliveryLabel: String = {
                            switch d { case "receipt": return hub.t("taskDeliveryReceipt"); case "wake": return hub.t("taskDeliveryWake"); case "silent": return hub.t("taskDeliverySilent"); default: return d }
                        }()
                        LabeledContent(hub.t("taskDeliveryLabel"), value: deliveryLabel)
                    }
                    if let cost = t.costUsd, cost > 0 { LabeledContent(hub.t("statCost"), value: String(format: "$%.4f", cost)) }
                    if (t.inputTokens ?? 0) > 0 || (t.outputTokens ?? 0) > 0 {
                        LabeledContent(hub.t("taskTokensLabel"), value: "\(t.inputTokens ?? 0) / \(t.outputTokens ?? 0)")
                    }
                }
            }.hubForm()
        }
        .sheet(item: $inspectorWorktreeConfirm) { action in
            StageTaskWorktreeConfirmSheet(
                action: action,
                task: t,
                landing: landing,
                rollingBack: rollingBack,
                landRemoveWorktree: $landRemoveWorktree,
                rollbackRemoveWorktree: $rollbackRemoveWorktree,
                feedbackCount: $feedbackCount,
                onPerformLand: onPerformLand,
                onPerformRollback: onPerformRollback,
                onDismiss: { inspectorWorktreeConfirm = nil }
            )
            .hubSheetFrame(width: 440, height: 280)
        }
    }
}
