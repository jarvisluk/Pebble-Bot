// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleMotion.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Canonical Pebble Motion System tokens aligned with DESIGN.md.
///
/// Duration & easing semantics:
/// - `fast`  (150ms): micro tactile feedback, copy confirmation, icon swaps
/// - `view`  (220ms): view/tab switch, host pill slide, TOTP digit roll
/// - `panel` (250ms): Stage chrome & sidebar collapse, tool fold, drawers
/// - `sheet` (340ms): depth transitions, first-frame desktop reveal, pairing lock
public enum PebbleMotion {
    public static let fastDuration: Double = 0.15
    public static let viewDuration: Double = 0.22
    public static let panelDuration: Double = 0.25
    public static let sheetDuration: Double = 0.34
    public static let ambientDuration: Double = 1.80

    /// Fast micro feedback curve (`--dur-fast` / `--ease-out`).
    public static var fast: Animation {
        .timingCurve(0.22, 1.0, 0.36, 1.0, duration: fastDuration)
    }

    /// Snappy native spring for segmented switches, host pills, and inline state transitions.
    public static var view: Animation {
        .spring(response: 0.26, dampingFraction: 0.90)
    }

    /// Native spring for Stage chrome collapse, tool fold, and side panels.
    public static var panel: Animation {
        .spring(response: 0.30, dampingFraction: 0.88)
    }

    /// Emphasized native spring for fullscreen/sheet depth transitions and first-frame reveal.
    public static var sheet: Animation {
        .spring(response: 0.36, dampingFraction: 0.92)
    }

    /// Returns a subtle opacity fallback (or `nil`) when system Reduce Motion is enabled.
    public static func resolved(_ animation: Animation, reduceMotion: Bool) -> Animation? {
        reduceMotion ? .easeOut(duration: 0.08) : animation
    }

    /// Executes `body` with the resolved Pebble animation, honoring system Reduce Motion.
    @discardableResult
    public static func withMotion<Result>(
        _ animation: Animation,
        reduceMotion: Bool,
        _ body: () throws -> Result
    ) rethrows -> Result {
        try withAnimation(resolved(animation, reduceMotion: reduceMotion), body)
    }
}

public extension View {
    /// Applies native SwiftUI numeric rolling transition for RTT, FPS, counts, and TOTP codes.
    @ViewBuilder
    func pebbleNumericTransition() -> some View {
        if #available(iOS 17.0, macOS 14.0, *) {
            self.contentTransition(.numericText())
        } else {
            self
        }
    }
}
