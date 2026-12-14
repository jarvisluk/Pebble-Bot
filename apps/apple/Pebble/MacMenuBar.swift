#if os(macOS)
import AppKit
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
        let img = NSImage(cgImage: cg, size: NSSize(width: 16, height: 16))
        img.isTemplate = false
        cache.setObject(img, forKey: key)
        return img
    }
}

struct MacMenuBarLabel: View {
    @Environment(HubStore.self) private var hub
    var appDelegate: MacAppDelegate
    @Environment(\.openWindow) private var openWindow

    private var attentionCount: Int {
        hub.takeovers.count + hub.approvals.count + hub.questions.count + hub.secrets.count
    }

    var body: some View {
        Group {
            if attentionCount > 0 {
                HStack(spacing: 3) {
                    Image("MenuBarIcon")
                    Text("\(attentionCount)")
                        .monospacedDigit()
                }
                .accessibilityLabel("Pebble (\(attentionCount))")
            } else {
                Label("Pebble", image: "MenuBarIcon")
            }
        }
        .onAppear {
            appDelegate.onReopenWindow = {
                openWindow(id: "main")
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) {
                let hasMain = NSApp.windows.contains { $0.canBecomeMain && $0.isVisible }
                if !hasMain {
                    openWindow(id: "main")
                }
            }
        }
    }
}

struct MacMenuBarContent: View {
    @Environment(HubStore.self) private var hub
    @Environment(DesktopHostManager.self) private var host
    @Environment(Router.self) private var router
    @Environment(\.openWindow) private var openWindow

    private var snapshot: MacMenuBarSnapshot {
        let pinnedIds = UserDefaults.standard.stringArray(forKey: "bothub_pinned_bots") ?? []
        return MacMenuBarPlanner.build(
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
            hostLink: host.snapshot.link,
            hostStatusState: host.snapshot.statusState,
            hostDaemonError: host.daemonError,
            failoverActive: host.snapshot.isFailoverActive,
            canFailback: host.snapshot.canFailback,
            remoteFallbackName: hub.t("macRemoteDeviceFallback")
        )
    }

    private func bringMainWindowFront() {
        NSApp.activate(ignoringOtherApps: true)
        openWindow(id: "main")
    }

    private func attentionKindTitle(_ kind: MacMenuBarAttentionKind) -> String {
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
        bringMainWindowFront()
        DispatchQueue.main.async {
            router.sheet = nil
            router.desktop = nil
            router.detailOpen = false
            router.leaveSettings()
            router.openBot(botId)
        }
    }

    private func botRowTitle(_ bot: MacMenuBarBotItem) -> String {
        if bot.isBusy {
            return "\(bot.name) · \(hub.t("macMenuBotWorking"))"
        }
        if bot.unreadCount > 0 {
            return "\(bot.name) (\(bot.unreadCount))"
        }
        return bot.name
    }

    private func botRowIcon(_ bot: MacMenuBarBotItem) -> String {
        if bot.isBusy { return "ellipsis.circle" }
        if bot.unreadCount > 0 { return "message.badge.filled.fill" }
        return "bubble.left"
    }

    var body: some View {
        let snap = snapshot

        switch snap.hostBanner {
        case .none:
            EmptyView()
        case let .remoteOffline(hostLabel):
            Text(hub.t("macMenuHostOffline", ["host": hostLabel]))
            Button {
                Task { await host.retryCurrentMode() }
            } label: {
                Label(hub.t("retry"), systemImage: "arrow.clockwise")
            }
            if host.snapshot.canFailover {
                Button {
                    bringMainWindowFront()
                    DispatchQueue.main.async {
                        NotificationCenter.default.post(name: .hubRequestFailover, object: nil)
                    }
                } label: {
                    Label(hub.t("macMenuOfflineTakeover"), systemImage: "laptopcomputer")
                }
            }
            Divider()
        case let .localFailover(hostLabel):
            Text(hub.t("macMenuFailoverActive", ["host": hostLabel]))
            Button {
                bringMainWindowFront()
                DispatchQueue.main.async {
                    NotificationCenter.default.post(name: .hubRequestFailback, object: nil)
                }
            } label: {
                Label(hub.t("macMenuFailbackAction", ["host": hostLabel]), systemImage: "arrow.triangle.2.circlepath")
            }
            Divider()
        }

        if !snap.attentions.isEmpty {
            Section(hub.t("macMenuAttentionSection")) {
                ForEach(snap.attentions) { item in
                    Button {
                        openAttention(item)
                    } label: {
                        if let avatarImg = MacMenuBarAvatarCache.image(
                            botId: item.botId,
                            avatar: item.botAvatar,
                            color: item.botColor,
                            index: item.botIndex
                        ) {
                            Label {
                                Text("\(item.botName) · \(attentionKindTitle(item.kind))")
                            } icon: {
                                Image(nsImage: avatarImg)
                            }
                        } else {
                            Label("\(item.botName) · \(attentionKindTitle(item.kind))", systemImage: attentionKindIcon(item.kind))
                        }
                    }
                }
            }
        }

        if hub.isConnected && !snap.bots.isEmpty {
            Section(hub.t(snap.hasBusyBots ? "macMenuActiveBotsSection" : "macMenuRecentBotsSection")) {
                ForEach(snap.bots) { bot in
                    Button {
                        openBot(bot.id)
                    } label: {
                        if let avatarImg = MacMenuBarAvatarCache.image(
                            botId: bot.id,
                            avatar: bot.avatar,
                            color: bot.color,
                            index: bot.botIndex
                        ) {
                            Label {
                                Text(botRowTitle(bot))
                            } icon: {
                                Image(nsImage: avatarImg)
                            }
                        } else {
                            Label(botRowTitle(bot), systemImage: botRowIcon(bot))
                        }
                    }
                }
            }
        }

        if !snap.attentions.isEmpty || (hub.isConnected && !snap.bots.isEmpty) {
            Divider()
        }

        Button {
            bringMainWindowFront()
        } label: {
            Label(hub.t("macOpenApp"), systemImage: "macwindow")
        }

        Button {
            bringMainWindowFront()
            DispatchQueue.main.async {
                NotificationCenter.default.post(name: .hubNewBot, object: nil)
            }
        } label: {
            Label(hub.t("macMenuNewBot"), systemImage: "plus")
        }
        .disabled(!hub.isConnected)

        if hub.isConnected && snap.desktopTargets.count > 1 {
            Menu {
                ForEach(snap.desktopTargets) { target in
                    let label = target.isSelfControl
                        ? "\(target.name) (\(hub.t("deskSelfControlTag")))"
                        : target.name
                    Button {
                        bringMainWindowFront()
                        DispatchQueue.main.async {
                            router.openStandaloneDesktop(target: target.id)
                        }
                    } label: {
                        Label(
                            label,
                            systemImage: target.hasTakeover ? "exclamationmark.circle.fill" : "display"
                        )
                    }
                }
                Divider()
                Button {
                    bringMainWindowFront()
                    DispatchQueue.main.async {
                        router.openStandaloneDesktopGrid()
                    }
                } label: {
                    Label(hub.t("stageAllScreens"), systemImage: "square.grid.2x2")
                }
            } label: {
                Label(hub.t("remoteDesktop"), systemImage: "display")
            }
        } else {
            Button {
                bringMainWindowFront()
                DispatchQueue.main.async {
                    NotificationCenter.default.post(name: .hubOpenDesktop, object: nil)
                }
            } label: {
                Label(hub.t("remoteDesktop"), systemImage: "display")
            }
            .disabled(!hub.isConnected)
        }

        Divider()

        Button {
            bringMainWindowFront()
            DispatchQueue.main.async {
                NotificationCenter.default.post(name: .hubOpenSettings, object: nil)
            }
        } label: {
            Label(hub.t("macMenuSettings"), systemImage: "gearshape")
        }

        Button(hub.t("macQuit")) {
            host.shutdown()
            NSApp.terminate(nil)
        }
    }
}
#endif
