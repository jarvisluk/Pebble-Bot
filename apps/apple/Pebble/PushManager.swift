import Foundation
import Observation
import UserNotifications

struct PushStatusInfo: Codable, Equatable {
    var configured: Bool = false
    var mode: String = "disabled"
    var deviceCount: Int = 0
}

func resolveNotificationDeepLink(from userInfo: [AnyHashable: Any]) -> URL? {
    if let raw = userInfo["deepLink"] as? String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty, let url = URL(string: trimmed) {
            return url
        }
    }
    let kind = (userInfo["kind"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
    if kind == "takeover" {
        let target = ((userInfo["target"] as? String) ?? "local").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTarget = target.isEmpty ? "local" : target
        var comps = URLComponents()
        comps.scheme = "pebble"
        comps.host = "desktop"
        comps.queryItems = [URLQueryItem(name: "target", value: resolvedTarget)]
        return comps.url
    }
    if let botId = (userInfo["botId"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines), !botId.isEmpty {
        var comps = URLComponents()
        comps.scheme = "pebble"
        comps.host = "bot"
        comps.path = "/\(botId)"
        return comps.url
    }
    return nil
}

#if os(iOS)
import UIKit

@MainActor
@Observable
final class PushManager {
    static let shared = PushManager()

    var authStatus: UNAuthorizationStatus = .notDetermined
    var isAuthorized: Bool {
        authStatus == .authorized || authStatus == .provisional || authStatus == .ephemeral
    }
    var pushToken: String = ""
    var liveActivityStartToken: String = ""
    var serverStatus = PushStatusInfo()
    var lastError = ""

    @ObservationIgnored private var deepLinkBuffer = DeepLinkBuffer()
    @ObservationIgnored var onDeepLink: ((URL) -> Void)? {
        didSet { deepLinkBuffer.registerHandler(onDeepLink) }
    }
    @ObservationIgnored var activeChatBotId: (() -> String?)?
    @ObservationIgnored private var apiBase = ""
    @ObservationIgnored private var apiToken = ""

    func deliverDeepLink(_ url: URL) {
        deepLinkBuffer.deliver(url)
    }

    let deviceId: String

    private init() {
        let key = "bothub.push.deviceId"
        if let saved = UserDefaults.standard.string(forKey: key), !saved.isEmpty {
            deviceId = saved
        } else {
            let fresh = UUID().uuidString.lowercased()
            UserDefaults.standard.set(fresh, forKey: key)
            deviceId = fresh
        }
        Task { await refreshAuthorizationStatus() }
    }

    func refreshAuthorizationStatus() async {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        authStatus = settings.authorizationStatus
        if settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    func requestPermissionAndRegister() async {
        do {
            let granted = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
            await refreshAuthorizationStatus()
            if granted {
                UIApplication.shared.registerForRemoteNotifications()
                await syncRegistration()
            }
        } catch {
            lastError = error.localizedDescription
        }
    }

    func configureConnection(base: String, token: String) {
        apiBase = base
        apiToken = token
        Task {
            await refreshAuthorizationStatus()
            await syncRegistration()
            await fetchServerStatus()
        }
    }

    func setPushToken(_ tokenData: Data) {
        let hex = tokenData.map { String(format: "%02x", $0) }.joined()
        guard !hex.isEmpty, hex != pushToken else { return }
        pushToken = hex
        lastError = ""
        Task { await syncRegistration() }
    }

    func setLiveActivityStartToken(_ token: String) {
        guard !token.isEmpty, token != liveActivityStartToken else { return }
        liveActivityStartToken = token
        Task { await syncRegistration() }
    }

    func reportActivityToken(activityKey: String, token: String) async {
        guard !apiBase.isEmpty, !activityKey.isEmpty, !token.isEmpty else { return }
        let body: [String: Any] = [
            "deviceId": deviceId,
            "activityKey": activityKey,
            "token": token,
        ]
        _ = try? await APIClient(base: apiBase, token: apiToken).raw("/api/push/activity-token", method: "POST", body: body)
    }

    func fetchServerStatus() async {
        guard !apiBase.isEmpty else { return }
        if let st: PushStatusInfo = try? await APIClient(base: apiBase, token: apiToken).call("/api/push/status") {
            serverStatus = st
        }
    }

    nonisolated static func detectAPNsEnvironment(provisioningProfileData: Data? = nil) -> String {
        let data: Data?
        if let provisioningProfileData {
            data = provisioningProfileData
        } else if let url = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision") {
            data = try? Data(contentsOf: url)
        } else {
            data = nil
        }
        if let data,
           let start = data.range(of: Data("<?xml".utf8))?.lowerBound ?? data.range(of: Data("<plist".utf8))?.lowerBound,
           let end = data.range(of: Data("</plist>".utf8), in: start..<data.endIndex)?.upperBound {
            let plistData = Data(data[start..<end])
            if let plist = try? PropertyListSerialization.propertyList(from: plistData, format: nil) as? [String: Any],
               let entitlements = plist["Entitlements"] as? [String: Any],
               let apsEnv = entitlements["aps-environment"] as? String {
                let normalized = apsEnv.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if normalized == "development" {
                    return "sandbox"
                }
                if normalized == "production" {
                    return "production"
                }
            }
        }
        #if DEBUG
        return "sandbox"
        #else
        return "production"
        #endif
    }

    func syncRegistration() async {
        guard !apiBase.isEmpty else { return }
        guard !pushToken.isEmpty || !liveActivityStartToken.isEmpty else { return }
        let env = Self.detectAPNsEnvironment()
        let bundleId = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"
        let body: [String: Any] = [
            "deviceId": deviceId,
            "platform": "ios",
            "env": env,
            "bundleId": bundleId,
            "pushToken": pushToken,
            "liveActivityStartToken": liveActivityStartToken,
            "enabled": true,
        ]
        do {
            _ = try await APIClient(base: apiBase, token: apiToken).raw("/api/push/register", method: "POST", body: body)
            lastError = ""
        } catch {
            lastError = error.localizedDescription
        }
        await fetchServerStatus()
    }

    func postLocalNotification(
        id: String,
        botId: String?,
        title: String,
        body: String,
        deepLink: String,
        subtitle: String? = nil,
        botName: String? = nil,
        botAvatar: String? = nil,
        botColor: String? = nil,
        botIndex: Int = -1,
        kind: String? = nil
    ) {
        guard isAuthorized, !(serverStatus.configured && !pushToken.isEmpty) else { return }
        if kind != "takeover", let botId, !botId.isEmpty, activeChatBotId?() == botId {
            return
        }
        let content = UNMutableNotificationContent()
        content.title = title
        if let subtitle, !subtitle.isEmpty {
            content.subtitle = subtitle
        }
        content.body = body
        content.sound = .default
        var userInfo: [String: Any] = ["deepLink": deepLink]
        if let botId, !botId.isEmpty { userInfo["botId"] = botId }
        if let kind, !kind.isEmpty { userInfo["kind"] = kind }
        content.userInfo = userInfo
        Task {
            let finalContent = await PebbleBotNotificationEnhancer.enhance(
                content: content,
                botId: botId,
                botName: botName,
                botAvatar: botAvatar,
                botColor: botColor,
                botIndex: botIndex
            )
            let req = UNNotificationRequest(identifier: id, content: finalContent, trigger: nil)
            try? await UNUserNotificationCenter.current().add(req)
        }
    }
}

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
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

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        let userInfo = notification.request.content.userInfo
        let botId = userInfo["botId"] as? String
        let kind = userInfo["kind"] as? String
        let finish: @MainActor () -> Void = {
            let suppress: Bool
            if kind == "takeover" {
                suppress = false
            } else if let botId, !botId.isEmpty, PushManager.shared.activeChatBotId?() == botId {
                suppress = true
            } else {
                suppress = false
            }
            completionHandler(suppress ? [] : [.banner, .sound, .list])
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let deepLink = resolveNotificationDeepLink(from: response.notification.request.content.userInfo)
        let finish: @MainActor () -> Void = {
            if let deepLink {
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

#elseif os(macOS)
import AppKit

@MainActor
@Observable
final class PushManager {
    static let shared = PushManager()

    var authStatus: UNAuthorizationStatus = .notDetermined
    var isAuthorized: Bool {
        authStatus == .authorized || authStatus == .provisional
    }
    var serverStatus = PushStatusInfo()
    var lastError = ""

    @ObservationIgnored private var deepLinkBuffer = DeepLinkBuffer()
    @ObservationIgnored var onDeepLink: ((URL) -> Void)? {
        didSet { deepLinkBuffer.registerHandler(onDeepLink) }
    }
    @ObservationIgnored var activeChatBotId: (() -> String?)?

    func deliverDeepLink(_ url: URL) {
        deepLinkBuffer.deliver(url)
    }

    private init() {
        Task { await refreshAuthorizationStatus() }
    }

    func refreshAuthorizationStatus() async {
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        authStatus = settings.authorizationStatus
    }

    func requestPermissionAndRegister() async {
        do {
            _ = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
            await refreshAuthorizationStatus()
        } catch {
            lastError = error.localizedDescription
        }
    }

    func configureConnection(base: String, token: String) {
        Task { await refreshAuthorizationStatus() }
    }

    func postLocalNotification(
        id: String,
        botId: String?,
        title: String,
        body: String,
        deepLink: String,
        subtitle: String? = nil,
        botName: String? = nil,
        botAvatar: String? = nil,
        botColor: String? = nil,
        botIndex: Int = -1,
        kind: String? = nil
    ) {
        guard authStatus == .authorized || authStatus == .provisional else { return }
        if kind != "takeover", NSApp.isActive, let botId, !botId.isEmpty, activeChatBotId?() == botId {
            return
        }
        let content = UNMutableNotificationContent()
        content.title = title
        if let subtitle, !subtitle.isEmpty {
            content.subtitle = subtitle
        }
        content.body = body
        content.sound = .default
        var userInfo: [String: Any] = ["deepLink": deepLink]
        if let botId, !botId.isEmpty { userInfo["botId"] = botId }
        if let kind, !kind.isEmpty { userInfo["kind"] = kind }
        content.userInfo = userInfo
        Task {
            let finalContent = await PebbleBotNotificationEnhancer.enhance(
                content: content,
                botId: botId,
                botName: botName,
                botAvatar: botAvatar,
                botColor: botColor,
                botIndex: botIndex
            )
            let req = UNNotificationRequest(identifier: id, content: finalContent, trigger: nil)
            try? await UNUserNotificationCenter.current().add(req)
        }
    }
}

final class MacAppDelegate: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    @MainActor var onReopenWindow: (() -> Void)?

    func applicationDidFinishLaunching(_ notification: Notification) {
        UNUserNotificationCenter.current().delegate = self
        Task { @MainActor in
            if let reg = RegressionLaunchConfig.fromProcessEnvironment() {
                let effectiveTheme = reg.initialRoute?.theme
                    ?? reg.theme
                    ?? normalizeThemePref(UserDefaults.standard.string(forKey: "bothub.theme"))
                PlatformAppearance.shared.apply(themePref: effectiveTheme)
                return
            }
            PlatformAppearance.shared.apply(themePref: normalizeThemePref(UserDefaults.standard.string(forKey: "bothub.theme")))
            DesktopHostManager.shared.startDaemonIfNeeded()
        }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag {
            Task { @MainActor in
                onReopenWindow?()
            }
        }
        return true
    }

    func applicationWillTerminate(_ notification: Notification) {
        Task { @MainActor in
            DesktopHostManager.shared.shutdown()
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        let userInfo = notification.request.content.userInfo
        let botId = userInfo["botId"] as? String
        let kind = userInfo["kind"] as? String
        let finish: @MainActor () -> Void = {
            let suppress: Bool
            if kind == "takeover" {
                suppress = false
            } else if NSApp.isActive, let botId, !botId.isEmpty, PushManager.shared.activeChatBotId?() == botId {
                suppress = true
            } else {
                suppress = false
            }
            completionHandler(suppress ? [] : [.banner, .sound, .list])
        }
        if Thread.isMainThread {
            MainActor.assumeIsolated { finish() }
        } else {
            DispatchQueue.main.async {
                MainActor.assumeIsolated { finish() }
            }
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let deepLink = resolveNotificationDeepLink(from: response.notification.request.content.userInfo)
        let finish: @MainActor () -> Void = {
            if let deepLink {
                NSApp.activate(ignoringOtherApps: true)
                self.onReopenWindow?()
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
