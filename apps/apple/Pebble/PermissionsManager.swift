import Foundation; import Network; import Observation; import UserNotifications
#if os(iOS)
import AVFoundation
#elseif os(macOS)
import AppKit; import ApplicationServices; import CoreGraphics; import Security
#endif
enum UnboxPermStatus: String, Equatable { case granted; case denied; case notDetermined; case requested; case unsupported }; enum UnboxPermGroup: String, Equatable { case essentials; case qrPairing; case remoteDesktop; case advanced }; struct UnboxPermissionItem: Identifiable, Equatable { let id: String; let group: UnboxPermGroup; let titleKey: String; let fallbackTitle: String; let descKey: String; let fallbackDesc: String; var shortPurposeKey: String? = nil; var status: UnboxPermStatus; var canPrompt: Bool; var canOpenSettings: Bool; var optional: Bool = false; var needsRestart: Bool = false }
@MainActor @Observable
final class PermissionsManager {
    static let shared = PermissionsManager(); private static let doneKey = "pebble.unboxPermsDone"; private static let networkPrimedKey = "pebble.unboxNetworkPrimed"; private static let signProfileKey = "pebble.lastCodeSignProfile"; private static let signChangedKey = "pebble.codeSignChangedPending"; var items: [UnboxPermissionItem] = []; var loading = false; var requesting = false; var busyItemId = ""; var feedback = ""; var unboxDone: Bool = UserDefaults.standard.bool(forKey: PermissionsManager.doneKey); var isTranslocatedOrDMG = false; var signatureChangedDetected = false; var guidedAutoChain = false; var guidedActiveItemId = ""; var grantSuccessSeq = 0; var attemptCounts: [String: Int] = [:]
    @ObservationIgnored weak var fallbackHub: HubStore?
    @ObservationIgnored private var networkPrimed: Bool = UserDefaults.standard.bool(forKey: PermissionsManager.networkPrimedKey)
    @ObservationIgnored private var followUpTask: Task<Void, Never>?
    @ObservationIgnored private var liveMonitorTask: Task<Void, Never>?
    @ObservationIgnored private var refreshInFlight = false; @ObservationIgnored private var advancingGuidedChain = false; @ObservationIgnored private var lastRefreshFinishedAt: Date = .distantPast; @ObservationIgnored private var lastAutoDaemonReloadAt: Date = .distantPast; @ObservationIgnored private var activeBoostUntil: Date = .distantPast
    #if os(macOS)
    @ObservationIgnored private var axDistributedObserver: NSObjectProtocol?
    #endif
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
    var essentialItems: [UnboxPermissionItem] { items.filter { $0.group == .essentials } }; var qrItems: [UnboxPermissionItem] { items.filter { $0.group == .qrPairing } }; var remoteDesktopItems: [UnboxPermissionItem] { items.filter { $0.group == .remoteDesktop } }; var advancedItems: [UnboxPermissionItem] { items.filter { $0.group == .advanced } }; var remoteDesktopGrantedCount: Int { remoteDesktopItems.filter { $0.status == .granted || $0.status == .requested }.count }; var allRemoteDesktopGranted: Bool { !remoteDesktopItems.isEmpty && remoteDesktopGrantedCount == remoteDesktopItems.count }; var hasPendingRemoteDesktop: Bool { remoteDesktopItems.contains { $0.status != .granted && $0.status != .requested } }; var hasPromptableRemoteDesktop: Bool { remoteDesktopItems.contains { ($0.canPrompt || $0.canOpenSettings) && $0.status != .granted && $0.status != .requested } }; var hasAnyNeedsRestart: Bool { items.contains { $0.needsRestart } }; var coreItems: [UnboxPermissionItem] { let filtered = items.filter { !$0.optional }; return filtered.isEmpty ? items : filtered }; var grantedCoreCount: Int { coreItems.filter { $0.status == .granted || $0.status == .requested }.count }; var allCoreGranted: Bool { !coreItems.isEmpty && grantedCoreCount == coreItems.count }
    var hasUngrantedCore: Bool {
        #if os(macOS)
        return coreItems.contains { $0.status != .granted && $0.status != .requested }
        #else
        return coreItems.contains { $0.id != "network" && $0.status != .granted }
        #endif
    }
    var hasPromptableUngranted: Bool { items.contains { $0.canPrompt && $0.status != .granted && $0.status != .requested } }
    private init() {
        #if os(macOS)
        let bundlePath = Bundle.main.bundleURL.path; isTranslocatedOrDMG = bundlePath.hasPrefix("/Volumes/") || bundlePath.contains("/AppTranslocation/")
        if UserDefaults.standard.bool(forKey: Self.signChangedKey) {
            signatureChangedDetected = true
        }
        let prevProfile = UserDefaults.standard.string(forKey: Self.signProfileKey) ?? ""
        Task.detached(priority: .utility) { [weak self] in
            let curProfile = Self.detectCurrentCodeSignProfile()
            guard !curProfile.isEmpty else { return }
            await MainActor.run { [weak self] in
                guard let self else { return }
                if !prevProfile.isEmpty && prevProfile != curProfile {
                    self.signatureChangedDetected = true
                    UserDefaults.standard.set(true, forKey: Self.signChangedKey)
                }
                UserDefaults.standard.set(curProfile, forKey: Self.signProfileKey)
            }
        }
        #endif
    }
    #if os(macOS)
    private nonisolated static func detectCurrentCodeSignProfile() -> String {
        var code: SecCode?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let selfCode = code else { return "" }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(selfCode, [], &staticCode) == errSecSuccess, let sc = staticCode else { return "" }
        var infoCF: CFDictionary?
        guard SecCodeCopySigningInformation(sc, SecCSFlags(rawValue: kSecCSSigningInformation), &infoCF) == errSecSuccess,
              let info = infoCF as? [String: Any] else { return "" }
        let team = (info[kSecCodeInfoTeamIdentifier as String] as? String) ?? ""
        if let certs = info[kSecCodeInfoCertificates as String] as? [SecCertificate], let leaf = certs.first {
            var cn: CFString?
            let summary = (SecCertificateCopyCommonName(leaf, &cn) == errSecSuccess ? (cn as String?) : nil) ?? (SecCertificateCopySubjectSummary(leaf) as String? ?? "")
            if summary.hasPrefix("Developer ID Application") { return "devid:\(team)" }
            if summary.hasPrefix("Apple Development") { return "appledev:\(team)" }
            if !summary.isEmpty { return "cert:\(summary):\(team)" }
        }
        return team.isEmpty ? "adhoc" : "team:\(team)"
    }
    #endif
    func canResetTCC(for item: UnboxPermissionItem) -> Bool {
        #if os(macOS)
        guard item.group == .remoteDesktop, item.status != .granted, item.status != .requested else { return false }
        return signatureChangedDetected || item.status == .denied || attemptCounts[item.id, default: 0] >= 1
        #else
        return false
        #endif
    }
    func hasAttempted(_ item: UnboxPermissionItem) -> Bool { attemptCounts[item.id, default: 0] >= 1 }; func markUnboxDone() { stopGuidedRemoteAuth(); PermissionDragGuidePanel.shared.dismiss(); unboxDone = true; UserDefaults.standard.set(true, forKey: Self.doneKey) }; private func markNetworkPrimed() { networkPrimed = true; UserDefaults.standard.set(true, forKey: Self.networkPrimedKey) }; func startLiveMonitor() {
        #if os(macOS)
        if axDistributedObserver == nil {
            axDistributedObserver = DistributedNotificationCenter.default().addObserver(
                forName: NSNotification.Name("com.apple.accessibility.api"),
                object: nil,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor [weak self] in
                    await self?.refresh(silent: true, force: true)
                }
            }
        }
        #endif
        guard liveMonitorTask == nil else { return }; liveMonitorTask = Task { [weak self] in while !Task.isCancelled { let fastPoll = self.map { Date() < $0.activeBoostUntil || $0.guidedAutoChain } ?? false; try? await Task.sleep(for: .milliseconds(fastPoll ? 900 : 2_000)); guard !Task.isCancelled, let self else { return }; let shouldPoll = Date() < self.activeBoostUntil || self.guidedAutoChain || self.items.isEmpty || self.items.contains(where: { !$0.optional && $0.status != .granted && $0.status != .requested }); if shouldPoll && !self.requesting && self.busyItemId.isEmpty { await self.refresh(silent: true) } } }
    }; func stopLiveMonitor() {
        liveMonitorTask?.cancel(); liveMonitorTask = nil; followUpTask?.cancel(); followUpTask = nil
        #if os(macOS)
        if let obs = axDistributedObserver {
            DistributedNotificationCenter.default().removeObserver(obs)
            axDistributedObserver = nil
        }
        #endif
    }; func stopGuidedRemoteAuth() { guidedAutoChain = false; guidedActiveItemId = "" }
    func refresh(silent: Bool = false, force: Bool = false) async {
        guard !refreshInFlight else { return }
        if silent && !force && !items.isEmpty && Date().timeIntervalSince(lastRefreshFinishedAt) < 0.12 { return }
        refreshInFlight = true; let showSpinner = !silent || items.isEmpty; if showSpinner { loading = true }; defer { if showSpinner { loading = false }; refreshInFlight = false; lastRefreshFinishedAt = Date() }; let prevStatuses = Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0.status) })
        #if os(macOS)
        async let pushRefresh: Void = PushManager.shared.refreshAuthorizationStatus()
        async let hostFetch: DesktopPermissionsResp? = fetchMacHostPermissions(silent: silent)
        let (_, hostResp) = await (pushRefresh, hostFetch)
        let notifItem = mapNotificationItem(PushManager.shared.authStatus)
        var built = [notifItem]; let mainBundleAXTrusted = AXIsProcessTrusted(); let mainBundleSRTrusted = CGPreflightScreenCaptureAccess(); var detectedDivergenceOrRestart = hostResp?.needsRestart == true; let bundlePath = Bundle.main.bundleURL.path; isTranslocatedOrDMG = (hostResp?.translocated == true) || bundlePath.hasPrefix("/Volumes/") || bundlePath.contains("/AppTranslocation/")
        for hp in (hostResp?.items ?? []) where hp.status != "unsupported" { let isAdv = hp.id == "full_disk_access"; var mappedStatus = mapHostStatus(hp.status); var itemNeedsRestart = hp.needsRestart == true; if hp.id == "accessibility" && mainBundleAXTrusted && mappedStatus != .granted { mappedStatus = .granted; itemNeedsRestart = true; detectedDivergenceOrRestart = true } else if hp.id == "screen_recording" && mainBundleSRTrusted && mappedStatus != .granted { mappedStatus = .granted; itemNeedsRestart = true; detectedDivergenceOrRestart = true }; built.append(UnboxPermissionItem(id: hp.id, group: isAdv ? .advanced : .remoteDesktop, titleKey: "deskPermName_\(hp.id)", fallbackTitle: hp.name, descKey: "deskPermDesc_\(hp.id)", fallbackDesc: hp.description, shortPurposeKey: isAdv ? nil : "ubPermCap_\(hp.id)", status: mappedStatus, canPrompt: hp.canPrompt ?? false, canOpenSettings: hp.canOpenSettings ?? true, optional: isAdv, needsRestart: itemNeedsRestart)) }; if items != built { items = built }; var newlyGrantedIds: Set<String> = []; for item in built where item.status == .granted { if let prev = prevStatuses[item.id], prev != .granted { newlyGrantedIds.insert(item.id) } }; if !newlyGrantedIds.isEmpty { grantSuccessSeq += 1; feedback = "" }
        if allRemoteDesktopGranted && signatureChangedDetected {
            signatureChangedDetected = false
            UserDefaults.standard.set(false, forKey: Self.signChangedKey)
        }
        let deferReloadForActiveChain = guidedAutoChain && hasPendingRemoteDesktop
        if detectedDivergenceOrRestart, !deferReloadForActiveChain, DesktopHostManager.shared.ready, (!unboxDone || Date() < activeBoostUntil), Date().timeIntervalSince(lastAutoDaemonReloadAt) > 4.0 { lastAutoDaemonReloadAt = Date(); if await DesktopHostManager.shared.reloadDaemonForPermissions(), let refreshed = await DesktopHostManager.shared.fetchHostPermissionsResponse() { let reloaded = [notifItem] + (refreshed.items ?? []).filter { $0.status != "unsupported" }.map { hp in let isAdv = hp.id == "full_disk_access"; return UnboxPermissionItem(id: hp.id, group: isAdv ? .advanced : .remoteDesktop, titleKey: "deskPermName_\(hp.id)", fallbackTitle: hp.name, descKey: "deskPermDesc_\(hp.id)", fallbackDesc: hp.description, shortPurposeKey: isAdv ? nil : "ubPermCap_\(hp.id)", status: mapHostStatus(hp.status), canPrompt: hp.canPrompt ?? false, canOpenSettings: hp.canOpenSettings ?? true, optional: isAdv, needsRestart: hp.needsRestart == true) }; if items != reloaded { items = reloaded } } }
        let shouldAdvanceGuided = guidedAutoChain
        refreshInFlight = false
        if showSpinner { loading = false }
        if shouldAdvanceGuided { await advanceGuidedChainIfNeeded() }
        #elseif os(iOS)
        await PushManager.shared.refreshAuthorizationStatus(); let notifItem = mapNotificationItem(PushManager.shared.authStatus)
        let camAuth = AVCaptureDevice.authorizationStatus(for: .video); let camStatus: UnboxPermStatus = switch camAuth { case .authorized: .granted; case .denied, .restricted: .denied; default: .notDetermined }; let camItem = UnboxPermissionItem(id: "camera", group: .qrPairing, titleKey: "ubPermCameraName", fallbackTitle: "Camera", descKey: "ubPermCameraDesc", fallbackDesc: "Scan pairing QR code.", status: camStatus, canPrompt: camAuth == .notDetermined, canOpenSettings: true, optional: true); let netItem = UnboxPermissionItem(id: "network", group: .essentials, titleKey: "ubPermNetworkName", fallbackTitle: "Wireless Data & Local Network", descKey: "ubPermNetworkDesc", fallbackDesc: "Connect to your host over LAN or Tailcat.", status: networkPrimed ? .requested : .notDetermined, canPrompt: !networkPrimed, canOpenSettings: true, optional: false); let built = [notifItem, netItem, camItem]; if items != built { items = built }
        #endif
    }
    func requestAll() async {
        guard !requesting else { return }; requesting = true; busyItemId = "all"; feedback = ""; defer { requesting = false; busyItemId = "" }
        #if os(macOS)
        await PushManager.shared.refreshAuthorizationStatus(); if PushManager.shared.authStatus == .notDetermined { await PushManager.shared.requestPermissionAndRegister() }; await primeLocalNetwork(duration: .milliseconds(600))
        await startGuidedRemoteAuth()
        #elseif os(iOS)
        await PushManager.shared.refreshAuthorizationStatus(); if PushManager.shared.authStatus == .notDetermined { await PushManager.shared.requestPermissionAndRegister() }; if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined { _ = await AVCaptureDevice.requestAccess(for: .video) }; await primeWirelessData(); await primeLocalNetwork(duration: .milliseconds(800)); markNetworkPrimed()
        await refresh()
        #endif
    }
    func requestMobileUnboxIfNeeded() async {
        #if os(iOS)
        guard !unboxDone, !requesting else { return }; requesting = true; busyItemId = "all"; defer { requesting = false; busyItemId = "" }; await PushManager.shared.refreshAuthorizationStatus(); if PushManager.shared.authStatus == .notDetermined { await PushManager.shared.requestPermissionAndRegister() }; if AVCaptureDevice.authorizationStatus(for: .video) == .notDetermined { _ = await AVCaptureDevice.requestAccess(for: .video) }; await primeWirelessData(); await primeLocalNetwork(duration: .milliseconds(800)); markNetworkPrimed(); markUnboxDone()
        await refresh()
        #endif
    }
    func startGuidedRemoteAuth() async {
        #if os(macOS)
        await refresh(silent: true); guard let firstPending = remoteDesktopItems.first(where: { $0.status != .granted && $0.status != .requested }) else { stopGuidedRemoteAuth(); return }; guidedAutoChain = true; guidedActiveItemId = firstPending.id; activeBoostUntil = Date().addingTimeInterval(60); let alreadyTried = hasAttempted(firstPending)
        await performMacPermissionRequest(itemId: firstPending.id, openSettings: alreadyTried, reset: false)
        #endif
    }
    func requestRemoteDesktopBundle() async { await startGuidedRemoteAuth() }
    func requestItem(_ item: UnboxPermissionItem, openSettings: Bool, reset: Bool = false) async {
        guard busyItemId.isEmpty else { return }; busyItemId = item.id; feedback = ""; activeBoostUntil = Date().addingTimeInterval(60); defer { busyItemId = "" }; if item.id == "notifications" { if openSettings || item.status == .denied { if let url = platformNotificationSettingsURL { openSystemSettingsURL(url); feedback = L.t("deskPermOpened") } } else { await PushManager.shared.requestPermissionAndRegister(); await refresh(silent: true) }; return }
        #if os(iOS)
        if item.id == "camera" { if openSettings || item.status == .denied { if let url = platformAppSettingsURL { openSystemSettingsURL(url); feedback = L.t("deskPermOpened") } } else { _ = await AVCaptureDevice.requestAccess(for: .video); await refresh(silent: true) }; return }; if item.id == "network" { if openSettings { if let url = platformAppSettingsURL { openSystemSettingsURL(url); feedback = L.t("deskPermOpened") } } else { await primeWirelessData(); await primeLocalNetwork(duration: .milliseconds(800)); markNetworkPrimed(); await refresh(silent: true) }; return }
        #endif
        #if os(macOS)
        await performMacPermissionRequest(itemId: item.id, openSettings: openSettings, reset: reset)
        #endif
    }
    func resetAllRemoteDesktopTCC() async {
        #if os(macOS)
        guard busyItemId.isEmpty else { return }
        busyItemId = "reset_all"; feedback = ""; activeBoostUntil = Date().addingTimeInterval(60)
        defer { busyItemId = "" }
        if DesktopHostManager.shared.ready {
            _ = await DesktopHostManager.shared.requestHostPermission("all", openSettings: false, reset: true)
        } else if let hub = fallbackHub, hub.isConnected {
            _ = try? await hub.requestDesktopPermission(target: "local", permission: "all", openSettings: false, reset: true)
        }
        signatureChangedDetected = false
        UserDefaults.standard.set(false, forKey: Self.signChangedKey)
        feedback = L.t("deskPermResetDone")
        await refresh(silent: true)
        if let firstPending = remoteDesktopItems.first(where: { $0.status != .granted && $0.status != .requested && PermissionDragGuidePanel.supports($0.id) }) {
            await performMacPermissionRequest(itemId: firstPending.id, openSettings: true, reset: false)
        }
        #endif
    }
    func reloadServiceNow() async {
        #if os(macOS)
        guard busyItemId.isEmpty else { return }; busyItemId = "reload"; defer { busyItemId = "" }; if await DesktopHostManager.shared.reloadDaemonForPermissions() { await refresh(silent: true); feedback = L.t("deskPermApplied") }
        #endif
    }
    func applyPermissionsOrRelaunch() async {
        #if os(macOS)
        await reloadServiceNow()
        if !hasAnyNeedsRestart {
            PermissionDragGuidePanel.shared.dismiss()
            return
        }
        let appURL = Bundle.main.bundleURL
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: "/bin/sh")
        proc.arguments = ["-c", "sleep 0.6; /usr/bin/open -n \"\(appURL.path)\""]
        try? proc.run()
        NSApp.terminate(nil)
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
    private func performMacPermissionRequest(itemId: String, openSettings: Bool, reset: Bool) async {
        if reset { attemptCounts[itemId] = 1 } else { attemptCounts[itemId, default: 0] += 1 }
        var res: DesktopPermissionRequestResp? = nil
        var hostReady = DesktopHostManager.shared.ready
        if !hostReady {
            hostReady = await DesktopHostManager.shared.waitUntilReady(maxWaitMs: 2500)
        }
        if hostReady {
            res = await DesktopHostManager.shared.requestHostPermission(itemId, openSettings: openSettings, reset: reset)
        } else if let hub = fallbackHub, hub.isConnected {
            res = try? await hub.requestDesktopPermission(target: "local", permission: itemId, openSettings: openSettings, reset: reset)
        }
        if let res {
            if reset { feedback = L.t("deskPermResetDone") }
            else if res.openedSettings == true { feedback = L.t("deskPermOpened") }
            else if res.prompted == true { feedback = L.t("deskPermPrompted") }
        }
        if PermissionDragGuidePanel.supports(itemId) {
            PermissionDragGuidePanel.shared.show(for: itemId)
        }
        await refresh(silent: true)
        scheduleFollowUpRefreshBurst()
    }
    private func advanceGuidedChainIfNeeded() async { guard guidedAutoChain, !advancingGuidedChain else { return }; advancingGuidedChain = true; defer { advancingGuidedChain = false }; let pending = remoteDesktopItems.filter { $0.status != .granted && $0.status != .requested }; guard let next = pending.first else { stopGuidedRemoteAuth(); feedback = ""; return }; if guidedActiveItemId != next.id { guidedActiveItemId = next.id; activeBoostUntil = Date().addingTimeInterval(60); let alreadyTried = hasAttempted(next); await performMacPermissionRequest(itemId: next.id, openSettings: alreadyTried, reset: false) } }
    #endif
    private func scheduleFollowUpRefreshBurst() { followUpTask?.cancel(); followUpTask = Task { [weak self] in for delayMs in [600, 1200, 2200, 3800] { try? await Task.sleep(for: .milliseconds(delayMs)); guard !Task.isCancelled, let self else { return }; await self.refresh(silent: true); if self.allRemoteDesktopGranted { break } } } }; private func primeLocalNetwork(duration: Duration) async { let browser = NWBrowser(for: .bonjour(type: "_pebble._tcp", domain: nil), using: .tcp); browser.start(queue: DispatchQueue(label: "local.pebble.netprobe")); try? await Task.sleep(for: duration); browser.cancel() }; private func primeWirelessData() async { guard let url = URL(string: "https://captive.apple.com/hotspot-detect.html") else { return }; var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 2); req.httpMethod = "HEAD"; _ = try? await URLSession.shared.data(for: req) }
    private func mapNotificationItem(_ auth: UNAuthorizationStatus) -> UnboxPermissionItem { let status: UnboxPermStatus = switch auth { case .authorized, .provisional, .ephemeral: .granted; case .denied: .denied; default: .notDetermined }; return UnboxPermissionItem(id: "notifications", group: .essentials, titleKey: "ubPermNotifName", fallbackTitle: "Notifications", descKey: "ubPermNotifDesc", fallbackDesc: "Receive task completion and takeover alerts.", status: status, canPrompt: auth == .notDetermined, canOpenSettings: true, optional: false) }; private func mapHostStatus(_ raw: String) -> UnboxPermStatus { switch raw { case "granted": return .granted; case "denied": return .denied; case "unsupported": return .unsupported; default: return .notDetermined } }
}
