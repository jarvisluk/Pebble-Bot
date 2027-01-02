import SwiftUI; import UniformTypeIdentifiers
struct BotListView: View {
    private struct ConnectingDelayTaskKey: Equatable { let isConnecting: Bool; let isEmpty: Bool }
    private struct GlobalSearchTaskKey: Equatable { let query: String; let connected: Bool; let supported: Bool }
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; var compact = true; @State private var query = ""; @StateObject private var dragCoordinator = BotDragCoordinator()
    @State private var confirm: ConfirmItem?
    @State private var showDelayedConnecting = false
    @State private var hapticSelectionSeq = 0; @State private var showCreateGroupAlert = false
    @State private var createGroupForBotId: String?
    @State private var renameGroupId: String?
    @State private var groupNameDraft = ""; @State private var takeoverExpanded = false; @State private var expandedTakeoverId: String? = nil; @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var globalHits: [ChatHistoryHit] = []
    @State private var globalTotal = 0
    @State private var globalHasMore = false
    @State private var globalNextBefore: String? = nil
    @State private var globalSearchPhase: ChatSearchPhase = .idle
    @State private var globalLoadingMore = false
    @State private var globalLoadMoreTask: Task<Void, Never>? = nil
    @State private var globalSearchGen = 0
    private var layout: BotListLayoutState { hub.botListLayout }; private var sortMode: BotSortMode { hub.botSortMode }; private var resolved: ResolvedBotList { hub.cachedResolvedBotList(layout: layout, sortMode: sortMode, query: query) }; private var allBotIds: [String] { hub.bots.map(\.id) }
    private var normalizedQuery: String { ChatSearchLogic.normalizedQuery(query) }
    private var searchPlaceholder: String { hub.serverSupportsGlobalSearch ? hub.t("searchBotAndMessages") : hub.t("searchBot") }
    private var showGlobalMessagesSection: Bool { !normalizedQuery.isEmpty && hub.serverSupportsGlobalSearch && hub.isConnected }
    private func go(_ route: SheetRoute) {
        if hub.isConnected {
            router.sheet = route
        } else if !hub.managedMode {
            router.sheet = .connect(scan: false)
        }
    }
    private var showConnectionBanner: Bool { hub.connState == .error || (hub.connState == .connecting && showDelayedConnecting) }; private var connectingBannerText: String { if hub.managedMode && !hub.managedStatusText.isEmpty { return hub.managedStatusText }; return hub.t("connectingHost") }; private var emptyListHint: String { if !query.isEmpty { return hub.t("noMatchedBots") }; if hub.connState == .connecting { return connectingBannerText }; if hub.connState == .error { return hub.connError.isEmpty ? hub.t("connFailed") : hub.connError }; return hub.t("noBotsYet") }; private func mutateLayout(_ work: (inout BotListLayoutState) -> Bool) { let prevPinned = hub.botListLayout.pinnedIds; var next = hub.botListLayout; guard work(&next) else { return }; withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) { hub.botListLayout = next }; if !hub.ephemeralPrefs { next.save() }; hapticSelectionSeq += 1; if next.pinnedIds != prevPinned { hub.syncPinnedBotsToServer(next.pinnedIds) } }; private func syncPinnedFromHub(_ nextPinned: [String], animated: Bool) { guard hub.botListLayout.pinnedIds != nextPinned else { return }; var next = hub.botListLayout; next.pinnedIds = nextPinned; if animated { withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) { hub.botListLayout = next } } else { hub.botListLayout = next }; if !hub.ephemeralPrefs { next.save() } }; private func togglePin(_ id: String) { mutateLayout { state in state.togglePin(id); return true } }
    private func toggleUnread(_ id: String) { hub.toggleUnread(id); hapticSelectionSeq += 1 }; private func promptCreateGroup(forBotId: String? = nil) { createGroupForBotId = forBotId; groupNameDraft = ""; showCreateGroupAlert = true }; private func commitCreateGroup() { let name = groupNameDraft; let initialBot = createGroupForBotId; createGroupForBotId = nil; groupNameDraft = ""; mutateLayout { state in state.createGroup(name: name, initialBotId: initialBot, allBotIds: allBotIds) != nil }; if sortMode != .manual { withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) { hub.botSortMode = .manual } } }; private func promptRenameGroup(_ group: BotGroup) { renameGroupId = group.id; groupNameDraft = group.name }; private func commitRenameGroup() { guard let gid = renameGroupId else { return }; let name = groupNameDraft; renameGroupId = nil; groupNameDraft = ""; mutateLayout { $0.renameGroup(id: gid, name: name) } }
    private func moveBotToGroup(_ botId: String, groupId: String?) { mutateLayout { $0.moveBotToGroup(botId: botId, groupId: groupId, allBotIds: allBotIds) }; if groupId != nil && sortMode != .manual { withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) { hub.botSortMode = .manual } } }; private func groupHasAttention(_ members: [ResolvedBotItem]) -> Bool { let attn = hub.cachedAttentionSnapshot(); for member in members { if attn.allAttentionBotIds.contains(member.id) || member.bot.isBusy || member.bot.isCompacting { return true }; let sub = subBotHeaderSummary(hub.tasks[member.id] ?? []); if sub.runningCount > 0 || sub.blockedCount > 0 { return true } }; return false }; private func groupHasUnread(_ members: [ResolvedBotItem]) -> Bool { members.contains { (hub.unread[$0.id] ?? 0) > 0 } }; private func promptDelete(_ bot: BotStatus) { confirm = ConfirmItem(title: hub.t("deleteBotTitle", ["name": bot.displayName]), message: hub.t("deleteBotDesc")) { try? await hub.deleteBot(bot.id); if router.selected == bot.id { router.closeBot() } } }
    var body: some View {
        Group {
            if compact {
                List { compactRows }.hubPlainCompactList(page: p.page)
                .refreshable {
                    if hub.isConnected { try? await hub.refreshBots() } else { await hub.reconnect() }
                }.navigationTitle("").inlineNavTitle()
                .toolbar { compactToolbar }
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 4) { botRows }.padding(.horizontal, 12).padding(.top, 4).padding(.bottom, 8)
                }.scrollDismissesKeyboard(.interactively).hubDismissKeyboardOnTap()
                .refreshable {
                    if hub.isConnected { try? await hub.refreshBots() } else { await hub.reconnect() }
                }.hubSafeAreaBar(edge: .top) { sidebarSearchSortBar }.hubSafeAreaBar(edge: .bottom) { sidebarFooterBar }.frame(minWidth: 0, maxWidth: .infinity).navigationTitle("").inlineNavTitle()
                .modifier(BotListSidebarToolbarModifier(onNewBot: { go(.createBot) }))
            }
        }.confirmAlert($confirm).sensoryFeedback(.selection, trigger: hapticSelectionSeq)
        .onAppear { syncPinnedFromHub(hub.pinnedBotIds, animated: false) }.onChange(of: hub.pinnedBotIds) { _, nextPinned in syncPinnedFromHub(nextPinned, animated: true) }
        .onDisappear { globalLoadMoreTask?.cancel(); globalLoadMoreTask = nil }
        .task(id: GlobalSearchTaskKey(query: normalizedQuery, connected: hub.isConnected, supported: hub.serverSupportsGlobalSearch)) {
            await runGlobalSearch()
        }
        .task(id: ConnectingDelayTaskKey(isConnecting: hub.connState == .connecting, isEmpty: hub.bots.isEmpty)) {
            guard hub.connState == .connecting else { showDelayedConnecting = false; return }
            let delayMs = ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: !hub.bots.isEmpty)
            try? await Task.sleep(for: .milliseconds(delayMs))
            guard !Task.isCancelled, hub.connState == .connecting else { return }
            showDelayedConnecting = true
        }
        .alert(hub.t("botGroupNew"), isPresented: $showCreateGroupAlert) {
            TextField(hub.t("botGroupNamePh"), text: $groupNameDraft)
            Button(hub.t("cancel"), role: .cancel) { createGroupForBotId = nil; groupNameDraft = "" }
            Button(hub.t("create")) { commitCreateGroup() }
        }.alert(hub.t("botGroupRename"), isPresented: Binding(get: { renameGroupId != nil }, set: { if !$0 { renameGroupId = nil; groupNameDraft = "" } })) { TextField(hub.t("botGroupNamePh"), text: $groupNameDraft); Button(hub.t("cancel"), role: .cancel) { renameGroupId = nil; groupNameDraft = "" }; Button(hub.t("save")) { commitRenameGroup() } }
    }
    private func sortedDesktopTargetsWithMeta() -> (targets: [DesktopTarget], takeoverTargets: Set<String>, selfIds: Set<String>) {
        let physical = hub.physicalDesktopTargets
        let selfHostId = hub.serverInfo?.hostId ?? ""
        var takeoverTargets = hub.cachedAttentionSnapshot().takeoverTargetIds
        for raw in Array(takeoverTargets) {
            takeoverTargets.insert(DesktopTargetHelpers.resolveBasePhysicalTarget(raw, targets: physical, selfHostId: selfHostId))
        }
        var selfIds = Set<String>(minimumCapacity: physical.count)
        for tr in physical where hub.isSelfControlDesktopTarget(tr.id) { selfIds.insert(tr.id) }
        let sorted = physical.sorted { a, b in
            let aTake = takeoverTargets.contains(a.id); let bTake = takeoverTargets.contains(b.id)
            if aTake != bTake { return aTake }
            let aSelf = selfIds.contains(a.id); let bSelf = selfIds.contains(b.id)
            if aSelf != bSelf { return !aSelf }
            return false
        }
        return (sorted, takeoverTargets, selfIds)
    }
    @ViewBuilder private var desktopTargetMenuItems: some View {
        let meta = sortedDesktopTargetsWithMeta()
        ForEach(meta.targets) { tr in
            let base = hub.desktopTargetDisplayName(tr)
            let label = meta.selfIds.contains(tr.id)
                ? "\(base) (\(hub.t("deskSelfControlTag")))"
                : base
            Button { router.openStandaloneDesktop(target: tr.id) } label: { Label(label, systemImage: meta.takeoverTargets.contains(tr.id) ? "exclamationmark.circle.fill" : "display") }
        }
        Divider()
        Button { router.openStandaloneDesktopGrid() } label: { Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2") }
    }
    @ToolbarContentBuilder
    private var compactToolbar: some ToolbarContent { ToolbarItem(placement: .hubLeading) { if hub.physicalDesktopTargets.count > 1 { Menu { desktopTargetMenuItems } label: { ZStack(alignment: .topTrailing) { Label(hub.t("remoteDesktop"), systemImage: "display").labelStyle(.iconOnly); if !hub.takeovers.isEmpty { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 2, y: -2) } } }.disabled(!hub.isConnected).accessibilityLabel(hub.t("remoteDesktop")).help(hub.t("remoteDesktopTitle")).accessibilityIdentifier("botlist.toolbar.desktop") } else { Button { router.openQuickDesktop(hub: hub) } label: { ZStack(alignment: .topTrailing) { Label(hub.t("remoteDesktop"), systemImage: "display").labelStyle(.iconOnly); if !hub.takeovers.isEmpty { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 2, y: -2) } } }.disabled(!hub.isConnected).accessibilityLabel(hub.t("remoteDesktop")).help(hub.t("remoteDesktopTitle")).accessibilityIdentifier("botlist.toolbar.desktop") } }; ToolbarItemGroup(placement: .hubTrailing) { Button { go(.createBot) } label: { Label(hub.t("newBot"), systemImage: "plus") }.disabled(hub.managedMode && !hub.isConnected).accessibilityLabel(hub.t("newBot")).help(hub.t("newBot")).accessibilityIdentifier("botlist.toolbar.newbot"); Button { router.openSettings(compact: compact) } label: { Label(hub.t("settings"), systemImage: "gearshape") }.accessibilityLabel(hub.t("settings")).help(hub.t("settings")).accessibilityIdentifier("botlist.toolbar.settings") } }
    @ViewBuilder private func statusBannerCard<Content: View>(fill: Color, isCompactList: Bool, @ViewBuilder content: () -> Content) -> some View {
        let card = content().padding(10).frame(maxWidth: .infinity, alignment: .leading).background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        if isCompactList {
            card.listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
        } else {
            card.padding(.bottom, 4)
        }
    }
    @ViewBuilder private func statusBannerRows(isCompactList: Bool, includeTakeover: Bool) -> some View {
        if showConnectionBanner { statusBannerCard(fill: hub.connState == .error ? p.pink : p.s1, isCompactList: isCompactList) { connectionBanner }.transition(.opacity) }
        if hub.showCompatBanner { statusBannerCard(fill: hub.isClientUpgradeRequired ? p.pink : p.s1, isCompactList: isCompactList) { compatBanner } }
        if hub.showUpdateBanner { statusBannerCard(fill: p.s1, isCompactList: isCompactList) { updateBanner } }
        if isCompactList && !hub.effectiveOfflinePrimaryHosts.isEmpty { statusBannerCard(fill: p.s1, isCompactList: true) { PrimaryHostOfflineBanner(embeddedInCard: true) } }
        if isCompactList && !hub.systemAlerts.isEmpty { statusBannerCard(fill: p.s1, isCompactList: true) { SystemAlertsBanner(embeddedInCard: true) } }
        if isCompactList && hub.activeTravelTimezoneChange != nil { statusBannerCard(fill: p.s1, isCompactList: true) { TravelTimezoneBanner(embeddedInCard: true) } }
        if hub.totalRoutineErrors > 0 { statusBannerCard(fill: p.pink, isCompactList: isCompactList) { routineErrorBanner } }
        if includeTakeover, let to = hub.takeovers.first { statusBannerCard(fill: p.s1, isCompactList: isCompactList) { takeoverCard(to) } }
    }
    @ViewBuilder private var compactRows: some View {
        HStack(spacing: 6) {
            HubSearchBar(text: $query, placeholder: searchPlaceholder, focusOnGlobalShortcut: true).frame(minWidth: 0, maxWidth: .infinity)
            sortMenuButton
        }.listRowInsets(EdgeInsets(top: 6, leading: 12, bottom: 8, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
        statusBannerRows(isCompactList: true, includeTakeover: true)
        let res = resolved
        if res.isSearching {
            let pinnedSet = Set(layout.pinnedIds)
            if !res.searchResults.isEmpty {
                if showGlobalMessagesSection {
                    sidebarSearchSectionHeader(title: hub.t("searchSectionBots"), count: res.searchResults.count)
                        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 2, trailing: 16)).listRowBackground(Color.clear).listRowSeparator(.hidden)
                }
                ForEach(res.searchResults) { item in compactBotRow(item, pinned: pinnedSet.contains(item.id), draggablePayload: nil, dropTarget: nil) }
            }
            if showGlobalMessagesSection {
                compactGlobalMessagesSection
            }
        } else {
            let canReorderPinned = res.pinned.count > 1
            ForEach(res.pinned) { item in compactBotRow(item, pinned: true, draggablePayload: canReorderPinned ? .pinned(item.id) : nil, dropTarget: canReorderPinned ? .pinned(item.id) : nil) }
            if res.showPinnedDivider { BotListPinnedDivider().listRowInsets(EdgeInsets(top: 0, leading: 12, bottom: 0, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden) }
            if sortMode == .recent { ForEach(res.recentUnpinned) { item in compactBotRow(item, pinned: false, draggablePayload: nil, dropTarget: nil) } } else {
                ForEach(res.manualItems) { entry in
                    switch entry { case .bot(let item): compactBotRow(item, pinned: false, draggablePayload: .bot(item.id), dropTarget: .bot(item.id)); case .group(let group, let members): compactGroupHeader(group, members: members); if !group.collapsed { if members.isEmpty { BotGroupEmptyDropRow(hint: hub.t("botGroupEmptyHint"), isDropTarget: dragCoordinator.dropTargetGroupId == group.id).onDrop(of: [UTType.text], delegate: BotListDropDelegate(target: .emptyGroup(group.id), coordinator: dragCoordinator, allBotIds: { allBotIds }, onMutate: mutateLayout)).listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden) } else { ForEach(members) { member in compactBotRow(member, pinned: false, draggablePayload: .bot(member.id), dropTarget: .bot(member.id)) } } } }
                }
            }
        }
        let searchEmpty = res.isSearching && res.searchResults.isEmpty && (!showGlobalMessagesSection || (globalHits.isEmpty && globalSearchPhase != .loading && globalSearchPhase != .idle))
        let idleEmpty = !res.isSearching && res.isEmpty && !showConnectionBanner && hub.connState != .connecting
        if searchEmpty || idleEmpty { HubEmptyState(emptyListHint, systemImage: query.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass", iconSize: .medium).frame(maxWidth: .infinity, minHeight: 240).listRowInsets(EdgeInsets(top: 12, leading: 12, bottom: 12, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden) }
    }
    @ViewBuilder private func compactBotRow(_ item: ResolvedBotItem, pinned: Bool, draggablePayload: BotDragPayload?, dropTarget: BotDropTargetKind?) -> some View {
        let bot = item.bot; let isUnread = (hub.unread[bot.id] ?? 0) > 0
        draggableRow(botRowItem(idx: item.rawIndex, bot: bot, pinned: pinned, active: false), botId: bot.id, payload: draggablePayload, dropTarget: dropTarget).listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            Button { togglePin(bot.id) } label: { Label(hub.t(pinned ? "unpinBot" : "pinBot"), systemImage: pinned ? "pin.slash" : "pin") }.tint(p.swipePinTint)
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if hub.bots.count > 1 && !bot.isPrimaryBot { Button(role: .destructive) { promptDelete(bot) } label: { Label(hub.t("delete"), systemImage: "trash") }.tint(p.danger) }
            Button { toggleUnread(bot.id) } label: { Label(hub.t(isUnread ? "markRead" : "markUnread"), systemImage: isUnread ? "envelope.open" : "envelope.badge") }.tint(p.swipeReadTint)
        }
    }
    @ViewBuilder private func compactGroupHeader(_ group: BotGroup, members: [ResolvedBotItem]) -> some View { groupHeaderView(group, members: members).listRowInsets(EdgeInsets(top: 6, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden) }
    @ViewBuilder private func groupHeaderView(_ group: BotGroup, members: [ResolvedBotItem]) -> some View {
        let payload = BotDragPayload.group(group.id)
        BotGroupHeaderRow(
            group: group,
            memberCount: members.count,
            hasAttention: group.collapsed && groupHasAttention(members),
            hasUnread: group.collapsed && groupHasUnread(members),
            isDropTarget: dragCoordinator.dropTargetGroupId == group.id,
            isDragging: dragCoordinator.draggingItem == payload,
            toggleAccessibilityLabel: hub.t(group.collapsed ? "botGroupExpand" : "botGroupCollapse"),
            onToggle: {
                mutateLayout { $0.toggleGroupCollapsed(id: group.id) }
            }
        )
        .contextMenu { groupContextMenu(group) }
        .onDrag {
            dragCoordinator.beginDrag(payload)
            return NSItemProvider(object: payload.encoded as NSString)
        }.onDrop(of: [UTType.text], delegate: BotListDropDelegate(target: .groupHeader(group.id), coordinator: dragCoordinator, allBotIds: { allBotIds }, onMutate: mutateLayout))
    }
    @ViewBuilder private func draggableRow<Content: View>(_ content: Content, botId: String, payload: BotDragPayload?, dropTarget: BotDropTargetKind?) -> some View {
        let store = hub
        content.modifier(BotRowDragDropModifier(botId: botId, payload: payload, dropTarget: dropTarget, coordinator: dragCoordinator, allBotIds: { allBotIds }, onMutate: mutateLayout, onDropComposerImage: { @MainActor dragPayload, targetId in store.moveComposerImageAttachment(payload: dragPayload, toTargetBotId: targetId) }))
    }
    @ViewBuilder private var sortMenuButton: some View {
        let sortSelection = Binding<String>(
            get: { hub.botSortMode.rawValue },
            set: { raw in
                let nextMode = BotSortMode(rawValue: raw) ?? .recent
                if hub.botSortMode != nextMode {
                    withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                        hub.botSortMode = nextMode
                    }
                }
            }
        )
        Menu {
            Picker(hub.t("sortBots"), selection: sortSelection) {
                Text(hub.t("sortByRecent")).tag(BotSortMode.recent.rawValue)
                Text(hub.t("sortManual")).tag(BotSortMode.manual.rawValue)
            }
            Divider()
            Button { promptCreateGroup() } label: { Label(hub.t("botGroupNew"), systemImage: "folder.badge.plus") }
        } label: { Label(hub.t("sortBots"), systemImage: "arrow.up.arrow.down").labelStyle(.iconOnly).foregroundStyle(.secondary).frame(width: platformMinHitTarget, height: platformMinHitTarget).contentShape(Rectangle()) }
        .buttonStyle(.plain)
        .hubBorderlessMenu().menuIndicator(.hidden).accessibilityLabel(hub.t("sortBots")).help(hub.t("sortBots"))
    }
    @ViewBuilder private var sidebarSearchSortBar: some View {
        HStack(spacing: 6) {
            HubSearchBar(text: $query, placeholder: searchPlaceholder, floatingGlass: !compact, focusOnGlobalShortcut: true).frame(minWidth: 0, maxWidth: .infinity)
            sortMenuButton
        }.padding(.horizontal, 12).padding(.top, compact ? 8 : 4).padding(.bottom, compact ? 8 : 6)
    }
    @ViewBuilder private var sidebarFooterBar: some View {
        HStack(spacing: 4) {
            if hub.physicalDesktopTargets.count > 1 {
                Menu { desktopTargetMenuItems } label: {
                    HStack(spacing: 6) {
                        ZStack(alignment: .topTrailing) {
                            Image(systemName: "display")
                            if !hub.takeovers.isEmpty { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 3, y: -3) }
                        }
                        Text(hub.t("remoteDesktop")).lineLimit(1).minimumScaleFactor(0.8)
                    }.font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(.primary).padding(.horizontal, 8).frame(minHeight: platformMinHitTarget).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .hubBorderlessMenu().menuIndicator(.hidden).disabled(!hub.isConnected).accessibilityLabel(hub.t("remoteDesktop")).help(hub.t("remoteDesktopTitle")).accessibilityIdentifier("sidebar.footer.desktop")
            } else {
                Button { router.openQuickDesktop(hub: hub) } label: {
                    HStack(spacing: 6) {
                        ZStack(alignment: .topTrailing) {
                            Image(systemName: "display")
                            if !hub.takeovers.isEmpty { Circle().fill(p.busy).frame(width: 7, height: 7).offset(x: 3, y: -3) }
                        }
                        Text(hub.t("remoteDesktop")).lineLimit(1).minimumScaleFactor(0.8)
                    }.font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(.primary).padding(.horizontal, 8).frame(minHeight: platformMinHitTarget).contentShape(Rectangle())
                }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10, fullWidth: false)).disabled(!hub.isConnected).accessibilityLabel(hub.t("remoteDesktop")).help(hub.t("remoteDesktopTitle")).accessibilityIdentifier("sidebar.footer.desktop")
            }
            Spacer(minLength: 4)
            Button { router.openSettings(compact: compact) } label: { Label(hub.t("settings"), systemImage: "gearshape").font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.8).padding(.horizontal, 8).frame(minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10, fullWidth: false)).accessibilityIdentifier("sidebar.footer.settings")
        }.padding(.horizontal, 10).padding(.vertical, compact ? 8 : 6)
    }
    @ViewBuilder private func botRowItem(idx: Int, bot: BotStatus, pinned: Bool, active: Bool) -> some View {
        Button { router.openBot(bot.id) } label: { BotRow(bot: bot, index: idx, selected: active).padding(.horizontal, 10).padding(.vertical, 10) }.buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 12)).accessibilityIdentifier("bot.row.\(bot.id)")
        .contextMenu { botContextMenu(bot, pinned: pinned) }
    }
    @ViewBuilder private var botRows: some View {
        let res = resolved
        statusBannerRows(isCompactList: false, includeTakeover: false)
        if res.isSearching {
            let pinnedSet = Set(layout.pinnedIds)
            if !res.searchResults.isEmpty {
                if showGlobalMessagesSection {
                    sidebarSearchSectionHeader(title: hub.t("searchSectionBots"), count: res.searchResults.count)
                        .padding(.horizontal, 6)
                        .padding(.top, 4)
                        .padding(.bottom, 2)
                }
                ForEach(res.searchResults) { item in
                    let pinned = pinnedSet.contains(item.id); let active = !compact && router.selected == item.id
                    draggableRow(botRowItem(idx: item.rawIndex, bot: item.bot, pinned: pinned, active: active), botId: item.bot.id, payload: nil, dropTarget: nil)
                }
            }
            if showGlobalMessagesSection {
                wideGlobalMessagesSection
            }
        } else {
            let canReorderPinned = res.pinned.count > 1
            ForEach(res.pinned) { item in
                let active = !compact && router.selected == item.id
                draggableRow(botRowItem(idx: item.rawIndex, bot: item.bot, pinned: true, active: active), botId: item.bot.id, payload: canReorderPinned ? .pinned(item.id) : nil, dropTarget: canReorderPinned ? .pinned(item.id) : nil)
            }
            if res.showPinnedDivider { BotListPinnedDivider() }
            if sortMode == .recent {
                ForEach(res.recentUnpinned) { item in
                    let active = !compact && router.selected == item.id
                    draggableRow(botRowItem(idx: item.rawIndex, bot: item.bot, pinned: false, active: active), botId: item.bot.id, payload: nil, dropTarget: nil)
                }
            } else {
                ForEach(res.manualItems) { entry in
                    switch entry {
                    case .bot(let item):
                        let active = !compact && router.selected == item.id
                        draggableRow(botRowItem(idx: item.rawIndex, bot: item.bot, pinned: false, active: active), botId: item.bot.id, payload: .bot(item.id), dropTarget: .bot(item.id))
                    case .group(let group, let members):
                        groupHeaderView(group, members: members).padding(.top, 4)
                        if !group.collapsed {
                            if members.isEmpty { BotGroupEmptyDropRow(hint: hub.t("botGroupEmptyHint"), isDropTarget: dragCoordinator.dropTargetGroupId == group.id).onDrop(of: [UTType.text], delegate: BotListDropDelegate(target: .emptyGroup(group.id), coordinator: dragCoordinator, allBotIds: { allBotIds }, onMutate: mutateLayout)) } else {
                                ForEach(members) { member in
                                    let active = !compact && router.selected == member.id
                                    draggableRow(botRowItem(idx: member.rawIndex, bot: member.bot, pinned: false, active: active), botId: member.bot.id, payload: .bot(member.id), dropTarget: .bot(member.id))
                                }
                            }
                        }
                    }
                }
            }
        }
        let searchEmpty = res.isSearching && res.searchResults.isEmpty && (!showGlobalMessagesSection || (globalHits.isEmpty && globalSearchPhase != .loading && globalSearchPhase != .idle))
        let idleEmpty = !res.isSearching && res.isEmpty && !showConnectionBanner && hub.connState != .connecting
        if searchEmpty || idleEmpty { HubEmptyState(emptyListHint, systemImage: query.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass", iconSize: .medium).frame(maxWidth: .infinity, minHeight: 200) }
    }
    private func runGlobalSearch() async {
        let q = normalizedQuery
        guard !q.isEmpty, hub.isConnected, hub.serverSupportsGlobalSearch else {
            globalSearchGen += 1
            globalLoadMoreTask?.cancel()
            globalLoadMoreTask = nil
            globalHits = []
            globalTotal = 0
            globalHasMore = false
            globalNextBefore = nil
            globalSearchPhase = .idle
            globalLoadingMore = false
            return
        }
        globalSearchGen += 1
        globalLoadMoreTask?.cancel()
        globalLoadMoreTask = nil
        globalSearchPhase = .loading
        globalLoadingMore = false
        try? await Task.sleep(for: .milliseconds(ChatSearchLogic.debounceMilliseconds))
        guard !Task.isCancelled else { return }
        do {
            let resp = try await hub.searchGlobalMessages(query: q, limit: 20, before: nil)
            guard !Task.isCancelled, normalizedQuery == q else { return }
            globalHits = resp.hits ?? []
            globalTotal = resp.total ?? globalHits.count
            globalHasMore = resp.hasMore == true && !(resp.nextBefore ?? "").isEmpty
            globalNextBefore = resp.nextBefore
            globalSearchPhase = .done
        } catch {
            guard !Task.isCancelled, normalizedQuery == q else { return }
            globalHits = []
            globalTotal = 0
            globalHasMore = false
            globalNextBefore = nil
            globalSearchPhase = .failed
        }
    }
    private func loadMoreGlobalSearch() {
        let q = normalizedQuery
        guard !q.isEmpty, !globalLoadingMore, globalHasMore, let cursor = globalNextBefore, !cursor.isEmpty else { return }
        let genAtStart = globalSearchGen
        globalLoadingMore = true
        globalLoadMoreTask?.cancel()
        globalLoadMoreTask = Task { @MainActor in
            defer {
                if globalSearchGen == genAtStart {
                    globalLoadingMore = false
                    globalLoadMoreTask = nil
                }
            }
            do {
                let resp = try await hub.searchGlobalMessages(query: q, limit: 20, before: cursor)
                guard !Task.isCancelled, globalSearchGen == genAtStart, normalizedQuery == q else { return }
                let incoming = resp.hits ?? []
                globalHits = GlobalSearchResultMerger.mergeHits(existing: globalHits, incoming: incoming)
                if let t = resp.total, t > globalTotal { globalTotal = t }
                globalHasMore = resp.hasMore == true && !(resp.nextBefore ?? "").isEmpty && !incoming.isEmpty
                globalNextBefore = resp.nextBefore
            } catch {
                // Keep existing hits on load-more failure.
            }
        }
    }
    private func openGlobalSearchHit(_ hit: ChatHistoryHit) {
        let targetBotId = (hit.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !targetBotId.isEmpty else { return }
        hubDismissKeyboard()
        router.openBotAtMessage(botId: targetBotId, messageId: hit.messageId)
    }
    @ViewBuilder private func sidebarSearchSectionHeader(title: String, count: Int?) -> some View {
        HStack(spacing: 6) {
            Text(title)
                .font(AppFont.sectionHeader)
                .foregroundStyle(p.mute)
            if let count, count > 0 {
                Text("\(count)")
                    .font(AppFont.font(.caption))
                    .monospacedDigit()
                    .foregroundStyle(p.mute)
            }
            Spacer(minLength: 4)
        }
        .accessibilityElement(children: .combine)
    }
    @ViewBuilder private var compactGlobalMessagesSection: some View {
        if globalSearchPhase == .loading && globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: nil)
                .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 2, trailing: 16)).listRowBackground(Color.clear).listRowSeparator(.hidden)
            HStack(spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                Text(hub.t("sidebarSearchLoading")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10).padding(.vertical, 8)
            .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
        } else if globalSearchPhase == .failed && globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: nil)
                .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 2, trailing: 16)).listRowBackground(Color.clear).listRowSeparator(.hidden)
            Text(hub.t("chatSearchFailed"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.danger)
                .padding(.horizontal, 10).padding(.vertical, 6)
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
        } else if !globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: globalTotal > 0 ? globalTotal : globalHits.count)
                .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 2, trailing: 16)).listRowBackground(Color.clear).listRowSeparator(.hidden)
            ForEach(globalHits) { hit in
                GlobalMessageSearchRow(hit: hit, query: query) { openGlobalSearchHit(hit) }
                    .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
            }
            if globalHasMore {
                globalSearchLoadMoreRow
                    .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12)).listRowBackground(Color.clear).listRowSeparator(.hidden)
            }
        }
    }
    @ViewBuilder private var wideGlobalMessagesSection: some View {
        if globalSearchPhase == .loading && globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: nil)
                .padding(.horizontal, 6).padding(.top, 10).padding(.bottom, 2)
            HStack(spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                Text(hub.t("sidebarSearchLoading")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10).padding(.vertical, 8)
        } else if globalSearchPhase == .failed && globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: nil)
                .padding(.horizontal, 6).padding(.top, 10).padding(.bottom, 2)
            Text(hub.t("chatSearchFailed"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.danger)
                .padding(.horizontal, 10).padding(.vertical, 6)
        } else if !globalHits.isEmpty {
            sidebarSearchSectionHeader(title: hub.t("searchSectionMessages"), count: globalTotal > 0 ? globalTotal : globalHits.count)
                .padding(.horizontal, 6).padding(.top, 10).padding(.bottom, 2)
            ForEach(globalHits) { hit in
                GlobalMessageSearchRow(hit: hit, query: query) { openGlobalSearchHit(hit) }
            }
            if globalHasMore {
                globalSearchLoadMoreRow
            }
        }
    }
    @ViewBuilder private var globalSearchLoadMoreRow: some View {
        Button { loadMoreGlobalSearch() } label: {
            HStack(spacing: 6) {
                if globalLoadingMore {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                }
                Text(hub.t("searchLoadMore"))
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text2)
            }
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 32)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 10))
        .disabled(globalLoadingMore)
        .accessibilityIdentifier("sidebar.search.loadMore")
    }
    @ViewBuilder private func botContextMenu(_ bot: BotStatus, pinned: Bool) -> some View {
        let isUnread = (hub.unread[bot.id] ?? 0) > 0; let currentGroupId = layout.groupId(for: bot.id)
        Button { togglePin(bot.id) } label: { Label(hub.t(pinned ? "unpinBot" : "pinBot"), systemImage: pinned ? "pin.slash" : "pin") }
        Button { toggleUnread(bot.id) } label: { Label(hub.t(isUnread ? "markRead" : "markUnread"), systemImage: isUnread ? "envelope.open" : "envelope.badge") }
        Menu {
            ForEach(layout.groups) { group in
                Button { moveBotToGroup(bot.id, groupId: group.id) } label: {
                    if currentGroupId == group.id && !pinned { Label(group.name, systemImage: "checkmark") } else { Text(group.name) }
                }
            }
            if currentGroupId != nil { if !layout.groups.isEmpty { Divider() }; Button { moveBotToGroup(bot.id, groupId: nil) } label: { Label(hub.t("botGroupRemoveFrom"), systemImage: "folder.badge.minus") } }
            if !layout.groups.isEmpty || currentGroupId != nil { Divider() }
            Button { promptCreateGroup(forBotId: bot.id) } label: { Label(hub.t("botGroupNew"), systemImage: "folder.badge.plus") }
        } label: { Label(hub.t("botGroupMoveTo"), systemImage: "folder") }
        if hub.bots.count > 1 && !bot.isPrimaryBot { Divider(); Button(role: .destructive) { promptDelete(bot) } label: { Label(hub.t("delete"), systemImage: "trash") } }
    }
    @ViewBuilder private func groupContextMenu(_ group: BotGroup) -> some View {
        Button { promptRenameGroup(group) } label: { Label(hub.t("botGroupRename"), systemImage: "pencil") }
        Button {
            mutateLayout { $0.dissolveGroup(id: group.id) }
        } label: { Label(hub.t("botGroupDissolve"), systemImage: "folder.badge.minus") }
    }
    @ViewBuilder private var connectionBanner: some View {
        let isErr = hub.connState == .error
        HubAdaptiveBannerRow {
            HStack(alignment: .center, spacing: 8) {
                if !isErr {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                }
                Text(isErr ? (hub.connError.isEmpty ? hub.t("connFailed") : hub.connError) : connectingBannerText).font(AppFont.font(.secondary, weight: isErr ? .medium : .regular)).foregroundStyle(isErr ? p.pinkInk : p.text2).lineLimit(3)
            }
        } actions: {
            connectionBannerButtons(isErr: isErr)
        }.padding(.vertical, 2).accessibilityIdentifier("botlist.connection_banner")
    }
    @ViewBuilder private func connectionBannerButtons(isErr: Bool) -> some View {
        if isErr {
            Button(hub.t("retry")) {
                Task { await hub.reconnect() }
            }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
            .controlSize(platformControlSize)
        }
        if platformSupportsEmbeddedTailscale && !hub.managedMode && !hub.tsBound && hub.mobileTailscale?.state != "running" {
            Button(hub.t("tsSlowShortcutBtn")) {
                router.openSettingsTab(.local, compact: compact)
            }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .accessibilityIdentifier("botlist.ts_shortcut")
        }
        Button(hub.managedMode ? hub.t("macSwitchMode") : hub.t("switchHost")) {
            if hub.managedMode { Task { await hub.onManagedSwitchMode?() } } else {
                router.sheet = .connect(scan: false)
            }
        }.buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }
    private var compatBanner: some View {
        let action = hub.clientUpdateAction
        return HubAdaptiveBannerRow {
            Text(hub.compatBannerText).font(AppFont.font(.secondary)).foregroundStyle(hub.isClientUpgradeRequired ? p.pinkInk : p.text2).lineLimit(3)
        } actions: {
            if let action {
                Button(hub.t(action.buttonKey)) { openExternalURL(action.url) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                .controlSize(platformControlSize)
            }
            if !hub.isClientUpgradeRequired {
                Button(hub.t("dismiss")) { hub.dismissCompatBanner() }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        }.padding(.vertical, 2).accessibilityIdentifier("botlist.compat_banner")
    }
    private var updateBanner: some View {
        let latest = hub.updateStatus?.latest; let ver = (latest?.tag.isEmpty == false ? latest?.tag : nil) ?? "v\(latest?.version ?? "")"
        return HubAdaptiveBannerRow {
            Text(hub.t("updateBannerText", ["version": ver])).font(AppFont.font(.secondary)).foregroundStyle(p.text2).lineLimit(3)
        } actions: {
            updateBannerButtons(latest)
        }.padding(.vertical, 2)
    }
    @ViewBuilder private func updateBannerButtons(_ latest: UpdateReleaseInfo?) -> some View {
        if let rawURL = latest?.url, let u = validatedExternalWebURL(rawURL) {
            Button(hub.t("updateBannerView")) { openExternalURL(u) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
            .controlSize(platformControlSize)
        }
        Button(hub.t("dismiss")) { hub.dismissUpdateBanner() }.buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }
    private var routineErrorBanner: some View {
        HubAdaptiveBannerRow {
            Text(hub.t("rtBannerErrors", ["n": hub.totalRoutineErrors])).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.pinkInk).lineLimit(3)
        } actions: {
            Button(hub.t("updateBannerView")) { router.openSettingsTab(.routines, compact: compact) }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }.padding(.vertical, 2).accessibilityIdentifier("botlist.routine_errors_banner")
    }
    private func takeoverCard(_ to: TakeoverRequest) -> some View {
        let matchedTask = to.taskId.flatMap { tid in to.botId.flatMap { hub.task(for: tid, botId: $0) } }
        let resolvedTarget = StageStateOps.resolveTakeoverTarget(takeover: to, task: matchedTask)
        let deviceLabel = StageStateOps.resolveTakeoverDeviceName(takeover: to, task: matchedTask, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
        let botLabel = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let titleParts = [
            hub.t("takeoverTitle"),
            deviceLabel.isEmpty ? nil : deviceLabel,
            botLabel.isEmpty ? nil : botLabel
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
        return HubAdaptiveBannerRow {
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
                    .help(reason.isEmpty ? title : reason)
            }
        } actions: {
            Button(hub.t("cancel")) {
                takeoverExpanded = false
                expandedTakeoverId = nil
                Task { try? await hub.cancelTakeover(to.id) }
            }.buttonStyle(.bordered).tint(p.text2)
                .controlSize(platformControlSize)
            Button(hub.t("resumeShort")) { Task { try? await hub.resolveTakeover(to.id) } }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
            Button(hub.t("subBotHandleAction")) { router.openDesktop(resolvedTarget, botId: to.botId) }.buttonStyle(.borderedProminent).tint(p.busy).hubProminentForeground(activeForeground: p.onBusy)
                .controlSize(platformControlSize)
        }.padding(.vertical, 2)
    }
}
struct BotRow: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; var bot: BotStatus; var index: Int; var selected = false; @State private var selectBounce = 0
    var body: some View {
        let lastMsg = hub.last[bot.id]; let unread = hub.unread[bot.id] ?? 0; let attn = hub.cachedAttentionSnapshot()
        let botTasks = hub.tasks[bot.id] ?? []
        let subSummary = subBotHeaderSummary(botTasks)
        let subBotBusyCount = subSummary.runningCount + subSummary.blockedCount
        let subBotWaiting = subSummary.blockedCount > 0
        let parentWaiting = attn.takeoverBotIds.contains(bot.id) || attn.secretBotIds.contains(bot.id) || attn.approvalBotIds.contains(bot.id) || attn.questionBotIds.contains(bot.id)
        let parentWorking = bot.isBusy || bot.isCompacting
        let liveCh = hub.botLiveChannel(bot.id)
        let activeTool = liveCh.activeTool.isEmpty ? (bot.liveTurn?.lastTool ?? "") : liveCh.activeTool
        let avatarMood: PebbleMood? = {
            if parentWaiting || subBotWaiting { return .wait }
            if bot.isCompacting { return .think }
            if bot.isBusy { return pebbleMoodFor(tool: activeTool, interimKind: liveCh.liveInterimKind, waiting: false) }
            return nil
        }()
        let (sub, subColor): (String, Color) = {
            if attn.takeoverBotIds.contains(bot.id) { return (hub.t("takeoverWaitingBadge"), p.busyInk) }
            if attn.secretBotIds.contains(bot.id) { return (hub.t("secretWaitingBadge"), p.busyInk) }
            if attn.approvalBotIds.contains(bot.id) { return (hub.t("approvalWaitingBadge"), p.busyInk) }
            if attn.questionBotIds.contains(bot.id) { return (hub.t("questionWaitingBadge"), p.busyInk) }
            if subBotWaiting {
                if subSummary.blockedCount == 1, let first = subSummary.firstBlocked {
                    return ("\(subBotLabel(first)) · \(hub.t("subBotBlockedCount", ["n": "1"]))", p.busyInk)
                }
                return (hub.t("subBotBlockedCount", ["n": "\(subSummary.blockedCount)"]), p.busyInk)
            }
            if parentWorking {
                let base = bot.isCompacting ? hub.t("ctxCompactingStatus") : (!activeTool.isEmpty ? hub.t("callingTool", ["tool": activeTool]) : hub.t("processing"))
                let full = subSummary.runningCount > 0 ? "\(base) · \(hub.t("subBotRunningCount", ["n": "\(subSummary.runningCount)"]))" : base
                return (full, p.busyInk)
            }
            if subSummary.runningCount > 0 {
                if subSummary.runningCount == 1, let first = subSummary.firstRunning {
                    let subTool = hub.taskLiveChannel(first.id).activeTool
                    return (subTool.isEmpty ? "\(subBotLabel(first)) · \(hub.t("processing"))" : "\(subBotLabel(first)) · \(subTool)", p.busyInk)
                }
                return (hub.t("subBotRunningCount", ["n": "\(subSummary.runningCount)"]), p.busyInk)
            }
            if bot.failingRoutineCount > 0 { return (hub.t("rtBannerErrors", ["n": bot.failingRoutineCount]), p.danger) }
            let pendingWakeupsCount = hub.pendingWakeups(targetKind: "bot", targetId: bot.id).count
            if pendingWakeupsCount > 0 { return (hub.t("wakeupSidebarPending", ["n": pendingWakeupsCount]), p.mute) }
            if let m = lastMsg { return (hub.cachedBotRowPreview(for: m), p.text2) }
            return (bot.description ?? bot.harness ?? "", p.mute)
        }()
        HStack(spacing: 12) {
            BotAvatar(id: bot.id, size: 40, index: index, avatar: bot.avatar, color: bot.color, busy: parentWorking, mood: avatarMood, subBotBusyCount: subBotBusyCount, subBotWaiting: subBotWaiting, bounceTrigger: selectBounce, isFocused: selected)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 5) {
                    Text(bot.displayName).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                    if !bot.trimmedTag.isEmpty { BotTagBadge(tag: bot.trimmedTag, onSelected: selected) }
                    Spacer(minLength: 4)
                    Text(fastFormatShortTime(lastMsg?.createdAt)).font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute).lineLimit(1).fixedSize(horizontal: true, vertical: false)
                }
                HStack(spacing: 6) {
                    Text(sub).font(AppFont.font(.secondary)).foregroundStyle(subColor).lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    Spacer(minLength: 4)
                    if unread > 0 {
                        let badgeText = unread > 99 ? "99+" : "\(unread)"
                        Text(badgeText)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .monospacedDigit()
                            .foregroundStyle(Color.white)
                            .lineLimit(1)
                            .padding(.horizontal, unread > 9 ? 5 : 4)
                            .frame(minWidth: 18, minHeight: 18)
                            .background(Capsule().fill(p.danger))
                            .accessibilityLabel("\(hub.t("unreadMessages")), \(unread)")
                    }
                }
            }
        }.frame(minHeight: platformIsTouch ? platformMinHitTarget : 0).hubHoverEffect().onChange(of: selected) { _, isSelected in
            if isSelected { selectBounce += 1 }
        }
    }
}

private struct GlobalMessageSearchRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let hit: ChatHistoryHit
    let query: String
    let onTap: () -> Void

    var body: some View {
        let targetBotId = (hit.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let botIdx = hub.botIndex(for: targetBotId) ?? -1
        let bot = botIdx >= 0 ? hub.bots[botIdx] : nil
        let botName = bot?.displayName ?? targetBotId
        let senderSuffix: String? = {
            switch ChatSearchLogic.sender(role: hit.role, from: hit.from, to: hit.to) {
            case .you: return hub.t("chatSearchYou")
            case .peer(let pid): return hub.bot(for: pid)?.displayName ?? pid
            case .bot: return nil
            }
        }()
        let timeStr = fastFormatShortTime(hit.createdAt)
        Button(action: onTap) {
            HStack(alignment: .top, spacing: 10) {
                BotAvatar(id: targetBotId, size: 28, index: botIdx, avatar: bot?.avatar, color: bot?.color)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline, spacing: 4) {
                        Text(botName)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        if let senderSuffix, !senderSuffix.isEmpty {
                            Text("· \(senderSuffix)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 4)
                        if !timeStr.isEmpty {
                            Text(timeStr)
                                .font(AppFont.font(.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                        }
                    }
                    Text(highlightedExcerpt(hit.excerpt ?? ""))
                        .font(AppFont.font(.secondary))
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 12))
        .accessibilityIdentifier("sidebar.search.messageHit")
    }

    private func highlightedExcerpt(_ text: String) -> AttributedString {
        var out = AttributedString()
        for seg in ChatSearchLogic.highlightSegments(text, query: query) {
            var part = AttributedString(seg.text)
            if seg.hit {
                part.font = AppFont.font(.secondary, weight: .bold)
                part.foregroundColor = p.text
            } else {
                part.foregroundColor = p.text2
            }
            out += part
        }
        return out
    }
}

private struct BotListSidebarToolbarModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let onNewBot: () -> Void
    func body(content: Content) -> some View {
        content.toolbar {
            if !router.inSettings {
                ToolbarItem(placement: .hubSidebarTrailing) {
                    Button(action: onNewBot) { Label(hub.t("newBot"), systemImage: "plus") }
                        .disabled(hub.managedMode && !hub.isConnected)
                        .accessibilityLabel(hub.t("newBot"))
                        .help(hub.t("newBot"))
                        .accessibilityIdentifier("sidebar.toolbar.newbot")
                }
            }
        }
    }
}
