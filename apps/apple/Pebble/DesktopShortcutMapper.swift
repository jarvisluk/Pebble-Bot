import Foundation
enum DesktopKeyRemapMode: String, CaseIterable, Sendable {
    case auto = "auto"
    case swapCmdCtrl = "swap_cmd_ctrl"
    case raw = "raw"
}
enum DesktopShortcutMapper {
    private static let macShortcutKeysFromNonMac: Set<String> = ["a", "c", "v", "x", "z", "y", "s", "f", "g", "p", "r", "t", "w", "n", "o", "l", "k", "b", "i", "u", "+", "-", "=", "0", "/", "[", "]"]
    private static let wordNavKeys: Set<String> = ["ArrowLeft", "ArrowRight", "Backspace", "Delete"]
    static func isRemoteMac(_ remotePlatform: String) -> Bool {
        let normalized = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return normalized == "darwin" || normalized == "macos" || normalized == "mac"
    }
    static func shouldAutoSwapCmdCtrl(localPlatform: String = "darwin", remotePlatform: String) -> Bool {
        let trimmed = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        return isRemoteMac(localPlatform) != isRemoteMac(trimmed)
    }
    static func shouldSuppressStandaloneCommand(clientIsMac: Bool, remotePlatform: String, enabled: Bool) -> Bool {
        shouldSuppressStandaloneCommand(clientIsMac: clientIsMac, remotePlatform: remotePlatform, mode: enabled ? .auto : .raw)
    }
    static func shouldSuppressStandaloneCommand(clientIsMac: Bool, remotePlatform: String, mode: DesktopKeyRemapMode) -> Bool {
        guard mode == .auto, clientIsMac else { return false }
        let trimmed = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        return !isRemoteMac(trimmed)
    }
    static func translate(_ body: [String: Any], clientIsMac: Bool, remotePlatform: String, enabled: Bool) -> [String: Any] {
        translate(body, clientIsMac: clientIsMac, remotePlatform: remotePlatform, mode: enabled ? .auto : .raw)
    }
    static func translate(_ body: [String: Any], clientIsMac: Bool, remotePlatform: String, mode: DesktopKeyRemapMode) -> [String: Any] {
        guard let kind = body["kind"] as? String else { return body }
        switch mode {
        case .raw:
            return body
        case .swapCmdCtrl:
            let isKeyEvent = (kind == "key" || kind == "keydown" || kind == "keyup")
            let hasModFlags = (body["ctrl"] != nil || body["meta"] != nil)
            guard isKeyEvent || hasModFlags else { return body }
            var out = body
            let ctrl = (body["ctrl"] as? Bool) ?? false
            let meta = (body["meta"] as? Bool) ?? false
            if ctrl != meta {
                out["ctrl"] = meta
                out["meta"] = ctrl
            }
            if isKeyEvent, let key = body["key"] as? String {
                if key == "Meta" {
                    out["key"] = "Control"
                    if let code = body["code"] as? String {
                        if code == "MetaRight" { out["code"] = "ControlRight" } else if code == "MetaLeft" { out["code"] = "ControlLeft" }
                    }
                } else if key == "Control" {
                    out["key"] = "Meta"
                    if let code = body["code"] as? String {
                        if code == "ControlRight" { out["code"] = "MetaRight" } else if code == "ControlLeft" { out["code"] = "MetaLeft" }
                    }
                }
            }
            return out
        case .auto:
            guard kind == "key" || kind == "keydown" || kind == "keyup" else { return body }
            let trimmedPlatform = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedPlatform.isEmpty else { return body }
            let key = (body["key"] as? String) ?? ""
            guard !key.isEmpty, key != "Meta", key != "Control", key != "Alt", key != "Shift" else { return body }
            let ctrl = (body["ctrl"] as? Bool) ?? false
            let alt = (body["alt"] as? Bool) ?? false
            let meta = (body["meta"] as? Bool) ?? false
            let remoteIsMac = isRemoteMac(trimmedPlatform)
            var out = body
            if clientIsMac && !remoteIsMac {
                if meta && !ctrl && !alt {
                    switch key {
                    case "ArrowLeft": out["key"] = "Home"; out["code"] = "Home"; out["meta"] = false; return out
                    case "ArrowRight": out["key"] = "End"; out["code"] = "End"; out["meta"] = false; return out
                    case "ArrowUp": out["key"] = "Home"; out["code"] = "Home"; out["ctrl"] = true; out["meta"] = false; return out
                    case "ArrowDown": out["key"] = "End"; out["code"] = "End"; out["ctrl"] = true; out["meta"] = false; return out
                    case "Tab": out["alt"] = true; out["meta"] = false; return out
                    default: out["ctrl"] = true; out["meta"] = false; return out
                    }
                }
                if alt && !ctrl && !meta && wordNavKeys.contains(key) { out["ctrl"] = true; out["alt"] = false; return out }
                return body
            }
            if !clientIsMac && remoteIsMac {
                if ctrl && !meta && !alt {
                    if wordNavKeys.contains(key) { out["alt"] = true; out["ctrl"] = false; return out }
                    if macShortcutKeysFromNonMac.contains(key.lowercased()) { out["meta"] = true; out["ctrl"] = false; return out }
                }
            }
            return body
        }
    }
}
