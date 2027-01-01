// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopAdaptiveInput.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
import CoreGraphics

// MARK: - Pointer Button Bitmask

/// Bitmask helpers for mouse button state attached to pointer move payloads.
public enum DesktopPointerButtonMask: Sendable {
    public static let left: Int = 1 << 0
    public static let right: Int = 1 << 1
    public static let middle: Int = 1 << 2
    public static let back: Int = 1 << 3
    public static let forward: Int = 1 << 4

    public static func bit(for buttonName: String) -> Int {
        switch buttonName.lowercased() {
        case "left": return left
        case "right": return right
        case "middle": return middle
        case "back": return back
        case "forward": return forward
        default: return 0
        }
    }

    public static func bitmask(for heldButtons: Set<String>) -> Int {
        var mask = 0
        for btn in heldButtons {
            mask |= bit(for: btn)
        }
        return mask
    }

    public static func extractButtons(from event: [String: Any]) -> Int? {
        if let intVal = event["buttons"] as? Int {
            return intVal
        }
        if let num = event["buttons"] as? NSNumber {
            return num.intValue
        }
        return nil
    }
}

// MARK: - Adaptive Pointer Move Coalescer

/// Adaptive pointer coalescer shared across Pebble Apple clients:
/// - Hover cadence: 60Hz (`hoverInterval = 0.016`)
/// - Drag cadence: 125Hz (`dragInterval = 0.008`)
/// - Immediate flush on button-mask transitions so drag start/end never lag or drop
/// - Immediate bypass for stylus / Apple Pencil events
/// - `flushIfMoved(threshold:)` helper to emit a final pre-`mouse_up` move when pointer drifted
public struct DesktopAdaptiveMoveCoalescer {
    public let hoverInterval: TimeInterval
    public let dragInterval: TimeInterval
    public private(set) var lastSentAt: TimeInterval = -1000
    public private(set) var lastSentButtons: Int? = nil
    public private(set) var lastSentPoint: CGPoint? = nil
    public private(set) var pending: [String: Any]? = nil
    public private(set) var pendingButtons: Int? = nil

    public init(hoverInterval: TimeInterval = 0.016, dragInterval: TimeInterval = 0.008) {
        self.hoverInterval = hoverInterval
        self.dragInterval = dragInterval
    }

    public func interval(for buttons: Int?) -> TimeInterval {
        ((buttons ?? 0) != 0) ? dragInterval : hoverInterval
    }

    public mutating func reset() {
        pending = nil
        pendingButtons = nil
        lastSentAt = -1000
        lastSentButtons = nil
        lastSentPoint = nil
    }

    public mutating func clearPending() {
        pending = nil
        pendingButtons = nil
    }

    public mutating func recordSent(buttons: Int?, point: CGPoint? = nil, now: TimeInterval) {
        pending = nil
        pendingButtons = nil
        lastSentAt = now
        lastSentButtons = buttons
        if let point {
            lastSentPoint = point
        }
    }

    /// Enqueues a move payload. Returns a payload to transmit immediately when:
    /// - `isStylus` is true (or payload carries stylus/pen metadata)
    /// - the button bitmask transitioned (e.g. hover -> drag or drag -> release)
    /// - the adaptive interval has elapsed and no earlier move is queued
    /// Otherwise coalesces into `pending` (summing `dx`/`dy` for relative moves) and returns `nil`.
    public mutating func enqueue(
        _ payload: [String: Any],
        now: TimeInterval,
        isStylus: Bool = false
    ) -> [String: Any]? {
        let curButtons = DesktopPointerButtonMask.extractButtons(from: payload)
        let stylusBypass = isStylus || Self.isStylusPayload(payload)
        let buttonTransitioned = (curButtons != nil && lastSentButtons != nil && curButtons != lastSentButtons)
            || (curButtons != nil && pendingButtons != nil && curButtons != pendingButtons)
        let minInterval = interval(for: curButtons)

        if stylusBypass || buttonTransitioned || (now - lastSentAt >= minInterval && pending == nil) {
            pending = nil
            pendingButtons = nil
            lastSentAt = now
            lastSentButtons = curButtons
            if let pt = Self.extractPoint(from: payload) {
                lastSentPoint = pt
            }
            return payload
        }

        if (payload["relative"] as? Bool) == true,
           let prev = pending,
           (prev["relative"] as? Bool) == true {
            var merged = payload
            let prevDx = (prev["dx"] as? NSNumber)?.doubleValue ?? 0
            let prevDy = (prev["dy"] as? NSNumber)?.doubleValue ?? 0
            let curDx = (payload["dx"] as? NSNumber)?.doubleValue ?? 0
            let curDy = (payload["dy"] as? NSNumber)?.doubleValue ?? 0
            merged["dx"] = prevDx + curDx
            merged["dy"] = prevDy + curDy
            pending = merged
            pendingButtons = curButtons
        } else {
            pending = payload
            pendingButtons = curButtons
        }
        return nil
    }

    public mutating func flush(now: TimeInterval) -> [String: Any]? {
        guard let item = pending else { return nil }
        let buttons = pendingButtons
        pending = nil
        pendingButtons = nil
        lastSentAt = now
        lastSentButtons = buttons
        if let pt = Self.extractPoint(from: item) {
            lastSentPoint = pt
        }
        return item
    }

    /// Flushes a queued pending move before `mouse_up` only if its coordinate moved beyond `threshold`
    /// relative to the last transmitted point. Always clears `pending`.
    public mutating func flushIfMoved(
        threshold: Double = 0.0005,
        now: TimeInterval
    ) -> [String: Any]? {
        guard let item = pending else { return nil }
        let buttons = pendingButtons
        pending = nil
        pendingButtons = nil

        if (item["relative"] as? Bool) == true {
            let dx = abs((item["dx"] as? NSNumber)?.doubleValue ?? 0)
            let dy = abs((item["dy"] as? NSNumber)?.doubleValue ?? 0)
            guard dx > threshold || dy > threshold else { return nil }
            lastSentAt = now
            lastSentButtons = buttons
            return item
        }

        if let nextPt = Self.extractPoint(from: item) {
            if let prev = lastSentPoint,
               abs(Double(nextPt.x - prev.x)) <= threshold,
               abs(Double(nextPt.y - prev.y)) <= threshold {
                return nil
            }
            lastSentPoint = nextPt
        }
        lastSentAt = now
        lastSentButtons = buttons
        return item
    }

    /// Checks whether an explicit final coordinate (e.g. at `mouse_up`) moved beyond `threshold`
    /// from the last sent coordinate. Clears any pending move and returns `point` if a final move should be emitted.
    public mutating func flushIfMoved(
        to point: CGPoint,
        threshold: Double = 0.0005,
        now: TimeInterval
    ) -> CGPoint? {
        pending = nil
        pendingButtons = nil
        if let prev = lastSentPoint {
            guard abs(Double(point.x - prev.x)) > threshold || abs(Double(point.y - prev.y)) > threshold else {
                return nil
            }
        }
        lastSentPoint = point
        lastSentAt = now
        return point
    }

    public func nextFlushDelay(now: TimeInterval) -> TimeInterval {
        let activeInterval = interval(for: pendingButtons)
        return max(0.001, activeInterval - (now - lastSentAt))
    }

    private static func isStylusPayload(_ payload: [String: Any]) -> Bool {
        if (payload["stylus"] as? Bool) == true { return true }
        if let pointerType = payload["pointerType"] as? String {
            let lower = pointerType.lowercased()
            if lower == "pen" || lower == "stylus" { return true }
        }
        if payload["pressure"] != nil { return true }
        return false
    }

    private static func extractPoint(from payload: [String: Any]) -> CGPoint? {
        if let nx = payload["nx"] as? Double, let ny = payload["ny"] as? Double {
            return CGPoint(x: nx, y: ny)
        }
        if let x = payload["x"] as? Double, let y = payload["y"] as? Double {
            return CGPoint(x: x, y: y)
        }
        if let nx = (payload["nx"] as? NSNumber)?.doubleValue,
           let ny = (payload["ny"] as? NSNumber)?.doubleValue {
            return CGPoint(x: nx, y: ny)
        }
        if let x = (payload["x"] as? NSNumber)?.doubleValue,
           let y = (payload["y"] as? NSNumber)?.doubleValue {
            return CGPoint(x: x, y: y)
        }
        return nil
    }
}

// MARK: - Zero-JSONSerialization Fast Control Encoder

/// Zero-`JSONSerialization` JSON string builders for hot-path desktop control messages.
public enum DesktopFastControlEncoder: Sendable {
    public static func mouseMove(
        x: Double,
        y: Double,
        buttons: Int? = nil,
        buttonsSet: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeMouseMove(xKey: "\"x\":", yKey: ",\"y\":", x: x, y: y, buttons: buttons, buttonsSet: buttonsSet, seq: seq)
    }

    public static func mouseMove(
        nx: Double,
        ny: Double,
        buttons: Int? = nil,
        buttonsSet: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeMouseMove(xKey: "\"nx\":", yKey: ",\"ny\":", x: nx, y: ny, buttons: buttons, buttonsSet: buttonsSet, seq: seq)
    }

    private static func encodeMouseMove(
        xKey: StaticString,
        yKey: StaticString,
        x: Double,
        y: Double,
        buttons: Int?,
        buttonsSet: Bool,
        seq: UInt64?
    ) -> String {
        String(unsafeUninitializedCapacity: 192) { buf in
            guard let base = buf.baseAddress else { return 0 }
            var pos = 0
            writeLiteral("{\"type\":\"mouse_move\",", to: base, pos: &pos)
            writeLiteral(xKey, to: base, pos: &pos)
            writeNumber(x, to: base, pos: &pos)
            writeLiteral(yKey, to: base, pos: &pos)
            writeNumber(y, to: base, pos: &pos)
            if let buttons {
                writeLiteral(",\"buttons\":", to: base, pos: &pos)
                writeInt(buttons, to: base, pos: &pos)
            }
            if buttonsSet {
                writeLiteral(",\"buttonsSet\":true", to: base, pos: &pos)
            }
            if let seq {
                writeLiteral(",\"seq\":", to: base, pos: &pos)
                writeUInt64(seq, to: base, pos: &pos)
            }
            base[pos] = 0x7D // '}'
            pos &+= 1
            return pos
        }
    }

    public static func mouseDown(
        x: Double,
        y: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "mouse_down", normalized: false, x: x, y: y, button: button, seq: seq)
    }

    public static func mouseDown(
        nx: Double,
        ny: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "mouse_down", normalized: true, x: nx, y: ny, button: button, seq: seq)
    }

    public static func mouseUp(
        x: Double,
        y: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "mouse_up", normalized: false, x: x, y: y, button: button, seq: seq)
    }

    public static func mouseUp(
        nx: Double,
        ny: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "mouse_up", normalized: true, x: nx, y: ny, button: button, seq: seq)
    }

    public static func click(
        x: Double,
        y: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "click", normalized: false, x: x, y: y, button: button, seq: seq)
    }

    public static func click(
        nx: Double,
        ny: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "click", normalized: true, x: nx, y: ny, button: button, seq: seq)
    }

    public static func doubleClick(
        x: Double,
        y: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "double_click", normalized: false, x: x, y: y, button: button, seq: seq)
    }

    public static func doubleClick(
        nx: Double,
        ny: Double,
        button: String = "left",
        seq: UInt64? = nil
    ) -> String {
        encodePointerButton(type: "double_click", normalized: true, x: nx, y: ny, button: button, seq: seq)
    }

    private static func encodePointerButton(
        type: String,
        normalized: Bool,
        x: Double,
        y: Double,
        button: String,
        seq: UInt64?
    ) -> String {
        var s = ""
        s.reserveCapacity(96)
        s += "{\"type\":\""
        s += type
        s += normalized ? "\",\"nx\":" : "\",\"x\":"
        appendNumber(x, to: &s)
        s += normalized ? ",\"ny\":" : ",\"y\":"
        appendNumber(y, to: &s)
        s += ",\"button\":\""
        appendEscaped(button, to: &s)
        s += "\""
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func scroll(
        x: Double,
        y: Double,
        dx: Int,
        dy: Int,
        scrollUnit: String? = nil,
        phase: String? = nil,
        momentumPhase: String? = nil,
        directionInverted: Bool? = nil,
        shift: Bool = false,
        ctrl: Bool = false,
        alt: Bool = false,
        meta: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeScroll(
            normalized: false,
            x: x,
            y: y,
            dx: Double(dx),
            dy: Double(dy),
            scrollUnit: scrollUnit,
            phase: phase,
            momentumPhase: momentumPhase,
            directionInverted: directionInverted,
            shift: shift,
            ctrl: ctrl,
            alt: alt,
            meta: meta,
            seq: seq
        )
    }

    public static func scroll(
        nx: Double,
        ny: Double,
        dx: Int,
        dy: Int,
        scrollUnit: String? = nil,
        phase: String? = nil,
        momentumPhase: String? = nil,
        directionInverted: Bool? = nil,
        shift: Bool = false,
        ctrl: Bool = false,
        alt: Bool = false,
        meta: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeScroll(
            normalized: true,
            x: nx,
            y: ny,
            dx: Double(dx),
            dy: Double(dy),
            scrollUnit: scrollUnit,
            phase: phase,
            momentumPhase: momentumPhase,
            directionInverted: directionInverted,
            shift: shift,
            ctrl: ctrl,
            alt: alt,
            meta: meta,
            seq: seq
        )
    }

    public static func scroll(
        x: Double,
        y: Double,
        dx: Double,
        dy: Double,
        scrollUnit: String? = nil,
        phase: String? = nil,
        momentumPhase: String? = nil,
        directionInverted: Bool? = nil,
        shift: Bool = false,
        ctrl: Bool = false,
        alt: Bool = false,
        meta: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeScroll(
            normalized: false,
            x: x,
            y: y,
            dx: dx,
            dy: dy,
            scrollUnit: scrollUnit,
            phase: phase,
            momentumPhase: momentumPhase,
            directionInverted: directionInverted,
            shift: shift,
            ctrl: ctrl,
            alt: alt,
            meta: meta,
            seq: seq
        )
    }

    public static func scroll(
        nx: Double,
        ny: Double,
        dx: Double,
        dy: Double,
        scrollUnit: String? = nil,
        phase: String? = nil,
        momentumPhase: String? = nil,
        directionInverted: Bool? = nil,
        shift: Bool = false,
        ctrl: Bool = false,
        alt: Bool = false,
        meta: Bool = false,
        seq: UInt64? = nil
    ) -> String {
        encodeScroll(
            normalized: true,
            x: nx,
            y: ny,
            dx: dx,
            dy: dy,
            scrollUnit: scrollUnit,
            phase: phase,
            momentumPhase: momentumPhase,
            directionInverted: directionInverted,
            shift: shift,
            ctrl: ctrl,
            alt: alt,
            meta: meta,
            seq: seq
        )
    }

    private static func encodeScroll(
        normalized: Bool,
        x: Double,
        y: Double,
        dx: Double,
        dy: Double,
        scrollUnit: String?,
        phase: String?,
        momentumPhase: String?,
        directionInverted: Bool?,
        shift: Bool,
        ctrl: Bool,
        alt: Bool,
        meta: Bool,
        seq: UInt64?
    ) -> String {
        let hasUnit = scrollUnit.map { !$0.isEmpty } ?? false
        let hasPhase = phase.map { !$0.isEmpty } ?? false
        let hasMomentum = momentumPhase.map { !$0.isEmpty } ?? false
        let hasExtra = hasUnit || hasPhase || hasMomentum || directionInverted != nil || shift || ctrl || alt || meta
        if !hasExtra {
            let xKey: StaticString = normalized ? "\"nx\":" : "\"x\":"
            let yKey: StaticString = normalized ? ",\"ny\":" : ",\"y\":"
            return String(unsafeUninitializedCapacity: 192) { buf in
                guard let base = buf.baseAddress else { return 0 }
                var pos = 0
                writeLiteral("{\"type\":\"scroll\",", to: base, pos: &pos)
                writeLiteral(xKey, to: base, pos: &pos)
                writeNumber(x, to: base, pos: &pos)
                writeLiteral(yKey, to: base, pos: &pos)
                writeNumber(y, to: base, pos: &pos)
                writeLiteral(",\"dx\":", to: base, pos: &pos)
                writeNumber(dx, to: base, pos: &pos)
                writeLiteral(",\"dy\":", to: base, pos: &pos)
                writeNumber(dy, to: base, pos: &pos)
                if let seq {
                    writeLiteral(",\"seq\":", to: base, pos: &pos)
                    writeUInt64(seq, to: base, pos: &pos)
                }
                base[pos] = 0x7D // '}'
                pos &+= 1
                return pos
            }
        }
        var s = normalized ? "{\"type\":\"scroll\",\"nx\":" : "{\"type\":\"scroll\",\"x\":"
        s.reserveCapacity(240)
        appendNumber(x, to: &s)
        s += normalized ? ",\"ny\":" : ",\"y\":"
        appendNumber(y, to: &s)
        s += ",\"dx\":"
        appendNumber(dx, to: &s)
        s += ",\"dy\":"
        appendNumber(dy, to: &s)
        if let scrollUnit, !scrollUnit.isEmpty {
            s += ",\"scrollUnit\":\""
            appendEscaped(scrollUnit, to: &s)
            s += "\""
        }
        if let phase, !phase.isEmpty {
            s += ",\"phase\":\""
            appendEscaped(phase, to: &s)
            s += "\""
        }
        if let momentumPhase, !momentumPhase.isEmpty {
            s += ",\"momentumPhase\":\""
            appendEscaped(momentumPhase, to: &s)
            s += "\""
        }
        if let directionInverted {
            s += directionInverted ? ",\"directionInverted\":true" : ",\"directionInverted\":false"
        }
        if shift { s += ",\"shift\":true" }
        if ctrl { s += ",\"ctrl\":true" }
        if alt { s += ",\"alt\":true" }
        if meta { s += ",\"meta\":true" }
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func systemAction(
        _ action: DesktopRemoteSystemAction,
        seq: UInt64? = nil
    ) -> String {
        gesture(action.rawValue, seq: seq)
    }

    public static func gesture(
        _ gesture: String,
        seq: UInt64? = nil
    ) -> String {
        var s = "{\"type\":\"gesture\",\"gesture\":\""
        s.reserveCapacity(64)
        appendEscaped(gesture, to: &s)
        s += "\""
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func pinchGesture(
        nx: Double? = nil,
        ny: Double? = nil,
        scale: Double,
        phase: String? = nil,
        seq: UInt64? = nil
    ) -> String {
        var s = "{\"type\":\"gesture\",\"gesture\":\"pinch\""
        s.reserveCapacity(112)
        if let nx, let ny {
            s += ",\"nx\":"
            appendNumber(nx, to: &s)
            s += ",\"ny\":"
            appendNumber(ny, to: &s)
        }
        s += ",\"scale\":"
        appendNumber(scale, to: &s)
        if let phase, !phase.isEmpty {
            s += ",\"phase\":\""
            appendEscaped(phase, to: &s)
            s += "\""
        }
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func key(
        _ key: String,
        code: String? = nil,
        modifiers: [String] = [],
        seq: UInt64? = nil
    ) -> String {
        encodeKeyEvent(type: "key", key: key, code: code, modifiers: modifiers, seq: seq)
    }

    public static func keyDown(
        _ key: String,
        code: String? = nil,
        modifiers: [String] = [],
        seq: UInt64? = nil
    ) -> String {
        encodeKeyEvent(type: "key_down", key: key, code: code, modifiers: modifiers, seq: seq)
    }

    public static func keyUp(
        _ key: String,
        code: String? = nil,
        modifiers: [String] = [],
        seq: UInt64? = nil
    ) -> String {
        encodeKeyEvent(type: "key_up", key: key, code: code, modifiers: modifiers, seq: seq)
    }

    public static func type(_ text: String, seq: UInt64? = nil) -> String {
        var s = "{\"type\":\"type\",\"text\":\""
        s.reserveCapacity(32 + text.utf8.count)
        appendEscaped(text, to: &s)
        s += "\""
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func paste(_ text: String, seq: UInt64? = nil) -> String {
        var s = "{\"type\":\"paste\",\"text\":\""
        s.reserveCapacity(32 + text.utf8.count)
        appendEscaped(text, to: &s)
        s += "\""
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    public static func releaseAll(seq: UInt64? = nil) -> String {
        if let seq {
            return "{\"type\":\"release_all\",\"seq\":\(seq)}"
        }
        return "{\"type\":\"release_all\"}"
    }

    /// RFC 8259 JSON string escaping without Foundation `JSONSerialization`.
    public static func escapeJSONString(_ value: String) -> String {
        if value.utf8.allSatisfy({ $0 >= 0x20 && $0 != 0x22 && $0 != 0x5C }) {
            return value
        }
        var out = ""
        out.reserveCapacity(value.utf8.count)
        appendEscaped(value, to: &out)
        return out
    }

    // MARK: Internal Encoding Helpers

    private static func encodeKeyEvent(
        type: String,
        key: String,
        code: String?,
        modifiers: [String],
        seq: UInt64?
    ) -> String {
        var s = "{\"type\":\""
        s.reserveCapacity(80)
        s += type
        s += "\",\"key\":\""
        appendEscaped(key, to: &s)
        s += "\""
        if let code {
            s += ",\"code\":\""
            appendEscaped(code, to: &s)
            s += "\""
        }
        if !modifiers.isEmpty {
            s += ",\"modifiers\":["
            for (idx, mod) in modifiers.enumerated() {
                if idx > 0 { s += "," }
                s += "\""
                appendEscaped(mod, to: &s)
                s += "\""
            }
            s += "]"
        }
        appendSeq(seq, to: &s)
        s += "}"
        return s
    }

    @inline(__always)
    private static func writeLiteral(_ literal: StaticString, to base: UnsafeMutablePointer<UInt8>, pos: inout Int) {
        let len = literal.utf8CodeUnitCount
        base.advanced(by: pos).update(from: literal.utf8Start, count: len)
        pos &+= len
    }

    @inline(__always)
    private static func writeUInt64(_ value: UInt64, to base: UnsafeMutablePointer<UInt8>, pos: inout Int) {
        if value == 0 {
            base[pos] = 0x30
            pos &+= 1
            return
        }
        var n = value
        let start = pos
        while n > 0 {
            base[pos] = UInt8(0x30 &+ (n % 10))
            pos &+= 1
            n /= 10
        }
        var lo = start
        var hi = pos &- 1
        while lo < hi {
            let tmp = base[lo]
            base[lo] = base[hi]
            base[hi] = tmp
            lo &+= 1
            hi &-= 1
        }
    }

    @inline(__always)
    private static func writeInt(_ value: Int, to base: UnsafeMutablePointer<UInt8>, pos: inout Int) {
        if value < 0 {
            base[pos] = 0x2D // '-'
            pos &+= 1
            writeUInt64(UInt64(value.magnitude), to: base, pos: &pos)
        } else {
            writeUInt64(UInt64(value), to: base, pos: &pos)
        }
    }

    @inline(__always)
    private static func writeNumber(_ value: Double, to base: UnsafeMutablePointer<UInt8>, pos: inout Int) {
        guard value.isFinite, value != 0 else {
            base[pos] = 0x30
            pos &+= 1
            return
        }
        let scaled = value * 100_000.0
        if scaled >= -9e14 && scaled <= 9e14 {
            let rounded = scaled.rounded()
            if abs(scaled - rounded) < 1e-6 {
                var mag = Int64(rounded)
                if mag == 0 {
                    base[pos] = 0x30
                    pos &+= 1
                    return
                }
                if mag < 0 {
                    base[pos] = 0x2D
                    pos &+= 1
                    mag = -mag
                }
                let whole = UInt64(mag / 100_000)
                var frac = Int(mag % 100_000)
                writeUInt64(whole, to: base, pos: &pos)
                if frac != 0 {
                    base[pos] = 0x2E // '.'
                    pos &+= 1
                    var digits = 5
                    while frac % 10 == 0 {
                        frac /= 10
                        digits &-= 1
                    }
                    let start = pos
                    pos &+= digits
                    var idx = pos &- 1
                    for _ in 0..<digits {
                        base[idx] = UInt8(0x30 &+ (frac % 10))
                        frac /= 10
                        idx &-= 1
                    }
                    _ = start
                }
                return
            }
        }
        let fallback = String(value)
        for b in fallback.utf8 {
            base[pos] = b
            pos &+= 1
        }
    }

    @inline(__always)
    private static func appendUInt64(_ value: UInt64, to out: inout String) {
        if value < 10 {
            out.unicodeScalars.append(UnicodeScalar(UInt32(0x30 + value))!)
            return
        }
        var buf: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8,
                  UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8,
                  UInt8, UInt8, UInt8, UInt8) = (0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0)
        withUnsafeMutableBytes(of: &buf) { raw in
            var idx = 20
            var n = value
            while n > 0 {
                idx &-= 1
                raw[idx] = UInt8(0x30 &+ (n % 10))
                n /= 10
            }
            let slice = UnsafeBufferPointer(
                start: raw.baseAddress!.assumingMemoryBound(to: UInt8.self).advanced(by: idx),
                count: 20 - idx
            )
            out.append(contentsOf: String(decoding: slice, as: UTF8.self))
        }
    }

    @inline(__always)
    private static func appendInt(_ value: Int, to out: inout String) {
        if value < 0 {
            out += "-"
            appendUInt64(UInt64(value.magnitude), to: &out)
        } else {
            appendUInt64(UInt64(value), to: &out)
        }
    }

    @inline(__always)
    private static func appendNumber(_ value: Double, to out: inout String) {
        guard value.isFinite else {
            out += "0"
            return
        }
        // Fast path for exact integer or [0, 1] normalized coordinates up to 5 decimals
        if value == 0 {
            out += "0"
            return
        }
        let scaled = value * 100_000.0
        if scaled >= -9e14 && scaled <= 9e14 {
            let rounded = scaled.rounded()
            if abs(scaled - rounded) < 1e-6 {
                var mag = Int64(rounded)
                if mag == 0 {
                    out += "0"
                    return
                }
                if mag < 0 {
                    out += "-"
                    mag = -mag
                }
                let whole = UInt64(mag / 100_000)
                var frac = Int(mag % 100_000)
                appendUInt64(whole, to: &out)
                if frac != 0 {
                    out += "."
                    var digits = 5
                    while frac % 10 == 0 {
                        frac /= 10
                        digits -= 1
                    }
                    var div = 1
                    for _ in 1..<digits { div *= 10 }
                    while div > 0 {
                        let d = (frac / div) % 10
                        out.unicodeScalars.append(UnicodeScalar(UInt32(0x30 + d))!)
                        div /= 10
                    }
                }
                return
            }
        }
        out += String(value)
    }

    @inline(__always)
    private static func appendSeq(_ seq: UInt64?, to out: inout String) {
        if let seq {
            out += ",\"seq\":"
            appendUInt64(seq, to: &out)
        }
    }

    @inline(__always)
    private static func appendEscaped(_ value: String, to out: inout String) {
        if value.utf8.allSatisfy({ $0 >= 0x20 && $0 != 0x22 && $0 != 0x5C }) {
            out += value
            return
        }
        for scalar in value.unicodeScalars {
            switch scalar.value {
            case 0x22: out += "\\\""
            case 0x5C: out += "\\\\"
            case 0x08: out += "\\b"
            case 0x0C: out += "\\f"
            case 0x0A: out += "\\n"
            case 0x0D: out += "\\r"
            case 0x09: out += "\\t"
            case 0x00..<0x20:
                let hex = String(scalar.value, radix: 16, uppercase: false)
                out += "\\u00"
                if hex.count == 1 { out += "0" }
                out += hex
            default:
                out.unicodeScalars.append(scalar)
            }
        }
    }
}

// MARK: - Input Backpressure & Release-All Guard

/// Tracks `input_overloaded` move suppression backoff (`0.25s`), blocking error suppression,
/// and `release_all` requirements across reconnects and focus loss.
public struct DesktopInputBackpressureGuard: Sendable {
    public static let defaultOverloadBackoffSeconds: TimeInterval = 0.25
    public static let blockingErrorCodes: Set<String> = [
        "input_overloaded",
        "control_held",
        "target_offline",
        "input_disabled",
        "accessibility_denied",
    ]

    public let overloadBackoffSeconds: TimeInterval
    public private(set) var moveBackoffUntil: TimeInterval = 0
    public private(set) var moveSuppressedByError: Bool = false
    public private(set) var needsReleaseAllOnReconnect: Bool = false
    public private(set) var needsReleaseAllOnFocusLoss: Bool = false
    public private(set) var inputResetSeq: Int = 0

    public init(overloadBackoffSeconds: TimeInterval = DesktopInputBackpressureGuard.defaultOverloadBackoffSeconds) {
        self.overloadBackoffSeconds = max(0, overloadBackoffSeconds)
    }

    public func isMoveSuppressed(now: TimeInterval) -> Bool {
        moveSuppressedByError || now < moveBackoffUntil
    }

    public func remainingBackoff(now: TimeInterval) -> TimeInterval {
        max(0, moveBackoffUntil - now)
    }

    /// Records a server input error code. Returns `true` if local held inputs should be reset.
    @discardableResult
    public mutating func recordInputError(code: String, now: TimeInterval) -> Bool {
        if code == "input_overloaded" {
            moveBackoffUntil = now + overloadBackoffSeconds
            inputResetSeq += 1
            return true
        }
        if Self.blockingErrorCodes.contains(code) {
            moveSuppressedByError = true
            inputResetSeq += 1
            return true
        }
        return false
    }

    /// Clears error suppression after a successful `input_ack` (`ok: true`).
    public mutating func recordAckOK() {
        moveSuppressedByError = false
        moveBackoffUntil = 0
    }

    /// Clears sticky error suppression when the user initiates an explicit discrete action
    /// (mouse down, click, or key press). Active `input_overloaded` timed backoff still applies.
    public mutating func recordExplicitAction() {
        moveSuppressedByError = false
    }

    public mutating func markTransportDropped() {
        needsReleaseAllOnReconnect = true
        inputResetSeq += 1
    }

    public mutating func markFocusLost() {
        needsReleaseAllOnFocusLoss = true
        inputResetSeq += 1
    }

    public mutating func consumeReleaseAllOnReconnect() -> Bool {
        guard needsReleaseAllOnReconnect else { return false }
        needsReleaseAllOnReconnect = false
        return true
    }

    public mutating func consumeReleaseAllOnFocusLoss() -> Bool {
        guard needsReleaseAllOnFocusLoss else { return false }
        needsReleaseAllOnFocusLoss = false
        return true
    }

    public mutating func reset() {
        moveBackoffUntil = 0
        moveSuppressedByError = false
        needsReleaseAllOnReconnect = false
        needsReleaseAllOnFocusLoss = false
    }
}

// MARK: - Canonical macOS KeyCode -> Web DOM Key Mapper

/// Maps macOS hardware virtual `keyCode` (`UInt16`) + characters to canonical Web DOM
/// `key` and `code` names so `DesktopShortcutMapper.translate(...)` works accurately
/// for macOS -> Windows/Linux without X11 key-name mismatches.
public enum DesktopMacKeyCodeMapper: Sendable {
    public struct MappedKey: Equatable, Sendable {
        public let key: String
        public let code: String
        public let isSpecial: Bool

        public init(key: String, code: String, isSpecial: Bool) {
            self.key = key
            self.code = code
            self.isSpecial = isSpecial
        }
    }

    /// Returns canonical Web DOM `(key, code)` for a macOS hardware `keyCode` and optional characters.
    public static func map(
        keyCode: UInt16,
        characters: String? = nil,
        charactersIgnoringModifiers: String? = nil
    ) -> MappedKey? {
        if let special = specialKey(for: keyCode) {
            return special
        }
        if let modifier = modifierKey(for: keyCode) {
            return modifier
        }
        let cleaned = cleanCharacters(charactersIgnoringModifiers ?? characters)
        if let physical = physicalKey(for: keyCode) {
            let resolvedKey = cleaned.isEmpty ? physical.key : cleaned
            return MappedKey(key: resolvedKey, code: physical.code, isSpecial: false)
        }
        if !cleaned.isEmpty {
            return MappedKey(key: cleaned, code: fallbackDOMCode(for: cleaned), isSpecial: false)
        }
        return nil
    }

    /// Convenience helper returning just the canonical Web DOM `key` name.
    public static func keyName(
        for keyCode: UInt16,
        characters: String? = nil,
        charactersIgnoringModifiers: String? = nil
    ) -> String? {
        map(keyCode: keyCode, characters: characters, charactersIgnoringModifiers: charactersIgnoringModifiers)?.key
    }

    /// Convenience helper returning just the canonical Web DOM `code` (e.g. `ArrowLeft`, `MetaLeft`, `KeyC`).
    public static func domCode(for keyCode: UInt16) -> String? {
        if let special = specialKey(for: keyCode) { return special.code }
        if let modifier = modifierKey(for: keyCode) { return modifier.code }
        if let physical = physicalKey(for: keyCode) { return physical.code }
        return nil
    }

    public static func isSpecialKeyCode(_ keyCode: UInt16) -> Bool {
        specialKey(for: keyCode) != nil
    }

    public static func modifierCode(for keyCode: UInt16) -> String? {
        modifierKey(for: keyCode)?.code
    }

    // MARK: KeyCode Tables

    private static func specialKey(for keyCode: UInt16) -> MappedKey? {
        switch keyCode {
        case 36: return MappedKey(key: "Enter", code: "Enter", isSpecial: true)
        case 76: return MappedKey(key: "Enter", code: "NumpadEnter", isSpecial: true)
        case 48: return MappedKey(key: "Tab", code: "Tab", isSpecial: true)
        case 49: return MappedKey(key: "Space", code: "Space", isSpecial: true)
        case 51: return MappedKey(key: "Backspace", code: "Backspace", isSpecial: true)
        case 53: return MappedKey(key: "Escape", code: "Escape", isSpecial: true)
        case 115: return MappedKey(key: "Home", code: "Home", isSpecial: true)
        case 116: return MappedKey(key: "PageUp", code: "PageUp", isSpecial: true)
        case 117: return MappedKey(key: "Delete", code: "Delete", isSpecial: true)
        case 119: return MappedKey(key: "End", code: "End", isSpecial: true)
        case 121: return MappedKey(key: "PageDown", code: "PageDown", isSpecial: true)
        case 123: return MappedKey(key: "ArrowLeft", code: "ArrowLeft", isSpecial: true)
        case 124: return MappedKey(key: "ArrowRight", code: "ArrowRight", isSpecial: true)
        case 125: return MappedKey(key: "ArrowDown", code: "ArrowDown", isSpecial: true)
        case 126: return MappedKey(key: "ArrowUp", code: "ArrowUp", isSpecial: true)
        case 122: return MappedKey(key: "F1", code: "F1", isSpecial: true)
        case 120: return MappedKey(key: "F2", code: "F2", isSpecial: true)
        case 99: return MappedKey(key: "F3", code: "F3", isSpecial: true)
        case 118: return MappedKey(key: "F4", code: "F4", isSpecial: true)
        case 96: return MappedKey(key: "F5", code: "F5", isSpecial: true)
        case 97: return MappedKey(key: "F6", code: "F6", isSpecial: true)
        case 98: return MappedKey(key: "F7", code: "F7", isSpecial: true)
        case 100: return MappedKey(key: "F8", code: "F8", isSpecial: true)
        case 101: return MappedKey(key: "F9", code: "F9", isSpecial: true)
        case 109: return MappedKey(key: "F10", code: "F10", isSpecial: true)
        case 103: return MappedKey(key: "F11", code: "F11", isSpecial: true)
        case 111: return MappedKey(key: "F12", code: "F12", isSpecial: true)
        default: return nil
        }
    }

    private static func modifierKey(for keyCode: UInt16) -> MappedKey? {
        switch keyCode {
        case 55: return MappedKey(key: "Meta", code: "MetaLeft", isSpecial: true)
        case 54: return MappedKey(key: "Meta", code: "MetaRight", isSpecial: true)
        case 56: return MappedKey(key: "Shift", code: "ShiftLeft", isSpecial: true)
        case 60: return MappedKey(key: "Shift", code: "ShiftRight", isSpecial: true)
        case 59: return MappedKey(key: "Control", code: "ControlLeft", isSpecial: true)
        case 62: return MappedKey(key: "Control", code: "ControlRight", isSpecial: true)
        case 58: return MappedKey(key: "Alt", code: "AltLeft", isSpecial: true)
        case 61: return MappedKey(key: "Alt", code: "AltRight", isSpecial: true)
        case 57: return MappedKey(key: "CapsLock", code: "CapsLock", isSpecial: true)
        default: return nil
        }
    }

    private static func physicalKey(for keyCode: UInt16) -> (key: String, code: String)? {
        switch keyCode {
        case 0: return ("a", "KeyA")
        case 1: return ("s", "KeyS")
        case 2: return ("d", "KeyD")
        case 3: return ("f", "KeyF")
        case 4: return ("h", "KeyH")
        case 5: return ("g", "KeyG")
        case 6: return ("z", "KeyZ")
        case 7: return ("x", "KeyX")
        case 8: return ("c", "KeyC")
        case 9: return ("v", "KeyV")
        case 11: return ("b", "KeyB")
        case 12: return ("q", "KeyQ")
        case 13: return ("w", "KeyW")
        case 14: return ("e", "KeyE")
        case 15: return ("r", "KeyR")
        case 16: return ("y", "KeyY")
        case 17: return ("t", "KeyT")
        case 18: return ("1", "Digit1")
        case 19: return ("2", "Digit2")
        case 20: return ("3", "Digit3")
        case 21: return ("4", "Digit4")
        case 22: return ("6", "Digit6")
        case 23: return ("5", "Digit5")
        case 24: return ("=", "Equal")
        case 25: return ("9", "Digit9")
        case 26: return ("7", "Digit7")
        case 27: return ("-", "Minus")
        case 28: return ("8", "Digit8")
        case 29: return ("0", "Digit0")
        case 30: return ("]", "BracketRight")
        case 31: return ("o", "KeyO")
        case 32: return ("u", "KeyU")
        case 33: return ("[", "BracketLeft")
        case 34: return ("i", "KeyI")
        case 35: return ("p", "KeyP")
        case 37: return ("l", "KeyL")
        case 38: return ("j", "KeyJ")
        case 39: return ("'", "Quote")
        case 40: return ("k", "KeyK")
        case 41: return (";", "Semicolon")
        case 42: return ("\\", "Backslash")
        case 43: return (",", "Comma")
        case 44: return ("/", "Slash")
        case 45: return ("n", "KeyN")
        case 46: return ("m", "KeyM")
        case 47: return (".", "Period")
        case 50: return ("`", "Backquote")
        default: return nil
        }
    }

    private static func cleanCharacters(_ raw: String?) -> String {
        guard let raw, !raw.isEmpty else { return "" }
        return raw.trimmingCharacters(in: .controlCharacters)
    }

    private static func fallbackDOMCode(for char: String) -> String {
        guard char.count == 1, let scalar = char.uppercased().unicodeScalars.first else {
            return char
        }
        if scalar.value >= 65 && scalar.value <= 90 {
            return "Key\(Character(scalar))"
        }
        if scalar.value >= 48 && scalar.value <= 57 {
            return "Digit\(Character(scalar))"
        }
        return char
    }
}
