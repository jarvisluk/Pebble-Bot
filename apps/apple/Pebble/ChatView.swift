import SwiftUI
struct ChatView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; var botId: String; var inDesktopSidebar = false; var showSidebarHeader = false; var onSelectBot: ((String) -> Void)? = nil; var onCloseSidebar: (() -> Void)? = nil; @State private var sendErr = ""
    @State private var previewMedia: MessageMedia?
    @State private var selectTextMessage: ChatMessage? = nil; @State private var forwardTargetRequest: ForwardSheetRequest? = nil; @State private var mergedDetailMessage: ChatMessage? = nil; @State private var commands: [SlashCommandItem] = []; @State private var activeChatOwner = ActiveChatOwnerToken()
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var chatDropTargeted = false; @State private var userSendSeq = 0; @State private var scrollCtl = HubChatScrollController(); @Environment(\.accessibilityReduceMotion) private var reduceMotion; @State private var searchFocusSeq = 0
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
    @State private var searchJump: SearchJump?
    @State private var searchFeedbackSeq = 0
    @State private var flashEntryId: String?
    @State private var flashVisible = false; @State private var flashSeq = 0; @State private var awayFromBottom = false
    @State private var newSinceBaseline: Set<String>?
    @State private var jumpLatestFeedbackSeq = 0; @State private var jumpToBottomSeq = 0; @State private var visibleRowLimit = ChatTimelineWindow.initialLimit; @State private var prependAnchor: HubScrollPrependAnchor? = nil; @State private var isExpandingHistory = false; @State private var expandResetTask: Task<Void, Never>? = nil; @State private var serverPageTask: Task<Void, Never>? = nil; @State private var jumpAroundTask: Task<Void, Never>? = nil; @State private var unreadAutoMarkTask: Task<Void, Never>? = nil; @State private var unreadDividerMsgId: String? = nil; @State private var unreadDividerResolved = false; @State private var unreadScrollJump: SearchJump? = nil; @State private var takeoverExpanded = false; @State private var expandedTakeoverId: String? = nil; @State private var expandedCollabIds: Set<String> = []; @State private var showSyncIndicator = false; @State private var showDelayedConnecting = false; @State private var rowActions = ChatRowActions()
    private struct SearchJump: Equatable { let seq: Int; let entryId: String }
    private struct SearchKey: Equatable { let botId: String; let query: String }
    private struct TailBodyKey: Equatable { let id: String; let utf8Count: Int }
    private struct ListTailKey: Equatable { let count: Int; let lastId: String }
    private struct SyncIndicatorTaskKey: Equatable { let botId: String; let isSyncing: Bool; let isConnected: Bool; let isEmpty: Bool }
    private struct ConnectingDelayTaskKey: Equatable { let isConnecting: Bool; let isEmpty: Bool }
    private struct ChatLoadTaskKey: Equatable { let botId: String; let isConnected: Bool; let online: Bool }
    private static func messageIdSet(in list: [ChatMessage]) -> Set<String> {
        var ids = Set<String>()
        ids.reserveCapacity(list.count)
        for m in list where !m.id.isEmpty { ids.insert(m.id) }
        return ids
    }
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
    private var timelineSnapshot: HubTimelineSnapshot { hub.cachedTimelineSnapshot(for: botId) }; private var timelineEntries: [CachedTimelineEntry] { timelineSnapshot.entries }; private var index: Int { hub.botIndex(for: botId) ?? -1 }; private var bot: BotStatus? { hub.bot(for: botId) }; private var name: String { bot?.displayName ?? botId }; private var list: [ChatMessage] { hub.projectedMessages(for: botId) }; private var messageWindow: ChatMessageWindowState { hub.messageWindow(for: botId) }; private var isDetachedHistoryWindow: Bool { messageWindow.isDetachedHistoryWindow }; private var hasPendingJump: Bool { router.pendingChatJump?.botId == botId }; private var isSyncingMessages: Bool { hub.loadingMessageBots.contains(botId) || (!hub.isConnected && hub.connState == .connecting) }; private var messageSyncSeq: Int { hub.messageSyncSeq[botId] ?? 0 }; private var listTailKey: ListTailKey { ListTailKey(count: list.count, lastId: list.last?.id ?? "") }; private var hasTopPendingScroll: Bool { router.pendingChatScroll?.botId == botId && router.pendingChatScroll?.position == "top" }; private var botApprovals: [PendingApproval] { guard hub.cachedAttentionSnapshot().approvalBotIds.contains(botId) else { return [] }; return hub.approvals.filter { $0.botId == botId } }
    private var botQuestions: [PendingQuestion] { guard hub.cachedAttentionSnapshot().questionBotIds.contains(botId) else { return [] }; return hub.questions.filter { $0.botId == botId } }; private var botSecrets: [PendingSecretRequest] { guard hub.cachedAttentionSnapshot().secretBotIds.contains(botId) else { return [] }; return hub.secrets.filter { $0.botId == botId } }; private var pendingPromptCount: Int { botApprovals.count + botQuestions.count + botSecrets.count }
    @ViewBuilder private func anchoredOverlayView(_ overlay: TimelineAnchoredOverlay, pal: BotPalette) -> some View {
        switch overlay {
        case let .task(tk):
            HStack {
                SubBotTimelineCard(botId: botId, task: tk, inSidebar: inDesktopSidebar, parentColorHexOverride: botColorHex(botId, index, custom: bot?.color))
                Spacer(minLength: 0)
            }
        case let .approval(apr):
            ApprovalCardView(approval: apr, pal: pal)
        case let .question(q):
            QuestionCardView(question: q, pal: pal)
        case let .secret(sec):
            HStack {
                SecretRequestCardView(request: sec, showTaskOrigin: true, inSidebar: inDesktopSidebar)
                Spacer(minLength: 0)
            }
        }
    }
    var body: some View {
        let pal = p.bot(botId, index, custom: bot?.color); let compactSheetSidebar = inDesktopSidebar && onCloseSidebar != nil
        let base = VStack(spacing: 0) {
            if inDesktopSidebar && showSidebarHeader && !compactSheetSidebar {
                HStack(spacing: 8) {
                    if compact, onSelectBot != nil, !hub.bots.isEmpty {
                        Menu {
                            StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in onSelectBot?(nextId) }
                        } label: {
                            HStack(spacing: 6) {
                                ChatSidebarTitleView(botId: botId)
                                Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(.secondary).accessibilityHidden(true)
                            }.hubTouchTarget()
                        }.menuIndicator(.hidden)
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("deskSwitchBot")).accessibilityValue(name).help(hub.t("deskSwitchBot"))
                    } else { ChatSidebarTitleView(botId: botId) }
                    Spacer()
                    if let onCloseSidebar {
                        Button { onCloseSidebar() } label: { Image(systemName: "xmark").font(AppFont.font(.caption, weight: .semibold)).hubTouchTarget().accessibilityHidden(true) }.buttonStyle(.borderless).accessibilityLabel(hub.t("close")).help(hub.t("close"))
                    }
                }.padding(.horizontal, 16).padding(.vertical, 8).overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 0.5) }
            }
            topBanners(pal)
            Group {
                if !inDesktopSidebar && searchPresented {
                    ChatSearchBarView(
                        query: searchQueryBinding,
                        focusTrigger: searchFocusSeq,
                        phase: searchPhase,
                        hasHits: !searchHits.isEmpty,
                        position: ChatSearchLogic.position(searchHits, loaded: searchLoadedIds, current: searchCurrent, allowUnloadedJump: hub.serverSupportsMessagePagination),
                        resultsVisible: searchResultsVisible,
                        onToggleResults: {
                            withAnimation(.easeOut(duration: 0.16)) { searchResultsVisible.toggle() }
                        },
                        onStep: stepSearch,
                        onClose: closeSearch
                    ).transition(.opacity)
                }
            }.animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: searchPresented)
            thread(pal)
                .overlay {
                    Group {
                        if searchActive && searchResultsVisible { ChatSearchResultsList(hits: searchHits, loaded: searchLoadedIds, allowRemoteJump: hub.serverSupportsMessagePagination, current: searchCurrent, query: searchQuery, phase: searchPhase, senderName: searchSenderName, onSelect: jumpToSearchHit).transition(.opacity) }
                    }.animation(.easeOut(duration: 0.14), value: searchActive && searchResultsVisible)
                }
        }.task(id: SearchKey(botId: botId, query: inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery))) { await runSearch() }.onReceive(NotificationCenter.default.publisher(for: .hubFocusChatSearch)) { _ in
                guard !inDesktopSidebar, !router.inSettings, router.botInfoBotId == nil, router.desktop == nil else { return }
                openSearch()
            }.sensoryFeedback(.selection, trigger: searchFeedbackSeq).sensoryFeedback(.impact(weight: .light), trigger: jumpLatestFeedbackSeq).onChange(of: botId) { oldBotId, nextBotId in
                hub.setChatAtBottom(oldBotId, atBottom: false)
                resetDetachedWindowIfNeeded(for: oldBotId)
                hub.clearActiveChat(ifMatching: oldBotId, owner: ObjectIdentifier(activeChatOwner))
                hub.setActiveChat(nextBotId, owner: ObjectIdentifier(activeChatOwner), inSidebar: inDesktopSidebar)
                if !sendErr.isEmpty { sendErr = "" }; if previewMedia != nil { previewMedia = nil }; if selectTextMessage != nil { selectTextMessage = nil }; if forwardTargetRequest != nil { forwardTargetRequest = nil }; if mergedDetailMessage != nil { mergedDetailMessage = nil }; let nextCmds = hub.cachedCommands(for: nextBotId); if commands != nextCmds { commands = nextCmds }; if pendingDrop != nil { pendingDrop = nil }; if chatDropTargeted { chatDropTargeted = false }; if takeoverExpanded { takeoverExpanded = false }; if expandedTakeoverId != nil { expandedTakeoverId = nil }; if !expandedCollabIds.isEmpty { expandedCollabIds.removeAll() }; if searchJump != nil { searchJump = nil }; if flashVisible { flashVisible = false }
                cancelJumpToLatest()
                if awayFromBottom { awayFromBottom = false }; if newSinceBaseline != nil { newSinceBaseline = nil }; scrollCtl.didInitialScroll = false; scrollCtl.hasUserScrolledAway = false; scrollCtl.suppressAwayUntil = .distantPast; if showSyncIndicator { showSyncIndicator = false }
                unreadDividerMsgId = nil; unreadDividerResolved = false; unreadScrollJump = nil
                resetHistoryWindow()
            }
            .task(id: SyncIndicatorTaskKey(botId: botId, isSyncing: isSyncingMessages, isConnected: hub.isConnected, isEmpty: list.isEmpty)) {
                guard ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: isSyncingMessages, hasMessages: !list.isEmpty) else {
                    showSyncIndicator = false
                    return
                }
                try? await Task.sleep(for: .milliseconds(ChatSyncIndicatorPolicy.emptyLoadDelayMs))
                guard !Task.isCancelled,
                      ChatSyncIndicatorPolicy.shouldShowMessageLoader(isSyncingMessages: isSyncingMessages, hasMessages: !list.isEmpty) else { return }
                showSyncIndicator = true
            }
            .task(id: ConnectingDelayTaskKey(isConnecting: hub.connState == .connecting, isEmpty: hub.bots.isEmpty)) {
                guard hub.connState == .connecting else { showDelayedConnecting = false; return }
                let delayMs = ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: !hub.bots.isEmpty)
                try? await Task.sleep(for: .milliseconds(delayMs))
                guard !Task.isCancelled, hub.connState == .connecting else { return }
                showDelayedConnecting = true
            }
            .task(id: ChatLoadTaskKey(botId: botId, isConnected: hub.isConnected, online: hub.online)) {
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
            }.hubDropAttachments(isTargeted: $chatDropTargeted) { urls in let seq = (pendingDrop?.seq ?? 0) + 1; pendingDrop = (seq, urls) }
            .overlay {
                if chatDropTargeted { Text(hub.t("dropFilesHint")).font(AppFont.font(.body, weight: .medium)).foregroundStyle(pal.ink).padding(.horizontal, 14).padding(.vertical, 8).background(p.card, in: Capsule()).overlay(Capsule().stroke(pal.ink, lineWidth: 1.5)).allowsHitTesting(false) }
            }
            .hubSplitColumnSurface(inGlassColumn: inDesktopSidebar && !compactSheetSidebar, fallback: p.page).hubMarkdownFileLinks(botId: botId)
            .environment(\.markdownImagePreviewHandler) { rawURL, alt in
                openMarkdownImagePreview(urlString: rawURL, alt: alt)
            }
            .sheet(item: $previewMedia) { media in
                TextAttachmentPreviewSheet(mode: .sent(media))
                    .environment(\.palette, p)
                    .environment(\.colorScheme, p.dark ? .dark : .light)
                    .environment(\.hubCompact, compact)
                    .hubSheetFrame(width: 680, height: 560)
            }
            .sheet(item: $selectTextMessage) { msg in
                MessageSelectTextSheet(message: msg, botName: name, onQuote: { selected in replyingTo = makeMessageReplyTarget(msg: msg, botName: name, hub: hub, quote: selected) }, onDismiss: { selectTextMessage = nil })
                .hubSheetFrame(width: 480, height: 380)
            }
            .sheet(item: $forwardTargetRequest) { req in
                MessageForwardSheet(
                    sourceBotId: botId,
                    sourceBotName: name,
                    messages: req.messages,
                    merged: req.merged,
                    onDismiss: { forwardTargetRequest = nil },
                    onSelectTarget: { targetBot in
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
                            forwardTargetRequest = nil
                            return
                        }
                        forwardTargetRequest = nil
                        multiSelectMode = false
                        selectedMessageIds.removeAll()
                        selectAnchorId = nil
                        let targetDraftKey = HubStore.botDraftKey(targetBot.id)
                        hub.setChatDraftPendingForward(pending, for: targetDraftKey)
                        if let onSelectBot {
                            onSelectBot(targetBot.id)
                        } else {
                            router.openBot(targetBot.id)
                        }
                    }
                )
                .hubSheetFrame(width: 440, height: 460)
            }
            .sheet(item: $mergedDetailMessage) { msg in
                MergedForwardDetailSheet(
                    message: msg,
                    botId: botId,
                    onPreviewMedia: { media in
                        if media.isImage {
                            openImageGallery(for: media)
                        } else if media.isPreviewableTextAttachment {
                            previewMedia = media
                        }
                    },
                    onDismiss: { mergedDetailMessage = nil }
                )
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
                .environment(\.hubCompact, compact)
                .hubSheetFrame(width: 560, height: 560)
            }
            .onKeyPress(.escape) {
                guard multiSelectMode, forwardTargetRequest == nil, mergedDetailMessage == nil else { return .ignored }
                multiSelectMode = false
                selectedMessageIds.removeAll()
                selectAnchorId = nil
                return .handled
            }
            .onChange(of: router.pendingChatJump) { _, _ in
                _ = applyPendingChatJumpIfNeeded()
            }
            .onDisappear {
                hub.setChatAtBottom(botId, atBottom: false)
                resetDetachedWindowIfNeeded(for: botId)
                hub.clearActiveChat(ifMatching: botId, owner: ObjectIdentifier(activeChatOwner))
            }.onChange(of: !hub.bots.isEmpty && hub.botIndex(for: botId) == nil) { _, missing in
                if !inDesktopSidebar, missing { router.closeBot() }
            }
        if compactSheetSidebar {
            HubSheetScaffold(title: name, onClose: onCloseSidebar) { base }
            .toolbar {
                if onSelectBot != nil, !hub.bots.isEmpty {
                    ToolbarItem(placement: .principal) {
                        Menu {
                            StageBotSwitcherMenuContent(selectedBotId: botId) { nextId in onSelectBot?(nextId) }
                        } label: {
                            HStack(spacing: 6) {
                                ChatSidebarTitleView(botId: botId)
                                Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(.secondary).accessibilityHidden(true)
                            }.dynamicTypeSize(...DynamicTypeSize.xLarge).hubNavPrincipalPill()
                        }.menuIndicator(.hidden)
                        .buttonStyle(.plain)
                        .accessibilityLabel(hub.t("deskSwitchBot")).accessibilityValue(name).help(hub.t("deskSwitchBot"))
                    }.hubSharedBackgroundHidden()
                }
            }
        } else if inDesktopSidebar { base } else {
            base
                .navigationTitle("").inlineNavTitle()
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
    @ViewBuilder private func topBanners(_ pal: BotPalette) -> some View {
        let showConn = compact && !inDesktopSidebar && (hub.connState == .error || (hub.connState == .connecting && showDelayedConnecting)); let showStandby = !inDesktopSidebar && hub.usingStandby; let showTemp = !inDesktopSidebar && hub.activeDesktopTarget.temporary; let showTravelTz = !inDesktopSidebar && hub.activeTravelTimezoneChange != nil; let takeover = hub.takeovers.first
        if showConn || showStandby || showTemp || showTravelTz || takeover != nil {
            VStack(spacing: 0) {
                if showConn {
                    let isErr = hub.connState == .error
                    bannerRow(
                        label: HStack(spacing: 8) {
                            if !isErr {
                                ProgressView()
                                    .controlSize(platformInlineProgressControlSize)
                            }
                            Text(isErr ? (hub.connError.isEmpty ? hub.t("connFailed") : hub.connError) : (hub.managedMode && !hub.managedStatusText.isEmpty ? hub.managedStatusText : hub.t("connectingHost"))).font(AppFont.font(.secondary, weight: isErr ? .medium : .regular)).foregroundStyle(isErr ? p.pinkInk : p.text2).lineLimit(2)
                        }
                    ) {
                        if isErr {
                            Button(hub.t("retry")) {
                                Task { await hub.reconnect() }
                            }.buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                }
                if showStandby {
                    bannerRow(label: Label(hub.t("standbyActiveBanner"), systemImage: "arrow.triangle.2.circlepath") .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)) {
                        Button(hub.t("retryPrimary")) {
                            Task { await hub.reconnect() }
                        }.buttonStyle(.bordered)
                    }
                }
                if showTemp {
                    bannerRow(label: Label(hub.t("tempDesktopBanner", ["name": hub.activeDesktopTarget.name ?? hub.activeDesktopTarget.target]), systemImage: "desktopcomputer") .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text)) {
                        Button(hub.t("desktopShort")) { router.openDesktop(hub.activeDesktopTarget.target, botId: botId) }.buttonStyle(.bordered)
                        Button(hub.t("switchBackLocal")) {
                            Task { try? await hub.setActiveDesktopTarget(hub.defaultDesktopTargetId) }
                        }.buttonStyle(.bordered)
                    }
                }
                if showTravelTz { TravelTimezoneBanner(embeddedInCard: false) }
                if let to = takeover { takeoverBannerRow(to, pal: pal) }
                Rectangle().fill(p.s2).frame(height: 0.5)
            }
        }
    }
    @ViewBuilder private func takeoverBannerRow(_ to: TakeoverRequest, pal: BotPalette) -> some View {
        let matchedTask = to.taskId.flatMap { tid in hub.task(for: tid, botId: to.botId ?? botId) }
        let resolvedTarget = StageStateOps.resolveTakeoverTarget(takeover: to, task: matchedTask)
        let deviceLabel = StageStateOps.resolveTakeoverDeviceName(takeover: to, task: matchedTask, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
        let botLabel = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let showBotSuffix = !botLabel.isEmpty && to.botId != botId
        let titleParts = [
            hub.t("takeoverTitle"),
            deviceLabel.isEmpty ? nil : deviceLabel,
            showBotSuffix ? botLabel : nil
        ].compactMap { $0 }
        let title = titleParts.joined(separator: " · ")
        let reason = (to.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isLongReason = StageStateOps.isLongTakeoverReason(reason)
        let isExpanded = takeoverExpanded && expandedTakeoverId == to.id
        let headerAndReason = VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .center, spacing: 6) {
                Image(systemName: "hand.raised.fill").font(AppFont.font(.secondary)).foregroundStyle(p.busyInk).accessibilityHidden(true)
                Text(title).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text).lineLimit(1).minimumScaleFactor(0.85).layoutPriority(1)
                if isLongReason {
                    Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).rotationEffect(.degrees(isExpanded ? 180 : 0)).accessibilityHidden(true)
                }
            }
            if !reason.isEmpty {
                Text(reason)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineLimit(isLongReason && !isExpanded ? 4 : nil)
                    .fixedSize(horizontal: false, vertical: true)
                    .multilineTextAlignment(.leading)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        HubAdaptiveBannerRow {
            if isLongReason {
                Button {
                    withAnimation(.easeOut(duration: 0.18)) {
                        if expandedTakeoverId == to.id { takeoverExpanded.toggle() } else { expandedTakeoverId = to.id; takeoverExpanded = true }
                    }
                } label: {
                    headerAndReason.frame(minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(reason)
            } else {
                headerAndReason
                    .textSelection(.enabled)
                    .help(reason.isEmpty ? title : reason)
            }
        } actions: {
            Button(hub.t("cancel")) {
                takeoverExpanded = false
                expandedTakeoverId = nil
                Task { try? await hub.cancelTakeover(to.id) }
            }.buttonStyle(.bordered).tint(p.text2)
            Button(hub.t("resumeShort")) { Task { try? await hub.resolveTakeover(to.id) } }.buttonStyle(.bordered)
            Button(hub.t("subBotHandleAction")) { router.openDesktop(resolvedTarget, botId: to.botId ?? botId) }.buttonStyle(.borderedProminent).tint(p.busy).hubProminentForeground(activeForeground: p.onBusy)
        }
        .controlSize(platformControlSize)
        .padding(.horizontal, 16).padding(.vertical, 8).background((inDesktopSidebar && !compact) ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(p.card))
    }
    private func bannerRow<L: View, A: View>(label: L, @ViewBuilder actions: () -> A) -> some View {
        HubAdaptiveBannerRow {
            label.lineLimit(3)
        } actions: {
            actions()
        }
        .controlSize(platformControlSize)
        .padding(.horizontal, 16).padding(.vertical, 8).background((inDesktopSidebar && !compact) ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(p.card))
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
    private func bottomComposerDock(_ pal: BotPalette) -> some View {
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
        let selectedChronological: [ChatMessage] = multiSelectMode
            ? orderMessagesForDisplay(list).filter { selectedMessageIds.contains($0.id) && $0.isForwardable }
            : []
        if multiSelectMode {
            return AnyView(
                ChatMultiSelectActionBar(
                    selectedCount: selectedChronological.count,
                    canForward: hub.bots.count > 1,
                    accentColor: pal.accent,
                    inDesktopSidebar: inDesktopSidebar,
                    onCancel: {
                        multiSelectMode = false
                        selectedMessageIds.removeAll()
                        selectAnchorId = nil
                    },
                    onCopy: {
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
                        multiSelectMode = false
                        selectedMessageIds.removeAll()
                        selectAnchorId = nil
                    },
                    onForward: {
                        guard !selectedChronological.isEmpty, hub.bots.count > 1 else { return }
                        forwardTargetRequest = ForwardSheetRequest(messages: selectedChronological, merged: true)
                    }
                )
            )
        }
        return AnyView(ChatComposerDockView(
            botId: botId,
            name: name,
            isBusy: bot?.isBusy ?? false,
            inDesktopSidebar: inDesktopSidebar,
            isDark: p.dark,
            pal: pal,
            commands: commands,
            pendingDrop: pendingDrop,
            sendErr: $sendErr,
            replyTo: replyingToBinding,
            actions: rowActions
        ).equatable())
    }
    @ViewBuilder private func thread(_ pal: BotPalette) -> some View {
        let snapshot = timelineSnapshot; let allEntries = snapshot.entries; let composerFade: Color? = (inDesktopSidebar && !compact) ? nil : p.page; let rawQueued = bot?.queuedItems ?? []; let filteredQueued = filterUnpersistedQueuedItems(rawQueued, durableMessages: list); let effectiveQueuedCount = rawQueued.isEmpty ? (bot?.queued ?? 0) : visibleUserQueuedItems(filteredQueued).count; let hasQueued = effectiveQueuedCount > 0 || bot?.queueHeld == true || !hub.pendingWakeups(targetKind: "bot", targetId: botId).isEmpty
        if allEntries.isEmpty && bot?.isBusy != true && bot?.isCompacting != true && !hasQueued && botApprovals.isEmpty && botQuestions.isEmpty && botSecrets.isEmpty && trailingLiveStandaloneTasks(excluding: snapshot.stageTaskIds).isEmpty && sendErr.isEmpty {
            GeometryReader { geo in
                let viewportWidth = geo.size.width
                ScrollView(.vertical) {
                    Group {
                        if isSyncingMessages {
                            if showSyncIndicator {
                                HStack(spacing: 6) {
                                    ProgressView()
                                        .controlSize(platformInlineProgressControlSize)
                                    Text(hub.t("loading")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                                }.opacity(0.78).frame(maxWidth: .infinity).transition(.opacity)
                            } else {
                                Color.clear.frame(maxWidth: .infinity)
                            }
                        } else { emptyState(pal) }
                    }.frame(maxWidth: .infinity, minHeight: max(0, geo.size.height - 96)).padding(.horizontal, 24).frame(width: viewportWidth > 0 ? viewportWidth : nil, alignment: .center).frame(maxWidth: viewportWidth > 0 ? nil : .infinity)
                }.scrollBounceBehavior(.basedOnSize, axes: .horizontal).hubChatTopScrollEdge(fadeColor: composerFade).scrollDismissesKeyboard(.interactively).hubDismissKeyboardOnTap()
            }.hubFloatingComposerBar(fadeColor: composerFade) { bottomComposerDock(pal) }
        } else {
            let entries = snapshot.entries; let allRows = snapshot.rows; let liveIdx = liveTurnInsertIndex(in: entries); let startIdx = ChatTimelineWindow.sliceStartIndex(totalCount: allRows.count, visibleLimit: visibleRowLimit); let adjustedLiveIdx = max(0, liveIdx - startIdx); let visibleCount = allRows.count - startIdx; let splitOffset = min(adjustedLiveIdx, visibleCount); let splitGlobalIdx = startIdx + splitOffset; let beforeRows = allRows[startIdx..<splitGlobalIdx]; let afterRows = allRows[splitGlobalIdx..<allRows.count]
            ScrollViewReader { proxy in
                let baseScroll = threadScrollBody(entries: entries, allRows: allRows, startIdx: startIdx, splitGlobalIdx: splitGlobalIdx, beforeRows: beforeRows, afterRows: afterRows, totalRowCount: entries.count, hasHiddenEarlier: startIdx > 0, suppressedTaskIds: snapshot.stageTaskIds, latestTurnMsgId: snapshot.latestTurnMsgId, lastCollabEntryIdByPeer: snapshot.lastCollabEntryIdByPeer, pal: pal, composerFade: composerFade, proxy: proxy)
                applyLiveScrollObservers(to: applyCoreScrollObservers(to: baseScroll, proxy: proxy))
            }
        }
    }
    private func threadScrollBody(entries: [CachedTimelineEntry], allRows: [CachedTimelineRow], startIdx: Int, splitGlobalIdx: Int, beforeRows: ArraySlice<CachedTimelineRow>, afterRows: ArraySlice<CachedTimelineRow>, totalRowCount: Int, hasHiddenEarlier: Bool, suppressedTaskIds: Set<String>, latestTurnMsgId: String?, lastCollabEntryIdByPeer: [String: String], pal: BotPalette, composerFade: Color?, proxy: ScrollViewProxy) -> some View {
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
        let standaloneLiveTasks = trailingLiveStandaloneTasks(excluding: suppressedTaskIds)
        let overlayPlan = groupTimelineOverlays(count: entries.count, entryDateAt: { idx in
            guard let ms = fastEpochMs(entries[idx].endCreatedAt ?? entries[idx].createdAt) else { return nil }
            return Date(timeIntervalSince1970: Double(ms) / 1000.0)
        }, startIdx: startIdx, tasks: standaloneLiveTasks, approvals: botApprovals, questions: botQuestions, secrets: botSecrets)
        let lang = L.lang
        let uiMode = hub.resolvedUIMode
        let showCtxStats = hub.showContextStatsInChat(for: botId)
        rowActions.onPreviewMedia = { media in
            if media.isImage {
                openImageGallery(for: media)
            } else if media.isPreviewableTextAttachment {
                previewMedia = media
            }
        }
        rowActions.onReply = { target, quote in replyingTo = makeMessageReplyTarget(msg: target, botName: name, hub: hub, quote: quote) }
        rowActions.onForward = hub.bots.count > 1 ? { target in
            guard target.isForwardable else { return }
            forwardTargetRequest = ForwardSheetRequest(messages: [target], merged: false)
        } : nil
        rowActions.onStartMultiSelect = { target in
            guard target.isForwardable else { return }
            multiSelectMode = true
            selectedMessageIds = [target.id]
            selectAnchorId = target.id
        }
        rowActions.onOpenMergedForward = { target in
            mergedDetailMessage = target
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
        rowActions.onSelectText = { target in selectTextMessage = target }
        rowActions.onJumpToMessage = { targetId in jumpToMessageById(targetId) }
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
        let runCodeAction: RunCodeBlockHandler? = hub.supports("stage.terminal") ? RunCodeBlockHandler(id: "chat:\(botId)", targets: hub.terminalTargets) { code, target in
            Task {
                do {
                    let term = try await hub.runScriptInTerminal(botId: botId, command: code, target: target); let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                    router.openStage(botId: botId, tab: tab, replaceNew: false)
                } catch { hub.showToast(errText(error, hub.t("terminalCreateFailed"))) }
            }
        } : nil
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
        let showUserStatusFlags = computeVisibleUserStatusFlags(count: allRows.count) { idx in
            let row = allRows[idx]
            let hasOverlayBefore = !(overlayPlan.byRowIndex[idx]?.isEmpty ?? true)
            let hasLiveBefore = hasLiveTurnSection && idx == splitGlobalIdx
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
        let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)
        let unreadDividerEntryId: String? = unreadDividerMsgId.map { timelineEntryId(forMessage: $0) }
        let showTopLoader = hasHiddenEarlier || messageWindow.isLoadingBefore
        let stackContent = Group {
            Color.clear.frame(height: inDesktopSidebar ? 8 : 1).id("top")
                if showTopLoader {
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
                        if #unavailable(iOS 18.0, macOS 15.0), !scrollCtl.isPinnedToBottom, let firstId = beforeRows.first?.id ?? afterRows.first?.id {
                            if hasHiddenEarlier {
                                expandEarlierRowsLegacy(totalCount: totalRowCount, anchorId: firstId, proxy: proxy)
                            } else if ChatPaginationLogic.shouldTriggerServerLoadOlder(supportsPagination: hub.serverSupportsMessagePagination, hasHiddenEarlierLocally: false, window: messageWindow) {
                                loadOlderFromServerLegacy(anchorId: firstId, proxy: proxy)
                            }
                        }
                    }
                }
                ForEach(beforeRows) { row in
                    if let divId = unreadDividerEntryId, row.id == divId {
                        unreadDividerRow.id("unread-divider")
                    }
                    if let anchored = overlayByRowId[row.id], !anchored.isEmpty {
                        ForEach(anchored) { overlay in anchoredOverlayView(overlay, pal: pal) }
                    }
                    timelineRowView(row, pal: pal, latestTurnMsgId: latestTurnMsgId, lastCollabEntryIdByPeer: lastCollabEntryIdByPeer, userMsgStatuses: userMsgStatuses, showDeliveryStatus: !hiddenUserStatusRowIds.contains(row.id), lang: lang, uiMode: uiMode, showCtxStats: showCtxStats).id(row.id)
                }
                if hasLiveTurnSection && !isDetachedHistoryWindow {
                    liveTurnSection
                        .id("live-turn-section")
                }
                ForEach(afterRows) { row in
                    if let divId = unreadDividerEntryId, row.id == divId {
                        unreadDividerRow.id("unread-divider")
                    }
                    if let anchored = overlayByRowId[row.id], !anchored.isEmpty {
                        ForEach(anchored) { overlay in anchoredOverlayView(overlay, pal: pal) }
                    }
                    timelineRowView(row, pal: pal, latestTurnMsgId: latestTurnMsgId, lastCollabEntryIdByPeer: lastCollabEntryIdByPeer, userMsgStatuses: userMsgStatuses, showDeliveryStatus: !hiddenUserStatusRowIds.contains(row.id), lang: lang, uiMode: uiMode, showCtxStats: showCtxStats).id(row.id)
                }
                if !isDetachedHistoryWindow {
                    ForEach(overlayPlan.trailing) { overlay in anchoredOverlayView(overlay, pal: pal) }
                    QueuedTrayView(items: filteredQueuedItems, queuedCount: filteredQueuedCount, queueHeld: bot?.queueHeld == true, running: bot?.isBusy == true || bot?.isCompacting == true, supportsSteer: bot?.supportsSteer == true, accent: pal.accent, accentText: pal.text, soft: pal.soft, ink: pal.ink, inSidebar: inDesktopSidebar, wakeups: hub.pendingWakeups(targetKind: "bot", targetId: botId), outboxEntries: hub.botOutbox[botId] ?? [], onResume: { try await hub.resumeBotQueue(botId) }, onSteerItem: { itemId in try await hub.steerBotQueueItem(botId, itemId: itemId) }, onEditItem: { itemId, text in try await hub.updateBotQueueItem(botId, itemId: itemId, text: text) }, onDeleteItem: { itemId in try await hub.deleteBotQueueItem(botId, itemId: itemId) }, onFireWakeup: { id in _ = try await hub.fireWakeupNow(id: id, targetKind: "bot", targetId: botId) }, onCancelWakeup: { id in try await hub.cancelWakeup(id: id, targetKind: "bot", targetId: botId) }, errText: $sendErr)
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
                if !sendErr.isEmpty { StatusText(text: sendErr) }
                Color.clear
                    .frame(height: 1).id("bottom")
                    .onAppear {
                        if #unavailable(iOS 18.0, macOS 15.0) {
                            if isDetachedHistoryWindow {
                                loadNewerFromServer()
                            } else {
                                scrollCtl.isPinnedToBottom = true
                                hub.setChatAtBottom(botId, atBottom: true)
                            }
                        }
                    }
                    .onChange(of: router.pendingChatJump) { _, _ in
                _ = applyPendingChatJumpIfNeeded()
            }
            .onDisappear {
                        if #unavailable(iOS 18.0, macOS 15.0) {
                            scrollCtl.isPinnedToBottom = false
                            hub.setChatAtBottom(botId, atBottom: false)
                        }
                    }
        }
        return ScrollView(.vertical) {
            // Use eager VStack instead of LazyVStack: ChatTimelineWindow already caps initial rows (20),
            // and LazyVStack + .defaultScrollAnchor(.bottom) + .scrollPosition leaves the viewport blank
            // with unrealized rows on iOS cold-start cache hydration -> live message refresh.
            VStack(alignment: .leading, spacing: 6) { stackContent }
                .environment(\.runCodeBlock, runCodeAction)
                .hubSplitThreadMotion()
            .padding(.horizontal, hPad)
            .padding(.top, 12)
            .padding(.bottom, 24)
            .frame(maxWidth: ChatThreadMetrics.maxContentWidth + hPad * 2)
            .frame(maxWidth: .infinity)
        }
        .frame(minWidth: 0, maxWidth: .infinity, minHeight: 0, maxHeight: .infinity)
        .scrollBounceBehavior(.basedOnSize, axes: .horizontal).hubChatScrollAnchor().hubChatTopScrollEdge(fadeColor: composerFade).scrollDismissesKeyboard(.interactively).hubDismissKeyboardOnTap().hubChatScrollEngine(
            trigger: jumpToBottomSeq,
            controller: scrollCtl,
            prependAnchor: prependAnchor,
            reduceMotion: reduceMotion,
            bottomId: "bottom",
            fallbackProxy: proxy,
            observer: HubChatScrollObserverCallbacks(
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
                    if !isExpandingHistory && !isDetachedHistoryWindow && ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: false) { emitScrollEdge(.bottom, animated: false) }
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
        )
        .overlay(alignment: .bottom) {
            let showJumpLatest = awayFromBottom || isDetachedHistoryWindow
            HStack(spacing: 0) {
                Spacer(minLength: 0)
                if showJumpLatest {
                    ChatJumpToLatestButton(newCount: newMessageCount) { jumpToLatest() }.transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.85)).combined(with: .move(edge: .bottom)))
                }
            }.frame(maxWidth: ChatThreadMetrics.maxContentWidth).padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar)).padding(.bottom, 10).frame(maxWidth: .infinity).allowsHitTesting(showJumpLatest)
        }.hubFloatingComposerBar(fadeColor: composerFade) { bottomComposerDock(pal) }
    }
    private func applyCoreScrollObservers<V: View>(to view: V, proxy: ScrollViewProxy) -> some View {
        view
            .onChange(of: searchJump) { _, jump in
                guard let jump else { return }
                scrollToSearchTarget(jump.entryId, proxy: proxy)
            }
            .onChange(of: unreadScrollJump) { _, jump in
                guard let jump else { return }
                scrollToUnreadDivider(entryId: jump.entryId, proxy: proxy)
            }
            .onAppear {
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
            .onChange(of: router.pendingChatJump) { _, _ in
                _ = applyPendingChatJumpIfNeeded()
            }
            .onDisappear {
                if !inDesktopSidebar && scrollCtl.didInitialScroll && !isDetachedHistoryWindow {
                    router.savedChatScrollStates[botId] = SavedChatScrollState(
                        normalizedY: scrollCtl.lastNormalizedY,
                        pinnedToBottom: scrollCtl.isPinnedToBottom,
                        visibleRowLimit: visibleRowLimit
                    )
                }
                scrollCtl.cancelAllTasks()
                expandResetTask?.cancel()
                expandResetTask = nil; isExpandingHistory = false
                serverPageTask?.cancel(); serverPageTask = nil
                jumpAroundTask?.cancel(); jumpAroundTask = nil
                unreadAutoMarkTask?.cancel(); unreadAutoMarkTask = nil
                scrollCtl.suppressAwayUntil = .distantPast
            }.onChange(of: router.pendingChatJump) { _, _ in
                _ = applyPendingChatJumpIfNeeded()
            }.onChange(of: router.pendingChatScroll) { _, _ in applyPendingChatScroll() }.onChange(of: userSendSeq) { _, _ in requestScrollToBottom(animated: true, force: true, settleAfterAnimation: true) }.onChange(of: listTailKey) { oldKey, _ in
                if applyPendingChatJumpIfNeeded() { return }
                if let req = router.pendingChatScroll, req.botId == botId {
                    scrollCtl.didInitialScroll = true
                    applyPendingChatScroll()
                } else if !scrollCtl.didInitialScroll && !list.isEmpty {
                    if !resolveUnreadDividerOnEntryIfNeeded() {
                        performInitialBottomScroll()
                    }
                } else if !list.isEmpty && !isDetachedHistoryWindow {
                    let oldLastId = oldKey.lastId; let curLastId = list.last?.id ?? ""; let userMsg = !curLastId.isEmpty && curLastId != oldLastId && list.last?.role == "user"
                    if userMsg {
                        scrollCtl.isPinnedToBottom = true; scrollCtl.hasUserScrolledAway = false; scrollCtl.isUserScrolling = false
                        setAwayFromBottom(false)
                        hub.setChatAtBottom(botId, atBottom: true)
                        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
                    }
                    requestScrollToBottom(animated: userMsg, force: userMsg, settleAfterAnimation: userMsg)
                }
            }.onChange(of: messageSyncSeq) { _, nextSeq in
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
                guard !isDetachedHistoryWindow, ChatSearchLogic.shouldFollowHistorySync(hasUserScrolledAway: scrollCtl.hasUserScrolledAway, hasTopScrollRequest: hasTopPendingScroll, isSearchingJump: searchJump != nil) else { return }
                if let firstNewId {
                    snapToFirstNewAfterSync(firstNewId, proxy: proxy)
                } else {
                    snapToLatestAfterSync()
                }
            }.onChange(of: list.last.map { TailBodyKey(id: $0.id, utf8Count: $0.body.utf8.count) }) { _, _ in
                guard !isDetachedHistoryWindow else { return }
                requestScrollToBottom(animated: false, force: false)
            }
    }
    private func applyLiveScrollObservers<V: View>(to view: V) -> some View {
        view
            .onChange(of: pendingPromptCount) { _, _ in requestScrollToBottom(animated: true, force: false) }.onChange(of: bot?.isBusy) { _, _ in requestScrollToBottom(animated: false, force: false) }.onChange(of: bot?.isCompacting) { _, _ in requestScrollToBottom(animated: true, force: false) }.onChange(of: visibleUserQueuedItems(bot?.queuedItems ?? [])) { _, _ in requestScrollToBottom(animated: true, force: false) }
            .background {
                ChatLiveTurnObserver(botId: botId) { requestScrollToBottom(animated: false, force: false) }
            }.onChange(of: botId) { oldBotId, nextBotId in
                if !inDesktopSidebar && scrollCtl.didInitialScroll {
                    router.savedChatScrollStates[oldBotId] = SavedChatScrollState(
                        normalizedY: scrollCtl.lastNormalizedY,
                        pinnedToBottom: scrollCtl.isPinnedToBottom,
                        visibleRowLimit: visibleRowLimit
                    )
                }
                scrollCtl.cancelAllTasks()
                scrollCtl.pendingRestoreY = nil
                scrollCtl.isPinnedToBottom = true; scrollCtl.hasUserScrolledAway = false; scrollCtl.isUserScrolling = false; scrollCtl.didInitialScroll = false; scrollCtl.suppressAwayUntil = .distantPast; scrollCtl.syncBaselineIds = Self.messageIdSet(in: list)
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
    }
    private func timelineRowView(_ row: CachedTimelineRow, pal: BotPalette, latestTurnMsgId: String?, lastCollabEntryIdByPeer: [String: String], userMsgStatuses: [String: UserMessageDeliveryStatus], showDeliveryStatus: Bool, lang: String, uiMode: ResolvedUIMode, showCtxStats: Bool) -> some View {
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
        case let .collab(entryId, peerId, items, _):
            isMsgNextSteps = false
            deliveryStatus = nil
            isExpanded = expandedCollabIds.contains(entryId)
            collabStatus = resolveCollabGroupStatus(
                activeBotId: botId,
                peerId: peerId,
                items: items,
                isLastGroupForPeer: lastCollabEntryIdByPeer[peerId] == entryId,
                activeBotTasks: hub.tasks[botId] ?? [],
                peerBotTasks: hub.tasks[peerId] ?? [],
                peerQueuedItems: hub.bot(for: peerId)?.queuedItems ?? []
            )
        }
        return EquatableTimelineRow(
            row: row,
            isDark: p.dark,
            soft: pal.bubbleBg,
            bubbleText: pal.bubbleText,
            accentColor: pal.ink,
            botId: botId,
            botName: name,
            botColor: bot?.color,
            parentColorHex: botColorHex(botId, index, custom: bot?.color),
            inSidebar: inDesktopSidebar,
            hasLaterTurn: isMsgNextSteps && row.entry.id != latestTurnMsgId,
            isBotBusy: isMsgNextSteps && hasLiveTurnSection,
            deliveryStatus: deliveryStatus,
            showDeliveryStatus: showDeliveryStatus,
            isExpanded: isExpanded,
            collabStatus: collabStatus,
            isFlashing: isFlashing,
            flashVisible: isFlashing && flashVisible,
            lang: lang,
            uiMode: uiMode,
            showCtxStats: showCtxStats,
            canForward: hub.bots.count > 1,
            multiSelectMode: multiSelectMode,
            isSelected: multiSelectMode && selectedMessageIds.contains(row.entry.id),
            actions: rowActions
        )
        .equatable()
    }
    private var stageTaskIds: Set<String> {
        var ids: Set<String> = []
        for m in list {
            if m.role == "stage", let ref = m.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty { ids.insert(tid) }
        }
        return ids
    }
    private func trailingLiveStandaloneTasks(excluding existing: Set<String>) -> [BotTask] {
        let live = hub.botTaskSummaryChannel(botId).liveStandaloneTasks
        guard !live.isEmpty else { return [] }
        if existing.isEmpty { return live }
        return live.filter { !existing.contains($0.id) }
    }
    private var hasLiveTurnSection: Bool { bot?.isCompacting == true || hub.botLiveChannel(botId).liveTurnActive || bot?.isBusy == true }
    @ViewBuilder private var liveTurnSection: some View {
        if bot?.isCompacting == true {
            HStack(spacing: 8) {
                BotAvatar(id: botId, size: 24, index: index, avatar: bot?.avatar, color: bot?.color, busy: true)
                Text(hub.t("ctxCompactingStatus")).font(AppFont.font(.body)).foregroundStyle(p.busy)
            }.padding(.vertical, 6)
        } else {
            LiveTurnCardView(botId: botId, avatarIndex: index, avatar: bot?.avatar, avatarColor: bot?.color, inSidebar: inDesktopSidebar).padding(.vertical, 4)
        }
    }
    private func emitScrollEdge(_ edge: Edge, animated: Bool, force: Bool = false) { scrollCtl.scrollToEdge(edge, animated: animated, force: force) }
    private func requestScrollToBottom(animated: Bool, force: Bool, settleAfterAnimation: Bool = false) {
        guard ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
        if !force && !animated && !settleAfterAnimation && scrollCtl.scrollBottomTask != nil { return }
        SyncPerfSignposts.event(SyncPerfSignposts.scrollToBottom)
        scrollCtl.cancelAutoScroll()
        scrollCtl.scrollBottomTask = Task { @MainActor in
            defer { scrollCtl.scrollBottomTask = nil }
            await Task.yield(); guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
            emitScrollEdge(.bottom, animated: animated, force: force)
            if animated && settleAfterAnimation {
                try? await Task.sleep(for: .milliseconds(260))
                guard !Task.isCancelled, ChatSearchLogic.shouldAutoFollow(isPinned: scrollCtl.isPinnedToBottom, isJumpingToLatest: scrollCtl.isJumpingToLatest, isUserScrolling: scrollCtl.isUserScrolling, force: force) else { return }
                emitScrollEdge(.bottom, animated: false, force: force)
            }
        }
    }
    private func performInitialBottomScroll() {
        guard !scrollCtl.didInitialScroll else { return }; scrollCtl.didInitialScroll = true; scrollCtl.isPinnedToBottom = true; scrollCtl.hasUserScrolledAway = false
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
            await Task.yield(); guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
            emitScrollEdge(.bottom, animated: false, force: sidebar)
        }
    }
    private var unreadDividerRow: some View {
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
                unreadScrollJump = SearchJump(seq: (unreadScrollJump?.seq ?? 0) + 1, entryId: "unread-divider")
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
                    unreadScrollJump = SearchJump(seq: (unreadScrollJump?.seq ?? 0) + 1, entryId: "unread-divider")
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
        scrollCtl.didInitialScroll = true; scrollCtl.isPinnedToBottom = true; scrollCtl.hasUserScrolledAway = false; scrollCtl.isUserScrolling = false
        setAwayFromBottom(false)
        if visibleRowLimit > ChatTimelineWindow.initialLimit { visibleRowLimit = ChatTimelineWindow.initialLimit }
        scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.4)
        scrollCtl.cancelAutoScroll()
        let targetBot = botId
        scrollCtl.scrollBottomTask = Task { @MainActor in
            defer { scrollCtl.scrollBottomTask = nil }
            await Task.yield(); guard !Task.isCancelled, botId == targetBot, scrollCtl.isPinnedToBottom, !scrollCtl.isUserScrolling else { return }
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
        scrollCtl.didInitialScroll = true; scrollCtl.isPinnedToBottom = false; scrollCtl.hasUserScrolledAway = false; scrollCtl.isUserScrolling = false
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
        guard let req = router.pendingChatScroll, req.botId == botId, !list.isEmpty else { return }; router.pendingChatScroll = nil; scrollCtl.didInitialScroll = true
        scrollCtl.cancelAutoScroll()
        scrollCtl.isPinnedToBottom = (req.position != "top"); scrollCtl.hasUserScrolledAway = (req.position == "top")
        if req.position != "top" {
            setAwayFromBottom(false)
            scrollCtl.suppressAwayUntil = Date().addingTimeInterval(0.6)
        } else { scrollCtl.suppressAwayUntil = .distantPast }
        if req.position == "top" { visibleRowLimit = max(visibleRowLimit, timelineEntries.count) }
        let edge: Edge = req.position == "top" ? .top : .bottom
        emitScrollEdge(edge, animated: false, force: true)
    }
    private func resetHistoryWindow() {
        expandResetTask?.cancel()
        expandResetTask = nil
        serverPageTask?.cancel(); serverPageTask = nil
        jumpAroundTask?.cancel(); jumpAroundTask = nil
        unreadAutoMarkTask?.cancel(); unreadAutoMarkTask = nil
        if isExpandingHistory { isExpandingHistory = false }; if prependAnchor != nil { prependAnchor = nil }; if visibleRowLimit != ChatTimelineWindow.initialLimit { visibleRowLimit = ChatTimelineWindow.initialLimit }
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
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleRowLimit, totalCount: totalCount); guard nextLimit > visibleRowLimit else { return }; isExpandingHistory = true; prependAnchor = HubScrollPrependAnchor(seq: (prependAnchor?.seq ?? 0) + 1, prevContentHeight: contentHeight, prevNormalizedY: normalizedY); visibleRowLimit = nextLimit
        expandResetTask?.cancel()
        let targetBot = botId
        expandResetTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, botId == targetBot else { return }; isExpandingHistory = false
        }
    }
    private func expandEarlierRowsLegacy(totalCount: Int, anchorId: String, proxy: ScrollViewProxy) {
        let nextLimit = ChatTimelineWindow.expandedLimit(currentLimit: visibleRowLimit, totalCount: totalCount); guard nextLimit > visibleRowLimit, !isExpandingHistory else { return }; isExpandingHistory = true; visibleRowLimit = nextLimit
        expandResetTask?.cancel()
        let targetBot = botId
        expandResetTask = Task { @MainActor in
            await Task.yield(); guard !Task.isCancelled, botId == targetBot else { return }
            proxy.scrollTo(anchorId, anchor: .top)
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, botId == targetBot else { return }; isExpandingHistory = false
        }
    }
    private func emptyState(_ pal: BotPalette) -> some View {
        VStack(spacing: 10) {
            BotAvatar(id: botId, size: 72, index: index, avatar: bot?.avatar, color: bot?.color, interactive: true)
            HStack(spacing: 8) {
                Text(name).font(AppFont.font(.hero, weight: .bold))
                if let tag = bot?.trimmedTag, !tag.isEmpty { BotTagBadge(tag: tag) }
            }
            Text((bot?.description ?? "").isEmpty ? hub.t("emptyChatHint") : bot!.description!).font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center)
        }.frame(maxWidth: .infinity)
    }
    private func toggleDetailPanel() {
        router.detailOpen.toggle()
    }
    private func openSearch() {
        if !searchPresented { searchPresented = true }
        searchResultsVisible = true; searchFocusSeq += 1
    }
    private func toggleSearch() {
        if searchPresented { closeSearch() } else { openSearch() }
    }
    private func closeSearch() {
        hubDismissKeyboard()
        resetSearch()
    }
    private var searchActive: Bool { !inDesktopSidebar && searchPresented && !ChatSearchLogic.normalizedQuery(searchQuery).isEmpty }; private var searchLoadedIds: Set<String> { ChatSearchLogic.loadedIds(list) }
    private func searchSenderName(_ hit: ChatHistoryHit) -> String {
        switch ChatSearchLogic.sender(role: hit.role, from: hit.from, to: hit.to) {
        case .you: return hub.t("chatSearchYou")
        case .bot: return name
        case let .peer(peerId): return hub.bot(for: peerId)?.displayName ?? peerId
        }
    }
    private func runSearch() async {
        let q = inDesktopSidebar ? "" : ChatSearchLogic.normalizedQuery(searchQuery); guard !q.isEmpty else { interaction.lastSearchedQuery = ""; searchHits = []; searchPhase = .idle; searchCurrent = -1; searchResultsVisible = true; flashEntryId = nil; return }
        if interaction.lastSearchedQuery == q && searchPhase == .done { return }
        searchPhase = .loading; searchResultsVisible = true
        try? await Task.sleep(for: .milliseconds(ChatSearchLogic.debounceMilliseconds))
        guard !Task.isCancelled else { return }
        do {
            let hits = try await hub.searchChatHistory(botId, query: q); guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }; interaction.lastSearchedQuery = q; searchHits = hits; searchCurrent = -1
            searchPhase = .done
        } catch {
            guard !Task.isCancelled, ChatSearchLogic.normalizedQuery(searchQuery) == q else { return }; interaction.lastSearchedQuery = ""; searchHits = []; searchCurrent = -1; searchPhase = .failed
        }
    }
    private func resetSearch() { interaction.resetSearch(); if flashEntryId != nil { flashEntryId = nil } }
    private func stepSearch(_ direction: ChatSearchLogic.Direction) {
        let next = ChatSearchLogic.step(searchHits, loaded: searchLoadedIds, current: searchCurrent, direction: direction, allowUnloadedJump: hub.serverSupportsMessagePagination)
        if next >= 0 { jumpToSearchHit(next) }
    }
    private func jumpToSearchHit(_ i: Int) {
        guard searchHits.indices.contains(i) else { return }
        let hit = searchHits[i]
        guard ChatSearchLogic.isHitJumpable(hit, loaded: searchLoadedIds, allowUnloadedJump: hub.serverSupportsMessagePagination) else { return }
        searchCurrent = i; searchResultsVisible = false
        hubDismissKeyboard()
        searchFeedbackSeq += 1
        jumpToMessageById(hit.messageId)
    }
    private func timelineEntryId(forMessage messageId: String) -> String { timelineSnapshot.entryIdByMessageId[messageId] ?? messageId }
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
                    searchJump = SearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
                }
            } else {
                searchJump = SearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: targetEntry.id)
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
            try? await Task.sleep(for: .milliseconds(70))
            guard !Task.isCancelled, botId == targetBot else { return }
            searchJump = SearchJump(seq: (searchJump?.seq ?? 0) + 1, entryId: entryId)
        }
    }
    private func scrollToSearchTarget(_ entryId: String, proxy: ScrollViewProxy) {
        scrollCtl.cancelAutoScroll()
        cancelJumpToLatest()
        scrollCtl.searchScrollTask?.cancel()
        scrollCtl.suppressAwayUntil = .distantPast; scrollCtl.isPinnedToBottom = false; scrollCtl.hasUserScrolledAway = true; let targetBot = botId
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
        flashSeq += 1; let seq = flashSeq; flashEntryId = entryId; flashVisible = true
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
        guard away != awayFromBottom else { return }; newSinceBaseline = away ? Set(list.map(\.id)) : nil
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
        jumpAroundTask?.cancel(); jumpAroundTask = nil
        serverPageTask?.cancel(); serverPageTask = nil
        let wasDetached = isDetachedHistoryWindow
        scrollCtl.isJumpingToLatest = true; scrollCtl.isPinnedToBottom = true; scrollCtl.hasUserScrolledAway = false; scrollCtl.isUserScrolling = false; jumpLatestFeedbackSeq += 1; let seq = jumpLatestFeedbackSeq; let targetBot = botId; newSinceBaseline = nil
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
            guard !Task.isCancelled, botId == targetBot, jumpLatestFeedbackSeq == seq else { return }; scrollCtl.isJumpingToLatest = false
        }
    }
    private func openImageGallery(for media: MessageMedia) {
        let fallback = hub.t("imageAltFallback")
        let allowForward = hub.bots.count > 1
        let ordered = orderMessagesForDisplay(list)
        let gallery = ImageGalleryBuilder.build(messages: ordered, allowForward: allowForward, fallbackName: fallback)
        let forwardHandler: ((String) -> Void)? = allowForward ? { msgId in
            if let found = ordered.first(where: { $0.id == msgId }), found.isForwardable {
                forwardTargetRequest = ForwardSheetRequest(messages: [found], merged: false)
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
                forwardTargetRequest = ForwardSheetRequest(messages: [found], merged: false)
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
    let isDark: Bool
    let soft: Color
    let bubbleText: Color
    let accentColor: Color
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
            && lhs.isDark == rhs.isDark
            && lhs.soft == rhs.soft
            && lhs.bubbleText == rhs.bubbleText
            && lhs.accentColor == rhs.accentColor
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
        VStack(alignment: .leading, spacing: 6) {
            if row.stampVisible {
                Text(row.stampText)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity)
                    .padding(.top, 6)
                    .padding(.bottom, 2)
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
            .padding(.top, row.switchedSide ? 6 : 0)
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
    @Environment(HubStore.self) private var hub; var botId: String; var onRevisionChange: () -> Void
    var body: some View {
        let ch = hub.botLiveChannel(botId)
        Color.clear
            .frame(width: 0, height: 0).allowsHitTesting(false).onChange(of: ch.revision) { _, _ in onRevisionChange() }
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
    var body: some View {
        let bot = hub.bot(for: botId)
        let index = hub.botIndex(for: botId) ?? -1
        let name = bot?.displayName ?? botId
        let av = resolveChatHeaderAvatarState(hub: hub, botId: botId, bot: bot, suppressLiveMood: true)
        HStack(spacing: 6) {
            BotAvatar(id: botId, size: 28, index: index, avatar: bot?.avatar, color: bot?.color, busy: av.busy, mood: av.mood, subBotBusyCount: av.subBusy, subBotWaiting: av.subWait)
            Text(name).font(AppFont.font(.cardTitle, weight: .bold)).lineLimit(1)
            if let tag = bot?.trimmedTag, !tag.isEmpty { BotTagBadge(tag: tag) }
        }
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .hubNavPrincipalPill()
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
                Text(blockedText).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).monospacedDigit()
            }
        } else if runningCount > 0 {
            HStack(spacing: 4) {
                Image(systemName: "macwindow").accessibilityHidden(true)
                Circle().fill(p.sageInk).frame(width: 6, height: 6).accessibilityHidden(true)
                Text("\(runningCount)").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text).monospacedDigit()
            }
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
    private var bot: BotStatus? { hub.bot(for: botId) }
    func body(content: Content) -> some View {
        content.toolbar {
            if compact || (!router.inSettings && router.botInfoBotId == nil) {
                ToolbarItem(placement: .principal) {
                    Button {
                        router.openBotInfo(botId)
                    } label: { ChatHeaderTitleView(botId: botId) }
                    .buttonStyle(.plain)
                    .contentShape(Capsule()).help(hub.t("botFullInfo")).accessibilityLabel(name).accessibilityHint(hub.t("botFullInfo"))
                }.hubSharedBackgroundHidden()
                ToolbarItemGroup(placement: .hubTrailing) {
                    let hasUnread = router.hasUnreadLatestStage(botId); let subSummary = hub.botTaskSummaryChannel(botId).headerSummary; let latestTitle = (bot?.latestStage?.title ?? bot?.latestStage?.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let baseStageLabel = latestTitle.isEmpty ? hub.t("stageOpenWorkspace") : hub.t("stageLatestTab", ["title": latestTitle])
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
