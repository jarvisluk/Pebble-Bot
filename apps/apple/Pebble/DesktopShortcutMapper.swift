import Foundation

/// Translates cross-platform keyboard shortcuts between local client OS conventions
/// and the remote desktop host OS while preserving native terminal Ctrl chords.
enum DesktopShortcutMapper {
    private static let macShortcutKeysFromNonMac: Set<String> = [
        "a", "c", "v", "x", "z", "y", "s", "f", "g", "p", "r", "t", "w", "n", "o", "l", "k",
        "b", "i", "u", "+", "-", "=", "0", "/", "[", "]"
    ]

    private static let wordNavKeys: Set<String> = [
        "ArrowLeft", "ArrowRight", "Backspace", "Delete"
    ]

    static func isRemoteMac(_ remotePlatform: String) -> Bool {
        let normalized = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return normalized == "darwin" || normalized == "macos" || normalized == "mac"
    }

    /// When a macOS client controls a Linux/Windows host with smart mapping enabled,
    /// standalone Command key events should be suppressed so Cmd+C never triggers the
    /// remote Super/Windows Start Menu or GNOME Activities overlay.
    static func shouldSuppressStandaloneCommand(
        clientIsMac: Bool,
        remotePlatform: String,
        enabled: Bool
    ) -> Bool {
        guard enabled, clientIsMac else { return false }
        let trimmed = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        return !isRemoteMac(trimmed)
    }

    static func translate(
        _ body: [String: Any],
        clientIsMac: Bool,
        remotePlatform: String,
        enabled: Bool
    ) -> [String: Any] {
        guard enabled else { return body }
        let trimmedPlatform = remotePlatform.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedPlatform.isEmpty else { return body }

        guard let kind = body["kind"] as? String,
              kind == "key" || kind == "keydown" || kind == "keyup" else {
            return body
        }

        let key = (body["key"] as? String) ?? ""
        guard !key.isEmpty, key != "Meta", key != "Control", key != "Alt", key != "Shift" else {
            return body
        }

        let ctrl = (body["ctrl"] as? Bool) ?? false
        let alt = (body["alt"] as? Bool) ?? false
        let meta = (body["meta"] as? Bool) ?? false

        let remoteIsMac = isRemoteMac(trimmedPlatform)
        var out = body

        if clientIsMac && !remoteIsMac {
            // macOS client -> Linux / Windows remote
            if meta && !ctrl && !alt {
                switch key {
                case "ArrowLeft":
                    out["key"] = "Home"
                    out["code"] = "Home"
                    out["meta"] = false
                    return out
                case "ArrowRight":
                    out["key"] = "End"
                    out["code"] = "End"
                    out["meta"] = false
                    return out
                case "ArrowUp":
                    out["key"] = "Home"
                    out["code"] = "Home"
                    out["ctrl"] = true
                    out["meta"] = false
                    return out
                case "ArrowDown":
                    out["key"] = "End"
                    out["code"] = "End"
                    out["ctrl"] = true
                    out["meta"] = false
                    return out
                case "Tab":
                    out["alt"] = true
                    out["meta"] = false
                    return out
                default:
                    out["ctrl"] = true
                    out["meta"] = false
                    return out
                }
            }

            // Option + Left/Right/Backspace/Delete -> Ctrl + Left/Right/Backspace/Delete (word navigation/delete)
            if alt && !ctrl && !meta && wordNavKeys.contains(key) {
                out["ctrl"] = true
                out["alt"] = false
                return out
            }

            // Native Ctrl+* stays 100% passthrough (preserves terminal Ctrl+C / Ctrl+D / Ctrl+R / Ctrl+Z).
            return body
        }

        if !clientIsMac && remoteIsMac {
            // Windows / Linux / touch non-Mac client -> macOS remote
            if ctrl && !meta && !alt {
                if wordNavKeys.contains(key) {
                    out["alt"] = true
                    out["ctrl"] = false
                    return out
                }
                if macShortcutKeysFromNonMac.contains(key.lowercased()) {
                    out["meta"] = true
                    out["ctrl"] = false
                    return out
                }
            }
        }

        return body
    }
}
