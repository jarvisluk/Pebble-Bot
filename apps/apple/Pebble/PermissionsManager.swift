import Foundation
import Network
import Observation
import UserNotifications
#if os(iOS)
import AVFoundation
#elseif os(macOS)
import AppKit
#endif

enum UnboxPermStatus: String, Equatable {
    case granted
    case denied
    case notDetermined
    case requested
    case unsupported
}

enum UnboxPermGroup: String, Equatable {
    case essentials
    case qrPairing
    case remoteDesktop
    case advanced
}

struct UnboxPermissionItem: Identifiable, Equatable {
    let id: String
    let group: UnboxPermGroup
    let titleKey: String
    let fallbackTitle: String
    let descKey: String
    let fallbackDesc: String
    var shortPurposeKey: String? = nil
    var status: UnboxPermStatus
    var canPrompt: Bool
    var canOpenSettings: Bool
    var optional: Bool = false
    var needsRestart: Bool = false
}

@MainActor @Observable
final class PermissionsManager {
    static let shared = PermissionsManager()

    private static let doneKey = "pebble.unboxPermsDone"
    private static let networkPrimedKey = "pebble.unboxNetworkPrimed"

    var requesting = false
    var unboxDone: Bool = UserDefaults.standard.bool(forKey: PermissionsManager.doneKey)
    @ObservationIgnored weak var fallbackHub: HubStore?
    @ObservationIgnored private var networkPrimed: Bool = UserDefaults.standard.bool(forKey: PermissionsManager.networkPrimedKey)

    private var localLoading = false
    private var localBusyItemId = ""
    private var localFeedback = ""

    #if os(macOS)
    let macCoordinator: PebbleDesktopPermissionsCoordinator
    private var macNotifItem: UnboxPermissionItem?
    @ObservationIgnored private var lastSilentFetch = false
    #else
    private var iosItems: [UnboxPermissionItem] = []
    @ObservationIgnored private var liveMonitorTask: Task<Void, Never>?
    @ObservationIgnored private var refreshInFlight = false
    @ObservationIgnored private var lastRefreshFinishedAt: Date = .distantPast
    #endif

    var items: [UnboxPermissionItem] {
        #if os(macOS)
        var out: [UnboxPermissionItem] = []
        if let notif = macNotifItem {
            out.append(notif)
        }
        out.append(contentsOf: macCoordinator.items.map(Self.mapCoordinatorItem))
        return out
        #else
        return iosItems
        #endif
    }

    var loading: Bool {
        #if os(macOS)
        return localLoading || macCoordinator.loading
        #else
        return localLoading
        #endif
    }

    var busyItemId: String {
        #if os(macOS)
        return localBusyItemId.isEmpty ? macCoordinator.busyItemId : localBusyItemId
        #else
        return localBusyItemId
        #endif
    }

    var feedback: String {
        #if os(macOS)
        return localFeedback.isEmpty ? macCoordinator.feedback : localFeedback
        #else
        return localFeedback
        #endif
    }

    var isTranslocatedOrDMG: Bool {
        #if os(macOS)
        return macCoordinator.isTranslocatedOrDMG
        #else
        return false
        #endif
    }

    var signatureChangedDetected: Bool {
        #if os(macOS)
        return macCoordinator.signatureChangedDetected
        #else
        return false
        #endif
    }

    var guidedAutoChain: Bool {
        #if os(macOS)
        return macCoordinator.guidedAutoChain
        #else
        return false
        #endif
    }

    var guidedActiveItemId: String {
        #if os(macOS)
        return macCoordinator.guidedActiveItemId
        #else
        return ""
        #endif
    }

    var grantSuccessSeq: Int {
        #if os(macOS)
        return macCoordinator.grantSuccessSeq
        #else
        return 0
        #endif
    }

    var attemptCounts: [String: Int] {
        #if os(macOS)
        return macCoordinator.attemptCounts
        #else
        return [:]
        #endif
    }

    var autoAdvanceOnGrantAll: Bool {
        #if os(macOS)
        return false
        #else
        return true
        #endif
    }

    var subtitleKey: String {
        #if os(macOS)
        return "ubPermSubMac"
        #else
        return "ubPermSubMobile"
        #endif
    }

    var essentialItems: [UnboxPermissionItem] { items.filter { $0.group == .essentials } }
    var qrItems: [UnboxPermissionItem] { items.filter { $0.group == .qrPairing } }
    var remoteDesktopItems: [UnboxPermissionItem] { items.filter { $0.group == .remoteDesktop } }
    var advancedItems: [UnboxPermissionItem] { items.filter { $0.group == .advanced } }
    var remoteDesktopGrantedCount: Int { remoteDesktopItems.filter { $0.status == .granted || $0.status == .requested }.count }
    var allRemoteDesktopGranted: Bool { !remoteDesktopItems.isEmpty && remoteDesktopGrantedCount == remoteDesktopItems.count }
    var hasPendingRemoteDesktop: Bool { remoteDesktopItems.contains { $0.status != .granted && $0.status != .requested } }
    var hasPromptableRemoteDesktop: Bool { remoteDesktopItems.contains { ($0.canPrompt || $0.canOpenSettings) && $0.status != .granted && $0.status != .requested } }
    var hasAnyNeedsRestart: Bool { items.contains { $0.needsRestart } }
    var coreItems: [UnboxPermissionItem] { let filtered = items.filter { !$0.optional }; return filtered.isEmpty ? items : filtered }
    var grantedCoreCount: Int { coreItems.filter { $0.status == .granted || $0.status == .requested }.count }
    var allCoreGranted: Bool { !coreItems.isEmpty && grantedCoreCount == coreItems.count }

    var hasUngrantedCore: Bool {
        #if os(macOS)
        return coreItems.contains { $0.status != .granted && $0.status != .requested }
        #else
        return coreItems.contains { $0.id != "network" && $0.status != .granted }
        #endif
    }

    var hasPromptableUngranted: Bool {
        items.contains { $0.canPrompt && $0.status != .granted && $0.status != .requested }
    }

    static func makeDragGuideStrings() -> PebblePermissionDragGuideStrings {
        PebblePermissionDragGuideStrings(
            titleFormat: L.t("permDragGuideTitle"),
            badge: L.t("permDragGuideBadge"),
            hint: L.t("permDragGuideHint"),
            granted: L.t("permDragGuideGranted"),
            needsRestart: L.t("permDragGuideNeedsRestart"),
            relaunchButton: L.t("permDragGuideRelaunchBtn"),
            resetButton: L.t("permDragGuideResetBtn"),
            revealButton: L.t("permDragGuideRevealBtn"),
            closeLabel: L.t("close"),
            permissionName: { id in
                let key = "deskPermName_\(id)"
                let localized = L.t(key)
                return localized == key ? id : localized
            }
        )
    }

    static func makeFeedbackStrings() -> PebbleDesktopPermissionFeedbackStrings {
        PebbleDesktopPermissionFeedbackStrings(
            resetAll: L.t("deskPermResetDone"),
            resetSingle: L.t("deskPermResetDone"),
            openedSettings: L.t("deskPermOpened"),
            prompted: L.t("deskPermPrompted"),
            serviceReloaded: L.t("deskPermApplied")
        )
    }

    private init() {
        #if os(macOS)
        var ownerRef: PermissionsManager?
        self.macCoordinator = PebbleDesktopPermissionsCoordinator(
            appName: "Pebble",
            defaultsPrefix: "pebble",
            dragGuideStrings: Self.makeDragGuideStrings(),
            feedbackStrings: Self.makeFeedbackStrings(),
            shouldAllowAutoReload: {
                guard let owner = ownerRef else { return false }
                return DesktopHostManager.shared.ready && (!owner.unboxDone || owner.macCoordinator.isAutoReloadBoostActive)
            }
        )
        ownerRef = self
        self.macCoordinator.configure(
            fetchPermissions: { [weak self] in
                guard let self else { return nil }
                guard let resp = await self.fetchMacHostPermissions(silent: self.lastSilentFetch) else { return nil }
                return Self.convertPermissionsResponse(resp)
            },
            requestPermission: { [weak self] permission, openSettings, reset in
                guard let self else { return nil }
                var hostReady = DesktopHostManager.shared.ready
                if !hostReady {
                    hostReady = await DesktopHostManager.shared.waitUntilReady(maxWaitMs: 2500)
                }
                let resp: DesktopPermissionRequestResp?
                if hostReady {
                    resp = await DesktopHostManager.shared.requestHostPermission(permission, openSettings: openSettings, reset: reset)
                } else if let hub = self.fallbackHub, hub.isConnected {
                    resp = try? await hub.requestDesktopPermission(target: "local", permission: permission, openSettings: openSettings, reset: reset)
                } else {
                    resp = nil
                }
                return resp.map(Self.convertRequestResult)
            },
            reloadDaemon: {
                await DesktopHostManager.shared.reloadDaemonForPermissions()
            },
            isLocalTarget: { true }
        )
        #endif
    }

    func canResetTCC(for item: UnboxPermissionItem) -> Bool {
        #if os(macOS)
        guard item.group == .remoteDesktop, item.status != .granted, item.status != .requested else { return false }
        return signatureChangedDetected || item.status == .denied || attemptCounts[item.id, default: 0] >= 1
        #else
        return false
        #endif
    }

    func hasAttempted(_ item: UnboxPermissionItem) -> Bool {
        attemptCounts[item.id, default: 0] >= 1
    }

    func showDragGuide(for permissionId: String) {
        #if os(macOS)
        guard PebblePermissionDragGuidePanel.supports(permissionId) else { return }
        let strings = Self.makeDragGuideStrings()
        PebblePermissionDragGuidePanel.shared.show(
            for: permissionId,
            strings: strings,
            statusProvider: { [weak self] id in
                guard let self, let item = self.items.first(where: { $0.id == id }) else { return nil }
                return PebblePermissionDragGuideStatus(
                    isGranted: item.status == .granted,
                    needsRestart: item.needsRestart,
                    displayName: strings.permissionName(id)
                )
            },
            onReset: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, let item = self.items.first(where: { $0.id == permissionId }) else { return }
                    await self.requestItem(item, openSettings: false, reset: true)
                }
            },
            onApplyRestart: { [weak self] in
                Task { @MainActor [weak self] in
                    await self?.applyPermissionsOrRelaunch()
                }
            }
        )
        #endif
    }

    func markUnboxDone() {
        stopGuidedRemoteAuth()
        PebblePermissionDragGuidePanel.shared.dismiss()
        unboxDone = true
        UserDefaults.standard.set(true, forKey: Self.doneKey)
    }

    private func markNetworkPrimed() {
        networkPrimed = true
        UserDefaults.standard.set(true, forKey: Self.networkPrimedKey)
    }

    func startLiveMonitor() {
        #if os(macOS)
        macCoordinator.startLiveMonitor()
        #else
        guard liveMonitorTask == nil else { return }
        liveMonitorTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(2_000))
                guard !Task.isCancelled, let self else { return }
                let shouldPoll = self.iosItems.isEmpty
                    || self.iosItems.contains(where: { !$0.optional && $0.status != .granted && $0.status != .requested })
                if shouldPoll && !self.requesting && self.busyItemId.isEmpty {
                    await self.refresh(silent: true)
                }
            }
        }
        #endif
    }

    func stopLiveMonitor() {
        #if os(macOS)
        macCoordinator.stopLiveMonitor()
        #else
        liveMonitorTask?.cancel()
        liveMonitorTask = nil
        #endif
    }

    func stopGuidedRemoteAuth() {
        #if os(macOS)
        macCoordinator.stopGuidedAuth()
        #endif
    }

    func refresh(silent: Bool = false, force: Bool = false) async {
        #if os(macOS)
        lastSilentFetch = silent
        async let pushRefresh: Void = PushManager.shared.refreshAuthorizationStatus()
        async let coordRefresh: Void = macCoordinator.refresh(silent: silent, force: force)
        _ = await (pushRefresh, coordRefresh)
        let notif = mapNotificationItem(PushManager.shared.authStatus)
        if macNotifItem != notif {
            macNotifItem = notif
        }
        #elseif os(iOS)
        guard !refreshInFlight else { return }
        if silent && !force && !iosItems.isEmpty && Date().timeIntervalSince(lastRefreshFinishedAt) < 0.12 { return }
        refreshInFlight = true
        let showSpinner = !silent || iosItems.isEmpty
        if showSpinner { localLoading = true }
        defer {
            if showSpinner { localLoading = false }
            refreshInFlight = false
            lastRefreshFinishedAt = Date()
        }
        await PushManager.shared.refreshAuthorizationStatus()
        let notifItem = mapNotificationItem(PushManager.shared.authStatus)
        let camAuth = AVCaptureDevice.authorizationStatus(for: .video)
        let camStatus: UnboxPermStatus = switch camAuth {
        case .authorized: .granted
        case .denied, .restricted: .denied
        default: .notDetermined
        }
        let camItem = UnboxPermissionItem(
            id: "camera",
            group: .qrPairing,
            titleKey: "ubPermCameraName",
            fallbackTitle: "Camera",
            descKey: "ubPermCameraDesc",
            fallbackDesc: "Scan pairing QR code.",
            status: camStatus,
            canPrompt: camAuth == .notDetermined,
            canOpenSettings: true,
            optional: true
        )
        let netItem = UnboxPermissionItem(
            id: "network",
            group: .essentials,
            titleKey: "ubPermNetworkName",
            fallbackTitle: "Wireless Data & Local Network",
            descKey: "ubPermNetworkDesc",
            fallbackDesc: "Connect to your host over LAN or Tailcat.",
            status: networkPrimed ? .requested : .notDetermined,
            canPrompt: !networkPrimed,
            canOpenSettings: true,
            optional: false
        )
        let built = [notifItem, netItem, camItem]
        if iosItems != built {
            iosItems = built
        }
        #endif
    }

    func requestAll() async {
        guard !requesting else { return }
        requesting = true
        localBusyItemId = "all"
        localFeedback = ""
        defer {
            requesting = false
            localBusyItemId = ""
        }
        #if os(macOS)
        await PushManager.shared.refreshAuthorizationStatus()
        if PushManager.shared.authStatus == .notDetermined {
            await PushManager.shared.requestPermissionAndRegister()
        }
        await primeLocalNetwork(duration: .milliseconds(600))
        await startGuidedRemoteAuth()
        #elseif os(iOS)
        await PushManager.shared.refreshAuthorizationStatus()
        if PushManager.shared.authStatus == .notDetermined {
            await PushManager.shared.requestPermissionAndRegister()
        }
        if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined {
            _ = await AVCaptureDevice.requestAccess(for: .video)
        }
        await primeWirelessData()
        await primeLocalNetwork(duration: .milliseconds(800))
        markNetworkPrimed()
        await refresh()
        #endif
    }

    func requestMobileUnboxIfNeeded() async {
        #if os(iOS)
        guard !unboxDone, !requesting else { return }
        requesting = true
        localBusyItemId = "all"
        defer {
            requesting = false
            localBusyItemId = ""
        }
        await PushManager.shared.refreshAuthorizationStatus()
        if PushManager.shared.authStatus == .notDetermined {
            await PushManager.shared.requestPermissionAndRegister()
        }
        if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined {
            _ = await AVCaptureDevice.requestAccess(for: .video)
        }
        await primeWirelessData()
        await primeLocalNetwork(duration: .milliseconds(800))
        markNetworkPrimed()
        markUnboxDone()
        await refresh()
        #endif
    }

    func startGuidedRemoteAuth() async {
        #if os(macOS)
        localFeedback = ""
        await macCoordinator.startGuidedAuth()
        #endif
    }

    func requestRemoteDesktopBundle() async {
        await startGuidedRemoteAuth()
    }

    func requestItem(_ item: UnboxPermissionItem, openSettings: Bool, reset: Bool = false) async {
        guard busyItemId.isEmpty else { return }
        if item.id == "notifications" {
            localBusyItemId = item.id
            localFeedback = ""
            defer { localBusyItemId = "" }
            if openSettings || item.status == .denied {
                if let url = platformNotificationSettingsURL {
                    openSystemSettingsURL(url)
                    localFeedback = L.t("deskPermOpened")
                }
            } else {
                await PushManager.shared.requestPermissionAndRegister()
                await refresh(silent: true)
            }
            return
        }
        #if os(iOS)
        localBusyItemId = item.id
        localFeedback = ""
        defer { localBusyItemId = "" }
        if item.id == "camera" {
            if openSettings || item.status == .denied {
                if let url = platformAppSettingsURL {
                    openSystemSettingsURL(url)
                    localFeedback = L.t("deskPermOpened")
                }
            } else {
                _ = await AVCaptureDevice.requestAccess(for: .video)
                await refresh(silent: true)
            }
            return
        }
        if item.id == "network" {
            if openSettings {
                if let url = platformAppSettingsURL {
                    openSystemSettingsURL(url)
                    localFeedback = L.t("deskPermOpened")
                }
            } else {
                await primeWirelessData()
                await primeLocalNetwork(duration: .milliseconds(800))
                markNetworkPrimed()
                await refresh(silent: true)
            }
            return
        }
        #elseif os(macOS)
        localFeedback = ""
        await macCoordinator.requestPermissionById(item.id, openSettings: openSettings, reset: reset)
        #endif
    }

    func resetAllRemoteDesktopTCC() async {
        #if os(macOS)
        localFeedback = ""
        await macCoordinator.resetAllTCC()
        #endif
    }

    func reloadServiceNow() async {
        #if os(macOS)
        localFeedback = ""
        await macCoordinator.reloadServiceNow()
        #endif
    }

    func applyPermissionsOrRelaunch() async {
        #if os(macOS)
        localFeedback = ""
        await macCoordinator.applyPermissionsOrRelaunch()
        #endif
    }

    #if os(macOS)
    private func fetchMacHostPermissions(silent: Bool) async -> DesktopPermissionsResp? {
        if DesktopHostManager.shared.ready {
            return await DesktopHostManager.shared.fetchHostPermissionsResponse()
        }
        if let hub = fallbackHub, hub.isConnected {
            return try? await hub.fetchDesktopPermissions("local")
        }
        if await DesktopHostManager.shared.waitUntilReady(maxWaitMs: silent ? 240 : 1400) {
            return await DesktopHostManager.shared.fetchHostPermissionsResponse()
        }
        return nil
    }

    private static func convertPermissionItem(_ hp: DesktopPermissionItem) -> PebbleDesktopPermissionItem {
        PebbleDesktopPermissionItem(
            id: hp.id,
            name: hp.name,
            description: hp.description,
            status: hp.status,
            canPrompt: hp.canPrompt,
            canOpenSettings: hp.canOpenSettings,
            needsRestart: hp.needsRestart
        )
    }

    private static func convertPermissionsResponse(_ resp: DesktopPermissionsResp) -> PebbleDesktopPermissionsResponse {
        PebbleDesktopPermissionsResponse(
            platform: resp.platform,
            bundlePath: resp.bundlePath,
            translocated: resp.translocated,
            needsRestart: resp.needsRestart,
            items: resp.items?.map(convertPermissionItem)
        )
    }

    private static func convertRequestResult(_ resp: DesktopPermissionRequestResp) -> PebbleDesktopPermissionRequestResult {
        PebbleDesktopPermissionRequestResult(
            ok: resp.ok,
            prompted: resp.prompted,
            openedSettings: resp.openedSettings,
            reset: resp.reset,
            needsRestart: resp.needsRestart,
            item: resp.item.map(convertPermissionItem),
            items: resp.items?.map(convertPermissionItem)
        )
    }

    private static func mapCoordinatorItem(_ hp: PebbleDesktopPermissionItem) -> UnboxPermissionItem {
        let isAdv = hp.isAdvanced
        let status: UnboxPermStatus = switch hp.permissionStatus {
        case .granted: .granted
        case .denied: .denied
        case .requested: .requested
        case .unsupported, .notRequired: .unsupported
        case .notDetermined: .notDetermined
        }
        return UnboxPermissionItem(
            id: hp.id,
            group: isAdv ? .advanced : .remoteDesktop,
            titleKey: "deskPermName_\(hp.id)",
            fallbackTitle: hp.name,
            descKey: "deskPermDesc_\(hp.id)",
            fallbackDesc: hp.description,
            shortPurposeKey: isAdv ? nil : "ubPermCap_\(hp.id)",
            status: status,
            canPrompt: hp.canPrompt ?? false,
            canOpenSettings: hp.canOpenSettings ?? true,
            optional: isAdv,
            needsRestart: hp.needsRestart == true
        )
    }
    #endif

    private func primeLocalNetwork(duration: Duration) async {
        let browser = NWBrowser(for: .bonjour(type: "_pebble._tcp", domain: nil), using: .tcp)
        browser.start(queue: DispatchQueue(label: "local.pebble.netprobe"))
        try? await Task.sleep(for: duration)
        browser.cancel()
    }

    private func primeWirelessData() async {
        guard let url = URL(string: "https://captive.apple.com/hotspot-detect.html") else { return }
        var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 2)
        req.httpMethod = "HEAD"
        _ = try? await URLSession.shared.data(for: req)
    }

    private func mapNotificationItem(_ auth: UNAuthorizationStatus) -> UnboxPermissionItem {
        let status: UnboxPermStatus = switch auth {
        case .authorized, .provisional, .ephemeral: .granted
        case .denied: .denied
        default: .notDetermined
        }
        return UnboxPermissionItem(
            id: "notifications",
            group: .essentials,
            titleKey: "ubPermNotifName",
            fallbackTitle: "Notifications",
            descKey: "ubPermNotifDesc",
            fallbackDesc: "Receive task completion and takeover alerts.",
            status: status,
            canPrompt: auth == .notDetermined,
            canOpenSettings: true,
            optional: false
        )
    }
}
