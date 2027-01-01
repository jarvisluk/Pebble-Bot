import Foundation
import os

/// Lightweight OSSignpost helpers for mobile message sync benchmarks (S1 TTFT,
/// S2 foreground resume delta sync, SSE connect/replay, JSON decode, ChatView render).
enum SyncPerfSignposts {
    static let log = OSLog(subsystem: "ai.pebble.sync", category: "Performance")
    static let signposter = OSSignposter(logHandle: log)

    static let coldStartTTFT: StaticString = "S1_ColdStartTTFT"
    static let resumeDeltaSync: StaticString = "S2_ResumeDeltaSync"
    static let sseConnect: StaticString = "SSE_ConnectReplay"
    static let jsonDecode: StaticString = "JSON_Decode"
    static let chatViewRender: StaticString = "ChatView_Render"
    static let scrollToBottom: StaticString = "ChatView_ScrollToBottom"
    static let energyClockTick: StaticString = "Energy_ClockTick"
    static let energyTierChange: StaticString = "Energy_TierChange"
    static let energyWindowSample: StaticString = "Energy_WindowSample"
    static let avatarAnimationActive: StaticString = "Avatar_AnimationActive"
    static let composerLayout: StaticString = "Composer_Layout"

    @inline(__always)
    static func begin(_ name: StaticString) -> OSSignpostIntervalState {
        signposter.beginInterval(name)
    }

    @inline(__always)
    static func end(_ name: StaticString, _ state: OSSignpostIntervalState) {
        signposter.endInterval(name, state)
    }

    @inline(__always)
    static func event(_ name: StaticString) {
        signposter.emitEvent(name)
    }
}
