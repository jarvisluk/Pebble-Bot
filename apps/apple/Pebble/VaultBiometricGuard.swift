import Foundation
import LocalAuthentication
#if canImport(UIKit)
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

/// Face ID / Touch ID / Optic ID / device passcode gate for Pebble Vault reveals, exports, and lock toggle.
/// Caches biometry availability once at startup and maintains a 5-minute in-memory unlock session
/// that automatically resets when the app resigns active or enters the background.
enum VaultBiometricGuard {
    enum BiometryKind: Sendable {
        case faceID
        case touchID
        case opticID
        case passcodeOnly

        var displayName: String {
            switch self {
            case .faceID: return "Face ID"
            case .touchID: return "Touch ID"
            case .opticID: return "Optic ID"
            case .passcodeOnly: return "Device Passcode"
            }
        }

        var systemImage: String {
            switch self {
            case .faceID: return "faceid"
            case .touchID: return "touchid"
            case .opticID: return "opticid"
            case .passcodeOnly: return "lock.shield"
            }
        }
    }

    /// Lazily evaluated once so SwiftUI `body` renders never invoke `LAContext` synchronously.
    private static let cachedBiometry: BiometryKind = {
        let context = LAContext()
        var error: NSError?
        _ = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &error)
        switch context.biometryType {
        case .faceID:
            return .faceID
        case .touchID:
            return .touchID
        case .opticID:
            return .opticID
        default:
            return .passcodeOnly
        }
    }()

    static var availableBiometry: BiometryKind {
        cachedBiometry
    }

    private static let sessionValidityInterval: TimeInterval = 5 * 60

    @MainActor
    private static var lastAuthenticatedAt: Date?

    @MainActor
    private static var activeAuthCount: Int = 0

    @MainActor
    static var isAuthenticating: Bool { activeAuthCount > 0 }

    @MainActor
    static func withExternalAuthPrompt<T>(_ body: () async -> T) async -> T {
        installLifecycleObserversIfNeeded()
        activeAuthCount += 1
        defer { activeAuthCount = max(0, activeAuthCount - 1) }
        return await body()
    }

    @MainActor
    static private(set) var lastAuthErrorMessage: String?

    #if canImport(UIKit)
    static let willResignActiveNotification: Notification.Name = UIApplication.willResignActiveNotification
    static let didBecomeActiveNotification: Notification.Name = UIApplication.didBecomeActiveNotification
    #elseif canImport(AppKit)
    static let willResignActiveNotification: Notification.Name = NSApplication.willResignActiveNotification
    static let didBecomeActiveNotification: Notification.Name = NSApplication.didBecomeActiveNotification
    #else
    static let willResignActiveNotification: Notification.Name = Notification.Name("VaultBiometricGuard.willResignActive")
    static let didBecomeActiveNotification: Notification.Name = Notification.Name("VaultBiometricGuard.didBecomeActive")
    #endif

    @MainActor
    private static var lifecycleObserversInstalled = false

    @MainActor
    private static func installLifecycleObserversIfNeeded() {
        guard !lifecycleObserversInstalled else { return }
        lifecycleObserversInstalled = true

        let center = NotificationCenter.default
        #if canImport(UIKit)
        let resignName = UIApplication.willResignActiveNotification
        let backgroundName = UIApplication.didEnterBackgroundNotification
        #elseif canImport(AppKit)
        let resignName = NSApplication.willResignActiveNotification
        let backgroundName = NSApplication.didHideNotification
        #endif
        #if canImport(UIKit) || canImport(AppKit)
        center.addObserver(forName: resignName, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                // Touch ID / Face ID / passcode sheets temporarily resign app focus;
                // do not wipe the unlock session while an interactive auth prompt is active.
                guard !VaultBiometricGuard.isAuthenticating else { return }
                VaultBiometricGuard.invalidateSession()
            }
        }
        center.addObserver(forName: backgroundName, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                VaultBiometricGuard.invalidateSession()
            }
        }
        #endif
    }

    @MainActor
    static var isSessionUnlocked: Bool {
        installLifecycleObserversIfNeeded()
        guard let lastAuthenticatedAt else { return false }
        if Date().timeIntervalSince(lastAuthenticatedAt) < sessionValidityInterval {
            return true
        }
        self.lastAuthenticatedAt = nil
        return false
    }

    @MainActor
    static func invalidateSession() {
        lastAuthenticatedAt = nil
    }

    /// Evaluates `.deviceOwnerAuthentication` (biometrics with automatic passcode fallback).
    /// When `forcePrompt` is `true`, bypasses the 5-minute session unlock cache so toggling
    /// Vault biometric lock always requires fresh interactive OS verification.
    /// Fails closed (`false`) when unavailable, cancelled, or failed.
    @MainActor
    static func authenticate(reason: String, forcePrompt: Bool = false) async -> Bool {
        installLifecycleObserversIfNeeded()
        if !forcePrompt && isSessionUnlocked {
            return true
        }

        lastAuthErrorMessage = nil
        let context = LAContext()
        var authError: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &authError) else {
            lastAuthErrorMessage = authError?.localizedDescription
            return false
        }

        activeAuthCount += 1
        defer { activeAuthCount = max(0, activeAuthCount - 1) }

        let (success, evalError): (Bool, Error?) = await withCheckedContinuation { continuation in
            context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, err in
                continuation.resume(returning: (ok, err))
            }
        }

        if success {
            lastAuthenticatedAt = Date()
            lastAuthErrorMessage = nil
        } else if let evalError {
            let nsErr = evalError as NSError
            if nsErr.domain == LAErrorDomain,
               let code = LAError.Code(rawValue: nsErr.code),
               code == .userCancel || code == .systemCancel || code == .appCancel {
                lastAuthErrorMessage = nil
            } else {
                lastAuthErrorMessage = nsErr.localizedDescription
            }
        }
        return success
    }
}
