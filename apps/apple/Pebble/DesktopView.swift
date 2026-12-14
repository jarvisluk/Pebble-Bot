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
    @State private var captureShortcuts = false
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
        applyFullscreen(.reset, animated: false)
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

    private var isInputDisabled: Bool {
        isSelfControlTarget || !hub.desktopStream.controlClient.inputEnabled
    }

    private var otherNonSelfTargets: [DesktopTarget] {
        targets.filter { $0.id != target && !hub.isSelfControlDesktopTarget($0.id) }
    }

    private func setChatSidebar(_ open: Bool) {
        withAnimation(reduceMotion ? nil : Self.chatSidebarAnimation) {
            columnVisibility = open ? .all : .detailOnly
        }
    }

    private func closeStage() {
        applyFullscreen(.reset, animated: false)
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
                    .clipped()
                    .ignoresSafeArea(.container, edges: desktopFullscreen ? .all : [])
                } else if isWide {
                    NavigationSplitView(columnVisibility: $columnVisibility) {
                        sidebarChatView(closable: false)
                            .navigationSplitViewColumnWidth(min: 300, ideal: 340, max: 440)
                            .navigationTitle("")
                            .inlineNavTitle()
                            .toolbar { sidebarStageToolbar }
                    } detail: {
                        NavigationStack {
                            stageBody
                                .frame(maxWidth: .infinity, maxHeight: .infinity)
                                .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                                .navigationTitle("")
                                .inlineNavTitle()
                                .hubStageNavigationBarBackground(p.page, visible: !desktopFullscreen)
                                .hubDesktopChromeHidden(desktopFullscreen)
                                .toolbar { detailStageToolbar }
                        }
                    }
                    .navigationSplitViewStyle(.balanced)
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
                        }
                        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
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
                    .clipped()
                    .ignoresSafeArea(.container, edges: desktopFullscreen ? .all : [])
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
        .onChange(of: activeTab.id) { _, _ in
            guard !standalone else { return }
            if activeTab.kind != .desktop {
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
                    captureShortcuts: captureShortcuts,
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
                    captureShortcuts: captureShortcuts,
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
                    onToggleDisplayFullscreen: { applyFullscreen(.toggleDisplay) }
                )
                .opacity(activeTab.kind == .desktop ? 1 : 0)
                .allowsHitTesting(activeTab.kind == .desktop)
            }

            ForEach(stageState.tabs.filter { $0.kind == .terminal }) { termTab in
                if let termId = termTab.terminalId ?? (termTab.id.hasPrefix("terminal:") ? String(termTab.id.dropFirst(9)) : nil), !termId.isEmpty {
                    StageTerminalView(terminalId: termId, isActive: activeTab.id == termTab.id)
                        .opacity(activeTab.id == termTab.id ? 1 : 0)
                        .allowsHitTesting(activeTab.id == termTab.id)
                }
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
            } else if activeTab.kind != .desktop && activeTab.kind != .terminal {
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

    private func stageTabBarView(inToolbar: Bool) -> some View {
        StageTabBar(
            tabs: stageState.tabs,
            activeTabId: activeTab.id,
            inCard: false,
            inToolbar: inToolbar,
            onSelect: { tabId in
                router.selectStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
            },
            onClose: { tabId in
                if let closing = stageState.tabs.first(where: { $0.id == tabId }),
                   closing.kind == .terminal,
                   let termId = closing.terminalId ?? (closing.id.hasPrefix("terminal:") ? String(closing.id.dropFirst(9)) : nil),
                   !termId.isEmpty {
                    hub.deleteTerminalSession(termId: termId)
                }
                router.closeStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
            },
            onNewTab: {
                let tab = StageStateOps.newTab(title: hub.t("stageNewTab"))
                router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
            }
        )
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
        ToolbarItem(placement: .hubLeading) {
            Button {
                closeStage()
            } label: {
                Label(hub.t("backToChat"), systemImage: "chevron.backward")
                    .labelStyle(.iconOnly)
            }
            .help(hub.t("backToChat"))
            .accessibilityLabel(hub.t("backToChat"))
        }
        if hasBotSwitcher {
            ToolbarItem(placement: .hubSidebarTrailing) {
                StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in
                    switchBot(nextId)
                }
            }
        }
    }

    @ToolbarContentBuilder
    private var detailStageToolbar: some ToolbarContent {
        if isSidebarCollapsed {
            ToolbarItem(placement: .hubLeading) {
                Button {
                    closeStage()
                } label: {
                    Label(hub.t("backToChat"), systemImage: "chevron.backward")
                        .labelStyle(.iconOnly)
                }
                .help(hub.t("backToChat"))
                .accessibilityLabel(hub.t("backToChat"))
            }
            if hasBotSwitcher {
                ToolbarItem(placement: .hubLeading) {
                    StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in
                        switchBot(nextId)
                    }
                }
            }
        }

        ToolbarItem(placement: .hubStageTabs) {
            stageTabBarView(inToolbar: true)
        }
        .hubSharedBackgroundHidden()

        ToolbarItemGroup(placement: .hubTrailing) {
            stageTrailingActions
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

        ToolbarItemGroup(placement: .hubTrailing) {
            stageTrailingActions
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
                    Label(hub.t("more"), systemImage: "ellipsis.circle").labelStyle(.iconOnly)
                }
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("more"))
                .help(hub.t("more"))
            } else if activeTab.kind == .desktop {
                if !compact {
                    Button { streaming.toggle() } label: {
                        Label(streaming ? hub.t("pause") : hub.t("resume"), systemImage: streaming ? "pause.fill" : "play.fill")
                            .labelStyle(.iconOnly)
                    }
                    .help(streaming ? hub.t("pause") : hub.t("resume"))
                    .accessibilityLabel(streaming ? hub.t("pause") : hub.t("resume"))
                }

                if !isInputDisabled {
                    if platformIsTouch {
                        if !compact {
                            let pointerModeLabel = pointerMode == .trackpad ? hub.t("deskInputTrackpad") : hub.t("deskInputDirectTouch")
                            Button {
                                platformTriggerDesktopHaptic(.selection)
                                let next = pointerMode.toggled
                                pointerMode = next
                                next.persist()
                            } label: {
                                Label(
                                    pointerModeLabel,
                                    systemImage: pointerMode == .trackpad
                                        ? "rectangle.and.hand.point.up.left.filled"
                                        : "hand.tap"
                                )
                                .labelStyle(.iconOnly)
                            }
                            .accessibilityLabel(pointerModeLabel)
                            .help(pointerModeLabel)

                            Button {
                                platformTriggerDesktopHaptic(.selection)
                                showText.toggle()
                                draftFocused = showText
                            } label: {
                                Label(
                                    hub.t("aaInput"),
                                    systemImage: showText ? "keyboard.chevron.compact.down" : "keyboard"
                                )
                                .labelStyle(.iconOnly)
                            }
                            .accessibilityLabel(hub.t("aaInput"))
                            .help(hub.t("aaInput"))
                        }
                    } else {
                        Menu {
                            Toggle(isOn: Binding(
                                get: { showText },
                                set: { v in
                                    showText = v
                                    draftFocused = v
                                }
                            )) {
                                Label(hub.t("aaInput"), systemImage: "keyboard")
                            }
                            if platformSupportsCaptureShortcuts {
                                Toggle(isOn: $captureShortcuts) {
                                    Label(hub.t("deskCaptureShortcuts"), systemImage: "command")
                                }
                            }
                            Divider()
                            Button(hub.t("keyEnter")) { sendDesktop(["kind": "key", "key": "Return", "code": "Enter"]) }
                            Button(hub.t("keyBackspace")) { sendDesktop(["kind": "key", "key": "Backspace", "code": "Backspace"]) }
                            Button("Delete") { sendDesktop(["kind": "key", "key": "Delete", "code": "Delete"]) }
                            Button("Esc") { sendDesktop(["kind": "key", "key": "Escape", "code": "Escape"]) }
                            Button("Tab") { sendDesktop(["kind": "key", "key": "Tab", "code": "Tab"]) }
                            Divider()
                            Button(hub.t("keyScrollUp")) { sendDesktop(["kind": "wheel", "dx": 0, "dy": 8]) }
                            Button(hub.t("keyScrollDown")) { sendDesktop(["kind": "wheel", "dx": 0, "dy": -8]) }
                        } label: {
                            Label(hub.t("aaInput"), systemImage: "keyboard").labelStyle(.iconOnly)
                        }
                        .menuIndicator(.hidden)
                        .accessibilityLabel(hub.t("aaInput"))
                        .help(hub.t("aaInput"))
                    }
                }

                if platformSupportsDisplayFullscreen {
                    Menu {
                        Button {
                            applyFullscreen(.togglePage)
                        } label: {
                            Label(hub.t("deskPageFullscreen"), systemImage: "arrow.up.left.and.arrow.down.right.square")
                        }
                        Button {
                            applyFullscreen(.toggleDisplay)
                        } label: {
                            Label(hub.t("deskDisplayFullscreen"), systemImage: "arrow.up.left.and.arrow.down.right")
                        }
                    } label: {
                        Label(hub.t("fullscreen"), systemImage: "arrow.up.left.and.arrow.down.right")
                            .labelStyle(.iconOnly)
                    }
                    .menuIndicator(.hidden)
                    .help(hub.t("fullscreen"))
                    .accessibilityLabel(hub.t("fullscreen"))
                } else if !compact || isInputDisabled {
                    Button {
                        applyFullscreen(.togglePage)
                    } label: {
                        Label(hub.t("fullscreen"), systemImage: "arrow.up.left.and.arrow.down.right")
                            .labelStyle(.iconOnly)
                    }
                    .help(hub.t("fullscreen"))
                    .accessibilityLabel(hub.t("fullscreen"))
                }

                Menu {
                    if compact {
                        Button { streaming.toggle() } label: {
                            Label(streaming ? hub.t("pause") : hub.t("resume"), systemImage: streaming ? "pause.fill" : "play.fill")
                        }
                        if !isInputDisabled {
                            if platformIsTouch {
                                Button {
                                    let next = pointerMode.toggled
                                    pointerMode = next
                                    next.persist()
                                } label: {
                                    Label(
                                        pointerMode == .trackpad ? hub.t("deskInputDirectTouch") : hub.t("deskInputTrackpad"),
                                        systemImage: pointerMode == .trackpad ? "hand.tap" : "rectangle.and.hand.point.up.left.filled"
                                    )
                                }
                            }
                            Button {
                                applyFullscreen(.togglePage)
                            } label: {
                                Label(hub.t("fullscreen"), systemImage: "arrow.up.left.and.arrow.down.right")
                            }
                        }
                        Divider()
                    }
                    if isSelfControlTarget {
                        Section {
                            Text(hub.t("deskSelfControlTag"))
                        }
                    }
                    if sessionState == .degradedPolling && fallbackImage != nil {
                        Section {
                            Text(hub.t("deskFrameModeLabel", ["fps": "\(frameFps)"]))
                        }
                    } else if sessionState == .streaming {
                        DesktopStreamStatusSection(streamCtrl: streamCtrl)
                    } else if let stateKey = DesktopV2ErrorMapper.stateI18nKey(for: sessionState) {
                        Section {
                            Text(hub.t(stateKey))
                        }
                    }
                    if targets.count > 1 {
                        Picker(hub.t("botDesktopTarget"), selection: $target) {
                            ForEach(targets) { tr in
                                let base = hub.desktopTargetDisplayName(tr)
                                let lbl = hub.isSelfControlDesktopTarget(tr.id)
                                    ? "\(base) (\(hub.t("deskSelfControlTag")))"
                                    : base
                                Text(lbl).tag(tr.id)
                            }
                        }
                    }
                } label: {
                    Label(hub.t("settings"), systemImage: "slider.horizontal.3").labelStyle(.iconOnly)
                }
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("settings"))
                .help(hub.t("settings"))
            }
    }

    private func sendDesktop(_ body: [String: Any]) {
        guard !isInputDisabled else { return }
        if hub.desktopStream.controlClient.sendInput(body) {
            return
        }
        if streamCtrl.connected && !streamCtrl.isV2Mode {
            streamCtrl.sendInput(body)
            return
        }
        let kind = (body["kind"] as? String) ?? ""
        guard kind != "move",
              sessionState == .degradedPolling,
              fallbackImage != nil else {
            return
        }
        var b = body
        b["target"] = target
        Task {
            do { try await hub.sendDesktopInput(b) } catch {
                if let hubErr = error as? HubError, !hubErr.code.isEmpty {
                    hub.desktopStream.controlClient.recordInputError(
                        code: hubErr.code,
                        message: hubErr.message,
                        ownerName: hubErr.ownerClientName ?? ""
                    )
                }
                self.error = errText(error, hub.t("opFailed"))
            }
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
            .id(resolvedBotId)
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

private struct DesktopStreamStatusSection: View {
    let streamCtrl: H264StreamController

    var body: some View {
        let codecLabel: String = switch streamCtrl.meta?.codec {
        case "hevc": "HEVC"
        case "jpeg": "JPEG"
        default: "H.264"
        }
        Section {
            Text("\(codecLabel) · \(streamCtrl.fps) fps")
        }
    }
}
