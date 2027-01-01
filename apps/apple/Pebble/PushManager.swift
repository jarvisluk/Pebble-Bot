import Foundation; import Observation; import UserNotifications
struct PushErrorInfo: Codable, Equatable, Sendable {
    var code: String? = nil
    var message: String? = nil
    var provider: String? = nil
    var occurredAt: String? = nil
}
struct PushStatusInfo: Codable, Equatable, Sendable {
    var configured: Bool = false
    var mode: String = "disabled"
    var deviceCount: Int = 0
    var lastPushError: PushErrorInfo? = nil
}
#if os(iOS)
import UIKit; @MainActor @Observable
final class PushManager {
    static let shared = PushManager(); var authStatus: UNAuthorizationStatus = .notDetermined; var isAuthorized: Bool { authStatus == .authorized || authStatus == .provisional || authStatus == .ephemeral }; var pushToken: String = ""; var liveActivityStartToken: String = ""; var serverStatus = PushStatusInfo(); var lastError = ""; @ObservationIgnored private var deepLinkBuffer = DeepLinkBuffer()
    @ObservationIgnored var onDeepLink: ((URL) -> Void)? {
        didSet { deepLinkBuffer.registerHandler(onDeepLink) }
    }
    @ObservationIgnored var activeChatBotId: (() -> String?)?
    @ObservationIgnored private var apiBase = ""; @ObservationIgnored private var apiToken = ""; @ObservationIgnored private var activityTokenRelay = LiveActivityTokenRelayState(); func deliverDeepLink(_ url: URL) { deepLinkBuffer.deliver(url) }; let deviceId: String
    private init() {
        let key = "bothub.push.deviceId"; if let saved = UserDefaults.standard.string(forKey: key), !saved.isEmpty { deviceId = saved } else { let fresh = UUID().uuidString.lowercased(); UserDefaults.standard.set(fresh, forKey: key); deviceId = fresh }; Task { await refreshAuthorizationStatus() }
    }
    func refreshAuthorizationStatus() async {
        let settings = await UNUserNotificationCenter.current().notificationSettings(); authStatus = settings.authorizationStatus; if settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional { UIApplication.shared.registerForRemoteNotifications() }
    }
    func requestPermissionAndRegister() async {
        do {
            let granted = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]); await refreshAuthorizationStatus()
            if granted { UIApplication.shared.registerForRemoteNotifications(); await syncRegistration() }
        } catch { lastError = error.localizedDescription }
    }
    func configureConnection(base: String, token: String) {
        apiBase = base; apiToken = token; activityTokenRelay.onConnectionConfigured(base: base)
        guard !base.isEmpty else { return }
        Task {
            await refreshAuthorizationStatus()
            await syncRegistration()
            LiveActivityManager.shared.syncCurrentActivityTokens()
            await flushPendingActivityTokens()
            await fetchServerStatus()
        }
    }
    func setPushToken(_ tokenData: Data) {
        let hex = PebbleHex.encode(tokenData); guard !hex.isEmpty, hex != pushToken else { return }; pushToken = hex; lastError = ""; Task { await syncRegistration() }
    }
    func setLiveActivityStartToken(_ token: String) {
        guard !token.isEmpty, token != liveActivityStartToken else { return }; liveActivityStartToken = token; Task { await syncRegistration() }
    }
    func reportActivityToken(activityKey: String, token: String) async {
        let cleanKey = activityKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanKey.isEmpty else { return }
        guard activityTokenRelay.recordToken(key: cleanKey, token: cleanToken) else { return }
        guard !apiBase.isEmpty else { return }
        await sendActivityToken(key: cleanKey, token: cleanToken)
    }
    private func flushPendingActivityTokens() async {
        guard !apiBase.isEmpty else { return }
        for item in activityTokenRelay.pendingTokensToReport() {
            await sendActivityToken(key: item.key, token: item.token)
        }
    }
    private func sendActivityToken(key: String, token: String) async {
        let targetBase = apiBase
        let targetToken = apiToken
        guard !targetBase.isEmpty else { return }
        if activityTokenRelay.needsRegistration(for: targetBase) && (!pushToken.isEmpty || !liveActivityStartToken.isEmpty) {
            await syncRegistration(flushActivityTokens: false)
        }
        guard apiBase == targetBase, activityTokenRelay.reportedTokens[key] != token else { return }
        let body: [String: Any] = ["deviceId": deviceId, "activityKey": key, "token": token]
        do {
            _ = try await APIClient(base: targetBase, token: targetToken).raw("/api/push/activity-token", method: "POST", body: body)
            if apiBase == targetBase {
                activityTokenRelay.markReported(key: key, token: token)
            }
        } catch {
            guard apiBase == targetBase, !pushToken.isEmpty || !liveActivityStartToken.isEmpty else { return }
            await syncRegistration(flushActivityTokens: false)
            guard apiBase == targetBase, activityTokenRelay.reportedTokens[key] != token else { return }
            if (try? await APIClient(base: targetBase, token: targetToken).raw("/api/push/activity-token", method: "POST", body: body)) != nil, apiBase == targetBase {
                activityTokenRelay.markReported(key: key, token: token)
            }
        }
    }
    func fetchServerStatus() async {
        guard !apiBase.isEmpty else { return }; if let st: PushStatusInfo = try? await APIClient(base: apiBase, token: apiToken).call("/api/push/status") { serverStatus = st }
    }
    nonisolated static func detectAPNsEnvironment(provisioningProfileData: Data? = nil) -> String {
        let data: Data?
        if let provisioningProfileData { data = provisioningProfileData } else if let url = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision") { data = try? Data(contentsOf: url) } else { data = nil }
        if let data, let start = data.range(of: Data("<?xml".utf8))?.lowerBound ?? data.range(of: Data("<plist".utf8))?.lowerBound, let end = data.range(of: Data("</plist>".utf8), in: start..<data.endIndex)?.upperBound {
            let plistData = Data(data[start..<end])
            if let plist = try? PropertyListSerialization.propertyList(from: plistData, format: nil) as? [String: Any], let entitlements = plist["Entitlements"] as? [String: Any], let apsEnv = entitlements["aps-environment"] as? String {
                let normalized = apsEnv.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if normalized == "development" { return "sandbox" }; if normalized == "production" { return "production" }
            }
        }
        #if DEBUG
        return "sandbox"
        #else
        return "production"
        #endif
    }
    func syncRegistration(flushActivityTokens: Bool = true) async {
        let targetBase = apiBase
        let targetToken = apiToken
        guard !targetBase.isEmpty else { return }; guard !pushToken.isEmpty || !liveActivityStartToken.isEmpty else { return }; let env = Self.detectAPNsEnvironment(); let bundleId = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"; let body: [String: Any] = ["deviceId": deviceId, "platform": "ios", "env": env, "bundleId": bundleId, "pushToken": pushToken, "liveActivityStartToken": liveActivityStartToken, "enabled": true]
        do {
            _ = try await APIClient(base: targetBase, token: targetToken).raw("/api/push/register", method: "POST", body: body); lastError = ""
            if apiBase == targetBase {
                activityTokenRelay.markRegistered(base: targetBase)
                if flushActivityTokens {
                    await flushPendingActivityTokens()
                }
            }
        } catch { lastError = error.localizedDescription }
        await fetchServerStatus()
    }
    func setAppBadgeCount(_ count: Int) {
        let clamped = max(0, count); PebbleNotificationBadgeStore.syncAuthoritative(totalCount: clamped); Task { try? await UNUserNotificationCenter.current().setBadgeCount(clamped) }
    }
    func clearDeliveredNotifications(for botId: String) {
        let clean = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty else { return }
        Task {
            let center = UNUserNotificationCenter.current(); let delivered = await center.deliveredNotifications()
            let ids = delivered.compactMap { notif -> String? in
                let info = notif.request.content.userInfo; let kind = (info["kind"] as? String) ?? ""; guard kind != "takeover" else { return nil }; guard (info["botId"] as? String) == clean else { return nil }; return notif.request.identifier
            }
            if !ids.isEmpty { center.removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }
    func clearDeliveredTakeoverNotifications(keepingActiveIds activeIds: Set<String>, keepingActiveTargets activeTargets: Set<String>) {
        guard Bundle.main.bundleURL.pathExtension == "app" else { return }
        Task {
            let center = UNUserNotificationCenter.current()
            let delivered = await center.deliveredNotifications()
            let idsToRemove = delivered.compactMap { notif -> String? in
                let ident = notif.request.identifier
                let info = notif.request.content.userInfo
                let kind = (info["kind"] as? String) ?? ""
                let isTakeover = kind == "takeover" || ident.hasPrefix("takeover-")
                guard isTakeover else { return nil }
                if activeIds.isEmpty && activeTargets.isEmpty { return ident }
                if ident.hasPrefix("takeover-") {
                    let suffix = String(ident.dropFirst("takeover-".count))
                    if activeIds.contains(suffix) || activeTargets.contains(suffix) { return nil }
                }
                if let target = info["target"] as? String {
                    let norm = target.trimmingCharacters(in: .whitespacesAndNewlines)
                    let key = norm.isEmpty ? "local" : norm
                    if activeTargets.contains(key) { return nil }
                }
                return ident
            }
            if !idsToRemove.isEmpty { center.removeDeliveredNotifications(withIdentifiers: idsToRemove) }
        }
    }
    func postLocalNotification(id: String, botId: String?, title: String, body: String, deepLink: String, subtitle: String? = nil, botName: String? = nil, botAvatar: String? = nil, botColor: String? = nil, botIndex: Int = -1, kind: String? = nil, badgeCount: Int? = nil) {
        guard isAuthorized, !(serverStatus.configured && !pushToken.isEmpty) else { return }; if kind != "takeover", UIApplication.shared.applicationState == .active, let botId, !botId.isEmpty, activeChatBotId?() == botId { return }; let content = UNMutableNotificationContent(); content.title = title; if let subtitle, !subtitle.isEmpty { content.subtitle = subtitle }; content.body = body; content.sound = .default; if let badgeCount, badgeCount > 0 { content.badge = NSNumber(value: badgeCount) }; var userInfo: [String: Any] = ["deepLink": deepLink]; if let botId, !botId.isEmpty { userInfo["botId"] = botId }; if let kind, !kind.isEmpty { userInfo["kind"] = kind }; content.userInfo = userInfo; Task { let finalContent = await PebbleBotNotificationEnhancer.enhance(content: content, botId: botId, botName: botName, botAvatar: botAvatar, botColor: botColor, botIndex: botIndex); let req = UNNotificationRequest(identifier: id, content: finalContent, trigger: nil); try? await UNUserNotificationCenter.current().add(req) }
    }
}
final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        Task { @MainActor in
            LiveActivityManager.shared.startObservingTokens()
            try? await Task.sleep(for: .milliseconds(250))
            ClientDiagnosticsLogger.shared.startSession()
        }
        return true
    }
    func applicationWillTerminate(_ application: UIApplication) {
        MainActor.assumeIsolated { ClientDiagnosticsLogger.shared.markCleanExit() }
    }
    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in
            PushManager.shared.setPushToken(deviceToken)
        }
    }
    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Task { @MainActor in
            PushManager.shared.lastError = error.localizedDescription
        }
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification, withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        let userInfo = notification.request.content.userInfo; let botId = userInfo["botId"] as? String; let kind = userInfo["kind"] as? String
        let finish: @MainActor () -> Void = {
            let suppress: Bool; if kind == "takeover" { suppress = false } else if let botId, !botId.isEmpty, PushManager.shared.activeChatBotId?() == botId { suppress = true } else { suppress = false }; completionHandler(suppress ? [] : [.banner, .sound, .list, .badge])
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        let deepLink = resolveNotificationDeepLink(from: response.notification.request.content.userInfo)
        let finish: @MainActor () -> Void = {
            if let deepLink { PushManager.shared.deliverDeepLink(deepLink) }; completionHandler()
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }
}
#elseif os(macOS)
import AppKit; @MainActor @Observable
final class PushManager {
    static let shared = PushManager(); var authStatus: UNAuthorizationStatus = .notDetermined; var isAuthorized: Bool { authStatus == .authorized || authStatus == .provisional }; var serverStatus = PushStatusInfo(); var lastError = ""; @ObservationIgnored private var deepLinkBuffer = DeepLinkBuffer()
    @ObservationIgnored var onDeepLink: ((URL) -> Void)? {
        didSet { deepLinkBuffer.registerHandler(onDeepLink) }
    }
    @ObservationIgnored var activeChatBotId: (() -> String?)?
    func deliverDeepLink(_ url: URL) { deepLinkBuffer.deliver(url) }
    private init() {
        Task { await refreshAuthorizationStatus() }
    }
    func refreshAuthorizationStatus() async { let settings = await UNUserNotificationCenter.current().notificationSettings(); authStatus = settings.authorizationStatus }
    func requestPermissionAndRegister() async {
        do {
            _ = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
            await refreshAuthorizationStatus()
        } catch { lastError = error.localizedDescription }
    }
    func configureConnection(base: String, token: String) {
        Task { await refreshAuthorizationStatus() }
    }
    func setAppBadgeCount(_ count: Int) {
        let clamped = max(0, count); PebbleNotificationBadgeStore.syncAuthoritative(totalCount: clamped); NSApp.dockTile.badgeLabel = clamped > 0 ? "\(clamped)" : nil; Task { try? await UNUserNotificationCenter.current().setBadgeCount(clamped) }
    }
    func clearDeliveredNotifications(for botId: String) {
        let clean = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty else { return }
        Task {
            let center = UNUserNotificationCenter.current(); let delivered = await center.deliveredNotifications()
            let ids = delivered.compactMap { notif -> String? in
                let info = notif.request.content.userInfo; let kind = (info["kind"] as? String) ?? ""; guard kind != "takeover" else { return nil }; guard (info["botId"] as? String) == clean else { return nil }; return notif.request.identifier
            }
            if !ids.isEmpty { center.removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }
    func clearDeliveredTakeoverNotifications(keepingActiveIds activeIds: Set<String>, keepingActiveTargets activeTargets: Set<String>) {
        guard Bundle.main.bundleURL.pathExtension == "app" else { return }
        Task {
            let center = UNUserNotificationCenter.current()
            let delivered = await center.deliveredNotifications()
            let idsToRemove = delivered.compactMap { notif -> String? in
                let ident = notif.request.identifier
                let info = notif.request.content.userInfo
                let kind = (info["kind"] as? String) ?? ""
                let isTakeover = kind == "takeover" || ident.hasPrefix("takeover-")
                guard isTakeover else { return nil }
                if activeIds.isEmpty && activeTargets.isEmpty { return ident }
                if ident.hasPrefix("takeover-") {
                    let suffix = String(ident.dropFirst("takeover-".count))
                    if activeIds.contains(suffix) || activeTargets.contains(suffix) { return nil }
                }
                if let target = info["target"] as? String {
                    let norm = target.trimmingCharacters(in: .whitespacesAndNewlines)
                    let key = norm.isEmpty ? "local" : norm
                    if activeTargets.contains(key) { return nil }
                }
                return ident
            }
            if !idsToRemove.isEmpty { center.removeDeliveredNotifications(withIdentifiers: idsToRemove) }
        }
    }
    func postLocalNotification(id: String, botId: String?, title: String, body: String, deepLink: String, subtitle: String? = nil, botName: String? = nil, botAvatar: String? = nil, botColor: String? = nil, botIndex: Int = -1, kind: String? = nil, badgeCount: Int? = nil) {
        guard authStatus == .authorized || authStatus == .provisional else { return }; if kind != "takeover", NSApp.isActive, let botId, !botId.isEmpty, activeChatBotId?() == botId { return }; let content = UNMutableNotificationContent(); content.title = title; if let subtitle, !subtitle.isEmpty { content.subtitle = subtitle }; content.body = body; content.sound = .default; if let badgeCount, badgeCount > 0 { content.badge = NSNumber(value: badgeCount) }; var userInfo: [String: Any] = ["deepLink": deepLink]; if let botId, !botId.isEmpty { userInfo["botId"] = botId }; if let kind, !kind.isEmpty { userInfo["kind"] = kind }; content.userInfo = userInfo; Task { let finalContent = await PebbleBotNotificationEnhancer.enhance(content: content, botId: botId, botName: botName, botAvatar: botAvatar, botColor: botColor, botIndex: botIndex); let req = UNNotificationRequest(identifier: id, content: finalContent, trigger: nil); try? await UNUserNotificationCenter.current().add(req) }
    }
}
final class MacAppDelegate: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    @MainActor var onReopenWindow: (() -> Void)?
    @MainActor var onDidFinishLaunchingMain: (() -> Void)?
    @MainActor var onOpenURLs: (([URL]) -> Void)?
    @MainActor var onContinueUserActivity: ((NSUserActivity) -> Bool)?
    @MainActor var onWillTerminateMain: (() -> Void)?
    @MainActor private var didFinishLaunching = false
    @MainActor private var sigtermSource: DispatchSourceSignal?
    @MainActor private func installGracefulSigtermHandler() {
        guard sigtermSource == nil else { return }
        signal(SIGTERM, SIG_IGN)
        let source = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
        source.setEventHandler { [weak self] in
            MainActor.assumeIsolated {
                self?.sigtermSource?.cancel()
                self?.sigtermSource = nil
                ClientDiagnosticsLogger.shared.markCleanExit()
                NSApp.terminate(nil)
            }
        }
        source.resume()
        sigtermSource = source
    }
    func applicationWillFinishLaunching(_ notification: Notification) {
        MainActor.assumeIsolated {
            let isReg = RegressionLaunchConfig.fromProcessEnvironment() != nil
            MacSingleInstanceGuard.shared.acquireOrExitExistingInstance(isRegressionMode: isReg)
            if MacLaunchAtLoginManager.shared.evaluateInitialLaunch(isRegressionMode: isReg) {
                MacStatusBarController.shared.ensureStatusItemForBackgroundLaunch()
            }
        }
    }
    func applicationDidFinishLaunching(_ notification: Notification) {
        UNUserNotificationCenter.current().delegate = self
        MainActor.assumeIsolated {
            installGracefulSigtermHandler()
            ClientDiagnosticsLogger.shared.startSession()
            if let reg = RegressionLaunchConfig.fromProcessEnvironment() {
                let effectiveTheme = reg.initialRoute?.theme ?? reg.theme ?? normalizeThemePref(UserDefaults.standard.string(forKey: "bothub.theme"))
                PlatformAppearance.shared.apply(themePref: effectiveTheme)
                didFinishLaunching = true
                onDidFinishLaunchingMain?()
                return
            }
            if MacLaunchAtLoginManager.shared.evaluateInitialLaunch(isRegressionMode: false) {
                MacStatusBarController.shared.ensureStatusItemForBackgroundLaunch()
            }
            MacLaunchAtLoginManager.shared.refreshStatus()
            PlatformAppearance.shared.apply(themePref: normalizeThemePref(UserDefaults.standard.string(forKey: "bothub.theme")))
            DesktopHostManager.shared.startDaemonIfNeeded()
            didFinishLaunching = true
            onDidFinishLaunchingMain?()
        }
    }
    @MainActor
    func notifyDidFinishLaunchingIfNeeded() {
        if didFinishLaunching {
            onDidFinishLaunchingMain?()
        }
    }
    func application(_ application: NSApplication, open urls: [URL]) {
        MainActor.assumeIsolated {
            onOpenURLs?(urls)
        }
    }
    func application(_ application: NSApplication, continue userActivity: NSUserActivity, restorationHandler: @escaping ([any NSUserActivityRestoring]) -> Void) -> Bool {
        MainActor.assumeIsolated {
            onContinueUserActivity?(userActivity) ?? false
        }
    }
    func applicationDidBecomeActive(_ notification: Notification) {
        MainActor.assumeIsolated {
            MacLaunchAtLoginManager.shared.refreshStatus()
        }
    }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        return MainActor.assumeIsolated {
            if MacLaunchAtLoginManager.shared.isWindowlessSession || !flag {
                MacLaunchAtLoginManager.shared.revealMainWindow(openWindow: { [weak self] in
                    self?.triggerOpenMainWindow()
                })
                return false
            }
            return true
        }
    }
    @MainActor
    private func triggerOpenMainWindow() {
        if let onReopenWindow {
            onReopenWindow()
            return
        }
        if let windowMenu = NSApp.windowsMenu ?? NSApp.mainMenu?.items.first(where: { $0.title == "Window" })?.submenu,
           let item = windowMenu.items.first(where: { $0.title == "Pebble" }) {
            if let action = item.action {
                NSApp.sendAction(action, to: item.target, from: item)
            }
        }
    }
    func applicationWillTerminate(_ notification: Notification) {
        MainActor.assumeIsolated {
            onWillTerminateMain?()
            ClientDiagnosticsLogger.shared.markCleanExit()
            MacSingleInstanceGuard.shared.release()
            MacStatusBarController.shared.teardown()
            DesktopHostManager.shared.shutdown()
        }
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification, withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        let userInfo = notification.request.content.userInfo; let botId = userInfo["botId"] as? String; let kind = userInfo["kind"] as? String
        let finish: @MainActor () -> Void = {
            let suppress: Bool; if kind == "takeover" { suppress = false } else if NSApp.isActive, let botId, !botId.isEmpty, PushManager.shared.activeChatBotId?() == botId { suppress = true } else { suppress = false }; completionHandler(suppress ? [] : [.banner, .sound, .list, .badge])
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        let deepLink = resolveNotificationDeepLink(from: response.notification.request.content.userInfo)
        let finish: @MainActor () -> Void = {
            if let deepLink {
                MacLaunchAtLoginManager.shared.revealMainWindow(openWindow: { [weak self] in
                    self?.triggerOpenMainWindow()
                })
                PushManager.shared.deliverDeepLink(deepLink)
            }
            completionHandler()
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }
}
#endif
