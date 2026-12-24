// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleBiometricToggleGate.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
import Observation

/// Serializes biometric / device-owner confirmation before persisting sensitive security toggles
/// (such as Vault Face ID / Touch ID / passcode lock).
///
/// Guarantees:
/// - Never mutates or commits the target state until authentication succeeds.
/// - Ignores no-op writes (`targetValue == currentValue`) to prevent re-entrant binding/onChange loops.
/// - Drops overlapping requests while an OS authentication prompt is already in flight.
@Observable
@MainActor
public final class PebbleBiometricToggleGate {
    public enum Result: Equatable, Sendable {
        case committed(Bool)
        case cancelled(revertedTo: Bool)
        case ignored
    }

    public private(set) var isAuthenticating: Bool = false

    public init() {}

    /// Evaluates `authenticate(reason)` before invoking `commit(targetValue)`.
    /// Callers should pass an evaluator that forces a fresh OS authentication prompt
    /// (bypassing any short-lived session unlock cache).
    @discardableResult
    public func requestToggle(
        currentValue: Bool,
        targetValue: Bool,
        reason: String,
        authenticate: @MainActor (String) async -> Bool,
        commit: @MainActor (Bool) -> Void
    ) async -> Result {
        guard targetValue != currentValue, !isAuthenticating else {
            return .ignored
        }

        isAuthenticating = true
        defer { isAuthenticating = false }

        let authenticated = await authenticate(reason)
        guard authenticated else {
            return .cancelled(revertedTo: currentValue)
        }

        commit(targetValue)
        return .committed(targetValue)
    }
}

/// Shared default resolver for Vault biometric / device-passcode lock preferences.
///
/// New installs and unset keys default to `true` (locked ON). Once a user explicitly saves
/// `false` (or `true`), that saved preference is always respected.
public enum PebbleVaultLockDefaults {
    public static func resolve(defaults: UserDefaults = .standard, key: String) -> Bool {
        guard defaults.object(forKey: key) != nil else {
            return true
        }
        return defaults.bool(forKey: key)
    }
}

/// Serializes first-run / entry identity verification before exposing unlocked Vault contents.
///
/// Guarantees:
/// - Defaults to locked when `lockEnabled` is `true` and no active unlock session exists.
/// - Immediately unlocks when `lockEnabled` is `false` or an active unlock session exists.
/// - Prevents overlapping authentication prompts and infinite retry loops on cancel/failure.
/// - Re-locks cleanly when `lock()` is called (e.g. on app resign-active / background).
@Observable
@MainActor
public final class PebbleVaultAccessGate {
    public enum Result: Equatable, Sendable {
        case unlocked
        case cancelled
        case ignored
    }

    public private(set) var isUnlocked: Bool
    public private(set) var isAuthenticating: Bool = false
    public private(set) var hasAttemptedVerification: Bool = false
    public private(set) var hasAutoPromptedCurrentLock: Bool = false
    public var authError: String?

    public init(lockEnabled: Bool = true, isSessionUnlocked: Bool = false) {
        self.isUnlocked = !lockEnabled || isSessionUnlocked
    }

    /// Synchronizes lock state without showing an authentication prompt.
    /// Does not relock while an interactive authentication prompt is in flight.
    public func syncLockState(lockEnabled: Bool, isSessionUnlocked: Bool) {
        if !lockEnabled || isSessionUnlocked {
            isUnlocked = true
            authError = nil
            hasAutoPromptedCurrentLock = false
        } else if !isAuthenticating {
            isUnlocked = false
        }
    }

    /// Re-locks the gate on app resign-active, unless an interactive OS authentication prompt
    /// is currently in flight (Touch ID / Face ID / passcode sheets temporarily resign focus).
    public func handleWillResignActive() {
        guard !isAuthenticating else { return }
        lock()
    }

    /// Re-locks the gate immediately (for example, when entering background or user locks),
    /// re-arming one-shot auto-prompting for the next foreground/entry cycle.
    public func lock() {
        isUnlocked = false
        hasAutoPromptedCurrentLock = false
        hasAttemptedVerification = false
        authError = nil
    }

    /// Automatically evaluates `authenticate(reason)` once per lock cycle (for example, when
    /// entering Vault or returning to the foreground while locked).
    /// Skips prompting when unlocked, disabled, already authenticating, or already auto-prompted
    /// in the current lock cycle so cancel/failure never triggers a retry loop.
    @discardableResult
    public func autoUnlockIfNeeded(
        reason: String,
        lockEnabled: Bool,
        isSessionUnlocked: Bool,
        cancelledMessage: String,
        authenticate: @MainActor (String) async -> Bool
    ) async -> Result {
        if !lockEnabled || isSessionUnlocked {
            isUnlocked = true
            authError = nil
            hasAutoPromptedCurrentLock = false
            return .unlocked
        }
        guard !isUnlocked, !isAuthenticating, !hasAutoPromptedCurrentLock else {
            return .ignored
        }

        hasAutoPromptedCurrentLock = true
        return await unlock(
            reason: reason,
            lockEnabled: lockEnabled,
            isSessionUnlocked: isSessionUnlocked,
            cancelledMessage: cancelledMessage,
            authenticate: authenticate
        )
    }

    /// Evaluates `authenticate(reason)` before unlocking Vault contents.
    @discardableResult
    public func unlock(
        reason: String,
        lockEnabled: Bool,
        isSessionUnlocked: Bool,
        cancelledMessage: String,
        authenticate: @MainActor (String) async -> Bool
    ) async -> Result {
        if !lockEnabled || isSessionUnlocked {
            isUnlocked = true
            authError = nil
            hasAutoPromptedCurrentLock = false
            return .unlocked
        }
        guard !isAuthenticating else {
            return .ignored
        }

        isAuthenticating = true
        hasAutoPromptedCurrentLock = true
        authError = nil
        defer { isAuthenticating = false }

        let authenticated = await authenticate(reason)
        hasAttemptedVerification = true

        guard authenticated else {
            isUnlocked = false
            authError = cancelledMessage
            return .cancelled
        }

        isUnlocked = true
        hasAutoPromptedCurrentLock = false
        authError = nil
        return .unlocked
    }
}
