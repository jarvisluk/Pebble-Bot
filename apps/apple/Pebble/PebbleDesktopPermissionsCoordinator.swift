// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleDesktopPermissionsCoordinator.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
import Observation
#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Security
#endif

/// Localizable status feedback strings emitted by `PebbleDesktopPermissionsCoordinator`.
public struct PebbleDesktopPermissionFeedbackStrings: Sendable {
    public var resetAll: String
    public var resetSingle: String
    public var openedSettings: String
    public var prompted: String
    public var serviceReloaded: String

    public init(
        resetAll: String = "Permission records reset. Re-enable in the prompt or System Settings.",
        resetSingle: String = "Permission record reset. Re-enable in the prompt or System Settings.",
        openedSettings: String = "Opened System Settings privacy pane.",
        prompted: String = "Permission prompt triggered. If no dialog appears, enable it in System Settings.",
        serviceReloaded: String = "Background service reloaded and permission applied."
    ) {
        self.resetAll = resetAll
        self.resetSingle = resetSingle
        self.openedSettings = openedSettings
        self.prompted = prompted
        self.serviceReloaded = serviceReloaded
    }

    /// Canonical i18n keys matching the shared Pebble ecosystem catalog.
    public enum I18nKeys {
        public static let resetAll = "deskPermResetDone"
        public static let resetSingle = "deskPermResetDone"
        public static let openedSettings = "deskPermOpened"
        public static let prompted = "deskPermPrompted"
        public static let serviceReloaded = "deskPermApplied"
    }

    public static let `default` = PebbleDesktopPermissionFeedbackStrings()

    /// Builds localized feedback strings from a `(key, defaultValue)` lookup closure.
    public static func localized(_ localize: (String, String) -> String) -> PebbleDesktopPermissionFeedbackStrings {
        let fallback = Self.default
        return PebbleDesktopPermissionFeedbackStrings(
            resetAll: localize(I18nKeys.resetAll, fallback.resetAll),
            resetSingle: localize(I18nKeys.resetSingle, fallback.resetSingle),
            openedSettings: localize(I18nKeys.openedSettings, fallback.openedSettings),
            prompted: localize(I18nKeys.prompted, fallback.prompted),
            serviceReloaded: localize(I18nKeys.serviceReloaded, fallback.serviceReloaded)
        )
    }
}

/// Shared macOS desktop permissions coordinator matching Pebble's full TCC flow:
/// - Queries full /api/desktop/permissions (screen_recording, accessibility, input_monitoring, automation, full_disk_access)
/// - Detects code-signing profile changes & App Translocation / DMG execution
/// - Monitors com.apple.accessibility.api + adaptive polling + follow-up refresh bursts
/// - Detects main-bundle vs sidecar daemon TCC divergence and supports daemon hot-reload / app relaunch
/// - Drives guided auto-chain authorization & the floating PebblePermissionDragGuidePanel docked beside System Settings
@MainActor @Observable
public final class PebbleDesktopPermissionsCoordinator {
    public var items: [PebbleDesktopPermissionItem] = []
    public var loading: Bool = false
    public var requesting: Bool = false
    public var busyItemId: String = ""
    public var feedback: String = ""
    public var lastError: String? = nil
    public var isTranslocatedOrDMG: Bool = false
    public var signatureChangedDetected: Bool = false
    public var guidedAutoChain: Bool = false
    public var guidedActiveItemId: String = ""
    public var grantSuccessSeq: Int = 0
    public var attemptCounts: [String: Int] = [:]
    public private(set) var targetBundlePath: String = ""

    @ObservationIgnored private let appName: String
    @ObservationIgnored private let signProfileKey: String
    @ObservationIgnored private let signChangedKey: String
    @ObservationIgnored private let userDefaults: UserDefaults
    @ObservationIgnored private let dragGuideStrings: PebblePermissionDragGuideStrings
    @ObservationIgnored private let feedbackStrings: PebbleDesktopPermissionFeedbackStrings
    @ObservationIgnored private let shouldAllowAutoReloadFn: (@MainActor () -> Bool)?
    @ObservationIgnored private var fetchPermissionsFn: (@MainActor () async throws -> PebbleDesktopPermissionsResponse?)?
    @ObservationIgnored private var requestPermissionFn: (@MainActor (_ permission: String, _ openSettings: Bool, _ reset: Bool) async throws -> PebbleDesktopPermissionRequestResult?)?
    @ObservationIgnored private var reloadDaemonFn: (@MainActor () async -> Bool)?
    @ObservationIgnored private var isLocalTargetFn: @MainActor () -> Bool = { true }
    @ObservationIgnored private var followUpTask: Task<Void, Never>?
    @ObservationIgnored private var liveMonitorTask: Task<Void, Never>?
    @ObservationIgnored private var refreshInFlight: Bool = false
    @ObservationIgnored private var advancingGuidedChain: Bool = false
    @ObservationIgnored private var lastRefreshFinishedAt: Date = .distantPast
    @ObservationIgnored private var lastAutoDaemonReloadAt: Date = .distantPast
    @ObservationIgnored private var autoReloadAttemptedKey: String = ""
    @ObservationIgnored private var activeBoostUntil: Date = .distantPast
    @ObservationIgnored var localBundleTrustOverride: (@MainActor () -> (axTrusted: Bool, srTrusted: Bool, bundlePath: String))? = nil
    #if os(macOS)
    @ObservationIgnored private var axDistributedObserver: NSObjectProtocol?
    #endif

    public var remoteDesktopItems: [PebbleDesktopPermissionItem] {
        items.filter { !$0.isAdvanced }
    }

    public var advancedItems: [PebbleDesktopPermissionItem] {
        items.filter { $0.isAdvanced }
    }

    public var remoteDesktopGrantedCount: Int {
        remoteDesktopItems.filter { $0.isResolved }.count
    }

    public var allRemoteDesktopGranted: Bool {
        !remoteDesktopItems.isEmpty && remoteDesktopGrantedCount == remoteDesktopItems.count
    }

    public var hasPendingRemoteDesktop: Bool {
        remoteDesktopItems.contains { !$0.isResolved }
    }

    public var hasPromptableRemoteDesktop: Bool {
        remoteDesktopItems.contains { (($0.canPrompt ?? false) || ($0.canOpenSettings ?? true)) && !$0.isResolved }
    }

    public var hasAnyNeedsRestart: Bool {
        items.contains { $0.needsRestart == true }
    }

    public var hasMissingCorePermissions: Bool {
        items.contains { ($0.id == "screen_recording" || $0.id == "accessibility") && !$0.isResolved }
    }

    public var isAutoReloadBoostActive: Bool {
        Date() < activeBoostUntil
    }

    public init(
        appName: String = "Pebble",
        defaultsPrefix: String = "pebble.desktopPerms",
        userDefaults: UserDefaults = .standard,
        dragGuideStrings: PebblePermissionDragGuideStrings? = nil,
        feedbackStrings: PebbleDesktopPermissionFeedbackStrings = .default,
        shouldAllowAutoReload: (@MainActor () -> Bool)? = nil
    ) {
        self.appName = appName
        self.signProfileKey = "\(defaultsPrefix).lastCodeSignProfile"
        self.signChangedKey = "\(defaultsPrefix).codeSignChangedPending"
        self.userDefaults = userDefaults
        self.dragGuideStrings = dragGuideStrings ?? .default(appName: appName)
        self.feedbackStrings = feedbackStrings
        self.shouldAllowAutoReloadFn = shouldAllowAutoReload

        #if os(macOS)
        let bundlePath = Bundle.main.bundleURL.path
        self.isTranslocatedOrDMG = bundlePath.hasPrefix("/Volumes/") || bundlePath.contains("/AppTranslocation/")
        if self.userDefaults.bool(forKey: self.signChangedKey) {
            self.signatureChangedDetected = true
        }
        let prevProfile = self.userDefaults.string(forKey: self.signProfileKey) ?? ""
        let profileKey = self.signProfileKey
        let changedKey = self.signChangedKey
        Task.detached(priority: .utility) { [weak self] in
            let curProfile = Self.detectCurrentCodeSignProfile()
            guard !curProfile.isEmpty else { return }
            await MainActor.run { [weak self] in
                guard let self else { return }
                if !prevProfile.isEmpty && prevProfile != curProfile {
                    self.signatureChangedDetected = true
                    self.userDefaults.set(true, forKey: changedKey)
                }
                self.userDefaults.set(curProfile, forKey: profileKey)
            }
        }
        #endif
    }

    public func configure(
        fetchPermissions: @escaping @MainActor () async throws -> PebbleDesktopPermissionsResponse?,
        requestPermission: @escaping @MainActor (_ permission: String, _ openSettings: Bool, _ reset: Bool) async throws -> PebbleDesktopPermissionRequestResult?,
        reloadDaemon: (@MainActor () async -> Bool)? = nil,
        isLocalTarget: @escaping @MainActor () -> Bool = { true }
    ) {
        self.fetchPermissionsFn = fetchPermissions
        self.requestPermissionFn = requestPermission
        self.reloadDaemonFn = reloadDaemon
        self.isLocalTargetFn = isLocalTarget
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
            let summary = (SecCertificateCopyCommonName(leaf, &cn) == errSecSuccess ? (cn as String?) : nil)
                ?? (SecCertificateCopySubjectSummary(leaf) as String? ?? "")
            if summary.hasPrefix("Developer ID Application") { return "devid:\(team)" }
            if summary.hasPrefix("Apple Development") { return "appledev:\(team)" }
            if !summary.isEmpty { return "cert:\(summary):\(team)" }
        }
        return team.isEmpty ? "adhoc" : "team:\(team)"
    }
    #endif

    public func canResetTCC(for item: PebbleDesktopPermissionItem) -> Bool {
        guard !item.isAdvanced, !item.isResolved else { return false }
        return signatureChangedDetected || item.permissionStatus == .denied || attemptCounts[item.id, default: 0] >= 1
    }

    public func hasAttempted(_ item: PebbleDesktopPermissionItem) -> Bool {
        attemptCounts[item.id, default: 0] >= 1
    }

    public var resolvedTargetBundleURL: URL {
        let trimmed = targetBundlePath.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty, FileManager.default.fileExists(atPath: trimmed) {
            return URL(fileURLWithPath: trimmed)
        }
        return Bundle.main.bundleURL
    }

    func effectiveDragGuideStrings(for targetURL: URL) -> PebblePermissionDragGuideStrings {
        let currentBundlePath = localBundleTrustOverride?().bundlePath ?? Bundle.main.bundleURL.path
        guard !Self.isSameAppBundle(hostBundlePath: targetURL.path, currentBundlePath: currentBundlePath),
              let targetAppName = PebblePermissionDragGuidePanel.bundleDisplayName(for: targetURL) else {
            return dragGuideStrings
        }
        return dragGuideStrings.replacingAppName(from: appName, to: targetAppName)
    }

    public func revealRunningAppInFinder() {
        PebblePermissionDragGuidePanel.revealAppInFinder(bundleURL: resolvedTargetBundleURL)
    }

    public func startLiveMonitor() {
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
        guard liveMonitorTask == nil else { return }
        liveMonitorTask = Task { [weak self] in
            while !Task.isCancelled {
                let fastPoll = self.map { Date() < $0.activeBoostUntil || $0.guidedAutoChain } ?? false
                try? await Task.sleep(for: .milliseconds(fastPoll ? 900 : 2_000))
                guard !Task.isCancelled, let self else { return }
                let shouldPoll = Date() < self.activeBoostUntil
                    || self.guidedAutoChain
                    || self.items.isEmpty
                    || self.items.contains(where: { !$0.isAdvanced && !$0.isResolved })
                if shouldPoll && !self.requesting && self.busyItemId.isEmpty {
                    await self.refresh(silent: true)
                }
            }
        }
    }

    public func stopLiveMonitor() {
        liveMonitorTask?.cancel()
        liveMonitorTask = nil
        followUpTask?.cancel()
        followUpTask = nil
        #if os(macOS)
        if let obs = axDistributedObserver {
            DistributedNotificationCenter.default().removeObserver(obs)
            axDistributedObserver = nil
        }
        #endif
    }

    public func stopGuidedAuth() {
        guidedAutoChain = false
        guidedActiveItemId = ""
    }

    public func dismissDragGuide() {
        PebblePermissionDragGuidePanel.shared.dismiss()
    }

    nonisolated static func isSameAppBundle(hostBundlePath: String?, currentBundlePath: String) -> Bool {
        let hostTrimmed = (hostBundlePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !hostTrimmed.isEmpty else { return true }
        let curTrimmed = currentBundlePath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !curTrimmed.isEmpty else { return true }
        let hostNorm = URL(fileURLWithPath: hostTrimmed).standardizedFileURL.path
        let curNorm = URL(fileURLWithPath: curTrimmed).standardizedFileURL.path
        return hostNorm == curNorm
    }

    public func refresh(silent: Bool = false, force: Bool = false) async {
        guard !refreshInFlight else { return }
        if silent && !force && !items.isEmpty && Date().timeIntervalSince(lastRefreshFinishedAt) < 0.12 {
            return
        }
        guard let fetchPermissionsFn else { return }

        refreshInFlight = true
        let showSpinner = !silent || items.isEmpty
        if showSpinner { loading = true }
        defer {
            if showSpinner { loading = false }
            refreshInFlight = false
            lastRefreshFinishedAt = Date()
        }

        let prevStatuses = Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0.permissionStatus) })
        let hostResp: PebbleDesktopPermissionsResponse?
        do {
            hostResp = try await fetchPermissionsFn()
            if !silent { lastError = nil }
        } catch {
            if !silent {
                lastError = error.localizedDescription
            }
            return
        }

        let localTarget = isLocalTargetFn()
        targetBundlePath = (hostResp?.bundlePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        var detectedDivergenceOrRestart = hostResp?.needsRestart == true
        let mainBundleAXTrusted: Bool
        let mainBundleSRTrusted: Bool
        let bundlePath: String
        if let override = localBundleTrustOverride {
            let probe = override()
            mainBundleAXTrusted = localTarget ? probe.axTrusted : false
            mainBundleSRTrusted = localTarget ? probe.srTrusted : false
            bundlePath = probe.bundlePath
        } else {
            #if os(macOS)
            mainBundleAXTrusted = localTarget ? AXIsProcessTrusted() : false
            mainBundleSRTrusted = localTarget ? CGPreflightScreenCaptureAccess() : false
            bundlePath = Bundle.main.bundleURL.path
            #else
            mainBundleAXTrusted = false
            mainBundleSRTrusted = false
            bundlePath = ""
            #endif
        }
        isTranslocatedOrDMG = (hostResp?.translocated == true)
            || (localTarget && (bundlePath.hasPrefix("/Volumes/") || bundlePath.contains("/AppTranslocation/")))
        let matchesCurrentBundle = Self.isSameAppBundle(hostBundlePath: hostResp?.bundlePath, currentBundlePath: bundlePath)

        var built: [PebbleDesktopPermissionItem] = []
        var divergentIds: [String] = []
        for var hp in (hostResp?.items ?? []) where !hp.isNotRequired {
            var itemNeedsRestart = hp.needsRestart == true
            if localTarget && matchesCurrentBundle {
                if hp.id == "accessibility" && mainBundleAXTrusted && !hp.isGranted {
                    hp.status = "granted"
                    itemNeedsRestart = true
                    detectedDivergenceOrRestart = true
                } else if hp.id == "screen_recording" && mainBundleSRTrusted && !hp.isGranted {
                    hp.status = "granted"
                    itemNeedsRestart = true
                    detectedDivergenceOrRestart = true
                }
            }
            if itemNeedsRestart {
                divergentIds.append(hp.id)
            }
            hp.needsRestart = itemNeedsRestart
            built.append(hp)
        }

        if items != built {
            items = built
        }

        var newlyGrantedIds: Set<String> = []
        for item in built where item.isGranted {
            if let prev = prevStatuses[item.id], prev != .granted {
                newlyGrantedIds.insert(item.id)
            }
        }
        if !newlyGrantedIds.isEmpty {
            grantSuccessSeq += 1
            feedback = ""
        }
        if allRemoteDesktopGranted && signatureChangedDetected {
            signatureChangedDetected = false
            userDefaults.set(false, forKey: signChangedKey)
        }

        PebblePermissionDragGuidePanel.shared.refreshContent()

        let divergenceKey: String
        if detectedDivergenceOrRestart {
            divergenceKey = divergentIds.isEmpty ? "host" : divergentIds.sorted().joined(separator: ",")
        } else {
            divergenceKey = ""
            autoReloadAttemptedKey = ""
        }

        let allowAutoReload = shouldAllowAutoReloadFn?() ?? (Date() < activeBoostUntil)
        let deferReloadForActiveChain = guidedAutoChain && hasPendingRemoteDesktop
        if localTarget,
           matchesCurrentBundle,
           detectedDivergenceOrRestart,
           !divergenceKey.isEmpty,
           autoReloadAttemptedKey != divergenceKey,
           !deferReloadForActiveChain,
           let reloadDaemonFn,
           allowAutoReload,
           Date().timeIntervalSince(lastAutoDaemonReloadAt) > 4.0 {
            autoReloadAttemptedKey = divergenceKey
            lastAutoDaemonReloadAt = Date()
            if await reloadDaemonFn(), let refreshed = try? await fetchPermissionsFn() {
                let reloaded = (refreshed.items ?? []).filter { !$0.isNotRequired }
                if items != reloaded {
                    items = reloaded
                }
                PebblePermissionDragGuidePanel.shared.refreshContent()
            }
        }

        let shouldAdvanceGuided = guidedAutoChain
        refreshInFlight = false
        if showSpinner { loading = false }
        if shouldAdvanceGuided {
            await advanceGuidedChainIfNeeded()
        }
    }

    public func startGuidedAuth() async {
        await refresh(silent: true, force: true)
        guard let firstPending = remoteDesktopItems.first(where: { !$0.isResolved }) else {
            stopGuidedAuth()
            return
        }
        guidedAutoChain = true
        guidedActiveItemId = firstPending.id
        autoReloadAttemptedKey = ""
        activeBoostUntil = Date().addingTimeInterval(60)
        let alreadyTried = hasAttempted(firstPending)
        await performPermissionRequest(itemId: firstPending.id, openSettings: alreadyTried, reset: false)
    }

    public func requestItem(_ item: PebbleDesktopPermissionItem, openSettings: Bool, reset: Bool = false) async {
        await requestPermissionById(item.id, openSettings: openSettings, reset: reset)
    }

    public func requestPermissionById(_ id: String, openSettings: Bool, reset: Bool = false) async {
        guard busyItemId.isEmpty else { return }
        busyItemId = id
        feedback = ""
        lastError = nil
        autoReloadAttemptedKey = ""
        activeBoostUntil = Date().addingTimeInterval(60)
        defer { busyItemId = "" }
        await performPermissionRequest(itemId: id, openSettings: openSettings, reset: reset)
    }

    public func resetAllTCC() async {
        guard busyItemId.isEmpty else { return }
        busyItemId = "reset_all"
        feedback = ""
        lastError = nil
        autoReloadAttemptedKey = ""
        activeBoostUntil = Date().addingTimeInterval(60)
        defer { busyItemId = "" }

        if let requestPermissionFn {
            do {
                let res = try await requestPermissionFn("all", false, true)
                if let nextItems = res?.items {
                    items = nextItems.filter { !$0.isNotRequired }
                }
            } catch {
                lastError = error.localizedDescription
            }
        }
        signatureChangedDetected = false
        userDefaults.set(false, forKey: signChangedKey)
        feedback = feedbackStrings.resetAll
        await refresh(silent: true, force: true)

        if isLocalTargetFn(),
           let firstPending = remoteDesktopItems.first(where: { !$0.isResolved && PebblePermissionDragGuidePanel.supports($0.id) }) {
            await performPermissionRequest(itemId: firstPending.id, openSettings: true, reset: false)
        }
    }

    public func reloadServiceNow() async {
        guard busyItemId.isEmpty, let reloadDaemonFn else { return }
        busyItemId = "reload"
        lastError = nil
        autoReloadAttemptedKey = ""
        defer { busyItemId = "" }
        if await reloadDaemonFn() {
            await refresh(silent: true, force: true)
            feedback = feedbackStrings.serviceReloaded
        }
    }

    public func applyPermissionsOrRelaunch() async {
        await reloadServiceNow()
        if !hasAnyNeedsRestart {
            PebblePermissionDragGuidePanel.shared.dismiss()
            return
        }
        #if os(macOS)
        let currentBundlePath = localBundleTrustOverride?().bundlePath ?? Bundle.main.bundleURL.path
        guard Self.isSameAppBundle(hostBundlePath: targetBundlePath, currentBundlePath: currentBundlePath) else {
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

    private func performPermissionRequest(itemId: String, openSettings: Bool, reset: Bool) async {
        if reset {
            attemptCounts[itemId] = 1
        } else {
            attemptCounts[itemId, default: 0] += 1
        }

        if let requestPermissionFn {
            do {
                let res = try await requestPermissionFn(itemId, openSettings, reset)
                if let nextItems = res?.items {
                    items = nextItems.filter { !$0.isNotRequired }
                }
                if reset {
                    feedback = feedbackStrings.resetSingle
                } else if res?.openedSettings == true {
                    feedback = feedbackStrings.openedSettings
                } else if res?.prompted == true {
                    feedback = feedbackStrings.prompted
                }
            } catch {
                lastError = error.localizedDescription
            }
        }

        if isLocalTargetFn(), PebblePermissionDragGuidePanel.supports(itemId) {
            let targetURL = resolvedTargetBundleURL
            PebblePermissionDragGuidePanel.shared.show(
                for: itemId,
                strings: effectiveDragGuideStrings(for: targetURL),
                targetBundleURL: targetURL,
                statusProvider: { [weak self] id in
                    guard let self, let item = self.items.first(where: { $0.id == id }) else { return nil }
                    return PebblePermissionDragGuideStatus(
                        isGranted: item.isGranted,
                        needsRestart: item.needsRestart == true,
                        displayName: self.dragGuideStrings.permissionName(id)
                    )
                },
                onReset: { [weak self] in
                    Task { @MainActor [weak self] in
                        await self?.requestPermissionById(itemId, openSettings: false, reset: true)
                    }
                },
                onApplyRestart: { [weak self] in
                    Task { @MainActor [weak self] in
                        await self?.applyPermissionsOrRelaunch()
                    }
                }
            )
        }

        await refresh(silent: true, force: true)
        scheduleFollowUpRefreshBurst()
    }

    private func advanceGuidedChainIfNeeded() async {
        guard guidedAutoChain, !advancingGuidedChain else { return }
        advancingGuidedChain = true
        defer { advancingGuidedChain = false }
        let pending = remoteDesktopItems.filter { !$0.isResolved }
        guard let next = pending.first else {
            stopGuidedAuth()
            feedback = ""
            return
        }
        if guidedActiveItemId != next.id {
            guidedActiveItemId = next.id
            activeBoostUntil = Date().addingTimeInterval(60)
            let alreadyTried = hasAttempted(next)
            await performPermissionRequest(itemId: next.id, openSettings: alreadyTried, reset: false)
        }
    }

    private func scheduleFollowUpRefreshBurst() {
        followUpTask?.cancel()
        followUpTask = Task { [weak self] in
            for delayMs in [600, 1200, 2200, 3800] {
                try? await Task.sleep(for: .milliseconds(delayMs))
                guard !Task.isCancelled, let self else { return }
                await self.refresh(silent: true, force: true)
                if self.allRemoteDesktopGranted { break }
            }
        }
    }
}
