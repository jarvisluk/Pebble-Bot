import SwiftUI
private struct HubAppCommands: Commands {
    var hub: HubStore
    var body: some Commands {
        SidebarCommands()
        CommandGroup(replacing: .appSettings) {
            Button(hub.t("settings")) { NotificationCenter.default.post(name: .hubOpenSettings, object: nil) }.keyboardShortcut(",", modifiers: .command)
        }
        CommandGroup(replacing: .newItem) {
            Button(hub.t("newBot")) { NotificationCenter.default.post(name: .hubNewBot, object: nil) }.keyboardShortcut("n", modifiers: .command).disabled(!hub.isConnected)
            Button(hub.t("searchBot")) { NotificationCenter.default.post(name: .hubFocusSearch, object: nil) }.keyboardShortcut("k", modifiers: .command)
            Button(hub.t("remoteDesktop")) { NotificationCenter.default.post(name: .hubOpenDesktop, object: nil) }.keyboardShortcut("d", modifiers: [.command, .shift]).disabled(!hub.isConnected)
        }
        CommandGroup(after: .textEditing) {
            Button(hub.t("chatSearch")) { NotificationCenter.default.post(name: .hubFocusChatSearch, object: nil) }.keyboardShortcut("f", modifiers: .command)
        }
        CommandMenu(hub.t("deskRemoteSpaces")) {
            let spaceDisabled = !hub.desktopStream.controlClient.connected
                || hub.desktopStream.controlClient.selfControl
                || hub.desktopStream.controlClient.viewOnly
                || !hub.desktopStream.controlClient.inputEnabled
            Button(hub.t("deskSpaceLeft")) {
                _ = hub.desktopStream.controlClient.sendSpaceLeft()
            }
            .keyboardShortcut(.leftArrow, modifiers: [.control, .option, .command])
            .disabled(spaceDisabled)
            Button(hub.t("deskSpaceRight")) {
                _ = hub.desktopStream.controlClient.sendSpaceRight()
            }
            .keyboardShortcut(.rightArrow, modifiers: [.control, .option, .command])
            .disabled(spaceDisabled)
            Button(hub.t("deskMissionControl")) {
                _ = hub.desktopStream.controlClient.sendMissionControl()
            }
            .keyboardShortcut(.upArrow, modifiers: [.control, .option, .command])
            .disabled(spaceDisabled)
        }
        #if os(macOS)
        CommandGroup(after: .windowList) {
            Button("Pebble") { NotificationCenter.default.post(name: .hubOpenMainWindow, object: nil) }.keyboardShortcut("0", modifiers: .command)
        }
        #endif
    }
}
@main
struct PebbleApp: App {
    #if os(iOS)
    private let regressionConfig: RegressionLaunchConfig?
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var hub: HubStore; @State private var router: Router
    init() {
        ensureNetworkRoamMonitorStarted()
        let reg = RegressionLaunchConfig.fromProcessEnvironment(); self.regressionConfig = reg
        let initialTheme = reg?.initialRoute?.theme ?? reg?.theme; let initialLang = reg?.initialRoute?.lang ?? reg?.lang
        _hub = State(initialValue: HubStore(autoConnect: reg == nil, managedMode: false, ephemeralPrefs: reg != nil, initialThemePref: initialTheme, initialLangPref: initialLang))
        let r = Router(persistSelectedBot: reg == nil)
        if let initialRoute = reg?.initialRoute { r.pendingDeepLink = initialRoute }
        _router = State(initialValue: r)
    }
    var body: some Scene {
        WindowGroup {
            RootView(regressionConfig: regressionConfig)
                .dynamicTypeSize(...DynamicTypeSize.accessibility3)
                .hubTrackWindowVisibility()
                .hubApplyTheme(hub.themePref)
                .environment(hub)
                .environment(router)
                .environment(\.pebbleEnergyBudget, PebbleEnergyBudget.shared)
                .environment(\.pebbleEnergyTier, PebbleEnergyBudget.shared.tier)
                .environment(\.pebbleStageAnimationsActive, PebbleEnergyBudget.shared.allowsPrimaryAnimation)
                .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
        }
        .commands { HubAppCommands(hub: hub) }
    }
    #elseif os(macOS)
    private let regressionConfig: RegressionLaunchConfig?
    @NSApplicationDelegateAdaptor(MacAppDelegate.self) private var appDelegate
    @State private var hub: HubStore; @State private var host = DesktopHostManager.shared; @State private var router: Router; @State private var runtime: MacAppRuntime
    init() {
        let reg = RegressionLaunchConfig.fromProcessEnvironment(); self.regressionConfig = reg
        MacSingleInstanceGuard.shared.acquireOrExitExistingInstance(isRegressionMode: reg != nil)
        ensureNetworkRoamMonitorStarted()
        if reg == nil { DesktopHostManager.shared.startDaemonIfNeeded() }
        let initialTheme = reg?.initialRoute?.theme ?? reg?.theme; let initialLang = reg?.initialRoute?.lang ?? reg?.lang
        let store = HubStore(autoConnect: false, managedMode: true, ephemeralPrefs: reg != nil, initialThemePref: initialTheme, initialLangPref: initialLang)
        let r = Router(persistSelectedBot: reg == nil)
        if let initialRoute = reg?.initialRoute { r.pendingDeepLink = initialRoute }
        let rt = MacAppRuntime(hub: store, host: DesktopHostManager.shared, router: r, regressionConfig: reg)
        _hub = State(initialValue: store)
        _router = State(initialValue: r)
        _runtime = State(initialValue: rt)
        rt.bind(appDelegate: appDelegate)
    }
    var body: some Scene {
        Settings { EmptyView() }
            .commands { HubAppCommands(hub: hub) }
    }
    #endif
}
#if os(macOS)
private struct MacStandaloneDesktopWindowView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.dismissWindow) private var dismissWindow
    let targetKey: String
    var onCloseWindow: (() -> Void)? = nil

    var body: some View {
        let dark = PlatformAppearance.shared.resolvedDark(themePref: hub.themePref)
        let palette = Palette.resolved(dark: dark)
        let resolvedScheme: ColorScheme = dark ? .dark : .light
        DesktopView(
            initialTarget: targetKey,
            standalone: true,
            inDedicatedWindow: true,
            onClose: {
                let normalizedKey = DesktopWindowSizing.normalizeHostKey(targetKey)
                DesktopWindowSizing.dismissRemoteDesktopWindowSafely(hostKey: normalizedKey) {
                    if let onCloseWindow {
                        onCloseWindow()
                    } else {
                        dismissWindow(id: "remote-desktop", value: normalizedKey)
                    }
                }
            }
        )
        .frame(minWidth: 320, minHeight: 240)
        .tint(palette.accent)
        .buttonBorderShape(.capsule)
        .font(AppFont.font(.body))
        .dynamicTypeSize(...DynamicTypeSize.accessibility3)
        .environment(\.palette, palette)
        .environment(\.hubCompact, false)
        .environment(\.colorScheme, resolvedScheme)
        .hubTrackWindowVisibility()
        .hubApplyTheme(hub.themePref)
    }
}

@MainActor
private final class MacManagedWindowDelegate: NSObject, NSWindowDelegate {
    var onFrameChange: ((NSWindow, Bool) -> Void)?
    var onWillClose: ((NSWindow) -> Void)?
    func windowDidMove(_ notification: Notification) {
        guard let win = notification.object as? NSWindow else { return }
        onFrameChange?(win, false)
    }
    func windowDidResize(_ notification: Notification) {
        guard let win = notification.object as? NSWindow else { return }
        onFrameChange?(win, false)
    }
    func windowDidEndLiveResize(_ notification: Notification) {
        guard let win = notification.object as? NSWindow else { return }
        onFrameChange?(win, true)
    }
    func windowWillClose(_ notification: Notification) {
        guard let win = notification.object as? NSWindow else { return }
        onWillClose?(win)
    }
}

/// Process-lifetime macOS runtime that keeps daemon sync, SSE, notifications, menu bar badges,
/// and deep links active while allowing the main `NSWindow` + `NSHostingController` + `AG::Graph`
/// to be completely destroyed when closed to the menu bar (dropping idle RAM to ~20-30 MB / 0% CPU).
@MainActor @Observable
final class MacAppRuntime {
    let hub: HubStore
    let host: DesktopHostManager
    let router: Router
    let regressionConfig: RegressionLaunchConfig?
    let visibility: MacWindowVisibilityMonitor
    var showMacUnbox = false
    var showMacPermsUnbox = false
    @ObservationIgnored private var pendingJoinInvite: (link: String, token: String)? = nil
    @ObservationIgnored private weak var appDelegate: MacAppDelegate?
    @ObservationIgnored private let frameStore: MacWindowFrameStore
    @ObservationIgnored private var mainWindow: NSWindow?
    @ObservationIgnored private var mainWindowDelegate: MacManagedWindowDelegate?
    @ObservationIgnored private var savedMainFrame: NSRect?
    @ObservationIgnored private var isApplyingMainWindowFrame = false
    @ObservationIgnored private var mainFramePersistTask: Task<Void, Never>? = nil
    @ObservationIgnored private var standaloneWindows: [String: (window: NSWindow, delegate: MacManagedWindowDelegate)] = [:]
    @ObservationIgnored private var savedStandaloneFrames: [String: NSRect] = [:]
    @ObservationIgnored private var applyingStandaloneFrameKeys: Set<String> = []
    @ObservationIgnored private var started = false
    @ObservationIgnored private var didLaunchInitialWindow = false
    @ObservationIgnored private var lastConnectedEndpointKey = ""
    @ObservationIgnored private var endpointConnectTask: Task<Void, Never>? = nil
    @ObservationIgnored private var regressionPollTask: Task<Void, Never>? = nil
    @ObservationIgnored private var backgroundTrimTask: Task<Void, Never>? = nil
    @ObservationIgnored private var resumingFromBackground = false
    @ObservationIgnored private var lastLANJoinCount = 0
    @ObservationIgnored private var notificationTokens: [NSObjectProtocol] = []

    var skipMacPermsUnbox: Bool { ProcessInfo.processInfo.environment["PEBBLE_E2E_SKIP_UNBOX"] == "1" }
    var isRegressionMode: Bool { regressionConfig != nil }
    var showSetup: Bool {
        shouldShowMacSetup(
            isRegressionMode: isRegressionMode,
            ephemeralPrefs: hub.ephemeralPrefs,
            hasReceivedStatus: host.hasReceivedStatus,
            snapshotMode: host.snapshot.mode,
            lastConfiguredMode: host.lastConfiguredMode
        )
    }
    var hasMainWindow: Bool { mainWindow != nil }

    init(hub: HubStore, host: DesktopHostManager, router: Router, regressionConfig: RegressionLaunchConfig?, frameStore: MacWindowFrameStore = .shared) {
        self.hub = hub
        self.host = host
        self.router = router
        self.regressionConfig = regressionConfig
        self.frameStore = frameStore
        self.visibility = MacWindowVisibilityMonitor(isRegressionMode: regressionConfig != nil)
        if regressionConfig == nil && !hub.ephemeralPrefs {
            self.savedMainFrame = frameStore.loadMainFrame()
        }
    }

    func bind(appDelegate: MacAppDelegate) {
        self.appDelegate = appDelegate
        appDelegate.onReopenWindow = { [weak self] in self?.showMainWindow() }
        appDelegate.onOpenURLs = { [weak self] urls in
            guard let self else { return }
            for url in urls {
                self.showMainWindow()
                self.handleMacDeepLink(url)
            }
        }
        appDelegate.onContinueUserActivity = { [weak self] activity in
            guard let self else { return false }
            if AppleCredentialExchangeCoordinator.shared.handleUserActivity(activity) {
                self.showMainWindow()
                self.router.openSettingsTab(.vault, compact: false)
                return true
            }
            return false
        }
        appDelegate.onDidFinishLaunchingMain = { [weak self] in
            self?.handleDidFinishLaunching()
        }
        appDelegate.onWillTerminateMain = { [weak self] in
            self?.persistOpenWindowFramesSynchronously()
        }
        startIfNeeded()
        appDelegate.notifyDidFinishLaunchingIfNeeded()
    }

    private func startIfNeeded() {
        guard !started else { return }
        started = true
        PebbleEnergyBudget.shared.startSystemObservers()
        PebbleEnergyBudget.shared.update(
            appActive: visibility.isAppActive,
            windowVisible: visibility.snapshot.isMainContentVisible
        )
        hub.isMainWindowOpen = false
        hub.setAppActive(false)
        visibility.onVisibilityTransition = { [weak self] prev, next in
            self?.handleVisibilityTransition(from: prev, to: next)
        }
        MacMemoryPressureMonitor.shared.start { [weak self] in
            guard let self else { return }
            ClientDiagnosticsLogger.shared.recordMemoryWarning(reason: "mac_memory_pressure")
            self.hub.trimMemoryForBackground(aggressive: true, windowClosed: self.mainWindow == nil)
        }
        hub.onManagedSwitchMode = { [weak self] in await self?.host.resetMode() }
        hub.onManagedRetry = { [weak self] in await self?.host.retryCurrentMode() }
        router.onPrewarmDesktop = { [weak self] target in self?.hub.prewarmDesktopSession(target: target) }
        router.onOpenStandaloneDesktopWindow = { [weak self] targetKey in self?.openStandaloneDesktopWindow(targetKey: targetKey) }
        router.onMacConfirmedConnect = { [weak self] link, token in
            guard let self else { return }
            if self.host.ready {
                Task { await self.host.joinMesh(link: link, token: token) }
            } else {
                self.pendingJoinInvite = (link: link, token: token)
            }
        }
        if let envBot = ProcessInfo.processInfo.environment["PEBBLE_E2E_BOT_ID"]?
            .trimmingCharacters(in: .whitespacesAndNewlines),
           !envBot.isEmpty {
            router.queueOpenBot(envBot)
        }
        PushManager.shared.onDeepLink = { [weak self] url in
            guard let self else { return }
            self.showMainWindow()
            self.handleMacDeepLink(url)
        }
        installNotificationObservers()
        if !isRegressionMode {
            MacStatusBarController.shared.configure(hub: hub, host: host, router: router, openMainWindow: { [weak self] in self?.showMainWindow() })
            host.startDaemonIfNeeded()
            syncManagedHostState()
        }
        observeHostAndHubState()
        syncEndpointConnectionIfNeeded()
        startRegressionCommandLoopIfNeeded()
    }

    private func handleDidFinishLaunching() {
        guard !didLaunchInitialWindow else { return }
        didLaunchInitialWindow = true
        if isRegressionMode || !MacLaunchAtLoginManager.shared.isWindowlessSession {
            showMainWindow()
        } else {
            visibility.markWindowClosed()
            hub.isMainWindowOpen = false
            hub.setAppActive(false)
            scheduleClosedWindowTrim(initialDelayMs: 600)
        }
    }

    private func installNotificationObservers() {
        let nc = NotificationCenter.default
        notificationTokens.append(nc.addObserver(forName: .hubOpenMainWindow, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.showMainWindow() }
        })
        notificationTokens.append(nc.addObserver(forName: .hubOpenUnboxPermissions, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self, !self.showSetup else { return }
                self.showMainWindow()
                self.showMacPermsUnbox = true
            }
        })
        notificationTokens.append(nc.addObserver(forName: .hubOpenSettings, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.showMainWindow()
                if !self.showSetup && !self.showMacUnbox && !self.showMacPermsUnbox {
                    self.router.openSettings(compact: false)
                }
            }
        })
        notificationTokens.append(nc.addObserver(forName: .hubNewBot, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.showMainWindow()
                if !self.showSetup && !self.showMacUnbox && !self.showMacPermsUnbox && self.hub.isConnected {
                    self.router.sheet = .createBot
                }
            }
        })
        notificationTokens.append(nc.addObserver(forName: .hubOpenDesktop, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self, self.mainWindow == nil else { return }
                if self.showSetup || self.showMacUnbox || self.showMacPermsUnbox {
                    self.showMainWindow()
                    return
                }
                guard self.hub.isConnected else { return }
                if self.router.resolveQuickDesktopSingleTarget(hub: self.hub) == nil {
                    self.showMainWindow()
                }
                self.router.openQuickDesktop(hub: self.hub)
            }
        })
        notificationTokens.append(nc.addObserver(forName: .hubFocusSearch, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self, self.mainWindow == nil else { return }
                self.showMainWindow()
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) {
                    NotificationCenter.default.post(name: .hubFocusSearch, object: nil)
                }
            }
        })
        notificationTokens.append(nc.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.hub.setAppActive(self.mainWindow != nil)
                self.resumeStreamIfStale()
            }
        })
        notificationTokens.append(nc.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.hub.setAppActive(false) }
        })
        if !isRegressionMode {
            MacSingleInstanceGuard.shared.startObservingActivationRequests { [weak self] in
                guard let self else { return }
                MacLaunchAtLoginManager.shared.revealMainWindow(openWindow: { [weak self] in
                    self?.showMainWindow()
                })
            }
        }
    }

    private func observeHostAndHubState() {
        withObservationTracking {
            _ = host.ready
            _ = host.hasReceivedStatus
            _ = host.daemonError
            _ = host.snapshot
            _ = host.lastConfiguredMode
            _ = hub.isConnected
            _ = hub.settings?.onboarding?.needsSetup
            _ = hub.settings?.onboarding?.needsLocalSetup
            _ = hub.lanJoinRequests.count
            _ = hub.pendingStageOpen
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.handleObservedStateChange()
                self.observeHostAndHubState()
            }
        }
    }

    private func handleObservedStateChange() {
        syncManagedHostState()
        syncEndpointConnectionIfNeeded()
        if showSetup {
            showMacUnbox = false
            showMacPermsUnbox = false
        }
        if host.ready && !isRegressionMode {
            if showSetup || hub.isConnected {
                Task(priority: .utility) { await PermissionsManager.shared.refresh() }
            }
            if let pending = pendingJoinInvite {
                pendingJoinInvite = nil
                Task { await host.joinMesh(link: pending.link, token: pending.token) }
            }
        }
        let needsOnboarding = (hub.settings?.onboarding?.needsSetup == true) || (hub.settings?.onboarding?.needsLocalSetup == true)
        if needsOnboarding && !isRegressionMode && !skipMacPermsUnbox && !showSetup && !showMacUnbox {
            showMacUnbox = true
        }
        let joinCount = hub.lanJoinRequests.count
        if joinCount > lastLANJoinCount && mainWindow == nil && !isRegressionMode {
            showMainWindow()
        }
        lastLANJoinCount = joinCount
        if mainWindow == nil, let ev = hub.pendingStageOpen {
            router.handleStageOpen(ev)
            hub.pendingStageOpen = nil
        }
    }

    private var endpointKey: String {
        if let reg = regressionConfig { return "regression|\(reg.url)|\(reg.token)" }
        return "\(host.snapshot.mode)|\(host.snapshot.activeUrl)|\(host.snapshot.activeToken)"
    }

    private func syncEndpointConnectionIfNeeded() {
        let key = endpointKey
        guard key != lastConnectedEndpointKey else { return }
        lastConnectedEndpointKey = key
        endpointConnectTask?.cancel()
        endpointConnectTask = Task { @MainActor [weak self] in
            guard let self else { return }
            if let reg = self.regressionConfig {
                await self.hub.connectManagedEndpoint(url: reg.url, token: reg.token, isRemote: false)
                return
            }
            if self.hub.ephemeralPrefs { return }
            let snap = self.host.snapshot
            if !snap.mode.isEmpty && !snap.activeUrl.isEmpty {
                await self.hub.connectManagedEndpoint(url: snap.activeUrl, token: snap.activeToken, isRemote: false)
            } else {
                self.syncManagedHostState()
            }
        }
    }

    private func resumeStreamIfStale() {
        guard hub.connState == .connected,
              (!hub.online || hub.stream.isStale(threshold: 14)),
              !resumingFromBackground else { return }
        resumingFromBackground = true
        Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.resumingFromBackground = false }
            await self.hub.resume()
        }
    }

    private func availableVisibleFrames() -> (screens: [CGRect], fallback: CGRect) {
        let screens = NSScreen.screens.map(\.visibleFrame)
        let fallback = NSScreen.main?.visibleFrame
            ?? screens.first
            ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        return (screens, fallback)
    }

    private func recordMainWindowFrame(_ win: NSWindow, immediatePersist: Bool) {
        guard mainWindow === win else { return }
        let ephemeral = isRegressionMode || hub.ephemeralPrefs
        let canPersist = MacWindowFramePolicy.shouldPersistFrame(
            isFullScreen: win.styleMask.contains(.fullScreen),
            isMiniaturized: win.isMiniaturized,
            isApplyingProgrammaticFrame: isApplyingMainWindowFrame,
            isEphemeral: ephemeral
        )
        if canPersist {
            let frame = win.frame
            if MacWindowFramePolicy.isValidFrame(frame, minSize: MacWindowFramePolicy.minMainSize) {
                savedMainFrame = frame
            }
        }
        guard !ephemeral, let latest = savedMainFrame else { return }
        if immediatePersist {
            mainFramePersistTask?.cancel()
            mainFramePersistTask = nil
            frameStore.saveMainFrame(latest)
        } else if canPersist {
            mainFramePersistTask?.cancel()
            mainFramePersistTask = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(200))
                guard let self, !Task.isCancelled, let frame = self.savedMainFrame else { return }
                self.frameStore.saveMainFrame(frame)
            }
        }
    }

    private func recordStandaloneWindowFrame(_ win: NSWindow, hostKey: String) {
        guard standaloneWindows[hostKey]?.window === win else { return }
        let ephemeral = isRegressionMode || hub.ephemeralPrefs
        let canPersist = MacWindowFramePolicy.shouldPersistFrame(
            isFullScreen: win.styleMask.contains(.fullScreen),
            isMiniaturized: win.isMiniaturized,
            isApplyingProgrammaticFrame: applyingStandaloneFrameKeys.contains(hostKey),
            isEphemeral: ephemeral
        )
        guard canPersist else { return }
        let frame = win.frame
        guard MacWindowFramePolicy.isValidFrame(frame, minSize: MacWindowFramePolicy.minStandaloneDesktopSize) else { return }
        savedStandaloneFrames[hostKey] = frame
        frameStore.saveStandaloneFrame(frame, forHost: hostKey)
    }

    func persistOpenWindowFramesSynchronously() {
        guard !(isRegressionMode || hub.ephemeralPrefs) else { return }
        if let win = mainWindow {
            recordMainWindowFrame(win, immediatePersist: true)
        } else if let latest = savedMainFrame {
            frameStore.saveMainFrame(latest)
        }
        for (key, entry) in standaloneWindows {
            recordStandaloneWindowFrame(entry.window, hostKey: key)
        }
    }

    func showMainWindow() {
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        visibility.markWindowRevealing()
        hub.isMainWindowOpen = true
        if router.selected == nil && !isRegressionMode {
            router.restoreLastSelectedBotIfNeeded(bots: hub.bots, compact: false)
        }
        if let sel = router.selected, !sel.isEmpty {
            hub.prehydrateBotFromCacheSync(sel)
        }
        if let win = mainWindow {
            if NSApp.activationPolicy() != .regular { NSApp.setActivationPolicy(.regular) }
            if win.isMiniaturized { win.deminiaturize(nil) }
            if win.alphaValue < 1 { win.alphaValue = 1 }
            win.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            hub.setAppActive(true)
            resumeStreamIfStale()
            return
        }
        let ephemeral = isRegressionMode || hub.ephemeralPrefs
        let screenMetrics = availableVisibleFrames()
        let savedCandidate: CGRect? = isRegressionMode
            ? nil
            : (savedMainFrame ?? (ephemeral ? nil : frameStore.loadMainFrame()))
        let resolved = MacWindowFramePolicy.resolveFrame(
            saved: savedCandidate,
            defaultSize: isRegressionMode ? MacWindowFramePolicy.regressionMainSize : MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: screenMetrics.screens,
            fallbackVisibleFrame: screenMetrics.fallback
        )
        let win = NSWindow(
            contentRect: resolved.frame,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        win.title = "Pebble"
        win.minSize = MacWindowFramePolicy.minMainSize
        win.isReleasedWhenClosed = false
        win.tabbingMode = .disallowed
        win.collectionBehavior.insert(.fullScreenPrimary)
        let delegate = MacManagedWindowDelegate()
        delegate.onFrameChange = { [weak self] movedOrResized, immediate in
            self?.recordMainWindowFrame(movedOrResized, immediatePersist: immediate)
        }
        delegate.onWillClose = { [weak self] closing in
            self?.handleMainWindowWillClose(closing)
        }
        win.delegate = delegate
        isApplyingMainWindowFrame = true
        let rootContent = MacWindowRootView(runtime: self)
            .frame(
                minWidth: MacWindowFramePolicy.minMainSize.width,
                maxWidth: .infinity,
                minHeight: MacWindowFramePolicy.minMainSize.height,
                maxHeight: .infinity
            )
            .environment(hub)
            .environment(host)
            .environment(router)
        let hosting = NSHostingController(rootView: rootContent)
        // Prevent NSHostingController from shrinking NSWindow to SwiftUI's min/ideal size (760x540)
        // when attaching contentViewController or when inner SwiftUI content transitions.
        hosting.sizingOptions = []
        win.contentViewController = hosting
        win.setFrame(resolved.frame, display: false)
        if resolved.shouldCenter || isRegressionMode {
            win.center()
        }
        mainWindow = win
        mainWindowDelegate = delegate
        visibility.attachWindow(win)
        if !isRegressionMode {
            MacLaunchAtLoginManager.shared.attachMainWindow(win)
        }
        if NSApp.activationPolicy() != .regular { NSApp.setActivationPolicy(.regular) }
        win.alphaValue = 1
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        DispatchQueue.main.async { [weak self, weak win] in
            guard let self else { return }
            if let win, self.mainWindow === win {
                if !win.styleMask.contains(.fullScreen) {
                    let current = win.frame
                    if abs(current.width - resolved.frame.width) > 2 || abs(current.height - resolved.frame.height) > 2 {
                        win.setFrame(resolved.frame, display: true)
                    }
                }
            }
            self.isApplyingMainWindowFrame = false
        }
        hub.setAppActive(true)
        resumeStreamIfStale()
    }

    private func handleMainWindowWillClose(_ closing: NSWindow) {
        guard mainWindow === closing else { return }
        recordMainWindowFrame(closing, immediatePersist: true)
        mainWindow = nil
        mainWindowDelegate = nil
        closing.delegate = nil
        isApplyingMainWindowFrame = false
        visibility.markWindowClosed()
        hub.isMainWindowOpen = false
        hub.setAppActive(false)
        // Detach and deallocate NSHostingController, NSHostingView, AG::Graph, NavigationSplitView,
        // NSTextView, CoreText, and CoreAnimation surfaces once AppKit completes close bookkeeping.
        DispatchQueue.main.async { [weak self] in
            closing.contentViewController = nil
            closing.contentView = nil
            closing.toolbar = nil
            CATransaction.flush()
            self?.scheduleClosedWindowTrim(initialDelayMs: 120)
        }
    }

    private func openStandaloneDesktopWindow(targetKey: String) {
        let trimmedTarget = targetKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTarget = trimmedTarget.isEmpty ? "local" : trimmedTarget
        let key = DesktopWindowSizing.normalizeHostKey(resolvedTarget)
        if MacLaunchAtLoginManager.shared.isWindowlessSession {
            MacLaunchAtLoginManager.shared.revealMainWindow(openWindow: nil)
        } else if NSApp.activationPolicy() != .regular {
            NSApp.setActivationPolicy(.regular)
        }
        if let existing = standaloneWindows[key]?.window {
            if existing.isMiniaturized { existing.deminiaturize(nil) }
            existing.makeKeyAndOrderFront(nil)
            NSApp.activate(ignoringOtherApps: true)
            return
        }
        let ephemeral = isRegressionMode || hub.ephemeralPrefs
        let screenMetrics = availableVisibleFrames()
        let savedFrame: CGRect? = ephemeral ? nil : (savedStandaloneFrames[key] ?? frameStore.loadStandaloneFrame(forHost: key))
        let savedSize: CGSize? = ephemeral ? nil : DesktopWindowSizeStore(keyPrefix: "pebble.desktop.windowSize").savedSize(forHost: key)
        let resolved = MacWindowFramePolicy.resolveFrame(
            saved: savedFrame,
            defaultSize: savedSize ?? MacWindowFramePolicy.defaultStandaloneDesktopSize,
            minSize: MacWindowFramePolicy.minStandaloneDesktopSize,
            availableVisibleFrames: screenMetrics.screens,
            fallbackVisibleFrame: screenMetrics.fallback
        )
        let win = NSWindow(
            contentRect: resolved.frame,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        let targetDisplayName = hub.desktopTargets.first(where: { $0.id == resolvedTarget }).map { hub.desktopTargetDisplayName($0) }
        win.title = (targetDisplayName?.isEmpty == false ? targetDisplayName! : "Remote Desktop")
        win.minSize = MacWindowFramePolicy.minStandaloneDesktopSize
        win.isReleasedWhenClosed = false
        win.toolbarStyle = .unifiedCompact
        win.collectionBehavior.insert(.fullScreenPrimary)
        let delegate = MacManagedWindowDelegate()
        delegate.onFrameChange = { [weak self] movedOrResized, _ in
            self?.recordStandaloneWindowFrame(movedOrResized, hostKey: key)
        }
        delegate.onWillClose = { [weak self] closing in
            guard let self else { return }
            self.recordStandaloneWindowFrame(closing, hostKey: key)
            self.applyingStandaloneFrameKeys.remove(key)
            self.standaloneWindows.removeValue(forKey: key)
            closing.delegate = nil
            DispatchQueue.main.async {
                closing.contentViewController = nil
                closing.contentView = nil
                closing.toolbar = nil
                platformReleaseMallocMemory()
            }
        }
        win.delegate = delegate
        applyingStandaloneFrameKeys.insert(key)
        let content = MacStandaloneDesktopWindowView(targetKey: resolvedTarget, onCloseWindow: { [weak win] in
            win?.close()
        })
        .environment(hub)
        .environment(host)
        .environment(router)
        let hosting = NSHostingController(rootView: content)
        hosting.sizingOptions = []
        win.contentViewController = hosting
        win.setFrame(resolved.frame, display: false)
        if resolved.shouldCenter {
            win.center()
        }
        standaloneWindows[key] = (win, delegate)
        win.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        DispatchQueue.main.async { [weak self] in
            self?.applyingStandaloneFrameKeys.remove(key)
        }
    }

    private func scheduleClosedWindowTrim(initialDelayMs: Int) {
        backgroundTrimTask?.cancel()
        backgroundTrimTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(initialDelayMs))
            guard let self, !Task.isCancelled, self.mainWindow == nil else { return }
            self.hub.trimMemoryForBackground(aggressive: true, windowClosed: true)
            try? await Task.sleep(for: .milliseconds(450))
            guard !Task.isCancelled, self.mainWindow == nil else { return }
            platformReleaseMallocMemory()
        }
    }

    private func handleVisibilityTransition(from prev: PebbleVisibilitySnapshot, to next: PebbleVisibilitySnapshot) {
        hub.isMainWindowOpen = next.isMainWindowOpen
        PebbleEnergyBudget.shared.update(
            appActive: visibility.isAppActive,
            windowVisible: next.isMainContentVisible
        )
        switch PebbleVisibilityPolicy.trimAction(from: prev, to: next) {
        case .cancelPendingTrim:
            backgroundTrimTask?.cancel()
            backgroundTrimTask = nil
        case .trimForClosedWindow:
            if mainWindow == nil {
                scheduleClosedWindowTrim(initialDelayMs: 120)
            }
        case .scheduleHiddenGraceTrim:
            backgroundTrimTask?.cancel()
            backgroundTrimTask = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .seconds(15))
                guard let self, !Task.isCancelled, !self.visibility.snapshot.isMainContentVisible else { return }
                self.hub.trimMemoryForBackground(aggressive: true, windowClosed: self.mainWindow == nil)
            }
        case .none:
            break
        }
    }

    private func syncManagedHostState() {
        if isRegressionMode || hub.ephemeralPrefs { return }
        let snap = host.snapshot
        if host.hasReceivedStatus && snap.mode.isEmpty {
            hub.disconnectManagedEndpoint()
            router.closeBot()
            router.desktop = nil
            router.sheet = nil
            return
        }
        guard snap.activeUrl.isEmpty else { hub.managedStatusText = ""; return }
        if !host.daemonError.isEmpty {
            hub.managedStatusText = ""; hub.connState = .error
            hub.connError = host.daemonError
        } else if snap.statusState == "error" {
            hub.managedStatusText = ""; hub.connState = .error
            hub.connError = snap.statusError.isEmpty ? hub.t("connFailed") : snap.statusError
        } else if !snap.mode.isEmpty || !host.lastConfiguredMode.isEmpty {
            hub.managedStatusText = snap.status.isEmpty ? hub.t("macModeStarting") : snap.status
            if hub.connState != .connected { hub.connState = .connecting; hub.connError = "" }
        }
    }

    private func handleMacDeepLink(_ url: URL) {
        _ = handleAppDeepLink(
            url,
            hub: hub,
            router: router,
            compact: false,
            canNavigate: !showSetup && !showMacUnbox && !showMacPermsUnbox,
            regressionConfig: regressionConfig
        )
    }

    private func handleMacRegressionCommand(_ cmd: RegressionCommandPayload) async -> Bool {
        guard let route = DeepLinkRoute.parse(cmd.url) else { return false }
        switch route.action {
        case .connect, .appearance: break
        default:
            var waitedMs = 0
            while (!hub.isConnected || hub.bots.isEmpty) && hub.connState != .error && hub.connState != .unauthorized && waitedMs < 4000 {
                if Task.isCancelled { return false }
                try? await Task.sleep(for: .milliseconds(50))
                waitedMs += 50
            }
        }
        return handleAppDeepLink(route, hub: hub, router: router, compact: false, canNavigate: !showSetup && !showMacUnbox && !showMacPermsUnbox, regressionConfig: regressionConfig)
    }

    private func startRegressionCommandLoopIfNeeded() {
        guard let reg = regressionConfig, let cmdFile = reg.cmdFile else { return }
        regressionPollTask?.cancel()
        regressionPollTask = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                let cmd = await Task.detached(priority: .utility) { RegressionCommandChannel.readCommand(from: cmdFile) }.value
                guard let self else { return }
                if let cmd, cmd.seq > self.router.lastRegressionCmdSeq {
                    self.router.lastRegressionCmdSeq = cmd.seq
                    var ok = await self.handleMacRegressionCommand(cmd)
                    if ok, let shotPath = cmd.screenshotPath, !shotPath.isEmpty {
                        let delayMs = max(200, min(cmd.settleMs ?? 1800, 8000))
                        try? await Task.sleep(for: .milliseconds(delayMs))
                        ok = self.captureMacRegressionScreenshot(to: shotPath)
                    }
                    if let ackFile = reg.ackFile {
                        let ack = RegressionAckPayload(seq: cmd.seq, ok: ok, url: cmd.url)
                        await Task.detached(priority: .utility) { _ = RegressionCommandChannel.writeAck(ack, to: ackFile) }.value
                    }
                }
                try? await Task.sleep(for: .milliseconds(150))
            }
        }
    }

    private func captureMacRegressionScreenshot(to rawPath: String) -> Bool {
        guard let validPath = RegressionLaunchConfig.validateControlFilePath(rawPath) else { return false }
        let candidates = NSApp.windows.filter { $0.contentView != nil && $0.styleMask.contains(.titled) }
        guard let win = mainWindow
                ?? candidates.max(by: { ($0.frame.width * $0.frame.height) < ($1.frame.width * $1.frame.height) })
                ?? NSApp.windows.filter({ $0.contentView != nil }).max(by: { ($0.frame.width * $0.frame.height) < ($1.frame.width * $1.frame.height) }),
              let contentView = win.contentView else { return false }
        let targetSize = NSSize(width: 1280, height: 800)
        if NSApp.activationPolicy() != .regular {
            NSApp.setActivationPolicy(.regular)
        }
        if abs(contentView.bounds.width - targetSize.width) > 4 || abs(contentView.bounds.height - targetSize.height) > 4 {
            win.setContentSize(targetSize)
        }
        win.alphaValue = 1
        win.center()
        NSApp.activate(ignoringOtherApps: true)
        win.makeKeyAndOrderFront(nil)
        let targetView = contentView.superview ?? contentView
        targetView.layoutSubtreeIfNeeded()
        win.displayIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.25))
        let bounds = targetView.bounds
        guard bounds.width >= 600, bounds.height >= 400 else { return false }
        let scale = max(2.0, win.backingScaleFactor)
        guard let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil,
            pixelsWide: Int((bounds.width * scale).rounded()),
            pixelsHigh: Int((bounds.height * scale).rounded()),
            bitsPerSample: 8,
            samplesPerPixel: 4,
            hasAlpha: true,
            isPlanar: false,
            colorSpaceName: .deviceRGB,
            bytesPerRow: 0,
            bitsPerPixel: 0
        ) else { return false }
        rep.size = bounds.size
        targetView.cacheDisplay(in: bounds, to: rep)
        var finalRep = rep
        if targetView.isFlipped, let rawCG = rep.cgImage {
            let pw = rawCG.width, ph = rawCG.height
            let cs = rawCG.colorSpace ?? CGColorSpaceCreateDeviceRGB()
            if let ctx = CGContext(data: nil, width: pw, height: ph, bitsPerComponent: 8, bytesPerRow: 0, space: cs, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) {
                ctx.translateBy(x: 0, y: CGFloat(ph))
                ctx.scaleBy(x: 1, y: -1)
                ctx.draw(rawCG, in: CGRect(x: 0, y: 0, width: pw, height: ph))
                if let fixedCG = ctx.makeImage() {
                    finalRep = NSBitmapImageRep(cgImage: fixedCG)
                    finalRep.size = bounds.size
                }
            }
        }
        guard let pngData = finalRep.representation(using: .png, properties: [:]) else { return false }
        let destURL = URL(fileURLWithPath: validPath)
        do {
            try FileManager.default.createDirectory(at: destURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            try pngData.write(to: destURL, options: .atomic)
            return true
        } catch {
            return false
        }
    }
}

private struct MacWindowRootView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    var runtime: MacAppRuntime

    var body: some View {
        let effectiveDark = PlatformAppearance.shared.resolvedDark(themePref: hub.themePref)
        let effectivePalette = Palette.resolved(dark: effectiveDark)
        let snap = runtime.visibility.snapshot
        Group {
            if snap.isMainWindowOpen {
                if runtime.showSetup {
                    MacSetupView()
                } else if runtime.showMacUnbox {
                    MacUnboxFlowView(onDone: { runtime.showMacUnbox = false })
                } else if runtime.showMacPermsUnbox {
                    UnboxPermissionsView(onDone: { runtime.showMacPermsUnbox = false })
                } else {
                    RootView()
                }
            } else {
                Color.clear
            }
        }
        .environment(\.palette, effectivePalette)
        .tint(effectivePalette.accent)
        .font(AppFont.font(.body))
        .environment(\.colorScheme, effectiveDark ? .dark : .light)
        .hubApplyTheme(hub.themePref)
        .environment(\.hubWindowVisible, snap.isMainContentVisible)
        .environment(\.hubAppActive, runtime.visibility.isAppActive)
        .environment(\.pebbleEnergyBudget, PebbleEnergyBudget.shared)
        .environment(\.pebbleEnergyTier, PebbleEnergyBudget.shared.tier)
        .environment(\.hubDesktopKeepalive, snap.isMainContentVisible)
        .environment(\.hubDesktopBackgroundPaused, false)
        .environment(\.pebbleStageAnimationsActive, snap.isAnimationsActive && PebbleEnergyBudget.shared.allowsPrimaryAnimation)
        .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
        .macSeamlessWindowToolbar()
        .background {
            if !runtime.isRegressionMode { MacBackgroundLaunchWindowSuppressor() }
            MacWindowVisibilityAttachView(monitor: runtime.visibility)
        }
        .deepLinkConfirmationAlerts(active: router.sheet == nil)
    }
}
#endif
enum SheetRoute: Identifiable, Equatable {
    case connect(scan: Bool)
    case createBot
    var id: String {
        switch self {
        case let .connect(scan): return "connect-\(scan)"
        case .createBot: return "create"
        }
    }
}
enum SettingsGroup: String, CaseIterable, Identifiable {
    case local
    case global
    case workspace
    case devices
    var id: String { rawValue }
    var titleKey: String {
        switch self {
        case .local: return "settingsGroupLocal"
        case .global: return "settingsGroupGlobal"
        case .workspace: return "settingsGroupWorkspaceAssets"
        case .devices: return "settingsGroupDevicesNodes"
        }
    }
    var tabs: [SettingsTab] {
        switch self {
        case .local: return [.local]
        case .global: return [.chat, .voice, .models, .memory]
        case .workspace: return [.bots, .projects, .routines, .vault]
        case .devices: return [.devices, .diagnostics]
        }
    }
}
enum ModelsSubTab: String, CaseIterable, Identifiable, Hashable {
    case routing
    case mcp
    case usage
    var id: String { rawValue }
}
enum MemorySubTab: String, CaseIterable, Identifiable, Hashable {
    case items
    case profile
    case policy
    case context
    var id: String { rawValue }
}
enum DiagnosticsSubTab: String, CaseIterable, Identifiable, Hashable {
    case logs
    case cache
    case eval
    var id: String { rawValue }
}
enum BotsSubTab: String, CaseIterable, Identifiable, Hashable {
    case active
    case trash
    var id: String { rawValue }
}
enum DevicesHostSubTab: String, CaseIterable, Identifiable, Hashable {
    case node
    case desktop
    case network
    case maintenance
    var id: String { rawValue }
}
enum SettingsTab: String, CaseIterable, Identifiable, Hashable {
    case local
    case voice
    case chat
    case models
    case memory
    case bots
    case projects
    case routines
    case vault
    case devices
    case diagnostics
    var id: String { rawValue }
    var group: SettingsGroup {
        switch self {
        case .local: return .local
        case .chat, .voice, .models, .memory: return .global
        case .bots, .projects, .routines, .vault: return .workspace
        case .devices, .diagnostics: return .devices
        }
    }
    var titleKey: String {
        switch self {
        case .local: return "tabLocalPrefs"
        case .voice: return "tabVoice"
        case .chat: return "tabChatNotif"
        case .models: return "tabModelsCap"
        case .memory: return "tabMemoryCtx"
        case .bots: return "tabBots"
        case .projects: return "tabProjects"
        case .routines: return "tabRoutines"
        case .vault: return "tabVault"
        case .devices: return "tabDeviceMgmt"
        case .diagnostics: return "tabDeveloperDiag"
        }
    }
    var icon: String {
        switch self {
        case .local: return "gearshape"
        case .voice: return "mic"
        case .chat: return "slider.horizontal.3"
        case .models: return "cpu"
        case .memory: return "book.closed"
        case .bots: return "bubble.left.and.bubble.right"
        case .projects: return "arrow.triangle.branch"
        case .routines: return "clock.arrow.2.circlepath"
        case .vault: return "key.horizontal"
        case .devices: return "network"
        case .diagnostics: return "chevron.left.forwardslash.chevron.right"
        }
    }
}
struct DesktopPresentation: Identifiable, Equatable { let id = UUID(); var target: String; var botId: String? = nil; var standalone: Bool = false; var gridMode: Bool = false; var openSeq: Int = 0 }
struct ChatScrollRequest: Equatable { let seq: Int; let botId: String; let position: String }
struct PendingChatJump: Equatable { let seq: Int; let botId: String; let messageId: String }
struct SavedChatScrollState: Equatable {
    var normalizedY: Double
    var pinnedToBottom: Bool
    var visibleRowLimit: Int
}
enum BotInfoReturnTarget: Equatable {
    case chat
    case settings(SettingsTab?)
}
struct BotInfoReturnContext: Equatable {
    let botId: String
    let section: BotInfoSection
}
enum BotInfoPendingAction: Equatable {
    case close
    case closeSection
    case openGlobalSettings(SettingsTab)
}
@MainActor @Observable
final class Router {
    @ObservationIgnored private let persistSelectedBot: Bool
    @ObservationIgnored private let frameStore: MacWindowFrameStore
    var selected: String?
    var pendingBotId: String? = nil; var preferredColumn: NavigationSplitViewColumn = .sidebar
    init(persistSelectedBot: Bool = false, frameStore: MacWindowFrameStore = .shared) {
        self.persistSelectedBot = persistSelectedBot
        self.frameStore = frameStore
    }
    var sheet: SheetRoute?
    var botInfoBotId: String? = nil
    var botInfoSection: BotInfoSection = .overview
    var botInfoCompactSection: BotInfoSection? = nil
    var botInfoReturnTarget: BotInfoReturnTarget = .chat
    var botInfoDirty = false
    var botInfoSaving = false
    var pendingBotInfoAction: BotInfoPendingAction? = nil
    var detailOpen = false
    var desktop: DesktopPresentation?
    var htmlPreview: FullscreenMediaPreviewPresentation? = nil
    var imageGallery: ImageGalleryPresentation? = nil
    var botStages: [String: BotStageState] = [:]; var inSettings = false; var settingsTab: SettingsTab? = nil; var modelsSubTab: ModelsSubTab = .routing; var memorySubTab: MemorySubTab = .items; var diagnosticsSubTab: DiagnosticsSubTab = .logs; var botsSubTab: BotsSubTab = .active; var devicesSelectedHostId: String = "overview"; var devicesHostSubTab: DevicesHostSubTab = .node; var pendingDeviceDetailId: String? = nil; var settingsDirty = false; var settingsSaving = false; var requestLeaveSettings = false; var pendingSettingsTab: SettingsTab? = nil; var pendingSettingsBotId: String? = nil; var settingsReturnToBotInfo: BotInfoReturnContext? = nil
    @ObservationIgnored var chatInteractionStates: [String: ChatInteractionState] = [:]
    @ObservationIgnored var botInfoDrafts: [String: BotInfoFormDraft] = [:]
    let settingsDrafts = SettingsFormDrafts()
    func chatInteractionState(for key: String) -> ChatInteractionState {
        if let existing = chatInteractionStates[key] { return existing }
        let created = ChatInteractionState()
        chatInteractionStates[key] = created
        return created
    }
    func botInfoDraft(for botId: String) -> BotInfoFormDraft {
        if let existing = botInfoDrafts[botId] { return existing }
        let created = BotInfoFormDraft()
        botInfoDrafts[botId] = created
        return created
    }
    func clearBotInfoDraft(for botId: String? = nil) {
        if let botId {
            botInfoDrafts.removeValue(forKey: botId)
        } else {
            botInfoDrafts.removeAll()
        }
    }
    @ObservationIgnored private var settingsHandlerOwner: SettingsTab? = nil
    var pendingDeepLink: DeepLinkRoute? = nil; var pendingChatScroll: ChatScrollRequest? = nil; var pendingChatJump: PendingChatJump? = nil
    @ObservationIgnored var savedChatScrollStates: [String: SavedChatScrollState] = [:]
    @ObservationIgnored private var chatScrollSeq = 0
    @ObservationIgnored private var chatJumpSeq = 0
    @ObservationIgnored private var desktopOpenSeq = 0
    private func nextDesktopOpenSeq() -> Int { desktopOpenSeq += 1; return desktopOpenSeq }
    @ObservationIgnored var lastRegressionCmdSeq = 0
    var pendingConnectConfirm: PendingDeepLinkConnect? = nil; var pendingInterruptConfirm: PendingDeepLinkInterrupt? = nil
    @ObservationIgnored var onMacConfirmedConnect: ((String, String) -> Void)? = nil
    @ObservationIgnored var onPrewarmDesktop: ((String) -> Void)? = nil
    @ObservationIgnored var onOpenStandaloneDesktopWindow: ((String) -> Void)? = nil
    @ObservationIgnored var deepLinkRouteSeq = 0
    @ObservationIgnored var settingsSaveAction: (() async -> Bool)? = nil
    @ObservationIgnored var settingsDiscardAction: (() -> Void)? = nil
    @ObservationIgnored private var columnBeforeSettings: NavigationSplitViewColumn = .sidebar
    @ObservationIgnored private var compactPopCleanupTask: Task<Void, Never>? = nil
    func setDesktopPresentation(_ next: DesktopPresentation?) {
        #if os(macOS)
        var transaction = Transaction(); transaction.disablesAnimations = true
        withTransaction(transaction) { desktop = next }
        #else
        desktop = next
        #endif
    }
    func cancelCompactPopCleanup() {
        compactPopCleanupTask?.cancel()
        compactPopCleanupTask = nil
    }
    func scheduleCompactPopCleanup() {
        cancelCompactPopCleanup()
        compactPopCleanupTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(240))
            guard let self, !Task.isCancelled else { return }
            guard self.preferredColumn == .sidebar,
                  !self.inSettings,
                  self.desktop == nil,
                  self.sheet == nil,
                  self.botInfoBotId == nil,
                  self.selected != nil else { return }
            self.detailOpen = false; self.selected = nil
        }
    }
    func requestChatScroll(botId: String, position: String) {
        let trimmed = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty, position == "top" || position == "bottom" else { return }; chatScrollSeq += 1; pendingChatScroll = ChatScrollRequest(seq: chatScrollSeq, botId: trimmed, position: position)
    }
    func openBotAtMessage(botId: String, messageId: String) {
        let cleanBot = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanMsg = messageId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanBot.isEmpty else { return }
        openBot(cleanBot)
        guard !cleanMsg.isEmpty else { return }
        chatJumpSeq += 1
        pendingChatJump = PendingChatJump(seq: chatJumpSeq, botId: cleanBot, messageId: cleanMsg)
    }
    func syncStageMetadata(botId: String, tasks: [BotTask], ripples: [Ripple]) {
        guard var st = botStages[botId], !st.tabs.isEmpty else { return }; var changed = false
        for idx in st.tabs.indices {
            let tab = st.tabs[idx]
            if tab.kind == .task, let tid = tab.taskId,
               let matched = tasks.first(where: { $0.id == tid }) {
                let updated = StageStateOps.taskTab(task: matched)
                if st.tabs[idx].title != updated.title || st.tabs[idx].subtitle != updated.subtitle {
                    st.tabs[idx].title = updated.title
                    st.tabs[idx].subtitle = updated.subtitle
                    changed = true
                }
            } else if tab.kind == .ripple, let rid = tab.rippleId,
                      let matched = ripples.first(where: { $0.id == rid }) {
                let updated = StageStateOps.rippleTab(ripple: matched)
                if st.tabs[idx].title != updated.title || st.tabs[idx].subtitle != updated.subtitle {
                    st.tabs[idx].title = updated.title
                    st.tabs[idx].subtitle = updated.subtitle
                    changed = true
                }
            }
        }
        if changed { botStages[botId] = st }
    }
    func queueOpenBot(_ id: String) {
        let trimmed = id.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return }; pendingBotId = trimmed
    }
    func consumePendingBotIfAvailable(bots: [BotStatus]) {
        guard let target = pendingBotId, !target.isEmpty else { return }; guard bots.contains(where: { $0.id == target }) else { return }; pendingBotId = nil
        openBot(target)
    }
    func openBot(_ id: String) {
        cancelCompactPopCleanup()
        if pendingBotId == id { pendingBotId = nil }
        settingsReturnToBotInfo = nil
        if let prevInfo = botInfoBotId { botInfoBotId = nil; clearBotInfoDirty(); clearBotInfoDraft(for: prevInfo) }
        if inSettings { leaveSettings(ignoreReturnToBot: true) }
        if selected != id { selected = id }
        if persistSelectedBot { frameStore.saveLastSelectedBotId(id) }
        if preferredColumn != .detail { preferredColumn = .detail }
        if desktop != nil {
            if desktop?.botId != id { desktop?.botId = id }
            clearUnreadLatestStage(botId: id)
        }
    }
    @discardableResult
    func restoreLastSelectedBotIfNeeded(bots: [BotStatus], compact: Bool) -> Bool {
        guard persistSelectedBot,
              !compact,
              selected == nil,
              pendingBotId == nil,
              pendingDeepLink == nil,
              !inSettings,
              botInfoBotId == nil,
              desktop == nil,
              !bots.isEmpty else { return false }
        guard let savedId = frameStore.loadLastSelectedBotId(),
              bots.contains(where: { $0.id == savedId }) else { return false }
        openBot(savedId)
        return true
    }
    func openBotInfo(_ id: String, section: BotInfoSection = .overview) {
        cancelCompactPopCleanup()
        if pendingBotId == id { pendingBotId = nil }
        setDesktopPresentation(nil)
        settingsReturnToBotInfo = nil
        clearSettingsDirty()
        let isSameBot = botInfoBotId == id
        if !isSameBot {
            if let prevId = botInfoBotId { clearBotInfoDraft(for: prevId) }
            clearBotInfoDirty()
            clearBotInfoDraft(for: id)
            botInfoSection = section
            botInfoCompactSection = nil
        }
        if selected != id { selected = id }
        detailOpen = false
        inSettings = false
        botInfoReturnTarget = .chat
        botInfoBotId = id
        if preferredColumn != .detail { preferredColumn = .detail }
    }
    func selectSettingsBot(_ id: String, compact: Bool) {
        if settingsSaving || botInfoSaving { return }
        if botInfoBotId == id { return }
        if settingsDirty { pendingSettingsBotId = id } else { openBotInfoFromSettings(id, compact: compact) }
    }
    func openBotInfoFromSettings(_ id: String, compact: Bool, section: BotInfoSection = .overview) {
        cancelCompactPopCleanup()
        if pendingBotId == id { pendingBotId = nil }
        let returnTab: SettingsTab? = settingsTab ?? (compact ? .bots : .local)
        settingsReturnToBotInfo = nil
        clearSettingsDirty()
        let isSameBot = botInfoBotId == id
        if !isSameBot {
            if let prevId = botInfoBotId { clearBotInfoDraft(for: prevId) }
            clearBotInfoDirty()
            clearBotInfoDraft(for: id)
            botInfoSection = section
            botInfoCompactSection = nil
        }
        if selected != id { selected = id }
        detailOpen = false
        botInfoReturnTarget = .settings(returnTab)
        botInfoBotId = id
        inSettings = true
        if preferredColumn != .detail { preferredColumn = .detail }
    }
    func requestCloseBotInfo() {
        if botInfoSaving { return }
        if botInfoDirty { pendingBotInfoAction = .close } else { closeBotInfo() }
    }
    func requestLeaveBotInfoCompactSection() {
        if botInfoSaving { return }
        if botInfoDirty { pendingBotInfoAction = .closeSection } else { botInfoCompactSection = nil }
    }
    func requestOpenGlobalSettingsFromBot(tab: SettingsTab, compact: Bool) {
        if botInfoSaving { return }
        if botInfoDirty {
            pendingBotInfoAction = .openGlobalSettings(tab)
        } else {
            executeBotInfoAction(.openGlobalSettings(tab), compact: compact)
        }
    }
    func executeBotInfoAction(_ action: BotInfoPendingAction, compact: Bool) {
        switch action {
        case .close:
            closeBotInfo()
        case .closeSection:
            if let curBotId = botInfoBotId { clearBotInfoDraft(for: curBotId) }
            clearBotInfoDirty()
            botInfoCompactSection = nil
        case .openGlobalSettings(let tab):
            if let curBotId = botInfoBotId {
                settingsReturnToBotInfo = BotInfoReturnContext(botId: curBotId, section: botInfoCompactSection ?? botInfoSection)
                clearBotInfoDraft(for: curBotId)
            }
            botInfoBotId = nil
            botInfoCompactSection = nil
            clearBotInfoDirty()
            inSettings = true
            settingsTab = tab
        }
    }
    func clearBotInfoDirty() {
        botInfoDirty = false
        botInfoSaving = false
        pendingBotInfoAction = nil
    }
    func closeBotInfo() {
        let target = botInfoReturnTarget
        let closingBotId = botInfoBotId
        botInfoBotId = nil
        botInfoCompactSection = nil
        clearBotInfoDirty()
        if let closingBotId { clearBotInfoDraft(for: closingBotId) }
        switch target {
        case .settings(let tab):
            inSettings = true
            settingsTab = tab
        case .chat:
            leaveSettings(ignoreReturnToBot: true)
        }
    }
    func closeBot() {
        cancelCompactPopCleanup()
        settingsReturnToBotInfo = nil
        clearBotInfoDirty()
        clearBotInfoDraft()
        clearSettingsDirty()
        settingsDrafts.resetAll()
        detailOpen = false; botInfoBotId = nil; inSettings = false; selected = nil; preferredColumn = .sidebar
    }
    func openSettings(compact: Bool) {
        cancelCompactPopCleanup()
        if !inSettings { columnBeforeSettings = preferredColumn }
        setDesktopPresentation(nil)
        settingsReturnToBotInfo = nil
        clearBotInfoDirty()
        clearBotInfoDraft()
        botInfoBotId = nil
        if compact {
            detailOpen = false; inSettings = true; settingsTab = nil
            preferredColumn = .sidebar
        } else {
            detailOpen = false; inSettings = true
            if settingsTab == nil { settingsTab = .local }
            preferredColumn = .sidebar
        }
    }
    func openSettingsTab(_ tab: SettingsTab, compact: Bool) {
        openSettings(compact: compact)
        settingsTab = tab
    }
    func openDeviceSettings(deviceId: String?, compact: Bool) {
        let clean = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        devicesSelectedHostId = "overview"
        pendingDeviceDetailId = clean.isEmpty ? nil : clean
        openSettingsTab(.devices, compact: compact)
    }
    func openDeviceHost(_ hostId: String?, subTab: DevicesHostSubTab = .node) {
        let trimmed = (hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        devicesSelectedHostId = trimmed.isEmpty ? "self" : trimmed
        devicesHostSubTab = subTab
        selectSettingsTab(.devices)
    }
    func openSystemAlert(_ alert: SystemAlert, compact: Bool) {
        let rawTab = (alert.actionTarget?.tab ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let rawSub = (alert.actionTarget?.subTab ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch rawTab {
        case "projects":
            openSettingsTab(.projects, compact: compact)
        case "models", "quota":
            modelsSubTab = .usage
            openSettingsTab(.models, compact: compact)
        case "vault":
            openSettingsTab(.vault, compact: compact)
        case "devices", "remote", "system":
            if rawSub == "maintenance" {
                devicesSelectedHostId = "self"
                devicesHostSubTab = .maintenance
            } else {
                devicesSelectedHostId = "overview"
            }
            openSettingsTab(.devices, compact: compact)
        default:
            openSettingsTab(.devices, compact: compact)
        }
    }
    func selectSettingsTab(_ tab: SettingsTab) {
        if settingsSaving || botInfoSaving { return }
        if botInfoBotId != nil {
            if botInfoDirty {
                pendingBotInfoAction = .openGlobalSettings(tab)
            } else {
                botInfoBotId = nil
                clearBotInfoDirty()
                settingsReturnToBotInfo = nil
                settingsTab = tab
            }
            return
        }
        if settingsTab == tab { return }
        if settingsDirty { pendingSettingsTab = tab } else { settingsTab = tab }
    }
    func registerSettingsHandlers(for tab: SettingsTab, dirty: Bool, save: @escaping () async -> Bool, discard: @escaping () -> Void) { settingsHandlerOwner = tab; settingsDirty = dirty; settingsSaveAction = save; settingsDiscardAction = discard }
    func updateSettingsDirty(for tab: SettingsTab, dirty: Bool) {
        guard settingsHandlerOwner == nil || settingsHandlerOwner == tab else { return }; settingsHandlerOwner = tab; settingsDirty = dirty
    }
    func clearSettingsHandlers(for tab: SettingsTab) {
        guard settingsHandlerOwner == tab else { return }
        clearSettingsDirty()
    }
    func clearSettingsDirty() { settingsDirty = false; settingsSaving = false; requestLeaveSettings = false; pendingSettingsTab = nil; pendingSettingsBotId = nil; settingsHandlerOwner = nil; settingsSaveAction = nil; settingsDiscardAction = nil }
    func requestSettingsBack(fallback: (() -> Void)? = nil) {
        if settingsSaving { return }
        if settingsDirty { requestLeaveSettings = true } else if let fallback { fallback() } else { leaveSettings() }
    }
    func requestExitSettings() { requestSettingsBack() }
    func leaveSettings(ignoreReturnToBot: Bool = false) {
        if !ignoreReturnToBot, let ret = settingsReturnToBotInfo {
            settingsReturnToBotInfo = nil
            clearSettingsDirty()
            settingsDrafts.resetAll()
            botInfoSection = ret.section
            botInfoBotId = ret.botId
            if case .settings = botInfoReturnTarget {
                inSettings = true
            } else {
                inSettings = false
            }
            return
        }
        settingsReturnToBotInfo = nil
        botInfoBotId = nil
        clearBotInfoDirty()
        clearBotInfoDraft()
        settingsDrafts.resetAll()
        guard inSettings else {
            clearSettingsDirty()
            return
        }
        inSettings = false
        clearSettingsDirty()
        preferredColumn = (columnBeforeSettings == .detail && selected != nil) ? .detail : .sidebar
    }
    func hasUnreadLatestStage(_ botId: String) -> Bool {
        guard let id = botStages[botId]?.unreadLatestStageId else { return false }; return !id.isEmpty
    }
    func clearUnreadLatestStage(botId: String) {
        guard var st = botStages[botId], st.unreadLatestStageId != nil else { return }; st.unreadLatestStageId = nil
        botStages[botId] = st
    }
    func selectStageTab(botId: String, tabId: String, newTabTitle: String) {
        var st = StageStateOps.ensureNonEmpty(botStages[botId] ?? BotStageState(), newTabTitle: newTabTitle); st.activeTabId = tabId; st.unreadLatestStageId = nil
        botStages[botId] = st
    }
    func closeStageTab(botId: String, tabId: String, newTabTitle: String) {
        let cur = botStages[botId] ?? BotStageState()
        botStages[botId] = StageStateOps.close(cur, tabId: tabId, newTabTitle: newTabTitle)
    }
    func closeTerminalTabs(terminalId: String, newTabTitle: String) {
        let tid = terminalId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tid.isEmpty else { return }
        let zombieTabId = "terminal:\(tid)"
        for (bid, st) in botStages {
            var cur = st
            var changed = false
            for tb in st.tabs where tb.kind == .terminal && (tb.terminalId == tid || tb.id == zombieTabId) {
                cur = StageStateOps.close(cur, tabId: tb.id, newTabTitle: newTabTitle)
                changed = true
            }
            if changed {
                botStages[bid] = cur
            }
        }
    }
    func stripFileTabs(newTabTitle: String) {
        for (bid, st) in botStages {
            let filtered = st.tabs.filter { $0.kind != .files && ($0.kind != .file || $0.isMediaFile) }
            if filtered.count != st.tabs.count {
                var next = st; next.tabs = filtered
                botStages[bid] = StageStateOps.ensureNonEmpty(next, newTabTitle: newTabTitle)
            }
        }
    }
    func ensureStageTab(botId: String, newTabTitle: String) {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !bid.isEmpty else { return }
        if botStages[bid]?.tabs.isEmpty ?? true { botStages[bid] = StageStateOps.ensureNonEmpty(botStages[bid] ?? BotStageState(), newTabTitle: newTabTitle) }
    }
    private func presentDesktop(_ next: DesktopPresentation, deferAfterModal: Bool) {
        #if os(iOS)
        if deferAfterModal {
            let seq = deepLinkRouteSeq
            Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(350))
                guard let self, self.deepLinkRouteSeq == seq, self.desktop == nil else { return }
                self.setDesktopPresentation(next)
            }
            return
        }
        #endif
        setDesktopPresentation(next)
    }
    func openMediaAttachment(botId: String?, media: MessageMedia, compact: Bool, verticalIsCompact: Bool = false, fromPresentedSheet: Bool = false) {
        let bid = (botId ?? selected ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !media.isXlsxAttachment && StageStateOps.shouldUseFullscreenMediaPreview(compact: compact, verticalIsCompact: verticalIsCompact) {
            let pres = FullscreenMediaPreviewPresentation(botId: bid, media: media)
            let hadModal = (sheet != nil) || detailOpen || fromPresentedSheet
            if sheet != nil { sheet = nil }
            if detailOpen { detailOpen = false }
            #if os(iOS)
            if hadModal {
                let seq = deepLinkRouteSeq
                Task { @MainActor [weak self] in
                    try? await Task.sleep(for: .milliseconds(350))
                    guard let self, self.deepLinkRouteSeq == seq else { return }
                    self.htmlPreview = pres
                }
                return
            }
            #endif
            htmlPreview = pres
            return
        }
        openStage(botId: bid, tab: StageStateOps.mediaFileTab(media: media, botId: bid), replaceNew: false, fromPresentedSheet: fromPresentedSheet)
    }
    func openStage(botId: String?, tab: StageTab, replaceNew: Bool = false, fromPresentedSheet: Bool = false) {
        let bid = (botId ?? selected ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hadModal = (sheet != nil) || detailOpen || fromPresentedSheet
        ClientDiagnosticsLogger.shared.log(
            "info",
            category: "nav",
            "openStage",
            fields: [
                "botId": bid,
                "taskId": tab.taskId ?? "",
                "kind": tab.rawKind.isEmpty ? tab.kind.rawValue : tab.rawKind,
                "hadModal": hadModal ? "true" : "false",
            ]
        )
        sheet = nil
        if inSettings { leaveSettings(ignoreReturnToBot: true) }
        detailOpen = false; var cur = botStages[bid] ?? BotStageState(); cur = replaceNew ? StageStateOps.replaceNewOrOpen(cur, tab: tab) : StageStateOps.upsert(cur, tab: tab, activate: true); cur.unreadLatestStageId = nil
        botStages[bid] = cur
        if !bid.isEmpty, selected != bid { openBot(bid) }
        let target = (tab.kind == .desktop ? (tab.target ?? "local") : "local"); let presBotId = bid.isEmpty ? nil : bid
        if tab.kind == .desktop { onPrewarmDesktop?(target) }
        if desktop == nil {
            presentDesktop(DesktopPresentation(target: target, botId: presBotId, openSeq: nextDesktopOpenSeq()), deferAfterModal: hadModal)
        } else {
            if desktop?.botId != presBotId { desktop?.botId = presBotId }
            if tab.kind == .desktop {
                desktop?.standalone = false
                desktop?.gridMode = false
                desktop?.target = target
                desktop?.openSeq = nextDesktopOpenSeq()
            }
        }
    }
    func replaceStageTab(botId: String?, oldTabId: String, with tab: StageTab) {
        let bid = (botId ?? selected ?? "").trimmingCharacters(in: .whitespacesAndNewlines); var cur = botStages[bid] ?? BotStageState(); cur = StageStateOps.replaceTab(cur, oldTabId: oldTabId, with: tab)
        botStages[bid] = cur
    }
    func openStage(botId: String?, ref: StageRef, fromPresentedSheet: Bool = false) {
        let tab = StageStateOps.tab(from: ref, botId: botId, filesTitle: L.t("stageFilesTab"), desktopTitle: L.t("stageDesktopTab"), newTabTitle: L.t("stageNewTab"))
        openStage(botId: botId, tab: tab, replaceNew: false, fromPresentedSheet: fromPresentedSheet)
    }
    func openLatestStage(botId: String, latestStage: StageRef?) {
        if let latestStage {
            openStage(botId: botId, ref: latestStage)
            return
        }
        if let existing = botStages[botId], !existing.tabs.isEmpty {
            let hadModal = (sheet != nil) || detailOpen
            ClientDiagnosticsLogger.shared.log(
                "info",
                category: "nav",
                "openLatestStage",
                fields: [
                    "botId": botId,
                    "taskId": existing.activeTab?.taskId ?? "",
                    "kind": existing.activeTab?.kind.rawValue ?? "stage",
                    "hadModal": hadModal ? "true" : "false",
                ]
            )
            clearUnreadLatestStage(botId: botId)
            sheet = nil
            if inSettings { leaveSettings(ignoreReturnToBot: true) }
            detailOpen = false; let target = existing.activeTab?.target ?? "local"
            if desktop == nil { presentDesktop(DesktopPresentation(target: target, botId: botId, openSeq: nextDesktopOpenSeq()), deferAfterModal: hadModal) } else {
                if desktop?.botId != botId { desktop?.botId = botId }
                if !target.isEmpty, desktop?.target != target { desktop?.target = target }
                if existing.activeTab?.kind == .desktop { desktop?.openSeq = nextDesktopOpenSeq() }
            }
            return
        }
        openStage(botId: botId, tab: StageStateOps.newTab(title: L.t("stageNewTab")), replaceNew: false)
    }
    func openDesktop(_ target: String = "local", botId: String? = nil) {
        let resolved = target.trimmingCharacters(in: .whitespacesAndNewlines); let dest = resolved.isEmpty ? "local" : resolved; onPrewarmDesktop?(dest); let tab = StageStateOps.desktopTab(target: dest, title: L.t("stageDesktopTab"))
        openStage(botId: botId ?? selected, tab: tab, replaceNew: false)
    }
    func openStandaloneDesktop(target: String = "local") {
        let resolved = target.trimmingCharacters(in: .whitespacesAndNewlines); let dest = resolved.isEmpty ? "local" : resolved
        onPrewarmDesktop?(dest)
        #if os(macOS)
        if let openDedicatedWindow = onOpenStandaloneDesktopWindow {
            openDedicatedWindow(dest)
            return
        }
        #endif
        let hadModal = (sheet != nil) || detailOpen
        sheet = nil
        if inSettings { leaveSettings(ignoreReturnToBot: true) }
        detailOpen = false
        let next = DesktopPresentation(target: dest, botId: nil, standalone: true, gridMode: false, openSeq: nextDesktopOpenSeq())
        if desktop == nil { presentDesktop(next, deferAfterModal: hadModal) } else { setDesktopPresentation(next) }
    }
    func openStandaloneDesktopGrid() {
        let hadModal = (sheet != nil) || detailOpen
        sheet = nil
        if inSettings { leaveSettings(ignoreReturnToBot: true) }
        detailOpen = false
        let next = DesktopPresentation(target: "local", botId: nil, standalone: true, gridMode: true)
        if desktop == nil { presentDesktop(next, deferAfterModal: hadModal) } else { setDesktopPresentation(next) }
    }
    func resolveQuickDesktopSingleTarget(hub: HubStore) -> String? {
        if let firstTakeover = hub.takeovers.first {
            return StageStateOps.resolveTakeoverTarget(takeover: firstTakeover)
        }
        let targets = hub.physicalDesktopTargets
        if targets.count > 1 {
            let remoteTargets = targets.filter { !hub.isSelfControlDesktopTarget($0.id) }
            if remoteTargets.count == 1, let only = remoteTargets.first {
                return only.id
            }
            return nil
        }
        let activeTarget = hub.activeDesktopTarget.target.trimmingCharacters(in: .whitespacesAndNewlines)
        return targets.first?.id ?? (activeTarget.isEmpty ? "local" : activeTarget)
    }
    func openQuickDesktop(hub: HubStore) {
        if let singleTarget = resolveQuickDesktopSingleTarget(hub: hub) {
            openStandaloneDesktop(target: singleTarget)
        } else {
            openStandaloneDesktopGrid()
        }
    }
    func openFiles(botId: String, path: String? = nil) {
        let clean = (path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let tab = clean.isEmpty
            ? StageStateOps.filesTab(title: L.t("stageFilesTab"))
            : StageStateOps.fileTab(path: clean)
        openStage(botId: botId, tab: tab, replaceNew: false)
    }
    func openTask(botId: String, task: BotTask, replaceNew: Bool = false, fromPresentedSheet: Bool = false) {
        let tab = StageStateOps.taskTab(task: task)
        openStage(botId: botId, tab: tab, replaceNew: replaceNew, fromPresentedSheet: fromPresentedSheet)
    }
    func openTask(botId: String, taskId: String, title: String? = nil, replaceNew: Bool = false, fromPresentedSheet: Bool = false) {
        let tab = StageStateOps.taskTab(taskId: taskId, title: title, botId: botId, defaultTitle: L.t("stageTaskTab"))
        openStage(botId: botId, tab: tab, replaceNew: replaceNew, fromPresentedSheet: fromPresentedSheet)
    }
    func openRipple(botId: String, ripple: Ripple, replaceNew: Bool = false) {
        let tab = StageStateOps.rippleTab(ripple: ripple)
        openStage(botId: botId, tab: tab, replaceNew: replaceNew)
    }
    func openRipple(botId: String, rippleId: String, title: String? = nil, replaceNew: Bool = false) {
        let tab = StageStateOps.rippleTab(rippleId: rippleId, title: title, botId: botId, defaultTitle: L.t("stageRippleTab"))
        openStage(botId: botId, tab: tab, replaceNew: replaceNew)
    }
    func handleStageOpen(_ ev: StageOpenEvent) {
        let targetBot = (ev.botId ?? selected ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !targetBot.isEmpty else { return }; let tab = StageStateOps.tab(from: ev, filesTitle: L.t("stageFilesTab"), desktopTitle: L.t("stageDesktopTab"), newTabTitle: L.t("stageNewTab")); let alreadyInStageForBot = desktop != nil && (desktop?.botId == targetBot || selected == targetBot); let shouldAutoActivate = alreadyInStageForBot || (ev.autoOpen == true); var cur = botStages[targetBot] ?? BotStageState(); cur = StageStateOps.upsert(cur, tab: tab, activate: shouldAutoActivate || cur.activeTabId.isEmpty); cur.unreadLatestStageId = shouldAutoActivate ? nil : (ev.id ?? tab.id)
        botStages[targetBot] = cur
        if ev.autoOpen == true && !alreadyInStageForBot { openStage(botId: targetBot, tab: tab, replaceNew: false) }
    }
    func closeStage() {
        let wasPresentingDesktop = desktop != nil
        ClientDiagnosticsLogger.shared.log(
            "info",
            category: "nav",
            "closeStage",
            fields: [
                "botId": desktop?.botId ?? selected ?? "",
                "taskId": "",
                "kind": desktop?.standalone == true ? "desktop" : "stage",
                "hadModal": "false",
            ]
        )
        setDesktopPresentation(nil)
        if wasPresentingDesktop {
            htmlPreview = nil
            imageGallery = nil
        }
    }
}
#if os(iOS)
private final class PendingInterruptDarwinObserver {
    static let shared = PendingInterruptDarwinObserver(); private var started = false
    private init() {}
    func start() {
        guard !started else { return }; started = true; let center = CFNotificationCenterGetDarwinNotifyCenter()
        CFNotificationCenterAddObserver(
            center,
            Unmanaged.passUnretained(self).toOpaque(),
            { _, _, _, _, _ in
                DispatchQueue.main.async { NotificationCenter.default.post(name: PebbleSharedStore.pendingInterruptNotification, object: nil) }
            },
            PebbleSharedStore.pendingInterruptDarwinName as CFString,
            nil,
            .deliverImmediately
        )
    }
}
#endif
#if os(macOS)
@MainActor
private final class MacMemoryPressureMonitor {
    static let shared = MacMemoryPressureMonitor()
    private var source: DispatchSourceMemoryPressure?
    private var handler: (@MainActor () -> Void)?
    private init() {}
    func start(onPressure: @escaping @MainActor () -> Void) {
        handler = onPressure
        guard source == nil else { return }
        let src = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .main)
        src.setEventHandler { [weak self] in
            Task { @MainActor in self?.handler?() }
        }
        src.resume()
        source = src
    }
}
#endif
#if os(iOS)
private enum RootFullScreenCover: Identifiable {
    case desktop(DesktopPresentation)
    case imageGallery(ImageGalleryPresentation)
    case htmlPreview(FullscreenMediaPreviewPresentation)

    var id: String {
        switch self {
        case let .desktop(pres): return "desktop:\(pres.id.uuidString)"
        case let .imageGallery(pres): return "gallery:\(pres.id.uuidString)"
        case let .htmlPreview(pres): return "html:\(pres.id)"
        }
    }
}

private struct RootFullScreenCoverContent: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let cover: RootFullScreenCover
    let palette: Palette
    let compact: Bool
    let verticalCompact: Bool
    let windowVisible: Bool
    let appActive: Bool
    let desktopKeepalive: Bool
    let desktopBackgroundPaused: Bool
    let resolvedScheme: ColorScheme

    var body: some View {
        switch cover {
        case let .desktop(pres):
            DesktopView(
                initialTarget: pres.target,
                initialBotId: pres.standalone ? nil : (pres.botId ?? router.selected),
                standalone: pres.standalone,
                initialGridMode: pres.gridMode,
                onClose: { router.closeStage() }
            )
            .deepLinkConfirmationAlerts(active: true)
            .environment(\.palette, palette)
            .environment(\.hubCompact, compact)
            .environment(\.hubVerticalCompact, verticalCompact)
            .environment(\.hubWindowVisible, windowVisible)
            .environment(\.hubAppActive, appActive)
            .environment(\.hubDesktopKeepalive, desktopKeepalive)
            .environment(\.hubDesktopBackgroundPaused, desktopBackgroundPaused)
            .environment(\.pebbleStageAnimationsActive, windowVisible && appActive && PebbleEnergyBudget.shared.allowsPrimaryAnimation)
            .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
            .environment(router)
            .environment(hub)
            .tint(palette.accent)
            .buttonBorderShape(.capsule)
            .font(AppFont.font(.body))
            .dynamicTypeSize(...DynamicTypeSize.accessibility3)
            .environment(\.colorScheme, resolvedScheme)
        case let .imageGallery(pres):
            ImageGalleryViewer(presentation: pres, onClose: { router.imageGallery = nil })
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
            HtmlArtifactPreviewOverlay(title: pres.title, mediaURL: pres.url, onClose: { router.htmlPreview = nil })
                .environment(\.palette, palette)
                .environment(\.hubCompact, compact)
                .environment(\.hubVerticalCompact, verticalCompact)
                .environment(hub)
                .tint(palette.accent)
                .buttonBorderShape(.capsule)
                .font(AppFont.font(.body))
                .dynamicTypeSize(...DynamicTypeSize.accessibility3)
                .environment(\.colorScheme, resolvedScheme)
        }
    }
}

private struct RootFullScreenCoverModifier: ViewModifier {
    @Environment(Router.self) private var router
    let palette: Palette
    let compact: Bool
    let verticalCompact: Bool
    let windowVisible: Bool
    let appActive: Bool
    let desktopKeepalive: Bool
    let desktopBackgroundPaused: Bool
    let resolvedScheme: ColorScheme

    func body(content: Content) -> some View {
        let binding = Binding<RootFullScreenCover?>(
            get: {
                if let pres = router.desktop { return .desktop(pres) }
                if let pres = router.imageGallery { return .imageGallery(pres) }
                if let pres = router.htmlPreview { return .htmlPreview(pres) }
                return nil
            },
            set: { next in
                guard next == nil else { return }
                if router.desktop != nil {
                    router.closeStage()
                } else if router.imageGallery != nil {
                    router.imageGallery = nil
                } else if router.htmlPreview != nil {
                    router.htmlPreview = nil
                }
            }
        )
        content.fullScreenCover(item: binding) { cover in
            RootFullScreenCoverContent(
                cover: cover,
                palette: palette,
                compact: compact,
                verticalCompact: verticalCompact,
                windowVisible: windowVisible,
                appActive: appActive,
                desktopKeepalive: desktopKeepalive,
                desktopBackgroundPaused: desktopBackgroundPaused,
                resolvedScheme: resolvedScheme
            )
        }
    }
}
#endif

private struct RootSheetEnvironmentModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let macStage: Bool
    let palette: Palette
    let compact: Bool
    let windowVisible: Bool
    let appActive: Bool
    let desktopKeepalive: Bool
    let desktopBackgroundPaused: Bool
    let resolvedScheme: ColorScheme

    func body(content: Content) -> some View {
        content
            .deepLinkConfirmationAlerts(active: DeepLinkRoute.shouldPresentConfirmationOnSheet(macStage: macStage, hasDesktop: router.desktop != nil))
            .environment(\.palette, palette)
            .environment(\.hubCompact, compact)
            .environment(\.hubWindowVisible, windowVisible)
            .environment(\.hubAppActive, appActive)
            .environment(\.hubDesktopKeepalive, desktopKeepalive)
            .environment(\.hubDesktopBackgroundPaused, desktopBackgroundPaused)
            .environment(\.pebbleStageAnimationsActive, windowVisible && appActive && PebbleEnergyBudget.shared.allowsPrimaryAnimation)
            .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
            .environment(router)
            .environment(hub)
            .tint(palette.accent)
            .buttonBorderShape(.capsule)
            .font(AppFont.font(.body))
            .dynamicTypeSize(...DynamicTypeSize.accessibility3)
            .environment(\.colorScheme, resolvedScheme)
    }
}

struct RootView: View {
    var regressionConfig: RegressionLaunchConfig? = nil
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router
    @Environment(\.horizontalSizeClass) private var hsc
    #if os(iOS)
    @Environment(\.verticalSizeClass) private var vsc
    #endif
    @Environment(\.scenePhase) private var phase; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubAppActive) private var appActive; @Environment(\.hubDesktopKeepalive) private var desktopKeepalive; @Environment(\.hubDesktopBackgroundPaused) private var desktopBackgroundPaused; @Environment(\.accessibilityReduceMotion) private var reduceMotion; @State private var resumingFromBackground = false; @State private var resumeTracker = ForegroundResumeTracker(); @State private var columnVisibility: NavigationSplitViewVisibility = .all; @State private var columnVisibilityBeforeSettings: NavigationSplitViewVisibility? = nil; @State private var showDelayedConnecting = false; @State private var mainSplitMotion = HubStageSidebarMotionState.liveForPlatform(); private var showGate: Bool { shouldShowConnectionGate(managedMode: hub.managedMode, hasActiveServer: hub.activeServer != nil, connState: hub.connState) }
    var body: some View {
        let dark = PlatformAppearance.shared.resolvedDark(themePref: hub.themePref); let palette = Palette.resolved(dark: dark)
        let resolvedScheme: ColorScheme = dark ? .dark : .light
        #if os(macOS)
        let compact = false
        let verticalCompact = false
        let macStage = true
        #else
        let compact = hsc == .compact
        let verticalCompact = vsc == .compact
        let macStage = false
        #endif
        @Bindable var r = router
        Group {
            if showGate {
                #if os(macOS)
                VStack(spacing: 14) {
                    StatusText(text: hub.connError.isEmpty ? hub.t("connFailed") : hub.connError)
                    HStack(spacing: 10) {
                        Button(hub.t("retry")) {
                            Task { await hub.reconnect() }
                        }.buttonStyle(.borderedProminent).tint(palette.accent).hubProminentForeground()
                        Button(hub.t("macSwitchMode")) {
                            Task { await DesktopHostManager.shared.resetMode() }
                        }.buttonStyle(.bordered)
                    }
                }.frame(maxWidth: .infinity, maxHeight: .infinity).background(palette.page).macRestoreWindowToolbar()
                #else
                ConnectView(startScan: false, isGate: true)
                #endif
            } else if macStage, let pres = router.desktop {
                DesktopView(initialTarget: pres.target, initialBotId: pres.standalone ? nil : (pres.botId ?? router.selected), standalone: pres.standalone, initialGridMode: pres.gridMode, inDedicatedWindow: false, onClose: { router.closeStage() }).id(pres.id)
            } else {
                let inspectorPresented = Binding<Bool>(
                    get: {
                        guard !router.inSettings, router.botInfoBotId == nil, let id = router.selected else { return false }
                        return hub.botIndex(for: id) != nil && router.detailOpen
                    },
                    set: { next in
                        let hasBot = !router.inSettings && router.botInfoBotId == nil && router.selected.map { id in
                            hub.botIndex(for: id) != nil
                        } == true
                        router.detailOpen = hasBot ? next : false
                    }
                )
                Group {
                    if compact {
                        RootCompactWorkspaceView(
                            inspectorPresented: inspectorPresented,
                            palette: palette,
                            compact: compact,
                            windowVisible: windowVisible,
                            desktopKeepalive: desktopKeepalive,
                            desktopBackgroundPaused: desktopBackgroundPaused,
                            resolvedScheme: resolvedScheme
                        )
                    } else {
                        RootWideWorkspaceView(
                            inspectorPresented: inspectorPresented,
                            columnVisibility: $columnVisibility,
                            columnVisibilityBeforeSettings: $columnVisibilityBeforeSettings,
                            showDelayedConnecting: showDelayedConnecting,
                            mainSplitMotion: mainSplitMotion,
                            palette: palette,
                            compact: compact,
                            windowVisible: windowVisible,
                            desktopKeepalive: desktopKeepalive,
                            desktopBackgroundPaused: desktopBackgroundPaused,
                            resolvedScheme: resolvedScheme
                        )
                    }
                }
                .safeAreaInset(edge: .top, spacing: 0) {
                    if let upd = hub.updateStatus, upd.isApplying {
                        GlobalUpgradeBannerView(status: upd)
                    }
                }
            }
        }.task(id: "\(hub.connState == .connecting)-\(hub.bots.isEmpty)") {
            guard hub.connState == .connecting else { showDelayedConnecting = false; return }
            let delayMs = ConnectionBannerPolicy.delayMilliseconds(hasCachedContent: !hub.bots.isEmpty)
            try? await Task.sleep(for: .milliseconds(delayMs))
            guard !Task.isCancelled, hub.connState == .connecting else { return }
            showDelayedConnecting = true
        }.tint(palette.accent).buttonBorderShape(.capsule).font(AppFont.font(.body)).dynamicTypeSize(...DynamicTypeSize.accessibility3).environment(\.palette, palette).environment(\.hubCompact, compact).environment(\.hubVerticalCompact, verticalCompact).environment(\.hubDesktopStageOccluded, router.desktop != nil).environment(\.colorScheme, resolvedScheme)
        .sheet(item: $r.sheet) { route in
            SheetHost(route: route)
                .modifier(RootSheetEnvironmentModifier(
                    macStage: macStage,
                    palette: palette,
                    compact: compact,
                    windowVisible: windowVisible,
                    appActive: appActive,
                    desktopKeepalive: desktopKeepalive,
                    desktopBackgroundPaused: desktopBackgroundPaused,
                    resolvedScheme: resolvedScheme
                ))
        }.onChange(of: router.selected) { _, id in
            if id == nil { router.detailOpen = false }
        }.onChange(of: compact) { wasCompact, nowCompact in
            handleCompactTransition(wasCompact: wasCompact, nowCompact: nowCompact)
        }.onChange(of: router.preferredColumn) { _, col in
            if compact && col == .sidebar { router.scheduleCompactPopCleanup() } else if col == .detail { router.cancelCompactPopCleanup() }
        }.lanJoinApprovalAlert()
        .ownerPINPromptAlert(scope: .global)
        #if os(iOS)
        .deepLinkConfirmationAlerts(active: router.sheet == nil && router.desktop == nil)
        .modifier(RootFullScreenCoverModifier(
            palette: palette,
            compact: compact,
            verticalCompact: verticalCompact,
            windowVisible: windowVisible,
            appActive: appActive,
            desktopKeepalive: desktopKeepalive,
            desktopBackgroundPaused: desktopBackgroundPaused,
            resolvedScheme: resolvedScheme
        ))
        #else
        .hubImageGalleryHost(
            presentation: Binding(
                get: { router.imageGallery },
                set: { if $0 == nil { router.imageGallery = nil } }
            ),
            palette: palette,
            compact: compact,
            verticalCompact: verticalCompact,
            hub: hub
        )
        #endif
        .onChange(of: hub.pendingStageOpen) { _, ev in
            guard let ev else { return }
            router.handleStageOpen(ev)
            hub.pendingStageOpen = nil
        }.onChange(of: hub.pendingClosedTerminalId) { _, tid in
            guard let tid, !tid.isEmpty else { return }
            router.closeTerminalTabs(terminalId: tid, newTabTitle: hub.t("stageNewTab"))
            hub.pendingClosedTerminalId = nil
        }.onChange(of: showGate) { _, gate in
            if gate {
                router.sheet = nil
                router.desktop = nil
                router.htmlPreview = nil
                router.imageGallery = nil
                router.closeBot()
            } else {
                hub.setMainChatOccludedByStage(router.desktop != nil)
            applyPendingDeepLinkIfReady(compact: compact)
                if hub.connState == .connected { router.consumePendingBotIfAvailable(bots: hub.bots) }
                router.restoreLastSelectedBotIfNeeded(bots: hub.bots, compact: compact)
            }
        }.onChange(of: router.desktop != nil) { _, covering in
            hub.setMainChatOccludedByStage(covering)
        }.onChange(of: phase) { _, new in
            handleScenePhaseChange(new)
        }
        .onAppear {
            handleRootAppear(compact: compact)
        }
        #if os(iOS)
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.didReceiveMemoryWarningNotification)) { _ in
            ClientDiagnosticsLogger.shared.recordMemoryWarning(reason: "didReceiveMemoryWarning")
            hub.trimMemoryForBackground(aggressive: true)
        }
        .onReceive(NotificationCenter.default.publisher(for: PebbleSharedStore.pendingInterruptNotification)) { _ in drainPendingIntentInterruptIfConnected() }
        .onOpenURL { url in _ = handleAppDeepLink(url, hub: hub, router: router, compact: compact, regressionConfig: regressionConfig) }
        .onContinueUserActivity(AppleCredentialExchangeCoordinator.activityTypeName) { activity in
            if AppleCredentialExchangeCoordinator.shared.handleUserActivity(activity) {
                router.openSettingsTab(.vault, compact: compact)
            }
        }
        .task(id: regressionConfig.map { "ios-reg|\($0.url)|\($0.token)" } ?? "") {
            guard let reg = regressionConfig else { return }
            hub.connState = .connecting
            try? await hub.connectEphemeralServer(address: reg.url, token: reg.token)
        }
        .task(id: regressionConfig?.cmdFile ?? "") {
            guard let reg = regressionConfig, let cmdFile = reg.cmdFile else { return }
            while !Task.isCancelled {
                let cmd = await Task.detached(priority: .utility) { RegressionCommandChannel.readCommand(from: cmdFile) }.value
                if let cmd, cmd.seq > router.lastRegressionCmdSeq {
                    router.lastRegressionCmdSeq = cmd.seq
                    let ok = await handleIOSRegressionCommand(cmd, compact: compact)
                    if let ackFile = reg.ackFile {
                        let ack = RegressionAckPayload(seq: cmd.seq, ok: ok, url: cmd.url)
                        await Task.detached(priority: .utility) { _ = RegressionCommandChannel.writeAck(ack, to: ackFile) }.value
                    }
                }
                try? await Task.sleep(for: .milliseconds(150))
            }
        }
        #endif
        .onReceive(NotificationCenter.default.publisher(for: .hubOpenSettings)) { _ in router.openSettings(compact: compact) }
        .onReceive(NotificationCenter.default.publisher(for: .hubOpenVaultImport)) { _ in router.openSettingsTab(.vault, compact: compact) }
        .onReceive(NotificationCenter.default.publisher(for: .hubNewBot)) { _ in
            if hub.isConnected {
                router.sheet = .createBot
            }
        }.onReceive(NotificationCenter.default.publisher(for: .hubOpenDesktop)) { _ in
            if !showGate && hub.isConnected { router.openQuickDesktop(hub: hub) }
        }.onChange(of: hub.bots.map(\.id)) { _, _ in
            hub.setMainChatOccludedByStage(router.desktop != nil)
            applyPendingDeepLinkIfReady(compact: compact)
            if hub.connState == .connected { router.consumePendingBotIfAvailable(bots: hub.bots) }
            if !showGate { router.restoreLastSelectedBotIfNeeded(bots: hub.bots, compact: compact) }
        }.onChange(of: hub.connState) { _, st in
            hub.setMainChatOccludedByStage(router.desktop != nil)
            applyPendingDeepLinkIfReady(compact: compact)
            if st == .connected {
                router.consumePendingBotIfAvailable(bots: hub.bots)
                #if os(iOS)
                drainPendingIntentInterruptIfConnected()
                #endif
            }
            if !showGate { router.restoreLastSelectedBotIfNeeded(bots: hub.bots, compact: compact) }
        }.onChange(of: router.pendingDeepLink) { _, _ in applyPendingDeepLinkIfReady(compact: compact) }.onChange(of: router.pendingBotId) { _, _ in
            if hub.connState == .connected { router.consumePendingBotIfAvailable(bots: hub.bots) }
        }.overlay(alignment: .bottom) {
            HubToastOverlay(
                message: hub.toastMessage,
                actionLabel: hub.toastActionLabel,
                onAction: hub.toastAction.map { act in { hub.clearToast(); act() } },
                palette: palette
            )
        }
    }
    private func handleCompactTransition(wasCompact: Bool, nowCompact: Bool) {
        router.cancelCompactPopCleanup()
        if let reconciledSection = CompactTransitionPolicy.reconcileBotInfoCompactSection(
            wasCompact: wasCompact,
            isCompact: nowCompact,
            activeBotInfoId: router.botInfoBotId,
            currentSection: router.botInfoSection,
            currentCompactSection: router.botInfoCompactSection
        ), router.botInfoCompactSection != reconciledSection {
            router.botInfoCompactSection = reconciledSection
        }
        if let reconciledTab = CompactTransitionPolicy.reconcileSettingsTab(
            wasCompact: wasCompact,
            isCompact: nowCompact,
            inSettings: router.inSettings,
            currentTab: router.settingsTab,
            defaultTab: .local
        ), router.settingsTab != reconciledTab {
            router.settingsTab = reconciledTab
        }
        if CompactTransitionPolicy.shouldKeepDetailColumnOnFold(
            wasCompact: wasCompact,
            isCompact: nowCompact,
            selectedBotId: router.selected,
            inSettings: router.inSettings,
            botInfoBotId: router.botInfoBotId
        ), router.preferredColumn != .detail {
            router.preferredColumn = .detail
        }
    }
    private func handleScenePhaseChange(_ new: ScenePhase) {
        let mapped: AppLifecyclePhase = switch new {
        case .active: .active
        case .inactive: .inactive
        case .background: .background
        @unknown default: .inactive
        }
        let shouldResume = resumeTracker.record(phase: mapped)
        hub.setAppActive(new == .active)
        if new == .background {
            ClientDiagnosticsLogger.shared.markCleanBackground()
            if StreamTelemetryProbe.shared.isEnabled { StreamTelemetryProbe.shared.flush() }
            hub.trimMemoryForBackground(aggressive: true)
        } else if new == .active {
            ClientDiagnosticsLogger.shared.markActive()
            let streamNeedsRecovery = hub.connState == .connected && (!hub.online || hub.stream.isStale(threshold: 14))
            if (shouldResume || streamNeedsRecovery) && !resumingFromBackground {
                resumingFromBackground = true
                Task {
                    defer { resumingFromBackground = false }
                    await hub.resume()
                    #if os(iOS)
                    drainPendingIntentInterruptIfConnected()
                    #endif
                }
            } else {
                #if os(iOS)
                drainPendingIntentInterruptIfConnected()
                #endif
            }
        }
    }
    private func handleRootAppear(compact: Bool) {
        if StreamTelemetryProbe.shared.isEnabled {
            StreamTelemetryProbe.shared.startDisplaySampling()
        }
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(250))
            ClientDiagnosticsLogger.shared.startSession()
        }
        router.onPrewarmDesktop = { [weak hub] target in hub?.prewarmDesktopSession(target: target) }
        #if os(iOS)
        hub.setAppActive(phase == .active)
        PendingInterruptDarwinObserver.shared.start()
        PushManager.shared.onDeepLink = { url in _ = handleAppDeepLink(url, hub: hub, router: router, compact: compact, regressionConfig: regressionConfig) }
        drainPendingIntentInterruptIfConnected()
        #else
        hub.setAppActive(NSApp.isActive)
        #endif
        hub.setMainChatOccludedByStage(router.desktop != nil)
        applyPendingDeepLinkIfReady(compact: compact)
        if hub.connState == .connected { router.consumePendingBotIfAvailable(bots: hub.bots) }
        if !showGate { router.restoreLastSelectedBotIfNeeded(bots: hub.bots, compact: compact) }
    }
    #if os(iOS)
    private func handleIOSRegressionCommand(_ cmd: RegressionCommandPayload, compact: Bool) async -> Bool {
        guard let route = DeepLinkRoute.parse(cmd.url) else { return false }
        switch route.action {
        case .connect, .appearance: break
        default:
            var waitedMs = 0
            while (!hub.isConnected || hub.bots.isEmpty) && hub.connState != .error && hub.connState != .unauthorized && waitedMs < 4000 {
                if Task.isCancelled { return false }
                try? await Task.sleep(for: .milliseconds(50))
                waitedMs += 50
            }
        }
        switch route.action {
        case let .bot(_, panel, stageKind, _, _, _, _):
            if panel != .stage && stageKind == nil && router.desktop != nil {
                router.closeStage()
                try? await Task.sleep(for: .milliseconds(350))
            }
        case .settings, .closeSettings, .createBot:
            if router.desktop != nil {
                router.closeStage()
                try? await Task.sleep(for: .milliseconds(350))
            }
        default: break
        }
        return handleAppDeepLink(route, hub: hub, router: router, compact: compact, canNavigate: !showGate, regressionConfig: regressionConfig)
    }
    private func drainPendingIntentInterruptIfConnected() {
        guard hub.isConnected, !resumingFromBackground else { return }
        if let pendingBotId = PebbleSharedStore.consumePendingInterrupt() {
            Task { _ = try? await hub.interruptBot(pendingBotId) }
        }
    }
    #endif
    private func applyPendingDeepLinkIfReady(compact: Bool) {
        guard hub.isConnected, !showGate, let pending = router.pendingDeepLink else { return }
        if case .bot = pending.action, hub.bots.isEmpty { return }
        router.pendingDeepLink = nil
        if let pendingInterrupt = DeepLinkRoute.pendingInterrupt(from: pending) { router.pendingInterruptConfirm = pendingInterrupt; return }
        if let theme = pending.theme { hub.themePref = theme }
        if let lang = pending.lang { hub.langPref = lang }
        applyDeepLinkAction(pending.action, hub: hub, router: router, compact: compact)
    }
}
private enum CompactNavRoute: Hashable {
    case bot(String)
    case botInfo(String)
    case botInfoSection(String, BotInfoSection)
    case settings
    case settingsTab(SettingsTab)
}
private struct RootCompactWorkspaceView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.hubAppActive) private var appActive
    let inspectorPresented: Binding<Bool>
    let palette: Palette
    let compact: Bool
    let windowVisible: Bool
    let desktopKeepalive: Bool
    let desktopBackgroundPaused: Bool
    let resolvedScheme: ColorScheme

    private var selectedBotId: String? {
        router.selected.flatMap { id in hub.botIndex(for: id) != nil ? id : nil }
    }

    var body: some View {
        let compactPath = Binding<[CompactNavRoute]>(
            get: {
                if let infoId = router.botInfoBotId, hub.botIndex(for: infoId) != nil {
                    var stack: [CompactNavRoute] = {
                        if case .settings = router.botInfoReturnTarget {
                            return [.settings, .botInfo(infoId)]
                        }
                        return [.bot(infoId), .botInfo(infoId)]
                    }()
                    if let sec = router.botInfoCompactSection {
                        stack.append(.botInfoSection(infoId, sec))
                    }
                    return stack
                }
                if router.inSettings {
                    if let tab = router.settingsTab {
                        if let ret = router.settingsReturnToBotInfo {
                            if case .settings = router.botInfoReturnTarget {
                                return [.settings, .botInfo(ret.botId), .botInfoSection(ret.botId, ret.section), .settingsTab(tab)]
                            }
                            return [.bot(ret.botId), .botInfo(ret.botId), .botInfoSection(ret.botId, ret.section), .settingsTab(tab)]
                        }
                        return [.settings, .settingsTab(tab)]
                    }
                    return [.settings]
                }
                if let id = selectedBotId, router.preferredColumn == .detail {
                    return [.bot(id)]
                }
                return []
            },
            set: { next in
                guard let top = next.last else {
                    if router.inSettings {
                        router.leaveSettings(ignoreReturnToBot: true)
                    } else {
                        router.botInfoBotId = nil
                        router.botInfoCompactSection = nil
                        router.detailOpen = false
                        router.preferredColumn = .sidebar
                        router.scheduleCompactPopCleanup()
                    }
                    return
                }
                switch top {
                case .settings:
                    router.botInfoBotId = nil
                    router.botInfoCompactSection = nil
                    router.settingsReturnToBotInfo = nil
                    if !router.inSettings { router.inSettings = true }
                    router.settingsTab = nil
                case .settingsTab(let tab):
                    router.botInfoBotId = nil
                    router.botInfoCompactSection = nil
                    if !router.inSettings { router.inSettings = true }
                    router.settingsTab = tab
                case .bot(let id):
                    if router.inSettings { router.leaveSettings(ignoreReturnToBot: true) }
                    router.botInfoBotId = nil
                    router.botInfoCompactSection = nil
                    if router.selected != id { router.selected = id }
                    if router.preferredColumn != .detail { router.preferredColumn = .detail }
                case .botInfo(let id):
                    router.settingsReturnToBotInfo = nil
                    router.settingsTab = nil
                    router.botInfoCompactSection = nil
                    if router.selected != id { router.selected = id }
                    router.botInfoBotId = id
                    if case .settings = router.botInfoReturnTarget {
                        router.inSettings = true
                    } else {
                        router.inSettings = false
                    }
                    if router.preferredColumn != .detail { router.preferredColumn = .detail }
                case .botInfoSection(let id, let sec):
                    if let ret = router.settingsReturnToBotInfo, ret.botId == id {
                        router.settingsReturnToBotInfo = nil
                    }
                    router.settingsTab = nil
                    if router.selected != id { router.selected = id }
                    router.botInfoBotId = id
                    router.botInfoSection = sec
                    router.botInfoCompactSection = sec
                    if case .settings = router.botInfoReturnTarget {
                        router.inSettings = true
                    } else {
                        router.inSettings = false
                    }
                    if router.preferredColumn != .detail { router.preferredColumn = .detail }
                }
            }
        )
        NavigationStack(path: compactPath) {
            BotListView(compact: true)
                .navigationDestination(for: CompactNavRoute.self) { route in
                    switch route {
                    case .bot(let id): ChatView(botId: id)
                    case .botInfo(let id): BotInfoSidebarView(botId: id, compact: true)
                    case .botInfoSection(let id, let sec): BotInfoSheet(botId: id, compactSection: sec)
                    case .settings: SettingsSidebarView(compact: true)
                    case .settingsTab(let tab): SettingsView(tab: tab)
                    }
                }
        }
        .hubSplitInspector(isPresented: inspectorPresented) {
            Group {
                if let id = selectedBotId { BotDetailView(botId: id, isPresented: inspectorPresented).id(id) } else { Color.clear }
            }
            .frame(minHeight: 0)
            .inspectorColumnWidth(min: HubSplitColumnLayout.inspectorMinWidth, ideal: HubSplitColumnLayout.inspectorIdealWidth, max: HubSplitColumnLayout.inspectorMaxWidth)
            .environment(\.palette, palette)
            .environment(\.hubCompact, compact)
            .environment(\.hubWindowVisible, windowVisible)
            .environment(\.hubAppActive, appActive)
            .environment(\.hubDesktopKeepalive, desktopKeepalive && router.desktop == nil)
            .environment(\.hubDesktopBackgroundPaused, desktopBackgroundPaused)
            .environment(router)
            .environment(hub)
            .tint(palette.accent)
            .buttonBorderShape(.capsule)
            .font(AppFont.font(.body))
            .dynamicTypeSize(...DynamicTypeSize.accessibility3)
            .environment(\.colorScheme, resolvedScheme)
        }
        .onChange(of: selectedBotId) { _, id in
            if id == nil && router.detailOpen { router.detailOpen = false }
        }
    }
}

private struct RootWideWorkspaceView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.hubAppActive) private var appActive
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let inspectorPresented: Binding<Bool>
    @Binding var columnVisibility: NavigationSplitViewVisibility
    @Binding var columnVisibilityBeforeSettings: NavigationSplitViewVisibility?
    let showDelayedConnecting: Bool
    let mainSplitMotion: HubStageSidebarMotionState
    let palette: Palette
    let compact: Bool
    let windowVisible: Bool
    let desktopKeepalive: Bool
    let desktopBackgroundPaused: Bool
    let resolvedScheme: ColorScheme

    private var selectedBotId: String? {
        router.selected.flatMap { id in hub.botIndex(for: id) != nil ? id : nil }
    }

    @State private var workspaceWidth: CGFloat = 0
    @State private var columnVisibilityBeforeInspector: NavigationSplitViewVisibility? = nil
    @State private var columnVisibilityBeforeBotInfo: NavigationSplitViewVisibility? = nil

    var body: some View {
        @Bindable var r = router
        let activeBotInfoId: String? = router.botInfoBotId.flatMap { id in
            hub.botIndex(for: id) != nil ? id : nil
        }
        let showingDetailOverlay = router.inSettings || activeBotInfoId != nil
        let workspaceVisible = windowVisible && !showingDetailOverlay && router.desktop == nil
        let sidebarMotion: Animation = reduceMotion ? .easeOut(duration: 0.12) : .easeInOut(duration: 0.16)
        let inspectorMode = AdaptiveWidthLayoutPolicy.mainInspectorPresentation(
            compact: compact,
            containerWidth: workspaceWidth,
            preferSheetBelowThreeColumn: platformIsTouch
        )
        let useSheetInspector = inspectorMode == .sheet
        let columnInspectorBinding = Binding<Bool>(
            get: { !useSheetInspector && inspectorPresented.wrappedValue },
            set: { next in
                if !useSheetInspector { inspectorPresented.wrappedValue = next }
            }
        )
        let sheetInspectorBinding = Binding<Bool>(
            get: { useSheetInspector && inspectorPresented.wrappedValue },
            set: { next in
                if useSheetInspector { inspectorPresented.wrappedValue = next }
            }
        )
        let canEscapeCloseSettings = showingDetailOverlay
            && router.sheet == nil
            && router.desktop == nil
            && router.pendingConnectConfirm == nil
            && router.pendingInterruptConfirm == nil
            && !router.requestLeaveSettings
            && router.pendingSettingsTab == nil
            && router.pendingSettingsBotId == nil
            && router.pendingBotInfoAction == nil
        ZStack {
            Color.clear
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                    guard nextWidth.isFinite, nextWidth > 0 else { return }
                    if abs(nextWidth - workspaceWidth) >= 1 {
                        workspaceWidth = nextWidth
                    }
                }
                .ignoresSafeArea(.keyboard)
                .allowsHitTesting(false)
            NavigationSplitView(columnVisibility: $columnVisibility, preferredCompactColumn: $r.preferredColumn) {
            BotListView(compact: false)
                .opacity(router.inSettings ? 0 : 1)
                .allowsHitTesting(!router.inSettings)
                .accessibilityHidden(router.inSettings)
                .environment(\.hubWindowVisible, windowVisible && !router.inSettings && router.desktop == nil)
                .environment(\.hubDesktopStageOccluded, router.desktop != nil)
                .overlay {
                    Group {
                        if router.inSettings {
                            SettingsSidebarView(compact: false)
                                .transition(.opacity)
                        }
                    }
                    .animation(sidebarMotion, value: router.inSettings)
                }
                .frame(minHeight: 0)
                .hubNativeElasticSplitColumn(HubSplitColumnLayout.mainSidebar, columnVisibility: $columnVisibility, motionState: mainSplitMotion, velocitySign: -1)
        } detail: {
            let detailBody = Group {
                if let id = selectedBotId { ChatView(botId: id) } else {
                    if hub.bots.isEmpty && !hub.isConnected && hub.connState == .connecting && !showDelayedConnecting {
                        Color.clear.frame(maxWidth: .infinity, maxHeight: .infinity).background(palette.page.ignoresSafeArea()).navigationTitle("").inlineNavTitle()
                    } else {
                        let detailHint: String = {
                            if !hub.bots.isEmpty || hub.isConnected { return hub.t("selectBotHint") }
                            if hub.connState == .connecting {
                                return hub.managedMode && !hub.managedStatusText.isEmpty
                                    ? hub.managedStatusText
                                    : hub.t("connectingHost")
                            }
                            return hub.t("connectHost")
                        }()
                        HubEmptyState(detailHint, systemImage: "bubble.left.and.bubble.right").frame(maxWidth: .infinity, maxHeight: .infinity).background(palette.page.ignoresSafeArea()).hubDismissKeyboardOnTap().navigationTitle("").inlineNavTitle()
                    }
                }
            }.frame(minWidth: 0, minHeight: 0)
            Group {
                if let infoId = activeBotInfoId {
                    NavigationStack {
                        BotInfoSheet(botId: infoId)
                            .id(infoId)
                    }
                    .id("botInfo-\(infoId)")
                } else if router.inSettings {
                    NavigationStack {
                        SettingsView(tab: router.settingsTab ?? .local)
                    }
                    .id("settings")
                } else {
                    NavigationStack {
                        detailBody
                            .environment(\.hubWindowVisible, workspaceVisible)
                            .environment(\.hubStageSidebarMotion, mainSplitMotion)
                    }
                    .id("chat")
                }
            }
            .frame(minWidth: 0, minHeight: 0)
        }
        .hubSplitInspector(isPresented: columnInspectorBinding) {
            Group {
                if let id = selectedBotId { BotDetailView(botId: id, isPresented: inspectorPresented).id(id) } else { Color.clear }
            }
            .frame(minHeight: 0)
            .inspectorColumnWidth(min: HubSplitColumnLayout.inspectorMinWidth, ideal: HubSplitColumnLayout.inspectorIdealWidth, max: HubSplitColumnLayout.inspectorMaxWidth)
            .overlay(alignment: .leading) {
                Rectangle().fill(platformSeparatorColor).frame(width: 0.5).ignoresSafeArea()
            }
            .environment(\.palette, palette)
            .environment(\.hubCompact, compact)
            .environment(\.hubWindowVisible, workspaceVisible)
            .environment(\.hubAppActive, appActive)
            .environment(\.hubDesktopKeepalive, desktopKeepalive && !router.inSettings && router.desktop == nil)
            .environment(\.hubDesktopBackgroundPaused, desktopBackgroundPaused)
            .environment(router)
            .environment(hub)
            .tint(palette.accent)
            .buttonBorderShape(.capsule)
            .font(AppFont.font(.body))
            .dynamicTypeSize(...DynamicTypeSize.accessibility3)
            .environment(\.colorScheme, resolvedScheme)
        }
        .sheet(isPresented: sheetInspectorBinding) {
            Group {
                if let id = selectedBotId { BotDetailView(botId: id, isPresented: inspectorPresented).id(id) } else { Color.clear }
            }
            .hubSheetFrame(width: 440, height: 640)
            .environment(\.palette, palette)
            .environment(\.hubCompact, compact)
            .environment(\.hubWindowVisible, workspaceVisible)
            .environment(\.hubAppActive, appActive)
            .environment(\.hubDesktopKeepalive, desktopKeepalive && !router.inSettings && router.desktop == nil)
            .environment(\.hubDesktopBackgroundPaused, desktopBackgroundPaused)
            .environment(router)
            .environment(hub)
            .tint(palette.accent)
            .buttonBorderShape(.capsule)
            .font(AppFont.font(.body))
            .dynamicTypeSize(...DynamicTypeSize.accessibility3)
            .environment(\.colorScheme, resolvedScheme)
        }
        }
        .onChange(of: selectedBotId) { _, id in
            if id == nil && router.detailOpen { router.detailOpen = false }
        }
        .onChange(of: inspectorPresented.wrappedValue) { _, open in
            handleInspectorPresentedChanged(open, inspectorMode: inspectorMode, activeBotInfoId: activeBotInfoId)
        }
        .onChange(of: inspectorMode) { _, nextMode in
            handleInspectorModeChanged(nextMode, activeBotInfoId: activeBotInfoId)
        }
        .onChange(of: columnVisibility) { _, nextVisibility in
            if nextVisibility != .detailOnly && inspectorMode == .columnAutoCollapseSidebar && inspectorPresented.wrappedValue {
                columnVisibilityBeforeInspector = nil
                router.detailOpen = false
            }
        }
        .onChange(of: activeBotInfoId != nil) { _, showingBotInfo in
            handleBotInfoVisibilityChanged(showingBotInfo)
        }
        .onChange(of: workspaceWidth) { _, nextWidth in
            handleWorkspaceWidthChanged(nextWidth, activeBotInfoId: activeBotInfoId)
        }
        .onChange(of: router.inSettings) { _, inSettings in
            handleSettingsVisibilityChanged(inSettings, activeBotInfoId: activeBotInfoId)
        }
        .onChange(of: router.settingsTab) { _, nextTab in
            handleSettingsTabChanged(nextTab, activeBotInfoId: activeBotInfoId)
        }
        .macRestoreWindowToolbar()
        .hubOnMacEscape(active: canEscapeCloseSettings) {
            if activeBotInfoId != nil {
                router.requestCloseBotInfo()
            } else {
                router.requestExitSettings()
            }
        }
    }

    private func handleInspectorPresentedChanged(_ open: Bool, inspectorMode: MainInspectorPresentation, activeBotInfoId: String?) {
        if open {
            if inspectorMode == .columnAutoCollapseSidebar && columnVisibility != .detailOnly {
                columnVisibilityBeforeInspector = columnVisibility
                columnVisibility = .detailOnly
            }
        } else if let prev = columnVisibilityBeforeInspector {
            columnVisibilityBeforeInspector = nil
            if !router.inSettings && activeBotInfoId == nil {
                columnVisibility = prev
            }
        }
    }

    private func handleInspectorModeChanged(_ nextMode: MainInspectorPresentation, activeBotInfoId: String?) {
        guard inspectorPresented.wrappedValue else { return }
        if nextMode == .columnAutoCollapseSidebar {
            if columnVisibility != .detailOnly {
                columnVisibilityBeforeInspector = columnVisibility
                columnVisibility = .detailOnly
            }
        } else if nextMode == .columnKeepSidebar || nextMode == .sheet {
            if let prev = columnVisibilityBeforeInspector {
                columnVisibilityBeforeInspector = nil
                if !router.inSettings && activeBotInfoId == nil {
                    columnVisibility = prev
                }
            }
        }
    }

    private func handleBotInfoVisibilityChanged(_ showingBotInfo: Bool) {
        if showingBotInfo {
            if AdaptiveWidthLayoutPolicy.shouldAutoCollapseMainSidebarForBotInfo(compact: compact, containerWidth: workspaceWidth),
               columnVisibility != .detailOnly {
                columnVisibilityBeforeBotInfo = columnVisibility
                columnVisibility = .detailOnly
            }
        } else if let prev = columnVisibilityBeforeBotInfo {
            columnVisibilityBeforeBotInfo = nil
            columnVisibility = prev
        }
    }

    private func handleWorkspaceWidthChanged(_ nextWidth: CGFloat, activeBotInfoId: String?) {
        if activeBotInfoId != nil {
            if AdaptiveWidthLayoutPolicy.shouldAutoCollapseMainSidebarForBotInfo(compact: compact, containerWidth: nextWidth) {
                if columnVisibility != .detailOnly {
                    if columnVisibilityBeforeBotInfo == nil {
                        columnVisibilityBeforeBotInfo = columnVisibility
                    }
                    columnVisibility = .detailOnly
                }
            } else if let prev = columnVisibilityBeforeBotInfo {
                columnVisibilityBeforeBotInfo = nil
                columnVisibility = prev
            }
        } else if router.inSettings {
            switch AdaptiveWidthLayoutPolicy.settingsSidebarTransition(
                compact: compact,
                containerWidth: nextWidth,
                hasSpecificTab: router.settingsTab != nil,
                currentIsDetailOnly: columnVisibility == .detailOnly
            ) {
            case .collapseToDetailOnly:
                if columnVisibilityBeforeSettings == nil {
                    columnVisibilityBeforeSettings = columnVisibility
                }
                columnVisibility = .detailOnly
            case .expandToAll:
                if columnVisibilityBeforeSettings != nil {
                    columnVisibilityBeforeSettings = nil
                    columnVisibility = .all
                }
            case .unchanged:
                break
            }
        }
    }

    private func handleSettingsVisibilityChanged(_ inSettings: Bool, activeBotInfoId: String?) {
        if inSettings {
            guard activeBotInfoId == nil else { return }
            switch AdaptiveWidthLayoutPolicy.settingsSidebarTransition(
                compact: compact,
                containerWidth: workspaceWidth,
                hasSpecificTab: router.settingsTab != nil,
                currentIsDetailOnly: columnVisibility == .detailOnly
            ) {
            case .expandToAll:
                columnVisibilityBeforeSettings = columnVisibility
                columnVisibility = .all
            case .collapseToDetailOnly:
                columnVisibilityBeforeSettings = columnVisibility
                columnVisibility = .detailOnly
            case .unchanged:
                columnVisibilityBeforeSettings = nil
            }
        } else if let prev = columnVisibilityBeforeSettings {
            columnVisibilityBeforeSettings = nil
            columnVisibility = prev
        }
    }

    private func handleSettingsTabChanged(_ nextTab: SettingsTab?, activeBotInfoId: String?) {
        guard router.inSettings, activeBotInfoId == nil, nextTab != nil else { return }
        if AdaptiveWidthLayoutPolicy.settingsSidebarTransition(
            compact: compact,
            containerWidth: workspaceWidth,
            hasSpecificTab: true,
            currentIsDetailOnly: columnVisibility == .detailOnly
        ) == .collapseToDetailOnly {
            if columnVisibilityBeforeSettings == nil {
                columnVisibilityBeforeSettings = columnVisibility
            }
            columnVisibility = .detailOnly
        }
    }
}
private struct HubToastOverlay: View {
    let message: String; var actionLabel: String = ""; var onAction: (() -> Void)? = nil; let palette: Palette
    var body: some View {
        let hasAction = onAction != nil && !actionLabel.isEmpty
        Group {
            if !message.isEmpty {
                HStack(spacing: 10) {
                    Text(message).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(palette.text).lineLimit(2)
                    if let onAction, !actionLabel.isEmpty {
                        Button(actionLabel, action: onAction)
                            .buttonStyle(.borderless)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(palette.accent)
                            .accessibilityLabel(actionLabel)
                    }
                }
                .padding(.horizontal, 14).padding(.vertical, 8)
                .background(palette.card, in: Capsule())
                .overlay(Capsule().stroke(palette.s2, lineWidth: 1))
                .shadow(color: Color.black.opacity(0.18), radius: 8, y: 2)
                .padding(.bottom, 20)
                .transition(.opacity)
                .allowsHitTesting(hasAction)
            }
        }.animation(.easeOut(duration: 0.16), value: message)
    }
}
private struct DeepLinkConfirmationAlertsModifier: ViewModifier {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; var active: Bool
    func body(content: Content) -> some View {
        let connectBinding = Binding<Bool>(
            get: { active && router.pendingConnectConfirm != nil },
            set: { presented in
                if !presented { router.pendingConnectConfirm = nil }
            }
        )
        let interruptBinding = Binding<Bool>(
            get: { active && router.pendingConnectConfirm == nil && router.pendingInterruptConfirm != nil },
            set: { presented in
                if !presented { router.pendingInterruptConfirm = nil }
            }
        )
        content
            .alert(hub.t("connectHost"), isPresented: connectBinding, presenting: router.pendingConnectConfirm) { pending in
                Button(hub.t("cancel"), role: .cancel) { router.pendingConnectConfirm = nil }
                Button(hub.t("connect")) {
                    router.pendingConnectConfirm = nil
                    executeConfirmedConnect(pending)
                }
            } message: { pending in Text("\(hub.t("connAddr")): \(pending.displayTarget)") }.alert(hub.t("stopOutput"), isPresented: interruptBinding, presenting: router.pendingInterruptConfirm) { pending in
                Button(hub.t("cancel"), role: .cancel) { router.pendingInterruptConfirm = nil }
                Button(hub.t("stopOutput"), role: .destructive) {
                    router.pendingInterruptConfirm = nil
                    executeConfirmedInterrupt(pending)
                }
            } message: { pending in
                let botName = hub.bot(for: pending.botId)?.displayName ?? pending.botId
                Text(botName)
            }
    }
    private func executeConfirmedConnect(_ pending: PendingDeepLinkConnect) {
        if pending.ephemeral { hub.ephemeralPrefs = true }
        if let theme = pending.theme { hub.themePref = theme }
        if let lang = pending.lang { hub.langPref = lang }
        if let botId = pending.botId, !botId.isEmpty { router.queueOpenBot(botId) }
        #if os(iOS)
        if pending.ephemeral {
            if !normalizeAddress(pending.link).cleanAddress.isEmpty { hub.connState = .connecting }
            Task { try? await hub.connectEphemeralServer(address: pending.link, token: pending.token) }
        } else {
            if !normalizeAddress(pending.link).cleanAddress.isEmpty { hub.connState = .connecting }
            Task { try? await hub.addAndConnectServer(label: "", address: pending.link, token: pending.token) }
        }
        #else
        if pending.ephemeral, let validURL = RegressionLaunchConfig.validateLoopbackURL(pending.link) {
            hub.connState = .connecting
            Task { await hub.connectManagedEndpoint(url: validURL, token: pending.token, isRemote: false) }
        } else if let handler = router.onMacConfirmedConnect { handler(pending.link, pending.token) } else {
            Task { await DesktopHostManager.shared.joinMesh(link: pending.link, token: pending.token) }
        }
        #endif
    }
    private func executeConfirmedInterrupt(_ pending: PendingDeepLinkInterrupt) {
        if let theme = pending.theme { hub.themePref = theme }
        if let lang = pending.lang { hub.langPref = lang }
        Task { _ = try? await hub.interruptBot(pending.botId) }
    }
}
private struct LANJoinApprovalSheetView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let request: LANJoinRequestView
    @State private var busy = false
    @State private var err = ""
    @State private var remainingSeconds: Int = 90
    @State private var expired = false
    @State private var actionTask: Task<Void, Never>? = nil

    private static let fallbackTTL: TimeInterval = 90

    private func resolvedDeadline(fallbackNow: Date) -> Date {
        if let exp = PebbleMeshDateParser.parse(request.expiresAt) {
            return exp
        }
        if let created = PebbleMeshDateParser.parse(request.createdAt) {
            return created.addingTimeInterval(Self.fallbackTTL)
        }
        return fallbackNow.addingTimeInterval(Self.fallbackTTL)
    }

    private func formatCountdown(_ secs: Int) -> String {
        let clamped = max(0, secs)
        if clamped >= 60 {
            return String(format: "%d:%02d", clamped / 60, clamped % 60)
        }
        return "\(clamped)s"
    }

    private func cancelInFlightAction() {
        actionTask?.cancel()
        actionTask = nil
        hub.cancelPendingOwnerPINPrompt(scope: .joinApproval)
        busy = false
    }

    private func handleClose() {
        if expired {
            cancelInFlightAction()
            hub.dismissLANJoinRequest(request)
            return
        }
        if busy {
            cancelInFlightAction()
            err = hub.t("ownerAuthCancelled")
            return
        }
        busy = true
        err = ""
        let req = request
        actionTask = Task {
            defer {
                busy = false
                actionTask = nil
            }
            await hub.rejectLANJoinRequest(req)
        }
    }

    private func handleApprove() {
        guard !busy && !expired else { return }
        if resolvedDeadline(fallbackNow: Date()).timeIntervalSinceNow <= 0 {
            expired = true
            remainingSeconds = 0
            err = hub.t("lanApproveExpired")
            return
        }
        busy = true
        err = ""
        let req = request
        actionTask = Task {
            defer {
                busy = false
                actionTask = nil
            }
            let failure = await hub.approveLANJoinRequest(req)
            guard !Task.isCancelled, req.id == request.id else { return }
            if let failure {
                err = failure
            }
        }
    }

    var body: some View {
        let isInvite = request.source == "invite"
        let isPull = request.direction == "pull"
        let targetMesh = request.targetMeshName.trimmingCharacters(in: .whitespacesAndNewlines)
        let roleLabel = hub.t(request.role == "client_only" ? "meshRoleClientOnly" : "meshRolePeer")
        let sourceLabel = hub.t(isInvite ? "lanApproveSourceInvite" : "lanApproveSourceLan")
        let platformLabel = formatJoinPlatform(os: request.os, arch: request.arch)
        let descText = isPull
            ? hub.t("lanApprovePullDesc", ["name": request.name, "mesh": targetMesh.isEmpty ? "Pebble" : targetMesh])
            : hub.t(isInvite ? "lanApproveInviteDesc" : "lanApproveDesc", ["name": request.name, "role": roleLabel])

        HubSheetScaffold(
            title: hub.t(isPull ? "lanApprovePullTitle" : "lanApproveTitle"),
            closeTitle: expired ? hub.t("close") : (busy ? hub.t("cancel") : hub.t("lanApproveReject")),
            onClose: handleClose,
            enableCancelShortcut: true,
            actionTitle: hub.t(isPull ? "lanApprovePullAllow" : "lanApproveAllow"),
            actionDisabled: expired,
            loading: busy,
            onAction: handleApprove
        ) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(descText)
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.text2)

                    HStack(spacing: 8) {
                        approvalMetaPill(sourceLabel)
                        if !platformLabel.isEmpty {
                            approvalMetaPill(platformLabel)
                        }
                        approvalMetaPill(roleLabel)
                    }

                    VStack(spacing: 6) {
                        Text(hub.t("lanJoinCodeLabel"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                        Text(formatSASCode(request.sasCode))
                            .font(AppFont.font(.hero, weight: .bold, design: .monospaced))
                            .foregroundStyle(p.text)
                            .tracking(4)
                        if remainingSeconds > 0 && !expired {
                            Text(hub.t("lanApproveExpiresIn", ["time": formatCountdown(remainingSeconds)]))
                                .font(AppFont.font(.caption, weight: remainingSeconds <= 15 ? .semibold : .regular))
                                .monospacedDigit()
                                .foregroundStyle(remainingSeconds <= 15 ? p.danger : p.text2)
                        }
                    }
                    .padding(.vertical, 16)
                    .padding(.horizontal, 20)
                    .frame(maxWidth: .infinity)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 14, style: .continuous))

                    Text(hub.t("lanApproveOwnerAuthHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)

                    if !err.isEmpty {
                        StatusText(text: err)
                    }
                }
                .padding(18)
            }
            .background(p.page)
        }
        .interactiveDismissDisabled(busy && !expired)
        .ownerPINPromptAlert(scope: .joinApproval)
        .onChange(of: request.id) { _, _ in
            cancelInFlightAction()
            err = ""
            expired = false
        }
        .onDisappear {
            cancelInFlightAction()
        }
        .task(id: "\(request.id)|\(request.expiresAt)") {
            let deadline = resolvedDeadline(fallbackNow: Date())
            while !Task.isCancelled {
                let rem = Int(ceil(deadline.timeIntervalSinceNow))
                remainingSeconds = max(0, rem)
                if rem <= 0 {
                    expired = true
                    if busy {
                        cancelInFlightAction()
                    }
                    if err.isEmpty {
                        err = hub.t("lanApproveExpired")
                    }
                    break
                }
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        }
    }

    private func approvalMetaPill(_ text: String) -> some View {
        Text(text)
            .font(AppFont.font(.caption, weight: .medium))
            .foregroundStyle(p.text2)
            .padding(.horizontal, 9)
            .padding(.vertical, 4)
            .background(p.s1, in: Capsule())
    }
}
private struct LANJoinApprovalAlertModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(\.hubCompact) private var compact
    private var activeRequest: LANJoinRequestView? { hub.lanJoinRequests.first }
    private var sheetBinding: Binding<LANJoinRequestView?> {
        Binding(
            get: { activeRequest },
            set: { next in
                if next == nil, let req = activeRequest {
                    if let exp = PebbleMeshDateParser.parse(req.expiresAt), exp.timeIntervalSinceNow <= 0 {
                        hub.dismissLANJoinRequest(req)
                    } else {
                        Task { await hub.rejectLANJoinRequest(req) }
                    }
                }
            }
        )
    }
    func body(content: Content) -> some View {
        content.sheet(item: sheetBinding) { req in
            LANJoinApprovalSheetView(request: req)
                .hubSheetFrame(width: 440, height: 380)
                .hubCompactMediumDetents(compact)
        }
    }
}
private extension View {
    func deepLinkConfirmationAlerts(active: Bool) -> some View { modifier(DeepLinkConfirmationAlertsModifier(active: active)) }; func lanJoinApprovalAlert() -> some View { modifier(LANJoinApprovalAlertModifier()) }
}
@MainActor @discardableResult
private func handleAppDeepLink(_ url: URL, hub: HubStore, router: Router, compact: Bool, canNavigate: Bool = true, regressionConfig: RegressionLaunchConfig? = nil) -> Bool {
    guard let route = DeepLinkRoute.parse(url) else { return false }; return handleAppDeepLink(route, hub: hub, router: router, compact: compact, canNavigate: canNavigate, regressionConfig: regressionConfig)
}
@MainActor @discardableResult
private func handleAppDeepLink(_ route: DeepLinkRoute, hub: HubStore, router: Router, compact: Bool, canNavigate: Bool = true, regressionConfig: RegressionLaunchConfig? = nil) -> Bool {
    switch DeepLinkRoute.decide(route, regressionConfig: regressionConfig) {
    case .reject: return false
    case let .confirmConnect(pending):
        router.pendingDeepLink = nil; router.pendingConnectConfirm = pending
        return true
    case let .confirmInterrupt(pending):
        if hub.isConnected && canNavigate {
            router.pendingDeepLink = nil
            router.pendingInterruptConfirm = pending
        } else { router.pendingDeepLink = route }
        return true
    case let .apply(approvedRoute):
        if case .connect(_, _, _, true) = approvedRoute.action { hub.ephemeralPrefs = true }
        if let theme = approvedRoute.theme { hub.themePref = theme }
        if let lang = approvedRoute.lang { hub.langPref = lang }
        switch approvedRoute.action {
        case .appearance, .interrupt: return true
        case let .connect(link, token, botId, ephemeral):
            router.pendingDeepLink = nil
            if let botId, !botId.isEmpty { router.queueOpenBot(botId) }
            #if os(macOS)
            if regressionConfig != nil || ephemeral { hub.ephemeralPrefs = true }
            hub.connState = .connecting
            Task { await hub.connectManagedEndpoint(url: link, token: token ?? "", isRemote: false) }
            #else
            if !normalizeAddress(link).cleanAddress.isEmpty { hub.connState = .connecting }
            if ephemeral || regressionConfig != nil {
                hub.ephemeralPrefs = true
                Task { try? await hub.connectEphemeralServer(address: link, token: token ?? "") }
            } else {
                Task { try? await hub.addAndConnectServer(label: "", address: link, token: token ?? "") }
            }
            #endif
            return true
        default: break
        }
        if hub.isConnected && canNavigate {
            router.pendingDeepLink = nil
            applyDeepLinkAction(approvedRoute.action, hub: hub, router: router, compact: compact)
        } else { router.pendingDeepLink = approvedRoute }
        return true
    }
}
@MainActor private func openStageDeepLink(botId: String, stageKind: String?, taskId: String?, rippleId: String?, path: String?, hub: HubStore, router: Router) {
    let latest = hub.bot(for: botId)?.latestStage
    switch stageKind {
    case "task":
        let cleanTaskId = (taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTaskId.isEmpty {
            if let existing = hub.tasks[botId]?.first(where: { $0.id == cleanTaskId }) { router.openTask(botId: botId, task: existing) } else { router.openTask(botId: botId, taskId: cleanTaskId) }
        } else if let firstTask = hub.tasks[botId]?.first { router.openTask(botId: botId, task: firstTask) } else { router.openLatestStage(botId: botId, latestStage: latest) }
    case "ripple":
        let cleanRippleId = (rippleId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanRippleId.isEmpty {
            if let existing = hub.ripples[botId]?.first(where: { $0.id == cleanRippleId }) { router.openRipple(botId: botId, ripple: existing) } else { router.openRipple(botId: botId, rippleId: cleanRippleId) }
        } else if let firstRipple = hub.ripples[botId]?.first { router.openRipple(botId: botId, ripple: firstRipple) } else { router.openLatestStage(botId: botId, latestStage: latest) }
    case "file":
        let cleanPath = (path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        router.openFiles(botId: botId, path: cleanPath.isEmpty ? nil : cleanPath)
    case "files":
        let cleanPath = (path ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let tab = StageStateOps.filesTab(title: L.t("stageFilesTab"), path: cleanPath.isEmpty ? nil : cleanPath)
        router.openStage(botId: botId, tab: tab, replaceNew: false)
    case "desktop":
        let toTarget = hub.takeovers.first(where: { $0.botId == botId })?.target ?? hub.bot(for: botId)?.desktopTarget.flatMap { $0.isEmpty ? nil : $0 } ?? (hub.activeDesktopTarget.target.isEmpty ? "local" : hub.activeDesktopTarget.target)
        router.openDesktop(toTarget, botId: botId)
    case "terminal":
        Task {
            do {
                let list = try await hub.listBotTerminals(botId: botId); let term: TerminalSession
                if let running = list.first(where: { $0.status == "running" }) ?? list.first { term = running } else { term = try await hub.createTerminalSession(botId: botId) }
                let tab = StageStateOps.terminalTab(session: term, defaultTitle: L.t("stageTerminalTab"))
                router.openStage(botId: botId, tab: tab, replaceNew: false)
            } catch {}
        }
    case "new": if let existingNew = router.botStages[botId]?.tabs.first(where: { $0.kind == .new }) { router.openStage(botId: botId, tab: existingNew, replaceNew: false) } else { router.openStage(botId: botId, tab: StageStateOps.newTab(title: L.t("stageNewTab")), replaceNew: false) }
    default: router.openLatestStage(botId: botId, latestStage: latest)
    }
}
@MainActor private func applyDeepLinkAction(_ action: DeepLinkAction, hub: HubStore, router: Router, compact: Bool) {
    router.deepLinkRouteSeq += 1
    switch action {
    case .connect, .interrupt, .appearance: break
    case let .bot(botId, panel, stageKind, taskId, rippleId, path, scroll):
        if let scroll { router.requestChatScroll(botId: botId, position: scroll) }
        switch panel {
        case .chat:
            if hub.botIndex(for: botId) != nil {
                router.sheet = nil
                router.desktop = nil; router.detailOpen = false
                router.openBot(botId)
            } else { router.queueOpenBot(botId) }
        case .detail:
            router.sheet = nil
            router.desktop = nil
            router.openBot(botId)
            router.detailOpen = true
        case .info:
            router.desktop = nil; router.detailOpen = false
            router.openBotInfo(botId)
        case .files: router.openFiles(botId: botId, path: path)
        case .stage:
            if router.selected != botId { router.openBot(botId) }
            openStageDeepLink(botId: botId, stageKind: stageKind, taskId: taskId, rippleId: rippleId, path: path, hub: hub, router: router)
        }
    case let .settings(tab, sub, _, _, _):
        router.sheet = nil
        router.desktop = nil; router.detailOpen = false
        router.clearSettingsDirty()
        var mappedTab = tab.flatMap { SettingsTab(rawValue: $0.rawValue) }
        if let sub {
            switch mappedTab {
            case .models:
                if sub == "engines" {
                    mappedTab = .devices
                    router.devicesSelectedHostId = hub.serverInfo?.hostId ?? "self"
                    router.devicesHostSubTab = .node
                } else if sub == "buckets" || sub == "stats" || sub == "usage" {
                    router.modelsSubTab = .usage
                } else if let parsed = ModelsSubTab(rawValue: sub) {
                    router.modelsSubTab = parsed
                }
            case .memory:
                if sub == "content" || sub == "profile" {
                    router.memorySubTab = .profile
                } else if sub == "engine" || sub == "policy" {
                    router.memorySubTab = .policy
                } else if sub == "probe" || sub == "diagnostics" {
                    mappedTab = .diagnostics
                    router.diagnosticsSubTab = .cache
                } else if let parsed = MemorySubTab(rawValue: sub) {
                    router.memorySubTab = parsed
                }
            case .diagnostics:
                if sub == "probe" || sub == "cache" {
                    router.diagnosticsSubTab = .cache
                } else if sub == "snapshots" || sub == "logs" {
                    router.diagnosticsSubTab = .logs
                } else if sub == "eval" {
                    router.diagnosticsSubTab = .eval
                } else if let parsed = DiagnosticsSubTab(rawValue: sub) {
                    router.diagnosticsSubTab = parsed
                }
            case .bots:
                if let parsed = BotsSubTab(rawValue: sub) { router.botsSubTab = parsed }
            case .devices:
                if sub == "overview" || sub == "mesh" {
                    router.devicesSelectedHostId = "overview"
                } else {
                    if router.devicesSelectedHostId == "overview" {
                        let selfId = (hub.serverInfo?.hostId ?? hub.clusterStatus?.selfHostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        router.devicesSelectedHostId = selfId.isEmpty ? "self" : selfId
                    }
                    if sub == "tunnels" || sub == "network" {
                        router.devicesHostSubTab = .network
                    } else if sub == "desktop" {
                        router.devicesHostSubTab = .desktop
                    } else if sub == "maintenance" || sub == "bridge" || sub == "system" {
                        router.devicesHostSubTab = .maintenance
                    } else if let parsed = DevicesHostSubTab(rawValue: sub) {
                        router.devicesHostSubTab = parsed
                    }
                }
            default:
                break
            }
        }
        router.openSettings(compact: compact)
        if let mappedTab { router.settingsTab = mappedTab }
    case .closeSettings: router.leaveSettings(ignoreReturnToBot: true)
    case .createBot:
        router.desktop = nil; router.detailOpen = false
        router.leaveSettings(ignoreReturnToBot: true)
        router.sheet = .createBot
    case let .desktop(target, botId):
        let resolvedBot = botId ?? router.selected ?? hub.bots.first?.id
        router.openDesktop(target, botId: resolvedBot)
    }
}
struct SheetHost: View {
    @Environment(\.palette) private var p; var route: SheetRoute
    private var frameSize: (CGFloat, CGFloat) {
        switch route {
        case .createBot: return (520, 620)
        case .connect: return (480, 540)
        }
    }
    var body: some View {
        Group {
            switch route {
            case let .connect(scan): ConnectView(startScan: scan)
            case .createBot: CreateBotView()
            }
        }
        .hubSheetFrame(width: frameSize.0, height: frameSize.1)
        .background(p.page.ignoresSafeArea())
    }
}
