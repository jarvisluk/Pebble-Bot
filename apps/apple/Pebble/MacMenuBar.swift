#if os(macOS)
import AppKit
import Observation
import SwiftUI

private enum MacMenuBarAvatarCache {
    private static let cache: NSCache<NSString, NSImage> = {
        let c = NSCache<NSString, NSImage>()
        c.countLimit = 64
        return c
    }()

    static func image(botId: String, avatar: String?, color: String?, index: Int) -> NSImage? {
        guard !botId.isEmpty else { return nil }
        let key = "\(botId)|\(avatar ?? "")|\(color ?? "")|\(index)" as NSString
        if let cached = cache.object(forKey: key) {
            return cached
        }
        guard let cg = PebbleBotAvatarRenderer.renderTransparentCGImage(
            botId: botId,
            avatar: avatar,
            color: color,
            index: index,
            pixelSize: 48
        ) else {
            return nil
        }
        let rep = NSBitmapImageRep(cgImage: cg)
        rep.size = NSSize(width: 16, height: 16)
        let img = NSImage(size: NSSize(width: 16, height: 16))
        img.addRepresentation(rep)
        img.isTemplate = false
        cache.setObject(img, forKey: key)
        return img
    }
}

@MainActor
final class MacStatusBarController: NSObject, NSMenuDelegate {
    static let shared = MacStatusBarController()

    private weak var hub: HubStore?
    private weak var host: DesktopHostManager?
    private weak var router: Router?
    private var openMainWindow: (() -> Void)?

    private var statusItem: NSStatusItem?
    private let menu = NSMenu()
    private var actions: [Int: () -> Void] = [:]
    private var nextTag = 1
    private var observing = false

    private override init() {
        super.init()
        menu.delegate = self
        menu.autoenablesItems = false
    }

    func configure(
        hub: HubStore,
        host: DesktopHostManager,
        router: Router,
        openMainWindow: @escaping () -> Void
    ) {
        self.hub = hub
        self.host = host
        self.router = router
        self.openMainWindow = openMainWindow
        updateStatusItem()
        if !observing {
            observing = true
            startObserving()
        }
    }

    func teardown() {
        observing = false
        if let item = statusItem {
            NSStatusBar.system.removeStatusItem(item)
            statusItem = nil
        }
        actions.removeAll()
    }

    private func startObserving() {
        guard observing, let hub else { return }
        withObservationTracking {
            _ = hub.showMenuBarIcon
            _ = hub.takeovers.count
            _ = hub.approvals.count
            _ = hub.questions.count
            _ = hub.secrets.count
            _ = hub.activeIntranetForwards.count
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self, self.observing else { return }
                self.updateStatusItem()
                self.startObserving()
            }
        }
    }

    private func updateStatusItem() {
        guard let hub else { return }
        if !hub.showMenuBarIcon {
            if let item = statusItem {
                NSStatusBar.system.removeStatusItem(item)
                statusItem = nil
            }
            return
        }
        if statusItem == nil {
            let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
            item.menu = menu
            statusItem = item
        }
        guard let button = statusItem?.button else { return }
        let attentionCount = hub.takeovers.count + hub.approvals.count + hub.questions.count + hub.secrets.count
        if let icon = NSImage(named: "MenuBarIcon") {
            icon.isTemplate = true
            button.image = icon
        }
        button.imagePosition = attentionCount > 0 ? .imageLeading : .imageOnly
        button.title = attentionCount > 0 ? " \(attentionCount)" : ""
        button.setAccessibilityLabel(attentionCount > 0 ? "Pebble (\(attentionCount))" : "Pebble")
    }

    private func symbolImage(_ name: String) -> NSImage? {
        let cfg = NSImage.SymbolConfiguration(pointSize: 13, weight: .regular)
        let img = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
            .withSymbolConfiguration(cfg)
        img?.isTemplate = true
        return img
    }

    private func applyAlwaysVisibleImage(_ image: NSImage?, to item: NSMenuItem) {
        item.image = image
        guard image != nil else { return }
        let sel = NSSelectorFromString("setPreferredImageVisibility:")
        if item.responds(to: sel) {
            item.setValue(NSNumber(value: 1), forKey: "preferredImageVisibility")
        }
    }

    private func makeActionItem(
        title: String,
        image: NSImage? = nil,
        keyEquivalent: String = "",
        enabled: Bool = true,
        badge: NSMenuItemBadge? = nil,
        action: @escaping () -> Void
    ) -> NSMenuItem {
        let item = NSMenuItem(
            title: title,
            action: #selector(handleMenuItem(_:)),
            keyEquivalent: keyEquivalent
        )
        item.target = self
        applyAlwaysVisibleImage(image, to: item)
        item.isEnabled = enabled
        item.badge = badge
        let tag = nextTag
        nextTag += 1
        item.tag = tag
        actions[tag] = action
        return item
    }

    @objc private func handleMenuItem(_ sender: NSMenuItem) {
        actions[sender.tag]?()
    }

    private func bringMainWindowFront() {
        NSApp.activate(ignoringOtherApps: true)
        openMainWindow?()
    }

    private func attentionKindTitle(_ kind: MacMenuBarAttentionKind, hub: HubStore) -> String {
        switch kind {
        case .approval: return hub.t("macMenuAttnApproval")
        case .question: return hub.t("macMenuAttnQuestion")
        case .secret: return hub.t("macMenuAttnSecret")
        case .takeover: return hub.t("macMenuAttnTakeover")
        }
    }

    private func attentionKindIcon(_ kind: MacMenuBarAttentionKind) -> String {
        switch kind {
        case .approval: return "exclamationmark.circle"
        case .question: return "questionmark.circle"
        case .secret: return "key"
        case .takeover: return "display"
        }
    }

    private func openAttention(_ item: MacMenuBarAttentionItem) {
        guard let hub, let router else { return }
        bringMainWindowFront()
        DispatchQueue.main.async {
            if item.kind == .takeover {
                let target = item.desktopTarget ?? "local"
                if item.botId.isEmpty {
                    router.openStandaloneDesktop(target: target)
                } else {
                    router.openDesktop(target, botId: item.botId)
                }
                return
            }
            router.sheet = nil
            router.desktop = nil
            router.detailOpen = false
            router.leaveSettings()
            if !item.botId.isEmpty {
                router.openBot(item.botId)
                if let rid = item.rippleId, !rid.isEmpty {
                    if let existing = hub.ripples[item.botId]?.first(where: { $0.id == rid }) {
                        router.openRipple(botId: item.botId, ripple: existing)
                    } else {
                        router.openRipple(botId: item.botId, rippleId: rid)
                    }
                } else if let tid = item.taskId, !tid.isEmpty {
                    if let existing = hub.tasks[item.botId]?.first(where: { $0.id == tid }) {
                        router.openTask(botId: item.botId, task: existing)
                    } else {
                        router.openTask(botId: item.botId, taskId: tid)
                    }
                }
            }
        }
    }

    private func openBot(_ botId: String) {
        guard let router else { return }
        bringMainWindowFront()
        DispatchQueue.main.async {
            router.sheet = nil
            router.desktop = nil
            router.detailOpen = false
            router.leaveSettings()
            router.openBot(botId)
        }
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        actions.removeAll()
        nextTag = 1

        guard let hub, let host, let router else { return }

        let pinnedIds = UserDefaults.standard.stringArray(forKey: "bothub_pinned_bots") ?? []
        let snap = MacMenuBarPlanner.build(
            bots: hub.bots,
            unread: hub.unread,
            tools: hub.tools,
            lastMessages: hub.last,
            tasks: hub.tasks,
            pinnedIds: pinnedIds,
            approvals: hub.approvals,
            questions: hub.questions,
            secrets: hub.secrets,
            takeovers: hub.takeovers,
            desktopTargets: hub.desktopTargets,
            resolveDesktopName: { hub.desktopTargetDisplayName($0) },
            isSelfControlDesktop: { hub.isSelfControlDesktopTarget($0) },
            isConnected: hub.isConnected,
            connIsError: hub.connState == .error || hub.connState == .unauthorized,
            hostMode: host.snapshot.mode,
            hostLink: "",
            hostStatusState: host.snapshot.statusState,
            hostDaemonError: host.daemonError,
            failoverActive: false,
            canFailback: false,
            remoteFallbackName: hub.t("macRemoteDeviceFallback")
        )

        switch snap.hostBanner {
        case .none:
            break
        case let .remoteOffline(hostLabel):
            let header = NSMenuItem(title: hub.t("macMenuHostOffline", ["host": hostLabel]), action: nil, keyEquivalent: "")
            header.isEnabled = false
            menu.addItem(header)
            menu.addItem(makeActionItem(
                title: hub.t("retry"),
                image: symbolImage("arrow.clockwise")
            ) {
                Task { await host.retryCurrentMode() }
            })
            menu.addItem(.separator())
        case .localFailover:
            break
        }

        if !snap.attentions.isEmpty {
            menu.addItem(NSMenuItem.sectionHeader(title: hub.t("macMenuAttentionSection")))
            for item in snap.attentions {
                let icon = MacMenuBarAvatarCache.image(
                    botId: item.botId,
                    avatar: item.botAvatar,
                    color: item.botColor,
                    index: item.botIndex
                ) ?? symbolImage(attentionKindIcon(item.kind))
                menu.addItem(makeActionItem(
                    title: item.botName,
                    image: icon,
                    badge: NSMenuItemBadge(string: attentionKindTitle(item.kind, hub: hub))
                ) { [weak self] in
                    self?.openAttention(item)
                })
            }
            menu.addItem(.separator())
        }

        if hub.isConnected && !snap.bots.isEmpty {
            let titleKey = snap.hasBusyBots ? "macMenuActiveBotsSection" : "macMenuRecentBotsSection"
            menu.addItem(NSMenuItem.sectionHeader(title: hub.t(titleKey)))
            for bot in snap.bots {
                let icon = MacMenuBarAvatarCache.image(
                    botId: bot.id,
                    avatar: bot.avatar,
                    color: bot.color,
                    index: bot.botIndex
                ) ?? symbolImage(bot.isBusy ? "ellipsis.circle" : "bubble.left")
                let badge: NSMenuItemBadge? = {
                    if bot.isBusy {
                        return NSMenuItemBadge(string: hub.t("macMenuBotWorking"))
                    }
                    if bot.unreadCount > 0 {
                        return NSMenuItemBadge(count: bot.unreadCount)
                    }
                    return nil
                }()
                menu.addItem(makeActionItem(
                    title: bot.name,
                    image: icon,
                    badge: badge
                ) { [weak self] in
                    self?.openBot(bot.id)
                })
            }
            menu.addItem(.separator())
        }

        menu.addItem(makeActionItem(
            title: hub.t("macOpenApp"),
            image: symbolImage("macwindow")
        ) { [weak self] in
            self?.bringMainWindowFront()
        })

        menu.addItem(makeActionItem(
            title: hub.t("macMenuNewBot"),
            image: symbolImage("plus"),
            keyEquivalent: "n",
            enabled: hub.isConnected
        ) { [weak self] in
            self?.bringMainWindowFront()
            DispatchQueue.main.async {
                NotificationCenter.default.post(name: .hubNewBot, object: nil)
            }
        })

        if hub.isConnected && snap.desktopTargets.count > 1 {
            let parent = NSMenuItem(title: hub.t("remoteDesktop"), action: nil, keyEquivalent: "")
            applyAlwaysVisibleImage(symbolImage("display"), to: parent)
            let sub = NSMenu()
            sub.autoenablesItems = false
            for target in snap.desktopTargets {
                let label = target.isSelfControl
                    ? "\(target.name) (\(hub.t("deskSelfControlTag")))"
                    : target.name
                sub.addItem(makeActionItem(
                    title: label,
                    image: symbolImage(target.hasTakeover ? "exclamationmark.circle.fill" : "display")
                ) { [weak self] in
                    self?.bringMainWindowFront()
                    DispatchQueue.main.async {
                        router.openStandaloneDesktop(target: target.id)
                    }
                })
            }
            sub.addItem(.separator())
            sub.addItem(makeActionItem(
                title: hub.t("stageAllScreens"),
                image: symbolImage("square.grid.2x2")
            ) { [weak self] in
                self?.bringMainWindowFront()
                DispatchQueue.main.async {
                    router.openStandaloneDesktopGrid()
                }
            })
            parent.submenu = sub
            menu.addItem(parent)
        } else {
            menu.addItem(makeActionItem(
                title: hub.t("remoteDesktop"),
                image: symbolImage("display"),
                enabled: hub.isConnected
            ) { [weak self] in
                self?.bringMainWindowFront()
                DispatchQueue.main.async {
                    NotificationCenter.default.post(name: .hubOpenDesktop, object: nil)
                }
            })
        }

        let listeningForwards = hub.activeIntranetForwards.filter { $0.enabled && $0.status == "listening" }
        if hub.isConnected && !listeningForwards.isEmpty {
            menu.addItem(.separator())
            menu.addItem(NSMenuItem.sectionHeader(title: hub.t("intranetForwardsTitle")))
            let httpPrefix = "http" + "://"
            for fwd in listeningForwards {
                let dev = (fwd.deviceName?.isEmpty == false) ? fwd.deviceName! : fwd.target
                let label = (fwd.name?.isEmpty == false)
                    ? "\(fwd.name!) (127.0.0.1:\(fwd.localPort))"
                    : "127.0.0.1:\(fwd.localPort) → \(dev):\(fwd.remotePort)"
                let urlStr = fwd.localUrl ?? "\(httpPrefix)127.0.0.1:\(fwd.localPort)/"
                menu.addItem(makeActionItem(
                    title: label,
                    image: symbolImage("globe")
                ) {
                    if let url = URL(string: urlStr) {
                        NSWorkspace.shared.open(url)
                    }
                })
            }
        } else if hub.isConnected {
            Task { _ = try? await hub.fetchIntranetServices(force: false) }
        }

        menu.addItem(.separator())

        menu.addItem(makeActionItem(
            title: hub.t("macMenuSettings"),
            image: symbolImage("gearshape"),
            keyEquivalent: ","
        ) { [weak self] in
            self?.bringMainWindowFront()
            DispatchQueue.main.async {
                NotificationCenter.default.post(name: .hubOpenSettings, object: nil)
            }
        })

        menu.addItem(makeActionItem(
            title: hub.t("macQuit"),
            keyEquivalent: "q"
        ) {
            host.shutdown()
            NSApp.terminate(nil)
        })
    }
}
#endif
