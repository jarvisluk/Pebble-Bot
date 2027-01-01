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

    /// FIFO fallback when a legacy server replies to `ping` without echoing `seq` or `clientTs`.
    /// Pops the oldest non-expired pending ping and returns the local monotonic round-trip time in ms.
    public mutating func recordUnmatchedPong(now: TimeInterval) -> Int? {
        prune(now: now)
        guard !pending.isEmpty else { return nil }
        var oldestKey: UInt64 = 0
        var oldestTs: TimeInterval = .greatestFiniteMagnitude
        for (seq, sentAt) in pending where sentAt < oldestTs {
            oldestTs = sentAt
            oldestKey = seq
        }
        guard oldestTs < .greatestFiniteMagnitude else { return nil }
        pending.removeValue(forKey: oldestKey)
        if pending.isEmpty {
            oldestSentAt = .greatestFiniteMagnitude
        } else {
            recomputeOldest()
        }
        return max(0, Int(((now - oldestTs) * 1000.0).rounded()))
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

    private static let typePongCompactUTF8: [UInt8] = Array("\"type\":\"pong\"".utf8)
    private static let typePongSpacedUTF8: [UInt8] = Array("\"type\": \"pong\"".utf8)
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

    /// Strict zero-copy fast parser for `pong` messages that keeps echoed `"clientTs"` strictly
    /// separate from host wall-clock `"ts"` so clients never subtract host time from local time.
    public static func parsePongFast(_ text: String) -> (seq: UInt64?, clientTs: Int64?, serverTs: Int64?)? {
        guard text.contains("\"pong\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard buf.count >= 15 else { return nil }
            guard findUTF8Needle(typePongCompactUTF8, in: buf) != nil
                || findUTF8Needle(typePongSpacedUTF8, in: buf) != nil else { return nil }
            let seq = parseUInt64After(seqKeyUTF8, in: buf)
            let clientTs = parseUInt64After(clientTsKeyUTF8, in: buf).map { Int64(bitPattern: $0) }
            let serverTsRaw = parseUInt64After(tsKeyUTF8, in: buf).map { Int64(bitPattern: $0) }
            let serverTs = (serverTsRaw ?? 0) > 0 ? serverTsRaw : nil
            return (seq, clientTs, serverTs)
        }
    }

    /// Strict zero-copy fast parser extracting only the echoed `"clientTs"` field from a `pong` message
    /// (never falling back to host wall-clock `"ts"`).
    public static func parsePongClientTsFast(_ text: String) -> Int64? {
        parsePongFast(text)?.clientTs
    }

    /// Computes true round-trip latency (ms) using same-source local timestamps.
    /// Prefers server-echoed `clientTs` (`nowMs - clientTs`); falls back to `fallbackSentMs` only
    /// when a legacy server did not echo `clientTs`. Returns `nil` when no valid sample is available
    /// so UI layers display `--`/`—` instead of `0 ms`.
    public static func computePongRttMs(
        clientTs: Int64?,
        nowMs: Int64,
        fallbackSentMs: Int64? = nil,
        maxPlausibleMs: Int64 = 60_000
    ) -> Int? {
        if let clientTs, clientTs > 0 {
            let diff = nowMs - clientTs
            if diff >= 0 && diff <= maxPlausibleMs {
                return Int(diff)
            }
            return nil
        }
        if let fallbackSentMs, fallbackSentMs > 0 {
            let diff = nowMs - fallbackSentMs
            if diff >= 0 && diff <= maxPlausibleMs {
                return Int(diff)
            }
        }
        return nil
    }

    /// Zero-copy fast parser extracting the host wall-clock `"ts"` field (Unix ms) from a `pong` message
    /// for NTP-style clock-offset calibration.
    public static func parsePongServerTsFast(_ text: String) -> Int64? {
        guard text.contains("\"pong\"") else { return nil }
        var mutableText = text
        return mutableText.withUTF8 { buf in
            guard buf.count >= 15, let tsRaw = parseUInt64After(tsKeyUTF8, in: buf) else { return nil }
            let ts = Int64(bitPattern: tsRaw)
            return ts > 0 ? ts : nil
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
    private var pendingMoveTimer: DispatchSourceTimer?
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
        "scroll", "gesture", "blur", "release_all", "refresh_stream",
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
                    scheduleMoveFlushLocked(now: now)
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

    private func scheduleMoveFlushLocked(now: TimeInterval) {
        guard pendingMoveTimer == nil else { return }
        let remaining = max(0.001, pointerMinInterval - (now - lastPointerSentAt))
        let timer = DispatchSource.makeTimerSource(flags: .strict, queue: sendQueue)
        timer.schedule(deadline: .now() + remaining, leeway: .microseconds(250))
        timer.setEventHandler { [weak self] in
            guard let self else { return }
            self.lock.lock()
            self.pendingMoveTimer?.cancel()
            self.pendingMoveTimer = nil
            self.flushPendingMoveLocked(now: ProcessInfo.processInfo.systemUptime)
            self.lock.unlock()
        }
        pendingMoveTimer = timer
        timer.resume()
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
            let hasButtonsSetKey = obj["buttonsSet"] != nil
            let buttonsSetFlag: Bool
            if hasButtonsSetKey {
                guard let b = obj["buttonsSet"] as? Bool, b else { return nil }
                buttonsSetFlag = true
            } else {
                buttonsSetFlag = false
            }
            let expectedCount = 3 + seqBonus + (buttons == nil ? 0 : 1) + (hasButtonsSetKey ? 1 : 0)
            guard obj.count == expectedCount else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.mouseMove(nx: nx, ny: ny, buttons: buttons, buttonsSet: buttonsSetFlag, seq: seq)
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.mouseMove(x: x, y: y, buttons: buttons, buttonsSet: buttonsSetFlag, seq: seq)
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
            guard let dxRaw = obj["dx"], let dx = Self.coerceScrollDouble(dxRaw),
                  let dyRaw = obj["dy"], let dy = Self.coerceScrollDouble(dyRaw) else { return nil }
            let scrollUnit = obj["scrollUnit"] as? String
            if obj["scrollUnit"] != nil && scrollUnit == nil { return nil }
            let phase = obj["phase"] as? String
            if obj["phase"] != nil && phase == nil { return nil }
            let momentumPhase = obj["momentumPhase"] as? String
            if obj["momentumPhase"] != nil && momentumPhase == nil { return nil }
            let directionInverted = obj["directionInverted"] as? Bool
            if obj["directionInverted"] != nil && directionInverted == nil { return nil }
            let shiftOpt = obj["shift"] as? Bool
            if obj["shift"] != nil && shiftOpt == nil { return nil }
            let ctrlOpt = obj["ctrl"] as? Bool
            if obj["ctrl"] != nil && ctrlOpt == nil { return nil }
            let altOpt = obj["alt"] as? Bool
            if obj["alt"] != nil && altOpt == nil { return nil }
            let metaOpt = obj["meta"] as? Bool
            if obj["meta"] != nil && metaOpt == nil { return nil }
            if shiftOpt == false || ctrlOpt == false || altOpt == false || metaOpt == false {
                return nil
            }
            let expectedCount = 5 + seqBonus
                + (scrollUnit == nil ? 0 : 1)
                + (phase == nil ? 0 : 1)
                + (momentumPhase == nil ? 0 : 1)
                + (directionInverted == nil ? 0 : 1)
                + (shiftOpt == nil ? 0 : 1)
                + (ctrlOpt == nil ? 0 : 1)
                + (altOpt == nil ? 0 : 1)
                + (metaOpt == nil ? 0 : 1)
            guard obj.count == expectedCount else { return nil }
            if let nx = obj["nx"] as? Double, let ny = obj["ny"] as? Double {
                return DesktopFastControlEncoder.scroll(
                    nx: nx,
                    ny: ny,
                    dx: dx,
                    dy: dy,
                    scrollUnit: scrollUnit,
                    phase: phase,
                    momentumPhase: momentumPhase,
                    directionInverted: directionInverted,
                    shift: shiftOpt ?? false,
                    ctrl: ctrlOpt ?? false,
                    alt: altOpt ?? false,
                    meta: metaOpt ?? false,
                    seq: seq
                )
            }
            guard let x = obj["x"] as? Double, let y = obj["y"] as? Double else { return nil }
            return DesktopFastControlEncoder.scroll(
                x: x,
                y: y,
                dx: dx,
                dy: dy,
                scrollUnit: scrollUnit,
                phase: phase,
                momentumPhase: momentumPhase,
                directionInverted: directionInverted,
                shift: shiftOpt ?? false,
                ctrl: ctrlOpt ?? false,
                alt: altOpt ?? false,
                meta: metaOpt ?? false,
                seq: seq
            )
        case "gesture":
            guard let gesture = obj["gesture"] as? String, !gesture.isEmpty else { return nil }
            if gesture == "pinch" {
                guard let scale = obj["scale"] as? Double, scale.isFinite else { return nil }
                let phase = obj["phase"] as? String
                let nx = obj["nx"] as? Double
                let ny = obj["ny"] as? Double
                if (nx == nil) != (ny == nil) { return nil }
                if let nx, !nx.isFinite { return nil }
                if let ny, !ny.isFinite { return nil }
                let expectedCount = 3 + seqBonus + (phase == nil ? 0 : 1) + (nx == nil ? 0 : 2)
                guard obj.count == expectedCount else { return nil }
                return DesktopFastControlEncoder.pinchGesture(
                    nx: nx,
                    ny: ny,
                    scale: scale,
                    phase: phase,
                    seq: seq
                )
            }
            guard obj.count == 2 + seqBonus else { return nil }
            return DesktopFastControlEncoder.gesture(gesture, seq: seq)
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
            guard let seq,
                  let ts = obj["ts"] as? Int64 else { return nil }
            if obj.count == 3 {
                return "{\"type\":\"ping\",\"seq\":\(seq),\"ts\":\(ts)}"
            }
            if obj.count == 4, let clientTs = obj["clientTs"] as? Int64 {
                return "{\"type\":\"ping\",\"seq\":\(seq),\"ts\":\(ts),\"clientTs\":\(clientTs)}"
            }
            return nil
        default:
            return nil
        }
    }

    private static func coerceScrollDouble(_ value: Any) -> Double? {
        if let d = value as? Double {
            guard d.isFinite else { return nil }
            return d == 0 ? 0 : d
        }
        if let i = value as? Int { return Double(i) }
        if let i32 = value as? Int32 { return Double(i32) }
        if let i64 = value as? Int64 { return Double(i64) }
        if let f = value as? Float {
            guard f.isFinite else { return nil }
            let d = Double(f)
            return d == 0 ? 0 : d
        }
        return nil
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

// MARK: - Canonical Input Error Guard (Reconnect Release-All & Overload Backoff)

/// Shared input reliability state machine for Desktop V2 control clients.
/// Guarantees two invariants across Pebble and Pebble Remote Desktop:
/// 1. After a transport drop, the next connected session emits `release_all` before new drags/clicks can stick.
/// 2. Transient `input_overloaded` backs off pointer moves for 250ms without resetting active drag `heldButtons`.
public struct DesktopControlInputGuard: Sendable {
    public static let inputOverloadBackoffSec: TimeInterval = 0.25
    public static let blockingInputErrorCodes: Set<String> = [
        "input_overloaded",
        "control_held",
        "target_offline",
        "input_disabled",
        "accessibility_denied",
    ]

    public enum BlockingErrorAction: Equatable, Sendable {
        case none
        case overloadBackoff
        case suppressAndReset
    }

    public private(set) var needsReleaseAllOnReconnect: Bool = false
    public private(set) var moveSuppressedByError: Bool = false
    public private(set) var moveBackoffUntil: TimeInterval = 0

    public init() {}

    public mutating func reset() {
        needsReleaseAllOnReconnect = false
        moveSuppressedByError = false
        moveBackoffUntil = 0
    }

    public mutating func handleTransportDropped() {
        needsReleaseAllOnReconnect = true
    }

    public mutating func consumeReconnectReleaseAll() -> Bool {
        guard needsReleaseAllOnReconnect else { return false }
        needsReleaseAllOnReconnect = false
        return true
    }

    public mutating func notePointerDown() {
        needsReleaseAllOnReconnect = false
    }

    public mutating func clearOnLiveOrAck() {
        moveSuppressedByError = false
        moveBackoffUntil = 0
    }

    public mutating func clearSuppressionOnAction(kind: String) {
        if moveSuppressedByError && (
            kind == "down" ||
            kind == "mouse_down" ||
            kind == "click" ||
            kind == "right_click" ||
            kind == "double_click" ||
            kind == "keydown" ||
            kind == "key_down" ||
            kind == "key"
        ) {
            moveSuppressedByError = false
        }
    }

    public func shouldAllowMove(now: TimeInterval) -> Bool {
        !moveSuppressedByError && now >= moveBackoffUntil
    }

    public mutating func handleBlockingInputError(code: String, now: TimeInterval) -> BlockingErrorAction {
        if code == "input_overloaded" {
            moveBackoffUntil = now + Self.inputOverloadBackoffSec
            // Transient overload backoff must not reset active drag heldButtons.
            return .overloadBackoff
        }
        if Self.blockingInputErrorCodes.contains(code) {
            moveSuppressedByError = true
            return .suppressAndReset
        }
        return .none
    }
}

// MARK: - Canonical Fast Control JSON Encoder & Event Normalizer

public enum DesktopControlJSONEncoder {
    public static func encode(_ obj: [String: Any]) -> String? {
        var out = ""
        out.reserveCapacity(192)
        if appendJSONObject(obj, to: &out, depth: 0) {
            return out
        }
        guard JSONSerialization.isValidJSONObject(obj),
              let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8) else { return nil }
        return text
    }

    private static func appendJSONEscapedString(_ s: String, to out: inout String) {
        out.append("\"")
        var needsEscape = false
        for b in s.utf8 {
            if b == 0x22 || b == 0x5C || b < 0x20 { needsEscape = true; break }
        }
        if !needsEscape {
            out.append(s)
            out.append("\"")
            return
        }
        for sc in s.unicodeScalars {
            switch sc.value {
            case 0x22: out.append("\\\"")
            case 0x5C: out.append("\\\\")
            case 0x08: out.append("\\b")
            case 0x0C: out.append("\\f")
            case 0x0A: out.append("\\n")
            case 0x0D: out.append("\\r")
            case 0x09: out.append("\\t")
            case 0x00..<0x20:
                let hex = String(sc.value, radix: 16, uppercase: false)
                out.append("\\u")
                if hex.count < 4 { out.append(String(repeating: "0", count: 4 - hex.count)) }
                out.append(hex)
            default:
                out.unicodeScalars.append(sc)
            }
        }
        out.append("\"")
    }

    private static func appendJSONValue(_ val: Any, to out: inout String, depth: Int) -> Bool {
        switch val {
        case let s as String:
            appendJSONEscapedString(s, to: &out)
            return true
        case let b as Bool:
            out.append(b ? "true" : "false")
            return true
        case let i as Int:
            out.append(String(i))
            return true
        case let i64 as Int64:
            out.append(String(i64))
            return true
        case let u64 as UInt64:
            out.append(String(u64))
            return true
        case let d as Double:
            guard d.isFinite else { return false }
            out.append(String(d))
            return true
        case let f as Float:
            guard f.isFinite else { return false }
            out.append(String(f))
            return true
        case let dict as [String: Any]:
            guard depth < 3 else { return false }
            return appendJSONObject(dict, to: &out, depth: depth + 1)
        case is NSNull:
            out.append("null")
            return true
        default:
            return false
        }
    }

    private static func appendJSONObject(_ dict: [String: Any], to out: inout String, depth: Int) -> Bool {
        out.append("{")
        var first = true
        for (k, v) in dict {
            if !first { out.append(",") }
            first = false
            appendJSONEscapedString(k, to: &out)
            out.append(":")
            if !appendJSONValue(v, to: &out, depth: depth) { return false }
        }
        out.append("}")
        return true
    }
}

public enum DesktopControlEventNormalizer {
    public static let coalescedMarkerKey = "_pebbleCoalesced"

    public static func normalizeV2Event(_ raw: [String: Any]) -> [String: Any] {
        let kind = raw["kind"] as? String
        let needsKindMap = (kind == "scroll" || kind == "type")
        let hasCoalesced = raw[coalescedMarkerKey] != nil
        let hasDeltaX = raw["deltaX"] != nil
        let hasDeltaY = raw["deltaY"] != nil
        if !needsKindMap && !hasCoalesced && !hasDeltaX && !hasDeltaY {
            return raw
        }
        var ev = raw
        if hasCoalesced { ev.removeValue(forKey: coalescedMarkerKey) }
        if needsKindMap {
            ev["kind"] = (kind == "scroll") ? "wheel" : "text"
        }
        if hasDeltaX {
            if ev["dx"] == nil, let dx = ev["deltaX"] { ev["dx"] = dx }
            ev.removeValue(forKey: "deltaX")
        }
        if hasDeltaY {
            if ev["dy"] == nil, let dy = ev["deltaY"] { ev["dy"] = dy }
            ev.removeValue(forKey: "deltaY")
        }
        return ev
    }
}
