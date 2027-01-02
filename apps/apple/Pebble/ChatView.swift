import SwiftUI

private struct ChatSearchJump: Equatable { let seq: Int; let entryId: String }
private struct ChatSearchTaskKey: Equatable { let botId: String; let query: String }
private struct ChatTailBodyKey: Equatable { let id: String; let utf8Count: Int }
private struct ChatListTailKey: Equatable { let count: Int; let lastId: String }
private struct ChatSyncIndicatorTaskKey: Equatable { let botId: String; let isSyncing: Bool; let isConnected: Bool; let isEmpty: Bool }
private struct ChatConnectingDelayTaskKey: Equatable { let isConnecting: Bool; let isEmpty: Bool }
private struct ChatLoadTaskKey: Equatable { let botId: String; let isConnected: Bool; let online: Bool }

private enum ChatSheetRoute: Identifiable {
    case previewMedia(MessageMedia)
    case selectText(ChatMessage)
    case forward(ForwardSheetRequest)
    case mergedDetail(ChatMessage)

    var id: String {
        switch self {
        case let .previewMedia(media): return "preview:\(media.id)"
        case let .selectText(msg): return "select:\(msg.id)"
        case let .forward(req): return "forward:\(req.id.uuidString)"
        case let .mergedDetail(msg): return "merged:\(msg.id)"
        }
    }

    var sheetSize: (width: CGFloat, height: CGFloat) {
        switch self {
        case .previewMedia: return (680, 560)
        case .selectText: return (480, 380)
        case .forward: return (440, 460)
        case .mergedDetail: return (560, 560)
        }
    }
}

private struct ChatBottomDockHandlers {
    let onCancelMultiSelect: () -> Void
    let onCopyMultiSelect: () -> Void
    let onForwardMultiSelect: () -> Void
}

private struct ChatScrollHandlers {
    let makeObserverCallbacks: (_ hasHiddenEarlier: Bool, _ totalRowCount: Int) -> HubChatScrollObserverCallbacks
    let onExpandEarlierLegacy: (_ totalCount: Int, _ anchorId: String, _ proxy: ScrollViewProxy) -> Void
    let onLoadOlderLegacy: (_ anchorId: String, _ proxy: ScrollViewProxy) -> Void
    let onLoadNewerFromServer: () -> Void
    let onJumpToLatest: () -> Void
    let onAppear: (ScrollViewProxy) -> Void
    let onDisappear: () -> Void
    let onScrollToSearchTarget: (String, ScrollViewProxy) -> Void
    let onScrollToUnreadDivider: (String, ScrollViewProxy) -> Void
    let onPendingChatScroll: () -> Void
    let onUserSendScroll: () -> Void
    let onBotSwitch: (String, String) -> Void
    let onListTailChange: (ChatListTailKey) -> Void
    let onMessageSyncSeqChange: (Int, ScrollViewProxy) -> Void
    let onTailBodyChange: () -> Void
    let onAutoFollowScroll: (Bool) -> Void
}

struct ChatView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var botId: String
    var inDesktopSidebar = false
    var showSidebarHeader = false
    var onSelectBot: ((String) -> Void)? = nil
    var onCloseSidebar: (() -> Void)? = nil

    @State private var sendErr = ""
    @State private var activeSheet: ChatSheetRoute? = nil
    @State private var commands: [SlashCommandItem] = []
    @State private var activeChatOwner = ActiveChatOwnerToken()
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var chatDropTargeted = false
    @State private var userSendSeq = 0
    @State private var scrollCtl = HubChatScrollController()
    @State private var searchFocusSeq = 0
    private var interactionKey: String { inDesktopSidebar ? "sidebar:\(botId)" : botId }
    private var interaction: ChatInteractionState { router.chatInteractionState(for: interactionKey) }
    private var replyingTo: MessageReplyTo? {
        get { interaction.replyingTo }
        nonmutating set { interaction.replyingTo = newValue }
    }
    private var replyingToBinding: Binding<MessageReplyTo?> {
        Binding(get: { interaction.replyingTo }, set: { interaction.replyingTo = $0 })
    }
    private var multiSelectMode: Bool {
        get { interaction.multiSelectMode }
        nonmutating set { interaction.multiSelectMode = newValue }
    }
    private var selectedMessageIds: Set<String> {
        get { interaction.selectedMessageIds }
        nonmutating set { interaction.selectedMessageIds = newValue }
    }
    private var selectAnchorId: String? {
        get { interaction.selectAnchorId }
        nonmutating set { interaction.selectAnchorId = newValue }
    }
    private var searchQuery: String {
        get { interaction.searchQuery }
        nonmutating set { interaction.searchQuery = newValue }
    }
    private var searchQueryBinding: Binding<String> {
        Binding(get: { interaction.searchQuery }, set: { interaction.searchQuery = $0 })
    }
    private var searchPresented: Bool {
        get { interaction.searchPresented }
        nonmutating set { interaction.searchPresented = newValue }
    }
    private var searchHits: [ChatHistoryHit] {
        get { interaction.searchHits }
        nonmutating set { interaction.searchHits = newValue }
    }
    private var searchPhase: ChatSearchPhase {
        get { interaction.searchPhase }
        nonmutating set { interaction.searchPhase = newValue }
    }
    private var searchCurrent: Int {
        get { interaction.searchCurrent }
        nonmutating set { interaction.searchCurrent = newValue }
    }
    private var searchResultsVisible: Bool {
        get { interaction.searchResultsVisible }
        nonmutating set { interaction.searchResultsVisible = newValue }
    }
    private var searchResultsVisibleBinding: Binding<Bool> {
        Binding(get: { interaction.searchResultsVisible }, set: { interaction.searchResultsVisible = $0 })
    }
    @State private var searchJump: ChatSearchJump?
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
    @State private var serverPageTask: Task<Void, Never>? = nil
    @State private var jumpAroundTask: Task<Void, Never>? = nil
    @State private var unreadAutoMarkTask: Task<Void, Never>? = nil
    @State private var unreadDividerMsgId: String? = nil
    @State private var unreadDividerResolved = false
    @State private var unreadScrollJump: ChatSearchJump? = nil
    @State private var takeoverExpanded = false
    @State private var expandedTakeoverId: String? = nil
    @State private var expandedCollabIds: Set<String> = []
    @State private var expandedBgActivityIds: Set<String> = []
    @State private var showSyncIndicator = false
    @State private var showDelayedConnecting = false
    @State private var rowActions = ChatRowActions()

    private static func messageIdSet(in list: [ChatMessage]) -> Set<String> {
        var ids = Set<String>()
        ids.reserveCapacity(list.count)
        for m in list where !m.id.isEmpty { ids.insert(m.id) }
        return ids
    }

    private var timelineSnapshot: HubTimelineSnapshot { hub.cachedTimelineSnapshot(for: botId) }
    private var timelineEntries: [CachedTimelineEntry] { timelineSnapshot.entries }
    private var index: Int { hub.botIndex(for: botId) ?? -1 }
    private var bot: BotStatus? { hub.bot(for: botId) }
    private var name: String { bot?.displayName ?? botId }
    private var list: [ChatMessage] { hub.projectedMessages(for: botId) }
    private var messageWindow: ChatMessageWindowState { hub.messageWindow(for: botId) }
    private var isDetachedHistoryWindow: Bool { messageWindow.isDetachedHistoryWindow }
    private var isSyncingMessages: Bool { hub.loadingMessageBots.contains(botId) || (!hub.isConnected && hub.connState == .connecting) }
    private var hasTopPendingScroll: Bool { router.pendingChatScroll?.botId == botId && router.pendingChatScroll?.position == "top" }

    var body: some View {
        let pal = p.bot(botId, index, custom: bot?.color)
        let compactSheetSidebar = inDesktopSidebar && onCloseSidebar != nil
        let actions = configuredRowActions()
        let base = ChatMainColumnView(
            botId: botId,
            name: name,
            pal: pal,
            inDesktopSidebar: inDesktopSidebar,
            showSidebarHeader: showSidebarHeader,
            compactSheetSidebar: compactSheetSidebar,
            showDelayedConnecting: showDelayedConnecting,
            showSyncIndicator: showSyncIndicator,
            isSyncingMessages: isSyncingMessages,
            commands: commands,
            pendingDrop: pendingDrop,
            searchQuery: searchQueryBinding,
            searchPresented: searchPresented,
            searchFocusSeq: searchFocusSeq,
            searchHits: searchHits,
            searchPhase: searchPhase,
            searchCurrent: searchCurrent,
            searchResultsVisible: searchResultsVisibleBinding,
            searchActive: searchActive,
            searchLoadedIds: searchLoadedIds,
            sendErr: $sendErr,
            replyingTo: replyingToBinding,
            multiSelectMode: multiSelectMode,
            selectedMessageIds: selectedMessageIds,
            takeoverExpanded: $takeoverExpanded,
            expandedTakeoverId: $expandedTakeoverId,
            expandedCollabIds: expandedCollabIds,
            expandedBgActivityIds: expandedBgActivityIds,
            flashEntryId: flashEntryId,
            flashVisible: flashVisible,
            awayFromBottom: awayFromBottom,
            newMessageCount: newMessageCount,
            visibleRowLimit: visibleRowLimit,
            prependAnchor: prependAnchor,
            unreadDividerMsgId: unreadDividerMsgId,
            jumpToBottomSeq: jumpToBottomSeq,
            userSendSeq: userSendSeq,
            searchJump: searchJump,
            unreadScrollJump: unreadScrollJump,
            scrollCtl: scrollCtl,
            rowActions: actions,
            onSelectBot: onSelectBot,
            onCloseSidebar: onCloseSidebar,
            onStepSearch: { stepSearch($0) },
            onCloseSearch: { closeSearch() },
            onSearchSenderName: { searchSenderName($0) },
            onJumpToSearchHit: { jumpToSearchHit($0) },
            dockHandlers: makeBottomDockHandlers(),
            scrollHandlers: makeScrollHandlers()
        )
        .modifier(ChatLifecycleModifier(
            botId: botId,
            inDesktopSidebar: inDesktopSidebar,
            searchQuery: searchQuery,
            showSyncIndicator: $showSyncIndicator,
            showDelayedConnecting: $showDelayedConnecting,
            onRunSearch: { await runSearch() },
            onFocusChatSearch: { openSearch() },
            onBotSwitch: { oldBotId, nextBotId in handleBotSwitch(oldBotId: oldBotId, nextBotId: nextBotId) },
            onLoadChat: { await loadChatData() },
            onPendingChatJump: { _ = applyPendingChatJumpIfNeeded() },
            onDisappearChat: { handleChatDisappear() }
        ))
        .modifier(ChatInteractionModifier(
            botId: botId,
            inDesktopSidebar: inDesktopSidebar,
            compactSheetSidebar: compactSheetSidebar,
            palInk: pal.ink,
            searchFeedbackSeq: searchFeedbackSeq,
            jumpLatestFeedbackSeq: jumpLatestFeedbackSeq,
            chatDropTargeted: $chatDropTargeted,
            pendingDrop: $pendingDrop,
            multiSelectMode: multiSelectMode,
            hasActiveSheet: activeSheet != nil,
            onOpenMarkdownImagePreview: { rawURL, alt in openMarkdownImagePreview(urlString: rawURL, alt: alt) },
            onCancelMultiSelect: { cancelMultiSelect() }
        ))
        .modifier(ChatSheetHostModifier(
            activeSheet: $activeSheet,
            botId: botId,
            botName: name,
            onQuote: { msg, selected in
                replyingTo = makeMessageReplyTarget(msg: msg, botName: name, hub: hub, quote: selected)
            },
            onForwardSelectTarget: { req, targetBot in
                handleForwardSelectTarget(request: req, targetBot: targetBot)
            },
            onPreviewMedia: { media in
                handlePreviewMedia(media)
            }
        ))

        if compactSheetSidebar {
            ChatCompactSheetShell(
                botId: botId,
                name: name,
                onSelectBot: onSelectBot,
                onCloseSidebar: onCloseSidebar
            ) {
                base
            }
        } else if inDesktopSidebar {
            base
        } else {
            base
                .navigationTitle("")
                .inlineNavTitle()
                .modifier(ChatWorkspaceToolbarModifier(
                    botId: botId,
                    name: name,
                    compact: compact,
                    openSearch: openSearch,
                    toggleSearch: toggleSearch,
                    openBotDesktop: openBotDesktop,
                    toggleDetailPanel: toggleDetailPanel
                ))
        }
    }

    private func configuredRowActions() -> ChatRowActions {
        rowActions.onWillSend = {
            if isDetachedHistoryWindow {
                let targetBot = botId
                Task { @MainActor in
                    await hub.returnToLatestMessages(targetBot)
                }
            }
            unreadDividerMsgId = nil
            hub.scheduleMarkBotRead(botId, immediate: true)
            cancelJumpToLatest()
            scrollCtl.isPinnedToBottom = true
            scrollCtl.hasUserScrolledAway = false
            scrollCtl.isUserScrolling = false
            setAwayFromBottom(false)
            hub.setChatAtBottom(botId, atBottom: true)
            scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
            userSendSeq += 1
        }
        rowActions.onPreviewMedia = { media in
            handlePreviewMedia(media)
        }
        rowActions.onReply = { target, quote in
            replyingTo = makeMessageReplyTarget(msg: target, botName: name, hub: hub, quote: quote)
        }
        rowActions.onForward = hub.bots.count > 1 ? { target in
            guard target.isForwardable else { return }
            activeSheet = .forward(ForwardSheetRequest(messages: [target], merged: false))
        } : nil
        rowActions.onStartMultiSelect = { target in
            guard target.isForwardable else { return }
            multiSelectMode = true
            selectedMessageIds = [target.id]
            selectAnchorId = target.id
        }
        rowActions.onOpenMergedForward = { target in
            activeSheet = .mergedDetail(target)
        }
        rowActions.onToggleSelect = { target in
            guard target.isForwardable else { return }
            let selectableIds = orderMessagesForDisplay(list).filter(\.isForwardable).map(\.id)
            let res = MessageForwardLogic.toggleMultiSelectRange(
                selectableIds: selectableIds,
                selectedIds: selectedMessageIds,
                clickedId: target.id,
                anchorId: selectAnchorId,
                shiftPressed: platformIsShiftModifierPressed(),
                maxCount: MessageForwardLogic.maxMultiSelectMessages
            )
            selectedMessageIds = res.next
            selectAnchorId = res.anchorId
            if res.hitLimit {
                hub.showToast(hub.t("msgMultiSelectLimit", ["max": "\(MessageForwardLogic.maxMultiSelectMessages)"]))
            }
        }
        rowActions.onSelectText = { target in
            activeSheet = .selectText(target)
        }
        rowActions.onJumpToMessage = { targetId in
            jumpToMessageById(targetId)
        }
        rowActions.onToggleExpand = { msgId in
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                if hub.expandedBubbleIds.contains(msgId) {
                    hub.expandedBubbleIds.remove(msgId)
                } else {
                    hub.expandedBubbleIds.insert(msgId)
                }
            }
        }
        rowActions.onToggleCollabExpand = { entryId in
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                if expandedCollabIds.contains(entryId) {
                    expandedCollabIds.remove(entryId)
                } else {
                    expandedCollabIds.insert(entryId)
                }
            }
        }
        rowActions.onToggleBgActivityExpand = { anchorId in
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                if expandedBgActivityIds.contains(anchorId) {
                    expandedBgActivityIds.remove(anchorId)
                } else {
                    expandedBgActivityIds.insert(anchorId)
                }
            }
        }
        rowActions.onRetryFailed = { target in
            hub.retryFailedBotMessage(botId: botId, msg: target)
        }
        rowActions.onDeleteFailed = { target in
            hub.deleteFailedBotMessage(botId: botId, msg: target)
        }
        rowActions.onSteerQueued = { target in
            guard let qid = target.queueItemId, qid > 0 else { return }
            Task { do { _ = try await hub.steerBotQueueItem(botId, itemId: qid) } catch { sendErr = errText(error, hub.t("opFailed")) } }
        }
        rowActions.onDeleteQueued = { target in
            guard let qid = target.queueItemId, qid > 0 else { return }
            Task { do { try await hub.deleteBotQueueItem(botId, itemId: qid) } catch { sendErr = errText(error, hub.t("opFailed")) } }
        }
        return rowActions
    }

    private func handlePreviewMedia(_ media: MessageMedia) {
        if media.isImage {
            openImageGallery(for: media)
        } else if media.isPreviewableTextAttachment {
            activeSheet = .previewMedia(media)
        }
    }

    private func cancelMultiSelect() {
        multiSelectMode = false
        selectedMessageIds.removeAll()
        selectAnchorId = nil
    }

    private func selectedChronologicalMessages() -> [ChatMessage] {
        guard multiSelectMode else { return [] }
        return orderMessagesForDisplay(list).filter { selectedMessageIds.contains($0.id) && $0.isForwardable }
    }

    private func makeBottomDockHandlers() -> ChatBottomDockHandlers {
        ChatBottomDockHandlers(
            onCancelMultiSelect: { cancelMultiSelect() },
            onCopyMultiSelect: {
                let selectedChronological = selectedChronologicalMessages()
                guard !selectedChronological.isEmpty else { return }
                let copiedText = MessageForwardLogic.formatSelectedMessagesForCopy(
                    messages: selectedChronological,
                    botName: name,
                    youLabel: hub.t("msgSenderYou"),
                    attachmentFallback: hub.t("msgForwardAttachmentOnly")
                )
                guard !copiedText.isEmpty else { return }
                copyToClipboard(copiedText)
                hub.showToast(hub.t("msgMultiCopied", ["count": "\(selectedChronological.count)"]))
                cancelMultiSelect()
            },
            onForwardMultiSelect: {
                let selectedChronological = selectedChronologicalMessages()
                guard !selectedChronological.isEmpty, hub.bots.count > 1 else { return }
                activeSheet = .forward(ForwardSheetRequest(messages: selectedChronological, merged: true))
            }
        )
    }

    private func makeScrollHandlers() -> ChatScrollHandlers {
        ChatScrollHandlers(
            makeObserverCallbacks: { hasHiddenEarlier, totalRowCount in
                makeScrollObserverCallbacks(hasHiddenEarlier: hasHiddenEarlier, totalRowCount: totalRowCount)
            },
            onExpandEarlierLegacy: { totalCount, anchorId, proxy in
                expandEarlierRowsLegacy(totalCount: totalCount, anchorId: anchorId, proxy: proxy)
            },
            onLoadOlderLegacy: { anchorId, proxy in
                loadOlderFromServerLegacy(anchorId: anchorId, proxy: proxy)
            },
            onLoadNewerFromServer: { loadNewerFromServer() },
            onJumpToLatest: { jumpToLatest() },
            onAppear: { proxy in handleThreadAppear(proxy: proxy) },
            onDisappear: { handleThreadDisappear() },
            onScrollToSearchTarget: { entryId, proxy in scrollToSearchTarget(entryId, proxy: proxy) },
            onScrollToUnreadDivider: { entryId, proxy in scrollToUnreadDivider(entryId: entryId, proxy: proxy) },
            onPendingChatScroll: { applyPendingChatScroll() },
            onUserSendScroll: { requestScrollToBottom(animated: true, force: true, settleAfterAnimation: true) },
            onBotSwitch: { oldBotId, nextBotId in handleThreadBotSwitch(oldBotId: oldBotId, nextBotId: nextBotId) },
            onListTailChange: { oldKey in handleListTailChange(oldKey: oldKey) },
            onMessageSyncSeqChange: { nextSeq, proxy in handleMessageSyncSeqChange(nextSeq: nextSeq, proxy: proxy) },
            onTailBodyChange: {
                guard !isDetachedHistoryWindow else { return }
                requestScrollToBottom(animated: false, force: false)
            },
            onAutoFollowScroll: { animated in requestScrollToBottom(animated: animated, force: false) }
        )
    }

    private func makeScrollObserverCallbacks(hasHiddenEarlier: Bool, totalRowCount: Int) -> HubChatScrollObserverCallbacks {
        HubChatScrollObserverCallbacks(
            onPinChanged: { pinned in
                if !scrollCtl.isJumpingToLatest && !isExpandingHistory {
                    if !pinned && Date() < scrollCtl.suppressAwayUntil { return }
                    scrollCtl.isPinnedToBottom = pinned
                    hub.setChatAtBottom(botId, atBottom: pinned && !isDetachedHistoryWindow)
                    if pinned {
                        scrollCtl.hasUserScrolledAway = false
                        setAwayFromBottom(false)
                    } else if scrollCtl.isUserScrolling {
                        scrollCtl.hasUserScrolledAway = true
                    }
                }
            },
            onContentHeightChanged: {
                if !isExpandingHistory && !isDetachedHistoryWindow && ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) {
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
                if scrollCtl.isJumpingToLatest { cancelJumpToLatest() }
            },
            onUserScrollStateChanged: { active in
                scrollCtl.isUserScrolling = active
                if active { scrollCtl.cancelAutoScroll() }
            },
            onNearTop: { contentHeight, normalizedY in
                guard !scrollCtl.isPinnedToBottom, !scrollCtl.isJumpingToLatest, !isExpandingHistory else { return }
                if hasHiddenEarlier {
                    expandEarlierRows(totalCount: totalRowCount, contentHeight: contentHeight, normalizedY: normalizedY)
                } else if ChatPaginationLogic.shouldTriggerServerLoadOlder(
                    supportsPagination: hub.serverSupportsMessagePagination,
                    hasHiddenEarlierLocally: false,
                    window: messageWindow
                ) {
                    loadOlderFromServer(contentHeight: contentHeight, normalizedY: normalizedY)
                }
            },
            onNearBottom: {
                guard !scrollCtl.isJumpingToLatest,
                      ChatPaginationLogic.shouldTriggerServerLoadNewer(
                          supportsPagination: hub.serverSupportsMessagePagination,
                          window: messageWindow
                      ) else { return }
                loadNewerFromServer()
            },
            isProgrammaticSettling: { Date() < scrollCtl.suppressAwayUntil },
            isKeyboardSettling: { scrollCtl.isKeyboardSettling }
        )
    }

    private func handleBotSwitch(oldBotId: String, nextBotId: String) {
        hub.setChatAtBottom(oldBotId, atBottom: false)
        resetDetachedWindowIfNeeded(for: oldBotId)
        hub.clearActiveChat(ifMatching: oldBotId, owner: ObjectIdentifier(activeChatOwner))
        hub.setActiveChat(nextBotId, owner: ObjectIdentifier(activeChatOwner), inSidebar: inDesktopSidebar)
        if !sendErr.isEmpty { sendErr = "" }
        if activeSheet != nil { activeSheet = nil }
        let nextCmds = hub.cachedCommands(for: nextBotId)
        if commands != nextCmds { commands = nextCmds }
        if pendingDrop != nil { pendingDrop = nil }
        if chatDropTargeted { chatDropTargeted = false }
        if takeoverExpanded { takeoverExpanded = false }
        if expandedTakeoverId != nil { expandedTakeoverId = nil }
        if !expandedCollabIds.isEmpty { expandedCollabIds.removeAll() }
        if !expandedBgActivityIds.isEmpty { expandedBgActivityIds.removeAll() }
        if searchJump != nil { searchJump = nil }
        if flashVisible { flashVisible = false }
        cancelJumpToLatest()
        if awayFromBottom { awayFromBottom = false }
        if newSinceBaseline != nil { newSinceBaseline = nil }
        scrollCtl.didInitialScroll = false
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.suppressAwayUntil = .distantPast
        if showSyncIndicator { showSyncIndicator = false }
        unreadDividerMsgId = nil
        unreadDividerResolved = false
        unreadScrollJump = nil
        resetHistoryWindow()
    }

    private func loadChatData() async {
        hub.setActiveChat(botId, owner: ObjectIdentifier(activeChatOwner), inSidebar: inDesktopSidebar)
        let cachedCmds = hub.cachedCommands(for: botId)
        if !cachedCmds.isEmpty && commands != cachedCmds { commands = cachedCmds }
        if applyPendingChatJumpIfNeeded() {
            // Pending aroundId jump handles message loading for this bot.
        } else if !isDetachedHistoryWindow {
            await hub.loadMessagesWithRetry(botId)
        }
        guard hub.online, !Task.isCancelled else { return }
        async let tasksFetch: [BotTask]? = try? await hub.fetchBotTasks(botId)
        async let pinnedFetch: [PinnedArtifact]? = try? await hub.fetchPinnedArtifacts(botId)
        async let ripplesFetch: [Ripple]? = try? await hub.fetchBotRipples(botId)
        async let wakeupsFetch: [DeferredWakeup]? = try? await hub.fetchWakeups(targetKind: "bot", targetId: botId)
        async let cmdsFetch: [SlashCommandItem]? = try? await hub.fetchCommands(botId)
        if hub.supports("stage.terminal") { Task { await hub.refreshTerminalTargets() } }
        _ = await (tasksFetch, pinnedFetch, ripplesFetch, wakeupsFetch)
        if let list = await cmdsFetch, !Task.isCancelled, commands != list { commands = list }
    }

    private func handleChatDisappear() {
        hub.setChatAtBottom(botId, atBottom: false)
        resetDetachedWindowIfNeeded(for: botId)
        hub.clearActiveChat(ifMatching: botId, owner: ObjectIdentifier(activeChatOwner))
    }

    private func handleForwardSelectTarget(request req: ForwardSheetRequest, targetBot: BotStatus) {
        let pending: PendingForward
        if req.merged {
            pending = MessageForwardLogic.buildMergedPendingForward(
                sourceBotId: botId,
                sourceBotName: name,
                messages: req.messages,
                youLabel: hub.t("msgSenderYou"),
                attachmentFallback: hub.t("msgForwardAttachmentOnly")
            )
        } else if let first = req.messages.first {
            pending = MessageForwardLogic.buildPendingForward(
                sourceBotId: botId,
                sourceBotName: name,
                message: first
            )
        } else {
            activeSheet = nil
            return
        }
        activeSheet = nil
        cancelMultiSelect()
        let targetDraftKey = HubStore.botDraftKey(targetBot.id)
        hub.setChatDraftPendingForward(pending, for: targetDraftKey)
        if let onSelectBot {
            onSelectBot(targetBot.id)
        } else {
            router.openBot(targetBot.id)
        }
    }

    private func handleThreadAppear(proxy: ScrollViewProxy) {
        scrollCtl.syncBaselineIds = Self.messageIdSet(in: list)
        if applyPendingChatJumpIfNeeded() {
            return
        }
        if let pendingJump = searchJump {
            scrollToSearchTarget(pendingJump.entryId, proxy: proxy)
            return
        }
        if let req = router.pendingChatScroll, req.botId == botId {
            scrollCtl.didInitialScroll = true
            applyPendingChatScroll()
        } else if !inDesktopSidebar,
                  let saved = router.savedChatScrollStates[botId],
                  !saved.pinnedToBottom,
                  saved.normalizedY > 1,
                  !list.isEmpty {
            if saved.visibleRowLimit > visibleRowLimit { visibleRowLimit = saved.visibleRowLimit }
            scrollCtl.didInitialScroll = true
            scrollCtl.isPinnedToBottom = false
            scrollCtl.hasUserScrolledAway = true
            scrollCtl.pendingRestoreY = saved.normalizedY
            scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.35)
        } else if !list.isEmpty {
            if !resolveUnreadDividerOnEntryIfNeeded() {
                performInitialBottomScroll()
            }
        } else if hub.botReadStates[botId]?.manualUnread == true {
            hub.scheduleMarkBotRead(botId)
        }
    }

    private func handleThreadDisappear() {
        if !inDesktopSidebar && scrollCtl.didInitialScroll && !isDetachedHistoryWindow {
            router.savedChatScrollStates[botId] = SavedChatScrollState(
                normalizedY: scrollCtl.lastNormalizedY,
                pinnedToBottom: scrollCtl.isPinnedToBottom,
                visibleRowLimit: visibleRowLimit
            )
        }
        scrollCtl.cancelAllTasks()
        expandResetTask?.cancel()
        expandResetTask = nil
        isExpandingHistory = false
        serverPageTask?.cancel()
        serverPageTask = nil
        jumpAroundTask?.cancel()
        jumpAroundTask = nil
        unreadAutoMarkTask?.cancel()
        unreadAutoMarkTask = nil
        scrollCtl.suppressAwayUntil = .distantPast
    }

    private func handleThreadBotSwitch(oldBotId: String, nextBotId: String) {
        if !inDesktopSidebar && scrollCtl.didInitialScroll {
            router.savedChatScrollStates[oldBotId] = SavedChatScrollState(
                normalizedY: scrollCtl.lastNormalizedY,
                pinnedToBottom: scrollCtl.isPinnedToBottom,
                visibleRowLimit: visibleRowLimit
            )
        }
        scrollCtl.cancelAllTasks()
        scrollCtl.pendingRestoreY = nil
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        scrollCtl.didInitialScroll = false
        scrollCtl.suppressAwayUntil = .distantPast
        scrollCtl.syncBaselineIds = Self.messageIdSet(in: list)
        if applyPendingChatJumpIfNeeded() {
            return
        }
        if let req = router.pendingChatScroll, req.botId == nextBotId {
            scrollCtl.didInitialScroll = true
            applyPendingChatScroll()
        } else if !inDesktopSidebar,
                  let saved = router.savedChatScrollStates[nextBotId],
                  !saved.pinnedToBottom,
                  saved.normalizedY > 1,
                  !list.isEmpty {
            if saved.visibleRowLimit > visibleRowLimit { visibleRowLimit = saved.visibleRowLimit }
            scrollCtl.didInitialScroll = true
            scrollCtl.isPinnedToBottom = false
            scrollCtl.hasUserScrolledAway = true
            scrollCtl.pendingRestoreY = saved.normalizedY
            scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.35)
        } else if !list.isEmpty {
            if !resolveUnreadDividerOnEntryIfNeeded() {
                performInitialBottomScroll()
            }
        } else if hub.botReadStates[nextBotId]?.manualUnread == true {
            hub.scheduleMarkBotRead(nextBotId)
        }
    }

    private func handleListTailChange(oldKey: ChatListTailKey) {
        if applyPendingChatJumpIfNeeded() { return }
        if let req = router.pendingChatScroll, req.botId == botId {
            scrollCtl.didInitialScroll = true
            applyPendingChatScroll()
        } else if !scrollCtl.didInitialScroll && !list.isEmpty {
            if !resolveUnreadDividerOnEntryIfNeeded() {
                performInitialBottomScroll()
            }
        } else if !list.isEmpty && !isDetachedHistoryWindow {
            let oldLastId = oldKey.lastId
            let curLastId = list.last?.id ?? ""
            let userMsg = !curLastId.isEmpty && curLastId != oldLastId && list.last?.role == "user"
            if userMsg {
                scrollCtl.isPinnedToBottom = true
                scrollCtl.hasUserScrolledAway = false
                scrollCtl.isUserScrolling = false
                setAwayFromBottom(false)
                hub.setChatAtBottom(botId, atBottom: true)
                scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
            }
            requestScrollToBottom(animated: userMsg, force: userMsg, settleAfterAnimation: userMsg)
        }
    }

    private func handleMessageSyncSeqChange(nextSeq: Int, proxy: ScrollViewProxy) {
        guard nextSeq > 0, !list.isEmpty else { return }
        let firstNewId = ChatSearchLogic.firstSyncedNewMessageId(baseline: scrollCtl.syncBaselineIds, messages: list)
        scrollCtl.syncBaselineIds = Self.messageIdSet(in: list)
        if applyPendingChatJumpIfNeeded() { return }
        if let req = router.pendingChatScroll, req.botId == botId {
            scrollCtl.didInitialScroll = true
            applyPendingChatScroll()
            return
        }
        if !unreadDividerResolved && resolveUnreadDividerOnEntryIfNeeded() {
            return
        }
        guard !isDetachedHistoryWindow,
              ChatSearchLogic.shouldFollowHistorySync(
                  hasUserScrolledAway: scrollCtl.hasUserScrolledAway,
                  hasTopScrollRequest: hasTopPendingScroll,
                  isSearchingJump: searchJump != nil
              ) else { return }
        if let firstNewId {
            snapToFirstNewAfterSync(firstNewId, proxy: proxy)
        } else {
            snapToLatestAfterSync()
        }
    }

    private func openBotDesktop() {
        let toTarget: String
        if let to = hub.takeovers.first(where: { $0.botId == botId }) {
            let matchedTask = to.taskId.flatMap { hub.task(for: $0, botId: botId) }
            toTarget = StageStateOps.resolveTakeoverTarget(takeover: to, task: matchedTask)
        } else if let dt = bot?.desktopTarget, !dt.isEmpty {
            toTarget = dt
        } else if let to = hub.takeovers.first {
            let matchedTask = to.taskId.flatMap { tid in to.botId.flatMap { hub.task(for: tid, botId: $0) } }
            toTarget = StageStateOps.resolveTakeoverTarget(takeover: to, task: matchedTask)
        } else {
            let active = hub.activeDesktopTarget.target
            toTarget = active.isEmpty ? "local" : active
        }
        router.openDesktop(toTarget, botId: botId)
    }

    private func emitScrollEdge(_ edge: Edge, animated: Bool, force: Bool = false) { scrollCtl.scrollToEdge(edge, animated: animated, force: force) }

    private func requestScrollToBottom(animated: Bool, force: Bool, settleAfterAnimation: Bool = false) {
        guard ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
        if !force && !animated && !settleAfterAnimation && scrollCtl.scrollBottomTask != nil { return }
        SyncPerfSignposts.event(SyncPerfSignposts.scrollToBottom)
        scrollCtl.cancelAutoScroll()
        scrollCtl.scrollBottomTask = Task { @MainActor in
            defer { scrollCtl.scrollBottomTask = nil }
            await Task.yield()
            guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
            emitScrollEdge(.bottom, animated: animated, force: force)
            if animated && settleAfterAnimation {
                try? await Task.sleep(for: .milliseconds(260))
                guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
                emitScrollEdge(.bottom, animated: false, force: force)
            }
        }
    }

    private func performInitialBottomScroll() {
        guard !scrollCtl.didInitialScroll else { return }
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        hub.setChatAtBottom(botId, atBottom: !isDetachedHistoryWindow)
        if !isDetachedHistoryWindow { hub.scheduleMarkBotRead(botId) }
        if scrollCtl.syncBaselineIds.isEmpty && !list.isEmpty { scrollCtl.syncBaselineIds = Self.messageIdSet(in: list) }
        setAwayFromBottom(false)
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.35)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        let sidebar = inDesktopSidebar
        scrollCtl.scrollBottomTask = Task { @MainActor in
            defer { scrollCtl.scrollBottomTask = nil }
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false, force: sidebar)
        }
    }

    @discardableResult
    private func resolveUnreadDividerOnEntryIfNeeded() -> Bool {
        guard !unreadDividerResolved else { return unreadDividerMsgId != nil }
        guard hub.serverSupportsReadSync else {
            unreadDividerResolved = true
            return false
        }
        let readState = hub.botReadStates[botId]
        guard let readState, readState.unreadCount > 0 || readState.manualUnread else {
            if !list.isEmpty { unreadDividerResolved = true }
            return false
        }
        guard !list.isEmpty else { return false }
        unreadDividerResolved = true
        if let divMsgId = ChatUnreadLogic.resolveEntryUnreadDividerId(readState: readState, messages: list) {
            unreadDividerMsgId = divMsgId
            let entries = timelineEntries
            let targetEntryId = timelineEntryId(forMessage: divMsgId)
            if let idx = entries.firstIndex(where: { $0.id == targetEntryId }) {
                let needed = ChatTimelineWindow.limitCovering(index: idx, totalCount: entries.count, currentLimit: visibleRowLimit, buffer: 4)
                if visibleRowLimit < needed { visibleRowLimit = needed }
                scrollCtl.didInitialScroll = true
                scrollCtl.isPinnedToBottom = false
                scrollCtl.hasUserScrolledAway = false
                scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
                hub.setChatAtBottom(botId, atBottom: false)
                unreadScrollJump = ChatSearchJump(seq: (unreadScrollJump?.seq ?? 0) + 1, entryId: "unread-divider")
                let remainingCount = entries.count - idx
                scheduleShortUnreadAutoMarkReadIfVisible(remainingEntries: remainingCount)
                return true
            }
        }
        if readState.unreadCount > 0,
           let firstUnread = readState.firstUnreadMsgId?.trimmingCharacters(in: .whitespacesAndNewlines),
           !firstUnread.isEmpty,
           hub.serverSupportsMessagePagination {
            unreadDividerMsgId = firstUnread
            scrollCtl.didInitialScroll = true
            scrollCtl.isPinnedToBottom = false
            scrollCtl.hasUserScrolledAway = true
            hub.setChatAtBottom(botId, atBottom: false)
            let targetBot = botId
            jumpAroundTask?.cancel()
            jumpAroundTask = Task { @MainActor in
                let found = await hub.loadMessagesAround(targetBot, messageId: firstUnread)
                guard !Task.isCancelled, botId == targetBot else { return }
                if found {
                    visibleRowLimit = max(visibleRowLimit, timelineEntries.count + 10)
                    try? await Task.sleep(for: .milliseconds(60))
                    guard !Task.isCancelled, botId == targetBot else { return }
                    unreadScrollJump = ChatSearchJump(seq: (unreadScrollJump?.seq ?? 0) + 1, entryId: "unread-divider")
                } else {
                    unreadDividerMsgId = nil
                    scrollCtl.didInitialScroll = false
                    performInitialBottomScroll()
                }
            }
            return true
        }
        hub.scheduleMarkBotRead(botId)
        return false
    }

    private func scheduleShortUnreadAutoMarkReadIfVisible(remainingEntries: Int) {
        unreadAutoMarkTask?.cancel()
        let targetBot = botId
        unreadAutoMarkTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(480))
            guard !Task.isCancelled, botId == targetBot, !isDetachedHistoryWindow else { return }
            let fitsViewport = scrollCtl.lastContainerHeight > 0 && scrollCtl.lastContentHeight <= scrollCtl.lastContainerHeight + 40
            if scrollCtl.isPinnedToBottom || fitsViewport || (!awayFromBottom && remainingEntries <= 4) {
                hub.setChatAtBottom(targetBot, atBottom: true)
                hub.scheduleMarkBotRead(targetBot)
            }
        }
    }

    private func scrollToUnreadDivider(entryId: String, proxy: ScrollViewProxy) {
        scrollCtl.cancelAutoScroll()
        scrollCtl.searchScrollTask?.cancel()
        let targetBot = botId
        scrollCtl.searchScrollTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, !scrollCtl.isUserScrolling else { return }
            proxy.scrollTo(entryId, anchor: .top)
            try? await Task.sleep(for: .milliseconds(140))
            guard !Task.isCancelled, botId == targetBot, !scrollCtl.isUserScrolling else { return }
            proxy.scrollTo(entryId, anchor: .top)
        }
    }

    private func resetDetachedWindowIfNeeded(for targetBot: String) {
        guard hub.messageWindow(for: targetBot).isDetachedHistoryWindow else { return }
        hub.messageWindowGen[targetBot] = (hub.messageWindowGen[targetBot] ?? 0) + 1
        var win = hub.messageWindow(for: targetBot)
        win.hasMoreAfter = false
        win.isLoadingAfter = false
        win.detachedNewMessageCount = 0
        hub.messageWindows[targetBot] = win
        hub.messageEtags.removeValue(forKey: targetBot)
        hub.messageGapBots.insert(targetBot)
        hub.syncedMessageBots.remove(targetBot)
    }

    @discardableResult
    private func applyPendingChatJumpIfNeeded() -> Bool {
        guard let req = router.pendingChatJump, req.botId == botId else { return false }
        router.pendingChatJump = nil
        jumpToMessageById(req.messageId)
        return true
    }

    private func snapToLatestAfterSync() {
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        setAwayFromBottom(false)
        if visibleRowLimit > ChatTimelineWindow.initialLimit { visibleRowLimit = ChatTimelineWindow.initialLimit }
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.4)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        scrollCtl.scrollBottomTask = Task { @MainActor in
            defer { scrollCtl.scrollBottomTask = nil }
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false)
        }
    }

    private func snapToFirstNewAfterSync(_ targetId: String, proxy: ScrollViewProxy) {
        let entries = timelineEntries
        guard let idx = entries.firstIndex(where: { entry in
            switch entry {
            case let .message(m): return m.id == targetId
            case let .collab(_, _, items, _): return items.contains(where: { $0.id == targetId })
            }
        }) else {
            snapToLatestAfterSync()
            return
        }
        let targetEntryId = entries[idx].id
        let neededLimit = ChatTimelineWindow.limitCovering(index: idx, totalCount: entries.count, currentLimit: visibleRowLimit, buffer: 4)
        if visibleRowLimit < neededLimit { visibleRowLimit = neededLimit }
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = false
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        setAwayFromBottom(false)
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.5)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        scrollCtl.scrollBottomTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, botId == targetBot, !scrollCtl.isUserScrolling else { return }
            proxy.scrollTo(targetEntryId, anchor: .top)
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, botId == targetBot, !scrollCtl.isUserScrolling else { return }
            proxy.scrollTo(targetEntryId, anchor: .top)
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
        if req.position == "top" { visibleRowLimit = max(visibleRowLimit, timelineEntries.count) }
        let edge: Edge = req.position == "top" ? .top : .bottom
        emitScrollEdge(edge, animated: false, force: true)
    }

    private func resetHistoryWindow() {
        expandResetTask?.cancel()
        expandResetTask = nil
        serverPageTask?.cancel()
        serverPageTask = nil
        jumpAroundTask?.cancel()
        jumpAroundTask = nil
        unreadAutoMarkTask?.cancel()
        unreadAutoMarkTask = nil
        if isExpandingHistory { isExpandingHistory = false }
        if prependAnchor != nil { prependAnchor = nil }
        if visibleRowLimit != ChatTimelineWindow.initialLimit { visibleRowLimit = ChatTimelineWindow.initialLimit }
    }

    private func loadOlderFromServer(contentHeight: Double, normalizedY: Double) {
        guard serverPageTask == nil else { return }
        let targetBot = botId
        isExpandingHistory = true
        serverPageTask = Task { @MainActor in
            defer { serverPageTask = nil }
            let added = await hub.loadOlderMessages(targetBot)
            guard !Task.isCancelled, botId == targetBot else {
                isExpandingHistory = false
                return
            }
            if added > 0 {
                let prevH = scrollCtl.lastContentHeight > 0 ? scrollCtl.lastContentHeight : contentHeight
                let prevY = scrollCtl.lastNormalizedY >= 0 ? scrollCtl.lastNormalizedY : normalizedY
                prependAnchor = HubScrollPrependAnchor(seq: (prependAnchor?.seq ?? 0) + 1, prevContentHeight: prevH, prevNormalizedY: prevY)
                visibleRowLimit += added
                expandResetTask?.cancel()
                expandResetTask = Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(220))
                    guard !Task.isCancelled, botId == targetBot else { return }
                    isExpandingHistory = false
                }
            } else {
                isExpandingHistory = false
            }
        }
    }

    private func loadOlderFromServerLegacy(anchorId: String, proxy: ScrollViewProxy) {
        guard serverPageTask == nil else { return }
        let targetBot = botId
        isExpandingHistory = true
        serverPageTask = Task { @MainActor in
            defer { serverPageTask = nil }
            let added = await hub.loadOlderMessages(targetBot)
            guard !Task.isCancelled, botId == targetBot else {
                isExpandingHistory = false
                return
            }
            if added > 0 {
                visibleRowLimit += added
                await Task.yield()
                guard !Task.isCancelled, botId == targetBot else { isExpandingHistory = false; return }
                proxy.scrollTo(anchorId, anchor: .top)
                try? await Task.sleep(for: .milliseconds(180))
            }
            isExpandingHistory = false
        }
    }

    private func loadNewerFromServer() {
        guard serverPageTask == nil else { return }
        let targetBot = botId
        serverPageTask = Task { @MainActor in
            defer { serverPageTask = nil }
            let added = await hub.loadNewerMessages(targetBot)
            guard !Task.isCancelled, botId == targetBot else { return }
            if added > 0 {
                visibleRowLimit += added
            }
        }
    }

    private func expandEarlierRows(totalCount: Int, contentHeight: Double, normalizedY: Double) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleRowLimit, totalCount: totalCount)
        guard nextLimit > visibleRowLimit else { return }
        isExpandingHistory = true
        prependAnchor = HubScrollPrependAnchor(seq: (prependAnchor?.seq ?? 0) + 1, prevContentHeight: contentHeight, prevNormalizedY: normalizedY)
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

    private func toggleDetailPanel() {
        router.detailOpen.toggle()
    }

    private func openSearch() {
        if !searchPresented { searchPresented = true }
        searchResultsVisible = true
        searchFocusSeq += 1
    }

    private func toggleSearch() {
        if searchPresented { closeSearch() } else { openSearch() }
    }

    private func closeSearch() {
        hubDismissKeyboard()
        resetSearch()
    }

    private var searchActive: Bool { !inDesktopSidebar && searchPresented && !ChatSearchLogic.normalizedQuery(searchQuery).isEmpty }
    private var searchLoadedIds: Set<String> { ChatSearchLogic.loadedIds(list) }

    private func searchSenderName(_ hit: ChatHistoryHit) -> String {
        switch ChatSearchLogic.sender(role: hit.role, from: hit.from, to: hit.to) {
        case .you: return hub.t("chatSearchYou")
        case .bot: return name
        case let .peer(peerId): return hub.bot(for: peerId)?.displayName ?? peerId
        }
    }

    private func runSearch() async {
        let q = inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery)
        guard !q.isEmpty else {
            interaction.lastSearchedQuery = ""
            searchHits = []
            searchPhase = .idle
            searchCurrent = -1
            searchResultsVisible = true
            flashEntryId = nil
            return
        }
        if interaction.lastSearchedQuery == q && searchPhase == .done { return }
        searchPhase = .loading
        searchResultsVisible = true
        try? await Task.sleep(for: .milliseconds(ChatSearchLogic.debounceMilliseconds))
        guard !Task.isCancelled else { return }
        do {
            let hits = try await hub.searchChatHistory(botId, query: q)
            guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }
            interaction.lastSearchedQuery = q
            searchHits = hits
            searchCurrent = -1
            searchPhase = .done
        } catch {
            guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }
            interaction.lastSearchedQuery = ""
            searchHits = []
            searchCurrent = -1
            searchPhase = .failed
        }
    }

    private func resetSearch() {
        interaction.resetSearch()
        if flashEntryId != nil { flashEntryId = nil }
    }

    private func stepSearch(_ direction: ChatSearchLogic.Direction) {
        let next = ChatSearchLogic.step(searchHits, loaded: searchLoadedIds, current: searchCurrent, direction: direction, allowUnloadedJump: hub.serverSupportsMessagePagination)
        if next >= 0 { jumpToSearchHit(next) }
    }

    private func jumpToSearchHit(_ i: Int) {
        guard searchHits.indices.contains(i) else { return }
        let hit = searchHits[i]
        guard ChatSearchLogic.isHitJumpable(hit, loaded: searchLoadedIds, allowUnloadedJump: hub.serverSupportsMessagePagination) else { return }
        searchCurrent = i
        searchResultsVisible = false
        hubDismissKeyboard()
        searchFeedbackSeq += 1
        jumpToMessageById(hit.messageId)
    }

    private func timelineEntryId(forMessage messageId: String) -> String { timelineSnapshot.entryIdByMessageId[messageId] ?? messageId }

    private func bgActivityBundleId(containingEntryId entryId: String) -> String? {
        let uiMode = hub.resolvedUIMode
        let unreadEntryId = unreadDividerMsgId.map { timelineSnapshot.entryIdByMessageId[$0] ?? $0 }
        let built = BackgroundActivityGrouper.buildStreamSegments(
            rows: timelineSnapshot.rows,
            overlayByRowId: [:],
            trailingOverlays: [],
            botId: botId,
            showTools: uiMode.chatFlag("tools"),
            showSubagents: uiMode.chatFlag("subagents"),
            unreadDividerEntryId: unreadEntryId,
            collabStatus: { _, _, _ in .completed },
            taskLookup: { tid, targetBotId in hub.task(for: tid, botId: targetBotId) },
            rippleLookup: { rid, targetBotId in hub.ripple(for: rid, botId: targetBotId) }
        )
        return BackgroundActivityGrouper.bundleId(containingItemId: entryId, in: built.segments)
    }

    private func jumpToMessageById(_ targetId: String) {
        let entries = timelineEntries
        if let idx = entries.firstIndex(where: { entry in
            switch entry {
            case let .message(m): return m.id == targetId
            case let .collab(_, _, items, _): return items.contains(where: { $0.id == targetId })
            }
        }) {
            let targetEntry = entries[idx]
            var needsDelay = false
            if case let .message(m) = targetEntry, m.role == "agent_reply", !hub.expandedAgentReplyIds.contains(m.id) {
                hub.expandedAgentReplyIds.insert(m.id)
                needsDelay = true
            } else if case .collab = targetEntry, !expandedCollabIds.contains(targetEntry.id) {
                expandedCollabIds.insert(targetEntry.id)
                needsDelay = true
            }
            if let bundleId = bgActivityBundleId(containingEntryId: targetEntry.id),
               !expandedBgActivityIds.contains(bundleId) {
                expandedBgActivityIds.insert(bundleId)
                needsDelay = true
            }
            let neededLimit = ChatTimelineWindow.limitCovering(index: idx, totalCount: entries.count, currentLimit: visibleRowLimit)
            if visibleRowLimit < neededLimit {
                visibleRowLimit = neededLimit
                needsDelay = true
            }
            if needsDelay {
                let targetBot = botId
                let entryId = targetEntry.id
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(90))
                    guard botId == targetBot else { return }
                    searchJump = ChatSearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
                }
            } else {
                searchJump = ChatSearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: targetEntry.id)
            }
            return
        }
        guard hub.serverSupportsMessagePagination else {
            hub.showToast(hub.t("chatMessageNotFound"))
            return
        }
        let targetBot = botId
        scrollCtl.didInitialScroll = true
        scrollCtl.isPinnedToBottom = false
        scrollCtl.hasUserScrolledAway = true
        hub.setChatAtBottom(targetBot, atBottom: false)
        jumpAroundTask?.cancel()
        jumpAroundTask = Task { @MainActor in
            let found = await hub.loadMessagesAround(targetBot, messageId: targetId)
            guard !Task.isCancelled, botId == targetBot else { return }
            guard found else {
                hub.showToast(hub.t("chatMessageNotFound"))
                return
            }
            let updatedEntries = timelineEntries
            visibleRowLimit = max(visibleRowLimit, updatedEntries.count + 10)
            if list.contains(where: { $0.id == targetId && $0.role == "agent_reply" }) {
                hub.expandedAgentReplyIds.insert(targetId)
            }
            let entryId = timelineEntryId(forMessage: targetId)
            if entryId.hasPrefix("collab_") {
                expandedCollabIds.insert(entryId)
            }
            if let bundleId = bgActivityBundleId(containingEntryId: entryId) {
                expandedBgActivityIds.insert(bundleId)
            }
            try? await Task.sleep(for: .milliseconds(70))
            guard !Task.isCancelled, botId == targetBot else { return }
            searchJump = ChatSearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
        }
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
            if reduceMotion { proxy.scrollTo(entryId, anchor: .center) } else {
                withAnimation(.smooth(duration: 0.30)) { proxy.scrollTo(entryId, anchor: .center) }
            }
            try? await Task.sleep(for: .milliseconds(240))
            guard !Task.isCancelled, botId == targetBot else { return }
            if reduceMotion { proxy.scrollTo(entryId, anchor: .center) } else {
                withAnimation(.easeOut(duration: 0.16)) { proxy.scrollTo(entryId, anchor: .center) }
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

    private var newMessageCount: Int {
        if isDetachedHistoryWindow {
            return max(messageWindow.detachedNewMessageCount, hub.unread[botId] ?? 0)
        }
        return ChatSearchLogic.newMessageCount(baseline: newSinceBaseline, messages: list, liveIds: hub.liveMessageIds[botId] ?? [])
    }

    private func setAwayFromBottom(_ away: Bool) {
        guard away != awayFromBottom else { return }
        newSinceBaseline = away ? Set(list.map(\.id)) : nil
        if reduceMotion { awayFromBottom = away } else {
            withAnimation(.easeOut(duration: 0.15)) { awayFromBottom = away }
        }
    }

    private func cancelJumpToLatest() { scrollCtl.cancelJumpToLatest() }

    private func jumpToLatest() {
        scrollCtl.cancelAutoScroll()
        scrollCtl.searchScrollTask?.cancel()
        scrollCtl.searchScrollTask = nil
        scrollCtl.jumpSettleTask?.cancel()
        jumpAroundTask?.cancel()
        jumpAroundTask = nil
        serverPageTask?.cancel()
        serverPageTask = nil
        let wasDetached = isDetachedHistoryWindow
        scrollCtl.isJumpingToLatest = true
        scrollCtl.isPinnedToBottom = true
        scrollCtl.hasUserScrolledAway = false
        scrollCtl.isUserScrolling = false
        jumpLatestFeedbackSeq += 1
        let seq = jumpLatestFeedbackSeq
        let targetBot = botId
        newSinceBaseline = nil
        if reduceMotion { awayFromBottom = false } else {
            withAnimation(.easeOut(duration: 0.16)) { awayFromBottom = false }
        }
        if wasDetached {
            scrollCtl.jumpSettleTask = Task { @MainActor in
                await hub.returnToLatestMessages(targetBot)
                guard !Task.isCancelled, botId == targetBot, jumpLatestFeedbackSeq == seq else { return }
                if visibleRowLimit > ChatTimelineWindow.initialLimit { visibleRowLimit = ChatTimelineWindow.initialLimit }
                hub.setChatAtBottom(targetBot, atBottom: true)
                hub.scheduleMarkBotRead(targetBot)
                jumpToBottomSeq += 1
                try? await Task.sleep(for: .milliseconds(260))
                guard !Task.isCancelled, botId == targetBot, jumpLatestFeedbackSeq == seq else { return }
                emitScrollEdge(.bottom, animated: false, force: true)
                scrollCtl.isJumpingToLatest = false
            }
            return
        }
        hub.setChatAtBottom(targetBot, atBottom: true)
        hub.scheduleMarkBotRead(targetBot)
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

    private func openImageGallery(for media: MessageMedia) {
        let fallback = hub.t("imageAltFallback")
        let allowForward = hub.bots.count > 1
        let ordered = orderMessagesForDisplay(list)
        let gallery = ImageGalleryBuilder.build(messages: ordered, allowForward: allowForward, fallbackName: fallback)
        let forwardHandler: ((String) -> Void)? = allowForward ? { msgId in
            if let found = ordered.first(where: { $0.id == msgId }), found.isForwardable {
                activeSheet = .forward(ForwardSheetRequest(messages: [found], merged: false))
            }
        } : nil
        if let idx = ImageGalleryBuilder.index(in: gallery, for: media) {
            router.imageGallery = ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: forwardHandler)
        } else {
            router.imageGallery = ImageGalleryPresentation(
                items: [ImageGalleryBuilder.item(from: media, fallbackName: fallback)],
                initialIndex: 0,
                onForwardMessage: nil
            )
        }
    }

    private func openMarkdownImagePreview(urlString: String, alt: String) {
        let fallback = hub.t("imageAltFallback")
        let allowForward = hub.bots.count > 1
        let ordered = orderMessagesForDisplay(list)
        let gallery = ImageGalleryBuilder.build(messages: ordered, allowForward: allowForward, fallbackName: fallback)
        let forwardHandler: ((String) -> Void)? = allowForward ? { msgId in
            if let found = ordered.first(where: { $0.id == msgId }), found.isForwardable {
                activeSheet = .forward(ForwardSheetRequest(messages: [found], merged: false))
            }
        } : nil
        if let idx = ImageGalleryBuilder.index(in: gallery, forURL: urlString) {
            router.imageGallery = ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: forwardHandler)
        } else {
            let item = ImageGalleryItem(
                id: "md:chat:\(urlString)",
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
}

private struct ChatCompactSheetShell<Content: View>: View {
    @Environment(HubStore.self) private var hub
    let botId: String
    let name: String
    let onSelectBot: ((String) -> Void)?
    let onCloseSidebar: (() -> Void)?
    @ViewBuilder let content: () -> Content

    var body: some View {
        HubSheetScaffold(title: name, onClose: onCloseSidebar) {
            content()
        }
        .toolbar {
            if onSelectBot != nil, !hub.bots.isEmpty {
                ToolbarItem(placement: .principal) {
                    Menu {
                        StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in onSelectBot?(nextId) }
                    } label: {
                        HStack(spacing: 6) {
                            ChatSidebarTitleView(botId: botId)
                            Image(systemName: "chevron.down")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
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
    }
}

private struct ChatSheetContentView: View {
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let route: ChatSheetRoute
    let botId: String
    let botName: String
    let onDismiss: () -> Void
    let onQuote: (ChatMessage, String) -> Void
    let onForwardSelectTarget: (ForwardSheetRequest, BotStatus) -> Void
    let onPreviewMedia: (MessageMedia) -> Void

    var body: some View {
        switch route {
        case let .previewMedia(media):
            TextAttachmentPreviewSheet(mode: .sent(media))
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
                .environment(\.hubCompact, compact)
        case let .selectText(msg):
            MessageSelectTextSheet(
                message: msg,
                botName: botName,
                onQuote: { selected in onQuote(msg, selected) },
                onDismiss: onDismiss
            )
        case let .forward(req):
            MessageForwardSheet(
                sourceBotId: botId,
                sourceBotName: botName,
                messages: req.messages,
                merged: req.merged,
                onDismiss: onDismiss,
                onSelectTarget: { targetBot in onForwardSelectTarget(req, targetBot) }
            )
        case let .mergedDetail(msg):
            MergedForwardDetailSheet(
                message: msg,
                botId: botId,
                onPreviewMedia: onPreviewMedia,
                onDismiss: onDismiss
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
        }
    }
}

private struct ChatSheetHostModifier: ViewModifier {
    @Binding var activeSheet: ChatSheetRoute?
    let botId: String
    let botName: String
    let onQuote: (ChatMessage, String) -> Void
    let onForwardSelectTarget: (ForwardSheetRequest, BotStatus) -> Void
    let onPreviewMedia: (MessageMedia) -> Void

    func body(content: Content) -> some View {
        content.sheet(item: $activeSheet) { route in
            ChatSheetContentView(
                route: route,
                botId: botId,
                botName: botName,
                onDismiss: { activeSheet = nil },
                onQuote: onQuote,
                onForwardSelectTarget: onForwardSelectTarget,
                onPreviewMedia: onPreviewMedia
            )
            .hubSheetFrame(width: route.sheetSize.width, height: route.sheetSize.height)
        }
    }
}

private struct ChatLifecycleTasksHost: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let botId: String
    let inDesktopSidebar: Bool
    let searchQuery: String
    @Binding var showSyncIndicator: Bool
    @Binding var showDelayedConnecting: Bool
    let onRunSearch: () async -> Void
    let onFocusChatSearch: () -> Void
    let onLoadChat: () async -> Void

    private var isSyncingMessages: Bool {
        hub.loadingMessageBots.contains(botId) || (!hub.isConnected && hub.connState == .connecting)
    }

    var body: some View {
        let isEmptyList = hub.projectedMessages(for: botId).isEmpty
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .task(id: ChatSearchTaskKey(botId: botId, query: inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery))) {
                await onRunSearch()
            }
            .onReceive(NotificationCenter.default.publisher(for: .hubFocusChatSearch)) { _ in
                guard !inDesktopSidebar, !router.inSettings, router.botInfoBotId == nil, router.desktop == nil else { return }
                onFocusChatSearch()
            }
            .task(id: ChatSyncIndicatorTaskKey(botId: botId, isSyncing: isSyncingMessages, isConnected: hub.isConnected, isEmpty: isEmptyList)) {
                guard ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: isSyncingMessages, hasMessages: !hub.projectedMessages(for: botId).isEmpty) else {
                    showSyncIndicator = false
                    return
                }
                try? await Task.sleep(for: .milliseconds(ChatSyncIndicatorPolicy.emptyLoadDelayMs))
                guard !Task.isCancelled,
                      ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: isSyncingMessages, hasMessages: !hub.projectedMessages(for: botId).isEmpty) else { return }
                showSyncIndicator = true
            }
            .task(id: ChatConnectingDelayTaskKey(isConnecting: hub.connState == .connecting, isEmpty: hub.bots.isEmpty)) {
                guard hub.connState == .connecting else { showDelayedConnecting = false; return }
                let delayMs = ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: !hub.bots.isEmpty)
                try? await Task.sleep(for: .milliseconds(delayMs))
                guard !Task.isCancelled, hub.connState == .connecting else { return }
                showDelayedConnecting = true
            }
            .task(id: ChatLoadTaskKey(botId: botId, isConnected: hub.isConnected, online: hub.online)) {
                await onLoadChat()
            }
    }
}

private struct ChatLifecycleStateHost: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let botId: String
    let inDesktopSidebar: Bool
    let onBotSwitch: (String, String) -> Void
    let onPendingChatJump: () -> Void
    let onDisappearChat: () -> Void

    var body: some View {
        let botMissing = !hub.bots.isEmpty && hub.botIndex(for: botId) == nil
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onChange(of: botId) { oldBotId, nextBotId in
                onBotSwitch(oldBotId, nextBotId)
            }
            .onChange(of: router.pendingChatJump) { _, _ in
                onPendingChatJump()
            }
            .onChange(of: botMissing) { _, missing in
                if !inDesktopSidebar, missing { router.closeBot() }
            }
            .onDisappear {
                onDisappearChat()
            }
    }
}

private struct ChatLifecycleModifier: ViewModifier {
    let botId: String
    let inDesktopSidebar: Bool
    let searchQuery: String
    @Binding var showSyncIndicator: Bool
    @Binding var showDelayedConnecting: Bool
    let onRunSearch: () async -> Void
    let onFocusChatSearch: () -> Void
    let onBotSwitch: (String, String) -> Void
    let onLoadChat: () async -> Void
    let onPendingChatJump: () -> Void
    let onDisappearChat: () -> Void

    func body(content: Content) -> some View {
        content
            .background {
                ChatLifecycleTasksHost(
                    botId: botId,
                    inDesktopSidebar: inDesktopSidebar,
                    searchQuery: searchQuery,
                    showSyncIndicator: $showSyncIndicator,
                    showDelayedConnecting: $showDelayedConnecting,
                    onRunSearch: onRunSearch,
                    onFocusChatSearch: onFocusChatSearch,
                    onLoadChat: onLoadChat
                )
            }
            .background {
                ChatLifecycleStateHost(
                    botId: botId,
                    inDesktopSidebar: inDesktopSidebar,
                    onBotSwitch: onBotSwitch,
                    onPendingChatJump: onPendingChatJump,
                    onDisappearChat: onDisappearChat
                )
            }
    }
}

private struct ChatDropHintOverlay: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let targeted: Bool
    let ink: Color

    var body: some View {
        if targeted {
            Text(hub.t("dropFilesHint"))
                .font(AppFont.font(.body, weight: .medium))
                .foregroundStyle(ink)
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .background(p.card, in: Capsule())
                .overlay(Capsule().stroke(ink, lineWidth: 1.5))
                .allowsHitTesting(false)
        }
    }
}

private struct ChatInteractionModifier: ViewModifier {
    @Environment(\.palette) private var p
    let botId: String
    let inDesktopSidebar: Bool
    let compactSheetSidebar: Bool
    let palInk: Color
    let searchFeedbackSeq: Int
    let jumpLatestFeedbackSeq: Int
    @Binding var chatDropTargeted: Bool
    @Binding var pendingDrop: (seq: Int, urls: [URL])?
    let multiSelectMode: Bool
    let hasActiveSheet: Bool
    let onOpenMarkdownImagePreview: (String, String) -> Void
    let onCancelMultiSelect: () -> Void

    func body(content: Content) -> some View {
        content
            .sensoryFeedback(.selection, trigger: searchFeedbackSeq)
            .sensoryFeedback(.impact(weight: .light), trigger: jumpLatestFeedbackSeq)
            .hubDropAttachments(isTargeted: $chatDropTargeted) { urls in
                let seq = (pendingDrop?.seq ?? 0) + 1
                pendingDrop = (seq, urls)
            }
            .overlay {
                ChatDropHintOverlay(targeted: chatDropTargeted, ink: palInk)
            }
            .hubSplitColumnSurface(inGlassColumn: inDesktopSidebar && !compactSheetSidebar, fallback: p.page)
            .hubMarkdownFileLinks(botId: botId)
            .environment(\.markdownImagePreviewHandler) { rawURL, alt in
                onOpenMarkdownImagePreview(rawURL, alt)
            }
            .onKeyPress(.escape) {
                guard multiSelectMode, !hasActiveSheet else { return .ignored }
                onCancelMultiSelect()
                return .handled
            }
    }
}

private struct ChatMainColumnView: View {
    let botId: String
    let name: String
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let showSidebarHeader: Bool
    let compactSheetSidebar: Bool
    let showDelayedConnecting: Bool
    let showSyncIndicator: Bool
    let isSyncingMessages: Bool
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var searchQuery: String
    let searchPresented: Bool
    let searchFocusSeq: Int
    let searchHits: [ChatHistoryHit]
    let searchPhase: ChatSearchPhase
    let searchCurrent: Int
    @Binding var searchResultsVisible: Bool
    let searchActive: Bool
    let searchLoadedIds: Set<String>
    @Binding var sendErr: String
    @Binding var replyingTo: MessageReplyTo?
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    @Binding var takeoverExpanded: Bool
    @Binding var expandedTakeoverId: String?
    let expandedCollabIds: Set<String>
    let expandedBgActivityIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let awayFromBottom: Bool
    let newMessageCount: Int
    let visibleRowLimit: Int
    let prependAnchor: HubScrollPrependAnchor?
    let unreadDividerMsgId: String?
    let jumpToBottomSeq: Int
    let userSendSeq: Int
    let searchJump: ChatSearchJump?
    let unreadScrollJump: ChatSearchJump?
    let scrollCtl: HubChatScrollController
    let rowActions: ChatRowActions
    let onSelectBot: ((String) -> Void)?
    let onCloseSidebar: (() -> Void)?
    let onStepSearch: (ChatSearchLogic.Direction) -> Void
    let onCloseSearch: () -> Void
    let onSearchSenderName: (ChatHistoryHit) -> String
    let onJumpToSearchHit: (Int) -> Void
    let dockHandlers: ChatBottomDockHandlers
    let scrollHandlers: ChatScrollHandlers

    var body: some View {
        VStack(spacing: 0) {
            if inDesktopSidebar && showSidebarHeader && !compactSheetSidebar {
                ChatSidebarHeaderView(
                    botId: botId,
                    name: name,
                    onSelectBot: onSelectBot,
                    onCloseSidebar: onCloseSidebar
                )
            }
            ChatTopBannersView(
                botId: botId,
                inDesktopSidebar: inDesktopSidebar,
                showDelayedConnecting: showDelayedConnecting,
                takeoverExpanded: $takeoverExpanded,
                expandedTakeoverId: $expandedTakeoverId
            )
            ChatSearchSectionView(
                inDesktopSidebar: inDesktopSidebar,
                searchPresented: searchPresented,
                query: $searchQuery,
                focusTrigger: searchFocusSeq,
                phase: searchPhase,
                hits: searchHits,
                loadedIds: searchLoadedIds,
                current: searchCurrent,
                resultsVisible: $searchResultsVisible,
                onStep: onStepSearch,
                onClose: onCloseSearch
            )
            ChatThreadContainerView(
                botId: botId,
                name: name,
                pal: pal,
                inDesktopSidebar: inDesktopSidebar,
                showSyncIndicator: showSyncIndicator,
                isSyncingMessages: isSyncingMessages,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyingTo: $replyingTo,
                multiSelectMode: multiSelectMode,
                selectedMessageIds: selectedMessageIds,
                expandedCollabIds: expandedCollabIds,
                expandedBgActivityIds: expandedBgActivityIds,
                flashEntryId: flashEntryId,
                flashVisible: flashVisible,
                awayFromBottom: awayFromBottom,
                newMessageCount: newMessageCount,
                visibleRowLimit: visibleRowLimit,
                prependAnchor: prependAnchor,
                unreadDividerMsgId: unreadDividerMsgId,
                jumpToBottomSeq: jumpToBottomSeq,
                userSendSeq: userSendSeq,
                searchJump: searchJump,
                unreadScrollJump: unreadScrollJump,
                scrollCtl: scrollCtl,
                rowActions: rowActions,
                dockHandlers: dockHandlers,
                scrollHandlers: scrollHandlers
            )
            .overlay {
                ChatSearchResultsOverlayView(
                    active: searchActive,
                    resultsVisible: searchResultsVisible,
                    hits: searchHits,
                    loadedIds: searchLoadedIds,
                    current: searchCurrent,
                    query: searchQuery,
                    phase: searchPhase,
                    senderName: onSearchSenderName,
                    onSelect: onJumpToSearchHit
                )
            }
        }
    }
}

private struct ChatSidebarHeaderView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let botId: String
    let name: String
    let onSelectBot: ((String) -> Void)?
    let onCloseSidebar: (() -> Void)?

    var body: some View {
        HStack(spacing: 8) {
            if compact, onSelectBot != nil, !hub.bots.isEmpty {
                Menu {
                    StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in onSelectBot?(nextId) }
                } label: {
                    HStack(spacing: 6) {
                        ChatSidebarTitleView(botId: botId)
                        Image(systemName: "chevron.down")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                    }
                    .hubTouchTarget()
                }
                .menuIndicator(.hidden)
                .buttonStyle(.plain)
                .accessibilityLabel(hub.t("deskSwitchBot"))
                .accessibilityValue(name)
                .help(hub.t("deskSwitchBot"))
            } else {
                ChatSidebarTitleView(botId: botId)
            }
            Spacer()
            if let onCloseSidebar {
                Button { onCloseSidebar() } label: {
                    Image(systemName: "xmark")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .hubTouchTarget()
                        .accessibilityHidden(true)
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
}

private struct ChatSearchSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let inDesktopSidebar: Bool
    let searchPresented: Bool
    @Binding var query: String
    let focusTrigger: Int
    let phase: ChatSearchPhase
    let hits: [ChatHistoryHit]
    let loadedIds: Set<String>
    let current: Int
    @Binding var resultsVisible: Bool
    let onStep: (ChatSearchLogic.Direction) -> Void
    let onClose: () -> Void

    var body: some View {
        Group {
            if !inDesktopSidebar && searchPresented {
                ChatSearchBarView(
                    query: $query,
                    focusTrigger: focusTrigger,
                    phase: phase,
                    hasHits: !hits.isEmpty,
                    position: ChatSearchLogic.position(hits, loaded: loadedIds, current: current, allowUnloadedJump: hub.serverSupportsMessagePagination),
                    resultsVisible: resultsVisible,
                    onToggleResults: {
                        withAnimation(.easeOut(duration: 0.16)) { resultsVisible.toggle() }
                    },
                    onStep: onStep,
                    onClose: onClose
                )
                .transition(.opacity)
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: searchPresented)
    }
}

private struct ChatSearchResultsOverlayView: View {
    @Environment(HubStore.self) private var hub
    let active: Bool
    let resultsVisible: Bool
    let hits: [ChatHistoryHit]
    let loadedIds: Set<String>
    let current: Int
    let query: String
    let phase: ChatSearchPhase
    let senderName: (ChatHistoryHit) -> String
    let onSelect: (Int) -> Void

    var body: some View {
        Group {
            if active && resultsVisible {
                ChatSearchResultsList(
                    hits: hits,
                    loaded: loadedIds,
                    allowRemoteJump: hub.serverSupportsMessagePagination,
                    current: current,
                    query: query,
                    phase: phase,
                    senderName: senderName,
                    onSelect: onSelect
                )
                .transition(.opacity)
            }
        }
        .animation(.easeOut(duration: 0.14), value: active && resultsVisible)
    }
}

private struct ChatBannerRow<L: View, A: View>: View {
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let inDesktopSidebar: Bool
    let label: L
    @ViewBuilder let actions: () -> A

    var body: some View {
        HubAdaptiveBannerRow {
            label.lineLimit(3)
        } actions: {
            actions()
        }
        .controlSize(platformControlSize)
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background((inDesktopSidebar && !compact) ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(p.card))
    }
}

private struct ChatTakeoverBannerRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let botId: String
    let inDesktopSidebar: Bool
    let takeover: TakeoverRequest
    @Binding var takeoverExpanded: Bool
    @Binding var expandedTakeoverId: String?

    var body: some View {
        let matchedTask = takeover.taskId.flatMap { tid in hub.task(for: tid, botId: takeover.botId ?? botId) }
        let resolvedTarget = StageStateOps.resolveTakeoverTarget(takeover: takeover, task: matchedTask)
        let deviceLabel = StageStateOps.resolveTakeoverDeviceName(takeover: takeover, task: matchedTask, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
        let isCompactTakeover = compact || inDesktopSidebar
        let isExpanded = takeoverExpanded && expandedTakeoverId == takeover.id
        let model = StageStateOps.buildChatTakeoverBannerModel(
            titleBase: hub.t("takeoverTitle"),
            deviceName: deviceLabel,
            botName: takeover.botName,
            takeoverBotId: takeover.botId,
            activeBotId: botId,
            reason: takeover.reason,
            compact: isCompactTakeover,
            expanded: isExpanded
        )

        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .center, spacing: 8) {
                if model.canExpand {
                    Button {
                        withAnimation(.easeOut(duration: 0.18)) {
                            if expandedTakeoverId == takeover.id {
                                takeoverExpanded.toggle()
                            } else {
                                expandedTakeoverId = takeover.id
                                takeoverExpanded = true
                            }
                        }
                    } label: {
                        HStack(alignment: .center, spacing: 6) {
                            Image(systemName: "hand.raised.fill")
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.busyInk)
                                .accessibilityHidden(true)
                            Text(model.headerTitle)
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                                .lineLimit(model.showExpandedDetails ? nil : 1)
                                .truncationMode(.tail)
                                .multilineTextAlignment(.leading)
                                .layoutPriority(1)
                            Image(systemName: "chevron.down")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .rotationEffect(.degrees(model.showExpandedDetails ? 180 : 0))
                                .accessibilityHidden(true)
                        }
                        .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(model.wideTitle) · \(hub.t(model.showExpandedDetails ? "collapse" : "expand"))")
                    .help(model.reason.isEmpty ? model.wideTitle : model.reason)
                } else {
                    HStack(alignment: .center, spacing: 6) {
                        Image(systemName: "hand.raised.fill")
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.busyInk)
                            .accessibilityHidden(true)
                        Text(model.headerTitle)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                if model.showHeaderActions {
                    takeoverActionsRow(includeCancel: model.showHeaderCancel, resolvedTarget: resolvedTarget)
                }
            }
            if model.showExpandedDetails {
                if model.showExpandedDeviceInfo || model.showReason {
                    VStack(alignment: .leading, spacing: 4) {
                        if model.showExpandedDeviceInfo {
                            Text(model.deviceInfo)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .fixedSize(horizontal: false, vertical: true)
                                .multilineTextAlignment(.leading)
                                .textSelection(.enabled)
                        }
                        if model.showReason {
                            Text(model.reason)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                                .fixedSize(horizontal: false, vertical: true)
                                .multilineTextAlignment(.leading)
                                .textSelection(.enabled)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.leading, isCompactTakeover ? 0 : 22)
                }
                if model.showExpandedActions {
                    HStack {
                        Spacer(minLength: 0)
                        takeoverActionsRow(includeCancel: true, resolvedTarget: resolvedTarget)
                    }
                }
            }
        }
        .controlSize(platformControlSize)
        .padding(.horizontal, isCompactTakeover ? 12 : 16)
        .padding(.vertical, 6)
        .background((inDesktopSidebar && !compact) ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(p.card))
        .accessibilityIdentifier("chat.takeoverBanner")
    }

    @ViewBuilder
    private func takeoverActionsRow(includeCancel: Bool, resolvedTarget: String) -> some View {
        HStack(spacing: 6) {
            if includeCancel {
                Button(hub.t("cancel")) {
                    takeoverExpanded = false
                    expandedTakeoverId = nil
                    Task { try? await hub.cancelTakeover(takeover.id) }
                }
                .buttonStyle(.bordered)
                .tint(p.text2)
                .fixedSize(horizontal: true, vertical: false)
            }
            Button(hub.t("resumeShort")) {
                Task { try? await hub.resolveTakeover(takeover.id) }
            }
            .buttonStyle(.bordered)
            .fixedSize(horizontal: true, vertical: false)
            Button(hub.t("subBotHandleAction")) {
                router.openDesktop(resolvedTarget, botId: takeover.botId ?? botId)
            }
            .buttonStyle(.borderedProminent)
            .tint(p.busy)
            .hubProminentForeground(activeForeground: p.onBusy)
            .fixedSize(horizontal: true, vertical: false)
        }
    }
}

private struct ChatTopBannersView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let botId: String
    let inDesktopSidebar: Bool
    let showDelayedConnecting: Bool
    @Binding var takeoverExpanded: Bool
    @Binding var expandedTakeoverId: String?

    var body: some View {
        let showConn = compact && !inDesktopSidebar && (hub.connState == .error || (hub.connState == .connecting && showDelayedConnecting))
        let showStandby = !inDesktopSidebar && hub.usingStandby
        let showTemp = !inDesktopSidebar && hub.activeDesktopTarget.temporary
        let showTravelTz = !inDesktopSidebar && hub.activeTravelTimezoneChange != nil
        let showPrimaryHostOffline = !inDesktopSidebar && !hub.effectiveOfflinePrimaryHosts.isEmpty
        let showSystemAlerts = !inDesktopSidebar && !hub.systemAlerts.isEmpty
        let takeover = StageStateOps.selectChatBannerTakeover(takeovers: hub.takeovers, botId: botId)
        if showConn || showStandby || showTemp || showPrimaryHostOffline || showSystemAlerts || showTravelTz || takeover != nil {
            VStack(spacing: 0) {
                if showConn {
                    let isErr = hub.connState == .error
                    ChatBannerRow(
                        inDesktopSidebar: inDesktopSidebar,
                        label: HStack(spacing: 8) {
                            if !isErr {
                                ProgressView()
                                    .controlSize(platformInlineProgressControlSize)
                            }
                            Text(isErr ? (hub.connError.isEmpty ? hub.t("connFailed") : hub.connError) : (hub.managedMode && !hub.managedStatusText.isEmpty ? hub.managedStatusText : hub.t("connectingHost")))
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
                    ChatBannerRow(
                        inDesktopSidebar: inDesktopSidebar,
                        label: Label(hub.t("standbyActiveBanner"), systemImage: "arrow.triangle.2.circlepath")
                            .font(AppFont.font(.body, weight: .medium))
                            .foregroundStyle(p.text)
                    ) {
                        Button(hub.t("retryPrimary")) {
                            Task { await hub.reconnect() }
                        }
                        .buttonStyle(.bordered)
                    }
                }
                if showTemp {
                    ChatBannerRow(
                        inDesktopSidebar: inDesktopSidebar,
                        label: Label(hub.t("tempDesktopBanner", ["name": hub.activeDesktopTarget.name ?? hub.activeDesktopTarget.target]), systemImage: "desktopcomputer")
                            .font(AppFont.font(.body, weight: .medium))
                            .foregroundStyle(p.text)
                    ) {
                        Button(hub.t("desktopShort")) {
                            router.openDesktop(hub.activeDesktopTarget.target, botId: botId)
                        }
                        .buttonStyle(.bordered)
                        Button(hub.t("switchBackLocal")) {
                            Task { try? await hub.setActiveDesktopTarget(hub.defaultDesktopTargetId) }
                        }
                        .buttonStyle(.bordered)
                    }
                }
                if showPrimaryHostOffline {
                    PrimaryHostOfflineBanner(embeddedInCard: false)
                }
                if showSystemAlerts {
                    SystemAlertsBanner(embeddedInCard: false)
                }
                if showTravelTz {
                    TravelTimezoneBanner(embeddedInCard: false)
                }
                if let to = takeover {
                    ChatTakeoverBannerRow(
                        botId: botId,
                        inDesktopSidebar: inDesktopSidebar,
                        takeover: to,
                        takeoverExpanded: $takeoverExpanded,
                        expandedTakeoverId: $expandedTakeoverId
                    )
                }
                Rectangle().fill(p.s2).frame(height: 0.5)
            }
        }
    }
}

private struct ChatBottomDockView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let name: String
    let isBusy: Bool
    let inDesktopSidebar: Bool
    let pal: BotPalette
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyingTo: MessageReplyTo?
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    let rowActions: ChatRowActions
    let handlers: ChatBottomDockHandlers

    var body: some View {
        if multiSelectMode {
            let selectedCount = orderMessagesForDisplay(hub.projectedMessages(for: botId))
                .filter { selectedMessageIds.contains($0.id) && $0.isForwardable }
                .count
            ChatMultiSelectActionBar(
                selectedCount: selectedCount,
                canForward: hub.bots.count > 1,
                accentColor: pal.accent,
                inDesktopSidebar: inDesktopSidebar,
                onCancel: handlers.onCancelMultiSelect,
                onCopy: handlers.onCopyMultiSelect,
                onForward: handlers.onForwardMultiSelect
            )
        } else {
            ChatComposerDockView(
                botId: botId,
                name: name,
                isBusy: isBusy,
                inDesktopSidebar: inDesktopSidebar,
                isDark: p.dark,
                pal: pal,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyTo: $replyingTo,
                actions: rowActions
            )
            .equatable()
        }
    }
}

private struct ChatEmptyStateView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let name: String

    var body: some View {
        let index = hub.botIndex(for: botId) ?? -1
        let bot = hub.bot(for: botId)
        VStack(spacing: 10) {
            BotAvatar(id: botId, size: 72, index: index, avatar: bot?.avatar, color: bot?.color, interactive: true)
            HStack(spacing: 8) {
                Text(name).font(AppFont.font(.hero, weight: .bold))
                if let tag = bot?.trimmedTag, !tag.isEmpty { BotTagBadge(tag: tag) }
            }
            Text((bot?.description ?? "").isEmpty ? hub.t("emptyChatHint") : bot!.description!)
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }
}

private struct ChatEmptyThreadView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let name: String
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let composerFade: Color?
    let showSyncIndicator: Bool
    let isSyncingMessages: Bool
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyingTo: MessageReplyTo?
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    let rowActions: ChatRowActions
    let dockHandlers: ChatBottomDockHandlers

    var body: some View {
        let isBusy = hub.bot(for: botId)?.isBusy ?? false
        GeometryReader { geo in
            let viewportWidth = geo.size.width
            ScrollView(.vertical) {
                Group {
                    if isSyncingMessages {
                        if showSyncIndicator {
                            HStack(spacing: 6) {
                                ProgressView()
                                    .controlSize(platformInlineProgressControlSize)
                                Text(hub.t("loading"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                            }
                            .opacity(0.78)
                            .frame(maxWidth: .infinity)
                            .transition(.opacity)
                        } else {
                            Color.clear.frame(maxWidth: .infinity)
                        }
                    } else {
                        ChatEmptyStateView(botId: botId, name: name)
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
            ChatBottomDockView(
                botId: botId,
                name: name,
                isBusy: isBusy,
                inDesktopSidebar: inDesktopSidebar,
                pal: pal,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyingTo: $replyingTo,
                multiSelectMode: multiSelectMode,
                selectedMessageIds: selectedMessageIds,
                rowActions: rowActions,
                handlers: dockHandlers
            )
        }
    }
}

private struct ChatThreadContainerView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let botId: String
    let name: String
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let showSyncIndicator: Bool
    let isSyncingMessages: Bool
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyingTo: MessageReplyTo?
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    let expandedCollabIds: Set<String>
    let expandedBgActivityIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let awayFromBottom: Bool
    let newMessageCount: Int
    let visibleRowLimit: Int
    let prependAnchor: HubScrollPrependAnchor?
    let unreadDividerMsgId: String?
    let jumpToBottomSeq: Int
    let userSendSeq: Int
    let searchJump: ChatSearchJump?
    let unreadScrollJump: ChatSearchJump?
    let scrollCtl: HubChatScrollController
    let rowActions: ChatRowActions
    let dockHandlers: ChatBottomDockHandlers
    let scrollHandlers: ChatScrollHandlers

    var body: some View {
        let snapshot = hub.cachedTimelineSnapshot(for: botId)
        let composerFade: Color? = (inDesktopSidebar && !compact) ? nil : p.page
        let bot = hub.bot(for: botId)
        let list = hub.projectedMessages(for: botId)
        let rawQueued = bot?.queuedItems ?? []
        let filteredQueued = filterUnpersistedQueuedItems(rawQueued, durableMessages: list)
        let effectiveQueuedCount = rawQueued.isEmpty ? (bot?.queued ?? 0) : visibleUserQueuedItems(filteredQueued).count
        let hasQueued = effectiveQueuedCount > 0 || bot?.queueHeld == true || !hub.pendingWakeups(targetKind: "bot", targetId: botId).isEmpty
        let attention = hub.cachedAttentionSnapshot()
        let hasApprovals = attention.approvalBotIds.contains(botId) && hub.approvals.contains(where: { $0.botId == botId })
        let hasQuestions = attention.questionBotIds.contains(botId) && hub.questions.contains(where: { $0.botId == botId })
        let hasSecrets = attention.secretBotIds.contains(botId) && hub.secrets.contains(where: { $0.botId == botId })
        let liveStandalone = hub.botTaskSummaryChannel(botId).liveStandaloneTasks
        let hasTrailingLiveTasks = snapshot.stageTaskIds.isEmpty
            ? !liveStandalone.isEmpty
            : liveStandalone.contains(where: { !snapshot.stageTaskIds.contains($0.id) })

        if snapshot.entries.isEmpty && bot?.isBusy != true && bot?.isCompacting != true && !hasQueued && !hasApprovals && !hasQuestions && !hasSecrets && !hasTrailingLiveTasks && sendErr.isEmpty {
            ChatEmptyThreadView(
                botId: botId,
                name: name,
                pal: pal,
                inDesktopSidebar: inDesktopSidebar,
                composerFade: composerFade,
                showSyncIndicator: showSyncIndicator,
                isSyncingMessages: isSyncingMessages,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyingTo: $replyingTo,
                multiSelectMode: multiSelectMode,
                selectedMessageIds: selectedMessageIds,
                rowActions: rowActions,
                dockHandlers: dockHandlers
            )
        } else {
            ChatThreadScrollView(
                botId: botId,
                name: name,
                pal: pal,
                inDesktopSidebar: inDesktopSidebar,
                composerFade: composerFade,
                snapshot: snapshot,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyingTo: $replyingTo,
                multiSelectMode: multiSelectMode,
                selectedMessageIds: selectedMessageIds,
                expandedCollabIds: expandedCollabIds,
                expandedBgActivityIds: expandedBgActivityIds,
                flashEntryId: flashEntryId,
                flashVisible: flashVisible,
                awayFromBottom: awayFromBottom,
                newMessageCount: newMessageCount,
                visibleRowLimit: visibleRowLimit,
                prependAnchor: prependAnchor,
                unreadDividerMsgId: unreadDividerMsgId,
                jumpToBottomSeq: jumpToBottomSeq,
                userSendSeq: userSendSeq,
                searchJump: searchJump,
                unreadScrollJump: unreadScrollJump,
                scrollCtl: scrollCtl,
                rowActions: rowActions,
                dockHandlers: dockHandlers,
                scrollHandlers: scrollHandlers
            )
        }
    }
}

private struct ChatThreadRenderPlan {
    let totalRowCount: Int
    let hasHiddenEarlier: Bool
    let beforeSegments: [BackgroundActivitySegment<ChatTimelineStreamElement>]
    let afterSegments: [BackgroundActivitySegment<ChatTimelineStreamElement>]
    let collabStatusByEntryId: [String: CollabGroupStatus]
    let unreadDividerElementId: String?
    let latestTurnMsgId: String?
    let userMsgStatuses: [String: UserMessageDeliveryStatus]
    let hiddenUserStatusRowIds: Set<String>
    let filteredQueuedItems: [QueuedItem]
    let filteredQueuedCount: Int
    let runCodeAction: RunCodeBlockHandler?
}

private struct ChatThreadScrollView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let botId: String
    let name: String
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let composerFade: Color?
    let snapshot: HubTimelineSnapshot
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyingTo: MessageReplyTo?
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    let expandedCollabIds: Set<String>
    let expandedBgActivityIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let awayFromBottom: Bool
    let newMessageCount: Int
    let visibleRowLimit: Int
    let prependAnchor: HubScrollPrependAnchor?
    let unreadDividerMsgId: String?
    let jumpToBottomSeq: Int
    let userSendSeq: Int
    let searchJump: ChatSearchJump?
    let unreadScrollJump: ChatSearchJump?
    let scrollCtl: HubChatScrollController
    let rowActions: ChatRowActions
    let dockHandlers: ChatBottomDockHandlers
    let scrollHandlers: ChatScrollHandlers

    private var bot: BotStatus? { hub.bot(for: botId) }
    private var hasLiveTurnSection: Bool { bot?.isCompacting == true || hub.botLiveChannel(botId).liveTurnActive || bot?.isBusy == true }

    private func liveTurnInsertIndex(in entries: [CachedTimelineEntry]) -> Int {
        let ch = hub.botLiveChannel(botId)
        let effectiveLive: LiveTurn? = ch.liveTurnActive
            ? LiveTurn(turnId: ch.liveTurnId, sessionId: ch.liveSessionId, turn: ch.liveTurnNum, startedAt: ch.liveStartedAt, afterMessageId: ch.liveAfterMessageId)
            : nil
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
            isBusy: bot?.isBusy ?? false,
            queuedCount: effectiveUserQueuedCount(items: bot?.queuedItems ?? [], rawQueuedCount: bot?.queued ?? 0),
            isCompacting: bot?.isCompacting == true,
            deterministicAnchor: hub.serverSupportsLiveTurnAnchor
        )
    }

    private func makeRenderPlan(
        uiMode: ResolvedUIMode,
        isDetachedHistoryWindow: Bool,
        unreadDividerEntryId: String?
    ) -> ChatThreadRenderPlan {
        let entries = snapshot.entries
        let allRows = snapshot.rows
        let liveIdx = liveTurnInsertIndex(in: entries)
        let startIdx = ChatTimelineWindow.sliceStartIndex(totalCount: allRows.count, visibleLimit: visibleRowLimit)
        let adjustedLiveIdx = max(0, liveIdx - startIdx)
        let visibleCount = allRows.count - startIdx
        let splitOffset = min(adjustedLiveIdx, visibleCount)
        let splitGlobalIdx = startIdx + splitOffset
        let beforeRows = allRows[startIdx..<splitGlobalIdx]
        let afterRows = allRows[splitGlobalIdx..<allRows.count]
        let list = hub.projectedMessages(for: botId)
        let userMsgStatuses = hub.cachedUserMessageStatuses(
            for: botId,
            messages: list,
            botBusy: bot?.isBusy == true,
            botCompacting: bot?.isCompacting == true,
            liveTurn: bot?.isCompacting == true ? nil : hub.liveTurns[botId]
        )
        let rawQueuedItems = bot?.queuedItems ?? []
        let filteredQueuedItems = filterUnpersistedQueuedItems(rawQueuedItems, durableMessages: list)
        let filteredQueuedCount = rawQueuedItems.isEmpty
            ? (bot?.queued ?? 0)
            : visibleUserQueuedItems(filteredQueuedItems).count
        let liveStandalone = hub.botTaskSummaryChannel(botId).liveStandaloneTasks
        let standaloneLiveTasks = (liveStandalone.isEmpty || snapshot.stageTaskIds.isEmpty)
            ? liveStandalone
            : liveStandalone.filter { !snapshot.stageTaskIds.contains($0.id) }
        let attention = hub.cachedAttentionSnapshot()
        let botApprovals: [PendingApproval] = attention.approvalBotIds.contains(botId) ? hub.approvals.filter { $0.botId == botId } : []
        let botQuestions: [PendingQuestion] = attention.questionBotIds.contains(botId) ? hub.questions.filter { $0.botId == botId } : []
        let botSecrets: [PendingSecretRequest] = attention.secretBotIds.contains(botId) ? hub.secrets.filter { $0.botId == botId } : []
        let overlayPlan = groupTimelineOverlays(
            count: entries.count,
            entryDateAt: { idx in
                guard let ms = fastEpochMs(entries[idx].endCreatedAt ?? entries[idx].createdAt) else { return nil }
                return Date(timeIntervalSince1970: Double(ms) / 1000.0)
            },
            startIdx: startIdx,
            tasks: standaloneLiveTasks,
            approvals: botApprovals,
            questions: botQuestions,
            secrets: botSecrets
        )
        let overlayByRowId: [String: [TimelineAnchoredOverlay]]
        if overlayPlan.byRowIndex.isEmpty {
            overlayByRowId = [:]
        } else {
            var mapped: [String: [TimelineAnchoredOverlay]] = [:]
            mapped.reserveCapacity(overlayPlan.byRowIndex.count)
            for (idx, items) in overlayPlan.byRowIndex where idx >= startIdx && idx < entries.count {
                mapped[entries[idx].id] = items
            }
            overlayByRowId = mapped
        }
        let showToolsFlag = uiMode.chatFlag("tools")
        let showSubagentsFlag = uiMode.chatFlag("subagents")
        let liveSectionActive = hasLiveTurnSection
        let showUserStatusFlags = computeVisibleUserStatusFlags(count: allRows.count) { idx in
            let row = allRows[idx]
            let hasOverlayBefore = !(overlayPlan.byRowIndex[idx]?.isEmpty ?? true)
            let hasLiveBefore = liveSectionActive && idx == splitGlobalIdx
            let hasSepBefore = row.stampVisible || hasOverlayBefore || hasLiveBefore
            switch row.entry {
            case .collab:
                return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSepBefore)
            case let .message(m):
                if m.role == "agent_reply", !showToolsFlag {
                    let hasTools = (m.tools ?? []).contains { !fastTrimWhitespace($0).isEmpty }
                    let hasText = !fastTrimWhitespace(m.body).isEmpty
                    if hasTools || !hasText {
                        return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSepBefore, hidden: true)
                    }
                }
                if m.role == "stage", let ref = m.stage, !showSubagentsFlag {
                    let isSubBotRef = (ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty) || (ref.resolvedKind == .ripple && !(ref.rippleId ?? "").isEmpty)
                    if isSubBotRef {
                        return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSepBefore, hidden: true)
                    }
                }
                guard m.role == "user" else {
                    return UserStatusVisibilityItem(isUser: false, hasSeparatorBefore: hasSepBefore)
                }
                if m.sendStatus == .failed {
                    return UserStatusVisibilityItem(isUser: true, alwaysShow: true, hasSeparatorBefore: hasSepBefore)
                }
                let durableStatus: UserMessageDeliveryStatus? = m.sendStatus == nil ? (userMsgStatuses[m.id] ?? .delivered) : nil
                return UserStatusVisibilityItem(
                    isUser: true,
                    statusKey: resolveUserMessageStatusGroupKey(sendStatus: m.sendStatus, appliedMode: m.appliedMode, durableStatus: durableStatus),
                    hasSeparatorBefore: hasSepBefore
                )
            }
        }
        var hiddenUserStatusRowIds: Set<String> = []
        for idx in allRows.indices where !showUserStatusFlags[idx] {
            if case let .message(m) = allRows[idx].entry, m.role == "user" {
                hiddenUserStatusRowIds.insert(allRows[idx].id)
            }
        }
        var collabStatusByEntryId: [String: CollabGroupStatus] = [:]
        let activeBotTasks = hub.tasks[botId] ?? []
        for row in allRows[startIdx..<allRows.count] {
            if case let .collab(entryId, peerId, items, _) = row.entry {
                collabStatusByEntryId[entryId] = resolveCollabGroupStatus(
                    activeBotId: botId,
                    peerId: peerId,
                    items: items,
                    isLastGroupForPeer: snapshot.lastCollabEntryIdByPeer[peerId] == entryId,
                    activeBotTasks: activeBotTasks,
                    peerBotTasks: hub.tasks[peerId] ?? [],
                    peerQueuedItems: hub.bot(for: peerId)?.queuedItems ?? []
                )
            }
        }
        let resolvedCollabStatusByEntryId = collabStatusByEntryId
        let liveTurnSectionVisible = liveSectionActive && !isDetachedHistoryWindow
        let collabResolver: (String, String, [ChatMessage]) -> CollabGroupStatus = { entryId, _, _ in
            resolvedCollabStatusByEntryId[entryId] ?? .completed
        }
        let taskLookup: (String, String) -> BotTask? = { tid, targetBotId in
            hub.task(for: tid, botId: targetBotId)
        }
        let rippleLookup: (String, String) -> Ripple? = { rid, targetBotId in
            hub.ripple(for: rid, botId: targetBotId)
        }
        let beforeSegments: [BackgroundActivitySegment<ChatTimelineStreamElement>]
        let afterSegments: [BackgroundActivitySegment<ChatTimelineStreamElement>]
        let unreadDividerElementId: String?
        if liveTurnSectionVisible {
            let beforeBuilt = BackgroundActivityGrouper.buildStreamSegments(
                rows: beforeRows,
                overlayByRowId: overlayByRowId,
                trailingOverlays: [],
                botId: botId,
                showTools: showToolsFlag,
                showSubagents: showSubagentsFlag,
                unreadDividerEntryId: unreadDividerEntryId,
                collabStatus: collabResolver,
                taskLookup: taskLookup,
                rippleLookup: rippleLookup
            )
            let afterBuilt = BackgroundActivityGrouper.buildStreamSegments(
                rows: afterRows,
                overlayByRowId: overlayByRowId,
                trailingOverlays: overlayPlan.trailing,
                botId: botId,
                showTools: showToolsFlag,
                showSubagents: showSubagentsFlag,
                unreadDividerEntryId: unreadDividerEntryId,
                collabStatus: collabResolver,
                taskLookup: taskLookup,
                rippleLookup: rippleLookup
            )
            beforeSegments = beforeBuilt.segments
            afterSegments = afterBuilt.segments
            unreadDividerElementId = beforeBuilt.unreadDividerElementId ?? afterBuilt.unreadDividerElementId
        } else {
            let combinedBuilt = BackgroundActivityGrouper.buildStreamSegments(
                rows: allRows[startIdx..<allRows.count],
                overlayByRowId: overlayByRowId,
                trailingOverlays: isDetachedHistoryWindow ? [] : overlayPlan.trailing,
                botId: botId,
                showTools: showToolsFlag,
                showSubagents: showSubagentsFlag,
                unreadDividerEntryId: unreadDividerEntryId,
                collabStatus: collabResolver,
                taskLookup: taskLookup,
                rippleLookup: rippleLookup
            )
            beforeSegments = combinedBuilt.segments
            afterSegments = []
            unreadDividerElementId = combinedBuilt.unreadDividerElementId
        }
        let runCodeAction: RunCodeBlockHandler? = hub.supports("stage.terminal") ? RunCodeBlockHandler(id: "chat:\(botId)", targets: hub.terminalTargets) { code, target in
            Task {
                do {
                    let term = try await hub.runScriptInTerminal(botId: botId, command: code, target: target)
                    let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                    router.openStage(botId: botId, tab: tab, replaceNew: false)
                } catch { hub.showToast(errText(error, hub.t("terminalCreateFailed"))) }
            }
        } : nil
        return ChatThreadRenderPlan(
            totalRowCount: entries.count,
            hasHiddenEarlier: startIdx > 0,
            beforeSegments: beforeSegments,
            afterSegments: afterSegments,
            collabStatusByEntryId: collabStatusByEntryId,
            unreadDividerElementId: unreadDividerElementId,
            latestTurnMsgId: snapshot.latestTurnMsgId,
            userMsgStatuses: userMsgStatuses,
            hiddenUserStatusRowIds: hiddenUserStatusRowIds,
            filteredQueuedItems: filteredQueuedItems,
            filteredQueuedCount: filteredQueuedCount,
            runCodeAction: runCodeAction
        )
    }

    var body: some View {
        let uiMode = hub.resolvedUIMode
        let messageWindow = hub.messageWindow(for: botId)
        let isDetachedHistoryWindow = messageWindow.isDetachedHistoryWindow
        let unreadDividerEntryId: String? = unreadDividerMsgId.map { snapshot.entryIdByMessageId[$0] ?? $0 }
        let plan = makeRenderPlan(
            uiMode: uiMode,
            isDetachedHistoryWindow: isDetachedHistoryWindow,
            unreadDividerEntryId: unreadDividerEntryId
        )

        ScrollViewReader { proxy in
            ScrollView(.vertical) {
                // Use eager VStack instead of LazyVStack: ChatTimelineWindow already caps initial rows (20),
                // and LazyVStack + .defaultScrollAnchor(.bottom) + .scrollPosition leaves the viewport blank
                // with unrealized rows on iOS cold-start cache hydration -> live message refresh.
                ChatThreadContentListView(
                    botId: botId,
                    name: name,
                    pal: pal,
                    inDesktopSidebar: inDesktopSidebar,
                    hasLiveTurnSection: hasLiveTurnSection,
                    messageWindow: messageWindow,
                    plan: plan,
                    uiMode: uiMode,
                    expandedCollabIds: expandedCollabIds,
                    expandedBgActivityIds: expandedBgActivityIds,
                    flashEntryId: flashEntryId,
                    flashVisible: flashVisible,
                    multiSelectMode: multiSelectMode,
                    selectedMessageIds: selectedMessageIds,
                    sendErr: $sendErr,
                    scrollCtl: scrollCtl,
                    rowActions: rowActions,
                    proxy: proxy,
                    onExpandEarlierLegacy: scrollHandlers.onExpandEarlierLegacy,
                    onLoadOlderLegacy: scrollHandlers.onLoadOlderLegacy,
                    onLoadNewerFromServer: scrollHandlers.onLoadNewerFromServer
                )
            }
            .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
            .hubChatScrollAnchor()
            .hubChatTopScrollEdge(fadeColor: composerFade)
            .scrollDismissesKeyboard(.interactively)
            .hubDismissKeyboardOnTap()
            .hubChatScrollEngine(
                trigger: jumpToBottomSeq,
                controller: scrollCtl,
                prependAnchor: prependAnchor,
                reduceMotion: reduceMotion,
                bottomId: "bottom",
                fallbackProxy: proxy,
                observer: scrollHandlers.makeObserverCallbacks(plan.hasHiddenEarlier, plan.totalRowCount)
            )
            .overlay(alignment: .bottom) {
                ChatJumpToLatestOverlayView(
                    showJumpLatest: awayFromBottom || isDetachedHistoryWindow,
                    newMessageCount: newMessageCount,
                    inDesktopSidebar: inDesktopSidebar,
                    onJumpToLatest: scrollHandlers.onJumpToLatest
                )
            }
            .hubFloatingComposerBar(fadeColor: composerFade) {
                ChatBottomDockView(
                    botId: botId,
                    name: name,
                    isBusy: bot?.isBusy ?? false,
                    inDesktopSidebar: inDesktopSidebar,
                    pal: pal,
                    commands: commands,
                    pendingDrop: pendingDrop,
                    sendErr: $sendErr,
                    replyingTo: $replyingTo,
                    multiSelectMode: multiSelectMode,
                    selectedMessageIds: selectedMessageIds,
                    rowActions: rowActions,
                    handlers: dockHandlers
                )
            }
            .modifier(ChatScrollJumpObserversModifier(
                botId: botId,
                proxy: proxy,
                searchJump: searchJump,
                unreadScrollJump: unreadScrollJump,
                userSendSeq: userSendSeq,
                handlers: scrollHandlers
            ))
            .modifier(ChatScrollSyncObserversModifier(
                botId: botId,
                proxy: proxy,
                onListTailChange: scrollHandlers.onListTailChange,
                onMessageSyncSeqChange: scrollHandlers.onMessageSyncSeqChange,
                onTailBodyChange: scrollHandlers.onTailBodyChange
            ))
            .modifier(ChatScrollLiveObserversModifier(
                botId: botId,
                onAutoFollowScroll: scrollHandlers.onAutoFollowScroll
            ))
        }
    }
}

private struct ChatThreadContentListView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.hubCompact) private var compact
    let botId: String
    let name: String
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let hasLiveTurnSection: Bool
    let messageWindow: ChatMessageWindowState
    let plan: ChatThreadRenderPlan
    let uiMode: ResolvedUIMode
    let expandedCollabIds: Set<String>
    let expandedBgActivityIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    @Binding var sendErr: String
    let scrollCtl: HubChatScrollController
    let rowActions: ChatRowActions
    let proxy: ScrollViewProxy
    let onExpandEarlierLegacy: (_ totalCount: Int, _ anchorId: String, _ proxy: ScrollViewProxy) -> Void
    let onLoadOlderLegacy: (_ anchorId: String, _ proxy: ScrollViewProxy) -> Void
    let onLoadNewerFromServer: () -> Void

    var body: some View {
        let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)
        let bot = hub.bot(for: botId)
        let botIndex = hub.botIndex(for: botId) ?? -1
        let lang = L.lang
        let showCtxStats = uiMode.chatFlag("contextCache")
        let isDetachedHistoryWindow = messageWindow.isDetachedHistoryWindow
        let showTopLoader = plan.hasHiddenEarlier || messageWindow.isLoadingBefore
        let firstRowId = plan.beforeSegments.first?.id ?? plan.afterSegments.first?.id

        let liveTurnSectionVisible = hasLiveTurnSection && !isDetachedHistoryWindow
        let liveTurnTopSpacing: CGFloat = plan.beforeSegments.last.map {
            ChatTimelineSpacingLogic.spacingTier(
                from: BackgroundActivityGrouper.trailingBlockClass(of: $0),
                to: .botBubble
            ).points
        } ?? 0
        let afterRowsInitialPrevBlock: ChatTimelineBlockClass? = liveTurnSectionVisible
            ? .botBubble
            : plan.beforeSegments.last.map { BackgroundActivityGrouper.trailingBlockClass(of: $0) }
        let trailingPrevBlock: ChatTimelineBlockClass? = plan.afterSegments.last.map { BackgroundActivityGrouper.trailingBlockClass(of: $0) }
            ?? (liveTurnSectionVisible ? .botBubble : plan.beforeSegments.last.map { BackgroundActivityGrouper.trailingBlockClass(of: $0) })

        VStack(alignment: .leading, spacing: 0) {
            Color.clear.frame(height: inDesktopSidebar ? 8 : 1).id("top")
            if showTopLoader {
                ChatThreadTopLoaderView(
                    hasHiddenEarlier: plan.hasHiddenEarlier,
                    totalRowCount: plan.totalRowCount,
                    firstRowId: firstRowId,
                    messageWindow: messageWindow,
                    scrollCtl: scrollCtl,
                    proxy: proxy,
                    onExpandEarlierLegacy: onExpandEarlierLegacy,
                    onLoadOlderLegacy: onLoadOlderLegacy
                )
            }
            ChatTimelineRowsSectionView(
                segments: plan.beforeSegments,
                initialPreviousBlock: nil,
                botId: botId,
                botName: name,
                botIndex: botIndex,
                botColor: bot?.color,
                pal: pal,
                inDesktopSidebar: inDesktopSidebar,
                hasLiveTurnSection: hasLiveTurnSection,
                latestTurnMsgId: plan.latestTurnMsgId,
                collabStatusByEntryId: plan.collabStatusByEntryId,
                userMsgStatuses: plan.userMsgStatuses,
                hiddenUserStatusRowIds: plan.hiddenUserStatusRowIds,
                unreadDividerElementId: plan.unreadDividerElementId,
                expandedCollabIds: expandedCollabIds,
                expandedBgActivityIds: expandedBgActivityIds,
                flashEntryId: flashEntryId,
                flashVisible: flashVisible,
                lang: lang,
                uiMode: uiMode,
                showCtxStats: showCtxStats,
                multiSelectMode: multiSelectMode,
                selectedMessageIds: selectedMessageIds,
                rowActions: rowActions
            )
            if liveTurnSectionVisible {
                ChatLiveTurnSectionView(
                    botId: botId,
                    botIndex: botIndex,
                    avatar: bot?.avatar,
                    avatarColor: bot?.color,
                    isCompacting: bot?.isCompacting == true,
                    inDesktopSidebar: inDesktopSidebar
                )
                .padding(.top, liveTurnTopSpacing)
                .id("live-turn-section")
            }
            if !plan.afterSegments.isEmpty {
                ChatTimelineRowsSectionView(
                    segments: plan.afterSegments,
                    initialPreviousBlock: afterRowsInitialPrevBlock,
                    botId: botId,
                    botName: name,
                    botIndex: botIndex,
                    botColor: bot?.color,
                    pal: pal,
                    inDesktopSidebar: inDesktopSidebar,
                    hasLiveTurnSection: hasLiveTurnSection,
                    latestTurnMsgId: plan.latestTurnMsgId,
                    collabStatusByEntryId: plan.collabStatusByEntryId,
                    userMsgStatuses: plan.userMsgStatuses,
                    hiddenUserStatusRowIds: plan.hiddenUserStatusRowIds,
                    unreadDividerElementId: plan.unreadDividerElementId,
                    expandedCollabIds: expandedCollabIds,
                    expandedBgActivityIds: expandedBgActivityIds,
                    flashEntryId: flashEntryId,
                    flashVisible: flashVisible,
                    lang: lang,
                    uiMode: uiMode,
                    showCtxStats: showCtxStats,
                    multiSelectMode: multiSelectMode,
                    selectedMessageIds: selectedMessageIds,
                    rowActions: rowActions
                )
            }
            ChatThreadTrailingSectionView(
                botId: botId,
                bot: bot,
                pal: pal,
                inDesktopSidebar: inDesktopSidebar,
                previousBlock: trailingPrevBlock,
                messageWindow: messageWindow,
                filteredQueuedItems: plan.filteredQueuedItems,
                filteredQueuedCount: plan.filteredQueuedCount,
                sendErr: $sendErr
            )
            if !sendErr.isEmpty { StatusText(text: sendErr).padding(.top, ChatSpacingTier.normal.points) }
            Color.clear
                .frame(height: 1)
                .id("bottom")
                .onAppear {
                    if #unavailable(iOS 18.0, macOS 15.0) {
                        if isDetachedHistoryWindow {
                            onLoadNewerFromServer()
                        } else {
                            scrollCtl.isPinnedToBottom = true
                            hub.setChatAtBottom(botId, atBottom: true)
                        }
                    }
                }
                .onDisappear {
                    if #unavailable(iOS 18.0, macOS 15.0) {
                        scrollCtl.isPinnedToBottom = false
                        hub.setChatAtBottom(botId, atBottom: false)
                    }
                }
        }
        .environment(\.runCodeBlock, plan.runCodeAction)
        .hubSplitThreadMotion()
        .padding(.horizontal, hPad)
        .padding(.top, 12)
        .padding(.bottom, 24)
        .frame(maxWidth: ChatThreadMetrics.maxContentWidth + hPad * 2)
        .frame(maxWidth: .infinity)
    }
}

private struct ChatThreadTopLoaderView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let hasHiddenEarlier: Bool
    let totalRowCount: Int
    let firstRowId: String?
    let messageWindow: ChatMessageWindowState
    let scrollCtl: HubChatScrollController
    let proxy: ScrollViewProxy
    let onExpandEarlierLegacy: (_ totalCount: Int, _ anchorId: String, _ proxy: ScrollViewProxy) -> Void
    let onLoadOlderLegacy: (_ anchorId: String, _ proxy: ScrollViewProxy) -> Void

    var body: some View {
        HStack(spacing: 6) {
            Spacer(minLength: 0)
            ProgressView()
                .controlSize(platformInlineProgressControlSize)
            if messageWindow.isLoadingBefore {
                Text(hub.t("chatLoadingOlder"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 6)
        .onAppear {
            if #unavailable(iOS 18.0, macOS 15.0), !scrollCtl.isPinnedToBottom, let firstId = firstRowId {
                if hasHiddenEarlier {
                    onExpandEarlierLegacy(totalRowCount, firstId, proxy)
                } else if ChatPaginationLogic.shouldTriggerServerLoadOlder(supportsPagination: hub.serverSupportsMessagePagination, hasHiddenEarlierLocally: false, window: messageWindow) {
                    onLoadOlderLegacy(firstId, proxy)
                }
            }
        }
    }
}

private struct ChatAnchoredOverlayView: View {
    let overlay: TimelineAnchoredOverlay
    let botId: String
    let botIndex: Int
    let botColor: String?
    let inDesktopSidebar: Bool
    let pal: BotPalette

    var body: some View {
        switch overlay {
        case let .task(tk):
            HStack {
                SubBotTimelineCard(botId: botId, task: tk, inSidebar: inDesktopSidebar, parentColorHexOverride: botColorHex(botId, botIndex, custom: botColor))
                Spacer(minLength: 0)
            }
        case let .approval(apr):
            HStack {
                ApprovalCardView(approval: apr, pal: pal, inSidebar: inDesktopSidebar)
                Spacer(minLength: 0)
            }
        case let .question(q):
            HStack {
                QuestionCardView(question: q, pal: pal, inSidebar: inDesktopSidebar)
                Spacer(minLength: 0)
            }
        case let .secret(sec):
            HStack {
                SecretRequestCardView(request: sec, showTaskOrigin: true, inSidebar: inDesktopSidebar)
                Spacer(minLength: 0)
            }
        }
    }
}

private struct ChatUnreadDividerRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(p.s2).frame(height: 0.5)
            Text(hub.t("chatUnreadDivider"))
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
        .padding(.vertical, 6)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("chat.unread.divider")
    }
}

private struct ChatLiveTurnSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let botIndex: Int
    let avatar: String?
    let avatarColor: String?
    let isCompacting: Bool
    let inDesktopSidebar: Bool

    var body: some View {
        if isCompacting {
            HStack(spacing: 8) {
                BotAvatar(id: botId, size: 24, index: botIndex, avatar: avatar, color: avatarColor, busy: true)
                Text(hub.t("ctxCompactingStatus"))
                    .font(AppFont.font(.body))
                    .foregroundStyle(p.busy)
            }
            .padding(.vertical, 6)
        } else {
            LiveTurnCardView(botId: botId, avatarIndex: botIndex, avatar: avatar, avatarColor: avatarColor, inSidebar: inDesktopSidebar)
                .padding(.vertical, 4)
        }
    }
}

private struct ChatTimelineRowsSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let segments: [BackgroundActivitySegment<ChatTimelineStreamElement>]
    let initialPreviousBlock: ChatTimelineBlockClass?
    let botId: String
    let botName: String
    let botIndex: Int
    let botColor: String?
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let hasLiveTurnSection: Bool
    let latestTurnMsgId: String?
    let collabStatusByEntryId: [String: CollabGroupStatus]
    let userMsgStatuses: [String: UserMessageDeliveryStatus]
    let hiddenUserStatusRowIds: Set<String>
    let unreadDividerElementId: String?
    let expandedCollabIds: Set<String>
    let expandedBgActivityIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let lang: String
    let uiMode: ResolvedUIMode
    let showCtxStats: Bool
    let multiSelectMode: Bool
    let selectedMessageIds: Set<String>
    let rowActions: ChatRowActions

    var body: some View {
        let parentHex = botColorHex(botId, botIndex, custom: botColor)
        ForEach(Array(segments.enumerated()), id: \.element.id) { pos, segment in
            let prevSeg: BackgroundActivitySegment<ChatTimelineStreamElement>? = pos > 0 ? segments[pos - 1] : nil
            let prevBlock: ChatTimelineBlockClass? = prevSeg.map { BackgroundActivityGrouper.trailingBlockClass(of: $0) } ?? initialPreviousBlock
            let prevTurnKey: String? = prevSeg.flatMap { BackgroundActivityGrouper.trailingTurnKey(of: $0) }
            let curBlock = BackgroundActivityGrouper.leadingBlockClass(of: segment)
            let curTurnKey = BackgroundActivityGrouper.leadingTurnKey(of: segment)
            let showUnread = unreadDividerElementId != nil && BackgroundActivityGrouper.firstElementId(of: segment) == unreadDividerElementId
            let suppressLeadingGap = (pos == 0 && initialPreviousBlock == nil)
            let spacingBefore: ChatSpacingTier = prevBlock.map {
                ChatTimelineSpacingLogic.spacingTier(
                    from: $0,
                    to: curBlock,
                    prevTurnKey: prevTurnKey,
                    curTurnKey: curTurnKey
                )
            } ?? .tight
            if showUnread {
                ChatUnreadDividerRow()
                    .padding(.top, prevBlock == nil ? 0 : ChatSpacingTier.normal.points)
                    .id("unread-divider")
            }
            segmentView(
                segment,
                spacingBefore: spacingBefore,
                suppressLeadingGap: suppressLeadingGap,
                hasPrevious: prevBlock != nil,
                parentColorHex: parentHex
            )
        }
    }

    @ViewBuilder
    private func segmentView(
        _ segment: BackgroundActivitySegment<ChatTimelineStreamElement>,
        spacingBefore: ChatSpacingTier,
        suppressLeadingGap: Bool,
        hasPrevious: Bool,
        parentColorHex: String
    ) -> some View {
        switch segment {
        case let .single(.row(row)):
            timelineRowView(
                row,
                spacingOverride: hasPrevious ? spacingBefore : nil,
                suppressLeadingGap: suppressLeadingGap,
                parentColorHex: parentColorHex
            )
            .id(row.id)
        case let .single(.overlay(overlay)):
            ChatAnchoredOverlayView(
                overlay: overlay,
                botId: botId,
                botIndex: botIndex,
                botColor: botColor,
                inDesktopSidebar: inDesktopSidebar,
                pal: pal
            )
            .padding(.top, hasPrevious ? spacingBefore.points : 0)
            .id(overlay.id)
        case let .bundle(bundle):
            BackgroundActivityBundleRow(
                bundle: bundle,
                spacingBefore: spacingBefore,
                suppressLeadingGap: suppressLeadingGap,
                botId: botId,
                parentColorHex: parentColorHex,
                inSidebar: inDesktopSidebar,
                expanded: expandedBgActivityIds.contains(bundle.id),
                collabStatusByEntryId: collabStatusByEntryId,
                expandedCollabIds: expandedCollabIds,
                flashEntryId: flashEntryId,
                flashVisible: flashVisible,
                actions: rowActions
            )
            .id(bundle.id)
        }
    }

    private func timelineRowView(
        _ row: CachedTimelineRow,
        spacingOverride: ChatSpacingTier?,
        suppressLeadingGap: Bool,
        parentColorHex: String
    ) -> EquatableView<EquatableTimelineRow> {
        let isFlashing = flashEntryId == row.entry.id
        let isMsgNextSteps: Bool
        let deliveryStatus: UserMessageDeliveryStatus?
        let isExpanded: Bool
        let collabStatus: CollabGroupStatus?
        switch row.entry {
        case let .message(m):
            isMsgNextSteps = m.nextSteps != nil
            deliveryStatus = (m.role == "user" && m.sendStatus == nil) ? (userMsgStatuses[m.id] ?? .delivered) : nil
            isExpanded = hub.expandedBubbleIds.contains(row.entry.id)
            collabStatus = nil
        case let .collab(entryId, _, _, _):
            isMsgNextSteps = false
            deliveryStatus = nil
            isExpanded = expandedCollabIds.contains(entryId)
            collabStatus = collabStatusByEntryId[entryId] ?? .completed
        }
        return EquatableTimelineRow(
            row: row,
            spacingOverride: spacingOverride,
            suppressLeadingGap: suppressLeadingGap,
            isDark: p.dark,
            soft: pal.bubbleBg,
            bubbleText: pal.bubbleText,
            accentColor: pal.ink,
            checkAccentColor: pal.accent,
            checkOnAccentColor: pal.text,
            botId: botId,
            botName: botName,
            botColor: botColor,
            parentColorHex: parentColorHex,
            inSidebar: inDesktopSidebar,
            hasLaterTurn: isMsgNextSteps && row.entry.id != latestTurnMsgId,
            isBotBusy: isMsgNextSteps && hasLiveTurnSection,
            deliveryStatus: deliveryStatus,
            showDeliveryStatus: !hiddenUserStatusRowIds.contains(row.id),
            isExpanded: isExpanded,
            collabStatus: collabStatus,
            isFlashing: isFlashing,
            flashVisible: isFlashing && flashVisible,
            lang: lang,
            uiMode: uiMode,
            showCtxStats: showCtxStats,
            canForward: hub.bots.count > 1,
            multiSelectMode: multiSelectMode,
            isSelected: row.entry.isMultiSelected(in: selectedMessageIds, multiSelectMode: multiSelectMode),
            actions: rowActions
        )
        .equatable()
    }
}

private struct ChatThreadTrailingSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    let bot: BotStatus?
    let pal: BotPalette
    let inDesktopSidebar: Bool
    let previousBlock: ChatTimelineBlockClass?
    let messageWindow: ChatMessageWindowState
    let filteredQueuedItems: [QueuedItem]
    let filteredQueuedCount: Int
    @Binding var sendErr: String

    var body: some View {
        if !messageWindow.isDetachedHistoryWindow {
            if let upd = hub.updateStatus, upd.isApplying, upd.approvalBotId == botId {
                HStack {
                    UpgradeInlineStatusCardView(status: upd, inSidebar: inDesktopSidebar)
                    Spacer(minLength: 0)
                }
                .padding(.top, previousBlock != nil ? ChatSpacingTier.normal.points : 0)
            }
            QueuedTrayView(
                items: filteredQueuedItems,
                queuedCount: filteredQueuedCount,
                queueHeld: bot?.queueHeld == true,
                running: bot?.isBusy == true || bot?.isCompacting == true,
                supportsSteer: bot?.supportsSteer == true,
                accent: pal.accent,
                accentText: pal.text,
                soft: pal.soft,
                ink: pal.ink,
                inSidebar: inDesktopSidebar,
                wakeups: hub.pendingWakeups(targetKind: "bot", targetId: botId),
                outboxEntries: hub.botOutbox[botId] ?? [],
                onResume: { try await hub.resumeBotQueue(botId) },
                onSteerItem: { itemId in try await hub.steerBotQueueItem(botId, itemId: itemId) },
                onEditItem: { itemId, text in try await hub.updateBotQueueItem(botId, itemId: itemId, text: text) },
                onDeleteItem: { itemId in try await hub.deleteBotQueueItem(botId, itemId: itemId) },
                onFireWakeup: { id in _ = try await hub.fireWakeupNow(id: id, targetKind: "bot", targetId: botId) },
                onCancelWakeup: { id in try await hub.cancelWakeup(id: id, targetKind: "bot", targetId: botId) },
                errText: $sendErr
            )
            .padding(.top, previousBlock != nil ? ChatSpacingTier.normal.points : 0)
        } else if messageWindow.isLoadingAfter {
            HStack(spacing: 6) {
                Spacer(minLength: 0)
                ProgressView()
                    .controlSize(platformInlineProgressControlSize)
                Text(hub.t("chatLoadingNewer"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                Spacer(minLength: 0)
            }
            .padding(.vertical, 6)
        }
    }
}

private struct ChatJumpToLatestOverlayView: View {
    @Environment(\.hubCompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let showJumpLatest: Bool
    let newMessageCount: Int
    let inDesktopSidebar: Bool
    let onJumpToLatest: () -> Void

    var body: some View {
        HStack(spacing: 0) {
            Spacer(minLength: 0)
            if showJumpLatest {
                ChatJumpToLatestButton(newCount: newMessageCount) {
                    onJumpToLatest()
                }
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.85)).combined(with: .move(edge: .bottom)))
            }
        }
        .frame(maxWidth: ChatThreadMetrics.maxContentWidth)
        .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar))
        .padding(.bottom, 10)
        .frame(maxWidth: .infinity)
        .allowsHitTesting(showJumpLatest)
    }
}

private struct ChatScrollJumpObserverHost: View {
    @Environment(Router.self) private var router
    let botId: String
    let proxy: ScrollViewProxy
    let searchJump: ChatSearchJump?
    let unreadScrollJump: ChatSearchJump?
    let userSendSeq: Int
    let handlers: ChatScrollHandlers

    var body: some View {
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onAppear { handlers.onAppear(proxy) }
            .onDisappear { handlers.onDisappear() }
            .onChange(of: searchJump) { _, jump in
                guard let jump else { return }
                handlers.onScrollToSearchTarget(jump.entryId, proxy)
            }
            .onChange(of: unreadScrollJump) { _, jump in
                guard let jump else { return }
                handlers.onScrollToUnreadDivider(jump.entryId, proxy)
            }
            .onChange(of: router.pendingChatScroll) { _, _ in
                handlers.onPendingChatScroll()
            }
            .onChange(of: userSendSeq) { _, _ in
                handlers.onUserSendScroll()
            }
            .onChange(of: botId) { oldBotId, nextBotId in
                handlers.onBotSwitch(oldBotId, nextBotId)
            }
    }
}

private struct ChatScrollJumpObserversModifier: ViewModifier {
    let botId: String
    let proxy: ScrollViewProxy
    let searchJump: ChatSearchJump?
    let unreadScrollJump: ChatSearchJump?
    let userSendSeq: Int
    let handlers: ChatScrollHandlers

    func body(content: Content) -> some View {
        content.background {
            ChatScrollJumpObserverHost(
                botId: botId,
                proxy: proxy,
                searchJump: searchJump,
                unreadScrollJump: unreadScrollJump,
                userSendSeq: userSendSeq,
                handlers: handlers
            )
        }
    }
}

private struct ChatScrollSyncObserverHost: View {
    @Environment(HubStore.self) private var hub
    let botId: String
    let proxy: ScrollViewProxy
    let onListTailChange: (ChatListTailKey) -> Void
    let onMessageSyncSeqChange: (Int, ScrollViewProxy) -> Void
    let onTailBodyChange: () -> Void

    var body: some View {
        let list = hub.projectedMessages(for: botId)
        let listTailKey = ChatListTailKey(count: list.count, lastId: list.last?.id ?? "")
        let messageSyncSeq = hub.messageSyncSeq[botId] ?? 0
        let tailBodyKey = list.last.map { ChatTailBodyKey(id: $0.id, utf8Count: $0.body.utf8.count) }
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onChange(of: listTailKey) { oldKey, _ in
                onListTailChange(oldKey)
            }
            .onChange(of: messageSyncSeq) { _, nextSeq in
                onMessageSyncSeqChange(nextSeq, proxy)
            }
            .onChange(of: tailBodyKey) { _, _ in
                onTailBodyChange()
            }
    }
}

private struct ChatScrollSyncObserversModifier: ViewModifier {
    let botId: String
    let proxy: ScrollViewProxy
    let onListTailChange: (ChatListTailKey) -> Void
    let onMessageSyncSeqChange: (Int, ScrollViewProxy) -> Void
    let onTailBodyChange: () -> Void

    func body(content: Content) -> some View {
        content.background {
            ChatScrollSyncObserverHost(
                botId: botId,
                proxy: proxy,
                onListTailChange: onListTailChange,
                onMessageSyncSeqChange: onMessageSyncSeqChange,
                onTailBodyChange: onTailBodyChange
            )
        }
    }
}

private struct ChatScrollLiveObserverHost: View {
    @Environment(HubStore.self) private var hub
    let botId: String
    let onAutoFollowScroll: (Bool) -> Void

    private var pendingPromptCount: Int {
        let attention = hub.cachedAttentionSnapshot()
        let approvals = attention.approvalBotIds.contains(botId) ? hub.approvals.filter { $0.botId == botId }.count : 0
        let questions = attention.questionBotIds.contains(botId) ? hub.questions.filter { $0.botId == botId }.count : 0
        let secrets = attention.secretBotIds.contains(botId) ? hub.secrets.filter { $0.botId == botId }.count : 0
        return approvals + questions + secrets
    }

    var body: some View {
        let bot = hub.bot(for: botId)
        let queuedItems = visibleUserQueuedItems(bot?.queuedItems ?? [])
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onChange(of: pendingPromptCount) { _, _ in
                onAutoFollowScroll(true)
            }
            .onChange(of: bot?.isBusy) { _, _ in
                onAutoFollowScroll(false)
            }
            .onChange(of: bot?.isCompacting) { _, _ in
                onAutoFollowScroll(true)
            }
            .onChange(of: queuedItems) { _, _ in
                onAutoFollowScroll(true)
            }
            .background {
                ChatLiveTurnObserver(botId: botId) {
                    onAutoFollowScroll(false)
                }
            }
    }
}

private struct ChatScrollLiveObserversModifier: ViewModifier {
    let botId: String
    let onAutoFollowScroll: (Bool) -> Void

    func body(content: Content) -> some View {
        content.background {
            ChatScrollLiveObserverHost(
                botId: botId,
                onAutoFollowScroll: onAutoFollowScroll
            )
        }
    }
}

private struct ForwardSheetRequest: Identifiable {
    let id = UUID()
    let messages: [ChatMessage]
    let merged: Bool
}

@MainActor
internal final class ChatRowActions {
    var onPreviewMedia: ((MessageMedia) -> Void)?
    var onReply: ((ChatMessage, String?) -> Void)?
    var onForward: ((ChatMessage) -> Void)?
    var onStartMultiSelect: ((ChatMessage) -> Void)?
    var onOpenMergedForward: ((ChatMessage) -> Void)?
    var onToggleSelect: ((ChatMessage) -> Void)?
    var onSelectText: ((ChatMessage) -> Void)?
    var onJumpToMessage: ((String) -> Void)?
    var onToggleExpand: ((String) -> Void)?
    var onToggleCollabExpand: ((String) -> Void)?
    var onToggleBgActivityExpand: ((String) -> Void)?
    var onRetryFailed: ((ChatMessage) -> Void)?
    var onDeleteFailed: ((ChatMessage) -> Void)?
    var onSteerQueued: ((ChatMessage) -> Void)?
    var onDeleteQueued: ((ChatMessage) -> Void)?
    var onWillSend: (() -> Void)?
}

internal struct ChatComposerDockView: View, Equatable {
    @Environment(Router.self) private var router
    let botId: String
    let name: String
    let isBusy: Bool
    let inDesktopSidebar: Bool
    let isDark: Bool
    let pal: BotPalette
    let commands: [SlashCommandItem]
    let pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    @Binding var replyTo: MessageReplyTo?
    let actions: ChatRowActions

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.botId == rhs.botId
            && lhs.name == rhs.name
            && lhs.isBusy == rhs.isBusy
            && lhs.inDesktopSidebar == rhs.inDesktopSidebar
            && lhs.isDark == rhs.isDark
            && lhs.pal == rhs.pal
            && lhs.commands == rhs.commands
            && lhs.pendingDrop?.seq == rhs.pendingDrop?.seq
            && lhs.sendErr == rhs.sendErr
            && lhs.replyTo == rhs.replyTo
            && lhs.actions === rhs.actions
    }

    var body: some View {
        VStack(spacing: 0) {
            if !inDesktopSidebar {
                BotChatTaskStrip(
                    botId: botId,
                    pal: pal,
                    onSelectTask: { task in router.openTask(botId: botId, task: task) },
                    onSelectRipple: { ripple in router.openRipple(botId: botId, ripple: ripple) },
                    onOpenTakeoverDesktop: { task, target in router.openDesktop(target, botId: task.botId.isEmpty ? botId : task.botId) }
                )
            }
            ChatComposerView(
                botId: botId,
                name: name,
                isBusy: isBusy,
                inDesktopSidebar: inDesktopSidebar,
                pal: pal,
                commands: commands,
                pendingDrop: pendingDrop,
                sendErr: $sendErr,
                replyTo: $replyTo,
                onWillSend: { actions.onWillSend?() }
            )
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("chat.composer.bar")
    }
}

internal struct EquatableTimelineRow: View, Equatable {
    @Environment(\.palette) private var p
    let row: CachedTimelineRow
    var spacingOverride: ChatSpacingTier? = nil
    var suppressLeadingGap: Bool = false
    let isDark: Bool
    let soft: Color
    let bubbleText: Color
    let accentColor: Color
    var checkAccentColor: Color? = nil
    var checkOnAccentColor: Color? = nil
    let botId: String
    let botName: String
    let botColor: String?
    let parentColorHex: String
    let inSidebar: Bool
    let hasLaterTurn: Bool
    let isBotBusy: Bool
    let deliveryStatus: UserMessageDeliveryStatus?
    var showDeliveryStatus: Bool = true
    let isExpanded: Bool
    var collabStatus: CollabGroupStatus? = nil
    let isFlashing: Bool
    let flashVisible: Bool
    let lang: String
    let uiMode: ResolvedUIMode
    let showCtxStats: Bool
    var canForward: Bool = false
    var multiSelectMode: Bool = false
    var isSelected: Bool = false
    let actions: ChatRowActions

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.row == rhs.row
            && lhs.spacingOverride == rhs.spacingOverride
            && lhs.suppressLeadingGap == rhs.suppressLeadingGap
            && lhs.isDark == rhs.isDark
            && lhs.soft == rhs.soft
            && lhs.bubbleText == rhs.bubbleText
            && lhs.accentColor == rhs.accentColor
            && lhs.checkAccentColor == rhs.checkAccentColor
            && lhs.checkOnAccentColor == rhs.checkOnAccentColor
            && lhs.botId == rhs.botId
            && lhs.botName == rhs.botName
            && lhs.botColor == rhs.botColor
            && lhs.parentColorHex == rhs.parentColorHex
            && lhs.inSidebar == rhs.inSidebar
            && lhs.hasLaterTurn == rhs.hasLaterTurn
            && lhs.isBotBusy == rhs.isBotBusy
            && lhs.deliveryStatus == rhs.deliveryStatus
            && lhs.showDeliveryStatus == rhs.showDeliveryStatus
            && lhs.isExpanded == rhs.isExpanded
            && lhs.collabStatus == rhs.collabStatus
            && lhs.isFlashing == rhs.isFlashing
            && lhs.flashVisible == rhs.flashVisible
            && lhs.lang == rhs.lang
            && lhs.uiMode == rhs.uiMode
            && lhs.showCtxStats == rhs.showCtxStats
            && lhs.canForward == rhs.canForward
            && lhs.multiSelectMode == rhs.multiSelectMode
            && lhs.isSelected == rhs.isSelected
            && lhs.actions === rhs.actions
    }

    var body: some View {
        let effectiveSpacing = spacingOverride ?? row.spacingBefore
        let rowTopPad: CGFloat = (row.stampVisible || row.isFirstRow || suppressLeadingGap) ? 0 : effectiveSpacing.points
        VStack(alignment: .leading, spacing: 0) {
            if row.stampVisible {
                Text(row.stampText)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity)
                    .padding(.top, (row.isFirstRow || suppressLeadingGap) ? 0 : ChatSpacingTier.turn.points)
                    .padding(.bottom, ChatSpacingTier.tight.points)
            }
            Group {
                switch row.entry {
                case let .collab(_, peerId, items, _):
                    CollabFoldRow(
                        botId: botId,
                        peerId: peerId,
                        items: items,
                        status: collabStatus ?? .completed,
                        inSidebar: inSidebar,
                        expanded: isExpanded,
                        onToggleExpand: { actions.onToggleCollabExpand?(row.entry.id) },
                        onPreviewMedia: { actions.onPreviewMedia?($0) }
                    )
                case let .message(m):
                    MessageBubble(
                        msg: m,
                        soft: soft,
                        bubbleText: bubbleText,
                        botId: botId,
                        botName: botName,
                        accentColor: accentColor,
                        checkAccentColor: checkAccentColor,
                        checkOnAccentColor: checkOnAccentColor,
                        parentColorHex: parentColorHex,
                        inSidebar: inSidebar,
                        hasLaterTurn: hasLaterTurn,
                        isBotBusy: isBotBusy,
                        deliveryStatus: deliveryStatus,
                        showDeliveryStatus: showDeliveryStatus,
                        isExpanded: isExpanded,
                        onPreviewMedia: { actions.onPreviewMedia?($0) },
                        onReply: { target, quote in actions.onReply?(target, quote) },
                        onForward: canForward ? { target in actions.onForward?(target) } : nil,
                        onStartMultiSelect: { target in actions.onStartMultiSelect?(target) },
                        onOpenMergedForward: { target in actions.onOpenMergedForward?(target) },
                        multiSelectMode: multiSelectMode,
                        isSelected: isSelected,
                        onToggleSelect: { target in actions.onToggleSelect?(target) },
                        onSelectText: { target in actions.onSelectText?(target) },
                        onJumpToMessage: { targetId in actions.onJumpToMessage?(targetId) },
                        onToggleExpand: { actions.onToggleExpand?(row.entry.id) },
                        onRetryFailed: { target in actions.onRetryFailed?(target) },
                        onDeleteFailed: { target in actions.onDeleteFailed?(target) },
                        onSteerQueued: { target in actions.onSteerQueued?(target) },
                        onDeleteQueued: { target in actions.onDeleteQueued?(target) }
                    )
                }
            }
            .padding(.top, rowTopPad)
            .background {
                if isFlashing {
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
}

private struct ChatLiveTurnObserver: View {
    @Environment(HubStore.self) private var hub
    var botId: String
    var onRevisionChange: () -> Void
    var body: some View {
        let ch = hub.botLiveChannel(botId)
        Color.clear
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
            .onChange(of: ch.revision) { _, _ in onRevisionChange() }
    }
}

@MainActor
private func resolveChatHeaderAvatarState(hub: HubStore, botId: String, bot: BotStatus?, suppressLiveMood: Bool = false) -> (busy: Bool, mood: PebbleMood?, subBusy: Int, subWait: Bool, hasLiveTurnSection: Bool) {
    let subSummary = hub.botTaskSummaryChannel(botId).headerSummary
    let subBusy = subSummary.runningCount + subSummary.blockedCount
    let subWait = subSummary.blockedCount > 0
    let busy = (bot?.isBusy ?? false) || (bot?.isCompacting ?? false)
    let liveCh = hub.botLiveChannel(botId)
    let hasLiveTurnSection = bot?.isCompacting == true || liveCh.liveTurnActive || bot?.isBusy == true
    if suppressLiveMood && hasLiveTurnSection {
        return (false, subWait ? .wait : nil, subBusy, subWait, true)
    }
    let activeTool = liveCh.activeTool.isEmpty ? (bot?.liveTurn?.lastTool ?? "") : liveCh.activeTool
    let mood: PebbleMood? = subWait ? .wait : ((bot?.isCompacting ?? false) ? .think : ((bot?.isBusy ?? false) ? pebbleMoodFor(tool: activeTool, interimKind: liveCh.liveInterimKind, waiting: false) : nil))
    return (busy, mood, subBusy, subWait, hasLiveTurnSection)
}

private struct ChatHeaderTitleView: View {
    @Environment(HubStore.self) private var hub
    let botId: String
    var compact: Bool = false
    var maxWidth: CGFloat? = nil
    var body: some View {
        let bot = hub.bot(for: botId)
        let index = hub.botIndex(for: botId) ?? -1
        let name = bot?.displayName ?? botId
        let av = resolveChatHeaderAvatarState(hub: hub, botId: botId, bot: bot, suppressLiveMood: true)
        HStack(spacing: 6) {
            BotAvatar(id: botId, size: 28, index: index, avatar: bot?.avatar, color: bot?.color, busy: av.busy, mood: av.mood, subBotBusyCount: av.subBusy, subBotWaiting: av.subWait)
                .fixedSize()
            Text(name)
                .font(AppFont.font(.cardTitle, weight: .bold))
                .lineLimit(1)
                .truncationMode(.tail)
            if let tag = bot?.trimmedTag, !tag.isEmpty {
                BotTagBadge(tag: tag, maxWidth: compact ? 64 : 112)
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .hubNavPrincipalPill()
        .hubNavLeadingTitleCap(maxWidth: maxWidth)
        .accessibilityElement(children: .ignore)
    }
}

private struct ChatSidebarTitleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let botId: String
    var body: some View {
        let bot = hub.bot(for: botId)
        let index = hub.botIndex(for: botId) ?? -1
        let name = bot?.displayName ?? botId
        let av = resolveChatHeaderAvatarState(hub: hub, botId: botId, bot: bot)
        HStack(spacing: 6) {
            BotAvatar(id: botId, size: 24, index: index, avatar: bot?.avatar, color: bot?.color, busy: av.busy, mood: av.mood, subBotBusyCount: av.subBusy, subBotWaiting: av.subWait)
            Text(name).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
            if let tag = bot?.trimmedTag, !tag.isEmpty { BotTagBadge(tag: tag) }
        }
    }
}

private struct ChatStageToolbarLabel: View, Equatable {
    @Environment(\.palette) private var p
    let stageLabel: String
    let hasUnread: Bool
    let runningCount: Int
    let blockedCount: Int
    let blockedText: String

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.stageLabel == rhs.stageLabel
            && lhs.hasUnread == rhs.hasUnread
            && lhs.runningCount == rhs.runningCount
            && lhs.blockedCount == rhs.blockedCount
            && lhs.blockedText == rhs.blockedText
    }

    var body: some View {
        if blockedCount > 0 {
            HStack(spacing: 4) {
                Image(systemName: "macwindow").accessibilityHidden(true)
                Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                Text(blockedText).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).monospacedDigit().lineLimit(1)
            }
            .fixedSize(horizontal: true, vertical: false)
        } else if runningCount > 0 {
            HStack(spacing: 4) {
                Image(systemName: "macwindow").accessibilityHidden(true)
                Circle().fill(p.sageInk).frame(width: 6, height: 6).accessibilityHidden(true)
                Text("\(runningCount)").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text).monospacedDigit().lineLimit(1)
            }
            .fixedSize(horizontal: true, vertical: false)
        } else {
            ZStack(alignment: .topTrailing) {
                Label(stageLabel, systemImage: "macwindow").labelStyle(.iconOnly)
                if hasUnread { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 2, y: -2).accessibilityHidden(true) }
            }
        }
    }
}

private struct ChatWorkspaceToolbarModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let botId: String
    let name: String
    let compact: Bool
    let openSearch: () -> Void
    let toggleSearch: () -> Void
    let openBotDesktop: () -> Void
    let toggleDetailPanel: () -> Void
    @State private var barWidth: CGFloat = 0
    private var bot: BotStatus? { hub.bot(for: botId) }
    func body(content: Content) -> some View {
        let showToolbar = compact || (!router.inSettings && router.botInfoBotId == nil)
        let subSummary = showToolbar
            ? hub.botTaskSummaryChannel(botId).headerSummary
            : SubBotHeaderSummary(runningCount: 0, blockedCount: 0, firstBlocked: nil, firstRunning: nil)
        let showingTaskPill = !compact || hub.takeovers.isEmpty
        let titleMaxWidth = ChatHeaderTitleLayoutPolicy.maxWidth(
            containerWidth: barWidth,
            compact: compact,
            hasRunningTasks: showingTaskPill && subSummary.runningCount > 0,
            hasBlockedTasks: showingTaskPill && subSummary.blockedCount > 0
        )
        content
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                guard nextWidth.isFinite, nextWidth > 0 else { return }
                if abs(nextWidth - barWidth) >= 2 {
                    barWidth = nextWidth
                }
            }
            .toolbar {
            if showToolbar {
                ToolbarItem(placement: .hubChatTitle) {
                    Button {
                        router.openBotInfo(botId)
                    } label: { ChatHeaderTitleView(botId: botId, compact: compact, maxWidth: titleMaxWidth) }
                    .buttonStyle(.plain)
                    .contentShape(Capsule()).help(hub.t("botFullInfo")).accessibilityLabel(name).accessibilityHint(hub.t("botFullInfo"))
                }.hubSharedBackgroundHidden()
                ToolbarItemGroup(placement: .hubTrailing) {
                    let hasUnread = router.hasUnreadLatestStage(botId); let latestTitle = (bot?.latestStage?.title ?? bot?.latestStage?.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let baseStageLabel = latestTitle.isEmpty ? hub.t("stageOpenWorkspace") : hub.t("stageLatestTab", ["title": latestTitle])
                    let blockedText = subSummary.blockedCount > 0 ? hub.t("subBotBlockedCount", ["n": "\(subSummary.blockedCount)"]) : ""
                    let stageLabel = subSummary.blockedCount > 0
                        ? "\(baseStageLabel) · \(blockedText)"
                        : (subSummary.runningCount > 0 ? "\(baseStageLabel) · \(hub.t("subBotRunningCount", ["n": "\(subSummary.runningCount)"]))" : baseStageLabel)
                    if compact {
                        if !hub.takeovers.isEmpty {
                            Button { openBotDesktop() } label: {
                                ZStack(alignment: .topTrailing) {
                                    Label(hub.t("remoteDesktop"), systemImage: "display").labelStyle(.iconOnly)
                                    Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 2, y: -2).accessibilityHidden(true)
                                }
                            }.help(hub.t("remoteDesktop")).accessibilityLabel(hub.t("remoteDesktop")).accessibilityValue(hub.t("takeoverWaitingBadge"))
                        } else {
                            Button { router.openLatestStage(botId: botId, latestStage: bot?.latestStage) } label: {
                                ChatStageToolbarLabel(stageLabel: stageLabel, hasUnread: hasUnread, runningCount: subSummary.runningCount, blockedCount: subSummary.blockedCount, blockedText: blockedText).equatable()
                            }.help(stageLabel).accessibilityLabel(stageLabel).accessibilityValue(hasUnread ? hub.t("markUnread") : "")
                        }
                        Menu {
                            Button { openSearch() } label: { Label(hub.t("chatSearch"), systemImage: "magnifyingglass") }
                            if !hub.takeovers.isEmpty {
                                Button { router.openLatestStage(botId: botId, latestStage: bot?.latestStage) } label: { Label(stageLabel, systemImage: "macwindow") }
                            } else {
                                Button { openBotDesktop() } label: { Label(hub.t("remoteDesktop"), systemImage: "display") }
                            }
                            Button { toggleDetailPanel() } label: { Label(hub.t("rightPanelTitle"), systemImage: "list.bullet") }
                            Button {
                                router.openBotInfo(botId)
                            } label: { Label(hub.t("botFullInfo"), systemImage: "info.circle") }
                        } label: { Label(hub.t("moreActions"), systemImage: "ellipsis") }
                    } else {
                        Button { toggleSearch() } label: { Label(hub.t("chatSearch"), systemImage: "magnifyingglass") }.help(hub.t("chatSearch")).accessibilityLabel(hub.t("chatSearch")).accessibilityIdentifier("chat.toolbar.search")
                        Button { router.openLatestStage(botId: botId, latestStage: bot?.latestStage) } label: {
                            ChatStageToolbarLabel(stageLabel: stageLabel, hasUnread: hasUnread, runningCount: subSummary.runningCount, blockedCount: subSummary.blockedCount, blockedText: blockedText).equatable()
                        }.help(stageLabel).accessibilityLabel(stageLabel).accessibilityValue(hasUnread ? hub.t("markUnread") : "")
                        Button { openBotDesktop() } label: {
                            ZStack(alignment: .topTrailing) {
                                Label(hub.t("remoteDesktop"), systemImage: "display").labelStyle(.iconOnly)
                                if !hub.takeovers.isEmpty { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 2, y: -2).accessibilityHidden(true) }
                            }
                        }.help(hub.t("remoteDesktopTitle")).accessibilityLabel(hub.t("remoteDesktop")).accessibilityValue(hub.takeovers.isEmpty ? "" : hub.t("takeoverWaitingBadge"))
                        Button { toggleDetailPanel() } label: { Label(hub.t("rightPanelTitle"), systemImage: "list.bullet") }.help(hub.t("rightPanelTitle")).accessibilityIdentifier("chat.toolbar.detail")
                    }
                }
            }
        }
    }
}
