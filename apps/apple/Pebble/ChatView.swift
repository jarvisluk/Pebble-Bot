import SwiftUI

struct ChatView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String
    var inDesktopSidebar = false
    var showSidebarHeader = false
    var onSelectBot: ((String) -> Void)? = nil
    var onCloseSidebar: (() -> Void)? = nil

    @State private var sendErr = ""
    @State private var previewMedia: MessageMedia?
    @State private var commands: [SlashCommandItem] = []
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var chatDropTargeted = false
    @State private var departingInterim: DepartingInterimSnapshot? = nil
    @State private var heldFinalMsgId: String? = nil
    @State private var userSendSeq = 0
    @State private var scrollCtl = HubChatScrollController()
    @State private var liveInterimBox = LiveInterimCacheBox()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var searchQuery = ""
    @State private var searchPresented = false
    @State private var searchFocusSeq = 0
    @State private var searchHits: [ChatHistoryHit] = []
    @State private var searchPhase: ChatSearchPhase = .idle
    @State private var searchCurrent = -1
    @State private var searchResultsVisible = true
    @State private var searchJump: SearchJump?
    @State private var searchFeedbackSeq = 0
    @State private var flashEntryId: String?
    @State private var flashVisible = false
    @State private var flashSeq = 0
    @State private var awayFromBottom = false
    @State private var newSinceBaseline: Set<String>?
    @State private var jumpLatestFeedbackSeq = 0
    @State private var jumpToBottomSeq = 0
    @State private var visibleRowLimit = ChatTimelineWindow.initialLimit
    @State private var prependAnchor: HubScrollPrependAnchor? = nil
    @State private var isExpandingHistory = false
    @State private var expandResetTask: Task<Void, Never>? = nil
    @State private var takeoverExpanded = false
    @State private var expandedTakeoverId: String? = nil
    @State private var showSyncIndicator = false

    private final class LiveInterimCacheBox {
        var value: (turnId: String, sessionId: String?, turn: Int?, startedAt: Int64?, kind: String, text: String, plan: LiveTurnPlan?, lastTool: String, prevCount: Int, prevLastAssistantId: String?)? = nil
    }

    private struct SearchJump: Equatable {
        let seq: Int
        let entryId: String
    }

    private struct SearchKey: Equatable {
        let botId: String
        let query: String
    }

    private struct TimelineRow: Identifiable {
        let entry: TimelineEntry
        let stampVisible: Bool
        let switchedSide: Bool
        var id: String { entry.id }
    }

    private enum TimelineEntry: Identifiable {
        case message(ChatMessage)
        case collab(id: String, peerId: String, items: [ChatMessage], createdAt: String?)

        var id: String {
            switch self {
            case let .message(m): return m.id
            case let .collab(id, _, _, _): return id
            }
        }
        var createdAt: String? {
            switch self {
            case let .message(m): return m.createdAt
            case let .collab(_, _, _, ts): return ts
            }
        }
        var endCreatedAt: String? {
            switch self {
            case let .message(m): return m.createdAt
            case let .collab(_, _, items, ts): return items.last?.createdAt ?? ts
            }
        }
    }

    private func liveTurnInsertIndex(in entries: [TimelineEntry]) -> Int {
        let ch = hub.botLiveChannel(botId)
        let effectiveLive: LiveTurn? = ch.liveTurnActive
            ? LiveTurn(
                turnId: ch.liveTurnId,
                sessionId: ch.liveSessionId,
                turn: ch.liveTurnNum,
                startedAt: ch.liveStartedAt
            )
            : departingInterim.map { dep in
                LiveTurn(
                    turnId: dep.id,
                    sessionId: dep.sessionId,
                    turn: dep.turn,
                    startedAt: dep.startedAt
                )
            }
        return findLiveTurnInsertIndex(
            count: entries.count,
            messageAt: { idx in
                if case let .message(m) = entries[idx] { return m }
                return nil
            },
            collabMessageAt: { idx in
                if case let .collab(_, _, items, _) = entries[idx] { return items.last }
                return nil
            },
            live: effectiveLive,
            isBusy: (bot?.isBusy ?? false) || departingInterim != nil,
            queuedCount: 0,
            isCompacting: bot?.isCompacting == true
        )
    }

    private var timelineEntries: [TimelineEntry] {
        var entries: [TimelineEntry] = []
        var brokeCollabChain = false
        for m in orderMessagesForDisplay(list) {
            if m.role == "context_rotation" {
                brokeCollabChain = true
                if hub.showContextStatsInChat(for: botId) || m.rotation?.reason == "auto_compact" {
                    entries.append(.message(m))
                }
                continue
            }
            if m.role == "bot_out" || m.role == "bot_in" {
                let rawPeer = (m.role == "bot_out" ? (m.to ?? "") : (m.from ?? ""))
                let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
                let canMerge: Bool = {
                    guard !brokeCollabChain,
                          case let .collab(_, lastPeer, items, _) = entries.last,
                          lastPeer == peerId,
                          let prevItem = items.last else { return false }
                    let sameSession = (prevItem.sessionId ?? "") == (m.sessionId ?? "")
                    let sameTurn = (prevItem.turn ?? 0) == (m.turn ?? 0)
                    guard sameSession && sameTurn else { return false }
                    if let d1 = parseISO(prevItem.createdAt), let d2 = parseISO(m.createdAt) {
                        return abs(d2.timeIntervalSince(d1)) <= 300
                    }
                    return true
                }()
                if canMerge, case let .collab(eid, lastPeer, items, ts) = entries.last {
                    entries[entries.count - 1] = .collab(id: eid, peerId: lastPeer, items: items + [m], createdAt: ts)
                } else {
                    entries.append(.collab(id: "collab_\(m.id)", peerId: peerId, items: [m], createdAt: m.createdAt))
                }
                brokeCollabChain = false
            } else {
                entries.append(.message(m))
                brokeCollabChain = false
            }
        }
        return entries
    }

    private var index: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { index >= 0 ? hub.bots[index] : nil }
    private var name: String { bot?.displayName ?? botId }
    private var list: [ChatMessage] { hub.msgs[botId] ?? [] }
    private var isSyncingMessages: Bool { hub.loadingMessageBots.contains(botId) || (!hub.isConnected && hub.connState == .connecting) }
    private var messageSyncSeq: Int { hub.messageSyncSeq[botId] ?? 0 }
    private var listTailKey: String { "\(list.count)-\(list.last?.id ?? "")" }
    private var hasTopPendingScroll: Bool { router.pendingChatScroll?.botId == botId && router.pendingChatScroll?.position == "top" }
    private var botApprovals: [PendingApproval] { hub.approvals.filter { $0.botId == botId } }
    private var botQuestions: [PendingQuestion] { hub.questions.filter { $0.botId == botId } }
    private var botSecrets: [PendingSecretRequest] { hub.secrets.filter { $0.botId == botId } }
    private var pendingPromptCount: Int { botApprovals.count + botQuestions.count + botSecrets.count }

    @ViewBuilder
    private func botPendingCardsView(pal: (accent: Color, text: Color, soft: Color)) -> some View {
        ForEach(botApprovals) { apr in
            ApprovalCardView(approval: apr, pal: pal)
        }
        ForEach(botQuestions) { q in
            QuestionCardView(question: q, pal: pal)
        }
        ForEach(botSecrets) { sec in
            HStack {
                SecretRequestCardView(
                    request: sec,
                    showTaskOrigin: true,
                    inSidebar: inDesktopSidebar
                )
                Spacer(minLength: 0)
            }
        }
    }

    var body: some View {
        let pal = p.bot(botId, index, custom: bot?.color)
        let compactSheetSidebar = inDesktopSidebar && compact && onCloseSidebar != nil
        let base = VStack(spacing: 0) {
            if inDesktopSidebar && showSidebarHeader && !compactSheetSidebar {
                HStack(spacing: 8) {
                    if compact, onSelectBot != nil, !hub.bots.isEmpty {
                        Menu {
                            StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in
                                onSelectBot?(nextId)
                            }
                        } label: {
                            HStack(spacing: 6) {
                                sidebarTitleView
                                Image(systemName: "chevron.down")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(.secondary)
                            }
                            .hubTouchTarget()
                        }
                        .menuIndicator(.hidden)
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("deskSwitchBot"))
                        .accessibilityValue(name)
                        .help(hub.t("deskSwitchBot"))
                    } else {
                        sidebarTitleView
                    }
                    Spacer()
                    if let onCloseSidebar {
                        Button { onCloseSidebar() } label: {
                            Image(systemName: "xmark")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .hubTouchTarget()
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(hub.t("close"))
                        .help(hub.t("close"))
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
                .overlay(alignment: .bottom) {
                    Rectangle().fill(p.s2).frame(height: 0.5)
                }
            }
            topBanners(pal)
            Group {
                if !inDesktopSidebar && searchPresented {
                    ChatSearchBarView(
                        query: $searchQuery,
                        focusTrigger: searchFocusSeq,
                        phase: searchPhase,
                        hasHits: !searchHits.isEmpty,
                        position: ChatSearchLogic.position(searchHits, loaded: searchLoadedIds, current: searchCurrent),
                        resultsVisible: searchResultsVisible,
                        onToggleResults: {
                            withAnimation(.easeOut(duration: 0.16)) {
                                searchResultsVisible.toggle()
                            }
                        },
                        onStep: stepSearch,
                        onClose: closeSearch
                    )
                    .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
                }
            }
            .animation(reduceMotion ? .easeOut(duration: 0.12) : .snappy(duration: 0.18, extraBounce: 0), value: searchPresented)
            thread(pal)
                .overlay {
                    Group {
                        if searchActive && searchResultsVisible {
                            ChatSearchResultsList(
                                hits: searchHits,
                                loaded: searchLoadedIds,
                                current: searchCurrent,
                                query: searchQuery,
                                phase: searchPhase,
                                senderName: searchSenderName,
                                onSelect: jumpToSearchHit
                            )
                            .transition(.opacity)
                        }
                    }
                    .animation(.easeOut(duration: 0.14), value: searchActive && searchResultsVisible)
                }
        }
            .task(id: SearchKey(botId: botId, query: inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery))) {
                await runSearch()
            }
            .onReceive(NotificationCenter.default.publisher(for: .hubFocusChatSearch)) { _ in
                guard !inDesktopSidebar, !router.inSettings, router.desktop == nil else { return }
                openSearch()
            }
            .sensoryFeedback(.selection, trigger: searchFeedbackSeq)
            .sensoryFeedback(.impact(weight: .light), trigger: jumpLatestFeedbackSeq)
            .onChange(of: botId) { _, _ in
                sendErr = ""
                previewMedia = nil
                commands = []
                pendingDrop = nil
                chatDropTargeted = false
                takeoverExpanded = false
                expandedTakeoverId = nil
                searchJump = nil
                flashVisible = false
                resetSearch()
                cancelJumpToLatest()
                awayFromBottom = false
                newSinceBaseline = nil
                scrollCtl.didInitialScroll = false
                scrollCtl.hasUserScrolledAway = false
                scrollCtl.suppressAwayUntil = .distantPast
                showSyncIndicator = false
                resetHistoryWindow()
            }
            .task(id: "\(botId)-\(isSyncingMessages)-\(hub.isConnected)") {
                guard isSyncingMessages else {
                    showSyncIndicator = false
                    return
                }
                if !hub.isConnected {
                    showSyncIndicator = true
                    return
                }
                try? await Task.sleep(for: .milliseconds(120))
                guard !Task.isCancelled, isSyncingMessages else { return }
                showSyncIndicator = true
            }
            .task(id: "\(botId)-\(hub.isConnected)") {
                hub.setActiveChat(botId)
                try? await hub.loadMessages(botId)
                guard hub.isConnected, !Task.isCancelled else { return }
                async let tasksFetch: [BotTask]? = try? await hub.fetchBotTasks(botId)
                async let ripplesFetch: [Ripple]? = try? await hub.fetchBotRipples(botId)
                async let cmdsFetch: [SlashCommandItem]? = try? await hub.fetchCommands(botId)
                _ = await (tasksFetch, ripplesFetch)
                if let list = await cmdsFetch, !Task.isCancelled, commands != list {
                    commands = list
                }
            }
            .hubDropAttachments(isTargeted: $chatDropTargeted) { urls in
                let seq = (pendingDrop?.seq ?? 0) + 1
                pendingDrop = (seq, urls)
            }
            .overlay {
                if chatDropTargeted {
                    Text(hub.t("dropFilesHint"))
                        .font(AppFont.font(.body, weight: .medium))
                        .foregroundStyle(pal.accent)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 8)
                        .background(p.card, in: Capsule())
                        .overlay(Capsule().stroke(pal.accent, lineWidth: 1.5))
                        .allowsHitTesting(false)
                }
            }
            .background {
                if inDesktopSidebar {
                    p.card.ignoresSafeArea()
                } else {
                    p.page.ignoresSafeArea()
                }
            }
            .hubMarkdownFileLinks(botId: botId)
            .sheet(item: $previewMedia) { media in
                MediaPreviewSheet(media: media)
            }
            .onDisappear { hub.clearActiveChat(ifMatching: botId) }
            .onChange(of: hub.bots.map(\.id)) { _, ids in
                if !inDesktopSidebar, !ids.isEmpty, !ids.contains(botId) {
                    router.closeBot()
                }
            }

        if compactSheetSidebar {
            HubSheetScaffold(title: name, onClose: onCloseSidebar) {
                base
            }
            .toolbar {
                if onSelectBot != nil, !hub.bots.isEmpty {
                    ToolbarItem(placement: .principal) {
                        Menu {
                            StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in
                                onSelectBot?(nextId)
                            }
                        } label: {
                            HStack(spacing: 6) {
                                sidebarTitleView
                                Image(systemName: "chevron.down")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(.secondary)
                            }
                            .dynamicTypeSize(...DynamicTypeSize.xLarge)
                            .hubNavPrincipalPill()
                        }
                        .menuIndicator(.hidden)
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("deskSwitchBot"))
                        .accessibilityValue(name)
                        .help(hub.t("deskSwitchBot"))
                    }
                    .hubSharedBackgroundHidden()
                }
            }
        } else if inDesktopSidebar {
            base
        } else {
            base
                .navigationTitle("")
                .inlineNavTitle()
                .toolbar {
                    ToolbarItem(placement: .principal) {
                        Button {
                            router.sheet = .botInfo(botId)
                        } label: {
                            titleView
                        }
                        .buttonStyle(.plain)
                        .contentShape(Capsule())
                        .help(hub.t("botDetails"))
                        .accessibilityLabel(name)
                        .accessibilityHint(hub.t("botDetails"))
                    }
                    .hubSharedBackgroundHidden()
                    ToolbarItemGroup(placement: .hubTrailing) {
                        let hasUnread = router.hasUnreadLatestStage(botId)
                        let subSummary = subBotHeaderSummary(hub.tasks[botId] ?? [])
                        let latestTitle = (bot?.latestStage?.title ?? bot?.latestStage?.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        let baseStageLabel = latestTitle.isEmpty ? hub.t("stageOpenWorkspace") : hub.t("stageLatestTab", ["title": latestTitle])
                        let stageLabel = subSummary.blockedCount > 0
                            ? "\(baseStageLabel) · \(hub.t("subBotBlockedCount", ["n": "\(subSummary.blockedCount)"]))"
                            : (subSummary.runningCount > 0
                                ? "\(baseStageLabel) · \(hub.t("subBotRunningCount", ["n": "\(subSummary.runningCount)"]))"
                                : baseStageLabel)
                        if compact {
                            if !hub.takeovers.isEmpty {
                                Button {
                                    openBotDesktop()
                                } label: {
                                    ZStack(alignment: .topTrailing) {
                                        Label(hub.t("remoteDesktop"), systemImage: "display")
                                            .labelStyle(.iconOnly)
                                        Circle()
                                            .fill(p.busy)
                                            .frame(width: 7, height: 7)
                                            .offset(x: 2, y: -2)
                                    }
                                }
                                .help(hub.t("remoteDesktop"))
                                .accessibilityLabel(hub.t("remoteDesktop"))
                                .accessibilityValue(hub.t("takeoverWaitingBadge"))
                            } else {
                                Button {
                                    router.openLatestStage(botId: botId, latestStage: bot?.latestStage)
                                } label: {
                                    stageToolbarLabel(stageLabel: stageLabel, hasUnread: hasUnread, summary: subSummary)
                                }
                                .help(stageLabel)
                                .accessibilityLabel(stageLabel)
                                .accessibilityValue(hasUnread ? hub.t("markUnread") : "")
                            }
                            Menu {
                                Button {
                                    openSearch()
                                } label: {
                                    Label(hub.t("chatSearch"), systemImage: "magnifyingglass")
                                }
                                if !hub.takeovers.isEmpty {
                                    Button {
                                        router.openLatestStage(botId: botId, latestStage: bot?.latestStage)
                                    } label: {
                                        Label(stageLabel, systemImage: "macwindow")
                                    }
                                } else {
                                    Button {
                                        openBotDesktop()
                                    } label: {
                                        Label(hub.t("remoteDesktop"), systemImage: "display")
                                    }
                                }
                                Button {
                                    toggleDetailPanel()
                                } label: {
                                    Label(hub.t("rightPanelTitle"), systemImage: "list.bullet")
                                }
                                Button {
                                    router.sheet = .botInfo(botId)
                                } label: {
                                    Label(hub.t("botDetails"), systemImage: "info.circle")
                                }
                            } label: {
                                Label(hub.t("moreActions"), systemImage: "ellipsis")
                            }
                        } else {
                            Button {
                                toggleSearch()
                            } label: {
                                Label(hub.t("chatSearch"), systemImage: "magnifyingglass")
                            }
                            .help(hub.t("chatSearch"))
                            .accessibilityLabel(hub.t("chatSearch"))
                            .accessibilityIdentifier("chat.toolbar.search")
                            Button {
                                router.openLatestStage(botId: botId, latestStage: bot?.latestStage)
                            } label: {
                                stageToolbarLabel(stageLabel: stageLabel, hasUnread: hasUnread, summary: subSummary)
                            }
                            .help(stageLabel)
                            .accessibilityLabel(stageLabel)
                            .accessibilityValue(hasUnread ? hub.t("markUnread") : "")
                            Button {
                                openBotDesktop()
                            } label: {
                                ZStack(alignment: .topTrailing) {
                                    Label(hub.t("remoteDesktop"), systemImage: "display")
                                        .labelStyle(.iconOnly)
                                    if !hub.takeovers.isEmpty {
                                        Circle()
                                            .fill(p.busy)
                                            .frame(width: 7, height: 7)
                                            .offset(x: 2, y: -2)
                                    }
                                }
                            }
                            .help(hub.t("remoteDesktopTitle"))
                            .accessibilityLabel(hub.t("remoteDesktop"))
                            .accessibilityValue(hub.takeovers.isEmpty ? "" : hub.t("takeoverWaitingBadge"))
                            Button {
                                toggleDetailPanel()
                            } label: {
                                Label(hub.t("rightPanelTitle"), systemImage: "list.bullet")
                            }
                            .help(hub.t("rightPanelTitle"))
                            .accessibilityIdentifier("chat.toolbar.detail")
                        }
                    }
                }
        }
    }

    @ViewBuilder
    private func topBanners(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let showConn = compact && !inDesktopSidebar && (hub.connState == .connecting || hub.connState == .error)
        let showStandby = !inDesktopSidebar && hub.usingStandby
        let showTemp = !inDesktopSidebar && hub.activeDesktopTarget.temporary
        let takeover = hub.takeovers.first
        if showConn || showStandby || showTemp || takeover != nil {
            VStack(spacing: 0) {
                if showConn {
                    let isErr = hub.connState == .error
                    bannerRow(
                        label: HStack(spacing: 8) {
                            if !isErr {
                                ProgressView()
                                    .controlSize(platformInlineProgressControlSize)
                            }
                            Text(
                                isErr
                                    ? (hub.connError.isEmpty ? hub.t("connFailed") : hub.connError)
                                    : (hub.managedMode && !hub.managedStatusText.isEmpty ? hub.managedStatusText : hub.t("connectingHost"))
                            )
                            .font(AppFont.font(.secondary, weight: isErr ? .medium : .regular))
                            .foregroundStyle(isErr ? p.pinkInk : p.text2)
                            .lineLimit(2)
                        }
                    ) {
                        if isErr {
                            Button(hub.t("retry")) {
                                Task { await hub.reconnect() }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                }
                if showStandby {
                    bannerRow(
                        label: Label(hub.t("standbyActiveBanner"), systemImage: "arrow.triangle.2.circlepath")
                            .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)
                    ) {
                        Button(hub.t("retryPrimary")) {
                            Task { await hub.reconnect() }
                        }
                        .buttonStyle(.bordered)
                    }
                }
                if showTemp {
                    bannerRow(
                        label: Label(
                            hub.t("tempDesktopBanner", ["name": hub.activeDesktopTarget.name ?? hub.activeDesktopTarget.target]),
                            systemImage: "desktopcomputer"
                        )
                        .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)
                    ) {
                        Button(hub.t("desktopShort")) {
                            router.openDesktop(hub.activeDesktopTarget.target, botId: botId)
                        }
                        .buttonStyle(.bordered)
                        Button(hub.t("switchBackLocal")) {
                            Task { try? await hub.setActiveDesktopTarget("local") }
                        }
                        .buttonStyle(.bordered)
                    }
                }
                if let to = takeover {
                    takeoverBannerRow(to, pal: pal)
                }
                Rectangle().fill(p.s2).frame(height: 0.5)
            }
        }
    }

    @ViewBuilder
    private func takeoverBannerRow(_ to: TakeoverRequest, pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let botLabel = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let showBotSuffix = !botLabel.isEmpty && to.botId != botId
        let title = showBotSuffix ? "\(hub.t("takeoverTitle")) · \(botLabel)" : hub.t("takeoverTitle")
        let reason = (to.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isExpanded = takeoverExpanded && expandedTakeoverId == to.id

        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .center, spacing: 8) {
                Button {
                    guard !reason.isEmpty else { return }
                    withAnimation(.easeOut(duration: 0.18)) {
                        if expandedTakeoverId == to.id {
                            takeoverExpanded.toggle()
                        } else {
                            expandedTakeoverId = to.id
                            takeoverExpanded = true
                        }
                    }
                } label: {
                    HStack(alignment: .center, spacing: 6) {
                        Image(systemName: "hand.raised.fill")
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.busyInk)
                            .accessibilityHidden(true)
                        Text(title)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                        if !isExpanded, !reason.isEmpty {
                            Text("·")
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                                .accessibilityHidden(true)
                            Text(reason)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                        if !reason.isEmpty {
                            Image(systemName: "chevron.down")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .rotationEffect(.degrees(isExpanded ? 180 : 0))
                                .accessibilityHidden(true)
                        }
                    }
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(reason.isEmpty ? title : reason)

                HStack(spacing: 6) {
                    Button(hub.t("handleAction")) { router.openDesktop(StageStateOps.resolveTakeoverTarget(takeover: to), botId: to.botId) }
                        .buttonStyle(.bordered)
                    Button(hub.t("resumeShort")) { Task { try? await hub.resolveTakeover(to.id) } }
                        .buttonStyle(.borderedProminent)
                        .tint(pal.accent)
                        .hubProminentForeground(activeForeground: pal.text)
                }
                .fixedSize(horizontal: true, vertical: false)
            }
            .controlSize(platformControlSize)

            if isExpanded, !reason.isEmpty {
                Text(reason)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                    .padding(.leading, 22)
                    .padding(.bottom, 2)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 6)
        .background(p.card)
    }

    private func bannerRow<L: View, A: View>(label: L, @ViewBuilder actions: () -> A) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) {
                label.lineLimit(2)
                Spacer(minLength: 4)
                actions()
            }
            VStack(alignment: .leading, spacing: 8) {
                label.lineLimit(4)
                FlowLayout(spacing: 8) {
                    actions()
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .controlSize(platformControlSize)
        .padding(.horizontal, 16).padding(.vertical, 8)
        .background(p.card)
    }

    private func openBotDesktop() {
        let toTarget: String
        if let target = hub.takeovers.first(where: { $0.botId == botId })?.target {
            toTarget = target
        } else if let dt = bot?.desktopTarget, !dt.isEmpty {
            toTarget = dt
        } else if let target = hub.takeovers.first?.target {
            toTarget = target
        } else {
            let active = hub.activeDesktopTarget.target
            toTarget = active.isEmpty ? "local" : active
        }
        router.openDesktop(toTarget, botId: botId)
    }

    private var titleView: some View {
        HStack(spacing: 6) {
            BotAvatar(id: botId, size: 28, index: index, avatar: bot?.avatar, color: bot?.color, busy: bot?.isBusy ?? false)
            Text(name).font(AppFont.font(.cardTitle, weight: .bold)).lineLimit(1)
            if let tag = bot?.trimmedTag, !tag.isEmpty {
                BotTagBadge(tag: tag)
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .hubNavPrincipalPill()
    }

    private var sidebarTitleView: some View {
        HStack(spacing: 6) {
            BotAvatar(id: botId, size: 24, index: index, avatar: bot?.avatar, color: bot?.color, busy: bot?.isBusy ?? false)
            Text(name)
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
                .lineLimit(1)
            if let tag = bot?.trimmedTag, !tag.isEmpty {
                BotTagBadge(tag: tag)
            }
        }
    }

    @ViewBuilder
    private func bottomComposerDock(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        VStack(spacing: 0) {
            if !inDesktopSidebar {
                BotChatTaskStrip(
                    botId: botId,
                    pal: pal,
                    onSelectTask: { task in
                        router.openTask(botId: botId, task: task)
                    },
                    onSelectRipple: { ripple in
                        router.openRipple(botId: botId, ripple: ripple)
                    }
                )
            }
            ChatComposerView(
                botId: botId,
                name: name,
                isBusy: bot?.isBusy ?? false,
                inDesktopSidebar: inDesktopSidebar,
                pal: pal,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                onWillSend: {
                    cancelJumpToLatest()
                    scrollCtl.isPinnedToBottom = true
                    scrollCtl.hasUserScrolledAway = false
                    scrollCtl.isUserScrolling = false
                    setAwayFromBottom(false)
                    scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
                    userSendSeq += 1
                }
            )
        }
    }

    @ViewBuilder
    private func thread(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let allEntries = timelineEntries
        let composerFade = inDesktopSidebar ? p.card : p.page
        let hasQueued = (bot?.queued ?? 0) > 0 || !(bot?.queuedItems?.isEmpty ?? true) || bot?.queueHeld == true
        if allEntries.isEmpty && bot?.isBusy != true && bot?.isCompacting != true && !hasQueued && botQuestions.isEmpty && botSecrets.isEmpty && sendErr.isEmpty {
            GeometryReader { geo in
                let viewportWidth = geo.size.width
                ScrollView(.vertical) {
                    Group {
                        if isSyncingMessages {
                            VStack(spacing: 10) {
                                ProgressView()
                                Text(hub.t("loading"))
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.mute)
                            }
                            .frame(maxWidth: .infinity)
                        } else {
                            emptyState(pal)
                        }
                    }
                    .frame(maxWidth: .infinity, minHeight: max(0, geo.size.height - 96))
                    .padding(.horizontal, 24)
                    .frame(width: viewportWidth > 0 ? viewportWidth : nil, alignment: .center)
                    .frame(maxWidth: viewportWidth > 0 ? nil : .infinity)
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .hubChatTopScrollEdge(fadeColor: composerFade)
                .scrollDismissesKeyboard(.interactively)
                .hubDismissKeyboardOnTap()
            }
            .hubFloatingComposerBar(fadeColor: composerFade) {
                bottomComposerDock(pal)
            }
        } else {
            let entries = allEntries.filter { entry in
                if case let .message(m) = entry,
                   m.role == "assistant",
                   heldFinalMsgId == m.id,
                   departingInterim != nil {
                    return false
                }
                return true
            }
            let liveIdx = liveTurnInsertIndex(in: entries)
            let startIdx = ChatTimelineWindow.sliceStartIndex(totalCount: entries.count, visibleLimit: visibleRowLimit)
            let visibleRows: [TimelineRow] = (startIdx..<entries.count).map { i in
                let entry = entries[i]
                let prevEntry = i > 0 ? entries[i - 1] : nil
                let stampVisible = showStamp(entry.createdAt, prevEntry?.endCreatedAt)
                let switchedSide: Bool = {
                    guard !stampVisible, let prevEntry else { return false }
                    let a = entrySide(prevEntry)
                    let b = entrySide(entry)
                    return a != .neutral && b != .neutral && a != b
                }()
                return TimelineRow(entry: entry, stampVisible: stampVisible, switchedSide: switchedSide)
            }
            let adjustedLiveIdx = max(0, liveIdx - startIdx)
            let splitAt = min(adjustedLiveIdx, visibleRows.count)
            let beforeRows = Array(visibleRows[..<splitAt])
            let afterRows = Array(visibleRows[splitAt...])

            ScrollViewReader { proxy in
                let baseScroll = threadScrollBody(
                    beforeRows: beforeRows,
                    afterRows: afterRows,
                    totalRowCount: entries.count,
                    hasHiddenEarlier: startIdx > 0,
                    pal: pal,
                    composerFade: composerFade,
                    proxy: proxy
                )
                applyLiveScrollObservers(
                    to: applyCoreScrollObservers(to: baseScroll, proxy: proxy)
                )
            }
        }
    }

    private func threadScrollBody(
        beforeRows: [TimelineRow],
        afterRows: [TimelineRow],
        totalRowCount: Int,
        hasHiddenEarlier: Bool,
        pal: (accent: Color, text: Color, soft: Color),
        composerFade: Color,
        proxy: ScrollViewProxy
    ) -> some View {
        let suppressedTaskIds = stageTaskIds
        let standaloneLiveTasks = trailingLiveStandaloneTasks(excluding: suppressedTaskIds)
        let runCodeAction: RunCodeBlockHandler? = hub.supports("stage.terminal") ? RunCodeBlockHandler(id: "chat:\(botId)") { code in
            Task {
                do {
                    let term = try await hub.runScriptInTerminal(botId: botId, command: code)
                    let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                    router.openStage(botId: botId, tab: tab, replaceNew: false)
                } catch {
                    hub.showToast(errText(error, hub.t("terminalCreateFailed")))
                }
            }
        } : nil

        let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)

        return GeometryReader { geo in
            let viewportWidth = geo.size.width
            let contentWidth = ChatThreadMetrics.resolvedContentWidth(
                viewportWidth: viewportWidth,
                horizontalPadding: hPad
            )
            ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 6) {
                Color.clear.frame(height: 1).id("top")
                if hasHiddenEarlier {
                    HStack {
                        Spacer(minLength: 0)
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                            .padding(.vertical, 6)
                        Spacer(minLength: 0)
                    }
                    .onAppear {
                        if #unavailable(iOS 18.0, macOS 15.0), !scrollCtl.isPinnedToBottom, let firstId = beforeRows.first?.id ?? afterRows.first?.id {
                            expandEarlierRowsLegacy(totalCount: totalRowCount, anchorId: firstId, proxy: proxy)
                        }
                    }
                }
                ForEach(beforeRows) { row in
                    timelineRowView(row, pal: pal, suppressedTaskIds: suppressedTaskIds)
                        .id(row.id)
                }
                if hasLiveTurnSection {
                    liveTurnSection
                        .id("live-turn-section")
                }
                ForEach(afterRows) { row in
                    timelineRowView(row, pal: pal, suppressedTaskIds: suppressedTaskIds)
                        .id(row.id)
                }
                ForEach(standaloneLiveTasks) { tk in
                    HStack {
                        SubBotTimelineCard(
                            botId: botId,
                            task: tk,
                            inSidebar: inDesktopSidebar
                        )
                        Spacer(minLength: 0)
                    }
                }
                botPendingCardsView(pal: pal)
                QueuedTrayView(
                    items: bot?.queuedItems ?? [],
                    queuedCount: bot?.queued ?? 0,
                    queueHeld: bot?.queueHeld == true,
                    running: bot?.isBusy == true || bot?.isCompacting == true,
                    supportsSteer: bot?.supportsSteer == true,
                    accent: pal.accent,
                    accentText: pal.text,
                    soft: pal.soft,
                    inSidebar: inDesktopSidebar,
                    onResume: {
                        try await hub.resumeBotQueue(botId)
                    },
                    onSteerItem: { itemId in
                        _ = try await hub.steerBotQueueItem(botId, itemId: itemId)
                    },
                    onEditItem: { itemId, text in
                        try await hub.updateBotQueueItem(botId, itemId: itemId, text: text)
                    },
                    onDeleteItem: { itemId in
                        try await hub.deleteBotQueueItem(botId, itemId: itemId)
                    },
                    errText: $sendErr
                )
                if !sendErr.isEmpty { StatusText(text: sendErr) }
                if showSyncIndicator {
                    HStack(spacing: 6) {
                        Spacer(minLength: 0)
                        ProgressView()
                            .controlSize(platformInlineProgressControlSize)
                        Text(hub.t("loading"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Spacer(minLength: 0)
                    }
                    .padding(.vertical, 6)
                }
                Color.clear
                    .frame(height: 1)
                    .id("bottom")
                    .onAppear {
                        if #unavailable(iOS 18.0, macOS 15.0) {
                            scrollCtl.isPinnedToBottom = true
                        }
                    }
                    .onDisappear {
                        if #unavailable(iOS 18.0, macOS 15.0) {
                            scrollCtl.isPinnedToBottom = false
                        }
                    }
            }
            .environment(\.runCodeBlock, runCodeAction)
            .frame(width: contentWidth, alignment: .leading)
            .frame(maxWidth: contentWidth == nil ? ChatThreadMetrics.maxContentWidth : nil)
            .padding(.horizontal, hPad)
            .padding(.vertical, 12)
            .frame(width: viewportWidth > 0 ? viewportWidth : nil, alignment: .center)
            .frame(maxWidth: viewportWidth > 0 ? nil : .infinity)
        }
        .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
        .hubChatScrollAnchor()
        .hubChatTopScrollEdge(fadeColor: composerFade)
        .scrollDismissesKeyboard(.interactively)
        .hubDismissKeyboardOnTap()
        .hubSmoothScrollToBottom(
            trigger: jumpToBottomSeq,
            controller: scrollCtl,
            prependAnchor: prependAnchor,
            reduceMotion: reduceMotion,
            bottomId: "bottom",
            fallbackProxy: proxy
        )
        .hubChatScrollObserver(
            onPinChanged: { pinned in
                if !scrollCtl.isJumpingToLatest && !isExpandingHistory {
                    if !pinned && Date() < scrollCtl.suppressAwayUntil { return }
                    scrollCtl.isPinnedToBottom = pinned
                    scrollCtl.hasUserScrolledAway = !pinned
                    if pinned { setAwayFromBottom(false) }
                }
            },
            onContentHeightChanged: {
                if !isExpandingHistory && ChatSearchLogic.shouldAutoFollow(
                    isPinned: scrollCtl.isPinnedToBottom,
                    isJumpingToLatest: scrollCtl.isJumpingToLatest,
                    isUserScrolling: scrollCtl.isUserScrolling,
                    force: false
                ) {
                    emitScrollEdge(.bottom, animated: false)
                }
            },
            onScrollZoneChanged: { zone in
                guard !scrollCtl.isJumpingToLatest else { return }
                if zone == .far && Date() < scrollCtl.suppressAwayUntil { return }
                setAwayFromBottom(ChatSearchLogic.nextAwayFromBottom(current: awayFromBottom, zone: zone))
            },
            onUserScrollStart: {
                scrollCtl.suppressAwayUntil = .distantPast
                scrollCtl.cancelAutoScroll()
                if scrollCtl.isJumpingToLatest {
                    cancelJumpToLatest()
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
                expandEarlierRows(totalCount: totalRowCount, contentHeight: contentHeight, normalizedY: normalizedY)
            },
            isProgrammaticSettling: {
                Date() < scrollCtl.suppressAwayUntil
            }
        )
        .overlay(alignment: .bottom) {
            HStack(spacing: 0) {
                Spacer(minLength: 0)
                if awayFromBottom {
                    ChatJumpToLatestButton(newCount: newMessageCount) {
                        jumpToLatest()
                    }
                    .transition(
                        reduceMotion
                            ? .opacity
                            : .opacity.combined(with: .scale(scale: 0.85)).combined(with: .move(edge: .bottom))
                    )
                }
            }
            .frame(maxWidth: ChatThreadMetrics.maxContentWidth)
            .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar))
            .padding(.bottom, 10)
            .frame(maxWidth: .infinity)
            .allowsHitTesting(awayFromBottom)
        }
        .hubFloatingComposerBar(fadeColor: composerFade) {
            bottomComposerDock(pal)
        }
        }
        .hubIgnoreUndockedKeyboard()
    }

    private func applyCoreScrollObservers<V: View>(to view: V, proxy: ScrollViewProxy) -> some View {
        view
            .onChange(of: searchJump) { _, jump in
                guard let jump else { return }
                scrollToSearchTarget(jump.entryId, proxy: proxy)
            }
            .onAppear {
                if let req = router.pendingChatScroll, req.botId == botId {
                    scrollCtl.didInitialScroll = true
                    applyPendingChatScroll()
                } else if !list.isEmpty {
                    performInitialBottomScroll()
                }
            }
            .onDisappear {
                scrollCtl.cancelAllTasks()
                expandResetTask?.cancel()
                expandResetTask = nil
                isExpandingHistory = false
                scrollCtl.suppressAwayUntil = .distantPast
            }
            .onChange(of: router.pendingChatScroll) { _, _ in
                applyPendingChatScroll()
            }
            .onChange(of: userSendSeq) { _, _ in
                requestScrollToBottom(animated: true, force: true, settleAfterAnimation: true)
            }
            .onChange(of: listTailKey) { oldKey, _ in
                if let req = router.pendingChatScroll, req.botId == botId {
                    scrollCtl.didInitialScroll = true
                    applyPendingChatScroll()
                } else if !scrollCtl.didInitialScroll && !list.isEmpty {
                    performInitialBottomScroll()
                } else if !list.isEmpty {
                    let oldLastId = oldKey.split(separator: "-", maxSplits: 1).dropFirst().first.map(String.init) ?? ""
                    let curLastId = list.last?.id ?? ""
                    let userMsg = !curLastId.isEmpty && curLastId != oldLastId && list.last?.role == "user"
                    if userMsg {
                        scrollCtl.isPinnedToBottom = true
                        scrollCtl.hasUserScrolledAway = false
                        scrollCtl.isUserScrolling = false
                        setAwayFromBottom(false)
                        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
                    }
                    requestScrollToBottom(animated: userMsg, force: userMsg, settleAfterAnimation: userMsg)
                }
            }
            .onChange(of: messageSyncSeq) { _, nextSeq in
                guard nextSeq > 0, !list.isEmpty else { return }
                if let req = router.pendingChatScroll, req.botId == botId {
                    scrollCtl.didInitialScroll = true
                    applyPendingChatScroll()
                    return
                }
                guard ChatSearchLogic.shouldFollowHistorySync(
                    hasUserScrolledAway: scrollCtl.hasUserScrolledAway,
                    hasTopScrollRequest: hasTopPendingScroll,
                    isSearchingJump: searchJump != nil
                ) else { return }
                snapToLatestAfterSync()
            }
            .onChange(of: list.last?.body) { _, _ in
                requestScrollToBottom(animated: false, force: false)
            }
    }

    private func applyLiveScrollObservers<V: View>(to view: V) -> some View {
        view
            .onChange(of: pendingPromptCount) { _, _ in
                requestScrollToBottom(animated: true, force: false)
            }
            .onChange(of: bot?.isBusy) { _, _ in
                requestScrollToBottom(animated: false, force: false)
            }
            .onChange(of: bot?.isCompacting) { _, _ in
                requestScrollToBottom(animated: true, force: false)
            }
            .onChange(of: bot?.queuedItems) { _, _ in
                requestScrollToBottom(animated: true, force: false)
            }
            .onChange(of: heldFinalMsgId) { oldVal, newVal in
                if oldVal != nil && newVal == nil {
                    requestScrollToBottom(animated: false, force: false)
                }
            }
            .onChange(of: departingInterim?.id) { oldVal, newVal in
                if oldVal != nil && newVal == nil {
                    requestScrollToBottom(animated: false, force: false)
                }
            }
            .background {
                ChatLiveTurnObserver(botId: botId) { oldLive, nextLive in
                    handleLiveTurnChange(oldLive: oldLive, nextLive: nextLive)
                }
            }
            .onChange(of: botId) { _, _ in
                scrollCtl.cancelAllTasks()
                scrollCtl.isPinnedToBottom = true
                scrollCtl.hasUserScrolledAway = false
                scrollCtl.isUserScrolling = false
                scrollCtl.didInitialScroll = false
                scrollCtl.suppressAwayUntil = .distantPast
                showSyncIndicator = false
                resetHistoryWindow()
                resetDepartingInterim()
                if let req = router.pendingChatScroll, req.botId == botId {
                    scrollCtl.didInitialScroll = true
                    applyPendingChatScroll()
                } else if !list.isEmpty {
                    performInitialBottomScroll()
                }
            }
    }

    @ViewBuilder
    private func timelineRowView(
        _ row: TimelineRow,
        pal: (accent: Color, text: Color, soft: Color),
        suppressedTaskIds: Set<String>
    ) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if row.stampVisible {
                Text(formatStamp(row.entry.createdAt))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity)
                    .padding(.top, 6)
                    .padding(.bottom, 2)
            }
            Group {
                switch row.entry {
                case let .collab(_, peerId, items, _):
                    CollabPillRow(botId: botId, peerId: peerId, items: items)
                case let .message(m):
                    MessageBubble(
                        msg: m,
                        soft: pal.soft,
                        botId: botId,
                        inSidebar: inDesktopSidebar,
                        suppressedTaskFooterIds: suppressedTaskIds,
                        onPreviewMedia: { previewMedia = $0 }
                    )
                }
            }
            .padding(.top, row.switchedSide ? 6 : 0)
            .background {
                if flashEntryId == row.entry.id {
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(p.sel)
                        .padding(.horizontal, -8)
                        .padding(.vertical, -3)
                        .opacity(flashVisible ? 1 : 0)
                        .allowsHitTesting(false)
                }
            }
        }
    }

    private var stageTaskIds: Set<String> {
        var ids: Set<String> = []
        for m in list {
            if m.role == "stage", let ref = m.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty {
                ids.insert(tid)
            }
        }
        return ids
    }

    private func trailingLiveStandaloneTasks(excluding existing: Set<String>) -> [BotTask] {
        (hub.tasks[botId] ?? []).filter { tk in
            (tk.rippleId ?? "").isEmpty && isSubBotLive(tk.status) && !existing.contains(tk.id)
        }
    }

    @ViewBuilder
    private func stageToolbarLabel(
        stageLabel: String,
        hasUnread: Bool,
        summary: SubBotHeaderSummary
    ) -> some View {
        if summary.blockedCount > 0 {
            HStack(spacing: 4) {
                Image(systemName: "macwindow")
                Circle()
                    .fill(p.busy)
                    .frame(width: 6, height: 6)
                Text(hub.t("subBotBlockedCount", ["n": "\(summary.blockedCount)"]))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .monospacedDigit()
            }
        } else if summary.runningCount > 0 {
            HStack(spacing: 4) {
                Image(systemName: "macwindow")
                Circle()
                    .fill(p.sageInk)
                    .frame(width: 6, height: 6)
                Text("\(summary.runningCount)")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text)
                    .monospacedDigit()
            }
        } else {
            ZStack(alignment: .topTrailing) {
                Label(stageLabel, systemImage: "macwindow")
                    .labelStyle(.iconOnly)
                if hasUnread {
                    Circle()
                        .fill(p.busy)
                        .frame(width: 7, height: 7)
                        .offset(x: 2, y: -2)
                }
            }
        }
    }

    private var hasLiveTurnSection: Bool {
        bot?.isCompacting == true || hub.botLiveChannel(botId).liveTurnActive || departingInterim != nil || bot?.isBusy == true
    }

    @ViewBuilder
    private var liveTurnSection: some View {
        if bot?.isCompacting == true {
            HStack(spacing: 8) {
                BotAvatar(id: botId, size: 24, index: index, avatar: bot?.avatar, color: bot?.color, busy: true)
                Text(hub.t("ctxCompactingStatus"))
                    .font(AppFont.font(.body)).foregroundStyle(p.busy)
            }
            .padding(.vertical, 6)
        } else if hub.botLiveChannel(botId).liveTurnActive || (departingInterim == nil && bot?.isBusy == true) {
            LiveTurnCardView(
                botId: botId,
                avatarIndex: index,
                avatar: bot?.avatar,
                avatarColor: bot?.color,
                inSidebar: inDesktopSidebar
            )
            .padding(.vertical, 4)
        } else if let departing = departingInterim {
            DepartingInterimVaporView(
                snapshot: departing,
                inSidebar: inDesktopSidebar,
                onSwap: { heldFinalMsgId = nil },
                onDone: {
                    scrollCtl.departingFallbackTask?.cancel()
                    scrollCtl.departingFallbackTask = nil
                    heldFinalMsgId = nil
                    departingInterim = nil
                }
            )
            .id(departing.id)
            .padding(.vertical, 4)
        }
    }

    private func emitScrollEdge(_ edge: Edge, animated: Bool, force: Bool = false) {
        scrollCtl.scrollToEdge(edge, animated: animated, force: force)
    }

    private func requestScrollToBottom(
        animated: Bool,
        force: Bool,
        settleAfterAnimation: Bool = false
    ) {
        guard ChatSearchLogic.shouldAutoFollow(
            isPinned: scrollCtl.isPinnedToBottom,
            isJumpingToLatest: scrollCtl.isJumpingToLatest,
            isUserScrolling: scrollCtl.isUserScrolling,
            force: force
        ) else { return }
        scrollCtl.cancelAutoScroll()
        scrollCtl.scrollBottomTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(
                isPinned: scrollCtl.isPinnedToBottom,
                isJumpingToLatest: scrollCtl.isJumpingToLatest,
                isUserScrolling: scrollCtl.isUserScrolling,
                force: force
            ) else { return }
            emitScrollEdge(.bottom, animated: animated, force: force)
            if animated && settleAfterAnimation {
                try? await Task.sleep(for: .milliseconds(260))
                guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(
                    isPinned: scrollCtl.isPinnedToBottom,
                    isJumpingToLatest: scrollCtl.isJumpingToLatest,
                    isUserScrolling: scrollCtl.isUserScrolling,
                    force: force
                ) else { return }
                emitScrollEdge(.bottom, animated: false, force: force)
            }
        }
    }

    private func resetDepartingInterim() {
        scrollCtl.departingFallbackTask?.cancel()
        scrollCtl.departingFallbackTask = nil
        liveInterimBox.value = nil
        departingInterim = nil
        heldFinalMsgId = nil
    }

    private func handleLiveTurnChange(oldLive: LiveTurn?, nextLive: LiveTurn?) {
        if let nextLive {
            scrollCtl.departingFallbackTask?.cancel()
            scrollCtl.departingFallbackTask = nil
            if departingInterim != nil { departingInterim = nil }
            if heldFinalMsgId != nil { heldFinalMsgId = nil }
            let prevCache = liveInterimBox.value
            let sameTurn = prevCache?.turnId == nextLive.turnId
            let prevCount = sameTurn ? (prevCache?.prevCount ?? list.count) : list.count
            let prevLastAssistantId = sameTurn
                ? prevCache?.prevLastAssistantId
                : list.last(where: { $0.role == "assistant" })?.id
            let trimmed = (nextLive.interimText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            liveInterimBox.value = (
                turnId: nextLive.turnId,
                sessionId: nextLive.sessionId,
                turn: nextLive.turn,
                startedAt: nextLive.startedAt,
                kind: nextLive.interimKind ?? "prose",
                text: trimmed,
                plan: nextLive.plan,
                lastTool: nextLive.lastTool ?? "",
                prevCount: prevCount,
                prevLastAssistantId: prevLastAssistantId
            )
            if oldLive?.turnId != nextLive.turnId ||
                oldLive?.segmentSeq != nextLive.segmentSeq ||
                oldLive?.steps?.count != nextLive.steps?.count ||
                oldLive?.text != nextLive.text ||
                oldLive?.interimText != nextLive.interimText {
                requestScrollToBottom(animated: false, force: false)
            }
            return
        }
        guard let prev = liveInterimBox.value else { return }
        if !prev.text.isEmpty && bot?.isCompacting != true {
            var matchedFinal: ChatMessage? = nil
            for i in stride(from: list.count - 1, through: 0, by: -1) {
                let m = list[i]
                if m.role == "system" || m.role == "context_rotation" { break }
                if m.role == "assistant" {
                    if m.id == prev.prevLastAssistantId { break }
                    let sameTurn = (prev.turn ?? 0) > 0 && m.turn == prev.turn &&
                        ((prev.sessionId ?? "").isEmpty || m.sessionId == prev.sessionId)
                    let newlyAdded = i >= prev.prevCount &&
                        ((prev.sessionId ?? "").isEmpty || (m.sessionId ?? "").isEmpty || m.sessionId == prev.sessionId)
                    if sameTurn || newlyAdded {
                        matchedFinal = m
                    }
                    break
                }
            }
            if prev.kind == "prose", matchedFinal != nil {
                heldFinalMsgId = nil
                departingInterim = nil
                scrollCtl.departingFallbackTask?.cancel()
            } else {
                heldFinalMsgId = matchedFinal?.id
                let shimmer = prev.lastTool.isEmpty
                    ? hub.t("thinking")
                    : hub.t("callingTool", ["tool": prev.lastTool])
                let snapId = "\(prev.turnId)-\(UUID().uuidString)"
                departingInterim = DepartingInterimSnapshot(
                    id: snapId,
                    kind: prev.kind,
                    text: prev.text,
                    plan: prev.plan,
                    shimmer: shimmer,
                    sessionId: prev.sessionId,
                    turn: prev.turn,
                    startedAt: prev.startedAt
                )
                scrollCtl.departingFallbackTask?.cancel()
                scrollCtl.departingFallbackTask = Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(950))
                    guard !Task.isCancelled, departingInterim?.id == snapId else { return }
                    heldFinalMsgId = nil
                    departingInterim = nil
                }
            }
        }
        liveInterimBox.value = nil
    }

    private func performInitialBottomScroll() {
        guard !scrollCtl.didInitialScroll else { return }
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        setAwayFromBottom(false)
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.8)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        scrollCtl.scrollBottomTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false, force: true)
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false)
            try? await Task.sleep(for: .milliseconds(220))
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false)
        }
    }

    private func snapToLatestAfterSync() {
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        setAwayFromBottom(false)
        if visibleRowLimit > ChatTimelineWindow.initialLimit {
            visibleRowLimit = ChatTimelineWindow.initialLimit
        }
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.8)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        scrollCtl.scrollBottomTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false, force: true)
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false, force: true)
            try? await Task.sleep(for: .milliseconds(220))
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false)
        }
    }

    private func applyPendingChatScroll() {
        guard let req = router.pendingChatScroll, req.botId == botId, !list.isEmpty else { return }
        router.pendingChatScroll = nil
        scrollCtl.didInitialScroll = true
        scrollCtl.cancelAutoScroll()
        scrollCtl.isPinnedToBottom = (req.position != "top")
        scrollCtl.hasUserScrolledAway = (req.position == "top")
        if req.position != "top" {
            setAwayFromBottom(false)
            scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
        } else {
            scrollCtl.suppressAwayUntil = .distantPast
        }
        if req.position == "top" {
            visibleRowLimit = max(visibleRowLimit, timelineEntries.count)
        }
        let edge: Edge = req.position == "top" ? .top : .bottom
        emitScrollEdge(edge, animated: false, force: true)
    }

    private func resetHistoryWindow() {
        expandResetTask?.cancel()
        expandResetTask = nil
        isExpandingHistory = false
        prependAnchor = nil
        visibleRowLimit = ChatTimelineWindow.initialLimit
    }

    private func expandEarlierRows(totalCount: Int, contentHeight: Double, normalizedY: Double) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleRowLimit, totalCount: totalCount)
        guard nextLimit > visibleRowLimit else { return }
        isExpandingHistory = true
        prependAnchor = HubScrollPrependAnchor(
            seq: (prependAnchor?.seq ?? 0) + 1,
            prevContentHeight: contentHeight,
            prevNormalizedY: normalizedY
        )
        visibleRowLimit = nextLimit
        expandResetTask?.cancel()
        let targetBot = botId
        expandResetTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, botId == targetBot else { return }
            isExpandingHistory = false
        }
    }

    private func expandEarlierRowsLegacy(totalCount: Int, anchorId: String, proxy: ScrollViewProxy) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleRowLimit, totalCount: totalCount)
        guard nextLimit > visibleRowLimit, !isExpandingHistory else { return }
        isExpandingHistory = true
        visibleRowLimit = nextLimit
        expandResetTask?.cancel()
        let targetBot = botId
        expandResetTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot else { return }
            proxy.scrollTo(anchorId, anchor: .top)
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, botId == targetBot else { return }
            isExpandingHistory = false
        }
    }

    private enum MessageSide {
        case user
        case bot
        case neutral
    }

    private func entrySide(_ entry: TimelineEntry) -> MessageSide {
        switch entry {
        case .collab:
            return .bot
        case let .message(m):
            switch m.role {
            case "user", "bot_out":
                return .user
            case "assistant", "agent_reply", "bot_in", "stage", "card":
                return .bot
            default:
                return m.from == "command" ? .bot : .neutral
            }
        }
    }

    private func showStamp(_ cur: String?, _ prev: String?) -> Bool {
        guard let prev else { return true }
        guard let a = parseISO(cur), let b = parseISO(prev) else { return false }
        return a.timeIntervalSince(b) > 300
    }

    private func emptyState(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        VStack(spacing: 10) {
            BotAvatar(id: botId, size: 72, index: index, avatar: bot?.avatar, color: bot?.color, interactive: true)
            HStack(spacing: 8) {
                Text(name).font(AppFont.font(.hero, weight: .bold))
                if let tag = bot?.trimmedTag, !tag.isEmpty {
                    BotTagBadge(tag: tag)
                }
            }
            Text((bot?.description ?? "").isEmpty ? hub.t("emptyChatHint") : bot!.description!)
                .font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }

    // MARK: - In-chat search & side panel

    private func toggleDetailPanel() {
        if compact || reduceMotion {
            router.detailOpen.toggle()
        } else {
            withAnimation(.default) {
                router.detailOpen.toggle()
            }
        }
    }

    private func openSearch() {
        if !searchPresented {
            searchPresented = true
        }
        searchResultsVisible = true
        searchFocusSeq += 1
    }

    private func toggleSearch() {
        if searchPresented {
            closeSearch()
        } else {
            openSearch()
        }
    }

    private func closeSearch() {
        hubDismissKeyboard()
        resetSearch()
    }

    private var searchActive: Bool {
        !inDesktopSidebar && searchPresented && !ChatSearchLogic.normalizedQuery(searchQuery).isEmpty
    }

    private var searchLoadedIds: Set<String> { ChatSearchLogic.loadedIds(list) }

    private func searchSenderName(_ hit: ChatHistoryHit) -> String {
        switch ChatSearchLogic.sender(role: hit.role, from: hit.from, to: hit.to) {
        case .you:
            return hub.t("chatSearchYou")
        case .bot:
            return name
        case let .peer(peerId):
            return hub.bots.first { $0.id == peerId }?.displayName ?? peerId
        }
    }

    private func runSearch() async {
        let q = inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery)
        guard !q.isEmpty else {
            searchHits = []
            searchPhase = .idle
            searchCurrent = -1
            searchResultsVisible = true
            flashEntryId = nil
            return
        }
        searchPhase = .loading
        searchResultsVisible = true
        try? await Task.sleep(for: .milliseconds(ChatSearchLogic.debounceMilliseconds))
        guard !Task.isCancelled else { return }
        do {
            let hits = try await hub.searchChatHistory(botId, query: q)
            guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }
            searchHits = hits
            searchCurrent = -1
            searchPhase = .done
        } catch {
            guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }
            searchHits = []
            searchCurrent = -1
            searchPhase = .failed
        }
    }

    private func resetSearch() {
        searchQuery = ""
        searchPresented = false
        searchHits = []
        searchPhase = .idle
        searchCurrent = -1
        searchResultsVisible = true
        flashEntryId = nil
    }

    private func stepSearch(_ direction: ChatSearchLogic.Direction) {
        let next = ChatSearchLogic.step(searchHits, loaded: searchLoadedIds, current: searchCurrent, direction: direction)
        if next >= 0 { jumpToSearchHit(next) }
    }

    private func jumpToSearchHit(_ i: Int) {
        guard searchHits.indices.contains(i) else { return }
        let messageId = searchHits[i].messageId
        guard searchLoadedIds.contains(messageId) else { return }
        searchCurrent = i
        searchResultsVisible = false
        hubDismissKeyboard()
        searchFeedbackSeq += 1
        let entryId = timelineEntryId(forMessage: messageId)
        let allEntries = timelineEntries
        var expandedWindow = false
        if let entryIdx = allEntries.firstIndex(where: { $0.id == entryId }) {
            let nextLimit = ChatTimelineWindow.limitCovering(
                index: entryIdx,
                totalCount: allEntries.count,
                currentLimit: visibleRowLimit
            )
            if nextLimit > visibleRowLimit {
                visibleRowLimit = nextLimit
                expandedWindow = true
            }
        }
        let needsExpand = list.contains(where: { $0.id == messageId && $0.role == "agent_reply" })
            && !hub.expandedAgentReplyIds.contains(messageId)
        guard needsExpand || expandedWindow else {
            searchJump = SearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
            return
        }
        if needsExpand {
            hub.expandedAgentReplyIds.insert(messageId)
        }
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(120))
            searchJump = SearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
        }
    }

    /// 被合并进协作 chip 的消息映射到 chip 本身，其余消息就是自身的行。
    private func timelineEntryId(forMessage messageId: String) -> String {
        for entry in timelineEntries {
            if case let .collab(eid, _, items, _) = entry, items.contains(where: { $0.id == messageId }) {
                return eid
            }
        }
        return messageId
    }

    private func scrollToSearchTarget(_ entryId: String, proxy: ScrollViewProxy) {
        scrollCtl.cancelAutoScroll()
        cancelJumpToLatest()
        scrollCtl.searchScrollTask?.cancel()
        scrollCtl.suppressAwayUntil = .distantPast
        scrollCtl.isPinnedToBottom = false
        scrollCtl.hasUserScrolledAway = true
        let targetBot = botId
        scrollCtl.searchScrollTask = Task { @MainActor in
            if reduceMotion {
                proxy.scrollTo(entryId, anchor: .center)
            } else {
                withAnimation(.smooth(duration: 0.30)) {
                    proxy.scrollTo(entryId, anchor: .center)
                }
            }
            try? await Task.sleep(for: .milliseconds(240))
            guard !Task.isCancelled, botId == targetBot else { return }
            if reduceMotion {
                proxy.scrollTo(entryId, anchor: .center)
            } else {
                withAnimation(.easeOut(duration: 0.16)) {
                    proxy.scrollTo(entryId, anchor: .center)
                }
            }
            flashRow(entryId)
        }
    }

    private func flashRow(_ entryId: String) {
        flashSeq += 1
        let seq = flashSeq
        flashEntryId = entryId
        flashVisible = true
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(200))
            guard flashSeq == seq else { return }
            withAnimation(.easeOut(duration: 1.4)) { flashVisible = false }
            try? await Task.sleep(for: .milliseconds(1500))
            if flashSeq == seq { flashEntryId = nil }
        }
    }

    // MARK: - Jump to latest

    private var newMessageCount: Int {
        ChatSearchLogic.newMessageCount(baseline: newSinceBaseline, messages: list)
    }

    private func setAwayFromBottom(_ away: Bool) {
        guard away != awayFromBottom else { return }
        newSinceBaseline = away ? Set(list.map(\.id)) : nil
        if reduceMotion {
            awayFromBottom = away
        } else {
            withAnimation(.easeOut(duration: 0.15)) { awayFromBottom = away }
        }
    }

    private func cancelJumpToLatest() {
        scrollCtl.cancelJumpToLatest()
    }

    private func jumpToLatest() {
        scrollCtl.cancelAutoScroll()
        scrollCtl.searchScrollTask?.cancel()
        scrollCtl.searchScrollTask = nil
        scrollCtl.jumpSettleTask?.cancel()
        scrollCtl.isJumpingToLatest = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        jumpLatestFeedbackSeq += 1
        let seq = jumpLatestFeedbackSeq
        let targetBot = botId
        newSinceBaseline = nil
        if reduceMotion {
            awayFromBottom = false
        } else {
            withAnimation(.easeOut(duration: 0.16)) {
                awayFromBottom = false
            }
        }
        jumpToBottomSeq += 1
        scrollCtl.jumpSettleTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(360))
            guard !Task.isCancelled, botId == targetBot, jumpLatestFeedbackSeq == seq else { return }
            emitScrollEdge(.bottom, animated: !reduceMotion, force: true)
            try? await Task.sleep(for: .milliseconds(160))
            guard !Task.isCancelled, botId == targetBot, jumpLatestFeedbackSeq == seq else { return }
            scrollCtl.isJumpingToLatest = false
        }
    }
}

private struct ChatLiveTurnObserver: View {
    @Environment(HubStore.self) private var hub
    var botId: String
    var onChange: (LiveTurn?, LiveTurn?) -> Void

    var body: some View {
        let ch = hub.botLiveChannel(botId)
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .onChange(of: ch.liveTurn) { oldLive, nextLive in
                onChange(oldLive, nextLive)
            }
    }
}

extension ChatMessage: ChatSearchMessage {}
