import CryptoKit
import Foundation

#if os(macOS)
import AppKit
import Darwin

@_silgen_name("flock")
private func posixFlock(_ fd: Int32, _ operation: Int32) -> Int32
#endif

/// Pure policy helpers for macOS single-instance enforcement.
/// Kept platform-neutral so standalone contract tests and PebbleMacTests can exercise every branch.
enum MacSingleInstancePolicy {
    static let defaultBundleIdentifier = "local.pebble.desktop"

    private static let disabledValues: Set<String> = ["0", "false", "off", "no", "disable", "disabled"]

    static func isExplicitlyDisabled(_ raw: String?) -> Bool {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !trimmed.isEmpty else {
            return false
        }
        return disabledValues.contains(trimmed)
    }

    static func isTruthyFlag(_ raw: String?) -> Bool {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !trimmed.isEmpty else {
            return false
        }
        return !disabledValues.contains(trimmed)
    }

    /// Returns whether single-instance enforcement should run for this launch.
    /// Automatically bypassed for UI tests, regression runs, XCTest host launches, and explicit opt-out.
    static func shouldEnforce(
        environment: [String: String],
        isRegressionMode: Bool
    ) -> Bool {
        if isRegressionMode { return false }
        if isTruthyFlag(environment["PEBBLE_UITEST_MODE"]) { return false }
        if isTruthyFlag(environment["PEBBLE_REGRESSION_MODE"]) { return false }
        if environment["PEBBLE_UITEST_VOICE_STUB"] == "1" { return false }
        if !(environment["PEBBLE_REGRESSION_URL"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return false
        }
        for key in ["XCTestConfigurationFilePath", "XCTestBundlePath", "XCTestSessionIdentifier"] {
            if !(environment[key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return false
            }
        }
        if isExplicitlyDisabled(environment["PEBBLE_DESKTOP_SINGLE_INSTANCE"])
            || isExplicitlyDisabled(environment["PEBBLE_SINGLE_INSTANCE"]) {
            return false
        }
        return true
    }

    struct InstanceScope: Equatable, Sendable {
        let key: String
        let isDefaultDataDir: Bool
    }

    /// Computes a stable lock/notification scope key for `(bundleIdentifier, dataDir)`.
    /// Default data directory uses `<bundleId>.default`; custom `PEBBLE_DATA_DIR` / `BOT_HUB_DATA_DIR`
    /// gets an isolated digest scope so dev sandboxes never collide with the resident app.
    static func scope(
        bundleIdentifier: String?,
        environment: [String: String]
    ) -> InstanceScope {
        let rawBundle = (bundleIdentifier ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let bundle = sanitizeIdentifier(rawBundle.isEmpty ? defaultBundleIdentifier : rawBundle)
        let customDir = [environment["PEBBLE_DATA_DIR"], environment["BOT_HUB_DATA_DIR"]]
            .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
            .first(where: { !$0.isEmpty })
        guard let customDir else {
            return InstanceScope(key: "\(bundle).default", isDefaultDataDir: true)
        }
        let normalizedPath = URL(fileURLWithPath: customDir).standardizedFileURL.path
        let digest = SHA256.hash(data: Data(normalizedPath.utf8))
        let hexPrefix = digest.prefix(6).map { String(format: "%02x", $0) }.joined()
        return InstanceScope(key: "\(bundle).d\(hexPrefix)", isDefaultDataDir: false)
    }

    static func shouldRevealExistingWindow(
        arguments: [String],
        environment: [String: String]
    ) -> Bool {
        if arguments.contains("--background")
            || arguments.contains("--hidden")
            || arguments.contains("--start-hidden")
            || environment["PEBBLE_START_HIDDEN"] == "1" {
            return false
        }
        return true
    }

    static func activationNotificationName(bundleIdentifier: String?) -> Notification.Name {
        let rawBundle = (bundleIdentifier ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let bundle = sanitizeIdentifier(rawBundle.isEmpty ? defaultBundleIdentifier : rawBundle)
        return Notification.Name("\(bundle).singleInstance.activate")
    }

    static func shouldHandleActivationNotification(
        notificationObject: Any?,
        userInfo: [AnyHashable: Any]?,
        expectedScopeKey: String,
        currentPID: Int32
    ) -> Bool {
        guard let objectScope = notificationObject as? String,
              objectScope == expectedScopeKey else {
            return false
        }
        if let sender = userInfo?["senderPid"] as? Int, Int32(sender) == currentPID {
            return false
        }
        if let sender = userInfo?["senderPid"] as? Int32, sender == currentPID {
            return false
        }
        if let reveal = userInfo?["reveal"] as? Bool, !reveal {
            return false
        }
        return true
    }

    private static func sanitizeIdentifier(_ raw: String) -> String {
        let allowed = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-")
        let scalars = raw.unicodeScalars.map { allowed.contains($0) ? Character($0) : "_" }
        let out = String(scalars)
        return out.isEmpty ? defaultBundleIdentifier : out
    }
}

#if os(macOS)
enum MacSingleInstanceLockResult {
    case acquired(MacSingleInstanceFileLock)
    case alreadyLocked(ownerPID: pid_t?)
    case unavailable
}

/// Process-lifetime POSIX `flock` wrapper for race-free single-instance exclusion.
/// Intentionally does not unlink the lock file on release to prevent inode-replacement lock races.
final class MacSingleInstanceFileLock {
    private var fd: Int32
    let path: String

    private init(fd: Int32, path: String) {
        self.fd = fd
        self.path = path
    }

    deinit {
        release()
    }

    static func tryAcquire(at url: URL, pid: pid_t = ProcessInfo.processInfo.processIdentifier) -> MacSingleInstanceLockResult {
        let dir = url.deletingLastPathComponent()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let path = url.path
        let fd = Darwin.open(path, O_RDWR | O_CREAT | O_CLOEXEC, 0o600)
        guard fd >= 0 else { return .unavailable }

        if posixFlock(fd, LOCK_EX | LOCK_NB) == 0 {
            _ = Darwin.ftruncate(fd, 0)
            _ = Darwin.lseek(fd, 0, SEEK_SET)
            let payload = "\(pid)\n"
            payload.withCString { cstr in
                _ = Darwin.write(fd, cstr, strlen(cstr))
            }
            return .acquired(MacSingleInstanceFileLock(fd: fd, path: path))
        }

        let err = errno
        if err == EWOULDBLOCK || err == EAGAIN {
            let owner = readOwnerPID(fd: fd)
            Darwin.close(fd)
            return .alreadyLocked(ownerPID: owner)
        }

        Darwin.close(fd)
        return .unavailable
    }

    func release() {
        guard fd >= 0 else { return }
        _ = posixFlock(fd, LOCK_UN)
        Darwin.close(fd)
        fd = -1
    }

    private static func readOwnerPID(fd: Int32) -> pid_t? {
        _ = Darwin.lseek(fd, 0, SEEK_SET)
        var buf = [CChar](repeating: 0, count: 64)
        let n = Darwin.read(fd, &buf, buf.count - 1)
        guard n > 0 else { return nil }
        buf[Int(n)] = 0
        let raw = String(cString: buf).trimmingCharacters(in: .whitespacesAndNewlines)
        guard let parsed = Int32(raw), parsed > 0 else { return nil }
        return pid_t(parsed)
    }
}

/// Coordinates strict macOS single-instance enforcement and activation handoff across multiple
/// copies of `Pebble.app` sharing the same bundle identifier / data directory.
@MainActor
final class MacSingleInstanceGuard {
    static let shared = MacSingleInstanceGuard()

    private var acquiredLock: MacSingleInstanceFileLock?
    private var activeScopeKey: String = ""
    private var activeNotificationName: Notification.Name = MacSingleInstancePolicy.activationNotificationName(bundleIdentifier: nil)
    private var observerToken: NSObjectProtocol?

    private init() {}

    var isPrimaryInstance: Bool { acquiredLock != nil }

    static func defaultLockFileURL(scopeKey: String) -> URL {
        let baseDir: URL = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        return baseDir
            .appendingPathComponent("Pebble", isDirectory: true)
            .appendingPathComponent("single-instance-\(scopeKey).lock")
    }

    /// Must be called at the earliest point in `PebbleApp.init()` before starting
    /// `DesktopHostManager` or creating any window.
    /// If another instance is already running, notifies/activates it and exits immediately.
    func acquireOrExitExistingInstance(isRegressionMode: Bool) {
        let env = ProcessInfo.processInfo.environment
        guard MacSingleInstancePolicy.shouldEnforce(environment: env, isRegressionMode: isRegressionMode) else {
            return
        }
        guard acquiredLock == nil else { return }

        let bundleId = Bundle.main.bundleIdentifier ?? MacSingleInstancePolicy.defaultBundleIdentifier
        let scope = MacSingleInstancePolicy.scope(bundleIdentifier: bundleId, environment: env)
        let notifName = MacSingleInstancePolicy.activationNotificationName(bundleIdentifier: bundleId)
        let currentPID = ProcessInfo.processInfo.processIdentifier
        let revealWindow = MacSingleInstancePolicy.shouldRevealExistingWindow(
            arguments: ProcessInfo.processInfo.arguments,
            environment: env
        )

        let lockURL = Self.defaultLockFileURL(scopeKey: scope.key)
        switch MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: currentPID) {
        case .alreadyLocked(let ownerPID):
            notifyAndActivateExisting(
                bundleIdentifier: bundleId,
                notificationName: notifName,
                scopeKey: scope.key,
                ownerPID: ownerPID,
                currentPID: currentPID,
                revealWindow: revealWindow
            )
            ClientDiagnosticsLogger.shared.markCleanExit()
            Darwin.exit(0)

        case .acquired(let lock):
            // Fallback check for an already-running instance launched from an older build
            // that did not yet hold the flock file (default data dir only).
            if scope.isDefaultDataDir {
                let peers = Self.otherRunningInstances(bundleIdentifier: bundleId, excludingPID: currentPID)
                if let existing = peers.first {
                    lock.release()
                    notifyAndActivateExisting(
                        bundleIdentifier: bundleId,
                        notificationName: notifName,
                        scopeKey: scope.key,
                        ownerPID: existing.processIdentifier,
                        currentPID: currentPID,
                        revealWindow: revealWindow
                    )
                    ClientDiagnosticsLogger.shared.markCleanExit()
                    Darwin.exit(0)
                }
            }
            acquiredLock = lock
            activeScopeKey = scope.key
            activeNotificationName = notifName

        case .unavailable:
            // If filesystem locking is unavailable, still guard via NSRunningApplication.
            if scope.isDefaultDataDir {
                let peers = Self.otherRunningInstances(bundleIdentifier: bundleId, excludingPID: currentPID)
                if let existing = peers.first {
                    notifyAndActivateExisting(
                        bundleIdentifier: bundleId,
                        notificationName: notifName,
                        scopeKey: scope.key,
                        ownerPID: existing.processIdentifier,
                        currentPID: currentPID,
                        revealWindow: revealWindow
                    )
                    ClientDiagnosticsLogger.shared.markCleanExit()
                    Darwin.exit(0)
                }
            }
            activeScopeKey = scope.key
            activeNotificationName = notifName
        }
    }

    func startObservingActivationRequests(onActivate: @escaping @MainActor () -> Void) {
        guard observerToken == nil else { return }
        let env = ProcessInfo.processInfo.environment
        let bundleId = Bundle.main.bundleIdentifier ?? MacSingleInstancePolicy.defaultBundleIdentifier
        let scopeKey = activeScopeKey.isEmpty
            ? MacSingleInstancePolicy.scope(bundleIdentifier: bundleId, environment: env).key
            : activeScopeKey
        let notifName = activeScopeKey.isEmpty
            ? MacSingleInstancePolicy.activationNotificationName(bundleIdentifier: bundleId)
            : activeNotificationName
        let currentPID = ProcessInfo.processInfo.processIdentifier

        observerToken = DistributedNotificationCenter.default().addObserver(
            forName: notifName,
            object: scopeKey,
            queue: .main
        ) { note in
            let shouldHandle = MacSingleInstancePolicy.shouldHandleActivationNotification(
                notificationObject: note.object,
                userInfo: note.userInfo,
                expectedScopeKey: scopeKey,
                currentPID: currentPID
            )
            guard shouldHandle else { return }
            MainActor.assumeIsolated {
                onActivate()
            }
        }
    }

    func release() {
        if let token = observerToken {
            DistributedNotificationCenter.default().removeObserver(token)
            observerToken = nil
        }
        acquiredLock?.release()
        acquiredLock = nil
    }

    private static func otherRunningInstances(bundleIdentifier: String, excludingPID: pid_t) -> [NSRunningApplication] {
        NSRunningApplication.runningApplications(withBundleIdentifier: bundleIdentifier)
            .filter { $0.processIdentifier != excludingPID && !$0.isTerminated }
    }

    private func notifyAndActivateExisting(
        bundleIdentifier: String,
        notificationName: Notification.Name,
        scopeKey: String,
        ownerPID: pid_t?,
        currentPID: pid_t,
        revealWindow: Bool
    ) {
        let userInfo: [String: Any] = [
            "senderPid": Int(currentPID),
            "reveal": revealWindow,
        ]
        DistributedNotificationCenter.default().postNotificationName(
            notificationName,
            object: scopeKey,
            userInfo: userInfo,
            deliverImmediately: true
        )
        if revealWindow {
            let target: NSRunningApplication? = {
                if let ownerPID, ownerPID != currentPID,
                   let byPID = NSRunningApplication(processIdentifier: ownerPID),
                   !byPID.isTerminated {
                    return byPID
                }
                return Self.otherRunningInstances(bundleIdentifier: bundleIdentifier, excludingPID: currentPID).first
            }()
            if let target {
                target.unhide()
                _ = target.activate(options: [.activateAllWindows])
            }
        }
        CFRunLoopRunInMode(.defaultMode, 0.02, false)
    }
}
#endif
