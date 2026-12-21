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

    #if canImport(UIKit)
    static let willResignActiveNotification: Notification.Name = UIApplication.willResignActiveNotification
    #elseif canImport(AppKit)
    static let willResignActiveNotification: Notification.Name = NSApplication.willResignActiveNotification
    #else
    static let willResignActiveNotification: Notification.Name = Notification.Name("VaultBiometricGuard.willResignActive")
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
            Task { @MainActor in
                VaultBiometricGuard.invalidateSession()
            }
        }
        center.addObserver(forName: backgroundName, object: nil, queue: .main) { _ in
            Task { @MainActor in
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

        let context = LAContext()
        var authError: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &authError) else {
            return false
        }

        let success: Bool = await withCheckedContinuation { continuation in
            context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, _ in
                continuation.resume(returning: ok)
            }
        }

        if success {
            lastAuthenticatedAt = Date()
        }
        return success
    }
}
