import SwiftUI

struct DesktopView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.dismiss) private var dismiss
    @Environment(\.hubCompact) private var compact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let chatSidebarAnimation = Animation.spring(response: 0.28, dampingFraction: 0.88)

    var initialTarget: String
    var initialBotId: String? = nil
    var standalone: Bool = false
    var initialGridMode: Bool = false
    var onClose: (() -> Void)? = nil

    @State private var target: String
    @State private var chatBotId: String
    @State private var standaloneGridMode: Bool
    @State private var columnVisibility: NavigationSplitViewVisibility = .all
    @State private var savedColumnVisibility: NavigationSplitViewVisibility = .all
    @State private var showChatSheet = false

    @State private var streaming = true
    @State private var streamMode: StageDesktopCanvas.StreamMode = .wsHEVC
    @State private var sessionState: DesktopSessionState = .disconnected
    @State private var captureShortcuts = true
    @State private var fallbackImage: PlatformImage?
    @State private var frameFps = 0
    @State private var error = ""
    @State private var showText = false
    @State private var draft = ""
    @State private var pointerMode = DesktopPointerMode.loadPersisted()
    @State private var showHiddenFiles = false
    @State private var filesRefreshSeq = 0
    @State private var viewerClientId = "apple-stage-\(UUID().uuidString.prefix(8))"
    @State private var fsState = DesktopFullscreenState()
    @State private var windowFsCtrl = PlatformWindowFullscreenController()
    @State private var draftFocused = false
    @State private var stageSafeSize: CGSize = .zero
    @State private var stageSafeInsets: EdgeInsets = EdgeInsets()
    @State private var detailPaneWidth: CGFloat = 0
    @State private var switchingTerminalTabId: String? = nil

    private var streamCtrl: H264StreamController {
        hub.desktopStream.controller
    }

    init(
        initialTarget: String,
        initialBotId: String? = nil,
        standalone: Bool = false,
        initialGridMode: Bool = false,
        onClose: (() -> Void)? = nil
    ) {
        self.initialTarget = initialTarget
        self.initialBotId = initialBotId
        self.standalone = standalone
        self.initialGridMode = initialGridMode
        self.onClose = onClose
        _target = State(initialValue: initialTarget.isEmpty ? "local" : initialTarget)
        _chatBotId = State(initialValue: initialBotId ?? "")
        _standaloneGridMode = State(initialValue: initialGridMode)
    }

    private var isWide: Bool { !compact }

    private var isSidebarCollapsed: Bool { columnVisibility == .detailOnly }

    private var hasBotSwitcher: Bool {
        !resolvedBotId.isEmpty && hub.bots.contains(where: { $0.id == resolvedBotId })
    }

    private var resolvedBotId: String {
        if standalone { return "" }
        if !chatBotId.isEmpty, hub.bots.contains(where: { $0.id == chatBotId }) { return chatBotId }
        if let sel = router.selected, hub.bots.contains(where: { $0.id == sel }) { return sel }
        return hub.bots.first?.id ?? ""
    }

    private var stageState: BotStageState {
        let cur = router.botStages[resolvedBotId] ?? BotStageState()
        return StageStateOps.ensureNonEmpty(cur, newTabTitle: hub.t("stageNewTab"))
    }

    private var activeTab: StageTab {
        stageState.activeTab ?? StageStateOps.newTab(title: hub.t("stageNewTab"))
    }

    private var hasDesktopTab: Bool {
        stageState.tabs.contains(where: { $0.kind == .desktop })
    }

    private var isDesktopFullscreen: Bool {
        if standalone {
            return !standaloneGridMode
        }
        return activeTab.kind == .desktop && fsState.mode != .none
    }

    private func closeView() {
        hubDismissKeyboard()
        applyFullscreen(.reset, animated: false)
        hub.desktopStream.stopNow()
        if let onClose { onClose() } else { dismiss() }
    }

    private var isCompactLandscape: Bool {
        hubIsCompactLandscape(compact: compact, size: stageSafeSize)
    }

    private func applyFullscreen(_ action: DesktopFullscreenAction, animated: Bool = true) {
        let wasFullscreen = fsState.mode != .none
        let transition = DesktopFullscreenReducer.reduce(
            state: fsState,
            action: action,
            supportsDisplay: platformSupportsDisplayFullscreen,
            windowIsSystemFullscreen: windowFsCtrl.currentWindowFullscreen,
            inCompactLandscape: isCompactLandscape
        )
        let nowFullscreen = transition.next.mode != .none
        if animated {
            withAnimation(reduceMotion ? nil : Self.chatSidebarAnimation) {
                fsState = transition.next
                if !wasFullscreen && nowFullscreen {
                    savedColumnVisibility = columnVisibility
                    columnVisibility = .detailOnly
                } else if wasFullscreen && !nowFullscreen {
                    columnVisibility = savedColumnVisibility
                }
            }
        } else {
            fsState = transition.next
            if !wasFullscreen && nowFullscreen {
                savedColumnVisibility = columnVisibility
                columnVisibility = .detailOnly
            } else if wasFullscreen && !nowFullscreen {
                columnVisibility = savedColumnVisibility
            }
        }
        switch transition.effect {
        case .none:
            break
        case .enterSystemFullscreen:
            windowFsCtrl.setSystemFullscreen(true)
        case .exitSystemFullscreen:
            windowFsCtrl.setSystemFullscreen(false)
        }
    }

    private var targets: [DesktopTarget] {
        var list = hub.desktopTargets.isEmpty
            ? [DesktopTarget(id: "local", name: hub.t("localDesktopName"), local: true, supported: true)]
            : hub.desktopTargets
        if !target.isEmpty, !list.contains(where: { $0.id == target }) {
            list.append(DesktopTarget(id: target, name: target, local: hub.isLocalDesktopTarget(target), supported: true))
        }
        return list
    }

    private var isSelfControlTarget: Bool {
        hub.isSelfControlDesktopTarget(target)
            || (hub.desktopStream.controlClient.isRunningForTarget == target
                && hub.desktopStream.controlClient.selfControl)
    }

    private var otherNonSelfTargets: [DesktopTarget] {
        targets.filter { $0.id != target && !hub.isSelfControlDesktopTarget($0.id) }
    }

    private func setChatSidebar(_ open: Bool) {
        withAnimation(reduceMotion ? nil : Self.chatSidebarAnimation) {
            columnVisibility = open ? .all : .detailOnly
        }
    }

    private var showInlineToolbarTabs: Bool {
        platformStageWideUsesInlineToolbarTabs || isSidebarCollapsed
    }

    private var hideWideDetailNavBar: Bool {
        !platformStageWideUsesInlineToolbarTabs && !isSidebarCollapsed
    }

    private var toolbarTabMaxWidth: CGFloat {
        let baseWidth = detailPaneWidth > 0
            ? detailPaneWidth
            : max(stageSafeSize.width - (isSidebarCollapsed ? 0 : 340), 360)
        let leadingReserve: CGFloat = if isSidebarCollapsed {
            platformIsTouch
                ? (hasBotSwitcher ? 216 : 156)
                : (hasBotSwitcher ? 184 : 132)
        } else {
            16
        }
        let trailingReserve: CGFloat = activeTab.kind == .files ? 64 : 24
        return max(160, baseWidth - leadingReserve - trailingReserve)
    }

    private func closeStage() {
        hubDismissKeyboard()
        applyFullscreen(.reset, animated: false)
        hub.desktopStream.stopNow()
        if let onClose { onClose() } else { dismiss() }
    }

    private func switchBot(_ nextId: String) {
        guard !nextId.isEmpty, nextId != resolvedBotId else { return }
        chatBotId = nextId
        router.desktop?.botId = nextId
        router.openBot(nextId)
    }

    var body: some View {
        let desktopFullscreen = isDesktopFullscreen
        ZStack {
            GeometryReader { safeGeo in
                Color.clear
                    .onAppear {
                        stageSafeSize = safeGeo.size
                        stageSafeInsets = safeGeo.safeAreaInsets
                    }
                    .onChange(of: safeGeo.size) { _, next in
                        stageSafeSize = next
                    }
                    .onChange(of: safeGeo.safeAreaInsets) { _, next in
                        stageSafeInsets = next
                    }
            }
            .ignoresSafeArea(.keyboard)
            .allowsHitTesting(false)

            Group {
                if standalone {
                    NavigationStack {
                        stageBody
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .hubStageFullscreenEdges(desktopFullscreen)
                            .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                            .macSeamlessWindowToolbar()
                            .navigationTitle(standaloneGridMode ? hub.t("stageAllScreens") : "")
                            .inlineNavTitle()
                            .hubStageNavigationBarBackground(p.page, visible: !desktopFullscreen)
                            .hubDesktopChromeHidden(desktopFullscreen)
                            .toolbar { standaloneStageToolbar }
                            .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in
                                applyFullscreen(.systemFullscreenChanged(isSystemFs))
                            }
                            .onKeyPress(.escape) {
                                guard !draftFocused else { return .ignored }
                                if fsState.mode == .display {
                                    applyFullscreen(.toggleDisplay)
                                } else {
                                    closeView()
                                }
                                return .handled
                            }
                    }
                    .hubStageFullscreenEdges(desktopFullscreen)
                } else if isWide {
                    NavigationSplitView(columnVisibility: $columnVisibility) {
                        sidebarChatView(closable: false)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .safeAreaInset(edge: .top, spacing: 0) {
                                Rectangle().fill(p.s2).frame(height: 1)
                            }
                            .navigationSplitViewColumnWidth(min: 300, ideal: 340, max: 440)
                            .navigationTitle("")
                            .inlineNavTitle()
                            .hubStageNavigationBarBackground(p.card, visible: true)
                            .hubRemoveSidebarToggle()
                            .toolbar { sidebarStageToolbar }
                    } detail: {
                        NavigationStack {
                            VStack(spacing: 0) {
                                if !desktopFullscreen && !showInlineToolbarTabs {
                                    if hideWideDetailNavBar {
                                        stageTabBarView(
                                            inToolbar: false,
                                            minBarHeight: platformStageExpandedHeaderHeight,
                                            includeTrailingActions: true
                                        )
                                    } else {
                                        stageTabBarView(inToolbar: false)
                                    }
                                }
                                stageBody
                                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                                    .clipped()
                            }
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                            .safeAreaInset(edge: .top, spacing: 0) {
                                if !desktopFullscreen && showInlineToolbarTabs {
                                    Rectangle().fill(p.s2).frame(height: 1)
                                }
                            }
                            .hubStageFullscreenEdges(desktopFullscreen)
                            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                                if abs(nextWidth - detailPaneWidth) > 1 {
                                    detailPaneWidth = nextWidth
                                }
                            }
                            .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                            .navigationTitle("")
                            .inlineNavTitle()
                            .hubStageNavigationBarBackground(p.page, visible: !desktopFullscreen && !hideWideDetailNavBar)
                            .hubDesktopChromeHidden(desktopFullscreen, hideNavBar: hideWideDetailNavBar)
                            .hubRemoveSidebarToggle()
                            .toolbar { detailStageToolbar }
                        }
                    }
                    .navigationSplitViewStyle(.balanced)
                    .hubRemoveSidebarToggle()
                    .hubStageFullscreenEdges(desktopFullscreen)
                    .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                    .macSeamlessWindowToolbar()
                    .hubDesktopChromeHidden(desktopFullscreen)
                    .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in
                        applyFullscreen(.systemFullscreenChanged(isSystemFs))
                    }
                    .onKeyPress(.escape) {
                        guard fsState.mode == .page, !draftFocused else { return .ignored }
                        applyFullscreen(.togglePage)
                        return .handled
                    }
                } else {
                    NavigationStack {
                        VStack(spacing: 0) {
                            if !desktopFullscreen {
                                stageTabBarView(inToolbar: false)
                            }
                            stageBody
                                .frame(maxWidth: .infinity, maxHeight: .infinity)
                                .clipped()
                        }
                        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
                        .hubStageFullscreenEdges(desktopFullscreen)
                        .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                        .macSeamlessWindowToolbar()
                        .navigationTitle("")
                        .inlineNavTitle()
                        .hubStageNavigationBarBackground(p.page, visible: !desktopFullscreen)
                        .hubDesktopChromeHidden(desktopFullscreen)
                        .toolbar { compactStageToolbar }
                        .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in
                            applyFullscreen(.systemFullscreenChanged(isSystemFs))
                        }
                        .onKeyPress(.escape) {
                            guard fsState.mode == .page, !draftFocused else { return .ignored }
                            applyFullscreen(.togglePage)
                            return .handled
                        }
                    }
                    .hubStageFullscreenEdges(desktopFullscreen)
                }
            }
        }
        .sheet(isPresented: $showChatSheet) {
            sidebarChatView(closable: true)
                .hubCompactMediumDetents(compact)
                .hubSheetFrame(width: 520, height: 680)
        }
        .onChange(of: compact) { _, nowCompact in
            if !nowCompact {
                showChatSheet = false
            }
        }
        .tint(p.accent)
        .task { _ = try? await hub.refreshDesktopTargets() }
        .onAppear {
            guard !standalone else { return }
            router.ensureStageTab(botId: resolvedBotId, newTabTitle: hub.t("stageNewTab"))
            if let t = activeTab.target, !t.isEmpty {
                target = t
            }
            router.clearUnreadLatestStage(botId: resolvedBotId)
            if isCompactLandscape && activeTab.kind == .desktop {
                applyFullscreen(.landscapeChanged(true), animated: false)
            }
        }
        .onChange(of: isCompactLandscape) { _, landscape in
            guard !standalone else { return }
            applyFullscreen(.landscapeChanged(landscape && activeTab.kind == .desktop))
        }
        .onChange(of: isDesktopFullscreen) { _, fs in
            if fs && showChatSheet {
                showChatSheet = false
            }
        }
        .onChange(of: router.desktop?.botId) { _, nextId in
            guard !standalone else { return }
            if let nextId, !nextId.isEmpty, nextId != chatBotId {
                chatBotId = nextId
            }
        }
        .onChange(of: router.desktop?.target) { _, nextTarget in
            let cleaned = (nextTarget ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !cleaned.isEmpty else { return }
            if standalone {
                if target != cleaned {
                    target = cleaned
                }
                if router.desktop?.gridMode == false && standaloneGridMode {
                    standaloneGridMode = false
                }
            } else if activeTab.kind == .desktop, target != cleaned {
                target = cleaned
            }
        }
        .onChange(of: activeTab.id) { _, _ in
            hubDismissKeyboard()
            guard !standalone else { return }
            if activeTab.kind != .desktop {
                if draftFocused {
                    draftFocused = false
                }
                if fsState.mode != .none || fsState.dismissedLandscapeAuto {
                    applyFullscreen(.reset)
                }
            } else {
                if let t = activeTab.target, !t.isEmpty, target != t {
                    target = t
                }
                if isCompactLandscape {
                    applyFullscreen(.landscapeChanged(true))
                }
            }
        }
        .onChange(of: resolvedBotId) { _, nextBotId in
            hubDismissKeyboard()
            guard !standalone else { return }
            router.ensureStageTab(botId: nextBotId, newTabTitle: hub.t("stageNewTab"))
            if activeTab.kind == .desktop, let t = activeTab.target, !t.isEmpty, target != t {
                target = t
            }
            router.clearUnreadLatestStage(botId: nextBotId)
        }
        .task(id: resolvedBotId) {
            guard !standalone, !resolvedBotId.isEmpty else { return }
            if let taskList = try? await hub.fetchBotTasks(resolvedBotId) {
                router.syncStageMetadata(botId: resolvedBotId, tasks: taskList, ripples: hub.ripples[resolvedBotId] ?? [])
            }
            if let rippleList = try? await hub.fetchBotRipples(resolvedBotId) {
                router.syncStageMetadata(botId: resolvedBotId, tasks: hub.tasks[resolvedBotId] ?? [], ripples: rippleList)
            }
        }
        .onChange(of: hub.supports("stage.files")) { _, canFiles in
            if !canFiles {
                router.stripFileTabs(newTabTitle: hub.t("stageNewTab"))
            }
        }
        .task(id: "\(hub.isConnected)-\(standalone)-\(standaloneGridMode)-\(activeTab.kind.rawValue)-\(target)-\(resolvedBotId)") {
            guard hub.isConnected else { return }
            let isGrid = standalone ? standaloneGridMode : activeTab.kind == .desktopGrid
            let isSingle = standalone ? !standaloneGridMode : activeTab.kind == .desktop
            guard isGrid || isSingle else {
                await hub.reportViewerFocus(clientId: viewerClientId, clear: true)
                return
            }
            while !Task.isCancelled {
                if isGrid {
                    await hub.reportViewerFocus(
                        clientId: viewerClientId,
                        botId: standalone ? "" : resolvedBotId,
                        mode: "grid",
                        targets: hub.desktopTargets.map(\.id)
                    )
                } else {
                    let label = hub.desktopTargets.first(where: { $0.id == target })?.name ?? target
                    await hub.reportViewerFocus(
                        clientId: viewerClientId,
                        botId: standalone ? "" : resolvedBotId,
                        mode: "single",
                        target: target,
                        name: label
                    )
                }
                try? await Task.sleep(nanoseconds: 45_000_000_000)
            }
        }
        .onDisappear {
            applyFullscreen(.reset, animated: false)
            let cid = viewerClientId
            Task { await hub.reportViewerFocus(clientId: cid, clear: true) }
        }
    }

    @ViewBuilder
    private var stageBody: some View {
        if standalone {
            if standaloneGridMode {
                StageDesktopGridView(
                    isActive: true,
                    inWideStage: isWide,
                    onOpenScreen: { dest, _, _ in
                        target = dest
                        standaloneGridMode = false
                    }
                )
            } else {
                StageDesktopCanvas(
                    isActive: true,
                    resolvedBotId: "",
                    inWideStage: isWide,
                    captureShortcuts: $captureShortcuts,
                    isSelfControl: isSelfControlTarget,
                    otherTargets: otherNonSelfTargets,
                    onSelectTarget: { nextTarget in
                        target = nextTarget
                    },
                    target: $target,
                    streaming: $streaming,
                    showText: $showText,
                    draft: $draft,
                    pointerMode: $pointerMode,
                    streamMode: $streamMode,
                    sessionState: $sessionState,
                    fallbackImage: $fallbackImage,
                    frameFps: $frameFps,
                    error: $error,
                    streamCtrl: streamCtrl,
                    draftFocused: $draftFocused,
                    fullscreenMode: fsState.mode == .display ? .display : .page,
                    fullscreenSafeInsets: isDesktopFullscreen ? stageSafeInsets : EdgeInsets(),
                    onTogglePageFullscreen: { closeView() },
                    onToggleDisplayFullscreen: { applyFullscreen(.toggleDisplay) },
                    standalone: true,
                    allTargets: targets,
                    onOpenAllScreens: {
                        applyFullscreen(.reset, animated: false)
                        standaloneGridMode = true
                    },
                    onCloseStandalone: { closeView() }
                )
            }
        } else {
        ZStack {
            if hasDesktopTab {
                StageDesktopCanvas(
                    isActive: activeTab.kind == .desktop,
                    resolvedBotId: resolvedBotId,
                    inWideStage: isWide,
                    captureShortcuts: $captureShortcuts,
                    isSelfControl: isSelfControlTarget,
                    otherTargets: otherNonSelfTargets,
                    onSelectTarget: { nextTarget in
                        target = nextTarget
                    },
                    target: $target,
                    streaming: $streaming,
                    showText: $showText,
                    draft: $draft,
                    pointerMode: $pointerMode,
                    streamMode: $streamMode,
                    sessionState: $sessionState,
                    fallbackImage: $fallbackImage,
                    frameFps: $frameFps,
                    error: $error,
                    streamCtrl: streamCtrl,
                    draftFocused: $draftFocused,
                    fullscreenMode: fsState.mode,
                    fullscreenSafeInsets: isDesktopFullscreen ? stageSafeInsets : EdgeInsets(),
                    onTogglePageFullscreen: { applyFullscreen(.togglePage) },
                    onToggleDisplayFullscreen: { applyFullscreen(.toggleDisplay) },
                    allTargets: targets
                )
                .opacity(activeTab.kind == .desktop ? 1 : 0)
                .allowsHitTesting(activeTab.kind == .desktop)
            }

            ForEach(stageState.tabs.filter { $0.kind == .terminal }) { termTab in
                if let termId = termTab.terminalId ?? (termTab.id.hasPrefix("terminal:") ? String(termTab.id.dropFirst(9)) : nil), !termId.isEmpty {
                    StageTerminalView(
                        terminalId: termId,
                        isActive: activeTab.id == termTab.id,
                        switchingTarget: switchingTerminalTabId == termTab.id,
                        onSelectTarget: { nextTarget in
                            guard switchingTerminalTabId == nil else { return }
                            switchingTerminalTabId = termTab.id
                            let taskId = hub.terminalsById[termId]?.taskId
                            Task {
                                defer {
                                    if switchingTerminalTabId == termTab.id {
                                        switchingTerminalTabId = nil
                                    }
                                }
                                do {
                                    let term = try await hub.createTerminalSession(
                                        botId: resolvedBotId,
                                        taskId: taskId,
                                        target: nextTarget
                                    )
                                    let nextTab = StageStateOps.terminalTab(
                                        session: term,
                                        defaultTitle: hub.t("stageTerminalTab")
                                    )
                                    router.replaceStageTab(botId: resolvedBotId, oldTabId: termTab.id, with: nextTab)
                                    hub.deleteTerminalSession(termId: termId)
                                } catch {
                                    hub.showToast(errText(error, hub.t("terminalCreateFailed")))
                                }
                            }
                        }
                    )
                        .opacity(activeTab.id == termTab.id ? 1 : 0)
                        .allowsHitTesting(activeTab.id == termTab.id)
                        .accessibilityHidden(activeTab.id != termTab.id)
                }
            }

            ForEach(stageState.tabs.filter { $0.kind == .browser }) { browserTab in
                StageBrowserView(
                    tab: browserTab,
                    isActive: activeTab.id == browserTab.id,
                    onSwitchService: { nextTarget, nextPort, devName, svcTitle, nextPath in
                        let nextTab = StageStateOps.browserTab(
                            target: nextTarget,
                            port: nextPort,
                            deviceName: devName,
                            title: svcTitle,
                            path: nextPath,
                            botId: resolvedBotId,
                            defaultTitle: hub.t("stageBrowserTab")
                        )
                        router.openStage(botId: resolvedBotId, tab: nextTab, replaceNew: false)
                    }
                )
                .opacity(activeTab.id == browserTab.id ? 1 : 0)
                .allowsHitTesting(activeTab.id == browserTab.id)
                .accessibilityHidden(activeTab.id != browserTab.id)
            }

            if activeTab.kind == .desktopGrid {
                StageDesktopGridView(
                    isActive: activeTab.kind == .desktopGrid,
                    inWideStage: false,
                    onOpenScreen: { dest, label, takeoverBotId in
                        let cleanBot = (takeoverBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        let targetBot = !cleanBot.isEmpty ? cleanBot : resolvedBotId
                        target = dest
                        let tab = StageStateOps.desktopTab(target: dest, title: label)
                        router.openStage(botId: targetBot, tab: tab, replaceNew: false)
                    }
                )
            } else if activeTab.kind == .new {
                StageNewTabView(
                    botId: resolvedBotId,
                    canUseFiles: hub.supports("stage.files"),
                    canUseTerminal: hub.supports("stage.terminal"),
                    inWideStage: false,
                    onOpenTerminal: {
                        Task {
                            do {
                                let term = try await hub.createTerminalSession(botId: resolvedBotId)
                                let tab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
                                router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                            } catch {
                                hub.showToast(errText(error, hub.t("terminalCreateFailed")))
                            }
                        }
                    },
                    onOpenFiles: {
                        let tab = StageStateOps.filesTab(title: hub.t("stageFilesTab"))
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                    },
                    onOpenAllScreens: {
                        let tab = StageStateOps.desktopGridTab(title: hub.t("stageAllScreens"))
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                    },
                    onOpenDesktop: { explicitTarget, label in
                        let botTarget = hub.bots.first(where: { $0.id == resolvedBotId })?.desktopTarget
                        let dest = explicitTarget
                            ?? (botTarget?.isEmpty == false ? botTarget! : nil)
                            ?? (hub.activeDesktopTarget.target.isEmpty ? "local" : hub.activeDesktopTarget.target)
                        target = dest
                        let tab = StageStateOps.desktopTab(target: dest, title: label ?? hub.t("stageDesktopTab"))
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                    },
                    onOpenBrowser: { nextTarget, nextPort, devName, svcTitle, nextPath in
                        let tab = StageStateOps.browserTab(
                            target: nextTarget,
                            port: nextPort,
                            deviceName: devName,
                            title: svcTitle,
                            path: nextPath,
                            botId: resolvedBotId,
                            defaultTitle: hub.t("stageBrowserTab")
                        )
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                    },
                    onOpenTask: { task in
                        router.openTask(botId: resolvedBotId, task: task, replaceNew: true)
                    },
                    onOpenRipple: { ripple in
                        router.openRipple(botId: resolvedBotId, ripple: ripple, replaceNew: true)
                    }
                )
            } else if activeTab.kind == .files, hub.supports("stage.files") {
                WorkspaceFilesView(
                    botId: resolvedBotId,
                    initialDir: activeTab.path ?? "",
                    showHidden: $showHiddenFiles,
                    refreshTrigger: filesRefreshSeq,
                    inWideStage: false,
                    onOpenFile: { relPath in
                        let tab = StageStateOps.fileTab(path: relPath)
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
                    }
                )
                .id("files:\(resolvedBotId):\(activeTab.id)")
            } else if activeTab.kind == .file, hub.supports("stage.files") {
                StageFilePreviewView(
                    botId: resolvedBotId,
                    filePath: activeTab.path ?? "",
                    inWideStage: false,
                    onQuotePath: { relPath in
                        hub.insertIntoChat("@\(relPath) ", botId: resolvedBotId)
                        if isWide {
                            setChatSidebar(true)
                        } else {
                            showChatSheet = true
                        }
                    },
                    onOpenDir: { dirPath in
                        let closingId = activeTab.id
                        let base = StageStateOps.basename(of: dirPath)
                        let tab = StageStateOps.filesTab(title: base.isEmpty ? hub.t("stageFilesTab") : base, path: dirPath)
                        router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
                        router.closeStageTab(botId: resolvedBotId, tabId: closingId, newTabTitle: hub.t("stageNewTab"))
                    }
                )
                .id("file:\(resolvedBotId):\(activeTab.id)")
            } else if activeTab.kind == .task {
                let tid = activeTab.taskId ?? (activeTab.id.hasPrefix("task:") ? String(activeTab.id.dropFirst(5)) : activeTab.id)
                StageTaskView(
                    botId: resolvedBotId,
                    taskId: tid,
                    inWideStage: false
                )
                .hubMarkdownFileLinks(botId: resolvedBotId)
                .id("task:\(resolvedBotId):\(tid)")
            } else if activeTab.kind == .ripple {
                let rid = activeTab.rippleId ?? (activeTab.id.hasPrefix("ripple:") ? String(activeTab.id.dropFirst(7)) : activeTab.id)
                StageRippleView(
                    botId: resolvedBotId,
                    rippleId: rid,
                    inWideStage: false
                )
                .hubMarkdownFileLinks(botId: resolvedBotId)
                .id("ripple:\(resolvedBotId):\(rid)")
            } else if activeTab.kind != .desktop && activeTab.kind != .terminal && activeTab.kind != .browser {
                ContentUnavailableView(
                    activeTab.title,
                    systemImage: StageStateOps.symbolName(for: activeTab.kind, rawKind: activeTab.rawKind),
                    description: Text(hub.t("stagePlaceholderDesc", ["kind": activeTab.rawKind]))
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(p.page)
            }
        }
        }
    }

    @ViewBuilder
    private func stageTabBarView(
        inToolbar: Bool,
        minBarHeight: CGFloat? = nil,
        includeTrailingActions: Bool = false
    ) -> some View {
        let onSelectTab: (String) -> Void = { tabId in
            router.selectStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
        }
        let onCloseTab: (String) -> Void = { tabId in
            if let closing = stageState.tabs.first(where: { $0.id == tabId }),
               closing.kind == .terminal,
               let termId = closing.terminalId ?? (closing.id.hasPrefix("terminal:") ? String(closing.id.dropFirst(9)) : nil),
               !termId.isEmpty {
                hub.deleteTerminalSession(termId: termId)
            }
            router.closeStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
        }
        let onNewTab: () -> Void = {
            let tab = StageStateOps.newTab(title: hub.t("stageNewTab"))
            router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
        }
        if includeTrailingActions && activeTab.kind == .files {
            StageTabBar(
                tabs: stageState.tabs,
                activeTabId: activeTab.id,
                inCard: false,
                inToolbar: inToolbar,
                maxToolbarWidth: inToolbar ? toolbarTabMaxWidth : nil,
                minBarHeight: minBarHeight,
                onSelect: onSelectTab,
                onClose: onCloseTab,
                onNewTab: onNewTab
            ) {
                stageTrailingActions
                    .hubTouchTarget()
            }
        } else {
            StageTabBar(
                tabs: stageState.tabs,
                activeTabId: activeTab.id,
                inCard: false,
                inToolbar: inToolbar,
                maxToolbarWidth: inToolbar ? toolbarTabMaxWidth : nil,
                minBarHeight: minBarHeight,
                onSelect: onSelectTab,
                onClose: onCloseTab,
                onNewTab: onNewTab
            )
        }
    }

    @ToolbarContentBuilder
    private var standaloneStageToolbar: some ToolbarContent {
        ToolbarItem(placement: .hubLeading) {
            Button {
                closeView()
            } label: {
                Label(hub.t("closeDesktop"), systemImage: isWide ? "chevron.backward" : "xmark")
                    .labelStyle(.iconOnly)
            }
            .help(hub.t("closeDesktop"))
            .accessibilityLabel(hub.t("closeDesktop"))
            .accessibilityIdentifier("standalone.desktop.close")
        }
    }

    @ToolbarContentBuilder
    private var sidebarStageToolbar: some ToolbarContent {
        HubSidebarStageToolbar(
            visible: !isSidebarCollapsed,
            hasSwitcher: hasBotSwitcher
        ) {
            Button {
                closeStage()
            } label: {
                Label(hub.t("backToChat"), systemImage: "chevron.backward")
                    .labelStyle(.iconOnly)
            }
            .help(hub.t("backToChat"))
            .accessibilityLabel(hub.t("backToChat"))
        } switcher: {
            StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in
                switchBot(nextId)
            }
        } toggle: {
            Button {
                setChatSidebar(false)
            } label: {
                Label(hub.t("stageToggleSidebar"), systemImage: "sidebar.leading")
                    .labelStyle(.iconOnly)
            }
            .help(hub.t("stageToggleSidebar"))
            .accessibilityLabel(hub.t("stageToggleSidebar"))
        }
    }

    @ToolbarContentBuilder
    private var detailStageToolbar: some ToolbarContent {
        if isSidebarCollapsed {
            if hasBotSwitcher {
                HubSplitLeadingToolbar {
                    Button {
                        closeStage()
                    } label: {
                        Label(hub.t("backToChat"), systemImage: "chevron.backward")
                            .labelStyle(.iconOnly)
                    }
                    .help(hub.t("backToChat"))
                    .accessibilityLabel(hub.t("backToChat"))
                } second: {
                    StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in
                        switchBot(nextId)
                    }
                } third: {
                    Button {
                        setChatSidebar(true)
                    } label: {
                        Label(hub.t("stageToggleSidebar"), systemImage: "sidebar.leading")
                            .labelStyle(.iconOnly)
                    }
                    .help(hub.t("stageToggleSidebar"))
                    .accessibilityLabel(hub.t("stageToggleSidebar"))
                }
            } else {
                HubSplitLeadingToolbar {
                    Button {
                        closeStage()
                    } label: {
                        Label(hub.t("backToChat"), systemImage: "chevron.backward")
                            .labelStyle(.iconOnly)
                    }
                    .help(hub.t("backToChat"))
                    .accessibilityLabel(hub.t("backToChat"))
                } second: {
                    Button {
                        setChatSidebar(true)
                    } label: {
                        Label(hub.t("stageToggleSidebar"), systemImage: "sidebar.leading")
                            .labelStyle(.iconOnly)
                    }
                    .help(hub.t("stageToggleSidebar"))
                    .accessibilityLabel(hub.t("stageToggleSidebar"))
                }
            }

            HubLeadingToolbarSpacer()
        }

        if showInlineToolbarTabs {
            ToolbarItem(placement: .hubStageTabs) {
                stageTabBarView(inToolbar: true)
            }
            .hubSharedBackgroundHidden()
        }

        if activeTab.kind == .files && !hideWideDetailNavBar {
            ToolbarItemGroup(placement: .hubTrailing) {
                stageTrailingActions
            }
        }
    }

    @ToolbarContentBuilder
    private var compactStageToolbar: some ToolbarContent {
        if hasBotSwitcher {
            HubSplitLeadingToolbar {
                Button {
                    closeStage()
                } label: {
                    Label(hub.t("close"), systemImage: "xmark")
                        .labelStyle(.iconOnly)
                }
                .help(hub.t("close"))
                .accessibilityLabel(hub.t("close"))
            } second: {
                Button {
                    showChatSheet = true
                } label: {
                    Label(
                        hub.t("deskChatSidebar"),
                        systemImage: showChatSheet ? "bubble.left.and.bubble.right.fill" : "bubble.left.and.bubble.right"
                    )
                    .labelStyle(.iconOnly)
                }
                .help(hub.t("deskChatSidebar"))
                .accessibilityLabel(hub.t("deskChatSidebar"))
            } third: {
                StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in
                    switchBot(nextId)
                }
            }
        } else {
            HubSplitLeadingToolbar {
                Button {
                    closeStage()
                } label: {
                    Label(hub.t("close"), systemImage: "xmark")
                        .labelStyle(.iconOnly)
                }
                .help(hub.t("close"))
                .accessibilityLabel(hub.t("close"))
            } second: {
                Button {
                    showChatSheet = true
                } label: {
                    Label(
                        hub.t("deskChatSidebar"),
                        systemImage: showChatSheet ? "bubble.left.and.bubble.right.fill" : "bubble.left.and.bubble.right"
                    )
                    .labelStyle(.iconOnly)
                }
                .help(hub.t("deskChatSidebar"))
                .accessibilityLabel(hub.t("deskChatSidebar"))
            }
        }

        if activeTab.kind == .files {
            ToolbarItemGroup(placement: .hubTrailing) {
                stageTrailingActions
            }
        }
    }

    @ViewBuilder
    private var stageTrailingActions: some View {
        if activeTab.kind == .files {
            Menu {
                Toggle(isOn: $showHiddenFiles) {
                    Label(hub.t("showHiddenFiles"), systemImage: "eye")
                }
                Button {
                    filesRefreshSeq += 1
                } label: {
                    Label(hub.t("refreshFiles"), systemImage: "arrow.clockwise")
                }
            } label: {
                Label(hub.t("moreActions"), systemImage: "ellipsis.circle").labelStyle(.iconOnly)
            }
            .menuIndicator(.hidden)
            .accessibilityLabel(hub.t("moreActions"))
            .help(hub.t("moreActions"))
        }
    }

    @ViewBuilder
    private func sidebarChatView(closable: Bool) -> some View {
        if !resolvedBotId.isEmpty {
            ChatView(
                botId: resolvedBotId,
                inDesktopSidebar: true,
                onSelectBot: { nextId in
                    switchBot(nextId)
                },
                onCloseSidebar: closable ? {
                    if isWide {
                        setChatSidebar(false)
                    } else {
                        showChatSheet = false
                    }
                } : nil
            )
        } else {
            HubSheetScaffold(
                title: hub.t("deskChatSidebar"),
                onClose: closable ? {
                    if isWide {
                        setChatSidebar(false)
                    } else {
                        showChatSheet = false
                    }
                } : nil
            ) {
                ContentUnavailableView(hub.t("noBotsYet"), systemImage: "bubble.left.and.bubble.right")
            }
        }
    }
}
