import SwiftUI

struct ChatView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String
    var inDesktopSidebar = false
    var onSelectBot: ((String) -> Void)? = nil
    var onCloseSidebar: (() -> Void)? = nil

    @State private var sendErr = ""
    @State private var collabPeer: CollabTarget?
    @State private var previewMedia: MessageMedia?
    @State private var commands: [SlashCommandItem] = []
    @State private var pendingDrop: (seq: Int, urls: [URL])?
    @State private var chatDropTargeted = false
    @State private var departingInterim: DepartingInterimSnapshot? = nil
    @State private var heldFinalMsgId: String? = nil
    @State private var scrollBottomTask: Task<Void, Never>? = nil
    @State private var isPinnedToBottom = true
    @State private var userSendSeq = 0
    @State private var cachedLiveInterim: (turnId: String, sessionId: String?, turn: Int?, kind: String, text: String, plan: LiveTurnPlan?, lastTool: String, prevCount: Int)? = nil

    private struct TimelineRow: Identifiable {
        let entry: TimelineEntry
        let stampVisible: Bool
        let switchedSide: Bool
        var id: String { entry.id }
    }

    private struct CollabTarget: Identifiable {
        let id: String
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
    }

    private static func orderMessagesForDisplay(_ messages: [ChatMessage]) -> [ChatMessage] {
        var out: [ChatMessage] = []
        out.reserveCapacity(messages.count)
        for m in messages {
            if m.role == "agent_reply" {
                let mTurn = m.turn ?? 0
                let mSession = m.sessionId ?? ""
                var idx = out.count
                while idx > 0 {
                    let prev = out[idx - 1]
                    guard prev.role == "assistant" || prev.role == "stage" else { break }
                    let prevTurn = prev.turn ?? 0
                    let prevSession = prev.sessionId ?? ""
                    if prevTurn == mTurn && prevSession == mSession {
                        idx -= 1
                    } else {
                        break
                    }
                }
                out.insert(m, at: idx)
            } else {
                out.append(m)
            }
        }
        return out
    }

    private func liveTurnInsertIndex(in entries: [TimelineEntry]) -> Int {
        findLiveTurnInsertIndex(
            count: entries.count,
            messageAt: { idx in
                if case let .message(m) = entries[idx] { return m }
                return nil
            },
            live: hub.liveTurns[botId],
            isBusy: (bot?.isBusy ?? false) || departingInterim != nil,
            queuedCount: bot?.queued ?? 0,
            isCompacting: bot?.isCompacting == true
        )
    }

    private var timelineEntries: [TimelineEntry] {
        var entries: [TimelineEntry] = []
        for m in Self.orderMessagesForDisplay(list) {
            if m.role == "context_rotation" {
                if hub.showContextStatsInChat(for: botId) || m.rotation?.reason == "auto_compact" {
                    entries.append(.message(m))
                }
                continue
            }
            if m.role == "bot_out" || m.role == "bot_in" {
                let rawPeer = (m.role == "bot_out" ? (m.to ?? "") : (m.from ?? ""))
                let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
                if case let .collab(eid, lastPeer, items, ts) = entries.last, lastPeer == peerId {
                    entries[entries.count - 1] = .collab(id: eid, peerId: peerId, items: items + [m], createdAt: ts)
                } else {
                    entries.append(.collab(id: "collab_\(m.id)", peerId: peerId, items: [m], createdAt: m.createdAt))
                }
            } else {
                entries.append(.message(m))
            }
        }
        return entries
    }

    private var index: Int { hub.bots.firstIndex { $0.id == botId } ?? -1 }
    private var bot: BotStatus? { index >= 0 ? hub.bots[index] : nil }
    private var name: String { bot?.displayName ?? botId }
    private var list: [ChatMessage] { hub.msgs[botId] ?? [] }
    private var botApprovals: [PendingApproval] { hub.approvals.filter { $0.botId == botId } }
    private var botQuestions: [PendingQuestion] { hub.questions.filter { $0.botId == botId } }

    var body: some View {
        let pal = p.bot(botId, index, custom: bot?.color)
        let base = VStack(spacing: 0) {
            if inDesktopSidebar {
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
                        }
                        .menuIndicator(.hidden)
                        .buttonStyle(.plain)
                    } else {
                        sidebarTitleView
                    }
                    Spacer()
                    if let onCloseSidebar {
                        Button { onCloseSidebar() } label: {
                            Image(systemName: "xmark")
                                .font(AppFont.font(.caption, weight: .semibold))
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(hub.t("close"))
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .overlay(alignment: .bottom) {
                    Rectangle().fill(p.s2).frame(height: 0.5)
                }
            }
            topBanners(pal)
            thread(pal)
                .hubSafeAreaBar(edge: .bottom, fadeColor: inDesktopSidebar ? p.card : p.page) {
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
                        if let queued = bot?.queued, queued > 0 {
                            HStack(spacing: 5) {
                                Image(systemName: "clock")
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.mute)
                                Text(hub.t("botQueuedCount", ["n": queued]))
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .monospacedDigit()
                                    .foregroundStyle(p.text2)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 4)
                            .background(inDesktopSidebar ? p.s2 : p.s1, in: Capsule())
                            .frame(maxWidth: ChatThreadMetrics.maxContentWidth, alignment: .leading)
                            .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar))
                            .padding(.top, 4)
                            .frame(maxWidth: .infinity)
                            .accessibilityIdentifier("chat.queuedCount")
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
                                isPinnedToBottom = true
                                userSendSeq += 1
                            }
                        )
                    }
                }
        }
            .task(id: botId) {
                commands = []
                if let list = try? await hub.fetchCommands(botId), !Task.isCancelled {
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
                    p.card
                } else {
                    p.page.ignoresSafeArea()
                }
            }
            .sheet(item: $collabPeer) { target in
                NavigationStack {
                    CollabSheetView(botId: botId, peerId: target.id)
                }
            }
            .sheet(item: $previewMedia) { media in
                MediaPreviewSheet(media: media)
            }
            .task(id: botId) {
                hub.setActiveChat(botId)
                try? await hub.loadMessages(botId)
                _ = try? await hub.fetchBotTasks(botId)
                _ = try? await hub.fetchBotRipples(botId)
            }
            .onDisappear { hub.clearActiveChat(ifMatching: botId) }
            .onChange(of: hub.bots.map(\.id)) { _, ids in
                if !inDesktopSidebar, !ids.isEmpty, !ids.contains(botId) {
                    router.closeBot()
                }
            }

        if inDesktopSidebar {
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
                        .accessibilityLabel(hub.t("botDetails"))
                    }
                    ToolbarItemGroup(placement: .hubTrailing) {
                        Button {
                            router.openLatestStage(botId: botId, latestStage: bot?.latestStage)
                        } label: {
                            let hasUnread = router.hasUnreadLatestStage(botId)
                            let latestTitle = (bot?.latestStage?.title ?? bot?.latestStage?.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                            ZStack(alignment: .topTrailing) {
                                Label(
                                    latestTitle.isEmpty ? hub.t("stageOpenWorkspace") : hub.t("stageLatestTab", ["title": latestTitle]),
                                    systemImage: "macwindow"
                                )
                                .labelStyle(.iconOnly)
                                if hasUnread {
                                    Circle()
                                        .fill(p.busy)
                                        .frame(width: 7, height: 7)
                                        .offset(x: 2, y: -2)
                                }
                            }
                        }
                        .help({
                            let latestTitle = (bot?.latestStage?.title ?? bot?.latestStage?.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                            return latestTitle.isEmpty ? hub.t("stageOpenWorkspace") : hub.t("stageLatestTab", ["title": latestTitle])
                        }())
                        if compact {
                            if !hub.takeovers.isEmpty {
                                Button {
                                    openBotDesktop()
                                } label: {
                                    Label(hub.t("remoteDesktop"), systemImage: "exclamationmark.triangle")
                                }
                            }
                            Menu {
                                Button {
                                    openBotDesktop()
                                } label: {
                                    Label(hub.t("remoteDesktop"), systemImage: hub.takeovers.isEmpty ? "display" : "exclamationmark.triangle")
                                }
                                Button {
                                    router.detailOpen.toggle()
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
                                openBotDesktop()
                            } label: {
                                Label(hub.t("remoteDesktop"), systemImage: hub.takeovers.isEmpty ? "display" : "exclamationmark.triangle")
                            }
                            Button { router.detailOpen.toggle() } label: {
                                Label(hub.t("rightPanelTitle"), systemImage: "list.bullet")
                            }
                        }
                    }
                }
        }
    }

    @ViewBuilder
    private func topBanners(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        let showStandby = !inDesktopSidebar && hub.usingStandby
        let showTemp = !inDesktopSidebar && hub.activeDesktopTarget.temporary
        let takeover = hub.takeovers.first
        if showStandby || showTemp || takeover != nil {
            VStack(spacing: 0) {
                if showStandby {
                    HStack(spacing: 8) {
                        Label(hub.t("standbyActiveBanner"), systemImage: "arrow.triangle.2.circlepath")
                            .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text).lineLimit(1)
                        Spacer(minLength: 4)
                        Button(hub.t("retryPrimary")) {
                            Task { await hub.reconnect() }
                        }
                        .buttonStyle(.bordered)
                    }
                    .controlSize(.small)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .background(p.card)
                }
                if showTemp {
                    HStack(spacing: 8) {
                        Label(
                            hub.t("tempDesktopBanner", ["name": hub.activeDesktopTarget.name ?? hub.activeDesktopTarget.target]),
                            systemImage: "desktopcomputer"
                        )
                        .font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text).lineLimit(1)
                        Spacer(minLength: 4)
                        Button(hub.t("desktopShort")) {
                            router.openDesktop(hub.activeDesktopTarget.target)
                        }
                        .buttonStyle(.bordered)
                        Button(hub.t("switchBackLocal")) {
                            Task { try? await hub.setActiveDesktopTarget("local") }
                        }
                        .buttonStyle(.bordered)
                    }
                    .controlSize(.small)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .background(p.card)
                }
                if let to = takeover {
                    HStack(spacing: 8) {
                        Label(hub.t("takeoverInline", ["reason": to.reason ?? ""]), systemImage: "hand.raised.fill")
                            .font(AppFont.font(.body)).foregroundStyle(p.pinkInk).lineLimit(2)
                        Spacer(minLength: 4)
                        Button(hub.t("handleAction")) { router.openDesktop(to.target ?? "local") }
                            .buttonStyle(.bordered)
                        Button(hub.t("resumeShort")) { Task { try? await hub.resolveTakeover(to.id) } }
                            .buttonStyle(.borderedProminent).tint(pal.accent)
                    }
                    .controlSize(.small)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .background(p.card)
                }
                Rectangle().fill(p.s2).frame(height: 1)
            }
        }
    }

    private func openBotDesktop() {
        let toTarget = hub.takeovers.first(where: { $0.botId == botId })?.target
            ?? bot?.desktopTarget.flatMap { $0.isEmpty ? nil : $0 }
            ?? hub.takeovers.first?.target
            ?? (hub.activeDesktopTarget.target.isEmpty ? "local" : hub.activeDesktopTarget.target)
        router.openDesktop(toTarget, botId: botId)
    }

    private var titleView: some View {
        HStack(spacing: 8) {
            BotAvatar(id: botId, size: 28, index: index, avatar: bot?.avatar, color: bot?.color, busy: bot?.isBusy ?? false)
            Text(name).font(AppFont.font(.cardTitle, weight: .bold)).lineLimit(1)
        }
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .hubNavPrincipalPill()
        .fixedSize(horizontal: !compact, vertical: false)
    }

    private var sidebarTitleView: some View {
        HStack(spacing: 8) {
            BotAvatar(id: botId, size: 24, index: index, avatar: bot?.avatar, color: bot?.color, busy: bot?.isBusy ?? false)
            Text(name)
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
                .lineLimit(1)
        }
        .fixedSize(horizontal: false, vertical: false)
    }

    @ViewBuilder
    private func thread(_ pal: (accent: Color, text: Color, soft: Color)) -> some View {
        if timelineEntries.isEmpty && bot?.isBusy != true && bot?.isCompacting != true && botQuestions.isEmpty && sendErr.isEmpty {
            emptyState(pal)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .padding(.horizontal, 24)
        } else {
            let entries = timelineEntries.filter { entry in
                if case let .message(m) = entry,
                   m.role == "assistant",
                   heldFinalMsgId == m.id,
                   departingInterim != nil {
                    return false
                }
                return true
            }
            let liveIdx = liveTurnInsertIndex(in: entries)
            let rows: [TimelineRow] = entries.enumerated().map { i, entry in
                let prevEntry = i > 0 ? entries[i - 1] : nil
                let stampVisible = showStamp(entry.createdAt, prevEntry?.createdAt)
                let switchedSide: Bool = {
                    guard !stampVisible, let prevEntry else { return false }
                    let a = entrySide(prevEntry)
                    let b = entrySide(entry)
                    return a != .neutral && b != .neutral && a != b
                }()
                return TimelineRow(entry: entry, stampVisible: stampVisible, switchedSide: switchedSide)
            }
            let splitAt = min(liveIdx, rows.count)
            let beforeRows = Array(rows[..<splitAt])
            let afterRows = Array(rows[splitAt...])

            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 6) {
                        Color.clear.frame(height: 1).id("top")
                        ForEach(beforeRows) { row in
                            timelineRowView(row, pal: pal)
                        }
                        if hasLiveTurnSection {
                            liveTurnSection
                                .id("live-turn-section")
                        }
                        ForEach(afterRows) { row in
                            timelineRowView(row, pal: pal)
                        }
                        ForEach(botApprovals) { apr in
                            ApprovalCardView(approval: apr, pal: pal)
                        }
                        ForEach(botQuestions) { q in
                            QuestionCardView(question: q, pal: pal)
                        }
                        if !sendErr.isEmpty { StatusText(text: sendErr) }
                        Color.clear
                            .frame(height: 1)
                            .id("bottom")
                            .onAppear {
                                if #unavailable(iOS 18.0, macOS 15.0) {
                                    isPinnedToBottom = true
                                }
                            }
                            .onDisappear {
                                if #unavailable(iOS 18.0, macOS 15.0) {
                                    isPinnedToBottom = false
                                }
                            }
                    }
                    .frame(maxWidth: ChatThreadMetrics.maxContentWidth)
                    .padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: inDesktopSidebar))
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity)
                }
                .defaultScrollAnchor(.bottom)
                .hubChatTopScrollEdge()
                .scrollDismissesKeyboard(.interactively)
                .hubChatScrollObserver(
                    onPinChanged: { pinned in
                        isPinnedToBottom = pinned
                    },
                    onContentHeightChanged: {
                        if isPinnedToBottom {
                            requestScrollToBottom(proxy: proxy, animated: false, force: false)
                        }
                    }
                )
                .onAppear {
                    applyPendingChatScroll(proxy: proxy)
                }
                .onDisappear {
                    scrollBottomTask?.cancel()
                    scrollBottomTask = nil
                }
                .onChange(of: router.pendingChatScroll) { _, _ in
                    applyPendingChatScroll(proxy: proxy)
                }
                .onChange(of: userSendSeq) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: true, force: true, settleAfterAnimation: true)
                }
                .onChange(of: list.count) { oldCount, newCount in
                    if let req = router.pendingChatScroll, req.botId == botId {
                        applyPendingChatScroll(proxy: proxy)
                    } else {
                        let userMsg = newCount > oldCount && list.last?.role == "user"
                        if userMsg { isPinnedToBottom = true }
                        requestScrollToBottom(proxy: proxy, animated: true, force: userMsg, settleAfterAnimation: true)
                    }
                }
                .onChange(of: list.last?.body) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: false, force: false)
                }
                .onChange(of: botApprovals.count) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: true, force: false)
                }
                .onChange(of: botQuestions.count) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: true, force: false)
                }
                .onChange(of: bot?.isBusy) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: false, force: false)
                }
                .onChange(of: bot?.isCompacting) { _, _ in
                    requestScrollToBottom(proxy: proxy, animated: true, force: false)
                }
                .onChange(of: heldFinalMsgId) { oldVal, newVal in
                    if oldVal != nil && newVal == nil {
                        requestScrollToBottom(proxy: proxy, animated: false, force: false)
                    }
                }
                .onChange(of: departingInterim?.id) { oldVal, newVal in
                    if oldVal != nil && newVal == nil {
                        requestScrollToBottom(proxy: proxy, animated: false, force: false)
                    }
                }
                .onChange(of: hub.liveTurns[botId]) { oldLive, nextLive in
                    handleLiveTurnChange(oldLive: oldLive, nextLive: nextLive, proxy: proxy)
                }
                .onChange(of: botId) { _, _ in
                    scrollBottomTask?.cancel()
                    scrollBottomTask = nil
                    isPinnedToBottom = true
                    resetDepartingInterim()
                }
            }
        }
    }

    @ViewBuilder
    private func timelineRowView(_ row: TimelineRow, pal: (accent: Color, text: Color, soft: Color)) -> some View {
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
                    let peerIdx = hub.bots.firstIndex { $0.id == peerId } ?? -1
                    let peerBot = peerIdx >= 0 ? hub.bots[peerIdx] : nil
                    let peerName = peerBot?.displayName ?? peerId
                    let peerCollab = p.botCollab(peerId, max(0, peerIdx), custom: peerBot?.color)
                    Button {
                        if !peerId.isEmpty { collabPeer = CollabTarget(id: peerId) }
                    } label: {
                        HStack(spacing: 8) {
                            BotAvatar(id: peerId, size: 16, index: peerIdx, avatar: peerBot?.avatar, color: peerBot?.color)
                            Text("\(hub.t("collabWith", ["peer": peerName])) · \(hub.t("collabCount", ["count": "\(items.count)"]))")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(peerCollab.ink)
                            Image(systemName: "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(peerCollab.ink.opacity(0.75))
                        }
                        .padding(.horizontal, 12).padding(.vertical, 7)
                        .background(peerCollab.bg, in: Capsule())
                    }
                    .buttonStyle(PressStyle())
                case let .message(m):
                    MessageBubble(msg: m, soft: pal.soft, botId: botId, inSidebar: inDesktopSidebar, onPreviewMedia: { previewMedia = $0 })
                }
            }
            .padding(.top, row.switchedSide ? 6 : 0)
        }
    }

    private var hasLiveTurnSection: Bool {
        bot?.isCompacting == true || hub.liveTurns[botId] != nil || departingInterim != nil || bot?.isBusy == true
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
        } else if hub.liveTurns[botId] != nil || (departingInterim == nil && bot?.isBusy == true) {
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
                    heldFinalMsgId = nil
                    departingInterim = nil
                }
            )
            .id(departing.id)
            .padding(.vertical, 4)
        }
    }

    private func requestScrollToBottom(
        proxy: ScrollViewProxy,
        animated: Bool,
        force: Bool,
        settleAfterAnimation: Bool = false
    ) {
        guard force || isPinnedToBottom else { return }
        scrollBottomTask?.cancel()
        scrollBottomTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, (force || isPinnedToBottom) else { return }
            if animated {
                withAnimation(.easeOut(duration: 0.18)) {
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
                if settleAfterAnimation {
                    try? await Task.sleep(for: .milliseconds(220))
                    guard !Task.isCancelled, (force || isPinnedToBottom) else { return }
                    proxy.scrollTo("bottom", anchor: .bottom)
                }
            } else {
                proxy.scrollTo("bottom", anchor: .bottom)
            }
        }
    }

    private func resetDepartingInterim() {
        cachedLiveInterim = nil
        departingInterim = nil
        heldFinalMsgId = nil
    }

    private func handleLiveTurnChange(oldLive: LiveTurn?, nextLive: LiveTurn?, proxy: ScrollViewProxy) {
        if let nextLive {
            departingInterim = nil
            heldFinalMsgId = nil
            let prevCount = cachedLiveInterim?.turnId == nextLive.turnId ? (cachedLiveInterim?.prevCount ?? list.count) : list.count
            let trimmed = (nextLive.interimText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            cachedLiveInterim = (
                turnId: nextLive.turnId,
                sessionId: nextLive.sessionId,
                turn: nextLive.turn,
                kind: nextLive.interimKind ?? "prose",
                text: trimmed,
                plan: nextLive.plan,
                lastTool: nextLive.lastTool ?? "",
                prevCount: prevCount
            )
            if oldLive?.turnId != nextLive.turnId || oldLive?.segmentSeq != nextLive.segmentSeq || oldLive?.steps?.count != nextLive.steps?.count {
                requestScrollToBottom(proxy: proxy, animated: true, force: false)
            } else if oldLive?.text != nextLive.text || oldLive?.interimText != nextLive.interimText {
                requestScrollToBottom(proxy: proxy, animated: false, force: false)
            }
            return
        }
        guard let prev = cachedLiveInterim else { return }
        if !prev.text.isEmpty && bot?.isCompacting != true {
            let newest = list.last
            var newlyArrivedAssistant = false
            if let newest, newest.role == "assistant" {
                if let t = prev.turn, t > 0, newest.turn == t,
                   (prev.sessionId ?? "").isEmpty || newest.sessionId == prev.sessionId {
                    newlyArrivedAssistant = true
                } else if list.count > prev.prevCount {
                    newlyArrivedAssistant = true
                }
            }
            heldFinalMsgId = newlyArrivedAssistant ? newest?.id : nil
            let shimmer = prev.lastTool.isEmpty
                ? hub.t("thinking")
                : hub.t("callingTool", ["tool": prev.lastTool])
            departingInterim = DepartingInterimSnapshot(
                id: "\(prev.turnId)-\(UUID().uuidString)",
                kind: prev.kind,
                text: prev.text,
                plan: prev.plan,
                shimmer: shimmer
            )
        }
        cachedLiveInterim = nil
    }

    private func applyPendingChatScroll(proxy: ScrollViewProxy) {
        guard let req = router.pendingChatScroll, req.botId == botId, !list.isEmpty else { return }
        router.pendingChatScroll = nil
        scrollBottomTask?.cancel()
        scrollBottomTask = nil
        isPinnedToBottom = (req.position != "top")
        let targetId = req.position == "top" ? "top" : "bottom"
        let anchor: UnitPoint = req.position == "top" ? .top : .bottom
        Task { @MainActor in
            await Task.yield()
            proxy.scrollTo(targetId, anchor: anchor)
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
            case "assistant", "agent_reply", "bot_in", "stage":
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
            Text(name).font(AppFont.font(.hero, weight: .bold))
            Text((bot?.description ?? "").isEmpty ? hub.t("emptyChatHint") : bot!.description!)
                .font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
    }
}
