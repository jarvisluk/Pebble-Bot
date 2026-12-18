// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopControlCore.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

// MARK: - Bounded Ping Tracker (O(1) Pruning, Zero Long-Session Memory Growth)

/// Tracks outstanding control-channel ping timestamps with O(1) steady-state pruning
/// and a hard cap on entries so multi-hour sessions never accumulate stale ping state.
public struct BoundedPingTracker: Sendable {
    public static let maxEntries: Int = 64
    public static let maxAgeSeconds: TimeInterval = 30.0

    public private(set) var pending: [UInt64: TimeInterval] = [:]
    private var oldestSentAt: TimeInterval = .greatestFiniteMagnitude

    public init() {}

    public mutating func recordSent(seq: UInt64, now: TimeInterval) {
        prune(now: now)
        pending[seq] = now
        if now < oldestSentAt {
            oldestSentAt = now
        }
        if pending.count > Self.maxEntries {
            let overflow = pending.count - Self.maxEntries
            let oldestKeys = pending.sorted { $0.value < $1.value }.prefix(overflow).map(\.key)
            for key in oldestKeys {
                pending.removeValue(forKey: key)
            }
            recomputeOldest()
        }
    }

    public mutating func recordPong(seq: UInt64, now: TimeInterval) -> Int? {
        defer { prune(now: now) }
        guard let sent = pending.removeValue(forKey: seq) else { return nil }
        if pending.isEmpty {
            oldestSentAt = .greatestFiniteMagnitude
        } else if sent <= oldestSentAt {
            recomputeOldest()
        }
        return max(0, Int(((now - sent) * 1000.0).rounded()))
    }

    public mutating func prune(now: TimeInterval) {
        guard !pending.isEmpty else { return }
        let cutoff = now - Self.maxAgeSeconds
        // O(1) fast path: if the oldest recorded ping is still within maxAgeSeconds, nothing can be expired.
        guard oldestSentAt < cutoff else { return }
        var expired: [UInt64]? = nil
        var nextOldest: TimeInterval = .greatestFiniteMagnitude
        for (seq, sentAt) in pending {
            if sentAt < cutoff {
                if expired == nil {
                    expired = [seq]
                } else {
                    expired!.append(seq)
                }
            } else if sentAt < nextOldest {
                nextOldest = sentAt
            }
        }
        if let expired {
            for seq in expired {
                pending.removeValue(forKey: seq)
            }
        }
        oldestSentAt = nextOldest
    }

    private mutating func recomputeOldest() {
        var minTs: TimeInterval = .greatestFiniteMagnitude
        for (_, sentAt) in pending where sentAt < minTs {
            minTs = sentAt
        }
        oldestSentAt = minTs
    }

    public mutating func reset() {
        pending.removeAll(keepingCapacity: false)
        oldestSentAt = .greatestFiniteMagnitude
    }
}

// MARK: - Zero-JSONSerialization UTF-8 Fast Parsers (R17 Control & Video Hot Path)

public enum DesktopControlFastParser: Sendable {
    public static let typeErrorUTF8: [UInt8] = Array("\"type\":\"error\"".utf8)
    public static let typeScreenStateUTF8: [UInt8] = Array("\"type\":\"screen_state\"".utf8)
    public static let typeCurtainStateUTF8: [UInt8] = Array("\"type\":\"curtain_state\"".utf8)
    public static let typeCurtainUTF8: [UInt8] = Array("\"type\":\"curtain\"".utf8)
    public static let typeViewOnlyUTF8: [UInt8] = Array("\"type\":\"view_only\"".utf8)

    private static let seqKeyUTF8: [UInt8] = Array("\"seq\"".utf8)
    private static let clientTsKeyUTF8: [UInt8] = Array("\"clientTs\"".utf8)
    private static let tsKeyUTF8: [UInt8] = Array("\"ts\"".utf8)
    private static let rttMsKeyUTF8: [UInt8] = Array("\"rttMs\"".utf8)
    private static let shapeKeyUTF8: [UInt8] = Array("\"shape\"".utf8)
    private static let cursorKeyUTF8: [UInt8] = Array("\"cursor\"".utf8)
    private static let errorKeyColonUTF8: [UInt8] = Array("\"error\":".utf8)
    private static let lockedKeyUTF8: [UInt8] = Array("\"locked\"".utf8)
    private static let sleepingKeyUTF8: [UInt8] = Array("\"sleeping\"".utf8)
    private static let enabledKeyUTF8: [UInt8] = Array("\"enabled\"".utf8)
    private static let curtainActiveKeyUTF8: [UInt8] = Array("\"curtainActive\"".utf8)
    private static let curtainKeyColonUTF8: [UInt8] = Array("\"curtain\":".utf8)

    private static func findUTF8Needle(_ needle: [UInt8], in buf: UnsafeBufferPointer<UInt8>) -> Int? {
        let n = buf.count
        let m = needle.count
        guard m > 0, m <= n else { return nil }
        let first = needle[0]
        var i = 0
        let limit = n - m
        while i <= limit {
            if buf[i] == first {
                var matched = true
                var j = 1
                while j < m {
                    if buf[i + j] != needle[j] {
                        matched = false
                        break
                    }
                    j += 1
                }
                if matched { return i }
            }
            i += 1
        }
        return nil
    }

    private static func parseUInt64After(_ key: [UInt8], in buf: UnsafeBufferPointer<UInt8>) -> UInt64? {
        guard let idx = findUTF8Needle(key, in: buf) else { return nil }
        let n = buf.count
        var p = idx + key.count
        while p < n && (buf[p] == 32 || buf[p] == 9 || buf[p] == 58) { p += 1 }
        guard p < n, buf[p] >= 48 && buf[p] <= 57 else { return nil }
        var val: UInt64 = 0
        while p < n && buf[p] >= 48 && buf[p] <= 57 {
            val = val &* 10 &+ UInt64(buf[p] - 48)
            p += 1
        }
        return val
    }

    private static func parseBoolAfter(_ key: [UInt8], in buf: UnsafeBufferPointer<UInt8>) -> Bool? {
        guard let idx = findUTF8Needle(key, in: buf) else { return nil }
        let n = buf.count
        var p = idx + key.count
        while p < n && (buf[p] == 32 || buf[p] == 9 || buf[p] == 58) { p += 1 }
        if p + 4 <= n && buf[p] == 116 && buf[p + 1] == 114 && buf[p + 2] == 117 && buf[p + 3] == 101 { // "true"
            return true
        }
        if p + 5 <= n && buf[p] == 102 && buf[p + 1] == 97 && buf[p + 2] == 108 && buf[p + 3] == 115 && buf[p + 4] == 101 { // "false"
            return false
        }
        return nil
    }

    private static func parseUnescapedStringAfter(_ key: [UInt8], in buf: UnsafeBufferPointer<UInt8>) -> String? {
        guard let idx = findUTF8Needle(key, in: buf) else { return nil }
        let n = buf.count
        var p = idx + key.count
        while p < n && (buf[p] == 32 || buf[p] == 9 || buf[p] == 58) { p += 1 }
        guard p < n, buf[p] == 34 else { return nil } // '"'
        p += 1
        let start = p
        while p < n && buf[p] != 34 {
            if buf[p] == 92 { return nil } // '\\' escape -> fall back
            p += 1
        }
        guard p < n, p > start else { return nil }
        return String(decoding: buf[start..<p], as: UTF8.self)
    }

    /// Zero-copy, zero-JSONSerialization fast parser for periodic `{"type":"pong","seq":...,"clientTs":...}`
    /// (or `"ts":...`) control messages on the background receive loop.
    public static func parsePongFieldsFast(_ text: String) -> (seq: UInt64?, clientTs: Int64?)? {
        guard text.contains("\"pong\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard buf.count >= 15 else { return nil }
            let seq = parseUInt64After(seqKeyUTF8, in: buf)
            let clientTsRaw = parseUInt64After(clientTsKeyUTF8, in: buf) ?? parseUInt64After(tsKeyUTF8, in: buf)
            let clientTs = clientTsRaw.map { Int64(bitPattern: $0) }
            guard seq != nil || clientTs != nil else { return nil }
            return (seq, clientTs)
        }
    }

    /// Zero-JSONSerialization fast parser returning the raw cursor shape string (`"shape"` or `"cursor"`).
    public static func parseCursorShapeRawFast(_ text: String) -> String? {
        guard text.contains("\"cursor_shape\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            parseUnescapedStringAfter(shapeKeyUTF8, in: buf) ?? parseUnescapedStringAfter(cursorKeyUTF8, in: buf)
        }
    }

    /// Zero-JSONSerialization fast parser for high-frequency `{"type":"cursor_shape","shape":"..."}`
    /// messages on the background receive loop.
    public static func parseCursorShapeFast(_ text: String) -> DesktopCursorShape? {
        guard let rawShape = parseCursorShapeRawFast(text) else { return nil }
        return DesktopCursorShape(rawValue: rawShape) ?? .arrow
    }

    /// Zero-JSONSerialization fast parser for periodic `{"type":"input_ack","clientTs":...}`
    /// frames on the background receive loop.
    public static func parseInputAckClientTsFast(_ text: String) -> Int64? {
        guard text.contains("\"input_ack\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard let tsRaw = parseUInt64After(clientTsKeyUTF8, in: buf) else { return nil }
            return Int64(bitPattern: tsRaw)
        }
    }

    /// Zero-JSONSerialization fast parser extracting `seq`, `rttMs`, and `clientTs` from `input_ack` frames.
    public static func parseInputAckFast(_ text: String) -> (seq: UInt64?, rttMs: Int?, clientTs: Int64?)? {
        guard text.contains("\"input_ack\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            let seq = parseUInt64After(seqKeyUTF8, in: buf)
            let rttMs = parseUInt64After(rttMsKeyUTF8, in: buf).map { Int(truncatingIfNeeded: $0) }
            let clientTs = parseUInt64After(clientTsKeyUTF8, in: buf).map { Int64(bitPattern: $0) }
            guard seq != nil || rttMs != nil || clientTs != nil else { return nil }
            return (seq, rttMs, clientTs)
        }
    }

    /// Zero-JSONSerialization fast parser for `{"type":"screen_state","locked":...,"sleeping":...}` messages.
    public static func parseScreenStateFast(_ text: String) -> (locked: Bool, sleeping: Bool)? {
        guard text.contains("\"screen_state\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard findUTF8Needle(typeScreenStateUTF8, in: buf) != nil else { return nil }
            let locked = parseBoolAfter(lockedKeyUTF8, in: buf) ?? false
            let sleeping = parseBoolAfter(sleepingKeyUTF8, in: buf) ?? false
            return (locked, sleeping)
        }
    }

    /// Zero-JSONSerialization fast parser for boolean toggle control messages (`curtain_state`, `curtain`, `view_only`).
    public static func parseBooleanToggleFast(_ text: String, typeNeedle: [UInt8]) -> Bool? {
        guard text.contains("\"enabled\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard findUTF8Needle(typeNeedle, in: buf) != nil else { return nil }
            return parseBoolAfter(enabledKeyUTF8, in: buf)
        }
    }

    /// Zero-JSONSerialization fast parser for curtain state updates (`"curtain"` or `"curtain_state"`
    /// carrying `"curtainActive"`, `"enabled"`, or `"curtain"`).
    public static func parseCurtainToggleFast(_ text: String) -> Bool? {
        guard text.contains("\"curtain") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard findUTF8Needle(typeCurtainStateUTF8, in: buf) != nil
                || findUTF8Needle(typeCurtainUTF8, in: buf) != nil else { return nil }
            return parseBoolAfter(curtainActiveKeyUTF8, in: buf)
                ?? parseBoolAfter(enabledKeyUTF8, in: buf)
                ?? parseBoolAfter(curtainKeyColonUTF8, in: buf)
        }
    }

    /// Zero-JSONSerialization fast parser for `{"type":"error","error":"..."}` video socket messages.
    public static func parseVideoErrorFast(_ text: String) -> String? {
        guard text.contains("\"error\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard findUTF8Needle(typeErrorUTF8, in: buf) != nil,
                  let idx = findUTF8Needle(errorKeyColonUTF8, in: buf) else { return nil }
            let n = buf.count
            var p = idx + errorKeyColonUTF8.count
            while p < n && (buf[p] == 32 || buf[p] == 9) { p += 1 }
            guard p < n, buf[p] == 34 else { return nil }
            p += 1
            let start = p
            while p < n && buf[p] != 34 {
                if buf[p] == 92 { return nil }
                p += 1
            }
            guard p < n, p > start else { return nil }
            return String(decoding: buf[start..<p], as: UTF8.self)
        }
    }
}

// MARK: - Priority Off-MainActor HID Input Dispatcher

/// Priority off-MainActor HID input dispatcher.
/// - Coalesces `mouse_move` events at 60Hz (16ms) off the MainActor so UI/video work never stalls pointer updates.
/// - Dispatches zero-delay HID actions (`click`, `mouse_down`, `mouse_up`, `key_*`, `scroll`, `hotkey`, `refresh_stream`, `input`)
///   ahead of bulk/background control packets (`clipboard_set`, `ping`, `qos`), atomically flushing the latest
///   coalesced pointer coordinate right before clicks/scrolls.
public final class DesktopHIDPriorityDispatcher: @unchecked Sendable {
    public enum Priority: Sendable {
        case high
        case normal
    }

    private let lock = NSLock()
    private let sendQueue = DispatchQueue(label: "com.pebble.desktopkit.control.hid", qos: .userInteractive)
    private let pointerMinInterval: TimeInterval
    private let autoAssignSeq: Bool
    private let customEncoder: (@Sendable ([String: Any]) -> String?)?
    private var lastPointerSentAt: TimeInterval = 0
    private var pendingPointerPoint: (x: Double, y: Double, normalized: Bool)?
    private var pendingMovePayload: [String: Any]?
    private var pendingMoveTimer: DispatchWorkItem?
    private var highPriorityQueue: [[String: Any]] = []
    private var highHead: Int = 0
    private var normalPriorityQueue: [[String: Any]] = []
    private var normalHead: Int = 0
    private var isDraining: Bool = false
    private var inputSeq: UInt64 = 0
    private var sink: (@Sendable (String) -> Void)?

    public static let highPriorityTypes: Set<String> = [
        "input",
        "mouse_down", "mouse_up", "click", "double_click",
        "key_down", "key_up", "key", "hotkey", "type_text", "type", "paste",
        "scroll", "blur", "release_all", "refresh_stream",
    ]

    public init(
        pointerMinInterval: TimeInterval = 1.0 / 120.0,
        customEncoder: (@Sendable ([String: Any]) -> String?)? = nil,
        autoAssignSeq: Bool = true
    ) {
        self.pointerMinInterval = pointerMinInterval
        self.customEncoder = customEncoder
        self.autoAssignSeq = autoAssignSeq
    }

    public func setSink(_ sink: (@Sendable (String) -> Void)?) {
        lock.lock()
        self.sink = sink
        lock.unlock()
    }

    public func reset() {
        lock.lock()
        pendingMoveTimer?.cancel()
        pendingMoveTimer = nil
        pendingMovePayload = nil
        pendingPointerPoint = nil
        lastPointerSentAt = 0
        highPriorityQueue.removeAll()
        highHead = 0
        normalPriorityQueue.removeAll()
        normalHead = 0
        sink = nil
        lock.unlock()
    }

    public static func priority(for payload: [String: Any]) -> Priority {
        if let type = payload["type"] as? String, highPriorityTypes.contains(type) {
            return .high
        }
        return .normal
    }

    public func submitInput(
        _ payload: [String: Any],
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) {
        if let type = payload["type"] as? String, type == "mouse_move" {
            let coords: (x: Double, y: Double, normalized: Bool)?
            if let nx = payload["nx"] as? Double, let ny = payload["ny"] as? Double {
                coords = (nx, ny, true)
            } else if let x = payload["x"] as? Double, let y = payload["y"] as? Double {
                coords = (x, y, false)
            } else {
                coords = nil
            }
            if let coords {
                lock.lock()
                if now - lastPointerSentAt >= pointerMinInterval {
                    lastPointerSentAt = now
                    pendingPointerPoint = nil
                    pendingMoveTimer?.cancel()
                    pendingMoveTimer = nil
                    pendingMovePayload = nil
                    var enriched = payload
                    if coords.normalized {
                        enriched["nx"] = coords.x
                        enriched["ny"] = coords.y
                    } else {
                        enriched["x"] = coords.x
                        enriched["y"] = coords.y
                    }
                    enqueueLocked(enriched, priority: .high)
                } else {
                    pendingPointerPoint = coords
                    pendingMovePayload = payload
                    scheduleMoveFlushLocked()
                }
                lock.unlock()
                return
            }
        }

        // Zero-delay HID action: atomically flush any coalesced pointer move first, then enqueue high priority.
        let prio = Self.priority(for: payload)
        lock.lock()
        if prio == .high {
            flushPendingMoveLocked(now: now)
        }
        enqueueLocked(payload, priority: prio)
        lock.unlock()
    }

    public func submitControl(_ payload: [String: Any]) {
        let prio = Self.priority(for: payload)
        lock.lock()
        enqueueLocked(payload, priority: prio)
        lock.unlock()
    }

    /// Synchronously drains all currently queued items in strict priority order (high before normal)
    /// into the configured sink. Useful for deterministic unit tests and immediate flush before teardown.
    public func drainSynchronouslyForTesting() {
        while let text = dequeueNextSerialized() {
            lock.lock()
            let currentSink = sink
            lock.unlock()
            currentSink?(text)
        }
    }

    /// Enqueues without scheduling async drain (test helper to inspect priority ordering deterministically).
    public func enqueuePausedForTesting(_ payload: [String: Any]) {
        let prio = Self.priority(for: payload)
        lock.lock()
        isDraining = true // hold async drain
        if prio == .high {
            flushPendingMoveLocked(now: ProcessInfo.processInfo.systemUptime)
        }
        enqueueLocked(payload, priority: prio)
        lock.unlock()
    }

    private func scheduleMoveFlushLocked() {
        guard pendingMoveTimer == nil else { return }
        let work = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.lock.lock()
            self.pendingMoveTimer = nil
            self.flushPendingMoveLocked(now: ProcessInfo.processInfo.systemUptime)
            self.lock.unlock()
        }
        pendingMoveTimer = work
        sendQueue.asyncAfter(deadline: .now() + .milliseconds(16), execute: work)
    }

    private func flushPendingMoveLocked(now: TimeInterval) {
        pendingMoveTimer?.cancel()
        pendingMoveTimer = nil
        guard let pending = pendingMovePayload,
              let pt = pendingPointerPoint else { return }
        pendingPointerPoint = nil
        lastPointerSentAt = now
        var enriched = pending
        if pt.normalized {
            enriched["nx"] = pt.x
            enriched["ny"] = pt.y
        } else {
            enriched["x"] = pt.x
            enriched["y"] = pt.y
        }
        pendingMovePayload = nil
        enqueueLocked(enriched, priority: .high)
    }

    private func enqueueLocked(_ object: [String: Any], priority: Priority) {
        var enriched = object
        if autoAssignSeq && enriched["seq"] == nil {
            inputSeq += 1
            enriched["seq"] = inputSeq
        }
        switch priority {
        case .high:
            highPriorityQueue.append(enriched)
        case .normal:
            normalPriorityQueue.append(enriched)
        }
        if !isDraining {
            isDraining = true
            sendQueue.async { [weak self] in
                self?.drainLoop()
            }
        }
    }

    public static func serializeFastJSON(_ obj: [String: Any]) -> String? {
        guard let type = obj["type"] as? String else { return nil }
        let seq: UInt64?
        if let rawSeq = obj["seq"] {
            if let u = rawSeq as? UInt64 {
                seq = u
            } else if let i = rawSeq as? Int, i >= 0 {
                seq = UInt64(i)
            } else {
                return nil
            }
        } else {
            seq = nil
        }
        let seqBonus = seq == nil ? 0 : 1
        switch type {
        case "mouse_move":
            let buttons = obj["buttons"] as? Int
            let expectedCount = 3 + seqBonus + (buttons == nil ? 0 : 1)
            guard obj.count == expectedCount else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.mouseMove(nx: nx, ny: ny, buttons: buttons, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.mouseMove(x: x, y: y, buttons: buttons, seq: seq)
        case "mouse_down":
            guard obj.count == 4 + seqBonus,
                  let button = obj["button"] as? String else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.mouseDown(nx: nx, ny: ny, button: button, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.mouseDown(x: x, y: y, button: button, seq: seq)
        case "mouse_up":
            guard obj.count == 4 + seqBonus,
                  let button = obj["button"] as? String else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.mouseUp(nx: nx, ny: ny, button: button, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.mouseUp(x: x, y: y, button: button, seq: seq)
        case "click":
            guard obj.count == 4 + seqBonus,
                  let button = obj["button"] as? String else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.click(nx: nx, ny: ny, button: button, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.click(x: x, y: y, button: button, seq: seq)
        case "double_click":
            guard obj.count == 4 + seqBonus,
                  let button = obj["button"] as? String else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.doubleClick(nx: nx, ny: ny, button: button, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.doubleClick(x: x, y: y, button: button, seq: seq)
        case "scroll":
            guard obj.count == 5 + seqBonus,
                  let dx = obj["dx"] as? Int,
                  let dy = obj["dy"] as? Int else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.scroll(nx: nx, ny: ny, dx: dx, dy: dy, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.scroll(x: x, y: y, dx: dx, dy: dy, seq: seq)
        case "key", "key_down", "key_up":
            guard let key = obj["key"] as? String,
                  let modifiers = obj["modifiers"] as? [String] else { return nil }
            let code = obj["code"] as? String
            let expectedCount = 3 + seqBonus + (code == nil ? 0 : 1)
            guard obj.count == expectedCount else { return nil }
            if type == "key_down" {
                return DesktopFastControlEncoder.keyDown(key, code: code, modifiers: modifiers, seq: seq)
            } else if type == "key_up" {
                return DesktopFastControlEncoder.keyUp(key, code: code, modifiers: modifiers, seq: seq)
            }
            return DesktopFastControlEncoder.key(key, code: code, modifiers: modifiers, seq: seq)
        case "release_all":
            guard obj.count == 1 + seqBonus else { return nil }
            return DesktopFastControlEncoder.releaseAll(seq: seq)
        case "blur":
            guard obj.count == 1 + seqBonus else { return nil }
            if let seq {
                return "{\"type\":\"blur\",\"seq\":\(seq)}"
            }
            return "{\"type\":\"blur\"}"
        case "refresh_stream":
            guard obj.count == 2 + seqBonus,
                  let keyframe = obj["keyframe"] as? Bool else { return nil }
            if let seq {
                return "{\"type\":\"refresh_stream\",\"keyframe\":\(keyframe ? "true" : "false"),\"seq\":\(seq)}"
            }
            return "{\"type\":\"refresh_stream\",\"keyframe\":\(keyframe ? "true" : "false")}"
        case "ping":
            guard obj.count == 3,
                  let seq,
                  let ts = obj["ts"] as? Int64 else { return nil }
            return "{\"type\":\"ping\",\"seq\":\(seq),\"ts\":\(ts)}"
        default:
            return nil
        }
    }

    private func dequeueNextSerialized() -> String? {
        lock.lock()
        let nextObj: [String: Any]?
        if highHead < highPriorityQueue.count {
            nextObj = highPriorityQueue[highHead]
            highHead += 1
            if highHead == highPriorityQueue.count {
                highPriorityQueue.removeAll(keepingCapacity: true)
                highHead = 0
            } else if highHead >= 64 {
                highPriorityQueue.removeFirst(highHead)
                highHead = 0
            }
        } else if normalHead < normalPriorityQueue.count {
            nextObj = normalPriorityQueue[normalHead]
            normalHead += 1
            if normalHead == normalPriorityQueue.count {
                normalPriorityQueue.removeAll(keepingCapacity: true)
                normalHead = 0
            } else if normalHead >= 64 {
                normalPriorityQueue.removeFirst(normalHead)
                normalHead = 0
            }
        } else {
            isDraining = false
            nextObj = nil
        }
        lock.unlock()
        guard let obj = nextObj else { return nil }
        if let fast = Self.serializeFastJSON(obj) {
            return fast
        }
        if let customEncoder, let encoded = customEncoder(obj) {
            return encoded
        }
        guard let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8) else {
            return nil
        }
        return text
    }

    private func drainLoop() {
        while true {
            guard let text = dequeueNextSerialized() else { return }
            lock.lock()
            let currentSink = sink
            lock.unlock()
            currentSink?(text)
        }
    }
}
