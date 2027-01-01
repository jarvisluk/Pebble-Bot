import SwiftUI
struct DesktopView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.dismiss) private var dismiss; @Environment(\.hubCompact) private var compact; @Environment(\.accessibilityReduceMotion) private var reduceMotion
    #if os(macOS)
    @Environment(\.openWindow) private var openWindow
    #endif
    #if os(iOS)
    @Environment(\.verticalSizeClass) private var vsc
    #endif
    var initialTarget: String; var initialBotId: String? = nil; var standalone: Bool = false; var initialGridMode: Bool = false; var inDedicatedWindow: Bool = false; var onClose: (() -> Void)? = nil; @State private var target: String; @State private var chatBotId: String; @State private var standaloneGridMode: Bool; @State private var columnVisibility: NavigationSplitViewVisibility = .all; @State private var savedColumnVisibility: NavigationSplitViewVisibility = .all; @State private var wideUserPreferredVisibility: NavigationSplitViewVisibility = .all; @State private var showChatSheet = false; @State private var streaming = true
    @State private var streamMode: StageDesktopCanvas.StreamMode = .wsHEVC; @State private var sessionState: DesktopSessionState = .disconnected; @State private var captureShortcuts = true
    @State private var fallbackImage: PlatformImage?
    @State private var frameFps = 0; @State private var error = ""; @State private var showText = false; @State private var draft = ""; @State private var pointerMode = DesktopPointerMode.loadPersisted(); @State private var showHiddenFiles = false; @State private var filesRefreshSeq = 0; @State private var desktopReconnectSeq = 0; @State private var viewerClientId = "apple-stage-\(UUID().uuidString.prefix(8))"; @State private var fsState = DesktopFullscreenState(); @State private var fileFullscreen = false; @State private var windowFsCtrl = PlatformWindowFullscreenController(); @State private var draftFocused = false; @State private var stageSafeSize: CGSize = .zero; @State private var stageSafeInsets: EdgeInsets = EdgeInsets(); @State private var detailPaneWidth: CGFloat = 0; @State private var switchingTerminalTabId: String? = nil; @State private var isClosing = false; @State private var stageSplitMotion = HubStageSidebarMotionState.liveForPlatform(); private var streamCtrl: H264StreamController { hub.desktopStream.controller }
    init(initialTarget: String, initialBotId: String? = nil, standalone: Bool = false, initialGridMode: Bool = false, inDedicatedWindow: Bool = false, onClose: (() -> Void)? = nil) { self.initialTarget = initialTarget; self.initialBotId = initialBotId; self.standalone = standalone; self.initialGridMode = initialGridMode; self.inDedicatedWindow = inDedicatedWindow; self.onClose = onClose; _target = State(initialValue: initialTarget.isEmpty ? "local" : initialTarget); _chatBotId = State(initialValue: initialBotId ?? ""); _standaloneGridMode = State(initialValue: initialGridMode) }
    private var isPhoneLandscape: Bool {
        #if os(iOS)
        return vsc == .compact
        #else
        return false
        #endif
    }
    private var isWide: Bool { !compact && !isPhoneLandscape }
    private var canShowStageSideBySide: Bool {
        AdaptiveWidthLayoutPolicy.canShowStageSideBySide(
            compact: compact,
            verticalCompact: isPhoneLandscape,
            availableWidth: stageSafeSize.width
        )
    }
    private var isSidebarCollapsed: Bool { columnVisibility == .detailOnly || !canShowStageSideBySide }
    private var hasBotSwitcher: Bool {
        let rid = resolvedBotId
        return !rid.isEmpty && hub.botIndex(for: rid) != nil
    }
    private var resolvedBotId: String {
        if standalone { return "" }
        if !chatBotId.isEmpty, hub.botIndex(for: chatBotId) != nil { return chatBotId }
        if let sel = router.selected, hub.botIndex(for: sel) != nil { return sel }
        return hub.bots.first?.id ?? ""
    }
    private var stageState: BotStageState { let cur = router.botStages[resolvedBotId] ?? BotStageState(); return StageStateOps.ensureNonEmpty(cur, newTabTitle: hub.t("stageNewTab")) }; private var activeTab: StageTab { stageState.activeTab ?? StageStateOps.newTab(title: hub.t("stageNewTab")) }
    private var hasDesktopTab: Bool {
        stageState.tabs.contains(where: { $0.kind == .desktop })
    }
    private var isDesktopFullscreen: Bool {
        if standalone { return !standaloneGridMode }
        return activeTab.kind == .desktop && fsState.mode != .none
    }
    private var isFileFullscreen: Bool {
        !standalone && activeTab.kind == .file && fileFullscreen
    }
    private func closeView() { guard !isClosing else { return }; isClosing = true; showText = false; draftFocused = false; hubDismissKeyboard(); if let onClose { onClose() } else { dismiss(); if windowFsCtrl.currentWindowFullscreen { windowFsCtrl.setSystemFullscreen(false) } }; hub.desktopStream.stopNowDeferred() }
    private var isCompactLandscape: Bool { hubIsCompactLandscape(compact: compact, verticalIsCompact: isPhoneLandscape, size: stageSafeSize) }
    private var remoteWindowVideoSize: (width: Int, height: Int) {
        if let meta = streamCtrl.meta {
            if meta.imageWidth > 0, meta.imageHeight > 0 {
                return (Int(meta.imageWidth.rounded()), Int(meta.imageHeight.rounded()))
            }
            if meta.logicalWidth > 0, meta.logicalHeight > 0 {
                return (Int(meta.logicalWidth.rounded()), Int(meta.logicalHeight.rounded()))
            }
        }
        let cc = hub.desktopStream.controlClient
        if let active = cc.displays.first(where: { $0.id == cc.activeDisplayId }) ?? cc.displays.first,
           active.width > 0, active.height > 0 {
            return (active.width, active.height)
        }
        return (0, 0)
    }
    private func openStandaloneDesktopWindow(target targetOverride: String? = nil) {
        #if os(macOS)
        let raw = (targetOverride ?? target).trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTarget = raw.isEmpty ? "local" : raw
        if let openStandalone = router.onOpenStandaloneDesktopWindow {
            openStandalone(resolvedTarget)
        } else {
            openWindow(id: "remote-desktop", value: DesktopWindowSizing.normalizeHostKey(resolvedTarget))
        }
        #else
        applyFullscreen(.togglePage)
        #endif
    }
    private func applyFullscreen(_ action: DesktopFullscreenAction, animated: Bool = true) {
        let wasFullscreen = fsState.mode != .none; let transition = DesktopFullscreenReducer.reduce(state: fsState, action: action, supportsDisplay: platformSupportsDisplayFullscreen, windowIsSystemFullscreen: windowFsCtrl.currentWindowFullscreen, inCompactLandscape: isCompactLandscape); let nowFullscreen = transition.next.mode != .none
        fsState = transition.next
        let updateVisibility = {
            if !wasFullscreen && nowFullscreen {
                savedColumnVisibility = canShowStageSideBySide ? columnVisibility : wideUserPreferredVisibility
                columnVisibility = .detailOnly
            } else if wasFullscreen && !nowFullscreen {
                columnVisibility = canShowStageSideBySide ? savedColumnVisibility : .detailOnly
            }
        }
        if animated {
            PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion, updateVisibility)
        } else {
            updateVisibility()
        }
        switch transition.effect { case .none: break; case .enterSystemFullscreen: windowFsCtrl.setSystemFullscreen(true); case .exitSystemFullscreen: windowFsCtrl.setSystemFullscreen(false) }
    }
    private func setFileFullscreen(_ next: Bool, animated: Bool = true) {
        let wasFullscreen = fileFullscreen
        guard wasFullscreen != next else { return }
        fileFullscreen = next
        let updateVisibility = {
            if !wasFullscreen && next {
                savedColumnVisibility = canShowStageSideBySide ? columnVisibility : wideUserPreferredVisibility
                columnVisibility = .detailOnly
            } else if wasFullscreen && !next {
                columnVisibility = canShowStageSideBySide ? savedColumnVisibility : .detailOnly
            }
        }
        if animated {
            PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion, updateVisibility)
        } else {
            updateVisibility()
        }
    }
    private var targets: [DesktopTarget] {
        var list = hub.physicalDesktopTargets
        if list.isEmpty {
            let fallbackId = hub.defaultDesktopTargetId
            let fallbackName = hub.selfDeviceDisplayName
            list = [DesktopTarget(id: fallbackId, name: fallbackName.isEmpty ? fallbackId : fallbackName, local: hub.isLocalDesktopTarget(fallbackId), supported: true)]
        }
        let baseTarget = DesktopTargetHelpers.resolveBasePhysicalTarget(target, targets: list, selfHostId: hub.serverInfo?.hostId ?? "")
        if !baseTarget.isEmpty, !DesktopTargetHelpers.isVirtualTarget(baseTarget), !list.contains(where: { $0.id == baseTarget }) {
            list.append(DesktopTarget(id: baseTarget, name: baseTarget, local: hub.isLocalDesktopTarget(baseTarget), supported: true))
        }
        return list
    }
    private var isSelfControlTarget: Bool { hub.isSelfControlDesktopTarget(target) || (hub.desktopStream.controlClient.isRunningForTarget == target && hub.desktopStream.controlClient.selfControl) }
    private var otherNonSelfTargets: [DesktopTarget] {
        targets.filter { $0.id != target && !hub.isSelfControlDesktopTarget($0.id) }
    }
    private func setChatSidebar(_ open: Bool) {
        if !canShowStageSideBySide {
            if open {
                if columnVisibility != .detailOnly { columnVisibility = .detailOnly }
                showChatSheet = true
            } else {
                showChatSheet = false
                if columnVisibility != .detailOnly { columnVisibility = .detailOnly }
            }
            return
        }
        let nextVis: NavigationSplitViewVisibility = open ? .all : .detailOnly
        wideUserPreferredVisibility = nextVis
        PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
            columnVisibility = nextVis
        }
    }
    private var showInlineToolbarTabs: Bool { platformStageWideUsesInlineToolbarTabs || (isSidebarCollapsed && canShowStageSideBySide) }; private var hideWideDetailNavBar: Bool { !platformStageWideUsesInlineToolbarTabs && !isSidebarCollapsed }
    private var toolbarTabMaxWidth: CGFloat {
        let baseWidth = detailPaneWidth > 0
            ? detailPaneWidth
            : max(stageSafeSize.width - (isSidebarCollapsed ? 0 : HubSplitColumnLayout.stageChat.idealWidth), HubSplitColumnLayout.stageChat.detailMinWidth)
        let leadingReserve: CGFloat = if isSidebarCollapsed {
            platformIsTouch
                ? (hasBotSwitcher ? 216 : 156)
                : (hasBotSwitcher ? 184 : 132)
        } else { 16 }
        let trailingReserve: CGFloat = activeTab.kind == .files ? 64 : (activeTab.kind == .desktop ? 140 : 24); return max(160, baseWidth - leadingReserve - trailingReserve)
    }
    private func closeStage() { closeView() }
    private func switchBot(_ nextId: String) { guard !nextId.isEmpty, nextId != resolvedBotId else { return }; chatBotId = nextId; router.desktop?.botId = nextId; router.openBot(nextId) }
    private struct StageSafeMetrics: Equatable, Sendable {
        let width: CGFloat; let height: CGFloat
        let top: CGFloat; let leading: CGFloat; let bottom: CGFloat; let trailing: CGFloat
        var size: CGSize { CGSize(width: width, height: height) }
        var insets: EdgeInsets { EdgeInsets(top: top, leading: leading, bottom: bottom, trailing: trailing) }
    }
    private var stageBodyView: DesktopStageBodyView {
        DesktopStageBodyView(
            standalone: standalone,
            inDedicatedWindow: inDedicatedWindow,
            standaloneGridMode: $standaloneGridMode,
            isWide: isWide,
            resolvedBotId: resolvedBotId,
            stageState: stageState,
            activeTab: activeTab,
            hasDesktopTab: hasDesktopTab,
            isDesktopFullscreen: isDesktopFullscreen,
            isFileFullscreen: isFileFullscreen,
            stageSafeInsets: stageSafeInsets,
            targets: targets,
            isSelfControlTarget: isSelfControlTarget,
            otherNonSelfTargets: otherNonSelfTargets,
            streamCtrl: streamCtrl,
            desktopReconnectSeq: desktopReconnectSeq,
            filesRefreshSeq: filesRefreshSeq,
            fsMode: fsState.mode,
            target: $target,
            streaming: $streaming,
            showText: $showText,
            draft: $draft,
            pointerMode: $pointerMode,
            streamMode: $streamMode,
            sessionState: $sessionState,
            captureShortcuts: $captureShortcuts,
            fallbackImage: $fallbackImage,
            frameFps: $frameFps,
            error: $error,
            draftFocused: $draftFocused,
            showHiddenFiles: $showHiddenFiles,
            switchingTerminalTabId: $switchingTerminalTabId,
            onCloseView: { closeView() },
            onApplyFullscreen: { action, animated in applyFullscreen(action, animated: animated) },
            onOpenStandaloneDesktopWindow: { targetOverride in openStandaloneDesktopWindow(target: targetOverride) },
            onSetFileFullscreen: { next in setFileFullscreen(next) },
            onOpenChatSidebar: { if canShowStageSideBySide { setChatSidebar(true) } else { showChatSheet = true } }
        )
    }
    @ViewBuilder
    private var shellWithPresentations: some View {
        let desktopFullscreen = isDesktopFullscreen
        let fileFs = isFileFullscreen
        let chromeHidden = desktopFullscreen || fileFs
        ZStack {
            Color.clear
                .onGeometryChange(for: StageSafeMetrics.self) { proxy in
                    StageSafeMetrics(
                        width: proxy.size.width,
                        height: proxy.size.height,
                        top: proxy.safeAreaInsets.top,
                        leading: proxy.safeAreaInsets.leading,
                        bottom: proxy.safeAreaInsets.bottom,
                        trailing: proxy.safeAreaInsets.trailing
                    )
                } action: { next in
                    if abs(next.width - stageSafeSize.width) >= 1 || abs(next.height - stageSafeSize.height) >= 1 {
                        stageSafeSize = next.size
                    }
                    let nextInsets = next.insets
                    if nextInsets != stageSafeInsets {
                        stageSafeInsets = nextInsets
                    }
                }
                .ignoresSafeArea(.keyboard)
                .allowsHitTesting(false)
            Group {
                if standalone {
                    DesktopStandaloneShell(
                        isDesktopFullscreen: desktopFullscreen,
                        standaloneGridMode: standaloneGridMode,
                        inDedicatedWindow: inDedicatedWindow,
                        isWide: isWide,
                        target: target,
                        remoteWindowVideoSize: remoteWindowVideoSize,
                        draftFocused: draftFocused,
                        fsMode: fsState.mode,
                        windowFsCtrl: windowFsCtrl,
                        stageBody: stageBodyView,
                        onCloseView: { closeView() },
                        onApplyFullscreen: { action in applyFullscreen(action) }
                    )
                } else if isWide {
                    DesktopWideShell(
                        resolvedBotId: resolvedBotId,
                        stageState: stageState,
                        activeTab: activeTab,
                        hasBotSwitcher: hasBotSwitcher,
                        canShowStageSideBySide: canShowStageSideBySide,
                        isDesktopFullscreen: desktopFullscreen,
                        fileFs: fileFs,
                        chromeHidden: chromeHidden,
                        showInlineToolbarTabs: showInlineToolbarTabs,
                        hideWideDetailNavBar: hideWideDetailNavBar,
                        toolbarTabMaxWidth: toolbarTabMaxWidth,
                        draftFocused: draftFocused,
                        fsMode: fsState.mode,
                        windowFsCtrl: windowFsCtrl,
                        stageSplitMotion: stageSplitMotion,
                        columnVisibility: $columnVisibility,
                        detailPaneWidth: $detailPaneWidth,
                        showHiddenFiles: $showHiddenFiles,
                        filesRefreshSeq: $filesRefreshSeq,
                        stageBody: stageBodyView,
                        onCloseStage: { closeStage() },
                        onSwitchBot: { switchBot($0) },
                        onSetChatSidebar: { setChatSidebar($0) },
                        onApplyFullscreen: { action in applyFullscreen(action) },
                        onSetFileFullscreen: { setFileFullscreen($0) }
                    )
                } else {
                    DesktopCompactShell(
                        resolvedBotId: resolvedBotId,
                        stageState: stageState,
                        activeTab: activeTab,
                        hasBotSwitcher: hasBotSwitcher,
                        isDesktopFullscreen: desktopFullscreen,
                        fileFs: fileFs,
                        chromeHidden: chromeHidden,
                        toolbarTabMaxWidth: toolbarTabMaxWidth,
                        draftFocused: draftFocused,
                        fsMode: fsState.mode,
                        windowFsCtrl: windowFsCtrl,
                        showChatSheet: $showChatSheet,
                        showHiddenFiles: $showHiddenFiles,
                        filesRefreshSeq: $filesRefreshSeq,
                        stageBody: stageBodyView,
                        onCloseStage: { closeStage() },
                        onSwitchBot: { switchBot($0) },
                        onApplyFullscreen: { action in applyFullscreen(action) },
                        onSetFileFullscreen: { setFileFullscreen($0) }
                    )
                }
            }
        }
        .sheet(isPresented: $showChatSheet) {
            DesktopSidebarChatHost(
                resolvedBotId: resolvedBotId,
                closable: true,
                onSelectBot: { switchBot($0) },
                onCloseSidebar: {
                    showChatSheet = false
                }
            )
            .hubCompactMediumDetents(compact)
            .hubSheetFrame(width: 520, height: 680)
        }
        #if os(iOS)
        .fullScreenCover(item: Binding<DesktopStageOverlayCover?>(
            get: {
                if let pres = router.imageGallery { return .imageGallery(pres) }
                if let pres = router.htmlPreview { return .htmlPreview(pres) }
                return nil
            },
            set: { next in
                guard next == nil else { return }
                if router.imageGallery != nil {
                    router.imageGallery = nil
                } else if router.htmlPreview != nil {
                    router.htmlPreview = nil
                }
            }
        )) { cover in
            DesktopStageOverlayCoverContent(
                cover: cover,
                palette: p,
                compact: compact,
                verticalCompact: isPhoneLandscape,
                onDismissImageGallery: { router.imageGallery = nil },
                onDismissHtmlPreview: { router.htmlPreview = nil }
            )
        }
        #endif
        .onChange(of: canShowStageSideBySide) { _, canSplit in
            guard !standalone else { return }
            if canSplit {
                if showChatSheet { showChatSheet = false }
                if !isDesktopFullscreen && !isFileFullscreen && columnVisibility != wideUserPreferredVisibility {
                    columnVisibility = wideUserPreferredVisibility
                }
            } else {
                if columnVisibility != .detailOnly {
                    columnVisibility = .detailOnly
                }
            }
        }
        .onChange(of: columnVisibility) { _, nextVisibility in
            guard !standalone, isWide else { return }
            let decision = AdaptiveWidthLayoutPolicy.reconcileStageColumnVisibilityChange(
                canShowSideBySide: canShowStageSideBySide,
                isDetailOnly: nextVisibility == .detailOnly,
                isFullscreen: isDesktopFullscreen || isFileFullscreen
            )
            if decision.forceDetailOnly {
                columnVisibility = .detailOnly
            }
            if decision.shouldSaveWidePreference {
                wideUserPreferredVisibility = nextVisibility
            }
        }
        .tint(p.accent)
    }

    var body: some View {
        shellWithPresentations
        .task { _ = try? await hub.refreshDesktopTargets() }
        .onAppear {
            guard !standalone else { return }
            if !canShowStageSideBySide && columnVisibility != .detailOnly {
                columnVisibility = .detailOnly
            }
            router.ensureStageTab(botId: resolvedBotId, newTabTitle: hub.t("stageNewTab"))
            if let t = activeTab.target, !t.isEmpty { target = t }
            router.clearUnreadLatestStage(botId: resolvedBotId)
            if isCompactLandscape && activeTab.kind == .desktop { applyFullscreen(.landscapeChanged(true), animated: false) }
        }.onChange(of: isCompactLandscape) { _, landscape in
            guard !standalone else { return }
            applyFullscreen(.landscapeChanged(landscape && activeTab.kind == .desktop))
        }.onChange(of: isDesktopFullscreen) { _, fs in
            if fs && showChatSheet { showChatSheet = false }
        }.onChange(of: isFileFullscreen) { _, fs in
            if fs && showChatSheet { showChatSheet = false }
        }.onChange(of: router.desktop?.botId) { _, nextId in
            guard !standalone else { return }
            if let nextId, !nextId.isEmpty, nextId != chatBotId { chatBotId = nextId }
        }.onChange(of: router.desktop?.target) { _, nextTarget in
            guard !inDedicatedWindow else { return }
            let cleaned = (nextTarget ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !cleaned.isEmpty else { return }
            if standalone { if target != cleaned { target = cleaned }; if router.desktop?.gridMode == false && standaloneGridMode { standaloneGridMode = false } } else if activeTab.kind == .desktop, target != cleaned { target = cleaned }
        }.onChange(of: router.desktop?.openSeq) { _, _ in
            guard !inDedicatedWindow, let pres = router.desktop else { return }
            let raw = pres.target.trimmingCharacters(in: .whitespacesAndNewlines)
            let resolvedTarget = raw.isEmpty ? "local" : raw
            let runningTarget = hub.desktopStream.controlClient.isRunningForTarget
            let targetChanged = target != resolvedTarget
            let streamTargetDiffers = !runningTarget.isEmpty && !StageStateOps.matchesTakeoverTarget(runningTarget, resolvedTarget, desktopTargets: hub.desktopTargets, selfHostId: hub.serverInfo?.hostId ?? "")
            if standalone {
                if pres.gridMode == false && standaloneGridMode { standaloneGridMode = false }
                target = resolvedTarget
                if targetChanged || streamTargetDiffers { desktopReconnectSeq &+= 1 }
            } else if activeTab.kind == .desktop {
                target = resolvedTarget
                if targetChanged || streamTargetDiffers { desktopReconnectSeq &+= 1 }
            }
        }.onChange(of: activeTab.id) { _, _ in
            hubDismissKeyboard()
            guard !standalone else { return }
            if fileFullscreen { setFileFullscreen(false, animated: false) }
            if activeTab.kind != .desktop { if showText { showText = false }; if draftFocused { draftFocused = false }; if fsState.mode != .none || fsState.dismissedLandscapeAuto { applyFullscreen(.reset) } } else { if let t = activeTab.target, !t.isEmpty, target != t { target = t }; if isCompactLandscape { applyFullscreen(.landscapeChanged(true)) } }
        }.onChange(of: resolvedBotId) { _, nextBotId in
            if showText { showText = false }
            if draftFocused { draftFocused = false }
            hubDismissKeyboard()
            guard !standalone else { return }
            if fileFullscreen { setFileFullscreen(false, animated: false) }
            router.ensureStageTab(botId: nextBotId, newTabTitle: hub.t("stageNewTab"))
            if activeTab.kind == .desktop, let t = activeTab.target, !t.isEmpty, target != t { target = t }
            router.clearUnreadLatestStage(botId: nextBotId)
        }
        .task(id: resolvedBotId) {
            guard !standalone, !resolvedBotId.isEmpty else { return }
            async let taskFetch = try? hub.fetchBotTasks(resolvedBotId)
            async let rippleFetch = try? hub.fetchBotRipples(resolvedBotId)
            let (taskList, rippleList) = await (taskFetch, rippleFetch)
            guard !Task.isCancelled else { return }
            if taskList != nil || rippleList != nil {
                router.syncStageMetadata(botId: resolvedBotId, tasks: taskList ?? (hub.tasks[resolvedBotId] ?? []), ripples: rippleList ?? (hub.ripples[resolvedBotId] ?? []))
            }
        }.onChange(of: hub.supports("stage.files")) { _, canFiles in
            if !canFiles { router.stripFileTabs(newTabTitle: hub.t("stageNewTab")) }
        }
        .task(id: ViewerFocusTaskKey(isConnected: hub.isConnected, standalone: standalone, standaloneGridMode: standaloneGridMode, tabKind: activeTab.kind, target: target, resolvedBotId: resolvedBotId)) {
            guard hub.isConnected else { return }; let isGrid = standalone ? standaloneGridMode : activeTab.kind == .desktopGrid; let isSingle = standalone ? !standaloneGridMode : activeTab.kind == .desktop
            guard isGrid || isSingle else { await hub.reportViewerFocus(clientId: viewerClientId, clear: true); return }
            while !Task.isCancelled { if isGrid { await hub.reportViewerFocus(clientId: viewerClientId, botId: standalone ? "" : resolvedBotId, mode: "grid", targets: hub.desktopTargets.map(\.id)) } else { let label = hub.desktopTargets.first(where: { $0.id == target })?.name ?? target; await hub.reportViewerFocus(clientId: viewerClientId, botId: standalone ? "" : resolvedBotId, mode: "single", target: target, name: label) }; try? await Task.sleep(nanoseconds: 45_000_000_000) }
        }
        .onDisappear {
            if showText { showText = false }
            if draftFocused { draftFocused = false }
            if fileFullscreen { setFileFullscreen(false, animated: false) }
            if fsState.mode != .none || fsState.dismissedLandscapeAuto { applyFullscreen(.reset, animated: false) }
            let cid = viewerClientId; Task { await hub.reportViewerFocus(clientId: cid, clear: true) }
        }
    }
    private struct ViewerFocusTaskKey: Equatable {
        let isConnected: Bool
        let standalone: Bool
        let standaloneGridMode: Bool
        let tabKind: StageKind
        let target: String
        let resolvedBotId: String
    }
}

#if os(iOS)
private enum DesktopStageOverlayCover: Identifiable {
    case imageGallery(ImageGalleryPresentation)
    case htmlPreview(FullscreenMediaPreviewPresentation)

    var id: String {
        switch self {
        case let .imageGallery(pres): return "gallery:\(pres.id.uuidString)"
        case let .htmlPreview(pres): return "html:\(pres.id)"
        }
    }
}

private struct DesktopStageOverlayCoverContent: View {
    @Environment(HubStore.self) private var hub
    let cover: DesktopStageOverlayCover
    let palette: Palette
    let compact: Bool
    let verticalCompact: Bool
    let onDismissImageGallery: () -> Void
    let onDismissHtmlPreview: () -> Void

    var body: some View {
        switch cover {
        case let .imageGallery(pres):
            ImageGalleryViewer(presentation: pres, onClose: onDismissImageGallery)
                .environment(\.palette, Palette.dark)
                .environment(\.hubCompact, compact)
                .environment(\.hubVerticalCompact, verticalCompact)
                .environment(hub)
                .tint(Color.white)
                .buttonBorderShape(.capsule)
                .font(AppFont.font(.body))
                .dynamicTypeSize(...DynamicTypeSize.accessibility3)
                .preferredColorScheme(.dark)
        case let .htmlPreview(pres):
            HtmlArtifactPreviewOverlay(title: pres.title, mediaURL: pres.url, onClose: onDismissHtmlPreview)
                .environment(\.palette, palette)
                .environment(\.hubCompact, compact)
                .environment(\.hubVerticalCompact, verticalCompact)
                .environment(hub)
                .tint(palette.accent)
                .buttonBorderShape(.capsule)
                .font(AppFont.font(.body))
                .dynamicTypeSize(...DynamicTypeSize.accessibility3)
                .environment(\.colorScheme, palette.dark ? .dark : .light)
        }
    }
}
#endif

private struct DesktopStandaloneShell: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let isDesktopFullscreen: Bool
    let standaloneGridMode: Bool
    let inDedicatedWindow: Bool
    let isWide: Bool
    let target: String
    let remoteWindowVideoSize: (width: Int, height: Int)
    let draftFocused: Bool
    let fsMode: DesktopFullscreenMode
    let windowFsCtrl: PlatformWindowFullscreenController
    let stageBody: DesktopStageBodyView
    let onCloseView: () -> Void
    let onApplyFullscreen: (DesktopFullscreenAction) -> Void

    var body: some View {
        let desktopFullscreen = isDesktopFullscreen
        #if os(iOS)
        if desktopFullscreen {
            stageBody
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .hubStageFullscreenEdges(desktopFullscreen)
                .background(p.stage.ignoresSafeArea())
                .hubDesktopChromeHidden(true)
                .onKeyPress(.escape) {
                    guard !draftFocused else { return .ignored }
                    if fsMode == .display { onApplyFullscreen(.toggleDisplay) } else { onCloseView() }
                    return .handled
                }
        } else {
            NavigationStack {
                stageBody
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(p.page.ignoresSafeArea())
                    .navigationTitle(hub.t("stageAllScreens"))
                    .inlineNavTitle()
                    .hubStageNavigationBarBackground(p.page, visible: true)
                    .toolbar { standaloneStageToolbar }
                    .onKeyPress(.escape) {
                        guard !draftFocused else { return .ignored }
                        onCloseView()
                        return .handled
                    }
            }
        }
        #else
        let showDedicatedSpaceToolbar = inDedicatedWindow && !standaloneGridMode && !windowFsCtrl.currentWindowFullscreen
        let standaloneIgnoresSafeArea = DesktopWindowSizing.shouldIgnoreSafeArea(isFullScreen: desktopFullscreen && windowFsCtrl.currentWindowFullscreen)
        NavigationStack {
            stageBody
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .hubStageFullscreenEdges(standaloneIgnoresSafeArea)
                .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                .navigationTitle(standaloneGridMode ? hub.t("stageAllScreens") : "")
                .inlineNavTitle()
                .hubStageNavigationBarBackground(p.page, visible: !desktopFullscreen || showDedicatedSpaceToolbar)
                .hubDesktopChromeHidden(desktopFullscreen && !showDedicatedSpaceToolbar)
                .toolbar { standaloneStageToolbar }
                .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in onApplyFullscreen(.systemFullscreenChanged(isSystemFs)) }
                .hubDesktopWindowFit(
                    enabled: inDedicatedWindow && !standaloneGridMode,
                    hostKey: target,
                    videoWidth: remoteWindowVideoSize.width,
                    videoHeight: remoteWindowVideoSize.height,
                    preserveToolbar: showDedicatedSpaceToolbar
                )
                .onKeyPress(.escape) {
                    guard !draftFocused else { return .ignored }
                    if fsMode == .display { onApplyFullscreen(.toggleDisplay) } else { onCloseView() }
                    return .handled
                }
        }
        .hubStageFullscreenEdges(standaloneIgnoresSafeArea)
        #endif
    }

    private var remoteSpaceActionsDisabled: Bool {
        let cc = hub.desktopStream.controlClient
        return !cc.connected || cc.selfControl || cc.viewOnly || !cc.inputEnabled
    }

    @ToolbarContentBuilder
    private var standaloneStageToolbar: some ToolbarContent {
        if !isDesktopFullscreen {
            ToolbarItem(placement: .hubLeading) {
                Button { onCloseView() } label: {
                    Label(hub.t("closeDesktop"), systemImage: isWide ? "chevron.backward" : "xmark").labelStyle(.iconOnly)
                }
                .help(hub.t("closeDesktop"))
                .accessibilityLabel(hub.t("closeDesktop"))
                .accessibilityIdentifier("standalone.desktop.close")
            }
        }
        if inDedicatedWindow && !standaloneGridMode && !windowFsCtrl.currentWindowFullscreen {
            ToolbarItemGroup(placement: .hubTrailing) {
                DesktopRemoteSpaceToolbarItems(
                    disabled: remoteSpaceActionsDisabled,
                    onAction: { _ = hub.desktopStream.controlClient.sendSystemAction($0) }
                )
            }
        }
    }
}

private struct DesktopWideShell: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let resolvedBotId: String
    let stageState: BotStageState
    let activeTab: StageTab
    let hasBotSwitcher: Bool
    let canShowStageSideBySide: Bool
    let isDesktopFullscreen: Bool
    let fileFs: Bool
    let chromeHidden: Bool
    let showInlineToolbarTabs: Bool
    let hideWideDetailNavBar: Bool
    let toolbarTabMaxWidth: CGFloat
    let draftFocused: Bool
    let fsMode: DesktopFullscreenMode
    let windowFsCtrl: PlatformWindowFullscreenController
    let stageSplitMotion: HubStageSidebarMotionState
    @Binding var columnVisibility: NavigationSplitViewVisibility
    @Binding var detailPaneWidth: CGFloat
    @Binding var showHiddenFiles: Bool
    @Binding var filesRefreshSeq: Int
    let stageBody: DesktopStageBodyView
    let onCloseStage: () -> Void
    let onSwitchBot: (String) -> Void
    let onSetChatSidebar: (Bool) -> Void
    let onApplyFullscreen: (DesktopFullscreenAction) -> Void
    let onSetFileFullscreen: (Bool) -> Void

    private var isSidebarCollapsed: Bool { columnVisibility == .detailOnly || !canShowStageSideBySide }

    var body: some View {
        if platformStageWideUsesElasticSplit {
            elasticSplitBody
        } else {
            nativeSplitBody
        }
    }

    private var elasticSplitBody: some View {
        let desktopFullscreen = isDesktopFullscreen
        return NavigationStack {
            HubStageSplitContainer(columnVisibility: $columnVisibility, sidebarBackground: p.page, dividerColor: p.s2, accentColor: p.accent) {
                DesktopSidebarChatHost(resolvedBotId: resolvedBotId, closable: false, onSelectBot: onSwitchBot, onCloseSidebar: nil)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } detail: {
                VStack(spacing: 0) {
                    if !chromeHidden && !showInlineToolbarTabs {
                        DesktopStageTabBarHost(
                            resolvedBotId: resolvedBotId,
                            stageState: stageState,
                            activeTab: activeTab,
                            inToolbar: false,
                            toolbarTabMaxWidth: toolbarTabMaxWidth,
                            minBarHeight: hideWideDetailNavBar ? platformStageExpandedHeaderHeight : nil,
                            includeTrailingActions: hideWideDetailNavBar,
                            showHiddenFiles: $showHiddenFiles,
                            filesRefreshSeq: $filesRefreshSeq
                        )
                    }
                    stageBody
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .clipped()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .safeAreaInset(edge: .top, spacing: 0) {
                    if !chromeHidden && showInlineToolbarTabs { Rectangle().fill(p.s2).frame(height: 1) }
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                    guard showInlineToolbarTabs else { return }
                    let bucket = (nextWidth / 48).rounded() * 48
                    let maxStripWidth = CGFloat(max(stageState.tabs.count, 1)) * 216 + 40
                    let leadingReserve: CGFloat = isSidebarCollapsed ? (hasBotSwitcher ? 184 : 132) : 16
                    let trailingReserve: CGFloat = activeTab.kind == .files ? 64 : (activeTab.kind == .desktop ? 140 : 24)
                    let prevCap = detailPaneWidth > 0 ? max(160, detailPaneWidth - leadingReserve - trailingReserve) : 0
                    let nextCap = max(160, bucket - leadingReserve - trailingReserve)
                    let affectsTabs = detailPaneWidth == 0 || prevCap < maxStripWidth || nextCap < maxStripWidth
                    if affectsTabs && (detailPaneWidth == 0 || abs(bucket - detailPaneWidth) >= 48) { detailPaneWidth = bucket }
                }
            }
            .hubStageFullscreenEdges(desktopFullscreen)
            .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
            .navigationTitle("")
            .inlineNavTitle()
            .hubStageNavigationBarBackground(p.page, visible: !chromeHidden && !hideWideDetailNavBar)
            .hubDesktopChromeHidden(desktopFullscreen, hideNavBar: hideWideDetailNavBar || fileFs, hideWindowToolbar: fileFs)
            .hubRemoveSidebarToggle()
            .macSeamlessWindowToolbar()
            .toolbar { detailStageToolbar }
            .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in onApplyFullscreen(.systemFullscreenChanged(isSystemFs)) }
            .onKeyPress(.escape) {
                if fileFs { onSetFileFullscreen(false); return .handled }
                guard fsMode == .page, !draftFocused else { return .ignored }
                onApplyFullscreen(.togglePage)
                return .handled
            }
        }
    }

    private var nativeSplitBody: some View {
        let desktopFullscreen = isDesktopFullscreen
        return NavigationSplitView(columnVisibility: $columnVisibility) {
            DesktopSidebarChatHost(resolvedBotId: resolvedBotId, closable: false, onSelectBot: onSwitchBot, onCloseSidebar: nil)
                .environment(\.hubStageSidebarMotion, stageSplitMotion)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .safeAreaInset(edge: .top, spacing: 0) {
                    if !chromeHidden && showInlineToolbarTabs { Rectangle().fill(p.s2).frame(height: 1) }
                }
                .hubNativeElasticSplitColumn(HubSplitColumnLayout.stageChat, columnVisibility: $columnVisibility, motionState: stageSplitMotion, velocitySign: 1)
                .navigationTitle("")
                .inlineNavTitle()
                .hubRemoveSidebarToggle()
                .toolbar { sidebarStageToolbar }
        } detail: {
            NavigationStack {
                VStack(spacing: 0) {
                    if !chromeHidden && !showInlineToolbarTabs {
                        DesktopStageTabBarHost(
                            resolvedBotId: resolvedBotId,
                            stageState: stageState,
                            activeTab: activeTab,
                            inToolbar: false,
                            toolbarTabMaxWidth: toolbarTabMaxWidth,
                            minBarHeight: hideWideDetailNavBar ? platformStageExpandedHeaderHeight : nil,
                            includeTrailingActions: hideWideDetailNavBar,
                            showHiddenFiles: $showHiddenFiles,
                            filesRefreshSeq: $filesRefreshSeq
                        )
                    }
                    stageBody
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .clipped()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .safeAreaInset(edge: .top, spacing: 0) {
                    if !chromeHidden && showInlineToolbarTabs { Rectangle().fill(p.s2).frame(height: 1) }
                }
                .hubStageFullscreenEdges(desktopFullscreen)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                    guard showInlineToolbarTabs else { return }
                    if platformLiveSplitResizeActive && detailPaneWidth > 0 { return }
                    let bucket = (nextWidth / 48).rounded() * 48
                    let maxStripWidth = CGFloat(max(stageState.tabs.count, 1)) * 216 + 40
                    let leadingReserve: CGFloat = isSidebarCollapsed ? (platformIsTouch ? (hasBotSwitcher ? 216 : 156) : (hasBotSwitcher ? 184 : 132)) : 16
                    let trailingReserve: CGFloat = activeTab.kind == .files ? 64 : (activeTab.kind == .desktop ? 140 : 24)
                    let prevCap = detailPaneWidth > 0 ? max(160, detailPaneWidth - leadingReserve - trailingReserve) : 0
                    let nextCap = max(160, bucket - leadingReserve - trailingReserve)
                    let affectsTabs = detailPaneWidth == 0 || prevCap < maxStripWidth || nextCap < maxStripWidth
                    if affectsTabs && (detailPaneWidth == 0 || abs(bucket - detailPaneWidth) >= 48) { detailPaneWidth = bucket }
                }
                .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
                .navigationTitle("")
                .inlineNavTitle()
                .hubStageNavigationBarBackground(p.page, visible: !chromeHidden && !hideWideDetailNavBar)
                .hubDesktopChromeHidden(desktopFullscreen, hideNavBar: hideWideDetailNavBar || fileFs, hideWindowToolbar: fileFs)
                .hubRemoveSidebarToggle()
                .toolbar { detailStageToolbar }
            }
            .navigationSplitViewColumnWidth(min: HubSplitColumnLayout.stageChat.detailMinWidth, ideal: 760)
        }
        .navigationSplitViewStyle(.balanced)
        .hubRemoveSidebarToggle()
        .hubStageFullscreenEdges(desktopFullscreen)
        .background((desktopFullscreen ? p.stage : p.page).ignoresSafeArea())
        .macSeamlessWindowToolbar()
        .hubDesktopChromeHidden(desktopFullscreen, hideNavBar: fileFs, hideWindowToolbar: fileFs)
        .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in onApplyFullscreen(.systemFullscreenChanged(isSystemFs)) }
        .onKeyPress(.escape) {
            if fileFs { onSetFileFullscreen(false); return .handled }
            guard fsMode == .page, !draftFocused else { return .ignored }
            onApplyFullscreen(.togglePage)
            return .handled
        }
    }

    @ToolbarContentBuilder
    private var sidebarStageToolbar: some ToolbarContent {
        HubSidebarStageToolbar(visible: !isSidebarCollapsed, hasSwitcher: hasBotSwitcher) {
            Button { onCloseStage() } label: { Label(hub.t("backToChat"), systemImage: "chevron.backward").labelStyle(.iconOnly) }.help(hub.t("backToChat")).accessibilityLabel(hub.t("backToChat"))
        } switcher: {
            StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in onSwitchBot(nextId) }
        } toggle: {
            Button { onSetChatSidebar(false) } label: { Label(hub.t("stageToggleSidebar"), systemImage: "sidebar.leading").labelStyle(.iconOnly) }.help(hub.t("stageToggleSidebar")).accessibilityLabel(hub.t("stageToggleSidebar"))
        }
    }

    @ToolbarContentBuilder
    private var detailStageToolbar: some ToolbarContent {
        if !isDesktopFullscreen {
            if isSidebarCollapsed || platformStageWideUsesElasticSplit {
                let sidebarToggleIcon = canShowStageSideBySide ? "sidebar.leading" : "bubble.left.and.bubble.right"
                let sidebarToggleLabel = hub.t(canShowStageSideBySide ? "stageToggleSidebar" : "deskChatSidebar")
                if hasBotSwitcher {
                    HubSplitLeadingToolbar {
                        Button { onCloseStage() } label: { Label(hub.t("backToChat"), systemImage: "chevron.backward").labelStyle(.iconOnly) }.help(hub.t("backToChat")).accessibilityLabel(hub.t("backToChat"))
                    } second: {
                        StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in onSwitchBot(nextId) }
                    } third: {
                        Button { onSetChatSidebar(isSidebarCollapsed) } label: { Label(sidebarToggleLabel, systemImage: sidebarToggleIcon).labelStyle(.iconOnly) }.help(sidebarToggleLabel).accessibilityLabel(sidebarToggleLabel).accessibilityIdentifier("stage.chatSidebarToggle")
                    }
                } else {
                    HubSplitLeadingToolbar {
                        Button { onCloseStage() } label: { Label(hub.t("backToChat"), systemImage: "chevron.backward").labelStyle(.iconOnly) }.help(hub.t("backToChat")).accessibilityLabel(hub.t("backToChat"))
                    } second: {
                        Button { onSetChatSidebar(isSidebarCollapsed) } label: { Label(sidebarToggleLabel, systemImage: sidebarToggleIcon).labelStyle(.iconOnly) }.help(sidebarToggleLabel).accessibilityLabel(sidebarToggleLabel).accessibilityIdentifier("stage.chatSidebarToggle")
                    }
                }
                if showInlineToolbarTabs {
                    HubLeadingToolbarSpacer()
                }
            }
            if showInlineToolbarTabs {
                ToolbarItem(placement: .hubStageTabs) {
                    DesktopStageTabBarHost(
                        resolvedBotId: resolvedBotId,
                        stageState: stageState,
                        activeTab: activeTab,
                        inToolbar: true,
                        toolbarTabMaxWidth: toolbarTabMaxWidth,
                        minBarHeight: nil,
                        includeTrailingActions: false,
                        showHiddenFiles: $showHiddenFiles,
                        filesRefreshSeq: $filesRefreshSeq
                    )
                }
                .hubSharedBackgroundHidden()
            }
            if activeTab.kind == .files && !hideWideDetailNavBar {
                ToolbarItemGroup(placement: .hubTrailing) {
                    DesktopStageTrailingActions(showHiddenFiles: $showHiddenFiles, filesRefreshSeq: $filesRefreshSeq)
                }
            } else if activeTab.kind == .desktop && !hideWideDetailNavBar {
                let cc = hub.desktopStream.controlClient
                let disabled = !cc.connected || cc.selfControl || cc.viewOnly || !cc.inputEnabled
                ToolbarItemGroup(placement: .hubTrailing) {
                    DesktopRemoteSpaceToolbarItems(
                        disabled: disabled,
                        onAction: { _ = hub.desktopStream.controlClient.sendSystemAction($0) }
                    )
                }
            }
        }
    }
}

private struct DesktopCompactShell: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let resolvedBotId: String
    let stageState: BotStageState
    let activeTab: StageTab
    let hasBotSwitcher: Bool
    let isDesktopFullscreen: Bool
    let fileFs: Bool
    let chromeHidden: Bool
    let toolbarTabMaxWidth: CGFloat
    let draftFocused: Bool
    let fsMode: DesktopFullscreenMode
    let windowFsCtrl: PlatformWindowFullscreenController
    @Binding var showChatSheet: Bool
    @Binding var showHiddenFiles: Bool
    @Binding var filesRefreshSeq: Int
    let stageBody: DesktopStageBodyView
    let onCloseStage: () -> Void
    let onSwitchBot: (String) -> Void
    let onApplyFullscreen: (DesktopFullscreenAction) -> Void
    let onSetFileFullscreen: (Bool) -> Void

    var body: some View {
        let desktopFullscreen = isDesktopFullscreen
        NavigationStack {
            VStack(spacing: 0) {
                if !chromeHidden {
                    DesktopStageTabBarHost(
                        resolvedBotId: resolvedBotId,
                        stageState: stageState,
                        activeTab: activeTab,
                        inToolbar: false,
                        toolbarTabMaxWidth: toolbarTabMaxWidth,
                        minBarHeight: nil,
                        includeTrailingActions: false,
                        showHiddenFiles: $showHiddenFiles,
                        filesRefreshSeq: $filesRefreshSeq
                    )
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
            .hubStageNavigationBarBackground(p.page, visible: !chromeHidden)
            .hubDesktopChromeHidden(desktopFullscreen, hideNavBar: fileFs, hideWindowToolbar: fileFs)
            .toolbar { compactStageToolbar }
            .hubBindWindowFullscreen(controller: windowFsCtrl) { isSystemFs in onApplyFullscreen(.systemFullscreenChanged(isSystemFs)) }
            .onKeyPress(.escape) {
                if fileFs { onSetFileFullscreen(false); return .handled }
                guard fsMode == .page, !draftFocused else { return .ignored }
                onApplyFullscreen(.togglePage)
                return .handled
            }
        }
        .hubStageFullscreenEdges(desktopFullscreen)
    }

    @ToolbarContentBuilder
    private var compactStageToolbar: some ToolbarContent {
        if !isDesktopFullscreen {
            if hasBotSwitcher {
                HubSplitLeadingToolbar(capsuleSlot: 3) {
                    Button { onCloseStage() } label: { Label(hub.t("close"), systemImage: "xmark").labelStyle(.iconOnly) }.help(hub.t("close")).accessibilityLabel(hub.t("close"))
                } second: {
                    Button { showChatSheet = true } label: { Label(hub.t("deskChatSidebar"), systemImage: showChatSheet ? "bubble.left.and.bubble.right.fill" : "bubble.left.and.bubble.right").labelStyle(.iconOnly) }.help(hub.t("deskChatSidebar")).accessibilityLabel(hub.t("deskChatSidebar"))
                } third: {
                    StageBotSwitcher(selectedBotId: resolvedBotId) { nextId in onSwitchBot(nextId) }
                }
            } else {
                HubSplitLeadingToolbar {
                    Button { onCloseStage() } label: { Label(hub.t("close"), systemImage: "xmark").labelStyle(.iconOnly) }.help(hub.t("close")).accessibilityLabel(hub.t("close"))
                } second: {
                    Button { showChatSheet = true } label: { Label(hub.t("deskChatSidebar"), systemImage: showChatSheet ? "bubble.left.and.bubble.right.fill" : "bubble.left.and.bubble.right").labelStyle(.iconOnly) }.help(hub.t("deskChatSidebar")).accessibilityLabel(hub.t("deskChatSidebar"))
                }
            }
            if activeTab.kind == .files {
                ToolbarItemGroup(placement: .hubTrailing) {
                    DesktopStageTrailingActions(showHiddenFiles: $showHiddenFiles, filesRefreshSeq: $filesRefreshSeq)
                }
            } else if activeTab.kind == .desktop {
                let cc = hub.desktopStream.controlClient
                let disabled = !cc.connected || cc.selfControl || cc.viewOnly || !cc.inputEnabled
                ToolbarItemGroup(placement: .hubTrailing) {
                    DesktopRemoteSpaceToolbarItems(
                        disabled: disabled,
                        onAction: { _ = hub.desktopStream.controlClient.sendSystemAction($0) }
                    )
                }
            }
        }
    }
}

private struct DesktopStageBodyView: View {
    let standalone: Bool
    let inDedicatedWindow: Bool
    @Binding var standaloneGridMode: Bool
    let isWide: Bool
    let resolvedBotId: String
    let stageState: BotStageState
    let activeTab: StageTab
    let hasDesktopTab: Bool
    let isDesktopFullscreen: Bool
    let isFileFullscreen: Bool
    let stageSafeInsets: EdgeInsets
    let targets: [DesktopTarget]
    let isSelfControlTarget: Bool
    let otherNonSelfTargets: [DesktopTarget]
    let streamCtrl: H264StreamController
    let desktopReconnectSeq: Int
    let filesRefreshSeq: Int
    let fsMode: DesktopFullscreenMode
    @Binding var target: String
    @Binding var streaming: Bool
    @Binding var showText: Bool
    @Binding var draft: String
    @Binding var pointerMode: DesktopPointerMode
    @Binding var streamMode: StageDesktopCanvas.StreamMode
    @Binding var sessionState: DesktopSessionState
    @Binding var captureShortcuts: Bool
    @Binding var fallbackImage: PlatformImage?
    @Binding var frameFps: Int
    @Binding var error: String
    @Binding var draftFocused: Bool
    @Binding var showHiddenFiles: Bool
    @Binding var switchingTerminalTabId: String?
    let onCloseView: () -> Void
    let onApplyFullscreen: (DesktopFullscreenAction, Bool) -> Void
    let onOpenStandaloneDesktopWindow: (String?) -> Void
    let onSetFileFullscreen: (Bool) -> Void
    let onOpenChatSidebar: () -> Void

    var body: some View {
        if standalone {
            DesktopStandaloneBodyView(
                inDedicatedWindow: inDedicatedWindow,
                standaloneGridMode: $standaloneGridMode,
                isWide: isWide,
                isDesktopFullscreen: isDesktopFullscreen,
                stageSafeInsets: stageSafeInsets,
                targets: targets,
                isSelfControlTarget: isSelfControlTarget,
                otherNonSelfTargets: otherNonSelfTargets,
                streamCtrl: streamCtrl,
                desktopReconnectSeq: desktopReconnectSeq,
                fsMode: fsMode,
                target: $target,
                streaming: $streaming,
                showText: $showText,
                draft: $draft,
                pointerMode: $pointerMode,
                streamMode: $streamMode,
                sessionState: $sessionState,
                captureShortcuts: $captureShortcuts,
                fallbackImage: $fallbackImage,
                frameFps: $frameFps,
                error: $error,
                draftFocused: $draftFocused,
                onCloseView: onCloseView,
                onApplyFullscreen: onApplyFullscreen,
                onOpenDedicatedTargetWindow: { dest in onOpenStandaloneDesktopWindow(dest) }
            )
        } else {
            DesktopTabbedBodyView(
                isWide: isWide,
                resolvedBotId: resolvedBotId,
                stageState: stageState,
                activeTab: activeTab,
                hasDesktopTab: hasDesktopTab,
                isDesktopFullscreen: isDesktopFullscreen,
                isFileFullscreen: isFileFullscreen,
                stageSafeInsets: stageSafeInsets,
                targets: targets,
                isSelfControlTarget: isSelfControlTarget,
                otherNonSelfTargets: otherNonSelfTargets,
                streamCtrl: streamCtrl,
                desktopReconnectSeq: desktopReconnectSeq,
                filesRefreshSeq: filesRefreshSeq,
                fsMode: fsMode,
                target: $target,
                streaming: $streaming,
                showText: $showText,
                draft: $draft,
                pointerMode: $pointerMode,
                streamMode: $streamMode,
                sessionState: $sessionState,
                captureShortcuts: $captureShortcuts,
                fallbackImage: $fallbackImage,
                frameFps: $frameFps,
                error: $error,
                draftFocused: $draftFocused,
                showHiddenFiles: $showHiddenFiles,
                switchingTerminalTabId: $switchingTerminalTabId,
                onApplyFullscreen: onApplyFullscreen,
                onOpenStandaloneDesktopWindow: { onOpenStandaloneDesktopWindow(nil) },
                onSetFileFullscreen: onSetFileFullscreen,
                onOpenChatSidebar: onOpenChatSidebar
            )
        }
    }
}

private struct DesktopStandaloneBodyView: View {
    let inDedicatedWindow: Bool
    @Binding var standaloneGridMode: Bool
    let isWide: Bool
    let isDesktopFullscreen: Bool
    let stageSafeInsets: EdgeInsets
    let targets: [DesktopTarget]
    let isSelfControlTarget: Bool
    let otherNonSelfTargets: [DesktopTarget]
    let streamCtrl: H264StreamController
    let desktopReconnectSeq: Int
    let fsMode: DesktopFullscreenMode
    @Binding var target: String
    @Binding var streaming: Bool
    @Binding var showText: Bool
    @Binding var draft: String
    @Binding var pointerMode: DesktopPointerMode
    @Binding var streamMode: StageDesktopCanvas.StreamMode
    @Binding var sessionState: DesktopSessionState
    @Binding var captureShortcuts: Bool
    @Binding var fallbackImage: PlatformImage?
    @Binding var frameFps: Int
    @Binding var error: String
    @Binding var draftFocused: Bool
    let onCloseView: () -> Void
    let onApplyFullscreen: (DesktopFullscreenAction, Bool) -> Void
    let onOpenDedicatedTargetWindow: (String) -> Void

    var body: some View {
        if standaloneGridMode {
            StageDesktopGridView(
                isActive: true,
                inWideStage: isWide,
                onOpenScreen: { dest, _, _ in
                    if !inDedicatedWindow && platformPrefersDedicatedDesktopWindow {
                        onOpenDedicatedTargetWindow(dest)
                    } else {
                        target = dest
                        standaloneGridMode = false
                    }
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
                onSelectTarget: { nextTarget in target = nextTarget },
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
                fullscreenMode: fsMode == .display ? .display : .page,
                fullscreenSafeInsets: isDesktopFullscreen ? stageSafeInsets : EdgeInsets(),
                onTogglePageFullscreen: onCloseView,
                onToggleDisplayFullscreen: { onApplyFullscreen(.toggleDisplay, true) },
                standalone: true,
                allTargets: targets,
                onOpenAllScreens: {
                    onApplyFullscreen(.reset, false)
                    standaloneGridMode = true
                },
                onCloseStandalone: onCloseView,
                reconnectSeq: desktopReconnectSeq
            )
        }
    }
}

private struct DesktopTabbedBodyView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let isWide: Bool
    let resolvedBotId: String
    let stageState: BotStageState
    let activeTab: StageTab
    let hasDesktopTab: Bool
    let isDesktopFullscreen: Bool
    let isFileFullscreen: Bool
    let stageSafeInsets: EdgeInsets
    let targets: [DesktopTarget]
    let isSelfControlTarget: Bool
    let otherNonSelfTargets: [DesktopTarget]
    let streamCtrl: H264StreamController
    let desktopReconnectSeq: Int
    let filesRefreshSeq: Int
    let fsMode: DesktopFullscreenMode
    @Binding var target: String
    @Binding var streaming: Bool
    @Binding var showText: Bool
    @Binding var draft: String
    @Binding var pointerMode: DesktopPointerMode
    @Binding var streamMode: StageDesktopCanvas.StreamMode
    @Binding var sessionState: DesktopSessionState
    @Binding var captureShortcuts: Bool
    @Binding var fallbackImage: PlatformImage?
    @Binding var frameFps: Int
    @Binding var error: String
    @Binding var draftFocused: Bool
    @Binding var showHiddenFiles: Bool
    @Binding var switchingTerminalTabId: String?
    let onApplyFullscreen: (DesktopFullscreenAction, Bool) -> Void
    let onOpenStandaloneDesktopWindow: () -> Void
    let onSetFileFullscreen: (Bool) -> Void
    let onOpenChatSidebar: () -> Void

    var body: some View {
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
                        let cleaned = nextTarget.trimmingCharacters(in: .whitespacesAndNewlines)
                        let resolved = cleaned.isEmpty ? "local" : cleaned
                        target = resolved
                        let label = targets.first(where: { $0.id == resolved }).map { hub.desktopTargetDisplayName($0) } ?? hub.t("stageDesktopTab")
                        let nextTab = StageStateOps.desktopTab(target: resolved, title: label)
                        if activeTab.kind == .desktop {
                            router.replaceStageTab(botId: resolvedBotId, oldTabId: activeTab.id, with: nextTab)
                        } else {
                            router.openStage(botId: resolvedBotId, tab: nextTab, replaceNew: false)
                        }
                        if router.desktop?.target != resolved { router.desktop?.target = resolved }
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
                    fullscreenMode: fsMode,
                    fullscreenSafeInsets: isDesktopFullscreen ? stageSafeInsets : EdgeInsets(),
                    onTogglePageFullscreen: onOpenStandaloneDesktopWindow,
                    onToggleDisplayFullscreen: { onApplyFullscreen(.toggleDisplay, true) },
                    allTargets: targets,
                    reconnectSeq: desktopReconnectSeq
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
                                defer { if switchingTerminalTabId == termTab.id { switchingTerminalTabId = nil } }
                                do {
                                    let term = try await hub.createTerminalSession(botId: resolvedBotId, taskId: taskId, target: nextTarget)
                                    let nextTab = StageStateOps.terminalTab(session: term, defaultTitle: hub.t("stageTerminalTab"))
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
                        let nextTab = StageStateOps.browserTab(target: nextTarget, port: nextPort, deviceName: devName, title: svcTitle, path: nextPath, botId: resolvedBotId, defaultTitle: hub.t("stageBrowserTab"))
                        router.openStage(botId: resolvedBotId, tab: nextTab, replaceNew: false)
                    }
                )
                .opacity(activeTab.id == browserTab.id ? 1 : 0)
                .allowsHitTesting(activeTab.id == browserTab.id)
                .accessibilityHidden(activeTab.id != browserTab.id)
            }
            DesktopActiveTabView(
                resolvedBotId: resolvedBotId,
                activeTab: activeTab,
                isFileFullscreen: isFileFullscreen,
                filesRefreshSeq: filesRefreshSeq,
                target: $target,
                showHiddenFiles: $showHiddenFiles,
                onSetFileFullscreen: onSetFileFullscreen,
                onOpenChatSidebar: onOpenChatSidebar
            )
        }
    }
}

private struct DesktopActiveTabView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let resolvedBotId: String
    let activeTab: StageTab
    let isFileFullscreen: Bool
    let filesRefreshSeq: Int
    @Binding var target: String
    @Binding var showHiddenFiles: Bool
    let onSetFileFullscreen: (Bool) -> Void
    let onOpenChatSidebar: () -> Void

    var body: some View {
        if activeTab.kind == .desktopGrid {
            StageDesktopGridView(
                isActive: true,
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
                    let botTarget = hub.bot(for: resolvedBotId)?.desktopTarget
                    let dest = explicitTarget ?? (botTarget?.isEmpty == false ? botTarget! : nil) ?? (hub.activeDesktopTarget.target.isEmpty ? "local" : hub.activeDesktopTarget.target)
                    target = dest
                    let tab = StageStateOps.desktopTab(target: dest, title: label ?? hub.t("stageDesktopTab"))
                    router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                },
                onOpenBrowser: { nextTarget, nextPort, devName, svcTitle, nextPath in
                    let tab = StageStateOps.browserTab(target: nextTarget, port: nextPort, deviceName: devName, title: svcTitle, path: nextPath, botId: resolvedBotId, defaultTitle: hub.t("stageBrowserTab"))
                    router.openStage(botId: resolvedBotId, tab: tab, replaceNew: true)
                },
                onOpenTask: { task in router.openTask(botId: resolvedBotId, task: task, replaceNew: true) },
                onOpenRipple: { ripple in router.openRipple(botId: resolvedBotId, ripple: ripple, replaceNew: true) }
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
        } else if activeTab.kind == .file, (activeTab.isMediaFile || hub.supports("stage.files")) {
            StageFilePreviewView(
                botId: resolvedBotId,
                filePath: activeTab.path ?? "",
                mediaAttachmentURL: activeTab.isMediaFile ? activeTab.url : nil,
                mediaTitle: activeTab.isMediaFile ? activeTab.title : nil,
                inWideStage: false,
                isFullscreen: isFileFullscreen,
                onToggleFullscreen: { onSetFileFullscreen(!isFileFullscreen) },
                onQuotePath: { relPath in
                    hub.insertIntoChat("@\(relPath) ", botId: resolvedBotId)
                    onOpenChatSidebar()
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
            StageTaskView(botId: resolvedBotId, taskId: tid, inWideStage: false)
                .hubMarkdownFileLinks(botId: resolvedBotId)
                .id("task:\(resolvedBotId):\(tid)")
        } else if activeTab.kind == .ripple {
            let rid = activeTab.rippleId ?? (activeTab.id.hasPrefix("ripple:") ? String(activeTab.id.dropFirst(7)) : activeTab.id)
            StageRippleView(botId: resolvedBotId, rippleId: rid, inWideStage: false)
                .hubMarkdownFileLinks(botId: resolvedBotId)
                .id("ripple:\(resolvedBotId):\(rid)")
        } else if activeTab.kind != .desktop && activeTab.kind != .terminal && activeTab.kind != .browser {
            HubEmptyState(
                activeTab.title,
                systemImage: StageStateOps.symbolName(for: activeTab.kind, rawKind: activeTab.rawKind),
                description: hub.t("stagePlaceholderDesc", ["kind": activeTab.rawKind])
            )
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(p.page)
        }
    }
}

private struct DesktopStageTabBarHost: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let resolvedBotId: String
    let stageState: BotStageState
    let activeTab: StageTab
    let inToolbar: Bool
    let toolbarTabMaxWidth: CGFloat
    let minBarHeight: CGFloat?
    let includeTrailingActions: Bool
    @Binding var showHiddenFiles: Bool
    @Binding var filesRefreshSeq: Int

    var body: some View {
        let onSelectTab: (String) -> Void = { tabId in
            router.selectStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
        }
        let onCloseTab: (String) -> Void = { tabId in
            if let closing = stageState.tabs.first(where: { $0.id == tabId }),
               closing.kind == .terminal,
               let termId = closing.terminalId ?? (closing.id.hasPrefix("terminal:") ? String(closing.id.dropFirst(9)) : nil),
               !termId.isEmpty { hub.deleteTerminalSession(termId: termId) }
            router.closeStageTab(botId: resolvedBotId, tabId: tabId, newTabTitle: hub.t("stageNewTab"))
        }
        let onNewTab: () -> Void = {
            let tab = StageStateOps.newTab(title: hub.t("stageNewTab"))
            router.openStage(botId: resolvedBotId, tab: tab, replaceNew: false)
        }
        if includeTrailingActions && activeTab.kind == .files {
            StageTabBar(tabs: stageState.tabs, activeTabId: activeTab.id, inCard: false, inToolbar: inToolbar, maxToolbarWidth: inToolbar ? toolbarTabMaxWidth : nil, minBarHeight: minBarHeight, onSelect: onSelectTab, onClose: onCloseTab, onNewTab: onNewTab) {
                DesktopStageTrailingActions(showHiddenFiles: $showHiddenFiles, filesRefreshSeq: $filesRefreshSeq)
                    .hubTouchTarget()
            }
        } else {
            StageTabBar(tabs: stageState.tabs, activeTabId: activeTab.id, inCard: false, inToolbar: inToolbar, maxToolbarWidth: inToolbar ? toolbarTabMaxWidth : nil, minBarHeight: minBarHeight, onSelect: onSelectTab, onClose: onCloseTab, onNewTab: onNewTab)
        }
    }
}

private struct DesktopRemoteSpaceToolbarItems: View {
    @Environment(HubStore.self) private var hub
    let disabled: Bool
    let onAction: (DesktopRemoteSystemAction) -> Void

    var body: some View {
        Button {
            onAction(.spaceLeft)
        } label: {
            Label(hub.t("deskSpaceLeft"), systemImage: DesktopRemoteSystemAction.spaceLeft.systemImage)
                .labelStyle(.iconOnly)
        }
        .help(platformRemoteSpaceTooltip(hub.t("deskSpaceLeft"), shortcut: DesktopRemoteSystemAction.spaceLeft.macShortcutHint))
        .accessibilityLabel(hub.t("deskSpaceLeft"))
        .accessibilityIdentifier("desktop.toolbar.spaceLeft")
        .disabled(disabled)

        Button {
            onAction(.missionControl)
        } label: {
            Label(hub.t("deskMissionControl"), systemImage: DesktopRemoteSystemAction.missionControl.systemImage)
                .labelStyle(.iconOnly)
        }
        .help(platformRemoteSpaceTooltip(hub.t("deskMissionControl"), shortcut: DesktopRemoteSystemAction.missionControl.macShortcutHint))
        .accessibilityLabel(hub.t("deskMissionControl"))
        .accessibilityIdentifier("desktop.toolbar.missionControl")
        .disabled(disabled)

        Button {
            onAction(.spaceRight)
        } label: {
            Label(hub.t("deskSpaceRight"), systemImage: DesktopRemoteSystemAction.spaceRight.systemImage)
                .labelStyle(.iconOnly)
        }
        .help(platformRemoteSpaceTooltip(hub.t("deskSpaceRight"), shortcut: DesktopRemoteSystemAction.spaceRight.macShortcutHint))
        .accessibilityLabel(hub.t("deskSpaceRight"))
        .accessibilityIdentifier("desktop.toolbar.spaceRight")
        .disabled(disabled)
    }
}

private struct DesktopStageTrailingActions: View {
    @Environment(HubStore.self) private var hub
    @Binding var showHiddenFiles: Bool
    @Binding var filesRefreshSeq: Int

    var body: some View {
        Menu {
            Toggle(isOn: $showHiddenFiles) { Label(hub.t("showHiddenFiles"), systemImage: "eye") }
            Button { filesRefreshSeq += 1 } label: { Label(hub.t("refreshFiles"), systemImage: "arrow.clockwise") }
        } label: {
            Label(hub.t("moreActions"), systemImage: "ellipsis.circle").labelStyle(.iconOnly)
        }
        .menuIndicator(.hidden)
        .accessibilityLabel(hub.t("moreActions"))
        .help(hub.t("moreActions"))
    }
}

private struct DesktopSidebarChatHost: View {
    @Environment(HubStore.self) private var hub
    let resolvedBotId: String
    let closable: Bool
    let onSelectBot: (String) -> Void
    let onCloseSidebar: (() -> Void)?

    var body: some View {
        if !resolvedBotId.isEmpty {
            ChatView(
                botId: resolvedBotId,
                inDesktopSidebar: true,
                onSelectBot: onSelectBot,
                onCloseSidebar: closable ? onCloseSidebar : nil
            )
        } else {
            HubSheetScaffold(
                title: hub.t("deskChatSidebar"),
                onClose: closable ? onCloseSidebar : nil
            ) {
                HubEmptyState(hub.t("noBotsYet"), systemImage: "bubble.left.and.bubble.right")
            }
        }
    }
}
