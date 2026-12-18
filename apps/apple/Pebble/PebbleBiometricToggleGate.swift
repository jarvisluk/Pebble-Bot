// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleBiometricToggleGate.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

/// Serializes biometric / device-owner confirmation before persisting sensitive security toggles
/// (such as Vault Face ID / Touch ID / passcode lock).
///
/// Guarantees:
/// - Never mutates or commits the target state until authentication succeeds.
/// - Ignores no-op writes (`targetValue == currentValue`) to prevent re-entrant binding/onChange loops.
/// - Drops overlapping requests while an OS authentication prompt is already in flight.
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
