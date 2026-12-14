import SwiftUI

enum BotSortMode: String, CaseIterable {
    case recent
    case manual
}

struct BotListView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var compact = true

    @State private var query = ""
    @AppStorage("bothub_bot_sort_mode") private var sortModeRaw = BotSortMode.recent.rawValue
    @State private var pinnedIds: [String] = UserDefaults.standard.stringArray(forKey: "bothub_pinned_bots") ?? []
    @State private var manualOrder: [String] = UserDefaults.standard.stringArray(forKey: "bothub_manual_order") ?? []
    @State private var collapsedTrees: Set<String> = []
    @State private var confirm: ConfirmItem?
    @State private var hapticSelectionSeq = 0
    @ScaledMetric(relativeTo: .caption) private var rippleIconSize: CGFloat = 24
    @ScaledMetric(relativeTo: .caption) private var subDotSize: CGFloat = 6
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    private func activeStageSelection(for botId: String) -> (taskId: String?, rippleId: String?) {
        guard router.desktop != nil, router.selected == botId,
              let st = router.botStages[botId],
              let tab = st.tabs.first(where: { $0.id == st.activeTabId }) else {
            return (nil, nil)
        }
        switch tab.kind {
        case .task:
            return (tab.taskId ?? (tab.id.hasPrefix("task:") ? String(tab.id.dropFirst(5)) : tab.id), nil)
        case .ripple:
            return (nil, tab.rippleId ?? (tab.id.hasPrefix("ripple:") ? String(tab.id.dropFirst(7)) : tab.id))
        default:
            return (nil, nil)
        }
    }

    private func toggleTree(_ botId: String) {
        withAnimation(.easeInOut(duration: 0.18)) {
            if collapsedTrees.contains(botId) {
                collapsedTrees.remove(botId)
            } else {
                collapsedTrees.insert(botId)
            }
        }
    }

    private var sortMode: BotSortMode {
        BotSortMode(rawValue: sortModeRaw) ?? .recent
    }

    private var orderedBots: [(Int, BotStatus)] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        let indexed = hub.bots.enumerated().filter { _, b in
            q.isEmpty || b.displayName.lowercased().contains(q) || b.trimmedTag.lowercased().contains(q) || b.id.lowercased().contains(q)
                || (b.description ?? "").lowercased().contains(q)
        }
        let sorted = indexed.sorted { a, b in
            let aPinned = pinnedIds.firstIndex(of: a.element.id)
            let bPinned = pinnedIds.firstIndex(of: b.element.id)
            if let ap = aPinned, let bp = bPinned { return ap < bp }
            if aPinned != nil { return true }
            if bPinned != nil { return false }

            switch sortMode {
            case .recent:
                let ta = hub.last[a.element.id]?.createdAt ?? ""
                let tb = hub.last[b.element.id]?.createdAt ?? ""
                if ta != tb { return ta > tb }
                return a.offset < b.offset
            case .manual:
                let ma = manualOrder.firstIndex(of: a.element.id)
                let mb = manualOrder.firstIndex(of: b.element.id)
                if let ia = ma, let ib = mb { return ia < ib }
                if ma != nil { return true }
                if mb != nil { return false }
                return a.offset < b.offset
            }
        }
        return sorted.map { ($0.offset, $0.element) }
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

    private func togglePin(_ id: String) {
        if let idx = pinnedIds.firstIndex(of: id) {
            pinnedIds.remove(at: idx)
        } else {
            pinnedIds.insert(id, at: 0)
        }
        UserDefaults.standard.set(pinnedIds, forKey: "bothub_pinned_bots")
        hapticSelectionSeq += 1
    }

    private func toggleUnread(_ id: String) {
        hub.toggleUnread(id)
        hapticSelectionSeq += 1
    }

    private func promptDelete(_ bot: BotStatus) {
        confirm = ConfirmItem(title: hub.t("deleteBotTitle", ["name": bot.displayName]), message: hub.t("deleteBotDesc")) {
            try? await hub.deleteBot(bot.id)
            if router.selected == bot.id { router.closeBot() }
        }
    }

    private func moveBot(id: String, before targetId: String) {
        guard id != targetId else { return }
        var ids = orderedBots.map(\.1.id)
        guard let fromIdx = ids.firstIndex(of: id), let toIdx = ids.firstIndex(of: targetId) else { return }
        ids.remove(at: fromIdx)
        let dest = fromIdx < toIdx ? max(0, toIdx - 1) : toIdx
        ids.insert(id, at: dest)
        manualOrder = ids
        UserDefaults.standard.set(manualOrder, forKey: "bothub_manual_order")
    }

    private func moveBots(from source: IndexSet, to destination: Int) {
        var ids = orderedBots.map(\.1.id)
        ids.move(fromOffsets: source, toOffset: destination)
        manualOrder = ids
        UserDefaults.standard.set(manualOrder, forKey: "bothub_manual_order")
    }

    var body: some View {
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
            .confirmAlert($confirm)
            .sensoryFeedback(.selection, trigger: hapticSelectionSeq)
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
            .confirmAlert($confirm)
            .sensoryFeedback(.selection, trigger: hapticSelectionSeq)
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
        return hub.desktopTargets.sorted { a, b in
            let aTake = takeoverTargets.contains(a.id)
            let bTake = takeoverTargets.contains(b.id)
            if aTake != bTake { return aTake }
            let aSelf = hub.isSelfControlDesktopTarget(a.id)
            let bSelf = hub.isSelfControlDesktopTarget(b.id)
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
        ForEach(sortedDesktopTargets) { tr in
            let base = hub.desktopTargetDisplayName(tr)
            let label = hub.isSelfControlDesktopTarget(tr.id)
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

        ForEach(orderedBots, id: \.1.id) { idx, bot in
            let pinned = pinnedIds.contains(bot.id)
            let isUnread = (hub.unread[bot.id] ?? 0) > 0
            let tree = visibleSubBotsForSidebar(
                tasks: hub.tasks[bot.id] ?? [],
                ripples: hub.ripples[bot.id] ?? []
            )
            let expanded = !tree.isEmpty && !collapsedTrees.contains(bot.id)
            let stageSel = activeStageSelection(for: bot.id)

            botRowItem(idx: idx, bot: bot, pinned: pinned, active: false, tree: tree, expanded: expanded, stageSel: stageSel)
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
        .onMove(perform: sortMode == .manual && query.isEmpty ? moveBots : nil)

        if orderedBots.isEmpty && (!query.isEmpty || !showConnectionBanner) {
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
    private var sortMenuButton: some View {
        Menu {
            Picker(hub.t("sortBots"), selection: $sortModeRaw) {
                Text(hub.t("sortByRecent")).tag(BotSortMode.recent.rawValue)
                Text(hub.t("sortManual")).tag(BotSortMode.manual.rawValue)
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
        active: Bool,
        tree: SidebarSubBotTree,
        expanded: Bool,
        stageSel: (taskId: String?, rippleId: String?)
    ) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 4) {
                Button {
                    router.openBot(bot.id)
                } label: {
                    BotRow(
                        bot: bot,
                        index: idx,
                        pinned: pinned,
                        selected: active
                    )
                    .padding(.horizontal, 10)
                    .padding(.vertical, 10)
                }
                .buttonStyle(HubListRowButtonStyle(selected: active, cornerRadius: 12))
                .accessibilityIdentifier("bot.row.\(bot.id)")

                if !tree.isEmpty {
                    Button {
                        toggleTree(bot.id)
                    } label: {
                        HStack(spacing: 3) {
                            if tree.totalSubCount > 0 {
                                Text("\(tree.totalSubCount)")
                                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                            }
                            Image(systemName: expanded ? "chevron.down" : "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(hub.t(expanded ? "subBotCollapse" : "subBotExpand"))
                    .help(hub.t(expanded ? "subBotCollapse" : "subBotExpand"))
                    .accessibilityValue("\(tree.totalSubCount)")
                    .sensoryFeedback(.selection, trigger: expanded)
                }
            }
            .contextMenu { botContextMenu(bot, pinned: pinned) }

            if expanded {
                subBotTreeView(bot: bot, tree: tree, activeTaskId: stageSel.taskId, activeRippleId: stageSel.rippleId)
            }
        }
    }

    @ViewBuilder
    private var botRows: some View {
        let canReorder = sortMode == .manual && query.isEmpty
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
        ForEach(orderedBots, id: \.1.id) { idx, bot in
            let pinned = pinnedIds.contains(bot.id)
            let tree = visibleSubBotsForSidebar(
                tasks: hub.tasks[bot.id] ?? [],
                ripples: hub.ripples[bot.id] ?? []
            )
            let expanded = !tree.isEmpty && !collapsedTrees.contains(bot.id)
            let stageSel = activeStageSelection(for: bot.id)
            let active = !compact && router.selected == bot.id && stageSel.taskId == nil && stageSel.rippleId == nil
            let row = botRowItem(idx: idx, bot: bot, pinned: pinned, active: active, tree: tree, expanded: expanded, stageSel: stageSel)

            if canReorder {
                row
                    .draggable(bot.id)
                    .dropDestination(for: String.self) { items, _ in
                        guard let dragged = items.first else { return false }
                        moveBot(id: dragged, before: bot.id)
                        return true
                    }
            } else {
                row
            }
        }
        if orderedBots.isEmpty && (!query.isEmpty || !showConnectionBanner) {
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

    @ViewBuilder
    private func subBotTreeView(
        bot: BotStatus,
        tree: SidebarSubBotTree,
        activeTaskId: String?,
        activeRippleId: String?
    ) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Rectangle()
                .fill(p.s2)
                .frame(width: 1)
                .padding(.vertical, 4)

            VStack(alignment: .leading, spacing: 2) {
                ForEach(tree.activeRipples) { rp in
                    let members = (tree.tasksByRipple[rp.id]?.isEmpty == false)
                        ? (tree.tasksByRipple[rp.id] ?? [])
                        : (rp.members ?? [])
                    let rpSelected = activeRippleId == rp.id
                    let isIdle = tree.idleRippleIds.contains(rp.id)
                    if isIdle {
                        HStack(spacing: 6) {
                            Button {
                                router.openRipple(botId: bot.id, ripple: rp)
                            } label: {
                                HStack(spacing: 8) {
                                    let rippleBox = min(rippleIconSize, 32)
                                    Image(systemName: StageStateOps.symbolName(for: .ripple))
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .foregroundStyle(p.mute)
                                        .frame(width: rippleBox, height: rippleBox)
                                        .background(p.s1, in: Circle())
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(rp.displayTitle)
                                            .font(AppFont.font(.secondary, weight: .semibold))
                                            .foregroundStyle(p.text2)
                                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                        Text(
                                            members.isEmpty
                                                ? hub.t("subBotIdleBadge")
                                                : "\(hub.t("subBotIdleBadge")) · \(hub.t("subBotIdleMembersHint", ["n": "\(members.count)"]))"
                                        )
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .lineLimit(1)
                                    }
                                    Spacer(minLength: 4)
                                }
                                .padding(.horizontal, 8)
                                .padding(.vertical, 5)
                                .frame(minHeight: platformMinHitTarget)
                            }
                            .buttonStyle(HubListRowButtonStyle(selected: !compact && rpSelected, cornerRadius: 10))

                            Button {
                                Task {
                                    _ = try? await hub.updateRipple(rp.id, status: "completed", cleanupWorktrees: true)
                                }
                            } label: {
                                Text(hub.t("subBotEndAction"))
                                    .font(AppFont.font(.caption, weight: .semibold))
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    } else {
                        Button {
                            router.openRipple(botId: bot.id, ripple: rp)
                        } label: {
                            HStack(spacing: 8) {
                                let rippleBox = min(rippleIconSize, 32)
                                Image(systemName: StageStateOps.symbolName(for: .ripple))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                    .frame(width: rippleBox, height: rippleBox)
                                    .background(p.s1, in: Circle())
                                Text(rp.displayTitle)
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                                Spacer(minLength: 4)
                                Text("\(rp.activeCount ?? 0)/\(members.count)")
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                            }
                            .padding(.horizontal, 8)
                            .padding(.vertical, 5)
                            .frame(minHeight: platformMinHitTarget)
                        }
                        .buttonStyle(HubListRowButtonStyle(selected: !compact && rpSelected, cornerRadius: 10))

                        ForEach(members) { tk in
                            subBotTreeRow(bot: bot, task: tk, selected: activeTaskId == tk.id)
                        }
                    }
                }

                ForEach(tree.standalone) { tk in
                    subBotTreeRow(bot: bot, task: tk, selected: activeTaskId == tk.id)
                }
            }
        }
        .padding(.leading, 20)
    }

    private func subBotTreeRow(bot: BotStatus, task: BotTask, selected: Bool) -> some View {
        let running = isSubBotRunning(task.status)
        let vis = taskStatusVisual(task.status, palette: p)
        let activeTool = running ? (hub.taskTools[task.id] ?? "") : ""
        let statusLine = !activeTool.isEmpty
            ? hub.t("taskRunningTool", ["tool": activeTool])
            : taskStatusText(task.status, hub: hub)

        return Button {
            router.openTask(botId: bot.id, task: task)
        } label: {
            HStack(spacing: 8) {
                BotAvatar(
                    id: subBotAvatarSeed(task),
                    size: 24,
                    color: parentBotColorHex(bot.id, bots: hub.bots),
                    busy: running,
                    subBot: true
                )
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 6) {
                        Text(subBotLabel(task))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                        if let role = task.role, !role.isEmpty {
                            Text(role)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                        }
                    }
                    HStack(spacing: 5) {
                        let dot = min(subDotSize, 10)
                        Circle()
                            .fill(vis.fg)
                            .frame(width: dot, height: dot)
                            .accessibilityHidden(true)
                        Text(statusLine)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
            .frame(minHeight: platformMinHitTarget)
        }
        .buttonStyle(HubListRowButtonStyle(selected: !compact && selected, cornerRadius: 10))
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
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    var bot: BotStatus
    var index: Int
    var pinned = false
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
                let activeTool = (hub.liveTurns[bot.id]?.lastTool ?? "").isEmpty
                    ? (hub.tools[bot.id] ?? "")
                    : (hub.liveTurns[bot.id]?.lastTool ?? "")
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
                    if pinned {
                        Image(systemName: "pin.fill")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                    }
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
        .onChange(of: router.selected) { _, newId in
            if newId == bot.id { selectBounce += 1 }
        }
    }
}
