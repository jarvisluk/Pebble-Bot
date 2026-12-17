#if os(macOS)
import AppKit; import Observation; import ServiceManagement; import SwiftUI

@MainActor @Observable
final class MacLaunchAtLoginManager {
    static let shared = MacLaunchAtLoginManager()
    private static let startWithoutWindowKey = "pebble.mac.startWithoutWindow"

    var isEnabled: Bool = false
    var requiresApproval: Bool = false
    var startWithoutWindow: Bool
    var lastError: String = ""
    private(set) var isWindowlessSession: Bool = false

    @ObservationIgnored private var pendingWindowSuppression: Bool = false
    @ObservationIgnored private weak var attachedMainWindow: NSWindow?
    @ObservationIgnored private var windowlessObservers: [NSObjectProtocol] = []

    private init() {
        if UserDefaults.standard.object(forKey: Self.startWithoutWindowKey) == nil {
            startWithoutWindow = true
        } else {
            startWithoutWindow = UserDefaults.standard.bool(forKey: Self.startWithoutWindowKey)
        }
        refreshStatus()
    }

    static func detectLaunchedAsLoginItem() -> Bool {
        guard let event = NSAppleEventManager.shared().currentAppleEvent,
              event.eventID == AEEventID(kAEOpenApplication),
              let prop = event.paramDescriptor(forKeyword: AEKeyword(keyAEPropData)) else {
            return false
        }
        return prop.enumCodeValue == DescType(keyAELaunchedAsLogInItem)
    }

    static func resolveShouldStartWithoutWindow(
        arguments: [String],
        environment: [String: String],
        launchedAsLoginItem: Bool,
        startWithoutWindowPref: Bool,
        isRegressionMode: Bool
    ) -> Bool {
        if isRegressionMode { return false }
        if arguments.contains("--background") || arguments.contains("--hidden") || environment["PEBBLE_START_HIDDEN"] == "1" {
            return true
        }
        return launchedAsLoginItem && startWithoutWindowPref
    }

    private func installWindowlessObservers() {
        guard windowlessObservers.isEmpty else { return }
        let names: [Notification.Name] = [
            NSWindow.didBecomeKeyNotification,
            NSWindow.didBecomeMainNotification,
            NSApplication.didBecomeActiveNotification
        ]
        for name in names {
            let token = NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    self?.enforceWindowlessState()
                }
            }
            windowlessObservers.append(token)
        }
    }

    private func removeWindowlessObservers() {
        for token in windowlessObservers {
            NotificationCenter.default.removeObserver(token)
        }
        windowlessObservers.removeAll()
    }

    private func enforceWindowlessState() {
        guard isWindowlessSession else { return }
        for w in NSApp.windows where w.level == .normal {
            w.alphaValue = 0
            w.orderOut(nil)
            w.close()
        }
        if NSApp.activationPolicy() != .accessory {
            NSApp.setActivationPolicy(.accessory)
        }
    }

    @discardableResult
    func evaluateInitialLaunch(isRegressionMode: Bool) -> Bool {
        guard !isWindowlessSession else { return true }
        let shouldHide = Self.resolveShouldStartWithoutWindow(
            arguments: ProcessInfo.processInfo.arguments,
            environment: ProcessInfo.processInfo.environment,
            launchedAsLoginItem: Self.detectLaunchedAsLoginItem(),
            startWithoutWindowPref: startWithoutWindow,
            isRegressionMode: isRegressionMode
        )
        guard shouldHide else { return false }
        isWindowlessSession = true
        pendingWindowSuppression = true
        installWindowlessObservers()
        if NSApp.activationPolicy() != .accessory {
            NSApp.setActivationPolicy(.accessory)
        }
        for delay in [0.05, 0.25, 0.6, 1.2] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                self?.enforceWindowlessState()
            }
        }
        return true
    }

    func attachMainWindow(_ window: NSWindow) {
        attachedMainWindow = window
        guard isWindowlessSession else {
            if window.alphaValue < 1 { window.alphaValue = 1 }
            return
        }
        pendingWindowSuppression = false
        window.alphaValue = 0
        window.orderOut(nil)
        DispatchQueue.main.async { [weak self] in
            self?.enforceWindowlessState()
        }
    }

    func revealMainWindow(openWindow: (() -> Void)? = nil) {
        NotificationCenter.default.post(name: .hubMacWindowRevealing, object: nil)
        isWindowlessSession = false
        pendingWindowSuppression = false
        removeWindowlessObservers()
        if NSApp.activationPolicy() != .regular {
            NSApp.setActivationPolicy(.regular)
        }
        NSApp.activate(ignoringOtherApps: true)
        if let win = attachedMainWindow, win.isVisible || win.isMiniaturized {
            win.alphaValue = 1
            if win.isMiniaturized { win.deminiaturize(nil) }
            win.makeKeyAndOrderFront(nil)
        } else {
            openWindow?()
            DispatchQueue.main.async { [weak self] in
                if let win = self?.attachedMainWindow ?? NSApp.windows.first(where: { $0.level == .normal }) {
                    win.alphaValue = 1
                    win.makeKeyAndOrderFront(nil)
                }
            }
        }
    }

    func refreshStatus() {
        let status = SMAppService.mainApp.status
        isEnabled = (status == .enabled)
        requiresApproval = (status == .requiresApproval)
    }

    func setEnabled(_ enabled: Bool, ensureMenuBar: (() -> Void)? = nil) {
        lastError = ""
        do {
            if enabled {
                try SMAppService.mainApp.register()
            } else {
                try SMAppService.mainApp.unregister()
            }
        } catch {
            lastError = error.localizedDescription
        }
        refreshStatus()
        if (isEnabled || requiresApproval) && startWithoutWindow {
            ensureMenuBar?()
        }
    }

    func setStartWithoutWindow(_ hidden: Bool, ensureMenuBar: (() -> Void)? = nil) {
        startWithoutWindow = hidden
        UserDefaults.standard.set(hidden, forKey: Self.startWithoutWindowKey)
        if hidden {
            ensureMenuBar?()
        }
    }

    func openSystemSettingsLoginItems() {
        SMAppService.openSystemSettingsLoginItems()
    }
}

private final class MacBackgroundLaunchObserverNSView: NSView {
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard let window else { return }
        MainActor.assumeIsolated {
            MacLaunchAtLoginManager.shared.attachMainWindow(window)
        }
    }
}

struct MacBackgroundLaunchWindowSuppressor: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { MacBackgroundLaunchObserverNSView() }
    func updateNSView(_ nsView: NSView, context: Context) {
        if let window = nsView.window {
            MacLaunchAtLoginManager.shared.attachMainWindow(window)
        }
    }
}
private enum MacMenuBarAvatarCache {
    private static let cache: NSCache<NSString, NSImage> = { let c = NSCache<NSString, NSImage>(); c.countLimit = 64; return c }()
    static func image(botId: String, avatar: String?, color: String?, index: Int) -> NSImage? {
        guard !botId.isEmpty else { return nil }; let key = "\(botId)|\(avatar ?? "")|\(color ?? "")|\(index)" as NSString; if let cached = cache.object(forKey: key) { return cached }; guard let cg = PebbleBotAvatarRenderer.renderTransparentCGImage(botId: botId, avatar: avatar, color: color, index: index, pixelSize: 48) else { return nil }; let rep = NSBitmapImageRep(cgImage: cg); rep.size = NSSize(width: 16, height: 16); let img = NSImage(size: NSSize(width: 16, height: 16)); img.addRepresentation(rep); img.isTemplate = false; cache.setObject(img, forKey: key); return img
    }
}
@MainActor final class MacStatusBarController: NSObject, NSMenuDelegate {
    static let shared = MacStatusBarController()
    private weak var hub: HubStore?
    private weak var host: DesktopHostManager?
    private weak var router: Router?
    private var openMainWindow: (() -> Void)?; private var statusItem: NSStatusItem?
    private let menu = NSMenu(); private var actions: [Int: () -> Void] = [:]; private var nextTag = 1; private var observing = false
    private var lastShownStatus: Bool?
    private var lastAttentionCount: Int?
    private lazy var cachedMenuBarIcon: NSImage? = {
        guard let icon = NSImage(named: "MenuBarIcon") else { return nil }
        icon.isTemplate = true
        return icon
    }()
    private let menuSymbolConfig = NSImage.SymbolConfiguration(pointSize: 13, weight: .regular)
    private var symbolImageCache: [String: NSImage] = [:]
    private override init() { super.init(); menu.delegate = self; menu.autoenablesItems = false }
    func configure(hub: HubStore, host: DesktopHostManager, router: Router, openMainWindow: @escaping () -> Void) {
        self.hub = hub; self.host = host; self.router = router; self.openMainWindow = openMainWindow; updateStatusItem(); if !observing { observing = true; startObserving() }
    }
    func teardown() {
        observing = false; if let item = statusItem { NSStatusBar.system.removeStatusItem(item); statusItem = nil }; lastShownStatus = nil; lastAttentionCount = nil; actions.removeAll()
    }
    func ensureStatusItemForBackgroundLaunch() {
        if statusItem == nil {
            let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
            item.menu = menu
            statusItem = item
        }
        guard let button = statusItem?.button else { return }
        if let icon = NSImage(named: "MenuBarIcon") {
            icon.isTemplate = true
            button.image = icon
        }
        button.imagePosition = .imageOnly
        button.title = ""
        button.setAccessibilityLabel("Pebble")
    }
    private func startObserving() {
        guard observing, let hub else { return }
        withObservationTracking { _ = hub.showMenuBarIcon; _ = MacLaunchAtLoginManager.shared.isWindowlessSession; _ = hub.takeovers.count; _ = hub.approvals.count; _ = hub.questions.count; _ = hub.secrets.count; _ = hub.activeIntranetForwards.count } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self, self.observing else { return }; self.updateStatusItem(); self.startObserving()
            }
        }
    }
    private func updateStatusItem() {
        guard let hub else { return }
        let shouldShow = hub.showMenuBarIcon || MacLaunchAtLoginManager.shared.isWindowlessSession
        let attentionCount = shouldShow ? (hub.takeovers.count + hub.approvals.count + hub.questions.count + hub.secrets.count) : 0
        if lastShownStatus == shouldShow && (!shouldShow || (statusItem != nil && lastAttentionCount == attentionCount)) {
            return
        }
        lastShownStatus = shouldShow
        if !shouldShow {
            lastAttentionCount = nil
            if let item = statusItem { NSStatusBar.system.removeStatusItem(item); statusItem = nil }; return
        }
        lastAttentionCount = attentionCount
        if statusItem == nil { let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength); item.menu = menu; statusItem = item }; guard let button = statusItem?.button else { return }; if let icon = cachedMenuBarIcon, button.image !== icon { button.image = icon }; button.imagePosition = attentionCount > 0 ? .imageLeading : .imageOnly; button.title = attentionCount > 0 ? " \(attentionCount)" : ""; button.setAccessibilityLabel(attentionCount > 0 ? "Pebble (\(attentionCount))" : "Pebble")
    }
    private func symbolImage(_ name: String) -> NSImage? {
        if let cached = symbolImageCache[name] { return cached }
        guard let img = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
            .withSymbolConfiguration(menuSymbolConfig) else { return nil }
        img.isTemplate = true
        symbolImageCache[name] = img
        return img
    }
    private func applyAlwaysVisibleImage(_ image: NSImage?, to item: NSMenuItem) {
        item.image = image; guard image != nil else { return }; let sel = NSSelectorFromString("setPreferredImageVisibility:"); if item.responds(to: sel) { item.setValue(NSNumber(value: 1), forKey: "preferredImageVisibility") }
    }
    private func makeActionItem(title: String, image: NSImage? = nil, keyEquivalent: String = "", enabled: Bool = true, badge: NSMenuItemBadge? = nil, action: @escaping () -> Void) -> NSMenuItem {
        let item = NSMenuItem(title: title, action: #selector(handleMenuItem(_:)), keyEquivalent: keyEquivalent); item.target = self; applyAlwaysVisibleImage(image, to: item); item.isEnabled = enabled; item.badge = badge; let tag = nextTag; nextTag += 1; item.tag = tag; actions[tag] = action; return item
    }
    @objc private func handleMenuItem(_ sender: NSMenuItem) { actions[sender.tag]?() }; private func bringMainWindowFront() { MacLaunchAtLoginManager.shared.revealMainWindow(openWindow: openMainWindow) }
    private func attentionKindTitle(_ kind: MacMenuBarAttentionKind, hub: HubStore) -> String {
        switch kind { case .approval: return hub.t("macMenuAttnApproval"); case .question: return hub.t("macMenuAttnQuestion"); case .secret: return hub.t("macMenuAttnSecret"); case .takeover: return hub.t("macMenuAttnTakeover") }
    }
    private func attentionKindIcon(_ kind: MacMenuBarAttentionKind) -> String {
        switch kind { case .approval: return "exclamationmark.circle"; case .question: return "questionmark.circle"; case .secret: return "key"; case .takeover: return "display" }
    }
    private func openAttention(_ item: MacMenuBarAttentionItem) {
        guard let hub, let router else { return }
        if item.kind == .takeover {
            let target = item.desktopTarget ?? "local"
            hub.prewarmDesktopSession(target: target)
            bringMainWindowFront()
            if item.botId.isEmpty { router.openStandaloneDesktop(target: target) } else { router.openDesktop(target, botId: item.botId) }
            return
        }
        bringMainWindowFront()
        DispatchQueue.main.async {
            router.sheet = nil
            router.desktop = nil; router.detailOpen = false; router.leaveSettings()
            if !item.botId.isEmpty {
                router.openBot(item.botId)
                if let rid = item.rippleId, !rid.isEmpty {
                    if let existing = hub.ripples[item.botId]?.first(where: { $0.id == rid }) { router.openRipple(botId: item.botId, ripple: existing) } else { router.openRipple(botId: item.botId, rippleId: rid) }
                } else if let tid = item.taskId, !tid.isEmpty {
                    if let existing = hub.tasks[item.botId]?.first(where: { $0.id == tid }) { router.openTask(botId: item.botId, task: existing) } else { router.openTask(botId: item.botId, taskId: tid) }
                }
            }
        }
    }
    private func openBot(_ botId: String) {
        guard let router else { return }; bringMainWindowFront()
        DispatchQueue.main.async {
            router.sheet = nil
            router.desktop = nil; router.detailOpen = false; router.leaveSettings(); router.openBot(botId)
        }
    }
    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems(); actions.removeAll(); nextTag = 1; guard let hub, let host, let router else { return }; H264StreamController.prewarmMediaPipeline(); let pinnedIds = hub.pinnedBotIds; let snap = MacMenuBarPlanner.build(bots: hub.bots, unread: hub.unread, tools: hub.tools, lastMessages: hub.last, tasks: hub.tasks, pinnedIds: pinnedIds, approvals: hub.approvals, questions: hub.questions, secrets: hub.secrets, takeovers: hub.takeovers, desktopTargets: hub.desktopTargets, resolveDesktopName: { hub.desktopTargetDisplayName($0) }, isSelfControlDesktop: { hub.isSelfControlDesktopTarget($0) }, isConnected: hub.isConnected, connIsError: hub.connState == .error || hub.connState == .unauthorized, hostMode: host.snapshot.mode, hostLink: "", hostStatusState: host.snapshot.statusState, hostDaemonError: host.daemonError, failoverActive: false, canFailback: false, remoteFallbackName: hub.t("macRemoteDeviceFallback"))
        if hub.isConnected {
            for target in snap.desktopTargets {
                hub.desktopStream.loadDiskPreviewIfNeeded(for: target.id)
            }
        }
        switch snap.hostBanner {
        case .none: break
        case let .remoteOffline(hostLabel):
            let header = NSMenuItem(title: hub.t("macMenuHostOffline", ["host": hostLabel]), action: nil, keyEquivalent: ""); header.isEnabled = false; menu.addItem(header)
            menu.addItem(makeActionItem(title: hub.t("retry"), image: symbolImage("arrow.clockwise")) {
                Task { await host.retryCurrentMode() }
            })
            menu.addItem(.separator())
        case .localFailover: break
        }
        if !snap.attentions.isEmpty {
            menu.addItem(NSMenuItem.sectionHeader(title: hub.t("macMenuAttentionSection")))
            for item in snap.attentions {
                let icon = MacMenuBarAvatarCache.image(botId: item.botId, avatar: item.botAvatar, color: item.botColor, index: item.botIndex) ?? symbolImage(attentionKindIcon(item.kind)); menu.addItem(makeActionItem(title: item.botName, image: icon, badge: NSMenuItemBadge(string: attentionKindTitle(item.kind, hub: hub))) { [weak self] in self?.openAttention(item) })
            }
            menu.addItem(.separator())
        }
        if hub.isConnected && !snap.bots.isEmpty {
            let titleKey = snap.hasBusyBots ? "macMenuActiveBotsSection" : "macMenuRecentBotsSection"; menu.addItem(NSMenuItem.sectionHeader(title: hub.t(titleKey)))
            for bot in snap.bots {
                let icon = MacMenuBarAvatarCache.image(botId: bot.id, avatar: bot.avatar, color: bot.color, index: bot.botIndex) ?? symbolImage(bot.isBusy ? "ellipsis.circle" : "bubble.left")
                let badge: NSMenuItemBadge? = {
                    if bot.isBusy { return NSMenuItemBadge(string: hub.t("macMenuBotWorking")) }; if bot.unreadCount > 0 { return NSMenuItemBadge(count: bot.unreadCount) }; return nil
                }()
                menu.addItem(makeActionItem(title: bot.name, image: icon, badge: badge) { [weak self] in self?.openBot(bot.id) })
            }
            menu.addItem(.separator())
        }
        menu.addItem(makeActionItem(title: hub.t("macOpenApp"), image: symbolImage("macwindow")) { [weak self] in self?.bringMainWindowFront() })
        menu.addItem(makeActionItem(title: hub.t("macMenuNewBot"), image: symbolImage("plus"), keyEquivalent: "n", enabled: hub.isConnected) { [weak self] in
            self?.bringMainWindowFront()
            DispatchQueue.main.async { NotificationCenter.default.post(name: .hubNewBot, object: nil) }
        })
        if hub.isConnected && snap.desktopTargets.count > 1 {
            let parent = NSMenuItem(title: hub.t("remoteDesktop"), action: nil, keyEquivalent: ""); applyAlwaysVisibleImage(symbolImage("display"), to: parent); let sub = NSMenu(); sub.autoenablesItems = false
            for target in snap.desktopTargets {
                let label = target.isSelfControl
                    ? "\(target.name) (\(hub.t("deskSelfControlTag")))"
                    : target.name
                sub.addItem(makeActionItem(title: label, image: symbolImage(target.hasTakeover ? "exclamationmark.circle.fill" : "display")) { [weak self] in
                    hub.prewarmDesktopSession(target: target.id)
                    self?.bringMainWindowFront()
                    router.openStandaloneDesktop(target: target.id)
                })
            }
            sub.addItem(.separator())
            sub.addItem(makeActionItem(title: hub.t("stageAllScreens"), image: symbolImage("square.grid.2x2")) { [weak self] in
                self?.bringMainWindowFront()
                router.openStandaloneDesktopGrid()
            })
            parent.submenu = sub; menu.addItem(parent)
        } else {
            let singleTarget = snap.desktopTargets.first?.id
            menu.addItem(makeActionItem(title: hub.t("remoteDesktop"), image: symbolImage("display"), enabled: hub.isConnected) { [weak self] in
                if let firstTakeover = hub.takeovers.first {
                    hub.prewarmDesktopSession(target: StageStateOps.resolveTakeoverTarget(takeover: firstTakeover))
                } else if let t = singleTarget {
                    hub.prewarmDesktopSession(target: t)
                }
                self?.bringMainWindowFront()
                router.openQuickDesktop(hub: hub)
            })
        }
        let listeningForwards = hub.activeIntranetForwards.filter { $0.enabled && $0.status == "listening" }
        if hub.isConnected && !listeningForwards.isEmpty {
            menu.addItem(.separator()); menu.addItem(NSMenuItem.sectionHeader(title: hub.t("intranetForwardsTitle"))); let httpPrefix = "http" + "://"
            for fwd in listeningForwards {
                let dev = (fwd.deviceName?.isEmpty == false) ? fwd.deviceName! : fwd.target; let label = (fwd.name?.isEmpty == false)
                    ? "\(fwd.name!) (127.0.0.1:\(fwd.localPort))"
                    : "127.0.0.1:\(fwd.localPort) → \(dev):\(fwd.remotePort)"
                let urlStr = fwd.localUrl ?? "\(httpPrefix)127.0.0.1:\(fwd.localPort)/"
                menu.addItem(makeActionItem(title: label, image: symbolImage("globe")) {
                    if let url = URL(string: urlStr) { NSWorkspace.shared.open(url) }
                })
            }
        } else if hub.isConnected {
            Task { _ = try? await hub.fetchIntranetServices(force: false) }
        }
        menu.addItem(.separator())
        menu.addItem(makeActionItem(title: hub.t("macMenuSettings"), image: symbolImage("gearshape"), keyEquivalent: ",") { [weak self] in
            self?.bringMainWindowFront()
            DispatchQueue.main.async { NotificationCenter.default.post(name: .hubOpenSettings, object: nil) }
        })
        menu.addItem(makeActionItem(title: hub.t("macQuit"), keyEquivalent: "q") { host.shutdown(); NSApp.terminate(nil) })
    }
}
#endif
