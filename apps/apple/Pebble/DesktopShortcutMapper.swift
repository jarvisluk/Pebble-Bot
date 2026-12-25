// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopShortcutMapper.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

/// Keyboard shortcut remapping strategy between macOS/iOS clients and macOS/Windows/Linux hosts.
public enum DesktopKeyRemapMode: String, CaseIterable, Identifiable, Sendable {
    case auto = "auto"
    case swapCmdCtrl = "swap_cmd_ctrl"
    case raw = "raw"

    public var id: String { rawValue }

    /// Canonical i18n key for callers injecting localized mode labels.
    public var i18nKey: String {
        switch self {
        case .auto: return "deskKeyRemapAuto"
        case .swapCmdCtrl: return "deskKeyRemapSwap"
        case .raw: return "deskKeyRemapRaw"
        }
    }

    public var label: String {
        switch self {
        case .auto: return "Auto"
        case .swapCmdCtrl: return "Swap ⌘/⌃"
        case .raw: return "Raw"
        }
    }

    /// Resolves a localized label using a `(key, defaultValue)` lookup closure.
    public func localizedLabel(_ localize: (String, String) -> String) -> String {
        localize(i18nKey, label)
    }

    /// Resolves a localized label using an optional key lookup, falling back to `label`.
    public func label(localizedBy localize: (String) -> String?) -> String {
        if let value = localize(i18nKey), !value.isEmpty {
            return value
        }
        return label
    }
}

/// Smart cross-platform Cmd/Ctrl/Windows shortcut remapper shared by Pebble Apple apps.
public enum DesktopShortcutMapper {
    @inline(__always)
    private static func isASCIIWhitespace(_ b: UInt8) -> Bool {
        b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C
    }

    @inline(__always)
    private static func asciiLower(_ b: UInt8) -> UInt8 {
        (b >= 65 && b <= 90) ? (b &+ 32) : b
    }

    /// Zero-alloc UTF-8 trim + ASCII case-insensitive platform classifier.
    /// Returns `(isEmpty, isMac)` without bridging to NSString/CharacterSet.
    private static func classifyPlatform(_ raw: String) -> (isEmpty: Bool, isMac: Bool) {
        if raw.isEmpty { return (true, false) }
        // Fast path for already-canonical lowercase strings without whitespace.
        switch raw {
        case "darwin", "macos", "mac":
            return (false, true)
        case "windows", "linux":
            return (false, false)
        default:
            break
        }
        let utf8 = raw.utf8
        var start = utf8.startIndex
        var end = utf8.endIndex
        while start < end && isASCIIWhitespace(utf8[start]) {
            utf8.formIndex(after: &start)
        }
        while end > start {
            let prev = utf8.index(before: end)
            if isASCIIWhitespace(utf8[prev]) {
                end = prev
            } else {
                break
            }
        }
        if start == end {
            return (true, false)
        }
        // Check if any non-ASCII whitespace might exist at boundaries.
        if utf8[start] >= 0x80 || utf8[utf8.index(before: end)] >= 0x80 {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty { return (true, false) }
            let lower = trimmed.lowercased()
            return (false, lower == "darwin" || lower == "macos" || lower == "mac")
        }
        let slice = utf8[start..<end]
        let count = slice.count
        if count == 3 {
            var idx = start
            let b0 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b1 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b2 = asciiLower(utf8[idx])
            return (false, b0 == 0x6D && b1 == 0x61 && b2 == 0x63) // "mac"
        } else if count == 5 {
            var idx = start
            let b0 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b1 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b2 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b3 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b4 = asciiLower(utf8[idx])
            return (false, b0 == 0x6D && b1 == 0x61 && b2 == 0x63 && b3 == 0x6F && b4 == 0x73) // "macos"
        } else if count == 6 {
            var idx = start
            let b0 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b1 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b2 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b3 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b4 = asciiLower(utf8[idx]); utf8.formIndex(after: &idx)
            let b5 = asciiLower(utf8[idx])
            return (false, b0 == 0x64 && b1 == 0x61 && b2 == 0x72 && b3 == 0x77 && b4 == 0x69 && b5 == 0x6E) // "darwin"
        }
        return (false, false)
    }

    private static func equalFoldASCII(_ s: String, _ lowerTarget: StaticString) -> Bool {
        let utf8 = s.utf8
        guard utf8.count == lowerTarget.utf8CodeUnitCount else { return false }
        var idx = utf8.startIndex
        return lowerTarget.withUTF8Buffer { target in
            for i in 0..<target.count {
                if asciiLower(utf8[idx]) != target[i] { return false }
                utf8.formIndex(after: &idx)
            }
            return true
        }
    }

    private static func isMacShortcutKeyFromNonMac(_ key: String) -> Bool {
        guard key.utf8.count == 1, let b = key.utf8.first else { return false }
        switch asciiLower(b) {
        case 0x61, 0x63, 0x76, 0x78, 0x7A, 0x79, 0x73, 0x66, 0x67, 0x70, 0x72, 0x74, 0x77,
             0x6E, 0x6F, 0x6C, 0x6B, 0x62, 0x69, 0x75, 0x2B, 0x2D, 0x3D, 0x30, 0x2F, 0x5B, 0x5D:
            return true
        default:
            return false
        }
    }

    private static func isWordNavKey(_ key: String) -> Bool {
        key == "ArrowLeft" || key == "ArrowRight" || key == "Backspace" || key == "Delete"
    }

    public static func isRemoteMac(_ remotePlatform: String) -> Bool {
        classifyPlatform(remotePlatform).isMac
    }

    public static func shouldAutoSwapCmdCtrl(localPlatform: String = "darwin", remotePlatform: String) -> Bool {
        let remote = classifyPlatform(remotePlatform)
        guard !remote.isEmpty else { return false }
        return classifyPlatform(localPlatform).isMac != remote.isMac
    }

    public static func shouldSuppressStandaloneCommand(
        clientIsMac: Bool,
        remotePlatform: String,
        enabled: Bool
    ) -> Bool {
        shouldSuppressStandaloneCommand(
            clientIsMac: clientIsMac,
            remotePlatform: remotePlatform,
            mode: enabled ? .auto : .raw
        )
    }

    public static func shouldSuppressStandaloneCommand(
        clientIsMac: Bool,
        remotePlatform: String,
        mode: DesktopKeyRemapMode
    ) -> Bool {
        guard mode == .auto, clientIsMac else { return false }
        let remote = classifyPlatform(remotePlatform)
        guard !remote.isEmpty else { return false }
        return !remote.isMac
    }

    public static func translate(
        _ body: [String: Any],
        clientIsMac: Bool,
        remotePlatform: String,
        enabled: Bool
    ) -> [String: Any] {
        translate(
            body,
            clientIsMac: clientIsMac,
            remotePlatform: remotePlatform,
            mode: enabled ? .auto : .raw
        )
    }

    private static func parseModifiers(from body: [String: Any]) -> (hasModArray: Bool, ctrl: Bool, alt: Bool, meta: Bool, shift: Bool) {
        let modArray = body["modifiers"] as? [String]
        let hasModArray = modArray != nil
        let ctrlBool = body["ctrl"] as? Bool
        let altBool = body["alt"] as? Bool
        let metaBool = body["meta"] as? Bool
        let shiftBool = body["shift"] as? Bool

        if let c = ctrlBool, let a = altBool, let m = metaBool, let s = shiftBool {
            return (hasModArray, c, a, m, s)
        }

        var arrCtrl = false
        var arrAlt = false
        var arrMeta = false
        var arrShift = false
        if let mods = modArray {
            for m in mods {
                if equalFoldASCII(m, "control") || equalFoldASCII(m, "ctrl") {
                    arrCtrl = true
                } else if equalFoldASCII(m, "alt") || equalFoldASCII(m, "option") {
                    arrAlt = true
                } else if equalFoldASCII(m, "meta") || equalFoldASCII(m, "cmd") || equalFoldASCII(m, "command") {
                    arrMeta = true
                } else if equalFoldASCII(m, "shift") {
                    arrShift = true
                }
            }
        }
        return (
            hasModArray,
            ctrlBool ?? arrCtrl,
            altBool ?? arrAlt,
            metaBool ?? arrMeta,
            shiftBool ?? arrShift
        )
    }

    /// Translates key/modifier fields on both `kind`-keyed (`key`/`keydown`/`keyup`, boolean `ctrl`/`meta`/`alt`)
    /// and `type`-keyed (`key`/`key_down`/`key_up`, `modifiers: [String]`) payloads.
    public static func translate(
        _ body: [String: Any],
        clientIsMac: Bool,
        remotePlatform: String,
        mode: DesktopKeyRemapMode
    ) -> [String: Any] {
        guard mode != .raw else { return body }
        let eventKind = (body["kind"] as? String) ?? (body["type"] as? String) ?? ""
        let isKeyEvent = (eventKind == "key" || eventKind == "keydown" || eventKind == "keyup"
            || eventKind == "key_down" || eventKind == "key_up")

        switch mode {
        case .raw:
            return body

        case .auto:
            // Fast path: non-key events (e.g., 120Hz mouse_move/scroll) return immediately with 0 allocs.
            guard isKeyEvent else { return body }
            let key = (body["key"] as? String) ?? ""
            guard !key.isEmpty, key != "Meta", key != "Control", key != "Alt", key != "Shift" else {
                return body
            }
            let remote = classifyPlatform(remotePlatform)
            guard !remote.isEmpty else { return body }
            let remoteIsMac = remote.isMac
            if clientIsMac == remoteIsMac {
                return body
            }

            var (hasModArray, ctrl, alt, meta, shift) = parseModifiers(from: body)

            func writeModifiers(into out: inout [String: Any]) {
                if body["ctrl"] != nil || body["meta"] != nil || body["alt"] != nil {
                    if ctrl || body["ctrl"] != nil { out["ctrl"] = ctrl }
                    if alt || body["alt"] != nil { out["alt"] = alt }
                    if meta || body["meta"] != nil { out["meta"] = meta }
                }
                if hasModArray {
                    var arr: [String] = []
                    arr.reserveCapacity(4)
                    if meta { arr.append("Meta") }
                    if ctrl { arr.append("Control") }
                    if alt { arr.append("Alt") }
                    if shift { arr.append("Shift") }
                    out["modifiers"] = arr
                }
            }

            if clientIsMac && !remoteIsMac {
                if meta && !ctrl && !alt {
                    var out = body
                    switch key {
                    case "ArrowLeft":
                        out["key"] = "Home"; out["code"] = "Home"; meta = false
                    case "ArrowRight":
                        out["key"] = "End"; out["code"] = "End"; meta = false
                    case "ArrowUp":
                        out["key"] = "Home"; out["code"] = "Home"; ctrl = true; meta = false
                    case "ArrowDown":
                        out["key"] = "End"; out["code"] = "End"; ctrl = true; meta = false
                    case "Tab":
                        alt = true; meta = false
                    default:
                        ctrl = true; meta = false
                    }
                    writeModifiers(into: &out)
                    return out
                }
                if alt && !ctrl && !meta && isWordNavKey(key) {
                    var out = body
                    ctrl = true; alt = false
                    writeModifiers(into: &out)
                    return out
                }
                return body
            }

            // !clientIsMac && remoteIsMac
            if ctrl && !meta && !alt {
                if isWordNavKey(key) {
                    var out = body
                    alt = true; ctrl = false
                    writeModifiers(into: &out)
                    return out
                }
                if isMacShortcutKeyFromNonMac(key) {
                    var out = body
                    meta = true; ctrl = false
                    writeModifiers(into: &out)
                    return out
                }
            }
            return body

        case .swapCmdCtrl:
            let hasModArray = body["modifiers"] is [String]
            let hasModFlags = (body["ctrl"] != nil || body["meta"] != nil || hasModArray)
            guard isKeyEvent || hasModFlags else { return body }
            var (_, ctrl, alt, meta, shift) = parseModifiers(from: body)
            let needSwapMods = (ctrl != meta)
            let key = isKeyEvent ? (body["key"] as? String) : nil
            let needSwapKey = (key == "Meta" || key == "Control")
            guard needSwapMods || needSwapKey else { return body }

            var out = body
            if needSwapMods {
                let tmp = ctrl
                ctrl = meta
                meta = tmp
                if body["ctrl"] != nil || body["meta"] != nil || body["alt"] != nil {
                    if ctrl || body["ctrl"] != nil { out["ctrl"] = ctrl }
                    if alt || body["alt"] != nil { out["alt"] = alt }
                    if meta || body["meta"] != nil { out["meta"] = meta }
                }
                if hasModArray {
                    var arr: [String] = []
                    arr.reserveCapacity(4)
                    if meta { arr.append("Meta") }
                    if ctrl { arr.append("Control") }
                    if alt { arr.append("Alt") }
                    if shift { arr.append("Shift") }
                    out["modifiers"] = arr
                }
            }
            if let key {
                if key == "Meta" {
                    out["key"] = "Control"
                    if let code = body["code"] as? String {
                        if code == "MetaLeft" {
                            out["code"] = "ControlLeft"
                        } else if code == "MetaRight" {
                            out["code"] = "ControlRight"
                        }
                    }
                } else if key == "Control" {
                    out["key"] = "Meta"
                    if let code = body["code"] as? String {
                        if code == "ControlLeft" {
                            out["code"] = "MetaLeft"
                        } else if code == "ControlRight" {
                            out["code"] = "MetaRight"
                        }
                    }
                }
            }
            return out
        }
    }
}
