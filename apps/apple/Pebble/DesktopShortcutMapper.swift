// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopShortcutMapper.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

/// Keyboard shortcut remapping strategy between macOS/iOS clients and macOS/Windows/Linux hosts.
public enum DesktopKeyRemapMode: String, CaseIterable, Identifiable, Sendable {
    case auto = "auto"
    case swapCmdCtrl = "swap_cmd_ctrl"
    case raw = "raw"

    public var id: String { rawValue }

    public var label: String {
        switch self {
        case .auto: return "Auto"
        case .swapCmdCtrl: return "Swap ⌘/⌃"
        case .raw: return "Raw"
        }
    }
}

/// Smart cross-platform Cmd/Ctrl/Windows shortcut remapper shared by Pebble Apple apps.
public enum DesktopShortcutMapper {
    private static let macShortcutKeysFromNonMac: Set<String> = [
        "a", "c", "v", "x", "z", "y", "s", "f", "g", "p", "r", "t", "w",
        "n", "o", "l", "k", "b", "i", "u", "+", "-", "=", "0", "/", "[", "]"
    ]
    private static let wordNavKeys: Set<String> = [
        "ArrowLeft", "ArrowRight", "Backspace", "Delete"
    ]

    public static func isRemoteMac(_ remotePlatform: String) -> Bool {
        let normalized = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return normalized == "darwin" || normalized == "macos" || normalized == "mac"
    }

    public static func shouldAutoSwapCmdCtrl(localPlatform: String = "darwin", remotePlatform: String) -> Bool {
        let trimmed = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        return isRemoteMac(localPlatform) != isRemoteMac(trimmed)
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
        let trimmed = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        return !isRemoteMac(trimmed)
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

        let hasModArray = body["modifiers"] is [String]
        let modSet = Set((body["modifiers"] as? [String] ?? []).map { $0.lowercased() })
        var ctrl = (body["ctrl"] as? Bool) ?? (modSet.contains("control") || modSet.contains("ctrl"))
        var alt = (body["alt"] as? Bool) ?? (modSet.contains("alt") || modSet.contains("option"))
        var meta = (body["meta"] as? Bool) ?? (modSet.contains("meta") || modSet.contains("cmd") || modSet.contains("command"))
        let shift = (body["shift"] as? Bool) ?? modSet.contains("shift")

        func writeModifiers(into out: inout [String: Any]) {
            if body["ctrl"] != nil || body["meta"] != nil || body["alt"] != nil {
                if ctrl || body["ctrl"] != nil { out["ctrl"] = ctrl }
                if alt || body["alt"] != nil { out["alt"] = alt }
                if meta || body["meta"] != nil { out["meta"] = meta }
            }
            if hasModArray {
                var arr: [String] = []
                if meta { arr.append("Meta") }
                if ctrl { arr.append("Control") }
                if alt { arr.append("Alt") }
                if shift { arr.append("Shift") }
                out["modifiers"] = arr
            }
        }

        switch mode {
        case .raw:
            return body

        case .swapCmdCtrl:
            let hasModFlags = (body["ctrl"] != nil || body["meta"] != nil || hasModArray)
            guard isKeyEvent || hasModFlags else { return body }
            var out = body
            if ctrl != meta {
                let tmp = ctrl
                ctrl = meta
                meta = tmp
                writeModifiers(into: &out)
            }
            if isKeyEvent, let key = body["key"] as? String {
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

        case .auto:
            guard isKeyEvent else { return body }
            let trimmedPlatform = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedPlatform.isEmpty else { return body }
            let key = (body["key"] as? String) ?? ""
            guard !key.isEmpty, key != "Meta", key != "Control", key != "Alt", key != "Shift" else {
                return body
            }
            let remoteIsMac = isRemoteMac(trimmedPlatform)
            var out = body

            if clientIsMac && !remoteIsMac {
                if meta && !ctrl && !alt {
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
                if alt && !ctrl && !meta && wordNavKeys.contains(key) {
                    ctrl = true; alt = false
                    writeModifiers(into: &out)
                    return out
                }
                return body
            }

            if !clientIsMac && remoteIsMac {
                if ctrl && !meta && !alt {
                    if wordNavKeys.contains(key) {
                        alt = true; ctrl = false
                        writeModifiers(into: &out)
                        return out
                    }
                    if macShortcutKeysFromNonMac.contains(key.lowercased()) {
                        meta = true; ctrl = false
                        writeModifiers(into: &out)
                        return out
                    }
                }
            }
            return body
        }
    }
}
