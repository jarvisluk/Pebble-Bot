import Foundation

enum TailscaleMobileHostname {
    static let maxLength = 63
    static let defaultPrefix = "pebble"
    static let defaultFallback = "pebble-mobile"

    private static let genericDeviceNames: Set<String> = [
        "",
        "iphone",
        "ipad",
        "ipod",
        "ipod-touch",
        "apple-device",
        "ios",
        "ipados",
        "localhost",
        "localhost-localdomain",
        "localdomain",
        "ip6-localhost",
        "ip6-loopback",
        "127-0-0-1",
        "unknown",
    ]

    private static let hardwareModelSlugs: [String: String] = [
        // iPhone 17 / Air
        "iPhone18,1": "iphone-17-pro",
        "iPhone18,2": "iphone-17-pro-max",
        "iPhone18,3": "iphone-17",
        "iPhone18,4": "iphone-air",
        // iPhone 16
        "iPhone17,1": "iphone-16-pro",
        "iPhone17,2": "iphone-16-pro-max",
        "iPhone17,3": "iphone-16",
        "iPhone17,4": "iphone-16-plus",
        "iPhone17,5": "iphone-16e",
        // iPhone 15
        "iPhone16,1": "iphone-15-pro",
        "iPhone16,2": "iphone-15-pro-max",
        "iPhone15,4": "iphone-15",
        "iPhone15,5": "iphone-15-plus",
        // iPhone 14
        "iPhone15,2": "iphone-14-pro",
        "iPhone15,3": "iphone-14-pro-max",
        "iPhone14,7": "iphone-14",
        "iPhone14,8": "iphone-14-plus",
        // iPhone 13 / SE 3
        "iPhone14,2": "iphone-13-pro",
        "iPhone14,3": "iphone-13-pro-max",
        "iPhone14,4": "iphone-13-mini",
        "iPhone14,5": "iphone-13",
        "iPhone14,6": "iphone-se-3",
        // iPhone 12
        "iPhone13,1": "iphone-12-mini",
        "iPhone13,2": "iphone-12",
        "iPhone13,3": "iphone-12-pro",
        "iPhone13,4": "iphone-12-pro-max",
        // iPhone 11 / SE 2
        "iPhone12,1": "iphone-11",
        "iPhone12,3": "iphone-11-pro",
        "iPhone12,5": "iphone-11-pro-max",
        "iPhone12,8": "iphone-se-2",
        // iPad Pro M5
        "iPad17,1": "ipad-pro-11",
        "iPad17,2": "ipad-pro-11",
        "iPad17,3": "ipad-pro-13",
        "iPad17,4": "ipad-pro-13",
        // iPad Pro M4 / Mini A17
        "iPad16,1": "ipad-mini",
        "iPad16,2": "ipad-mini",
        "iPad16,3": "ipad-pro-11",
        "iPad16,4": "ipad-pro-11",
        "iPad16,5": "ipad-pro-13",
        "iPad16,6": "ipad-pro-13",
        // iPad Air M3 / iPad A16
        "iPad15,3": "ipad-air-11",
        "iPad15,4": "ipad-air-11",
        "iPad15,5": "ipad-air-13",
        "iPad15,6": "ipad-air-13",
        "iPad15,7": "ipad",
        "iPad15,8": "ipad",
        // iPad Air M2 / Pro M2 / Mini 6
        "iPad14,1": "ipad-mini-6",
        "iPad14,2": "ipad-mini-6",
        "iPad14,3": "ipad-pro-11",
        "iPad14,4": "ipad-pro-11",
        "iPad14,5": "ipad-pro-12-9",
        "iPad14,6": "ipad-pro-12-9",
        "iPad14,8": "ipad-air-11",
        "iPad14,9": "ipad-air-11",
        "iPad14,10": "ipad-air-13",
        "iPad14,11": "ipad-air-13",
        // iPad Pro M1 / Air 5 / 10th gen
        "iPad13,4": "ipad-pro-11",
        "iPad13,5": "ipad-pro-11",
        "iPad13,6": "ipad-pro-11",
        "iPad13,7": "ipad-pro-11",
        "iPad13,8": "ipad-pro-12-9",
        "iPad13,9": "ipad-pro-12-9",
        "iPad13,10": "ipad-pro-12-9",
        "iPad13,11": "ipad-pro-12-9",
        "iPad13,16": "ipad-air-5",
        "iPad13,17": "ipad-air-5",
        "iPad13,18": "ipad-10",
        "iPad13,19": "ipad-10",
    ]

    static func modelSlug(machineIdentifier: String, isPad: Bool = false) -> String {
        let trimmed = machineIdentifier.trimmingCharacters(in: .whitespacesAndNewlines)
        if let mapped = hardwareModelSlugs[trimmed] {
            return mapped
        }
        let lowered = trimmed.lowercased()
        let ignoredMachines: Set<String> = ["", "arm64", "x86_64", "i386", "localhost", "unknown"]
        if !ignoredMachines.contains(lowered) {
            let slug = sanitizeDNSLabel(trimmed)
            if !isPlaceholderLabel(slug) {
                return slug
            }
        }
        return isPad ? "ipad" : "iphone"
    }

    static func build(deviceName: String, machineIdentifier: String, isPad: Bool = false) -> String {
        let trimmedName = trimLocalDomainSuffix(deviceName)
        let fallbackModel = modelSlug(machineIdentifier: machineIdentifier, isPad: isPad)

        let rawLabel = sanitizeDNSLabel(stripPossessiveSuffix(trimmedName))
        let hasNonASCII = trimmedName.unicodeScalars.contains { $0.value > 0x7F }

        // 1. Generic OS names ("iPhone", "iPad") or placeholders ("localhost", empty) -> hardware model slug.
        if !hasNonASCII && isGenericOrPlaceholder(rawLabel) {
            return finalizeWithPrefix(fallbackModel)
        }

        // 2. Custom user device name: transliterate non-ASCII to Latin and sanitize.
        let candidateSlug: String
        if hasNonASCII {
            let transliterated = transliterateToASCII(stripPossessiveSuffix(trimmedName))
            candidateSlug = sanitizeDNSLabel(transliterated)
        } else {
            candidateSlug = rawLabel
        }

        if !candidateSlug.isEmpty && !isGenericOrPlaceholder(candidateSlug) {
            return finalizeWithPrefix(candidateSlug)
        }

        // 3. Non-ASCII / symbol-only custom name that could not produce a distinct ASCII slug:
        //    use readable model slug + deterministic 4-char hex suffix derived from the original name.
        if hasNonASCII && !trimmedName.isEmpty {
            let suffix = stableShortHash(trimmedName)
            return finalizeWithPrefix("\(fallbackModel)-\(suffix)")
        }

        return finalizeWithPrefix(fallbackModel)
    }

    static func normalizeExplicit(_ raw: String, fallback: String = defaultFallback) -> String {
        let cleaned = trimLocalDomainSuffix(raw)
        let slug = truncateDNSLabel(sanitizeDNSLabel(cleaned), maxLength: maxLength)
        if isPlaceholderLabel(slug) {
            return fallback
        }
        return slug
    }

    static func sanitizeDNSLabel(_ raw: String) -> String {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        var out = String()
        out.reserveCapacity(min(lower.count, maxLength))
        var prevDash = false
        for scalar in lower.unicodeScalars {
            let v = scalar.value
            let isLowerAlpha = v >= 0x61 && v <= 0x7A
            let isDigit = v >= 0x30 && v <= 0x39
            if isLowerAlpha || isDigit {
                out.unicodeScalars.append(scalar)
                prevDash = false
            } else if !prevDash && !out.isEmpty {
                out.append("-")
                prevDash = true
            }
        }
        while out.hasSuffix("-") {
            out.removeLast()
        }
        return out
    }

    static func stableShortHash(_ raw: String) -> String {
        var hash: UInt32 = 2166136261
        for byte in raw.utf8 {
            hash ^= UInt32(byte)
            hash = hash &* 16777619
        }
        return String(format: "%04x", hash & 0xFFFF)
    }

    private static func finalizeWithPrefix(_ slug: String) -> String {
        let cleaned = sanitizeDNSLabel(slug)
        guard !isPlaceholderLabel(cleaned) else { return defaultFallback }
        let prefixed: String
        if cleaned == defaultPrefix || cleaned.hasPrefix("\(defaultPrefix)-") {
            prefixed = cleaned
        } else {
            prefixed = "\(defaultPrefix)-\(cleaned)"
        }
        let truncated = truncateDNSLabel(prefixed, maxLength: maxLength)
        if isPlaceholderLabel(truncated) {
            return defaultFallback
        }
        return truncated
    }

    private static func truncateDNSLabel(_ label: String, maxLength: Int) -> String {
        guard label.count > maxLength else { return label }
        var cut = String(label.prefix(maxLength))
        while cut.hasSuffix("-") {
            cut.removeLast()
        }
        return cut
    }

    private static func trimLocalDomainSuffix(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = trimmed.lowercased()
        for suf in [".localdomain", ".local"] {
            if lower.hasSuffix(suf) {
                return String(trimmed.dropLast(suf.count))
            }
        }
        return trimmed
    }

    private static func stripPossessiveSuffix(_ raw: String) -> String {
        var s = raw
        for apostrophe in ["'", "\u{2019}"] {
            s = s.replacingOccurrences(of: "\(apostrophe)s ", with: " ", options: .caseInsensitive)
            if s.lowercased().hasSuffix("\(apostrophe)s") {
                s = String(s.dropLast(2))
            }
            s = s.replacingOccurrences(of: apostrophe, with: "")
        }
        return s
    }

    private static func transliterateToASCII(_ raw: String) -> String {
        let latin = raw.applyingTransform(.toLatin, reverse: false) ?? raw
        let stripped = latin.applyingTransform(.stripDiacritics, reverse: false) ?? latin
        return stripped
    }

    private static func isPlaceholderLabel(_ label: String) -> Bool {
        if label.isEmpty { return true }
        switch label {
        case "localhost", "localhost-localdomain", "localdomain", "ip6-localhost", "ip6-loopback", "127-0-0-1", "unknown":
            return true
        default:
            return label.hasSuffix("-localhost")
        }
    }

    private static func isGenericOrPlaceholder(_ label: String) -> Bool {
        isPlaceholderLabel(label) || genericDeviceNames.contains(label)
    }
}

@MainActor
final class TailscaleAuthBrowserCoordinator {
    var presentHandler: (URL) -> Void
    var dismissHandler: () -> Void

    private(set) var activeURL: URL? = nil
    private(set) var lastOpenedURL: String = ""
    private(set) var userDismissedURL: String? = nil

    var isPresented: Bool { activeURL != nil }

    init(
        presentHandler: @escaping (URL) -> Void = { _ in },
        dismissHandler: @escaping () -> Void = {}
    ) {
        self.presentHandler = presentHandler
        self.dismissHandler = dismissHandler
    }

    func handleStatusUpdate(state: String, authURL: URL?, allowAutoPresent: Bool) {
        switch state {
        case "running", "disabled", "error":
            dismissIfPresented()
            lastOpenedURL = ""
            userDismissedURL = nil
        case "needs_login":
            guard allowAutoPresent, let url = authURL else { return }
            let raw = url.absoluteString
            guard !raw.isEmpty, raw != lastOpenedURL, raw != userDismissedURL else { return }
            lastOpenedURL = raw
            activeURL = url
            presentHandler(url)
        default:
            break
        }
    }

    func openManually(_ url: URL) {
        let raw = url.absoluteString
        guard !raw.isEmpty else { return }
        userDismissedURL = nil
        lastOpenedURL = raw
        activeURL = url
        presentHandler(url)
    }

    func didDismissManually() {
        let dismissed = activeURL?.absoluteString ?? lastOpenedURL
        if !dismissed.isEmpty {
            userDismissedURL = dismissed
        }
        activeURL = nil
    }

    func reset() {
        dismissIfPresented()
        lastOpenedURL = ""
        userDismissedURL = nil
    }

    private func dismissIfPresented() {
        guard activeURL != nil else { return }
        activeURL = nil
        dismissHandler()
    }
}
