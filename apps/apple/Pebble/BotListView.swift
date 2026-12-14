import SwiftUI
import UniformTypeIdentifiers

struct BotListView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var compact = true

    @State private var query = ""
    @AppStorage("bothub_bot_sort_mode") private var sortModeRaw = BotSortMode.recent.rawValue
    @State private var layout = BotListLayoutState.load()
    @StateObject private var dragCoordinator = BotDragCoordinator()
    @State private var confirm: ConfirmItem?
    @State private var hapticSelectionSeq = 0
    @State private var showCreateGroupAlert = false
    @State private var createGroupForBotId: String?
    @State private var renameGroupId: String?
    @State private var groupNameDraft = ""
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    private var sortMode: BotSortMode {
        BotSortMode(rawValue: sortModeRaw) ?? .recent
    }

    private var lastTimestamps: [String: String] {
        var out: [String: String] = [:]
        out.reserveCapacity(hub.last.count)
        for (k, v) in hub.last {
            out[k] = v.createdAt
        }
        return out
    }

    private var resolved: ResolvedBotList {
        layout.resolve(bots: hub.bots, lastTimestamps: lastTimestamps, sortMode: sortMode, query: query)
    }

    private var allBotIds: [String] {
        hub.bots.map(\.id)
    }

    private func go(_ route: SheetRoute) {
        if hub.isConnected {
            router.sheet = route
        } else if !hub.managedMode {
            router.sheet = .connect(scan: false)
        }
    }

    private var showConnectionBanner: Bool {
        hub.connState == .connecting || hub.connState == .error
    }

    private var connectingBannerText: String {
        if hub.managedMode && !hub.managedStatusText.isEmpty {
            return hub.managedStatusText
        }
        return hub.t("connectingHost")
    }

    private var emptyListHint: String {
        if !query.isEmpty { return hub.t("noMatchedBots") }
        if hub.connState == .connecting { return connectingBannerText }
        if hub.connState == .error { return hub.connError.isEmpty ? hub.t("connFailed") : hub.connError }
        return hub.t("noBotsYet")
    }

    private func mutateLayout(_ work: (inout BotListLayoutState) -> Bool) {
        var next = layout
        guard work(&next) else { return }
        withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
            layout = next
        }
        layout.save()
        hapticSelectionSeq += 1
    }

    private func togglePin(_ id: String) {
        mutateLayout { state in
            state.togglePin(id)
            return true
        }
    }

    private func toggleUnread(_ id: String) {
        hub.toggleUnread(id)
        hapticSelectionSeq += 1
    }

    private func promptCreateGroup(forBotId: String? = nil) {
        createGroupForBotId = forBotId
        groupNameDraft = ""
        showCreateGroupAlert = true
    }

    private func commitCreateGroup() {
        let name = groupNameDraft
        let initialBot = createGroupForBotId
        createGroupForBotId = nil
        groupNameDraft = ""
        mutateLayout { state in
            state.createGroup(name: name, initialBotId: initialBot, allBotIds: allBotIds) != nil
        }
        if sortMode != .manual {
            withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                sortModeRaw = BotSortMode.manual.rawValue
            }
        }
    }

    private func promptRenameGroup(_ group: BotGroup) {
        renameGroupId = group.id
        groupNameDraft = group.name
    }

    private func commitRenameGroup() {
        guard let gid = renameGroupId else { return }
        let name = groupNameDraft
        renameGroupId = nil
        groupNameDraft = ""
        mutateLayout { $0.renameGroup(id: gid, name: name) }
    }

    private func moveBotToGroup(_ botId: String, groupId: String?) {
        mutateLayout { $0.moveBotToGroup(botId: botId, groupId: groupId, allBotIds: allBotIds) }
        if groupId != nil && sortMode != .manual {
            withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                sortModeRaw = BotSortMode.manual.rawValue
            }
        }
    }

    private func groupHasAttention(_ members: [ResolvedBotItem]) -> Bool {
        let ids = Set(members.map(\.id))
        if hub.takeovers.contains(where: { ids.contains($0.botId ?? "") }) { return true }
        if hub.secrets.contains(where: { ids.contains($0.botId) }) { return true }
        if hub.approvals.contains(where: { ids.contains($0.botId) }) { return true }
        if hub.questions.contains(where: { ids.contains($0.botId) }) { return true }
        return members.contains(where: { $0.bot.isBusy || $0.bot.isCompacting })
    }

    private func groupHasUnread(_ members: [ResolvedBotItem]) -> Bool {
        members.contains { (hub.unread[$0.id] ?? 0) > 0 }
    }

    private func promptDelete(_ bot: BotStatus) {
        confirm = ConfirmItem(title: hub.t("deleteBotTitle", ["name": bot.displayName]), message: hub.t("deleteBotDesc")) {
            try? await hub.deleteBot(bot.id)
            if router.selected == bot.id { router.closeBot() }
        }
    }

    var body: some View {
        Group {
            if compact {
                List {
                    compactRows
                }
                .hubPlainCompactList(page: p.page)
                .refreshable {
                    if hub.isConnected { try? await hub.refreshBots() } else { await hub.reconnect() }
                }
                .navigationTitle("")
                .inlineNavTitle()
                .toolbar { compactToolbar }
                .navigationDestination(isPresented: Binding(
                    get: { compact && router.inSettings },
                    set: { if !$0 { router.leaveSettings() } }
                )) {
                    SettingsSidebarView(compact: true)
                }
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 4) {
                        botRows
                    }
                    .padding(.horizontal, 12)
                    .padding(.top, 4)
                    .padding(.bottom, 8)
                }
                .scrollDismissesKeyboard(.interactively)
                .hubDismissKeyboardOnTap()
                .refreshable {
                    if hub.isConnected { try? await hub.refreshBots() } else { await hub.reconnect() }
                }
                .hubSafeAreaBar(edge: .top) { sidebarSearchSortBar }
                .hubSafeAreaBar(edge: .bottom) { sidebarFooterBar }
                .frame(minWidth: 0, maxWidth: .infinity)
                .navigationTitle("")
                .inlineNavTitle()
                .toolbar { sidebarToolbar }
            }
        }
        .confirmAlert($confirm)
        .sensoryFeedback(.selection, trigger: hapticSelectionSeq)
        .alert(hub.t("botGroupNew"), isPresented: $showCreateGroupAlert) {
            TextField(hub.t("botGroupNamePh"), text: $groupNameDraft)
            Button(hub.t("cancel"), role: .cancel) {
                createGroupForBotId = nil
                groupNameDraft = ""
            }
            Button(hub.t("create")) { commitCreateGroup() }
        }
        .alert(
            hub.t("botGroupRename"),
            isPresented: Binding(
                get: { renameGroupId != nil },
                set: { if !$0 { renameGroupId = nil; groupNameDraft = "" } }
            )
        ) {
            TextField(hub.t("botGroupNamePh"), text: $groupNameDraft)
            Button(hub.t("cancel"), role: .cancel) {
                renameGroupId = nil
                groupNameDraft = ""
            }
            Button(hub.t("save")) { commitRenameGroup() }
        }
    }

    @ToolbarContentBuilder
    private var sidebarToolbar: some ToolbarContent {
        ToolbarItem(placement: .hubSidebarTrailing) {
            Button { go(.createBot) } label: {
                Label(hub.t("newBot"), systemImage: "plus")
            }
            .disabled(hub.managedMode && !hub.isConnected)
            .accessibilityLabel(hub.t("newBot"))
            .help(hub.t("newBot"))
            .accessibilityIdentifier("sidebar.toolbar.newbot")
        }
    }

    private var sortedDesktopTargets: [DesktopTarget] {
        let takeoverTargets = Set(hub.takeovers.compactMap { to -> String? in
            let t = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? "local" : t
        })
        var selfIds: Set<String> = []
        selfIds.reserveCapacity(hub.desktopTargets.count)
        for tr in hub.desktopTargets where hub.isSelfControlDesktopTarget(tr.id) {
            selfIds.insert(tr.id)
        }
        return hub.desktopTargets.sorted { a, b in
            let aTake = takeoverTargets.contains(a.id)
            let bTake = takeoverTargets.contains(b.id)
            if aTake != bTake { return aTake }
            let aSelf = selfIds.contains(a.id)
            let bSelf = selfIds.contains(b.id)
            if aSelf != bSelf { return !aSelf }
            return false
        }
    }

    @ViewBuilder
    private var desktopTargetMenuItems: some View {
        let takeoverTargets = Set(hub.takeovers.compactMap { to -> String? in
            let t = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? "local" : t
        })
        let targets = sortedDesktopTargets
        let selfIds = Set(targets.compactMap { hub.isSelfControlDesktopTarget($0.id) ? $0.id : nil })
        ForEach(targets) { tr in
            let base = hub.desktopTargetDisplayName(tr)
            let label = selfIds.contains(tr.id)
                ? "\(base) (\(hub.t("deskSelfControlTag")))"
                : base
            Button {
                router.openStandaloneDesktop(target: tr.id)
            } label: {
                Label(
                    label,
                    systemImage: takeoverTargets.contains(tr.id) ? "exclamationmark.circle.fill" : "display"
                )
            }
        }
        Divider()
        Button {
            router.openStandaloneDesktopGrid()
        } label: {
            Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2")
        }
    }

    @ToolbarContentBuilder
    private var compactToolbar: some ToolbarContent {
        ToolbarItem(placement: .hubLeading) {
            if hub.desktopTargets.count > 1 {
                Menu {
                    desktopTargetMenuItems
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
                .disabled(!hub.isConnected)
                .accessibilityLabel(hub.t("remoteDesktop"))
                .help(hub.t("remoteDesktopTitle"))
                .accessibilityIdentifier("botlist.toolbar.desktop")
            } else {
                Button { router.openQuickDesktop(hub: hub) } label: {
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
                .disabled(!hub.isConnected)
                .accessibilityLabel(hub.t("remoteDesktop"))
                .help(hub.t("remoteDesktopTitle"))
                .accessibilityIdentifier("botlist.toolbar.desktop")
            }
        }
        ToolbarItemGroup(placement: .hubTrailing) {
            Button { go(.createBot) } label: {
                Label(hub.t("newBot"), systemImage: "plus")
            }
            .disabled(hub.managedMode && !hub.isConnected)
            .accessibilityLabel(hub.t("newBot"))
            .help(hub.t("newBot"))
            .accessibilityIdentifier("botlist.toolbar.newbot")
            Button { router.openSettings(compact: compact) } label: {
                Label(hub.t("settings"), systemImage: "gearshape")
            }
            .accessibilityLabel(hub.t("settings"))
            .help(hub.t("settings"))
            .accessibilityIdentifier("botlist.toolbar.settings")
        }
    }

    @ViewBuilder
    private var compactRows: some View {
        HStack(spacing: 6) {
            HubSearchBar(text: $query, placeholder: hub.t("searchBot"), focusOnGlobalShortcut: true)
                .frame(minWidth: 0, maxWidth: .infinity)
            sortMenuButton
        }
        .listRowInsets(EdgeInsets(top: 6, leading: 12, bottom: 8, trailing: 12))
        .listRowBackground(Color.clear)
        .listRowSeparator(.hidden)

        if showConnectionBanner {
            connectionBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    hub.connState == .error ? p.pink : p.s1,
                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                )
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }
        if hub.showCompatBanner {
            compatBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    hub.isClientUpgradeRequired ? p.pink : p.s1,
                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                )
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }
        if hub.showUpdateBanner {
            updateBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }
        if hub.totalRoutineErrors > 0 {
            routineErrorBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }
        if let to = hub.takeovers.first {
            takeoverCard(to)
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 6, trailing: 12))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
        }

        let res = resolved
        if res.isSearching {
            ForEach(res.searchResults) { item in
                compactBotRow(item, pinned: layout.pinnedIds.contains(item.id), draggablePayload: nil, dropTarget: nil)
            }
        } else {
            let canReorderPinned = res.pinned.count > 1
            ForEach(res.pinned) { item in
                compactBotRow(
                    item,
                    pinned: true,
                    draggablePayload: canReorderPinned ? .pinned(item.id) : nil,
                    dropTarget: canReorderPinned ? .pinned(item.id) : nil
                )
            }
            if res.showPinnedDivider {
                BotListPinnedDivider()
                    .listRowInsets(EdgeInsets(top: 0, leading: 12, bottom: 0, trailing: 12))
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
            }
            if sortMode == .recent {
                ForEach(res.recentUnpinned) { item in
                    compactBotRow(item, pinned: false, draggablePayload: nil, dropTarget: nil)
                }
            } else {
                ForEach(res.manualItems) { entry in
                    switch entry {
                    case .bot(let item):
                        compactBotRow(item, pinned: false, draggablePayload: .bot(item.id), dropTarget: .bot(item.id))
                    case .group(let group, let members):
                        compactGroupHeader(group, members: members)
                        if !group.collapsed {
                            if members.isEmpty {
                                BotGroupEmptyDropRow(
                                    hint: hub.t("botGroupEmptyHint"),
                                    isDropTarget: dragCoordinator.dropTargetGroupId == group.id
                                )
                                .onDrop(
                                    of: [UTType.text],
                                    delegate: BotListDropDelegate(
                                        target: .emptyGroup(group.id),
                                        coordinator: dragCoordinator,
                                        allBotIds: { allBotIds },
                                        onMutate: mutateLayout
                                    )
                                )
                                .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12))
                                .listRowBackground(Color.clear)
                                .listRowSeparator(.hidden)
                            } else {
                                ForEach(members) { member in
                                    compactBotRow(member, pinned: false, draggablePayload: .bot(member.id), dropTarget: .bot(member.id))
                                }
                            }
                        }
                    }
                }
            }
        }

        if res.isEmpty && (!query.isEmpty || !showConnectionBanner) {
            ContentUnavailableView(
                emptyListHint,
                systemImage: query.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass"
            )
            .frame(maxWidth: .infinity, minHeight: 240)
            .listRowInsets(EdgeInsets(top: 12, leading: 12, bottom: 12, trailing: 12))
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
        }
    }

    @ViewBuilder
    private func compactBotRow(
        _ item: ResolvedBotItem,
        pinned: Bool,
        draggablePayload: BotDragPayload?,
        dropTarget: BotDropTargetKind?
    ) -> some View {
        let bot = item.bot
        let isUnread = (hub.unread[bot.id] ?? 0) > 0
        draggableRow(
            botRowItem(idx: item.rawIndex, bot: bot, pinned: pinned, active: false),
            payload: draggablePayload,
            dropTarget: dropTarget
        )
        .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12))
        .listRowBackground(Color.clear)
        .listRowSeparator(.hidden)
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            Button {
                togglePin(bot.id)
            } label: {
                Label(hub.t(pinned ? "unpinBot" : "pinBot"), systemImage: pinned ? "pin.slash" : "pin")
            }
            .tint(p.swipePinTint)

            Button {
                toggleUnread(bot.id)
            } label: {
                Label(hub.t(isUnread ? "markRead" : "markUnread"), systemImage: isUnread ? "envelope.open" : "envelope.badge")
            }
            .tint(p.danger)
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            if hub.bots.count > 1 && !bot.isPrimaryBot {
                Button(role: .destructive) {
                    promptDelete(bot)
                } label: {
                    Label(hub.t("delete"), systemImage: "trash")
                }
            }
        }
    }

    @ViewBuilder
    private func compactGroupHeader(_ group: BotGroup, members: [ResolvedBotItem]) -> some View {
        groupHeaderView(group, members: members)
            .listRowInsets(EdgeInsets(top: 6, leading: 12, bottom: 2, trailing: 12))
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
    }

    @ViewBuilder
    private func groupHeaderView(_ group: BotGroup, members: [ResolvedBotItem]) -> some View {
        let payload = BotDragPayload.group(group.id)
        BotGroupHeaderRow(
            group: group,
            memberCount: members.count,
            hasAttention: groupHasAttention(members),
            hasUnread: groupHasUnread(members),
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
        }
        .onDrop(
            of: [UTType.text],
            delegate: BotListDropDelegate(
                target: .groupHeader(group.id),
                coordinator: dragCoordinator,
                allBotIds: { allBotIds },
                onMutate: mutateLayout
            )
        )
    }

    @ViewBuilder
    private func draggableRow<Content: View>(
        _ content: Content,
        payload: BotDragPayload?,
        dropTarget: BotDropTargetKind?
    ) -> some View {
        let isDragging = payload != nil && dragCoordinator.draggingItem == payload
        if let payload, let dropTarget {
            content
                .opacity(isDragging ? 0.38 : 1)
                .scaleEffect(isDragging ? 0.985 : 1)
                .animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDragging)
                .onDrag {
                    dragCoordinator.beginDrag(payload)
                    return NSItemProvider(object: payload.encoded as NSString)
                }
                .onDrop(
                    of: [UTType.text],
                    delegate: BotListDropDelegate(
                        target: dropTarget,
                        coordinator: dragCoordinator,
                        allBotIds: { allBotIds },
                        onMutate: mutateLayout
                    )
                )
        } else {
            content
        }
    }

    @ViewBuilder
    private var sortMenuButton: some View {
        Menu {
            Picker(hub.t("sortBots"), selection: $sortModeRaw) {
                Text(hub.t("sortByRecent")).tag(BotSortMode.recent.rawValue)
                Text(hub.t("sortManual")).tag(BotSortMode.manual.rawValue)
            }
            Divider()
            Button {
                promptCreateGroup()
            } label: {
                Label(hub.t("botGroupNew"), systemImage: "folder.badge.plus")
            }
        } label: {
            Label(hub.t("sortBots"), systemImage: "arrow.up.arrow.down")
                .labelStyle(.iconOnly)
                .foregroundStyle(.secondary)
                .frame(width: platformMinHitTarget, height: platformMinHitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hubBorderlessMenu()
        .menuIndicator(.hidden)
        .accessibilityLabel(hub.t("sortBots"))
        .help(hub.t("sortBots"))
    }

    @ViewBuilder
    private var sidebarSearchSortBar: some View {
        HStack(spacing: 6) {
            HubSearchBar(
                text: $query,
                placeholder: hub.t("searchBot"),
                floatingGlass: !compact,
                focusOnGlobalShortcut: true
            )
            .frame(minWidth: 0, maxWidth: .infinity)
            sortMenuButton
        }
        .padding(.horizontal, 12)
        .padding(.top, compact ? 8 : 4)
        .padding(.bottom, compact ? 8 : 6)
    }

    @ViewBuilder
    private var sidebarFooterBar: some View {
        HStack(spacing: 4) {
            if hub.desktopTargets.count > 1 {
                Menu {
                    desktopTargetMenuItems
                } label: {
                    HStack(spacing: 6) {
                        ZStack(alignment: .topTrailing) {
                            Image(systemName: "display")
                            if !hub.takeovers.isEmpty {
                                Circle()
                                    .fill(p.busy)
                                    .frame(width: 7, height: 7)
                                    .offset(x: 3, y: -3)
                            }
                        }
                        Text(hub.t("remoteDesktop"))
                            .lineLimit(1)
                    }
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(.primary)
                    .padding(.horizontal, 8)
                    .frame(minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .hubBorderlessMenu()
                .menuIndicator(.hidden)
                .disabled(!hub.isConnected)
                .accessibilityLabel(hub.t("remoteDesktop"))
                .help(hub.t("remoteDesktopTitle"))
                .accessibilityIdentifier("sidebar.footer.desktop")
            } else {
                Button { router.openQuickDesktop(hub: hub) } label: {
                    HStack(spacing: 6) {
                        ZStack(alignment: .topTrailing) {
                            Image(systemName: "display")
                            if !hub.takeovers.isEmpty {
                                Circle()
                                    .fill(p.busy)
                                    .frame(width: 7, height: 7)
                                    .offset(x: 3, y: -3)
                            }
                        }
                        Text(hub.t("remoteDesktop"))
                            .lineLimit(1)
                    }
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(.primary)
                    .padding(.horizontal, 8)
                    .frame(minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
                }
                .buttonStyle(HubListRowButtonStyle(cornerRadius: 10, fullWidth: false))
                .disabled(!hub.isConnected)
                .accessibilityLabel(hub.t("remoteDesktop"))
                .help(hub.t("remoteDesktopTitle"))
                .accessibilityIdentifier("sidebar.footer.desktop")
            }
            Spacer(minLength: 4)
            Button { router.openSettings(compact: compact) } label: {
                Label(hub.t("settings"), systemImage: "gearshape")
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .padding(.horizontal, 8)
                    .frame(minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(HubListRowButtonStyle(cornerRadius: 10, fullWidth: false))
            .accessibilityIdentifier("sidebar.footer.settings")
        }
        .padding(.horizontal, 10)
        .padding(.vertical, compact ? 8 : 6)
    }

    @ViewBuilder
    private func botRowItem(
        idx: Int,
        bot: BotStatus,
        pinned: Bool,
        active: Bool
    ) -> some View {
        Button {
            router.openBot(bot.id)
        } label: {
            BotRow(
                bot: bot,
                index: idx,
                selected: active
            )
            .padding(.horizontal, 10)
            .padding(.vertical, 10)
        }
        .buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 12))
        .accessibilityIdentifier("bot.row.\(bot.id)")
        .contextMenu { botContextMenu(bot, pinned: pinned) }
    }

    @ViewBuilder
    private var botRows: some View {
        let res = resolved
        if showConnectionBanner {
            connectionBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    hub.connState == .error ? p.pink : p.s1,
                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                )
                .padding(.bottom, 4)
        }
        if hub.showCompatBanner {
            compatBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    hub.isClientUpgradeRequired ? p.pink : p.s1,
                    in: RoundedRectangle(cornerRadius: 12, style: .continuous)
                )
                .padding(.bottom, 4)
        }
        if hub.showUpdateBanner {
            updateBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .padding(.bottom, 4)
        }
        if hub.totalRoutineErrors > 0 {
            routineErrorBanner
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.pink, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .padding(.bottom, 4)
        }
        if res.isSearching {
            ForEach(res.searchResults) { item in
                let pinned = layout.pinnedIds.contains(item.id)
                let active = !compact && router.selected == item.id
                botRowItem(idx: item.rawIndex, bot: item.bot, pinned: pinned, active: active)
            }
        } else {
            let canReorderPinned = res.pinned.count > 1
            ForEach(res.pinned) { item in
                let active = !compact && router.selected == item.id
                draggableRow(
                    botRowItem(idx: item.rawIndex, bot: item.bot, pinned: true, active: active),
                    payload: canReorderPinned ? .pinned(item.id) : nil,
                    dropTarget: canReorderPinned ? .pinned(item.id) : nil
                )
            }
            if res.showPinnedDivider {
                BotListPinnedDivider()
            }
            if sortMode == .recent {
                ForEach(res.recentUnpinned) { item in
                    let active = !compact && router.selected == item.id
                    botRowItem(idx: item.rawIndex, bot: item.bot, pinned: false, active: active)
                }
            } else {
                ForEach(res.manualItems) { entry in
                    switch entry {
                    case .bot(let item):
                        let active = !compact && router.selected == item.id
                        draggableRow(
                            botRowItem(idx: item.rawIndex, bot: item.bot, pinned: false, active: active),
                            payload: .bot(item.id),
                            dropTarget: .bot(item.id)
                        )
                    case .group(let group, let members):
                        groupHeaderView(group, members: members)
                            .padding(.top, 4)
                        if !group.collapsed {
                            if members.isEmpty {
                                BotGroupEmptyDropRow(
                                    hint: hub.t("botGroupEmptyHint"),
                                    isDropTarget: dragCoordinator.dropTargetGroupId == group.id
                                )
                                .onDrop(
                                    of: [UTType.text],
                                    delegate: BotListDropDelegate(
                                        target: .emptyGroup(group.id),
                                        coordinator: dragCoordinator,
                                        allBotIds: { allBotIds },
                                        onMutate: mutateLayout
                                    )
                                )
                            } else {
                                ForEach(members) { member in
                                    let active = !compact && router.selected == member.id
                                    draggableRow(
                                        botRowItem(idx: member.rawIndex, bot: member.bot, pinned: false, active: active),
                                        payload: .bot(member.id),
                                        dropTarget: .bot(member.id)
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
        if res.isEmpty && (!query.isEmpty || !showConnectionBanner) {
            ContentUnavailableView(
                emptyListHint,
                systemImage: query.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass"
            )
            .frame(maxWidth: .infinity, minHeight: 200)
        }
    }

    @ViewBuilder
    private func botContextMenu(_ bot: BotStatus, pinned: Bool) -> some View {
        let isUnread = (hub.unread[bot.id] ?? 0) > 0
        let currentGroupId = layout.groupId(for: bot.id)
        Button {
            togglePin(bot.id)
        } label: {
            Label(hub.t(pinned ? "unpinBot" : "pinBot"), systemImage: pinned ? "pin.slash" : "pin")
        }
        Button {
            toggleUnread(bot.id)
        } label: {
            Label(hub.t(isUnread ? "markRead" : "markUnread"), systemImage: isUnread ? "envelope.open" : "envelope.badge")
        }
        Menu {
            ForEach(layout.groups) { group in
                Button {
                    moveBotToGroup(bot.id, groupId: group.id)
                } label: {
                    if currentGroupId == group.id && !pinned {
                        Label(group.name, systemImage: "checkmark")
                    } else {
                        Text(group.name)
                    }
                }
            }
            if currentGroupId != nil {
                if !layout.groups.isEmpty { Divider() }
                Button {
                    moveBotToGroup(bot.id, groupId: nil)
                } label: {
                    Label(hub.t("botGroupRemoveFrom"), systemImage: "folder.badge.minus")
                }
            }
            if !layout.groups.isEmpty || currentGroupId != nil { Divider() }
            Button {
                promptCreateGroup(forBotId: bot.id)
            } label: {
                Label(hub.t("botGroupNew"), systemImage: "folder.badge.plus")
            }
        } label: {
            Label(hub.t("botGroupMoveTo"), systemImage: "folder")
        }
        if hub.bots.count > 1 && !bot.isPrimaryBot {
            Divider()
            Button(role: .destructive) {
                promptDelete(bot)
            } label: {
                Label(hub.t("delete"), systemImage: "trash")
            }
        }
    }

    @ViewBuilder
    private func groupContextMenu(_ group: BotGroup) -> some View {
        Button {
            promptRenameGroup(group)
        } label: {
            Label(hub.t("botGroupRename"), systemImage: "pencil")
        }
        Button {
            mutateLayout { $0.dissolveGroup(id: group.id) }
        } label: {
            Label(hub.t("botGroupDissolve"), systemImage: "folder.badge.minus")
        }
    }

    @ViewBuilder
    private var connectionBanner: some View {
        let isErr = hub.connState == .error
        let msg = HStack(alignment: .center, spacing: 8) {
            if !isErr {
                ProgressView()
                    .controlSize(platformInlineProgressControlSize)
            }
            Text(isErr ? (hub.connError.isEmpty ? hub.t("connFailed") : hub.connError) : connectingBannerText)
                .font(AppFont.font(.secondary, weight: isErr ? .medium : .regular))
                .foregroundStyle(isErr ? p.pinkInk : p.text2)
                .lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 8) {
                msg
                connectionBannerButtons(isErr: isErr)
            }
            VStack(alignment: .leading, spacing: 8) {
                msg
                FlowLayout(spacing: 8) {
                    connectionBannerButtons(isErr: isErr)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 2)
        .accessibilityIdentifier("botlist.connection_banner")
    }

    @ViewBuilder
    private func connectionBannerButtons(isErr: Bool) -> some View {
        if isErr {
            Button(hub.t("retry")) {
                Task { await hub.reconnect() }
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground()
            .controlSize(platformControlSize)
        }
        Button(hub.managedMode ? hub.t("macSwitchMode") : hub.t("switchHost")) {
            if hub.managedMode {
                Task { await hub.onManagedSwitchMode?() }
            } else {
                router.sheet = .connect(scan: false)
            }
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }

    private var compatBanner: some View {
        HStack(alignment: .center, spacing: 8) {
            Text(hub.t(hub.isClientUpgradeRequired ? "clientUpgradeRequired" : "clientUpdateHint"))
                .font(AppFont.font(.secondary))
                .foregroundStyle(hub.isClientUpgradeRequired ? p.pinkInk : p.text2)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !hub.isClientUpgradeRequired {
                Button(hub.t("dismiss")) {
                    hub.dismissCompatBanner()
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        }
        .padding(.vertical, 2)
    }

    private var updateBanner: some View {
        let latest = hub.updateStatus?.latest
        let ver = (latest?.tag.isEmpty == false ? latest?.tag : nil) ?? "v\(latest?.version ?? "")"
        let msg = Text(hub.t("updateBannerText", ["version": ver]))
            .font(AppFont.font(.secondary))
            .foregroundStyle(p.text2)
        return ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: 8) {
                msg.frame(maxWidth: .infinity, alignment: .leading)
                updateBannerButtons(latest)
            }
            VStack(alignment: .leading, spacing: 8) {
                msg.lineLimit(3)
                FlowLayout(spacing: 8) {
                    updateBannerButtons(latest)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 2)
    }

    @ViewBuilder
    private func updateBannerButtons(_ latest: UpdateReleaseInfo?) -> some View {
        if let rawURL = latest?.url, let u = validatedExternalWebURL(rawURL) {
            Button(hub.t("updateBannerView")) {
                openExternalURL(u)
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground()
            .controlSize(platformControlSize)
        }
        Button(hub.t("dismiss")) {
            hub.dismissUpdateBanner()
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }

    private var routineErrorBanner: some View {
        HStack(alignment: .center, spacing: 8) {
            Text(hub.t("rtBannerErrors", ["n": hub.totalRoutineErrors]))
                .font(AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(p.pinkInk)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button(hub.t("updateBannerView")) {
                router.openSettingsTab(.routines, compact: compact)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(.vertical, 2)
        .accessibilityIdentifier("botlist.routine_errors_banner")
    }

    private func takeoverCard(_ to: TakeoverRequest) -> some View {
        let botLabel = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let title = botLabel.isEmpty ? hub.t("takeoverTitle") : "\(hub.t("takeoverTitle")) · \(botLabel)"
        let reason = (to.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return HStack(alignment: .center, spacing: 8) {
            Image(systemName: "hand.raised.fill")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.busyInk)
                .accessibilityHidden(true)
            HStack(spacing: 4) {
                Text(title)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                if !reason.isEmpty {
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
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button(hub.t("handleAction")) { router.openDesktop(StageStateOps.resolveTakeoverTarget(takeover: to), botId: to.botId) }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
        }
        .padding(.vertical, 2)
    }
}

struct BotRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    var bot: BotStatus
    var index: Int
    var selected = false
    @State private var selectBounce = 0

    var body: some View {
        let lastMsg = hub.last[bot.id]
        let unread = hub.unread[bot.id] ?? 0
        let (sub, subColor): (String, Color) = {
            if hub.takeovers.contains(where: { $0.botId == bot.id }) {
                return (hub.t("takeoverWaitingBadge"), p.busyInk)
            }
            if hub.secrets.contains(where: { $0.botId == bot.id }) {
                return (hub.t("secretWaitingBadge"), p.busyInk)
            }
            if hub.approvals.contains(where: { $0.botId == bot.id }) {
                return (hub.t("approvalWaitingBadge"), p.busyInk)
            }
            if hub.questions.contains(where: { $0.botId == bot.id }) {
                return (hub.t("questionWaitingBadge"), p.busyInk)
            }
            if bot.isCompacting {
                return (hub.t("ctxCompactingStatus"), p.busyInk)
            }
            if bot.isBusy {
                let activeTool = hub.botLiveChannel(bot.id).activeTool
                if !activeTool.isEmpty {
                    return (hub.t("callingTool", ["tool": activeTool]), p.busyInk)
                }
                return (hub.t("processing"), p.busyInk)
            }
            if bot.failingRoutineCount > 0 {
                return (hub.t("rtBannerErrors", ["n": bot.failingRoutineCount]), p.danger)
            }
            if let m = lastMsg {
                if m.role == "card", let card = m.card {
                    return ("\(hub.t("cardPreviewPrefix"))\(card.title)".trimmingCharacters(in: .whitespacesAndNewlines), p.text2)
                }
                if m.role == "stage", let st = m.stage {
                    let lbl = (st.title ?? st.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    return (lbl.isEmpty ? st.kind : lbl, p.text2)
                }
                if m.role == "agent_reply" {
                    let snippet = plainPreview(m.body)
                    let label = hub.t("agentReplyLabel")
                    return (snippet.isEmpty ? label : "\(label): \(snippet)", p.text2)
                }
                let pre = m.role == "user" ? hub.t("youPrefix") : ""
                var rawBody = m.body
                if rawBody.isEmpty, let first = m.media?.first {
                    if first.isImage {
                        rawBody = "[\(hub.t("imageAltFallback"))]"
                    } else {
                        let fn = (first.name ?? "").isEmpty ? "" : " \(first.name!)"
                        rawBody = "[\(hub.t("fileAltFallback"))]\(fn)"
                    }
                }
                let s = plainPreview(pre + rawBody)
                return (s.isEmpty ? " " : s, p.text2)
            }
            return (bot.description ?? bot.harness ?? "", p.mute)
        }()
        HStack(spacing: 12) {
            BotAvatar(id: bot.id, size: 40, index: index, avatar: bot.avatar, color: bot.color, busy: bot.isBusy, bounceTrigger: selectBounce)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 5) {
                    Text(bot.displayName).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                    if !bot.trimmedTag.isEmpty {
                        BotTagBadge(tag: bot.trimmedTag, onSelected: selected)
                    }
                    Spacer(minLength: 4)
                    Text(formatShortTime(lastMsg?.createdAt))
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }
                HStack(spacing: 6) {
                    Text(sub)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(subColor)
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    Spacer(minLength: 4)
                    if unread > 0 {
                        Circle()
                            .fill(p.danger)
                            .frame(width: 8, height: 8)
                            .padding(.trailing, 2)
                            .accessibilityLabel(hub.t("unreadMessages"))
                    }
                }
            }
        }
        .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
        .hubHoverEffect()
        .onChange(of: selected) { _, isSelected in
            if isSelected { selectBounce += 1 }
        }
    }
}
